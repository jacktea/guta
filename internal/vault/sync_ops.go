package vault

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// WriteRemoteNode atomically writes a validated remote node envelope to local
// synced storage and records clean sync watermarks (LocalDirty=false). It never
// triggers local write listeners, so remote application cannot cause a push loop.
func (v *Vault) WriteRemoteNode(ctx context.Context, node *Node, etag string, remoteMod *time.Time) error {
	if node == nil {
		return errors.New("vault: nil remote node")
	}
	if !IsValidNodeID(node.ID) {
		return ErrInvalidID
	}
	if node.Tags == nil {
		node.Tags = []string{}
	}
	if err := ValidateNodeInvariants(node); err != nil {
		return err
	}
	canonical, err := CanonicalEnvelopeJSON(node)
	if err != nil {
		return err
	}
	fileHash := SumSHA256Hex(canonical)
	sealed, err := v.encryptBlob(canonical)
	if err != nil {
		return fmt.Errorf("vault: encrypt remote node %s: %w", node.ID, err)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	path := v.nodePath(node.ID)
	v.noteSelfWrite(path, SumSHA256Hex(sealed))
	if err := writeFileAtomic(v.tempDir(), path, sealed); err != nil {
		v.clearSelfWrite(path)
		return fmt.Errorf("vault: write remote node %s: %w", node.ID, err)
	}
	now := v.now()
	rec := SyncRecord{
		NodeID:               node.ID,
		Path:                 syncNodePath(node.ID),
		FileSHA256:           fileHash,
		ContentHash:          node.ContentHash,
		Rev:                  node.Rev,
		UpdatedAt:            node.UpdatedAt,
		LocalDirty:           false,
		LastSyncedETag:       etag,
		LastSyncedFileSHA256: fileHash,
		RemoteModTime:        remoteMod,
		LastSyncedAt:         &now,
	}
	if err := v.syncState.Upsert(ctx, rec); err != nil {
		return err
	}
	indexed := *node
	v.attachObjectReader(&indexed)
	return v.syncNodeIndexLocked(ctx, &indexed)
}

// MarkNodeSynced refreshes the sync watermark for a local node and clears
// local_dirty without rewriting the node file. Used after a successful push,
// pseudo-conflict elimination, or when both endpoints already match.
func (v *Vault) MarkNodeSynced(ctx context.Context, nodeID, etag string, remoteMod *time.Time) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.readNodeFileLocked(nodeID)
	if err != nil {
		return err
	}
	canonical, err := CanonicalEnvelopeJSON(node)
	if err != nil {
		return err
	}
	fileHash := SumSHA256Hex(canonical)
	existing, _, err := v.syncState.Get(ctx, nodeID)
	if err != nil {
		return err
	}
	if remoteMod == nil {
		remoteMod = existing.RemoteModTime
	}
	now := v.now()
	rec := SyncRecord{
		NodeID:               node.ID,
		Path:                 syncNodePath(node.ID),
		FileSHA256:           fileHash,
		ContentHash:          node.ContentHash,
		Rev:                  node.Rev,
		UpdatedAt:            node.UpdatedAt,
		LocalDirty:           false,
		LastSyncedETag:       etag,
		LastSyncedFileSHA256: fileHash,
		RemoteModTime:        remoteMod,
		LastSyncedAt:         &now,
	}
	return v.syncState.Upsert(ctx, rec)
}

// RemoveLocalNode physically removes a synced node envelope and its sync state
// row after a remote physical deletion. It does not use the soft-delete trash.
func (v *Vault) RemoveLocalNode(ctx context.Context, id string) error {
	if !IsValidNodeID(id) {
		return ErrInvalidID
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	path := v.nodePath(id)
	v.noteSelfDelete(path)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("vault: remove node file %s: %w", id, err)
	}
	if err := v.deleteNodeIndexLocked(ctx, id); err != nil {
		return err
	}
	return v.syncState.Delete(ctx, id)
}

// ImportObject stores remote object bytes content-addressed with any safe
// extension (^[a-z0-9]{1,12}$).
func (v *Vault) ImportObject(ctx context.Context, ext string, data []byte) (*ObjectRecord, error) {
	return v.ImportObjectFromReader(ctx, ext, bytes.NewReader(data))
}

// ImportObjectFromReader streams remote object bytes from r into a temp file
// while computing SHA-256, then atomically renames into objects/ with any safe
// extension (^[a-z0-9]{1,12}$).
func (v *Vault) ImportObjectFromReader(ctx context.Context, ext string, r io.Reader) (*ObjectRecord, error) {
	return v.importObjectReader(ctx, ext, "", r)
}

// ImportVerifiedObjectFromReader streams remote object bytes from r into a temp
// file, verifies the SHA-256 digest equals expectedSHA, and only then atomically
// renames it into objects/. On mismatch or cancellation no partial object is left.
func (v *Vault) ImportVerifiedObjectFromReader(ctx context.Context, ext, expectedSHA string, r io.Reader) (*ObjectRecord, error) {
	sha, err := NormalizeObjectSHA256(expectedSHA)
	if err != nil {
		return nil, err
	}
	return v.importObjectReader(ctx, ext, sha, r)
}

func (v *Vault) importObjectReader(ctx context.Context, ext, expectedSHA string, r io.Reader) (*ObjectRecord, error) {
	safeExt, ok := normalizeObjectExtension(ext)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported object extension %q", ErrInvalidObject, ext)
	}
	return v.storeObjectFromReaderExpected(ctx, r, expectedSHA, func(sniff []byte) (string, string, error) {
		mediaType := inferMediaTypeForExtension(safeExt)
		if mediaType == "" && len(sniff) > 0 {
			mediaType = normalizeMediaType(http.DetectContentType(sniff))
		}
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		return safeExt, mediaType, nil
	})
}
