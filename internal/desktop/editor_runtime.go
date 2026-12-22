package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/egoist/mygo"
)

// ReplaceDocumentOptions mirrors KdocEditorHandle.replaceDocument options so
// remote hot refresh can preserve selection and suppress update loops.
type ReplaceDocumentOptions struct {
	PreserveSelection bool `json:"preserveSelection"`
	AddToHistory      bool `json:"addToHistory"`
	EmitUpdate        bool `json:"emitUpdate"`
}

// ActiveDocument is the payload Go pushes into the single reused WebView when
// a tab is opened/activated or a view mode changes.
type ActiveDocument struct {
	HasDocument   bool                    `json:"has_document"`
	TabID         string                  `json:"tab_id"`
	DocID         string                  `json:"doc_id"`
	Title         string                  `json:"title"`
	ViewMode      TabViewMode             `json:"view_mode"`
	ScrollTop     float64                 `json:"scroll_top"`
	Rev           int64                   `json:"rev"`
	ContentHash   string                  `json:"content_hash"`
	DocType       string                  `json:"doc_type,omitempty"`
	MimeType      string                  `json:"mime_type,omitempty"`
	Filename      string                  `json:"filename,omitempty"`
	BlobAssetID   string                  `json:"blob_asset_id,omitempty"`
	AssetReady    bool                    `json:"asset_ready"`
	Kdoc          map[string]any          `json:"kdoc,omitempty"`
	FileCard      *FileCardInfo           `json:"file_card,omitempty"`
	FocusTitle    bool                    `json:"focus_title,omitempty"`
	Replace       *ReplaceDocumentOptions `json:"replace,omitempty"`
	ConflictMerge *ConflictMergePayload   `json:"conflict_merge,omitempty"`
	ProposalMerge *ProposalMergePayload   `json:"proposal_merge,omitempty"`
}

// EditorBuffer is the synchronous snapshot returned by the frontend dirty
// buffer probe. Dirty is only cleared after Go persists and calls AckSaved.
type EditorBuffer struct {
	DocID     string         `json:"doc_id"`
	Dirty     bool           `json:"dirty"`
	EditSeq   int64          `json:"edit_seq"`
	ScrollTop float64        `json:"scroll_top"`
	Rev       int64          `json:"rev"`
	Kdoc      map[string]any `json:"kdoc,omitempty"`
}

// FlushResult reports the outcome of a synchronous flush of the editor buffer.
type FlushResult struct {
	DocID       string `json:"doc_id"`
	TabID       string `json:"tab_id,omitempty"`
	Rev         int64  `json:"rev"`
	ContentHash string `json:"content_hash"`
	Saved       bool   `json:"saved"`
	Dirty       bool   `json:"dirty"`
}

// DirtyBufferStatus is the result of probing the WebView's live dirty state
// without mutating or clearing it.
type DirtyBufferStatus struct {
	DocID            string         `json:"doc_id"`
	TabID            string         `json:"tab_id"`
	Dirty            bool           `json:"dirty"`
	EditSeq          int64          `json:"edit_seq"`
	ScrollTop        float64        `json:"scroll_top"`
	Rev              int64          `json:"rev"`
	RuntimeAvailable bool           `json:"runtime_available"`
	Kdoc             map[string]any `json:"kdoc,omitempty"`
}

// EditorRuntime is the host port over the single reused WebView editor.
// Production uses PageEditorRuntime; tests inject a fake implementation.
type EditorRuntime interface {
	Probe(ctx context.Context) (EditorBuffer, error)
	ApplyDocument(ctx context.Context, doc ActiveDocument) error
	AckSaved(ctx context.Context, docID string, editSeq, rev int64, contentHash string) error
	Clear(ctx context.Context) error
}

// PageEditorRuntime evaluates the frontend window.__gotaHost contract in a
// mygo page. It is safe to call from any goroutine.
type PageEditorRuntime struct {
	getPage func() *mygo.Page
}

// NewPageEditorRuntime constructs an EditorRuntime bound to a page provider.
func NewPageEditorRuntime(getPage func() *mygo.Page) *PageEditorRuntime {
	return &PageEditorRuntime{getPage: getPage}
}

