package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// DrawingBoardSpikeRect is the mounted <drawing-board-designer> bounding box.
type DrawingBoardSpikeRect struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// DrawingBoardSpikeWorker captures one DedicatedWorker constructed by
// @drawing-board/designer during the live WKWebView spike.
type DrawingBoardSpikeWorker struct {
	URL              string  `json:"url"`
	Name             string  `json:"name"`
	Type             string  `json:"type"`
	State            string  `json:"state"`
	Error            string  `json:"error,omitempty"`
	FirstMessageAtMs float64 `json:"firstMessageAtMs,omitempty"`
	FetchStatus      int     `json:"fetchStatus,omitempty"`
	ContentType      string  `json:"contentType,omitempty"`
	FetchError       string  `json:"fetchError,omitempty"`
}

// DrawingBoardSpikeEngine captures one layout engine preview run.
type DrawingBoardSpikeEngine struct {
	Engine         string   `json:"engine"`
	Status         string   `json:"status"`
	DurationMs     float64  `json:"durationMs"`
	ResultEngineID string   `json:"resultEngineId,omitempty"`
	Diagnostics    []string `json:"diagnostics,omitempty"`
}

// DrawingBoardSpikeReport is the structured result returned by the
// frontend drawing-board spike page inside WKWebView.
type DrawingBoardSpikeReport struct {
	OK                bool                      `json:"ok"`
	Error             string                    `json:"error,omitempty"`
	Href              string                    `json:"href"`
	Origin            string                    `json:"origin"`
	UserAgent         string                    `json:"userAgent"`
	StartedAt         float64                   `json:"startedAt"`
	VisibilityState   string                    `json:"visibilityState"`
	RafFired          bool                      `json:"rafFired"`
	WindowInnerWidth  int                       `json:"windowInnerWidth"`
	WindowInnerHeight int                       `json:"windowInnerHeight"`
	ModuleImportMs    float64                   `json:"moduleImportMs"`
	PrepareSchemaMs   float64                   `json:"prepareSchemaMs"`
	MountMs           float64                   `json:"mountMs"`
	FirstFrameMs      float64                   `json:"firstFrameMs"`
	ToSvgMs           float64                   `json:"toSvgMs"`
	SvgLength         int                       `json:"svgLength"`
	SvgHasShapeText   bool                      `json:"svgHasShapeText"`
	PngMs             float64                   `json:"pngMs"`
	PngBytes          int                       `json:"pngBytes"`
	PngType           string                    `json:"pngType"`
	PngMagicOK        bool                      `json:"pngMagicOk"`
	ElementConnected  bool                      `json:"elementConnected"`
	ShadowRootPresent bool                      `json:"shadowRootPresent"`
	CanvasPresent     bool                      `json:"canvasPresent"`
	ElementRect       DrawingBoardSpikeRect     `json:"elementRect"`
	SchemaOK          bool                      `json:"schemaOk"`
	Workers           []DrawingBoardSpikeWorker `json:"workers"`
	WorkerErrors      []string                  `json:"workerErrors"`
	Engines           []DrawingBoardSpikeEngine `json:"engines"`
	ConsoleErrors     []string                  `json:"consoleErrors"`
	ConsoleWarnings   []string                  `json:"consoleWarnings"`
	WindowErrors      []string                  `json:"windowErrors"`
	CSPViolations     []string                  `json:"cspViolations"`
	CompletedAt       float64                   `json:"completedAt"`
}

var requiredDrawingBoardWorkers = []string{
	"flow-product-worker-",
	"legacy-product-worker-",
	"sequence-product-worker-",
	"tiered-product-worker-",
	"worker-entry-",
}

