package sitepublish

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/gota/internal/vault"
)

const (
	// DefaultLocale is the default UI language for published sites.
	DefaultLocale = "zh"
	// DefaultThemeMode is the default color mode for published sites.
	DefaultThemeMode = "system"
	// DefaultLightThemeID is the default light theme ID.
	DefaultLightThemeID = "obsidian-light"
	// DefaultDarkThemeID is the default dark theme ID.
	DefaultDarkThemeID = "obsidian-dark"
)

// PublishConfig describes static site publish settings stored at
// <VaultRoot>/.vault/publish_config.json.
type PublishConfig struct {
	Title                 string   `json:"title"`
	Subtitle              string   `json:"subtitle"`
	Locale                string   `json:"locale"`
	ThemeMode             string   `json:"theme_mode"`
	LightThemeID          string   `json:"light_theme_id"`
	DarkThemeID           string   `json:"dark_theme_id"`
	RootNodeID            string   `json:"root_node_id"`
	HomeNodeID            string   `json:"home_node_id"`
	ExcludeTags           []string `json:"exclude_tags"`
	IncludePDFAnnotations bool     `json:"include_pdf_annotations"`
	OutputDir             string   `json:"output_dir"`
}

// PublishConfigPatch represents a partial config override layer where nil
// fields leave the underlying value untouched and non-nil fields (including
// empty strings, empty slices, or false) override explicitly.
type PublishConfigPatch struct {
	Title                 *string   `json:"title,omitempty"`
	Subtitle              *string   `json:"subtitle,omitempty"`
	Locale                *string   `json:"locale,omitempty"`
	ThemeMode             *string   `json:"theme_mode,omitempty"`
	LightThemeID          *string   `json:"light_theme_id,omitempty"`
	DarkThemeID           *string   `json:"dark_theme_id,omitempty"`
	RootNodeID            *string   `json:"root_node_id,omitempty"`
	HomeNodeID            *string   `json:"home_node_id,omitempty"`
	ExcludeTags           *[]string `json:"exclude_tags,omitempty"`
	IncludePDFAnnotations *bool     `json:"include_pdf_annotations,omitempty"`
	OutputDir             *string   `json:"output_dir,omitempty"`
}

// DefaultPublishConfig returns the default static site publish configuration.
func DefaultPublishConfig() PublishConfig {
	return PublishConfig{
		Locale:                DefaultLocale,
		ThemeMode:             DefaultThemeMode,
		LightThemeID:          DefaultLightThemeID,
		DarkThemeID:           DefaultDarkThemeID,
		ExcludeTags:           []string{"private", "draft"},
		IncludePDFAnnotations: true,
	}
}

// PublishConfigPath returns <vaultRoot>/.vault/publish_config.json.
func PublishConfigPath(vaultRoot string) string {
	return filepath.Join(strings.TrimSpace(vaultRoot), vault.RuntimeDirName, PublishConfigFilename)
}

// Normalize trims whitespace, applies defaults for empty enum/theme fields, and
// canonicalizes exclude_tags to lower-case deduplicated non-nil slices.
func (c *PublishConfig) Normalize() {
	c.Title = strings.TrimSpace(c.Title)
	c.Subtitle = strings.TrimSpace(c.Subtitle)
	c.Locale = strings.ToLower(strings.TrimSpace(c.Locale))
	if c.Locale == "" {
		c.Locale = DefaultLocale
	}
	c.ThemeMode = strings.ToLower(strings.TrimSpace(c.ThemeMode))
	if c.ThemeMode == "" {
		c.ThemeMode = DefaultThemeMode
	}
	c.LightThemeID = strings.TrimSpace(c.LightThemeID)
	if c.LightThemeID == "" {
		c.LightThemeID = DefaultLightThemeID
	}
	c.DarkThemeID = strings.TrimSpace(c.DarkThemeID)
	if c.DarkThemeID == "" {
		c.DarkThemeID = DefaultDarkThemeID
	}
	c.RootNodeID = strings.TrimSpace(c.RootNodeID)
	c.HomeNodeID = strings.TrimSpace(c.HomeNodeID)
	c.OutputDir = strings.TrimSpace(c.OutputDir)
	c.ExcludeTags = normalizeTagList(c.ExcludeTags)
}

// Validate checks that enum fields and optional node IDs are valid.
func (c PublishConfig) Validate() error {
	switch c.Locale {
	case "zh", "en":
	default:
		return fmt.Errorf("sitepublish: invalid locale %q (want \"zh\" or \"en\")", c.Locale)
	}
	switch c.ThemeMode {
	case "system", "light", "dark":
	default:
		return fmt.Errorf("sitepublish: invalid theme_mode %q (want \"system\", \"light\", or \"dark\")", c.ThemeMode)
	}
	if err := validateOptionalNodeID("root_node_id", c.RootNodeID); err != nil {
		return err
	}
	if err := validateOptionalNodeID("home_node_id", c.HomeNodeID); err != nil {
		return err
	}
	return nil
}

