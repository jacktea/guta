package vault_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

func storePDFNode(t *testing.T, v *vault.Vault, title, filename string, tags []string, annotationsObjectID string) (*vault.Node, []byte) {
	t.Helper()
	ctx := context.Background()
	body := []byte("%PDF-1.4\nfake pdf payload " + title + "\n%%EOF\n")
	rec, err := v.StoreBlobObject(ctx, filename, "application/pdf", body)
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	var sidecars map[string]vault.ObjectRef
	if annotationsObjectID != "" {
		sidecars = map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annotationsObjectID, MimeType: "application/json"},
		}
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		Title:    title,
		Tags:     tags,
		Sidecars: sidecars,
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: filename,
			MimeType: "application/pdf",
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}
	return node, body
}

func TestPDFPageExtractionIndexesChinesePagesAndPartialReads(t *testing.T) {
	ctx := context.Background()
	var (
		reqMu  sync.Mutex
		gotReq vault.PDFPageExtractionRequest
	)
	v := newTestVault(t, vault.WithPDFPageExtractor(vault.PDFPageExtractorFunc(func(_ context.Context, req vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		reqMu.Lock()
		gotReq = req
		reqMu.Unlock()
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{
			{Page: 1, Text: "第一页 中文测试 uniquePdfPageOne"},
			{Page: 2, Text: "第二页 中文内容 uniquePdfPageTwo"},
			{Page: 3, Text: "   "},
		}}, nil
	})))
	node, _ := storePDFNode(t, v, "中文 PDF", "中文样本.pdf", []string{"标签"}, "")
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	if warning := v.IndexWarning(node.ID); warning != nil {
		t.Fatalf("unexpected PDF extraction warning: %v", warning)
	}
	reqMu.Lock()
	got := gotReq
	reqMu.Unlock()
	if got.DocID != node.ID || got.ObjectID != node.Payload.ObjectID || got.Filename != "中文样本.pdf" {
		t.Fatalf("extraction request = %+v", got)
	}
	meta, err := v.DocumentExtractionMeta(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentExtractionMeta: %v", err)
	}
	if meta.PageCount != 3 || meta.NoTextLayer {
		t.Fatalf("extraction metadata = %+v, want 3 pages with text", meta)
	}

	search, err := v.Search(ctx, vault.SearchRequest{Query: "uniquePdfPageTwo"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	var hit *vault.SearchResult
	for i := range search.Results {
		if search.Results[i].DocID == node.ID && search.Results[i].BlockID == "page_2" {
			hit = &search.Results[i]
		}
	}
	if hit == nil || hit.Anchor != "page_2" || hit.Page != 2 || hit.BlockType != "page" {
		t.Fatalf("page_2 search hit = %+v (all=%+v)", hit, search.Results)
	}

	_, blocks, text, err := v.ReadFileDocument(ctx, node.ID, nil, &vault.PageRange{Start: 2, End: 3})
	if err != nil {
		t.Fatalf("ReadFileDocument(page_range): %v", err)
	}
	if len(blocks) != 1 || blocks[0].BlockID != "page_2" || blocks[0].Page != 2 {
		t.Fatalf("page_range blocks = %+v", blocks)
	}
	if !strings.Contains(text, "uniquePdfPageTwo") || strings.Contains(text, "uniquePdfPageOne") {
		t.Fatalf("page_range text = %q", text)
	}
	_, blocks, text, err = v.ReadFileDocument(ctx, node.ID, []string{"page_1"}, nil)
	if err != nil {
		t.Fatalf("ReadFileDocument(block_ids): %v", err)
	}
	if len(blocks) != 1 || blocks[0].BlockID != "page_1" || !strings.Contains(text, "第一页 中文测试") || strings.Contains(text, "uniquePdfPageTwo") {
		t.Fatalf("block_ids read = blocks %+v text %q", blocks, text)
	}
}

func TestPDFScannedNoTextLayerDegradesToTitleAndTags(t *testing.T) {
	ctx := context.Background()
	v := newTestVault(t, vault.WithPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{
			{Page: 1, Text: "  \n\t "},
			{Page: 2, Text: ""},
		}}, nil
	})))
	node, _ := storePDFNode(t, v, "扫描件 uniqueScanTitle", "scan.pdf", []string{"扫描标签"}, "")
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	meta, err := v.DocumentExtractionMeta(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentExtractionMeta: %v", err)
	}
	if !meta.NoTextLayer || meta.PageCount != 2 {
		t.Fatalf("scanned metadata = %+v, want no_text_layer=true page_count=2", meta)
	}
	blocks, err := v.DocumentBlocks(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentBlocks: %v", err)
	}
	if len(blocks) != 0 {
		t.Fatalf("scanned PDF indexed page blocks = %+v, want none", blocks)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueScanTitle"})
	if err != nil {
		t.Fatalf("Search(title): %v", err)
	}
	foundTitle := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.MatchType == "title" {
			foundTitle = true
		}
	}
	if !foundTitle {
		t.Fatalf("scanned PDF title hit missing: %+v", resp.Results)
	}
	resp, err = v.Search(ctx, vault.SearchRequest{Query: "扫描标签"})
	if err != nil {
		t.Fatalf("Search(tag): %v", err)
	}
	foundTag := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.MatchType == "title" {
			foundTag = true
		}
	}
	if !foundTag {
		t.Fatalf("scanned PDF tag hit missing: %+v", resp.Results)
	}
	if !strings.Contains(strings.ToLower(vault.PDFNoTextLayerNotice), "ocr") {
		t.Fatalf("no-text-layer notice not clear: %q", vault.PDFNoTextLayerNotice)
	}
}

