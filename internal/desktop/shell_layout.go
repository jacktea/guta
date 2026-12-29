package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/vault"
)

// TreeDropZone classifies where a dragged node lands relative to a target row.
type TreeDropZone string

const (
	TreeDropNone   TreeDropZone = ""
	TreeDropBefore TreeDropZone = "before"
	TreeDropInside TreeDropZone = "inside"
	TreeDropAfter  TreeDropZone = "after"
	TreeDropRoot   TreeDropZone = "root"
)

type treeDragPayload struct {
	NodeID string
}

// isDescendantOrSelf reports whether candidateID equals ancestorID or lies in its subtree.
func isDescendantOrSelf(items []TreeItem, ancestorID, candidateID string) bool {
	if ancestorID == "" || candidateID == "" {
		return false
	}
	if ancestorID == candidateID {
		return true
	}
	parentByID := make(map[string]string, len(items))
	for _, it := range items {
		parentByID[it.ID] = it.ParentID
	}
	cur := candidateID
	seen := make(map[string]bool)
	for cur != "" {
		if cur == ancestorID {
			return true
		}
		if seen[cur] {
			return false
		}
		seen[cur] = true
		cur = parentByID[cur]
	}
	return false
}

// MoveAndOrderNode handles drag-and-drop reparenting and sibling reordering in
// the document tree. Invalid drops (self/descendant cycles) are ignored safely.
func (st *ShellState) MoveAndOrderNode(ctx context.Context, dragID, targetID string, zone TreeDropZone) error {
	dragID = strings.TrimSpace(dragID)
	targetID = strings.TrimSpace(targetID)
	if dragID == "" || zone == TreeDropNone {
		return nil
	}
	v := st.app.ActiveVault()
	if v == nil {
		return errors.New("desktop: no active vault")
	}
	items := st.TreeItems.Peek()
	if len(items) == 0 {
		if snap, err := st.loadSnapshot(ctx); err == nil {
			items = snap.tree
		}
	}
	if zone == TreeDropRoot {
		if _, err := st.app.MoveNode(ctx, dragID, nil); err != nil {
			st.setStatusError(err)
			return err
		}
		nodes, err := v.ListNodes(ctx, vault.ListFilter{RootOnly: true})
		if err == nil {
			var maxOrder int64
			for _, n := range nodes {
				if n.ID != dragID && n.SortOrder > maxOrder {
					maxOrder = n.SortOrder
				}
			}
			_, _ = st.app.SetSortOrder(ctx, dragID, maxOrder+1000)
		}
		return st.refresh(ctx, dragID, "")
	}
	if targetID == "" || isDescendantOrSelf(items, dragID, targetID) {
		return nil
	}
	targetNode, err := v.GetNode(ctx, targetID)
	if err != nil {
		st.setStatusError(err)
		return err
	}
	if zone == TreeDropInside {
		if _, err := st.app.MoveNode(ctx, dragID, &targetID); err != nil {
			st.setStatusError(err)
			return err
		}
		children, err := v.ListNodes(ctx, vault.ListFilter{ParentID: &targetID})
		if err == nil {
			var maxOrder int64
			for _, n := range children {
				if n.ID != dragID && n.SortOrder > maxOrder {
					maxOrder = n.SortOrder
				}
			}
			_, _ = st.app.SetSortOrder(ctx, dragID, maxOrder+1000)
		}
		st.ensureFolderExpanded(targetID)
		return st.refresh(ctx, dragID, "")
	}

	// Before / After: move into target's parent and assign clean 1000-step sort orders.
	dragNode, err := v.GetNode(ctx, dragID)
	if err != nil {
		st.setStatusError(err)
		return err
	}
	var newParentPtr *string
	newParentID := ""
	if targetNode.ParentID != nil && *targetNode.ParentID != "" {
		p := *targetNode.ParentID
		newParentPtr = &p
		newParentID = p
	}
	dragParentID := ""
	if dragNode.ParentID != nil {
		dragParentID = *dragNode.ParentID
	}
	if dragParentID != newParentID {
		if _, err := st.app.MoveNode(ctx, dragID, newParentPtr); err != nil {
			st.setStatusError(err)
			return err
		}
	}

	filter := vault.ListFilter{}
	if newParentPtr != nil {
		filter.ParentID = newParentPtr
	} else {
		filter.RootOnly = true
	}
	siblings, err := v.ListNodes(ctx, filter)
	if err != nil {
		st.setStatusError(err)
		return err
	}
	movedNode := *dragNode
	for _, s := range siblings {
		if s.ID == dragID {
			movedNode = s
			break
		}
	}
	ordered := make([]vault.Node, 0, len(siblings))
	inserted := false
	for _, s := range siblings {
		if s.ID == dragID {
			continue
		}
		if s.ID == targetID && zone == TreeDropBefore {
			ordered = append(ordered, movedNode)
			inserted = true
		}
		ordered = append(ordered, s)
		if s.ID == targetID && zone == TreeDropAfter {
			ordered = append(ordered, movedNode)
			inserted = true
		}
	}
	if !inserted {
		ordered = append(ordered, movedNode)
	}
	for i, n := range ordered {
		want := int64((i + 1) * 1000)
		if n.SortOrder != want {
			if _, err := st.app.SetSortOrder(ctx, n.ID, want); err != nil {
				st.setStatusError(err)
				return err
			}
		}
	}
	return st.refresh(ctx, dragID, "")
}

func (st *ShellState) clearDragState() {
	st.publish(func() {
		st.DraggingNodeID.Set("")
		st.DropTargetID.Set("")
		st.DropZone.Set("")
	})
}

func (st *ShellState) dropZoneForRow(row ui.Element, kind vault.NodeKind, at ui.Point) TreeDropZone {
	b := row.Bounds()
	if b.H <= 0 {
		return TreeDropNone
	}
	relY := (at.Y - b.Y) / b.H
	// Documents are most often reordered as siblings rather than nested as
	// page-as-folder children, so give them wider top/bottom reorder zones.
	edge := float32(0.35)
	if kind == vault.NodeKindFolder {
		edge = 0.25
	}
	if relY < edge {
		return TreeDropBefore
	}
	if relY > 1-edge {
		return TreeDropAfter
	}
	return TreeDropInside
}

// nodeBreadcrumbs returns the ancestor-to-self chain of TreeItems for docID.
func (st *ShellState) nodeBreadcrumbs(docID string) []TreeItem {
	if docID == "" {
		return nil
	}
	items := st.TreeItems.Get()
	byID := make(map[string]TreeItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	var chain []TreeItem
	seen := make(map[string]bool)
	cur := docID
	for cur != "" && !seen[cur] {
		seen[cur] = true
		it, ok := byID[cur]
		if !ok {
			break
		}
		chain = append(chain, it)
		cur = it.ParentID
	}
	slices.Reverse(chain)
	return chain
}

// ToggleLinksPanelFromUI toggles the backlinks/outlinks panel inside the WebView.
func (st *ShellState) ToggleLinksPanelFromUI() {
	next := !st.LinksPanelOpen.Peek()
	st.LinksPanelOpen.Set(next)
	st.dispatchTabAction(func() {
		rt := st.EditorRuntime()
		if toggler, ok := rt.(interface{ ToggleLinksPanel(context.Context) error }); ok {
			_ = toggler.ToggleLinksPanel(context.Background())
		}
	})
}

// --- Obsidian layout & tree view helpers on ShellState ---

// ToggleLeftSidebar collapses or expands the left File Explorer sidebar.
func (st *ShellState) ToggleLeftSidebar() {
	st.LeftSidebarOpen.Update(func(open bool) bool { return !open })
}

// VaultDisplayName returns a compact display name for the active vault.
func (st *ShellState) VaultDisplayName() string {
	p := strings.TrimSpace(st.VaultPath.Get())
	if p == "" {
		return st.T().NoVaultShort
	}
	base := filepath.Base(p)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return p
	}
	return base
}

// IsFolderCollapsed reports whether nodeID is collapsed in the explorer tree.
func (st *ShellState) IsFolderCollapsed(id string) bool {
	return slices.Contains(st.CollapsedFolders.Peek(), id)
}

// ToggleFolderExpanded toggles expand/collapse state for a tree node.
func (st *ShellState) ToggleFolderExpanded(id string) {
	if id == "" {
		return
	}
	st.CollapsedFolders.Update(func(cur []string) []string {
		if idx := slices.Index(cur, id); idx >= 0 {
			next := make([]string, 0, len(cur)-1)
			next = append(next, cur[:idx]...)
			return append(next, cur[idx+1:]...)
		}
		return append(append([]string(nil), cur...), id)
	})
}

// CollapseAllFolders collapses every node in the tree that has children.
func (st *ShellState) CollapseAllFolders() {
	items := st.TreeItems.Peek()
	var ids []string
	for _, it := range items {
		if it.Kind == vault.NodeKindFolder || it.HasChildren {
			ids = append(ids, it.ID)
		}
	}
	st.CollapsedFolders.Set(ids)
}

// ExpandAllFolders expands every folder in the tree.
func (st *ShellState) ExpandAllFolders() {
	st.CollapsedFolders.Set(nil)
}

// ToggleAllFolders collapses all if any folder is expanded, otherwise expands all.
func (st *ShellState) ToggleAllFolders() {
	if len(st.CollapsedFolders.Peek()) == 0 {
		st.CollapseAllFolders()
		return
	}
	st.ExpandAllFolders()
}

