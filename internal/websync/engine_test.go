package websync_test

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
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

func testKDoc(text string) map[string]any {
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

type fixture struct {
	server  *webtest.Server
	vault   *vault.Vault
	engine  *websync.Engine
	secrets *secretstore.MemoryStore
	clock   *websync.FakeClock
}

func newFixture(t *testing.T, configureServer func(*webtest.Server), opts ...func(*websync.Options)) *fixture {
	t.Helper()
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	if configureServer != nil {
		configureServer(srv)
	}
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	secrets := secretstore.NewMemoryStore()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	o := websync.Options{
		Vault:         v,
		SecretStore:   secrets,
		Clock:         clock,
		DebounceDelay: 4 * time.Second,
		PollInterval:  60 * time.Second,
	}
	for _, fn := range opts {
		fn(&o)
	}
	eng, err := websync.NewEngine(o)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() {
		_ = eng.Close()
		_ = v.Close()
	})
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{
		RemoteURL: srv.URL(),
		Username:  "alice",
		Password:  "s3cret-pass",
	}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if _, err := eng.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote: %v", err)
	}
	return &fixture{server: srv, vault: v, engine: eng, secrets: secrets, clock: clock}
}

func (f *fixture) createDoc(t *testing.T, title, text string) *vault.Node {
	t.Helper()
	node, err := createDocNode(f.vault, title, testKDoc(text))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	return node
}

func (f *fixture) sync(t *testing.T, trigger websync.Trigger) websync.Result {
	t.Helper()
	res, err := f.engine.Sync(context.Background(), trigger)
	if err != nil {
		t.Fatalf("Sync(%s): %v", trigger, err)
	}
	return res
}

func docPath(id string) string { return vault.NodesDirName + "/" + id + vault.NodeFileSuffix }

func objectRelPath(sha, ext string) string {
	return vault.ObjectsDirName + "/" + sha[:2] + "/" + sha + "." + ext
}

func createDocNode(v *vault.Vault, title string, kdoc map[string]any) (*vault.Node, error) {
	return v.CreateKDocNode(context.Background(), vault.CreateKDocNodeInput{
		Title: title,
		Kdoc:  kdoc,
	})
}

func remoteNode(t *testing.T, srv *webtest.Server, id string) *vault.Node {
	t.Helper()
	raw, ok := srv.Data(docPath(id))
	if !ok {
		t.Fatalf("remote node %s missing", id)
	}
	var node vault.Node
	if err := json.Unmarshal(raw, &node); err != nil {
		t.Fatalf("parse remote node: %v", err)
	}
	if node.Tags == nil {
		node.Tags = []string{}
	}
	return &node
}

func putRemoteKDoc(t *testing.T, srv *webtest.Server, node *vault.Node, body map[string]any) string {
	t.Helper()
	canonicalBody, err := vault.CanonicalJSON(body)
	if err != nil {
		t.Fatalf("CanonicalJSON kdoc: %v", err)
	}
	sha := vault.SumSHA256Hex(canonicalBody)
	srv.SetFile(objectRelPath(sha, "json"), canonicalBody)
	node.DocType = vault.DocTypeKDoc
	node.Payload = &vault.ObjectRef{
		ObjectID:      sha,
		Filename:      vault.KDocPayloadFilename,
		MimeType:      vault.KDocMimeType,
		ByteSize:      int64(len(canonicalBody)),
		SchemaVersion: vault.KDocPayloadSchemaVersion,
	}
	node.ContentHash = vault.ObjectContentHash(sha)
	return putRemoteNodeEnvelope(t, srv, node)
}

func putRemoteNodeEnvelope(t *testing.T, srv *webtest.Server, node *vault.Node) string {
	t.Helper()
	if node.Tags == nil {
		node.Tags = []string{}
	}
	raw, err := vault.CanonicalEnvelopeJSON(node)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON: %v", err)
	}
	return srv.SetFile(docPath(node.ID), raw)
}

func kdocContentHash(t *testing.T, body map[string]any) string {
	t.Helper()
	canonicalBody, err := vault.CanonicalJSON(body)
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	return vault.ObjectContentHash(vault.SumSHA256Hex(canonicalBody))
}

func readRemoteKDoc(t *testing.T, srv *webtest.Server, node *vault.Node) map[string]any {
	t.Helper()
	if node == nil || node.Payload == nil {
		t.Fatalf("remote node missing payload: %+v", node)
	}
	raw, ok := srv.Data(objectRelPath(node.Payload.ObjectID, "json"))
	if !ok {
		t.Fatalf("remote kdoc object %s missing", node.Payload.ObjectID)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse remote kdoc object: %v", err)
	}
	return doc
}

func readLocalKDocText(t *testing.T, v *vault.Vault, node *vault.Node) string {
	t.Helper()
	doc, err := v.ReadNodeKDoc(node)
	if err != nil {
		t.Fatalf("ReadNodeKDoc: %v", err)
	}
	return kdocMapText(doc)
}

