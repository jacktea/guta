package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

// ProposalMergePayload is pushed into the reused WebView KdocDiffView in
// merge mode when reviewing a proposal (fresh or stale).
type ProposalMergePayload struct {
	ProposalID  string         `json:"proposal_id"`
	DocID       string         `json:"doc_id"`
	DocType     string         `json:"doc_type,omitempty"`
	Kind        string         `json:"kind"`
	DocTitle    string         `json:"doc_title,omitempty"`
	BaseRev     int64          `json:"base_rev"`
	CurrentRev  int64          `json:"current_rev"`
	Stale       bool           `json:"stale"`
	LocalLabel  string         `json:"local_label,omitempty"`
	TargetLabel string         `json:"target_label,omitempty"`
	Local       *vault.Node    `json:"local,omitempty"`
	LocalKdoc   map[string]any `json:"local_kdoc,omitempty"`
	TargetKdoc  map[string]any `json:"target_kdoc,omitempty"`
	TargetText  string         `json:"target_text,omitempty"`
	LocalText   string         `json:"local_text,omitempty"`
	TargetMeta  map[string]any `json:"target_meta,omitempty"`
	DiffActive  bool           `json:"diff_active,omitempty"`
}

type proposalMergeSession struct {
	proposal   *app.Proposal
	local      *vault.Node
	payload    ProposalMergePayload
	diffActive bool
}

func proposalsEqual(a, b []app.Proposal) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Status != b[i].Status || a[i].BaseRev != b[i].BaseRev ||
			a[i].Stale != b[i].Stale || a[i].CurrentRev != b[i].CurrentRev || a[i].DocID != b[i].DocID {
			return false
		}
	}
	return true
}

// RefreshProposals reloads pending proposals and updates native queue signals.
func (st *ShellState) refreshProposals(ctx context.Context) error {
	if st == nil || st.app == nil {
		return nil
	}
	props, err := st.app.ListProposals(ctx)
	if err != nil {
		if errors.Is(err, app.ErrNoActiveVault) {
			st.publish(func() {
				st.Proposals.Set(nil)
				st.ProposalCount.Set(0)
				st.ProposalBanner.Set("")
			})
			return nil
		}
		return err
	}
	count := 0
	for i := range props {
		if props[i].Status == "" || props[i].Status == app.ProposalStatusPending {
			count++
		}
	}
	banner := ""
	if count > 0 {
		banner = fmt.Sprintf("Pending proposals: %d", count)
	}
	st.publish(func() {
		st.Proposals.Set(props)
		st.ProposalCount.Set(count)
		st.ProposalBanner.Set(banner)
	})
	return nil
}

// RefreshWorkspace refreshes native tree/proposal state without opening tabs
// or stealing focus from the active editor.
func (st *ShellState) RefreshWorkspace(ctx context.Context) {
	if st == nil {
		return
	}
	_ = st.refresh(ctx, "", "")
	_ = st.refreshProposals(ctx)
}

