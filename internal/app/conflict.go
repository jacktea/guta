package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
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
	// ConflictActionTakeRemote adopts the staged remote envelope and asset(s).
	ConflictActionTakeRemote ConflictResolveAction = "take_remote"
	// ConflictActionSaveAsCopy keeps local untouched and creates a new node from
	// the staged remote envelope with a conflict timestamp suffix on the title.
	ConflictActionSaveAsCopy ConflictResolveAction = "save_as_copy"
)

// MarkdownConflictDetail carries text-diff classification slots for markdown.
type MarkdownConflictDetail struct {
	LocalAssetID        string `json:"local_asset_id,omitempty"`
	RemoteAssetID       string `json:"remote_asset_id,omitempty"`
	LocalText           string `json:"local_text,omitempty"`
	RemoteText          string `json:"remote_text,omitempty"`
	LocalTextAvailable  bool   `json:"local_text_available"`
	RemoteTextAvailable bool   `json:"remote_text_available"`
	TextDiff            bool   `json:"text_diff"`
}

// DrawingConflictDetail carries dual-SVG comparison slots for drawing conflicts.
type DrawingConflictDetail struct {
	LocalBlobAssetID          string `json:"local_blob_asset_id,omitempty"`
	RemoteBlobAssetID         string `json:"remote_blob_asset_id,omitempty"`
	LocalPreviewSVGAssetID    string `json:"local_preview_svg_asset_id,omitempty"`
	RemotePreviewSVGAssetID   string `json:"remote_preview_svg_asset_id,omitempty"`
	LocalPreviewPNGAssetID    string `json:"local_preview_png_asset_id,omitempty"`
	RemotePreviewPNGAssetID   string `json:"remote_preview_png_asset_id,omitempty"`
	DualSVGCompare            bool   `json:"dual_svg_compare"`
	LocalPreviewSVGAvailable  bool   `json:"local_preview_svg_available"`
	RemotePreviewSVGAvailable bool   `json:"remote_preview_svg_available"`
	RemotePreviewSVGError     string `json:"remote_preview_svg_error,omitempty"`
}

// FileBlobMeta describes one side of a file node's original payload metadata.
type FileBlobMeta struct {
	Filename  string    `json:"filename,omitempty"`
	MimeType  string    `json:"mime_type,omitempty"`
	AssetID   string    `json:"asset_id,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	ByteSize  int64     `json:"byte_size,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// FileConflictDetail describes file/PDF conflict classification.
type FileConflictDetail struct {
	Local                    *FileBlobMeta              `json:"local,omitempty"`
	Remote                   *FileBlobMeta              `json:"remote,omitempty"`
	BlobConflict             bool                       `json:"blob_conflict"`
	AnnotationsConflict      bool                       `json:"annotations_conflict"`
	AnnotationsOnly          bool                       `json:"annotations_only"`
	LocalAnnotationsAssetID  string                     `json:"local_annotations_asset_id,omitempty"`
	RemoteAnnotationsAssetID string                     `json:"remote_annotations_asset_id,omitempty"`
	AnnotationsMerge         *PDFAnnotationsMergeDetail `json:"annotations_merge,omitempty"`
}

// ConflictDetail exposes both sides of one staged sync conflict for UIs/MCP.
type ConflictDetail struct {
	Conflict        websync.Conflict        `json:"conflict"`
	Local           *vault.Node             `json:"local,omitempty"`
	Remote          *vault.Node             `json:"remote,omitempty"`
	DocType         vault.DocType           `json:"doc_type,omitempty"`
	Tier            websync.ConflictTier    `json:"tier,omitempty"`
	LocalBlob       *vault.NodeBlob         `json:"local_blob,omitempty"`
	RemoteBlob      *vault.NodeBlob         `json:"remote_blob,omitempty"`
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
		detail.LocalBlob = local.Blob
	}
	if remote != nil {
		detail.RemoteBlob = remote.Blob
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
		localBlob := nodeBlobAssetID(local)
		remoteBlob := nodeBlobAssetID(remote)
		localAnn, remoteAnn := "", ""
		if local != nil {
			localAnn = local.AnnotationsAssetID
		}
		if remote != nil {
			remoteAnn = remote.AnnotationsAssetID
		}
		if local != nil && remote != nil && localBlob == remoteBlob && localAnn != remoteAnn && (isPDFNode(local) || isPDFNode(remote)) {
			return websync.ConflictTierPDFAnnotations
		}
		return websync.ConflictTierFileMetadata
	default:
		return ""
	}
}