// MergeConfig applies override patches on top of base in order, then normalizes.
func MergeConfig(base PublishConfig, overrides ...PublishConfigPatch) PublishConfig {
	out := base
	if base.ExcludeTags != nil {
		out.ExcludeTags = append([]string(nil), base.ExcludeTags...)
	}
	for _, p := range overrides {
		if p.Title != nil {
			out.Title = *p.Title
		}
		if p.Subtitle != nil {
			out.Subtitle = *p.Subtitle
		}
		if p.Locale != nil {
			out.Locale = *p.Locale
		}
		if p.ThemeMode != nil {
			out.ThemeMode = *p.ThemeMode
		}
		if p.LightThemeID != nil {
			out.LightThemeID = *p.LightThemeID
		}
		if p.DarkThemeID != nil {
			out.DarkThemeID = *p.DarkThemeID
		}
		if p.RootNodeID != nil {
			out.RootNodeID = *p.RootNodeID
		}
		if p.HomeNodeID != nil {
			out.HomeNodeID = *p.HomeNodeID
		}
		if p.ExcludeTags != nil {
			out.ExcludeTags = append([]string(nil), (*p.ExcludeTags)...)
		}
		if p.IncludePDFAnnotations != nil {
			out.IncludePDFAnnotations = *p.IncludePDFAnnotations
		}
		if p.OutputDir != nil {
			out.OutputDir = *p.OutputDir
		}
	}
	out.Normalize()
	return out
}

// LoadConfigPatch reads a JSON config file into a PublishConfigPatch.
// Returns (zero, false, nil) if the file does not exist.
func LoadConfigPatch(path string) (PublishConfigPatch, bool, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return PublishConfigPatch{}, false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PublishConfigPatch{}, false, nil
		}
		return PublishConfigPatch{}, false, fmt.Errorf("sitepublish: read config %q: %w", path, err)
	}
	var patch PublishConfigPatch
	if err := json.Unmarshal(raw, &patch); err != nil {
		return PublishConfigPatch{}, false, fmt.Errorf("sitepublish: parse config %q: %w", path, err)
	}
	return patch, true, nil
}

// LoadPublishConfig reads <vaultRoot>/.vault/publish_config.json merged on top
// of defaults. A missing file returns DefaultPublishConfig().
func LoadPublishConfig(vaultRoot string) (PublishConfig, error) {
	patch, found, err := LoadConfigPatch(PublishConfigPath(vaultRoot))
	if err != nil {
		return PublishConfig{}, err
	}
	if !found {
		return DefaultPublishConfig(), nil
	}
	return MergeConfig(DefaultPublishConfig(), patch), nil
}

// ResolvePublishConfig resolves the effective configuration using precedence:
// CLI overrides > explicitConfigPath > <vaultRoot>/.vault/publish_config.json > defaults.
func ResolvePublishConfig(vaultRoot, explicitConfigPath string, cliOverrides PublishConfigPatch) (PublishConfig, error) {
	var patches []PublishConfigPatch

	if strings.TrimSpace(vaultRoot) != "" {
		vaultPatch, found, err := LoadConfigPatch(PublishConfigPath(vaultRoot))
		if err != nil {
			return PublishConfig{}, err
		}
		if found {
			patches = append(patches, vaultPatch)
		}
	}

	if explicit := strings.TrimSpace(explicitConfigPath); explicit != "" {
		filePatch, found, err := LoadConfigPatch(explicit)
		if err != nil {
			return PublishConfig{}, err
		}
		if !found {
			return PublishConfig{}, fmt.Errorf("sitepublish: config file %q does not exist", explicit)
		}
		patches = append(patches, filePatch)
	}

	patches = append(patches, cliOverrides)
	cfg := MergeConfig(DefaultPublishConfig(), patches...)
	if err := cfg.Validate(); err != nil {
		return PublishConfig{}, err
	}
	return cfg, nil
}

// SavePublishConfig atomically writes cfg to <vaultRoot>/.vault/publish_config.json.
func SavePublishConfig(vaultRoot string, cfg PublishConfig) error {
	vaultRoot = strings.TrimSpace(vaultRoot)
	if vaultRoot == "" {
		return errors.New("sitepublish: empty vault root")
	}
	return SavePublishConfigTo(PublishConfigPath(vaultRoot), cfg)
}

// SavePublishConfigTo normalizes, validates, and atomically writes cfg to path.
func SavePublishConfigTo(path string, cfg PublishConfig) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("sitepublish: empty config path")
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("sitepublish: encode config: %w", err)
	}
	raw = append(raw, '\n')
	return writeFileAtomic(path, ".publish-config-*.tmp", raw, 0o700, 0o600)
}

func normalizeTagList(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, t := range tags {
		n := strings.ToLower(strings.TrimSpace(t))
		if n == "" {
			continue
		}
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

func validateOptionalNodeID(field, id string) error {
	if id == "" {
		return nil
	}
	if id == "." || id == ".." || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) || strings.ContainsAny(id, " \t\r\n") {
		return fmt.Errorf("sitepublish: invalid %s %q", field, id)
	}
	return nil
}

func writeFileAtomic(path, tmpPattern string, data []byte, dirPerm, filePerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("sitepublish: create dir %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, tmpPattern)
	if err != nil {
		return fmt.Errorf("sitepublish: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(filePerm); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sitepublish: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sitepublish: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sitepublish: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("sitepublish: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("sitepublish: replace file %q: %w", path, err)
	}
	return nil
}
