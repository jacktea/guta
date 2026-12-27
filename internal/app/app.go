// Package app exposes the core application facade over a single active Vault.
package app

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jacktea/guta/internal/export"
	"github.com/jacktea/guta/internal/secretstore"
	"github.com/jacktea/guta/internal/vault"
	_ "github.com/jacktea/guta/internal/vault/adapters/kdoc"
	"github.com/jacktea/guta/internal/websync"
)

type exportMermaidRenderer = export.MermaidRenderer

// ErrNoActiveVault indicates no vault is currently active for the application.
var ErrNoActiveVault = errors.New("app: no active vault")

// App owns the single active Vault workspace and exposes the core tree/trash
// operations used by the desktop shell and downstream tool surfaces.
type App struct {
	mu     sync.RWMutex
	active *vault.Vault
	gcMu   sync.Mutex
	propMu sync.Mutex

	propListenersMu  sync.Mutex
	propListeners    []func()
	vaultListenersMu sync.Mutex
	vaultListeners   []func(*vault.Vault)

	vaultPersistMu sync.RWMutex
	vaultPersist   func(root string) error

	syncMu        sync.Mutex
	engine        *websync.Engine
	engineVault   *vault.Vault
	secretStore   secretstore.Store
	syncClock     websync.Clock
	httpClient    *http.Client
	debounceDelay time.Duration
	pollInterval  time.Duration
	guard         websync.HostGuard
	refresher     websync.HotRefresher
	syncStarted   bool
	syncCtx       context.Context

	listenersMu     sync.Mutex
	eventListeners  []func(websync.Event)
	statusListeners []func(websync.Status)

	settingsMu      sync.RWMutex
	exportSettings  ExportSettings
	mermaidRenderer exportMermaidRenderer

	themeResolverMu sync.RWMutex
	themeResolver   ThemeResolver

	pdfExtractorMu sync.RWMutex
	pdfExtractor   vault.PDFPageExtractor

	extMu          sync.Mutex
	extManager     *externalEditManager
	extOpenerMu    sync.RWMutex
	extOpener      func(string) error
	extListenersMu sync.Mutex
	extListeners   []func(ExternalEditSession)
}

// New creates an App with no active vault. The default secret store is in-memory;
// the desktop entrypoint injects the macOS Keychain store explicitly.
func New() *App {
	return &App{
		secretStore: secretstore.NewMemoryStore(),
		syncClock:   websync.SystemClock{},
	}
}

// SetActiveVaultPersistence installs a local-only hook invoked whenever the
// active vault changes (root path on create/open, empty string on close). The
// GUI entrypoint wires this to platform.SaveActiveVaultPath so the headless
// `guta mcp` CLI can open the same vault when the GUI is not running.
func (a *App) SetActiveVaultPersistence(fn func(root string) error) {
	if a == nil {
		return
	}
	a.vaultPersistMu.Lock()
	a.vaultPersist = fn
	a.vaultPersistMu.Unlock()
}

func (a *App) persistActiveVault(root string) {
	if a == nil {
		return
	}
	a.vaultPersistMu.RLock()
	fn := a.vaultPersist
	a.vaultPersistMu.RUnlock()
	if fn != nil {
		_ = fn(root)
	}
}

// CreateVault creates a new vault at root and makes it the single active vault,
// closing any previously active vault.
func (a *App) CreateVault(ctx context.Context, root string, opts ...vault.Option) (*vault.Vault, error) {
	a.closeExternalEdit()
	if ext := a.PDFPageExtractor(); ext != nil {
		opts = append(opts, vault.WithPDFPageExtractor(ext))
	}
	v, err := vault.CreateVault(ctx, root, opts...)
	if err != nil {
		return nil, err
	}
	old := a.swapActive(v)
	a.closeEngineFor(old)
	if old != nil {
		_ = old.Close()
	}
	_, _ = a.ensureEngine()
	a.persistActiveVault(v.Root())
	a.notifyVaultChanged(v)
	return v, nil
}

