package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVaultRegistryAndPreferencesPersistence(t *testing.T) {
	tmp := t.TempDir()
	regPath := filepath.Join(tmp, "vaults.json")
	prefsPath := filepath.Join(tmp, "preferences.json")

	v1 := filepath.Join(tmp, "vault-alpha")
	v2 := filepath.Join(tmp, "vault-beta")
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)

	entries := UpsertVaultEntry(nil, v1, t1)
	entries = UpsertVaultEntry(entries, v2, t2)
	if len(entries) != 2 || entries[0].Root != v2 || entries[0].Name != "vault-beta" {
		t.Fatalf("unexpected entries order: %+v", entries)
	}
	// Re-opening v1 promotes it to the top and deduplicates.
	entries = UpsertVaultEntry(entries, v1, t2.Add(time.Minute))
	if len(entries) != 2 || entries[0].Root != v1 {
		t.Fatalf("expected v1 promoted and deduplicated, got %+v", entries)
	}

	if err := SaveVaultRegistryTo(regPath, VaultRegistry{ActiveVault: v1, Vaults: entries}); err != nil {
		t.Fatalf("SaveVaultRegistryTo: %v", err)
	}
	loaded, err := LoadVaultRegistryFrom(regPath)
	if err != nil {
		t.Fatalf("LoadVaultRegistryFrom: %v", err)
	}
	if loaded.ActiveVault != v1 || len(loaded.Vaults) != 2 {
		t.Fatalf("loaded registry = %+v", loaded)
	}
	if info, err := os.Stat(regPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("registry permissions = %v err=%v, want 0600", info.Mode().Perm(), err)
	}

	afterRemove := RemoveVaultEntry(loaded.Vaults, v2)
	if len(afterRemove) != 1 || afterRemove[0].Root != v1 {
		t.Fatalf("unexpected entries after remove: %+v", afterRemove)
	}

	wantPrefs := DesktopPreferences{
		Locale:       "en-US",
		ThemeMode:    "dark",
		ThemeID:      "nord-dark",
		LightThemeID: "sepia-paper",
		DarkThemeID:  "nord-dark",
	}
	if err := SaveDesktopPreferencesTo(prefsPath, wantPrefs); err != nil {
		t.Fatalf("SaveDesktopPreferencesTo: %v", err)
	}
	gotPrefs, err := LoadDesktopPreferencesFrom(prefsPath)
	if err != nil {
		t.Fatalf("LoadDesktopPreferencesFrom: %v", err)
	}
	if gotPrefs != wantPrefs {
		t.Fatalf("got prefs %+v, want %+v", gotPrefs, wantPrefs)
	}
}
