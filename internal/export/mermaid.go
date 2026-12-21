package export

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

// MermaidRenderer renders one Mermaid diagram source to PNG bytes. Production
// supplies desktop.OffscreenMermaidRenderer backed by a hidden offscreen WebView;
// tests inject a deterministic fake.
type MermaidRenderer interface {
	RenderPNG(ctx context.Context, code string) ([]byte, error)
}

// MermaidRendererFunc adapts a function to MermaidRenderer.
type MermaidRendererFunc func(ctx context.Context, code string) ([]byte, error)

// RenderPNG implements MermaidRenderer.
func (f MermaidRendererFunc) RenderPNG(ctx context.Context, code string) ([]byte, error) {
	return f(ctx, code)
}

// MermaidRenderReport summarizes a batch pre-render pass.
type MermaidRenderReport struct {
	Diagrams int               `json:"diagrams"`
	Rendered int               `json:"rendered"`
	Failed   int               `json:"failed"`
	Errors   map[string]string `json:"errors,omitempty"`
	Renders  map[string]*transfer.MermaidRender
}

// RenderMermaidBatch deduplicates already-collected diagrams by canonical source
// SHA-256 and renders each unique source once through the supplied renderer.
// Individual render failures are reported in the result rather than aborting the
// whole export; DocFabric exporters degrade the affected block with a warning.
func RenderMermaidBatch(ctx context.Context, renderer MermaidRenderer, diagrams []transfer.MermaidDiagramRef) MermaidRenderReport {
	report := MermaidRenderReport{
		Diagrams: len(diagrams),
		Renders:  make(map[string]*transfer.MermaidRender, len(diagrams)),
	}
	if len(diagrams) == 0 || renderer == nil {
		return report
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, diagram := range diagrams {
		sha := diagram.CodeSha256
		if sha == "" {
			sha = transfer.MermaidCodeSha256(diagram.Code)
		}
		if sha == "" {
			continue
		}
		if _, exists := report.Renders[sha]; exists {
			continue
		}
		png, err := renderer.RenderPNG(ctx, diagram.Code)
		if err != nil {
			report.Failed++
			if report.Errors == nil {
				report.Errors = make(map[string]string)
			}
			report.Errors[sha] = err.Error()
			continue
		}
		if len(png) == 0 || !bytes.HasPrefix(png, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			report.Failed++
			if report.Errors == nil {
				report.Errors = make(map[string]string)
			}
			report.Errors[sha] = "renderer returned invalid PNG data"
			continue
		}
		w, h := pngDimensions(png)
		report.Renders[sha] = &transfer.MermaidRender{
			CodeSha256: sha,
			MediaType:  "image/png",
			ByteSize:   int64(len(png)),
			WidthPx:    w,
			HeightPx:   h,
			Data:       png,
		}
		report.Rendered++
	}
	return report
}

// MermaidResolverFromRenders returns a transfer.FuncResolver Mermaid callback
// backed by pre-rendered PNG bytes.
func MermaidResolverFromRenders(renders map[string]*transfer.MermaidRender) func(ctx context.Context, codeSha256 string) (*transfer.MermaidRender, error) {
	return func(_ context.Context, codeSha256 string) (*transfer.MermaidRender, error) {
		if renders == nil {
			return nil, nil
		}
		return renders[codeSha256], nil
	}
}

// MermaidMemoizer wraps a renderer and remembers successful renders by canonical
// source so repeated exports reuse cached PNG bytes within the process lifetime.
type MermaidMemoizer struct {
	mu       sync.Mutex
	renderer MermaidRenderer
	cache    map[string]*transfer.MermaidRender
}

// NewMermaidMemoizer creates a process-local rendering cache around renderer.
func NewMermaidMemoizer(renderer MermaidRenderer) *MermaidMemoizer {
	return &MermaidMemoizer{renderer: renderer, cache: make(map[string]*transfer.MermaidRender)}
}

// RenderPNG implements MermaidRenderer with canonical source memoization.
func (m *MermaidMemoizer) RenderPNG(ctx context.Context, code string) ([]byte, error) {
	if m == nil {
		return nil, errors.New("export: nil mermaid renderer")
	}
	canonical := transfer.CanonicalMermaidCode(code)
	sha := transfer.MermaidCodeSha256(canonical)
	m.mu.Lock()
	cached := m.cache[sha]
	renderer := m.renderer
	m.mu.Unlock()
	if cached != nil {
		return append([]byte(nil), cached.Data...), nil
	}
	if renderer == nil {
		return nil, errors.New("export: mermaid renderer unavailable")
	}
	png, err := renderer.RenderPNG(ctx, canonical)
	if err != nil {
		return nil, err
	}
	if len(png) == 0 {
		return nil, errors.New("export: renderer returned empty PNG")
	}
	w, h := pngDimensions(png)
	m.mu.Lock()
	if m.cache == nil {
		m.cache = make(map[string]*transfer.MermaidRender)
	}
	m.cache[sha] = &transfer.MermaidRender{
		CodeSha256: sha,
		MediaType:  "image/png",
		ByteSize:   int64(len(png)),
		WidthPx:    w,
		HeightPx:   h,
		Data:       append([]byte(nil), png...),
	}
	m.mu.Unlock()
	return png, nil
}

// pngDimensions reads PNG IHDR width/height without importing image decoders.
func pngDimensions(data []byte) (int, int) {
	if len(data) < 24 || !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return 0, 0
	}
	w := int(data[16])<<24 | int(data[17])<<16 | int(data[18])<<8 | int(data[19])
	h := int(data[20])<<24 | int(data[21])<<16 | int(data[22])<<8 | int(data[23])
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return w, h
}

// MermaidRenderError formats a failed render for diagnostics.
func MermaidRenderError(sha string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("export: render mermaid %s: %w", sha, err)
}
