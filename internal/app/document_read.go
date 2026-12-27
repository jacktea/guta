package app

import (
	"context"

	"github.com/jacktea/guta/internal/vault"
)

// CreateMarkdownDocument stores raw Markdown source as an Object and creates a
// native markdown Node in the active vault.
func (a *App) CreateMarkdownDocument(ctx context.Context, parentID *string, title, filename string, content []byte, tags []string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		Title:    title,
		ParentID: parentID,
		Tags:     tags,
		Filename: filename,
		Content:  content,
	})
}

// WaitIndexing waits for pending asynchronous extraction jobs to finish.
func (a *App) WaitIndexing(ctx context.Context) error {
	v, err := a.requireVault()
	if err != nil {
		return err
	}
	return v.WaitIndexing(ctx)
}

// NodeObjectReady reports whether the node's payload object is locally present.
func (a *App) NodeObjectReady(node *vault.Node) bool {
	v := a.ActiveVault()
	if v == nil {
		return node == nil || node.Payload == nil
	}
	return v.NodeObjectReady(node)
}

// DocumentAnchors returns indexed shard anchors for one node.
func (a *App) DocumentAnchors(ctx context.Context, docID string) ([]string, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.DocumentAnchors(ctx, docID)
}

// DocumentBlocks returns indexed shard rows for one node.
func (a *App) DocumentBlocks(ctx context.Context, docID string) ([]vault.DocumentBlock, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.DocumentBlocks(ctx, docID)
}

// ReadMarkdownDocument returns raw Markdown and sec_<n> section slices.
func (a *App) ReadMarkdownDocument(ctx context.Context, docID string) (*vault.Node, string, []vault.MarkdownSection, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, "", nil, err
	}
	return v.ReadMarkdownDocument(ctx, docID)
}

// ReadDrawingDocument returns extracted drawing text and optional ViewSchema.
func (a *App) ReadDrawingDocument(ctx context.Context, docID string, includeViewSchema bool) (*vault.Node, string, map[string]any, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, "", nil, err
	}
	return v.ReadDrawingDocument(ctx, docID, includeViewSchema)
}

// ReadFileDocument returns indexed shard text with partial block/page filters.
func (a *App) ReadFileDocument(ctx context.Context, docID string, blockIDs []string, pageRange *vault.PageRange) (*vault.Node, []vault.DocumentBlock, string, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, nil, "", err
	}
	return v.ReadFileDocument(ctx, docID, blockIDs, pageRange)
}
