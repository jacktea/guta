package desktop_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/mcp"
	"github.com/jacktea/gota/internal/vault"
)

type proposalFakeRuntime struct {
	*fakeEditorRuntime
	pmu   sync.Mutex
	merge desktop.ProposalMergeState
	perr  error
}

func (p *proposalFakeRuntime) ProbeProposalMerge(_ context.Context) (desktop.ProposalMergeState, error) {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	if p.perr != nil {
		return desktop.ProposalMergeState{}, p.perr
	}
	return p.merge, nil
}

func (p *proposalFakeRuntime) setProposalMerge(state desktop.ProposalMergeState) {
	p.pmu.Lock()
	p.merge = state
	p.pmu.Unlock()
}

type desktopMCPFixture struct {
	t          *testing.T
	ctx        context.Context
	state      *desktop.ShellState
	rt         *proposalFakeRuntime
	base       *fakeEditorRuntime
	srv        *mcp.Server
	descriptor mcp.RuntimeDescriptor
	client     *http.Client
}

func newDesktopMCPFixture(t *testing.T) *desktopMCPFixture {
	t.Helper()
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &proposalFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	srv, err := mcp.NewServer(mcp.ServerOptions{
		App:        state.App(),
		UI:         state,
		RuntimeDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("mcp.NewServer: %v", err)
	}
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("mcp.Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	desc, err := mcp.LoadRuntimeDescriptor(srv.DescriptorPath())
	if err != nil {
		t.Fatalf("LoadRuntimeDescriptor: %v", err)
	}
	return &desktopMCPFixture{
		t:          t,
		ctx:        ctx,
		state:      state,
		rt:         rt,
		base:       base,
		srv:        srv,
		descriptor: desc,
		client:     &http.Client{Timeout: 10 * time.Second},
	}
}

func (f *desktopMCPFixture) rpc(method string, params any) map[string]any {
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
		f.t.Fatalf("POST MCP: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("MCP HTTP status=%d body=%s", resp.StatusCode, data)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		f.t.Fatalf("decode MCP response: %v body=%s", err, data)
	}
	return decoded
}

func (f *desktopMCPFixture) tool(name string, args map[string]any) (map[string]any, bool) {
	f.t.Helper()
	params := map[string]any{"name": name}
	if args != nil {
		params["arguments"] = args
	}
	resp := f.rpc("tools/call", params)
	if resp["error"] != nil {
		f.t.Fatalf("tools/call %s rpc error: %v", name, resp["error"])
	}
	result := resp["result"].(map[string]any)
	isErr, _ := result["isError"].(bool)
	structured, _ := result["structuredContent"].(map[string]any)
	if structured == nil {
		structured = map[string]any{}
	}
	return structured, isErr
}

func (f *desktopMCPFixture) mustTool(name string, args map[string]any) map[string]any {
	f.t.Helper()
	out, isErr := f.tool(name, args)
	if isErr {
		f.t.Fatalf("tool %s failed: %v", name, out)
	}
	return out
}

func (f *desktopMCPFixture) mustToolError(name string, args map[string]any) map[string]any {
	f.t.Helper()
	out, isErr := f.tool(name, args)
	if !isErr {
		f.t.Fatalf("tool %s expected error, got %v", name, out)
	}
	return out
}

func kdocTextFromMap(m map[string]any) string {
	paras, _ := m["content"].([]any)
	if len(paras) == 0 {
		return ""
	}
	para, _ := paras[0].(map[string]any)
	content, _ := para["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

func TestDesktopMCPDocCreateDoesNotStealFocusAndOpenDoc(t *testing.T) {
	f := newDesktopMCPFixture(t)
	docA, err := f.state.CreateDocument(f.ctx, "", "Doc A", testDocMap("alpha"))
	if err != nil {
		t.Fatalf("CreateDocument A: %v", err)
	}
	tabA, err := f.state.OpenTab(f.ctx, docA.ID)
	if err != nil {
		t.Fatalf("OpenTab A: %v", err)
	}
	activeBefore := f.base.activeDocument()

	created := f.mustTool(mcp.ToolDocCreate, map[string]any{
		"title":    "Created by MCP",
		"markdown": "created body",
	})
	docBID := created["doc_id"].(string)
	if docBID == "" {
		t.Fatalf("doc_create result = %v", created)
	}
	tabs, err := f.state.ListTabs(f.ctx)
	if err != nil || len(tabs) != 1 || tabs[0].DocID != docA.ID || !tabs[0].Active {
		t.Fatalf("doc_create stole focus / changed tabs: tabs=%+v err=%v", tabs, err)
	}
	if f.state.ActiveTabID.Peek() != tabA.ID {
		t.Fatalf("active tab changed: %q want %q", f.state.ActiveTabID.Peek(), tabA.ID)
	}
	if activeAfter := f.base.activeDocument(); activeAfter.DocID != activeBefore.DocID ||
		activeAfter.Rev != activeBefore.Rev || kdocTextFromMap(activeAfter.Kdoc) != kdocTextFromMap(activeBefore.Kdoc) {
		t.Fatalf("doc_create changed active editor document: before=%+v after=%+v", activeBefore, activeAfter)
	}

	// ui_open_doc drives the shell tab and runtime.
	readJSON := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": docBID, "format": "kdoc_json"})
	body := readJSON["content"].(map[string]any)
	paragraph := findBlockByTypeTest(body, "paragraph")
	blockID := ""
	if paragraph != nil {
		blockID, _ = paragraph["id"].(string)
	}
	openOut := f.mustTool(mcp.ToolUIOpenDoc, map[string]any{"doc_id": docBID, "block_id": blockID})
	if openOut["ui_opened"] != true || openOut["opened"] != true || openOut["doc_id"] != docBID {
		t.Fatalf("ui_open_doc result = %v", openOut)
	}
	tabs, _ = f.state.ListTabs(f.ctx)
	if len(tabs) != 2 {
		t.Fatalf("tab count after ui_open_doc = %d, want 2", len(tabs))
	}
	activeDoc := ""
	for _, tab := range tabs {
		if tab.Active {
			activeDoc = tab.DocID
		}
	}
	if activeDoc != docBID || f.state.SelectedNodeID.Peek() != docBID {
		t.Fatalf("ui_open_doc did not activate doc: active=%q selected=%q", activeDoc, f.state.SelectedNodeID.Peek())
	}
	if applied := f.base.activeDocument(); applied.DocID != docBID {
		t.Fatalf("runtime not refreshed for ui_open_doc: %+v", applied)
	}
}

func findBlockByTypeTest(node any, blockType string) map[string]any {
	switch typed := node.(type) {
	case map[string]any:
		if t, _ := typed["type"].(string); t == blockType {
			return typed
		}
		for _, v := range typed {
			if found := findBlockByTypeTest(v, blockType); found != nil {
				return found
			}
		}
	case []any:
		for _, v := range typed {
			if found := findBlockByTypeTest(v, blockType); found != nil {
				return found
			}
		}
	}
	return nil
}

func TestDesktopMCPApplyActiveDocHotUpdateUndoOptionsAndStale(t *testing.T) {
	f := newDesktopMCPFixture(t)
	doc, err := f.state.CreateDocument(f.ctx, "", "Apply Doc", testDocMap("original"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := f.state.OpenTab(f.ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	applied := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   doc.ID,
		"base_rev": 1,
		"mode":     "apply",
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "AI updated"},
		},
	})
	if applied["applied"] != true || applied["rev"].(float64) != 2 || applied["editor_updated"] != true {
		t.Fatalf("apply result = %v", applied)
	}
	node, err := f.state.App().GetNode(f.ctx, doc.ID)
	nodeKdoc := readDesktopNodeKDoc(t, f.state.App().ActiveVault(), node)
	if err != nil || node.Rev != 2 || kdocTextFromMap(nodeKdoc) != "AI updated" {
		t.Fatalf("persisted node = %+v err=%v", node, err)
	}
	last := f.base.activeDocument()
	if last.DocID != doc.ID || last.Replace == nil {
		t.Fatalf("last applied payload = %+v", last)
	}
	if !last.Replace.PreserveSelection || !last.Replace.AddToHistory || last.Replace.EmitUpdate {
		t.Fatalf("replace options = %+v, want preserveSelection=true addToHistory=true emitUpdate=false", last.Replace)
	}
	if got := kdocTextFromMap(last.Kdoc); got != "AI updated" {
		t.Fatalf("editor hot-updated kdoc text = %q", got)
	}
	rawReplace, _ := json.Marshal(last.Replace)
	if !strings.Contains(string(rawReplace), `"addToHistory":true`) ||
		!strings.Contains(string(rawReplace), `"preserveSelection":true`) ||
		!strings.Contains(string(rawReplace), `"emitUpdate":false`) {
		t.Fatalf("replace JSON wire shape = %s, want camelCase fields", rawReplace)
	}

	// Stale base_rev apply rejects and does not touch the active editor.
	activeBeforeStale := f.base.activeDocument()
	stale := f.mustToolError(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   doc.ID,
		"base_rev": 1,
		"mode":     "apply",
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "stale write"},
		},
	})
	if stale["code"] != "stale_base_rev" || stale["current_rev"].(float64) != 2 {
		t.Fatalf("stale apply error = %v", stale)
	}
	if activeAfterStale := f.base.activeDocument(); activeAfterStale.DocID != activeBeforeStale.DocID ||
		activeAfterStale.Rev != activeBeforeStale.Rev ||
		kdocTextFromMap(activeAfterStale.Kdoc) != kdocTextFromMap(activeBeforeStale.Kdoc) {
		t.Fatalf("stale apply updated editor: before=%+v after=%+v", activeBeforeStale, activeAfterStale)
	}
	after, _ := f.state.App().GetNode(f.ctx, doc.ID)
	if got := kdocTextFromMap(readDesktopNodeKDoc(t, f.state.App().ActiveVault(), after)); got != "AI updated" {
		t.Fatalf("stale apply modified doc: %q", got)
	}
}

