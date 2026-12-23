package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// ExternalChangeKind identifies the kind of external filesystem change applied
// to the active vault.
type ExternalChangeKind string

const (
	ExternalChangeUpdate ExternalChangeKind = "update"
	ExternalChangeDelete ExternalChangeKind = "delete"
)

// ExternalChange is emitted after a valid external node file write or removal
// has been reconciled into the vault index and sync state.
type ExternalChange struct {
	Kind        ExternalChangeKind `json:"kind"`
	NodeID      string             `json:"node_id"`
	Node        *Node              `json:"node,omitempty"`
	Deleted     bool               `json:"deleted,omitempty"`
	Rev         int64              `json:"rev,omitempty"`
	ContentHash string             `json:"content_hash,omitempty"`
}

// ExternalWarning reports an invalid external file or watcher error that was
// ignored safely without crashing or corrupting the index.
type ExternalWarning struct {
	Path    string    `json:"path"`
	NodeID  string    `json:"node_id,omitempty"`
	Message string    `json:"message"`
	Time    time.Time `json:"time"`
}

// WatcherOptions configures the fsnotify nodes/ watcher.
type WatcherOptions struct {
	Debounce  time.Duration
	OnChange  func(ExternalChange)
	OnWarning func(ExternalWarning)
}

// WatcherOption mutates WatcherOptions.
type WatcherOption func(*WatcherOptions)

// WithWatcherDebounce sets the event coalescing delay (useful in tests).
func WithWatcherDebounce(d time.Duration) WatcherOption {
	return func(o *WatcherOptions) {
		if d > 0 {
			o.Debounce = d
		}
	}
}

// WithWatcherOnChange installs a callback invoked after a valid external change
// has been indexed.
func WithWatcherOnChange(fn func(ExternalChange)) WatcherOption {
	return func(o *WatcherOptions) {
		o.OnChange = fn
	}
}

// WithWatcherOnWarning installs a callback invoked for ignored invalid files.
func WithWatcherOnWarning(fn func(ExternalWarning)) WatcherOption {
	return func(o *WatcherOptions) {
		o.OnWarning = fn
	}
}

func resolveWatcherOptions(opts []WatcherOption) WatcherOptions {
	o := WatcherOptions{Debounce: 50 * time.Millisecond}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.Debounce <= 0 {
		o.Debounce = 50 * time.Millisecond
	}
	return o
}

// Watcher observes <vault>/nodes/ for external filesystem changes.
type Watcher struct {
	vault     *Vault
	opts      WatcherOptions
	fw        *fsnotify.Watcher
	cancel    context.CancelFunc
	done      chan struct{}
	procMu    sync.Mutex
	mu        sync.Mutex
	warnings  []ExternalWarning
	closeOnce sync.Once
	closeErr  error
}

// StartWatcher begins watching the vault's nodes directory with fsnotify.
// Starting a new watcher replaces and closes any previous one.
func (v *Vault) StartWatcher(ctx context.Context, opts ...WatcherOption) (*Watcher, error) {
	if v == nil {
		return nil, errors.New("vault: nil vault")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	v.watcherMu.Lock()
	old := v.watcher
	v.watcher = nil
	v.watcherMu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("vault: create fsnotify watcher: %w", err)
	}
	if err := fw.Add(v.NodesDir()); err != nil {
		_ = fw.Close()
		return nil, fmt.Errorf("vault: watch nodes dir: %w", err)
	}
	// No watcher was running before this point, so stale own-write markers from
	// setup writes must not suppress future external updates.
	v.mu.Lock()
	v.selfWrites = map[string]string{}
	v.selfDeletes = map[string]bool{}
	v.mu.Unlock()

	wctx, cancel := context.WithCancel(ctx)
	w := &Watcher{
		vault:  v,
		opts:   resolveWatcherOptions(opts),
		fw:     fw,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	v.watcherMu.Lock()
	v.watcher = w
	v.watcherMu.Unlock()
	go w.run(wctx)
	return w, nil
}

// Warnings returns a copy of all warnings observed by this watcher.
func (w *Watcher) Warnings() []ExternalWarning {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]ExternalWarning, len(w.warnings))
	copy(out, w.warnings)
	return out
}

func (w *Watcher) warn(path, nodeID, message string) {
	warning := ExternalWarning{
		Path:    path,
		NodeID:  nodeID,
		Message: message,
		Time:    time.Now().UTC(),
	}
	w.mu.Lock()
	w.warnings = append(w.warnings, warning)
	w.mu.Unlock()
	if w.opts.OnWarning != nil {
		w.opts.OnWarning(warning)
	}
}

func (w *Watcher) emit(change ExternalChange) {
	if w.opts.OnChange != nil {
		w.opts.OnChange(change)
	}
}

