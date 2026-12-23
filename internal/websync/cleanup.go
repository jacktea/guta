package websync

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

// RemoteObjectFile describes one object file discovered on the WebDAV remote.
type RemoteObjectFile struct {
	SHA256       string    `json:"sha256"`
	Path         string    `json:"path"`
	Extension    string    `json:"extension"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified,omitempty"`
}

// ConflictResolutionKind selects how a conflict was resolved.
type ConflictResolutionKind string

const (
	// ConflictResolutionMerged means the resolved local node should be pushed on next sync.
	ConflictResolutionMerged ConflictResolutionKind = "merged"
	// ConflictResolutionRemoteDeletedAccepted means the local node was removed to match remote deletion.
	ConflictResolutionRemoteDeletedAccepted ConflictResolutionKind = "remote_deleted_accepted"
	// ConflictResolutionTakeRemote means the local node was already replaced with the staged
	// remote content via WriteRemoteNode; keep the clean sync watermark and do not push.
	ConflictResolutionTakeRemote ConflictResolutionKind = "take_remote"
)

func (e *Engine) configuredClient(ctx context.Context) (*Client, Config, error) {
	if e == nil {
		return nil, Config{}, errors.New("websync: nil engine")
	}
	cfg, ok := e.Config()
	if !ok || strings.TrimSpace(cfg.RemoteURL) == "" {
		return nil, Config{}, ErrNotConfigured
	}
	client, err := e.getClient(ctx, cfg)
	if err != nil {
		return nil, Config{}, err
	}
	return client, cfg, nil
}

// DeleteRemoteDocs sends WebDAV DELETE for nodes/<id>.json of the given
// physically purged node IDs. Missing remote files are treated as success.
func (e *Engine) DeleteRemoteDocs(ctx context.Context, nodeIDs []string) error {
	if len(nodeIDs) == 0 {
		return nil
	}
	client, _, err := e.configuredClient(ctx)
	if err != nil {
		return err
	}
	ids := append([]string(nil), nodeIDs...)
	sort.Strings(ids)
	var errs []error
	for _, id := range ids {
		if !vault.IsValidNodeID(id) {
			errs = append(errs, fmt.Errorf("websync: invalid node id %q for remote delete", id))
			continue
		}
		if derr := client.Delete(ctx, path.Join(vault.NodesDirName, vault.NodeFilename(id))); derr != nil {
			errs = append(errs, fmt.Errorf("websync: remote delete node %s: %w", id, derr))
		}
	}
	return errors.Join(errs...)
}

// DeleteRemoteObjectPaths sends WebDAV DELETE for the given remote object paths
// (relative to the WebDAV base, e.g. objects/ab/<sha>.png). Missing files count as success.
func (e *Engine) DeleteRemoteObjectPaths(ctx context.Context, relPaths []string) error {
	if len(relPaths) == 0 {
		return nil
	}
	client, _, err := e.configuredClient(ctx)
	if err != nil {
		return err
	}
	paths := append([]string(nil), relPaths...)
	sort.Strings(paths)
	var errs []error
	for _, rel := range paths {
		rel = strings.Trim(strings.TrimSpace(rel), "/")
		if rel == "" {
			continue
		}
		if derr := client.Delete(ctx, rel); derr != nil {
			errs = append(errs, fmt.Errorf("websync: remote delete %s: %w", rel, derr))
		}
	}
	return errors.Join(errs...)
}

