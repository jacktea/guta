package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

const fileCardSummaryMaxRunes = 1200

// FileCardInfo is the native UI/IPC model for a non-KDoc generic file card.
type FileCardInfo struct {
	NodeID              string   `json:"node_id"`
	Title               string   `json:"title"`
	DocType             string   `json:"doc_type"`
	Filename            string   `json:"filename"`
	MimeType            string   `json:"mime_type"`
	ByteSize            int64    `json:"byte_size"`
	SHA256              string   `json:"sha256"`
	ObjectID            string   `json:"object_id,omitempty"`
	ObjectReady         bool     `json:"object_ready"`
	Summary             string   `json:"summary"`
	Anchors             []string `json:"anchors,omitempty"`
	CanConvertToKDoc    bool     `json:"can_convert_to_kdoc"`
	CopyPath            string   `json:"copy_path,omitempty"`
	CopyExists          bool     `json:"copy_exists"`
	CopySHA256          string   `json:"copy_sha256,omitempty"`
	ExternalEditChanged bool     `json:"external_edit_changed"`
	ExternalDetectedAt  string   `json:"external_detected_at,omitempty"`
}

func truncateRunes(raw string, max int) string {
	if max <= 0 || utf8.RuneCountInString(raw) <= max {
		return raw
	}
	runes := []rune(raw)
	if max <= 1 {
		return string(runes[:max])
	}
	return string(runes[:max-1]) + "…"
}

// isGenericFileCardNode reports whether a node should render the native
// FileCard view instead of a dedicated Document Plugin in the reused WebView.
// KDoc, markdown, drawing, and PDF all have dedicated plugins; only generic
// file nodes (DOCX/PPTX/other non-PDF files) use the native card.
func isGenericFileCardNode(node *vault.Node) bool {
	if node == nil || node.Kind != vault.NodeKindDocument {
		return false
	}
	return node.EffectiveDocType() == vault.DocTypeFile && !vault.IsPDFNode(node)
}

func isGenericFileCardInfo(card *FileCardInfo) bool {
	if card == nil || card.DocType != string(vault.DocTypeFile) {
		return false
	}
	mime := strings.ToLower(strings.TrimSpace(card.MimeType))
	if idx := strings.IndexByte(mime, ';'); idx >= 0 {
		mime = strings.TrimSpace(mime[:idx])
	}
	if mime == "application/pdf" {
		return false
	}
	return !strings.HasSuffix(strings.ToLower(strings.TrimSpace(card.Filename)), ".pdf")
}

func isConvertibleFileExt(filename string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	return ext == "docx" || ext == "md" || ext == "markdown"
}

func canConvertNodeToKDoc(node *vault.Node) bool {
	if node == nil || node.Payload == nil {
		return false
	}
	switch node.EffectiveDocType() {
	case vault.DocTypeMarkdown:
		return true
	case vault.DocTypeFile:
		return isConvertibleFileExt(node.Payload.Filename)
	default:
		return false
	}
}

func canConvertTreeItemToKDoc(it TreeItem) bool {
	if it.Kind != vault.NodeKindDocument {
		return false
	}
	switch it.DocType {
	case string(vault.DocTypeMarkdown):
		return true
	case string(vault.DocTypeFile):
		return isConvertibleFileExt(it.Filename)
	default:
		return false
	}
}

func (st *ShellState) canConvertNodeToKDocByID(nodeID string) bool {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" || st == nil {
		return false
	}
	if it, ok := st.treeItemByID(nodeID); ok {
		return canConvertTreeItemToKDoc(it)
	}
	if st.app != nil {
		if v := st.app.ActiveVault(); v != nil {
			if node, err := v.GetNode(context.Background(), nodeID); err == nil && node != nil && !node.IsDeleted() {
				return canConvertNodeToKDoc(node)
			}
		}
	}
	return false
}

