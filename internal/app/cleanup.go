package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

// ObjectGCOptions overrides the vault's default safety window for one GC run.
type ObjectGCOptions struct {
	SafetyWindow *time.Duration `json:"-"`
}

// ObjectGCResult reports a manual unreferenced object cleanup pass.
type ObjectGCResult struct {
	Removed       int      `json:"removed"`
	Kept          int      `json:"kept"`
	Skipped       int      `json:"skipped"`
	RemovedLocal  int      `json:"removed_local"`
	RemovedRemote int      `json:"removed_remote"`
	RemovedIDs    []string `json:"removed_ids,omitempty"`
	KeptIDs       []string `json:"kept_ids,omitempty"`
	SkippedIDs    []string `json:"skipped_ids,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	RemoteErrors  []string `json:"remote_errors,omitempty"`
}

// EmptyTrash physically purges all soft-deleted nodes locally and, when WebDAV
// sync is configured, sends remote DELETE for each purged node envelope.
func (a *App) EmptyTrash(ctx context.Context) (vault.PurgeResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.PurgeResult{}, err
	}
	trash, err := v.ListTrash(ctx)
	if err != nil {
		return vault.PurgeResult{}, err
	}
	ids := make([]string, 0, len(trash))
	for i := range trash {
		ids = append(ids, trash[i].ID)
	}
	return a.purgeTrashNodes(ctx, v, ids)
}

// PurgeExpiredTrash physically purges soft-deleted nodes past retention locally
// and remotely (when WebDAV sync is configured).
func (a *App) PurgeExpiredTrash(ctx context.Context) (vault.PurgeResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.PurgeResult{}, err
	}
	expired, err := v.ListExpiredTrash(ctx)
	if err != nil {
		return vault.PurgeResult{}, err
	}
	ids := make([]string, 0, len(expired))
	for i := range expired {
		ids = append(ids, expired[i].ID)
	}
	return a.purgeTrashNodes(ctx, v, ids)
}

// PurgeTrashNodes physically purges the specified soft-deleted nodes locally
// and, when WebDAV sync is configured, sends remote DELETE first so failed
// remote deletions never resurrect local nodes on the next sync.
func (a *App) PurgeTrashNodes(ctx context.Context, ids []string) (vault.PurgeResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.PurgeResult{}, err
	}
	seen := make(map[string]struct{}, len(ids))
	clean := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	return a.purgeTrashNodes(ctx, v, clean)
}

func (a *App) purgeTrashNodes(ctx context.Context, v *vault.Vault, ids []string) (vault.PurgeResult, error) {
	if len(ids) == 0 {
		return vault.PurgeResult{PurgedIDs: []string{}}, nil
	}
	if remoteConfigured, err := a.remoteSyncConfigured(); err != nil {
		return vault.PurgeResult{}, err
	} else if remoteConfigured {
		eng, eerr := a.ensureEngine()
		if eerr != nil {
			return vault.PurgeResult{}, eerr
		}
		if derr := eng.DeleteRemoteDocs(ctx, ids); derr != nil {
			// Do not purge local nodes whose remote DELETE failed, otherwise the
			// next sync would resurrect them from the remote.
			return vault.PurgeResult{}, derr
		}
	}
	return v.PurgeNodes(ctx, ids)
}

func (a *App) remoteSyncConfigured() (bool, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		if errors.Is(err, ErrNoActiveVault) {
			return false, ErrNoActiveVault
		}
		return false, err
	}
	cfg, ok := eng.Config()
	return ok && strings.TrimSpace(cfg.RemoteURL) != "" && cfg.Bound, nil
}

// ObjectGCSafetyWindow returns the active vault's configured object GC safety window.
func (a *App) ObjectGCSafetyWindow() time.Duration {
	v := a.ActiveVault()
	if v == nil {
		return vault.DefaultObjectGCSafetyWindow
	}
	return v.ObjectGCSafetyWindow()
}

// SetObjectGCSafetyWindow updates the active vault's object GC safety window.
func (a *App) SetObjectGCSafetyWindow(window time.Duration) error {
	v, err := a.requireVault()
	if err != nil {
		return err
	}
	v.SetObjectGCSafetyWindow(window)
	return nil
}

// CleanupUnreferencedObjects performs manual conservative object GC. It scans all
// active and soft-deleted nodes, pending proposals, staged conflicts and the
// remote object listing; only objects verified unreferenced everywhere and older
// than the safety window are deleted locally and remotely.
func (a *App) CleanupUnreferencedObjects(ctx context.Context, opts ...ObjectGCOptions) (ObjectGCResult, error) {
	a.gcMu.Lock()
	defer a.gcMu.Unlock()

	v, err := a.requireVault()
	if err != nil {
		return ObjectGCResult{}, err
	}
	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		return ObjectGCResult{}, err
	}
	window := v.ObjectGCSafetyWindow()
	if len(opts) > 0 && opts[0].SafetyWindow != nil {
		window = *opts[0].SafetyWindow
		if window < 0 {
			window = 0
		}
	}
	res := ObjectGCResult{Warnings: append([]string(nil), scan.Warnings...)}

	var (
		eng              *websync.Engine
		remoteObjects    []websync.RemoteObjectFile
		remoteConfigured bool
	)
	if configured, cerr := a.remoteSyncConfigured(); cerr == nil && configured {
		remoteConfigured = true
		eng, _ = a.ensureEngine()
		remoteObjects, err = eng.ListRemoteObjects(ctx)
		if err != nil {
			res.Warnings = append(res.Warnings, "remote object listing failed: "+err.Error())
			scan.Unsafe = true
		}
	}

	localBySHA := make(map[string]vault.LocalObjectSnapshot, len(scan.Local))
	for _, snap := range scan.Local {
		localBySHA[snap.SHA256] = snap
	}
	remoteBySHA := make(map[string][]websync.RemoteObjectFile)
	for _, ro := range remoteObjects {
		remoteBySHA[ro.SHA256] = append(remoteBySHA[ro.SHA256], ro)
	}
	allIDs := make(map[string]bool)
	for sha := range localBySHA {
		allIDs[sha] = true
	}
	for sha := range remoteBySHA {
		allIDs[sha] = true
	}
	ids := make([]string, 0, len(allIDs))
	for sha := range allIDs {
		ids = append(ids, sha)
	}
	sort.Strings(ids)

	now := v.Now()
	for _, sha := range ids {
		if scan.Referenced[sha] {
			res.Kept++
			res.KeptIDs = append(res.KeptIDs, sha)
			continue
		}
		if scan.Unsafe {
			res.Skipped++
			res.SkippedIDs = append(res.SkippedIDs, sha)
			continue
		}
		newest := time.Time{}
		if snap, ok := localBySHA[sha]; ok && !snap.CreatedAt.IsZero() {
			newest = snap.CreatedAt
		}
		for _, ra := range remoteBySHA[sha] {
			if !ra.LastModified.IsZero() && ra.LastModified.After(newest) {
				newest = ra.LastModified
			}
		}
		if newest.IsZero() {
			res.Skipped++
			res.SkippedIDs = append(res.SkippedIDs, sha)
			res.Warnings = append(res.Warnings, fmt.Sprintf("object %s has no reliable timestamp; skipped", sha))
			continue
		}
		age := now.Sub(newest)
		if age < 0 || (window > 0 && age < window) {
			res.Skipped++
			res.SkippedIDs = append(res.SkippedIDs, sha)
			continue
		}

		removedRemoteFiles := 0
		remotePaths := make([]string, 0, len(remoteBySHA[sha]))
		for _, ro := range remoteBySHA[sha] {
			remotePaths = append(remotePaths, ro.Path)
		}
		if remoteConfigured && len(remotePaths) > 0 {
			if derr := eng.DeleteRemoteObjectPaths(ctx, remotePaths); derr != nil {
				res.RemoteErrors = append(res.RemoteErrors, derr.Error())
				res.Skipped++
				res.SkippedIDs = append(res.SkippedIDs, sha)
				continue
			}
			removedRemoteFiles = len(remotePaths)
		}
		removedLocal := false
		if _, ok := localBySHA[sha]; ok {
			existed, rerr := v.RemoveObject(ctx, sha)
			if rerr != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("remove local object %s: %v", sha, rerr))
				res.Skipped++
				res.SkippedIDs = append(res.SkippedIDs, sha)
				continue
			}
			removedLocal = existed
		}
		if removedLocal || removedRemoteFiles > 0 {
			res.Removed++
			res.RemovedIDs = append(res.RemovedIDs, sha)
			if removedLocal {
				res.RemovedLocal++
			}
			res.RemovedRemote += removedRemoteFiles
		}
	}
	return res, nil
}
