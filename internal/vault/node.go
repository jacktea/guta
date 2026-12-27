package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// NodeFileSuffix is the extension for all node envelope files under nodes/.
const NodeFileSuffix = ".json"

const (
	// KDocMimeType is the canonical media type for externalized KDoc JSON objects.
	KDocMimeType = "application/vnd.docfabric.kdoc+json"
	// KDocPayloadFilename is the default logical filename for KDoc payloads.
	KDocPayloadFilename = "doc.kdoc.json"
	// KDocPayloadSchemaVersion is stored in payload.schema_version for KDoc documents.
	KDocPayloadSchemaVersion = 1

	// Well-known sidecar keys on Node.Sidecars.
	SidecarAnnotations           = "annotations"
	SidecarPreviewSVG            = "preview_svg"
	SidecarPreviewPNG            = "preview_png"
	EmbeddedDrawingSidecarPrefix = "embedded_drawing/"
)

// NodeKind distinguishes pure folders from documents in the unified tree.
// Both kinds may act as a parent (Page-as-Folder).
type NodeKind string

const (
	NodeKindFolder   NodeKind = "folder"
	NodeKindDocument NodeKind = "document"
)

// DocType identifies the content semantics of a document node.
// It is an open string: built-in types are kdoc, markdown, drawing, and file,
// and the storage layer accepts any non-empty valid identifier.
type DocType string

const (
	DocTypeKDoc     DocType = "kdoc"
	DocTypeMarkdown DocType = "markdown"
	DocTypeDrawing  DocType = "drawing"
	DocTypeFile     DocType = "file"
)

var docTypePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// Valid reports whether d is a non-empty valid document type identifier.
func (d DocType) Valid() bool {
	return docTypePattern.MatchString(string(d))
}

// ObjectRef describes a content-addressed object referenced by a Node's
// payload or sidecars slot.
type ObjectRef struct {
	ObjectID      string         `json:"object_id"`
	Filename      string         `json:"filename,omitempty"`
	MimeType      string         `json:"mime_type"`
	ByteSize      int64          `json:"byte_size"`
	SchemaVersion int            `json:"schema_version,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
}

// Node is the format-agnostic envelope stored at nodes/<id>.json.
// Folder nodes omit doc_type/payload/sidecars/meta and have ContentHash == "".
// Document nodes store their primary body (including canonical KDoc JSON) as a
// content-addressed object referenced by Payload, with ContentHash == "sha256:" + Payload.ObjectID.
type Node struct {
	ID             string               `json:"id"`
	Kind           NodeKind             `json:"kind"`
	DocType        DocType              `json:"doc_type,omitempty"`
	Title          string               `json:"title"`
	ParentID       *string              `json:"parent_id"`
	SortOrder      int64                `json:"sort_order"`
	Tags           []string             `json:"tags"`
	Rev            int64                `json:"rev"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
	DeletedAt      *time.Time           `json:"deleted_at"`
	DeletedBatchID *string              `json:"deleted_batch_id"`
	ContentHash    string               `json:"content_hash"`
	Payload        *ObjectRef           `json:"payload,omitempty"`
	Sidecars       map[string]ObjectRef `json:"sidecars,omitempty"`
	Meta           map[string]any       `json:"meta,omitempty"`

	objectReader  func(objectID string) ([]byte, error)
	inlineScanner func(docType DocType, raw []byte) []string
}

// EmbeddedDrawingSidecarKey returns the canonical sidecar key
// "embedded_drawing/<id>#<version>/<artifact>" where artifact is schema|svg|png.
func EmbeddedDrawingSidecarKey(drawingID string, version int64, artifact string) string {
	return fmt.Sprintf("%s%s#%d/%s", EmbeddedDrawingSidecarPrefix, drawingID, version, artifact)
}

// ParseEmbeddedDrawingSidecarKey parses keys matching
// "embedded_drawing/<id>#<version>/<artifact>".
func ParseEmbeddedDrawingSidecarKey(key string) (drawingID string, version int64, artifact string, ok bool) {
	if !strings.HasPrefix(key, EmbeddedDrawingSidecarPrefix) {
		return "", 0, "", false
	}
	rest := strings.TrimPrefix(key, EmbeddedDrawingSidecarPrefix)
	idVer, art, found := strings.Cut(rest, "/")
	if !found || idVer == "" || art == "" || strings.Contains(art, "/") {
		return "", 0, "", false
	}
	if art != "schema" && art != "svg" && art != "png" {
		return "", 0, "", false
	}
	id, verStr, found := strings.Cut(idVer, "#")
	if !found || id == "" || verStr == "" {
		return "", 0, "", false
	}
	ver, err := strconv.ParseInt(verStr, 10, 64)
	if err != nil || ver < 1 {
		return "", 0, "", false
	}
	return id, ver, art, true
}

