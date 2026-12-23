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
)

// LocalObjectSnapshot describes one local object file discovered by ScanObjectReferences.
type LocalObjectSnapshot struct {
	SHA256    string
	Extension string
	RelPath   string
	// CreatedAt comes from the local object index (or file mtime fallback).
	CreatedAt time.Time
}

// ObjectReferenceScan is the local full-vault reference snapshot used by manual
// object GC. Unsafe=true means at least one proposal/conflict file could not be
// verified, so callers must not delete any unreferenced object.
type ObjectReferenceScan struct {
	Referenced   map[string]bool
	Local        []LocalObjectSnapshot
	Unsafe       bool
	Warnings     []string
	SafetyWindow time.Duration
}

var objectHexTokenPattern = regexp.MustCompile(`(?i)[0-9a-f]{64}`)

// ScanObjectReferences scans all non-deleted and soft-deleted documents, all
// staged conflict copies under .vault/conflicts and all pending proposal files
// under .vault/proposals for object references. It also enumerates local object
// files on disk. The scan is conservative: unknown/unparseable proposal or
// conflict files mark Unsafe and prevent deletion.
func (v *Vault) ScanObjectReferences(ctx context.Context) (ObjectReferenceScan, error) {
	scan := ObjectReferenceScan{
		Referenced:   make(map[string]bool),
		SafetyWindow: v.ObjectGCSafetyWindow(),
	}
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
		// Unified reference contract: payload, sidecars, and inline references
		// scanned by the registered DocTypeAdapter.
		for _, objectID := range n.ReferencedObjectIDs() {
			if sha, nerr := NormalizeObjectSHA256(objectID); nerr == nil {
				scan.Referenced[sha] = true
			}
		}
		// Conservative GC safety rule: if any active or trashed document node's
		// adapter declares HasInlineObjectRefs == true and its payload object is
		// missing locally or unreadable, mark Unsafe so nothing is deleted.
		v.scanNodeInlineRefsLocked(n, "", &scan)
	}

	// 2. Staged remote conflict copies.
	conflictDir := filepath.Join(v.RuntimeDir(), "conflicts")
	if err := v.scanReferenceDirLocked(conflictDir, "conflict", &scan); err != nil {
		return scan, err
	}

	// 3. Pending proposal files (scan recursively and be safe).
	proposalDir := filepath.Join(v.RuntimeDir(), "proposals")
	if err := v.scanReferenceDirLocked(proposalDir, "proposal", &scan); err != nil {
		return scan, err
	}

	// 4. Local object index + actual files on disk.
	records, err := v.index.ListObjects(ctx)
	if err != nil {
		return scan, err
	}
	bySHA := make(map[string]ObjectRecord, len(records))
	for _, rec := range records {
		bySHA[rec.SHA256] = rec
	}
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
		sha, ok := objectSHAFromFilename(d.Name())
		if !ok {
			return nil
		}
		rel, rerr := filepath.Rel(v.ObjectsDir(), path)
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
		scan.Local = append(scan.Local, LocalObjectSnapshot{
			SHA256:    sha,
			Extension: ext,
			RelPath:   filepath.ToSlash(filepath.Join(ObjectsDirName, filepath.ToSlash(rel))),
			CreatedAt: created,
		})
		return nil
	})
	if walkErr != nil {
		return scan, fmt.Errorf("vault: scan local objects: %w", walkErr)
	}
	sort.Slice(scan.Local, func(i, j int) bool { return scan.Local[i].SHA256 < scan.Local[j].SHA256 })
	if len(scan.Warnings) > 0 {
		sort.Strings(scan.Warnings)
	}
	return scan, nil
}

func objectSHAFromFilename(name string) (string, bool) {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 || idx == len(name)-1 {
		return "", false
	}
	sha := strings.ToLower(name[:idx])
	if _, err := NormalizeObjectSHA256(sha); err != nil {
		return "", false
	}
	return sha, true
}

