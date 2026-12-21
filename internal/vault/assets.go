package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

// MaxAssetBytes bounds a single stored image asset. The editor upload adapter
// enforces a smaller client-side limit; the vault is the authoritative guard.
const MaxAssetBytes = 16 << 20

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
	Data    []byte
	ModTime time.Time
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
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"webp": "image/webp",
	"gif":  "image/gif",
	"svg":  "image/svg+xml",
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
	if len(data) > MaxAssetBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, len(data), MaxAssetBytes)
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
		ext := strings.TrimPrefix(name, sha+".")
		mediaType, ok := assetExtensionMediaTypes[strings.ToLower(ext)]
		if !ok {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return AssetRecord{}, fmt.Errorf("vault: stat asset %s: %w", sha, err)
		}
		rec = AssetRecord{
			SHA256:    sha,
			Extension: strings.ToLower(ext),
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

// importedAssetExtensions maps non-image attachment MIME types accepted during
// document import (dfpkg attachments) to safe on-disk extensions.
var importedAssetExtensions = map[string]string{
	"application/pdf":          "pdf",
	"text/plain":               "txt",
	"application/json":         "json",
	"application/zip":          "zip",
	"application/octet-stream": "bin",
}

var safeImportExtensionPattern = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// StoreImportedAsset content-addresses any imported asset. Supported images use
// the strict image validation path of StoreAsset; non-image attachments from
// .dfpkg packages are accepted with a safe extension and declared/detected MIME
// type. The returned SHA256 is the pure assetId stored in KDoc attrs.
func (v *Vault) StoreImportedAsset(ctx context.Context, filename, mediaTypeHint string, data []byte) (*AssetRecord, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidAsset)
	}
	if len(data) > MaxAssetBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, len(data), MaxAssetBytes)
	}
	if mediaType, ok := transfer.SniffImportImageMediaType(data, filename); ok && transfer.SupportedImportImageMediaTypes[mediaType] {
		return v.StoreAsset(ctx, filename, mediaTypeHint, data)
	}
	mediaType := normalizeImportMediaType(mediaTypeHint)
	if mediaType == "" {
		mediaType = normalizeImportMediaType(http.DetectContentType(data))
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	ext := importExtensionFor(filename, mediaType)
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
		rec.Deduped = true
		rec.CreatedAt = existing.CreatedAt
	}
	if err := v.upsertAssetRecordLocked(ctx, rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func normalizeImportMediaType(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(raw, ';'); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	if raw == "" {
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

func importExtensionFor(filename, mediaType string) string {
	if ext, ok := importedAssetExtensions[mediaType]; ok {
		return ext
	}
	if rawExt := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), ".")); safeImportExtensionPattern.MatchString(rawExt) {
		return rawExt
	}
	if idx := strings.IndexByte(mediaType, '/'); idx >= 0 {
		sub := strings.ToLower(mediaType[idx+1:])
		if plus := strings.IndexByte(sub, '+'); plus >= 0 {
			sub = sub[:plus]
		}
		if safeImportExtensionPattern.MatchString(sub) {
			return sub
		}
	}
	return "bin"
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
	if len(data) > MaxAssetBytes {
		return nil, nil, fmt.Errorf("%w: asset exceeds %d bytes", ErrInvalidAsset, MaxAssetBytes)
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
