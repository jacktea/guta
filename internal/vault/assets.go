package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

// DefaultMaxAssetBytes is the default per-asset byte limit (256 MiB).
const DefaultMaxAssetBytes = 256 << 20

// MaxAssetBytes is kept as an untyped constant alias for callers that compare
// against either int or int64.
const MaxAssetBytes = DefaultMaxAssetBytes

var assetSHA256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// AssetRecord is the local index entry for a content-addressed asset stored at
// assets/<sha[:2]>/<sha>.<ext>. The extension is deliberately stored only in
// local state; KDoc attrs.assetId carries the pure sha256 string.
type AssetRecord struct {
	SHA256    string    `json:"sha256"`
	Extension string    `json:"extension"`
	MediaType string    `json:"media_type"`
	ByteSize  int64     `json:"byte_size"`
	RelPath   string    `json:"rel_path"`
	CreatedAt time.Time `json:"created_at"`
	// Deduped is true when StoreAsset found identical content already stored.
	Deduped bool `json:"deduped,omitempty"`
}

// AssetFile is an open stream over a stored asset.
type AssetFile struct {
	Record AssetRecord
	File   *os.File
	// Data holds decrypted bytes when a non-Noop BlobCipher is configured.
	Data       []byte
	ModTime    time.Time
	dataReader *bytes.Reader
}

var _ io.ReadSeekCloser = (*AssetFile)(nil)

func (f *AssetFile) ensureDataReader() *bytes.Reader {
	if f.dataReader == nil {
		f.dataReader = bytes.NewReader(f.Data)
	}
	return f.dataReader
}

// Read streams decrypted asset bytes from either the open file or in-memory Data.
func (f *AssetFile) Read(p []byte) (int, error) {
	if f == nil {
		return 0, errors.New("vault: nil asset file")
	}
	if f.Data != nil {
		return f.ensureDataReader().Read(p)
	}
	if f.File == nil {
		return 0, errors.New("vault: asset file has no data")
	}
	return f.File.Read(p)
}

// Seek repositions the stream offset within either the open file or in-memory Data.
func (f *AssetFile) Seek(offset int64, whence int) (int64, error) {
	if f == nil {
		return 0, errors.New("vault: nil asset file")
	}
	if f.Data != nil {
		return f.ensureDataReader().Seek(offset, whence)
	}
	if f.File == nil {
		return 0, errors.New("vault: asset file has no data")
	}
	return f.File.Seek(offset, whence)
}

// Close releases the underlying file handle.
func (f *AssetFile) Close() error {
	if f == nil || f.File == nil {
		return nil
	}
	return f.File.Close()
}

// Bytes returns the decrypted asset content. It reads from Data when present,
// otherwise from the open file.
func (f *AssetFile) Bytes() ([]byte, error) {
	if f == nil {
		return nil, errors.New("vault: nil asset file")
	}
	if f.Data != nil {
		return append([]byte(nil), f.Data...), nil
	}
	if f.File == nil {
		return nil, errors.New("vault: asset file has no data")
	}
	if _, err := f.File.Seek(0, 0); err != nil {
		return nil, err
	}
	return io.ReadAll(f.File)
}

var assetMediaTypeExtensions = map[string]string{
	"image/png":     "png",
	"image/jpeg":    "jpg",
	"image/webp":    "webp",
	"image/gif":     "gif",
	"image/svg+xml": "svg",
}

var assetExtensionMediaTypes = map[string]string{
	"png":      "image/png",
	"jpg":      "image/jpeg",
	"jpeg":     "image/jpeg",
	"webp":     "image/webp",
	"gif":      "image/gif",
	"svg":      "image/svg+xml",
	"bmp":      "image/bmp",
	"ico":      "image/x-icon",
	"avif":     "image/avif",
	"pdf":      "application/pdf",
	"docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"pptx":     "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"xlsx":     "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"md":       "text/markdown",
	"markdown": "text/markdown",
	"txt":      "text/plain",
	"json":     "application/json",
	"csv":      "text/csv",
	"xml":      "application/xml",
	"html":     "text/html",
	"htm":      "text/html",
	"yaml":     "application/yaml",
	"yml":      "application/yaml",
	"zip":      "application/zip",
	"dfpkg":    "application/zip",
	"bin":      "application/octet-stream",
}