// Sidecar returns the ObjectRef stored under key, if present.
func (n *Node) Sidecar(key string) (ObjectRef, bool) {
	if n == nil || len(n.Sidecars) == 0 {
		return ObjectRef{}, false
	}
	ref, ok := n.Sidecars[key]
	return ref, ok
}

// SidecarObjectID returns the object_id for the named sidecar, or "".
func (n *Node) SidecarObjectID(key string) string {
	ref, ok := n.Sidecar(key)
	if !ok {
		return ""
	}
	return ref.ObjectID
}

// SetSidecar stores ref under key, initializing the Sidecars map as needed.
func (n *Node) SetSidecar(key string, ref ObjectRef) {
	if n == nil {
		return
	}
	if n.Sidecars == nil {
		n.Sidecars = map[string]ObjectRef{}
	}
	n.Sidecars[key] = ref
}

// DeleteSidecar removes key from Sidecars, clearing the map when empty.
func (n *Node) DeleteSidecar(key string) {
	if n == nil || len(n.Sidecars) == 0 {
		return
	}
	delete(n.Sidecars, key)
	if len(n.Sidecars) == 0 {
		n.Sidecars = nil
	}
}

// MetaInt reads a non-negative integer value from a metadata map.
func MetaInt(meta map[string]any, key string) int {
	if len(meta) == 0 {
		return 0
	}
	switch v := meta[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	}
	return 0
}

// MetaString reads a string value from a metadata map.
func MetaString(meta map[string]any, key string) string {
	if len(meta) == 0 {
		return ""
	}
	if s, ok := meta[key].(string); ok {
		return s
	}
	return ""
}

// CloneMeta returns a shallow JSON-safe copy of meta (nil if input is nil).
func CloneMeta(meta map[string]any) map[string]any {
	if meta == nil {
		return nil
	}
	raw, err := CanonicalJSON(meta)
	if err != nil {
		out := make(map[string]any, len(meta))
		for k, v := range meta {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		out = make(map[string]any, len(meta))
		for k, v := range meta {
			out[k] = v
		}
	}
	return out
}

// CloneSidecars returns a deep copy of sidecars (nil if input is empty).
func CloneSidecars(src map[string]ObjectRef) map[string]ObjectRef {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]ObjectRef, len(src))
	for k, ref := range src {
		cp := ref
		cp.Meta = CloneMeta(ref.Meta)
		out[k] = cp
	}
	return out
}

var markdownObjectRefPattern = regexp.MustCompile(`(?i)(?:kdoc|mygo)://asset/([0-9a-f]{64,})`)

func isRFC3986SchemeChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') ||
		(b >= 'a' && b <= 'z') ||
		(b >= '0' && b <= '9') ||
		b == '+' || b == '.' || b == '-'
}

// ExtractMarkdownObjectIDs extracts canonical lowercase 64-hex SHA-256 object IDs
// referenced via kdoc://asset/<sha256> or mygo://asset/<sha256> in Markdown text.
// Results are deduplicated and sorted lexicographically.
func ExtractMarkdownObjectIDs(content []byte) []string {
	if len(content) == 0 {
		return nil
	}
	matches := markdownObjectRefPattern.FindAllSubmatchIndex(content, -1)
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
		if sha, err := NormalizeObjectSHA256(string(idBytes)); err == nil {
			seen[sha] = struct{}{}
		}
	}
	return sortedObjectIDs(seen)
}

