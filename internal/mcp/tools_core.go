package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
)

// Core tool names.
const (
	ToolVaultListTree   = "vault_list_tree"
	ToolVaultSearch     = "vault_search"
	ToolDocGetLinks     = "doc_get_links"
	ToolDocRead         = "doc_read"
	ToolDocCreate       = "doc_create"
	ToolDocUpdateMeta   = "doc_update_meta"
	ToolDocPatchBlocks  = "doc_patch_blocks"
	ToolProposalList    = "proposal_list"
	ToolProposalResolve = "proposal_resolve"
	ToolSyncStatus      = "sync_status"
	ToolSyncTrigger     = "sync_trigger"
	ToolUIOpenDoc       = "ui_open_doc"
	ToolUIOpenDiff      = "ui_open_diff"
)

// UIDriver is the desktop shell port used by UI-related tools. A headless
// runtime (ticket 09) passes nil and ui_open_* return a clear ui_unavailable
// error. The desktop ShellState satisfies this interface structurally.
type UIDriver interface {
	PrepareDocumentApply(ctx context.Context, docID string) error
	ApplyDocument(ctx context.Context, node *vault.Node) (bool, error)
	OpenDocument(ctx context.Context, docID, blockID string) (map[string]any, error)
	OpenDiff(ctx context.Context, proposalID string) (map[string]any, error)
}

// WorkspaceRefresher is an optional capability implemented by the desktop
// shell so non-UI tools can refresh native tree/proposal signals without
// stealing editor focus or opening tabs.
type WorkspaceRefresher interface {
	RefreshWorkspace(ctx context.Context)
}

type coreTools struct {
	app *app.App
	ui  UIDriver
}

// RegisterCoreTools registers the complete ticket-08 core tool set.
func RegisterCoreTools(reg *Registry, a *app.App, ui UIDriver) error {
	if reg == nil {
		return errors.New("mcp: nil registry")
	}
	if a == nil {
		return errors.New("mcp: core tools require an app")
	}
	ct := &coreTools{app: a, ui: ui}
	tools := []struct {
		def ToolDefinition
		fn  ToolHandler
	}{
		{toolVaultListTreeDef(), ct.vaultListTree},
		{toolVaultSearchDef(), ct.vaultSearch},
		{toolDocGetLinksDef(), ct.docGetLinks},
		{toolDocReadDef(), ct.docRead},
		{toolDocCreateDef(), ct.docCreate},
		{toolDocUpdateMetaDef(), ct.docUpdateMeta},
		{toolDocPatchBlocksDef(), ct.docPatchBlocks},
		{toolDocImportDef(), ct.docImport},
		{toolDocExportDef(), ct.docExport},
		{toolProposalListDef(), ct.proposalList},
		{toolProposalResolveDef(), ct.proposalResolve},
		{toolSyncStatusDef(), ct.syncStatus},
		{toolSyncTriggerDef(), ct.syncTrigger},
		{toolUIOpenDocDef(), ct.uiOpenDoc},
		{toolUIOpenDiffDef(), ct.uiOpenDiff},
	}
	for _, t := range tools {
		if err := reg.Register(t.def, t.fn); err != nil {
			return err
		}
	}
	return nil
}

// --- argument helpers ---

func invalidArgs(msg string) error {
	return NewToolError("invalid_arguments", msg)
}

func requiredString(args map[string]any, key string) (string, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return "", invalidArgs(fmt.Sprintf("%s is required", key))
	}
	s, ok := value.(string)
	if !ok {
		return "", invalidArgs(fmt.Sprintf("%s must be a string", key))
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", invalidArgs(fmt.Sprintf("%s must not be empty", key))
	}
	return s, nil
}

func optionalString(args map[string]any, key string) (string, bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return "", false, nil
	}
	s, ok := value.(string)
	if !ok {
		return "", true, invalidArgs(fmt.Sprintf("%s must be a string", key))
	}
	return s, true, nil
}

func optionalBool(args map[string]any, key string, def bool) (bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return def, nil
	}
	b, ok := value.(bool)
	if !ok {
		return false, invalidArgs(fmt.Sprintf("%s must be a boolean", key))
	}
	return b, nil
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

func optionalInt64(args map[string]any, key string) (int64, bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return 0, false, nil
	}
	n, ok := toInt64(value)
	if !ok {
		return 0, true, invalidArgs(fmt.Sprintf("%s must be an integer", key))
	}
	return n, true, nil
}

func requiredInt64(args map[string]any, key string) (int64, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return 0, invalidArgs(fmt.Sprintf("%s is required", key))
	}
	n, ok := toInt64(value)
	if !ok {
		return 0, invalidArgs(fmt.Sprintf("%s must be an integer", key))
	}
	return n, nil
}

