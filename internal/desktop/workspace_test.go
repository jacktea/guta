package desktop_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

func TestShellStateVaultTreeAndTrashWorkflow(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)

	if state.VaultPath.Peek() != "" || state.VaultID.Peek() != "" {
		t.Fatalf("initial vault signals not empty: path=%q id=%q", state.VaultPath.Peek(), state.VaultID.Peek())
	}
	if len(state.TreeItems.Peek()) != 0 || len(state.TrashItems.Peek()) != 0 {
		t.Fatalf("initial tree/trash signals not empty")
	}

	rootA := filepath.Join(t.TempDir(), "vault-a")
	meta, err := state.CreateVault(ctx, rootA)
	if err != nil {
		t.Fatalf("state.CreateVault() failed: %v", err)
	}
	if state.VaultPath.Peek() != rootA {
		t.Fatalf("VaultPath = %q, want %q", state.VaultPath.Peek(), rootA)
	}
	if state.VaultID.Peek() != meta.VaultID || meta.VaultID == "" {
		t.Fatalf("VaultID = %q, want %q", state.VaultID.Peek(), meta.VaultID)
	}

	root, err := state.CreateFolder(ctx, "", "Root")
	if err != nil {
		t.Fatalf("state.CreateFolder(Root): %v", err)
	}
	container, err := state.CreateDocument(ctx, root.ID, "Container", nil)
	if err != nil {
		t.Fatalf("state.CreateDocument(Container): %v", err)
	}
	child, err := state.CreateFolder(ctx, container.ID, "Child")
	if err != nil {
		t.Fatalf("state.CreateFolder(Child): %v", err)
	}
	leaf, err := state.CreateDocument(ctx, child.ID, "Leaf", nil)
	if err != nil {
		t.Fatalf("state.CreateDocument(Leaf): %v", err)
	}

	items := state.TreeItems.Peek()
	if len(items) != 4 {
		t.Fatalf("TreeItems count = %d, want 4: %+v", len(items), items)
	}
	wantTitles := []string{"Root", "Container", "Child", "Leaf"}
	wantDepths := []int{0, 1, 2, 3}
	for i, item := range items {
		if item.Title != wantTitles[i] || item.Depth != wantDepths[i] {
			t.Fatalf("TreeItems[%d] = %+v, want title=%q depth=%d", i, item, wantTitles[i], wantDepths[i])
		}
	}
	if !items[0].HasChildren || items[3].HasChildren {
		t.Fatalf("unexpected HasChildren: %+v", items)
	}

	// Rename, sort, and move operations update the native tree state while keeping IDs.
	renamed, err := state.RenameNode(ctx, leaf.ID, "Leaf Renamed")
	if err != nil {
		t.Fatalf("state.RenameNode: %v", err)
	}
	if renamed.ID != leaf.ID {
		t.Fatalf("rename changed ID")
	}
	sorted, err := state.SetSortOrder(ctx, leaf.ID, 77)
	if err != nil {
		t.Fatalf("state.SetSortOrder: %v", err)
	}
	if sorted.SortOrder != 77 {
		t.Fatalf("sorted sort_order = %d, want 77", sorted.SortOrder)
	}
	moved, err := state.MoveNode(ctx, leaf.ID, "")
	if err != nil {
		t.Fatalf("state.MoveNode(root): %v", err)
	}
	if moved.ParentID != nil {
		t.Fatalf("moved root parent = %v, want nil", moved.ParentID)
	}
	movedBack, err := state.MoveNode(ctx, leaf.ID, child.ID)
	if err != nil {
		t.Fatalf("state.MoveNode(child): %v", err)
	}
	if movedBack.ParentID == nil || *movedBack.ParentID != child.ID {
		t.Fatalf("movedBack parent = %v, want %s", movedBack.ParentID, child.ID)
	}
	// Tree state reflects rename and final placement.
	items = state.TreeItems.Peek()
	if len(items) != 4 {
		t.Fatalf("TreeItems after moves count = %d, want 4", len(items))
	}
	foundLeaf := false
	for _, item := range items {
		if item.ID == leaf.ID {
			foundLeaf = true
			if item.Title != "Leaf Renamed" || item.ParentID != child.ID || item.SortOrder != 77 {
				t.Fatalf("leaf tree item = %+v", item)
			}
		}
	}
	if !foundLeaf {
		t.Fatalf("leaf missing from TreeItems: %+v", items)
	}

	// Cascade soft delete updates tree and trash signals.
	del, err := state.DeleteNode(ctx, root.ID)
	if err != nil {
		t.Fatalf("state.DeleteNode: %v", err)
	}
	wantDeleted := []string{root.ID, container.ID, child.ID, leaf.ID}
	slices.Sort(wantDeleted)
	gotDeleted := append([]string(nil), del.NodeIDs...)
	slices.Sort(gotDeleted)
	if !slices.Equal(gotDeleted, wantDeleted) {
		t.Fatalf("deleted ids = %v, want %v", del.NodeIDs, wantDeleted)
	}
	if len(state.TreeItems.Peek()) != 0 {
		t.Fatalf("TreeItems after cascade delete = %+v, want empty", state.TreeItems.Peek())
	}
	if len(state.TrashItems.Peek()) != 4 {
		t.Fatalf("TrashItems count = %d, want 4", len(state.TrashItems.Peek()))
	}

	// RequestRestore asks for an explicit strategy when the parent is still deleted.
	prompt, err := state.RequestRestore(ctx, leaf.ID)
	if err != nil {
		t.Fatalf("state.RequestRestore: %v", err)
	}
	if !prompt.RequiresChoice || prompt.NodeID != leaf.ID || prompt.ParentID != child.ID || prompt.ParentTitle != "Child" {
		t.Fatalf("prompt = %+v, want choice for leaf under Child", prompt)
	}
	if !state.RestoreDialogOpen.Peek() {
		t.Fatalf("RestoreDialogOpen = false, want true")
	}
	if state.RestorePrompt.Peek() == nil || state.RestorePrompt.Peek().NodeID != leaf.ID {
		t.Fatalf("RestorePrompt signal = %+v", state.RestorePrompt.Peek())
	}

	// Strategy 1: restore ancestor chain.
	restored, err := state.ResolveRestore(ctx, vault.RestoreStrategyAncestorChain)
	if err != nil {
		t.Fatalf("state.ResolveRestore(ancestor): %v", err)
	}
	if restored.DeletedAt != nil || restored.ParentID == nil || *restored.ParentID != child.ID {
		t.Fatalf("restored leaf = %+v", restored)
	}
	if state.RestoreDialogOpen.Peek() || state.RestorePrompt.Peek() != nil {
		t.Fatalf("restore dialog not cleared")
	}
	if len(state.TreeItems.Peek()) != 4 || len(state.TrashItems.Peek()) != 0 {
		t.Fatalf("after ancestor restore tree=%d trash=%d, want 4/0", len(state.TreeItems.Peek()), len(state.TrashItems.Peek()))
	}

	// Delete again, restore to root via second strategy.
	if _, err := state.DeleteNode(ctx, root.ID); err != nil {
		t.Fatalf("state.DeleteNode second: %v", err)
	}
	prompt, err = state.RequestRestore(ctx, leaf.ID)
	if err != nil || !prompt.RequiresChoice {
		t.Fatalf("RequestRestore second = %+v err=%v", prompt, err)
	}
	rootRestored, err := state.ResolveRestore(ctx, vault.RestoreStrategyRoot)
	if err != nil {
		t.Fatalf("state.ResolveRestore(root): %v", err)
	}
	if rootRestored.ParentID != nil {
		t.Fatalf("root-restored parent = %v, want nil", rootRestored.ParentID)
	}
	if len(state.TreeItems.Peek()) != 1 || len(state.TrashItems.Peek()) != 3 {
		t.Fatalf("after root restore tree=%d trash=%d, want 1/3", len(state.TreeItems.Peek()), len(state.TrashItems.Peek()))
	}

	// Empty trash physically purges the remaining 3 nodes.
	purged, err := state.EmptyTrash(ctx)
	if err != nil {
		t.Fatalf("state.EmptyTrash: %v", err)
	}
	if purged.Count != 3 {
		t.Fatalf("EmptyTrash count = %d, want 3", purged.Count)
	}
	if len(state.TrashItems.Peek()) != 0 || len(state.TreeItems.Peek()) != 1 {
		t.Fatalf("after EmptyTrash tree=%d trash=%d, want 1/0", len(state.TreeItems.Peek()), len(state.TrashItems.Peek()))
	}

	// Retention purge state hook works with an injected clock.
	clock := &testClock{now: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)}
	rootRet := filepath.Join(t.TempDir(), "vault-ret")
	if _, err := state.CreateVaultWithOptions(ctx, rootRet, vault.WithClock(clock.Now), vault.WithTrashRetention(time.Hour)); err != nil {
		t.Fatalf("CreateVaultWithOptions: %v", err)
	}
	old, err := state.CreateFolder(ctx, "", "Old")
	if err != nil {
		t.Fatalf("CreateFolder(Old): %v", err)
	}
	if _, err := state.DeleteNode(ctx, old.ID); err != nil {
		t.Fatalf("DeleteNode(Old): %v", err)
	}
	clock.Advance(2 * time.Hour)
	expired, err := state.PurgeExpiredTrash(ctx)
	if err != nil {
		t.Fatalf("state.PurgeExpiredTrash: %v", err)
	}
	if expired.Count != 1 || expired.PurgedIDs[0] != old.ID {
		t.Fatalf("PurgeExpiredTrash = %+v, want Old", expired)
	}
	if _, err := os.Stat(filepath.Join(rootRet, "docs", old.ID+".kdoc.json")); err == nil {
		t.Fatalf("expired node file still exists")
	}

	// Vault switching isolates state in the native workspace.
	rootB := filepath.Join(t.TempDir(), "vault-b")
	metaB, err := state.SwitchVault(ctx, rootB)
	if err == nil {
		t.Fatalf("SwitchVault on non-vault dir unexpectedly succeeded: %+v", metaB)
	}
	metaB, err = state.CreateVault(ctx, rootB)
	if err != nil {
		t.Fatalf("CreateVault(rootB): %v", err)
	}
	if state.VaultPath.Peek() != rootB || state.VaultID.Peek() != metaB.VaultID {
		t.Fatalf("state vault signals after switch: path=%q id=%q", state.VaultPath.Peek(), state.VaultID.Peek())
	}
	if len(state.TreeItems.Peek()) != 0 || len(state.TrashItems.Peek()) != 0 {
		t.Fatalf("vault B tree/trash not empty")
	}
	if _, err := state.SwitchVault(ctx, rootA); err != nil {
		t.Fatalf("SwitchVault(rootA): %v", err)
	}
	if state.VaultPath.Peek() != rootA || state.VaultID.Peek() != meta.VaultID {
		t.Fatalf("state vault signals after switching back: path=%q id=%q", state.VaultPath.Peek(), state.VaultID.Peek())
	}
	if len(state.TreeItems.Peek()) != 1 || state.TreeItems.Peek()[0].ID != leaf.ID {
		t.Fatalf("vault A tree after switching back = %+v, want leaf", state.TreeItems.Peek())
	}
}

