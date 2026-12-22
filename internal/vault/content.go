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
	AssetIDs    []string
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

// ContentExtractionInput supplies one node snapshot and lock-free asset readers
// to a ContentExtractor. Extractors must honor ctx cancellation.
type ContentExtractionInput struct {
	Node             *Node
	ReadAsset        func(ctx context.Context, assetID string) ([]byte, error)
	ReadBlob         func(ctx context.Context) ([]byte, error)
	PDFPageExtractor PDFPageExtractor
	// AssetAvailable is false when the node's primary blob is remote-only
	// (Lazy Asset Fetch deferred) and must not trigger implicit downloads.
	AssetAvailable bool
}

// Convenience aliases so extractor implementations outside package vault can
// construct shard results without importing DocFabric's kdoc package directly.
type ExtractedBlock = kdoc.ExtractedBlock
type ExtractedHeading = kdoc.HeadingItem
type ExtractedDocumentLink = kdoc.DocumentLinkRef
type ExtractedDrawingRef = kdoc.DrawingRef

// ContentExtractor extracts searchable shards, links, and asset references for
// a node. Extractors registered for the same DocType are tried in order; return
// ErrExtractorNotApplicable to defer to the next one.
type ContentExtractor interface {
	Extract(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error)
}

// ContentExtractorFunc adapts a function to ContentExtractor.
type ContentExtractorFunc func(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error)

func (f ContentExtractorFunc) Extract(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	return f(ctx, input)
}

// ContentExtractorRegistry maps Document Types to ordered pluggable extractors.
// Registering an extractor prepends it so newer specialized extractors can
// narrow matching with ErrExtractorNotApplicable.
type ContentExtractorRegistry struct {
	mu         sync.RWMutex
	extractors map[DocType][]ContentExtractor
}

// NewContentExtractorRegistry returns an empty extractor registry.
func NewContentExtractorRegistry() *ContentExtractorRegistry {
	return &ContentExtractorRegistry{extractors: map[DocType][]ContentExtractor{}}
}

// DefaultContentExtractorRegistry returns the built-in extractors for kdoc,
// markdown, drawing, and a plain-text fallback for file nodes.
func DefaultContentExtractorRegistry() *ContentExtractorRegistry {
	r := NewContentExtractorRegistry()
	_ = r.Register(DocTypeKDoc, ContentExtractorFunc(extractKDocContent))
	_ = r.Register(DocTypeMarkdown, ContentExtractorFunc(extractMarkdownContent))
	_ = r.Register(DocTypeDrawing, ContentExtractorFunc(extractDrawingContent))
	_ = r.Register(DocTypeFile, ContentExtractorFunc(extractPlainFileContent))
	_ = r.Register(DocTypeFile, ContentExtractorFunc(extractDOCXContent))
	_ = r.Register(DocTypeFile, ContentExtractorFunc(extractPPTXContent))
	_ = r.Register(DocTypeFile, ContentExtractorFunc(extractPDFContent))
	return r
}

// Register adds an extractor for docType. The most recently registered
// extractor is consulted first.
func (r *ContentExtractorRegistry) Register(docType DocType, extractor ContentExtractor) error {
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
		r.extractors = map[DocType][]ContentExtractor{}
	}
	r.extractors[docType] = append([]ContentExtractor{extractor}, r.extractors[docType]...)
	return nil
}

// Extract runs the first applicable extractor for docType.
func (r *ContentExtractorRegistry) Extract(ctx context.Context, docType DocType, input ContentExtractionInput) (ExtractedContent, error) {
	if r == nil {
		return ExtractedContent{}, nil
	}
	r.mu.RLock()
	list := append([]ContentExtractor(nil), r.extractors[docType]...)
	r.mu.RUnlock()
	for _, extractor := range list {
		if ctx != nil && ctx.Err() != nil {
			return ExtractedContent{}, ctx.Err()
		}
		result, err := extractor.Extract(ctx, input)
		if errors.Is(err, ErrExtractorNotApplicable) {
			continue
		}
		if err != nil {
			return ExtractedContent{}, err
		}
		return result, nil
	}
	return ExtractedContent{}, nil
}

func extractKDocContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	node := input.Node
	if node == nil || node.Kdoc == nil {
		return ExtractedContent{}, nil
	}
	opts := kdoc.ExtractOptions{}
	if len(node.EmbeddedDrawings) > 0 && input.ReadAsset != nil {
		texts := make(map[string]string, len(node.EmbeddedDrawings))
		for key, entry := range node.EmbeddedDrawings {
			drawingID, versionText, ok := strings.Cut(key, "#")
			if !ok || drawingID == "" || entry.SchemaAssetID == "" {
				continue
			}
			raw, err := input.ReadAsset(ctx, entry.SchemaAssetID)
			if err != nil {
				continue
			}
			var schema map[string]any
			if json.Unmarshal(raw, &schema) != nil {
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
	idx := kdoc.ExtractIndexWithOptions(node.Kdoc, opts)
	return ExtractedContent{
		Blocks:      idx.Blocks,
		Headings:    idx.Headings,
		DocLinks:    idx.DocLinks,
		AssetIDs:    idx.AssetIDs,
		DrawingRefs: idx.DrawingRefs,
		PlainText:   idx.PlainText,
	}, nil
}

func extractMarkdownContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	if input.Node == nil {
		return ExtractedContent{}, nil
	}
	data, err := input.ReadBlob(ctx)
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
	out.AssetIDs = ExtractMarkdownAssetIDs(data)
	return out, nil
}

func extractDrawingContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	if input.Node == nil {
		return ExtractedContent{}, nil
	}
	data, err := input.ReadBlob(ctx)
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
	if node == nil || node.Blob == nil {
		return ExtractedContent{}, nil
	}
	mime := strings.ToLower(strings.TrimSpace(node.Blob.MimeType))
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(node.Blob.Filename), "."))
	textLike := strings.HasPrefix(mime, "text/") ||
		mime == "application/json" ||
		mime == "application/xml" ||
		mime == "application/yaml" ||
		ext == "txt" || ext == "json" || ext == "csv" || ext == "xml" || ext == "yaml" || ext == "yml" || ext == "html" || ext == "htm"
	if !textLike {
		return ExtractedContent{}, nil
	}
	data, err := input.ReadBlob(ctx)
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
