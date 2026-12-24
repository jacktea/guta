package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Built-in theme identifiers.
const (
	ThemeIDObsidianLight   = "obsidian-light"
	ThemeIDObsidianDark    = "obsidian-dark"
	ThemeIDSepiaPaper      = "sepia-paper"
	ThemeIDCatppuccinLatte = "catppuccin-latte"
	ThemeIDNordDark        = "nord-dark"
	ThemeIDCatppuccinMocha = "catppuccin-mocha"
	ThemeIDGitHubLight     = "github-light"
	ThemeIDGitHubDark      = "github-dark"
)

var (
	themeIDPattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	hexColorPattern   = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	funcColorPattern  = regexp.MustCompile(`^(rgb|rgba|hsl|hsla)\([0-9.,%\s/+-]+\)$`)
	safeColorDisallow = regexp.MustCompile(`[;{}<>\\]|url\(`)
)

// ThemeTokens defines the unified color palette shared by the native MyGo shell
// and every WebView editor/preview component (KDoc, Diff, Markdown, PDF, Drawing).
type ThemeTokens struct {
	// Core shell & surface tokens.
	Background     string `json:"background"`
	Surface        string `json:"surface"`
	SurfaceHover   string `json:"surface_hover"`
	SurfacePressed string `json:"surface_pressed"`
	Border         string `json:"border"`
	BorderStrong   string `json:"border_strong,omitempty"`
	Canvas         string `json:"canvas,omitempty"`
	Text           string `json:"text"`
	TextMuted      string `json:"text_muted"`
	Accent         string `json:"accent"`
	AccentHover    string `json:"accent_hover"`
	AccentPressed  string `json:"accent_pressed"`
	AccentText     string `json:"accent_text"`
	InactiveAccent string `json:"inactive_accent,omitempty"`
	Selection      string `json:"selection,omitempty"`
	Focus          string `json:"focus,omitempty"`
	Danger         string `json:"danger,omitempty"`
	Warning        string `json:"warning,omitempty"`
	Success        string `json:"success,omitempty"`
	Scrollbar      string `json:"scrollbar,omitempty"`

	// Editor, preview, and syntax highlighting tokens (optional in custom JSON;
	// omitted values inherit cleanly from the base light/dark theme).
	Link        string `json:"link,omitempty"`
	QuoteBg     string `json:"quote_bg,omitempty"`
	QuoteBorder string `json:"quote_border,omitempty"`
	CodeBg      string `json:"code_bg,omitempty"`
	CodeBar     string `json:"code_bar,omitempty"`
	CodeBorder  string `json:"code_border,omitempty"`
	CodeText    string `json:"code_text,omitempty"`
	CodeMuted   string `json:"code_muted,omitempty"`
	TokKw       string `json:"tok_kw,omitempty"`
	TokStr      string `json:"tok_str,omitempty"`
	TokNum      string `json:"tok_num,omitempty"`
	TokCom      string `json:"tok_com,omitempty"`
	TokFn       string `json:"tok_fn,omitempty"`
	TokKey      string `json:"tok_key,omitempty"`
	TokPun      string `json:"tok_pun,omitempty"`
}

// ThemeDefinition describes a built-in or user-provided custom theme.
type ThemeDefinition struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	NameZH      string      `json:"name_zh,omitempty"`
	NameEN      string      `json:"name_en,omitempty"`
	Description string      `json:"description,omitempty"`
	Mode        string      `json:"mode"` // "light" or "dark"
	Builtin     bool        `json:"builtin,omitempty"`
	SourcePath  string      `json:"source_path,omitempty"`
	Tokens      ThemeTokens `json:"tokens"`
}

// DisplayName returns the localized label for a theme.
func (t ThemeDefinition) DisplayName(locale string) string {
	if locale == LocaleEN {
		if strings.TrimSpace(t.NameEN) != "" {
			return t.NameEN
		}
	} else {
		if strings.TrimSpace(t.NameZH) != "" {
			return t.NameZH
		}
	}
	if strings.TrimSpace(t.Name) != "" {
		return t.Name
	}
	return t.ID
}