var mediaTypePreferredExtension = map[string]string{
	"image/png":                                                                   "png",
	"image/jpeg":                                                                  "jpg",
	"image/webp":                                                                  "webp",
	"image/gif":                                                                   "gif",
	"image/svg+xml":                                                               "svg",
	"image/bmp":                                                                   "bmp",
	"image/x-icon":                                                                "ico",
	"image/avif":                                                                  "avif",
	"application/pdf":                                                             "pdf",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":     "docx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":           "xlsx",
	"text/markdown":                                                               "md",
	"text/plain":                                                                  "txt",
	"application/json":                                                            "json",
	"application/vnd.drawing-board.view+json":                                     "json",
	"text/csv":                                                                    "csv",
	"application/xml":                                                             "xml",
	"text/html":                                                                   "html",
	"application/yaml":                                                            "yaml",
	"application/zip":                                                             "zip",
	"application/octet-stream":                                                    "bin",
}

var safeAssetExtensionPattern = regexp.MustCompile(`^[a-z0-9]{1,12}$`)

func normalizeAssetExtension(raw string) (string, bool) {
	ext := strings.ToLower(strings.TrimSpace(raw))
	ext = strings.TrimPrefix(ext, ".")
	if !safeAssetExtensionPattern.MatchString(ext) {
		return "", false
	}
	return ext, true
}

func normalizeMediaType(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(raw, ';'); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	if raw == "" {
		return ""
	}
	slash := strings.IndexByte(raw, '/')
	if slash <= 0 || slash == len(raw)-1 || strings.IndexByte(raw[slash+1:], '/') >= 0 {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '/' || c == '.' || c == '+' || c == '-') {
			return ""
		}
	}
	return raw
}

func inferMediaTypeForExtension(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if mt, ok := assetExtensionMediaTypes[ext]; ok {
		return mt
	}
	if ext != "" {
		if mt := normalizeMediaType(mime.TypeByExtension("." + ext)); mt != "" {
			return mt
		}
	}
	return ""
}

func inferAssetMediaTypeOnDisk(ext, fullPath string, cipher BlobCipher) string {
	if mt := inferMediaTypeForExtension(ext); mt != "" {
		return mt
	}
	if _, isNoop := cipher.(NoopCipher); isNoop {
		if f, err := os.Open(fullPath); err == nil {
			var sniff [512]byte
			n, _ := io.ReadFull(f, sniff[:])
			_ = f.Close()
			if n > 0 {
				if mt := normalizeMediaType(http.DetectContentType(sniff[:n])); mt != "" {
					return mt
				}
			}
		}
	}
	return "application/octet-stream"
}

func resolveBlobAssetMeta(filename, mediaTypeHint string, sniff []byte) (ext, mediaType string) {
	fileExt, hasFileExt := normalizeAssetExtension(filepath.Ext(filename))
	mediaType = normalizeMediaType(mediaTypeHint)
	if mediaType == "" && hasFileExt {
		mediaType = inferMediaTypeForExtension(fileExt)
	}
	if mediaType == "" && len(sniff) > 0 {
		mediaType = normalizeMediaType(http.DetectContentType(sniff))
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	if hasFileExt {
		return fileExt, mediaType
	}
	if preferred, ok := mediaTypePreferredExtension[mediaType]; ok {
		return preferred, mediaType
	}
	if idx := strings.IndexByte(mediaType, '/'); idx >= 0 {
		sub := strings.ToLower(mediaType[idx+1:])
		if plus := strings.IndexByte(sub, '+'); plus >= 0 {
			sub = sub[:plus]
		}
		if safeExt, ok := normalizeAssetExtension(sub); ok {
			return safeExt, mediaType
		}
	}
	return "bin", mediaType
}

// attachAssetReader binds a lock-free reader to node so ReferencedAssetIDs can
// inspect native Markdown blobs without acquiring v.mu or querying index.db.
func (v *Vault) attachAssetReader(node *Node) {
	if v == nil || node == nil {
		return
	}
	assetsDir := v.AssetsDir()
	cipher := v.Cipher()
	maxBytes := v.MaxAssetBytes()
	node.assetReader = func(assetID string) ([]byte, error) {
		return readAssetBytesDirect(assetsDir, cipher, maxBytes, assetID)
	}
}

func readAssetBytesDirect(assetsDir string, cipher BlobCipher, maxBytes int64, assetID string) ([]byte, error) {
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(assetsDir, sha[:2])
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("vault: read asset dir %s: %w", sha[:2], err)
	}
	prefix := sha + "."
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(name, prefix))
		if !safeAssetExtensionPattern.MatchString(ext) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, maxBytes+1))
		_ = f.Close()
		if rerr != nil {
			return nil, rerr
		}
		if int64(len(raw)) > maxBytes {
			return nil, fmt.Errorf("%w: asset exceeds %d bytes", ErrInvalidAsset, maxBytes)
		}
		if _, isNoop := cipher.(NoopCipher); !isNoop {
			return cipher.Decrypt(raw)
		}
		return raw, nil
	}
	return nil, ErrNotFound
}

