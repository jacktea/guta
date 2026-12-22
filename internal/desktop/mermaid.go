package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

type mermaidPngResult struct {
	Ok        bool   `json:"ok"`
	PngBase64 string `json:"pngBase64"`
	WidthPx   int    `json:"widthPx"`
	HeightPx  int    `json:"heightPx"`
	Error     string `json:"error"`
}

var pngMagicHeader = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// OffscreenMermaidRenderer reuses a single hidden offscreen MyGo WebView window
// (WindowOptions{Hidden: true}) to render Mermaid diagrams to PNG without
// disturbing the main editor window.
type OffscreenMermaidRenderer struct {
	mu        sync.Mutex
	offscreen offscreenWebView
}

// NewOffscreenMermaidRenderer creates a reusable offscreen Mermaid renderer.
func NewOffscreenMermaidRenderer() *OffscreenMermaidRenderer {
	return &OffscreenMermaidRenderer{
		offscreen: offscreenWebView{
			route:       "/?mode=mermaid",
			readyGlobal: "__gotaRenderMermaidPng",
			title:       "Gota Offscreen Mermaid Renderer",
		},
	}
}

// Close destroys the underlying hidden offscreen window, if created.
func (r *OffscreenMermaidRenderer) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.offscreen.destroy()
	r.mu.Unlock()
}

// RenderPNG renders Mermaid diagram source into PNG bytes inside the hidden WebView.
func (r *OffscreenMermaidRenderer) RenderPNG(ctx context.Context, code string) ([]byte, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("desktop: empty mermaid source")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	page, err := r.offscreen.ensureReady(ctx)
	if err != nil {
		return nil, err
	}

	quotedCode, err := json.Marshal(code)
	if err != nil {
		return nil, err
	}

	evalJS := fmt.Sprintf(`
if (typeof window.__gotaRenderMermaidPng !== "function") {
  throw new Error("mermaid offscreen worker not initialized");
}
return await window.__gotaRenderMermaidPng(%s);
`, string(quotedCode))

	raw, err := page.EvalContext(ctx, evalJS)
	if err != nil {
		return nil, fmt.Errorf("desktop: eval mermaid render: %w", err)
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("desktop: encode mermaid eval result: %w", err)
	}
	var res mermaidPngResult
	if err := json.Unmarshal(encoded, &res); err != nil {
		return nil, fmt.Errorf("desktop: decode mermaid eval result: %w", err)
	}
	if !res.Ok || res.PngBase64 == "" {
		return nil, fmt.Errorf("desktop: mermaid render failed: %s", res.Error)
	}

	pngBytes, err := base64.StdEncoding.DecodeString(res.PngBase64)
	if err != nil {
		return nil, fmt.Errorf("desktop: decode mermaid png base64: %w", err)
	}
	if !bytes.HasPrefix(pngBytes, pngMagicHeader) {
		return nil, errors.New("desktop: rendered mermaid bytes lack PNG header")
	}
	return pngBytes, nil
}
