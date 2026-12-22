package desktop

import (
	"errors"
	"testing"

	"github.com/jacktea/gota/internal/vault"
)

func TestDecodePDFExtractionResult(t *testing.T) {
	res, err := decodePDFExtractionResult(map[string]any{
		"ok":        true,
		"pageCount": 2,
		"pages": []any{
			map[string]any{"page": 1, "text": "第一页"},
			map[string]any{"page": 2, "text": "第二页"},
		},
	})
	if err != nil {
		t.Fatalf("decode success: %v", err)
	}
	if len(res.Pages) != 2 || res.Pages[0].Page != 1 || res.Pages[0].Text != "第一页" || res.Pages[1].Text != "第二页" {
		t.Fatalf("decoded pages = %+v", res.Pages)
	}
	if _, err := decodePDFExtractionResult(map[string]any{"ok": false, "error": "pdf decode failed"}); err == nil {
		t.Fatalf("expected error for ok=false")
	}
	extractor := NewOffscreenPDFTextExtractor()
	defer extractor.Close()
	if _, err := extractor.ExtractPDFPages(t.Context(), vault.PDFPageExtractionRequest{AssetID: "not-a-sha"}); err == nil || errors.Is(err, nil) {
		t.Fatalf("invalid asset id err = %v", err)
	}
}
