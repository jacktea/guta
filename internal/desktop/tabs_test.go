package desktop_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
)

type fakeEditorRuntime struct {
	mu       sync.Mutex
	buf      desktop.EditorBuffer
	current  desktop.ActiveNodePayload
	probeErr error
	applyErr error
	ackErr   error
}

func (f *fakeEditorRuntime) Probe(_ context.Context) (desktop.EditorBuffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.probeErr != nil {
		return desktop.EditorBuffer{}, f.probeErr
	}
	return f.buf, nil
}

func (f *fakeEditorRuntime) ApplyDocument(_ context.Context, doc desktop.ActiveNodePayload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.applyErr != nil {
		return f.applyErr
	}
	f.current = doc
	f.buf = desktop.EditorBuffer{
		DocID:     doc.DocID,
		Dirty:     false,
		EditSeq:   0,
		ScrollTop: doc.ScrollTop,
		Rev:       doc.Rev,
		Kdoc:      doc.Kdoc,
	}
	return nil
}

func (f *fakeEditorRuntime) AckSaved(_ context.Context, docID string, editSeq, rev int64, contentHash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ackErr != nil {
		return f.ackErr
	}
	if f.buf.DocID == docID && editSeq >= f.buf.EditSeq {
		f.buf.Dirty = false
		f.buf.Rev = rev
	}
	if f.current.DocID == docID {
		f.current.Rev = rev
		if contentHash != "" {
			f.current.ContentHash = contentHash
		}
	}
	return nil
}

func (f *fakeEditorRuntime) Clear(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.buf = desktop.EditorBuffer{}
	f.current = desktop.ActiveNodePayload{}
	return nil
}

func (f *fakeEditorRuntime) setBuffer(buf desktop.EditorBuffer) {
	f.mu.Lock()
	f.buf = buf
	f.mu.Unlock()
}

func (f *fakeEditorRuntime) setProbeErr(err error) {
	f.mu.Lock()
	f.probeErr = err
	f.mu.Unlock()
}

func (f *fakeEditorRuntime) buffer() desktop.EditorBuffer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.buf
}

// activeDocument returns the current observable editor document/view state
// (content, rev, view mode, replace options) without exposing spy call history.
func (f *fakeEditorRuntime) activeDocument() desktop.ActiveNodePayload {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current
}

func testDocMap(text string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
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

func testDocMapFor(blockID, text string) map[string]any {
	doc := testDocMap(text)
	doc["content"].([]any)[0].(map[string]any)["id"] = blockID
	return doc
}

func setupTabState(t *testing.T) (context.Context, *desktop.ShellState, *fakeEditorRuntime, vault.Node, vault.Node) {
	t.Helper()
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	docA, err := state.CreateDocument(ctx, "", "Doc A", testDocMap("Alpha"))
	if err != nil {
		t.Fatalf("CreateDocument(A): %v", err)
	}
	docB, err := state.CreateDocument(ctx, "", "Doc B", testDocMap("Beta"))
	if err != nil {
		t.Fatalf("CreateDocument(B): %v", err)
	}
	return ctx, state, rt, docA, docB
}

func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTabsOpenSwitchRestoreScrollAndClose(t *testing.T) {
	ctx, state, rt, docA, docB := setupTabState(t)

	tabA, err := state.OpenTab(ctx, docA.ID)
	if err != nil {
		t.Fatalf("OpenTab(A): %v", err)
	}
	if tabA.ID == "" || tabA.DocID != docA.ID || !tabA.Active || tabA.ViewMode != desktop.TabViewEditor {
		t.Fatalf("tabA = %+v", tabA)
	}
	if state.ActiveTabID.Peek() != tabA.ID {
		t.Fatalf("ActiveTabID signal = %q, want %q", state.ActiveTabID.Peek(), tabA.ID)
	}
	applied := rt.activeDocument()
	if !applied.HasDocument || applied.DocID != docA.ID || applied.Kdoc == nil || applied.ScrollTop != 0 {
		t.Fatalf("applied doc A = %+v", applied)
	}

	// Simulate the user scrolled doc A before switching to B.
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: false, ScrollTop: 240, Kdoc: testDocMap("Alpha")})
	tabB, err := state.OpenTab(ctx, docB.ID)
	if err != nil {
		t.Fatalf("OpenTab(B): %v", err)
	}
	if tabB.DocID != docB.ID || !tabB.Active {
		t.Fatalf("tabB = %+v", tabB)
	}
	applied = rt.activeDocument()
	if applied.DocID != docB.ID || applied.ScrollTop != 0 {
		t.Fatalf("applied doc B = %+v, want B at scroll 0", applied)
	}
	tabs, _ := state.ListTabs(ctx)
	if len(tabs) != 2 || tabs[0].DocID != docA.ID || tabs[0].ScrollTop != 240 || tabs[0].Active || !tabs[1].Active {
		t.Fatalf("tabs after open B = %+v", tabs)
	}

	// Scroll doc B and switch back to A: B scroll captured, A scroll restored.
	rt.setBuffer(desktop.EditorBuffer{DocID: docB.ID, Dirty: false, ScrollTop: 75, Kdoc: testDocMap("Beta")})
	if _, err := state.ActivateTab(ctx, tabA.ID); err != nil {
		t.Fatalf("ActivateTab(A): %v", err)
	}
	applied = rt.activeDocument()
	if applied.DocID != docA.ID || applied.ScrollTop != 240 {
		t.Fatalf("applied restored A = %+v, want scroll 240", applied)
	}
	tabs, _ = state.ListTabs(ctx)
	if len(tabs) != 2 || tabs[0].DocID != docA.ID || !tabs[0].Active || tabs[1].ScrollTop != 75 {
		t.Fatalf("tabs after activate A = %+v", tabs)
	}

	// Explicit scroll updates persist in tab metadata.
	if err := state.UpdateTabScroll(ctx, docA.ID, 333); err != nil {
		t.Fatalf("UpdateTabScroll: %v", err)
	}
	tabs, _ = state.ListTabs(ctx)
	if tabs[0].ScrollTop != 333 {
		t.Fatalf("updated scroll = %v, want 333", tabs[0].ScrollTop)
	}

	// Closing the active tab selects the neighbor and applies it to the same runtime.
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: false, ScrollTop: 333, Kdoc: testDocMap("Alpha")})
	next, err := state.CloseTab(ctx, tabA.ID)
	if err != nil {
		t.Fatalf("CloseTab(A): %v", err)
	}
	if next.DocID != docB.ID || !next.Active {
		t.Fatalf("close active next = %+v, want B active", next)
	}
	applied = rt.activeDocument()
	if applied.DocID != docB.ID || applied.ScrollTop != 75 {
		t.Fatalf("applied doc after close = %+v, want B scroll 75", applied)
	}

	// Closing the last tab clears the editor runtime.
	if _, err := state.CloseTab(ctx, tabB.ID); err != nil {
		t.Fatalf("CloseTab(B): %v", err)
	}
	tabs, _ = state.ListTabs(ctx)
	if len(tabs) != 0 || state.ActiveTabID.Peek() != "" {
		t.Fatalf("tabs after closing last = %+v active=%q", tabs, state.ActiveTabID.Peek())
	}
	if rt.activeDocument().HasDocument || rt.buffer().DocID != "" {
		t.Fatalf("expected editor cleared after closing last tab: doc=%+v buf=%+v", rt.activeDocument(), rt.buffer())
	}
}

