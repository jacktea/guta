package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/gota/internal/platform"
)

// HostPreferences is the native appearance/locale configuration pushed to the
// reused WebView Document Plugin host.
type HostPreferences struct {
	Locale       string           `json:"locale"`
	ThemeMode    string           `json:"theme_mode"`
	ThemeID      string           `json:"theme_id,omitempty"`
	Theme        *ThemeDefinition `json:"theme,omitempty"`
	LightThemeID string           `json:"light_theme_id,omitempty"`
	LightTheme   *ThemeDefinition `json:"light_theme,omitempty"`
	DarkThemeID  string           `json:"dark_theme_id,omitempty"`
	DarkTheme    *ThemeDefinition `json:"dark_theme,omitempty"`
}

// HostPreferencesRuntime is implemented by editor runtimes that can propagate
// native preference changes into the live WebView plugin host.
type HostPreferencesRuntime interface {
	ApplyHostPreferences(ctx context.Context, prefs HostPreferences) error
}

// SetPreferencesPersistence wires local appearance/locale persistence callbacks.
func (st *ShellState) SetPreferencesPersistence(save func(platform.DesktopPreferences) error) {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.prefsSaver = save
	st.mu.Unlock()
}

// SetWindowBackgroundCallback registers a hook invoked whenever the active
// theme changes so the native OS window background tracks the theme seamlessly.
func (st *ShellState) SetWindowBackgroundCallback(fn func(string)) {
	if st == nil {
		return
	}
	st.prefsMu.Lock()
	st.windowBgSetter = fn
	st.prefsMu.Unlock()
	if fn != nil {
		fn(st.ActiveThemeBackground())
	}
}

// ActiveThemeBackground returns the CSS color (or light-dark(...) pair in
// system mode) representing the active theme's title bar / window surface.
func (st *ShellState) ActiveThemeBackground() string {
	res := st.currentResolvedPreferences()
	switch res.mode {
	case ThemeModeLight:
		if bg := strings.TrimSpace(res.light.Tokens.Surface); bg != "" {
			return bg
		}
		return res.light.Tokens.Background
	case ThemeModeDark:
		if bg := strings.TrimSpace(res.dark.Tokens.Surface); bg != "" {
			return bg
		}
		return res.dark.Tokens.Background
	default:
		lightBg := strings.TrimSpace(res.light.Tokens.Surface)
		if lightBg == "" {
			lightBg = res.light.Tokens.Background
		}
		darkBg := strings.TrimSpace(res.dark.Tokens.Surface)
		if darkBg == "" {
			darkBg = res.dark.Tokens.Background
		}
		if lightBg != "" && darkBg != "" {
			return fmt.Sprintf("light-dark(%s, %s)", lightBg, darkBg)
		}
		return res.theme.Tokens.Background
	}
}

// SetCustomThemesDir configures the directory scanned for custom *.json themes.
func (st *ShellState) SetCustomThemesDir(dir string) {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.customThemesDir = strings.TrimSpace(dir)
	st.mu.Unlock()
	st.ReloadThemes()
}

// CustomThemesDir returns the configured user custom themes directory.
func (st *ShellState) CustomThemesDir() string {
	if st == nil {
		return ""
	}
	st.mu.Lock()
	dir := st.customThemesDir
	st.mu.Unlock()
	return dir
}

// ApplyDesktopPreferences applies loaded desktop preferences without rewriting them.
func (st *ShellState) ApplyDesktopPreferences(prefs platform.DesktopPreferences) {
	if st == nil {
		return
	}
	list := st.currentThemesList()
	resolved := resolvePreferencesAgainst(list, prefs)
	st.publishPreferencesState(resolved, false)
}

func (st *ShellState) currentThemesList() []ThemeDefinition {
	if st != nil && st.AvailableThemes != nil {
		if avail := st.AvailableThemes.Peek(); len(avail) > 0 {
			return avail
		}
	}
	return BuiltinThemes()
}

func findThemeIn(list []ThemeDefinition, id string) (ThemeDefinition, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ThemeDefinition{}, false
	}
	for _, th := range list {
		if th.ID == id {
			return th, true
		}
	}
	return ThemeDefinition{}, false
}

func resolveThemeIn(list []ThemeDefinition, id, fallbackMode string) ThemeDefinition {
	if th, ok := findThemeIn(list, id); ok {
		return th
	}
	return defaultBaseTheme(fallbackMode)
}

type resolvedPreferences struct {
	locale string
	mode   string
	theme  ThemeDefinition
	light  ThemeDefinition
	dark   ThemeDefinition
}

