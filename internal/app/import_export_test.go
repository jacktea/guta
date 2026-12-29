package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/kdoc/kdoc"
	"github.com/jacktea/kdoc/transfer"
	"github.com/jacktea/kdoc/transfer/docx"
	"github.com/jacktea/kdoc/transfer/nativepkg"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/export"
	"github.com/jacktea/guta/internal/vault"
)

func testPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 12; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func testStrPtr(s string) *string { return &s }
func testInt64Ptr(i int64) *int64 { return &i }

func newTestApp(t *testing.T) (*app.App, *vault.Vault, string) {
	t.Helper()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	a := app.New()
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a, v, root
}

func mustJSONEqual(t *testing.T, label string, got, want any) {
	t.Helper()
	gotRaw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal %s got: %v", label, err)
	}
	wantRaw, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal %s want: %v", label, err)
	}
	var g, w any
	_ = json.Unmarshal(gotRaw, &g)
	_ = json.Unmarshal(wantRaw, &w)
	gCanon, _ := json.Marshal(g)
	wCanon, _ := json.Marshal(w)
	if !bytes.Equal(gCanon, wCanon) {
		t.Fatalf("%s mismatch:\n got: %s\nwant: %s", label, gCanon, wCanon)
	}
}

func findBlockByType(body map[string]any, typ string) map[string]any {
	content, _ := body["content"].([]any)
	for _, raw := range content {
		blk, _ := raw.(map[string]any)
		if blk == nil {
			continue
		}
		if blk["type"] == typ {
			return blk
		}
		if found := findBlockByTypeInContent(blk, typ); found != nil {
			return found
		}
	}
	return nil
}

func findBlockByTypeInContent(blk map[string]any, typ string) map[string]any {
	content, _ := blk["content"].([]any)
	for _, raw := range content {
		child, _ := raw.(map[string]any)
		if child == nil {
			continue
		}
		if child["type"] == typ {
			return child
		}
		if found := findBlockByTypeInContent(child, typ); found != nil {
			return found
		}
	}
	return nil
}

