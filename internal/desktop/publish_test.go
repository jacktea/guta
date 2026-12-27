package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/sitepublish"
)

func newTestVaultState(t *testing.T) (*desktop.ShellState, string) {
	t.Helper()
	st := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := st.CreateVault(context.Background(), root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() {
		_ = st.StopSitePreview(context.Background())
		_ = st.CloseVault()
	})
	return st, root
}

func assertAll35TokensNonEmpty(t *testing.T, label string, tk sitepublish.ThemeTokens) {
	t.Helper()
	v := reflect.ValueOf(tk)
	if v.NumField() != 35 {
		t.Fatalf("%s: ThemeTokens field count = %d, want 35", label, v.NumField())
	}
	typ := v.Type()
	for i := 0; i < v.NumField(); i++ {
		if got := v.Field(i).String(); got == "" {
			t.Errorf("%s: token %s is empty", label, typ.Field(i).Name)
		}
	}
}

func TestPublishThemeResolverIncludesBuiltinAndCustomThemesWithAllTokens(t *testing.T) {
	themesDir := t.TempDir()
	custom := map[string]any{
		"id":      "solar-mint",
		"name":    "Solar Mint",
		"name_zh": "薄荷日光",
		"name_en": "Solar Mint",
		"mode":    "light",
		"tokens": map[string]string{
			"background": "#f7fffb",
			"accent":     "#0f766e",
		},
	}
	raw, err := json.Marshal(custom)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "solar-mint.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	st := desktop.NewShellState(nil)
	st.SetCustomThemesDir(themesDir)

	resolver := st.App().ThemeResolver()
	if resolver == nil {
		t.Fatal("App().ThemeResolver() is nil, want wired desktop theme resolver")
	}

	// All 8 built-in themes resolve with 35 complete tokens.
	builtins := desktop.BuiltinThemes()
	if len(builtins) != 8 {
		t.Fatalf("BuiltinThemes count = %d, want 8", len(builtins))
	}
	for _, b := range builtins {
		got, ok := resolver(b.ID)
		if !ok {
			t.Fatalf("resolver(%q) not found", b.ID)
		}
		if got.ID != b.ID || got.Mode != b.Mode {
			t.Fatalf("resolver(%q) = {ID:%q Mode:%q}, want {ID:%q Mode:%q}", b.ID, got.ID, got.Mode, b.ID, b.Mode)
		}
		assertAll35TokensNonEmpty(t, b.ID, got.Tokens)
	}

	// Custom theme resolves with inherited fallback tokens completing all 35 fields.
	got, ok := resolver("solar-mint")
	if !ok {
		t.Fatal("resolver(solar-mint) not found")
	}
	if got.Tokens.Background != "#f7fffb" || got.Tokens.Accent != "#0f766e" {
		t.Fatalf("custom tokens mismatch: bg=%q accent=%q", got.Tokens.Background, got.Tokens.Accent)
	}
	assertAll35TokensNonEmpty(t, "solar-mint", got.Tokens)
}

