package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

// DefaultAutosaveDelay is the editor idle debounce before persisting drafts.
const DefaultAutosaveDelay = 800 * time.Millisecond

// TabViewMode identifies the active view rendered in the single reused WebView.
type TabViewMode string

const (
	TabViewView     TabViewMode = "view"
	TabViewConflict TabViewMode = "conflict"
	// Legacy aliases retained for backward compatibility with editor/diff callers.
	TabViewEditor TabViewMode = TabViewView
	TabViewDiff   TabViewMode = TabViewConflict
)

// NormalizeTabViewMode accepts the canonical view/conflict modes and the
// legacy editor/diff aliases, returning the canonical mode or an error.
func NormalizeTabViewMode(mode TabViewMode) (TabViewMode, error) {
	switch strings.ToLower(strings.TrimSpace(string(mode))) {
	case "view", "editor", "":
		if strings.TrimSpace(string(mode)) == "" {
			return "", fmt.Errorf("desktop: invalid tab view mode %q", mode)
		}
		return TabViewView, nil
	case "conflict", "diff":
		return TabViewConflict, nil
	default:
		return "", fmt.Errorf("desktop: invalid tab view mode %q", mode)
	}
}

// IsConflict reports whether the mode renders the conflict/merge view.
func (m TabViewMode) IsConflict() bool {
	return m == TabViewConflict
}

// TabInfo is the IPC/UI-facing metadata for one open document tab.
type TabInfo struct {
	ID          string      `json:"id"`
	DocID       string      `json:"doc_id"`
	Title       string      `json:"title"`
	DocType     string      `json:"doc_type,omitempty"`
	MimeType    string      `json:"mime_type,omitempty"`
	Filename    string      `json:"filename,omitempty"`
	ObjectID    string      `json:"object_id,omitempty"`
	ObjectReady bool        `json:"object_ready"`
	ViewMode    TabViewMode `json:"view_mode"`
	ScrollTop   float64     `json:"scroll_top"`
	Page        int         `json:"page,omitempty"`
	Zoom        float64     `json:"zoom,omitempty"`
	Dirty       bool        `json:"dirty"`
	Rev         int64       `json:"rev"`
	ContentHash string      `json:"content_hash"`
	Active      bool        `json:"active"`
}

type tabRecord struct {
	ID                string
	DocID             string
	Title             string
	DocType           string
	MimeType          string
	Filename          string
	ObjectID          string
	ObjectReady       bool
	Anchor            string
	ViewMode          TabViewMode
	ScrollTop         float64
	ViewState         map[string]any
	Dirty             bool
	Rev               int64
	ContentHash       string
	notifyGen         uint64
	pendingFocusTitle bool
}

func cloneObjectRef(ref *vault.ObjectRef) *vault.ObjectRef {
	if ref == nil {
		return nil
	}
	cp := *ref
	cp.Meta = vault.CloneMeta(ref.Meta)
	return &cp
}

func tabMetadataForNode(v *vault.Vault, node *vault.Node) (docType, mimeType, filename, objectID string, objectReady bool) {
	if node == nil || node.Kind != vault.NodeKindDocument {
		return "", "", "", "", true
	}
	docType = string(node.EffectiveDocType())
	mimeType = vault.NodeMimeType(node)
	if node.Payload != nil {
		filename = node.Payload.Filename
		objectID = node.Payload.ObjectID
	}
	if v != nil {
		objectReady = v.NodeObjectReady(node)
	} else {
		objectReady = true
	}
	return docType, mimeType, filename, objectID, objectReady
}

func applyTabNodeMetadata(rec *tabRecord, v *vault.Vault, node *vault.Node) {
	if rec == nil || node == nil {
		return
	}
	rec.Title = node.Title
	rec.Rev = node.Rev
	rec.ContentHash = node.ContentHash
	rec.DocType, rec.MimeType, rec.Filename, rec.ObjectID, rec.ObjectReady = tabMetadataForNode(v, node)
}

func tabIDForDoc(docID string) string {
	return "tab_" + docID
}

func tabInfosEqual(a, b []TabInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].DocID != b[i].DocID || a[i].Title != b[i].Title ||
			a[i].DocType != b[i].DocType || a[i].MimeType != b[i].MimeType ||
			a[i].Filename != b[i].Filename || a[i].ObjectID != b[i].ObjectID ||
			a[i].ObjectReady != b[i].ObjectReady || a[i].ViewMode != b[i].ViewMode ||
			a[i].ScrollTop != b[i].ScrollTop || a[i].Page != b[i].Page || a[i].Zoom != b[i].Zoom ||
			a[i].Dirty != b[i].Dirty ||
			a[i].Rev != b[i].Rev || a[i].ContentHash != b[i].ContentHash ||
			a[i].Active != b[i].Active {
			return false
		}
	}
	return true
}

