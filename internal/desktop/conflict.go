package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

// ConflictMergePayload is pushed into the reused WebView diff view when a
// content conflict is opened (left=local working copy, right=staged remote).
type ConflictMergePayload struct {
	ConflictID       string                      `json:"conflict_id"`
	NodeID           string                      `json:"node_id"`
	Kind             string                      `json:"kind"`
	DocType          string                      `json:"doc_type,omitempty"`
	Tier             string                      `json:"tier,omitempty"`
	LocalLabel       string                      `json:"local_label"`
	RemoteLabel      string                      `json:"remote_label"`
	Local            *vault.Node                 `json:"local,omitempty"`
	Remote           *vault.Node                 `json:"remote,omitempty"`
	LocalKdoc        map[string]any              `json:"local_kdoc,omitempty"`
	RemoteKdoc       map[string]any              `json:"remote_kdoc,omitempty"`
	MetadataDefaults app.MetadataMergeChoice     `json:"metadata_defaults"`
	Markdown         *app.MarkdownConflictDetail `json:"markdown,omitempty"`
	Drawing          *app.DrawingConflictDetail  `json:"drawing,omitempty"`
	File             *app.FileConflictDetail     `json:"file,omitempty"`
}

// ConflictMergePanel is the native metadata merge panel model.
type ConflictMergePanel struct {
	ConflictID        string                             `json:"conflict_id"`
	NodeID            string                             `json:"node_id"`
	NodeTitle         string                             `json:"node_title"`
	Kind              string                             `json:"kind"`
	DocType           string                             `json:"doc_type,omitempty"`
	Tier              string                             `json:"tier,omitempty"`
	Local             *vault.Node                        `json:"local,omitempty"`
	Remote            *vault.Node                        `json:"remote,omitempty"`
	Choice            app.MetadataMergeChoice            `json:"choice"`
	Markdown          *app.MarkdownConflictDetail        `json:"markdown,omitempty"`
	Drawing           *app.DrawingConflictDetail         `json:"drawing,omitempty"`
	File              *app.FileConflictDetail            `json:"file,omitempty"`
	MetadataOnly      bool                               `json:"metadata_only"`
	ContentConflict   bool                               `json:"content_conflict"`
	RemoteDeleted     bool                               `json:"remote_deleted"`
	DiffActive        bool                               `json:"diff_active"`
	AnnotationChoices map[string]app.ConflictFieldChoice `json:"annotation_choices,omitempty"`
	Error             string                             `json:"error,omitempty"`
}

type conflictMergeSession struct {
	detail     *app.ConflictDetail
	panel      ConflictMergePanel
	diffActive bool
}

