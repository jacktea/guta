package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestActiveVaultConfigPersistsInLocalAppSupportDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GUTA_APP_SUPPORT_DIR", dir)
	t.Setenv("GUTA_RUNTIME_DIR", "")

	// Nothing configured yet.
	if _, err := LoadActiveVaultPath(); !errors.Is(err, ErrNoActiveVault) {
		t.Fatalf("LoadActiveVaultPath() err = %v, want ErrNoActiveVault", err)
	}

	vaultRoot := filepath.Join(dir, "vaults", "work")
	if err := SaveActiveVaultPath(vaultRoot); err != nil {
		t.Fatalf("SaveActiveVaultPath: %v", err)
	}
	configPath := filepath.Join(dir, "active-vault.json")
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("active vault config missing at %s: %v", configPath, err)
	}
	// Must never be written inside the synced vault itself.
	if _, err := os.Stat(filepath.Join(vaultRoot, "active-vault.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("active vault config must not live inside the vault")
	}

	got, err := LoadActiveVaultPath()
	if err != nil {
		t.Fatalf("LoadActiveVaultPath: %v", err)
	}
	wantAbs, _ := filepath.Abs(vaultRoot)
	if got != wantAbs {
		t.Fatalf("LoadActiveVaultPath() = %q, want %q", got, wantAbs)
	}

	if err := ClearActiveVaultPath(); err != nil {
		t.Fatalf("ClearActiveVaultPath: %v", err)
	}
	if _, err := LoadActiveVaultPath(); !errors.Is(err, ErrNoActiveVault) {
		t.Fatalf("Load after clear err = %v, want ErrNoActiveVault", err)
	}
	// Clearing again is idempotent.
	if err := ClearActiveVaultPath(); err != nil {
		t.Fatalf("second ClearActiveVaultPath: %v", err)
	}
}

func TestRuntimeDirHonorsEnvOverridesForIsolatedTests(t *testing.T) {
	base := t.TempDir()
	appDir := filepath.Join(base, "app")
	runtimeDir := filepath.Join(base, "runtime")
	t.Setenv("GUTA_APP_SUPPORT_DIR", appDir)
	t.Setenv("GUTA_RUNTIME_DIR", runtimeDir)

	gotApp, err := AppSupportDir()
	if err != nil || gotApp != appDir {
		t.Fatalf("AppSupportDir() = %q err=%v, want %q", gotApp, err, appDir)
	}
	gotRuntime, err := RuntimeDir()
	if err != nil || gotRuntime != runtimeDir {
		t.Fatalf("RuntimeDir() = %q err=%v, want %q", gotRuntime, err, runtimeDir)
	}
}