func cloneViewState(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func viewStateInt(state map[string]any, key string) int {
	if state == nil {
		return 0
	}
	switch v := state[key].(type) {
	case float64:
		return int(v)
	case float32:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case int32:
		return int(v)
	}
	return 0
}

func viewStateFloat(state map[string]any, key string) float64 {
	if state == nil {
		return 0
	}
	switch v := state[key].(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case int32:
		return float64(v)
	}
	return 0
}

func (t *tabRecord) info(activeID string) TabInfo {
	return TabInfo{
		ID:          t.ID,
		DocID:       t.DocID,
		Title:       t.Title,
		DocType:     t.DocType,
		MimeType:    t.MimeType,
		Filename:    t.Filename,
		ObjectID:    t.ObjectID,
		ObjectReady: t.ObjectReady,
		ViewMode:    t.ViewMode,
		ScrollTop:   t.ScrollTop,
		Page:        viewStateInt(t.ViewState, "page"),
		Zoom:        viewStateFloat(t.ViewState, "zoom"),
		Dirty:       t.Dirty,
		Rev:         t.Rev,
		ContentHash: t.ContentHash,
		Active:      t.ID == activeID,
	}
}

func normalizeMarkdownMode(raw any) string {
	s, ok := raw.(string)
	if !ok {
		return "split"
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "source", "split", "read":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return "split"
	}
}

func (st *ShellState) tabsSnapshotLocked() ([]TabInfo, string, string) {
	out := make([]TabInfo, 0, len(st.tabs))
	mdMode := "split"
	for _, t := range st.tabs {
		out = append(out, t.info(st.activeTabID))
		if t.ID == st.activeTabID && t.DocType == string(vault.DocTypeMarkdown) {
			mdMode = normalizeMarkdownMode(t.ViewState["mode"])
		}
	}
	return out, st.activeTabID, mdMode
}

func (st *ShellState) publishTabs() {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	snapshot, activeID, mdMode := st.tabsSnapshotLocked()
	st.tabMu.Unlock()
	st.publish(func() {
		st.Tabs.Set(snapshot)
		st.ActiveTabID.Set(activeID)
		if st.MarkdownMode != nil {
			st.MarkdownMode.Set(mdMode)
		}
	})
}

func (st *ShellState) publishTabsAndSelect(docID string) {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	snapshot, activeID, mdMode := st.tabsSnapshotLocked()
	st.tabMu.Unlock()
	st.publish(func() {
		st.Tabs.Set(snapshot)
		st.ActiveTabID.Set(activeID)
		if st.MarkdownMode != nil {
			st.MarkdownMode.Set(mdMode)
		}
		if docID != "" {
			st.SelectedNodeID.Set(docID)
		}
	})
}

func (st *ShellState) findTabByIDLocked(id string) *tabRecord {
	for _, t := range st.tabs {
		if t.ID == id || t.DocID == id {
			return t
		}
	}
	return nil
}

func (st *ShellState) findTabByDocLocked(docID string) *tabRecord {
	for _, t := range st.tabs {
		if t.DocID == docID {
			return t
		}
	}
	return nil
}

func (st *ShellState) findTabCopyByIDLocked(id string) *tabRecord {
	t := st.findTabByIDLocked(id)
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func (st *ShellState) findTabCopyByDocLocked(docID string) *tabRecord {
	t := st.findTabByDocLocked(docID)
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func (st *ShellState) activeTabCopyLocked() *tabRecord {
	if st.activeTabID == "" {
		return nil
	}
	t := st.findTabByIDLocked(st.activeTabID)
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// emptyDocumentContentHash caches the canonical hash of vault.EmptyDocument()
// so a single empty editor paragraph created by normalizeKdocForEditor is not
// falsely treated as an unsaved mutation.
var emptyDocumentContentHash = func() string {
	h, err := vault.ContentHash(vault.EmptyDocument())
	if err != nil {
		return ""
	}
	return h
}()

func isEffectivelyEmptyKdoc(kdoc map[string]any) bool {
	if len(kdoc) == 0 {
		return true
	}
	raw, ok := kdoc["content"]
	if !ok || raw == nil {
		return true
	}
	items, ok := raw.([]any)
	if !ok {
		return false
	}
	if len(items) == 0 {
		return true
	}
	if len(items) != 1 {
		return false
	}
	block, ok := items[0].(map[string]any)
	if !ok || block["type"] != "paragraph" {
		return false
	}
	bc, ok := block["content"]
	if !ok || bc == nil {
		return true
	}
	bItems, ok := bc.([]any)
	return ok && len(bItems) == 0
}

type tabDocumentMeta struct {
	DocType     string
	MimeType    string
	Filename    string
	ObjectID    string
	ObjectReady bool
}

func nodeObjectReady(v *vault.Vault, node *vault.Node) bool {
	if node == nil || node.Kind != vault.NodeKindDocument {
		return false
	}
	if node.Payload == nil || strings.TrimSpace(node.Payload.ObjectID) == "" {
		return false
	}
	if v != nil {
		return v.NodeObjectReady(node)
	}
	return false
}

func tabMetaForNode(v *vault.Vault, node *vault.Node) tabDocumentMeta {
	if node == nil || node.Kind != vault.NodeKindDocument {
		return tabDocumentMeta{}
	}
	docType := string(node.EffectiveDocType())
	meta := tabDocumentMeta{
		DocType:     docType,
		MimeType:    vault.NodeMimeType(node),
		ObjectReady: nodeObjectReady(v, node),
	}
	if node.Payload != nil {
		meta.Filename = node.Payload.Filename
		meta.ObjectID = node.Payload.ObjectID
	}
	return meta
}

func viewStateScrollTop(state map[string]any, fallback float64) float64 {
	if state != nil {
		if raw, ok := state["scrollTop"]; ok {
			switch v := raw.(type) {
			case float64:
				if v >= 0 {
					return v
				}
			case float32:
				if v >= 0 {
					return float64(v)
				}
			case int:
				if v >= 0 {
					return float64(v)
				}
			case int64:
				if v >= 0 {
					return float64(v)
				}
			}
		}
	}
	return fallback
}

// applyViewState merges a plugin's arbitrary view state (scrollTop/page/zoom/etc)
// into a tab record, keeping the legacy ScrollTop field synchronized.
func (t *tabRecord) applyViewState(viewState map[string]any, scrollTop float64, hasScroll bool) {
	if len(viewState) > 0 {
		if t.ViewState == nil {
			t.ViewState = make(map[string]any, len(viewState))
		}
		for k, v := range viewState {
			t.ViewState[k] = v
		}
	}
	if hasScroll {
		if scrollTop < 0 {
			scrollTop = 0
		}
		t.ScrollTop = scrollTop
		if t.ViewState == nil {
			t.ViewState = map[string]any{}
		}
		t.ViewState["scrollTop"] = scrollTop
		return
	}
	t.ScrollTop = viewStateScrollTop(viewState, t.ScrollTop)
	if len(viewState) > 0 && t.ViewState == nil {
		t.ViewState = map[string]any{"scrollTop": t.ScrollTop}
	}
}

func effectiveViewState(buf EditorBuffer) map[string]any {
	vs := cloneViewState(buf.ViewState)
	ensure := func() {
		if vs == nil {
			vs = map[string]any{}
		}
	}
	if _, ok := vs["scrollTop"]; !ok {
		ensure()
		if buf.ScrollTop < 0 {
			vs["scrollTop"] = float64(0)
		} else {
			vs["scrollTop"] = buf.ScrollTop
		}
	}
	if buf.Page != 0 {
		ensure()
		if _, ok := vs["page"]; !ok {
			vs["page"] = float64(buf.Page)
		}
	}
	if buf.Zoom != 0 {
		ensure()
		if _, ok := vs["zoom"]; !ok {
			vs["zoom"] = buf.Zoom
		}
	}
	return vs
}

func (st *ShellState) updateTabViewStateFromBufferLocked(tabID string, buf EditorBuffer) {
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	rec := st.findTabByIDLocked(tabID)
	if rec == nil {
		return
	}
	if buf.DocID != "" && buf.DocID != rec.DocID {
		return
	}
	vs := effectiveViewState(buf)
	rec.applyViewState(vs, buf.ScrollTop, buf.ScrollTop >= 0)
}

// kdocDiffersFromBaseline reports whether the live editor KDoc differs from
// the tab's last-persisted content_hash baseline (detects unsignaled mutations
// even when the frontend dirty flag is false).
func kdocDiffersFromBaseline(kdoc map[string]any, baselineContentHash string) bool {
	if len(kdoc) == 0 {
		return false
	}
	if baselineContentHash != "" && baselineContentHash == emptyDocumentContentHash && isEffectivelyEmptyKdoc(kdoc) {
		return false
	}
	liveHash, err := vault.ContentHash(kdoc)
	if err != nil {
		return true
	}
	if baselineContentHash == "" {
		return liveHash != ""
	}
	return liveHash != baselineContentHash
}

func (st *ShellState) autosaveStopLocked() {
	st.autosaveGen++
	if st.autosaveTimer != nil {
		st.autosaveTimer.Stop()
		st.autosaveTimer = nil
	}
	st.autosaveDocID = ""
}

// SetPluginRuntime attaches the WebView Document Plugin runtime used for dirty
// probes, flush, and view-state persistence.
func (st *ShellState) SetPluginRuntime(rt PluginRuntime) {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	st.editorRuntime = rt
	st.tabMu.Unlock()
}

// PluginRuntime returns the currently installed Document Plugin runtime, if any.
func (st *ShellState) PluginRuntime() PluginRuntime {
	if st == nil {
		return nil
	}
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	return st.editorRuntime
}

// SetEditorRuntime retains the legacy alias for SetPluginRuntime.
func (st *ShellState) SetEditorRuntime(rt EditorRuntime) {
	st.SetPluginRuntime(rt)
}

// EditorRuntime returns the currently installed editor runtime, if any.
func (st *ShellState) EditorRuntime() EditorRuntime {
	return st.PluginRuntime()
}

// SetAutosaveDelay overrides the editor autosave debounce (primarily for tests).
func (st *ShellState) SetAutosaveDelay(delay time.Duration) {
	if st == nil {
		return
	}
	if delay <= 0 {
		delay = DefaultAutosaveDelay
	}
	st.tabMu.Lock()
	st.autosaveDelay = delay
	st.tabMu.Unlock()
}

func (st *ShellState) autosaveDelayValue() time.Duration {
	if st.autosaveDelay <= 0 {
		return DefaultAutosaveDelay
	}
	return st.autosaveDelay
}

func (st *ShellState) dispatchTabAction(fn func()) {
	if st == nil || fn == nil {
		return
	}
	// Native UI actions may synchronously evaluate the WebView editor runtime and
	// must never block the UI thread. Dispatch uniformly off-thread for every
	// runtime (including none/in-memory); callers synchronize on observable shell
	// state rather than relying on runtime type inspection.
	go fn()
}

// HasOpenTabs reports whether any document tab is open.
func (st *ShellState) HasOpenTabs() bool {
	if st == nil {
		return false
	}
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	return len(st.tabs) > 0
}

// ListTabs returns a snapshot of open tabs.
func (st *ShellState) ListTabs(_ context.Context) ([]TabInfo, error) {
	if st == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	snapshot, _, _ := st.tabsSnapshotLocked()
	return snapshot, nil
}

// OpenTab opens a document in a tab, activating it. Switching away from the
// currently active tab synchronously flushes pending edits first.
func (st *ShellState) OpenTab(ctx context.Context, docID string) (TabInfo, error) {
	return st.openTabInternal(ctx, docID, false)
}

func (st *ShellState) openTabInternal(ctx context.Context, docID string, focusTitle bool) (TabInfo, error) {
	return st.openTabInternalWithAnchor(ctx, docID, focusTitle, "")
}

func (st *ShellState) openTabInternalWithAnchor(ctx context.Context, docID string, focusTitle bool, anchor string) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	docID = strings.TrimSpace(docID)
	v := st.app.ActiveVault()
	if v == nil {
		err := app.ErrNoActiveVault
		st.setStatusError(err)
		return TabInfo{}, err
	}
	node, err := v.GetNode(ctx, docID)
	if err != nil {
		st.setStatusError(err)
		return TabInfo{}, err
	}
	return st.openTabForNode(ctx, node, focusTitle, anchor)
}

func (st *ShellState) openTabForNode(ctx context.Context, node *vault.Node, focusTitle bool, anchor string) (TabInfo, error) {
	if node.Kind != vault.NodeKindDocument {
		err := vault.ErrNotDocument
		st.setStatusError(err)
		return TabInfo{}, err
	}
	if node.IsDeleted() {
		err := vault.ErrNodeDeleted
		st.setStatusError(err)
		return TabInfo{}, err
	}
	docID := node.ID
	v := st.app.ActiveVault()

	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if active != nil && active.DocID == docID {
		if active.Anchor != anchor {
			st.tabMu.Lock()
			if rec := st.findTabByIDLocked(active.ID); rec != nil {
				rec.Anchor = anchor
			}
			st.tabMu.Unlock()
			_ = st.applyActiveRuntime(ctx)
		}
		return st.tabInfoCopy(active.ID), nil
	}
	if active != nil {
		if _, err := st.flushActiveLocked(ctx); err != nil {
			return TabInfo{}, err
		}
	}

	st.tabMu.Lock()
	rec := st.findTabByDocLocked(docID)
	if rec == nil {
		rec = &tabRecord{
			ID:                tabIDForDoc(docID),
			DocID:             docID,
			Anchor:            anchor,
			ViewMode:          TabViewView,
			pendingFocusTitle: focusTitle,
		}
		applyTabNodeMetadata(rec, v, node)
		st.tabs = append(st.tabs, rec)
	} else {
		applyTabNodeMetadata(rec, v, node)
		rec.Anchor = anchor
		rec.Dirty = false
		if focusTitle {
			rec.pendingFocusTitle = true
		}
	}
	st.activeTabID = rec.ID
	st.autosaveStopLocked()
	info := rec.info(st.activeTabID)
	st.tabMu.Unlock()

	st.clearAISelectionForDoc(docID)
	st.syncDocTitleForTab(docID, info.Title)
	st.publishTabsAndSelect(docID)
	if err := st.applyActiveRuntime(ctx); err != nil {
		st.setStatusError(err)
		return info, err
	}
	return info, nil
}

func (st *ShellState) tabInfoCopy(id string) TabInfo {
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	if t := st.findTabByIDLocked(id); t != nil {
		return t.info(st.activeTabID)
	}
	return TabInfo{}
}

// ActivateTab switches the active tab after synchronously flushing the
// outgoing tab (and its scroll position).
func (st *ShellState) ActivateTab(ctx context.Context, tabID string) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	tab := st.findTabCopyByIDLocked(tabID)
	activeID := st.activeTabID
	st.tabMu.Unlock()
	if tab == nil {
		err := fmt.Errorf("desktop: tab %q not found", tabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	if tab.ID == activeID {
		return tab.info(activeID), nil
	}
	if active := st.tabInfoActive(); active != nil {
		if _, err := st.flushActiveLocked(ctx); err != nil {
			return TabInfo{}, err
		}
	}

	st.tabMu.Lock()
	rec := st.findTabByIDLocked(tab.ID)
	if rec == nil {
		st.tabMu.Unlock()
		err := fmt.Errorf("desktop: tab %q not found", tabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	st.activeTabID = rec.ID
	st.autosaveStopLocked()
	rec.Dirty = false
	info := rec.info(st.activeTabID)
	st.tabMu.Unlock()

	st.clearAISelectionForDoc(info.DocID)
	st.syncDocTitleForTab(info.DocID, info.Title)
	st.publishTabsAndSelect(info.DocID)
	if err := st.applyActiveRuntime(ctx); err != nil {
		st.setStatusError(err)
		return info, err
	}
	return info, nil
}

func (st *ShellState) tabInfoActive() *TabInfo {
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	t := st.activeTabCopyLocked()
	if t == nil {
		return nil
	}
	info := t.info(st.activeTabID)
	return &info
}

// CloseTab closes a tab, flushing first when it is the active tab. Closing the
// active tab activates the right neighbor (or left when at the end).
func (st *ShellState) CloseTab(ctx context.Context, tabID string) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	idx := -1
	for i, t := range st.tabs {
		if t.ID == tabID || t.DocID == tabID {
			idx = i
			break
		}
	}
	if idx < 0 {
		st.tabMu.Unlock()
		err := fmt.Errorf("desktop: tab %q not found", tabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	closingID := st.tabs[idx].ID
	closingActive := st.activeTabID == closingID
	st.tabMu.Unlock()

	if closingActive {
		if _, err := st.flushActiveLocked(ctx); err != nil {
			return TabInfo{}, err
		}
	}

	st.tabMu.Lock()
	idx = -1
	for i, t := range st.tabs {
		if t.ID == closingID {
			idx = i
			break
		}
	}
	if idx < 0 {
		st.tabMu.Unlock()
		return TabInfo{}, nil
	}
	st.tabs = append(st.tabs[:idx], st.tabs[idx+1:]...)
	var nextInfo *TabInfo
	if closingActive {
		st.autosaveStopLocked()
		if len(st.tabs) == 0 {
			st.activeTabID = ""
		} else {
			nextIdx := idx
			if nextIdx >= len(st.tabs) {
				nextIdx = len(st.tabs) - 1
			}
			st.activeTabID = st.tabs[nextIdx].ID
			ni := st.tabs[nextIdx].info(st.activeTabID)
			nextInfo = &ni
		}
	}
	st.tabMu.Unlock()

	if !closingActive {
		st.publishTabs()
		return TabInfo{}, nil
	}
	if nextInfo == nil {
		st.clearAISelectionForDoc("")
		st.syncDocTitleForTab("", "")
		st.publishTabs()
		if rt := st.EditorRuntime(); rt != nil {
			if err := rt.Clear(ctx); err != nil {
				st.setStatusError(err)
				return TabInfo{}, err
			}
		}
		return TabInfo{}, nil
	}
	st.clearAISelectionForDoc(nextInfo.DocID)
	st.syncDocTitleForTab(nextInfo.DocID, nextInfo.Title)
	st.publishTabsAndSelect(nextInfo.DocID)
	if err := st.applyActiveRuntime(ctx); err != nil {
		st.setStatusError(err)
		return *nextInfo, err
	}
	return *nextInfo, nil
}

// CloseActiveTab closes the currently active tab, if any.
func (st *ShellState) CloseActiveTab(ctx context.Context) (TabInfo, error) {
	if st == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	st.tabMu.Lock()
	activeID := st.activeTabID
	st.tabMu.Unlock()
	if activeID == "" {
		return TabInfo{}, nil
	}
	return st.CloseTab(ctx, activeID)
}

// CloseAllTabs closes every open tab after synchronously flushing the active tab.
func (st *ShellState) CloseAllTabs(ctx context.Context) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	hasTabs := len(st.tabs) > 0
	hasActive := st.activeTabID != ""
	st.tabMu.Unlock()
	if !hasTabs {
		return nil
	}
	if hasActive {
		if _, err := st.flushActiveLocked(ctx); err != nil {
			return err
		}
	}

	st.tabMu.Lock()
	st.tabs = nil
	st.activeTabID = ""
	st.autosaveStopLocked()
	st.tabMu.Unlock()

	st.clearAISelectionForDoc("")
	st.syncDocTitleForTab("", "")
	st.publishFileCard(nil)
	st.publishTabs()
	if rt := st.EditorRuntime(); rt != nil {
		if err := rt.Clear(ctx); err != nil {
			st.setStatusError(err)
			return err
		}
	}
	return nil
}

// CloseOtherTabs closes every tab except keepTabID, activating keepTabID if it
// is not already active and flushing the outgoing active tab first.
func (st *ShellState) CloseOtherTabs(ctx context.Context, keepTabID string) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	keep := st.findTabCopyByIDLocked(keepTabID)
	activeID := st.activeTabID
	st.tabMu.Unlock()
	if keep == nil {
		err := fmt.Errorf("desktop: tab %q not found", keepTabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	needSwitch := activeID != keep.ID
	if needSwitch && activeID != "" {
		if _, err := st.flushActiveLocked(ctx); err != nil {
			return TabInfo{}, err
		}
	}

	st.tabMu.Lock()
	rec := st.findTabByIDLocked(keep.ID)
	if rec == nil {
		st.tabMu.Unlock()
		err := fmt.Errorf("desktop: tab %q not found", keepTabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	st.tabs = []*tabRecord{rec}
	st.activeTabID = rec.ID
	if needSwitch {
		st.autosaveStopLocked()
		rec.Dirty = false
	}
	info := rec.info(st.activeTabID)
	st.tabMu.Unlock()

	if needSwitch {
		st.clearAISelectionForDoc(info.DocID)
		st.syncDocTitleForTab(info.DocID, info.Title)
		st.publishTabsAndSelect(info.DocID)
		if err := st.applyActiveRuntime(ctx); err != nil {
			st.setStatusError(err)
			return info, err
		}
		return info, nil
	}
	st.publishTabs()
	return info, nil
}

// NewDocumentTab creates a new untitled document at the vault root and opens
// it in a tab (used by the Mod-t shortcut and the tab bar "+" button).
func (st *ShellState) NewDocumentTab(ctx context.Context) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	if st.app.ActiveVault() == nil {
		err := app.ErrNoActiveVault
		st.setStatusError(err)
		return TabInfo{}, err
	}
	return st.CreateUntitledDocument(ctx, "")
}

// SetTabViewMode switches a tab between editor and diff views, synchronously
// flushing the active tab before the switch.
func (st *ShellState) SetTabViewMode(ctx context.Context, tabID string, mode TabViewMode) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	normalizedMode, err := NormalizeTabViewMode(mode)
	if err != nil {
		st.setStatusError(err)
		return TabInfo{}, err
	}
	mode = normalizedMode
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	tab := st.findTabCopyByIDLocked(tabID)
	activeID := st.activeTabID
	st.tabMu.Unlock()
	if tab == nil {
		err := fmt.Errorf("desktop: tab %q not found", tabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	if tab.ViewMode == mode {
		return tab.info(activeID), nil
	}
	if tab.ID == activeID {
		if _, err := st.flushActiveLocked(ctx); err != nil {
			return TabInfo{}, err
		}
	}

	st.tabMu.Lock()
	rec := st.findTabByIDLocked(tab.ID)
	if rec == nil {
		st.tabMu.Unlock()
		err := fmt.Errorf("desktop: tab %q not found", tabID)
		st.setStatusError(err)
		return TabInfo{}, err
	}
	rec.ViewMode = mode
	info := rec.info(st.activeTabID)
	st.tabMu.Unlock()
	st.publishTabs()

	if tab.ID == activeID {
		if err := st.applyActiveRuntime(ctx); err != nil {
			st.setStatusError(err)
			return info, err
		}
	}
	return info, nil
}

// ToggleActiveTabView flips the active tab between editor and diff views.
func (st *ShellState) ToggleActiveTabView(ctx context.Context) (TabInfo, error) {
	if st == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	st.tabMu.Lock()
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if active == nil {
		return TabInfo{}, nil
	}
	next := TabViewConflict
	if active.ViewMode == TabViewConflict {
		next = TabViewView
	}
	return st.SetTabViewMode(ctx, active.ID, next)
}

// UpdateTabScroll records the live scroll offset for a document tab without
// triggering a native re-render per scroll event.
func (st *ShellState) UpdateTabScroll(_ context.Context, docID string, scrollTop float64) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	if scrollTop < 0 {
		scrollTop = 0
	}
	st.tabMu.Lock()
	if rec := st.findTabByDocLocked(strings.TrimSpace(docID)); rec != nil {
		rec.applyViewState(nil, scrollTop, true)
	}
	st.tabMu.Unlock()
	return nil
}

// UpdateTabViewState persists arbitrary plugin view state (scrollTop/page/zoom/mode).
func (st *ShellState) UpdateTabViewState(_ context.Context, docID string, viewState map[string]any) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	trimmedDocID := strings.TrimSpace(docID)
	var activeMode string
	var syncMode bool
	st.tabMu.Lock()
	if rec := st.findTabByDocLocked(trimmedDocID); rec != nil {
		rec.applyViewState(viewState, rec.ScrollTop, false)
		if rec.ID == st.activeTabID && rec.DocType == string(vault.DocTypeMarkdown) {
			if _, hasMode := viewState["mode"]; hasMode {
				activeMode = normalizeMarkdownMode(rec.ViewState["mode"])
				syncMode = true
			}
		}
	}
	st.tabMu.Unlock()
	if syncMode && st.MarkdownMode != nil {
		st.publish(func() {
			st.MarkdownMode.Set(activeMode)
		})
	}
	return nil
}

// NotifyEditorDirty records frontend input and (re)schedules the debounce timer.
func (st *ShellState) NotifyEditorDirty(_ context.Context, docID string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	docID = strings.TrimSpace(docID)
	st.tabMu.Lock()
	tab := st.activeTabCopyLocked()
	if tab == nil {
		st.tabMu.Unlock()
		return nil
	}
	if docID != "" && tab.DocID != docID {
		st.tabMu.Unlock()
		return nil
	}
	rec := st.findTabByIDLocked(tab.ID)
	if rec == nil {
		st.tabMu.Unlock()
		return nil
	}
	wasDirty := rec.Dirty
	rec.Dirty = true
	rec.notifyGen++
	delay := st.autosaveDelayValue()
	st.autosaveGen++
	gen := st.autosaveGen
	if st.autosaveTimer != nil {
		st.autosaveTimer.Stop()
	}
	scheduledDocID := rec.DocID
	st.autosaveDocID = scheduledDocID
	st.autosaveTimer = time.AfterFunc(delay, func() {
		st.runAutosave(gen, scheduledDocID)
	})
	st.tabMu.Unlock()
	if !wasDirty {
		st.publishTabs()
	}
	return nil
}

func (st *ShellState) runAutosave(gen uint64, docID string) {
	st.tabMu.Lock()
	if st.autosaveGen != gen {
		st.tabMu.Unlock()
		return
	}
	st.autosaveTimer = nil
	st.autosaveDocID = ""
	st.tabMu.Unlock()
	_, _ = st.FlushDocument(context.Background(), docID)
}

func bufferHasEditorContent(buf EditorBuffer) bool {
	return buf.Dirty || len(buf.Kdoc) > 0 || payloadHasContent(buf.EffectiveDirtyPayload())
}

func payloadHasContent(p *PluginFlushPayload) bool {
	if p == nil {
		return false
	}
	return p.Kind != "" || len(p.Kdoc) > 0 || p.MarkdownText != "" ||
		len(p.DrawingBundle) > 0 || len(p.PDFAnnotations) > 0
}

func probeRuntimeBuffer(ctx context.Context, rt PluginRuntime) (EditorBuffer, error) {
	if rt == nil {
		return EditorBuffer{}, errors.New("desktop: editor runtime unavailable")
	}
	if fr, ok := rt.(PluginFlushRuntime); ok {
		return fr.Flush(ctx)
	}
	return rt.Probe(ctx)
}

// ProbeDirtyBuffer reads the live WebView plugin dirty buffer without clearing
// it. If the runtime is unavailable and a tab may be dirty, it returns an error
// instead of reporting clean.
func (st *ShellState) ProbeDirtyBuffer(ctx context.Context) (DirtyBufferStatus, error) {
	if st == nil {
		return DirtyBufferStatus{}, errors.New("desktop: missing shell state")
	}
	st.tabMu.Lock()
	rt := st.editorRuntime
	tab := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if tab == nil {
		return DirtyBufferStatus{}, nil
	}
	docType := tab.DocType
	if docType == "" {
		docType = string(vault.DocTypeKDoc)
	}
	status := DirtyBufferStatus{
		DocID:            tab.DocID,
		TabID:            tab.ID,
		DocType:          docType,
		Rev:              tab.Rev,
		ViewState:        cloneViewState(tab.ViewState),
		RuntimeAvailable: rt != nil,
	}
	if rt == nil {
		status.Dirty = tab.Dirty
		if tab.Dirty {
			err := errors.New("desktop: editor runtime unavailable while tab dirty")
			st.setStatusError(err)
			return status, err
		}
		return status, nil
	}
	buf, err := rt.Probe(ctx)
	if err != nil {
		st.setStatusError(err)
		return status, err
	}
	if buf.DocID != "" && buf.DocID != tab.DocID && bufferHasEditorContent(buf) {
		err := fmt.Errorf("desktop: editor buffer doc %q does not match active tab doc %q", buf.DocID, tab.DocID)
		st.setStatusError(err)
		return status, err
	}
	if buf.DocType != "" {
		status.DocType = buf.DocType
	}
	payload := buf.EffectiveDirtyPayload()
	kdoc := buf.Kdoc
	if len(kdoc) == 0 && payload != nil && len(payload.Kdoc) > 0 {
		kdoc = payload.Kdoc
	}
	unsignaledChange := false
	if docType == string(vault.DocTypeKDoc) {
		unsignaledChange = kdocDiffersFromBaseline(kdoc, tab.ContentHash)
	}
	effectiveDirty := buf.Dirty || unsignaledChange || payloadHasContent(payload)
	status.Dirty = effectiveDirty
	status.EditSeq = buf.EditSeq
	status.ScrollTop = buf.ScrollTop
	status.Page = buf.Page
	status.Zoom = buf.Zoom
	if vs := effectiveViewState(buf); len(vs) > 0 {
		status.ViewState = vs
		status.Page = viewStateInt(vs, "page")
		status.Zoom = viewStateFloat(vs, "zoom")
	}
	if buf.Rev > 0 {
		status.Rev = buf.Rev
	}
	status.Kdoc = kdoc
	status.DirtyPayload = payload
	st.updateTabViewStateFromBufferLocked(tab.ID, buf)
	if effectiveDirty && !tab.Dirty {
		st.tabMu.Lock()
		if rec := st.findTabByIDLocked(tab.ID); rec != nil {
			rec.Dirty = true
		}
		st.tabMu.Unlock()
		st.publishTabs()
	}
	return status, nil
}

// FlushActive synchronously probes the WebView buffer and persists dirty edits.
func (st *ShellState) FlushActive(ctx context.Context) (FlushResult, error) {
	if st == nil {
		return FlushResult{}, errors.New("desktop: missing shell state")
	}
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()
	return st.flushActiveLocked(ctx)
}

// FlushDocument flushes a specific document. If the document is not active, it
// never reports dirty inactive state as clean.
func (st *ShellState) FlushDocument(ctx context.Context, docID string) (FlushResult, error) {
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return st.FlushActive(ctx)
	}
	if st == nil {
		return FlushResult{}, errors.New("desktop: missing shell state")
	}
	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()
	st.tabMu.Lock()
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if active == nil || active.DocID != docID {
		st.tabMu.Lock()
		tab := st.findTabCopyByDocLocked(docID)
		st.tabMu.Unlock()
		if tab == nil {
			return FlushResult{DocID: docID}, nil
		}
		if tab.Dirty {
			err := fmt.Errorf("desktop: document %s has unsaved changes but is not active", docID)
			st.setStatusError(err)
			return FlushResult{DocID: docID, TabID: tab.ID, DocType: tab.DocType, Rev: tab.Rev, ContentHash: tab.ContentHash, Dirty: true}, err
		}
		return FlushResult{DocID: docID, TabID: tab.ID, DocType: tab.DocType, Rev: tab.Rev, ContentHash: tab.ContentHash}, nil
	}
	return st.flushActiveLocked(ctx)
}

func (st *ShellState) flushActiveLocked(ctx context.Context) (FlushResult, error) {
	st.tabMu.Lock()
	st.autosaveStopLocked()
	rt := st.editorRuntime
	tab := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if tab == nil {
		return FlushResult{}, nil
	}
	docType := tab.DocType
	if docType == "" {
		docType = string(vault.DocTypeKDoc)
	}
	startGen := tab.notifyGen
	res := FlushResult{
		DocID:       tab.DocID,
		TabID:       tab.ID,
		DocType:     docType,
		Rev:         tab.Rev,
		ContentHash: tab.ContentHash,
	}
	if rt == nil {
		if tab.Dirty {
			err := errors.New("desktop: editor runtime unavailable while tab has unsaved changes")
			st.setStatusError(err)
			return res, err
		}
		res.Dirty = tab.Dirty
		return res, nil
	}

	buf, err := probeRuntimeBuffer(ctx, rt)
	if err != nil {
		st.setStatusError(err)
		return res, err
	}
	if buf.DocID != "" && buf.DocID != tab.DocID && bufferHasEditorContent(buf) {
		err := fmt.Errorf("desktop: editor buffer doc %q does not match active tab doc %q", buf.DocID, tab.DocID)
		st.setStatusError(err)
		return res, err
	}

	st.tabMu.Lock()
	if rec := st.findTabByIDLocked(tab.ID); rec != nil && (buf.DocID == "" || buf.DocID == tab.DocID) {
		rec.applyViewState(effectiveViewState(buf), buf.ScrollTop, buf.ScrollTop >= 0)
	}
	tabNow := st.findTabCopyByIDLocked(tab.ID)
	st.tabMu.Unlock()

	payload := buf.EffectiveDirtyPayload()
	kdoc := buf.Kdoc
	if len(kdoc) == 0 && payload != nil && len(payload.Kdoc) > 0 {
		kdoc = payload.Kdoc
	}
	unsignaledChange := false
	if docType == string(vault.DocTypeKDoc) {
		unsignaledChange = kdocDiffersFromBaseline(kdoc, tab.ContentHash)
	}
	effectiveDirty := buf.Dirty || unsignaledChange || payloadHasContent(payload)
	if !effectiveDirty {
		changed := false
		st.tabMu.Lock()
		if rec := st.findTabByIDLocked(tab.ID); rec != nil {
			if rec.notifyGen == startGen && rec.Dirty {
				rec.Dirty = false
				changed = true
			}
			tabNow = func() *tabRecord { cp := *rec; return &cp }()
		}
		st.tabMu.Unlock()
		if changed {
			st.publishTabs()
		}
		if tabNow != nil {
			res.Rev = tabNow.Rev
			res.ContentHash = tabNow.ContentHash
			res.Dirty = tabNow.Dirty
		}
		return res, nil
	}

	var node *vault.Node
	if docType == string(vault.DocTypeKDoc) {
		if len(kdoc) == 0 {
			err := errors.New("desktop: dirty editor buffer has no document content")
			st.setStatusError(err)
			return res, err
		}
		node, err = st.app.UpdateDocument(ctx, tab.DocID, kdoc)
	} else {
		node, err = st.savePluginPayloadLocked(ctx, tab, buf, payload)
	}
	if err != nil {
		if errors.Is(err, vault.ErrNodeDeleted) || errors.Is(err, vault.ErrNotFound) {
			st.removeTabsForDeletedNodes(ctx, []string{tab.DocID})
			return FlushResult{DocID: tab.DocID, TabID: tab.ID}, nil
		}
		st.setStatusError(err)
		return res, err
	}
	res.Rev = node.Rev
	res.ContentHash = node.ContentHash
	res.Saved = true

	st.tabMu.Lock()
	if rec := st.findTabByIDLocked(tab.ID); rec != nil {
		rec.Rev = node.Rev
		rec.ContentHash = node.ContentHash
		rec.Title = node.Title
		meta := tabMetaForNode(st.app.ActiveVault(), node)
		rec.DocType = meta.DocType
		rec.MimeType = meta.MimeType
		rec.Filename = meta.Filename
		rec.ObjectID = meta.ObjectID
		rec.ObjectReady = meta.ObjectReady
		if buf.DocID == "" || buf.DocID == tab.DocID {
			rec.applyViewState(effectiveViewState(buf), buf.ScrollTop, buf.ScrollTop >= 0)
		}
		if rec.notifyGen == startGen {
			rec.Dirty = false
		} else {
			rec.Dirty = true
			res.Dirty = true
		}
	}
	st.tabMu.Unlock()
	st.publishTabs()

	if err := rt.AckSaved(ctx, tab.DocID, buf.EditSeq, node.Rev, node.ContentHash); err != nil {
		st.tabMu.Lock()
		if rec := st.findTabByIDLocked(tab.ID); rec != nil {
			rec.Dirty = true
		}
		st.tabMu.Unlock()
		st.publishTabs()
		st.setStatusError(err)
		return res, err
	}
	if err := st.refresh(ctx, "", ""); err != nil {
		st.setStatusError(err)
		return res, err
	}
	return res, nil
}

func drawingSchemaBytesFromBundle(bundle map[string]any) ([]byte, error) {
	if raw, ok := bundle["schema_json"].(string); ok && strings.TrimSpace(raw) != "" {
		return []byte(raw), nil
	}
	if schema, ok := bundle["view_schema"]; ok && schema != nil {
		data, err := json.Marshal(schema)
		if err != nil {
			return nil, fmt.Errorf("desktop: encode drawing view_schema: %w", err)
		}
		return data, nil
	}
	return nil, errors.New("desktop: drawing bundle missing schema_json/view_schema")
}

func intFromBundle(bundle map[string]any, key string) int {
	switch v := bundle[key].(type) {
	case float64:
		return int(v)
	case float32:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

// savePluginPayloadLocked persists structured dirty payloads for non-KDoc
// Document Types through the active vault. KDoc keeps using UpdateDocument.
func (st *ShellState) savePluginPayloadLocked(ctx context.Context, tab *tabRecord, _ EditorBuffer, payload *PluginFlushPayload) (*vault.Node, error) {
	v := st.app.ActiveVault()
	if v == nil {
		return nil, app.ErrNoActiveVault
	}
	if payload == nil {
		return nil, errors.New("desktop: dirty plugin buffer has no payload")
	}
	docType := tab.DocType
	if docType == "" {
		docType = string(vault.DocTypeKDoc)
	}
	switch docType {
	case string(vault.DocTypeMarkdown):
		kind := payload.Kind
		if kind == "" {
			kind = "markdown_text"
		}
		if kind != "markdown_text" {
			return nil, fmt.Errorf("desktop: unsupported markdown payload kind %q", kind)
		}
		expectedRev := tab.Rev
		if expectedRev <= 0 {
			if node, gerr := v.GetNode(ctx, tab.DocID); gerr == nil && node != nil {
				expectedRev = node.Rev
			}
		}
		if expectedRev <= 0 {
			return nil, fmt.Errorf("desktop: markdown document %s has no revision", tab.DocID)
		}
		return v.UpdateMarkdownTextIfRev(ctx, tab.DocID, expectedRev, payload.MarkdownText)
	case string(vault.DocTypeDrawing):
		kind := payload.Kind
		if kind == "" {
			kind = "drawing_bundle"
		}
		if kind != "drawing_bundle" {
			return nil, fmt.Errorf("desktop: unsupported drawing payload kind %q", kind)
		}
		bundle := payload.DrawingBundle
		if len(bundle) == 0 {
			return nil, errors.New("desktop: drawing bundle is empty")
		}
		schemaData, err := drawingSchemaBytesFromBundle(bundle)
		if err != nil {
			return nil, err
		}
		var svgData []byte
		if svg, ok := bundle["preview_svg"].(string); ok && strings.TrimSpace(svg) != "" {
			svgData = []byte(svg)
		}
		var pngData []byte
		if rawPNG, ok := bundle["preview_png_base64"].(string); ok && strings.TrimSpace(rawPNG) != "" {
			decoded, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(rawPNG))
			if derr != nil {
				return nil, fmt.Errorf("desktop: decode drawing preview_png_base64: %w", derr)
			}
			pngData = decoded
		}
		width := intFromBundle(bundle, "width_px")
		height := intFromBundle(bundle, "height_px")
		title := ""
		if rawTitle, ok := bundle["title"].(string); ok {
			title = strings.TrimSpace(rawTitle)
		}
		if title == "" {
			title = tab.Title
		}
		return st.app.SaveDrawingDocument(ctx, tab.DocID, vault.DrawingBundle{
			SchemaData: schemaData,
			SVGData:    svgData,
			PNGData:    pngData,
			Title:      title,
			WidthPx:    width,
			HeightPx:   height,
		})
	case string(vault.DocTypeFile):
		kind := payload.Kind
		if kind == "" {
			kind = "pdf_annotations"
		}
		if kind != "pdf_annotations" {
			return nil, fmt.Errorf("desktop: unsupported file payload kind %q", kind)
		}
		data, err := json.Marshal(payload.PDFAnnotations)
		if err != nil {
			return nil, fmt.Errorf("desktop: encode pdf annotations: %w", err)
		}
		rec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", data)
		if err != nil {
			return nil, err
		}
		return v.UpdateObjectDocument(ctx, tab.DocID, vault.ObjectDocumentUpdate{
			SetSidecars: map[string]vault.ObjectRef{
				vault.SidecarAnnotations: {
					ObjectID: rec.SHA256,
					Filename: "annotations.json",
					MimeType: "application/json",
					ByteSize: rec.ByteSize,
				},
			},
		})
	default:
		return nil, fmt.Errorf("desktop: unsupported document type %q for plugin flush", docType)
	}
}

// OnWindowBlur synchronously flushes pending editor edits when the window loses focus.
func (st *ShellState) OnWindowBlur(ctx context.Context) (FlushResult, error) {
	return st.FlushActive(ctx)
}

// GetActiveDocument returns the active tab's persisted document payload for the
// frontend startup/sync path.
func (st *ShellState) GetActiveDocument(ctx context.Context) (ActiveNodePayload, error) {
	if st == nil || st.app == nil {
		return ActiveNodePayload{}, errors.New("desktop: missing shell state")
	}
	st.tabMu.Lock()
	tab := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if tab == nil {
		return ActiveNodePayload{}, nil
	}
	doc, err := st.buildActiveDocument(ctx, tab)
	if err != nil {
		st.setStatusError(err)
		return ActiveNodePayload{}, err
	}
	st.publishTabs()
	return doc, nil
}

func (st *ShellState) buildActiveDocument(ctx context.Context, tab *tabRecord) (ActiveNodePayload, error) {
	v := st.app.ActiveVault()
	if v == nil {
		return ActiveNodePayload{}, app.ErrNoActiveVault
	}
	node, err := v.GetNode(ctx, tab.DocID)
	if err != nil {
		return ActiveNodePayload{}, err
	}
	if node.IsDeleted() {
		return ActiveNodePayload{}, vault.ErrNodeDeleted
	}
	if node.Kind != vault.NodeKindDocument {
		return ActiveNodePayload{}, vault.ErrNotDocument
	}
	focusTitle := false
	meta := tabMetaForNode(v, node)
	docType := meta.DocType
	if docType == "" {
		docType = string(vault.DocTypeKDoc)
	}
	objectID := ""
	blobURL := ""
	if node.Payload != nil {
		objectID = node.Payload.ObjectID
		if objectID != "" {
			blobURL = "mygo://asset/" + objectID
		}
	}
	st.tabMu.Lock()
	if rec := st.findTabByIDLocked(tab.ID); rec != nil {
		applyTabNodeMetadata(rec, v, node)
		if rec.pendingFocusTitle {
			focusTitle = true
			rec.pendingFocusTitle = false
		}
		cp := *rec
		tab = &cp
	}
	st.tabMu.Unlock()
	var fileCard *FileCardInfo
	noTextLayer := false
	extractionNotice := ""
	if isGenericFileCardNode(node) {
		fc := st.fileCardForNode(ctx, v, node)
		fileCard = &fc
	}
	if vault.IsPDFNode(node) {
		if meta, merr := v.DocumentExtractionMeta(ctx, node.ID); merr == nil && meta.NoTextLayer {
			noTextLayer = true
			extractionNotice = vault.PDFNoTextLayerNotice
		}
	}
	viewState := cloneViewState(tab.ViewState)
	if len(viewState) > 0 {
		viewState["scrollTop"] = tab.ScrollTop
	}
	var kdoc map[string]any
	if docType == string(vault.DocTypeKDoc) && v != nil && meta.ObjectReady {
		if k, kerr := v.ReadNodeKDoc(node); kerr == nil {
			kdoc = k
		}
	}
	var markdownText string
	if docType == string(vault.DocTypeMarkdown) && node.Payload != nil && meta.ObjectReady && v != nil {
		if _, data, rerr := v.ReadObjectBytes(ctx, node.Payload.ObjectID); rerr == nil {
			markdownText = string(data)
		}
	}
	var schemaJSON string
	if docType == string(vault.DocTypeDrawing) && node.Payload != nil && meta.ObjectReady && v != nil {
		if _, data, rerr := v.ReadObjectBytes(ctx, node.Payload.ObjectID); rerr == nil {
			schemaJSON = string(data)
		}
	}
	return ActiveNodePayload{
		HasDocument:      true,
		TabID:            tab.ID,
		DocID:            tab.DocID,
		Title:            tab.Title,
		DocType:          docType,
		MimeType:         meta.MimeType,
		Filename:         meta.Filename,
		ObjectID:         objectID,
		ObjectURL:        blobURL,
		ObjectReady:      meta.ObjectReady,
		Payload:          cloneObjectRef(node.Payload),
		Sidecars:         vault.CloneSidecars(node.Sidecars),
		Meta:             vault.CloneMeta(node.Meta),
		Anchor:           tab.Anchor,
		ViewMode:         tab.ViewMode,
		ScrollTop:        tab.ScrollTop,
		Page:             viewStateInt(tab.ViewState, "page"),
		Zoom:             viewStateFloat(tab.ViewState, "zoom"),
		ViewState:        viewState,
		Rev:              tab.Rev,
		ContentHash:      tab.ContentHash,
		Kdoc:             kdoc,
		MarkdownText:     markdownText,
		SchemaJSON:       schemaJSON,
		FileCard:         fileCard,
		NoTextLayer:      noTextLayer,
		ExtractionNotice: extractionNotice,
		FocusTitle:       focusTitle,
	}, nil
}

func (st *ShellState) applyActiveRuntime(ctx context.Context) error {
	if st == nil || st.app == nil {
		return nil
	}
	st.tabMu.Lock()
	rt := st.editorRuntime
	tab := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if tab == nil {
		st.publishFileCard(nil)
		if rt != nil {
			return rt.Clear(ctx)
		}
		return nil
	}
	doc, err := st.buildActiveDocument(ctx, tab)
	if err != nil {
		return err
	}
	st.publishFileCard(doc.FileCard)
	if rt != nil {
		if err := rt.ApplyDocument(ctx, doc); err != nil {
			return err
		}
	}
	if doc.FileCard != nil {
		st.scheduleFileCardIndexRefresh(tab.DocID)
	}
	st.publishTabs()
	return nil
}

func (st *ShellState) resetTabs(ctx context.Context) {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	st.tabs = nil
	st.activeTabID = ""
	st.autosaveStopLocked()
	rt := st.editorRuntime
	st.tabMu.Unlock()
	st.syncDocTitleForTab("", "")
	st.publishFileCard(nil)
	st.publishTabs()
	if rt != nil {
		_ = rt.Clear(ctx)
	}
}

// syncRenamedTab keeps open tab metadata and the editor header title aligned
// when a node is renamed from any surface (tree, header input, MCP, or dialog).
func (st *ShellState) syncRenamedTab(docID, title string, rev int64) {
	if st == nil || docID == "" {
		return
	}
	changed := false
	isActive := false
	st.tabMu.Lock()
	if rec := st.findTabByDocLocked(docID); rec != nil {
		if rec.Title != title || (rev > 0 && rec.Rev != rev) {
			rec.Title = title
			if rev > 0 {
				rec.Rev = rev
			}
			changed = true
		}
		isActive = st.activeTabID == rec.ID
	}
	rt := st.editorRuntime
	st.tabMu.Unlock()
	if changed {
		st.publishTabs()
	}
	if isActive {
		staleInput := st.DocTitleInput.Peek()
		st.docTitleMu.Lock()
		matchesDoc := st.docTitleDocID == docID
		hasPendingTimer := st.docTitleTimer != nil
		var syncGen uint64
		if matchesDoc {
			st.docTitleLastApplied = title
			if !hasPendingTimer {
				st.docTitleGen++
				syncGen = st.docTitleGen
				st.docTitleSyncPending = true
				st.docTitleStaleInput = staleInput
			}
		}
		st.docTitleMu.Unlock()
		if matchesDoc && !hasPendingTimer {
			st.publish(func() {
				st.docTitleMu.Lock()
				if syncGen != st.docTitleGen || st.docTitleDocID != docID {
					st.docTitleMu.Unlock()
					return
				}
				st.docTitleSyncPending = false
				st.docTitleStaleInput = ""
				st.docTitleMu.Unlock()
				if st.DocTitleInput.Peek() != title {
					st.DocTitleInput.Set(title)
				}
			})
		}
		if tr, ok := rt.(TitleUpdateRuntime); ok {
			st.dispatchTabAction(func() {
				st.tabMu.Lock()
				cur := st.activeTabCopyLocked()
				st.tabMu.Unlock()
				if cur == nil || cur.DocID != docID || cur.Title != title {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = tr.UpdateTitle(ctx, title)
			})
		}
	}
}

// removeTabsForDeletedNodes drops tabs referencing soft-deleted or missing
// nodes without attempting to flush them to disk.
func (st *ShellState) removeTabsForDeletedNodes(ctx context.Context, nodeIDs []string) {
	if st == nil || len(nodeIDs) == 0 {
		return
	}
	drop := make(map[string]struct{}, len(nodeIDs))
	for _, id := range nodeIDs {
		if id != "" {
			drop[id] = struct{}{}
		}
	}
	if len(drop) == 0 {
		return
	}

	st.tabMu.Lock()
	removedAny := false
	removedActive := false
	activeIdx := -1
	nextTabs := make([]*tabRecord, 0, len(st.tabs))
	for i, t := range st.tabs {
		if _, shouldDrop := drop[t.DocID]; shouldDrop {
			removedAny = true
			if t.ID == st.activeTabID {
				removedActive = true
				activeIdx = len(nextTabs)
			}
			continue
		}
		_ = i
		nextTabs = append(nextTabs, t)
	}
	if !removedAny {
		st.tabMu.Unlock()
		return
	}
	st.tabs = nextTabs
	var nextInfo *TabInfo
	if removedActive {
		st.autosaveStopLocked()
		if len(st.tabs) == 0 {
			st.activeTabID = ""
		} else {
			if activeIdx >= len(st.tabs) {
				activeIdx = len(st.tabs) - 1
			}
			st.activeTabID = st.tabs[activeIdx].ID
			ni := st.tabs[activeIdx].info(st.activeTabID)
			nextInfo = &ni
		}
	}
	st.tabMu.Unlock()

	if !removedActive {
		st.publishTabs()
		return
	}
	if nextInfo == nil {
		st.clearAISelectionForDoc("")
		st.syncDocTitleForTab("", "")
		st.publishTabs()
		if rt := st.EditorRuntime(); rt != nil {
			_ = rt.Clear(ctx)
		}
		return
	}
	st.clearAISelectionForDoc(nextInfo.DocID)
	st.syncDocTitleForTab(nextInfo.DocID, nextInfo.Title)
	st.publishTabsAndSelect(nextInfo.DocID)
	_ = st.applyActiveRuntime(ctx)
}

// OpenTreeDocument opens a document node from the native tree in a tab and
// keeps SelectedNodeID in sync.
func (st *ShellState) OpenTreeDocument(ctx context.Context, docID string) {
	st.SelectNode(docID)
	if _, err := st.OpenTab(ctx, docID); err != nil {
		var vErr *vault.ValidationError
		if !errors.As(err, &vErr) {
			st.setStatusError(err)
		}
	}
}

// ActivateTabFromUI is the native UI click handler for a tab.
func (st *ShellState) ActivateTabFromUI(tabID string) {
	st.dispatchTabAction(func() {
		_, _ = st.ActivateTab(context.Background(), tabID)
	})
}

// CloseTabFromUI is the native UI close-button handler for a tab.
func (st *ShellState) CloseTabFromUI(tabID string) {
	st.dispatchTabAction(func() {
		_, _ = st.CloseTab(context.Background(), tabID)
	})
}

// CloseAllTabsFromUI closes all open tabs from the native UI.
func (st *ShellState) CloseAllTabsFromUI() {
	st.dispatchTabAction(func() {
		_ = st.CloseAllTabs(context.Background())
	})
}

// CloseOtherTabsFromUI closes all tabs except keepTabID from the native UI.
func (st *ShellState) CloseOtherTabsFromUI(keepTabID string) {
	st.dispatchTabAction(func() {
		_, _ = st.CloseOtherTabs(context.Background(), keepTabID)
	})
}

// NewDocumentTabFromUI creates and opens a new document tab from the native UI.
func (st *ShellState) NewDocumentTabFromUI() {
	st.dispatchTabAction(func() {
		_, _ = st.NewDocumentTab(context.Background())
	})
}

// ToggleActiveTabViewFromUI flips editor/diff view from the native UI.
func (st *ShellState) ToggleActiveTabViewFromUI() {
	st.dispatchTabAction(func() {
		_, _ = st.ToggleActiveTabView(context.Background())
	})
}
