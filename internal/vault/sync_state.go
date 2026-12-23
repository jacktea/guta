package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// SyncRecord is the local sync state for one node envelope.
// FileSHA256 is computed over the canonical whole-envelope JSON and is never synced itself.
type SyncRecord struct {
	NodeID               string     `json:"node_id"`
	Path                 string     `json:"path"`
	FileSHA256           string     `json:"file_sha256"`
	ContentHash          string     `json:"content_hash"`
	Rev                  int64      `json:"rev"`
	UpdatedAt            time.Time  `json:"updated_at"`
	LocalDirty           bool       `json:"local_dirty"`
	LastSyncedETag       string     `json:"last_synced_etag,omitempty"`
	LastSyncedFileSHA256 string     `json:"last_synced_file_sha256,omitempty"`
	RemoteModTime        *time.Time `json:"remote_mtime,omitempty"`
	LastSyncedAt         *time.Time `json:"last_synced_at,omitempty"`
}

// SyncStateDB wraps the local SQLite sync_state.db database under .vault/.
type SyncStateDB struct {
	db *sql.DB
}

// OpenSyncStateDB opens (or creates) sync_state.db in WAL mode.
func OpenSyncStateDB(ctx context.Context, dbPath string) (*SyncStateDB, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("vault: empty sync state db path")
	}
	db, err := openSQLiteDB(ctx, dbPath)
	if err != nil {
		return nil, fmt.Errorf("vault: open sync state db: %w", err)
	}
	store := &SyncStateDB{db: db}
	if err := store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SyncStateDB) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS sync_state (
	node_id TEXT PRIMARY KEY,
	path TEXT NOT NULL,
	file_sha256 TEXT NOT NULL,
	content_hash TEXT NOT NULL DEFAULT '',
	rev INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL,
	local_dirty INTEGER NOT NULL DEFAULT 1,
	last_synced_etag TEXT NOT NULL DEFAULT '',
	last_synced_file_sha256 TEXT NOT NULL DEFAULT '',
	remote_mtime TEXT,
	last_synced_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_sync_state_path ON sync_state(path);
CREATE INDEX IF NOT EXISTS idx_sync_state_dirty ON sync_state(local_dirty);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("vault: migrate sync_state schema: %w", err)
	}
	return nil
}

// Close closes the underlying SQLite pool.
func (s *SyncStateDB) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// JournalMode returns the active journal_mode pragma (lower-cased).
func (s *SyncStateDB) JournalMode(ctx context.Context) (string, error) {
	var mode string
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&mode); err != nil {
		return "", fmt.Errorf("vault: query sync_state journal_mode: %w", err)
	}
	return strings.ToLower(strings.TrimSpace(mode)), nil
}

// Upsert writes or replaces the sync state for one node.
func (s *SyncStateDB) Upsert(ctx context.Context, rec SyncRecord) error {
	var remoteMod, lastSynced any
	if rec.RemoteModTime != nil {
		remoteMod = rec.RemoteModTime.UTC().Format(time.RFC3339Nano)
	}
	if rec.LastSyncedAt != nil {
		lastSynced = rec.LastSyncedAt.UTC().Format(time.RFC3339Nano)
	}
	dirty := 0
	if rec.LocalDirty {
		dirty = 1
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO sync_state (
	node_id, path, file_sha256, content_hash, rev, updated_at, local_dirty,
	last_synced_etag, last_synced_file_sha256, remote_mtime, last_synced_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(node_id) DO UPDATE SET
	path = excluded.path,
	file_sha256 = excluded.file_sha256,
	content_hash = excluded.content_hash,
	rev = excluded.rev,
	updated_at = excluded.updated_at,
	local_dirty = excluded.local_dirty,
	last_synced_etag = excluded.last_synced_etag,
	last_synced_file_sha256 = excluded.last_synced_file_sha256,
	remote_mtime = excluded.remote_mtime,
	last_synced_at = excluded.last_synced_at
`, rec.NodeID, rec.Path, rec.FileSHA256, rec.ContentHash, rec.Rev,
		rec.UpdatedAt.UTC().Format(time.RFC3339Nano), dirty,
		rec.LastSyncedETag, rec.LastSyncedFileSHA256, remoteMod, lastSynced)
	if err != nil {
		return fmt.Errorf("vault: upsert sync_state %q: %w", rec.NodeID, err)
	}
	return nil
}

// Get retrieves the sync state for one node.
func (s *SyncStateDB) Get(ctx context.Context, nodeID string) (SyncRecord, bool, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT node_id, path, file_sha256, content_hash, rev, updated_at, local_dirty,
	last_synced_etag, last_synced_file_sha256, remote_mtime, last_synced_at
FROM sync_state WHERE node_id = ?`, nodeID)
	rec, err := scanSyncRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SyncRecord{}, false, nil
	}
	if err != nil {
		return SyncRecord{}, false, fmt.Errorf("vault: get sync_state %q: %w", nodeID, err)
	}
	return rec, true, nil
}