func TestPublishConfigPersistenceAndDesktopDefaults(t *testing.T) {
	ctx := context.Background()
	st, root := newTestVaultState(t)

	// When no publish_config.json exists yet, OpenPublishDialog inherits desktop locale & theme pair.
	st.SetLocale(desktop.LocaleEN)
	if err := st.SelectThemeForMode(desktop.ThemeIDSepiaPaper); err != nil {
		t.Fatalf("SelectThemeForMode(light): %v", err)
	}
	if err := st.SelectThemeForMode(desktop.ThemeIDNordDark); err != nil {
		t.Fatalf("SelectThemeForMode(dark): %v", err)
	}
	st.SetThemeMode(desktop.ThemeModeDark)

	st.OpenPublishDialog()
	if !st.PublishDialogOpen.Peek() {
		t.Fatal("PublishDialogOpen = false, want true")
	}
	if got := st.PublishLocale.Peek(); got != "en" {
		t.Fatalf("default PublishLocale = %q, want en", got)
	}
	if got := st.PublishThemeMode.Peek(); got != "dark" {
		t.Fatalf("default PublishThemeMode = %q, want dark", got)
	}
	if got := st.PublishLightThemeID.Peek(); got != desktop.ThemeIDSepiaPaper {
		t.Fatalf("default PublishLightThemeID = %q, want %q", got, desktop.ThemeIDSepiaPaper)
	}
	if got := st.PublishDarkThemeID.Peek(); got != desktop.ThemeIDNordDark {
		t.Fatalf("default PublishDarkThemeID = %q, want %q", got, desktop.ThemeIDNordDark)
	}

	// Edit fields and save to <VaultRoot>/.vault/publish_config.json.
	outDir := filepath.Join(t.TempDir(), "site-out")
	st.PublishTitle.Set("My Knowledge Garden")
	st.PublishSubtitle.Set("Read-only notes")
	st.PublishLocale.Set("zh")
	st.PublishThemeMode.Set("light")
	st.PublishLightThemeID.Set(desktop.ThemeIDGitHubLight)
	st.PublishDarkThemeID.Set(desktop.ThemeIDGitHubDark)
	st.PublishRootNodeID.Set("node_root")
	st.PublishHomeNodeID.Set("node_home")
	st.PublishExcludeTags.Set("Secret, Draft, secret")
	st.PublishIncludePDFAnnotations.Set(false)
	st.PublishOutputDir.Set(outDir)

	if err := st.SavePublishDialogConfig(ctx); err != nil {
		t.Fatalf("SavePublishDialogConfig: %v", err)
	}

	cfgPath := sitepublish.PublishConfigPath(root)
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected %s to exist: %v", cfgPath, err)
	}

	// Re-open in a fresh ShellState pointing at the same vault to verify restart reload.
	st2 := desktop.NewShellState(nil)
	if _, err := st2.OpenVault(ctx, root); err != nil {
		t.Fatalf("st2.OpenVault: %v", err)
	}
	defer func() {
		_ = st2.StopSitePreview(ctx)
		_ = st2.CloseVault()
	}()

	if err := st2.LoadPublishDialogConfig(ctx); err != nil {
		t.Fatalf("st2.LoadPublishDialogConfig: %v", err)
	}
	if st2.PublishTitle.Peek() != "My Knowledge Garden" ||
		st2.PublishSubtitle.Peek() != "Read-only notes" ||
		st2.PublishLocale.Peek() != "zh" ||
		st2.PublishThemeMode.Peek() != "light" ||
		st2.PublishLightThemeID.Peek() != desktop.ThemeIDGitHubLight ||
		st2.PublishDarkThemeID.Peek() != desktop.ThemeIDGitHubDark ||
		st2.PublishRootNodeID.Peek() != "node_root" ||
		st2.PublishHomeNodeID.Peek() != "node_home" ||
		st2.PublishExcludeTags.Peek() != "secret, draft" ||
		st2.PublishIncludePDFAnnotations.Peek() != false ||
		st2.PublishOutputDir.Peek() != outDir {
		t.Fatalf("reloaded publish signals mismatch: title=%q subtitle=%q locale=%q mode=%q light=%q dark=%q root=%q home=%q tags=%q pdfAnn=%v out=%q",
			st2.PublishTitle.Peek(),
			st2.PublishSubtitle.Peek(),
			st2.PublishLocale.Peek(),
			st2.PublishThemeMode.Peek(),
			st2.PublishLightThemeID.Peek(),
			st2.PublishDarkThemeID.Peek(),
			st2.PublishRootNodeID.Peek(),
			st2.PublishHomeNodeID.Peek(),
			st2.PublishExcludeTags.Peek(),
			st2.PublishIncludePDFAnnotations.Peek(),
			st2.PublishOutputDir.Peek(),
		)
	}
}