func (st *ShellState) fileCardForNode(ctx context.Context, v *vault.Vault, node *vault.Node) FileCardInfo {
	info := FileCardInfo{ObjectReady: true}
	if node == nil {
		return info
	}
	info.NodeID = node.ID
	info.Title = node.Title
	info.DocType = string(node.EffectiveDocType())
	info.MimeType = vault.NodeMimeType(node)
	info.CanConvertToKDoc = canConvertNodeToKDoc(node)
	if node.Payload != nil {
		info.Filename = node.Payload.Filename
		info.MimeType = node.Payload.MimeType
		info.ByteSize = node.Payload.ByteSize
		info.SHA256 = node.Payload.ObjectID
		info.ObjectID = node.Payload.ObjectID
	}
	if v != nil {
		info.ObjectReady = v.NodeObjectReady(node)
		blocks, err := v.IndexedBlocks(ctx, node.ID)
		if err == nil {
			var summaryParts []string
			for _, b := range blocks {
				if text := strings.TrimSpace(b.Text); text != "" {
					summaryParts = append(summaryParts, text)
				}
				if b.Anchor != "" {
					info.Anchors = append(info.Anchors, b.Anchor)
				}
			}
			info.Summary = truncateRunes(strings.Join(summaryParts, "\n\n"), fileCardSummaryMaxRunes)
		}
	}
	if st != nil && st.app != nil {
		if sess, ok := st.app.GetExternalEditSession(node.ID); ok {
			info.CopyPath = sess.CopyPath
			info.CopySHA256 = sess.CopySHA256
			info.ExternalEditChanged = sess.Changed
			info.ExternalDetectedAt = sess.DetectedAt
			if stat, err := os.Stat(sess.CopyPath); err == nil && stat.Mode().IsRegular() {
				info.CopyExists = true
			}
		}
	}
	return info
}

// GetFileCard builds the generic file card metadata + extracted snippet for a node.
func (st *ShellState) GetFileCard(ctx context.Context, nodeID string) (FileCardInfo, error) {
	if st == nil || st.app == nil {
		return FileCardInfo{}, errors.New("desktop: missing shell state")
	}
	v := st.app.ActiveVault()
	if v == nil {
		return FileCardInfo{}, app.ErrNoActiveVault
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return FileCardInfo{}, vault.ErrInvalidID
	}
	node, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return FileCardInfo{}, err
	}
	if node.IsDeleted() {
		return FileCardInfo{}, vault.ErrNodeDeleted
	}
	if node.Kind != vault.NodeKindDocument {
		return FileCardInfo{}, vault.ErrNotDocument
	}
	return st.fileCardForNode(ctx, v, node), nil
}

func (st *ShellState) publishFileCard(card *FileCardInfo) {
	if st == nil || st.FileCard == nil {
		return
	}
	var cp *FileCardInfo
	if card != nil {
		c := *card
		c.Anchors = append([]string(nil), card.Anchors...)
		cp = &c
	}
	st.publish(func() { st.FileCard.Set(cp) })
}

func (st *ShellState) scheduleFileCardIndexRefresh(nodeID string) {
	if st == nil || st.app == nil || nodeID == "" {
		return
	}
	go func() {
		v := st.app.ActiveVault()
		if v == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := v.WaitIndexing(ctx); err != nil {
			return
		}
		if st.ActiveTabDocID() != nodeID {
			return
		}
		card, err := st.GetFileCard(ctx, nodeID)
		if err != nil {
			return
		}
		if isGenericFileCardInfo(&card) {
			st.publishFileCard(&card)
		}
	}()
}

func (st *ShellState) handleExternalEditChanged(sess app.ExternalEditSession) {
	if st == nil {
		return
	}
	if st.ActiveTabDocID() == sess.NodeID {
		card, err := st.GetFileCard(context.Background(), sess.NodeID)
		if err == nil && isGenericFileCardInfo(&card) {
			st.publishFileCard(&card)
		}
	}
	if sess.Changed {
		t := textsForLocale(st.Locale.Peek())
		st.setStatus(fmt.Sprintf(t.ExternalEditChangedFmt, sess.Filename))
	}
}

func (st *ShellState) activeOrSelectedNodeID(nodeID string) string {
	if trimmed := strings.TrimSpace(nodeID); trimmed != "" {
		return trimmed
	}
	if active := strings.TrimSpace(st.ActiveTabDocID()); active != "" {
		return active
	}
	return strings.TrimSpace(st.SelectedNodeID.Peek())
}