// VisibleTreeItems filters flattened TreeItems according to CollapsedFolders.
func (st *ShellState) VisibleTreeItems() []TreeItem {
	items := st.TreeItems.Get()
	collapsed := st.CollapsedFolders.Get()
	if len(collapsed) == 0 || len(items) == 0 {
		return items
	}
	collapsedSet := make(map[string]struct{}, len(collapsed))
	for _, id := range collapsed {
		collapsedSet[id] = struct{}{}
	}
	out := make([]TreeItem, 0, len(items))
	hiddenDepth := -1
	for _, it := range items {
		if hiddenDepth >= 0 {
			if it.Depth > hiddenDepth {
				continue
			}
			hiddenDepth = -1
		}
		out = append(out, it)
		if _, isCollapsed := collapsedSet[it.ID]; isCollapsed {
			hiddenDepth = it.Depth
		}
	}
	return out
}

// ActiveTabDocID returns the DocID of the currently active tab, or "".
func (st *ShellState) ActiveTabDocID() string {
	for _, t := range st.Tabs.Get() {
		if t.Active {
			return t.DocID
		}
	}
	return ""
}

// defaultUntitledTitle returns the localized default name for a new document.
func (st *ShellState) defaultUntitledTitle() string {
	return textsForLocale(st.Locale.Peek()).UntitledNote
}

// defaultUntitledFolderTitle returns the localized default name for a new folder.
func (st *ShellState) defaultUntitledFolderTitle() string {
	return textsForLocale(st.Locale.Peek()).UntitledFolder
}

func (st *ShellState) defaultUntitledDrawingTitle() string {
	return textsForLocale(st.Locale.Peek()).UntitledDrawing
}

// targetParentForCreate resolves the parent node ID for creating a new note or
// folder relative to the currently selected tree node (Obsidian behavior:
// inside a folder/parent doc, or as a sibling of a leaf doc).
func (st *ShellState) targetParentForCreate(selectedID string) string {
	if selectedID == "" {
		return ""
	}
	for _, it := range st.TreeItems.Peek() {
		if it.ID == selectedID {
			if it.Kind == vault.NodeKindDocument && !it.HasChildren {
				return it.ParentID
			}
			return it.ID
		}
	}
	return ""
}

// ensureFolderExpanded removes parentID from CollapsedFolders so newly created
// children are immediately visible in the explorer tree.
func (st *ShellState) ensureFolderExpanded(parentID string) {
	if parentID == "" {
		return
	}
	st.CollapsedFolders.Update(func(cur []string) []string {
		idx := slices.Index(cur, parentID)
		if idx < 0 {
			return cur
		}
		next := make([]string, 0, len(cur)-1)
		next = append(next, cur[:idx]...)
		return append(next, cur[idx+1:]...)
	})
}

// uniqueSiblingTitle returns baseName if unused among siblings under parentID,
// otherwise "<baseName> 1", "<baseName> 2", ...
func (st *ShellState) uniqueSiblingTitle(ctx context.Context, parentID, baseName string) string {
	used := make(map[string]struct{})
	if v := st.app.ActiveVault(); v != nil {
		if nodes, err := v.ListNodes(ctx, vault.ListFilter{}); err == nil {
			for _, n := range nodes {
				np := ""
				if n.ParentID != nil {
					np = *n.ParentID
				}
				if np == parentID {
					used[n.Title] = struct{}{}
				}
			}
		}
	} else {
		for _, it := range st.TreeItems.Peek() {
			if it.ParentID == parentID {
				used[it.Title] = struct{}{}
			}
		}
	}
	if _, exists := used[baseName]; !exists {
		return baseName
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s %d", baseName, i)
		if _, exists := used[cand]; !exists {
			return cand
		}
	}
}

// CreateUntitledDocument creates an untitled empty document immediately (like
// Obsidian), opens it in a tab, and requests focus on the inline editor title.
func (st *ShellState) CreateUntitledDocument(ctx context.Context, parentID string) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	if st.app.ActiveVault() == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return TabInfo{}, errors.New("desktop: no active vault")
	}
	title := st.uniqueSiblingTitle(ctx, parentID, st.defaultUntitledTitle())
	doc, err := st.CreateDocument(ctx, parentID, title, nil)
	if err != nil {
		return TabInfo{}, err
	}
	st.ensureFolderExpanded(parentID)
	info, err := st.openTabInternal(ctx, doc.ID, true)
	if err != nil {
		return info, err
	}
	st.requestDocTitleFocus()
	return info, nil
}

// CreateUntitledDocumentFromUI creates an untitled document relative to the
// current selection and opens it immediately.
func (st *ShellState) CreateUntitledDocumentFromUI() {
	if st.app.ActiveVault() == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return
	}
	parentID := st.targetParentForCreate(st.SelectedNodeID.Peek())
	st.dispatchTabAction(func() {
		_, _ = st.CreateUntitledDocument(context.Background(), parentID)
	})
}

// CreateUntitledFolder creates an untitled folder immediately inside parentID
// and puts its tree row into inline rename mode (like Obsidian).
func (st *ShellState) CreateUntitledFolder(ctx context.Context, parentID string) (vault.Node, error) {
	if st == nil || st.app == nil {
		return vault.Node{}, errors.New("desktop: missing shell state")
	}
	if st.app.ActiveVault() == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return vault.Node{}, errors.New("desktop: no active vault")
	}
	title := st.uniqueSiblingTitle(ctx, parentID, st.defaultUntitledFolderTitle())
	folder, err := st.CreateFolder(ctx, parentID, title)
	if err != nil {
		return vault.Node{}, err
	}
	st.ensureFolderExpanded(parentID)
	st.StartInlineRename(folder.ID, folder.Title)
	return folder, nil
}

// CreateUntitledFolderFromUI creates an untitled folder relative to the
// current selection and enters inline rename immediately.
func (st *ShellState) CreateUntitledFolderFromUI() {
	if st.app.ActiveVault() == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return
	}
	parentID := st.targetParentForCreate(st.SelectedNodeID.Peek())
	st.LeftSidebarOpen.Set(true)
	_, _ = st.CreateUntitledFolder(context.Background(), parentID)
}

// --- Tree inline rename helpers (Obsidian-style folder/node rename) ---

// StartInlineRename switches a tree node row into an auto-focused inline text input.
func (st *ShellState) StartInlineRename(nodeID, currentTitle string) {
	if nodeID == "" {
		return
	}
	st.renamingMu.Lock()
	st.renamingOriginal = currentTitle
	st.renamingDone = false
	st.renamingSelectPending = true
	st.renamingMu.Unlock()
	st.publish(func() {
		st.SelectedNodeID.Set(nodeID)
		st.RenamingTitle.Set(currentTitle)
		st.RenamingNodeID.Set(nodeID)
	})
}

// CancelInlineRename aborts inline renaming and restores the previous tree row view.
func (st *ShellState) CancelInlineRename() {
	st.renamingMu.Lock()
	if st.renamingDone {
		st.renamingMu.Unlock()
		return
	}
	st.renamingDone = true
	st.renamingSelectPending = false
	st.renamingMu.Unlock()
	st.publish(func() {
		st.RenamingNodeID.Set("")
		st.RenamingTitle.Set("")
	})
}

// CommitInlineRename persists the edited inline node title and exits rename mode.
// Empty input leaves the original title unchanged.
func (st *ShellState) CommitInlineRename() {
	nodeID := st.RenamingNodeID.Peek()
	if nodeID == "" {
		return
	}
	st.renamingMu.Lock()
	if st.renamingDone {
		st.renamingMu.Unlock()
		return
	}
	st.renamingDone = true
	original := st.renamingOriginal
	st.renamingSelectPending = false
	st.renamingMu.Unlock()

	next := strings.TrimSpace(st.RenamingTitle.Peek())
	st.publish(func() {
		st.RenamingNodeID.Set("")
		st.RenamingTitle.Set("")
	})
	if next == "" || next == original {
		return
	}
	_, _ = st.RenameNode(context.Background(), nodeID, next)
}

func (st *ShellState) takeRenamingSelectPending() bool {
	st.renamingMu.Lock()
	defer st.renamingMu.Unlock()
	if !st.renamingSelectPending {
		return false
	}
	st.renamingSelectPending = false
	return true
}

// --- Inline editor document title helpers (Obsidian-style note title bar) ---

func (st *ShellState) hasActiveEditorTab() bool {
	for _, tab := range st.Tabs.Get() {
		if tab.Active && tab.ViewMode == TabViewEditor {
			return true
		}
	}
	return false
}

func (st *ShellState) requestDocTitleFocus() {
	st.docTitleMu.Lock()
	st.docTitleSelectAll = true
	docID := st.docTitleDocID
	title := st.docTitleLastApplied
	st.docTitleMu.Unlock()
	st.publish(func() {
		st.DocTitleFocusReq.Update(func(n int) int { return n + 1 })
	})
	if docID != "" {
		st.StartBreadcrumbRename(docID, title)
	}
}