func nodeBlobAssetID(node *vault.Node) string {
	if node == nil || node.Blob == nil {
		return ""
	}
	return node.Blob.AssetID
}

func isPDFNode(node *vault.Node) bool {
	if node == nil || node.Blob == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(node.Blob.MimeType), "application/pdf") {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(node.Blob.Filename)), ".pdf")
}

func buildMarkdownDetail(ctx context.Context, v *vault.Vault, local, remote *vault.Node, tier websync.ConflictTier) *MarkdownConflictDetail {
	out := &MarkdownConflictDetail{
		LocalAssetID:  nodeBlobAssetID(local),
		RemoteAssetID: nodeBlobAssetID(remote),
		TextDiff:      nodeBlobAssetID(local) != nodeBlobAssetID(remote) || tier == websync.ConflictTierMarkdown,
	}
	if out.LocalAssetID != "" {
		if text, ok := readLocalAssetText(ctx, v, out.LocalAssetID); ok {
			out.LocalText = text
			out.LocalTextAvailable = true
		}
	}
	if out.RemoteAssetID != "" {
		if text, ok := readLocalAssetText(ctx, v, out.RemoteAssetID); ok {
			out.RemoteText = text
			out.RemoteTextAvailable = true
		}
	}
	return out
}

func readLocalAssetText(ctx context.Context, v *vault.Vault, assetID string) (string, bool) {
	if v == nil || assetID == "" {
		return "", false
	}
	af, err := v.OpenAsset(ctx, assetID)
	if err != nil {
		return "", false
	}
	defer func() { _ = af.Close() }()
	data, err := af.Bytes()
	if err != nil {
		return "", false
	}
	return string(data), true
}

func buildDrawingDetail(ctx context.Context, v *vault.Vault, local, remote *vault.Node, tier websync.ConflictTier) *DrawingConflictDetail {
	out := &DrawingConflictDetail{
		LocalBlobAssetID:  nodeBlobAssetID(local),
		RemoteBlobAssetID: nodeBlobAssetID(remote),
		DualSVGCompare:    local != nil && remote != nil && tier == websync.ConflictTierDrawing,
	}
	if local != nil {
		out.LocalPreviewSVGAssetID = local.PreviewSVGAssetID
		out.LocalPreviewPNGAssetID = local.PreviewPNGAssetID
	}
	if remote != nil {
		out.RemotePreviewSVGAssetID = remote.PreviewSVGAssetID
		out.RemotePreviewPNGAssetID = remote.PreviewPNGAssetID
	}
	if v != nil {
		out.LocalPreviewSVGAvailable = out.LocalPreviewSVGAssetID != "" && v.HasLocalAsset(ctx, out.LocalPreviewSVGAssetID)
		out.RemotePreviewSVGAvailable = out.RemotePreviewSVGAssetID != "" && v.HasLocalAsset(ctx, out.RemotePreviewSVGAssetID)
	}
	return out
}

func fileBlobMeta(node *vault.Node) *FileBlobMeta {
	if node == nil || node.Blob == nil {
		return nil
	}
	return &FileBlobMeta{
		Filename:  node.Blob.Filename,
		MimeType:  node.Blob.MimeType,
		AssetID:   node.Blob.AssetID,
		SHA256:    node.Blob.AssetID,
		ByteSize:  node.Blob.ByteSize,
		UpdatedAt: node.UpdatedAt,
	}
}

