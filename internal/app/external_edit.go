package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/fsnotify/fsnotify"
	"github.com/jacktea/gota/internal/platform"
	"github.com/jacktea/gota/internal/vault"
)

var (
	// ErrExternalEditUnsupported indicates the node has no blob-backed asset to
	// export for external editing.
	ErrExternalEditUnsupported = errors.New("app: external edit requires a blob-backed document")
	// ErrExternalEditSessionNotFound indicates no External Edit Copy session is active.
	ErrExternalEditSessionNotFound = errors.New("app: external edit session not found")
	// ErrExternalEditFileMissing indicates the external edit copy was removed.
	ErrExternalEditFileMissing = errors.New("app: external edit copy is missing")
	// ErrUnsupportedConversion indicates the node cannot be converted to KDoc.
	ErrUnsupportedConversion = errors.New("app: unsupported kdoc conversion")
)

// ExternalEditSession describes one External Edit Copy tracked by the app.
type ExternalEditSession struct {
	NodeID         string `json:"node_id"`
	AssetID        string `json:"asset_id"`
	OriginalSHA256 string `json:"original_sha256"`
	CopyPath       string `json:"copy_path"`
	CopySHA256     string `json:"copy_sha256"`
	Filename       string `json:"filename"`
	MimeType       string `json:"mime_type"`
	ByteSize       int64  `json:"byte_size"`
	Changed        bool   `json:"changed"`
	DetectedAt     string `json:"detected_at,omitempty"`
}

// OriginalFileExportResult reports an exported original file blob.
type OriginalFileExportResult struct {
	NodeID    string `json:"node_id"`
	Filename  string `json:"filename"`
	OutPath   string `json:"out_path"`
	MediaType string `json:"media_type"`
	ByteSize  int64  `json:"byte_size"`
	SHA256    string `json:"sha256"`
}

type externalEditManager struct {
	app      *App
	root     string
	mu       sync.Mutex
	fw       *fsnotify.Watcher
	done     chan struct{}
	sessions map[string]*ExternalEditSession
	dirs     map[string]bool
}

func newExternalEditManager(a *App, root string) *externalEditManager {
	return &externalEditManager{
		app:      a,
		root:     root,
		sessions: map[string]*ExternalEditSession{},
		dirs:     map[string]bool{},
	}
}

func (m *externalEditManager) ensureWatcherLocked() error {
	if m.fw != nil {
		return nil
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("app: create external edit watcher: %w", err)
	}
	done := make(chan struct{})
	m.fw = fw
	m.done = done
	go m.watch(fw, done)
	return nil
}

func (m *externalEditManager) watch(fw *fsnotify.Watcher, done chan struct{}) {
	defer close(done)
	for {
		select {
		case ev, ok := <-fw.Events:
			if !ok {
				return
			}
			m.handleEvent(ev.Name)
		case _, ok := <-fw.Errors:
			if !ok {
				return
			}
		}
	}
}

func (m *externalEditManager) handleEvent(name string) {
	if strings.TrimSpace(name) == "" {
		return
	}
	clean := filepath.Clean(name)
	m.mu.Lock()
	ids := make([]string, 0)
	for id, sess := range m.sessions {
		copyPath := filepath.Clean(sess.CopyPath)
		if clean == copyPath || filepath.Dir(clean) == filepath.Dir(copyPath) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		nodeID := id
		go func() {
			time.Sleep(35 * time.Millisecond)
			_, _ = m.app.CheckExternalEditCopy(context.Background(), nodeID)
		}()
	}
}

func (m *externalEditManager) close() {
	m.mu.Lock()
	fw := m.fw
	done := m.done
	m.fw = nil
	m.done = nil
	m.sessions = map[string]*ExternalEditSession{}
	m.dirs = map[string]bool{}
	m.mu.Unlock()
	if fw != nil {
		_ = fw.Close()
		if done != nil {
			<-done
		}
	}
}

func (m *externalEditManager) session(nodeID string) (ExternalEditSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[nodeID]
	if !ok || sess == nil {
		return ExternalEditSession{}, false
	}
	return *sess, true
}

func (m *externalEditManager) sessionsSnapshot() []ExternalEditSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ExternalEditSession, 0, len(m.sessions))
	for _, sess := range m.sessions {
		if sess != nil {
			out = append(out, *sess)
		}
	}
	return out
}

func (m *externalEditManager) removeSession(nodeID string) {
	m.mu.Lock()
	delete(m.sessions, nodeID)
	m.mu.Unlock()
}

