package desktop_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

func createMarkdownNode(t *testing.T, ctx context.Context, state *desktop.ShellState, v *vault.Vault, body string) (vault.Node, vault.ObjectRecord) {
	t.Helper()
	rec, err := v.StoreBlobObject(ctx, "notes.md", "text/markdown", []byte(body))
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeMarkdown,
		Title:   "Notes",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: "notes.md",
			MimeType: "text/markdown",
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode markdown: %v", err)
	}
	return *node, *rec
}

func TestTabInfoGeneralizesDocumentTypesAndViewModes(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	mdNode, mdRec := createMarkdownNode(t, ctx, state, v, "# Notes\n")

	// A generic file node whose object is not present locally reports ObjectReady=false.
	missingSHA := strings.Repeat("a", 64)
	fileNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Design PDF",
		Payload: &vault.ObjectRef{
			ObjectID: missingSHA,
			Filename: "design.pdf",
			MimeType: "application/pdf",
			ByteSize: 1234,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode file: %v", err)
	}

	tabMD, err := state.OpenTab(ctx, mdNode.ID)
	if err != nil {
		t.Fatalf("OpenTab markdown: %v", err)
	}
	if tabMD.DocType != string(vault.DocTypeMarkdown) || tabMD.MimeType != "text/markdown" ||
		tabMD.Filename != "notes.md" || tabMD.ObjectID != mdRec.SHA256 || !tabMD.ObjectReady {
		t.Fatalf("markdown TabInfo = %+v", tabMD)
	}
	active, err := state.GetActiveDocument(ctx)
	if err != nil {
		t.Fatalf("GetActiveDocument markdown: %v", err)
	}
	if active.DocType != string(vault.DocTypeMarkdown) || active.ObjectID != mdRec.SHA256 ||
		active.ObjectURL != "mygo://asset/"+mdRec.SHA256 || !active.ObjectReady ||
		active.MimeType != "text/markdown" || active.Filename != "notes.md" {
		t.Fatalf("ActiveNodePayload markdown = %+v", active)
	}

	tabFile, err := state.OpenTab(ctx, fileNode.ID)
	if err != nil {
		t.Fatalf("OpenTab file: %v", err)
	}
	if tabFile.DocType != string(vault.DocTypeFile) || tabFile.MimeType != "application/pdf" ||
		tabFile.Filename != "design.pdf" || tabFile.ObjectID != missingSHA || tabFile.ObjectReady {
		t.Fatalf("file TabInfo = %+v", tabFile)
	}
	active, err = state.GetActiveDocument(ctx)
	if err != nil {
		t.Fatalf("GetActiveDocument file: %v", err)
	}
	if active.ObjectReady {
		t.Fatalf("missing local object must report ObjectReady=false: %+v", active)
	}

	// Canonical view/conflict modes plus legacy editor/diff aliases.
	conflictTab, err := state.SetTabViewMode(ctx, tabFile.ID, desktop.TabViewMode("conflict"))
	if err != nil || conflictTab.ViewMode != desktop.TabViewConflict {
		t.Fatalf("SetTabViewMode(conflict) = %+v err=%v", conflictTab, err)
	}
	legacyDiff, err := state.SetTabViewMode(ctx, tabFile.ID, desktop.TabViewMode("diff"))
	if err != nil || legacyDiff.ViewMode != desktop.TabViewConflict {
		t.Fatalf("SetTabViewMode(diff alias) = %+v err=%v", legacyDiff, err)
	}
	viewTab, err := state.SetTabViewMode(ctx, tabFile.ID, desktop.TabViewMode("view"))
	if err != nil || viewTab.ViewMode != desktop.TabViewView {
		t.Fatalf("SetTabViewMode(view) = %+v err=%v", viewTab, err)
	}
	legacyEditor, err := state.SetTabViewMode(ctx, tabFile.ID, desktop.TabViewMode("editor"))
	if err != nil || legacyEditor.ViewMode != desktop.TabViewView {
		t.Fatalf("SetTabViewMode(editor alias) = %+v err=%v", legacyEditor, err)
	}
	if _, err := state.SetTabViewMode(ctx, tabFile.ID, desktop.TabViewMode("bogus")); err == nil {
		t.Fatalf("SetTabViewMode(bogus) should fail")
	}
}

