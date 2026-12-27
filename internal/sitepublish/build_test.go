package sitepublish_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jacktea/guta/internal/sitepublish"
	"github.com/jacktea/guta/internal/vault"
	_ "github.com/jacktea/guta/internal/vault/adapters/kdoc"
)

func newTestVault(t *testing.T, opts ...vault.Option) (*vault.Vault, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "my-vault")
	v, err := vault.CreateVault(context.Background(), root, opts...)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	return v, root
}

func testSiteFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                      {Data: []byte("<!doctype html><html><body><script src=\"./app/main.js\"></script></body></html>")},
		"app/main.js":                     {Data: []byte("console.log('guta-site');")},
		"app/style.css":                   {Data: []byte("body{margin:0}")},
		"pdfjs/pdf.worker.min.mjs":        {Data: []byte("// worker")},
		"pdfjs/cmaps/Adobe-GB1.bcmap":     {Data: []byte("cmap")},
		"pdfjs/standard_fonts/LibSans.ttf": {Data: []byte("font")},
	}
}

func readJSONFile[T any](t *testing.T, path string) T {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return out
}

func sampleThemePair() sitepublish.ThemePair {
	tokens := sitepublish.ThemeTokens{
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
	}
	darkTokens := tokens
	darkTokens.Background = "#1e1e1e"
	darkTokens.Text = "#dadada"
	return sitepublish.ThemePair{
		Mode: "system",
		Light: sitepublish.ThemeDefinition{
			ID:     "obsidian-light",
			Name:   "Obsidian Light",
			Mode:   "light",
			Tokens: tokens,
		},
		Dark: sitepublish.ThemeDefinition{
			ID:     "obsidian-dark",
			Name:   "Obsidian Dark",
			Mode:   "dark",
			Tokens: darkTokens,
		},
	}
}

