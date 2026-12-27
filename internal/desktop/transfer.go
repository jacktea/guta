package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/export"
	"github.com/jacktea/guta/internal/platform"
	"github.com/jacktea/guta/internal/vault"
)

// DrawingPreview is the IPC-facing description of a cached drawing snapshot.
type DrawingPreview struct {
	Available bool   `json:"available"`
	Src       string `json:"src,omitempty"`
	Title     string `json:"title,omitempty"`
	WidthPx   int    `json:"width_px,omitempty"`
	HeightPx  int    `json:"height_px,omitempty"`
}

// ImportFile imports a local .docx/.md/.dfpkg file and refreshes the native tree.
func (st *ShellState) ImportFile(ctx context.Context, req app.ImportFileRequest) (app.ImportResult, error) {
	if st == nil || st.app == nil {
		return app.ImportResult{}, errors.New("desktop: missing shell state")
	}
	if req.ParentID == nil {
		if selected := strings.TrimSpace(st.SelectedNodeID.Peek()); selected != "" {
			p := selected
			req.ParentID = &p
		}
	}
	res, err := st.app.ImportFile(ctx, req)
	if err != nil {
		st.setStatusError(err)
		return app.ImportResult{}, err
	}
	selectID := res.RootNodeID
	if selectID == "" && len(res.RootNodeIDs) > 0 {
		selectID = res.RootNodeIDs[0]
	}
	msg := fmt.Sprintf("Imported %s: %d node(s)", res.Format, len(res.NodeIDs))
	if len(res.Warnings) > 0 {
		msg += fmt.Sprintf(" (%d warning(s))", len(res.Warnings))
	}
	if err := st.refresh(ctx, selectID, msg); err != nil {
		return app.ImportResult{}, err
	}
	return *res, nil
}

// ExportNodes runs an offline export through the active app facade and updates status/guidance.
func (st *ShellState) ExportNodes(ctx context.Context, req app.ExportRequest) (app.ExportResult, error) {
	if st == nil || st.app == nil {
		return app.ExportResult{}, errors.New("desktop: missing shell state")
	}
	res, err := st.app.ExportNodes(ctx, req)
	if err != nil {
		st.setStatusError(err)
		var typstErr *export.TypstUnavailableError
		if errors.As(err, &typstErr) {
			status := typstErr.Status
			st.publish(func() {
				st.TypstAvailable.Set(status.Available)
				st.TypstStatusText.Set("Typst: unavailable (install or set binary path)")
				st.TypstGuidance.Set(status.Guidance)
				if status.DownloadURL != "" {
					st.TypstDownloadURL.Set(status.DownloadURL)
				}
				st.SettingsOpen.Set(true)
			})
		}
		return app.ExportResult{}, err
	}
	msg := fmt.Sprintf("Exported %s to %s (%d bytes)", res.Format, res.OutPath, res.ByteSize)
	if len(res.Warnings) > 0 {
		msg += fmt.Sprintf(" (%d warning(s))", len(res.Warnings))
	}
	st.setStatus(msg)
	return *res, nil
}

// RefreshTypstStatus probes the local Typst/mitex toolchain and updates UI signals.
func (st *ShellState) RefreshTypstStatus(ctx context.Context) (export.TypstStatus, error) {
	if st == nil || st.app == nil {
		return export.TypstStatus{}, errors.New("desktop: missing shell state")
	}
	status, err := st.app.ProbeTypst(ctx)
	if err != nil {
		st.setStatusError(err)
		return export.TypstStatus{}, err
	}
	text := "Typst: available"
	if !status.Available {
		text = "Typst: unavailable (PDF export disabled until configured)"
	} else if status.BinPath != "" {
		text = "Typst: " + status.BinPath
	}
	st.publish(func() {
		st.TypstAvailable.Set(status.Available)
		st.TypstStatusText.Set(text)
		st.TypstGuidance.Set(status.Guidance)
		if status.DownloadURL != "" {
			st.TypstDownloadURL.Set(status.DownloadURL)
		}
	})
	return status, nil
}

// SetTypstBinPathFromInput persists the explicit Typst binary path from settings.
func (st *ShellState) SetTypstBinPathFromInput() {
	if st == nil || st.app == nil {
		return
	}
	binPath := strings.TrimSpace(st.TypstBinPathInput.Peek())
	status, err := st.app.SetTypstBinPath(context.Background(), binPath)
	if err != nil {
		st.setStatusError(err)
		return
	}
	text := "Typst: available"
	if !status.Available {
		text = "Typst: unavailable (guidance shown)"
	} else if status.BinPath != "" {
		text = "Typst: " + status.BinPath
	}
	st.publish(func() {
		st.TypstAvailable.Set(status.Available)
		st.TypstStatusText.Set(text)
		st.TypstGuidance.Set(status.Guidance)
		if status.DownloadURL != "" {
			st.TypstDownloadURL.Set(status.DownloadURL)
		}
	})
	if status.Available {
		st.setStatus("Typst binary: " + status.BinPath)
	} else if status.Guidance != "" {
		st.setStatus(status.Guidance)
	}
}

