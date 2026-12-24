package sitepublish

import (
	"testing"

	"github.com/jacktea/gota/internal/vault"
)

func TestAlignMarkdownSectionAnchorsSkipsMismatchedWithoutFallback(t *testing.T) {
	t.Parallel()

	blocks := []any{
		map[string]any{
			"type":    "heading",
			"id":      "h_real",
			"attrs":   map[string]any{"level": float64(2)},
			"content": []any{map[string]any{"type": "text", "text": "Second Heading"}},
		},
		map[string]any{
			"type":    "heading",
			"id":      "h_third",
			"attrs":   map[string]any{"level": float64(2)},
			"content": []any{map[string]any{"type": "text", "text": "Third Heading"}},
		},
	}

	sections := []vault.MarkdownSection{
		// Mismatched heading text: must NOT fall back to h_real or advance cursor.
		{Anchor: "sec_1", Level: 2, Heading: "Missing Heading"},
		// Mismatched heading level: must NOT fall back to h_real.
		{Anchor: "sec_2", Level: 1, Heading: "Second Heading"},
		// Exact match: still binds properly to h_real.
		{Anchor: "sec_3", Level: 2, Heading: "Second Heading"},
		// Exact match: binds to h_third.
		{Anchor: "sec_4", Level: 2, Heading: "Third Heading"},
		// Extra section beyond available headings: skipped.
		{Anchor: "sec_5", Level: 2, Heading: "Extra Heading"},
	}

	got := alignMarkdownSectionAnchors(sections, blocks, true)
	if _, ok := got["sec_1"]; ok {
		t.Fatalf("sec_1 with mismatched text must be skipped, got %+v", got)
	}
	if _, ok := got["sec_2"]; ok {
		t.Fatalf("sec_2 with mismatched level must be skipped, got %+v", got)
	}
	if got["sec_3"] != "h_real" {
		t.Fatalf("sec_3 = %q, want h_real (got %+v)", got["sec_3"], got)
	}
	if got["sec_4"] != "h_third" {
		t.Fatalf("sec_4 = %q, want h_third (got %+v)", got["sec_4"], got)
	}
	if _, ok := got["sec_5"]; ok {
		t.Fatalf("sec_5 beyond heading count must be skipped, got %+v", got)
	}
}