// OpenConflictMerge loads a conflict, opens the native metadata panel and for
// content conflicts switches the single reused WebView to KdocDiffView merge mode.
func (st *ShellState) OpenConflictMerge(ctx context.Context, conflictID string) (ConflictMergePanel, error) {
	if st == nil || st.app == nil {
		return ConflictMergePanel{}, errors.New("desktop: missing shell state")
	}
	// Never clobber unsaved editor input before switching to the merge view.
	if _, err := st.FlushActive(ctx); err != nil {
		st.setStatusError(err)
		return ConflictMergePanel{}, err
	}
	detail, err := st.app.GetConflictDetail(ctx, conflictID)
	if err != nil {
		st.setStatusError(err)
		return ConflictMergePanel{}, err
	}
	if detail.DocType == vault.DocTypeKDoc && detail.ContentConflict && detail.RemotePayload != nil &&
		detail.RemotePayload.ObjectID != "" {
		if v := st.app.ActiveVault(); v != nil && !v.HasLocalObject(ctx, detail.RemotePayload.ObjectID) {
			if _, ferr := st.app.FetchObject(ctx, detail.RemotePayload.ObjectID, nil); ferr == nil {
				if refreshed, gerr := st.app.GetConflictDetail(ctx, conflictID); gerr == nil {
					detail = refreshed
				}
			}
		}
	}
	if detail.DocType == vault.DocTypeMarkdown && detail.ContentConflict && detail.Markdown != nil &&
		!detail.Markdown.RemoteTextAvailable && detail.Markdown.RemoteObjectID != "" {
		if _, ferr := st.app.FetchObject(ctx, detail.Markdown.RemoteObjectID, nil); ferr == nil {
			if refreshed, gerr := st.app.GetConflictDetail(ctx, conflictID); gerr == nil {
				detail = refreshed
			}
		}
	}
	if detail.DocType == vault.DocTypeDrawing && detail.ContentConflict && detail.Drawing != nil && detail.Remote != nil {
		detail = st.ensureDrawingConflictAssets(ctx, conflictID, detail)
	}
	title := ""
	if detail.Local != nil {
		title = detail.Local.Title
	} else if detail.Remote != nil {
		title = detail.Remote.Title
	}
	choice := detail.DefaultChoice
	if detail.Remote == nil {
		choice = app.DefaultMetadataMergeChoice(detail.Local, nil)
	}
	contentDiff := detail.ContentConflict && detail.Remote != nil && detail.Local != nil
	panel := ConflictMergePanel{
		ConflictID:        detail.Conflict.ID,
		NodeID:            detail.Conflict.NodeID,
		NodeTitle:         title,
		Kind:              string(detail.Conflict.Kind),
		DocType:           string(detail.DocType),
		Tier:              string(detail.Tier),
		Local:             detail.Local,
		Remote:            detail.Remote,
		Choice:            choice,
		Markdown:          detail.Markdown,
		Drawing:           detail.Drawing,
		File:              detail.File,
		MetadataOnly:      detail.MetadataOnly,
		ContentConflict:   contentDiff,
		RemoteDeleted:     detail.Conflict.RemoteDeleted || detail.Remote == nil,
		AnnotationChoices: map[string]app.ConflictFieldChoice{},
	}
	sess := &conflictMergeSession{detail: detail, panel: panel}
	st.conflictMergeMu.Lock()
	st.conflictMerge = sess
	st.conflictMergeMu.Unlock()

	if contentDiff && (detail.DocType == vault.DocTypeKDoc || detail.DocType == vault.DocTypeDrawing || detail.DocType == vault.DocTypeMarkdown) {
		var localKdoc, remoteKdoc map[string]any
		if detail.DocType == vault.DocTypeKDoc {
			if k, kerr := st.app.ReadNodeKDoc(detail.Local); kerr == nil {
				localKdoc = k
			}
			if k, kerr := st.app.ReadNodeKDoc(detail.Remote); kerr == nil {
				remoteKdoc = k
			}
		}
		payload := ConflictMergePayload{
			ConflictID:       detail.Conflict.ID,
			NodeID:           detail.Conflict.NodeID,
			Kind:             string(detail.Conflict.Kind),
			DocType:          string(detail.DocType),
			Tier:             string(detail.Tier),
			LocalLabel:       "本地 (Local)",
			RemoteLabel:      "远端 (Remote)",
			Local:            detail.Local,
			Remote:           detail.Remote,
			LocalKdoc:        localKdoc,
			RemoteKdoc:       remoteKdoc,
			MetadataDefaults: choice,
			Markdown:         detail.Markdown,
			Drawing:          detail.Drawing,
			File:             detail.File,
		}
		rt := st.EditorRuntime()
		if rt != nil {
			doc := ActiveNodePayload{
				HasDocument:   true,
				TabID:         "conflict_" + detail.Conflict.ID,
				DocID:         detail.Conflict.NodeID,
				Title:         "冲突合并: " + title,
				DocType:       string(detail.DocType),
				ViewMode:      TabViewDiff,
				Rev:           detail.Local.Rev,
				ContentHash:   detail.Local.ContentHash,
				Payload:       cloneObjectRef(detail.Local.Payload),
				Sidecars:      vault.CloneSidecars(detail.Local.Sidecars),
				Meta:          vault.CloneMeta(detail.Local.Meta),
				Kdoc:          localKdoc,
				ConflictMerge: &payload,
			}
			if detail.Local.Payload != nil && detail.Local.Payload.ObjectID != "" {
				doc.ObjectID = detail.Local.Payload.ObjectID
				doc.ObjectURL = "mygo://asset/" + detail.Local.Payload.ObjectID
				doc.MimeType = detail.Local.Payload.MimeType
				doc.Filename = detail.Local.Payload.Filename
			}
			if detail.DocType == vault.DocTypeMarkdown && detail.Markdown != nil {
				doc.MarkdownText = detail.Markdown.LocalText
			}
			if aerr := rt.ApplyDocument(ctx, doc); aerr != nil {
				panel.Error = aerr.Error()
				sess.panel = panel
				st.setStatusError(aerr)
			} else {
				sess.diffActive = true
				panel.DiffActive = true
				sess.panel = panel
			}
		}
	} else if contentDiff && detail.DocType == vault.DocTypeFile && detail.File != nil &&
		detail.File.AnnotationsOnly && !detail.File.PayloadConflict &&
		detail.Local != nil && detail.Remote != nil {
		payload := ConflictMergePayload{
			ConflictID:       detail.Conflict.ID,
			NodeID:           detail.Conflict.NodeID,
			Kind:             string(detail.Conflict.Kind),
			DocType:          string(detail.DocType),
			Tier:             string(detail.Tier),
			LocalLabel:       "本地 (Local)",
			RemoteLabel:      "远端 (Remote)",
			Local:            detail.Local,
			Remote:           detail.Remote,
			MetadataDefaults: choice,
			Markdown:         detail.Markdown,
			Drawing:          detail.Drawing,
			File:             detail.File,
		}
		rt := st.EditorRuntime()
		if rt != nil {
			objectID := ""
			filename := ""
			if detail.Local.Payload != nil {
				objectID = detail.Local.Payload.ObjectID
				filename = detail.Local.Payload.Filename
			}
			objectURL := ""
			if objectID != "" {
				objectURL = "mygo://asset/" + objectID
			}
			doc := ActiveNodePayload{
				HasDocument:   true,
				TabID:         "conflict_" + detail.Conflict.ID,
				DocID:         detail.Conflict.NodeID,
				Title:         "冲突合并: " + title,
				DocType:       string(vault.DocTypeFile),
				MimeType:      vault.NodeMimeType(detail.Local),
				Filename:      filename,
				ObjectID:      objectID,
				ObjectURL:     objectURL,
				ObjectReady:   nodeObjectReady(st.app.ActiveVault(), detail.Local),
				Payload:       cloneObjectRef(detail.Local.Payload),
				Sidecars:      vault.CloneSidecars(detail.Local.Sidecars),
				Meta:          vault.CloneMeta(detail.Local.Meta),
				ViewMode:      TabViewConflict,
				Rev:           detail.Local.Rev,
				ContentHash:   detail.Local.ContentHash,
				ConflictMerge: &payload,
			}
			if aerr := rt.ApplyDocument(ctx, doc); aerr != nil {
				panel.Error = aerr.Error()
				sess.panel = panel
				st.setStatusError(aerr)
			} else {
				sess.diffActive = true
				panel.DiffActive = true
				sess.panel = panel
			}
		}
	}

	st.publish(func() {
		p := panel
		st.ConflictMergePanel.Set(&p)
		st.ConflictMergeOpen.Set(true)
	})
	st.setStatus("Conflict merge opened: " + title)
	return panel, nil
}

