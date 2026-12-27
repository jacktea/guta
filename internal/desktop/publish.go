package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/platform"
	"github.com/jacktea/guta/internal/sitepublish"
	"github.com/jacktea/guta/internal/vault"
)

type publishState struct {
	mu            sync.Mutex
	previewServer *sitepublish.PreviewServer
	urlOpener     func(string) error
	dirOpener     func(string) error
}

func toSiteThemeDefinition(th ThemeDefinition) sitepublish.ThemeDefinition {
	mode := th.Mode
	if mode != ThemeModeDark {
		mode = ThemeModeLight
	}
	tk := sitepublish.CompleteThemeTokens(sitepublish.ThemeTokens{
		Background:     th.Tokens.Background,
		Surface:        th.Tokens.Surface,
		SurfaceHover:   th.Tokens.SurfaceHover,
		SurfacePressed: th.Tokens.SurfacePressed,
		Border:         th.Tokens.Border,
		BorderStrong:   th.Tokens.BorderStrong,
		Canvas:         th.Tokens.Canvas,
		Text:           th.Tokens.Text,
		TextMuted:      th.Tokens.TextMuted,
		Accent:         th.Tokens.Accent,
		AccentHover:    th.Tokens.AccentHover,
		AccentPressed:  th.Tokens.AccentPressed,
		AccentText:     th.Tokens.AccentText,
		InactiveAccent: th.Tokens.InactiveAccent,
		Selection:      th.Tokens.Selection,
		Focus:          th.Tokens.Focus,
		Danger:         th.Tokens.Danger,
		Warning:        th.Tokens.Warning,
		Success:        th.Tokens.Success,
		Scrollbar:      th.Tokens.Scrollbar,
		Link:           th.Tokens.Link,
		QuoteBg:        th.Tokens.QuoteBg,
		QuoteBorder:    th.Tokens.QuoteBorder,
		CodeBg:         th.Tokens.CodeBg,
		CodeBar:        th.Tokens.CodeBar,
		CodeBorder:     th.Tokens.CodeBorder,
		CodeText:       th.Tokens.CodeText,
		CodeMuted:      th.Tokens.CodeMuted,
		TokKw:          th.Tokens.TokKw,
		TokStr:         th.Tokens.TokStr,
		TokNum:         th.Tokens.TokNum,
		TokCom:         th.Tokens.TokCom,
		TokFn:          th.Tokens.TokFn,
		TokKey:         th.Tokens.TokKey,
		TokPun:         th.Tokens.TokPun,
	}, mode)
	return sitepublish.ThemeDefinition{
		ID:          th.ID,
		Name:        th.Name,
		NameZH:      th.NameZH,
		NameEN:      th.NameEN,
		Description: th.Description,
		Mode:        mode,
		Builtin:     th.Builtin,
		Tokens:      tk,
	}
}

func (st *ShellState) resolveSiteTheme(id string) (sitepublish.ThemeDefinition, bool) {
	if st == nil {
		return sitepublish.ThemeDefinition{}, false
	}
	th, ok := st.findThemeByID(id)
	if !ok {
		return sitepublish.ThemeDefinition{}, false
	}
	return toSiteThemeDefinition(th), true
}

func (st *ShellState) previewServer() *sitepublish.PreviewServer {
	st.publishState.mu.Lock()
	defer st.publishState.mu.Unlock()
	if st.publishState.previewServer == nil {
		st.publishState.previewServer = sitepublish.NewPreviewServer()
	}
	return st.publishState.previewServer
}

// StopSitePreview stops the local static site preview server if it is running.
func (st *ShellState) StopSitePreview(ctx context.Context) error {
	if st == nil {
		return nil
	}
	srv := st.previewServer()
	err := srv.Stop(ctx)
	st.publish(func() {
		st.PublishPreviewRunning.Set(srv.Running())
		st.PublishPreviewURL.Set(srv.URL())
		st.PublishPreviewDir.Set(srv.Dir())
	})
	return err
}

