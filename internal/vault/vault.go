package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// VaultMetaFilename is the synced vault identity file at the vault root.
	VaultMetaFilename = "vault.json"
	// DocsDirName is the synced directory holding node envelope files.
	DocsDirName = "docs"
	// AssetsDirName is the synced content-addressed attachment directory.
	AssetsDirName = "assets"
	// RuntimeDirName is the local-only runtime state directory (never synced).
	RuntimeDirName = ".vault"
	// IndexDBFilename is the local SQLite FTS/index database under .vault.
	IndexDBFilename = "index.db"
	// SyncStateDBFilename is the local SQLite sync state database under .vault.
	SyncStateDBFilename = "sync_state.db"

	// MinSupportedSchemaVersion is the oldest vault metadata schema version opened without migration.
	MinSupportedSchemaVersion = 1
	// CurrentSchemaVersion is the current vault metadata schema version.
	CurrentSchemaVersion = 2
	// KDocSchemaVersion is the supported KDoc AST schema version.
	KDocSchemaVersion = 1
	// DefaultTrashRetention is the soft-delete retention period before physical purge.
	DefaultTrashRetention = 30 * 24 * time.Hour
	// DefaultAssetGCSafetyWindow protects recently created assets from manual GC.
	DefaultAssetGCSafetyWindow = 7 * 24 * time.Hour
	// DefaultExtractionTimeout bounds one background content extraction job.
	DefaultExtractionTimeout = 2 * time.Minute
)

// Meta is the synced vault identity stored in vault.json.
type Meta struct {
	VaultID           string    `json:"vault_id"`
	SchemaVersion     int       `json:"schema_version"`
	KDocSchemaVersion int       `json:"kdoc_schema_version"`
	CreatedAt         time.Time `json:"created_at"`
}

// Options configures a Vault instance (clock and trash retention are injectable for tests).
type Options struct {
	Clock               func() time.Time
	TrashRetention      time.Duration
	AssetGCSafetyWindow time.Duration
	MaxAssetBytes       int64
	Cipher              BlobCipher
	PDFPageExtractor    PDFPageExtractor
	ExtractionTimeout   time.Duration
}

// Option mutates Vault options.
type Option func(*Options)

// WithMaxAssetBytes overrides the per-asset size limit (default 256MB).
func WithMaxAssetBytes(limit int64) Option {
	return func(o *Options) {
		if limit > 0 {
			o.MaxAssetBytes = limit
		}
	}
}

// WithClock injects a deterministic clock for timestamps and retention checks.
func WithClock(clock func() time.Time) Option {
	return func(o *Options) {
		if clock != nil {
			o.Clock = clock
		}
	}
}

// WithTrashRetention sets the soft-delete retention period before PurgeExpiredTrash deletes nodes.
func WithTrashRetention(retention time.Duration) Option {
	return func(o *Options) {
		if retention > 0 {
			o.TrashRetention = retention
		}
	}
}

// WithPDFPageExtractor installs the offscreen PDF page text extractor.
func WithPDFPageExtractor(extractor PDFPageExtractor) Option {
	return func(o *Options) {
		o.PDFPageExtractor = extractor
	}
}

// WithExtractionTimeout overrides the per-job background extraction timeout.
func WithExtractionTimeout(timeout time.Duration) Option {
	return func(o *Options) {
		if timeout > 0 {
			o.ExtractionTimeout = timeout
		}
	}
}

// WithAssetGCSafetyWindow sets the minimum age before an unreferenced asset
// may be physically removed by manual asset GC.
func WithAssetGCSafetyWindow(window time.Duration) Option {
	return func(o *Options) {
		if window > 0 {
			o.AssetGCSafetyWindow = window
		}
	}
}