// BuiltinThemes returns the default set of curated light & dark themes.
func BuiltinThemes() []ThemeDefinition {
	return []ThemeDefinition{
		{
			ID:          ThemeIDObsidianLight,
			Name:        "Obsidian Light",
			NameZH:      "经典浅色",
			NameEN:      "Obsidian Light",
			Description: "Clean neutral white canvas with violet accent.",
			Mode:        ThemeModeLight,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#ffffff",
				Surface:        "#f6f6f6",
				SurfaceHover:   "#eaeaea",
				SurfacePressed: "#e0e0e0",
				Border:         "#e4e4e4",
				BorderStrong:   "#c8cdd3",
				Canvas:         "#f1f2f4",
				Text:           "#222222",
				TextMuted:      "#6b7280",
				Accent:         "#7c3aed",
				AccentHover:    "#6d28d9",
				AccentPressed:  "#5b21b6",
				AccentText:     "#ffffff",
				InactiveAccent: "#8b8b8b",
				Selection:      "rgba(124, 58, 237, 0.16)",
				Focus:          "rgba(124, 58, 237, 0.48)",
				Danger:         "#dc2626",
				Warning:        "#d97706",
				Success:        "#16a34a",
				Scrollbar:      "rgba(0, 0, 0, 0.22)",
				Link:           "#6d28d9",
				QuoteBg:        "#f8f7fc",
				QuoteBorder:    "#a78bfa",
				CodeBg:         "#f6f8fa",
				CodeBar:        "#eef1f4",
				CodeBorder:     "#d0d7de",
				CodeText:       "#1f2328",
				CodeMuted:      "#59636e",
				TokKw:          "#cf222e",
				TokStr:         "#0a3069",
				TokNum:         "#0550ae",
				TokCom:         "#6e7781",
				TokFn:          "#6d28d9",
				TokKey:         "#116329",
				TokPun:         "#24292f",
			},
		},
		{
			ID:          ThemeIDObsidianDark,
			Name:        "Obsidian Dark",
			NameZH:      "经典深色",
			NameEN:      "Obsidian Dark",
			Description: "Balanced charcoal dark theme with violet accent.",
			Mode:        ThemeModeDark,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#1e1e1e",
				Surface:        "#262626",
				SurfaceHover:   "#303030",
				SurfacePressed: "#383838",
				Border:         "#363636",
				BorderStrong:   "#4a4a50",
				Canvas:         "#18181a",
				Text:           "#dadada",
				TextMuted:      "#999999",
				Accent:         "#8b5cf6",
				AccentHover:    "#a78bfa",
				AccentPressed:  "#7c3aed",
				AccentText:     "#ffffff",
				InactiveAccent: "#6e6e6e",
				Selection:      "rgba(139, 92, 246, 0.28)",
				Focus:          "rgba(139, 92, 246, 0.55)",
				Danger:         "#ef4444",
				Warning:        "#f59e0b",
				Success:        "#22c55e",
				Scrollbar:      "rgba(255, 255, 255, 0.22)",
				Link:           "#a78bfa",
				QuoteBg:        "rgba(139, 92, 246, 0.10)",
				QuoteBorder:    "#8b5cf6",
				CodeBg:         "#161b22",
				CodeBar:        "#1f242c",
				CodeBorder:     "#30363d",
				CodeText:       "#e6edf3",
				CodeMuted:      "#8b949e",
				TokKw:          "#ff7b72",
				TokStr:         "#a5d6ff",
				TokNum:         "#79c0ff",
				TokCom:         "#8b949e",
				TokFn:          "#d2a8ff",
				TokKey:         "#7ee787",
				TokPun:         "#c9d1d9",
			},
		},
		{
			ID:          ThemeIDSepiaPaper,
			Name:        "Sepia Paper",
			NameZH:      "暖纸阅读",
			NameEN:      "Sepia Paper",
			Description: "Warm parchment tones crafted for long reading sessions.",
			Mode:        ThemeModeLight,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#fbf5e9",
				Surface:        "#f3ead8",
				SurfaceHover:   "#e8dcc4",
				SurfacePressed: "#ded0b3",
				Border:         "#d8ccb2",
				BorderStrong:   "#c2b192",
				Canvas:         "#e8dec8",
				Text:           "#3e3123",
				TextMuted:      "#7a6753",
				Accent:         "#a06232",
				AccentHover:    "#875026",
				AccentPressed:  "#6f401d",
				AccentText:     "#ffffff",
				InactiveAccent: "#9c8872",
				Selection:      "rgba(160, 98, 50, 0.18)",
				Focus:          "rgba(160, 98, 50, 0.45)",
				Danger:         "#b9382c",
				Warning:        "#b45309",
				Success:        "#3d7a47",
				Scrollbar:      "rgba(67, 52, 34, 0.24)",
				Link:           "#875026",
				QuoteBg:        "#f2e8d4",
				QuoteBorder:    "#c2915f",
				CodeBg:         "#f1e7d2",
				CodeBar:        "#e7dac0",
				CodeBorder:     "#d0c2a5",
				CodeText:       "#3e3123",
				CodeMuted:      "#7a6753",
				TokKw:          "#9e3628",
				TokStr:         "#4a6b35",
				TokNum:         "#9a5b13",
				TokCom:         "#8c7a65",
				TokFn:          "#2c5d87",
				TokKey:         "#6c4c7f",
				TokPun:         "#5c4a38",
			},
		},
		{
			ID:          ThemeIDCatppuccinLatte,
			Name:        "Catppuccin Latte",
			NameZH:      "晴空浅蓝",
			NameEN:      "Catppuccin Latte",
			Description: "Crisp cool daylight palette with vivid sapphire accent.",
			Mode:        ThemeModeLight,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#eff1f5",
				Surface:        "#e6e9ef",
				SurfaceHover:   "#dce0e8",
				SurfacePressed: "#ccd0da",
				Border:         "#ccd0da",
				BorderStrong:   "#bcc0cc",
				Canvas:         "#e1e4eb",
				Text:           "#4c4f69",
				TextMuted:      "#6c6f85",
				Accent:         "#1e66f5",
				AccentHover:    "#1554d1",
				AccentPressed:  "#0f43ad",
				AccentText:     "#ffffff",
				InactiveAccent: "#8c8fa1",
				Selection:      "rgba(30, 102, 245, 0.16)",
				Focus:          "rgba(30, 102, 245, 0.48)",
				Danger:         "#d20f39",
				Warning:        "#df8e1d",
				Success:        "#40a02b",
				Scrollbar:      "rgba(76, 79, 105, 0.22)",
				Link:           "#1e66f5",
				QuoteBg:        "#e6eaf3",
				QuoteBorder:    "#7287fd",
				CodeBg:         "#e6e9ef",
				CodeBar:        "#dce0e8",
				CodeBorder:     "#bcc0cc",
				CodeText:       "#4c4f69",
				CodeMuted:      "#7c7f93",
				TokKw:          "#8839ef",
				TokStr:         "#40a02b",
				TokNum:         "#fe640b",
				TokCom:         "#8c8fa1",
				TokFn:          "#1e66f5",
				TokKey:         "#179299",
				TokPun:         "#5c5f77",
			},
		},
		{
			ID:          ThemeIDNordDark,
			Name:        "Nord",
			NameZH:      "北欧极夜",
			NameEN:      "Nord",
			Description: "Arctic bluish dark palette inspired by Nord.",
			Mode:        ThemeModeDark,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#2e3440",
				Surface:        "#272c36",
				SurfaceHover:   "#3b4252",
				SurfacePressed: "#434c5e",
				Border:         "#3b4252",
				BorderStrong:   "#4c566a",
				Canvas:         "#242933",
				Text:           "#eceff4",
				TextMuted:      "#a5b1c2",
				Accent:         "#88c0d0",
				AccentHover:    "#8fbcbb",
				AccentPressed:  "#81a1c1",
				AccentText:     "#1e222a",
				InactiveAccent: "#677285",
				Selection:      "rgba(136, 192, 208, 0.24)",
				Focus:          "rgba(136, 192, 208, 0.50)",
				Danger:         "#bf616a",
				Warning:        "#ebcb8b",
				Success:        "#a3be8c",
				Scrollbar:      "rgba(236, 239, 244, 0.22)",
				Link:           "#88c0d0",
				QuoteBg:        "rgba(136, 192, 208, 0.10)",
				QuoteBorder:    "#81a1c1",
				CodeBg:         "#242933",
				CodeBar:        "#2b303b",
				CodeBorder:     "#3b4252",
				CodeText:       "#e5e9f0",
				CodeMuted:      "#8892a4",
				TokKw:          "#81a1c1",
				TokStr:         "#a3be8c",
				TokNum:         "#b48ead",
				TokCom:         "#6c7890",
				TokFn:          "#88c0d0",
				TokKey:         "#8fbcbb",
				TokPun:         "#d8dee9",
			},
		},
		{
			ID:          ThemeIDCatppuccinMocha,
			Name:        "Catppuccin Mocha",
			NameZH:      "柔和深宵",
			NameEN:      "Catppuccin Mocha",
			Description: "Soothing pastel dark theme with soft lavender accent.",
			Mode:        ThemeModeDark,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#1e1e2e",
				Surface:        "#181825",
				SurfaceHover:   "#313244",
				SurfacePressed: "#45475a",
				Border:         "#313244",
				BorderStrong:   "#45475a",
				Canvas:         "#11111b",
				Text:           "#cdd6f4",
				TextMuted:      "#a6adc8",
				Accent:         "#cba6f7",
				AccentHover:    "#d8bcf9",
				AccentPressed:  "#b48ef0",
				AccentText:     "#11111b",
				InactiveAccent: "#6c7086",
				Selection:      "rgba(203, 166, 247, 0.24)",
				Focus:          "rgba(203, 166, 247, 0.52)",
				Danger:         "#f38ba8",
				Warning:        "#f9e2af",
				Success:        "#a6e3a1",
				Scrollbar:      "rgba(205, 214, 244, 0.22)",
				Link:           "#89b4fa",
				QuoteBg:        "rgba(203, 166, 247, 0.08)",
				QuoteBorder:    "#cba6f7",
				CodeBg:         "#181825",
				CodeBar:        "#11111b",
				CodeBorder:     "#313244",
				CodeText:       "#cdd6f4",
				CodeMuted:      "#7f849c",
				TokKw:          "#cba6f7",
				TokStr:         "#a6e3a1",
				TokNum:         "#fab387",
				TokCom:         "#6c7086",
				TokFn:          "#89b4fa",
				TokKey:         "#94e2d5",
				TokPun:         "#bac2de",
			},
		},
		{
			ID:          ThemeIDGitHubLight,
			Name:        "GitHub Light",
			NameZH:      "GitHub 浅色",
			NameEN:      "GitHub Light",
			Description: "GitHub-inspired light palette with crisp blue accent.",
			Mode:        ThemeModeLight,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#ffffff",
				Surface:        "#f6f8fa",
				SurfaceHover:   "#f3f4f6",
				SurfacePressed: "#eff2f5",
				Border:         "#d0d7de",
				BorderStrong:   "#afb8c1",
				Canvas:         "#eff2f5",
				Text:           "#1f2328",
				TextMuted:      "#59636e",
				Accent:         "#0969da",
				AccentHover:    "#0550ae",
				AccentPressed:  "#033d80",
				AccentText:     "#ffffff",
				InactiveAccent: "#8c959f",
				Selection:      "rgba(9, 105, 218, 0.18)",
				Focus:          "rgba(9, 105, 218, 0.48)",
				Danger:         "#cf222e",
				Warning:        "#9a6700",
				Success:        "#1a7f37",
				Scrollbar:      "rgba(31, 35, 40, 0.24)",
				Link:           "#0969da",
				QuoteBg:        "#f6f8fa",
				QuoteBorder:    "#d0d7de",
				CodeBg:         "#f6f8fa",
				CodeBar:        "#eff2f5",
				CodeBorder:     "#d0d7de",
				CodeText:       "#1f2328",
				CodeMuted:      "#59636e",
				TokKw:          "#cf222e",
				TokStr:         "#0a3069",
				TokNum:         "#0550ae",
				TokCom:         "#6e7781",
				TokFn:          "#8250df",
				TokKey:         "#116329",
				TokPun:         "#1f2328",
			},
		},
		{
			ID:          ThemeIDGitHubDark,
			Name:        "GitHub Dark",
			NameZH:      "GitHub 深色",
			NameEN:      "GitHub Dark",
			Description: "GitHub-inspired dark palette modeled after github.com.",
			Mode:        ThemeModeDark,
			Builtin:     true,
			Tokens: ThemeTokens{
				Background:     "#0d1117",
				Surface:        "#161b22",
				SurfaceHover:   "#21262d",
				SurfacePressed: "#292e36",
				Border:         "#30363d",
				BorderStrong:   "#6e7681",
				Canvas:         "#010409",
				Text:           "#e6edf3",
				TextMuted:      "#8b949e",
				Accent:         "#2f81f7",
				AccentHover:    "#58a6ff",
				AccentPressed:  "#1f6feb",
				AccentText:     "#ffffff",
				InactiveAccent: "#6e7681",
				Selection:      "rgba(47, 129, 247, 0.32)",
				Focus:          "rgba(47, 129, 247, 0.55)",
				Danger:         "#f85149",
				Warning:        "#d29922",
				Success:        "#3fb950",
				Scrollbar:      "rgba(255, 255, 255, 0.20)",
				Link:           "#58a6ff",
				QuoteBg:        "#161b22",
				QuoteBorder:    "#3d444d",
				CodeBg:         "#161b22",
				CodeBar:        "#21262d",
				CodeBorder:     "#30363d",
				CodeText:       "#e6edf3",
				CodeMuted:      "#8b949e",
				TokKw:          "#ff7b72",
				TokStr:         "#a5d6ff",
				TokNum:         "#79c0ff",
				TokCom:         "#8b949e",
				TokFn:          "#d2a8ff",
				TokKey:         "#7ee787",
				TokPun:         "#c9d1d9",
			},
		},
	}
}

