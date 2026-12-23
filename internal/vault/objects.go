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

// DefaultMaxObjectBytes is the default per-object byte limit (256 MiB).
const DefaultMaxObjectBytes = 256 << 20

// MaxObjectBytes is kept as an untyped constant alias for callers that compare
// against either int or int64.
const MaxObjectBytes = DefaultMaxObjectBytes

var objectSHA256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// ObjectRecord is the local index entry for a content-addressed object stored at
// objects/<sha[:2]>/<sha>.<ext>. The extension is deliberately stored only in
// local state; references carry the pure sha256 string.
type ObjectRecord struct {
	SHA256    string    `json:"sha256"`
	Extension string    `json:"extension"`
	MediaType string    `json:"media_type"`
	ByteSize  int64     `json:"byte_size"`
	RelPath   string    `json:"rel_path"`
	CreatedAt time.Time `json:"created_at"`
	// Deduped is true when StoreObject found identical content already stored.
	Deduped bool `json:"deduped,omitempty"`
}

// ObjectFile is an open stream over a stored object.
type ObjectFile struct {
	Record ObjectRecord
	File   *os.File
	// Data holds decrypted bytes when a non-Noop BlobCipher is configured.
	Data       []byte
	ModTime    time.Time
	dataReader *bytes.Reader
}

var _ io.ReadSeekCloser = (*ObjectFile)(nil)

func (f *ObjectFile) ensureDataReader() *bytes.Reader {
	if f.dataReader == nil {
		f.dataReader = bytes.NewReader(f.Data)
	}
	return f.dataReader
}

// Read streams decrypted object bytes from either the open file or in-memory Data.
func (f *ObjectFile) Read(p []byte) (int, error) {
	if f == nil {
		return 0, errors.New("vault: nil object file")
	}
	if f.Data != nil {
		return f.ensureDataReader().Read(p)
	}
	if f.File == nil {
		return 0, errors.New("vault: object file has no data")
	}
	return f.File.Read(p)
}

// Seek repositions the stream offset within either the open file or in-memory Data.
func (f *ObjectFile) Seek(offset int64, whence int) (int64, error) {
	if f == nil {
		return 0, errors.New("vault: nil object file")
	}
	if f.Data != nil {
		return f.ensureDataReader().Seek(offset, whence)
	}
	if f.File == nil {
		return 0, errors.New("vault: object file has no data")
	}
	return f.File.Seek(offset, whence)
}

// Close releases the underlying file handle.
func (f *ObjectFile) Close() error {
	if f == nil || f.File == nil {
		return nil
	}
	return f.File.Close()
}

// Bytes returns the decrypted object content. It reads from Data when present,
// otherwise from the open file.
func (f *ObjectFile) Bytes() ([]byte, error) {
	if f == nil {
		return nil, errors.New("vault: nil object file")
	}
	if f.Data != nil {
		return append([]byte(nil), f.Data...), nil
	}
	if f.File == nil {
		return nil, errors.New("vault: object file has no data")
	}
	if _, err := f.File.Seek(0, 0); err != nil {
		return nil, err
	}
	return io.ReadAll(f.File)
}

var objectMediaTypeExtensions = map[string]string{
	"image/png":     "png",
	"image/jpeg":    "jpg",
	"image/webp":    "webp",
	"image/gif":     "gif",
	"image/svg+xml": "svg",
}

var objectExtensionMediaTypes = map[string]string{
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
	"image/png":       "png",
	"image/jpeg":      "jpg",
	"image/webp":      "webp",
	"image/gif":       "gif",
	"image/svg+xml":   "svg",
	"image/bmp":       "bmp",
	"image/x-icon":    "ico",
	"image/avif":      "avif",
	"application/pdf": "pdf",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   "docx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "xlsx",
	"text/markdown":    "md",
	"text/plain":       "txt",
	"application/json": "json",
	"application/vnd.docfabric.kdoc+json":     "json",
	"application/vnd.drawing-board.view+json": "json",
	"text/csv":                 "csv",
	"application/xml":          "xml",
	"text/html":                "html",
	"application/yaml":         "yaml",
	"application/zip":          "zip",
	"application/octet-stream": "bin",
}

