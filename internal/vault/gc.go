package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

// LocalAssetSnapshot describes one local asset file discovered by ScanAssetReferences.
type LocalAssetSnapshot struct {
	SHA256    string
	Extension string
	RelPath   string
	// CreatedAt comes from the local asset index (or file mtime fallback).
	CreatedAt time.Time
}

// AssetReferenceScan is the local full-vault reference snapshot used by manual
// asset GC. Unsafe=true means at least one proposal/conflict file could not be
// verified, so callers must not delete any unreferenced asset.
type AssetReferenceScan struct {
	Referenced   map[string]bool
	Local        []LocalAssetSnapshot
	Unsafe       bool
	Warnings     []string
	SafetyWindow time.Duration
}

var assetHexTokenPattern = regexp.MustCompile(`(?i)[0-9a-f]{64}`)

// ScanAssetReferences scans all non-deleted and soft-deleted documents, all
// staged conflict copies under .vault/conflicts and all pending proposal files
// under .vault/proposals for asset references. It also enumerates local asset
// files on disk. The scan is conservative: unknown/unparseable proposal or
// conflict files mark Unsafe and prevent deletion.
func (v *Vault) ScanAssetReferences(ctx context.Context) (AssetReferenceScan, error) {
	scan := AssetReferenceScan{
		Referenced:   make(map[string]bool),
		SafetyWindow: v.AssetGCSafetyWindow(),
	}
	_ = ctx
	v.mu.RLock()
	defer v.mu.RUnlock()

	// 1. Every node envelope on disk, including soft-deleted nodes.
	all, err := v.loadAllNodesLocked()
	if err != nil {
		return scan, err
	}
	for _, n := range all {
		if n == nil {
			continue
		}
		// Unified reference contract: KDoc body, Blob, previews, annotations
		// sidecar, embedded drawings, and native Markdown asset links.
		for _, assetID := range n.ReferencedAssetIDs() {
			if sha, nerr := NormalizeAssetSHA256(assetID); nerr == nil {
				scan.Referenced[sha] = true
			}
		}
	}

	// 2. Staged remote conflict copies.
	conflictDir := filepath.Join(v.RuntimeDir(), "conflicts")
	if err := v.scanReferenceDirLocked(conflictDir, "conflict", &scan); err != nil {
		return scan, err
	}

	// 3. Pending proposal files (ticket 08 contract; scan recursively and be safe).
	proposalDir := filepath.Join(v.RuntimeDir(), "proposals")
	if err := v.scanReferenceDirLocked(proposalDir, "proposal", &scan); err != nil {
		return scan, err
	}

	// 4. Local asset index + actual files on disk.
	records, err := v.index.ListAssets(ctx)
	if err != nil {
		return scan, err
	}
	bySHA := make(map[string]AssetRecord, len(records))
	for _, rec := range records {
		bySHA[rec.SHA256] = rec
	}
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
		sha, ok := assetSHAFromFilename(d.Name())
		if !ok {
			return nil
		}
		rel, rerr := filepath.Rel(v.AssetsDir(), path)
		if rerr != nil {
			return rerr
		}
		dirName := filepath.Base(filepath.Dir(path))
		if dirName != sha[:2] {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		created := info.ModTime().UTC()
		ext := strings.TrimPrefix(d.Name(), sha+".")
		if rec, found := bySHA[sha]; found {
			if !rec.CreatedAt.IsZero() {
				created = rec.CreatedAt.UTC()
			}
			if rec.Extension != "" {
				ext = rec.Extension
			}
		}
		scan.Local = append(scan.Local, LocalAssetSnapshot{
			SHA256:    sha,
			Extension: ext,
			RelPath:   filepath.ToSlash(filepath.Join(AssetsDirName, filepath.ToSlash(rel))),
			CreatedAt: created,
		})
		return nil
	})
	if walkErr != nil {
		return scan, fmt.Errorf("vault: scan local assets: %w", walkErr)
	}
	sort.Slice(scan.Local, func(i, j int) bool { return scan.Local[i].SHA256 < scan.Local[j].SHA256 })
	if len(scan.Warnings) > 0 {
		sort.Strings(scan.Warnings)
	}
	return scan, nil
}

func assetSHAFromFilename(name string) (string, bool) {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 || idx == len(name)-1 {
		return "", false
	}
	sha := strings.ToLower(name[:idx])
	if _, err := NormalizeAssetSHA256(sha); err != nil {
		return "", false
	}
	return sha, true
}

func (v *Vault) scanReferenceDirLocked(dir, label string, scan *AssetReferenceScan) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("vault: scan %s dir: %w", label, err)
	}
	for _, entry := range entries {
		full := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if err := v.scanReferenceDirRecursiveLocked(full, label, entry.Name(), scan); err != nil {
				return err
			}
			continue
		}
		if err := v.scanReferenceFileLocked(full, label, entry.Name(), scan); err != nil {
			return err
		}
	}
	return nil
}

func (v *Vault) scanReferenceDirRecursiveLocked(dir, label, prefix string, scan *AssetReferenceScan) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		full := filepath.Join(dir, entry.Name())
		name := filepath.ToSlash(filepath.Join(prefix, entry.Name()))
		if entry.IsDir() {
			if err := v.scanReferenceDirRecursiveLocked(full, label, name, scan); err != nil {
				return err
			}
			continue
		}
		if err := v.scanReferenceFileLocked(full, label, name, scan); err != nil {
			return err
		}
	}
	return nil
}

func (v *Vault) scanReferenceFileLocked(full, label, name string, scan *AssetReferenceScan) error {
	raw, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("vault: read %s file %s: %w", label, name, err)
	}
	if len(raw) == 0 {
		return nil
	}
	plain := raw
	if dec, derr := v.decryptBlob(raw); derr == nil {
		plain = dec
	}
	var parsed any
	if err := json.Unmarshal(plain, &parsed); err != nil {
		// Safety-first: unparseable pending proposal/conflict content cannot be
		// verified; still collect any obvious hex tokens and block deletion.
		scan.Unsafe = true
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("unverified %s file %s", label, name))
		collectAssetTokensFromText(string(plain), scan.Referenced)
		return nil
	}
	collectAssetIDsFromJSON(parsed, scan.Referenced)
	return nil
}

func collectAssetIDsFromJSON(value any, out map[string]bool) {
	switch t := value.(type) {
	case map[string]any:
		if schema, _ := t["schema"].(string); schema == "kdoc" {
			// Best-effort structured inspection; recursive scan below covers the rest.
			kdoc.NormalizeArrays(t)
			for _, assetID := range kdoc.ExtractIndex(t).AssetIDs {
				if sha, err := NormalizeAssetSHA256(assetID); err == nil {
					out[sha] = true
				}
			}
		}
		for _, v := range t {
			collectAssetIDsFromJSON(v, out)
		}
	case []any:
		for _, v := range t {
			collectAssetIDsFromJSON(v, out)
		}
	case string:
		collectAssetTokensFromText(t, out)
	}
}

func collectAssetTokensFromText(text string, out map[string]bool) {
	for _, match := range assetHexTokenPattern.FindAllString(text, -1) {
		if sha, err := NormalizeAssetSHA256(match); err == nil {
			out[sha] = true
		}
	}
}
