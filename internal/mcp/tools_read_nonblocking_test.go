package mcp_test

import (
	"context"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/mcp"
	"github.com/jacktea/guta/internal/vault"
)

func TestVaultListTreeDoesNotBlockOnPendingExtraction(t *testing.T) {
	f := newMCPFixture(t)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)

	if err := f.vault.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(ctx context.Context, in vault.ContentExtractionInput) (vault.ExtractedContent, error) {
		if in.Node == nil || in.Node.Payload == nil || in.Node.Payload.Filename != "slow-dropped.pdf" {
			return vault.ExtractedContent{}, nil
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return vault.ExtractedContent{}, ctx.Err()
		}
		return vault.ExtractedContent{
			Blocks: []vault.ExtractedBlock{{BlockID: "page_1", TopLevelBlockID: "page_1", BlockType: "page", Text: "slow extracted page"}},
		}, nil
	})); err != nil {
		t.Fatalf("RegisterContentExtractor: %v", err)
	}

	rec, err := f.vault.StoreBlobObject(f.ctx, "slow-dropped.pdf", "application/pdf", []byte("%PDF-1.4 slow"))
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	node, err := f.app.CreateNode(f.ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Slow Dropped PDF",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256, Filename: "slow-dropped.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("slow extractor did not start")
	}

	start := time.Now()
	tree := f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("vault_list_tree blocked on pending extraction for %v", elapsed)
	}
	entry := findTreeNode(t, tree, node.ID)
	if entry == nil || entry["doc_type"] != "file" || entry["mime_type"] != "application/pdf" {
		t.Fatalf("list_tree slow node = %v", entry)
	}
	if anchors, ok := entry["anchors"].([]any); !ok || len(anchors) != 0 {
		t.Fatalf("pending node anchors = %v, want empty indexed list", entry["anchors"])
	}

	// Once extraction completes, later listings expose the new anchor.
	release <- struct{}{}
	if err := f.app.WaitIndexing(f.ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	tree = f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	entry = findTreeNode(t, tree, node.ID)
	if entry == nil || !containsString(entry["anchors"], "page_1") {
		t.Fatalf("list_tree missing completed anchor: %v", entry)
	}
}
