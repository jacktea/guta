package vault

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrRevisionConflict indicates an optimistic-lock write used a stale rev.
var ErrRevisionConflict = errors.New("vault: revision conflict")

// RevisionConflictError carries both the expected and current rev for a failed
// optimistic-lock update. It unwraps to ErrRevisionConflict.
type RevisionConflictError struct {
	NodeID      string
	ExpectedRev int64
	ActualRev   int64
}

func (e *RevisionConflictError) Error() string {
	if e == nil {
		return ErrRevisionConflict.Error()
	}
	return fmt.Sprintf("vault: node %s rev conflict (expected %d, actual %d)", e.NodeID, e.ExpectedRev, e.ActualRev)
}

func (e *RevisionConflictError) Unwrap() error { return ErrRevisionConflict }

// MetaUpdate describes a partial metadata change to a node envelope. Fields
// left nil are unchanged; ParentIDSet distinguishes "leave parent alone" from
// "move to root (ParentID == nil)".
type MetaUpdate struct {
	Title       *string
	ParentIDSet bool
	ParentID    *string
	SortOrder   *int64
	Tags        *[]string
}

// Empty reports whether the update contains no metadata fields.
func (u MetaUpdate) Empty() bool {
	return u.Title == nil && !u.ParentIDSet && u.SortOrder == nil && u.Tags == nil
}

func (v *Vault) validateMetaUpdateLocked(node *Node, u MetaUpdate) error {
	if u.Title != nil {
		if strings.TrimSpace(*u.Title) == "" {
			return ErrInvalidTitle
		}
	}
	if !u.ParentIDSet || u.ParentID == nil {
		return nil
	}
	pid := strings.TrimSpace(*u.ParentID)
	if !IsValidNodeID(pid) {
		return ErrParentNotFound
	}
	if pid == node.ID {
		return ErrCycle
	}
	parent, err := v.readNodeFileLocked(pid)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidID) {
			return ErrParentNotFound
		}
		return err
	}
	if parent.IsDeleted() {
		return ErrParentDeleted
	}
	seen := map[string]bool{}
	cur := parent
	for cur != nil {
		if cur.ID == node.ID {
			return ErrCycle
		}
		if seen[cur.ID] {
			break
		}
		seen[cur.ID] = true
		if cur.ParentID == nil {
			break
		}
		next, err := v.readNodeFileLocked(*cur.ParentID)
		if err != nil {
			break
		}
		cur = next
	}
	return nil
}

// ValidateNodeMetaUpdate checks whether a metadata update is valid for an
// active node without mutating the vault. It is used when staging a proposal.
func (v *Vault) ValidateNodeMetaUpdate(ctx context.Context, id string, u MetaUpdate) error {
	_ = ctx
	v.mu.RLock()
	defer v.mu.RUnlock()
	node, err := v.loadActiveNodeLocked(strings.TrimSpace(id))
	if err != nil {
		return err
	}
	return v.validateMetaUpdateLocked(node, u)
}

// UpdateNodeMeta applies a partial metadata update in a single rev bump.
// expectedRev, when non-nil, enforces optimistic locking.
func (v *Vault) UpdateNodeMeta(ctx context.Context, id string, expectedRev *int64, u MetaUpdate) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if expectedRev != nil && node.Rev != *expectedRev {
		return nil, &RevisionConflictError{NodeID: node.ID, ExpectedRev: *expectedRev, ActualRev: node.Rev}
	}
	if err := v.validateMetaUpdateLocked(node, u); err != nil {
		return nil, err
	}
	if u.Title != nil {
		node.Title = strings.TrimSpace(*u.Title)
	}
	if u.ParentIDSet {
		if u.ParentID == nil {
			node.ParentID = nil
		} else {
			pid := strings.TrimSpace(*u.ParentID)
			p := pid
			node.ParentID = &p
		}
	}
	if u.SortOrder != nil {
		node.SortOrder = *u.SortOrder
	}
	if u.Tags != nil {
		next := make([]string, 0, len(*u.Tags))
		next = append(next, (*u.Tags)...)
		node.Tags = next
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

// UpdateDocumentIfRev replaces a KDoc document payload only when its current
// rev matches expectedRev, returning *RevisionConflictError on mismatch.
func (v *Vault) UpdateDocumentIfRev(ctx context.Context, id string, expectedRev int64, kdoc map[string]any) (*Node, error) {
	id = strings.TrimSpace(id)
	pre, err := v.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	if pre.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	if pre.Rev != expectedRev {
		return nil, &RevisionConflictError{NodeID: pre.ID, ExpectedRev: expectedRev, ActualRev: pre.Rev}
	}
	if pre.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if pre.EffectiveDocType() != DocTypeKDoc {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDocType, pre.EffectiveDocType())
	}
	ref, err := v.StoreKDocPayload(ctx, kdoc)
	if err != nil {
		return nil, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if node.Rev != expectedRev {
		return nil, &RevisionConflictError{NodeID: node.ID, ExpectedRev: expectedRev, ActualRev: node.Rev}
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() != DocTypeKDoc {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDocType, node.EffectiveDocType())
	}
	node.Payload = ref
	node.ContentHash = ObjectContentHash(ref.ObjectID)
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
