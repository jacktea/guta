package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RemoteAssetState records a reference asset that exists on the WebDAV remote
// but was intentionally deferred by Lazy Asset Fetch (> configured threshold)
// and is not yet stored locally. Local state only; never synced.
type RemoteAssetState struct {
	SHA256       string    `json:"sha256"`
	Extension    string    `json:"extension"`
	MediaType    string    `json:"media_type"`
	ByteSize     int64     `json:"byte_size"`
	RemotePath   string    `json:"remote_path"`
	LastModified time.Time `json:"last_modified,omitempty"`
	RecordedAt   time.Time `json:"recorded_at"`
}

// RecordRemoteAssetState upserts deferred remote-only asset metadata.
func (v *Vault) RecordRemoteAssetState(ctx context.Context, state RemoteAssetState) error {
	if v == nil || v.index == nil {
		return errors.New("vault: missing index")
	}
	sha, err := NormalizeAssetSHA256(state.SHA256)
	if err != nil {
		return err
	}
	ext, ok := normalizeAssetExtension(state.Extension)
	if !ok {
		return fmt.Errorf("%w: unsupported asset extension %q", ErrInvalidAsset, state.Extension)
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
	return v.index.UpsertRemoteAsset(ctx, state)
}

// GetRemoteAssetState returns deferred remote-only state for assetID, if any.
func (v *Vault) GetRemoteAssetState(ctx context.Context, assetID string) (RemoteAssetState, bool, error) {
	if v == nil || v.index == nil {
		return RemoteAssetState{}, false, errors.New("vault: missing index")
	}
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return RemoteAssetState{}, false, err
	}
	return v.index.GetRemoteAsset(ctx, sha)
}

// ListRemoteAssetStates returns all deferred remote-only asset records sorted by SHA-256.
func (v *Vault) ListRemoteAssetStates(ctx context.Context) ([]RemoteAssetState, error) {
	if v == nil || v.index == nil {
		return nil, errors.New("vault: missing index")
	}
	return v.index.ListRemoteAssets(ctx)
}

// ClearRemoteAssetState removes deferred remote-only state after the asset has
// been downloaded locally (or is no longer referenced remotely).
func (v *Vault) ClearRemoteAssetState(ctx context.Context, assetID string) error {
	if v == nil || v.index == nil {
		return errors.New("vault: missing index")
	}
	sha, err := NormalizeAssetSHA256(assetID)
	if err != nil {
		return err
	}
	return v.index.DeleteRemoteAsset(ctx, sha)
}

// HasLocalAsset reports whether assetID is already physically present locally.
func (v *Vault) HasLocalAsset(ctx context.Context, assetID string) bool {
	if v == nil {
		return false
	}
	_, err := v.GetAssetRecord(ctx, assetID)
	return err == nil
}

func (s *IndexDB) UpsertRemoteAsset(ctx context.Context, state RemoteAssetState) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO remote_assets (sha256, extension, media_type, byte_size, remote_path, last_modified, recorded_at)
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
		return fmt.Errorf("vault: upsert remote asset %q: %w", state.SHA256, err)
	}
	return nil
}

func (s *IndexDB) GetRemoteAsset(ctx context.Context, sha string) (RemoteAssetState, bool, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT sha256, extension, media_type, byte_size, remote_path, last_modified, recorded_at
FROM remote_assets WHERE sha256 = ?`, sha)
	var (
		state      RemoteAssetState
		lastMod    string
		recordedAt string
	)
	err := row.Scan(&state.SHA256, &state.Extension, &state.MediaType, &state.ByteSize, &state.RemotePath, &lastMod, &recordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteAssetState{}, false, nil
	}
	if err != nil {
		return RemoteAssetState{}, false, fmt.Errorf("vault: get remote asset %q: %w", sha, err)
	}
	if parsed, perr := time.Parse(time.RFC3339Nano, recordedAt); perr == nil {
		state.RecordedAt = parsed
	}
	if parsed, perr := time.Parse(time.RFC3339Nano, lastMod); perr == nil {
		state.LastModified = parsed
	}
	return state, true, nil
}

func (s *IndexDB) ListRemoteAssets(ctx context.Context) ([]RemoteAssetState, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT sha256, extension, media_type, byte_size, remote_path, last_modified, recorded_at
FROM remote_assets ORDER BY sha256`)
	if err != nil {
		return nil, fmt.Errorf("vault: list remote assets: %w", err)
	}
	defer rows.Close()
	var out []RemoteAssetState
	for rows.Next() {
		var (
			state      RemoteAssetState
			lastMod    string
			recordedAt string
		)
		if err := rows.Scan(&state.SHA256, &state.Extension, &state.MediaType, &state.ByteSize, &state.RemotePath, &lastMod, &recordedAt); err != nil {
			return nil, fmt.Errorf("vault: scan remote asset: %w", err)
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
		return nil, fmt.Errorf("vault: iterate remote assets: %w", err)
	}
	return out, nil
}

func (s *IndexDB) DeleteRemoteAsset(ctx context.Context, sha string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM remote_assets WHERE sha256 = ?`, sha); err != nil {
		return fmt.Errorf("vault: delete remote asset %q: %w", sha, err)
	}
	return nil
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
