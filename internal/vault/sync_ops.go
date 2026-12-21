package vault

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	if err := writeFileAtomic(v.tempDir(), v.nodePath(node.ID), sealed); err != nil {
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
	return v.syncState.Upsert(ctx, rec)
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
	if err := os.Remove(v.nodePath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("vault: remove node file %s: %w", id, err)
	}
	return v.syncState.Delete(ctx, id)
}

// ReadAssetBytes returns decrypted bytes for a stored asset.
func (v *Vault) ReadAssetBytes(ctx context.Context, assetID string) ([]byte, error) {
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return nil, err
	}
	rec, err := v.GetAssetRecord(ctx, sha)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(v.Root(), filepath.FromSlash(rec.RelPath))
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
	return plaintext, nil
}

// ImportAsset stores remote asset bytes content-addressed with a known
// extension. SHA-256 of data is verified against the asset ID.
func (v *Vault) ImportAsset(ctx context.Context, ext string, data []byte) (*AssetRecord, error) {
	ext = strings.ToLower(strings.TrimSpace(string(ext)))
	mediaType, ok := assetExtensionMediaTypes[ext]
	if !ok {
		return nil, fmt.Errorf("%w: unsupported asset extension %q", ErrInvalidAsset, ext)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty data", ErrInvalidAsset)
	}
	if len(data) > MaxAssetBytes {
		return nil, fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidAsset, len(data), MaxAssetBytes)
	}
	sha := SumSHA256Hex(data)
	relPath := filepath.ToSlash(filepath.Join(AssetsDirName, sha[:2], sha+"."+ext))

	v.mu.Lock()
	defer v.mu.Unlock()
	target := filepath.Join(v.AssetsDir(), sha[:2], sha+"."+ext)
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
	now := v.now()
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
