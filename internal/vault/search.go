package vault

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Search runs a block-level full-text search against the active vault's FTS5
// index. Search results are deterministic and safe for UI/MCP consumption.
func (v *Vault) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	if v == nil || v.index == nil {
		return SearchResponse{}, errors.New("vault: index is unavailable")
	}
	if err := v.WaitIndexing(ctx); err != nil {
		return SearchResponse{}, err
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.index.SearchIndex(ctx, req)
}

// GetDocumentLinks returns the indexed outlinks and backlinks for one document.
func (v *Vault) GetDocumentLinks(ctx context.Context, docID string) (DocumentLinks, error) {
	if v == nil || v.index == nil {
		return DocumentLinks{}, errors.New("vault: index is unavailable")
	}
	docID = strings.TrimSpace(docID)
	if !IsValidNodeID(docID) {
		return DocumentLinks{}, ErrInvalidID
	}
	if err := v.WaitIndexing(ctx); err != nil {
		return DocumentLinks{}, err
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.index.getDocumentLinks(ctx, docID)
}

// GetDocumentTitle resolves a document title from the index (falling back to
// the node envelope on disk if needed).
func (v *Vault) GetDocumentTitle(ctx context.Context, docID string) (string, error) {
	if v == nil || v.index == nil {
		return "", errors.New("vault: index is unavailable")
	}
	docID = strings.TrimSpace(docID)
	if !IsValidNodeID(docID) {
		return "", ErrInvalidID
	}
	v.mu.RLock()
	title, found, err := v.index.documentTitle(ctx, docID)
	v.mu.RUnlock()
	if err != nil {
		return "", err
	}
	if found {
		return title, nil
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	node, err := v.readNodeFileLocked(docID)
	if err != nil {
		return "", err
	}
	return node.Title, nil
}

func buildSearchQuery(input string) (ftsQuery string, terms []string) {
	var parts []string
	for i := 0; i < len(input); {
		r, size := utf8.DecodeRuneInString(input[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		switch {
		case unicode.Is(unicode.Han, r):
			j := i
			for j < len(input) {
				r2, sz2 := utf8.DecodeRuneInString(input[j:])
				if !unicode.Is(unicode.Han, r2) {
					break
				}
				j += sz2
			}
			run := input[i:j]
			terms = append(terms, run)
			quoted := strings.ReplaceAll(run, `"`, "")
			if quoted != "" {
				parts = append(parts, `"`+quoted+`"`)
			}
			i = j
		case isWordRune(r):
			j := i
			for j < len(input) {
				r2, sz2 := utf8.DecodeRuneInString(input[j:])
				if !isWordRune(r2) {
					break
				}
				j += sz2
			}
			word := strings.ToLower(input[i:j])
			word = strings.ReplaceAll(word, `"`, "")
			if word != "" {
				terms = append(terms, word)
				parts = append(parts, `"`+word+`"*`)
			}
			i = j
		default:
			i += size
		}
	}
	return strings.Join(parts, " AND "), terms
}

type rawSearchHit struct {
	result  SearchResult
	ordinal int
	title   bool
}

func (s *IndexDB) SearchIndex(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	query := strings.TrimSpace(req.Query)
	response := SearchResponse{Query: req.Query, Results: []SearchResult{}}
	tags := normalizeTags(req.Tags)

	if query == "" {
		rows, err := s.queryEmptySearch(ctx, tags, limit)
		if err != nil {
			return SearchResponse{}, err
		}
		response.Results = rows
		response.Total = len(rows)
		return response, nil
	}

	ftsQuery, terms := buildSearchQuery(query)
	if ftsQuery == "" {
		return response, nil
	}

	tagClause, tagArgs := tagFilterSQL("d.doc_id", tags)

	titleRows, err := s.queryTitleHits(ctx, ftsQuery, tagClause, tagArgs, limit, terms)
	if err != nil {
		return SearchResponse{}, err
	}
	blockRows, err := s.queryBlockHits(ctx, ftsQuery, tagClause, tagArgs, limit, terms)
	if err != nil {
		return SearchResponse{}, err
	}

	combined := make([]rawSearchHit, 0, len(titleRows)+len(blockRows))
	combined = append(combined, titleRows...)
	combined = append(combined, blockRows...)
	sort.SliceStable(combined, func(i, j int) bool {
		a, b := combined[i], combined[j]
		if a.result.Score != b.result.Score {
			return a.result.Score > b.result.Score
		}
		if a.title != b.title {
			return a.title
		}
		if a.result.DocID != b.result.DocID {
			return a.result.DocID < b.result.DocID
		}
		if a.result.BlockID != b.result.BlockID {
			return a.result.BlockID < b.result.BlockID
		}
		return a.ordinal < b.ordinal
	})
	total := len(combined)
	if len(combined) > limit {
		combined = combined[:limit]
	}
	results := make([]SearchResult, 0, len(combined))
	for _, hit := range combined {
		results = append(results, hit.result)
	}
	response.Results = results
	response.Total = total
	return response, nil
}

func tagFilterSQL(docIDExpr string, tags []string) (string, []any) {
	if len(tags) == 0 {
		return "", nil
	}
	var b strings.Builder
	args := make([]any, 0, len(tags))
	for _, tag := range tags {
		b.WriteString(" AND EXISTS (SELECT 1 FROM doc_tags t WHERE t.doc_id = ")
		b.WriteString(docIDExpr)
		b.WriteString(" AND t.tag = ?)")
		args = append(args, tag)
	}
	return b.String(), args
}

func (s *IndexDB) anchorsForDocLocked(ctx context.Context, docID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT block_id FROM doc_blocks WHERE doc_id = ? ORDER BY ordinal ASC, block_id ASC`, docID)
	if err != nil {
		return nil, fmt.Errorf("vault: query doc anchors: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var anchor string
		if err := rows.Scan(&anchor); err != nil {
			return nil, fmt.Errorf("vault: scan doc anchor: %w", err)
		}
		out = append(out, anchor)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate doc anchors: %w", err)
	}
	return out, nil
}

func (s *IndexDB) queryEmptySearch(ctx context.Context, tags []string, limit int) ([]SearchResult, error) {
	tagClause, tagArgs := tagFilterSQL("d.doc_id", tags)
	query := `
SELECT d.doc_id, d.title, d.tags_json, d.doc_type, d.mime_type, d.byte_size, d.object_ready
FROM indexed_docs d
WHERE 1 = 1` + tagClause + `
ORDER BY d.sort_order ASC, d.title ASC, d.doc_id ASC
LIMIT ?`
	args := append(append([]any{}, tagArgs...), limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("vault: list searchable docs: %w", err)
	}
	out := []SearchResult{}
	for rows.Next() {
		var (
			docID, title, tagsJSON, docType, mimeType string
			byteSize                                  int64
			objectReady                               int
		)
		if err := rows.Scan(&docID, &title, &tagsJSON, &docType, &mimeType, &byteSize, &objectReady); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("vault: scan doc search row: %w", err)
		}
		var tagList []string
		_ = json.Unmarshal([]byte(tagsJSON), &tagList)
		out = append(out, SearchResult{
			DocID:        docID,
			Title:        title,
			DocType:      docType,
			MimeType:     mimeType,
			ByteSize:     byteSize,
			ObjectReady:  objectReady != 0,
			MatchType:    "title",
			Snippet:      html.EscapeString(title),
			PlainSnippet: title,
			Tags:         tagList,
		})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("vault: iterate doc search rows: %w", err)
	}
	_ = rows.Close()
	for i := range out {
		anchors, aerr := s.anchorsForDocLocked(ctx, out[i].DocID)
		if aerr != nil {
			return nil, aerr
		}
		out[i].Anchors = anchors
	}
	return out, nil
}

func (s *IndexDB) queryTitleHits(ctx context.Context, ftsQuery, tagClause string, tagArgs []any, limit int, terms []string) ([]rawSearchHit, error) {
	query := `
SELECT d.doc_id, d.title, d.tags_json, d.doc_type, d.mime_type, d.byte_size, d.object_ready, bm25(fts_docs) AS rank
FROM fts_docs
JOIN indexed_docs d ON d.doc_id = fts_docs.doc_id
WHERE fts_docs MATCH ?` + tagClause + `
ORDER BY rank ASC, d.doc_id ASC
LIMIT ?`
	args := []any{ftsQuery}
	args = append(args, tagArgs...)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("vault: search titles: %w", err)
	}
	out := []rawSearchHit{}
	for rows.Next() {
		var (
			docID, title, tagsJSON, docType, mimeType string
			byteSize                                  int64
			objectReady                               int
			rank                                      float64
		)
		if err := rows.Scan(&docID, &title, &tagsJSON, &docType, &mimeType, &byteSize, &objectReady, &rank); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("vault: scan title hit: %w", err)
		}
		var tagList []string
		_ = json.Unmarshal([]byte(tagsJSON), &tagList)
		score := -rank + 10
		if math.IsNaN(score) || math.IsInf(score, 0) {
			score = 10
		}
		snippet, plain := highlightSnippet(title, terms, 160)
		out = append(out, rawSearchHit{
			title: true,
			result: SearchResult{
				DocID:        docID,
				Title:        title,
				DocType:      docType,
				MimeType:     mimeType,
				ByteSize:     byteSize,
				ObjectReady:  objectReady != 0,
				MatchType:    "title",
				Snippet:      snippet,
				PlainSnippet: plain,
				Tags:         tagList,
				Score:        score,
			},
		})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("vault: iterate title hits: %w", err)
	}
	_ = rows.Close()
	for i := range out {
		anchors, aerr := s.anchorsForDocLocked(ctx, out[i].result.DocID)
		if aerr != nil {
			return nil, aerr
		}
		out[i].result.Anchors = anchors
	}
	return out, nil
}

func (s *IndexDB) queryBlockHits(ctx context.Context, ftsQuery, tagClause string, tagArgs []any, limit int, terms []string) ([]rawSearchHit, error) {
	query := `
SELECT d.doc_id, d.title, d.tags_json, d.doc_type, d.mime_type, d.byte_size, d.object_ready,
       fts_blocks.block_id, fts_blocks.top_level_block_id, fts_blocks.block_type,
       fts_blocks.heading_level, fts_blocks.ordinal, fts_blocks.text,
       COALESCE(b.page, 0), bm25(fts_blocks) AS rank
FROM fts_blocks
JOIN indexed_docs d ON d.doc_id = fts_blocks.doc_id
LEFT JOIN doc_blocks b ON b.doc_id = fts_blocks.doc_id AND b.block_id = fts_blocks.block_id
WHERE fts_blocks MATCH ? AND d.kind = 'document'` + tagClause + `
ORDER BY rank ASC, d.doc_id ASC, fts_blocks.ordinal ASC
LIMIT ?`
	args := []any{ftsQuery}
	args = append(args, tagArgs...)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("vault: search blocks: %w", err)
	}
	defer rows.Close()
	out := []rawSearchHit{}
	for rows.Next() {
		var (
			docID, title, tagsJSON, docType, mimeType string
			byteSize                                  int64
			objectReady                               int
			blockID, topLevelID, blockType            string
			headingLevel, ordinal                     int
			text                                      string
			page                                      int
			rank                                      float64
		)
		if err := rows.Scan(&docID, &title, &tagsJSON, &docType, &mimeType, &byteSize, &objectReady,
			&blockID, &topLevelID, &blockType, &headingLevel, &ordinal, &text, &page, &rank); err != nil {
			return nil, fmt.Errorf("vault: scan block hit: %w", err)
		}
		var tagList []string
		_ = json.Unmarshal([]byte(tagsJSON), &tagList)
		score := -rank
		if math.IsNaN(score) || math.IsInf(score, 0) {
			score = 0
		}
		snippet, plain := highlightSnippet(text, terms, 180)
		if page <= 0 {
			page = shardPage(blockID)
		}
		anchor := blockID
		if strings.HasPrefix(blockID, "pdf_comment_") && page > 0 {
			anchor = fmt.Sprintf("page_%d", page)
		}
		out = append(out, rawSearchHit{
			ordinal: ordinal,
			result: SearchResult{
				DocID:           docID,
				Title:           title,
				DocType:         docType,
				MimeType:        mimeType,
				ByteSize:        byteSize,
				ObjectReady:     objectReady != 0,
				MatchType:       "block",
				BlockID:         blockID,
				Anchor:          anchor,
				Anchors:         []string{anchor},
				TopLevelBlockID: topLevelID,
				BlockType:       blockType,
				HeadingLevel:    headingLevel,
				Page:            page,
				Snippet:         snippet,
				PlainSnippet:    plain,
				Tags:            tagList,
				Score:           score,
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("vault: iterate block hits: %w", err)
	}
	return out, nil
}

func (s *IndexDB) documentTitle(ctx context.Context, docID string) (string, bool, error) {
	var title string
	err := s.db.QueryRowContext(ctx, `SELECT title FROM indexed_docs WHERE doc_id = ?`, docID).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("vault: lookup document title: %w", err)
	}
	return title, true, nil
}

func (s *IndexDB) getDocumentLinks(ctx context.Context, docID string) (DocumentLinks, error) {
	title, found, err := s.documentTitle(ctx, docID)
	if err != nil {
		return DocumentLinks{}, err
	}
	if !found {
		return DocumentLinks{}, ErrNotFound
	}
	out := DocumentLinks{
		DocID:     docID,
		Title:     title,
		Outlinks:  []DocumentLinkEntry{},
		Backlinks: []DocumentLinkEntry{},
	}

	outRows, err := s.db.QueryContext(ctx, `
SELECT l.target_doc_id, COALESCE(d.title, ''), l.target_block_id, l.source_block_id, l.occurrence_id,
       COALESCE((SELECT b.text FROM doc_blocks b WHERE b.doc_id = l.target_doc_id AND b.block_id = l.target_block_id), '')
FROM doc_links l
LEFT JOIN indexed_docs d ON d.doc_id = l.target_doc_id
WHERE l.source_doc_id = ?
ORDER BY l.ordinal ASC, l.target_doc_id ASC, l.target_block_id ASC`, docID)
	if err != nil {
		return DocumentLinks{}, fmt.Errorf("vault: query outlinks: %w", err)
	}
	defer outRows.Close()
	seenOut := map[string]bool{}
	for outRows.Next() {
		var entry DocumentLinkEntry
		var snippet string
		if err := outRows.Scan(&entry.DocID, &entry.Title, &entry.BlockID, &entry.SourceBlockID, &entry.OccurrenceID, &snippet); err != nil {
			return DocumentLinks{}, fmt.Errorf("vault: scan outlink: %w", err)
		}
		key := entry.DocID + "\x00" + entry.BlockID + "\x00" + entry.SourceBlockID + "\x00" + entry.OccurrenceID
		if seenOut[key] {
			continue
		}
		seenOut[key] = true
		entry.Snippet = clipPlain(snippet, 140)
		out.Outlinks = append(out.Outlinks, entry)
	}
	if err := outRows.Err(); err != nil {
		return DocumentLinks{}, fmt.Errorf("vault: iterate outlinks: %w", err)
	}

	backRows, err := s.db.QueryContext(ctx, `
SELECT l.source_doc_id, COALESCE(d.title, ''), l.source_block_id, l.occurrence_id,
       COALESCE((SELECT b.text FROM doc_blocks b WHERE b.doc_id = l.source_doc_id AND b.block_id = l.source_block_id), '')
FROM doc_links l
LEFT JOIN indexed_docs d ON d.doc_id = l.source_doc_id
WHERE l.target_doc_id = ?
ORDER BY l.source_doc_id ASC, l.ordinal ASC, l.source_block_id ASC`, docID)
	if err != nil {
		return DocumentLinks{}, fmt.Errorf("vault: query backlinks: %w", err)
	}
	defer backRows.Close()
	seenBack := map[string]bool{}
	for backRows.Next() {
		var entry DocumentLinkEntry
		var snippet string
		if err := backRows.Scan(&entry.DocID, &entry.Title, &entry.SourceBlockID, &entry.OccurrenceID, &snippet); err != nil {
			return DocumentLinks{}, fmt.Errorf("vault: scan backlink: %w", err)
		}
		entry.BlockID = entry.SourceBlockID
		key := entry.DocID + "\x00" + entry.SourceBlockID + "\x00" + entry.OccurrenceID
		if seenBack[key] {
			continue
		}
		seenBack[key] = true
		entry.Snippet = clipPlain(snippet, 140)
		out.Backlinks = append(out.Backlinks, entry)
	}
	if err := backRows.Err(); err != nil {
		return DocumentLinks{}, fmt.Errorf("vault: iterate backlinks: %w", err)
	}
	return out, nil
}

func clipPlain(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "…"
}

func highlightSnippet(text string, terms []string, maxRunes int) (highlighted, plain string) {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if maxRunes <= 0 {
		maxRunes = 160
	}
	if len(terms) == 0 || len(runes) == 0 {
		clipped := clipPlain(text, maxRunes)
		return html.EscapeString(clipped), clipped
	}
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}

	type span struct{ start, end int }
	termRunes := make([][]rune, 0, len(terms))
	for _, term := range terms {
		tr := []rune(strings.ToLower(term))
		if len(tr) == 0 {
			continue
		}
		termRunes = append(termRunes, tr)
	}
	// Longer terms first so phrase matches take precedence over single chars.
	sort.SliceStable(termRunes, func(i, j int) bool { return len(termRunes[i]) > len(termRunes[j]) })

	var spans []span
	for _, term := range termRunes {
		for i := 0; i+len(term) <= len(lower); i++ {
			match := true
			for k := range term {
				if lower[i+k] != term[k] {
					match = false
					break
				}
			}
			if match {
				spans = append(spans, span{start: i, end: i + len(term)})
			}
		}
	}
	if len(spans) == 0 {
		clipped := clipPlain(text, maxRunes)
		return html.EscapeString(clipped), clipped
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	// Drop overlaps.
	merged := make([]span, 0, len(spans))
	for _, sp := range spans {
		if len(merged) > 0 && sp.start <= merged[len(merged)-1].end {
			if sp.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = sp.end
			}
			continue
		}
		merged = append(merged, sp)
	}

	center := merged[0].start
	start := center - 30
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
		if start = end - maxRunes; start < 0 {
			start = 0
		}
	}
	// Ensure the first match is inside the window.
	if merged[0].end > end {
		end = merged[0].end
		if end > len(runes) {
			end = len(runes)
		}
		start = end - maxRunes
		if start < 0 {
			start = 0
		}
	}

	prefixEllipsis := start > 0
	suffixEllipsis := end < len(runes)
	var hb, pb strings.Builder
	if prefixEllipsis {
		hb.WriteString("…")
		pb.WriteString("…")
	}
	cursor := start
	for _, sp := range merged {
		if sp.end <= start || sp.start >= end {
			continue
		}
		segStart := sp.start
		if segStart < start {
			segStart = start
		}
		segEnd := sp.end
		if segEnd > end {
			segEnd = end
		}
		if segStart > cursor {
			seg := string(runes[cursor:segStart])
			hb.WriteString(html.EscapeString(seg))
			pb.WriteString(seg)
		}
		seg := string(runes[segStart:segEnd])
		hb.WriteString("<mark>")
		hb.WriteString(html.EscapeString(seg))
		hb.WriteString("</mark>")
		pb.WriteString(seg)
		cursor = segEnd
	}
	if cursor < end {
		seg := string(runes[cursor:end])
		hb.WriteString(html.EscapeString(seg))
		pb.WriteString(seg)
	}
	if suffixEllipsis {
		hb.WriteString("…")
		pb.WriteString("…")
	}
	return hb.String(), pb.String()
}
