package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

type mergeFakeRuntime struct {
	*fakeEditorRuntime
	mu         sync.Mutex
	mergeState desktop.ConflictMergeState
	mergeErr   error
}

func (m *mergeFakeRuntime) ProbeConflictMerge(_ context.Context) (desktop.ConflictMergeState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mergeErr != nil {
		return desktop.ConflictMergeState{}, m.mergeErr
	}
	return m.mergeState, nil
}

func (m *mergeFakeRuntime) setMergeState(state desktop.ConflictMergeState) {
	m.mu.Lock()
	m.mergeState = state
	m.mu.Unlock()
}

func newMergeFakeRuntime() *mergeFakeRuntime {
	return &mergeFakeRuntime{fakeEditorRuntime: &fakeEditorRuntime{}}
}

func setupDesktopConflict(t *testing.T) (context.Context, *desktop.ShellState, *mergeFakeRuntime, *fakeEditorRuntime, *webtest.Server, vault.Node) {
	t.Helper()
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &mergeFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "Conflict Doc", testDocMap("base"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	return ctx, state, rt, base, srv, doc
}

func TestDesktopConflictMergeContentDiffFlowAndInvalidRejection(t *testing.T) {
	ctx, state, rt, base, srv, doc := setupDesktopConflict(t)
	// Local change.
	if _, err := state.App().UpdateDocument(ctx, doc.ID, testDocMap("local version")); err != nil {
		t.Fatalf("UpdateDocument local: %v", err)
	}
	// Remote change.
	remote := desktopRemoteDoc(t, srv, doc.ID)
	remote.Title = "Remote Title"
	remote.Tags = []string{"remote"}
	putDesktopRemoteKDoc(t, srv, remote, testDocMap("remote version"))
	remote.Rev++
	putDesktopRemoteDoc(t, srv, remote)

	if res, err := state.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict SyncNow = %+v err=%v", res, err)
	}
	if state.SyncConflictCount.Peek() != 1 || state.ConflictBanner.Peek() == "" {
		t.Fatalf("conflict badge/banner not surfaced: count=%d banner=%q", state.SyncConflictCount.Peek(), state.ConflictBanner.Peek())
	}
	tree := state.TreeItems.Peek()
	foundConflictMark := false
	for _, item := range tree {
		if item.ID == doc.ID && item.HasConflict {
			foundConflictMark = true
		}
	}
	if !foundConflictMark {
		t.Fatalf("tree item not marked with conflict: %+v", tree)
	}

	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	conflictID := conflicts[0].ID
	panel, err := state.OpenConflictMerge(ctx, conflictID)
	if err != nil {
		t.Fatalf("OpenConflictMerge: %v", err)
	}
	if !panel.ContentConflict || panel.MetadataOnly || panel.RemoteDeleted {
		t.Fatalf("panel kind flags = %+v", panel)
	}
	applied := base.activeDocument()
	if applied.ViewMode != desktop.TabViewDiff || applied.ConflictMerge == nil {
		t.Fatalf("runtime did not switch to conflict diff view: %+v", applied)
	}
	if applied.ConflictMerge.ConflictID != conflictID ||
		kdocTextForTest(applied.ConflictMerge.LocalKdoc, "") != "local version" ||
		kdocTextForTest(applied.ConflictMerge.RemoteKdoc, "") != "remote version" {
		t.Fatalf("conflict merge payload = %+v", applied.ConflictMerge)
	}
	if !state.ConflictMergeOpen.Peek() || state.ConflictMergePanel.Peek() == nil {
		t.Fatalf("native merge panel not opened")
	}

	// Metadata field choice updates the panel signal.
	if err := state.SetConflictMergeChoice("title", "remote"); err != nil {
		t.Fatalf("SetConflictMergeChoice: %v", err)
	}
	if got := state.ConflictMergePanel.Peek().Choice.Title; got != app.ChoiceRemote {
		t.Fatalf("title choice = %q, want remote", got)
	}
	if err := state.SetConflictMergeChoice("tags", "remote"); err != nil {
		t.Fatalf("SetConflictMergeChoice tags: %v", err)
	}

	// Invalid merged KDoc from frontend must show error and not persist.
	before, _ := state.App().GetNode(ctx, doc.ID)
	rt.setMergeState(desktop.ConflictMergeState{
		ConflictID: conflictID,
		MergedKdoc: map[string]any{
			"schema": "kdoc", "version": 1, "type": "document",
			"content": []any{map[string]any{"type": "paragraph", "id": "p1"}},
		},
	})
	if _, err := state.ConfirmConflictMerge(ctx); err == nil {
		t.Fatalf("ConfirmConflictMerge should reject invalid merged KDoc")
	}
	after, _ := state.App().GetNode(ctx, doc.ID)
	if after.Rev != before.Rev || kdocTextFromMap(readDesktopNodeKDoc(t, state.App().ActiveVault(), after)) != "local version" || after.Title != before.Title {
		t.Fatalf("invalid merge modified local node: %+v", after)
	}
	if cs, _ := state.ListConflicts(ctx); len(cs) != 1 {
		t.Fatalf("invalid merge cleared conflict: %+v", cs)
	}
	if p := state.ConflictMergePanel.Peek(); p == nil || p.Error == "" {
		t.Fatalf("panel error not surfaced: %+v", p)
	}

	// Valid merged KDoc persists, clears staging and restores the tab view.
	merged := testDocMap("merged version")
	rt.setMergeState(desktop.ConflictMergeState{
		ConflictID: conflictID,
		Decisions:  map[string]string{"blk-p1": "right"},
		MergedKdoc: merged,
	})
	node, err := state.ConfirmConflictMerge(ctx)
	if err != nil {
		t.Fatalf("ConfirmConflictMerge: %v", err)
	}
	if node.Rev != before.Rev+1 || node.Title != "Remote Title" || !slices.Equal(node.Tags, []string{"remote"}) {
		t.Fatalf("resolved node = %+v", node)
	}
	if got := kdocTextFromMap(readDesktopNodeKDoc(t, state.App().ActiveVault(), node)); got != "merged version" {
		t.Fatalf("resolved kdoc = %q", got)
	}
	wantHash, _ := vault.ContentHash(merged)
	if node.ContentHash != wantHash {
		t.Fatalf("content_hash = %q, want %q", node.ContentHash, wantHash)
	}
	if state.ConflictMergeOpen.Peek() || state.ConflictMergePanel.Peek() != nil {
		t.Fatalf("merge panel still open after confirm")
	}
	if cs, _ := state.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("conflict not cleared: %+v", cs)
	}
	restored := base.activeDocument()
	if restored.ViewMode != desktop.TabViewEditor || restored.ConflictMerge != nil {
		t.Fatalf("runtime not restored to editor after resolve: %+v", restored)
	}
	// Next sync pushes merged node and overwrites remote.
	if res, err := state.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("post-resolve SyncNow = %+v err=%v", res, err)
	}
	rn := desktopRemoteDoc(t, srv, doc.ID)
	if rn.Title != "Remote Title" || kdocTextFromMap(desktopRemoteKDoc(t, srv, rn)) != "merged version" {
		t.Fatalf("remote not overwritten: %+v", rn)
	}
}