// OpenVault opens an existing vault and makes it the single active vault.
func (a *App) OpenVault(ctx context.Context, root string, opts ...vault.Option) (*vault.Vault, error) {
	a.closeExternalEdit()
	if ext := a.PDFPageExtractor(); ext != nil {
		opts = append(opts, vault.WithPDFPageExtractor(ext))
	}
	v, err := vault.OpenVault(ctx, root, opts...)
	if err != nil {
		return nil, err
	}
	old := a.swapActive(v)
	a.closeEngineFor(old)
	if old != nil {
		_ = old.Close()
	}
	_, _ = a.ensureEngine()
	a.persistActiveVault(v.Root())
	a.notifyVaultChanged(v)
	// Automatic conservative cleanup of expired trash (local + bound remote).
	_, _ = a.PurgeExpiredTrash(ctx)
	return v, nil
}

// SwitchVault is an explicit alias for OpenVault used by settings/workspace switching.
func (a *App) SwitchVault(ctx context.Context, root string, opts ...vault.Option) (*vault.Vault, error) {
	return a.OpenVault(ctx, root, opts...)
}

func (a *App) swapActive(next *vault.Vault) *vault.Vault {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.active
	a.active = next
	return old
}

// Close closes the active vault and clears the workspace.
func (a *App) Close() error {
	a.closeExternalEdit()
	a.mu.Lock()
	old := a.active
	a.active = nil
	a.mu.Unlock()
	a.closeEngineFor(old)
	a.persistActiveVault("")
	a.notifyVaultChanged(nil)
	if old != nil {
		return old.Close()
	}
	return nil
}

// SetPDFPageExtractor installs the offscreen PDF page text extractor for new
// and currently active vaults, rescheduling PDF extraction when possible.
func (a *App) SetPDFPageExtractor(extractor vault.PDFPageExtractor) {
	if a == nil {
		return
	}
	a.pdfExtractorMu.Lock()
	a.pdfExtractor = extractor
	a.pdfExtractorMu.Unlock()
	if v := a.ActiveVault(); v != nil {
		v.SetPDFPageExtractor(extractor)
		if extractor != nil {
			go func() { _ = v.RescheduleDocumentIndexing(context.Background()) }()
		}
	}
}

// PDFPageExtractor returns the configured offscreen PDF page extractor.
func (a *App) PDFPageExtractor() vault.PDFPageExtractor {
	if a == nil {
		return nil
	}
	a.pdfExtractorMu.RLock()
	defer a.pdfExtractorMu.RUnlock()
	return a.pdfExtractor
}

// DocumentExtractionMeta returns persisted extraction metadata for one node.
func (a *App) DocumentExtractionMeta(ctx context.Context, docID string) (vault.DocumentExtractionMeta, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.DocumentExtractionMeta{}, err
	}
	return v.DocumentExtractionMeta(ctx, docID)
}

// ActiveVault returns the currently active vault, or nil if none is open.
func (a *App) ActiveVault() *vault.Vault {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.active
}

// VaultInfo returns the active vault metadata, if any.
func (a *App) VaultInfo() (vault.Meta, bool) {
	v := a.ActiveVault()
	if v == nil {
		return vault.Meta{}, false
	}
	return v.Meta(), true
}

func (a *App) requireVault() (*vault.Vault, error) {
	v := a.ActiveVault()
	if v == nil {
		return nil, ErrNoActiveVault
	}
	return v, nil
}

// CreateNode delegates to the active vault.
func (a *App) CreateNode(ctx context.Context, in vault.CreateNodeInput) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.CreateNode(ctx, in)
}

// CreateFolder creates a folder node under parentID (nil means root).
func (a *App) CreateFolder(ctx context.Context, parentID *string, title string) (*vault.Node, error) {
	return a.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindFolder,
		Title:    title,
		ParentID: parentID,
	})
}

// CreateKDocNode delegates KDoc node creation (validating, canonicalizing, and
// externalizing the body to objects/) to the active vault.
func (a *App) CreateKDocNode(ctx context.Context, in vault.CreateKDocNodeInput) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.CreateKDocNode(ctx, in)
}