// ValidateDrawingBoardSpikeReport enforces the acceptance evidence required by
// ticket 06: the designer mounts and renders under mygo://localhost/, export
// APIs succeed, and all five layout DedicatedWorkers respond with JavaScript
// MIME from the same mygo://localhost origin without errors or CSP violations.
func ValidateDrawingBoardSpikeReport(report DrawingBoardSpikeReport) error {
	if !report.OK {
		if strings.TrimSpace(report.Error) != "" {
			return fmt.Errorf("drawing-board spike failed: %s", report.Error)
		}
		return errors.New("drawing-board spike reported ok=false")
	}
	if !strings.HasPrefix(report.Href, "mygo://localhost/") {
		return fmt.Errorf("drawing-board spike ran outside mygo://localhost/ (href=%q)", report.Href)
	}
	if !report.SchemaOK {
		return errors.New("prepareViewSchema did not succeed")
	}
	if !report.ElementConnected || !report.ShadowRootPresent {
		return errors.New("drawing-board designer element did not mount with a shadow root")
	}
	if !report.CanvasPresent {
		return errors.New("drawing-board designer canvas stage did not render")
	}
	if report.ElementRect.Width <= 0 || report.ElementRect.Height <= 0 {
		return fmt.Errorf("drawing-board designer rendered with zero size: %.1fx%.1f", report.ElementRect.Width, report.ElementRect.Height)
	}
	if report.SvgLength <= 0 || !report.SvgHasShapeText {
		return fmt.Errorf("toSvg() returned an incomplete SVG (len=%d shapeText=%v)", report.SvgLength, report.SvgHasShapeText)
	}
	if report.PngBytes <= 0 || !report.PngMagicOK || !strings.Contains(strings.ToLower(report.PngType), "image/png") {
		return fmt.Errorf("svgToPngBlob() did not produce a PNG blob (bytes=%d type=%q magic=%v)", report.PngBytes, report.PngType, report.PngMagicOK)
	}
	if len(report.Workers) < len(requiredDrawingBoardWorkers) {
		return fmt.Errorf("expected at least %d DedicatedWorker instances, got %d", len(requiredDrawingBoardWorkers), len(report.Workers))
	}
	for _, worker := range report.Workers {
		if worker.State != "message" {
			return fmt.Errorf("worker %s did not respond (state=%q err=%q)", workerLabel(worker), worker.State, worker.Error)
		}
		if worker.Error != "" || worker.FetchError != "" {
			return fmt.Errorf("worker %s error: %s %s", workerLabel(worker), worker.Error, worker.FetchError)
		}
		if !strings.HasPrefix(worker.URL, "mygo://localhost/") {
			return fmt.Errorf("worker %s not loaded from mygo://localhost/ origin: %q", workerLabel(worker), worker.URL)
		}
		if worker.FetchStatus != 200 {
			return fmt.Errorf("worker %s fetch status=%d, want 200", workerLabel(worker), worker.FetchStatus)
		}
		if !strings.Contains(strings.ToLower(worker.ContentType), "javascript") {
			return fmt.Errorf("worker %s served with non-JavaScript MIME %q", workerLabel(worker), worker.ContentType)
		}
	}
	for _, prefix := range requiredDrawingBoardWorkers {
		found := false
		for _, worker := range report.Workers {
			if strings.Contains(worker.URL, prefix) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("worker bundle %s*.js was not loaded", prefix)
		}
	}
	if len(report.WorkerErrors) > 0 {
		return fmt.Errorf("worker errors: %s", strings.Join(report.WorkerErrors, "; "))
	}
	if len(report.Engines) < len(requiredDrawingBoardWorkers) {
		return fmt.Errorf("expected at least %d layout engine runs, got %d", len(requiredDrawingBoardWorkers), len(report.Engines))
	}
	for _, engine := range report.Engines {
		if engine.Status != "preview" {
			return fmt.Errorf("engine %s failed: status=%s diagnostics=%s", engine.Engine, engine.Status, strings.Join(engine.Diagnostics, "; "))
		}
		if engine.ResultEngineID == "" {
			return fmt.Errorf("engine %s returned no result engine id", engine.Engine)
		}
	}
	if len(report.WindowErrors) > 0 {
		return fmt.Errorf("window errors: %s", strings.Join(report.WindowErrors, "; "))
	}
	if len(report.CSPViolations) > 0 {
		return fmt.Errorf("CSP violations: %s", strings.Join(report.CSPViolations, "; "))
	}
	return nil
}

func workerLabel(worker DrawingBoardSpikeWorker) string {
	if strings.TrimSpace(worker.Name) != "" {
		return worker.Name
	}
	return worker.URL
}

// RunDrawingBoardSpike waits for the frontend spike page to initialize, runs
// the in-page spike, and validates the returned evidence.
func RunDrawingBoardSpike(ctx context.Context, page *mygo.Page) (*DrawingBoardSpikeReport, error) {
	if page == nil {
		return nil, errors.New("desktop: drawing-board spike page is nil")
	}
	readyDeadline := time.Now().Add(20 * time.Second)
	for {
		ready, err := mygo.EvalAs[bool](page, `return typeof window.__gotaRunDrawingBoardSpike === "function";`)
		if err == nil && ready {
			break
		}
		if time.Now().After(readyDeadline) {
			return nil, fmt.Errorf("desktop: timed out waiting for drawing-board spike page (last err=%v)", err)
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	if _, err := page.EvalContext(ctx, `window.__gotaRunDrawingBoardSpike(); return true;`); err != nil {
		return nil, fmt.Errorf("desktop: start drawing-board spike: %w", err)
	}

	var raw any
	var stage string
	for {
		result, err := page.EvalContext(ctx, `return window.__gotaDrawingBoardSpikeResult || null;`)
		if err == nil && result != nil {
			raw = result
			break
		}
		if stageValue, stageErr := mygo.EvalAs[string](page, `return window.__gotaDrawingBoardSpikeStage || "";`); stageErr == nil {
			stage = stageValue
		}
		if err != nil {
			return nil, fmt.Errorf("desktop: poll drawing-board spike result (stage=%s): %w", stage, err)
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return nil, fmt.Errorf("desktop: drawing-board spike timed out at stage %q: %w", stage, ctx.Err())
		}
	}

	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("desktop: encode drawing-board spike result: %w", err)
	}
	var report DrawingBoardSpikeReport
	if err := json.Unmarshal(encoded, &report); err != nil {
		return nil, fmt.Errorf("desktop: decode drawing-board spike result: %w", err)
	}
	if err := ValidateDrawingBoardSpikeReport(report); err != nil {
		return &report, err
	}
	return &report, nil
}
