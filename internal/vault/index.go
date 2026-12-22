package vault

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

// KDocMimeType is the canonical media type reported for inline KDoc nodes.
const KDocMimeType = "application/vnd.docfabric.kdoc+json"

// documentIndex is the complete derived FTS/backlink payload for one node.
type documentIndex struct {
	DocID       string
	Kind        NodeKind
	DocType     DocType
	MimeType    string
	AssetReady  bool
	ByteSize    int64
	Title       string
	ParentID    *string
	SortOrder   int64
	Rev         int64
	ContentHash string
	UpdatedAt   time.Time
	Tags        []string
	Blocks      []kdoc.ExtractedBlock
	Headings    []kdoc.HeadingItem
	DocLinks    []kdoc.DocumentLinkRef
	AssetIDs    []string
	DrawingRefs []kdoc.DrawingRef

	BlockPages        map[string]int
	NoTextLayer       bool
	PageCount         int
	ExtractionAssetID string
}

// NodeMimeType returns the reported media type of a node.
func NodeMimeType(node *Node) string {
	if node == nil || node.Kind != NodeKindDocument {
		return ""
	}
	if node.Blob != nil {
		if mt := strings.TrimSpace(node.Blob.MimeType); mt != "" {
			return mt
		}
		if node.Blob.Filename != "" {
			ext, _ := normalizeAssetExtension(filepath.Ext(node.Blob.Filename))
			if ext != "" {
				if mt := inferMediaTypeForExtension(ext); mt != "" {
					return mt
				}
			}
		}
		return "application/octet-stream"
	}
	if node.EffectiveDocType() == DocTypeKDoc {
		return KDocMimeType
	}
	return ""
}

// NodeByteSize returns the reported payload byte size of a node.
func NodeByteSize(node *Node) int64 {
	if node == nil || node.Kind != NodeKindDocument {
		return 0
	}
	if node.Blob != nil {
		return node.Blob.ByteSize
	}
	if node.Kdoc != nil {
		if raw, err := json.Marshal(node.Kdoc); err == nil {
			return int64(len(raw))
		}
	}
	return 0
}

// NodeAssetReady reports whether the node's primary payload is locally readable.
func (v *Vault) NodeAssetReady(node *Node) bool {
	if node == nil || node.Kind != NodeKindDocument || node.Blob == nil {
		return true
	}
	if v == nil {
		return node.Blob.AssetID != ""
	}
	sha, err := NormalizeAssetSHA256(node.Blob.AssetID)
	if err != nil {
		return false
	}
	_, _, _, err = findAssetFileOnDisk(v.AssetsDir(), sha)
	return err == nil
}

func normalizeTags(tags []string) []string {
	if len(tags) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}

// buildBaseDocumentIndex builds the metadata row that is persisted
// synchronously on every mutation, before asynchronous extraction completes.
func buildBaseDocumentIndex(v *Vault, node *Node) documentIndex {
	out := documentIndex{
		DocID:       node.ID,
		Kind:        node.Kind,
		Title:       node.Title,
		ParentID:    node.ParentID,
		SortOrder:   node.SortOrder,
		Rev:         node.Rev,
		ContentHash: node.ContentHash,
		UpdatedAt:   node.UpdatedAt,
		Tags:        normalizeTags(node.Tags),
		AssetReady:  true,
	}
	if node.Kind == NodeKindDocument {
		out.DocType = node.EffectiveDocType()
		out.MimeType = NodeMimeType(node)
		out.ByteSize = NodeByteSize(node)
		out.AssetReady = v.NodeAssetReady(node)
		out.AssetIDs = node.ReferencedAssetIDs()
	}
	return out
}

