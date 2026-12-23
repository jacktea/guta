package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/sitepublish"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

func TestAppPublishConfig_NoActiveVaultAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	a := app.New()

	if _, err := a.LoadPublishConfig(ctx); !errors.Is(err, app.ErrNoActiveVault) {
		t.Fatalf("LoadPublishConfig without vault = %v, want ErrNoActiveVault", err)
	}
	if err := a.SavePublishConfig(ctx, sitepublish.DefaultPublishConfig()); !errors.Is(err, app.ErrNoActiveVault) {
		t.Fatalf("SavePublishConfig without vault = %v, want ErrNoActiveVault", err)
	}
	if _, err := a.PublishStaticSite(ctx, app.PublishStaticSiteOptions{OutputDir: t.TempDir()}, nil); !errors.Is(err, app.ErrNoActiveVault) {
		t.Fatalf("PublishStaticSite without vault = %v, want ErrNoActiveVault", err)
	}

	root := filepath.Join(t.TempDir(), "vault")
	if _, err := a.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })

	cfg, err := a.LoadPublishConfig(ctx)
	if err != nil {
		t.Fatalf("LoadPublishConfig default: %v", err)
	}
	if cfg.Locale != sitepublish.DefaultLocale || cfg.LightThemeID != sitepublish.DefaultLightThemeID {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	cfg.Title = "My Knowledge Base"
	cfg.Subtitle = "Notes & specs"
	cfg.Locale = "en"
	cfg.ExcludeTags = []string{"Secret", "draft"}
	cfg.IncludePDFAnnotations = false
	cfg.OutputDir = filepath.Join(t.TempDir(), "out")
	if err := a.SavePublishConfig(ctx, cfg); err != nil {
		t.Fatalf("SavePublishConfig: %v", err)
	}

	loaded, err := a.LoadPublishConfig(ctx)
	if err != nil {
		t.Fatalf("LoadPublishConfig reload: %v", err)
	}
	if loaded.Title != "My Knowledge Base" || loaded.Subtitle != "Notes & specs" || loaded.Locale != "en" || loaded.IncludePDFAnnotations {
		t.Fatalf("reloaded config mismatch: %+v", loaded)
	}
	if len(loaded.ExcludeTags) != 2 || loaded.ExcludeTags[0] != "secret" || loaded.ExcludeTags[1] != "draft" {
		t.Fatalf("reloaded exclude_tags = %v, want [secret draft]", loaded.ExcludeTags)
	}
}

func TestAppPublishStaticSite_FullBundleAndThemeResolver(t *testing.T) {
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := a.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })

	if _, err := a.CreateDocument(ctx, nil, "Welcome", sampleKDoc("Hello static site!")); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	a.SetThemeResolver(func(id string) (sitepublish.ThemeDefinition, bool) {
		if id == "custom-light" {
			return sitepublish.ThemeDefinition{
				ID:   "custom-light",
				Name: "Custom Light",
				Mode: "light",
				Tokens: sitepublish.ThemeTokens{
					Background: "#fefefe",
					Accent:     "#123456",
				},
			}, true
		}
		return sitepublish.ThemeDefinition{}, false
	})

	outDir := filepath.Join(t.TempDir(), "site-out")
	cfg := sitepublish.DefaultPublishConfig()
	cfg.Title = "Gota Demo"
	cfg.LightThemeID = "custom-light"
	cfg.DarkThemeID = "nord-dark"
	cfg.ThemeMode = "system"

	var stages []string
	report, err := a.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    cfg,
		OutputDir: outDir,
	}, func(p app.PublishProgress) {
		stages = append(stages, p.Stage)
	})
	if err != nil {
		t.Fatalf("PublishStaticSite: %v", err)
	}
	if report.DocCount != 1 || report.HasPDF {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(stages) == 0 {
		t.Fatalf("expected progress callbacks")
	}

	// Verify embedded SPA runtime + data output; no pdfjs/ since vault has no PDF.
	for _, rel := range []string{"index.html", ".nojekyll", ".gota-site-manifest.json", "data/site.json", "data/search.json"} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Errorf("missing expected output %q: %v", rel, err)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(outDir, "app")); err != nil || len(entries) == 0 {
		t.Fatalf("expected non-empty app/ dir, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "pdfjs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected pdfjs/ to be skipped when HasPDF=false, err=%v", err)
	}

	rawSite, err := os.ReadFile(filepath.Join(outDir, "data", "site.json"))
	if err != nil {
		t.Fatalf("read site.json: %v", err)
	}
	var site sitepublish.SiteData
	if err := json.Unmarshal(rawSite, &site); err != nil {
		t.Fatalf("unmarshal site.json: %v", err)
	}
	if site.Themes.Light.ID != "custom-light" || site.Themes.Light.Tokens.Background != "#fefefe" {
		t.Fatalf("unexpected light theme: %+v", site.Themes.Light)
	}
	if site.Themes.Light.Tokens.TokPun == "" {
		t.Fatalf("expected light theme tokens completed to 35 tokens")
	}
	if site.Themes.Dark.ID != "nord-dark" || site.Themes.Dark.Tokens.Background != "#2e3440" {
		t.Fatalf("unexpected dark theme: %+v", site.Themes.Dark)
	}
}

