package desktop

import (
	"context"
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
	TabViewEditor TabViewMode = "editor"
	TabViewDiff   TabViewMode = "diff"
)

// TabInfo is the IPC/UI-facing metadata for one open document tab.
type TabInfo struct {
	ID          string      `json:"id"`
	DocID       string      `json:"doc_id"`
	Title       string      `json:"title"`
	ViewMode    TabViewMode `json:"view_mode"`
	ScrollTop   float64     `json:"scroll_top"`
	Dirty       bool        `json:"dirty"`
	Rev         int64       `json:"rev"`
	ContentHash string      `json:"content_hash"`
	DocType     string      `json:"doc_type,omitempty"`
	MimeType    string      `json:"mime_type,omitempty"`
	Filename    string      `json:"filename,omitempty"`
	BlobAssetID string      `json:"blob_asset_id,omitempty"`
	AssetReady  bool        `json:"asset_ready"`
	Active      bool        `json:"active"`
}

type tabRecord struct {
	ID                string
	DocID             string
	Title             string
	ViewMode          TabViewMode
	ScrollTop         float64
	Dirty             bool
	Rev               int64
	ContentHash       string
	DocType           string
	MimeType          string
	Filename          string
	BlobAssetID       string
	AssetReady        bool
	notifyGen         uint64
	pendingFocusTitle bool
}

func tabMetadataForNode(v *vault.Vault, node *vault.Node) (docType, mimeType, filename, blobAssetID string, assetReady bool) {
	if node == nil || node.Kind != vault.NodeKindDocument {
		return "", "", "", "", true
	}
	docType = string(node.EffectiveDocType())
	mimeType = vault.NodeMimeType(node)
	if node.Blob != nil {
		filename = node.Blob.Filename
		blobAssetID = node.Blob.AssetID
	}
	if v != nil {
		assetReady = v.NodeAssetReady(node)
	} else {
		assetReady = true
	}
	return docType, mimeType, filename, blobAssetID, assetReady
}

func applyTabNodeMetadata(rec *tabRecord, v *vault.Vault, node *vault.Node) {
	if rec == nil || node == nil {
		return
	}
	rec.Title = node.Title
	rec.Rev = node.Rev
	rec.ContentHash = node.ContentHash
	rec.DocType, rec.MimeType, rec.Filename, rec.BlobAssetID, rec.AssetReady = tabMetadataForNode(v, node)
}

func tabIDForDoc(docID string) string {
	return "tab_" + docID
}

func (t *tabRecord) info(activeID string) TabInfo {
	return TabInfo{
		ID:          t.ID,
		DocID:       t.DocID,
		Title:       t.Title,
		ViewMode:    t.ViewMode,
		ScrollTop:   t.ScrollTop,
		Dirty:       t.Dirty,
		Rev:         t.Rev,
		ContentHash: t.ContentHash,
		DocType:     t.DocType,
		MimeType:    t.MimeType,
		Filename:    t.Filename,
		BlobAssetID: t.BlobAssetID,
		AssetReady:  t.AssetReady,
		Active:      t.ID == activeID,
	}
}

func (st *ShellState) tabsSnapshotLocked() ([]TabInfo, string) {
	out := make([]TabInfo, 0, len(st.tabs))
	for _, t := range st.tabs {
		out = append(out, t.info(st.activeTabID))
	}
	return out, st.activeTabID
}

func (st *ShellState) publishTabs() {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	snapshot, activeID := st.tabsSnapshotLocked()
	st.tabMu.Unlock()
	st.publish(func() {
		st.Tabs.Set(snapshot)
		st.ActiveTabID.Set(activeID)
	})
}