func TestPublishNonEmptyTargetDirConfirmationAndForcePreserveUserFiles(t *testing.T) {
	ctx := context.Background()
	st, root := newTestVaultState(t)

	if _, err := st.CreateDocument(ctx, "", "Hello Site", nil); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	// Persist an original output_dir so we can verify ErrNonEmptyTargetDir does
	// not overwrite .vault/publish_config.json before explicit confirmation.
	originalDir := filepath.Join(t.TempDir(), "original-out")
	st.PublishTitle.Set("Original Site")
	st.PublishOutputDir.Set(originalDir)
	if err := st.SavePublishDialogConfig(ctx); err != nil {
		t.Fatalf("SavePublishDialogConfig(original): %v", err)
	}

	target := t.TempDir()
	userFile := filepath.Join(target, "CNAME")
	if err := os.WriteFile(userFile, []byte("notes.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st.PublishTitle.Set("Test Site")
	st.PublishOutputDir.Set(target)

	// First attempt without force must intercept ErrNonEmptyTargetDir and open confirmation dialog.
	if _, err := st.PublishStaticSite(ctx, false); !errors.Is(err, sitepublish.ErrNonEmptyTargetDir) {
		t.Fatalf("PublishStaticSite(force=false) err = %v, want ErrNonEmptyTargetDir", err)
	}
	if !st.PublishConfirmForceOpen.Peek() {
		t.Fatal("PublishConfirmForceOpen = false, want true")
	}
	if st.PublishConfirmForceDir.Peek() != target {
		t.Fatalf("PublishConfirmForceDir = %q, want %q", st.PublishConfirmForceDir.Peek(), target)
	}
	// Ensure no manifest or index.html was written before confirmation.
	if _, err := os.Stat(filepath.Join(target, sitepublish.ManifestFilename)); !os.IsNotExist(err) {
		t.Fatalf("manifest should not exist before force confirmation")
	}
	// Ensure .vault/publish_config.json still points to the original directory when user cancels confirmation.
	st.PublishConfirmForceOpen.Set(false)
	savedCfg, err := sitepublish.LoadPublishConfig(root)
	if err != nil {
		t.Fatalf("LoadPublishConfig after cancel: %v", err)
	}
	if savedCfg.OutputDir != originalDir || savedCfg.Title != "Original Site" {
		t.Fatalf("publish_config.json was modified before force confirmation: %+v", savedCfg)
	}

	// StartSitePreview on the same non-empty unmanaged dir must also leave publish_config.json untouched.
	if _, err := st.StartSitePreview(ctx, false); !errors.Is(err, sitepublish.ErrNonEmptyTargetDir) {
		t.Fatalf("StartSitePreview(non-empty) err = %v, want ErrNonEmptyTargetDir", err)
	}
	if st.PublishConfirmForceAction.Peek() != "preview" {
		t.Fatalf("PublishConfirmForceAction = %q, want preview", st.PublishConfirmForceAction.Peek())
	}
	savedCfg, err = sitepublish.LoadPublishConfig(root)
	if err != nil {
		t.Fatalf("LoadPublishConfig after preview cancel: %v", err)
	}
	if savedCfg.OutputDir != originalDir || savedCfg.Title != "Original Site" {
		t.Fatalf("publish_config.json was modified by preview before force confirmation: %+v", savedCfg)
	}

	// Confirm force publish; must succeed, emit site, persist new config, and preserve CNAME.
	report, err := st.ConfirmForcePublish(ctx)
	if err != nil {
		t.Fatalf("ConfirmForcePublish: %v", err)
	}
	if st.PublishConfirmForceOpen.Peek() {
		t.Fatal("PublishConfirmForceOpen should be closed after confirmation")
	}
	if report == nil || report.DocCount != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	savedCfg, err = sitepublish.LoadPublishConfig(root)
	if err != nil {
		t.Fatalf("LoadPublishConfig after confirm: %v", err)
	}
	if savedCfg.OutputDir != target || savedCfg.Title != "Test Site" {
		t.Fatalf("publish_config.json not updated after force confirmation: %+v", savedCfg)
	}
	gotCNAME, err := os.ReadFile(userFile)
	if err != nil {
		t.Fatalf("user CNAME file was lost: %v", err)
	}
	if string(gotCNAME) != "notes.example.com\n" {
		t.Fatalf("user CNAME modified: %q", string(gotCNAME))
	}
	if _, err := os.Stat(filepath.Join(target, "index.html")); err != nil {
		t.Fatalf("expected index.html after force publish: %v", err)
	}
	if st.PublishReport.Peek() == nil || st.PublishReport.Peek().DocCount != 1 {
		t.Fatalf("PublishReport signal not updated: %+v", st.PublishReport.Peek())
	}
}

func TestOpenPublishOutputDirDoesNotCreateMissingDir(t *testing.T) {
	st, _ := newTestVaultState(t)

	var openedDirs []string
	st.SetPublishDirOpener(func(dir string) error {
		openedDirs = append(openedDirs, dir)
		return nil
	})

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	st.PublishOutputDir.Set(missingDir)
	if err := st.OpenPublishOutputDir(); err == nil {
		t.Fatal("OpenPublishOutputDir(missing) = nil, want error")
	}
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Fatalf("OpenPublishOutputDir must not create missing dir %q, stat err=%v", missingDir, err)
	}
	if len(openedDirs) != 0 {
		t.Fatalf("dirOpener should not be called for missing dir, got %v", openedDirs)
	}
	if st.PublishError.Peek() == "" {
		t.Fatal("expected PublishError hint when output dir does not exist")
	}

	existingDir := t.TempDir()
	st.PublishOutputDir.Set(existingDir)
	if err := st.OpenPublishOutputDir(); err != nil {
		t.Fatalf("OpenPublishOutputDir(existing): %v", err)
	}
	if len(openedDirs) != 1 || openedDirs[0] != existingDir {
		t.Fatalf("openedDirs = %v, want [%q]", openedDirs, existingDir)
	}
}

func TestPublishZeroConfigPreviewAndExistingOutputDirPreviewAndVaultSwitchStops(t *testing.T) {
	ctx := context.Background()
	st, root := newTestVaultState(t)

	var openedURLs []string
	st.SetPublishURLOpener(func(u string) error {
		openedURLs = append(openedURLs, u)
		return nil
	})

	if _, err := st.CreateDocument(ctx, "", "Preview Doc", nil); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	// 1. Zero-config preview (empty output_dir) builds into <VaultRoot>/.vault/cache/site-preview/.
	st.PublishOutputDir.Set("")
	url1, err := st.StartSitePreview(ctx, true)
	if err != nil {
		t.Fatalf("StartSitePreview (zero-config): %v", err)
	}
	wantCacheDir := filepath.Join(root, ".vault", "cache", "site-preview")
	if !st.PublishPreviewRunning.Peek() {
		t.Fatal("PublishPreviewRunning = false, want true")
	}
	if st.PublishPreviewDir.Peek() != wantCacheDir {
		t.Fatalf("PublishPreviewDir = %q, want %q", st.PublishPreviewDir.Peek(), wantCacheDir)
	}
	if st.PublishPreviewURL.Peek() != url1 || len(openedURLs) != 1 || openedURLs[0] != url1 {
		t.Fatalf("openedURLs=%v url1=%q signal=%q", openedURLs, url1, st.PublishPreviewURL.Peek())
	}
	if _, err := os.Stat(filepath.Join(wantCacheDir, sitepublish.ManifestFilename)); err != nil {
		t.Fatalf("expected manifest in cache preview dir: %v", err)
	}

	// 2. Preview when output_dir already has a valid manifest serves that dir directly without rebuilding.
	outDir := filepath.Join(t.TempDir(), "published")
	st.PublishOutputDir.Set(outDir)
	if _, err := st.PublishStaticSite(ctx, false); err != nil {
		t.Fatalf("PublishStaticSite: %v", err)
	}
	sentinel := filepath.Join(outDir, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("keep-direct"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeManifest, err := os.ReadFile(filepath.Join(outDir, sitepublish.ManifestFilename))
	if err != nil {
		t.Fatal(err)
	}

	url2, err := st.StartSitePreview(ctx, true)
	if err != nil {
		t.Fatalf("StartSitePreview (existing output_dir): %v", err)
	}
	if st.PublishPreviewDir.Peek() != outDir {
		t.Fatalf("PublishPreviewDir = %q, want %q", st.PublishPreviewDir.Peek(), outDir)
	}
	if len(openedURLs) != 2 || openedURLs[1] != url2 {
		t.Fatalf("expected browser opener called for %q, got %v", url2, openedURLs)
	}
	afterManifest, err := os.ReadFile(filepath.Join(outDir, sitepublish.ManifestFilename))
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeManifest) != string(afterManifest) {
		t.Fatal("existing published output_dir manifest was rewritten; expected direct preview serve")
	}

	// 2b. RebuildAndPreview rebuilds an already-published output_dir so new docs appear.
	if _, err := st.CreateDocument(ctx, "", "Fresh Preview Doc", nil); err != nil {
		t.Fatalf("CreateDocument(Fresh Preview Doc): %v", err)
	}
	url2b, err := st.RebuildAndPreview(ctx, true)
	if err != nil {
		t.Fatalf("RebuildAndPreview (existing output_dir): %v", err)
	}
	if st.PublishPreviewDir.Peek() != outDir {
		t.Fatalf("PublishPreviewDir after rebuild = %q, want %q", st.PublishPreviewDir.Peek(), outDir)
	}
	if len(openedURLs) != 3 || openedURLs[2] != url2b {
		t.Fatalf("expected browser opener called for %q, got %v", url2b, openedURLs)
	}
	siteJSON, err := os.ReadFile(filepath.Join(outDir, "data", "site.json"))
	if err != nil {
		t.Fatalf("read rebuilt site.json: %v", err)
	}
	if !strings.Contains(string(siteJSON), "Fresh Preview Doc") {
		t.Fatalf("rebuilt site.json missing new document: %s", string(siteJSON))
	}

	// 3. Switching vault stops the running preview server automatically.
	otherRoot := filepath.Join(t.TempDir(), "vault-other")
	if _, err := st.CreateVault(ctx, otherRoot); err != nil {
		t.Fatalf("CreateVault(other): %v", err)
	}
	if st.PublishPreviewRunning.Peek() {
		t.Fatal("preview server should stop automatically when creating/switching vault")
	}
	if st.PublishPreviewURL.Peek() != "" || st.PublishPreviewDir.Peek() != "" {
		t.Fatalf("preview signals not cleared on vault switch: url=%q dir=%q", st.PublishPreviewURL.Peek(), st.PublishPreviewDir.Peek())
	}

	// 4. Restart preview and verify CloseVault also stops it.
	if _, err := st.CreateDocument(ctx, "", "Other Doc", nil); err != nil {
		t.Fatalf("CreateDocument(other): %v", err)
	}
	st.PublishOutputDir.Set("")
	if _, err := st.StartSitePreview(ctx, false); err != nil {
		t.Fatalf("StartSitePreview(other): %v", err)
	}
	if !st.PublishPreviewRunning.Peek() {
		t.Fatal("expected preview running before CloseVault")
	}
	if err := st.CloseVault(); err != nil {
		t.Fatalf("CloseVault: %v", err)
	}
	if st.PublishPreviewRunning.Peek() {
		t.Fatal("preview server should stop automatically on CloseVault")
	}
}

func TestPaletteIncludesPublishStaticSiteCommandAndExecutes(t *testing.T) {
	st, _ := newTestVaultState(t)

	for _, q := range []string{"", "发布", "静态", "publish", "static site"} {
		cmds := st.PaletteCommands(q)
		if len(cmds) == 0 {
			t.Fatalf("PaletteCommands(%q) returned empty, want publish command", q)
		}
		found := false
		for _, c := range cmds {
			if c.ID == "publish-static-site" {
				found = true
			}
		}
		if !found {
			t.Fatalf("PaletteCommands(%q) missing publish-static-site: %+v", q, cmds)
		}
	}

	if cmds := st.PaletteCommands("zzzz-unrelated-query"); len(cmds) != 0 {
		t.Fatalf("PaletteCommands(unrelated) = %+v, want empty", cmds)
	}

	st.PaletteOpen.Set(true)
	if !st.RunPaletteCommand("publish-static-site") {
		t.Fatal("RunPaletteCommand(publish-static-site) returned false")
	}
	if st.PaletteOpen.Peek() {
		t.Fatal("PaletteOpen should close after running command")
	}
	if !st.PublishDialogOpen.Peek() {
		t.Fatal("PublishDialogOpen should open after running publish command")
	}
}

func TestPublishEntryPointsAndPreviewIndicatorInShellUI(t *testing.T) {
	ctx := context.Background()
	st, _ := newTestVaultState(t)
	st.SetPublishURLOpener(func(string) error { return nil })

	if _, err := st.CreateDocument(ctx, "", "Entry Doc", nil); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(st), 1200, 780)
	tt.Frame()

	// 1. Left ribbon button opens publish dialog.
	if err := tt.Click("发布静态站点"); err != nil {
		t.Fatalf("Click ribbon publish button: %v", err)
	}
	tt.Frame()
	if !st.PublishDialogOpen.Peek() {
		t.Fatal("ribbon publish button did not open PublishDialogOpen")
	}
	st.PublishDialogOpen.Set(false)
	tt.Frame()

	// 2. Export dropdown menu includes "发布为静态站点…" and opens dialog.
	if err := tt.Click("导出"); err != nil {
		t.Fatalf("Click ribbon export: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("发布为静态站点…"); err != nil {
		t.Fatalf("ChooseMenuItem 发布为静态站点…: %v", err)
	}
	tt.Frame()
	if !st.PublishDialogOpen.Peek() {
		t.Fatal("export menu item did not open PublishDialogOpen")
	}
	st.PublishDialogOpen.Set(false)
	tt.Frame()

	// 3. Cmd+P palette lists "发布为静态站点…" and clicking it opens dialog.
	st.OpenPalette()
	tt.Frame()
	if err := tt.Click("发布为静态站点…"); err != nil {
		t.Fatalf("Click palette publish command: %v", err)
	}
	tt.Frame()
	if st.PaletteOpen.Peek() {
		t.Fatal("palette should close after clicking publish command")
	}
	if !st.PublishDialogOpen.Peek() {
		t.Fatal("palette command did not open PublishDialogOpen")
	}
	st.PublishDialogOpen.Set(false)
	tt.Frame()

	// 4. Running preview updates the ribbon button label/active state.
	st.PublishOutputDir.Set("")
	if _, err := st.StartSitePreview(ctx, false); err != nil {
		t.Fatalf("StartSitePreview: %v", err)
	}
	tt.Frame()
	if err := tt.Click("发布静态站点（本机预览运行中）"); err != nil {
		t.Fatalf("expected active preview ribbon tooltip/label: %v", err)
	}
	tt.Frame()
	if !st.PublishDialogOpen.Peek() {
		t.Fatal("active preview ribbon button did not open PublishDialogOpen")
	}
}
