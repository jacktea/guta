package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/websync"
)

// Settings tab keys.
const (
	SettingsTabVault      = "vault"
	SettingsTabAI         = "ai"
	SettingsTabSync       = "sync"
	SettingsTabExport     = "export"
	SettingsTabGC         = "gc"
	SettingsTabAppearance = "appearance"
)

// OpenSettingsTab opens the Settings modal directly to a specific category tab.
func (st *ShellState) OpenSettingsTab(tab string) {
	if tab != "" {
		st.SettingsTab.Set(tab)
	}
	if tab == SettingsTabExport || tab == SettingsTabVault || tab == "" {
		_, _ = st.RefreshTypstStatus(context.Background())
	}
	st.SettingsOpen.Set(true)
}

var (
	settingsNavItemSt = s.Of(
		s.Width(s.Fill),
		s.Padding(6, 10),
		s.Radius(6),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
	)
	settingsNavActiveSt = s.Of(
		s.Background(s.Palette.Selection),
		s.TextColor(s.Palette.Accent),
	)
	paletteRowSt = s.Of(
		s.Width(s.Fill),
		s.MinWidth(0),
		s.Padding(8, 10),
		s.Gap(8),
		s.Align(s.Center),
		s.Radius(6),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	fieldLabelSt = s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
	fieldHintSt  = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
)

// paletteDialogView renders the Obsidian-style Quick Switcher / Command Palette.
// All rows are left-aligned, bounded, single-line truncated, and free of raw block IDs.
func paletteDialogView(st *ShellState) {
	ic := icons()
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10)).OverlayShortcut(ui.Cmd, ui.KeyP, func() {
		st.TriggerShortcut("Mod-p")
	}).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(ic.search).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
				ui.Text(t.PaletteTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
				ui.Text("⌘P").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(2, 6), s.Radius(4), s.Background(s.Palette.Surface))
			})
			ui.TextInput(st.PaletteQuery).
				Placeholder(t.PalettePlaceholder).
				OnChange(st.PaletteQueryChanged).
				Style(s.Width(s.Fill))

			ui.ScrollView().Style(s.Width(s.Fill), s.Height(300)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Dynamic(func() {
						tt := st.T()
						cmds := st.PaletteCommands(st.PaletteQuery.Get())
						for _, cmd := range cmds {
							c := cmd
							ui.Row().
								Style(paletteRowSt).
								Role(ui.RoleButton).
								Label(c.Title).
								Focusable().
								OnClick(func() {
									st.RunPaletteCommand(c.ID)
								}).
								Children(func() {
									ui.Icon(ic.globe).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.TextColor(s.Palette.Accent))
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Text(c.Title).Style(
											s.Width(s.Fill),
											s.MinWidth(0),
											s.FontSize(13),
											s.FontWeight(s.Medium),
											s.SingleLine(true),
										)
										if c.Description != "" {
											ui.Text(c.Description).Style(
												s.Width(s.Fill),
												s.MinWidth(0),
												s.FontSize(12),
												s.TextColor(s.Palette.TextMuted),
												s.SingleLine(true),
											)
										}
									})
								})
						}
						results := st.PaletteResults.Get()
						if len(results) == 0 && len(cmds) == 0 {
							ui.Column().Style(s.Width(s.Fill), s.Padding(28, 12), s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Text(tt.PaletteEmpty).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
							})
							return
						}
						for _, res := range results {
							r := res
							snippet := strings.TrimSpace(r.PlainSnippet)
							if snippet == r.Title {
								snippet = ""
							}
							ui.Row().
								Style(paletteRowSt).
								Role(ui.RoleButton).
								Label(r.Title).
								Focusable().
								OnClick(func() {
									st.dispatchTabAction(func() {
										_ = st.OpenSearchResult(context.Background(), r)
									})
								}).
								Children(func() {
									ui.Icon(ic.fileText).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Text(r.Title).Style(
											s.Width(s.Fill),
											s.MinWidth(0),
											s.FontSize(13),
											s.FontWeight(s.Medium),
											s.SingleLine(true),
										)
										if snippet != "" {
											ui.Text(snippet).Style(
												s.Width(s.Fill),
												s.MinWidth(0),
												s.FontSize(12),
												s.TextColor(s.Palette.TextMuted),
												s.SingleLine(true),
											)
										}
									})
								})
						}
					})
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(st.PaletteStatus).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Button(t.Close).OnClick(func() { st.PaletteOpen.Set(false) })
			})
		})
	})
}

