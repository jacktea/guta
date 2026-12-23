package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// writeNodeLocked validates canonical envelope invariants, atomically writes
// nodes/<id>.json, and updates local sync_state with the file-level hash.
// The caller must hold v.mu for writing.
func (v *Vault) writeNodeLocked(ctx context.Context, node *Node) error {
	if node == nil {
		return errors.New("vault: nil node")
	}
	canonical, err := CanonicalEnvelopeJSON(node)
	if err != nil {
		return err
	}
	fileHash := SumSHA256Hex(canonical)
	path := v.nodePath(node.ID)
	sealed, err := v.encryptBlob(canonical)
	if err != nil {
		return fmt.Errorf("vault: encrypt node %s: %w", node.ID, err)
	}
	v.noteSelfWrite(path, SumSHA256Hex(sealed))
	if err := writeFileAtomic(v.tempDir(), path, sealed); err != nil {
		v.clearSelfWrite(path)
		return fmt.Errorf("vault: write node %s: %w", node.ID, err)
	}
	if err := v.updateSyncStateForNodeLocked(ctx, node, fileHash); err != nil {
		return err
	}
	v.notifyNodeChanged(node.ID)
	return nil
}

func (v *Vault) updateSyncStateForNodeLocked(ctx context.Context, node *Node, fileHash string) error {
	rec := SyncRecord{
		NodeID:      node.ID,
		Path:        syncNodePath(node.ID),
		FileSHA256:  fileHash,
		ContentHash: node.ContentHash,
		Rev:         node.Rev,
		UpdatedAt:   node.UpdatedAt,
		LocalDirty:  true,
	}
	if existing, ok, err := v.syncState.Get(ctx, node.ID); err != nil {
		return err
	} else if ok {
		rec.LastSyncedETag = existing.LastSyncedETag
		rec.LastSyncedFileSHA256 = existing.LastSyncedFileSHA256
		rec.RemoteModTime = existing.RemoteModTime
		rec.LastSyncedAt = existing.LastSyncedAt
	}
	return v.syncState.Upsert(ctx, rec)
}

func (v *Vault) noteSelfWrite(path, fileHash string) {
	if v.selfWrites == nil {
		v.selfWrites = map[string]string{}
	}
	v.selfWrites[path] = fileHash
	delete(v.selfDeletes, path)
}

func (v *Vault) clearSelfWrite(path string) {
	delete(v.selfWrites, path)
}

func (v *Vault) consumeSelfWrite(path, fileHash string) bool {
	if v.selfWrites == nil {
		return false
	}
	if want, ok := v.selfWrites[path]; ok && want == fileHash {
		delete(v.selfWrites, path)
		return true
	}
	return false
}

func (v *Vault) noteSelfDelete(path string) {
	if v.selfDeletes == nil {
		v.selfDeletes = map[string]bool{}
	}
	v.selfDeletes[path] = true
	delete(v.selfWrites, path)
}

func (v *Vault) consumeSelfDelete(path string) bool {
	if v.selfDeletes != nil && v.selfDeletes[path] {
		delete(v.selfDeletes, path)
		return true
	}
	return false
}

// readNodeFileLocked reads and parses one node envelope. The caller must hold v.mu.
func (v *Vault) readNodeFileLocked(id string) (*Node, error) {
	if !IsValidNodeID(id) {
		return nil, ErrInvalidID
	}
	raw, err := os.ReadFile(v.nodePath(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("vault: read node %s: %w", id, err)
	}
	plaintext, err := v.decryptBlob(raw)
	if err != nil {
		return nil, fmt.Errorf("vault: decrypt node %s: %w", id, err)
	}
	var node Node
	if err := json.Unmarshal(plaintext, &node); err != nil {
		return nil, fmt.Errorf("vault: parse node %s: %w", id, err)
	}
	if node.ID != id {
		return nil, fmt.Errorf("vault: node file %s contains id %q", id, node.ID)
	}
	if node.Tags == nil {
		node.Tags = []string{}
	}
	v.attachObjectReader(&node)
	return &node, nil
}

// loadAllNodesLocked reads every envelope under nodes/. The caller must hold v.mu.
func (v *Vault) loadAllNodesLocked() ([]*Node, error) {
	entries, err := os.ReadDir(v.NodesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("vault: read nodes dir: %w", err)
	}
	nodes := make([]*Node, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, NodeFileSuffix) {
			continue
		}
		id := strings.TrimSuffix(name, NodeFileSuffix)
		node, err := v.readNodeFileLocked(id)
		if err != nil {
			// External processes may drop malformed files into nodes/. Ignore them
			// safely instead of breaking every vault operation.
			continue
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// deleteNodeFileLocked physically removes the envelope and sync state row.
// The caller must hold v.mu for writing.
func (v *Vault) deleteNodeFileLocked(ctx context.Context, id string) error {
	path := v.nodePath(id)
	v.noteSelfDelete(path)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("vault: remove node file %s: %w", id, err)
	}
	if err := v.syncState.Delete(ctx, id); err != nil {
		return err
	}
	if err := v.deleteNodeIndexLocked(ctx, id); err != nil {
		return err
	}
	return nil
}

func nodeFilePathForID(root, id string) string {
	return filepath.Join(root, NodesDirName, NodeFilename(id))
}
