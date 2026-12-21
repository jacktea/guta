package vault

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// CreateNodeInput describes a new folder or document node.
// For NodeKindDocument, a nil Kdoc creates a minimal valid empty KDoc V1 document.
type CreateNodeInput struct {
	// ID optionally supplies a pre-allocated node ID (used by multi-node
	// imports that must remap cross-document links before writing files).
	ID        string
	Kind      NodeKind
	Title     string
	ParentID  *string
	SortOrder *int64
	Tags      []string
	Kdoc      map[string]any
}

// ListFilter selects nodes for ListNodes.
type ListFilter struct {
	ParentID       *string
	RootOnly       bool
	Tag            string
	IncludeDeleted bool
	OnlyDeleted    bool
}

// CreateNode creates a folder or document node under an optional parent.
// Both folders and documents may be parents (Page-as-Folder).
func (v *Vault) CreateNode(ctx context.Context, in CreateNodeInput) (*Node, error) {
	if in.Kind != NodeKindFolder && in.Kind != NodeKindDocument {
		return nil, ErrInvalidKind
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, ErrInvalidTitle
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	now := v.now()

	var parentID *string
	if in.ParentID != nil {
		pid := *in.ParentID
		parent, err := v.readNodeFileLocked(pid)
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidID) {
				return nil, ErrParentNotFound
			}
			return nil, err
		}
		if parent.IsDeleted() {
			return nil, ErrParentDeleted
		}
		parentCopy := pid
		parentID = &parentCopy
	}

	var (
		kdoc        map[string]any
		contentHash string
	)
	switch in.Kind {
	case NodeKindFolder:
		if in.Kdoc != nil {
			return nil, ErrFolderHasContent
		}
	case NodeKindDocument:
		doc := in.Kdoc
		if doc == nil {
			doc = EmptyDocument()
		}
		normalized, err := NormalizeKDoc(doc)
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
		kdoc = normalized
		contentHash = hash
	}

	sortOrder := int64(0)
	if in.SortOrder != nil {
		sortOrder = *in.SortOrder
	} else {
		next, err := v.nextSortOrderLocked(parentID)
		if err != nil {
			return nil, err
		}
		sortOrder = next
	}

	id := strings.TrimSpace(in.ID)
	if id != "" {
		if !IsValidNodeID(id) {
			return nil, ErrInvalidID
		}
		if _, err := os.Stat(v.nodePath(id)); err == nil {
			return nil, fmt.Errorf("%w: %q", ErrIDConflict, id)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("vault: check node id: %w", err)
		}
	} else {
		var err error
		id, err = v.newUniqueIDLocked(now)
		if err != nil {
			return nil, err
		}
	}

	tags := make([]string, 0, len(in.Tags))
	tags = append(tags, in.Tags...)

	node := &Node{
		ID:          id,
		Kind:        in.Kind,
		Title:       title,
		ParentID:    parentID,
		SortOrder:   sortOrder,
		Tags:        tags,
		Rev:         1,
		CreatedAt:   now,
		UpdatedAt:   now,
		ContentHash: contentHash,
		Kdoc:        kdoc,
	}
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

func (v *Vault) newUniqueIDLocked(now time.Time) (string, error) {
	for i := 0; i < 8; i++ {
		id, err := NewID(now)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(v.nodePath(id)); errors.Is(err, os.ErrNotExist) {
			return id, nil
		} else if err != nil {
			return "", fmt.Errorf("vault: check node id collision: %w", err)
		}
	}
	return "", errors.New("vault: could not allocate unique node id")
}

func (v *Vault) nextSortOrderLocked(parentID *string) (int64, error) {
	nodes, err := v.loadAllNodesLocked()
	if err != nil {
		return 0, err
	}
	var maxOrder int64
	found := false
	for _, n := range nodes {
		if n.IsDeleted() || !sameParent(n.ParentID, parentID) {
			continue
		}
		if !found || n.SortOrder > maxOrder {
			maxOrder = n.SortOrder
			found = true
		}
	}
	if !found {
		return 1000, nil
	}
	return maxOrder + 1000, nil
}

