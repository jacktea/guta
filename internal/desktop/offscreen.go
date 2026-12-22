package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo"
)

// offscreenWebView manages one hidden MyGo WebView window used for offscreen
// work (Mermaid rendering, PDF text extraction). Callers must serialize access.
type offscreenWebView struct {
	route       string
	readyGlobal string
	title       string
	win         *mygo.Window
}

// ensureReady returns a ready page, creating/recreating the hidden window when
// necessary. The window is loaded with the configured route and waits until the
// frontend exposes readyGlobal as a function.
func (o *offscreenWebView) ensureReady(ctx context.Context) (*mygo.Page, error) {
	if o == nil {
		return nil, errors.New("desktop: nil offscreen webview")
	}
	readyExpr := fmt.Sprintf(`return typeof window[%s] === "function";`, mustJSONString(o.readyGlobal))
	if o.win != nil {
		if page := o.win.Page(); page != nil {
			if ready, err := mygo.EvalAs[bool](page, readyExpr); err == nil && ready {
				return page, nil
			}
		}
		o.destroy()
	}

	// Create the hidden window without a URL first so OnDidFinishLoad is armed
	// before LoadURL triggers navigation (avoids missed-event races).
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  o.title,
		Width:  960,
		Height: 720,
		Hidden: true,
	})
	page := win.Page()
	if page == nil {
		win.Destroy()
		return nil, errors.New("desktop: hidden offscreen window has no web page")
	}

	loaded := make(chan struct{}, 1)
	off := page.OnDidFinishLoad(func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	defer off()

	if err := page.LoadURL(o.route); err != nil {
		win.Destroy()
		return nil, fmt.Errorf("desktop: load offscreen worker %q: %w", o.route, err)
	}

	waitTimer := time.NewTimer(15 * time.Second)
	defer waitTimer.Stop()
	select {
	case <-loaded:
	case <-waitTimer.C:
		win.Destroy()
		return nil, fmt.Errorf("desktop: timed out waiting for hidden webview %q load", o.route)
	case <-ctx.Done():
		win.Destroy()
		return nil, ctx.Err()
	}

	readyDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(readyDeadline) {
		ready, err := mygo.EvalAs[bool](page, readyExpr)
		if err == nil && ready {
			o.win = win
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
	return nil, fmt.Errorf("desktop: offscreen worker %q did not initialize in time", o.route)
}

// destroy closes and clears the underlying hidden window.
func (o *offscreenWebView) destroy() {
	if o == nil {
		return
	}
	if o.win != nil {
		o.win.Destroy()
		o.win = nil
	}
}

func mustJSONString(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(raw)
}
