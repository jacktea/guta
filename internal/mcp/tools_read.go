package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/gota/internal/jsonutil"
	"github.com/jacktea/gota/internal/vault"
)

// --- vault_list_tree ---

func (ct *coreTools) vaultListTree(ctx context.Context, args map[string]any) (any, error) {
	filter := vault.ListFilter{}
	tag, _, err := optionalString(args, "tag")
	if err != nil {
		return nil, err
	}
	filter.Tag = strings.TrimSpace(tag)
	includeDeleted, err := optionalBool(args, "include_deleted", false)
	if err != nil {
		return nil, err
	}
	filter.IncludeDeleted = includeDeleted
	parentSet, parentID, err := parseParentID(args)
	if err != nil {
		return nil, err
	}
	if parentSet {
		if parentID == nil {
			filter.RootOnly = true
		} else {
			filter.ParentID = parentID
		}
	}
	nodes, err := ct.app.ListNodes(ctx, filter)
	if err != nil {
		return nil, mapAppError(err)
	}
	out := make([]map[string]any, 0, len(nodes))
	for i := range nodes {
		meta := ct.nodeMetadata(ctx, &nodes[i])
		anchors := []string{}
		if nodes[i].Kind == vault.NodeKindDocument {
			if list, aerr := ct.app.DocumentAnchors(ctx, nodes[i].ID); aerr == nil {
				anchors = list
			}
		}
		meta["anchors"] = anchors
		out = append(out, meta)
	}
	return map[string]any{"nodes": out, "total": len(out)}, nil
}

// --- vault_search ---

func (ct *coreTools) vaultSearch(ctx context.Context, args map[string]any) (any, error) {
	query := ""
	if v, ok := args["query"]; ok && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, invalidArgs("query must be a string")
		}
		query = s
	} else {
		return nil, invalidArgs("query is required")
	}
	tags, _, err := optionalStringSlice(args, "tags")
	if err != nil {
		return nil, err
	}
	limit := int64(0)
	if l, set, err := optionalInt64(args, "limit"); err != nil {
		return nil, err
	} else if set {
		if l <= 0 {
			return nil, invalidArgs("limit must be positive")
		}
		limit = l
	}
	resp, err := ct.app.Search(ctx, vault.SearchRequest{Query: query, Tags: tags, Limit: int(limit)})
	if err != nil {
		return nil, mapAppError(err)
	}
	return resp, nil
}

// --- doc_get_links ---

func (ct *coreTools) docGetLinks(ctx context.Context, args map[string]any) (any, error) {
	docID, err := requiredString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	links, err := ct.app.GetDocumentLinks(ctx, docID)
	if err != nil {
		return nil, mapAppError(err)
	}
	return links, nil
}

// --- doc_read ---