// buildFullDocumentIndex combines synchronous metadata with extractor output.
func buildFullDocumentIndex(v *Vault, node *Node, extracted ExtractedContent) documentIndex {
	out := buildBaseDocumentIndex(v, node)
	out.Blocks = extracted.Blocks
	out.Headings = extracted.Headings
	out.DocLinks = extracted.DocLinks
	out.DrawingRefs = extracted.DrawingRefs
	out.BlockPages = extracted.BlockPages
	out.NoTextLayer = extracted.NoTextLayer
	out.PageCount = extracted.PageCount
	if extracted.ExtractionComplete && node != nil && node.Blob != nil {
		if sha, err := NormalizeAssetSHA256(node.Blob.AssetID); err == nil {
			out.ExtractionAssetID = sha
		}
	}
	seen := map[string]struct{}{}
	for _, id := range out.AssetIDs {
		if id != "" {
			seen[id] = struct{}{}
		}
	}
	for _, id := range extracted.AssetIDs {
		if id != "" {
			if sha, err := NormalizeAssetSHA256(id); err == nil {
				seen[sha] = struct{}{}
			}
		}
	}
	out.AssetIDs = sortedAssetIDs(seen)
	return out
}

func (v *Vault) syncNodeIndexLocked(ctx context.Context, node *Node) error {
	if v == nil || v.index == nil || node == nil {
		return nil
	}
	if node.IsDeleted() {
		v.cancelIndexJob(node.ID)
		return v.index.DeleteDocumentIndex(ctx, node.ID)
	}
	if node.Kind == NodeKindDocument && isPDFFileNode(node) {
		handled, err := v.trySyncPDFNodeIndexLocked(ctx, node)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
	}
	if v.indexQueue != nil {
		// Invalidate any older extraction snapshot before writing fresh metadata
		// so a racing worker cannot overwrite the newer rev.
		v.indexQueue.Cancel(node.ID)
	}
	idx := buildBaseDocumentIndex(v, node)
	if err := v.index.UpsertDocumentIndex(ctx, idx); err != nil {
		return err
	}
	if node.Kind == NodeKindDocument && v.indexQueue != nil {
		v.attachAssetReader(node)
		v.indexQueue.Schedule(node)
	}
	return nil
}

// trySyncPDFNodeIndexLocked incrementally refreshes one PDF document whose
// pages were already extracted from the same blob asset. It preserves page
// blocks and only rebuilds annotation comment shards (no page re-extraction).
func (v *Vault) trySyncPDFNodeIndexLocked(ctx context.Context, node *Node) (bool, error) {
	if v == nil || v.index == nil || node == nil || node.Blob == nil || isDeletedNode(node) {
		return false, nil
	}
	sha, err := NormalizeAssetSHA256(node.Blob.AssetID)
	if err != nil {
		return false, nil
	}
	state, found, err := v.index.documentExtractionState(ctx, node.ID)
	if err != nil || !found {
		return false, err
	}
	if !state.complete() || state.ExtractionAssetID != sha {
		return false, nil
	}
	existing, err := v.index.queryDocumentBlocks(ctx, node.ID)
	if err != nil {
		return false, err
	}
	v.cancelIndexJob(node.ID)
	v.attachAssetReader(node)
	extracted := ExtractedContent{
		NoTextLayer:        state.NoTextLayer,
		PageCount:          state.PageCount,
		ExtractionComplete: true,
		BlockPages:         map[string]int{},
	}
	for _, b := range existing {
		if strings.HasPrefix(b.BlockID, "pdf_comment_") || b.BlockType == "pdf_comment" {
			continue
		}
		page := b.Page
		if page <= 0 {
			page = shardPage(b.BlockID)
		}
		if page > 0 {
			extracted.BlockPages[b.BlockID] = page
		}
		extracted.Blocks = append(extracted.Blocks, kdoc.ExtractedBlock{
			BlockID:         b.BlockID,
			TopLevelBlockID: b.TopLevelBlockID,
			BlockType:       b.BlockType,
			HeadingLevel:    b.HeadingLevel,
			Text:            b.Text,
		})
	}
	commentBlocks, commentPages := pdfAnnotationBlocks(ctx, node, func(c context.Context, assetID string) ([]byte, error) {
		if c != nil && c.Err() != nil {
			return nil, c.Err()
		}
		sha, err := NormalizeAssetSHA256(assetID)
		if err != nil {
			return nil, err
		}
		return readAssetBytesDirect(v.AssetsDir(), v.Cipher(), v.MaxAssetBytes(), sha)
	})
	extracted.Blocks = append(extracted.Blocks, commentBlocks...)
	for id, page := range commentPages {
		extracted.BlockPages[id] = page
	}
	idx := buildFullDocumentIndex(v, node, extracted)
	if err := v.index.UpsertDocumentIndex(ctx, idx); err != nil {
		return true, err
	}
	return true, nil
}

