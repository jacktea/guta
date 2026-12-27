package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/secretstore"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
	"github.com/jacktea/guta/internal/websync/webtest"
)

func kdocWithImage(assetID string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "image",
				"id":   "img1",
				"attrs": map[string]any{
					"assetId": assetID,
					"altText": "pic",
				},
			},
		},
	}
}

func textFromKDoc(doc map[string]any) string {
	if doc == nil {
		return ""
	}
	paras, _ := doc["content"].([]any)
	if len(paras) == 0 {
		return ""
	}
	para, _ := paras[0].(map[string]any)
	content, _ := para["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

func nodeKDocText(t *testing.T, a *app.App, node *vault.Node) string {
	t.Helper()
	if node == nil {
		return ""
	}
	doc, err := a.ReadNodeKDoc(node)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(%s): %v", node.ID, err)
	}
	return textFromKDoc(doc)
}

func remoteNodeKDocText(t *testing.T, srv *webtest.Server, node *vault.Node) string {
	t.Helper()
	if node == nil || node.Payload == nil {
		return ""
	}
	id := node.Payload.ObjectID
	raw, ok := srv.Data("objects/" + id[:2] + "/" + id + ".json")
	if !ok {
		t.Fatalf("remote object %s missing", id)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode remote kdoc object: %v", err)
	}
	return textFromKDoc(doc)
}

func setRemoteNodeKDoc(t *testing.T, a *app.App, srv *webtest.Server, node *vault.Node, body map[string]any) {
	t.Helper()
	ref, err := a.ActiveVault().StoreKDocPayload(context.Background(), body)
	if err != nil {
		t.Fatalf("StoreKDocPayload: %v", err)
	}
	_, raw, err := a.ActiveVault().ReadObjectBytes(context.Background(), ref.ObjectID)
	if err != nil {
		t.Fatalf("ReadObjectBytes: %v", err)
	}
	srv.SetFile("objects/"+ref.ObjectID[:2]+"/"+ref.ObjectID+".json", raw)
	node.Payload = ref
	node.ContentHash = vault.ObjectContentHash(ref.ObjectID)
}

func putRemoteAppNode(t *testing.T, srv *webtest.Server, node *vault.Node) {
	t.Helper()
	if node.Payload != nil {
		node.ContentHash = vault.ObjectContentHash(node.Payload.ObjectID)
	}
	if node.Tags == nil {
		node.Tags = []string{}
	}
	raw, err := vault.CanonicalEnvelopeJSON(node)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON: %v", err)
	}
	srv.SetFile("nodes/"+node.ID+vault.NodeFileSuffix, raw)
}

func fetchRemoteAppNode(t *testing.T, srv *webtest.Server, id string) *vault.Node {
	t.Helper()
	raw, ok := srv.Data("nodes/" + id + vault.NodeFileSuffix)
	if !ok {
		t.Fatalf("remote doc %s missing", id)
	}
	var n vault.Node
	if err := json.Unmarshal(raw, &n); err != nil {
		t.Fatalf("parse remote node: %v", err)
	}
	if n.Tags == nil {
		n.Tags = []string{}
	}
	return &n
}

func newAppWithServer(t *testing.T, clock *websync.FakeClock, vaultOpts ...vault.Option) (*app.App, *webtest.Server, string, vault.Meta) {
	t.Helper()
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	a := app.New()
	a.SetSecretStore(secretstore.NewMemoryStore())
	a.SetSyncClock(clock)
	opts := append([]vault.Option{vault.WithClock(clock.Now)}, vaultOpts...)
	root := filepath.Join(t.TempDir(), "vault")
	v, err := a.CreateVault(ctx, root, opts...)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	if _, err := a.ConfigureWebDAV(ctx, websync.WebDAVSettings{RemoteURL: srv.URL(), Username: "u", Password: "p"}); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	return a, srv, root, v.Meta()
}

