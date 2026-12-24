package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/egoist/mygo"
	"github.com/jacktea/gota/internal/vault"
)

// ReplaceDocumentOptions mirrors KdocEditorHandle.replaceDocument options so
// remote hot refresh can preserve selection and suppress update loops.
type ReplaceDocumentOptions struct {
	PreserveSelection bool `json:"preserveSelection"`
	AddToHistory      bool `json:"addToHistory"`
	EmitUpdate        bool `json:"emitUpdate"`
}

// PluginFlushPayload carries a structured dirty payload produced by a
// Document Plugin flush/probe. Kind is one of "kdoc", "markdown_text",
// "drawing_bundle", or "pdf_annotations".
type PluginFlushPayload struct {
	Kind           string         `json:"kind"`
	Kdoc           map[string]any `json:"kdoc,omitempty"`
	MarkdownText   string         `json:"markdown_text,omitempty"`
	DrawingBundle  map[string]any `json:"drawing_bundle,omitempty"`
	PDFAnnotations map[string]any `json:"pdf_annotations,omitempty"`
}

// PluginDirtyPayload is an alias for the structured payload returned on dirty
// probes and flush requests.
type PluginDirtyPayload = PluginFlushPayload

// ActiveNodePayload is the format-agnostic payload Go pushes into the single
// reused WebView when a tab is opened/activated or a view mode changes. It
// carries the Document Type descriptor, payload/sidecars/meta references,
// anchor, conflict payloads, and inline view content loaded from objects/.
type ActiveNodePayload struct {
	HasDocument      bool                       `json:"has_document"`
	TabID            string                     `json:"tab_id"`
	DocID            string                     `json:"doc_id"`
	Title            string                     `json:"title"`
	DocType          string                     `json:"doc_type,omitempty"`
	MimeType         string                     `json:"mime_type,omitempty"`
	Filename         string                     `json:"filename,omitempty"`
	ObjectID         string                     `json:"object_id,omitempty"`
	ObjectURL        string                     `json:"object_url,omitempty"`
	ObjectReady      bool                       `json:"object_ready"`
	Payload          *vault.ObjectRef           `json:"payload,omitempty"`
	Sidecars         map[string]vault.ObjectRef `json:"sidecars,omitempty"`
	Meta             map[string]any             `json:"meta,omitempty"`
	Anchor           string                     `json:"anchor,omitempty"`
	ViewMode         TabViewMode                `json:"view_mode"`
	ScrollTop        float64                    `json:"scroll_top"`
	Page             int                        `json:"page,omitempty"`
	Zoom             float64                    `json:"zoom,omitempty"`
	ViewState        map[string]any             `json:"view_state,omitempty"`
	Rev              int64                      `json:"rev"`
	ContentHash      string                     `json:"content_hash"`
	Kdoc             map[string]any             `json:"kdoc,omitempty"`
	MarkdownText     string                     `json:"markdown_text,omitempty"`
	SchemaJSON       string                     `json:"schema_json,omitempty"`
	FileCard         *FileCardInfo              `json:"file_card,omitempty"`
	NoTextLayer      bool                       `json:"no_text_layer,omitempty"`
	ExtractionNotice string                     `json:"extraction_notice,omitempty"`
	FocusTitle       bool                       `json:"focus_title,omitempty"`
	Replace          *ReplaceDocumentOptions    `json:"replace,omitempty"`
	ConflictMerge    *ConflictMergePayload      `json:"conflict_merge,omitempty"`
	ProposalMerge    *ProposalMergePayload      `json:"proposal_merge,omitempty"`
}

// EditorBuffer is the synchronous snapshot returned by the frontend dirty
// buffer probe. Dirty is only cleared after Go persists and calls AckSaved.
type EditorBuffer struct {
	DocID        string              `json:"doc_id"`
	DocType      string              `json:"doc_type,omitempty"`
	Dirty        bool                `json:"dirty"`
	EditSeq      int64               `json:"edit_seq"`
	ScrollTop    float64             `json:"scroll_top"`
	Page         int                 `json:"page,omitempty"`
	Zoom         float64             `json:"zoom,omitempty"`
	ViewState    map[string]any      `json:"view_state,omitempty"`
	Rev          int64               `json:"rev"`
	Kdoc         map[string]any      `json:"kdoc,omitempty"`
	DirtyPayload *PluginFlushPayload `json:"dirty_payload,omitempty"`
	// Convenience aliases accepted from plugins in addition to DirtyPayload.
	Payload        *PluginFlushPayload `json:"payload,omitempty"`
	MarkdownText   string              `json:"markdown_text,omitempty"`
	DrawingBundle  map[string]any      `json:"drawing_bundle,omitempty"`
	PDFAnnotations map[string]any      `json:"pdf_annotations,omitempty"`
}