func TestAutosaveDebouncePersistsDirtyBuffer(t *testing.T) {
	ctx, state, rt, docA, _ := setupTabState(t)
	state.SetAutosaveDelay(100 * time.Millisecond)

	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")

	draft1 := testDocMapFor("p1", "Draft one")
	rt.setBuffer(desktop.EditorBuffer{
		DocID: docA.ID, Dirty: true, EditSeq: 1, ScrollTop: 12, Kdoc: draft1,
	})
	if err := bridge.NotifyEditorDirty(ctx, docA.ID); err != nil {
		t.Fatalf("NotifyEditorDirty 1: %v", err)
	}

	// Second edit within the debounce window resets the timer and coalesces saves.
	time.Sleep(20 * time.Millisecond)
	draft2 := testDocMapFor("p1", "Draft two")
	rt.setBuffer(desktop.EditorBuffer{
		DocID: docA.ID, Dirty: true, EditSeq: 2, ScrollTop: 18, Kdoc: draft2,
	})
	if err := bridge.NotifyEditorDirty(ctx, docA.ID); err != nil {
		t.Fatalf("NotifyEditorDirty 2: %v", err)
	}

	node, err := state.App().GetNode(ctx, docA.ID)
	if err != nil {
		t.Fatalf("GetNode before debounce: %v", err)
	}
	if node.Rev != 1 {
		t.Fatalf("debounce fired too early: rev=%d, want 1", node.Rev)
	}

	eventually(t, 2*time.Second, "autosave to persist draft", func() bool {
		node, err := state.App().GetNode(ctx, docA.ID)
		return err == nil && node.Rev == 2
	})
	node, err = state.App().GetNode(ctx, docA.ID)
	if err != nil {
		t.Fatalf("GetNode after autosave: %v", err)
	}
	wantHash, err := vault.ContentHash(draft2)
	if err != nil {
		t.Fatalf("ContentHash: %v", err)
	}
	if node.ContentHash != wantHash {
		t.Fatalf("content_hash = %q, want %q", node.ContentHash, wantHash)
	}
	wantFileHash, err := vault.FileSHA256(node)
	if err != nil {
		t.Fatalf("FileSHA256: %v", err)
	}
	syncRec, ok, err := state.App().ActiveVault().SyncState().Get(ctx, docA.ID)
	if err != nil || !ok {
		t.Fatalf("SyncState.Get = %+v ok=%v err=%v", syncRec, ok, err)
	}
	if !syncRec.LocalDirty || syncRec.Rev != 2 || syncRec.FileSHA256 != wantFileHash || syncRec.ContentHash != wantHash {
		t.Fatalf("sync record = %+v, want local_dirty rev2 hashes matching node", syncRec)
	}

	if buf := rt.buffer(); buf.Dirty || buf.Rev != 2 || buf.DocID != docA.ID {
		t.Fatalf("frontend editor buffer after autosave = %+v, want clean rev=2", buf)
	}
	tabs, _ := state.ListTabs(ctx)
	if len(tabs) != 1 || tabs[0].Dirty || tabs[0].Rev != 2 || tabs[0].ContentHash != wantHash {
		t.Fatalf("tab after autosave = %+v", tabs)
	}
	// Coalesced debounce persisted exactly once (rev 1 -> 2).
	if node.Rev != 2 {
		t.Fatalf("coalesced autosave saved rev=%d, want 2", node.Rev)
	}
}