var safeObjectExtensionPattern = regexp.MustCompile(`^[a-z0-9]{1,12}$`)

func normalizeObjectExtension(raw string) (string, bool) {
	ext := strings.ToLower(strings.TrimSpace(raw))
	ext = strings.TrimPrefix(ext, ".")
	if !safeObjectExtensionPattern.MatchString(ext) {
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
	if mt, ok := objectExtensionMediaTypes[ext]; ok {
		return mt
	}
	if ext != "" {
		if mt := normalizeMediaType(mime.TypeByExtension("." + ext)); mt != "" {
			return mt
		}
	}
	return ""
}

func inferObjectMediaTypeOnDisk(ext, fullPath string, cipher BlobCipher) string {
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

func resolveBlobObjectMeta(filename, mediaTypeHint string, sniff []byte) (ext, mediaType string) {
	fileExt, hasFileExt := normalizeObjectExtension(filepath.Ext(filename))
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
		if safeExt, ok := normalizeObjectExtension(sub); ok {
			return safeExt, mediaType
		}
	}
	return "bin", mediaType
}

// attachObjectReader binds a lock-free reader and inline reference scanner to
// node so ReferencedObjectIDs can inspect payloads without acquiring v.mu or
// querying index.db.
func (v *Vault) attachObjectReader(node *Node) {
	if v == nil || node == nil {
		return
	}
	objectsDir := v.ObjectsDir()
	cipher := v.Cipher()
	maxBytes := v.MaxObjectBytes()
	node.objectReader = func(objectID string) ([]byte, error) {
		return readObjectBytesDirect(objectsDir, cipher, maxBytes, objectID)
	}
	adapters := v.adapters
	node.inlineScanner = func(docType DocType, raw []byte) []string {
		ids, ok, err := effectiveScanInlineObjectIDs(adapters, docType, raw)
		if !ok || err != nil {
			return nil
		}
		return ids
	}
}

func findObjectFileOnDisk(objectsDir, sha string) (name, ext, fullPath string, err error) {
	dir := filepath.Join(objectsDir, sha[:2])
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", "", ErrNotFound
		}
		return "", "", "", fmt.Errorf("vault: read object dir %s: %w", sha[:2], err)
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
		if !safeObjectExtensionPattern.MatchString(ext) {
			continue
		}
		return name, ext, filepath.Join(dir, name), nil
	}
	return "", "", "", ErrNotFound
}

func readObjectBytesDirect(objectsDir string, cipher BlobCipher, maxBytes int64, objectID string) ([]byte, error) {
	sha, err := NormalizeObjectSHA256(objectID)
	if err != nil {
		return nil, err
	}
	_, _, fullPath, err := findObjectFileOnDisk(objectsDir, sha)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, err
	}
	raw, rerr := io.ReadAll(io.LimitReader(f, maxBytes+1))
	_ = f.Close()
	if rerr != nil {
		return nil, rerr
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w: object exceeds %d bytes", ErrInvalidObject, maxBytes)
	}
	if _, isNoop := cipher.(NoopCipher); !isNoop {
		return cipher.Decrypt(raw)
	}
	return raw, nil
}

// NodeReferencedObjectIDs returns node.ReferencedObjectIDs() with the vault's
// lock-free object reader attached to a shallow copy when node was unmarshaled
// externally (for example, a remote WebDAV envelope).
func (v *Vault) NodeReferencedObjectIDs(node *Node) []string {
	if node == nil {
		return nil
	}
	cp := *node
	if cp.objectReader == nil && v != nil {
		v.attachObjectReader(&cp)
	}
	return cp.ReferencedObjectIDs()
}

