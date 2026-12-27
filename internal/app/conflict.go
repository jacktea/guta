package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

// ConflictFieldChoice selects whether a metadata field keeps local or adopts remote.
type ConflictFieldChoice string

const (
	ChoiceLocal  ConflictFieldChoice = "local"
	ChoiceRemote ConflictFieldChoice = "remote"
)

// MetadataMergeChoice selects the winning side for each outer metadata field.
type MetadataMergeChoice struct {
	Title     ConflictFieldChoice `json:"title"`
	ParentID  ConflictFieldChoice `json:"parent_id"`
	SortOrder ConflictFieldChoice `json:"sort_order"`
	Tags      ConflictFieldChoice `json:"tags"`
	DeletedAt ConflictFieldChoice `json:"deleted_at"`
}

// ConflictResolveAction selects a common per-Conflict resolution action.
type ConflictResolveAction string

const (
	// ConflictActionMerge uses the Document-Type merge flow (KDoc dual-layer,
	// metadata merge, or Markdown text merge).
	ConflictActionMerge ConflictResolveAction = "merge"
	// ConflictActionKeepLocal keeps the local working copy and pushes it next sync.
	ConflictActionKeepLocal ConflictResolveAction = "keep_local"
	// ConflictActionTakeRemote adopts the staged remote envelope and object(s).
	ConflictActionTakeRemote ConflictResolveAction = "take_remote"
	// ConflictActionSaveAsCopy keeps local untouched and creates a new node from
	// the staged remote envelope with a conflict timestamp suffix on the title.
	ConflictActionSaveAsCopy ConflictResolveAction = "save_as_copy"
)

// MarkdownConflictDetail carries text-diff classification slots for markdown.
type MarkdownConflictDetail struct {
	LocalObjectID       string `json:"local_object_id,omitempty"`
	RemoteObjectID      string `json:"remote_object_id,omitempty"`
	LocalText           string `json:"local_text,omitempty"`
	RemoteText          string `json:"remote_text,omitempty"`
	LocalTextAvailable  bool   `json:"local_text_available"`
	RemoteTextAvailable bool   `json:"remote_text_available"`
	TextDiff            bool   `json:"text_diff"`
}

// DrawingConflictDetail carries dual-SVG comparison slots for drawing conflicts.
type DrawingConflictDetail struct {
	LocalPayloadObjectID      string `json:"local_payload_object_id,omitempty"`
	RemotePayloadObjectID     string `json:"remote_payload_object_id,omitempty"`
	LocalPreviewSVGObjectID   string `json:"local_preview_svg_object_id,omitempty"`
	RemotePreviewSVGObjectID  string `json:"remote_preview_svg_object_id,omitempty"`
	LocalPreviewPNGObjectID   string `json:"local_preview_png_object_id,omitempty"`
	RemotePreviewPNGObjectID  string `json:"remote_preview_png_object_id,omitempty"`
	DualSVGCompare            bool   `json:"dual_svg_compare"`
	LocalPreviewSVGAvailable  bool   `json:"local_preview_svg_available"`
	RemotePreviewSVGAvailable bool   `json:"remote_preview_svg_available"`
	RemotePreviewSVGError     string `json:"remote_preview_svg_error,omitempty"`
}

