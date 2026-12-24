package sitepublish

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadPublishConfigMissingReturnsDefaults(t *testing.T) {
	vaultRoot := t.TempDir()

	cfg, err := LoadPublishConfig(vaultRoot)
	if err != nil {
		t.Fatalf("LoadPublishConfig returned unexpected error: %v", err)
	}
	if cfg.Locale != "zh" {
		t.Fatalf("Locale = %q, want %q", cfg.Locale, "zh")
	}
	if cfg.ThemeMode != "system" {
		t.Fatalf("ThemeMode = %q, want %q", cfg.ThemeMode, "system")
	}
	if cfg.LightThemeID != "obsidian-light" {
		t.Fatalf("LightThemeID = %q, want %q", cfg.LightThemeID, "obsidian-light")
	}
	if cfg.DarkThemeID != "obsidian-dark" {
		t.Fatalf("DarkThemeID = %q, want %q", cfg.DarkThemeID, "obsidian-dark")
	}
	if !cfg.IncludePDFAnnotations {
		t.Fatalf("IncludePDFAnnotations = false, want true")
	}
	wantTags := []string{"private", "draft"}
	if !reflect.DeepEqual(cfg.ExcludeTags, wantTags) {
		t.Fatalf("ExcludeTags = %v, want %v", cfg.ExcludeTags, wantTags)
	}
}

func TestSaveAndLoadPublishConfigAtomicRoundTrip(t *testing.T) {
	vaultRoot := t.TempDir()
	in := PublishConfig{
		Title:                 "  My Knowledge Base  ",
		Subtitle:              "  Notes and specs ",
		Locale:                "EN",
		ThemeMode:             "DARK",
		LightThemeID:          "github-light",
		DarkThemeID:           "nord-dark",
		RootNodeID:            "folder_docs",
		HomeNodeID:            "doc_intro",
		ExcludeTags:           []string{"Private", " DRAFT ", "private", "", "internal"},
		IncludePDFAnnotations: false,
		OutputDir:             "  /tmp/site-out  ",
	}

	if err := SavePublishConfig(vaultRoot, in); err != nil {
		t.Fatalf("SavePublishConfig failed: %v", err)
	}

	configPath := PublishConfigPath(vaultRoot)
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("config file missing at %s: %v", configPath, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config file perm = %o, want 0600", info.Mode().Perm())
	}

	// Verify no leftover temp files in .vault/.
	entries, err := os.ReadDir(filepath.Dir(configPath))
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != PublishConfigFilename {
		t.Fatalf("unexpected entries in .vault dir: %v", entries)
	}

	got, err := LoadPublishConfig(vaultRoot)
	if err != nil {
		t.Fatalf("LoadPublishConfig failed: %v", err)
	}

	want := PublishConfig{
		Title:                 "My Knowledge Base",
		Subtitle:              "Notes and specs",
		Locale:                "en",
		ThemeMode:             "dark",
		LightThemeID:          "github-light",
		DarkThemeID:           "nord-dark",
		RootNodeID:            "folder_docs",
		HomeNodeID:            "doc_intro",
		ExcludeTags:           []string{"private", "draft", "internal"},
		IncludePDFAnnotations: false,
		OutputDir:             "/tmp/site-out",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded config = %+v, want %+v", got, want)
	}

	// Ensure empty ExcludeTags serializes as [] rather than null.
	in.ExcludeTags = nil
	if err := SavePublishConfig(vaultRoot, in); err != nil {
		t.Fatalf("SavePublishConfig (empty tags) failed: %v", err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal raw config failed: %v", err)
	}
	tags, ok := m["exclude_tags"].([]any)
	if !ok || len(tags) != 0 {
		t.Fatalf("exclude_tags JSON = %#v, want empty array []", m["exclude_tags"])
	}
}

func TestResolvePublishConfigPrecedence(t *testing.T) {
	vaultRoot := t.TempDir()

	// Layer 2: vault .vault/publish_config.json
	vaultCfg := PublishConfig{
		Title:                 "Vault Title",
		Subtitle:              "Vault Subtitle",
		Locale:                "en",
		ThemeMode:             "light",
		LightThemeID:          "sepia-paper",
		DarkThemeID:           "nord-dark",
		ExcludeTags:           []string{"secret"},
		IncludePDFAnnotations: true,
		OutputDir:             "/vault-out",
	}
	if err := SavePublishConfig(vaultRoot, vaultCfg); err != nil {
		t.Fatalf("SavePublishConfig failed: %v", err)
	}

	// Layer 3: --config file (explicitly sets include_pdf_annotations=false and empty exclude_tags)
	explicitPath := filepath.Join(t.TempDir(), "custom.json")
	explicitJSON := `{
		"title": "File Title",
		"theme_mode": "dark",
		"exclude_tags": [],
		"include_pdf_annotations": false,
		"root_node_id": "node_root"
	}`
	if err := os.WriteFile(explicitPath, []byte(explicitJSON), 0o600); err != nil {
		t.Fatalf("WriteFile explicit config failed: %v", err)
	}

	// Layer 4: CLI overrides (sets title and empty subtitle explicitly)
	cliTitle := "CLI Title"
	cliSubtitle := ""
	cliOut := "/cli-out"
	cli := PublishConfigPatch{
		Title:     &cliTitle,
		Subtitle:  &cliSubtitle,
		OutputDir: &cliOut,
	}

	got, err := ResolvePublishConfig(vaultRoot, explicitPath, cli)
	if err != nil {
		t.Fatalf("ResolvePublishConfig failed: %v", err)
	}

	want := PublishConfig{
		Title:                 "CLI Title",
		Subtitle:              "",
		Locale:                "en",
		ThemeMode:             "dark",
		LightThemeID:          "sepia-paper",
		DarkThemeID:           "nord-dark",
		RootNodeID:            "node_root",
		HomeNodeID:            "",
		ExcludeTags:           []string{},
		IncludePDFAnnotations: false,
		OutputDir:             "/cli-out",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved config = %+v, want %+v", got, want)
	}
}

func TestResolvePublishConfigExplicitFileMissingReturnsError(t *testing.T) {
	vaultRoot := t.TempDir()
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")

	_, err := ResolvePublishConfig(vaultRoot, missing, PublishConfigPatch{})
	if err == nil {
		t.Fatalf("expected error for missing explicit --config file")
	}
}

func TestPublishConfigValidateErrors(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*PublishConfig)
		wantSub string
	}{
		{
			name:    "invalid locale",
			mutate:  func(c *PublishConfig) { c.Locale = "fr" },
			wantSub: "locale",
		},
		{
			name:    "invalid theme_mode",
			mutate:  func(c *PublishConfig) { c.ThemeMode = "auto" },
			wantSub: "theme_mode",
		},
		{
			name:    "root_node_id traversal",
			mutate:  func(c *PublishConfig) { c.RootNodeID = "../secret" },
			wantSub: "root_node_id",
		},
		{
			name:    "home_node_id slash",
			mutate:  func(c *PublishConfig) { c.HomeNodeID = "a/b" },
			wantSub: "home_node_id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultPublishConfig()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(strings.ToLower(err.Error()), tc.wantSub) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestThemeDefinitionHas35JSONTokens(t *testing.T) {
	var tokens ThemeTokens
	raw, err := json.Marshal(tokens)
	if err != nil {
		t.Fatalf("marshal ThemeTokens failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal ThemeTokens failed: %v", err)
	}
	if len(m) != 35 {
		t.Fatalf("ThemeTokens JSON field count = %d, want 35 (fields: %v)", len(m), m)
	}
}
