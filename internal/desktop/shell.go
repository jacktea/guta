package desktop

import (
	"context"
	"slices"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	mu              sync.Mutex
	postFn          func(func())
	history         []string
	WebView         *ui.Signal[ui.NativeWebView]
	PaletteOpen     *ui.Signal[bool]
	LastShortcut    *ui.Signal[string]
	ShortcutHistory *ui.Signal[[]string]
}

// NewShellState initializes reactive state for the desktop shell.
func NewShellState(initialWebView ui.NativeWebView) *ShellState {
	return &ShellState{
		WebView:         ui.NewSignal(initialWebView),
		PaletteOpen:     ui.NewSignal(false),
		LastShortcut:    ui.NewSignal("none"),
		ShortcutHistory: ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
	}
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
		return
	}
	apply()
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
	sidebarSt = s.Of(
		s.Width(220),
		s.Padding(16, 12),
		s.Gap(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	headingSt  = s.Of(s.FontSize(14), s.FontWeight(s.Bold))
	mutedSt    = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	navItemSt  = s.Of(s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Background))
	mainPaneSt = s.Of(s.Grow(1), s.MinWidth(0), s.Padding(8))
	webViewSt  = s.Of(s.Grow(1), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
)

// ShellView builds the native MyGo UI tree containing the sidebar and single reused ui.WebView.
func ShellView(st *ShellState) func() {
	return func() {
		st.BindUI(ui.Current().Post)
		for _, spec := range HostShortcutSpecs {
			id := spec.ID
			ui.Shortcut(spec.Mods, spec.Key, func() { st.TriggerShortcut(id) })
		}

		ui.Row().Style(shellFill).Children(func() {
			ui.Column().Style(sidebarSt).Children(func() {
				ui.Text("Gota Vault").Style(headingSt)
				ui.Button("Sample Note").Style(navItemSt).OnClick(func() {
					st.LastShortcut.Set("select:sample-note")
				})
				ui.Textf("Host shortcut: %s", st.LastShortcut).Style(mutedSt)
				ui.Spacer()
				ui.Text("Mod-k: Link | Mod-p: Palette").Style(mutedSt)
			})
			ui.Column().Style(mainPaneSt).Children(func() {
				ui.Show(func() bool { return st.WebView.Get() != nil }, func() {
					ui.WebView(st.WebView.Peek()).Style(webViewSt)
				})
			})
		})

		ui.Dialog(st.PaletteOpen, func(ui.Element) {
			ui.Column().Style(s.Gap(8)).OverlayShortcut(ui.Cmd, ui.KeyP, func() {
				st.TriggerShortcut("Mod-p")
			}).Children(func() {
				ui.Text("Command Palette (Mod-p)").Style(s.FontSize(16), s.FontWeight(s.Bold))
				ui.Text("Routed to native MyGo host UI.").Style(mutedSt)
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.PrimaryButton("Close").OnClick(func() { st.PaletteOpen.Set(false) })
				})
			})
		})
	}
}
