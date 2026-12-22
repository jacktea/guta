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

func TestOpenVaultSupportsSchemaV1ZeroMigrationAndRejectsUnsupported(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Create a new vault and verify schema_version is 2.
	v2Root := filepath.Join(t.TempDir(), "v2-vault")
	v2, err := vault.CreateVault(ctx, v2Root)
	if err != nil {
		t.Fatalf("CreateVault(v2): %v", err)
	}
	if v2.Meta().SchemaVersion != 2 || vault.CurrentSchemaVersion != 2 {
		t.Fatalf("v2 schema_version = %d (CurrentSchemaVersion=%d), want 2", v2.Meta().SchemaVersion, vault.CurrentSchemaVersion)
	}
	_ = v2.Close()

	// Construct a legacy schema_version: 1 vault with a folder and a document lacking "doc_type".
	v1Root := filepath.Join(t.TempDir(), "v1-vault")
	if err := os.MkdirAll(filepath.Join(v1Root, vault.DocsDirName), 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	metaRaw := []byte(`{"created_at":"2026-01-01T00:00:00Z","kdoc_schema_version":1,"schema_version":1,"vault_id":"01LEGACYVAULT0000000000001"}`)
	if err := os.WriteFile(filepath.Join(v1Root, vault.VaultMetaFilename), metaRaw, 0o644); err != nil {
		t.Fatalf("write v1 vault.json: %v", err)
	}

	folderID := "01LEGACYFOLDER000000000001"
	folderRaw := []byte(`{"content_hash":"","created_at":"2026-01-01T00:00:00Z","deleted_at":null,"deleted_batch_id":null,"id":"01LEGACYFOLDER000000000001","kdoc":null,"kind":"folder","parent_id":null,"rev":1,"sort_order":1000,"tags":[],"title":"Legacy Folder","updated_at":"2026-01-01T00:00:00Z"}`)
	if err := os.WriteFile(filepath.Join(v1Root, vault.DocsDirName, folderID+vault.NodeFileSuffix), folderRaw, 0o644); err != nil {
		t.Fatalf("write legacy folder: %v", err)
	}

	docID := "01LEGACYDOC000000000000001"
	kdocBody := sampleKDoc("legacy body")
	contentHash, err := vault.ContentHash(kdocBody)
	if err != nil {
		t.Fatalf("ContentHash: %v", err)
	}
	docMap := map[string]any{
		"content_hash":     contentHash,
		"created_at":       "2026-01-01T00:00:00Z",
		"deleted_at":       nil,
		"deleted_batch_id": nil,
		"id":               docID,
		"kdoc":             kdocBody,
		"kind":             "document",
		"parent_id":        folderID,
		"rev":              3,
		"sort_order":       1000,
		"tags":             []string{"legacy"},
		"title":            "Legacy Doc",
		"updated_at":       "2026-01-01T00:00:00Z",
	}
	docRaw, err := vault.CanonicalJSON(docMap)
	if err != nil {
		t.Fatalf("CanonicalJSON(docMap): %v", err)
	}
	if err := os.WriteFile(filepath.Join(v1Root, vault.DocsDirName, docID+vault.NodeFileSuffix), docRaw, 0o644); err != nil {
		t.Fatalf("write legacy doc: %v", err)
	}

	v1, err := vault.OpenVault(ctx, v1Root)
	if err != nil {
		t.Fatalf("OpenVault(v1): %v", err)
	}
	defer v1.Close()

	if v1.Meta().SchemaVersion != 1 {
		t.Fatalf("v1 reopened schema_version = %d, want 1", v1.Meta().SchemaVersion)
	}
	afterMetaRaw, err := os.ReadFile(filepath.Join(v1Root, vault.VaultMetaFilename))
	if err != nil {
		t.Fatalf("read v1 vault.json after open: %v", err)
	}
	if string(afterMetaRaw) != string(metaRaw) {
		t.Fatalf("OpenVault modified v1 vault.json:\ngot:  %s\nwant: %s", afterMetaRaw, metaRaw)
	}

	gotDoc, err := v1.GetNode(ctx, docID)
	if err != nil {
		t.Fatalf("GetNode(legacy doc): %v", err)
	}
	if gotDoc.EffectiveDocType() != vault.DocTypeKDoc {
		t.Fatalf("EffectiveDocType = %q, want %q", gotDoc.EffectiveDocType(), vault.DocTypeKDoc)
	}
	if err := vault.ValidateNodeInvariants(gotDoc); err != nil {
		t.Fatalf("ValidateNodeInvariants(legacy doc): %v", err)
	}
	gotFileSHA, err := vault.FileSHA256(gotDoc)
	if err != nil {
		t.Fatalf("FileSHA256(legacy doc): %v", err)
	}
	wantFileSHA := vault.SumSHA256Hex(docRaw)
	if gotFileSHA != wantFileSHA {
		t.Fatalf("legacy FileSHA256 = %q, want exact on-disk SHA %q", gotFileSHA, wantFileSHA)
	}

	nodes, err := v1.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes(v1): %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("ListNodes count = %d, want 2", len(nodes))
	}

	// Unsupported schema versions must be rejected.
	for _, badVersion := range []string{"0", "3"} {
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
	}
}

type unexpectedSyncFileError struct{ path string }

func (e *unexpectedSyncFileError) Error() string {
	return "unexpected file in sync zone: " + e.path
}