func defaultBaseTheme(mode string) ThemeDefinition {
	builtins := BuiltinThemes()
	if mode == ThemeModeDark {
		return builtins[1]
	}
	return builtins[0]
}

func isSafeColorString(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 64 {
		return false
	}
	if safeColorDisallow.MatchString(trimmed) {
		return false
	}
	return hexColorPattern.MatchString(trimmed) || funcColorPattern.MatchString(trimmed)
}

func pickColor(value, fallback string) string {
	v := strings.TrimSpace(value)
	if v == "" {
		return fallback
	}
	return v
}

func validateColorField(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if !isSafeColorString(value) {
		return fmt.Errorf("invalid color for %s: %q (use #hex, rgb/rgba, or hsl/hsla)", name, value)
	}
	return nil
}

// NormalizeThemeDefinition validates a theme definition and fills any omitted
// tokens from the default light or dark base palette.
func NormalizeThemeDefinition(in ThemeDefinition) (ThemeDefinition, error) {
	in.ID = strings.TrimSpace(in.ID)
	if !themeIDPattern.MatchString(in.ID) {
		return ThemeDefinition{}, fmt.Errorf("theme id %q must match %s", in.ID, themeIDPattern.String())
	}
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	if in.Mode != ThemeModeLight && in.Mode != ThemeModeDark {
		return ThemeDefinition{}, fmt.Errorf("theme %q mode must be \"light\" or \"dark\", got %q", in.ID, in.Mode)
	}
	in.Name = strings.TrimSpace(in.Name)
	in.NameZH = strings.TrimSpace(in.NameZH)
	in.NameEN = strings.TrimSpace(in.NameEN)
	if in.Name == "" {
		if in.NameEN != "" {
			in.Name = in.NameEN
		} else if in.NameZH != "" {
			in.Name = in.NameZH
		} else {
			in.Name = in.ID
		}
	}

	checks := []struct {
		name string
		val  string
	}{
		{"background", in.Tokens.Background},
		{"surface", in.Tokens.Surface},
		{"surface_hover", in.Tokens.SurfaceHover},
		{"surface_pressed", in.Tokens.SurfacePressed},
		{"border", in.Tokens.Border},
		{"border_strong", in.Tokens.BorderStrong},
		{"canvas", in.Tokens.Canvas},
		{"text", in.Tokens.Text},
		{"text_muted", in.Tokens.TextMuted},
		{"accent", in.Tokens.Accent},
		{"accent_hover", in.Tokens.AccentHover},
		{"accent_pressed", in.Tokens.AccentPressed},
		{"accent_text", in.Tokens.AccentText},
		{"inactive_accent", in.Tokens.InactiveAccent},
		{"selection", in.Tokens.Selection},
		{"focus", in.Tokens.Focus},
		{"danger", in.Tokens.Danger},
		{"warning", in.Tokens.Warning},
		{"success", in.Tokens.Success},
		{"scrollbar", in.Tokens.Scrollbar},
		{"link", in.Tokens.Link},
		{"quote_bg", in.Tokens.QuoteBg},
		{"quote_border", in.Tokens.QuoteBorder},
		{"code_bg", in.Tokens.CodeBg},
		{"code_bar", in.Tokens.CodeBar},
		{"code_border", in.Tokens.CodeBorder},
		{"code_text", in.Tokens.CodeText},
		{"code_muted", in.Tokens.CodeMuted},
		{"tok_kw", in.Tokens.TokKw},
		{"tok_str", in.Tokens.TokStr},
		{"tok_num", in.Tokens.TokNum},
		{"tok_com", in.Tokens.TokCom},
		{"tok_fn", in.Tokens.TokFn},
		{"tok_key", in.Tokens.TokKey},
		{"tok_pun", in.Tokens.TokPun},
	}
	for _, c := range checks {
		if err := validateColorField(c.name, c.val); err != nil {
			return ThemeDefinition{}, fmt.Errorf("theme %q: %w", in.ID, err)
		}
	}

	base := defaultBaseTheme(in.Mode).Tokens
	tk := &in.Tokens
	tk.Background = pickColor(tk.Background, base.Background)
	tk.Surface = pickColor(tk.Surface, base.Surface)
	tk.SurfaceHover = pickColor(tk.SurfaceHover, base.SurfaceHover)
	tk.SurfacePressed = pickColor(tk.SurfacePressed, base.SurfacePressed)
	tk.Border = pickColor(tk.Border, base.Border)
	tk.BorderStrong = pickColor(tk.BorderStrong, tk.Border)
	tk.Canvas = pickColor(tk.Canvas, tk.Surface)
	tk.Text = pickColor(tk.Text, base.Text)
	tk.TextMuted = pickColor(tk.TextMuted, base.TextMuted)
	tk.Accent = pickColor(tk.Accent, base.Accent)
	tk.AccentHover = pickColor(tk.AccentHover, tk.Accent)
	tk.AccentPressed = pickColor(tk.AccentPressed, tk.AccentHover)
	tk.AccentText = pickColor(tk.AccentText, base.AccentText)
	tk.InactiveAccent = pickColor(tk.InactiveAccent, base.InactiveAccent)
	tk.Selection = pickColor(tk.Selection, withAlphaFallback(tk.Accent, 0.20, base.Selection))
	tk.Focus = pickColor(tk.Focus, withAlphaFallback(tk.Accent, 0.48, base.Focus))
	tk.Danger = pickColor(tk.Danger, base.Danger)
	tk.Warning = pickColor(tk.Warning, base.Warning)
	tk.Success = pickColor(tk.Success, base.Success)
	tk.Scrollbar = pickColor(tk.Scrollbar, base.Scrollbar)
	tk.Link = pickColor(tk.Link, tk.Accent)
	tk.QuoteBg = pickColor(tk.QuoteBg, tk.Surface)
	tk.QuoteBorder = pickColor(tk.QuoteBorder, tk.Accent)
	tk.CodeBg = pickColor(tk.CodeBg, base.CodeBg)
	tk.CodeBar = pickColor(tk.CodeBar, base.CodeBar)
	tk.CodeBorder = pickColor(tk.CodeBorder, tk.Border)
	tk.CodeText = pickColor(tk.CodeText, base.CodeText)
	tk.CodeMuted = pickColor(tk.CodeMuted, base.CodeMuted)
	tk.TokKw = pickColor(tk.TokKw, base.TokKw)
	tk.TokStr = pickColor(tk.TokStr, base.TokStr)
	tk.TokNum = pickColor(tk.TokNum, base.TokNum)
	tk.TokCom = pickColor(tk.TokCom, base.TokCom)
	tk.TokFn = pickColor(tk.TokFn, base.TokFn)
	tk.TokKey = pickColor(tk.TokKey, base.TokKey)
	tk.TokPun = pickColor(tk.TokPun, base.TokPun)

	return in, nil
}

