package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
)

// SetSecretStore injects the credential store used for WebDAV passwords and
// AI provider API keys.
func (a *App) SetSecretStore(store secretstore.Store) {
	if a == nil || store == nil {
		return
	}
	a.syncMu.Lock()
	a.secretStore = store
	a.syncMu.Unlock()
	a.recreateEngine()
}

// SecretStore returns the app's configured credential store (never nil for an
// App created with New).
func (a *App) SecretStore() secretstore.Store {
	if a == nil {
		return nil
	}
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	return a.secretStore
}

// SetSyncClock injects a deterministic clock for sync debounce/polling.
func (a *App) SetSyncClock(clock websync.Clock) {
	if a == nil || clock == nil {
		return
	}
	a.syncMu.Lock()
	a.syncClock = clock
	a.syncMu.Unlock()
	a.recreateEngine()
}

// SetHTTPClient injects the HTTP client used for WebDAV requests.
func (a *App) SetHTTPClient(hc *http.Client) {
	if a == nil {
		return
	}
	a.syncMu.Lock()
	a.httpClient = hc
	a.syncMu.Unlock()
	a.recreateEngine()
}

// SetSyncDebounce overrides the local-save push debounce.
func (a *App) SetSyncDebounce(d time.Duration) {
	if a == nil {
		return
	}
	a.syncMu.Lock()
	a.debounceDelay = d
	a.syncMu.Unlock()
	a.recreateEngine()
}

// SetSyncPollInterval overrides the background pull interval.
func (a *App) SetSyncPollInterval(d time.Duration) {
	if a == nil {
		return
	}
	a.syncMu.Lock()
	a.pollInterval = d
	a.syncMu.Unlock()
	a.recreateEngine()
}

// SetSyncGuard injects the editor dirty-probe guard and hot-refresh refresher.
func (a *App) SetSyncGuard(guard websync.HostGuard, refresher websync.HotRefresher) {
	if a == nil {
		return
	}
	a.syncMu.Lock()
	a.guard = guard
	a.refresher = refresher
	a.syncMu.Unlock()
	a.recreateEngine()
}

func (a *App) recreateEngine() {
	v := a.ActiveVault()
	if v == nil {
		return
	}
	a.closeEngineFor(v)
	_, _ = a.ensureEngine()
}

func (a *App) closeEngineFor(v *vault.Vault) {
	a.syncMu.Lock()
	if a.engine != nil && (v == nil || a.engineVault == v) {
		_ = a.engine.Close()
		a.engine = nil
		a.engineVault = nil
	}
	a.syncMu.Unlock()
}

func (a *App) ensureEngine() (*websync.Engine, error) {
	v := a.ActiveVault()
	if v == nil {
		return nil, ErrNoActiveVault
	}
	a.syncMu.Lock()
	if a.engine != nil && a.engineVault == v {
		eng := a.engine
		a.syncMu.Unlock()
		return eng, nil
	}
	if a.engine != nil {
		_ = a.engine.Close()
		a.engine = nil
		a.engineVault = nil
	}
	store := a.secretStore
	if store == nil {
		store = secretstore.NewMemoryStore()
	}
	clock := a.syncClock
	if clock == nil {
		clock = websync.SystemClock{}
	}
	eng, err := websync.NewEngine(websync.Options{
		Vault:         v,
		SecretStore:   store,
		Clock:         clock,
		HTTPClient:    a.httpClient,
		DebounceDelay: a.debounceDelay,
		PollInterval:  a.pollInterval,
		Guard:         a.guard,
		Refresher:     a.refresher,
		OnEvent:       a.dispatchSyncEvent,
		OnStatus:      a.dispatchSyncStatus,
	})
	if err != nil {
		a.syncMu.Unlock()
		return nil, err
	}
	a.engine = eng
	a.engineVault = v
	started := a.syncStarted
	startCtx := a.syncCtx
	a.syncMu.Unlock()
	if started {
		if startCtx == nil {
			startCtx = context.Background()
		}
		_ = eng.Start(startCtx)
	}
	return eng, nil
}

// SyncEngine returns the active sync engine, creating it if needed.
func (a *App) SyncEngine() (*websync.Engine, error) {
	return a.ensureEngine()
}

func (a *App) dispatchSyncEvent(ev websync.Event) {
	a.listenersMu.Lock()
	listeners := append([]func(websync.Event){}, a.eventListeners...)
	a.listenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(ev)
		}
	}
}