func optionalStringSlice(args map[string]any, key string) ([]string, bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return nil, false, nil
	}
	switch typed := value.(type) {
	case []string:
		return append([]string{}, typed...), true, nil
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			s, ok := item.(string)
			if !ok {
				return nil, true, invalidArgs(fmt.Sprintf("%s must be an array of strings", key))
			}
			out = append(out, s)
		}
		return out, true, nil
	default:
		return nil, true, invalidArgs(fmt.Sprintf("%s must be an array of strings", key))
	}
}

func parseParentID(args map[string]any) (bool, *string, error) {
	value, ok := args["parent_id"]
	if !ok {
		return false, nil, nil
	}
	if value == nil {
		return true, nil, nil
	}
	s, ok := value.(string)
	if !ok {
		return true, nil, invalidArgs("parent_id must be a string or null")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return true, nil, nil
	}
	return true, &s, nil
}

// --- result helpers ---

func nodeMetadata(n *vault.Node) map[string]any {
	if n == nil {
		return nil
	}
	var parent any
	if n.ParentID != nil {
		parent = *n.ParentID
	}
	var deletedAt any
	if n.DeletedAt != nil {
		deletedAt = n.DeletedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	}
	var deletedBatchID any
	if n.DeletedBatchID != nil {
		deletedBatchID = *n.DeletedBatchID
	}
	tags := append([]string{}, n.Tags...)
	if tags == nil {
		tags = []string{}
	}
	return map[string]any{
		"id":               n.ID,
		"kind":             string(n.Kind),
		"title":            n.Title,
		"parent_id":        parent,
		"sort_order":       n.SortOrder,
		"tags":             tags,
		"rev":              n.Rev,
		"content_hash":     n.ContentHash,
		"created_at":       n.CreatedAt,
		"updated_at":       n.UpdatedAt,
		"deleted":          n.IsDeleted(),
		"deleted_at":       deletedAt,
		"deleted_batch_id": deletedBatchID,
	}
}

func nodeToolResult(n *vault.Node) map[string]any {
	out := nodeMetadata(n)
	if out == nil {
		return map[string]any{}
	}
	out["doc_id"] = n.ID
	return out
}

func proposalSummary(p *app.Proposal) map[string]any {
	if p == nil {
		return nil
	}
	out := map[string]any{
		"id":         p.ID,
		"kind":       p.Kind,
		"doc_id":     p.DocID,
		"doc_title":  p.DocTitle,
		"base_rev":   p.BaseRev,
		"created_at": p.CreatedAt,
		"status":     p.Status,
		"stale":      p.Stale,
		"summary":    p.Summary,
	}
	if p.CurrentRev > 0 {
		out["current_rev"] = p.CurrentRev
	}
	if len(p.Ops) > 0 {
		out["ops"] = p.Ops
	}
	if len(p.TargetMeta) > 0 {
		out["target_meta"] = p.TargetMeta
	}
	if len(p.AffectedBlockIDs) > 0 {
		out["affected_block_ids"] = p.AffectedBlockIDs
	}
	if len(p.Warnings) > 0 {
		out["warnings"] = p.Warnings
	}
	return out
}

func patchErrorDetails(pe *kdoc.PatchError) map[string]any {
	if pe == nil {
		return map[string]any{}
	}
	issues := pe.Issues
	if issues == nil {
		issues = []kdoc.Issue{}
	}
	out := map[string]any{
		"error_type":           "patch_error",
		"op_index":             pe.OpIndex,
		"op":                   pe.Op,
		"code":                 string(pe.Code),
		"target_block_id":      pe.TargetBlockID,
		"enclosing_block_id":   pe.EnclosingBlockID,
		"enclosing_block_type": pe.EnclosingBlockType,
		"path":                 pe.Path,
		"message":              pe.Error(),
		"issues":               issues,
	}
	if pe.EnclosingBlockID != "" {
		out["self_heal"] = map[string]any{
			"strategy":             "replace_enclosing_block",
			"enclosing_block_id":   pe.EnclosingBlockID,
			"enclosing_block_type": pe.EnclosingBlockType,
			"hint":                 "target the enclosing replaceable container block instead of the protected structural shell node",
		}
	}
	return out
}