func (r *PageEditorRuntime) eval(ctx context.Context, code string) (any, error) {
	if r == nil || r.getPage == nil {
		return nil, errors.New("desktop: editor runtime has no page")
	}
	page := r.getPage()
	if page == nil {
		return nil, errors.New("desktop: editor runtime page is unavailable")
	}
	return page.EvalContext(ctx, code)
}

// Probe calls window.__gotaHost.probe() synchronously and decodes the result.
func (r *PageEditorRuntime) Probe(ctx context.Context) (EditorBuffer, error) {
	raw, err := r.eval(ctx, `
const host = window.__gotaHost;
if (!host || typeof host.probe !== "function") {
  throw new Error("gota editor host bridge is not ready");
}
return host.probe();
`)
	if err != nil {
		return EditorBuffer{}, fmt.Errorf("desktop: probe editor buffer: %w", err)
	}
	if raw == nil {
		return EditorBuffer{}, errors.New("desktop: probe editor buffer returned no value")
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return EditorBuffer{}, fmt.Errorf("desktop: encode editor probe: %w", err)
	}
	var buf EditorBuffer
	if err := json.Unmarshal(encoded, &buf); err != nil {
		return EditorBuffer{}, fmt.Errorf("desktop: decode editor probe: %w", err)
	}
	return buf, nil
}

// ApplyDocument replaces the editor document inside the reused editor instance.
func (r *PageEditorRuntime) ApplyDocument(ctx context.Context, doc ActiveDocument) error {
	payload, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("desktop: encode active document: %w", err)
	}
	raw, err := r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (!host || typeof host.applyHostDocument !== "function") {
  throw new Error("gota editor host bridge is not ready");
}
return host.applyHostDocument(%s);
`, payload))
	if err != nil {
		return fmt.Errorf("desktop: apply active document: %w", err)
	}
	if ok, isBool := raw.(bool); isBool && !ok {
		return errors.New("desktop: editor host rejected active document payload")
	}
	return nil
}

// AckSaved notifies the frontend that editSeq has been persisted at rev.
func (r *PageEditorRuntime) AckSaved(ctx context.Context, docID string, editSeq, rev int64, contentHash string) error {
	payload, err := json.Marshal(map[string]any{
		"doc_id":       docID,
		"edit_seq":     editSeq,
		"rev":          rev,
		"content_hash": contentHash,
	})
	if err != nil {
		return fmt.Errorf("desktop: encode save ack: %w", err)
	}
	if _, err := r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (!host || typeof host.ackSaved !== "function") {
  throw new Error("gota editor host bridge is not ready");
}
host.ackSaved(%s);
return true;
`, payload)); err != nil {
		return fmt.Errorf("desktop: ack editor save: %w", err)
	}
	return nil
}

// RefreshDocument hot-refreshes the active editor document after an external
// disk update without adding to history or emitting a save loop.
func (r *PageEditorRuntime) RefreshDocument(ctx context.Context, doc ActiveDocument) error {
	payload, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("desktop: encode refresh document: %w", err)
	}
	raw, err := r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (!host || typeof host.refreshHostDocument !== "function") {
  throw new Error("gota editor host bridge does not support hot refresh");
}
return host.refreshHostDocument(%s);
`, payload))
	if err != nil {
		return fmt.Errorf("desktop: refresh active document: %w", err)
	}
	if ok, isBool := raw.(bool); isBool && !ok {
		return errors.New("desktop: editor host rejected hot refresh")
	}
	return nil
}

// ScrollToBlock asks the frontend editor handle to scroll and highlight a block.
func (r *PageEditorRuntime) ScrollToBlock(ctx context.Context, blockID string, highlightMs int) (bool, error) {
	idJSON, err := json.Marshal(blockID)
	if err != nil {
		return false, fmt.Errorf("desktop: encode block id: %w", err)
	}
	raw, err := r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (!host || typeof host.scrollToBlock !== "function") return false;
return host.scrollToBlock(%s, { highlightMs: %d });
`, idJSON, highlightMs))
	if err != nil {
		return false, fmt.Errorf("desktop: scroll to block: %w", err)
	}
	if ok, isBool := raw.(bool); isBool {
		return ok, nil
	}
	return false, nil
}