// FilePayloadMeta describes one side of a file node's original payload metadata.
type FilePayloadMeta struct {
	Filename  string    `json:"filename,omitempty"`
	MimeType  string    `json:"mime_type,omitempty"`
	ObjectID  string    `json:"object_id,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	ByteSize  int64     `json:"byte_size,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// FileConflictDetail describes file/PDF conflict classification.
type FileConflictDetail struct {
	Local                     *FilePayloadMeta           `json:"local,omitempty"`
	Remote                    *FilePayloadMeta           `json:"remote,omitempty"`
	PayloadConflict           bool                       `json:"payload_conflict"`
	AnnotationsConflict       bool                       `json:"annotations_conflict"`
	AnnotationsOnly           bool                       `json:"annotations_only"`
	LocalAnnotationsObjectID  string                     `json:"local_annotations_object_id,omitempty"`
	RemoteAnnotationsObjectID string                     `json:"remote_annotations_object_id,omitempty"`
	AnnotationsMerge          *PDFAnnotationsMergeDetail `json:"annotations_merge,omitempty"`
}

// ConflictDetail exposes both sides of one staged sync conflict for UIs/MCP.
type ConflictDetail struct {
	Conflict        websync.Conflict        `json:"conflict"`
	Local           *vault.Node             `json:"local,omitempty"`
	Remote          *vault.Node             `json:"remote,omitempty"`
	DocType         vault.DocType           `json:"doc_type,omitempty"`
	Tier            websync.ConflictTier    `json:"tier,omitempty"`
	LocalPayload    *vault.ObjectRef        `json:"local_payload,omitempty"`
	RemotePayload   *vault.ObjectRef        `json:"remote_payload,omitempty"`
	Markdown        *MarkdownConflictDetail `json:"markdown,omitempty"`
	Drawing         *DrawingConflictDetail  `json:"drawing,omitempty"`
	File            *FileConflictDetail     `json:"file,omitempty"`
	MetadataOnly    bool                    `json:"metadata_only"`
	ContentConflict bool                    `json:"content_conflict"`
	DefaultChoice   MetadataMergeChoice     `json:"default_choice"`
}

// ConflictResolveRequest carries the resolution action, metadata choices and
// Document-Type-specific merged payload.
type ConflictResolveRequest struct {
	ConflictID         string                         `json:"conflict_id"`
	Action             ConflictResolveAction          `json:"action,omitempty"`
	Metadata           MetadataMergeChoice            `json:"metadata"`
	Kdoc               map[string]any                 `json:"kdoc,omitempty"`
	MarkdownText       *string                        `json:"markdown_text,omitempty"`
	PDFAnnotations     map[string]any                 `json:"pdf_annotations,omitempty"`
	AnnotationChoices  map[string]ConflictFieldChoice `json:"annotation_choices,omitempty"`
	AcceptRemoteDelete bool                           `json:"accept_remote_delete,omitempty"`
}

var (
	// ErrConflictNotFound indicates no conflict record matches the requested ID.
	ErrConflictNotFound = errors.New("app: conflict not found")
	// ErrMergedKDocRequired indicates a content conflict needs a merged KDoc body.
	ErrMergedKDocRequired = errors.New("app: merged kdoc is required for content conflict")
	// ErrMergedMarkdownRequired indicates a markdown content conflict needs merged text.
	ErrMergedMarkdownRequired = errors.New("app: merged markdown text is required for markdown content conflict")
	// ErrConflictActionRequired indicates this Document Type requires an explicit action.
	ErrConflictActionRequired = errors.New("app: explicit conflict resolution action is required")
	// ErrInvalidConflictAction indicates an unknown resolution action.
	ErrInvalidConflictAction = errors.New("app: invalid conflict resolution action")
)

// DefaultMetadataMergeChoice returns conservative field defaults: local wins
// by default, except deleted_at which defaults to the non-deleted side.
func DefaultMetadataMergeChoice(local, remote *vault.Node) MetadataMergeChoice {
	base := ChoiceLocal
	if local == nil && remote != nil {
		base = ChoiceRemote
	}
	choice := MetadataMergeChoice{
		Title:     base,
		ParentID:  base,
		SortOrder: base,
		Tags:      base,
		DeletedAt: base,
	}
	if remote == nil {
		choice.Title = ChoiceLocal
		choice.ParentID = ChoiceLocal
		choice.SortOrder = ChoiceLocal
		choice.Tags = ChoiceLocal
		choice.DeletedAt = ChoiceLocal
		return choice
	}
	if local == nil {
		return choice
	}
	localDeleted := local.DeletedAt != nil
	remoteDeleted := remote.DeletedAt != nil
	switch {
	case localDeleted && !remoteDeleted:
		choice.DeletedAt = ChoiceRemote
	case !localDeleted && remoteDeleted:
		choice.DeletedAt = ChoiceLocal
	default:
		choice.DeletedAt = base
	}
	return choice
}

// GetConflictDetail loads conflict metadata plus validated local/staged remote nodes.
func (a *App) GetConflictDetail(ctx context.Context, conflictID string) (*ConflictDetail, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	conflicts, err := eng.ListConflicts(ctx)
	if err != nil {
		return nil, err
	}
	var found *websync.Conflict
	id := strings.TrimSpace(conflictID)
	for i := range conflicts {
		if conflicts[i].ID == id {
			cp := conflicts[i]
			found = &cp
			break
		}
	}
	if found == nil {
		return nil, ErrConflictNotFound
	}
	return a.buildConflictDetail(ctx, eng, *found)
}

// GetConflictDetailForNode returns the pending conflict detail for nodeID, if any.
func (a *App) GetConflictDetailForNode(ctx context.Context, nodeID string) (*ConflictDetail, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	c, err := eng.GetConflictForNode(ctx, strings.TrimSpace(nodeID))
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, nil
	}
	return a.buildConflictDetail(ctx, eng, *c)
}

