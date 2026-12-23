package sitepublish

import "strings"

const (
	themeModeLight  = "light"
	themeModeDark   = "dark"
	themeModeSystem = "system"
)

// BuiltinThemes returns the 8 curated light & dark themes shared with
// internal/desktop/theme_registry.go so headless CLI and app publish flows
// emit the full 35-token ThemeDefinition contract without importing desktop.
func BuiltinThemes() []ThemeDefinition {
	return []ThemeDefinition{
		{
			ID:          "obsidian-light",
			Name:        "Obsidian Light",
			NameZH:      "经典浅色",
			NameEN:      "Obsidian Light",
			Description: "Clean neutral white canvas with violet accent.",
			Mode:        themeModeLight,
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
			ID:          "obsidian-dark",
			Name:        "Obsidian Dark",
			NameZH:      "经典深色",
			NameEN:      "Obsidian Dark",
			Description: "Balanced charcoal dark theme with violet accent.",
			Mode:        themeModeDark,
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
			ID:          "sepia-paper",
			Name:        "Sepia Paper",
			NameZH:      "暖纸阅读",
			NameEN:      "Sepia Paper",
			Description: "Warm parchment tones crafted for long reading sessions.",
			Mode:        themeModeLight,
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
			ID:          "catppuccin-latte",
			Name:        "Catppuccin Latte",
			NameZH:      "晴空浅蓝",
			NameEN:      "Catppuccin Latte",
			Description: "Crisp cool daylight palette with vivid sapphire accent.",
			Mode:        themeModeLight,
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
			ID:          "nord-dark",
			Name:        "Nord",
			NameZH:      "北欧极夜",
			NameEN:      "Nord",
			Description: "Arctic bluish dark palette inspired by Nord.",
			Mode:        themeModeDark,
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
			ID:          "catppuccin-mocha",
			Name:        "Catppuccin Mocha",
			NameZH:      "柔和深宵",
			NameEN:      "Catppuccin Mocha",
			Description: "Soothing pastel dark theme with soft lavender accent.",
			Mode:        themeModeDark,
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
			ID:          "github-light",
			Name:        "GitHub Light",
			NameZH:      "GitHub 浅色",
			NameEN:      "GitHub Light",
			Description: "GitHub-inspired light palette with crisp blue accent.",
			Mode:        themeModeLight,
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
			ID:          "github-dark",
			Name:        "GitHub Dark",
			NameZH:      "GitHub 深色",
			NameEN:      "GitHub Dark",
			Description: "GitHub-inspired dark palette modeled after github.com.",
			Mode:        themeModeDark,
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

// DefaultTheme returns obsidian-dark for "dark" and obsidian-light otherwise.
func DefaultTheme(mode string) ThemeDefinition {
	builtins := BuiltinThemes()
	if strings.EqualFold(strings.TrimSpace(mode), themeModeDark) {
		return builtins[1]
	}
	return builtins[0]
}

// LookupBuiltinTheme finds a built-in theme by ID.
func LookupBuiltinTheme(id string) (ThemeDefinition, bool) {
	want := strings.TrimSpace(id)
	if want == "" {
		return ThemeDefinition{}, false
	}
	for _, th := range BuiltinThemes() {
		if th.ID == want {
			return th, true
		}
	}
	return ThemeDefinition{}, false
}

// CompleteThemeTokens fills any blank token field from the default theme for mode.
func CompleteThemeTokens(tokens ThemeTokens, mode string) ThemeTokens {
	base := DefaultTheme(mode).Tokens
	pick := func(v, fallback string) string {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
		return fallback
	}
	return ThemeTokens{
		Background:     pick(tokens.Background, base.Background),
		Surface:        pick(tokens.Surface, base.Surface),
		SurfaceHover:   pick(tokens.SurfaceHover, base.SurfaceHover),
		SurfacePressed: pick(tokens.SurfacePressed, base.SurfacePressed),
		Border:         pick(tokens.Border, base.Border),
		BorderStrong:   pick(tokens.BorderStrong, base.BorderStrong),
		Canvas:         pick(tokens.Canvas, base.Canvas),
		Text:           pick(tokens.Text, base.Text),
		TextMuted:      pick(tokens.TextMuted, base.TextMuted),
		Accent:         pick(tokens.Accent, base.Accent),
		AccentHover:    pick(tokens.AccentHover, base.AccentHover),
		AccentPressed:  pick(tokens.AccentPressed, base.AccentPressed),
		AccentText:     pick(tokens.AccentText, base.AccentText),
		InactiveAccent: pick(tokens.InactiveAccent, base.InactiveAccent),
		Selection:      pick(tokens.Selection, base.Selection),
		Focus:          pick(tokens.Focus, base.Focus),
		Danger:         pick(tokens.Danger, base.Danger),
		Warning:        pick(tokens.Warning, base.Warning),
		Success:        pick(tokens.Success, base.Success),
		Scrollbar:      pick(tokens.Scrollbar, base.Scrollbar),
		Link:           pick(tokens.Link, base.Link),
		QuoteBg:        pick(tokens.QuoteBg, base.QuoteBg),
		QuoteBorder:    pick(tokens.QuoteBorder, base.QuoteBorder),
		CodeBg:         pick(tokens.CodeBg, base.CodeBg),
		CodeBar:        pick(tokens.CodeBar, base.CodeBar),
		CodeBorder:     pick(tokens.CodeBorder, base.CodeBorder),
		CodeText:       pick(tokens.CodeText, base.CodeText),
		CodeMuted:      pick(tokens.CodeMuted, base.CodeMuted),
		TokKw:          pick(tokens.TokKw, base.TokKw),
		TokStr:         pick(tokens.TokStr, base.TokStr),
		TokNum:         pick(tokens.TokNum, base.TokNum),
		TokCom:         pick(tokens.TokCom, base.TokCom),
		TokFn:          pick(tokens.TokFn, base.TokFn),
		TokKey:         pick(tokens.TokKey, base.TokKey),
		TokPun:         pick(tokens.TokPun, base.TokPun),
	}
}

// ResolveThemePair resolves the default mode and paired light/dark themes using
// resolver first, then built-in themes, falling back to DefaultTheme(mode) when
// an ID is missing or does not match the slot's mode.
func ResolveThemePair(mode, lightID, darkID string, resolver func(id string) (ThemeDefinition, bool)) ThemePair {
	m := strings.ToLower(strings.TrimSpace(mode))
	switch m {
	case themeModeLight, themeModeDark, themeModeSystem:
	default:
		m = themeModeSystem
	}
	return ThemePair{
		Mode:  m,
		Light: resolveThemeSlot(lightID, themeModeLight, resolver),
		Dark:  resolveThemeSlot(darkID, themeModeDark, resolver),
	}
}

func resolveThemeSlot(id, mode string, resolver func(id string) (ThemeDefinition, bool)) ThemeDefinition {
	if trimmed := strings.TrimSpace(id); trimmed != "" {
		if resolver != nil {
			if th, ok := resolver(trimmed); ok && normalizeResolvedMode(th.Mode, mode) == mode {
				th.Mode = mode
				if strings.TrimSpace(th.ID) == "" {
					th.ID = trimmed
				}
				if strings.TrimSpace(th.Name) == "" {
					th.Name = th.ID
				}
				th.Tokens = CompleteThemeTokens(th.Tokens, mode)
				return th
			}
		}
		if th, ok := LookupBuiltinTheme(trimmed); ok && th.Mode == mode {
			return th
		}
	}
	return DefaultTheme(mode)
}

func normalizeResolvedMode(got, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(got)) {
	case themeModeLight:
		return themeModeLight
	case themeModeDark:
		return themeModeDark
	default:
		return fallback
	}
}
