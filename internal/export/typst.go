package export

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/DocFabric/pkg/transfer/typst"
	"github.com/jacktea/gota/internal/platform"
)

//go:embed all:mitex_cache
var embeddedMitexFS embed.FS

// ErrTypstUnavailable indicates no usable `typst` binary was found.
var ErrTypstUnavailable = typst.ErrRendererUnavailable

// ProbeOptions controls Typst and offline mitex discovery.
type ProbeOptions struct {
	ExplicitBinPath string
	DisableFallback bool
	FontPaths       []string
	CacheDir        string
}

// TypstStatus describes the resolved local Typst toolchain and offline mitex cache.
type TypstStatus struct {
	Available       bool     `json:"available"`
	BinPath         string   `json:"bin_path,omitempty"`
	FontPaths       []string `json:"font_paths,omitempty"`
	PackageCacheDir string   `json:"package_cache_dir"`
	Guidance        string   `json:"guidance,omitempty"`
}

// ProbeTypstEnvironment prepares the embedded offline mitex package cache,
// discovers system font directories, and probes for the `typst` CLI binary.
func ProbeTypstEnvironment(opts ProbeOptions) (TypstStatus, error) {
	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		base, err := platform.AppCacheDir()
		if err != nil {
			cacheDir = filepath.Join(os.TempDir(), "gota-typst-cache")
		} else {
			cacheDir = filepath.Join(base, "typst-packages")
		}
	}
	if err := extractEmbeddedMitex(cacheDir); err != nil {
		return TypstStatus{}, err
	}

	fontPaths := opts.FontPaths
	if len(fontPaths) == 0 {
		fontPaths = platform.DefaultTypstFontDirs()
	}

	binPath := resolveTypstBinary(opts.ExplicitBinPath, opts.DisableFallback)
	if binPath == "" {
		return TypstStatus{
			Available:       false,
			FontPaths:       fontPaths,
			PackageCacheDir: cacheDir,
			Guidance:        "Typst CLI was not found on PATH or standard install locations. Install Typst (e.g. `brew install typst`) or configure a custom Typst binary path in Settings.",
		}, nil
	}

	return TypstStatus{
		Available:       true,
		BinPath:         binPath,
		FontPaths:       fontPaths,
		PackageCacheDir: cacheDir,
	}, nil
}

// CompileFormulaPDF builds a minimal KDoc V1 document containing a LaTeX math
// block and compiles it offline to PDF using DocFabric's typst pipeline and
// the embedded mitex package cache.
func CompileFormulaPDF(ctx context.Context, status TypstStatus, latex string) ([]byte, error) {
	if !status.Available || strings.TrimSpace(status.BinPath) == "" {
		return nil, fmt.Errorf("%w: %s", ErrTypstUnavailable, status.Guidance)
	}

	doc := kdoc.Document{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "heading",
				"id":   "spike-heading-1",
				"attrs": map[string]any{
					"level": float64(1),
				},
				"content": []any{
					map[string]any{"type": "text", "text": "Gota Typst + Mitex Spike"},
				},
			},
			map[string]any{
				"type": "mathBlock",
				"id":   "spike-math-1",
				"attrs": map[string]any{
					"latex": latex,
					"align": "center",
				},
			},
		},
	}

	if verdict, issues := kdoc.NewFormal().Validate(doc); verdict != kdoc.VerdictValid {
		return nil, fmt.Errorf("export: validate spike kdoc (%s): %+v", verdict, issues)
	}

	bundle, err := transfer.BuildSingleDocumentBundle(ctx, &transfer.DocumentContent{
		DocumentID: "spike-formula-doc",
		Locale:     "zh-CN",
		Title:      "Gota Formula Spike",
		Body:       doc,
	}, transfer.FuncResolver{})
	if err != nil {
		return nil, fmt.Errorf("export: build bundle: %w", err)
	}

	pkg, err := typst.Generate(bundle, typst.Options{
		SingleDocument: true,
	})
	if err != nil {
		return nil, fmt.Errorf("export: generate typst source: %w", err)
	}

	compiler := typst.NewCompiler(typst.CompilerConfig{
		BinPath:         status.BinPath,
		FontPaths:       status.FontPaths,
		PackageCacheDir: status.PackageCacheDir,
	})
	res, err := compiler.Compile(ctx, pkg)
	if err != nil {
		if errors.Is(err, typst.ErrRendererUnavailable) {
			return nil, fmt.Errorf("%w: %v", ErrTypstUnavailable, err)
		}
		return nil, fmt.Errorf("export: typst compile: %w", err)
	}
	return res.PDF, nil
}

func resolveTypstBinary(explicit string, disableFallback bool) string {
	var candidates []string
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	if !disableFallback {
		candidates = append(candidates, platform.DefaultTypstBinaryCandidates()...)
	}

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		resolved, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || info.IsDir() {
			continue
		}
		return resolved
	}
	return ""
}

func extractEmbeddedMitex(targetRoot string) error {
	const root = "mitex_cache"
	return fs.WalkDir(embeddedMitexFS, root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel := strings.TrimPrefix(p, root)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return os.MkdirAll(targetRoot, 0o755)
		}
		dst := filepath.Join(targetRoot, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
			return nil
		}
		data, err := embeddedMitexFS.ReadFile(p)
		if err != nil {
			return fmt.Errorf("export: read embedded mitex file %q: %w", p, err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}