func (st *ShellState) syncDocTitleForTab(docID, title string) {
	st.breadcrumbRenameMu.Lock()
	if st.breadcrumbRenameDocID != "" && st.breadcrumbRenameDocID != docID {
		st.breadcrumbRenameDocID = ""
		st.breadcrumbRenameOriginal = ""
		st.breadcrumbRenameDone = true
		st.breadcrumbRenameSelectPending = false
		st.breadcrumbRenameMu.Unlock()
		st.publish(func() {
			if st.BreadcrumbRenaming != nil {
				st.BreadcrumbRenaming.Set(false)
			}
			if st.BreadcrumbTitleInput != nil {
				st.BreadcrumbTitleInput.Set("")
			}
		})
	} else {
		st.breadcrumbRenameMu.Unlock()
	}
	staleInput := st.DocTitleInput.Peek()
	st.docTitleMu.Lock()
	st.docTitleGen++
	gen := st.docTitleGen
	if st.docTitleTimer != nil {
		st.docTitleTimer.Stop()
		st.docTitleTimer = nil
	}
	st.docTitleDocID = docID
	st.docTitleLastApplied = title
	st.docTitleSyncPending = true
	st.docTitleStaleInput = staleInput
	st.docTitleMu.Unlock()
	st.publish(func() {
		st.docTitleMu.Lock()
		if gen != st.docTitleGen || st.docTitleDocID != docID {
			st.docTitleMu.Unlock()
			return
		}
		st.docTitleSyncPending = false
		st.docTitleStaleInput = ""
		st.docTitleMu.Unlock()
		st.DocTitleInput.Set(title)
	})
}

// OnDocTitleChanged debounces live title edits in the editor header and
// automatically renames the active node so the file tree and tab update live.
func (st *ShellState) OnDocTitleChanged(val string) {
	st.docTitleMu.Lock()
	docID := st.docTitleDocID
	if docID == "" {
		st.docTitleMu.Unlock()
		return
	}
	st.docTitleSyncPending = false
	st.docTitleStaleInput = ""
	st.docTitleGen++
	gen := st.docTitleGen
	if st.docTitleTimer != nil {
		st.docTitleTimer.Stop()
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" || trimmed == st.docTitleLastApplied {
		st.docTitleTimer = nil
		st.docTitleMu.Unlock()
		return
	}
	st.docTitleTimer = time.AfterFunc(250*time.Millisecond, func() {
		st.applyDocTitle(context.Background(), gen, docID, trimmed)
	})
	st.docTitleMu.Unlock()
}

// CommitDocTitleNow immediately persists any pending inline document title edit.
func (st *ShellState) CommitDocTitleNow() {
	st.flushPendingDocTitle(context.Background())
}

func (st *ShellState) flushPendingDocTitle(ctx context.Context) {
	raw := st.DocTitleInput.Peek()
	st.docTitleMu.Lock()
	if st.docTitleTimer != nil {
		st.docTitleTimer.Stop()
		st.docTitleTimer = nil
	}
	docID := st.docTitleDocID
	lastApplied := st.docTitleLastApplied
	// Skip when an asynchronous tab-sync publish has not yet updated DocTitleInput,
	// so the previous document's stale text never overwrites the new document's title.
	if docID == "" || (st.docTitleSyncPending && raw == st.docTitleStaleInput) {
		st.docTitleMu.Unlock()
		return
	}
	st.docTitleSyncPending = false
	st.docTitleStaleInput = ""
	st.docTitleGen++
	gen := st.docTitleGen
	st.docTitleMu.Unlock()

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		// Restore last valid title if the user left the title input blank.
		if lastApplied != "" {
			st.publish(func() {
				if strings.TrimSpace(st.DocTitleInput.Peek()) == "" {
					st.DocTitleInput.Set(lastApplied)
				}
			})
		}
		return
	}
	if trimmed == lastApplied {
		return
	}
	st.applyDocTitle(ctx, gen, docID, trimmed)
}

func (st *ShellState) applyDocTitle(ctx context.Context, gen uint64, docID, title string) {
	st.docTitleMu.Lock()
	if gen != st.docTitleGen || docID != st.docTitleDocID {
		st.docTitleMu.Unlock()
		return
	}
	st.docTitleTimer = nil
	if title == "" || title == st.docTitleLastApplied {
		st.docTitleMu.Unlock()
		return
	}
	st.docTitleMu.Unlock()

	node, err := st.app.RenameNode(ctx, docID, title)
	if err != nil {
		if errors.Is(err, vault.ErrNodeDeleted) || errors.Is(err, vault.ErrNotFound) {
			return
		}
		st.setStatusError(err)
		return
	}

	st.docTitleMu.Lock()
	if st.docTitleDocID == docID {
		st.docTitleLastApplied = node.Title
	}
	st.docTitleMu.Unlock()

	st.syncRenamedTab(node.ID, node.Title, node.Rev)
	_ = st.refresh(ctx, "", "")
}

// --- Native file/folder picker actions ---

func isDirEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return len(entries) == 0
}

// OpenOrInitVault opens root as a vault. If root does not yet contain vault.json
// and either no vault is currently open or the directory is empty, it initializes
// root as a new vault automatically (Obsidian-style first open).
func (st *ShellState) OpenOrInitVault(ctx context.Context, root string) (vault.Meta, error) {
	wasEmpty := strings.TrimSpace(st.VaultPath.Peek()) == ""
	meta, err := st.OpenVault(ctx, root)
	if err == nil {
		return meta, nil
	}
	if !errors.Is(err, vault.ErrNotVault) {
		return vault.Meta{}, err
	}
	// Never overwrite a corrupt or unreadable vault.json.
	if _, statErr := os.Stat(filepath.Join(root, vault.VaultMetaFilename)); !errors.Is(statErr, os.ErrNotExist) {
		return vault.Meta{}, err
	}
	if wasEmpty || isDirEmpty(root) {
		return st.CreateVault(ctx, root)
	}
	return vault.Meta{}, err
}

// OpenVaultWithPicker opens a native directory picker and opens/switches to the chosen vault.
// When opening a directory for the first time with no vault.json, it initializes it automatically.
func (st *ShellState) OpenVaultWithPicker() {
	if st.FolderPicker == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return
	}
	go func() {
		dir, err := st.FolderPicker(textsForLocale(st.Locale.Peek()).OpenFolderTitle, st.VaultPath.Peek())
		if err != nil {
			st.setStatusError(err)
			return
		}
		if strings.TrimSpace(dir) == "" {
			return
		}
		st.publish(func() { st.VaultPathInput.Set(dir) })
		if _, err := st.OpenOrInitVault(context.Background(), dir); err != nil {
			st.setStatusError(err)
		}
	}()
}

// CreateVaultWithPicker opens a native directory picker and initializes a new vault there.
func (st *ShellState) CreateVaultWithPicker() {
	if st.FolderPicker == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return
	}
	go func() {
		dir, err := st.FolderPicker(textsForLocale(st.Locale.Peek()).CreateVaultTitle, st.VaultPath.Peek())
		if err != nil {
			st.setStatusError(err)
			return
		}
		if strings.TrimSpace(dir) == "" {
			return
		}
		st.publish(func() { st.VaultPathInput.Set(dir) })
		if _, err := st.CreateVault(context.Background(), dir); err != nil {
			st.setStatusError(err)
		}
	}()
}

// BrowseVaultPath fills VaultPathInput using the native directory picker.
func (st *ShellState) BrowseVaultPath() {
	if st.FolderPicker == nil {
		st.setStatus("No native folder picker configured")
		return
	}
	go func() {
		dir, err := st.FolderPicker(textsForLocale(st.Locale.Peek()).VaultPathLabel, st.VaultPathInput.Peek())
		if err != nil {
			st.setStatusError(err)
			return
		}
		if strings.TrimSpace(dir) != "" {
			st.publish(func() { st.VaultPathInput.Set(dir) })
		}
	}()
}

// BrowseImportFile fills ImportFilePath using the native file picker.
func (st *ShellState) BrowseImportFile() {
	if st.FilePicker == nil {
		st.setStatus("No native file picker configured")
		return
	}
	go func() {
		path, err := st.FilePicker(textsForLocale(st.Locale.Peek()).ImportTitle, st.ImportFilePath.Peek(), []string{"md", "markdown", "docx", "pdf", "pptx", "txt", "json", "dfpkg"})
		if err != nil {
			st.setStatusError(err)
			return
		}
		if strings.TrimSpace(path) != "" {
			st.publish(func() { st.ImportFilePath.Set(path) })
		}
	}()
}

// BrowseExportPath fills ExportOutPath using the native save/folder picker.
func (st *ShellState) BrowseExportPath() {
	if st.SavePicker == nil {
		st.setStatus("No native save picker configured")
		return
	}
	go func() {
		path, err := st.SavePicker(textsForLocale(st.Locale.Peek()).ExportTitle, st.ExportOutPath.Peek())
		if err != nil {
			st.setStatusError(err)
			return
		}
		if strings.TrimSpace(path) != "" {
			st.publish(func() { st.ExportOutPath.Set(path) })
		}
	}()
}

// --- Obsidian workspace UI views ---