func TestPluginRuntimePayloadDispatchDirtyProbeFlushAndViewState(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	state.SetAutosaveDelay(5 * 1000 * 1000 * 1000)
	rt := &fakeEditorRuntime{}
	state.SetPluginRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	mdNode, mdRec := createMarkdownNode(t, ctx, state, v, "initial markdown")
	docA, err := state.CreateDocument(ctx, "", "Doc A", testDocMap("Alpha"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	tabMD, err := state.OpenTab(ctx, mdNode.ID)
	if err != nil {
		t.Fatalf("OpenTab markdown: %v", err)
	}

	// View state persistence (scrollTop/page/zoom) for non-KDoc tabs.
	rt.setBuffer(desktop.EditorBuffer{
		DocID:     mdNode.ID,
		DocType:   "markdown",
		Dirty:     false,
		ScrollTop: 144,
		ViewState: map[string]any{"scrollTop": float64(144), "page": float64(3), "zoom": 1.25},
	})
	if _, err := state.OpenTab(ctx, docA.ID); err != nil {
		t.Fatalf("OpenTab docA: %v", err)
	}
	mdTabInfo := state.Tabs.Peek()
	var savedMD *desktop.TabInfo
	for i := range mdTabInfo {
		if mdTabInfo[i].DocID == mdNode.ID {
			savedMD = &mdTabInfo[i]
		}
	}
	if savedMD == nil || savedMD.Page != 3 || savedMD.Zoom != 1.25 || savedMD.ScrollTop != 144 {
		t.Fatalf("view state not persisted on tab switch: %+v", savedMD)
	}

	// Activating the markdown tab restores generic view state into payload.
	if _, err := state.ActivateTab(ctx, tabMD.ID); err != nil {
		t.Fatalf("ActivateTab markdown: %v", err)
	}
	applied := rt.activeDocument()
	if applied.DocID != mdNode.ID || applied.DocType != "markdown" || applied.ViewState["page"] != float64(3) || applied.ViewState["zoom"] != 1.25 || applied.ObjectURL != "mygo://asset/"+mdRec.SHA256 {
		t.Fatalf("applied markdown payload = %+v", applied)
	}

	// Dirty probe dispatches structured markdown_text payload.
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   mdNode.ID,
		DocType: "markdown",
		Dirty:   true,
		EditSeq: 3,
		DirtyPayload: &desktop.PluginFlushPayload{
			Kind:         "markdown_text",
			MarkdownText: "updated markdown body",
		},
	})
	status, err := state.ProbeDirtyBuffer(ctx)
	if err != nil {
		t.Fatalf("ProbeDirtyBuffer: %v", err)
	}
	if !status.Dirty || status.DocType != "markdown" || status.DirtyPayload == nil ||
		status.DirtyPayload.Kind != "markdown_text" || status.DirtyPayload.MarkdownText != "updated markdown body" {
		t.Fatalf("probe status = %+v", status)
	}

	flushed, err := state.FlushActive(ctx)
	if err != nil {
		t.Fatalf("FlushActive markdown: %v", err)
	}
	if !flushed.Saved || flushed.Rev != mdNode.Rev+1 {
		t.Fatalf("FlushActive markdown = %+v", flushed)
	}
	updatedNode, err := v.GetNode(ctx, mdNode.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if updatedNode.Rev != mdNode.Rev+1 || updatedNode.Payload == nil || updatedNode.Payload.ObjectID == mdRec.SHA256 {
		t.Fatalf("updated markdown node = %+v", updatedNode)
	}
	rec, data, err := v.ReadObjectBytes(ctx, updatedNode.Payload.ObjectID)
	if err != nil {
		t.Fatalf("ReadObjectBytes: %v", err)
	}
	if string(data) != "updated markdown body" || rec.MediaType != "text/markdown" {
		t.Fatalf("persisted markdown object = %q (%s)", string(data), rec.MediaType)
	}
	if updatedNode.ContentHash != vault.ObjectContentHash(updatedNode.Payload.ObjectID) {
		t.Fatalf("content hash = %q", updatedNode.ContentHash)
	}
}

func TestPluginRuntimeFlushPDFAnnotationsPayload(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4 body"))
	if err != nil {
		t.Fatalf("StoreBlobObject pdf: %v", err)
	}
	pdfNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Paper",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "paper.pdf",
			MimeType: "application/pdf",
			ByteSize: pdfRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode pdf: %v", err)
	}
	if _, err := state.OpenTab(ctx, pdfNode.ID); err != nil {
		t.Fatalf("OpenTab pdf: %v", err)
	}
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   pdfNode.ID,
		DocType: "file",
		Dirty:   true,
		EditSeq: 1,
		DirtyPayload: &desktop.PluginFlushPayload{
			Kind:           "pdf_annotations",
			PDFAnnotations: map[string]any{"version": float64(1), "comments": []any{}},
		},
	})
	res, err := state.FlushActive(ctx)
	if err != nil {
		t.Fatalf("FlushActive pdf annotations: %v", err)
	}
	if !res.Saved || res.Rev != pdfNode.Rev+1 {
		t.Fatalf("FlushActive = %+v", res)
	}
	node, err := v.GetNode(ctx, pdfNode.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	annID := node.SidecarObjectID(vault.SidecarAnnotations)
	if annID == "" {
		t.Fatalf("annotations sidecar object id not persisted: %+v", node)
	}
	_, raw, err := v.ReadObjectBytes(ctx, annID)
	if err != nil {
		t.Fatalf("ReadObjectBytes annotations: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded["version"] != float64(1) {
		t.Fatalf("annotations JSON = %s err=%v", raw, err)
	}
	if node.Payload == nil || node.Payload.ObjectID != pdfRec.SHA256 {
		t.Fatalf("pdf payload must remain immutable: %+v", node.Payload)
	}
}

func TestProtocolServesPluginsAndFontsWithSecurityBoundaries(t *testing.T) {
	support := t.TempDir()
	t.Setenv("GUTA_APP_SUPPORT_DIR", support)

	pluginsRoot := filepath.Join(support, "plugins")
	demoDir := filepath.Join(pluginsRoot, "demo")
	if err := os.MkdirAll(filepath.Join(demoDir, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "index.html"), []byte("<!doctype html><div id=plugin></div>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "app.js"), []byte("console.log('plugin');"), 0o644); err != nil {
		t.Fatalf("write js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "assets", "style.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatalf("write css: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "worker.wasm"), []byte{0x00, 0x61, 0x73, 0x6d}, 0o644); err != nil {
		t.Fatalf("write wasm: %v", err)
	}
	outside := filepath.Join(support, "secret.txt")
	if err := os.WriteFile(outside, []byte("top-secret"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(demoDir, "leak.txt")); err != nil {
		t.Fatalf("symlink leak: %v", err)
	}
	if err := os.Symlink(support, filepath.Join(pluginsRoot, "escape")); err != nil {
		t.Fatalf("symlink plugin dir: %v", err)
	}

	fontsRoot := filepath.Join(support, "fonts")
	if err := os.MkdirAll(fontsRoot, 0o755); err != nil {
		t.Fatalf("mkdir fonts: %v", err)
	}
	fontBytes := []byte("wOF2-noto-sans-sc-font-data")
	if err := os.WriteFile(filepath.Join(fontsRoot, "noto-sans-sc-Regular.woff2"), fontBytes, 0o644); err != nil {
		t.Fatalf("write font: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fontsRoot, "secret.txt"), []byte("not-a-font"), 0o644); err != nil {
		t.Fatalf("write nonfont: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(fontsRoot, "leak.woff2")); err != nil {
		t.Fatalf("symlink font: %v", err)
	}

	frontendFS := fstest.MapFS{}
	handler := desktop.NewProtocolHandler(frontendFS, nil)

	get := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Valid plugin static files with correct MIME and nosniff.
	for _, tc := range []struct {
		path string
		mime string
		body string
	}{
		{"mygo://plugin/demo/index.html", "text/html", "<!doctype html>"},
		{"mygo://plugin/demo/app.js", "javascript", "console.log('plugin')"},
		{"mygo://plugin/demo/assets/style.css", "text/css", "body{}"},
		{"mygo://plugin/demo/worker.wasm", "application/wasm", "asm"},
	} {
		rec := get(tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%q", tc.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.mime) {
			t.Fatalf("GET %s Content-Type=%q want contains %q", tc.path, ct, tc.mime)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing nosniff: %q", tc.path, rec.Header().Get("X-Content-Type-Options"))
		}
		if !strings.Contains(rec.Body.String(), tc.body) {
			t.Fatalf("GET %s body=%q", tc.path, rec.Body.String())
		}
	}

	// Plugin traversal, unknown plugin, symlink escape, directory and method rejection.
	for _, bad := range []string{
		"mygo://plugin/demo/../secret.txt",
		"mygo://plugin/demo/../../secret.txt",
		"mygo://plugin/demo/%2e%2e%2fsecret.txt",
		"mygo://plugin/demo/assets/../../secret.txt",
		"mygo://plugin/../secret.txt",
		"mygo://plugin/demo/leak.txt",
		"mygo://plugin/escape/plugins/demo/app.js",
		"mygo://plugin/missing/index.html",
		"mygo://plugin/demo/",
		"mygo://plugin/demo",
		"mygo://plugin/../plugins/demo/app.js",
	} {
		rec := get(bad)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "top-secret") {
			t.Fatalf("GET %s should be rejected, status=%d body=%q", bad, rec.Code, rec.Body.String())
		}
	}
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "mygo://plugin/demo/app.js", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST plugin status=%d, want 405", postRec.Code)
	}

	// Whitelisted font streaming with range support.
	fontRec := get("mygo://font/noto-sans-sc-Regular.woff2")
	if fontRec.Code != http.StatusOK {
		t.Fatalf("GET font status=%d body=%q", fontRec.Code, fontRec.Body.String())
	}
	if ct := fontRec.Header().Get("Content-Type"); !strings.Contains(ct, "font/woff2") {
		t.Fatalf("font Content-Type=%q, want font/woff2", ct)
	}
	if fontRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("font missing nosniff")
	}
	if !bytes.Equal(fontRec.Body.Bytes(), fontBytes) {
		t.Fatalf("font body = %q", fontRec.Body.String())
	}
	rangeReq := httptest.NewRequest(http.MethodGet, "mygo://font/noto-sans-sc-Regular.woff2", nil)
	rangeReq.Header.Set("Range", "bytes=0-3")
	rangeRec := httptest.NewRecorder()
	handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("range font status=%d, want 206", rangeRec.Code)
	}
	if body, _ := io.ReadAll(rangeRec.Result().Body); !bytes.Equal(body, []byte("wOF2")) {
		t.Fatalf("range font body = %q, want wOF2", string(body))
	}
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "mygo://font/noto-sans-sc-Regular.woff2", nil))
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD font status=%d bodyLen=%d", headRec.Code, headRec.Body.Len())
	}
	for _, bad := range []string{
		"mygo://font/../secret.txt",
		"mygo://font/%2e%2e%2fsecret.txt",
		"mygo://font/..%2fsecret.txt",
		"mygo://font/missing.woff2",
		"mygo://font/secret.txt",
		"mygo://font/leak.woff2",
		"mygo://font/noto-sans-sc-Regular.woff2/extra",
		"mygo://font/",
	} {
		rec := get(bad)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "top-secret") {
			t.Fatalf("GET %s should be rejected, status=%d body=%q", bad, rec.Code, rec.Body.String())
		}
	}
	fontPost := httptest.NewRecorder()
	handler.ServeHTTP(fontPost, httptest.NewRequest(http.MethodPost, "mygo://font/noto-sans-sc-Regular.woff2", nil))
	if fontPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST font status=%d, want 405", fontPost.Code)
	}
}

