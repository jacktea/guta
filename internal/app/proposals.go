package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/gota/internal/jsonutil"
	"github.com/jacktea/gota/internal/vault"
)

const (
	// ProposalKindPatch is a block-level document patch proposal.
	ProposalKindPatch = "patch"
	// ProposalKindMeta is an outer-metadata update proposal.
	ProposalKindMeta = "meta"
	// ProposalKindText is a Markdown text-level update proposal.
	ProposalKindText = "text"

	// ProposalStatusPending is the on-disk pending status.
	ProposalStatusPending = "pending"

	// PatchModePropose stages a proposal without modifying the document.
	PatchModePropose = "propose"
	// PatchModeApply directly applies a validated patch to the document.
	PatchModeApply = "apply"
)

var (
	// ErrProposalNotFound indicates no pending proposal matches the ID.
	ErrProposalNotFound = errors.New("app: proposal not found")
	// ErrInvalidMode indicates an unsupported patch/meta mode.
	ErrInvalidMode = errors.New("app: invalid mode")
	// ErrInvalidAction indicates an unsupported proposal action.
	ErrInvalidAction = errors.New("app: invalid proposal action")
	// ErrInvalidProposal indicates a malformed proposal file.
	ErrInvalidProposal = errors.New("app: invalid proposal")
)

// StaleRevisionError reports a base_rev optimistic-lock mismatch.
type StaleRevisionError struct {
	DocID      string
	BaseRev    int64
	CurrentRev int64
}

func (e *StaleRevisionError) Error() string {
	if e == nil {
		return "app: stale base_rev"
	}
	return fmt.Sprintf("app: stale base_rev for %s (base_rev=%d, current_rev=%d)", e.DocID, e.BaseRev, e.CurrentRev)
}

// Proposal is a persisted local-only pending revision stored under
// .vault/proposals/<id>.json. Target holds the complete target KDoc for patch
// proposals so object GC conservatively retains any referenced attachments.
type Proposal struct {
	ID               string              `json:"id"`
	Kind             string              `json:"kind"`
	DocID            string              `json:"doc_id"`
	DocTitle         string              `json:"doc_title,omitempty"`
	BaseRev          int64               `json:"base_rev"`
	CreatedAt        time.Time           `json:"created_at"`
	Status           string              `json:"status"`
	Ops              []kdoc.BlockPatchOp `json:"ops,omitempty"`
	Target           map[string]any      `json:"target,omitempty"`
	TargetMeta       map[string]any      `json:"target_meta,omitempty"`
	TargetText       string              `json:"target_text,omitempty"`
	AffectedBlockIDs []string            `json:"affected_block_ids,omitempty"`
	Warnings         []string            `json:"warnings,omitempty"`
	Summary          string              `json:"summary,omitempty"`

	// Computed display fields (not persisted when zero).
	Stale      bool  `json:"stale,omitempty"`
	CurrentRev int64 `json:"current_rev,omitempty"`
}

// PatchDocumentRequest is the unified block-patch request used by MCP and AI.
type PatchDocumentRequest struct {
	DocID   string
	BaseRev int64
	Ops     []kdoc.BlockPatchOp
	Mode    string
}

// PatchDocumentResult reports the outcome of a propose/apply operation.
type PatchDocumentResult struct {
	Mode             string      `json:"mode"`
	DocID            string      `json:"doc_id"`
	BaseRev          int64       `json:"base_rev"`
	Proposal         *Proposal   `json:"proposal,omitempty"`
	Rev              int64       `json:"rev,omitempty"`
	ContentHash      string      `json:"content_hash,omitempty"`
	AffectedBlockIDs []string    `json:"affected_block_ids"`
	Warnings         []string    `json:"warnings,omitempty"`
	Node             *vault.Node `json:"-"`
}

// ProposalResolveRequest carries the proposal resolution action.
type ProposalResolveRequest struct {
	ProposalID  string         `json:"proposal_id"`
	Action      string         `json:"action"` // accept | reject
	MergedKdoc  map[string]any `json:"merged_kdoc,omitempty"`
	MergedText  *string        `json:"merged_text,omitempty"`
	ExpectedRev *int64         `json:"expected_rev,omitempty"`
}

