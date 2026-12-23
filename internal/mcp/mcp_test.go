package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/mcp"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

type mcpFixture struct {
	t          *testing.T
	ctx        context.Context
	app        *app.App
	vault      *vault.Vault
	root       string
	server     *mcp.Server
	descriptor mcp.RuntimeDescriptor
	client     *http.Client
}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	runtimeDir := t.TempDir()
	srv, err := mcp.NewServer(mcp.ServerOptions{App: a, RuntimeDir: runtimeDir})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	desc, err := mcp.LoadRuntimeDescriptor(srv.DescriptorPath())
	if err != nil {
		t.Fatalf("LoadRuntimeDescriptor: %v", err)
	}
	return &mcpFixture{
		t:          t,
		ctx:        ctx,
		app:        a,
		vault:      v,
		root:       root,
		server:     srv,
		descriptor: desc,
		client:     &http.Client{Timeout: 10 * time.Second},
	}
}

func (f *mcpFixture) rawPost(body []byte, token, accept string) (*http.Response, []byte) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, f.descriptor.URL, bytes.NewReader(body))
	if err != nil {
		return nil, nil
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func (f *mcpFixture) rpc(method string, params any) (map[string]any, int) {
	f.t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		body["params"] = params
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(f.ctx, http.MethodPost, f.descriptor.URL, bytes.NewReader(raw))
	if err != nil {
		f.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+f.descriptor.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatalf("POST %s: %v", f.descriptor.URL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("HTTP status = %d, body=%s", resp.StatusCode, data)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		f.t.Fatalf("decode response: %v body=%s", err, data)
	}
	return decoded, resp.StatusCode
}

func (f *mcpFixture) notify(method string, params any) int {
	f.t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		body["params"] = params
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(f.ctx, http.MethodPost, f.descriptor.URL, bytes.NewReader(raw))
	if err != nil {
		f.t.Fatalf("new notification: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+f.descriptor.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatalf("POST notification: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(resp.Body)
	return resp.StatusCode
}

func (f *mcpFixture) tool(name string, args map[string]any) (map[string]any, map[string]any, bool) {
	f.t.Helper()
	callParams := map[string]any{"name": name}
	if args != nil {
		callParams["arguments"] = args
	}
	resp, _ := f.rpc("tools/call", callParams)
	if rpcErr, ok := resp["error"]; ok && rpcErr != nil {
		f.t.Fatalf("tools/call %s returned JSON-RPC error: %v", name, rpcErr)
	}
	res, ok := resp["result"].(map[string]any)
	if !ok {
		f.t.Fatalf("tools/call %s missing result: %v", name, resp)
	}
	isError, _ := res["isError"].(bool)
	if _, ok := res["content"].([]any); !ok {
		f.t.Fatalf("tools/call %s result.content not array: %v", name, res)
	}
	structured, _ := res["structuredContent"].(map[string]any)
	if structured == nil {
		// Some payloads (e.g. arrays) only carry content text; decode it.
		content := res["content"].([]any)
		if len(content) > 0 {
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
	return structured, res, isError
}

func (f *mcpFixture) mustTool(name string, args map[string]any) map[string]any {
	f.t.Helper()
	out, res, isErr := f.tool(name, args)
	if isErr {
		f.t.Fatalf("tool %s failed: %v (raw=%v)", name, out, res)
	}
	return out
}

func (f *mcpFixture) mustToolError(name string, args map[string]any) map[string]any {
	f.t.Helper()
	out, _, isErr := f.tool(name, args)
	if !isErr {
		f.t.Fatalf("tool %s expected error, got %v", name, out)
	}
	return out
}

func (f *mcpFixture) createDoc(t *testing.T, args map[string]any) string {
	t.Helper()
	out := f.mustTool(mcp.ToolDocCreate, args)
	id, _ := out["doc_id"].(string)
	if id == "" {
		t.Fatalf("doc_create missing doc_id: %v", out)
	}
	return id
}

func TestMCPHTTPServerAuthLoopbackDescriptorAndProtocol(t *testing.T) {
	f := newMCPFixture(t)

	// Runtime descriptor + token persistence and 0600 permissions.
	if f.descriptor.Port != f.server.Port() || f.descriptor.URL != f.server.URL() || f.descriptor.Token != f.server.Token() {
		t.Fatalf("descriptor mismatch: %+v server port=%d url=%s token=%s", f.descriptor, f.server.Port(), f.server.URL(), f.server.Token())
	}
	if f.descriptor.PID != os.Getpid() {
		t.Fatalf("descriptor pid = %d, want %d", f.descriptor.PID, os.Getpid())
	}
	if f.descriptor.VaultRoot != f.vault.Root() {
		t.Fatalf("descriptor vault_root = %q, want %q", f.descriptor.VaultRoot, f.vault.Root())
	}
	if f.descriptor.StartedAt.IsZero() {
		t.Fatalf("descriptor started_at is zero")
	}
	if len(f.descriptor.Token) != 64 {
		t.Fatalf("token length = %d, want 64", len(f.descriptor.Token))
	}
	for _, path := range []string{f.server.DescriptorPath(), f.server.TokenPath()} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("%s permissions = %o, want 600", path, perm)
		}
	}
	if !strings.HasPrefix(f.descriptor.URL, "http://127.0.0.1:") || !strings.HasSuffix(f.descriptor.URL, "/mcp") {
		t.Fatalf("descriptor URL = %q, want http://127.0.0.1:<port>/mcp", f.descriptor.URL)
	}

	// Missing or wrong Bearer token is rejected with 401.
	initBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	resp, _ := f.rawPost(initBody, "", "application/json")
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %v, want 401", resp)
	}
	resp, _ = f.rawPost(initBody, "wrong-token", "application/json")
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %v, want 401", resp)
	}

	// Non-loopback source addresses are rejected even with a valid token.
	direct := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/mcp", bytes.NewReader(initBody))
	direct.RemoteAddr = "203.0.113.7:43210"
	direct.Header.Set("Authorization", "Bearer "+f.descriptor.Token)
	rr := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rr, direct)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("non-loopback status = %d, want 403 body=%s", rr.Code, rr.Body.String())
	}
	direct.RemoteAddr = "127.0.0.1:43210"
	rr = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rr, direct)
	if rr.Code != http.StatusOK {
		t.Fatalf("loopback direct status = %d, want 200 body=%s", rr.Code, rr.Body.String())
	}

	// Initialize handshake.
	initResp, _ := f.rpc("initialize", map[string]any{"protocolVersion": "2025-03-26"})
	initResult, _ := initResp["result"].(map[string]any)
	if initResult["protocolVersion"] != "2025-03-26" {
		t.Fatalf("initialize protocolVersion = %v", initResult["protocolVersion"])
	}
	info, _ := initResult["serverInfo"].(map[string]any)
	if info["name"] != mcp.ServerName {
		t.Fatalf("serverInfo = %v", info)
	}
	if status := f.notify("notifications/initialized", nil); status != http.StatusAccepted {
		t.Fatalf("notifications/initialized status = %d, want 202", status)
	}

	// tools/list exposes exactly the core tool set.
	listResp, _ := f.rpc("tools/list", nil)
	listResult, _ := listResp["result"].(map[string]any)
	tools, _ := listResult["tools"].([]any)
	wantTools := map[string]bool{
		mcp.ToolVaultListTree: true, mcp.ToolVaultSearch: true, mcp.ToolDocGetLinks: true,
		mcp.ToolDocRead: true, mcp.ToolDocCreate: true, mcp.ToolDocUpdateMeta: true,
		mcp.ToolDocPatchBlocks: true, mcp.ToolDocUpdateText: true, mcp.ToolDocImport: true, mcp.ToolDocExport: true,
		mcp.ToolProposalList: true, mcp.ToolProposalResolve: true,
		mcp.ToolSyncStatus: true, mcp.ToolSyncTrigger: true, mcp.ToolUIOpenDoc: true, mcp.ToolUIOpenDiff: true,
	}
	if len(tools) != len(wantTools) {
		t.Fatalf("tools/list count = %d, want %d", len(tools), len(wantTools))
	}
	for _, raw := range tools {
		entry, _ := raw.(map[string]any)
		name, _ := entry["name"].(string)
		if !wantTools[name] {
			t.Fatalf("unexpected tool %q", name)
		}
		if entry["description"] == "" || entry["inputSchema"] == nil {
			t.Fatalf("tool %q missing description/inputSchema: %v", name, entry)
		}
	}

	// SSE Accept compatibility.
	rawList, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/list"})
	sseResp, sseBody := f.rawPost(rawList, f.descriptor.Token, "text/event-stream")
	if sseResp == nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %v", sseResp)
	}
	if ct := sseResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE content-type = %q", ct)
	}
	if !strings.Contains(string(sseBody), "event: message") || !strings.Contains(string(sseBody), "data: {") {
		t.Fatalf("SSE body malformed: %s", sseBody)
	}

	// JSON-RPC error codes.
	badResp, _ := f.rpc("unknown/method", nil)
	errObj, _ := badResp["error"].(map[string]any)
	if errObj == nil || int(errObj["code"].(float64)) != -32601 {
		t.Fatalf("unknown method error = %v", badResp)
	}
	unknownToolResp, _ := f.rpc("tools/call", map[string]any{"name": "no_such_tool", "arguments": map[string]any{}})
	if unknownToolResp["error"] == nil {
		t.Fatalf("unknown tool should return JSON-RPC error: %v", unknownToolResp)
	}
	badStatus, badBody := f.rawPost([]byte("{not json"), f.descriptor.Token, "application/json")
	if badStatus == nil || badStatus.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %v body=%s", badStatus, badBody)
	}
	var parseErr map[string]any
	_ = json.Unmarshal(badBody, &parseErr)
	if e, _ := parseErr["error"].(map[string]any); e == nil || int(e["code"].(float64)) != -32700 {
		t.Fatalf("parse error response = %s", badBody)
	}

	// Unknown/method GET on /mcp rejected.
	getReq, _ := http.NewRequest(http.MethodGet, f.descriptor.URL, nil)
	getReq.Header.Set("Authorization", "Bearer "+f.descriptor.Token)
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatalf("GET /mcp: %v", err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d, want 405", getResp.StatusCode)
	}

	// Closing removes the descriptor but preserves the token for restart.
	token := f.descriptor.Token
	runtimeDir := filepath.Dir(f.server.DescriptorPath())
	if err := f.server.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(f.server.DescriptorPath()); !os.IsNotExist(err) {
		t.Fatalf("descriptor still exists after Close: %v", err)
	}
	srv2, err := mcp.NewServer(mcp.ServerOptions{App: f.app, RuntimeDir: runtimeDir})
	if err != nil {
		t.Fatalf("NewServer restart: %v", err)
	}
	if err := srv2.Start(context.Background()); err != nil {
		t.Fatalf("Start restart: %v", err)
	}
	defer srv2.Close(context.Background())
	if srv2.Token() != token {
		t.Fatalf("token changed across restart: old=%s new=%s", token, srv2.Token())
	}
	desc2, err := mcp.LoadRuntimeDescriptor(srv2.DescriptorPath())
	if err != nil || desc2.Token != token {
		t.Fatalf("restarted descriptor = %+v err=%v", desc2, err)
	}
}