func (v *Vault) scanReferenceDirLocked(dir, label string, scan *ObjectReferenceScan) error {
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

func (v *Vault) scanReferenceDirRecursiveLocked(dir, label, prefix string, scan *ObjectReferenceScan) error {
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

func (v *Vault) scanReferenceFileLocked(full, label, name string, scan *ObjectReferenceScan) error {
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
		collectObjectTokensFromText(string(plain), scan.Referenced)
		return nil
	}
	v.collectObjectIDsFromJSON(parsed, scan.Referenced)
	if label == "conflict" {
		var staged Node
		if uerr := json.Unmarshal(plain, &staged); uerr == nil && staged.ID != "" && staged.Kind == NodeKindDocument {
			for _, objectID := range staged.ReferencedObjectIDs() {
				if sha, nerr := NormalizeObjectSHA256(objectID); nerr == nil {
					scan.Referenced[sha] = true
				}
			}
			v.scanNodeInlineRefsLocked(&staged, fmt.Sprintf("conflict %s ", name), scan)
		}
	}
	return nil
}

func (v *Vault) scanNodeInlineRefsLocked(n *Node, prefix string, scan *ObjectReferenceScan) {
	if n == nil || n.Kind != NodeKindDocument || !v.docTypeHasInlineObjectRefs(n.EffectiveDocType()) {
		return
	}
	if n.Payload == nil {
		scan.Unsafe = true
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("%smissing payload reference for %s node %s", prefix, n.EffectiveDocType(), n.ID))
		return
	}
	sha, nerr := NormalizeObjectSHA256(n.Payload.ObjectID)
	if nerr != nil {
		scan.Unsafe = true
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("%sinvalid payload object id for %s node %s: %v", prefix, n.EffectiveDocType(), n.ID, nerr))
		return
	}
	raw, rerr := readObjectBytesDirect(v.ObjectsDir(), v.Cipher(), v.MaxObjectBytes(), sha)
	if rerr != nil {
		scan.Unsafe = true
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("%sunreadable payload %s for %s node %s: %v", prefix, sha, n.EffectiveDocType(), n.ID, rerr))
		return
	}
	scannedIDs, hasScanner, serr := v.scanInlineObjectIDs(n.EffectiveDocType(), raw)
	if !hasScanner {
		scan.Unsafe = true
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("%smissing inline object scanner for %s node %s", prefix, n.EffectiveDocType(), n.ID))
		return
	}
	if serr != nil {
		scan.Unsafe = true
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("%scorrupt payload %s for %s node %s: %v", prefix, sha, n.EffectiveDocType(), n.ID, serr))
		collectObjectTokensFromText(string(raw), scan.Referenced)
		return
	}
	for _, refID := range scannedIDs {
		if refSHA, herr := NormalizeObjectSHA256(refID); herr == nil {
			scan.Referenced[refSHA] = true
		}
	}
}

func (v *Vault) collectObjectIDsFromJSON(value any, out map[string]bool) {
	switch t := value.(type) {
	case map[string]any:
		if schema, _ := t["schema"].(string); schema != "" && v.docTypeHasInlineObjectRefs(DocType(schema)) {
			if raw, err := json.Marshal(t); err == nil {
				if ids, ok, serr := v.scanInlineObjectIDs(DocType(schema), raw); ok && serr == nil {
					for _, id := range ids {
						if sha, nerr := NormalizeObjectSHA256(id); nerr == nil {
							out[sha] = true
						}
					}
				}
			}
		}
		for _, val := range t {
			v.collectObjectIDsFromJSON(val, out)
		}
	case []any:
		for _, val := range t {
			v.collectObjectIDsFromJSON(val, out)
		}
	case string:
		collectObjectTokensFromText(t, out)
	}
}

func collectObjectTokensFromText(text string, out map[string]bool) {
	for _, match := range objectHexTokenPattern.FindAllString(text, -1) {
		if sha, err := NormalizeObjectSHA256(match); err == nil {
			out[sha] = true
		}
	}
}
