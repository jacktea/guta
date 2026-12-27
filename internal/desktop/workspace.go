package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

// TreeItem is the flattened native-sidebar tree row model.
type TreeItem struct {
	ID          string         `json:"id"`
	Kind        vault.NodeKind `json:"kind"`
	DocType     string         `json:"doc_type,omitempty"`
	MimeType    string         `json:"mime_type,omitempty"`
	Filename    string         `json:"filename,omitempty"`
	ObjectID    string         `json:"object_id,omitempty"`
	ObjectReady bool           `json:"object_ready,omitempty"`
	Title       string         `json:"title"`
	ParentID    string         `json:"parent_id,omitempty"`
	Depth       int            `json:"depth"`
	SortOrder   int64          `json:"sort_order"`
	Rev         int64          `json:"rev"`
	HasChildren bool           `json:"has_children"`
	HasConflict bool           `json:"has_conflict,omitempty"`
}

// TrashItem is the native trash row model.
type TrashItem struct {
	ID             string         `json:"id"`
	Kind           vault.NodeKind `json:"kind"`
	DocType        string         `json:"doc_type,omitempty"`
	MimeType       string         `json:"mime_type,omitempty"`
	Filename       string         `json:"filename,omitempty"`
	Title          string         `json:"title"`
	ParentID       string         `json:"parent_id,omitempty"`
	ParentTitle    string         `json:"parent_title,omitempty"`
	ParentDeleted  bool           `json:"parent_deleted,omitempty"`
	DeletedAt      time.Time      `json:"deleted_at"`
	ExpiresAt      time.Time      `json:"expires_at,omitempty"`
	Expired        bool           `json:"expired,omitempty"`
	DeletedBatchID string         `json:"deleted_batch_id"`
	Rev            int64          `json:"rev"`
}

// RestorePrompt describes a pending trash restore that may require an explicit
// ancestor-chain vs attach-to-root strategy choice.
type RestorePrompt struct {
	NodeID         string `json:"node_id"`
	NodeTitle      string `json:"node_title"`
	ParentID       string `json:"parent_id,omitempty"`
	ParentTitle    string `json:"parent_title,omitempty"`
	RequiresChoice bool   `json:"requires_choice"`
}

// VaultInfo is the IPC/UI-facing vault identity view.
type VaultInfo struct {
	Path          string `json:"path"`
	VaultID       string `json:"vault_id"`
	SchemaVersion int    `json:"schema_version"`
}

// NodeInfo is the IPC/UI-facing node metadata view (without KDoc body).
type NodeInfo struct {
	ID             string                     `json:"id"`
	Kind           string                     `json:"kind"`
	DocType        string                     `json:"doc_type,omitempty"`
	Title          string                     `json:"title"`
	ParentID       string                     `json:"parent_id,omitempty"`
	SortOrder      int64                      `json:"sort_order"`
	Tags           []string                   `json:"tags"`
	Rev            int64                      `json:"rev"`
	ContentHash    string                     `json:"content_hash"`
	MimeType       string                     `json:"mime_type,omitempty"`
	Filename       string                     `json:"filename,omitempty"`
	ObjectID       string                     `json:"object_id,omitempty"`
	ByteSize       int64                      `json:"byte_size,omitempty"`
	ObjectReady    bool                       `json:"object_ready"`
	Payload        *vault.ObjectRef           `json:"payload,omitempty"`
	Sidecars       map[string]vault.ObjectRef `json:"sidecars,omitempty"`
	Meta           map[string]any             `json:"meta,omitempty"`
	Deleted        bool                       `json:"deleted"`
	DeletedAt      string                     `json:"deleted_at,omitempty"`
	DeletedBatchID string                     `json:"deleted_batch_id,omitempty"`
}

// DeleteInfo is the IPC/UI-facing cascade delete result.
type DeleteInfo struct {
	BatchID   string   `json:"batch_id"`
	DeletedAt string   `json:"deleted_at"`
	NodeIDs   []string `json:"node_ids"`
}

// PurgeInfo is the IPC/UI-facing physical purge result.
type PurgeInfo struct {
	PurgedIDs []string `json:"purged_ids"`
	Count     int      `json:"count"`
}

type vaultSnapshot struct {
	path  string
	id    string
	tree  []TreeItem
	trash []TrashItem
}

// App returns the core application facade owned by this shell state.
func (st *ShellState) App() *app.App { return st.app }

func (st *ShellState) publish(fn func()) {
	st.mu.Lock()
	post := st.postFn
	st.mu.Unlock()
	if post != nil {
		post(fn)
		return
	}
	fn()
}

