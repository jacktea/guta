package app

import (
	"context"
	"io/fs"
	"strings"
	"time"

	"github.com/jacktea/guta/frontend"
	"github.com/jacktea/guta/internal/sitepublish"
)

// ThemeResolver looks up a theme definition by ID (for example combining
// built-in themes and local custom JSON themes in the desktop shell).
type ThemeResolver func(id string) (sitepublish.ThemeDefinition, bool)

// PublishProgress reports coarse-grained stages of a static site publish run.
type PublishProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

// PublishStaticSiteOptions configures App.PublishStaticSite.
type PublishStaticSiteOptions struct {
	Config        sitepublish.PublishConfig
	OutputDir     string
	Force         bool
	SiteFS        fs.FS
	ThemeResolver ThemeResolver
	Fetcher       sitepublish.ObjectFetcher
	GeneratedAt   time.Time
}

// SetThemeResolver installs a default theme resolver used by PublishStaticSite
// when options do not specify a per-call ThemeResolver.
func (a *App) SetThemeResolver(fn ThemeResolver) {
	if a == nil {
		return
	}
	a.themeResolverMu.Lock()
	a.themeResolver = fn
	a.themeResolverMu.Unlock()
}

// ThemeResolver returns the currently installed default theme resolver.
func (a *App) ThemeResolver() ThemeResolver {
	if a == nil {
		return nil
	}
	a.themeResolverMu.RLock()
	defer a.themeResolverMu.RUnlock()
	return a.themeResolver
}

// LoadPublishConfig loads <VaultRoot>/.vault/publish_config.json merged on top
// of defaults for the active vault.
func (a *App) LoadPublishConfig(ctx context.Context) (sitepublish.PublishConfig, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return sitepublish.PublishConfig{}, err
		}
	}
	v, err := a.requireVault()
	if err != nil {
		return sitepublish.PublishConfig{}, err
	}
	return sitepublish.LoadPublishConfig(v.Root())
}

// SavePublishConfig atomically writes cfg to <VaultRoot>/.vault/publish_config.json.
func (a *App) SavePublishConfig(ctx context.Context, cfg sitepublish.PublishConfig) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	v, err := a.requireVault()
	if err != nil {
		return err
	}
	return sitepublish.SavePublishConfig(v.Root(), cfg)
}

// PublishStaticSite exports the active vault as a self-contained read-only
// static site using sitepublish.Build and the embedded frontend.SiteDistFS().
// It has no GUI or desktop dependency and automatically wires WebDAV
// EnsureNodeObjects/FetchObject when WebDAV sync is configured.
func (a *App) PublishStaticSite(ctx context.Context, opts PublishStaticSiteOptions, onProgress func(PublishProgress)) (*sitepublish.PublishReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}

	reportProgress := func(stage, msg string) {
		if onProgress != nil {
			onProgress(PublishProgress{Stage: stage, Message: msg})
		}
	}

	reportProgress("prepare", "preparing static site configuration")
	cfg := opts.Config
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	resolver := opts.ThemeResolver
	if resolver == nil {
		resolver = a.ThemeResolver()
	}
	themes := sitepublish.ResolveThemePair(cfg.ThemeMode, cfg.LightThemeID, cfg.DarkThemeID, resolver)

	siteFS := opts.SiteFS
	if siteFS == nil {
		siteFS = frontend.SiteDistFS()
	}

	fetcher := opts.Fetcher
	if fetcher == nil && a.SyncStatus().Configured {
		fetcher = &appObjectFetcher{app: a}
	}

	outDir := strings.TrimSpace(opts.OutputDir)
	if outDir == "" {
		outDir = cfg.OutputDir
	}

	reportProgress("build", "exporting vault nodes, assets, and static runtime")
	report, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:       v,
		Config:      cfg,
		OutputDir:   outDir,
		Force:       opts.Force,
		SiteFS:      siteFS,
		Themes:      themes,
		Fetcher:     fetcher,
		GeneratedAt: opts.GeneratedAt,
	})
	if err != nil {
		return nil, err
	}

	reportProgress("done", "static site publish completed")
	return report, nil
}

type appObjectFetcher struct {
	app *App
}

func (f *appObjectFetcher) FetchObject(ctx context.Context, objectID string) error {
	_, err := f.app.FetchObject(ctx, objectID, nil)
	return err
}

func (f *appObjectFetcher) EnsureNodeObjects(ctx context.Context, nodeID string) error {
	return f.app.EnsureNodeObjects(ctx, nodeID, nil)
}