func withAlphaFallback(colorStr string, alpha float64, fallback string) string {
	r, g, b, _, ok := parseCSSColor(colorStr)
	if !ok {
		return fallback
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %.2f)", r, g, b, alpha)
}

func parseCSSColor(raw string) (r, g, b uint8, a float64, ok bool) {
	c := strings.TrimSpace(strings.ToLower(raw))
	if strings.HasPrefix(c, "#") {
		h := c[1:]
		switch len(h) {
		case 3:
			rv, e1 := strconv.ParseUint(strings.Repeat(h[0:1], 2), 16, 8)
			gv, e2 := strconv.ParseUint(strings.Repeat(h[1:2], 2), 16, 8)
			bv, e3 := strconv.ParseUint(strings.Repeat(h[2:3], 2), 16, 8)
			if e1 != nil || e2 != nil || e3 != nil {
				return 0, 0, 0, 0, false
			}
			return uint8(rv), uint8(gv), uint8(bv), 1, true
		case 6:
			rv, e1 := strconv.ParseUint(h[0:2], 16, 8)
			gv, e2 := strconv.ParseUint(h[2:4], 16, 8)
			bv, e3 := strconv.ParseUint(h[4:6], 16, 8)
			if e1 != nil || e2 != nil || e3 != nil {
				return 0, 0, 0, 0, false
			}
			return uint8(rv), uint8(gv), uint8(bv), 1, true
		case 8:
			rv, e1 := strconv.ParseUint(h[0:2], 16, 8)
			gv, e2 := strconv.ParseUint(h[2:4], 16, 8)
			bv, e3 := strconv.ParseUint(h[4:6], 16, 8)
			av, e4 := strconv.ParseUint(h[6:8], 16, 8)
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
				return 0, 0, 0, 0, false
			}
			return uint8(rv), uint8(gv), uint8(bv), float64(av) / 255.0, true
		}
		return 0, 0, 0, 0, false
	}
	if strings.HasPrefix(c, "rgba(") && strings.HasSuffix(c, ")") {
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(c, "rgba("), ")"), ",")
		if len(parts) != 4 {
			return 0, 0, 0, 0, false
		}
		rv, e1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		gv, e2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		bv, e3 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
		av, e4 := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			return 0, 0, 0, 0, false
		}
		return clampByte(rv), clampByte(gv), clampByte(bv), clampUnit(av), true
	}
	if strings.HasPrefix(c, "rgb(") && strings.HasSuffix(c, ")") {
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(c, "rgb("), ")"), ",")
		if len(parts) != 3 {
			return 0, 0, 0, 0, false
		}
		rv, e1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		gv, e2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		bv, e3 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
		if e1 != nil || e2 != nil || e3 != nil {
			return 0, 0, 0, 0, false
		}
		return clampByte(rv), clampByte(gv), clampByte(bv), 1, true
	}
	return 0, 0, 0, 0, false
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func styleColor(raw, fallback string) s.Color {
	if r, g, b, a, ok := parseCSSColor(raw); ok {
		if a < 1 {
			return s.RGBA(r, g, b, float32(a))
		}
		return s.RGB(r, g, b)
	}
	if r, g, b, a, ok := parseCSSColor(fallback); ok {
		if a < 1 {
			return s.RGBA(r, g, b, float32(a))
		}
		return s.RGB(r, g, b)
	}
	return s.Hex("#888888")
}