func kdocMapText(doc map[string]any) string {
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

func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func pngBytes(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestSecretStoredInSecretStoreAndNotInConfigFile(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	srv.RequireUser = "alice"
	srv.RequirePass = "3x-keychain-secret"
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	mem := secretstore.NewMemoryStore()
	eng, err := websync.NewEngine(websync.Options{Vault: v, SecretStore: mem})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	cfg, err := eng.Configure(ctx, websync.WebDAVSettings{
		RemoteURL: srv.URL(),
		Username:  "alice",
		Password:  "3x-keychain-secret",
	})
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if cfg.SecretRef == "" {
		t.Fatalf("config secret_ref empty")
	}
	if _, err := eng.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote: %v", err)
	}
	rawCfg, err := os.ReadFile(filepath.Join(root, ".vault", "sync_config.json"))
	if err != nil {
		t.Fatalf("read sync_config.json: %v", err)
	}
	if strings.Contains(string(rawCfg), "3x-keychain-secret") || strings.Contains(string(rawCfg), "password") {
		t.Fatalf("config file leaked password: %s", rawCfg)
	}
	gotPass, err := eng.Password(ctx)
	if err != nil || gotPass != "3x-keychain-secret" {
		t.Fatalf("Password() = %q err=%v, want secret from store", gotPass, err)
	}
	if _, err := createDocNode(v, "Auth Doc", testKDoc("auth body")); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	res, err := eng.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("Sync with required auth failed: %v", err)
	}
	if res.Pushed != 1 {
		t.Fatalf("Pushed = %d, want 1", res.Pushed)
	}
	// Remote vault.json initialized with matching vault_id.
	mdoc := remoteVaultMeta(t, srv)
	if mdoc.VaultID != v.Meta().VaultID {
		t.Fatalf("remote vault_id = %q, want %q", mdoc.VaultID, v.Meta().VaultID)
	}
}

func remoteVaultMeta(t *testing.T, srv *webtest.Server) vault.Meta {
	t.Helper()
	raw, ok := srv.Data("vault.json")
	if !ok {
		t.Fatalf("remote vault.json missing")
	}
	var meta vault.Meta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("parse remote vault.json: %v", err)
	}
	return meta
}

func TestIncrementalPushPullAndRemotePhysicalDeletion(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "Alpha", "body alpha")

	res := f.sync(t, websync.TriggerManual)
	if res.Pushed != 1 || res.Pulled != 0 || res.Conflicts != 0 {
		t.Fatalf("first sync result = %+v, want 1 push", res)
	}
	rn := remoteNode(t, f.server, doc.ID)
	if rn.Title != "Alpha" || rn.Rev != 1 {
		t.Fatalf("remote node = %+v", rn)
	}
	rec, ok, err := f.vault.SyncState().Get(ctx, doc.ID)
	if err != nil || !ok {
		t.Fatalf("sync state after push: ok=%v err=%v", ok, err)
	}
	if rec.LocalDirty || rec.LastSyncedETag == "" || rec.LastSyncedETag != f.server.ETag(docPath(doc.ID)) {
		t.Fatalf("sync state after push = %+v", rec)
	}

	// Remote update should be pulled and watermarked.
	oldETag := f.server.ETag(docPath(doc.ID))
	mutate := remoteNode(t, f.server, doc.ID)
	mutate.Title = "Alpha Remote"
	mutate.Rev++
	mutate.UpdatedAt = mutate.UpdatedAt.Add(time.Minute)
	newETag := putRemoteKDoc(t, f.server, mutate, testKDoc("body remote"))
	if newETag == oldETag {
		t.Fatalf("remote update did not change ETag")
	}
	res = f.sync(t, websync.TriggerFocus)
	if res.Pulled != 1 || res.Pushed != 0 {
		t.Fatalf("pull sync result = %+v, want 1 pull", res)
	}
	local, err := f.vault.GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode after pull: %v", err)
	}
	if local.Title != "Alpha Remote" || local.Rev != 2 {
		t.Fatalf("local after pull = %+v", local)
	}
	if h := kdocContentHash(t, testKDoc("body remote")); local.ContentHash != h {
		t.Fatalf("local content_hash = %q, want %q", local.ContentHash, h)
	}
	rec, _, _ = f.vault.SyncState().Get(ctx, doc.ID)
	if rec.LocalDirty || rec.LastSyncedETag != newETag {
		t.Fatalf("sync state after pull = %+v", rec)
	}

	// Remote physical deletion with clean local removes the local node.
	f.server.DeleteFile(docPath(doc.ID))
	res = f.sync(t, websync.TriggerManual)
	if res.Removed != 1 {
		t.Fatalf("deletion sync result = %+v, want Removed=1", res)
	}
	if _, err := os.Stat(filepath.Join(f.vault.NodesDir(), doc.ID+vault.NodeFileSuffix)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local node file still exists after remote delete (err=%v)", err)
	}
	if _, ok, _ := f.vault.SyncState().Get(ctx, doc.ID); ok {
		t.Fatalf("sync state still present after remote delete")
	}
}