func mapAppError(err error) error {
	if err == nil {
		return nil
	}
	var te *ToolError
	if errors.As(err, &te) {
		return te
	}
	var pe *kdoc.PatchError
	if errors.As(err, &pe) {
		details := patchErrorDetails(pe)
		code := string(pe.Code)
		if code == "" {
			code = "patch_error"
		}
		return &ToolError{Code: code, Message: pe.Error(), Details: details, Cause: err}
	}
	var stale *app.StaleRevisionError
	if errors.As(err, &stale) {
		return NewToolErrorWithDetails("stale_base_rev", stale.Error(), map[string]any{
			"doc_id":      stale.DocID,
			"base_rev":    stale.BaseRev,
			"current_rev": stale.CurrentRev,
		}, err)
	}
	var conflict *vault.RevisionConflictError
	if errors.As(err, &conflict) {
		return NewToolErrorWithDetails("stale_base_rev", conflict.Error(), map[string]any{
			"doc_id":       conflict.NodeID,
			"expected_rev": conflict.ExpectedRev,
			"current_rev":  conflict.ActualRev,
		}, err)
	}
	var verr *vault.ValidationError
	if errors.As(err, &verr) {
		issues := verr.Issues
		if issues == nil {
			issues = []kdoc.Issue{}
		}
		return NewToolErrorWithDetails("invalid_document", verr.Error(), map[string]any{"issues": issues}, err)
	}
	var typstErr *export.TypstUnavailableError
	if errors.As(err, &typstErr) {
		return NewToolErrorWithDetails("typst_unavailable", typstErr.Error(), map[string]any{
			"guidance":         typstErr.Status.Guidance,
			"download_url":     typstErr.Status.DownloadURL,
			"install_command":  typstErr.Status.InstallCommand,
			"manual_path_hint": typstErr.Status.ManualPathHint,
			"typst_status":     typstErr.Status,
		}, err)
	}
	switch {
	case errors.Is(err, app.ErrNoActiveVault):
		return NewToolErrorWithDetails("no_active_vault", err.Error(), nil, err)
	case errors.Is(err, app.ErrImportFileRequired), errors.Is(err, app.ErrExportOutPathRequired):
		return NewToolErrorWithDetails("invalid_arguments", err.Error(), nil, err)
	case errors.Is(err, app.ErrUnsupportedImportFormat):
		return NewToolErrorWithDetails("unsupported_import_format", err.Error(), nil, err)
	case errors.Is(err, app.ErrUnsupportedExportFormat):
		return NewToolErrorWithDetails("unsupported_export_format", err.Error(), nil, err)
	case errors.Is(err, app.ErrInvalidExportRequest):
		return NewToolErrorWithDetails("invalid_arguments", err.Error(), nil, err)
	case errors.Is(err, export.ErrTypstUnavailable):
		return NewToolErrorWithDetails("typst_unavailable", err.Error(), nil, err)
	case errors.Is(err, app.ErrProposalNotFound):
		return NewToolErrorWithDetails("proposal_not_found", err.Error(), nil, err)
	case errors.Is(err, app.ErrInvalidProposal):
		return NewToolErrorWithDetails("invalid_proposal", err.Error(), nil, err)
	case errors.Is(err, app.ErrInvalidMode), errors.Is(err, app.ErrInvalidAction):
		return NewToolErrorWithDetails("invalid_arguments", err.Error(), nil, err)
	case errors.Is(err, vault.ErrNotFound):
		return NewToolErrorWithDetails("not_found", err.Error(), nil, err)
	case errors.Is(err, vault.ErrNodeDeleted):
		return NewToolErrorWithDetails("node_deleted", err.Error(), nil, err)
	case errors.Is(err, vault.ErrNotDocument):
		return NewToolErrorWithDetails("not_a_document", err.Error(), nil, err)
	case errors.Is(err, vault.ErrInvalidKind):
		return NewToolErrorWithDetails("invalid_kind", err.Error(), nil, err)
	case errors.Is(err, vault.ErrInvalidTitle):
		return NewToolErrorWithDetails("invalid_title", err.Error(), nil, err)
	case errors.Is(err, vault.ErrInvalidDocument):
		return NewToolErrorWithDetails("invalid_document", err.Error(), nil, err)
	case errors.Is(err, vault.ErrInvalidID):
		return NewToolErrorWithDetails("invalid_id", err.Error(), nil, err)
	case errors.Is(err, vault.ErrParentNotFound):
		return NewToolErrorWithDetails("parent_not_found", err.Error(), nil, err)
	case errors.Is(err, vault.ErrParentDeleted):
		return NewToolErrorWithDetails("parent_deleted", err.Error(), nil, err)
	case errors.Is(err, vault.ErrCycle):
		return NewToolErrorWithDetails("cycle", err.Error(), nil, err)
	case errors.Is(err, websync.ErrNotConfigured):
		return NewToolErrorWithDetails("sync_not_configured", err.Error(), nil, err)
	default:
		return NewToolErrorWithDetails("tool_error", err.Error(), nil, err)
	}
}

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
		return cloneJSONMap(block), true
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
	out := cloneJSONMap(block)
	out["content"] = keptChildren
	return out, true
}

func cloneJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return in
	}
	return out
}

// --- doc_create ---

