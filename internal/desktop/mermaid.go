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
	"time"

	"github.com/egoist/mygo"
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
	mu  sync.Mutex
	win *mygo.Window
}

// NewOffscreenMermaidRenderer creates a reusable offscreen Mermaid renderer.
func NewOffscreenMermaidRenderer() *OffscreenMermaidRenderer {
	return &OffscreenMermaidRenderer{}
}

// Close destroys the underlying hidden offscreen window, if created.
func (r *OffscreenMermaidRenderer) Close() {
	r.mu.Lock()
	win := r.win
	r.win = nil
	r.mu.Unlock()
	if win != nil {
		win.Destroy()
	}
}

func (r *OffscreenMermaidRenderer) ensureReady(ctx context.Context) (*mygo.Page, error) {
	if r.win != nil {
		if page := r.win.Page(); page != nil {
			if ready, err := mygo.EvalAs[bool](page, `return typeof window.__gotaRenderMermaidPng === "function";`); err == nil && ready {
				return page, nil
			}
		}
		r.win.Destroy()
		r.win = nil
	}

	// Create the hidden window without a URL first so OnDidFinishLoad is armed
	// before LoadURL triggers navigation (avoids missed-event races).
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  "Gota Offscreen Mermaid Renderer",
		Width:  960,
		Height: 720,
		Hidden: true,
	})
	page := win.Page()
	if page == nil {
		win.Destroy()
		return nil, errors.New("desktop: hidden mermaid window has no web page")
	}

	loaded := make(chan struct{}, 1)
	off := page.OnDidFinishLoad(func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	defer off()

	if err := page.LoadURL("/?mode=mermaid"); err != nil {
		win.Destroy()
		return nil, fmt.Errorf("desktop: load offscreen mermaid worker: %w", err)
	}

	waitTimer := time.NewTimer(15 * time.Second)
	defer waitTimer.Stop()
	select {
	case <-loaded:
	case <-waitTimer.C:
		win.Destroy()
		return nil, errors.New("desktop: timed out waiting for hidden mermaid webview load")
	case <-ctx.Done():
		win.Destroy()
		return nil, ctx.Err()
	}

	readyDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(readyDeadline) {
		ready, err := mygo.EvalAs[bool](page, `return typeof window.__gotaRenderMermaidPng === "function";`)
		if err == nil && ready {
			r.win = win
			return page, nil
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			win.Destroy()
			return nil, ctx.Err()
		}
	}

	win.Destroy()
	return nil, errors.New("desktop: mermaid offscreen worker did not initialize in time")
}

// RenderPNG renders Mermaid diagram source into PNG bytes inside the hidden WebView.
func (r *OffscreenMermaidRenderer) RenderPNG(ctx context.Context, code string) ([]byte, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("desktop: empty mermaid source")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	page, err := r.ensureReady(ctx)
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