func (st *ShellState) defaultPublishConfigFromDesktop() sitepublish.PublishConfig {
	cfg := sitepublish.DefaultPublishConfig()
	if st == nil {
		return cfg
	}
	prefs := st.currentResolvedPreferences()
	if prefs.locale == LocaleEN {
		cfg.Locale = "en"
	} else {
		cfg.Locale = "zh"
	}
	switch prefs.mode {
	case ThemeModeLight, ThemeModeDark, ThemeModeSystem:
		cfg.ThemeMode = prefs.mode
	}
	if strings.TrimSpace(prefs.light.ID) != "" {
		cfg.LightThemeID = prefs.light.ID
	}
	if strings.TrimSpace(prefs.dark.ID) != "" {
		cfg.DarkThemeID = prefs.dark.ID
	}
	cfg.Normalize()
	return cfg
}

func parseExcludeTagsInput(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == '\n' || r == ';'
	})
	return sitepublish.NormalizeTags(parts)
}

func (st *ShellState) applyPublishConfigToSignals(cfg sitepublish.PublishConfig) {
	cfg.Normalize()
	st.publish(func() {
		st.PublishTitle.Set(cfg.Title)
		st.PublishSubtitle.Set(cfg.Subtitle)
		st.PublishLocale.Set(cfg.Locale)
		st.PublishThemeMode.Set(cfg.ThemeMode)
		st.PublishLightThemeID.Set(cfg.LightThemeID)
		st.PublishDarkThemeID.Set(cfg.DarkThemeID)
		st.PublishRootNodeID.Set(cfg.RootNodeID)
		st.PublishHomeNodeID.Set(cfg.HomeNodeID)
		st.PublishExcludeTags.Set(strings.Join(cfg.ExcludeTags, ", "))
		st.PublishIncludePDFAnnotations.Set(cfg.IncludePDFAnnotations)
		st.PublishOutputDir.Set(cfg.OutputDir)
	})
}

func (st *ShellState) publishConfigFromSignals() sitepublish.PublishConfig {
	cfg := sitepublish.PublishConfig{
		Title:                 st.PublishTitle.Peek(),
		Subtitle:              st.PublishSubtitle.Peek(),
		Locale:                st.PublishLocale.Peek(),
		ThemeMode:             st.PublishThemeMode.Peek(),
		LightThemeID:          st.PublishLightThemeID.Peek(),
		DarkThemeID:           st.PublishDarkThemeID.Peek(),
		RootNodeID:            st.PublishRootNodeID.Peek(),
		HomeNodeID:            st.PublishHomeNodeID.Peek(),
		ExcludeTags:           parseExcludeTagsInput(st.PublishExcludeTags.Peek()),
		IncludePDFAnnotations: st.PublishIncludePDFAnnotations.Peek(),
		OutputDir:             st.PublishOutputDir.Peek(),
	}
	cfg.Normalize()
	return cfg
}

// LoadPublishDialogConfig loads <VaultRoot>/.vault/publish_config.json into
// the dialog signals. When no config file exists yet, desktop locale and
// paired light/dark theme settings are inherited as defaults.
func (st *ShellState) LoadPublishDialogConfig(ctx context.Context) error {
	if st == nil || st.app == nil {
		return app.ErrNoActiveVault
	}
	v := st.app.ActiveVault()
	if v == nil {
		st.applyPublishConfigToSignals(st.defaultPublishConfigFromDesktop())
		return app.ErrNoActiveVault
	}
	cfgPath := sitepublish.PublishConfigPath(v.Root())
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		st.applyPublishConfigToSignals(st.defaultPublishConfigFromDesktop())
		return nil
	} else if err != nil {
		return err
	}
	cfg, err := st.app.LoadPublishConfig(ctx)
	if err != nil {
		return err
	}
	st.applyPublishConfigToSignals(cfg)
	return nil
}

// SavePublishDialogConfig normalizes, validates, and saves the dialog config
// to <VaultRoot>/.vault/publish_config.json.
func (st *ShellState) SavePublishDialogConfig(ctx context.Context) error {
	if st == nil || st.app == nil {
		return app.ErrNoActiveVault
	}
	cfg := st.publishConfigFromSignals()
	if err := st.app.SavePublishConfig(ctx, cfg); err != nil {
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return err
	}
	st.applyPublishConfigToSignals(cfg)
	st.publish(func() { st.PublishError.Set("") })
	return nil
}

