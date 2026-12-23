package websync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
)

const (
	// SyncConfigFilename is the local-only WebDAV binding config under .vault/.
	SyncConfigFilename = "sync_config.json"
	// DefaultDebounceDelay is the 4s local-save push debounce (spec 3~5s).
	DefaultDebounceDelay = 4 * time.Second
	// DefaultPollInterval is the 60s background pull ticker.
	DefaultPollInterval = 60 * time.Second
	// DefaultLazyObjectThreshold is the default Lazy Object Fetch threshold (5 MiB).
	// Non-inline objects at or below it hot-pull with the node; larger objects
	// stay remote-only until opened on demand or SyncAllOffline is enabled.
	DefaultLazyObjectThreshold int64 = 5 << 20
)

// Config is persisted locally under .vault/sync_config.json. It intentionally
// never contains a password: secrets live only in SecretStore.
type Config struct {
	VaultID            string `json:"vault_id"`
	RemoteURL          string `json:"remote_url"`
	Username           string `json:"username,omitempty"`
	SecretRef          string `json:"secret_ref,omitempty"`
	Bound              bool   `json:"bound,omitempty"`
	DebounceMillis     int    `json:"debounce_millis,omitempty"`
	PollIntervalMillis int    `json:"poll_interval_millis,omitempty"`
	// LazyObjectThresholdBytes is the Lazy Object Fetch hot-pull threshold in bytes
	// (0 means use DefaultLazyObjectThreshold).
	LazyObjectThresholdBytes int64 `json:"lazy_object_threshold_bytes,omitempty"`
	// SyncAllOffline mirrors the "sync all offline copies" settings toggle.
	SyncAllOffline bool      `json:"sync_all_offline,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// WebDAVSettings is the user-facing settings input. Password is stored via
// SecretStore and never serialized.
type WebDAVSettings struct {
	RemoteURL       string `json:"remote_url"`
	Username        string `json:"username,omitempty"`
	Password        string `json:"-"`
	DebounceSeconds int    `json:"-"`
	PollSeconds     int    `json:"-"`
}

// WebDAVSecretRef derives the stable SecretStore key for a vault/username pair.
func WebDAVSecretRef(vaultID, username string) string {
	return "webdav:" + strings.TrimSpace(vaultID) + ":" + strings.TrimSpace(username)
}

// ConfigStore reads and persists Config under the vault runtime dir.
type ConfigStore struct {
	path string
}

// NewConfigStore creates a config store rooted at the given config file path.
func NewConfigStore(path string) *ConfigStore {
	return &ConfigStore{path: path}
}

// DefaultConfigPath returns <vault runtime>/sync_config.json.
func DefaultConfigPath(v *vault.Vault) string {
	return filepath.Join(v.RuntimeDir(), SyncConfigFilename)
}

// Load returns the persisted config, or (zero, false, nil) when absent.
func (s *ConfigStore) Load() (Config, bool, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, false, nil
		}
		return Config{}, false, fmt.Errorf("websync: read config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, false, fmt.Errorf("websync: parse config: %w", err)
	}
	return cfg, true, nil
}

// Save atomically writes config JSON under the runtime directory.
func (s *ConfigStore) Save(cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("websync: create config dir: %w", err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("websync: encode config: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "sync-config-*.tmp")
	if err != nil {
		return fmt.Errorf("websync: temp config: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ValidateRemoteURL checks a WebDAV base URL.
func ValidateRemoteURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("websync: remote URL is empty")
	}
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		return "", fmt.Errorf("websync: remote URL must be http(s): %q", trimmed)
	}
	return strings.TrimRight(trimmed, "/"), nil
}

// ValidateWebDAVSettings normalizes and validates settings input.
func ValidateWebDAVSettings(in WebDAVSettings) (WebDAVSettings, error) {
	u, err := ValidateRemoteURL(in.RemoteURL)
	if err != nil {
		return WebDAVSettings{}, err
	}
	in.RemoteURL = u
	in.Username = strings.TrimSpace(in.Username)
	if in.DebounceSeconds < 0 || in.PollSeconds < 0 {
		return WebDAVSettings{}, errors.New("websync: negative debounce/poll interval")
	}
	return in, nil
}

// Configure stores the password in SecretStore and persists the non-secret config.
func (e *Engine) Configure(ctx context.Context, in WebDAVSettings) (Config, error) {
	if e == nil || e.vault == nil {
		return Config{}, errors.New("websync: engine missing vault")
	}
	normalized, err := ValidateWebDAVSettings(in)
	if err != nil {
		return Config{}, err
	}
	secretRef := WebDAVSecretRef(e.vault.Meta().VaultID, normalized.Username)
	if e.secretStore == nil {
		return Config{}, errors.New("websync: no secret store configured")
	}
	if normalized.Password != "" {
		if err := e.secretStore.Set(ctx, secretRef, normalized.Password); err != nil {
			return Config{}, fmt.Errorf("websync: store password: %w", err)
		}
	}
	e.mu.Lock()
	lazyThreshold := e.lazyThreshold
	syncAllOffline := e.syncAllOffline
	e.mu.Unlock()
	cfg := Config{
		VaultID:                 e.vault.Meta().VaultID,
		RemoteURL:               normalized.RemoteURL,
		Username:                normalized.Username,
		SecretRef:               secretRef,
		DebounceMillis:          int(e.debounceDelay / time.Millisecond),
		PollIntervalMillis:      int(e.pollInterval / time.Millisecond),
		LazyObjectThresholdBytes: lazyThreshold,
		SyncAllOffline:          syncAllOffline,
		UpdatedAt:               e.clock.Now().UTC(),
	}
	if existing, ok, _ := e.configStore.Load(); ok && existing.RemoteURL == cfg.RemoteURL && existing.Username == cfg.Username && existing.VaultID == cfg.VaultID {
		cfg.Bound = existing.Bound
	}
	if normalized.DebounceSeconds > 0 {
		cfg.DebounceMillis = normalized.DebounceSeconds * 1000
	}
	if normalized.PollSeconds > 0 {
		cfg.PollIntervalMillis = normalized.PollSeconds * 1000
	}
	if err := e.configStore.Save(cfg); err != nil {
		return Config{}, err
	}
	e.mu.Lock()
	e.config = cfg
	e.hasConfig = true
	e.client = nil
	e.objectsEnsured = map[string]bool{}
	e.remoteObjectDirs = map[string]map[string]remoteObjectEntry{}
	e.mu.Unlock()
	e.updateStatus(func(s *Status) {
		s.Configured = true
		s.RemoteURL = cfg.RemoteURL
		s.Bound = cfg.Bound
		if s.State == "" || s.State == "unconfigured" {
			s.State = "idle"
		}
	})
	return cfg, nil
}

// Config returns the currently loaded config.
func (e *Engine) Config() (Config, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.config, e.hasConfig
}

// LazyObjectThreshold returns the active Lazy Object Fetch threshold in bytes.
func (e *Engine) LazyObjectThreshold() int64 {
	if e == nil {
		return DefaultLazyObjectThreshold
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lazyThreshold <= 0 {
		return DefaultLazyObjectThreshold
	}
	return e.lazyThreshold
}

// SetLazyObjectThreshold updates the Lazy Object Fetch threshold in bytes and
// persists it in the local sync config.
func (e *Engine) SetLazyObjectThreshold(ctx context.Context, bytes int64) error {
	_ = ctx
	if e == nil {
		return errors.New("websync: nil engine")
	}
	if bytes <= 0 {
		return errors.New("websync: lazy object threshold must be positive")
	}
	e.mu.Lock()
	e.lazyThreshold = bytes
	cfg := e.config
	if !e.hasConfig && e.vault != nil {
		cfg.VaultID = e.vault.Meta().VaultID
	}
	cfg.LazyObjectThresholdBytes = bytes
	cfg.SyncAllOffline = e.syncAllOffline
	cfg.UpdatedAt = e.clock.Now().UTC()
	if e.hasConfig {
		e.config = cfg
	}
	e.mu.Unlock()
	if err := e.configStore.Save(cfg); err != nil {
		return err
	}
	return nil
}

// SyncAllOffline reports whether the "sync all offline copies" toggle is on.
func (e *Engine) SyncAllOffline() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.syncAllOffline
}

// SetSyncAllOffline persists the "sync all offline copies" settings toggle.
// When enabled, the next sync pulls large objects too instead of deferring them.
func (e *Engine) SetSyncAllOffline(ctx context.Context, enabled bool) error {
	_ = ctx
	if e == nil {
		return errors.New("websync: nil engine")
	}
	e.mu.Lock()
	e.syncAllOffline = enabled
	cfg := e.config
	if !e.hasConfig && e.vault != nil {
		cfg.VaultID = e.vault.Meta().VaultID
	}
	cfg.SyncAllOffline = enabled
	cfg.LazyObjectThresholdBytes = e.lazyThreshold
	cfg.UpdatedAt = e.clock.Now().UTC()
	if e.hasConfig {
		e.config = cfg
	}
	e.mu.Unlock()
	if err := e.configStore.Save(cfg); err != nil {
		return err
	}
	return nil
}

// Password resolves the configured WebDAV password from SecretStore.
func (e *Engine) Password(ctx context.Context) (string, error) {
	cfg, ok := e.Config()
	if !ok || cfg.SecretRef == "" || e.secretStore == nil {
		return "", nil
	}
	val, found, err := e.secretStore.Get(ctx, cfg.SecretRef)
	if err != nil {
		return "", err
	}
	if !found {
		return "", nil
	}
	return val, nil
}

// MemorySecretStore is a helper alias for tests.
func MemorySecretStore() *secretstore.MemoryStore { return secretstore.NewMemoryStore() }