func TestPseudoConflictEliminatesDuplicateCanonicalEnvelope(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "Pseudo", "base")
	f.sync(t, websync.TriggerManual)

	updated, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("same new body"))
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	// Both endpoints changed (ETag differs) but canonical whole-envelope hash equals.
	canonical, err := vault.CanonicalEnvelopeJSON(updated)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON: %v", err)
	}
	f.server.SetFile(docPath(doc.ID), canonical)
	if _, err := os.Stat(filepath.Join(f.vault.RuntimeDir(), "conflicts")); err != nil {
		t.Fatalf("conflicts dir missing: %v", err)
	}
	res := f.sync(t, websync.TriggerManual)
	if res.Conflicts != 0 || res.PseudoConflicts != 1 {
		t.Fatalf("pseudo-conflict result = %+v, want 1 pseudo and 0 conflicts", res)
	}
	conflicts, err := f.engine.ListConflicts(ctx)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("ListConflicts = %+v err=%v, want none", conflicts, err)
	}
	entries, _ := os.ReadDir(filepath.Join(f.vault.RuntimeDir(), "conflicts"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), vault.NodeFileSuffix) {
			t.Fatalf("unexpected staged conflict file %s", e.Name())
		}
	}
	rec, _, _ := f.vault.SyncState().Get(ctx, doc.ID)
	if rec.LocalDirty {
		t.Fatalf("sync state still dirty after pseudo-conflict: %+v", rec)
	}
	if rec.LastSyncedETag != f.server.ETag(docPath(doc.ID)) {
		t.Fatalf("watermark etag = %q, want %q", rec.LastSyncedETag, f.server.ETag(docPath(doc.ID)))
	}
	local, _ := f.vault.GetNode(ctx, doc.ID)
	if local.Rev != updated.Rev {
		t.Fatalf("pseudo-conflict rewrote local rev %d -> %d", updated.Rev, local.Rev)
	}
}

func TestRemoteInvalidDocumentDoesNotOverwriteLocal(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "Valid", "original")
	f.sync(t, websync.TriggerManual)

	// Invalid remote envelope (missing doc_type/payload/content_hash).
	f.server.SetFile(docPath(doc.ID), []byte(`{"id":"`+doc.ID+`","kind":"document","title":"Broken","rev":9}`))
	res, err := f.engine.Sync(ctx, websync.TriggerManual)
	if err == nil {
		t.Fatalf("Sync with invalid remote node should fail (res=%+v)", res)
	}
	local, err := f.vault.GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if local.Title != "Valid" || local.Rev != doc.Rev {
		t.Fatalf("invalid remote overwrote local: %+v", local)
	}
	f.server.DeleteFile(docPath(doc.ID))
	f.sync(t, websync.TriggerManual)
}