func isDeletedNode(node *Node) bool {
	return node != nil && node.IsDeleted()
}

func (v *Vault) deleteNodeIndexLocked(ctx context.Context, id string) error {
	if v == nil || v.index == nil {
		return nil
	}
	v.cancelIndexJob(id)
	return v.index.DeleteDocumentIndex(ctx, id)
}

func (v *Vault) cancelIndexJob(id string) {
	if v != nil && v.indexQueue != nil {
		v.indexQueue.Cancel(id)
	}
}

// extractNodeContent invokes the registered ContentExtractor for one snapshot.
func (v *Vault) extractNodeContent(ctx context.Context, node *Node) (ExtractedContent, error) {
	if v == nil || node == nil || node.Kind != NodeKindDocument {
		return ExtractedContent{}, nil
	}
	if v.extractors == nil {
		return ExtractedContent{}, nil
	}
	attach := func(c context.Context, assetID string) ([]byte, error) {
		if c != nil && c.Err() != nil {
			return nil, c.Err()
		}
		if node.assetReader != nil {
			return node.assetReader(assetID)
		}
		sha, err := NormalizeAssetSHA256(assetID)
		if err != nil {
			return nil, err
		}
		return readAssetBytesDirect(v.AssetsDir(), v.Cipher(), v.MaxAssetBytes(), sha)
	}
	input := ContentExtractionInput{
		Node:             node,
		ReadAsset:        attach,
		PDFPageExtractor: v.PDFPageExtractor(),
		AssetAvailable:   v.NodeAssetReady(node),
		ReadBlob: func(c context.Context) ([]byte, error) {
			if node.Blob == nil {
				return nil, ErrAssetNotReady
			}
			if c != nil && c.Err() != nil {
				return nil, c.Err()
			}
			return attach(c, node.Blob.AssetID)
		},
	}
	return v.extractors.Extract(ctx, node.EffectiveDocType(), input)
}

func (v *Vault) recordIndexWarning(docID string, err error) {
	if v == nil || err == nil {
		return
	}
	v.indexWarnMu.Lock()
	if v.indexWarnings == nil {
		v.indexWarnings = map[string]error{}
	}
	v.indexWarnings[docID] = err
	v.indexWarnMu.Unlock()
}

func (v *Vault) clearIndexWarning(docID string) {
	if v == nil {
		return
	}
	v.indexWarnMu.Lock()
	delete(v.indexWarnings, docID)
	v.indexWarnMu.Unlock()
}

// IndexWarning returns the last non-fatal extraction error for a document.
func (v *Vault) IndexWarning(docID string) error {
	if v == nil {
		return nil
	}
	v.indexWarnMu.RLock()
	defer v.indexWarnMu.RUnlock()
	return v.indexWarnings[docID]
}

// WaitIndexing waits until all queued asynchronous extractions finish.
func (v *Vault) WaitIndexing(ctx context.Context) error {
	if v == nil || v.indexQueue == nil {
		return nil
	}
	return v.indexQueue.Wait(ctx)
}

