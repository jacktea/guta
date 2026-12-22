package vault

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

// NodeFileSuffix is the stable extension for all node envelope files.
const NodeFileSuffix = ".kdoc.json"

// NodeKind distinguishes pure folders from documents in the unified tree.
// Both kinds may act as a parent (Page-as-Folder).
type NodeKind string

const (
	NodeKindFolder   NodeKind = "folder"
	NodeKindDocument NodeKind = "document"
)

// DocType identifies the content semantics of a document node.
type DocType string

const (
	DocTypeKDoc     DocType = "kdoc"
	DocTypeMarkdown DocType = "markdown"
	DocTypeDrawing  DocType = "drawing"
	DocTypeFile     DocType = "file"
)

// Valid reports whether d is one of the supported document types.
func (d DocType) Valid() bool {
	switch d {
	case DocTypeKDoc, DocTypeMarkdown, DocTypeDrawing, DocTypeFile:
		return true
	default:
		return false
	}
}

// NodeBlob describes the primary content-addressed payload asset for
// non-KDoc document nodes (markdown, drawing, file).
type NodeBlob struct {
	AssetID  string `json:"asset_id"`
	Filename string `json:"filename"`
	MimeType string `json:"mime_type"`
	ByteSize int64  `json:"byte_size"`
}

// EmbeddedDrawing records content-addressed assets for one revision of a
// drawing embedded inside a KDoc document.
type EmbeddedDrawing struct {
	Title         string `json:"title,omitempty"`
	WidthPx       int    `json:"width_px,omitempty"`
	HeightPx      int    `json:"height_px,omitempty"`
	SchemaAssetID string `json:"schema_asset_id,omitempty"`
	SVGAssetID    string `json:"svg_asset_id,omitempty"`
	PNGAssetID    string `json:"png_asset_id,omitempty"`
}

// Node is the unified envelope stored at docs/<id>.kdoc.json.
// Folder nodes have Kdoc == nil and ContentHash == "".
// Non-KDoc document nodes have Kdoc == nil and store their primary payload in Blob.
type Node struct {
	ID                 string                     `json:"id"`
	Kind               NodeKind                   `json:"kind"`
	DocType            DocType                    `json:"doc_type,omitempty"`
	Title              string                     `json:"title"`
	ParentID           *string                    `json:"parent_id"`
	SortOrder          int64                      `json:"sort_order"`
	Tags               []string                   `json:"tags"`
	Rev                int64                      `json:"rev"`
	CreatedAt          time.Time                  `json:"created_at"`
	UpdatedAt          time.Time                  `json:"updated_at"`
	DeletedAt          *time.Time                 `json:"deleted_at"`
	DeletedBatchID     *string                    `json:"deleted_batch_id"`
	ContentHash        string                     `json:"content_hash"`
	Kdoc               map[string]any             `json:"kdoc"`
	Blob               *NodeBlob                  `json:"blob,omitempty"`
	PreviewSVGAssetID  string                     `json:"preview_svg_asset_id,omitempty"`
	PreviewPNGAssetID  string                     `json:"preview_png_asset_id,omitempty"`
	WidthPx            int                        `json:"width_px,omitempty"`
	HeightPx           int                        `json:"height_px,omitempty"`
	AnnotationsAssetID string                     `json:"annotations_asset_id,omitempty"`
	EmbeddedDrawings   map[string]EmbeddedDrawing `json:"embedded_drawings,omitempty"`

	assetReader func(assetID string) ([]byte, error)
}

var markdownAssetRefPattern = regexp.MustCompile(`(?i)(?:kdoc|mygo)://asset/([0-9a-f]{64,})`)

func isRFC3986SchemeChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') ||
		(b >= 'a' && b <= 'z') ||
		(b >= '0' && b <= '9') ||
		b == '+' || b == '.' || b == '-'
}

