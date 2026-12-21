package mcp_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/mcp"
	"github.com/jacktea/gota/internal/vault"
)

func TestMain(m *testing.M) {
	if os.Getenv("GOTA_MCP_STDIO_HELPER") == "1" {
		os.Exit(mcp.RunCLI([]string{"mcp"}, os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

type recordingUIDriver struct {
	mu         sync.Mutex
	openedDocs []string
	openedDiff []string
}

func (r *recordingUIDriver) PrepareDocumentApply(context.Context, string) error { return nil }
func (r *recordingUIDriver) ApplyDocument(context.Context, *vault.Node) (bool, error) {
	return false, nil
}
func (r *recordingUIDriver) OpenDocument(_ context.Context, docID, blockID string) (map[string]any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.openedDocs = append(r.openedDocs, docID+":"+blockID)
	return map[string]any{"focused": true}, nil
}
func (r *recordingUIDriver) OpenDiff(_ context.Context, proposalID string) (map[string]any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.openedDiff = append(r.openedDiff, proposalID)
	return map[string]any{"diff_shown": true}, nil
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type stdioProcess struct {
	t       *testing.T
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	lines   chan []byte
	stderr  *lockedBuffer
	mu      sync.Mutex
	waited  bool
	waitErr error
}

func startStdioHelper(t *testing.T, runtimeDir, appSupportDir string) *stdioProcess {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		name := kv
		if idx := strings.IndexByte(kv, '='); idx >= 0 {
			name = kv[:idx]
		}
		if strings.HasPrefix(name, "GOTA_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GOTA_MCP_STDIO_HELPER=1",
		"GOTA_RUNTIME_DIR="+runtimeDir,
		"GOTA_APP_SUPPORT_DIR="+appSupportDir,
	)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start stdio helper: %v", err)
	}
	p := &stdioProcess{
		t:      t,
		cmd:    cmd,
		stdin:  stdin,
		lines:  make(chan []byte, 32),
		stderr: stderr,
	}
	go func() {
		defer close(p.lines)
		reader := bufio.NewReaderSize(stdout, 1024*1024)
		for {
			line, rerr := reader.ReadBytes('\n')
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				cp := append([]byte(nil), trimmed...)
				p.lines <- cp
			}
			if rerr != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		p.mu.Lock()
		waited := p.waited
		p.mu.Unlock()
		if !waited {
			_ = p.cmd.Process.Kill()
			_ = p.cmd.Wait()
		}
	})
	return p
}

func (p *stdioProcess) postRaw(raw string) {
	p.t.Helper()
	if _, err := io.WriteString(p.stdin, raw+"\n"); err != nil {
		p.t.Fatalf("write stdin: %v (stderr=%s)", err, p.stderr.String())
	}
}

func (p *stdioProcess) readLine() []byte {
	p.t.Helper()
	select {
	case line, ok := <-p.lines:
		if !ok {
			p.t.Fatalf("stdio helper exited early; stderr=%s", p.stderr.String())
		}
		return line
	case <-time.After(10 * time.Second):
		p.t.Fatalf("timed out reading stdio response; stderr=%s", p.stderr.String())
		return nil
	}
}

func (p *stdioProcess) rpc(method string, params any) map[string]any {
	p.t.Helper()
	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		req["params"] = params
	}
	raw, err := json.Marshal(req)
	if err != nil {
		p.t.Fatalf("marshal request: %v", err)
	}
	p.postRaw(string(raw))
	line := p.readLine()
	var resp map[string]any
	if err := json.Unmarshal(line, &resp); err != nil {
		p.t.Fatalf("decode response %q: %v", line, err)
	}
	return resp
}

func (p *stdioProcess) notify(method string, params any) {
	p.t.Helper()
	req := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		req["params"] = params
	}
	raw, _ := json.Marshal(req)
	p.postRaw(string(raw))
}

func (p *stdioProcess) tool(name string, args map[string]any) (map[string]any, map[string]any, bool) {
	p.t.Helper()
	resp := p.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	if errObj, ok := resp["error"]; ok && errObj != nil {
		p.t.Fatalf("tools/call %s returned JSON-RPC error: %v", name, errObj)
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		p.t.Fatalf("tools/call %s missing result: %v", name, resp)
	}
	isError, _ := result["isError"].(bool)
	structured, _ := result["structuredContent"].(map[string]any)
	if structured == nil {
		if content, ok := result["content"].([]any); ok && len(content) > 0 {
			if item, ok := content[0].(map[string]any); ok {
				if text, ok := item["text"].(string); ok {
					_ = json.Unmarshal([]byte(text), &structured)
				}
			}
		}
	}
	if structured == nil {
		structured = map[string]any{}
	}
	return structured, result, isError
}

func (p *stdioProcess) finish() {
	p.t.Helper()
	_ = p.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case err := <-done:
		p.mu.Lock()
		p.waited = true
		p.waitErr = err
		p.mu.Unlock()
		if err != nil {
			p.t.Fatalf("stdio helper exited with error: %v (stderr=%s)", err, p.stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		p.t.Fatalf("stdio helper did not exit after stdin close; stderr=%s", p.stderr.String())
	}
}

func writeTestRuntimeDescriptor(t *testing.T, runtimeDir, endpointURL, token, vaultRoot string) {
	t.Helper()
	u, err := url.Parse(endpointURL)
	if err != nil {
		t.Fatalf("parse endpoint URL: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("endpoint URL missing port: %v", err)
	}
	desc := mcp.RuntimeDescriptor{
		Port:      port,
		URL:       endpointURL,
		Token:     token,
		PID:       os.Getpid(),
		VaultRoot: vaultRoot,
		StartedAt: time.Now().UTC(),
	}
	raw, _ := json.MarshalIndent(desc, "", "  ")
	if err := os.WriteFile(filepath.Join(runtimeDir, mcp.RuntimeDescriptorFilename), raw, 0o600); err != nil {
		t.Fatalf("write test descriptor: %v", err)
	}
}

func TestStdioProxyModeForwardsRequestsBearerUIAndErrors(t *testing.T) {
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "gui-vault")
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer a.Close()
	doc, err := a.CreateDocument(ctx, nil, "Proxied Doc", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p_proxy", "content": []any{map[string]any{"type": "text", "text": "hello proxy body"}}},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	ui := &recordingUIDriver{}
	reg, err := mcp.NewCoreRegistry(a, ui)
	if err != nil {
		t.Fatalf("NewCoreRegistry: %v", err)
	}
	token := strings.Repeat("ab", 32)
	httpHandler := mcp.NewHTTPHandler(reg, token)
	var authMu sync.Mutex
	var authHeaders []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authMu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		authMu.Unlock()
		httpHandler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	runtimeDir := t.TempDir()
	appSupportDir := t.TempDir()
	writeTestRuntimeDescriptor(t, runtimeDir, ts.URL+"/mcp", token, v.Root())

	proc := startStdioHelper(t, runtimeDir, appSupportDir)

	initResp := proc.rpc("initialize", map[string]any{"protocolVersion": "2025-03-26"})
	initResult, _ := initResp["result"].(map[string]any)
	if initResult == nil {
		t.Fatalf("initialize response = %v", initResp)
	}
	if info, _ := initResult["serverInfo"].(map[string]any); info["name"] != mcp.ServerName {
		t.Fatalf("serverInfo = %v", initResult["serverInfo"])
	}

	// Notification must not produce stdout; the next read is the tools/list response.
	proc.notify("notifications/initialized", nil)
	toolsResp := proc.rpc("tools/list", nil)
	toolsResult, _ := toolsResp["result"].(map[string]any)
	tools, _ := toolsResult["tools"].([]any)
	seenTools := map[string]bool{}
	for _, raw := range tools {
		if entry, ok := raw.(map[string]any); ok {
			if name, _ := entry["name"].(string); name != "" {
				seenTools[name] = true
			}
		}
	}
	for _, want := range []string{mcp.ToolDocRead, mcp.ToolDocImport, mcp.ToolDocExport, mcp.ToolUIOpenDoc} {
		if !seenTools[want] {
			t.Fatalf("proxied tools/list missing %q; got %v", want, seenTools)
		}
	}

	readOut, _, isErr := proc.tool(mcp.ToolDocRead, map[string]any{"doc_id": doc.ID})
	if isErr {
		t.Fatalf("doc_read via proxy failed: %v", readOut)
	}
	if content, _ := readOut["content"].(string); !strings.Contains(content, "hello proxy body") {
		t.Fatalf("proxied doc_read content = %q", content)
	}

	openOut, _, isErr := proc.tool(mcp.ToolUIOpenDoc, map[string]any{"doc_id": doc.ID, "block_id": "p_proxy"})
	if isErr || openOut["ui_opened"] != true || openOut["doc_id"] != doc.ID {
		t.Fatalf("proxied ui_open_doc = %v isError=%v", openOut, isErr)
	}
	ui.mu.Lock()
	opened := append([]string(nil), ui.openedDocs...)
	ui.mu.Unlock()
	if len(opened) != 1 || opened[0] != doc.ID+":p_proxy" {
		t.Fatalf("ui_open_doc not forwarded to GUI driver: %v", opened)
	}

	proposalOut, _, isErr := proc.tool(mcp.ToolDocUpdateMeta, map[string]any{"doc_id": doc.ID, "title": "Proxy Proposal", "mode": "propose"})
	if isErr {
		t.Fatalf("proxied doc_update_meta propose failed: %v", proposalOut)
	}
	propID := proposalOut["proposal"].(map[string]any)["id"].(string)
	diffOut, _, isErr := proc.tool(mcp.ToolUIOpenDiff, map[string]any{"proposal_id": propID})
	if isErr || diffOut["ui_opened"] != true || diffOut["proposal_id"] != propID {
		t.Fatalf("proxied ui_open_diff = %v isError=%v", diffOut, isErr)
	}
	ui.mu.Lock()
	openedDiff := append([]string(nil), ui.openedDiff...)
	ui.mu.Unlock()
	if len(openedDiff) != 1 || openedDiff[0] != propID {
		t.Fatalf("ui_open_diff not forwarded to GUI driver: %v", openedDiff)
	}

	// Batch request is preserved with both responses in order.
	proc.postRaw(`[{"jsonrpc":"2.0","id":5,"method":"ping"},{"jsonrpc":"2.0","id":6,"method":"unknown/method"}]`)
	batchLine := proc.readLine()
	var batchResp []map[string]any
	if err := json.Unmarshal(batchLine, &batchResp); err != nil {
		t.Fatalf("decode batch response %q: %v", batchLine, err)
	}
	if len(batchResp) != 2 {
		t.Fatalf("batch response len = %d, want 2: %s", len(batchResp), batchLine)
	}
	if batchResp[0]["id"].(float64) != 5 || batchResp[0]["result"] == nil {
		t.Fatalf("batch response[0] = %v", batchResp[0])
	}
	errObj, _ := batchResp[1]["error"].(map[string]any)
	if batchResp[1]["id"].(float64) != 6 || errObj == nil || errObj["code"].(float64) != -32601 {
		t.Fatalf("batch response[1] = %v", batchResp[1])
	}

	// Malformed JSON HTTP 400 JSON-RPC parse error is preserved.
	proc.postRaw(`{not json`)
	parseLine := proc.readLine()
	var parseResp map[string]any
	if err := json.Unmarshal(parseLine, &parseResp); err != nil {
		t.Fatalf("decode parse error response %q: %v", parseLine, err)
	}
	parseErr, _ := parseResp["error"].(map[string]any)
	if parseErr == nil || parseErr["code"].(float64) != -32700 {
		t.Fatalf("parse error response = %s", parseLine)
	}

	proc.finish()
	if !strings.Contains(proc.stderr.String(), "proxying stdio MCP") {
		t.Fatalf("stderr missing proxy mode log: %s", proc.stderr.String())
	}
	authMu.Lock()
	headers := append([]string(nil), authHeaders...)
	authMu.Unlock()
	if len(headers) == 0 {
		t.Fatalf("no requests reached test GUI endpoint")
	}
	for i, h := range headers {
		if h != "Bearer "+token {
			t.Fatalf("request %d Authorization = %q, want Bearer token", i, h)
		}
	}
}

func TestStdioHeadlessModeServesVaultToolsAndReturnsUIUnavailable(t *testing.T) {
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "headless-vault")
	if _, err := a.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := a.CreateDocument(ctx, nil, "Headless Doc", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p_headless", "content": []any{map[string]any{"type": "text", "text": "headless searchable 内容"}}},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	appSupportDir := t.TempDir()
	configRaw, _ := json.Marshal(map[string]any{"vault_root": root})
	if err := os.WriteFile(filepath.Join(appSupportDir, "active-vault.json"), configRaw, 0o600); err != nil {
		t.Fatalf("write active vault config: %v", err)
	}
	runtimeDir := t.TempDir()
	// Stale descriptor pointing at a closed loopback port must be rejected -> headless.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	writeTestRuntimeDescriptor(t, runtimeDir, fmt.Sprintf("http://127.0.0.1:%d/mcp", deadPort), strings.Repeat("cd", 32), root)

	proc := startStdioHelper(t, runtimeDir, appSupportDir)

	initResp := proc.rpc("initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if initResult, _ := initResp["result"].(map[string]any); initResult == nil {
		t.Fatalf("headless initialize response = %v", initResp)
	}

	toolsResp := proc.rpc("tools/list", nil)
	toolsResult, _ := toolsResp["result"].(map[string]any)
	tools, _ := toolsResult["tools"].([]any)
	if len(tools) < 15 {
		t.Fatalf("headless tools/list count = %d, want >= 15", len(tools))
	}

	readOut, _, isErr := proc.tool(mcp.ToolDocRead, map[string]any{"doc_id": doc.ID})
	if isErr {
		t.Fatalf("headless doc_read failed: %v", readOut)
	}
	if content, _ := readOut["content"].(string); !strings.Contains(content, "headless searchable 内容") {
		t.Fatalf("headless doc_read content = %q", content)
	}

	searchOut, _, isErr := proc.tool(mcp.ToolVaultSearch, map[string]any{"query": "headless", "limit": 5})
	if isErr {
		t.Fatalf("headless vault_search failed: %v", searchOut)
	}
	if results, _ := searchOut["results"].([]any); len(results) == 0 {
		t.Fatalf("headless vault_search returned no results: %v", searchOut)
	}

	statusOut, _, isErr := proc.tool(mcp.ToolSyncStatus, nil)
	if isErr {
		t.Fatalf("headless sync_status failed: %v", statusOut)
	}
	if _, ok := statusOut["status"].(map[string]any); !ok {
		t.Fatalf("headless sync_status payload = %v", statusOut)
	}

	// UI tools return clear ui_unavailable errors (not a crash).
	uiOut, _, isErr := proc.tool(mcp.ToolUIOpenDoc, map[string]any{"doc_id": doc.ID})
	if !isErr || uiOut["code"] != "ui_unavailable" || !strings.Contains(uiOut["message"].(string), "GUI") {
		t.Fatalf("headless ui_open_doc = %v isError=%v", uiOut, isErr)
	}
	proposalOut, _, isErr := proc.tool(mcp.ToolDocUpdateMeta, map[string]any{"doc_id": doc.ID, "title": "Proposed", "mode": "propose"})
	if isErr {
		t.Fatalf("headless doc_update_meta propose failed: %v", proposalOut)
	}
	propID := proposalOut["proposal"].(map[string]any)["id"].(string)
	diffOut, _, isErr := proc.tool(mcp.ToolUIOpenDiff, map[string]any{"proposal_id": propID})
	if !isErr || diffOut["code"] != "ui_unavailable" || !strings.Contains(diffOut["message"].(string), "GUI") {
		t.Fatalf("headless ui_open_diff = %v isError=%v", diffOut, isErr)
	}

	// Markdown import through the shared registry in headless mode.
	importPath := filepath.Join(t.TempDir(), "import.md")
	if err := os.WriteFile(importPath, []byte("# Headless Import\n\nImported body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	importOut, _, isErr := proc.tool(mcp.ToolDocImport, map[string]any{"file_path": importPath})
	if isErr || importOut["format"] != "md" || importOut["root_node_id"] == "" {
		t.Fatalf("headless doc_import = %v isError=%v", importOut, isErr)
	}

	// Headless DOCX export with Mermaid degrades cleanly with guidance.
	mermaidOut, _, isErr := proc.tool(mcp.ToolDocCreate, map[string]any{
		"title": "Mermaid Headless",
		"kdoc": map[string]any{
			"schema": "kdoc", "version": 1, "type": "document",
			"content": []any{
				map[string]any{"type": "paragraph", "id": "p_m", "content": []any{map[string]any{"type": "text", "text": "diagram"}}},
				map[string]any{"type": "mermaidBlock", "id": "mmd_cli", "attrs": map[string]any{"code": "flowchart TD\n  A --> B"}},
			},
		},
	})
	if isErr {
		t.Fatalf("headless doc_create mermaid failed: %v", mermaidOut)
	}
	mermaidDocID := mermaidOut["doc_id"].(string)
	exportOut := filepath.Join(t.TempDir(), "headless.docx")
	expRes, _, isErr := proc.tool(mcp.ToolDocExport, map[string]any{
		"doc_ids":  []any{mermaidDocID},
		"format":   "docx",
		"out_path": exportOut,
	})
	if isErr {
		t.Fatalf("headless doc_export docx failed: %v", expRes)
	}
	if expRes["mermaid_degraded"] != true || expRes["mermaid_renderer_available"] != false || expRes["mermaid_rendered"].(float64) != 0 {
		t.Fatalf("headless doc_export mermaid fields = %v", expRes)
	}
	if guidance, _ := expRes["mermaid_guidance"].(string); !strings.Contains(strings.ToLower(guidance), "gui") {
		t.Fatalf("headless doc_export mermaid guidance = %q", guidance)
	}
	if _, err := os.Stat(exportOut); err != nil {
		t.Fatalf("headless export output missing: %v", err)
	}

	proc.finish()
	stderr := proc.stderr.String()
	if !strings.Contains(stderr, "using headless mode") || !strings.Contains(stderr, "headless mode: active vault") {
		t.Fatalf("stderr missing headless fallback logs: %s", stderr)
	}
	if strings.Contains(stderr, "proxying stdio MCP") {
		t.Fatalf("stale descriptor unexpectedly used proxy mode: %s", stderr)
	}

	// Headless mode opened the vault index in SQLite WAL mode.
	idxPath := filepath.Join(root, ".vault", vault.IndexDBFilename)
	if _, err := os.Stat(idxPath); err != nil {
		t.Fatalf("headless did not create index db: %v", err)
	}
	db, err := vault.OpenIndexDB(ctx, idxPath)
	if err != nil {
		t.Fatalf("OpenIndexDB: %v", err)
	}
	mode, err := db.JournalMode(ctx)
	_ = db.Close()
	if err != nil || mode != "wal" {
		t.Fatalf("headless index journal_mode = %q err=%v, want wal", mode, err)
	}
}

func TestRunCLIUsage(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := mcp.RunCLI(nil, strings.NewReader(""), &out, &errBuf); code != 2 {
		t.Fatalf("RunCLI(nil) code = %d, want 2", code)
	}
	if out.Len() != 0 || !strings.Contains(errBuf.String(), "usage") {
		t.Fatalf("RunCLI(nil) out=%q err=%q", out.String(), errBuf.String())
	}
	if code := mcp.RunCLI([]string{"mcp", "extra"}, strings.NewReader(""), &out, &errBuf); code != 2 {
		t.Fatalf("RunCLI(extra) code = %d, want 2", code)
	}
}

func TestStdioHeadlessNoVaultReturnsNoActiveVault(t *testing.T) {
	runtimeDir := t.TempDir()
	appSupportDir := t.TempDir()
	proc := startStdioHelper(t, runtimeDir, appSupportDir)
	proc.rpc("initialize", map[string]any{"protocolVersion": "2025-03-26"})
	out, _, isErr := proc.tool(mcp.ToolDocRead, map[string]any{"doc_id": "whatever"})
	if !isErr || out["code"] != "no_active_vault" {
		t.Fatalf("headless without vault doc_read = %v isError=%v", out, isErr)
	}
	uiOut, _, isErr := proc.tool(mcp.ToolUIOpenDoc, map[string]any{"doc_id": "whatever"})
	if !isErr || uiOut["code"] != "ui_unavailable" {
		t.Fatalf("headless without vault ui_open_doc = %v isError=%v", uiOut, isErr)
	}
	proc.finish()
}