// titleBarView renders the themed integrated window title bar when the host
// window uses a hidden/inset title bar (e.g. macOS TitleBarHiddenInset). It
// collapses cleanly to zero height in full screen and on standard windows.
func titleBarView(st *ShellState) {
	bar := ui.Current().TitleBar()
	ui.Show(func() bool { return bar.Get().Height > 0 }, func() {
		ui.Row().
			DragWindow().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Gap(6),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
				s.Dynamic(func() s.Attr {
					b := bar.Get()
					h := b.Height
					if h < 34 {
						h = 34
					}
					return s.Of(
						s.Height(h),
						s.Padding(0, max(b.Right, float32(12)), 0, max(b.Left+10, float32(12))),
					)
				}),
			).
			Children(func() {
				ui.Image(appMark()).Style(s.Width(16), s.Height(16), s.NoShrink(true))
				ui.Text("谷塔").Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
	})
}

// activityRibbonView renders the 40px vertical action strip on the far left.
func activityRibbonView(st *ShellState) {
	ic := icons()
	ui.Column().Style(ribbonSt).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			inTrash := st.TrashOpen.Get()
			leftStyle := iconBtnBase
			if !inTrash && st.LeftSidebarOpen.Get() {
				leftStyle = s.Of(iconBtnBase, iconBtnActive)
			}
			iconButton(ic.panelLeft, t.ToggleSidebar, leftStyle, 16, func() {
				if st.TrashOpen.Peek() {
					st.CloseTrashView()
					st.LeftSidebarOpen.Set(true)
					return
				}
				st.ToggleLeftSidebar()
			})
			iconButton(ic.search, t.Search, iconBtnBase, 16, st.OpenPalette)
			iconButton(ic.filePlus, t.NewNote, iconBtnBase, 16, func() {
				if st.TrashOpen.Peek() {
					st.CloseTrashView()
				}
				st.CreateUntitledDocumentFromUI()
			})
			iconButton(ic.folderPlus, t.NewFolder, iconBtnBase, 16, func() {
				if st.TrashOpen.Peek() {
					st.CloseTrashView()
				}
				st.CreateUntitledFolderFromUI()
			})
			iconButton(ic.drawing, t.NewDrawing, iconBtnBase, 16, func() {
				if st.TrashOpen.Peek() {
					st.CloseTrashView()
				}
				st.CreateUntitledDrawingFromUI()
			})

			ui.Divider().Style(s.Margin(4, 2))

			iconButton(ic.download, t.ImportEllipsis, iconBtnBase, 16, func() { st.ImportDialogOpen.Set(true) })
			exportBtn := iconButton(ic.upload, t.ExportEllipsis, iconBtnBase, 16, nil)
			exportBtn.Menu(func(m *ui.Menu) {
				ct := st.T()
				targetID := st.effectiveExportNodeID()
				if targetID == "" {
					m.Item(ct.ExportNoTarget).Disabled(true)
				} else if !st.canExportNodeAsKDoc(targetID) {
					m.Item(ct.ExportUnsupportedDoc).Disabled(true)
				} else {
					buildExportFormatMenu(st, m, targetID)
				}
				m.Separator()
				m.Item(ct.PublishMenuItem).OnClick(st.OpenPublishDialog)
			})
			publishStyle := iconBtnBase
			publishTooltip := t.PublishRibbonTooltip
			if st.PublishPreviewRunning.Get() {
				publishStyle = s.Of(iconBtnBase, iconBtnActive)
				publishTooltip = t.PublishRibbonActiveTooltip
			}
			iconButton(ic.globe, publishTooltip, publishStyle, 16, st.OpenPublishDialog)
			iconButton(ic.refresh, t.SyncNow, iconBtnBase, 16, st.SyncNowFromUI)
			if st.SyncConflictCount.Get() > 0 {
				iconButton(ic.alert, t.Conflicts, s.Of(iconBtnBase, s.TextColor(s.Palette.Warning)), 16, func() {
					st.ConflictsOpen.Set(true)
					go st.refreshSyncState(context.Background())
				})
			}
			if st.ProposalCount.Get() > 0 {
				iconButton(ic.inbox, t.Proposals, s.Of(iconBtnBase, s.TextColor(s.Palette.Accent)), 16, func() {
					st.ProposalsOpen.Set(true)
					go func() { _ = st.refreshProposals(context.Background()) }()
				})
			}

			ui.Spacer()

			trashStyle := iconBtnBase
			if inTrash {
				trashStyle = s.Of(iconBtnBase, iconBtnActive)
			}
			iconButton(ic.trash, t.Trash, trashStyle, 16, st.ToggleTrashView)
			aiStyle := iconBtnBase
			if !inTrash && st.AISidebarOpen.Get() {
				aiStyle = s.Of(iconBtnBase, iconBtnActive)
			}
			iconButton(ic.sparkles, t.AIChat, aiStyle, 16, func() {
				if st.TrashOpen.Peek() {
					st.CloseTrashView()
					st.AISidebarOpen.Set(true)
					return
				}
				st.ToggleAISidebarFromUI()
			})
			iconButton(ic.settings, t.VaultSettings, iconBtnBase, 16, func() {
				st.OpenSettingsTab(SettingsTabVault)
			})
		})
	})
}

func documentTypeIcon(ic *iconSet, docType string) *ui.SVG {
	switch docType {
	case "markdown":
		return ic.markdown
	case "drawing":
		return ic.drawing
	case "file":
		return ic.file
	default:
		return ic.fileText
	}
}

// treeNodeBadgeText returns an Obsidian-style short uppercase type/extension
// badge for non-default document tree nodes. Folders and native KDoc notes
// omit the badge to keep the explorer calm.
func treeNodeBadgeText(it TreeItem) string {
	if it.Kind == vault.NodeKindFolder {
		return ""
	}
	switch it.DocType {
	case "", string(vault.DocTypeKDoc):
		return ""
	case string(vault.DocTypeMarkdown):
		return "MD"
	case string(vault.DocTypeDrawing):
		return "DRAW"
	}
	if name := strings.TrimSpace(it.Filename); name != "" {
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), "."))
		if ext != "" && len(ext) <= 8 {
			return ext
		}
	}
	switch strings.ToLower(strings.TrimSpace(it.MimeType)) {
	case "application/pdf":
		return "PDF"
	case "image/svg+xml":
		return "SVG"
	case "image/png":
		return "PNG"
	case "image/jpeg":
		return "JPG"
	case "image/webp":
		return "WEBP"
	case "image/gif":
		return "GIF"
	case "text/plain":
		return "TXT"
	case "text/markdown":
		return "MD"
	case "application/json":
		return "JSON"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "DOCX"
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "PPTX"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "XLSX"
	case "application/zip":
		return "ZIP"
	}
	if it.DocType == string(vault.DocTypeFile) {
		return "FILE"
	}
	return ""
}