func (ct *coreTools) docCreate(ctx context.Context, args map[string]any) (any, error) {
	title, err := requiredString(args, "title")
	if err != nil {
		return nil, err
	}
	kindStr, _, err := optionalString(args, "kind")
	if err != nil {
		return nil, err
	}
	kindStr = strings.ToLower(strings.TrimSpace(kindStr))
	if kindStr == "" {
		kindStr = string(vault.NodeKindDocument)
	}
	var kind vault.NodeKind
	switch kindStr {
	case string(vault.NodeKindDocument):
		kind = vault.NodeKindDocument
	case string(vault.NodeKindFolder):
		kind = vault.NodeKindFolder
	default:
		return nil, invalidArgs("kind must be document or folder")
	}
	parentSet, parentID, err := parseParentID(args)
	if err != nil {
		return nil, err
	}
	_ = parentSet
	tags, _, err := optionalStringSlice(args, "tags")
	if err != nil {
		return nil, err
	}
	markdownSrc, hasMarkdown, err := optionalString(args, "markdown")
	if err != nil {
		return nil, err
	}
	var kdocArg map[string]any
	hasKdoc := false
	if raw, ok := args["kdoc"]; ok && raw != nil {
		hasKdoc = true
		switch typed := raw.(type) {
		case map[string]any:
			kdocArg = typed
		case string:
			if err := json.Unmarshal([]byte(typed), &kdocArg); err != nil {
				return nil, invalidArgs("kdoc string must contain a valid JSON object: " + err.Error())
			}
		default:
			return nil, invalidArgs("kdoc must be an object or JSON object string")
		}
		if kdocArg == nil {
			return nil, invalidArgs("kdoc must be a JSON object")
		}
	}
	if kind == vault.NodeKindFolder {
		if hasMarkdown || hasKdoc {
			return nil, invalidArgs("folder cannot have markdown or kdoc content")
		}
	}
	var body map[string]any
	if kind == vault.NodeKindDocument {
		switch {
		case hasMarkdown && hasKdoc:
			return nil, invalidArgs("provide either markdown or kdoc, not both")
		case hasMarkdown:
			if strings.TrimSpace(markdownSrc) == "" {
				body = vault.EmptyDocument()
				break
			}
			parsed, perr := markdown.Parse([]byte(markdownSrc), markdown.ParseOptions{FileName: title + ".md"})
			if perr != nil {
				return nil, mapAppError(fmt.Errorf("parse markdown: %w", perr))
			}
			body = parsed.Body
			if verr := vault.ValidateKDoc(body); verr != nil {
				return nil, mapAppError(verr)
			}
		case hasKdoc:
			normalized, nerr := vault.NormalizeKDoc(kdocArg)
			if nerr != nil {
				return nil, mapAppError(nerr)
			}
			if verr := vault.ValidateKDoc(normalized); verr != nil {
				return nil, mapAppError(verr)
			}
			body = normalized
		default:
			body = vault.EmptyDocument()
		}
	}
	node, err := ct.app.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     kind,
		Title:    title,
		ParentID: parentID,
		Tags:     tags,
		Kdoc:     body,
	})
	if err != nil {
		return nil, mapAppError(err)
	}
	if ref, ok := ct.ui.(WorkspaceRefresher); ok {
		ref.RefreshWorkspace(ctx)
	}
	return nodeToolResult(node), nil
}

// --- doc_update_meta ---

func (ct *coreTools) docUpdateMeta(ctx context.Context, args map[string]any) (any, error) {
	docID, err := requiredString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	mode, _, err := optionalString(args, "mode")
	if err != nil {
		return nil, err
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = app.PatchModeApply
	}
	if mode != app.PatchModeApply && mode != app.PatchModePropose {
		return nil, mapAppError(fmt.Errorf("%w: %q", app.ErrInvalidMode, mode))
	}
	var update vault.MetaUpdate
	if value, ok := args["title"]; ok {
		s, ok := value.(string)
		if !ok {
			return nil, invalidArgs("title must be a string")
		}
		update.Title = &s
	}
	if set, pid, perr := parseParentID(args); perr != nil {
		return nil, perr
	} else if set {
		update.ParentIDSet = true
		update.ParentID = pid
	}
	if n, set, nerr := optionalInt64(args, "sort_order"); nerr != nil {
		return nil, nerr
	} else if set {
		update.SortOrder = &n
	}
	if tags, set, terr := optionalStringSlice(args, "tags"); terr != nil {
		return nil, terr
	} else if set {
		update.Tags = &tags
	}
	if update.Empty() {
		return nil, invalidArgs("at least one of title, parent_id, sort_order, tags is required")
	}
	if mode == app.PatchModePropose {
		prop, err := ct.app.ProposeMetaUpdate(ctx, docID, update)
		if err != nil {
			return nil, mapAppError(err)
		}
		return map[string]any{
			"mode":     mode,
			"doc_id":   docID,
			"base_rev": prop.BaseRev,
			"proposal": proposalSummary(prop),
		}, nil
	}
	node, err := ct.app.UpdateNodeMeta(ctx, docID, update)
	if err != nil {
		return nil, mapAppError(err)
	}
	if ref, ok := ct.ui.(WorkspaceRefresher); ok {
		ref.RefreshWorkspace(ctx)
	}
	out := nodeToolResult(node)
	out["mode"] = mode
	out["applied"] = true
	return out, nil
}