// SetFileOpener overrides the OS default-file opener (tests and headless hosts).
func (a *App) SetFileOpener(fn func(path string) error) {
	if a == nil {
		return
	}
	a.extOpenerMu.Lock()
	a.extOpener = fn
	a.extOpenerMu.Unlock()
}

func (a *App) openLocalFile(path string) error {
	a.extOpenerMu.RLock()
	fn := a.extOpener
	a.extOpenerMu.RUnlock()
	if fn != nil {
		return fn(path)
	}
	return platform.OpenLocalFile(path)
}

// SubscribeExternalEditChanges registers a callback invoked when an external
// edit copy changes or is written back. It returns an unsubscribe function.
func (a *App) SubscribeExternalEditChanges(fn func(ExternalEditSession)) func() {
	if a == nil || fn == nil {
		return func() {}
	}
	a.extListenersMu.Lock()
	idx := len(a.extListeners)
	a.extListeners = append(a.extListeners, fn)
	a.extListenersMu.Unlock()
	return func() {
		a.extListenersMu.Lock()
		if idx >= 0 && idx < len(a.extListeners) {
			a.extListeners[idx] = nil
		}
		a.extListenersMu.Unlock()
	}
}

func (a *App) notifyExternalEditChanged(sess ExternalEditSession) {
	a.extListenersMu.Lock()
	listeners := append([]func(ExternalEditSession){}, a.extListeners...)
	a.extListenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(sess)
		}
	}
}

func (a *App) externalEditManagerFor(v *vault.Vault) *externalEditManager {
	a.extMu.Lock()
	m := a.extManager
	if m != nil && m.root == v.Root() {
		a.extMu.Unlock()
		return m
	}
	a.extManager = newExternalEditManager(a, v.Root())
	next := a.extManager
	a.extMu.Unlock()
	if m != nil {
		m.close()
	}
	return next
}

func (a *App) closeExternalEdit() {
	if a == nil {
		return
	}
	a.extMu.Lock()
	m := a.extManager
	a.extManager = nil
	a.extMu.Unlock()
	if m != nil {
		m.close()
	}
}

func sanitizeExternalEditFilename(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("%w: invalid filename %q", ErrExternalEditUnsupported, raw)
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) || r == '/' || r == '\\' {
			return "", fmt.Errorf("%w: unsafe filename %q", ErrExternalEditUnsupported, raw)
		}
	}
	if filepath.Base(name) != name {
		return "", fmt.Errorf("%w: unsafe filename %q", ErrExternalEditUnsupported, raw)
	}
	return name, nil
}

func copyReaderWithHash(ctx context.Context, dst io.Writer, src io.Reader) (string, int64, error) {
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if ctx != nil && ctx.Err() != nil {
			return "", total, ctx.Err()
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return "", total, werr
			}
			_, _ = hasher.Write(buf[:n])
			total += int64(n)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", total, rerr
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), total, nil
}

// PrepareExternalEditCopy exports a node Asset to
// .vault/cache/ext-edit/<node_id>/<filename> without launching the OS opener.
func (a *App) PrepareExternalEditCopy(ctx context.Context, nodeID string) (ExternalEditSession, error) {
	return a.prepareExternalEditCopy(ctx, nodeID, false)
}

// OpenExternalEditCopy exports a node Asset to
// .vault/cache/ext-edit/<node_id>/<filename> and opens it with the OS default
// application, starting fsnotify change tracking.
func (a *App) OpenExternalEditCopy(ctx context.Context, nodeID string) (ExternalEditSession, error) {
	return a.prepareExternalEditCopy(ctx, nodeID, true)
}