// fileExplorerView renders the collapsible left File Explorer sidebar.
func fileExplorerView(st *ShellState) {
	ic := icons()
	ui.Column().Style(explorerSt).Children(func() {
		// Compact File Explorer header toolbar (matches Obsidian).
		ui.Row().Style(explorerHeaderSt).Children(func() {
			ui.Dynamic(func() {
				t := st.T()
				ui.Text(t.ExplorerTitle).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.PaddingLeft(4))
				ui.Spacer()
				iconButton(ic.filePlus, t.NewNote, smallIconBtnSt, 14, st.CreateUntitledDocumentFromUI)
				iconButton(ic.folderPlus, t.NewFolder, smallIconBtnSt, 14, st.CreateUntitledFolderFromUI)
				iconButton(ic.drawing, t.NewDrawing, smallIconBtnSt, 14, st.CreateUntitledDrawingFromUI)
				iconButton(ic.chevronsUpDown, t.CollapseExpandAll, smallIconBtnSt, 14, st.ToggleAllFolders)
			})
		})

		// Main scrollable hierarchical directory tree.
		ui.ScrollView().
			Style(s.Grow(1), s.MinHeight(0)).
			ContextMenu(func(m *ui.Menu) {
				if st.app.ActiveVault() == nil || strings.TrimSpace(st.VaultPath.Peek()) == "" {
					return
				}
				ct := st.T()
				m.Item(ct.CtxNewNoteHere).OnClick(func() {
					st.dispatchTabAction(func() {
						_, _ = st.CreateUntitledDocument(context.Background(), "")
					})
				})
				m.Item(ct.CtxNewFolderHere).OnClick(func() {
					_, _ = st.CreateUntitledFolder(context.Background(), "")
				})
				m.Item(ct.CtxNewDrawingHere).OnClick(func() {
					st.dispatchTabAction(func() {
						_, _ = st.CreateUntitledDrawing(context.Background(), "")
					})
				})
			}).
			Children(func() {
			treeContainer := ui.Column().Style(s.Width(s.Fill), s.MinHeight(200), s.Padding(6, 4, 28, 4), s.Gap(0))
			treeContainer.OnDragOver(func(p treeDragPayload, over bool) {
				if !over {
					if st.DropZone.Peek() == string(TreeDropRoot) {
						st.DropTargetID.Set("")
						st.DropZone.Set("")
					}
					return
				}
				st.DropTargetID.Set("")
				st.DropZone.Set(string(TreeDropRoot))
			}).OnDrop(func(p treeDragPayload, _ ui.Point) {
				st.clearDragState()
				if p.NodeID == "" {
					return
				}
				st.dispatchTabAction(func() {
					_ = st.MoveAndOrderNode(context.Background(), p.NodeID, "", TreeDropRoot)
				})
			})
			treeContainer.Children(func() {
				ui.Dynamic(func() {
					t := st.T()
					hasVault := strings.TrimSpace(st.VaultPath.Get()) != ""
					if !hasVault {
						// Avoid duplicating the Welcome card's primary Open/Create buttons here.
						ui.Column().Style(s.Padding(20, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(t.NoFolderOpen).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
							ui.Text(t.WelcomeSidebarTip).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
						})
						return
					}
					visible := st.VisibleTreeItems()
					if len(visible) == 0 {
						ui.Column().Style(s.Padding(16, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(t.EmptyVault).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							ui.Row().Style(s.Gap(4)).Children(func() {
								ui.Button("+ " + t.NewNote).Style(compactChipSt).OnClick(st.CreateUntitledDocumentFromUI)
								ui.Button("+ " + t.NewFolder).Style(compactChipSt).OnClick(st.CreateUntitledFolderFromUI)
								ui.Button("+ " + t.NewDrawing).Style(compactChipSt).OnClick(st.CreateUntitledDrawingFromUI)
							})
						})
						return
					}
					activeDocID := st.ActiveTabDocID()
					selectedID := st.SelectedNodeID.Get()
					renamingID := st.RenamingNodeID.Get()
					for _, item := range visible {
						it := item
						isFolder := it.Kind == vault.NodeKindFolder
						isCollapsed := st.IsFolderCollapsed(it.ID)
						isActiveDoc := activeDocID != "" && it.ID == activeDocID
						isSelectedNode := selectedID != "" && it.ID == selectedID && !isActiveDoc
						isRenaming := renamingID != "" && it.ID == renamingID

						rowStyle := s.Of(treeRowSt, s.PaddingLeft(float32(6+it.Depth*14)))
						if isActiveDoc {
							rowStyle = s.Of(rowStyle, treeRowSelectedSt)
						}

						// Keep drag visual indicators out of layout flow and out of this
						// ui.Dynamic scope so hovering never rebuilds rows or shifts Bounds(),
						// which would cause mygo's dragger.reover() to oscillate and drop inside.
						rowWrap := ui.Box().Style(s.Width(s.Fill), s.Height(26))
						rowWrap.Children(func() {
							row := ui.Row().
								Style(rowStyle).
								Role(ui.RoleButton).
								Label(it.Title).
								Focusable().
								OnClick(func() {
									if isRenaming {
										return
									}
									if it.Kind == vault.NodeKindDocument {
										st.dispatchTabAction(func() {
											st.OpenTreeDocument(context.Background(), it.ID)
										})
										if it.HasChildren {
											st.ToggleFolderExpanded(it.ID)
										}
										return
									}
									st.SelectNode(it.ID)
									st.ToggleFolderExpanded(it.ID)
								}).
								ContextMenu(func(m *ui.Menu) {
									ct := st.T()
									m.Item(ct.CtxNewChildNote).OnClick(func() {
										st.SelectNode(it.ID)
										st.dispatchTabAction(func() {
											_, _ = st.CreateUntitledDocument(context.Background(), it.ID)
										})
									})
									if isFolder {
										m.Item(ct.CtxNewChildFolder).OnClick(func() {
											st.SelectNode(it.ID)
											_, _ = st.CreateUntitledFolder(context.Background(), it.ID)
										})
									}
									m.Item(ct.CtxNewChildDrawing).OnClick(func() {
										st.SelectNode(it.ID)
										st.dispatchTabAction(func() {
											_, _ = st.CreateUntitledDrawing(context.Background(), it.ID)
										})
									})
									m.Separator()
									if canConvertTreeItemToKDoc(it) {
										m.Item(ct.FileCardConvertBtn).OnClick(func() {
											st.dispatchTabAction(func() {
												_, _ = st.ConvertNodeToKDoc(context.Background(), it.ID)
											})
										})
									}
									if st.canExportNodeAsKDoc(it.ID) {
										m.Submenu(ct.ExportDoc, func(sm *ui.Menu) {
											buildExportFormatMenu(st, sm, it.ID)
										})
									}
									m.Item(ct.CtxRename).OnClick(func() {
										st.StartInlineRename(it.ID, it.Title)
									})
									m.Item(ct.CtxDelete).OnClick(func() {
										st.DeleteNode(context.Background(), it.ID)
									})
								})
							if !isRenaming {
								row.Drag(treeDragPayload{NodeID: it.ID}).
									OnDragging(func(dragging bool) {
										if dragging {
											st.DraggingNodeID.Set(it.ID)
										} else {
											st.clearDragState()
										}
									})
							}
							row.OnDragMove(func(p treeDragPayload, at ui.Point) {
								if isDescendantOrSelf(visible, p.NodeID, it.ID) {
									if st.DropTargetID.Peek() == it.ID {
										st.DropTargetID.Set("")
										st.DropZone.Set("")
									}
									return
								}
								zone := st.dropZoneForRow(row, it.Kind, at)
								if zone == TreeDropNone {
									return
								}
								if st.DropTargetID.Peek() != it.ID || st.DropZone.Peek() != string(zone) {
									st.DropTargetID.Set(it.ID)
									st.DropZone.Set(string(zone))
								}
							}).OnDragOver(func(p treeDragPayload, over bool) {
								if !over && st.DropTargetID.Peek() == it.ID {
									st.DropTargetID.Set("")
									st.DropZone.Set("")
								}
							}).OnDrop(func(p treeDragPayload, at ui.Point) {
								zone := st.dropZoneForRow(row, it.Kind, at)
								st.clearDragState()
								if p.NodeID == "" || zone == TreeDropNone || isDescendantOrSelf(visible, p.NodeID, it.ID) {
									return
								}
								st.dispatchTabAction(func() {
									_ = st.MoveAndOrderNode(context.Background(), p.NodeID, it.ID, zone)
								})
							})

							row.Children(func() {
								if isFolder || it.HasChildren {
									chev := ic.chevronDown
									if isCollapsed {
										chev = ic.chevronRight
									}
									ui.Icon(chev).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
								} else {
									ui.Box().Style(s.Width(13), s.NoShrink(true))
								}

								nodeIcon := documentTypeIcon(ic, it.DocType)
								iconColor := s.Palette.TextMuted
								if isFolder {
									if isCollapsed {
										nodeIcon = ic.folder
									} else {
										nodeIcon = ic.folderOpen
									}
									if isSelectedNode {
										iconColor = s.Palette.Text
									}
								} else if isActiveDoc {
									iconColor = s.Palette.Accent
								} else if isSelectedNode {
									iconColor = s.Palette.Text
								}
								ui.Icon(nodeIcon).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(iconColor))

								if isRenaming {
									inp := ui.TextInput(st.RenamingTitle).
										OnSubmit(st.CommitInlineRename).
										OnTextKey(func(k ui.TextKey) bool {
											if k.Key == ui.KeyEscape {
												st.CancelInlineRename()
												return true
											}
											return false
										})
									if st.takeRenamingSelectPending() {
										inp.SetTextSelection(0, len([]rune(it.Title)))
									}
									inp.OnFocusLeave(st.CommitInlineRename)
									inp.AutoFocus()
									inp.Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.Padding(1, 4), s.Radius(4), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Accent))
									return
								}

								title := it.Title
								if it.HasConflict {
									title = "⚠ " + title
								}
								textWeight := s.Regular
								if isActiveDoc {
									textWeight = s.Medium
								}
								ui.Text(title).Style(
									s.Grow(1),
									s.MinWidth(0),
									s.FontSize(13),
									s.FontWeight(textWeight),
									s.SingleLine(true),
								)
								if badge := treeNodeBadgeText(it); badge != "" {
									ui.Text(badge).Style(
										s.FontSize(9.5),
										s.FontWeight(s.Semibold),
										s.Padding(1, 4),
										s.Radius(3),
										s.Background(s.Palette.Background),
										s.BorderWidth(1),
										s.BorderColor(s.Palette.Border),
										s.TextColor(s.Palette.TextMuted),
										s.NoShrink(true),
									)
								}
							})

							indent := float32(6 + it.Depth*14)
							// Secondary focus outline for a selected folder/node that is not the
							// currently open document, so it never collides visually with the
							// filled active-document highlight.
							ui.Show(func() bool {
								return st.SelectedNodeID.Get() == it.ID && st.ActiveTabDocID() != it.ID && st.DraggingNodeID.Get() == ""
							}, func() {
								ui.Box().PassThrough(true).Style(
									s.Position(s.Absolute),
									s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
									s.Radius(5),
									s.BorderWidth(1),
									s.BorderColor(s.Palette.Focus),
								)
							})
							ui.Show(func() bool {
								return st.DraggingNodeID.Get() == it.ID
							}, func() {
								ui.Box().PassThrough(true).Style(
									s.Position(s.Absolute),
									s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
									s.Background(s.Palette.Surface),
									s.Opacity(0.55),
									s.Radius(5),
								)
							})
							ui.Show(func() bool {
								return st.DropTargetID.Get() == it.ID && TreeDropZone(st.DropZone.Get()) == TreeDropBefore
							}, func() {
								ui.Box().PassThrough(true).Style(
									s.Position(s.Absolute),
									s.Top(0), s.Left(indent), s.Right(6),
									s.Height(2),
									s.Background(s.Palette.Accent),
									s.Radius(1),
								)
							})
							ui.Show(func() bool {
								return st.DropTargetID.Get() == it.ID && TreeDropZone(st.DropZone.Get()) == TreeDropInside
							}, func() {
								ui.Box().PassThrough(true).Style(
									s.Position(s.Absolute),
									s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
									s.Radius(5),
									s.BorderWidth(1.5),
									s.BorderColor(s.Palette.Accent),
								)
							})
							ui.Show(func() bool {
								return st.DropTargetID.Get() == it.ID && TreeDropZone(st.DropZone.Get()) == TreeDropAfter
							}, func() {
								ui.Box().PassThrough(true).Style(
									s.Position(s.Absolute),
									s.Bottom(0), s.Left(indent), s.Right(6),
									s.Height(2),
									s.Background(s.Palette.Accent),
									s.Radius(1),
								)
							})
						})
					}
				})
				ui.Show(func() bool {
					return st.DropTargetID.Get() == "" && TreeDropZone(st.DropZone.Get()) == TreeDropRoot && st.DraggingNodeID.Get() != ""
				}, func() {
					ui.Box().PassThrough(true).Style(
						s.Position(s.Absolute),
						s.Bottom(12), s.Left(10), s.Right(10),
						s.Height(2),
						s.Background(s.Palette.Accent),
						s.Radius(1),
					)
				})
			})
		})

		// Compact bottom Vault Switcher footer (Obsidian style with multi-vault menu).
		ui.Row().Style(explorerFooterSt).Children(func() {
			ui.Dynamic(func() {
				t := st.T()
				switcherBtn := ui.Row().
					Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Padding(4, 6), s.Radius(5), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover))).
					Role(ui.RoleButton).
					Label(t.SwitchVault).
					Tooltip(st.VaultPath).
					Menu(func(m *ui.Menu) {
						ct := st.T()
						activePath := filepath.Clean(strings.TrimSpace(st.VaultPath.Peek()))
						vaults := st.RecentVaults.Peek()
						if len(vaults) > 0 {
							for _, entry := range vaults {
								v := entry
								label := v.Name
								if activePath != "" && activePath != "." && filepath.Clean(v.Root) == activePath {
									label = "✓ " + v.Name
								}
								m.Item(label).OnClick(func() {
									st.SwitchVaultFromUI(v.Root)
								})
							}
							m.Separator()
						}
						m.Item(ct.VaultOpenOtherBtn).OnClick(st.OpenVaultWithPicker)
						m.Item(ct.VaultCreateOtherBtn).OnClick(st.CreateVaultWithPicker)
						m.Separator()
						m.Item(ct.VaultManageBtn).OnClick(func() {
							st.OpenSettingsTab(SettingsTabVault)
						})
					})
				switcherBtn.Children(func() {
					ui.Icon(ic.vault).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.Accent))
					ui.Text(st.VaultDisplayName).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					ui.Icon(ic.chevronsUpDown).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

const (
	tabDefaultWidth  float32 = 180
	tabMinWidth      float32 = 96
	tabGap           float32 = 2
	tabNewBtnWidth   float32 = 24
	tabScrollBtnSize float32 = 24
	tabScrollStep    float32 = 160
)

type tabBarLayout struct {
	tabWidth   float32
	showArrows bool
	pinNewTab  bool
}

// computeTabBarLayout determines exact equal tab width, scroll-arrow
// visibility, and whether the "+" button locks to the far right of the strip.
func computeTabBarLayout(availWidth float32, tabCount int) tabBarLayout {
	if tabCount <= 0 {
		return tabBarLayout{tabWidth: tabDefaultWidth}
	}
	gaps := float32(tabCount-1) * tabGap
	plusCost := tabNewBtnWidth + tabGap
	totalDefault := float32(tabCount)*tabDefaultWidth + gaps
	// Before the first layout frame reports a width, render at default width so
	// titles are immediately visible instead of collapsing to icon-only.
	if availWidth <= 0 || totalDefault+plusCost <= availWidth {
		return tabBarLayout{tabWidth: tabDefaultWidth}
	}
	totalMin := float32(tabCount)*tabMinWidth + gaps
	if totalMin+plusCost <= availWidth {
		shrunk := (availWidth - plusCost - gaps) / float32(tabCount)
		return tabBarLayout{
			tabWidth:  shrunk,
			pinNewTab: true,
		}
	}
	return tabBarLayout{
		tabWidth:   tabMinWidth,
		showArrows: true,
		pinNewTab:  true,
	}
}

// mainWorkspaceView renders the zero-waste tab bar, full-bleed editor/empty state, and 24px status bar.
func mainWorkspaceView(st *ShellState) {
	ic := icons()
	tabScroll := ui.NewScrollState()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Background(s.Palette.Background)).Children(func() {
		// Obsidian-style compact tab bar with initial tab width, proportional shrink,
		// left/right scroll arrows at minimum width, adaptive "+" placement, and a
		// persistent right-side tab list dropdown.
		ui.Row().Style(tabBarChromeSt).Children(func() {
			ui.Show(func() bool { return !st.LeftSidebarOpen.Get() }, func() {
				ui.Dynamic(func() {
					iconButton(ic.panelLeft, st.T().ExpandSidebar, smallIconBtnSt, 15, st.ToggleLeftSidebar)
				})
			})

			tabArea := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(tabGap), s.Align(s.Center), s.Overflow(s.ClipX))
			tabAreaSize := tabArea.Size()
			layout := func() tabBarLayout {
				return computeTabBarLayout(tabAreaSize.Get().Width, len(st.Tabs.Get()))
			}
			tabArea.Children(func() {
				ui.Show(func() bool { return layout().showArrows }, func() {
					ui.Dynamic(func() {
						txt := st.T()
						canLeft := tabScroll.X() > 0.5
						btn := iconButton(ic.chevronLeft, txt.ScrollTabsLeft, smallIconBtnSt, 14, func() {
							next := max(float32(0), tabScroll.X()-tabScrollStep)
							tabScroll.ScrollTo(next, 0)
						})
						btn.Disabled(!canLeft)
					})
				})

				ui.Row().
					Role(ui.RoleTabList).
					TrackScroll(tabScroll).
					Scrollbars(false).
					Style(
						s.MinWidth(0),
						s.Gap(tabGap),
						s.Align(s.Center),
						s.Overflow(s.ScrollX),
						s.Dynamic(func() s.Attr {
							if layout().pinNewTab {
								return s.Grow(1)
							}
							return s.Grow(0)
						}),
					).
					Children(func() {
						ui.For(st.Tabs, func(tab TabInfo) string { return tab.ID }, func(tab TabInfo) {
							t := tab
							title := t.Title
							if t.Dirty {
								title += " •"
							}
							tabStyle := s.Of(
								s.NoShrink(true),
								s.Height(28),
								s.Padding(0, 8),
								s.Gap(5),
								s.Align(s.Center),
								s.Overflow(s.ClipX),
								s.Radius(5),
								s.Cursor(s.CursorPointer),
								s.TextColor(s.Palette.TextMuted),
								s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
								s.Dynamic(func() s.Attr {
									return s.Width(layout().tabWidth)
								}),
							)
							if t.Active {
								tabStyle = s.Of(
									tabStyle,
									s.Background(s.Palette.Background),
									s.TextColor(s.Palette.Text),
									s.BorderWidth(1),
									s.BorderColor(s.Palette.Border),
								)
							}
							ui.Row().
								Style(tabStyle).
								Role(ui.RoleTab).
								Label(title).
								Tooltip(title).
								AccessSelected(t.Active).
								Focusable().
								OnClick(func() { st.ActivateTabFromUI(t.ID) }).
								ContextMenu(func(m *ui.Menu) {
									ct := st.T()
									m.Item(ct.Close).OnClick(func() { st.CloseTabFromUI(t.ID) })
									m.Item(ct.CloseOtherTabs).Disabled(len(st.Tabs.Peek()) <= 1).OnClick(func() { st.CloseOtherTabsFromUI(t.ID) })
									m.Item(ct.CloseAllTabs).OnClick(st.CloseAllTabsFromUI)
								}).
								Children(func() {
									ui.Icon(documentTypeIcon(ic, t.DocType)).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
									ui.Text(title).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
									ui.Dynamic(func() {
										iconButton(ic.close, st.T().CloseTabPrefix+t.Title, s.Of(
											s.Width(16),
											s.Height(16),
											s.NoShrink(true),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Radius(3),
											s.Cursor(s.CursorPointer),
											s.TextColor(s.Palette.TextMuted),
											s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
										), 11, func() { st.CloseTabFromUI(t.ID) })
									})
								})
						})
					})

				ui.Show(func() bool { return layout().showArrows }, func() {
					ui.Dynamic(func() {
						txt := st.T()
						canRight := tabScroll.X() < tabScroll.MaxX()-0.5
						btn := iconButton(ic.chevronRight, txt.ScrollTabsRight, smallIconBtnSt, 14, func() {
							next := min(tabScroll.MaxX(), tabScroll.X()+tabScrollStep)
							tabScroll.ScrollTo(next, 0)
						})
						btn.Disabled(!canRight)
					})
				})

				ui.Dynamic(func() {
					iconButton(ic.plus, st.T().NewTab, smallIconBtnSt, 14, st.NewDocumentTabFromUI)
				})
			})

			ui.Dynamic(func() {
				txt := st.T()
				ui.Box().Style(s.Width(1), s.Height(16), s.NoShrink(true), s.Background(s.Palette.Border), s.Margin(0, 2))
				listBtn := iconButton(ic.chevronDown, txt.TabListMenu, smallIconBtnSt, 14, nil)
				listBtn.Menu(func(m *ui.Menu) {
					ct := st.T()
					tabs := st.Tabs.Peek()
					if len(tabs) == 0 {
						m.Item(ct.NoOpenTabs).Disabled(true)
						return
					}
					m.Item(ct.CloseOtherTabs).Disabled(len(tabs) <= 1).OnClick(func() {
						if activeID := st.ActiveTabID.Peek(); activeID != "" {
							st.CloseOtherTabsFromUI(activeID)
						}
					})
					m.Item(ct.CloseAllTabs).OnClick(st.CloseAllTabsFromUI)
					m.Separator()
					for _, tab := range tabs {
						item := tab
						label := item.Title
						if label == "" {
							label = ct.UntitledNote
						}
						if item.Dirty {
							label += " •"
						}
						m.Item(label).Checked(item.Active).OnClick(func() {
							st.ActivateTabFromUI(item.ID)
						})
					}
				})
				aiToggleStyle := smallIconBtnSt
				if st.AISidebarOpen.Get() {
					aiToggleStyle = s.Of(smallIconBtnSt, iconBtnActive)
				}
				iconButton(ic.panelRight, txt.ToggleAISidebar, aiToggleStyle, 15, st.ToggleAISidebarFromUI)
			})
		})

		// Obsidian-style breadcrumb navigation bar and document actions toolbar.
		docNavBarView(st)

		// Main editor surface — edge-to-edge, zero wasted padding or nested borders.
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(s.Palette.Background)).Children(func() {
			ui.Dynamic(func() {
				hasVault := strings.TrimSpace(st.VaultPath.Get()) != ""
				hasTabs := len(st.Tabs.Get()) > 0
				hasWebView := st.WebView.Get() != nil

				if !hasVault && !hasTabs {
					welcomeEmptyView(st)
					return
				}
				if hasVault && !hasTabs {
					emptyTabView(st)
					return
				}
				if st.FileCard != nil && st.FileCard.Get() != nil {
					fileCardView(st)
					return
				}
				if hasWebView {
					ui.WebView(st.WebView.Peek()).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
				} else {
					emptyTabView(st)
				}
			})
		})

		// Subtle 24px bottom status bar (Obsidian style).
		ui.Row().Style(statusBarSt).Children(func() {
			ui.Button(st.SyncStatusLabel).
				Style(s.Of(compactChipSt, s.Padding(1, 5))).
				OnClick(func() { st.OpenSettingsTab(SettingsTabSync) })
			ui.Show(func() bool { return st.SyncConflictCount.Get() > 0 }, func() {
				ui.Button(st.ConflictBanner).Style(s.Of(compactChipSt, s.TextColor(s.Palette.Warning), s.FontWeight(s.Semibold))).OnClick(func() {
					st.ConflictsOpen.Set(true)
					go st.refreshSyncState(context.Background())
				})
			})
			ui.Show(func() bool { return st.ProposalCount.Get() > 0 }, func() {
				ui.Button(st.ProposalBanner).Style(s.Of(compactChipSt, s.TextColor(s.Palette.Accent), s.FontWeight(s.Semibold))).OnClick(func() {
					st.ProposalsOpen.Set(true)
					go func() { _ = st.refreshProposals(context.Background()) }()
				})
			})
			ui.Text(st.StatusMessage).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Text(func() string { return st.T().StatusShortcutHint }).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		})
	})
}

