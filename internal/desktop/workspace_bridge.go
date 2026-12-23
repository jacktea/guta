package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

// --- HostBridge IPC bindings ---

func vaultInfoFromVault(v *vault.Vault) VaultInfo {
	if v == nil {
		return VaultInfo{}
	}
	meta := v.Meta()
	return VaultInfo{
		Path:          v.Root(),
		VaultID:       meta.VaultID,
		SchemaVersion: meta.SchemaVersion,
	}
}

func nodeInfoFromNode(n *vault.Node) NodeInfo {
	if n == nil {
		return NodeInfo{}
	}
	parentID := ""
	if n.ParentID != nil {
		parentID = *n.ParentID
	}
	info := NodeInfo{
		ID:          n.ID,
		Kind:        string(n.Kind),
		DocType:     string(n.EffectiveDocType()),
		Title:       n.Title,
		ParentID:    parentID,
		SortOrder:   n.SortOrder,
		Tags:        append([]string(nil), n.Tags...),
		Rev:         n.Rev,
		ContentHash: n.ContentHash,
		MimeType:    vault.NodeMimeType(n),
		ByteSize:    vault.NodeByteSize(n),
		ObjectReady: true,
		Sidecars:    vault.CloneSidecars(n.Sidecars),
		Meta:        vault.CloneMeta(n.Meta),
		Deleted:     n.DeletedAt != nil,
	}
	if n.Payload != nil {
		p := *n.Payload
		p.Meta = vault.CloneMeta(n.Payload.Meta)
		info.Payload = &p
		info.Filename = n.Payload.Filename
		info.ObjectID = n.Payload.ObjectID
	}
	if n.DeletedAt != nil {
		info.DeletedAt = n.DeletedAt.UTC().Format(time.RFC3339Nano)
	}
	if n.DeletedBatchID != nil {
		info.DeletedBatchID = *n.DeletedBatchID
	}
	return info
}

// ActiveVault returns the active vault identity for IPC clients.
func (b *HostBridge) ActiveVault(_ context.Context) (VaultInfo, error) {
	if b == nil || b.state == nil || b.state.app.ActiveVault() == nil {
		return VaultInfo{}, app.ErrNoActiveVault
	}
	return vaultInfoFromVault(b.state.app.ActiveVault()), nil
}

// CreateVault creates a new vault and activates it.
func (b *HostBridge) CreateVault(ctx context.Context, root string) (VaultInfo, error) {
	if b == nil || b.state == nil {
		return VaultInfo{}, errors.New("desktop: missing shell state")
	}
	if _, err := b.state.CreateVault(ctx, root); err != nil {
		return VaultInfo{}, err
	}
	return vaultInfoFromVault(b.state.app.ActiveVault()), nil
}

// SwitchVault switches the single active vault to an existing vault directory.
func (b *HostBridge) SwitchVault(ctx context.Context, root string) (VaultInfo, error) {
	if b == nil || b.state == nil {
		return VaultInfo{}, errors.New("desktop: missing shell state")
	}
	if _, err := b.state.SwitchVault(ctx, root); err != nil {
		return VaultInfo{}, err
	}
	return vaultInfoFromVault(b.state.app.ActiveVault()), nil
}

// ListTree returns active node metadata for the native tree.
func (b *HostBridge) ListTree(ctx context.Context) ([]NodeInfo, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return nil, app.ErrNoActiveVault
	}
	nodes, err := v.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		return nil, err
	}
	out := make([]NodeInfo, 0, len(nodes))
	for i := range nodes {
		out = append(out, nodeInfoFromNode(&nodes[i]))
	}
	return out, nil
}

// ListTrash returns soft-deleted node metadata for the native trash view.
func (b *HostBridge) ListTrash(ctx context.Context) ([]NodeInfo, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return nil, app.ErrNoActiveVault
	}
	nodes, err := v.ListTrash(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NodeInfo, 0, len(nodes))
	for i := range nodes {
		out = append(out, nodeInfoFromNode(&nodes[i]))
	}
	return out, nil
}

// CreateFolder creates a folder node (parentID "" means root).
func (b *HostBridge) CreateFolder(ctx context.Context, parentID, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.CreateFolder(ctx, parentID, title)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// CreateDocument creates a document node (parentID "" means root).
func (b *HostBridge) CreateDocument(ctx context.Context, parentID, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.CreateDocument(ctx, parentID, title, nil)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// RenameNode renames a node without changing its ID or filename.
func (b *HostBridge) RenameNode(ctx context.Context, id, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.RenameNode(ctx, id, title)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// MoveNode reparents a node (parentID "" means root).
func (b *HostBridge) MoveNode(ctx context.Context, id, parentID string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.MoveNode(ctx, id, parentID)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// SetSortOrder updates a node sort_order.
func (b *HostBridge) SetSortOrder(ctx context.Context, id string, sortOrder int64) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.SetSortOrder(ctx, id, sortOrder)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// DeleteNode cascade soft-deletes a node.
func (b *HostBridge) DeleteNode(ctx context.Context, id string) (DeleteInfo, error) {
	if b == nil || b.state == nil {
		return DeleteInfo{}, errors.New("desktop: missing shell state")
	}
	res, err := b.state.DeleteNode(ctx, id)
	if err != nil {
		return DeleteInfo{}, err
	}
	return DeleteInfo{
		BatchID:   res.BatchID,
		DeletedAt: res.DeletedAt.UTC().Format(time.RFC3339Nano),
		NodeIDs:   append([]string(nil), res.NodeIDs...),
	}, nil
}

// RequestRestore starts the restore flow for a trash node.
func (b *HostBridge) RequestRestore(ctx context.Context, id string) (RestorePrompt, error) {
	if b == nil || b.state == nil {
		return RestorePrompt{}, errors.New("desktop: missing shell state")
	}
	return b.state.RequestRestore(ctx, id)
}

// ResolveRestore applies the pending restore strategy.
func (b *HostBridge) ResolveRestore(ctx context.Context, strategy string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ResolveRestore(ctx, vault.RestoreStrategy(strategy))
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// RestoreNode restores a trash node with an explicit strategy.
func (b *HostBridge) RestoreNode(ctx context.Context, id, strategy string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.RestoreNode(ctx, id, vault.RestoreStrategy(strategy))
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// EmptyTrash physically purges all trash nodes.
func (b *HostBridge) EmptyTrash(ctx context.Context) (PurgeInfo, error) {
	if b == nil || b.state == nil {
		return PurgeInfo{}, errors.New("desktop: missing shell state")
	}
	res, err := b.state.EmptyTrash(ctx)
	if err != nil {
		return PurgeInfo{}, err
	}
	return PurgeInfo{PurgedIDs: append([]string(nil), res.PurgedIDs...), Count: res.Count}, nil
}

// PurgeExpiredTrash physically purges expired trash nodes.
func (b *HostBridge) PurgeExpiredTrash(ctx context.Context) (PurgeInfo, error) {
	if b == nil || b.state == nil {
		return PurgeInfo{}, errors.New("desktop: missing shell state")
	}
	res, err := b.state.PurgeExpiredTrash(ctx)
	if err != nil {
		return PurgeInfo{}, err
	}
	return PurgeInfo{PurgedIDs: append([]string(nil), res.PurgedIDs...), Count: res.Count}, nil
}
