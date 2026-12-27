package desktop

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/agent"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/export"
	"github.com/jacktea/guta/internal/llm"
	"github.com/jacktea/guta/internal/platform"
	"github.com/jacktea/guta/internal/secretstore"
	"github.com/jacktea/guta/internal/sitepublish"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

// HostShortcutSpec maps a canonical shortcut ID (matching KdocEditor.ignoredShortcuts)
// to its native MyGo UI modifier and key binding.
type HostShortcutSpec struct {
	ID   string
	Mods ui.Modifiers
	Key  ui.Key
}

// HostShortcutSpecs defines the single source of truth for host-owned shortcuts.
var HostShortcutSpecs = []HostShortcutSpec{
	{ID: "Mod-p", Mods: ui.Cmd, Key: ui.KeyP},
	{ID: "Mod-s", Mods: ui.Cmd, Key: ui.KeyS},
	{ID: "Mod-w", Mods: ui.Cmd, Key: ui.KeyW},
	{ID: "Mod-t", Mods: ui.Cmd, Key: ui.KeyT},
	{ID: "Mod-Shift-f", Mods: ui.Cmd | ui.Shift, Key: ui.KeyF},
}

// HostShortcutIDs returns the ordered list of host-owned shortcut IDs.
func HostShortcutIDs() []string {
	ids := make([]string, len(HostShortcutSpecs))
	for i, spec := range HostShortcutSpecs {
		ids[i] = spec.ID
	}
	return ids
}