// ensureDrawingConflictAssets fetches/stages the remote drawing payload and
// preview snapshots locally so the dual-SVG conflict comparison can render via
// mygo://asset/<id>. Fetch failures are surfaced on the drawing detail instead
// of aborting the merge session.
func (st *ShellState) ensureDrawingConflictAssets(ctx context.Context, conflictID string, detail *app.ConflictDetail) *app.ConflictDetail {
	if st == nil || detail == nil || detail.Drawing == nil {
		return detail
	}
	v := st.app.ActiveVault()
	if v == nil {
		return detail
	}
	targets := []string{
		detail.Drawing.RemotePreviewSVGObjectID,
		detail.Drawing.RemotePreviewPNGObjectID,
		detail.Drawing.RemotePayloadObjectID,
	}
	svgErr := ""
	for _, rawID := range targets {
		if rawID == "" || v.HasLocalObject(ctx, rawID) {
			continue
		}
		if _, err := st.app.FetchObject(ctx, rawID, nil); err != nil {
			if rawID == detail.Drawing.RemotePreviewSVGObjectID && svgErr == "" {
				svgErr = err.Error()
			}
		}
	}
	refreshed, err := st.app.GetConflictDetail(ctx, conflictID)
	if err == nil && refreshed != nil && refreshed.Drawing != nil {
		detail = refreshed
	}
	if detail.Drawing != nil {
		detail.Drawing.RemotePreviewSVGAvailable = detail.Drawing.RemotePreviewSVGObjectID != "" && v.HasLocalObject(ctx, detail.Drawing.RemotePreviewSVGObjectID)
		if svgErr != "" && !detail.Drawing.RemotePreviewSVGAvailable {
			detail.Drawing.RemotePreviewSVGError = svgErr
		}
	}
	return detail
}

