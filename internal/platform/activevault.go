package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ActiveVaultConfigFilename stores the active vault path in the per-user local
// application-support directory. It is never placed inside a synced Vault.
const ActiveVaultConfigFilename = "active-vault.json"

// ErrNoActiveVault indicates no active vault path has been persisted yet.
var ErrNoActiveVault = errors.New("platform: no active vault configured")

// ActiveVaultConfig is the local-only config persisted for GUI/headless
// active-vault handoff.
type ActiveVaultConfig struct {
	VaultRoot string    `json:"vault_root"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// ActiveVaultConfigPath returns the path of the local active-vault config file.
func ActiveVaultConfigPath() (string, error) {
	dir, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ActiveVaultConfigFilename), nil
}

// LoadActiveVaultConfig reads and validates the persisted active-vault config.
// It returns ErrNoActiveVault when the config file does not exist.
func LoadActiveVaultConfig() (ActiveVaultConfig, error) {
	path, err := ActiveVaultConfigPath()
	if err != nil {
		return ActiveVaultConfig{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ActiveVaultConfig{}, ErrNoActiveVault
		}
		return ActiveVaultConfig{}, fmt.Errorf("platform: read active vault config: %w", err)
	}
	var cfg ActiveVaultConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ActiveVaultConfig{}, fmt.Errorf("platform: parse active vault config: %w", err)
	}
	cfg.VaultRoot = strings.TrimSpace(cfg.VaultRoot)
	if cfg.VaultRoot == "" {
		return ActiveVaultConfig{}, ErrNoActiveVault
	}
	return cfg, nil
}

// LoadActiveVaultPath returns the absolute active vault path persisted locally.
func LoadActiveVaultPath() (string, error) {
	cfg, err := LoadActiveVaultConfig()
	if err != nil {
		return "", err
	}
	root := cfg.VaultRoot
	if abs, aerr := filepath.Abs(root); aerr == nil {
		root = abs
	}
	return root, nil
}

// SaveActiveVaultPath atomically persists the active vault path locally.
func SaveActiveVaultPath(root string) error {
	root = strings.TrimSpace(root)
	if root == "" {
		return errors.New("platform: empty active vault path")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("platform: resolve active vault path: %w", err)
	}
	path, err := ActiveVaultConfigPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("platform: create app support dir: %w", err)
	}
	raw, err := json.MarshalIndent(ActiveVaultConfig{VaultRoot: abs, UpdatedAt: time.Now().UTC()}, "", "  ")
	if err != nil {
		return fmt.Errorf("platform: encode active vault config: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".active-vault-*.tmp")
	if err != nil {
		return fmt.Errorf("platform: create temp config: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("platform: chmod temp config: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("platform: write active vault config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("platform: sync active vault config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("platform: close active vault config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("platform: install active vault config: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("platform: chmod active vault config: %w", err)
	}
	return nil
}

// ClearActiveVaultPath removes the persisted active vault config (idempotent).
func ClearActiveVaultPath() error {
	path, err := ActiveVaultConfigPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("platform: clear active vault config: %w", err)
	}
	return nil
}