func (ct *coreTools) docRead(ctx context.Context, args map[string]any) (any, error) {
	docID, err := requiredString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	format, _, err := optionalString(args, "format")
	if err != nil {
		return nil, err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	blockIDs, _, err := optionalStringSlice(args, "block_ids")
	if err != nil {
		return nil, err
	}
	includeViewSchema, err := optionalBool(args, "include_view_schema", false)
	if err != nil {
		return nil, err
	}
	pageRange, err := optionalPageRange(args)
	if err != nil {
		return nil, err
	}
	node, err := ct.app.GetNode(ctx, docID)
	if err != nil {
		return nil, mapAppError(err)
	}
	if node.IsDeleted() {
		return nil, mapAppError(vault.ErrNodeDeleted)
	}
	if node.Kind != vault.NodeKindDocument {
		return nil, mapAppError(vault.ErrNotDocument)
	}
	docType := node.EffectiveDocType()
	base := func(effectiveFormat string, content any) map[string]any {
		out := map[string]any{
			"doc_id":       node.ID,
			"title":        node.Title,
			"rev":          node.Rev,
			"content_hash": node.ContentHash,
			"doc_type":     string(docType),
			"mime_type":    vault.NodeMimeType(node),
			"byte_size":    vault.NodeByteSize(node),
			"object_ready": ct.app.NodeObjectReady(node),
			"format":       effectiveFormat,
			"content":      content,
		}
		if node.Payload != nil {
			out["payload"] = node.Payload
		}
		if len(node.Sidecars) > 0 {
			out["sidecars"] = node.Sidecars
		}
		if len(node.Meta) > 0 {
			out["meta"] = node.Meta
		}
		return out
	}

	switch docType {
	case vault.DocTypeKDoc:
		if format == "" || format == "annotated_markdown" {
			format = "markdown_annotated"
		}
		kdocBody, rerr := ct.app.ReadNodeKDoc(node)
		if rerr != nil {
			return nil, mapAppError(rerr)
		}
		var content any
		switch format {
		case "markdown_annotated":
			md, renderErr := markdown.RenderAnnotatedMarkdown(kdocBody, markdown.Options{BlockIDFilter: blockIDs})
			if renderErr != nil {
				return nil, mapAppError(fmt.Errorf("render markdown: %w", renderErr))
			}
			content = md
		case "outline":
			idx := kdoc.ExtractIndex(kdocBody)
			headings := idx.Headings
			if headings == nil {
				headings = []kdoc.HeadingItem{}
			}
			if len(blockIDs) > 0 {
				set := map[string]bool{}
				for _, id := range blockIDs {
					if id = strings.TrimSpace(id); id != "" {
						set[id] = true
					}
				}
				filtered := make([]kdoc.HeadingItem, 0, len(headings))
				for _, h := range headings {
					if set[h.BlockID] {
						filtered = append(filtered, h)
					}
				}
				headings = filtered
			}
			content = headings
		case "kdoc_json":
			if len(blockIDs) > 0 {
				content = filterKDocBlocks(kdocBody, blockIDs)
			} else {
				content = kdocBody
			}
		default:
			return nil, invalidArgs("format must be markdown_annotated, outline, or kdoc_json")
		}
		return base(format, content), nil

	case vault.DocTypeMarkdown:
		effective := format
		if effective == "" || effective == "annotated_markdown" || effective == "raw" || effective == "text" || effective == "markdown_annotated" {
			effective = "markdown"
		}
		gotNode, raw, sections, rerr := ct.app.ReadMarkdownDocument(ctx, docID)
		if rerr != nil {
			return nil, mapAppError(rerr)
		}
		if gotNode != nil {
			node = gotNode
		}
		switch effective {
		case "outline":
			headings := make([]map[string]any, 0, len(sections))
			for _, sec := range sections {
				if sec.Level <= 0 || strings.TrimSpace(sec.Heading) == "" {
					continue
				}
				headings = append(headings, map[string]any{
					"block_id": sec.BlockID,
					"anchor":   sec.Anchor,
					"level":    sec.Level,
					"text":     sec.Heading,
				})
			}
			return base("outline", headings), nil
		case "sections", "section_slices":
			selected := filterMarkdownSections(sections, blockIDs)
			parts := make([]string, 0, len(selected))
			for _, sec := range selected {
				parts = append(parts, sec.Text)
			}
			out := base("sections", strings.Join(parts, "\n\n"))
			out["sections"] = selected
			return out, nil
		case "markdown":
			if len(blockIDs) > 0 {
				selected := filterMarkdownSections(sections, blockIDs)
				parts := make([]string, 0, len(selected))
				for _, sec := range selected {
					parts = append(parts, sec.Text)
				}
				out := base("sections", strings.Join(parts, "\n\n"))
				out["sections"] = selected
				return out, nil
			}
			out := base("markdown", raw)
			out["sections"] = sections
			return out, nil
		default:
			return nil, invalidArgs("format for markdown must be markdown, raw, text, sections, or outline")
		}

	case vault.DocTypeDrawing:
		effective := format
		if effective == "" || effective == "raw" {
			effective = "text"
		}
		switch effective {
		case "text", "plain_text", "drawing", "view_schema_json":
		default:
			return nil, invalidArgs("format for drawing must be text or view_schema_json")
		}
		wantSchema := includeViewSchema || effective == "view_schema_json"
		gotNode, text, schema, rerr := ct.app.ReadDrawingDocument(ctx, docID, wantSchema)
		if rerr != nil {
			return nil, mapAppError(rerr)
		}
		if gotNode != nil {
			node = gotNode
		}
		if len(blockIDs) > 0 {
			matched := false
			for _, id := range blockIDs {
				if strings.TrimSpace(id) == "drawing_text" {
					matched = true
				}
			}
			if !matched {
				text = ""
			}
		}
		out := base(effective, text)
		if wantSchema {
			out["view_schema_json"] = schema
		}
		return out, nil

	case vault.DocTypeFile:
		effective := format
		if effective == "" || effective == "plain_text" || effective == "markdown_annotated" || effective == "blocks" {
			effective = "text"
		}
		if effective != "text" {
			return nil, invalidArgs("format for file must be text")
		}
		gotNode, blocks, text, rerr := ct.app.ReadFileDocument(ctx, docID, blockIDs, pageRange)
		if rerr != nil {
			return nil, mapAppError(rerr)
		}
		if gotNode != nil {
			node = gotNode
		}
		out := base("text", text)
		out["blocks"] = blocks
		if vault.IsPDFNode(node) {
			if meta, merr := ct.app.DocumentExtractionMeta(ctx, docID); merr == nil {
				out["no_text_layer"] = meta.NoTextLayer
				if meta.PageCount > 0 {
					out["page_count"] = meta.PageCount
				}
				if meta.NoTextLayer {
					out["notice"] = vault.PDFNoTextLayerNotice
				}
			}
		}
		return out, nil
	default:
		return nil, mapAppError(fmt.Errorf("%w: %q", vault.ErrInvalidDocType, docType))
	}
}

func filterMarkdownSections(sections []vault.MarkdownSection, blockIDs []string) []vault.MarkdownSection {
	if len(blockIDs) == 0 {
		return append([]vault.MarkdownSection(nil), sections...)
	}
	set := map[string]bool{}
	for _, id := range blockIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			set[trimmed] = true
		}
	}
	out := make([]vault.MarkdownSection, 0, len(sections))
	for _, sec := range sections {
		if set[sec.BlockID] || set[sec.Anchor] {
			out = append(out, sec)
		}
	}
	return out
}