// --- Breadcrumb inline title rename & doc-type action helpers ---

type activeDocCategory string

const (
	docCategoryKDoc     activeDocCategory = "kdoc"
	docCategoryMarkdown activeDocCategory = "markdown"
	docCategoryDrawing  activeDocCategory = "drawing"
	docCategoryPDF      activeDocCategory = "pdf"
	docCategoryFile     activeDocCategory = "file"
	docCategoryUnknown  activeDocCategory = "unknown"
)

func classifyTabCategory(tab *TabInfo) activeDocCategory {
	if tab == nil {
		return docCategoryUnknown
	}
	docType := strings.ToLower(strings.TrimSpace(tab.DocType))
	switch docType {
	case "", string(vault.DocTypeKDoc):
		return docCategoryKDoc
	case string(vault.DocTypeMarkdown):
		return docCategoryMarkdown
	case string(vault.DocTypeDrawing):
		return docCategoryDrawing
	case string(vault.DocTypeFile):
		mime := strings.ToLower(strings.TrimSpace(tab.MimeType))
		if idx := strings.IndexByte(mime, ';'); idx >= 0 {
			mime = strings.TrimSpace(mime[:idx])
		}
		if mime == "application/pdf" || strings.HasSuffix(strings.ToLower(strings.TrimSpace(tab.Filename)), ".pdf") {
			return docCategoryPDF
		}
		return docCategoryFile
	default:
		return docCategoryUnknown
	}
}