var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func TestBuildKDocWithAssetSkipsPDFJSWithoutPDF(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	imgRec, err := v.StoreBlobObject(ctx, "hero.png", "image/png", tinyPNG)
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	body := map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"id":      "h_intro",
				"attrs":   map[string]any{"level": float64(1)},
				"content": []any{map[string]any{"type": "text", "text": "Welcome Guide"}},
			},
			map[string]any{
				"type":    "paragraph",
				"id":      "p_body",
				"content": []any{map[string]any{"type": "text", "text": "Hello static site world!"}},
			},
			map[string]any{
				"type":  "image",
				"id":    "img_1",
				"attrs": map[string]any{"assetId": imgRec.SHA256, "altText": "Hero image"},
			},
		},
	}
	docNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:    "doc_welcome",
		Title: "Welcome",
		Tags:  []string{"Guide"},
		Kdoc:  body,
	})
	if err != nil {
		t.Fatalf("CreateKDocNode: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "dist")
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	report, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:       v,
		Config:      sitepublish.DefaultPublishConfig(),
		OutputDir:   outDir,
		SiteFS:      testSiteFS(),
		Themes:      sampleThemePair(),
		GeneratedAt: now,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if report.DocCount != 1 || report.ObjectCount != 1 || report.HasPDF {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.HomeNodeID != docNode.ID || report.HomeIsOverview {
		t.Fatalf("unexpected home: id=%q overview=%v", report.HomeNodeID, report.HomeIsOverview)
	}

	// Verify runtime copied and pdfjs skipped when no PDF is published.
	if _, err := os.Stat(filepath.Join(outDir, "index.html")); err != nil {
		t.Fatalf("missing index.html: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "app", "main.js")); err != nil {
		t.Fatalf("missing app/main.js: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "pdfjs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pdfjs/ must be skipped when hasPDF==false, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, sitepublish.NoJekyllFilename)); err != nil {
		t.Fatalf("missing .nojekyll: %v", err)
	}

	// Verify asset written to ./assets/<sha256>.png.
	wantAssetRel := "assets/" + imgRec.SHA256 + ".png"
	assetBytes, err := os.ReadFile(filepath.Join(outDir, wantAssetRel))
	if err != nil {
		t.Fatalf("missing asset %s: %v", wantAssetRel, err)
	}
	if string(assetBytes) != string(tinyPNG) {
		t.Fatalf("asset bytes mismatch")
	}

	// Verify data/site.json.
	siteData := readJSONFile[sitepublish.SiteData](t, filepath.Join(outDir, "data", "site.json"))
	if siteData.Title != "my-vault" {
		t.Fatalf("site title = %q, want %q", siteData.Title, "my-vault")
	}
	if siteData.HasPDF || siteData.Stats.DocCount != 1 || siteData.Stats.ObjectCount != 1 {
		t.Fatalf("unexpected site stats: %+v", siteData.Stats)
	}
	if siteData.Themes.Light.Tokens.Background != "#ffffff" || siteData.Themes.Dark.Tokens.Background != "#1e1e1e" {
		t.Fatalf("themes not exported properly: %+v", siteData.Themes)
	}
	if siteData.VaultID != v.Meta().VaultID {
		t.Fatalf("vault_id = %q, want %q", siteData.VaultID, v.Meta().VaultID)
	}

	// Verify data/docs/<id>.json.
	docPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", docNode.ID+".json"))
	ref, ok := docPayload.Assets[imgRec.SHA256]
	if !ok {
		t.Fatalf("doc payload missing asset ref for %s: %+v", imgRec.SHA256, docPayload.Assets)
	}
	if ref.URL != "./"+wantAssetRel || ref.Missing {
		t.Fatalf("unexpected asset ref: %+v", ref)
	}

	// Verify data/search.json.
	search := readJSONFile[sitepublish.SearchIndex](t, filepath.Join(outDir, "data", "search.json"))
	if len(search.Entries) != 1 {
		t.Fatalf("search entries = %d, want 1", len(search.Entries))
	}
	entry := search.Entries[0]
	if entry.ID != docNode.ID || !strings.Contains(entry.Body, "Hello static site world!") {
		t.Fatalf("unexpected search entry: %+v", entry)
	}

	// Verify manifest registers all written files.
	manifest, err := sitepublish.ReadManifest(outDir)
	if err != nil || manifest == nil {
		t.Fatalf("ReadManifest: manifest=%v err=%v", manifest, err)
	}
	for _, want := range []string{"index.html", "app/main.js", wantAssetRel, "data/site.json", "data/search.json", "data/docs/" + docNode.ID + ".json", sitepublish.NoJekyllFilename} {
		if !slices.Contains(manifest.Files, want) {
			t.Fatalf("manifest missing %q: %v", want, manifest.Files)
		}
	}

	// Verify non-empty unmanaged dir fails immediately with ErrNonEmptyTargetDir.
	dirtyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirtyDir, "user.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: dirtyDir,
	}); !errors.Is(err, sitepublish.ErrNonEmptyTargetDir) {
		t.Fatalf("Build on non-empty unmanaged dir err = %v, want ErrNonEmptyTargetDir", err)
	}
	if _, err := os.Stat(filepath.Join(dirtyDir, "data")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dirty dir must remain unmodified on ErrNonEmptyTargetDir")
	}
}

func findHeadingBlockID(t *testing.T, body map[string]any, wantText string, wantLevel int) string {
	t.Helper()
	blocks, _ := body["content"].([]any)
	for _, raw := range blocks {
		blk, ok := raw.(map[string]any)
		if !ok || blk["type"] != "heading" {
			continue
		}
		attrs, _ := blk["attrs"].(map[string]any)
		level, _ := attrs["level"].(float64)
		var text strings.Builder
		if inlines, ok := blk["content"].([]any); ok {
			for _, in := range inlines {
				m, _ := in.(map[string]any)
				if s, ok := m["text"].(string); ok {
					text.WriteString(s)
				}
			}
		}
		if int(level) == wantLevel && strings.TrimSpace(text.String()) == wantText {
			id, _ := blk["id"].(string)
			return id
		}
	}
	return ""
}

func TestBuildMarkdownConversionFourRules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	imgRec, err := v.StoreBlobObject(ctx, "diagram.png", "image/png", tinyPNG)
	if err != nil {
		t.Fatalf("StoreBlobObject: %v", err)
	}
	mdSrc := strings.Join([]string{
		"---",
		"title: Frontmatter Secret Title",
		"author: Alice",
		"tags: [demo]",
		"---",
		"",
		"# Single Top H1",
		"",
		"Intro paragraph with an image:",
		"",
		"![Arch](mygo://asset/" + imgRec.SHA256 + ")",
		"",
		"## Details Section",
		"",
		"```markdown",
		"# Not A Real Heading",
		"```",
		"",
		"### Deep Dive",
		"",
		"Closing text.",
	}, "\n")

	mdNode, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		ID:      "doc_md",
		Title:   "Markdown Guide",
		Tags:    []string{"md"},
		Content: []byte(mdSrc),
	})
	if err != nil {
		t.Fatalf("CreateMarkdownNode: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "dist")
	report, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if report.DocCount != 1 || report.ObjectCount != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}

	doc := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", mdNode.ID+".json"))
	if doc.Body == nil {
		t.Fatalf("expected converted KDoc body for markdown node")
	}

	// Rule 1: mygo://asset/<sha> normalized to kdoc://asset/<sha> and exported.
	wantAssetRel := "assets/" + imgRec.SHA256 + ".png"
	ref, ok := doc.Assets[imgRec.SHA256]
	if !ok || ref.URL != "./"+wantAssetRel || ref.Missing {
		t.Fatalf("expected normalized asset ref, got %+v", doc.Assets)
	}
	if _, err := os.Stat(filepath.Join(outDir, wantAssetRel)); err != nil {
		t.Fatalf("expected exported asset %s: %v", wantAssetRel, err)
	}
	rawDocBytes, _ := os.ReadFile(filepath.Join(outDir, "data", "docs", mdNode.ID+".json"))
	if strings.Contains(string(rawDocBytes), "mygo://asset/") {
		t.Fatalf("exported doc payload must not leak raw mygo://asset/ URI")
	}

	// Rule 2: YAML frontmatter stripped and not exposed in body or search.
	if strings.Contains(string(rawDocBytes), "Frontmatter Secret Title") || strings.Contains(string(rawDocBytes), "author: Alice") {
		t.Fatalf("YAML frontmatter leaked into exported doc body: %s", string(rawDocBytes))
	}
	search := readJSONFile[sitepublish.SearchIndex](t, filepath.Join(outDir, "data", "search.json"))
	if len(search.Entries) != 1 {
		t.Fatalf("expected 1 search entry, got %d", len(search.Entries))
	}
	if strings.Contains(search.Entries[0].Body, "author: Alice") || strings.Contains(search.Entries[0].Body, "Frontmatter Secret Title") {
		t.Fatalf("YAML frontmatter leaked into search body: %q", search.Entries[0].Body)
	}

	// Rule 3: Single top-level H1 is preserved as a heading block.
	h1ID := findHeadingBlockID(t, doc.Body, "Single Top H1", 1)
	if h1ID == "" {
		t.Fatalf("expected single top-level H1 block to be preserved in body: %+v", doc.Body["content"])
	}
	h2ID := findHeadingBlockID(t, doc.Body, "Details Section", 2)
	h3ID := findHeadingBlockID(t, doc.Body, "Deep Dive", 3)
	if h2ID == "" || h3ID == "" {
		t.Fatalf("expected H2/H3 blocks, got h2=%q h3=%q", h2ID, h3ID)
	}

	// Rule 4: sec_<n> anchors align with vault.ParseMarkdownSections (ignoring fenced '# Not A Real Heading').
	// Note: YAML frontmatter is preamble sec_1 in ParseMarkdownSections.
	sections := vault.ParseMarkdownSections([]byte(mdSrc))
	if len(sections) != 4 {
		t.Fatalf("expected 4 sections from ParseMarkdownSections, got %d: %+v", len(sections), sections)
	}
	if got := doc.MarkdownAnchors["sec_2"]; got != h1ID {
		t.Fatalf("MarkdownAnchors[sec_2] = %q, want H1 block %q (anchors=%+v)", got, h1ID, doc.MarkdownAnchors)
	}
	if got := doc.MarkdownAnchors["sec_3"]; got != h2ID {
		t.Fatalf("MarkdownAnchors[sec_3] = %q, want H2 block %q (anchors=%+v)", got, h2ID, doc.MarkdownAnchors)
	}
	if got := doc.MarkdownAnchors["sec_4"]; got != h3ID {
		t.Fatalf("MarkdownAnchors[sec_4] = %q, want H3 block %q (anchors=%+v)", got, h3ID, doc.MarkdownAnchors)
	}
}