// OpenTypstDownload opens the official Typst download page (or reports the URL
// if no OS URL opener is available).
func (st *ShellState) OpenTypstDownload() {
	if st == nil {
		return
	}
	url := strings.TrimSpace(st.TypstDownloadURL.Peek())
	if url == "" {
		url = export.TypstDownloadURL
	}
	if err := platform.OpenExternalURL(url); err != nil {
		st.setStatus("Download Typst: " + url)
		return
	}
	st.setStatus("Opened Typst download page: " + url)
}

// ImportFromInput imports the path entered in the native import dialog.
func (st *ShellState) ImportFromInput() {
	filePath := strings.TrimSpace(st.ImportFilePath.Peek())
	if filePath == "" {
		st.setStatus("Enter an import file path first")
		return
	}
	preserve := !st.ImportConvertToKDoc.Peek()
	if _, err := st.ImportFile(context.Background(), app.ImportFileRequest{FilePath: filePath, PreserveFormat: &preserve}); err == nil {
		st.publish(func() {
			st.ImportFilePath.Set("")
			st.ImportConvertToKDoc.Set(false)
			st.ImportDialogOpen.Set(false)
		})
	}
}

func (st *ShellState) effectiveExportNodeID() string {
	if st == nil {
		return ""
	}
	if selected := strings.TrimSpace(st.SelectedNodeID.Peek()); selected != "" {
		return selected
	}
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	if tab := st.activeTabCopyLocked(); tab != nil {
		return tab.DocID
	}
	return ""
}

// ExportSelectedFromUI exports the selected node (or active tab document) to format.
func (st *ShellState) ExportSelectedFromUI(format string) {
	if st == nil {
		return
	}
	nodeID := st.effectiveExportNodeID()
	if nodeID == "" {
		st.setStatus("Select a document or folder first")
		return
	}
	outPath := strings.TrimSpace(st.ExportOutPath.Peek())
	if outPath == "" {
		st.setStatus("Enter an export output path first")
		return
	}
	parsed, err := app.ParseExportFormat(format)
	if err != nil {
		st.setStatusError(err)
		return
	}
	_, _ = st.ExportNodes(context.Background(), app.ExportRequest{
		NodeIDs: []string{nodeID},
		Format:  parsed,
		OutPath: outPath,
	})
}

type exportFormatMenuSpec struct {
	format app.ExportFormat
}

var kdocExportMenuFormats = []exportFormatMenuSpec{
	{format: app.ExportFormatMD},
	{format: app.ExportFormatPDF},
	{format: app.ExportFormatDOCX},
}

func (st *ShellState) treeItemByID(id string) (TreeItem, bool) {
	id = strings.TrimSpace(id)
	if id == "" || st == nil || st.TreeItems == nil {
		return TreeItem{}, false
	}
	for _, it := range st.TreeItems.Peek() {
		if it.ID == id {
			return it, true
		}
	}
	return TreeItem{}, false
}

func (st *ShellState) canExportNodeAsKDoc(nodeID string) bool {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" || st == nil {
		return false
	}
	if it, ok := st.treeItemByID(nodeID); ok {
		if it.Kind == vault.NodeKindFolder {
			return true
		}
		if it.Kind != vault.NodeKindDocument {
			return false
		}
		return it.DocType == "" || it.DocType == string(vault.DocTypeKDoc)
	}
	if st.app != nil {
		if v := st.app.ActiveVault(); v != nil {
			if node, err := v.GetNode(context.Background(), nodeID); err == nil && node != nil && !node.IsDeleted() {
				return node.Kind == vault.NodeKindFolder || (node.Kind == vault.NodeKindDocument && node.EffectiveDocType() == vault.DocTypeKDoc)
			}
		}
	}
	return false
}

func exportFormatLabel(t UITexts, format app.ExportFormat) string {
	switch format {
	case app.ExportFormatMD:
		return t.ExportFormatMD
	case app.ExportFormatPDF:
		return t.ExportFormatPDF
	case app.ExportFormatDOCX:
		return t.ExportFormatDOCX
	default:
		return strings.ToUpper(string(format))
	}
}

