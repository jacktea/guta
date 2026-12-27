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

// openSQLiteDB opens a pure-Go ncruces SQLite database in WAL mode with the
// current and legacy FTS5 tokenizer names registered.
func openSQLiteDB(ctx context.Context, dbPath string) (*sql.DB, error) {
	return openSQLiteDBWithTokenizers(ctx, dbPath, mixedTokenizerNames()...)
}

// openSQLiteDBWithTokenizers opens the database registering exactly the given
// FTS5 tokenizer names. Tests use it to build index databases whose tables
// reference tokenizer names this build does not register.
func openSQLiteDBWithTokenizers(ctx context.Context, dbPath string, tokenizerNames ...string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("vault: create sqlite db dir: %w", err)
	}
	dsn := (&url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(dbPath),
	}).String() + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"

	db, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		return fts5.RegisterCustom(c, func(a *fts5.API) error {
			for _, name := range tokenizerNames {
				if err := a.CreateTokenizer(name, newMixedTokenizer); err != nil {
					return fmt.Errorf("vault: register fts tokenizer %q: %w", name, err)
				}
			}
			return nil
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
	if _, err := s.db.ExecContext(ctx, indexSchemaWith(mixedTokenizerName)); err != nil {
		return fmt.Errorf("vault: migrate index schema: %w", err)
	}
	return nil
}

// RepairUnavailableFTSTables drops the locally derived FTS5 tables and recreates
// them with the tokenizer registered by this build.
//
// It recovers index databases whose FTS5 tables reference a tokenizer name that
// no longer exists (for example an index database created before the product was
// renamed). Only derived local state is touched: the synced node files stay
// authoritative and the caller repopulates the index afterwards.
func (s *IndexDB) RepairUnavailableFTSTables(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("vault: index db is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS fts_docs`,
		`DROP TABLE IF EXISTS fts_blocks`,
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("vault: drop stale fts tables: %w", err)
		}
	}
	return s.migrate(ctx)
}

// indexSchemaWith renders the local index schema for one FTS5 tokenizer name
// (docs and blocks share the same tokenizer).
func indexSchemaWith(tokenizer string) string {
	return fmt.Sprintf(indexSchemaTemplate, tokenizer, tokenizer)
}

const indexSchemaTemplate = `
CREATE TABLE IF NOT EXISTS vault_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS objects (
	sha256 TEXT PRIMARY KEY,
	extension TEXT NOT NULL,
	media_type TEXT NOT NULL,
	byte_size INTEGER NOT NULL,
	rel_path TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_objects_media_type ON objects(media_type);
CREATE TABLE IF NOT EXISTS remote_objects (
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
	object_ready INTEGER NOT NULL DEFAULT 1,
	byte_size INTEGER NOT NULL DEFAULT 0,
	no_text_layer INTEGER NOT NULL DEFAULT 0,
	page_count INTEGER NOT NULL DEFAULT 0,
	extraction_object_id TEXT NOT NULL DEFAULT ''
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
CREATE TABLE IF NOT EXISTS object_refs (
	doc_id TEXT NOT NULL,
	object_id TEXT NOT NULL,
	PRIMARY KEY (doc_id, object_id)
);
CREATE INDEX IF NOT EXISTS idx_object_refs_object ON object_refs(object_id);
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
	tokenize='%s'
);
CREATE VIRTUAL TABLE IF NOT EXISTS fts_blocks USING fts5(
	doc_id UNINDEXED,
	block_id UNINDEXED,
	top_level_block_id UNINDEXED,
	block_type UNINDEXED,
	heading_level UNINDEXED,
	ordinal UNINDEXED,
	text,
	tokenize='%s'
);
`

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
