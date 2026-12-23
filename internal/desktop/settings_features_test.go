package desktop_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/platform"
)

func TestMultiThemeRegistryCustomImportAndHostPush(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	tmp := t.TempDir()
	themesDir := filepath.Join(tmp, "themes")

	state := desktop.NewShellState(nil)
	rt := newPrefsFakeRuntime()
	state.SetPluginRuntime(rt)
	state.SetCustomThemesDir(themesDir)

	var savedPrefs platform.DesktopPreferences
	prefsCh := make(chan platform.DesktopPreferences, 8)
	state.SetPreferencesPersistence(func(p platform.DesktopPreferences) error {
		savedPrefs = p
		select {
		case prefsCh <- p:
		default:
		}
		return nil
	})

	builtins := desktop.BuiltinThemes()
	if len(builtins) < 5 {
		t.Fatalf("expected at least 5 built-in themes, got %d", len(builtins))
	}

	// Select a built-in dark theme and confirm both native state & WebView push.
	if err := state.SelectTheme(desktop.ThemeIDNordDark); err != nil {
		t.Fatalf("SelectTheme(nord-dark): %v", err)
	}
	if state.ThemeID.Peek() != desktop.ThemeIDNordDark || state.ThemeMode.Peek() != desktop.ThemeModeDark {
		t.Fatalf("unexpected theme state: id=%q mode=%q", state.ThemeID.Peek(), state.ThemeMode.Peek())
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case pushed := <-rt.ch:
			if pushed.ThemeID == desktop.ThemeIDNordDark {
				if pushed.Theme == nil || pushed.Theme.Tokens.Accent != "#88c0d0" {
					t.Fatalf("unexpected pushed theme prefs: %+v", pushed)
				}
				goto gotNordPush
			}
		case <-deadline:
			t.Fatal("timed out waiting for theme preference push")
		}
	}
gotNordPush:
	select {
	case <-prefsCh:
		if savedPrefs.ThemeID != desktop.ThemeIDNordDark || savedPrefs.DarkThemeID != desktop.ThemeIDNordDark {
			t.Fatalf("unexpected persisted prefs: %+v", savedPrefs)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for prefs persistence")
	}

	// Import a minimal custom JSON theme (omitted tokens must fall back cleanly).
	srcPath := filepath.Join(tmp, "forest-light.json")
	raw, _ := json.Marshal(map[string]any{
		"id":   "forest-light",
		"name": "Forest Light",
		"mode": "light",
		"tokens": map[string]string{
			"background": "#f6faf6",
			"accent":     "#2f855a",
		},
	})
	if err := os.WriteFile(srcPath, raw, 0o644); err != nil {
		t.Fatalf("write custom theme: %v", err)
	}
	imported, err := state.ImportCustomTheme(srcPath)
	if err != nil {
		t.Fatalf("ImportCustomTheme: %v", err)
	}
	if imported.Tokens.Text == "" || imported.Tokens.CodeBg == "" {
		t.Fatalf("expected omitted tokens to inherit defaults, got %+v", imported.Tokens)
	}
	if state.ThemeID.Peek() != "forest-light" || state.ThemeMode.Peek() != desktop.ThemeModeLight {
		t.Fatalf("expected imported theme active, got id=%q mode=%q", state.ThemeID.Peek(), state.ThemeMode.Peek())
	}

	// Reject unsafe CSS injection in custom theme JSON.
	badPath := filepath.Join(tmp, "bad.json")
	badRaw, _ := json.Marshal(map[string]any{
		"id":   "bad-theme",
		"name": "Bad Theme",
		"mode": "light",
		"tokens": map[string]string{
			"background": "#fff; background-image: url(javascript:alert(1))",
		},
	})
	_ = os.WriteFile(badPath, badRaw, 0o644)
	if _, err := state.ImportCustomTheme(badPath); err == nil {
		t.Fatal("expected CSS injection theme to be rejected")
	}

	// Reject invalid ID traversal.
	traversalPath := filepath.Join(tmp, "traversal.json")
	traversalRaw, _ := json.Marshal(map[string]any{
		"id":   "../escape",
		"name": "Escape",
		"mode": "dark",
	})
	_ = os.WriteFile(traversalPath, traversalRaw, 0o644)
	if _, err := state.ImportCustomTheme(traversalPath); err == nil {
		t.Fatal("expected traversal theme id to be rejected")
	}

	// Export starter template works cleanly.
	tplPath := filepath.Join(tmp, "tpl.json")
	if err := desktop.ExportThemeTemplate(tplPath, imported); err != nil {
		t.Fatalf("ExportThemeTemplate: %v", err)
	}
	if _, err := desktop.LoadThemeFile(tplPath); err != nil {
		t.Fatalf("exported template must load cleanly: %v", err)
	}

	// Settings UI displays both built-in and custom themes.
	state.OpenSettingsTab(desktop.SettingsTabAppearance)
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()
	if !tt.HasText("Forest Light") || !tt.HasText("北欧极夜") || !tt.HasText("暖纸阅读") {
		t.Fatalf("expected theme gallery items in Settings; texts=%v", tt.Texts())
	}

	// Deleting the active custom theme falls back to a built-in theme cleanly.
	if err := state.DeleteCustomTheme("forest-light"); err != nil {
		t.Fatalf("DeleteCustomTheme: %v", err)
	}
	tt.Frame()
	if state.ThemeID.Peek() == "forest-light" {
		t.Fatal("expected fallback after deleting active custom theme")
	}
	// Regression test: even with an asynchronous UI queue (postFn not drained yet),
	// SelectThemeForMode and SelectTheme must persist and push the NEW theme immediately.
	var queued []func()
	state.BindUI(func(fn func()) {
		queued = append(queued, fn)
	})
	state.SetThemeMode(desktop.ThemeModeSystem)
	if err := state.SelectThemeForMode(desktop.ThemeIDSepiaPaper); err != nil {
		t.Fatalf("SelectThemeForMode(sepia-paper): %v", err)
	}
	waitForPref := func(wantID string, wantLight string) {
		t.Helper()
		dl := time.After(2 * time.Second)
		for {
			select {
			case p := <-rt.ch:
				if p.LightThemeID == wantLight && p.ThemeMode == desktop.ThemeModeSystem && p.LightTheme != nil && p.LightTheme.ID == wantID {
					return
				}
			case <-dl:
				t.Fatalf("timed out waiting for pushed light theme %q (async postFn race!)", wantID)
			}
		}
	}
	waitForPref(desktop.ThemeIDSepiaPaper, desktop.ThemeIDSepiaPaper)
	for _, fn := range queued {
		fn()
	}
	queued = nil
	if state.LightThemeID.Peek() != desktop.ThemeIDSepiaPaper {
		t.Fatalf("LightThemeID = %q after draining queue, want %q", state.LightThemeID.Peek(), desktop.ThemeIDSepiaPaper)
	}

	// Drain any earlier test queue updates cleanly and verify host bridge.
	bridge := desktop.NewHostBridge(state, "")
	if list, err := bridge.ListThemes(ctx); err != nil || len(list) != len(builtins) {
		t.Fatalf("ListThemes = %d err=%v, want %d", len(list), err, len(builtins))
	}
}