func (st *ShellState) publishTabsAndSelect(docID string) {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	snapshot, activeID := st.tabsSnapshotLocked()
	st.tabMu.Unlock()
	st.publish(func() {
		st.Tabs.Set(snapshot)
		st.ActiveTabID.Set(activeID)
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

// SetEditorRuntime attaches the WebView editor runtime used for dirty probes
// and document application.
func (st *ShellState) SetEditorRuntime(rt EditorRuntime) {
	if st == nil {
		return
	}
	st.tabMu.Lock()
	st.editorRuntime = rt
	st.tabMu.Unlock()
}

// EditorRuntime returns the currently installed editor runtime, if any.
func (st *ShellState) EditorRuntime() EditorRuntime {
	if st == nil {
		return nil
	}
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	return st.editorRuntime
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
	snapshot, _ := st.tabsSnapshotLocked()
	return snapshot, nil
}

// OpenTab opens a document in a tab, activating it. Switching away from the
// currently active tab synchronously flushes pending edits first.
func (st *ShellState) OpenTab(ctx context.Context, docID string) (TabInfo, error) {
	return st.openTabInternal(ctx, docID, false)
}

func (st *ShellState) openTabInternal(ctx context.Context, docID string, focusTitle bool) (TabInfo, error) {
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

	st.flushPendingDocTitle(ctx)

	st.flushMu.Lock()
	defer st.flushMu.Unlock()

	st.tabMu.Lock()
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if active != nil && active.DocID == docID {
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
			ViewMode:          TabViewEditor,
			pendingFocusTitle: focusTitle,
		}
		applyTabNodeMetadata(rec, v, node)
		st.tabs = append(st.tabs, rec)
	} else {
		applyTabNodeMetadata(rec, v, node)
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
	if mode != TabViewEditor && mode != TabViewDiff {
		err := fmt.Errorf("desktop: invalid tab view mode %q", mode)
		st.setStatusError(err)
		return TabInfo{}, err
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
	next := TabViewDiff
	if active.ViewMode == TabViewDiff {
		next = TabViewEditor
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
		rec.ScrollTop = scrollTop
	}
	st.tabMu.Unlock()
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

// ProbeDirtyBuffer reads the live WebView editor dirty buffer without clearing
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
	status := DirtyBufferStatus{
		DocID:            tab.DocID,
		TabID:            tab.ID,
		Rev:              tab.Rev,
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
	if buf.DocID != "" && buf.DocID != tab.DocID && (buf.Dirty || len(buf.Kdoc) > 0) {
		err := fmt.Errorf("desktop: editor buffer doc %q does not match active tab doc %q", buf.DocID, tab.DocID)
		st.setStatusError(err)
		return status, err
	}
	unsignaledChange := kdocDiffersFromBaseline(buf.Kdoc, tab.ContentHash)
	status.Dirty = buf.Dirty || unsignaledChange
	status.EditSeq = buf.EditSeq
	status.ScrollTop = buf.ScrollTop
	if buf.Rev > 0 {
		status.Rev = buf.Rev
	}
	status.Kdoc = buf.Kdoc
	if unsignaledChange && !tab.Dirty {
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
			return FlushResult{DocID: docID, TabID: tab.ID, Rev: tab.Rev, ContentHash: tab.ContentHash, Dirty: true}, err
		}
		return FlushResult{DocID: docID, TabID: tab.ID, Rev: tab.Rev, ContentHash: tab.ContentHash}, nil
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
	startGen := tab.notifyGen
	res := FlushResult{
		DocID:       tab.DocID,
		TabID:       tab.ID,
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

	buf, err := rt.Probe(ctx)
	if err != nil {
		st.setStatusError(err)
		return res, err
	}
	if buf.DocID != "" && buf.DocID != tab.DocID && (buf.Dirty || len(buf.Kdoc) > 0) {
		err := fmt.Errorf("desktop: editor buffer doc %q does not match active tab doc %q", buf.DocID, tab.DocID)
		st.setStatusError(err)
		return res, err
	}

	st.tabMu.Lock()
	if rec := st.findTabByIDLocked(tab.ID); rec != nil && (buf.DocID == "" || buf.DocID == tab.DocID) && buf.ScrollTop >= 0 {
		rec.ScrollTop = buf.ScrollTop
	}
	tabNow := st.findTabCopyByIDLocked(tab.ID)
	st.tabMu.Unlock()

	unsignaledChange := kdocDiffersFromBaseline(buf.Kdoc, tab.ContentHash)
	effectiveDirty := buf.Dirty || unsignaledChange
	if !effectiveDirty || len(buf.Kdoc) == 0 {
		if effectiveDirty && len(buf.Kdoc) == 0 {
			err := errors.New("desktop: dirty editor buffer has no document content")
			st.setStatusError(err)
			return res, err
		}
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

	node, err := st.app.UpdateDocument(ctx, tab.DocID, buf.Kdoc)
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
		if buf.DocID == "" || buf.DocID == tab.DocID {
			rec.ScrollTop = buf.ScrollTop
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

// OnWindowBlur synchronously flushes pending editor edits when the window loses focus.
func (st *ShellState) OnWindowBlur(ctx context.Context) (FlushResult, error) {
	return st.FlushActive(ctx)
}

// GetActiveDocument returns the active tab's persisted document payload for the
// frontend startup/sync path.
func (st *ShellState) GetActiveDocument(ctx context.Context) (ActiveDocument, error) {
	if st == nil || st.app == nil {
		return ActiveDocument{}, errors.New("desktop: missing shell state")
	}
	st.tabMu.Lock()
	tab := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if tab == nil {
		return ActiveDocument{}, nil
	}
	doc, err := st.buildActiveDocument(ctx, tab)
	if err != nil {
		st.setStatusError(err)
		return ActiveDocument{}, err
	}
	st.publishTabs()
	return doc, nil
}

func (st *ShellState) buildActiveDocument(ctx context.Context, tab *tabRecord) (ActiveDocument, error) {
	v := st.app.ActiveVault()
	if v == nil {
		return ActiveDocument{}, app.ErrNoActiveVault
	}
	node, err := v.GetNode(ctx, tab.DocID)
	if err != nil {
		return ActiveDocument{}, err
	}
	if node.IsDeleted() {
		return ActiveDocument{}, vault.ErrNodeDeleted
	}
	if node.Kind != vault.NodeKindDocument {
		return ActiveDocument{}, vault.ErrNotDocument
	}
	focusTitle := false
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
	if node.EffectiveDocType() != vault.DocTypeKDoc {
		fc := st.fileCardForNode(ctx, v, node)
		fileCard = &fc
	}
	return ActiveDocument{
		HasDocument: true,
		TabID:       tab.ID,
		DocID:       tab.DocID,
		Title:       tab.Title,
		ViewMode:    tab.ViewMode,
		ScrollTop:   tab.ScrollTop,
		Rev:         tab.Rev,
		ContentHash: tab.ContentHash,
		DocType:     tab.DocType,
		MimeType:    tab.MimeType,
		Filename:    tab.Filename,
		BlobAssetID: tab.BlobAssetID,
		AssetReady:  tab.AssetReady,
		Kdoc:        node.Kdoc,
		FileCard:    fileCard,
		FocusTitle:  focusTitle,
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
	st.tabMu.Unlock()
	if changed {
		st.publishTabs()
	}
	if isActive {
		st.docTitleMu.Lock()
		matchesDoc := st.docTitleDocID == docID
		hasPendingTimer := st.docTitleTimer != nil
		st.docTitleLastApplied = title
		st.docTitleMu.Unlock()
		if matchesDoc && !hasPendingTimer {
			st.publish(func() {
				if st.DocTitleInput.Peek() != title {
					st.DocTitleInput.Set(title)
				}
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
