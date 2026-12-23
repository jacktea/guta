package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RemoteObjectState records a reference object that exists on the WebDAV remote
// but was intentionally deferred by Lazy Object Fetch (> configured threshold)
// and is not yet stored locally. Local state only; never synced.
type RemoteObjectState struct {
	SHA256       string    `json:"sha256"`
	Extension    string    `json:"extension"`
	MediaType    string    `json:"media_type"`
	ByteSize     int64     `json:"byte_size"`
	RemotePath   string    `json:"remote_path"`
	LastModified time.Time `json:"last_modified,omitempty"`
	RecordedAt   time.Time `json:"recorded_at"`
}

// RecordRemoteObjectState upserts deferred remote-only object metadata.
func (v *Vault) RecordRemoteObjectState(ctx context.Context, state RemoteObjectState) error {
	if v == nil || v.index == nil {
		return errors.New("vault: missing index")
	}
	sha, err := NormalizeObjectSHA256(state.SHA256)
	if err != nil {
		return err
	}
	ext, ok := normalizeObjectExtension(state.Extension)
	if !ok {
		return fmt.Errorf("%w: unsupported object extension %q", ErrInvalidObject, state.Extension)
	}
	mediaType := normalizeMediaType(state.MediaType)
	if mediaType == "" {
		mediaType = inferMediaTypeForExtension(ext)
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	if state.RecordedAt.IsZero() {
		state.RecordedAt = v.now()
	}
	state.SHA256 = sha
	state.Extension = ext
	state.MediaType = mediaType
	return v.index.UpsertRemoteObject(ctx, state)
}

// GetRemoteObjectState returns deferred remote-only state for objectID, if any.
func (v *Vault) GetRemoteObjectState(ctx context.Context, objectID string) (RemoteObjectState, bool, error) {
	if v == nil || v.index == nil {
		return RemoteObjectState{}, false, errors.New("vault: missing index")
	}
	sha, err := NormalizeObjectSHA256(objectID)
	if err != nil {
		return RemoteObjectState{}, false, err
	}
	return v.index.GetRemoteObject(ctx, sha)
}

// ListRemoteObjectStates returns all deferred remote-only object records sorted by SHA-256.
func (v *Vault) ListRemoteObjectStates(ctx context.Context) ([]RemoteObjectState, error) {
	if v == nil || v.index == nil {
		return nil, errors.New("vault: missing index")
	}
	return v.index.ListRemoteObjects(ctx)
}

// ClearRemoteObjectState removes deferred remote-only state after the object has
// been downloaded locally (or is no longer referenced remotely).
func (v *Vault) ClearRemoteObjectState(ctx context.Context, objectID string) error {
	if v == nil || v.index == nil {
		return errors.New("vault: missing index")
	}
	sha, err := NormalizeObjectSHA256(objectID)
	if err != nil {
		return err
	}
	return v.index.DeleteRemoteObject(ctx, sha)
}

// HasLocalObject reports whether objectID is already physically present locally.
func (v *Vault) HasLocalObject(ctx context.Context, objectID string) bool {
	if v == nil {
		return false
	}
	_, err := v.GetObjectRecord(ctx, objectID)
	return err == nil
}

func (s *IndexDB) UpsertRemoteObject(ctx context.Context, state RemoteObjectState) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO remote_objects (sha256, extension, media_type, byte_size, remote_path, last_modified, recorded_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(sha256) DO UPDATE SET
	extension = excluded.extension,
	media_type = excluded.media_type,
	byte_size = excluded.byte_size,
	remote_path = excluded.remote_path,
	last_modified = excluded.last_modified,
	recorded_at = excluded.recorded_at
`, state.SHA256, state.Extension, state.MediaType, state.ByteSize, state.RemotePath,
		formatOptionalTime(state.LastModified), state.RecordedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("vault: upsert remote object %q: %w", state.SHA256, err)
	}
	return nil
}

func (s *IndexDB) GetRemoteObject(ctx context.Context, sha string) (RemoteObjectState, bool, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT sha256, extension, media_type, byte_size, remote_path, last_modified, recorded_at
FROM remote_objects WHERE sha256 = ?`, sha)
	var (
		state      RemoteObjectState
		lastMod    string
		recordedAt string
	)
	err := row.Scan(&state.SHA256, &state.Extension, &state.MediaType, &state.ByteSize, &state.RemotePath, &lastMod, &recordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteObjectState{}, false, nil
	}
	if err != nil {
		return RemoteObjectState{}, false, fmt.Errorf("vault: get remote object %q: %w", sha, err)
	}
	if parsed, perr := time.Parse(time.RFC3339Nano, recordedAt); perr == nil {
		state.RecordedAt = parsed
	}
	if parsed, perr := time.Parse(time.RFC3339Nano, lastMod); perr == nil {
		state.LastModified = parsed
	}
	return state, true, nil
}

func (s *IndexDB) ListRemoteObjects(ctx context.Context) ([]RemoteObjectState, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT sha256, extension, media_type, byte_size, remote_path, last_modified, recorded_at
FROM remote_objects ORDER BY sha256`)
	if err != nil {
		return nil, fmt.Errorf("vault: list remote objects: %w", err)
	}
	defer rows.Close()
	var out []RemoteObjectState
	for rows.Next() {
		var (
			state      RemoteObjectState
			lastMod    string
			recordedAt string
		)
		if err := rows.Scan(&state.SHA256, &state.Extension, &state.MediaType, &state.ByteSize, &state.RemotePath, &lastMod, &recordedAt); err != nil {
			return nil, fmt.Errorf("vault: scan remote object: %w", err)
		}
		if parsed, perr := time.Parse(time.RFC3339Nano, recordedAt); perr == nil {
			state.RecordedAt = parsed
		}
		if parsed, perr := time.Parse(time.RFC3339Nano, lastMod); perr == nil {
			state.LastModified = parsed
		}
		out = append(out, state)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate remote objects: %w", err)
	}
	return out, nil
}

func (s *IndexDB) DeleteRemoteObject(ctx context.Context, sha string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM remote_objects WHERE sha256 = ?`, sha); err != nil {
		return fmt.Errorf("vault: delete remote object %q: %w", sha, err)
	}
	return nil
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
