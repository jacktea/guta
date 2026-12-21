package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/platform"
	"github.com/jacktea/gota/internal/secretstore"
)

const (
	defaultProbeTimeout = 1500 * time.Millisecond
	maxStdioLineBytes   = 32 << 20
	maxProxyResponse    = 64 << 20
)

// StdioOptions configures the `gota mcp` stdio transport.
type StdioOptions struct {
	// RuntimeDir overrides the platform runtime dir (default platform.RuntimeDir()).
	RuntimeDir string
	// VaultPath overrides the local active-vault config for headless mode.
	VaultPath string
	// ProbeTimeout bounds GUI liveness probing (default 1.5s).
	ProbeTimeout time.Duration
	// HTTPClient is used for proxy requests and liveness probing.
	HTTPClient *http.Client
	// Logger receives diagnostics; it must write to stderr, never stdout.
	Logger *log.Logger
}

// RunCLI implements the `gota mcp` CLI entrypoint. It returns a process exit
// code and only ever writes protocol responses to stdout.
func RunCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "mcp" {
		fmt.Fprintln(stderr, "usage: gota mcp")
		return 2
	}
	if len(args) > 1 {
		fmt.Fprintf(stderr, "gota mcp: unexpected arguments: %s\n", strings.Join(args[1:], " "))
		return 2
	}
	if err := RunStdio(context.Background(), stdin, stdout, stderr, StdioOptions{}); err != nil {
		fmt.Fprintf(stderr, "gota mcp: %v\n", err)
		return 1
	}
	return 0
}

// RunStdio runs the newline-delimited JSON-RPC 2.0 stdio transport. It probes
// the local GUI runtime descriptor and transparently proxies to the GUI
// Streamable HTTP endpoint when alive; otherwise it opens the active vault in
// pure-Go headless mode with the same tool registry and UI=nil.
func RunStdio(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, opts StdioOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.New(stderr, "gota mcp: ", log.LstdFlags)
	}

	runtimeDir := strings.TrimSpace(opts.RuntimeDir)
	if runtimeDir == "" {
		dir, err := platform.RuntimeDir()
		if err != nil {
			logger.Printf("cannot resolve runtime dir: %v; using headless mode", err)
		} else {
			runtimeDir = dir
		}
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	timeout := opts.ProbeTimeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}

	var (
		desc       RuntimeDescriptor
		probeAlive bool
		descURL    string
	)
	if runtimeDir == "" {
		logger.Printf("GUI runtime descriptor unavailable; using headless mode")
	} else {
		loaded, err := LoadRuntimeDescriptorFromDir(runtimeDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				logger.Printf("GUI runtime descriptor not found; using headless mode")
			} else {
				logger.Printf("GUI runtime descriptor invalid (%v); using headless mode", err)
			}
		} else {
			desc = loaded
			endpoint, verr := validateLoopbackEndpoint(desc.URL)
			if verr != nil {
				logger.Printf("GUI runtime descriptor endpoint invalid (%v); using headless mode", verr)
			} else {
				probeCtx, cancel := context.WithTimeout(ctx, timeout)
				err := probeGateway(probeCtx, client, endpoint, desc.Token)
				cancel()
				if err != nil {
					logger.Printf("GUI runtime not reachable at %s (%v); using headless mode", desc.URL, err)
				} else {
					descURL = endpoint
					probeAlive = true
				}
			}
		}
	}

	runner := &stdioRunner{
		logger:            logger,
		client:            client,
		fallbackVaultRoot: strings.TrimSpace(desc.VaultRoot),
		vaultPathOverride: strings.TrimSpace(opts.VaultPath),
	}
	defer func() { _ = runner.Close() }()

	if probeAlive {
		logger.Printf("proxying stdio MCP to running Gota GUI at %s", descURL)
		runner.proxy = &proxyClient{client: client, url: descURL, token: desc.Token}
	} else {
		// Open the vault/index/sync state eagerly so the very first tool call is fast.
		if err := runner.ensureHeadless(ctx); err != nil {
			return err
		}
	}
	return runner.runLoop(ctx, stdin, stdout)
}

func validateLoopbackEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty descriptor URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("parse URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return "", errors.New("URL host is empty")
	}
	if !isLoopbackHost(host) {
		return "", fmt.Errorf("URL host %q is not loopback", host)
	}
	if u.Path != MCPPath {
		return "", fmt.Errorf("URL path %q is not %s", u.Path, MCPPath)
	}
	return u.String(), nil
}