func findBlockByType(node any, blockType string) map[string]any {
	switch typed := node.(type) {
	case map[string]any:
		if t, _ := typed["type"].(string); t == blockType {
			return typed
		}
		for _, v := range typed {
			if found := findBlockByType(v, blockType); found != nil {
				return found
			}
		}
	case []any:
		for _, v := range typed {
			if found := findBlockByType(v, blockType); found != nil {
				return found
			}
		}
	}
	return nil
}

func TestMCPCoreToolsTreeSearchReadCreateLinksAndMeta(t *testing.T) {
	f := newMCPFixture(t)

	folder := f.mustTool(mcp.ToolDocCreate, map[string]any{"title": "Folder", "kind": "folder", "tags": []any{"root"}})
	folderID := folder["doc_id"].(string)
	if folder["kind"] != "folder" || folder["rev"].(float64) != 1 {
		t.Fatalf("folder doc_create = %v", folder)
	}

	mdDoc := "# 标题\n\n中文词组内容第一段。\n\n## 第二节\n\n中文词组第二段。\n"
	docAOut := f.mustTool(mcp.ToolDocCreate, map[string]any{
		"title":     "中文文档",
		"parent_id": folderID,
		"tags":      []any{"go", "cn"},
		"markdown":  mdDoc,
	})
	docA := docAOut["doc_id"].(string)
	if docAOut["kind"] != "document" || docAOut["content_hash"] == "" || docAOut["rev"].(float64) != 1 {
		t.Fatalf("doc_create markdown result = %v", docAOut)
	}

	docB := f.createDoc(t, map[string]any{"title": "Target Doc", "markdown": "target body"})
	linkSourceOut := f.mustTool(mcp.ToolDocCreate, map[string]any{
		"title":    "Link Source",
		"markdown": "参见 [Target](kdoc://doc/" + docB + ")\n\n附带文字",
	})
	linkSource := linkSourceOut["doc_id"].(string)

	// Invalid create inputs are rejected.
	badFolder := f.mustToolError(mcp.ToolDocCreate, map[string]any{"title": "Bad Folder", "kind": "folder", "markdown": "x"})
	if badFolder["code"] != "invalid_arguments" {
		t.Fatalf("folder with markdown error = %v", badFolder)
	}
	badKdoc := f.mustToolError(mcp.ToolDocCreate, map[string]any{
		"title": "Bad KDoc",
		"kdoc":  map[string]any{"schema": "kdoc", "version": 1, "type": "document", "content": []any{map[string]any{"type": "paragraph", "id": "p"}}},
	})
	if badKdoc["code"] != "invalid_document" || badKdoc["issues"] == nil {
		t.Fatalf("invalid kdoc error = %v", badKdoc)
	}

	// Deleted node for include_deleted filter.
	deletedDoc := f.createDoc(t, map[string]any{"title": "Deleted Doc", "markdown": "to delete"})
	if _, err := f.app.DeleteNode(f.ctx, deletedDoc); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	// vault_list_tree returns lightweight metadata only.
	tree := f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	nodes, _ := tree["nodes"].([]any)
	if len(nodes) < 4 {
		t.Fatalf("list_tree nodes = %v", tree)
	}
	for _, raw := range nodes {
		node := raw.(map[string]any)
		if _, hasKdoc := node["kdoc"]; hasKdoc {
			t.Fatalf("list_tree leaked kdoc body: %v", node)
		}
		if node["id"] == deletedDoc {
			t.Fatalf("list_tree included deleted node by default")
		}
		if node["id"] == folderID && (node["kind"] != "folder" || node["rev"].(float64) != 1) {
			t.Fatalf("folder metadata = %v", node)
		}
	}
	children := f.mustTool(mcp.ToolVaultListTree, map[string]any{"parent_id": folderID})
	childNodes := children["nodes"].([]any)
	if len(childNodes) != 1 || childNodes[0].(map[string]any)["id"] != docA {
		t.Fatalf("parent_id filter = %v", children)
	}
	rootNodes := f.mustTool(mcp.ToolVaultListTree, map[string]any{"parent_id": nil})
	for _, raw := range rootNodes["nodes"].([]any) {
		if raw.(map[string]any)["id"] == docA {
			t.Fatalf("root filter should not include child doc")
		}
	}
	tagged := f.mustTool(mcp.ToolVaultListTree, map[string]any{"tag": "go"})
	taggedNodes := tagged["nodes"].([]any)
	if len(taggedNodes) != 1 || taggedNodes[0].(map[string]any)["id"] != docA {
		t.Fatalf("tag filter = %v", tagged)
	}
	withDeleted := f.mustTool(mcp.ToolVaultListTree, map[string]any{"include_deleted": true})
	foundDeleted := false
	for _, raw := range withDeleted["nodes"].([]any) {
		n := raw.(map[string]any)
		if n["id"] == deletedDoc {
			foundDeleted = true
			if n["deleted"] != true {
				t.Fatalf("deleted node metadata = %v", n)
			}
		}
	}
	if !foundDeleted {
		t.Fatalf("include_deleted=true did not include deleted node")
	}

	// vault_search returns highlighted block hits with block IDs.
	search := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "中文词组", "tags": []any{"cn"}, "limit": 5})
	results, _ := search["results"].([]any)
	if len(results) == 0 {
		t.Fatalf("vault_search returned no results: %v", search)
	}
	hit := results[0].(map[string]any)
	if hit["doc_id"] != docA || hit["block_id"] == "" || hit["top_level_block_id"] == "" {
		t.Fatalf("search hit missing block ids: %v", hit)
	}
	if !strings.Contains(hit["snippet"].(string), "<mark>") || strings.Contains(hit["plain_snippet"].(string), "<mark>") {
		t.Fatalf("search snippet highlight mismatch: %v", hit)
	}
	limited := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "中文词组", "limit": 1})
	if len(limited["results"].([]any)) != 1 {
		t.Fatalf("limit=1 results = %v", limited)
	}

	// doc_get_links returns outlinks and backlinks.
	links := f.mustTool(mcp.ToolDocGetLinks, map[string]any{"doc_id": linkSource})
	outlinks, _ := links["outlinks"].([]any)
	if len(outlinks) == 0 || outlinks[0].(map[string]any)["doc_id"] != docB {
		t.Fatalf("outlinks = %v", links)
	}
	backlinks := f.mustTool(mcp.ToolDocGetLinks, map[string]any{"doc_id": docB})
	back, _ := backlinks["backlinks"].([]any)
	if len(back) == 0 || back[0].(map[string]any)["doc_id"] != linkSource {
		t.Fatalf("backlinks = %v", backlinks)
	}

	// doc_read markdown_annotated / outline / kdoc_json + BlockIDFilter.
	read := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": docA})
	if read["doc_id"] != docA || read["rev"].(float64) != 1 || read["format"] != "markdown_annotated" {
		t.Fatalf("doc_read metadata = %v", read)
	}
	annotated := read["content"].(string)
	if !strings.Contains(annotated, "<!-- id=") || !strings.Contains(annotated, "中文词组内容第一段") {
		t.Fatalf("markdown_annotated content = %q", annotated)
	}
	linkRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": linkSource})
	if !strings.Contains(linkRead["content"].(string), "kdoc://doc/"+docB) {
		t.Fatalf("annotated markdown missing kdoc:// URI: %q", linkRead["content"])
	}

	kdocRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": docA, "format": "kdoc_json"})
	kdocBody, _ := kdocRead["content"].(map[string]any)
	if kdocBody["schema"] != "kdoc" {
		t.Fatalf("kdoc_json content = %v", kdocBody)
	}
	contentBlocks := kdocBody["content"].([]any)
	firstParagraph := findBlockByType(contentBlocks, "paragraph")
	if firstParagraph == nil {
		t.Fatalf("kdoc_json missing paragraph blocks: %v", kdocBody)
	}
	firstID := firstParagraph["id"].(string)
	filtered := f.mustTool(mcp.ToolDocRead, map[string]any{
		"doc_id":    docA,
		"format":    "markdown_annotated",
		"block_ids": []any{firstID},
	})
	filteredMD := filtered["content"].(string)
	if !strings.Contains(filteredMD, "<!-- id="+firstID+" -->") {
		t.Fatalf("filtered markdown missing anchor for %s: %q", firstID, filteredMD)
	}
	if strings.Contains(filteredMD, "中文词组第二段") {
		t.Fatalf("BlockIDFilter did not exclude unrelated block: %q", filteredMD)
	}
	filteredJSON := f.mustTool(mcp.ToolDocRead, map[string]any{
		"doc_id":    docA,
		"format":    "kdoc_json",
		"block_ids": []any{firstID},
	})
	filteredBody := filteredJSON["content"].(map[string]any)
	if len(filteredBody["content"].([]any)) != 1 {
		t.Fatalf("kdoc_json filter content = %v", filteredBody)
	}
	outline := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": docA, "format": "outline"})
	headings, _ := outline["content"].([]any)
	if len(headings) < 2 {
		t.Fatalf("outline headings = %v", outline)
	}
	firstHeading := headings[0].(map[string]any)
	if firstHeading["block_id"] == "" || firstHeading["text"] != "标题" || firstHeading["level"].(float64) != 1 {
		t.Fatalf("outline first heading = %v", firstHeading)
	}
	// Folder read is rejected.
	folderRead := f.mustToolError(mcp.ToolDocRead, map[string]any{"doc_id": folderID})
	if folderRead["code"] != "not_a_document" {
		t.Fatalf("folder doc_read error = %v", folderRead)
	}

	// doc_update_meta default apply.
	meta := f.mustTool(mcp.ToolDocUpdateMeta, map[string]any{
		"doc_id":     docA,
		"title":      "中文文档改名",
		"tags":       []any{"go", "renamed"},
		"sort_order": 42,
	})
	if meta["title"] != "中文文档改名" || meta["rev"].(float64) != 2 || meta["content_hash"] != docAOut["content_hash"] {
		t.Fatalf("doc_update_meta apply = %v", meta)
	}
	moved := f.mustTool(mcp.ToolDocUpdateMeta, map[string]any{"doc_id": docA, "parent_id": nil})
	if moved["parent_id"] != nil || moved["rev"].(float64) != 3 {
		t.Fatalf("doc_update_meta move root = %v", moved)
	}

	// doc_update_meta propose -> proposal_list -> resolve accept.
	propose := f.mustTool(mcp.ToolDocUpdateMeta, map[string]any{
		"doc_id": docA,
		"title":  "Meta Proposal Title",
		"mode":   "propose",
	})
	proposalSummary, _ := propose["proposal"].(map[string]any)
	propID, _ := proposalSummary["id"].(string)
	if propID == "" || propose["mode"] != "propose" || proposalSummary["kind"] != "meta" {
		t.Fatalf("meta propose = %v", propose)
	}
	listed := f.mustTool(mcp.ToolProposalList, map[string]any{"doc_id": docA})
	props, _ := listed["proposals"].([]any)
	if len(props) != 1 || props[0].(map[string]any)["id"] != propID {
		t.Fatalf("proposal_list meta = %v", listed)
	}
	resolved := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": propID, "action": "accept"})
	if resolved["status"] != "accepted" || resolved["rev"].(float64) != 4 {
		t.Fatalf("meta resolve = %v", resolved)
	}
	node, err := f.app.GetNode(f.ctx, docA)
	if err != nil || node.Title != "Meta Proposal Title" {
		t.Fatalf("node after meta resolve = %+v err=%v", node, err)
	}
	listed = f.mustTool(mcp.ToolProposalList, map[string]any{})
	if len(listed["proposals"].([]any)) != 0 {
		t.Fatalf("proposal not cleared after accept: %v", listed)
	}
}

