package sitepublish

import (
	"encoding/json"
	"testing"
)

func TestBuiltinThemes_EightThemesWithAll35Tokens(t *testing.T) {
	themes := BuiltinThemes()
	if len(themes) != 8 {
		t.Fatalf("len(BuiltinThemes()) = %d, want 8", len(themes))
	}
	wantIDs := []string{
		"obsidian-light",
		"obsidian-dark",
		"sepia-paper",
		"catppuccin-latte",
		"nord-dark",
		"catppuccin-mocha",
		"github-light",
		"github-dark",
	}
	for i, wantID := range wantIDs {
		th := themes[i]
		if th.ID != wantID {
			t.Errorf("themes[%d].ID = %q, want %q", i, th.ID, wantID)
		}
		if !th.Builtin {
			t.Errorf("theme %q Builtin = false, want true", th.ID)
		}
		if th.Mode != "light" && th.Mode != "dark" {
			t.Errorf("theme %q invalid mode %q", th.ID, th.Mode)
		}
		raw, err := json.Marshal(th.Tokens)
		if err != nil {
			t.Fatalf("marshal tokens for %q: %v", th.ID, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal tokens for %q: %v", th.ID, err)
		}
		if len(m) != 35 {
			t.Errorf("theme %q token count = %d, want 35", th.ID, len(m))
		}
		for k, v := range m {
			if v == "" {
				t.Errorf("theme %q token %q is empty", th.ID, k)
			}
		}
	}
}

func TestResolveThemePair_CustomResolverAndCompletion(t *testing.T) {
	custom := ThemeDefinition{
		ID:   "my-custom-light",
		Name: "My Light",
		Mode: "light",
		Tokens: ThemeTokens{
			Background: "#fafafa",
			Accent:     "#ff5500",
		},
	}
	pair := ResolveThemePair("dark", "my-custom-light", "nonexistent-dark", func(id string) (ThemeDefinition, bool) {
		if id == "my-custom-light" {
			return custom, true
		}
		return ThemeDefinition{}, false
	})
	if pair.Mode != "dark" {
		t.Fatalf("pair.Mode = %q, want dark", pair.Mode)
	}
	if pair.Light.ID != "my-custom-light" || pair.Light.Tokens.Background != "#fafafa" || pair.Light.Tokens.Accent != "#ff5500" {
		t.Fatalf("unexpected resolved light theme: %+v", pair.Light)
	}
	// Missing optional tokens must inherit from obsidian-light default.
	if pair.Light.Tokens.CodeBg == "" || pair.Light.Tokens.TokPun == "" {
		t.Fatalf("expected missing tokens to be completed, got CodeBg=%q TokPun=%q", pair.Light.Tokens.CodeBg, pair.Light.Tokens.TokPun)
	}
	// Unknown dark ID falls back to obsidian-dark.
	if pair.Dark.ID != DefaultDarkThemeID {
		t.Fatalf("pair.Dark.ID = %q, want %q", pair.Dark.ID, DefaultDarkThemeID)
	}
}

func TestResolveThemePair_ModeMismatchFallsBack(t *testing.T) {
	// Passing a dark theme ID into light slot should fall back to obsidian-light.
	pair := ResolveThemePair("system", "nord-dark", "github-light", nil)
	if pair.Mode != "system" {
		t.Fatalf("pair.Mode = %q, want system", pair.Mode)
	}
	if pair.Light.ID != DefaultLightThemeID {
		t.Fatalf("pair.Light.ID = %q, want %q", pair.Light.ID, DefaultLightThemeID)
	}
	if pair.Dark.ID != DefaultDarkThemeID {
		t.Fatalf("pair.Dark.ID = %q, want %q", pair.Dark.ID, DefaultDarkThemeID)
	}
}
