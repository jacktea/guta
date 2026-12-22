package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
)

// ErrAssetFetchUnavailable indicates no on-demand remote asset fetcher is
// installed (e.g. lazy fetch support has not been configured yet).
var ErrAssetFetchUnavailable = errors.New("desktop: lazy asset fetch unavailable")

// AssetFetchStatus reports the progress and outcome of a Lazy Asset Fetch.
type AssetFetchStatus struct {
	NodeID          string  `json:"node_id"`
	AssetID         string  `json:"asset_id,omitempty"`
	State           string  `json:"state"` // ready|fetching|cancelled|error|unavailable
	AssetReady      bool    `json:"asset_ready"`
	BytesDownloaded int64   `json:"bytes_downloaded"`
	TotalBytes      int64   `json:"total_bytes"`
	Progress        float64 `json:"progress"`
	Error           string  `json:"error,omitempty"`
}

// AssetFetcher downloads a missing remote asset for a node. progress may be
// called with downloaded/total bytes as transfer progresses.
type AssetFetcher func(ctx context.Context, nodeID, assetID string, progress func(downloaded, total int64)) error

type pluginHostState struct {
	mu          sync.Mutex
	fetcher     AssetFetcher
	fetchStatus map[string]*AssetFetchStatus
	fetchCancel map[string]context.CancelFunc
}

// SetAssetFetcher installs the optional Lazy Asset Fetch implementation used by
// HostBridge.FetchNodeAsset (ticket 02 wires the WebDAV streaming fetcher here).
func (st *ShellState) SetAssetFetcher(fn AssetFetcher) {
	if st == nil {
		return
	}
	st.pluginHost.mu.Lock()
	st.pluginHost.fetcher = fn
	st.pluginHost.mu.Unlock()
}

func (st *ShellState) pluginHostState() *pluginHostState {
	return &st.pluginHost
}

func (st *ShellState) nodeForAssetFetch(ctx context.Context, nodeID string) (*vault.Node, *vault.Vault, error) {
	if st == nil || st.app == nil {
		return nil, nil, errors.New("desktop: missing shell state")
	}
	v := st.app.ActiveVault()
	if v == nil {
		return nil, nil, app.ErrNoActiveVault
	}
	node, err := v.GetNode(ctx, strings.TrimSpace(nodeID))
	if err != nil {
		return nil, nil, err
	}
	return node, v, nil
}

// FetchNodeAsset starts an on-demand Lazy Asset Fetch for the active vault node.
// If the asset is already local it returns a ready status immediately; otherwise
// it starts a background fetch and returns a fetching status that can be polled
// via GetAssetFetchStatus and cancelled via CancelNodeAssetFetch.
func (st *ShellState) FetchNodeAsset(ctx context.Context, nodeID string) (AssetFetchStatus, error) {
	node, v, err := st.nodeForAssetFetch(ctx, nodeID)
	if err != nil {
		return AssetFetchStatus{}, err
	}
	if node.Kind != vault.NodeKindDocument {
		return AssetFetchStatus{}, vault.ErrNotDocument
	}
	if node.EffectiveDocType() == vault.DocTypeKDoc {
		return AssetFetchStatus{NodeID: node.ID, State: "ready", AssetReady: true, Progress: 1}, nil
	}
	assetID := ""
	if node.Blob != nil {
		assetID = node.Blob.AssetID
	}
	ready := nodeAssetReady(v, node)
	if ready {
		st.markTabAssetReady(node.ID, true)
		return AssetFetchStatus{NodeID: node.ID, AssetID: assetID, State: "ready", AssetReady: true, Progress: 1}, nil
	}

	ph := st.pluginHostState()
	ph.mu.Lock()
	if ph.fetchStatus == nil {
		ph.fetchStatus = map[string]*AssetFetchStatus{}
	}
	if ph.fetchCancel == nil {
		ph.fetchCancel = map[string]context.CancelFunc{}
	}
	if existing := ph.fetchStatus[node.ID]; existing != nil && existing.State == "fetching" {
		cp := *existing
		ph.mu.Unlock()
		return cp, nil
	}
	fetcher := ph.fetcher
	if fetcher == nil {
		// Ticket 02 wires the WebDAV streaming Lazy Asset Fetch service through
		// App.EnsureNodeAssets; use it when a remote is configured.
		if cfg, ok, cfgErr := st.app.WebDAVConfig(); cfgErr == nil && ok && strings.TrimSpace(cfg.RemoteURL) != "" {
			sess := st
			fetcher = func(fetchCtx context.Context, nodeID, _ string, progress func(int64, int64)) error {
				err := sess.app.EnsureNodeAssets(fetchCtx, nodeID, func(p websync.AssetFetchProgress) {
					if progress != nil {
						progress(p.BytesDownloaded, p.TotalBytes)
					}
				})
				if errors.Is(err, websync.ErrNotConfigured) {
					return ErrAssetFetchUnavailable
				}
				return err
			}
		}
	}
	if fetcher == nil {
		status := AssetFetchStatus{
			NodeID: node.ID, AssetID: assetID, State: "unavailable",
			Error: ErrAssetFetchUnavailable.Error(),
		}
		ph.fetchStatus[node.ID] = &status
		cp := status
		ph.mu.Unlock()
		return cp, ErrAssetFetchUnavailable
	}
	if assetID == "" {
		status := AssetFetchStatus{NodeID: node.ID, State: "error", Error: "node has no blob asset"}
		ph.fetchStatus[node.ID] = &status
		cp := status
		ph.mu.Unlock()
		return cp, errors.New("desktop: node has no blob asset to fetch")
	}
	fetchCtx, cancel := context.WithCancel(context.Background())
	status := AssetFetchStatus{
		NodeID: node.ID, AssetID: assetID, State: "fetching",
		TotalBytes: node.Blob.ByteSize,
	}
	ph.fetchStatus[node.ID] = &status
	ph.fetchCancel[node.ID] = cancel
	cp := status
	ph.mu.Unlock()

	go func() {
		err := fetcher(fetchCtx, node.ID, assetID, func(downloaded, total int64) {
			ph.mu.Lock()
			if cur := ph.fetchStatus[node.ID]; cur != nil {
				cur.BytesDownloaded = downloaded
				if total > 0 {
					cur.TotalBytes = total
				}
				if cur.TotalBytes > 0 {
					cur.Progress = float64(cur.BytesDownloaded) / float64(cur.TotalBytes)
				}
			}
			ph.mu.Unlock()
		})
		ph.mu.Lock()
		cur := ph.fetchStatus[node.ID]
		if cur != nil {
			if errors.Is(err, context.Canceled) || fetchCtx.Err() != nil {
				cur.State = "cancelled"
				cur.Error = ""
			} else if err != nil {
				cur.State = "error"
				cur.Error = err.Error()
			} else {
				cur.State = "ready"
				cur.AssetReady = true
				cur.Progress = 1
				cur.Error = ""
			}
		}
		delete(ph.fetchCancel, node.ID)
		ph.mu.Unlock()
		if err == nil {
			if v := st.app.ActiveVault(); v != nil {
				v.NotifyAssetAvailable(context.Background(), assetID)
			}
			st.markTabAssetReady(node.ID, true)
		}
	}()
	return cp, nil
}