// OpenProposalDiff opens the proposal review diff in the single reused WebView
// using KdocDiffView merge mode. For fresh proposals left is the current local
// document and right is the proposal target; for stale proposals it compares
// the latest local document with the proposal target so the user resolves
// manually.
func (st *ShellState) OpenProposalDiff(ctx context.Context, proposalID string) (ProposalMergePayload, error) {
	if st == nil || st.app == nil {
		return ProposalMergePayload{}, errors.New("desktop: missing shell state")
	}
	if _, err := st.FlushActive(ctx); err != nil {
		st.setStatusError(err)
		return ProposalMergePayload{}, err
	}
	prop, err := st.app.GetProposal(ctx, proposalID)
	if err != nil {
		st.setStatusError(err)
		return ProposalMergePayload{}, err
	}
	node, err := st.app.GetNode(ctx, prop.DocID)
	if err != nil {
		st.setStatusError(err)
		return ProposalMergePayload{}, err
	}
	if node.IsDeleted() {
		err := vault.ErrNodeDeleted
		st.setStatusError(err)
		return ProposalMergePayload{}, err
	}
	docType := node.EffectiveDocType()
	if docType == "" {
		docType = vault.DocTypeKDoc
	}
	localText := ""
	if docType == vault.DocTypeMarkdown && prop.Kind == app.ProposalKindText {
		_, raw, _, rerr := st.app.ReadMarkdownDocument(ctx, node.ID)
		if rerr != nil {
			st.setStatusError(rerr)
			return ProposalMergePayload{}, rerr
		}
		localText = raw
	}
	var localKdoc map[string]any
	if docType == vault.DocTypeKDoc {
		if k, kerr := st.app.ReadNodeKDoc(node); kerr == nil {
			localKdoc = k
		}
	}
	payload := ProposalMergePayload{
		ProposalID:  prop.ID,
		DocID:       node.ID,
		DocType:     string(docType),
		Kind:        prop.Kind,
		DocTitle:    node.Title,
		BaseRev:     prop.BaseRev,
		CurrentRev:  node.Rev,
		Stale:       node.Rev != prop.BaseRev,
		LocalLabel:  "当前本地 (Local)",
		TargetLabel: "提案目标 (Proposal)",
		Local:       node,
		LocalKdoc:   localKdoc,
		TargetKdoc:  prop.Target,
		TargetText:  prop.TargetText,
		LocalText:   localText,
		TargetMeta:  prop.TargetMeta,
	}
	sess := &proposalMergeSession{proposal: prop, local: node, payload: payload}
	st.proposalMergeMu.Lock()
	st.proposalMerge = sess
	st.proposalMergeMu.Unlock()

	rt := st.EditorRuntime()
	if rt != nil {
		doc := ActiveNodePayload{
			HasDocument:   true,
			TabID:         "proposal_" + prop.ID,
			DocID:         node.ID,
			Title:         "提案审阅: " + node.Title,
			DocType:       string(docType),
			ViewMode:      TabViewDiff,
			Rev:           node.Rev,
			ContentHash:   node.ContentHash,
			Payload:       cloneObjectRef(node.Payload),
			Sidecars:      vault.CloneSidecars(node.Sidecars),
			Meta:          vault.CloneMeta(node.Meta),
			Kdoc:          localKdoc,
			ProposalMerge: &payload,
		}
		if node.Payload != nil {
			doc.ObjectID = node.Payload.ObjectID
			doc.ObjectURL = "mygo://asset/" + node.Payload.ObjectID
			doc.MimeType = node.Payload.MimeType
			doc.Filename = node.Payload.Filename
		}
		if docType == vault.DocTypeMarkdown {
			doc.MarkdownText = localText
		}
		if aerr := rt.ApplyDocument(ctx, doc); aerr != nil {
			st.setStatusError(aerr)
			return payload, aerr
		}
		payload.DiffActive = true
		sess.diffActive = true
		sess.payload = payload
	}
	p := payload
	st.publish(func() {
		st.ProposalMergePanel.Set(&p)
		st.ProposalDiffOpen.Set(true)
	})
	_ = st.refreshProposals(ctx)
	st.setStatus("Proposal diff opened: " + node.Title)
	return payload, nil
}

// CancelProposalDiff closes the proposal diff panel and restores the active tab.
func (st *ShellState) CancelProposalDiff(ctx context.Context) {
	if st == nil {
		return
	}
	st.proposalMergeMu.Lock()
	sess := st.proposalMerge
	st.proposalMerge = nil
	st.proposalMergeMu.Unlock()
	st.publish(func() {
		st.ProposalMergePanel.Set(nil)
		st.ProposalDiffOpen.Set(false)
	})
	if sess != nil && sess.diffActive {
		_ = st.applyActiveRuntime(ctx)
	}
	st.setStatus("Proposal diff cancelled")
}

// ConfirmProposalMerge persists the frontend-computed merged KDoc for the open
// proposal after KDoc V1 validation, clears the proposal, and restores the editor.
func (st *ShellState) ConfirmProposalMerge(ctx context.Context) (*vault.Node, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	st.proposalMergeMu.Lock()
	sess := st.proposalMerge
	st.proposalMergeMu.Unlock()
	if sess == nil {
		return nil, errors.New("desktop: no open proposal merge panel")
	}
	req := app.ProposalResolveRequest{
		ProposalID: sess.proposal.ID,
		Action:     "accept",
	}
	if sess.proposal.Kind == app.ProposalKindPatch || sess.proposal.Kind == app.ProposalKindText {
		rt := st.EditorRuntime()
		pmr, ok := rt.(ProposalMergeRuntime)
		if !ok || rt == nil {
			return nil, errors.New("desktop: proposal merge runtime unavailable")
		}
		state, err := pmr.ProbeProposalMerge(ctx)
		if err != nil {
			return nil, err
		}
		if state.ProposalID != "" && state.ProposalID != sess.proposal.ID {
			return nil, fmt.Errorf("desktop: proposal merge result belongs to proposal %q, want %q", state.ProposalID, sess.proposal.ID)
		}
		if state.Error != "" {
			return nil, errors.New(state.Error)
		}
		expected := sess.local.Rev
		if sess.proposal.Kind == app.ProposalKindText {
			if state.MergedText == nil {
				return nil, errors.New("desktop: merged markdown text is empty")
			}
			req.MergedText = state.MergedText
			req.ExpectedRev = &expected
		} else {
			if len(state.MergedKdoc) == 0 {
				return nil, errors.New("desktop: merged KDoc is empty")
			}
			req.MergedKdoc = state.MergedKdoc
			req.ExpectedRev = &expected
		}
	}
	res, err := st.app.ResolveProposal(ctx, req)
	if err != nil {
		return nil, err
	}
	if res.Status == "stale" {
		_, _ = st.OpenProposalDiff(ctx, sess.proposal.ID)
		return nil, fmt.Errorf("desktop: proposal became stale while merging; refreshed merge view")
	}
	if res.Status != "accepted" {
		return nil, fmt.Errorf("desktop: unexpected proposal resolution status %q", res.Status)
	}
	st.proposalMergeMu.Lock()
	st.proposalMerge = nil
	st.proposalMergeMu.Unlock()
	st.publish(func() {
		st.ProposalMergePanel.Set(nil)
		st.ProposalDiffOpen.Set(false)
	})
	updatedActive := false
	if res.Node != nil && (sess.proposal.Kind == app.ProposalKindPatch || sess.proposal.Kind == app.ProposalKindText) {
		if updated, aerr := st.ApplyDocument(ctx, res.Node); aerr == nil && updated {
			updatedActive = true
		}
	}
	if !updatedActive {
		_ = st.applyActiveRuntime(ctx)
	}
	st.RefreshWorkspace(ctx)
	st.setStatus("Proposal accepted")
	return res.Node, nil
}

