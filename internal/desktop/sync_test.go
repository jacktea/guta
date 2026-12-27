package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
	"github.com/jacktea/guta/internal/websync/webtest"
)

func desktopRemoteDoc(t *testing.T, srv *webtest.Server, id string) *vault.Node {
	t.Helper()
	raw, ok := srv.Data("nodes/" + id + vault.NodeFileSuffix)
	if !ok {
		t.Fatalf("remote doc %s missing", id)
	}
	var node vault.Node
	if err := json.Unmarshal(raw, &node); err != nil {
		t.Fatalf("parse remote doc: %v", err)
	}
	if node.Tags == nil {
		node.Tags = []string{}
	}
	return &node
}

func putDesktopRemoteKDoc(t *testing.T, srv *webtest.Server, node *vault.Node, kdoc map[string]any) {
	t.Helper()
	body, err := vault.CanonicalJSON(kdoc)
	if err != nil {
		t.Fatalf("CanonicalJSON(kdoc): %v", err)
	}
	sha := vault.SumSHA256Hex(body)
	srv.SetFile("objects/"+sha[:2]+"/"+sha+".json", body)
	node.Payload = &vault.ObjectRef{
		ObjectID:      sha,
		Filename:      vault.KDocPayloadFilename,
		MimeType:      vault.KDocMimeType,
		ByteSize:      int64(len(body)),
		SchemaVersion: vault.KDocPayloadSchemaVersion,
	}
	node.ContentHash = vault.ObjectContentHash(sha)
}

func putDesktopRemoteDoc(t *testing.T, srv *webtest.Server, node *vault.Node) {
	t.Helper()
	if node.Payload != nil && node.Payload.ObjectID != "" {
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

func desktopRemoteKDoc(t *testing.T, srv *webtest.Server, node *vault.Node) map[string]any {
	t.Helper()
	if node == nil || node.Payload == nil || node.Payload.ObjectID == "" {
		return nil
	}
	sha := node.Payload.ObjectID
	raw, ok := srv.Data("objects/" + sha[:2] + "/" + sha + ".json")
	if !ok {
		t.Fatalf("remote kdoc object %s missing", sha)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse remote kdoc: %v", err)
	}
	return doc
}

func setupDesktopSync(t *testing.T) (context.Context, *desktop.ShellState, *fakeEditorRuntime, *webtest.Server, vault.Node) {
	t.Helper()
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "Sync Doc", testDocMap("base"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "keychain-secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	return ctx, state, rt, srv, doc
}

func TestDesktopSyncDirtyBufferInterceptionRoutesToConflict(t *testing.T) {
	ctx, state, rt, srv, doc := setupDesktopSync(t)
	baselineNode, err := state.App().GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode baseline: %v", err)
	}
	if baselineNode.Rev != 1 {
		t.Fatalf("baseline rev = %d, want 1", baselineNode.Rev)
	}

	// Remote changes while the WebView holds uncommitted user input.
	remote := desktopRemoteDoc(t, srv, doc.ID)
	putDesktopRemoteKDoc(t, srv, remote, testDocMap("remote content that must not win"))
	remote.Rev++
	putDesktopRemoteDoc(t, srv, remote)

	draft := testDocMap("user typing draft")
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   doc.ID,
		Dirty:   true,
		EditSeq: 1,
		Kdoc:    draft,
	})
	res, err := state.SyncNow(ctx)
	if err != nil {
		t.Fatalf("SyncNow dirty guard: %v", err)
	}
	if res.Conflicts != 1 || res.Pulled != 0 || res.Pushed != 0 {
		t.Fatalf("dirty sync result = %+v, want conflict only", res)
	}
	// Uncommitted input was flushed to local storage and preserved; the live
	// editor view was never replaced by remote content.
	if buf := rt.buffer(); buf.DocID != doc.ID || kdocTextFromMap(buf.Kdoc) != "user typing draft" {
		t.Fatalf("dirty guard replaced editor buffer with remote content: %+v", buf)
	}
	if active := rt.activeDocument(); active.DocID != doc.ID || active.Replace != nil {
		t.Fatalf("dirty guard hot-refreshed editor view: %+v", active)
	}
	local, err := state.App().GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode after dirty sync: %v", err)
	}
	if got := kdocTextFromMap(readDesktopNodeKDoc(t, state.App().ActiveVault(), local)); got != "user typing draft" {
		t.Fatalf("local content = %q, want flushed draft", got)
	}
	if local.Rev <= baselineNode.Rev {
		t.Fatalf("local draft was not flushed: rev %d", local.Rev)
	}
	// Remote still has remote content (never overwritten by local draft).
	rn := desktopRemoteDoc(t, srv, doc.ID)
	if got := kdocTextFromMap(desktopRemoteKDoc(t, srv, rn)); got != "remote content that must not win" {
		t.Fatalf("remote content = %q", got)
	}
	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	if conflicts[0].NodeID != doc.ID || conflicts[0].Kind != websync.ConflictContent {
		t.Fatalf("conflict = %+v", conflicts[0])
	}
	staged, err := state.App().LoadConflictRemoteNode(ctx, conflicts[0])
	if err != nil || staged.Payload == nil || staged.Payload.ObjectID != rn.Payload.ObjectID {
		t.Fatalf("staged remote node = %+v err=%v, want payload object %s", staged, err, rn.Payload.ObjectID)
	}
	// Opening conflict merge fetches the staged remote KDoc object so both sides render.
	panel, err := state.OpenConflictMerge(ctx, conflicts[0].ID)
	if err != nil {
		t.Fatalf("OpenConflictMerge: %v", err)
	}
	if !panel.ContentConflict {
		t.Fatalf("conflict panel = %+v", panel)
	}
	if got := kdocTextFromMap(readDesktopNodeKDoc(t, state.App().ActiveVault(), staged)); got != "remote content that must not win" {
		t.Fatalf("staged remote kdoc after OpenConflictMerge = %q", got)
	}
	if state.SyncConflictCount.Peek() != 1 {
		t.Fatalf("SyncConflictCount = %d, want 1", state.SyncConflictCount.Peek())
	}
}