// OpenFileWithSystemApp starts the External Edit Copy session for nodeID.
func (st *ShellState) OpenFileWithSystemApp(ctx context.Context, nodeID string) (app.ExternalEditSession, error) {
	if st == nil || st.app == nil {
		return app.ExternalEditSession{}, errors.New("desktop: missing shell state")
	}
	nodeID = st.activeOrSelectedNodeID(nodeID)
	sess, err := st.app.OpenExternalEditCopy(ctx, nodeID)
	if err != nil {
		st.setStatusError(err)
		return sess, err
	}
	if card, cerr := st.GetFileCard(ctx, nodeID); cerr == nil && isGenericFileCardInfo(&card) {
		st.publishFileCard(&card)
	}
	st.setStatus("Opened external edit copy: " + sess.CopyPath)
	return sess, nil
}

// WritebackExternalEdit persists an externally edited copy as a new Asset.
func (st *ShellState) WritebackExternalEdit(ctx context.Context, nodeID string) (vault.Node, error) {
	if st == nil || st.app == nil {
		return vault.Node{}, errors.New("desktop: missing shell state")
	}
	nodeID = st.activeOrSelectedNodeID(nodeID)
	node, err := st.app.WritebackExternalEdit(ctx, nodeID)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	_ = st.refresh(ctx, nodeID, fmt.Sprintf("Writeback saved: rev %d", node.Rev))
	if st.ActiveTabDocID() == nodeID {
		_ = st.applyActiveRuntime(ctx)
	}
	return *node, nil
}

// ReplaceOriginalFile manually replaces a node's blob from sourcePath.
func (st *ShellState) ReplaceOriginalFile(ctx context.Context, nodeID, sourcePath string) (vault.Node, error) {
	if st == nil || st.app == nil {
		return vault.Node{}, errors.New("desktop: missing shell state")
	}
	nodeID = st.activeOrSelectedNodeID(nodeID)
	node, err := st.app.ReplaceNodeOriginalFile(ctx, nodeID, sourcePath)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	_ = st.refresh(ctx, nodeID, fmt.Sprintf("Replaced original file: rev %d", node.Rev))
	if st.ActiveTabDocID() == nodeID {
		_ = st.applyActiveRuntime(ctx)
	}
	return *node, nil
}

// ExportOriginalFile copies a node's original blob out to outPath.
func (st *ShellState) ExportOriginalFile(ctx context.Context, nodeID, outPath string) (app.OriginalFileExportResult, error) {
	if st == nil || st.app == nil {
		return app.OriginalFileExportResult{}, errors.New("desktop: missing shell state")
	}
	nodeID = st.activeOrSelectedNodeID(nodeID)
	res, err := st.app.ExportNodeOriginalFile(ctx, nodeID, outPath)
	if err != nil {
		st.setStatusError(err)
		return app.OriginalFileExportResult{}, err
	}
	st.setStatus("Exported original file: " + res.OutPath)
	return *res, nil
}

// ConvertNodeToKDoc converts a markdown/DOCX node in place into KDoc.
func (st *ShellState) ConvertNodeToKDoc(ctx context.Context, nodeID string) (vault.Node, error) {
	if st == nil || st.app == nil {
		return vault.Node{}, errors.New("desktop: missing shell state")
	}
	nodeID = st.activeOrSelectedNodeID(nodeID)
	if st.ActiveTabDocID() == nodeID {
		st.tabMu.Lock()
		rt := st.editorRuntime
		active := st.activeTabCopyLocked()
		st.tabMu.Unlock()
		if rt != nil && active != nil && active.DocID == nodeID && active.Dirty {
			if _, err := st.FlushDocument(ctx, nodeID); err != nil {
				st.setStatusError(err)
				return vault.Node{}, err
			}
		}
	}
	node, err := st.app.ConvertNodeToKDoc(ctx, nodeID)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if v := st.app.ActiveVault(); v != nil {
		changed := false
		st.tabMu.Lock()
		if rec := st.findTabByDocLocked(nodeID); rec != nil {
			applyTabNodeMetadata(rec, v, node)
			rec.Dirty = false
			changed = true
		}
		st.tabMu.Unlock()
		if changed {
			st.publishTabs()
		}
	}
	_ = st.refresh(ctx, nodeID, fmt.Sprintf("Converted to KDoc: rev %d", node.Rev))
	if st.ActiveTabDocID() == nodeID {
		_ = st.applyActiveRuntime(ctx)
	}
	return *node, nil
}

