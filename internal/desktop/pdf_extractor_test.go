package desktop_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

func TestExtractPDFPagesDecodesOffscreenWorkerResult(t *testing.T) {
	ctx := context.Background()
	validSHA := strings.Repeat("a", 64)
	var gotScript string
	extractor := desktop.NewOffscreenPDFTextExtractorWithEvaluator(func(_ context.Context, script string) (any, error) {
		gotScript = script
		return map[string]any{
			"ok":        true,
			"pageCount": 2,
			"pages": []any{
				map[string]any{"page": 1, "text": "第一页"},
				map[string]any{"page": 2, "text": "第二页"},
			},
		}, nil
	})
	defer extractor.Close()
	res, err := extractor.ExtractPDFPages(ctx, vault.PDFPageExtractionRequest{ObjectID: validSHA})
	if err != nil {
		t.Fatalf("ExtractPDFPages success: %v", err)
	}
	if len(res.Pages) != 2 || res.Pages[0].Page != 1 || res.Pages[0].Text != "第一页" || res.Pages[1].Page != 2 || res.Pages[1].Text != "第二页" {
		t.Fatalf("decoded pages = %+v", res.Pages)
	}
	if !strings.Contains(gotScript, "mygo://asset/"+validSHA) {
		t.Fatalf("extraction script did not pass asset URL: %s", gotScript)
	}

	failing := desktop.NewOffscreenPDFTextExtractorWithEvaluator(func(context.Context, string) (any, error) {
		return map[string]any{"ok": false, "error": "pdf decode failed"}, nil
	})
	defer failing.Close()
	if _, err := failing.ExtractPDFPages(ctx, vault.PDFPageExtractionRequest{ObjectID: validSHA}); err == nil || !strings.Contains(err.Error(), "pdf decode failed") {
		t.Fatalf("ok=false extraction err = %v", err)
	}

	invalid := desktop.NewOffscreenPDFTextExtractor()
	defer invalid.Close()
	if _, err := invalid.ExtractPDFPages(ctx, vault.PDFPageExtractionRequest{ObjectID: "not-a-sha"}); err == nil || errors.Is(err, nil) {
		t.Fatalf("invalid asset id err = %v", err)
	}
}
