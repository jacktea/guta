package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time          { return c.now }
func (c *testClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func sampleKDoc(text string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "p1",
				"content": []any{
					map[string]any{"type": "text", "text": text},
				},
			},
		},
	}
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	slices.Sort(out)
	return out
}

func TestAppFacadeEndToEndVaultTreeHashesTrashAndRestore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	a := app.New()
	rootA := filepath.Join(t.TempDir(), "vault-a")

	// No active vault before opening/creating one.
	if _, err := a.CreateFolder(ctx, nil, "Nope"); !errors.Is(err, app.ErrNoActiveVault) {
		t.Fatalf("CreateFolder without active vault error = %v, want ErrNoActiveVault", err)
	}

	va, err := a.CreateVault(ctx, rootA, vault.WithClock(clock.Now))
	if err != nil {
		t.Fatalf("CreateVault(rootA) failed: %v", err)
	}
	if a.ActiveVault() != va {
		t.Fatalf("ActiveVault() does not match created vault")
	}
	metaA := va.Meta()
	if metaA.VaultID == "" {
		t.Fatalf("vault A has empty vault_id")
	}
	if _, err := os.Stat(filepath.Join(rootA, "vault.json")); err != nil {
		t.Fatalf("vault.json missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootA, ".vault", "index.db")); err != nil {
		t.Fatalf(".vault/index.db missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootA, ".vault", "sync_state.db")); err != nil {
		t.Fatalf(".vault/sync_state.db missing: %v", err)
	}

	// Build mixed tree: folder -> container document (Page-as-Folder) -> folder -> doc.
	rootFolder, err := a.CreateFolder(ctx, nil, "Root")
	if err != nil {
		t.Fatalf("CreateFolder(Root): %v", err)
	}
	containerDoc, err := a.CreateDocument(ctx, &rootFolder.ID, "Container", sampleKDoc("container body"))
	if err != nil {
		t.Fatalf("CreateDocument(Container): %v", err)
	}
	childFolder, err := a.CreateFolder(ctx, &containerDoc.ID, "Child")
	if err != nil {
		t.Fatalf("CreateFolder(Child under document): %v", err)
	}
	leafDoc, err := a.CreateDocument(ctx, &childFolder.ID, "Leaf", sampleKDoc("leaf body"))
	if err != nil {
		t.Fatalf("CreateDocument(Leaf): %v", err)
	}

	// Invalid document is rejected without creating files.
	before, _ := os.ReadDir(filepath.Join(rootA, "docs"))
	_, err = a.CreateDocument(ctx, nil, "Broken", map[string]any{
		"schema": "kdoc", "version": 1, "type": "document",
		"content": []any{map[string]any{"type": "paragraph", "id": "missing-content"}},
	})
	if !errors.Is(err, vault.ErrInvalidDocument) {
		t.Fatalf("invalid CreateDocument error = %v, want ErrInvalidDocument", err)
	}
	after, _ := os.ReadDir(filepath.Join(rootA, "docs"))
	if len(before) != len(after) {
		t.Fatalf("invalid document created files: before=%d after=%d", len(before), len(after))
	}

	// Move leaf to rootFolder: metadata-only, stable filename, content_hash stable, file hash changes.
	leafPath := filepath.Join(rootA, "docs", leafDoc.ID+".kdoc.json")
	recBefore, found, err := a.ActiveVault().SyncState().Get(ctx, leafDoc.ID)
	if err != nil || !found {
		t.Fatalf("sync state before move found=%v err=%v", found, err)
	}
	moved, err := a.MoveNode(ctx, leafDoc.ID, &rootFolder.ID)
	if err != nil {
		t.Fatalf("MoveNode(leaf): %v", err)
	}
	if moved.ParentID == nil || *moved.ParentID != rootFolder.ID {
		t.Fatalf("moved parent = %v, want %s", moved.ParentID, rootFolder.ID)
	}
	if moved.ContentHash != leafDoc.ContentHash {
		t.Fatalf("move changed content_hash")
	}
	if moved.Rev != 2 {
		t.Fatalf("moved rev = %d, want 2", moved.Rev)
	}
	if _, err := os.Stat(leafPath); err != nil {
		t.Fatalf("move changed filename: %v", err)
	}
	recAfterMove, found, err := a.ActiveVault().SyncState().Get(ctx, leafDoc.ID)
	if err != nil || !found {
		t.Fatalf("sync state after move found=%v err=%v", found, err)
	}
	if recAfterMove.FileSHA256 == recBefore.FileSHA256 {
		t.Fatalf("file_sha256 did not change after move")
	}
	if recAfterMove.ContentHash != recBefore.ContentHash {
		t.Fatalf("content_hash changed after move")
	}

	// Rename container doc: metadata-only.
	renamed, err := a.RenameNode(ctx, containerDoc.ID, "Container Renamed")
	if err != nil {
		t.Fatalf("RenameNode(container): %v", err)
	}
	if renamed.ContentHash != containerDoc.ContentHash || renamed.Rev != 2 {
		t.Fatalf("rename result = %+v", renamed)
	}

	// Sort order update: metadata-only.
	sorted, err := a.SetSortOrder(ctx, leafDoc.ID, 42)
	if err != nil {
		t.Fatalf("SetSortOrder(leaf): %v", err)
	}
	if sorted.SortOrder != 42 || sorted.Rev != 3 {
		t.Fatalf("sort result = %+v", sorted)
	}

	// Content update changes content_hash and file_sha256.
	updated, err := a.UpdateDocument(ctx, leafDoc.ID, sampleKDoc("leaf body v2"))
	if err != nil {
		t.Fatalf("UpdateDocument(leaf): %v", err)
	}
	if updated.ContentHash == leafDoc.ContentHash {
		t.Fatalf("UpdateDocument did not change content_hash")
	}
	if updated.Rev != 4 {
		t.Fatalf("updated rev = %d, want 4", updated.Rev)
	}
	recAfterUpdate, _, _ := a.ActiveVault().SyncState().Get(ctx, leafDoc.ID)
	if recAfterUpdate.FileSHA256 == recAfterMove.FileSHA256 {
		t.Fatalf("file_sha256 did not change after content update")
	}
	if recAfterUpdate.ContentHash != updated.ContentHash {
		t.Fatalf("sync content_hash = %q, want %q", recAfterUpdate.ContentHash, updated.ContentHash)
	}

	// Move leaf back under childFolder so the subtree has four levels for cascade/restore.
	movedBack, err := a.MoveNode(ctx, leafDoc.ID, &childFolder.ID)
	if err != nil {
		t.Fatalf("MoveNode(leaf back under childFolder): %v", err)
	}
	if movedBack.ParentID == nil || *movedBack.ParentID != childFolder.ID || movedBack.Rev != 5 {
		t.Fatalf("movedBack = %+v, want parent %s rev 5", movedBack, childFolder.ID)
	}

	// Cascade soft delete rootFolder: rootFolder, containerDoc, childFolder, leafDoc.
	del, err := a.DeleteNode(ctx, rootFolder.ID)
	if err != nil {
		t.Fatalf("DeleteNode(rootFolder): %v", err)
	}
	wantDeleted := sortedCopy([]string{rootFolder.ID, containerDoc.ID, childFolder.ID, leafDoc.ID})
	if !slices.Equal(sortedCopy(del.NodeIDs), wantDeleted) {
		t.Fatalf("cascade deleted %v, want %v", del.NodeIDs, wantDeleted)
	}
	trash, err := a.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash: %v", err)
	}
	if len(trash) != 4 {
		t.Fatalf("trash count = %d, want 4", len(trash))
	}
	for _, n := range trash {
		if n.DeletedAt == nil || !n.DeletedAt.Equal(del.DeletedAt) {
			t.Fatalf("trash node %s deleted_at = %v, want %v", n.ID, n.DeletedAt, del.DeletedAt)
		}
		if n.DeletedBatchID == nil || *n.DeletedBatchID != del.BatchID {
			t.Fatalf("trash node %s batch = %v, want %q", n.ID, n.DeletedBatchID, del.BatchID)
		}
	}
	// Files still exist while soft-deleted.
	for _, id := range wantDeleted {
		if _, err := os.Stat(filepath.Join(rootA, "docs", id+".kdoc.json")); err != nil {
			t.Fatalf("soft-deleted file %s missing: %v", id, err)
		}
	}

	// Restore strategy 1: ancestor chain from leafDoc restores all four.
	restored, err := a.RestoreNode(ctx, leafDoc.ID, vault.RestoreStrategyAncestorChain)
	if err != nil {
		t.Fatalf("RestoreNode(leaf, ancestor): %v", err)
	}
	if restored.DeletedAt != nil || restored.DeletedBatchID != nil {
		t.Fatalf("restored leaf still deleted: %+v", restored)
	}
	if restored.ParentID == nil || *restored.ParentID != childFolder.ID {
		t.Fatalf("restored leaf parent = %v, want %s", restored.ParentID, childFolder.ID)
	}
	active, err := a.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes(active): %v", err)
	}
	if len(active) != 4 {
		t.Fatalf("active count after ancestor restore = %d, want 4", len(active))
	}

	// Delete rootFolder again, then restore leafDoc to root.
	del2, err := a.DeleteNode(ctx, rootFolder.ID)
	if err != nil {
		t.Fatalf("DeleteNode(rootFolder) second time: %v", err)
	}
	rootRestored, err := a.RestoreNode(ctx, leafDoc.ID, vault.RestoreStrategyRoot)
	if err != nil {
		t.Fatalf("RestoreNode(leaf, root): %v", err)
	}
	if rootRestored.ParentID != nil {
		t.Fatalf("root-restored leaf parent = %v, want nil", rootRestored.ParentID)
	}
	trash, err = a.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash after root restore: %v", err)
	}
	trashIDs := make([]string, 0, len(trash))
	for _, n := range trash {
		trashIDs = append(trashIDs, n.ID)
	}
	wantTrash := sortedCopy([]string{rootFolder.ID, containerDoc.ID, childFolder.ID})
	if !slices.Equal(sortedCopy(trashIDs), wantTrash) {
		t.Fatalf("trash after root restore = %v, want %v", trashIDs, wantTrash)
	}
	_ = del2

	// Manual empty trash physically removes remaining deleted nodes only.
	purged, err := a.EmptyTrash(ctx)
	if err != nil {
		t.Fatalf("EmptyTrash: %v", err)
	}
	if purged.Count != 3 || !slices.Equal(sortedCopy(purged.PurgedIDs), wantTrash) {
		t.Fatalf("EmptyTrash result = %+v, want %v", purged, wantTrash)
	}
	for _, id := range wantTrash {
		if _, err := os.Stat(filepath.Join(rootA, "docs", id+".kdoc.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("purged file %s still exists (err=%v)", id, err)
		}
		if _, found, err := a.ActiveVault().SyncState().Get(ctx, id); err != nil || found {
			t.Fatalf("purged sync state %s found=%v err=%v", id, found, err)
		}
	}
	if _, err := os.Stat(filepath.Join(rootA, "docs", leafDoc.ID+".kdoc.json")); err != nil {
		t.Fatalf("restored leaf file missing after EmptyTrash: %v", err)
	}

	// Retention purge through the facade with configurable clock/retention.
	va2, err := a.CreateVault(ctx, filepath.Join(t.TempDir(), "vault-retention"),
		vault.WithClock(clock.Now), vault.WithTrashRetention(24*time.Hour))
	if err != nil {
		t.Fatalf("CreateVault(retention): %v", err)
	}
	oldFolder, err := a.CreateFolder(ctx, nil, "Old")
	if err != nil {
		t.Fatalf("CreateFolder(Old): %v", err)
	}
	if _, err := a.DeleteNode(ctx, oldFolder.ID); err != nil {
		t.Fatalf("DeleteNode(Old): %v", err)
	}
	clock.Advance(25 * time.Hour)
	expired, err := a.PurgeExpiredTrash(ctx)
	if err != nil {
		t.Fatalf("PurgeExpiredTrash: %v", err)
	}
	if expired.Count != 1 || expired.PurgedIDs[0] != oldFolder.ID {
		t.Fatalf("PurgeExpiredTrash = %+v, want old folder", expired)
	}
	if _, err := os.Stat(filepath.Join(va2.Root(), "docs", oldFolder.ID+".kdoc.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired file still exists (err=%v)", err)
	}

	// Single active vault switching: switch to B, verify isolation, then switch back to A.
	rootB := filepath.Join(t.TempDir(), "vault-b")
	vb, err := a.CreateVault(ctx, rootB)
	if err != nil {
		t.Fatalf("CreateVault(rootB): %v", err)
	}
	if vb.Meta().VaultID == metaA.VaultID {
		t.Fatalf("vault B reused vault_id from A")
	}
	if a.ActiveVault().Root() != rootB {
		t.Fatalf("ActiveVault root = %q, want %q", a.ActiveVault().Root(), rootB)
	}
	nodesB, err := a.ListNodes(ctx, vault.ListFilter{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("ListNodes(B): %v", err)
	}
	if len(nodesB) != 0 {
		t.Fatalf("new vault B is not empty: %+v", nodesB)
	}
	trashB, err := a.ListTrash(ctx)
	if err != nil || len(trashB) != 0 {
		t.Fatalf("new vault B trash not empty: %v err=%v", trashB, err)
	}

	// Vault A's data remains on disk and visible after switching back.
	if _, err := os.Stat(filepath.Join(rootA, "docs", leafDoc.ID+".kdoc.json")); err != nil {
		t.Fatalf("vault A file missing while B active: %v", err)
	}
	switched, err := a.SwitchVault(ctx, rootA)
	if err != nil {
		t.Fatalf("SwitchVault(rootA): %v", err)
	}
	if switched.Meta().VaultID != metaA.VaultID {
		t.Fatalf("switched vault A id = %q, want %q", switched.Meta().VaultID, metaA.VaultID)
	}
	nodesA, err := a.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes(A after switch): %v", err)
	}
	if len(nodesA) != 1 || nodesA[0].ID != leafDoc.ID {
		t.Fatalf("vault A active nodes after switch = %+v, want leaf", nodesA)
	}
	// B's state stays isolated: B remains empty and still opens cleanly.
	reopenedB, err := vault.OpenVault(ctx, rootB)
	if err != nil {
		t.Fatalf("OpenVault(B): %v", err)
	}
	defer reopenedB.Close()
	if got, err := reopenedB.ListNodes(ctx, vault.ListFilter{IncludeDeleted: true}); err != nil || len(got) != 0 {
		t.Fatalf("vault B leaked nodes: %+v err=%v", got, err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}
	if a.ActiveVault() != nil {
		t.Fatalf("ActiveVault() non-nil after Close")
	}
	if _, err := a.ListTrash(ctx); !errors.Is(err, app.ErrNoActiveVault) {
		t.Fatalf("ListTrash after Close error = %v, want ErrNoActiveVault", err)
	}
}