// --- Native UI action handlers ---

func (st *ShellState) openActiveFileInSystemAppFromUI() {
	nodeID := st.activeOrSelectedNodeID("")
	if nodeID == "" {
		st.setStatus("Select a file first")
		return
	}
	_, _ = st.OpenFileWithSystemApp(context.Background(), nodeID)
}

func (st *ShellState) writebackActiveExternalEditFromUI() {
	nodeID := st.activeOrSelectedNodeID("")
	if nodeID == "" {
		st.setStatus("Select a file first")
		return
	}
	_, _ = st.WritebackExternalEdit(context.Background(), nodeID)
}

func (st *ShellState) replaceActiveOriginalFromPicker() {
	nodeID := st.activeOrSelectedNodeID("")
	if nodeID == "" {
		st.setStatus("Select a file first")
		return
	}
	if st.FilePicker == nil {
		st.setStatus("File picker is unavailable")
		return
	}
	path, err := st.FilePicker(textsForLocale(st.Locale.Peek()).FileCardReplaceBtn, "", nil)
	if err != nil || strings.TrimSpace(path) == "" {
		return
	}
	_, _ = st.ReplaceOriginalFile(context.Background(), nodeID, path)
}

func (st *ShellState) exportActiveOriginalFromPicker() {
	nodeID := st.activeOrSelectedNodeID("")
	if nodeID == "" {
		st.setStatus("Select a file first")
		return
	}
	outPath := ""
	if st.SavePicker != nil {
		defaultName := ""
		if card := st.FileCard.Peek(); card != nil && card.NodeID == nodeID {
			defaultName = card.Filename
		}
		path, err := st.SavePicker(textsForLocale(st.Locale.Peek()).FileCardExportBtn, defaultName)
		if err != nil || strings.TrimSpace(path) == "" {
			return
		}
		outPath = path
	} else {
		outPath = strings.TrimSpace(st.ExportOutPath.Peek())
	}
	if outPath == "" {
		st.setStatus("Enter an export output path first")
		return
	}
	_, _ = st.ExportOriginalFile(context.Background(), nodeID, outPath)
}

func (st *ShellState) convertActiveFileToKDocFromUI() {
	nodeID := st.activeOrSelectedNodeID("")
	if nodeID == "" {
		st.setStatus("Select a file first")
		return
	}
	_, _ = st.ConvertNodeToKDoc(context.Background(), nodeID)
}

// --- HostBridge IPC bindings ---

func (b *HostBridge) GetFileCard(ctx context.Context, nodeID string) (FileCardInfo, error) {
	if b == nil || b.state == nil {
		return FileCardInfo{}, errors.New("desktop: missing shell state")
	}
	return b.state.GetFileCard(ctx, nodeID)
}

func (b *HostBridge) OpenFileWithSystemApp(ctx context.Context, nodeID string) (app.ExternalEditSession, error) {
	if b == nil || b.state == nil {
		return app.ExternalEditSession{}, errors.New("desktop: missing shell state")
	}
	return b.state.OpenFileWithSystemApp(ctx, nodeID)
}

func (b *HostBridge) GetExternalEditSession(_ context.Context, nodeID string) (app.ExternalEditSession, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return app.ExternalEditSession{}, errors.New("desktop: missing shell state")
	}
	sess, ok := b.state.app.GetExternalEditSession(nodeID)
	if !ok {
		return app.ExternalEditSession{}, app.ErrExternalEditSessionNotFound
	}
	return sess, nil
}