// OpenPublishDialog opens the static site publish dialog and loads config.
func (st *ShellState) OpenPublishDialog() {
	if st == nil {
		return
	}
	st.publish(func() {
		st.PublishError.Set("")
		st.PublishConfirmForceOpen.Set(false)
	})
	if err := st.LoadPublishDialogConfig(context.Background()); err != nil && !errors.Is(err, app.ErrNoActiveVault) {
		st.publish(func() { st.PublishError.Set(err.Error()) })
	}
	st.syncPreviewSignals()
	st.publish(func() { st.PublishDialogOpen.Set(true) })
}

func (st *ShellState) syncPreviewSignals() {
	srv := st.previewServer()
	st.publish(func() {
		st.PublishPreviewRunning.Set(srv.Running())
		st.PublishPreviewURL.Set(srv.URL())
		st.PublishPreviewDir.Set(srv.Dir())
	})
}

func (st *ShellState) buildSiteForDir(ctx context.Context, cfg sitepublish.PublishConfig, outDir string, force, saveConfig bool, confirmAction string) (*sitepublish.PublishReport, error) {
	st.publish(func() {
		st.PublishRunning.Set(true)
		st.PublishError.Set("")
		st.PublishProgressText.Set("prepare")
	})
	defer func() {
		st.publish(func() { st.PublishRunning.Set(false) })
	}()

	report, err := st.app.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    cfg,
		OutputDir: outDir,
		Force:     force,
	}, func(p app.PublishProgress) {
		st.publish(func() { st.PublishProgressText.Set(p.Message) })
	})
	if err != nil {
		if errors.Is(err, sitepublish.ErrNonEmptyTargetDir) && !force && confirmAction != "" {
			st.publish(func() {
				st.PublishConfirmForceDir.Set(outDir)
				st.PublishConfirmForceAction.Set(confirmAction)
				st.PublishConfirmForceOpen.Set(true)
			})
			return nil, err
		}
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return nil, err
	}
	if saveConfig {
		if err := st.app.SavePublishConfig(ctx, cfg); err != nil {
			st.publish(func() { st.PublishError.Set(err.Error()) })
			st.setStatusError(err)
			return nil, err
		}
		st.applyPublishConfigToSignals(cfg)
	}
	st.publish(func() {
		st.PublishConfirmForceOpen.Set(false)
		st.PublishReport.Set(report)
		st.PublishError.Set("")
		st.PublishProgressText.Set("")
	})
	return report, nil
}

