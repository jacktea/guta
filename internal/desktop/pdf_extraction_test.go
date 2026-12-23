package desktop_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
)

func TestDesktopLazyAssetFetchSchedulesDeferredPDFExtraction(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	var calls atomic.Int32
	state.App().SetPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		calls.Add(1)
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{{Page: 1, Text: "下载后中文抽取 uniqueLazyAfterFetch"}}}, nil
	}))
	v := state.App().ActiveVault()
	body := []byte("%PDF-1.4\nlazy remote pdf\n%%EOF\n")
	sha := vault.SumSHA256Hex(body)
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Lazy PDF",
		Payload: &vault.ObjectRef{
			ObjectID: sha,
			Filename: "lazy.pdf",
			MimeType: "application/pdf",
			ByteSize: int64(len(body)),
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing(remote-only): %v", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("remote-only PDF extraction ran early: calls=%d", got)
	}
	if v.HasLocalObject(ctx, sha) {
		t.Fatalf("remote-only PDF object was downloaded/extracted prematurely")
	}

	state.SetAssetFetcher(func(fctx context.Context, nodeID, assetID string, progress func(int64, int64)) error {
		if nodeID != node.ID || assetID != sha {
			t.Fatalf("fetch args = %s %s", nodeID, assetID)
		}
		progress(16, int64(len(body)))
		if _, err := v.StoreBlobObject(fctx, "lazy.pdf", "application/pdf", body); err != nil {
			return err
		}
		progress(int64(len(body)), int64(len(body)))
		return nil
	})
	bridge := desktop.NewHostBridge(state, "sample")
	if _, err := bridge.FetchNodeAsset(ctx, node.ID); err != nil {
		t.Fatalf("FetchNodeAsset: %v", err)
	}
	eventually(t, 3*time.Second, "deferred PDF extraction after lazy fetch", func() bool {
		if calls.Load() != 1 {
			return false
		}
		_ = state.App().WaitIndexing(ctx)
		resp, err := state.App().Search(ctx, vault.SearchRequest{Query: "uniqueLazyAfterFetch"})
		if err != nil {
			return false
		}
		for _, hit := range resp.Results {
			if hit.DocID == node.ID && hit.BlockID == "page_1" {
				return true
			}
		}
		return false
	})
}

func TestDesktopPDFSearchCommentHitJumpsToPageAnchor(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &anchorFakeRuntime{}
	state.SetPluginRuntime(rt)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	state.App().SetPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{
			{Page: 1, Text: "page one"},
			{Page: 2, Text: "page two"},
		}}, nil
	}))
	v := state.App().ActiveVault()
	annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{
  "version": "1.0",
  "annotations": [
    { "id": "ann-1", "pageIndex": 1, "type": "text", "metadata": { "createdAt": 1, "content": "第二页批注 uniqueJumpComment" } }
  ]
}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(annotations): %v", err)
	}
	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\npaper\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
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
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	resp, err := state.App().Search(ctx, vault.SearchRequest{Query: "uniqueJumpComment"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	var hit *vault.SearchResult
	for i := range resp.Results {
		if resp.Results[i].DocID == node.ID && resp.Results[i].BlockID == "pdf_comment_ann-1" {
			hit = &resp.Results[i]
		}
	}
	if hit == nil || hit.Anchor != "page_2" {
		t.Fatalf("comment hit = %+v (all=%v)", hit, resp.Results)
	}
	if err := state.OpenSearchResult(ctx, *hit); err != nil {
		t.Fatalf("OpenSearchResult: %v", err)
	}
	if rt.current.DocID != node.ID || rt.current.Anchor != "page_2" || rt.current.DocType != "file" {
		t.Fatalf("applied payload = %+v", rt.current)
	}
	if len(rt.anchors) != 1 || rt.anchors[0] != "page_2" {
		t.Fatalf("scroll anchors = %v, want [page_2]", rt.anchors)
	}

	// Direct OpenDocumentAt with a pdf_comment_<id> block id also resolves to
	// the owning page anchor.
	if _, err := state.OpenDocumentAt(ctx, node.ID, "pdf_comment_ann-1", 0); err != nil {
		t.Fatalf("OpenDocumentAt(comment): %v", err)
	}
	if rt.current.Anchor != "page_2" {
		t.Fatalf("OpenDocumentAt(comment) payload anchor = %q, want page_2", rt.current.Anchor)
	}
}

func TestDesktopActiveDocumentCarriesNoTextLayerNotice(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	state.App().SetPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{{Page: 1, Text: ""}}}, nil
	}))
	v := state.App().ActiveVault()
	rec, err := v.StoreBlobObject(ctx, "scan.pdf", "application/pdf", []byte("%PDF-1.4\nscan\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	node, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Scanned PDF",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: "scan.pdf",
			MimeType: "application/pdf",
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	if _, err := state.OpenTab(ctx, node.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	doc, err := state.GetActiveDocument(ctx)
	if err != nil {
		t.Fatalf("GetActiveDocument: %v", err)
	}
	if !doc.NoTextLayer || !strings.Contains(strings.ToLower(doc.ExtractionNotice), "ocr") || !strings.Contains(strings.ToLower(doc.ExtractionNotice), "text layer") {
		t.Fatalf("active document no-text-layer metadata = no_text_layer=%v notice=%q", doc.NoTextLayer, doc.ExtractionNotice)
	}
}