// ListConflictDetails returns details for all conflict records (pending and resolved).
func (a *App) ListConflictDetails(ctx context.Context) ([]ConflictDetail, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	conflicts, err := eng.ListConflicts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ConflictDetail, 0, len(conflicts))
	for _, c := range conflicts {
		detail, derr := a.buildConflictDetail(ctx, eng, c)
		if derr != nil {
			return nil, derr
		}
		out = append(out, *detail)
	}
	return out, nil
}

func (a *App) buildConflictDetail(ctx context.Context, eng *websync.Engine, c websync.Conflict) (*ConflictDetail, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	local, lerr := v.GetNode(ctx, c.NodeID)
	if lerr != nil {
		if !errors.Is(lerr, vault.ErrNotFound) {
			return nil, lerr
		}
		local = nil
	}
	var remote *vault.Node
	if !c.RemoteDeleted {
		remote, err = eng.LoadConflictRemoteNode(ctx, c)
		if err != nil {
			return nil, err
		}
	}
	docType := conflictDocType(local, remote)
	tier := c.Tier
	if tier == "" && docType != "" {
		tier = deriveConflictTier(docType, local, remote)
	}
	metadataOnly := local != nil && remote != nil && local.ContentHash == remote.ContentHash && c.Kind != websync.ConflictContent
	contentConflict := !c.RemoteDeleted && remote != nil && (local == nil || local.ContentHash != remote.ContentHash || c.Kind == websync.ConflictContent)
	detail := &ConflictDetail{
		Conflict:        c,
		Local:           local,
		Remote:          remote,
		DocType:         docType,
		Tier:            tier,
		MetadataOnly:    metadataOnly,
		ContentConflict: contentConflict,
		DefaultChoice:   DefaultMetadataMergeChoice(local, remote),
	}
	if local != nil {
		detail.LocalPayload = local.Payload
	}
	if remote != nil {
		detail.RemotePayload = remote.Payload
	}
	switch docType {
	case vault.DocTypeMarkdown:
		detail.Markdown = buildMarkdownDetail(ctx, v, local, remote, tier)
	case vault.DocTypeDrawing:
		detail.Drawing = buildDrawingDetail(ctx, v, local, remote, tier)
	case vault.DocTypeFile:
		detail.File = buildFileConflictDetail(ctx, v, eng, local, remote, tier, c)
	}
	return detail, nil
}

func conflictDocType(local, remote *vault.Node) vault.DocType {
	if local != nil {
		return local.EffectiveDocType()
	}
	if remote != nil {
		return remote.EffectiveDocType()
	}
	return ""
}

