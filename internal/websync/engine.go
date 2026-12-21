package websync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer/nativepkg"
	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
)

var (
	// ErrNotConfigured indicates WebDAV sync is not configured for the vault.
	ErrNotConfigured = errors.New("websync: not configured")
	// ErrVaultIDMismatch blocks syncing when the remote vault.json vault_id differs.
	ErrVaultIDMismatch = errors.New("websync: remote vault_id mismatch")
	// ErrForeignRemote blocks first binding when the remote directory is non-empty
	// without a matching vault.json and requires explicit confirmation.
	ErrForeignRemote = errors.New("websync: remote directory contains foreign files")
)

// Trigger identifies what started a sync cycle.
type Trigger string

const (
	TriggerManual   Trigger = "manual"
	TriggerStartup  Trigger = "startup"
	TriggerFocus    Trigger = "focus"
	TriggerTicker   Trigger = "ticker"
	TriggerDebounce Trigger = "debounce"
)

// EventType classifies sync status events consumed by the UI and ticket 07.
type EventType string

const (
	EventSyncStarted      EventType = "sync_started"
	EventSyncFinished     EventType = "sync_finished"
	EventPush             EventType = "push"
	EventPull             EventType = "pull"
	EventRemoteDelete     EventType = "remote_delete"
	EventPseudoConflict   EventType = "pseudo_conflict"
	EventConflict         EventType = "conflict"
	EventBlocked          EventType = "blocked"
	EventConflictResolved EventType = "conflict_resolved"
	EventError            EventType = "error"
)

