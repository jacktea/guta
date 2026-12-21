package export_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jacktea/gota/internal/export"
)

func TestProbeTypstMissingReturnsClearGuidance(t *testing.T) {
	t.Parallel()

	cacheDir := filepath.Join(t.TempDir(), "typst-cache")
	status, err := export.ProbeTypstEnvironment(export.ProbeOptions{
		ExplicitBinPath: "/definitely/missing/typst-binary",
		DisableFallback: true,
		CacheDir:        cacheDir,
	})
	if err != nil {
		t.Fatalf("ProbeTypstEnvironment() unexpected error: %v", err)
	}
	if status.Available {
		t.Fatalf("expected Available=false when typst is missing, got %+v", status)
	}
	if status.Guidance == "" {
		t.Fatalf("expected actionable Guidance when typst is missing")
	}
	if status.PackageCacheDir != cacheDir {
		t.Fatalf("PackageCacheDir = %q, want %q", status.PackageCacheDir, cacheDir)
	}
	mitexToml := filepath.Join(cacheDir, "preview", "mitex", "0.2.7", "typst.toml")
	if _, err := os.Stat(mitexToml); err != nil {
		t.Fatalf("expected embedded mitex cache extracted at %s: %v", mitexToml, err)
	}

	_, compileErr := export.CompileFormulaPDF(context.Background(), status, `E = mc^2`)
	if !errors.Is(compileErr, export.ErrTypstUnavailable) {
		t.Fatalf("CompileFormulaPDF error = %v, want ErrTypstUnavailable", compileErr)
	}
}

func TestProbeTypstAndCompileFormulaPDFWithEmbeddedMitex(t *testing.T) {
	t.Parallel()

	cacheDir := filepath.Join(t.TempDir(), "typst-cache")
	status, err := export.ProbeTypstEnvironment(export.ProbeOptions{
		CacheDir: cacheDir,
	})
	if err != nil {
		t.Fatalf("ProbeTypstEnvironment() failed: %v", err)
	}
	if !status.Available {
		t.Skipf("typst binary not installed on host (guidance: %s)", status.Guidance)
	}
	if len(status.FontPaths) == 0 {
		t.Fatalf("expected at least one discovered system font path")
	}

	pdf, err := export.CompileFormulaPDF(context.Background(), status, `\frac{\alpha + \beta}{\sqrt{x^2 + 1}} = E = mc^2`)
	if err != nil {
		t.Fatalf("CompileFormulaPDF() failed: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(pdf) < 512 {
		t.Fatalf("unexpected PDF output: len=%d prefix=%q", len(pdf), string(pdf[:min(len(pdf), 16)]))
	}
}
