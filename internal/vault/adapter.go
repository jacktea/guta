package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"
)

// DocTypeAdapter defines format-specific validation, canonicalization, content
// extraction, and inline object reference scanning for one DocType.
type DocTypeAdapter struct {
	DocType DocType

	// HasInlineObjectRefs declares whether payload objects for this doc_type
	// may embed references to other content-addressed objects (for example
	// kdoc://asset/<sha256> or image/attachment asset IDs). When true, GC marks
	// ScanObjectReferences Unsafe if any active or trashed node of this type
	// has a missing or unreadable payload object locally.
	HasInlineObjectRefs bool

	DefaultFilename      string
	DefaultMimeType      string
	DefaultSchemaVersion int
	DefaultExtension     string

	// CanonicalizeAndValidate validates raw payload bytes and returns canonical
	// bytes ready for storage in objects/. Nil means no format-specific schema
	// validation is performed by the adapter.
	CanonicalizeAndValidate func(raw []byte) ([]byte, error)

	// ScanInlineObjectIDs extracts canonical lowercase 64-hex SHA-256 object
	// IDs referenced inside a payload's raw bytes. Returning an error signals
	// that the payload is corrupt/unparseable so GC marks the scan Unsafe.
	ScanInlineObjectIDs func(raw []byte) ([]string, error)

	// Extractor extracts searchable shards, headings, links, drawing refs, and
	// object IDs for the derived SQLite FTS index.
	Extractor ContentExtractor
}

type docTypeAdapterRegistry struct {
	mu       sync.RWMutex
	adapters map[DocType]DocTypeAdapter
}

func newDocTypeAdapterRegistry() *docTypeAdapterRegistry {
	return &docTypeAdapterRegistry{adapters: map[DocType]DocTypeAdapter{}}
}

func builtInDocTypeAdapters() []DocTypeAdapter {
	return []DocTypeAdapter{
		{
			DocType:             DocTypeMarkdown,
			HasInlineObjectRefs: true,
			ScanInlineObjectIDs: scanMarkdownInlineObjectIDs,
			Extractor:           ContentExtractorFunc(extractMarkdownContent),
		},
		{
			DocType:   DocTypeDrawing,
			Extractor: ContentExtractorFunc(extractDrawingContent),
		},
		{
			DocType:   DocTypeFile,
			Extractor: ContentExtractorFunc(extractBuiltInFileContent),
		},
	}
}

func newGlobalDocTypeAdapterRegistry() *docTypeAdapterRegistry {
	r := newDocTypeAdapterRegistry()
	for _, a := range builtInDocTypeAdapters() {
		r.adapters[a.DocType] = a
	}
	return r
}

var globalDocTypeAdapters = newGlobalDocTypeAdapterRegistry()

// RegisterDocTypeAdapter installs or replaces an adapter in the global registry.
// Format packages (such as internal/vault/adapters/kdoc) call this from init().
func RegisterDocTypeAdapter(adapter DocTypeAdapter) error {
	return globalDocTypeAdapters.register(adapter)
}

// RegisteredDocTypeAdapter returns the adapter registered globally for docType.
func RegisteredDocTypeAdapter(docType DocType) (DocTypeAdapter, bool) {
	return globalDocTypeAdapters.get(docType)
}

func (r *docTypeAdapterRegistry) register(adapter DocTypeAdapter) error {
	if r == nil {
		return errors.New("vault: nil adapter registry")
	}
	if !adapter.DocType.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidDocType, adapter.DocType)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.adapters == nil {
		r.adapters = map[DocType]DocTypeAdapter{}
	}
	r.adapters[adapter.DocType] = adapter
	return nil
}

func (r *docTypeAdapterRegistry) get(docType DocType) (DocTypeAdapter, bool) {
	if r == nil {
		return DocTypeAdapter{}, false
	}
	r.mu.RLock()
	a, ok := r.adapters[docType]
	r.mu.RUnlock()
	return a, ok
}