func (st *ShellState) publishConflictMergePanel(panel *ConflictMergePanel) {
	if st == nil {
		return
	}
	st.publish(func() {
		if panel == nil {
			st.ConflictMergePanel.Set(nil)
			return
		}
		cp := *panel
		st.ConflictMergePanel.Set(&cp)
	})
}

// CancelConflictMerge closes the merge panel and restores the active tab view.
func (st *ShellState) CancelConflictMerge(ctx context.Context) {
	if st == nil {
		return
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	st.conflictMerge = nil
	st.conflictMergeMu.Unlock()
	st.publish(func() {
		st.ConflictMergePanel.Set(nil)
		st.ConflictMergeOpen.Set(false)
	})
	if sess != nil && sess.diffActive {
		_ = st.applyActiveRuntime(ctx)
	}
	st.setStatus("Conflict merge cancelled")
}

// SetConflictMergeChoice updates one metadata field choice in the open panel.
func (st *ShellState) SetConflictMergeChoice(field, side string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	choice := app.ConflictFieldChoice(strings.TrimSpace(side))
	if choice != app.ChoiceLocal && choice != app.ChoiceRemote {
		return fmt.Errorf("desktop: invalid conflict choice %q", side)
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	if sess == nil {
		st.conflictMergeMu.Unlock()
		return errors.New("desktop: no open conflict merge panel")
	}
	switch strings.TrimSpace(field) {
	case "title":
		sess.panel.Choice.Title = choice
	case "parent_id":
		sess.panel.Choice.ParentID = choice
	case "sort_order":
		sess.panel.Choice.SortOrder = choice
	case "tags":
		sess.panel.Choice.Tags = choice
	case "deleted_at":
		sess.panel.Choice.DeletedAt = choice
	default:
		st.conflictMergeMu.Unlock()
		return fmt.Errorf("desktop: unknown conflict metadata field %q", field)
	}
	sess.panel.Error = ""
	panel := sess.panel
	st.conflictMergeMu.Unlock()
	st.publishConflictMergePanel(&panel)
	return nil
}

// ConfirmConflictMerge resolves the open conflict, persists the merged node
// (Go validates KDoc V1 before writing), clears staging and notifies sync.
func (st *ShellState) ConfirmConflictMerge(ctx context.Context) (*vault.Node, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	if sess == nil {
		st.conflictMergeMu.Unlock()
		return nil, errors.New("desktop: no open conflict merge panel")
	}
	panel := sess.panel
	diffActive := sess.diffActive
	if panel.AnnotationChoices != nil {
		choicesCopy := make(map[string]app.ConflictFieldChoice, len(panel.AnnotationChoices))
		for k, v := range panel.AnnotationChoices {
			choicesCopy[k] = v
		}
		panel.AnnotationChoices = choicesCopy
	} else {
		panel.AnnotationChoices = map[string]app.ConflictFieldChoice{}
	}
	st.conflictMergeMu.Unlock()

	pdfAnnotationsOnly := panel.DocType == string(vault.DocTypeFile) && panel.File != nil &&
		panel.File.AnnotationsOnly && !panel.File.PayloadConflict
	var mergedKdoc map[string]any
	if panel.ContentConflict && panel.DocType == string(vault.DocTypeDrawing) {
		return nil, st.setConflictMergeError(&panel, app.ErrConflictActionRequired)
	}
	var mergedPDF map[string]any
	var mergedText *string
	if panel.ContentConflict && !pdfAnnotationsOnly {
		rt := st.EditorRuntime()
		cmr, ok := rt.(ConflictMergeRuntime)
		if !ok || rt == nil {
			return nil, st.setConflictMergeError(&panel, errors.New("desktop: conflict merge runtime unavailable"))
		}
		state, err := cmr.ProbeConflictMerge(ctx)
		if err != nil {
			return nil, st.setConflictMergeError(&panel, err)
		}
		if state.ConflictID != "" && state.ConflictID != panel.ConflictID {
			return nil, st.setConflictMergeError(&panel, fmt.Errorf("desktop: merge result belongs to conflict %q, want %q", state.ConflictID, panel.ConflictID))
		}
		if state.Error != "" {
			return nil, st.setConflictMergeError(&panel, errors.New(state.Error))
		}
		if panel.DocType == string(vault.DocTypeMarkdown) {
			if state.MergedText == nil {
				return nil, st.setConflictMergeError(&panel, errors.New("desktop: merged markdown text is empty"))
			}
			mergedText = state.MergedText
		} else {
			if len(state.MergedKdoc) == 0 {
				return nil, st.setConflictMergeError(&panel, errors.New("desktop: merged KDoc is empty"))
			}
			mergedKdoc = state.MergedKdoc
		}
	}
	if pdfAnnotationsOnly {
		// The PDF plugin may provide a live per-item merged sidecar. When it
		// does not (e.g. native panel only), Go performs the deterministic
		// ID+updatedAt merge using the panel/plugin decisions.
		if rt := st.EditorRuntime(); rt != nil {
			if cmr, ok := rt.(ConflictMergeRuntime); ok {
				if state, err := cmr.ProbeConflictMerge(ctx); err == nil {
					if state.Error != "" {
						return nil, st.setConflictMergeError(&panel, errors.New(state.Error))
					}
					if state.ConflictID == "" || state.ConflictID == panel.ConflictID {
						if len(state.MergedPDFAnnotations) > 0 {
							mergedPDF = state.MergedPDFAnnotations
						}
						for k, v := range state.AnnotationChoices {
							if k != "" && (v == string(app.ChoiceLocal) || v == string(app.ChoiceRemote)) {
								panel.AnnotationChoices[k] = app.ConflictFieldChoice(v)
							}
						}
					}
				}
			}
		}
	}

	req := app.ConflictResolveRequest{
		ConflictID:        panel.ConflictID,
		Metadata:          panel.Choice,
		Kdoc:              mergedKdoc,
		MarkdownText:      mergedText,
		PDFAnnotations:    mergedPDF,
		AnnotationChoices: panel.AnnotationChoices,
	}
	node, err := st.app.ResolveConflict(ctx, req)
	if err != nil {
		return nil, st.setConflictMergeError(&panel, err)
	}

	st.conflictMergeMu.Lock()
	st.conflictMerge = nil
	st.conflictMergeMu.Unlock()
	st.publish(func() {
		st.ConflictMergePanel.Set(nil)
		st.ConflictMergeOpen.Set(false)
	})
	if diffActive {
		_ = st.applyActiveRuntime(ctx)
	}
	_ = st.refresh(ctx, "", "Conflict resolved")
	_ = st.refreshSyncState(ctx)
	return node, nil
}

// SetConflictAnnotationChoice records one per-item PDF annotation/comment
// conflict choice (local|remote) for the open conflict merge panel.
func (st *ShellState) SetConflictAnnotationChoice(key, side string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	key = strings.TrimSpace(key)
	choice := app.ConflictFieldChoice(strings.TrimSpace(side))
	if key == "" {
		return errors.New("desktop: missing annotation conflict key")
	}
	if choice != app.ChoiceLocal && choice != app.ChoiceRemote {
		return fmt.Errorf("desktop: invalid conflict choice %q", side)
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	if sess == nil {
		st.conflictMergeMu.Unlock()
		return errors.New("desktop: no open conflict merge panel")
	}
	if sess.panel.AnnotationChoices == nil {
		sess.panel.AnnotationChoices = map[string]app.ConflictFieldChoice{}
	}
	sess.panel.AnnotationChoices[key] = choice
	sess.panel.Error = ""
	panel := sess.panel
	st.conflictMergeMu.Unlock()
	st.publishConflictMergePanel(&panel)
	return nil
}

// SetConflictAnnotationChoiceFromUI applies a per-item annotation choice from
// the native conflict dialog.
func (st *ShellState) SetConflictAnnotationChoiceFromUI(key, side string) {
	if err := st.SetConflictAnnotationChoice(key, side); err != nil {
		st.setStatusError(err)
	}
}

// ResolveConflictAction applies a common resolution action (keep_local /
// take_remote / save_as_copy) to the open conflict panel.
func (st *ShellState) ResolveConflictAction(ctx context.Context, action app.ConflictResolveAction) (*vault.Node, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	var conflictID string
	var choice app.MetadataMergeChoice
	var diffActive bool
	if sess != nil {
		conflictID = sess.panel.ConflictID
		choice = sess.panel.Choice
		diffActive = sess.diffActive
	}
	st.conflictMergeMu.Unlock()
	if conflictID == "" {
		return nil, errors.New("desktop: no open conflict merge panel")
	}
	node, err := st.app.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflictID,
		Action:     action,
		Metadata:   choice,
	})
	if err != nil {
		if sess != nil {
			p := sess.panel
			st.setConflictMergeError(&p, err)
		} else {
			st.setStatusError(err)
		}
		return nil, err
	}
	st.conflictMergeMu.Lock()
	st.conflictMerge = nil
	st.conflictMergeMu.Unlock()
	st.publish(func() {
		st.ConflictMergePanel.Set(nil)
		st.ConflictMergeOpen.Set(false)
	})
	if diffActive {
		_ = st.applyActiveRuntime(ctx)
	}
	_ = st.refresh(ctx, "", "Conflict resolved")
	_ = st.refreshSyncState(ctx)
	return node, nil
}

// ResolveConflictActionFor applies a resolution action for a specific conflict
// id, reusing the open merge session when it matches or resolving directly.
func (st *ShellState) ResolveConflictActionFor(ctx context.Context, conflictID string, action app.ConflictResolveAction) (*vault.Node, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	st.conflictMergeMu.Unlock()
	if sess != nil && sess.panel.ConflictID == conflictID {
		return st.ResolveConflictAction(ctx, action)
	}
	node, err := st.app.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflictID,
		Action:     action,
	})
	if err != nil {
		st.setStatusError(err)
		return nil, err
	}
	_ = st.refresh(ctx, "", "Conflict resolved")
	_ = st.refreshSyncState(ctx)
	return node, nil
}