func TestBuildMarkdownPreambleWithoutFrontmatterAnchors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	mdSrc := "Opening preamble line.\n\n# First Heading\n\nBody text.\n"
	mdNode, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		ID:      "doc_md_preamble",
		Title:   "Preamble Doc",
		Content: []byte(mdSrc),
	})
	if err != nil {
		t.Fatalf("CreateMarkdownNode: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "dist")
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	doc := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", mdNode.ID+".json"))
	h1ID := findHeadingBlockID(t, doc.Body, "First Heading", 1)
	if h1ID == "" {
		t.Fatalf("missing H1 block")
	}
	blocks, _ := doc.Body["content"].([]any)
	firstBlock, _ := blocks[0].(map[string]any)
	firstID, _ := firstBlock["id"].(string)
	if got := doc.MarkdownAnchors["sec_1"]; got != firstID {
		t.Fatalf("MarkdownAnchors[sec_1] = %q, want preamble block %q", got, firstID)
	}
	if got := doc.MarkdownAnchors["sec_2"]; got != h1ID {
		t.Fatalf("MarkdownAnchors[sec_2] = %q, want H1 block %q", got, h1ID)
	}
}

func TestBuildMarkdownMismatchedHeadingDoesNotMisbindAnchor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	// "# yaml comment" inside frontmatter is emitted as a heading section by
	// vault.ParseMarkdownSections, while DocFabric strips frontmatter.
	// It must be skipped rather than misbinding to "# Real Heading".
	mdSrc := strings.Join([]string{
		"---",
		"# yaml comment",
		"title: Frontmatter Title",
		"---",
		"",
		"# Real Heading",
		"",
		"Paragraph text.",
	}, "\n")
	mdNode, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		ID:      "doc_md_mismatch",
		Title:   "Mismatch Doc",
		Content: []byte(mdSrc),
	})
	if err != nil {
		t.Fatalf("CreateMarkdownNode: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "dist")
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	doc := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", mdNode.ID+".json"))
	realID := findHeadingBlockID(t, doc.Body, "Real Heading", 1)
	if realID == "" {
		t.Fatalf("missing Real Heading block")
	}

	sections := vault.ParseMarkdownSections([]byte(mdSrc))
	var commentAnchor, realAnchor string
	for _, s := range sections {
		switch s.Heading {
		case "yaml comment":
			commentAnchor = s.Anchor
		case "Real Heading":
			realAnchor = s.Anchor
		}
	}
	if commentAnchor == "" || realAnchor == "" {
		t.Fatalf("unexpected sections: %+v", sections)
	}
	if got, exists := doc.MarkdownAnchors[commentAnchor]; exists {
		t.Fatalf("mismatched section %s must not be mapped, got %q", commentAnchor, got)
	}
	if got := doc.MarkdownAnchors[realAnchor]; got != realID {
		t.Fatalf("MarkdownAnchors[%s] = %q, want %q", realAnchor, got, realID)
	}
}

func TestBuildDrawingEmbeddedPDFFileAndUnknownDocTypes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	// 1. KDoc with embedded drawing sidecar.
	hostDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:    "doc_host_drw",
		Title: "Host With Drawing",
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":  "drawingBlock",
					"id":    "blk_drw",
					"attrs": map[string]any{"drawingId": "drw_embed1", "version": float64(1)},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode host: %v", err)
	}
	validSchema := []byte(`{"schemaVersion":1,"settings":{"background":"#fff","grid":{"visible":false,"size":10,"color":"#eee","snap":false}},"elements":[{"id":"e1","type":"rectangle","x":0,"y":0,"width":100,"height":50,"text":"EmbeddedBoardLabel"}],"edges":[]}`)
	validSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="180" viewBox="0 0 320 180"><rect width="100" height="50"/></svg>`)
	if _, _, err := v.SaveEmbeddedDrawing(ctx, hostDoc.ID, vault.EmbeddedDrawingInput{
		DrawingID:  "drw_embed1",
		Version:    1,
		Title:      "Architecture",
		SchemaData: validSchema,
		SVGData:    validSVG,
		PNGData:    tinyPNG,
		WidthPx:    320,
		HeightPx:   180,
	}); err != nil {
		t.Fatalf("SaveEmbeddedDrawing: %v", err)
	}

	// 2. Standalone drawing with SVG.
	drwSVGNode, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		ID:         "doc_drw_svg",
		Title:      "System SVG",
		SchemaData: validSchema,
		SVGData:    validSVG,
		WidthPx:    320,
		HeightPx:   180,
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode svg: %v", err)
	}

	// 3. Standalone drawing with PNG only (fallback).
	drwPNGNode, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		ID:         "doc_drw_png",
		Title:      "Fallback PNG",
		SchemaData: validSchema,
		PNGData:    tinyPNG,
		WidthPx:    640,
		HeightPx:   480,
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode png: %v", err)
	}

	// 4. Standalone drawing missing BOTH preview_svg and preview_png (degraded warning).
	drwSchemaRec, err := v.StoreBlobObject(ctx, "empty.drawing.json", vault.DrawingMimeType, validSchema)
	if err != nil {
		t.Fatalf("StoreBlobObject drw schema: %v", err)
	}
	drwMissingNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:      "doc_drw_missing",
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeDrawing,
		Title:   "Degraded Drawing",
		Payload: &vault.ObjectRef{
			ObjectID: drwSchemaRec.SHA256,
			Filename: "empty.drawing.json",
			MimeType: vault.DrawingMimeType,
			ByteSize: drwSchemaRec.ByteSize,
		},
		Meta: map[string]any{"width_px": 100, "height_px": 80},
	})
	if err != nil {
		t.Fatalf("CreateNode degraded drawing: %v", err)
	}

	// 5. PDF file node (triggers pdfjs/ copy).
	pdfBytes := []byte("%PDF-1.4\n% minimal fake pdf\n")
	pdfRec, err := v.StoreBlobObject(ctx, "report.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject pdf: %v", err)
	}
	pdfNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:      "doc_pdf",
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Annual Report",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "report.pdf",
			MimeType: "application/pdf",
			ByteSize: pdfRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode pdf: %v", err)
	}

	// 6. Generic text file node.
	txtBytes := []byte("Plain text summary content for search indexing.")
	txtRec, err := v.StoreBlobObject(ctx, "notes.txt", "text/plain", txtBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject txt: %v", err)
	}
	txtNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:      "doc_txt",
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Release Notes",
		Payload: &vault.ObjectRef{
			ObjectID: txtRec.SHA256,
			Filename: "notes.txt",
			MimeType: "text/plain",
			ByteSize: txtRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode txt: %v", err)
	}

	// 7. Unknown custom doc_type node.
	customBytes := []byte(`{"custom":"payload"}`)
	customRec, err := v.StoreBlobObject(ctx, "data.x-widget", "application/json", customBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject custom: %v", err)
	}
	customNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:      "doc_custom",
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocType("x-widget"),
		Title:   "Custom Widget",
		Payload: &vault.ObjectRef{
			ObjectID: customRec.SHA256,
			Filename: "data.x-widget",
			MimeType: "application/json",
			ByteSize: customRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode custom: %v", err)
	}

	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "dist")
	report, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
		SiteFS:    testSiteFS(),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !report.HasPDF || report.DocCount != 7 {
		t.Fatalf("unexpected report: %+v", report)
	}

	// pdfjs/ MUST be copied when a PDF is published.
	if _, err := os.Stat(filepath.Join(outDir, "pdfjs", "pdf.worker.min.mjs")); err != nil {
		t.Fatalf("expected pdfjs/pdf.worker.min.mjs when hasPDF==true: %v", err)
	}

	// Check embedded drawing mapping on host KDoc.
	hostPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", hostDoc.ID+".json"))
	ed, ok := hostPayload.Drawings["drw_embed1#1"]
	if !ok || !strings.HasPrefix(ed.SVGURL, "./assets/") || !strings.HasPrefix(ed.PNGURL, "./assets/") || ed.WidthPx != 320 || ed.HeightPx != 180 || ed.Title != "Architecture" {
		t.Fatalf("unexpected embedded drawing ref: %+v", hostPayload.Drawings)
	}

	// Check standalone SVG drawing.
	svgPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", drwSVGNode.ID+".json"))
	sd := svgPayload.Drawings[drwSVGNode.ID]
	if !strings.HasPrefix(sd.SVGURL, "./assets/") || !strings.HasSuffix(sd.SVGURL, ".svg") || sd.WidthPx != 320 || sd.HeightPx != 180 || sd.Missing {
		t.Fatalf("unexpected standalone SVG drawing payload: %+v", svgPayload.Drawings)
	}

	// Check standalone PNG fallback drawing.
	pngPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", drwPNGNode.ID+".json"))
	pd := pngPayload.Drawings[drwPNGNode.ID]
	if pd.SVGURL != "" || !strings.HasPrefix(pd.PNGURL, "./assets/") || !strings.HasSuffix(pd.PNGURL, ".png") || pd.Missing {
		t.Fatalf("unexpected standalone PNG drawing payload: %+v", pngPayload.Drawings)
	}

	// Check degraded drawing missing both previews.
	missPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", drwMissingNode.ID+".json"))
	if !missPayload.Degraded || !missPayload.Drawings[drwMissingNode.ID].Missing {
		t.Fatalf("expected degraded drawing payload, got %+v", missPayload)
	}
	foundDrwWarn := false
	for _, w := range report.Warnings {
		if w.NodeID == drwMissingNode.ID && w.Kind == "drawing_preview_missing" {
			foundDrwWarn = true
		}
	}
	if !foundDrwWarn {
		t.Fatalf("expected drawing_preview_missing warning for %s, got %+v", drwMissingNode.ID, report.Warnings)
	}

	// Check PDF payload.
	pdfPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", pdfNode.ID+".json"))
	if pdfPayload.PDF == nil || pdfPayload.PDF.URL != "./assets/"+pdfRec.SHA256+".pdf" || pdfPayload.PDF.Filename != "report.pdf" || pdfPayload.PDF.Missing {
		t.Fatalf("unexpected PDF payload: %+v", pdfPayload.PDF)
	}

	// Check generic text file payload + search excerpt.
	txtPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", txtNode.ID+".json"))
	if txtPayload.File == nil || txtPayload.File.URL != "./assets/"+txtRec.SHA256+".txt" || txtPayload.File.SHA256 != txtRec.SHA256 || !strings.Contains(txtPayload.File.Excerpt, "Plain text summary") {
		t.Fatalf("unexpected txt file payload: %+v", txtPayload.File)
	}

	// Check unknown doc_type payload.
	customPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", customNode.ID+".json"))
	if customPayload.File == nil || customPayload.File.DocType != "x-widget" || !strings.HasPrefix(customPayload.File.URL, "./assets/"+customRec.SHA256+".") || customPayload.File.Missing {
		t.Fatalf("unexpected custom doc_type payload: %+v", customPayload.File)
	}
}

func TestBuildPDFAnnotationsPrivacyInvariant(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	extractor := vault.PDFPageExtractorFunc(func(ctx context.Context, req vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		return vault.PDFPageExtraction{
			Pages: []vault.PDFPage{{Page: 1, Text: "PublicPDFBodyText chapter one"}},
		}, nil
	})
	v, _ := newTestVault(t, vault.WithPDFPageExtractor(extractor))

	pdfBytes := []byte("%PDF-1.4\n% privacy test pdf\n")
	pdfRec, err := v.StoreBlobObject(ctx, "spec.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject pdf: %v", err)
	}
	annJSON := []byte(`{
		"annotations": [
			{
				"id": "ann_1",
				"pageIndex": 0,
				"metadata": {"content": "PrivateAnnotationSecret"},
				"commentThread": {
					"comments": [
						{"authorName": "Reviewer", "content": "PrivateCommentSecret"},
						{"authorName": "Ghost", "status": "deleted", "content": "DeletedCommentText"}
					]
				}
			}
		]
	}`)
	annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", annJSON)
	if err != nil {
		t.Fatalf("StoreBlobObject ann: %v", err)
	}

	pdfNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:      "doc_pdf_priv",
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Privacy PDF",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "spec.pdf",
			MimeType: "application/pdf",
			ByteSize: pdfRec.ByteSize,
		},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {
				ObjectID: annRec.SHA256,
				Filename: "annotations.json",
				MimeType: "application/json",
				ByteSize: annRec.ByteSize,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode pdf: %v", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	// Case A: include_pdf_annotations == false
	cfgOff := sitepublish.DefaultPublishConfig()
	cfgOff.IncludePDFAnnotations = false
	outOff := filepath.Join(t.TempDir(), "dist-off")
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    cfgOff,
		OutputDir: outOff,
	}); err != nil {
		t.Fatalf("Build (annotations off): %v", err)
	}

	docOff := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outOff, "data", "docs", pdfNode.ID+".json"))
	if docOff.PDF == nil || docOff.PDF.HasAnnotations || docOff.PDF.AnnotationsURL != "" {
		t.Fatalf("annotations must not be exported when disabled: %+v", docOff.PDF)
	}
	if _, err := os.Stat(filepath.Join(outOff, "assets", annRec.SHA256+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("annotations sidecar file must not exist when disabled, err=%v", err)
	}
	searchOffRaw, err := os.ReadFile(filepath.Join(outOff, "data", "search.json"))
	if err != nil {
		t.Fatal(err)
	}
	searchOffStr := string(searchOffRaw)
	if !strings.Contains(searchOffStr, "PublicPDFBodyText") {
		t.Fatalf("expected PDF page text in search.json even when annotations disabled")
	}
	for _, secret := range []string{"PrivateAnnotationSecret", "PrivateCommentSecret", "DeletedCommentText", annRec.SHA256} {
		if strings.Contains(searchOffStr, secret) {
			t.Fatalf("search.json leaked %q when include_pdf_annotations==false", secret)
		}
	}
	manifestOff, err := sitepublish.ReadManifest(outOff)
	if err != nil || manifestOff == nil {
		t.Fatalf("ReadManifest off: %v", err)
	}
	for _, f := range manifestOff.Files {
		if strings.Contains(f, annRec.SHA256) {
			t.Fatalf("manifest must not contain annotations object %s when disabled", annRec.SHA256)
		}
	}

	// Case B: include_pdf_annotations == true
	cfgOn := sitepublish.DefaultPublishConfig()
	cfgOn.IncludePDFAnnotations = true
	outOn := filepath.Join(t.TempDir(), "dist-on")
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    cfgOn,
		OutputDir: outOn,
	}); err != nil {
		t.Fatalf("Build (annotations on): %v", err)
	}

	docOn := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outOn, "data", "docs", pdfNode.ID+".json"))
	wantAnnURL := "./assets/" + annRec.SHA256 + ".json"
	if docOn.PDF == nil || !docOn.PDF.HasAnnotations || docOn.PDF.AnnotationsURL != wantAnnURL {
		t.Fatalf("expected annotations exported when enabled, got %+v", docOn.PDF)
	}
	if _, err := os.Stat(filepath.Join(outOn, "assets", annRec.SHA256+".json")); err != nil {
		t.Fatalf("expected annotations sidecar asset when enabled: %v", err)
	}
	searchOnRaw, err := os.ReadFile(filepath.Join(outOn, "data", "search.json"))
	if err != nil {
		t.Fatal(err)
	}
	searchOnStr := string(searchOnRaw)
	for _, want := range []string{"PublicPDFBodyText", "PrivateAnnotationSecret", "PrivateCommentSecret"} {
		if !strings.Contains(searchOnStr, want) {
			t.Fatalf("search.json missing %q when include_pdf_annotations==true", want)
		}
	}
	if strings.Contains(searchOnStr, "DeletedCommentText") {
		t.Fatalf("deleted comment must not appear in search.json")
	}
}

func TestBuildSanitizesBrokenLinksAndRebuildsGraph(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	pubFolder, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:    "fld_pub",
		Kind:  vault.NodeKindFolder,
		Title: "Public Docs",
	})
	if err != nil {
		t.Fatal(err)
	}
	otherFolder, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:    "fld_other",
		Kind:  vault.NodeKindFolder,
		Title: "Outside Subtree Secret Folder",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Excluded by tag.
	_, err = v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:       "doc_secret_tag",
		Title:    "SUPER_SECRET_TAG_TITLE",
		ParentID: &pubFolder.ID,
		Tags:     []string{"private"},
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{"type": "paragraph", "id": "p_s1", "content": []any{map[string]any{"type": "text", "text": "Classified"}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Outside root_node_id subtree.
	_, err = v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:       "doc_outside_sub",
		Title:    "OUTSIDE_SUBTREE_TITLE",
		ParentID: &otherFolder.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{"type": "paragraph", "id": "p_o1", "content": []any{map[string]any{"type": "text", "text": "External"}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Soft-deleted target.
	delDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:       "doc_trashed",
		Title:    "TRASHED_DOC_TITLE",
		ParentID: &pubFolder.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{"type": "paragraph", "id": "p_d1", "content": []any{map[string]any{"type": "text", "text": "Gone"}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.DeleteNode(ctx, delDoc.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	// Valid published markdown target.
	targetMD, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		ID:       "doc_pub_md",
		Title:    "Public Target MD",
		ParentID: &pubFolder.ID,
		Content:  []byte("# Intro\n\nHello.\n\n## API\n\nEndpoint docs.\n"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Published KDoc source referencing valid target + all 3 excluded targets via documentLink and documentRef.
	sourceDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:       "doc_pub_src",
		Title:    "Public Source",
		ParentID: &pubFolder.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type": "paragraph",
					"id":   "p_links",
					"content": []any{
						map[string]any{
							"type": "text",
							"text": "ValidRef",
							"marks": []any{
								map[string]any{"type": "documentLink", "attrs": map[string]any{"occurrenceId": "occ_1", "documentId": targetMD.ID, "blockId": "sec_2"}},
							},
						},
						map[string]any{"type": "text", "text": " | "},
						map[string]any{
							"type": "text",
							"text": "TagTextKept",
							"marks": []any{
								map[string]any{"type": "bold"},
								map[string]any{"type": "documentLink", "attrs": map[string]any{"occurrenceId": "occ_2", "documentId": "doc_secret_tag"}},
							},
						},
						map[string]any{"type": "text", "text": " | "},
						map[string]any{
							"type": "text",
							"text": "OutTextKept",
							"marks": []any{
								map[string]any{"type": "documentLink", "attrs": map[string]any{"occurrenceId": "occ_3", "documentId": "doc_outside_sub"}},
							},
						},
						map[string]any{"type": "text", "text": " | "},
						map[string]any{
							"type": "text",
							"text": "DelTextKept",
							"marks": []any{
								map[string]any{"type": "documentLink", "attrs": map[string]any{"occurrenceId": "occ_4", "documentId": "doc_trashed"}},
							},
						},
					},
				},
				map[string]any{
					"type":  "documentRef",
					"id":    "dref_secret",
					"attrs": map[string]any{"documentId": "doc_secret_tag", "blockId": "p_s1"},
				},
				map[string]any{
					"type": "blockquote",
					"id":   "bq_1",
					"content": []any{
						map[string]any{
							"type":  "documentRef",
							"id":    "dref_nested_outside",
							"attrs": map[string]any{"documentId": "doc_outside_sub", "blockId": "p_o1"},
						},
					},
				},
				map[string]any{
					"type":  "documentRef",
					"id":    "dref_valid",
					"attrs": map[string]any{"documentId": targetMD.ID, "blockId": "sec_2"},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Published Markdown source referencing both excluded and valid targets.
	srcMD, err := v.CreateMarkdownNode(ctx, vault.CreateMarkdownNodeInput{
		ID:       "doc_pub_src_md",
		Title:    "Markdown Source",
		ParentID: &pubFolder.ID,
		Content:  []byte("See [GoodMD](kdoc://doc/" + targetMD.ID + "#sec_2) and [HiddenMD](kdoc://doc/doc_secret_tag).\n"),
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := sitepublish.DefaultPublishConfig()
	cfg.RootNodeID = pubFolder.ID
	cfg.ExcludeTags = []string{"private"}

	outDir := filepath.Join(t.TempDir(), "dist")
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    cfg,
		OutputDir: outDir,
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Zero leakage across EVERY json file under data/.
	forbidden := []string{
		"doc_secret_tag",
		"SUPER_SECRET_TAG_TITLE",
		"doc_outside_sub",
		"OUTSIDE_SUBTREE_TITLE",
		"Outside Subtree Secret Folder",
		"doc_trashed",
		"TRASHED_DOC_TITLE",
	}
	err = filepath.WalkDir(filepath.Join(outDir, "data"), func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
			return walkErr
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s := string(raw)
		for _, tok := range forbidden {
			if strings.Contains(s, tok) {
				t.Errorf("file %s leaked forbidden string %q", p, tok)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Check plain text was preserved while documentLink marks were stripped.
	srcPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", sourceDoc.ID+".json"))
	srcRaw, _ := json.Marshal(srcPayload.Body)
	for _, kept := range []string{"ValidRef", "TagTextKept", "OutTextKept", "DelTextKept", "HiddenMD"} {
		if kept == "HiddenMD" {
			continue
		}
		if !strings.Contains(string(srcRaw), kept) {
			t.Fatalf("expected degraded plain text %q preserved in %s", kept, string(srcRaw))
		}
	}
	// Check bold mark remained on TagTextKept while documentLink was removed.
	if !strings.Contains(string(srcRaw), `"type":"bold"`) {
		t.Fatalf("expected non-link marks like bold to remain on degraded text")
	}

	// Check markdown source kept plain text "HiddenMD" and kept valid outlink.
	srcMDPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", srcMD.ID+".json"))
	srcMDRaw, _ := json.Marshal(srcMDPayload.Body)
	if !strings.Contains(string(srcMDRaw), "HiddenMD") {
		t.Fatalf("expected markdown degraded plain text HiddenMD preserved")
	}

	// Check outlinks and backlinks rebuilt strictly within published set.
	if len(srcPayload.Outlinks) != 1 || srcPayload.Outlinks[0].NodeID != targetMD.ID || srcPayload.Outlinks[0].BlockID != "sec_2" {
		t.Fatalf("expected 1 deduplicated valid outlink to targetMD#sec_2, got %+v", srcPayload.Outlinks)
	}
	if len(srcMDPayload.Outlinks) != 1 || srcMDPayload.Outlinks[0].NodeID != targetMD.ID || srcMDPayload.Outlinks[0].BlockID != "sec_2" {
		t.Fatalf("expected 1 valid markdown outlink to targetMD#sec_2, got %+v", srcMDPayload.Outlinks)
	}
	targetPayload := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", targetMD.ID+".json"))
	if len(targetPayload.Backlinks) < 2 {
		t.Fatalf("expected backlinks from both source docs, got %+v", targetPayload.Backlinks)
	}
}

type fakeObjectFetcher struct {
	v            *vault.Vault
	objects      map[string]struct{ filename, mime string; data []byte }
	ensuredNodes []string
	fetchedIDs   []string
	failIDs      map[string]error
}

func (f *fakeObjectFetcher) EnsureNodeObjects(ctx context.Context, nodeID string) error {
	f.ensuredNodes = append(f.ensuredNodes, nodeID)
	node, err := f.v.GetNode(ctx, nodeID)
	if err != nil {
		return err
	}
	if node.Payload != nil {
		if err := f.FetchObject(ctx, node.Payload.ObjectID); err != nil {
			return err
		}
	}
	for _, sc := range node.Sidecars {
		if err := f.FetchObject(ctx, sc.ObjectID); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeObjectFetcher) FetchObject(ctx context.Context, objectID string) error {
	f.fetchedIDs = append(f.fetchedIDs, objectID)
	if err, shouldFail := f.failIDs[objectID]; shouldFail {
		return err
	}
	blob, ok := f.objects[objectID]
	if !ok {
		return errors.New("remote object 404")
	}
	_, err := f.v.StoreBlobObject(ctx, blob.filename, blob.mime, blob.data)
	return err
}

func TestBuildLazyObjectFetchSuccessAndIterativeDiscovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	imgRec, err := v.StoreBlobObject(ctx, "remote.png", "image/png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	docNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:    "doc_remote",
		Title: "Remote Doc",
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{"type": "paragraph", "id": "p_1", "content": []any{map[string]any{"type": "text", "text": "Fetched payload text"}}},
				map[string]any{"type": "image", "id": "img_r", "attrs": map[string]any{"assetId": imgRec.SHA256, "altText": "Remote Img"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, payloadBytes, err := v.ReadObjectBytes(ctx, docNode.Payload.ObjectID)
	if err != nil {
		t.Fatal(err)
	}
	payloadSHA := docNode.Payload.ObjectID

	// Simulate remote-only deferred objects by removing both locally.
	if _, err := v.RemoveObject(ctx, payloadSHA); err != nil {
		t.Fatal(err)
	}
	if _, err := v.RemoveObject(ctx, imgRec.SHA256); err != nil {
		t.Fatal(err)
	}

	fetcher := &fakeObjectFetcher{
		v: v,
		objects: map[string]struct{ filename, mime string; data []byte }{
			payloadSHA:    {filename: docNode.Payload.Filename, mime: docNode.Payload.MimeType, data: payloadBytes},
			imgRec.SHA256: {filename: "remote.png", mime: "image/png", data: tinyPNG},
		},
	}

	outDir := filepath.Join(t.TempDir(), "dist")
	report, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
		Fetcher:   fetcher,
	})
	if err != nil {
		t.Fatalf("Build with fetcher: %v", err)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected 0 warnings after lazy fetch, got %+v", report.Warnings)
	}
	if !slices.Contains(fetcher.ensuredNodes, docNode.ID) {
		t.Fatalf("expected EnsureNodeObjects called for %s, got %v", docNode.ID, fetcher.ensuredNodes)
	}
	if !slices.Contains(fetcher.fetchedIDs, payloadSHA) || !slices.Contains(fetcher.fetchedIDs, imgRec.SHA256) {
		t.Fatalf("expected iterative fetch of payload and inline image, got %v", fetcher.fetchedIDs)
	}

	doc := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outDir, "data", "docs", docNode.ID+".json"))
	if doc.Degraded || doc.Body == nil {
		t.Fatalf("expected non-degraded doc after fetch, got %+v", doc)
	}
	if ref := doc.Assets[imgRec.SHA256]; ref.Missing || ref.URL != "./assets/"+imgRec.SHA256+".png" {
		t.Fatalf("expected exported inline image after iterative fetch, got %+v", ref)
	}
}

func TestBuildLazyObjectFetchFailureDegradesWithoutAborting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	imgRec, err := v.StoreBlobObject(ctx, "lost.png", "image/png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	docNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		ID:    "doc_partial",
		Title: "Partial Doc",
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{"type": "paragraph", "id": "p_1", "content": []any{map[string]any{"type": "text", "text": "Still readable"}}},
				map[string]any{"type": "image", "id": "img_lost", "attrs": map[string]any{"assetId": imgRec.SHA256}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.RemoveObject(ctx, imgRec.SHA256); err != nil {
		t.Fatal(err)
	}

	// Subcase 1: fetcher configured, returns error.
	outFail := filepath.Join(t.TempDir(), "dist-fail")
	reportFail, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outFail,
		Fetcher: sitepublish.ObjectFetcherFunc(func(ctx context.Context, objectID string) error {
			return errors.New("webdav 503 unavailable")
		}),
	})
	if err != nil {
		t.Fatalf("Build must not abort on fetch error: %v", err)
	}
	if len(reportFail.Warnings) == 0 {
		t.Fatalf("expected structured warning on fetch error")
	}
	w := reportFail.Warnings[0]
	if w.NodeID != docNode.ID || w.ObjectID != imgRec.SHA256 || w.Kind != "missing_object" || !strings.Contains(w.Message, "webdav 503 unavailable") {
		t.Fatalf("unexpected warning: %+v", w)
	}
	docFail := readJSONFile[sitepublish.DocPayload](t, filepath.Join(outFail, "data", "docs", docNode.ID+".json"))
	if !docFail.Assets[imgRec.SHA256].Missing || !slices.Contains(docFail.MissingObjects, imgRec.SHA256) {
		t.Fatalf("expected missing marker on doc asset, got %+v", docFail)
	}

	// Subcase 2: no fetcher configured (nil).
	outNil := filepath.Join(t.TempDir(), "dist-nil")
	reportNil, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outNil,
	})
	if err != nil {
		t.Fatalf("Build must not abort when fetcher is nil: %v", err)
	}
	if len(reportNil.Warnings) == 0 || reportNil.Warnings[0].ObjectID != imgRec.SHA256 {
		t.Fatalf("expected missing_object warning when fetcher is nil, got %+v", reportNil.Warnings)
	}
}

func TestBuildEmptyVaultAndManifestIncrementalCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v, _ := newTestVault(t)

	outDir := filepath.Join(t.TempDir(), "dist")

	// Empty vault builds validly with overview home.
	emptyReport, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
		SiteFS:    testSiteFS(),
	})
	if err != nil {
		t.Fatalf("Build empty vault: %v", err)
	}
	if !emptyReport.HomeIsOverview || emptyReport.DocCount != 0 || emptyReport.HasPDF {
		t.Fatalf("unexpected empty report: %+v", emptyReport)
	}

	// Add user-owned file CNAME that must survive incremental rebuilds.
	cnamePath := filepath.Join(outDir, "CNAME")
	if err := os.WriteFile(cnamePath, []byte("notes.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Publish with a PDF -> pdfjs/ and doc JSON created.
	pdfRec, err := v.StoreBlobObject(ctx, "guide.pdf", "application/pdf", []byte("%PDF-1.4\n"))
	if err != nil {
		t.Fatal(err)
	}
	pdfNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		ID:      "doc_temp_pdf",
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Temp PDF",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256,
			Filename: "guide.pdf",
			MimeType: "application/pdf",
			ByteSize: pdfRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
		SiteFS:    testSiteFS(),
	}); err != nil {
		t.Fatalf("Build with pdf: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "pdfjs", "pdf.worker.min.mjs")); err != nil {
		t.Fatalf("expected pdfjs/ present: %v", err)
	}

	// Delete PDF node and rebuild -> stale doc JSON, asset, and pdfjs/ removed; CNAME preserved.
	if _, err := v.DeleteNode(ctx, pdfNode.ID); err != nil {
		t.Fatal(err)
	}
	rebuildReport, err := sitepublish.Build(ctx, sitepublish.BuildOptions{
		Vault:     v,
		Config:    sitepublish.DefaultPublishConfig(),
		OutputDir: outDir,
		SiteFS:    testSiteFS(),
	})
	if err != nil {
		t.Fatalf("Build after removing pdf: %v", err)
	}
	if rebuildReport.HasPDF || len(rebuildReport.RemovedFiles) == 0 {
		t.Fatalf("expected stale files removed, got %+v", rebuildReport)
	}
	for _, gone := range []string{
		filepath.Join(outDir, "pdfjs"),
		filepath.Join(outDir, "data", "docs", pdfNode.ID+".json"),
		filepath.Join(outDir, "assets", pdfRec.SHA256+".pdf"),
	} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected stale path %s removed, stat err=%v", gone, err)
		}
	}
	cnameData, err := os.ReadFile(cnamePath)
	if err != nil || string(cnameData) != "notes.example.com\n" {
		t.Fatalf("user file CNAME was not preserved: data=%q err=%v", string(cnameData), err)
	}
}