func sortedObjectIDs(seen map[string]struct{}) []string {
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

// ReferencedObjectIDs aggregates every canonical lowercase 64-hex SHA-256 object ID
// referenced by this node across payload, sidecars, and (when objectReader is
// attached) inline references in KDoc and Markdown payloads.
// The returned slice is deduplicated and sorted lexicographically.
func (n *Node) ReferencedObjectIDs() []string {
	if n == nil || n.Kind != NodeKindDocument {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(raw string) {
		if sha, err := NormalizeObjectSHA256(raw); err == nil {
			seen[sha] = struct{}{}
		}
	}
	if n.Payload != nil {
		add(n.Payload.ObjectID)
	}
	for _, ref := range n.Sidecars {
		add(ref.ObjectID)
	}
	if n.Payload != nil && n.objectReader != nil {
		docType := n.EffectiveDocType()
		if data, err := n.objectReader(n.Payload.ObjectID); err == nil {
			var ids []string
			if n.inlineScanner != nil {
				ids = n.inlineScanner(docType, data)
			} else if scanned, ok, serr := effectiveScanInlineObjectIDs(nil, docType, data); ok && serr == nil {
				ids = scanned
			}
			for _, id := range ids {
				add(id)
			}
		}
	}
	return sortedObjectIDs(seen)
}

// EffectiveDocType returns the document node's DocType, or "" for non-documents.
func (n *Node) EffectiveDocType() DocType {
	if n == nil || n.Kind != NodeKindDocument {
		return ""
	}
	return n.DocType
}

func (n *Node) hasAnyContentField() bool {
	return n.DocType != "" ||
		n.Payload != nil ||
		len(n.Sidecars) > 0 ||
		n.Meta != nil
}

func cloneAndNormalizeObjectRef(ref *ObjectRef, strict bool) (*ObjectRef, error) {
	if ref == nil {
		return nil, fmt.Errorf("%w: document missing payload", ErrInvalidObject)
	}
	sha, err := normalizeOrCheckObjectSHA256(ref.ObjectID, strict)
	if err != nil {
		return nil, err
	}
	if ref.ByteSize < 0 {
		return nil, fmt.Errorf("%w: negative object byte_size %d", ErrInvalidObject, ref.ByteSize)
	}
	if ref.SchemaVersion < 0 {
		return nil, fmt.Errorf("%w: negative schema_version %d", ErrInvalidObject, ref.SchemaVersion)
	}
	cp := *ref
	cp.ObjectID = sha
	if ref.Meta != nil {
		cp.Meta = CloneMeta(ref.Meta)
	}
	return &cp, nil
}

func normalizeOrCheckObjectSHA256(raw string, strict bool) (string, error) {
	sha, err := NormalizeObjectSHA256(raw)
	if err != nil {
		return "", err
	}
	if strict && raw != sha {
		return "", fmt.Errorf("%w: object id %q must be canonical lowercase sha256", ErrInvalidObject, raw)
	}
	return sha, nil
}

func normalizeOptionalObjectID(raw string, strict bool) (string, error) {
	if strings.TrimSpace(raw) == "" {
		if raw != "" {
			return "", fmt.Errorf("%w: blank object id", ErrInvalidObject)
		}
		return "", nil
	}
	return normalizeOrCheckObjectSHA256(raw, strict)
}

func cloneAndNormalizeSidecars(sidecars map[string]ObjectRef, strict bool) (map[string]ObjectRef, error) {
	if len(sidecars) == 0 {
		return nil, nil
	}
	out := make(map[string]ObjectRef, len(sidecars))
	for key, ref := range sidecars {
		cleanKey := strings.TrimSpace(key)
		if cleanKey == "" {
			return nil, fmt.Errorf("%w: sidecar key must not be empty", ErrInvalidObject)
		}
		if strict && key != cleanKey {
			return nil, fmt.Errorf("%w: sidecar key %q has surrounding whitespace", ErrInvalidObject, key)
		}
		cp, err := cloneAndNormalizeObjectRef(&ref, strict)
		if err != nil {
			return nil, fmt.Errorf("sidecar %q: %w", cleanKey, err)
		}
		out[cleanKey] = *cp
	}
	return out, nil
}

func normalizeNodePayload(node *Node) error {
	return processNodePayload(node, false)
}

func validateNodePayload(node *Node) error {
	return processNodePayload(node, true)
}

// StoreKDocPayload validates, canonicalizes, and content-addresses a KDoc body
// into objects/, returning the ObjectRef with schema_version=1.
func (v *Vault) StoreKDocPayload(ctx context.Context, body map[string]any) (*ObjectRef, error) {
	if body == nil {
		body = EmptyDocument()
	}
	adapter, ok := v.DocTypeAdapter(DocTypeKDoc)
	if !ok || adapter.CanonicalizeAndValidate == nil {
		return nil, fmt.Errorf("%w: kdoc adapter not registered (import github.com/jacktea/guta/internal/vault/adapters/kdoc)", ErrInvalidDocument)
	}
	canonical, err := canonicalizeAndValidateWithAdapter(adapter, body)
	if err != nil {
		return nil, err
	}
	filename := adapter.DefaultFilename
	if filename == "" {
		filename = KDocPayloadFilename
	}
	mimeType := adapter.DefaultMimeType
	if mimeType == "" {
		mimeType = KDocMimeType
	}
	schemaVer := adapter.DefaultSchemaVersion
	if schemaVer <= 0 {
		schemaVer = KDocPayloadSchemaVersion
	}
	ext := adapter.DefaultExtension
	if ext == "" {
		ext = "json"
	}
	rec, err := v.commitObjectBytes(ctx, ext, mimeType, canonical)
	if err != nil {
		return nil, err
	}
	return &ObjectRef{
		ObjectID:      rec.SHA256,
		Filename:      filename,
		MimeType:      mimeType,
		ByteSize:      rec.ByteSize,
		SchemaVersion: schemaVer,
	}, nil
}

// ReadNodeKDoc reads and decodes the externalized KDoc JSON payload for node.
func (v *Vault) ReadNodeKDoc(node *Node) (map[string]any, error) {
	if node == nil || node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() != DocTypeKDoc {
		return nil, NewCapabilityUnsupportedError(node.EffectiveDocType(), "kdoc_read")
	}
	raw, err := v.readNodePayloadBytes(node)
	if err != nil {
		return nil, err
	}
	// DocFabric/pkg/kdoc and pkg/transfer expect float64 numbers when validating
	// decoded KDoc maps, so ReadNodeKDoc keeps standard JSON decoding (while
	// CanonicalizeAndValidate and StoreKDocPayload preserve json.Number precision).
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%w: parse kdoc payload: %v", ErrInvalidDocument, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("%w: kdoc payload must be JSON object", ErrInvalidDocument)
	}
	return doc, nil
}

// ReadKDocBody loads a KDoc document node and its decoded externalized body.
func (v *Vault) ReadKDocBody(ctx context.Context, docID string) (*Node, map[string]any, error) {
	node, err := v.requireDocumentNode(ctx, docID, DocTypeKDoc, "kdoc_read")
	if err != nil {
		return nil, nil, err
	}
	doc, err := v.ReadNodeKDoc(node)
	if err != nil {
		return node, nil, err
	}
	return node, doc, nil
}

func processNodePayload(node *Node, strict bool) error {
	if node == nil {
		return fmt.Errorf("vault: nil node")
	}
	switch node.Kind {
	case NodeKindFolder:
		if node.hasAnyContentField() {
			return ErrFolderHasContent
		}
		if strict && node.ContentHash != "" {
			return fmt.Errorf("vault: folder %s must have empty content_hash", node.ID)
		}
		if !strict {
			node.ContentHash = ""
			node.Sidecars = nil
			node.Meta = nil
		}
		return nil
	case NodeKindDocument:
		if !node.DocType.Valid() {
			return fmt.Errorf("%w: %q", ErrInvalidDocType, node.DocType)
		}
		payload, err := cloneAndNormalizeObjectRef(node.Payload, strict)
		if err != nil {
			return err
		}
		sidecars, err := cloneAndNormalizeSidecars(node.Sidecars, strict)
		if err != nil {
			return err
		}
		wantHash := ObjectContentHash(payload.ObjectID)
		if strict {
			if node.ContentHash != wantHash {
				return fmt.Errorf("vault: document %s content_hash %q does not match payload %q", node.ID, node.ContentHash, wantHash)
			}
		} else {
			node.Payload = payload
			node.Sidecars = sidecars
			node.ContentHash = wantHash
			if node.Meta != nil {
				node.Meta = CloneMeta(node.Meta)
			}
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

// ValidateKDoc validates a KDoc document using the globally registered kdoc adapter.
// Invalid documents return a *ValidationError wrapping ErrInvalidDocument.
func ValidateKDoc(doc map[string]any) error {
	normalized, err := NormalizeKDoc(doc)
	if err != nil {
		return err
	}
	if normalized == nil {
		return &ValidationError{Issues: []ValidationIssue{{Path: "", Code: "schema", Message: "must be object"}}}
	}
	adapter, ok := RegisteredDocTypeAdapter(DocTypeKDoc)
	if !ok || adapter.CanonicalizeAndValidate == nil {
		return fmt.Errorf("%w: kdoc adapter not registered (import github.com/jacktea/guta/internal/vault/adapters/kdoc)", ErrInvalidDocument)
	}
	_, err = canonicalizeAndValidateWithAdapter(adapter, normalized)
	return err
}