// ResolveConflictActionFromUI applies a resolution action from the native UI.
func (st *ShellState) ResolveConflictActionFromUI(action string) {
	go func() {
		if _, err := st.ResolveConflictAction(context.Background(), app.ConflictResolveAction(action)); err == nil {
			_, _ = st.SyncNow(context.Background())
		}
	}()
}

// AcceptRemoteDeleteConflict resolves a remote_deleted conflict by deleting the
// local node copy (matching the remote physical deletion).
func (st *ShellState) AcceptRemoteDeleteConflict(ctx context.Context) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	st.conflictMergeMu.Lock()
	sess := st.conflictMerge
	st.conflictMergeMu.Unlock()
	if sess == nil {
		return errors.New("desktop: no open conflict merge panel")
	}
	_, err := st.app.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID:         sess.panel.ConflictID,
		Metadata:           sess.panel.Choice,
		AcceptRemoteDelete: true,
	})
	if err != nil {
		p := sess.panel
		st.setConflictMergeError(&p, err)
		return err
	}
	st.conflictMergeMu.Lock()
	st.conflictMerge = nil
	st.conflictMergeMu.Unlock()
	st.publish(func() {
		st.ConflictMergePanel.Set(nil)
		st.ConflictMergeOpen.Set(false)
	})
	_ = st.refresh(ctx, "", "Remote deletion accepted")
	_ = st.refreshSyncState(ctx)
	return nil
}