func buildFileConflictDetail(ctx context.Context, v *vault.Vault, eng *websync.Engine, local, remote *vault.Node, tier websync.ConflictTier, c websync.Conflict) *FileConflictDetail {
	out := &FileConflictDetail{
		Local:  fileBlobMeta(local),
		Remote: fileBlobMeta(remote),
	}
	if local != nil {
		out.LocalAnnotationsAssetID = local.AnnotationsAssetID
	}
	if remote != nil {
		out.RemoteAnnotationsAssetID = remote.AnnotationsAssetID
	}
	if local != nil && remote != nil {
		out.BlobConflict = nodeBlobAssetID(local) != nodeBlobAssetID(remote)
		out.AnnotationsConflict = local.AnnotationsAssetID != remote.AnnotationsAssetID
	}
	out.AnnotationsOnly = (c.AnnotationsOnly || tier == websync.ConflictTierPDFAnnotations || (out.AnnotationsConflict && !out.BlobConflict && (isPDFNode(local) || isPDFNode(remote)))) && !out.BlobConflict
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
	if v == nil || node == nil || strings.TrimSpace(node.AnnotationsAssetID) == "" {
		return nil
	}
	_, data, err := v.ReadAssetBytes(ctx, node.AnnotationsAssetID)
	if err != nil {
		return nil
	}
	return data
}