func deriveConflictTier(docType vault.DocType, local, remote *vault.Node) websync.ConflictTier {
	switch docType {
	case vault.DocTypeKDoc:
		return websync.ConflictTierKDoc
	case vault.DocTypeMarkdown:
		return websync.ConflictTierMarkdown
	case vault.DocTypeDrawing:
		return websync.ConflictTierDrawing
	case vault.DocTypeFile:
		localPayload := nodePayloadObjectID(local)
		remotePayload := nodePayloadObjectID(remote)
		localAnn, remoteAnn := "", ""
		if local != nil {
			localAnn = local.SidecarObjectID(vault.SidecarAnnotations)
		}
		if remote != nil {
			remoteAnn = remote.SidecarObjectID(vault.SidecarAnnotations)
		}
		if local != nil && remote != nil && localPayload == remotePayload && localAnn != remoteAnn && (isPDFNode(local) || isPDFNode(remote)) {
			return websync.ConflictTierPDFAnnotations
		}
		return websync.ConflictTierFileMetadata
	default:
		return ""
	}
}

func nodePayloadObjectID(node *vault.Node) string {
	if node == nil || node.Payload == nil {
		return ""
	}
	return node.Payload.ObjectID
}

func isPDFNode(node *vault.Node) bool {
	return vault.IsPDFNode(node)
}

func buildMarkdownDetail(ctx context.Context, v *vault.Vault, local, remote *vault.Node, tier websync.ConflictTier) *MarkdownConflictDetail {
	out := &MarkdownConflictDetail{
		LocalObjectID:  nodePayloadObjectID(local),
		RemoteObjectID: nodePayloadObjectID(remote),
		TextDiff:       nodePayloadObjectID(local) != nodePayloadObjectID(remote) || tier == websync.ConflictTierMarkdown,
	}
	if out.LocalObjectID != "" {
		if text, ok := readLocalObjectText(ctx, v, out.LocalObjectID); ok {
			out.LocalText = text
			out.LocalTextAvailable = true
		}
	}
	if out.RemoteObjectID != "" {
		if text, ok := readLocalObjectText(ctx, v, out.RemoteObjectID); ok {
			out.RemoteText = text
			out.RemoteTextAvailable = true
		}
	}
	return out
}

func readLocalObjectText(ctx context.Context, v *vault.Vault, objectID string) (string, bool) {
	if v == nil || objectID == "" {
		return "", false
	}
	of, err := v.OpenObject(ctx, objectID)
	if err != nil {
		return "", false
	}
	defer func() { _ = of.Close() }()
	data, err := of.Bytes()
	if err != nil {
		return "", false
	}
	return string(data), true
}

func buildDrawingDetail(ctx context.Context, v *vault.Vault, local, remote *vault.Node, tier websync.ConflictTier) *DrawingConflictDetail {
	out := &DrawingConflictDetail{
		LocalPayloadObjectID:  nodePayloadObjectID(local),
		RemotePayloadObjectID: nodePayloadObjectID(remote),
		DualSVGCompare:        local != nil && remote != nil && tier == websync.ConflictTierDrawing,
	}
	if local != nil {
		out.LocalPreviewSVGObjectID = local.SidecarObjectID(vault.SidecarPreviewSVG)
		out.LocalPreviewPNGObjectID = local.SidecarObjectID(vault.SidecarPreviewPNG)
	}
	if remote != nil {
		out.RemotePreviewSVGObjectID = remote.SidecarObjectID(vault.SidecarPreviewSVG)
		out.RemotePreviewPNGObjectID = remote.SidecarObjectID(vault.SidecarPreviewPNG)
	}
	if v != nil {
		out.LocalPreviewSVGAvailable = out.LocalPreviewSVGObjectID != "" && v.HasLocalObject(ctx, out.LocalPreviewSVGObjectID)
		out.RemotePreviewSVGAvailable = out.RemotePreviewSVGObjectID != "" && v.HasLocalObject(ctx, out.RemotePreviewSVGObjectID)
	}
	return out
}

func filePayloadMeta(node *vault.Node) *FilePayloadMeta {
	if node == nil || node.Payload == nil {
		return nil
	}
	return &FilePayloadMeta{
		Filename:  node.Payload.Filename,
		MimeType:  node.Payload.MimeType,
		ObjectID:  node.Payload.ObjectID,
		SHA256:    node.Payload.ObjectID,
		ByteSize:  node.Payload.ByteSize,
		UpdatedAt: node.UpdatedAt,
	}
}

