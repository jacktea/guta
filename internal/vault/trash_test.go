package vault_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time          { return c.now }
func (c *testClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func newTestVault(t *testing.T, opts ...vault.Option) *vault.Vault {
	t.Helper()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(context.Background(), root, opts...)
	if err != nil {
		t.Fatalf("CreateVault() failed: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	return v
}

func mustCreate(t *testing.T, v *vault.Vault, in vault.CreateNodeInput) *vault.Node {
	t.Helper()
	n, err := v.CreateNode(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateNode(%s %q) failed: %v", in.Kind, in.Title, err)
	}
	return n
}

func TestCascadeSoftDeleteAndTrashListing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now))

	// Tree:
	// A
	//   B
	//     C (doc)
	//   D (doc)
	//   E (deleted earlier at t0)
	//     F (deleted earlier at t0)
	// X (unrelated root)
	A := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "A"})
	B := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "B", ParentID: &A.ID})
	C := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "C", ParentID: &B.ID, Kdoc: sampleKDoc("c")})
	D := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "D", ParentID: &A.ID, Kdoc: sampleKDoc("d")})
	E := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "E", ParentID: &A.ID})
	F := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "F", ParentID: &E.ID, Kdoc: sampleKDoc("f")})
	X := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "X"})

	t0 := clock.Now()
	earlier, err := v.DeleteNode(ctx, E.ID)
	if err != nil {
		t.Fatalf("DeleteNode(E) failed: %v", err)
	}
	if !slices.Equal(sortedCopy(earlier.NodeIDs), sortedCopy([]string{E.ID, F.ID})) {
		t.Fatalf("earlier batch ids = %v, want E,F", earlier.NodeIDs)
	}

	// Advance the clock so the new batch has a distinct deleted_at.
	t1 := t0.Add(2 * time.Hour)
	clock.now = t1
	result, err := v.DeleteNode(ctx, A.ID)
	if err != nil {
		t.Fatalf("DeleteNode(A) failed: %v", err)
	}
	wantAffected := sortedCopy([]string{A.ID, B.ID, C.ID, D.ID})
	if !slices.Equal(sortedCopy(result.NodeIDs), wantAffected) {
		t.Fatalf("cascade affected ids = %v, want %v", result.NodeIDs, wantAffected)
	}
	if result.BatchID == "" || result.BatchID == earlier.BatchID {
		t.Fatalf("new batch ID %q must be non-empty and distinct from earlier %q", result.BatchID, earlier.BatchID)
	}
	if !result.DeletedAt.Equal(t1) {
		t.Fatalf("result.DeletedAt = %v, want %v", result.DeletedAt, t1)
	}

	// Every newly deleted node shares deleted_at and deleted_batch_id, and bumped rev.
	for _, id := range wantAffected {
		n, err := v.GetNode(ctx, id)
		if err != nil {
			t.Fatalf("GetNode(%s): %v", id, err)
		}
		if n.DeletedAt == nil || !n.DeletedAt.Equal(t1) {
			t.Fatalf("node %s deleted_at = %v, want %v", id, n.DeletedAt, t1)
		}
		if n.DeletedBatchID == nil || *n.DeletedBatchID != result.BatchID {
			t.Fatalf("node %s deleted_batch_id = %v, want %q", id, n.DeletedBatchID, result.BatchID)
		}
		if n.Rev != 2 {
			t.Fatalf("node %s rev = %d, want 2 after delete", id, n.Rev)
		}
		assertSyncMatchesDisk(t, v, id)
		// Soft delete keeps the file on disk.
		if _, err := os.Stat(filepath.Join(v.Root(), "docs", id+".kdoc.json")); err != nil {
			t.Fatalf("soft-deleted node %s file missing: %v", id, err)
		}
	}

	// Already-deleted descendants (E, F) keep their earlier batch and timestamp untouched.
	for _, id := range []string{E.ID, F.ID} {
		n, err := v.GetNode(ctx, id)
		if err != nil {
			t.Fatalf("GetNode(%s): %v", id, err)
		}
		if n.DeletedAt == nil || !n.DeletedAt.Equal(t0) {
			t.Fatalf("pre-deleted node %s deleted_at = %v, want %v", id, n.DeletedAt, t0)
		}
		if n.DeletedBatchID == nil || *n.DeletedBatchID != earlier.BatchID {
			t.Fatalf("pre-deleted node %s batch = %v, want %q", id, n.DeletedBatchID, earlier.BatchID)
		}
		if n.Rev != 2 {
			t.Fatalf("pre-deleted node %s rev = %d, want 2 (unchanged)", id, n.Rev)
		}
	}

	// Unrelated X remains active.
	gotX, err := v.GetNode(ctx, X.ID)
	if err != nil || gotX.DeletedAt != nil || gotX.Rev != 1 {
		t.Fatalf("X changed unexpectedly: %+v err=%v", gotX, err)
	}

	// Active listing excludes deleted nodes.
	active, err := v.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes(active) failed: %v", err)
	}
	if len(active) != 1 || active[0].ID != X.ID {
		t.Fatalf("active nodes = %+v, want only X", active)
	}

	// IncludeDeleted returns both active and deleted.
	all, err := v.ListNodes(ctx, vault.ListFilter{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("ListNodes(includeDeleted) failed: %v", err)
	}
	if len(all) != 7 {
		t.Fatalf("includeDeleted count = %d, want 7", len(all))
	}

	// Trash listing returns all soft-deleted nodes with batch metadata.
	trash, err := v.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash() failed: %v", err)
	}
	trashIDs := make([]string, 0, len(trash))
	for _, n := range trash {
		trashIDs = append(trashIDs, n.ID)
		if n.DeletedAt == nil || n.DeletedBatchID == nil {
			t.Fatalf("trash node %s missing deletion metadata: %+v", n.ID, n)
		}
	}
	wantTrash := sortedCopy([]string{A.ID, B.ID, C.ID, D.ID, E.ID, F.ID})
	if !slices.Equal(sortedCopy(trashIDs), wantTrash) {
		t.Fatalf("trash ids = %v, want %v", trashIDs, wantTrash)
	}

	// Deleting an already deleted node is rejected.
	if _, err := v.DeleteNode(ctx, A.ID); !errors.Is(err, vault.ErrAlreadyDeleted) {
		t.Fatalf("DeleteNode(already deleted) error = %v, want ErrAlreadyDeleted", err)
	}
	if _, err := v.DeleteNode(ctx, "01MISSINGNODE0000000000000"); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("DeleteNode(missing) error = %v, want ErrNotFound", err)
	}
}