func TestFlushBeforeTabSwitchViewSwitchWindowBlurAndClose(t *testing.T) {
	ctx, state, rt, docA, docB := setupTabState(t)
	// Long autosave delay proves only synchronous flush paths persist.
	state.SetAutosaveDelay(5 * time.Second)

	tabA, err := state.OpenTab(ctx, docA.ID)
	if err != nil {
		t.Fatalf("OpenTab A: %v", err)
	}

	// 1. Tab switch flushes pending edits synchronously before switching.
	draftA1 := testDocMapFor("p1", "Tab switch draft")
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: true, EditSeq: 1, ScrollTop: 44, Kdoc: draftA1})
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab B: %v", err)
	}
	nodeA, err := state.App().GetNode(ctx, docA.ID)
	if err != nil {
		t.Fatalf("GetNode A: %v", err)
	}
	if nodeA.Rev != 2 {
		t.Fatalf("tab switch did not flush A: rev=%d, want 2", nodeA.Rev)
	}
	nodeAKdoc := readDesktopNodeKDoc(t, state.App().ActiveVault(), nodeA)
	if nodeA.ContentHash == "" || nodeA.Rev != 2 || kdocTextMap(nodeAKdoc, "p1") != "Tab switch draft" {
		t.Fatalf("tab switch did not persist draft A: rev=%d text=%q", nodeA.Rev, kdocTextMap(nodeAKdoc, "p1"))
	}
	applied := rt.activeDocument()
	if applied.DocID != docB.ID {
		t.Fatalf("runtime applied = %+v, want doc B", applied)
	}

	// 2. Switching view mode flushes pending edits before switching to diff.
	if _, err := state.ActivateTab(ctx, tabA.ID); err != nil {
		t.Fatalf("ActivateTab A: %v", err)
	}
	draftA2 := testDocMapFor("p1", "View switch draft")
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: true, EditSeq: 2, ScrollTop: 55, Kdoc: draftA2})
	modeTab, err := state.SetTabViewMode(ctx, tabA.ID, desktop.TabViewDiff)
	if err != nil {
		t.Fatalf("SetTabViewMode diff: %v", err)
	}
	if modeTab.ViewMode != desktop.TabViewDiff {
		t.Fatalf("view mode = %q, want diff", modeTab.ViewMode)
	}
	nodeA, _ = state.App().GetNode(ctx, docA.ID)
	if nodeA.Rev != 3 {
		t.Fatalf("view switch did not flush A: rev=%d, want 3", nodeA.Rev)
	}
	applied = rt.activeDocument()
	if applied.DocID != docA.ID || applied.ViewMode != desktop.TabViewDiff {
		t.Fatalf("runtime applied after view switch = %+v, want doc A diff", applied)
	}

	// 3. Window blur flushes pending edits.
	if _, err := state.SetTabViewMode(ctx, tabA.ID, desktop.TabViewEditor); err != nil {
		t.Fatalf("SetTabViewMode editor: %v", err)
	}
	draftA3 := testDocMapFor("p1", "Blur draft")
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: true, EditSeq: 3, ScrollTop: 66, Kdoc: draftA3})
	blurRes, err := state.OnWindowBlur(ctx)
	if err != nil {
		t.Fatalf("OnWindowBlur: %v", err)
	}
	if !blurRes.Saved || blurRes.Rev != 4 {
		t.Fatalf("OnWindowBlur result = %+v, want saved rev4", blurRes)
	}
	nodeA, _ = state.App().GetNode(ctx, docA.ID)
	if nodeA.Rev != 4 {
		t.Fatalf("window blur did not flush A: rev=%d, want 4", nodeA.Rev)
	}

	// 4. Closing active tab flushes pending edits before closing.
	draftA4 := testDocMapFor("p1", "Close draft")
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: true, EditSeq: 4, ScrollTop: 77, Kdoc: draftA4})
	if _, err := state.CloseTab(ctx, tabA.ID); err != nil {
		t.Fatalf("CloseTab A: %v", err)
	}
	nodeA, _ = state.App().GetNode(ctx, docA.ID)
	if nodeA.Rev != 5 {
		t.Fatalf("close active did not flush A: rev=%d, want 5", nodeA.Rev)
	}
	if rt.activeDocument().DocID != docB.ID {
		t.Fatalf("after closing A, runtime should show B, got %+v", rt.activeDocument())
	}

	// 5. Dirty probe returns live kdoc without clearing; flush clears via ack.
	// tab A was closed; reopen A.
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	draftProbe := testDocMapFor("p1", "Probe draft")
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: true, EditSeq: 7, ScrollTop: 88, Kdoc: draftProbe})
	status, err := state.ProbeDirtyBuffer(ctx)
	if err != nil {
		t.Fatalf("ProbeDirtyBuffer: %v", err)
	}
	if !status.Dirty || status.EditSeq != 7 || status.Kdoc == nil {
		t.Fatalf("dirty probe status = %+v", status)
	}
	// Probe is non-destructive.
	status2, err := state.ProbeDirtyBuffer(ctx)
	if err != nil || !status2.Dirty || status2.EditSeq != 7 {
		t.Fatalf("second probe = %+v err=%v", status2, err)
	}
	if node, _ := state.App().GetNode(ctx, docA.ID); node.Rev != 5 {
		t.Fatalf("probe unexpectedly persisted rev=%d", node.Rev)
	}
	flushed, err := state.FlushActive(ctx)
	if err != nil || !flushed.Saved || flushed.Rev != 6 {
		t.Fatalf("FlushActive = %+v err=%v", flushed, err)
	}
	status3, err := state.ProbeDirtyBuffer(ctx)
	if err != nil || status3.Dirty {
		t.Fatalf("probe after flush = %+v err=%v, want clean", status3, err)
	}

	// 6. Runtime probe failure aborts switch instead of losing dirty edits.
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab B again: %v", err)
	}
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab A again: %v", err)
	}
	rt.setBuffer(desktop.EditorBuffer{DocID: docA.ID, Dirty: true, EditSeq: 8, Kdoc: testDocMapFor("p1", "Unflushed")})
	rt.setProbeErr(errors.New("webview not responding"))
	if _, err := state.OpenTab(ctx, docB.ID); err == nil {
		t.Fatalf("OpenTab B should fail when active dirty buffer cannot be probed")
	}
	rt.setProbeErr(nil)
	if state.ActiveTabID.Peek() == "" {
		t.Fatalf("active tab lost after failed switch")
	}
	tabs, _ := state.ListTabs(ctx)
	var activeDoc string
	for _, tab := range tabs {
		if tab.Active {
			activeDoc = tab.DocID
		}
	}
	if activeDoc != docA.ID {
		t.Fatalf("active doc after failed switch = %q, want %q", activeDoc, docA.ID)
	}
}