func (a *App) prepareExternalEditCopy(ctx context.Context, nodeID string, open bool) (ExternalEditSession, error) {
	v, err := a.requireVault()
	if err != nil {
		return ExternalEditSession{}, err
	}
	nodeID = strings.TrimSpace(nodeID)
	node, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return ExternalEditSession{}, err
	}
	if node.IsDeleted() {
		return ExternalEditSession{}, vault.ErrNodeDeleted
	}
	if node.Kind != vault.NodeKindDocument || node.Blob == nil {
		return ExternalEditSession{}, ErrExternalEditUnsupported
	}
	rawFilename := strings.TrimSpace(node.Blob.Filename)
	if rawFilename == "" {
		rawFilename = node.ID + ".bin"
	}
	filename, err := sanitizeExternalEditFilename(rawFilename)
	if err != nil {
		return ExternalEditSession{}, err
	}
	mimeType := node.Blob.MimeType
	if strings.TrimSpace(mimeType) == "" {
		mimeType = "application/octet-stream"
	}
	nodeDir := filepath.Join(v.RuntimeDir(), "cache", "ext-edit", node.ID)
	cacheRoot := filepath.Join(v.RuntimeDir(), "cache", "ext-edit")
	if rel, relErr := filepath.Rel(cacheRoot, nodeDir); relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ExternalEditSession{}, fmt.Errorf("%w: invalid node cache path", ErrExternalEditUnsupported)
	}
	if err := os.MkdirAll(nodeDir, 0o700); err != nil {
		return ExternalEditSession{}, fmt.Errorf("app: create external edit dir: %w", err)
	}
	target := filepath.Join(nodeDir, filename)
	if filepath.Dir(target) != nodeDir {
		return ExternalEditSession{}, fmt.Errorf("%w: unsafe external edit path", ErrExternalEditUnsupported)
	}
	if err := exportAssetToFile(ctx, v, node.Blob.AssetID, target); err != nil {
		return ExternalEditSession{}, err
	}
	copySHA, err := hashFile(ctx, target)
	if err != nil {
		return ExternalEditSession{}, err
	}
	sess := ExternalEditSession{
		NodeID:         node.ID,
		AssetID:        node.Blob.AssetID,
		OriginalSHA256: copySHA,
		CopyPath:       target,
		CopySHA256:     copySHA,
		Filename:       filename,
		MimeType:       mimeType,
		ByteSize:       node.Blob.ByteSize,
	}
	m := a.externalEditManagerFor(v)
	m.mu.Lock()
	if err := m.ensureWatcherLocked(); err != nil {
		m.mu.Unlock()
		return ExternalEditSession{}, err
	}
	if !m.dirs[nodeDir] {
		if err := m.fw.Add(nodeDir); err == nil {
			m.dirs[nodeDir] = true
		}
	}
	stored := sess
	m.sessions[node.ID] = &stored
	m.mu.Unlock()

	if open {
		if err := a.openLocalFile(target); err != nil {
			return sess, fmt.Errorf("app: open external edit copy: %w", err)
		}
	}
	return sess, nil
}