// NodeReferencedAssetIDs returns node.ReferencedAssetIDs() with the vault's
// lock-free asset reader attached to a shallow copy when node was unmarshaled
// externally (for example, a remote WebDAV envelope).
func (v *Vault) NodeReferencedAssetIDs(ctx context.Context, node *Node) []string {
	_ = ctx
	if node == nil {
		return nil
	}
	cp := *node
	if cp.assetReader == nil && v != nil {
		v.attachAssetReader(&cp)
	}
	return cp.ReferencedAssetIDs()
}

// NormalizeAssetSHA256 validates a canonical asset digest and lowercases it.
func NormalizeAssetSHA256(id string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(id))
	if !assetSHA256Pattern.MatchString(normalized) {
		return "", fmt.Errorf("%w: malformed sha256 %q", ErrInvalidAsset, id)
	}
	return normalized, nil
}

// StoreAsset content-addresses image bytes by SHA-256, dedupes writes to
// assets/<sha[:2]>/<sha>.<ext>, and records the extension/media type mapping
// in the local index database. The returned SHA256 is the pure assetId stored
// in KDoc attrs.
func (v *Vault) StoreAsset(ctx context.Context, filename, mediaTypeHint string, data []byte) (*AssetRecord, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidAsset)
	}
	if maxBytes := v.MaxAssetBytes(); int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, len(data), maxBytes)
	}
	mediaType, ok := transfer.SniffImportImageMediaType(data, filename)
	if !ok || !transfer.SupportedImportImageMediaTypes[mediaType] {
		hint := strings.TrimSpace(mediaTypeHint)
		if hint != "" {
			return nil, fmt.Errorf("%w: unsupported or invalid image data (declared %q)", ErrInvalidAsset, hint)
		}
		return nil, fmt.Errorf("%w: unsupported or invalid image data", ErrInvalidAsset)
	}
	ext, ok := assetMediaTypeExtensions[mediaType]
	if !ok {
		return nil, fmt.Errorf("%w: unsupported media type %q", ErrInvalidAsset, mediaType)
	}

	sha := SumSHA256Hex(data)
	relPath := filepath.ToSlash(filepath.Join(AssetsDirName, sha[:2], sha+"."+ext))
	target := filepath.Join(v.AssetsDir(), sha[:2], sha+"."+ext)

	v.mu.Lock()
	defer v.mu.Unlock()

	deduped := false
	if _, err := os.Stat(target); err == nil {
		deduped = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: stat asset %s: %w", sha, err)
	} else {
		sealed, err := v.encryptBlob(data)
		if err != nil {
			return nil, fmt.Errorf("vault: encrypt asset %s: %w", sha, err)
		}
		if err := writeFileAtomic(v.tempDir(), target, sealed); err != nil {
			return nil, fmt.Errorf("vault: write asset %s: %w", sha, err)
		}
	}

	now := v.now().UTC()
	rec := AssetRecord{
		SHA256:    sha,
		Extension: ext,
		MediaType: mediaType,
		ByteSize:  int64(len(data)),
		RelPath:   relPath,
		CreatedAt: now,
		Deduped:   deduped,
	}
	if existing, found, err := v.index.GetAsset(ctx, sha); err != nil {
		return nil, err
	} else if found {
		deduped = true
		rec.Deduped = true
		rec.CreatedAt = existing.CreatedAt
	}
	if err := v.upsertAssetRecordLocked(ctx, rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// GetAssetRecord returns the local index mapping for a stored asset. If the
// index row is missing but the content-addressed file exists, it is rebuilt
// from the on-disk extension.
func (v *Vault) GetAssetRecord(ctx context.Context, assetID string) (AssetRecord, error) {
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return AssetRecord{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lookupAssetRecordLocked(ctx, sha)
}

func (v *Vault) upsertAssetRecordLocked(ctx context.Context, rec AssetRecord) error {
	return v.index.UpsertAsset(ctx, rec)
}

func (v *Vault) lookupAssetRecordLocked(ctx context.Context, sha string) (AssetRecord, error) {
	rec, found, err := v.index.GetAsset(ctx, sha)
	if err != nil {
		return AssetRecord{}, err
	}
	if found {
		return rec, nil
	}

	// Index rebuild fallback: locate assets/<sha[:2]>/<sha>.<ext> on disk.
	dir := filepath.Join(v.AssetsDir(), sha[:2])
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AssetRecord{}, ErrNotFound
		}
		return AssetRecord{}, fmt.Errorf("vault: read asset dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, sha+".") {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(name, sha+"."))
		if !safeAssetExtensionPattern.MatchString(ext) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return AssetRecord{}, fmt.Errorf("vault: stat asset %s: %w", sha, err)
		}
		mediaType := inferAssetMediaTypeOnDisk(ext, filepath.Join(dir, name), v.Cipher())
		rec = AssetRecord{
			SHA256:    sha,
			Extension: ext,
			MediaType: mediaType,
			ByteSize:  info.Size(),
			RelPath:   filepath.ToSlash(filepath.Join(AssetsDirName, sha[:2], name)),
			CreatedAt: info.ModTime().UTC(),
		}
		if err := v.index.UpsertAsset(ctx, rec); err != nil {
			return AssetRecord{}, err
		}
		return rec, nil
	}
	return AssetRecord{}, ErrNotFound
}