func (st *ShellState) setConflictMergeError(panel *ConflictMergePanel, err error) error {
	if panel != nil {
		cp := *panel
		cp.Error = err.Error()
		st.conflictMergeMu.Lock()
		if st.conflictMerge != nil {
			st.conflictMerge.panel = cp
		}
		st.conflictMergeMu.Unlock()
		st.publishConflictMergePanel(&cp)
	}
	st.setStatusError(err)
	return err
}

// --- Native UI button helpers ---

// OpenConflictMergeFromUI opens the conflict merge view from the native UI.
func (st *ShellState) OpenConflictMergeFromUI(conflictID string) {
	go func() {
		_, _ = st.OpenConflictMerge(context.Background(), conflictID)
	}()
}

// ConfirmConflictMergeFromUI confirms the open merge panel from the native UI.
func (st *ShellState) ConfirmConflictMergeFromUI() {
	go func() {
		if _, err := st.ConfirmConflictMerge(context.Background()); err == nil {
			_, _ = st.SyncNow(context.Background())
		}
	}()
}

// CancelConflictMergeFromUI cancels the open merge panel from the native UI.
func (st *ShellState) CancelConflictMergeFromUI() {
	go func() { st.CancelConflictMerge(context.Background()) }()
}

// SetConflictChoiceFromUI updates one metadata field choice from the native UI.
func (st *ShellState) SetConflictChoiceFromUI(field, side string) {
	_ = st.SetConflictMergeChoice(field, side)
}

