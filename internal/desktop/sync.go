package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/secretstore"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

// SetSecretStore injects the credential store used for WebDAV passwords and
// AI provider API keys.
func (st *ShellState) SetSecretStore(store secretstore.Store) {
	if st == nil || st.app == nil || store == nil {
		return
	}
	st.app.SetSecretStore(store)
	st.aiMu.Lock()
	st.secretStore = store
	svc := st.aiService
	st.aiMu.Unlock()
	if svc != nil {
		svc.SetSecretStore(store)
	}
}

// SetSyncClock injects a deterministic clock for sync timers/debounce.
func (st *ShellState) SetSyncClock(clock websync.Clock) {
	if st == nil || st.app == nil {
		return
	}
	st.app.SetSyncClock(clock)
}

// SetSyncDebounce overrides the local-save push debounce.
func (st *ShellState) SetSyncDebounce(d time.Duration) {
	if st == nil || st.app == nil {
		return
	}
	st.app.SetSyncDebounce(d)
}

// SetSyncPollInterval overrides the background pull interval.
func (st *ShellState) SetSyncPollInterval(d time.Duration) {
	if st == nil || st.app == nil {
		return
	}
	st.app.SetSyncPollInterval(d)
}

// ConfigureWebDAV stores WebDAV settings (password via SecretStore) and binds
// the remote vault identity.
func (st *ShellState) ConfigureWebDAV(ctx context.Context, remoteURL, username, password string) (websync.Config, error) {
	if st == nil || st.app == nil {
		return websync.Config{}, errors.New("desktop: missing shell state")
	}
	cfg, err := st.app.ConfigureWebDAV(ctx, websync.WebDAVSettings{
		RemoteURL: remoteURL,
		Username:  username,
		Password:  password,
	})
	if err != nil {
		st.setStatusError(err)
		_ = st.refreshSyncState(ctx)
		return cfg, err
	}
	st.setStatus("WebDAV configured: " + cfg.RemoteURL)
	_ = st.refreshSyncState(ctx)
	return cfg, nil
}

// ConfirmWebDAVBind explicitly confirms binding despite mismatch/foreign files.
func (st *ShellState) ConfirmWebDAVBind(ctx context.Context) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	err := st.app.ConfirmWebDAVBind(ctx)
	if err != nil {
		st.setStatusError(err)
	} else {
		st.setStatus("WebDAV binding confirmed")
	}
	_ = st.refreshSyncState(ctx)
	return err
}

// SyncNow triggers an immediate sync cycle and refreshes workspace state.
func (st *ShellState) SyncNow(ctx context.Context) (websync.Result, error) {
	if st == nil || st.app == nil {
		return websync.Result{}, errors.New("desktop: missing shell state")
	}
	res, err := st.app.SyncNow(ctx)
	if err != nil {
		st.setStatusError(err)
	} else {
		st.setStatus(app.FormatSyncStatusText(res.Status))
	}
	_ = st.refreshSyncState(ctx)
	if err == nil {
		_ = st.refresh(ctx, "", "")
	}
	return res, err
}

// OnWindowFocus triggers a pull when the main window regains focus.
func (st *ShellState) OnWindowFocus(ctx context.Context) (websync.Result, error) {
	if st == nil || st.app == nil {
		return websync.Result{}, errors.New("desktop: missing shell state")
	}
	res, err := st.app.OnWindowFocus(ctx)
	if err == nil || !errors.Is(err, websync.ErrNotConfigured) {
		if err != nil {
			st.setStatusError(err)
		}
	}
	_ = st.refreshSyncState(ctx)
	if err == nil {
		_ = st.refresh(ctx, "", "")
	}
	return res, err
}

// StartSync starts background polling and the startup pull.
func (st *ShellState) StartSync(ctx context.Context) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	return st.app.StartSync(ctx)
}

// StopSync stops background sync timers.
func (st *ShellState) StopSync() {
	if st == nil || st.app == nil {
		return
	}
	st.app.StopSync()
}

// SyncStatus returns the current sync status snapshot.
func (st *ShellState) SyncStatus() websync.Status {
	if st == nil || st.app == nil {
		return websync.Status{State: "unconfigured"}
	}
	return st.app.SyncStatus()
}

// ListConflicts returns sync conflict metadata for the shell UI.
func (st *ShellState) ListConflicts(ctx context.Context) ([]websync.Conflict, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return st.app.ListConflicts(ctx)
}

