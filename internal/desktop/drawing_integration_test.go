package desktop_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

const testDrawingSchema = `{"schemaVersion":1,"elements":[{"id":"e1","text":"Desktop Drawing Label"}],"edges":[]}`
const testDrawingSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="300" viewBox="0 0 400 300"><rect width="400" height="300" fill="#fff"/></svg>`

type drawingFlushRuntime struct {
	*fakeEditorRuntime
	flushCalls int
}

func (r *drawingFlushRuntime) Flush(_ context.Context) (desktop.EditorBuffer, error) {
	r.flushCalls++
	return r.buffer(), nil
}

func TestHostBridgeDrawingNodeCreationSchemaAndSaveValidation(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "")

	info, err := bridge.CreateDrawingNode(ctx, "", "Architecture Board")
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	if info.ID == "" || info.Kind != "document" {
		t.Fatalf("created node info = %+v", info)
	}
	foundTree := false
	for _, item := range state.TreeItems.Peek() {
		if item.ID == info.ID && item.DocType == "drawing" && item.ObjectReady {
			foundTree = true
		}
	}
	if !foundTree {
		t.Fatalf("tree missing drawing node: %+v", state.TreeItems.Peek())
	}
	schema, err := bridge.GetDrawingSchema(ctx, info.ID)
	if err != nil {
		t.Fatalf("GetDrawingSchema: %v", err)
	}
	if schema.DocID != info.ID || !strings.Contains(schema.SchemaJSON, `"schemaVersion":1`) {
		t.Fatalf("drawing schema payload = %+v", schema)
	}
	if _, err := bridge.GetDrawingDocument(ctx, info.ID); err != nil {
		t.Fatalf("GetDrawingDocument alias: %v", err)
	}

	// Open in tab and verify generic plugin payload carries drawing metadata.
	tab, err := state.OpenTab(ctx, info.ID)
	if err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if tab.DocType != "drawing" || tab.MimeType != vault.DrawingMimeType || !tab.ObjectReady {
		t.Fatalf("drawing tab = %+v", tab)
	}
	active, err := state.GetActiveDocument(ctx)
	if err != nil || active.DocType != "drawing" || active.ObjectURL == "" {
		t.Fatalf("active drawing doc = %+v err=%v", active, err)
	}

	// Invalid schema/SVG saves are rejected without mutating the node.
	if _, err := bridge.SaveDrawingNode(ctx, desktop.SaveDrawingRequest{
		DocID: info.ID, SchemaJSON: `{"version":1}`, PreviewSVG: testDrawingSVG,
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("SaveDrawingNode(invalid schema) err = %v", err)
	}
	if _, err := bridge.SaveDrawingNode(ctx, desktop.SaveDrawingRequest{
		DocID: info.ID, SchemaJSON: testDrawingSchema,
		PreviewSVG: `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`,
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("SaveDrawingNode(xss svg) err = %v", err)
	}

	pngBase64 := base64.StdEncoding.EncodeToString(testPNGBytes(t))
	saved, err := bridge.SaveDrawingNode(ctx, desktop.SaveDrawingRequest{
		DocID:            info.ID,
		SchemaJSON:       testDrawingSchema,
		PreviewSVG:       testDrawingSVG,
		PreviewPNGBase64: pngBase64,
	})
	if err != nil {
		t.Fatalf("SaveDrawingNode: %v", err)
	}
	if saved.Rev != info.Rev+1 {
		t.Fatalf("saved drawing rev = %d, want %d", saved.Rev, info.Rev+1)
	}
	node, err := state.App().GetNode(ctx, info.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if node.SidecarObjectID(vault.SidecarPreviewSVG) == "" || node.SidecarObjectID(vault.SidecarPreviewPNG) == "" ||
		vault.MetaInt(node.Meta, "width_px") != 400 || vault.MetaInt(node.Meta, "height_px") != 300 {
		t.Fatalf("saved drawing node = %+v", node)
	}
	if node.Payload == nil || node.Payload.MimeType != vault.DrawingMimeType {
		t.Fatalf("saved drawing payload = %+v", node.Payload)
	}
}

func TestPluginRuntimeFlushSavesDrawingOnBlurTabSwitchAndClose(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &drawingFlushRuntime{fakeEditorRuntime: &fakeEditorRuntime{}}
	state.SetPluginRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "")
	info, err := bridge.CreateDrawingNode(ctx, "", "Flush Board")
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	if _, err := state.OpenTab(ctx, info.ID); err != nil {
		t.Fatalf("OpenTab drawing: %v", err)
	}
	nodeBefore, _ := state.App().GetNode(ctx, info.ID)
	pngBase64 := base64.StdEncoding.EncodeToString(testPNGBytes(t))
	setDirty := func(schema string) {
		rt.setBuffer(desktop.EditorBuffer{
			DocID:   info.ID,
			DocType: "drawing",
			Dirty:   true,
			EditSeq: 1,
			DirtyPayload: &desktop.PluginFlushPayload{
				Kind: "drawing_bundle",
				DrawingBundle: map[string]any{
					"schema_json":        schema,
					"preview_svg":        testDrawingSVG,
					"preview_png_base64": pngBase64,
					"width_px":           float64(400),
					"height_px":          float64(300),
				},
			},
		})
	}

	// Window blur flushes through PluginFlushRuntime.Flush.
	setDirty(testDrawingSchema)
	res, err := state.OnWindowBlur(ctx)
	if err != nil || !res.Saved || res.Rev != nodeBefore.Rev+1 {
		t.Fatalf("OnWindowBlur flush = %+v err=%v", res, err)
	}
	if rt.flushCalls == 0 {
		t.Fatalf("Flush runtime was not called")
	}

	// Tab switch flushes dirty drawing before activating another document.
	other, err := state.CreateDocument(ctx, "", "Other", testDocMap("other"))
	if err != nil {
		t.Fatalf("CreateDocument(other): %v", err)
	}
	nodeAfterBlur, _ := state.App().GetNode(ctx, info.ID)
	setDirty(`{"schemaVersion":1,"elements":[{"id":"e2","text":"Tab Switch Label"}],"edges":[]}`)
	if _, err := state.OpenTab(ctx, other.ID); err != nil {
		t.Fatalf("OpenTab(other) should flush drawing: %v", err)
	}
	nodeAfterSwitch, _ := state.App().GetNode(ctx, info.ID)
	if nodeAfterSwitch.Rev != nodeAfterBlur.Rev+1 {
		t.Fatalf("tab switch did not flush drawing: rev %d -> %d", nodeAfterBlur.Rev, nodeAfterSwitch.Rev)
	}
	if err := state.App().ActiveVault().WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	search, _ := state.App().Search(ctx, vault.SearchRequest{Query: "Tab Switch Label"})
	found := false
	for _, hit := range search.Results {
		if hit.DocID == info.ID && hit.BlockID == "drawing_text" {
			found = true
		}
	}
	if !found {
		t.Fatalf("flushed drawing text not indexed: %+v", search.Results)
	}

	// Close active drawing tab flushes pending changes before closing.
	if _, err := state.OpenTab(ctx, info.ID); err != nil {
		t.Fatalf("reopen drawing: %v", err)
	}
	nodeBeforeClose, _ := state.App().GetNode(ctx, info.ID)
	setDirty(`{"schemaVersion":1,"elements":[{"id":"e3","text":"Close Label"}],"edges":[]}`)
	if _, err := state.CloseActiveTab(ctx); err != nil {
		t.Fatalf("CloseActiveTab: %v", err)
	}
	nodeAfterClose, _ := state.App().GetNode(ctx, info.ID)
	if nodeAfterClose.Rev != nodeBeforeClose.Rev+1 {
		t.Fatalf("close did not flush drawing: rev %d -> %d", nodeBeforeClose.Rev, nodeAfterClose.Rev)
	}
}

func TestEmbeddedDrawingBridgeProtocolResolutionAndStandaloneCopy(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "")
	hostDoc, err := state.CreateDocument(ctx, "", "Host KDoc", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Host"}}},
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{
				"drawingId": "drw_proto", "version": float64(1), "title": "Proto Board", "width": float64(400),
			}},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument(host): %v", err)
	}
	pngBase64 := base64.StdEncoding.EncodeToString(testPNGBytes(t))
	saved, err := bridge.SaveEmbeddedDrawing(ctx, desktop.SaveEmbeddedDrawingRequest{
		HostDocID:        hostDoc.ID,
		DrawingID:        "drw_proto",
		Title:            "Proto Board",
		SchemaJSON:       testDrawingSchema,
		PreviewSVG:       testDrawingSVG,
		PreviewPNGBase64: pngBase64,
	})
	if err != nil {
		t.Fatalf("SaveEmbeddedDrawing: %v", err)
	}
	if saved.Key != "drw_proto#1" || saved.DrawingID != "drw_proto" || saved.Version != 1 ||
		saved.SchemaObjectID == "" || saved.SVGObjectID == "" || saved.PNGObjectID == "" {
		t.Fatalf("embedded save result = %+v", saved)
	}
	hostNode, err := state.App().GetNode(ctx, hostDoc.ID)
	if err != nil {
		t.Fatalf("GetNode(host): %v", err)
	}
	if verdict, issues := kdoc.NewFormal().Validate(readDesktopNodeKDoc(t, state.App().ActiveVault(), hostNode)); verdict != kdoc.VerdictValid {
		t.Fatalf("host KDoc AST invalid after embedded save: %+v", issues)
	}
	if _, ok := vault.ExtractEmbeddedDrawingRefs(hostNode.Sidecars)["drw_proto#1"]; !ok {
		t.Fatalf("host envelope missing embedded_drawing sidecars: %+v", hostNode.Sidecars)
	}

	loaded, err := bridge.GetEmbeddedDrawing(ctx, "drw_proto", 1)
	if err != nil || !loaded.Available || !strings.Contains(loaded.SchemaJSON, "Desktop Drawing Label") ||
		loaded.WidthPx != 400 || loaded.HeightPx != 300 {
		t.Fatalf("GetEmbeddedDrawing = %+v err=%v", loaded, err)
	}

	// mygo://drawing prefers active Node Envelope synced assets (cache is empty).
	handler := desktop.NewProtocolHandler(nil,
		desktop.NewVaultAssetResolver(func() *vault.Vault { return state.App().ActiveVault() }),
		desktop.NewVaultDrawingResolver(func() *vault.Vault { return state.App().ActiveVault() }),
	)
	get := func(target string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	svgRec := get("mygo://drawing/drw_proto/1", nil)
	if svgRec.Code != http.StatusOK || svgRec.Header().Get("Content-Type") != "image/svg+xml" ||
		svgRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET embedded drawing svg status=%d headers=%v", svgRec.Code, svgRec.Header())
	}
	if !bytes.Equal(svgRec.Body.Bytes(), []byte(testDrawingSVG)) {
		t.Fatalf("served embedded svg mismatch: %q", svgRec.Body.String())
	}
	rangeRec := get("mygo://drawing/drw_proto/1", map[string]string{"Range": "bytes=0-3"})
	if rangeRec.Code != http.StatusPartialContent || !bytes.Equal(rangeRec.Body.Bytes(), []byte("<svg")) {
		t.Fatalf("range drawing status=%d body=%q", rangeRec.Code, rangeRec.Body.String())
	}
	pngRec := get("mygo://drawing/drw_proto/1?format=png", nil)
	if pngRec.Code != http.StatusOK || pngRec.Header().Get("Content-Type") != "image/png" ||
		!bytes.Equal(pngRec.Body.Bytes(), testPNGBytes(t)) {
		t.Fatalf("GET embedded drawing png status=%d len=%d", pngRec.Code, pngRec.Body.Len())
	}
	headReq := httptest.NewRequest(http.MethodHead, "mygo://drawing/drw_proto/1", nil)
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD drawing status=%d bodyLen=%d", headRec.Code, headRec.Body.Len())
	}
	for _, bad := range []string{
		"mygo://drawing/../etc/1",
		"mygo://drawing/drw_proto/not-a-version",
		"mygo://drawing/drw_proto/+1",
		"mygo://drawing/drw_proto/1?format=gif",
		"mygo://drawing/%2e%2e%2fetc/1",
		"mygo://drawing/drw_missing/1",
	} {
		rec := get(bad, nil)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "root:") {
			t.Fatalf("GET %s should be rejected, status=%d body=%q", bad, rec.Code, rec.Body.String())
		}
	}

	// Fallback to historical .vault/cache/drawings still works.
	if _, err := state.App().ActiveVault().StoreDrawing(ctx, vault.DrawingInput{
		DrawingID: "drw_cache", Version: 2, Title: "Cached Board",
		SchemaData: []byte(testDrawingSchema), SVGData: []byte(testDrawingSVG), PNGData: testPNGBytes(t),
	}); err != nil {
		t.Fatalf("StoreDrawing(cache): %v", err)
	}
	cacheRec := get("mygo://drawing/drw_cache/2", nil)
	if cacheRec.Code != http.StatusOK || !bytes.Equal(cacheRec.Body.Bytes(), []byte(testDrawingSVG)) {
		t.Fatalf("fallback cached drawing status=%d body=%q", cacheRec.Code, cacheRec.Body.String())
	}
	preview, err := bridge.GetDrawingPreview(ctx, "drw_proto", 1)
	if err != nil || !preview.Available || preview.Src != "mygo://drawing/drw_proto/1" {
		t.Fatalf("GetDrawingPreview(embedded) = %+v err=%v", preview, err)
	}

	// Save embedded drawing as standalone Drawing node.
	standalone, err := bridge.SaveEmbeddedDrawingAsNode(ctx, hostDoc.ID, "drw_proto", 1, "Standalone Proto")
	if err != nil {
		t.Fatalf("SaveEmbeddedDrawingAsNode: %v", err)
	}
	if standalone.ID == "" || standalone.Title != "Standalone Proto" {
		t.Fatalf("standalone node info = %+v", standalone)
	}
	standaloneNode, err := state.App().GetNode(ctx, standalone.ID)
	if err != nil {
		t.Fatalf("GetNode(standalone): %v", err)
	}
	if standaloneNode.EffectiveDocType() != vault.DocTypeDrawing || standaloneNode.Payload == nil ||
		standaloneNode.Payload.ObjectID != saved.SchemaObjectID ||
		standaloneNode.SidecarObjectID(vault.SidecarPreviewSVG) != saved.SVGObjectID ||
		standaloneNode.SidecarObjectID(vault.SidecarPreviewPNG) != saved.PNGObjectID ||
		vault.MetaInt(standaloneNode.Meta, "width_px") != 400 || vault.MetaInt(standaloneNode.Meta, "height_px") != 300 {
		t.Fatalf("standalone node = %+v", standaloneNode)
	}
	// Verify the host document's embedded sidecars still protect its objects via sync contract.
	hostNode, _ = state.App().GetNode(ctx, hostDoc.ID)
	refs := state.App().ActiveVault().NodeReferencedObjectIDs(hostNode)
	for _, sha := range []string{saved.SchemaObjectID, saved.SVGObjectID, saved.PNGObjectID} {
		found := false
		for _, ref := range refs {
			if ref == sha {
				found = true
			}
		}
		if !found {
			t.Fatalf("host NodeReferencedObjectIDs missing embedded object %s: %v", sha, refs)
		}
	}
	_ = io.Discard
}

func TestDesktopDrawingConflictFetchesRemoteSVGBeforePreview(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &mergeFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	node, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title:      "Conflict Board",
		SchemaData: []byte(testDrawingSchema),
		SVGData:    []byte(testDrawingSVG),
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	if _, err := state.OpenTab(ctx, node.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}

	localSchema := `{"schemaVersion":1,"elements":[{"id":"l1","text":"Local Board"}],"edges":[]}`
	localSVG := `<svg xmlns="http://www.w3.org/2000/svg" width="240" height="160"></svg>`
	if _, err := v.SaveDrawingDocument(ctx, node.ID, vault.DrawingBundle{
		SchemaData: []byte(localSchema), SVGData: []byte(localSVG),
	}); err != nil {
		t.Fatalf("SaveDrawingDocument(local): %v", err)
	}
	remoteSchema := `{"schemaVersion":1,"elements":[{"id":"r1","text":"Remote Board"}],"edges":[]}`
	remoteSchemaSHA, remoteSchemaSize := storeRemoteMarkdownBlob(t, srv, "remote.drawing.json", []byte(remoteSchema))
	remoteSVGSHA, _ := storeRemoteMarkdownBlob(t, srv, "remote.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="200"></svg>`))
	remotePNG := testPNGBytes(t)
	remotePNGSHA, remotePNGSize := storeRemoteMarkdownBlob(t, srv, "remote.png", remotePNG)
	remote := desktopRemoteDoc(t, srv, node.ID)
	remote.Payload = &vault.ObjectRef{
		ObjectID: remoteSchemaSHA, Filename: "conflict.drawing.json",
		MimeType: vault.DrawingMimeType, ByteSize: remoteSchemaSize,
	}
	remote.SetSidecar(vault.SidecarPreviewSVG, vault.ObjectRef{
		ObjectID: remoteSVGSHA, MimeType: "image/svg+xml",
	})
	remote.SetSidecar(vault.SidecarPreviewPNG, vault.ObjectRef{
		ObjectID: remotePNGSHA, MimeType: "image/png", ByteSize: remotePNGSize,
	})
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	putDesktopRemoteNodeAny(t, srv, remote)

	res, err := state.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict SyncNow = %+v err=%v", res, err)
	}
	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	if v.HasLocalObject(ctx, remoteSVGSHA) {
		t.Fatalf("remote preview SVG unexpectedly downloaded before merge open")
	}
	panel, err := state.OpenConflictMerge(ctx, conflicts[0].ID)
	if err != nil {
		t.Fatalf("OpenConflictMerge: %v", err)
	}
	if panel.DocType != "drawing" || !panel.DiffActive || panel.Drawing == nil {
		t.Fatalf("drawing conflict panel = %+v", panel)
	}
	for name, sha := range map[string]string{
		"schema": remoteSchemaSHA,
		"svg":    remoteSVGSHA,
		"png":    remotePNGSHA,
	} {
		if !v.HasLocalObject(ctx, sha) {
			t.Fatalf("remote drawing %s object %s not staged locally before preview", name, sha)
		}
	}
	if !panel.Drawing.RemotePreviewSVGAvailable || panel.Drawing.RemotePreviewSVGError != "" {
		t.Fatalf("drawing remote SVG availability = %+v", panel.Drawing)
	}
	applied := base.activeDocument()
	if applied.DocType != "drawing" || applied.ConflictMerge == nil || applied.ConflictMerge.Drawing == nil ||
		applied.ConflictMerge.Drawing.RemotePreviewSVGObjectID != remoteSVGSHA ||
		!applied.ConflictMerge.Drawing.RemotePreviewSVGAvailable {
		t.Fatalf("applied drawing conflict payload = %+v", applied.ConflictMerge)
	}
}