func (w *Watcher) run(ctx context.Context) {
	defer close(w.done)
	var (
		timer  *time.Timer
		timerC <-chan time.Time
	)
	pending := map[string]struct{}{}
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerC = nil
		}
	}
	resetTimer := func() {
		stopTimer()
		timer = time.NewTimer(w.opts.Debounce)
		timerC = timer.C
	}

	for {
		select {
		case <-ctx.Done():
			stopTimer()
			return
		case ev, ok := <-w.fw.Events:
			if !ok {
				stopTimer()
				return
			}
			if ctx.Err() != nil {
				stopTimer()
				return
			}
			path := filepath.Clean(ev.Name)
			if !isNodeEnvelopePath(path) {
				continue
			}
			pending[path] = struct{}{}
			resetTimer()
		case err, ok := <-w.fw.Errors:
			if !ok {
				stopTimer()
				return
			}
			if err != nil {
				w.warn("", "", "watcher error: "+err.Error())
			}
		case <-timerC:
			timer = nil
			timerC = nil
			if ctx.Err() != nil {
				stopTimer()
				return
			}
			paths := make([]string, 0, len(pending))
			for path := range pending {
				paths = append(paths, path)
			}
			pending = map[string]struct{}{}
			sort.Strings(paths)
			w.processPaths(ctx, paths)
		}
	}
}

// Sync scans the nodes directory once and reconciles any external changes
// deterministically. It is useful for tests and manual fallback refreshes.
func (w *Watcher) Sync(ctx context.Context) error {
	if w == nil || w.vault == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	w.procMu.Lock()
	defer w.procMu.Unlock()

	v := w.vault
	entries, err := os.ReadDir(v.NodesDir())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("vault: scan nodes dir: %w", err)
		}
		entries = nil
	}
	paths := make([]string, 0, len(entries))
	present := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), NodeFileSuffix) {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), NodeFileSuffix)
		if !IsValidNodeID(id) {
			continue
		}
		present[id] = true
		paths = append(paths, v.nodePath(id))
	}
	sort.Strings(paths)

	// Detect indexed docs whose files disappeared.
	v.mu.RLock()
	indexedIDs, err := v.index.indexedDocIDs(ctx)
	v.mu.RUnlock()
	if err != nil {
		return err
	}
	for _, id := range indexedIDs {
		if !present[id] {
			paths = append(paths, v.nodePath(id))
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		w.processPathLocked(ctx, path)
	}
	return nil
}

func (w *Watcher) processPaths(ctx context.Context, paths []string) {
	w.procMu.Lock()
	defer w.procMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	for _, path := range paths {
		if ctx.Err() != nil {
			return
		}
		w.processPathLocked(ctx, path)
	}
	w.reconcileMissingLocked(ctx)
}

// reconcileMissingLocked removes index rows for documents whose files vanished
// without a matching remove event (for example a rename in some filesystems).
func (w *Watcher) reconcileMissingLocked(ctx context.Context) {
	v := w.vault
	if v == nil {
		return
	}
	v.mu.Lock()
	ids, err := v.index.indexedDocIDs(ctx)
	if err != nil {
		v.mu.Unlock()
		return
	}
	var removed []string
	for _, id := range ids {
		if _, statErr := os.Stat(v.nodePath(id)); errors.Is(statErr, os.ErrNotExist) {
			v.cancelIndexJob(id)
			if err := v.index.DeleteDocumentIndex(ctx, id); err == nil {
				removed = append(removed, id)
			}
		}
	}
	v.mu.Unlock()
	for _, id := range removed {
		if w.opts.OnChange != nil {
			w.opts.OnChange(ExternalChange{Kind: ExternalChangeDelete, NodeID: id, Deleted: true})
		}
	}
}

func (w *Watcher) processPathLocked(ctx context.Context, path string) {
	v := w.vault
	if v == nil {
		return
	}
	change, warning, changed := v.processExternalPath(ctx, path)
	if warning != nil {
		w.warn(warning.Path, warning.NodeID, warning.Message)
	}
	if changed && change != nil && w.opts.OnChange != nil {
		w.opts.OnChange(*change)
	}
}

// Close stops the watcher and waits for its event loop to exit.
func (w *Watcher) Close() error {
	if w == nil {
		return nil
	}
	w.closeOnce.Do(func() {
		w.cancel()
		if w.fw != nil {
			w.closeErr = w.fw.Close()
		}
		<-w.done
		// Wait for any in-flight Sync/processPaths serialized by procMu so Close
		// never returns while a write/reconcile could still touch the vault.
		w.procMu.Lock()
		w.procMu.Unlock()
	})
	return w.closeErr
}

func isNodeEnvelopePath(path string) bool {
	base := filepath.Base(path)
	if !strings.HasSuffix(base, NodeFileSuffix) {
		return false
	}
	id := strings.TrimSuffix(base, NodeFileSuffix)
	return IsValidNodeID(id)
}

func nodeIDFromEnvelopePath(path string) string {
	base := filepath.Base(path)
	if !strings.HasSuffix(base, NodeFileSuffix) {
		return ""
	}
	id := strings.TrimSuffix(base, NodeFileSuffix)
	if !IsValidNodeID(id) {
		return ""
	}
	return id
}

