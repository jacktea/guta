package vault_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/gota/internal/vault"
)

func TestCreateAndOpenVaultInitializesIsolatedLayout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	root := filepath.Join(t.TempDir(), "nested", "my-vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault() failed: %v", err)
	}

	meta := v.Meta()
	if meta.VaultID == "" {
		t.Fatalf("vault_id is empty")
	}
	if meta.SchemaVersion != vault.CurrentSchemaVersion {
		t.Fatalf("schema_version = %d, want %d", meta.SchemaVersion, vault.CurrentSchemaVersion)
	}
	if meta.KDocSchemaVersion != vault.KDocSchemaVersion {
		t.Fatalf("kdoc_schema_version = %d, want %d", meta.KDocSchemaVersion, vault.KDocSchemaVersion)
	}

	// vault.json must exist in the sync zone and contain the same identity.
	rawMeta, err := os.ReadFile(filepath.Join(root, "vault.json"))
	if err != nil {
		t.Fatalf("read vault.json: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(rawMeta, &onDisk); err != nil {
		t.Fatalf("vault.json is not valid JSON: %v", err)
	}
	if got := onDisk["vault_id"]; got != meta.VaultID {
		t.Fatalf("vault.json vault_id = %v, want %q", got, meta.VaultID)
	}
	if got := onDisk["schema_version"]; got != float64(vault.CurrentSchemaVersion) {
		t.Fatalf("vault.json schema_version = %v, want %d", got, vault.CurrentSchemaVersion)
	}

	// Sync-zone directories exist.
	for _, rel := range []string{"docs", "assets"} {
		info, err := os.Stat(filepath.Join(root, rel))
		if err != nil || !info.IsDir() {
			t.Fatalf("expected sync dir %q: info=%v err=%v", rel, info, err)
		}
	}

	// Runtime zone is physically isolated under .vault and holds both DBs.
	for _, rel := range []string{".vault/index.db", ".vault/sync_state.db"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected runtime file %q: %v", rel, err)
		}
	}

	// No SQLite database files may ever live in the sync zone.
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == filepath.Join(root, ".vault") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if strings.HasPrefix(relSlash, "docs/") || strings.HasPrefix(relSlash, "assets/") || relSlash == "vault.json" {
			return nil
		}
		return &unexpectedSyncFileError{path: relSlash}
	})
	if err != nil {
		t.Fatalf("unexpected file in sync zone: %v", err)
	}

	if err := v.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}

	// Reopening an existing vault preserves identity.
	reopened, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault() failed: %v", err)
	}
	defer reopened.Close()
	if reopened.Meta().VaultID != meta.VaultID {
		t.Fatalf("reopened vault_id = %q, want %q", reopened.Meta().VaultID, meta.VaultID)
	}

	// Creating over an existing vault is rejected.
	if _, err := vault.CreateVault(ctx, root); !errors.Is(err, vault.ErrVaultExists) {
		t.Fatalf("second CreateVault() error = %v, want ErrVaultExists", err)
	}

	// Opening a directory that is not a vault is rejected.
	plain := t.TempDir()
	if _, err := vault.OpenVault(ctx, plain); !errors.Is(err, vault.ErrNotVault) {
		t.Fatalf("OpenVault(plain) error = %v, want ErrNotVault", err)
	}
}

type unexpectedSyncFileError struct{ path string }

func (e *unexpectedSyncFileError) Error() string {
	return "unexpected file in sync zone: " + e.path
}