// --- doc_patch_blocks ---

func (ct *coreTools) docPatchBlocks(ctx context.Context, args map[string]any) (any, error) {
	docID, err := requiredString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	baseRev, err := requiredInt64(args, "base_rev")
	if err != nil {
		return nil, err
	}
	if baseRev <= 0 {
		return nil, invalidArgs("base_rev must be a positive integer")
	}
	rawOps, ok := args["ops"]
	if !ok || rawOps == nil {
		return nil, invalidArgs("ops is required")
	}
	rawOpsJSON, err := json.Marshal(rawOps)
	if err != nil {
		return nil, invalidArgs("ops must be a JSON array")
	}
	var ops []kdoc.BlockPatchOp
	if err := json.Unmarshal(rawOpsJSON, &ops); err != nil {
		return nil, invalidArgs("ops must be an array of patch operations: " + err.Error())
	}
	if len(ops) == 0 {
		return nil, invalidArgs("ops must not be empty")
	}
	mode, _, err := optionalString(args, "mode")
	if err != nil {
		return nil, err
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = app.PatchModePropose
	}
	if mode != app.PatchModePropose && mode != app.PatchModeApply {
		return nil, mapAppError(fmt.Errorf("%w: %q", app.ErrInvalidMode, mode))
	}
	if mode == app.PatchModeApply && ct.ui != nil {
		if err := ct.ui.PrepareDocumentApply(ctx, docID); err != nil {
			return nil, NewToolErrorWithDetails("editor_prepare_failed", err.Error(), map[string]any{"doc_id": docID}, err)
		}
	}
	res, err := ct.app.PatchDocument(ctx, app.PatchDocumentRequest{
		DocID:   docID,
		BaseRev: baseRev,
		Ops:     ops,
		Mode:    mode,
	})
	if err != nil {
		return nil, mapAppError(err)
	}
	if mode == app.PatchModePropose {
		return map[string]any{
			"mode":               res.Mode,
			"doc_id":             res.DocID,
			"base_rev":           res.BaseRev,
			"rev":                res.Rev,
			"content_hash":       res.ContentHash,
			"affected_block_ids": res.AffectedBlockIDs,
			"warnings":           res.Warnings,
			"proposal":           proposalSummary(res.Proposal),
		}, nil
	}
	editorUpdated := false
	editorError := ""
	if ct.ui != nil && res.Node != nil {
		updated, uerr := ct.ui.ApplyDocument(ctx, res.Node)
		if uerr != nil {
			editorError = uerr.Error()
		} else {
			editorUpdated = updated
		}
	}
	out := map[string]any{
		"mode":               res.Mode,
		"applied":            true,
		"doc_id":             res.DocID,
		"base_rev":           res.BaseRev,
		"rev":                res.Rev,
		"content_hash":       res.ContentHash,
		"affected_block_ids": res.AffectedBlockIDs,
		"warnings":           res.Warnings,
		"editor_updated":     editorUpdated,
	}
	if editorError != "" {
		out["editor_error"] = editorError
	}
	return out, nil
}

// --- proposal_list / proposal_resolve ---

func (ct *coreTools) proposalList(ctx context.Context, args map[string]any) (any, error) {
	docID, _, err := optionalString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	props, err := ct.app.ListProposals(ctx)
	if err != nil {
		return nil, mapAppError(err)
	}
	out := make([]map[string]any, 0, len(props))
	for i := range props {
		if docID != "" && props[i].DocID != docID {
			continue
		}
		out = append(out, proposalSummary(&props[i]))
	}
	return map[string]any{"proposals": out, "total": len(out)}, nil
}

