package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

// minimalChinesePDF builds a self-contained one-page PDF using the predefined
// STSong-Light CID font with UniGB-UCS2-H so PDF.js must load the offline
// Adobe-GB1-UCS2 CMap to decode "中文测试".
func minimalChinesePDF() []byte {
	textHex := "4E2D65876D4B8BD5" // 中文测试 (UTF-16BE / UCS-2)
	content := fmt.Sprintf("BT /F1 24 Tf 24 110 Td <%s> Tj ET", textHex)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 320 200] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UCS2-H /DescendantFonts [6 0 R] >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> /FontDescriptor 7 0 R /DW 1000 >>",
		"<< /Type /FontDescriptor /FontName /STSong-Light /Flags 6 /FontBBox [-25 -254 1000 880] /ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 880 /StemV 80 >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(objects)+1)
	for i, body := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return buf.Bytes()
}

// chineseTextHex encodes text as UTF-16BE hex for PDF Unicode strings.
func chineseTextHex(text string) string {
	units := utf16.Encode([]rune(text))
	var b strings.Builder
	for _, u := range units {
		fmt.Fprintf(&b, "%04X", u)
	}
	return b.String()
}

// buildChinesePagesPDF builds a valid multi-page PDF using the predefined
// STSong-Light CID font + UniGB-UCS2-H. Empty page text produces a page with
// only a vector rectangle (no text layer), modeling an image-only/scanned PDF.
func buildChinesePagesPDF(texts []string) []byte {
	if len(texts) == 0 {
		texts = []string{""}
	}
	n := len(texts)
	pageIDs := make([]int, n)
	contentIDs := make([]int, n)
	for i := 0; i < n; i++ {
		pageIDs[i] = 3 + i
		contentIDs[i] = 3 + n + i
	}
	fontID := 3 + 2*n
	cidID := fontID + 1
	descID := fontID + 2
	objects := make([]string, 0, descID)
	objects = append(objects, "<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, 0, n)
	for _, id := range pageIDs {
		kids = append(kids, fmt.Sprintf("%d 0 R", id))
	}
	objects = append(objects, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	for i := 0; i < n; i++ {
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 420 240] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", fontID, contentIDs[i]))
	}
	for _, text := range texts {
		content := "q 0 0 20 20 re f Q"
		if text != "" {
			content = fmt.Sprintf("BT /F1 24 Tf 24 110 Td <%s> Tj ET", chineseTextHex(text))
		}
		objects = append(objects, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	}
	objects = append(objects,
		"<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UCS2-H /DescendantFonts ["+fmt.Sprintf("%d 0 R", cidID)+"] >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> /FontDescriptor "+fmt.Sprintf("%d 0 R", descID)+" /DW 1000 >>",
		"<< /Type /FontDescriptor /FontName /STSong-Light /Flags 6 /FontBBox [-25 -254 1000 880] /ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 880 /StemV 80 >>",
	)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(objects)+1)
	for i, body := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return buf.Bytes()
}

func minIntSpike(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func evalJSON(ctx context.Context, page *mygo.Page, js string, out any) error {
	raw, err := page.EvalContext(ctx, js)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, out)
}

func verifyPDFPluginSpike(ctx context.Context, page *mygo.Page, st *desktop.ShellState) error {
	pdfVaultRoot := filepath.Join(os.TempDir(), fmt.Sprintf("guta-pdf-spike-%d", time.Now().UnixNano()))
	defer func() { _ = os.RemoveAll(pdfVaultRoot) }()
	if _, err := st.CreateVault(ctx, pdfVaultRoot); err != nil {
		return fmt.Errorf("pdf spike create vault: %w", err)
	}
	v := st.App().ActiveVault()
	if v == nil {
		return fmt.Errorf("pdf spike: active vault missing")
	}
	pdfBytes := minimalChinesePDF()
	rec, err := v.StoreBlobObject(ctx, "chinese-cmap.pdf", "application/pdf", pdfBytes)
	if err != nil {
		return fmt.Errorf("pdf spike store object: %w", err)
	}
	node, err := st.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Chinese CMap PDF",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: "chinese-cmap.pdf",
			MimeType: "application/pdf",
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		return fmt.Errorf("pdf spike create node: %w", err)
	}
	if _, err := st.OpenTab(ctx, node.ID); err != nil {
		return fmt.Errorf("pdf spike open tab: %w", err)
	}

	// 1. Wait for the PDF Document Plugin and <pdf-viewer> to finish loading.
	type readyProbe struct {
		Ok          bool   `json:"ok"`
		Phase       string `json:"phase"`
		Status      string `json:"status"`
		Error       string `json:"error"`
		PageCount   int    `json:"pageCount"`
		CanvasCount int    `json:"canvasCount"`
		CanvasWidth int    `json:"canvasWidth"`
		Plugin      string `json:"plugin"`
	}
	readyDeadline := time.Now().Add(20 * time.Second)
	var last readyProbe
	for {
		if err := evalJSON(ctx, page, `
const plugin = document.querySelector("[data-plugin-id='pdf']");
if (!plugin) return { ok: false, phase: "plugin-missing" };
const viewer = plugin.querySelector("pdf-viewer");
if (!viewer) return { ok: false, phase: "viewer-missing" };
const state = viewer.getState ? viewer.getState() : null;
if (!state || state.status !== "ready") {
  return { ok: false, phase: "state", status: state && state.status, error: state && state.error };
}
const canvases = Array.from(viewer.shadowRoot ? viewer.shadowRoot.querySelectorAll("canvas") : []);
const first = canvases.find((c) => c.width > 0 && c.height > 0);
const pluginEl = document.querySelector("[data-plugin-id='pdf']");
const rootPlug = pluginEl && pluginEl.querySelector(".guta-pdf-plugin");
return {
  ok: Boolean(rootPlug),
  phase: "ready",
  status: state.status,
  pageCount: state.pageCount,
  canvasCount: canvases.length,
  canvasWidth: first ? first.width : 0,
  plugin: rootPlug ? rootPlug.getAttribute("data-plugin-id") : "",
};
`, &last); err == nil && last.Ok {
			break
		}
		if time.Now().After(readyDeadline) {
			return fmt.Errorf("pdf spike timed out waiting for plugin readiness: last=%+v err=%v", last, err)
		}
		time.Sleep(75 * time.Millisecond)
	}
	if last.PageCount != 1 || last.CanvasCount == 0 || last.CanvasWidth <= 0 {
		return fmt.Errorf("pdf spike readiness incomplete: %+v", last)
	}

	// 2. Verify offline mygo://localhost/pdfjs resource URLs and no pdf_tools wasm URL.
	var resources struct {
		WorkerSrc           string `json:"workerSrc"`
		CMapURL             string `json:"cMapUrl"`
		StandardFontDataURL string `json:"standardFontDataUrl"`
		HasPDFToolsWasmURL  bool   `json:"hasPdfToolsWasmUrl"`
		ViewerTheme         string `json:"viewerTheme"`
		ViewerLocale        string `json:"viewerLocale"`
		PluginTitle         string `json:"pluginTitle"`
		ExportButtonPresent bool   `json:"exportButtonPresent"`
	}
	if err := evalJSON(ctx, page, `
const res = window.__PDF_VIEWER_PDFJS_RESOURCES__ || {};
const plugin = document.querySelector("[data-plugin-id='pdf']");
const viewer = plugin && plugin.querySelector("pdf-viewer");
return {
  workerSrc: res.workerSrc || "",
  cMapUrl: res.cMapUrl || "",
  standardFontDataUrl: res.standardFontDataUrl || "",
  hasPdfToolsWasmUrl: JSON.stringify(res).includes("pdf_tools_bg.wasm"),
  viewerTheme: viewer ? (viewer.getAttribute("theme") || "") : "",
  viewerLocale: viewer ? (viewer.getAttribute("locale") || "") : "",
  pluginTitle: plugin && plugin.querySelector(".guta-pdf-title") ? plugin.querySelector(".guta-pdf-title").textContent : "",
  exportButtonPresent: Boolean(plugin && plugin.querySelector("[data-testid='pdf-export-annotated']")),
};
`, &resources); err != nil {
		return fmt.Errorf("pdf spike resource eval: %w", err)
	}
	if resources.WorkerSrc != "mygo://localhost/pdfjs/pdf.worker.min.mjs" ||
		resources.CMapURL != "mygo://localhost/pdfjs/cmaps/" ||
		resources.StandardFontDataURL != "mygo://localhost/pdfjs/standard_fonts/" ||
		resources.HasPDFToolsWasmURL {
		return fmt.Errorf("pdf spike resources mismatch: %+v", resources)
	}
	if resources.ViewerLocale != "zh-CN" || !resources.ExportButtonPresent {
		return fmt.Errorf("pdf spike locale/export action missing: %+v", resources)
	}

	// 3. Verify offline Chinese CMap text model extraction ("中文测试").
	var textModel struct {
		Text       string `json:"text"`
		PageCount  int    `json:"pageCount"`
		DecodeFail bool   `json:"decodeFail"`
	}
	if err := evalJSON(ctx, page, `
const viewer = document.querySelector("[data-plugin-id='pdf'] pdf-viewer");
try {
  const model = await viewer.getDocumentModel();
  return {
    text: model ? model.text : "",
    pageCount: model ? model.pages.length : 0,
    decodeFail: false,
  };
} catch (err) {
  return { text: "", pageCount: 0, decodeFail: true, error: String(err) };
}
`, &textModel); err != nil {
		return fmt.Errorf("pdf spike text model eval: %w", err)
	}
	if textModel.DecodeFail || !strings.Contains(textModel.Text, "中文测试") || textModel.PageCount != 1 {
		return fmt.Errorf("pdf offline Chinese CMap decode failed: %+v", textModel)
	}

	// 4. Verify Range streaming through mygo://asset/<sha256> inside WKWebView.
	var rangeProbe struct {
		Status       int    `json:"status"`
		ContentRange string `json:"contentRange"`
		Text         string `json:"text"`
		OK           bool   `json:"ok"`
		Error        string `json:"error"`
	}
	if err := evalJSON(ctx, page, fmt.Sprintf(`
try {
  const res = await fetch("mygo://asset/%s", { headers: { Range: "bytes=0-7" } });
  const buf = new Uint8Array(await res.arrayBuffer());
  return {
    ok: res.status === 206,
    status: res.status,
    contentRange: res.headers.get("content-range") || "",
    text: String.fromCharCode(...buf),
  };
} catch (err) {
  return { ok: false, error: String(err) };
}
`, rec.SHA256), &rangeProbe); err != nil {
		return fmt.Errorf("pdf spike range eval: %w", err)
	}
	if !rangeProbe.OK || rangeProbe.Status != 206 || !strings.HasPrefix(rangeProbe.Text, "%PDF-1.4") {
		return fmt.Errorf("pdf spike Range asset load failed: %+v", rangeProbe)
	}

	// 5. Add an annotation through the real <pdf-viewer>; verify debounced
	// exportData + Go Sidecar save without mutating the original PDF blob.
	var addResult struct {
		OK    bool   `json:"ok"`
		Count int    `json:"count"`
		Error string `json:"error"`
	}
	if err := evalJSON(ctx, page, `
try {
  const viewer = document.querySelector("[data-plugin-id='pdf'] pdf-viewer");
  viewer.addAnnotation({
    id: "spike-ann-1",
    pageIndex: 0,
    type: "highlight",
    geometry: { kind: "rect", rect: { x: 0.1, y: 0.1, width: 0.35, height: 0.1 } },
    style: { strokeColor: "#fb4236", strokeWidth: 2, fillColor: "#facc15", fillOpacity: 0.35 },
    metadata: { authorId: "local", authorName: "Guta Spike", createdAt: Date.now(), updatedAt: Date.now(), content: "spike note 中文批注" },
  });
  return { ok: true, count: viewer.getAnnotations().length };
} catch (err) {
  return { ok: false, error: String(err) };
}
`, &addResult); err != nil {
		return fmt.Errorf("pdf spike add annotation eval: %w", err)
	}
	if !addResult.OK || addResult.Count < 1 {
		return fmt.Errorf("pdf spike add annotation failed: %+v", addResult)
	}

	var savedNode *vault.Node
	saveDeadline := time.Now().Add(8 * time.Second)
	for {
		n, nerr := v.GetNode(ctx, node.ID)
		if nerr == nil && n.SidecarObjectID(vault.SidecarAnnotations) != "" {
			savedNode = n
			break
		}
		if time.Now().After(saveDeadline) {
			return fmt.Errorf("pdf spike timed out waiting for sidecar save (last node=%+v err=%v)", n, nerr)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if savedNode.Payload == nil || savedNode.Payload.ObjectID != rec.SHA256 || savedNode.Rev <= node.Rev {
		return fmt.Errorf("pdf spike sidecar save mutated payload/rev: before=%+v after=%+v", node, savedNode)
	}
	_, pdfAfter, err := v.ReadObjectBytes(ctx, rec.SHA256)
	if err != nil || !bytes.Equal(pdfAfter, pdfBytes) {
		return fmt.Errorf("pdf spike original PDF binary changed: err=%v len=%d", err, len(pdfAfter))
	}
	_, annRaw, err := v.ReadObjectBytes(ctx, savedNode.SidecarObjectID(vault.SidecarAnnotations))
	if err != nil || !strings.Contains(string(annRaw), "spike-ann-1") || !strings.Contains(string(annRaw), "中文批注") {
		return fmt.Errorf("pdf spike annotations sidecar invalid: %s err=%v", annRaw, err)
	}

	// 6. Close and reopen the tab; plugin must restore annotations via importData.
	if _, err := st.CloseActiveTab(ctx); err != nil {
		return fmt.Errorf("pdf spike close active tab: %w", err)
	}
	if _, err := st.OpenTab(ctx, node.ID); err != nil {
		return fmt.Errorf("pdf spike reopen tab: %w", err)
	}
	var reloadProbe struct {
		Ok          bool   `json:"ok"`
		Phase       string `json:"phase"`
		Status      string `json:"status"`
		Count       int    `json:"count"`
		HasSpikeAnn bool   `json:"hasSpikeAnn"`
		Error       string `json:"error"`
	}
	reloadDeadline := time.Now().Add(15 * time.Second)
	for {
		if err := evalJSON(ctx, page, `
const plugin = document.querySelector("[data-plugin-id='pdf']");
const viewer = plugin && plugin.querySelector("pdf-viewer");
if (!viewer) return { ok: false, phase: "viewer-missing" };
const state = viewer.getState ? viewer.getState() : null;
if (!state || state.status !== "ready") return { ok: false, phase: "state", status: state && state.status, error: state && state.error };
const anns = viewer.getAnnotations ? viewer.getAnnotations() : [];
return {
  ok: true,
  phase: "ready",
  status: state.status,
  count: anns.length,
  hasSpikeAnn: anns.some((a) => String(a.id) === "spike-ann-1"),
};
`, &reloadProbe); err == nil && reloadProbe.Ok && reloadProbe.HasSpikeAnn {
			break
		}
		if time.Now().After(reloadDeadline) {
			return fmt.Errorf("pdf spike annotation reload failed: last=%+v err=%v", reloadProbe, err)
		}
		time.Sleep(75 * time.Millisecond)
	}

	// 7. Explicit "export annotated PDF" action on demand (lazy loads PDF tools
	// worker/WASM) writes a copy through HostBridge without touching the vault.
	exportPath := filepath.Join(pdfVaultRoot, "exported-annotated.pdf")
	prevSavePicker := st.SavePicker
	st.SavePicker = func(title, defaultPath string) (string, error) {
		return exportPath, nil
	}
	var clickExport struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := evalJSON(ctx, page, `
try {
  const plugin = document.querySelector("[data-plugin-id='pdf']");
  const btn = plugin && plugin.querySelector("[data-testid='pdf-export-annotated']");
  if (!btn) throw new Error("export button missing");
  btn.click();
  return { ok: true };
} catch (err) {
  return { ok: false, error: String(err) };
}
`, &clickExport); err != nil || !clickExport.OK {
		st.SavePicker = prevSavePicker
		return fmt.Errorf("pdf spike export click failed: %+v err=%v", clickExport, err)
	}
	exportDeadline := time.Now().Add(20 * time.Second)
	var exportedBytes []byte
	for {
		raw, rerr := os.ReadFile(exportPath)
		if rerr == nil && len(raw) > 0 {
			exportedBytes = raw
			break
		}
		if time.Now().After(exportDeadline) {
			st.SavePicker = prevSavePicker
			var exportStatus struct {
				Status string `json:"status"`
			}
			_ = evalJSON(ctx, page, `
const el = document.querySelector("[data-testid='pdf-status']");
return { status: el ? el.textContent : "" };
`, &exportStatus)
			return fmt.Errorf("pdf spike annotated PDF export timed out (file err=%v status=%q)", rerr, exportStatus.Status)
		}
		time.Sleep(100 * time.Millisecond)
	}
	st.SavePicker = prevSavePicker
	if !bytes.HasPrefix(exportedBytes, []byte("%PDF-")) || len(exportedBytes) <= len(pdfBytes) {
		return fmt.Errorf("pdf spike exported PDF invalid: size=%d prefix=%q", len(exportedBytes), exportedBytes[:minIntSpike(8, len(exportedBytes))])
	}
	if !bytes.Contains(exportedBytes, []byte("PdfViewerData")) {
		return fmt.Errorf("pdf spike exported PDF does not embed PdfData marker")
	}
	_, pdfAfterExport, err := v.ReadObjectBytes(ctx, rec.SHA256)
	if err != nil || !bytes.Equal(pdfAfterExport, pdfBytes) {
		return fmt.Errorf("pdf spike export mutated original PDF blob: err=%v", err)
	}

	// 8. Host shortcut routing from Shadow DOM through pdf-viewer onHostShortcut.
	beforeShortcuts := st.HistorySnapshot()
	var shortcutProbe struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := evalJSON(ctx, page, `
try {
  const viewer = document.querySelector("[data-plugin-id='pdf'] pdf-viewer");
  const shadow = viewer && viewer.shadowRoot;
  const target = (shadow && (shadow.querySelector("button") || shadow.querySelector(".app-header"))) || viewer;
  if (!target) throw new Error("no target in pdf-viewer shadow root");
  const fire = (key, shift = false) => {
    target.dispatchEvent(new KeyboardEvent("keydown", {
      key,
      metaKey: true,
      shiftKey: shift,
      bubbles: true,
      cancelable: true,
      composed: true,
    }));
  };
  fire("p");
  fire("s");
  fire("f", true);
  fire("w");
  return { ok: true };
} catch (err) {
  return { ok: false, error: String(err) };
}
`, &shortcutProbe); err != nil || !shortcutProbe.OK {
		return fmt.Errorf("pdf spike shortcut dispatch failed: %+v err=%v", shortcutProbe, err)
	}
	shortcutDeadline := time.Now().Add(3 * time.Second)
	wantNew := []string{"Mod-p", "Mod-s", "Mod-Shift-f", "Mod-w"}
	for {
		history := st.HistorySnapshot()
		seen := map[string]bool{}
		for _, s := range history {
			seen[s] = true
		}
		// Ensure the shortcut history grew beyond the pre-PDF baseline and all
		// PDF-dispatched shortcuts are present.
		if len(history) > len(beforeShortcuts) && allShortcutsPresent(history, wantNew) {
			break
		}
		if time.Now().After(shortcutDeadline) {
			return fmt.Errorf("pdf spike shortcuts not routed: before=%v after=%v want=%v", beforeShortcuts, history, wantNew)
		}
		time.Sleep(25 * time.Millisecond)
	}

	fmt.Printf("[PASS] Spike 5: PDF plugin rendered offline Chinese CMap (%q), Range/206 load, sidecar save/reload, annotated PDF export, shortcuts routed from Shadow DOM\n", strings.TrimSpace(textModel.Text))
	return nil
}

func verifyPDFExtractionSpike(ctx context.Context, st *desktop.ShellState) error {
	root := filepath.Join(os.TempDir(), fmt.Sprintf("guta-pdf-extract-spike-%d", time.Now().UnixNano()))
	defer func() { _ = os.RemoveAll(root) }()
	if _, err := st.CreateVault(ctx, root); err != nil {
		return fmt.Errorf("pdf extraction spike create vault: %w", err)
	}
	v := st.App().ActiveVault()
	if v == nil {
		return fmt.Errorf("pdf extraction spike: active vault missing")
	}
	if v.PDFPageExtractor() == nil {
		return fmt.Errorf("pdf extraction spike: app did not wire offscreen PDF extractor")
	}

	// 1. Multi-page Chinese sample + annotation/comment sidecar.
	annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{
  "version": "1.0",
  "annotations": [
    {
      "id": "spike-ann-1", "pageIndex": 1, "type": "highlight",
      "metadata": { "createdAt": 1, "content": "第二页批注 中文批注唯一" },
      "commentThread": { "id": "spike-thread-1", "targetAnnotationId": "spike-ann-1", "comments": [
        { "id": "spike-comment-1", "authorId": "u1", "content": { "text": "评论线程 中文评论唯一" }, "createdAt": 2 }
      ] }
    }
  ]
}`))
	if err != nil {
		return fmt.Errorf("pdf extraction spike store annotations: %w", err)
	}
	pdfBytes := buildChinesePagesPDF([]string{"中文第一页 cjkpage1", "中文第二页 cjkpage2"})
	pdfRec, err := v.StoreBlobObject(ctx, "chinese-multipage.pdf", "application/pdf", pdfBytes)
	if err != nil {
		return fmt.Errorf("pdf extraction spike store pdf: %w", err)
	}
	cjkNode, err := st.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Multi Page Chinese PDF",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "chinese-multipage.pdf",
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
		return fmt.Errorf("pdf extraction spike create node: %w", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	err = st.App().WaitIndexing(waitCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("pdf extraction spike WaitIndexing: %w", err)
	}
	if warning := v.IndexWarning(cjkNode.ID); warning != nil {
		return fmt.Errorf("pdf extraction spike unexpected warning: %w", warning)
	}
	blocks, err := v.DocumentBlocks(ctx, cjkNode.ID)
	if err != nil {
		return fmt.Errorf("pdf extraction spike DocumentBlocks: %w", err)
	}
	byID := map[string]vault.DocumentBlock{}
	for _, b := range blocks {
		byID[b.BlockID] = b
	}
	if p1, ok := byID["page_1"]; !ok || !strings.Contains(p1.Text, "中文第一页") || !strings.Contains(p1.Text, "cjkpage1") {
		return fmt.Errorf("pdf extraction spike page_1 = %+v (all=%+v)", p1, blocks)
	}
	if p2, ok := byID["page_2"]; !ok || !strings.Contains(p2.Text, "中文第二页") || !strings.Contains(p2.Text, "cjkpage2") {
		return fmt.Errorf("pdf extraction spike page_2 = %+v (all=%+v)", p2, blocks)
	}
	if cmt, ok := byID["pdf_comment_spike-ann-1"]; !ok || cmt.Page != 2 ||
		!strings.Contains(cmt.Text, "中文批注唯一") || !strings.Contains(cmt.Text, "中文评论唯一") {
		return fmt.Errorf("pdf extraction spike comment block = %+v (all=%+v)", cmt, blocks)
	}
	meta, err := v.DocumentExtractionMeta(ctx, cjkNode.ID)
	if err != nil || meta.PageCount != 2 || meta.NoTextLayer {
		return fmt.Errorf("pdf extraction spike metadata = %+v err=%v", meta, err)
	}
	search, err := st.App().Search(ctx, vault.SearchRequest{Query: "cjkpage2"})
	if err != nil {
		return fmt.Errorf("pdf extraction spike search page2: %w", err)
	}
	foundPage2 := false
	for _, hit := range search.Results {
		if hit.DocID == cjkNode.ID && hit.BlockID == "page_2" && hit.Anchor == "page_2" && hit.Page == 2 {
			foundPage2 = true
		}
	}
	if !foundPage2 {
		return fmt.Errorf("pdf extraction spike page_2 search hit missing: %+v", search.Results)
	}
	commentSearch, err := st.App().Search(ctx, vault.SearchRequest{Query: "中文评论唯一"})
	if err != nil {
		return fmt.Errorf("pdf extraction spike search comment: %w", err)
	}
	foundComment := false
	for _, hit := range commentSearch.Results {
		if hit.DocID == cjkNode.ID && hit.BlockID == "pdf_comment_spike-ann-1" && hit.Anchor == "page_2" && hit.Page == 2 {
			foundComment = true
		}
	}
	if !foundComment {
		return fmt.Errorf("pdf extraction spike comment search hit missing: %+v", commentSearch.Results)
	}

	// 2. Scanned/image-only PDF: no text layer, no page blocks, clear metadata.
	scanBytes := buildChinesePagesPDF([]string{""})
	scanRec, err := v.StoreBlobObject(ctx, "scan.pdf", "application/pdf", scanBytes)
	if err != nil {
		return fmt.Errorf("pdf extraction spike store scan: %w", err)
	}
	scanNode, err := st.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Scanned PDF",
		Payload: &vault.ObjectRef{
			ObjectID: scanRec.SHA256,
			Filename: "scan.pdf",
			MimeType: "application/pdf",
			ByteSize: scanRec.ByteSize,
		},
	})
	if err != nil {
		return fmt.Errorf("pdf extraction spike create scan node: %w", err)
	}
	waitCtx, cancel = context.WithTimeout(ctx, 40*time.Second)
	err = st.App().WaitIndexing(waitCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("pdf extraction spike WaitIndexing(scan): %w", err)
	}
	if warning := v.IndexWarning(scanNode.ID); warning != nil {
		return fmt.Errorf("pdf extraction spike scan warning: %w", warning)
	}
	scanMeta, err := v.DocumentExtractionMeta(ctx, scanNode.ID)
	if err != nil || !scanMeta.NoTextLayer || scanMeta.PageCount != 1 {
		return fmt.Errorf("pdf extraction spike scanned metadata = %+v err=%v", scanMeta, err)
	}
	scanBlocks, err := v.DocumentBlocks(ctx, scanNode.ID)
	if err != nil || len(scanBlocks) != 0 {
		return fmt.Errorf("pdf extraction spike scanned blocks = %+v err=%v", scanBlocks, err)
	}
	scanSearch, err := st.App().Search(ctx, vault.SearchRequest{Query: "Scanned PDF"})
	if err != nil {
		return fmt.Errorf("pdf extraction spike search scanned title: %w", err)
	}
	foundScanTitle := false
	for _, hit := range scanSearch.Results {
		if hit.DocID == scanNode.ID && hit.MatchType == "title" {
			foundScanTitle = true
		}
	}
	if !foundScanTitle {
		return fmt.Errorf("pdf extraction spike scanned title hit missing: %+v", scanSearch.Results)
	}

	fmt.Printf("[PASS] Spike 6: Offscreen PDF extraction produced deterministic Chinese pages (%q / %q), indexed annotation comments, and degraded scanned PDF without text layer\n",
		strings.TrimSpace(byID["page_1"].Text), strings.TrimSpace(byID["page_2"].Text))
	return nil
}