// ListRemoteObjects enumerates remote objects/<ab>/<sha>.<ext> files via PROPFIND.
func (e *Engine) ListRemoteObjects(ctx context.Context) ([]RemoteObjectFile, error) {
	client, _, err := e.configuredClient(ctx)
	if err != nil {
		return nil, err
	}
	top, perr := client.Propfind(ctx, vault.ObjectsDirName+"/", "1")
	if errors.Is(perr, ErrRemoteNotFound) {
		return nil, nil
	}
	if perr != nil {
		return nil, perr
	}
	prefixes := make(map[string]bool)
	for _, res := range top {
		p := strings.Trim(res.Path, "/")
		if p == "" || p == vault.ObjectsDirName {
			continue
		}
		if res.IsCollection {
			prefixes[p] = true
			continue
		}
		if _, _, ok := remoteObjectFromName(path.Base(p)); ok {
			// Non-standard flat layout: objects/<sha>.<ext>.
			prefixes[""] = true
		}
	}
	var out []RemoteObjectFile
	seen := make(map[string]bool)
	addResource := func(res Resource) {
		if res.IsCollection {
			return
		}
		rel := strings.Trim(res.Path, "/")
		name := path.Base(rel)
		sha, ext, ok := remoteObjectFromName(name)
		if !ok {
			return
		}
		if !strings.HasPrefix(rel, vault.ObjectsDirName+"/") {
			rel = path.Join(vault.ObjectsDirName, rel)
		}
		if seen[rel] {
			return
		}
		seen[rel] = true
		out = append(out, RemoteObjectFile{
			SHA256:       sha,
			Path:         rel,
			Extension:    ext,
			Size:         res.Size,
			LastModified: res.LastModified,
		})
	}
	for _, res := range top {
		p := strings.Trim(res.Path, "/")
		if p == "" || p == vault.ObjectsDirName || res.IsCollection {
			continue
		}
		addResource(res)
	}
	sortedPrefixes := make([]string, 0, len(prefixes))
	for prefix := range prefixes {
		if prefix == "" {
			continue
		}
		sortedPrefixes = append(sortedPrefixes, prefix)
	}
	sort.Strings(sortedPrefixes)
	for _, prefix := range sortedPrefixes {
		entries, lerr := client.Propfind(ctx, prefix+"/", "1")
		if errors.Is(lerr, ErrRemoteNotFound) {
			continue
		}
		if lerr != nil {
			return nil, lerr
		}
		for _, res := range entries {
			addResource(res)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SHA256 != out[j].SHA256 {
			return out[i].SHA256 < out[j].SHA256
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func remoteObjectFromName(name string) (sha, ext string, ok bool) {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 || idx == len(name)-1 {
		return "", "", false
	}
	normalized, err := vault.NormalizeObjectSHA256(name[:idx])
	if err != nil {
		return "", "", false
	}
	return normalized, strings.ToLower(name[idx+1:]), true
}

// CompleteConflictResolution clears a resolved conflict and updates local sync
// watermarks so the next sync pushes the merged local node against the staged
// remote version (or re-creates a remote-deleted node) without re-conflicting.
func (e *Engine) CompleteConflictResolution(ctx context.Context, c Conflict, kind ConflictResolutionKind) error {
	if e == nil || e.conflicts == nil {
		return errors.New("websync: missing conflict store")
	}
	switch kind {
	case ConflictResolutionMerged:
		if rec, found, err := e.vault.SyncState().Get(ctx, c.NodeID); err != nil {
			return err
		} else if found {
			if c.RemoteDeleted {
				rec.LastSyncedETag = ""
				rec.LastSyncedFileSHA256 = ""
				rec.RemoteModTime = nil
			} else {
				rec.LastSyncedETag = c.RemoteETag
			}
			rec.LocalDirty = true
			if err := e.vault.SyncState().Upsert(ctx, rec); err != nil {
				return err
			}
		}
	case ConflictResolutionRemoteDeletedAccepted, ConflictResolutionTakeRemote:
		// No local node remains (accepted delete) or the local node was written
		// from the remote envelope with a clean sync watermark (take remote).
	default:
		return fmt.Errorf("websync: unknown conflict resolution kind %q", kind)
	}
	if err := e.conflicts.Clear(c.ID); err != nil {
		return err
	}
	pending := e.conflicts.PendingCount()
	e.updateStatus(func(s *Status) { s.Conflicts = pending })
	cp := c
	cp.Resolved = true
	e.emit(Event{Type: EventConflictResolved, NodeID: c.NodeID, Conflict: &cp, Message: "conflict resolved"})
	if kind == ConflictResolutionMerged {
		e.NotifyLocalChange(c.NodeID)
	}
	return nil
}

// purgeExpiredTrash physically removes expired soft-deleted nodes remotely and
// locally during a sync cycle. Nodes with pending conflicts are skipped.
func (e *Engine) purgeExpiredTrash(ctx context.Context, client *Client, res *Result, appendErr func(error)) {
	expired, err := e.vault.ListExpiredTrash(ctx)
	if err != nil {
		appendErr(err)
		return
	}
	var purgeIDs []string
	for _, n := range expired {
		if pending, perr := e.conflicts.PendingForNode(n.ID); perr == nil && pending != nil {
			continue
		}
		if derr := client.Delete(ctx, path.Join(vault.NodesDirName, vault.NodeFilename(n.ID))); derr != nil {
			appendErr(fmt.Errorf("websync: remote purge %s: %w", n.ID, derr))
			continue
		}
		purgeIDs = append(purgeIDs, n.ID)
	}
	if len(purgeIDs) == 0 {
		return
	}
	pr, perr := e.vault.PurgeNodes(ctx, purgeIDs)
	if perr != nil {
		appendErr(perr)
		return
	}
	res.Purged += pr.Count
}
