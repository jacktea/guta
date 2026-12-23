package desktop_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
)

type searchFakeRuntime struct {
	*fakeEditorRuntime
	mu                sync.Mutex
	scrollBlockID     string
	scrollHighlightMs int
	refreshErr        error
}

func (f *searchFakeRuntime) ScrollToBlock(_ context.Context, blockID string, highlightMs int) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scrollBlockID = blockID
	f.scrollHighlightMs = highlightMs
	return true, nil
}

func (f *searchFakeRuntime) RefreshDocument(_ context.Context, doc desktop.ActiveNodePayload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refreshErr != nil {
		return f.refreshErr
	}
	f.fakeEditorRuntime.mu.Lock()
	f.fakeEditorRuntime.current = doc
	f.fakeEditorRuntime.buf = desktop.EditorBuffer{
		DocID:     doc.DocID,
		Dirty:     false,
		EditSeq:   0,
		ScrollTop: doc.ScrollTop,
		Rev:       doc.Rev,
		Kdoc:      doc.Kdoc,
	}
	f.fakeEditorRuntime.mu.Unlock()
	return nil
}

func (f *searchFakeRuntime) scrollTarget() (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.scrollBlockID, f.scrollHighlightMs
}

func desktopLinkedDoc(targetDocID, targetBlockID string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "src-p1",
				"content": []any{
					map[string]any{"type": "text", "text": "参见 "},
					map[string]any{
						"type": "text",
						"text": "目标文档",
						"marks": []any{
							map[string]any{
								"type": "documentLink",
								"attrs": map[string]any{
									"occurrenceId": "occ_desktop_1",
									"documentId":   targetDocID,
									"blockId":      targetBlockID,
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestDesktopPaletteSearchBridgeLinksAndScrollWiring(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &searchFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	state.SetWatcherDebounce(10 * time.Millisecond)
	root := filepath.Join(t.TempDir(), "desktop-search-vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer state.CloseVault()

	target, err := state.CreateDocument(ctx, "", "目标文档", map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "target-block",
				"content": []any{
					map[string]any{"type": "text", "text": "目标块 中文词组 MixedEnglish content"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument(target): %v", err)
	}
	source, err := state.CreateDocument(ctx, "", "源文档", desktopLinkedDoc(target.ID, "target-block"))
	if err != nil {
		t.Fatalf("CreateDocument(source): %v", err)
	}

	resp, err := state.SearchPalette(ctx, "中文词组")
	if err != nil {
		t.Fatalf("SearchPalette: %v", err)
	}
	var hit *vault.SearchResult
	for i := range resp.Results {
		if resp.Results[i].MatchType == "block" && resp.Results[i].BlockID == "target-block" {
			hit = &resp.Results[i]
			break
		}
	}
	if hit == nil {
		t.Fatalf("palette search missing target-block hit: %+v", resp.Results)
	}
	if hit.DocID != target.ID || hit.TopLevelBlockID != "target-block" {
		t.Fatalf("palette hit = %+v", hit)
	}
	if len(state.PaletteResults.Peek()) == 0 {
		t.Fatalf("PaletteResults signal is empty after SearchPalette")
	}
	if !strings.Contains(hit.Snippet, "<mark>中文词组</mark>") {
		t.Fatalf("palette hit snippet not highlighted: %q", hit.Snippet)
	}

	// Clicking a result opens the document tab and scrolls/highlights the exact block.
	if err := state.OpenSearchResult(ctx, *hit); err != nil {
		t.Fatalf("OpenSearchResult: %v", err)
	}
	if state.ActiveTabID.Peek() == "" {
		t.Fatalf("OpenSearchResult did not activate a tab")
	}
	active, err := state.GetActiveDocument(ctx)
	if err != nil || active.DocID != target.ID {
		t.Fatalf("GetActiveDocument after result open = %+v err=%v", active, err)
	}
	if blockID, highlightMs := rt.scrollTarget(); blockID != "target-block" || highlightMs <= 0 {
		t.Fatalf("editor scroll target = (%q,%d), want target-block highlight", blockID, highlightMs)
	}
	if state.PaletteOpen.Peek() {
		t.Fatalf("PaletteOpen still true after opening result")
	}

	bridge := desktop.NewHostBridge(state, "sample")
	bridgeResp, err := bridge.Search(ctx, vault.SearchRequest{Query: "mixedengl"})
	if err != nil {
		t.Fatalf("bridge.Search: %v", err)
	}
	foundBridge := false
	for _, r := range bridgeResp.Results {
		if r.DocID == target.ID && r.BlockID == "target-block" {
			foundBridge = true
		}
	}
	if !foundBridge {
		t.Fatalf("bridge.Search prefix missing target-block: %+v", bridgeResp.Results)
	}
	title, err := bridge.ResolveDocumentTitle(ctx, target.ID)
	if err != nil || title != "目标文档" {
		t.Fatalf("bridge.ResolveDocumentTitle = %q err=%v", title, err)
	}
	srcLinks, err := bridge.GetDocumentLinks(ctx, source.ID)
	if err != nil {
		t.Fatalf("bridge.GetDocumentLinks(source): %v", err)
	}
	if len(srcLinks.Outlinks) != 1 || srcLinks.Outlinks[0].DocID != target.ID || srcLinks.Outlinks[0].BlockID != "target-block" {
		t.Fatalf("source outlinks = %+v", srcLinks.Outlinks)
	}
	tgtLinks, err := bridge.GetDocumentLinks(ctx, target.ID)
	if err != nil {
		t.Fatalf("bridge.GetDocumentLinks(target): %v", err)
	}
	if len(tgtLinks.Backlinks) != 1 || tgtLinks.Backlinks[0].DocID != source.ID || tgtLinks.Backlinks[0].BlockID != "src-p1" {
		t.Fatalf("target backlinks = %+v", tgtLinks.Backlinks)
	}
	// Empty docID resolves against the active tab.
	activeLinks, err := bridge.GetDocumentLinks(ctx, "")
	if err != nil || activeLinks.DocID != target.ID {
		t.Fatalf("active GetDocumentLinks = %+v err=%v", activeLinks, err)
	}
	if _, err := bridge.OpenDocumentAt(ctx, source.ID, "src-p1"); err != nil {
		t.Fatalf("bridge.OpenDocumentAt: %v", err)
	}
	if blockID, _ := rt.scrollTarget(); blockID != "src-p1" {
		t.Fatalf("OpenDocumentAt scroll target = %q, want src-p1", blockID)
	}

	// Native shell renders a global search entry that opens the palette dialog.
	state.PaletteOpen.Set(false)
	testWV := &ui.TestWebView{}
	state.WebView.Set(testWV)
	tt := ui.NewTester(desktop.ShellView(state), 960, 640)
	tt.Frame()
	if err := tt.Click("快速切换 / 搜索 (⌘P)"); err != nil {
		t.Fatalf("Click Search: %v", err)
	}
	tt.Frame()
	if !state.PaletteOpen.Peek() {
		t.Fatalf("clicking Search entry did not open palette")
	}
	if _, err := state.SetPaletteQuery(ctx, "mixedengl"); err != nil {
		t.Fatalf("SetPaletteQuery: %v", err)
	}
	tt.Frame()
	if len(state.PaletteResults.Peek()) == 0 {
		t.Fatalf("palette dialog has no search results after query")
	}
	if !tt.HasText("目标文档") {
		t.Fatalf("native palette did not render result title; texts=%v", tt.Texts())
	}
}

func TestDesktopWatcherHotRefreshesCleanEditorAndSkipsDirtyOrInvalid(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &searchFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	state.SetWatcherDebounce(10 * time.Millisecond)
	root := filepath.Join(t.TempDir(), "desktop-watch-vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer state.CloseVault()

	doc, err := state.CreateDocument(ctx, "", "原始标题", testDocMapFor("p1", "旧正文 oldwatchterm"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if buf := base.buffer(); buf.DocID != doc.ID || !strings.Contains(mustJSON(t, buf.Kdoc), "oldwatchterm") {
		t.Fatalf("unexpected editor content before external change: %+v", buf)
	}

	// External process atomically replaces the node envelope with valid content.
	nodePath := filepath.Join(root, "nodes", doc.ID+".json")
	raw, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatalf("read node: %v", err)
	}
	var nodeMap map[string]any
	if err := json.Unmarshal(raw, &nodeMap); err != nil {
		t.Fatalf("decode node: %v", err)
	}
	storeExternalKDoc := func(kdoc map[string]any) map[string]any {
		ref, serr := state.App().ActiveVault().StoreKDocPayload(ctx, kdoc)
		if serr != nil {
			t.Fatalf("StoreKDocPayload: %v", serr)
		}
		return map[string]any{
			"object_id":      ref.ObjectID,
			"filename":       ref.Filename,
			"mime_type":      ref.MimeType,
			"byte_size":      ref.ByteSize,
			"schema_version": ref.SchemaVersion,
		}
	}
	nodeMap["title"] = "外部新标题"
	payload1 := storeExternalKDoc(testDocMapFor("p-ext", "外部刷新正文 newwatchterm"))
	nodeMap["payload"] = payload1
	nodeMap["content_hash"] = vault.ObjectContentHash(payload1["object_id"].(string))
	tmp := filepath.Join(root, "nodes", "external-hot.tmp")
	encoded, _ := json.MarshalIndent(nodeMap, "", "  ")
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		t.Fatalf("write tmp: %v", err)
	}
	if err := os.Rename(tmp, nodePath); err != nil {
		t.Fatalf("rename tmp: %v", err)
	}

	eventually(t, 3*time.Second, "clean editor hot refresh", func() bool {
		buf := base.buffer()
		return buf.DocID == doc.ID && buf.Rev > doc.Rev && strings.Contains(mustJSON(t, buf.Kdoc), "newwatchterm")
	})
	refreshed := base.buffer()
	savedKdoc := refreshed.Kdoc
	savedRev := refreshed.Rev
	if !strings.Contains(mustJSON(t, refreshed.Kdoc), "newwatchterm") {
		t.Fatalf("hot refreshed kdoc missing external text: %v", refreshed.Kdoc)
	}
	eventually(t, 3*time.Second, "hot refresh status", func() bool {
		return strings.Contains(state.StatusMessage.Peek(), "Externally refreshed")
	})
	// Tab metadata and editor baseline update to the new rev/title and stay clean.
	eventually(t, 3*time.Second, "tab metadata after hot refresh", func() bool {
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 1 && tabs[0].Title == "外部新标题" && tabs[0].Rev == refreshed.Rev && !tabs[0].Dirty
	})
	probe, err := state.ProbeDirtyBuffer(ctx)
	if err != nil || probe.Dirty {
		t.Fatalf("probe after watcher hot refresh = %+v err=%v, want clean", probe, err)
	}
	resp, err := state.SearchPalette(ctx, "newwatchterm")
	if err != nil || len(resp.Results) == 0 {
		t.Fatalf("index not updated after external file: resp=%+v err=%v", resp, err)
	}

	// Dirty editor buffer must NOT be overwritten by an external disk change.
	base.setBuffer(desktop.EditorBuffer{
		DocID:     doc.ID,
		Dirty:     true,
		EditSeq:   7,
		ScrollTop: 12,
		Kdoc:      testDocMapFor("p-draft", "正在输入 draftbuffer"),
	})
	raw, _ = os.ReadFile(nodePath)
	_ = json.Unmarshal(raw, &nodeMap)
	payload2 := storeExternalKDoc(testDocMapFor("p-ext2", "第二次外部修改 secondwatch"))
	nodeMap["payload"] = payload2
	nodeMap["content_hash"] = vault.ObjectContentHash(payload2["object_id"].(string))
	encoded, _ = json.MarshalIndent(nodeMap, "", "  ")
	if err := os.WriteFile(nodePath, encoded, 0o644); err != nil {
		t.Fatalf("write external dirty change: %v", err)
	}
	eventually(t, 3*time.Second, "external dirty warning status", func() bool {
		return strings.Contains(state.StatusMessage.Peek(), "kept unsaved editor buffer")
	})
	if buf := base.buffer(); !buf.Dirty || !strings.Contains(mustJSON(t, buf.Kdoc), "draftbuffer") {
		t.Fatalf("dirty editor buffer changed: %+v", buf)
	}

	// Invalid external file is ignored safely and reported as warning.
	badPath := filepath.Join(root, "nodes", "badfile.json")
	if err := os.WriteFile(badPath, []byte(`{"id":"badfile",`), 0o644); err != nil {
		t.Fatalf("write invalid external file: %v", err)
	}
	eventually(t, 3*time.Second, "invalid external file warning", func() bool {
		return len(state.WatcherWarnings()) > 0 &&
			strings.Contains(state.StatusMessage.Peek(), "external file ignored")
	})
	if _, err := state.CreateDocument(ctx, "", "Still Works", testDocMap("ok")); err != nil {
		t.Fatalf("vault broken after invalid external file: %v", err)
	}

	// Clearing dirty state back to the last-persisted baseline lets the next
	// external update hot refresh again.
	base.setBuffer(desktop.EditorBuffer{
		DocID: doc.ID,
		Dirty: false,
		Rev:   savedRev,
		Kdoc:  savedKdoc,
	})
	_ = os.Remove(badPath)
	raw, _ = os.ReadFile(nodePath)
	_ = json.Unmarshal(raw, &nodeMap)
	payload3 := storeExternalKDoc(testDocMapFor("p-ext3", "第三次外部修改 thirdwatch"))
	nodeMap["payload"] = payload3
	nodeMap["content_hash"] = vault.ObjectContentHash(payload3["object_id"].(string))
	encoded, _ = json.MarshalIndent(nodeMap, "", "  ")
	if err := os.WriteFile(nodePath, encoded, 0o644); err != nil {
		t.Fatalf("write external clean change: %v", err)
	}
	prevRev := base.buffer().Rev
	eventually(t, 3*time.Second, "second hot refresh", func() bool {
		buf := base.buffer()
		return buf.Rev > prevRev && strings.Contains(mustJSON(t, buf.Kdoc), "thirdwatch")
	})
	if !strings.Contains(mustJSON(t, base.buffer().Kdoc), "thirdwatch") {
		t.Fatalf("second hot refresh kdoc = %v", base.buffer().Kdoc)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(raw)
}