func filterKDocBlocks(doc map[string]any, ids []string) map[string]any {
	set := map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return doc
	}
	out := map[string]any{}
	for k, v := range doc {
		if k == "content" {
			continue
		}
		out[k] = v
	}
	content, _ := doc["content"].([]any)
	filtered := make([]any, 0, len(content))
	for _, raw := range content {
		block, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if kept, ok := filterBlockMap(block, set); ok {
			filtered = append(filtered, kept)
		}
	}
	out["content"] = filtered
	return out
}

func filterBlockMap(block map[string]any, set map[string]bool) (map[string]any, bool) {
	if block == nil {
		return nil, false
	}
	if id, _ := block["id"].(string); id != "" && set[id] {
		return jsonutil.CloneMap(block), true
	}
	content, hasContent := block["content"].([]any)
	if !hasContent {
		return nil, false
	}
	keptChildren := make([]any, 0, len(content))
	for _, raw := range content {
		child, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		childType, _ := child["type"].(string)
		switch childType {
		case "text", "hardBreak", "mention", "inlineMath":
			continue
		}
		if c, ok := filterBlockMap(child, set); ok {
			keptChildren = append(keptChildren, c)
		}
	}
	if len(keptChildren) == 0 {
		return nil, false
	}
	out := jsonutil.CloneMap(block)
	out["content"] = keptChildren
	return out, true
}