func (r resolvedPreferences) toDesktopPreferences() platform.DesktopPreferences {
	return platform.DesktopPreferences{
		Locale:       r.locale,
		ThemeMode:    r.mode,
		ThemeID:      r.theme.ID,
		LightThemeID: r.light.ID,
		DarkThemeID:  r.dark.ID,
	}
}

func (r resolvedPreferences) toHostPreferences() HostPreferences {
	light := r.light
	dark := r.dark
	active := r.theme
	return HostPreferences{
		Locale:       r.locale,
		ThemeMode:    r.mode,
		ThemeID:      active.ID,
		Theme:        &active,
		LightThemeID: light.ID,
		LightTheme:   &light,
		DarkThemeID:  dark.ID,
		DarkTheme:    &dark,
	}
}

func resolvePreferencesAgainst(list []ThemeDefinition, prefs platform.DesktopPreferences) resolvedPreferences {
	locale := LocaleZH
	if strings.TrimSpace(prefs.Locale) == LocaleEN {
		locale = LocaleEN
	}
	light := resolveThemeIn(list, prefs.LightThemeID, ThemeModeLight)
	dark := resolveThemeIn(list, prefs.DarkThemeID, ThemeModeDark)
	mode := strings.ToLower(strings.TrimSpace(prefs.ThemeMode))
	switch mode {
	case ThemeModeLight, ThemeModeDark:
	default:
		mode = ThemeModeSystem
	}
	active := light
	if mode == ThemeModeDark {
		active = dark
	}
	if themeID := strings.TrimSpace(prefs.ThemeID); themeID != "" {
		if found, ok := findThemeIn(list, themeID); ok {
			if found.Mode == ThemeModeDark {
				dark = found
			} else {
				light = found
			}
			active = found
			if mode == ThemeModeLight || mode == ThemeModeDark {
				mode = found.Mode
			} else {
				if mode == ThemeModeDark {
					active = dark
				} else {
					active = light
				}
			}
		}
	}
	return resolvedPreferences{
		locale: locale,
		mode:   mode,
		theme:  active,
		light:  light,
		dark:   dark,
	}
}

func (st *ShellState) currentResolvedPreferences() resolvedPreferences {
	if st == nil {
		light := defaultBaseTheme(ThemeModeLight)
		dark := defaultBaseTheme(ThemeModeDark)
		return resolvedPreferences{
			locale: LocaleZH,
			mode:   ThemeModeSystem,
			theme:  light,
			light:  light,
			dark:   dark,
		}
	}
	st.prefsMu.Lock()
	cached := st.prefsState
	st.prefsMu.Unlock()
	if cached != nil {
		return *cached
	}
	return resolvePreferencesAgainst(st.currentThemesList(), platform.DesktopPreferences{
		Locale:       st.Locale.Peek(),
		ThemeMode:    st.ThemeMode.Peek(),
		ThemeID:      st.ThemeID.Peek(),
		LightThemeID: st.LightThemeID.Peek(),
		DarkThemeID:  st.DarkThemeID.Peek(),
	})
}

func (st *ShellState) publishPreferencesState(res resolvedPreferences, persist bool) {
	if st == nil {
		return
	}
	cp := res
	st.prefsMu.Lock()
	st.prefsState = &cp
	bgSetter := st.windowBgSetter
	st.prefsMu.Unlock()
	st.publish(func() {
		st.Locale.Set(res.locale)
		st.LightThemeID.Set(res.light.ID)
		st.DarkThemeID.Set(res.dark.ID)
		st.ThemeID.Set(res.theme.ID)
		st.ThemeMode.Set(res.mode)
	})
	if bgSetter != nil {
		bgSetter(st.ActiveThemeBackground())
	}
	if persist {
		st.persistDesktopPreferencesSnapshot(res.toDesktopPreferences())
	}
	st.notifyHostPreferencesSnapshot(res.toHostPreferences())
}

func (st *ShellState) persistDesktopPreferencesSnapshot(prefs platform.DesktopPreferences) {
	if st == nil {
		return
	}
	st.mu.Lock()
	saver := st.prefsSaver
	st.mu.Unlock()
	if saver == nil {
		return
	}
	go func() {
		_ = saver(prefs)
	}()
}

func (st *ShellState) desktopPreferences() platform.DesktopPreferences {
	return st.currentResolvedPreferences().toDesktopPreferences()
}

func (st *ShellState) persistDesktopPreferences() {
	st.persistDesktopPreferencesSnapshot(st.desktopPreferences())
}