func TestMultiVaultSwitchingAndSettingsList(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	tmp := t.TempDir()
	vaultA := filepath.Join(tmp, "VaultAlpha")
	vaultB := filepath.Join(tmp, "VaultBeta")

	state := desktop.NewShellState(nil)
	var lastReg platform.VaultRegistry
	regCh := make(chan platform.VaultRegistry, 8)
	state.SetVaultRegistryPersistence(func(reg platform.VaultRegistry) error {
		lastReg = reg
		select {
		case regCh <- reg:
		default:
		}
		return nil
	})

	if _, err := state.CreateVault(ctx, vaultA); err != nil {
		t.Fatalf("CreateVault(A): %v", err)
	}
	if _, err := state.CreateDocument(ctx, "", "Doc In Alpha", nil); err != nil {
		t.Fatalf("CreateDocument(Alpha): %v", err)
	}
	if _, err := state.CreateVault(ctx, vaultB); err != nil {
		t.Fatalf("CreateVault(B): %v", err)
	}
	if _, err := state.CreateDocument(ctx, "", "Doc In Beta", nil); err != nil {
		t.Fatalf("CreateDocument(Beta): %v", err)
	}

	list := state.ListVaults()
	if len(list) != 2 || list[0].Root != vaultB || list[1].Root != vaultA {
		t.Fatalf("unexpected recent vaults list: %+v", list)
	}

	// Open Settings -> Vault and verify both vaults appear.
	state.OpenSettingsTab(desktop.SettingsTabVault)
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()
	if !tt.HasText("VaultAlpha") || !tt.HasText("VaultBeta") {
		t.Fatalf("expected both vaults in Settings list; texts=%v", tt.Texts())
	}

	// Switch back to VaultAlpha and verify isolation.
	if _, err := state.SwitchVault(ctx, vaultA); err != nil {
		t.Fatalf("SwitchVault(A): %v", err)
	}
	tt.Frame()
	if state.VaultPath.Peek() != vaultA {
		t.Fatalf("VaultPath = %q, want %q", state.VaultPath.Peek(), vaultA)
	}
	if !tt.HasExactText("Doc In Alpha") || tt.HasExactText("Doc In Beta") {
		t.Fatalf("expected Alpha docs only after switch; texts=%v", tt.Texts())
	}

	// Remove VaultBeta from list — files on disk must remain untouched.
	if err := state.RemoveRecentVault(vaultB); err != nil {
		t.Fatalf("RemoveRecentVault(B): %v", err)
	}
	tt.Frame()
	if len(state.ListVaults()) != 1 {
		t.Fatalf("expected 1 remaining vault entry, got %+v", state.ListVaults())
	}
	if _, err := os.Stat(vaultB); err != nil {
		t.Fatalf("RemoveRecentVault must not delete disk directory: %v", err)
	}
	select {
	case <-regCh:
		if len(lastReg.Vaults) == 0 {
			t.Fatal("expected non-empty persisted registry")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for vault registry persistence")
	}
}