func buildFileConflictDetail(ctx context.Context, v *vault.Vault, eng *websync.Engine, local, remote *vault.Node, tier websync.ConflictTier, c websync.Conflict) *FileConflictDetail {
	out := &FileConflictDetail{
		Local:  filePayloadMeta(local),
		Remote: filePayloadMeta(remote),
	}
	if local != nil {
		out.LocalAnnotationsObjectID = local.SidecarObjectID(vault.SidecarAnnotations)
	}
	if remote != nil {
		out.RemoteAnnotationsObjectID = remote.SidecarObjectID(vault.SidecarAnnotations)
	}
	if local != nil && remote != nil {
		out.PayloadConflict = nodePayloadObjectID(local) != nodePayloadObjectID(remote)
		out.AnnotationsConflict = out.LocalAnnotationsObjectID != out.RemoteAnnotationsObjectID
	}
	out.AnnotationsOnly = (c.AnnotationsOnly || tier == websync.ConflictTierPDFAnnotations || (out.AnnotationsConflict && !out.PayloadConflict && (isPDFNode(local) || isPDFNode(remote)))) && !out.PayloadConflict
	if out.AnnotationsConflict {
		localRaw := readNodeAnnotationBytes(ctx, v, local)
		remoteRaw := readNodeAnnotationBytesEnsured(ctx, v, eng, remote)
		if merged, detail, err := MergePDFAnnotationsJSON(localRaw, remoteRaw, nil); err == nil {
			detail.Merged = merged
			out.AnnotationsMerge = detail
		}
	}
	return out
}

func readNodeAnnotationBytes(ctx context.Context, v *vault.Vault, node *vault.Node) []byte {
	if v == nil || node == nil {
		return nil
	}
	annID := strings.TrimSpace(node.SidecarObjectID(vault.SidecarAnnotations))
	if annID == "" {
		return nil
	}
	_, data, err := v.ReadObjectBytes(ctx, annID)
	if err != nil {
		return nil
	}
	return data
}

// readNodeAnnotationBytesEnsured downloads a remote annotations sidecar when it
// is not yet local so conflict detail/merge can inspect both sides.
func readNodeAnnotationBytesEnsured(ctx context.Context, v *vault.Vault, eng *websync.Engine, node *vault.Node) []byte {
	if v == nil || node == nil {
		return nil
	}
	annID := strings.TrimSpace(node.SidecarObjectID(vault.SidecarAnnotations))
	if annID == "" {
		return nil
	}
	if data := readNodeAnnotationBytes(ctx, v, node); data != nil {
		return data
	}
	if eng == nil || v.HasLocalObject(ctx, annID) {
		return nil
	}
	if _, err := eng.FetchObject(ctx, annID, nil); err == nil {
		return readNodeAnnotationBytes(ctx, v, node)
	}
	return nil
}

func normalizeChoice(c ConflictFieldChoice, fallback ConflictFieldChoice) (ConflictFieldChoice, error) {
	switch c {
	case "":
		return fallback, nil
	case ChoiceLocal, ChoiceRemote:
		return c, nil
	default:
		return "", fmt.Errorf("app: invalid metadata choice %q", c)
	}
}

func normalizeMetadataChoice(in MetadataMergeChoice, def MetadataMergeChoice) (MetadataMergeChoice, error) {
	var err error
	out := in
	if out.Title, err = normalizeChoice(in.Title, def.Title); err != nil {
		return out, err
	}
	if out.ParentID, err = normalizeChoice(in.ParentID, def.ParentID); err != nil {
		return out, err
	}
	if out.SortOrder, err = normalizeChoice(in.SortOrder, def.SortOrder); err != nil {
		return out, err
	}
	if out.Tags, err = normalizeChoice(in.Tags, def.Tags); err != nil {
		return out, err
	}
	if out.DeletedAt, err = normalizeChoice(in.DeletedAt, def.DeletedAt); err != nil {
		return out, err
	}
	return out, nil
}

func pickNode(choice ConflictFieldChoice, local, remote *vault.Node) *vault.Node {
	if choice == ChoiceRemote && remote != nil {
		return remote
	}
	if local != nil {
		return local
	}
	return remote
}