func TestMCPPatchProposalsStaleAndStructuralErrors(t *testing.T) {
	f := newMCPFixture(t)
	docID := f.createDoc(t, map[string]any{
		"title":    "Patch Doc",
		"markdown": "第一段\n\n第二段\n",
	})
	node, err := f.app.GetNode(f.ctx, docID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if node.Rev != 1 {
		t.Fatalf("initial rev = %d", node.Rev)
	}

	// Propose an insert_after; document must stay unchanged.
	propOut := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   docID,
		"base_rev": node.Rev,
		"ops": []any{
			map[string]any{"op": "insert_after", "target_block_id": "b_imp_1", "markdown": "新增段落"},
		},
	})
	if propOut["mode"] != "propose" {
		t.Fatalf("patch propose result = %v", propOut)
	}
	propSummary := propOut["proposal"].(map[string]any)
	propID := propSummary["id"].(string)
	if propID == "" || propSummary["status"] != "pending" || propSummary["base_rev"].(float64) != 1 {
		t.Fatalf("proposal summary = %v", propSummary)
	}
	if _, hasTarget := propSummary["target"]; hasTarget {
		t.Fatalf("proposal summary should not include full target kdoc")
	}
	afterPropose, _ := f.app.GetNode(f.ctx, docID)
	if afterPropose.Rev != 1 || strings.Contains(mustMarkdown(t, f, docID), "新增段落") {
		t.Fatalf("propose modified document: rev=%d", afterPropose.Rev)
	}
	// Proposal file persisted under .vault/proposals with mode 0600.
	propPath := filepath.Join(f.vault.RuntimeDir(), "proposals", propID+".json")
	info, err := os.Stat(propPath)
	if err != nil {
		t.Fatalf("proposal file missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("proposal file perm = %o, want 600", info.Mode().Perm())
	}
	rawProp, _ := os.ReadFile(propPath)
	var persisted map[string]any
	if err := json.Unmarshal(rawProp, &persisted); err != nil {
		t.Fatalf("decode proposal file: %v", err)
	}
	if persisted["doc_id"] != docID || persisted["base_rev"].(float64) != 1 || persisted["status"] != "pending" ||
		persisted["target"] == nil || persisted["ops"] == nil || persisted["created_at"] == nil {
		t.Fatalf("persisted proposal = %v", persisted)
	}

	// proposal_list includes it.
	listed := f.mustTool(mcp.ToolProposalList, map[string]any{})
	props := listed["proposals"].([]any)
	if len(props) != 1 || props[0].(map[string]any)["id"] != propID || props[0].(map[string]any)["stale"] != false {
		t.Fatalf("proposal_list = %v", listed)
	}

	// Accept fresh proposal writes target doc, bumps rev/hash, clears proposal.
	accepted := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": propID, "action": "accept"})
	if accepted["status"] != "accepted" || accepted["rev"].(float64) != 2 || accepted["content_hash"] == "" {
		t.Fatalf("proposal accept = %v", accepted)
	}
	mdAfter := mustMarkdown(t, f, docID)
	if !strings.Contains(mdAfter, "新增段落") {
		t.Fatalf("accepted target not persisted: %q", mdAfter)
	}
	if _, err := os.Stat(propPath); !os.IsNotExist(err) {
		t.Fatalf("proposal file still exists after accept: %v", err)
	}
	listed = f.mustTool(mcp.ToolProposalList, map[string]any{})
	if len(listed["proposals"].([]any)) != 0 {
		t.Fatalf("proposal_list not empty after accept: %v", listed)
	}

	// Reject flow leaves document untouched and clears proposal.
	node2, _ := f.app.GetNode(f.ctx, docID)
	rejectProp := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   docID,
		"base_rev": node2.Rev,
		"ops": []any{
			map[string]any{"op": "insert_after", "target_block_id": "b_imp_1", "markdown": "拒绝段落"},
		},
	})
	rejectID := rejectProp["proposal"].(map[string]any)["id"].(string)
	rejected := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": rejectID, "action": "reject"})
	if rejected["status"] != "rejected" {
		t.Fatalf("reject result = %v", rejected)
	}
	if strings.Contains(mustMarkdown(t, f, docID), "拒绝段落") {
		t.Fatalf("rejected proposal modified document")
	}

	// Stale base_rev is rejected for propose and apply.
	staleCreate := f.mustToolError(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   docID,
		"base_rev": 1,
		"ops": []any{
			map[string]any{"op": "insert_after", "target_block_id": "b_imp_1", "markdown": "x"},
		},
	})
	if staleCreate["code"] != "stale_base_rev" || staleCreate["current_rev"].(float64) != 2 {
		t.Fatalf("stale patch propose error = %v", staleCreate)
	}
	staleApply := f.mustToolError(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   docID,
		"base_rev": 1,
		"mode":     "apply",
		"ops": []any{
			map[string]any{"op": "insert_after", "target_block_id": "b_imp_1", "markdown": "x"},
		},
	})
	if staleApply["code"] != "stale_base_rev" {
		t.Fatalf("stale patch apply error = %v", staleApply)
	}

	// Stale proposal conflict: local edit after propose -> accept returns stale
	// requires_merge=true and never overwrites; merged_kdoc resolves manually.
	baseNode, _ := f.app.GetNode(f.ctx, docID)
	stalePropOut := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   docID,
		"base_rev": baseNode.Rev,
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "b_imp_1", "markdown": "提案目标文本"},
		},
	})
	stalePropID := stalePropOut["proposal"].(map[string]any)["id"].(string)
	localDoc := sampleKDoc("本地最新文本")
	if _, err := f.app.UpdateDocument(f.ctx, docID, localDoc); err != nil {
		t.Fatalf("local UpdateDocument: %v", err)
	}
	staleRes := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": stalePropID, "action": "accept"})
	if staleRes["status"] != "stale" || staleRes["stale"] != true || staleRes["requires_merge"] != true ||
		staleRes["current_rev"].(float64) != float64(baseNode.Rev+1) {
		t.Fatalf("stale proposal resolve = %v", staleRes)
	}
	if got := mustMarkdown(t, f, docID); !strings.Contains(got, "本地最新文本") || strings.Contains(got, "提案目标文本") {
		t.Fatalf("stale accept overwrote local doc: %q", got)
	}
	stillListed := f.mustTool(mcp.ToolProposalList, map[string]any{})
	stillProps := stillListed["proposals"].([]any)
	if len(stillProps) != 1 || stillProps[0].(map[string]any)["stale"] != true {
		t.Fatalf("stale proposal not retained/stale in list: %v", stillListed)
	}
	// Invalid merged KDoc is rejected and leaves state untouched.
	invalidMerged := f.mustToolError(mcp.ToolProposalResolve, map[string]any{
		"proposal_id":  stalePropID,
		"action":       "accept",
		"merged_kdoc":  map[string]any{"schema": "kdoc", "version": 1, "type": "document", "content": []any{map[string]any{"type": "paragraph", "id": "p1"}}},
		"expected_rev": baseNode.Rev + 1,
	})
	if invalidMerged["code"] != "invalid_document" {
		t.Fatalf("invalid merged kdoc error = %v", invalidMerged)
	}
	// Valid manual merge persists merged KDoc at expected rev and clears proposal.
	mergedOut := f.mustTool(mcp.ToolProposalResolve, map[string]any{
		"proposal_id":  stalePropID,
		"action":       "accept",
		"merged_kdoc":  sampleKDoc("人工合并文本"),
		"expected_rev": baseNode.Rev + 1,
	})
	if mergedOut["status"] != "accepted" || mergedOut["merged"] != true || mergedOut["rev"].(float64) != float64(baseNode.Rev+2) {
		t.Fatalf("merged resolve = %v", mergedOut)
	}
	if got := mustMarkdown(t, f, docID); !strings.Contains(got, "人工合并文本") {
		t.Fatalf("merged markdown = %q", got)
	}

	// Structural shell error pass-through (protected tableCell target).
	tableDoc := f.createDoc(t, map[string]any{
		"title":    "Table Doc",
		"markdown": "| A | B |\n| --- | --- |\n| 1 | 2 |\n",
	})
	tableRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": tableDoc, "format": "kdoc_json"})
	tableBody := tableRead["content"].(map[string]any)
	tableBlock := findBlockByType(tableBody, "table")
	cellBlock := findBlockByType(tableBody, "tableCell")
	if tableBlock == nil || cellBlock == nil {
		t.Fatalf("table blocks missing: %v", tableBody)
	}
	tableRev := tableRead["rev"].(float64)
	shellErr := f.mustToolError(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   tableDoc,
		"base_rev": tableRev,
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": cellBlock["id"], "markdown": "cell replacement"},
		},
	})
	if shellErr["code"] != "protected_structural_node" {
		t.Fatalf("shell error code = %v (full=%v)", shellErr["code"], shellErr)
	}
	if shellErr["enclosing_block_id"] != tableBlock["id"] || shellErr["enclosing_block_type"] != "table" {
		t.Fatalf("shell self-heal fields missing: %v", shellErr)
	}
	if shellErr["issues"] == nil {
		t.Fatalf("shell error missing issues: %v", shellErr)
	}
	heal, _ := shellErr["self_heal"].(map[string]any)
	if heal == nil || heal["strategy"] != "replace_enclosing_block" || heal["enclosing_block_id"] != tableBlock["id"] {
		t.Fatalf("shell self_heal = %v", shellErr)
	}
	// Self-heal retry: replace the enclosing table container block.
	healed := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   tableDoc,
		"base_rev": tableRev,
		"mode":     "apply",
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": tableBlock["id"], "markdown": "| C | D |\n| --- | --- |\n| 3 | 4 |\n"},
		},
	})
	if healed["applied"] != true || healed["rev"].(float64) != tableRev+1 {
		t.Fatalf("self-heal retry = %v", healed)
	}
}

