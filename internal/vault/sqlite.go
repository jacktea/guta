package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// IndexDB wraps the local SQLite WAL index database using pure-Go ncruces/go-sqlite3.
type IndexDB struct {
	db *sql.DB
	mu sync.Mutex
}

// OpenIndexDB opens (or creates) the SQLite index database at dbPath in WAL mode
// with FTS5 enabled and initializes the bootstrap metadata table.
func OpenIndexDB(ctx context.Context, dbPath string) (*IndexDB, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("vault: empty index db path")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("vault: create index db dir: %w", err)
	}

	db, err := openSQLiteDB(ctx, dbPath)
	if err != nil {
		return nil, fmt.Errorf("vault: open sqlite index db: %w", err)
	}

	store := &IndexDB{db: db}
	if err := store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// openSQLiteDB opens a pure-Go ncruces SQLite database in WAL mode with FTS5 registered.
func openSQLiteDB(ctx context.Context, dbPath string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("vault: create sqlite db dir: %w", err)
	}
	dsn := (&url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(dbPath),
	}).String() + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"

	db, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		return fts5.RegisterCustom(c, func(a *fts5.API) error {
			return a.CreateTokenizer(mixedTokenizerName, newMixedTokenizer)
		})
	})
	if err != nil {
		return nil, err
	}
	// Keep a single writer connection to avoid SQLITE_BUSY under concurrent Go goroutines.
	db.SetMaxOpenConns(1)
	_ = ctx
	return db, nil
}