func TestDirtyProbeDetectsUnsignaledKdocMutationAndFlushPersists(t *testing.T) {
	ctx, state, rt, docA, _ := setupTabState(t)
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	silent := testDocMapFor("p1", "Unsignaled mutation")
	// Frontend reports dirty=false, but live Kdoc differs from persisted baseline.
	rt.setBuffer(desktop.EditorBuffer{
		DocID: docA.ID, Dirty: false, EditSeq: 0, ScrollTop: 14, Kdoc: silent,
	})
	status, err := state.ProbeDirtyBuffer(ctx)
	if err != nil {
		t.Fatalf("ProbeDirtyBuffer: %v", err)
	}
	if !status.Dirty {
		t.Fatalf("probe missed Kdoc mutation: %+v", status)
	}
	tabs, _ := state.ListTabs(ctx)
	if len(tabs) != 1 || !tabs[0].Dirty {
		t.Fatalf("tab dirty state not marked after baseline mismatch: %+v", tabs)
	}
	if node, _ := state.App().GetNode(ctx, docA.ID); node.Rev != 1 {
		t.Fatalf("probe persisted rev=%d, want 1", node.Rev)
	}
	flushed, err := state.FlushActive(ctx)
	if err != nil {
		t.Fatalf("FlushActive: %v", err)
	}
	if !flushed.Saved || flushed.Rev != 2 {
		t.Fatalf("FlushActive = %+v, want saved rev=2", flushed)
	}
	node, err := state.App().GetNode(ctx, docA.ID)
	nodeKdoc := readDesktopNodeKDoc(t, state.App().ActiveVault(), node)
	if err != nil || node.Rev != 2 || kdocTextMap(nodeKdoc, "p1") != "Unsignaled mutation" {
		t.Fatalf("persisted node = %+v err=%v", node, err)
	}
	// After ack/baseline update the unchanged live document is clean.
	rt.setBuffer(desktop.EditorBuffer{
		DocID: docA.ID, Dirty: false, EditSeq: 0, ScrollTop: 14, Kdoc: nodeKdoc,
	})
	status, err = state.ProbeDirtyBuffer(ctx)
	if err != nil || status.Dirty {
		t.Fatalf("probe after flush = %+v err=%v, want clean", status, err)
	}
}