func (st *ShellState) setStatus(msg string) {
	st.publish(func() { st.StatusMessage.Set(msg) })
}

func (st *ShellState) setStatusError(err error) {
	if err == nil {
		return
	}
	st.setStatus("Error: " + err.Error())
}

func (st *ShellState) loadSnapshot(ctx context.Context) (vaultSnapshot, error) {
	v := st.app.ActiveVault()
	if v == nil {
		return vaultSnapshot{}, nil
	}
	nodes, err := v.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		return vaultSnapshot{}, err
	}
	trash, err := v.ListTrash(ctx)
	if err != nil {
		return vaultSnapshot{}, err
	}
	conflictNodes := make(map[string]bool)
	if conflicts, cerr := st.app.ListConflicts(ctx); cerr == nil {
		for _, c := range conflicts {
			if !c.Resolved {
				conflictNodes[c.NodeID] = true
			}
		}
	}
	return vaultSnapshot{
		path:  v.Root(),
		id:    v.Meta().VaultID,
		tree:  buildTreeItems(v, nodes, conflictNodes),
		trash: buildTrashItems(v, nodes, trash),
	}, nil
}

func buildTreeItems(v *vault.Vault, nodes []vault.Node, conflictNodes map[string]bool) []TreeItem {
	if len(nodes) == 0 {
		return nil
	}
	byID := make(map[string]vault.Node, len(nodes))
	children := make(map[string][]vault.Node)
	for _, n := range nodes {
		byID[n.ID] = n
	}
	for _, n := range nodes {
		if n.ParentID == nil {
			continue
		}
		if _, ok := byID[*n.ParentID]; ok {
			children[*n.ParentID] = append(children[*n.ParentID], n)
		}
	}
	items := make([]TreeItem, 0, len(nodes))
	visited := make(map[string]bool, len(nodes))
	var walk func(n vault.Node, depth int)
	walk = func(n vault.Node, depth int) {
		if visited[n.ID] {
			return
		}
		visited[n.ID] = true
		parentID := ""
		if n.ParentID != nil {
			parentID = *n.ParentID
		}
		meta := tabMetaForNode(v, &n)
		items = append(items, TreeItem{
			ID:          n.ID,
			Kind:        n.Kind,
			DocType:     meta.DocType,
			MimeType:    meta.MimeType,
			Filename:    meta.Filename,
			ObjectID:    meta.ObjectID,
			ObjectReady: meta.ObjectReady,
			Title:       n.Title,
			ParentID:    parentID,
			Depth:       depth,
			SortOrder:   n.SortOrder,
			Rev:         n.Rev,
			HasChildren: len(children[n.ID]) > 0,
			HasConflict: conflictNodes[n.ID],
		})
		for _, child := range children[n.ID] {
			walk(child, depth+1)
		}
	}
	// Roots first, in ListNodes order.
	for _, n := range nodes {
		if n.ParentID == nil {
			walk(n, 0)
		}
	}
	// Defensive: include any active orphans (parent missing) at depth 0.
	for _, n := range nodes {
		if !visited[n.ID] {
			walk(n, 0)
		}
	}
	return items
}

func buildTrashItems(v *vault.Vault, activeNodes, deletedNodes []vault.Node) []TrashItem {
	if len(deletedNodes) == 0 {
		return nil
	}
	titleByID := make(map[string]string, len(activeNodes)+len(deletedNodes))
	deletedSet := make(map[string]bool, len(deletedNodes))
	for _, n := range activeNodes {
		titleByID[n.ID] = n.Title
	}
	for _, n := range deletedNodes {
		titleByID[n.ID] = n.Title
		deletedSet[n.ID] = true
	}
	retention := vault.DefaultTrashRetention
	if v != nil {
		retention = v.TrashRetention()
	}
	now := time.Now().UTC()
	out := make([]TrashItem, 0, len(deletedNodes))
	for _, n := range deletedNodes {
		parentID := ""
		parentTitle := ""
		parentDeleted := false
		if n.ParentID != nil {
			parentID = *n.ParentID
			parentTitle = titleByID[parentID]
			parentDeleted = deletedSet[parentID]
		}
		deletedAt := time.Time{}
		expiresAt := time.Time{}
		expired := false
		if n.DeletedAt != nil {
			deletedAt = *n.DeletedAt
			expiresAt = deletedAt.Add(retention)
			expired = !expiresAt.After(now)
		}
		batch := ""
		if n.DeletedBatchID != nil {
			batch = *n.DeletedBatchID
		}
		meta := tabMetaForNode(v, &n)
		out = append(out, TrashItem{
			ID:             n.ID,
			Kind:           n.Kind,
			DocType:        meta.DocType,
			MimeType:       meta.MimeType,
			Filename:       meta.Filename,
			Title:          n.Title,
			ParentID:       parentID,
			ParentTitle:    parentTitle,
			ParentDeleted:  parentDeleted,
			DeletedAt:      deletedAt,
			ExpiresAt:      expiresAt,
			Expired:        expired,
			DeletedBatchID: batch,
			Rev:            n.Rev,
		})
	}
	return out
}