// PublishStaticSite publishes the active vault to the configured output directory
// and persists the dialog config only after the build succeeds. When the target
// directory is non-empty without a Guta manifest and force is false, it opens
// the secondary confirmation dialog without modifying publish_config.json and
// returns ErrNonEmptyTargetDir.
func (st *ShellState) PublishStaticSite(ctx context.Context, force bool) (*sitepublish.PublishReport, error) {
	if st == nil || st.app == nil {
		return nil, app.ErrNoActiveVault
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := st.publishConfigFromSignals()
	outDir := strings.TrimSpace(cfg.OutputDir)
	if outDir == "" {
		err := errors.New("desktop: publish output directory is empty")
		st.publish(func() { st.PublishError.Set(err.Error()) })
		return nil, err
	}
	return st.buildSiteForDir(ctx, cfg, outDir, force, true, "publish")
}

// ConfirmForcePublish executes the pending publish or preview action with
// Force=true after explicit user confirmation on a non-empty directory.
func (st *ShellState) ConfirmForcePublish(ctx context.Context) (*sitepublish.PublishReport, error) {
	if st == nil {
		return nil, app.ErrNoActiveVault
	}
	action := st.PublishConfirmForceAction.Peek()
	dir := strings.TrimSpace(st.PublishConfirmForceDir.Peek())
	st.publish(func() { st.PublishConfirmForceOpen.Set(false) })
	if dir != "" {
		st.publish(func() { st.PublishOutputDir.Set(dir) })
	}
	report, err := st.PublishStaticSite(ctx, true)
	if err != nil {
		return nil, err
	}
	if action == "preview" {
		_, perr := st.startPreviewForDir(dir, true)
		if perr != nil {
			return report, perr
		}
	}
	return report, nil
}

// startPreviewForDir starts the local loopback preview server for dir and
// optionally opens it in the system default browser.
func (st *ShellState) startPreviewForDir(dir string, openBrowser bool) (string, error) {
	srv := st.previewServer()
	url, err := srv.Start(dir, 0)
	if err != nil {
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return "", err
	}
	st.publish(func() {
		st.PublishPreviewRunning.Set(srv.Running())
		st.PublishPreviewURL.Set(url)
		st.PublishPreviewDir.Set(srv.Dir())
		st.PublishError.Set("")
	})
	if openBrowser {
		if err := st.openPreviewURL(url); err != nil {
			st.setStatusError(err)
			return url, err
		}
	}
	return url, nil
}

func (st *ShellState) openPreviewURL(rawURL string) error {
	st.publishState.mu.Lock()
	opener := st.publishState.urlOpener
	st.publishState.mu.Unlock()
	if opener != nil {
		return opener(rawURL)
	}
	return platform.OpenExternalURL(rawURL)
}

func (st *ShellState) openDir(dir string) error {
	st.publishState.mu.Lock()
	opener := st.publishState.dirOpener
	st.publishState.mu.Unlock()
	if opener != nil {
		return opener(dir)
	}
	return openLocalDir(dir)
}

// SetPublishURLOpener overrides the browser opener used for local site preview (for tests).
func (st *ShellState) SetPublishURLOpener(fn func(string) error) {
	if st == nil {
		return
	}
	st.publishState.mu.Lock()
	st.publishState.urlOpener = fn
	st.publishState.mu.Unlock()
}

// SetPublishDirOpener overrides the file manager opener used for the output directory (for tests).
func (st *ShellState) SetPublishDirOpener(fn func(string) error) {
	if st == nil {
		return
	}
	st.publishState.mu.Lock()
	st.publishState.dirOpener = fn
	st.publishState.mu.Unlock()
}

// PreviewCacheDir returns <VaultRoot>/.vault/cache/site-preview for zero-config previews.
func PreviewCacheDir(vaultRoot string) string {
	return filepath.Join(strings.TrimSpace(vaultRoot), ".vault", "cache", "site-preview")
}

// StartSitePreview starts the loopback preview server according to spec §7.3:
//   - If output_dir is set and already contains a valid .guta-site-manifest.json,
//     it serves that directory directly without rebuilding.
//   - If output_dir is empty, it builds into <VaultRoot>/.vault/cache/site-preview/
//     and serves that cache directory.
//   - If output_dir is set but does not yet hold a valid site manifest, it builds
//     into output_dir first (triggering the non-empty confirmation dialog if needed).
func (st *ShellState) StartSitePreview(ctx context.Context, openBrowser bool) (string, error) {
	if st == nil || st.app == nil {
		return "", app.ErrNoActiveVault
	}
	if ctx == nil {
		ctx = context.Background()
	}
	v := st.app.ActiveVault()
	if v == nil {
		st.publish(func() { st.PublishError.Set(app.ErrNoActiveVault.Error()) })
		return "", app.ErrNoActiveVault
	}

	cfg := st.publishConfigFromSignals()
	outDir := strings.TrimSpace(cfg.OutputDir)

	if outDir != "" {
		manifest, merr := sitepublish.ReadManifest(outDir)
		if merr == nil && manifest != nil {
			return st.startPreviewForDir(outDir, openBrowser)
		}
		// Not yet published (or invalid manifest): build into outDir first.
		if _, err := st.buildSiteForDir(ctx, cfg, outDir, false, true, "preview"); err != nil {
			return "", err
		}
		return st.startPreviewForDir(outDir, openBrowser)
	}

	// Zero-config preview: build into <VaultRoot>/.vault/cache/site-preview/.
	cacheDir := PreviewCacheDir(v.Root())
	if _, err := st.buildSiteForDir(ctx, cfg, cacheDir, true, false, ""); err != nil {
		return "", err
	}
	return st.startPreviewForDir(cacheDir, openBrowser)
}

// RebuildAndPreview always rebuilds the static site before starting (or
// refreshing) the loopback preview server, regardless of whether output_dir
// already contains a valid .guta-site-manifest.json.
func (st *ShellState) RebuildAndPreview(ctx context.Context, openBrowser bool) (string, error) {
	if st == nil || st.app == nil {
		return "", app.ErrNoActiveVault
	}
	if ctx == nil {
		ctx = context.Background()
	}
	v := st.app.ActiveVault()
	if v == nil {
		st.publish(func() { st.PublishError.Set(app.ErrNoActiveVault.Error()) })
		return "", app.ErrNoActiveVault
	}

	cfg := st.publishConfigFromSignals()
	outDir := strings.TrimSpace(cfg.OutputDir)
	if outDir != "" {
		if _, err := st.buildSiteForDir(ctx, cfg, outDir, false, true, "preview"); err != nil {
			return "", err
		}
		return st.startPreviewForDir(outDir, openBrowser)
	}

	cacheDir := PreviewCacheDir(v.Root())
	if _, err := st.buildSiteForDir(ctx, cfg, cacheDir, true, false, ""); err != nil {
		return "", err
	}
	return st.startPreviewForDir(cacheDir, openBrowser)
}

// OpenSitePreviewInBrowser opens the currently running preview URL in the OS browser.
func (st *ShellState) OpenSitePreviewInBrowser() error {
	if st == nil {
		return nil
	}
	u := st.previewServer().URL()
	if u == "" {
		return errors.New("desktop: site preview server is not running")
	}
	if err := st.openPreviewURL(u); err != nil {
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return err
	}
	return nil
}

// OpenPublishOutputDir opens the configured output directory (or active preview
// directory when output_dir is blank) in the OS file manager.
func (st *ShellState) OpenPublishOutputDir() error {
	if st == nil {
		return nil
	}
	dir := strings.TrimSpace(st.PublishOutputDir.Peek())
	if dir == "" {
		dir = strings.TrimSpace(st.previewServer().Dir())
	}
	if dir == "" {
		if v := st.app.ActiveVault(); v != nil {
			dir = PreviewCacheDir(v.Root())
		}
	}
	if dir == "" {
		return errors.New("desktop: publish output directory is empty")
	}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			msg := fmt.Sprintf(textsForLocale(st.Locale.Peek()).PublishOutputDirMissingFmt, dir)
			err = fmt.Errorf("desktop: publish output directory %q does not exist", dir)
			st.publish(func() { st.PublishError.Set(msg) })
			st.setStatus(msg)
			return err
		}
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return err
	}
	if !info.IsDir() {
		err = fmt.Errorf("desktop: publish output path %q is not a directory", dir)
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return err
	}
	if err := st.openDir(dir); err != nil {
		st.publish(func() { st.PublishError.Set(err.Error()) })
		st.setStatusError(err)
		return err
	}
	return nil
}