func TestRestoreStrategiesWhenParentIsDeleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v := newTestVault(t)

	A := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "A"})
	B := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "B", ParentID: &A.ID})
	C := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "C", ParentID: &B.ID, Kdoc: sampleKDoc("c")})
	D := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "D", ParentID: &A.ID, Kdoc: sampleKDoc("d")})

	if _, err := v.DeleteNode(ctx, A.ID); err != nil {
		t.Fatalf("DeleteNode(A): %v", err)
	}

	// Invalid strategy rejected.
	if _, err := v.RestoreNode(ctx, C.ID, vault.RestoreStrategy("bogus")); !errors.Is(err, vault.ErrInvalidRestoreStrategy) {
		t.Fatalf("invalid strategy error = %v, want ErrInvalidRestoreStrategy", err)
	}
	// Restoring an active node is rejected.
	if _, err := v.RestoreNode(ctx, mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Active"}).ID, vault.RestoreStrategyRoot); !errors.Is(err, vault.ErrNotDeleted) {
		t.Fatalf("restore active error = %v, want ErrNotDeleted", err)
	}
	// Restoring missing node.
	if _, err := v.RestoreNode(ctx, "01MISSINGNODE0000000000000", vault.RestoreStrategyRoot); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("restore missing error = %v, want ErrNotFound", err)
	}

	// Strategy 1: restore ancestor chain. C, B, A become active; D stays in trash.
	restoredC, err := v.RestoreNode(ctx, C.ID, vault.RestoreStrategyAncestorChain)
	if err != nil {
		t.Fatalf("RestoreNode(C, ancestor) failed: %v", err)
	}
	if restoredC.DeletedAt != nil || restoredC.DeletedBatchID != nil {
		t.Fatalf("restored C still has deletion metadata: %+v", restoredC)
	}
	if restoredC.ParentID == nil || *restoredC.ParentID != B.ID {
		t.Fatalf("restored C parent = %v, want %s", restoredC.ParentID, B.ID)
	}
	if restoredC.ContentHash != C.ContentHash {
		t.Fatalf("restore changed C content_hash: %q -> %q", C.ContentHash, restoredC.ContentHash)
	}
	if restoredC.Rev != C.Rev+2 {
		t.Fatalf("restored C rev = %d, want %d", restoredC.Rev, C.Rev+2)
	}
	for _, id := range []string{A.ID, B.ID, C.ID} {
		n, err := v.GetNode(ctx, id)
		if err != nil {
			t.Fatalf("GetNode(%s): %v", id, err)
		}
		if n.DeletedAt != nil || n.DeletedBatchID != nil {
			t.Fatalf("ancestor-chain restore left %s deleted: %+v", id, n)
		}
		if n.Rev != 3 {
			t.Fatalf("ancestor-chain restored %s rev = %d, want 3", id, n.Rev)
		}
		assertSyncMatchesDisk(t, v, id)
	}
	// D remains deleted.
	gotD, err := v.GetNode(ctx, D.ID)
	if err != nil || gotD.DeletedAt == nil {
		t.Fatalf("D should remain deleted: %+v err=%v", gotD, err)
	}
	// Active tree contains A, B, C, and the active probe node.
	active, err := v.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	activeIDs := make([]string, 0, len(active))
	for _, n := range active {
		activeIDs = append(activeIDs, n.ID)
	}
	for _, want := range []string{A.ID, B.ID, C.ID} {
		if !slices.Contains(activeIDs, want) {
			t.Fatalf("active nodes %v missing restored %s", activeIDs, want)
		}
	}
	if slices.Contains(activeIDs, D.ID) {
		t.Fatalf("active nodes unexpectedly contain D")
	}

	// Strategy 2: delete A again, then restore C to root while B/A stay deleted.
	if _, err := v.DeleteNode(ctx, A.ID); err != nil {
		t.Fatalf("DeleteNode(A) second time: %v", err)
	}
	restoredRoot, err := v.RestoreNode(ctx, C.ID, vault.RestoreStrategyRoot)
	if err != nil {
		t.Fatalf("RestoreNode(C, root) failed: %v", err)
	}
	if restoredRoot.DeletedAt != nil || restoredRoot.DeletedBatchID != nil {
		t.Fatalf("root-restored C still deleted: %+v", restoredRoot)
	}
	if restoredRoot.ParentID != nil {
		t.Fatalf("root-restored C parent = %v, want nil", restoredRoot.ParentID)
	}
	if restoredRoot.ContentHash != C.ContentHash {
		t.Fatalf("root restore changed content_hash")
	}
	for _, id := range []string{A.ID, B.ID} {
		n, err := v.GetNode(ctx, id)
		if err != nil {
			t.Fatalf("GetNode(%s): %v", id, err)
		}
		if n.DeletedAt == nil {
			t.Fatalf("root restore unexpectedly restored ancestor %s", id)
		}
	}

	// When the original parent is active, restore keeps the node in place even with Root strategy.
	P := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "P"})
	Q := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "Q", ParentID: &P.ID, Kdoc: sampleKDoc("q")})
	if _, err := v.DeleteNode(ctx, Q.ID); err != nil {
		t.Fatalf("DeleteNode(Q): %v", err)
	}
	restoredQ, err := v.RestoreNode(ctx, Q.ID, vault.RestoreStrategyRoot)
	if err != nil {
		t.Fatalf("RestoreNode(Q, root): %v", err)
	}
	if restoredQ.ParentID == nil || *restoredQ.ParentID != P.ID {
		t.Fatalf("restored Q parent = %v, want original active parent %s", restoredQ.ParentID, P.ID)
	}
}

