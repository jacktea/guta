package desktop_test

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/desktop"
)

func TestShellNativeSidebarFocusAndHostShortcuts(t *testing.T) {
	t.Parallel()

	state := desktop.NewShellState(nil)
	tt := ui.NewTester(desktop.ShellView(state), 960, 640)

	if err := tt.Focus("Sample Note"); err != nil {
		t.Fatalf("Focus sidebar item failed: %v", err)
	}

	tt.Key(ui.Cmd, ui.KeyP)
	if !state.PaletteOpen.Peek() {
		t.Fatalf("expected Cmd+P from native sidebar to open command palette")
	}
	tt.Key(ui.Cmd, ui.KeyP)
	if state.PaletteOpen.Peek() {
		t.Fatalf("expected second Cmd+P to close command palette")
	}

	tt.Key(ui.Cmd, ui.KeyS)
	tt.Key(ui.Cmd, ui.KeyW)
	tt.Key(ui.Cmd, ui.KeyT)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)

	got := state.ShortcutHistory.Peek()
	want := []string{"Mod-p", "Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"}
	if !slices.Equal(got, want) {
		t.Fatalf("ShortcutHistory = %v, want %v", got, want)
	}
}