func openLocalDirCommand(goos, dir string) (string, []string, error) {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if !filepath.IsAbs(clean) {
		return "", nil, fmt.Errorf("desktop: directory path %q must be absolute", dir)
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", nil, fmt.Errorf("desktop: stat directory: %w", err)
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("desktop: path %q is not a directory", clean)
	}
	switch goos {
	case "darwin":
		return "open", []string{clean}, nil
	case "windows":
		return "explorer", []string{clean}, nil
	case "linux":
		return "xdg-open", []string{clean}, nil
	default:
		return "", nil, errors.New("desktop: opening directories is unsupported on this OS")
	}
}

func openLocalDir(dir string) error {
	bin, args, err := openLocalDirCommand(runtime.GOOS, dir)
	if err != nil {
		return err
	}
	if err := exec.Command(bin, args...).Start(); err != nil {
		return fmt.Errorf("desktop: open directory: %w", err)
	}
	return nil
}

// BrowsePublishOutputDir opens the native folder picker for the publish output directory.
func (st *ShellState) BrowsePublishOutputDir() {
	if st == nil {
		return
	}
	if st.FolderPicker == nil {
		st.setStatus("No native folder picker configured")
		return
	}
	defaultPath := strings.TrimSpace(st.PublishOutputDir.Peek())
	if defaultPath == "" {
		defaultPath = strings.TrimSpace(st.VaultPath.Peek())
	}
	title := textsForLocale(st.Locale.Peek()).PublishOutputDirLabel
	go func() {
		chosen, err := st.FolderPicker(title, defaultPath)
		if err != nil {
			st.setStatusError(err)
			return
		}
		if strings.TrimSpace(chosen) != "" {
			st.publish(func() {
				st.PublishOutputDir.Set(strings.TrimSpace(chosen))
				st.PublishError.Set("")
			})
		}
	}()
}

