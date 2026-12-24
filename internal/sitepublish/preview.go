package sitepublish

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PreviewServer serves a published static site directory on loopback
// (127.0.0.1:<port>) with strict read-only and path-confinement guarantees.
type PreviewServer struct {
	mu       sync.RWMutex
	server   *http.Server
	listener net.Listener
	dir      string
	realRoot string
	url      string
	port     int
}

// NewPreviewServer creates a stopped PreviewServer instance.
func NewPreviewServer() *PreviewServer {
	return &PreviewServer{}
}

// Start begins serving dir on 127.0.0.1:<port> (port 0 chooses a random free
// port) and returns the actual access URL.
//
// If the server is already running and port is 0 or matches the active port,
// the served directory is replaced atomically without restarting the listener.
// If a different non-zero port is requested, the previous listener is stopped
// gracefully and rebound to the new port.
func (p *PreviewServer) Start(dir string, port int) (string, error) {
	if p == nil {
		return "", errors.New("sitepublish: nil preview server")
	}
	if port < 0 || port > 65535 {
		return "", fmt.Errorf("sitepublish: invalid preview port %d", port)
	}
	absDir, realRoot, err := validatePreviewRoot(dir)
	if err != nil {
		return "", err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.server != nil && (port == 0 || port == p.port) {
		p.dir = absDir
		p.realRoot = realRoot
		return p.url, nil
	}

	oldServer := p.server
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return "", fmt.Errorf("sitepublish: listen on %s: %w", addr, err)
	}

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return "", errors.New("sitepublish: preview listener did not return a TCP address")
	}

	srv := &http.Server{
		Handler:           http.HandlerFunc(p.serveHTTP),
		ReadHeaderTimeout: 10 * time.Second,
	}
	rawURL := fmt.Sprintf("http://127.0.0.1:%d/", tcpAddr.Port)

	p.server = srv
	p.listener = ln
	p.dir = absDir
	p.realRoot = realRoot
	p.port = tcpAddr.Port
	p.url = rawURL

	go func() {
		_ = srv.Serve(ln)
	}()

	if oldServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = oldServer.Shutdown(ctx)
	}
	return rawURL, nil
}

// Stop gracefully shuts down the preview server. Calling Stop on an already
// stopped server is a no-op.
func (p *PreviewServer) Stop(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	srv := p.server
	p.server = nil
	p.listener = nil
	p.dir = ""
	p.realRoot = ""
	p.url = ""
	p.port = 0
	p.mu.Unlock()

	if srv == nil {
		return nil
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Running reports whether the preview server is currently listening.
func (p *PreviewServer) Running() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.server != nil
}

// URL returns the active loopback URL, or empty string when stopped.
func (p *PreviewServer) URL() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.url
}

// Dir returns the absolute directory currently being served, or empty string when stopped.
func (p *PreviewServer) Dir() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.dir
}

func (p *PreviewServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	p.mu.RLock()
	realRoot := p.realRoot
	p.mu.RUnlock()
	if realRoot == "" {
		http.Error(w, "preview server not running", http.StatusServiceUnavailable)
		return
	}

	relPath, ok := sanitizeRequestPath(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	target := realRoot
	if relPath == "" {
		target = filepath.Join(realRoot, "index.html")
	} else {
		target = filepath.Join(realRoot, filepath.FromSlash(relPath))
	}

	if !isContainedBeforeEval(realRoot, target) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !isPathWithinRoot(realRoot, resolved) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if info.IsDir() {
		// Directory listing is strictly forbidden.
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	f, err := os.Open(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	defer func() { _ = f.Close() }()

	if ct := previewContentType(resolved); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func validatePreviewRoot(dir string) (string, string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", "", errors.New("sitepublish: empty preview directory")
	}
	absDir, err := filepath.Abs(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("sitepublish: resolve preview directory: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", "", fmt.Errorf("sitepublish: stat preview directory %q: %w", absDir, err)
	}
	info, err := os.Stat(realRoot)
	if err != nil {
		return "", "", fmt.Errorf("sitepublish: stat preview directory %q: %w", absDir, err)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("sitepublish: preview path %q is not a directory", absDir)
	}
	return absDir, realRoot, nil
}

func sanitizeRequestPath(r *http.Request) (string, bool) {
	rawPath := r.URL.Path
	if hasUnsafePathComponent(rawPath) {
		return "", false
	}
	if r.URL.RawPath != "" {
		if hasUnsafePathComponent(r.URL.RawPath) {
			return "", false
		}
		if decoded, err := url.PathUnescape(r.URL.RawPath); err != nil || hasUnsafePathComponent(decoded) {
			return "", false
		}
	}
	if uriPath := r.RequestURI; uriPath != "" {
		if idx := strings.IndexAny(uriPath, "?#"); idx >= 0 {
			uriPath = uriPath[:idx]
		}
		if hasUnsafePathComponent(uriPath) {
			return "", false
		}
		if decoded, err := url.PathUnescape(uriPath); err != nil || hasUnsafePathComponent(decoded) {
			return "", false
		}
	}

	if !strings.HasPrefix(rawPath, "/") {
		return "", false
	}
	trimmed := strings.TrimPrefix(rawPath, "/")
	if trimmed == "" {
		return "", true
	}
	// Strip trailing slash only so "/app/" still resolves to the directory "app"
	// and hits the directory-listing 403 check cleanly.
	trimmed = strings.TrimRight(trimmed, "/")
	if trimmed == "" {
		return "", true
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return trimmed, true
}

func hasUnsafePathComponent(p string) bool {
	if strings.ContainsRune(p, '\x00') || strings.ContainsRune(p, '\\') {
		return true
	}
	lower := strings.ToLower(p)
	if strings.Contains(lower, "%2e%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return true
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isContainedBeforeEval(root, target string) bool {
	return isPathWithinRoot(filepath.Clean(root), filepath.Clean(target))
}

func isPathWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func previewContentType(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".wasm":
		return "application/wasm"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".pdf":
		return "application/pdf"
	case ".map":
		return "application/json; charset=utf-8"
	default:
		return mime.TypeByExtension(filepath.Ext(p))
	}
}