// NormalizeObjectSHA256 validates a canonical object digest and lowercases it.
func NormalizeObjectSHA256(id string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(id))
	if !objectSHA256Pattern.MatchString(normalized) {
		return "", fmt.Errorf("%w: malformed sha256 %q", ErrInvalidObject, id)
	}
	return normalized, nil
}

// StoreObject content-addresses image bytes by SHA-256, dedupes writes to
// objects/<sha[:2]>/<sha>.<ext>, and records the extension/media type mapping
// in the local index database.
func (v *Vault) StoreObject(ctx context.Context, filename, mediaTypeHint string, data []byte) (*ObjectRecord, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidObject)
	}
	if maxBytes := v.MaxObjectBytes(); int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidObject, len(data), maxBytes)
	}
	mediaType, ok := transfer.SniffImportImageMediaType(data, filename)
	if !ok || !transfer.SupportedImportImageMediaTypes[mediaType] {
		hint := strings.TrimSpace(mediaTypeHint)
		if hint != "" {
			return nil, fmt.Errorf("%w: unsupported or invalid image data (declared %q)", ErrInvalidObject, hint)
		}
		return nil, fmt.Errorf("%w: unsupported or invalid image data", ErrInvalidObject)
	}
	ext, ok := objectMediaTypeExtensions[mediaType]
	if !ok {
		return nil, fmt.Errorf("%w: unsupported media type %q", ErrInvalidObject, mediaType)
	}
	return v.commitObjectBytes(ctx, ext, mediaType, data)
}

