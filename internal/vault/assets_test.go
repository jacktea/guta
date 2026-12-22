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

func TestAssetLimitConfigurableAndStrictImageStorePreserved(t *testing.T) {
	ctx := context.Background()

	defaultVault, err := vault.CreateVault(ctx, filepath.Join(t.TempDir(), "default"))
	if err != nil {
		t.Fatalf("CreateVault(default): %v", err)
	}
	defer func() { _ = defaultVault.Close() }()
	if got := defaultVault.MaxAssetBytes(); got != 256<<20 {
		t.Fatalf("default MaxAssetBytes = %d, want %d", got, 256<<20)
	}
	if vault.MaxAssetBytes != 256<<20 {
		t.Fatalf("vault.MaxAssetBytes = %d, want %d", vault.MaxAssetBytes, 256<<20)
	}

	limited, err := vault.CreateVault(ctx, filepath.Join(t.TempDir(), "limited"), vault.WithMaxAssetBytes(1024))
	if err != nil {
		t.Fatalf("CreateVault(limited): %v", err)
	}
	defer func() { _ = limited.Close() }()

	if limited.MaxAssetBytes() != 1024 {
		t.Fatalf("limited MaxAssetBytes = %d, want 1024", limited.MaxAssetBytes())
	}

	oversized := bytes.Repeat([]byte("a"), 1025)
	if _, err := limited.StoreBlobAsset(ctx, "big.pdf", "application/pdf", oversized); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("StoreBlobAsset oversized err = %v, want ErrInvalidAsset", err)
	}
	if _, err := limited.ImportAsset(ctx, "pdf", oversized); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("ImportAsset oversized err = %v, want ErrInvalidAsset", err)
	}
	if _, err := limited.StoreAsset(ctx, "big.png", "image/png", append(sampleAssetPNG(t, color.RGBA{R: 1, A: 255}), oversized...)); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("StoreAsset oversized err = %v, want ErrInvalidAsset", err)
	}

	// ReadAssetBytes also honors configurable MaxAssetBytes.
	fullRoot := filepath.Join(t.TempDir(), "read-limit")
	fullVault, err := vault.CreateVault(ctx, fullRoot)
	if err != nil {
		t.Fatalf("CreateVault(full): %v", err)
	}
	rec, err := fullVault.StoreBlobAsset(ctx, "big.txt", "text/plain", oversized)
	if err != nil {
		t.Fatalf("StoreBlobAsset(full): %v", err)
	}
	_ = fullVault.Close()

	reopenedLimited, err := vault.OpenVault(ctx, fullRoot, vault.WithMaxAssetBytes(1024))
	if err != nil {
		t.Fatalf("OpenVault(limited): %v", err)
	}
	defer func() { _ = reopenedLimited.Close() }()
	if _, _, err := reopenedLimited.ReadAssetBytes(ctx, rec.SHA256); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("ReadAssetBytes oversized err = %v, want ErrInvalidAsset", err)
	}

	// StoreAsset must still reject non-image formats.
	for _, tc := range []struct{ name, mime string }{
		{"paper.pdf", "application/pdf"},
		{"doc.md", "text/markdown"},
		{"view.json", "application/json"},
	} {
		if _, err := defaultVault.StoreAsset(ctx, tc.name, tc.mime, []byte("%PDF-1.4 payload")); !errors.Is(err, vault.ErrInvalidAsset) {
			t.Fatalf("StoreAsset(%s) err = %v, want ErrInvalidAsset", tc.name, err)
		}
	}
}