// ToUITheme converts a ThemeDefinition into a mygo/ui.Theme.
func (t ThemeDefinition) ToUITheme() *ui.Theme {
	base := defaultBaseTheme(t.Mode).Tokens
	tk := t.Tokens
	return &ui.Theme{
		Dark:            t.Mode == ThemeModeDark,
		Background:      styleColor(tk.Background, base.Background),
		Surface:         styleColor(tk.Surface, base.Surface),
		SurfaceHover:    styleColor(tk.SurfaceHover, base.SurfaceHover),
		SurfacePressed:  styleColor(tk.SurfacePressed, base.SurfacePressed),
		Border:          styleColor(tk.Border, base.Border),
		Text:            styleColor(tk.Text, base.Text),
		TextMuted:       styleColor(tk.TextMuted, base.TextMuted),
		Accent:          styleColor(tk.Accent, base.Accent),
		AccentHover:     styleColor(tk.AccentHover, base.AccentHover),
		AccentPressed:   styleColor(tk.AccentPressed, base.AccentPressed),
		AccentText:      styleColor(tk.AccentText, base.AccentText),
		InactiveAccent:  styleColor(tk.InactiveAccent, base.InactiveAccent),
		Danger:          styleColor(tk.Danger, base.Danger),
		Warning:         styleColor(tk.Warning, base.Warning),
		Success:         styleColor(tk.Success, base.Success),
		Selection:       styleColor(tk.Selection, base.Selection),
		Focus:           styleColor(tk.Focus, base.Focus),
		FocusRingWidth:  2,
		FocusRingOffset: 0,
		Scrollbar:       styleColor(tk.Scrollbar, base.Scrollbar),
		Radius:          6,
		FontSize:        13,
		Spacing:         4,
	}
}

