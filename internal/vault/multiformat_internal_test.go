package vault

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestIndexMigrationAddsMultiformatColumnsToExistingDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), ".vault", "index.db")

	raw, err := openSQLiteDB(ctx, dbPath)
	if err != nil {
		t.Fatalf("openSQLiteDB: %v", err)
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

	store, err := OpenIndexDB(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenIndexDB migrate: %v", err)
	}
	defer func() { _ = store.Close() }()

	rows, err := store.db.QueryContext(ctx, `PRAGMA table_info(indexed_docs)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info: %v", err)
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var (
			cid       int
			name      string
			colType   string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan column: %v", err)
		}
		cols[name] = true
	}
	for _, want := range []string{"doc_type", "mime_type", "asset_ready", "byte_size"} {
		if !cols[want] {
			t.Fatalf("indexed_docs missing migrated column %q (got %v)", want, cols)
		}
	}
	// Old row receives safe defaults.
	var docType, mimeType string
	var ready int
	var byteSize int64
	if err := store.db.QueryRowContext(ctx, `SELECT doc_type, mime_type, asset_ready, byte_size FROM indexed_docs WHERE doc_id='doc_old'`).Scan(&docType, &mimeType, &ready, &byteSize); err != nil {
		t.Fatalf("select old row: %v", err)
	}
	if docType != "" || mimeType != "" || ready != 1 || byteSize != 0 {
		t.Fatalf("old row defaults = (%q,%q,%d,%d)", docType, mimeType, ready, byteSize)
	}
}
