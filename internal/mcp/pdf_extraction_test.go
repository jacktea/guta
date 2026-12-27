package mcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/mcp"
	"github.com/jacktea/guta/internal/vault"
)

func TestMCPPDFReadPageRangeBlockIDsAndNoTextLayerNotice(t *testing.T) {
	f := newMCPFixture(t)
	f.app.SetPDFPageExtractor(vault.PDFPageExtractorFunc(func(_ context.Context, req vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		if strings.Contains(req.Filename, "scan") {
			return vault.PDFPageExtraction{Pages: []vault.PDFPage{
				{Page: 1, Text: ""},
				{Page: 2, Text: "   "},
			}}, nil
		}
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{
			{Page: 1, Text: "第一页正文 uniqueMCPPdfPageOne"},
			{Page: 2, Text: "第二页正文 uniqueMCPPdfPageTwo"},
		}}, nil
	}))

	annRec, err := f.vault.StoreBlobObject(f.ctx, "annotations.json", "application/json", []byte(`{
  "version": "1.0",
  "annotations": [
    {
      "id": "ann-1", "pageIndex": 0, "type": "highlight",
      "metadata": { "createdAt": 1, "content": "第一页批注" },
      "commentThread": { "id": "t1", "targetAnnotationId": "ann-1", "comments": [
        { "id": "c1", "content": { "text": "第一页评论 uniqueMCPCommentOne" }, "createdAt": 2 }
      ] }
    },
    {
      "id": "ann-2", "pageIndex": 1, "type": "text",
      "metadata": { "createdAt": 3, "content": "第二页批注 uniqueMCPCommentTwo" }
    }
  ]
}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(annotations): %v", err)
	}
	pdfRec, err := f.vault.StoreBlobObject(f.ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\nbody\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	pdfNode, err := f.app.CreateNode(f.ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "MCP PDF",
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
				MimeType: annRec.MediaType,
				ByteSize: annRec.ByteSize,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}
	if err := f.app.WaitIndexing(f.ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	search := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "uniqueMCPCommentOne"})
	var commentHit map[string]any
	results, _ := search["results"].([]any)
	for _, raw := range results {
		hit, _ := raw.(map[string]any)
		if hit != nil && hit["doc_id"] == pdfNode.ID && hit["block_id"] == "pdf_comment_ann-1" {
			commentHit = hit
		}
	}
	if commentHit == nil {
		t.Fatalf("PDF comment search hit missing: %v", search)
	}
	if commentHit["anchor"] != "page_1" || commentHit["page"].(float64) != 1 || commentHit["doc_type"] != "file" || commentHit["mime_type"] != "application/pdf" {
		t.Fatalf("PDF comment hit metadata = %v", commentHit)
	}

	readAll := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": pdfNode.ID})
	if readAll["no_text_layer"] != false || readAll["page_count"].(float64) != 2 {
		t.Fatalf("doc_read PDF metadata = %v", readAll)
	}
	allContent := readAll["content"].(string)
	for _, want := range []string{"uniqueMCPPdfPageOne", "uniqueMCPPdfPageTwo", "uniqueMCPCommentOne", "uniqueMCPCommentTwo"} {
		if !strings.Contains(allContent, want) {
			t.Fatalf("doc_read PDF content missing %q: %q", want, allContent)
		}
	}

	pageOneRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": pdfNode.ID, "page_range": []any{1, 1}})
	pageOne := pageOneRead["content"].(string)
	if !strings.Contains(pageOne, "uniqueMCPPdfPageOne") || !strings.Contains(pageOne, "uniqueMCPCommentOne") ||
		strings.Contains(pageOne, "uniqueMCPPdfPageTwo") || strings.Contains(pageOne, "uniqueMCPCommentTwo") {
		t.Fatalf("doc_read page_range 1 = %q", pageOne)
	}

	commentRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": pdfNode.ID, "block_ids": []any{"pdf_comment_ann-2"}})
	commentContent := commentRead["content"].(string)
	if !strings.Contains(commentContent, "uniqueMCPCommentTwo") || strings.Contains(commentContent, "uniqueMCPPdfPageOne") || strings.Contains(commentContent, "uniqueMCPCommentOne") {
		t.Fatalf("doc_read block_ids comment = %q", commentContent)
	}

	// Scanned/image-only PDF: no page blocks, notice included in doc_read/tree.
	scanRec, err := f.vault.StoreBlobObject(f.ctx, "scan.pdf", "application/pdf", []byte("%PDF-1.4\nscan body\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject(scan): %v", err)
	}
	scanNode, err := f.app.CreateNode(f.ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Scanned PDF uniqueScanPDFTitle",
		Tags:    []string{"scan-tag"},
		Payload: &vault.ObjectRef{
			ObjectID: scanRec.SHA256,
			Filename: "scan.pdf",
			MimeType: "application/pdf",
			ByteSize: scanRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(scan): %v", err)
	}
	if err := f.app.WaitIndexing(f.ctx); err != nil {
		t.Fatalf("WaitIndexing(scan): %v", err)
	}
	scanRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": scanNode.ID})
	if scanRead["no_text_layer"] != true || scanRead["page_count"].(float64) != 2 {
		t.Fatalf("doc_read scanned metadata = %v", scanRead)
	}
	notice, _ := scanRead["notice"].(string)
	if !strings.Contains(strings.ToLower(notice), "ocr") || !strings.Contains(strings.ToLower(notice), "text layer") {
		t.Fatalf("doc_read scanned notice not clear: %q", notice)
	}
	if strings.TrimSpace(scanRead["content"].(string)) != "" {
		t.Fatalf("scanned PDF doc_read content = %q, want empty", scanRead["content"])
	}
	blocks, _ := scanRead["blocks"].([]any)
	if len(blocks) != 0 {
		t.Fatalf("scanned PDF doc_read blocks = %v, want []", blocks)
	}
	tree := f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	scanTree := findTreeNode(t, tree, scanNode.ID)
	if scanTree == nil || scanTree["no_text_layer"] != true {
		t.Fatalf("scanned PDF tree metadata = %v", scanTree)
	}
}