func (ct *coreTools) proposalResolve(ctx context.Context, args map[string]any) (any, error) {
	proposalID, err := requiredString(args, "proposal_id")
	if err != nil {
		return nil, err
	}
	action, err := requiredString(args, "action")
	if err != nil {
		return nil, err
	}
	req := app.ProposalResolveRequest{
		ProposalID: proposalID,
		Action:     action,
	}
	if raw, ok := args["merged_kdoc"]; ok && raw != nil {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, invalidArgs("merged_kdoc must be an object")
		}
		req.MergedKdoc = m
	}
	if raw, ok := args["expected_rev"]; ok && raw != nil {
		n, ok := toInt64(raw)
		if !ok {
			return nil, invalidArgs("expected_rev must be an integer")
		}
		req.ExpectedRev = &n
	}
	res, err := ct.app.ResolveProposal(ctx, req)
	if err != nil {
		return nil, mapAppError(err)
	}
	out := map[string]any{
		"proposal_id":    res.ProposalID,
		"action":         res.Action,
		"status":         res.Status,
		"stale":          res.Stale,
		"requires_merge": res.RequiresMerge,
		"merged":         res.Merged,
		"doc_id":         res.DocID,
		"base_rev":       res.BaseRev,
		"current_rev":    res.CurrentRev,
		"rev":            res.Rev,
		"content_hash":   res.ContentHash,
		"message":        res.Message,
	}
	if res.Proposal != nil {
		out["proposal"] = proposalSummary(res.Proposal)
	}
	if res.Status == "stale" && res.RequiresMerge && ct.ui != nil {
		diffInfo, derr := ct.ui.OpenDiff(ctx, proposalID)
		if derr != nil {
			out["diff_opened"] = false
			out["diff_error"] = derr.Error()
		} else {
			out["diff_opened"] = true
			if diffInfo != nil {
				out["diff"] = diffInfo
			}
		}
	}
	if res.Status == "accepted" && res.Node != nil && ct.ui != nil {
		updated, uerr := ct.ui.ApplyDocument(ctx, res.Node)
		if uerr != nil {
			out["editor_updated"] = false
			out["editor_error"] = uerr.Error()
		} else {
			out["editor_updated"] = updated
		}
	}
	if ref, ok := ct.ui.(WorkspaceRefresher); ok && res.Status != "stale" {
		ref.RefreshWorkspace(ctx)
	}
	return out, nil
}

// --- sync_status / sync_trigger ---

func (ct *coreTools) syncStatusPayload(ctx context.Context) (map[string]any, error) {
	status := ct.app.SyncStatus()
	conflicts, err := ct.app.ListConflicts(ctx)
	if err != nil && !errors.Is(err, websync.ErrNotConfigured) {
		if errors.Is(err, app.ErrNoActiveVault) {
			return nil, mapAppError(err)
		}
	}
	var pending []any
	for i := range conflicts {
		if !conflicts[i].Resolved {
			pending = append(pending, conflicts[i])
		}
	}
	if pending == nil {
		pending = []any{}
	}
	return map[string]any{
		"status":    status,
		"conflicts": pending,
	}, nil
}

func (ct *coreTools) syncStatus(ctx context.Context, args map[string]any) (any, error) {
	return ct.syncStatusPayload(ctx)
}

func (ct *coreTools) syncTrigger(ctx context.Context, args map[string]any) (any, error) {
	dryRun, err := optionalBool(args, "dry_run", false)
	if err != nil {
		return nil, err
	}
	if dryRun {
		payload, err := ct.syncStatusPayload(ctx)
		if err != nil {
			return nil, err
		}
		payload["dry_run"] = true
		payload["triggered"] = false
		return payload, nil
	}
	res, err := ct.app.SyncNow(ctx)
	if err != nil {
		te := mapAppError(err)
		if mapped, ok := te.(*ToolError); ok {
			if mapped.Details == nil {
				mapped.Details = map[string]any{}
			}
			mapped.Details["status"] = res.Status
			return nil, mapped
		}
		return nil, te
	}
	payload, perr := ct.syncStatusPayload(ctx)
	if perr != nil {
		payload = map[string]any{}
	}
	payload["dry_run"] = false
	payload["triggered"] = true
	payload["result"] = res
	payload["status"] = res.Status
	return payload, nil
}

// --- ui_open_doc / ui_open_diff ---

func uiUnavailable(tool string) error {
	return NewToolErrorWithDetails("ui_unavailable", fmt.Sprintf("%s requires a running Gota GUI; headless MCP mode cannot open UI views", tool), map[string]any{"tool": tool}, nil)
}

func (ct *coreTools) uiOpenDoc(ctx context.Context, args map[string]any) (any, error) {
	docID, err := requiredString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	blockID, _, err := optionalString(args, "block_id")
	if err != nil {
		return nil, err
	}
	if ct.ui == nil {
		return nil, uiUnavailable(ToolUIOpenDoc)
	}
	result, err := ct.ui.OpenDocument(ctx, docID, strings.TrimSpace(blockID))
	if err != nil {
		return nil, NewToolErrorWithDetails("ui_open_failed", err.Error(), map[string]any{"doc_id": docID}, err)
	}
	out := map[string]any{"ui_opened": true, "doc_id": docID}
	if strings.TrimSpace(blockID) != "" {
		out["block_id"] = strings.TrimSpace(blockID)
	}
	for k, v := range result {
		out[k] = v
	}
	return out, nil
}

