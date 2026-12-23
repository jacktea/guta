package desktop_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/vault"
)

func TestDesktopFileCardExternalEditWritebackAndActions(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault-file-card")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer state.CloseVault()
	bridge := desktop.NewHostBridge(state, "sample")
	tmp := t.TempDir()

	// Import a generic text file with preserve_format default.
	src := filepath.Join(tmp, "draft.txt")
	if err := os.WriteFile(src, []byte("original uniqueDesktopCard"), 0o644); err != nil {
		t.Fatal(err)
	}
	imp, err := bridge.ImportFile(ctx, appImportRequest(src))
	if err != nil {
		t.Fatalf("bridge.ImportFile: %v", err)
	}
	nodeID := imp.RootNodeID
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	node, err := state.App().GetNode(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if node.DocType != vault.DocTypeFile || node.Payload == nil || node.Payload.Filename != "draft.txt" {
		t.Fatalf("imported file node = %+v", node)
	}

	tab, err := state.OpenTab(ctx, nodeID)
	if err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if tab.DocType != "file" || tab.MimeType != "text/plain" || tab.Filename != "draft.txt" ||
		tab.ObjectID != node.Payload.ObjectID || !tab.ObjectReady {
		t.Fatalf("file tab metadata = %+v", tab)
	}
	active, err := bridge.GetActiveDocument(ctx)
	if err != nil {
		t.Fatalf("GetActiveDocument: %v", err)
	}
	if active.DocType != "file" || active.MimeType != "text/plain" || active.Filename != "draft.txt" || active.FileCard == nil {
		t.Fatalf("active file document = %+v", active)
	}

	card, err := bridge.GetFileCard(ctx, nodeID)
	if err != nil {
		t.Fatalf("GetFileCard: %v", err)
	}
	if card.Filename != "draft.txt" || card.MimeType != "text/plain" || card.ByteSize != int64(len("original uniqueDesktopCard")) ||
		card.SHA256 != node.Payload.ObjectID || card.SHA256 == "" || !card.ObjectReady {
		t.Fatalf("file card metadata = %+v", card)
	}
	if !strings.Contains(card.Summary, "uniqueDesktopCard") || len(card.Anchors) == 0 || card.Anchors[0] != "sec_1" {
		t.Fatalf("file card summary/anchors = %q %+v", card.Summary, card.Anchors)
	}
	if card.CanConvertToKDoc {
		t.Fatalf("txt file card should not advertise KDoc conversion")
	}
	if state.FileCard.Peek() == nil || state.FileCard.Peek().NodeID != nodeID {
		t.Fatalf("FileCard signal = %+v", state.FileCard.Peek())
	}

	// External Edit Copy + fsnotify change notification + one-click writeback.
	var opened []string
	state.App().SetFileOpener(func(path string) error {
		opened = append(opened, path)
		return nil
	})
	sess, err := bridge.OpenFileWithSystemApp(ctx, nodeID)
	if err != nil {
		t.Fatalf("OpenFileWithSystemApp: %v", err)
	}
	if len(opened) != 1 || opened[0] != sess.CopyPath {
		t.Fatalf("opener calls = %v, want %s", opened, sess.CopyPath)
	}
	wantCopy := filepath.Join(root, ".vault", "cache", "ext-edit", nodeID, "draft.txt")
	if sess.CopyPath != wantCopy {
		t.Fatalf("copy path = %q, want %q", sess.CopyPath, wantCopy)
	}
	if copied, err := os.ReadFile(sess.CopyPath); err != nil || string(copied) != "original uniqueDesktopCard" {
		t.Fatalf("copy content = %q err=%v", copied, err)
	}
	eventually(t, time.Second, "FileCard copy metadata", func() bool {
		c := state.FileCard.Peek()
		return c != nil && c.CopyPath == sess.CopyPath && c.CopyExists
	})

	newData := []byte("externally edited uniqueDesktopEdited")
	if err := os.WriteFile(sess.CopyPath, newData, 0o644); err != nil {
		t.Fatal(err)
	}
	detected, err := bridge.CheckExternalEditCopy(ctx, nodeID)
	if err != nil {
		t.Fatalf("CheckExternalEditCopy: %v", err)
	}
	if !detected.Changed || detected.CopySHA256 != vault.SumSHA256Hex(newData) {
		t.Fatalf("detected session = %+v", detected)
	}
	if c := state.FileCard.Peek(); c == nil || !c.ExternalEditChanged {
		t.Fatalf("FileCard signal did not surface external change: %+v", c)
	}

	wbInfo, err := bridge.WritebackExternalEdit(ctx, nodeID)
	if err != nil {
		t.Fatalf("WritebackExternalEdit: %v", err)
	}
	if wbInfo.Rev != node.Rev+1 || wbInfo.DocType != "file" {
		t.Fatalf("writeback NodeInfo = %+v", wbInfo)
	}
	wbNode, err := state.App().GetNode(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if wbNode.Payload == nil || wbNode.Payload.ObjectID != vault.SumSHA256Hex(newData) {
		t.Fatalf("writeback object = %+v, want %s", wbNode.Payload, vault.SumSHA256Hex(newData))
	}
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatal(err)
	}
	eventually(t, 2*time.Second, "FileCard writeback summary", func() bool {
		c := state.FileCard.Peek()
		return c != nil && !c.ExternalEditChanged && strings.Contains(c.Summary, "uniqueDesktopEdited")
	})

	// fsnotify watcher updates the native FileCard signal without explicit polling.
	if err := os.WriteFile(sess.CopyPath, []byte("watched external uniqueDesktopWatched"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, 3*time.Second, "FileCard watcher change signal", func() bool {
		c := state.FileCard.Peek()
		return c != nil && c.ExternalEditChanged && c.CopySHA256 == vault.SumSHA256Hex([]byte("watched external uniqueDesktopWatched"))
	})

	// Manual replace original file.
	replacement := filepath.Join(tmp, "replacement.txt")
	if err := os.WriteFile(replacement, []byte("manual replacement uniqueDesktopReplaced"), 0o644); err != nil {
		t.Fatal(err)
	}
	repInfo, err := bridge.ReplaceOriginalFile(ctx, nodeID, replacement)
	if err != nil {
		t.Fatalf("ReplaceOriginalFile: %v", err)
	}
	if repInfo.Rev != wbInfo.Rev+1 {
		t.Fatalf("replace rev = %d, want %d", repInfo.Rev, wbInfo.Rev+1)
	}

	// Export original file.
	exportPath := filepath.Join(tmp, "out", "original-copy.txt")
	expRes, err := bridge.ExportOriginalFile(ctx, nodeID, exportPath)
	if err != nil {
		t.Fatalf("ExportOriginalFile: %v", err)
	}
	exported, err := os.ReadFile(exportPath)
	if err != nil || !bytes.Equal(exported, []byte("manual replacement uniqueDesktopReplaced")) {
		t.Fatalf("exported original = %q err=%v", exported, err)
	}
	if expRes.OutPath != exportPath || expRes.SHA256 != vault.SumSHA256Hex(exported) {
		t.Fatalf("export result = %+v", expRes)
	}

	// Markdown node -> file card advertises conversion, bridge converts to KDoc.
	mdPath := filepath.Join(tmp, "convert.md")
	if err := os.WriteFile(mdPath, []byte("# Convert Card\n\nbody uniqueCardConvert\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mdImp, err := bridge.ImportFile(ctx, appImportRequest(mdPath))
	if err != nil {
		t.Fatalf("ImportFile(md): %v", err)
	}
	mdCard, err := bridge.GetFileCard(ctx, mdImp.RootNodeID)
	if err != nil {
		t.Fatalf("GetFileCard(md): %v", err)
	}
	if mdCard.DocType != "markdown" || !mdCard.CanConvertToKDoc {
		t.Fatalf("markdown file card = %+v", mdCard)
	}
	if _, err := state.OpenTab(ctx, mdImp.RootNodeID); err != nil {
		t.Fatalf("OpenTab(md): %v", err)
	}
	convInfo, err := bridge.ConvertNodeToKDoc(ctx, mdImp.RootNodeID)
	if err != nil {
		t.Fatalf("ConvertNodeToKDoc: %v", err)
	}
	if convInfo.DocType != "kdoc" || convInfo.Rev != 2 {
		t.Fatalf("converted NodeInfo = %+v, want kdoc rev 2", convInfo)
	}
	convNode, err := state.App().GetNode(ctx, mdImp.RootNodeID)
	if err != nil {
		t.Fatal(err)
	}
	if convNode.EffectiveDocType() != vault.DocTypeKDoc || convNode.Payload == nil || convNode.Payload.MimeType != vault.KDocMimeType || readDesktopNodeKDoc(t, state.App().ActiveVault(), convNode) == nil {
		t.Fatalf("converted node = %+v", convNode)
	}
	if state.FileCard.Peek() != nil && state.FileCard.Peek().NodeID == mdImp.RootNodeID {
		t.Fatalf("file card remained after conversion: %+v", state.FileCard.Peek())
	}

	// Native file card view renders metadata, snippet and localized actions.
	if _, err := state.OpenTab(ctx, nodeID); err != nil {
		t.Fatalf("OpenTab(file card): %v", err)
	}
	finalCard, err := bridge.GetFileCard(ctx, nodeID)
	if err != nil {
		t.Fatalf("GetFileCard(final): %v", err)
	}
	state.App().SetFileOpener(func(path string) error {
		opened = append(opened, path)
		return nil
	})
	tt := ui.NewTester(desktop.ShellView(state), 1200, 900)
	tt.Frame()
	for _, want := range []string{
		finalCard.Filename, "text/plain", finalCard.SHA256, "已抽取文本摘要", "uniqueDesktopReplaced",
		"用系统默认应用打开", "替换原文件", "导出原文件",
	} {
		if !tt.HasText(want) {
			t.Fatalf("zh file card missing %q; texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("用系统默认应用打开"); err != nil {
		t.Fatalf("Click open in system app: %v", err)
	}
	eventually(t, 2*time.Second, "UI open button invokes opener", func() bool {
		return len(opened) >= 2
	})
	state.SetLocale(desktop.LocaleEN)
	tt.Frame()
	for _, want := range []string{"Open in system app", "Replace original file", "Export original file", "Extracted text summary"} {
		if !tt.HasText(want) {
			t.Fatalf("en file card missing %q; texts=%v", want, tt.Texts())
		}
	}
}

func appImportRequest(path string) app.ImportFileRequest {
	return app.ImportFileRequest{FilePath: path}
}
