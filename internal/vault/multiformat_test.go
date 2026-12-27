package vault_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/vault"
)

func newMultiVault(t *testing.T) (*vault.Vault, string) {
	t.Helper()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-multi")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	return v, root
}

func TestMarkdownNodeShardingSearchLinksAndRead(t *testing.T) {
	ctx := context.Background()
	v, _ := newMultiVault(t)

	target, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		Title:   "Target",
		Content: []byte("# Target\n\n## Second Section\ntarget body\n"),
	})
	if err != nil {
		t.Fatalf("CreateMarkdownNode(target): %v", err)
	}
	assetID := strings.Repeat("a", 64)
	sourceContent := "# Intro\n\nAlpha uniqueMarkdownAlpha body.\nSee [Target](kdoc://doc/" + target.ID + "#sec_2)\n![img](kdoc://asset/" + assetID + ")\n\n## Details\n\nBeta uniqueMarkdownBeta details.\n"
	source, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		Title:   "Source",
		Content: []byte(sourceContent),
	})
	if err != nil {
		t.Fatalf("CreateMarkdownNode(source): %v", err)
	}
	if source.DocType != vault.DocTypeMarkdown || source.Payload == nil || source.Payload.MimeType != "text/markdown" {
		t.Fatalf("markdown node envelope = %+v", source)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueMarkdownAlpha"})
	if err != nil {
		t.Fatalf("Search(alpha): %v", err)
	}
	var alphaHit *vault.SearchResult
	for i := range resp.Results {
		if resp.Results[i].DocID == source.ID && resp.Results[i].MatchType == "block" {
			alphaHit = &resp.Results[i]
			break
		}
	}
	if alphaHit == nil {
		t.Fatalf("missing markdown alpha block hit: %+v", resp.Results)
	}
	if alphaHit.BlockID != "sec_1" || alphaHit.Anchor != "sec_1" || alphaHit.TopLevelBlockID != "sec_1" {
		t.Fatalf("markdown block ids = %+v", alphaHit)
	}
	if alphaHit.DocType != "markdown" || alphaHit.MimeType != "text/markdown" || alphaHit.ByteSize <= 0 || !alphaHit.ObjectReady {
		t.Fatalf("markdown hit metadata = %+v", alphaHit)
	}
	if len(alphaHit.Anchors) != 1 || alphaHit.Anchors[0] != "sec_1" {
		t.Fatalf("markdown hit anchors = %+v", alphaHit.Anchors)
	}

	resp, err = v.Search(ctx, vault.SearchRequest{Query: "uniqueMarkdownBeta"})
	if err != nil {
		t.Fatalf("Search(beta): %v", err)
	}
	foundBeta := false
	for _, hit := range resp.Results {
		if hit.DocID == source.ID && hit.BlockID == "sec_2" && hit.HeadingLevel == 2 {
			foundBeta = true
		}
	}
	if !foundBeta {
		t.Fatalf("missing markdown beta sec_2 hit: %+v", resp.Results)
	}

	anchors, err := v.DocumentAnchors(ctx, source.ID)
	if err != nil {
		t.Fatalf("DocumentAnchors: %v", err)
	}
	if len(anchors) != 2 || anchors[0] != "sec_1" || anchors[1] != "sec_2" {
		t.Fatalf("DocumentAnchors = %v, want [sec_1 sec_2]", anchors)
	}

	links, err := v.GetDocumentLinks(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetDocumentLinks(source): %v", err)
	}
	if len(links.Outlinks) != 1 {
		t.Fatalf("markdown outlinks = %+v, want 1", links.Outlinks)
	}
	out := links.Outlinks[0]
	if out.DocID != target.ID || out.BlockID != "sec_2" || out.SourceBlockID != "sec_1" || out.OccurrenceID == "" || out.Title != "Target" {
		t.Fatalf("markdown outlink = %+v", out)
	}
	backlinks, err := v.GetDocumentLinks(ctx, target.ID)
	if err != nil {
		t.Fatalf("GetDocumentLinks(target): %v", err)
	}
	if len(backlinks.Backlinks) != 1 || backlinks.Backlinks[0].DocID != source.ID || !strings.Contains(backlinks.Backlinks[0].Snippet, "Target") {
		t.Fatalf("markdown backlinks = %+v", backlinks.Backlinks)
	}

	_, raw, sections, err := v.ReadMarkdownDocument(ctx, source.ID)
	if err != nil {
		t.Fatalf("ReadMarkdownDocument: %v", err)
	}
	if raw != sourceContent {
		t.Fatalf("raw markdown mismatch: %q", raw)
	}
	if len(sections) != 2 || sections[0].BlockID != "sec_1" || sections[0].Heading != "Intro" ||
		sections[1].BlockID != "sec_2" || sections[1].Level != 2 || sections[1].Heading != "Details" {
		t.Fatalf("markdown sections = %+v", sections)
	}
	if !strings.Contains(sections[0].Text, "uniqueMarkdownAlpha") || strings.Contains(sections[0].Text, "uniqueMarkdownBeta") {
		t.Fatalf("section 1 text = %q", sections[0].Text)
	}

	// Optimistic update replaces blob/rev and re-indexes new sections.
	updated, err := v.UpdateMarkdownTextIfRev(ctx, source.ID, source.Rev, "# Rewritten\n\nGamma uniqueMarkdownGamma\n")
	if err != nil {
		t.Fatalf("UpdateMarkdownTextIfRev: %v", err)
	}
	if updated.Rev != source.Rev+1 {
		t.Fatalf("updated rev = %d, want %d", updated.Rev, source.Rev+1)
	}
	if _, err := v.UpdateMarkdownTextIfRev(ctx, source.ID, source.Rev, "stale"); !errors.Is(err, vault.ErrRevisionConflict) {
		t.Fatalf("stale markdown update err = %v, want ErrRevisionConflict", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing after update: %v", err)
	}
	resp, _ = v.Search(ctx, vault.SearchRequest{Query: "uniqueMarkdownAlpha"})
	for _, hit := range resp.Results {
		if hit.DocID == source.ID && hit.MatchType == "block" {
			t.Fatalf("old markdown term still indexed: %+v", hit)
		}
	}
	resp, _ = v.Search(ctx, vault.SearchRequest{Query: "uniqueMarkdownGamma"})
	foundGamma := false
	for _, hit := range resp.Results {
		if hit.DocID == source.ID && hit.BlockID == "sec_1" {
			foundGamma = true
		}
	}
	if !foundGamma {
		t.Fatalf("new markdown term missing: %+v", resp.Results)
	}
}

func TestDrawingNodeExtractionSearchAndRead(t *testing.T) {
	ctx := context.Background()
	v, _ := newMultiVault(t)

	schema := []byte(`{"v":1,"elements":[{"id":"e1","text":"画板标签 uniqueDrawingLabel"},{"id":"e2","label":"Second label"}]}`)
	rec, err := v.StoreBlobObject(ctx, "diagram.drawing.json", "application/vnd.drawing-board.view+json", schema)
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeDrawing,
		Title:   "Diagram",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256, Filename: "diagram.drawing.json", MimeType: rec.MediaType, ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueDrawingLabel"})
	if err != nil {
		t.Fatalf("Search(drawing): %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.BlockID == "drawing_text" {
			found = true
			if hit.DocType != "drawing" || hit.MimeType != "application/vnd.drawing-board.view+json" || !hit.ObjectReady {
				t.Fatalf("drawing hit metadata = %+v", hit)
			}
		}
	}
	if !found {
		t.Fatalf("drawing search hit missing: %+v", resp.Results)
	}
	_, text, gotSchema, err := v.ReadDrawingDocument(ctx, node.ID, true)
	if err != nil {
		t.Fatalf("ReadDrawingDocument: %v", err)
	}
	if !strings.Contains(text, "uniqueDrawingLabel") || !strings.Contains(text, "Second label") {
		t.Fatalf("drawing extracted text = %q", text)
	}
	if gotSchema == nil || gotSchema["elements"] == nil {
		t.Fatalf("drawing view_schema_json = %+v", gotSchema)
	}
}

func TestFileCustomExtractorSearchAndPartialReads(t *testing.T) {
	ctx := context.Background()
	v, _ := newMultiVault(t)

	_ = v.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(_ context.Context, in vault.ContentExtractionInput) (vault.ExtractedContent, error) {
		if in.Node == nil || in.Node.Payload == nil || in.Node.Payload.MimeType != "application/pdf" {
			return vault.ExtractedContent{}, nil
		}
		return vault.ExtractedContent{
			Blocks: []vault.ExtractedBlock{
				{BlockID: "page_1", TopLevelBlockID: "page_1", BlockType: "page", Text: "page one uniqueFilePage1"},
				{BlockID: "page_2", TopLevelBlockID: "page_2", BlockType: "page", Text: "page two uniqueFilePage2"},
				{BlockID: "page_3", TopLevelBlockID: "page_3", BlockType: "page", Text: "page three uniqueFilePage3"},
				{BlockID: "pdf_comment_c1", TopLevelBlockID: "pdf_comment_c1", BlockType: "pdf_comment", Text: "comment note uniqueComment"},
			},
		}, nil
	}))

	rec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4 fake payload"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Paper",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueFilePage2"})
	if err != nil {
		t.Fatalf("Search(file): %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.BlockID == "page_2" && hit.Anchor == "page_2" && hit.DocType == "file" {
			found = true
		}
	}
	if !found {
		t.Fatalf("file page_2 hit missing: %+v", resp.Results)
	}

	_, blocks, text, err := v.ReadFileDocument(ctx, node.ID, nil, &vault.PageRange{Start: 2, End: 3})
	if err != nil {
		t.Fatalf("ReadFileDocument(page_range): %v", err)
	}
	if len(blocks) != 2 || blocks[0].BlockID != "page_2" || blocks[1].BlockID != "page_3" || blocks[0].Page != 2 {
		t.Fatalf("page_range blocks = %+v", blocks)
	}
	if !strings.Contains(text, "uniqueFilePage2") || !strings.Contains(text, "uniqueFilePage3") || strings.Contains(text, "uniqueFilePage1") {
		t.Fatalf("page_range text = %q", text)
	}

	_, blocks, text, err = v.ReadFileDocument(ctx, node.ID, []string{"page_1"}, nil)
	if err != nil {
		t.Fatalf("ReadFileDocument(block_ids): %v", err)
	}
	if len(blocks) != 1 || blocks[0].BlockID != "page_1" || !strings.Contains(text, "uniqueFilePage1") || strings.Contains(text, "uniqueFilePage2") {
		t.Fatalf("block_ids read = blocks %+v text %q", blocks, text)
	}
}

