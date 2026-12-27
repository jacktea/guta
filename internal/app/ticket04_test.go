package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/DocFabric/pkg/transfer/docx"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

func boolPtrForImport(v bool) *bool { return &v }

func ticket04DOCX(t *testing.T) []byte {
	t.Helper()
	body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "heading", "id": "h1", "attrs": map[string]any{"level": float64(1)}, "content": []any{map[string]any{"type": "text", "text": "Report"}}},
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Ticket04 docx uniqueImportedDocx."}}},
		},
	}
	res, err := docx.ExportDocument(context.Background(), &transfer.DocumentContent{
		DocumentID: "t04_docx", Locale: "en", Title: "Report", Body: body,
	}, transfer.FuncResolver{}, docx.Options{})
	if err != nil {
		t.Fatalf("docx.ExportDocument: %v", err)
	}
	return res.Data
}

func ticket04PPTX(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	add("ppt/slides/slide1.xml", `<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Slide body uniqueImportedPptx</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`)
	add("ppt/notesSlides/notesSlide1.xml", `<?xml version="1.0"?><p:notes xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Notes uniqueImportedNotes</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTicket04PreserveFormatIntakeAndLegacyConversion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, v, _ := newTestApp(t)
	tmp := t.TempDir()

	// .md default -> markdown node preserving raw bytes.
	mdPath := filepath.Join(tmp, "notes.md")
	mdRaw := []byte("# Native Title\n\nkeep   spacing\n")
	if err := os.WriteFile(mdPath, mdRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	mdRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: mdPath})
	if err != nil {
		t.Fatalf("ImportFile(md preserve): %v", err)
	}
	mdNode, err := a.GetNode(ctx, mdRes.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if mdNode.DocType != vault.DocTypeMarkdown || mdNode.Payload == nil {
		t.Fatalf("markdown node = %+v", mdNode)
	}
	if mdNode.Title != "Native Title" || mdNode.Payload.Filename != "notes.md" || mdNode.Payload.MimeType != "text/markdown" {
		t.Fatalf("markdown node metadata = %+v payload=%+v", mdNode, mdNode.Payload)
	}
	if _, raw, _, err := v.ReadMarkdownDocument(ctx, mdNode.ID); err != nil || string(raw) != string(mdRaw) {
		t.Fatalf("markdown raw = %q err=%v", raw, err)
	}

	// .md preserve_format=false -> legacy KDoc conversion.
	legacyRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: mdPath, PreserveFormat: boolPtrForImport(false)})
	if err != nil {
		t.Fatalf("ImportFile(md legacy): %v", err)
	}
	legacyNode, err := a.GetNode(ctx, legacyRes.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if legacyNode.EffectiveDocType() != vault.DocTypeKDoc || legacyNode.Payload == nil {
		t.Fatalf("legacy markdown node = %+v", legacyNode)
	}

	// Valid .drawing.json -> drawing node.
	drawingRaw := []byte(`{"schemaVersion":1,"elements":[{"id":"e1","text":"Drawing label uniqueDrawingImport"}],"edges":[]}`)
	drawingPath := filepath.Join(tmp, "architecture.drawing.json")
	if err := os.WriteFile(drawingPath, drawingRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	drawRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: drawingPath})
	if err != nil {
		t.Fatalf("ImportFile(drawing): %v", err)
	}
	drawNode, err := a.GetNode(ctx, drawRes.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if drawNode.DocType != vault.DocTypeDrawing || drawNode.Payload == nil || drawNode.Payload.MimeType != "application/vnd.drawing-board.view+json" {
		t.Fatalf("drawing node = %+v", drawNode)
	}
	if drawNode.Title != "architecture" || drawNode.Payload.Filename != "architecture.drawing.json" {
		t.Fatalf("drawing title/filename = %q / %q", drawNode.Title, drawNode.Payload.Filename)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	searchDraw, err := a.Search(ctx, vault.SearchRequest{Query: "uniqueDrawingImport"})
	if err != nil || len(searchDraw.Results) == 0 {
		t.Fatalf("drawing search = %+v err=%v", searchDraw, err)
	}

	// Invalid .drawing.json is rejected without creating a node.
	badDrawing := filepath.Join(tmp, "bad.drawing.json")
	if err := os.WriteFile(badDrawing, []byte(`{"schemaVersion":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := a.ListNodes(ctx, vault.ListFilter{})
	if _, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: badDrawing}); !errors.Is(err, app.ErrInvalidDrawingFile) {
		t.Fatalf("ImportFile(bad drawing) err = %v, want ErrInvalidDrawingFile", err)
	}
	after, _ := a.ListNodes(ctx, vault.ListFilter{})
	if len(after) != len(before) {
		t.Fatalf("invalid drawing created nodes: before=%d after=%d", len(before), len(after))
	}

	// .pdf / .docx / .pptx / other safe files -> file nodes streamed to objects/.
	pdfPath := filepath.Join(tmp, "paper.pdf")
	pdfRaw := []byte("%PDF-1.4\nuniquePdfTitle\n")
	if err := os.WriteFile(pdfPath, pdfRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	pdfRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: pdfPath})
	if err != nil {
		t.Fatalf("ImportFile(pdf): %v", err)
	}
	pdfNode, err := a.GetNode(ctx, pdfRes.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if pdfNode.DocType != vault.DocTypeFile || pdfNode.Payload == nil || pdfNode.Payload.MimeType != "application/pdf" || pdfNode.Payload.ByteSize != int64(len(pdfRaw)) {
		t.Fatalf("pdf node = %+v", pdfNode)
	}
	if _, err := os.Stat(filepath.Join(v.Root(), "objects", pdfNode.Payload.ObjectID[:2], pdfNode.Payload.ObjectID+".pdf")); err != nil {
		t.Fatalf("pdf object file missing: %v", err)
	}

	docxPath := filepath.Join(tmp, "report.docx")
	docxRaw := ticket04DOCX(t)
	if err := os.WriteFile(docxPath, docxRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	docxRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: docxPath})
	if err != nil {
		t.Fatalf("ImportFile(docx preserve): %v", err)
	}
	docxNode, err := a.GetNode(ctx, docxRes.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if docxNode.DocType != vault.DocTypeFile || docxNode.Payload == nil {
		t.Fatalf("docx file node = %+v", docxNode)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	docxHits, err := a.Search(ctx, vault.SearchRequest{Query: "uniqueImportedDocx"})
	if err != nil {
		t.Fatal(err)
	}
	foundDocx := false
	for _, hit := range docxHits.Results {
		if hit.DocID == docxNode.ID && strings.HasPrefix(hit.BlockID, "sec_") {
			foundDocx = true
		}
	}
	if !foundDocx {
		t.Fatalf("preserved docx not searchable: %+v", docxHits.Results)
	}

	pptxPath := filepath.Join(tmp, "deck.pptx")
	if err := os.WriteFile(pptxPath, ticket04PPTX(t), 0o644); err != nil {
		t.Fatal(err)
	}
	pptxRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: pptxPath})
	if err != nil {
		t.Fatalf("ImportFile(pptx): %v", err)
	}
	pptxNode, err := a.GetNode(ctx, pptxRes.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if pptxNode.DocType != vault.DocTypeFile || pptxNode.Payload == nil {
		t.Fatalf("pptx node = %+v", pptxNode)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	pptxHits, err := a.Search(ctx, vault.SearchRequest{Query: "uniqueImportedNotes"})
	if err != nil {
		t.Fatal(err)
	}
	foundNotes := false
	for _, hit := range pptxHits.Results {
		if hit.DocID == pptxNode.ID && hit.BlockID == "slide_1" {
			foundNotes = true
		}
	}
	if !foundNotes {
		t.Fatalf("pptx notes not searchable at slide_1: %+v", pptxHits.Results)
	}

	// Other safe file extension -> file node.
	txtPath := filepath.Join(tmp, "readme.txt")
	if err := os.WriteFile(txtPath, []byte("plain text uniqueTxtFile"), 0o644); err != nil {
		t.Fatal(err)
	}
	txtRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: txtPath})
	if err != nil {
		t.Fatalf("ImportFile(txt): %v", err)
	}
	txtNode, err := a.GetNode(ctx, txtRes.RootNodeID)
	if err != nil || txtNode.DocType != vault.DocTypeFile || txtNode.Payload == nil || txtNode.Payload.Filename != "readme.txt" {
		t.Fatalf("txt file node = %+v err=%v", txtNode, err)
	}

	// Legacy docx -> KDoc conversion.
	docxLegacy, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: docxPath, PreserveFormat: boolPtrForImport(false)})
	if err != nil {
		t.Fatalf("ImportFile(docx legacy): %v", err)
	}
	docxLegacyNode, err := a.GetNode(ctx, docxLegacy.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if docxLegacyNode.EffectiveDocType() != vault.DocTypeKDoc || docxLegacyNode.Payload == nil {
		t.Fatalf("legacy docx node = %+v", docxLegacyNode)
	}

	// preserve_format=false rejects formats only supported as native files.
	if _, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: pdfPath, PreserveFormat: boolPtrForImport(false)}); !errors.Is(err, app.ErrUnsupportedImportFormat) {
		t.Fatalf("ImportFile(pdf legacy) err = %v, want ErrUnsupportedImportFormat", err)
	}
}