func insertDocumentIndexTx(ctx context.Context, tx *sql.Tx, idx documentIndex) error {
	deleteDocumentIndexTx(ctx, tx, idx.DocID)

	tags := normalizeTags(idx.Tags)
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return fmt.Errorf("vault: encode tags: %w", err)
	}
	parentID := any(nil)
	if idx.ParentID != nil {
		parentID = *idx.ParentID
	}
	assetReady := 0
	if idx.AssetReady {
		assetReady = 1
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO indexed_docs (doc_id, kind, title, parent_id, sort_order, rev, content_hash, tags_json, updated_at, deleted_at, doc_type, mime_type, asset_ready, byte_size, no_text_layer, page_count, extraction_asset_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?, ?, ?)`, idx.DocID, string(idx.Kind), idx.Title, parentID, idx.SortOrder, idx.Rev, idx.ContentHash, string(tagsJSON), idx.UpdatedAt.UTC().Format(time.RFC3339Nano), string(idx.DocType), idx.MimeType, assetReady, idx.ByteSize, boolToInt(idx.NoTextLayer), idx.PageCount, idx.ExtractionAssetID); err != nil {
		return fmt.Errorf("vault: insert indexed doc %s: %w", idx.DocID, err)
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO doc_tags (doc_id, tag) VALUES (?, ?)`, idx.DocID, tag); err != nil {
			return fmt.Errorf("vault: insert doc tag: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fts_docs (doc_id, title, tags) VALUES (?, ?, ?)`, idx.DocID, idx.Title, strings.Join(tags, " ")); err != nil {
		return fmt.Errorf("vault: insert fts doc %s: %w", idx.DocID, err)
	}
	if idx.Kind != NodeKindDocument {
		return nil
	}
	for ordinal, block := range idx.Blocks {
		page := 0
		if idx.BlockPages != nil {
			page = idx.BlockPages[block.BlockID]
		}
		if page <= 0 {
			page = shardPage(block.BlockID)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO doc_blocks (doc_id, block_id, top_level_block_id, block_type, heading_level, ordinal, text, page)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, idx.DocID, block.BlockID, block.TopLevelBlockID, block.BlockType, block.HeadingLevel, ordinal, block.Text, page); err != nil {
			return fmt.Errorf("vault: insert doc block %s/%s: %w", idx.DocID, block.BlockID, err)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO fts_blocks (doc_id, block_id, top_level_block_id, block_type, heading_level, ordinal, text)
VALUES (?, ?, ?, ?, ?, ?, ?)`, idx.DocID, block.BlockID, block.TopLevelBlockID, block.BlockType, block.HeadingLevel, ordinal, block.Text); err != nil {
			return fmt.Errorf("vault: insert fts block %s/%s: %w", idx.DocID, block.BlockID, err)
		}
	}
	for ordinal, heading := range idx.Headings {
		if _, err := tx.ExecContext(ctx, `
INSERT OR REPLACE INTO headings (doc_id, block_id, level, text, ordinal) VALUES (?, ?, ?, ?, ?)`, idx.DocID, heading.BlockID, heading.Level, heading.Text, ordinal); err != nil {
			return fmt.Errorf("vault: insert heading %s/%s: %w", idx.DocID, heading.BlockID, err)
		}
	}
	for ordinal, link := range idx.DocLinks {
		if link.DocumentID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO doc_links (source_doc_id, occurrence_id, source_block_id, target_doc_id, target_block_id, ordinal)
VALUES (?, ?, ?, ?, ?, ?)`, idx.DocID, link.OccurrenceID, link.SourceBlockID, link.DocumentID, link.BlockID, ordinal); err != nil {
			return fmt.Errorf("vault: insert doc link: %w", err)
		}
	}
	for _, assetID := range idx.AssetIDs {
		if assetID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO asset_refs (doc_id, asset_id) VALUES (?, ?)`, idx.DocID, assetID); err != nil {
			return fmt.Errorf("vault: insert asset ref: %w", err)
		}
	}
	for _, drawing := range idx.DrawingRefs {
		if drawing.DrawingID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO drawing_refs (doc_id, drawing_id, version) VALUES (?, ?, ?)`, idx.DocID, drawing.DrawingID, drawing.Version); err != nil {
			return fmt.Errorf("vault: insert drawing ref: %w", err)
		}
	}
	return nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func deleteDocumentIndexTx(ctx context.Context, tx *sql.Tx, docID string) error {
	stmts := []string{
		`DELETE FROM fts_docs WHERE doc_id = ?`,
		`DELETE FROM fts_blocks WHERE doc_id = ?`,
		`DELETE FROM doc_blocks WHERE doc_id = ?`,
		`DELETE FROM headings WHERE doc_id = ?`,
		`DELETE FROM doc_links WHERE source_doc_id = ?`,
		`DELETE FROM doc_tags WHERE doc_id = ?`,
		`DELETE FROM asset_refs WHERE doc_id = ?`,
		`DELETE FROM drawing_refs WHERE doc_id = ?`,
		`DELETE FROM indexed_docs WHERE doc_id = ?`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt, docID); err != nil {
			return fmt.Errorf("vault: delete index for %s: %w", docID, err)
		}
	}
	return nil
}