func kdocTextMap(doc map[string]any, _ string) string {
	paras, _ := doc["content"].([]any)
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

func TestHostBridgeAssetUploadDedupeAndValidation(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	bridge := desktop.NewHostBridge(state, "sample")
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := bridge.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 1, G: 2, B: 3, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	pngData := buf.Bytes()
	encoded := base64.StdEncoding.EncodeToString(pngData)

	first, err := bridge.UploadAsset(ctx, desktop.UploadAssetRequest{
		Filename: "pasted.png", MediaType: "image/png", DataBase64: encoded,
	})
	if err != nil {
		t.Fatalf("UploadAsset first: %v", err)
	}
	wantSHA := vault.SumSHA256Hex(pngData)
	if first.ObjectID != wantSHA || first.SHA256 != wantSHA || first.Extension != "png" || first.MediaType != "image/png" || first.Deduped {
		t.Fatalf("first upload = %+v, want sha=%s png non-deduped", first, wantSHA)
	}
	if len(first.ObjectID) != 64 || first.ObjectID != wantSHA {
		t.Fatalf("objectId must be pure sha256, got %q", first.ObjectID)
	}

	second, err := bridge.UploadAsset(ctx, desktop.UploadAssetRequest{
		Filename: "renamed.png", MediaType: "image/png", DataBase64: encoded,
	})
	if err != nil {
		t.Fatalf("UploadAsset second: %v", err)
	}
	if !second.Deduped || second.SHA256 != wantSHA {
		t.Fatalf("second upload = %+v, want deduped same sha", second)
	}

	info, err := bridge.GetAssetInfo(ctx, first.ObjectID)
	if err != nil {
		t.Fatalf("GetAssetInfo: %v", err)
	}
	if info.Extension != "png" || info.MediaType != "image/png" || info.ByteSize != int64(len(pngData)) {
		t.Fatalf("asset info = %+v", info)
	}

	// Invalid base64 and non-image bytes are rejected.
	if _, err := bridge.UploadAsset(ctx, desktop.UploadAssetRequest{Filename: "x.png", DataBase64: "!!!!"}); !errors.Is(err, vault.ErrInvalidObject) {
		t.Fatalf("invalid base64 err = %v, want ErrInvalidObject", err)
	}
	bad := base64.StdEncoding.EncodeToString([]byte("not an image"))
	if _, err := bridge.UploadAsset(ctx, desktop.UploadAssetRequest{Filename: "fake.png", MediaType: "image/png", DataBase64: bad}); !errors.Is(err, vault.ErrInvalidObject) {
		t.Fatalf("non-image err = %v, want ErrInvalidObject", err)
	}
}

func TestTabsShortcutsModTAndModW(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	state.TriggerShortcut("Mod-t")
	eventually(t, 2*time.Second, "Mod-t opens Untitled tab", func() bool {
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 1 && tabs[0].Title == "未命名" && tabs[0].Active
	})
	state.TriggerShortcut("Mod-w")
	eventually(t, 2*time.Second, "Mod-w closes active tab", func() bool {
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 0 && state.ActiveTabID.Peek() == ""
	})
}

func TestShellViewRendersTabsOverSingleReusedWebView(t *testing.T) {
	ctx, state, _, docA, docB := setupTabState(t)
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab A: %v", err)
	}
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab B: %v", err)
	}
	testWV := &ui.TestWebView{}
	state.WebView.Set(testWV)

	tt := ui.NewTester(desktop.ShellView(state), 960, 640)
	tt.Frame()
	if !tt.HasText("关闭 Doc A") || !tt.HasText("关闭 Doc B") {
		t.Fatalf("native tab bar missing close buttons; texts=%v", tt.Texts())
	}
	if got := tt.WebViewAt(ui.Point{X: 900, Y: 420}); got != ui.NativeWebView(testWV) {
		t.Fatalf("WebViewAt main pane = %v, want the single reused TestWebView", got)
	}
	if err := tt.Click("关闭 Doc B"); err != nil {
		t.Fatalf("Click 关闭 Doc B: %v", err)
	}
	eventually(t, 2*time.Second, "UI close removes tab", func() bool {
		tt.Frame()
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 1 && tabs[0].DocID == docA.ID
	})
	tt.Frame()
	if got := tt.WebViewAt(ui.Point{X: 900, Y: 420}); got != ui.NativeWebView(testWV) {
		t.Fatalf("WebViewAt after tab close = %v, want same single TestWebView", got)
	}
}

func TestHostBridgeDirtyProbeAndFlushContract(t *testing.T) {
	ctx, state, rt, docA, _ := setupTabState(t)
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	draft := testDocMapFor("p1", "Bridge draft")
	rt.setBuffer(desktop.EditorBuffer{
		DocID: docA.ID, Dirty: true, EditSeq: 4, ScrollTop: 90, Kdoc: draft,
	})

	status, err := bridge.ProbeEditorBuffer(ctx)
	if err != nil {
		t.Fatalf("ProbeEditorBuffer: %v", err)
	}
	if !status.Dirty || !status.RuntimeAvailable || status.EditSeq != 4 || status.ScrollTop != 90 || status.Kdoc == nil {
		t.Fatalf("ProbeEditorBuffer = %+v", status)
	}
	// Probing must not clear or persist.
	if node, _ := state.App().GetNode(ctx, docA.ID); node.Rev != 1 {
		t.Fatalf("probe persisted rev=%d", node.Rev)
	}
	if !rt.buffer().Dirty {
		t.Fatalf("probe cleared frontend dirty buffer")
	}

	res, err := bridge.FlushActiveDocument(ctx)
	if err != nil {
		t.Fatalf("FlushActiveDocument: %v", err)
	}
	if !res.Saved || res.Rev != 2 || res.DocID != docA.ID {
		t.Fatalf("FlushActiveDocument = %+v", res)
	}
	after, err := bridge.ProbeEditorBuffer(ctx)
	if err != nil || after.Dirty {
		t.Fatalf("ProbeEditorBuffer after flush = %+v err=%v", after, err)
	}
	if node, _ := state.App().GetNode(ctx, docA.ID); node.Rev != 2 {
		t.Fatalf("flushed rev = %d, want 2", node.Rev)
	}
}

