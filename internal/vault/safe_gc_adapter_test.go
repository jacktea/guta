package vault_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

func findObjectPath(t *testing.T, v *vault.Vault, sha string) string {
	t.Helper()
	dir := filepath.Join(v.ObjectsDir(), sha[:2])
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), sha+".") {
			return filepath.Join(dir, entry.Name())
		}
	}
	t.Fatalf("object %s not found under %s", sha, dir)
	return ""
}

func TestSafeGCMarksUnsafeForMissingOrCorruptInlineRefPayloads(t *testing.T) {
	ctx := context.Background()

	t.Run("kdoc_active_missing_payload", func(t *testing.T) {
		v := newTestVault(t)
		node := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{Title: "Doc", Kdoc: sampleKDoc("hello")})
		if err := os.Remove(findObjectPath(t, v, node.Payload.ObjectID)); err != nil {
			t.Fatalf("remove kdoc payload: %v", err)
		}
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if !scan.Unsafe {
			t.Fatalf("expected Unsafe=true when active kdoc payload is missing")
		}
	})

	t.Run("kdoc_trashed_missing_payload", func(t *testing.T) {
		v := newTestVault(t)
		node := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{Title: "Trashed", Kdoc: sampleKDoc("bye")})
		if _, err := v.DeleteNode(ctx, node.ID); err != nil {
			t.Fatalf("DeleteNode: %v", err)
		}
		if err := os.Remove(findObjectPath(t, v, node.Payload.ObjectID)); err != nil {
			t.Fatalf("remove trashed kdoc payload: %v", err)
		}
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if !scan.Unsafe {
			t.Fatalf("expected Unsafe=true when trashed kdoc payload is missing")
		}
	})

	t.Run("kdoc_corrupt_payload", func(t *testing.T) {
		v := newTestVault(t)
		node := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{Title: "Corrupt", Kdoc: sampleKDoc("ok")})
		embeddedRef := strings.Repeat("d", 64)
		if err := os.WriteFile(findObjectPath(t, v, node.Payload.ObjectID), []byte("{corrupt "+embeddedRef), 0o644); err != nil {
			t.Fatalf("corrupt kdoc payload: %v", err)
		}
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if !scan.Unsafe {
			t.Fatalf("expected Unsafe=true when kdoc payload is corrupt JSON")
		}
		if !scan.Referenced[embeddedRef] {
			t.Fatalf("expected recognizable 64-hex token in corrupt payload to stay protected")
		}
	})

	t.Run("markdown_active_missing_payload", func(t *testing.T) {
		v := newTestVault(t)
		node, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
			Title: "Note", Content: []byte("# Hi\n\nBody"),
		})
		if err != nil {
			t.Fatalf("CreateMarkdownNode: %v", err)
		}
		if err := os.Remove(findObjectPath(t, v, node.Payload.ObjectID)); err != nil {
			t.Fatalf("remove markdown payload: %v", err)
		}
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if !scan.Unsafe {
			t.Fatalf("expected Unsafe=true when active markdown payload is missing")
		}
	})

	t.Run("markdown_trashed_missing_payload", func(t *testing.T) {
		v := newTestVault(t)
		node, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
			Title: "Trashed MD", Content: []byte("# Old"),
		})
		if err != nil {
			t.Fatalf("CreateMarkdownNode: %v", err)
		}
		if _, err := v.DeleteNode(ctx, node.ID); err != nil {
			t.Fatalf("DeleteNode: %v", err)
		}
		if err := os.Remove(findObjectPath(t, v, node.Payload.ObjectID)); err != nil {
			t.Fatalf("remove trashed markdown payload: %v", err)
		}
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if !scan.Unsafe {
			t.Fatalf("expected Unsafe=true when trashed markdown payload is missing")
		}
	})

	t.Run("markdown_corrupt_payload", func(t *testing.T) {
		v := newTestVault(t)
		node, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
			Title: "Corrupt MD", Content: []byte("# OK"),
		})
		if err != nil {
			t.Fatalf("CreateMarkdownNode: %v", err)
		}
		if err := os.WriteFile(findObjectPath(t, v, node.Payload.ObjectID), []byte{0xff, 0xfe, 0x00, 0x01}, 0o644); err != nil {
			t.Fatalf("corrupt markdown payload: %v", err)
		}
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if !scan.Unsafe {
			t.Fatalf("expected Unsafe=true when markdown payload is invalid UTF-8")
		}
	})

	t.Run("custom_adapter_inline_refs_per_vault", func(t *testing.T) {
		customType := vault.DocType("custom.inline")
		inlineObjSHA := strings.Repeat("e", 64)
		adapter := vault.DocTypeAdapter{
			DocType:             customType,
			HasInlineObjectRefs: true,
			ScanInlineObjectIDs: func(raw []byte) ([]string, error) {
				if strings.Contains(string(raw), "REF:"+inlineObjSHA) {
					return []string{inlineObjSHA}, nil
				}
				return nil, nil
			},
		}
		v := newTestVault(t, vault.WithDocTypeAdapter(adapter))
		if _, exists := vault.RegisteredDocTypeAdapter(customType); exists {
			t.Fatalf("per-Vault WithDocTypeAdapter must not mutate global registry")
		}
		payloadRec, err := v.StoreBlobObject(ctx, "c.bin", "application/x-custom", []byte("REF:"+inlineObjSHA))
		if err != nil {
			t.Fatalf("StoreObject: %v", err)
		}
		node := mustCreate(t, v, vault.CreateNodeInput{
			Kind:    vault.NodeKindDocument,
			DocType: customType,
			Title:   "Custom Inline",
			Payload: &vault.ObjectRef{
				ObjectID: payloadRec.SHA256,
				Filename: "c.bin",
				MimeType: "application/x-custom",
				ByteSize: payloadRec.ByteSize,
			},
		})
		scan, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences: %v", err)
		}
		if scan.Unsafe {
			t.Fatalf("unexpected unsafe scan: %v", scan.Warnings)
		}
		if !scan.Referenced[inlineObjSHA] {
			t.Fatalf("inline object %s from custom adapter not protected", inlineObjSHA)
		}
		if err := os.Remove(findObjectPath(t, v, node.Payload.ObjectID)); err != nil {
			t.Fatalf("remove custom payload: %v", err)
		}
		scan2, err := v.ScanObjectReferences(ctx)
		if err != nil {
			t.Fatalf("ScanObjectReferences after delete: %v", err)
		}
		if !scan2.Unsafe {
			t.Fatalf("expected Unsafe=true when custom HasInlineObjectRefs payload is missing")
		}
	})
}

