// Package llm provides Gota's unified streaming LLM client for
// OpenAI-Compatible endpoints (including local Ollama) and Anthropic Messages,
// plus local provider settings persistence. API keys are never stored here:
// callers keep them in secretstore.Store and only persist SecretRef names.
package llm

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/gota/internal/platform"
)

// ProviderType identifies the wire protocol used by a provider.
type ProviderType string

const (
	// ProviderOpenAICompatible speaks POST /v1/chat/completions with SSE.
	ProviderOpenAICompatible ProviderType = "openai_compatible"
	// ProviderAnthropic speaks the Anthropic Messages API with SSE.
	ProviderAnthropic ProviderType = "anthropic"
)

const (
	// SettingsFilename is the local-only AI settings file name.
	SettingsFilename = "ai-settings.json"
	// DefaultOpenAIBaseURL is used when OpenAI-Compatible base_url is empty.
	DefaultOpenAIBaseURL = "https://api.openai.com/v1"
	// DefaultAnthropicBaseURL is used when Anthropic base_url is empty.
	DefaultAnthropicBaseURL = "https://api.anthropic.com"
	// DefaultAnthropicVersion is sent as anthropic-version.
	DefaultAnthropicVersion = "2023-06-01"
)

// ErrProviderNotFound indicates no configured provider matches the ID.
var ErrProviderNotFound = errors.New("llm: provider not found")

// ProviderConfig is one local provider configuration. It deliberately has no
// API key field: secrets live only in secretstore.Store under SecretRef.
type ProviderConfig struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Type        ProviderType `json:"type"`
	BaseURL     string       `json:"base_url"`
	Model       string       `json:"model"`
	Temperature float64      `json:"temperature"`
	MaxTokens   int          `json:"max_tokens,omitempty"`
	SecretRef   string       `json:"secret_ref"`
}

// Settings is the persisted local AI sidebar configuration.
type Settings struct {
	Version          int              `json:"version"`
	Providers        []ProviderConfig `json:"providers"`
	ActiveProviderID string           `json:"active_provider_id,omitempty"`
	AutoApply        bool             `json:"auto_apply"`
}

// SecretRefForProvider returns the stable SecretStore key for a provider ID.
func SecretRefForProvider(id string) string {
	return "ai:provider:" + strings.TrimSpace(id)
}

// DefaultSettingsPath returns the local (non-synced) settings file path.
func DefaultSettingsPath() (string, error) {
	dir, err := platform.RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, SettingsFilename), nil
}

// NewProviderID generates a new opaque provider identifier.
func NewProviderID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "prov_" + hex.EncodeToString(buf[:])
	}
	return "prov_local"
}

// NormalizeProviderType accepts common aliases and returns the canonical type.
func NormalizeProviderType(raw ProviderType) (ProviderType, bool) {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "openai_compatible", "openai-compatible", "openai", "ollama", "openai-compatible-chat":
		return ProviderOpenAICompatible, true
	case "anthropic", "claude", "anthropic_messages":
		return ProviderAnthropic, true
	default:
		return "", false
	}
}

// NormalizeProviderConfig fills defaults, normalizes aliases and validates a
// provider configuration. It never sets or accepts an API key.
func NormalizeProviderConfig(in ProviderConfig) (ProviderConfig, error) {
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		in.ID = NewProviderID()
	}
	if len(in.ID) > 128 {
		return ProviderConfig{}, errors.New("llm: provider id is too long")
	}
	pt, ok := NormalizeProviderType(in.Type)
	if !ok {
		return ProviderConfig{}, fmt.Errorf("llm: unsupported provider type %q", in.Type)
	}
	in.Type = pt
	in.Name = strings.TrimSpace(in.Name)
	in.Model = strings.TrimSpace(in.Model)
	if in.Model == "" {
		return ProviderConfig{}, errors.New("llm: model is required")
	}
	if in.Name == "" {
		in.Name = in.Model
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.BaseURL == "" {
		if in.Type == ProviderAnthropic {
			in.BaseURL = DefaultAnthropicBaseURL
		} else {
			in.BaseURL = DefaultOpenAIBaseURL
		}
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ProviderConfig{}, fmt.Errorf("llm: base_url must be an http(s) URL: %q", in.BaseURL)
	}
	if in.Temperature < 0 || in.Temperature > 2 {
		return ProviderConfig{}, fmt.Errorf("llm: temperature must be between 0 and 2, got %v", in.Temperature)
	}
	if in.MaxTokens < 0 {
		return ProviderConfig{}, fmt.Errorf("llm: max_tokens must not be negative, got %d", in.MaxTokens)
	}
	in.SecretRef = strings.TrimSpace(in.SecretRef)
	if in.SecretRef == "" {
		in.SecretRef = SecretRefForProvider(in.ID)
	}
	if strings.Contains(in.SecretRef, "\n") || strings.Contains(in.SecretRef, "\r") {
		return ProviderConfig{}, errors.New("llm: invalid secret_ref")
	}
	return in, nil
}

// SettingsStore persists JSON settings atomically with 0600 permissions.
type SettingsStore struct {
	path string
}

// NewSettingsStore creates a settings store at path.
func NewSettingsStore(path string) *SettingsStore {
	return &SettingsStore{path: strings.TrimSpace(path)}
}

// Path returns the settings file path.
func (s *SettingsStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load reads settings from disk. A missing file returns default empty settings.
func (s *SettingsStore) Load() (Settings, error) {
	if s == nil || s.path == "" {
		return defaultSettings(), nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultSettings(), nil
		}
		return Settings{}, fmt.Errorf("llm: read settings: %w", err)
	}
	var out Settings
	if err := json.Unmarshal(raw, &out); err != nil {
		return Settings{}, fmt.Errorf("llm: parse settings: %w", err)
	}
	if out.Version <= 0 {
		out.Version = 1
	}
	if out.Providers == nil {
		out.Providers = []ProviderConfig{}
	}
	for i := range out.Providers {
		normalized, nerr := NormalizeProviderConfig(out.Providers[i])
		if nerr != nil {
			return Settings{}, fmt.Errorf("llm: invalid provider %q in settings: %w", out.Providers[i].ID, nerr)
		}
		out.Providers[i] = normalized
	}
	return out, nil
}

// Save atomically writes settings JSON (mode 0600).
func (s *SettingsStore) Save(settings Settings) error {
	if s == nil || s.path == "" {
		return errors.New("llm: settings path is empty")
	}
	if settings.Version <= 0 {
		settings.Version = 1
	}
	if settings.Providers == nil {
		settings.Providers = []ProviderConfig{}
	}
	normalized := make([]ProviderConfig, 0, len(settings.Providers))
	for _, p := range settings.Providers {
		np, err := NormalizeProviderConfig(p)
		if err != nil {
			return err
		}
		normalized = append(normalized, np)
	}
	settings.Providers = normalized
	raw, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("llm: encode settings: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("llm: create settings dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ai-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("llm: create temp settings: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("llm: chmod settings: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("llm: write settings: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("llm: sync settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("llm: close settings: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		cleanup()
		return fmt.Errorf("llm: install settings: %w", err)
	}
	return nil
}

func defaultSettings() Settings {
	return Settings{Version: 1, Providers: []ProviderConfig{}}
}
