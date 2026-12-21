package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/websync"
)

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
