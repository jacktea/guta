package sitepublish

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPreviewServer_LoopbackRandomPortAndMIME(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "index.html"), "<!doctype html><h1>Hello</h1>")
	mustWriteFile(t, filepath.Join(dir, "app", "main.mjs"), "export const x = 1;")
	mustWriteFile(t, filepath.Join(dir, "app", "style.css"), "body{color:#000}")
	mustWriteFile(t, filepath.Join(dir, "data", "site.json"), `{"title":"Demo"}`)
	mustWriteFile(t, filepath.Join(dir, "assets", "pic.svg"), `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	mustWriteFile(t, filepath.Join(dir, "app", "font.woff2"), "wOF2")
	mustWriteFile(t, filepath.Join(dir, "app", "mod.wasm"), "\x00asm")

	srv := NewPreviewServer()
	rawURL, err := srv.Start(dir, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL %q: %v", rawURL, err)
	}
	if u.Hostname() != "127.0.0.1" {
		t.Fatalf("hostname = %q, want 127.0.0.1", u.Hostname())
	}
	if u.Port() == "" || u.Port() == "0" {
		t.Fatalf("expected non-zero assigned port, got %q", u.Port())
	}
	if !srv.Running() || srv.URL() != rawURL || srv.Dir() != dir {
		t.Fatalf("unexpected server state: running=%v url=%q dir=%q", srv.Running(), srv.URL(), srv.Dir())
	}

	cases := []struct {
		path     string
		wantType string
		wantBody string
	}{
		{"/", "text/html", "<h1>Hello</h1>"},
		{"/app/main.mjs", "javascript", "export const x = 1;"},
		{"/app/style.css", "text/css", "body{color:#000}"},
		{"/data/site.json", "application/json", `{"title":"Demo"}`},
		{"/assets/pic.svg", "image/svg+xml", "<svg"},
		{"/app/font.woff2", "font/woff2", "wOF2"},
		{"/app/mod.wasm", "application/wasm", "\x00asm"},
	}
	client := &http.Client{Timeout: 5 * time.Second}
	for _, tc := range cases {
		resp, err := client.Get(strings.TrimRight(rawURL, "/") + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", tc.path, resp.StatusCode)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", tc.path, cc)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), tc.wantType) {
			t.Errorf("GET %s Content-Type = %q, want substring %q", tc.path, ct, tc.wantType)
		}
		if !strings.Contains(string(body), tc.wantBody) {
			t.Errorf("GET %s body = %q, want substring %q", tc.path, string(body), tc.wantBody)
		}
	}
}

func TestPreviewServer_MethodsAndNoStore(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "index.html"), "ok")

	srv := NewPreviewServer()
	rawURL, err := srv.Start(dir, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	client := &http.Client{Timeout: 5 * time.Second}
	// HEAD allowed.
	req, _ := http.NewRequest(http.MethodHead, rawURL, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Fatalf("HEAD status=%d bodyLen=%d, want 200 and 0", resp.StatusCode, len(body))
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("HEAD Cache-Control = %q, want no-store", cc)
	}

	// Mutating methods rejected with 405.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req, _ := http.NewRequest(method, rawURL, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s status = %d, want 405", method, resp.StatusCode)
		}
		if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("%s Allow = %q, want \"GET, HEAD\"", method, allow)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", method, cc)
		}
	}
}

func TestPreviewServer_Security_TraversalSymlinkAndDirListing(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "site")
	outside := filepath.Join(parent, "secret.txt")
	mustWriteFile(t, outside, "TOP_SECRET")
	mustWriteFile(t, filepath.Join(root, "index.html"), "site")
	mustWriteFile(t, filepath.Join(root, "app", "a.js"), "ok")
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	outsideDir := filepath.Join(parent, "outside-dir")
	mustWriteFile(t, filepath.Join(outsideDir, "x.txt"), "OUTSIDE_DIR")
	if err := os.Symlink(outsideDir, filepath.Join(root, "escape-dir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}

	srv := NewPreviewServer()
	rawURL, err := srv.Start(root, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	// Disable automatic redirects so traversal responses aren't masked.
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	blocked := []string{
		"/../secret.txt",
		"/app/../../secret.txt",
		"/%2e%2e/secret.txt",
		"/%2E%2E/secret.txt",
		"/escape.txt",
		"/escape-dir/x.txt",
		"/app/",
		"/app",
	}
	base := strings.TrimRight(rawURL, "/")
	for _, p := range blocked {
		resp, err := client.Get(base + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s status = %d (body=%q), want 403", p, resp.StatusCode, string(body))
		}
		if strings.Contains(string(body), "TOP_SECRET") || strings.Contains(string(body), "OUTSIDE_DIR") {
			t.Errorf("GET %s leaked outside content: %q", p, string(body))
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", p, cc)
		}
	}

	// Missing file returns 404 with no-store.
	resp, err := client.Get(base + "/does-not-exist.txt")
	if err != nil {
		t.Fatalf("GET missing: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing status = %d, want 404", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("missing Cache-Control = %q, want no-store", cc)
	}
}

func TestPreviewServer_SwitchDirRestartAndGracefulStop(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	mustWriteFile(t, filepath.Join(dir1, "index.html"), "SITE_ONE")
	mustWriteFile(t, filepath.Join(dir2, "index.html"), "SITE_TWO")

	srv := NewPreviewServer()
	url1, err := srv.Start(dir1, 0)
	if err != nil {
		t.Fatalf("Start dir1: %v", err)
	}

	readBody := func(u string) string {
		t.Helper()
		resp, err := http.Get(u)
		if err != nil {
			t.Fatalf("GET %s: %v", u, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return string(b)
	}

	if got := readBody(url1); got != "SITE_ONE" {
		t.Fatalf("got %q, want SITE_ONE", got)
	}

	// Concurrent reads while switching directories must remain race-free.
	var wg sync.WaitGroup
	stopReaders := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					if resp, err := http.Get(url1); err == nil {
						_, _ = io.ReadAll(resp.Body)
						_ = resp.Body.Close()
					}
				}
			}
		}()
	}

	url2, err := srv.Start(dir2, 0)
	if err != nil {
		close(stopReaders)
		wg.Wait()
		t.Fatalf("Start dir2: %v", err)
	}
	close(stopReaders)
	wg.Wait()

	if got := readBody(url2); got != "SITE_TWO" {
		t.Fatalf("got %q, want SITE_TWO", got)
	}

	// Stop and idempotent double Stop.
	if err := srv.Stop(context.Background()); err != nil {
		t.Fatalf("Stop 1: %v", err)
	}
	if err := srv.Stop(context.Background()); err != nil {
		t.Fatalf("Stop 2: %v", err)
	}
	if srv.Running() || srv.URL() != "" || srv.Dir() != "" {
		t.Fatalf("expected stopped state, got running=%v url=%q dir=%q", srv.Running(), srv.URL(), srv.Dir())
	}

	// Restart cleanly on dir1.
	url3, err := srv.Start(dir1, 0)
	if err != nil {
		t.Fatalf("Restart dir1: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()
	if got := readBody(url3); got != "SITE_ONE" {
		t.Fatalf("after restart got %q, want SITE_ONE", got)
	}
}

func mustWriteFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}