func TestDesktopMetadataOnlyConflictOpensPanelWithoutDiffView(t *testing.T) {
	ctx, state, _, base, srv, doc := setupDesktopConflict(t)
	// Keep a separate active document open in the editor so deleting doc cleanly
	// closes doc's tab while still proving metadata-only conflict merge does not
	// hijack or clear the active WebView.
	activeDoc, err := state.CreateDocument(ctx, "", "Active Note", map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "p-active",
				"content": []any{
					map[string]any{"type": "text", "text": "still open"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument(activeDoc): %v", err)
	}
	if _, err := state.OpenTab(ctx, activeDoc.ID); err != nil {
		t.Fatalf("OpenTab(activeDoc): %v", err)
	}
	// Local soft delete.
	if _, err := state.DeleteNode(ctx, doc.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	// Remote stays active with new metadata.
	remote := desktopRemoteDoc(t, srv, doc.ID)
	remote.Title = "Remote Active"
	remote.Tags = []string{"remote"}
	remote.Rev++
	putDesktopRemoteDoc(t, srv, remote)
	if res, err := state.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("metadata conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := state.ListConflicts(ctx)
	if len(conflicts) != 1 || conflicts[0].Kind != websync.ConflictMetadata {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	activeBefore := base.activeDocument()
	panel, err := state.OpenConflictMerge(ctx, conflicts[0].ID)
	if err != nil {
		t.Fatalf("OpenConflictMerge metadata: %v", err)
	}
	if !panel.MetadataOnly || panel.ContentConflict || panel.RemoteDeleted {
		t.Fatalf("metadata panel flags = %+v", panel)
	}
	if panel.Choice.DeletedAt != app.ChoiceRemote {
		t.Fatalf("deleted_at default = %q, want remote (non-deleted)", panel.Choice.DeletedAt)
	}
	if activeAfter := base.activeDocument(); activeAfter.DocID != activeBefore.DocID ||
		activeAfter.ViewMode != desktop.TabViewEditor || activeAfter.ConflictMerge != nil {
		t.Fatalf("metadata-only conflict must not switch WebView to diff view: before=%+v after=%+v", activeBefore, activeAfter)
	}
	if len(base.activeDocument().Kdoc["content"].([]any)) == 0 {
		t.Fatalf("metadata-only conflict cleared editor document")
	}
	if err := state.SetConflictMergeChoice("title", "remote"); err != nil {
		t.Fatalf("set title choice: %v", err)
	}
	if err := state.SetConflictMergeChoice("tags", "remote"); err != nil {
		t.Fatalf("set tags choice: %v", err)
	}
	node, err := state.ConfirmConflictMerge(ctx)
	if err != nil {
		t.Fatalf("ConfirmConflictMerge metadata: %v", err)
	}
	if node.DeletedAt != nil || node.Title != "Remote Active" || !slices.Equal(node.Tags, []string{"remote"}) {
		t.Fatalf("metadata resolution = %+v", node)
	}
	if state.ConflictMergeOpen.Peek() {
		t.Fatalf("metadata panel still open")
	}
	if res, err := state.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("metadata resolve sync = %+v err=%v", res, err)
	}
}

func TestDesktopHostBridgeConflictDetailAndMergeResolution(t *testing.T) {
	ctx, state, rt, base, srv, doc := setupDesktopConflict(t)
	bridge := desktop.NewHostBridge(state, "sample")
	if _, err := state.App().UpdateDocument(ctx, doc.ID, testDocMap("local")); err != nil {
		t.Fatalf("local update: %v", err)
	}
	remote := desktopRemoteDoc(t, srv, doc.ID)
	putDesktopRemoteKDoc(t, srv, remote, testDocMap("remote"))
	remote.Rev++
	putDesktopRemoteDoc(t, srv, remote)
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	conflicts, _ := bridge.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("bridge conflicts = %+v", conflicts)
	}
	detail, err := bridge.GetConflictDetail(ctx, conflicts[0].ID)
	if err != nil || !detail.ContentConflict || detail.Local == nil || detail.Remote == nil {
		t.Fatalf("GetConflictDetail = %+v err=%v", detail, err)
	}
	panel, err := bridge.OpenConflictMerge(ctx, conflicts[0].ID)
	if err != nil || !panel.ContentConflict {
		t.Fatalf("OpenConflictMerge = %+v err=%v", panel, err)
	}
	merged := testDocMap("bridge merged")
	rt.setMergeState(desktop.ConflictMergeState{
		ConflictID: conflicts[0].ID,
		MergedKdoc: merged,
	})
	info, err := bridge.ConfirmConflictMerge(ctx)
	if err != nil {
		t.Fatalf("ConfirmConflictMerge: %v", err)
	}
	if info.ID != doc.ID || info.Rev != detail.Local.Rev+1 {
		t.Fatalf("ConfirmConflictMerge info = %+v", info)
	}
	if kdocTextForTest(base.activeDocument().Kdoc, "") != "bridge merged" {
		t.Fatalf("runtime not refreshed with merged content:")
	}

	// Direct facade resolve via HostBridge for metadata-only conflict.
	doc2, err := state.CreateDocument(ctx, "", "Meta", testDocMap("same"))
	if err != nil {
		t.Fatalf("CreateDocument meta: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("sync meta base: %v", err)
	}
	if _, err := state.App().RenameNode(ctx, doc2.ID, "Local Rename"); err != nil {
		t.Fatalf("rename local: %v", err)
	}
	r2 := desktopRemoteDoc(t, srv, doc2.ID)
	r2.Title = "Remote Rename"
	r2.Rev++
	putDesktopRemoteDoc(t, srv, r2)
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("sync meta conflict: %v", err)
	}
	conflicts, _ = bridge.ListConflicts(ctx)
	var metaConflict websync.Conflict
	for _, c := range conflicts {
		if c.NodeID == doc2.ID && !c.Resolved {
			metaConflict = c
		}
	}
	if metaConflict.ID == "" {
		t.Fatalf("metadata conflict missing: %+v", conflicts)
	}
	metaDetail, err := bridge.GetConflictDetail(ctx, metaConflict.ID)
	if err != nil || !metaDetail.MetadataOnly {
		t.Fatalf("meta detail = %+v err=%v", metaDetail, err)
	}
	choice := metaDetail.DefaultChoice
	choice.Title = app.ChoiceRemote
	resolved, err := bridge.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: metaConflict.ID,
		Metadata:   choice,
	})
	if err != nil || resolved.Title != "Remote Rename" {
		t.Fatalf("bridge ResolveConflict = %+v err=%v", resolved, err)
	}
}

func TestDesktopHostBridgeAssetGCTrashPurgeAndSettings(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVaultWithOptions(ctx, root, vault.WithObjectGCSafetyWindow(24*time.Hour)); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	if _, err := bridge.ConfigureWebDAV(ctx, desktop.WebDAVConfigRequest{RemoteURL: srv.URL(), Username: "u", Password: "p"}); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	// Object GC via HostBridge: unreferenced object removed locally and remotely.
	if err := bridge.SetObjectGCSafetyDays(ctx, 0); err != nil {
		t.Fatalf("SetObjectGCSafetyDays: %v", err)
	}
	if got := bridge.GetObjectGCSafetyDays(ctx); got != 0 {
		t.Fatalf("GetObjectGCSafetyDays = %d, want 0", got)
	}
	sha, data := storeDesktopPng(t, state.App(), 33)
	rel := "objects/" + sha[:2] + "/" + sha + ".png"
	srv.SetFile(rel, data)
	result, err := bridge.CleanupUnreferencedObjects(ctx)
	if err != nil || result.Removed != 1 || result.RemovedRemote != 1 || result.RemovedLocal != 1 {
		t.Fatalf("CleanupUnreferencedObjects = %+v err=%v", result, err)
	}
	if srv.Exists(rel) {
		t.Fatalf("remote asset still exists after GC")
	}
	if state.AssetGCReport.Peek() == "" {
		t.Fatalf("AssetGCReport signal not updated")
	}
	// Saving settings input updates the vault window.
	state.AssetGCSafetyDaysInput.Set("5")
	state.SaveAssetGCSafetyDaysFromUI()
	if got := state.App().ObjectGCSafetyWindow(); got != 5*24*time.Hour {
		t.Fatalf("safety window = %v, want 5 days", got)
	}

	// Verify remote trash DELETE through HostBridge.
	doc, err := state.CreateDocument(ctx, "", "Trash Remote", testDocMap("body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := bridge.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	remotePath := "nodes/" + doc.ID + vault.NodeFileSuffix
	if !srv.Exists(remotePath) {
		t.Fatalf("remote doc missing")
	}
	if _, err := bridge.DeleteNode(ctx, doc.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	if _, err := bridge.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow delete: %v", err)
	}
	if purged, err := bridge.EmptyTrash(ctx); err != nil || purged.Count != 1 {
		t.Fatalf("bridge EmptyTrash = %+v err=%v", purged, err)
	}
	if srv.Exists(remotePath) {
		t.Fatalf("remote trash node still exists after bridge EmptyTrash")
	}
	if _, err := os.Stat(filepath.Join(root, "nodes", doc.ID+vault.NodeFileSuffix)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local trash node still exists: %v", err)
	}
	_ = json.Marshal
}