// ProposalResolveResult is returned for accept/reject/stale outcomes.
type ProposalResolveResult struct {
	ProposalID    string      `json:"proposal_id"`
	Action        string      `json:"action"`
	Status        string      `json:"status"` // accepted | rejected | stale
	Stale         bool        `json:"stale,omitempty"`
	RequiresMerge bool        `json:"requires_merge,omitempty"`
	Merged        bool        `json:"merged,omitempty"`
	DocID         string      `json:"doc_id,omitempty"`
	Rev           int64       `json:"rev,omitempty"`
	ContentHash   string      `json:"content_hash,omitempty"`
	BaseRev       int64       `json:"base_rev,omitempty"`
	CurrentRev    int64       `json:"current_rev,omitempty"`
	Message       string      `json:"message,omitempty"`
	Proposal      *Proposal   `json:"proposal,omitempty"`
	Node          *vault.Node `json:"-"`
}

// SubscribeProposalChanges registers a callback invoked after a proposal is
// created or resolved. It returns an unsubscribe function.
func (a *App) SubscribeProposalChanges(fn func()) func() {
	if a == nil || fn == nil {
		return func() {}
	}
	a.propListenersMu.Lock()
	idx := len(a.propListeners)
	a.propListeners = append(a.propListeners, fn)
	a.propListenersMu.Unlock()
	return func() {
		a.propListenersMu.Lock()
		if idx >= 0 && idx < len(a.propListeners) {
			a.propListeners[idx] = nil
		}
		a.propListenersMu.Unlock()
	}
}

func (a *App) notifyProposalChanged() {
	a.propListenersMu.Lock()
	listeners := append([]func(){}, a.propListeners...)
	a.propListenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn()
		}
	}
}

// SubscribeVaultChanged registers a callback invoked when the active vault is
// opened, created, or closed.
func (a *App) SubscribeVaultChanged(fn func(*vault.Vault)) func() {
	if a == nil || fn == nil {
		return func() {}
	}
	a.vaultListenersMu.Lock()
	idx := len(a.vaultListeners)
	a.vaultListeners = append(a.vaultListeners, fn)
	a.vaultListenersMu.Unlock()
	return func() {
		a.vaultListenersMu.Lock()
		if idx >= 0 && idx < len(a.vaultListeners) {
			a.vaultListeners[idx] = nil
		}
		a.vaultListenersMu.Unlock()
	}
}

func (a *App) notifyVaultChanged(v *vault.Vault) {
	a.vaultListenersMu.Lock()
	listeners := append([]func(*vault.Vault){}, a.vaultListeners...)
	a.vaultListenersMu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(v)
		}
	}
}

func normalizeMode(mode, defaultMode string) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		return defaultMode, nil
	}
	if mode != PatchModePropose && mode != PatchModeApply {
		return "", fmt.Errorf("%w: %q", ErrInvalidMode, mode)
	}
	return mode, nil
}

func proposalDir(v *vault.Vault) string {
	return filepath.Join(v.RuntimeDir(), "proposals")
}

func proposalPath(v *vault.Vault, id string) string {
	return filepath.Join(proposalDir(v), id+".json")
}