func formatPublishBytes(b int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func (st *ShellState) themeIDsForMode(mode string) []string {
	var ids []string
	for _, th := range st.AvailableThemes.Get() {
		if th.Mode == mode {
			ids = append(ids, th.ID)
		}
	}
	if len(ids) == 0 {
		if mode == ThemeModeDark {
			return []string{ThemeIDObsidianDark}
		}
		return []string{ThemeIDObsidianLight}
	}
	return ids
}

func (st *ShellState) themeOptionLabel(id, mode string) string {
	loc := st.Locale.Get()
	for _, th := range st.AvailableThemes.Get() {
		if th.ID == id {
			label := th.DisplayName(loc)
			if !th.Builtin {
				return label + " *"
			}
			return label
		}
	}
	return id
}

func publishNodeOptions(items []TreeItem, docsOnly bool) ([]string, map[string]string) {
	ids := []string{""}
	labels := map[string]string{}
	for _, it := range items {
		if docsOnly && it.Kind != vault.NodeKindDocument {
			continue
		}
		ids = append(ids, it.ID)
		indent := strings.Repeat("  ", it.Depth)
		labels[it.ID] = indent + it.Title
	}
	return ids, labels
}

func publishDialogView(st *ShellState) {
	ic := icons()
	ui.Column().Style(s.Width(s.Fill), s.MaxHeight(640), s.Gap(0)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			// Header.
			ui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(12, 16),
				s.Align(s.Center),
				s.Gap(8),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.Icon(ic.globe).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(s.Palette.Accent))
				ui.Text(t.PublishDialogTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
				iconButton(ic.close, t.Close, smallIconBtnSt, 15, func() { st.PublishDialogOpen.Set(false) })
			})

			// Scrollable form + status/report body.
			ui.ScrollView().Style(s.Width(s.Fill), s.Height(460)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(12)).Children(func() {
					ui.Text(t.PublishDialogDesc).Style(fieldHintSt)

					// Title & Subtitle.
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishTitleLabel).Style(fieldLabelSt)
							ui.TextInput(st.PublishTitle).Placeholder(t.PublishTitlePlaceholder).Style(s.Width(s.Fill))
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishSubtitleLabel).Style(fieldLabelSt)
							ui.TextInput(st.PublishSubtitle).Placeholder(t.PublishSubtitlePlaceholder).Style(s.Width(s.Fill))
						})
					})

					// Locale & Default Color Mode.
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishLocaleLabel).Style(fieldLabelSt)
							ui.SelectNamed(st.PublishLocale, []string{"zh", "en"}, func(v string) string {
								if v == "en" {
									return t.PublishLocaleEN
								}
								return t.PublishLocaleZH
							}).Label(t.PublishLocaleLabel).Style(s.Width(s.Fill))
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishThemeModeLabel).Style(fieldLabelSt)
							ui.SelectNamed(st.PublishThemeMode, []string{ThemeModeSystem, ThemeModeLight, ThemeModeDark}, func(v string) string {
								switch v {
								case ThemeModeLight:
									return t.ThemeLight
								case ThemeModeDark:
									return t.ThemeDark
								default:
									return t.ThemeSystem
								}
							}).Label(t.PublishThemeModeLabel).Style(s.Width(s.Fill))
						})
					})

					// Light & Dark Theme Pair (includes built-in 8 + custom themes).
					lightIDs := st.themeIDsForMode(ThemeModeLight)
					darkIDs := st.themeIDsForMode(ThemeModeDark)
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishLightThemeLabel).Style(fieldLabelSt)
							ui.SelectNamed(st.PublishLightThemeID, lightIDs, func(id string) string {
								return st.themeOptionLabel(id, ThemeModeLight)
							}).Label(t.PublishLightThemeLabel).Style(s.Width(s.Fill))
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishDarkThemeLabel).Style(fieldLabelSt)
							ui.SelectNamed(st.PublishDarkThemeID, darkIDs, func(id string) string {
								return st.themeOptionLabel(id, ThemeModeDark)
							}).Label(t.PublishDarkThemeLabel).Style(s.Width(s.Fill))
						})
					})

					// Scope (Root Node) & Home Document.
					tree := st.TreeItems.Get()
					scopeIDs, scopeLabels := publishNodeOptions(tree, false)
					homeIDs, homeLabels := publishNodeOptions(tree, true)
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishScopeLabel).Style(fieldLabelSt)
							ui.SelectNamed(st.PublishRootNodeID, scopeIDs, func(id string) string {
								if id == "" {
									return t.PublishScopeEntireVault
								}
								if lbl, ok := scopeLabels[id]; ok {
									return lbl
								}
								return id
							}).Label(t.PublishScopeLabel).Style(s.Width(s.Fill))
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(t.PublishHomeLabel).Style(fieldLabelSt)
							ui.SelectNamed(st.PublishHomeNodeID, homeIDs, func(id string) string {
								if id == "" {
									return t.PublishHomeAuto
								}
								if lbl, ok := homeLabels[id]; ok {
									return lbl
								}
								return id
							}).Label(t.PublishHomeLabel).Style(s.Width(s.Fill))
						})
					})

					// Exclude tags & PDF annotations toggle.
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(t.PublishExcludeTagsLabel).Style(fieldLabelSt)
						ui.TextInput(st.PublishExcludeTags).Placeholder("private, draft").Style(s.Width(s.Fill))
						ui.Text(t.PublishExcludeTagsHint).Style(fieldHintSt)
					})
					ui.Toggle(st.PublishIncludePDFAnnotations, t.PublishIncludePDFAnnLabel)

					// Output Directory.
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(t.PublishOutputDirLabel).Style(fieldLabelSt)
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.TextInput(st.PublishOutputDir).Placeholder(t.PublishOutputDirPlaceholder).Style(s.Grow(1), s.MinWidth(0))
							ui.Button(t.Browse).OnClick(st.BrowsePublishOutputDir)
							ui.Button(t.PublishOpenDirBtn).OnClick(func() {
								go func() { _ = st.OpenPublishOutputDir() }()
							})
						})
						if strings.TrimSpace(st.PublishOutputDir.Get()) == "" {
							ui.Text(t.PublishPreviewZeroConfigTip).Style(fieldHintSt)
						}
					})

					// Live preview status banner.
					if st.PublishPreviewRunning.Get() {
						previewURL := st.PublishPreviewURL.Get()
						ui.Row().Style(
							s.Width(s.Fill),
							s.Padding(8, 10),
							s.Gap(8),
							s.Align(s.Center),
							s.Radius(6),
							s.Background(s.Palette.Selection),
							s.BorderWidth(1),
							s.BorderColor(s.Palette.Accent),
						).Children(func() {
							ui.Text(fmt.Sprintf(t.PublishPreviewRunningFmt, previewURL)).Style(
								s.FontSize(12),
								s.TextColor(s.Palette.Text),
								s.Grow(1),
								s.MinWidth(0),
								s.SingleLine(true),
							)
							ui.Button(t.PublishOpenBrowserBtn).Style(compactChipSt).OnClick(func() {
								go func() { _ = st.OpenSitePreviewInBrowser() }()
							})
							ui.Button(t.PublishRebuildPreviewBtn).Style(compactChipSt).OnClick(func() {
								go func() { _, _ = st.RebuildAndPreview(context.Background(), true) }()
							})
							ui.Button(t.PublishStopPreviewBtn).Style(s.Of(compactChipSt, s.TextColor(s.Palette.Danger))).OnClick(func() {
								go func() { _ = st.StopSitePreview(context.Background()) }()
							})
						})
					}

					// Running progress or error banner.
					if st.PublishRunning.Get() {
						prog := st.PublishProgressText.Get()
						if prog == "" {
							prog = t.PublishRunningLabel
						}
						ui.Text(prog).Style(s.FontSize(12), s.TextColor(s.Palette.Accent))
					}
					if errText := st.PublishError.Get(); errText != "" {
						ui.Text(errText).Style(
							s.FontSize(12),
							s.TextColor(s.Palette.Danger),
							s.Padding(8, 10),
							s.Radius(6),
							s.Background(s.Palette.Surface),
							s.BorderWidth(1),
							s.BorderColor(s.Palette.Danger),
						)
					}

					// Publish report summary & collapsible warnings.
					if report := st.PublishReport.Get(); report != nil {
						pdfLabel := t.PublishStatsPDFJSNo
						if report.HasPDF {
							pdfLabel = t.PublishStatsPDFJSYes
						}
						ui.Column().Style(
							s.Width(s.Fill),
							s.Padding(10, 12),
							s.Gap(6),
							s.Radius(6),
							s.Background(s.Palette.Surface),
							s.BorderWidth(1),
							s.BorderColor(s.Palette.Border),
						).Children(func() {
							ui.Text(t.PublishResultTitle).Style(fieldLabelSt)
							ui.Row().Style(s.Wrap(true), s.Gap(12)).Children(func() {
								ui.Text(fmt.Sprintf(t.PublishStatsDocsFmt, report.DocCount)).Style(fieldHintSt)
								ui.Text(fmt.Sprintf(t.PublishStatsObjectsFmt, report.ObjectCount)).Style(fieldHintSt)
								ui.Text(fmt.Sprintf(t.PublishStatsSizeFmt, formatPublishBytes(report.TotalBytes))).Style(fieldHintSt)
								ui.Text(pdfLabel).Style(fieldHintSt)
							})
							if len(report.Warnings) > 0 {
								ui.Collapsible(fmt.Sprintf(t.PublishWarningsFmt, len(report.Warnings)), st.PublishWarningsOpen, func() {
									ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(4, 0, 0, 0)).Children(func() {
										for _, w := range report.Warnings {
											line := fmt.Sprintf("[%s] %s", w.Kind, w.Message)
											if w.NodeID != "" {
												line = fmt.Sprintf("[%s · %s] %s", w.Kind, w.NodeID, w.Message)
											}
											ui.Text(line).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
										}
									})
								})
							}
						})
					}
				})
			})

			// Footer actions.
			ui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(10, 16),
				s.Gap(8),
				s.Align(s.Center),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.Button(t.PublishSaveConfigBtn).OnClick(func() {
					go func() {
						if err := st.SavePublishDialogConfig(context.Background()); err == nil {
							st.setStatus(textsForLocale(st.Locale.Peek()).PublishConfigSavedMsg)
						}
					}()
				})
				ui.Spacer()
				if st.PublishPreviewRunning.Get() {
					ui.Button(t.PublishOpenBrowserBtn).OnClick(func() {
						go func() { _ = st.OpenSitePreviewInBrowser() }()
					})
					ui.Button(t.PublishStopPreviewBtn).OnClick(func() {
						go func() { _ = st.StopSitePreview(context.Background()) }()
					})
				} else {
					ui.Button(t.PublishPreviewBtn).OnClick(func() {
						go func() { _, _ = st.StartSitePreview(context.Background(), true) }()
					})
					ui.Button(t.PublishRebuildPreviewBtn).OnClick(func() {
						go func() { _, _ = st.RebuildAndPreview(context.Background(), true) }()
					})
				}
				ui.PrimaryButton(t.PublishBuildBtn).OnClick(func() {
					go func() { _, _ = st.PublishStaticSite(context.Background(), false) }()
				})
				ui.Button(t.Close).OnClick(func() { st.PublishDialogOpen.Set(false) })
			})
		})
	})
}

func publishConfirmForceDialogView(st *ShellState) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			dir := st.PublishConfirmForceDir.Get()
			ui.Text(t.PublishForceTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(fmt.Sprintf(t.PublishForceDescFmt, dir)).Style(s.FontSize(12), s.TextColor(s.Palette.Text))
			ui.Text(t.PublishForcePreserveNote).Style(fieldHintSt)
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(t.PublishForceChooseOtherBtn).OnClick(func() {
					st.PublishConfirmForceOpen.Set(false)
					st.BrowsePublishOutputDir()
				})
				ui.Button(t.Cancel).OnClick(func() {
					st.PublishConfirmForceOpen.Set(false)
				})
				ui.PrimaryButton(t.PublishForceConfirmBtn).OnClick(func() {
					go func() { _, _ = st.ConfirmForcePublish(context.Background()) }()
				})
			})
		})
	})
}
