package vault

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// CreateMarkdownNodeInput describes a native Markdown document node whose raw
// UTF-8 source is stored as a content-addressed blob asset.
type CreateMarkdownNodeInput struct {
	ID        string
	Title     string
	ParentID  *string
	SortOrder *int64
	Tags      []string
	Filename  string
	Content   []byte
}

func markdownFilename(title, explicit string) string {
	name := strings.TrimSpace(explicit)
	if name == "" {
		name = strings.TrimSpace(title)
	}
	if name == "" {
		name = "untitled"
	}
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".md" && ext != ".markdown" {
		name += ".md"
	}
	return name
}

func (v *Vault) storeMarkdownBlob(ctx context.Context, filename string, content []byte) (*AssetRecord, error) {
	if len(content) == 0 {
		maxBytes := v.MaxAssetBytes()
		if maxBytes < 0 {
			return nil, fmt.Errorf("%w: size 0 exceeds %d bytes", ErrInvalidAsset, maxBytes)
		}
		ext, mediaType := resolveBlobAssetMeta(filename, "text/markdown", nil)
		return v.commitAssetBytes(ctx, ext, mediaType, content)
	}
	return v.StoreBlobAsset(ctx, filename, "text/markdown", content)
}

// CreateMarkdownNode stores raw Markdown bytes as an Asset and creates a
// first-class markdown Node envelope pointing at it.
func (v *Vault) CreateMarkdownNode(ctx context.Context, in CreateMarkdownNodeInput) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, ErrInvalidTitle
	}
	filename := markdownFilename(in.Title, in.Filename)
	rec, err := v.storeMarkdownBlob(ctx, filename, in.Content)
	if err != nil {
		return nil, err
	}
	return v.CreateNode(ctx, CreateNodeInput{
		ID:        in.ID,
		Kind:      NodeKindDocument,
		DocType:   DocTypeMarkdown,
		Title:     in.Title,
		ParentID:  in.ParentID,
		SortOrder: in.SortOrder,
		Tags:      in.Tags,
		Blob: &NodeBlob{
			AssetID:  rec.SHA256,
			Filename: filename,
			MimeType: "text/markdown",
			ByteSize: rec.ByteSize,
		},
	})
}

// UpdateMarkdownTextIfRev replaces a native Markdown node's raw text blob with
// optimistic base_rev locking. The node revision increments and the derived
// index is rebuilt asynchronously.
func (v *Vault) UpdateMarkdownTextIfRev(ctx context.Context, id string, expectedRev int64, text string) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if expectedRev <= 0 {
		return nil, fmt.Errorf("vault: expected_rev must be positive")
	}
	// Preflight outside the write lock so content-addressing happens without
	// blocking other readers, while still failing fast on stale revs.
	node, err := v.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	if node.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() != DocTypeMarkdown {
		return nil, NewCapabilityUnsupportedError(node.EffectiveDocType(), "text_update")
	}
	if node.Rev != expectedRev {
		return nil, &RevisionConflictError{NodeID: node.ID, ExpectedRev: expectedRev, ActualRev: node.Rev}
	}
	filename := "notes.md"
	if node.Blob != nil && strings.TrimSpace(node.Blob.Filename) != "" {
		filename = node.Blob.Filename
	}
	rec, err := v.storeMarkdownBlob(ctx, filename, []byte(text))
	if err != nil {
		return nil, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	active, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if active.Kind != NodeKindDocument || active.EffectiveDocType() != DocTypeMarkdown {
		return nil, NewCapabilityUnsupportedError(active.EffectiveDocType(), "text_update")
	}
	if active.Rev != expectedRev {
		return nil, &RevisionConflictError{NodeID: active.ID, ExpectedRev: expectedRev, ActualRev: active.Rev}
	}
	active.Blob = &NodeBlob{
		AssetID:  rec.SHA256,
		Filename: filename,
		MimeType: "text/markdown",
		ByteSize: rec.ByteSize,
	}
	active.ContentHash = BlobContentHash(rec.SHA256)
	bumpNode(active, v.now())
	v.attachAssetReader(active)
	if err := v.writeNodeLocked(ctx, active); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, active); err != nil {
		return nil, err
	}
	return active, nil
}