// EffectiveDirtyPayload returns the structured dirty payload reported by the
// plugin, accepting both the canonical dirty_payload field and convenience
// top-level fields.
func (b EditorBuffer) EffectiveDirtyPayload() *PluginFlushPayload {
	if b.DirtyPayload != nil {
		return b.DirtyPayload
	}
	if b.Payload != nil {
		return b.Payload
	}
	if b.MarkdownText != "" {
		return &PluginFlushPayload{Kind: "markdown_text", MarkdownText: b.MarkdownText}
	}
	if len(b.DrawingBundle) > 0 {
		return &PluginFlushPayload{Kind: "drawing_bundle", DrawingBundle: b.DrawingBundle}
	}
	if len(b.PDFAnnotations) > 0 {
		return &PluginFlushPayload{Kind: "pdf_annotations", PDFAnnotations: b.PDFAnnotations}
	}
	return nil
}

// PluginDirtySnapshot describes the live dirty state of any Document Plugin.
type PluginDirtySnapshot = EditorBuffer

// FlushResult reports the outcome of a synchronous flush of the editor buffer.
type FlushResult struct {
	DocID       string `json:"doc_id"`
	TabID       string `json:"tab_id,omitempty"`
	DocType     string `json:"doc_type,omitempty"`
	Rev         int64  `json:"rev"`
	ContentHash string `json:"content_hash"`
	Saved       bool   `json:"saved"`
	Dirty       bool   `json:"dirty"`
}

// DirtyBufferStatus is the result of probing the WebView's live dirty state
// without mutating or clearing it.
type DirtyBufferStatus struct {
	DocID            string              `json:"doc_id"`
	TabID            string              `json:"tab_id"`
	DocType          string              `json:"doc_type,omitempty"`
	Dirty            bool                `json:"dirty"`
	EditSeq          int64               `json:"edit_seq"`
	ScrollTop        float64             `json:"scroll_top"`
	Page             int                 `json:"page,omitempty"`
	Zoom             float64             `json:"zoom,omitempty"`
	ViewState        map[string]any      `json:"view_state,omitempty"`
	Rev              int64               `json:"rev"`
	RuntimeAvailable bool                `json:"runtime_available"`
	Kdoc             map[string]any      `json:"kdoc,omitempty"`
	DirtyPayload     *PluginFlushPayload `json:"dirty_payload,omitempty"`
}

// PluginRuntime is the format-agnostic host port over the single reused
// WebView Document Plugin host. Production uses PageEditorRuntime; tests
// inject a fake implementation.
type PluginRuntime interface {
	Probe(ctx context.Context) (EditorBuffer, error)
	ApplyDocument(ctx context.Context, doc ActiveNodePayload) error
	AckSaved(ctx context.Context, docID string, editSeq, rev int64, contentHash string) error
	Clear(ctx context.Context) error
}

// EditorRuntime is retained as the backward-compatible alias for PluginRuntime.
type EditorRuntime = PluginRuntime