func (st *ShellState) markTabAssetReady(nodeID string, ready bool) {
	if st == nil || nodeID == "" {
		return
	}
	changed := false
	st.tabMu.Lock()
	if rec := st.findTabByDocLocked(nodeID); rec != nil && rec.AssetReady != ready {
		rec.AssetReady = ready
		changed = true
	}
	st.tabMu.Unlock()
	if changed {
		st.publishTabs()
	}
}

// GetAssetFetchStatus returns the current Lazy Asset Fetch status for a node.
func (st *ShellState) GetAssetFetchStatus(ctx context.Context, nodeID string) (AssetFetchStatus, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return AssetFetchStatus{}, errors.New("desktop: missing node id")
	}
	ph := st.pluginHostState()
	ph.mu.Lock()
	if cur := ph.fetchStatus[nodeID]; cur != nil {
		cp := *cur
		ph.mu.Unlock()
		return cp, nil
	}
	ph.mu.Unlock()
	node, v, err := st.nodeForAssetFetch(ctx, nodeID)
	if err != nil {
		return AssetFetchStatus{}, err
	}
	assetID := ""
	if node.Blob != nil {
		assetID = node.Blob.AssetID
	}
	if nodeAssetReady(v, node) {
		return AssetFetchStatus{
			NodeID: node.ID, AssetID: assetID, State: "ready",
			AssetReady: true, Progress: 1,
		}, nil
	}
	return AssetFetchStatus{
		NodeID: node.ID, AssetID: assetID, State: "idle",
		TotalBytes: func() int64 {
			if node.Blob != nil {
				return node.Blob.ByteSize
			}
			return 0
		}(),
	}, nil
}

// CancelNodeAssetFetch cancels an in-progress Lazy Asset Fetch for a node.
func (st *ShellState) CancelNodeAssetFetch(_ context.Context, nodeID string) error {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return errors.New("desktop: missing node id")
	}
	ph := st.pluginHostState()
	ph.mu.Lock()
	cancel := ph.fetchCancel[nodeID]
	if cur := ph.fetchStatus[nodeID]; cur != nil && cur.State == "fetching" {
		cur.State = "cancelled"
	}
	delete(ph.fetchCancel, nodeID)
	ph.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// UpdateTabViewState persists arbitrary Document Plugin view state for a tab.
func (b *HostBridge) UpdateTabViewState(ctx context.Context, docID string, viewState map[string]any) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.UpdateTabViewState(ctx, docID, viewState)
}