func writeProposalFile(v *vault.Vault, p *Proposal) error {
	if p == nil || !vault.IsValidNodeID(p.ID) {
		return fmt.Errorf("%w: invalid proposal id", ErrInvalidProposal)
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("app: encode proposal: %w", err)
	}
	dir := proposalDir(v)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("app: create proposals dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".proposal-*.tmp")
	if err != nil {
		return fmt.Errorf("app: create proposal temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("app: chmod proposal: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("app: write proposal: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("app: sync proposal: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("app: close proposal: %w", err)
	}
	if err := os.Rename(tmpName, proposalPath(v, p.ID)); err != nil {
		cleanup()
		return fmt.Errorf("app: install proposal: %w", err)
	}
	return nil
}

func readProposalFile(v *vault.Vault, id string) (*Proposal, error) {
	if !vault.IsValidNodeID(id) {
		return nil, ErrProposalNotFound
	}
	raw, err := os.ReadFile(proposalPath(v, id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrProposalNotFound
		}
		return nil, fmt.Errorf("app: read proposal %s: %w", id, err)
	}
	var p Proposal
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidProposal, err)
	}
	if p.ID == "" {
		p.ID = id
	}
	if p.Status == "" {
		p.Status = ProposalStatusPending
	}
	if p.Kind == "" {
		if len(p.Target) > 0 {
			p.Kind = ProposalKindPatch
		} else if len(p.TargetMeta) > 0 {
			p.Kind = ProposalKindMeta
		} else if p.TargetText != "" {
			p.Kind = ProposalKindText
		}
	}
	return &p, nil
}

func newProposalID(v *vault.Vault) (string, error) {
	now := v.Now()
	for i := 0; i < 8; i++ {
		id, err := vault.NewID(now)
		if err != nil {
			return "", err
		}
		candidate := "prop_" + id
		if _, err := os.Stat(proposalPath(v, candidate)); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", fmt.Errorf("app: check proposal id: %w", err)
		}
	}
	return "", errors.New("app: could not allocate proposal id")
}

func (a *App) requireActiveDocument(ctx context.Context, docID string) (*vault.Vault, *vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, nil, err
	}
	node, err := v.GetNode(ctx, strings.TrimSpace(docID))
	if err != nil {
		return nil, nil, err
	}
	if node.IsDeleted() {
		return nil, nil, vault.ErrNodeDeleted
	}
	if node.Kind != vault.NodeKindDocument {
		return nil, nil, vault.ErrNotDocument
	}
	return v, node, nil
}

// PatchDocument applies block-level operations to a document either as a
// pending proposal (mode=propose default) or directly (mode=apply).
func (a *App) PatchDocument(ctx context.Context, req PatchDocumentRequest) (PatchDocumentResult, error) {
	mode, err := normalizeMode(req.Mode, PatchModePropose)
	if err != nil {
		return PatchDocumentResult{}, err
	}
	v, activeNode, err := a.requireActiveDocument(ctx, req.DocID)
	if err != nil {
		return PatchDocumentResult{}, err
	}
	if activeNode.EffectiveDocType() != vault.DocTypeKDoc {
		return PatchDocumentResult{}, vault.NewCapabilityUnsupportedError(activeNode.EffectiveDocType(), "block_patch")
	}
	if req.BaseRev <= 0 {
		return PatchDocumentResult{}, fmt.Errorf("app: base_rev must be a positive integer")
	}

	a.propMu.Lock()
	out, notify, err := func() (PatchDocumentResult, bool, error) {
		node, err := v.GetNode(ctx, strings.TrimSpace(req.DocID))
		if err != nil {
			return PatchDocumentResult{}, false, err
		}
		if node.IsDeleted() {
			return PatchDocumentResult{}, false, vault.ErrNodeDeleted
		}
		if node.EffectiveDocType() != vault.DocTypeKDoc {
			return PatchDocumentResult{}, false, vault.NewCapabilityUnsupportedError(node.EffectiveDocType(), "block_patch")
		}
		if node.Rev != req.BaseRev {
			return PatchDocumentResult{}, false, &StaleRevisionError{DocID: node.ID, BaseRev: req.BaseRev, CurrentRev: node.Rev}
		}

		kdocBody, err := v.ReadNodeKDoc(node)
		if err != nil {
			return PatchDocumentResult{}, false, err
		}
		result, err := kdoc.ApplyBlockOps(kdocBody, req.Ops, markdown.ParseBlocks)
		if err != nil {
			return PatchDocumentResult{}, false, err
		}
		out := PatchDocumentResult{
			Mode:             mode,
			DocID:            node.ID,
			BaseRev:          req.BaseRev,
			AffectedBlockIDs: append([]string{}, result.AffectedBlockIDs...),
			Warnings:         append([]string{}, result.Warnings...),
		}
		if out.AffectedBlockIDs == nil {
			out.AffectedBlockIDs = []string{}
		}

		if mode == PatchModePropose {
			id, err := newProposalID(v)
			if err != nil {
				return PatchDocumentResult{}, false, err
			}
			prop := &Proposal{
				ID:               id,
				Kind:             ProposalKindPatch,
				DocID:            node.ID,
				DocTitle:         node.Title,
				BaseRev:          node.Rev,
				CreatedAt:        v.Now(),
				Status:           ProposalStatusPending,
				Ops:              append([]kdoc.BlockPatchOp{}, req.Ops...),
				Target:           result.Doc,
				AffectedBlockIDs: append([]string{}, result.AffectedBlockIDs...),
				Warnings:         append([]string{}, result.Warnings...),
				Summary:          fmt.Sprintf("patch %d op(s) on %q", len(req.Ops), node.Title),
			}
			if err := writeProposalFile(v, prop); err != nil {
				return PatchDocumentResult{}, false, err
			}
			out.Proposal = prop
			out.Rev = node.Rev
			out.ContentHash = node.ContentHash
			return out, true, nil
		}

		updated, err := v.UpdateDocumentIfRev(ctx, node.ID, req.BaseRev, result.Doc)
		if err != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(err, &conflict) {
				return PatchDocumentResult{}, false, &StaleRevisionError{DocID: node.ID, BaseRev: req.BaseRev, CurrentRev: conflict.ActualRev}
			}
			return PatchDocumentResult{}, false, err
		}
		out.Node = updated
		out.Rev = updated.Rev
		out.ContentHash = updated.ContentHash
		return out, false, nil
	}()
	a.propMu.Unlock()
	if err != nil {
		return PatchDocumentResult{}, err
	}
	if notify {
		a.notifyProposalChanged()
	}
	return out, nil
}

