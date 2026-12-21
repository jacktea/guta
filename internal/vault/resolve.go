package vault

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ResolvedNodeInput carries the merged outer metadata and body persisted when
// resolving a sync conflict. Kdoc nil keeps the current body for documents.
type ResolvedNodeInput struct {
	Title          string
	ParentID       *string
	SortOrder      int64
	Tags           []string
	DeletedAt      *time.Time
	DeletedBatchID *string
	Kdoc           map[string]any
}

// ApplyResolvedNode atomically persists a merged node envelope with rev
// incremented, recomputed content_hash/file_sha256 and local_dirty=true. The
// incoming KDoc for a document must pass the formal KDoc V1 validator; invalid
// input is rejected without touching disk.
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
		if in.Kdoc != nil {
			return nil, ErrFolderHasContent
		}
		node.Kdoc = nil
		node.ContentHash = ""
	case NodeKindDocument:
		doc := in.Kdoc
		if doc == nil {
			doc = node.Kdoc
		}
		if doc == nil {
			doc = EmptyDocument()
		}
		normalized, nerr := NormalizeKDoc(doc)
		if nerr != nil {
			return nil, nerr
		}
		if verr := ValidateKDoc(normalized); verr != nil {
			return nil, verr
		}
		hash, herr := ContentHash(normalized)
		if herr != nil {
			return nil, herr
		}
		node.Kdoc = normalized
		node.ContentHash = hash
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