func TestStoreBlobAndImportAssetAcceptSafeExtensionsAndRejectUnsafe(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-blobs")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	blobCases := []struct {
		name     string
		filename string
		hint     string
		data     []byte
		wantExt  string
		wantMIME string
	}{
		{"pdf", "paper.pdf", "", []byte("%PDF-1.7 body"), "pdf", "application/pdf"},
		{"docx", "report.docx", "", []byte("PK\x03\x04docx-body"), "docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"pptx", "deck.pptx", "", []byte("PK\x03\x04pptx-body"), "pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		{"markdown", "notes.md", "", []byte("# Hello\nworld"), "md", "text/markdown"},
		{"drawing json", "board.drawing.json", "application/vnd.drawing-board.view+json; charset=utf-8", []byte(`{"v":1}`), "json", "application/vnd.drawing-board.view+json"},
		{"svg", "shape.svg", "", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "svg", "image/svg+xml"},
		{"png", "pic.png", "", sampleAssetPNG(t, color.RGBA{G: 180, A: 255}), "png", "image/png"},
		{"custom 12 char", "archive.custom123456", "", []byte{0x00, 0x01, 0x02, 0x03, 0xff}, "custom123456", "application/octet-stream"},
	}
	for _, tc := range blobCases {
		t.Run("blob_"+tc.name, func(t *testing.T) {
			rec, err := v.StoreBlobAsset(ctx, tc.filename, tc.hint, tc.data)
			if err != nil {
				t.Fatalf("StoreBlobAsset(%s): %v", tc.filename, err)
			}
			if rec.Extension != tc.wantExt || rec.MediaType != tc.wantMIME {
				t.Fatalf("StoreBlobAsset(%s) = ext:%q mime:%q, want ext:%q mime:%q", tc.filename, rec.Extension, rec.MediaType, tc.wantExt, tc.wantMIME)
			}
		})
	}

	// ImportAsset accepts safe extensions including custom 12-char and pdf/docx/pptx/md/json/svg/png.
	for _, tc := range []struct {
		ext      string
		data     []byte
		wantMIME string
	}{
		{"pdf", []byte("%PDF-1.4 imp"), "application/pdf"},
		{"docx", []byte("PK\x03\x04imp-docx"), "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"pptx", []byte("PK\x03\x04imp-pptx"), "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		{"md", []byte("# imp"), "text/markdown"},
		{"json", []byte(`{"imp":true}`), "application/json"},
		{"custom123456", []byte{0x00, 0x04, 0x05, 0xfe}, "application/octet-stream"},
	} {
		rec, err := v.ImportAsset(ctx, tc.ext, tc.data)
		if err != nil {
			t.Fatalf("ImportAsset(%s): %v", tc.ext, err)
		}
		if rec.Extension != tc.ext || rec.MediaType != tc.wantMIME {
			t.Fatalf("ImportAsset(%s) = ext:%q mime:%q, want %q/%q", tc.ext, rec.Extension, rec.MediaType, tc.ext, tc.wantMIME)
		}
	}

	// Unsafe or malformed extensions must be rejected by ImportAsset.
	for _, bad := range []string{"", "../evil", "a.b", "abcdefghijklm", "bad!ext", "   "} {
		if _, err := v.ImportAsset(ctx, bad, []byte("x")); !errors.Is(err, vault.ErrInvalidAsset) {
			t.Fatalf("ImportAsset(%q) err = %v, want ErrInvalidAsset", bad, err)
		}
	}
}

func TestRebuildAssetIndexOnMissingOrCorruptIndexDBAndPreserveCustomMIME(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-rebuild")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}

	stored := make(map[string]vault.AssetRecord)
	samples := []struct {
		filename string
		hint     string
		data     []byte
		wantExt  string
		wantMIME string
	}{
		{"a.pdf", "", []byte("%PDF-1.7 rebuild"), "pdf", "application/pdf"},
		{"b.docx", "", []byte("PK\x03\x04docx-rebuild"), "docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"c.pptx", "", []byte("PK\x03\x04pptx-rebuild"), "pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		{"d.md", "", []byte("# rebuild md"), "md", "text/markdown"},
		{"e.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"rebuild":true}`), "json", "application/vnd.drawing-board.view+json"},
		{"f.svg", "", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="1"/></svg>`), "svg", "image/svg+xml"},
		{"g.png", "", sampleAssetPNG(t, color.RGBA{B: 255, A: 255}), "png", "image/png"},
		{"h.custom123456", "", []byte{0x00, 0x08, 0x09, 0xfd}, "custom123456", "application/octet-stream"},
	}
	for _, s := range samples {
		rec, err := v.StoreBlobAsset(ctx, s.filename, s.hint, s.data)
		if err != nil {
			t.Fatalf("StoreBlobAsset(%s): %v", s.filename, err)
		}
		stored[s.wantExt] = *rec
	}
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 1. Healthy reopen must preserve custom MIME on .json.
	healthy, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault(healthy): %v", err)
	}
	jsonRec, err := healthy.GetAssetRecord(ctx, stored["json"].SHA256)
	if err != nil {
		t.Fatalf("GetAssetRecord(json healthy): %v", err)
	}
	if jsonRec.MediaType != "application/vnd.drawing-board.view+json" {
		t.Fatalf("healthy reopen clobbered custom MIME: got %q", jsonRec.MediaType)
	}
	_ = healthy.Close()

	// 2. Delete index.db (+ wal/shm) and verify full-format rebuild on reopen.
	indexPath := filepath.Join(root, vault.RuntimeDirName, vault.IndexDBFilename)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(indexPath + suffix)
	}
	rebuiltMissing, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault(missing index.db): %v", err)
	}
	assertRebuiltAssets(t, ctx, rebuiltMissing, stored)
	_ = rebuiltMissing.Close()

	// 3. Corrupt index.db with garbage bytes and verify recovery + full-format rebuild.
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(indexPath + suffix)
	}
	if err := os.WriteFile(indexPath, []byte("not a valid sqlite database file at all!!!"), 0o644); err != nil {
		t.Fatalf("corrupt index.db: %v", err)
	}
	rebuiltCorrupt, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault(corrupt index.db): %v", err)
	}
	defer func() { _ = rebuiltCorrupt.Close() }()
	assertRebuiltAssets(t, ctx, rebuiltCorrupt, stored)
}

func assertRebuiltAssets(t *testing.T, ctx context.Context, v *vault.Vault, stored map[string]vault.AssetRecord) {
	t.Helper()
	list, err := v.IndexDB().ListAssets(ctx)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(list) != len(stored) {
		t.Fatalf("ListAssets count = %d, want %d", len(list), len(stored))
	}
	wantMIMERebuilt := map[string]string{
		"pdf":          "application/pdf",
		"docx":         "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"pptx":         "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"md":           "text/markdown",
		"json":         "application/json",
		"svg":          "image/svg+xml",
		"png":          "image/png",
		"custom123456": "application/octet-stream",
	}
	for ext, orig := range stored {
		rec, err := v.GetAssetRecord(ctx, orig.SHA256)
		if err != nil {
			t.Fatalf("GetAssetRecord(%s): %v", ext, err)
		}
		if rec.Extension != ext || rec.MediaType != wantMIMERebuilt[ext] || rec.ByteSize != orig.ByteSize || rec.RelPath != orig.RelPath {
			t.Fatalf("rebuilt %s = %+v, want ext=%s mime=%s size=%d rel=%s", ext, rec, ext, wantMIMERebuilt[ext], orig.ByteSize, orig.RelPath)
		}
		af, err := v.OpenAsset(ctx, orig.SHA256)
		if err != nil {
			t.Fatalf("OpenAsset(%s): %v", ext, err)
		}
		_ = af.Close()
	}
}

type patternReader struct {
	total     int64
	pos       int64
	prefix    []byte
	errAt     int64
	errToSend error
}

func (r *patternReader) Read(p []byte) (int, error) {
	if r.errToSend != nil && r.pos >= r.errAt {
		return 0, r.errToSend
	}
	if r.pos >= r.total {
		return 0, io.EOF
	}
	rem := r.total - r.pos
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	if r.errToSend != nil && r.pos+int64(len(p)) > r.errAt {
		p = p[:r.errAt-r.pos]
	}
	for i := range p {
		idx := r.pos + int64(i)
		if idx < int64(len(r.prefix)) {
			p[i] = r.prefix[idx]
		} else {
			p[i] = byte((idx * 31) % 251)
		}
	}
	r.pos += int64(len(p))
	return len(p), nil
}

func patternExpectedSHA(t *testing.T, total int64, prefix []byte) string {
	t.Helper()
	h := sha256.New()
	r := &patternReader{total: total, prefix: prefix}
	if _, err := io.CopyBuffer(h, r, make([]byte, 32*1024)); err != nil {
		t.Fatalf("compute expected sha: %v", err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func countTmpFiles(t *testing.T, root string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, vault.RuntimeDirName, "tmp"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		t.Fatalf("read tmp dir: %v", err)
	}
	return len(entries)
}

func TestStreamingLargeAssetWriteAndOpenOver20MB(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-stream-22mb")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	const size = int64(22 << 20) // 22 MiB > 20MB
	prefix := []byte("%PDF-1.7\n")
	wantSHA := patternExpectedSHA(t, size, prefix)

	rec, err := v.StoreBlobAssetFromReader(ctx, "large-paper.pdf", "", &patternReader{total: size, prefix: prefix})
	if err != nil {
		t.Fatalf("StoreBlobAssetFromReader(22MB): %v", err)
	}
	if rec.SHA256 != wantSHA || rec.ByteSize != size || rec.Extension != "pdf" || rec.MediaType != "application/pdf" || rec.Deduped {
		t.Fatalf("unexpected 22MB record: %+v (want sha=%s size=%d)", rec, wantSHA, size)
	}
	if tmpCount := countTmpFiles(t, root); tmpCount != 0 {
		t.Fatalf("leftover temp files after stream write = %d, want 0", tmpCount)
	}

	// OpenAsset returns io.ReadSeekCloser supporting Seek + Read + full stream hash check.
	af, err := v.OpenAsset(ctx, rec.SHA256)
	if err != nil {
		t.Fatalf("OpenAsset(22MB): %v", err)
	}
	defer func() { _ = af.Close() }()
	var rsc io.ReadSeekCloser = af

	const seekOffset = int64(21 << 20)
	if gotPos, err := rsc.Seek(seekOffset, io.SeekStart); err != nil || gotPos != seekOffset {
		t.Fatalf("Seek(%d) = %d err=%v", seekOffset, gotPos, err)
	}
	tail := make([]byte, 64)
	if _, err := io.ReadFull(rsc, tail); err != nil {
		t.Fatalf("ReadFull tail: %v", err)
	}
	for i := range tail {
		want := byte(((seekOffset + int64(i)) * 31) % 251)
		if tail[i] != want {
			t.Fatalf("tail[%d] = %d, want %d", i, tail[i], want)
		}
	}

	if _, err := rsc.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("Seek(0): %v", err)
	}
	gotHash := sha256.New()
	if _, err := io.CopyBuffer(gotHash, rsc, make([]byte, 32*1024)); err != nil {
		t.Fatalf("stream read 22MB: %v", err)
	}
	if got := hex.EncodeToString(gotHash.Sum(nil)); got != wantSHA {
		t.Fatalf("streamed 22MB sha = %s, want %s", got, wantSHA)
	}

	// Writing the same 22 MiB again dedupes cleanly without leaving temp files.
	dup, err := v.StoreBlobAssetFromReader(ctx, "copy.pdf", "", &patternReader{total: size, prefix: prefix})
	if err != nil {
		t.Fatalf("StoreBlobAssetFromReader(dup 22MB): %v", err)
	}
	if !dup.Deduped || dup.SHA256 != wantSHA {
		t.Fatalf("dup record = %+v, want deduped sha=%s", dup, wantSHA)
	}
	if got := countAssetFiles(t, root); got != 1 {
		t.Fatalf("asset file count after dedup = %d, want 1", got)
	}
	if tmpCount := countTmpFiles(t, root); tmpCount != 0 {
		t.Fatalf("leftover temp files after dedup = %d, want 0", tmpCount)
	}
}

func TestStreamingAssetEdgeCasesAndEncryptedRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-stream-edge")
	v, err := vault.CreateVault(ctx, root, vault.WithMaxAssetBytes(64*1024))
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	if _, err := v.StoreBlobAssetFromReader(ctx, "nil.pdf", "", nil); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("nil reader err = %v, want ErrInvalidAsset", err)
	}
	if _, err := v.StoreBlobAssetFromReader(ctx, "empty.pdf", "", bytes.NewReader(nil)); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("empty reader err = %v, want ErrInvalidAsset", err)
	}
	if _, err := v.StoreBlobAssetFromReader(ctx, "big.pdf", "", &patternReader{total: 64*1024 + 1}); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("oversized reader err = %v, want ErrInvalidAsset", err)
	}
	sentinelErr := errors.New("boom read error")
	if _, err := v.StoreBlobAssetFromReader(ctx, "err.pdf", "", &patternReader{total: 4096, errAt: 1024, errToSend: sentinelErr}); !errors.Is(err, sentinelErr) {
		t.Fatalf("mid-stream error = %v, want %v", err, sentinelErr)
	}
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := v.StoreBlobAssetFromReader(cancelledCtx, "cancel.pdf", "", &patternReader{total: 4096}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx err = %v, want context.Canceled", err)
	}
	if _, err := v.ImportAssetFromReader(ctx, "../bad", &patternReader{total: 100}); !errors.Is(err, vault.ErrInvalidAsset) {
		t.Fatalf("ImportAssetFromReader unsafe ext err = %v, want ErrInvalidAsset", err)
	}
	if tmpCount := countTmpFiles(t, root); tmpCount != 0 {
		t.Fatalf("leftover temp files after failures = %d, want 0", tmpCount)
	}

	// Non-Noop BlobCipher streaming round-trip (StoreBlobAssetFromReader + ImportAssetFromReader + Read/Seek).
	encRoot := filepath.Join(t.TempDir(), "vault-stream-enc")
	encV, err := vault.CreateVault(ctx, encRoot, vault.WithCipher(reverseCipher{}))
	if err != nil {
		t.Fatalf("CreateVault(enc): %v", err)
	}
	defer func() { _ = encV.Close() }()

	payload := []byte("%PDF-1.7 encrypted streaming payload")
	rec1, err := encV.StoreBlobAssetFromReader(ctx, "enc.pdf", "", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("StoreBlobAssetFromReader(enc): %v", err)
	}
	if rec1.SHA256 != shaHex(payload) || rec1.Extension != "pdf" || rec1.MediaType != "application/pdf" {
		t.Fatalf("enc rec1 = %+v", rec1)
	}
	af, err := encV.OpenAsset(ctx, rec1.SHA256)
	if err != nil {
		t.Fatalf("OpenAsset(enc): %v", err)
	}
	defer func() { _ = af.Close() }()
	if _, err := af.Seek(9, io.SeekStart); err != nil {
		t.Fatalf("Seek(enc): %v", err)
	}
	rest, err := io.ReadAll(af)
	if err != nil || string(rest) != string(payload[9:]) {
		t.Fatalf("Seek+Read(enc) = %q err=%v, want %q", rest, err, payload[9:])
	}

	payload2 := []byte("# encrypted markdown stream")
	rec2, err := encV.ImportAssetFromReader(ctx, "md", bytes.NewReader(payload2))
	if err != nil {
		t.Fatalf("ImportAssetFromReader(enc): %v", err)
	}
	if rec2.SHA256 != shaHex(payload2) || rec2.Extension != "md" || rec2.MediaType != "text/markdown" {
		t.Fatalf("enc rec2 = %+v", rec2)
	}
}