func TestPDFAnnotationCommentsIndexedAndIncrementallyRefreshed(t *testing.T) {
	ctx := context.Background()
	var extractCalls atomic.Int32
	v := newTestVault(t, vault.WithPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		extractCalls.Add(1)
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{
			{Page: 1, Text: "正文第一页 uniqueBodyOne"},
			{Page: 2, Text: "正文第二页 uniqueBodyTwo"},
		}}, nil
	})))
	annData := []byte(`{
  "version": "1.0",
  "annotations": [
    {
      "id": "ann-1",
      "pageIndex": 0,
      "type": "highlight",
      "metadata": { "createdAt": 1, "updatedAt": 2, "content": "重点批注 uniqueAnnotationText" },
      "commentThread": {
        "id": "thread-ann-1",
        "targetAnnotationId": "ann-1",
        "comments": [
          { "id": "c1", "authorId": "u1", "authorName": "小明", "content": { "text": "评论内容 uniqueCommentText" }, "createdAt": 3 },
          { "id": "c2", "content": { "text": "deleted comment uniqueDeletedComment" }, "status": "deleted", "createdAt": 4 }
        ]
      }
    },
    {
      "id": "ann-2",
      "pageIndex": 1,
      "type": "text",
      "metadata": { "createdAt": 5, "content": "第二页批注 uniqueSecondPageNote" }
    }
  ]
}`)
	annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", annData)
	if err != nil {
		t.Fatalf("StoreBlobObject(annotations): %v", err)
	}
	node, _ := storePDFNode(t, v, "带批注 PDF", "annotated.pdf", nil, annRec.SHA256)
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	if warning := v.IndexWarning(node.ID); warning != nil {
		t.Fatalf("unexpected extraction warning: %v", warning)
	}
	if got := extractCalls.Load(); got != 1 {
		t.Fatalf("page extractor calls = %d, want 1", got)
	}
	blocks, err := v.DocumentBlocks(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentBlocks: %v", err)
	}
	byID := map[string]vault.DocumentBlock{}
	for _, b := range blocks {
		byID[b.BlockID] = b
	}
	if _, ok := byID["page_1"]; !ok {
		t.Fatalf("missing page_1: %+v", blocks)
	}
	if _, ok := byID["page_2"]; !ok {
		t.Fatalf("missing page_2: %+v", blocks)
	}
	comment := byID["pdf_comment_ann-1"]
	if comment.BlockType != "pdf_comment" || comment.Page != 1 || !strings.Contains(comment.Text, "uniqueAnnotationText") || !strings.Contains(comment.Text, "uniqueCommentText") {
		t.Fatalf("ann-1 comment block = %+v", comment)
	}
	if strings.Contains(comment.Text, "uniqueDeletedComment") {
		t.Fatalf("deleted comment should not be indexed: %+v", comment)
	}
	comment2 := byID["pdf_comment_ann-2"]
	if comment2.Page != 2 || !strings.Contains(comment2.Text, "uniqueSecondPageNote") {
		t.Fatalf("ann-2 comment block = %+v", comment2)
	}

	search, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueCommentText"})
	if err != nil {
		t.Fatalf("Search(comment): %v", err)
	}
	var hit *vault.SearchResult
	for i := range search.Results {
		if search.Results[i].DocID == node.ID && search.Results[i].BlockID == "pdf_comment_ann-1" {
			hit = &search.Results[i]
		}
	}
	if hit == nil || hit.Anchor != "page_1" || hit.Page != 1 {
		t.Fatalf("comment search hit = %+v (all=%+v)", hit, search.Results)
	}

	_, readBlocks, text, err := v.ReadFileDocument(ctx, node.ID, nil, &vault.PageRange{Start: 1, End: 1})
	if err != nil {
		t.Fatalf("ReadFileDocument(page_range=1): %v", err)
	}
	if len(readBlocks) != 2 || readBlocks[1].BlockID != "pdf_comment_ann-1" || readBlocks[1].Page != 1 {
		t.Fatalf("page_range 1 blocks = %+v", readBlocks)
	}
	if !strings.Contains(text, "uniqueBodyOne") || !strings.Contains(text, "uniqueCommentText") || strings.Contains(text, "uniqueBodyTwo") {
		t.Fatalf("page_range 1 text = %q", text)
	}
	_, readBlocks, text, err = v.ReadFileDocument(ctx, node.ID, []string{"pdf_comment_ann-1"}, nil)
	if err != nil {
		t.Fatalf("ReadFileDocument(block_ids comment): %v", err)
	}
	if len(readBlocks) != 1 || readBlocks[0].BlockID != "pdf_comment_ann-1" || !strings.Contains(text, "uniqueCommentText") {
		t.Fatalf("comment block_ids read = %+v text=%q", readBlocks, text)
	}

	// Updating only the annotations sidecar refreshes comment shards without
	// re-running PDF page extraction.
	updatedData := []byte(`{
  "version": "1.0",
  "annotations": [
    {
      "id": "ann-1",
      "pageIndex": 0,
      "type": "highlight",
      "metadata": { "createdAt": 1, "updatedAt": 10, "content": "更新后的批注 uniqueUpdatedAnnotation" },
      "commentThread": {
        "id": "thread-ann-1",
        "targetAnnotationId": "ann-1",
        "comments": [
          { "id": "c1", "authorId": "u1", "content": { "text": "新评论 uniqueUpdatedComment" }, "createdAt": 11 }
        ]
      }
    }
  ]
}`)
	updatedRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", updatedData)
	if err != nil {
		t.Fatalf("StoreBlobObject(updated annotations): %v", err)
	}
	if _, err := v.UpdateObjectDocument(ctx, node.ID, vault.ObjectDocumentUpdate{
		SetSidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: updatedRec.SHA256, MimeType: updatedRec.MediaType, ByteSize: updatedRec.ByteSize},
		},
	}); err != nil {
		t.Fatalf("UpdateObjectDocument: %v", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing(update): %v", err)
	}
	if got := extractCalls.Load(); got != 1 {
		t.Fatalf("page extractor re-ran on annotation update: calls=%d", got)
	}
	blocks, err = v.DocumentBlocks(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentBlocks(after update): %v", err)
	}
	byID = map[string]vault.DocumentBlock{}
	for _, b := range blocks {
		byID[b.BlockID] = b
	}
	if _, ok := byID["page_1"]; !ok {
		t.Fatalf("page blocks lost after annotation refresh: %+v", blocks)
	}
	if _, ok := byID["page_2"]; !ok {
		t.Fatalf("page_2 lost after annotation refresh: %+v", blocks)
	}
	if _, ok := byID["pdf_comment_ann-2"]; ok {
		t.Fatalf("removed annotation still indexed: %+v", blocks)
	}
	updatedComment := byID["pdf_comment_ann-1"]
	if !strings.Contains(updatedComment.Text, "uniqueUpdatedAnnotation") || !strings.Contains(updatedComment.Text, "uniqueUpdatedComment") || updatedComment.Page != 1 {
		t.Fatalf("updated comment block = %+v", updatedComment)
	}
	oldSearch, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueCommentText"})
	if err != nil {
		t.Fatalf("Search(old comment): %v", err)
	}
	for _, hit := range oldSearch.Results {
		if hit.DocID == node.ID && strings.HasPrefix(hit.BlockID, "pdf_comment_") {
			t.Fatalf("old comment text still indexed: %+v", hit)
		}
	}
	newSearch, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueUpdatedComment"})
	if err != nil {
		t.Fatalf("Search(new comment): %v", err)
	}
	foundNew := false
	for _, hit := range newSearch.Results {
		if hit.DocID == node.ID && hit.BlockID == "pdf_comment_ann-1" && hit.Anchor == "page_1" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("updated comment hit missing: %+v", newSearch.Results)
	}
}