func TestImportMarkdownDocxAndDFPKGOffline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, v, root := newTestApp(t)
	tmp := t.TempDir()

	// --- 1. Markdown with relative local image + kdoc://doc link ---
	pngBytes := testPNG(t, color.RGBA{R: 10, G: 120, B: 220, A: 255})
	pngSHA := transfer.SHA256Hex(pngBytes)
	mdDir := filepath.Join(tmp, "md")
	if err := os.MkdirAll(filepath.Join(mdDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mdDir, "assets", "pixel.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(mdDir, "guide.md")
	mdSrc := "# Imported Guide\n\nSee [Target](kdoc://doc/doc_other#blk_x) and ![Logo](assets/pixel.png).\n\n$$\nE = mc^2\n$$\n"
	if err := os.WriteFile(mdPath, []byte(mdSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	mdRes, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: mdPath, PreserveFormat: boolPtrForImport(false)})
	if err != nil {
		t.Fatalf("ImportFile(md): %v", err)
	}
	if mdRes.Format != "md" || len(mdRes.NodeIDs) != 1 {
		t.Fatalf("md import result = %+v", mdRes)
	}
	mdNode, err := a.GetNode(ctx, mdRes.NodeIDs[0])
	if err != nil {
		t.Fatalf("GetNode(md): %v", err)
	}
	if mdNode.Kind != vault.NodeKindDocument || mdNode.Title != "Imported Guide" {
		t.Fatalf("md node = %+v", mdNode)
	}
	if mdNode.Rev != 1 || mdNode.ContentHash == "" {
		t.Fatalf("md node rev/content hash = %+v", mdNode)
	}
	rec, found, err := v.SyncState().Get(ctx, mdNode.ID)
	if err != nil || !found || rec.FileSHA256 == "" || rec.Rev != 1 {
		t.Fatalf("md sync state = %+v found=%v err=%v", rec, found, err)
	}
	mdKDoc, err := a.ReadNodeKDoc(mdNode)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(md): %v", err)
	}
	if verdict, issues := kdoc.NewFormal().Validate(mdKDoc); verdict != kdoc.VerdictValid {
		t.Fatalf("imported md kdoc invalid: %+v", issues)
	}
	imgBlock := findBlockByType(mdKDoc, "image")
	if imgBlock == nil {
		t.Fatalf("md imported image block missing: %+v", mdKDoc)
	}
	imgAttrs := imgBlock["attrs"].(map[string]any)
	if imgAttrs["assetId"] != pngSHA {
		t.Fatalf("md image assetId = %v, want pure sha %s", imgAttrs["assetId"], pngSHA)
	}
	objRec, err := v.GetObjectRecord(ctx, pngSHA)
	if err != nil {
		t.Fatalf("GetObjectRecord(md image): %v", err)
	}
	if objRec.Extension != "png" || objRec.MediaType != "image/png" {
		t.Fatalf("md image object record = %+v", objRec)
	}
	if _, err := os.Stat(filepath.Join(root, "objects", pngSHA[:2], pngSHA+".png")); err != nil {
		t.Fatalf("md image object file missing: %v", err)
	}
	// documentLink mark from kdoc://doc URI must be preserved as documentLink.
	if !strings.Contains(string(mustMarshal(t, mdKDoc)), `"documentId":"doc_other"`) {
		t.Fatalf("md documentLink lost: %s", mustMarshal(t, mdKDoc))
	}
	if mark := findDocumentLinkMark(mdKDoc); mark == nil || mark["documentId"] != "doc_other" || mark["blockId"] != "blk_x" {
		t.Fatalf("md documentLink mark = %+v", mark)
	}

	// Re-importing identical markdown dedupes the stored image object file.
	mdRes2, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: mdPath, PreserveFormat: boolPtrForImport(false)})
	if err != nil {
		t.Fatalf("ImportFile(md second): %v", err)
	}
	if len(mdRes2.Objects) == 0 || mdRes2.Objects[0].SHA256 != pngSHA || !mdRes2.Objects[0].Deduped {
		t.Fatalf("md second import objects = %+v, want deduped %s", mdRes2.Objects, pngSHA)
	}
	imgCount := 0
	_ = filepath.Walk(filepath.Join(root, "objects"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".png") {
			imgCount++
		}
		return nil
	})
	if imgCount != 1 {
		t.Fatalf("png object file count after duplicate import = %d, want 1", imgCount)
	}

	// --- 2. DOCX generated by real DocFabric exporter, imported under a folder ---
	folder, err := a.CreateFolder(ctx, nil, "Imported Folder")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	docxPNG := testPNG(t, color.RGBA{R: 200, G: 60, B: 20, A: 255})
	docxSHAPNG := transfer.SHA256Hex(docxPNG)
	docxBody := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "heading", "id": "h1", "attrs": map[string]any{"level": float64(1)}, "content": []any{map[string]any{"type": "text", "text": "DOCX Imported"}}},
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Body text from Word."}}},
			map[string]any{"type": "image", "id": "img1", "attrs": map[string]any{"assetId": "asset_fixture", "altText": "Fixture image"}},
		},
	}
	docxRes, err := docx.ExportDocument(ctx, &transfer.DocumentContent{
		DocumentID: "docx_fixture", Locale: "en", Title: "DOCX Imported", Body: docxBody,
	}, transfer.FuncResolver{
		Asset: func(_ context.Context, id string) (*transfer.ExportAsset, error) {
			return &transfer.ExportAsset{AssetID: id, Filename: "fixture.png", MediaType: "image/png", ByteSize: int64(len(docxPNG)), Data: docxPNG}, nil
		},
	}, docx.Options{})
	if err != nil {
		t.Fatalf("docx.ExportDocument fixture: %v", err)
	}
	docxPath := filepath.Join(tmp, "sample.docx")
	if err := os.WriteFile(docxPath, docxRes.Data, 0o644); err != nil {
		t.Fatal(err)
	}
	docxImport, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: docxPath, ParentID: &folder.ID, PreserveFormat: boolPtrForImport(false)})
	if err != nil {
		t.Fatalf("ImportFile(docx): %v", err)
	}
	if docxImport.Format != "docx" || len(docxImport.NodeIDs) != 1 {
		t.Fatalf("docx import result = %+v", docxImport)
	}
	docxNode, err := a.GetNode(ctx, docxImport.NodeIDs[0])
	if err != nil {
		t.Fatalf("GetNode(docx): %v", err)
	}
	if docxNode.ParentID == nil || *docxNode.ParentID != folder.ID || docxNode.Kind != vault.NodeKindDocument {
		t.Fatalf("docx node parent/kind = %+v", docxNode)
	}
	docxKDoc, err := a.ReadNodeKDoc(docxNode)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(docx): %v", err)
	}
	docxImg := findBlockByType(docxKDoc, "image")
	if docxImg == nil || docxImg["attrs"].(map[string]any)["assetId"] != docxSHAPNG {
		t.Fatalf("docx imported image block = %+v, want sha %s", docxImg, docxSHAPNG)
	}
	if _, err := v.GetObjectRecord(ctx, docxSHAPNG); err != nil {
		t.Fatalf("docx image object not indexed: %v", err)
	}

	// --- 3. DFPKG with drawingBlock + drawing snapshot + asset + cross-doc link ---
	drawSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200"><rect width="320" height="200" fill="#1d4ed8"/></svg>`)
	drawSchema := []byte(`{"schemaVersion":1,"elements":[{"id":"e1","type":"rect"}],"edges":[]}`)
	drawPNG := testPNG(t, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	dfAssetPNG := testPNG(t, color.RGBA{R: 99, G: 99, B: 99, A: 255})
	dfAssetSHA := transfer.SHA256Hex(dfAssetPNG)
	drawPNGSHA := transfer.SHA256Hex(drawPNG)
	svgSHA := transfer.SHA256Hex(drawSVG)
	schemaSHA := transfer.SHA256Hex(drawSchema)

	doc1Body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{
				"type": "paragraph", "id": "p_link",
				"content": []any{
					map[string]any{"type": "text", "text": "See "},
					map[string]any{"type": "text", "text": "Target", "marks": []any{
						map[string]any{"type": "documentLink", "attrs": map[string]any{"occurrenceId": "occ_1", "documentId": "doc_2", "blockId": "h2"}},
					}},
				},
			},
			map[string]any{"type": "image", "id": "img_src", "attrs": map[string]any{"assetId": "asset_1", "altText": "Diagram"}},
			map[string]any{"type": "drawingBlock", "id": "draw_1", "attrs": map[string]any{
				"drawingId": "drw_1", "version": float64(2), "title": "Arch Diagram", "width": float64(800), "align": "center",
			}},
		},
	}
	origDrawingBlock := findBlockByType(doc1Body, "drawingBlock")
	doc2Body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "heading", "id": "h2", "attrs": map[string]any{"level": float64(2)}, "content": []any{map[string]any{"type": "text", "text": "Target Doc"}}},
		},
	}
	fixtureInput := nativepkg.PackageInput{
		Config: nativepkg.WriterConfig{
			Kind:        nativepkg.KindSpace,
			Scope:       nativepkg.ScopeSubtree,
			ContentMode: nativepkg.ContentModeWorkingCopy,
			ExportedAt:  time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
			Locales:     []string{"en"},
		},
		Space: &nativepkg.SpaceSnapshot{
			Space: nativepkg.SpaceMetadata{
				OriginalID: "spc_fixture", Name: "Fixture Space", Slug: "fixture-space",
				Description: "", DefaultAudience: "Internal", DefaultLocale: testStrPtr("en"),
			},
			Nodes: []nativepkg.SpaceNode{
				{OriginalID: "fld_1", Kind: nativepkg.NodeKindFolder, ParentOriginalID: nil, Position: 1, Name: testStrPtr("Docs")},
				{OriginalID: "doc_1", Kind: nativepkg.NodeKindDocument, ParentOriginalID: testStrPtr("fld_1"), Position: 1, DocumentID: testStrPtr("doc_1")},
				{OriginalID: "doc_2", Kind: nativepkg.NodeKindDocument, ParentOriginalID: testStrPtr("fld_1"), Position: 2, DocumentID: testStrPtr("doc_2")},
			},
		},
		Documents: []nativepkg.DocumentBundle{
			{Document: nativepkg.DocumentMetadata{OriginalID: "doc_1"}, Variants: []nativepkg.Variant{{Locale: "en", Title: "Doc One", Audience: "Internal", SourceState: nativepkg.ContentModeWorkingCopy, Body: doc1Body}}},
			{Document: nativepkg.DocumentMetadata{OriginalID: "doc_2"}, Variants: []nativepkg.Variant{{Locale: "en", Title: "Doc Two", Audience: "Internal", SourceState: nativepkg.ContentModeWorkingCopy, Body: doc2Body}}},
		},
		Assets: []nativepkg.AssetEntry{
			{OriginalID: "asset_1", Name: "diagram.png", MediaType: "image/png", ByteSize: int64(len(dfAssetPNG)), SHA256: dfAssetSHA, BlobPath: "blobs/" + dfAssetSHA},
		},
		Drawings: []nativepkg.DrawingEntry{
			{
				OriginalID: "drw_1", Version: 2, Title: "Arch Diagram", WidthPx: 320, HeightPx: 200,
				SchemaSHA256: schemaSHA, SchemaBytes: int64(len(drawSchema)), SchemaBlobPath: "blobs/" + schemaSHA,
				SVGSHA256: svgSHA, SVGBytes: int64(len(drawSVG)), SVGBlobPath: "blobs/" + svgSHA,
				PNGSHA256: testStrPtr(drawPNGSHA), PNGBytes: testInt64Ptr(int64(len(drawPNG))), PNGBlobPath: testStrPtr("blobs/" + drawPNGSHA),
			},
		},
		Blobs: map[string][]byte{
			dfAssetSHA: dfAssetPNG, schemaSHA: drawSchema, svgSHA: drawSVG, drawPNGSHA: drawPNG,
		},
	}
	var dfBuf bytes.Buffer
	if _, err := nativepkg.WritePackage(&dfBuf, fixtureInput); err != nil {
		t.Fatalf("WritePackage fixture: %v", err)
	}
	dfPath := filepath.Join(tmp, "fixture.dfpkg")
	if err := os.WriteFile(dfPath, dfBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	dfParent, err := a.CreateFolder(ctx, nil, "DFPKG Parent")
	if err != nil {
		t.Fatal(err)
	}
	dfImport, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: dfPath, ParentID: &dfParent.ID})
	if err != nil {
		t.Fatalf("ImportFile(dfpkg): %v", err)
	}
	if dfImport.Format != "dfpkg" || len(dfImport.NodeIDs) != 3 || len(dfImport.RootNodeIDs) != 1 {
		t.Fatalf("dfpkg import result = %+v", dfImport)
	}
	nodes, err := a.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	byTitle := make(map[string]vault.Node)
	for _, n := range nodes {
		byTitle[n.Title] = n
	}
	importedFolder := byTitle["Docs"]
	docOne := byTitle["Doc One"]
	docTwo := byTitle["Doc Two"]
	if importedFolder.ID == "" || docOne.ID == "" || docTwo.ID == "" {
		t.Fatalf("imported dfpkg nodes missing: %+v", byTitle)
	}
	if docOne.ParentID == nil || *docOne.ParentID != importedFolder.ID || importedFolder.ParentID == nil || *importedFolder.ParentID != dfParent.ID {
		t.Fatalf("dfpkg hierarchy mismatch: folder=%+v doc=%+v", importedFolder, docOne)
	}
	if docOne.Rev != 1 || docTwo.Rev != 1 || docOne.ContentHash == "" {
		t.Fatalf("fresh dfpkg import rev/hash = docOne=%+v docTwo=%+v", docOne, docTwo)
	}
	docOneKDoc, err := a.ReadNodeKDoc(&docOne)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(docOne): %v", err)
	}
	importedDrawing := findBlockByType(docOneKDoc, "drawingBlock")
	if importedDrawing == nil {
		t.Fatalf("imported doc missing drawingBlock: %+v", docOneKDoc)
	}
	mustJSONEqual(t, "drawingBlock AST preserved", importedDrawing, origDrawingBlock)
	importedImg := findBlockByType(docOneKDoc, "image")
	if importedImg == nil || importedImg["attrs"].(map[string]any)["assetId"] != dfAssetSHA {
		t.Fatalf("dfpkg imported image block = %+v, want %s", importedImg, dfAssetSHA)
	}
	linkMark := findDocumentLinkMark(docOneKDoc)
	if linkMark == nil || linkMark["documentId"] != docTwo.ID || linkMark["blockId"] != "h2" {
		t.Fatalf("dfpkg documentLink not remapped to %s: %+v", docTwo.ID, linkMark)
	}
	if len(dfImport.Drawings) != 1 {
		t.Fatalf("dfpkg import drawings = %+v", dfImport.Drawings)
	}
	drawingData, err := v.GetDrawing(ctx, "drw_1", 2)
	if err != nil {
		t.Fatalf("GetDrawing after import: %v", err)
	}
	if !bytes.Equal(drawingData.SVG, drawSVG) || !bytes.Equal(drawingData.PNG, drawPNG) || !bytes.Equal(drawingData.Schema, drawSchema) {
		t.Fatalf("drawing snapshot bytes mismatch")
	}
	if drawingData.Snapshot.Title != "Arch Diagram" || drawingData.Snapshot.WidthPx != 320 || drawingData.Snapshot.HeightPx != 200 {
		t.Fatalf("drawing snapshot meta = %+v", drawingData.Snapshot)
	}

	// Re-open the vault and confirm drawing snapshots persist in local cache.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenVault(ctx, root); err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	if _, err := v.GetDrawing(ctx, "drw_1", 2); err == nil {
		// Old handle closed; use active vault instead.
	}
	if _, err := a.ActiveVault().GetDrawing(ctx, "drw_1", 2); err != nil {
		t.Fatalf("drawing snapshot not persisted after reopen: %v", err)
	}

	// Re-export the imported document to dfpkg and verify drawingBlock + drawing resource survive.
	reexportPath := filepath.Join(tmp, "reexport.dfpkg")
	reRes, err := a.ExportNode(ctx, docOne.ID, app.ExportFormatDFPKG, reexportPath)
	if err != nil {
		t.Fatalf("ExportNode(dfpkg reexport): %v", err)
	}
	if reRes.DFPKGKind != string(nativepkg.KindDocument) {
		t.Fatalf("single doc dfpkg kind = %q, want document", reRes.DFPKGKind)
	}
	reexportRaw, err := os.ReadFile(reexportPath)
	if err != nil {
		t.Fatal(err)
	}
	arch, err := nativepkg.OpenArchiveBytes(reexportRaw, nil)
	if err != nil {
		t.Fatalf("OpenArchiveBytes(reexport): %v", err)
	}
	if len(arch.Documents) != 1 || len(arch.Drawings) != 1 {
		t.Fatalf("reexport archive docs=%d drawings=%d, want 1/1", len(arch.Documents), len(arch.Drawings))
	}
	expDrawing := findBlockByType(arch.Documents[0].Variants[0].Body, "drawingBlock")
	mustJSONEqual(t, "reexport drawingBlock AST", expDrawing, origDrawingBlock)
	if arch.Drawings[0].OriginalID != "drw_1" || arch.Drawings[0].Version != 2 {
		t.Fatalf("reexport drawing meta = %+v", arch.Drawings[0])
	}
	gotSVG, err := arch.ReadBlobBytes(arch.Drawings[0].SVGSHA256)
	if err != nil || !bytes.Equal(gotSVG, drawSVG) {
		t.Fatalf("reexport drawing svg mismatch err=%v", err)
	}

	// Corrupt dfpkg import fails without adding nodes.
	beforeNodes, err := a.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	corruptPath := filepath.Join(tmp, "corrupt.dfpkg")
	if err := os.WriteFile(corruptPath, dfBuf.Bytes()[:len(dfBuf.Bytes())/2], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: corruptPath}); err == nil {
		t.Fatalf("corrupt dfpkg import unexpectedly succeeded")
	}
	afterNodes, _ := a.ListNodes(ctx, vault.ListFilter{})
	if len(afterNodes) != len(beforeNodes) {
		t.Fatalf("corrupt dfpkg import changed node count: before=%d after=%d", len(beforeNodes), len(afterNodes))
	}
}