// processExternalPath reconciles one nodes/<id>.json path. It returns an
// optional change, an optional warning, and whether a change event should be
// emitted. The caller must not hold v.mu.
func (v *Vault) processExternalPath(ctx context.Context, path string) (*ExternalChange, *ExternalWarning, bool) {
	id := nodeIDFromEnvelopePath(path)
	if id == "" {
		return nil, nil, false
	}
	path = v.nodePath(id)
	now := v.now()

	v.mu.Lock()
	if v.consumeSelfDelete(path) {
		v.mu.Unlock()
		return nil, nil, false
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			// External physical delete: remove derived index rows and emit a delete
			// exactly once. A duplicate fsnotify remove/rename event for an already
			// removed document must not echo another delete.
			rev, revErr := v.index.indexedRev(ctx, id)
			if revErr != nil {
				v.mu.Unlock()
				return nil, &ExternalWarning{Path: path, NodeID: id, Message: "lookup index: " + revErr.Error(), Time: now}, false
			}
			if rev == 0 {
				v.mu.Unlock()
				return nil, nil, false
			}
			v.cancelIndexJob(id)
			err := v.index.DeleteDocumentIndex(ctx, id)
			if err != nil {
				v.mu.Unlock()
				return nil, &ExternalWarning{Path: path, NodeID: id, Message: "delete index: " + err.Error(), Time: now}, false
			}
			v.mu.Unlock()
			return &ExternalChange{Kind: ExternalChangeDelete, NodeID: id, Deleted: true}, nil, true
		}
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "read failed: " + readErr.Error(), Time: now}, false
	}
	if v.consumeSelfWrite(path, SumSHA256Hex(raw)) {
		v.mu.Unlock()
		return nil, nil, false
	}
	// Clear any stale own-write marker for this path.
	delete(v.selfWrites, path)
	plaintext, err := v.decryptBlob(raw)
	if err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "decrypt failed: " + err.Error(), Time: now}, false
	}

	var node Node
	if err := json.Unmarshal(plaintext, &node); err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "invalid JSON: " + err.Error(), Time: now}, false
	}
	if node.ID != id {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: fmt.Sprintf("envelope id %q does not match filename", node.ID), Time: now}, false
	}
	candidate, err := normalizeNodeForIndex(&node, 0, false, now)
	if err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "invalid document: " + err.Error(), Time: now}, false
	}
	candidateCanonical, err := CanonicalEnvelopeJSON(candidate)
	if err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "canonical encode: " + err.Error(), Time: now}, false
	}
	candidateFileHash := SumSHA256Hex(candidateCanonical)

	existing, hasExisting, err := v.syncState.Get(ctx, id)
	if err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "read sync state: " + err.Error(), Time: now}, false
	}
	if hasExisting && existing.FileSHA256 == candidateFileHash && bytes.Equal(plaintext, candidateCanonical) {
		v.mu.Unlock()
		return nil, nil, false
	}

	prevRev := int64(0)
	if hasExisting {
		prevRev = existing.Rev
	} else if rev, err := v.index.indexedRev(ctx, id); err == nil && rev > 0 {
		prevRev = rev
	}
	normalized, err := normalizeNodeForIndex(&node, prevRev, true, now)
	if err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "invalid document: " + err.Error(), Time: now}, false
	}
	v.attachObjectReader(normalized)
	canonical, err := CanonicalEnvelopeJSON(normalized)
	if err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "canonical encode: " + err.Error(), Time: now}, false
	}
	fileHash := SumSHA256Hex(canonical)
	if !bytes.Equal(canonical, plaintext) {
		sealed, encErr := v.encryptBlob(canonical)
		if encErr != nil {
			v.mu.Unlock()
			return nil, &ExternalWarning{Path: path, NodeID: id, Message: "encrypt canonical envelope: " + encErr.Error(), Time: now}, false
		}
		v.noteSelfWrite(path, SumSHA256Hex(sealed))
		if err := writeFileAtomic(v.tempDir(), path, sealed); err != nil {
			v.clearSelfWrite(path)
			v.mu.Unlock()
			return nil, &ExternalWarning{Path: path, NodeID: id, Message: "rewrite canonical envelope: " + err.Error(), Time: now}, false
		}
	} else {
		v.clearSelfWrite(path)
	}
	if err := v.updateSyncStateForNodeLocked(ctx, normalized, fileHash); err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "update sync state: " + err.Error(), Time: now}, false
	}
	if err := v.syncNodeIndexLocked(ctx, normalized); err != nil {
		v.mu.Unlock()
		return nil, &ExternalWarning{Path: path, NodeID: id, Message: "update index: " + err.Error(), Time: now}, false
	}
	v.mu.Unlock()

	change := &ExternalChange{
		Kind:        ExternalChangeUpdate,
		NodeID:      normalized.ID,
		Node:        normalized,
		Deleted:     normalized.IsDeleted(),
		Rev:         normalized.Rev,
		ContentHash: normalized.ContentHash,
	}
	return change, nil, true
}