func (a *App) dispatchSyncStatus(st websync.Status) {
	a.listenersMu.Lock()
	listeners := append([]func(websync.Status){}, a.statusListeners...)
	a.listenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(st)
		}
	}
}

// SubscribeSyncEvents registers a listener for engine sync events.
func (a *App) SubscribeSyncEvents(fn func(websync.Event)) func() {
	if a == nil || fn == nil {
		return func() {}
	}
	a.listenersMu.Lock()
	idx := len(a.eventListeners)
	a.eventListeners = append(a.eventListeners, fn)
	a.listenersMu.Unlock()
	return func() {
		a.listenersMu.Lock()
		if idx < len(a.eventListeners) {
			a.eventListeners[idx] = nil
		}
		a.listenersMu.Unlock()
	}
}

// SubscribeSyncStatus registers a listener for sync status snapshots.
func (a *App) SubscribeSyncStatus(fn func(websync.Status)) func() {
	if a == nil || fn == nil {
		return func() {}
	}
	a.listenersMu.Lock()
	idx := len(a.statusListeners)
	a.statusListeners = append(a.statusListeners, fn)
	a.listenersMu.Unlock()
	return func() {
		a.listenersMu.Lock()
		if idx < len(a.statusListeners) {
			a.statusListeners[idx] = nil
		}
		a.listenersMu.Unlock()
	}
}

// ConfigureWebDAV stores credentials (password via SecretStore) and persists
// the non-secret WebDAV config, then verifies/binds remote vault identity.
func (a *App) ConfigureWebDAV(ctx context.Context, settings websync.WebDAVSettings) (websync.Config, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return websync.Config{}, err
	}
	cfg, err := eng.Configure(ctx, settings)
	if err != nil {
		return websync.Config{}, err
	}
	if _, berr := eng.BindRemote(ctx, false); berr != nil {
		return cfg, berr
	}
	if latest, ok := eng.Config(); ok {
		cfg = latest
	}
	return cfg, nil
}

// ConfirmWebDAVBind explicitly confirms binding despite vault_id mismatch or
// foreign files in the remote directory.
func (a *App) ConfirmWebDAVBind(ctx context.Context) error {
	eng, err := a.ensureEngine()
	if err != nil {
		return err
	}
	_, err = eng.BindRemote(ctx, true)
	return err
}

// WebDAVConfig returns the active vault's persisted non-secret sync config.
func (a *App) WebDAVConfig() (websync.Config, bool, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		if errors.Is(err, ErrNoActiveVault) {
			return websync.Config{}, false, nil
		}
		return websync.Config{}, false, err
	}
	cfg, ok := eng.Config()
	return cfg, ok, nil
}

// SyncNow triggers an immediate pull+push sync cycle (manual/MCP entrypoint).
func (a *App) SyncNow(ctx context.Context) (websync.Result, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return websync.Result{}, err
	}
	return eng.Sync(ctx, websync.TriggerManual)
}

// TriggerSync is an alias for SyncNow used by later MCP surfaces.
func (a *App) TriggerSync(ctx context.Context) (websync.Result, error) {
	return a.SyncNow(ctx)
}

// OnWindowFocus triggers a pull when the main window regains focus.
func (a *App) OnWindowFocus(ctx context.Context) (websync.Result, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return websync.Result{}, err
	}
	return eng.Sync(ctx, websync.TriggerFocus)
}

// StartSync starts the background ticker and startup pull. Calling it before a
// vault is active records the request so the next opened/created vault starts
// syncing automatically.
func (a *App) StartSync(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	a.syncMu.Lock()
	a.syncStarted = true
	a.syncCtx = ctx
	a.syncMu.Unlock()
	if a.ActiveVault() == nil {
		return nil
	}
	eng, err := a.ensureEngine()
	if err != nil {
		return err
	}
	return eng.Start(ctx)
}

// StopSync stops background sync timers and disables auto-start.
func (a *App) StopSync() {
	a.syncMu.Lock()
	a.syncStarted = false
	a.syncCtx = nil
	eng := a.engine
	a.syncMu.Unlock()
	if eng != nil {
		eng.Stop()
	}
}

// SyncStatus returns the current sync status snapshot.
func (a *App) SyncStatus() websync.Status {
	v := a.ActiveVault()
	if v == nil {
		return websync.Status{State: "unconfigured"}
	}
	eng, err := a.ensureEngine()
	if err != nil {
		return websync.Status{State: "error", LastError: err.Error()}
	}
	return eng.Status()
}

