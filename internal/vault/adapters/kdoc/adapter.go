package kdocadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/guta/internal/vault"
)

func init() {
	_ = vault.RegisterDocTypeAdapter(Adapter())
}

// Register installs the KDoc adapter into vault's global adapter registry.
func Register() error {
	return vault.RegisterDocTypeAdapter(Adapter())
}

// Adapter returns the DocTypeAdapter for doc_type "kdoc".
func Adapter() vault.DocTypeAdapter {
	return vault.DocTypeAdapter{
		DocType:                 vault.DocTypeKDoc,
		HasInlineObjectRefs:     true,
		DefaultFilename:         vault.KDocPayloadFilename,
		DefaultMimeType:         vault.KDocMimeType,
		DefaultSchemaVersion:    vault.KDocPayloadSchemaVersion,
		DefaultExtension:        "json",
		CanonicalizeAndValidate: CanonicalizeAndValidate,
		ScanInlineObjectIDs:     ScanInlineObjectIDs,
		Extractor:               vault.ContentExtractorFunc(extractKDocContent),
	}
}

func normalizeAndValidate(doc map[string]any) (map[string]any, error) {
	normalized, err := vault.NormalizeKDoc(doc)
	if err != nil {
		return nil, err
	}
	if normalized == nil {
		return nil, &vault.ValidationError{
			Issues: []vault.ValidationIssue{{Path: "", Code: "schema", Message: "must be object"}},
		}
	}
	verdict, issues := kdoc.NewFormal().Validate(normalized)
	if verdict != kdoc.VerdictValid {
		return nil, &vault.ValidationError{Issues: convertIssues(issues)}
	}
	return normalized, nil
}

// Validate validates a decoded KDoc JSON object against the formal KDoc V1 schema.
func Validate(doc map[string]any) error {
	_, err := normalizeAndValidate(doc)
	return err
}

// CanonicalizeAndValidate parses raw JSON bytes as a KDoc document object,
// validates it against the formal KDoc V1 schema, and returns canonical JSON
// while preserving integer literal precision via json.Number.
func CanonicalizeAndValidate(raw []byte) ([]byte, error) {
	doc, err := vault.DecodeJSONObjectUseNumber(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", vault.ErrInvalidDocument, err)
	}
	if doc == nil {
		return nil, &vault.ValidationError{
			Issues: []vault.ValidationIssue{{Path: "", Code: "schema", Message: "must be object"}},
		}
	}
	if _, err := normalizeAndValidate(doc); err != nil {
		return nil, err
	}
	return vault.CanonicalJSON(doc)
}

// ScanInlineObjectIDs extracts all canonical lowercase 64-hex SHA-256 object
// IDs referenced in a KDoc payload: image/attachment assetId attributes as well
// as kdoc://asset/<sha256> and mygo://asset/<sha256> URI references.
// It returns an error if raw is empty or not a valid JSON object so GC can fail safe.
func ScanInlineObjectIDs(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty kdoc payload", vault.ErrInvalidDocument)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%w: corrupt kdoc payload: %v", vault.ErrInvalidDocument, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("%w: kdoc payload must be JSON object", vault.ErrInvalidDocument)
	}
	seen := make(map[string]struct{})
	add := func(id string) {
		if sha, err := vault.NormalizeObjectSHA256(id); err == nil {
			seen[sha] = struct{}{}
		}
	}
	kdoc.NormalizeArrays(doc)
	for _, id := range kdoc.ExtractIndex(doc).AssetIDs {
		add(id)
	}
	for _, id := range vault.ExtractMarkdownObjectIDs(raw) {
		add(id)
	}
	return sortedIDs(seen), nil
}

// ExtractIndex converts a KDoc document map into vault's neutral ExtractedContent.
func ExtractIndex(doc map[string]any, drawingTexts map[string]string) vault.ExtractedContent {
	if doc == nil {
		return vault.ExtractedContent{}
	}
	kdoc.NormalizeArrays(doc)
	opts := kdoc.ExtractOptions{}
	if len(drawingTexts) > 0 {
		opts.DrawingTexts = drawingTexts
	}
	idx := kdoc.ExtractIndexWithOptions(doc, opts)
	return convertExtractedIndex(idx)
}