func TestVaultIDMismatchBlocksSyncAndForceConfirmation(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	foreignMeta := vault.Meta{
		VaultID:       "01FOREIGNVAULTID000000000",
		SchemaVersion: vault.CurrentSchemaVersion,
		CreatedAt:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	rawMeta, _ := vault.CanonicalJSON(foreignMeta)
	srv.SetFile("vault.json", rawMeta)
	srv.EnsureDir("nodes")

	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	eng, err := websync.NewEngine(websync.Options{Vault: v, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if _, err := eng.BindRemote(ctx, false); !errors.Is(err, websync.ErrVaultIDMismatch) {
		t.Fatalf("BindRemote mismatch error = %v, want ErrVaultIDMismatch", err)
	}
	if got := remoteVaultMeta(t, srv); got.VaultID != foreignMeta.VaultID {
		t.Fatalf("mismatch bind overwrote remote vault.json: %+v", got)
	}
	if _, err := createDocNode(v, "Local", testKDoc("local")); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := eng.Sync(ctx, websync.TriggerManual); !errors.Is(err, websync.ErrVaultIDMismatch) {
		t.Fatalf("Sync mismatch error = %v, want ErrVaultIDMismatch", err)
	}
	nodesRaw, _ := srv.Data("nodes")
	if nodesRaw != nil {
		t.Fatalf("remote nodes file leaked")
	}
	entries, _ := os.ReadDir(v.NodesDir())
	if len(entries) != 1 {
		t.Fatalf("local nodes changed during blocked sync: %d", len(entries))
	}
	// Explicit confirmation allows rebinding and overwrites remote identity.
	if _, err := eng.BindRemote(ctx, true); err != nil {
		t.Fatalf("BindRemote(force): %v", err)
	}
	if got := remoteVaultMeta(t, srv); got.VaultID != v.Meta().VaultID {
		t.Fatalf("forced bind did not adopt local vault_id: %+v", got)
	}
	if res, err := eng.Sync(ctx, websync.TriggerManual); err == nil && res.Pushed == 0 {
		t.Fatalf("expected local doc push after confirmed bind, got %+v", res)
	}
}

func TestForeignRemoteBlockedWithoutVaultJSON(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	srv.SetFile("notes/other.txt", []byte("foreign"))
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	eng, err := websync.NewEngine(websync.Options{Vault: v, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if _, err := eng.BindRemote(ctx, false); !errors.Is(err, websync.ErrForeignRemote) {
		t.Fatalf("BindRemote foreign error = %v, want ErrForeignRemote", err)
	}
	if srv.Exists("vault.json") {
		t.Fatalf("foreign bind wrote vault.json")
	}
	if _, err := eng.BindRemote(ctx, true); err != nil {
		t.Fatalf("BindRemote(force foreign): %v", err)
	}
	if !srv.Exists("vault.json") {
		t.Fatalf("forced foreign bind did not initialize vault.json")
	}
}

func TestIfMatchFallbackVariants(t *testing.T) {
	for _, rejectStatus := range []int{405, 412, 501} {
		t.Run("reject-"+httpStatusName(rejectStatus), func(t *testing.T) {
			f := newFixture(t, nil)
			ctx := context.Background()
			doc := f.createDoc(t, "IfMatch", "v1")
			f.sync(t, websync.TriggerManual)

			f.server.RejectIfMatchStatus = rejectStatus
			if _, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("v2")); err != nil {
				t.Fatalf("UpdateDocument: %v", err)
			}
			res := f.sync(t, websync.TriggerManual)
			if res.Pushed != 1 {
				t.Fatalf("fallback sync result = %+v, want Pushed=1", res)
			}
			rn := remoteNode(t, f.server, doc.ID)
			if text := kdocMapText(readRemoteKDoc(t, f.server, rn)); text != "v2" {
				t.Fatalf("remote body = %q, want v2", text)
			}
			// A subsequent push must use cached unsupported capability + HEAD recheck.
			if _, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("v3")); err != nil {
				t.Fatalf("UpdateDocument v3: %v", err)
			}
			res = f.sync(t, websync.TriggerManual)
			if res.Pushed != 1 {
				t.Fatalf("second fallback sync result = %+v, want Pushed=1", res)
			}
			rn = remoteNode(t, f.server, doc.ID)
			if text := kdocMapText(readRemoteKDoc(t, f.server, rn)); text != "v3" {
				t.Fatalf("remote body after second push = %q, want v3", text)
			}
		})
	}
}

func httpStatusName(code int) string {
	switch code {
	case 405:
		return "405"
	case 412:
		return "412"
	case 501:
		return "501"
	default:
		return "other"
	}
}

func TestIfMatchFallbackDetectsRealRemoteChange(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "Race", "base")
	f.sync(t, websync.TriggerManual)

	f.server.RejectIfMatchStatus = 405
	if _, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("local edit")); err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	remote := remoteNode(t, f.server, doc.ID)
	remote.Rev++
	putRemoteKDoc(t, f.server, remote, testKDoc("remote edit"))

	res, err := f.engine.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if res.Conflicts != 1 || res.Pushed != 0 {
		t.Fatalf("fallback race result = %+v, want conflict and no overwrite push", res)
	}
	rn := remoteNode(t, f.server, doc.ID)
	if text := kdocMapText(readRemoteKDoc(t, f.server, rn)); text != "remote edit" {
		t.Fatalf("remote was overwritten despite ETag mismatch: %q", text)
	}
	local, _ := f.vault.GetNode(ctx, doc.ID)
	if ltext := readLocalKDocText(t, f.vault, local); ltext != "local edit" {
		t.Fatalf("local was overwritten: %q", ltext)
	}
}

func TestAssetHeadProbeAndConcurrentPutCap(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	var shas []string
	var content []any
	for i := 0; i < 7; i++ {
		data := pngBytes(t, uint8(10*i), uint8(20*i), uint8(30*i))
		rec, err := f.vault.StoreObject(ctx, "img.png", "image/png", data)
		if err != nil {
			t.Fatalf("StoreObject %d: %v", i, err)
		}
		shas = append(shas, rec.SHA256)
		content = append(content, map[string]any{
			"type":  "image",
			"id":    "img" + string(rune('a'+i)),
			"attrs": map[string]any{"assetId": rec.SHA256, "altText": "img"},
		})
	}
	docBody := map[string]any{
		"schema": "kdoc", "version": 1, "type": "document", "content": content,
	}
	doc, err := createDocNode(f.vault, "Assets", docBody)
	if err != nil {
		t.Fatalf("CreateDocument with images: %v", err)
	}
	f.server.AssetPUTDelay = 40 * time.Millisecond
	res := f.sync(t, websync.TriggerManual)
	// 7 image objects + 1 kdoc payload object = 8 objects.
	if res.Pushed != 1 || res.ObjectsUploaded != 8 {
		t.Fatalf("object sync result = %+v, want 1 push and 8 objects", res)
	}
	for i, sha := range shas {
		rel := objectRelPath(sha, "png")
		if !f.server.Exists(rel) {
			t.Fatalf("object %d (%s) missing on remote", i, rel)
		}
	}
	counters := f.server.Counters()
	if counters["asset_put"] != 8 {
		t.Fatalf("object PUT count = %d, want 8", counters["asset_put"])
	}
	if counters["asset_put_max"] > 4 {
		t.Fatalf("object PUT max concurrency = %d, want <= 4", counters["asset_put_max"])
	}
	if counters["asset_put_max"] < 2 {
		t.Fatalf("object PUT concurrency = %d, expected concurrent uploads", counters["asset_put_max"])
	}
	if counters["head"] < 8 {
		t.Fatalf("HEAD probes = %d, want >= 8", counters["head"])
	}

	// Second local change must HEAD-probe objects and skip existing PUTs.
	if _, err := f.vault.RenameNode(ctx, doc.ID, "Assets Renamed"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	res = f.sync(t, websync.TriggerManual)
	if res.Pushed != 1 || res.ObjectsUploaded != 0 {
		t.Fatalf("second sync result = %+v, want 0 uploaded objects", res)
	}
	counters = f.server.Counters()
	if counters["asset_put"] != 8 {
		t.Fatalf("existing objects were re-uploaded: %d", counters["asset_put"])
	}
	if counters["head"] < 16 {
		t.Fatalf("second sync did not HEAD probe objects: head=%d", counters["head"])
	}
}

func TestRemoteDeletedWithLocalDirtyStagesConflict(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "DeleteRace", "base")
	f.sync(t, websync.TriggerManual)

	if _, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("local dirty")); err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	f.server.DeleteFile(docPath(doc.ID))
	res := f.sync(t, websync.TriggerManual)
	if res.Conflicts != 1 || res.Removed != 0 {
		t.Fatalf("dirty remote-delete result = %+v, want conflict and no removal", res)
	}
	local, err := f.vault.GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("local node removed during conflict: %v", err)
	}
	if local.Rev != 2 {
		t.Fatalf("local rev = %d, want 2", local.Rev)
	}
	conflicts, err := f.engine.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	if conflicts[0].Kind != websync.ConflictRemoteDeleted || !conflicts[0].RemoteDeleted {
		t.Fatalf("conflict = %+v, want remote_deleted", conflicts[0])
	}
	if conflicts[0].RemoteFile != "" || f.engine.ConflictStagedPath(conflicts[0]) != "" {
		t.Fatalf("remote_deleted conflict should not stage remote file: %+v", conflicts[0])
	}
}