func TestLazyAssetFetchLifecycleAndCancel(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	body := []byte("%PDF-1.4 remote asset")
	sha := vault.SumSHA256Hex(body)
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Remote PDF",
		Payload: &vault.ObjectRef{
			ObjectID: sha,
			Filename: "remote.pdf",
			MimeType: "application/pdf",
			ByteSize: int64(len(body)),
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	tab, err := state.OpenTab(ctx, node.ID)
	if err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if tab.ObjectReady {
		t.Fatalf("missing remote object reported ready: %+v", tab)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	if _, err := bridge.FetchNodeAsset(ctx, node.ID); !errors.Is(err, desktop.ErrAssetFetchUnavailable) {
		t.Fatalf("FetchNodeAsset without fetcher err=%v, want ErrAssetFetchUnavailable", err)
	}

	progressSeen := make(chan int64, 4)
	state.SetAssetFetcher(func(fctx context.Context, nodeID, assetID string, progress func(int64, int64)) error {
		if nodeID != node.ID || assetID != sha {
			return fmt.Errorf("unexpected fetch args %s %s", nodeID, assetID)
		}
		progress(10, int64(len(body)))
		if _, err := v.StoreBlobObject(fctx, "remote.pdf", "application/pdf", body); err != nil {
			return err
		}
		progress(int64(len(body)), int64(len(body)))
		progressSeen <- int64(len(body))
		return nil
	})
	status, err := bridge.FetchNodeAsset(ctx, node.ID)
	if err != nil {
		t.Fatalf("FetchNodeAsset: %v", err)
	}
	if status.State != "fetching" && status.State != "ready" {
		t.Fatalf("FetchNodeAsset status = %+v", status)
	}
	eventually(t, 2*time.Second, "fetch asset ready", func() bool {
		st, err := bridge.GetAssetFetchStatus(ctx, node.ID)
		return err == nil && (st.State == "ready" || st.AssetReady)
	})
	select {
	case <-progressSeen:
	default:
		// progress is fire-and-forget; ensure goroutine completed via eventual above
	}
	if !vaultObjectExists(t, v, sha) {
		t.Fatalf("object was not stored by fetcher")
	}
	eventually(t, 2*time.Second, "tab object ready flag", func() bool {
		tabs, _ := state.ListTabs(ctx)
		return len(tabs) == 1 && tabs[0].ObjectReady
	})

	// Cancellation path.
	cancelNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Cancel PDF",
		Payload: &vault.ObjectRef{
			ObjectID: strings.Repeat("d", 64),
			Filename: "cancel.pdf",
			MimeType: "application/pdf",
			ByteSize: 10,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode cancel: %v", err)
	}
	started := make(chan struct{})
	state.SetAssetFetcher(func(fctx context.Context, _, _ string, _ func(int64, int64)) error {
		close(started)
		<-fctx.Done()
		return fctx.Err()
	})
	if _, err := bridge.FetchNodeAsset(ctx, cancelNode.ID); err != nil {
		t.Fatalf("FetchNodeAsset cancel: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("fetcher did not start")
	}
	if err := bridge.CancelNodeAssetFetch(ctx, cancelNode.ID); err != nil {
		t.Fatalf("CancelNodeAssetFetch: %v", err)
	}
	eventually(t, 2*time.Second, "fetch cancelled", func() bool {
		st, err := bridge.GetAssetFetchStatus(ctx, cancelNode.ID)
		return err == nil && st.State == "cancelled"
	})
}

func TestOpenDocumentAtDeliversGenericAnchorPayload(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &anchorFakeRuntime{}
	state.SetPluginRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	pdfRec, err := state.App().ActiveVault().StoreBlobObject(ctx, "doc.pdf", "application/pdf", []byte("%PDF-1.4"))
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	pdfNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "PDF",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "doc.pdf",
			MimeType: "application/pdf",
			ByteSize: pdfRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := state.OpenDocumentAt(ctx, pdfNode.ID, "page_3", 0); err != nil {
		t.Fatalf("OpenDocumentAt: %v", err)
	}
	applied := rt.current
	if applied.DocID != pdfNode.ID || applied.Anchor != "page_3" || applied.DocType != "file" ||
		applied.ObjectURL != "mygo://asset/"+pdfRec.SHA256 || !applied.ObjectReady {
		t.Fatalf("applied payload = %+v", applied)
	}
	if len(rt.anchors) != 1 || rt.anchors[0] != "page_3" {
		t.Fatalf("scroll anchors = %v, want [page_3]", rt.anchors)
	}
}

type anchorFakeRuntime struct {
	current desktop.ActiveNodePayload
	blocks  []string
	anchors []string
}

func (f *anchorFakeRuntime) Probe(context.Context) (desktop.EditorBuffer, error) {
	return desktop.EditorBuffer{DocID: f.current.DocID, DocType: f.current.DocType, Rev: f.current.Rev}, nil
}
func (f *anchorFakeRuntime) ApplyDocument(_ context.Context, doc desktop.ActiveNodePayload) error {
	f.current = doc
	return nil
}
func (f *anchorFakeRuntime) AckSaved(context.Context, string, int64, int64, string) error { return nil }
func (f *anchorFakeRuntime) Clear(context.Context) error {
	f.current = desktop.ActiveNodePayload{}
	return nil
}
func (f *anchorFakeRuntime) ScrollToBlock(_ context.Context, blockID string, _ int) (bool, error) {
	f.blocks = append(f.blocks, blockID)
	return true, nil
}
func (f *anchorFakeRuntime) ScrollToAnchor(_ context.Context, anchor string, _ int) (bool, error) {
	f.anchors = append(f.anchors, anchor)
	return true, nil
}

func TestHostBridgeImportDroppedFilesCreatesOriginalFormatNodes(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	md := "# Dropped\n\nhello"
	res, err := bridge.ImportDroppedFiles(ctx, []desktop.DroppedFilePayload{{
		Filename:   "drop.md",
		MediaType:  "text/markdown",
		DataBase64: base64.StdEncoding.EncodeToString([]byte(md)),
	}})
	if err != nil {
		t.Fatalf("ImportDroppedFiles: %v", err)
	}
	if len(res.NodeIDs) != 1 || len(res.Errors) != 0 {
		t.Fatalf("ImportDroppedFiles result = %+v", res)
	}
	node, err := state.App().GetNode(ctx, res.NodeIDs[0])
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if node.EffectiveDocType() != vault.DocTypeMarkdown || node.Payload == nil || node.Payload.Filename != "drop.md" {
		t.Fatalf("dropped node = %+v payload=%+v", node, node.Payload)
	}
	v := state.App().ActiveVault()
	if !vaultObjectExists(t, v, node.Payload.ObjectID) {
		t.Fatalf("dropped markdown object missing")
	}
	foundTree := false
	for _, it := range state.TreeItems.Peek() {
		if it.ID == node.ID && it.DocType == "markdown" && it.ObjectReady {
			foundTree = true
		}
	}
	if !foundTree {
		t.Fatalf("tree missing markdown metadata: %+v", state.TreeItems.Peek())
	}
}

func vaultObjectExists(t *testing.T, v *vault.Vault, sha string) bool {
	t.Helper()
	_, err := v.GetObjectRecord(context.Background(), sha)
	return err == nil
}