// ShellState holds the reactive UI state for the Guta desktop shell.
type ShellState struct {
	mu      sync.Mutex
	postFn  func(func())
	history []string
	app     *app.App

	WebView         *ui.Signal[ui.NativeWebView]
	PaletteOpen     *ui.Signal[bool]
	LastShortcut    *ui.Signal[string]
	ShortcutHistory *ui.Signal[[]string]

	// Vault workspace + native tree/trash state.
	VaultPath         *ui.Signal[string]
	VaultID           *ui.Signal[string]
	TreeItems         *ui.Signal[[]TreeItem]
	TrashItems            *ui.Signal[[]TrashItem]
	SelectedNodeID        *ui.Signal[string]
	TrashOpen             *ui.Signal[bool]
	TrashSelectedIDs      *ui.Signal[[]string]
	TrashSearchQuery      *ui.Signal[string]
	TrashTypeFilter       *ui.Signal[string]
	TrashConfirmOpen      *ui.Signal[bool]
	TrashConfirmAction    *ui.Signal[string]
	TrashConfirmIDs       *ui.Signal[[]string]
	TrashBatchRestoreOpen *ui.Signal[bool]
	TrashBatchRestoreIDs  *ui.Signal[[]string]
	SettingsOpen          *ui.Signal[bool]
	VaultPathInput    *ui.Signal[string]
	NewItemTitle      *ui.Signal[string]
	NodeTitleInput    *ui.Signal[string]
	MoveTargetID      *ui.Signal[string]
	SortOrderInput    *ui.Signal[string]
	RestoreDialogOpen *ui.Signal[bool]
	RestorePrompt     *ui.Signal[*RestorePrompt]
	StatusMessage     *ui.Signal[string]

	// Offline import/export and Typst settings state.
	ImportDialogOpen    *ui.Signal[bool]
	ImportFilePath      *ui.Signal[string]
	ImportConvertToKDoc *ui.Signal[bool]
	ExportDialogOpen    *ui.Signal[bool]
	ExportOutPath       *ui.Signal[string]
	TypstAvailable      *ui.Signal[bool]
	TypstStatusText     *ui.Signal[string]
	TypstGuidance       *ui.Signal[string]
	TypstBinPathInput   *ui.Signal[string]
	TypstDownloadURL    *ui.Signal[string]

	// Static site publish dialog & local preview state.
	PublishDialogOpen            *ui.Signal[bool]
	PublishTitle                 *ui.Signal[string]
	PublishSubtitle              *ui.Signal[string]
	PublishLocale                *ui.Signal[string]
	PublishThemeMode             *ui.Signal[string]
	PublishLightThemeID          *ui.Signal[string]
	PublishDarkThemeID           *ui.Signal[string]
	PublishRootNodeID            *ui.Signal[string]
	PublishHomeNodeID            *ui.Signal[string]
	PublishExcludeTags           *ui.Signal[string]
	PublishIncludePDFAnnotations *ui.Signal[bool]
	PublishOutputDir             *ui.Signal[string]
	PublishRunning               *ui.Signal[bool]
	PublishProgressText          *ui.Signal[string]
	PublishError                 *ui.Signal[string]
	PublishReport                *ui.Signal[*sitepublish.PublishReport]
	PublishWarningsOpen          *ui.Signal[bool]
	PublishConfirmForceOpen      *ui.Signal[bool]
	PublishConfirmForceDir       *ui.Signal[string]
	PublishConfirmForceAction    *ui.Signal[string]
	PublishPreviewRunning        *ui.Signal[bool]
	PublishPreviewURL            *ui.Signal[string]
	PublishPreviewDir            *ui.Signal[string]

	// Multi-tab state and editor runtime.
	Tabs        *ui.Signal[[]TabInfo]
	ActiveTabID *ui.Signal[string]
	FileCard    *ui.Signal[*FileCardInfo]

	// Global command palette / vault search state.
	PaletteQuery   *ui.Signal[string]
	PaletteResults *ui.Signal[[]vault.SearchResult]
	PaletteStatus  *ui.Signal[string]

	// WebDAV settings and sync status/conflict indicators.
	WebDAVURLInput      *ui.Signal[string]
	WebDAVUsernameInput *ui.Signal[string]
	WebDAVPasswordInput *ui.Signal[string]
	SyncAllOffline      *ui.Signal[bool]
	SyncStatusText      *ui.Signal[string]
	SyncState           *ui.Signal[string]
	SyncRunning         *ui.Signal[bool]
	SyncConflictCount   *ui.Signal[int]
	SyncConflicts       *ui.Signal[[]websync.Conflict]
	ConflictsOpen       *ui.Signal[bool]
	ConflictBanner      *ui.Signal[string]
	ConflictMergeOpen   *ui.Signal[bool]
	ConflictMergePanel  *ui.Signal[*ConflictMergePanel]

	// Proposal queue / diff review state.
	ProposalCount      *ui.Signal[int]
	Proposals          *ui.Signal[[]app.Proposal]
	ProposalsOpen      *ui.Signal[bool]
	ProposalBanner     *ui.Signal[string]
	ProposalDiffOpen   *ui.Signal[bool]
	ProposalMergePanel *ui.Signal[*ProposalMergePayload]

	// Manual asset GC settings/report state.
	AssetGCSafetyDaysInput *ui.Signal[string]
	AssetGCReport          *ui.Signal[string]

	// Obsidian-style workspace layout, multi-theme & i18n state.
	Locale            *ui.Signal[string]
	ThemeMode         *ui.Signal[string]
	ThemeID           *ui.Signal[string]
	LightThemeID      *ui.Signal[string]
	DarkThemeID       *ui.Signal[string]
	AvailableThemes   *ui.Signal[[]ThemeDefinition]
	ThemeWarning      *ui.Signal[string]
	RecentVaults      *ui.Signal[[]platform.VaultEntry]
	SettingsTab       *ui.Signal[string]
	ExpandedToolCards *ui.Signal[[]string]
	LeftSidebarOpen   *ui.Signal[bool]
	LeftSidebarWidth  *ui.Signal[float32]
	AISidebarWidth    *ui.Signal[float32]
	CollapsedFolders  *ui.Signal[[]string]
	QuickCreateMode   *ui.Signal[string]
	DocTitleInput     *ui.Signal[string]
	DocTitleFocusReq  *ui.Signal[int]
	RenamingNodeID       *ui.Signal[string]
	RenamingTitle        *ui.Signal[string]
	BreadcrumbRenaming   *ui.Signal[bool]
	BreadcrumbTitleInput *ui.Signal[string]
	MarkdownMode         *ui.Signal[string]
	LinksPanelOpen       *ui.Signal[bool]
	DraggingNodeID    *ui.Signal[string]
	DropTargetID      *ui.Signal[string]
	DropZone          *ui.Signal[string]

	// Optional native file/folder pickers (wired in cmd/guta/main.go).
	FolderPicker         func(title, defaultPath string) (string, error)
	FilePicker           func(title, defaultPath string, extensions []string) (string, error)
	SavePicker           func(title, defaultPath string) (string, error)
	SavePickerWithFilter func(title, defaultPath, filterName string, extensions []string) (string, error)

	lastExportDir string

	// Built-in AI sidebar state/signals (BYOK providers, streaming chat, tools).
	AISidebarOpen              *ui.Signal[bool]
	AIProviders                *ui.Signal[[]llm.ProviderConfig]
	AIActiveProviderID         *ui.Signal[string]
	AIAutoApply                *ui.Signal[bool]
	AIAttachDocument           *ui.Signal[bool]
	AIAttachSelection          *ui.Signal[bool]
	AISelectedBlockIDs         *ui.Signal[[]string]
	AIMessages                 *ui.Signal[[]agent.Message]
	AIGenerating               *ui.Signal[bool]
	AIStatus                   *ui.Signal[string]
	AIError                    *ui.Signal[string]
	AIInput                    *ui.Signal[string]
	AIProviderDialogOpen       *ui.Signal[bool]
	AIProviderEditID           *ui.Signal[string]
	AIProviderNameInput        *ui.Signal[string]
	AIProviderTypeInput        *ui.Signal[string]
	AIProviderBaseURLInput     *ui.Signal[string]
	AIProviderModelInput       *ui.Signal[string]
	AIProviderTemperatureInput *ui.Signal[string]
	AIProviderMaxTokensInput   *ui.Signal[string]
	AIProviderAPIKeyInput      *ui.Signal[string]
	AISettingsFeedback         *ui.Signal[string]

	prefsMu            sync.Mutex
	prefsState         *resolvedPreferences
	prefsSaver         func(platform.DesktopPreferences) error
	windowBgSetter     func(string)
	customThemesDir    string
	vaultRegistrySaver func(platform.VaultRegistry) error

	aiMu                  sync.Mutex
	aiService             *agent.Service
	aiSettingsPath        string
	aiHTTPClient          *http.Client
	aiSelectedBlocks      []string
	aiSelectedBlocksDocID string
	secretStore           secretstore.Store

	tabMu           sync.Mutex
	syncStateMu     sync.Mutex
	conflictMergeMu sync.Mutex
	conflictMerge   *conflictMergeSession
	proposalMergeMu sync.Mutex
	proposalMerge   *proposalMergeSession
	tabs            []*tabRecord
	activeTabID     string
	editorRuntime   EditorRuntime
	autosaveDelay   time.Duration
	autosaveTimer   *time.Timer
	autosaveGen     uint64
	autosaveDocID   string
	flushMu         sync.Mutex
	pluginHost      pluginHostState

	watcherMu       sync.Mutex
	watcher         *vault.Watcher
	watcherDebounce time.Duration
	watcherWarnings []vault.ExternalWarning

	docTitleMu          sync.Mutex
	docTitleDocID       string
	docTitleLastApplied string
	docTitleSyncPending bool
	docTitleStaleInput  string
	docTitleTimer       *time.Timer
	docTitleGen         uint64
	docTitleFocusSeen   int
	docTitleSelectAll   bool

	renamingMu            sync.Mutex
	renamingOriginal      string
	renamingDone          bool
	renamingSelectPending bool

	breadcrumbRenameMu            sync.Mutex
	breadcrumbRenameDocID         string
	breadcrumbRenameOriginal      string
	breadcrumbRenameDone          bool
	breadcrumbRenameSelectPending bool

	publishState publishState
}