// ResolveConflict applies a resolution action, persists the merged node with
// rev incremented (for merge/keep-local), updates sync watermarks, clears the
// conflict and notifies sync to push on the next cycle.
func (a *App) ResolveConflict(ctx context.Context, req ConflictResolveRequest) (*vault.Node, error) {
	detail, err := a.GetConflictDetail(ctx, req.ConflictID)
	if err != nil {
		return nil, err
	}
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	action, err := normalizeConflictAction(req.Action)
	if err != nil {
		return nil, err
	}
	c := detail.Conflict

	// Save-as-copy keeps the local original untouched and creates a new node
	// from the staged remote envelope + fetched remote objects.
	if action == ConflictActionSaveAsCopy {
		if detail.Remote == nil || c.RemoteDeleted {
			return nil, ErrConflictActionRequired
		}
		if err := fetchRemoteNodeObjects(ctx, v, eng, detail.Remote); err != nil {
			return nil, err
		}
		copyNode, cerr := createConflictCopyNode(ctx, v, detail.Remote, v.Now())
		if cerr != nil {
			return nil, cerr
		}
		if detail.Local == nil {
			if err := v.WriteRemoteNode(ctx, detail.Remote, c.RemoteETag, nil); err != nil {
				return nil, err
			}
			if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionTakeRemote); err != nil {
				return nil, err
			}
			node, _ := v.GetNode(ctx, c.NodeID)
			if node != nil {
				return node, nil
			}
			return copyNode, nil
		}
		if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); err != nil {
			return nil, err
		}
		if node, gerr := v.GetNode(ctx, c.NodeID); gerr == nil {
			return node, nil
		}
		return copyNode, nil
	}

	if detail.Local == nil {
		if detail.Remote == nil {
			return nil, vault.ErrNotFound
		}
		if err := fetchRemoteNodeObjects(ctx, v, eng, detail.Remote); err != nil {
			return nil, err
		}
		// No local working copy: adopting the staged remote copy resolves the conflict.
		if err := v.WriteRemoteNode(ctx, detail.Remote, c.RemoteETag, nil); err != nil {
			return nil, err
		}
		if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionTakeRemote); err != nil {
			return nil, err
		}
		node, _ := v.GetNode(ctx, c.NodeID)
		return node, nil
	}

	if action == ConflictActionTakeRemote {
		if c.RemoteDeleted {
			if err := v.RemoveLocalNode(ctx, c.NodeID); err != nil {
				return nil, err
			}
			if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionRemoteDeletedAccepted); err != nil {
				return nil, err
			}
			return nil, nil
		}
		if detail.Remote == nil {
			return nil, ErrConflictNotFound
		}
		if err := fetchRemoteNodeObjects(ctx, v, eng, detail.Remote); err != nil {
			return nil, err
		}
		if err := v.WriteRemoteNode(ctx, detail.Remote, c.RemoteETag, nil); err != nil {
			return nil, err
		}
		if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionTakeRemote); err != nil {
			return nil, err
		}
		node, _ := v.GetNode(ctx, c.NodeID)
		return node, nil
	}

	if action == ConflictActionKeepLocal {
		if c.RemoteDeleted {
			in, ierr := resolvedInputFromLocal(ctx, v, detail.Local, req.Kdoc)
			if ierr != nil {
				return nil, ierr
			}
			resolved, aerr := v.ApplyResolvedNode(ctx, c.NodeID, in)
			if aerr != nil {
				return nil, aerr
			}
			if cerr := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); cerr != nil {
				return nil, cerr
			}
			return resolved, nil
		}
		if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); err != nil {
			return nil, err
		}
		if node, gerr := v.GetNode(ctx, c.NodeID); gerr == nil {
			return node, nil
		}
		return detail.Local, nil
	}

	if c.RemoteDeleted {
		if req.AcceptRemoteDelete {
			if err := v.RemoveLocalNode(ctx, c.NodeID); err != nil {
				return nil, err
			}
			if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionRemoteDeletedAccepted); err != nil {
				return nil, err
			}
			return nil, nil
		}
		// Keep local and re-publish it on next sync.
		choice, nerr := normalizeMetadataChoice(req.Metadata, DefaultMetadataMergeChoice(detail.Local, nil))
		if nerr != nil {
			return nil, nerr
		}
		_ = choice
		in, ierr := resolvedInputFromLocal(ctx, v, detail.Local, req.Kdoc)
		if ierr != nil {
			return nil, ierr
		}
		resolved, aerr := v.ApplyResolvedNode(ctx, c.NodeID, in)
		if aerr != nil {
			return nil, aerr
		}
		if cerr := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); cerr != nil {
			return nil, cerr
		}
		return resolved, nil
	}

	choice, err := normalizeMetadataChoice(req.Metadata, detail.DefaultChoice)
	if err != nil {
		return nil, err
	}
	local := detail.Local
	remote := detail.Remote
	if remote == nil {
		return nil, ErrConflictNotFound
	}

	var inputPayload *vault.ObjectRef
	var inputSidecars map[string]vault.ObjectRef
	annotationsOnlyMerge := detail.DocType == vault.DocTypeFile && detail.File != nil && detail.File.AnnotationsOnly && !detail.File.PayloadConflict
	if annotationsOnlyMerge && action == ConflictActionMerge {
		annRef, mergeErr := resolvePDFAnnotationsMerge(ctx, v, detail, req)
		if mergeErr != nil {
			return nil, mergeErr
		}
		inputSidecars = vault.CloneSidecars(local.Sidecars)
		if inputSidecars == nil {
			inputSidecars = make(map[string]vault.ObjectRef, 1)
		}
		inputSidecars[vault.SidecarAnnotations] = annRef
	} else if detail.ContentConflict {
		switch detail.DocType {
		case vault.DocTypeKDoc:
			if req.Kdoc == nil {
				return nil, ErrMergedKDocRequired
			}
			ref, serr := v.StoreKDocPayload(ctx, req.Kdoc)
			if serr != nil {
				return nil, serr
			}
			inputPayload = ref
		case vault.DocTypeMarkdown:
			if req.MarkdownText == nil {
				return nil, ErrMergedMarkdownRequired
			}
			filename, mediaType := "merged.md", "text/markdown"
			if local != nil && local.Payload != nil {
				if strings.TrimSpace(local.Payload.Filename) != "" {
					filename = local.Payload.Filename
				}
				if strings.TrimSpace(local.Payload.MimeType) != "" {
					mediaType = local.Payload.MimeType
				}
			}
			rec, serr := v.StoreBlobObject(ctx, filename, mediaType, []byte(*req.MarkdownText))
			if serr != nil {
				return nil, serr
			}
			inputPayload = &vault.ObjectRef{
				ObjectID: rec.SHA256,
				Filename: filename,
				MimeType: rec.MediaType,
				ByteSize: rec.ByteSize,
			}
		default:
			return nil, ErrConflictActionRequired
		}
	} else if detail.DocType == vault.DocTypeKDoc && req.Kdoc != nil {
		ref, serr := v.StoreKDocPayload(ctx, req.Kdoc)
		if serr != nil {
			return nil, serr
		}
		inputPayload = ref
	}

	titleNode := pickNode(choice.Title, local, remote)
	parentNode := pickNode(choice.ParentID, local, remote)
	sortNode := pickNode(choice.SortOrder, local, remote)
	tagsNode := pickNode(choice.Tags, local, remote)
	deletedNode := pickNode(choice.DeletedAt, local, remote)

	var parentID *string
	if parentIDVal := parentNode.ParentID; parentIDVal != nil {
		p := *parentIDVal
		parentID = &p
	}
	var deletedAt *time.Time
	var deletedBatch *string
	if deletedNode.DeletedAt != nil {
		t := *deletedNode.DeletedAt
		deletedAt = &t
		if deletedNode.DeletedBatchID != nil {
			b := *deletedNode.DeletedBatchID
			deletedBatch = &b
		}
	}
	input := vault.ResolvedNodeInput{
		Title:          titleNode.Title,
		ParentID:       parentID,
		SortOrder:      sortNode.SortOrder,
		Tags:           append([]string(nil), tagsNode.Tags...),
		DeletedAt:      deletedAt,
		DeletedBatchID: deletedBatch,
		Payload:        inputPayload,
		Sidecars:       inputSidecars,
	}
	resolved, err := v.ApplyResolvedNode(ctx, c.NodeID, input)
	if err != nil {
		return nil, err
	}
	if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); err != nil {
		return nil, err
	}
	return resolved, nil
}