// FetchNodeAsset starts a Lazy Asset Fetch for a node (HostBridge IPC).
func (b *HostBridge) FetchNodeAsset(ctx context.Context, nodeID string) (AssetFetchStatus, error) {
	if b == nil || b.state == nil {
		return AssetFetchStatus{}, errors.New("desktop: missing shell state")
	}
	return b.state.FetchNodeAsset(ctx, nodeID)
}

// GetAssetFetchStatus polls a Lazy Asset Fetch (HostBridge IPC).
func (b *HostBridge) GetAssetFetchStatus(ctx context.Context, nodeID string) (AssetFetchStatus, error) {
	if b == nil || b.state == nil {
		return AssetFetchStatus{}, errors.New("desktop: missing shell state")
	}
	return b.state.GetAssetFetchStatus(ctx, nodeID)
}

// CancelNodeAssetFetch cancels a Lazy Asset Fetch (HostBridge IPC).
func (b *HostBridge) CancelNodeAssetFetch(ctx context.Context, nodeID string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.CancelNodeAssetFetch(ctx, nodeID)
}

// DroppedFilePayload carries one file dropped onto the main WebView from the
// frontend host drop router into the Go file intake path.
type DroppedFilePayload struct {
	Filename   string `json:"filename"`
	MediaType  string `json:"media_type"`
	DataBase64 string `json:"data_base64"`
}

// ImportDroppedFilesResult reports nodes created from dropped files.
type ImportDroppedFilesResult struct {
	NodeIDs []string `json:"node_ids"`
	Errors  []string `json:"errors,omitempty"`
}

// ImportDroppedFiles routes dropped files through Go into first-class nodes:
// .md creates a markdown node, .drawing.json creates a drawing node, and all
// other files create generic file nodes with their original bytes preserved as
// content-addressed blob assets.
func (b *HostBridge) ImportDroppedFiles(ctx context.Context, files []DroppedFilePayload) (ImportDroppedFilesResult, error) {
	if b == nil || b.state == nil {
		return ImportDroppedFilesResult{}, errors.New("desktop: missing shell state")
	}
	st := b.state
	v := st.app.ActiveVault()
	if v == nil {
		return ImportDroppedFilesResult{}, app.ErrNoActiveVault
	}
	if len(files) == 0 {
		return ImportDroppedFilesResult{}, errors.New("desktop: no dropped files")
	}
	var res ImportDroppedFilesResult
	for _, file := range files {
		name := strings.TrimSpace(filepath.Base(file.Filename))
		if name == "" || name == "." || name == string(filepath.Separator) {
			res.Errors = append(res.Errors, "invalid filename")
			continue
		}
		encoded := strings.TrimSpace(file.DataBase64)
		if encoded == "" {
			res.Errors = append(res.Errors, name+": missing file data")
			continue
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			res.Errors = append(res.Errors, name+": invalid base64")
			continue
		}
		mimeType := strings.TrimSpace(file.MediaType)
		if mimeType == "" {
			mimeType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		docType := vault.DocTypeFile
		lower := strings.ToLower(name)
		switch {
		case strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown"):
			docType = vault.DocTypeMarkdown
			if file.MediaType == "" {
				mimeType = "text/markdown"
			}
		case strings.HasSuffix(lower, ".drawing.json"):
			docType = vault.DocTypeDrawing
			if file.MediaType == "" {
				mimeType = "application/vnd.drawing-board.view+json"
			}
		}
		title := strings.TrimSuffix(name, filepath.Ext(name))
		if strings.HasSuffix(strings.ToLower(name), ".drawing.json") {
			title = strings.TrimSuffix(name, ".drawing.json")
		}
		if title == "" {
			title = name
		}
		if docType == vault.DocTypeDrawing {
			node, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
				Title:      title,
				Filename:   name,
				SchemaData: data,
			})
			if err != nil {
				res.Errors = append(res.Errors, name+": "+err.Error())
				continue
			}
			res.NodeIDs = append(res.NodeIDs, node.ID)
			continue
		}
		rec, err := v.StoreBlobAsset(ctx, name, mimeType, data)
		if err != nil {
			res.Errors = append(res.Errors, name+": "+err.Error())
			continue
		}
		node, err := st.app.CreateNode(ctx, vault.CreateNodeInput{
			Kind:    vault.NodeKindDocument,
			DocType: docType,
			Title:   title,
			Blob: &vault.NodeBlob{
				AssetID:  rec.SHA256,
				Filename: name,
				MimeType: rec.MediaType,
				ByteSize: rec.ByteSize,
			},
		})
		if err != nil {
			res.Errors = append(res.Errors, name+": "+err.Error())
			continue
		}
		res.NodeIDs = append(res.NodeIDs, node.ID)
	}
	if len(res.NodeIDs) > 0 {
		status := fmt.Sprintf("Imported %d dropped file(s)", len(res.NodeIDs))
		_ = st.refresh(ctx, res.NodeIDs[0], status)
	} else if len(res.Errors) > 0 {
		st.setStatus("Dropped file import failed: " + res.Errors[0])
	}
	return res, nil
}
