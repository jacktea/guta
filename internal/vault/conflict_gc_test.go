package vault_test

import (
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

func imageKDoc(objectID string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "image",
				"id":   "img1",
				"attrs": map[string]any{
					"assetId": objectID,
					"altText": "pic",
				},
			},
		},
	}
}

func TestApplyResolvedNodePersistsMergedFields(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now))
	parentA := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "A"})
	parentB := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "B"})
	node := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{
		Title: "Local", ParentID: &parentA.ID, Kdoc: sampleKDoc("local"),
	})

	// Invalid payload must not modify disk.
	before, _ := os.ReadFile(filepath.Join(v.NodesDir(), node.ID+vault.NodeFileSuffix))
	if _, err := v.ApplyResolvedNode(ctx, node.ID, vault.ResolvedNodeInput{
		Title: "Merged", ParentID: &parentB.ID, SortOrder: 42, Tags: []string{"x"},
		Payload: &vault.ObjectRef{ObjectID: "not-a-sha", MimeType: vault.KDocMimeType, ByteSize: 10},
	}); !errors.Is(err, vault.ErrInvalidObject) {
		t.Fatalf("invalid ApplyResolvedNode error = %v, want ErrInvalidObject", err)
	}
	after, _ := os.ReadFile(filepath.Join(v.NodesDir(), node.ID+vault.NodeFileSuffix))
	if string(before) != string(after) {
		t.Fatalf("invalid resolution modified node file")
	}

	deletedAt := clock.Now().Add(time.Hour)
	mergedRef, err := v.StoreKDocPayload(ctx, sampleKDoc("merged body"))
	if err != nil {
		t.Fatalf("StoreKDocPayload: %v", err)
	}
	resolved, err := v.ApplyResolvedNode(ctx, node.ID, vault.ResolvedNodeInput{
		Title: "Merged Title", ParentID: &parentB.ID, SortOrder: 77, Tags: []string{"a", "b"},
		Payload: mergedRef, DeletedAt: &deletedAt,
	})
	if err != nil {
		t.Fatalf("ApplyResolvedNode: %v", err)
	}
	if resolved.Rev != node.Rev+1 || resolved.Title != "Merged Title" || resolved.SortOrder != 77 ||
		resolved.ParentID == nil || *resolved.ParentID != parentB.ID ||
		!slices.Equal(resolved.Tags, []string{"a", "b"}) {
		t.Fatalf("resolved node = %+v", resolved)
	}
	if resolved.DeletedAt == nil || !resolved.DeletedAt.Equal(deletedAt) {
		t.Fatalf("resolved deleted_at = %v, want %v", resolved.DeletedAt, deletedAt)
	}
	wantHash := vault.ObjectContentHash(mergedRef.ObjectID)
	if resolved.ContentHash != wantHash {
		t.Fatalf("content_hash = %q, want %q", resolved.ContentHash, wantHash)
	}
	wantFileHash, _ := vault.FileSHA256(resolved)
	rec, found, err := v.SyncState().Get(ctx, node.ID)
	if err != nil || !found {
		t.Fatalf("sync state missing: found=%v err=%v", found, err)
	}
	if !rec.LocalDirty || rec.FileSHA256 != wantFileHash || rec.ContentHash != wantHash || rec.Rev != resolved.Rev {
		t.Fatalf("sync record = %+v", rec)
	}
	// Soft-deleted resolved node is excluded from active index.
	active, _ := v.ListNodes(ctx, vault.ListFilter{})
	for _, n := range active {
		if n.ID == node.ID {
			t.Fatalf("resolved deleted node still in active list")
		}
	}

	// Restoring via resolution clears deleted_at/batch.
	restored, err := v.ApplyResolvedNode(ctx, node.ID, vault.ResolvedNodeInput{
		Title: "Merged Title", ParentID: &parentB.ID, SortOrder: 77, Tags: []string{"a", "b"},
		Payload: mergedRef,
	})
	if err != nil {
		t.Fatalf("ApplyResolvedNode active: %v", err)
	}
	if restored.DeletedAt != nil || restored.DeletedBatchID != nil {
		t.Fatalf("restored node still deleted: %+v", restored)
	}
}