// ListConflicts returns all sync conflict metadata records (for ticket 07 UI).
func (a *App) ListConflicts(ctx context.Context) ([]websync.Conflict, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	return eng.ListConflicts(ctx)
}

// GetConflictForNode returns the pending conflict for a node.
func (a *App) GetConflictForNode(ctx context.Context, nodeID string) (*websync.Conflict, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	return eng.GetConflictForNode(ctx, nodeID)
}

// LoadConflictRemoteNode loads/validates the staged remote envelope for a conflict.
func (a *App) LoadConflictRemoteNode(ctx context.Context, c websync.Conflict) (*vault.Node, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	return eng.LoadConflictRemoteNode(ctx, c)
}

// ClearConflict removes a resolved conflict record and staged remote copy.
func (a *App) ClearConflict(ctx context.Context, conflictID string) error {
	eng, err := a.ensureEngine()
	if err != nil {
		return err
	}
	return eng.ClearConflict(ctx, conflictID)
}

// ConflictStagedPath returns the absolute staged remote file path.
func (a *App) ConflictStagedPath(c websync.Conflict) string {
	eng, err := a.ensureEngine()
	if err != nil {
		return ""
	}
	return eng.ConflictStagedPath(c)
}

// ConflictsDir returns the active vault's conflict staging directory.
func (a *App) ConflictsDir() string {
	eng, err := a.ensureEngine()
	if err != nil {
		return ""
	}
	return eng.ConflictsDir()
}

// FetchObject streams one referenced object from WebDAV into the vault (no-op
// when already local), reporting progress and honoring ctx cancellation.
func (a *App) FetchObject(ctx context.Context, objectID string, onProgress func(websync.ObjectFetchProgress)) (*vault.ObjectRecord, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	return eng.FetchObject(ctx, objectID, onProgress)
}

// EnsureNodeObjects downloads any missing objects referenced by nodeID on demand
// (Lazy Object Fetch when opening a node).
func (a *App) EnsureNodeObjects(ctx context.Context, nodeID string, onProgress func(websync.ObjectFetchProgress)) error {
	eng, err := a.ensureEngine()
	if err != nil {
		return err
	}
	return eng.EnsureNodeObjects(ctx, nodeID, onProgress)
}

// RemoteObjectStates returns deferred remote-only object states recorded locally.
func (a *App) RemoteObjectStates(ctx context.Context) ([]vault.RemoteObjectState, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	return eng.RemoteObjectStates(ctx)
}

// SetSyncAllOffline persists the "sync all offline copies" setting.
func (a *App) SetSyncAllOffline(ctx context.Context, enabled bool) error {
	eng, err := a.ensureEngine()
	if err != nil {
		return err
	}
	return eng.SetSyncAllOffline(ctx, enabled)
}

// SyncAllOffline reports whether the "sync all offline copies" toggle is on.
func (a *App) SyncAllOffline() bool {
	eng, err := a.ensureEngine()
	if err != nil {
		return false
	}
	return eng.SyncAllOffline()
}

// SetLazyObjectThreshold updates the Lazy Object Fetch hot-pull threshold in bytes.
func (a *App) SetLazyObjectThreshold(ctx context.Context, bytes int64) error {
	eng, err := a.ensureEngine()
	if err != nil {
		return err
	}
	return eng.SetLazyObjectThreshold(ctx, bytes)
}

// LazyObjectThreshold returns the active Lazy Object Fetch threshold in bytes.
func (a *App) LazyObjectThreshold() int64 {
	eng, err := a.ensureEngine()
	if err != nil {
		return websync.DefaultLazyObjectThreshold
	}
	return eng.LazyObjectThreshold()
}

// HasLocalObject reports whether objectID is already available locally.
func (a *App) HasLocalObject(ctx context.Context, objectID string) bool {
	v := a.ActiveVault()
	if v == nil {
		return false
	}
	return v.HasLocalObject(ctx, objectID)
}

// FormatSyncStatusText renders a compact status string for UI/host surfaces.
func FormatSyncStatusText(st websync.Status) string {
	if !st.Configured {
		return "Sync: not configured"
	}
	if st.Running {
		return "Sync: syncing..."
	}
	text := "Sync: " + st.State
	if st.Conflicts > 0 {
		text += fmt.Sprintf(" (%d conflicts)", st.Conflicts)
	}
	if st.LastError != "" {
		text += " - " + st.LastError
	}
	return text
}
