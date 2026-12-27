package llm_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/llm"
)

func TestSettingsStorePersistsProvidersAndSelectionWithoutSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ai-settings.json")
	store := llm.NewSettingsStore(path)

	openaiCfg, err := llm.NormalizeProviderConfig(llm.ProviderConfig{
		ID:          "p-openai",
		Name:        "Local Ollama",
		Type:        llm.ProviderOpenAICompatible,
		BaseURL:     "http://127.0.0.1:11434/v1",
		Model:       "qwen2.5",
		Temperature: 0.2,
		MaxTokens:   1024,
	})
	if err != nil {
		t.Fatalf("NormalizeProviderConfig(openai): %v", err)
	}
	if openaiCfg.SecretRef != llm.SecretRefForProvider("p-openai") {
		t.Fatalf("SecretRef = %q, want %q", openaiCfg.SecretRef, llm.SecretRefForProvider("p-openai"))
	}
	anthropicCfg, err := llm.NormalizeProviderConfig(llm.ProviderConfig{
		ID:      "p-anthropic",
		Name:    "Claude",
		Type:    llm.ProviderAnthropic,
		Model:   "claude-sonnet-4-5",
		BaseURL: "",
	})
	if err != nil {
		t.Fatalf("NormalizeProviderConfig(anthropic): %v", err)
	}
	if anthropicCfg.BaseURL != "https://api.anthropic.com" {
		t.Fatalf("anthropic default BaseURL = %q", anthropicCfg.BaseURL)
	}

	want := llm.Settings{
		Version:          1,
		ActiveProviderID: "p-openai",
		AutoApply:        true,
		Providers:        []llm.ProviderConfig{openaiCfg, anthropicCfg},
	}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "api_key") || strings.Contains(string(raw), "sk-") {
		t.Fatalf("settings file must not contain API keys: %s", raw)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("settings file mode = %o, want no group/other permissions", info.Mode().Perm())
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Version != 1 || got.ActiveProviderID != "p-openai" || !got.AutoApply || len(got.Providers) != 2 {
		t.Fatalf("loaded settings = %+v", got)
	}
	if got.Providers[0].ID != "p-openai" || got.Providers[0].Temperature != 0.2 ||
		got.Providers[0].Model != "qwen2.5" || got.Providers[0].SecretRef != openaiCfg.SecretRef {
		t.Fatalf("loaded provider 0 = %+v", got.Providers[0])
	}
	if got.Providers[1].Type != llm.ProviderAnthropic || got.Providers[1].BaseURL != "https://api.anthropic.com" {
		t.Fatalf("loaded provider 1 = %+v", got.Providers[1])
	}
}

func TestNormalizeProviderConfigValidationAndAliases(t *testing.T) {
	cfg, err := llm.NormalizeProviderConfig(llm.ProviderConfig{
		ID:    "",
		Type:  "openai",
		Model: "gpt-test",
	})
	if err != nil {
		t.Fatalf("alias normalization: %v", err)
	}
	if cfg.Type != llm.ProviderOpenAICompatible || !strings.HasPrefix(cfg.ID, "prov_") {
		t.Fatalf("normalized = %+v", cfg)
	}
	if cfg.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("default openai BaseURL = %q", cfg.BaseURL)
	}
	if cfg.SecretRef != llm.SecretRefForProvider(cfg.ID) {
		t.Fatalf("SecretRef = %q", cfg.SecretRef)
	}

	badCases := []llm.ProviderConfig{
		{ID: "x", Type: "unknown", Model: "m"},
		{ID: "x", Type: llm.ProviderOpenAICompatible, Model: ""},
		{ID: "x", Type: llm.ProviderAnthropic, Model: "m", BaseURL: "ftp://example.com"},
		{ID: "x", Type: llm.ProviderAnthropic, Model: "m", Temperature: 5},
		{ID: "x", Type: llm.ProviderAnthropic, Model: "m", MaxTokens: -1},
	}
	for i, in := range badCases {
		if _, err := llm.NormalizeProviderConfig(in); err == nil {
			t.Fatalf("case %d (%+v): expected validation error", i, in)
		}
	}
}
