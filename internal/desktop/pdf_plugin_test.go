package desktop_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync/webtest"
)

func TestProtocolServesPDFJSStaticAssetsAndAssetRangeStreaming(t *testing.T) {
	ctx := context.Background()
	frontendFS := fstest.MapFS{
		"index.html":                                      {Data: []byte("<!doctype html>")},
		"pdfjs/pdf.worker.min.mjs":                        {Data: []byte("export default worker;")},
		"pdfjs/cmaps/Adobe-GB1-UCS2.bcmap":                {Data: []byte("BEGINCMAP\nENDBEGINCMAP\n")},
		"pdfjs/standard_fonts/LiberationSans-Regular.ttf": {Data: []byte("ttf-font-bytes")},
	}

	v, err := vault.CreateVault(ctx, filepath.Join(t.TempDir(), "vault"))
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()
	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	rec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	handler := desktop.NewProtocolHandler(frontendFS, desktop.NewVaultAssetResolver(func() *vault.Vault { return v }))

	get := func(target string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		for k, val := range headers {
			req.Header.Set(k, val)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Static worker, CMap and standard font are served offline with correct MIME.
	for _, tc := range []struct {
		target string
		mime   string
		body   string
	}{
		{"mygo://localhost/pdfjs/pdf.worker.min.mjs", "javascript", "export default worker"},
		{"mygo://localhost/pdfjs/cmaps/Adobe-GB1-UCS2.bcmap", "application/octet-stream", "BEGINCMAP"},
		{"mygo://localhost/pdfjs/standard_fonts/LiberationSans-Regular.ttf", "font/ttf", "ttf-font-bytes"},
	} {
		rec := get(tc.target, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%q", tc.target, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.mime) {
			t.Fatalf("GET %s Content-Type=%q want contains %q", tc.target, ct, tc.mime)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing nosniff", tc.target)
		}
		if !strings.Contains(rec.Body.String(), tc.body) {
			t.Fatalf("GET %s body=%q", tc.target, rec.Body.String())
		}
	}
	for _, bad := range []string{
		"mygo://localhost/pdfjs/../secret.txt",
		"mygo://localhost/pdfjs/cmaps/%2e%2e/secret.txt",
		"mygo://localhost/pdfjs/categories/../../secret.txt",
		"mygo://localhost/pdfjs/",
		"mygo://localhost/pdfjs/missing.mjs",
	} {
		rec := get(bad, nil)
		if rec.Code == http.StatusOK {
			t.Fatalf("GET %s unexpectedly succeeded body=%q", bad, rec.Body.String())
		}
	}

	// Range load of the original PDF through mygo://asset/<sha256>.
	full := get("mygo://asset/"+rec.SHA256, nil)
	if full.Code != http.StatusOK || !bytes.Equal(full.Body.Bytes(), pdfBytes) {
		t.Fatalf("full PDF GET status=%d body=%q", full.Code, full.Body.String())
	}
	if !strings.Contains(full.Header().Get("Accept-Ranges"), "bytes") {
		t.Fatalf("Accept-Ranges = %q", full.Header().Get("Accept-Ranges"))
	}
	rangeRec := get("mygo://asset/"+rec.SHA256, map[string]string{"Range": "bytes=0-7"})
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("range PDF GET status=%d, want 206", rangeRec.Code)
	}
	if got := rangeRec.Header().Get("Content-Range"); got != "bytes 0-7/"+itoa(len(pdfBytes)) {
		t.Fatalf("Content-Range = %q", got)
	}
	if body := rangeRec.Body.Bytes(); !bytes.Equal(body, []byte("%PDF-1.4")) {
		t.Fatalf("range body = %q", string(body))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestHostBridgeExportAnnotatedPDFWritesCopyAndLeavesBlobImmutable(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	original := []byte("%PDF-1.4\noriginal bytes\n")
	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", original)
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject ann: %v", err)
	}
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Paper",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "paper.pdf",
			MimeType: "application/pdf",
			ByteSize: pdfRec.ByteSize,
		},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {
				ObjectID: annRec.SHA256,
				Filename: "annotations.json",
				MimeType: "application/json",
				ByteSize: annRec.ByteSize,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	annotated := []byte("%PDF-1.7\nannotated copy with highlights\n%%EOF\n")
	outPath := filepath.Join(t.TempDir(), "paper-annotated.pdf")
	res, err := bridge.ExportAnnotatedPDF(ctx, desktop.ExportAnnotatedPDFRequest{
		DocID:      node.ID,
		OutPath:    outPath,
		DataBase64: base64.StdEncoding.EncodeToString(annotated),
	})
	if err != nil {
		t.Fatalf("ExportAnnotatedPDF: %v", err)
	}
	if res.Format != app.ExportFormatPDF || res.OutPath != outPath || res.ByteSize != len(annotated) || res.MediaType != "application/pdf" {
		t.Fatalf("export result = %+v", res)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil || !bytes.Equal(raw, annotated) {
		t.Fatalf("exported file = %q err=%v", string(raw), err)
	}
	// Original PDF object and node envelope references remain untouched.
	_, originalAfter, err := v.ReadObjectBytes(ctx, pdfRec.SHA256)
	if err != nil || !bytes.Equal(originalAfter, original) {
		t.Fatalf("original blob mutated: %q err=%v", string(originalAfter), err)
	}
	nodeAfter, err := v.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if nodeAfter.Payload == nil || nodeAfter.Payload.ObjectID != pdfRec.SHA256 || nodeAfter.SidecarObjectID(vault.SidecarAnnotations) != annRec.SHA256 || nodeAfter.Rev != node.Rev {
		t.Fatalf("export mutated node envelope: before=%+v after=%+v", node, nodeAfter)
	}

	// Reject non-PDF payloads and missing out path.
	_, err = bridge.ExportAnnotatedPDF(ctx, desktop.ExportAnnotatedPDFRequest{
		DocID:      node.ID,
		OutPath:    filepath.Join(t.TempDir(), "bad.pdf"),
		DataBase64: base64.StdEncoding.EncodeToString([]byte("not-a-pdf")),
	})
	if err == nil {
		t.Fatalf("ExportAnnotatedPDF accepted non-PDF bytes")
	}
	_, err = bridge.ExportAnnotatedPDF(ctx, desktop.ExportAnnotatedPDFRequest{
		DocID:      node.ID,
		DataBase64: base64.StdEncoding.EncodeToString(annotated),
	})
	if !errors.Is(err, app.ErrExportOutPathRequired) {
		t.Fatalf("missing out path err = %v, want ErrExportOutPathRequired", err)
	}
}

func TestHostBridgeExportAnnotatedPDFUsesSavePickerWhenOutPathMissing(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	pdfRec, _ := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\n"))
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	chosen := filepath.Join(t.TempDir(), "chosen-annotated.pdf")
	pickerCalled := false
	state.SavePicker = func(title, defaultPath string) (string, error) {
		pickerCalled = true
		if !strings.Contains(defaultPath, "paper") {
			t.Fatalf("defaultPath = %q, want paper filename", defaultPath)
		}
		return chosen, nil
	}
	bridge := desktop.NewHostBridge(state, "sample")
	if _, err := bridge.ExportAnnotatedPDF(ctx, desktop.ExportAnnotatedPDFRequest{
		DocID:      node.ID,
		DataBase64: base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\nannotated\n")),
	}); err != nil {
		t.Fatalf("ExportAnnotatedPDF: %v", err)
	}
	if !pickerCalled {
		t.Fatalf("SavePicker not invoked")
	}
	raw, err := os.ReadFile(chosen)
	if err != nil || !bytes.HasPrefix(raw, []byte("%PDF-1.4")) {
		t.Fatalf("chosen output %q err=%v", raw, err)
	}
}

func TestDesktopPDFAnnotationConflictPanelMergeByIDAndUpdatedAt(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\nbody\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject pdf: %v", err)
	}
	baseAnn, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject base ann: %v", err)
	}
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "annotations.json", MimeType: "application/json", ByteSize: baseAnn.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	localAnn, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{
		"version":"1.0",
		"annotations":[
			{"id":"a1","pageIndex":0,"type":"highlight","metadata":{"createdAt":100,"updatedAt":300,"content":"local newer"}},
			{"id":"tie","pageIndex":0,"type":"text","metadata":{"createdAt":100,"updatedAt":200,"content":"local tie"}}
		]
	}`))
	if err != nil {
		t.Fatalf("StoreBlobObject local ann: %v", err)
	}
	updatePDFNodeLocal(t, v, node.ID, func(in *vault.ResolvedNodeInput) {
		if in.Sidecars == nil {
			in.Sidecars = map[string]vault.ObjectRef{}
		}
		in.Sidecars[vault.SidecarAnnotations] = vault.ObjectRef{
			ObjectID: localAnn.SHA256, Filename: "annotations.json", MimeType: "application/json", ByteSize: localAnn.ByteSize,
		}
	})
	remoteRaw := []byte(`{
		"version":"1.0",
		"annotations":[
			{"id":"a1","pageIndex":0,"type":"highlight","metadata":{"createdAt":100,"updatedAt":200,"content":"remote older"}},
			{"id":"tie","pageIndex":0,"type":"text","metadata":{"createdAt":100,"updatedAt":200,"content":"remote tie"}},
			{"id":"a2","pageIndex":1,"type":"underline","metadata":{"createdAt":100,"updatedAt":150,"content":"remote only"}}
		]
	}`)
	remoteAnnSHA := putDesktopRemoteAsset(t, srv, "annotations.json", "application/json", remoteRaw)
	remote := desktopRemoteDoc(t, srv, node.ID)
	remote.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{
		ObjectID: remoteAnnSHA, Filename: "annotations.json", MimeType: "application/json", ByteSize: int64(len(remoteRaw)),
	})
	remote.Rev++
	if remote.Payload != nil {
		remote.ContentHash = vault.ObjectContentHash(remote.Payload.ObjectID)
	}
	if remote.Tags == nil {
		remote.Tags = []string{}
	}
	remoteRawEnvelope, err := vault.CanonicalEnvelopeJSON(remote)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON remote: %v", err)
	}
	srv.SetFile("nodes/"+remote.ID+vault.NodeFileSuffix, remoteRawEnvelope)
	if res, err := state.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v err=%v", conflicts, err)
	}
	cid := conflicts[0].ID
	panel, err := state.OpenConflictMerge(ctx, cid)
	if err != nil {
		t.Fatalf("OpenConflictMerge: %v", err)
	}
	if panel.File == nil || panel.File.AnnotationsMerge == nil {
		t.Fatalf("panel missing annotations merge detail: %+v", panel)
	}
	if !panel.File.AnnotationsOnly || panel.File.PayloadConflict {
		t.Fatalf("panel classification = %+v", panel.File)
	}
	auto := panel.File.AnnotationsMerge
	if auto.MergedCount != 3 {
		t.Fatalf("auto merged count = %d, want 3", auto.MergedCount)
	}
	if len(auto.Conflicts) != 1 || auto.Conflicts[0].Kind != "annotation" || auto.Conflicts[0].ID != "tie" {
		t.Fatalf("annotation conflicts = %+v", auto.Conflicts)
	}
	// Per-item choice overrides the equal-timestamp tie.
	if err := state.SetConflictAnnotationChoice("annotation:tie", "remote"); err != nil {
		t.Fatalf("SetConflictAnnotationChoice: %v", err)
	}
	beforeResolve, err := v.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode before resolve: %v", err)
	}
	resolved, err := state.ConfirmConflictMerge(ctx)
	if err != nil {
		t.Fatalf("ConfirmConflictMerge: %v", err)
	}
	if resolved.Rev != beforeResolve.Rev+1 {
		t.Fatalf("resolved rev = %d, want %d", resolved.Rev, beforeResolve.Rev+1)
	}
	if resolved.Payload == nil || resolved.Payload.ObjectID != pdfRec.SHA256 {
		t.Fatalf("PDF payload changed during annotations merge: %+v", resolved.Payload)
	}
	resolvedAnnID := resolved.SidecarObjectID(vault.SidecarAnnotations)
	if resolvedAnnID == "" || resolvedAnnID == localAnn.SHA256 || resolvedAnnID == remoteAnnSHA {
		t.Fatalf("annotations sidecar not re-created: %q", resolvedAnnID)
	}
	_, mergedRaw, err := v.ReadObjectBytes(ctx, resolvedAnnID)
	if err != nil {
		t.Fatalf("ReadObjectBytes merged: %v", err)
	}
	var merged struct {
		Version     string `json:"version"`
		Annotations []struct {
			ID       string `json:"id"`
			Metadata struct {
				Content string `json:"content"`
			} `json:"metadata"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal(mergedRaw, &merged); err != nil {
		t.Fatalf("decode merged annotations: %v raw=%s", err, mergedRaw)
	}
	byID := map[string]string{}
	for _, a := range merged.Annotations {
		byID[a.ID] = a.Metadata.Content
	}
	if merged.Version != "1.0" || len(merged.Annotations) != 3 {
		t.Fatalf("merged pdf data = %+v raw=%s", merged, mergedRaw)
	}
	if byID["a1"] != "local newer" || byID["a2"] != "remote only" || byID["tie"] != "remote tie" {
		t.Fatalf("merged annotation contents = %+v raw=%s", byID, mergedRaw)
	}
	if cs, _ := state.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("conflict not cleared: %+v", cs)
	}
	if res, err := state.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("post-merge sync = %+v err=%v", res, err)
	}
	// Original PDF bytes still unchanged after sync.
	_, pdfAfter, err := v.ReadObjectBytes(ctx, pdfRec.SHA256)
	if err != nil || string(pdfAfter) != "%PDF-1.4\nbody\n" {
		t.Fatalf("original PDF bytes changed: %q err=%v", string(pdfAfter), err)
	}
}

