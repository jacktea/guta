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
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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

func TestExportNodeWithPickerDefaultFilenamesCancelAndTypstGuidance(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "资料目录")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	doc, err := state.CreateDocument(ctx, folder.ID, "架构设计笔记", testDocMap("initial export body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}

	// Mark active tab dirty so export flushes latest content first.
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   doc.ID,
		DocType: "kdoc",
		Dirty:   true,
		EditSeq: 1,
		Kdoc:    testDocMap("flushed before export"),
	})
	if err := state.NotifyEditorDirty(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "picked-dir")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	type pickCall struct {
		title       string
		defaultPath string
		filterName  string
		exts        []string
	}
	var calls []pickCall
	var nextPick string
	state.SavePickerWithFilter = func(title, defaultPath, filterName string, extensions []string) (string, error) {
		calls = append(calls, pickCall{title: title, defaultPath: defaultPath, filterName: filterName, exts: append([]string(nil), extensions...)})
		return nextPick, nil
	}

	// 1. Export as MD: default filename = "<title>.md", flushes dirty edits.
	nextPick = filepath.Join(outDir, "custom-name.md")
	res, cancelled, err := state.ExportNodeWithPicker(ctx, doc.ID, "md")
	if err != nil || cancelled {
		t.Fatalf("ExportNodeWithPicker(md) cancelled=%v err=%v", cancelled, err)
	}
	if len(calls) != 1 || filepath.Base(calls[0].defaultPath) != "架构设计笔记.md" || !slices.Equal(calls[0].exts, []string{"md"}) {
		t.Fatalf("md picker call = %+v", calls)
	}
	if res.OutPath != nextPick {
		t.Fatalf("md res.OutPath = %q, want %q", res.OutPath, nextPick)
	}
	data, err := os.ReadFile(nextPick)
	if err != nil || !strings.Contains(string(data), "flushed before export") {
		t.Fatalf("exported md = %q err=%v", string(data), err)
	}

	// 2. Subsequent export remembers lastExportDir; DOCX default filename = "<title>.docx".
	nextPick = filepath.Join(outDir, "架构设计笔记.docx")
	resDocx, cancelled, err := state.ExportNodeWithPicker(ctx, doc.ID, "docx")
	if err != nil || cancelled || resDocx.Format != app.ExportFormatDOCX {
		t.Fatalf("ExportNodeWithPicker(docx) res=%+v cancelled=%v err=%v", resDocx, cancelled, err)
	}
	if got := calls[1].defaultPath; got != filepath.Join(outDir, "架构设计笔记.docx") {
		t.Fatalf("docx defaultPath = %q, want %q", got, filepath.Join(outDir, "架构设计笔记.docx"))
	}
	if !slices.Equal(calls[1].exts, []string{"docx"}) {
		t.Fatalf("docx exts = %v", calls[1].exts)
	}

	// 3. Cancelling SavePicker returns cancelled=true with no error status.
	nextPick = ""
	state.StatusMessage.Set("clean")
	_, cancelled, err = state.ExportNodeWithPicker(ctx, doc.ID, "md")
	if err != nil || !cancelled {
		t.Fatalf("cancelled ExportNodeWithPicker got cancelled=%v err=%v", cancelled, err)
	}
	if strings.Contains(state.StatusMessage.Peek(), "Error:") {
		t.Fatalf("cancel should not set error status: %q", state.StatusMessage.Peek())
	}

	// 4. Folder exported as md defaults to .zip.
	nextPick = ""
	_, cancelled, err = state.ExportNodeWithPicker(ctx, folder.ID, "md")
	if err != nil || !cancelled {
		t.Fatalf("folder md cancelled=%v err=%v", cancelled, err)
	}
	if last := calls[len(calls)-1]; filepath.Base(last.defaultPath) != "资料目录.zip" || !slices.Equal(last.exts, []string{"zip"}) {
		t.Fatalf("folder md picker call = %+v", last)
	}

	// 5. Missing Typst opens export settings guidance without popping SavePicker.
	callsBefore := len(calls)
	state.TypstBinPathInput.Set(filepath.Join(t.TempDir(), "no-such-typst"))
	state.SetTypstBinPathFromInput()
	state.SettingsOpen.Set(false)
	_, _, err = state.ExportNodeWithPicker(ctx, doc.ID, "pdf")
	var typstErr *export.TypstUnavailableError
	if !errors.As(err, &typstErr) {
		t.Fatalf("missing Typst pdf err = %v, want TypstUnavailableError", err)
	}
	if len(calls) != callsBefore {
		t.Fatalf("SavePicker should not open when Typst is unavailable")
	}
	if !state.SettingsOpen.Peek() || state.SettingsTab.Peek() != desktop.SettingsTabExport {
		t.Fatalf("settings not opened to export tab: open=%v tab=%q", state.SettingsOpen.Peek(), state.SettingsTab.Peek())
	}
}