func TestUnknownDocTypeIndexesMetadataAndProtectsPayloadAndSidecars(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now))

	payloadRec, err := v.StoreBlobObject(ctx, "scene.custom", "application/x-gota-unknown", []byte(`{"opaque":true}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(payload): %v", err)
	}
	sidecarRec, err := v.StoreBlobObject(ctx, "thumb.png", "image/png", []byte("opaque-sidecar"))
	if err != nil {
		t.Fatalf("StoreBlobObject(sidecar): %v", err)
	}
	orphanRec, err := v.StoreBlobObject(ctx, "orphan.bin", "application/octet-stream", []byte("orphan"))
	if err != nil {
		t.Fatalf("StoreBlobObject(orphan): %v", err)
	}

	node := mustCreate(t, v, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocType("x.future-canvas"),
		Title:   "FutureBoardNeedle",
		Tags:    []string{"experimental"},
		Payload: &vault.ObjectRef{
			ObjectID: payloadRec.SHA256,
			Filename: "scene.custom",
			MimeType: "application/x-gota-unknown",
			ByteSize: payloadRec.ByteSize,
		},
		Sidecars: map[string]vault.ObjectRef{
			"thumb": {
				ObjectID: sidecarRec.SHA256,
				MimeType: "image/png",
				ByteSize: sidecarRec.ByteSize,
				Meta:     map[string]any{"width_px": 320},
			},
		},
		Meta: map[string]any{"vendor": "acme"},
	})
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	// Unknown doc_type must index title/tags metadata without error.
	if w := v.IndexWarning(node.ID); w != nil {
		t.Fatalf("unexpected index warning for unknown doc_type: %v", w)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "FutureBoardNeedle"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].DocID != node.ID {
		t.Fatalf("Search = %+v, want [%s]", resp.Results, node.ID)
	}

	// GC scan must protect payload and sidecars while leaving orphan unreferenced.
	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	if scan.Unsafe {
		t.Fatalf("unexpected unsafe scan: %v", scan.Warnings)
	}
	if !scan.Referenced[payloadRec.SHA256] {
		t.Fatalf("unknown doc_type payload %s not protected", payloadRec.SHA256)
	}
	if !scan.Referenced[sidecarRec.SHA256] {
		t.Fatalf("unknown doc_type sidecar %s not protected", sidecarRec.SHA256)
	}
	if scan.Referenced[orphanRec.SHA256] {
		t.Fatalf("orphan %s wrongly referenced", orphanRec.SHA256)
	}
}