func searchResultsEqual(a, b []vault.SearchResult) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.DocID != y.DocID || x.Title != y.Title || x.MatchType != y.MatchType ||
			x.BlockID != y.BlockID || x.TopLevelBlockID != y.TopLevelBlockID ||
			x.BlockType != y.BlockType || x.HeadingLevel != y.HeadingLevel ||
			x.Snippet != y.Snippet || x.PlainSnippet != y.PlainSnippet ||
			x.Score != y.Score || !slices.Equal(x.Tags, y.Tags) {
			return false
		}
	}
	return true
}

// NewShellState initializes reactive state for the desktop shell.
func NewShellState(initialWebView ui.NativeWebView) *ShellState {
	return NewShellStateWithApp(app.New(), initialWebView)
}

// NewShellStateWithApp initializes shell state over a supplied application facade.
func NewShellStateWithApp(a *app.App, initialWebView ui.NativeWebView) *ShellState {
	if a == nil {
		a = app.New()
	}
	st := &ShellState{
		app:                 a,
		WebView:             ui.NewSignal(initialWebView),
		PaletteOpen:         ui.NewSignal(false),
		LastShortcut:        ui.NewSignal("none"),
		ShortcutHistory:     ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		VaultPath:           ui.NewSignal(""),
		VaultID:             ui.NewSignal(""),
		TreeItems:           ui.NewSignalFunc([]TreeItem(nil), slices.Equal[[]TreeItem]),
		TrashItems:            ui.NewSignalFunc([]TrashItem(nil), slices.Equal[[]TrashItem]),
		SelectedNodeID:        ui.NewSignal(""),
		TrashOpen:             ui.NewSignal(false),
		TrashSelectedIDs:      ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		TrashSearchQuery:      ui.NewSignal(""),
		TrashTypeFilter:       ui.NewSignal(TrashFilterAll),
		TrashConfirmOpen:      ui.NewSignal(false),
		TrashConfirmAction:    ui.NewSignal(""),
		TrashConfirmIDs:       ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		TrashBatchRestoreOpen: ui.NewSignal(false),
		TrashBatchRestoreIDs:  ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		SettingsOpen:          ui.NewSignal(false),
		VaultPathInput:      ui.NewSignal(""),
		NewItemTitle:        ui.NewSignal(""),
		NodeTitleInput:      ui.NewSignal(""),
		MoveTargetID:        ui.NewSignal(""),
		SortOrderInput:      ui.NewSignal(""),
		RestoreDialogOpen:   ui.NewSignal(false),
		RestorePrompt:       ui.NewSignal[*RestorePrompt](nil),
		StatusMessage:       ui.NewSignal(""),
		ImportDialogOpen:    ui.NewSignal(false),
		ImportFilePath:      ui.NewSignal(""),
		ImportConvertToKDoc: ui.NewSignal(false),
		ExportDialogOpen:    ui.NewSignal(false),
		ExportOutPath:       ui.NewSignal(""),
		TypstAvailable:      ui.NewSignal(false),
		TypstStatusText:     ui.NewSignal("Typst: not probed"),
		TypstGuidance:       ui.NewSignal(""),
		TypstBinPathInput:   ui.NewSignal(""),
		TypstDownloadURL:    ui.NewSignal(export.TypstDownloadURL),

		PublishDialogOpen:            ui.NewSignal(false),
		PublishTitle:                 ui.NewSignal(""),
		PublishSubtitle:              ui.NewSignal(""),
		PublishLocale:                ui.NewSignal(sitepublish.DefaultLocale),
		PublishThemeMode:             ui.NewSignal(sitepublish.DefaultThemeMode),
		PublishLightThemeID:          ui.NewSignal(sitepublish.DefaultLightThemeID),
		PublishDarkThemeID:           ui.NewSignal(sitepublish.DefaultDarkThemeID),
		PublishRootNodeID:            ui.NewSignal(""),
		PublishHomeNodeID:            ui.NewSignal(""),
		PublishExcludeTags:           ui.NewSignal("private, draft"),
		PublishIncludePDFAnnotations: ui.NewSignal(true),
		PublishOutputDir:             ui.NewSignal(""),
		PublishRunning:               ui.NewSignal(false),
		PublishProgressText:          ui.NewSignal(""),
		PublishError:                 ui.NewSignal(""),
		PublishReport:                ui.NewSignal[*sitepublish.PublishReport](nil),
		PublishWarningsOpen:          ui.NewSignal(false),
		PublishConfirmForceOpen:      ui.NewSignal(false),
		PublishConfirmForceDir:       ui.NewSignal(""),
		PublishConfirmForceAction:    ui.NewSignal(""),
		PublishPreviewRunning:        ui.NewSignal(false),
		PublishPreviewURL:            ui.NewSignal(""),
		PublishPreviewDir:            ui.NewSignal(""),
		Tabs:                ui.NewSignalFunc([]TabInfo(nil), tabInfosEqual),
		ActiveTabID:         ui.NewSignal(""),
		FileCard:            ui.NewSignal[*FileCardInfo](nil),
		PaletteQuery:        ui.NewSignal(""),
		PaletteResults:      ui.NewSignalFunc([]vault.SearchResult(nil), searchResultsEqual),
		PaletteStatus:       ui.NewSignal(""),
		autosaveDelay:       DefaultAutosaveDelay,
		watcherDebounce:     DefaultWatcherDebounce,
		WebDAVURLInput:      ui.NewSignal(""),
		WebDAVUsernameInput: ui.NewSignal(""),
		WebDAVPasswordInput: ui.NewSignal(""),
		SyncAllOffline:      ui.NewSignal(false),
		SyncStatusText:      ui.NewSignal("Sync: not configured"),
		SyncState:           ui.NewSignal("unconfigured"),
		SyncRunning:         ui.NewSignal(false),
		SyncConflictCount:   ui.NewSignal(0),
		SyncConflicts: ui.NewSignalFunc([]websync.Conflict(nil), func(a, b []websync.Conflict) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].ID != b[i].ID || a[i].Resolved != b[i].Resolved || a[i].Kind != b[i].Kind {
					return false
				}
			}
			return true
		}),
		ConflictsOpen:          ui.NewSignal(false),
		ConflictBanner:         ui.NewSignal(""),
		ConflictMergeOpen:      ui.NewSignal(false),
		ConflictMergePanel:     ui.NewSignal[*ConflictMergePanel](nil),
		ProposalCount:          ui.NewSignal(0),
		Proposals:              ui.NewSignalFunc([]app.Proposal(nil), proposalsEqual),
		ProposalsOpen:          ui.NewSignal(false),
		ProposalBanner:         ui.NewSignal(""),
		ProposalDiffOpen:       ui.NewSignal(false),
		ProposalMergePanel:     ui.NewSignal[*ProposalMergePayload](nil),
		AssetGCSafetyDaysInput: ui.NewSignal(formatSafetyDays(vault.DefaultObjectGCSafetyWindow)),
		AssetGCReport:          ui.NewSignal(""),

		Locale:            ui.NewSignal(LocaleZH),
		ThemeMode:         ui.NewSignal(ThemeModeSystem),
		ThemeID:           ui.NewSignal(ThemeIDObsidianLight),
		LightThemeID:      ui.NewSignal(ThemeIDObsidianLight),
		DarkThemeID:       ui.NewSignal(ThemeIDObsidianDark),
		AvailableThemes:   ui.NewSignalFunc(BuiltinThemes(), themesEqual),
		ThemeWarning:      ui.NewSignal(""),
		RecentVaults:      ui.NewSignalFunc([]platform.VaultEntry(nil), vaultEntriesEqual),
		SettingsTab:       ui.NewSignal(SettingsTabVault),
		ExpandedToolCards: ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		LeftSidebarOpen:   ui.NewSignal(true),
		LeftSidebarWidth:  ui.NewSignal[float32](240),
		AISidebarWidth:    ui.NewSignal[float32](300),
		CollapsedFolders:  ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		QuickCreateMode:   ui.NewSignal(""),
		DocTitleInput:     ui.NewSignal(""),
		DocTitleFocusReq:  ui.NewSignal(0),
		RenamingNodeID:       ui.NewSignal(""),
		RenamingTitle:        ui.NewSignal(""),
		BreadcrumbRenaming:   ui.NewSignal(false),
		BreadcrumbTitleInput: ui.NewSignal(""),
		MarkdownMode:         ui.NewSignal("split"),
		LinksPanelOpen:       ui.NewSignal(false),
		DraggingNodeID:    ui.NewSignal(""),
		DropTargetID:      ui.NewSignal(""),
		DropZone:          ui.NewSignal(""),

		AISidebarOpen:              ui.NewSignal(false),
		AIProviders:                ui.NewSignalFunc([]llm.ProviderConfig(nil), providersEqual),
		AIActiveProviderID:         ui.NewSignal(""),
		AIAutoApply:                ui.NewSignal(false),
		AIAttachDocument:           ui.NewSignal(true),
		AIAttachSelection:          ui.NewSignal(true),
		AISelectedBlockIDs:         ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		AIMessages:                 ui.NewSignalFunc([]agent.Message(nil), messagesEqual),
		AIGenerating:               ui.NewSignal(false),
		AIStatus:                   ui.NewSignal("Ready"),
		AIError:                    ui.NewSignal(""),
		AIInput:                    ui.NewSignal(""),
		AIProviderDialogOpen:       ui.NewSignal(false),
		AIProviderEditID:           ui.NewSignal(""),
		AIProviderNameInput:        ui.NewSignal(""),
		AIProviderTypeInput:        ui.NewSignal(string(llm.ProviderOpenAICompatible)),
		AIProviderBaseURLInput:     ui.NewSignal(""),
		AIProviderModelInput:       ui.NewSignal(""),
		AIProviderTemperatureInput: ui.NewSignal("0.7"),
		AIProviderMaxTokensInput:   ui.NewSignal("2048"),
		AIProviderAPIKeyInput:      ui.NewSignal(""),
		AISettingsFeedback:         ui.NewSignal(""),
		secretStore:                a.SecretStore(),
	}
	st.app.SetSyncGuard(st, st)
	st.app.SetThemeResolver(st.resolveSiteTheme)
	st.app.SubscribeSyncStatus(func(status websync.Status) {
		st.updateSyncSignals(status)
	})
	st.app.SubscribeProposalChanges(func() {
		_ = st.refreshProposals(context.Background())
	})
	st.app.SubscribeExternalEditChanges(st.handleExternalEditChanged)
	st.app.SubscribeSyncEvents(func(ev websync.Event) {
		if ev.Status.State != "" {
			st.updateSyncSignals(ev.Status)
		}
		switch ev.Type {
		case websync.EventConflict, websync.EventConflictResolved, websync.EventPull, websync.EventRemoteDelete:
			go st.refreshSyncState(context.Background())
			if ev.Type == websync.EventConflict || ev.Type == websync.EventPull || ev.Type == websync.EventRemoteDelete || ev.Type == websync.EventConflictResolved {
				go func() { _ = st.refresh(context.Background(), "", "") }()
			}
		}
	})
	return st
}