// reconcileAssetsLocked refreshes index.db's assets table against disk while
// preserving existing rows whose RelPath still matches (so custom MIME types
// and CreatedAt timestamps survive healthy reopens). The caller must hold v.mu.
func (v *Vault) reconcileAssetsLocked(ctx context.Context) error {
	existing, err := v.index.ListAssets(ctx)
	if err != nil {
		return err
	}
	existingBySHA := make(map[string]AssetRecord, len(existing))
	for _, rec := range existing {
		existingBySHA[rec.SHA256] = rec
	}

	seen := make(map[string]bool, len(existing))
	var toUpsert []AssetRecord
	walkErr := filepath.WalkDir(v.AssetsDir(), func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			if errors.Is(werr, os.ErrNotExist) {
				return nil
			}
			return werr
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		sha, ok := assetSHAFromFilename(name)
		if !ok {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != sha[:2] {
			return nil
		}
		ext := strings.ToLower(strings.TrimPrefix(name, sha+"."))
		if !safeAssetExtensionPattern.MatchString(ext) {
			return nil
		}
		relPath := filepath.ToSlash(filepath.Join(AssetsDirName, sha[:2], name))
		seen[sha] = true
		if prev, found := existingBySHA[sha]; found && prev.RelPath == relPath {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		toUpsert = append(toUpsert, AssetRecord{
			SHA256:    sha,
			Extension: ext,
			MediaType: inferAssetMediaTypeOnDisk(ext, path, v.Cipher()),
			ByteSize:  info.Size(),
			RelPath:   relPath,
			CreatedAt: info.ModTime().UTC(),
		})
		return nil
	})
	if walkErr != nil {
		return fmt.Errorf("vault: reconcile assets: %w", walkErr)
	}
	sort.Slice(toUpsert, func(i, j int) bool { return toUpsert[i].SHA256 < toUpsert[j].SHA256 })
	for _, rec := range toUpsert {
		if err := v.index.UpsertAsset(ctx, rec); err != nil {
			return err
		}
	}
	for sha := range existingBySHA {
		if !seen[sha] {
			if err := v.index.DeleteAsset(ctx, sha); err != nil {
				return err
			}
		}
	}
	return nil
}

// OpenAsset opens a stored asset for streaming (used by the mygo:// protocol).
func (v *Vault) OpenAsset(ctx context.Context, assetID string) (*AssetFile, error) {
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return nil, err
	}
	rec, err := v.GetAssetRecord(ctx, sha)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(v.Root(), filepath.FromSlash(rec.RelPath))
	if _, isNoop := v.Cipher().(NoopCipher); !isNoop {
		raw, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, ErrNotFound
			}
			return nil, fmt.Errorf("vault: read asset %s: %w", sha, err)
		}
		plaintext, err := v.decryptBlob(raw)
		if err != nil {
			return nil, fmt.Errorf("vault: decrypt asset %s: %w", sha, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("vault: stat asset %s: %w", sha, err)
		}
		return &AssetFile{Record: rec, Data: plaintext, ModTime: info.ModTime()}, nil
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("vault: open asset %s: %w", sha, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("vault: stat asset %s: %w", sha, err)
	}
	return &AssetFile{Record: rec, File: file, ModTime: info.ModTime()}, nil
}