func TestTabBarEqualWidthSqueezedIconClickAndClose(t *testing.T) {
	ctx, state, _, docA, docB := setupTabState(t)
	shortDoc, err := state.CreateDocument(ctx, "", "A", testDocMap("Short"))
	if err != nil {
		t.Fatalf("CreateDocument(short): %v", err)
	}
	longDoc, err := state.CreateDocument(ctx, "", "Very Long Document Title That Normally Stretches Wide", testDocMap("Long"))
	if err != nil {
		t.Fatalf("CreateDocument(long): %v", err)
	}

	if _, err := state.OpenTab(ctx, shortDoc.ID); err != nil {
		t.Fatalf("OpenTab(short): %v", err)
	}
	if _, err := state.OpenTab(ctx, longDoc.ID); err != nil {
		t.Fatalf("OpenTab(long): %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(state), 1200, 720)
	tt.Frame()
	tt.Frame() // allow tabArea.Size() reactive update

	// 1. When tabs fit comfortably: initial default width (180px), no scroll arrows,
	// and "+" sits immediately after the last tab.
	shortInfo, ok := tt.AccessByRole(ui.RoleTab, "A")
	if !ok {
		t.Fatalf("missing short tab A; all=%+v", tt.AccessAll())
	}
	longInfo, ok := tt.AccessByRole(ui.RoleTab, "Very Long Document Title That Normally Stretches Wide")
	if !ok {
		t.Fatalf("missing long tab; all=%+v", tt.AccessAll())
	}
	if shortInfo.Bounds.W < 179 || shortInfo.Bounds.W > 181 {
		t.Fatalf("initial short tab width = %v, want 180", shortInfo.Bounds.W)
	}
	if diff := shortInfo.Bounds.W - longInfo.Bounds.W; diff < -1 || diff > 1 {
		t.Fatalf("tabs are not equal width: short=%v long=%v", shortInfo.Bounds.W, longInfo.Bounds.W)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "向左滚动标签"); ok {
		t.Fatalf("unexpected left scroll arrow when tabs fit")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "向右滚动标签"); ok {
		t.Fatalf("unexpected right scroll arrow when tabs fit")
	}
	plusInfo, ok := tt.AccessByRole(ui.RoleButton, "新建标签")
	if !ok {
		t.Fatalf("missing 新建标签 button")
	}
	if gap := plusInfo.Bounds.X - (longInfo.Bounds.X + longInfo.Bounds.W); gap < 0 || gap > 10 {
		t.Fatalf("expected + right after last tab, gap=%v (long end=%v plus x=%v)", gap, longInfo.Bounds.X+longInfo.Bounds.W, plusInfo.Bounds.X)
	}

	// 2. When cumulative default width exceeds available width (still >= min width):
	// tabs shrink proportionally with equal width, no scroll arrows yet.
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab(A): %v", err)
	}
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab(B): %v", err)
	}
	docC, err := state.CreateDocument(ctx, "", "Doc C", testDocMap("C"))
	if err != nil {
		t.Fatalf("CreateDocument(C): %v", err)
	}
	if _, err := state.OpenTab(ctx, docC.ID); err != nil {
		t.Fatalf("OpenTab(C): %v", err)
	}
	tt.Resize(960, 640)
	tt.Frame()
	tt.Frame()

	shortInfo, _ = tt.AccessByRole(ui.RoleTab, "A")
	longInfo, _ = tt.AccessByRole(ui.RoleTab, "Very Long Document Title That Normally Stretches Wide")
	if shortInfo.Bounds.W >= 180 || shortInfo.Bounds.W <= 96 {
		t.Fatalf("shrunk tab width = %v, want strictly between 96 and 180", shortInfo.Bounds.W)
	}
	if diff := shortInfo.Bounds.W - longInfo.Bounds.W; diff < -1 || diff > 1 {
		t.Fatalf("shrunk tabs are not equal width: short=%v long=%v", shortInfo.Bounds.W, longInfo.Bounds.W)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "向左滚动标签"); ok {
		t.Fatalf("unexpected left scroll arrow before hitting min width")
	}

	// 3. When tabs hit minimum width in a narrow window: tabs clamp to 96px,
	// left/right scroll arrows appear, and "+" stays locked on the right.
	for i := 0; i < 5; i++ {
		extra, err := state.CreateDocument(ctx, "", "Extra Tab "+string(rune('1'+i)), testDocMap("Extra"))
		if err != nil {
			t.Fatalf("CreateDocument(extra %d): %v", i, err)
		}
		if _, err := state.OpenTab(ctx, extra.ID); err != nil {
			t.Fatalf("OpenTab(extra %d): %v", i, err)
		}
	}
	tt.Resize(640, 480)
	tt.Frame()
	tt.Frame()

	shortInfo, ok = tt.AccessByRole(ui.RoleTab, "A")
	if !ok {
		t.Fatalf("missing squeezed tab A after resize")
	}
	longInfo, ok = tt.AccessByRole(ui.RoleTab, "Very Long Document Title That Normally Stretches Wide")
	if !ok {
		t.Fatalf("missing squeezed long tab after resize")
	}
	if shortInfo.Bounds.W < 95 || shortInfo.Bounds.W > 97 {
		t.Fatalf("minimum tab width = %v, want 96", shortInfo.Bounds.W)
	}
	if diff := shortInfo.Bounds.W - longInfo.Bounds.W; diff < -1 || diff > 1 {
		t.Fatalf("squeezed tabs are not equal width: short=%v long=%v", shortInfo.Bounds.W, longInfo.Bounds.W)
	}
	leftArrow, hasLeft := tt.AccessByRole(ui.RoleButton, "向左滚动标签")
	rightArrow, hasRight := tt.AccessByRole(ui.RoleButton, "向右滚动标签")
	if !hasLeft || !hasRight {
		t.Fatalf("expected scroll arrows at min width: left=%v right=%v", hasLeft, hasRight)
	}
	plusInfo, _ = tt.AccessByRole(ui.RoleButton, "新建标签")
	menuInfo, ok := tt.AccessNamed("打开的标签页")
	if !ok {
		t.Fatalf("missing 打开的标签页 button")
	}
	if !(leftArrow.Bounds.X < shortInfo.Bounds.X && rightArrow.Bounds.X < plusInfo.Bounds.X && plusInfo.Bounds.X < menuInfo.Bounds.X) {
		t.Fatalf("unexpected overflow tab bar order: left=%v tabA=%v right=%v plus=%v menu=%v",
			leftArrow.Bounds.X, shortInfo.Bounds.X, rightArrow.Bounds.X, plusInfo.Bounds.X, menuInfo.Bounds.X)
	}

	// Clicking right scroll arrow shifts tab A left.
	beforeX := shortInfo.Bounds.X
	if err := tt.Click("向右滚动标签"); err != nil {
		t.Fatalf("Click 向右滚动标签: %v", err)
	}
	tt.Frame()
	if scrolledA, ok := tt.AccessByRole(ui.RoleTab, "A"); ok && scrolledA.Bounds.X >= beforeX {
		t.Fatalf("expected scrolling right to shift tab A left: before=%v after=%v", beforeX, scrolledA.Bounds.X)
	}
	if err := tt.Click("向左滚动标签"); err != nil {
		t.Fatalf("Click 向左滚动标签: %v", err)
	}
	tt.Frame()

	// Click strictly on the leftmost icon zone of the inactive tab "A".
	shortInfo, _ = tt.AccessByRole(ui.RoleTab, "A")
	iconPoint := ui.Point{
		X: shortInfo.Bounds.X + 10,
		Y: shortInfo.Bounds.Y + shortInfo.Bounds.H/2,
	}
	tt.ClickAt(iconPoint)
	eventually(t, 2*time.Second, "clicking squeezed tab icon switches active tab", func() bool {
		tt.Frame()
		tabs, _ := state.ListTabs(ctx)
		for _, tab := range tabs {
			if tab.Active {
				return tab.DocID == shortDoc.ID
			}
		}
		return false
	})

	// Scroll right so inactive tab "Doc A" is fully inside the viewport, then
	// click its close button and verify the active tab remains "A".
	if err := tt.Click("向右滚动标签"); err != nil {
		t.Fatalf("Click 向右滚动标签 to reveal Doc A: %v", err)
	}
	tt.Frame()
	if err := tt.Click("关闭 Doc A"); err != nil {
		t.Fatalf("Click 关闭 Doc A: %v", err)
	}
	eventually(t, 2*time.Second, "closing inactive tab leaves active tab intact", func() bool {
		tt.Frame()
		tabs, _ := state.ListTabs(ctx)
		activeDoc := ""
		for _, tab := range tabs {
			if tab.DocID == docA.ID {
				return false
			}
			if tab.Active {
				activeDoc = tab.DocID
			}
		}
		return activeDoc == shortDoc.ID
	})

	// 4. Widening the window restores default width, hides arrows, and puts "+" back after last tab.
	tt.Resize(2400, 720)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "向左滚动标签"); ok {
		t.Fatalf("expected scroll arrows hidden after widening window")
	}
	if got, _ := tt.AccessByRole(ui.RoleTab, "A"); got.Bounds.W < 179 || got.Bounds.W > 181 {
		t.Fatalf("restored tab width = %v, want 180", got.Bounds.W)
	}
}