func sameParent(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// GetNode reads one node envelope by stable ID.
func (v *Vault) GetNode(ctx context.Context, id string) (*Node, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.readNodeFileLocked(id)
}

// ListNodes returns node metadata matching filter, sorted by sort_order then creation order.
func (v *Vault) ListNodes(ctx context.Context, filter ListFilter) ([]Node, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	all, err := v.loadAllNodesLocked()
	if err != nil {
		return nil, err
	}
	out := make([]Node, 0, len(all))
	for _, n := range all {
		if filter.OnlyDeleted {
			if !n.IsDeleted() {
				continue
			}
		} else if !filter.IncludeDeleted && n.IsDeleted() {
			continue
		}
		if filter.RootOnly && n.ParentID != nil {
			continue
		}
		if filter.ParentID != nil && (n.ParentID == nil || *n.ParentID != *filter.ParentID) {
			continue
		}
		if filter.Tag != "" && !slices.Contains(n.Tags, filter.Tag) {
			continue
		}
		out = append(out, *n)
	}
	slices.SortFunc(out, func(a, b Node) int {
		if a.SortOrder != b.SortOrder {
			if a.SortOrder < b.SortOrder {
				return -1
			}
			return 1
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			if a.CreatedAt.Before(b.CreatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// ValidateNodeInvariants is a helper for downstream layers and tests that
// verifies the folder/document envelope contract on a node value.
func ValidateNodeInvariants(node *Node) error {
	if node == nil {
		return errors.New("vault: nil node")
	}
	if !IsValidNodeID(node.ID) {
		return fmt.Errorf("%w: %q", ErrInvalidID, node.ID)
	}
	switch node.Kind {
	case NodeKindFolder:
		if node.Kdoc != nil {
			return ErrFolderHasContent
		}
		if node.ContentHash != "" {
			return fmt.Errorf("vault: folder %s must have empty content_hash", node.ID)
		}
	case NodeKindDocument:
		if node.Kdoc == nil {
			return fmt.Errorf("%w: document %s missing kdoc", ErrInvalidDocument, node.ID)
		}
		if err := ValidateKDoc(node.Kdoc); err != nil {
			return err
		}
		hash, err := ContentHash(node.Kdoc)
		if err != nil {
			return err
		}
		if node.ContentHash != hash {
			return fmt.Errorf("vault: document %s content_hash %q does not match kdoc", node.ID, node.ContentHash)
		}
	default:
		return ErrInvalidKind
	}
	return nil
}

func (v *Vault) loadActiveNodeLocked(id string) (*Node, error) {
	node, err := v.readNodeFileLocked(id)
	if err != nil {
		return nil, err
	}
	if node.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	return node, nil
}

func bumpNode(node *Node, now time.Time) {
	node.Rev++
	node.UpdatedAt = now
}

// RenameNode updates only the node title. The node ID, filename, and content_hash stay unchanged.
func (v *Vault) RenameNode(ctx context.Context, id, title string) (*Node, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, ErrInvalidTitle
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	node.Title = title
	bumpNode(node, v.now())
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

// SetSortOrder updates only the node sort_order metadata.
func (v *Vault) SetSortOrder(ctx context.Context, id string, sortOrder int64) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	node.SortOrder = sortOrder
	bumpNode(node, v.now())
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

// SetTags updates only the node tags metadata.
func (v *Vault) SetTags(ctx context.Context, id string, tags []string) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	next := make([]string, 0, len(tags))
	next = append(next, tags...)
	node.Tags = next
	bumpNode(node, v.now())
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

// MoveNode reparents a node to newParentID (nil means vault root).
// Any active folder or document can be a parent; self/descendant cycles and
// deleted/missing parents are rejected.
func (v *Vault) MoveNode(ctx context.Context, id string, newParentID *string) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}

	var parentCopy *string
	if newParentID != nil {
		pid := *newParentID
		if pid == node.ID {
			return nil, ErrCycle
		}
		parent, err := v.readNodeFileLocked(pid)
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidID) {
				return nil, ErrParentNotFound
			}
			return nil, err
		}
		if parent.IsDeleted() {
			return nil, ErrParentDeleted
		}
		// Walk up from the new parent to ensure node is not already an ancestor.
		seen := map[string]bool{}
		cur := parent
		for cur != nil {
			if cur.ID == node.ID {
				return nil, ErrCycle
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
				// Missing/corrupt ancestor breaks the chain; moving is safe as long as node wasn't found.
				break
			}
			cur = next
		}
		p := pid
		parentCopy = &p
	}

	node.ParentID = parentCopy
	bumpNode(node, v.now())
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

// UpdateDocument replaces a document's KDoc body after formal schema validation.
func (v *Vault) UpdateDocument(ctx context.Context, id string, kdoc map[string]any) (*Node, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(id)
	if err != nil {
		return nil, err
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if kdoc == nil {
		kdoc = EmptyDocument()
	}
	normalized, err := NormalizeKDoc(kdoc)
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
	node.Kdoc = normalized
	node.ContentHash = hash
	bumpNode(node, v.now())
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}