func (st *ShellState) updateSyncSignals(status websync.Status) {
	if st == nil {
		return
	}
	st.syncStateMu.Lock()
	defer st.syncStateMu.Unlock()
	st.publish(func() {
		st.SyncState.Set(status.State)
		st.SyncRunning.Set(status.Running)
		st.SyncConflictCount.Set(status.Conflicts)
		st.SyncStatusText.Set(app.FormatSyncStatusText(status))
	})
}

func (st *ShellState) refreshSyncState(ctx context.Context) error {
	if st == nil || st.app == nil {
		return nil
	}
	st.syncStateMu.Lock()
	defer st.syncStateMu.Unlock()
	status := st.app.SyncStatus()
	conflicts, _ := st.app.ListConflicts(ctx)
	cfg, ok, _ := st.app.WebDAVConfig()
	pending := status.Conflicts
	if pending == 0 {
		pending = 0
		for _, c := range conflicts {
			if !c.Resolved {
				pending++
			}
		}
	}
	banner := ""
	if pending > 0 {
		banner = fmt.Sprintf("⚠ %d sync conflict(s) — click Conflicts to merge", pending)
	}
	st.publish(func() {
		st.SyncState.Set(status.State)
		st.SyncRunning.Set(status.Running)
		st.SyncConflictCount.Set(pending)
		st.SyncStatusText.Set(app.FormatSyncStatusText(status))
		st.SyncConflicts.Set(conflicts)
		st.ConflictBanner.Set(banner)
		if ok {
			st.WebDAVURLInput.Set(cfg.RemoteURL)
			st.WebDAVUsernameInput.Set(cfg.Username)
		}
		if st.app != nil {
			st.SyncAllOffline.Set(st.app.SyncAllOffline())
		}
	})
	return nil
}

// SetSyncAllOffline persists the "sync all offline copies" settings toggle.
func (st *ShellState) SetSyncAllOffline(ctx context.Context, enabled bool) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	err := st.app.SetSyncAllOffline(ctx, enabled)
	if err != nil {
		st.setStatusError(err)
	} else if enabled {
		st.setStatus("Sync all offline copies enabled")
	} else {
		st.setStatus("Sync all offline copies disabled")
	}
	if st.SyncAllOffline != nil {
		st.SyncAllOffline.Set(enabled)
	}
	_ = st.refreshSyncState(ctx)
	return err
}

// SetSyncAllOfflineFromUI applies the settings toggle from the native UI.
func (st *ShellState) SetSyncAllOfflineFromUI(enabled bool) {
	_ = st.SetSyncAllOffline(context.Background(), enabled)
}

// SetLazyAssetThreshold updates the Lazy Object Fetch hot-pull threshold in bytes.
func (st *ShellState) SetLazyAssetThreshold(ctx context.Context, bytes int64) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	return st.app.SetLazyObjectThreshold(ctx, bytes)
}

// EnsureNodeAssets lazily fetches any missing objects for nodeID on demand.
func (st *ShellState) EnsureNodeAssets(ctx context.Context, nodeID string, onProgress func(websync.ObjectFetchProgress)) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	return st.app.EnsureNodeObjects(ctx, nodeID, onProgress)
}

// FetchAsset lazily fetches one referenced object on demand.
func (st *ShellState) FetchAsset(ctx context.Context, objectID string, onProgress func(websync.ObjectFetchProgress)) (*vault.ObjectRecord, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return st.app.FetchObject(ctx, objectID, onProgress)
}

// RemoteAssetStates returns deferred remote-only object states.
func (st *ShellState) RemoteAssetStates(ctx context.Context) ([]vault.RemoteObjectState, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return st.app.RemoteObjectStates(ctx)
}

// SyncNowFromUI triggers a manual sync from the native sidebar button.
func (st *ShellState) SyncNowFromUI() {
	go func() {
		_, _ = st.SyncNow(context.Background())
	}()
}

// SaveWebDAVFromUI persists WebDAV settings from the settings dialog inputs.
func (st *ShellState) SaveWebDAVFromUI() {
	url := strings.TrimSpace(st.WebDAVURLInput.Peek())
	username := strings.TrimSpace(st.WebDAVUsernameInput.Peek())
	password := st.WebDAVPasswordInput.Peek()
	if url == "" {
		st.setStatus("Enter a WebDAV URL first")
		return
	}
	go func() {
		if _, err := st.ConfigureWebDAV(context.Background(), url, username, password); err == nil {
			st.publish(func() { st.WebDAVPasswordInput.Set("") })
		}
	}()
}

