package vault_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/vault"
)

func TestCreateAndOpenVaultInitializesIsolatedLayoutV3(t *testing.T) {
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
	if meta.SchemaVersion != 3 || vault.CurrentSchemaVersion != 3 {
		t.Fatalf("schema_version = %d (CurrentSchemaVersion=%d), want 3", meta.SchemaVersion, vault.CurrentSchemaVersion)
	}

	// vault.json must contain ONLY vault_id, schema_version: 3, created_at.
	rawMeta, err := os.ReadFile(filepath.Join(root, "vault.json"))
	if err != nil {
		t.Fatalf("read vault.json: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(rawMeta, &onDisk); err != nil {
		t.Fatalf("vault.json is not valid JSON: %v", err)
	}
	if len(onDisk) != 3 {
		t.Fatalf("vault.json keys = %v, want exactly vault_id, schema_version, created_at", onDisk)
	}
	if got := onDisk["vault_id"]; got != meta.VaultID {
		t.Fatalf("vault.json vault_id = %v, want %q", got, meta.VaultID)
	}
	if got := onDisk["schema_version"]; got != float64(3) {
		t.Fatalf("vault.json schema_version = %v, want 3", got)
	}
	if _, ok := onDisk["created_at"]; !ok {
		t.Fatalf("vault.json missing created_at")
	}
	if _, hasKDocVer := onDisk["kdoc_schema_version"]; hasKDocVer {
		t.Fatalf("vault.json must not contain kdoc_schema_version")
	}

	// Sync-zone directories exist.
	for _, rel := range []string{"nodes", "objects"} {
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
		if strings.HasPrefix(relSlash, "nodes/") || strings.HasPrefix(relSlash, "objects/") || relSlash == "vault.json" {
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

func TestOpenVaultRejectsLegacyAndUnsupportedSchemas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	for _, badVersion := range []string{"0", "1", "2", "4"} {
		t.Run("schema_v"+badVersion, func(t *testing.T) {
			badRoot := filepath.Join(t.TempDir(), "bad-v"+badVersion)
			if err := os.MkdirAll(badRoot, 0o755); err != nil {
				t.Fatalf("mkdir bad root: %v", err)
			}
			badMeta := []byte(`{"created_at":"2026-01-01T00:00:00Z","kdoc_schema_version":1,"schema_version":` + badVersion + `,"vault_id":"01BADVAULT0000000000000001"}`)
			if err := os.WriteFile(filepath.Join(badRoot, vault.VaultMetaFilename), badMeta, 0o644); err != nil {
				t.Fatalf("write bad vault.json: %v", err)
			}
			if _, err := vault.OpenVault(ctx, badRoot); !errors.Is(err, vault.ErrUnsupportedSchema) {
				t.Fatalf("OpenVault(schema_version=%s) err = %v, want ErrUnsupportedSchema", badVersion, err)
			}
		})
	}
}

type unexpectedSyncFileError struct{ path string }

func (e *unexpectedSyncFileError) Error() string {
	return "unexpected file in sync zone: " + e.path
}
