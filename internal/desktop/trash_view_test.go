package desktop_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
)

func TestTrashViewMutuallyExclusiveLayoutAndTabPreservation(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	activeDoc, err := state.CreateUntitledDocument(ctx, "")
	if err != nil {
		t.Fatalf("CreateUntitledDocument: %v", err)
	}
	other, err := state.CreateDocument(ctx, "", "待删笔记", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.DeleteNode(ctx, other.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()
	if !tt.HasText("文件浏览") {
		t.Fatalf("expected File Explorer visible initially; texts=%v", tt.Texts())
	}

	// Switch to Trash via the ribbon button.
	if err := tt.Click("回收站"); err != nil {
		t.Fatalf("Click 回收站: %v", err)
	}
	tt.Frame()
	if !state.TrashOpen.Peek() {
		t.Fatal("expected TrashOpen=true")
	}
	if tt.HasText("文件浏览") {
		t.Fatalf("expected File Explorer hidden while Trash view is open; texts=%v", tt.Texts())
	}
	if !tt.HasText("待删笔记") || !tt.HasText("返回工作区") {
		t.Fatalf("expected Trash list view and back button; texts=%v", tt.Texts())
	}
	// Ribbon remains accessible (Search icon stays present).
	if _, ok := tt.Find("快速切换 / 搜索 (⌘P)"); !ok {
		t.Fatal("expected 40px activity ribbon to remain visible in Trash view")
	}
	// Open tab state must remain intact while Trash is open.
	if state.ActiveTabDocID() != activeDoc.DocID {
		t.Fatalf("ActiveTabDocID changed to %q, want %q", state.ActiveTabDocID(), activeDoc.DocID)
	}

	// Return to workspace via the header back button.
	if err := tt.Click("返回工作区"); err != nil {
		t.Fatalf("Click 返回工作区: %v", err)
	}
	tt.Frame()
	if state.TrashOpen.Peek() {
		t.Fatal("expected TrashOpen=false after returning")
	}
	if !tt.HasText("文件浏览") {
		t.Fatalf("expected File Explorer restored; texts=%v", tt.Texts())
	}
	if state.ActiveTabDocID() != activeDoc.DocID {
		t.Fatalf("ActiveTabDocID after return = %q, want %q", state.ActiveTabDocID(), activeDoc.DocID)
	}
}

func TestTrashViewFilterSelectAllAndBatchOperations(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}

	folderA, err := state.CreateFolder(ctx, "", "归档目录")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	childA1, err := state.CreateDocument(ctx, folderA.ID, "子笔记一", nil)
	if err != nil {
		t.Fatalf("CreateDocument childA1: %v", err)
	}
	childA2, err := state.CreateDocument(ctx, folderA.ID, "子笔记二", nil)
	if err != nil {
		t.Fatalf("CreateDocument childA2: %v", err)
	}
	rootDoc, err := state.CreateDocument(ctx, "", "根目录笔记", nil)
	if err != nil {
		t.Fatalf("CreateDocument rootDoc: %v", err)
	}
	// Cascade delete folderA (deletes folderA, childA1, childA2) and rootDoc.
	if _, err := state.DeleteNode(ctx, folderA.ID); err != nil {
		t.Fatalf("DeleteNode folderA: %v", err)
	}
	if _, err := state.DeleteNode(ctx, rootDoc.ID); err != nil {
		t.Fatalf("DeleteNode rootDoc: %v", err)
	}

	state.TrashOpen.Set(true)
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()

	// Filter by folder type -> only 归档目录 visible.
	state.TrashTypeFilter.Set(desktop.TrashFilterFolder)
	tt.Frame()
	if got := state.FilteredTrashItems(); len(got) != 1 || got[0].ID != folderA.ID {
		t.Fatalf("folder filter got %+v, want only %s", got, folderA.ID)
	}

	// Filter by query -> only 子笔记一 visible.
	state.TrashTypeFilter.Set(desktop.TrashFilterAll)
	state.TrashSearchQuery.Set("一")
	tt.Frame()
	if got := state.FilteredTrashItems(); len(got) != 1 || got[0].ID != childA1.ID {
		t.Fatalf("search filter got %+v, want only %s", got, childA1.ID)
	}

	// ToggleSelectAllVisible selects only the filtered item.
	state.ToggleSelectAllVisibleTrash()
	tt.Frame()
	if !slices.Equal(state.TrashSelectedIDs.Peek(), []string{childA1.ID}) {
		t.Fatalf("selected after filtered select-all = %v, want [%s]", state.TrashSelectedIDs.Peek(), childA1.ID)
	}
	// Clearing search keeps selection; toggling again selects all visible, then unselects all.
	state.TrashSearchQuery.Set("")
	tt.Frame()
	state.ToggleSelectAllVisibleTrash()
	tt.Frame()
	if len(state.TrashSelectedIDs.Peek()) != 4 {
		t.Fatalf("expected 4 selected after select-all, got %v", state.TrashSelectedIDs.Peek())
	}
	state.ToggleSelectAllVisibleTrash()
	tt.Frame()
	if len(state.TrashSelectedIDs.Peek()) != 0 {
		t.Fatalf("expected 0 selected after toggle-off, got %v", state.TrashSelectedIDs.Peek())
	}

	// Batch restore when a selected child's deleted parent is NOT selected must open strategy dialog.
	state.TrashSelectedIDs.Set([]string{childA1.ID, rootDoc.ID})
	needsChoice, err := state.RequestBatchRestore(ctx, state.TrashSelectedIDs.Peek())
	if err != nil {
		t.Fatalf("RequestBatchRestore: %v", err)
	}
	tt.Frame()
	if !needsChoice || !state.TrashBatchRestoreOpen.Peek() {
		t.Fatal("expected batch restore strategy dialog when parent folder is deleted and unselected")
	}
	if !tt.HasText("批量恢复选项") {
		t.Fatalf("expected batch restore dialog text; texts=%v", tt.Texts())
	}
	// Choose RestoreStrategyRoot -> childA1 attaches to root, rootDoc restores to root, folderA+childA2 remain in trash.
	restoredCount, err := state.ResolveBatchRestore(ctx, vault.RestoreStrategyRoot)
	if err != nil {
		t.Fatalf("ResolveBatchRestore(root): %v", err)
	}
	if restoredCount != 2 {
		t.Fatalf("restoredCount = %d, want 2", restoredCount)
	}
	tt.Frame()
	if len(state.TrashItems.Peek()) != 2 {
		t.Fatalf("remaining trash = %+v, want 2 (folderA, childA2)", state.TrashItems.Peek())
	}
	if len(state.TrashSelectedIDs.Peek()) != 0 {
		t.Fatalf("expected selection pruned after restore, got %v", state.TrashSelectedIDs.Peek())
	}

	// Confirm deleting folderA alone warns about unselected deleted descendant childA2.
	state.TrashSelectedIDs.Set([]string{folderA.ID})
	state.ConfirmDeleteSelectedTrash()
	tt.Frame()
	if !state.TrashConfirmOpen.Peek() {
		t.Fatal("expected permanent delete confirmation dialog")
	}
	if !tt.HasText("确认彻底删除") || !tt.HasText("1 个未选中的已删除子项") {
		t.Fatalf("expected orphan child warning in confirm dialog; texts=%v", tt.Texts())
	}
	// Canceling must not delete anything.
	state.CancelTrashConfirm()
	tt.Frame()
	if len(state.TrashItems.Peek()) != 2 {
		t.Fatalf("expected trash unchanged after cancel, got %d", len(state.TrashItems.Peek()))
	}

	// Confirm deleting only folderA removes only folderA, leaving childA2 in trash.
	state.ConfirmDeleteSelectedTrash()
	tt.Frame()
	if err := state.ExecuteTrashConfirm(ctx); err != nil {
		t.Fatalf("ExecuteTrashConfirm(selected): %v", err)
	}
	tt.Frame()
	trash := state.TrashItems.Peek()
	if len(trash) != 1 || trash[0].ID != childA2.ID {
		t.Fatalf("trash after selective purge = %+v, want only %s", trash, childA2.ID)
	}

	// Confirm empty trash purges the remaining item.
	state.ConfirmEmptyTrash()
	tt.Frame()
	if !tt.HasText("确认清空回收站") {
		t.Fatalf("expected empty trash confirm title; texts=%v", tt.Texts())
	}
	if err := state.ExecuteTrashConfirm(ctx); err != nil {
		t.Fatalf("ExecuteTrashConfirm(empty): %v", err)
	}
	tt.Frame()
	if len(state.TrashItems.Peek()) != 0 || !tt.HasText("回收站为空") {
		t.Fatalf("expected empty trash state; items=%d texts=%v", len(state.TrashItems.Peek()), tt.Texts())
	}
}

func TestTrashBatchRestoreFolderAndChildTogetherSkipsPromptAndPreservesHierarchy(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "项目")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	child, err := state.CreateDocument(ctx, folder.ID, "方案", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.DeleteNode(ctx, folder.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	// Selecting both folder and its child restores immediately without prompting
	// and keeps child nested inside folder.
	needsChoice, err := state.RequestBatchRestore(ctx, []string{child.ID, folder.ID})
	if err != nil {
		t.Fatalf("RequestBatchRestore: %v", err)
	}
	if needsChoice {
		t.Fatal("expected no prompt when parent folder is included in the batch")
	}
	var gotParent string
	for _, it := range state.TreeItems.Peek() {
		if it.ID == child.ID {
			gotParent = it.ParentID
		}
	}
	if gotParent != folder.ID {
		t.Fatalf("child ParentID after batch restore = %q, want %q", gotParent, folder.ID)
	}
}

func TestTrashViewEscapeExitsOnlyWhenNoSubDialogOpen(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "ESC测试", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.DeleteNode(ctx, doc.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	state.OpenTrashView()
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	deadline := time.Now().Add(2 * time.Second)
	for len(state.TrashItems.Peek()) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for trash refresh")
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()

	state.ConfirmEmptyTrash()
	tt.Frame()
	if !state.TrashConfirmOpen.Peek() {
		t.Fatal("expected confirm dialog open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if state.TrashConfirmOpen.Peek() {
		t.Fatal("expected Escape to close confirm dialog first")
	}
	if !state.TrashOpen.Peek() {
		t.Fatal("expected Trash view to remain open after Escape closes confirm dialog")
	}
}
