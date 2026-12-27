package app_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/platform"
)

func TestActiveVaultPersistenceHookTracksCreateOpenClose(t *testing.T) {
	t.Setenv("GUTA_APP_SUPPORT_DIR", t.TempDir())
	t.Setenv("GUTA_RUNTIME_DIR", "")
	ctx := context.Background()
	a := app.New()
	a.SetActiveVaultPersistence(func(root string) error {
		if root == "" {
			return platform.ClearActiveVaultPath()
		}
		return platform.SaveActiveVaultPath(root)
	})
	defer a.Close()

	rootA := filepath.Join(t.TempDir(), "vault-a")
	if _, err := a.CreateVault(ctx, rootA); err != nil {
		t.Fatalf("CreateVault(rootA): %v", err)
	}
	got, err := platform.LoadActiveVaultPath()
	if err != nil || got != rootA {
		t.Fatalf("persisted active vault after create = %q err=%v, want %q", got, err, rootA)
	}

	rootB := filepath.Join(t.TempDir(), "vault-b")
	if _, err := a.CreateVault(ctx, rootB); err != nil {
		t.Fatalf("CreateVault(rootB): %v", err)
	}
	got, err = platform.LoadActiveVaultPath()
	if err != nil || got != rootB {
		t.Fatalf("persisted active vault after switch = %q err=%v, want %q", got, err, rootB)
	}
	if _, err := a.OpenVault(ctx, rootA); err != nil {
		t.Fatalf("OpenVault(rootA): %v", err)
	}
	got, err = platform.LoadActiveVaultPath()
	if err != nil || got != rootA {
		t.Fatalf("persisted active vault after reopen = %q err=%v, want %q", got, err, rootA)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := platform.LoadActiveVaultPath(); err == nil {
		t.Fatalf("active vault config should be cleared on close")
	}
}
