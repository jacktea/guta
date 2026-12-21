package mcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jacktea/gota/internal/app"
)

// ServerOptions configures the in-process local MCP Streamable HTTP server.
type ServerOptions struct {
	App            *app.App
	UI             UIDriver
	Registry       *Registry
	RuntimeDir     string
	Token          string
	Port           int
	DescriptorPath string
	TokenPath      string
	PID            int
	Now            func() time.Time
}

// Server owns the local 127.0.0.1-only Streamable HTTP MCP listener, token,
// runtime descriptor, and tool registry.
type Server struct {
	opts     ServerOptions
	registry *Registry
	handler  http.Handler

	mu             sync.Mutex
	httpServer     *http.Server
	listener       net.Listener
	token          string
	runtimeDir     string
	descriptorPath string
	tokenPath      string
	port           int
	url            string
	vaultRoot      string
	startedAt      time.Time
	pid            int
	closed         bool
	serveDone      chan struct{}
	serveErr       error
}

// NewServer constructs a server and registers the core tools unless a custom
// registry is supplied.
func NewServer(opts ServerOptions) (*Server, error) {
	if opts.Registry == nil {
		if opts.App == nil {
			return nil, errors.New("mcp: server requires an app or custom registry")
		}
		reg, err := NewCoreRegistry(opts.App, opts.UI)
		if err != nil {
			return nil, err
		}
		opts.Registry = reg
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Server{opts: opts, registry: opts.Registry}, nil
}

// NewCoreRegistry builds a registry with all core Gota tools registered.
func NewCoreRegistry(a *app.App, ui UIDriver) (*Registry, error) {
	reg := NewRegistry()
	if err := RegisterCoreTools(reg, a, ui); err != nil {
		return nil, err
	}
	return reg, nil
}

// Start binds 127.0.0.1:<port> (port 0 picks an ephemeral port), persists the
// runtime token + descriptor (mode 0600), and begins serving /mcp.
func (s *Server) Start(ctx context.Context) error {
	if s == nil {
		return errors.New("mcp: nil server")
	}
	s.mu.Lock()
	if s.httpServer != nil {
		s.mu.Unlock()
		return errors.New("mcp: server already started")
	}
	s.mu.Unlock()

	runtimeDir := strings.TrimSpace(s.opts.RuntimeDir)
	if runtimeDir == "" {
		dir, err := DefaultRuntimeDir()
		if err != nil {
			return fmt.Errorf("mcp: resolve runtime dir: %w", err)
		}
		runtimeDir = dir
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return fmt.Errorf("mcp: create runtime dir: %w", err)
	}
	tokenPath := strings.TrimSpace(s.opts.TokenPath)
	if tokenPath == "" {
		tokenPath = TokenPathForDir(runtimeDir)
	}
	descriptorPath := strings.TrimSpace(s.opts.DescriptorPath)
	if descriptorPath == "" {
		descriptorPath = DescriptorPathForDir(runtimeDir)
	}
	var (
		token string
		err   error
	)
	if strings.TrimSpace(s.opts.Token) != "" {
		token = strings.TrimSpace(s.opts.Token)
		if werr := writeRuntimeToken(runtimeDir, tokenPath, token); werr != nil {
			return werr
		}
	} else {
		token, err = LoadOrCreateRuntimeToken(runtimeDir)
		if err != nil {
			return err
		}
	}

	host := "127.0.0.1"
	port := s.opts.Port
	if port < 0 || port > 65535 {
		return fmt.Errorf("mcp: invalid port %d", port)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		return fmt.Errorf("mcp: listen %s: %w", host, err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return errors.New("mcp: listener is not TCP")
	}
	actualPort := tcpAddr.Port
	url := fmt.Sprintf("http://%s:%d%s", host, actualPort, MCPPath)
	startedAt := s.opts.Now().UTC()
	pid := s.opts.PID
	if pid <= 0 {
		pid = os.Getpid()
	}
	vaultRoot := ""
	if s.opts.App != nil {
		if v := s.opts.App.ActiveVault(); v != nil {
			vaultRoot = v.Root()
		}
	}
	descriptor := RuntimeDescriptor{
		Port:      actualPort,
		URL:       url,
		Token:     token,
		PID:       pid,
		VaultRoot: vaultRoot,
		StartedAt: startedAt,
	}
	if err := writeRuntimeDescriptor(runtimeDir, descriptorPath, descriptor); err != nil {
		_ = ln.Close()
		return err
	}

	handler := NewHTTPHandler(s.registry, token)
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	s.mu.Lock()
	s.handler = handler
	s.httpServer = httpSrv
	s.listener = ln
	s.token = token
	s.runtimeDir = runtimeDir
	s.descriptorPath = descriptorPath
	s.tokenPath = tokenPath
	s.port = actualPort
	s.url = url
	s.vaultRoot = vaultRoot
	s.startedAt = startedAt
	s.pid = pid
	s.closed = false
	s.serveDone = make(chan struct{})
	s.mu.Unlock()

	go func() {
		err := httpSrv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		s.mu.Lock()
		s.serveErr = err
		done := s.serveDone
		s.mu.Unlock()
		if done != nil {
			close(done)
		}
	}()
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = s.Close(context.Background())
			case <-s.serveDone:
			}
		}()
	}
	return nil
}