func TestAppPublishStaticSite_FetchesMissingObjectFromWebDAV(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)

	a := app.New()
	a.SetSecretStore(secretstore.NewMemoryStore())
	root := filepath.Join(t.TempDir(), "vault")
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })

	if _, err := a.ConfigureWebDAV(ctx, websync.WebDAVSettings{
		RemoteURL: srv.URL(),
		Username:  "alice",
		Password:  "secret",
	}); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}

	doc, err := a.CreateDocument(ctx, nil, "Lazy Doc", sampleKDoc("Fetched from WebDAV!"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}

	// Remove the local object file and record to simulate a deferred remote-only object.
	sha := doc.Payload.ObjectID
	rec, err := v.GetObjectRecord(ctx, sha)
	if err != nil {
		t.Fatalf("GetObjectRecord: %v", err)
	}
	if !srv.Exists("objects/" + sha[:2] + "/" + sha + "." + rec.Extension) {
		t.Fatalf("expected remote object to exist on WebDAV before eviction")
	}
	if _, err := v.RemoveObject(ctx, sha); err != nil {
		t.Fatalf("RemoveObject: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	report, err := a.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
	}, nil)
	if err != nil {
		t.Fatalf("PublishStaticSite: %v", err)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected zero warnings after lazy WebDAV fetch, got: %+v", report.Warnings)
	}
	rawDoc, err := os.ReadFile(filepath.Join(outDir, "data", "docs", doc.ID+".json"))
	if err != nil {
		t.Fatalf("read exported doc: %v", err)
	}
	if !strings.Contains(string(rawDoc), "Fetched from WebDAV!") {
		t.Fatalf("exported doc missing lazily fetched content: %s", rawDoc)
	}
}

func TestAppPublishStaticSite_IncludesPDFJSWhenVaultHasPDF(t *testing.T) {
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })

	pdfBytes := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	rec, err := v.StoreBlobObject(ctx, "sample.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	if _, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Sample PDF",
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: "sample.pdf",
			MimeType: "application/pdf",
			ByteSize: rec.ByteSize,
		},
	}); err != nil {
		t.Fatalf("CreateNode pdf: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "pdf-site")
	report, err := a.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
	}, nil)
	if err != nil {
		t.Fatalf("PublishStaticSite: %v", err)
	}
	if !report.HasPDF {
		t.Fatalf("expected report.HasPDF=true")
	}
	if _, err := os.Stat(filepath.Join(outDir, "pdfjs", "pdf.worker.min.mjs")); err != nil {
		t.Fatalf("expected pdfjs/pdf.worker.min.mjs to be copied when HasPDF=true: %v", err)
	}
}