func TestTabBarDropdownMenuSwitchCloseOtherAndCloseAll(t *testing.T) {
	ctx, state, rt, docA, docB := setupTabState(t)
	docC, err := state.CreateDocument(ctx, "", "Doc C", testDocMap("Gamma"))
	if err != nil {
		t.Fatalf("CreateDocument(C): %v", err)
	}
	state.SetAutosaveDelay(5 * time.Second)

	tt := ui.NewTester(desktop.ShellView(state), 960, 640)
	tt.Frame()

	// Persistent dropdown button exists even when no tabs are open.
	if err := tt.Click("打开的标签页"); err != nil {
		t.Fatalf("Click tab list menu (empty): %v", err)
	}
	tt.Frame()
	if menu := tt.Menu(); len(menu) != 1 || menu[0] != "暂无打开的标签页" {
		t.Fatalf("empty tab menu = %v, want [暂无打开的标签页]", menu)
	}
	tt.CloseMenu()

	tabA, err := state.OpenTab(ctx, docA.ID)
	if err != nil {
		t.Fatalf("OpenTab A: %v", err)
	}
	tt.Frame()
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab B: %v", err)
	}
	tt.Frame()
	if _, err := state.OpenTab(ctx, docC.ID); err != nil {
		t.Fatalf("OpenTab C: %v", err)
	}
	tt.Frame()

	// Switch from C to A via dropdown menu.
	if err := tt.Click("打开的标签页"); err != nil {
		t.Fatalf("Click tab list menu: %v", err)
	}
	tt.Frame()
	menu := tt.Menu()
	if len(menu) < 5 {
		t.Fatalf("tab menu items = %v, want quick actions + 3 tabs", menu)
	}
	if err := tt.ChooseMenuItem("Doc A"); err != nil {
		t.Fatalf("ChooseMenuItem Doc A: %v", err)
	}
	eventually(t, 2*time.Second, "dropdown menu activates Doc A", func() bool {
		tt.Frame()
		return state.ActiveTabID.Peek() == tabA.ID
	})
	tt.Frame()

	// Close other tabs via dropdown menu.
	if err := tt.Click("打开的标签页"); err != nil {
		t.Fatalf("Click tab list menu for close others: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("关闭其他标签页"); err != nil {
		t.Fatalf("ChooseMenuItem 关闭其他标签页: %v", err)
	}
	eventually(t, 2*time.Second, "close other tabs keeps only Doc A", func() bool {
		tt.Frame()
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 1 && tabs[0].DocID == docA.ID && tabs[0].Active
	})

	// Open B, make B dirty, then close all tabs via dropdown menu and verify flush + clear.
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab B again: %v", err)
	}
	rt.setBuffer(desktop.EditorBuffer{
		DocID: docB.ID, Dirty: true, EditSeq: 1, Kdoc: testDocMapFor("p1", "CloseAll flushed"),
	})
	tt.Frame()
	if err := tt.Click("打开的标签页"); err != nil {
		t.Fatalf("Click tab list menu for close all: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("全部关闭"); err != nil {
		t.Fatalf("ChooseMenuItem 全部关闭: %v", err)
	}
	eventually(t, 2*time.Second, "close all tabs clears all tabs", func() bool {
		tt.Frame()
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 0 && state.ActiveTabID.Peek() == ""
	})
	nodeB, err := state.App().GetNode(ctx, docB.ID)
	if err != nil {
		t.Fatalf("GetNode B: %v", err)
	}
	nodeBKdoc := readDesktopNodeKDoc(t, state.App().ActiveVault(), nodeB)
	if nodeB.Rev != 2 || kdocTextMap(nodeBKdoc, "p1") != "CloseAll flushed" {
		t.Fatalf("CloseAll did not flush dirty active tab B: rev=%d text=%q", nodeB.Rev, kdocTextMap(nodeBKdoc, "p1"))
	}
	if rt.activeDocument().HasDocument {
		t.Fatalf("expected runtime cleared after CloseAll, got %+v", rt.activeDocument())
	}
}