func (b *HostBridge) CheckExternalEditCopy(ctx context.Context, nodeID string) (app.ExternalEditSession, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return app.ExternalEditSession{}, errors.New("desktop: missing shell state")
	}
	sess, err := b.state.app.CheckExternalEditCopy(ctx, nodeID)
	if err != nil {
		return sess, err
	}
	if b.state.ActiveTabDocID() == nodeID {
		if card, cerr := b.state.GetFileCard(ctx, nodeID); cerr == nil && isGenericFileCardInfo(&card) {
			b.state.publishFileCard(&card)
		}
	}
	return sess, nil
}

func (b *HostBridge) WritebackExternalEdit(ctx context.Context, nodeID string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.WritebackExternalEdit(ctx, nodeID)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

func (b *HostBridge) ReplaceOriginalFile(ctx context.Context, nodeID, sourcePath string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ReplaceOriginalFile(ctx, nodeID, sourcePath)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

func (b *HostBridge) ExportOriginalFile(ctx context.Context, nodeID, outPath string) (app.OriginalFileExportResult, error) {
	if b == nil || b.state == nil {
		return app.OriginalFileExportResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.ExportOriginalFile(ctx, nodeID, outPath)
}

func (b *HostBridge) ConvertNodeToKDoc(ctx context.Context, nodeID string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	node, err := b.state.ConvertNodeToKDoc(ctx, nodeID)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

func formatFileCardByteSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(n)
	unit := "bytes"
	for _, u := range units {
		value /= 1024
		unit = u
		if value < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s (%d bytes)", value, unit, n)
}

func fileCardMetadataRow(label, value string) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12), s.Align(s.Start)).Children(func() {
		ui.Text(label).Style(s.Width(110), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
		ui.Text(value).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.Wrap(true))
	})
}

// fileCardView renders the generic file card for markdown/drawing/file nodes
// until their dedicated Document Plugins are attached.
func fileCardView(st *ShellState) {
	ui.Dynamic(func() {
		card := st.FileCard.Get()
		if card == nil {
			return
		}
		t := st.T()
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(860),
				s.Padding(28, 32),
				s.Gap(14),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					title := card.Filename
					if strings.TrimSpace(title) == "" {
						title = card.Title
					}
					ui.Text(title).Style(s.FontSize(20), s.FontWeight(s.Bold), s.Wrap(true))
					if card.Title != "" && card.Title != title {
						ui.Text(card.Title).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					}
				})

				ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(8), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
					fileCardMetadataRow(t.FileCardFileName, card.Filename)
					fileCardMetadataRow(t.FileCardMimeType, card.MimeType)
					fileCardMetadataRow(t.FileCardSize, formatFileCardByteSize(card.ByteSize))
					fileCardMetadataRow(t.FileCardSHA256, card.SHA256)
					fileCardMetadataRow(t.FileCardDocType, card.DocType)
				})

				if card.ExternalEditChanged {
					ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(12, 14),
						s.Gap(10),
						s.Align(s.Center),
						s.Radius(8),
						s.Background(s.Palette.Surface),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Warning),
					).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(t.FileCardExternalChanged).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.Warning), s.Wrap(true))
							ui.Text(card.CopyPath).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						})
						ui.PrimaryButton(t.FileCardWritebackBtn).OnClick(st.writebackActiveExternalEditFromUI)
					})
				}

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(t.FileCardExtractedText).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					summary := strings.TrimSpace(card.Summary)
					if summary == "" {
						summary = t.FileCardNoExtractedText
					}
					ui.Text(summary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.MinWidth(0), s.Wrap(true))
				})

				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.PrimaryButton(t.FileCardOpenBtn).OnClick(st.openActiveFileInSystemAppFromUI)
					if card.ExternalEditChanged {
						ui.Button(t.FileCardWritebackBtn).OnClick(st.writebackActiveExternalEditFromUI)
					}
					ui.Button(t.FileCardReplaceBtn).OnClick(st.replaceActiveOriginalFromPicker)
					ui.Button(t.FileCardExportBtn).OnClick(st.exportActiveOriginalFromPicker)
					if card.CanConvertToKDoc {
						ui.Button(t.FileCardConvertBtn).OnClick(st.convertActiveFileToKDocFromUI)
					}
				})
			})
		})
	})
}