// AcceptRemoteDeleteFromUI accepts remote physical deletion from the native UI.
func (st *ShellState) AcceptRemoteDeleteFromUI() {
	go func() {
		if err := st.AcceptRemoteDeleteConflict(context.Background()); err == nil {
			_, _ = st.SyncNow(context.Background())
		}
	}()
}

// --- HostBridge bindings ---

// GetConflictDetail loads both sides and conservative defaults for a conflict.
func (b *HostBridge) GetConflictDetail(ctx context.Context, conflictID string) (app.ConflictDetail, error) {
	if b == nil || b.state == nil {
		return app.ConflictDetail{}, errors.New("desktop: missing shell state")
	}
	detail, err := b.state.app.GetConflictDetail(ctx, conflictID)
	if err != nil || detail == nil {
		return app.ConflictDetail{}, err
	}
	return *detail, nil
}

// OpenConflictMerge opens the merge UI for a conflict (diff view for content conflicts).
func (b *HostBridge) OpenConflictMerge(ctx context.Context, conflictID string) (ConflictMergePanel, error) {
	if b == nil || b.state == nil {
		return ConflictMergePanel{}, errors.New("desktop: missing shell state")
	}
	return b.state.OpenConflictMerge(ctx, conflictID)
}

// ConfirmConflictMerge confirms and persists the open conflict merge.
func (b *HostBridge) ConfirmConflictMerge(ctx context.Context) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ConfirmConflictMerge(ctx)
	if err != nil {
		return NodeInfo{}, err
	}
	if node == nil {
		return NodeInfo{}, nil
	}
	return nodeInfoFromNode(node), nil
}