func TestDocxImportEmbeddedImagesAndInvalidImport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, root := newTestApp(t)
	tmp := t.TempDir()

	// Invalid docx should fail cleanly.
	bad := filepath.Join(tmp, "bad.docx")
	if err := os.WriteFile(bad, []byte("not a docx"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: bad, PreserveFormat: boolPtrForImport(false)}); err == nil {
		t.Fatalf("corrupt docx import unexpectedly succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "nodes")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "nodes"))
	if len(entries) != 0 {
		t.Fatalf("corrupt import created %d nodes", len(entries))
	}

	// Unsupported extension rejected.
	txt := filepath.Join(tmp, "note.txt")
	_ = os.WriteFile(txt, []byte("hi"), 0o644)
	if _, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: txt, PreserveFormat: boolPtrForImport(false)}); !errors.Is(err, app.ErrUnsupportedImportFormat) {
		t.Fatalf("ImportFile(txt) err = %v, want ErrUnsupportedImportFormat", err)
	}
}

func TestExportAllSixFormatsSingleAndSubtreeWithMermaidAndTypst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, v, _ := newTestApp(t)
	tmp := t.TempDir()

	// Fixture tree: root folder -> [leaf doc (image, link, mermaid, math), container doc -> child doc (duplicate + unique mermaid)]
	rootFolder, err := a.CreateFolder(ctx, nil, "Export Book")
	if err != nil {
		t.Fatal(err)
	}
	imgBytes := testPNG(t, color.RGBA{R: 20, G: 80, B: 180, A: 255})
	rec, err := v.StoreObject(ctx, "pic.png", "image/png", imgBytes)
	if err != nil {
		t.Fatal(err)
	}
	mermaidDup := "flowchart LR\n  A --> B"
	mermaidUnique := "sequenceDiagram\n  Alice->>Bob: Hi"

	leafBody := sampleKDocWithID("leaf_p", "Leaf body")
	content := leafBody["content"].([]any)
	leafBody["content"] = append(content,
		map[string]any{"type": "paragraph", "id": "p_link", "content": []any{
			map[string]any{"type": "text", "text": "To child "},
			map[string]any{"type": "text", "text": "Child", "marks": []any{map[string]any{"type": "documentLink", "attrs": map[string]any{"occurrenceId": "occ_leaf", "documentId": "placeholder"}}}},
		}},
		map[string]any{"type": "image", "id": "img_leaf", "attrs": map[string]any{"assetId": rec.SHA256, "altText": "Pic"}},
		map[string]any{"type": "mermaidBlock", "id": "mmd_dup", "attrs": map[string]any{"code": mermaidDup}},
		map[string]any{"type": "mathBlock", "id": "math_leaf", "attrs": map[string]any{"latex": "E = mc^2", "align": "center"}},
	)
	containerDoc, err := a.CreateDocument(ctx, &rootFolder.ID, "Container", sampleKDocWithID("container_p", "Container body"))
	if err != nil {
		t.Fatal(err)
	}
	childBody := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "child_p", "content": []any{map[string]any{"type": "text", "text": "Child body"}}},
			map[string]any{"type": "mermaidBlock", "id": "mmd_dup2", "attrs": map[string]any{"code": mermaidDup}},
			map[string]any{"type": "mermaidBlock", "id": "mmd_unique", "attrs": map[string]any{"code": mermaidUnique}},
		},
	}
	childDoc, err := a.CreateDocument(ctx, &containerDoc.ID, "Child", childBody)
	if err != nil {
		t.Fatal(err)
	}
	// Create leaf doc under root folder now that child ID is known, and resolve link.
	leafBody["content"].([]any)[1].(map[string]any)["content"].([]any)[1].(map[string]any)["marks"].([]any)[0].(map[string]any)["attrs"].(map[string]any)["documentId"] = childDoc.ID
	leafDoc, err := a.CreateDocument(ctx, &rootFolder.ID, "Leaf", leafBody)
	if err != nil {
		t.Fatal(err)
	}

	// Fake deterministic Mermaid renderer counting unique source renders.
	renderCalls := make(map[string]int)
	offscreenPNG := testPNG(t, color.RGBA{R: 5, G: 150, B: 100, A: 255})
	a.SetMermaidRenderer(export.MermaidRendererFunc(func(_ context.Context, code string) ([]byte, error) {
		renderCalls[transfer.CanonicalMermaidCode(code)]++
		return offscreenPNG, nil
	}))

	// --- Folder subtree export to all 6 formats ---
	formats := []app.ExportFormat{
		app.ExportFormatDOCX, app.ExportFormatPDF, app.ExportFormatMD,
		app.ExportFormatEPUB, app.ExportFormatZIP, app.ExportFormatDFPKG,
	}
	typstStatus, err := a.TypstStatus(ctx)
	if err != nil {
		t.Fatalf("TypstStatus: %v", err)
	}
	for _, format := range formats {
		out := filepath.Join(tmp, "subtree."+string(format))
		if format == app.ExportFormatPDF && !typstStatus.Available {
			if _, err := a.ExportNodes(ctx, app.ExportRequest{NodeIDs: []string{rootFolder.ID}, Format: format, OutPath: out}); !errors.Is(err, export.ErrTypstUnavailable) {
				t.Fatalf("PDF without typst err = %v, want ErrTypstUnavailable", err)
			}
			continue
		}
		res, err := a.ExportNodes(ctx, app.ExportRequest{NodeIDs: []string{rootFolder.ID}, Format: format, OutPath: out})
		if err != nil {
			t.Fatalf("ExportNodes(folder, %s): %v", format, err)
		}
		if res.DocumentCount != 3 || res.ByteSize == 0 {
			t.Fatalf("export %s result = %+v, want 3 docs", format, res)
		}
		raw, err := os.ReadFile(res.OutPath)
		if err != nil || len(raw) != res.ByteSize {
			t.Fatalf("read export %s: err=%v len=%d want=%d", format, err, len(raw), res.ByteSize)
		}
		switch format {
		case app.ExportFormatDOCX:
			assertZipEntries(t, raw, "[Content_Types].xml", "word/document.xml")
			if res.MermaidDiagrams != 2 || res.MermaidRendered != 2 {
				t.Fatalf("docx mermaid counts = %d/%d, want 2/2", res.MermaidDiagrams, res.MermaidRendered)
			}
			parsed, err := docx.Parse(raw, docx.ParseOptions{FileName: "subtree.docx"})
			if err != nil {
				t.Fatalf("reparse exported docx: %v", err)
			}
			if !strings.Contains(string(mustMarshal(t, parsed.Body)), "Child body") {
				t.Fatalf("exported docx missing child content: %s", mustMarshal(t, parsed.Body))
			}
			for _, w := range res.Warnings {
				if w.Code == string(transfer.ExportWarningMermaidDegraded) {
					t.Fatalf("docx export unexpectedly degraded mermaid: %+v", res.Warnings)
				}
			}
		case app.ExportFormatPDF:
			if !bytes.HasPrefix(raw, []byte("%PDF-")) {
				t.Fatalf("PDF output lacks %%PDF- header (len=%d)", len(raw))
			}
			if res.MermaidDiagrams != 2 || res.MermaidRendered != 2 {
				t.Fatalf("pdf mermaid counts = %d/%d, want 2/2", res.MermaidDiagrams, res.MermaidRendered)
			}
			if len(res.Warnings) > 0 {
				for _, w := range res.Warnings {
					if w.Code == string(transfer.ExportWarningMermaidDegraded) || w.Code == string(transfer.ExportWarningMathDegraded) {
						t.Fatalf("pdf export degraded content: %+v", res.Warnings)
					}
				}
			}
		case app.ExportFormatMD, app.ExportFormatZIP:
			zr := assertZipEntries(t, raw)
			names := make(map[string]*zip.File)
			for _, f := range zr.File {
				names[f.Name] = f
			}
			var mdContent string
			for name, f := range names {
				if strings.HasSuffix(name, ".md") {
					rc, err := f.Open()
					if err != nil {
						t.Fatal(err)
					}
					var b bytes.Buffer
					_, _ = b.ReadFrom(rc)
					_ = rc.Close()
					mdContent += name + "\n" + b.String() + "\n"
				}
			}
			if !strings.Contains(mdContent, "kdoc://doc/"+childDoc.ID) {
				t.Fatalf("markdown export missing kdoc://doc link to %s:\n%s", childDoc.ID, mdContent)
			}
			if !strings.Contains(mdContent, "kdoc://asset/"+rec.SHA256) {
				t.Fatalf("markdown export missing kdoc://asset link to %s:\n%s", rec.SHA256, mdContent)
			}
			if !strings.Contains(mdContent, "<!-- id=") {
				t.Fatalf("markdown export missing block id anchors:\n%s", mdContent)
			}
			// Container doc uses directory layout <name>/<name>.md.
			if _, ok := names["Export Book/Container/Container.md"]; !ok {
				var entryNames []string
				for n := range names {
					entryNames = append(entryNames, n)
				}
				t.Fatalf("markdown export missing container doc path, have %v", entryNames)
			}
			if res.MermaidDiagrams != 2 || res.MermaidRendered != 0 {
				t.Fatalf("markdown mermaid rendering should be skipped: %+v", res)
			}
		case app.ExportFormatEPUB:
			assertZipEntries(t, raw, "mimetype", "META-INF/container.xml")
		case app.ExportFormatDFPKG:
			arch, err := nativepkg.OpenArchiveBytes(raw, nil)
			if err != nil {
				t.Fatalf("OpenArchiveBytes(exported dfpkg): %v", err)
			}
			if arch.Manifest.Kind != nativepkg.KindSpace || arch.Manifest.Scope != nativepkg.ScopeSubtree {
				t.Fatalf("dfpkg manifest kind/scope = %s/%s", arch.Manifest.Kind, arch.Manifest.Scope)
			}
			if len(arch.Documents) != 3 || arch.Space == nil {
				t.Fatalf("dfpkg docs=%d space=%v", len(arch.Documents), arch.Space)
			}
			if res.DFPKGKind != string(nativepkg.KindSpace) || !res.SpaceScope {
				t.Fatalf("dfpkg result kind/scope = %+v", res)
			}
			// Verify internal documentLink still references the vault child doc ID.
			foundLink := false
			for _, db := range arch.Documents {
				body := db.Variants[0].Body
				if mark := findDocumentLinkMark(body); mark != nil && mark["documentId"] == childDoc.ID {
					foundLink = true
				}
			}
			if !foundLink {
				t.Fatalf("dfpkg exported body lost documentLink to %s", childDoc.ID)
			}
		}
	}
	// Fake renderer saw mermaidDup once per export (docx + pdf) because it was deduped within each export.
	// PDF is skipped when typst is unavailable, so only DOCX renders in that case.
	wantRenderCalls := 1
	if typstStatus.Available {
		wantRenderCalls = 2
	}
	if renderCalls[transfer.CanonicalMermaidCode(mermaidDup)] != wantRenderCalls {
		t.Fatalf("mermaid dup render calls = %d, want %d (once per docx/pdf export)", renderCalls[transfer.CanonicalMermaidCode(mermaidDup)], wantRenderCalls)
	}
	if renderCalls[transfer.CanonicalMermaidCode(mermaidUnique)] != wantRenderCalls {
		t.Fatalf("mermaid unique render calls = %d, want %d", renderCalls[transfer.CanonicalMermaidCode(mermaidUnique)], wantRenderCalls)
	}

	// --- Single leaf document export to all 6 formats ---
	renderCalls = make(map[string]int)
	for _, format := range formats {
		out := filepath.Join(tmp, "leaf."+string(format))
		if format == app.ExportFormatPDF && !typstStatus.Available {
			if _, err := a.ExportNodes(ctx, app.ExportRequest{NodeIDs: []string{leafDoc.ID}, Format: format, OutPath: out}); !errors.Is(err, export.ErrTypstUnavailable) {
				t.Fatalf("leaf PDF without typst err = %v, want ErrTypstUnavailable", err)
			}
			continue
		}
		res, err := a.ExportNodes(ctx, app.ExportRequest{NodeIDs: []string{leafDoc.ID}, Format: format, OutPath: out})
		if err != nil {
			t.Fatalf("ExportNodes(leaf, %s): %v", format, err)
		}
		if res.DocumentCount != 1 {
			t.Fatalf("leaf export %s docs = %d", format, res.DocumentCount)
		}
		raw, err := os.ReadFile(res.OutPath)
		if err != nil {
			t.Fatalf("read leaf export %s: %v", format, err)
		}
		switch format {
		case app.ExportFormatMD:
			if !strings.HasPrefix(string(raw), "# Leaf body") && !strings.Contains(string(raw), "Leaf body") {
				t.Fatalf("single markdown export missing body: %s", raw)
			}
			if !strings.Contains(string(raw), "kdoc://doc/"+childDoc.ID) || !strings.Contains(string(raw), "kdoc://asset/"+rec.SHA256) {
				t.Fatalf("single markdown export missing kdoc URIs:\n%s", raw)
			}
			if !strings.Contains(string(raw), "<!-- id=") {
				t.Fatalf("single markdown export missing block id anchors:\n%s", raw)
			}
		case app.ExportFormatZIP:
			assertZipEntries(t, raw, "Leaf.md")
		case app.ExportFormatPDF:
			if !bytes.HasPrefix(raw, []byte("%PDF-")) {
				t.Fatalf("single PDF lacks header")
			}
		case app.ExportFormatDOCX:
			assertZipEntries(t, raw, "[Content_Types].xml", "word/document.xml")
		case app.ExportFormatEPUB:
			assertZipEntries(t, raw, "mimetype", "META-INF/container.xml")
		case app.ExportFormatDFPKG:
			arch, err := nativepkg.OpenArchiveBytes(raw, nil)
			if err != nil {
				t.Fatalf("OpenArchiveBytes(single dfpkg): %v", err)
			}
			if arch.Manifest.Kind != nativepkg.KindDocument || arch.Manifest.Scope != nativepkg.ScopeDocument || len(arch.Documents) != 1 || arch.Space != nil {
				t.Fatalf("single dfpkg manifest/space unexpected: kind=%s scope=%s docs=%d space=%v", arch.Manifest.Kind, arch.Manifest.Scope, len(arch.Documents), arch.Space)
			}
		}
	}

	// --- Page-as-Folder container document subtree export ---
	containerPath := filepath.Join(tmp, "container.zip")
	res, err := a.ExportNodes(ctx, app.ExportRequest{NodeIDs: []string{containerDoc.ID}, Format: app.ExportFormatZIP, OutPath: containerPath})
	if err != nil {
		t.Fatalf("ExportNodes(container doc): %v", err)
	}
	if res.DocumentCount != 2 {
		t.Fatalf("container subtree docs = %d, want 2", res.DocumentCount)
	}
	raw, _ := os.ReadFile(containerPath)
	zr := assertZipEntries(t, raw)
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["Container/Container.md"] || !names["Container/Child.md"] {
		t.Fatalf("container doc subtree zip entries = %v", names)
	}
}

