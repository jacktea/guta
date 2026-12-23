package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/sitepublish"
	"github.com/jacktea/gota/internal/vault"
)

func createPublishTestVault(t *testing.T) (string, string, string, string) {
	t.Helper()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })

	kdoc := func(id, text string) map[string]any {
		return map[string]any{
			"schema":  "kdoc",
			"version": 1.0,
			"type":    "document",
			"content": []any{
				map[string]any{
					"id":   id,
					"type": "paragraph",
					"content": []any{
						map[string]any{"type": "text", "text": text},
					},
				},
			},
		}
	}

	pubDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Public Home",
		Kdoc:  kdoc("p1", "Hello public reader"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode public: %v", err)
	}
	secDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Second Page",
		Kdoc:  kdoc("p2", "Second content"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode second: %v", err)
	}
	privDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Hidden Note",
		Tags:  []string{"internal"},
		Kdoc:  kdoc("p3", "Top secret"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode private: %v", err)
	}
	return root, pubDoc.ID, secDoc.ID, privDoc.ID
}

func TestPublishCLI_ConfigAndFlagPrecedenceAndJSON(t *testing.T) {
	vaultRoot, pubID, secID, privID := createPublishTestVault(t)

	// Layer 1: vault-local .vault/publish_config.json
	if err := sitepublish.SavePublishConfig(vaultRoot, sitepublish.PublishConfig{
		Title:                 "Vault Title",
		Subtitle:              "Vault Subtitle",
		Locale:                "en",
		ThemeMode:             "light",
		LightThemeID:          "sepia-paper",
		DarkThemeID:           "nord-dark",
		ExcludeTags:           []string{"private"},
		IncludePDFAnnotations: true,
	}); err != nil {
		t.Fatalf("SavePublishConfig: %v", err)
	}

	// Layer 2: explicit --config file
	cfgFile := filepath.Join(t.TempDir(), "override.json")
	if err := os.WriteFile(cfgFile, []byte(`{
		"title": "Config File Title",
		"subtitle": "Config File Subtitle",
		"exclude_tags": ["draft"]
	}`), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	var stdout, stderr bytes.Buffer
	// Layer 3: CLI flags override --config and vault config
	code := runPublishCLIWithDeps(context.Background(), []string{
		"--vault", vaultRoot,
		"--config", cfgFile,
		"--out", outDir,
		"--title", "CLI Title",
		"--home-node", secID,
		"--exclude-tag", "internal,other",
		"--exclude-tag", "third",
		"--include-pdf-annotations=false",
		"--json",
	}, &stdout, &stderr, publishCLIDeps{})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}

	var report sitepublish.PublishReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode json report: %v (stdout=%q)", err, stdout.String())
	}
	if report.DocCount != 2 {
		t.Fatalf("report.DocCount = %d, want 2 (excluded internal)", report.DocCount)
	}
	if report.HomeNodeID != secID {
		t.Fatalf("report.HomeNodeID = %q, want %q", report.HomeNodeID, secID)
	}
	if _, err := os.Stat(filepath.Join(outDir, "data", "docs", privID+".json")); !os.IsNotExist(err) {
		t.Fatalf("excluded node %s must not be exported", privID)
	}
	if _, err := os.Stat(filepath.Join(outDir, "data", "docs", pubID+".json")); err != nil {
		t.Fatalf("expected public doc %s to exist: %v", pubID, err)
	}

	rawSite, err := os.ReadFile(filepath.Join(outDir, "data", "site.json"))
	if err != nil {
		t.Fatalf("read site.json: %v", err)
	}
	var site sitepublish.SiteData
	if err := json.Unmarshal(rawSite, &site); err != nil {
		t.Fatalf("unmarshal site.json: %v", err)
	}
	if site.Title != "CLI Title" {
		t.Errorf("site.Title = %q, want CLI Title", site.Title)
	}
	if site.Subtitle != "Config File Subtitle" {
		t.Errorf("site.Subtitle = %q, want Config File Subtitle", site.Subtitle)
	}
	if site.Locale != "en" {
		t.Errorf("site.Locale = %q, want en (inherited from vault config)", site.Locale)
	}
	if site.Themes.Light.ID != "sepia-paper" || site.Themes.Dark.ID != "nord-dark" {
		t.Errorf("unexpected themes: light=%q dark=%q", site.Themes.Light.ID, site.Themes.Dark.ID)
	}
}

func TestPublishCLI_NonEmptyDirRequiresForce(t *testing.T) {
	vaultRoot, _, _, _ := createPublishTestVault(t)
	outDir := filepath.Join(t.TempDir(), "existing")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	userFile := filepath.Join(outDir, "CNAME")
	if err := os.WriteFile(userFile, []byte("notes.example.com\n"), 0o644); err != nil {
		t.Fatalf("write CNAME: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := runPublishCLIWithDeps(context.Background(), []string{
		"--vault", vaultRoot,
		"--out", outDir,
	}, &stdout, &stderr, publishCLIDeps{})
	if code == 0 {
		t.Fatalf("expected non-zero exit without --force on non-empty dir")
	}
	if !strings.Contains(stderr.String(), "--force") {
		t.Fatalf("expected stderr to hint --force, got %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = runPublishCLIWithDeps(context.Background(), []string{
		"--vault", vaultRoot,
		"--out", outDir,
		"--force",
	}, &stdout, &stderr, publishCLIDeps{})
	if code != 0 {
		t.Fatalf("expected exit 0 with --force, got %d stderr=%q", code, stderr.String())
	}
	gotCNAME, err := os.ReadFile(userFile)
	if err != nil || string(gotCNAME) != "notes.example.com\n" {
		t.Fatalf("CNAME must be preserved after --force publish: %q err=%v", gotCNAME, err)
	}
}

func TestPublishCLI_EnvVaultServeOpenAndGracefulExit(t *testing.T) {
	vaultRoot, _, _, _ := createPublishTestVault(t)
	t.Setenv("GOTA_VAULT_PATH", vaultRoot)

	outDir := filepath.Join(t.TempDir(), "serve-out")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	urlCh := make(chan string, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := runPublishCLIWithDeps(ctx, []string{
			"--out", outDir,
			"--serve",
			"--port", "0",
			"--open",
		}, &stdout, &stderr, publishCLIDeps{
			openURL: func(rawURL string) error {
				urlCh <- rawURL
				return nil
			},
		})
		done <- code
	}()

	var previewURL string
	select {
	case previewURL = <-urlCh:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatalf("timed out waiting for preview server URL (stderr=%s)", stderr.String())
	}

	resp, err := http.Get(previewURL)
	if err != nil {
		cancel()
		t.Fatalf("GET preview URL %s: %v", previewURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "<") {
		cancel()
		t.Fatalf("unexpected preview response status=%d bodyLen=%d", resp.StatusCode, len(body))
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit code = %d, want 0 (stderr=%s)", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("serve mode did not exit gracefully on context cancellation")
	}
}