// Delete removes the sync state for one node.
func (s *SyncStateDB) Delete(ctx context.Context, nodeID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sync_state WHERE node_id = ?`, nodeID); err != nil {
		return fmt.Errorf("vault: delete sync_state %q: %w", nodeID, err)
	}
	return nil
}

// List returns all sync state records ordered by node ID.
func (s *SyncStateDB) List(ctx context.Context) ([]SyncRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT node_id, path, file_sha256, content_hash, rev, updated_at, local_dirty,
	last_synced_etag, last_synced_file_sha256, remote_mtime, last_synced_at
FROM sync_state ORDER BY node_id`)
	if err != nil {
		return nil, fmt.Errorf("vault: list sync_state: %w", err)
	}
	defer rows.Close()
	var out []SyncRecord
	for rows.Next() {
		rec, err := scanSyncRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("vault: scan sync_state: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate sync_state: %w", err)
	}
	return out, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSyncRecord(row rowScanner) (SyncRecord, error) {
	var (
		rec             SyncRecord
		updatedAtRaw    string
		dirty           int
		remoteModRaw    sql.NullString
		lastSyncedAtRaw sql.NullString
	)
	if err := row.Scan(
		&rec.NodeID, &rec.Path, &rec.FileSHA256, &rec.ContentHash, &rec.Rev,
		&updatedAtRaw, &dirty, &rec.LastSyncedETag, &rec.LastSyncedFileSHA256,
		&remoteModRaw, &lastSyncedAtRaw,
	); err != nil {
		return SyncRecord{}, err
	}
	rec.LocalDirty = dirty != 0
	parsed, err := time.Parse(time.RFC3339Nano, updatedAtRaw)
	if err != nil {
		return SyncRecord{}, fmt.Errorf("parse updated_at %q: %w", updatedAtRaw, err)
	}
	rec.UpdatedAt = parsed
	if remoteModRaw.Valid && remoteModRaw.String != "" {
		t, err := time.Parse(time.RFC3339Nano, remoteModRaw.String)
		if err != nil {
			return SyncRecord{}, fmt.Errorf("parse remote_mtime %q: %w", remoteModRaw.String, err)
		}
		rec.RemoteModTime = &t
	}
	if lastSyncedAtRaw.Valid && lastSyncedAtRaw.String != "" {
		t, err := time.Parse(time.RFC3339Nano, lastSyncedAtRaw.String)
		if err != nil {
			return SyncRecord{}, fmt.Errorf("parse last_synced_at %q: %w", lastSyncedAtRaw.String, err)
		}
		rec.LastSyncedAt = &t
	}
	return rec, nil
}

func syncNodePath(nodeID string) string {
	return path.Join(NodesDirName, NodeFilename(nodeID))
}

func syncStatePathFromNodePath(nodePath string) string {
	return filepath.ToSlash(nodePath)
}
