package sitepublish

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrNonEmptyTargetDir is returned when attempting to publish into a non-empty
// directory that does not contain a Guta site manifest and Force is false.
var ErrNonEmptyTargetDir = errors.New("sitepublish: target directory is not empty and has no guta site manifest")

// WriteOptions controls safe static site output writing.
type WriteOptions struct {
	Force       bool
	VaultID     string
	GeneratedAt time.Time
}

// WriteResult summarizes files written and stale managed files removed.
type WriteResult struct {
	Manifest     Manifest
	WrittenFiles []string
	RemovedFiles []string
	TotalBytes   int64
}

// SiteWriter writes static site artifacts into a target directory and commits
// an updated .guta-site-manifest.json plus .nojekyll with safe cleanup of stale
// Guta-managed files.
type SiteWriter struct {
	dir        string
	opts       WriteOptions
	prev       *Manifest
	written    map[string]int64
	totalBytes int64
	committed  bool
}

// ReadManifest reads <dir>/.guta-site-manifest.json.
// Returns (nil, nil) if the manifest file does not exist.
func ReadManifest(dir string) (*Manifest, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("sitepublish: empty output directory")
	}
	manifestPath := filepath.Join(dir, ManifestFilename)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("sitepublish: read manifest %q: %w", manifestPath, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("sitepublish: parse manifest %q: %w", manifestPath, err)
	}
	if m.SchemaVersion <= 0 {
		return nil, fmt.Errorf("sitepublish: invalid manifest schema_version %d in %q", m.SchemaVersion, manifestPath)
	}
	return &m, nil
}

// ValidateTargetDir checks whether dir is safe to publish into without modifying
// the filesystem. It returns the previous manifest when one exists.
func ValidateTargetDir(dir string, force bool) (*Manifest, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("sitepublish: empty output directory")
	}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("sitepublish: stat target dir %q: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("sitepublish: target path %q is not a directory", dir)
	}

	prev, err := ReadManifest(dir)
	if err != nil {
		return nil, err
	}
	if prev != nil {
		return prev, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sitepublish: read target dir %q: %w", dir, err)
	}
	if len(entries) > 0 && !force {
		return nil, fmt.Errorf("%w: %s", ErrNonEmptyTargetDir, dir)
	}
	return nil, nil
}

// OpenSiteWriter validates the target directory and returns a writer ready to
// emit static site files. For unmanaged non-empty directories with Force=false,
// it fails immediately with ErrNonEmptyTargetDir without modifying disk state.
func OpenSiteWriter(dir string, opts WriteOptions) (*SiteWriter, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("sitepublish: empty output directory")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("sitepublish: resolve target dir %q: %w", dir, err)
	}
	prev, err := ValidateTargetDir(absDir, opts.Force)
	if err != nil {
		return nil, err
	}
	if opts.GeneratedAt.IsZero() {
		opts.GeneratedAt = time.Now().UTC()
	}
	return &SiteWriter{
		dir:     absDir,
		opts:    opts,
		prev:    prev,
		written: make(map[string]int64),
	}, nil
}

// WriteFile atomically writes data to relPath inside the output directory.
func (w *SiteWriter) WriteFile(relPath string, data []byte) error {
	if w.committed {
		return errors.New("sitepublish: writer already committed")
	}
	norm, err := normalizeOutputRelPath(relPath)
	if err != nil {
		return err
	}
	target := filepath.Join(w.dir, filepath.FromSlash(norm))
	if err := writeFileAtomic(target, ".guta-site-*.tmp", data, 0o755, 0o644); err != nil {
		return err
	}
	w.recordWritten(norm, int64(len(data)))
	return nil
}

// WriteStream atomically streams reader contents to relPath inside the output directory.
func (w *SiteWriter) WriteStream(relPath string, r io.Reader) error {
	if w.committed {
		return errors.New("sitepublish: writer already committed")
	}
	if r == nil {
		return errors.New("sitepublish: nil stream reader")
	}
	norm, err := normalizeOutputRelPath(relPath)
	if err != nil {
		return err
	}
	target := filepath.Join(w.dir, filepath.FromSlash(norm))
	n, err := writeStreamAtomic(target, ".guta-site-*.tmp", r, 0o755, 0o644)
	if err != nil {
		return err
	}
	w.recordWritten(norm, n)
	return nil
}

