package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer"
)

// ExtractedContent is the normalized, searchable derivation of one node.
// Block IDs use stable anchors: KDoc block IDs, Markdown sec_<n>, drawing_text,
// PDF page_<n>/pdf_comment_<id>, DOCX sec_<n>, or PPTX slide_<n>.
type ExtractedContent struct {
	Blocks      []kdoc.ExtractedBlock
	Headings    []kdoc.HeadingItem
	DocLinks    []kdoc.DocumentLinkRef
	ObjectIDs   []string
	DrawingRefs []kdoc.DrawingRef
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

// Convenience aliases so extractor implementations outside package vault can
// construct shard results without importing DocFabric's kdoc package directly.
type ExtractedBlock = kdoc.ExtractedBlock
type ExtractedHeading = kdoc.HeadingItem
type ExtractedDocumentLink = kdoc.DocumentLinkRef
type ExtractedDrawingRef = kdoc.DrawingRef

// ContentExtractor extracts searchable shards, links, and object references for
// a node. The registry holds one pluggable extractor per Document Type.
type ContentExtractor interface {
	Extract(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error)
}

// ContentExtractorFunc adapts a function to ContentExtractor.
type ContentExtractorFunc func(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error)

func (f ContentExtractorFunc) Extract(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	return f(ctx, input)
}

// contentExtractorRegistry maps each Document Type to its active extractor.
type contentExtractorRegistry struct {
	mu         sync.RWMutex
	extractors map[DocType]ContentExtractor
}

func newContentExtractorRegistry() *contentExtractorRegistry {
	return &contentExtractorRegistry{extractors: map[DocType]ContentExtractor{}}
}

// defaultContentExtractorRegistry returns the built-in extractors for kdoc,
// markdown, drawing, and format-dispatched file nodes.
func defaultContentExtractorRegistry() *contentExtractorRegistry {
	r := newContentExtractorRegistry()
	_ = r.Register(DocTypeKDoc, ContentExtractorFunc(extractKDocContent))
	_ = r.Register(DocTypeMarkdown, ContentExtractorFunc(extractMarkdownContent))
	_ = r.Register(DocTypeDrawing, ContentExtractorFunc(extractDrawingContent))
	_ = r.Register(DocTypeFile, ContentExtractorFunc(extractBuiltInFileContent))
	return r
}

// Register installs the extractor for docType, replacing any previous one.
func (r *contentExtractorRegistry) Register(docType DocType, extractor ContentExtractor) error {
	if r == nil {
		return errors.New("vault: nil content extractor registry")
	}
	if !docType.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidDocType, docType)
	}
	if extractor == nil {
		return errors.New("vault: nil content extractor")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.extractors == nil {
		r.extractors = map[DocType]ContentExtractor{}
	}
	r.extractors[docType] = extractor
	return nil
}

// Extract runs the registered extractor for docType, if any.
func (r *contentExtractorRegistry) Extract(ctx context.Context, docType DocType, input ContentExtractionInput) (ExtractedContent, error) {
	if r == nil {
		return ExtractedContent{}, nil
	}
	r.mu.RLock()
	extractor := r.extractors[docType]
	r.mu.RUnlock()
	if extractor == nil {
		return ExtractedContent{}, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ExtractedContent{}, ctx.Err()
	}
	return extractor.Extract(ctx, input)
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

func extractKDocContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	node := input.Node
	if node == nil || node.Payload == nil || input.ReadPayload == nil {
		return ExtractedContent{}, nil
	}
	raw, err := input.ReadPayload(ctx)
	if err != nil {
		return ExtractedContent{}, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ExtractedContent{}, fmt.Errorf("%w: parse kdoc payload: %v", ErrInvalidDocument, err)
	}
	if doc == nil {
		return ExtractedContent{}, nil
	}
	opts := kdoc.ExtractOptions{}
	embedded := ExtractEmbeddedDrawingRefs(node.Sidecars)
	if len(embedded) > 0 && input.ReadObject != nil {
		texts := make(map[string]string, len(embedded))
		for key, entry := range embedded {
			drawingID, versionText, ok := strings.Cut(key, "#")
			if !ok || drawingID == "" || entry.SchemaObjectID == "" {
				continue
			}
			drwRaw, err := input.ReadObject(ctx, entry.SchemaObjectID)
			if err != nil {
				continue
			}
			var schema map[string]any
			if json.Unmarshal(drwRaw, &schema) != nil {
				continue
			}
			text := strings.TrimSpace(transfer.ExtractDrawingText(schema))
			if text != "" {
				texts[drawingID+":"+versionText] = text
			}
		}
		if len(texts) > 0 {
			opts.DrawingTexts = texts
		}
	}
	idx := kdoc.ExtractIndexWithOptions(doc, opts)
	return ExtractedContent{
		Blocks:      idx.Blocks,
		Headings:    idx.Headings,
		DocLinks:    idx.DocLinks,
		ObjectIDs:   idx.AssetIDs,
		DrawingRefs: idx.DrawingRefs,
		PlainText:   idx.PlainText,
	}, nil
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
		Blocks:   make([]kdoc.ExtractedBlock, 0, len(sections)),
		Headings: make([]kdoc.HeadingItem, 0, len(sections)),
	}
	var plain strings.Builder
	for i, sec := range sections {
		out.Blocks = append(out.Blocks, kdoc.ExtractedBlock{
			BlockID:         sec.BlockID,
			TopLevelBlockID: sec.BlockID,
			BlockType:       "section",
			HeadingLevel:    sec.Level,
			Text:            sec.Text,
		})
		if sec.Level > 0 && strings.TrimSpace(sec.Heading) != "" {
			out.Headings = append(out.Headings, kdoc.HeadingItem{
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
		out.Blocks = []kdoc.ExtractedBlock{{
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
		Blocks: []kdoc.ExtractedBlock{{
			BlockID:         "sec_1",
			TopLevelBlockID: "sec_1",
			BlockType:       "text",
			Text:            text,
		}},
	}, nil
}
