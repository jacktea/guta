package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

// ExtractedBlock captures human-readable text for one indexed block along with
// its owning top-level block ID.
type ExtractedBlock struct {
	BlockID         string `json:"block_id"`
	TopLevelBlockID string `json:"top_level_block_id"`
	BlockType       string `json:"block_type"`
	HeadingLevel    int    `json:"heading_level,omitempty"`
	Text            string `json:"text"`
}

// ExtractedHeading records one heading entry for outline views and navigation.
type ExtractedHeading struct {
	BlockID string `json:"block_id"`
	Level   int    `json:"level"`
	Text    string `json:"text"`
}

// ExtractedDocumentLink records one document-link occurrence inside a node.
type ExtractedDocumentLink struct {
	OccurrenceID  string `json:"occurrence_id,omitempty"`
	SourceBlockID string `json:"source_block_id"`
	DocumentID    string `json:"document_id"`
	BlockID       string `json:"block_id,omitempty"`
}

// ExtractedDrawingRef identifies one immutable drawing revision referenced by a
// document body.
type ExtractedDrawingRef struct {
	DrawingID string `json:"drawing_id"`
	Version   int64  `json:"version"`
}

// ExtractedContent is the normalized, searchable derivation of one node.
// Block IDs use stable anchors: KDoc block IDs, Markdown sec_<n>, drawing_text,
// PDF page_<n>/pdf_comment_<id>, DOCX sec_<n>, or PPTX slide_<n>.
type ExtractedContent struct {
	Blocks      []ExtractedBlock
	Headings    []ExtractedHeading
	DocLinks    []ExtractedDocumentLink
	ObjectIDs   []string
	DrawingRefs []ExtractedDrawingRef
	PlainText   string
	Warnings    []string
	// BlockPages records explicit 1-based page numbers for shards whose page
	// cannot be inferred from the block ID (e.g. pdf_comment_<id>).
	BlockPages map[string]int
	// PageCount and NoTextLayer are PDF extraction metadata.
	PageCount   int
	NoTextLayer bool
	// ExtractionComplete reports whether the primary payload was fully
	// extracted (so its result may be incrementally refreshed later).
	ExtractionComplete bool
}

// ContentExtractionInput supplies one node snapshot and lock-free object readers
// to a ContentExtractor. Extractors must honor ctx cancellation.
type ContentExtractionInput struct {
	Node             *Node
	ReadObject       func(ctx context.Context, objectID string) ([]byte, error)
	ReadPayload      func(ctx context.Context) ([]byte, error)
	PDFPageExtractor PDFPageExtractor
	// ObjectAvailable is false when the node's primary payload is remote-only
	// (Lazy Object Fetch deferred) and must not trigger implicit downloads.
	ObjectAvailable bool
}

// ContentExtractor extracts searchable shards, links, and object references for
// a node. Each DocTypeAdapter may supply one extractor.
type ContentExtractor interface {
	Extract(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error)
}

// ContentExtractorFunc adapts a function to ContentExtractor.
type ContentExtractorFunc func(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error)

func (f ContentExtractorFunc) Extract(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	return f(ctx, input)
}

// extractBuiltInFileContent dispatches the built-in generic file extractors by
// format (PDF, DOCX, PPTX) and falls back to plain-text extraction.
func extractBuiltInFileContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	switch {
	case isPDFFileNode(input.Node):
		return extractPDFContent(ctx, input)
	case isDocxFileNode(input.Node):
		return extractDOCXContent(ctx, input)
	case isPptxFileNode(input.Node):
		return extractPPTXContent(ctx, input)
	default:
		return extractPlainFileContent(ctx, input)
	}
}

func extractMarkdownContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	if input.Node == nil {
		return ExtractedContent{}, nil
	}
	data, err := input.ReadPayload(ctx)
	if err != nil {
		return ExtractedContent{}, err
	}
	sections := ParseMarkdownSections(data)
	out := ExtractedContent{
		Blocks:   make([]ExtractedBlock, 0, len(sections)),
		Headings: make([]ExtractedHeading, 0, len(sections)),
	}
	var plain strings.Builder
	for i, sec := range sections {
		out.Blocks = append(out.Blocks, ExtractedBlock{
			BlockID:         sec.BlockID,
			TopLevelBlockID: sec.BlockID,
			BlockType:       "section",
			HeadingLevel:    sec.Level,
			Text:            sec.Text,
		})
		if sec.Level > 0 && strings.TrimSpace(sec.Heading) != "" {
			out.Headings = append(out.Headings, ExtractedHeading{
				BlockID: sec.BlockID,
				Level:   sec.Level,
				Text:    sec.Heading,
			})
		}
		if i > 0 {
			plain.WriteByte('\n')
		}
		plain.WriteString(sec.Text)
	}
	out.PlainText = plain.String()
	out.DocLinks = ExtractMarkdownDocumentLinks(data, sections)
	out.ObjectIDs = ExtractMarkdownObjectIDs(data)
	return out, nil
}

func extractDrawingContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	if input.Node == nil {
		return ExtractedContent{}, nil
	}
	data, err := input.ReadPayload(ctx)
	if err != nil {
		return ExtractedContent{}, err
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		return ExtractedContent{}, fmt.Errorf("vault: parse drawing schema: %w", err)
	}
	text := strings.TrimSpace(transfer.ExtractDrawingText(schema))
	out := ExtractedContent{PlainText: text}
	if text != "" {
		out.Blocks = []ExtractedBlock{{
			BlockID:         "drawing_text",
			TopLevelBlockID: "drawing_text",
			BlockType:       "drawing",
			Text:            text,
		}}
	}
	return out, nil
}

func extractPlainFileContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	node := input.Node
	if node == nil || node.Payload == nil {
		return ExtractedContent{}, nil
	}
	mime := strings.ToLower(strings.TrimSpace(node.Payload.MimeType))
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(node.Payload.Filename), "."))
	textLike := strings.HasPrefix(mime, "text/") ||
		mime == "application/json" ||
		mime == "application/xml" ||
		mime == "application/yaml" ||
		ext == "txt" || ext == "json" || ext == "csv" || ext == "xml" || ext == "yaml" || ext == "yml" || ext == "html" || ext == "htm"
	if !textLike {
		return ExtractedContent{}, nil
	}
	data, err := input.ReadPayload(ctx)
	if err != nil {
		return ExtractedContent{}, err
	}
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n"))
	if text == "" {
		return ExtractedContent{}, nil
	}
	return ExtractedContent{
		PlainText: text,
		Blocks: []ExtractedBlock{{
			BlockID:         "sec_1",
			TopLevelBlockID: "sec_1",
			BlockType:       "text",
			Text:            text,
		}},
	}, nil
}