func TestHostBridgeExposesVaultTreeAndTrashOperations(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	bridge := desktop.NewHostBridge(state, "sample-sha")

	root := filepath.Join(t.TempDir(), "bridge-vault")
	info, err := bridge.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("bridge.CreateVault: %v", err)
	}
	if info.Path != root || info.VaultID == "" || info.SchemaVersion != vault.CurrentSchemaVersion {
		t.Fatalf("bridge.CreateVault info = %+v", info)
	}
	folder, err := bridge.CreateFolder(ctx, "", "Projects")
	if err != nil {
		t.Fatalf("bridge.CreateFolder: %v", err)
	}
	if folder.ID == "" || folder.Kind != string(vault.NodeKindFolder) || folder.ParentID != "" {
		t.Fatalf("folder info = %+v", folder)
	}
	doc, err := bridge.CreateDocument(ctx, folder.ID, "Notes")
	if err != nil {
		t.Fatalf("bridge.CreateDocument: %v", err)
	}
	if doc.Kind != string(vault.NodeKindDocument) || doc.ParentID != folder.ID || doc.ContentHash == "" {
		t.Fatalf("doc info = %+v", doc)
	}
	tree, err := bridge.ListTree(ctx)
	if err != nil {
		t.Fatalf("bridge.ListTree: %v", err)
	}
	if len(tree) != 2 || tree[0].Title != "Projects" || tree[1].Title != "Notes" {
		t.Fatalf("bridge.ListTree = %+v", tree)
	}
	renamed, err := bridge.RenameNode(ctx, doc.ID, "Notes Renamed")
	if err != nil || renamed.Title != "Notes Renamed" || renamed.ID != doc.ID {
		t.Fatalf("bridge.RenameNode = %+v err=%v", renamed, err)
	}
	sorted, err := bridge.SetSortOrder(ctx, doc.ID, 9)
	if err != nil || sorted.SortOrder != 9 {
		t.Fatalf("bridge.SetSortOrder = %+v err=%v", sorted, err)
	}
	other, err := bridge.CreateFolder(ctx, "", "Other")
	if err != nil {
		t.Fatalf("bridge.CreateFolder(Other): %v", err)
	}
	moved, err := bridge.MoveNode(ctx, doc.ID, other.ID)
	if err != nil || moved.ParentID != other.ID {
		t.Fatalf("bridge.MoveNode = %+v err=%v", moved, err)
	}
	deleted, err := bridge.DeleteNode(ctx, folder.ID)
	if err != nil || len(deleted.NodeIDs) != 1 || deleted.NodeIDs[0] != folder.ID {
		t.Fatalf("bridge.DeleteNode = %+v err=%v", deleted, err)
	}
	trash, err := bridge.ListTrash(ctx)
	if err != nil || len(trash) != 1 || trash[0].ID != folder.ID {
		t.Fatalf("bridge.ListTrash = %+v err=%v", trash, err)
	}
	// Delete container folder holding the doc, then restore via prompt with explicit strategy.
	if _, err := bridge.DeleteNode(ctx, other.ID); err != nil {
		t.Fatalf("bridge.DeleteNode(other): %v", err)
	}
	prompt, err := bridge.RequestRestore(ctx, doc.ID)
	if err != nil || !prompt.RequiresChoice || prompt.ParentID != other.ID {
		t.Fatalf("bridge.RequestRestore = %+v err=%v", prompt, err)
	}
	restored, err := bridge.ResolveRestore(ctx, string(vault.RestoreStrategyRoot))
	if err != nil || restored.ID != doc.ID || restored.ParentID != "" {
		t.Fatalf("bridge.ResolveRestore = %+v err=%v", restored, err)
	}
	purged, err := bridge.EmptyTrash(ctx)
	if err != nil || purged.Count != 2 {
		t.Fatalf("bridge.EmptyTrash = %+v err=%v", purged, err)
	}
	if info2, err := bridge.ActiveVault(ctx); err != nil || info2.VaultID != info.VaultID {
		t.Fatalf("bridge.ActiveVault = %+v err=%v", info2, err)
	}
}