func (s *IndexDB) UpsertAsset(ctx context.Context, rec AssetRecord) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO assets (sha256, extension, media_type, byte_size, rel_path, created_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(sha256) DO UPDATE SET
	extension = excluded.extension,
	media_type = excluded.media_type,
	byte_size = excluded.byte_size,
	rel_path = excluded.rel_path,
	created_at = excluded.created_at
`, rec.SHA256, rec.Extension, rec.MediaType, rec.ByteSize, rec.RelPath, rec.CreatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("vault: upsert asset %q: %w", rec.SHA256, err)
	}
	return nil
}

func (s *IndexDB) GetAsset(ctx context.Context, sha string) (AssetRecord, bool, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT sha256, extension, media_type, byte_size, rel_path, created_at
FROM assets WHERE sha256 = ?`, sha)
	var (
		rec       AssetRecord
		createdAt string
	)
	err := row.Scan(&rec.SHA256, &rec.Extension, &rec.MediaType, &rec.ByteSize, &rec.RelPath, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AssetRecord{}, false, nil
	}
	if err != nil {
		return AssetRecord{}, false, fmt.Errorf("vault: get asset %q: %w", sha, err)
	}
	parsed, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return AssetRecord{}, false, fmt.Errorf("vault: parse asset created_at %q: %w", createdAt, err)
	}
	rec.CreatedAt = parsed
	return rec, true, nil
}

// DeleteAsset removes the local index row for one asset SHA-256.
func (s *IndexDB) DeleteAsset(ctx context.Context, sha string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM assets WHERE sha256 = ?`, sha); err != nil {
		return fmt.Errorf("vault: delete asset %q: %w", sha, err)
	}
	return nil
}

// ListAssets returns all indexed asset records ordered by SHA-256.
func (s *IndexDB) ListAssets(ctx context.Context) ([]AssetRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT sha256, extension, media_type, byte_size, rel_path, created_at
FROM assets ORDER BY sha256`)
	if err != nil {
		return nil, fmt.Errorf("vault: list assets: %w", err)
	}
	defer rows.Close()
	var out []AssetRecord
	for rows.Next() {
		var (
			rec       AssetRecord
			createdAt string
		)
		if err := rows.Scan(&rec.SHA256, &rec.Extension, &rec.MediaType, &rec.ByteSize, &rec.RelPath, &createdAt); err != nil {
			return nil, fmt.Errorf("vault: scan asset: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339Nano, createdAt)
		if err != nil {
			return nil, fmt.Errorf("vault: parse asset created_at %q: %w", createdAt, err)
		}
		rec.CreatedAt = parsed
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate assets: %w", err)
	}
	return out, nil
}

// StoreBlobAsset content-addresses arbitrary asset bytes with any safe
// extension (^[a-z0-9]{1,12}$) and normalized MIME type.
func (v *Vault) StoreBlobAsset(ctx context.Context, filename, mediaTypeHint string, data []byte) (*AssetRecord, error) {
	return v.StoreBlobAssetFromReader(ctx, filename, mediaTypeHint, bytes.NewReader(data))
}

// StoreBlobAssetFromReader streams arbitrary asset bytes from r into a temp
// file while computing SHA-256, then atomically renames into assets/ and
// records metadata in index.db. For NoopCipher this runs in O(1) heap memory.
func (v *Vault) StoreBlobAssetFromReader(ctx context.Context, filename, mediaTypeHint string, r io.Reader) (*AssetRecord, error) {
	return v.storeAssetFromReader(ctx, r, func(sniff []byte) (string, string, error) {
		ext, mediaType := resolveBlobAssetMeta(filename, mediaTypeHint, sniff)
		return ext, mediaType, nil
	})
}

const streamChunkSize = 32 * 1024

func (v *Vault) storeAssetFromReader(
	ctx context.Context,
	r io.Reader,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*AssetRecord, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidAsset)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	maxBytes := v.MaxAssetBytes()
	if _, isNoop := v.Cipher().(NoopCipher); isNoop {
		return v.storeAssetStreamingNoop(ctx, r, maxBytes, resolveMeta)
	}
	// Future chunked streaming BlobCipher seam: currently non-Noop ciphers
	// encrypt whole blobs in memory before atomic write.
	return v.storeAssetStreamingCipher(ctx, r, maxBytes, resolveMeta)
}