// UpsertDocumentIndex atomically replaces all derived rows for one node.
func (s *IndexDB) UpsertDocumentIndex(ctx context.Context, idx documentIndex) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("vault: begin index upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertDocumentIndexTx(ctx, tx, idx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("vault: commit index upsert: %w", err)
	}
	return nil
}

// DeleteDocumentIndex removes all derived rows for one node.
func (s *IndexDB) DeleteDocumentIndex(ctx context.Context, docID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("vault: begin index delete: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := deleteDocumentIndexTx(ctx, tx, docID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("vault: commit index delete: %w", err)
	}
	return nil
}

// rebuildIndex atomically clears and repopulates the derived index in a
// deterministic order (doc ID, then ExtractIndex document order).
func (s *IndexDB) rebuildIndex(ctx context.Context, docs []documentIndex) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sorted := make([]documentIndex, len(docs))
	copy(sorted, docs)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].DocID < sorted[j].DocID })

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("vault: begin index rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{
		`DELETE FROM fts_docs`,
		`DELETE FROM fts_blocks`,
		`DELETE FROM doc_blocks`,
		`DELETE FROM headings`,
		`DELETE FROM doc_links`,
		`DELETE FROM doc_tags`,
		`DELETE FROM asset_refs`,
		`DELETE FROM drawing_refs`,
		`DELETE FROM indexed_docs`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("vault: clear index: %w", err)
		}
	}
	for _, doc := range sorted {
		if err := insertDocumentIndexTx(ctx, tx, doc); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO vault_meta (key, value) VALUES ('index_built', '1')
ON CONFLICT(key) DO UPDATE SET value = excluded.value`); err != nil {
		return fmt.Errorf("vault: mark index built: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("vault: commit index rebuild: %w", err)
	}
	return nil
}

// normalizeNodeForIndex validates an envelope and returns a copy with
// normalized arrays, recomputed content_hash, and deterministic metadata.
// When bumpFrom >= 0 and the incoming rev is not greater than bumpFrom, the rev
// is bumped to bumpFrom+1; otherwise a positive envelope rev is respected.
func normalizeNodeForIndex(node *Node, bumpFrom int64, bump bool, now time.Time) (*Node, error) {
	if node == nil {
		return nil, fmt.Errorf("vault: nil node")
	}
	if !IsValidNodeID(node.ID) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, node.ID)
	}
	title := strings.TrimSpace(node.Title)
	if title == "" {
		return nil, ErrInvalidTitle
	}
	cp := *node
	cp.Title = title
	cp.Tags = normalizeTags(node.Tags)
	if err := normalizeNodePayload(&cp); err != nil {
		return nil, err
	}
	if bump {
		if cp.Rev <= bumpFrom {
			cp.Rev = bumpFrom + 1
		}
	}
	if cp.Rev <= 0 {
		cp.Rev = 1
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now.UTC()
	}
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = cp.CreatedAt
	}
	return &cp, nil
}

// reconcileIndexLocked rebuilds the derived index deterministically from all
// valid, non-deleted node files on disk. Invalid files are skipped safely.
func (v *Vault) reconcileIndexLocked(ctx context.Context) error {
	entries, err := os.ReadDir(v.DocsDir())
	if err != nil {
		if os.IsNotExist(err) {
			entries = nil
		} else {
			return fmt.Errorf("vault: read docs dir: %w", err)
		}
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, NodeFileSuffix) {
			continue
		}
		id := strings.TrimSuffix(name, NodeFileSuffix)
		if !IsValidNodeID(id) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	now := v.now()
	docs := make([]documentIndex, 0, len(ids))
	indexNodes := make([]*Node, 0, len(ids))
	for _, id := range ids {
		raw, err := os.ReadFile(v.nodePath(id))
		if err != nil {
			continue
		}
		plaintext, err := v.decryptBlob(raw)
		if err != nil {
			continue
		}
		var node Node
		if err := json.Unmarshal(plaintext, &node); err != nil {
			continue
		}
		if node.ID != id {
			continue
		}
		normalized, err := normalizeNodeForIndex(&node, 0, false, now)
		if err != nil {
			continue
		}
		if normalized.IsDeleted() {
			continue
		}
		v.attachAssetReader(normalized)
		docs = append(docs, buildBaseDocumentIndex(v, normalized))
		indexNodes = append(indexNodes, normalized)
	}
	if v.indexQueue != nil {
		v.indexQueue.CancelAll()
	}
	if err := v.index.rebuildIndex(ctx, docs); err != nil {
		return err
	}
	if v.indexQueue != nil {
		for _, node := range indexNodes {
			if node.Kind == NodeKindDocument {
				v.indexQueue.Schedule(node)
			}
		}
	}
	return v.reconcileAssetsLocked(ctx)
}

func (s *IndexDB) indexedRev(ctx context.Context, docID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rev int64
	err := s.db.QueryRowContext(ctx, `SELECT rev FROM indexed_docs WHERE doc_id = ?`, docID).Scan(&rev)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("vault: lookup indexed rev: %w", err)
	}
	return rev, nil
}

func (s *IndexDB) indexedDocIDs(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT doc_id FROM indexed_docs ORDER BY doc_id`)
	if err != nil {
		return nil, fmt.Errorf("vault: list indexed docs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("vault: scan indexed doc id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate indexed doc ids: %w", err)
	}
	return ids, nil
}