func TestEmptyTrashPhysicallyDeletesNodesAndSyncState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v := newTestVault(t)

	A := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "A"})
	B := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "B", ParentID: &A.ID})
	C := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "C", ParentID: &B.ID, Kdoc: sampleKDoc("c")})
	D := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "D", Kdoc: sampleKDoc("d")})
	E := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Active"})

	// Create an unrelated asset to ensure trash purge never touches assets/.
	assetPath := filepath.Join(v.AssetsDir(), "ab", "asset.bin")
	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(assetPath, []byte("asset-data"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	if _, err := v.DeleteNode(ctx, A.ID); err != nil {
		t.Fatalf("DeleteNode(A): %v", err)
	}
	if _, err := v.DeleteNode(ctx, D.ID); err != nil {
		t.Fatalf("DeleteNode(D): %v", err)
	}

	res, err := v.EmptyTrash(ctx)
	if err != nil {
		t.Fatalf("EmptyTrash() failed: %v", err)
	}
	want := sortedCopy([]string{A.ID, B.ID, C.ID, D.ID})
	if res.Count != 4 || !slices.Equal(sortedCopy(res.PurgedIDs), want) {
		t.Fatalf("EmptyTrash result = %+v, want ids %v", res, want)
	}
	for _, id := range want {
		if _, err := os.Stat(filepath.Join(v.Root(), "docs", id+".kdoc.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("purged node %s file still exists (err=%v)", id, err)
		}
		if _, found, err := v.SyncState().Get(ctx, id); err != nil || found {
			t.Fatalf("purged node %s sync state found=%v err=%v", id, found, err)
		}
		if _, err := v.GetNode(ctx, id); !errors.Is(err, vault.ErrNotFound) {
			t.Fatalf("GetNode(purged %s) error = %v, want ErrNotFound", id, err)
		}
	}
	// Active node remains on disk and in sync state.
	if _, err := v.GetNode(ctx, E.ID); err != nil {
		t.Fatalf("active node E missing after EmptyTrash: %v", err)
	}
	if _, found, err := v.SyncState().Get(ctx, E.ID); err != nil || !found {
		t.Fatalf("active node E sync state missing: found=%v err=%v", found, err)
	}
	entries, err := os.ReadDir(v.DocsDir())
	if err != nil {
		t.Fatalf("read docs: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != E.ID+".kdoc.json" {
		t.Fatalf("docs dir after purge = %v, want only E", entries)
	}
	// Asset untouched.
	if _, err := os.Stat(assetPath); err != nil {
		t.Fatalf("asset removed by EmptyTrash: %v", err)
	}
	trash, err := v.ListTrash(ctx)
	if err != nil || len(trash) != 0 {
		t.Fatalf("trash after EmptyTrash = %v err=%v", trash, err)
	}
	again, err := v.EmptyTrash(ctx)
	if err != nil || again.Count != 0 {
		t.Fatalf("second EmptyTrash = %+v err=%v, want count 0", again, err)
	}
}

func TestPurgeExpiredTrashUsesRetentionAndClock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now), vault.WithTrashRetention(30*24*time.Hour))

	A := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "A"})
	active := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Active"})
	t0 := clock.Now()
	if _, err := v.DeleteNode(ctx, A.ID); err != nil {
		t.Fatalf("DeleteNode(A): %v", err)
	}

	clock.Advance(10 * 24 * time.Hour)
	C := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindDocument, Title: "C", Kdoc: sampleKDoc("c")})
	if _, err := v.DeleteNode(ctx, C.ID); err != nil {
		t.Fatalf("DeleteNode(C): %v", err)
	}

	// 29 days after A deletion: nothing expired yet.
	clock.now = t0.Add(29 * 24 * time.Hour)
	res, err := v.PurgeExpiredTrash(ctx)
	if err != nil {
		t.Fatalf("PurgeExpiredTrash(29d): %v", err)
	}
	if res.Count != 0 {
		t.Fatalf("PurgeExpiredTrash(29d) purged %v, want none", res.PurgedIDs)
	}

	// Exactly 30 days after A deletion: A expires, C (deleted at day 10) does not.
	clock.now = t0.Add(30 * 24 * time.Hour)
	res, err = v.PurgeExpiredTrash(ctx)
	if err != nil {
		t.Fatalf("PurgeExpiredTrash(30d): %v", err)
	}
	if res.Count != 1 || len(res.PurgedIDs) != 1 || res.PurgedIDs[0] != A.ID {
		t.Fatalf("PurgeExpiredTrash(30d) = %+v, want only A", res)
	}
	if _, err := os.Stat(filepath.Join(v.Root(), "docs", A.ID+".kdoc.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired A file still present (err=%v)", err)
	}
	if _, err := v.GetNode(ctx, C.ID); err != nil {
		t.Fatalf("non-expired C missing: %v", err)
	}
	if _, err := v.GetNode(ctx, active.ID); err != nil {
		t.Fatalf("active node missing: %v", err)
	}

	// Day 40 + 1s: C is now beyond its own 30-day retention.
	clock.now = t0.Add(10*24*time.Hour + 30*24*time.Hour + time.Second)
	res, err = v.PurgeExpiredTrash(ctx)
	if err != nil {
		t.Fatalf("PurgeExpiredTrash(day 40+): %v", err)
	}
	if res.Count != 1 || len(res.PurgedIDs) != 1 || res.PurgedIDs[0] != C.ID {
		t.Fatalf("PurgeExpiredTrash(day 40+) = %+v, want only C", res)
	}

	// Configurable shorter retention on another vault.
	shortClock := &testClock{now: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)}
	v2 := newTestVault(t, vault.WithClock(shortClock.Now), vault.WithTrashRetention(2*time.Hour))
	X := mustCreate(t, v2, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "X"})
	if _, err := v2.DeleteNode(ctx, X.ID); err != nil {
		t.Fatalf("DeleteNode(X): %v", err)
	}
	shortClock.Advance(90 * time.Minute)
	if res, err := v2.PurgeExpiredTrash(ctx); err != nil || res.Count != 0 {
		t.Fatalf("short retention 90m = %+v err=%v, want none", res, err)
	}
	shortClock.Advance(30 * time.Minute)
	if res, err := v2.PurgeExpiredTrash(ctx); err != nil || res.Count != 1 || res.PurgedIDs[0] != X.ID {
		t.Fatalf("short retention 120m = %+v err=%v, want X", res, err)
	}
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	slices.Sort(out)
	return out
}