func (st *ShellState) activeTabInfo() *TabInfo {
	for _, tab := range st.Tabs.Get() {
		if tab.Active {
			cp := tab
			return &cp
		}
	}
	return nil
}

// StartBreadcrumbRename switches the active breadcrumb's final segment into an
// auto-focused inline text input for renaming the active document.
func (st *ShellState) StartBreadcrumbRename(docID, currentTitle string) {
	docID = strings.TrimSpace(docID)
	if docID == "" || st == nil {
		return
	}
	st.breadcrumbRenameMu.Lock()
	st.breadcrumbRenameDocID = docID
	st.breadcrumbRenameOriginal = currentTitle
	st.breadcrumbRenameDone = false
	st.breadcrumbRenameSelectPending = true
	st.breadcrumbRenameMu.Unlock()
	st.publish(func() {
		st.BreadcrumbTitleInput.Set(currentTitle)
		st.BreadcrumbRenaming.Set(true)
	})
}

// CancelBreadcrumbRename exits breadcrumb inline rename mode without saving.
func (st *ShellState) CancelBreadcrumbRename() {
	if st == nil {
		return
	}
	st.breadcrumbRenameMu.Lock()
	if st.breadcrumbRenameDone {
		st.breadcrumbRenameMu.Unlock()
		return
	}
	st.breadcrumbRenameDone = true
	st.breadcrumbRenameDocID = ""
	st.breadcrumbRenameSelectPending = false
	st.breadcrumbRenameMu.Unlock()
	st.publish(func() {
		st.BreadcrumbRenaming.Set(false)
		st.BreadcrumbTitleInput.Set("")
	})
}

// CommitBreadcrumbRename persists the edited breadcrumb title and exits rename
// mode. Blank input leaves the original title unchanged.
func (st *ShellState) CommitBreadcrumbRename() {
	if st == nil {
		return
	}
	st.breadcrumbRenameMu.Lock()
	if st.breadcrumbRenameDone || st.breadcrumbRenameDocID == "" {
		st.breadcrumbRenameMu.Unlock()
		return
	}
	docID := st.breadcrumbRenameDocID
	original := st.breadcrumbRenameOriginal
	st.breadcrumbRenameDone = true
	st.breadcrumbRenameDocID = ""
	st.breadcrumbRenameSelectPending = false
	st.breadcrumbRenameMu.Unlock()

	next := strings.TrimSpace(st.BreadcrumbTitleInput.Peek())
	st.publish(func() {
		st.BreadcrumbRenaming.Set(false)
		st.BreadcrumbTitleInput.Set("")
	})
	if next == "" || next == original {
		return
	}
	_, _ = st.RenameNode(context.Background(), docID, next)
}

func (st *ShellState) takeBreadcrumbRenameSelectPending() bool {
	st.breadcrumbRenameMu.Lock()
	defer st.breadcrumbRenameMu.Unlock()
	if !st.breadcrumbRenameSelectPending {
		return false
	}
	st.breadcrumbRenameSelectPending = false
	return true
}

func (st *ShellState) isBreadcrumbRenamingDoc(docID string) bool {
	if !st.BreadcrumbRenaming.Get() || docID == "" {
		return false
	}
	st.breadcrumbRenameMu.Lock()
	defer st.breadcrumbRenameMu.Unlock()
	return st.breadcrumbRenameDocID == docID
}

// SetMarkdownModeFromUI switches the active Markdown plugin view mode and
// persists it in the active tab's view state.
func (st *ShellState) SetMarkdownModeFromUI(mode string) {
	mode = normalizeMarkdownMode(mode)
	activeDocID := st.ActiveTabDocID()
	if st.MarkdownMode != nil {
		st.MarkdownMode.Set(mode)
	}
	if activeDocID == "" {
		return
	}
	st.dispatchTabAction(func() {
		_ = st.UpdateTabViewState(context.Background(), activeDocID, map[string]any{"mode": mode})
		rt := st.EditorRuntime()
		if setter, ok := rt.(MarkdownModeRuntime); ok {
			_ = setter.SetMarkdownMode(context.Background(), mode)
		}
	})
}

// ExportAnnotatedPDFFromUI triggers annotated PDF export in the active PDF plugin.
func (st *ShellState) ExportAnnotatedPDFFromUI() {
	st.dispatchTabAction(func() {
		rt := st.EditorRuntime()
		if exporter, ok := rt.(PDFExportRuntime); ok {
			_ = exporter.ExportAnnotatedPDF(context.Background())
		}
	})
}

// SaveActiveDocumentFromUI flushes the active document (used by the drawing toolbar).
func (st *ShellState) SaveActiveDocumentFromUI() {
	activeDocID := st.ActiveTabDocID()
	if activeDocID == "" {
		return
	}
	st.dispatchTabAction(func() {
		_, _ = st.FlushDocument(context.Background(), activeDocID)
	})
}

func buildDocAiMenu(st *ShellState, m *ui.Menu) {
	ct := st.T()
	items := []struct {
		label  string
		action string
	}{
		{ct.DocAiRewrite, "rewrite"},
		{ct.DocAiPolish, "polish"},
		{ct.DocAiExpand, "expand"},
		{ct.DocAiShorten, "shorten"},
		{ct.DocAiTone, "tone"},
		{ct.DocAiFixGrammar, "fix_grammar"},
		{ct.DocAiStructurize, "structurize"},
		{ct.DocAiDraft, "draft"},
	}
	for _, it := range items {
		item := it
		m.Item(item.label).OnClick(func() {
			st.OpenDocumentAiFromUI(item.action)
		})
	}
}