// Commit ensures .nojekyll exists, writes .guta-site-manifest.json, and deletes
// stale files recorded in the previous manifest (plus any directories that become
// empty as a result). Non-manifest user files are never removed.
func (w *SiteWriter) Commit() (WriteResult, error) {
	if w.committed {
		return WriteResult{}, errors.New("sitepublish: writer already committed")
	}
	if _, ok := w.written[NoJekyllFilename]; !ok {
		if err := w.WriteFile(NoJekyllFilename, nil); err != nil {
			return WriteResult{}, err
		}
	}

	writtenList := make([]string, 0, len(w.written))
	for rel := range w.written {
		writtenList = append(writtenList, rel)
	}
	slices.Sort(writtenList)

	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion,
		GeneratedAt:   w.opts.GeneratedAt.UTC(),
		VaultID:       w.opts.VaultID,
		Files:         writtenList,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return WriteResult{}, fmt.Errorf("sitepublish: encode manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	manifestPath := filepath.Join(w.dir, ManifestFilename)
	if err := writeFileAtomic(manifestPath, ".guta-manifest-*.tmp", manifestBytes, 0o755, 0o644); err != nil {
		return WriteResult{}, err
	}

	var removed []string
	if w.prev != nil {
		newSet := make(map[string]struct{}, len(writtenList))
		for _, rel := range writtenList {
			newSet[rel] = struct{}{}
		}
		var stale []string
		seenStale := make(map[string]struct{})
		for _, oldRel := range w.prev.Files {
			norm, err := normalizeOutputRelPath(oldRel)
			if err != nil || isProtectedUserPath(norm) {
				continue
			}
			if _, stillPresent := newSet[norm]; stillPresent {
				continue
			}
			if _, dup := seenStale[norm]; dup {
				continue
			}
			seenStale[norm] = struct{}{}
			stale = append(stale, norm)
		}
		slices.Sort(stale)

		for _, rel := range stale {
			target := filepath.Join(w.dir, filepath.FromSlash(rel))
			if err := os.Remove(target); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return WriteResult{}, fmt.Errorf("sitepublish: remove stale file %q: %w", rel, err)
			}
			removed = append(removed, rel)
			removeEmptyParents(filepath.Dir(target), w.dir)
		}
	}

	w.committed = true
	return WriteResult{
		Manifest:     manifest,
		WrittenFiles: writtenList,
		RemovedFiles: removed,
		TotalBytes:   w.totalBytes,
	}, nil
}

// WriteSiteFiles is a convenience helper that opens a SiteWriter, writes all
// files in deterministic sorted order, and commits the manifest.
func WriteSiteFiles(dir string, files map[string][]byte, opts WriteOptions) (WriteResult, error) {
	w, err := OpenSiteWriter(dir, opts)
	if err != nil {
		return WriteResult{}, err
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if err := w.WriteFile(k, files[k]); err != nil {
			return WriteResult{}, err
		}
	}
	return w.Commit()
}

func (w *SiteWriter) recordWritten(rel string, size int64) {
	if prev, ok := w.written[rel]; ok {
		w.totalBytes -= prev
	}
	w.written[rel] = size
	w.totalBytes += size
}

func normalizeOutputRelPath(rel string) (string, error) {
	raw := strings.TrimSpace(rel)
	if raw == "" {
		return "", errors.New("sitepublish: empty output relative path")
	}
	// Reject Windows or POSIX absolute paths and backslashes converted cleanly.
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) || filepath.IsAbs(raw) {
		return "", fmt.Errorf("sitepublish: output path must be relative: %q", rel)
	}
	slashed := strings.ReplaceAll(raw, `\`, "/")
	cleaned := path.Clean(slashed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("sitepublish: output path escapes target directory: %q", rel)
	}
	if cleaned == ManifestFilename {
		return "", fmt.Errorf("sitepublish: %s is managed internally and cannot be overwritten directly", ManifestFilename)
	}
	return cleaned, nil
}

func isProtectedUserPath(norm string) bool {
	if norm == ManifestFilename {
		return true
	}
	if norm == ".git" || strings.HasPrefix(norm, ".git/") {
		return true
	}
	return false
}

func removeEmptyParents(dir, stopRoot string) {
	stopClean := filepath.Clean(stopRoot)
	cur := filepath.Clean(dir)
	for cur != stopClean && strings.HasPrefix(cur, stopClean+string(os.PathSeparator)) {
		if isProtectedUserPath(filepath.ToSlash(strings.TrimPrefix(cur, stopClean+string(os.PathSeparator)))) {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cur); err != nil {
			return
		}
		cur = filepath.Dir(cur)
	}
}

func writeFileAtomic(target, tmpPattern string, data []byte, dirPerm, filePerm os.FileMode) error {
	_, err := writeStreamAtomic(target, tmpPattern, bytes.NewReader(data), dirPerm, filePerm)
	return err
}

func writeStreamAtomic(target, tmpPattern string, r io.Reader, dirPerm, filePerm os.FileMode) (int64, error) {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return 0, fmt.Errorf("sitepublish: create dir %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, tmpPattern)
	if err != nil {
		return 0, fmt.Errorf("sitepublish: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(filePerm); err != nil {
		_ = tmp.Close()
		cleanup()
		return 0, fmt.Errorf("sitepublish: chmod temp file: %w", err)
	}
	n, err := io.Copy(tmp, r)
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return 0, fmt.Errorf("sitepublish: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return 0, fmt.Errorf("sitepublish: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return 0, fmt.Errorf("sitepublish: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		cleanup()
		return 0, fmt.Errorf("sitepublish: replace file %q: %w", target, err)
	}
	return n, nil
}
