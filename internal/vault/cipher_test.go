package vault_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jacktea/guta/internal/vault"
)

type reverseCipher struct{}

func (reverseCipher) Encrypt(plaintext []byte) ([]byte, error) {
	out := append([]byte(nil), plaintext...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (reverseCipher) Decrypt(ciphertext []byte) ([]byte, error) {
	return reverseCipher{}.Encrypt(ciphertext)
}

func cipherTestDoc(text string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"id":      "p1",
				"content": []any{map[string]any{"type": "text", "text": text}},
			},
		},
	}
}

func TestBlobCipherEncryptsNodeAndObjectStorageWithNoopDefault(t *testing.T) {
	ctx := context.Background()
	noop := vault.NoopCipher{}
	if out, err := noop.Encrypt([]byte("abc")); err != nil || string(out) != "abc" {
		t.Fatalf("NoopCipher.Encrypt = %q err=%v", out, err)
	}
	if out, err := noop.Decrypt([]byte("abc")); err != nil || string(out) != "abc" {
		t.Fatalf("NoopCipher.Decrypt = %q err=%v", out, err)
	}

	root := filepath.Join(t.TempDir(), "vault-cipher")
	v, err := vault.CreateVault(ctx, root, vault.WithCipher(reverseCipher{}))
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	rawVaultMeta, err := os.ReadFile(filepath.Join(root, vault.VaultMetaFilename))
	if err != nil {
		t.Fatalf("read vault.json: %v", err)
	}
	if bytes.Contains(rawVaultMeta, []byte(v.Meta().VaultID)) {
		t.Fatalf("vault.json stored vault_id plaintext under non-Noop cipher")
	}
	node, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "EncryptedTitleMarker",
		Kdoc:  cipherTestDoc("EncryptedBodyMarker"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode: %v", err)
	}
	rawNode, err := os.ReadFile(filepath.Join(root, vault.NodesDirName, node.ID+vault.NodeFileSuffix))
	if err != nil {
		t.Fatalf("read node file: %v", err)
	}
	if bytes.Contains(rawNode, []byte("EncryptedTitleMarker")) {
		t.Fatalf("node file stored plaintext under non-Noop cipher")
	}
	payloadRec, err := v.GetObjectRecord(ctx, node.Payload.ObjectID)
	if err != nil {
		t.Fatalf("GetObjectRecord(kdoc): %v", err)
	}
	rawPayload, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(payloadRec.RelPath)))
	if err != nil {
		t.Fatalf("read kdoc object: %v", err)
	}
	if bytes.Contains(rawPayload, []byte("EncryptedBodyMarker")) {
		t.Fatalf("kdoc object stored plaintext under non-Noop cipher")
	}
	got, body, err := v.ReadKDocBody(ctx, node.ID)
	if err != nil {
		t.Fatalf("ReadKDocBody through cipher: %v", err)
	}
	if got.Title != "EncryptedTitleMarker" || got.ContentHash != node.ContentHash || body == nil {
		t.Fatalf("ReadKDocBody = %+v body=%+v", got, body)
	}

	pngData := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1}
	rec, err := v.StoreObject(ctx, "img.png", "image/png", pngData)
	if err != nil {
		t.Fatalf("StoreObject: %v", err)
	}
	rawObj, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rec.RelPath)))
	if err != nil {
		t.Fatalf("read object file: %v", err)
	}
	if bytes.Equal(rawObj, pngData) {
		t.Fatalf("object stored plaintext under non-Noop cipher")
	}
	_, plain, err := v.ReadObjectBytes(ctx, rec.SHA256)
	if err != nil || !bytes.Equal(plain, pngData) {
		t.Fatalf("ReadObjectBytes = %x err=%v", plain, err)
	}
	of, err := v.OpenObject(ctx, rec.SHA256)
	if err != nil {
		t.Fatalf("OpenObject: %v", err)
	}
	defer of.Close()
	opened, err := of.Bytes()
	if err != nil || !bytes.Equal(opened, pngData) {
		t.Fatalf("ObjectFile.Bytes = %x err=%v", opened, err)
	}

	// Reopening with the same cipher preserves access.
	_ = v.Close()
	reopened, err := vault.OpenVault(ctx, root, vault.WithCipher(reverseCipher{}))
	if err != nil {
		t.Fatalf("OpenVault with cipher: %v", err)
	}
	defer reopened.Close()
	got2, err := reopened.GetNode(ctx, node.ID)
	if err != nil || got2.Title != "EncryptedTitleMarker" {
		t.Fatalf("reopened GetNode = %+v err=%v", got2, err)
	}
}

func TestWriteRemoteNodeDoesNotNotifyLocalWriteListeners(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-notify")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer v.Close()
	var notified []string
	unsub := v.OnNodeChanged(func(id string) { notified = append(notified, id) })
	defer unsub()

	local, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Local",
		Kdoc:  cipherTestDoc("local"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode: %v", err)
	}
	if len(notified) != 1 || notified[0] != local.ID {
		t.Fatalf("local write notifications = %v", notified)
	}
	remote := *local
	remote.Title = "Remote"
	remote.Rev = 5
	if err := v.WriteRemoteNode(ctx, &remote, `"etag-1"`, nil); err != nil {
		t.Fatalf("WriteRemoteNode: %v", err)
	}
	if len(notified) != 1 {
		t.Fatalf("remote apply triggered local write notification: %v", notified)
	}
	rec, ok, err := v.SyncState().Get(ctx, local.ID)
	if err != nil || !ok {
		t.Fatalf("sync record ok=%v err=%v", ok, err)
	}
	if rec.LocalDirty {
		t.Fatalf("remote apply left LocalDirty=true: %+v", rec)
	}
	if rec.LastSyncedETag != `"etag-1"` {
		t.Fatalf("LastSyncedETag = %q", rec.LastSyncedETag)
	}
}