func TestExportAndConvertMenusInShellUI(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	kdocNode, err := state.CreateDocument(ctx, "", "产品规划", testDocMap("plan body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	mdNode, err := state.App().CreateMarkdownDocument(ctx, nil, "说明文档", "readme.md", []byte("# Readme\n\nhello\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, kdocNode.ID); err != nil {
		t.Fatalf("OpenTab(kdoc): %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "ui-export")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var pickedDefault string
	pickedOut := filepath.Join(outDir, "产品规划.md")
	state.SavePickerWithFilter = func(title, defaultPath, filterName string, extensions []string) (string, error) {
		pickedDefault = defaultPath
		return pickedOut, nil
	}

	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()

	// Ribbon export button opens direct md/pdf/docx menu and triggers SavePicker.
	if err := tt.Click("导出"); err != nil {
		t.Fatalf("Click ribbon export: %v", err)
	}
	tt.Frame()
	if got := tt.Menu(); !slices.Equal(got, []string{"Markdown (.md)", "PDF (.pdf)", "Word (.docx)", "-", "发布为静态站点…"}) {
		t.Fatalf("ribbon export menu = %v", got)
	}
	if err := tt.ChooseMenuItem("Markdown (.md)"); err != nil {
		t.Fatalf("ChooseMenuItem Markdown: %v", err)
	}
	waitForCondition(t, tt, "UI export writes 产品规划.md", func() bool {
		_, statErr := os.Stat(pickedOut)
		return statErr == nil
	})
	if filepath.Base(pickedDefault) != "产品规划.md" {
		t.Fatalf("pickedDefault = %q, want basename 产品规划.md", pickedDefault)
	}
	if state.ExportDialogOpen.Peek() {
		t.Fatalf("legacy ExportDialogOpen should not open from ribbon export menu")
	}

	// KDoc doc nav bar More menu contains Export submenu (not Convert to KDoc).
	if err := tt.Click("文档操作"); err != nil {
		t.Fatalf("Click 文档操作 (kdoc): %v", err)
	}
	tt.Frame()
	kdocMenu := tt.Menu()
	if !slices.Contains(kdocMenu, "导出") {
		t.Fatalf("kdoc More menu missing 导出: %v", kdocMenu)
	}
	if slices.Contains(kdocMenu, "转为 KDoc") {
		t.Fatalf("kdoc More menu should not contain 转为 KDoc: %v", kdocMenu)
	}
	pickedSubmenuOut := filepath.Join(outDir, "产品规划-submenu.docx")
	pickedDefault = ""
	state.SavePickerWithFilter = func(title, defaultPath, filterName string, extensions []string) (string, error) {
		pickedDefault = defaultPath
		return pickedSubmenuOut, nil
	}
	if err := tt.ChooseMenuItem("导出", "Word (.docx)"); err != nil {
		t.Fatalf("ChooseMenuItem 导出 -> Word (.docx): %v", err)
	}
	waitForCondition(t, tt, "submenu export writes 产品规划-submenu.docx", func() bool {
		_, statErr := os.Stat(pickedSubmenuOut)
		return statErr == nil
	})
	if filepath.Base(pickedDefault) != "产品规划.docx" {
		t.Fatalf("submenu pickedDefault = %q, want basename 产品规划.docx", pickedDefault)
	}

	// Markdown doc nav bar More menu contains Convert to KDoc (not Export).
	if _, err := state.OpenTab(ctx, mdNode.ID); err != nil {
		t.Fatalf("OpenTab(md): %v", err)
	}
	tt.Frame()
	if err := tt.Click("文档操作"); err != nil {
		t.Fatalf("Click 文档操作 (md): %v", err)
	}
	tt.Frame()
	mdMenu := tt.Menu()
	if !slices.Contains(mdMenu, "转为 KDoc") {
		t.Fatalf("markdown More menu missing 转为 KDoc: %v", mdMenu)
	}
	if slices.Contains(mdMenu, "导出") {
		t.Fatalf("markdown More menu should not contain 导出: %v", mdMenu)
	}
	tt.CloseMenu()
}
