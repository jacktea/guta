package vault_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/jacktea/gota/internal/vault"
)

func sampleAssetPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func sampleAssetJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 20, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func shaHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func countAssetFiles(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.Walk(filepath.Join(root, vault.AssetsDirName), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !info.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk assets dir: %v", err)
	}
	return count
}

func TestStoreAssetContentAddressesDedupesAndIndexesExtension(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	pngData := sampleAssetPNG(t, color.RGBA{R: 10, G: 120, B: 220, A: 255})
	pngSHA := shaHex(pngData)

	rec, err := v.StoreAsset(ctx, "Pasted Image.PNG", "image/png", pngData)
	if err != nil {
		t.Fatalf("StoreAsset(png): %v", err)
	}
	if rec.SHA256 != pngSHA {
		t.Fatalf("SHA256 = %q, want %q", rec.SHA256, pngSHA)
	}
	if rec.Extension != "png" || rec.MediaType != "image/png" {
		t.Fatalf("record media mapping = %+v, want png/image/png", rec)
	}
	if rec.ByteSize != int64(len(pngData)) || rec.Deduped {
		t.Fatalf("record size/deduped = %+v, want size=%d deduped=false", rec, len(pngData))
	}
	if rec.RelPath != "assets/"+pngSHA[:2]+"/"+pngSHA+".png" {
		t.Fatalf("RelPath = %q", rec.RelPath)
	}
	onDisk := filepath.Join(root, filepath.FromSlash(rec.RelPath))
	raw, err := os.ReadFile(onDisk)
	if err != nil {
		t.Fatalf("read stored asset: %v", err)
	}
	if !bytes.Equal(raw, pngData) {
		t.Fatalf("stored bytes differ from original")
	}

	// Storing identical bytes under another filename must dedupe (one file, same record).
	dup, err := v.StoreAsset(ctx, "another-name.png", "image/png", pngData)
	if err != nil {
		t.Fatalf("StoreAsset duplicate: %v", err)
	}
	if !dup.Deduped || dup.SHA256 != pngSHA || dup.Extension != "png" {
		t.Fatalf("duplicate record = %+v, want deduped same sha", dup)
	}
	if got := countAssetFiles(t, root); got != 1 {
		t.Fatalf("asset file count = %d, want 1", got)
	}

	// JPEG maps to jpg extension; index records extension and media type.
	jpgData := sampleAssetJPEG(t)
	jpgSHA := shaHex(jpgData)
	jpgRec, err := v.StoreAsset(ctx, "photo.jpeg", "image/jpeg", jpgData)
	if err != nil {
		t.Fatalf("StoreAsset(jpeg): %v", err)
	}
	if jpgRec.Extension != "jpg" || jpgRec.MediaType != "image/jpeg" {
		t.Fatalf("jpeg record = %+v, want jpg/image/jpeg", jpgRec)
	}
	if got := countAssetFiles(t, root); got != 2 {
		t.Fatalf("asset file count = %d, want 2", got)
	}

	// SVG records svg extension.
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"><rect width="2" height="2" fill="#f00"/></svg>`)
	svgRec, err := v.StoreAsset(ctx, "icon.svg", "", svgData)
	if err != nil {
		t.Fatalf("StoreAsset(svg): %v", err)
	}
	if svgRec.Extension != "svg" || svgRec.MediaType != "image/svg+xml" {
		t.Fatalf("svg record = %+v, want svg/image/svg+xml", svgRec)
	}

	// Local index DB lookup matches stored mapping.
	indexed, err := v.GetAssetRecord(ctx, pngSHA)
	if err != nil {
		t.Fatalf("GetAssetRecord: %v", err)
	}
	if indexed.Extension != "png" || indexed.MediaType != "image/png" || indexed.RelPath != rec.RelPath {
		t.Fatalf("indexed record = %+v, want %+v", indexed, rec)
	}
	indexedJPG, err := v.GetAssetRecord(ctx, jpgSHA)
	if err != nil || indexedJPG.Extension != "jpg" || indexedJPG.MediaType != "image/jpeg" {
		t.Fatalf("indexed jpg = %+v err=%v", indexedJPG, err)
	}

	// OpenAsset streams the stored file and returns authoritative metadata.
	af, err := v.OpenAsset(ctx, pngSHA)
	if err != nil {
		t.Fatalf("OpenAsset: %v", err)
	}
	defer func() { _ = af.Close() }()
	if af.Record.MediaType != "image/png" || af.Record.Extension != "png" {
		t.Fatalf("OpenAsset record = %+v", af.Record)
	}
	streamed, err := io.ReadAll(af.File)
	if err != nil {
		t.Fatalf("read opened asset: %v", err)
	}
	if !bytes.Equal(streamed, pngData) {
		t.Fatalf("streamed bytes differ")
	}

	// Missing asset returns ErrNotFound.
	if _, err := v.OpenAsset(ctx, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("OpenAsset(missing) err = %v, want ErrNotFound", err)
	}
}

func TestStoreAssetRejectsInvalidData(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	cases := []struct {
		name     string
		filename string
		media    string
		data     []byte
	}{
		{name: "empty", filename: "empty.png", media: "image/png", data: nil},
		{name: "text disguised as png", filename: "fake.png", media: "image/png", data: []byte("this is not an image")},
		{name: "json payload", filename: "data.json", media: "application/json", data: []byte(`{"hello":"world"}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := v.StoreAsset(ctx, tc.filename, tc.media, tc.data); !errors.Is(err, vault.ErrInvalidAsset) {
				t.Fatalf("StoreAsset err = %v, want ErrInvalidAsset", err)
			}
		})
	}
	if got := countAssetFiles(t, root); got != 0 {
		t.Fatalf("invalid uploads wrote %d asset files, want 0", got)
	}

	// Invalid SHA lookup is rejected as invalid asset, not silently resolved.
	if _, err := v.GetAssetRecord(ctx, "../etc/passwd"); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("GetAssetRecord(invalid) err = %v, want ErrInvalidAsset", err)
	}
}
