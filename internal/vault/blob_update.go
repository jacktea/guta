package vault

import (
	"context"
	"fmt"
)

// BlobDocumentUpdate describes payload mutations for non-KDoc document nodes
// (markdown, drawing, file). Zero-valued fields leave the corresponding
// envelope field untouched.
type BlobDocumentUpdate struct {
	Blob               *NodeBlob
	AnnotationsAssetID string
	PreviewSVGAssetID  string
	PreviewPNGAssetID  string
	WidthPx            *int
	HeightPx           *int
}

// UpdateBlobDocument updates a non-KDoc document envelope's blob, preview, or
// annotations references, bumps its Revision, persists the envelope atomically,
// and refreshes the local index and sync state.
func (v *Vault) UpdateBlobDocument(ctx context.Context, id string, update BlobDocumentUpdate) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() == DocTypeKDoc {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDocType, node.EffectiveDocType())
	}
	if update.Blob != nil {
		node.Blob = update.Blob
	}
	if update.AnnotationsAssetID != "" {
		node.AnnotationsAssetID = update.AnnotationsAssetID
	}
	if update.PreviewSVGAssetID != "" {
		node.PreviewSVGAssetID = update.PreviewSVGAssetID
	}
	if update.PreviewPNGAssetID != "" {
		node.PreviewPNGAssetID = update.PreviewPNGAssetID
	}
	if update.WidthPx != nil {
		node.WidthPx = *update.WidthPx
	}
	if update.HeightPx != nil {
		node.HeightPx = *update.HeightPx
	}
	if err := normalizeNodePayload(node); err != nil {
		return nil, err
	}
	if err := validateNodePayload(node); err != nil {
		return nil, err
	}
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
