package vault_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jacktea/gota/internal/vault"
	"github.com/ncruces/go-sqlite3/driver"
)

func TestIndexMigrationAddsMultiformatColumnsToExistingDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), ".vault", "index.db")

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatalf("mkdir db dir: %v", err)
	}
	raw, err := driver.Open("file:" + filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatalf("open legacy sqlite db: %v", err)
	}
	oldSchema := `
CREATE TABLE indexed_docs (
	doc_id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	title TEXT NOT NULL,
	parent_id TEXT,
	sort_order INTEGER NOT NULL DEFAULT 0,
	rev INTEGER NOT NULL DEFAULT 0,
	content_hash TEXT NOT NULL DEFAULT '',
	tags_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL DEFAULT '',
	deleted_at TEXT
);
INSERT INTO indexed_docs (doc_id, kind, title) VALUES ('doc_old', 'document', 'Legacy');
`
	if _, err := raw.ExecContext(ctx, oldSchema); err != nil {
		t.Fatalf("create old schema: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	store, err := vault.OpenIndexDB(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenIndexDB migrate: %v", err)
	}
	defer func() { _ = store.Close() }()

	// Public read seam exercises the migrated doc_type/mime_type/asset_ready/
	// byte_size columns and their defaults for the legacy row.
	resp, err := store.SearchIndex(ctx, vault.SearchRequest{})
	if err != nil {
		t.Fatalf("SearchIndex after migrate: %v", err)
	}
	var legacy *vault.SearchResult
	for i := range resp.Results {
		if resp.Results[i].DocID == "doc_old" {
			legacy = &resp.Results[i]
			break
		}
	}
	if legacy == nil {
		t.Fatalf("legacy row missing from migrated index: %+v", resp.Results)
	}
	if legacy.DocType != "" || legacy.MimeType != "" || legacy.ByteSize != 0 || !legacy.AssetReady {
		t.Fatalf("legacy row defaults = doc_type=%q mime_type=%q byte_size=%d asset_ready=%v",
			legacy.DocType, legacy.MimeType, legacy.ByteSize, legacy.AssetReady)
	}
}
