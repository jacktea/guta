package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// HostPreferences is the native appearance/locale configuration pushed to the
// reused WebView Document Plugin host.
type HostPreferences struct {
	Locale    string `json:"locale"`
	ThemeMode string `json:"theme_mode"`
}

// HostPreferencesRuntime is implemented by editor runtimes that can propagate
// native preference changes into the live WebView plugin host.
type HostPreferencesRuntime interface {
	ApplyHostPreferences(ctx context.Context, prefs HostPreferences) error
}

// hostPreferences returns the normalized native locale/theme preferences.
func (st *ShellState) hostPreferences() HostPreferences {
	if st == nil {
		return HostPreferences{Locale: LocaleZH, ThemeMode: ThemeModeSystem}
	}
	locale := strings.TrimSpace(st.Locale.Peek())
	if locale != LocaleEN {
		locale = LocaleZH
	}
	mode := strings.TrimSpace(st.ThemeMode.Peek())
	switch mode {
	case ThemeModeLight, ThemeModeDark:
	default:
		mode = ThemeModeSystem
	}
	return HostPreferences{Locale: locale, ThemeMode: mode}
}

func (st *ShellState) notifyHostPreferencesChanged() {
	if st == nil {
		return
	}
	rt := st.PluginRuntime()
	prefsRuntime, ok := rt.(HostPreferencesRuntime)
	if !ok || prefsRuntime == nil {
		return
	}
	prefs := st.hostPreferences()
	go func() {
		_ = prefsRuntime.ApplyHostPreferences(context.Background(), prefs)
	}()
}

// GetHostPreferences returns the current native locale and theme mode for the
// WebView plugin host startup/refresh handshake.
func (b *HostBridge) GetHostPreferences(_ context.Context) (HostPreferences, error) {
	if b == nil || b.state == nil {
		return HostPreferences{}, fmt.Errorf("desktop: missing shell state")
	}
	return b.state.hostPreferences(), nil
}

// ApplyHostPreferences dispatches a preference update event into the reused
// WebView so mounted Document Plugins reconfigure theme/locale live.
func (r *PageEditorRuntime) ApplyHostPreferences(ctx context.Context, prefs HostPreferences) error {
	payload, err := json.Marshal(prefs)
	if err != nil {
		return fmt.Errorf("desktop: encode host preferences: %w", err)
	}
	_, err = r.eval(ctx, fmt.Sprintf(`
const prefs = %s;
if (window.__gotaHost && typeof window.__gotaHost.applyHostPreferences === "function") {
  window.__gotaHost.applyHostPreferences(prefs);
}
window.dispatchEvent(new CustomEvent("gota:host-preferences", { detail: prefs }));
return true;
`, payload))
	if err != nil {
		return fmt.Errorf("desktop: apply host preferences: %w", err)
	}
	return nil
}
