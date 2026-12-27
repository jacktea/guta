package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/secretstore"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
	"github.com/jacktea/guta/internal/websync/webtest"
)

func TestAppSyncFacadeConfigureMismatchBindSyncAndConflicts(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	state := app.New()
	mem := secretstore.NewMemoryStore()
	state.SetSecretStore(mem)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, websync.WebDAVSettings{
		RemoteURL: srv.URL(),
		Username:  "alice",
		Password:  "secret-password",
	}); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	cfg, ok, err := state.WebDAVConfig()
	if err != nil || !ok || !cfg.Bound || cfg.VaultID != state.ActiveVault().Meta().VaultID {
		t.Fatalf("WebDAVConfig = %+v ok=%v err=%v", cfg, ok, err)
	}
	rawCfg, _ := os.ReadFile(filepath.Join(root, ".vault", "sync_config.json"))
	if strings.Contains(string(rawCfg), "secret-password") {
		t.Fatalf("config leaked password: %s", rawCfg)
	}
	doc, err := state.CreateDocument(ctx, nil, "Facade", sampleKDoc("facade v1"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	res, err := state.SyncNow(ctx)
	if err != nil || res.Pushed != 1 {
		t.Fatalf("SyncNow = %+v err=%v", res, err)
	}
	st := state.SyncStatus()
	if !st.Configured || !st.Bound || st.State != "synced" || st.LastSyncAt == nil {
		t.Fatalf("SyncStatus = %+v", st)
	}
	if !srv.Exists("nodes/" + doc.ID + vault.NodeFileSuffix) {
		t.Fatalf("remote doc missing after SyncNow")
	}

	// Create a real dual-change conflict through the facade conflict APIs.
	if _, err := state.ActiveVault().UpdateDocument(ctx, doc.ID, sampleKDoc("local facade change")); err != nil {
		t.Fatalf("UpdateDocument local: %v", err)
	}
	rawRemote, _ := srv.Data("nodes/" + doc.ID + vault.NodeFileSuffix)
	var rn vault.Node
	if err := json.Unmarshal(rawRemote, &rn); err != nil {
		t.Fatalf("parse remote: %v", err)
	}
	rn.Tags = []string{}
	remotePayload, err := state.ActiveVault().StoreKDocPayload(ctx, sampleKDoc("remote facade change"))
	if err != nil {
		t.Fatalf("StoreKDocPayload remote: %v", err)
	}
	_, remotePayloadBytes, err := state.ActiveVault().ReadObjectBytes(ctx, remotePayload.ObjectID)
	if err != nil {
		t.Fatalf("ReadObjectBytes remote: %v", err)
	}
	srv.SetFile("objects/"+remotePayload.ObjectID[:2]+"/"+remotePayload.ObjectID+".json", remotePayloadBytes)
	rn.Payload = remotePayload
	rn.Rev++
	rn.ContentHash = vault.ObjectContentHash(remotePayload.ObjectID)
	canonical, _ := vault.CanonicalEnvelopeJSON(&rn)
	srv.SetFile("nodes/"+doc.ID+vault.NodeFileSuffix, canonical)

	res, err = state.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("conflicting SyncNow = %+v err=%v", res, err)
	}
	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	if state.SyncStatus().Conflicts != 1 || state.SyncStatus().State != "conflict" {
		t.Fatalf("status after conflict = %+v", state.SyncStatus())
	}
	staged, err := state.LoadConflictRemoteNode(ctx, conflicts[0])
	if err != nil || staged.ID != doc.ID {
		t.Fatalf("LoadConflictRemoteNode = %+v err=%v", staged, err)
	}
	if _, err := os.Stat(state.ConflictStagedPath(conflicts[0])); err != nil {
		t.Fatalf("staged conflict file missing: %v", err)
	}
	if err := state.ClearConflict(ctx, conflicts[0].ID); err != nil {
		t.Fatalf("ClearConflict: %v", err)
	}
	if state.SyncStatus().Conflicts != 0 {
		t.Fatalf("status conflicts after clear = %d", state.SyncStatus().Conflicts)
	}

	// Mismatch server blocks ConfigureWebDAV and SyncNow.
	foreign := webtest.New()
	t.Cleanup(foreign.Close)
	meta := vault.Meta{VaultID: "01DIFFERENTVAULT0000000000", SchemaVersion: vault.CurrentSchemaVersion}
	rawMeta, _ := vault.CanonicalJSON(meta)
	foreign.SetFile("vault.json", rawMeta)
	if _, err := state.ConfigureWebDAV(ctx, websync.WebDAVSettings{RemoteURL: foreign.URL(), Username: "u", Password: "p"}); !errors.Is(err, websync.ErrVaultIDMismatch) {
		t.Fatalf("mismatch ConfigureWebDAV error = %v, want ErrVaultIDMismatch", err)
	}
	if got, _ := foreign.Data("vault.json"); !strings.Contains(string(got), meta.VaultID) {
		t.Fatalf("foreign vault.json overwritten: %s", got)
	}
	if err := state.ConfirmWebDAVBind(ctx); err != nil {
		t.Fatalf("ConfirmWebDAVBind: %v", err)
	}
	got, _ := foreign.Data("vault.json")
	if !strings.Contains(string(got), state.ActiveVault().Meta().VaultID) {
		t.Fatalf("confirmed bind did not update remote vault.json: %s", got)
	}
}
