package vault

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// DeleteResult reports the cascade soft delete batch.
type DeleteResult struct {
	BatchID   string    `json:"batch_id"`
	DeletedAt time.Time `json:"deleted_at"`
	NodeIDs   []string  `json:"node_ids"`
}

// DeleteNode soft-deletes a node and all non-deleted descendants in one batch,
// assigning the same deleted_at and deleted_batch_id to every affected node.
func (v *Vault) DeleteNode(ctx context.Context, id string) (DeleteResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	target, err := v.readNodeFileLocked(id)
	if err != nil {
		return DeleteResult{}, err
	}
	if target.IsDeleted() {
		return DeleteResult{}, ErrAlreadyDeleted
	}
	now := v.now()
	batchID, err := NewID(now)
	if err != nil {
		return DeleteResult{}, err
	}

	all, err := v.loadAllNodesLocked()
	if err != nil {
		return DeleteResult{}, err
	}
	children := make(map[string][]*Node)
	byID := make(map[string]*Node, len(all))
	for _, n := range all {
		byID[n.ID] = n
		if n.ParentID != nil {
			children[*n.ParentID] = append(children[*n.ParentID], n)
		}
	}
	start := byID[id]
	if start == nil {
		start = target
	}

	var affected []*Node
	visited := make(map[string]bool)
	var walk func(n *Node)
	walk = func(n *Node) {
		if n == nil || visited[n.ID] {
			return
		}
		visited[n.ID] = true
		if !n.IsDeleted() {
			affected = append(affected, n)
		}
		for _, child := range children[n.ID] {
			walk(child)
		}
	}
	walk(start)
	slices.SortFunc(affected, func(a, b *Node) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})

	ids := make([]string, 0, len(affected))
	for _, n := range affected {
		deletedAt := now
		batch := batchID
		n.DeletedAt = &deletedAt
		n.DeletedBatchID = &batch
		bumpNode(n, now)
		if err := v.writeNodeLocked(ctx, n); err != nil {
			return DeleteResult{}, err
		}
		if err := v.syncNodeIndexLocked(ctx, n); err != nil {
			return DeleteResult{}, err
		}
		ids = append(ids, n.ID)
	}
	return DeleteResult{BatchID: batchID, DeletedAt: now, NodeIDs: ids}, nil
}

// RestoreStrategy selects how RestoreNode handles a still-deleted original parent.
type RestoreStrategy string

const (
	// RestoreStrategyAncestorChain restores every deleted ancestor on the chain up to root.
	RestoreStrategyAncestorChain RestoreStrategy = "restore_ancestors"
	// RestoreStrategyRoot reparents the restored node to the vault root (parent_id null).
	RestoreStrategyRoot RestoreStrategy = "attach_to_root"
)

// PurgeResult reports nodes physically removed from disk.
type PurgeResult struct {
	PurgedIDs []string `json:"purged_ids"`
	Count     int      `json:"count"`
}