func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func probeGateway(ctx context.Context, client *http.Client, endpointURL, token string) error {
	body := []byte(`{"jsonrpc":"2.0","id":"gota-stdio-probe","method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("invalid initialize response: %w", err)
	}
	if parsed.Error != nil {
		return fmt.Errorf("initialize error: %s", parsed.Error.Message)
	}
	if parsed.Result == nil {
		return errors.New("initialize response missing result")
	}
	return nil
}

type stdioRunner struct {
	logger            *log.Logger
	client            *http.Client
	proxy             *proxyClient
	headless          *headlessRunner
	fallbackVaultRoot string
	vaultPathOverride string
}

func (r *stdioRunner) Close() error {
	if r.headless != nil {
		return r.headless.Close()
	}
	return nil
}

func (r *stdioRunner) ensureHeadless(ctx context.Context) error {
	if r.headless != nil {
		return nil
	}
	path := strings.TrimSpace(r.vaultPathOverride)
	if path == "" {
		path = strings.TrimSpace(os.Getenv("GOTA_VAULT_PATH"))
	}
	if path == "" {
		p, err := platform.LoadActiveVaultPath()
		if err == nil {
			path = p
		} else if !errors.Is(err, platform.ErrNoActiveVault) {
			r.logger.Printf("cannot load active vault config: %v", err)
		}
	}
	if path == "" && r.fallbackVaultRoot != "" {
		path = r.fallbackVaultRoot
	}
	a := app.New()
	// Headless sync uses the same OS credential store as the GUI process.
	a.SetSecretStore(secretstore.PlatformStore("Gota"))
	if path != "" {
		if _, err := a.OpenVault(ctx, path); err != nil {
			r.logger.Printf("headless mode: cannot open vault %s: %v", path, err)
		} else {
			r.logger.Printf("headless mode: active vault %s", path)
		}
	} else {
		r.logger.Printf("headless mode: no active vault configured")
	}
	reg, err := NewCoreRegistry(a, nil)
	if err != nil {
		_ = a.Close()
		return err
	}
	r.headless = &headlessRunner{app: a, registry: reg}
	return nil
}

func (r *stdioRunner) handle(ctx context.Context, line []byte) ([]byte, error) {
	if r.proxy != nil {
		resp, err := r.proxy.Forward(ctx, line)
		if err == nil {
			return resp, nil
		}
		r.logger.Printf("GUI proxy request failed (%v); switching to headless mode", err)
		r.proxy = nil
	}
	if err := r.ensureHeadless(ctx); err != nil {
		return synthesizeRPCError(line, rpcInternalError, "headless mode unavailable: "+err.Error()), nil
	}
	return r.headless.Handle(ctx, line)
}

func (r *stdioRunner) runLoop(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var resp []byte
			if len(trimmed) > maxStdioLineBytes {
				resp = synthesizeRPCError(nil, rpcInvalidRequest, "request line exceeds maximum size")
			} else {
				var herr error
				resp, herr = r.handle(ctx, trimmed)
				if herr != nil {
					return herr
				}
			}
			if len(resp) > 0 {
				if _, werr := out.Write(resp); werr != nil {
					return werr
				}
				if _, werr := out.Write([]byte{'\n'}); werr != nil {
					return werr
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

type headlessRunner struct {
	app      *app.App
	registry *Registry
}

func (h *headlessRunner) Close() error {
	if h == nil || h.app == nil {
		return nil
	}
	return h.app.Close()
}

func (h *headlessRunner) Handle(ctx context.Context, line []byte) ([]byte, error) {
	if len(line) == 0 {
		return nil, nil
	}
	requests, batch, failure := parseRPCBody(line)
	if failure != nil {
		return json.Marshal(failure)
	}
	responses := handleRPCRequests(ctx, h.registry, requests)
	if len(responses) == 0 {
		return nil, nil
	}
	if batch {
		return json.Marshal(responses)
	}
	return json.Marshal(responses[0])
}

type proxyClient struct {
	client *http.Client
	url    string
	token  string
}

// Forward posts one newline-delimited JSON-RPC payload to the GUI Streamable
// HTTP endpoint and returns the response line to write to stdout (nil for
// notification/202 responses or batches? batches return the JSON array line).
func (p *proxyClient) Forward(ctx context.Context, line []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(line))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxProxyResponse))
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if resp.StatusCode == http.StatusOK {
		if len(trimmed) == 0 {
			return nil, nil
		}
		return ensureSingleLine(trimmed), nil
	}
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if len(trimmed) == 0 {
			return nil, nil
		}
		return ensureSingleLine(trimmed), nil
	}
	// Preserve JSON-RPC errors returned by the HTTP endpoint (e.g. parse errors).
	if isJSONRPCResponse(trimmed) {
		return ensureSingleLine(trimmed), nil
	}
	msg := fmt.Sprintf("GUI MCP HTTP %d", resp.StatusCode)
	if len(trimmed) > 0 {
		msg += ": " + truncateString(string(trimmed), 512)
	}
	return synthesizeRPCError(line, -32000, msg), nil
}

func ensureSingleLine(body []byte) []byte {
	if !bytes.ContainsAny(body, "\r\n") {
		return body
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, body); err == nil {
		return buf.Bytes()
	}
	collapsed := bytes.ReplaceAll(body, []byte("\r\n"), []byte(" "))
	collapsed = bytes.ReplaceAll(collapsed, []byte("\n"), []byte(" "))
	collapsed = bytes.ReplaceAll(collapsed, []byte("\r"), []byte(" "))
	return bytes.TrimSpace(collapsed)
}

func isJSONRPCResponse(body []byte) bool {
	if len(body) == 0 || body[0] != '{' {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return false
	}
	jrpc, _ := obj["jsonrpc"].(string)
	return jrpc == "2.0"
}

func synthesizeRPCError(requestLine []byte, code int, message string) []byte {
	var id json.RawMessage
	if len(requestLine) > 0 && requestLine[0] == '{' {
		var single struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(requestLine, &single); err == nil && len(single.ID) > 0 {
			id = single.ID
		}
	}
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	raw, err := json.Marshal(rpcErrorResponse(id, code, message))
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal encode error"}}`)
	}
	return raw
}

func truncateString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
