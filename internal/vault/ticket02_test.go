package vault_test

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/vault"
)

func TestScanObjectReferencesProtectsAllDocumentTypeReferences(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now))

	storePNG := func(c color.RGBA) string {
		rec, err := v.StoreObject(ctx, "a.png", "image/png", sampleAssetPNG(t, c))
		if err != nil {
			t.Fatalf("StoreObject: %v", err)
		}
		return rec.SHA256
	}
	storeBytes := func(name, mime string, data []byte) string {
		rec, err := v.StoreBlobObject(ctx, name, mime, data)
		if err != nil {
			t.Fatalf("StoreBlobObject(%s): %v", name, err)
		}
		return rec.SHA256
	}

	// Markdown payload + referenced image object.
	mdImage := storePNG(color.RGBA{R: 11, A: 255})
	mdPayload := storeBytes("notes.md", "text/markdown", []byte("![pic](kdoc://asset/"+mdImage+")"))
	mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "MD",
		Payload: &vault.ObjectRef{ObjectID: mdPayload, Filename: "notes.md", MimeType: "text/markdown", ByteSize: 32},
	})

	// Drawing payload + SVG/PNG preview sidecars.
	drawPayload := storeBytes("d.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"version":1}`))
	drawSVG := storeBytes("d.svg", "image/svg+xml", []byte("<svg/>"))
	drawPNG := storePNG(color.RGBA{G: 22, A: 255})
	mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeDrawing, Title: "Drawing",
		Payload: &vault.ObjectRef{ObjectID: drawPayload, Filename: "d.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: 13},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarPreviewSVG: {ObjectID: drawSVG, MimeType: "image/svg+xml"},
			vault.SidecarPreviewPNG: {ObjectID: drawPNG, MimeType: "image/png"},
		},
	})

	// File payload + PDF annotations sidecar.
	filePayload := storeBytes("paper.pdf", "application/pdf", []byte("%PDF-1.4\n"))
	annPayload := storeBytes("ann.json", "application/json", []byte(`{"annotations":[]}`))
	mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper",
		Payload: &vault.ObjectRef{ObjectID: filePayload, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: 9},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annPayload, MimeType: "application/json"},
		},
	})

	// KDoc embedded drawing sidecars (schema/svg/png).
	embSchema := storeBytes("e.json", "application/json", []byte(`{"version":1,"nodes":[]}`))
	embSVG := storeBytes("e.svg", "image/svg+xml", []byte("<svg/>"))
	embPNG := storePNG(color.RGBA{B: 33, A: 255})
	kdocNode := mustCreateKDoc(t, v, vault.CreateKDocNodeInput{
		Title: "KDoc",
		Kdoc:  sampleKDoc("embedded"),
		Sidecars: map[string]vault.ObjectRef{
			vault.EmbeddedDrawingSidecarKey("drw", 1, "schema"): {ObjectID: embSchema, MimeType: "application/json", Meta: map[string]any{"title": "E"}},
			vault.EmbeddedDrawingSidecarKey("drw", 1, "svg"):    {ObjectID: embSVG, MimeType: "image/svg+xml"},
			vault.EmbeddedDrawingSidecarKey("drw", 1, "png"):    {ObjectID: embPNG, MimeType: "image/png"},
		},
	})

	orphan := storePNG(color.RGBA{R: 44, G: 44, A: 255})

	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	if scan.Unsafe {
		t.Fatalf("unexpected unsafe scan: %v", scan.Warnings)
	}
	all := []string{kdocNode.Payload.ObjectID, mdPayload, mdImage, drawPayload, drawSVG, drawPNG, filePayload, annPayload, embSchema, embSVG, embPNG}
	for _, sha := range all {
		if !scan.Referenced[sha] {
			t.Fatalf("object %s not protected by GC scan", sha)
		}
	}
	if scan.Referenced[orphan] {
		t.Fatalf("orphan object %s wrongly referenced", orphan)
	}
}

func TestImportVerifiedObjectFromReaderVerifiesDigestAtomically(t *testing.T) {
	ctx := context.Background()
	v := newTestVault(t)
	data := []byte(strings.Repeat("verified-object-data-", 128))
	wantSHA := vault.SumSHA256Hex(data)

	// Mismatched digest must be rejected without leaving an object or temp file.
	_, err := v.ImportVerifiedObjectFromReader(ctx, "pdf", strings.Repeat("a", 64), bytes.NewReader(data))
	if !errors.Is(err, vault.ErrObjectChecksumMismatch) {
		t.Fatalf("ImportVerifiedObjectFromReader mismatch err = %v, want ErrObjectChecksumMismatch", err)
	}
	if _, err := v.GetObjectRecord(ctx, wantSHA); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("mismatched import stored object record: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(v.RuntimeDir(), "tmp"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "object-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("mismatched import left temp file %s", e.Name())
		}
	}

	// Matching digest commits atomically and readable.
	rec, err := v.ImportVerifiedObjectFromReader(ctx, "pdf", strings.ToUpper(wantSHA), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ImportVerifiedObjectFromReader: %v", err)
	}
	if rec.SHA256 != wantSHA || rec.Extension != "pdf" || rec.ByteSize != int64(len(data)) {
		t.Fatalf("imported record = %+v", rec)
	}
	_, got, err := v.ReadObjectBytes(ctx, wantSHA)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("ReadObjectBytes = len %d err=%v, want len %d", len(got), err, len(data))
	}
}

func TestRemoteObjectStateRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-remote-state")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	sha := vault.SumSHA256Hex([]byte("remote large pdf"))
	mod := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	state := vault.RemoteObjectState{
		SHA256:       sha,
		Extension:    "pdf",
		MediaType:    "application/pdf",
		ByteSize:     7 << 20,
		RemotePath:   "objects/" + sha[:2] + "/" + sha + ".pdf",
		LastModified: mod,
		RecordedAt:   mod.Add(time.Minute),
	}
	if err := v.RecordRemoteObjectState(ctx, state); err != nil {
		t.Fatalf("RecordRemoteObjectState: %v", err)
	}
	got, found, err := v.GetRemoteObjectState(ctx, strings.ToUpper(sha))
	if err != nil || !found {
		t.Fatalf("GetRemoteObjectState found=%v err=%v", found, err)
	}
	if got.SHA256 != sha || got.ByteSize != state.ByteSize || got.Extension != "pdf" || !got.LastModified.Equal(mod) {
		t.Fatalf("remote state = %+v", got)
	}
	list, err := v.ListRemoteObjectStates(ctx)
	if err != nil || len(list) != 1 || list[0].SHA256 != sha {
		t.Fatalf("ListRemoteObjectStates = %+v err=%v", list, err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if got, found, err := reopened.GetRemoteObjectState(ctx, sha); err != nil || !found || got.ByteSize != state.ByteSize {
		t.Fatalf("reopened remote state = %+v found=%v err=%v", got, found, err)
	}
	if err := reopened.ClearRemoteObjectState(ctx, sha); err != nil {
		t.Fatalf("ClearRemoteObjectState: %v", err)
	}
	if _, found, err := reopened.GetRemoteObjectState(ctx, sha); err != nil || found {
		t.Fatalf("cleared remote state found=%v err=%v", found, err)
	}
}
