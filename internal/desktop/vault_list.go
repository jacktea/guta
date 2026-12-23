package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/platform"
)

func vaultEntriesEqual(a, b []platform.VaultEntry) bool {
	return slices.EqualFunc(a, b, func(x, y platform.VaultEntry) bool {
		return x.Root == y.Root && x.Name == y.Name && x.LastOpened.Equal(y.LastOpened)
	})
}

// SetVaultRegistryPersistence wires local multi-vault list persistence callbacks.
// Passing nil disables disk writes (useful for isolated tests).
func (st *ShellState) SetVaultRegistryPersistence(save func(platform.VaultRegistry) error) {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.vaultRegistrySaver = save
	st.mu.Unlock()
}

// LoadVaultRegistry applies a previously loaded registry into reactive state.
func (st *ShellState) LoadVaultRegistry(reg platform.VaultRegistry) {
	if st == nil || st.RecentVaults == nil {
		return
	}
	entries := append([]platform.VaultEntry(nil), reg.Vaults...)
	st.publish(func() {
		st.RecentVaults.Set(entries)
	})
}

func (st *ShellState) recordRecentVault(root string) {
	if st == nil || st.RecentVaults == nil {
		return
	}
	root = strings.TrimSpace(root)
	if root == "" {
		return
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	root = filepath.Clean(root)
	next := platform.UpsertVaultEntry(st.RecentVaults.Peek(), root, time.Now().UTC())
	st.publish(func() {
		st.RecentVaults.Set(next)
	})
	st.persistVaultRegistry(root, next)
}

func (st *ShellState) persistVaultRegistry(activeRoot string, entries []platform.VaultEntry) {
	st.mu.Lock()
	saver := st.vaultRegistrySaver
	st.mu.Unlock()
	if saver == nil {
		return
	}
	reg := platform.VaultRegistry{
		ActiveVault: activeRoot,
		Vaults:      append([]platform.VaultEntry(nil), entries...),
	}
	go func() {
		_ = saver(reg)
	}()
}

// RemoveRecentVault removes root from the saved multi-vault list without
// deleting any vault files on disk.
func (st *ShellState) RemoveRecentVault(root string) error {
	if st == nil || st.RecentVaults == nil {
		return errors.New("desktop: missing shell state")
	}
	root = strings.TrimSpace(root)
	if root == "" {
		return errors.New("desktop: empty vault path")
	}
	next := platform.RemoveVaultEntry(st.RecentVaults.Peek(), root)
	st.publish(func() {
		st.RecentVaults.Set(next)
	})
	active := strings.TrimSpace(st.VaultPath.Peek())
	st.persistVaultRegistry(active, next)
	return nil
}

// ListVaults returns the known/recent vaults ordered most-recently-opened first.
func (st *ShellState) ListVaults() []platform.VaultEntry {
	if st == nil || st.RecentVaults == nil {
		return nil
	}
	return append([]platform.VaultEntry(nil), st.RecentVaults.Peek()...)
}

// SwitchVaultFromUI switches the active vault asynchronously from UI controls.
func (st *ShellState) SwitchVaultFromUI(root string) {
	root = strings.TrimSpace(root)
	if root == "" {
		return
	}
	go func() {
		st.publish(func() { st.VaultPathInput.Set(root) })
		_, _ = st.SwitchVault(context.Background(), root)
	}()
}

// ListVaults returns the known/recent vaults for IPC clients.
func (b *HostBridge) ListVaults(_ context.Context) ([]platform.VaultEntry, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.ListVaults(), nil
}

// RemoveVaultFromList forgets a vault from the switcher list without deleting files.
func (b *HostBridge) RemoveVaultFromList(_ context.Context, root string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.RemoveRecentVault(root)
}