func resolveOptions(opts []Option) Options {
	o := Options{
		Clock:               time.Now,
		TrashRetention:      DefaultTrashRetention,
		AssetGCSafetyWindow: DefaultAssetGCSafetyWindow,
		MaxAssetBytes:       DefaultMaxAssetBytes,
		Cipher:              NoopCipher{},
		ExtractionTimeout:   DefaultExtractionTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.TrashRetention <= 0 {
		o.TrashRetention = DefaultTrashRetention
	}
	if o.AssetGCSafetyWindow <= 0 {
		o.AssetGCSafetyWindow = DefaultAssetGCSafetyWindow
	}
	if o.MaxAssetBytes <= 0 {
		o.MaxAssetBytes = DefaultMaxAssetBytes
	}
	if o.Cipher == nil {
		o.Cipher = NoopCipher{}
	}
	if o.ExtractionTimeout <= 0 {
		o.ExtractionTimeout = DefaultExtractionTimeout
	}
	return o
}

// Vault is a single active vault workspace. All synced files live under the
// vault root (vault.json, docs/, assets/); all derived/local state lives under
// .vault/.
type Vault struct {
	root       string
	meta       Meta
	opts       Options
	index      *IndexDB
	syncState  *SyncStateDB
	extractors *ContentExtractorRegistry
	indexQueue *indexQueue

	pdfExtractorMu sync.RWMutex
	pdfExtractor   PDFPageExtractor

	indexWarnMu   sync.RWMutex
	indexWarnings map[string]error

	assetGCMu           sync.RWMutex
	assetGCSafetyWindow time.Duration

	mu             sync.RWMutex
	notifyMu       sync.Mutex
	writeListeners []func(nodeID string)

	// Own-write suppression so the fsnotify watcher ignores files persisted by
	// this Vault instance (including atomic renames and purges).
	selfWrites  map[string]string
	selfDeletes map[string]bool

	watcherMu sync.Mutex
	watcher   *Watcher
}

// CreateVault creates a new vault at root (creating directories as needed),
// writes vault.json, and initializes the local runtime zone.
func CreateVault(ctx context.Context, root string, opts ...Option) (*Vault, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("vault: empty vault root")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("vault: resolve vault root: %w", err)
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return nil, fmt.Errorf("vault: create vault root: %w", err)
	}

	metaPath := filepath.Join(absRoot, VaultMetaFilename)
	if _, err := os.Stat(metaPath); err == nil {
		return nil, ErrVaultExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: stat vault metadata: %w", err)
	}

	resolved := resolveOptions(opts)
	now := resolved.Clock().UTC()
	vaultID, err := NewID(now)
	if err != nil {
		return nil, err
	}
	meta := Meta{
		VaultID:           vaultID,
		SchemaVersion:     CurrentSchemaVersion,
		KDocSchemaVersion: KDocSchemaVersion,
		CreatedAt:         now,
	}
	rawMeta, err := CanonicalJSON(meta)
	if err != nil {
		return nil, err
	}
	sealedMeta, err := resolved.Cipher.Encrypt(rawMeta)
	if err != nil {
		return nil, fmt.Errorf("vault: encrypt vault.json: %w", err)
	}
	if err := writeFileAtomic(absRoot, metaPath, sealedMeta); err != nil {
		return nil, fmt.Errorf("vault: write vault.json: %w", err)
	}
	return openVaultAt(ctx, absRoot, meta, resolved)
}

// OpenVault opens an existing vault directory and initializes its local runtime zone.
func OpenVault(ctx context.Context, root string, opts ...Option) (*Vault, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("vault: empty vault root")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("vault: resolve vault root: %w", err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotVault
		}
		return nil, fmt.Errorf("vault: stat vault root: %w", err)
	}
	if !info.IsDir() {
		return nil, ErrNotVault
	}
	resolved := resolveOptions(opts)
	rawMeta, err := os.ReadFile(filepath.Join(absRoot, VaultMetaFilename))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotVault
		}
		return nil, fmt.Errorf("vault: read vault.json: %w", err)
	}
	plainMeta, err := resolved.Cipher.Decrypt(rawMeta)
	if err != nil {
		return nil, fmt.Errorf("vault: decrypt vault.json: %w", err)
	}
	var meta Meta
	if err := json.Unmarshal(plainMeta, &meta); err != nil {
		return nil, fmt.Errorf("%w: parse vault.json: %v", ErrNotVault, err)
	}
	if strings.TrimSpace(meta.VaultID) == "" {
		return nil, fmt.Errorf("%w: vault.json missing vault_id", ErrNotVault)
	}
	if meta.SchemaVersion < MinSupportedSchemaVersion || meta.SchemaVersion > CurrentSchemaVersion || meta.KDocSchemaVersion != KDocSchemaVersion {
		return nil, fmt.Errorf("%w: vault schema %d / kdoc %d", ErrUnsupportedSchema, meta.SchemaVersion, meta.KDocSchemaVersion)
	}
	return openVaultAt(ctx, absRoot, meta, resolved)
}