// ExtractMarkdownAssetIDs extracts canonical lowercase 64-hex SHA-256 asset IDs
// referenced via kdoc://asset/<sha256> or mygo://asset/<sha256> in Markdown text.
// Results are deduplicated and sorted lexicographically.
func ExtractMarkdownAssetIDs(content []byte) []string {
	if len(content) == 0 {
		return nil
	}
	matches := markdownAssetRefPattern.FindAllSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		matchStart := m[0]
		if matchStart > 0 && isRFC3986SchemeChar(content[matchStart-1]) {
			continue
		}
		idBytes := content[m[2]:m[3]]
		if len(idBytes) != 64 {
			continue
		}
		if sha, err := NormalizeAssetSHA256(string(idBytes)); err == nil {
			seen[sha] = struct{}{}
		}
	}
	return sortedAssetIDs(seen)
}

func sortedAssetIDs(seen map[string]struct{}) []string {
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for sha := range seen {
		out = append(out, sha)
	}
	sort.Strings(out)
	return out
}

// ReferencedAssetIDs aggregates every canonical lowercase 64-hex SHA-256 asset ID
// referenced by this node across KDoc inline nodes, primary Blob, preview snapshots,
// annotations sidecar, embedded drawings, and native Markdown asset links.
// The returned slice is deduplicated and sorted lexicographically.
func (n *Node) ReferencedAssetIDs() []string {
	if n == nil || n.Kind != NodeKindDocument {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(raw string) {
		if sha, err := NormalizeAssetSHA256(raw); err == nil {
			seen[sha] = struct{}{}
		}
	}
	if n.Kdoc != nil {
		for _, id := range kdoc.ExtractIndex(n.Kdoc).AssetIDs {
			add(id)
		}
	}
	if n.Blob != nil {
		add(n.Blob.AssetID)
	}
	add(n.PreviewSVGAssetID)
	add(n.PreviewPNGAssetID)
	add(n.AnnotationsAssetID)
	for _, drw := range n.EmbeddedDrawings {
		add(drw.SchemaAssetID)
		add(drw.SVGAssetID)
		add(drw.PNGAssetID)
	}
	if n.EffectiveDocType() == DocTypeMarkdown && n.Blob != nil && n.assetReader != nil {
		if data, err := n.assetReader(n.Blob.AssetID); err == nil {
			for _, id := range ExtractMarkdownAssetIDs(data) {
				seen[id] = struct{}{}
			}
		}
	}
	return sortedAssetIDs(seen)
}

// EffectiveDocType returns the node's effective document type, treating empty
// doc_type on legacy document nodes as DocTypeKDoc. Non-documents return "".
func (n *Node) EffectiveDocType() DocType {
	if n == nil || n.Kind != NodeKindDocument {
		return ""
	}
	if n.DocType == "" {
		return DocTypeKDoc
	}
	return n.DocType
}

func (n *Node) hasAnyPayloadField() bool {
	return n.DocType != "" ||
		n.Kdoc != nil ||
		n.Blob != nil ||
		n.PreviewSVGAssetID != "" ||
		n.PreviewPNGAssetID != "" ||
		n.AnnotationsAssetID != "" ||
		n.WidthPx != 0 ||
		n.HeightPx != 0 ||
		len(n.EmbeddedDrawings) > 0
}

func cloneAndNormalizeBlob(blob *NodeBlob, strict bool) (*NodeBlob, error) {
	if blob == nil {
		return nil, fmt.Errorf("%w: document missing blob", ErrInvalidAsset)
	}
	sha, err := normalizeOrCheckAssetSHA256(blob.AssetID, strict)
	if err != nil {
		return nil, err
	}
	if blob.ByteSize < 0 {
		return nil, fmt.Errorf("%w: negative blob byte_size %d", ErrInvalidAsset, blob.ByteSize)
	}
	cp := *blob
	cp.AssetID = sha
	return &cp, nil
}

func normalizeOrCheckAssetSHA256(raw string, strict bool) (string, error) {
	sha, err := NormalizeAssetSHA256(raw)
	if err != nil {
		return "", err
	}
	if strict && raw != sha {
		return "", fmt.Errorf("%w: asset id %q must be canonical lowercase sha256", ErrInvalidAsset, raw)
	}
	return sha, nil
}

func normalizeOptionalAssetID(raw string, strict bool) (string, error) {
	if strings.TrimSpace(raw) == "" {
		if raw != "" {
			return "", fmt.Errorf("%w: blank asset id", ErrInvalidAsset)
		}
		return "", nil
	}
	return normalizeOrCheckAssetSHA256(raw, strict)
}

func cloneAndNormalizeEmbeddedDrawings(drawings map[string]EmbeddedDrawing, strict bool) (map[string]EmbeddedDrawing, error) {
	if len(drawings) == 0 {
		return nil, nil
	}
	out := make(map[string]EmbeddedDrawing, len(drawings))
	for key, entry := range drawings {
		cleanKey := strings.TrimSpace(key)
		if cleanKey == "" {
			return nil, fmt.Errorf("%w: embedded drawing key must not be empty", ErrInvalidAsset)
		}
		if strict && key != cleanKey {
			return nil, fmt.Errorf("%w: embedded drawing key %q has surrounding whitespace", ErrInvalidAsset, key)
		}
		if entry.WidthPx < 0 || entry.HeightPx < 0 {
			return nil, fmt.Errorf("%w: embedded drawing %q has negative dimensions", ErrInvalidDocument, cleanKey)
		}
		schemaID, err := normalizeOptionalAssetID(entry.SchemaAssetID, strict)
		if err != nil {
			return nil, err
		}
		svgID, err := normalizeOptionalAssetID(entry.SVGAssetID, strict)
		if err != nil {
			return nil, err
		}
		pngID, err := normalizeOptionalAssetID(entry.PNGAssetID, strict)
		if err != nil {
			return nil, err
		}
		if schemaID == "" && svgID == "" && pngID == "" {
			return nil, fmt.Errorf("%w: embedded drawing %q has no asset references", ErrInvalidAsset, cleanKey)
		}
		entry.SchemaAssetID = schemaID
		entry.SVGAssetID = svgID
		entry.PNGAssetID = pngID
		out[cleanKey] = entry
	}
	return out, nil
}

func normalizeNodePayload(node *Node) error {
	return processNodePayload(node, false)
}

func validateNodePayload(node *Node) error {
	return processNodePayload(node, true)
}

func applyKDocUpdate(node *Node, kdoc map[string]any) error {
	if node.Kind != NodeKindDocument {
		return ErrNotDocument
	}
	if node.EffectiveDocType() != DocTypeKDoc {
		return fmt.Errorf("%w: %q", ErrInvalidDocType, node.EffectiveDocType())
	}
	if kdoc == nil {
		kdoc = EmptyDocument()
	}
	normalized, err := NormalizeKDoc(kdoc)
	if err != nil {
		return err
	}
	if err := ValidateKDoc(normalized); err != nil {
		return err
	}
	hash, err := ContentHash(normalized)
	if err != nil {
		return err
	}
	node.DocType = DocTypeKDoc
	node.Kdoc = normalized
	node.ContentHash = hash
	return nil
}

func processNodePayload(node *Node, strict bool) error {
	if node == nil {
		return fmt.Errorf("vault: nil node")
	}
	switch node.Kind {
	case NodeKindFolder:
		if node.hasAnyPayloadField() {
			return ErrFolderHasContent
		}
		if strict && node.ContentHash != "" {
			return fmt.Errorf("vault: folder %s must have empty content_hash", node.ID)
		}
		if !strict {
			node.ContentHash = ""
		}
		return nil
	case NodeKindDocument:
		docType := node.EffectiveDocType()
		if !docType.Valid() {
			return fmt.Errorf("%w: %q", ErrInvalidDocType, node.DocType)
		}
		if node.WidthPx < 0 || node.HeightPx < 0 {
			return fmt.Errorf("%w: document %s has negative dimensions", ErrInvalidDocument, node.ID)
		}
		prevSVG, err := normalizeOptionalAssetID(node.PreviewSVGAssetID, strict)
		if err != nil {
			return err
		}
		prevPNG, err := normalizeOptionalAssetID(node.PreviewPNGAssetID, strict)
		if err != nil {
			return err
		}
		annID, err := normalizeOptionalAssetID(node.AnnotationsAssetID, strict)
		if err != nil {
			return err
		}
		drawings, err := cloneAndNormalizeEmbeddedDrawings(node.EmbeddedDrawings, strict)
		if err != nil {
			return err
		}
		if !strict {
			node.PreviewSVGAssetID = prevSVG
			node.PreviewPNGAssetID = prevPNG
			node.AnnotationsAssetID = annID
			node.EmbeddedDrawings = drawings
		}
		switch docType {
		case DocTypeKDoc:
			if node.Blob != nil {
				return fmt.Errorf("%w: kdoc document %s cannot have blob", ErrInvalidDocument, node.ID)
			}
			if node.Kdoc == nil {
				return fmt.Errorf("%w: document %s missing kdoc", ErrInvalidDocument, node.ID)
			}
			normalized, err := NormalizeKDoc(node.Kdoc)
			if err != nil {
				return err
			}
			if err := ValidateKDoc(normalized); err != nil {
				return err
			}
			hash, err := ContentHash(normalized)
			if err != nil {
				return err
			}
			if strict {
				if node.ContentHash != hash {
					return fmt.Errorf("vault: document %s content_hash %q does not match kdoc", node.ID, node.ContentHash)
				}
			} else {
				node.Kdoc = normalized
				node.ContentHash = hash
			}
		case DocTypeMarkdown, DocTypeDrawing, DocTypeFile:
			if node.Kdoc != nil {
				return fmt.Errorf("%w: %s document %s must have null kdoc", ErrInvalidDocument, docType, node.ID)
			}
			blob, err := cloneAndNormalizeBlob(node.Blob, strict)
			if err != nil {
				return err
			}
			wantHash := BlobContentHash(blob.AssetID)
			if strict {
				if node.ContentHash != wantHash {
					return fmt.Errorf("vault: document %s content_hash %q does not match blob %q", node.ID, node.ContentHash, wantHash)
				}
			} else {
				node.Blob = blob
				node.ContentHash = wantHash
			}
		default:
			return fmt.Errorf("%w: %q", ErrInvalidDocType, docType)
		}
		return nil
	default:
		return ErrInvalidKind
	}
}

// IsDeleted reports whether the node is in the soft-delete trash.
func (n *Node) IsDeleted() bool { return n != nil && n.DeletedAt != nil }

// IsFolder reports whether the node is a pure folder.
func (n *Node) IsFolder() bool { return n != nil && n.Kind == NodeKindFolder }

// EmptyDocument returns a minimal schema-valid empty KDoc V1 document.
func EmptyDocument() map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{},
	}
}

// NormalizeKDoc round-trips a KDoc value through JSON so numbers use the
// float64 representation expected by the KDoc schema validator and all
// non-JSON types are rejected early.
func NormalizeKDoc(doc map[string]any) (map[string]any, error) {
	if doc == nil {
		return nil, nil
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	if out == nil {
		return nil, fmt.Errorf("%w: document must be a JSON object", ErrInvalidDocument)
	}
	return out, nil
}

// ValidateKDoc validates a KDoc document against the formal KDoc V1 schema.
// Invalid documents return a *ValidationError wrapping ErrInvalidDocument.
func ValidateKDoc(doc map[string]any) error {
	normalized, err := NormalizeKDoc(doc)
	if err != nil {
		return err
	}
	if normalized == nil {
		return &ValidationError{Issues: []kdoc.Issue{{Path: "", Code: "schema", Message: "must be object"}}}
	}
	verdict, issues := kdoc.NewFormal().Validate(normalized)
	if verdict != kdoc.VerdictValid {
		return &ValidationError{Issues: issues}
	}
	return nil
}