// settingsDialogView renders the Obsidian-style two-column categorized Settings modal
// with a bounded height and scrollable right pane so it never clips on laptop screens.
func settingsDialogView(st *ShellState) {
	ui.Column().Style(s.Width(s.Fill), s.Height(560), s.Gap(0)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			activeTab := st.SettingsTab.Get()
			if activeTab == "" {
				activeTab = SettingsTabVault
			}

			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Gap(0)).Children(func() {
				// Header.
				ui.Row().Style(s.Width(s.Fill), s.Height(42), s.NoShrink(true), s.Padding(0, 14), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.Text(t.SettingsTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
					iconButton(icons().close, t.Close, smallIconBtnSt, 15, func() { st.SettingsOpen.Set(false) })
				})

				// Body: left nav rail + scrollable right panel.
				ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					// Left navigation column.
					ui.Column().Style(s.Width(164), s.NoShrink(true), s.Height(s.Fill), s.Padding(10, 8), s.Gap(2), s.Background(s.Palette.Surface), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border)).Children(func() {
						navItems := []struct {
							id    string
							label string
						}{
							{SettingsTabVault, t.SettingsNavVault},
							{SettingsTabAppearance, t.SettingsNavAppearance},
							{SettingsTabAI, t.SettingsNavAI},
							{SettingsTabSync, t.SettingsNavSync},
							{SettingsTabExport, t.SettingsNavExport},
							{SettingsTabGC, t.SettingsNavGC},
						}
						for _, item := range navItems {
							it := item
							stAttr := settingsNavItemSt
							if activeTab == it.id {
								stAttr = s.Of(settingsNavItemSt, settingsNavActiveSt)
							}
							ui.Row().
								Style(stAttr).
								Role(ui.RoleButton).
								Label(it.label).
								Focusable().
								OnClick(func() {
									st.SettingsTab.Set(it.id)
									if it.id == SettingsTabExport {
										_, _ = st.RefreshTypstStatus(context.Background())
									}
								}).
								Children(func() {
									ui.Text(it.label).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))
								})
						}
					})

					// Right scrollable panel.
					ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(18, 22), s.Gap(12)).Children(func() {
							switch activeTab {
							case SettingsTabAI:
								aiSettingsContentView(st)

							case SettingsTabSync:
								ui.Text(t.WebDAVSectionTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(t.WebDAVURLLabel).Style(fieldLabelSt)
									ui.TextInput(st.WebDAVURLInput).Placeholder("https://dav.example.com/guta").Style(s.Width(s.Fill))
								})
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(t.WebDAVUserLabel).Style(fieldLabelSt)
									ui.TextInput(st.WebDAVUsernameInput).Style(s.Width(s.Fill))
								})
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(t.WebDAVPasswordLabel).Style(fieldLabelSt)
									ui.TextInput(st.WebDAVPasswordInput).Password(true).Style(s.Width(s.Fill))
								})
								ui.Row().Style(s.Gap(8)).Children(func() {
									ui.PrimaryButton(t.WebDAVSaveBtn).OnClick(st.SaveWebDAVFromUI)
									ui.Button(t.WebDAVConfirmBtn).OnClick(st.ConfirmWebDAVBindFromUI)
								})
								ui.Toggle(st.SyncAllOffline, t.SyncAllOfflineToggle).OnChange(func() {
									st.SetSyncAllOfflineFromUI(st.SyncAllOffline.Peek())
								})
								ui.Text(t.SyncAllOfflineHint).Style(fieldHintSt)
								ui.Text(st.SyncStatusLabel).Style(fieldHintSt)

							case SettingsTabExport:
								ui.Text(t.TypstSectionTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
								ui.Text(st.TypstStatusText).Style(fieldHintSt)
								ui.Text(st.TypstGuidance).Style(fieldHintSt)
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(t.TypstBinLabel).Style(fieldLabelSt)
									ui.TextInput(st.TypstBinPathInput).Placeholder(t.TypstBinHint).Style(s.Width(s.Fill))
								})
								ui.Row().Style(s.Gap(8)).Children(func() {
									ui.PrimaryButton(t.TypstSaveBtn).OnClick(st.SetTypstBinPathFromInput)
									ui.Button(t.TypstProbeBtn).OnClick(func() {
										_, _ = st.RefreshTypstStatus(context.Background())
									})
									ui.Button(t.TypstDownloadBtn).OnClick(st.OpenTypstDownload)
								})

							case SettingsTabGC:
								ui.Text(t.GCSectionTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
								ui.Text(t.GCSectionDesc).Style(fieldHintSt)
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(t.GCSafetyDaysLabel).Style(fieldLabelSt)
									ui.TextInput(st.AssetGCSafetyDaysInput).Style(s.Width(160))
								})
								ui.Row().Style(s.Gap(8)).Children(func() {
									ui.PrimaryButton(t.GCSaveDaysBtn).OnClick(st.SaveAssetGCSafetyDaysFromUI)
									ui.Button(t.GCCleanupBtn).OnClick(st.CleanupAssetsFromUI)
								})
								ui.Text(st.AssetGCReport).Style(fieldHintSt)

							case SettingsTabAppearance:
								ui.Text(t.AppearanceSectionTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text(t.LanguageLabel).Style(fieldLabelSt)
									ui.Text(t.LanguageDesc).Style(fieldHintSt)
									curLocale := st.Locale.Get()
									ui.Row().Style(s.Gap(8)).Children(func() {
										zhBtn := compactChipSt
										enBtn := compactChipSt
										if curLocale != LocaleEN {
											zhBtn = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
										} else {
											enBtn = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
										}
										ui.Button(t.LanguageZH).Style(s.Of(zhBtn, s.Padding(6, 12), s.FontSize(12))).OnClick(func() {
											st.SetLocale(LocaleZH)
										})
										ui.Button(t.LanguageEN).Style(s.Of(enBtn, s.Padding(6, 12), s.FontSize(12))).OnClick(func() {
											st.SetLocale(LocaleEN)
										})
									})
								})

								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 0), s.Background(s.Palette.Border))

								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text(t.ThemeLabel).Style(fieldLabelSt)
									ui.Text(t.ThemeDesc).Style(fieldHintSt)
									curTheme := st.ThemeMode.Get()
									ui.Row().Style(s.Gap(8)).Children(func() {
										modes := []struct {
											id    string
											label string
										}{
											{ThemeModeSystem, t.ThemeSystem},
											{ThemeModeLight, t.ThemeLight},
											{ThemeModeDark, t.ThemeDark},
										}
										for _, m := range modes {
											mode := m
											btnSt := compactChipSt
											if curTheme == mode.id {
												btnSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
											}
											ui.Button(mode.label).Style(s.Of(btnSt, s.Padding(6, 12), s.FontSize(12))).OnClick(func() {
												st.SetThemeMode(mode.id)
											})
										}
									})
								})

								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 0), s.Background(s.Palette.Border))

								ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
									ui.Text(t.ThemeGalleryTitle).Style(fieldLabelSt)
									ui.Text(t.ThemeGalleryDesc).Style(fieldHintSt)
									themes := st.AvailableThemes.Get()
									curLocale := st.Locale.Get()
									curMode := st.ThemeMode.Get()
									curThemeID := st.ThemeID.Get()
									lightPair := st.LightThemeID.Get()
									darkPair := st.DarkThemeID.Get()

									ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
										if curMode == ThemeModeSystem {
											lightName := st.resolveThemeByID(lightPair, ThemeModeLight).DisplayName(curLocale)
											darkName := st.resolveThemeByID(darkPair, ThemeModeDark).DisplayName(curLocale)
											ui.Text(fmt.Sprintf(t.ThemeSystemPairHintFmt, lightName, darkName)).Style(
												s.FontSize(12),
												s.TextColor(s.Palette.TextMuted),
												s.Padding(6, 10),
												s.Radius(6),
												s.Background(s.Palette.Surface),
												s.BorderWidth(1),
												s.BorderColor(s.Palette.Border),
											)
										}
										for _, th := range themes {
											item := th
											isSingleActive := curMode != ThemeModeSystem && curThemeID == item.ID
											isLightPair := curMode == ThemeModeSystem && item.ID == lightPair
											isDarkPair := curMode == ThemeModeSystem && item.ID == darkPair
											cardSt := s.Of(
												s.Width(s.Fill),
												s.Padding(8, 10),
												s.Gap(10),
												s.Align(s.Center),
												s.Radius(8),
												s.Background(s.Palette.Surface),
												s.BorderWidth(1),
												s.BorderColor(s.Palette.Border),
											)
											// Only highlight a single card when explicitly active so two
											// paired system themes never look simultaneously "enabled".
											if isSingleActive {
												cardSt = s.Of(cardSt, s.BorderColor(s.Palette.Accent))
											}
											ui.Row().Style(cardSt).Children(func() {
												// Color swatch dots.
												ui.Row().Style(s.Gap(3), s.NoShrink(true), s.Align(s.Center)).Children(func() {
													for _, col := range []string{
														item.Tokens.Background,
														item.Tokens.Surface,
														item.Tokens.Text,
														item.Tokens.Accent,
													} {
														ui.Box().Style(
															s.Width(14),
															s.Height(14),
															s.Radius(7),
															s.Background(styleColor(col, "#888888")),
															s.BorderWidth(1),
															s.BorderColor(s.Palette.Border),
														)
													}
												})

												ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
													ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
														ui.Text(item.DisplayName(curLocale)).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
														badge := t.ThemeBuiltinBadge
														if !item.Builtin {
															badge = t.ThemeCustomBadge
														}
														ui.Text(badge).Style(s.FontSize(10), s.Padding(1, 5), s.Radius(4), s.Background(s.Palette.Background), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
														if isSingleActive {
															ui.Text(t.ThemeActiveBadge).Style(s.FontSize(10), s.Padding(1, 5), s.Radius(4), s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent), s.NoShrink(true))
														} else if isLightPair {
															ui.Text(t.ThemeLightPairBadge).Style(s.FontSize(10), s.Padding(1, 5), s.Radius(4), s.Background(s.Palette.Background), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
														} else if isDarkPair {
															ui.Text(t.ThemeDarkPairBadge).Style(s.FontSize(10), s.Padding(1, 5), s.Radius(4), s.Background(s.Palette.Background), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
														}
													})
													modeTag := t.ThemeLight
													if item.Mode == ThemeModeDark {
														modeTag = t.ThemeDark
													}
													ui.Text(modeTag + " · " + item.ID).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
												})

												ui.Row().Style(s.Gap(4), s.NoShrink(true), s.Align(s.Center)).Children(func() {
													if !isSingleActive {
														ui.Button(t.AIProviderUse).Style(compactChipSt).OnClick(func() {
															_ = st.SelectTheme(item.ID)
														})
													}
													if curMode == ThemeModeSystem {
														if item.Mode == ThemeModeLight && !isLightPair {
															ui.Button(t.ThemeSetLightPair).Style(compactChipSt).OnClick(func() {
																_ = st.SelectThemeForMode(item.ID)
															})
														} else if item.Mode == ThemeModeDark && !isDarkPair {
															ui.Button(t.ThemeSetDarkPair).Style(compactChipSt).OnClick(func() {
																_ = st.SelectThemeForMode(item.ID)
															})
														}
													}
													if !item.Builtin {
														ui.Button(t.ThemeDeleteBtn).Style(s.Of(compactChipSt, s.TextColor(s.Palette.Danger))).OnClick(func() {
															_ = st.DeleteCustomTheme(item.ID)
														})
													}
												})
											})
										}
									})
								})

								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 0), s.Background(s.Palette.Border))

								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text(t.ThemeCustomSection).Style(fieldLabelSt)
									ui.Text(t.ThemeCustomDesc).Style(fieldHintSt)
									if dir := st.CustomThemesDir(); dir != "" {
										ui.Text(fmt.Sprintf(t.ThemeDirLabelFmt, dir)).Style(fieldHintSt)
									}
									ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
										ui.PrimaryButton(t.ThemeImportBtn).OnClick(st.ImportCustomThemeWithPicker)
										ui.Button(t.ThemeExportTplBtn).OnClick(st.ExportThemeTemplateWithPicker)
										ui.Button(t.ThemeOpenDirBtn).OnClick(st.OpenThemesDir)
										ui.Button(t.ThemeReloadBtn).OnClick(st.ReloadThemes)
									})
									if warn := st.ThemeWarning.Get(); warn != "" {
										ui.Text(warn).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
									}
								})

							default: // SettingsTabVault
								ui.Text(t.SettingsNavVault).Style(s.FontSize(15), s.FontWeight(s.Semibold))
								ui.Text(t.VaultSectionDesc).Style(fieldHintSt)

								ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
									ui.PrimaryButton(t.VaultOpenOtherBtn).OnClick(st.OpenVaultWithPicker)
									ui.Button(t.VaultCreateOtherBtn).OnClick(st.CreateVaultWithPicker)
								})

								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text(t.VaultRecentTitle).Style(fieldLabelSt)
									activePath := filepath.Clean(strings.TrimSpace(st.VaultPath.Get()))
									vaults := st.RecentVaults.Get()
									if len(vaults) == 0 {
										ui.Text(t.VaultRecentEmpty).Style(fieldHintSt)
									} else {
										for _, v := range vaults {
											entry := v
											isActive := activePath != "" && activePath != "." && filepath.Clean(entry.Root) == activePath
											rowSt := s.Of(
												s.Width(s.Fill),
												s.Padding(8, 10),
												s.Gap(8),
												s.Align(s.Center),
												s.Radius(6),
												s.Background(s.Palette.Surface),
												s.BorderWidth(1),
												s.BorderColor(s.Palette.Border),
											)
											if isActive {
												rowSt = s.Of(rowSt, s.BorderColor(s.Palette.Accent))
											}
											ui.Row().Style(rowSt).Children(func() {
												ui.Icon(icons().vault).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(s.Palette.Accent))
												ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
													ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
														ui.Text(entry.Name).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
														if isActive {
															ui.Text(t.VaultActiveBadge).Style(s.FontSize(10), s.Padding(1, 5), s.Radius(4), s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent), s.NoShrink(true))
														}
													})
													ui.Text(entry.Root).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
												})
												if !isActive {
													ui.Button(t.VaultSwitchBtn).Style(compactChipSt).OnClick(func() {
														st.SwitchVaultFromUI(entry.Root)
													})
												}
												ui.Button(t.VaultRemoveBtn).Style(s.Of(compactChipSt, s.TextColor(s.Palette.TextMuted))).OnClick(func() {
													_ = st.RemoveRecentVault(entry.Root)
												})
											})
										}
									}
								})

								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 0), s.Background(s.Palette.Border))

								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(t.VaultPathLabel).Style(fieldLabelSt)
									ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
										ui.TextInput(st.VaultPathInput).Placeholder(t.VaultPathHint).Style(s.Grow(1), s.MinWidth(0))
										ui.Button(t.Browse).OnClick(st.BrowseVaultPath)
									})
								})
								ui.Row().Style(s.Gap(8)).Children(func() {
									ui.PrimaryButton(t.CreateVaultBtn).OnClick(st.CreateVaultFromInput)
									ui.Button(t.SwitchVaultBtn).OnClick(st.SwitchVaultFromInput)
								})
							}
						})
					})
				})
			})
		})
	})
}