func TestRapidTabSwitchesDoNotOverwriteDocTitles(t *testing.T) {
	ctx, state, _, docA, docB := setupTabState(t)
	longDoc, err := state.CreateDocument(ctx, "", "Original Long Title", testDocMap("Long"))
	if err != nil {
		t.Fatalf("CreateDocument(long): %v", err)
	}
	docC, err := state.CreateDocument(ctx, "", "Doc C", testDocMap("Gamma"))
	if err != nil {
		t.Fatalf("CreateDocument(C): %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(state), 960, 640)
	tt.Frame()

	// Populate DocTitleInput with longDoc's title on the UI thread.
	if _, err := state.OpenTab(ctx, longDoc.ID); err != nil {
		t.Fatalf("OpenTab(long): %v", err)
	}
	tt.Frame()
	if got := state.DocTitleInput.Peek(); got != "Original Long Title" {
		t.Fatalf("DocTitleInput = %q, want Original Long Title", got)
	}

	// Switch tabs rapidly without running intermediate UI frames so the posted
	// DocTitleInput.Set calls are still pending when flushPendingDocTitle runs.
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab(A): %v", err)
	}
	if _, err := state.OpenTab(ctx, docB.ID); err != nil {
		t.Fatalf("OpenTab(B): %v", err)
	}
	if _, err := state.OpenTab(ctx, docC.ID); err != nil {
		t.Fatalf("OpenTab(C): %v", err)
	}
	tt.Frame()

	tabs, err := state.ListTabs(ctx)
	if err != nil {
		t.Fatalf("ListTabs: %v", err)
	}
	wantTitles := map[string]string{
		longDoc.ID: "Original Long Title",
		docA.ID:    "Doc A",
		docB.ID:    "Doc B",
		docC.ID:    "Doc C",
	}
	for _, tab := range tabs {
		if want, ok := wantTitles[tab.DocID]; ok && tab.Title != want {
			t.Fatalf("tab %s title = %q, want %q", tab.DocID, tab.Title, want)
		}
		node, err := state.App().GetNode(ctx, tab.DocID)
		if err != nil {
			t.Fatalf("GetNode(%s): %v", tab.DocID, err)
		}
		if want := wantTitles[tab.DocID]; node.Title != want {
			t.Fatalf("node %s title = %q, want %q", tab.DocID, node.Title, want)
		}
	}
	if got := state.DocTitleInput.Peek(); got != "Doc C" {
		t.Fatalf("DocTitleInput after frame = %q, want Doc C", got)
	}

	// A genuine edit immediately after switching (before the next frame) still commits.
	if _, err := state.ActivateTab(ctx, "tab_"+docA.ID); err != nil {
		t.Fatalf("ActivateTab(A): %v", err)
	}
	state.DocTitleInput.Set("Doc A Renamed")
	state.CommitDocTitleNow()
	tt.Frame()
	nodeA, err := state.App().GetNode(ctx, docA.ID)
	if err != nil {
		t.Fatalf("GetNode(A): %v", err)
	}
	if nodeA.Title != "Doc A Renamed" {
		t.Fatalf("nodeA.Title = %q, want Doc A Renamed", nodeA.Title)
	}
	if got := state.DocTitleInput.Peek(); got != "Doc A Renamed" {
		t.Fatalf("DocTitleInput = %q, want Doc A Renamed", got)
	}
}
