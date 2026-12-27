package mcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/mcp"
	"github.com/jacktea/guta/internal/vault"
)

func findTreeNode(t *testing.T, tree map[string]any, id string) map[string]any {
	t.Helper()
	nodes, _ := tree["nodes"].([]any)
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		if node != nil && node["id"] == id {
			return node
		}
	}
	return nil
}

func containsString(list any, want string) bool {
	arr, _ := list.([]any)
	for _, raw := range arr {
		if s, _ := raw.(string); s == want {
			return true
		}
	}
	return false
}

func TestMCPMultiformatMarkdownSearchTreeReadLinksAndTextProposals(t *testing.T) {
	f := newMCPFixture(t)

	folderOut := f.mustTool(mcp.ToolDocCreate, map[string]any{"title": "Multi Folder", "kind": "folder"})
	folderID := folderOut["doc_id"].(string)
	for _, key := range []string{"doc_type", "mime_type", "byte_size", "object_ready"} {
		if _, ok := folderOut[key]; !ok {
			t.Fatalf("folder doc_create missing %s: %v", key, folderOut)
		}
	}

	targetOut := f.mustTool(mcp.ToolDocCreate, map[string]any{
		"title":     "Target Native MD",
		"doc_type":  "markdown",
		"parent_id": folderID,
		"markdown":  "# Target\n\n## Target Section\ntarget body uniqueTargetBeta\n",
	})
	targetID := targetOut["doc_id"].(string)
	if targetOut["doc_type"] != "markdown" || targetOut["mime_type"] != "text/markdown" || targetOut["byte_size"].(float64) <= 0 || targetOut["object_ready"] != true {
		t.Fatalf("markdown doc_create result = %v", targetOut)
	}
	targetNode, err := f.app.GetNode(f.ctx, targetID)
	if err != nil {
		t.Fatalf("GetNode(target): %v", err)
	}
	if targetNode.Payload == nil || targetNode.DocType != vault.DocTypeMarkdown {
		t.Fatalf("native markdown envelope = %+v", targetNode)
	}

	fakeAsset := strings.Repeat("b", 64)
	sourceMD := "# Source Intro\n\nSource alpha uniqueSourceAlpha\n[link](kdoc://doc/" + targetID + "#sec_2)\n![asset](kdoc://asset/" + fakeAsset + ")\n\n## Source Second\n\nSource second uniqueSourceBeta\n"
	sourceOut := f.mustTool(mcp.ToolDocCreate, map[string]any{
		"title":    "Source Native MD",
		"doc_type": "markdown",
		"markdown": sourceMD,
	})
	sourceID := sourceOut["doc_id"].(string)
	if sourceOut["doc_type"] != "markdown" || sourceOut["object_ready"] != true {
		t.Fatalf("source doc_create = %v", sourceOut)
	}

	// Invalid doc_type/kdoc combinations are rejected.
	badType := f.mustToolError(mcp.ToolDocCreate, map[string]any{"title": "Bad", "doc_type": "drawing"})
	if badType["code"] != "invalid_arguments" {
		t.Fatalf("bad doc_type error = %v", badType)
	}
	badKDoc := f.mustToolError(mcp.ToolDocCreate, map[string]any{
		"title": "Bad MD", "doc_type": "markdown", "kdoc": sampleKDoc("nope"),
	})
	if badKDoc["code"] != "invalid_arguments" {
		t.Fatalf("markdown with kdoc error = %v", badKDoc)
	}

	tree := f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	listNode := findTreeNode(t, tree, sourceID)
	if listNode == nil {
		t.Fatalf("list_tree missing markdown source: %v", tree)
	}
	if listNode["doc_type"] != "markdown" || listNode["mime_type"] != "text/markdown" ||
		listNode["byte_size"].(float64) <= 0 || listNode["object_ready"] != true {
		t.Fatalf("list_tree markdown metadata = %v", listNode)
	}
	if !containsString(listNode["anchors"], "sec_1") || !containsString(listNode["anchors"], "sec_2") {
		t.Fatalf("list_tree markdown anchors = %v", listNode["anchors"])
	}
	listFolder := findTreeNode(t, tree, folderID)
	if listFolder == nil || listFolder["doc_type"] != "" || listFolder["mime_type"] != "" || listFolder["object_ready"] != true {
		t.Fatalf("list_tree folder metadata = %v", listFolder)
	}

	search := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "uniqueSourceBeta"})
	results, _ := search["results"].([]any)
	var hit map[string]any
	for _, raw := range results {
		r, _ := raw.(map[string]any)
		if r["doc_id"] == sourceID && r["block_id"] == "sec_2" {
			hit = r
		}
	}
	if hit == nil {
		t.Fatalf("vault_search missing markdown sec_2 hit: %v", search)
	}
	if hit["anchor"] != "sec_2" || hit["doc_type"] != "markdown" || hit["mime_type"] != "text/markdown" ||
		hit["byte_size"].(float64) <= 0 || hit["object_ready"] != true {
		t.Fatalf("vault_search markdown hit metadata = %v", hit)
	}
	if !containsString(hit["anchors"], "sec_2") {
		t.Fatalf("vault_search hit anchors = %v", hit["anchors"])
	}

	// Empty query (used by the [[ link picker) returns all document node types.
	emptySearch := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": ""})
	emptyResults, _ := emptySearch["results"].([]any)
	foundTargetInPicker := false
	for _, raw := range emptyResults {
		r, _ := raw.(map[string]any)
		if r["doc_id"] == targetID && r["doc_type"] == "markdown" {
			foundTargetInPicker = true
		}
	}
	if !foundTargetInPicker {
		t.Fatalf("link picker search did not include markdown node: %v", emptySearch)
	}

	links := f.mustTool(mcp.ToolDocGetLinks, map[string]any{"doc_id": sourceID})
	outlinks, _ := links["outlinks"].([]any)
	if len(outlinks) != 1 {
		t.Fatalf("source outlinks = %v", links)
	}
	out := outlinks[0].(map[string]any)
	if out["doc_id"] != targetID || out["block_id"] != "sec_2" || out["source_block_id"] != "sec_1" {
		t.Fatalf("source outlink = %v", out)
	}
	backlinks := f.mustTool(mcp.ToolDocGetLinks, map[string]any{"doc_id": targetID})
	backs, _ := backlinks["backlinks"].([]any)
	if len(backs) != 1 || backs[0].(map[string]any)["doc_id"] != sourceID {
		t.Fatalf("target backlinks = %v", backlinks)
	}

	// doc_read markdown dispatch: raw, sections, outline, block_ids slice.
	readRaw := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": sourceID})
	if readRaw["doc_type"] != "markdown" || readRaw["format"] != "markdown" || readRaw["content"] != sourceMD {
		t.Fatalf("doc_read markdown raw = %v", readRaw)
	}
	readSlice := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": sourceID, "block_ids": []any{"sec_2"}})
	sliceContent := readSlice["content"].(string)
	if !strings.Contains(sliceContent, "uniqueSourceBeta") || strings.Contains(sliceContent, "uniqueSourceAlpha") {
		t.Fatalf("doc_read markdown sec_2 slice = %q", sliceContent)
	}
	readSections := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": sourceID, "format": "sections"})
	secs, _ := readSections["sections"].([]any)
	if len(secs) != 2 || secs[1].(map[string]any)["block_id"] != "sec_2" {
		t.Fatalf("doc_read markdown sections = %v", readSections)
	}
	readOutline := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": sourceID, "format": "outline"})
	outlineHeadings, _ := readOutline["content"].([]any)
	if len(outlineHeadings) != 2 || outlineHeadings[1].(map[string]any)["text"] != "Source Second" {
		t.Fatalf("doc_read markdown outline = %v", readOutline)
	}

	// doc_patch_blocks is strictly kdoc-only.
	patchErr := f.mustToolError(mcp.ToolDocPatchBlocks, map[string]any{
		"doc_id": sourceID, "base_rev": 1,
		"ops": []any{map[string]any{"op": "insert_after", "target_block_id": "sec_1", "markdown": "x"}},
	})
	if patchErr["code"] != "capability_unsupported" || patchErr["doc_type"] != "markdown" {
		t.Fatalf("doc_patch_blocks markdown error = %v", patchErr)
	}
	// doc_update_text is strictly markdown-only.
	kdocID := f.createDoc(t, map[string]any{"title": "KDoc Target", "markdown": "kdoc body"})
	updateKDocErr := f.mustToolError(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": kdocID, "base_rev": 1, "text": "nope",
	})
	if updateKDocErr["code"] != "capability_unsupported" || updateKDocErr["doc_type"] != "kdoc" {
		t.Fatalf("doc_update_text kdoc error = %v", updateKDocErr)
	}

	// doc_update_text default propose -> accept.
	propOut := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": sourceID, "base_rev": 1, "text": "# Updated\n\nGamma uniqueUpdatedText\n",
	})
	if propOut["mode"] != "propose" {
		t.Fatalf("doc_update_text propose = %v", propOut)
	}
	propSummary := propOut["proposal"].(map[string]any)
	propID := propSummary["id"].(string)
	if propID == "" || propSummary["kind"] != "text" || propSummary["base_rev"].(float64) != 1 {
		t.Fatalf("text proposal summary = %v", propSummary)
	}
	nodeAfterPropose, _ := f.app.GetNode(f.ctx, sourceID)
	if nodeAfterPropose.Rev != 1 {
		t.Fatalf("propose mutated markdown rev = %d", nodeAfterPropose.Rev)
	}
	if got := mustMarkdown(t, f, sourceID); !strings.Contains(got, "uniqueSourceAlpha") {
		t.Fatalf("propose mutated markdown content: %q", got)
	}
	accepted := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": propID, "action": "accept"})
	if accepted["status"] != "accepted" || accepted["rev"].(float64) != 2 || accepted["doc_id"] != sourceID {
		t.Fatalf("text proposal accept = %v", accepted)
	}
	if got := mustMarkdown(t, f, sourceID); !strings.Contains(got, "uniqueUpdatedText") || strings.Contains(got, "uniqueSourceAlpha") {
		t.Fatalf("accepted markdown text = %q", got)
	}
	searchUpdated := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "uniqueUpdatedText"})
	if results, _ := searchUpdated["results"].([]any); len(results) == 0 {
		t.Fatalf("updated markdown not re-indexed: %v", searchUpdated)
	}

	// Apply mode directly writes text and bumps rev.
	applied := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": sourceID, "base_rev": 2, "mode": "apply", "text": "# Applied\n\nDelta uniqueAppliedText\n",
	})
	if applied["applied"] != true || applied["rev"].(float64) != 3 || applied["mode"] != "apply" {
		t.Fatalf("doc_update_text apply = %v", applied)
	}
	if got := mustMarkdown(t, f, sourceID); !strings.Contains(got, "uniqueAppliedText") {
		t.Fatalf("applied markdown text = %q", got)
	}

	// Stale base_rev error uses existing stale_base_rev convention.
	staleErr := f.mustToolError(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": sourceID, "base_rev": 1, "text": "stale",
	})
	if staleErr["code"] != "stale_base_rev" || staleErr["current_rev"].(float64) != 3 {
		t.Fatalf("stale doc_update_text error = %v", staleErr)
	}

	// Stale proposal merge flow: local apply after propose -> accept returns
	// stale/requires_merge; merged_text resolves against the latest rev.
	stalePropOut := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": sourceID, "base_rev": 3, "text": "# Proposal\n\nProposed uniqueProposedText\n",
	})
	stalePropID := stalePropOut["proposal"].(map[string]any)["id"].(string)
	localApplied := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": sourceID, "base_rev": 3, "mode": "apply", "text": "# Local Change\n\nLocal uniqueLocalText\n",
	})
	if localApplied["rev"].(float64) != 4 {
		t.Fatalf("local apply = %v", localApplied)
	}
	staleRes := f.mustTool(mcp.ToolProposalResolve, map[string]any{"proposal_id": stalePropID, "action": "accept"})
	if staleRes["status"] != "stale" || staleRes["stale"] != true || staleRes["requires_merge"] != true || staleRes["current_rev"].(float64) != 4 {
		t.Fatalf("stale text proposal resolve = %v", staleRes)
	}
	if got := mustMarkdown(t, f, sourceID); !strings.Contains(got, "uniqueLocalText") || strings.Contains(got, "uniqueProposedText") {
		t.Fatalf("stale accept overwrote local markdown: %q", got)
	}
	merged := f.mustTool(mcp.ToolProposalResolve, map[string]any{
		"proposal_id": stalePropID, "action": "accept",
		"merged_text": "# Merged\n\nMerged uniqueMergedText\n", "expected_rev": 4,
	})
	if merged["status"] != "accepted" || merged["merged"] != true || merged["rev"].(float64) != 5 {
		t.Fatalf("merged text resolve = %v", merged)
	}
	if got := mustMarkdown(t, f, sourceID); !strings.Contains(got, "uniqueMergedText") {
		t.Fatalf("merged markdown text = %q", got)
	}
	list := f.mustTool(mcp.ToolProposalList, map[string]any{"doc_id": sourceID})
	if props, _ := list["proposals"].([]any); len(props) != 0 {
		t.Fatalf("text proposal not cleared after merge: %v", list)
	}
}