// GetObjectRecord returns the local index mapping for a stored object. If the
// index row is missing but the content-addressed file exists, it is rebuilt
// from the on-disk extension.
func (v *Vault) GetObjectRecord(ctx context.Context, objectID string) (ObjectRecord, error) {
	sha, err := NormalizeObjectSHA256(objectID)
	if err != nil {
		return ObjectRecord{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lookupObjectRecordLocked(ctx, sha)
}

func (v *Vault) upsertObjectRecordLocked(ctx context.Context, rec ObjectRecord) error {
	return v.index.UpsertObject(ctx, rec)
}

func (v *Vault) lookupObjectRecordLocked(ctx context.Context, sha string) (ObjectRecord, error) {
	rec, found, err := v.index.GetObject(ctx, sha)
	if err != nil {
		return ObjectRecord{}, err
	}
	if found {
		return rec, nil
	}

	// Index rebuild fallback: locate objects/<sha[:2]>/<sha>.<ext> on disk.
	name, ext, fullPath, err := findObjectFileOnDisk(v.ObjectsDir(), sha)
	if err != nil {
		return ObjectRecord{}, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return ObjectRecord{}, fmt.Errorf("vault: stat object %s: %w", sha, err)
	}
	rec = ObjectRecord{
		SHA256:    sha,
		Extension: ext,
		MediaType: inferObjectMediaTypeOnDisk(ext, fullPath, v.Cipher()),
		ByteSize:  info.Size(),
		RelPath:   filepath.ToSlash(filepath.Join(ObjectsDirName, sha[:2], name)),
		CreatedAt: info.ModTime().UTC(),
	}
	if err := v.index.UpsertObject(ctx, rec); err != nil {
		return ObjectRecord{}, err
	}
	return rec, nil
}

// reconcileObjectsLocked refreshes index.db's objects table against disk while
// preserving existing rows whose RelPath still matches (so custom MIME types
// and CreatedAt timestamps survive healthy reopens). The caller must hold v.mu.
func (v *Vault) reconcileObjectsLocked(ctx context.Context) error {
	existing, err := v.index.ListObjects(ctx)
	if err != nil {
		return err
	}
	existingBySHA := make(map[string]ObjectRecord, len(existing))
	for _, rec := range existing {
		existingBySHA[rec.SHA256] = rec
	}

	seen := make(map[string]bool, len(existing))
	var toUpsert []ObjectRecord
	walkErr := filepath.WalkDir(v.ObjectsDir(), func(path string, d os.DirEntry, werr error) error {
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
		sha, ok := objectSHAFromFilename(name)
		if !ok {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != sha[:2] {
			return nil
		}
		ext := strings.ToLower(strings.TrimPrefix(name, sha+"."))
		if !safeObjectExtensionPattern.MatchString(ext) {
			return nil
		}
		relPath := filepath.ToSlash(filepath.Join(ObjectsDirName, sha[:2], name))
		seen[sha] = true
		if prev, found := existingBySHA[sha]; found && prev.RelPath == relPath {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		toUpsert = append(toUpsert, ObjectRecord{
			SHA256:    sha,
			Extension: ext,
			MediaType: inferObjectMediaTypeOnDisk(ext, path, v.Cipher()),
			ByteSize:  info.Size(),
			RelPath:   relPath,
			CreatedAt: info.ModTime().UTC(),
		})
		return nil
	})
	if walkErr != nil {
		return fmt.Errorf("vault: reconcile objects: %w", walkErr)
	}
	sort.Slice(toUpsert, func(i, j int) bool { return toUpsert[i].SHA256 < toUpsert[j].SHA256 })
	for _, rec := range toUpsert {
		if err := v.index.UpsertObject(ctx, rec); err != nil {
			return err
		}
	}
	for sha := range existingBySHA {
		if !seen[sha] {
			if err := v.index.DeleteObject(ctx, sha); err != nil {
				return err
			}
		}
	}
	return nil
}

// OpenObject opens a stored object for streaming (used by the mygo:// protocol).
func (v *Vault) OpenObject(ctx context.Context, objectID string) (*ObjectFile, error) {
	sha, err := NormalizeObjectSHA256(objectID)
	if err != nil {
		return nil, err
	}
	rec, err := v.GetObjectRecord(ctx, sha)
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
			return nil, fmt.Errorf("vault: read object %s: %w", sha, err)
		}
		plaintext, err := v.decryptBlob(raw)
		if err != nil {
			return nil, fmt.Errorf("vault: decrypt object %s: %w", sha, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("vault: stat object %s: %w", sha, err)
		}
		return &ObjectFile{Record: rec, Data: plaintext, ModTime: info.ModTime()}, nil
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("vault: open object %s: %w", sha, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("vault: stat object %s: %w", sha, err)
	}
	return &ObjectFile{Record: rec, File: file, ModTime: info.ModTime()}, nil
}

func (s *IndexDB) UpsertObject(ctx context.Context, rec ObjectRecord) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO objects (sha256, extension, media_type, byte_size, rel_path, created_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(sha256) DO UPDATE SET
	extension = excluded.extension,
	media_type = excluded.media_type,
	byte_size = excluded.byte_size,
	rel_path = excluded.rel_path,
	created_at = excluded.created_at
`, rec.SHA256, rec.Extension, rec.MediaType, rec.ByteSize, rec.RelPath, rec.CreatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("vault: upsert object %q: %w", rec.SHA256, err)
	}
	return nil
}

func (s *IndexDB) GetObject(ctx context.Context, sha string) (ObjectRecord, bool, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT sha256, extension, media_type, byte_size, rel_path, created_at
FROM objects WHERE sha256 = ?`, sha)
	var (
		rec       ObjectRecord
		createdAt string
	)
	err := row.Scan(&rec.SHA256, &rec.Extension, &rec.MediaType, &rec.ByteSize, &rec.RelPath, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ObjectRecord{}, false, nil
	}
	if err != nil {
		return ObjectRecord{}, false, fmt.Errorf("vault: get object %q: %w", sha, err)
	}
	parsed, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return ObjectRecord{}, false, fmt.Errorf("vault: parse object created_at %q: %w", createdAt, err)
	}
	rec.CreatedAt = parsed
	return rec, true, nil
}

// DeleteObject removes the local index row for one object SHA-256.
func (s *IndexDB) DeleteObject(ctx context.Context, sha string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM objects WHERE sha256 = ?`, sha); err != nil {
		return fmt.Errorf("vault: delete object %q: %w", sha, err)
	}
	return nil
}

// ListObjects returns all indexed object records ordered by SHA-256.
func (s *IndexDB) ListObjects(ctx context.Context) ([]ObjectRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT sha256, extension, media_type, byte_size, rel_path, created_at
FROM objects ORDER BY sha256`)
	if err != nil {
		return nil, fmt.Errorf("vault: list objects: %w", err)
	}
	defer rows.Close()
	var out []ObjectRecord
	for rows.Next() {
		var (
			rec       ObjectRecord
			createdAt string
		)
		if err := rows.Scan(&rec.SHA256, &rec.Extension, &rec.MediaType, &rec.ByteSize, &rec.RelPath, &createdAt); err != nil {
			return nil, fmt.Errorf("vault: scan object: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339Nano, createdAt)
		if err != nil {
			return nil, fmt.Errorf("vault: parse object created_at %q: %w", createdAt, err)
		}
		rec.CreatedAt = parsed
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate objects: %w", err)
	}
	return out, nil
}

// StoreBlobObject content-addresses arbitrary object bytes with any safe
// extension (^[a-z0-9]{1,12}$) and normalized MIME type.
func (v *Vault) StoreBlobObject(ctx context.Context, filename, mediaTypeHint string, data []byte) (*ObjectRecord, error) {
	return v.StoreBlobObjectFromReader(ctx, filename, mediaTypeHint, bytes.NewReader(data))
}

// StoreBlobObjectFromReader streams arbitrary object bytes from r into a temp
// file while computing SHA-256, then atomically renames into objects/ and
// records metadata in index.db. For NoopCipher this runs in O(1) heap memory.
func (v *Vault) StoreBlobObjectFromReader(ctx context.Context, filename, mediaTypeHint string, r io.Reader) (*ObjectRecord, error) {
	return v.storeObjectFromReader(ctx, r, func(sniff []byte) (string, string, error) {
		ext, mediaType := resolveBlobObjectMeta(filename, mediaTypeHint, sniff)
		return ext, mediaType, nil
	})
}

const streamChunkSize = 32 * 1024

func (v *Vault) storeObjectFromReader(
	ctx context.Context,
	r io.Reader,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*ObjectRecord, error) {
	return v.storeObjectFromReaderExpected(ctx, r, "", resolveMeta)
}

func (v *Vault) storeObjectFromReaderExpected(
	ctx context.Context,
	r io.Reader,
	expectedSHA string,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*ObjectRecord, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidObject)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	maxBytes := v.MaxObjectBytes()
	if _, isNoop := v.Cipher().(NoopCipher); isNoop {
		return v.storeObjectStreamingNoop(ctx, r, maxBytes, expectedSHA, resolveMeta)
	}
	// Future chunked streaming BlobCipher seam: currently non-Noop ciphers
	// encrypt whole blobs in memory before atomic write.
	return v.storeObjectStreamingCipher(ctx, r, maxBytes, expectedSHA, resolveMeta)
}

func streamReadBounded(ctx context.Context, r io.Reader, maxBytes int64, onChunk func([]byte) error) (int64, []byte, error) {
	var sniff [512]byte
	sniffLen := 0
	buf := make([]byte, streamChunkSize)
	var total int64

	for {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			total += int64(n)
			if total > maxBytes {
				return 0, nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidObject, total, maxBytes)
			}
			if sniffLen < len(sniff) {
				sniffLen += copy(sniff[sniffLen:], chunk)
			}
			if err := onChunk(chunk); err != nil {
				return 0, nil, err
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return 0, nil, rerr
		}
	}
	if total == 0 {
		return 0, nil, fmt.Errorf("%w: empty data", ErrInvalidObject)
	}
	return total, sniff[:sniffLen], nil
}

func (v *Vault) storeObjectStreamingNoop(
	ctx context.Context,
	r io.Reader,
	maxBytes int64,
	expectedSHA string,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*ObjectRecord, error) {
	tmpDir := v.tempDir()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("vault: create tmp dir: %w", err)
	}
	tmp, err := os.CreateTemp(tmpDir, "object-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("vault: create object temp file: %w", err)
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
	total, sniff, err := streamReadBounded(ctx, r, maxBytes, func(chunk []byte) error {
		if _, werr := hasher.Write(chunk); werr != nil {
			return werr
		}
		if _, werr := tmp.Write(chunk); werr != nil {
			return fmt.Errorf("vault: write object temp file: %w", werr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("vault: sync object temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		closed = true
		return nil, fmt.Errorf("vault: close object temp file: %w", err)
	}
	closed = true

	ext, mediaType, err := resolveMeta(sniff)
	if err != nil {
		return nil, err
	}
	sha := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && sha != expectedSHA {
		return nil, fmt.Errorf("%w: expected %s, got %s", ErrObjectChecksumMismatch, expectedSHA, sha)
	}
	relPath := filepath.ToSlash(filepath.Join(ObjectsDirName, sha[:2], sha+"."+ext))
	target := filepath.Join(v.ObjectsDir(), sha[:2], sha+"."+ext)

	v.mu.Lock()
	defer v.mu.Unlock()

	deduped := false
	if _, err := os.Stat(target); err == nil {
		deduped = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: stat object %s: %w", sha, err)
	} else {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fmt.Errorf("vault: create object dir %s: %w", sha[:2], err)
		}
		if err := os.Rename(tmpName, target); err != nil {
			return nil, fmt.Errorf("vault: rename object %s: %w", sha, err)
		}
		renamed = true
	}
	return v.recordObjectLocked(ctx, sha, ext, mediaType, total, relPath, deduped)
}

func (v *Vault) storeObjectStreamingCipher(
	ctx context.Context,
	r io.Reader,
	maxBytes int64,
	expectedSHA string,
	resolveMeta func(sniff []byte) (ext, mediaType string, err error),
) (*ObjectRecord, error) {
	var data bytes.Buffer
	_, sniff, err := streamReadBounded(ctx, r, maxBytes, func(chunk []byte) error {
		_, _ = data.Write(chunk)
		return nil
	})
	if err != nil {
		return nil, err
	}
	ext, mediaType, err := resolveMeta(sniff)
	if err != nil {
		return nil, err
	}
	if expectedSHA != "" {
		if got := SumSHA256Hex(data.Bytes()); got != expectedSHA {
			return nil, fmt.Errorf("%w: expected %s, got %s", ErrObjectChecksumMismatch, expectedSHA, got)
		}
	}
	return v.commitObjectBytes(ctx, ext, mediaType, data.Bytes())
}

func (v *Vault) recordObjectLocked(ctx context.Context, sha, ext, mediaType string, byteSize int64, relPath string, deduped bool) (*ObjectRecord, error) {
	now := v.now().UTC()
	rec := ObjectRecord{
		SHA256:    sha,
		Extension: ext,
		MediaType: mediaType,
		ByteSize:  byteSize,
		RelPath:   relPath,
		CreatedAt: now,
		Deduped:   deduped,
	}
	if existing, found, err := v.index.GetObject(ctx, sha); err != nil {
		return nil, err
	} else if found {
		rec.Deduped = true
		rec.CreatedAt = existing.CreatedAt
	}
	if err := v.upsertObjectRecordLocked(ctx, rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// StoreImportedObject content-addresses any imported object. Supported images use
// the strict image validation path of StoreObject; non-image objects delegate to
// StoreBlobObject.
func (v *Vault) StoreImportedObject(ctx context.Context, filename, mediaTypeHint string, data []byte) (*ObjectRecord, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidObject)
	}
	if maxBytes := v.MaxObjectBytes(); int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidObject, len(data), maxBytes)
	}
	if mediaType, ok := transfer.SniffImportImageMediaType(data, filename); ok && transfer.SupportedImportImageMediaTypes[mediaType] {
		return v.StoreObject(ctx, filename, mediaTypeHint, data)
	}
	return v.StoreBlobObject(ctx, filename, mediaTypeHint, data)
}

func (v *Vault) commitObjectBytes(ctx context.Context, ext, mediaType string, data []byte) (*ObjectRecord, error) {
	sha := SumSHA256Hex(data)
	relPath := filepath.ToSlash(filepath.Join(ObjectsDirName, sha[:2], sha+"."+ext))
	target := filepath.Join(v.ObjectsDir(), sha[:2], sha+"."+ext)

	v.mu.Lock()
	defer v.mu.Unlock()

	deduped := false
	if _, err := os.Stat(target); err == nil {
		deduped = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: stat object %s: %w", sha, err)
	} else {
		sealed, err := v.encryptBlob(data)
		if err != nil {
			return nil, fmt.Errorf("vault: encrypt object %s: %w", sha, err)
		}
		if err := writeFileAtomic(v.tempDir(), target, sealed); err != nil {
			return nil, fmt.Errorf("vault: write object %s: %w", sha, err)
		}
	}
	return v.recordObjectLocked(ctx, sha, ext, mediaType, int64(len(data)), relPath, deduped)
}

// ReadObjectBytes reads a stored object's index record and full payload, enforcing
// the vault's configured MaxObjectBytes before buffering the entire file.
func (v *Vault) ReadObjectBytes(ctx context.Context, objectID string) (*ObjectRecord, []byte, error) {
	of, err := v.OpenObject(ctx, objectID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = of.Close() }()
	maxBytes := v.MaxObjectBytes()
	var data []byte
	if of.Data != nil {
		if int64(len(of.Data)) > maxBytes {
			return nil, nil, fmt.Errorf("%w: object exceeds %d bytes", ErrInvalidObject, maxBytes)
		}
		data = append([]byte(nil), of.Data...)
	} else {
		if of.File == nil {
			return nil, nil, errors.New("vault: object file has no data")
		}
		if _, err := of.File.Seek(0, io.SeekStart); err != nil {
			return nil, nil, fmt.Errorf("vault: seek object %s: %w", objectID, err)
		}
		data, err = io.ReadAll(io.LimitReader(of.File, maxBytes+1))
		if err != nil {
			return nil, nil, fmt.Errorf("vault: read object %s: %w", objectID, err)
		}
		if int64(len(data)) > maxBytes {
			return nil, nil, fmt.Errorf("%w: object exceeds %d bytes", ErrInvalidObject, maxBytes)
		}
	}
	rec := of.Record
	return &rec, data, nil
}

// RemoveObject physically deletes every local file for sha under objects/<sha[:2]>/
// and removes its index row. It returns whether at least one file existed.
func (v *Vault) RemoveObject(ctx context.Context, objectID string) (bool, error) {
	sha, err := NormalizeObjectSHA256(objectID)
	if err != nil {
		return false, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	dir := filepath.Join(v.ObjectsDir(), sha[:2])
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
				return removed, fmt.Errorf("vault: remove object %s: %w", sha, rmErr)
			}
			removed = true
		}
		// Best-effort cleanup of the now-empty prefix directory.
		if remaining, rerr := os.ReadDir(dir); rerr == nil && len(remaining) == 0 {
			_ = os.Remove(dir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("vault: read object dir %s: %w", sha, err)
	}
	if err := v.index.DeleteObject(ctx, sha); err != nil {
		return removed, err
	}
	return removed, nil
}