func exportAssetToFile(ctx context.Context, v *vault.Vault, assetID, target string) error {
	af, err := v.OpenAsset(ctx, assetID)
	if err != nil {
		return err
	}
	defer func() { _ = af.Close() }()
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".ext-edit-*.tmp")
	if err != nil {
		return fmt.Errorf("app: create external edit temp file: %w", err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		_ = tmp.Close()
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, _, err := copyReaderWithHash(ctx, tmp, af); err != nil {
		return fmt.Errorf("app: copy external edit asset: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("app: sync external edit copy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("app: close external edit copy: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("app: install external edit copy: %w", err)
	}
	renamed = true
	return nil
}

func hashFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrExternalEditFileMissing, path)
		}
		return "", err
	}
	defer func() { _ = f.Close() }()
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	for {
		if ctx != nil && ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			_, _ = hasher.Write(buf[:n])
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", rerr
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// GetExternalEditSession returns the active copy session for a node.
func (a *App) GetExternalEditSession(nodeID string) (ExternalEditSession, bool) {
	if a == nil {
		return ExternalEditSession{}, false
	}
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m == nil {
		return ExternalEditSession{}, false
	}
	return m.session(strings.TrimSpace(nodeID))
}

// ExternalEditSession is an alias for GetExternalEditSession.
func (a *App) ExternalEditSession(nodeID string) (ExternalEditSession, bool) {
	return a.GetExternalEditSession(nodeID)
}

// ListExternalEditSessions returns snapshots of all tracked copy sessions.
func (a *App) ListExternalEditSessions() []ExternalEditSession {
	if a == nil {
		return nil
	}
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m == nil {
		return nil
	}
	return m.sessionsSnapshot()
}

// CheckExternalEditCopy hashes the external copy and updates the session's
// changed state, notifying listeners when the copy SHA-256 changes.
func (a *App) CheckExternalEditCopy(ctx context.Context, nodeID string) (ExternalEditSession, error) {
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m == nil {
		return ExternalEditSession{}, ErrExternalEditSessionNotFound
	}
	nodeID = strings.TrimSpace(nodeID)
	sess, ok := m.session(nodeID)
	if !ok {
		return ExternalEditSession{}, ErrExternalEditSessionNotFound
	}
	sha, err := hashFile(ctx, sess.CopyPath)
	if err != nil {
		return sess, err
	}
	if sha == sess.CopySHA256 {
		return sess, nil
	}
	m.mu.Lock()
	current := m.sessions[nodeID]
	if current == nil || current.CopyPath != sess.CopyPath {
		m.mu.Unlock()
		return sess, nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	current.CopySHA256 = sha
	current.Changed = sha != current.OriginalSHA256
	if current.Changed {
		if _, statErr := os.Stat(current.CopyPath); statErr == nil {
			current.DetectedAt = now
		}
	} else {
		current.DetectedAt = ""
	}
	updated := *current
	m.mu.Unlock()
	a.notifyExternalEditChanged(updated)
	return updated, nil
}

// WritebackExternalEdit writes the modified external copy back to the vault as
// a new Asset, updates blob.asset_id, increments Rev, reindexes, and triggers
// sync. It is a no-op when the copy still matches the original Asset.
func (a *App) WritebackExternalEdit(ctx context.Context, nodeID string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	nodeID = strings.TrimSpace(nodeID)
	sess, ok := a.GetExternalEditSession(nodeID)
	if !ok {
		return nil, ErrExternalEditSessionNotFound
	}
	checked, err := a.CheckExternalEditCopy(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	sess = checked
	current, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if !sess.Changed || (current.Blob != nil && current.Blob.AssetID == sess.CopySHA256) {
		return current, nil
	}
	f, err := os.Open(sess.CopyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrExternalEditFileMissing, sess.CopyPath)
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	updated, err := v.ReplaceBlobAssetFromReader(ctx, nodeID, sess.Filename, sess.MimeType, f)
	if err != nil {
		return nil, err
	}
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m != nil {
		m.mu.Lock()
		if current := m.sessions[nodeID]; current != nil {
			current.AssetID = updated.Blob.AssetID
			current.OriginalSHA256 = sess.CopySHA256
			current.CopySHA256 = sess.CopySHA256
			current.Changed = false
			current.DetectedAt = ""
			current.ByteSize = updated.Blob.ByteSize
			snapshot := *current
			m.mu.Unlock()
			a.notifyExternalEditChanged(snapshot)
		} else {
			m.mu.Unlock()
		}
	}
	a.triggerSyncAfterWrite()
	return updated, nil
}

// ReplaceNodeOriginalFile manually replaces a node's original blob from a
// local file (streamed into a new Asset), invalidating any external copy.
func (a *App) ReplaceNodeOriginalFile(ctx context.Context, nodeID, sourcePath string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath == "" {
		return nil, fmt.Errorf("app: replace source path is required")
	}
	abs, err := filepath.Abs(sourcePath)
	if err != nil {
		return nil, err
	}
	clean, err := platform.ValidateLocalFilePath(abs)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(clean)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	updated, err := v.ReplaceBlobAssetFromReader(ctx, strings.TrimSpace(nodeID), filepath.Base(clean), "", f)
	if err != nil {
		return nil, err
	}
	a.invalidateExternalSession(nodeID)
	a.triggerSyncAfterWrite()
	return updated, nil
}

func (a *App) invalidateExternalSession(nodeID string) {
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m != nil {
		m.removeSession(strings.TrimSpace(nodeID))
	}
}

// ExportNodeOriginalFile copies a node's original blob Asset out to outPath. If
// outPath is a directory or ends with a path separator, the blob filename is
// appended.
func (a *App) ExportNodeOriginalFile(ctx context.Context, nodeID, outPath string) (*OriginalFileExportResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	node, err := v.GetNode(ctx, strings.TrimSpace(nodeID))
	if err != nil {
		return nil, err
	}
	if node.Kind != vault.NodeKindDocument || node.Blob == nil {
		return nil, ErrExternalEditUnsupported
	}
	filename, err := sanitizeExternalEditFilename(node.Blob.Filename)
	if err != nil {
		return nil, err
	}
	dest := strings.TrimSpace(outPath)
	if dest == "" {
		return nil, ErrExportOutPathRequired
	}
	if strings.HasSuffix(dest, string(filepath.Separator)) || strings.HasSuffix(dest, "/") {
		dest = filepath.Join(dest, filename)
	} else if info, statErr := os.Stat(dest); statErr == nil && info.IsDir() {
		dest = filepath.Join(dest, filename)
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absDest), 0o755); err != nil {
		return nil, err
	}
	af, err := v.OpenAsset(ctx, node.Blob.AssetID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = af.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(absDest), ".export-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		_ = tmp.Close()
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	sha, size, err := copyReaderWithHash(ctx, tmp, af)
	if err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, absDest); err != nil {
		return nil, err
	}
	renamed = true
	return &OriginalFileExportResult{
		NodeID:    node.ID,
		Filename:  filename,
		OutPath:   absDest,
		MediaType: node.Blob.MimeType,
		ByteSize:  size,
		SHA256:    sha,
	}, nil
}

// ConvertNodeToKDoc converts an existing markdown or DOCX node in place into a
// KDoc node (validating the KDoc body, incrementing Rev, reindexing).
func (a *App) ConvertNodeToKDoc(ctx context.Context, nodeID string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	nodeID = strings.TrimSpace(nodeID)
	node, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Kind != vault.NodeKindDocument || node.Blob == nil {
		return nil, ErrUnsupportedConversion
	}
	var conv *convertedKDoc
	switch node.EffectiveDocType() {
	case vault.DocTypeMarkdown:
		_, raw, err := v.ReadAssetBytes(ctx, node.Blob.AssetID)
		if err != nil {
			return nil, err
		}
		conv, err = buildMarkdownKDoc(ctx, v, "", node.Blob.Filename, raw, node.Title)
		if err != nil {
			return nil, err
		}
	case vault.DocTypeFile:
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(node.Blob.Filename), "."))
		_, raw, err := v.ReadAssetBytes(ctx, node.Blob.AssetID)
		if err != nil {
			return nil, err
		}
		switch ext {
		case "docx":
			conv, err = buildDocxKDoc(ctx, v, node.Blob.Filename, raw, node.Title)
			if err != nil {
				return nil, err
			}
		case "md", "markdown":
			conv, err = buildMarkdownKDoc(ctx, v, "", node.Blob.Filename, raw, node.Title)
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedConversion, node.Blob.Filename)
		}
	default:
		return nil, fmt.Errorf("%w: doc_type %s", ErrUnsupportedConversion, node.EffectiveDocType())
	}
	updated, err := v.ConvertBlobNodeToKDoc(ctx, nodeID, conv.Body)
	if err != nil {
		return nil, err
	}
	a.invalidateExternalSession(nodeID)
	a.triggerSyncAfterWrite()
	return updated, nil
}