func TestMCPMultiformatDrawingAndFileReadDispatch(t *testing.T) {
	f := newMCPFixture(t)

	drawingRec, err := f.vault.StoreBlobObject(f.ctx, "diagram.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"v":1,"elements":[{"id":"e1","text":"画板标签 uniqueMCPDrawing"}]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(drawing): %v", err)
	}
	drawingNode, err := f.app.CreateNode(f.ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeDrawing,
		Title:   "MCP Drawing",
		Payload: &vault.ObjectRef{ObjectID: drawingRec.SHA256, Filename: "diagram.drawing.json", MimeType: drawingRec.MediaType, ByteSize: drawingRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}
	drawingSearch := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "uniqueMCPDrawing"})
	foundDrawing := false
	for _, raw := range drawingSearch["results"].([]any) {
		hit := raw.(map[string]any)
		if hit["doc_id"] == drawingNode.ID && hit["block_id"] == "drawing_text" && hit["anchor"] == "drawing_text" {
			foundDrawing = true
			if hit["doc_type"] != "drawing" || hit["mime_type"] != "application/vnd.drawing-board.view+json" {
				t.Fatalf("drawing search metadata = %v", hit)
			}
		}
	}
	if !foundDrawing {
		t.Fatalf("drawing search hit missing: %v", drawingSearch)
	}
	drawingRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": drawingNode.ID})
	if drawingRead["doc_type"] != "drawing" || drawingRead["format"] != "text" || !strings.Contains(drawingRead["content"].(string), "uniqueMCPDrawing") {
		t.Fatalf("doc_read drawing text = %v", drawingRead)
	}
	drawingSchema := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": drawingNode.ID, "include_view_schema": true})
	schema, _ := drawingSchema["view_schema_json"].(map[string]any)
	if schema == nil || schema["elements"] == nil {
		t.Fatalf("doc_read drawing schema = %v", drawingSchema)
	}

	// Register a deterministic multi-page file extractor seam.
	if err := f.vault.RegisterContentExtractor(vault.DocTypeFile, vault.ContentExtractorFunc(func(_ context.Context, in vault.ContentExtractionInput) (vault.ExtractedContent, error) {
		if in.Node == nil || in.Node.Payload == nil || in.Node.Payload.MimeType != "application/pdf" {
			return vault.ExtractedContent{}, nil
		}
		return vault.ExtractedContent{
			Blocks: []vault.ExtractedBlock{
				{BlockID: "page_1", TopLevelBlockID: "page_1", BlockType: "page", Text: "page one uniqueFileOne"},
				{BlockID: "page_2", TopLevelBlockID: "page_2", BlockType: "page", Text: "page two uniqueFileTwo"},
				{BlockID: "page_3", TopLevelBlockID: "page_3", BlockType: "page", Text: "page three uniqueFileThree"},
				{BlockID: "pdf_comment_c1", TopLevelBlockID: "pdf_comment_c1", BlockType: "pdf_comment", Text: "comment note uniqueFileComment"},
			},
		}, nil
	})); err != nil {
		t.Fatalf("RegisterContentExtractor: %v", err)
	}
	fileRec, err := f.vault.StoreBlobObject(f.ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4 fake"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	fileNode, err := f.app.CreateNode(f.ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "MCP PDF",
		Payload: &vault.ObjectRef{ObjectID: fileRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: fileRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	if err := f.app.WaitIndexing(f.ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	fileSearch := f.mustTool(mcp.ToolVaultSearch, map[string]any{"query": "uniqueFileTwo"})
	foundFile := false
	for _, raw := range fileSearch["results"].([]any) {
		hit := raw.(map[string]any)
		if hit["doc_id"] == fileNode.ID && hit["block_id"] == "page_2" && hit["anchor"] == "page_2" && hit["doc_type"] == "file" {
			foundFile = true
		}
	}
	if !foundFile {
		t.Fatalf("file search hit missing: %v", fileSearch)
	}
	tree := f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	fileTree := findTreeNode(t, tree, fileNode.ID)
	if fileTree == nil || fileTree["doc_type"] != "file" || fileTree["mime_type"] != "application/pdf" ||
		fileTree["object_ready"] != true || !containsString(fileTree["anchors"], "page_2") || !containsString(fileTree["anchors"], "pdf_comment_c1") {
		t.Fatalf("file list_tree metadata = %v", fileTree)
	}

	fileRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": fileNode.ID})
	if fileRead["doc_type"] != "file" || fileRead["format"] != "text" || !strings.Contains(fileRead["content"].(string), "uniqueFileComment") {
		t.Fatalf("doc_read file all = %v", fileRead)
	}
	fileBlockRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": fileNode.ID, "block_ids": []any{"page_1"}})
	blockContent := fileBlockRead["content"].(string)
	if !strings.Contains(blockContent, "uniqueFileOne") || strings.Contains(blockContent, "uniqueFileTwo") {
		t.Fatalf("doc_read file block_ids = %q", blockContent)
	}
	fileRangeRead := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": fileNode.ID, "page_range": []any{2, 3}})
	rangeContent := fileRangeRead["content"].(string)
	if !strings.Contains(rangeContent, "uniqueFileTwo") || !strings.Contains(rangeContent, "uniqueFileThree") || strings.Contains(rangeContent, "uniqueFileOne") {
		t.Fatalf("doc_read file page_range = %q", rangeContent)
	}
	fileStringRange := f.mustTool(mcp.ToolDocRead, map[string]any{"doc_id": fileNode.ID, "page_range": "2-2"})
	if got := fileStringRange["content"].(string); !strings.Contains(got, "uniqueFileTwo") || strings.Contains(got, "uniqueFileThree") {
		t.Fatalf("doc_read file string page_range = %q", got)
	}

	// Missing local payload object reports object_ready=false in tree metadata.
	missingSHA := strings.Repeat("c", 64)
	missingNode, err := f.app.CreateNode(f.ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Remote Only PDF",
		Payload: &vault.ObjectRef{ObjectID: missingSHA, Filename: "remote.pdf", MimeType: "application/pdf", ByteSize: 1234},
	})
	if err != nil {
		t.Fatalf("CreateNode(missing object): %v", err)
	}
	tree = f.mustTool(mcp.ToolVaultListTree, map[string]any{})
	missingTree := findTreeNode(t, tree, missingNode.ID)
	if missingTree == nil || missingTree["object_ready"] != false || missingTree["byte_size"].(float64) != 1234 {
		t.Fatalf("missing object list_tree metadata = %v", missingTree)
	}
}
