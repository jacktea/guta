package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/guta/internal/vault"
)

// ErrInvalidAnnotatedPDF indicates an explicit "export annotated PDF" payload
// is not a usable PDF byte stream.
var ErrInvalidAnnotatedPDF = fmt.Errorf("%w: invalid annotated PDF bytes", ErrInvalidExportRequest)

// ExportAnnotatedPDF writes an on-demand annotated PDF copy to outPath without
// mutating the original PDF payload object or the node envelope.
func (a *App) ExportAnnotatedPDF(ctx context.Context, nodeID, outPath string, data []byte) (*ExportResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	nodeID = strings.TrimSpace(nodeID)
	outPath = strings.TrimSpace(outPath)
	if nodeID == "" {
		return nil, fmt.Errorf("%w: missing node id", ErrInvalidExportRequest)
	}
	if outPath == "" {
		return nil, ErrExportOutPathRequired
	}
	if len(data) < 5 || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, ErrInvalidAnnotatedPDF
	}
	node, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Kind != vault.NodeKindDocument || node.EffectiveDocType() != vault.DocTypeFile || !isPDFNode(node) {
		return nil, fmt.Errorf("%w: node %q is not a PDF document", ErrInvalidExportRequest, nodeID)
	}
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("app: prepare annotated PDF output dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".guta-annotated-*.pdf")
	if err != nil {
		return nil, fmt.Errorf("app: create annotated PDF temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("app: write annotated PDF: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("app: close annotated PDF: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return nil, fmt.Errorf("app: chmod annotated PDF: %w", err)
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		return nil, fmt.Errorf("app: finalize annotated PDF: %w", err)
	}
	cleanup = false
	return &ExportResult{
		Format:        ExportFormatPDF,
		OutPath:       outPath,
		Filename:      filepath.Base(outPath),
		MediaType:     "application/pdf",
		ByteSize:      len(data),
		DocumentCount: 1,
	}, nil
}