func TestDualChangeStagesRemoteCopyAndConflictAPIs(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "Conflict", "base")
	f.sync(t, websync.TriggerManual)

	local, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("local version"))
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	remote := remoteNode(t, f.server, doc.ID)
	remote.Title = "Conflict Remote"
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	remoteETag := putRemoteKDoc(t, f.server, remote, testKDoc("remote version"))

	res := f.sync(t, websync.TriggerManual)
	if res.Conflicts != 1 || res.Pushed != 0 || res.Pulled != 0 {
		t.Fatalf("dual change result = %+v, want 1 conflict only", res)
	}
	// Local working copy stays untouched.
	afterLocal, err := f.vault.GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if readLocalKDocText(t, f.vault, afterLocal) != "local version" || afterLocal.Rev != local.Rev {
		t.Fatalf("local overwritten during conflict: %+v", afterLocal)
	}
	conflicts, err := f.engine.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	c := conflicts[0]
	if c.Kind != websync.ConflictContent || c.NodeID != doc.ID || c.RemoteDeleted || c.RemoteETag != remoteETag {
		t.Fatalf("conflict metadata = %+v", c)
	}
	if !strings.HasSuffix(c.RemoteFile, ".remote."+c.CreatedAt.UTC().Format("20060102T150405.000000000Z")+".json") {
		t.Fatalf("staged filename = %q, want <node>.remote.<ts>.json", c.RemoteFile)
	}
	if strings.Contains(c.RemoteFile, ".kdoc.json") {
		t.Fatalf("staged filename must not use .kdoc.json: %q", c.RemoteFile)
	}
	stagedPath := f.engine.ConflictStagedPath(c)
	if stagedPath == "" {
		t.Fatalf("staged path empty")
	}
	if _, err := os.Stat(stagedPath); err != nil {
		t.Fatalf("staged remote file missing at %s: %v", stagedPath, err)
	}
	if !strings.HasPrefix(c.StagedPath, ".vault/conflicts/") {
		t.Fatalf("StagedPath = %q, want under .vault/conflicts/", c.StagedPath)
	}
	stagedNode, err := f.engine.LoadConflictRemoteNode(ctx, c)
	if err != nil || stagedNode.Title != "Conflict Remote" {
		t.Fatalf("LoadConflictRemoteNode = %+v err=%v", stagedNode, err)
	}
	// A repeated sync must not duplicate conflict copies/records.
	res = f.sync(t, websync.TriggerManual)
	if res.Conflicts != 0 {
		t.Fatalf("repeated sync restaged conflict: %+v", res)
	}
	conflicts, _ = f.engine.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("duplicate conflicts = %d, want 1", len(conflicts))
	}
	// Remote stayed at remote version (local was never pushed over it).
	rn := remoteNode(t, f.server, doc.ID)
	if rn.Title != "Conflict Remote" {
		t.Fatalf("remote overwritten: %+v", rn)
	}
	if err := f.engine.ClearConflict(ctx, c.ID); err != nil {
		t.Fatalf("ClearConflict: %v", err)
	}
	if _, err := os.Stat(stagedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged file still exists after ClearConflict (err=%v)", err)
	}
	conflicts, _ = f.engine.ListConflicts(ctx)
	if len(conflicts) != 0 {
		t.Fatalf("conflicts after clear = %+v", conflicts)
	}
}