func sampleKDoc(text string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "p1",
				"content": []any{
					map[string]any{"type": "text", "text": text},
				},
			},
		},
	}
}

func mustMarkdown(t *testing.T, f *mcpFixture, docID string) string {
	t.Helper()
	out := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": docID})
	content, _ := out["content"].(string)
	return content
}

func TestMCPSyncToolsAndHeadlessUIErrors(t *testing.T) {
	f := newMCPFixture(t)
	srv := webtest.New()
	t.Cleanup(srv.Close)
	if _, err := f.app.ConfigureWebDAV(f.ctx, websync.WebDAVSettings{
		RemoteURL: srv.URL(),
		Username:  "alice",
		Password:  "secret",
	}); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}

	status := f.mustTool(mcp.ToolSyncStatus, nil)
	st, _ := status["status"].(map[string]any)
	if st["configured"] != true || st["bound"] != true {
		t.Fatalf("sync_status = %v", status)
	}
	if _, ok := status["conflicts"].([]any); !ok {
		t.Fatalf("sync_status conflicts not array: %v", status)
	}

	docID := f.createDoc(t, map[string]any{"title": "Sync Doc", "markdown": "sync body"})
	dry := f.mustTool(mcp.ToolSyncTrigger, map[string]any{"dry_run": true})
	if dry["dry_run"] != true || dry["triggered"] != false {
		t.Fatalf("sync_trigger dry_run = %v", dry)
	}
	if srv.Exists("nodes/" + docID + vault.NodeFileSuffix) {
		t.Fatalf("dry_run synced remote unexpectedly")
	}
	triggered := f.mustTool(mcp.ToolSyncTrigger, nil)
	if triggered["triggered"] != true {
		t.Fatalf("sync_trigger = %v", triggered)
	}
	if !srv.Exists("nodes/" + docID + vault.NodeFileSuffix) {
		t.Fatalf("sync_trigger did not push remote doc")
	}

	// Headless ui_open_* returns a clear ui_unavailable error.
	uiErr := f.mustToolError(mcp.ToolUIOpenDoc, map[string]any{"doc_id": docID})
	if uiErr["code"] != "ui_unavailable" || !strings.Contains(uiErr["message"].(string), "GUI") {
		t.Fatalf("headless ui_open_doc error = %v", uiErr)
	}
	propOut := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   docID,
		"base_rev": 1,
		"ops": []any{
			map[string]any{"op": "insert_after", "target_block_id": "b_imp_1", "markdown": "proposal"},
		},
	})
	propID := propOut["proposal"].(map[string]any)["id"].(string)
	uiDiffErr := f.mustToolError(mcp.ToolUIOpenDiff, map[string]any{"proposal_id": propID})
	if uiDiffErr["code"] != "ui_unavailable" {
		t.Fatalf("headless ui_open_diff error = %v", uiDiffErr)
	}
	// doc_id lookup of latest pending proposal also hits ui_unavailable, not proposal_not_found.
	uiDiffDocErr := f.mustToolError(mcp.ToolUIOpenDiff, map[string]any{"doc_id": docID})
	if uiDiffDocErr["code"] != "ui_unavailable" {
		t.Fatalf("headless ui_open_diff(doc_id) error = %v", uiDiffDocErr)
	}
}

func TestMCPSyncTriggerUnconfiguredReturnsStructuredError(t *testing.T) {
	f := newMCPFixture(t)
	errOut := f.mustToolError(mcp.ToolSyncTrigger, nil)
	if errOut["code"] != "sync_not_configured" {
		t.Fatalf("unconfigured sync_trigger error = %v", errOut)
	}
}