func (s *IndexDB) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS vault_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS assets (
	sha256 TEXT PRIMARY KEY,
	extension TEXT NOT NULL,
	media_type TEXT NOT NULL,
	byte_size INTEGER NOT NULL,
	rel_path TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_assets_media_type ON assets(media_type);
CREATE TABLE IF NOT EXISTS remote_assets (
	sha256 TEXT PRIMARY KEY,
	extension TEXT NOT NULL,
	media_type TEXT NOT NULL,
	byte_size INTEGER NOT NULL,
	remote_path TEXT NOT NULL,
	last_modified TEXT NOT NULL DEFAULT '',
	recorded_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS indexed_docs (
	doc_id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	title TEXT NOT NULL,
	parent_id TEXT,
	sort_order INTEGER NOT NULL DEFAULT 0,
	rev INTEGER NOT NULL DEFAULT 0,
	content_hash TEXT NOT NULL DEFAULT '',
	tags_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL DEFAULT '',
	deleted_at TEXT,
	doc_type TEXT NOT NULL DEFAULT '',
	mime_type TEXT NOT NULL DEFAULT '',
	asset_ready INTEGER NOT NULL DEFAULT 1,
	byte_size INTEGER NOT NULL DEFAULT 0,
	no_text_layer INTEGER NOT NULL DEFAULT 0,
	page_count INTEGER NOT NULL DEFAULT 0,
	extraction_asset_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS doc_blocks (
	doc_id TEXT NOT NULL,
	block_id TEXT NOT NULL,
	top_level_block_id TEXT NOT NULL,
	block_type TEXT NOT NULL,
	heading_level INTEGER NOT NULL DEFAULT 0,
	ordinal INTEGER NOT NULL DEFAULT 0,
	text TEXT NOT NULL,
	page INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (doc_id, block_id)
);
CREATE INDEX IF NOT EXISTS idx_doc_blocks_doc ON doc_blocks(doc_id, ordinal);
CREATE TABLE IF NOT EXISTS headings (
	doc_id TEXT NOT NULL,
	block_id TEXT NOT NULL,
	level INTEGER NOT NULL DEFAULT 0,
	text TEXT NOT NULL,
	ordinal INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (doc_id, block_id)
);
CREATE TABLE IF NOT EXISTS doc_links (
	source_doc_id TEXT NOT NULL,
	occurrence_id TEXT NOT NULL DEFAULT '',
	source_block_id TEXT NOT NULL DEFAULT '',
	target_doc_id TEXT NOT NULL,
	target_block_id TEXT NOT NULL DEFAULT '',
	ordinal INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_doc_links_source ON doc_links(source_doc_id, ordinal);
CREATE INDEX IF NOT EXISTS idx_doc_links_target ON doc_links(target_doc_id);
CREATE TABLE IF NOT EXISTS doc_tags (
	doc_id TEXT NOT NULL,
	tag TEXT NOT NULL,
	PRIMARY KEY (doc_id, tag)
);
CREATE INDEX IF NOT EXISTS idx_doc_tags_tag ON doc_tags(tag);
CREATE TABLE IF NOT EXISTS asset_refs (
	doc_id TEXT NOT NULL,
	asset_id TEXT NOT NULL,
	PRIMARY KEY (doc_id, asset_id)
);
CREATE INDEX IF NOT EXISTS idx_asset_refs_asset ON asset_refs(asset_id);
CREATE TABLE IF NOT EXISTS drawing_refs (
	doc_id TEXT NOT NULL,
	drawing_id TEXT NOT NULL,
	version INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (doc_id, drawing_id, version)
);
CREATE VIRTUAL TABLE IF NOT EXISTS fts_docs USING fts5(
	doc_id UNINDEXED,
	title,
	tags,
	tokenize='gota_mixed'
);
CREATE VIRTUAL TABLE IF NOT EXISTS fts_blocks USING fts5(
	doc_id UNINDEXED,
	block_id UNINDEXED,
	top_level_block_id UNINDEXED,
	block_type UNINDEXED,
	heading_level UNINDEXED,
	ordinal UNINDEXED,
	text,
	tokenize='gota_mixed'
);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("vault: migrate index schema: %w", err)
	}
	if err := s.ensureIndexedDocsColumns(ctx); err != nil {
		return err
	}
	if err := s.ensureDocBlocksColumns(ctx); err != nil {
		return err
	}
	return nil
}

// ensureIndexedDocsColumns adds multi-format columns to pre-existing index DBs.
func (s *IndexDB) ensureIndexedDocsColumns(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(indexed_docs)`)
	if err != nil {
		return fmt.Errorf("vault: inspect indexed_docs columns: %w", err)
	}
	existing := map[string]bool{}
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
			_ = rows.Close()
			return fmt.Errorf("vault: scan indexed_docs column: %w", err)
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("vault: iterate indexed_docs columns: %w", err)
	}
	_ = rows.Close()
	columns := []struct {
		name string
		ddl  string
	}{
		{"doc_type", `ALTER TABLE indexed_docs ADD COLUMN doc_type TEXT NOT NULL DEFAULT ''`},
		{"mime_type", `ALTER TABLE indexed_docs ADD COLUMN mime_type TEXT NOT NULL DEFAULT ''`},
		{"asset_ready", `ALTER TABLE indexed_docs ADD COLUMN asset_ready INTEGER NOT NULL DEFAULT 1`},
		{"byte_size", `ALTER TABLE indexed_docs ADD COLUMN byte_size INTEGER NOT NULL DEFAULT 0`},
		{"no_text_layer", `ALTER TABLE indexed_docs ADD COLUMN no_text_layer INTEGER NOT NULL DEFAULT 0`},
		{"page_count", `ALTER TABLE indexed_docs ADD COLUMN page_count INTEGER NOT NULL DEFAULT 0`},
		{"extraction_asset_id", `ALTER TABLE indexed_docs ADD COLUMN extraction_asset_id TEXT NOT NULL DEFAULT ''`},
	}
	for _, col := range columns {
		if existing[col.name] {
			continue
		}
		if _, err := s.db.ExecContext(ctx, col.ddl); err != nil {
			return fmt.Errorf("vault: migrate indexed_docs add %s: %w", col.name, err)
		}
	}
	return nil
}

// ensureDocBlocksColumns adds the page column to pre-existing doc_blocks tables.
func (s *IndexDB) ensureDocBlocksColumns(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(doc_blocks)`)
	if err != nil {
		return fmt.Errorf("vault: inspect doc_blocks columns: %w", err)
	}
	hasPage := false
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
			_ = rows.Close()
			return fmt.Errorf("vault: scan doc_blocks column: %w", err)
		}
		if name == "page" {
			hasPage = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("vault: iterate doc_blocks columns: %w", err)
	}
	_ = rows.Close()
	if hasPage {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE doc_blocks ADD COLUMN page INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("vault: migrate doc_blocks add page: %w", err)
	}
	return nil
}

// Close closes the underlying SQLite connection pool.
func (s *IndexDB) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// JournalMode returns the active SQLite journal_mode pragma (lower-cased).
func (s *IndexDB) JournalMode(ctx context.Context) (string, error) {
	var mode string
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&mode); err != nil {
		return "", fmt.Errorf("vault: query journal_mode: %w", err)
	}
	return strings.ToLower(strings.TrimSpace(mode)), nil
}

// SetMeta inserts or updates a key-value metadata entry.
func (s *IndexDB) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO vault_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		key,
		value,
	)
	if err != nil {
		return fmt.Errorf("vault: set meta %q: %w", key, err)
	}
	return nil
}

// GetMeta retrieves a metadata entry by key.
func (s *IndexDB) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM vault_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("vault: get meta %q: %w", key, err)
	}
	return value, true, nil
}