// LoadCustomThemesFromDir scans dir for *.json custom theme files. Invalid
// files are skipped and returned as warnings so one bad theme never breaks startup.
func LoadCustomThemesFromDir(dir string) ([]ThemeDefinition, []string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, []string{fmt.Sprintf("read themes dir: %v", err)}
	}
	reserved := make(map[string]bool)
	for _, b := range BuiltinThemes() {
		reserved[b.ID] = true
	}
	var themes []ThemeDefinition
	var warnings []string
	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		theme, err := LoadThemeFile(fullPath)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", entry.Name(), err))
			continue
		}
		if reserved[theme.ID] {
			warnings = append(warnings, fmt.Sprintf("%s: id %q conflicts with builtin theme", entry.Name(), theme.ID))
			continue
		}
		if seen[theme.ID] {
			warnings = append(warnings, fmt.Sprintf("%s: duplicate id %q", entry.Name(), theme.ID))
			continue
		}
		seen[theme.ID] = true
		theme.Builtin = false
		theme.SourcePath = fullPath
		themes = append(themes, theme)
	}
	return themes, warnings
}

// LoadThemeFile parses, validates, and normalizes a single custom theme JSON file.
func LoadThemeFile(path string) (ThemeDefinition, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ThemeDefinition{}, fmt.Errorf("read file: %w", err)
	}
	var def ThemeDefinition
	if err := json.Unmarshal(raw, &def); err != nil {
		return ThemeDefinition{}, fmt.Errorf("parse JSON: %w", err)
	}
	def.Builtin = false
	def.SourcePath = path
	return NormalizeThemeDefinition(def)
}