func normalizeConflictAction(action ConflictResolveAction) (ConflictResolveAction, error) {
	switch ConflictResolveAction(strings.TrimSpace(string(action))) {
	case "", ConflictActionMerge:
		return ConflictActionMerge, nil
	case ConflictActionKeepLocal:
		return ConflictActionKeepLocal, nil
	case ConflictActionTakeRemote:
		return ConflictActionTakeRemote, nil
	case ConflictActionSaveAsCopy:
		return ConflictActionSaveAsCopy, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidConflictAction, action)
	}
}

func fetchRemoteNodeObjects(ctx context.Context, v *vault.Vault, eng *websync.Engine, remote *vault.Node) error {
	if remote == nil {
		return nil
	}
	seen := make(map[string]bool)
	for {
		refs := v.NodeReferencedObjectIDs(remote)
		progressed := false
		for _, rawID := range refs {
			sha, err := vault.NormalizeObjectSHA256(rawID)
			if err != nil || seen[sha] {
				continue
			}
			seen[sha] = true
			progressed = true
			if v.HasLocalObject(ctx, sha) {
				continue
			}
			if _, err := eng.FetchObject(ctx, sha, nil); err != nil {
				return fmt.Errorf("app: fetch remote object %s: %w", sha, err)
			}
		}
		if !progressed {
			break
		}
	}
	return nil
}

