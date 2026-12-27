package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

// GetActiveDocument returns the active tab's document payload for editor load.
func (b *HostBridge) GetActiveDocument(ctx context.Context) (ActiveNodePayload, error) {
	if b == nil || b.state == nil {
		return ActiveNodePayload{}, errors.New("desktop: missing shell state")
	}
	return b.state.GetActiveDocument(ctx)
}

// ListTabs returns all open document tabs.
func (b *HostBridge) ListTabs(ctx context.Context) ([]TabInfo, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.ListTabs(ctx)
}

// OpenTab opens a document in a tab and activates it.
func (b *HostBridge) OpenTab(ctx context.Context, docID string) (TabInfo, error) {
	if b == nil || b.state == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	return b.state.OpenTab(ctx, docID)
}

// ActivateTab activates an existing tab after flushing the outgoing one.
func (b *HostBridge) ActivateTab(ctx context.Context, tabID string) (TabInfo, error) {
	if b == nil || b.state == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	return b.state.ActivateTab(ctx, tabID)
}

// CloseTab closes a tab after flushing when it is active.
func (b *HostBridge) CloseTab(ctx context.Context, tabID string) (TabInfo, error) {
	if b == nil || b.state == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	return b.state.CloseTab(ctx, tabID)
}

// SetTabViewMode switches a tab between editor and diff views.
func (b *HostBridge) SetTabViewMode(ctx context.Context, tabID, mode string) (TabInfo, error) {
	if b == nil || b.state == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	return b.state.SetTabViewMode(ctx, tabID, TabViewMode(mode))
}

// UpdateTabScroll persists the live scroll offset for a document tab.
func (b *HostBridge) UpdateTabScroll(ctx context.Context, docID string, scrollTop float64) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.UpdateTabScroll(ctx, docID, scrollTop)
}

// NotifyEditorDirty is called by the frontend onKdocChange and schedules the
// 800ms autosave debounce in Go.
func (b *HostBridge) NotifyEditorDirty(ctx context.Context, docID string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.NotifyEditorDirty(ctx, docID)
}

// ProbeEditorBuffer returns the live uncommitted editor dirty buffer without
// clearing it.
func (b *HostBridge) ProbeEditorBuffer(ctx context.Context) (DirtyBufferStatus, error) {
	if b == nil || b.state == nil {
		return DirtyBufferStatus{}, errors.New("desktop: missing shell state")
	}
	return b.state.ProbeDirtyBuffer(ctx)
}

// FlushActiveDocument synchronously persists pending editor input.
func (b *HostBridge) FlushActiveDocument(ctx context.Context) (FlushResult, error) {
	if b == nil || b.state == nil {
		return FlushResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.FlushActive(ctx)
}

// OnWindowBlur synchronously flushes pending editor input on window blur.
func (b *HostBridge) OnWindowBlur(ctx context.Context) (FlushResult, error) {
	if b == nil || b.state == nil {
		return FlushResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.OnWindowBlur(ctx)
}

// ReadMarkdownText returns the raw UTF-8 source for a native Markdown node.
func (b *HostBridge) ReadMarkdownText(ctx context.Context, docID string) (string, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return "", errors.New("desktop: missing shell state")
	}
	if b.state.app.ActiveVault() == nil {
		return "", app.ErrNoActiveVault
	}
	_, raw, _, err := b.state.app.ReadMarkdownDocument(ctx, strings.TrimSpace(docID))
	if err != nil {
		return "", err
	}
	return raw, nil
}

// UploadAssetRequest carries pasted/dropped image bytes from the WebView as base64.
type UploadAssetRequest struct {
	Filename   string `json:"filename"`
	MediaType  string `json:"media_type"`
	DataBase64 string `json:"data_base64"`
}

// UploadAssetResult is the content-addressed object identity returned to the editor host.
type UploadAssetResult struct {
	ObjectID  string `json:"object_id"`
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
	Extension string `json:"extension"`
	ByteSize  int64  `json:"byte_size"`
	Deduped   bool   `json:"deduped"`
}

// AssetInfo describes an indexed local object.
type AssetInfo struct {
	ObjectID  string `json:"object_id"`
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
	Extension string `json:"extension"`
	ByteSize  int64  `json:"byte_size"`
}

// UploadAsset stores pasted/dropped image bytes content-addressed in the active
// vault and returns the pure sha256 assetId stored in KDoc attrs.
func (b *HostBridge) UploadAsset(ctx context.Context, req UploadAssetRequest) (UploadAssetResult, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return UploadAssetResult{}, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return UploadAssetResult{}, app.ErrNoActiveVault
	}
	encoded := strings.TrimSpace(req.DataBase64)
	if encoded == "" {
		return UploadAssetResult{}, fmt.Errorf("%w: missing data_base64", vault.ErrInvalidObject)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return UploadAssetResult{}, fmt.Errorf("%w: decode base64: %v", vault.ErrInvalidObject, err)
	}
	rec, err := v.StoreObject(ctx, req.Filename, req.MediaType, data)
	if err != nil {
		b.state.setStatusError(err)
		return UploadAssetResult{}, err
	}
	return UploadAssetResult{
		ObjectID:  rec.SHA256,
		SHA256:    rec.SHA256,
		MediaType: rec.MediaType,
		Extension: rec.Extension,
		ByteSize:  rec.ByteSize,
		Deduped:   rec.Deduped,
	}, nil
}

// GetAssetInfo returns the local index metadata for an asset SHA-256.
func (b *HostBridge) GetAssetInfo(ctx context.Context, assetID string) (AssetInfo, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return AssetInfo{}, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return AssetInfo{}, app.ErrNoActiveVault
	}
	rec, err := v.GetObjectRecord(ctx, assetID)
	if err != nil {
		return AssetInfo{}, err
	}
	return AssetInfo{
		ObjectID:  rec.SHA256,
		SHA256:    rec.SHA256,
		MediaType: rec.MediaType,
		Extension: rec.Extension,
		ByteSize:  rec.ByteSize,
	}, nil
}