func TestExportDegradesWithoutMermaidRendererAndTypstMissingGuidance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, _ := newTestApp(t)
	tmp := t.TempDir()

	doc, err := a.CreateDocument(ctx, nil, "Diagram Doc", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Diagram below"}}},
			map[string]any{"type": "mermaidBlock", "id": "mmd_1", "attrs": map[string]any{"code": "flowchart TD\n  A --> B"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// No renderer installed: DOCX export succeeds with degradation warning.
	out := filepath.Join(tmp, "degraded.docx")
	res, err := a.ExportNode(ctx, doc.ID, app.ExportFormatDOCX, out)
	if err != nil {
		t.Fatalf("ExportNode(docx without renderer): %v", err)
	}
	if res.MermaidDiagrams != 1 || res.MermaidRendered != 0 {
		t.Fatalf("mermaid counts without renderer = %d/%d", res.MermaidDiagrams, res.MermaidRendered)
	}
	foundDegraded := false
	for _, w := range res.Warnings {
		if w.Code == string(transfer.ExportWarningMermaidDegraded) {
			foundDegraded = true
		}
	}
	if !foundDegraded {
		t.Fatalf("expected mermaid_degraded warning, got %+v", res.Warnings)
	}

	// Missing Typst binary (disabled fallback) returns structured guidance error.
	a.SetExportSettings(app.ExportSettings{
		TypstBinPath:         filepath.Join(tmp, "no-such-typst"),
		DisableTypstFallback: true,
		TypstCacheDir:        filepath.Join(tmp, "typst-cache"),
	})
	status, err := a.TypstStatus(ctx)
	if err != nil {
		t.Fatalf("TypstStatus: %v", err)
	}
	if status.Available || status.Guidance == "" || status.DownloadURL == "" || status.ManualPathHint == "" || status.InstallCommand == "" {
		t.Fatalf("missing typst status guidance = %+v", status)
	}
	if status.PackageCacheDir != filepath.Join(tmp, "typst-cache") {
		t.Fatalf("package cache dir = %q", status.PackageCacheDir)
	}
	if _, err := os.Stat(filepath.Join(tmp, "typst-cache", "preview", "mitex", "0.2.7", "typst.toml")); err != nil {
		t.Fatalf("embedded mitex cache not extracted: %v", err)
	}
	pdfOut := filepath.Join(tmp, "missing.pdf")
	_, err = a.ExportNode(ctx, doc.ID, app.ExportFormatPDF, pdfOut)
	if !errors.Is(err, export.ErrTypstUnavailable) {
		t.Fatalf("PDF export missing typst err = %v, want ErrTypstUnavailable", err)
	}
	var typstErr *export.TypstUnavailableError
	if !errors.As(err, &typstErr) || typstErr.Status.Guidance == "" {
		t.Fatalf("PDF export missing typst error lacks structured guidance: %v", err)
	}
	if _, statErr := os.Stat(pdfOut); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed PDF export should not leave output file (err=%v)", statErr)
	}

	// Missing drawing snapshot degrades to placeholder text + warning in exports.
	drawDoc, err := a.CreateDocument(ctx, nil, "Missing Drawing", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "drawingBlock", "id": "drw_blk", "attrs": map[string]any{"drawingId": "missing_drw", "version": float64(1), "title": "Missing Board"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mdOut := filepath.Join(tmp, "missing-drawing.md")
	mdRes, err := a.ExportNode(ctx, drawDoc.ID, app.ExportFormatMD, mdOut)
	if err != nil {
		t.Fatalf("ExportNode(missing drawing md): %v", err)
	}
	rawMD, _ := os.ReadFile(mdOut)
	if !strings.Contains(string(rawMD), "Missing Board") || !strings.Contains(string(rawMD), "画板不可用") {
		t.Fatalf("missing drawing placeholder md = %q", string(rawMD))
	}
	foundUnavailable := false
	for _, w := range mdRes.Warnings {
		if w.Code == string(transfer.ExportWarningImageUnavailable) {
			foundUnavailable = true
		}
	}
	if !foundUnavailable {
		t.Fatalf("missing drawing warning absent: %+v", mdRes.Warnings)
	}
}

func TestExportWithRealTypstWhenAvailable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, _ := newTestApp(t)
	tmp := t.TempDir()
	status, err := a.TypstStatus(ctx)
	if err != nil {
		t.Fatalf("TypstStatus: %v", err)
	}
	if !status.Available {
		t.Skipf("typst binary not installed (guidance: %s)", status.Guidance)
	}
	if len(status.FontPaths) == 0 {
		t.Fatalf("expected auto-detected system font paths")
	}
	doc, err := a.CreateDocument(ctx, nil, "Formula Note", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "heading", "id": "h1", "attrs": map[string]any{"level": float64(1)}, "content": []any{map[string]any{"type": "text", "text": "Formula Note"}}},
			map[string]any{"type": "mathBlock", "id": "m1", "attrs": map[string]any{"latex": `\frac{\alpha + \beta}{\sqrt{x^2+1}} = E = mc^2`, "align": "center"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "formula.pdf")
	res, err := a.ExportNode(ctx, doc.ID, app.ExportFormatPDF, out)
	if err != nil {
		if _, lookErr := exec.LookPath("typst"); lookErr != nil {
			t.Skipf("typst unavailable: %v", err)
		}
		t.Fatalf("ExportNode(pdf): %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil || !bytes.HasPrefix(raw, []byte("%PDF-")) || len(raw) < 512 {
		t.Fatalf("compiled PDF invalid: err=%v len=%d", err, len(raw))
	}
	if res.Format != app.ExportFormatPDF || res.MediaType != "application/pdf" {
		t.Fatalf("pdf export result = %+v", res)
	}
}

func TestExportImportRoundTripDFPKGPreservesDrawingAndContent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srcApp, srcVault, root := newTestApp(t)
	tmp := t.TempDir()

	drawSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><rect width="200" height="100" fill="#22c55e"/></svg>`)
	drawSchema := []byte(`{"schemaVersion":1,"elements":[],"edges":[]}`)
	drawPNG := testPNG(t, color.RGBA{R: 34, G: 197, B: 94, A: 255})
	if _, err := srcVault.StoreDrawing(ctx, vault.DrawingInput{
		DrawingID: "drw_rt", Version: 3, Title: "RT Board", WidthPx: 200, HeightPx: 100,
		SchemaData: drawSchema, SVGData: drawSVG, PNGData: drawPNG,
	}); err != nil {
		t.Fatalf("StoreDrawing: %v", err)
	}
	body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Round trip"}}},
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{"drawingId": "drw_rt", "version": float64(3), "title": "RT Board", "width": float64(200), "align": "center"}},
		},
	}
	doc, err := srcApp.CreateDocument(ctx, nil, "RT Doc", body)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := srcApp.CreateFolder(ctx, nil, "RT Folder")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srcApp.MoveNode(ctx, doc.ID, &folder.ID); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "roundtrip.dfpkg")
	if _, err := srcApp.ExportNode(ctx, folder.ID, app.ExportFormatDFPKG, out); err != nil {
		t.Fatalf("export folder dfpkg: %v", err)
	}

	// Import into a brand new vault.
	dstApp := app.New()
	if _, err := dstApp.CreateVault(ctx, filepath.Join(tmp, "dst-vault")); err != nil {
		t.Fatal(err)
	}
	defer dstApp.Close()
	res, err := dstApp.ImportFile(ctx, app.ImportFileRequest{FilePath: out})
	if err != nil {
		t.Fatalf("import roundtrip dfpkg: %v", err)
	}
	if len(res.NodeIDs) != 2 || len(res.Drawings) != 1 {
		t.Fatalf("roundtrip import result = %+v", res)
	}
	importedDoc, err := dstApp.GetNode(ctx, res.RootNodeID)
	if err != nil && res.RootNodeID != "" {
		// Root is folder; find doc by listing.
	}
	_ = importedDoc
	list, err := dstApp.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var newDoc *vault.Node
	for i := range list {
		if list[i].Kind == vault.NodeKindDocument {
			newDoc = &list[i]
		}
	}
	if newDoc == nil {
		t.Fatalf("roundtrip imported document missing")
	}
	newDocKDoc, err := dstApp.ReadNodeKDoc(newDoc)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(newDoc): %v", err)
	}
	blk := findBlockByType(newDocKDoc, "drawingBlock")
	mustJSONEqual(t, "roundtrip drawingBlock", blk, body["content"].([]any)[1])
	data, err := dstApp.ActiveVault().GetDrawing(ctx, "drw_rt", 3)
	if err != nil {
		t.Fatalf("GetDrawing after roundtrip: %v", err)
	}
	if !bytes.Equal(data.SVG, drawSVG) || !bytes.Equal(data.PNG, drawPNG) || !bytes.Equal(data.Schema, drawSchema) {
		t.Fatalf("roundtrip drawing snapshot bytes mismatch")
	}
	_ = root
}

func assertZipEntries(t *testing.T, data []byte, want ...string) *zip.Reader {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	seen := make(map[string]bool)
	for _, f := range zr.File {
		seen[f.Name] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("missing zip entry %q (have %v)", w, seen)
		}
	}
	return zr
}

func sampleKDocWithID(id, text string) map[string]any {
	return map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": id, "content": []any{map[string]any{"type": "text", "text": text}}},
		},
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func findDocumentLinkMark(node any) map[string]any {
	switch typed := node.(type) {
	case map[string]any:
		if marks, ok := typed["marks"].([]any); ok {
			for _, raw := range marks {
				mark, _ := raw.(map[string]any)
				if mark != nil && mark["type"] == "documentLink" {
					attrs, _ := mark["attrs"].(map[string]any)
					return attrs
				}
			}
		}
		for _, child := range typed {
			if found := findDocumentLinkMark(child); found != nil {
				return found
			}
		}
	case []any:
		for _, item := range typed {
			if found := findDocumentLinkMark(item); found != nil {
				return found
			}
		}
	}
	return nil
}

func TestExportDFPKGPreservesFolderUnderContainerDocHierarchyAndMultiRoots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, _ := newTestApp(t)
	tmp := t.TempDir()
	rootFolder, err := a.CreateFolder(ctx, nil, "Root")
	if err != nil {
		t.Fatal(err)
	}
	container, err := a.CreateDocument(ctx, &rootFolder.ID, "Container", sampleKDocWithID("cp", "Container body"))
	if err != nil {
		t.Fatal(err)
	}
	childFolder, err := a.CreateFolder(ctx, &container.ID, "Child Folder")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := a.CreateDocument(ctx, &childFolder.ID, "Leaf", sampleKDocWithID("lp", "Leaf body"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "page-as-folder.dfpkg")
	res, err := a.ExportNode(ctx, rootFolder.ID, app.ExportFormatDFPKG, out)
	if err != nil {
		t.Fatalf("ExportNode(folder-under-doc dfpkg): %v", err)
	}
	foundConverted := false
	for _, w := range res.Warnings {
		if w.Code == "folder_converted_to_document_for_dfpkg" {
			foundConverted = true
		}
	}
	if !foundConverted {
		t.Fatalf("expected folder_converted_to_document_for_dfpkg warning, got %+v", res.Warnings)
	}
	raw, _ := os.ReadFile(out)
	arch, err := nativepkg.OpenArchiveBytes(raw, nil)
	if err != nil {
		t.Fatalf("OpenArchiveBytes: %v", err)
	}
	if len(arch.Documents) != 3 || arch.Space == nil {
		t.Fatalf("arch docs=%d space=%v", len(arch.Documents), arch.Space)
	}
	spaceNodeByID := map[string]nativepkg.SpaceNode{}
	for _, n := range arch.Space.Nodes {
		spaceNodeByID[n.OriginalID] = n
	}
	rootNode, ok := spaceNodeByID[rootFolder.ID]
	if !ok || rootNode.Kind != nativepkg.NodeKindFolder || rootNode.ParentOriginalID != nil {
		t.Fatalf("root space node = %+v", rootNode)
	}
	containerNode, ok := spaceNodeByID[container.ID]
	if !ok || containerNode.Kind != nativepkg.NodeKindDocument || containerNode.ParentOriginalID == nil || *containerNode.ParentOriginalID != rootFolder.ID {
		t.Fatalf("container space node = %+v", containerNode)
	}
	convertedNode, ok := spaceNodeByID[childFolder.ID]
	if !ok || convertedNode.Kind != nativepkg.NodeKindDocument ||
		convertedNode.ParentOriginalID == nil || *convertedNode.ParentOriginalID != container.ID ||
		convertedNode.DocumentID == nil || *convertedNode.DocumentID != childFolder.ID {
		t.Fatalf("converted folder-under-doc space node = %+v", convertedNode)
	}
	leafNode, ok := spaceNodeByID[leaf.ID]
	if !ok || leafNode.Kind != nativepkg.NodeKindDocument ||
		leafNode.ParentOriginalID == nil || *leafNode.ParentOriginalID != childFolder.ID {
		t.Fatalf("leaf space node = %+v, want parent %s", leafNode, childFolder.ID)
	}
	convertedDoc, ok := arch.DocumentByID(childFolder.ID)
	if !ok {
		t.Fatalf("converted folder document bundle missing")
	}
	if len(convertedDoc.Variants) != 1 || convertedDoc.Variants[0].Title != "Child Folder" {
		t.Fatalf("converted folder variants = %+v", convertedDoc.Variants)
	}
	if err := transfer.ValidateKDocBody(convertedDoc.Variants[0].Body); err != nil {
		t.Fatalf("converted folder body invalid: %v", err)
	}

	// Re-import into a fresh vault: all 4 nodes survive and deepest level stays
	// parented under the container document path.
	dst := app.New()
	if _, err := dst.CreateVault(ctx, filepath.Join(tmp, "dst")); err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	imp, err := dst.ImportFile(ctx, app.ImportFileRequest{FilePath: out})
	if err != nil {
		t.Fatalf("ImportFile(dfpkg): %v", err)
	}
	if len(imp.NodeIDs) != 4 { // Root folder + Container + converted Child Folder doc + Leaf
		t.Fatalf("reimport nodes = %d, want 4: %+v", len(imp.NodeIDs), imp.NodeIDs)
	}
	dstNodes, _ := dst.ListNodes(ctx, vault.ListFilter{})
	byTitle := map[string]vault.Node{}
	for _, n := range dstNodes {
		byTitle[n.Title] = n
	}
	containerDoc := byTitle["Container"]
	childDoc := byTitle["Child Folder"]
	leafDoc := byTitle["Leaf"]
	if containerDoc.ID == "" || childDoc.ID == "" || leafDoc.ID == "" {
		t.Fatalf("reimported nodes missing: %+v", dstNodes)
	}
	if childDoc.ParentID == nil || *childDoc.ParentID != containerDoc.ID || childDoc.Kind != vault.NodeKindDocument {
		t.Fatalf("reimported child hierarchy unexpected: %+v", dstNodes)
	}
	if leafDoc.ParentID == nil || *leafDoc.ParentID != childDoc.ID {
		t.Fatalf("reimported leaf not parented under converted container doc: %+v", dstNodes)
	}

	// Multi-root export into one space dfpkg.
	multiOut := filepath.Join(tmp, "multi.dfpkg")
	if _, err := a.ExportNodes(ctx, app.ExportRequest{
		NodeIDs: []string{leaf.ID, container.ID},
		Format:  app.ExportFormatDFPKG,
		OutPath: multiOut,
	}); err != nil {
		t.Fatalf("ExportNodes(multi roots dfpkg): %v", err)
	}
	multiRaw, _ := os.ReadFile(multiOut)
	multiArch, err := nativepkg.OpenArchiveBytes(multiRaw, nil)
	if err != nil {
		t.Fatalf("OpenArchiveBytes(multi): %v", err)
	}
	if len(multiArch.Documents) != 2 || multiArch.Manifest.Kind != nativepkg.KindSpace {
		t.Fatalf("multi dfpkg manifest/kind docs=%d kind=%s", len(multiArch.Documents), multiArch.Manifest.Kind)
	}
}

func TestExportSingleDrawingDocMarkdownWritesAnnotatedMarkdownFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, v, _ := newTestApp(t)
	tmp := t.TempDir()
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50"><rect width="100" height="50" fill="#000"/></svg>`)
	schema := []byte(`{"schemaVersion":1,"elements":[],"edges":[]}`)
	if _, err := v.StoreDrawing(ctx, vault.DrawingInput{DrawingID: "drw_md", Version: 1, Title: "Board", WidthPx: 100, HeightPx: 50, SchemaData: schema, SVGData: svg}); err != nil {
		t.Fatal(err)
	}
	doc, err := a.CreateDocument(ctx, nil, "Drawing MD", map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{"drawingId": "drw_md", "version": float64(1), "title": "Board"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "drawing-md.md")
	res, err := a.ExportNode(ctx, doc.ID, app.ExportFormatMD, out)
	if err != nil {
		t.Fatalf("ExportNode(md drawing): %v", err)
	}
	if res.MediaType != "text/markdown; charset=utf-8" {
		t.Fatalf("single drawing md media type = %q, want text/markdown; charset=utf-8", res.MediaType)
	}
	if res.Format != app.ExportFormatMD || filepath.Ext(res.Filename) != ".md" {
		t.Fatalf("single drawing md result = %+v, want .md file", res)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read exported markdown: %v", err)
	}
	if bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatalf("single drawing md export silently zipped output")
	}
	text := string(raw)
	for _, want := range []string{
		"<!-- id=d1 -->",
		"<!-- docfabric:drawing",
		`"drawingId":"drw_md"`,
		"![Board](",
		"drw_md-v1.svg",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("single drawing markdown missing %q:\n%s", want, text)
		}
	}
}

func TestImportDFPKGWithMissingDrawingSnapshotPreservesASTAndPlaceholder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, v, _ := newTestApp(t)
	tmp := t.TempDir()
	body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "drawingBlock", "id": "d_missing", "attrs": map[string]any{
				"drawingId": "drw_no_snapshot", "version": float64(1), "title": "Missing Snapshot",
			}},
		},
	}
	var buf bytes.Buffer
	if _, err := nativepkg.WritePackage(&buf, nativepkg.PackageInput{
		Config: nativepkg.WriterConfig{
			Kind: nativepkg.KindDocument, Scope: nativepkg.ScopeDocument,
			ContentMode: nativepkg.ContentModeWorkingCopy,
			ExportedAt:  time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
			Locales:     []string{"en"},
		},
		Documents: []nativepkg.DocumentBundle{{
			Document: nativepkg.DocumentMetadata{OriginalID: "doc_missing"},
			Variants: []nativepkg.Variant{{Locale: "en", Title: "No Snapshot", Audience: "Internal", SourceState: nativepkg.ContentModeWorkingCopy, Body: body}},
		}},
		Blobs: map[string][]byte{},
	}); err != nil {
		t.Fatalf("WritePackage(no snapshot): %v", err)
	}
	path := filepath.Join(tmp, "missing-snapshot.dfpkg")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := a.ImportFile(ctx, app.ImportFileRequest{FilePath: path})
	if err != nil {
		t.Fatalf("ImportFile(missing snapshot): %v", err)
	}
	if len(res.NodeIDs) != 1 || len(res.Drawings) != 0 {
		t.Fatalf("import result = %+v", res)
	}
	node, err := a.GetNode(ctx, res.NodeIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	nodeKDoc, err := a.ReadNodeKDoc(node)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(node): %v", err)
	}
	blk := findBlockByType(nodeKDoc, "drawingBlock")
	mustJSONEqual(t, "missing snapshot drawingBlock", blk, body["content"].([]any)[0])
	if _, err := v.GetDrawing(ctx, "drw_no_snapshot", 1); !errors.Is(err, vault.ErrDrawingNotFound) {
		t.Fatalf("GetDrawing(missing) err = %v, want ErrDrawingNotFound", err)
	}
	mdOut := filepath.Join(tmp, "placeholder.md")
	if _, err := a.ExportNode(ctx, node.ID, app.ExportFormatMD, mdOut); err != nil {
		t.Fatalf("export md placeholder: %v", err)
	}
	raw, _ := os.ReadFile(mdOut)
	if !strings.Contains(string(raw), "画板不可用: Missing Snapshot") {
		t.Fatalf("placeholder markdown = %q", string(raw))
	}
}
