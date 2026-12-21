package desktop

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/agent"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/llm"
	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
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

// ShellState holds the reactive UI state for the Gota desktop shell.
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
	TrashItems        *ui.Signal[[]TrashItem]
	SelectedNodeID    *ui.Signal[string]
	TrashOpen         *ui.Signal[bool]
	SettingsOpen      *ui.Signal[bool]
	NodeActionsOpen   *ui.Signal[bool]
	VaultPathInput    *ui.Signal[string]
	NewItemTitle      *ui.Signal[string]
	NodeTitleInput    *ui.Signal[string]
	MoveTargetID      *ui.Signal[string]
	SortOrderInput    *ui.Signal[string]
	RestoreDialogOpen *ui.Signal[bool]
	RestorePrompt     *ui.Signal[*RestorePrompt]
	StatusMessage     *ui.Signal[string]

	// Offline import/export and Typst settings state.
	ImportDialogOpen  *ui.Signal[bool]
	ImportFilePath    *ui.Signal[string]
	ExportDialogOpen  *ui.Signal[bool]
	ExportOutPath     *ui.Signal[string]
	TypstAvailable    *ui.Signal[bool]
	TypstStatusText   *ui.Signal[string]
	TypstGuidance     *ui.Signal[string]
	TypstBinPathInput *ui.Signal[string]
	TypstDownloadURL  *ui.Signal[string]

	// Multi-tab state and editor runtime.
	Tabs        *ui.Signal[[]TabInfo]
	ActiveTabID *ui.Signal[string]

	// Global command palette / vault search state.
	PaletteQuery   *ui.Signal[string]
	PaletteResults *ui.Signal[[]vault.SearchResult]
	PaletteStatus  *ui.Signal[string]

	// WebDAV settings and sync status/conflict indicators.
	WebDAVURLInput      *ui.Signal[string]
	WebDAVUsernameInput *ui.Signal[string]
	WebDAVPasswordInput *ui.Signal[string]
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

	watcherMu       sync.Mutex
	watcher         *vault.Watcher
	watcherDebounce time.Duration
	watcherWarnings []vault.ExternalWarning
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
		TrashItems:          ui.NewSignalFunc([]TrashItem(nil), slices.Equal[[]TrashItem]),
		SelectedNodeID:      ui.NewSignal(""),
		TrashOpen:           ui.NewSignal(false),
		SettingsOpen:        ui.NewSignal(false),
		NodeActionsOpen:     ui.NewSignal(false),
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
		ExportDialogOpen:    ui.NewSignal(false),
		ExportOutPath:       ui.NewSignal(""),
		TypstAvailable:      ui.NewSignal(false),
		TypstStatusText:     ui.NewSignal("Typst: not probed"),
		TypstGuidance:       ui.NewSignal(""),
		TypstBinPathInput:   ui.NewSignal(""),
		TypstDownloadURL:    ui.NewSignal(export.TypstDownloadURL),
		Tabs:                ui.NewSignalFunc([]TabInfo(nil), slices.Equal[[]TabInfo]),
		ActiveTabID:         ui.NewSignal(""),
		PaletteQuery:        ui.NewSignal(""),
		PaletteResults:      ui.NewSignalFunc([]vault.SearchResult(nil), searchResultsEqual),
		PaletteStatus:       ui.NewSignal(""),
		autosaveDelay:       DefaultAutosaveDelay,
		watcherDebounce:     DefaultWatcherDebounce,
		WebDAVURLInput:      ui.NewSignal(""),
		WebDAVUsernameInput: ui.NewSignal(""),
		WebDAVPasswordInput: ui.NewSignal(""),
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
		AssetGCSafetyDaysInput: ui.NewSignal(formatSafetyDays(vault.DefaultAssetGCSafetyWindow)),
		AssetGCReport:          ui.NewSignal(""),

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
		secretStore:                a.SecretStore(),
	}
	st.app.SetSyncGuard(st, st)
	st.app.SubscribeSyncStatus(func(status websync.Status) {
		st.updateSyncSignals(status)
	})
	st.app.SubscribeProposalChanges(func() {
		_ = st.refreshProposals(context.Background())
	})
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
	tabBarSt  = s.Of(s.Gap(6), s.Align(s.Center))
	sidebarSt = s.Of(
		s.Width(240),
		s.Padding(12, 10),
		s.Gap(6),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	headingSt  = s.Of(s.FontSize(14), s.FontWeight(s.Bold))
	mutedSt    = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	navItemSt  = s.Of(s.Padding(6, 8), s.Radius(6), s.Background(s.Palette.Background))
	mainPaneSt = s.Of(s.Grow(1), s.MinWidth(0), s.Padding(8))
	webViewSt  = s.Of(s.Grow(1), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
)

// ShellView builds the native MyGo UI tree containing the sidebar and single reused ui.WebView.
func ShellView(st *ShellState) func() {
	return func() {
		st.BindUI(ui.Current().Post)
		if _, err := st.ensureAIService(); err != nil {
			st.setAIError(err)
		}
		for _, spec := range HostShortcutSpecs {
			id := spec.ID
			ui.Shortcut(spec.Mods, spec.Key, func() { st.TriggerShortcut(id) })
		}

		ui.Row().Style(shellFill).Children(func() {
			ui.Column().Style(sidebarSt).Children(func() {
				ui.Text("Gota Vault").Style(headingSt)
				ui.Button("Search (Mod-p)").Style(navItemSt).OnClick(func() {
					st.OpenPalette()
				})
				ui.Button("Sample Note").Style(navItemSt).OnClick(func() {
					st.LastShortcut.Set("select:sample-note")
				})
				ui.Textf("Host shortcut: %s", st.LastShortcut).Style(mutedSt)

				// Vault workspace controls.
				ui.Text(st.VaultPath).Style(mutedSt)
				ui.Text(st.VaultID).Style(mutedSt)
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button("Vault Settings").Style(navItemSt).OnClick(func() {
						_, _ = st.RefreshTypstStatus(context.Background())
						st.SettingsOpen.Set(true)
					})
					ui.Button("AI Chat").Style(navItemSt).OnClick(st.ToggleAISidebarFromUI)
					ui.Button("Trash").Style(navItemSt).OnClick(func() { st.TrashOpen.Set(true) })
				})
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button("Import...").Style(navItemSt).OnClick(func() { st.ImportDialogOpen.Set(true) })
					ui.Button("Export...").Style(navItemSt).OnClick(func() {
						if id := st.effectiveExportNodeID(); id != "" {
							st.SelectedNodeID.Set(id)
						}
						st.ExportDialogOpen.Set(true)
					})
				})

				// WebDAV sync status indicator, conflict indicator and manual trigger.
				ui.Text(st.SyncStatusText).Style(mutedSt)
				ui.Text(st.ConflictBanner).Style(mutedSt, s.FontWeight(s.Bold))
				ui.Text(st.ProposalBanner).Style(mutedSt, s.FontWeight(s.Bold))
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button("Sync Now").Style(navItemSt).OnClick(st.SyncNowFromUI)
					ui.Button("Conflicts").Style(navItemSt).OnClick(func() {
						st.ConflictsOpen.Set(true)
						go st.refreshSyncState(context.Background())
					})
					ui.Button("Proposals").Style(navItemSt).OnClick(func() {
						st.ProposalsOpen.Set(true)
						go func() { _ = st.refreshProposals(context.Background()) }()
					})
					ui.Button("Cleanup Assets").Style(navItemSt).OnClick(st.CleanupAssetsFromUI)
				})

				// Native directory tree: folder and document rows (Page-as-Folder supported by state).
				ui.For(st.TreeItems, func(item TreeItem) string { return item.ID }, func(item TreeItem) {
					rowStyle := s.Of(navItemSt, s.PaddingLeft(float32(8+item.Depth*12)))
					label := item.Title
					if item.HasConflict {
						label = "⚠ " + label
					}
					ui.Button(label).Style(rowStyle).OnClick(func() {
						if item.Kind == vault.NodeKindDocument {
							st.dispatchTabAction(func() {
								st.OpenTreeDocument(context.Background(), item.ID)
							})
							return
						}
						st.SelectNode(item.ID)
					})
				})

				// Create controls (parent = selected node, or root when nothing selected).
				ui.TextInput(st.NewItemTitle)
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button("New Folder").Style(navItemSt).OnClick(st.CreateFolderFromInput)
					ui.Button("New Document").Style(navItemSt).OnClick(st.CreateDocumentFromInput)
				})
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button("Node Actions").Style(navItemSt).OnClick(func() { st.NodeActionsOpen.Set(true) })
					ui.Button("Delete").Style(navItemSt).OnClick(st.DeleteSelected)
				})
				ui.Text(st.StatusMessage).Style(mutedSt)
				ui.Spacer()
				ui.Text("Mod-k: Link | Mod-p: Palette").Style(mutedSt)
			})
			ui.Column().Style(mainPaneSt).Children(func() {
				// Native multi-tab bar over the single reused ui.WebView.
				ui.Row().Style(tabBarSt).Children(func() {
					ui.For(st.Tabs, func(tab TabInfo) string { return tab.ID }, func(tab TabInfo) {
						ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
							label := tab.Title
							if tab.Active {
								label = "● " + label
							}
							if tab.Dirty {
								label += " •"
							}
							ui.Button(label).Style(navItemSt).OnClick(func() {
								st.ActivateTabFromUI(tab.ID)
							})
							ui.Button("Close " + tab.Title).Style(navItemSt).OnClick(func() {
								st.CloseTabFromUI(tab.ID)
							})
						})
					})
					ui.Button("+").Style(navItemSt).OnClick(st.NewDocumentTabFromUI)
					ui.Button("Toggle View").Style(navItemSt).OnClick(st.ToggleActiveTabViewFromUI)
				})
				ui.Show(func() bool { return st.WebView.Get() != nil }, func() {
					ui.WebView(st.WebView.Peek()).Style(webViewSt)
				})
			})
			ui.Show(func() bool { return st.AISidebarOpen.Get() }, func() {
				aiSidebarView(st)
			})
		})

		ui.Dialog(st.AIProviderDialogOpen, func(ui.Element) {
			aiProviderDialogView(st)
		})

		ui.Dialog(st.PaletteOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).OverlayShortcut(ui.Cmd, ui.KeyP, func() {
				st.TriggerShortcut("Mod-p")
			}).Children(func() {
				ui.Text("Command Palette (Mod-p)").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.TextInput(st.PaletteQuery).OnChange(st.PaletteQueryChanged)
				ui.Text(st.PaletteStatus).Style(mutedSt)
				ui.For(st.PaletteResults, func(result vault.SearchResult) string {
					return result.MatchType + ":" + result.DocID + ":" + result.BlockID
				}, func(result vault.SearchResult) {
					label := result.Title
					if result.PlainSnippet != "" && result.PlainSnippet != result.Title {
						label = label + " — " + result.PlainSnippet
					}
					ui.Button(label).Style(navItemSt).OnClick(func() {
						r := result
						st.dispatchTabAction(func() {
							_ = st.OpenSearchResult(context.Background(), r)
						})
					})
					if result.BlockID != "" {
						ui.Text("block: " + result.BlockID + " · top: " + result.TopLevelBlockID).Style(mutedSt)
					}
				})
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.PrimaryButton("Close").OnClick(func() { st.PaletteOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.SettingsOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Vault Settings").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Create a new vault or switch the single active vault directory.").Style(mutedSt)
				ui.TextInput(st.VaultPathInput)
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.PrimaryButton("Create Vault").OnClick(st.CreateVaultFromInput)
					ui.Button("Switch Vault").OnClick(st.SwitchVaultFromInput)
					ui.Button("Close").OnClick(func() { st.SettingsOpen.Set(false) })
				})

				ui.Text("WebDAV Sync").Style(headingSt)
				ui.Text("WebDAV URL").Style(mutedSt)
				ui.TextInput(st.WebDAVURLInput)
				ui.Text("Username").Style(mutedSt)
				ui.TextInput(st.WebDAVUsernameInput)
				ui.Text("Password (stored in OS Keychain, never in config files)").Style(mutedSt)
				ui.TextInput(st.WebDAVPasswordInput)
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.PrimaryButton("Save WebDAV & Bind").OnClick(st.SaveWebDAVFromUI)
					ui.Button("Confirm Mismatch/Foreign").OnClick(st.ConfirmWebDAVBindFromUI)
				})
				ui.Text(st.SyncStatusText).Style(mutedSt)

				ui.Text("Typst PDF Export").Style(s.FontSize(14), s.FontWeight(s.Bold))
				ui.Text(st.TypstStatusText).Style(mutedSt)
				ui.Text(st.TypstGuidance).Style(mutedSt)
				ui.Text("Typst binary path (empty = auto-detect)").Style(mutedSt)
				ui.TextInput(st.TypstBinPathInput)
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.PrimaryButton("Save Typst Path").OnClick(st.SetTypstBinPathFromInput)
					ui.Button("Probe Typst").OnClick(func() {
						_, _ = st.RefreshTypstStatus(context.Background())
					})
					ui.Button("Download Typst").OnClick(st.OpenTypstDownload)
				})

				ui.Text("Unreferenced Asset GC").Style(s.FontSize(14), s.FontWeight(s.Bold))
				ui.Text("Only assets unreferenced in active/trash docs, proposals and conflicts older than the safety window are removed locally and remotely.").Style(mutedSt)
				ui.Text("Safety window (days)").Style(mutedSt)
				ui.TextInput(st.AssetGCSafetyDaysInput)
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.PrimaryButton("Save Safety Window").OnClick(st.SaveAssetGCSafetyDaysFromUI)
					ui.Button("Cleanup Unreferenced Assets").OnClick(st.CleanupAssetsFromUI)
				})
				ui.Text(st.AssetGCReport).Style(mutedSt)
			})
		})

		ui.Dialog(st.ConflictsOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Sync Conflicts").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Remote copies are staged under .vault/conflicts; local files stay untouched.").Style(mutedSt)
				ui.For(st.SyncConflicts, func(c websync.Conflict) string { return c.ID }, func(c websync.Conflict) {
					conflict := c
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Textf("%s: %s (%s)", conflict.NodeID, conflict.Kind, conflict.CreatedAt.UTC().Format(time.RFC3339))
						if !conflict.Resolved {
							ui.Button("Open Merge").Style(navItemSt).OnClick(func() {
								st.OpenConflictMergeFromUI(conflict.ID)
							})
						}
					})
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button("Sync Now").OnClick(st.SyncNowFromUI)
					ui.PrimaryButton("Close").OnClick(func() { st.ConflictsOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.ConflictMergeOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					panel := st.ConflictMergePanel.Get()
					if panel == nil {
						return
					}
					ui.Text("Conflict Merge").Style(s.FontSize(16), s.FontWeight(s.Bold))
					ui.Textf("Node: %s (%s)", panel.NodeTitle, panel.Kind).Style(mutedSt)
					if panel.RemoteDeleted {
						ui.Text("Remote copy was physically deleted while local changes exist. Keep local to re-publish it, or accept the remote deletion.").Style(mutedSt)
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.PrimaryButton("Keep Local (Push)").OnClick(st.ConfirmConflictMergeFromUI)
							ui.Button("Accept Remote Deletion").OnClick(st.AcceptRemoteDeleteFromUI)
							ui.Button("Cancel").OnClick(st.CancelConflictMergeFromUI)
						})
					} else {
						if panel.ContentConflict {
							ui.Text("Content conflict: resolve blocks in the KdocDiffView above (left=local, right=remote), then confirm. Invalid merged KDoc is rejected and never persisted.").Style(mutedSt)
						} else if panel.MetadataOnly {
							ui.Text("Metadata-only conflict: confirm the outer metadata fields below (no content diff needed).").Style(mutedSt)
						}
						ui.Text("Outer metadata (local vs remote)").Style(s.FontSize(14), s.FontWeight(s.Bold))
						for _, row := range conflictFieldRows(panel) {
							field := row
							localMark, remoteMark := "", ""
							switch field.Choice {
							case app.ChoiceLocal:
								localMark = " ✓"
							case app.ChoiceRemote:
								remoteMark = " ✓"
							}
							ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Textf("%s: local=%s | remote=%s", field.Label, field.Local, field.Remote).Style(mutedSt)
								ui.Button("Local" + localMark).Style(navItemSt).OnClick(func() {
									st.SetConflictChoiceFromUI(field.Key, string(app.ChoiceLocal))
								})
								ui.Button("Remote" + remoteMark).Style(navItemSt).OnClick(func() {
									st.SetConflictChoiceFromUI(field.Key, string(app.ChoiceRemote))
								})
							})
						}
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.PrimaryButton("Confirm Merge").OnClick(st.ConfirmConflictMergeFromUI)
							ui.Button("Cancel").OnClick(st.CancelConflictMergeFromUI)
						})
					}
					if panel.Error != "" {
						ui.Text("Error: "+panel.Error).Style(mutedSt, s.FontWeight(s.Bold))
					}
				})
			})
		})

		ui.Dialog(st.ProposalsOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Pending Proposals").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Agent edits are staged locally under .vault/proposals. Review block-by-block in the diff view or accept/reject here.").Style(mutedSt)
				ui.For(st.Proposals, func(p app.Proposal) string { return p.ID }, func(p app.Proposal) {
					prop := p
					staleMark := ""
					if prop.Stale {
						staleMark = " [STALE]"
					}
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Textf("%s: %s (%s, base_rev=%d)%s", prop.ID, prop.DocTitle, prop.Kind, prop.BaseRev, staleMark)
						ui.Button("Review").Style(navItemSt).OnClick(func() { st.OpenProposalDiffFromUI(prop.ID) })
						ui.Button("Accept").Style(navItemSt).OnClick(func() { st.AcceptProposalFromUI(prop.ID) })
						ui.Button("Reject").Style(navItemSt).OnClick(func() { st.RejectProposalFromUI(prop.ID) })
					})
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.PrimaryButton("Close").OnClick(func() { st.ProposalsOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.ProposalDiffOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					panel := st.ProposalMergePanel.Get()
					if panel == nil {
						return
					}
					ui.Text("Proposal Review").Style(s.FontSize(16), s.FontWeight(s.Bold))
					ui.Textf("Proposal %s · %s (%s)", panel.ProposalID, panel.DocTitle, panel.Kind)
					if panel.Stale {
						ui.Text("Proposal base_rev is stale: KdocDiffView compares latest local document (left) with proposal target (right). Choose blocks then confirm.").Style(mutedSt)
					} else if panel.Kind == app.ProposalKindPatch {
						ui.Text("Review blocks in KdocDiffView (left=local, right=proposal target), then confirm to persist the merged KDoc.").Style(mutedSt)
					} else {
						ui.Text("Metadata-only proposal notice: accept or reject from the proposal queue.").Style(mutedSt)
					}
					ui.Row().Style(s.Gap(8)).Children(func() {
						if panel.Kind == app.ProposalKindPatch {
							ui.PrimaryButton("Confirm Merge").OnClick(st.ConfirmProposalMergeFromUI)
						}
						ui.Button("Accept Proposal").OnClick(func() { st.AcceptProposalFromUI(panel.ProposalID) })
						ui.Button("Reject").OnClick(func() { st.RejectProposalFromUI(panel.ProposalID) })
						ui.Button("Cancel").OnClick(st.CancelProposalDiffFromUI)
					})
				})
			})
		})

		ui.Dialog(st.NodeActionsOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Node Actions").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Title").Style(mutedSt)
				ui.TextInput(st.NodeTitleInput)
				ui.Text("Parent ID (empty = root)").Style(mutedSt)
				ui.TextInput(st.MoveTargetID)
				ui.Text("Sort order").Style(mutedSt)
				ui.TextInput(st.SortOrderInput)
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button("Rename").OnClick(st.RenameSelectedFromInput)
					ui.Button("Move").OnClick(st.MoveSelectedFromInput)
					ui.Button("Set Sort").OnClick(st.SortSelectedFromInput)
					ui.PrimaryButton("Close").OnClick(func() { st.NodeActionsOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.TrashOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Trash").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Deleted nodes stay recoverable for 30 days.").Style(mutedSt)
				ui.For(st.TrashItems, func(item TrashItem) string { return item.ID }, func(item TrashItem) {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(item.Title)
						ui.Button("Restore " + item.Title).OnClick(func() {
							st.RequestRestoreFromTrash(item.ID)
						})
					})
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button("Empty Trash").OnClick(st.EmptyTrashFromUI)
					ui.Button("Purge Expired").OnClick(st.PurgeExpiredTrashFromUI)
					ui.PrimaryButton("Close").OnClick(func() { st.TrashOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.ImportDialogOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Offline Import").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Import .docx, .md, or .dfpkg into the selected node (or vault root).").Style(mutedSt)
				ui.TextInput(st.ImportFilePath)
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.PrimaryButton("Import").OnClick(st.ImportFromInput)
					ui.Button("Close").OnClick(func() { st.ImportDialogOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.ExportDialogOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text("Offline Export").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Export the selected document/folder (or active tab) to an output file or directory.").Style(mutedSt)
				ui.Text(st.SelectedNodeID).Style(mutedSt)
				ui.Text("Output path").Style(mutedSt)
				ui.TextInput(st.ExportOutPath)
				ui.Row().Style(s.Gap(6)).Children(func() {
					for _, f := range app.AllExportFormats {
						format := string(f)
						ui.Button(strings.ToUpper(format)).Style(navItemSt).OnClick(func() {
							st.ExportSelectedFromUI(format)
						})
					}
				})
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.Button("Close").OnClick(func() { st.ExportDialogOpen.Set(false) })
				})
			})
		})

		ui.Dialog(st.RestoreDialogOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					prompt := st.RestorePrompt.Get()
					if prompt == nil {
						return
					}
					ui.Text("Restore from Trash").Style(s.FontSize(16), s.FontWeight(s.Bold))
					ui.Textf("%s is under deleted parent %s. Choose how to restore.", prompt.NodeTitle, prompt.ParentTitle).Style(mutedSt)
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.PrimaryButton("Restore Ancestors").OnClick(st.ResolveRestoreAncestors)
						ui.Button("Attach to Root").OnClick(st.ResolveRestoreToRoot)
					})
				})
			})
		})
	}
}