func TestShellViewRendersVaultTreeAndSelectsNode(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "ui-vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("state.CreateVault: %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "Visible Folder")
	if err != nil {
		t.Fatalf("state.CreateFolder: %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(state), 960, 640)
	if _, ok := tt.Find("Visible Folder"); !ok {
		t.Fatalf("tree item not rendered in native shell")
	}
	if err := tt.Click("Visible Folder"); err != nil {
		t.Fatalf("Click tree item: %v", err)
	}
	tt.Frame()
	if got := state.SelectedNodeID.Peek(); got != folder.ID {
		t.Fatalf("SelectedNodeID = %q, want %q", got, folder.ID)
	}
}

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time          { return c.now }
func (c *testClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

var bindHostBridgeOnce sync.Once

func TestHostBridgeMethodsAreMyGoIPCBindable(t *testing.T) {
	bindHostBridgeOnce.Do(func() {
		bridge := desktop.NewHostBridge(desktop.NewShellState(nil), "sha")
		mygo.Bind(bridge)
	})
}

type titleSpyRuntime struct {
	*fakeEditorRuntime
	titleCh chan string
}

func (r *titleSpyRuntime) UpdateTitle(_ context.Context, title string) error {
	r.titleCh <- title
	return nil
}

func TestRenameNodeSyncsActiveTitleToRuntime(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &titleSpyRuntime{
		fakeEditorRuntime: &fakeEditorRuntime{},
		titleCh:           make(chan string, 4),
	}
	state.SetEditorRuntime(rt)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "Original Title", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if _, err := state.RenameNode(ctx, doc.ID, "Renamed From Tree"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	select {
	case got := <-rt.titleCh:
		if got != "Renamed From Tree" {
			t.Fatalf("UpdateTitle got %q, want %q", got, "Renamed From Tree")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for UpdateTitle sync")
	}
}