// PluginFlushRuntime is optionally implemented by runtimes that can asynchronously
// prepare structured flush payloads (for example, drawing SVG/PNG snapshots)
// before Go persists them. FlushActive prefers Flush over Probe when available.
type PluginFlushRuntime interface {
	Flush(ctx context.Context) (EditorBuffer, error)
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

// Flush calls window.__gotaHost.flush() when available (awaiting async plugin
// payload preparation) and falls back to the synchronous probe otherwise.
func (r *PageEditorRuntime) Flush(ctx context.Context) (EditorBuffer, error) {
	raw, err := r.eval(ctx, `
const host = window.__gotaHost;
if (!host) {
  throw new Error("gota editor host bridge is not ready");
}
if (typeof host.flush === "function") {
  return await host.flush();
}
if (typeof host.probe === "function") {
  return host.probe();
}
throw new Error("gota editor host bridge is not ready");
`)
	if err != nil {
		return EditorBuffer{}, fmt.Errorf("desktop: flush editor buffer: %w", err)
	}
	if raw == nil {
		return EditorBuffer{}, errors.New("desktop: flush editor buffer returned no value")
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return EditorBuffer{}, fmt.Errorf("desktop: encode editor flush: %w", err)
	}
	var buf EditorBuffer
	if err := json.Unmarshal(encoded, &buf); err != nil {
		return EditorBuffer{}, fmt.Errorf("desktop: decode editor flush: %w", err)
	}
	return buf, nil
}

// ApplyDocument replaces the editor document inside the reused editor instance.
func (r *PageEditorRuntime) ApplyDocument(ctx context.Context, doc ActiveNodePayload) error {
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
func (r *PageEditorRuntime) RefreshDocument(ctx context.Context, doc ActiveNodePayload) error {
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

// ScrollToAnchor asks the frontend active Document Plugin to jump to a generic
// anchor (page_N / slide_N / sec_N / block id).
func (r *PageEditorRuntime) ScrollToAnchor(ctx context.Context, anchor string, highlightMs int) (bool, error) {
	idJSON, err := json.Marshal(anchor)
	if err != nil {
		return false, fmt.Errorf("desktop: encode anchor: %w", err)
	}
	raw, err := r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (!host) return false;
if (typeof host.scrollToAnchor === "function") return host.scrollToAnchor(%s, { highlightMs: %d });
if (typeof host.scrollToBlock === "function") return host.scrollToBlock(%s, { highlightMs: %d });
return false;
`, idJSON, highlightMs, idJSON, highlightMs))
	if err != nil {
		return false, fmt.Errorf("desktop: scroll to anchor: %w", err)
	}
	if ok, isBool := raw.(bool); isBool {
		return ok, nil
	}
	return false, nil
}

// ConflictMergeState is the frontend-computed merge result for a content conflict.
type ConflictMergeState struct {
	ConflictID           string            `json:"conflict_id"`
	Decisions            map[string]string `json:"decisions"`
	MergedKdoc           map[string]any    `json:"merged_kdoc,omitempty"`
	MergedText           *string           `json:"merged_text,omitempty"`
	MergedPDFAnnotations map[string]any    `json:"merged_pdf_annotations,omitempty"`
	AnnotationChoices    map[string]string `json:"annotation_choices,omitempty"`
	Error                string            `json:"error,omitempty"`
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
	MergedText *string           `json:"merged_text,omitempty"`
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

// MarkdownModeRuntime is optionally implemented by runtimes that support
// switching the Markdown document plugin between source, split, and read modes.
type MarkdownModeRuntime interface {
	SetMarkdownMode(ctx context.Context, mode string) error
}

// SetMarkdownMode switches the active Markdown plugin view mode.
func (r *PageEditorRuntime) SetMarkdownMode(ctx context.Context, mode string) error {
	modeJSON, err := json.Marshal(mode)
	if err != nil {
		return fmt.Errorf("desktop: encode markdown mode: %w", err)
	}
	_, err = r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (!host || typeof host.setMarkdownMode !== "function") return false;
return host.setMarkdownMode(%s);
`, modeJSON))
	return err
}

// PDFExportRuntime is optionally implemented by runtimes that support
// triggering annotated PDF export from the native toolbar.
type PDFExportRuntime interface {
	ExportAnnotatedPDF(ctx context.Context) error
}

// ExportAnnotatedPDF triggers annotated PDF export inside the active PDF plugin.
func (r *PageEditorRuntime) ExportAnnotatedPDF(ctx context.Context) error {
	_, err := r.eval(ctx, `
const host = window.__gotaHost;
if (!host || typeof host.exportAnnotatedPDF !== "function") return false;
return host.exportAnnotatedPDF();
`)
	return err
}

// TitleUpdateRuntime is optionally implemented by runtimes that can sync a
// renamed node's title into the active plugin's in-WebView title bar.
type TitleUpdateRuntime interface {
	UpdateTitle(ctx context.Context, title string) error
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

// UpdateTitle notifies the active frontend plugin that the node title changed.
func (r *PageEditorRuntime) UpdateTitle(ctx context.Context, title string) error {
	titleJSON, err := json.Marshal(title)
	if err != nil {
		return fmt.Errorf("desktop: encode title: %w", err)
	}
	if _, err := r.eval(ctx, fmt.Sprintf(`
const host = window.__gotaHost;
if (host && typeof host.updateTitle === "function") {
  host.updateTitle(%s);
}
return true;
`, titleJSON)); err != nil {
		return fmt.Errorf("desktop: update editor title: %w", err)
	}
	return nil
}
