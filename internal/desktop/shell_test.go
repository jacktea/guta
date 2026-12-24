package desktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
)

func TestShellNativeSidebarFocusAndHostShortcuts(t *testing.T) {
	ui.TakeTurn(t)
	state := desktop.NewShellState(nil)
	tt := ui.NewTester(desktop.ShellView(state), 960, 640)

	if err := tt.Focus("快速切换 / 搜索 (⌘P)"); err != nil {
		t.Fatalf("Focus sidebar item failed: %v", err)
	}

	tt.Key(ui.Cmd, ui.KeyP)
	if !state.PaletteOpen.Peek() {
		t.Fatalf("expected Cmd+P from native sidebar to open command palette")
	}
	tt.Key(ui.Cmd, ui.KeyP)
	if state.PaletteOpen.Peek() {
		t.Fatalf("expected second Cmd+P to close command palette")
	}

	tt.Key(ui.Cmd, ui.KeyS)
	tt.Key(ui.Cmd, ui.KeyW)
	tt.Key(ui.Cmd, ui.KeyT)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)

	got := state.ShortcutHistory.Peek()
	want := []string{"Mod-p", "Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"}
	if !slices.Equal(got, want) {
		t.Fatalf("ShortcutHistory = %v, want %v", got, want)
	}
}

func TestObsidianShellDefaultsWelcomeI18nAndSidebarToggle(t *testing.T) {
	ui.TakeTurn(t)
	state := desktop.NewShellState(nil)
	if !state.LeftSidebarOpen.Peek() {
		t.Fatal("expected left explorer sidebar open by default")
	}
	if state.AISidebarOpen.Peek() {
		t.Fatal("expected right AI sidebar collapsed by default to maximize editor width")
	}
	if state.Locale.Peek() != desktop.LocaleZH {
		t.Fatalf("default Locale = %q, want %q", state.Locale.Peek(), desktop.LocaleZH)
	}

	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()
	if !tt.HasText("欢迎使用 Gota") || !tt.HasText("打开本地文件夹") || !tt.HasText("新建仓库") {
		t.Fatalf("expected zh-CN welcome empty state, got texts=%v", tt.Texts())
	}
	// Sidebar should not duplicate primary Open/Create buttons on welcome screen.
	if tt.HasText("Open Folder...") {
		t.Fatal("unexpected duplicate Open Folder CTA in sidebar during welcome state")
	}

	// Switch live to English.
	state.SetLocale(desktop.LocaleEN)
	tt.Frame()
	if !tt.HasText("Welcome to Gota") || !tt.HasText("Open folder as vault") || !tt.HasText("Create new vault") {
		t.Fatalf("expected en-US welcome state after locale switch, got texts=%v", tt.Texts())
	}
	state.SetLocale(desktop.LocaleZH)
	tt.Frame()

	// Toggle sidebar collapse & expand.
	if err := tt.Click("收起侧栏"); err != nil {
		t.Fatalf("Click 收起侧栏: %v", err)
	}
	tt.Frame()
	if state.LeftSidebarOpen.Peek() {
		t.Fatal("expected left sidebar to collapse after clicking 收起侧栏")
	}
	if err := tt.Click("展开侧栏"); err != nil {
		t.Fatalf("Click 展开侧栏: %v", err)
	}
	tt.Frame()
	if !state.LeftSidebarOpen.Peek() {
		t.Fatal("expected left sidebar to re-expand after clicking 展开侧栏")
	}
}

func TestObsidianShellFolderPickerAndCollapsibleTree(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "picker-vault")
	state.FolderPicker = func(title, defaultPath string) (string, error) {
		return root, nil
	}

	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()
	if err := tt.Click("创建..."); err != nil {
		t.Fatalf("Click 创建...: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for state.VaultPath.Peek() != root {
		if time.Now().After(deadline) {
			t.Fatalf("VaultPath = %q, want %q", state.VaultPath.Peek(), root)
		}
		time.Sleep(15 * time.Millisecond)
		tt.Frame()
	}

	folder, err := state.CreateFolder(ctx, "", "Notes")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if _, err := state.CreateDocument(ctx, folder.ID, "Child Note", nil); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	tt.Frame()
	if !tt.HasExactText("Notes") || !tt.HasExactText("Child Note") {
		t.Fatalf("expected expanded folder and child note; texts=%v", tt.Texts())
	}

	state.ToggleFolderExpanded(folder.ID)
	tt.Frame()
	if tt.HasExactText("Child Note") {
		t.Fatalf("expected Child Note hidden when parent folder is collapsed; texts=%v", tt.Texts())
	}
	if !tt.HasExactText("Notes") {
		t.Fatal("expected collapsed folder row to remain visible")
	}

	state.ExpandAllFolders()
	tt.Frame()
	if !tt.HasExactText("Child Note") {
		t.Fatal("expected Child Note visible after ExpandAllFolders")
	}
}

