package desktop

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Obsidian-inspired light & dark themes mapped to mygo/ui Theme tokens.
// Light neutrals mirror Obsidian's --color-base-* palette; accent mirrors
// HSL(258, 88%, 66%) violet.
func ObsidianLightTheme() *ui.Theme {
	return &ui.Theme{
		Background:      s.Hex("#ffffff"), // --color-base-00
		Surface:         s.Hex("#f6f6f6"), // --color-base-20
		SurfaceHover:    s.Hex("#eaeaea"), // --color-base-25
		SurfacePressed:  s.Hex("#e0e0e0"), // --color-base-30
		Border:          s.Hex("#e4e4e4"), // --color-base-30
		Text:            s.Hex("#222222"), // --color-base-100
		TextMuted:       s.Hex("#707070"), // --color-base-60
		Accent:          s.Hex("#7c3aed"), // obsidian violet
		AccentHover:     s.Hex("#6d28d9"),
		AccentPressed:   s.Hex("#5b21b6"),
		AccentText:      s.Hex("#ffffff"),
		InactiveAccent:  s.Hex("#8b8b8b"),
		Danger:          s.Hex("#dc2626"),
		Warning:         s.Hex("#d97706"),
		Success:         s.Hex("#16a34a"),
		Selection:       s.RGBA(124, 58, 237, 0.16),
		Focus:           s.RGBA(124, 58, 237, 0.48),
		FocusRingWidth:  2,
		FocusRingOffset: 0,
		Scrollbar:       s.RGBA(0, 0, 0, 0.22),
		Radius:          6,
		FontSize:        13,
		Spacing:         4,
	}
}

func ObsidianDarkTheme() *ui.Theme {
	return &ui.Theme{
		Dark:            true,
		Background:      s.Hex("#1e1e1e"), // --color-base-00
		Surface:         s.Hex("#262626"), // --color-base-20
		SurfaceHover:    s.Hex("#303030"), // --color-base-25
		SurfacePressed:  s.Hex("#383838"), // --color-base-30
		Border:          s.Hex("#363636"), // --color-base-30
		Text:            s.Hex("#dadada"), // --color-base-100
		TextMuted:       s.Hex("#999999"), // --color-base-60
		Accent:          s.Hex("#8b5cf6"), // hsl(258, 88%, 66%)
		AccentHover:     s.Hex("#a78bfa"),
		AccentPressed:   s.Hex("#7c3aed"),
		AccentText:      s.Hex("#ffffff"),
		InactiveAccent:  s.Hex("#6e6e6e"),
		Danger:          s.Hex("#ef4444"),
		Warning:         s.Hex("#f59e0b"),
		Success:         s.Hex("#22c55e"),
		Selection:       s.RGBA(139, 92, 246, 0.28),
		Focus:           s.RGBA(139, 92, 246, 0.55),
		FocusRingWidth:  2,
		FocusRingOffset: 0,
		Scrollbar:       s.RGBA(255, 255, 255, 0.22),
		Radius:          6,
		FontSize:        13,
		Spacing:         4,
	}
}

var (
	themeOnce sync.Once
	iconsOnce sync.Once
	uiIcons   *iconSet
)

func applyObsidianTheme(mode string) {
	c := ui.Current()
	if c == nil {
		return
	}
	switch mode {
	case ThemeModeLight:
		c.SetTheme(ObsidianLightTheme())
	case ThemeModeDark:
		c.SetTheme(ObsidianDarkTheme())
	default:
		c.SetThemes(ObsidianLightTheme(), ObsidianDarkTheme())
	}
	themeOnce.Do(func() {})
}

// iconSet holds parsed Lucide-style stroke icons (24x24 viewBox, currentColor).
type iconSet struct {
	panelLeft      *ui.SVG
	panelRight     *ui.SVG
	search         *ui.SVG
	filePlus       *ui.SVG
	folderPlus     *ui.SVG
	folder         *ui.SVG
	folderOpen     *ui.SVG
	fileText       *ui.SVG
	markdown       *ui.SVG
	drawing        *ui.SVG
	file           *ui.SVG
	chevronRight   *ui.SVG
	chevronDown    *ui.SVG
	chevronsUpDown *ui.SVG
	refresh        *ui.SVG
	trash          *ui.SVG
	settings       *ui.SVG
	sparkles       *ui.SVG
	download       *ui.SVG
	upload         *ui.SVG
	plus           *ui.SVG
	close          *ui.SVG
	more           *ui.SVG
	alert          *ui.SVG
	inbox          *ui.SVG
	vault          *ui.SVG
	columns        *ui.SVG
	broom          *ui.SVG
	link           *ui.SVG
}

