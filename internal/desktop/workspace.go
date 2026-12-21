package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

// TreeItem is the flattened native-sidebar tree row model.
type TreeItem struct {
	ID          string         `json:"id"`
	Kind        vault.NodeKind `json:"kind"`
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
	Title          string         `json:"title"`
	ParentID       string         `json:"parent_id,omitempty"`
	DeletedAt      time.Time      `json:"deleted_at"`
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
	Path              string `json:"path"`
	VaultID           string `json:"vault_id"`
	SchemaVersion     int    `json:"schema_version"`
	KDocSchemaVersion int    `json:"kdoc_schema_version"`
}

// NodeInfo is the IPC/UI-facing node metadata view (without KDoc body).
type NodeInfo struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Title          string   `json:"title"`
	ParentID       string   `json:"parent_id,omitempty"`
	SortOrder      int64    `json:"sort_order"`
	Tags           []string `json:"tags"`
	Rev            int64    `json:"rev"`
	ContentHash    string   `json:"content_hash"`
	Deleted        bool     `json:"deleted"`
	DeletedAt      string   `json:"deleted_at,omitempty"`
	DeletedBatchID string   `json:"deleted_batch_id,omitempty"`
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
		tree:  buildTreeItems(nodes, conflictNodes),
		trash: buildTrashItems(trash),
	}, nil
}