// UpdateNodeMeta applies a metadata update directly to a node.
func (a *App) UpdateNodeMeta(ctx context.Context, docID string, update vault.MetaUpdate) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	if update.Empty() {
		return nil, fmt.Errorf("app: no metadata fields provided")
	}
	return v.UpdateNodeMeta(ctx, strings.TrimSpace(docID), nil, update)
}

// ProposeMetaUpdate validates and persists a metadata update proposal.
func (a *App) ProposeMetaUpdate(ctx context.Context, docID string, update vault.MetaUpdate) (*Proposal, error) {
	if update.Empty() {
		return nil, fmt.Errorf("app: no metadata fields provided")
	}
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	a.propMu.Lock()
	prop, err := func() (*Proposal, error) {
		docID = strings.TrimSpace(docID)
		node, err := v.GetNode(ctx, docID)
		if err != nil {
			return nil, err
		}
		if node.IsDeleted() {
			return nil, vault.ErrNodeDeleted
		}
		if err := v.ValidateNodeMetaUpdate(ctx, docID, update); err != nil {
			return nil, err
		}
		targetMeta, err := MetaUpdateToMap(update)
		if err != nil {
			return nil, err
		}
		id, err := newProposalID(v)
		if err != nil {
			return nil, err
		}
		prop := &Proposal{
			ID:         id,
			Kind:       ProposalKindMeta,
			DocID:      node.ID,
			DocTitle:   node.Title,
			BaseRev:    node.Rev,
			CreatedAt:  v.Now(),
			Status:     ProposalStatusPending,
			TargetMeta: targetMeta,
			Summary:    fmt.Sprintf("metadata update for %q", node.Title),
		}
		if err := writeProposalFile(v, prop); err != nil {
			return nil, err
		}
		return prop, nil
	}()
	a.propMu.Unlock()
	if err != nil {
		return nil, err
	}
	a.notifyProposalChanged()
	return prop, nil
}

// MetaUpdateToMap encodes a MetaUpdate into the persisted proposal shape.
func MetaUpdateToMap(u vault.MetaUpdate) (map[string]any, error) {
	out := map[string]any{}
	if u.Title != nil {
		out["title"] = strings.TrimSpace(*u.Title)
	}
	if u.ParentIDSet {
		if u.ParentID == nil {
			out["parent_id"] = nil
		} else {
			out["parent_id"] = strings.TrimSpace(*u.ParentID)
		}
	}
	if u.SortOrder != nil {
		out["sort_order"] = *u.SortOrder
	}
	if u.Tags != nil {
		tags := append([]string{}, (*u.Tags)...)
		out["tags"] = tags
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("app: no metadata fields provided")
	}
	return out, nil
}