func (a *App) triggerSyncAfterWrite() {
	if a == nil {
		return
	}
	cfg, ok, err := a.WebDAVConfig()
	if err != nil || !ok || strings.TrimSpace(cfg.RemoteURL) == "" {
		return
	}
	go func() {
		_, _ = a.TriggerSync(context.Background())
	}()
}

// ExternalEditSessionState is an alias for GetExternalEditSession.
func (a *App) ExternalEditSessionState(nodeID string) (ExternalEditSession, bool) {
	return a.GetExternalEditSession(nodeID)
}

// GetExternalEditCopy is an alias for GetExternalEditSession.
func (a *App) GetExternalEditCopy(nodeID string) (ExternalEditSession, bool) {
	return a.GetExternalEditSession(nodeID)
}

// SyncExternalEditWriteback is an alias for WritebackExternalEdit.
func (a *App) SyncExternalEditWriteback(ctx context.Context, nodeID string) (*vault.Node, error) {
	return a.WritebackExternalEdit(ctx, nodeID)
}

// WritebackExternalEditCopy is an alias for WritebackExternalEdit.
func (a *App) WritebackExternalEditCopy(ctx context.Context, nodeID string) (*vault.Node, error) {
	return a.WritebackExternalEdit(ctx, nodeID)
}

// ReplaceNodeFile is an alias for ReplaceNodeOriginalFile.
func (a *App) ReplaceNodeFile(ctx context.Context, nodeID, sourcePath string) (*vault.Node, error) {
	return a.ReplaceNodeOriginalFile(ctx, nodeID, sourcePath)
}

// ExportOriginalFile is an alias for ExportNodeOriginalFile.
func (a *App) ExportOriginalFile(ctx context.Context, nodeID, outPath string) (*OriginalFileExportResult, error) {
	return a.ExportNodeOriginalFile(ctx, nodeID, outPath)
}

// ConvertToKDoc is an alias for ConvertNodeToKDoc.
func (a *App) ConvertToKDoc(ctx context.Context, nodeID string) (*vault.Node, error) {
	return a.ConvertNodeToKDoc(ctx, nodeID)
}
