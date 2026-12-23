package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/jsonutil"
	"github.com/jacktea/gota/internal/vault"
)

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
	docTypeStr, _, err := optionalString(args, "doc_type")
	if err != nil {
		return nil, err
	}
	docTypeStr = strings.ToLower(strings.TrimSpace(docTypeStr))
	if docTypeStr == "" {
		docTypeStr = string(vault.DocTypeKDoc)
	}
	if docTypeStr != string(vault.DocTypeKDoc) && docTypeStr != string(vault.DocTypeMarkdown) {
		return nil, invalidArgs("doc_type must be kdoc or markdown")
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
		if hasMarkdown || hasKdoc || (docTypeStr != string(vault.DocTypeKDoc) && docTypeStr != "") {
			if docTypeStr != string(vault.DocTypeKDoc) {
				return nil, invalidArgs("folder cannot have doc_type")
			}
			return nil, invalidArgs("folder cannot have markdown or kdoc content")
		}
	}
	if kind == vault.NodeKindDocument && docTypeStr == string(vault.DocTypeMarkdown) {
		if hasKdoc {
			return nil, invalidArgs("kdoc is only valid when doc_type is kdoc")
		}
		if !hasMarkdown {
			markdownSrc = ""
		}
		node, cerr := ct.app.CreateMarkdownDocument(ctx, parentID, title, "", []byte(markdownSrc), tags)
		if cerr != nil {
			return nil, mapAppError(cerr)
		}
		if ref, ok := ct.ui.(WorkspaceRefresher); ok {
			ref.RefreshWorkspace(ctx)
		}
		return ct.nodeToolResult(ctx, node), nil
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
	var node *vault.Node
	if kind == vault.NodeKindFolder {
		node, err = ct.app.CreateNode(ctx, vault.CreateNodeInput{
			Kind:     vault.NodeKindFolder,
			Title:    title,
			ParentID: parentID,
			Tags:     tags,
		})
	} else {
		node, err = ct.app.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
			Title:    title,
			ParentID: parentID,
			Tags:     tags,
			Kdoc:     body,
		})
	}
	if err != nil {
		return nil, mapAppError(err)
	}
	if ref, ok := ct.ui.(WorkspaceRefresher); ok {
		ref.RefreshWorkspace(ctx)
	}
	return ct.nodeToolResult(ctx, node), nil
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
	out := ct.nodeToolResult(ctx, node)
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
	if node.EffectiveDocType() != vault.DocTypeKDoc {
		return nil, mapAppError(vault.NewCapabilityUnsupportedError(node.EffectiveDocType(), "block_patch"))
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

// --- doc_update_text ---

func (ct *coreTools) docUpdateText(ctx context.Context, args map[string]any) (any, error) {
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
	text, err := requiredStringAllowEmpty(args, "text")
	if err != nil {
		return nil, err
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
	res, err := ct.app.UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID:   docID,
		BaseRev: baseRev,
		Text:    text,
		Mode:    mode,
	})
	if err != nil {
		return nil, mapAppError(err)
	}
	if mode == app.PatchModePropose {
		if ref, ok := ct.ui.(WorkspaceRefresher); ok {
			ref.RefreshWorkspace(ctx)
		}
		return map[string]any{
			"mode":         res.Mode,
			"doc_id":       res.DocID,
			"base_rev":     res.BaseRev,
			"rev":          res.Rev,
			"content_hash": res.ContentHash,
			"proposal":     proposalSummary(res.Proposal),
		}, nil
	}
	out := ct.nodeToolResult(ctx, res.Node)
	out["mode"] = res.Mode
	out["applied"] = true
	out["base_rev"] = res.BaseRev
	out["rev"] = res.Rev
	out["content_hash"] = res.ContentHash
	if ref, ok := ct.ui.(WorkspaceRefresher); ok {
		ref.RefreshWorkspace(ctx)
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
	if raw, ok := args["merged_text"]; ok && raw != nil {
		s, ok := raw.(string)
		if !ok {
			return nil, invalidArgs("merged_text must be a string")
		}
		req.MergedText = &s
	}
	if raw, ok := args["expected_rev"]; ok && raw != nil {
		n, ok := jsonutil.ToInt64(raw)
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