// MetaUpdateFromMap decodes a persisted proposal metadata map.
func MetaUpdateFromMap(raw map[string]any) (vault.MetaUpdate, error) {
	var u vault.MetaUpdate
	if raw == nil {
		return u, fmt.Errorf("app: missing metadata update")
	}
	if v, ok := raw["title"]; ok {
		s, ok := v.(string)
		if !ok {
			return u, fmt.Errorf("app: invalid title in proposal")
		}
		u.Title = &s
	}
	if v, ok := raw["parent_id"]; ok {
		u.ParentIDSet = true
		if v != nil {
			s, ok := v.(string)
			if !ok {
				return u, fmt.Errorf("app: invalid parent_id in proposal")
			}
			s = strings.TrimSpace(s)
			if s == "" {
				u.ParentID = nil
			} else {
				u.ParentID = &s
			}
		}
	}
	if v, ok := raw["sort_order"]; ok {
		f, ok := jsonutil.ToInt64(v)
		if !ok {
			return u, fmt.Errorf("app: invalid sort_order in proposal")
		}
		u.SortOrder = &f
	}
	if v, ok := raw["tags"]; ok {
		list, ok := v.([]any)
		if !ok {
			if ss, ok2 := v.([]string); ok2 {
				cp := append([]string{}, ss...)
				u.Tags = &cp
				return u, nil
			}
			return u, fmt.Errorf("app: invalid tags in proposal")
		}
		tags := make([]string, 0, len(list))
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return u, fmt.Errorf("app: invalid tags in proposal")
			}
			tags = append(tags, s)
		}
		u.Tags = &tags
	}
	return u, nil
}

