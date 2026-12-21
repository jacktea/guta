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

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// IndexDB wraps the local SQLite WAL index database using pure-Go ncruces/go-sqlite3.
type IndexDB struct {
	db *sql.DB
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
		return fts5.Register(c)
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
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("vault: migrate index schema: %w", err)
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
