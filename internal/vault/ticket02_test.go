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

	"github.com/jacktea/gota/internal/vault"
)

func TestScanAssetReferencesProtectsAllDocumentTypeReferences(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}
	v := newTestVault(t, vault.WithClock(clock.Now))

	storePNG := func(c color.RGBA) string {
		rec, err := v.StoreAsset(ctx, "a.png", "image/png", sampleAssetPNG(t, c))
		if err != nil {
			t.Fatalf("StoreAsset: %v", err)
		}
		return rec.SHA256
	}
	storeBytes := func(name, mime string, data []byte) string {
		rec, err := v.StoreBlobAsset(ctx, name, mime, data)
		if err != nil {
			t.Fatalf("StoreBlobAsset(%s): %v", name, err)
		}
		return rec.SHA256
	}

	// Markdown blob + referenced image asset.
	mdImage := storePNG(color.RGBA{R: 11, A: 255})
	mdBlob := storeBytes("notes.md", "text/markdown", []byte("![pic](kdoc://asset/"+mdImage+")"))
	mdNode := mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "MD",
		Blob: &vault.NodeBlob{AssetID: mdBlob, Filename: "notes.md", MimeType: "text/markdown", ByteSize: 32},
	})
	_ = mdNode

	// Drawing blob + SVG/PNG preview snapshots.
	drawBlob := storeBytes("d.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"version":1}`))
	drawSVG := storeBytes("d.svg", "image/svg+xml", []byte("<svg/>"))
	drawPNG := storePNG(color.RGBA{G: 22, A: 255})
	mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeDrawing, Title: "Drawing",
		Blob:              &vault.NodeBlob{AssetID: drawBlob, Filename: "d.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: 13},
		PreviewSVGAssetID: drawSVG,
		PreviewPNGAssetID: drawPNG,
	})

	// File blob + PDF annotations sidecar.
	fileBlob := storeBytes("paper.pdf", "application/pdf", []byte("%PDF-1.4\n"))
	annBlob := storeBytes("ann.json", "application/json", []byte(`{"annotations":[]}`))
	mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper",
		Blob:               &vault.NodeBlob{AssetID: fileBlob, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: 9},
		AnnotationsAssetID: annBlob,
	})

	// KDoc embedded drawing assets (schema/svg/png).
	embSchema := storeBytes("e.json", "application/json", []byte(`{"version":1,"nodes":[]}`))
	embSVG := storeBytes("e.svg", "image/svg+xml", []byte("<svg/>"))
	embPNG := storePNG(color.RGBA{B: 33, A: 255})
	mustCreate(t, v, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, Title: "KDoc",
		Kdoc: sampleKDoc("embedded"),
		EmbeddedDrawings: map[string]vault.EmbeddedDrawing{
			"drw#1": {Title: "E", SchemaAssetID: embSchema, SVGAssetID: embSVG, PNGAssetID: embPNG},
		},
	})

	orphan := storePNG(color.RGBA{R: 44, G: 44, A: 255})

	scan, err := v.ScanAssetReferences(ctx)
	if err != nil {
		t.Fatalf("ScanAssetReferences: %v", err)
	}
	if scan.Unsafe {
		t.Fatalf("unexpected unsafe scan: %v", scan.Warnings)
	}
	all := []string{mdBlob, mdImage, drawBlob, drawSVG, drawPNG, fileBlob, annBlob, embSchema, embSVG, embPNG}
	for _, sha := range all {
		if !scan.Referenced[sha] {
			t.Fatalf("asset %s not protected by GC scan", sha)
		}
	}
	if scan.Referenced[orphan] {
		t.Fatalf("orphan asset %s wrongly referenced", orphan)
	}
}

func TestImportVerifiedAssetFromReaderVerifiesDigestAtomically(t *testing.T) {
	ctx := context.Background()
	v := newTestVault(t)
	data := []byte(strings.Repeat("verified-asset-data-", 128))
	wantSHA := vault.SumSHA256Hex(data)

	// Mismatched digest must be rejected without leaving an asset or temp file.
	_, err := v.ImportVerifiedAssetFromReader(ctx, "pdf", strings.Repeat("a", 64), bytes.NewReader(data))
	if !errors.Is(err, vault.ErrAssetChecksumMismatch) {
		t.Fatalf("ImportVerifiedAssetFromReader mismatch err = %v, want ErrAssetChecksumMismatch", err)
	}
	if _, err := v.GetAssetRecord(ctx, wantSHA); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("mismatched import stored asset record: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(v.RuntimeDir(), "tmp"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "asset-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("mismatched import left temp file %s", e.Name())
		}
	}

	// Matching digest commits atomically and readable.
	rec, err := v.ImportVerifiedAssetFromReader(ctx, "pdf", strings.ToUpper(wantSHA), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ImportVerifiedAssetFromReader: %v", err)
	}
	if rec.SHA256 != wantSHA || rec.Extension != "pdf" || rec.ByteSize != int64(len(data)) {
		t.Fatalf("imported record = %+v", rec)
	}
	_, got, err := v.ReadAssetBytes(ctx, wantSHA)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("ReadAssetBytes = len %d err=%v, want len %d", len(got), err, len(data))
	}
}

func TestRemoteAssetStateRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-remote-state")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	sha := vault.SumSHA256Hex([]byte("remote large pdf"))
	mod := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	state := vault.RemoteAssetState{
		SHA256:       sha,
		Extension:    "pdf",
		MediaType:    "application/pdf",
		ByteSize:     7 << 20,
		RemotePath:   "assets/" + sha[:2] + "/" + sha + ".pdf",
		LastModified: mod,
		RecordedAt:   mod.Add(time.Minute),
	}
	if err := v.RecordRemoteAssetState(ctx, state); err != nil {
		t.Fatalf("RecordRemoteAssetState: %v", err)
	}
	got, found, err := v.GetRemoteAssetState(ctx, strings.ToUpper(sha))
	if err != nil || !found {
		t.Fatalf("GetRemoteAssetState found=%v err=%v", found, err)
	}
	if got.SHA256 != sha || got.ByteSize != state.ByteSize || got.Extension != "pdf" || !got.LastModified.Equal(mod) {
		t.Fatalf("remote state = %+v", got)
	}
	list, err := v.ListRemoteAssetStates(ctx)
	if err != nil || len(list) != 1 || list[0].SHA256 != sha {
		t.Fatalf("ListRemoteAssetStates = %+v err=%v", list, err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if got, found, err := reopened.GetRemoteAssetState(ctx, sha); err != nil || !found || got.ByteSize != state.ByteSize {
		t.Fatalf("reopened remote state = %+v found=%v err=%v", got, found, err)
	}
	if err := reopened.ClearRemoteAssetState(ctx, sha); err != nil {
		t.Fatalf("ClearRemoteAssetState: %v", err)
	}
	if _, found, err := reopened.GetRemoteAssetState(ctx, sha); err != nil || found {
		t.Fatalf("cleared remote state found=%v err=%v", found, err)
	}
}
