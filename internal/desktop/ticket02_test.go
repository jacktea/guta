package desktop_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

func TestDesktopSyncAllOfflineToggleAndLazyFetchHooks(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	bridge := desktop.NewHostBridge(state, "sample")
	if _, err := bridge.ConfigureWebDAV(ctx, desktop.WebDAVConfigRequest{RemoteURL: srv.URL(), Username: "u", Password: "p"}); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}

	// Settings toggle wiring from native UI signal -> app/engine -> persisted config.
	if state.SyncAllOffline.Peek() {
		t.Fatalf("SyncAllOffline default = true, want false")
	}
	state.SetSyncAllOfflineFromUI(true)
	if !state.SyncAllOffline.Peek() || !bridge.SyncAllOffline() || !state.App().SyncAllOffline() {
		t.Fatalf("sync-all-offline toggle not wired: signal=%v bridge=%v app=%v",
			state.SyncAllOffline.Peek(), bridge.SyncAllOffline(), state.App().SyncAllOffline())
	}
	info, err := bridge.GetSyncStatus(ctx)
	if err != nil {
		t.Fatalf("GetSyncStatus: %v", err)
	}
	if !info.WebDAV.SyncAllOffline {
		t.Fatalf("SyncStatusInfo.WebDAV.SyncAllOffline = false, want true")
	}
	if err := bridge.SetSyncAllOffline(ctx, false); err != nil {
		t.Fatalf("bridge.SetSyncAllOffline(false): %v", err)
	}
	if state.SyncAllOffline.Peek() || bridge.SyncAllOffline() {
		t.Fatalf("sync-all-offline toggle not disabled")
	}

	// Lazy asset threshold hooks.
	if err := bridge.SetLazyAssetThreshold(ctx, 2048); err != nil {
		t.Fatalf("bridge.SetLazyAssetThreshold: %v", err)
	}
	if got := bridge.LazyAssetThreshold(); got != 2048 {
		t.Fatalf("bridge.LazyAssetThreshold = %d, want 2048", got)
	}

	// FetchAsset / EnsureNodeAssets hooks are callable and IPC-safe (no callback params).
	v := state.App().ActiveVault()
	rec, err := v.StoreBlobObject(ctx, "hook.pdf", "application/pdf", []byte("%PDF-1.4\nhook\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	doc, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Hook PDF",
		Payload: &vault.ObjectRef{ObjectID: rec.SHA256, Filename: "hook.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := bridge.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if err := bridge.EnsureNodeAssets(ctx, doc.ID); err != nil {
		t.Fatalf("bridge.EnsureNodeAssets: %v", err)
	}
	fetched, err := bridge.FetchAsset(ctx, rec.SHA256)
	if err != nil || fetched.SHA256 != rec.SHA256 {
		t.Fatalf("bridge.FetchAsset = %+v err=%v", fetched, err)
	}
	states, err := bridge.ListRemoteAssetStates(ctx)
	if err != nil || len(states) != 0 {
		t.Fatalf("bridge.ListRemoteAssetStates = %+v err=%v", states, err)
	}
	_ = websync.ObjectFetchProgress{}
}