// ConfirmWebDAVBindFromUI confirms remote binding from the settings dialog.
func (st *ShellState) ConfirmWebDAVBindFromUI() {
	go func() {
		_ = st.ConfirmWebDAVBind(context.Background())
	}()
}

// PrepareRemoteWrite probes and flushes the WebView dirty buffer before a remote
// overwrite. dirty=true routes the sync engine to conflict handling.
func (st *ShellState) PrepareRemoteWrite(ctx context.Context, nodeID string) (bool, error) {
	if st == nil {
		return false, nil
	}
	nodeID = strings.TrimSpace(nodeID)
	st.tabMu.Lock()
	tab := st.findTabCopyByDocLocked(nodeID)
	active := st.activeTabCopyLocked()
	rt := st.editorRuntime
	st.tabMu.Unlock()
	if tab == nil {
		return false, nil
	}
	if active != nil && active.ID == tab.ID {
		status, err := st.ProbeDirtyBuffer(ctx)
		if err != nil {
			// Conservative: probe failure must never allow overwriting user input.
			return true, err
		}
		if !status.Dirty {
			return false, nil
		}
		// Flush uncommitted user input to local storage first so nothing is lost,
		// then report dirty so the engine stages the remote copy as a conflict.
		if _, ferr := st.FlushActive(ctx); ferr != nil {
			return true, ferr
		}
		return true, nil
	}
	if tab.Dirty {
		// Inactive tab has unflushed state that cannot be read from the single
		// WebView; conservatively treat as dirty conflict.
		_ = rt
		return true, nil
	}
	return false, nil
}

// HotRefreshRemoteNode applies a clean remote update to an open editor tab with
// replaceDocument(..., { preserveSelection: true, addToHistory: false, emitUpdate: false })
// semantics, without triggering a save loop.
func (st *ShellState) HotRefreshRemoteNode(ctx context.Context, node *vault.Node) error {
	if st == nil || node == nil {
		return nil
	}
	st.tabMu.Lock()
	tab := st.findTabByDocLocked(node.ID)
	var activeTab *tabRecord
	activeID := st.activeTabID
	rt := st.editorRuntime
	if tab != nil {
		cp := *tab
		activeTab = &cp
	}
	st.tabMu.Unlock()
	if tab == nil {
		return nil
	}
	if activeTab != nil && activeTab.ID == activeID && rt != nil {
		v := st.app.ActiveVault()
		meta := tabMetaForNode(v, node)
		var kdoc map[string]any
		if meta.DocType == string(vault.DocTypeKDoc) && v != nil {
			if k, kerr := v.ReadNodeKDoc(node); kerr == nil {
				kdoc = k
			}
		}
		var markdownText string
		if meta.DocType == string(vault.DocTypeMarkdown) && node.Payload != nil && meta.ObjectReady && v != nil {
			if _, data, rerr := v.ReadObjectBytes(ctx, node.Payload.ObjectID); rerr == nil {
				markdownText = string(data)
			}
		}
		var schemaJSON string
		if meta.DocType == string(vault.DocTypeDrawing) && node.Payload != nil && meta.ObjectReady && v != nil {
			if _, data, rerr := v.ReadObjectBytes(ctx, node.Payload.ObjectID); rerr == nil {
				schemaJSON = string(data)
			}
		}
		doc := ActiveNodePayload{
			HasDocument:  true,
			TabID:        activeTab.ID,
			DocID:        node.ID,
			Title:        node.Title,
			DocType:      meta.DocType,
			MimeType:     meta.MimeType,
			Filename:     meta.Filename,
			ObjectID:     meta.ObjectID,
			ObjectReady:  meta.ObjectReady,
			Payload:      cloneObjectRef(node.Payload),
			Sidecars:     vault.CloneSidecars(node.Sidecars),
			Meta:         vault.CloneMeta(node.Meta),
			Anchor:       activeTab.Anchor,
			ViewMode:     activeTab.ViewMode,
			ScrollTop:    activeTab.ScrollTop,
			ViewState:    cloneViewState(activeTab.ViewState),
			Rev:          node.Rev,
			ContentHash:  node.ContentHash,
			Kdoc:         kdoc,
			MarkdownText: markdownText,
			SchemaJSON:   schemaJSON,
			Replace: &ReplaceDocumentOptions{
				PreserveSelection: true,
				AddToHistory:      false,
				EmitUpdate:        false,
			},
		}
		if node.Payload != nil && node.Payload.ObjectID != "" {
			doc.ObjectURL = "mygo://asset/" + node.Payload.ObjectID
		}
		if err := rt.ApplyDocument(ctx, doc); err != nil {
			return err
		}
	}
	// Update the persisted baseline only after the editor accepted the hot
	// refresh, so emitUpdate:false refreshes stay clean under baseline probing.
	st.tabMu.Lock()
	if rec := st.findTabByDocLocked(node.ID); rec != nil {
		rec.Title = node.Title
		rec.Rev = node.Rev
		rec.ContentHash = node.ContentHash
		rec.Dirty = false
	}
	st.tabMu.Unlock()
	st.publishTabs()
	return nil
}