func (r *docTypeAdapterRegistry) setExtractor(docType DocType, extractor ContentExtractor) error {
	if r == nil {
		return errors.New("vault: nil adapter registry")
	}
	if !docType.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidDocType, docType)
	}
	if extractor == nil {
		return errors.New("vault: nil content extractor")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.adapters == nil {
		r.adapters = map[DocType]DocTypeAdapter{}
	}
	a, ok := r.adapters[docType]
	if !ok {
		if ga, gok := globalDocTypeAdapters.get(docType); gok {
			a = ga
		} else {
			a = DocTypeAdapter{
				DocType:             docType,
				HasInlineObjectRefs: defaultDocTypeHasInlineObjectRefs(docType),
			}
		}
	}
	a.Extractor = extractor
	r.adapters[docType] = a
	return nil
}

// defaultDocTypeHasInlineObjectRefs enforces conservative GC defaults for
// built-in formats whose payloads embed object references, even if the caller
// opened a Vault without importing the format's adapter package.
func defaultDocTypeHasInlineObjectRefs(docType DocType) bool {
	return docType == DocTypeKDoc || docType == DocTypeMarkdown
}

func lookupEffectiveAdapter(local *docTypeAdapterRegistry, docType DocType) (DocTypeAdapter, bool) {
	if local != nil {
		if a, ok := local.get(docType); ok {
			return a, true
		}
	}
	return globalDocTypeAdapters.get(docType)
}

func effectiveHasInlineObjectRefs(local *docTypeAdapterRegistry, docType DocType) bool {
	if a, ok := lookupEffectiveAdapter(local, docType); ok {
		return a.HasInlineObjectRefs
	}
	return defaultDocTypeHasInlineObjectRefs(docType)
}

func scanMarkdownInlineObjectIDs(raw []byte) ([]string, error) {
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("%w: markdown payload is not valid UTF-8", ErrInvalidObject)
	}
	return ExtractMarkdownObjectIDs(raw), nil
}

func effectiveScanInlineObjectIDs(local *docTypeAdapterRegistry, docType DocType, raw []byte) ([]string, bool, error) {
	a, ok := lookupEffectiveAdapter(local, docType)
	if !ok || a.ScanInlineObjectIDs == nil {
		return nil, false, nil
	}
	ids, err := a.ScanInlineObjectIDs(raw)
	if err != nil {
		return nil, true, err
	}
	return normalizeAndSortObjectIDs(ids), true, nil
}

func normalizeAndSortObjectIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if sha, err := NormalizeObjectSHA256(id); err == nil {
			seen[sha] = struct{}{}
		}
	}
	return sortedObjectIDs(seen)
}

func canonicalizeAndValidateWithAdapter(adapter DocTypeAdapter, doc map[string]any) ([]byte, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	if adapter.CanonicalizeAndValidate == nil {
		return CanonicalJSON(doc)
	}
	return adapter.CanonicalizeAndValidate(raw)
}

// DocTypeAdapter returns the active adapter for docType on this Vault
// (per-Vault overrides take precedence over global registrations).
func (v *Vault) DocTypeAdapter(docType DocType) (DocTypeAdapter, bool) {
	if v == nil {
		return globalDocTypeAdapters.get(docType)
	}
	return lookupEffectiveAdapter(v.adapters, docType)
}

// RegisterDocTypeAdapter installs or replaces an adapter on this Vault instance
// without mutating the global registry.
func (v *Vault) RegisterDocTypeAdapter(adapter DocTypeAdapter) error {
	if v == nil || v.adapters == nil {
		return errors.New("vault: adapter registry unavailable")
	}
	return v.adapters.register(adapter)
}

func (v *Vault) docTypeHasInlineObjectRefs(docType DocType) bool {
	if v == nil {
		return effectiveHasInlineObjectRefs(nil, docType)
	}
	return effectiveHasInlineObjectRefs(v.adapters, docType)
}

func (v *Vault) scanInlineObjectIDs(docType DocType, raw []byte) ([]string, bool, error) {
	if v == nil {
		return effectiveScanInlineObjectIDs(nil, docType, raw)
	}
	return effectiveScanInlineObjectIDs(v.adapters, docType, raw)
}

func (v *Vault) extractWithAdapter(ctx context.Context, docType DocType, input ContentExtractionInput) (ExtractedContent, error) {
	adapter, ok := v.DocTypeAdapter(docType)
	if !ok || adapter.Extractor == nil {
		return ExtractedContent{}, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ExtractedContent{}, ctx.Err()
	}
	return adapter.Extractor.Extract(ctx, input)
}
