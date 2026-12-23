package desktop_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/vault"
)

func writeImportPNG(t *testing.T, path string) []byte {
	t.Helper()
	data := testPNGBytes(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestShellImportExportTypstGuidanceAndDrawingPreview(t *testing.T) {
	ctx, state, rt, docA, _ := setupTabState(t)
	tmp := t.TempDir()

	// Open tab A and remember its state; import/export must not disturb it.
	tabA, err := state.OpenTab(ctx, docA.ID)
	if err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if err := state.UpdateTabScroll(ctx, docA.ID, 42); err != nil {
		t.Fatal(err)
	}
	bufBefore := rt.buffer()
	state.SelectedNodeID.Set("")

	// Import markdown with embedded local image through the shell.
	mdDir := filepath.Join(tmp, "md")
	pngBytes := writeImportPNG(t, filepath.Join(mdDir, "pic.png"))
	mdPath := filepath.Join(mdDir, "import.md")
	if err := os.WriteFile(mdPath, []byte("# Shell Imported\n\n![Pic](pic.png)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.ImportConvertToKDoc.Set(true)
	state.ImportFilePath.Set(mdPath)
	state.ImportFromInput()
	if state.ImportFilePath.Peek() != "" || state.ImportDialogOpen.Peek() {
		t.Fatalf("import dialog state not cleared: path=%q open=%v", state.ImportFilePath.Peek(), state.ImportDialogOpen.Peek())
	}
	if !strings.Contains(state.StatusMessage.Peek(), "Imported md") {
		t.Fatalf("import status = %q", state.StatusMessage.Peek())
	}
	items := state.TreeItems.Peek()
	var importedItem *desktop.TreeItem
	for i := range items {
		if items[i].Title == "Shell Imported" {
			importedItem = &items[i]
		}
	}
	if importedItem == nil {
		t.Fatalf("imported doc missing from tree: %+v", items)
	}
	node, err := state.App().GetNode(ctx, importedItem.ID)
	if err != nil {
		t.Fatalf("GetNode(imported): %v", err)
	}
	nodeKdoc := readDesktopNodeKDoc(t, state.App().ActiveVault(), node)
	if node.Rev != 1 || node.ContentHash == "" || nodeKdoc == nil {
		t.Fatalf("imported node = %+v", node)
	}
	wantSHA := transfer.SHA256Hex(pngBytes)
	foundImage := false
	for _, raw := range nodeKdoc["content"].([]any) {
		blk, _ := raw.(map[string]any)
		if blk != nil && blk["type"] == "image" {
			foundImage = true
			if blk["attrs"].(map[string]any)["assetId"] != wantSHA {
				t.Fatalf("imported image assetId = %v, want %s", blk["attrs"], wantSHA)
			}
		}
	}
	if !foundImage {
		t.Fatalf("imported markdown missing image block: %+v", nodeKdoc)
	}
	if _, err := state.App().ActiveVault().GetObjectRecord(ctx, wantSHA); err != nil {
		t.Fatalf("imported image object not indexed: %v", err)
	}

	// Export the imported doc to markdown from the native UI dialog helper.
	mdOut := filepath.Join(tmp, "exported.md")
	state.SelectedNodeID.Set(importedItem.ID)
	state.ExportOutPath.Set(mdOut)
	state.ExportSelectedFromUI("md")
	if !strings.Contains(state.StatusMessage.Peek(), "Exported md") {
		t.Fatalf("export status = %q", state.StatusMessage.Peek())
	}
	exportedMD, err := os.ReadFile(mdOut)
	if err != nil {
		t.Fatalf("read exported markdown: %v", err)
	}
	if !strings.Contains(string(exportedMD), "Shell Imported") || !strings.Contains(string(exportedMD), "kdoc://asset/"+wantSHA) {
		t.Fatalf("exported markdown content = %q", string(exportedMD))
	}

	// Explicit missing Typst path must surface structured guidance via UI settings.
	state.TypstBinPathInput.Set(filepath.Join(tmp, "missing-typst"))
	state.SetTypstBinPathFromInput()
	if state.TypstAvailable.Peek() {
		t.Fatalf("TypstAvailable = true with missing explicit path")
	}
	if state.TypstGuidance.Peek() == "" || state.TypstDownloadURL.Peek() == "" {
		t.Fatalf("Typst guidance signals empty: guidance=%q url=%q", state.TypstGuidance.Peek(), state.TypstDownloadURL.Peek())
	}
	if !strings.Contains(state.TypstStatusText.Peek(), "unavailable") {
		t.Fatalf("TypstStatusText = %q", state.TypstStatusText.Peek())
	}
	// Exporting PDF now opens settings with guidance instead of writing a file.
	pdfOut := filepath.Join(tmp, "blocked.pdf")
	state.ExportOutPath.Set(pdfOut)
	state.SettingsOpen.Set(false)
	state.ExportSelectedFromUI("pdf")
	if !state.SettingsOpen.Peek() {
		t.Fatalf("missing Typst export should open settings guidance dialog")
	}
	if _, statErr := os.Stat(pdfOut); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("blocked PDF export left output file (err=%v)", statErr)
	}

	// Restore auto-detect for any following export checks.
	state.TypstBinPathInput.Set("")
	state.SetTypstBinPathFromInput()

	// Drawing snapshot preview + protocol serving through vault resolver.
	drawSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><rect width="120" height="80" fill="#f97316"/></svg>`)
	drawPNG := testPNGBytes(t)
	drawSchema := []byte(`{"schemaVersion":1,"elements":[],"edges":[]}`)
	if _, err := state.App().ActiveVault().StoreDrawing(ctx, vault.DrawingInput{
		DrawingID: "drw_shell", Version: 4, Title: "Shell Board", WidthPx: 120, HeightPx: 80,
		SchemaData: drawSchema, SVGData: drawSVG, PNGData: drawPNG,
	}); err != nil {
		t.Fatalf("StoreDrawing: %v", err)
	}
	drawDoc, err := state.CreateDocument(ctx, "", "Drawing Doc", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{
				"drawingId": "drw_shell", "version": float64(4), "title": "Shell Board", "width": float64(120),
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if verdict, issues := kdoc.NewFormal().Validate(readDesktopNodeKDoc(t, state.App().ActiveVault(), &drawDoc)); verdict != kdoc.VerdictValid {
		t.Fatalf("drawing doc invalid: %+v", issues)
	}
	drawPreview, err := desktop.NewHostBridge(state, "").GetDrawingPreview(ctx, "drw_shell", 4)
	if err != nil {
		t.Fatalf("GetDrawingPreview: %v", err)
	}
	if !drawPreview.Available || drawPreview.Src != "mygo://drawing/drw_shell/4" || drawPreview.Title != "Shell Board" {
		t.Fatalf("drawing preview = %+v", drawPreview)
	}
	missingPreview, err := desktop.NewHostBridge(state, "").GetDrawingPreview(ctx, "drw_shell", 9)
	if err != nil || missingPreview.Available {
		t.Fatalf("missing drawing preview = %+v err=%v", missingPreview, err)
	}

	handler := desktop.NewProtocolHandler(nil,
		desktop.NewVaultAssetResolver(func() *vault.Vault { return state.App().ActiveVault() }),
		desktop.NewVaultDrawingResolver(func() *vault.Vault { return state.App().ActiveVault() }),
	)
	// Default format serves SVG snapshot.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, drawPreview.Src, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("GET drawing svg status=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !bytes.Equal(body, drawSVG) {
		t.Fatalf("served drawing svg mismatch")
	}
	// Explicit format=png serves PNG snapshot.
	recPNG := httptest.NewRecorder()
	handler.ServeHTTP(recPNG, httptest.NewRequest(http.MethodGet, "mygo://drawing/drw_shell/4?format=png", nil))
	if recPNG.Code != http.StatusOK || recPNG.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET drawing png status=%d ct=%q", recPNG.Code, recPNG.Header().Get("Content-Type"))
	}
	bodyPNG, _ := io.ReadAll(recPNG.Result().Body)
	if !bytes.Equal(bodyPNG, drawPNG) {
		t.Fatalf("served drawing png mismatch")
	}
	for _, bad := range []string{
		"mygo://drawing/../etc/1",
		"mygo://drawing/drw_shell/not-a-version",
		"mygo://drawing/drw_shell/4?format=gif",
		"mygo://drawing/drw_missing/1",
	} {
		want := http.StatusNotFound
		if strings.Contains(bad, "../") || strings.Contains(bad, "not-a-version") || strings.Contains(bad, "format=gif") {
			want = http.StatusBadRequest
		}
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, bad, nil))
		if badRec.Code != want {
			t.Fatalf("GET %s status = %d, want %d", bad, badRec.Code, want)
		}
	}

	// Export with Mermaid via HostBridge/fake renderer must not disturb the active tab.
	mermaidDoc, err := state.CreateDocument(ctx, "", "Mermaid Shell", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Mermaid export"}}},
			map[string]any{"type": "mermaidBlock", "id": "m1", "attrs": map[string]any{"code": "flowchart LR\n  X --> Y"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderCalls := 0
	state.App().SetMermaidRenderer(export.MermaidRendererFunc(func(_ context.Context, code string) ([]byte, error) {
		renderCalls++
		return drawPNG, nil
	}))
	tabsBefore, err := state.ListTabs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mermaidOut := filepath.Join(tmp, "mermaid.docx")
	bridge := desktop.NewHostBridge(state, "")
	expRes, err := bridge.ExportNodes(ctx, app.ExportRequest{
		NodeIDs: []string{mermaidDoc.ID},
		Format:  app.ExportFormatDOCX,
		OutPath: mermaidOut,
	})
	if err != nil {
		t.Fatalf("HostBridge.ExportNodes(docx): %v", err)
	}
	if expRes.MermaidDiagrams != 1 || expRes.MermaidRendered != 1 || renderCalls != 1 {
		t.Fatalf("mermaid export result=%+v calls=%d", expRes, renderCalls)
	}
	if _, err := os.Stat(mermaidOut); err != nil {
		t.Fatalf("mermaid docx missing: %v", err)
	}
	tabsAfter, err := state.ListTabs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tabsBefore) != len(tabsAfter) || state.ActiveTabID.Peek() != tabA.ID {
		t.Fatalf("export disturbed tabs: before=%+v after=%+v active=%q", tabsBefore, tabsAfter, state.ActiveTabID.Peek())
	}
	for i := range tabsBefore {
		if tabsBefore[i] != tabsAfter[i] {
			t.Fatalf("tab %d changed during export: before=%+v after=%+v", i, tabsBefore[i], tabsAfter[i])
		}
	}
	if buf := rt.buffer(); buf.DocID != bufBefore.DocID || buf.Dirty != bufBefore.Dirty || buf.ScrollTop != bufBefore.ScrollTop || buf.Rev != bufBefore.Rev || string(mustJSON(t, buf.Kdoc)) != string(mustJSON(t, bufBefore.Kdoc)) {
		t.Fatalf("editor buffer changed during export: before=%+v after=%+v", bufBefore, buf)
	}

	// HostBridge.ImportFile also works for MCP/frontend facade calls.
	md2 := filepath.Join(tmp, "second.md")
	if err := os.WriteFile(md2, []byte("# Second Import\n\nBody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	imp, err := bridge.ImportFile(ctx, app.ImportFileRequest{FilePath: md2})
	if err != nil || imp.Format != "md" || len(imp.NodeIDs) != 1 {
		t.Fatalf("HostBridge.ImportFile = %+v err=%v", imp, err)
	}
}

func TestProtocolHandlerWithoutDrawingResolverReturns404(t *testing.T) {
	t.Parallel()
	handler := desktop.NewProtocolHandler(nil, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "mygo://drawing/drw_1/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("drawing without resolver status = %d, want 404", rec.Code)
	}
}