func buildTreeItems(nodes []vault.Node, conflictNodes map[string]bool) []TreeItem {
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
		items = append(items, TreeItem{
			ID:          n.ID,
			Kind:        n.Kind,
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

func buildTrashItems(nodes []vault.Node) []TrashItem {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]TrashItem, 0, len(nodes))
	for _, n := range nodes {
		parentID := ""
		if n.ParentID != nil {
			parentID = *n.ParentID
		}
		deletedAt := time.Time{}
		if n.DeletedAt != nil {
			deletedAt = *n.DeletedAt
		}
		batch := ""
		if n.DeletedBatchID != nil {
			batch = *n.DeletedBatchID
		}
		out = append(out, TrashItem{
			ID:             n.ID,
			Kind:           n.Kind,
			Title:          n.Title,
			ParentID:       parentID,
			DeletedAt:      deletedAt,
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
	if _, err := st.FlushActive(ctx); err != nil {
		return vault.Meta{}, err
	}
	st.stopVaultWatcher()
	v, err := st.app.CreateVault(ctx, root, opts...)
	if err != nil {
		st.setStatusError(err)
		return vault.Meta{}, err
	}
	st.resetTabs(ctx)
	if err := st.refresh(ctx, "", "Vault created: "+v.Root()); err != nil {
		return vault.Meta{}, err
	}
	st.publish(func() { st.AssetGCSafetyDaysInput.Set(formatSafetyDays(v.AssetGCSafetyWindow())) })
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
	if _, err := st.FlushActive(ctx); err != nil {
		return vault.Meta{}, err
	}
	st.stopVaultWatcher()
	v, err := st.app.OpenVault(ctx, root, opts...)
	if err != nil {
		st.setStatusError(err)
		return vault.Meta{}, err
	}
	st.resetTabs(ctx)
	st.publish(func() {
		st.RestorePrompt.Set(nil)
		st.RestoreDialogOpen.Set(false)
		st.TrashOpen.Set(false)
	})
	if err := st.refresh(ctx, "", "Vault opened: "+v.Root()); err != nil {
		return vault.Meta{}, err
	}
	st.publish(func() { st.AssetGCSafetyDaysInput.Set(formatSafetyDays(v.AssetGCSafetyWindow())) })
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
	if _, err := st.FlushActive(context.Background()); err != nil {
		return err
	}
	st.stopVaultWatcher()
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

// --- Native UI input helpers (used by ShellView dialogs/buttons) ---

// CreateVaultFromInput creates a vault from the settings path input.
func (st *ShellState) CreateVaultFromInput() {
	root := strings.TrimSpace(st.VaultPathInput.Peek())
	if root == "" {
		st.setStatus("Enter a vault directory path first")
		return
	}
	st.dispatchTabAction(func() {
		_, _ = st.CreateVault(context.Background(), root)
	})
}

// SwitchVaultFromInput opens/switches to the vault path in the settings input.
func (st *ShellState) SwitchVaultFromInput() {
	root := strings.TrimSpace(st.VaultPathInput.Peek())
	if root == "" {
		st.setStatus("Enter a vault directory path first")
		return
	}
	st.dispatchTabAction(func() {
		_, _ = st.OpenVault(context.Background(), root)
	})
}

// CreateFolderFromInput creates a folder under the selected node (or root) using the title input.
func (st *ShellState) CreateFolderFromInput() {
	title := strings.TrimSpace(st.NewItemTitle.Peek())
	if title == "" {
		st.setStatus("Enter a title first")
		return
	}
	if _, err := st.CreateFolder(context.Background(), st.SelectedNodeID.Peek(), title); err == nil {
		st.publish(func() { st.NewItemTitle.Set("") })
	}
}

// CreateDocumentFromInput creates a document under the selected node (or root).
func (st *ShellState) CreateDocumentFromInput() {
	title := strings.TrimSpace(st.NewItemTitle.Peek())
	if title == "" {
		st.setStatus("Enter a title first")
		return
	}
	if _, err := st.CreateDocument(context.Background(), st.SelectedNodeID.Peek(), title, nil); err == nil {
		st.publish(func() { st.NewItemTitle.Set("") })
	}
}

// RenameSelectedFromInput renames the selected node using the node title input.
func (st *ShellState) RenameSelectedFromInput() {
	id := st.SelectedNodeID.Peek()
	if id == "" {
		st.setStatus("Select a node first")
		return
	}
	title := strings.TrimSpace(st.NodeTitleInput.Peek())
	if title == "" {
		st.setStatus("Enter a title first")
		return
	}
	_, _ = st.RenameNode(context.Background(), id, title)
}

// MoveSelectedFromInput reparents the selected node to MoveTargetID (empty means root).
func (st *ShellState) MoveSelectedFromInput() {
	id := st.SelectedNodeID.Peek()
	if id == "" {
		st.setStatus("Select a node first")
		return
	}
	_, _ = st.MoveNode(context.Background(), id, strings.TrimSpace(st.MoveTargetID.Peek()))
}

// SortSelectedFromInput parses SortOrderInput and updates the selected node sort_order.
func (st *ShellState) SortSelectedFromInput() {
	id := st.SelectedNodeID.Peek()
	if id == "" {
		st.setStatus("Select a node first")
		return
	}
	raw := strings.TrimSpace(st.SortOrderInput.Peek())
	order, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		st.setStatus("Invalid sort order: " + raw)
		return
	}
	_, _ = st.SetSortOrder(context.Background(), id, order)
}

// DeleteSelected moves the selected node to trash.
func (st *ShellState) DeleteSelected() {
	id := st.SelectedNodeID.Peek()
	if id == "" {
		st.setStatus("Select a node first")
		return
	}
	_, _ = st.DeleteNode(context.Background(), id)
}

// RequestRestoreFromTrash opens the restore flow for a trash item.
func (st *ShellState) RequestRestoreFromTrash(id string) {
	_, _ = st.RequestRestore(context.Background(), id)
}

// ResolveRestoreAncestors applies the ancestor-chain restore strategy.
func (st *ShellState) ResolveRestoreAncestors() {
	_, _ = st.ResolveRestore(context.Background(), vault.RestoreStrategyAncestorChain)
}

// ResolveRestoreToRoot applies the attach-to-root restore strategy.
func (st *ShellState) ResolveRestoreToRoot() {
	_, _ = st.ResolveRestore(context.Background(), vault.RestoreStrategyRoot)
}

// EmptyTrashFromUI empties the trash from the native UI.
func (st *ShellState) EmptyTrashFromUI() {
	_, _ = st.EmptyTrash(context.Background())
}

// PurgeExpiredTrashFromUI purges expired trash from the native UI.
func (st *ShellState) PurgeExpiredTrashFromUI() {
	_, _ = st.PurgeExpiredTrash(context.Background())
}

// --- HostBridge IPC bindings ---

func vaultInfoFromVault(v *vault.Vault) VaultInfo {
	if v == nil {
		return VaultInfo{}
	}
	meta := v.Meta()
	return VaultInfo{
		Path:              v.Root(),
		VaultID:           meta.VaultID,
		SchemaVersion:     meta.SchemaVersion,
		KDocSchemaVersion: meta.KDocSchemaVersion,
	}
}

func nodeInfoFromNode(n *vault.Node) NodeInfo {
	if n == nil {
		return NodeInfo{}
	}
	parentID := ""
	if n.ParentID != nil {
		parentID = *n.ParentID
	}
	info := NodeInfo{
		ID:          n.ID,
		Kind:        string(n.Kind),
		Title:       n.Title,
		ParentID:    parentID,
		SortOrder:   n.SortOrder,
		Tags:        append([]string(nil), n.Tags...),
		Rev:         n.Rev,
		ContentHash: n.ContentHash,
		Deleted:     n.DeletedAt != nil,
	}
	if n.DeletedAt != nil {
		info.DeletedAt = n.DeletedAt.UTC().Format(time.RFC3339Nano)
	}
	if n.DeletedBatchID != nil {
		info.DeletedBatchID = *n.DeletedBatchID
	}
	return info
}

// ActiveVault returns the active vault identity for IPC clients.
func (b *HostBridge) ActiveVault(_ context.Context) (VaultInfo, error) {
	if b == nil || b.state == nil || b.state.app.ActiveVault() == nil {
		return VaultInfo{}, app.ErrNoActiveVault
	}
	return vaultInfoFromVault(b.state.app.ActiveVault()), nil
}

// CreateVault creates a new vault and activates it.
func (b *HostBridge) CreateVault(ctx context.Context, root string) (VaultInfo, error) {
	if b == nil || b.state == nil {
		return VaultInfo{}, errors.New("desktop: missing shell state")
	}
	if _, err := b.state.CreateVault(ctx, root); err != nil {
		return VaultInfo{}, err
	}
	return vaultInfoFromVault(b.state.app.ActiveVault()), nil
}

// SwitchVault switches the single active vault to an existing vault directory.
func (b *HostBridge) SwitchVault(ctx context.Context, root string) (VaultInfo, error) {
	if b == nil || b.state == nil {
		return VaultInfo{}, errors.New("desktop: missing shell state")
	}
	if _, err := b.state.SwitchVault(ctx, root); err != nil {
		return VaultInfo{}, err
	}
	return vaultInfoFromVault(b.state.app.ActiveVault()), nil
}

// ListTree returns active node metadata for the native tree.
func (b *HostBridge) ListTree(ctx context.Context) ([]NodeInfo, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return nil, app.ErrNoActiveVault
	}
	nodes, err := v.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		return nil, err
	}
	out := make([]NodeInfo, 0, len(nodes))
	for i := range nodes {
		out = append(out, nodeInfoFromNode(&nodes[i]))
	}
	return out, nil
}

// ListTrash returns soft-deleted node metadata for the native trash view.
func (b *HostBridge) ListTrash(ctx context.Context) ([]NodeInfo, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return nil, app.ErrNoActiveVault
	}
	nodes, err := v.ListTrash(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NodeInfo, 0, len(nodes))
	for i := range nodes {
		out = append(out, nodeInfoFromNode(&nodes[i]))
	}
	return out, nil
}

// CreateFolder creates a folder node (parentID "" means root).
func (b *HostBridge) CreateFolder(ctx context.Context, parentID, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.CreateFolder(ctx, parentID, title)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// CreateDocument creates a document node (parentID "" means root).
func (b *HostBridge) CreateDocument(ctx context.Context, parentID, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.CreateDocument(ctx, parentID, title, nil)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// RenameNode renames a node without changing its ID or filename.
func (b *HostBridge) RenameNode(ctx context.Context, id, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.RenameNode(ctx, id, title)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// MoveNode reparents a node (parentID "" means root).
func (b *HostBridge) MoveNode(ctx context.Context, id, parentID string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.MoveNode(ctx, id, parentID)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// SetSortOrder updates a node sort_order.
func (b *HostBridge) SetSortOrder(ctx context.Context, id string, sortOrder int64) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.SetSortOrder(ctx, id, sortOrder)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// DeleteNode cascade soft-deletes a node.
func (b *HostBridge) DeleteNode(ctx context.Context, id string) (DeleteInfo, error) {
	if b == nil || b.state == nil {
		return DeleteInfo{}, errors.New("desktop: missing shell state")
	}
	res, err := b.state.DeleteNode(ctx, id)
	if err != nil {
		return DeleteInfo{}, err
	}
	return DeleteInfo{
		BatchID:   res.BatchID,
		DeletedAt: res.DeletedAt.UTC().Format(time.RFC3339Nano),
		NodeIDs:   append([]string(nil), res.NodeIDs...),
	}, nil
}

// RequestRestore starts the restore flow for a trash node.
func (b *HostBridge) RequestRestore(ctx context.Context, id string) (RestorePrompt, error) {
	if b == nil || b.state == nil {
		return RestorePrompt{}, errors.New("desktop: missing shell state")
	}
	return b.state.RequestRestore(ctx, id)
}

// ResolveRestore applies the pending restore strategy.
func (b *HostBridge) ResolveRestore(ctx context.Context, strategy string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ResolveRestore(ctx, vault.RestoreStrategy(strategy))
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// RestoreNode restores a trash node with an explicit strategy.
func (b *HostBridge) RestoreNode(ctx context.Context, id, strategy string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.RestoreNode(ctx, id, vault.RestoreStrategy(strategy))
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// EmptyTrash physically purges all trash nodes.
func (b *HostBridge) EmptyTrash(ctx context.Context) (PurgeInfo, error) {
	if b == nil || b.state == nil {
		return PurgeInfo{}, errors.New("desktop: missing shell state")
	}
	res, err := b.state.EmptyTrash(ctx)
	if err != nil {
		return PurgeInfo{}, err
	}
	return PurgeInfo{PurgedIDs: append([]string(nil), res.PurgedIDs...), Count: res.Count}, nil
}

// PurgeExpiredTrash physically purges expired trash nodes.
func (b *HostBridge) PurgeExpiredTrash(ctx context.Context) (PurgeInfo, error) {
	if b == nil || b.state == nil {
		return PurgeInfo{}, errors.New("desktop: missing shell state")
	}
	res, err := b.state.PurgeExpiredTrash(ctx)
	if err != nil {
		return PurgeInfo{}, err
	}
	return PurgeInfo{PurgedIDs: append([]string(nil), res.PurgedIDs...), Count: res.Count}, nil
}