func TestSettingsModalTabsAndAppearanceControls(t *testing.T) {
	ui.TakeTurn(t)
	state := desktop.NewShellState(nil)
	state.OpenSettingsTab(desktop.SettingsTabAppearance)

	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()
	if !tt.HasText("外观与语言") || !tt.HasText("界面语言") || !tt.HasText("主题模式") {
		t.Fatalf("expected Appearance settings controls; texts=%v", tt.Texts())
	}
	if err := tt.Click("English"); err != nil {
		t.Fatalf("Click English: %v", err)
	}
	tt.Frame()
	if state.Locale.Peek() != desktop.LocaleEN || !tt.HasText("Appearance & Language") {
		t.Fatalf("expected English settings after switching locale; locale=%q texts=%v", state.Locale.Peek(), tt.Texts())
	}
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("Click Dark: %v", err)
	}
	tt.Frame()
	if state.ThemeMode.Peek() != desktop.ThemeModeDark {
		t.Fatalf("ThemeMode = %q, want %q", state.ThemeMode.Peek(), desktop.ThemeModeDark)
	}
}

func TestOpenOrInitVaultAutoInitializesPlainDirectoryWhenEmpty(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	dir := t.TempDir()

	meta, err := state.OpenOrInitVault(ctx, dir)
	if err != nil {
		t.Fatalf("OpenOrInitVault(empty plain dir) failed: %v", err)
	}
	if meta.VaultID == "" || state.VaultPath.Peek() != dir {
		t.Fatalf("unexpected vault meta=%+v path=%q", meta, state.VaultPath.Peek())
	}
}

func TestUntitledDocumentHeaderRenameAndInlineFolderRename(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()

	// Toggle view button must not appear in the editor tab bar.
	if tt.HasText("切换视图") || tt.HasText("Toggle View") {
		t.Fatalf("unexpected Toggle View button in tab bar; texts=%v", tt.Texts())
	}

	// Create two untitled documents directly (no modal/form).
	tab1, err := state.CreateUntitledDocument(ctx, "")
	if err != nil {
		t.Fatalf("CreateUntitledDocument #1: %v", err)
	}
	tab2, err := state.CreateUntitledDocument(ctx, "")
	if err != nil {
		t.Fatalf("CreateUntitledDocument #2: %v", err)
	}
	if tab1.Title != "未命名" || tab2.Title != "未命名 1" {
		t.Fatalf("untitled names = (%q, %q), want (未命名, 未命名 1)", tab1.Title, tab2.Title)
	}

	// Confirm legacy Node Actions dialog trigger is removed.
	if tt.HasText("节点操作") || tt.HasText("Node Actions") {
		t.Fatalf("unexpected legacy Node Actions button; texts=%v", tt.Texts())
	}

	// Editing the editor top title input updates both the tree and the active tab.
	state.DocTitleInput.Set("架构笔记")
	state.CommitDocTitleNow()
	tt.Frame()
	if !tt.HasExactText("架构笔记") {
		t.Fatalf("expected renamed note title in tree/tabs; texts=%v", tt.Texts())
	}
	tabs, _ := state.ListTabs(ctx)
	var activeTitle string
	for _, tab := range tabs {
		if tab.ID == tab2.ID {
			activeTitle = tab.Title
		}
	}
	if activeTitle != "架构笔记" {
		t.Fatalf("active tab title = %q, want 架构笔记", activeTitle)
	}

	// Breadcrumb nav bar displays active document and Backlinks/More actions.
	if !tt.HasText("双链") || !tt.HasText("文档操作") {
		t.Fatalf("expected Backlinks and Document Actions in nav bar; texts=%v", tt.Texts())
	}

	// Create folder directly in tree and commit inline rename (no quick-create dialog card).
	folder, err := state.CreateUntitledFolder(ctx, "")
	if err != nil {
		t.Fatalf("CreateUntitledFolder: %v", err)
	}
	tt.Frame()
	if state.RenamingNodeID.Peek() != folder.ID {
		t.Fatalf("RenamingNodeID = %q, want %q", state.RenamingNodeID.Peek(), folder.ID)
	}
	if tt.HasText("将创建在") || tt.HasText("创建文件夹") {
		t.Fatalf("unexpected legacy folder creation form; texts=%v", tt.Texts())
	}
	state.RenamingTitle.Set("项目资料")
	state.CommitInlineRename()
	tt.Frame()
	if state.RenamingNodeID.Peek() != "" {
		t.Fatalf("expected inline rename to exit after commit, got %q", state.RenamingNodeID.Peek())
	}
	if !tt.HasExactText("项目资料") {
		t.Fatalf("expected renamed folder in tree; texts=%v", tt.Texts())
	}

	// Drag-and-drop move and reorder in the document tree (replaces Node Actions dialog).
	if err := state.MoveAndOrderNode(ctx, tab1.DocID, folder.ID, desktop.TreeDropInside); err != nil {
		t.Fatalf("MoveAndOrderNode(inside): %v", err)
	}
	tt.Frame()
	if err := state.MoveAndOrderNode(ctx, tab2.DocID, tab1.DocID, desktop.TreeDropBefore); err != nil {
		t.Fatalf("MoveAndOrderNode(before): %v", err)
	}
	tt.Frame()
	items := state.TreeItems.Peek()
	var childIDs []string
	for _, it := range items {
		if it.ParentID == folder.ID {
			childIDs = append(childIDs, it.ID)
		}
	}
	if !slices.Equal(childIDs, []string{tab2.DocID, tab1.DocID}) {
		t.Fatalf("folder children order = %v, want [%s %s]", childIDs, tab2.DocID, tab1.DocID)
	}
	// Dropping a folder into its own descendant must be ignored safely.
	if err := state.MoveAndOrderNode(ctx, folder.ID, tab2.DocID, desktop.TreeDropInside); err != nil {
		t.Fatalf("MoveAndOrderNode(cycle) should be ignored, got err: %v", err)
	}
	// Dropping a node to root appends it back to vault root.
	if err := state.MoveAndOrderNode(ctx, tab2.DocID, "", desktop.TreeDropRoot); err != nil {
		t.Fatalf("MoveAndOrderNode(root): %v", err)
	}
	tt.Frame()
	for _, it := range state.TreeItems.Peek() {
		if it.ID == tab2.DocID && it.ParentID != "" {
			t.Fatalf("expected %s at root after TreeDropRoot, got parent %q", tab2.DocID, it.ParentID)
		}
	}
}

