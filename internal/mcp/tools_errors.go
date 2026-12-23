package mcp

import (
	"context"
	"errors"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
)

// --- result helpers ---

func (ct *coreTools) nodeMetadata(ctx context.Context, n *vault.Node) map[string]any {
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
	objectReady := true
	if ct != nil && ct.app != nil {
		objectReady = ct.app.NodeObjectReady(n)
	} else if n.Payload != nil {
		objectReady = false
	}
	out := map[string]any{
		"id":               n.ID,
		"kind":             string(n.Kind),
		"doc_type":         string(n.EffectiveDocType()),
		"mime_type":        vault.NodeMimeType(n),
		"byte_size":        vault.NodeByteSize(n),
		"object_ready":     objectReady,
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
	if n.Payload != nil {
		out["payload"] = n.Payload
	}
	if len(n.Sidecars) > 0 {
		out["sidecars"] = n.Sidecars
	}
	if len(n.Meta) > 0 {
		out["meta"] = n.Meta
	}
	if ct != nil && ct.app != nil && vault.IsPDFNode(n) {
		if meta, err := ct.app.DocumentExtractionMeta(ctx, n.ID); err == nil {
			out["no_text_layer"] = meta.NoTextLayer
			if meta.PageCount > 0 {
				out["page_count"] = meta.PageCount
			}
		}
	}
	return out
}

func (ct *coreTools) nodeToolResult(ctx context.Context, n *vault.Node) map[string]any {
	out := ct.nodeMetadata(ctx, n)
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
	if p.TargetText != "" {
		out["target_text"] = p.TargetText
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
			issues = []vault.ValidationIssue{}
		}
		return NewToolErrorWithDetails("invalid_document", verr.Error(), map[string]any{"issues": issues}, err)
	}
	var capErr *vault.CapabilityUnsupportedError
	if errors.As(err, &capErr) {
		return NewToolErrorWithDetails("capability_unsupported", capErr.Error(), map[string]any{
			"doc_type":   string(capErr.DocType),
			"capability": capErr.Capability,
		}, err)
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
	case errors.Is(err, app.ErrInvalidDrawingFile):
		return NewToolErrorWithDetails("invalid_drawing", err.Error(), nil, err)
	case errors.Is(err, app.ErrUnsupportedConversion), errors.Is(err, app.ErrExternalEditUnsupported):
		return NewToolErrorWithDetails("capability_unsupported", err.Error(), nil, err)
	case errors.Is(err, app.ErrExternalEditSessionNotFound):
		return NewToolErrorWithDetails("external_edit_session_not_found", err.Error(), nil, err)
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
	case errors.Is(err, vault.ErrCapabilityUnsupported):
		return NewToolErrorWithDetails("capability_unsupported", err.Error(), nil, err)
	case errors.Is(err, vault.ErrObjectNotReady):
		return NewToolErrorWithDetails("object_not_ready", err.Error(), nil, err)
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