func extractKDocContent(ctx context.Context, input vault.ContentExtractionInput) (vault.ExtractedContent, error) {
	node := input.Node
	if node == nil || node.Payload == nil || input.ReadPayload == nil {
		return vault.ExtractedContent{}, nil
	}
	raw, err := input.ReadPayload(ctx)
	if err != nil {
		return vault.ExtractedContent{}, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return vault.ExtractedContent{}, fmt.Errorf("%w: parse kdoc payload: %v", vault.ErrInvalidDocument, err)
	}
	if doc == nil {
		return vault.ExtractedContent{}, nil
	}

	seenObjects := make(map[string]struct{})
	addObject := func(id string) {
		if sha, err := vault.NormalizeObjectSHA256(id); err == nil {
			seenObjects[sha] = struct{}{}
		}
	}
	var drawingTexts map[string]string
	embedded := vault.ExtractEmbeddedDrawingRefs(node.Sidecars)
	if len(embedded) > 0 {
		drawingTexts = make(map[string]string, len(embedded))
		for key, entry := range embedded {
			if entry.SchemaObjectID != "" {
				addObject(entry.SchemaObjectID)
			}
			if entry.SVGObjectID != "" {
				addObject(entry.SVGObjectID)
			}
			if entry.PNGObjectID != "" {
				addObject(entry.PNGObjectID)
			}
			if input.ReadObject == nil {
				continue
			}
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
			if text := strings.TrimSpace(transfer.ExtractDrawingText(schema)); text != "" {
				drawingTexts[drawingID+":"+versionText] = text
			}
		}
	}

	out := ExtractIndex(doc, drawingTexts)
	for _, id := range out.ObjectIDs {
		addObject(id)
	}
	for _, id := range vault.ExtractMarkdownObjectIDs(raw) {
		addObject(id)
	}
	out.ObjectIDs = sortedIDs(seenObjects)
	return out, nil
}

func convertIssues(issues []kdoc.Issue) []vault.ValidationIssue {
	if len(issues) == 0 {
		return nil
	}
	out := make([]vault.ValidationIssue, len(issues))
	for i, issue := range issues {
		out[i] = vault.ValidationIssue{
			Path:    issue.Path,
			Code:    issue.Code,
			Message: issue.Message,
		}
	}
	return out
}

func convertExtractedIndex(idx kdoc.ExtractedIndex) vault.ExtractedContent {
	out := vault.ExtractedContent{
		PlainText: idx.PlainText,
		ObjectIDs: append([]string(nil), idx.AssetIDs...),
	}
	if len(idx.Blocks) > 0 {
		out.Blocks = make([]vault.ExtractedBlock, len(idx.Blocks))
		for i, b := range idx.Blocks {
			out.Blocks[i] = vault.ExtractedBlock{
				BlockID:         b.BlockID,
				TopLevelBlockID: b.TopLevelBlockID,
				BlockType:       b.BlockType,
				HeadingLevel:    b.HeadingLevel,
				Text:            b.Text,
			}
		}
	}
	if len(idx.Headings) > 0 {
		out.Headings = make([]vault.ExtractedHeading, len(idx.Headings))
		for i, h := range idx.Headings {
			out.Headings[i] = vault.ExtractedHeading{
				BlockID: h.BlockID,
				Level:   h.Level,
				Text:    h.Text,
			}
		}
	}
	if len(idx.DocLinks) > 0 {
		out.DocLinks = make([]vault.ExtractedDocumentLink, len(idx.DocLinks))
		for i, l := range idx.DocLinks {
			out.DocLinks[i] = vault.ExtractedDocumentLink{
				OccurrenceID:  l.OccurrenceID,
				SourceBlockID: l.SourceBlockID,
				DocumentID:    l.DocumentID,
				BlockID:       l.BlockID,
			}
		}
	}
	if len(idx.DrawingRefs) > 0 {
		out.DrawingRefs = make([]vault.ExtractedDrawingRef, len(idx.DrawingRefs))
		for i, d := range idx.DrawingRefs {
			out.DrawingRefs[i] = vault.ExtractedDrawingRef{
				DrawingID: d.DrawingID,
				Version:   d.Version,
			}
		}
	}
	return out
}

func sortedIDs(seen map[string]struct{}) []string {
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