func TestDeleteNodeClosesTabAndPreventsDeletedNodeFlushError(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "Docs")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	doc, err := state.CreateDocument(ctx, folder.ID, "Open Doc", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	// Mark active tab dirty as if the user edited before deleting.
	if err := state.NotifyEditorDirty(ctx, doc.ID); err != nil {
		t.Fatalf("NotifyEditorDirty: %v", err)
	}

	// Deleting the parent folder cascade-deletes the open document and must close its tab.
	if _, err := state.DeleteNode(ctx, folder.ID); err != nil {
		t.Fatalf("DeleteNode(folder): %v", err)
	}
	if state.HasOpenTabs() {
		t.Fatalf("expected open tab for deleted descendant doc to be closed")
	}
	if _, err := state.OnWindowBlur(ctx); err != nil {
		t.Fatalf("OnWindowBlur after deleting open doc failed: %v", err)
	}
}

func TestEmptyParagraphDoesNotMarkNewEmptyDocumentDirty(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "Blank", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	rt.mu.Lock()
	rt.buf = desktop.EditorBuffer{
		DocID: doc.ID,
		Dirty: false,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"id":      "p-initial",
					"content": []any{},
				},
			},
		},
	}
	rt.mu.Unlock()
	status, err := state.ProbeDirtyBuffer(ctx)
	if err != nil {
		t.Fatalf("ProbeDirtyBuffer: %v", err)
	}
	if status.Dirty {
		t.Fatalf("expected normalized single empty paragraph not to mark blank document dirty")
	}
}