func conflictsDialogView(st *ShellState) {
	ui.Column().Style(s.Width(520), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Text(t.ConflictsTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(t.ConflictsDesc).Style(mutedSt)
			ui.For(st.SyncConflicts, func(c websync.Conflict) string { return c.ID }, func(c websync.Conflict) {
				conflict := c
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Textf("%s: %s (%s)", conflict.NodeID, conflict.Kind, conflict.CreatedAt.UTC().Format(time.RFC3339)).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					if !conflict.Resolved {
						ui.Button(t.OpenMerge).Style(compactChipSt).OnClick(func() {
							st.OpenConflictMergeFromUI(conflict.ID)
						})
					}
				})
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(t.SyncNow).OnClick(st.SyncNowFromUI)
				ui.PrimaryButton(t.Close).OnClick(func() { st.ConflictsOpen.Set(false) })
			})
		})
	})
}

func conflictMergeDialogView(st *ShellState) {
	ui.Column().Style(s.Width(520), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			panel := st.ConflictMergePanel.Get()
			if panel == nil {
				return
			}
			t := st.T()
			ui.Text(t.ConflictMergeTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Textf("%s (%s)", panel.NodeTitle, panel.Kind).Style(mutedSt)
			if panel.RemoteDeleted {
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.PrimaryButton(t.KeepLocal).OnClick(st.ConfirmConflictMergeFromUI)
					ui.Button(t.AcceptRemoteDelete).OnClick(st.AcceptRemoteDeleteFromUI)
					ui.Button(t.Cancel).OnClick(st.CancelConflictMergeFromUI)
				})
			} else {
				for _, row := range conflictFieldRows(panel) {
					field := row
					localMark, remoteMark := "", ""
					switch field.Choice {
					case app.ChoiceLocal:
						localMark = " ✓"
					case app.ChoiceRemote:
						remoteMark = " ✓"
					}
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Textf("%s: %s | %s", field.Label, field.Local, field.Remote).Style(mutedSt, s.Grow(1), s.MinWidth(0))
						ui.Button("Local" + localMark).Style(compactChipSt).OnClick(func() {
							st.SetConflictChoiceFromUI(field.Key, string(app.ChoiceLocal))
						})
						ui.Button("Remote" + remoteMark).Style(compactChipSt).OnClick(func() {
							st.SetConflictChoiceFromUI(field.Key, string(app.ChoiceRemote))
						})
					})
				}
				if panel.File != nil && panel.File.PayloadConflict && panel.File.Local != nil && panel.File.Remote != nil {
					ui.Textf("PDF/文件原文件元信息对比: %s (%d B, %s) | %s (%d B, %s)",
						panel.File.Local.Filename, panel.File.Local.ByteSize, shortPDFSHA(panel.File.Local.SHA256),
						panel.File.Remote.Filename, panel.File.Remote.ByteSize, shortPDFSHA(panel.File.Remote.SHA256),
					).Style(mutedSt, s.SingleLine(true))
				}
				if panel.File != nil && panel.File.AnnotationsMerge != nil {
					merge := panel.File.AnnotationsMerge
					ui.Textf("PDF 批注 Sidecar 合并: local=%d remote=%d merged=%d conflicts=%d",
						merge.LocalCount, merge.RemoteCount, merge.MergedCount, len(merge.Conflicts),
					).Style(mutedSt)
					for _, item := range merge.Conflicts {
						conflictKey := item.Kind + ":" + item.ID
						localMark, remoteMark := "", ""
						switch panel.AnnotationChoices[conflictKey] {
						case app.ChoiceLocal:
							localMark = " ✓"
						case app.ChoiceRemote:
							remoteMark = " ✓"
						}
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Textf("%s %s", item.Kind, item.ID).Style(mutedSt, s.Grow(1), s.MinWidth(0))
							ui.Button("Local" + localMark).Style(compactChipSt).OnClick(func() {
								st.SetConflictAnnotationChoiceFromUI(conflictKey, string(app.ChoiceLocal))
							})
							ui.Button("Remote" + remoteMark).Style(compactChipSt).OnClick(func() {
								st.SetConflictAnnotationChoiceFromUI(conflictKey, string(app.ChoiceRemote))
							})
						})
					}
				}
				ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
					ui.Button(t.KeepLocal).Style(compactChipSt).OnClick(func() {
						st.ResolveConflictActionFromUI(string(app.ConflictActionKeepLocal))
					})
					ui.Button(t.TakeRemote).Style(compactChipSt).OnClick(func() {
						st.ResolveConflictActionFromUI(string(app.ConflictActionTakeRemote))
					})
					ui.Button(t.SaveAsCopy).Style(compactChipSt).OnClick(func() {
						st.ResolveConflictActionFromUI(string(app.ConflictActionSaveAsCopy))
					})
				})
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.PrimaryButton(t.ConfirmMerge).OnClick(st.ConfirmConflictMergeFromUI)
					ui.Button(t.Cancel).OnClick(st.CancelConflictMergeFromUI)
				})
			}
			if panel.Error != "" {
				ui.Text(panel.Error).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			}
		})
	})
}

