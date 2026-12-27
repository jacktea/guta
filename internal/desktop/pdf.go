package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

// ExportAnnotatedPDFRequest carries an on-demand annotated PDF produced by the
// PDF Document Plugin through viewer.exportPdf().
type ExportAnnotatedPDFRequest struct {
	DocID      string `json:"doc_id"`
	OutPath    string `json:"out_path,omitempty"`
	Filename   string `json:"filename,omitempty"`
	DataBase64 string `json:"data_base64"`
}

// defaultAnnotatedPDFPath builds a suggested file name in the user's Desktop
// (or home directory) without touching the vault.
func defaultAnnotatedPDFPath(node *vault.Node, fallbackName string) string {
	name := strings.TrimSpace(fallbackName)
	if node != nil && node.Payload != nil && strings.TrimSpace(node.Payload.Filename) != "" {
		name = filepath.Base(node.Payload.Filename)
	}
	if name == "" {
		name = "document.pdf"
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if base == "" {
		base = "document"
	}
	if !strings.HasSuffix(strings.ToLower(base), "-annotated") {
		base += "-annotated"
	}
	dir := ""
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		desktop := filepath.Join(home, "Desktop")
		if info, statErr := os.Stat(desktop); statErr == nil && info.IsDir() {
			dir = desktop
		} else {
			dir = home
		}
	}
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, base+".pdf")
}

// ExportAnnotatedPDF writes an explicit annotated PDF export to disk without
// rewriting the original PDF blob. When OutPath is empty it asks SavePicker.
func (b *HostBridge) ExportAnnotatedPDF(ctx context.Context, req ExportAnnotatedPDFRequest) (app.ExportResult, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return app.ExportResult{}, errors.New("desktop: missing shell state")
	}
	st := b.state
	v := st.app.ActiveVault()
	if v == nil {
		return app.ExportResult{}, app.ErrNoActiveVault
	}
	encoded := strings.TrimSpace(req.DataBase64)
	if encoded == "" {
		return app.ExportResult{}, errors.New("desktop: annotated PDF data is empty")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return app.ExportResult{}, fmt.Errorf("desktop: decode annotated PDF base64: %w", err)
	}
	outPath := strings.TrimSpace(req.OutPath)
	if outPath == "" {
		node, nodeErr := v.GetNode(ctx, strings.TrimSpace(req.DocID))
		if nodeErr != nil {
			st.setStatusError(nodeErr)
			return app.ExportResult{}, nodeErr
		}
		defaultPath := defaultAnnotatedPDFPath(node, req.Filename)
		if st.SavePicker == nil {
			return app.ExportResult{}, app.ErrExportOutPathRequired
		}
		chosen, pickErr := st.SavePicker("导出带批注 PDF", defaultPath)
		if pickErr != nil {
			st.setStatusError(pickErr)
			return app.ExportResult{}, pickErr
		}
		outPath = strings.TrimSpace(chosen)
		if outPath == "" {
			return app.ExportResult{}, app.ErrExportOutPathRequired
		}
	}
	res, err := st.app.ExportAnnotatedPDF(ctx, req.DocID, outPath, data)
	if err != nil {
		st.setStatusError(err)
		return app.ExportResult{}, err
	}
	st.setStatus(fmt.Sprintf("Exported annotated PDF to %s (%d bytes)", res.OutPath, res.ByteSize))
	return *res, nil
}

// ExportAnnotatedPDF is the ShellState wrapper used by native UI/tests.
func (st *ShellState) ExportAnnotatedPDF(ctx context.Context, req ExportAnnotatedPDFRequest) (app.ExportResult, error) {
	if st == nil {
		return app.ExportResult{}, errors.New("desktop: missing shell state")
	}
	return NewHostBridge(st, "").ExportAnnotatedPDF(ctx, req)
}

func shortPDFSHA(sha string) string {
	if len(sha) <= 12 {
		return sha
	}
	return sha[:12]
}