// RebuildIndex deterministically rebuilds the local FTS/backlink index from
// every valid node file in the active vault.
func (v *Vault) RebuildIndex(ctx context.Context) error {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.reconcileIndexLocked(ctx)
}

type documentExtractionState struct {
	ExtractionAssetID string
	NoTextLayer       bool
	PageCount         int
}

func (s documentExtractionState) complete() bool {
	return strings.TrimSpace(s.ExtractionAssetID) != ""
}

func (s *IndexDB) documentExtractionState(ctx context.Context, docID string) (documentExtractionState, bool, error) {
	if s == nil || s.db == nil {
		return documentExtractionState{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		state       documentExtractionState
		noTextLayer int
	)
	err := s.db.QueryRowContext(ctx, `
SELECT extraction_asset_id, no_text_layer, page_count
FROM indexed_docs WHERE doc_id = ?`, docID).Scan(&state.ExtractionAssetID, &noTextLayer, &state.PageCount)
	if err == sql.ErrNoRows {
		return documentExtractionState{}, false, nil
	}
	if err != nil {
		return documentExtractionState{}, false, fmt.Errorf("vault: lookup extraction state: %w", err)
	}
	state.NoTextLayer = noTextLayer != 0
	return state, true, nil
}

func (s *IndexDB) documentIDsForAsset(ctx context.Context, sha string) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT doc_id FROM asset_refs WHERE asset_id = ? ORDER BY doc_id`, sha)
	if err != nil {
		return nil, fmt.Errorf("vault: lookup asset refs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("vault: scan asset ref doc: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate asset ref docs: %w", err)
	}
	return ids, nil
}
