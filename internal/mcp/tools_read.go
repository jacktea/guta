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
		out = append(out, nodeMetadata(&nodes[i]))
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
	if format == "" || format == "annotated_markdown" {
		format = "markdown_annotated"
	}
	blockIDs, _, err := optionalStringSlice(args, "block_ids")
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
	var content any
	switch format {
	case "markdown_annotated":
		md, renderErr := markdown.RenderAnnotatedMarkdown(node.Kdoc, markdown.Options{BlockIDFilter: blockIDs})
		if renderErr != nil {
			return nil, mapAppError(fmt.Errorf("render markdown: %w", renderErr))
		}
		content = md
	case "outline":
		idx := kdoc.ExtractIndex(node.Kdoc)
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
			content = filterKDocBlocks(node.Kdoc, blockIDs)
		} else {
			content = node.Kdoc
		}
	default:
		return nil, invalidArgs("format must be markdown_annotated, outline, or kdoc_json")
	}
	return map[string]any{
		"doc_id":       node.ID,
		"title":        node.Title,
		"rev":          node.Rev,
		"content_hash": node.ContentHash,
		"format":       format,
		"content":      content,
	}, nil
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
