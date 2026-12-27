package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/guta/internal/app"
)

// Transfer tool names registered in the unified MCP registry.
const (
	ToolDocImport = "doc_import"
	ToolDocExport = "doc_export"
)

func (ct *coreTools) docImport(ctx context.Context, args map[string]any) (any, error) {
	filePath, err := requiredString(args, "file_path")
	if err != nil {
		return nil, err
	}
	_, parentID, err := parseParentID(args)
	if err != nil {
		return nil, err
	}
	title, _, err := optionalString(args, "title")
	if err != nil {
		return nil, err
	}
	preserveFormat, err := optionalBool(args, "preserve_format", true)
	if err != nil {
		return nil, err
	}
	res, err := ct.app.ImportFile(ctx, app.ImportFileRequest{
		FilePath:       filePath,
		ParentID:       parentID,
		Title:          title,
		PreserveFormat: &preserveFormat,
	})
	if err != nil {
		return nil, mapAppError(err)
	}
	if ref, ok := ct.ui.(WorkspaceRefresher); ok {
		ref.RefreshWorkspace(ctx)
	}
	return res, nil
}

func (ct *coreTools) docExport(ctx context.Context, args map[string]any) (any, error) {
	rawIDs, _, err := optionalStringSlice(args, "doc_ids")
	if err != nil {
		return nil, err
	}
	docIDs := make([]string, 0, len(rawIDs))
	for _, id := range rawIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			docIDs = append(docIDs, trimmed)
		}
	}
	if len(docIDs) == 0 {
		return nil, invalidArgs("doc_ids must be a non-empty array of node ids")
	}
	formatRaw, err := requiredString(args, "format")
	if err != nil {
		return nil, err
	}
	outPath, err := requiredString(args, "out_path")
	if err != nil {
		return nil, err
	}
	locale, _, err := optionalString(args, "locale")
	if err != nil {
		return nil, err
	}
	format, err := app.ParseExportFormat(formatRaw)
	if err != nil {
		return nil, mapAppError(err)
	}
	res, err := ct.app.ExportNodes(ctx, app.ExportRequest{
		NodeIDs: docIDs,
		Format:  format,
		OutPath: outPath,
		Locale:  strings.TrimSpace(locale),
	})
	if err != nil {
		return nil, mapAppError(err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, NewToolErrorWithDetails("encode_error", "failed to encode export result: "+err.Error(), nil, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return nil, NewToolErrorWithDetails("encode_error", fmt.Sprintf("failed to decode export result: %v", err), nil, err)
	}
	renderer := ct.app.MermaidRenderer()
	out["mermaid_renderer_available"] = renderer != nil
	degraded := false
	for _, w := range res.Warnings {
		if w.Code == string(transfer.ExportWarningMermaidDegraded) {
			degraded = true
		}
	}
	needsRenderedMermaid := res.Format == app.ExportFormatPDF || res.Format == app.ExportFormatDOCX
	if needsRenderedMermaid && res.MermaidDiagrams > 0 && res.MermaidRendered == 0 {
		degraded = true
		if renderer == nil {
			out["mermaid_guidance"] = "Mermaid diagrams were not rendered because no GUI offscreen renderer is available in headless mode. Launch the Guta GUI and retry to embed rendered Mermaid PNGs in PDF/DOCX exports."
		} else if out["mermaid_guidance"] == nil {
			out["mermaid_guidance"] = "Mermaid diagrams could not be rendered; see warnings for details."
		}
	}
	if degraded {
		if _, has := out["mermaid_guidance"]; !has {
			out["mermaid_guidance"] = "One or more Mermaid diagrams degraded; see warnings for details."
		}
	}
	out["mermaid_degraded"] = degraded
	out["degraded"] = degraded
	return out, nil
}

func toolDocImportDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocImport,
		Description: "Import an offline file into the active vault. By default (preserve_format=true) .md creates a markdown node, valid .drawing.json creates a drawing node, and .pdf/.docx/.pptx/other safe files create object-backed file nodes. With preserve_format=false, .md/.docx are converted to KDoc. .dfpkg packages always remap documents, objects, links, and preserve drawingBlock AST nodes with cached snapshots.",
		InputSchema: objSchema(map[string]any{
			"file_path":       stringProp("Absolute or relative path to the file to import."),
			"parent_id":       map[string]any{"type": []string{"string", "null"}, "description": "Optional parent folder/node id (null/empty for vault root)."},
			"title":           stringProp("Optional title override for the imported document."),
			"preserve_format": map[string]any{"type": "boolean", "default": true, "description": "Store the file in its native format as a first-class node (default true). Set false to convert .md/.docx to KDoc."},
		}, "file_path"),
	}
}

func toolDocExportDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocExport,
		Description: "Export one or more vault nodes (documents/folders/subtrees) offline to docx, pdf, md, epub, zip, or dfpkg at out_path. When the GUI is running, Mermaid diagrams in PDF/DOCX exports are pre-rendered to PNG through the hidden offscreen WebView; headless mode degrades cleanly with mermaid_degraded/mermaid_guidance fields.",
		InputSchema: objSchema(map[string]any{
			"doc_ids": stringArrayProp("Non-empty list of node ids (documents/folders) to export."),
			"format": map[string]any{
				"type":        "string",
				"enum":        []string{"docx", "pdf", "md", "epub", "zip", "dfpkg"},
				"description": "Target export format.",
			},
			"out_path": stringProp("Output file path (or directory path; trailing slash/ existing dir appends the generated filename)."),
			"locale":   stringProp("Optional locale for export (defaults to export settings or zh-CN)."),
		}, "doc_ids", "format", "out_path"),
	}
}