func waitTicket04(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTicket04ExternalEditCopyWatcherWritebackReplaceExportConvert(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, v, _ := newTestApp(t)
	tmp := t.TempDir()

	// Seed a generic file node through preserve-format import.
	srcPath := filepath.Join(tmp, "draft.txt")
	if err := os.WriteFile(srcPath, []byte("original external uniqueOldExt"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: srcPath})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	nodeID := res.RootNodeID
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}

	var opened []string
	a.SetFileOpener(func(path string) error {
		opened = append(opened, path)
		return nil
	})
	sess, err := a.OpenExternalEditCopy(ctx, nodeID)
	if err != nil {
		t.Fatalf("OpenExternalEditCopy: %v", err)
	}
	if len(opened) != 1 || opened[0] != sess.CopyPath {
		t.Fatalf("opener calls = %v, want %s", opened, sess.CopyPath)
	}
	wantCopy := filepath.Join(v.Root(), ".vault", "cache", "ext-edit", nodeID, "draft.txt")
	if sess.CopyPath != wantCopy {
		t.Fatalf("copy path = %q, want %q", sess.CopyPath, wantCopy)
	}
	copyData, err := os.ReadFile(sess.CopyPath)
	if err != nil || string(copyData) != "original external uniqueOldExt" {
		t.Fatalf("copy data = %q err=%v", copyData, err)
	}
	if sess.Changed || sess.Filename != "draft.txt" || sess.MimeType != "text/plain" {
		t.Fatalf("initial session = %+v", sess)
	}

	// External edit updates the copy; fsnotify watcher detects SHA-256 change.
	changedCh := make(chan app.ExternalEditSession, 4)
	unsub := a.SubscribeExternalEditChanges(func(s app.ExternalEditSession) { changedCh <- s })
	defer unsub()
	newData := []byte("edited external uniqueNewExt")
	if err := os.WriteFile(sess.CopyPath, newData, 0o644); err != nil {
		t.Fatal(err)
	}
	var detected app.ExternalEditSession
	deadline := time.After(3 * time.Second)
	for !detected.Changed {
		select {
		case detected = <-changedCh:
		case <-deadline:
			t.Fatalf("timed out waiting for fsnotify external edit detection; session=%+v", mustSession(a, nodeID))
		}
	}
	if detected.CopySHA256 != vault.SumSHA256Hex(newData) {
		t.Fatalf("detected copy sha = %s, want %s", detected.CopySHA256, vault.SumSHA256Hex(newData))
	}

	// One-click writeback creates a new Asset, increments Rev, reindexes and syncs.
	beforeNode, err := a.GetNode(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := a.WritebackExternalEdit(ctx, nodeID)
	if err != nil {
		t.Fatalf("WritebackExternalEdit: %v", err)
	}
	if updated.Rev != beforeNode.Rev+1 {
		t.Fatalf("writeback rev = %d, want %d", updated.Rev, beforeNode.Rev+1)
	}
	newSHA := vault.SumSHA256Hex(newData)
	if updated.Payload == nil || updated.Payload.ObjectID != newSHA || updated.ContentHash != vault.ObjectContentHash(newSHA) {
		t.Fatalf("writeback payload = %+v content_hash=%s", updated.Payload, updated.ContentHash)
	}
	if updated.Payload.ObjectID == beforeNode.Payload.ObjectID {
		t.Fatalf("writeback did not create a new object")
	}
	if _, err := v.GetObjectRecord(ctx, newSHA); err != nil {
		t.Fatalf("writeback object not recorded: %v", err)
	}
	if rec, found, err := v.SyncState().Get(ctx, nodeID); err != nil || !found || !rec.LocalDirty || rec.Rev != updated.Rev {
		t.Fatalf("writeback sync state = %+v found=%v err=%v", rec, found, err)
	}
	afterSess, ok := a.GetExternalEditSession(nodeID)
	if !ok || afterSess.Changed || afterSess.CopySHA256 != newSHA || afterSess.OriginalSHA256 != newSHA {
		t.Fatalf("session after writeback = %+v ok=%v", afterSess, ok)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	oldHits, _ := a.Search(ctx, vault.SearchRequest{Query: "uniqueOldExt"})
	for _, hit := range oldHits.Results {
		if hit.DocID == nodeID && hit.MatchType == "block" {
			t.Fatalf("old external content still indexed: %+v", hit)
		}
	}
	newHits, _ := a.Search(ctx, vault.SearchRequest{Query: "uniqueNewExt"})
	foundNew := false
	for _, hit := range newHits.Results {
		if hit.DocID == nodeID && hit.MatchType == "block" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("writeback content not reindexed: %+v", newHits.Results)
	}

	// Writing the original content back into the copy no longer reports changed
	// and writeback is a no-op.
	if err := os.WriteFile(afterSess.CopyPath, newData, 0o644); err != nil {
		t.Fatal(err)
	}
	noopNode, err := a.WritebackExternalEdit(ctx, nodeID)
	if err != nil || noopNode.Rev != updated.Rev {
		t.Fatalf("unchanged writeback = %+v err=%v, want no-op rev %d", noopNode, err, updated.Rev)
	}

	// Manual replace original file streams a new asset and invalidates session.
	replacementPath := filepath.Join(tmp, "replacement.txt")
	replacementData := []byte("replacement uniqueReplacedExt")
	if err := os.WriteFile(replacementPath, replacementData, 0o644); err != nil {
		t.Fatal(err)
	}
	replaced, err := a.ReplaceNodeOriginalFile(ctx, nodeID, replacementPath)
	if err != nil {
		t.Fatalf("ReplaceNodeOriginalFile: %v", err)
	}
	if replaced.Rev != updated.Rev+1 || replaced.Payload.ObjectID != vault.SumSHA256Hex(replacementData) {
		t.Fatalf("replace result = %+v", replaced)
	}
	if _, ok := a.GetExternalEditSession(nodeID); ok {
		t.Fatalf("external edit session survived manual replace")
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	replacedHits, _ := a.Search(ctx, vault.SearchRequest{Query: "uniqueReplacedExt"})
	foundReplaced := false
	for _, hit := range replacedHits.Results {
		if hit.DocID == nodeID && hit.MatchType == "block" {
			foundReplaced = true
		}
	}
	if !foundReplaced {
		t.Fatalf("replaced content not indexed: %+v", replacedHits.Results)
	}

	// Export original file to an explicit path and to a directory.
	exportOut := filepath.Join(tmp, "exported-original.txt")
	expRes, err := a.ExportNodeOriginalFile(ctx, nodeID, exportOut)
	if err != nil {
		t.Fatalf("ExportNodeOriginalFile: %v", err)
	}
	exported, err := os.ReadFile(exportOut)
	if err != nil || !bytes.Equal(exported, replacementData) {
		t.Fatalf("exported original = %q err=%v", exported, err)
	}
	if expRes.SHA256 != vault.SumSHA256Hex(replacementData) || expRes.ByteSize != int64(len(replacementData)) {
		t.Fatalf("export result = %+v", expRes)
	}
	exportDir := filepath.Join(tmp, "export-dir")
	if err := os.MkdirAll(exportDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirRes, err := a.ExportNodeOriginalFile(ctx, nodeID, exportDir)
	if err != nil {
		t.Fatalf("ExportNodeOriginalFile(dir): %v", err)
	}
	if dirRes.OutPath != filepath.Join(exportDir, replaced.Payload.Filename) {
		t.Fatalf("dir export out = %q, want filename %q", dirRes.OutPath, replaced.Payload.Filename)
	}

	// Convert markdown node -> KDoc in place.
	mdPath := filepath.Join(tmp, "convert.md")
	if err := os.WriteFile(mdPath, []byte("# Convert Me\n\nBody uniqueConvertMd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mdRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: mdPath})
	if err != nil {
		t.Fatalf("ImportFile(md convert): %v", err)
	}
	converted, err := a.ConvertNodeToKDoc(ctx, mdRes.RootNodeID)
	if err != nil {
		t.Fatalf("ConvertNodeToKDoc(md): %v", err)
	}
	if converted.DocType != vault.DocTypeKDoc || converted.Payload == nil || converted.Payload.MimeType != vault.KDocMimeType {
		t.Fatalf("converted md node = %+v", converted)
	}

	// Convert DOCX file node -> KDoc in place.
	docxPath := filepath.Join(tmp, "convert.docx")
	if err := os.WriteFile(docxPath, ticket04DOCX(t), 0o644); err != nil {
		t.Fatal(err)
	}
	docxRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: docxPath})
	if err != nil {
		t.Fatal(err)
	}
	convertedDocx, err := a.ConvertNodeToKDoc(ctx, docxRes.RootNodeID)
	if err != nil {
		t.Fatalf("ConvertNodeToKDoc(docx): %v", err)
	}
	if convertedDocx.DocType != vault.DocTypeKDoc || convertedDocx.Payload == nil || convertedDocx.Payload.MimeType != vault.KDocMimeType {
		t.Fatalf("converted docx node = %+v", convertedDocx)
	}
	// Unsupported conversion rejected with capability error.
	if _, err := a.ConvertNodeToKDoc(ctx, nodeID); !errors.Is(err, app.ErrUnsupportedConversion) {
		t.Fatalf("ConvertNodeToKDoc(txt) err = %v, want ErrUnsupportedConversion", err)
	}
}

func mustSession(a *app.App, nodeID string) app.ExternalEditSession {
	s, _ := a.GetExternalEditSession(nodeID)
	return s
}