func TestMetadataOnlyConflictClassification(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	doc := f.createDoc(t, "Meta", "same body")
	f.sync(t, websync.TriggerManual)

	if _, err := f.vault.RenameNode(ctx, doc.ID, "Meta Local"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	remote := remoteNode(t, f.server, doc.ID)
	remote.Title = "Meta Remote"
	remote.Tags = []string{"remote"}
	remote.Rev++
	putRemoteNodeEnvelope(t, f.server, remote)

	res := f.sync(t, websync.TriggerManual)
	if res.Conflicts != 1 {
		t.Fatalf("metadata conflict result = %+v", res)
	}
	conflicts, _ := f.engine.ListConflicts(ctx)
	if len(conflicts) != 1 || conflicts[0].Kind != websync.ConflictMetadata {
		t.Fatalf("conflicts = %+v, want metadata-only kind", conflicts)
	}
	if conflicts[0].LocalContentHash != conflicts[0].RemoteContentHash || conflicts[0].LocalContentHash == "" {
		t.Fatalf("content hashes should match for metadata conflict: %+v", conflicts[0])
	}
}

func TestSingleFlightConcurrentSyncCalls(t *testing.T) {
	f := newFixture(t, nil)
	doc := f.createDoc(t, "Concurrent", "body")
	f.sync(t, websync.TriggerManual)
	before := f.server.Counters()["propfind"]
	f.server.PropfindDelay = 120 * time.Millisecond

	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([]websync.Result, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = f.engine.Sync(ctx, websync.TriggerManual)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Sync[%d] error: %v", i, err)
		}
	}
	if results[0].Status.State == "" || results[1].Status.State == "" {
		t.Fatalf("concurrent results missing status: %+v / %+v", results[0], results[1])
	}
	delta := f.server.Counters()["propfind"] - before
	if delta != 1 {
		t.Fatalf("concurrent Sync performed %d docs PROPFINDs, want 1 (single-flight)", delta)
	}
	_ = doc
}

func TestLocalSaveDebouncePushWithFakeClock(t *testing.T) {
	f := newFixture(t, nil)
	defer func() { f.server.AssetPUTDelay = 0 }()
	ctx := context.Background()
	doc := f.createDoc(t, "Debounced", "v1")
	// Creating the doc schedules a debounce timer but does not push immediately.
	if f.server.Exists(docPath(doc.ID)) {
		t.Fatalf("doc pushed before debounce elapsed")
	}
	f.clock.Advance(3 * time.Second)
	time.Sleep(40 * time.Millisecond)
	if f.server.Exists(docPath(doc.ID)) {
		t.Fatalf("doc pushed after only 3s (debounce must be 3-5s)")
	}
	f.clock.Advance(1 * time.Second)
	eventually(t, 2*time.Second, "debounced auto push", func() bool {
		return f.server.Exists(docPath(doc.ID))
	})
	rn := remoteNode(t, f.server, doc.ID)
	if rn.Title != "Debounced" {
		t.Fatalf("remote node = %+v", rn)
	}
	// Another local save resets the debounce timer.
	if _, err := f.vault.UpdateDocument(ctx, doc.ID, testKDoc("v2")); err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	f.clock.Advance(3 * time.Second)
	time.Sleep(40 * time.Millisecond)
	rn = remoteNode(t, f.server, doc.ID)
	if text := kdocMapText(readRemoteKDoc(t, f.server, rn)); text != "v1" {
		t.Fatalf("remote updated before reset debounce: %q", text)
	}
	f.clock.Advance(1 * time.Second)
	eventually(t, 2*time.Second, "second debounced push", func() bool {
		rn = remoteNode(t, f.server, doc.ID)
		return kdocMapText(readRemoteKDoc(t, f.server, rn)) == "v2"
	})
}