// readNodeAnnotationBytesEnsured downloads a remote annotations sidecar when it
// is not yet local so conflict detail/merge can inspect both sides.
func readNodeAnnotationBytesEnsured(ctx context.Context, v *vault.Vault, eng *websync.Engine, node *vault.Node) []byte {
	if v == nil || node == nil || strings.TrimSpace(node.AnnotationsAssetID) == "" {
		return nil
	}
	if data := readNodeAnnotationBytes(ctx, v, node); data != nil {
		return data
	}
	if eng == nil || v.HasLocalAsset(ctx, node.AnnotationsAssetID) {
		return nil
	}
	if _, err := eng.FetchAsset(ctx, node.AnnotationsAssetID, nil); err == nil {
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
	// from the staged remote envelope + fetched remote assets.
	if action == ConflictActionSaveAsCopy {
		if detail.Remote == nil || c.RemoteDeleted {
			return nil, ErrConflictActionRequired
		}
		if err := fetchRemoteNodeAssets(ctx, v, eng, detail.Remote); err != nil {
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
		if err := fetchRemoteNodeAssets(ctx, v, eng, detail.Remote); err != nil {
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
		if err := fetchRemoteNodeAssets(ctx, v, eng, detail.Remote); err != nil {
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
			resolved, aerr := v.ApplyResolvedNode(ctx, c.NodeID, resolvedInputFromLocal(detail.Local, req.Kdoc))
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
		resolved, aerr := v.ApplyResolvedNode(ctx, c.NodeID, resolvedInputFromLocal(detail.Local, req.Kdoc))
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

	var inputKdoc map[string]any
	var inputBlob *vault.NodeBlob
	var inputAnnotations *string
	annotationsOnlyMerge := detail.DocType == vault.DocTypeFile && detail.File != nil && detail.File.AnnotationsOnly && !detail.File.BlobConflict
	if annotationsOnlyMerge && action == ConflictActionMerge {
		merged, mergeErr := resolvePDFAnnotationsMerge(ctx, v, detail, req)
		if mergeErr != nil {
			return nil, mergeErr
		}
		inputAnnotations = &merged
	} else if detail.ContentConflict {
		switch detail.DocType {
		case vault.DocTypeKDoc:
			if req.Kdoc == nil {
				return nil, ErrMergedKDocRequired
			}
			inputKdoc = req.Kdoc
		case vault.DocTypeMarkdown:
			if req.MarkdownText == nil {
				return nil, ErrMergedMarkdownRequired
			}
			filename, mediaType := "merged.md", "text/markdown"
			if local != nil && local.Blob != nil {
				if strings.TrimSpace(local.Blob.Filename) != "" {
					filename = local.Blob.Filename
				}
				if strings.TrimSpace(local.Blob.MimeType) != "" {
					mediaType = local.Blob.MimeType
				}
			}
			rec, serr := v.StoreBlobAsset(ctx, filename, mediaType, []byte(*req.MarkdownText))
			if serr != nil {
				return nil, serr
			}
			inputBlob = &vault.NodeBlob{
				AssetID:  rec.SHA256,
				Filename: filename,
				MimeType: rec.MediaType,
				ByteSize: rec.ByteSize,
			}
		default:
			return nil, ErrConflictActionRequired
		}
	} else if detail.DocType == vault.DocTypeKDoc {
		inputKdoc = req.Kdoc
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
		Title:              titleNode.Title,
		ParentID:           parentID,
		SortOrder:          sortNode.SortOrder,
		Tags:               append([]string(nil), tagsNode.Tags...),
		DeletedAt:          deletedAt,
		DeletedBatchID:     deletedBatch,
		Kdoc:               inputKdoc,
		Blob:               inputBlob,
		AnnotationsAssetID: inputAnnotations,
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

func fetchRemoteNodeAssets(ctx context.Context, v *vault.Vault, eng *websync.Engine, remote *vault.Node) error {
	if remote == nil {
		return nil
	}
	seen := make(map[string]bool)
	for {
		refs := v.NodeReferencedAssetIDs(remote)
		progressed := false
		for _, rawID := range refs {
			sha, err := vault.NormalizeAssetSHA256(rawID)
			if err != nil || seen[sha] {
				continue
			}
			seen[sha] = true
			progressed = true
			if v.HasLocalAsset(ctx, sha) {
				continue
			}
			if _, err := eng.FetchAsset(ctx, sha, nil); err != nil {
				return fmt.Errorf("app: fetch remote asset %s: %w", sha, err)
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
		Kind:               remote.Kind,
		DocType:            remote.EffectiveDocType(),
		Title:              fmt.Sprintf("%s (conflict %s)", strings.TrimSpace(remote.Title), now.UTC().Format("20060102-150405")),
		Tags:               append([]string(nil), remote.Tags...),
		Kdoc:               remote.Kdoc,
		PreviewSVGAssetID:  remote.PreviewSVGAssetID,
		PreviewPNGAssetID:  remote.PreviewPNGAssetID,
		WidthPx:            remote.WidthPx,
		HeightPx:           remote.HeightPx,
		AnnotationsAssetID: remote.AnnotationsAssetID,
	}
	if remote.ParentID != nil {
		p := *remote.ParentID
		input.ParentID = &p
	}
	if remote.Blob != nil {
		blob := *remote.Blob
		input.Blob = &blob
	}
	if len(remote.EmbeddedDrawings) > 0 {
		input.EmbeddedDrawings = make(map[string]vault.EmbeddedDrawing, len(remote.EmbeddedDrawings))
		for k, drw := range remote.EmbeddedDrawings {
			input.EmbeddedDrawings[k] = drw
		}
	}
	node, err := v.CreateNode(ctx, input)
	if err != nil && input.ParentID != nil && (errors.Is(err, vault.ErrParentNotFound) || errors.Is(err, vault.ErrParentDeleted)) {
		// Remote parent may not exist/deleted locally; fall back to vault root.
		input.ParentID = nil
		return v.CreateNode(ctx, input)
	}
	return node, err
}

func resolvedInputFromLocal(local *vault.Node, kdoc map[string]any) vault.ResolvedNodeInput {
	in := vault.ResolvedNodeInput{
		Title:     local.Title,
		SortOrder: local.SortOrder,
		Tags:      append([]string(nil), local.Tags...),
		Kdoc:      kdoc,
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
	return in
}