// ListProposals lists persisted proposals with computed stale status.
func (a *App) ListProposals(ctx context.Context) ([]Proposal, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	a.propMu.Lock()
	defer a.propMu.Unlock()
	entries, err := os.ReadDir(proposalDir(v))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Proposal{}, nil
		}
		return nil, fmt.Errorf("app: list proposals: %w", err)
	}
	out := make([]Proposal, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		p, err := readProposalFile(v, id)
		if err != nil {
			continue
		}
		if node, nerr := v.GetNode(ctx, p.DocID); nerr == nil {
			p.CurrentRev = node.Rev
			p.Stale = node.Rev != p.BaseRev
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GetProposal loads one proposal by ID.
func (a *App) GetProposal(ctx context.Context, proposalID string) (*Proposal, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	a.propMu.Lock()
	defer a.propMu.Unlock()
	p, err := readProposalFile(v, strings.TrimSpace(proposalID))
	if err != nil {
		return nil, err
	}
	if node, nerr := v.GetNode(ctx, p.DocID); nerr == nil {
		p.CurrentRev = node.Rev
		p.Stale = node.Rev != p.BaseRev
	}
	return p, nil
}

// ResolveProposal accepts or rejects a proposal. Accepting a stale patch
// proposal never overwrites the document; it returns a stale result with
// RequiresMerge=true unless a validated MergedKdoc is supplied.
func (a *App) ResolveProposal(ctx context.Context, req ProposalResolveRequest) (ProposalResolveResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return ProposalResolveResult{}, err
	}
	proposalID := strings.TrimSpace(req.ProposalID)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "accept" && action != "reject" {
		return ProposalResolveResult{}, fmt.Errorf("%w: %q", ErrInvalidAction, req.Action)
	}

	a.propMu.Lock()
	prop, err := readProposalFile(v, proposalID)
	if err != nil {
		a.propMu.Unlock()
		return ProposalResolveResult{}, err
	}
	res := ProposalResolveResult{ProposalID: prop.ID, Action: action, DocID: prop.DocID, BaseRev: prop.BaseRev}
	if action == "reject" {
		if err := os.Remove(proposalPath(v, prop.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			a.propMu.Unlock()
			return ProposalResolveResult{}, fmt.Errorf("app: remove proposal: %w", err)
		}
		a.propMu.Unlock()
		a.notifyProposalChanged()
		res.Status = "rejected"
		return res, nil
	}

	node, err := v.GetNode(ctx, prop.DocID)
	if err != nil {
		a.propMu.Unlock()
		return ProposalResolveResult{}, err
	}
	if node.IsDeleted() {
		a.propMu.Unlock()
		return ProposalResolveResult{}, vault.ErrNodeDeleted
	}
	res.CurrentRev = node.Rev

	deleteProposal := func() error {
		if err := os.Remove(proposalPath(v, prop.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("app: remove proposal: %w", err)
		}
		return nil
	}

	if req.MergedText != nil {
		if node.Kind != vault.NodeKindDocument {
			a.propMu.Unlock()
			return ProposalResolveResult{}, vault.ErrNotDocument
		}
		if node.EffectiveDocType() != vault.DocTypeMarkdown {
			a.propMu.Unlock()
			return ProposalResolveResult{}, vault.NewCapabilityUnsupportedError(node.EffectiveDocType(), "text_update")
		}
		expected := node.Rev
		if req.ExpectedRev != nil && *req.ExpectedRev > 0 {
			expected = *req.ExpectedRev
		}
		updated, uerr := v.UpdateMarkdownTextIfRev(ctx, node.ID, expected, *req.MergedText)
		if uerr != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(uerr, &conflict) {
				cur := node.Rev
				if latest, lerr := v.GetNode(ctx, node.ID); lerr == nil {
					cur = latest.Rev
				}
				a.propMu.Unlock()
				res.Status = "stale"
				res.Stale = true
				res.RequiresMerge = true
				res.CurrentRev = cur
				res.Message = "document changed while merging; re-open the proposal diff"
				res.Proposal = prop
				if latest, lerr := v.GetNode(ctx, node.ID); lerr == nil {
					res.Node = latest
				}
				return res, nil
			}
			a.propMu.Unlock()
			return ProposalResolveResult{}, uerr
		}
		if derr := deleteProposal(); derr != nil {
			a.propMu.Unlock()
			return ProposalResolveResult{}, derr
		}
		a.propMu.Unlock()
		a.notifyProposalChanged()
		res.Status = "accepted"
		res.Merged = true
		res.Rev = updated.Rev
		res.ContentHash = updated.ContentHash
		res.CurrentRev = updated.Rev
		res.Node = updated
		return res, nil
	}

	if req.MergedKdoc != nil {
		if node.Kind != vault.NodeKindDocument {
			a.propMu.Unlock()
			return ProposalResolveResult{}, vault.ErrNotDocument
		}
		expected := node.Rev
		if req.ExpectedRev != nil && *req.ExpectedRev > 0 {
			expected = *req.ExpectedRev
		}
		updated, uerr := v.UpdateDocumentIfRev(ctx, node.ID, expected, req.MergedKdoc)
		if uerr != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(uerr, &conflict) {
				cur := node.Rev
				if latest, lerr := v.GetNode(ctx, node.ID); lerr == nil {
					cur = latest.Rev
				}
				a.propMu.Unlock()
				res.Status = "stale"
				res.Stale = true
				res.RequiresMerge = true
				res.CurrentRev = cur
				res.Message = "document changed while merging; re-open the proposal diff"
				res.Proposal = prop
				if latest, lerr := v.GetNode(ctx, node.ID); lerr == nil {
					res.Node = latest
				}
				return res, nil
			}
			a.propMu.Unlock()
			return ProposalResolveResult{}, uerr
		}
		if derr := deleteProposal(); derr != nil {
			a.propMu.Unlock()
			return ProposalResolveResult{}, derr
		}
		a.propMu.Unlock()
		a.notifyProposalChanged()
		res.Status = "accepted"
		res.Merged = true
		res.Rev = updated.Rev
		res.ContentHash = updated.ContentHash
		res.CurrentRev = updated.Rev
		res.Node = updated
		return res, nil
	}

	if node.Rev != prop.BaseRev {
		a.propMu.Unlock()
		res.Status = "stale"
		res.Stale = true
		res.RequiresMerge = prop.Kind == ProposalKindPatch || prop.Kind == ProposalKindText
		res.CurrentRev = node.Rev
		res.Proposal = prop
		res.Node = node
		if prop.Kind == ProposalKindText {
			res.Message = "proposal base_rev is stale; open text diff merge view to resolve against latest local markdown"
		} else if res.RequiresMerge {
			res.Message = "proposal base_rev is stale; open kdoc-diff merge view to resolve against latest local document"
		} else {
			res.Message = "metadata proposal base_rev is stale; reject and re-propose"
		}
		return res, nil
	}

	switch prop.Kind {
	case ProposalKindPatch:
		updated, uerr := v.UpdateDocumentIfRev(ctx, node.ID, prop.BaseRev, prop.Target)
		if uerr != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(uerr, &conflict) {
				a.propMu.Unlock()
				res.Status = "stale"
				res.Stale = true
				res.RequiresMerge = true
				res.CurrentRev = conflict.ActualRev
				res.Proposal = prop
				res.Message = "proposal base_rev is stale; open kdoc-diff merge view to resolve against latest local document"
				return res, nil
			}
			a.propMu.Unlock()
			return ProposalResolveResult{}, uerr
		}
		if derr := deleteProposal(); derr != nil {
			a.propMu.Unlock()
			return ProposalResolveResult{}, derr
		}
		a.propMu.Unlock()
		a.notifyProposalChanged()
		res.Status = "accepted"
		res.Rev = updated.Rev
		res.ContentHash = updated.ContentHash
		res.CurrentRev = updated.Rev
		res.Node = updated
		return res, nil
	case ProposalKindText:
		updated, uerr := v.UpdateMarkdownTextIfRev(ctx, node.ID, prop.BaseRev, prop.TargetText)
		if uerr != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(uerr, &conflict) {
				a.propMu.Unlock()
				res.Status = "stale"
				res.Stale = true
				res.RequiresMerge = true
				res.CurrentRev = conflict.ActualRev
				res.Proposal = prop
				res.Message = "proposal base_rev is stale; open text diff merge view to resolve against latest local markdown"
				return res, nil
			}
			a.propMu.Unlock()
			return ProposalResolveResult{}, uerr
		}
		if derr := deleteProposal(); derr != nil {
			a.propMu.Unlock()
			return ProposalResolveResult{}, derr
		}
		a.propMu.Unlock()
		a.notifyProposalChanged()
		res.Status = "accepted"
		res.Rev = updated.Rev
		res.ContentHash = updated.ContentHash
		res.CurrentRev = updated.Rev
		res.Node = updated
		return res, nil
	case ProposalKindMeta:
		update, uerr := MetaUpdateFromMap(prop.TargetMeta)
		if uerr != nil {
			a.propMu.Unlock()
			return ProposalResolveResult{}, uerr
		}
		expected := prop.BaseRev
		updated, merr := v.UpdateNodeMeta(ctx, node.ID, &expected, update)
		if merr != nil {
			var conflict *vault.RevisionConflictError
			if errors.As(merr, &conflict) {
				a.propMu.Unlock()
				res.Status = "stale"
				res.Stale = true
				res.RequiresMerge = false
				res.CurrentRev = conflict.ActualRev
				res.Proposal = prop
				res.Message = "metadata proposal base_rev is stale; reject and re-propose"
				return res, nil
			}
			a.propMu.Unlock()
			return ProposalResolveResult{}, merr
		}
		if derr := deleteProposal(); derr != nil {
			a.propMu.Unlock()
			return ProposalResolveResult{}, derr
		}
		a.propMu.Unlock()
		a.notifyProposalChanged()
		res.Status = "accepted"
		res.Rev = updated.Rev
		res.ContentHash = updated.ContentHash
		res.CurrentRev = updated.Rev
		res.Node = updated
		return res, nil
	default:
		a.propMu.Unlock()
		return ProposalResolveResult{}, fmt.Errorf("%w: unknown proposal kind %q", ErrInvalidProposal, prop.Kind)
	}
}