func (st *ShellState) applySnapshot(snap vaultSnapshot, selectID, status string) {
	st.publish(func() {
		st.VaultPath.Set(snap.path)
		st.VaultID.Set(snap.id)
		st.TreeItems.Set(snap.tree)
		st.TrashItems.Set(snap.trash)
		if st.TrashSelectedIDs != nil {
			curSel := st.TrashSelectedIDs.Peek()
			if len(curSel) > 0 {
				present := make(map[string]struct{}, len(snap.trash))
				for _, it := range snap.trash {
					present[it.ID] = struct{}{}
				}
				kept := make([]string, 0, len(curSel))
				for _, id := range curSel {
					if _, ok := present[id]; ok {
						kept = append(kept, id)
					}
				}
				if len(kept) != len(curSel) {
					st.TrashSelectedIDs.Set(kept)
				}
			}
		}
		if selectID != "" {
			st.SelectedNodeID.Set(selectID)
		} else if selected := st.SelectedNodeID.Peek(); selected != "" && !treeContains(snap.tree, selected) {
			st.SelectedNodeID.Set("")
		}
		if status != "" {
			st.StatusMessage.Set(status)
		}
	})
}

func treeContains(items []TreeItem, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func (st *ShellState) refresh(ctx context.Context, selectID, status string) error {
	snap, err := st.loadSnapshot(ctx)
	if err != nil {
		st.setStatusError(err)
		return err
	}
	st.applySnapshot(snap, selectID, status)
	return nil
}

func parentPtr(parentID string) *string {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return nil
	}
	p := parentID
	return &p
}

// CreateVault creates and activates a new vault with default options.
func (st *ShellState) CreateVault(ctx context.Context, root string) (vault.Meta, error) {
	return st.CreateVaultWithOptions(ctx, root)
}

// CreateVaultWithOptions creates and activates a new vault.
func (st *ShellState) CreateVaultWithOptions(ctx context.Context, root string, opts ...vault.Option) (vault.Meta, error) {
	st.flushPendingDocTitle(ctx)
	if _, err := st.FlushActive(ctx); err != nil {
		return vault.Meta{}, err
	}
	st.stopVaultWatcher()
	_ = st.StopSitePreview(ctx)
	v, err := st.app.CreateVault(ctx, root, opts...)
	if err != nil {
		st.setStatusError(err)
		return vault.Meta{}, err
	}
	st.resetTabs(ctx)
	if err := st.refresh(ctx, "", "Vault created: "+v.Root()); err != nil {
		return vault.Meta{}, err
	}
	st.publish(func() { st.AssetGCSafetyDaysInput.Set(formatSafetyDays(v.ObjectGCSafetyWindow())) })
	st.recordRecentVault(v.Root())
	st.startVaultWatcher(v)
	_ = st.refreshSyncState(ctx)
	_ = st.refreshProposals(ctx)
	return v.Meta(), nil
}

// OpenVault opens an existing vault and makes it the single active vault.
func (st *ShellState) OpenVault(ctx context.Context, root string) (vault.Meta, error) {
	return st.OpenVaultWithOptions(ctx, root)
}

// OpenVaultWithOptions opens an existing vault with explicit options.
func (st *ShellState) OpenVaultWithOptions(ctx context.Context, root string, opts ...vault.Option) (vault.Meta, error) {
	st.flushPendingDocTitle(ctx)
	if _, err := st.FlushActive(ctx); err != nil {
		return vault.Meta{}, err
	}
	st.stopVaultWatcher()
	_ = st.StopSitePreview(ctx)
	v, err := st.app.OpenVault(ctx, root, opts...)
	if err != nil {
		st.setStatusError(err)
		return vault.Meta{}, err
	}
	st.resetTabs(ctx)
	st.publish(func() {
		st.RestorePrompt.Set(nil)
		st.RestoreDialogOpen.Set(false)
		st.resetTrashViewState()
	})
	if err := st.refresh(ctx, "", "Vault opened: "+v.Root()); err != nil {
		return vault.Meta{}, err
	}
	st.publish(func() { st.AssetGCSafetyDaysInput.Set(formatSafetyDays(v.ObjectGCSafetyWindow())) })
	st.recordRecentVault(v.Root())
	st.startVaultWatcher(v)
	_ = st.refreshSyncState(ctx)
	_ = st.refreshProposals(ctx)
	return v.Meta(), nil
}

