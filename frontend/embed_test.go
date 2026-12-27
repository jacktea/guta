package frontend_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/jacktea/guta/frontend"
)

func TestDistFSEmbedsOfflinePDFJSAssets(t *testing.T) {
	dist := frontend.DistFS()
	for _, path := range []string{
		"index.html",
		"pdfjs/pdf.worker.min.mjs",
		"pdfjs/cmaps/Adobe-GB1-UCS2.bcmap",
		"pdfjs/standard_fonts/LiberationSans-Regular.ttf",
	} {
		info, err := fs.Stat(dist, path)
		if err != nil {
			t.Fatalf("embedded dist missing %s: %v", path, err)
		}
		if info.IsDir() || info.Size() == 0 {
			t.Fatalf("embedded dist %s is empty/dir", path)
		}
	}
}

func TestSiteDistFSEmbedsSlimReadOnlyAssets(t *testing.T) {
	site := frontend.SiteDistFS()
	for _, path := range []string{
		"index.html",
		"pdfjs/pdf.worker.min.mjs",
		"pdfjs/cmaps/Adobe-GB1-UCS2.bcmap",
		"pdfjs/standard_fonts/LiberationSans-Regular.ttf",
	} {
		info, err := fs.Stat(site, path)
		if err != nil {
			t.Fatalf("embedded dist-site missing %s: %v", path, err)
		}
		if info.IsDir() || info.Size() == 0 {
			t.Fatalf("embedded dist-site %s is empty/dir", path)
		}
	}

	pdfjsEntries, err := fs.ReadDir(site, "pdfjs")
	if err != nil {
		t.Fatalf("read dist-site/pdfjs: %v", err)
	}
	allowedPdfjs := map[string]bool{
		"pdf.worker.min.mjs": true,
		"cmaps":              true,
		"standard_fonts":     true,
	}
	for _, entry := range pdfjsEntries {
		if !allowedPdfjs[entry.Name()] {
			t.Fatalf("unexpected entry in dist-site/pdfjs: %s", entry.Name())
		}
	}

	var appJSFiles int
	err = fs.WalkDir(site, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		lower := strings.ToLower(path)
		if strings.Contains(lower, "pdf_tools_bg.wasm") || strings.Contains(lower, "pdf-tools-worker") {
			t.Fatalf("forbidden pdf tools asset in dist-site: %s", path)
		}
		if strings.HasPrefix(path, "app/") && strings.HasSuffix(path, ".js") {
			appJSFiles++
			data, err := fs.ReadFile(site, path)
			if err != nil {
				return err
			}
			content := string(data)
			for _, forbidden := range []string{
				"pdf_tools_bg.wasm",
				"drawing-board-designer",
				"codemirror",
				"ProseMirror",
				"@tiptap",
			} {
				if strings.Contains(content, forbidden) {
					t.Fatalf("forbidden token %q found in %s", forbidden, path)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk dist-site: %v", err)
	}
	if appJSFiles == 0 {
		t.Fatal("expected JS chunks under dist-site/app/")
	}
}