// docNavBarView renders the Obsidian-style breadcrumb navigation row beneath
// the tab bar, with an inline-editable active title on the last crumb and
// doc-type-specific actions + More menu on the right.
func docNavBarView(st *ShellState) {
	ic := icons()
	ui.Show(func() bool { return st.hasActiveEditorTab() }, func() {
		ui.Row().Style(navBarChromeSt).Children(func() {
			ui.Dynamic(func() {
				t := st.T()
				activeTab := st.activeTabInfo()
				activeDocID := ""
				activeTitle := ""
				activeDirty := false
				if activeTab != nil {
					activeDocID = activeTab.DocID
					activeTitle = activeTab.Title
					activeDirty = activeTab.Dirty
				}
				category := classifyTabCategory(activeTab)
				crumbs := st.nodeBreadcrumbs(activeDocID)
				if len(crumbs) > 0 {
					activeTitle = crumbs[len(crumbs)-1].Title
				}
				isRenamingBreadcrumb := st.isBreadcrumbRenamingDoc(activeDocID)

				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center)).Children(func() {
					for i, crumb := range crumbs {
						c := crumb
						isLast := i == len(crumbs)-1
						if i > 0 {
							ui.Text("/").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						}
						if isLast && isRenamingBreadcrumb {
							inp := ui.TextInput(st.BreadcrumbTitleInput).
								OnSubmit(st.CommitBreadcrumbRename).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										st.CancelBreadcrumbRename()
										return true
									}
									return false
								})
							if st.takeBreadcrumbRenameSelectPending() {
								inp.SetTextSelection(0, len([]rune(c.Title)))
							}
							inp.OnFocusLeave(st.CommitBreadcrumbRename)
							inp.AutoFocus()
							inp.Style(
								s.MinWidth(120),
								s.MaxWidth(360),
								s.Grow(1),
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.Padding(1, 6),
								s.Radius(4),
								s.Background(s.Palette.Background),
								s.BorderWidth(1),
								s.BorderColor(s.Palette.Accent),
							)
							continue
						}
						if isLast {
							ui.Text(c.Title).
								Style(
									s.FontSize(12),
									s.SingleLine(true),
									s.TextColor(s.Palette.Text),
									s.FontWeight(s.Medium),
									s.MinWidth(0),
									s.Padding(1, 4),
									s.Radius(4),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(s.Palette.SurfaceHover)),
								).
								Role(ui.RoleButton).
								Tooltip(t.CtxRename).
								OnClick(func() {
									st.StartBreadcrumbRename(c.ID, c.Title)
								})
						} else {
							ui.Text(c.Title).
								Style(
									s.FontSize(12),
									s.SingleLine(true),
									s.TextColor(s.Palette.TextMuted),
									s.Cursor(s.CursorPointer),
									s.Hover(s.TextColor(s.Palette.Text)),
								).
								Role(ui.RoleButton).
								OnClick(func() {
									st.SelectNode(c.ID)
									st.ensureFolderExpanded(c.ID)
								})
						}
					}
				})

				// Doc-type-specific quick actions on the right side of the breadcrumb bar.
				switch category {
				case docCategoryKDoc:
					aiBtn := iconButton(ic.sparkles, t.DocAiSubmenu, smallIconBtnSt, 14, nil)
					aiBtn.Menu(func(m *ui.Menu) {
						buildDocAiMenu(st, m)
					})
					linksStyle := smallIconBtnSt
					if st.LinksPanelOpen.Get() {
						linksStyle = s.Of(smallIconBtnSt, iconBtnActive)
					}
					iconButton(ic.link, t.Backlinks, linksStyle, 14, st.ToggleLinksPanelFromUI)

				case docCategoryMarkdown:
					curMode := st.MarkdownMode.Get()
					modes := []struct {
						id    string
						label string
						icon  *ui.SVG
					}{
						{"source", t.MarkdownModeSource, ic.code},
						{"split", t.MarkdownModeSplit, ic.columns},
						{"read", t.MarkdownModeRead, ic.eye},
					}
					for _, modeItem := range modes {
						m := modeItem
						btnSt := smallIconBtnSt
						if curMode == m.id {
							btnSt = s.Of(smallIconBtnSt, iconBtnActive)
						}
						iconButton(m.icon, m.label, btnSt, 14, func() {
							st.SetMarkdownModeFromUI(m.id)
						})
					}
					ui.Box().Style(s.Width(1), s.Height(14), s.NoShrink(true), s.Background(s.Palette.Border), s.Margin(0, 2))
					iconButton(ic.arrowRightLeft, t.FileCardConvertBtn, smallIconBtnSt, 14, func() {
						st.dispatchTabAction(func() {
							_, _ = st.ConvertNodeToKDoc(context.Background(), activeDocID)
						})
					})

				case docCategoryPDF:
					iconButton(ic.download, t.ExportAnnotatedPDF, smallIconBtnSt, 14, st.ExportAnnotatedPDFFromUI)

				case docCategoryDrawing:
					saveLabel := t.Save
					saveSt := smallIconBtnSt
					if activeDirty {
						saveLabel = t.Save + " •"
						saveSt = s.Of(smallIconBtnSt, iconBtnActive)
					}
					iconButton(ic.save, saveLabel, saveSt, 14, st.SaveActiveDocumentFromUI)
				}

				moreBtn := iconButton(ic.more, t.DocMoreActions, smallIconBtnSt, 14, nil)
				moreBtn.Menu(func(m *ui.Menu) {
					ct := st.T()
					m.Item(ct.CtxRename).OnClick(func() {
						if activeDocID != "" {
							st.StartBreadcrumbRename(activeDocID, activeTitle)
						}
					})
					switch category {
					case docCategoryKDoc:
						if st.canExportNodeAsKDoc(activeDocID) {
							m.Submenu(ct.ExportDoc, func(sm *ui.Menu) {
								buildExportFormatMenu(st, sm, activeDocID)
							})
						}
					case docCategoryMarkdown:
						if st.canConvertNodeToKDocByID(activeDocID) {
							m.Item(ct.FileCardConvertBtn).OnClick(func() {
								st.dispatchTabAction(func() {
									_, _ = st.ConvertNodeToKDoc(context.Background(), activeDocID)
								})
							})
						}
					case docCategoryPDF:
						m.Item(ct.ExportAnnotatedPDF).OnClick(st.ExportAnnotatedPDFFromUI)
						m.Item(ct.FileCardExportBtn).OnClick(st.exportActiveOriginalFromPicker)
					case docCategoryDrawing:
						m.Item(ct.Save).OnClick(st.SaveActiveDocumentFromUI)
					case docCategoryFile:
						m.Item(ct.FileCardOpenBtn).OnClick(st.openActiveFileInSystemAppFromUI)
						if card := st.FileCard.Peek(); card != nil && card.NodeID == activeDocID && card.ExternalEditChanged {
							m.Item(ct.FileCardWritebackBtn).OnClick(st.writebackActiveExternalEditFromUI)
						}
						m.Item(ct.FileCardReplaceBtn).OnClick(st.replaceActiveOriginalFromPicker)
						m.Item(ct.FileCardExportBtn).OnClick(st.exportActiveOriginalFromPicker)
						if st.canConvertNodeToKDocByID(activeDocID) {
							m.Item(ct.FileCardConvertBtn).OnClick(func() {
								st.dispatchTabAction(func() {
									_, _ = st.ConvertNodeToKDoc(context.Background(), activeDocID)
								})
							})
						}
					}
					m.Separator()
					m.Item(ct.CtxDelete).OnClick(func() {
						if activeDocID != "" {
							st.DeleteNode(context.Background(), activeDocID)
						}
					})
				})
			})
		})
	})
}

// welcomeEmptyView mirrors Obsidian's vault onboarding empty state when no vault is open.
func welcomeEmptyView(st *ShellState) {
	ui.Column().Style(
		s.Grow(1),
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(32),
		s.Gap(20),
	).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Column().Style(
				s.Width(420),
				s.Padding(28),
				s.Gap(16),
				s.Radius(12),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Image(appMark()).Style(s.Width(44), s.Height(44), s.NoShrink(true))
					ui.Column().Style(s.Gap(2)).Children(func() {
						ui.Text(t.WelcomeTitle).Style(s.FontSize(20), s.FontWeight(s.Bold))
						ui.Text(t.WelcomeSubtitle).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					})
				})

				ui.Divider()

				ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(t.OpenFolderTitle).Style(s.FontSize(13), s.FontWeight(s.Semibold))
						ui.Text(t.OpenFolderDesc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					})
					ui.PrimaryButton(t.OpenBtn).OnClick(st.OpenVaultWithPicker)
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(t.CreateVaultTitle).Style(s.FontSize(13), s.FontWeight(s.Semibold))
						ui.Text(t.CreateVaultDesc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					})
					ui.Button(t.CreateBtn).OnClick(st.CreateVaultWithPicker)
				})

				ui.Row().Style(s.Justify(s.End)).Children(func() {
					ui.Button(t.EnterPathManually).Style(compactChipSt).OnClick(func() {
						st.OpenSettingsTab(SettingsTabVault)
					})
				})
			})
		})
	})
}

// emptyTabView mirrors Obsidian's "No file is open" centered empty state.
func emptyTabView(st *ShellState) {
	ui.Column().Style(
		s.Grow(1),
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(12),
	).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Image(appMark()).Style(s.Width(40), s.Height(40))
			ui.Text(t.NoFileOpen).Style(s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			ui.Column().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Button(t.CreateNewNoteHint).Style(compactChipSt).OnClick(st.NewDocumentTabFromUI)
				ui.Button(t.GoToFileHint).Style(compactChipSt).OnClick(st.OpenPalette)
				ui.Button(t.VaultSettings).Style(compactChipSt).OnClick(func() {
					st.OpenSettingsTab(SettingsTabVault)
				})
			})
		})
	})
}