func exportFormatFilter(t UITexts, format app.ExportFormat, isSubtree bool) (filterName, ext string) {
	switch format {
	case app.ExportFormatMD:
		if isSubtree {
			return t.ExportFilterZIP, "zip"
		}
		return t.ExportFilterMD, "md"
	case app.ExportFormatPDF:
		return t.ExportFilterPDF, "pdf"
	case app.ExportFormatDOCX:
		return t.ExportFilterDOCX, "docx"
	default:
		e := string(format)
		return strings.ToUpper(e), e
	}
}

func (st *ShellState) defaultExportDir() string {
	if st != nil {
		st.mu.Lock()
		last := strings.TrimSpace(st.lastExportDir)
		st.mu.Unlock()
		if last != "" {
			if info, err := os.Stat(last); err == nil && info.IsDir() {
				return last
			}
		}
		if prev := strings.TrimSpace(st.ExportOutPath.Peek()); prev != "" {
			dir := prev
			if info, err := os.Stat(prev); err != nil || !info.IsDir() {
				dir = filepath.Dir(prev)
			}
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return dir
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		desktopDir := filepath.Join(home, "Desktop")
		if info, statErr := os.Stat(desktopDir); statErr == nil && info.IsDir() {
			return desktopDir
		}
		return home
	}
	return "."
}

func (st *ShellState) setLastExportDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" || st == nil {
		return
	}
	st.mu.Lock()
	st.lastExportDir = dir
	st.mu.Unlock()
}

func (st *ShellState) defaultExportSavePath(ctx context.Context, nodeID string, format app.ExportFormat) (defaultPath, filterName, ext string) {
	t := textsForLocale(st.Locale.Peek())
	title := ""
	isSubtree := false
	if st.app != nil {
		if v := st.app.ActiveVault(); v != nil {
			if node, err := v.GetNode(ctx, nodeID); err == nil && node != nil {
				title = node.Title
				if node.Kind == vault.NodeKindFolder {
					isSubtree = true
				} else if children, cerr := v.ListNodes(ctx, vault.ListFilter{ParentID: &nodeID}); cerr == nil && len(children) > 0 {
					isSubtree = true
				}
			}
		}
	}
	if it, ok := st.treeItemByID(nodeID); ok {
		if strings.TrimSpace(title) == "" {
			title = it.Title
		}
		if it.Kind == vault.NodeKindFolder || it.HasChildren {
			isSubtree = true
		}
	}
	base, _ := transfer.SanitizeFilename(title, "guta-export")
	filterName, ext = exportFormatFilter(t, format, isSubtree)
	filename := base + "." + ext
	return filepath.Join(st.defaultExportDir(), filename), filterName, ext
}

// ExportNodeWithPicker opens the native local save dialog pre-populated with
// "<node title>.<ext>" for the chosen format and immediately exports the node.
// It returns (result, true, nil) when the user cancels the save dialog.
func (st *ShellState) ExportNodeWithPicker(ctx context.Context, nodeID, format string) (app.ExportResult, bool, error) {
	if st == nil || st.app == nil {
		return app.ExportResult{}, false, errors.New("desktop: missing shell state")
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		nodeID = st.effectiveExportNodeID()
	}
	if nodeID == "" {
		err := errors.New("Select a document or folder first")
		st.setStatus(err.Error())
		return app.ExportResult{}, false, err
	}
	parsed, err := app.ParseExportFormat(format)
	if err != nil {
		st.setStatusError(err)
		return app.ExportResult{}, false, err
	}
	if parsed == app.ExportFormatPDF {
		status, perr := st.RefreshTypstStatus(ctx)
		if perr != nil {
			return app.ExportResult{}, false, perr
		}
		if !status.Available {
			st.publish(func() {
				st.SettingsTab.Set(SettingsTabExport)
				st.SettingsOpen.Set(true)
			})
			return app.ExportResult{}, false, &export.TypstUnavailableError{Status: status}
		}
	}
	defaultPath, filterName, ext := st.defaultExportSavePath(ctx, nodeID, parsed)
	t := textsForLocale(st.Locale.Peek())
	title := fmt.Sprintf(t.ExportSaveTitleFmt, exportFormatLabel(t, parsed))
	var chosen string
	switch {
	case st.SavePickerWithFilter != nil:
		chosen, err = st.SavePickerWithFilter(title, defaultPath, filterName, []string{ext})
	case st.SavePicker != nil:
		chosen, err = st.SavePicker(title, defaultPath)
	default:
		err = app.ErrExportOutPathRequired
		st.setStatusError(err)
		return app.ExportResult{}, false, err
	}
	if err != nil {
		st.setStatusError(err)
		return app.ExportResult{}, false, err
	}
	chosen = strings.TrimSpace(chosen)
	if chosen == "" {
		return app.ExportResult{}, true, nil
	}
	st.setLastExportDir(filepath.Dir(chosen))
	if st.ActiveTabDocID() == nodeID {
		st.tabMu.Lock()
		rt := st.editorRuntime
		active := st.activeTabCopyLocked()
		st.tabMu.Unlock()
		if rt != nil && active != nil && active.DocID == nodeID && active.Dirty {
			if _, ferr := st.FlushDocument(ctx, nodeID); ferr != nil {
				st.setStatusError(ferr)
				return app.ExportResult{}, false, ferr
			}
		}
	}
	res, err := st.ExportNodes(ctx, app.ExportRequest{
		NodeIDs: []string{nodeID},
		Format:  parsed,
		OutPath: chosen,
	})
	if err != nil {
		return app.ExportResult{}, false, err
	}
	return res, false, nil
}