// AcceptRemoteDeleteConflict accepts remote deletion for a remote_deleted conflict.
func (b *HostBridge) AcceptRemoteDeleteConflict(ctx context.Context) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.AcceptRemoteDeleteConflict(ctx)
}

// ResolveConflictAction resolves a conflict with a common keep_local /
// take_remote / save_as_copy action via the app facade.
func (b *HostBridge) ResolveConflictAction(ctx context.Context, conflictID, action string) (NodeInfo, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ResolveConflictActionFor(ctx, conflictID, app.ConflictResolveAction(action))
	if err != nil {
		return NodeInfo{}, err
	}
	if node == nil {
		return NodeInfo{}, nil
	}
	return nodeInfoFromNode(node), nil
}

// ResolveConflict resolves a conflict directly via the app facade (MCP surface).
func (b *HostBridge) ResolveConflict(ctx context.Context, req app.ConflictResolveRequest) (NodeInfo, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.app.ResolveConflict(ctx, req)
	if err != nil {
		return NodeInfo{}, err
	}
	if node == nil {
		return NodeInfo{}, nil
	}
	return nodeInfoFromNode(node), nil
}

// CleanupUnreferencedObjects runs the manual safe object GC pass.
func (b *HostBridge) CleanupUnreferencedObjects(ctx context.Context) (app.ObjectGCResult, error) {
	if b == nil || b.state == nil {
		return app.ObjectGCResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.CleanupUnreferencedObjects(ctx)
}

// SetObjectGCSafetyDays updates the object GC safety window via HostBridge.
func (b *HostBridge) SetObjectGCSafetyDays(ctx context.Context, days int) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.SetObjectGCSafetyDays(ctx, days)
}

// GetObjectGCSafetyDays returns the active object GC safety window in days.
func (b *HostBridge) GetObjectGCSafetyDays(_ context.Context) int {
	if b == nil || b.state == nil || b.state.app == nil {
		return 0
	}
	return int(b.state.app.ObjectGCSafetyWindow() / (24 * time.Hour))
}

type conflictFieldRow struct {
	Key    string
	Label  string
	Local  string
	Remote string
	Choice app.ConflictFieldChoice
}

func describeParent(n *vault.Node) string {
	if n == nil || n.ParentID == nil || strings.TrimSpace(*n.ParentID) == "" {
		return "(root)"
	}
	return *n.ParentID
}

func describeTags(n *vault.Node) string {
	if n == nil || len(n.Tags) == 0 {
		return "(none)"
	}
	return strings.Join(n.Tags, ", ")
}

func describeDeletedAt(n *vault.Node) string {
	if n == nil || n.DeletedAt == nil {
		return "(active)"
	}
	return n.DeletedAt.UTC().Format(time.RFC3339)
}

func conflictFieldRows(panel *ConflictMergePanel) []conflictFieldRow {
	if panel == nil {
		return nil
	}
	local, remote := panel.Local, panel.Remote
	if local == nil || remote == nil {
		return nil
	}
	choice := panel.Choice
	rows := []conflictFieldRow{
		{
			Key: "title", Label: "title",
			Local: local.Title, Remote: remote.Title, Choice: choice.Title,
		},
		{
			Key: "parent_id", Label: "parent_id",
			Local: describeParent(local), Remote: describeParent(remote), Choice: choice.ParentID,
		},
		{
			Key: "sort_order", Label: "sort_order",
			Local: strconv.FormatInt(local.SortOrder, 10), Remote: strconv.FormatInt(remote.SortOrder, 10), Choice: choice.SortOrder,
		},
		{
			Key: "tags", Label: "tags",
			Local: describeTags(local), Remote: describeTags(remote), Choice: choice.Tags,
		},
		{
			Key: "deleted_at", Label: "deleted_at",
			Local: describeDeletedAt(local), Remote: describeDeletedAt(remote), Choice: choice.DeletedAt,
		},
	}
	return rows
}