// ReloadThemes refreshes the combined list of built-in and user custom themes.
func (st *ShellState) ReloadThemes() {
	if st == nil {
		return
	}
	themes := BuiltinThemes()
	st.mu.Lock()
	dir := st.customThemesDir
	st.mu.Unlock()
	custom, warnings := LoadCustomThemesFromDir(dir)
	themes = append(themes, custom...)
	warnMsg := strings.Join(warnings, "；")

	cur := st.currentResolvedPreferences()
	res := resolvePreferencesAgainst(themes, cur.toDesktopPreferences())
	cp := res
	st.prefsMu.Lock()
	st.prefsState = &cp
	st.prefsMu.Unlock()
	st.publish(func() {
		st.AvailableThemes.Set(themes)
		st.ThemeWarning.Set(warnMsg)
		st.LightThemeID.Set(res.light.ID)
		st.DarkThemeID.Set(res.dark.ID)
		st.ThemeID.Set(res.theme.ID)
	})
	st.notifyHostPreferencesSnapshot(res.toHostPreferences())
}

func (st *ShellState) findThemeByID(id string) (ThemeDefinition, bool) {
	return findThemeIn(st.currentThemesList(), id)
}

func (st *ShellState) resolveThemeByID(id, fallbackMode string) ThemeDefinition {
	return resolveThemeIn(st.currentThemesList(), id, fallbackMode)
}

// SelectTheme activates a specific built-in or custom theme by ID.
func (st *ShellState) SelectTheme(id string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	th, ok := st.findThemeByID(id)
	if !ok {
		return fmt.Errorf("desktop: theme %q not found", id)
	}
	st.applyThemeSelection(th)
	return nil
}

// SelectThemeForMode pairs a theme with Light or Dark mode when following system appearance.
func (st *ShellState) SelectThemeForMode(id string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	list := st.currentThemesList()
	th, ok := findThemeIn(list, id)
	if !ok {
		return fmt.Errorf("desktop: theme %q not found", id)
	}
	cur := st.currentResolvedPreferences()
	light := cur.light
	dark := cur.dark
	active := cur.theme
	if th.Mode == ThemeModeDark {
		dark = th
		if cur.mode == ThemeModeDark {
			active = th
		}
	} else {
		light = th
		if cur.mode == ThemeModeLight {
			active = th
		}
	}
	st.publishPreferencesState(resolvedPreferences{
		locale: cur.locale,
		mode:   cur.mode,
		theme:  active,
		light:  light,
		dark:   dark,
	}, true)
	return nil
}

// ImportCustomTheme imports a JSON theme file into the custom themes dir and activates it.
func (st *ShellState) ImportCustomTheme(srcPath string) (ThemeDefinition, error) {
	if st == nil {
		return ThemeDefinition{}, errors.New("desktop: missing shell state")
	}
	dir := st.CustomThemesDir()
	def, err := ImportThemeFile(srcPath, dir)
	if err != nil {
		st.publish(func() { st.ThemeWarning.Set(err.Error()) })
		st.setStatusError(err)
		return ThemeDefinition{}, err
	}
	themes := BuiltinThemes()
	custom, warnings := LoadCustomThemesFromDir(dir)
	themes = append(themes, custom...)
	warnMsg := strings.Join(warnings, "；")
	cur := st.currentResolvedPreferences()
	light := cur.light
	dark := cur.dark
	mode := ThemeModeLight
	if def.Mode == ThemeModeDark {
		dark = def
		mode = ThemeModeDark
	} else {
		light = def
	}
	res := resolvedPreferences{
		locale: cur.locale,
		mode:   mode,
		theme:  def,
		light:  light,
		dark:   dark,
	}
	cp := res
	st.prefsMu.Lock()
	st.prefsState = &cp
	st.prefsMu.Unlock()
	st.publish(func() {
		st.AvailableThemes.Set(themes)
		st.ThemeWarning.Set(warnMsg)
		st.LightThemeID.Set(res.light.ID)
		st.DarkThemeID.Set(res.dark.ID)
		st.ThemeID.Set(res.theme.ID)
		st.ThemeMode.Set(res.mode)
	})
	st.persistDesktopPreferencesSnapshot(res.toDesktopPreferences())
	st.notifyHostPreferencesSnapshot(res.toHostPreferences())
	st.setStatus("Theme imported: " + def.DisplayName(cur.locale))
	return def, nil
}

func (st *ShellState) applyThemeSelection(th ThemeDefinition) {
	cur := st.currentResolvedPreferences()
	light := cur.light
	dark := cur.dark
	mode := ThemeModeLight
	if th.Mode == ThemeModeDark {
		dark = th
		mode = ThemeModeDark
	} else {
		light = th
	}
	st.publishPreferencesState(resolvedPreferences{
		locale: cur.locale,
		mode:   mode,
		theme:  th,
		light:  light,
		dark:   dark,
	}, true)
}