func TestAsyncIndexQueueDedupesCancelsAndToleratesErrors(t *testing.T) {
	ctx := context.Background()
	v, _ := newMultiVault(t)

	started := make(chan int64, 8)
	cancelled := make(chan int64, 8)
	var calls atomic.Int64
	regErr := v.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(c context.Context, in vault.ContentExtractionInput) (vault.ExtractedContent, error) {
		calls.Add(1)
		rev := in.Node.Rev
		if rev == 1 {
			started <- rev
			<-c.Done()
			cancelled <- rev
			return vault.ExtractedContent{}, c.Err()
		}
		if rev == 2 {
			return vault.ExtractedContent{Blocks: []vault.ExtractedBlock{{BlockID: "sec_1", TopLevelBlockID: "sec_1", BlockType: "section", Text: "latestRevText uniqueRevTwo"}}}, nil
		}
		return vault.ExtractedContent{}, errors.New("boom extractor failure")
	}))
	if regErr != nil {
		t.Fatalf("RegisterContentExtractor: %v", regErr)
	}
	rec, err := v.StoreBlobObject(ctx, "data.bin", "application/octet-stream", []byte("payload"))
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Async File",
		Payload: &vault.ObjectRef{ObjectID: rec.SHA256, Filename: "data.bin", MimeType: "application/octet-stream", ByteSize: rec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode should not block/fail on extractor: %v", err)
	}
	select {
	case rev := <-started:
		if rev != 1 {
			t.Fatalf("started rev = %d, want 1", rev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("extractor never started")
	}
	// Schedule a newer rev; the stale blocking job must be cancelled.
	if _, err := v.RenameNode(ctx, node.ID, "Async File Renamed"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	select {
	case rev := <-cancelled:
		if rev != 1 {
			t.Fatalf("cancelled rev = %d, want 1", rev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("stale extraction was not cancelled")
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueRevTwo"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.BlockID == "sec_1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("latest deduped extraction not indexed: %+v", resp.Results)
	}
	if v.IndexWarning(node.ID) != nil {
		t.Fatalf("unexpected warning after successful latest job: %v", v.IndexWarning(node.ID))
	}

	// Extractor failure records a warning but never blocks open/search.
	failVault, _ := newMultiVault(t)
	if err := failVault.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(context.Context, vault.ContentExtractionInput) (vault.ExtractedContent, error) {
		return vault.ExtractedContent{}, errors.New("extractor exploded")
	})); err != nil {
		t.Fatalf("RegisterContentExtractor(fail): %v", err)
	}
	failRec, err := failVault.StoreBlobObject(ctx, "fail.bin", "application/octet-stream", []byte("fail payload"))
	if err != nil {
		t.Fatalf("StoreBlobObject(fail): %v", err)
	}
	failNode, err := failVault.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Failing File uniqueFailTitle",
		Payload: &vault.ObjectRef{ObjectID: failRec.SHA256, Filename: "fail.bin", MimeType: "application/octet-stream", ByteSize: failRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(fail extractor) returned error: %v", err)
	}
	if got, err := failVault.GetNode(ctx, failNode.ID); err != nil || got == nil {
		t.Fatalf("GetNode after extractor failure = %+v err=%v", got, err)
	}
	if err := failVault.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing(fail): %v", err)
	}
	if failVault.IndexWarning(failNode.ID) == nil {
		t.Fatalf("expected extraction warning to be recorded")
	}
	resp, err = failVault.Search(ctx, vault.SearchRequest{Query: "uniqueFailTitle"})
	if err != nil {
		t.Fatalf("Search after extractor failure: %v", err)
	}
	titleFound := false
	for _, hit := range resp.Results {
		if hit.DocID == failNode.ID {
			titleFound = true
		}
	}
	if !titleFound {
		t.Fatalf("title index lost after extractor failure: %+v", resp.Results)
	}
}