func proposalsDialogView(st *ShellState) {
	ui.Column().Style(s.Width(540), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Text(t.ProposalsTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(t.ProposalsDesc).Style(mutedSt)
			ui.For(st.Proposals, func(p app.Proposal) string { return p.ID }, func(p app.Proposal) {
				prop := p
				staleMark := ""
				if prop.Stale {
					staleMark = " [STALE]"
				}
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Textf("%s (%s)%s", prop.DocTitle, prop.Kind, staleMark).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					ui.Button(t.Review).Style(compactChipSt).OnClick(func() { st.OpenProposalDiffFromUI(prop.ID) })
					ui.Button(t.Accept).Style(compactChipSt).OnClick(func() { st.AcceptProposalFromUI(prop.ID) })
					ui.Button(t.Reject).Style(compactChipSt).OnClick(func() { st.RejectProposalFromUI(prop.ID) })
				})
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.PrimaryButton(t.Close).OnClick(func() { st.ProposalsOpen.Set(false) })
			})
		})
	})
}

func proposalDiffDialogView(st *ShellState) {
	ui.Column().Style(s.Width(500), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			panel := st.ProposalMergePanel.Get()
			if panel == nil {
				return
			}
			t := st.T()
			ui.Text(t.ProposalReviewTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Textf("%s (%s)", panel.DocTitle, panel.Kind).Style(mutedSt)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				if panel.Kind == app.ProposalKindPatch {
					ui.PrimaryButton(t.ConfirmMerge).OnClick(st.ConfirmProposalMergeFromUI)
				}
				ui.Button(t.AcceptProposal).OnClick(func() { st.AcceptProposalFromUI(panel.ProposalID) })
				ui.Button(t.Reject).OnClick(func() { st.RejectProposalFromUI(panel.ProposalID) })
				ui.Button(t.Cancel).OnClick(st.CancelProposalDiffFromUI)
			})
		})
	})
}