func TestStartupAndTickerPullWithFakeClock(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	eng, err := websync.NewEngine(websync.Options{
		Vault:         v,
		SecretStore:   secretstore.NewMemoryStore(),
		Clock:         clock,
		PollInterval:  60 * time.Second,
		DebounceDelay: 4 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if _, err := eng.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote: %v", err)
	}
	doc, err := createDocNode(v, "Tick", testKDoc("v1"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	// Baseline push via manual sync (fake clock debounce not advanced).
	if _, err := eng.Sync(ctx, websync.TriggerManual); err != nil {
		t.Fatalf("baseline sync: %v", err)
	}
	// Start triggers a startup pull and starts the poll ticker.
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	eventually(t, 2*time.Second, "startup sync finished", func() bool {
		return eng.Status().LastTrigger == websync.TriggerStartup && !eng.Status().Running
	})

	rn := remoteNode(t, srv, doc.ID)
	rn.Rev++
	putRemoteKDoc(t, srv, rn, testKDoc("remote timer update"))
	// Advance fake clock past 60s tick -> ticker pull updates local.
	clock.Advance(60 * time.Second)
	eventually(t, 2*time.Second, "ticker pull completed", func() bool {
		st := eng.Status()
		if st.LastTrigger != websync.TriggerTicker || st.Running {
			return false
		}
		local, err := v.GetNode(ctx, doc.ID)
		if err != nil {
			return false
		}
		body, err := v.ReadNodeKDoc(local)
		if err != nil {
			return false
		}
		return kdocMapText(body) == "remote timer update"
	})
	if got := eng.Status().LastTrigger; got != websync.TriggerTicker {
		t.Fatalf("LastTrigger = %q, want ticker", got)
	}
	// Focus trigger pull path.
	rn = remoteNode(t, srv, doc.ID)
	rn.Rev++
	putRemoteKDoc(t, srv, rn, testKDoc("focus update"))
	if _, err := eng.Sync(ctx, websync.TriggerFocus); err != nil {
		t.Fatalf("focus sync: %v", err)
	}
	local, _ := v.GetNode(ctx, doc.ID)
	if readLocalKDocText(t, v, local) != "focus update" {
		t.Fatalf("focus pull did not update local")
	}
}

type fakeGuard struct {
	mu           sync.Mutex
	dirty        bool
	hotErr       error
	vault        *vault.Vault
	editorNodeID string
	editorText   string
	editorRev    int64
	removedID    string
}

func (g *fakeGuard) PrepareRemoteWrite(_ context.Context, nodeID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dirty, nil
}

func (g *fakeGuard) HotRefreshRemoteNode(_ context.Context, node *vault.Node) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.hotErr != nil {
		return g.hotErr
	}
	g.editorNodeID = node.ID
	if g.vault != nil {
		if body, err := g.vault.ReadNodeKDoc(node); err == nil {
			g.editorText = kdocMapText(body)
		}
	}
	g.editorRev = node.Rev
	return nil
}

func (g *fakeGuard) RemoteNodeRemoved(_ context.Context, nodeID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.removedID = nodeID
	g.editorNodeID = ""
	g.editorText = ""
	g.editorRev = 0
	return nil
}

func (g *fakeGuard) editorState() (string, string, int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.editorNodeID, g.editorText, g.editorRev
}

func (g *fakeGuard) setDirty(dirty bool) {
	g.mu.Lock()
	g.dirty = dirty
	g.mu.Unlock()
}

func TestCleanRemoteUpdateRefreshesEditorAndDirtyGuardStagesConflict(t *testing.T) {
	guard := &fakeGuard{}
	f := newFixture(t, nil, func(o *websync.Options) {
		o.Guard = guard
		o.Refresher = guard
	})
	guard.vault = f.vault
	ctx := context.Background()
	doc := f.createDoc(t, "Hot", "v1")
	f.sync(t, websync.TriggerManual)

	rn := remoteNode(t, f.server, doc.ID)
	rn.Rev++
	putRemoteKDoc(t, f.server, rn, testKDoc("v2 remote"))
	res := f.sync(t, websync.TriggerManual)
	if res.Pulled != 1 {
		t.Fatalf("clean pull result = %+v", res)
	}
	refreshedID, refreshedText, refreshedRev := guard.editorState()
	if refreshedID != doc.ID || refreshedText != "v2 remote" || refreshedRev != rn.Rev {
		t.Fatalf("editor state after clean pull = id=%q text=%q rev=%d, want remote v2", refreshedID, refreshedText, refreshedRev)
	}

	// Dirty buffer must route to conflict and never replace the editor contents.
	guard.setDirty(true)
	rn = remoteNode(t, f.server, doc.ID)
	rn.Rev++
	putRemoteKDoc(t, f.server, rn, testKDoc("v3 remote while typing"))
	localBefore, _ := f.vault.GetNode(ctx, doc.ID)
	res, err := f.engine.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("dirty guard Sync error: %v", err)
	}
	if res.Conflicts != 1 || res.Pulled != 0 {
		t.Fatalf("dirty guard result = %+v, want conflict only", res)
	}
	localAfter, _ := f.vault.GetNode(ctx, doc.ID)
	if localAfter.Rev != localBefore.Rev {
		t.Fatalf("local modified despite dirty guard: %d -> %d", localBefore.Rev, localAfter.Rev)
	}
	editorID, editorText, editorRev := guard.editorState()
	if editorID != doc.ID || editorText != "v2 remote" || editorRev != rn.Rev-1 {
		t.Fatalf("dirty guard replaced editor state: id=%q text=%q rev=%d", editorID, editorText, editorRev)
	}
	conflicts, _ := f.engine.ListConflicts(ctx)
	if len(conflicts) != 1 || conflicts[0].Kind != websync.ConflictContent {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestRemoteAssetDownloadOnPull(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	// Vault A pushes a doc with image asset.
	rootA := filepath.Join(t.TempDir(), "vault-a")
	vA, err := vault.CreateVault(ctx, rootA)
	if err != nil {
		t.Fatalf("CreateVault A: %v", err)
	}
	t.Cleanup(func() { _ = vA.Close() })
	engA, err := websync.NewEngine(websync.Options{Vault: vA, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine A: %v", err)
	}
	t.Cleanup(func() { _ = engA.Close() })
	if _, err := engA.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure A: %v", err)
	}
	if _, err := engA.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote A: %v", err)
	}
	data := pngBytes(t, 1, 2, 3)
	rec, err := vA.StoreObject(ctx, "x.png", "image/png", data)
	if err != nil {
		t.Fatalf("StoreObject: %v", err)
	}
	docBody := map[string]any{
		"schema": "kdoc", "version": 1, "type": "document",
		"content": []any{map[string]any{"type": "image", "id": "img1", "attrs": map[string]any{"assetId": rec.SHA256}}},
	}
	if _, err := createDocNode(vA, "With Image", docBody); err != nil {
		t.Fatalf("CreateDocument A: %v", err)
	}
	if _, err := engA.Sync(ctx, websync.TriggerManual); err != nil {
		t.Fatalf("Sync A: %v", err)
	}

	// Vault B uses the same remote vault_id (copy vault.json identity) and pulls.
	rootB := filepath.Join(t.TempDir(), "vault-b")
	metaA := vA.Meta()
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatalf("mkdir B: %v", err)
	}
	rawMeta, _ := vault.CanonicalJSON(metaA)
	if err := os.WriteFile(filepath.Join(rootB, vault.VaultMetaFilename), rawMeta, 0o644); err != nil {
		t.Fatalf("write vault B meta: %v", err)
	}
	vB, err := vault.OpenVault(ctx, rootB)
	if err != nil {
		t.Fatalf("OpenVault B: %v", err)
	}
	t.Cleanup(func() { _ = vB.Close() })
	engB, err := websync.NewEngine(websync.Options{Vault: vB, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine B: %v", err)
	}
	t.Cleanup(func() { _ = engB.Close() })
	if _, err := engB.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure B: %v", err)
	}
	res, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("Sync B: %v", err)
	}
	if res.Pulled != 1 {
		t.Fatalf("Sync B result = %+v, want 1 pulled", res)
	}
	_, gotBytes, err := vB.ReadObjectBytes(ctx, rec.SHA256)
	if err != nil {
		t.Fatalf("ReadObjectBytes B: %v", err)
	}
	if !bytes.Equal(gotBytes, data) {
		t.Fatalf("pulled object bytes mismatch")
	}
}