func TestAppResolveContentConflictPersistsMergedAndNextSyncOverwritesRemote(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	doc, err := a.CreateDocument(ctx, nil, "Conflict Doc", sampleKDoc("base"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	local, err := a.UpdateDocument(ctx, doc.ID, sampleKDoc("local version"))
	if err != nil {
		t.Fatalf("UpdateDocument local: %v", err)
	}
	remote := fetchRemoteAppNode(t, srv, doc.ID)
	remote.Title = "Remote Title"
	remote.Tags = []string{"remote-tag"}
	setRemoteNodeKDoc(t, a, srv, remote, sampleKDoc("remote version"))
	remote.Rev++
	putRemoteAppNode(t, srv, remote)

	res, err := a.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 || res.Pushed != 0 {
		t.Fatalf("conflict SyncNow = %+v err=%v", res, err)
	}
	// Local working copy stays untouched.
	gotLocal, _ := a.GetNode(ctx, doc.ID)
	if nodeKDocText(t, a, gotLocal) != "local version" || gotLocal.Rev != local.Rev {
		t.Fatalf("local overwritten during conflict: %+v", gotLocal)
	}
	conflicts, err := a.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 || conflicts[0].Kind != websync.ConflictContent {
		t.Fatalf("conflicts = %+v err=%v", conflicts, err)
	}
	detail, err := a.GetConflictDetail(ctx, conflicts[0].ID)
	if err != nil || !detail.ContentConflict || detail.MetadataOnly || detail.Local == nil || detail.Remote == nil {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	if detail.DefaultChoice.Title != app.ChoiceLocal || detail.DefaultChoice.DeletedAt != app.ChoiceLocal {
		t.Fatalf("unexpected default choices: %+v", detail.DefaultChoice)
	}
	stagedPath := a.ConflictStagedPath(conflicts[0])
	if stagedPath == "" {
		t.Fatalf("staged path empty")
	}

	// Invalid merged KDoc must fail without persisting or clearing the conflict.
	beforeRev := gotLocal.Rev
	_, err = a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflicts[0].ID,
		Metadata:   detail.DefaultChoice,
		Kdoc: map[string]any{
			"schema": "kdoc", "version": 1, "type": "document",
			"content": []any{map[string]any{"type": "paragraph", "id": "p1"}},
		},
	})
	if !errors.Is(err, vault.ErrInvalidDocument) {
		t.Fatalf("invalid ResolveConflict error = %v, want ErrInvalidDocument", err)
	}
	stillLocal, _ := a.GetNode(ctx, doc.ID)
	if stillLocal.Rev != beforeRev || nodeKDocText(t, a, stillLocal) != "local version" {
		t.Fatalf("invalid resolution persisted: %+v", stillLocal)
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 1 || cs[0].ID != conflicts[0].ID {
		t.Fatalf("invalid resolution cleared conflict: %+v", cs)
	}

	mergedKdoc := sampleKDoc("merged body")
	metadata := app.MetadataMergeChoice{
		Title:     app.ChoiceRemote,
		ParentID:  app.ChoiceLocal,
		SortOrder: app.ChoiceLocal,
		Tags:      app.ChoiceRemote,
		DeletedAt: app.ChoiceLocal,
	}
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflicts[0].ID,
		Metadata:   metadata,
		Kdoc:       mergedKdoc,
	})
	if err != nil {
		t.Fatalf("ResolveConflict: %v", err)
	}
	if resolved.Rev != beforeRev+1 || resolved.Title != "Remote Title" || !slices.Equal(resolved.Tags, []string{"remote-tag"}) {
		t.Fatalf("resolved node = %+v", resolved)
	}
	if nodeKDocText(t, a, resolved) != "merged body" {
		t.Fatalf("resolved kdoc text = %q", nodeKDocText(t, a, resolved))
	}
	wantRef, err := a.ActiveVault().StoreKDocPayload(ctx, mergedKdoc)
	if err != nil {
		t.Fatalf("StoreKDocPayload(merged): %v", err)
	}
	wantHash := vault.ObjectContentHash(wantRef.ObjectID)
	if resolved.ContentHash != wantHash {
		t.Fatalf("content_hash = %q, want %q", resolved.ContentHash, wantHash)
	}
	rec, ok, err := a.ActiveVault().SyncState().Get(ctx, doc.ID)
	if err != nil || !ok || !rec.LocalDirty || rec.ContentHash != wantHash {
		t.Fatalf("sync record = %+v ok=%v err=%v", rec, ok, err)
	}
	if rec.FileSHA256 != mustFileSHA(t, a, doc.ID) {
		t.Fatalf("sync file_sha256 not updated")
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("conflict not cleared: %+v", cs)
	}
	if _, err := os.Stat(stagedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged conflict file still exists: %v", err)
	}
	if a.SyncStatus().Conflicts != 0 {
		t.Fatalf("status conflicts = %d", a.SyncStatus().Conflicts)
	}

	// Next sync pushes the merged node and overwrites the remote copy.
	res2, err := a.SyncNow(ctx)
	if err != nil || res2.Pushed != 1 || res2.Conflicts != 0 {
		t.Fatalf("post-resolve SyncNow = %+v err=%v", res2, err)
	}
	rn := fetchRemoteAppNode(t, srv, doc.ID)
	if rn.Title != "Remote Title" || remoteNodeKDocText(t, srv, rn) != "merged body" || rn.Rev != resolved.Rev {
		t.Fatalf("remote after resolution = %+v", rn)
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("resolution re-conflicted: %+v", cs)
	}
}