func TestListExpiredTrashAndPurgeNodes(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now), vault.WithTrashRetention(2*time.Hour))
	a := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "A"})
	b := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{Title: "B", Kdoc: sampleKDoc("b")})
	if _, err := v.DeleteNode(ctx, a.ID); err != nil {
		t.Fatalf("DeleteNode(a): %v", err)
	}
	clock.Advance(3 * time.Hour)
	if _, err := v.DeleteNode(ctx, b.ID); err != nil {
		t.Fatalf("DeleteNode(b): %v", err)
	}
	expired, err := v.ListExpiredTrash(ctx)
	if err != nil || len(expired) != 1 || expired[0].ID != a.ID {
		t.Fatalf("ListExpiredTrash = %+v err=%v, want A", expired, err)
	}
	res, err := v.PurgeNodes(ctx, []string{a.ID})
	if err != nil || res.Count != 1 || res.PurgedIDs[0] != a.ID {
		t.Fatalf("PurgeNodes = %+v err=%v", res, err)
	}
	if _, err := v.GetNode(ctx, a.ID); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("purged A GetNode err = %v", err)
	}
	if _, err := v.GetNode(ctx, b.ID); err != nil {
		t.Fatalf("B should remain: %v", err)
	}
}

func TestScanObjectReferencesCoversTrashProposalConflictAndLocalFiles(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now), vault.WithObjectGCSafetyWindow(24*time.Hour))

	store := func(c color.RGBA) string {
		rec, err := v.StoreObject(ctx, "a.png", "image/png", sampleAssetPNG(t, c))
		if err != nil {
			t.Fatalf("StoreObject: %v", err)
		}
		return rec.SHA256
	}
	activeSHA := store(color.RGBA{R: 1, A: 255})
	trashSHA := store(color.RGBA{R: 2, A: 255})
	proposalSHA := store(color.RGBA{R: 3, A: 255})
	conflictSHA := store(color.RGBA{R: 4, A: 255})
	orphanSHA := store(color.RGBA{R: 5, A: 255})

	activeNode := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{
		Title: "Active", Kdoc: imageKDoc(activeSHA),
	})
	trashNode := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{
		Title: "Trash", Kdoc: imageKDoc(trashSHA),
	})
	if _, err := v.DeleteNode(ctx, trashNode.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	// Proposal JSON under .vault/proposals with a KDoc target referencing proposalSHA.
	propRaw, _ := json.Marshal(map[string]any{
		"id": "prop_1", "status": "pending", "base_rev": 1,
		"target": imageKDoc(proposalSHA),
	})
	if err := os.WriteFile(filepath.Join(v.RuntimeDir(), "proposals", "prop_1.json"), propRaw, 0o644); err != nil {
		t.Fatalf("write proposal: %v", err)
	}
	// Staged conflict copy referencing conflictSHA.
	staged := vault.Node{
		ID: "01CONFLICTNODE000000000001", Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile,
		Title: "Remote", Tags: []string{},
		ContentHash: vault.ObjectContentHash(conflictSHA),
		Payload:     &vault.ObjectRef{ObjectID: conflictSHA, Filename: "c.png", MimeType: "image/png", ByteSize: 10},
		CreatedAt:   clock.Now(), UpdatedAt: clock.Now(),
	}
	rawNode, _ := vault.CanonicalEnvelopeJSON(&staged)
	if err := os.WriteFile(filepath.Join(v.RuntimeDir(), "conflicts", "01CONFLICTNODE000000000001.remote.json"), rawNode, 0o644); err != nil {
		t.Fatalf("write conflict: %v", err)
	}

	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	if scan.Unsafe {
		t.Fatalf("unexpected unsafe scan: %v", scan.Warnings)
	}
	for name, sha := range map[string]string{
		"active": activeSHA, "trash": trashSHA, "proposal": proposalSHA, "conflict": conflictSHA,
		"active_payload": activeNode.Payload.ObjectID, "trash_payload": trashNode.Payload.ObjectID,
	} {
		if !scan.Referenced[sha] {
			t.Fatalf("%s object %s not referenced", name, sha)
		}
	}
	if scan.Referenced[orphanSHA] {
		t.Fatalf("orphan object wrongly referenced")
	}
	// 5 images + 2 externalized kdoc payload objects.
	if len(scan.Local) != 7 {
		t.Fatalf("local objects = %d, want 7", len(scan.Local))
	}

	// Unparseable proposal makes scan unsafe.
	if err := os.WriteFile(filepath.Join(v.RuntimeDir(), "proposals", "broken.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write broken proposal: %v", err)
	}
	scan2, err := v.ScanObjectReferences(ctx)
	if err != nil || !scan2.Unsafe {
		t.Fatalf("broken proposal scan unsafe=%v err=%v", scan2.Unsafe, err)
	}

	// RemoveObject removes local file + index row.
	removed, err := v.RemoveObject(ctx, orphanSHA)
	if err != nil || !removed {
		t.Fatalf("RemoveObject = %v err=%v", removed, err)
	}
	if _, err := v.GetObjectRecord(ctx, orphanSHA); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("object record still present: %v", err)
	}
	again, err := v.RemoveObject(ctx, orphanSHA)
	if err != nil || again {
		t.Fatalf("second RemoveObject = %v err=%v", again, err)
	}
}