// RemoteNodeRemoved closes an open tab after a remote physical deletion.
func (st *ShellState) RemoteNodeRemoved(ctx context.Context, nodeID string) error {
	if st == nil {
		return nil
	}
	st.tabMu.Lock()
	tab := st.findTabCopyByDocLocked(nodeID)
	st.tabMu.Unlock()
	if tab == nil {
		return nil
	}
	_, err := st.CloseTab(ctx, tab.ID)
	return err
}

// --- HostBridge WebDAV/sync IPC bindings ---

// WebDAVConfigRequest is the IPC settings payload.
type WebDAVConfigRequest struct {
	RemoteURL string `json:"remote_url"`
	Username  string `json:"username"`
	Password  string `json:"password"`
}

// SyncConfigInfo is the IPC-facing non-secret WebDAV config view.
type SyncConfigInfo struct {
	VaultID                 string `json:"vault_id"`
	RemoteURL               string `json:"remote_url"`
	Username                string `json:"username,omitempty"`
	SecretRef               string `json:"secret_ref,omitempty"`
	Bound                   bool   `json:"bound"`
	Configured              bool   `json:"configured"`
	SyncAllOffline          bool   `json:"sync_all_offline,omitempty"`
	LazyAssetThresholdBytes int64  `json:"lazy_asset_threshold_bytes,omitempty"`
}

// SyncStatusInfo is the IPC-facing sync status/conflict indicator view.
type SyncStatusInfo struct {
	websync.Status
	ConflictCount int                `json:"conflict_count"`
	Conflicts     []websync.Conflict `json:"conflicts"`
	WebDAV        SyncConfigInfo     `json:"webdav"`
	UpdatedAt     time.Time          `json:"updated_at"`
}

// ConfigureWebDAV stores WebDAV settings and binds remote vault identity.
func (b *HostBridge) ConfigureWebDAV(ctx context.Context, req WebDAVConfigRequest) (SyncConfigInfo, error) {
	if b == nil || b.state == nil {
		return SyncConfigInfo{}, errors.New("desktop: missing shell state")
	}
	cfg, err := b.state.ConfigureWebDAV(ctx, req.RemoteURL, req.Username, req.Password)
	if err != nil {
		return configInfoFrom(cfg, true), err
	}
	return configInfoFrom(cfg, true), nil
}

// ConfirmWebDAVBind explicitly confirms remote identity binding.
func (b *HostBridge) ConfirmWebDAVBind(ctx context.Context) (SyncStatusInfo, error) {
	if b == nil || b.state == nil {
		return SyncStatusInfo{}, errors.New("desktop: missing shell state")
	}
	if err := b.state.ConfirmWebDAVBind(ctx); err != nil {
		return b.GetSyncStatus(ctx)
	}
	return b.GetSyncStatus(ctx)
}

// SetSyncAllOffline persists the "sync all offline copies" toggle.
func (b *HostBridge) SetSyncAllOffline(ctx context.Context, enabled bool) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.SetSyncAllOffline(ctx, enabled)
}

// SyncAllOffline reports whether the "sync all offline copies" toggle is on.
func (b *HostBridge) SyncAllOffline() bool {
	if b == nil || b.state == nil || b.state.app == nil {
		return false
	}
	return b.state.app.SyncAllOffline()
}

