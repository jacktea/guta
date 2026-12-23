package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

// DefaultPDFExtractionTimeout bounds one hidden-WebView PDF extraction call.
const DefaultPDFExtractionTimeout = 90 * time.Second

type pdfExtractionJSResult struct {
	Ok        bool   `json:"ok"`
	Error     string `json:"error"`
	PageCount int    `json:"pageCount"`
	Pages     []struct {
		Page int    `json:"page"`
		Text string `json:"text"`
	} `json:"pages"`
}

// OffscreenPDFTextExtractor extracts deterministic per-page PDF text using a
// hidden offscreen WebView running @jacktea/pdf-viewer-component's
// createHeadlessViewer() + getDocumentModel(). It symmetrizes hidden WebView
// lifecycle management with OffscreenMermaidRenderer via offscreenWebView.
type pdfExtractionEvaluator func(ctx context.Context, script string) (any, error)

type OffscreenPDFTextExtractor struct {
	sem       chan struct{}
	opMu      sync.Mutex
	offscreen offscreenWebView
	timeout   time.Duration
	eval      pdfExtractionEvaluator
}

// NewOffscreenPDFTextExtractor creates a reusable offscreen PDF text extractor.
func NewOffscreenPDFTextExtractor() *OffscreenPDFTextExtractor {
	return &OffscreenPDFTextExtractor{
		sem: make(chan struct{}, 1),
		offscreen: offscreenWebView{
			route:       "/?mode=pdf-extract",
			readyGlobal: "__gotaExtractPdfPages",
			title:       "Gota Offscreen PDF Text Extractor",
		},
		timeout: DefaultPDFExtractionTimeout,
	}
}

// NewOffscreenPDFTextExtractorWithEvaluator constructs an extractor whose
// hidden-WebView evaluation step is supplied by the caller (deterministic
// desktop/service tests and embedders). It exercises the same public
// ExtractPDFPages validation, timeout, and result-decoding path.
func NewOffscreenPDFTextExtractorWithEvaluator(eval func(ctx context.Context, script string) (any, error)) *OffscreenPDFTextExtractor {
	e := NewOffscreenPDFTextExtractor()
	if eval != nil {
		e.eval = eval
	}
	return e
}

// SetTimeout overrides the per-extraction timeout (primarily for tests).
func (e *OffscreenPDFTextExtractor) SetTimeout(timeout time.Duration) {
	if e == nil || timeout <= 0 {
		return
	}
	e.opMu.Lock()
	e.timeout = timeout
	e.opMu.Unlock()
}

// Close destroys the hidden WebView window and releases document memory.
func (e *OffscreenPDFTextExtractor) Close() {
	if e == nil {
		return
	}
	e.opMu.Lock()
	e.offscreen.destroy()
	e.opMu.Unlock()
}

// ExtractPDFPages implements vault.PDFPageExtractor using the hidden WebView.
// It loads the PDF asset through mygo://asset/<sha> with the same offline PDF.js
// resources as the interactive PDF plugin, calls createHeadlessViewer() +
// getDocumentModel(), then unloads/destroys the viewer inside the page.
func (e *OffscreenPDFTextExtractor) ExtractPDFPages(ctx context.Context, req vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
	if e == nil {
		return vault.PDFPageExtraction{}, errors.New("desktop: nil offscreen PDF extractor")
	}
	sha, err := vault.NormalizeObjectSHA256(req.ObjectID)
	if err != nil {
		return vault.PDFPageExtraction{}, fmt.Errorf("desktop: invalid PDF object id: %w", err)
	}
	// Honor cancellation/timeouts while waiting for the single hidden WebView.
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return vault.PDFPageExtraction{}, ctx.Err()
	}

	e.opMu.Lock()
	defer e.opMu.Unlock()
	timeout := e.timeout
	if timeout <= 0 {
		timeout = DefaultPDFExtractionTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	assetURL := "mygo://asset/" + sha
	urlJSON, err := json.Marshal(assetURL)
	if err != nil {
		return vault.PDFPageExtraction{}, err
	}
	script := fmt.Sprintf(`
if (typeof window.__gotaExtractPdfPages !== "function") {
  throw new Error("PDF offscreen worker not initialized");
}
return await window.__gotaExtractPdfPages(%s);
`, string(urlJSON))
	if e.eval != nil {
		raw, err := e.eval(runCtx, script)
		if err != nil {
			if runCtx.Err() != nil {
				return vault.PDFPageExtraction{}, runCtx.Err()
			}
			return vault.PDFPageExtraction{}, fmt.Errorf("desktop: eval PDF extraction: %w", err)
		}
		return decodePDFExtractionResult(raw)
	}

	page, err := e.offscreen.ensureReady(runCtx)
	if err != nil {
		if runCtx.Err() != nil {
			return vault.PDFPageExtraction{}, runCtx.Err()
		}
		return vault.PDFPageExtraction{}, err
	}
	raw, err := page.EvalContext(runCtx, script)
	if err != nil {
		// Destroy the hidden window so any in-flight PDF.js decode/render is
		// aborted and document memory is released.
		e.offscreen.destroy()
		if runCtx.Err() != nil {
			return vault.PDFPageExtraction{}, runCtx.Err()
		}
		return vault.PDFPageExtraction{}, fmt.Errorf("desktop: eval PDF extraction: %w", err)
	}
	res, err := decodePDFExtractionResult(raw)
	if err != nil {
		return vault.PDFPageExtraction{}, err
	}
	return res, nil
}

func decodePDFExtractionResult(raw any) (vault.PDFPageExtraction, error) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return vault.PDFPageExtraction{}, fmt.Errorf("desktop: encode PDF extraction result: %w", err)
	}
	var decoded pdfExtractionJSResult
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return vault.PDFPageExtraction{}, fmt.Errorf("desktop: decode PDF extraction result: %w", err)
	}
	if !decoded.Ok {
		msg := decoded.Error
		if msg == "" {
			msg = "unknown error"
		}
		return vault.PDFPageExtraction{}, fmt.Errorf("desktop: PDF text extraction failed: %s", msg)
	}
	out := vault.PDFPageExtraction{Pages: make([]vault.PDFPage, 0, len(decoded.Pages))}
	for _, p := range decoded.Pages {
		out.Pages = append(out.Pages, vault.PDFPage{Page: p.Page, Text: p.Text})
	}
	return out, nil
}