// CreateDocument creates a KDoc document node under parentID (nil means root).
func (a *App) CreateDocument(ctx context.Context, parentID *string, title string, kdoc map[string]any) (*vault.Node, error) {
	return a.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    title,
		ParentID: parentID,
		Kdoc:     kdoc,
	})
}

// ReadNodeKDoc reads and decodes the externalized KDoc JSON payload for node.
func (a *App) ReadNodeKDoc(node *vault.Node) (map[string]any, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.ReadNodeKDoc(node)
}

// ReadKDocBody loads a KDoc node and its externalized canonical JSON body.
func (a *App) ReadKDocBody(ctx context.Context, docID string) (*vault.Node, map[string]any, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, nil, err
	}
	return v.ReadKDocBody(ctx, docID)
}

// GetNode reads a node from the active vault.
func (a *App) GetNode(ctx context.Context, id string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.GetNode(ctx, id)
}

// ListNodes lists nodes from the active vault.
func (a *App) ListNodes(ctx context.Context, filter vault.ListFilter) ([]vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.ListNodes(ctx, filter)
}

// ListTrash lists soft-deleted nodes from the active vault.
func (a *App) ListTrash(ctx context.Context) ([]vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.ListTrash(ctx)
}

// RenameNode updates a node title in the active vault.
func (a *App) RenameNode(ctx context.Context, id, title string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.RenameNode(ctx, id, title)
}

// SetSortOrder updates a node sort_order in the active vault.
func (a *App) SetSortOrder(ctx context.Context, id string, sortOrder int64) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.SetSortOrder(ctx, id, sortOrder)
}

// SetTags updates a node tags in the active vault.
func (a *App) SetTags(ctx context.Context, id string, tags []string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.SetTags(ctx, id, tags)
}

// MoveNode reparents a node in the active vault.
func (a *App) MoveNode(ctx context.Context, id string, parentID *string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.MoveNode(ctx, id, parentID)
}

// UpdateDocument replaces a document body in the active vault.
func (a *App) UpdateDocument(ctx context.Context, id string, kdoc map[string]any) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.UpdateDocument(ctx, id, kdoc)
}

// DeleteNode cascade soft-deletes a node in the active vault.
func (a *App) DeleteNode(ctx context.Context, id string) (vault.DeleteResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.DeleteResult{}, err
	}
	return v.DeleteNode(ctx, id)
}

// RestoreNode restores a soft-deleted node with the given strategy.
func (a *App) RestoreNode(ctx context.Context, id string, strategy vault.RestoreStrategy) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.RestoreNode(ctx, id, strategy)
}

// Search runs block-level FTS5 search over the active vault (the stable
// vault_search backend for the command palette and MCP).
func (a *App) Search(ctx context.Context, req vault.SearchRequest) (vault.SearchResponse, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.SearchResponse{}, err
	}
	return v.Search(ctx, req)
}

// GetDocumentLinks returns indexed outlinks and backlinks for one document.
func (a *App) GetDocumentLinks(ctx context.Context, docID string) (vault.DocumentLinks, error) {
	v, err := a.requireVault()
	if err != nil {
		return vault.DocumentLinks{}, err
	}
	return v.GetDocumentLinks(ctx, docID)
}

// ResolveDocumentTitle returns the indexed title for a document ID.
func (a *App) ResolveDocumentTitle(ctx context.Context, docID string) (string, error) {
	v, err := a.requireVault()
	if err != nil {
		return "", err
	}
	return v.GetDocumentTitle(ctx, docID)
}

// RebuildIndex deterministically rebuilds the full-text/backlink index.
func (a *App) RebuildIndex(ctx context.Context) error {
	v, err := a.requireVault()
	if err != nil {
		return err
	}
	return v.RebuildIndex(ctx)
}

// StartWatcher starts the nodes/ fsnotify watcher on the active vault.
func (a *App) StartWatcher(ctx context.Context, opts ...vault.WatcherOption) (*vault.Watcher, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.StartWatcher(ctx, opts...)
}
