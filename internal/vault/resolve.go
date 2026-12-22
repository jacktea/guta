package vault

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ResolvedNodeInput carries the merged outer metadata and body persisted when
// resolving a sync conflict. Kdoc nil keeps the current body for KDoc documents;
// Blob nil keeps the current blob for non-KDoc documents; AnnotationsAssetID
// nil keeps the current PDF annotations sidecar reference.
type ResolvedNodeInput struct {
	Title              string
	ParentID           *string
	SortOrder          int64
	Tags               []string
	DeletedAt          *time.Time
	DeletedBatchID     *string
	Kdoc               map[string]any
	Blob               *NodeBlob
	AnnotationsAssetID *string
	PreviewSVGAssetID  *string
	PreviewPNGAssetID  *string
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
		if in.Kdoc != nil || in.Blob != nil {
			return nil, ErrFolderHasContent
		}
		node.Kdoc = nil
		node.ContentHash = ""
	case NodeKindDocument:
		switch node.EffectiveDocType() {
		case DocTypeKDoc:
			if in.Blob != nil {
				return nil, fmt.Errorf("%w: kdoc document %s cannot have blob", ErrInvalidDocument, node.ID)
			}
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
		case DocTypeMarkdown, DocTypeDrawing, DocTypeFile:
			if in.Kdoc != nil {
				return nil, fmt.Errorf("%w: %s document %s must have null kdoc", ErrInvalidDocument, node.EffectiveDocType(), node.ID)
			}
			blob := in.Blob
			if blob == nil {
				blob = node.Blob
			}
			normalizedBlob, berr := cloneAndNormalizeBlob(blob, false)
			if berr != nil {
				return nil, berr
			}
			if err := applyOptionalAssetID(&node.AnnotationsAssetID, in.AnnotationsAssetID); err != nil {
				return nil, err
			}
			if err := applyOptionalAssetID(&node.PreviewSVGAssetID, in.PreviewSVGAssetID); err != nil {
				return nil, err
			}
			if err := applyOptionalAssetID(&node.PreviewPNGAssetID, in.PreviewPNGAssetID); err != nil {
				return nil, err
			}
			node.Kdoc = nil
			node.Blob = normalizedBlob
			node.ContentHash = BlobContentHash(normalizedBlob.AssetID)
		default:
			return nil, fmt.Errorf("%w: %q", ErrInvalidDocType, node.EffectiveDocType())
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
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

// applyOptionalAssetID validates and assigns an optional asset reference when
// the resolved input carries an explicit value (nil keeps the current one).
func applyOptionalAssetID(dst *string, incoming *string) error {
	if incoming == nil {
		return nil
	}
	id, err := normalizeOptionalAssetID(*incoming, false)
	if err != nil {
		return err
	}
	*dst = id
	return nil
}

// ErrConflictNodeMissing can be returned by app helpers when a conflict target is gone.
var ErrConflictNodeMissing = errors.New("vault: conflict node missing")