// AcceptProposal resolves a proposal with action=accept. A stale patch proposal
// is never overwritten; it opens the proposal merge diff automatically.
func (st *ShellState) AcceptProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if st == nil || st.app == nil {
		return app.ProposalResolveResult{}, errors.New("desktop: missing shell state")
	}
	kind := ""
	if prop, err := st.app.GetProposal(ctx, proposalID); err == nil {
		kind = prop.Kind
	}
	res, err := st.app.ResolveProposal(ctx, app.ProposalResolveRequest{
		ProposalID: proposalID,
		Action:     "accept",
	})
	if err != nil {
		st.setStatusError(err)
		return res, err
	}
	if res.Stale && res.RequiresMerge {
		if _, oerr := st.OpenProposalDiff(ctx, proposalID); oerr != nil {
			st.setStatusError(oerr)
			return res, oerr
		}
		return res, nil
	}
	if res.Status == "accepted" {
		if res.Node != nil && (kind == app.ProposalKindPatch || kind == app.ProposalKindText) {
			if updated, aerr := st.ApplyDocument(ctx, res.Node); aerr != nil {
				st.setStatusError(aerr)
			} else if updated {
				_ = updated
			}
		}
		st.RefreshWorkspace(ctx)
		st.setStatus("Proposal accepted")
	}
	return res, nil
}

// RejectProposal deletes a pending proposal without modifying the document.
func (st *ShellState) RejectProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if st == nil || st.app == nil {
		return app.ProposalResolveResult{}, errors.New("desktop: missing shell state")
	}
	res, err := st.app.ResolveProposal(ctx, app.ProposalResolveRequest{
		ProposalID: proposalID,
		Action:     "reject",
	})
	if err != nil {
		st.setStatusError(err)
		return res, err
	}
	st.proposalMergeMu.Lock()
	sess := st.proposalMerge
	matchOpen := sess != nil && sess.proposal != nil && sess.proposal.ID == strings.TrimSpace(proposalID)
	st.proposalMergeMu.Unlock()
	if matchOpen {
		st.CancelProposalDiff(ctx)
	}
	st.RefreshWorkspace(ctx)
	st.setStatus("Proposal rejected")
	return res, nil
}

// --- MCP UIDriver implementation ---

// PrepareDocumentApply flushes a dirty active editor buffer before an external
// apply so base_rev optimistic locking sees the latest local edits.
func (st *ShellState) PrepareDocumentApply(ctx context.Context, docID string) error {
	if st == nil {
		return nil
	}
	st.tabMu.Lock()
	tab := st.findTabCopyByDocLocked(strings.TrimSpace(docID))
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if tab == nil {
		return nil
	}
	if active == nil || active.ID != tab.ID {
		if tab.Dirty {
			return fmt.Errorf("desktop: document %s has unsaved changes in an inactive tab", docID)
		}
		return nil
	}
	_, err := st.FlushActive(ctx)
	return err
}

