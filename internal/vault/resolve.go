package vault

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ResolvedNodeInput carries the merged outer metadata, payload, sidecars, and
// node-level meta persisted when resolving a sync conflict.
// Nil Payload, Sidecars, or Meta keeps the current value on the node.
type ResolvedNodeInput struct {
	Title          string
	ParentID       *string
	SortOrder      int64
	Tags           []string
	DeletedAt      *time.Time
	DeletedBatchID *string
	Payload        *ObjectRef
	Sidecars       map[string]ObjectRef
	Meta           map[string]any
}

// ApplyResolvedNode atomically persists a merged node envelope with rev
// incremented, recomputed content_hash/file_sha256 and local_dirty=true.
func (v *Vault) ApplyResolvedNode(ctx context.Context, id string, in ResolvedNodeInput) (*Node, error) {
	if !IsValidNodeID(id) {
		return nil, ErrInvalidID
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, ErrInvalidTitle
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	node, err := v.readNodeFileLocked(id)
	if err != nil {
		return nil, err
	}

	var parentCopy *string
	if in.ParentID != nil {
		pid := strings.TrimSpace(*in.ParentID)
		if pid != "" {
			if !IsValidNodeID(pid) {
				return nil, ErrInvalidID
			}
			if pid == id {
				return nil, ErrCycle
			}
			p := pid
			parentCopy = &p
		}
	}

	switch node.Kind {
	case NodeKindFolder:
		if in.Payload != nil || len(in.Sidecars) > 0 || in.Meta != nil {
			return nil, ErrFolderHasContent
		}
		node.ContentHash = ""
	case NodeKindDocument:
		if in.Payload != nil {
			node.Payload = in.Payload
		}
		if in.Sidecars != nil {
			node.Sidecars = in.Sidecars
		}
		if in.Meta != nil {
			node.Meta = in.Meta
		}
		if err := normalizeNodePayload(node); err != nil {
			return nil, err
		}
	default:
		return nil, ErrInvalidKind
	}

	tags := make([]string, 0, len(in.Tags))
	tags = append(tags, in.Tags...)

	node.Title = title
	node.ParentID = parentCopy
	node.SortOrder = in.SortOrder
	node.Tags = tags
	if in.DeletedAt != nil {
		t := in.DeletedAt.UTC()
		node.DeletedAt = &t
		if in.DeletedBatchID != nil {
			b := *in.DeletedBatchID
			node.DeletedBatchID = &b
		} else {
			node.DeletedBatchID = nil
		}
	} else {
		node.DeletedAt = nil
		node.DeletedBatchID = nil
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

// ErrConflictNodeMissing can be returned by app helpers when a conflict target is gone.
var ErrConflictNodeMissing = errors.New("vault: conflict node missing")
