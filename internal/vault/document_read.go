package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

// PageRange is an inclusive 1-based page filter used by partial file reads.
type PageRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// DocumentBlock is one indexed shard row exposed to readers.
type DocumentBlock struct {
	BlockID         string `json:"block_id"`
	Anchor          string `json:"anchor"`
	TopLevelBlockID string `json:"top_level_block_id,omitempty"`
	BlockType       string `json:"block_type,omitempty"`
	HeadingLevel    int    `json:"heading_level,omitempty"`
	Ordinal         int    `json:"ordinal"`
	Page            int    `json:"page,omitempty"`
	Text            string `json:"text"`
}

func shardPage(blockID string) int {
	if !strings.HasPrefix(blockID, "page_") {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(blockID, "page_"))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (s *IndexDB) queryDocumentBlocks(ctx context.Context, docID string) ([]DocumentBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
SELECT block_id, top_level_block_id, block_type, heading_level, ordinal, text, page
FROM doc_blocks
WHERE doc_id = ?
ORDER BY ordinal ASC, block_id ASC`, docID)
	if err != nil {
		return nil, fmt.Errorf("vault: query document blocks: %w", err)
	}
	defer rows.Close()
	out := []DocumentBlock{}
	for rows.Next() {
		var b DocumentBlock
		if err := rows.Scan(&b.BlockID, &b.TopLevelBlockID, &b.BlockType, &b.HeadingLevel, &b.Ordinal, &b.Text, &b.Page); err != nil {
			return nil, fmt.Errorf("vault: scan document block: %w", err)
		}
		b.Anchor = b.BlockID
		if b.Page <= 0 {
			b.Page = shardPage(b.BlockID)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate document blocks: %w", err)
	}
	return out, nil
}

// DocumentExtractionMeta returns persisted extraction metadata for one
// document without waiting for pending asynchronous jobs.
type DocumentExtractionMeta struct {
	NoTextLayer        bool `json:"no_text_layer"`
	PageCount          int  `json:"page_count,omitempty"`
	ExtractionComplete bool `json:"extraction_complete,omitempty"`
}

// DocumentExtractionMeta returns persisted extraction metadata for docID.
func (v *Vault) DocumentExtractionMeta(ctx context.Context, docID string) (DocumentExtractionMeta, error) {
	if v == nil || v.index == nil {
		return DocumentExtractionMeta{}, fmt.Errorf("vault: index is unavailable")
	}
	docID = strings.TrimSpace(docID)
	if !IsValidNodeID(docID) {
		return DocumentExtractionMeta{}, ErrInvalidID
	}
	state, found, err := v.index.documentExtractionState(ctx, docID)
	if err != nil {
		return DocumentExtractionMeta{}, err
	}
	if !found {
		return DocumentExtractionMeta{}, nil
	}
	return DocumentExtractionMeta{
		NoTextLayer:        state.NoTextLayer,
		PageCount:          state.PageCount,
		ExtractionComplete: state.complete(),
	}, nil
}

// DocumentBlocks returns every indexed shard for a document after pending
// asynchronous extraction completes.
func (v *Vault) DocumentBlocks(ctx context.Context, docID string) ([]DocumentBlock, error) {
	if v == nil || v.index == nil {
		return nil, fmt.Errorf("vault: index is unavailable")
	}
	docID = strings.TrimSpace(docID)
	if !IsValidNodeID(docID) {
		return nil, ErrInvalidID
	}
	if err := v.WaitIndexing(ctx); err != nil {
		return nil, err
	}
	return v.index.queryDocumentBlocks(ctx, docID)
}

// IndexedBlocks returns the currently indexed shards for a document without
// waiting for pending asynchronous extraction work (non-blocking UI seam).
func (v *Vault) IndexedBlocks(ctx context.Context, docID string) ([]DocumentBlock, error) {
	if v == nil || v.index == nil {
		return nil, fmt.Errorf("vault: index is unavailable")
	}
	docID = strings.TrimSpace(docID)
	if !IsValidNodeID(docID) {
		return nil, ErrInvalidID
	}
	return v.index.queryDocumentBlocks(ctx, docID)
}

// DocumentAnchors returns the ordered shard anchors currently indexed for a
// document without waiting for pending asynchronous extraction (listing seam).
func (v *Vault) DocumentAnchors(ctx context.Context, docID string) ([]string, error) {
	blocks, err := v.IndexedBlocks(ctx, docID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, b.Anchor)
	}
	return out, nil
}

func (v *Vault) readNodePayloadBytes(node *Node) ([]byte, error) {
	if node == nil || node.Payload == nil {
		return nil, ErrObjectNotReady
	}
	if node.objectReader != nil {
		data, err := node.objectReader(node.Payload.ObjectID)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrObjectNotReady, err)
		}
		return data, nil
	}
	sha, err := NormalizeObjectSHA256(node.Payload.ObjectID)
	if err != nil {
		return nil, err
	}
	data, err := readObjectBytesDirect(v.ObjectsDir(), v.Cipher(), v.MaxObjectBytes(), sha)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrObjectNotReady, err)
	}
	return data, nil
}

func (v *Vault) requireDocumentNode(ctx context.Context, docID string, want DocType, capability string) (*Node, error) {
	node, err := v.GetNode(ctx, strings.TrimSpace(docID))
	if err != nil {
		return nil, err
	}
	if node.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if want != "" && node.EffectiveDocType() != want {
		return nil, NewCapabilityUnsupportedError(node.EffectiveDocType(), capability)
	}
	return node, nil
}

// ReadMarkdownDocument returns the raw UTF-8 Markdown source and parsed sec_<n>
// sections for a native Markdown node.
func (v *Vault) ReadMarkdownDocument(ctx context.Context, docID string) (*Node, string, []MarkdownSection, error) {
	node, err := v.requireDocumentNode(ctx, docID, DocTypeMarkdown, "markdown_read")
	if err != nil {
		return nil, "", nil, err
	}
	data, err := v.readNodePayloadBytes(node)
	if err != nil {
		return node, "", nil, err
	}
	return node, string(data), ParseMarkdownSections(data), nil
}

// ReadDrawingDocument extracts readable text from a Drawing node's ViewSchema
// object and optionally returns the parsed ViewSchema object.
func (v *Vault) ReadDrawingDocument(ctx context.Context, docID string, includeViewSchema bool) (*Node, string, map[string]any, error) {
	node, err := v.requireDocumentNode(ctx, docID, DocTypeDrawing, "drawing_read")
	if err != nil {
		return nil, "", nil, err
	}
	if err := v.WaitIndexing(ctx); err != nil {
		return node, "", nil, err
	}
	data, err := v.readNodePayloadBytes(node)
	if err != nil {
		return node, "", nil, err
	}
	var schema map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &schema); err != nil {
			return node, "", nil, fmt.Errorf("vault: parse drawing schema: %w", err)
		}
	}
	text := strings.TrimSpace(transfer.ExtractDrawingText(schema))
	var outSchema map[string]any
	if includeViewSchema {
		if schema == nil {
			outSchema = map[string]any{}
		} else {
			outSchema = schema
		}
	}
	return node, text, outSchema, nil
}

// ReadFileDocument returns indexed shard text for a generic file node with
// optional block_ids and page_range partial filtering.
func (v *Vault) ReadFileDocument(ctx context.Context, docID string, blockIDs []string, pageRange *PageRange) (*Node, []DocumentBlock, string, error) {
	node, err := v.requireDocumentNode(ctx, docID, DocTypeFile, "file_read")
	if err != nil {
		return nil, nil, "", err
	}
	blocks, err := v.DocumentBlocks(ctx, docID)
	if err != nil {
		return node, nil, "", err
	}
	idSet := map[string]bool{}
	for _, id := range blockIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			idSet[trimmed] = true
		}
	}
	filtered := make([]DocumentBlock, 0, len(blocks))
	var textParts []string
	for _, b := range blocks {
		if len(idSet) > 0 && !idSet[b.BlockID] && !idSet[b.Anchor] {
			continue
		}
		if pageRange != nil {
			if b.Page < pageRange.Start || b.Page > pageRange.End {
				continue
			}
		}
		filtered = append(filtered, b)
		textParts = append(textParts, b.Text)
	}
	return node, filtered, strings.Join(textParts, "\n\n"), nil
}
