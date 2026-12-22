package mcp_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jacktea/gota/internal/mcp"
	"github.com/jacktea/gota/internal/vault"
)

func TestMCPDocImportPreserveFormatDefaultAndDrawings(t *testing.T) {
	f := newMCPFixture(t)
	tmp := t.TempDir()

	// Default preserve_format=true creates native markdown/file/drawing nodes.
	mdPath := filepath.Join(tmp, "note.md")
	mdRaw := "# MCP Native\n\nraw body uniqueMcpNative\n"
	if err := os.WriteFile(mdPath, []byte(mdRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	mdOut := f.mustTool(mcp.ToolDocImport, map[string]any{"file_path": mdPath})
	if mdOut["format"] != "md" {
		t.Fatalf("doc_import(md default) = %v", mdOut)
	}
	mdNode, err := f.app.GetNode(f.ctx, mdOut["root_node_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if mdNode.DocType != vault.DocTypeMarkdown || mdNode.Kdoc != nil || mdNode.Blob == nil {
		t.Fatalf("mcp preserved markdown node = %+v", mdNode)
	}
	if _, raw, _, err := f.vault.ReadMarkdownDocument(f.ctx, mdNode.ID); err != nil || raw != mdRaw {
		t.Fatalf("mcp preserved markdown raw = %q err=%v", raw, err)
	}

	// preserve_format=false keeps legacy KDoc conversion.
	legacyOut := f.mustTool(mcp.ToolDocImport, map[string]any{"file_path": mdPath, "preserve_format": false})
	legacyNode, err := f.app.GetNode(f.ctx, legacyOut["root_node_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if legacyNode.EffectiveDocType() != vault.DocTypeKDoc || legacyNode.Kdoc == nil {
		t.Fatalf("mcp legacy markdown node = %+v", legacyNode)
	}

	// Generic safe file defaults to a blob-backed file node.
	pdfPath := filepath.Join(tmp, "paper.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\nmcp pdf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pdfOut := f.mustTool(mcp.ToolDocImport, map[string]any{"file_path": pdfPath})
	pdfNode, err := f.app.GetNode(f.ctx, pdfOut["root_node_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if pdfNode.DocType != vault.DocTypeFile || pdfNode.Blob == nil || pdfNode.Blob.MimeType != "application/pdf" {
		t.Fatalf("mcp preserved pdf node = %+v", pdfNode)
	}

	// Valid .drawing.json creates a drawing node; invalid is rejected structurally.
	drawingPath := filepath.Join(tmp, "diagram.drawing.json")
	if err := os.WriteFile(drawingPath, []byte(`{"schemaVersion":1,"elements":[{"id":"e1","text":"MCP Drawing uniqueMcpDrawing"}],"edges":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	drawOut := f.mustTool(mcp.ToolDocImport, map[string]any{"file_path": drawingPath})
	drawNode, err := f.app.GetNode(f.ctx, drawOut["root_node_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if drawNode.DocType != vault.DocTypeDrawing || drawNode.Blob == nil {
		t.Fatalf("mcp drawing node = %+v", drawNode)
	}
	if err := f.app.WaitIndexing(f.ctx); err != nil {
		t.Fatal(err)
	}
	hits := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "uniqueMcpDrawing"})
	if len(hits["results"].([]any)) == 0 {
		t.Fatalf("mcp drawing search empty: %v", hits)
	}

	badDrawing := filepath.Join(tmp, "bad.drawing.json")
	if err := os.WriteFile(badDrawing, []byte(`{"schemaVersion":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	badOut := f.mustToolError(mcp.ToolDocImport, map[string]any{"file_path": badDrawing})
	if badOut["code"] != "invalid_drawing" {
		t.Fatalf("invalid drawing error = %v", badOut)
	}
}
