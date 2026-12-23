package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PreferencesFilename stores local-only desktop appearance/locale preferences
// in the per-user application-support directory (never inside a synced Vault).
const PreferencesFilename = "preferences.json"

// CustomThemesDirname holds user-defined theme JSON files under AppSupportDir.
const CustomThemesDirname = "themes"

// DesktopPreferences persists user UI appearance and locale choices locally.
type DesktopPreferences struct {
	Locale       string `json:"locale,omitempty"`
	ThemeMode    string `json:"theme_mode,omitempty"`
	ThemeID      string `json:"theme_id,omitempty"`
	LightThemeID string `json:"light_theme_id,omitempty"`
	DarkThemeID  string `json:"dark_theme_id,omitempty"`
}

// PreferencesPath returns the local desktop preferences JSON path.
func PreferencesPath() (string, error) {
	dir, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, PreferencesFilename), nil
}

// CustomThemesDir returns the local directory containing user custom theme JSON files.
func CustomThemesDir() (string, error) {
	dir, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, CustomThemesDirname), nil
}

// LoadDesktopPreferences reads local preferences; missing file returns zero value.
func LoadDesktopPreferences() (DesktopPreferences, error) {
	path, err := PreferencesPath()
	if err != nil {
		return DesktopPreferences{}, err
	}
	return LoadDesktopPreferencesFrom(path)
}

// LoadDesktopPreferencesFrom reads preferences from an explicit path.
func LoadDesktopPreferencesFrom(path string) (DesktopPreferences, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return DesktopPreferences{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DesktopPreferences{}, nil
		}
		return DesktopPreferences{}, fmt.Errorf("platform: read preferences: %w", err)
	}
	var prefs DesktopPreferences
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return DesktopPreferences{}, fmt.Errorf("platform: parse preferences: %w", err)
	}
	return prefs, nil
}

// SaveDesktopPreferences atomically persists local desktop preferences.
func SaveDesktopPreferences(prefs DesktopPreferences) error {
	path, err := PreferencesPath()
	if err != nil {
		return err
	}
	return SaveDesktopPreferencesTo(path, prefs)
}

// SaveDesktopPreferencesTo atomically writes preferences JSON to an explicit path.
func SaveDesktopPreferencesTo(path string, prefs DesktopPreferences) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("platform: empty preferences path")
	}
	raw, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return fmt.Errorf("platform: encode preferences: %w", err)
	}
	return writeFileAtomic(path, ".preferences-*.tmp", raw, 0o600)
}

func writeFileAtomic(path, tmpPattern string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("platform: create config dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, tmpPattern)
	if err != nil {
		return fmt.Errorf("platform: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("platform: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("platform: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("platform: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("platform: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("platform: install config file: %w", err)
	}
	if err := os.Chmod(path, perm); err != nil {
		return fmt.Errorf("platform: chmod config file: %w", err)
	}
	return nil
}