// ImportThemeFile validates srcPath and installs it into destDir/<id>.json.
func ImportThemeFile(srcPath, destDir string) (ThemeDefinition, error) {
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		return ThemeDefinition{}, errors.New("desktop: custom themes directory is not configured")
	}
	def, err := LoadThemeFile(srcPath)
	if err != nil {
		return ThemeDefinition{}, err
	}
	for _, b := range BuiltinThemes() {
		if b.ID == def.ID {
			return ThemeDefinition{}, fmt.Errorf("theme id %q conflicts with builtin theme", def.ID)
		}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return ThemeDefinition{}, fmt.Errorf("create themes dir: %w", err)
	}
	outPath := filepath.Join(destDir, def.ID+".json")
	def.Builtin = false
	def.SourcePath = ""
	raw, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		return ThemeDefinition{}, fmt.Errorf("encode theme JSON: %w", err)
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return ThemeDefinition{}, fmt.Errorf("write theme file: %w", err)
	}
	def.SourcePath = outPath
	return def, nil
}

// ExportThemeTemplate writes a ready-to-edit custom theme JSON template based on base.
func ExportThemeTemplate(outPath string, base ThemeDefinition) error {
	tpl := base
	tpl.Builtin = false
	tpl.SourcePath = ""
	tpl.ID = "my-custom-theme"
	tpl.Name = "My Custom Theme"
	tpl.NameZH = "我的自定义主题"
	tpl.NameEN = "My Custom Theme"
	tpl.Description = "Edit colors below and import in Settings -> Appearance. Any omitted token falls back to the base light/dark theme."
	raw, err := json.MarshalIndent(tpl, "", "  ")
	if err != nil {
		return fmt.Errorf("encode theme template: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("create template dir: %w", err)
	}
	return os.WriteFile(outPath, raw, 0o644)
}

func themesEqual(a, b []ThemeDefinition) bool {
	return slices.EqualFunc(a, b, func(x, y ThemeDefinition) bool {
		return x.ID == y.ID &&
			x.Name == y.Name &&
			x.NameZH == y.NameZH &&
			x.NameEN == y.NameEN &&
			x.Description == y.Description &&
			x.Mode == y.Mode &&
			x.Builtin == y.Builtin &&
			x.SourcePath == y.SourcePath &&
			x.Tokens == y.Tokens
	})
}
