package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

// RenderMermaidPNG renders Mermaid diagram source into PNG bytes using a hidden
// offscreen MyGo WebView window (WindowOptions{Hidden: true}).
// Must be called after mygo.App is running; safe from background goroutines.
func RenderMermaidPNG(ctx context.Context, code string) ([]byte, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("desktop: empty mermaid source")
	}

	loaded := make(chan struct{}, 1)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  "Gota Offscreen Mermaid Renderer",
		Width:  960,
		Height: 720,
		Hidden: true,
		URL:    "/?mode=mermaid",
	})
	defer win.Destroy()

	page := win.Page()
	if page == nil {
		return nil, errors.New("desktop: hidden mermaid window has no web page")
	}

	off := page.OnDidFinishLoad(func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	defer off()

	// Wait for page load or early worker readiness.
	waitDeadline := time.NewTimer(15 * time.Second)
	defer waitDeadline.Stop()
	select {
	case <-loaded:
	case <-waitDeadline.C:
		return nil, errors.New("desktop: timed out waiting for hidden mermaid webview load")
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// Poll briefly until React mount exposes __gotaRenderMermaidPng.
	readyDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(readyDeadline) {
		ready, err := mygo.EvalAs[bool](page, `return typeof window.__gotaRenderMermaidPng === "function";`)
		if err == nil && ready {
			break
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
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