func TestConflictClassificationKindHelpersAndSortedConflicts(t *testing.T) {
	if websync.IsConflictKindValid("content") != true || websync.IsConflictKindValid("bogus") {
		t.Fatalf("IsConflictKindValid behaved unexpectedly")
	}
	// Ensure public conflict kind constants are stable strings for ticket 07.
	got := sort.StringSlice([]string{string(websync.ConflictContent), string(websync.ConflictMetadata), string(websync.ConflictRemoteDeleted)})
	sort.Sort(got)
	if strings.Join(got, ",") != "content,metadata,remote_deleted" {
		t.Fatalf("conflict kinds = %v", got)
	}
}

type reverseBlobCipher struct{}

func (reverseBlobCipher) Encrypt(plaintext []byte) ([]byte, error) {
	out := append([]byte(nil), plaintext...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (reverseBlobCipher) Decrypt(ciphertext []byte) ([]byte, error) {
	return reverseBlobCipher{}.Encrypt(ciphertext)
}

func TestDefaultSyncPathUsesConfiguredVaultBlobCipher(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	cipher := reverseBlobCipher{}
	rootA := filepath.Join(t.TempDir(), "vault-cipher-a")
	vA, err := vault.CreateVault(ctx, rootA, vault.WithCipher(cipher))
	if err != nil {
		t.Fatalf("CreateVault A: %v", err)
	}
	t.Cleanup(func() { _ = vA.Close() })
	engA, err := websync.NewEngine(websync.Options{Vault: vA, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine A: %v", err)
	}
	t.Cleanup(func() { _ = engA.Close() })
	if _, err := engA.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure A: %v", err)
	}
	if _, err := engA.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote A: %v", err)
	}
	secretMarker := "CipherSecretMarker-9f2a"
	doc, err := createDocNode(vA, "Cipher Doc", testKDoc(secretMarker))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := engA.Sync(ctx, websync.TriggerManual); err != nil {
		t.Fatalf("Sync A: %v", err)
	}
	rawDoc, ok := srv.Data(docPath(doc.ID))
	if !ok {
		t.Fatalf("remote doc missing")
	}
	if bytes.Contains(rawDoc, []byte(secretMarker)) || bytes.Contains(rawDoc, []byte("Cipher Doc")) {
		t.Fatalf("default sync path wrote plaintext remote node under configured cipher")
	}
	rawMeta, ok := srv.Data("vault.json")
	if !ok || bytes.Contains(rawMeta, []byte(vA.Meta().VaultID)) {
		t.Fatalf("default sync path wrote plaintext remote vault.json under configured cipher")
	}

	// A second device configured with the same cipher can pull and decrypt.
	rootB := filepath.Join(t.TempDir(), "vault-cipher-b")
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatal(err)
	}
	localMetaRaw, err := os.ReadFile(filepath.Join(rootA, vault.VaultMetaFilename))
	if err != nil {
		t.Fatalf("read local vault.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootB, vault.VaultMetaFilename), localMetaRaw, 0o644); err != nil {
		t.Fatalf("write vault B meta: %v", err)
	}
	vB, err := vault.OpenVault(ctx, rootB, vault.WithCipher(cipher))
	if err != nil {
		t.Fatalf("OpenVault B: %v", err)
	}
	t.Cleanup(func() { _ = vB.Close() })
	engB, err := websync.NewEngine(websync.Options{Vault: vB, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine B: %v", err)
	}
	t.Cleanup(func() { _ = engB.Close() })
	if _, err := engB.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure B: %v", err)
	}
	res, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("Sync B: %v", err)
	}
	if res.Pulled != 1 {
		t.Fatalf("Sync B result = %+v, want 1 pulled", res)
	}
	got, err := vB.GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode B: %v", err)
	}
	if text := readLocalKDocText(t, vB, got); text != secretMarker {
		t.Fatalf("pulled decrypted node text = %q, want %q", text, secretMarker)
	}
}