func TestDesktopDrawingConflictRemoteSVGFetchFailureIsGraceful(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &mergeFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	node, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title:      "Missing Preview Board",
		SchemaData: []byte(testDrawingSchema),
		SVGData:    []byte(testDrawingSVG),
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	localSchema := `{"schemaVersion":1,"elements":[{"id":"l2","text":"Local Missing"}],"edges":[]}`
	if _, err := v.SaveDrawingDocument(ctx, node.ID, vault.DrawingBundle{
		SchemaData: []byte(localSchema), SVGData: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="240" height="160"></svg>`),
	}); err != nil {
		t.Fatalf("SaveDrawingDocument(local): %v", err)
	}
	remoteSchemaSHA, remoteSchemaSize := storeRemoteMarkdownBlob(t, srv, "remote.drawing.json", []byte(`{"schemaVersion":1,"elements":[{"id":"r2","text":"Remote Missing"}],"edges":[]}`))
	missingSVGSHA := strings.Repeat("e", 64)
	remote := desktopRemoteDoc(t, srv, node.ID)
	remote.Payload = &vault.ObjectRef{
		ObjectID: remoteSchemaSHA, Filename: "missing.drawing.json",
		MimeType: vault.DrawingMimeType, ByteSize: remoteSchemaSize,
	}
	remote.SetSidecar(vault.SidecarPreviewSVG, vault.ObjectRef{
		ObjectID: missingSVGSHA, MimeType: "image/svg+xml",
	})
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	putDesktopRemoteNodeAny(t, srv, remote)

	res, err := state.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict SyncNow = %+v err=%v", res, err)
	}
	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	panel, err := state.OpenConflictMerge(ctx, conflicts[0].ID)
	if err != nil {
		t.Fatalf("OpenConflictMerge should surface graceful error, got: %v", err)
	}
	if !panel.DiffActive || panel.Drawing == nil {
		t.Fatalf("drawing conflict panel not opened: %+v", panel)
	}
	if panel.Drawing.RemotePreviewSVGAvailable || panel.Drawing.RemotePreviewSVGError == "" {
		t.Fatalf("missing remote SVG should surface graceful error: %+v", panel.Drawing)
	}
	applied := base.activeDocument()
	if applied.ConflictMerge == nil || applied.ConflictMerge.Drawing == nil ||
		applied.ConflictMerge.Drawing.RemotePreviewSVGError == "" {
		t.Fatalf("applied conflict payload missing drawing error: %+v", applied.ConflictMerge)
	}
}