// SwitchVault switches the single active vault to an existing vault directory.
func (st *ShellState) SwitchVault(ctx context.Context, root string) (vault.Meta, error) {
	return st.OpenVault(ctx, root)
}

// CloseVault closes the active vault and clears workspace state.
func (st *ShellState) CloseVault() error {
	st.flushPendingDocTitle(context.Background())
	if _, err := st.FlushActive(context.Background()); err != nil {
		return err
	}
	st.stopVaultWatcher()
	_ = st.StopSitePreview(context.Background())
	st.cancelAllDroppedUploads()
	err := st.app.Close()
	st.resetTabs(context.Background())
	st.publish(func() {
		st.VaultPath.Set("")
		st.VaultID.Set("")
		st.TreeItems.Set(nil)
		st.TrashItems.Set(nil)
		st.SelectedNodeID.Set("")
		st.RestorePrompt.Set(nil)
		st.RestoreDialogOpen.Set(false)
		st.resetTrashViewState()
		st.StatusMessage.Set("Vault closed")
		st.SyncState.Set("unconfigured")
		st.SyncStatusText.Set("Sync: not configured")
		st.SyncRunning.Set(false)
		st.SyncConflictCount.Set(0)
		st.SyncConflicts.Set(nil)
		st.ConflictBanner.Set("")
		st.ConflictMergePanel.Set(nil)
		st.ConflictMergeOpen.Set(false)
		st.Proposals.Set(nil)
		st.ProposalCount.Set(0)
		st.ProposalBanner.Set("")
		st.ProposalMergePanel.Set(nil)
		st.ProposalDiffOpen.Set(false)
		st.AssetGCReport.Set("")
	})
	return err
}

// SelectNode updates the selected tree node ID.
func (st *ShellState) SelectNode(id string) {
	st.publish(func() { st.SelectedNodeID.Set(id) })
}