func (v *Vault) storeAssetStreamingNoop(
	ctx context.Context,
	r io.Reader,
	maxBytes int64,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*AssetRecord, error) {
	tmpDir := v.tempDir()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("vault: create tmp dir: %w", err)
	}
	tmp, err := os.CreateTemp(tmpDir, "asset-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("vault: create asset temp file: %w", err)
	}
	tmpName := tmp.Name()
	renamed := false
	closed := false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	var sniff [512]byte
	sniffLen := 0
	buf := make([]byte, streamChunkSize)
	var total int64

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			total += int64(n)
			if total > maxBytes {
				return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, total, maxBytes)
			}
			if sniffLen < len(sniff) {
				copied := copy(sniff[sniffLen:], chunk)
				sniffLen += copied
			}
			if _, werr := hasher.Write(chunk); werr != nil {
				return nil, werr
			}
			if _, werr := tmp.Write(chunk); werr != nil {
				return nil, fmt.Errorf("vault: write asset temp file: %w", werr)
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, rerr
		}
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidAsset)
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("vault: sync asset temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		closed = true
		return nil, fmt.Errorf("vault: close asset temp file: %w", err)
	}
	closed = true

	ext, mediaType, err := resolveMeta(sniff[:sniffLen])
	if err != nil {
		return nil, err
	}
	sha := hex.EncodeToString(hasher.Sum(nil))
	relPath := filepath.ToSlash(filepath.Join(AssetsDirName, sha[:2], sha+"."+ext))
	target := filepath.Join(v.AssetsDir(), sha[:2], sha+"."+ext)

	v.mu.Lock()
	defer v.mu.Unlock()

	deduped := false
	if _, err := os.Stat(target); err == nil {
		deduped = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: stat asset %s: %w", sha, err)
	} else {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fmt.Errorf("vault: create asset dir %s: %w", sha[:2], err)
		}
		if err := os.Rename(tmpName, target); err != nil {
			return nil, fmt.Errorf("vault: rename asset %s: %w", sha, err)
		}
		renamed = true
	}
	return v.recordAssetLocked(ctx, sha, ext, mediaType, total, relPath, deduped)
}

func (v *Vault) storeAssetStreamingCipher(
	ctx context.Context,
	r io.Reader,
	maxBytes int64,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*AssetRecord, error) {
	var data bytes.Buffer
	buf := make([]byte, streamChunkSize)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > maxBytes {
				return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, total, maxBytes)
			}
			_, _ = data.Write(buf[:n])
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, rerr
		}
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidAsset)
	}
	raw := data.Bytes()
	sniff := raw
	if len(sniff) > 512 {
		sniff = sniff[:512]
	}
	ext, mediaType, err := resolveMeta(sniff)
	if err != nil {
		return nil, err
	}
	return v.commitAssetBytes(ctx, ext, mediaType, raw)
}

