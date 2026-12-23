package vault

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// ReplaceObjectFromReader streams new content into a fresh Object and swaps
// the primary Payload pointer of an existing non-KDoc document node.
// The node Revision is incremented, content_hash updated, the full-text index
// rescheduled and local sync state marked dirty.
func (v *Vault) ReplaceObjectFromReader(ctx context.Context, id, filename, mediaTypeHint string, r io.Reader) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if !IsValidNodeID(id) {
		return nil, ErrInvalidID
	}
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
	if pre.EffectiveDocType() == DocTypeKDoc || pre.Payload == nil {
		return nil, NewCapabilityUnsupportedError(pre.EffectiveDocType(), "replace_object")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = pre.Payload.Filename
	}
	if strings.TrimSpace(mediaTypeHint) == "" &&
		strings.EqualFold(filepath.Ext(filename), filepath.Ext(pre.Payload.Filename)) {
		mediaTypeHint = pre.Payload.MimeType
	}
	rec, err := v.StoreBlobObjectFromReader(ctx, filename, mediaTypeHint, r)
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
	if active.EffectiveDocType() == DocTypeKDoc || active.Payload == nil {
		return nil, NewCapabilityUnsupportedError(active.EffectiveDocType(), "replace_object")
	}
	active.Payload = &ObjectRef{
		ObjectID: rec.SHA256,
		Filename: filename,
		MimeType: rec.MediaType,
		ByteSize: rec.ByteSize,
	}
	active.ContentHash = ObjectContentHash(rec.SHA256)
	bumpNode(active, v.now())
	v.attachObjectReader(active)
	if err := v.writeNodeLocked(ctx, active); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, active); err != nil {
		return nil, err
	}
	return active, nil
}

// ConvertNodeToKDoc converts an existing non-KDoc document node in place into
// a KDoc node, externalizing the canonical JSON body into objects/ and
// incrementing the node revision. Old payload/sidecar objects become eligible for GC.
func (v *Vault) ConvertNodeToKDoc(ctx context.Context, id string, body map[string]any) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if !IsValidNodeID(id) {
		return nil, ErrInvalidID
	}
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
	if pre.EffectiveDocType() == DocTypeKDoc || pre.Payload == nil {
		return nil, NewCapabilityUnsupportedError(pre.EffectiveDocType(), "convert_to_kdoc")
	}
	ref, err := v.StoreKDocPayload(ctx, body)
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
	if node.EffectiveDocType() == DocTypeKDoc || node.Payload == nil {
		return nil, NewCapabilityUnsupportedError(node.EffectiveDocType(), "convert_to_kdoc")
	}
	node.DocType = DocTypeKDoc
	node.Payload = ref
	node.ContentHash = ObjectContentHash(ref.ObjectID)
	node.Sidecars = nil
	node.Meta = nil
	bumpNode(node, v.now())
	v.attachObjectReader(node)
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}