func mustFileSHA(t *testing.T, a *app.App, id string) string {
	t.Helper()
	n, err := a.GetNode(context.Background(), id)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	h, err := vault.FileSHA256(n)
	if err != nil {
		t.Fatalf("FileSHA256: %v", err)
	}
	return h
}

func TestAppResolveMetadataOnlyConflictDefaultsDeletedAtToNonDeletedSide(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	doc, err := a.CreateDocument(ctx, nil, "Meta Doc", sampleKDoc("same body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	// Local soft-deletes the document.
	if _, err := a.DeleteNode(ctx, doc.ID); err != nil {
		t.Fatalf("DeleteNode local: %v", err)
	}
	// Remote keeps it active and renames/tags it.
	remote := fetchRemoteAppNode(t, srv, doc.ID)
	remote.Title = "Remote Renamed"
	remote.Tags = []string{"remote"}
	remote.Rev++
	putRemoteAppNode(t, srv, remote)

	res, err := a.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("metadata conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 || conflicts[0].Kind != websync.ConflictMetadata {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	detail, err := a.GetConflictDetail(ctx, conflicts[0].ID)
	if err != nil || !detail.MetadataOnly || detail.ContentConflict {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	if detail.Local.DeletedAt == nil || detail.Remote.DeletedAt != nil {
		t.Fatalf("expected local deleted and remote active")
	}
	// Conservative default: deleted_at picks the non-deleted (remote) side.
	if detail.DefaultChoice.DeletedAt != app.ChoiceRemote {
		t.Fatalf("deleted_at default = %q, want remote", detail.DefaultChoice.DeletedAt)
	}
	// Opposite polarity unit check.
	active := &vault.Node{}
	deletedNode := &vault.Node{DeletedAt: &[]time.Time{clock.Now()}[0]}
	if got := app.DefaultMetadataMergeChoice(active, deletedNode); got.DeletedAt != app.ChoiceLocal {
		t.Fatalf("local-active remote-deleted default = %q, want local", got.DeletedAt)
	}
	if got := app.DefaultMetadataMergeChoice(deletedNode, active); got.DeletedAt != app.ChoiceRemote {
		t.Fatalf("local-deleted remote-active default = %q, want remote", got.DeletedAt)
	}

	choice := detail.DefaultChoice
	choice.Title = app.ChoiceRemote
	choice.Tags = app.ChoiceRemote
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflicts[0].ID,
		Metadata:   choice,
	})
	if err != nil {
		t.Fatalf("ResolveConflict metadata: %v", err)
	}
	if resolved.DeletedAt != nil || resolved.DeletedBatchID != nil {
		t.Fatalf("resolution did not adopt non-deleted side: %+v", resolved)
	}
	if resolved.Title != "Remote Renamed" || !slices.Equal(resolved.Tags, []string{"remote"}) {
		t.Fatalf("metadata choices not applied: %+v", resolved)
	}
	if resolved.Rev != detail.Local.Rev+1 {
		t.Fatalf("rev = %d, want %d", resolved.Rev, detail.Local.Rev+1)
	}
	if nodeKDocText(t, a, resolved) != "same body" {
		t.Fatalf("metadata-only resolution changed body: %q", nodeKDocText(t, a, resolved))
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("conflict not cleared: %+v", cs)
	}
	res2, err := a.SyncNow(ctx)
	if err != nil || res2.Pushed != 1 || res2.Conflicts != 0 {
		t.Fatalf("post metadata resolve sync = %+v err=%v", res2, err)
	}
	rn := fetchRemoteAppNode(t, srv, doc.ID)
	if rn.DeletedAt != nil || rn.Title != "Remote Renamed" {
		t.Fatalf("remote after metadata resolve = %+v", rn)
	}
}

func TestAppTrashPurgeSendsRemoteDeleteAndAutoPurgesExpired(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock, vault.WithTrashRetention(2*time.Hour))
	doc, err := a.CreateDocument(ctx, nil, "Purge Doc", sampleKDoc("body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	remotePath := "nodes/" + doc.ID + vault.NodeFileSuffix
	if !srv.Exists(remotePath) {
		t.Fatalf("remote doc missing after sync")
	}
	if _, err := a.DeleteNode(ctx, doc.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("sync soft delete: %v", err)
	}
	if !srv.Exists(remotePath) {
		t.Fatalf("soft-deleted node should still exist remotely")
	}
	clock.Advance(3 * time.Hour)
	res, err := a.SyncNow(ctx)
	if err != nil {
		t.Fatalf("expired auto purge sync: %v", err)
	}
	if res.Purged != 1 {
		t.Fatalf("sync Purged = %d, want 1", res.Purged)
	}
	if srv.Exists(remotePath) {
		t.Fatalf("remote expired trash still exists after DELETE")
	}
	if _, err := a.GetNode(ctx, doc.ID); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("local expired trash still exists: %v", err)
	}

	// Manual empty trash immediately deletes both local and remote.
	doc2, err := a.CreateDocument(ctx, nil, "Manual Purge", sampleKDoc("body2"))
	if err != nil {
		t.Fatalf("CreateDocument doc2: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("sync doc2: %v", err)
	}
	if _, err := a.DeleteNode(ctx, doc2.ID); err != nil {
		t.Fatalf("DeleteNode doc2: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("sync delete doc2: %v", err)
	}
	remotePath2 := "nodes/" + doc2.ID + vault.NodeFileSuffix
	if !srv.Exists(remotePath2) {
		t.Fatalf("remote doc2 missing before empty trash")
	}
	purged, err := a.EmptyTrash(ctx)
	if err != nil || purged.Count != 1 || purged.PurgedIDs[0] != doc2.ID {
		t.Fatalf("EmptyTrash = %+v err=%v", purged, err)
	}
	if srv.Exists(remotePath2) {
		t.Fatalf("remote doc2 still exists after EmptyTrash")
	}
	if _, err := a.GetNode(ctx, doc2.ID); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("local doc2 still exists after EmptyTrash: %v", err)
	}
	if srv.Counters()["delete"] < 2 {
		t.Fatalf("expected remote DELETE calls, got %d", srv.Counters()["delete"])
	}
}

func samplePNGData(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func storeTestAsset(t *testing.T, a *app.App, c color.RGBA) (string, []byte) {
	t.Helper()
	data := samplePNGData(t, c)
	rec, err := a.ActiveVault().StoreObject(context.Background(), "a.png", "image/png", data)
	if err != nil {
		t.Fatalf("StoreObject: %v", err)
	}
	return rec.SHA256, data
}

func TestAppAssetGCSafeScanKeepsReferencesAndRemovesOnlyOldOrphans(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	clock := websync.NewFakeClock(start)
	a, srv, _, _ := newAppWithServer(t, clock, vault.WithObjectGCSafetyWindow(24*time.Hour))

	activeSHA, _ := storeTestAsset(t, a, color.RGBA{R: 1, A: 255})
	trashSHA, _ := storeTestAsset(t, a, color.RGBA{R: 2, A: 255})
	proposalSHA, _ := storeTestAsset(t, a, color.RGBA{R: 3, A: 255})
	conflictSHA, _ := storeTestAsset(t, a, color.RGBA{R: 4, A: 255})
	orphanSHA, orphanData := storeTestAsset(t, a, color.RGBA{R: 5, A: 255})
	remoteOnlySHA := vault.SumSHA256Hex(samplePNGData(t, color.RGBA{R: 6, A: 255}))

	// Referenced by active doc.
	activeCreated, err := a.CreateDocument(ctx, nil, "Active", kdocWithImage(activeSHA))
	if err != nil {
		t.Fatalf("create active: %v", err)
	}
	// Referenced only by soft-deleted doc.
	trashDoc, err := a.CreateDocument(ctx, nil, "Trash", kdocWithImage(trashSHA))
	if err != nil {
		t.Fatalf("create trash: %v", err)
	}
	if _, err := a.DeleteNode(ctx, trashDoc.ID); err != nil {
		t.Fatalf("soft delete trash doc: %v", err)
	}
	// Referenced only by pending proposal.
	proposalRaw, _ := json.Marshal(map[string]any{
		"id": "prop_1", "status": "pending", "base_rev": 1,
		"target": kdocWithImage(proposalSHA),
	})
	if err := os.WriteFile(filepath.Join(a.ActiveVault().RuntimeDir(), "proposals", "prop_1.json"), proposalRaw, 0o644); err != nil {
		t.Fatalf("write proposal: %v", err)
	}
	// Referenced only by a real staged conflict copy.
	conflictDoc, err := a.CreateDocument(ctx, nil, "Conflict Source", sampleKDoc("base"))
	if err != nil {
		t.Fatalf("create conflict source: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("sync base: %v", err)
	}
	if _, err := a.UpdateDocument(ctx, conflictDoc.ID, sampleKDoc("local change")); err != nil {
		t.Fatalf("local update: %v", err)
	}
	remote := fetchRemoteAppNode(t, srv, conflictDoc.ID)
	setRemoteNodeKDoc(t, a, srv, remote, kdocWithImage(conflictSHA))
	remote.Rev++
	putRemoteAppNode(t, srv, remote)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("stage conflict sync = %+v err=%v", res, err)
	}

	// Put the old orphan on the remote as well, plus a remote-only old orphan.
	orphanRel := "objects/" + orphanSHA[:2] + "/" + orphanSHA + ".png"
	remoteOnlyRel := "objects/" + remoteOnlySHA[:2] + "/" + remoteOnlySHA + ".png"
	srv.SetFile(orphanRel, orphanData)
	srv.SetFile(remoteOnlyRel, samplePNGData(t, color.RGBA{R: 6, A: 255}))

	// Advance past the safety window, then store a recent unreferenced object.
	clock.Advance(48 * time.Hour)
	recentSHA, _ := storeTestAsset(t, a, color.RGBA{R: 7, A: 255})

	report, err := a.CleanupUnreferencedObjects(ctx)
	if err != nil {
		t.Fatalf("CleanupUnreferencedObjects: %v", err)
	}
	for _, kept := range []string{activeSHA, trashSHA, proposalSHA, conflictSHA, activeCreated.Payload.ObjectID, trashDoc.Payload.ObjectID, remote.Payload.ObjectID} {
		if !slices.Contains(report.KeptIDs, kept) {
			t.Fatalf("referenced object %s not kept: %+v", kept, report)
		}
	}
	if !slices.Contains(report.SkippedIDs, recentSHA) {
		t.Fatalf("recent object %s should be skipped: %+v", recentSHA, report)
	}
	if !slices.Contains(report.RemovedIDs, orphanSHA) || !slices.Contains(report.RemovedIDs, remoteOnlySHA) {
		t.Fatalf("orphan objects not removed: %+v", report)
	}
	// The replaced base KDoc payload object of conflictDoc is also an old
	// unreferenced object (local + remote) now that KDoc payloads live in objects/.
	if report.Kept != 8 || report.Removed != 3 || report.Skipped != 1 ||
		report.RemovedLocal != 2 || report.RemovedRemote != 3 {
		t.Fatalf("report counts = %+v", report)
	}
	if srv.Exists(orphanRel) || srv.Exists(remoteOnlyRel) {
		t.Fatalf("remote orphan objects still exist")
	}
	if _, err := a.ActiveVault().GetObjectRecord(ctx, orphanSHA); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("local orphan still indexed: %v", err)
	}
	if _, err := a.ActiveVault().GetObjectRecord(ctx, recentSHA); err != nil {
		t.Fatalf("recent object removed: %v", err)
	}
	for _, kept := range []string{activeSHA, trashSHA, proposalSHA, conflictSHA} {
		if _, err := a.ActiveVault().GetObjectRecord(ctx, kept); err != nil {
			t.Fatalf("kept object %s missing: %v", kept, err)
		}
	}
	// Never auto-GC objects on document delete.
	activeDoc, _ := a.ListNodes(ctx, vault.ListFilter{})
	var someID string
	for _, n := range activeDoc {
		if n.Title == "Active" {
			someID = n.ID
		}
	}
	if someID == "" {
		t.Fatalf("active doc missing")
	}
	if _, err := a.DeleteNode(ctx, someID); err != nil {
		t.Fatalf("delete active doc: %v", err)
	}
	if _, err := a.ActiveVault().GetObjectRecord(ctx, activeSHA); err != nil {
		t.Fatalf("object auto-GC'd on doc delete: %v", err)
	}

	// Unsafe unparseable proposal blocks all deletions.
	orphan2SHA, _ := storeTestAsset(t, a, color.RGBA{R: 8, A: 255})
	// Make it old.
	clock.Advance(72 * time.Hour)
	_ = orphan2SHA
	if err := os.WriteFile(filepath.Join(a.ActiveVault().RuntimeDir(), "proposals", "broken.json"), []byte("{not-json"), 0o644); err != nil {
		t.Fatalf("write broken proposal: %v", err)
	}
	report2, err := a.CleanupUnreferencedObjects(ctx)
	if err != nil {
		t.Fatalf("unsafe GC error: %v", err)
	}
	if report2.Removed != 0 || report2.Skipped == 0 || len(report2.Warnings) == 0 {
		t.Fatalf("unsafe proposal should block deletions: %+v", report2)
	}
}

func TestAppAssetGCConcurrentCallsAreSerializedAndConfigurableWindow(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	a, _, _, _ := newAppWithServer(t, clock, vault.WithObjectGCSafetyWindow(24*time.Hour))
	sha, _ := storeTestAsset(t, a, color.RGBA{R: 9, A: 255})
	clock.Advance(48 * time.Hour)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	reports := make([]app.ObjectGCResult, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reports[idx], errs[idx] = a.CleanupUnreferencedObjects(ctx)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent GC[%d] error: %v", i, err)
		}
	}
	if reports[0].Removed+reports[1].Removed != 1 {
		t.Fatalf("concurrent GC removed total = %d, want 1", reports[0].Removed+reports[1].Removed)
	}
	if _, err := a.ActiveVault().GetObjectRecord(ctx, sha); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("object not removed: %v", err)
	}

	// Configurable safety window override keeps a recent orphan.
	recent, _ := storeTestAsset(t, a, color.RGBA{R: 10, A: 255})
	big := 365 * 24 * time.Hour
	report, err := a.CleanupUnreferencedObjects(ctx, app.ObjectGCOptions{SafetyWindow: &big})
	if err != nil || !slices.Contains(report.SkippedIDs, recent) {
		t.Fatalf("safety window override failed: %+v err=%v", report, err)
	}
	if _, err := a.ActiveVault().GetObjectRecord(ctx, recent); err != nil {
		t.Fatalf("recent object removed despite override: %v", err)
	}
}

func TestAppRemoteDeletedConflictKeepLocalOrAcceptRemoteDeletion(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)

	// Case 1: keep local and re-publish.
	doc, err := a.CreateDocument(ctx, nil, "Remote Deleted Keep", sampleKDoc("base"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if _, err := a.UpdateDocument(ctx, doc.ID, sampleKDoc("local change")); err != nil {
		t.Fatalf("local update: %v", err)
	}
	srv.DeleteFile("nodes/" + doc.ID + vault.NodeFileSuffix)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("remote deleted sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 || conflicts[0].Kind != websync.ConflictRemoteDeleted {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	detail, err := a.GetConflictDetail(ctx, conflicts[0].ID)
	if err != nil || detail.Remote != nil || detail.Local == nil || detail.Conflict.RemoteDeleted != true {
		t.Fatalf("remote_deleted detail = %+v err=%v", detail, err)
	}
	kept, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: conflicts[0].ID})
	if err != nil || kept == nil || nodeKDocText(t, a, kept) != "local change" {
		t.Fatalf("keep local resolve = %+v err=%v", kept, err)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("re-publish sync = %+v err=%v", res, err)
	}
	rn := fetchRemoteAppNode(t, srv, doc.ID)
	if remoteNodeKDocText(t, srv, rn) != "local change" {
		t.Fatalf("re-published remote = %+v", rn)
	}

	// Case 2: accept remote physical deletion.
	doc2, err := a.CreateDocument(ctx, nil, "Remote Deleted Accept", sampleKDoc("base2"))
	if err != nil {
		t.Fatalf("CreateDocument doc2: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("sync doc2: %v", err)
	}
	if _, err := a.UpdateDocument(ctx, doc2.ID, sampleKDoc("local change 2")); err != nil {
		t.Fatalf("local update doc2: %v", err)
	}
	srv.DeleteFile("nodes/" + doc2.ID + vault.NodeFileSuffix)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("remote deleted sync doc2 = %+v err=%v", res, err)
	}
	conflicts, _ = a.ListConflicts(ctx)
	var c2 websync.Conflict
	for _, c := range conflicts {
		if c.NodeID == doc2.ID && !c.Resolved {
			c2 = c
		}
	}
	if c2.ID == "" {
		t.Fatalf("doc2 conflict missing")
	}
	node2, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: c2.ID, AcceptRemoteDelete: true})
	if err != nil || node2 != nil {
		t.Fatalf("accept remote delete = %+v err=%v", node2, err)
	}
	if _, err := a.GetNode(ctx, doc2.ID); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("local doc2 still exists: %v", err)
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("doc2 conflict not cleared: %+v", cs)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 0 {
		t.Fatalf("post accept sync = %+v err=%v", res, err)
	}
	if srv.Exists("nodes/" + doc2.ID + vault.NodeFileSuffix) {
		t.Fatalf("accepted remote deletion recreated remote doc2")
	}
}