func TestDesktopProposalQueueDiffFreshStaleAndMergeConfirmation(t *testing.T) {
	f := newDesktopMCPFixture(t)
	doc, err := f.state.CreateDocument(f.ctx, "", "Proposal Doc", testDocMap("base"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := f.state.OpenTab(f.ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}

	// Propose patch -> native queue signals update automatically.
	propOut := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   doc.ID,
		"base_rev": 1,
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "proposal target"},
		},
	})
	propID := propOut["proposal"].(map[string]any)["id"].(string)
	if f.state.ProposalCount.Peek() != 1 || !strings.Contains(f.state.ProposalBanner.Peek(), "1") {
		t.Fatalf("proposal signals not updated: count=%d banner=%q", f.state.ProposalCount.Peek(), f.state.ProposalBanner.Peek())
	}
	if props := f.state.Proposals.Peek(); len(props) != 1 || props[0].ID != propID {
		t.Fatalf("Proposals signal = %+v", props)
	}

	// ui_open_diff with doc_id lookup opens proposal diff in merge view.
	diffOut := f.mustTool(mcp.ToolUIOpenDiff, map[string]any{"doc_id": doc.ID})
	if diffOut["ui_opened"] != true || diffOut["proposal_id"] != propID || diffOut["stale"] != false || diffOut["merge_open"] != true {
		t.Fatalf("ui_open_diff fresh result = %v", diffOut)
	}
	applied := f.base.activeDocument()
	if applied.ViewMode != desktop.TabViewDiff || applied.ProposalMerge == nil {
		t.Fatalf("runtime not switched to proposal diff: %+v", applied)
	}
	payload := applied.ProposalMerge
	if payload.ProposalID != propID || payload.Stale || payload.Local == nil ||
		kdocTextFromMap(payload.LocalKdoc) != "base" ||
		kdocTextFromMap(payload.TargetKdoc) != "proposal target" {
		t.Fatalf("proposal merge payload = %+v", payload)
	}
	if !f.state.ProposalDiffOpen.Peek() || f.state.ProposalMergePanel.Peek() == nil {
		t.Fatalf("native proposal diff panel not opened")
	}

	// Frontend merge result persists through ConfirmProposalMerge.
	f.rt.setProposalMerge(desktop.ProposalMergeState{
		ProposalID: propID,
		Decisions:  map[string]string{"blk-p1": "right"},
		MergedKdoc: testDocMap("merged accepted"),
	})
	mergedNode, err := f.state.ConfirmProposalMerge(f.ctx)
	if err != nil {
		t.Fatalf("ConfirmProposalMerge fresh: %v", err)
	}
	mergedKdoc := readDesktopNodeKDoc(t, f.state.App().ActiveVault(), mergedNode)
	if mergedNode == nil || mergedNode.Rev != 2 || kdocTextFromMap(mergedKdoc) != "merged accepted" {
		t.Fatalf("merged node = %+v", mergedNode)
	}
	if mergedNode.ContentHash != mustContentHash(t, mergedKdoc) {
		t.Fatalf("merged content_hash mismatch")
	}
	if f.state.ProposalDiffOpen.Peek() || f.state.ProposalMergePanel.Peek() != nil {
		t.Fatalf("proposal diff panel still open after confirm")
	}
	if f.state.ProposalCount.Peek() != 0 {
		t.Fatalf("proposal queue not cleared: count=%d", f.state.ProposalCount.Peek())
	}
	propPath := filepath.Join(f.state.App().ActiveVault().RuntimeDir(), "proposals", propID+".json")
	if _, err := os.Stat(propPath); !os.IsNotExist(err) {
		t.Fatalf("proposal file still exists after merge confirm: %v", err)
	}

	// HostBridge reject flow clears proposal and leaves document unchanged.
	bridge := desktop.NewHostBridge(f.state, "sample")
	rejectProp := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   doc.ID,
		"base_rev": 2,
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "reject target"},
		},
	})
	rejectID := rejectProp["proposal"].(map[string]any)["id"].(string)
	props, err := bridge.ListProposals(f.ctx)
	if err != nil || len(props) != 1 || props[0].ID != rejectID {
		t.Fatalf("bridge.ListProposals = %+v err=%v", props, err)
	}
	rejected, err := bridge.RejectProposal(f.ctx, rejectID)
	if err != nil || rejected.Status != "rejected" {
		t.Fatalf("bridge.RejectProposal = %+v err=%v", rejected, err)
	}
	if n, _ := f.state.App().GetNode(f.ctx, doc.ID); kdocTextFromMap(readDesktopNodeKDoc(t, f.state.App().ActiveVault(), n)) != "merged accepted" || n.Rev != 2 {
		t.Fatalf("reject modified doc: %+v", n)
	}

	// Stale proposal: local edits after propose -> MCP resolve accept returns
	// stale/requires_merge, opens diff with latest local vs proposal target, and
	// never overwrites.
	staleProp := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   doc.ID,
		"base_rev": 2,
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "stale target"},
		},
	})
	staleID := staleProp["proposal"].(map[string]any)["id"].(string)
	if _, err := f.state.App().UpdateDocument(f.ctx, doc.ID, testDocMap("local latest")); err != nil {
		t.Fatalf("local UpdateDocument: %v", err)
	}
	staleRes := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": staleID, "action": "accept"})
	if staleRes["status"] != "stale" || staleRes["requires_merge"] != true || staleRes["stale"] != true ||
		staleRes["current_rev"].(float64) != 3 || staleRes["diff_opened"] != true {
		t.Fatalf("stale resolve result = %v", staleRes)
	}
	cur, _ := f.state.App().GetNode(f.ctx, doc.ID)
	if cur.Rev != 3 || kdocTextFromMap(readDesktopNodeKDoc(t, f.state.App().ActiveVault(), cur)) != "local latest" {
		t.Fatalf("stale accept overwrote local document: %+v", cur)
	}
	staleApplied := f.base.activeDocument()
	if staleApplied.ViewMode != desktop.TabViewDiff || staleApplied.ProposalMerge == nil {
		t.Fatalf("stale accept did not open diff view: %+v", staleApplied)
	}
	sp := staleApplied.ProposalMerge
	if !sp.Stale || sp.BaseRev != 2 || sp.CurrentRev != 3 ||
		kdocTextFromMap(sp.LocalKdoc) != "local latest" ||
		kdocTextFromMap(sp.TargetKdoc) != "stale target" {
		t.Fatalf("stale proposal payload = %+v", sp)
	}
	if !f.state.ProposalDiffOpen.Peek() {
		t.Fatalf("stale accept did not open native proposal diff panel")
	}
	stillProps, _ := f.state.App().ListProposals(f.ctx)
	if len(stillProps) != 1 || stillProps[0].ID != staleID || !stillProps[0].Stale {
		t.Fatalf("stale proposal not retained: %+v", stillProps)
	}

	// Invalid merged KDoc must be rejected and must not clear the proposal.
	f.rt.setProposalMerge(desktop.ProposalMergeState{
		ProposalID: staleID,
		MergedKdoc: map[string]any{
			"schema": "kdoc", "version": 1, "type": "document",
			"content": []any{map[string]any{"type": "paragraph", "id": "p1"}},
		},
	})
	if _, err := f.state.ConfirmProposalMerge(f.ctx); err == nil {
		t.Fatalf("invalid merged KDoc should be rejected")
	}
	afterInvalid, _ := f.state.App().GetNode(f.ctx, doc.ID)
	if afterInvalid.Rev != 3 || kdocTextFromMap(readDesktopNodeKDoc(t, f.state.App().ActiveVault(), afterInvalid)) != "local latest" {
		t.Fatalf("invalid merge modified doc: %+v", afterInvalid)
	}
	if props, _ := f.state.App().ListProposals(f.ctx); len(props) != 1 {
		t.Fatalf("invalid merge cleared proposal: %+v", props)
	}

	// Valid manual merge persists and clears the stale proposal.
	f.rt.setProposalMerge(desktop.ProposalMergeState{
		ProposalID: staleID,
		Decisions:  map[string]string{"blk-p1": "right"},
		MergedKdoc: testDocMap("manual merged"),
	})
	manualNode, err := f.state.ConfirmProposalMerge(f.ctx)
	if err != nil {
		t.Fatalf("ConfirmProposalMerge stale: %v", err)
	}
	if manualNode.Rev != 4 || kdocTextFromMap(readDesktopNodeKDoc(t, f.state.App().ActiveVault(), manualNode)) != "manual merged" {
		t.Fatalf("manual merged node = %+v", manualNode)
	}
	if f.state.ProposalCount.Peek() != 0 || f.state.ProposalDiffOpen.Peek() {
		t.Fatalf("stale proposal panel/queue not cleared")
	}

	// Native AcceptProposal fresh path works too and hot-updates active editor.
	freshProp := f.mustTool(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id":   doc.ID,
		"base_rev": 4,
		"ops": []any{
			map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "native accepted"},
		},
	})
	freshID := freshProp["proposal"].(map[string]any)["id"].(string)
	acceptedRes, err := f.state.AcceptProposal(f.ctx, freshID)
	if err != nil || acceptedRes.Status != "accepted" || acceptedRes.Rev != 5 {
		t.Fatalf("state.AcceptProposal = %+v err=%v", acceptedRes, err)
	}
	lastAccepted := f.base.activeDocument()
	if lastAccepted.Replace == nil || !lastAccepted.Replace.AddToHistory || lastAccepted.Replace.EmitUpdate ||
		kdocTextFromMap(lastAccepted.Kdoc) != "native accepted" {
		t.Fatalf("native accepted editor update = %+v", lastAccepted)
	}
}

func mustContentHash(t *testing.T, kdoc map[string]any) string {
	t.Helper()
	hash, err := vault.ContentHash(kdoc)
	if err != nil {
		t.Fatalf("ContentHash: %v", err)
	}
	return hash
}