func createConflictCopyNode(ctx context.Context, v *vault.Vault, remote *vault.Node, now time.Time) (*vault.Node, error) {
	input := vault.CreateNodeInput{
		Kind:     remote.Kind,
		DocType:  remote.EffectiveDocType(),
		Title:    fmt.Sprintf("%s (conflict %s)", strings.TrimSpace(remote.Title), now.UTC().Format("20060102-150405")),
		Tags:     append([]string(nil), remote.Tags...),
		Sidecars: vault.CloneSidecars(remote.Sidecars),
		Meta:     vault.CloneMeta(remote.Meta),
	}
	if remote.ParentID != nil {
		p := *remote.ParentID
		input.ParentID = &p
	}
	if remote.Payload != nil {
		payload := *remote.Payload
		payload.Meta = vault.CloneMeta(remote.Payload.Meta)
		input.Payload = &payload
	}
	node, err := v.CreateNode(ctx, input)
	if err != nil && input.ParentID != nil && (errors.Is(err, vault.ErrParentNotFound) || errors.Is(err, vault.ErrParentDeleted)) {
		// Remote parent may not exist/deleted locally; fall back to vault root.
		input.ParentID = nil
		return v.CreateNode(ctx, input)
	}
	return node, err
}

func resolvedInputFromLocal(ctx context.Context, v *vault.Vault, local *vault.Node, kdoc map[string]any) (vault.ResolvedNodeInput, error) {
	in := vault.ResolvedNodeInput{
		Title:     local.Title,
		SortOrder: local.SortOrder,
		Tags:      append([]string(nil), local.Tags...),
	}
	if kdoc != nil {
		ref, err := v.StoreKDocPayload(ctx, kdoc)
		if err != nil {
			return vault.ResolvedNodeInput{}, err
		}
		in.Payload = ref
	}
	if local.ParentID != nil {
		p := *local.ParentID
		in.ParentID = &p
	}
	if local.DeletedAt != nil {
		t := *local.DeletedAt
		in.DeletedAt = &t
		if local.DeletedBatchID != nil {
			b := *local.DeletedBatchID
			in.DeletedBatchID = &b
		}
	}
	return in, nil
}