// SetLazyAssetThreshold updates the Lazy Asset Fetch hot-pull threshold in bytes.
func (b *HostBridge) SetLazyAssetThreshold(ctx context.Context, bytes int64) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.SetLazyAssetThreshold(ctx, bytes)
}

// LazyAssetThreshold returns the active Lazy Object Fetch threshold in bytes.
func (b *HostBridge) LazyAssetThreshold() int64 {
	if b == nil || b.state == nil || b.state.app == nil {
		return websync.DefaultLazyObjectThreshold
	}
	return b.state.app.LazyObjectThreshold()
}

// FetchAsset lazily fetches one referenced object on demand.
func (b *HostBridge) FetchAsset(ctx context.Context, objectID string) (vault.ObjectRecord, error) {
	if b == nil || b.state == nil {
		return vault.ObjectRecord{}, errors.New("desktop: missing shell state")
	}
	rec, err := b.state.FetchAsset(ctx, objectID, nil)
	if err != nil || rec == nil {
		return vault.ObjectRecord{}, err
	}
	return *rec, nil
}

// EnsureNodeAssets lazily fetches any missing objects for nodeID on demand.
func (b *HostBridge) EnsureNodeAssets(ctx context.Context, nodeID string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.EnsureNodeAssets(ctx, nodeID, nil)
}

// ListRemoteAssetStates returns deferred remote-only object states.
func (b *HostBridge) ListRemoteAssetStates(ctx context.Context) ([]vault.RemoteObjectState, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.RemoteAssetStates(ctx)
}

// SyncNow triggers a manual sync cycle.
func (b *HostBridge) SyncNow(ctx context.Context) (SyncStatusInfo, error) {
	if b == nil || b.state == nil {
		return SyncStatusInfo{}, errors.New("desktop: missing shell state")
	}
	if _, err := b.state.SyncNow(ctx); err != nil {
		info, _ := b.GetSyncStatus(ctx)
		return info, err
	}
	return b.GetSyncStatus(ctx)
}

// GetSyncStatus returns sync status, conflict indicators and non-secret config.
func (b *HostBridge) GetSyncStatus(ctx context.Context) (SyncStatusInfo, error) {
	if b == nil || b.state == nil {
		return SyncStatusInfo{}, errors.New("desktop: missing shell state")
	}
	status := b.state.SyncStatus()
	conflicts, _ := b.state.ListConflicts(ctx)
	var cfg websync.Config
	ok := false
	if b.state.app != nil {
		cfg, ok, _ = b.state.app.WebDAVConfig()
	}
	info := SyncStatusInfo{
		Status:        status,
		ConflictCount: status.Conflicts,
		Conflicts:     conflicts,
		WebDAV:        configInfoFrom(cfg, ok),
		UpdatedAt:     time.Now().UTC(),
	}
	if info.ConflictCount == 0 {
		pending := 0
		for _, c := range conflicts {
			if !c.Resolved {
				pending++
			}
		}
		info.ConflictCount = pending
	}
	return info, nil
}

// GetWebDAVConfig returns the persisted non-secret WebDAV config.
func (b *HostBridge) GetWebDAVConfig(ctx context.Context) (SyncConfigInfo, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return SyncConfigInfo{}, errors.New("desktop: missing shell state")
	}
	cfg, ok, err := b.state.app.WebDAVConfig()
	if err != nil {
		return SyncConfigInfo{}, err
	}
	return configInfoFrom(cfg, ok), nil
}

// ListConflicts returns conflict records for UI/MCP consumers.
func (b *HostBridge) ListConflicts(ctx context.Context) ([]websync.Conflict, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.ListConflicts(ctx)
}

func configInfoFrom(cfg websync.Config, configured bool) SyncConfigInfo {
	threshold := cfg.LazyObjectThresholdBytes
	if threshold <= 0 {
		threshold = websync.DefaultLazyObjectThreshold
	}
	return SyncConfigInfo{
		VaultID:                 cfg.VaultID,
		RemoteURL:               cfg.RemoteURL,
		Username:                cfg.Username,
		SecretRef:               cfg.SecretRef,
		Bound:                   cfg.Bound,
		Configured:              configured && cfg.RemoteURL != "",
		SyncAllOffline:          cfg.SyncAllOffline,
		LazyAssetThresholdBytes: threshold,
	}
}