// ApplyDocument hot-updates an open active editor after a direct AI/proposal
// apply using replaceDocument(next, { preserveSelection: true, addToHistory:
// true, emitUpdate: false }) so Cmd+Z undoes the entire change and no save loop
// is triggered. It returns true only when the active editor was updated.
func (st *ShellState) ApplyDocument(ctx context.Context, node *vault.Node) (bool, error) {
	if st == nil || st.app == nil || node == nil {
		return false, nil
	}
	st.tabMu.Lock()
	tab := st.findTabCopyByDocLocked(node.ID)
	activeID := st.activeTabID
	rt := st.editorRuntime
	if tab == nil {
		st.tabMu.Unlock()
		return false, nil
	}
	isActive := tab.ID == activeID
	if isActive {
		rec := st.findTabByIDLocked(tab.ID)
		if rec != nil {
			rec.Title = node.Title
			rec.Rev = node.Rev
			rec.ContentHash = node.ContentHash
			rec.Dirty = false
		}
	}
	cp := *tab
	st.tabMu.Unlock()
	if isActive {
		st.publishTabs()
	}
	if !isActive || rt == nil {
		return false, nil
	}
	doc, berr := st.buildActiveDocument(ctx, &cp)
	if berr != nil {
		return false, berr
	}
	doc.Replace = &ReplaceDocumentOptions{
		PreserveSelection: true,
		AddToHistory:      true,
		EmitUpdate:        false,
	}
	doc.FocusTitle = false
	if err := rt.ApplyDocument(ctx, doc); err != nil {
		return false, err
	}
	return true, nil
}

// OpenDocument opens a document in the GUI editor (MCP ui_open_doc).
func (st *ShellState) OpenDocument(ctx context.Context, docID, blockID string) (map[string]any, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	tab, err := st.OpenDocumentAt(ctx, strings.TrimSpace(docID), strings.TrimSpace(blockID), 0)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"opened":    true,
		"doc_id":    tab.DocID,
		"tab_id":    tab.ID,
		"title":     tab.Title,
		"view_mode": string(tab.ViewMode),
		"activated": true,
	}
	if strings.TrimSpace(blockID) != "" {
		out["block_id"] = strings.TrimSpace(blockID)
	}
	return out, nil
}

// OpenDiff opens the proposal review diff view (MCP ui_open_diff).
func (st *ShellState) OpenDiff(ctx context.Context, proposalID string) (map[string]any, error) {
	payload, err := st.OpenProposalDiff(ctx, proposalID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"proposal_id": payload.ProposalID,
		"doc_id":      payload.DocID,
		"kind":        payload.Kind,
		"base_rev":    payload.BaseRev,
		"current_rev": payload.CurrentRev,
		"stale":       payload.Stale,
		"diff_active": payload.DiffActive,
		"merge_open":  true,
		"doc_title":   payload.DocTitle,
	}, nil
}

// --- Native UI helpers ---

func (st *ShellState) OpenProposalDiffFromUI(proposalID string) {
	go func() { _, _ = st.OpenProposalDiff(context.Background(), proposalID) }()
}

func (st *ShellState) AcceptProposalFromUI(proposalID string) {
	go func() { _, _ = st.AcceptProposal(context.Background(), proposalID) }()
}

func (st *ShellState) RejectProposalFromUI(proposalID string) {
	go func() { _, _ = st.RejectProposal(context.Background(), proposalID) }()
}

func (st *ShellState) ConfirmProposalMergeFromUI() {
	go func() {
		if _, err := st.ConfirmProposalMerge(context.Background()); err != nil {
			st.setStatusError(err)
		}
	}()
}

func (st *ShellState) CancelProposalDiffFromUI() {
	go func() { st.CancelProposalDiff(context.Background()) }()
}

// --- HostBridge bindings ---

// ListProposals lists pending proposals for the WebView/native surfaces.
func (b *HostBridge) ListProposals(ctx context.Context) ([]app.Proposal, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.app.ListProposals(ctx)
}

// GetProposal returns one proposal including target content.
func (b *HostBridge) GetProposal(ctx context.Context, proposalID string) (*app.Proposal, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.app.GetProposal(ctx, proposalID)
}

// OpenProposalDiff opens the proposal diff view and returns its payload.
func (b *HostBridge) OpenProposalDiff(ctx context.Context, proposalID string) (ProposalMergePayload, error) {
	if b == nil || b.state == nil {
		return ProposalMergePayload{}, errors.New("desktop: missing shell state")
	}
	return b.state.OpenProposalDiff(ctx, proposalID)
}

// ConfirmProposalMerge confirms and persists the open proposal merge result.
func (b *HostBridge) ConfirmProposalMerge(ctx context.Context) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ConfirmProposalMerge(ctx)
	if err != nil {
		return NodeInfo{}, err
	}
	if node == nil {
		return NodeInfo{}, nil
	}
	return nodeInfoFromNode(node), nil
}

// CancelProposalDiff closes the proposal diff panel.
func (b *HostBridge) CancelProposalDiff(ctx context.Context) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.CancelProposalDiff(ctx)
	return nil
}

// AcceptProposal resolves a proposal as accepted (or opens merge when stale).
func (b *HostBridge) AcceptProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if b == nil || b.state == nil {
		return app.ProposalResolveResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.AcceptProposal(ctx, proposalID)
}

// RejectProposal rejects a pending proposal.
func (b *HostBridge) RejectProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if b == nil || b.state == nil {
		return app.ProposalResolveResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.RejectProposal(ctx, proposalID)
}