// ConflictMergeState is the frontend-computed merge result for a content conflict.
type ConflictMergeState struct {
	ConflictID string            `json:"conflict_id"`
	Decisions  map[string]string `json:"decisions"`
	MergedKdoc map[string]any    `json:"merged_kdoc,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// ConflictMergeRuntime is implemented by runtimes that can compute a merged
// KDoc result from the live KdocDiffView decisions.
type ConflictMergeRuntime interface {
	ProbeConflictMerge(ctx context.Context) (ConflictMergeState, error)
}

// ProbeConflictMerge evaluates the live frontend merge result (decisions +
// merged KDoc or validation error) inside the reused WebView.
func (r *PageEditorRuntime) ProbeConflictMerge(ctx context.Context) (ConflictMergeState, error) {
	raw, err := r.eval(ctx, `
const host = window.__gotaHost;
if (!host || typeof host.getConflictMergeResult !== "function") return null;
return host.getConflictMergeResult();
`)
	if err != nil {
		return ConflictMergeState{}, fmt.Errorf("desktop: probe conflict merge: %w", err)
	}
	if raw == nil {
		return ConflictMergeState{}, errors.New("desktop: conflict merge result unavailable")
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return ConflictMergeState{}, fmt.Errorf("desktop: encode conflict merge state: %w", err)
	}
	var state ConflictMergeState
	if err := json.Unmarshal(encoded, &state); err != nil {
		return ConflictMergeState{}, fmt.Errorf("desktop: decode conflict merge state: %w", err)
	}
	return state, nil
}

// ProposalMergeState is the frontend-computed merge result for a proposal diff.
type ProposalMergeState struct {
	ProposalID string            `json:"proposal_id"`
	Decisions  map[string]string `json:"decisions"`
	MergedKdoc map[string]any    `json:"merged_kdoc,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// ProposalMergeRuntime is implemented by runtimes that can compute a merged
// KDoc from the live proposal KdocDiffView decisions.
type ProposalMergeRuntime interface {
	ProbeProposalMerge(ctx context.Context) (ProposalMergeState, error)
}

// ProbeProposalMerge evaluates the live frontend proposal merge result
// (decisions + merged KDoc or validation error) inside the reused WebView.
func (r *PageEditorRuntime) ProbeProposalMerge(ctx context.Context) (ProposalMergeState, error) {
	raw, err := r.eval(ctx, `
const host = window.__gotaHost;
if (!host || typeof host.getProposalMergeResult !== "function") return null;
return host.getProposalMergeResult();
`)
	if err != nil {
		return ProposalMergeState{}, fmt.Errorf("desktop: probe proposal merge: %w", err)
	}
	if raw == nil {
		return ProposalMergeState{}, errors.New("desktop: proposal merge result unavailable")
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return ProposalMergeState{}, fmt.Errorf("desktop: encode proposal merge state: %w", err)
	}
	var state ProposalMergeState
	if err := json.Unmarshal(encoded, &state); err != nil {
		return ProposalMergeState{}, fmt.Errorf("desktop: decode proposal merge state: %w", err)
	}
	return state, nil
}

// ToggleLinksPanel toggles the backlinks/outlinks side panel inside the WebView.
func (r *PageEditorRuntime) ToggleLinksPanel(ctx context.Context) error {
	_, err := r.eval(ctx, `
const host = window.__gotaHost;
if (!host || typeof host.toggleLinksPanel !== "function") return false;
return host.toggleLinksPanel();
`)
	return err
}

// Clear tells the frontend no document is active in the reused editor.
func (r *PageEditorRuntime) Clear(ctx context.Context) error {
	if _, err := r.eval(ctx, `
const host = window.__gotaHost;
if (host && typeof host.clearDocument === "function") {
  host.clearDocument();
}
return true;
`); err != nil {
		return fmt.Errorf("desktop: clear editor document: %w", err)
	}
	return nil
}