func updatePDFNodeLocal(t *testing.T, v *vault.Vault, id string, fn func(*vault.ResolvedNodeInput)) {
	t.Helper()
	ctx := context.Background()
	node, err := v.GetNode(ctx, id)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	in := vault.ResolvedNodeInput{
		Title:     node.Title,
		SortOrder: node.SortOrder,
		Tags:      append([]string(nil), node.Tags...),
		Payload:   node.Payload,
		Sidecars:  vault.CloneSidecars(node.Sidecars),
		Meta:      vault.CloneMeta(node.Meta),
	}
	if node.ParentID != nil {
		p := *node.ParentID
		in.ParentID = &p
	}
	fn(&in)
	if _, err := v.ApplyResolvedNode(ctx, id, in); err != nil {
		t.Fatalf("ApplyResolvedNode: %v", err)
	}
}

func putDesktopRemoteAsset(t *testing.T, srv *webtest.Server, filename, _ string, data []byte) string {
	t.Helper()
	sha := desktop.SumSHA256Hex(data)
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	if ext == "" {
		ext = "json"
	}
	rel := "objects/" + sha[:2] + "/" + sha + "." + ext
	srv.SetFile(rel, data)
	return sha
}

func TestPDFSidecarFlushLifecycleViewStateAnchorAndSync(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetPluginRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	v := state.App().ActiveVault()
	pdfBytes := []byte("%PDF-1.4\noriginal pdf immutable\n%%EOF\n")
	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", pdfBytes)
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
	other, err := state.CreateDocument(ctx, "", "Other", testDocMap("other"))
	if err != nil {
		t.Fatalf("CreateDocument other: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	pdfTab, err := state.OpenTab(ctx, pdfNode.ID)
	if err != nil {
		t.Fatalf("OpenTab pdf: %v", err)
	}
	if !pdfTab.ObjectReady || pdfTab.DocType != "file" || pdfTab.MimeType != "application/pdf" {
		t.Fatalf("pdf tab = %+v", pdfTab)
	}

	firstAnnotations := map[string]any{
		"version": "1.0",
		"annotations": []any{
			map[string]any{
				"id": "a1", "pageIndex": float64(1), "type": "highlight",
				"metadata": map[string]any{"createdAt": float64(10), "updatedAt": float64(20), "content": "first note"},
			},
		},
	}
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   pdfNode.ID,
		DocType: "file",
		Dirty:   true,
		EditSeq: 2,
		Page:    3,
		Zoom:    1.5,
		ViewState: map[string]any{
			"page": float64(3), "zoom": 1.5, "scrollTop": float64(0),
		},
		DirtyPayload: &desktop.PluginFlushPayload{
			Kind:           "pdf_annotations",
			PDFAnnotations: firstAnnotations,
		},
	})
	// Switching tabs flushes the dirty PDF annotations sidecar synchronously.
	if _, err := state.OpenTab(ctx, other.ID); err != nil {
		t.Fatalf("OpenTab other: %v", err)
	}
	nodeAfterSwitch, err := v.GetNode(ctx, pdfNode.ID)
	if err != nil {
		t.Fatalf("GetNode after switch: %v", err)
	}
	switchAnnID := nodeAfterSwitch.SidecarObjectID(vault.SidecarAnnotations)
	if nodeAfterSwitch.Rev != pdfNode.Rev+1 || switchAnnID == "" {
		t.Fatalf("sidecar not saved on tab switch: %+v", nodeAfterSwitch)
	}
	if nodeAfterSwitch.Payload == nil || nodeAfterSwitch.Payload.ObjectID != pdfRec.SHA256 {
		t.Fatalf("original PDF payload rewritten: %+v", nodeAfterSwitch.Payload)
	}
	_, pdfDataAfter, err := v.ReadObjectBytes(ctx, pdfRec.SHA256)
	if err != nil || !bytes.Equal(pdfDataAfter, pdfBytes) {
		t.Fatalf("PDF bytes changed: %q err=%v", string(pdfDataAfter), err)
	}
	_, savedAnn, err := v.ReadObjectBytes(ctx, switchAnnID)
	if err != nil {
		t.Fatalf("ReadObjectBytes annotations: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(savedAnn, &decoded); err != nil || decoded["version"] != "1.0" {
		t.Fatalf("annotations JSON = %s err=%v", savedAnn, err)
	}
	// Sidecar update marks local sync dirty and next sync pushes doc + sidecar.
	rec, ok, err := v.SyncState().Get(ctx, pdfNode.ID)
	if err != nil || !ok || !rec.LocalDirty {
		t.Fatalf("sync record after sidecar save = %+v ok=%v err=%v", rec, ok, err)
	}
	// Tab view state persisted across the switch.
	tabs, _ := state.ListTabs(ctx)
	var pdfTabInfo *desktop.TabInfo
	for i := range tabs {
		if tabs[i].DocID == pdfNode.ID {
			pdfTabInfo = &tabs[i]
		}
	}
	if pdfTabInfo == nil || pdfTabInfo.Page != 3 || pdfTabInfo.Zoom != 1.5 {
		t.Fatalf("pdf tab view state lost: %+v", pdfTabInfo)
	}
	if res, err := state.SyncNow(ctx); err != nil || res.Pushed == 0 || res.Conflicts != 0 {
		t.Fatalf("SyncNow after sidecar save = %+v err=%v", res, err)
	}
	sidecarRel := "objects/" + switchAnnID[:2] + "/" + switchAnnID + ".json"
	if !srv.Exists(sidecarRel) {
		t.Fatalf("annotations sidecar %s not pushed to WebDAV", sidecarRel)
	}

	// Blur flush persists a second annotation revision.
	if _, err := state.ActivateTab(ctx, pdfTab.ID); err != nil {
		t.Fatalf("ActivateTab pdf: %v", err)
	}
	applied := rt.activeDocument()
	if applied.DocID != pdfNode.ID || applied.Sidecars[vault.SidecarAnnotations].ObjectID != switchAnnID ||
		applied.ViewState["page"] != float64(3) || applied.ViewState["zoom"] != 1.5 {
		t.Fatalf("active PDF payload restore = %+v", applied)
	}
	secondAnnotations := map[string]any{
		"version": "1.0",
		"annotations": []any{
			map[string]any{"id": "a1", "metadata": map[string]any{"content": "edited on blur"}},
		},
	}
	rt.setBuffer(desktop.EditorBuffer{
		DocID: pdfNode.ID, DocType: "file", Dirty: true, EditSeq: 3,
		DirtyPayload: &desktop.PluginFlushPayload{Kind: "pdf_annotations", PDFAnnotations: secondAnnotations},
	})
	if _, err := state.OnWindowBlur(ctx); err != nil {
		t.Fatalf("OnWindowBlur: %v", err)
	}
	nodeAfterBlur, _ := v.GetNode(ctx, pdfNode.ID)
	blurAnnID := nodeAfterBlur.SidecarObjectID(vault.SidecarAnnotations)
	if nodeAfterBlur.Rev != nodeAfterSwitch.Rev+1 || blurAnnID == switchAnnID {
		t.Fatalf("blur flush did not save sidecar: before=%+v after=%+v", nodeAfterSwitch, nodeAfterBlur)
	}
	// Close flush persists a third revision.
	thirdAnnotations := map[string]any{
		"version": "1.0",
		"annotations": []any{
			map[string]any{"id": "a2", "metadata": map[string]any{"content": "saved on close"}},
		},
	}
	rt.setBuffer(desktop.EditorBuffer{
		DocID: pdfNode.ID, DocType: "file", Dirty: true, EditSeq: 4,
		DirtyPayload: &desktop.PluginFlushPayload{Kind: "pdf_annotations", PDFAnnotations: thirdAnnotations},
	})
	if _, err := state.CloseTab(ctx, pdfTab.ID); err != nil {
		t.Fatalf("CloseTab pdf: %v", err)
	}
	nodeAfterClose, _ := v.GetNode(ctx, pdfNode.ID)
	closeAnnID := nodeAfterClose.SidecarObjectID(vault.SidecarAnnotations)
	if nodeAfterClose.Rev != nodeAfterBlur.Rev+1 || closeAnnID == blurAnnID {
		t.Fatalf("close flush did not save sidecar: before=%+v after=%+v", nodeAfterBlur, nodeAfterClose)
	}
	if nodeAfterClose.Payload == nil || nodeAfterClose.Payload.ObjectID != pdfRec.SHA256 {
		t.Fatalf("flush lifecycle rewrote original PDF payload: %+v", nodeAfterClose.Payload)
	}

	// #page_N anchor payload carries annotations sidecar and view state for restore.
	rt.current = desktop.ActiveNodePayload{}
	if _, err := state.OpenDocumentAt(ctx, pdfNode.ID, "page_2", 0); err != nil {
		t.Fatalf("OpenDocumentAt pdf anchor: %v", err)
	}
	anchorApplied := rt.activeDocument()
	if anchorApplied.DocID != pdfNode.ID || anchorApplied.Anchor != "page_2" ||
		anchorApplied.Sidecars[vault.SidecarAnnotations].ObjectID != closeAnnID ||
		anchorApplied.ObjectURL != "mygo://asset/"+pdfRec.SHA256 || !anchorApplied.ObjectReady {
		t.Fatalf("anchored PDF payload = %+v", anchorApplied)
	}
}

func TestDesktopPDFAnnotationConflictUsesRuntimeMergedSidecar(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	rt := newMergeFakeRuntime()
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	pdfRec, _ := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\nbody\n"))
	baseAnn, _ := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[]}`))
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "annotations.json", MimeType: "application/json", ByteSize: baseAnn.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	localAnn, _ := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[{"id":"tie","metadata":{"content":"local"}}]}`))
	updatePDFNodeLocal(t, v, node.ID, func(in *vault.ResolvedNodeInput) {
		if in.Sidecars == nil {
			in.Sidecars = map[string]vault.ObjectRef{}
		}
		in.Sidecars[vault.SidecarAnnotations] = vault.ObjectRef{
			ObjectID: localAnn.SHA256, Filename: "annotations.json", MimeType: "application/json", ByteSize: localAnn.ByteSize,
		}
	})
	remoteRaw := []byte(`{"version":"1.0","annotations":[{"id":"tie","metadata":{"content":"remote"}}]}`)
	remoteSHA := putDesktopRemoteAsset(t, srv, "annotations.json", "application/json", remoteRaw)
	remote := desktopRemoteDoc(t, srv, node.ID)
	remote.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{
		ObjectID: remoteSHA, Filename: "annotations.json", MimeType: "application/json", ByteSize: int64(len(remoteRaw)),
	})
	remote.Rev++
	if remote.Payload != nil {
		remote.ContentHash = vault.ObjectContentHash(remote.Payload.ObjectID)
	}
	if remote.Tags == nil {
		remote.Tags = []string{}
	}
	envRaw, _ := vault.CanonicalEnvelopeJSON(remote)
	srv.SetFile("nodes/"+remote.ID+vault.NodeFileSuffix, envRaw)
	if res, err := state.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := state.ListConflicts(ctx)
	cid := conflicts[0].ID
	panel, err := state.OpenConflictMerge(ctx, cid)
	if err != nil {
		t.Fatalf("OpenConflictMerge: %v", err)
	}
	if !panel.DiffActive || panel.File == nil || panel.File.AnnotationsMerge == nil {
		t.Fatalf("PDF conflict panel = %+v", panel)
	}
	applied := rt.activeDocument()
	if applied.DocID != node.ID || applied.DocType != "file" || applied.ViewMode != desktop.TabViewConflict ||
		applied.ConflictMerge == nil || applied.ConflictMerge.File == nil || !applied.ConflictMerge.File.AnnotationsOnly {
		t.Fatalf("PDF conflict payload not applied to runtime: %+v", applied)
	}
	rt.setMergeState(desktop.ConflictMergeState{
		ConflictID: cid,
		MergedPDFAnnotations: map[string]any{
			"version": "1.0",
			"annotations": []any{
				map[string]any{"id": "tie", "metadata": map[string]any{"content": "runtime remote choice"}},
			},
		},
		AnnotationChoices: map[string]string{"annotation:tie": "remote"},
	})
	resolved, err := state.ConfirmConflictMerge(ctx)
	if err != nil {
		t.Fatalf("ConfirmConflictMerge: %v", err)
	}
	if resolved.Payload == nil || resolved.Payload.ObjectID != pdfRec.SHA256 {
		t.Fatalf("PDF payload changed: %+v", resolved.Payload)
	}
	_, mergedRaw, _ := v.ReadObjectBytes(ctx, resolved.SidecarObjectID(vault.SidecarAnnotations))
	if !strings.Contains(string(mergedRaw), "runtime remote choice") {
		t.Fatalf("runtime merged annotations not persisted: %s", mergedRaw)
	}
}