func TestDesktopSyncCleanRemoteUpdateHotRefreshesWithReplaceOptions(t *testing.T) {
	ctx, state, rt, srv, doc := setupDesktopSync(t)
	// Ensure the fake buffer is clean at the current local revision.
	node, _ := state.App().GetNode(ctx, doc.ID)
	rt.setBuffer(desktop.EditorBuffer{DocID: doc.ID, Dirty: false, EditSeq: 0, Rev: node.Rev, Kdoc: readDesktopNodeKDoc(t, state.App().ActiveVault(), node)})

	remote := desktopRemoteDoc(t, srv, doc.ID)
	remote.Title = "Remote Title"
	putDesktopRemoteKDoc(t, srv, remote, testDocMap("remote hot refreshed content"))
	remote.Rev = 4
	putDesktopRemoteDoc(t, srv, remote)

	res, err := state.SyncNow(ctx)
	if err != nil {
		t.Fatalf("SyncNow clean pull: %v", err)
	}
	if res.Pulled != 1 || res.Conflicts != 0 {
		t.Fatalf("clean sync result = %+v", res)
	}
	applied := rt.activeDocument()
	if applied.DocID != doc.ID || kdocTextFromMap(applied.Kdoc) != "remote hot refreshed content" {
		t.Fatalf("hot refresh applied doc = %+v", applied)
	}
	if applied.Replace == nil {
		t.Fatalf("hot refresh missing replace options")
	}
	if !applied.Replace.PreserveSelection || applied.Replace.AddToHistory || applied.Replace.EmitUpdate {
		t.Fatalf("replace options = %+v, want preserveSelection true, addToHistory false, emitUpdate false", applied.Replace)
	}
	tab := rt.buffer()
	if tab.Dirty {
		t.Fatalf("hot refresh left editor dirty")
	}
	local, _ := state.App().GetNode(ctx, doc.ID)
	if local.Title != "Remote Title" || local.Rev != 4 {
		t.Fatalf("local after hot refresh = %+v", local)
	}
	tabs, _ := state.ListTabs(ctx)
	if len(tabs) != 1 || tabs[0].Title != "Remote Title" || tabs[0].Rev != 4 || tabs[0].Dirty {
		t.Fatalf("tabs after hot refresh = %+v", tabs)
	}
	rec, ok, _ := state.App().ActiveVault().SyncState().Get(ctx, doc.ID)
	if !ok || rec.LocalDirty {
		t.Fatalf("hot refresh caused local write loop: %+v ok=%v", rec, ok)
	}
	if strings.Contains(state.SyncStatusText.Peek(), "conflict") {
		t.Fatalf("unexpected conflict status text: %q", state.SyncStatusText.Peek())
	}
	// emitUpdate:false hot refresh updated the persisted baseline: probing stays
	// clean and flushing does not create a false-dirty save loop.
	status, err := state.ProbeDirtyBuffer(ctx)
	if err != nil || status.Dirty {
		t.Fatalf("probe after hot refresh = %+v err=%v, want clean", status, err)
	}
	flushRes, err := state.FlushActive(ctx)
	if err != nil || flushRes.Saved {
		t.Fatalf("FlushActive after hot refresh = %+v err=%v, want clean no-op", flushRes, err)
	}
	if after, _ := state.App().GetNode(ctx, doc.ID); after.Rev != 4 {
		t.Fatalf("hot refresh false-dirty save bumped rev to %d, want 4", after.Rev)
	}

	// Focus pull path also refreshes remote changes on open clean document.
	remote2 := desktopRemoteDoc(t, srv, doc.ID)
	putDesktopRemoteKDoc(t, srv, remote2, testDocMap("focus refreshed"))
	remote2.Rev = 5
	putDesktopRemoteDoc(t, srv, remote2)
	res, err = state.OnWindowFocus(ctx)
	if err != nil {
		t.Fatalf("OnWindowFocus: %v", err)
	}
	if res.Pulled != 1 {
		t.Fatalf("OnWindowFocus result = %+v", res)
	}
	applied = rt.activeDocument()
	if kdocTextFromMap(applied.Kdoc) != "focus refreshed" {
		t.Fatalf("focus hot refresh content = %+v", applied)
	}
}

