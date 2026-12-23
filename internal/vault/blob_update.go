package vault

import (
	"context"
	"fmt"
)

// ObjectDocumentUpdate describes payload, sidecar, and meta mutations for a
// document node. Nil/empty fields leave the corresponding entries untouched.
type ObjectDocumentUpdate struct {
	Payload        *ObjectRef
	SetSidecars    map[string]ObjectRef
	DeleteSidecars []string
	// Meta, when non-nil, merges keys into node.Meta (set value to nil to delete a key).
	Meta map[string]any
}

// UpdateObjectDocument updates a document envelope's payload, sidecars, or
// meta entries, bumps its Revision, persists the envelope atomically, and
// refreshes the local index and sync state.
func (v *Vault) UpdateObjectDocument(ctx context.Context, id string, update ObjectDocumentUpdate) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() == DocTypeKDoc && update.Payload != nil && update.Payload.MimeType != KDocMimeType {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDocType, node.EffectiveDocType())
	}
	if update.Payload != nil {
		node.Payload = update.Payload
	}
	for _, key := range update.DeleteSidecars {
		node.DeleteSidecar(key)
	}
	for key, ref := range update.SetSidecars {
		node.SetSidecar(key, ref)
	}
	if update.Meta != nil {
		if node.Meta == nil {
			node.Meta = map[string]any{}
		}
		for k, val := range update.Meta {
			if val == nil {
				delete(node.Meta, k)
			} else {
				node.Meta[k] = val
			}
		}
		if len(node.Meta) == 0 {
			node.Meta = nil
		}
	}
	if err := normalizeNodePayload(node); err != nil {
		return nil, err
	}
	if err := validateNodePayload(node); err != nil {
		return nil, err
	}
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