func (st *ShellState) exportNodeWithPickerFromUI(nodeID, format string) {
	go func() {
		_, _, _ = st.ExportNodeWithPicker(context.Background(), nodeID, format)
	}()
}

func buildExportFormatMenu(st *ShellState, m *ui.Menu, nodeID string) {
	t := st.T()
	for _, spec := range kdocExportMenuFormats {
		format := string(spec.format)
		label := exportFormatLabel(t, spec.format)
		m.Item(label).OnClick(func() {
			st.exportNodeWithPickerFromUI(nodeID, format)
		})
	}
}

// --- HostBridge IPC bindings ---

// ImportFile imports a file into the active vault (HostBridge.ImportFile).
func (b *HostBridge) ImportFile(ctx context.Context, req app.ImportFileRequest) (app.ImportResult, error) {
	if b == nil || b.state == nil {
		return app.ImportResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.ImportFile(ctx, req)
}

// ExportNodes exports selected nodes (HostBridge.ExportNodes).
func (b *HostBridge) ExportNodes(ctx context.Context, req app.ExportRequest) (app.ExportResult, error) {
	if b == nil || b.state == nil {
		return app.ExportResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.ExportNodes(ctx, req)
}

// TypstStatus probes and returns local Typst/mitex availability.
func (b *HostBridge) TypstStatus(ctx context.Context) (export.TypstStatus, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return export.TypstStatus{}, errors.New("desktop: missing shell state")
	}
	return b.state.app.ProbeTypst(ctx)
}

// SetTypstBinPath persists an explicit Typst binary path and returns probed status.
func (b *HostBridge) SetTypstBinPath(ctx context.Context, binPath string) (export.TypstStatus, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return export.TypstStatus{}, errors.New("desktop: missing shell state")
	}
	status, err := b.state.app.SetTypstBinPath(ctx, binPath)
	if err != nil {
		return export.TypstStatus{}, err
	}
	b.state.publish(func() {
		b.state.TypstBinPathInput.Set(strings.TrimSpace(binPath))
		b.state.TypstAvailable.Set(status.Available)
		b.state.TypstGuidance.Set(status.Guidance)
		if status.DownloadURL != "" {
			b.state.TypstDownloadURL.Set(status.DownloadURL)
		}
		text := "Typst: available"
		if !status.Available {
			text = "Typst: unavailable (guidance shown)"
		} else if status.BinPath != "" {
			text = "Typst: " + status.BinPath
		}
		b.state.TypstStatusText.Set(text)
	})
	return status, nil
}

// GetDrawingPreview resolves a cached read-only drawing snapshot for the editor.
func (b *HostBridge) GetDrawingPreview(ctx context.Context, drawingID string, version int) (DrawingPreview, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return DrawingPreview{}, errors.New("desktop: missing shell state")
	}
	if !vault.IsValidDrawingID(drawingID) || version < 1 {
		return DrawingPreview{}, nil
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return DrawingPreview{}, nil
	}
	data, err := v.GetDrawing(ctx, drawingID, int64(version))
	if err != nil {
		if errors.Is(err, vault.ErrDrawingNotFound) || errors.Is(err, vault.ErrInvalidDrawing) || errors.Is(err, vault.ErrNotFound) {
			return DrawingPreview{}, nil
		}
		return DrawingPreview{}, err
	}
	if !data.Snapshot.HasSVG && !data.Snapshot.HasPNG {
		return DrawingPreview{}, nil
	}
	src := fmt.Sprintf("mygo://drawing/%s/%s", drawingID, strconv.Itoa(version))
	preview := DrawingPreview{
		Available: true,
		Src:       src,
		Title:     data.Snapshot.Title,
		WidthPx:   data.Snapshot.WidthPx,
		HeightPx:  data.Snapshot.HeightPx,
	}
	if !data.Snapshot.HasSVG && data.Snapshot.HasPNG {
		preview.Src += "?format=png"
	}
	return preview, nil
}