// Status is the sync status snapshot exposed through UI/MCP APIs.
type Status struct {
	Configured  bool       `json:"configured"`
	Bound       bool       `json:"bound"`
	Running     bool       `json:"running"`
	State       string     `json:"state"`
	LastTrigger Trigger    `json:"last_trigger,omitempty"`
	LastSyncAt  *time.Time `json:"last_sync_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	RemoteURL   string     `json:"remote_url,omitempty"`
	Pushed      int        `json:"pushed"`
	Pulled      int        `json:"pulled"`
	Removed     int        `json:"removed"`
	Conflicts   int        `json:"conflicts"`
	Purged      int        `json:"purged,omitempty"`
}

// Result summarizes one sync cycle.
type Result struct {
	Trigger         Trigger       `json:"trigger"`
	Pushed          int           `json:"pushed"`
	Pulled          int           `json:"pulled"`
	Removed         int           `json:"removed"`
	Conflicts       int           `json:"conflicts"`
	Purged          int           `json:"purged,omitempty"`
	PseudoConflicts int           `json:"pseudo_conflicts"`
	AssetsUploaded  int           `json:"assets_uploaded"`
	Duration        time.Duration `json:"duration"`
	Status          Status        `json:"status"`
}

// Event is a typed sync status event.
type Event struct {
	Type     EventType `json:"type"`
	NodeID   string    `json:"node_id,omitempty"`
	Conflict *Conflict `json:"conflict,omitempty"`
	Message  string    `json:"message,omitempty"`
	Error    string    `json:"error,omitempty"`
	At       time.Time `json:"at"`
	Status   Status    `json:"status"`
}

// HostGuard intercepts remote overwrites before touching an open editor.
type HostGuard interface {
	// PrepareRemoteWrite probes (and flushes) the open editor buffer for nodeID.
	// dirty=true means uncommitted local input exists: the caller must treat the
	// remote update as a local change and go to conflict handling instead of
	// overwriting the document.
	PrepareRemoteWrite(ctx context.Context, nodeID string) (dirty bool, err error)
}

// HotRefresher applies remote updates/removals to an open editor tab.
type HotRefresher interface {
	HotRefreshRemoteNode(ctx context.Context, node *vault.Node) error
	RemoteNodeRemoved(ctx context.Context, nodeID string) error
}

// BindResult reports remote vault identity binding outcome.
type BindResult struct {
	VaultID          string `json:"vault_id"`
	RemoteVaultID    string `json:"remote_vault_id,omitempty"`
	Initialized      bool   `json:"initialized"`
	RemoteWasEmpty   bool   `json:"remote_was_empty"`
	UsedConfirmation bool   `json:"used_confirmation,omitempty"`
}

// Options configures a sync Engine.
type Options struct {
	Vault       *vault.Vault
	SecretStore secretstore.Store
	Clock       Clock
	HTTPClient  *http.Client
	// Cipher optionally overrides the vault's configured BlobCipher. When nil,
	// the engine uses Vault.Cipher() (NoopCipher unless configured via
	// vault.WithCipher) for all WebDAV transfer and conflict staging.
	Cipher        vault.BlobCipher
	DebounceDelay time.Duration
	PollInterval  time.Duration
	Guard         HostGuard
	Refresher     HotRefresher
	ConfigPath    string
	OnEvent       func(Event)
	OnStatus      func(Status)
}

type syncCall struct {
	done chan struct{}
	res  Result
	err  error
}

// Engine implements the incremental bidirectional WebDAV sync state machine.
type Engine struct {
	vault         *vault.Vault
	secretStore   secretstore.Store
	clock         Clock
	hc            *http.Client
	cipher        vault.BlobCipher
	debounceDelay time.Duration
	pollInterval  time.Duration
	guard         HostGuard
	refresher     HotRefresher
	configStore   *ConfigStore
	conflicts     *ConflictStore

	mu              sync.Mutex
	config          Config
	hasConfig       bool
	client          *Client
	assetsEnsured   map[string]bool
	remoteAssetDirs map[string]map[string]string
	status          Status

	listenersMu     sync.Mutex
	eventListeners  []func(Event)
	statusListeners []func(Status)

	runMu    sync.Mutex
	inflight *syncCall

	debounceMu    sync.Mutex
	debounceTimer Timer
	debounceEpoch uint64

	startMu     sync.Mutex
	started     bool
	startCancel context.CancelFunc
	startTicker Ticker

	unsub func()
}

// NewEngine constructs a sync engine for a vault. It loads persisted config (if
// any) and subscribes to local vault writes for debounced pushes.
func NewEngine(opts Options) (*Engine, error) {
	if opts.Vault == nil {
		return nil, errors.New("websync: missing vault")
	}
	clock := opts.Clock
	if clock == nil {
		clock = SystemClock{}
	}
	store := opts.SecretStore
	if store == nil {
		store = secretstore.NewMemoryStore()
	}
	explicitDebounce := opts.DebounceDelay > 0
	explicitPoll := opts.PollInterval > 0
	debounce := opts.DebounceDelay
	if debounce <= 0 {
		debounce = DefaultDebounceDelay
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = DefaultPollInterval
	}
	cipher := opts.Cipher
	if cipher == nil {
		cipher = opts.Vault.Cipher()
		if cipher == nil {
			cipher = vault.NoopCipher{}
		}
	}
	cfgPath := opts.ConfigPath
	if strings.TrimSpace(cfgPath) == "" {
		cfgPath = DefaultConfigPath(opts.Vault)
	}
	e := &Engine{
		vault:           opts.Vault,
		secretStore:     store,
		clock:           clock,
		hc:              opts.HTTPClient,
		cipher:          cipher,
		debounceDelay:   debounce,
		pollInterval:    poll,
		guard:           opts.Guard,
		refresher:       opts.Refresher,
		configStore:     NewConfigStore(cfgPath),
		conflicts:       NewConflictStore(opts.Vault.Root(), cipher),
		assetsEnsured:   make(map[string]bool),
		remoteAssetDirs: make(map[string]map[string]string),
		status:          Status{State: "unconfigured"},
	}
	if opts.OnEvent != nil {
		e.eventListeners = append(e.eventListeners, opts.OnEvent)
	}
	if opts.OnStatus != nil {
		e.statusListeners = append(e.statusListeners, opts.OnStatus)
	}
	if cfg, ok, err := e.configStore.Load(); err != nil {
		return nil, err
	} else if ok && cfg.RemoteURL != "" && (cfg.VaultID == "" || cfg.VaultID == opts.Vault.Meta().VaultID) {
		e.config = cfg
		e.hasConfig = true
		if cfg.DebounceMillis > 0 && !explicitDebounce {
			e.debounceDelay = time.Duration(cfg.DebounceMillis) * time.Millisecond
		}
		if cfg.PollIntervalMillis > 0 && !explicitPoll {
			e.pollInterval = time.Duration(cfg.PollIntervalMillis) * time.Millisecond
		}
		pending := e.conflicts.PendingCount()
		e.status = Status{
			Configured: true,
			Bound:      cfg.Bound,
			State:      initialSyncState(pending),
			RemoteURL:  cfg.RemoteURL,
			Conflicts:  pending,
		}
	}
	e.unsub = opts.Vault.OnNodeChanged(func(nodeID string) {
		e.NotifyLocalChange(nodeID)
	})
	return e, nil
}

func initialSyncState(pending int) string {
	if pending > 0 {
		return "conflict"
	}
	return "idle"
}

// Close stops background sync and detaches the vault write listener.
func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.Stop()
	if e.unsub != nil {
		e.unsub()
		e.unsub = nil
	}
	return nil
}

// SubscribeEvents registers a listener for sync events.
func (e *Engine) SubscribeEvents(fn func(Event)) func() {
	if e == nil || fn == nil {
		return func() {}
	}
	e.listenersMu.Lock()
	idx := len(e.eventListeners)
	e.eventListeners = append(e.eventListeners, fn)
	e.listenersMu.Unlock()
	return func() {
		e.listenersMu.Lock()
		if idx < len(e.eventListeners) {
			e.eventListeners[idx] = nil
		}
		e.listenersMu.Unlock()
	}
}

// SubscribeStatus registers a listener for status snapshots.
func (e *Engine) SubscribeStatus(fn func(Status)) func() {
	if e == nil || fn == nil {
		return func() {}
	}
	e.listenersMu.Lock()
	idx := len(e.statusListeners)
	e.statusListeners = append(e.statusListeners, fn)
	e.listenersMu.Unlock()
	return func() {
		e.listenersMu.Lock()
		if idx < len(e.statusListeners) {
			e.statusListeners[idx] = nil
		}
		e.listenersMu.Unlock()
	}
}

func (e *Engine) updateStatus(mutate func(*Status)) Status {
	e.mu.Lock()
	if mutate != nil {
		mutate(&e.status)
	}
	st := e.status
	e.mu.Unlock()
	e.listenersMu.Lock()
	listeners := append([]func(Status){}, e.statusListeners...)
	e.listenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(st)
		}
	}
	return st
}

// Status returns a snapshot of the current sync status.
func (e *Engine) Status() Status {
	if e == nil {
		return Status{State: "unconfigured"}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

func (e *Engine) emit(ev Event) {
	if e == nil {
		return
	}
	if ev.At.IsZero() {
		ev.At = e.clock.Now().UTC()
	}
	ev.Status = e.Status()
	e.listenersMu.Lock()
	listeners := append([]func(Event){}, e.eventListeners...)
	e.listenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(ev)
		}
	}
}

func (e *Engine) getClient(ctx context.Context, cfg Config) (*Client, error) {
	e.mu.Lock()
	if e.client != nil {
		c := e.client
		e.mu.Unlock()
		return c, nil
	}
	secretRef := cfg.SecretRef
	if secretRef == "" {
		secretRef = WebDAVSecretRef(e.vault.Meta().VaultID, cfg.Username)
	}
	store := e.secretStore
	e.mu.Unlock()

	password := ""
	if secretRef != "" && store != nil {
		val, found, err := store.Get(ctx, secretRef)
		if err != nil {
			return nil, fmt.Errorf("websync: read password from secret store: %w", err)
		}
		if found {
			password = val
		}
	}
	c, err := NewClient(cfg.RemoteURL, cfg.Username, password, e.hc)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.client == nil {
		e.client = c
	}
	out := e.client
	e.mu.Unlock()
	return out, nil
}

// NotifyLocalChange schedules a debounced push after a local vault write.
func (e *Engine) NotifyLocalChange(nodeID string) {
	if e == nil {
		return
	}
	cfg, ok := e.Config()
	if !ok || strings.TrimSpace(cfg.RemoteURL) == "" {
		return
	}
	_ = nodeID
	delay := e.debounceDelay
	e.debounceMu.Lock()
	e.debounceEpoch++
	if e.debounceTimer != nil {
		e.debounceTimer.Stop()
	}
	e.debounceTimer = e.clock.AfterFunc(delay, func() {
		e.debounceMu.Lock()
		e.debounceTimer = nil
		e.debounceMu.Unlock()
		go func() {
			_, _ = e.Sync(context.Background(), TriggerDebounce)
		}()
	})
	e.debounceMu.Unlock()
}

// Start begins the 60s polling ticker and performs a startup pull.
func (e *Engine) Start(ctx context.Context) error {
	if e == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.startMu.Lock()
	if e.started {
		e.startMu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.started = true
	e.startCancel = cancel
	ticker := e.clock.NewTicker(e.pollInterval)
	e.startTicker = ticker
	e.startMu.Unlock()

	go func() {
		defer ticker.Stop()
		if cfg, ok := e.Config(); ok && strings.TrimSpace(cfg.RemoteURL) != "" {
			_, _ = e.Sync(runCtx, TriggerStartup)
		}
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C():
				_, _ = e.Sync(runCtx, TriggerTicker)
			}
		}
	}()
	return nil
}

// Stop stops the polling ticker, debounce timer and background startup loop.
func (e *Engine) Stop() {
	if e == nil {
		return
	}
	e.startMu.Lock()
	cancel := e.startCancel
	ticker := e.startTicker
	e.startCancel = nil
	e.startTicker = nil
	e.started = false
	e.startMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ticker != nil {
		ticker.Stop()
	}
	e.debounceMu.Lock()
	if e.debounceTimer != nil {
		e.debounceTimer.Stop()
		e.debounceTimer = nil
	}
	e.debounceMu.Unlock()
}

// Sync runs a single-flight sync cycle. Concurrent callers share the in-flight result.
func (e *Engine) Sync(ctx context.Context, trigger Trigger) (Result, error) {
	if e == nil {
		return Result{}, errors.New("websync: nil engine")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if trigger == "" {
		trigger = TriggerManual
	}
	e.runMu.Lock()
	if e.inflight != nil {
		call := e.inflight
		e.runMu.Unlock()
		select {
		case <-call.done:
			return call.res, call.err
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	call := &syncCall{done: make(chan struct{})}
	e.inflight = call
	e.runMu.Unlock()

	started := e.clock.Now()
	res, err := e.syncOnce(ctx, trigger)
	res.Trigger = trigger
	res.Duration = e.clock.Now().Sub(started)
	res.Status = e.Status()

	e.runMu.Lock()
	call.res = res
	call.err = err
	e.inflight = nil
	close(call.done)
	e.runMu.Unlock()
	return res, err
}

func (e *Engine) syncOnce(ctx context.Context, trigger Trigger) (res Result, err error) {
	e.debounceMu.Lock()
	startEpoch := e.debounceEpoch
	e.debounceMu.Unlock()
	e.mu.Lock()
	e.remoteAssetDirs = make(map[string]map[string]string)
	e.mu.Unlock()
	cfg, ok := e.Config()
	if !ok || strings.TrimSpace(cfg.RemoteURL) == "" {
		e.updateStatus(func(s *Status) {
			s.Configured = false
			s.State = "unconfigured"
			s.Running = false
		})
		return res, ErrNotConfigured
	}
	e.updateStatus(func(s *Status) {
		s.Configured = true
		s.RemoteURL = cfg.RemoteURL
		s.Running = true
		s.State = "syncing"
		s.LastTrigger = trigger
		s.LastError = ""
	})
	e.emit(Event{Type: EventSyncStarted})

	defer func() {
		now := e.clock.Now().UTC()
		pending := e.refreshConflictCount()
		state := "synced"
		if err != nil {
			switch {
			case errors.Is(err, ErrVaultIDMismatch), errors.Is(err, ErrForeignRemote):
				state = "blocked"
			case errors.Is(err, ErrNotConfigured):
				state = "unconfigured"
			default:
				state = "error"
			}
		} else if pending > 0 {
			state = "conflict"
		}
		st := e.updateStatus(func(s *Status) {
			s.Running = false
			s.LastSyncAt = &now
			s.Conflicts = pending
			s.Pushed = res.Pushed
			s.Pulled = res.Pulled
			s.Removed = res.Removed
			s.State = state
			if state == "blocked" {
				s.Bound = false
			}
			if err != nil {
				s.LastError = err.Error()
			}
		})
		if err != nil {
			evType := EventError
			if errors.Is(err, ErrVaultIDMismatch) || errors.Is(err, ErrForeignRemote) {
				evType = EventBlocked
			}
			e.emit(Event{Type: evType, Error: err.Error(), Status: st})
		} else {
			e.emit(Event{Type: EventSyncFinished, Status: st})
		}
	}()

	client, err := e.getClient(ctx, cfg)
	if err != nil {
		return res, err
	}
	if err := e.ensureRemoteIdentity(ctx, client); err != nil {
		return res, err
	}

	resources, perr := client.Propfind(ctx, "docs/", "1")
	if errors.Is(perr, ErrRemoteNotFound) {
		// Bypass the ensured cache: the remote collection was observed missing.
		if eerr := client.Mkcol(ctx, "docs/"); eerr != nil {
			return res, eerr
		}
		resources = nil
		perr = nil
	}
	if perr != nil {
		return res, perr
	}
	remote := make(map[string]Resource)
	for _, r := range resources {
		if r.IsCollection {
			continue
		}
		name := path.Base(strings.TrimRight(r.Path, "/"))
		if !strings.HasSuffix(name, vault.NodeFileSuffix) {
			continue
		}
		id := strings.TrimSuffix(name, vault.NodeFileSuffix)
		if !vault.IsValidNodeID(id) {
			continue
		}
		remote[id] = r
	}

	nodes, lerr := e.vault.ListNodes(ctx, vault.ListFilter{IncludeDeleted: true})
	if lerr != nil {
		return res, lerr
	}
	local := make(map[string]*vault.Node, len(nodes))
	for i := range nodes {
		n := nodes[i]
		local[n.ID] = &n
	}
	recordsList, rerr := e.vault.SyncState().List(ctx)
	if rerr != nil {
		return res, rerr
	}
	records := make(map[string]vault.SyncRecord, len(recordsList))
	idSet := make(map[string]struct{})
	for _, rec := range recordsList {
		records[rec.NodeID] = rec
		idSet[rec.NodeID] = struct{}{}
	}
	for id := range local {
		idSet[id] = struct{}{}
	}
	for id := range remote {
		idSet[id] = struct{}{}
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var nodeErrs []error
	appendErr := func(err error) {
		if err != nil {
			nodeErrs = append(nodeErrs, err)
			e.emit(Event{Type: EventError, Error: err.Error()})
		}
	}

	fetchRemote := func(id string, listing Resource) (*vault.Node, string, string, time.Time, error) {
		raw, etag, mod, gerr := client.Get(ctx, path.Join("docs", vault.NodeFilename(id)))
		if gerr != nil {
			return nil, "", "", time.Time{}, gerr
		}
		plain, derr := e.cipher.Decrypt(raw)
		if derr != nil {
			return nil, "", "", time.Time{}, fmt.Errorf("websync: decrypt remote node %s: %w", id, derr)
		}
		node, sha, perr := ParseRemoteNode(plain, id)
		if perr != nil {
			return nil, "", "", time.Time{}, perr
		}
		if etag == "" {
			etag = listing.ETag
		}
		if mod.IsZero() {
			mod = listing.LastModified
		}
		return node, sha, etag, mod, nil
	}

	stage := func(id string, localNode *vault.Node, localSHA string, remoteNode *vault.Node, remoteSHA string, etag string, remoteDeleted bool) error {
		if localNode != nil {
			if fresh, gerr := e.vault.GetNode(ctx, id); gerr == nil {
				localNode = fresh
				if h, herr := vault.FileSHA256(fresh); herr == nil {
					localSHA = h
				}
			}
		}
		kind := ConflictContent
		remoteContent := ""
		localRev := int64(0)
		if localNode != nil {
			localRev = localNode.Rev
			if remoteNode != nil && localNode.ContentHash == remoteNode.ContentHash {
				kind = ConflictMetadata
			}
		}
		if remoteNode != nil {
			remoteContent = remoteNode.ContentHash
		}
		if remoteDeleted {
			kind = ConflictRemoteDeleted
		}
		rec := Conflict{
			NodeID:            id,
			Kind:              kind,
			LocalContentHash:  contentHashOf(localNode),
			RemoteContentHash: remoteContent,
			LocalFileSHA256:   localSHA,
			RemoteFileSHA256:  remoteSHA,
			LocalRev:          localRev,
			RemoteETag:        etag,
			RemoteDeleted:     remoteDeleted,
		}
		var remoteBytes []byte
		if remoteNode != nil {
			if canonical, cerr := vault.CanonicalEnvelopeJSON(remoteNode); cerr == nil {
				remoteBytes = canonical
			}
		}
		conflict, created, serr := e.conflicts.Stage(rec, remoteBytes, e.clock.Now())
		if serr != nil {
			return serr
		}
		if created {
			res.Conflicts++
			cp := conflict
			e.emit(Event{Type: EventConflict, NodeID: id, Conflict: &cp, Message: "sync conflict staged"})
		}
		return nil
	}

	prepareGuard := func(id string) (dirty bool, gerr error) {
		if e.guard == nil {
			return false, nil
		}
		return e.guard.PrepareRemoteWrite(ctx, id)
	}

	pushLocal := func(id string, localNode *vault.Node, baselineETag string, rec vault.SyncRecord) {
		uploaded, uerr := e.uploadReferencedAssets(ctx, client, localNode)
		res.AssetsUploaded += uploaded
		if uerr != nil {
			appendErr(fmt.Errorf("websync: upload assets for %s: %w", id, uerr))
			return
		}
		etag, perr := e.pushNode(ctx, client, localNode, baselineETag)
		if perr == nil {
			if merr := e.vault.MarkNodeSynced(ctx, id, etag, nil); merr != nil {
				appendErr(merr)
				return
			}
			res.Pushed++
			e.emit(Event{Type: EventPush, NodeID: id})
			return
		}
		if errors.Is(perr, ErrPreconditionFailed) || errors.Is(perr, ErrRemoteDeleted) {
			// Concurrent remote change or deletion between PROPFIND and PUT.
			remoteNode, remoteSHA, remoteETag, _, ferr := fetchRemote(id, remote[id])
			if errors.Is(ferr, ErrRemoteNotFound) || errors.Is(perr, ErrRemoteDeleted) && ferr != nil {
				if serr := stage(id, localNode, rec.FileSHA256, nil, "", "", true); serr != nil {
					appendErr(serr)
				}
				return
			}
			if ferr != nil {
				appendErr(ferr)
				return
			}
			localSHA := rec.FileSHA256
			if fresh, gerr := e.vault.GetNode(ctx, id); gerr == nil {
				localNode = fresh
				if h, herr := vault.FileSHA256(fresh); herr == nil {
					localSHA = h
				}
			}
			if remoteSHA == localSHA {
				if merr := e.vault.MarkNodeSynced(ctx, id, remoteETag, nil); merr != nil {
					appendErr(merr)
					return
				}
				res.PseudoConflicts++
				e.emit(Event{Type: EventPseudoConflict, NodeID: id})
				return
			}
			if serr := stage(id, localNode, localSHA, remoteNode, remoteSHA, remoteETag, false); serr != nil {
				appendErr(serr)
			}
			return
		}
		appendErr(fmt.Errorf("websync: push %s: %w", id, perr))
	}

	for _, id := range ids {
		localNode, localExists := local[id]
		rec, hasRec := records[id]
		remoteRes, hasRemote := remote[id]

		localSHA := ""
		if localExists {
			localSHA = rec.FileSHA256
			if localSHA == "" {
				if h, herr := vault.FileSHA256(localNode); herr == nil {
					localSHA = h
				}
			}
		}
		baseline := hasRec && (rec.LastSyncedFileSHA256 != "" || rec.LastSyncedETag != "")
		localChanged := localExists && (!baseline || rec.LocalDirty || rec.LastSyncedFileSHA256 != localSHA)
		remoteChanged := baseline && remoteRes.ETag != rec.LastSyncedETag

		switch {
		case !localExists && !hasRemote:
			if hasRec {
				_ = e.vault.SyncState().Delete(ctx, id)
			}

		case localExists && hasRemote:
			if !baseline {
				remoteNode, remoteSHA, etag, mod, ferr := fetchRemote(id, remoteRes)
				if ferr != nil {
					appendErr(fmt.Errorf("websync: fetch remote %s: %w", id, ferr))
					continue
				}
				if remoteSHA == localSHA {
					if merr := e.vault.MarkNodeSynced(ctx, id, etag, &mod); merr != nil {
						appendErr(merr)
					}
					continue
				}
				if serr := stage(id, localNode, localSHA, remoteNode, remoteSHA, etag, false); serr != nil {
					appendErr(serr)
				}
				continue
			}
			if localChanged && !remoteChanged {
				if localSHA == rec.LastSyncedFileSHA256 {
					if merr := e.vault.MarkNodeSynced(ctx, id, rec.LastSyncedETag, rec.RemoteModTime); merr != nil {
						appendErr(merr)
					}
					continue
				}
				pushLocal(id, localNode, rec.LastSyncedETag, rec)
				continue
			}
			if !localChanged && !remoteChanged {
				continue
			}
			if !localChanged && remoteChanged {
				remoteNode, remoteSHA, etag, mod, ferr := fetchRemote(id, remoteRes)
				if ferr != nil {
					appendErr(fmt.Errorf("websync: fetch remote %s: %w", id, ferr))
					continue
				}
				if remoteSHA == localSHA {
					// Remote ETag changed but canonical envelope is identical: only
					// refresh the watermark, no content write or pseudo-conflict event.
					if merr := e.vault.MarkNodeSynced(ctx, id, etag, &mod); merr != nil {
						appendErr(merr)
					}
					continue
				}
				dirty, gerr := prepareGuard(id)
				if gerr != nil {
					if serr := stage(id, localNode, localSHA, remoteNode, remoteSHA, etag, false); serr != nil {
						appendErr(serr)
					}
					appendErr(gerr)
					continue
				}
				if dirty {
					if serr := stage(id, localNode, localSHA, remoteNode, remoteSHA, etag, false); serr != nil {
						appendErr(serr)
					}
					continue
				}
				e.downloadReferencedAssets(ctx, client, remoteNode)
				if werr := e.vault.WriteRemoteNode(ctx, remoteNode, etag, &mod); werr != nil {
					appendErr(werr)
					continue
				}
				res.Pulled++
				e.emit(Event{Type: EventPull, NodeID: id})
				if e.refresher != nil {
					if rerr := e.refresher.HotRefreshRemoteNode(ctx, remoteNode); rerr != nil {
						appendErr(rerr)
					}
				}
				continue
			}
			// Both sides changed.
			remoteNode, remoteSHA, etag, mod, ferr := fetchRemote(id, remoteRes)
			if ferr != nil {
				appendErr(fmt.Errorf("websync: fetch remote %s: %w", id, ferr))
				continue
			}
			if remoteSHA == localSHA {
				// Pseudo-conflict: canonical whole-envelope hash equal.
				if merr := e.vault.MarkNodeSynced(ctx, id, etag, &mod); merr != nil {
					appendErr(merr)
					continue
				}
				res.PseudoConflicts++
				e.emit(Event{Type: EventPseudoConflict, NodeID: id})
				continue
			}
			if serr := stage(id, localNode, localSHA, remoteNode, remoteSHA, etag, false); serr != nil {
				appendErr(serr)
			}

		case localExists && !hasRemote:
			if baseline {
				if rec.LocalDirty || localChanged {
					if serr := stage(id, localNode, localSHA, nil, "", "", true); serr != nil {
						appendErr(serr)
					}
					continue
				}
				dirty, gerr := prepareGuard(id)
				if gerr != nil {
					if serr := stage(id, localNode, localSHA, nil, "", "", true); serr != nil {
						appendErr(serr)
					}
					appendErr(gerr)
					continue
				}
				if dirty {
					if serr := stage(id, localNode, localSHA, nil, "", "", true); serr != nil {
						appendErr(serr)
					}
					continue
				}
				if rerr := e.vault.RemoveLocalNode(ctx, id); rerr != nil {
					appendErr(rerr)
					continue
				}
				res.Removed++
				e.emit(Event{Type: EventRemoteDelete, NodeID: id})
				if e.refresher != nil {
					if rerr := e.refresher.RemoteNodeRemoved(ctx, id); rerr != nil {
						appendErr(rerr)
					}
				}
				continue
			}
			pushLocal(id, localNode, "", rec)

		case !localExists && hasRemote:
			remoteNode, remoteSHA, etag, mod, ferr := fetchRemote(id, remoteRes)
			if ferr != nil {
				appendErr(fmt.Errorf("websync: fetch remote %s: %w", id, ferr))
				continue
			}
			dirty, gerr := prepareGuard(id)
			if gerr != nil {
				if serr := stage(id, nil, "", remoteNode, remoteSHA, etag, false); serr != nil {
					appendErr(serr)
				}
				appendErr(gerr)
				continue
			}
			if dirty {
				if serr := stage(id, nil, "", remoteNode, remoteSHA, etag, false); serr != nil {
					appendErr(serr)
				}
				continue
			}
			e.downloadReferencedAssets(ctx, client, remoteNode)
			if werr := e.vault.WriteRemoteNode(ctx, remoteNode, etag, &mod); werr != nil {
				appendErr(werr)
				continue
			}
			res.Pulled++
			e.emit(Event{Type: EventPull, NodeID: id})
			if e.refresher != nil {
				if rerr := e.refresher.HotRefreshRemoteNode(ctx, remoteNode); rerr != nil {
					appendErr(rerr)
				}
			}
		}
	}

	// Auto-purge soft-deleted nodes past retention (default 30 days) remotely and locally.
	e.purgeExpiredTrash(ctx, client, &res, appendErr)

	if len(nodeErrs) > 0 {
		err = errors.Join(nodeErrs...)
	}
	if err == nil {
		// A successful full sync covers local changes up to start unless a newer
		// local write re-armed the debounce timer while this cycle was running.
		e.debounceMu.Lock()
		if e.debounceEpoch == startEpoch && e.debounceTimer != nil {
			e.debounceTimer.Stop()
			e.debounceTimer = nil
		}
		e.debounceMu.Unlock()
	}
	return res, err
}

func contentHashOf(node *vault.Node) string {
	if node == nil {
		return ""
	}
	return node.ContentHash
}

func (e *Engine) ensureRemoteIdentity(ctx context.Context, client *Client) error {
	raw, _, _, err := client.Get(ctx, "vault.json")
	if errors.Is(err, ErrRemoteNotFound) {
		_, berr := e.bindRemoteWithClient(ctx, client, false)
		return berr
	}
	if err != nil {
		return err
	}
	plain, err := e.cipher.Decrypt(raw)
	if err != nil {
		return fmt.Errorf("websync: decrypt remote vault.json: %w", err)
	}
	var meta vault.Meta
	if err := json.Unmarshal(plain, &meta); err != nil {
		return fmt.Errorf("websync: parse remote vault.json: %w", err)
	}
	localID := e.vault.Meta().VaultID
	if strings.TrimSpace(meta.VaultID) == "" || meta.VaultID != localID {
		return fmt.Errorf("%w: local vault_id %q, remote vault_id %q; explicit confirmation required", ErrVaultIDMismatch, localID, meta.VaultID)
	}
	e.markBound(true)
	if err := e.ensureRemoteCollections(ctx, client); err != nil {
		return err
	}
	return nil
}

// BindRemote verifies/initializes the remote vault identity. Mismatched
// vault_ids or foreign files are blocked unless force is true (explicit user
// confirmation).
func (e *Engine) BindRemote(ctx context.Context, force bool) (BindResult, error) {
	cfg, ok := e.Config()
	if !ok || strings.TrimSpace(cfg.RemoteURL) == "" {
		return BindResult{}, ErrNotConfigured
	}
	client, err := e.getClient(ctx, cfg)
	if err != nil {
		return BindResult{}, err
	}
	res, berr := e.bindRemoteWithClient(ctx, client, force)
	if berr != nil {
		e.updateStatus(func(s *Status) {
			s.Configured = true
			s.RemoteURL = cfg.RemoteURL
			s.Bound = false
			s.State = "blocked"
			s.LastError = berr.Error()
		})
		return res, berr
	}
	e.updateStatus(func(s *Status) {
		s.Configured = true
		s.RemoteURL = cfg.RemoteURL
		s.Bound = true
		if s.State == "unconfigured" || s.State == "blocked" {
			s.State = initialSyncState(e.refreshConflictCount())
		}
		s.LastError = ""
	})
	return res, nil
}

func (e *Engine) bindRemoteWithClient(ctx context.Context, client *Client, force bool) (BindResult, error) {
	localMeta := e.vault.Meta()
	res := BindResult{VaultID: localMeta.VaultID}
	entries, err := client.Propfind(ctx, "", "1")
	if err != nil {
		return res, fmt.Errorf("websync: list remote root: %w", err)
	}
	var vaultEntry *Resource
	top := make(map[string]Resource)
	for i := range entries {
		entry := entries[i]
		rel := strings.Trim(entry.Path, "/")
		if rel == "" {
			continue
		}
		if rel == vault.VaultMetaFilename {
			cp := entry
			vaultEntry = &cp
			continue
		}
		if !strings.Contains(rel, "/") {
			top[rel] = entry
		} else {
			// A nested entry in a Depth:1 listing belongs to a child collection.
			first := strings.SplitN(rel, "/", 2)[0]
			top[first] = Resource{Path: first, IsCollection: true}
		}
	}
	if vaultEntry != nil {
		raw, _, _, gerr := client.Get(ctx, vault.VaultMetaFilename)
		if gerr != nil {
			return res, fmt.Errorf("websync: read remote vault.json: %w", gerr)
		}
		plain, derr := e.cipher.Decrypt(raw)
		if derr != nil {
			return res, fmt.Errorf("websync: decrypt remote vault.json: %w", derr)
		}
		var remoteMeta vault.Meta
		if jerr := json.Unmarshal(plain, &remoteMeta); jerr != nil {
			return res, fmt.Errorf("%w: remote vault.json is invalid", ErrVaultIDMismatch)
		}
		res.RemoteVaultID = remoteMeta.VaultID
		if remoteMeta.VaultID != localMeta.VaultID {
			if !force {
				return res, fmt.Errorf("%w: local vault_id %q, remote vault_id %q; explicit confirmation required", ErrVaultIDMismatch, localMeta.VaultID, remoteMeta.VaultID)
			}
			res.UsedConfirmation = true
			if err := e.writeRemoteVaultJSON(ctx, client); err != nil {
				return res, err
			}
		}
		// Matching vault_id still must not silently mix arbitrary foreign root files.
		foreign := false
		for name := range top {
			if name != "docs" && name != "assets" {
				foreign = true
			}
		}
		if foreign && !force {
			return res, fmt.Errorf("%w: remote directory contains foreign entries alongside vault.json; explicit confirmation required", ErrForeignRemote)
		}
		if foreign {
			res.UsedConfirmation = true
		}
		if err := e.ensureRemoteCollections(ctx, client); err != nil {
			return res, err
		}
		e.markBound(true)
		return res, nil
	}

	// No remote vault.json: check for foreign files in non-empty remote dirs.
	foreign := false
	for name, entry := range top {
		if name == "docs" || name == "assets" {
			if !entry.IsCollection {
				foreign = true
				continue
			}
			childEntries, perr := client.Propfind(ctx, name+"/", "1")
			if errors.Is(perr, ErrRemoteNotFound) {
				continue
			}
			if perr != nil {
				return res, perr
			}
			for _, child := range childEntries {
				rel := strings.Trim(child.Path, "/")
				if rel == name {
					continue
				}
				if rel != "" {
					foreign = true
				}
			}
		} else {
			foreign = true
		}
	}
	if foreign && !force {
		return res, fmt.Errorf("%w: remote directory is not empty and has no matching vault.json; explicit confirmation required", ErrForeignRemote)
	}
	if foreign && force {
		res.UsedConfirmation = true
	}
	if err := e.ensureRemoteCollections(ctx, client); err != nil {
		return res, err
	}
	if err := e.writeRemoteVaultJSON(ctx, client); err != nil {
		return res, err
	}
	res.Initialized = true
	res.RemoteWasEmpty = !foreign
	e.markBound(true)
	return res, nil
}

func (e *Engine) writeRemoteVaultJSON(ctx context.Context, client *Client) error {
	canonical, err := vault.CanonicalJSON(e.vault.Meta())
	if err != nil {
		return err
	}
	sealed, err := e.cipher.Encrypt(canonical)
	if err != nil {
		return err
	}
	if _, err := client.Put(ctx, vault.VaultMetaFilename, sealed, "", "application/json"); err != nil {
		return fmt.Errorf("websync: write remote vault.json: %w", err)
	}
	return nil
}

func (e *Engine) ensureRemoteCollections(ctx context.Context, client *Client) error {
	if err := client.EnsureCollection(ctx, "docs"); err != nil {
		return err
	}
	if err := client.EnsureCollection(ctx, "assets"); err != nil {
		return err
	}
	return nil
}

func (e *Engine) markBound(bound bool) {
	cfg, ok := e.Config()
	if !ok {
		return
	}
	if cfg.Bound != bound {
		cfg.Bound = bound
		cfg.UpdatedAt = e.clock.Now().UTC()
		_ = e.configStore.Save(cfg)
		e.mu.Lock()
		e.config.Bound = bound
		e.mu.Unlock()
	}
	e.updateStatus(func(s *Status) { s.Bound = bound })
}

type assetUpload struct {
	sha  string
	rel  string
	ext  string
	mime string
}

func (e *Engine) uploadReferencedAssets(ctx context.Context, client *Client, node *vault.Node) (int, error) {
	if node == nil || node.Kdoc == nil {
		return 0, nil
	}
	refs := nativepkg.InspectReferences(node.Kdoc)
	var missing []assetUpload
	for _, rawID := range refs.AssetIDs {
		sha, err := vault.NormalizeAssetSHA256(rawID)
		if err != nil {
			continue
		}
		rec, err := e.vault.GetAssetRecord(ctx, sha)
		if err != nil {
			continue
		}
		rel := path.Join("assets", sha[:2], sha+"."+rec.Extension)
		head, herr := client.Head(ctx, rel)
		if herr != nil {
			return 0, herr
		}
		if head.Exists {
			continue
		}
		missing = append(missing, assetUpload{sha: sha, rel: rel, ext: rec.Extension, mime: rec.MediaType})
	}
	if len(missing) == 0 {
		return 0, nil
	}
	if err := client.EnsureCollection(ctx, "assets"); err != nil {
		return 0, err
	}
	prefixes := make(map[string]bool)
	for _, m := range missing {
		prefixes[path.Join("assets", m.sha[:2])] = true
	}
	for prefix := range prefixes {
		if err := client.EnsureCollection(ctx, prefix); err != nil {
			return 0, err
		}
	}
	const maxWorkers = 4
	workers := maxWorkers
	if len(missing) < workers {
		workers = len(missing)
	}
	jobs := make(chan assetUpload)
	var uploaded int32
	var firstErr error
	var errMu sync.Mutex
	var wg sync.WaitGroup
	setErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				_, plaintext, err := e.vault.ReadAssetBytes(ctx, job.sha)
				if err != nil {
					setErr(fmt.Errorf("websync: read asset %s: %w", job.sha, err))
					continue
				}
				sealed, err := e.cipher.Encrypt(plaintext)
				if err != nil {
					setErr(fmt.Errorf("websync: encrypt asset %s: %w", job.sha, err))
					continue
				}
				if _, err := client.Put(ctx, job.rel, sealed, "", job.mime); err != nil {
					setErr(fmt.Errorf("websync: upload asset %s: %w", job.sha, err))
					continue
				}
				atomic.AddInt32(&uploaded, 1)
			}
		}()
	}
	for _, m := range missing {
		jobs <- m
	}
	close(jobs)
	wg.Wait()
	return int(uploaded), firstErr
}

func (e *Engine) pushNode(ctx context.Context, client *Client, node *vault.Node, baselineETag string) (string, error) {
	canonical, err := vault.CanonicalEnvelopeJSON(node)
	if err != nil {
		return "", err
	}
	sealed, err := e.cipher.Encrypt(canonical)
	if err != nil {
		return "", err
	}
	if err := client.EnsureCollection(ctx, "docs"); err != nil {
		return "", err
	}
	rel := path.Join("docs", vault.NodeFilename(node.ID))
	return e.putConditional(ctx, client, rel, sealed, baselineETag)
}

func (e *Engine) putConditional(ctx context.Context, client *Client, rel string, data []byte, baselineETag string) (string, error) {
	const contentType = "application/json"
	if baselineETag == "" {
		etag, err := client.Put(ctx, rel, data, "", contentType)
		if err != nil {
			return "", err
		}
		return e.resolvePutETag(ctx, client, rel, etag), nil
	}
	if client.IfMatchUnsupported() {
		return e.putAfterHeadRecheck(ctx, client, rel, data, baselineETag)
	}
	etag, err := client.Put(ctx, rel, data, baselineETag, contentType)
	if err == nil {
		return e.resolvePutETag(ctx, client, rel, etag), nil
	}
	if errors.Is(err, ErrIfMatchUnsupported) || errors.Is(err, ErrPreconditionFailed) {
		head, herr := client.Head(ctx, rel)
		if herr != nil {
			return "", herr
		}
		if !head.Exists {
			return "", ErrRemoteDeleted
		}
		if head.ETag != "" && head.ETag != baselineETag {
			return "", fmt.Errorf("%w: remote etag %s changed from baseline %s", ErrPreconditionFailed, head.ETag, baselineETag)
		}
		// Server rejected If-Match even though remote ETag still matches:
		// treat If-Match as unsupported and perform the HEAD-rechecked PUT.
		client.MarkIfMatchUnsupported()
		etag2, err2 := client.Put(ctx, rel, data, "", contentType)
		if err2 != nil {
			return "", err2
		}
		return e.resolvePutETag(ctx, client, rel, etag2), nil
	}
	return "", err
}

func (e *Engine) putAfterHeadRecheck(ctx context.Context, client *Client, rel string, data []byte, baselineETag string) (string, error) {
	head, err := client.Head(ctx, rel)
	if err != nil {
		return "", err
	}
	if !head.Exists {
		return "", ErrRemoteDeleted
	}
	if head.ETag != "" && head.ETag != baselineETag {
		return "", fmt.Errorf("%w: remote etag %s changed from baseline %s", ErrPreconditionFailed, head.ETag, baselineETag)
	}
	etag, err := client.Put(ctx, rel, data, "", "application/json")
	if err != nil {
		return "", err
	}
	return e.resolvePutETag(ctx, client, rel, etag), nil
}

func (e *Engine) resolvePutETag(ctx context.Context, client *Client, rel, etag string) string {
	if etag != "" {
		return etag
	}
	head, err := client.Head(ctx, rel)
	if err != nil {
		return ""
	}
	return head.ETag
}

func (e *Engine) downloadReferencedAssets(ctx context.Context, client *Client, node *vault.Node) {
	if node == nil || node.Kdoc == nil {
		return
	}
	refs := nativepkg.InspectReferences(node.Kdoc)
	for _, rawID := range refs.AssetIDs {
		sha, err := vault.NormalizeAssetSHA256(rawID)
		if err != nil {
			continue
		}
		if _, err := e.vault.GetAssetRecord(ctx, sha); err == nil {
			continue
		}
		listing := e.remoteAssetDir(ctx, client, sha[:2])
		filename, ok := listing[sha]
		if !ok {
			continue
		}
		raw, _, _, err := client.Get(ctx, path.Join("assets", sha[:2], filename))
		if err != nil {
			continue
		}
		plain, err := e.cipher.Decrypt(raw)
		if err != nil {
			continue
		}
		if vault.SumSHA256Hex(plain) != sha {
			continue
		}
		ext := strings.TrimPrefix(filename, sha+".")
		_, _ = e.vault.ImportAsset(ctx, ext, plain)
	}
}

func (e *Engine) remoteAssetDir(ctx context.Context, client *Client, prefix string) map[string]string {
	e.mu.Lock()
	if cached, ok := e.remoteAssetDirs[prefix]; ok {
		cp := cached
		e.mu.Unlock()
		return cp
	}
	e.mu.Unlock()
	entries, err := client.Propfind(ctx, path.Join("assets", prefix)+"/", "1")
	out := make(map[string]string)
	if err == nil {
		for _, entry := range entries {
			if entry.IsCollection {
				continue
			}
			name := path.Base(strings.TrimRight(entry.Path, "/"))
			idx := strings.Index(name, ".")
			if idx <= 0 {
				continue
			}
			sha := name[:idx]
			if _, nerr := vault.NormalizeAssetSHA256(sha); nerr == nil {
				out[sha] = name
			}
		}
	}
	e.mu.Lock()
	e.remoteAssetDirs[prefix] = out
	e.mu.Unlock()
	return out
}

// ListConflicts returns all recorded conflicts (resolved and pending).
func (e *Engine) ListConflicts(ctx context.Context) ([]Conflict, error) {
	_ = ctx
	if e == nil || e.conflicts == nil {
		return nil, nil
	}
	return e.conflicts.List()
}

// GetConflictForNode returns the pending conflict for nodeID, if any.
func (e *Engine) GetConflictForNode(ctx context.Context, nodeID string) (*Conflict, error) {
	_ = ctx
	if e == nil || e.conflicts == nil {
		return nil, nil
	}
	return e.conflicts.PendingForNode(nodeID)
}

// LoadConflictRemoteNode decrypts/parses the staged remote envelope for a conflict.
func (e *Engine) LoadConflictRemoteNode(ctx context.Context, c Conflict) (*vault.Node, error) {
	_ = ctx
	if e == nil || e.conflicts == nil {
		return nil, errors.New("websync: missing conflict store")
	}
	raw, err := e.conflicts.LoadRemote(c)
	if err != nil {
		return nil, err
	}
	node, _, err := ParseRemoteNode(raw, c.NodeID)
	return node, err
}

// ConflictStagedPath returns the absolute staged remote file path (empty for remote_deleted).
func (e *Engine) ConflictStagedPath(c Conflict) string {
	if e == nil || e.conflicts == nil {
		return ""
	}
	return e.conflicts.StagedRemotePath(c)
}

// ClearConflict removes a conflict record and its staged remote file (used by ticket 07 after merge).
func (e *Engine) ClearConflict(ctx context.Context, conflictID string) error {
	_ = ctx
	if e == nil || e.conflicts == nil {
		return errors.New("websync: missing conflict store")
	}
	if err := e.conflicts.Clear(conflictID); err != nil {
		return err
	}
	pending := e.conflicts.PendingCount()
	e.updateStatus(func(s *Status) { s.Conflicts = pending })
	return nil
}

// MarkConflictResolved marks a conflict as resolved without dropping its record.
func (e *Engine) MarkConflictResolved(ctx context.Context, conflictID string) error {
	_ = ctx
	if e == nil || e.conflicts == nil {
		return errors.New("websync: missing conflict store")
	}
	if err := e.conflicts.MarkResolved(conflictID); err != nil {
		return err
	}
	pending := e.conflicts.PendingCount()
	e.updateStatus(func(s *Status) { s.Conflicts = pending })
	return nil
}

// ConflictsDir returns the conflict staging directory.
func (e *Engine) ConflictsDir() string {
	if e == nil || e.conflicts == nil {
		return ""
	}
	return e.conflicts.Dir()
}