// CreateFolder creates a folder under parentID (empty string means root).
func (st *ShellState) CreateFolder(ctx context.Context, parentID, title string) (vault.Node, error) {
	node, err := st.app.CreateFolder(ctx, parentPtr(parentID), title)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, "Folder created: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// CreateDocument creates a document under parentID (empty string means root).
func (st *ShellState) CreateDocument(ctx context.Context, parentID, title string, kdoc map[string]any) (vault.Node, error) {
	node, err := st.app.CreateDocument(ctx, parentPtr(parentID), title, kdoc)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, "Document created: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// RenameNode renames a node without changing its ID or filename.
func (st *ShellState) RenameNode(ctx context.Context, id, title string) (vault.Node, error) {
	node, err := st.app.RenameNode(ctx, id, title)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	st.syncRenamedTab(node.ID, node.Title, node.Rev)
	if err := st.refresh(ctx, node.ID, "Renamed: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// MoveNode reparents a node (empty parentID means root).
func (st *ShellState) MoveNode(ctx context.Context, id, parentID string) (vault.Node, error) {
	node, err := st.app.MoveNode(ctx, id, parentPtr(parentID))
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, "Moved: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// SetSortOrder updates a node's sort_order metadata.
func (st *ShellState) SetSortOrder(ctx context.Context, id string, sortOrder int64) (vault.Node, error) {
	node, err := st.app.SetSortOrder(ctx, id, sortOrder)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, fmt.Sprintf("Sorted %s: %d", node.Title, sortOrder)); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// SetTags updates a node's tags metadata.
func (st *ShellState) SetTags(ctx context.Context, id string, tags []string) (vault.Node, error) {
	node, err := st.app.SetTags(ctx, id, tags)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, "Tags updated: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// UpdateDocument replaces a document body after validation.
func (st *ShellState) UpdateDocument(ctx context.Context, id string, kdoc map[string]any) (vault.Node, error) {
	node, err := st.app.UpdateDocument(ctx, id, kdoc)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, "Document updated: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// DeleteNode cascade soft-deletes a node and its descendants.
func (st *ShellState) DeleteNode(ctx context.Context, id string) (vault.DeleteResult, error) {
	res, err := st.app.DeleteNode(ctx, id)
	if err != nil {
		st.setStatusError(err)
		return vault.DeleteResult{}, err
	}
	// Immediately drop tabs referencing any deleted node so blur/close flushes
	// never fail with vault: node is deleted.
	st.removeTabsForDeletedNodes(ctx, res.NodeIDs)
	if err := st.refresh(ctx, "", fmt.Sprintf("Moved to trash: %d node(s)", len(res.NodeIDs))); err != nil {
		return vault.DeleteResult{}, err
	}
	return res, nil
}

// EmptyTrash physically purges all soft-deleted nodes.
func (st *ShellState) EmptyTrash(ctx context.Context) (vault.PurgeResult, error) {
	res, err := st.app.EmptyTrash(ctx)
	if err != nil {
		st.setStatusError(err)
		return vault.PurgeResult{}, err
	}
	if err := st.refresh(ctx, "", fmt.Sprintf("Trash emptied: %d node(s)", res.Count)); err != nil {
		return vault.PurgeResult{}, err
	}
	return res, nil
}

// PurgeExpiredTrash physically purges nodes beyond the retention period.
func (st *ShellState) PurgeExpiredTrash(ctx context.Context) (vault.PurgeResult, error) {
	res, err := st.app.PurgeExpiredTrash(ctx)
	if err != nil {
		st.setStatusError(err)
		return vault.PurgeResult{}, err
	}
	if err := st.refresh(ctx, "", fmt.Sprintf("Expired trash purged: %d node(s)", res.Count)); err != nil {
		return vault.PurgeResult{}, err
	}
	return res, nil
}

// PurgeTrashNodes physically purges the selected soft-deleted nodes.
func (st *ShellState) PurgeTrashNodes(ctx context.Context, ids []string) (vault.PurgeResult, error) {
	if len(ids) == 0 {
		return vault.PurgeResult{PurgedIDs: []string{}}, nil
	}
	res, err := st.app.PurgeTrashNodes(ctx, ids)
	if err != nil {
		st.setStatusError(err)
		return vault.PurgeResult{}, err
	}
	if err := st.refresh(ctx, "", fmt.Sprintf("Permanently deleted: %d node(s)", res.Count)); err != nil {
		return vault.PurgeResult{}, err
	}
	return res, nil
}

// RequestRestore restores a trash node immediately when its parent is active,
// or opens the native restore-choice dialog when the original parent is still deleted.
func (st *ShellState) RequestRestore(ctx context.Context, id string) (RestorePrompt, error) {
	node, err := st.app.GetNode(ctx, id)
	if err != nil {
		st.setStatusError(err)
		return RestorePrompt{}, err
	}
	if node.DeletedAt == nil {
		err := vault.ErrNotDeleted
		st.setStatusError(err)
		return RestorePrompt{}, err
	}
	prompt := RestorePrompt{
		NodeID:    node.ID,
		NodeTitle: node.Title,
	}
	if node.ParentID != nil {
		parent, perr := st.app.GetNode(ctx, *node.ParentID)
		if perr == nil {
			prompt.ParentID = parent.ID
			prompt.ParentTitle = parent.Title
			prompt.RequiresChoice = parent.DeletedAt != nil
		} else if !errors.Is(perr, vault.ErrNotFound) && !errors.Is(perr, vault.ErrInvalidID) {
			st.setStatusError(perr)
			return RestorePrompt{}, perr
		}
	}
	if prompt.RequiresChoice {
		p := prompt
		st.publish(func() {
			st.RestorePrompt.Set(&p)
			st.RestoreDialogOpen.Set(true)
			st.StatusMessage.Set("Choose restore strategy for " + node.Title)
		})
		return prompt, nil
	}
	if _, err := st.RestoreNode(ctx, id, vault.RestoreStrategyRoot); err != nil {
		return RestorePrompt{}, err
	}
	return prompt, nil
}

// ResolveRestore applies the pending restore choice dialog strategy.
func (st *ShellState) ResolveRestore(ctx context.Context, strategy vault.RestoreStrategy) (vault.Node, error) {
	prompt := st.RestorePrompt.Peek()
	if prompt == nil {
		err := errors.New("desktop: no pending restore prompt")
		st.setStatusError(err)
		return vault.Node{}, err
	}
	return st.RestoreNode(ctx, prompt.NodeID, strategy)
}

// RestoreNode restores a soft-deleted node with an explicit strategy.
func (st *ShellState) RestoreNode(ctx context.Context, id string, strategy vault.RestoreStrategy) (vault.Node, error) {
	node, err := st.app.RestoreNode(ctx, id, strategy)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	st.publish(func() {
		st.RestorePrompt.Set(nil)
		st.RestoreDialogOpen.Set(false)
	})
	if err := st.refresh(ctx, node.ID, "Restored: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}