// Close shuts down the HTTP server and removes the runtime descriptor. The
// persistent token file is intentionally kept so restarts reuse the token.
func (s *Server) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.httpServer == nil || s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	httpSrv := s.httpServer
	descriptorPath := s.descriptorPath
	done := s.serveDone
	s.mu.Unlock()

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	shutdownErr := httpSrv.Shutdown(ctx)
	if shutdownErr != nil {
		_ = httpSrv.Close()
	}
	var rmErr error
	if descriptorPath != "" {
		if err := os.Remove(descriptorPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			rmErr = err
		}
	}
	if done != nil {
		<-done
	}
	s.mu.Lock()
	serveErr := s.serveErr
	s.mu.Unlock()
	return errors.Join(shutdownErr, rmErr, serveErr)
}

// Handler returns the authenticated HTTP handler (available after Start).
func (s *Server) Handler() http.Handler {
	if s == nil {
		return http.NotFoundHandler()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handler != nil {
		return s.handler
	}
	return NewHTTPHandler(s.registry, s.token)
}

// Registry returns the shared tool registry.
func (s *Server) Registry() *Registry {
	if s == nil {
		return nil
	}
	return s.registry
}

// Port returns the bound loopback port.
func (s *Server) Port() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// URL returns the full http://127.0.0.1:<port>/mcp URL.
func (s *Server) URL() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.url
}

// Token returns the active Bearer token.
func (s *Server) Token() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

// RuntimeDir returns the local runtime state directory.
func (s *Server) RuntimeDir() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runtimeDir
}

// DescriptorPath returns the runtime descriptor file path.
func (s *Server) DescriptorPath() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.descriptorPath
}

// TokenPath returns the persistent token file path.
func (s *Server) TokenPath() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokenPath
}

// Descriptor returns the latest runtime descriptor written by this server.
func (s *Server) Descriptor() RuntimeDescriptor {
	if s == nil {
		return RuntimeDescriptor{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return RuntimeDescriptor{
		Port:      s.port,
		URL:       s.url,
		Token:     s.token,
		PID:       s.pid,
		VaultRoot: s.vaultRoot,
		StartedAt: s.startedAt,
	}
}

// SetVaultRoot updates the runtime descriptor's vault_root and rewrites the
// descriptor file while the server is running.
func (s *Server) SetVaultRoot(root string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.vaultRoot = root
	started := s.httpServer != nil && !s.closed
	desc := RuntimeDescriptor{
		Port:      s.port,
		URL:       s.url,
		Token:     s.token,
		PID:       s.pid,
		VaultRoot: s.vaultRoot,
		StartedAt: s.startedAt,
	}
	dir, path := s.runtimeDir, s.descriptorPath
	s.mu.Unlock()
	if !started {
		return nil
	}
	return writeRuntimeDescriptor(dir, path, desc)
}

// RefreshDescriptor rewrites the runtime descriptor from current state.
func (s *Server) RefreshDescriptor() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	root := s.vaultRoot
	if s.opts.App != nil {
		if v := s.opts.App.ActiveVault(); v != nil {
			root = v.Root()
		} else {
			root = ""
		}
	}
	s.vaultRoot = root
	started := s.httpServer != nil && !s.closed
	desc := RuntimeDescriptor{
		Port:      s.port,
		URL:       s.url,
		Token:     s.token,
		PID:       s.pid,
		VaultRoot: root,
		StartedAt: s.startedAt,
	}
	dir, path := s.runtimeDir, s.descriptorPath
	s.mu.Unlock()
	if !started {
		return nil
	}
	return writeRuntimeDescriptor(dir, path, desc)
}