// DeleteCustomTheme removes a user custom theme file from disk and reloads themes.
func (st *ShellState) DeleteCustomTheme(id string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	th, ok := st.findThemeByID(id)
	if !ok {
		return fmt.Errorf("desktop: theme %q not found", id)
	}
	if th.Builtin {
		return errors.New("desktop: cannot delete built-in theme")
	}
	if strings.TrimSpace(th.SourcePath) != "" {
		if err := os.Remove(th.SourcePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			st.setStatusError(err)
			return err
		}
	}
	st.ReloadThemes()
	st.persistDesktopPreferences()
	return nil
}

// ImportCustomThemeWithPicker opens a file picker to import a custom theme JSON file.
func (st *ShellState) ImportCustomThemeWithPicker() {
	if st.FilePicker == nil {
		st.setStatus("No native file picker configured")
		return
	}
	go func() {
		path, err := st.FilePicker(textsForLocale(st.Locale.Peek()).ThemeImportBtn, st.CustomThemesDir(), []string{"json"})
		if err != nil || strings.TrimSpace(path) == "" {
			if err != nil {
				st.setStatusError(err)
			}
			return
		}
		_, _ = st.ImportCustomTheme(path)
	}()
}

// ExportThemeTemplateWithPicker writes a starter custom theme JSON based on the active theme.
func (st *ShellState) ExportThemeTemplateWithPicker() {
	if st.SavePicker == nil {
		st.setStatus("No native save picker configured")
		return
	}
	go func() {
		defaultPath := "my-custom-theme.json"
		if dir := st.CustomThemesDir(); dir != "" {
			defaultPath = filepath.Join(dir, defaultPath)
		}
		path, err := st.SavePicker(textsForLocale(st.Locale.Peek()).ThemeExportTplBtn, defaultPath)
		if err != nil || strings.TrimSpace(path) == "" {
			if err != nil {
				st.setStatusError(err)
			}
			return
		}
		base := st.activeThemeDefinition()
		if err := ExportThemeTemplate(path, base); err != nil {
			st.setStatusError(err)
			return
		}
		st.setStatus("Theme template exported: " + path)
	}()
}

// OpenThemesDir creates the custom themes dir if needed and opens it in the OS file manager.
func (st *ShellState) OpenThemesDir() {
	dir := st.CustomThemesDir()
	if dir == "" {
		st.setStatus("Custom themes directory is not configured")
		return
	}
	go func() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			st.setStatusError(err)
			return
		}
		if err := platform.OpenLocalFile(dir); err != nil {
			st.setStatusError(err)
		}
	}()
}

func (st *ShellState) activeThemeDefinition() ThemeDefinition {
	if st == nil {
		return defaultBaseTheme(ThemeModeLight)
	}
	mode := st.ThemeMode.Peek()
	if mode == ThemeModeDark {
		return st.resolveThemeByID(st.DarkThemeID.Peek(), ThemeModeDark)
	}
	return st.resolveThemeByID(st.LightThemeID.Peek(), ThemeModeLight)
}

// hostPreferences returns the normalized native locale/theme preferences.
func (st *ShellState) hostPreferences() HostPreferences {
	return st.currentResolvedPreferences().toHostPreferences()
}

func (st *ShellState) notifyHostPreferencesSnapshot(prefs HostPreferences) {
	if st == nil {
		return
	}
	rt := st.PluginRuntime()
	prefsRuntime, ok := rt.(HostPreferencesRuntime)
	if !ok || prefsRuntime == nil {
		return
	}
	go func() {
		_ = prefsRuntime.ApplyHostPreferences(context.Background(), prefs)
	}()
}

func (st *ShellState) notifyHostPreferencesChanged() {
	if st == nil {
		return
	}
	st.notifyHostPreferencesSnapshot(st.hostPreferences())
}

// GetHostPreferences returns the current native locale and theme mode for the
// WebView plugin host startup/refresh handshake.
func (b *HostBridge) GetHostPreferences(_ context.Context) (HostPreferences, error) {
	if b == nil || b.state == nil {
		return HostPreferences{}, fmt.Errorf("desktop: missing shell state")
	}
	return b.state.hostPreferences(), nil
}

// ListThemes returns all available built-in and custom themes.
func (b *HostBridge) ListThemes(_ context.Context) ([]ThemeDefinition, error) {
	if b == nil || b.state == nil {
		return BuiltinThemes(), nil
	}
	return append([]ThemeDefinition(nil), b.state.AvailableThemes.Peek()...), nil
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
