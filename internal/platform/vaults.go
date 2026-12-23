package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// VaultRegistryFilename stores the local list of known/recent vaults in the
// per-user application-support directory (never inside a synced Vault).
const VaultRegistryFilename = "vaults.json"

// MaxRecentVaults caps the persisted recent-vault history.
const MaxRecentVaults = 32

// VaultEntry describes a known local vault directory for multi-vault switching.
type VaultEntry struct {
	Root       string    `json:"root"`
	Name       string    `json:"name"`
	LastOpened time.Time `json:"last_opened,omitempty"`
}

// VaultRegistry is the local-only registry of recent vaults.
type VaultRegistry struct {
	ActiveVault string       `json:"active_vault,omitempty"`
	Vaults      []VaultEntry `json:"vaults"`
}

// VaultRegistryPath returns the path of the local vault registry JSON file.
func VaultRegistryPath() (string, error) {
	dir, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, VaultRegistryFilename), nil
}

func normalizeVaultRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	return filepath.Clean(root)
}

func vaultDisplayNameFromRoot(root string) string {
	clean := filepath.Clean(strings.TrimSpace(root))
	base := filepath.Base(clean)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return clean
	}
	return base
}

func normalizeVaultEntries(entries []VaultEntry) []VaultEntry {
	if len(entries) == 0 {
		return []VaultEntry{}
	}
	seen := make(map[string]int, len(entries))
	out := make([]VaultEntry, 0, len(entries))
	for _, entry := range entries {
		root := normalizeVaultRoot(entry.Root)
		if root == "" {
			continue
		}
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			name = vaultDisplayNameFromRoot(root)
		}
		normalized := VaultEntry{
			Root:       root,
			Name:       name,
			LastOpened: entry.LastOpened.UTC(),
		}
		if idx, exists := seen[root]; exists {
			if normalized.LastOpened.After(out[idx].LastOpened) {
				out[idx] = normalized
			}
			continue
		}
		seen[root] = len(out)
		out = append(out, normalized)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].LastOpened.Equal(out[j].LastOpened) {
			return out[i].LastOpened.After(out[j].LastOpened)
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > MaxRecentVaults {
		out = out[:MaxRecentVaults]
	}
	return out
}

// LoadVaultRegistry reads the persisted vault registry. If vaults.json does not
// exist yet, it seeds the list from active-vault.json when available.
func LoadVaultRegistry() (VaultRegistry, error) {
	path, err := VaultRegistryPath()
	if err != nil {
		return VaultRegistry{}, err
	}
	reg, err := LoadVaultRegistryFrom(path)
	if err != nil {
		return VaultRegistry{}, err
	}
	if len(reg.Vaults) == 0 {
		if cfg, cerr := LoadActiveVaultConfig(); cerr == nil && cfg.VaultRoot != "" {
			root := normalizeVaultRoot(cfg.VaultRoot)
			ts := cfg.UpdatedAt
			if ts.IsZero() {
				ts = time.Now().UTC()
			}
			reg.ActiveVault = root
			reg.Vaults = []VaultEntry{{
				Root:       root,
				Name:       vaultDisplayNameFromRoot(root),
				LastOpened: ts.UTC(),
			}}
		}
	}
	return reg, nil
}

// LoadVaultRegistryFrom reads a vault registry from an explicit path.
func LoadVaultRegistryFrom(path string) (VaultRegistry, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return VaultRegistry{Vaults: []VaultEntry{}}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return VaultRegistry{Vaults: []VaultEntry{}}, nil
		}
		return VaultRegistry{}, fmt.Errorf("platform: read vault registry: %w", err)
	}
	var reg VaultRegistry
	if err := json.Unmarshal(raw, &reg); err != nil {
		return VaultRegistry{}, fmt.Errorf("platform: parse vault registry: %w", err)
	}
	reg.ActiveVault = normalizeVaultRoot(reg.ActiveVault)
	reg.Vaults = normalizeVaultEntries(reg.Vaults)
	return reg, nil
}

// SaveVaultRegistry atomically persists the local vault registry.
func SaveVaultRegistry(reg VaultRegistry) error {
	path, err := VaultRegistryPath()
	if err != nil {
		return err
	}
	return SaveVaultRegistryTo(path, reg)
}

// SaveVaultRegistryTo atomically writes a vault registry to an explicit path.
func SaveVaultRegistryTo(path string, reg VaultRegistry) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("platform: empty vault registry path")
	}
	reg.ActiveVault = normalizeVaultRoot(reg.ActiveVault)
	reg.Vaults = normalizeVaultEntries(reg.Vaults)
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return fmt.Errorf("platform: encode vault registry: %w", err)
	}
	return writeFileAtomic(path, ".vaults-*.tmp", raw, 0o600)
}

// UpsertVaultEntry returns a normalized copy of entries with root promoted to the front.
func UpsertVaultEntry(entries []VaultEntry, root string, now time.Time) []VaultEntry {
	clean := normalizeVaultRoot(root)
	if clean == "" {
		return normalizeVaultEntries(entries)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	next := make([]VaultEntry, 0, len(entries)+1)
	next = append(next, VaultEntry{
		Root:       clean,
		Name:       vaultDisplayNameFromRoot(clean),
		LastOpened: now.UTC(),
	})
	for _, e := range entries {
		if normalizeVaultRoot(e.Root) == clean {
			continue
		}
		next = append(next, e)
	}
	return normalizeVaultEntries(next)
}

// RemoveVaultEntry returns a normalized copy of entries without root.
func RemoveVaultEntry(entries []VaultEntry, root string) []VaultEntry {
	clean := normalizeVaultRoot(root)
	out := make([]VaultEntry, 0, len(entries))
	for _, e := range entries {
		if normalizeVaultRoot(e.Root) == clean {
			continue
		}
		out = append(out, e)
	}
	return normalizeVaultEntries(out)
}

// RecordRecentVault records root as the active and most-recent vault in vaults.json.
func RecordRecentVault(root string) error {
	reg, err := LoadVaultRegistry()
	if err != nil {
		return err
	}
	clean := normalizeVaultRoot(root)
	if clean == "" {
		return errors.New("platform: empty vault path")
	}
	reg.ActiveVault = clean
	reg.Vaults = UpsertVaultEntry(reg.Vaults, clean, time.Now().UTC())
	return SaveVaultRegistry(reg)
}

// RemoveRecentVault removes root from vaults.json without deleting files on disk.
func RemoveRecentVault(root string) error {
	reg, err := LoadVaultRegistry()
	if err != nil {
		return err
	}
	clean := normalizeVaultRoot(root)
	reg.Vaults = RemoveVaultEntry(reg.Vaults, clean)
	if reg.ActiveVault == clean {
		reg.ActiveVault = ""
	}
	return SaveVaultRegistry(reg)
}