func openVaultAt(ctx context.Context, absRoot string, meta Meta, opts Options) (*Vault, error) {
	v := &Vault{
		root:                absRoot,
		meta:                meta,
		opts:                opts,
		assetGCSafetyWindow: opts.AssetGCSafetyWindow,
		selfWrites:          map[string]string{},
		selfDeletes:         map[string]bool{},
		extractors:          DefaultContentExtractorRegistry(),
		indexWarnings:       map[string]error{},
		pdfExtractor:        opts.PDFPageExtractor,
	}
	if err := v.ensureLayout(); err != nil {
		return nil, err
	}
	indexPath := filepath.Join(v.RuntimeDir(), IndexDBFilename)
	index, err := openIndexDBWithRecovery(ctx, indexPath)
	if err != nil {
		return nil, err
	}
	v.index = index
	syncState, err := OpenSyncStateDB(ctx, filepath.Join(v.RuntimeDir(), SyncStateDBFilename))
	if err != nil {
		_ = index.Close()
		return nil, err
	}
	v.syncState = syncState
	v.indexQueue = newIndexQueue(v)
	v.mu.Lock()
	err = v.reconcileIndexLocked(ctx)
	v.mu.Unlock()
	if err != nil && ctx.Err() == nil && isSQLiteCorruptError(err) {
		// Rebuild a corrupt index database cleanly once.
		if v.indexQueue != nil {
			v.indexQueue.Close()
		}
		_ = index.Close()
		removeSQLiteFiles(indexPath)
		reopened, rerr := OpenIndexDB(ctx, indexPath)
		if rerr != nil {
			_ = syncState.Close()
			return nil, rerr
		}
		v.index = reopened
		v.indexQueue = newIndexQueue(v)
		v.mu.Lock()
		err = v.reconcileIndexLocked(ctx)
		v.mu.Unlock()
	}
	if err != nil {
		if v.indexQueue != nil {
			v.indexQueue.Close()
		}
		_ = syncState.Close()
		_ = v.index.Close()
		return nil, err
	}
	return v, nil
}

func openIndexDBWithRecovery(ctx context.Context, indexPath string) (*IndexDB, error) {
	index, err := OpenIndexDB(ctx, indexPath)
	if err == nil || ctx.Err() != nil || !isSQLiteCorruptError(err) {
		return index, err
	}
	info, serr := os.Stat(indexPath)
	if serr != nil || info.IsDir() {
		return nil, err
	}
	removeSQLiteFiles(indexPath)
	return OpenIndexDB(ctx, indexPath)
}

func isSQLiteCorruptError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not a database") ||
		strings.Contains(msg, "malformed") ||
		strings.Contains(msg, "corrupt") ||
		strings.Contains(msg, "sqlite_notadb") ||
		strings.Contains(msg, "sqlite_corrupt")
}

func removeSQLiteFiles(dbPath string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dbPath + suffix)
	}
}

func (v *Vault) ensureLayout() error {
	dirs := []string{
		v.Root(),
		v.DocsDir(),
		v.AssetsDir(),
		v.RuntimeDir(),
		filepath.Join(v.RuntimeDir(), "proposals"),
		filepath.Join(v.RuntimeDir(), "conflicts"),
		filepath.Join(v.RuntimeDir(), "cache"),
		filepath.Join(v.RuntimeDir(), "tmp"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("vault: create directory %s: %w", dir, err)
		}
	}
	return nil
}