// BindUI attaches the UI context's thread-safe Post dispatcher.
func (st *ShellState) BindUI(post func(func())) {
	st.mu.Lock()
	st.postFn = post
	st.mu.Unlock()
}

// HistorySnapshot returns a thread-safe copy of recorded host shortcuts.
func (st *ShellState) HistorySnapshot() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]string, len(st.history))
	copy(out, st.history)
	return out
}

// TriggerShortcut applies a host shortcut action and records it for telemetry/testing.
func (st *ShellState) TriggerShortcut(shortcut string) {
	st.mu.Lock()
	st.history = append(st.history, shortcut)
	histCopy := make([]string, len(st.history))
	copy(histCopy, st.history)
	post := st.postFn
	st.mu.Unlock()

	apply := func() {
		st.LastShortcut.Set(shortcut)
		st.ShortcutHistory.Set(histCopy)
		if shortcut == "Mod-p" {
			st.PaletteOpen.Update(func(open bool) bool { return !open })
		}
	}
	if post != nil {
		post(apply)
	} else {
		apply()
	}

	switch shortcut {
	case "Mod-p":
		if st.app != nil && st.app.ActiveVault() != nil {
			_, _ = st.SearchPalette(context.Background(), st.PaletteQuery.Peek())
		}
	case "Mod-w":
		st.dispatchTabAction(func() {
			_, _ = st.CloseActiveTab(context.Background())
		})
	case "Mod-t":
		st.dispatchTabAction(func() {
			_, _ = st.NewDocumentTab(context.Background())
		})
	case "Mod-s":
		st.dispatchTabAction(func() {
			if res, err := st.FlushActive(context.Background()); err == nil && res.Saved {
				st.setStatus("Saved")
			}
		})
	}
}

