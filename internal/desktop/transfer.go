package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/platform"
	"github.com/jacktea/gota/internal/vault"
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