func (ct *coreTools) uiOpenDiff(ctx context.Context, args map[string]any) (any, error) {
	proposalID, hasProposal, err := optionalString(args, "proposal_id")
	if err != nil {
		return nil, err
	}
	docID, hasDoc, err := optionalString(args, "doc_id")
	if err != nil {
		return nil, err
	}
	proposalID = strings.TrimSpace(proposalID)
	docID = strings.TrimSpace(docID)
	if !hasProposal && !hasDoc {
		return nil, invalidArgs("proposal_id or doc_id is required")
	}
	if proposalID == "" && docID != "" {
		props, lerr := ct.app.ListProposals(ctx)
		if lerr != nil {
			return nil, mapAppError(lerr)
		}
		var chosen *app.Proposal
		for i := range props {
			if props[i].DocID != docID {
				continue
			}
			if chosen == nil || props[i].CreatedAt.After(chosen.CreatedAt) ||
				(props[i].CreatedAt.Equal(chosen.CreatedAt) && props[i].ID > chosen.ID) {
				cp := props[i]
				chosen = &cp
			}
		}
		if chosen == nil {
			return nil, NewToolErrorWithDetails("proposal_not_found", fmt.Sprintf("no pending proposal for document %s", docID), map[string]any{"doc_id": docID}, nil)
		}
		proposalID = chosen.ID
	}
	if ct.ui == nil {
		return nil, uiUnavailable(ToolUIOpenDiff)
	}
	result, err := ct.ui.OpenDiff(ctx, proposalID)
	if err != nil {
		return nil, NewToolErrorWithDetails("ui_open_failed", err.Error(), map[string]any{"proposal_id": proposalID}, err)
	}
	out := map[string]any{"ui_opened": true, "proposal_id": proposalID}
	for k, v := range result {
		out[k] = v
	}
	return out, nil
}

// --- schemas ---

func objSchema(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func stringArrayProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func toolVaultListTreeDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolVaultListTree,
		Description: "List lightweight vault node metadata (id, kind, title, parent_id, tags, rev, deleted) without document bodies. Optionally filter by parent_id, tag, or include_deleted.",
		InputSchema: objSchema(map[string]any{
			"parent_id":       map[string]any{"type": []string{"string", "null"}, "description": "Parent node id; empty/null lists root nodes; omit to list all nodes."},
			"tag":             stringProp("Only return nodes with this tag."),
			"include_deleted": boolProp("Include soft-deleted trash nodes."),
		}),
	}
}

func toolVaultSearchDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolVaultSearch,
		Description: "Search the vault's block-level Chinese/English FTS5 index. Returns document hits with highlighted snippet and block_id/top_level_block_id for precise reads.",
		InputSchema: objSchema(map[string]any{
			"query": stringProp("Search query (Chinese or English)."),
			"tags":  stringArrayProp("Optional tag filters (all must match)."),
			"limit": intProp("Maximum result count (default 20, max 200)."),
		}, "query"),
	}
}

func toolDocGetLinksDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocGetLinks,
		Description: "Return indexed outlinks and backlinks for a document (from documentLink marks).",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Document node id."),
		}, "doc_id"),
	}
}

func toolDocReadDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocRead,
		Description: "Read a document with its current rev. Formats: markdown_annotated (default; includes <!-- id=<block_id> --> anchors and kdoc://doc/<id> links), outline (headings), or kdoc_json. Optional block_ids uses BlockIDFilter for partial reads.",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Document node id."),
			"format": map[string]any{
				"type":        "string",
				"enum":        []string{"markdown_annotated", "outline", "kdoc_json"},
				"description": "Output format (default markdown_annotated).",
			},
			"block_ids": stringArrayProp("Optional block id filter for partial reads."),
		}, "doc_id"),
	}
}

func toolDocCreateDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocCreate,
		Description: "Create a new document or folder directly without stealing UI focus. Provide markdown (parsed and KDoc-validated) or kdoc JSON; documents default to an empty KDoc document. Folders cannot have content.",
		InputSchema: objSchema(map[string]any{
			"title":     stringProp("Node title (non-empty)."),
			"kind":      map[string]any{"type": "string", "enum": []string{"document", "folder"}, "description": "Node kind (default document)."},
			"parent_id": map[string]any{"type": []string{"string", "null"}, "description": "Optional parent node id (null/empty for root)."},
			"markdown":  stringProp("Optional Markdown body to parse into KDoc V1."),
			"kdoc":      map[string]any{"type": "object", "description": "Optional KDoc V1 JSON object."},
			"tags":      stringArrayProp("Optional tags."),
		}, "title"),
	}
}

func toolDocUpdateMetaDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocUpdateMeta,
		Description: "Update document/folder metadata (title, parent_id, sort_order, tags). Default mode=apply; mode=propose stages a reviewable metadata proposal.",
		InputSchema: objSchema(map[string]any{
			"doc_id":     stringProp("Node id."),
			"title":      stringProp("New title."),
			"parent_id":  map[string]any{"type": []string{"string", "null"}, "description": "New parent id (null/empty moves to root)."},
			"sort_order": intProp("New sort order."),
			"tags":       stringArrayProp("Replacement tags list."),
			"mode":       map[string]any{"type": "string", "enum": []string{"apply", "propose"}, "description": "apply (default) or propose."},
		}, "doc_id"),
	}
}

func toolDocPatchBlocksDef() ToolDefinition {
	opsSchema := map[string]any{
		"type":        "array",
		"description": "Atomic block operations applied sequentially via kdoc.ApplyBlockOps.",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"op": map[string]any{
					"type": "string",
					"enum": []string{"insert_after", "insert_before", "replace", "delete", "move"},
				},
				"target_block_id": stringProp("Target block id (empty with insert_after appends, empty with insert_before prepends)."),
				"after_block_id":  stringProp("For move: destination anchor block id (empty moves to start)."),
				"markdown":        stringProp("Markdown payload parsed into KDoc blocks."),
				"blocks":          map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			},
			"required": []string{"op"},
		},
	}
	return ToolDefinition{
		Name:        ToolDocPatchBlocks,
		Description: "Atomically patch blocks (insert_after/insert_before/replace/delete/move) with optimistic base_rev locking. Default mode=propose persists a reviewable proposal; mode=apply persists directly and hot-updates the active editor with addToHistory so Cmd+Z undoes it. Protected structural shell errors return enclosing_block_id/type and self_heal hints.",
		InputSchema: objSchema(map[string]any{
			"doc_id":   stringProp("Document node id."),
			"base_rev": intProp("Expected current document rev for optimistic locking."),
			"ops":      opsSchema,
			"mode":     map[string]any{"type": "string", "enum": []string{"propose", "apply"}, "description": "propose (default) or apply."},
		}, "doc_id", "base_rev", "ops"),
	}
}

func toolProposalListDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolProposalList,
		Description: "List pending local-only proposals (patch or metadata) with base_rev and computed stale status.",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Optional document id filter."),
		}),
	}
}

func toolProposalResolveDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolProposalResolve,
		Description: "Accept or reject a proposal. A fresh accept writes the target document (rev bump, hash/index update) and clears the proposal. Accepting a stale proposal never overwrites: it returns status=stale, requires_merge=true and opens the kdoc-diff merge view when the GUI is available.",
		InputSchema: objSchema(map[string]any{
			"proposal_id":  stringProp("Proposal id."),
			"action":       map[string]any{"type": "string", "enum": []string{"accept", "reject"}},
			"merged_kdoc":  map[string]any{"type": "object", "description": "Optional manually merged KDoc V1 (validated before persist)."},
			"expected_rev": intProp("Optional expected current rev guard when applying merged_kdoc."),
		}, "proposal_id", "action"),
	}
}

func toolSyncStatusDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolSyncStatus,
		Description: "Return current WebDAV sync status and unresolved conflict records.",
		InputSchema: objSchema(map[string]any{}),
	}
}

func toolSyncTriggerDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolSyncTrigger,
		Description: "Trigger one immediate WebDAV pull+push sync cycle (or dry_run=true to inspect pending status without syncing).",
		InputSchema: objSchema(map[string]any{
			"dry_run": boolProp("When true, only report status/conflicts without starting sync."),
		}),
	}
}

func toolUIOpenDocDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolUIOpenDoc,
		Description: "Open a document in the running Gota GUI (selects/activates its editor tab and optionally scrolls to block_id). Requires a running GUI; headless mode returns ui_unavailable.",
		InputSchema: objSchema(map[string]any{
			"doc_id":   stringProp("Document node id."),
			"block_id": stringProp("Optional block id to scroll/highlight."),
		}, "doc_id"),
	}
}

func toolUIOpenDiffDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolUIOpenDiff,
		Description: "Open the proposal review KdocDiffView (merge mode) in the running Gota GUI. If proposal_id is omitted, opens the latest pending proposal for doc_id. Stale proposals show latest local doc vs proposal target for manual block-level merge. Requires a running GUI; headless mode returns ui_unavailable.",
		InputSchema: objSchema(map[string]any{
			"doc_id":      stringProp("Document id (used to pick the latest pending proposal if proposal_id omitted)."),
			"proposal_id": stringProp("Proposal id to review."),
		}),
	}
}