func (v *Vault) recordAssetLocked(ctx context.Context, sha, ext, mediaType string, byteSize int64, relPath string, deduped bool) (*AssetRecord, error) {
	now := v.now().UTC()
	rec := AssetRecord{
		SHA256:    sha,
		Extension: ext,
		MediaType: mediaType,
		ByteSize:  byteSize,
		RelPath:   relPath,
		CreatedAt: now,
		Deduped:   deduped,
	}
	if existing, found, err := v.index.GetAsset(ctx, sha); err != nil {
		return nil, err
	} else if found {
		rec.Deduped = true
		rec.CreatedAt = existing.CreatedAt
	}
	if err := v.upsertAssetRecordLocked(ctx, rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// StoreImportedAsset content-addresses any imported asset. Supported images use
// the strict image validation path of StoreAsset; non-image assets delegate to
// StoreBlobAsset. The returned SHA256 is the pure assetId stored in KDoc attrs
// or NodeBlob.
func (v *Vault) StoreImportedAsset(ctx context.Context, filename, mediaTypeHint string, data []byte) (*AssetRecord, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidAsset)
	}
	if maxBytes := v.MaxAssetBytes(); int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, len(data), maxBytes)
	}
	if mediaType, ok := transfer.SniffImportImageMediaType(data, filename); ok && transfer.SupportedImportImageMediaTypes[mediaType] {
		return v.StoreAsset(ctx, filename, mediaTypeHint, data)
	}
	return v.StoreBlobAsset(ctx, filename, mediaTypeHint, data)
}

func (v *Vault) commitAssetBytes(ctx context.Context, ext, mediaType string, data []byte) (*AssetRecord, error) {
	sha := SumSHA256Hex(data)
	relPath := filepath.ToSlash(filepath.Join(AssetsDirName, sha[:2], sha+"."+ext))
	target := filepath.Join(v.AssetsDir(), sha[:2], sha+"."+ext)

	v.mu.Lock()
	defer v.mu.Unlock()

	deduped := false
	if _, err := os.Stat(target); err == nil {
		deduped = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: stat asset %s: %w", sha, err)
	} else {
		sealed, err := v.encryptBlob(data)
		if err != nil {
			return nil, fmt.Errorf("vault: encrypt asset %s: %w", sha, err)
		}
		if err := writeFileAtomic(v.tempDir(), target, sealed); err != nil {
			return nil, fmt.Errorf("vault: write asset %s: %w", sha, err)
		}
	}
	return v.recordAssetLocked(ctx, sha, ext, mediaType, int64(len(data)), relPath, deduped)
}

// ReadAssetBytes reads a stored asset's index record and full payload.
func (v *Vault) ReadAssetBytes(ctx context.Context, assetID string) (*AssetRecord, []byte, error) {
	af, err := v.OpenAsset(ctx, assetID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = af.Close() }()
	data, err := af.Bytes()
	if err != nil {
		return nil, nil, fmt.Errorf("vault: read asset %s: %w", assetID, err)
	}
	if maxBytes := v.MaxAssetBytes(); int64(len(data)) > maxBytes {
		return nil, nil, fmt.Errorf("%w: asset exceeds %d bytes", ErrInvalidAsset, maxBytes)
	}
	rec := af.Record
	return &rec, data, nil
}

// RemoveAsset physically deletes every local file for sha under assets/<sha[:2]>/
// and removes its index row. It returns whether at least one file existed.
func (v *Vault) RemoveAsset(ctx context.Context, assetID string) (bool, error) {
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return false, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	dir := filepath.Join(v.AssetsDir(), sha[:2])
	entries, err := os.ReadDir(dir)
	removed := false
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasPrefix(name, sha+".") {
				continue
			}
			if rmErr := os.Remove(filepath.Join(dir, name)); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return removed, fmt.Errorf("vault: remove asset %s: %w", sha, rmErr)
			}
			removed = true
		}
		// Best-effort cleanup of the now-empty prefix directory.
		if remaining, rerr := os.ReadDir(dir); rerr == nil && len(remaining) == 0 {
			_ = os.Remove(dir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("vault: read asset dir %s: %w", sha, err)
	}
	if err := v.index.DeleteAsset(ctx, sha); err != nil {
		return removed, err
	}
	return removed, nil
}