func waitForCondition(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func siblingIDs(state *desktop.ShellState, parentID string) []string {
	var ids []string
	for _, it := range state.TreeItems.Peek() {
		if it.ParentID == parentID {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

func TestTreeDragReorderSameLevelNoFlicker(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	iptv, err := state.CreateDocument(ctx, "", "IPTV", nil)
	if err != nil {
		t.Fatalf("CreateDocument(IPTV): %v", err)
	}
	firstDoc, err := state.CreateDocument(ctx, "", "第一篇文档", nil)
	if err != nil {
		t.Fatalf("CreateDocument(第一篇文档): %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "目录A")
	if err != nil {
		t.Fatalf("CreateFolder(目录A): %v", err)
	}
	child1, err := state.CreateDocument(ctx, folder.ID, "子文档1", nil)
	if err != nil {
		t.Fatalf("CreateDocument(子文档1): %v", err)
	}
	child2, err := state.CreateDocument(ctx, folder.ID, "子文档2", nil)
	if err != nil {
		t.Fatalf("CreateDocument(子文档2): %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(state), 1024, 720)
	tt.Frame()

	iptvRect, ok := tt.Find("IPTV")
	if !ok {
		t.Fatalf("IPTV row not found")
	}
	firstRect, ok := tt.Find("第一篇文档")
	if !ok {
		t.Fatalf("第一篇文档 row not found")
	}

	// Drag 第一篇文档 onto the upper part of IPTV (even the top 2px edge where
	// an in-flow drop indicator previously pushed the row down and caused flicker).
	from := ui.Point{X: firstRect.X + firstRect.W/2, Y: firstRect.Y + firstRect.H/2}
	hoverTop := ui.Point{X: iptvRect.X + iptvRect.W/2, Y: iptvRect.Y + 2}
	tt.MoveTo(from)
	tt.PressButton(from, 0, 1)
	tt.MoveTo(hoverTop)
	for i := range 5 {
		tt.Frame()
		gotRect, ok := tt.Find("IPTV")
		if !ok {
			t.Fatalf("frame %d: IPTV row disappeared during drag", i)
		}
		if gotRect != iptvRect {
			t.Fatalf("frame %d: IPTV bounds shifted during drag: got %+v, want %+v", i, gotRect, iptvRect)
		}
		if state.DropTargetID.Peek() != iptv.ID || state.DropZone.Peek() != string(desktop.TreeDropBefore) {
			t.Fatalf("frame %d: drop indicator unstable: target=%q zone=%q, want target=%q zone=before",
				i, state.DropTargetID.Peek(), state.DropZone.Peek(), iptv.ID)
		}
	}
	tt.ReleaseButton(hoverTop, 0)
	waitForCondition(t, tt, "第一篇文档 reordered before IPTV at root", func() bool {
		return slices.Equal(siblingIDs(state, ""), []string{firstDoc.ID, iptv.ID, folder.ID})
	})
	if got := siblingIDs(state, iptv.ID); len(got) != 0 {
		t.Fatalf("expected IPTV to stay childless, got children %v", got)
	}

	// Now reorder two siblings inside 目录A: drag 子文档2 above 子文档1.
	c1Rect, ok := tt.Find("子文档1")
	if !ok {
		t.Fatalf("子文档1 row not found")
	}
	c2Rect, ok := tt.Find("子文档2")
	if !ok {
		t.Fatalf("子文档2 row not found")
	}
	fromC2 := ui.Point{X: c2Rect.X + c2Rect.W/2, Y: c2Rect.Y + c2Rect.H/2}
	toAboveC1 := ui.Point{X: c1Rect.X + c1Rect.W/2, Y: c1Rect.Y + c1Rect.H*0.2}
	tt.MoveTo(fromC2)
	tt.PressButton(fromC2, 0, 1)
	tt.MoveTo(toAboveC1)
	for i := range 3 {
		tt.Frame()
		if state.DropTargetID.Peek() != child1.ID || state.DropZone.Peek() != string(desktop.TreeDropBefore) {
			t.Fatalf("frame %d: nested drop unstable: target=%q zone=%q", i, state.DropTargetID.Peek(), state.DropZone.Peek())
		}
	}
	tt.ReleaseButton(toAboveC1, 0)
	waitForCondition(t, tt, "子文档2 reordered before 子文档1 inside 目录A", func() bool {
		return slices.Equal(siblingIDs(state, folder.ID), []string{child2.ID, child1.ID})
	})

	// Drag IPTV onto the center of 目录A to move it inside the folder.
	iptvRect, ok = tt.Find("IPTV")
	if !ok {
		t.Fatalf("IPTV row not found")
	}
	folderRect, ok := tt.Find("目录A")
	if !ok {
		t.Fatalf("目录A row not found")
	}
	fromIPTV := ui.Point{X: iptvRect.X + iptvRect.W/2, Y: iptvRect.Y + iptvRect.H/2}
	toFolderMid := ui.Point{X: folderRect.X + folderRect.W/2, Y: folderRect.Y + folderRect.H/2}
	tt.MoveTo(fromIPTV)
	tt.PressButton(fromIPTV, 0, 1)
	tt.MoveTo(toFolderMid)
	tt.Frame()
	if state.DropTargetID.Peek() != folder.ID || state.DropZone.Peek() != string(desktop.TreeDropInside) {
		t.Fatalf("folder center drop got target=%q zone=%q, want %q inside", state.DropTargetID.Peek(), state.DropZone.Peek(), folder.ID)
	}
	tt.ReleaseButton(toFolderMid, 0)
	waitForCondition(t, tt, "IPTV moved inside 目录A", func() bool {
		return slices.Equal(siblingIDs(state, folder.ID), []string{child2.ID, child1.ID, iptv.ID})
	})
}

func TestSingleSettingsButtonAndTreeBadgesAndSelectionCoexistence(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "资料")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	doc, err := state.CreateUntitledDocument(ctx, folder.ID)
	if err != nil {
		t.Fatalf("CreateUntitledDocument: %v", err)
	}

	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()

	// 1. Only a single bottom Settings button should exist (inside the left ribbon),
	// not a duplicate gear button in the explorer footer.
	var footerSettings []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Name == "设置" && info.Role == ui.RoleButton && info.Bounds.Y > 700 {
			footerSettings = append(footerSettings, info)
		}
	}
	if len(footerSettings) != 1 {
		t.Fatalf("bottom settings buttons = %d (%+v), want 1", len(footerSettings), footerSettings)
	}
	if footerSettings[0].Bounds.X >= 40 {
		t.Fatalf("expected sole bottom settings button in 40px ribbon, got bounds=%+v", footerSettings[0].Bounds)
	}

	// 2. Document tree renders Obsidian-style uppercase type/extension badges on the right
	// for non-default document types, while omitting badges for folders and KDoc notes.
	state.TreeItems.Set([]desktop.TreeItem{
		{ID: folder.ID, Kind: vault.NodeKindFolder, Title: "资料", HasChildren: true},
		{ID: doc.DocID, Kind: vault.NodeKindDocument, DocType: "kdoc", Title: "原生文档", ParentID: folder.ID, Depth: 1},
		{ID: "pdf-1", Kind: vault.NodeKindDocument, DocType: "file", Filename: "模型驱动软件开发.pdf", MimeType: "application/pdf", Title: "模型驱动软件开发", ParentID: folder.ID, Depth: 1},
		{ID: "svg-1", Kind: vault.NodeKindDocument, DocType: "file", Filename: "流程图.svg", MimeType: "image/svg+xml", Title: "流程图", ParentID: folder.ID, Depth: 1},
		{ID: "md-1", Kind: vault.NodeKindDocument, DocType: "markdown", Filename: "README.md", MimeType: "text/markdown", Title: "说明", ParentID: folder.ID, Depth: 1},
		{ID: "draw-1", Kind: vault.NodeKindDocument, DocType: "drawing", Filename: "board.drawing.json", MimeType: "application/vnd.docfabric.drawing+json", Title: "画板 12", ParentID: folder.ID, Depth: 1},
	})
	tt.Frame()
	for _, badge := range []string{"PDF", "SVG", "MD", "DRAW"} {
		if !tt.HasExactText(badge) {
			t.Fatalf("expected tree badge %q; texts=%v", badge, tt.Texts())
		}
	}
	if tt.HasExactText("KDOC") || tt.HasExactText("JSON") {
		t.Fatalf("unexpected badge KDOC/JSON in tree; texts=%v", tt.Texts())
	}

	// 3. Selecting a folder while a document tab is active keeps both states distinct
	// (no duplicate solid active highlight; SelectedNodeID remains the folder).
	state.SelectNode(folder.ID)
	tt.Frame()
	if state.SelectedNodeID.Peek() != folder.ID {
		t.Fatalf("SelectedNodeID = %q, want %q", state.SelectedNodeID.Peek(), folder.ID)
	}
	if state.ActiveTabDocID() != doc.DocID {
		t.Fatalf("ActiveTabDocID = %q, want %q", state.ActiveTabDocID(), doc.DocID)
	}
	// Clicking folder row toggles without disturbing the active document tab.
	imgBefore := tt.Image()
	if imgBefore == nil {
		t.Fatal("expected rendered image")
	}
	folderRect, ok := tt.Find("资料")
	if !ok {
		t.Fatal("folder row 资料 not found")
	}
	docRect, ok := tt.Find("原生文档")
	if !ok {
		t.Fatal("doc row 原生文档 not found")
	}
	// Sample interior background pixels away from text/icons on the right edge of each row:
	// active doc uses filled Selection background, selected folder uses neutral Surface fill.
	fx := int(folderRect.X + folderRect.W - 8)
	fy := int(folderRect.Y + folderRect.H/2)
	dx := int(docRect.X + docRect.W - 8)
	dy := int(docRect.Y + docRect.H/2)
	fc := imgBefore.RGBAAt(fx, fy)
	dc := imgBefore.RGBAAt(dx, dy)
	if fc == dc {
		t.Fatalf("selected folder fill %+v must differ from active doc fill %+v", fc, dc)
	}
}

func TestBreadcrumbInlineRenameAndDocTypeSpecificToolbarMenus(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()

	// Create one node of each type.
	folder, err := state.CreateFolder(ctx, "", "系列目录")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	kdocNode, err := state.CreateDocument(ctx, folder.ID, "KDoc笔记", nil)
	if err != nil {
		t.Fatalf("CreateDocument(kdoc): %v", err)
	}
	v := state.App().ActiveVault()
	mdNode, err := state.App().CreateMarkdownDocument(ctx, &folder.ID, "README", "README.md", []byte("# Hello\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument: %v", err)
	}
	pdfBytes := []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\n%%EOF\n")
	pdfRec, err := v.StoreBlobObject(ctx, "test.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	pdfNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		ParentID: &folder.ID,
		Title:    "测试PDF",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256, Filename: "test.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}
	drawNode, err := state.CreateUntitledDrawing(ctx, folder.ID)
	if err != nil {
		t.Fatalf("CreateUntitledDrawing: %v", err)
	}
	fileRec, err := v.StoreBlobObject(ctx, "notes.txt", "text/plain", []byte("hello attachment"))
	if err != nil {
		t.Fatalf("StoreBlobObject(txt): %v", err)
	}
	fileNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		ParentID: &folder.ID,
		Title:    "说明附件",
		Payload: &vault.ObjectRef{
			ObjectID: fileRec.SHA256, Filename: "notes.txt", MimeType: "text/plain", ByteSize: fileRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}

	// 1. KDoc: shows AI button + Backlinks button; More menu has Export submenu, NOT Whole-doc AI.
	if _, err := state.OpenTab(ctx, kdocNode.ID); err != nil {
		t.Fatalf("OpenTab(kdoc): %v", err)
	}
	tt.Frame()
	if !tt.HasText("整篇文档 AI 操作") || !tt.HasText("双链") {
		t.Fatalf("expected AI button and Backlinks button for kdoc; texts=%v", tt.Texts())
	}
	if err := tt.Click("文档操作"); err != nil {
		t.Fatalf("Click 文档操作 (kdoc): %v", err)
	}
	tt.Frame()
	kdocMenu := tt.Menu()
	if !slices.Contains(kdocMenu, "导出") {
		t.Fatalf("kdoc More menu missing 导出: %v", kdocMenu)
	}
	if slices.Contains(kdocMenu, "整篇文档 AI 操作") {
		t.Fatalf("kdoc More menu should move 整篇文档 AI 操作 to toolbar: %v", kdocMenu)
	}
	tt.CloseMenu()

	// Breadcrumb inline rename: start -> edit -> commit persists title.
	state.StartBreadcrumbRename(kdocNode.ID, "KDoc笔记")
	tt.Frame()
	if !state.BreadcrumbRenaming.Peek() {
		t.Fatal("expected BreadcrumbRenaming to be true")
	}
	state.BreadcrumbTitleInput.Set("KDoc已重命名")
	state.CommitBreadcrumbRename()
	tt.Frame()
	if state.BreadcrumbRenaming.Peek() {
		t.Fatal("expected BreadcrumbRenaming to be false after commit")
	}
	if !tt.HasExactText("KDoc已重命名") {
		t.Fatalf("expected renamed KDoc title in UI; texts=%v", tt.Texts())
	}

	// Cancel keeps original title unchanged.
	state.StartBreadcrumbRename(kdocNode.ID, "KDoc已重命名")
	tt.Frame()
	state.BreadcrumbTitleInput.Set("不应保存")
	state.CancelBreadcrumbRename()
	tt.Frame()
	if tt.HasExactText("不应保存") {
		t.Fatalf("cancelled rename should not persist; texts=%v", tt.Texts())
	}

	// 2. Markdown: shows icon mode buttons + Convert to KDoc icon, NOT AI/Backlinks.
	if _, err := state.OpenTab(ctx, mdNode.ID); err != nil {
		t.Fatalf("OpenTab(md): %v", err)
	}
	tt.Frame()
	for _, want := range []string{"源码", "分屏", "阅读", "转为 KDoc"} {
		if !tt.HasText(want) {
			t.Fatalf("markdown nav bar missing icon button %q; texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("整篇文档 AI 操作") || tt.HasText("双链") {
		t.Fatalf("markdown nav bar should not show kdoc-only AI/Backlinks; texts=%v", tt.Texts())
	}
	if err := tt.Click("文档操作"); err != nil {
		t.Fatalf("Click 文档操作 (md): %v", err)
	}
	tt.Frame()
	mdMenu := tt.Menu()
	if !slices.Contains(mdMenu, "转为 KDoc") || slices.Contains(mdMenu, "整篇文档 AI 操作") || slices.Contains(mdMenu, "导出") {
		t.Fatalf("unexpected markdown More menu: %v", mdMenu)
	}
	tt.CloseMenu()

	// 3. PDF: shows Export Annotated PDF icon button, NOT AI/Backlinks.
	if _, err := state.OpenTab(ctx, pdfNode.ID); err != nil {
		t.Fatalf("OpenTab(pdf): %v", err)
	}
	tt.Frame()
	if !tt.HasText("导出带批注 PDF") {
		t.Fatalf("pdf nav bar missing 导出带批注 PDF icon button; texts=%v", tt.Texts())
	}
	if tt.HasText("整篇文档 AI 操作") || tt.HasText("双链") {
		t.Fatalf("pdf nav bar should not show kdoc-only AI/Backlinks; texts=%v", tt.Texts())
	}
	if err := tt.Click("文档操作"); err != nil {
		t.Fatalf("Click 文档操作 (pdf): %v", err)
	}
	tt.Frame()
	pdfMenu := tt.Menu()
	if !slices.Contains(pdfMenu, "导出带批注 PDF") || !slices.Contains(pdfMenu, "导出原文件") || slices.Contains(pdfMenu, "整篇文档 AI 操作") {
		t.Fatalf("unexpected pdf More menu: %v", pdfMenu)
	}
	tt.CloseMenu()

	// 4. Drawing: shows Save icon button, NOT AI/Backlinks.
	if _, err := state.OpenTab(ctx, drawNode.DocID); err != nil {
		t.Fatalf("OpenTab(drawing): %v", err)
	}
	tt.Frame()
	if !tt.HasText("保存") {
		t.Fatalf("drawing nav bar missing 保存 icon button; texts=%v", tt.Texts())
	}
	if tt.HasText("整篇文档 AI 操作") || tt.HasText("双链") {
		t.Fatalf("drawing nav bar should not show kdoc-only AI/Backlinks; texts=%v", tt.Texts())
	}

	// 5. Generic file: More menu has file actions, NOT AI/Backlinks/Export submenu.
	if _, err := state.OpenTab(ctx, fileNode.ID); err != nil {
		t.Fatalf("OpenTab(file): %v", err)
	}
	tt.Frame()
	if tt.HasText("整篇文档 AI 操作") || tt.HasText("双链") {
		t.Fatalf("file nav bar should not show kdoc-only AI/Backlinks; texts=%v", tt.Texts())
	}
	if err := tt.Click("文档操作"); err != nil {
		t.Fatalf("Click 文档操作 (file): %v", err)
	}
	tt.Frame()
	fileMenu := tt.Menu()
	if !slices.Contains(fileMenu, "用系统默认应用打开") || !slices.Contains(fileMenu, "替换原文件") || !slices.Contains(fileMenu, "导出原文件") {
		t.Fatalf("unexpected file More menu: %v", fileMenu)
	}
	if slices.Contains(fileMenu, "整篇文档 AI 操作") || slices.Contains(fileMenu, "导出") {
		t.Fatalf("file More menu should not contain kdoc items: %v", fileMenu)
	}
	tt.CloseMenu()
}

func TestExplorerContextMenus(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	tt.Frame()

	// Without an open vault, right-clicking blank space in the explorer shows no menu.
	tt.RightClickAt(ui.Point{X: 140, Y: 400})
	tt.Frame()
	if menu := tt.Menu(); len(menu) != 0 {
		t.Fatalf("expected no context menu without active vault, got %v", menu)
	}

	if _, err := state.CreateVault(ctx, t.TempDir()); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "目录")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "根文档", nil)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	state.SelectNode(folder.ID)
	tt.Frame()

	waitForItemCount := func(want int) []desktop.TreeItem {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			items := state.TreeItems.Peek()
			if len(items) == want {
				return items
			}
			time.Sleep(10 * time.Millisecond)
		}
		items := state.TreeItems.Peek()
		t.Fatalf("timed out waiting for %d tree items, got %d (status=%q, items=%+v)", want, len(items), state.StatusMessage.Peek(), items)
		return nil
	}

	// 1. Blank area right-click shows root-creation items even when a folder is selected.
	tt.RightClickAt(ui.Point{X: 140, Y: 500})
	tt.Frame()
	blankMenu := tt.Menu()
	if !slices.Equal(blankMenu, []string{"在此新建文档", "在此新建文件夹", "在此新建画板"}) {
		t.Fatalf("blank area menu = %v, want [在此新建文档 在此新建文件夹 在此新建画板]", blankMenu)
	}
	tt.ChooseMenuItem("在此新建文档")
	items := waitForItemCount(3)
	var rootNoteID string
	for _, it := range items {
		if it.ID != folder.ID && it.ID != doc.ID {
			if it.ParentID != "" {
				t.Fatalf("blank area new note parent = %q, want root", it.ParentID)
			}
			rootNoteID = it.ID
		}
	}
	if rootNoteID == "" {
		t.Fatal("expected root note created from blank area menu")
	}

	tt.Frame()
	tt.RightClickAt(ui.Point{X: 140, Y: 500})
	tt.Frame()
	tt.ChooseMenuItem("在此新建文件夹")
	items = waitForItemCount(4)
	var rootFolderID string
	for _, it := range items {
		if it.ID != folder.ID && it.ID != doc.ID && it.ID != rootNoteID {
			if it.ParentID != "" || it.Kind != vault.NodeKindFolder {
				t.Fatalf("blank area new folder = %+v, want root folder", it)
			}
			rootFolderID = it.ID
		}
	}
	state.CancelInlineRename()

	tt.Frame()
	tt.RightClickAt(ui.Point{X: 140, Y: 500})
	tt.Frame()
	tt.ChooseMenuItem("在此新建画板")
	items = waitForItemCount(5)
	var rootDrawingID string
	for _, it := range items {
		if it.ID != folder.ID && it.ID != doc.ID && it.ID != rootNoteID && it.ID != rootFolderID {
			if it.ParentID != "" || it.DocType != string(vault.DocTypeDrawing) {
				t.Fatalf("blank area new drawing = %+v, want root drawing", it)
			}
			rootDrawingID = it.ID
		}
	}
	if rootDrawingID == "" {
		t.Fatal("expected root drawing created from blank area menu")
	}

	// 2. Folder node right-click shows child note, child folder, and child drawing.
	tt.Frame()
	if err := tt.RightClick("目录"); err != nil {
		t.Fatalf("RightClick 目录: %v", err)
	}
	tt.Frame()
	folderMenu := tt.Menu()
	for _, want := range []string{"新建子文档", "新建子文件夹", "新建子画板"} {
		if !slices.Contains(folderMenu, want) {
			t.Fatalf("folder menu missing %q: %v", want, folderMenu)
		}
	}
	for _, unwanted := range []string{"在此新建文档", "在此新建文件夹", "在此新建画板"} {
		if slices.Contains(folderMenu, unwanted) {
			t.Fatalf("folder menu should not contain %q: %v", unwanted, folderMenu)
		}
	}
	tt.ChooseMenuItem("新建子文件夹")
	items = waitForItemCount(6)
	var childFolderID string
	for _, it := range items {
		if it.ParentID == folder.ID && it.Kind == vault.NodeKindFolder {
			childFolderID = it.ID
		}
	}
	if childFolderID == "" {
		t.Fatalf("expected child folder under %s, items=%+v", folder.ID, items)
	}
	state.CancelInlineRename()

	// 3. Document node right-click shows child note & child drawing, NOT child folder,
	// and creates children directly under the document rather than at root.
	tt.Frame()
	if err := tt.RightClick("根文档"); err != nil {
		t.Fatalf("RightClick 根文档: %v", err)
	}
	tt.Frame()
	docMenu := tt.Menu()
	for _, want := range []string{"新建子文档", "新建子画板"} {
		if !slices.Contains(docMenu, want) {
			t.Fatalf("doc menu missing %q: %v", want, docMenu)
		}
	}
	for _, unwanted := range []string{"新建子文件夹", "在此新建文档", "在此新建文件夹", "在此新建画板"} {
		if slices.Contains(docMenu, unwanted) {
			t.Fatalf("doc menu should not contain %q: %v", unwanted, docMenu)
		}
	}
	tt.ChooseMenuItem("新建子文档")
	items = waitForItemCount(7)
	var childDocID string
	for _, it := range items {
		if it.ParentID == doc.ID && it.Kind == vault.NodeKindDocument && it.DocType == string(vault.DocTypeKDoc) {
			childDocID = it.ID
		}
	}
	if childDocID == "" {
		t.Fatalf("expected child note under doc %s, items=%+v", doc.ID, items)
	}

	// Container document (now has a child) still must not offer 新建子文件夹.
	tt.Frame()
	if err := tt.RightClick("根文档"); err != nil {
		t.Fatalf("RightClick container 根文档: %v", err)
	}
	tt.Frame()
	containerDocMenu := tt.Menu()
	if slices.Contains(containerDocMenu, "新建子文件夹") {
		t.Fatalf("container doc menu should not contain 新建子文件夹: %v", containerDocMenu)
	}
	tt.ChooseMenuItem("新建子画板")
	items = waitForItemCount(8)
	var childDrawingID string
	for _, it := range items {
		if it.ParentID == doc.ID && it.DocType == string(vault.DocTypeDrawing) {
			childDrawingID = it.ID
		}
	}
	if childDrawingID == "" {
		t.Fatalf("expected child drawing under doc %s, items=%+v", doc.ID, items)
	}
}