// Close closes the local runtime databases and stops any running watcher.
func (v *Vault) Close() error {
	if v == nil {
		return nil
	}
	var errs []error
	v.watcherMu.Lock()
	w := v.watcher
	v.watcher = nil
	v.watcherMu.Unlock()
	if w != nil {
		if err := w.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if v.indexQueue != nil {
		v.indexQueue.Close()
	}
	if v.syncState != nil {
		if err := v.syncState.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if v.index != nil {
		if err := v.index.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Root returns the absolute vault root path.
func (v *Vault) Root() string { return v.root }

// Meta returns the vault identity metadata.
func (v *Vault) Meta() Meta { return v.meta }

// DocsDir returns the synced node directory path.
func (v *Vault) DocsDir() string { return filepath.Join(v.root, DocsDirName) }

// AssetsDir returns the synced content-addressed asset directory path.
func (v *Vault) AssetsDir() string { return filepath.Join(v.root, AssetsDirName) }

// RuntimeDir returns the local-only runtime directory path (.vault).
func (v *Vault) RuntimeDir() string { return filepath.Join(v.root, RuntimeDirName) }

// TempDir returns the local-only scratch directory under .vault/tmp, on the
// same filesystem as assets/ so temp files can be atomically renamed into place.
func (v *Vault) TempDir() string { return v.tempDir() }

// IndexDB returns the local FTS/index database handle.
func (v *Vault) IndexDB() *IndexDB { return v.index }

// PDFPageExtractor returns the configured offscreen PDF page extractor, if any.
func (v *Vault) PDFPageExtractor() PDFPageExtractor {
	if v == nil {
		return nil
	}
	v.pdfExtractorMu.RLock()
	defer v.pdfExtractorMu.RUnlock()
	return v.pdfExtractor
}

// SetPDFPageExtractor installs or replaces the offscreen PDF page extractor.
func (v *Vault) SetPDFPageExtractor(extractor PDFPageExtractor) {
	if v == nil {
		return
	}
	v.pdfExtractorMu.Lock()
	v.pdfExtractor = extractor
	v.pdfExtractorMu.Unlock()
}

// ExtractionTimeout returns the per-job extraction timeout.
func (v *Vault) ExtractionTimeout() time.Duration {
	if v == nil || v.opts.ExtractionTimeout <= 0 {
		return DefaultExtractionTimeout
	}
	return v.opts.ExtractionTimeout
}

// RescheduleDocumentIndexing re-enqueues extraction for every active document
// (used after installing a PDF page extractor on an already-open vault).
func (v *Vault) RescheduleDocumentIndexing(ctx context.Context) error {
	if v == nil || v.indexQueue == nil {
		return nil
	}
	v.mu.RLock()
	nodes, err := v.loadAllNodesLocked()
	v.mu.RUnlock()
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n == nil || n.IsDeleted() || n.Kind != NodeKindDocument {
			continue
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		v.indexQueue.Schedule(n)
	}
	return nil
}

// NotifyAssetAvailable re-enqueues any active document referencing assetID so
// deferred extraction (e.g. PDF body text) can run once Lazy Asset Fetch lands.
func (v *Vault) NotifyAssetAvailable(ctx context.Context, assetID string) {
	if v == nil || v.index == nil || v.indexQueue == nil {
		return
	}
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return
	}
	ids, err := v.index.documentIDsForAsset(ctx, sha)
	if err != nil {
		return
	}
	for _, id := range ids {
		v.mu.RLock()
		node, nerr := v.readNodeFileLocked(id)
		v.mu.RUnlock()
		if nerr != nil || node == nil || node.IsDeleted() || node.Kind != NodeKindDocument {
			continue
		}
		if node.Blob == nil {
			continue
		}
		v.indexQueue.Schedule(node)
	}
}

// ContentExtractors returns the vault's pluggable content extractor registry.
func (v *Vault) ContentExtractors() *ContentExtractorRegistry {
	if v == nil {
		return nil
	}
	return v.extractors
}

// RegisterContentExtractor adds an extractor for docType (consulted first).
func (v *Vault) RegisterContentExtractor(docType DocType, extractor ContentExtractor) error {
	if v == nil || v.extractors == nil {
		return errors.New("vault: content extractor registry unavailable")
	}
	return v.extractors.Register(docType, extractor)
}

// SyncState returns the local sync state database handle.
func (v *Vault) SyncState() *SyncStateDB { return v.syncState }

// TrashRetention returns the configured soft-delete retention period.
func (v *Vault) TrashRetention() time.Duration {
	if v == nil {
		return DefaultTrashRetention
	}
	return v.opts.TrashRetention
}

// AssetGCSafetyWindow returns the minimum age before unreferenced assets can be GC'd.
func (v *Vault) AssetGCSafetyWindow() time.Duration {
	if v == nil {
		return DefaultAssetGCSafetyWindow
	}
	v.assetGCMu.RLock()
	defer v.assetGCMu.RUnlock()
	return v.assetGCSafetyWindow
}

// SetAssetGCSafetyWindow updates the safety window for future manual asset GC runs.
func (v *Vault) SetAssetGCSafetyWindow(window time.Duration) {
	if v == nil {
		return
	}
	if window < 0 {
		window = 0
	}
	v.assetGCMu.Lock()
	v.assetGCSafetyWindow = window
	v.assetGCMu.Unlock()
}

// MaxAssetBytes returns the configured per-asset byte limit.
func (v *Vault) MaxAssetBytes() int64 {
	if v == nil || v.opts.MaxAssetBytes <= 0 {
		return DefaultMaxAssetBytes
	}
	return v.opts.MaxAssetBytes
}

// Cipher returns the vault's BlobCipher (NoopCipher by default).
func (v *Vault) Cipher() BlobCipher {
	if v == nil || v.opts.Cipher == nil {
		return NoopCipher{}
	}
	return v.opts.Cipher
}

func (v *Vault) encryptBlob(plaintext []byte) ([]byte, error) {
	return v.Cipher().Encrypt(plaintext)
}

func (v *Vault) decryptBlob(ciphertext []byte) ([]byte, error) {
	return v.Cipher().Decrypt(ciphertext)
}

// OnNodeChanged registers a listener invoked after a node envelope is written
// by a local mutation (not by remote sync application). The callback must not
// call back into the Vault synchronously. It returns an unsubscribe function.
func (v *Vault) OnNodeChanged(fn func(nodeID string)) func() {
	if v == nil || fn == nil {
		return func() {}
	}
	v.notifyMu.Lock()
	idx := len(v.writeListeners)
	v.writeListeners = append(v.writeListeners, fn)
	v.notifyMu.Unlock()
	return func() {
		v.notifyMu.Lock()
		defer v.notifyMu.Unlock()
		if idx >= 0 && idx < len(v.writeListeners) {
			// Mark removed rather than shifting indices captured elsewhere.
			v.writeListeners[idx] = nil
		}
	}
}

func (v *Vault) notifyNodeChanged(nodeID string) {
	v.notifyMu.Lock()
	listeners := append([]func(string){}, v.writeListeners...)
	v.notifyMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(nodeID)
		}
	}
}

func (v *Vault) now() time.Time { return v.opts.Clock().UTC() }

func (v *Vault) nodePath(id string) string {
	return filepath.Join(v.DocsDir(), NodeFilename(id))
}

func (v *Vault) tempDir() string {
	return filepath.Join(v.RuntimeDir(), "tmp")
}

func writeFileAtomic(tmpDir, target string, data []byte) error {
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(tmpDir, "write-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		cleanup()
		return err
	}
	return nil
}

// Now returns the vault's configured clock time in UTC.
func (v *Vault) Now() time.Time {
	if v == nil {
		return time.Now().UTC()
	}
	return v.now()
}