// HostBridge exposes Go methods to the WebView via mygo.Bind.
type HostBridge struct {
	state          *ShellState
	sampleAssetSHA string
}

// NewHostBridge constructs the WebView IPC bridge.
func NewHostBridge(state *ShellState, sampleAssetSHA string) *HostBridge {
	return &HostBridge{
		state:          state,
		sampleAssetSHA: sampleAssetSHA,
	}
}

// SampleAssetSHA256 returns the SHA-256 of the built-in test asset for mygo://asset/<sha256>.
func (b *HostBridge) SampleAssetSHA256(_ context.Context) string {
	return b.sampleAssetSHA
}

// OnHostShortcut receives a shortcut forwarded by KdocEditor.onHostShortcut.
func (b *HostBridge) OnHostShortcut(_ context.Context, shortcut string) string {
	if b.state != nil {
		b.state.TriggerShortcut(shortcut)
	}
	return shortcut
}

var (
	shellFill = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
	headingSt = s.Of(s.FontSize(14), s.FontWeight(s.Bold))
	mutedSt   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	navItemSt = s.Of(s.Padding(5, 8), s.Radius(5), s.Background(s.Palette.Background), s.Hover(s.Background(s.Palette.SurfaceHover)))
)

// ShellView builds the Obsidian-inspired native MyGo UI tree containing the
// 40px activity ribbon, collapsible/resizable File Explorer, edge-to-edge
// main workspace (single reused ui.WebView), and on-demand right AI sidebar.
func ShellView(st *ShellState) func() {
	return func() {
		applyShellTheme(st)
		ui.Effect(func() {
			_ = st.ThemeMode.Get()
			_ = st.ThemeID.Get()
			_ = st.LightThemeID.Get()
			_ = st.DarkThemeID.Get()
			_ = st.AvailableThemes.Get()
			applyShellTheme(st)
		})
		st.BindUI(ui.Current().Post)
		if _, err := st.ensureAIService(); err != nil {
			st.setAIError(err)
		}
		for _, spec := range HostShortcutSpecs {
			id := spec.ID
			ui.Shortcut(spec.Mods, spec.Key, func() { st.TriggerShortcut(id) })
		}

		ui.Column().Style(shellFill, s.Background(s.Palette.Background)).Children(func() {
			titleBarView(st)
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
				activityRibbonView(st)
				ui.Show(func() bool { return st.TrashOpen.Get() },
					func() { trashView(st) },
					func() {
						ui.Split(
							st.LeftSidebarWidth,
							func() { fileExplorerView(st) },
							func() {
								ui.Split(
									st.AISidebarWidth,
									func() { mainWorkspaceView(st) },
									func() { aiSidebarView(st) },
								).
									Second().
									Collapsed(func() bool { return !st.AISidebarOpen.Get() }).
									Reset(300).
									Limits(ui.SplitLimits{FirstMin: 320, SecondMin: 260, SecondMax: 480}).
									Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0))
							},
						).
							Collapsed(func() bool { return !st.LeftSidebarOpen.Get() }).
							Reset(240).
							Limits(ui.SplitLimits{FirstMin: 180, FirstMax: 420, SecondMin: 320}).
							Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
					},
				)
			})
		})

		ui.Dialog(st.AIProviderDialogOpen, func(panel ui.Element) {
			panel.Style(s.Width(580), s.MaxWidth(580), s.Padding(0))
			aiProviderDialogView(st)
		})
		ui.Dialog(st.PaletteOpen, func(panel ui.Element) {
			panel.Style(s.Width(580), s.MaxWidth(580), s.Padding(16))
			paletteDialogView(st)
		})
		ui.Dialog(st.SettingsOpen, func(panel ui.Element) {
			panel.Style(s.Width(760), s.MaxWidth(760), s.Padding(0))
			settingsDialogView(st)
		})
		ui.Dialog(st.ConflictsOpen, func(ui.Element) { conflictsDialogView(st) })
		ui.Dialog(st.ConflictMergeOpen, func(ui.Element) { conflictMergeDialogView(st) })
		ui.Dialog(st.ProposalsOpen, func(ui.Element) { proposalsDialogView(st) })
		ui.Dialog(st.ProposalDiffOpen, func(ui.Element) { proposalDiffDialogView(st) })
		ui.Dialog(st.TrashConfirmOpen, func(panel ui.Element) {
			panel.Style(s.Width(460), s.MaxWidth(460), s.Padding(0))
			trashConfirmDialogView(st)
		})
		ui.Dialog(st.TrashBatchRestoreOpen, func(panel ui.Element) {
			panel.Style(s.Width(460), s.MaxWidth(460), s.Padding(0))
			trashBatchRestoreDialogView(st)
		})
		ui.Dialog(st.ImportDialogOpen, func(ui.Element) { importDialogView(st) })
		ui.Dialog(st.ExportDialogOpen, func(ui.Element) { exportDialogView(st) })
		ui.Dialog(st.PublishDialogOpen, func(panel ui.Element) {
			panel.Style(s.Width(680), s.MaxWidth(680), s.Padding(0))
			publishDialogView(st)
		})
		ui.Dialog(st.PublishConfirmForceOpen, func(panel ui.Element) {
			panel.Style(s.Width(480), s.MaxWidth(480), s.Padding(0))
			publishConfirmForceDialogView(st)
		})
		ui.Dialog(st.RestoreDialogOpen, func(ui.Element) { restoreDialogView(st) })
	}
}