func svgIcon(inner string) *ui.SVG {
	data := `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + inner + `</svg>`
	svg, err := ui.ParseSVG([]byte(data))
	if err != nil {
		panic("desktop: invalid builtin icon SVG: " + err.Error())
	}
	return svg
}

func icons() *iconSet {
	iconsOnce.Do(func() {
		uiIcons = &iconSet{
			panelLeft:      svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/>`),
			panelRight:     svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/>`),
			search:         svgIcon(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`),
			filePlus:       svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M9 15h6"/><path d="M12 18v-6"/>`),
			folderPlus:     svgIcon(`<path d="M12 10v6"/><path d="M9 13h6"/><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`),
			folder:         svgIcon(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`),
			folderOpen:     svgIcon(`<path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2"/>`),
			fileText:       svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>`),
			markdown:       svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M8 15V9l3 3 3-3v6"/><path d="M18 13v4"/><path d="m16 15 2 2 2-2"/>`),
			drawing:        svgIcon(`<path d="M12 19l7-7 2 2-7 7-2-2Z"/><path d="M18 13l-1.5-7.5L2 2l3.5 14.5L13 18l5-5Z"/><path d="M2 2l7.586 7.586"/><circle cx="11" cy="11" r="2"/>`),
			file:           svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`),
			chevronRight:   svgIcon(`<path d="m9 18 6-6-6-6"/>`),
			chevronDown:    svgIcon(`<path d="m6 9 6 6 6-6"/>`),
			chevronsUpDown: svgIcon(`<path d="m7 15 5 5 5-5"/><path d="m7 9 5-5 5 5"/>`),
			refresh:        svgIcon(`<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>`),
			trash:          svgIcon(`<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>`),
			settings:       svgIcon(`<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>`),
			sparkles:       svgIcon(`<path d="m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z"/><path d="M5 3v4"/><path d="M19 17v4"/><path d="M3 5h4"/><path d="M17 19h4"/>`),
			download:       svgIcon(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/>`),
			upload:         svgIcon(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" x2="12" y1="3" y2="15"/>`),
			plus:           svgIcon(`<path d="M5 12h14"/><path d="M12 5v14"/>`),
			close:          svgIcon(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`),
			more:           svgIcon(`<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>`),
			alert:          svgIcon(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/>`),
			inbox:          svgIcon(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`),
			vault:          svgIcon(`<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/>`),
			columns:        svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M12 3v18"/>`),
			broom:          svgIcon(`<path d="m13 11 9-9"/><path d="M14.6 12.6c.8.8.9 2.1.2 3L10 22l-8-8 6.4-4.8c.9-.7 2.2-.6 3 .2Z"/><path d="m6.8 10.4 6.8 6.8"/>`),
			link:           svgIcon(`<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>`),
		}
	})
	return uiIcons
}

var (
	ribbonSt = s.Of(
		s.Width(40),
		s.NoShrink(true),
		s.Padding(6, 4),
		s.Gap(4),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	explorerSt = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.Background(s.Palette.Surface),
	)
	explorerHeaderSt = s.Of(
		s.Height(36),
		s.NoShrink(true),
		s.Padding(0, 8),
		s.Gap(2),
		s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	explorerFooterSt = s.Of(
		s.Height(34),
		s.NoShrink(true),
		s.Padding(0, 8),
		s.Gap(4),
		s.Align(s.Center),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	tabBarChromeSt = s.Of(
		s.Height(36),
		s.NoShrink(true),
		s.Padding(0, 6),
		s.Gap(2),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	navBarChromeSt = s.Of(
		s.Height(32),
		s.NoShrink(true),
		s.Padding(0, 10),
		s.Gap(6),
		s.Align(s.Center),
		s.Background(s.Palette.Background),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	statusBarSt = s.Of(
		s.Height(24),
		s.NoShrink(true),
		s.Padding(0, 10),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	iconBtnBase = s.Of(
		s.Width(28),
		s.Height(28),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(5),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
	)
	iconBtnActive = s.Of(
		s.Background(s.Palette.SurfaceHover),
		s.TextColor(s.Palette.Accent),
	)
	smallIconBtnSt = s.Of(
		s.Width(24),
		s.Height(24),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(4),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
	)
	compactChipSt = s.Of(
		s.Padding(2, 6),
		s.Radius(4),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.TextMuted),
		s.FontSize(11),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
	)
	treeRowSt = s.Of(
		s.Width(s.Fill),
		s.Height(26),
		s.Padding(0, 6),
		s.Gap(4),
		s.Align(s.Center),
		s.Radius(5),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	treeRowSelectedSt = s.Of(
		s.Background(s.Palette.Selection),
		s.TextColor(s.Palette.Text),
	)
	subtleInputSt = s.Of(
		s.Width(s.Fill),
		s.MinWidth(0),
	)
)

// iconButton renders a crisp square icon button with tooltip & accessible label.
func iconButton(svg *ui.SVG, label string, styleAttr s.Attr, size float32, onClick func()) ui.Element {
	el := ui.Box().
		Style(styleAttr).
		Role(ui.RoleButton).
		Label(label).
		Tooltip(label).
		Focusable().
		OnClick(onClick)
	el.Children(func() {
		ui.Icon(svg).Style(s.Width(size), s.Height(size))
	})
	return el
}