// ListTrash returns all soft-deleted nodes ordered by deleted_at descending.
func (v *Vault) ListTrash(ctx context.Context) ([]Node, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	all, err := v.loadAllNodesLocked()
	if err != nil {
		return nil, err
	}
	out := make([]Node, 0)
	for _, n := range all {
		if n.IsDeleted() {
			out = append(out, *n)
		}
	}
	slices.SortFunc(out, func(a, b Node) int {
		if !a.DeletedAt.Equal(*b.DeletedAt) {
			if a.DeletedAt.After(*b.DeletedAt) {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out, nil
}

// RestoreNode restores a soft-deleted node from the trash.
// If the original parent is still soft-deleted:
//   - RestoreStrategyAncestorChain restores the deleted ancestor chain as well;
//   - RestoreStrategyRoot reparents the node to the vault root (parent_id null).
//
// If the original parent is active, the node is restored in place regardless of strategy.
// A missing parent also attaches the node to the vault root.
func (v *Vault) RestoreNode(ctx context.Context, id string, strategy RestoreStrategy) (*Node, error) {
	if strategy != RestoreStrategyAncestorChain && strategy != RestoreStrategyRoot {
		return nil, ErrInvalidRestoreStrategy
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	target, err := v.readNodeFileLocked(id)
	if err != nil {
		return nil, err
	}
	if !target.IsDeleted() {
		return nil, ErrNotDeleted
	}
	now := v.now()

	restoreOne := func(n *Node) error {
		n.DeletedAt = nil
		n.DeletedBatchID = nil
		bumpNode(n, now)
		if err := v.writeNodeLocked(ctx, n); err != nil {
			return err
		}
		return v.syncNodeIndexLocked(ctx, n)
	}

	if target.ParentID != nil {
		pid := *target.ParentID
		parent, perr := v.readNodeFileLocked(pid)
		switch {
		case perr != nil && (errors.Is(perr, ErrNotFound) || errors.Is(perr, ErrInvalidID)):
			target.ParentID = nil
		case perr != nil:
			return nil, perr
		case parent.IsDeleted():
			if strategy == RestoreStrategyRoot {
				target.ParentID = nil
			} else {
				ancestors, err := v.collectDeletedAncestorsLocked(pid)
				if err != nil {
					return nil, err
				}
				for _, anc := range ancestors {
					if err := restoreOne(anc); err != nil {
						return nil, err
					}
				}
			}
		}
	}

	if err := restoreOne(target); err != nil {
		return nil, err
	}
	return target, nil
}

func (v *Vault) collectDeletedAncestorsLocked(parentID string) ([]*Node, error) {
	var chain []*Node
	seen := map[string]bool{}
	curID := parentID
	for curID != "" {
		if seen[curID] {
			break
		}
		seen[curID] = true
		node, err := v.readNodeFileLocked(curID)
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidID) {
				break
			}
			return nil, err
		}
		if !node.IsDeleted() {
			break
		}
		chain = append(chain, node)
		if node.ParentID == nil {
			break
		}
		curID = *node.ParentID
	}
	return chain, nil
}

// EmptyTrash physically deletes every soft-deleted node file and its local sync state.
func (v *Vault) EmptyTrash(ctx context.Context) (PurgeResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ids, err := v.deletedTrashIDsLocked(false)
	if err != nil {
		return PurgeResult{}, err
	}
	return v.purgeIDsLocked(ctx, ids)
}

// ListExpiredTrash returns soft-deleted nodes whose retention period has
// elapsed according to the configured clock and retention duration.
func (v *Vault) ListExpiredTrash(ctx context.Context) ([]Node, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	all, err := v.loadAllNodesLocked()
	if err != nil {
		return nil, err
	}
	now := v.now()
	cutoff := now.Add(-v.TrashRetention())
	out := make([]Node, 0)
	for _, n := range all {
		if n.IsDeleted() && !n.DeletedAt.After(cutoff) {
			out = append(out, *n)
		}
	}
	slices.SortFunc(out, func(a, b Node) int {
		if !a.DeletedAt.Equal(*b.DeletedAt) {
			if a.DeletedAt.Before(*b.DeletedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (v *Vault) deletedTrashIDsLocked(expiredOnly bool) ([]string, error) {
	all, err := v.loadAllNodesLocked()
	if err != nil {
		return nil, err
	}
	cutoff := v.now().Add(-v.TrashRetention())
	var ids []string
	for _, n := range all {
		if !n.IsDeleted() {
			continue
		}
		if expiredOnly && n.DeletedAt.After(cutoff) {
			continue
		}
		ids = append(ids, n.ID)
	}
	return ids, nil
}

// PurgeExpiredTrash physically deletes soft-deleted nodes whose retention period
// has elapsed according to the configured clock and retention duration.
func (v *Vault) PurgeExpiredTrash(ctx context.Context) (PurgeResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ids, err := v.deletedTrashIDsLocked(true)
	if err != nil {
		return PurgeResult{}, err
	}
	return v.purgeIDsLocked(ctx, ids)
}

// PurgeNodes physically deletes the given node envelopes, sync state rows and
// index entries. It is used by the app layer after remote physical deletion.
func (v *Vault) PurgeNodes(ctx context.Context, ids []string) (PurgeResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.purgeIDsLocked(ctx, ids)
}

func (v *Vault) purgeIDsLocked(ctx context.Context, ids []string) (PurgeResult, error) {
	slices.Sort(ids)
	purged := make([]string, 0, len(ids))
	for _, id := range ids {
		if err := v.deleteNodeFileLocked(ctx, id); err != nil {
			return PurgeResult{}, err
		}
		purged = append(purged, id)
	}
	return PurgeResult{PurgedIDs: purged, Count: len(purged)}, nil
}
