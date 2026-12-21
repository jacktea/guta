package desktop

import (
	"context"
	"strconv"
	"strings"

	"github.com/jacktea/gota/internal/vault"
)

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