func TestPDFMalformedAnnotationsSidecarHandledGracefully(t *testing.T) {
	ctx := context.Background()
	v := newTestVault(t, vault.WithPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{{Page: 1, Text: "正文 uniqueMalformedBody"}}}, nil
	})))
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"invalid-json", "{not valid json"},
		{"non-conforming-shape", `{"version":"1.0","annotations":{"bad":true}}`},
		{"missing-fields", `{"annotations":[{"metadata":"oops","commentThread":{"comments":"bad"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(tc.raw))
			if err != nil {
				t.Fatalf("StoreBlobObject: %v", err)
			}
			node := mustCreate(t, v, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Malformed " + tc.name,
				Sidecars: map[string]vault.ObjectRef{
					vault.SidecarAnnotations: {ObjectID: annRec.SHA256, MimeType: "application/json"},
				},
				Payload: &vault.ObjectRef{ObjectID: strings.Repeat("e", 64), Filename: "bad.pdf", MimeType: "application/pdf", ByteSize: 4},
			})
			body := []byte("%PDF-1.4\nbody " + tc.name + "\n")
			pdfRec, err := v.StoreBlobObject(ctx, "bad.pdf", "application/pdf", body)
			if err != nil {
				t.Fatalf("StoreBlobObject(pdf): %v", err)
			}
			if _, err := v.UpdateObjectDocument(ctx, node.ID, vault.ObjectDocumentUpdate{
				Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "bad.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
			}); err != nil {
				t.Fatalf("UpdateObjectDocument(payload): %v", err)
			}
			if err := v.WaitIndexing(ctx); err != nil {
				t.Fatalf("WaitIndexing: %v", err)
			}
			resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueMalformedBody"})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			found := false
			for _, hit := range resp.Results {
				if hit.DocID == node.ID && hit.BlockID == "page_1" {
					found = true
				}
			}
			if !found {
				t.Fatalf("page body lost with malformed annotations: %+v", resp.Results)
			}
		})
	}
}

func TestPDFLazyAssetFetchDefersExtractionUntilLocalAssetAvailable(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	started := make(chan struct{}, 1)
	v := newTestVault(t, vault.WithPDFPageExtractor(vault.PDFPageExtractorFunc(func(context.Context, vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		calls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		return vault.PDFPageExtraction{Pages: []vault.PDFPage{{Page: 1, Text: "下载后抽取 uniqueAfterDownload"}}}, nil
	})))
	body := []byte("%PDF-1.4\nremote only pdf bytes\n")
	sha := vault.SumSHA256Hex(body)
	node := mustCreate(t, v, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Remote PDF",
		Payload: &vault.ObjectRef{
			ObjectID: sha,
			Filename: "remote.pdf",
			MimeType: "application/pdf",
			ByteSize: int64(len(body)),
		},
	})
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("extractor invoked for remote-only PDF: calls=%d", got)
	}
	if v.HasLocalObject(ctx, sha) {
		t.Fatalf("extraction forced/downloaded remote object locally")
	}
	blocks, err := v.DocumentBlocks(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentBlocks: %v", err)
	}
	if len(blocks) != 0 {
		t.Fatalf("remote-only PDF has blocks: %+v", blocks)
	}
	meta, err := v.DocumentExtractionMeta(ctx, node.ID)
	if err != nil {
		t.Fatalf("DocumentExtractionMeta: %v", err)
	}
	if meta.NoTextLayer || meta.PageCount != 0 {
		t.Fatalf("remote-only PDF metadata = %+v, should not be marked no-text-layer", meta)
	}

	rec, err := v.StoreBlobObject(ctx, "remote.pdf", "application/pdf", body)
	if err != nil || rec.SHA256 != sha {
		t.Fatalf("StoreBlobObject(local): rec=%+v err=%v", rec, err)
	}
	v.NotifyObjectAvailable(ctx, sha)
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing(after local asset): %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("extractor calls after local asset = %d, want 1", got)
	}
	select {
	case <-started:
	default:
		t.Fatalf("extractor did not signal start")
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueAfterDownload"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.BlockID == "page_1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("page hit missing after asset available: %+v", resp.Results)
	}
}

func TestIndexQueueTimeoutProtectionAndConcurrencyLimit(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		ctx := context.Background()
		var sawDeadline atomic.Bool
		v := newTestVault(t, vault.WithExtractionTimeout(60*time.Millisecond))
		if err := v.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(c context.Context, in vault.ContentExtractionInput) (vault.ExtractedContent, error) {
			if in.Node == nil || in.Node.Payload == nil || in.Node.Payload.MimeType != "application/pdf" {
				return vault.ExtractedContent{}, nil
			}
			<-c.Done()
			if errors.Is(c.Err(), context.DeadlineExceeded) {
				sawDeadline.Store(true)
			}
			return vault.ExtractedContent{}, c.Err()
		})); err != nil {
			t.Fatalf("RegisterContentExtractor: %v", err)
		}
		rec, err := v.StoreBlobObject(ctx, "slow.pdf", "application/pdf", []byte("%PDF-1.4 slow"))
		if err != nil {
			t.Fatalf("StoreBlobObject: %v", err)
		}
		node := mustCreate(t, v, vault.CreateNodeInput{
			Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Slow PDF",
			Payload: &vault.ObjectRef{ObjectID: rec.SHA256, Filename: "slow.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize},
		})
		start := time.Now()
		if err := v.WaitIndexing(ctx); err != nil {
			t.Fatalf("WaitIndexing: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("timed-out extraction blocked queue for %v", elapsed)
		}
		if !sawDeadline.Load() {
			t.Fatalf("extractor context was not canceled with DeadlineExceeded")
		}
		if v.IndexWarning(node.ID) == nil {
			t.Fatalf("expected timeout warning to be recorded")
		}
		resp, err := v.Search(ctx, vault.SearchRequest{Query: "Slow PDF"})
		if err != nil {
			t.Fatalf("Search after timeout: %v", err)
		}
		foundTitle := false
		for _, hit := range resp.Results {
			if hit.DocID == node.ID {
				foundTitle = true
			}
		}
		if !foundTitle {
			t.Fatalf("title index lost after timeout: %+v", resp.Results)
		}
	})

	t.Run("concurrency-limit", func(t *testing.T) {
		ctx := context.Background()
		v := newTestVault(t)
		release := make(chan struct{})
		started := make(chan struct{}, 8)
		var active, maxActive atomic.Int32
		if err := v.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(c context.Context, in vault.ContentExtractionInput) (vault.ExtractedContent, error) {
			if in.Node == nil || in.Node.Payload == nil || in.Node.Payload.MimeType != "application/x-queue-test" {
				return vault.ExtractedContent{}, nil
			}
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			started <- struct{}{}
			select {
			case <-release:
			case <-c.Done():
			}
			active.Add(-1)
			return vault.ExtractedContent{}, nil
		})); err != nil {
			t.Fatalf("RegisterContentExtractor: %v", err)
		}
		var ids []string
		for i := 0; i < 4; i++ {
			rec, err := v.StoreBlobObject(ctx, "queue.bin", "application/x-queue-test", []byte{byte(i)})
			if err != nil {
				t.Fatalf("StoreBlobObject: %v", err)
			}
			node := mustCreate(t, v, vault.CreateNodeInput{
				Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Queue " + string(rune('A'+i)),
				Payload: &vault.ObjectRef{ObjectID: rec.SHA256, Filename: "queue.bin", MimeType: "application/x-queue-test", ByteSize: rec.ByteSize},
			})
			ids = append(ids, node.ID)
		}
		for i := 0; i < 2; i++ {
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatalf("queued jobs did not start")
			}
		}
		// Wait briefly to make sure no third worker starts beyond the limit.
		select {
		case <-started:
			t.Fatalf("more than 2 extraction workers ran concurrently")
		case <-time.After(80 * time.Millisecond):
		}
		close(release)
		if err := v.WaitIndexing(ctx); err != nil {
			t.Fatalf("WaitIndexing: %v", err)
		}
		if got := maxActive.Load(); got > 2 {
			t.Fatalf("max concurrent extractors = %d, want <= 2", got)
		}
		if len(ids) != 4 {
			t.Fatalf("created nodes = %d", len(ids))
		}
	})
}
