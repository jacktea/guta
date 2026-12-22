package vault

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// ReplaceBlobAssetFromReader streams new content into a fresh Asset and swaps
// the primary Blob pointer of an existing markdown/drawing/file document node.
// The node Revision is incremented, content_hash updated, the full-text index
// rescheduled and local sync state marked dirty.
func (v *Vault) ReplaceBlobAssetFromReader(ctx context.Context, id, filename, mediaTypeHint string, r io.Reader) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if !IsValidNodeID(id) {
		return nil, ErrInvalidID
	}
	// Preflight outside the write lock so streaming content-addressing does not
	// block readers and unsupported nodes fail fast.
	pre, err := v.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	if pre.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	if pre.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if pre.EffectiveDocType() == DocTypeKDoc || pre.Blob == nil {
		return nil, NewCapabilityUnsupportedError(pre.EffectiveDocType(), "replace_blob")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = pre.Blob.Filename
	}
	if strings.TrimSpace(mediaTypeHint) == "" &&
		strings.EqualFold(filepath.Ext(filename), filepath.Ext(pre.Blob.Filename)) {
		mediaTypeHint = pre.Blob.MimeType
	}
	rec, err := v.StoreBlobAssetFromReader(ctx, filename, mediaTypeHint, r)
	if err != nil {
		return nil, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	active, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if active.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if active.EffectiveDocType() == DocTypeKDoc || active.Blob == nil {
		return nil, NewCapabilityUnsupportedError(active.EffectiveDocType(), "replace_blob")
	}
	active.Blob = &NodeBlob{
		AssetID:  rec.SHA256,
		Filename: filename,
		MimeType: rec.MediaType,
		ByteSize: rec.ByteSize,
	}
	active.Kdoc = nil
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

// ConvertBlobNodeToKDoc converts an existing markdown/drawing/file document
// node in place into a KDoc node, validating the new body and incrementing the
// node revision. The old blob asset becomes unreferenced and eligible for GC.
func (v *Vault) ConvertBlobNodeToKDoc(ctx context.Context, id string, body map[string]any) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if !IsValidNodeID(id) {
		return nil, ErrInvalidID
	}
	if body == nil {
		body = EmptyDocument()
	}
	normalized, err := NormalizeKDoc(body)
	if err != nil {
		return nil, err
	}
	if err := ValidateKDoc(normalized); err != nil {
		return nil, err
	}
	hash, err := ContentHash(normalized)
	if err != nil {
		return nil, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() == DocTypeKDoc || node.Blob == nil {
		return nil, NewCapabilityUnsupportedError(node.EffectiveDocType(), "convert_to_kdoc")
	}
	node.DocType = DocTypeKDoc
	node.Kdoc = normalized
	node.Blob = nil
	node.ContentHash = hash
	node.PreviewSVGAssetID = ""
	node.PreviewPNGAssetID = ""
	node.AnnotationsAssetID = ""
	node.WidthPx = 0
	node.HeightPx = 0
	bumpNode(node, v.now())
	v.attachAssetReader(node)
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}
