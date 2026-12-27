package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/guta/internal/vault"
)

// UpdateTextRequest is the Markdown text-level revision request used by MCP
// and AI tooling.
type UpdateTextRequest struct {
	DocID   string `json:"doc_id"`
	BaseRev int64  `json:"base_rev"`
	Text    string `json:"text"`
	Mode    string `json:"mode,omitempty"`
}

// UpdateTextResult reports the outcome of a propose/apply Markdown update.
type UpdateTextResult struct {
	Mode        string         `json:"mode"`
	DocID       string         `json:"doc_id"`
	BaseRev     int64          `json:"base_rev"`
	Proposal    *Proposal      `json:"proposal,omitempty"`
	Rev         int64          `json:"rev,omitempty"`
	ContentHash string         `json:"content_hash,omitempty"`
	Node        *vault.Node    `json:"-"`
}

// UpdateMarkdownText applies or proposes a raw text update for a markdown node
// with optimistic base_rev locking. Default mode is propose.
func (a *App) UpdateMarkdownText(ctx context.Context, req UpdateTextRequest) (UpdateTextResult, error) {
	mode, err := normalizeMode(req.Mode, PatchModePropose)
	if err != nil {
		return UpdateTextResult{}, err
	}
	v, activeNode, err := a.requireActiveDocument(ctx, req.DocID)
	if err != nil {
		return UpdateTextResult{}, err
	}
	if activeNode.EffectiveDocType() != vault.DocTypeMarkdown {
		return UpdateTextResult{}, vault.NewCapabilityUnsupportedError(activeNode.EffectiveDocType(), "text_update")
	}
	if req.BaseRev <= 0 {
		return UpdateTextResult{}, fmt.Errorf("app: base_rev must be a positive integer")
	}

	a.propMu.Lock()
	out, notify, err := func() (UpdateTextResult, bool, error) {
		node, err := v.GetNode(ctx, strings.TrimSpace(req.DocID))
		if err != nil {
			return UpdateTextResult{}, false, err
		}
		if node.IsDeleted() {
			return UpdateTextResult{}, false, vault.ErrNodeDeleted
		}
		if node.EffectiveDocType() != vault.DocTypeMarkdown {
			return UpdateTextResult{}, false, vault.NewCapabilityUnsupportedError(node.EffectiveDocType(), "text_update")
		}
		if node.Rev != req.BaseRev {
			return UpdateTextResult{}, false, &StaleRevisionError{DocID: node.ID, BaseRev: req.BaseRev, CurrentRev: node.Rev}
		}
		res := UpdateTextResult{
			Mode:        mode,
			DocID:       node.ID,
			BaseRev:     req.BaseRev,
			Rev:         node.Rev,
			ContentHash: node.ContentHash,
		}
		if mode == PatchModePropose {
			id, err := newProposalID(v)
			if err != nil {
				return UpdateTextResult{}, false, err
			}
			prop := &Proposal{
				ID:         id,
				Kind:       ProposalKindText,
				DocID:      node.ID,
				DocTitle:   node.Title,
				BaseRev:    node.Rev,
				CreatedAt:  v.Now(),
				Status:     ProposalStatusPending,
				TargetText: req.Text,
				Summary:    fmt.Sprintf("text update for %q", node.Title),
			}
			if err := writeProposalFile(v, prop); err != nil {
				return UpdateTextResult{}, false, err
			}
			res.Proposal = prop
			return res, true, nil
		}
		updated, uerr := v.UpdateMarkdownTextIfRev(ctx, node.ID, req.BaseRev, req.Text)
		if uerr != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(uerr, &conflict) {
				return UpdateTextResult{}, false, &StaleRevisionError{DocID: node.ID, BaseRev: req.BaseRev, CurrentRev: conflict.ActualRev}
			}
			return UpdateTextResult{}, false, uerr
		}
		res.Node = updated
		res.Rev = updated.Rev
		res.ContentHash = updated.ContentHash
		return res, false, nil
	}()
	a.propMu.Unlock()
	if err != nil {
		return UpdateTextResult{}, err
	}
	if notify {
		a.notifyProposalChanged()
	}
	return out, nil
}