func TestDesktopHostBridgeSyncAPIsAndUIState(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "Bridge Sync", testDocMap("bridge"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	cfgInfo, err := bridge.ConfigureWebDAV(ctx, desktop.WebDAVConfigRequest{
		RemoteURL: srv.URL(),
		Username:  "user",
		Password:  "bridge-secret",
	})
	if err != nil {
		t.Fatalf("bridge.ConfigureWebDAV: %v", err)
	}
	if !cfgInfo.Configured || !cfgInfo.Bound || cfgInfo.RemoteURL != srv.URL() {
		t.Fatalf("configInfo = %+v", cfgInfo)
	}
	// Password is not in persisted config file.
	rawCfg, err := os.ReadFile(filepath.Join(root, ".vault", "sync_config.json"))
	if err != nil || strings.Contains(string(rawCfg), "bridge-secret") {
		t.Fatalf("sync_config leaked password err=%v raw=%s", err, rawCfg)
	}
	status, err := bridge.SyncNow(ctx)
	if err != nil {
		t.Fatalf("bridge.SyncNow: %v", err)
	}
	if !status.Configured || status.Pushed != 1 || status.LastSyncAt == nil {
		t.Fatalf("sync status after push = %+v", status)
	}
	if !srv.Exists("nodes/" + doc.ID + vault.NodeFileSuffix) {
		t.Fatalf("bridge sync did not push doc")
	}
	if state.SyncStatusText.Peek() == "" || state.SyncStatusText.Peek() == "Sync: not configured" {
		t.Fatalf("SyncStatusText = %q", state.SyncStatusText.Peek())
	}
	if got, err := bridge.ListConflicts(ctx); err != nil || len(got) != 0 {
		t.Fatalf("bridge.ListConflicts = %+v err=%v", got, err)
	}
	// Mismatch via bridge returns clear error and blocks sync.
	otherSrv := webtest.New()
	t.Cleanup(otherSrv.Close)
	otherMeta := vault.Meta{VaultID: "01OTHERVAULTID00000000000", SchemaVersion: vault.CurrentSchemaVersion}
	rawOther, _ := vault.CanonicalJSON(otherMeta)
	otherSrv.SetFile("vault.json", rawOther)
	if _, err := bridge.ConfigureWebDAV(ctx, desktop.WebDAVConfigRequest{RemoteURL: otherSrv.URL(), Username: "u", Password: "p"}); !errors.Is(err, websync.ErrVaultIDMismatch) {
		t.Fatalf("mismatch configure error = %v, want ErrVaultIDMismatch", err)
	}
	if !strings.Contains(state.StatusMessage.Peek(), "mismatch") {
		t.Fatalf("StatusMessage = %q, want mismatch indication", state.StatusMessage.Peek())
	}
}

func TestDesktopSyncRemoteDeletionClosesCleanOpenTab(t *testing.T) {
	ctx, state, rt, srv, doc := setupDesktopSync(t)
	// Clean open tab; remote doc physically deleted.
	srv.DeleteFile("nodes/" + doc.ID + vault.NodeFileSuffix)
	res, err := state.SyncNow(ctx)
	if err != nil {
		t.Fatalf("SyncNow remote delete: %v", err)
	}
	if res.Removed != 1 {
		t.Fatalf("remote delete result = %+v", res)
	}
	if _, err := state.App().GetNode(ctx, doc.ID); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("local node still present after remote delete: %v", err)
	}
	tabs, _ := state.ListTabs(ctx)
	if len(tabs) != 0 {
		t.Fatalf("open tab not closed after remote delete: %+v", tabs)
	}
	if active := rt.activeDocument(); active.HasDocument || rt.buffer().DocID != "" {
		t.Fatalf("editor runtime not cleared after remote delete: active=%+v buffer=%+v", active, rt.buffer())
	}
}
