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
// with FTS5 enabled and initializes the bootstrap tables.
func OpenIndexDB(ctx context.Context, dbPath string) (*IndexDB, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("vault: empty index db path")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("vault: create index db dir: %w", err)
	}

	dsn := (&url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(dbPath),
	}).String() + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"

	db, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		return fts5.Register(c)
	})
	if err != nil {
		return nil, fmt.Errorf("vault: open sqlite index db: %w", err)
	}
	// Keep a single writer connection to avoid SQLITE_BUSY under concurrent Go goroutines.
	db.SetMaxOpenConns(1)

	store := &IndexDB{db: db}
	if err := store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *IndexDB) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS vault_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS blocks_fts USING fts5(
	doc_id UNINDEXED,
	block_id UNINDEXED,
	content
);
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

// IndexProbeBlock inserts a block row into the FTS5 index table.
func (s *IndexDB) IndexProbeBlock(ctx context.Context, docID, blockID, content string) error {
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO blocks_fts(doc_id, block_id, content) VALUES(?, ?, ?)`,
		docID,
		blockID,
		content,
	)
	if err != nil {
		return fmt.Errorf("vault: index probe block: %w", err)
	}
	return nil
}

// SearchProbeBlocks queries blocks_fts using FTS5 MATCH and returns "doc_id#block_id" hits.
func (s *IndexDB) SearchProbeBlocks(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT doc_id, block_id FROM blocks_fts WHERE blocks_fts MATCH ?`,
		query,
	)
	if err != nil {
		return nil, fmt.Errorf("vault: search probe blocks: %w", err)
	}
	defer rows.Close()

	var hits []string
	for rows.Next() {
		var docID, blockID string
		if err := rows.Scan(&docID, &blockID); err != nil {
			return nil, fmt.Errorf("vault: scan probe hit: %w", err)
		}
		hits = append(hits, docID+"#"+blockID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate probe hits: %w", err)
	}
	return hits, nil
}