func importDialogView(st *ShellState) {
	ui.Column().Style(s.Width(480), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Text(t.ImportTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(t.ImportDesc).Style(mutedSt)
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.TextInput(st.ImportFilePath).Placeholder("/path/to/file.md").Style(s.Grow(1), s.MinWidth(0))
				ui.Button(t.Browse).OnClick(st.BrowseImportFile)
			})
			ui.Toggle(st.ImportConvertToKDoc, t.ImportConvertOption)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.PrimaryButton(t.ImportBtn).OnClick(st.ImportFromInput)
				ui.Button(t.Close).OnClick(func() { st.ImportDialogOpen.Set(false) })
			})
		})
	})
}

func exportDialogView(st *ShellState) {
	ui.Column().Style(s.Width(500), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Text(t.ExportTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(t.ExportDesc).Style(mutedSt)
			ui.Text(t.ExportOutLabel).Style(fieldLabelSt)
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.TextInput(st.ExportOutPath).Placeholder("/path/to/output").Style(s.Grow(1), s.MinWidth(0))
				ui.Button(t.Browse).OnClick(st.BrowseExportPath)
			})
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for _, f := range app.AllExportFormats {
					format := string(f)
					ui.Button(strings.ToUpper(format)).Style(navItemSt).OnClick(func() {
						st.ExportSelectedFromUI(format)
					})
				}
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(t.Close).OnClick(func() { st.ExportDialogOpen.Set(false) })
			})
		})
	})
}

func restoreDialogView(st *ShellState) {
	ui.Column().Style(s.Width(440), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			prompt := st.RestorePrompt.Get()
			if prompt == nil {
				return
			}
			t := st.T()
			ui.Text(t.RestoreTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Textf("%s / %s", prompt.ParentTitle, prompt.NodeTitle).Style(mutedSt)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.PrimaryButton(t.RestoreAncestors).OnClick(st.ResolveRestoreAncestors)
				ui.Button(t.RestoreToRoot).OnClick(st.ResolveRestoreToRoot)
			})
		})
	})
}

// SyncStatusLabel returns a human-readable localized sync status label.
func (st *ShellState) SyncStatusLabel() string {
	raw := st.SyncStatusText.Get()
	if raw == "" || raw == "Sync: not configured" {
		return st.T().SyncNotConfigured
	}
	return raw
}
