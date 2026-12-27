package vault_test

import (
	"archive/zip"
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/DocFabric/pkg/transfer/docx"
	"github.com/jacktea/guta/internal/vault"
)

func storeFileNodeForExtraction(t *testing.T, v *vault.Vault, filename, mediaType string, data []byte) *vault.Node {
	t.Helper()
	rec, err := v.StoreBlobObject(context.Background(), filename, mediaType, data)
	if err != nil {
		t.Fatalf("StoreBlobObject(%s): %v", filename, err)
	}
	node, err := v.CreateNode(context.Background(), vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   strings.TrimSuffix(filename, filepath.Ext(filename)),
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: filename,
			MimeType: rec.MediaType,
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(%s): %v", filename, err)
	}
	return node
}

func makeDOCXFixture(t *testing.T) []byte {
	t.Helper()
	body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "heading", "id": "h1", "attrs": map[string]any{"level": float64(1)}, "content": []any{map[string]any{"type": "text", "text": "DOCX Section One"}}},
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Paragraph alpha uniqueDocxAlpha."}}},
			map[string]any{"type": "heading", "id": "h2", "attrs": map[string]any{"level": float64(2)}, "content": []any{map[string]any{"type": "text", "text": "DOCX Section Two"}}},
			map[string]any{"type": "paragraph", "id": "p2", "content": []any{map[string]any{"type": "text", "text": "Paragraph beta uniqueDocxBeta."}}},
		},
	}
	res, err := docx.ExportDocument(context.Background(), &transfer.DocumentContent{
		DocumentID: "docx_extract", Locale: "en", Title: "DOCX Extract", Body: body,
	}, transfer.FuncResolver{}, docx.Options{})
	if err != nil {
		t.Fatalf("docx.ExportDocument: %v", err)
	}
	return res.Data
}

func makePPTXFixture(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	add("ppt/slides/slide1.xml", `<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody>
    <a:p><a:r><a:t>Slide one body uniquePptxAlpha</a:t></a:r></a:p>
    <a:p><a:r><a:t>Second paragraph</a:t></a:r></a:p>
  </p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>`)
	add("ppt/notesSlides/notesSlide1.xml", `<?xml version="1.0" encoding="UTF-8"?>
<p:notes xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody>
    <a:p><a:r><a:t>Speaker note uniquePptxNotesOne</a:t></a:r></a:p>
  </p:txBody></p:sp></p:spTree></p:cSld>
</p:notes>`)
	add("ppt/slides/slide2.xml", `<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody>
    <a:p><a:r><a:t>Slide two body uniquePptxBeta</a:t></a:r></a:p>
  </p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>`)
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestDOCXExtractorIndexesSectionsAndSearchHits(t *testing.T) {
	ctx := context.Background()
	v, _ := newMultiVault(t)
	node := storeFileNodeForExtraction(t, v, "report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", makeDOCXFixture(t))
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	if warning := v.IndexWarning(node.ID); warning != nil {
		t.Fatalf("unexpected DOCX extraction warning: %v", warning)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueDocxBeta"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID != node.ID || hit.MatchType != "block" {
			continue
		}
		if hit.BlockID == "sec_2" && strings.HasPrefix(hit.Anchor, "sec_") && hit.DocType == "file" {
			found = true
		}
	}
	if !found {
		t.Fatalf("DOCX sec_2 search hit missing: %+v", resp.Results)
	}
	_, blocks, text, err := v.ReadFileDocument(ctx, node.ID, nil, nil)
	if err != nil {
		t.Fatalf("ReadFileDocument: %v", err)
	}
	if len(blocks) < 2 || blocks[0].BlockID != "sec_1" || blocks[1].BlockID != "sec_2" {
		t.Fatalf("DOCX blocks = %+v", blocks)
	}
	if !strings.Contains(text, "uniqueDocxAlpha") || !strings.Contains(text, "uniqueDocxBeta") {
		t.Fatalf("DOCX extracted text = %q", text)
	}
}

func TestPPTXExtractorIndexesSlidesNotesAndDegradesCorruptPackages(t *testing.T) {
	ctx := context.Background()
	v, _ := newMultiVault(t)
	node := storeFileNodeForExtraction(t, v, "deck.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", makePPTXFixture(t))
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	if warning := v.IndexWarning(node.ID); warning != nil {
		t.Fatalf("unexpected PPTX extraction warning: %v", warning)
	}
	for query, wantBlock := range map[string]string{
		"uniquePptxAlpha":    "slide_1",
		"uniquePptxNotesOne": "slide_1",
		"uniquePptxBeta":     "slide_2",
	} {
		resp, err := v.Search(ctx, vault.SearchRequest{Query: query})
		if err != nil {
			t.Fatalf("Search(%s): %v", query, err)
		}
		found := false
		for _, hit := range resp.Results {
			if hit.DocID == node.ID && hit.BlockID == wantBlock && hit.MatchType == "block" {
				found = true
			}
		}
		if !found {
			t.Fatalf("PPTX search %q missing block %s: %+v", query, wantBlock, resp.Results)
		}
	}
	_, blocks, text, err := v.ReadFileDocument(ctx, node.ID, nil, nil)
	if err != nil {
		t.Fatalf("ReadFileDocument: %v", err)
	}
	if len(blocks) != 2 || blocks[0].BlockID != "slide_1" || blocks[1].BlockID != "slide_2" {
		t.Fatalf("PPTX blocks = %+v", blocks)
	}
	if !strings.Contains(blocks[0].Text, "uniquePptxAlpha") || !strings.Contains(blocks[0].Text, "uniquePptxNotesOne") {
		t.Fatalf("PPTX slide_1 text missing body/notes: %q", blocks[0].Text)
	}
	if !strings.Contains(text, "uniquePptxBeta") {
		t.Fatalf("PPTX extracted text = %q", text)
	}

	// Corrupt/encrypted package degrades gracefully with a warning and still
	// leaves the node title searchable.
	corrupt := storeFileNodeForExtraction(t, v, "encrypted.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", []byte("not a zip encrypted package"))
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing(corrupt): %v", err)
	}
	if v.IndexWarning(corrupt.ID) == nil {
		t.Fatalf("expected extraction warning for corrupt PPTX")
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "encrypted"})
	if err != nil {
		t.Fatalf("Search(corrupt title): %v", err)
	}
	titleHit := false
	for _, hit := range resp.Results {
		if hit.DocID == corrupt.ID {
			titleHit = true
		}
	}
	if !titleHit {
		t.Fatalf("corrupt PPTX title not searchable: %+v", resp.Results)
	}
}
