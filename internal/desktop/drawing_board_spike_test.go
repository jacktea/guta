package desktop_test

import (
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/desktop"
)

func validDrawingBoardSpikeReport() desktop.DrawingBoardSpikeReport {
	workerNames := []string{
		"flow-product-worker",
		"legacy-product-worker",
		"sequence-product-worker",
		"tiered-product-worker",
		"worker-entry",
	}
	workers := make([]desktop.DrawingBoardSpikeWorker, 0, len(workerNames))
	for _, name := range workerNames {
		workers = append(workers, desktop.DrawingBoardSpikeWorker{
			URL:              "mygo://localhost/assets/" + name + "-abc123.js",
			Name:             "drawing-board-layout-" + name,
			Type:             "module",
			State:            "message",
			FetchStatus:      200,
			ContentType:      "text/javascript; charset=utf-8",
			FirstMessageAtMs: 120,
		})
	}
	engines := []desktop.DrawingBoardSpikeEngine{
		{Engine: "flow-product-worker", Status: "preview", DurationMs: 30, ResultEngineID: "flowchart"},
		{Engine: "legacy-product-worker", Status: "preview", DurationMs: 30, ResultEngineID: "legacy-v1"},
		{Engine: "tiered-product-worker", Status: "preview", DurationMs: 30, ResultEngineID: "tiered-architecture"},
		{Engine: "worker-entry-elk", Status: "preview", DurationMs: 30, ResultEngineID: "elk"},
		{Engine: "sequence-product-worker", Status: "preview", DurationMs: 30, ResultEngineID: "sequence"},
	}
	return desktop.DrawingBoardSpikeReport{
		OK:                true,
		Href:              "mygo://localhost/drawing-board-spike.html",
		Origin:            "mygo://localhost",
		UserAgent:         "Mozilla/5.0",
		ModuleImportMs:    100,
		PrepareSchemaMs:   2,
		MountMs:           150,
		FirstFrameMs:      260,
		ToSvgMs:           15,
		SvgLength:         4200,
		SvgHasShapeText:   true,
		PngMs:             35,
		PngBytes:          2048,
		PngType:           "image/png",
		PngMagicOK:        true,
		ElementConnected:  true,
		ShadowRootPresent: true,
		CanvasPresent:     true,
		ElementRect:       desktop.DrawingBoardSpikeRect{Width: 1200, Height: 780},
		SchemaOK:          true,
		Workers:           workers,
		Engines:           engines,
		CompletedAt:       900,
	}
}

func TestValidateDrawingBoardSpikeReportAcceptsCompletePass(t *testing.T) {
	report := validDrawingBoardSpikeReport()
	if err := desktop.ValidateDrawingBoardSpikeReport(report); err != nil {
		t.Fatalf("valid report rejected: %v", err)
	}
}

func TestValidateDrawingBoardSpikeReportRejectsIncompleteEvidence(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*desktop.DrawingBoardSpikeReport)
		want   string
	}{
		{
			name:   "not ok",
			mutate: func(r *desktop.DrawingBoardSpikeReport) { r.OK = false; r.Error = "boom" },
			want:   "boom",
		},
		{
			name:   "wrong origin",
			mutate: func(r *desktop.DrawingBoardSpikeReport) { r.Href = "http://localhost/" },
			want:   "mygo://localhost",
		},
		{
			name:   "component not mounted",
			mutate: func(r *desktop.DrawingBoardSpikeReport) { r.ElementConnected = false },
			want:   "element",
		},
		{
			name:   "missing canvas",
			mutate: func(r *desktop.DrawingBoardSpikeReport) { r.CanvasPresent = false },
			want:   "canvas",
		},
		{
			name:   "missing shape text in svg",
			mutate: func(r *desktop.DrawingBoardSpikeReport) { r.SvgHasShapeText = false },
			want:   "svg",
		},
		{
			name:   "invalid png",
			mutate: func(r *desktop.DrawingBoardSpikeReport) { r.PngMagicOK = false },
			want:   "png",
		},
		{
			name: "missing worker",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.Workers = r.Workers[:4]
			},
			want: "worker",
		},
		{
			name: "worker did not respond",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.Workers[0].State = "created"
			},
			want: "worker",
		},
		{
			name: "worker wrong mime",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.Workers[1].ContentType = "text/plain"
			},
			want: "javascript",
		},
		{
			name: "worker wrong origin",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.Workers[2].URL = "https://example.test/assets/sequence-product-worker.js"
			},
			want: "mygo://localhost",
		},
		{
			name: "worker error",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.WorkerErrors = []string{"boom"}
			},
			want: "worker",
		},
		{
			name: "engine failed",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.Engines[3].Status = "failed"
			},
			want: "engine",
		},
		{
			name: "csp violation",
			mutate: func(r *desktop.DrawingBoardSpikeReport) {
				r.CSPViolations = []string{"worker-src blocked mygo://localhost/assets/x.js"}
			},
			want: "CSP",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := validDrawingBoardSpikeReport()
			tc.mutate(&report)
			err := desktop.ValidateDrawingBoardSpikeReport(report)
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.want)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}
