package desktop_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/mcp"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync/webtest"
)

func strPtr(s string) *string { return &s }

func putDesktopRemoteNodeAny(t *testing.T, srv *webtest.Server, node *vault.Node) {
	t.Helper()
	if node.Tags == nil {
		node.Tags = []string{}
	}
	if node.Payload != nil && node.Payload.ObjectID != "" {
		node.ContentHash = vault.ObjectContentHash(node.Payload.ObjectID)
	}
	raw, err := vault.CanonicalEnvelopeJSON(node)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON: %v", err)
	}
	srv.SetFile("nodes/"+node.ID+vault.NodeFileSuffix, raw)
}

func storeRemoteMarkdownBlob(t *testing.T, srv *webtest.Server, filename string, data []byte) (string, int64) {
	t.Helper()
	sha := vault.SumSHA256Hex(data)
	ext := "md"
	if idx := strings.LastIndex(filename, "."); idx > 0 && idx < len(filename)-1 {
		ext = strings.ToLower(filename[idx+1:])
	}
	srv.SetFile("objects/"+sha[:2]+"/"+sha+"."+ext, data)
	return sha, int64(len(data))
}

func TestDesktopMarkdownConflictMergeUsesTextDiffAndPersistsMergedAsset(t *testing.T) {
	ctx := context.Background()
	srv := desktopWebtestNew(t)
	state := desktop.NewShellState(nil)
	base := &fakeEditorRuntime{}
	rt := &mergeFakeRuntime{fakeEditorRuntime: base}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	baseText := "---\ntitle: Notes\n---\n\n# Notes\n\nbase line\n"
	node, err := state.App().CreateMarkdownDocument(ctx, nil, "Notes", "notes.md", []byte(baseText), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, node.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if _, err := state.ConfigureWebDAV(ctx, srv.URL(), "alice", "secret"); err != nil {
		t.Fatalf("ConfigureWebDAV: %v", err)
	}
	if _, err := state.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}

	localText := "---\ntitle: Notes\n---\n\n# Notes\n\nlocal line\r\n"
	localRes, err := state.App().UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID: node.ID, BaseRev: 1, Mode: app.PatchModeApply, Text: localText,
	})
	if err != nil || localRes.Rev != 2 {
		t.Fatalf("local UpdateMarkdownText = %+v err=%v", localRes, err)
	}

	remoteText := "---\ntitle: Notes\n---\n\n# Notes\n\nremote line\n"
	remoteSHA, remoteSize := storeRemoteMarkdownBlob(t, srv, "notes.md", []byte(remoteText))
	remote := desktopRemoteDoc(t, srv, node.ID)
	remote.Payload = &vault.ObjectRef{
		ObjectID: remoteSHA, Filename: "notes.md", MimeType: "text/markdown", ByteSize: remoteSize,
	}
	remote.Rev++
	putDesktopRemoteNodeAny(t, srv, remote)

	res, err := state.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict SyncNow = %+v err=%v", res, err)
	}
	conflicts, err := state.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	conflictID := conflicts[0].ID

	panel, err := state.OpenConflictMerge(ctx, conflictID)
	if err != nil {
		t.Fatalf("OpenConflictMerge: %v", err)
	}
	if panel.DocType != "markdown" || !panel.ContentConflict || !panel.DiffActive || panel.Markdown == nil {
		t.Fatalf("markdown conflict panel = %+v", panel)
	}
	if panel.Markdown.LocalText != localText || panel.Markdown.RemoteText != remoteText ||
		!panel.Markdown.LocalTextAvailable || !panel.Markdown.RemoteTextAvailable {
		t.Fatalf("markdown conflict texts = %+v", panel.Markdown)
	}
	applied := base.activeDocument()
	if applied.ViewMode != desktop.TabViewConflict || applied.DocType != "markdown" || applied.ConflictMerge == nil {
		t.Fatalf("runtime not switched to markdown text diff view: %+v", applied)
	}
	if applied.ConflictMerge.DocType != "markdown" || applied.ConflictMerge.Markdown == nil ||
		applied.ConflictMerge.Markdown.LocalText != localText ||
		applied.ConflictMerge.Markdown.RemoteText != remoteText {
		t.Fatalf("markdown conflict merge payload = %+v", applied.ConflictMerge)
	}

	// Missing merged text must be rejected without mutating the node or clearing the conflict.
	before, _ := state.App().GetNode(ctx, node.ID)
	rt.setMergeState(desktop.ConflictMergeState{ConflictID: conflictID})
	if _, err := state.ConfirmConflictMerge(ctx); err == nil {
		t.Fatalf("ConfirmConflictMerge should reject missing merged markdown text")
	}
	after, _ := state.App().GetNode(ctx, node.ID)
	if after.Rev != before.Rev || after.Payload.ObjectID != before.Payload.ObjectID {
		t.Fatalf("missing merged text mutated node: before=%+v after=%+v", before, after)
	}
	if cs, _ := state.ListConflicts(ctx); len(cs) != 1 {
		t.Fatalf("missing merged text cleared conflict: %+v", cs)
	}

	mergedText := "---\ntitle: Notes\n---\n\n# Notes\n\nlocal line\r\nremote line\r\n"
	rt.setMergeState(desktop.ConflictMergeState{
		ConflictID: conflictID,
		Decisions:  map[string]string{"hunk-0": "both"},
		MergedText: strPtr(mergedText),
	})
	resolved, err := state.ConfirmConflictMerge(ctx)
	if err != nil {
		t.Fatalf("ConfirmConflictMerge markdown: %v", err)
	}
	if resolved.Rev != before.Rev+1 || resolved.Payload == nil ||
		resolved.Payload.ObjectID == before.Payload.ObjectID || resolved.Payload.ObjectID == remoteSHA {
		t.Fatalf("resolved markdown node = %+v", resolved)
	}
	_, stored, err := state.App().ActiveVault().ReadObjectBytes(ctx, resolved.Payload.ObjectID)
	if err != nil || string(stored) != mergedText {
		t.Fatalf("merged markdown object = %q err=%v, want %q", stored, err, mergedText)
	}
	if resolved.ContentHash != vault.ObjectContentHash(resolved.Payload.ObjectID) {
		t.Fatalf("resolved content_hash = %q", resolved.ContentHash)
	}
	if cs, _ := state.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("conflict not cleared: %+v", cs)
	}
	restored := base.activeDocument()
	if restored.ViewMode == desktop.TabViewConflict || restored.ConflictMerge != nil {
		t.Fatalf("runtime not restored after markdown merge: %+v", restored)
	}
	if restored.MarkdownText != mergedText {
		t.Fatalf("restored markdown text = %q", restored.MarkdownText)
	}
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	search, err := state.App().Search(ctx, vault.SearchRequest{Query: "remote"})
	if err != nil {
		t.Fatalf("Search merged markdown: %v", err)
	}
	found := false
	for _, hit := range search.Results {
		if hit.DocID == node.ID && hit.DocType == "markdown" {
			found = true
		}
	}
	if !found {
		t.Fatalf("merged markdown not re-indexed: %+v", search.Results)
	}
	if res2, err := state.SyncNow(ctx); err != nil || res2.Pushed != 1 || res2.Conflicts != 0 {
		t.Fatalf("post-merge SyncNow = %+v err=%v", res2, err)
	}
	remoteAfter := desktopRemoteDoc(t, srv, node.ID)
	if remoteAfter.Payload == nil || remoteAfter.Payload.ObjectID != resolved.Payload.ObjectID {
		t.Fatalf("remote merged markdown = %+v", remoteAfter)
	}
}

func TestDesktopMarkdownProposalDiffStaleAndMergeEndToEnd(t *testing.T) {
	f := newDesktopMCPFixture(t)
	node, err := f.state.App().CreateMarkdownDocument(f.ctx, nil, "Proposal MD", "proposal.md", []byte("# Base\n\nbase line\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument: %v", err)
	}
	if _, err := f.state.OpenTab(f.ctx, node.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}

	targetText := "# Proposal\n\nproposal line\n"
	propOut := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": node.ID, "base_rev": 1, "text": targetText,
	})
	propID := propOut["proposal"].(map[string]any)["id"].(string)
	if propID == "" || propOut["proposal"].(map[string]any)["kind"] != "text" {
		t.Fatalf("doc_update_text proposal = %v", propOut)
	}
	if f.state.ProposalCount.Peek() != 1 {
		t.Fatalf("proposal queue not updated: %d", f.state.ProposalCount.Peek())
	}

	localText := "# Local\n\nlocal line\n"
	localOut := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": node.ID, "base_rev": 1, "mode": "apply", "text": localText,
	})
	if localOut["rev"].(float64) != 2 {
		t.Fatalf("local apply = %v", localOut)
	}

	// Accepting a stale text proposal never blind-overwrites; it opens the text diff merge.
	staleRes := f.mustTool(mcp.ToolProposalResolve, map[string]any{
		"proposal_id": propID, "action": "accept",
	})
	if staleRes["status"] != "stale" || staleRes["requires_merge"] != true || staleRes["diff_opened"] != true {
		t.Fatalf("stale proposal resolve = %v", staleRes)
	}
	cur, _ := f.state.App().GetNode(f.ctx, node.ID)
	if cur.Rev != 2 {
		t.Fatalf("stale accept mutated rev: %d", cur.Rev)
	}
	if _, raw, _, err := f.state.App().ReadMarkdownDocument(f.ctx, node.ID); err != nil || string(raw) != localText {
		t.Fatalf("stale accept overwrote local markdown: %q err=%v", raw, err)
	}
	applied := f.base.activeDocument()
	if applied.ViewMode != desktop.TabViewConflict || applied.DocType != "markdown" || applied.ProposalMerge == nil {
		t.Fatalf("stale proposal did not enter markdown diff view: %+v", applied)
	}
	payload := applied.ProposalMerge
	if payload.ProposalID != propID || payload.Kind != app.ProposalKindText || payload.DocType != "markdown" ||
		!payload.Stale || payload.BaseRev != 1 || payload.CurrentRev != 2 ||
		payload.LocalText != localText || payload.TargetText != targetText {
		t.Fatalf("markdown proposal merge payload = %+v", payload)
	}

	// Missing merged_text is rejected and does not clear the proposal.
	f.rt.setProposalMerge(desktop.ProposalMergeState{ProposalID: propID})
	if _, err := f.state.ConfirmProposalMerge(f.ctx); err == nil {
		t.Fatalf("ConfirmProposalMerge should reject missing merged markdown text")
	}
	if props, _ := f.state.App().ListProposals(f.ctx); len(props) != 1 || props[0].ID != propID {
		t.Fatalf("missing merged text cleared proposal: %+v", props)
	}
	curAfter, _ := f.state.App().GetNode(f.ctx, node.ID)
	if curAfter.Rev != 2 {
		t.Fatalf("missing merged text mutated doc: %+v", curAfter)
	}

	mergedText := "# Merged\n\nlocal line\nproposal line\n"
	f.rt.setProposalMerge(desktop.ProposalMergeState{
		ProposalID: propID,
		Decisions:  map[string]string{"hunk-0": "both"},
		MergedText: strPtr(mergedText),
	})
	mergedNode, err := f.state.ConfirmProposalMerge(f.ctx)
	if err != nil {
		t.Fatalf("ConfirmProposalMerge markdown text: %v", err)
	}
	if mergedNode.Rev != 3 || mergedNode.Payload == nil || mergedNode.Payload.ObjectID == cur.Payload.ObjectID {
		t.Fatalf("merged markdown node = %+v", mergedNode)
	}
	_, raw, _, err := f.state.App().ReadMarkdownDocument(f.ctx, node.ID)
	if err != nil || string(raw) != mergedText {
		t.Fatalf("merged markdown = %q err=%v", raw, err)
	}
	if props, _ := f.state.App().ListProposals(f.ctx); len(props) != 0 {
		t.Fatalf("proposal not cleared: %+v", props)
	}
	if f.state.ProposalDiffOpen.Peek() {
		t.Fatalf("proposal diff panel still open")
	}
	if err := f.state.App().WaitIndexing(f.ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	search, err := f.state.App().Search(f.ctx, vault.SearchRequest{Query: "Merged"})
	if err != nil || len(search.Results) == 0 {
		t.Fatalf("merged markdown not re-indexed: %+v err=%v", search, err)
	}

	// Fresh proposal with matching base_rev accepts directly and hot-updates the active plugin.
	freshText := "# Fresh\n\nfresh target\n"
	freshProp := f.mustTool(mcp.ToolDocUpdateText, map[string]any{
		"doc_id": node.ID, "base_rev": 3, "text": freshText,
	})
	freshID := freshProp["proposal"].(map[string]any)["id"].(string)
	freshRes := f.mustTool(mcp.ToolProposalResolve, map[string]any{
		"proposal_id": freshID, "action": "accept",
	})
	if freshRes["status"] != "accepted" || freshRes["rev"].(float64) != 4 || freshRes["editor_updated"] != true {
		t.Fatalf("fresh text proposal accept = %v", freshRes)
	}
	_, raw, _, _ = f.state.App().ReadMarkdownDocument(f.ctx, node.ID)
	if string(raw) != freshText {
		t.Fatalf("fresh accepted markdown = %q", raw)
	}
	hot := f.base.activeDocument()
	if hot.DocType != "markdown" || hot.Replace == nil || !hot.Replace.PreserveSelection ||
		!hot.Replace.AddToHistory || hot.Replace.EmitUpdate {
		t.Fatalf("fresh markdown hot update = %+v", hot)
	}
	if hot.MarkdownText != freshText {
		t.Fatalf("fresh markdown hot text = %q", hot.MarkdownText)
	}
}

func TestDesktopMarkdownSaveByteFaithfulReferencesAndAnchor(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()
	target, err := state.App().CreateMarkdownDocument(ctx, nil, "Target", "target.md", []byte("# Target\n\n## Two\nbody\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument(target): %v", err)
	}
	imgRec, err := v.StoreObject(ctx, "pic.png", "image/png", []byte("\x89PNG\r\n\x1a\nfake"))
	if err != nil {
		t.Fatalf("StoreObject: %v", err)
	}
	source, err := state.App().CreateMarkdownDocument(ctx, nil, "Source", "source.md", []byte("# One\n\n[kdoc](kdoc://doc/"+target.ID+"#sec_2)\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument(source): %v", err)
	}
	if _, err := state.OpenTab(ctx, source.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	body := "---\ntitle: Source\n---\n\n# One\n\n  indented\r\n\r\n![pic](kdoc://asset/" + imgRec.SHA256 + ")\r\n[kdoc](kdoc://doc/" + target.ID + "#sec_2)\r\n\r\n## Two\n\n  tail\r\n"
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   source.ID,
		DocType: "markdown",
		Dirty:   true,
		EditSeq: 1,
		DirtyPayload: &desktop.PluginFlushPayload{
			Kind:         "markdown_text",
			MarkdownText: body,
		},
	})
	flushed, err := state.FlushActive(ctx)
	if err != nil || !flushed.Saved || flushed.Rev != 2 {
		t.Fatalf("FlushActive markdown = %+v err=%v", flushed, err)
	}
	node, err := state.App().GetNode(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	_, stored, err := v.ReadObjectBytes(ctx, node.Payload.ObjectID)
	if err != nil || string(stored) != body {
		t.Fatalf("byte-faithful markdown save mismatch: %q err=%v", stored, err)
	}
	refs := node.ReferencedObjectIDs()
	wantRefs := map[string]bool{node.Payload.ObjectID: true, imgRec.SHA256: true}
	if len(refs) != len(wantRefs) || !wantRefs[refs[0]] || !wantRefs[refs[1]] {
		t.Fatalf("markdown ReferencedObjectIDs = %v, want %v", refs, wantRefs)
	}
	if err := state.App().WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	links, err := state.App().GetDocumentLinks(ctx, source.ID)
	if err != nil || len(links.Outlinks) != 1 || links.Outlinks[0].DocID != target.ID ||
		links.Outlinks[0].BlockID != "sec_2" || links.Outlinks[0].SourceBlockID != "sec_2" {
		t.Fatalf("markdown links = %+v err=%v", links, err)
	}
	search, err := state.App().Search(ctx, vault.SearchRequest{Query: "indented"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, hit := range search.Results {
		if hit.DocID == source.ID && hit.DocType == "markdown" && hit.Anchor == "sec_2" {
			found = true
		}
	}
	if !found {
		t.Fatalf("saved markdown not indexed: %+v", search.Results)
	}

	// Anchor open delivers sec_<n> to the plugin runtime and scrolls to it.
	anchorRT := &anchorFakeRuntime{}
	state.SetPluginRuntime(anchorRT)
	if _, err := state.OpenDocumentAt(ctx, source.ID, "sec_2", 0); err != nil {
		t.Fatalf("OpenDocumentAt sec_2: %v", err)
	}
	applied := anchorRT.current
	if applied.DocType != "markdown" || applied.Anchor != "sec_2" {
		t.Fatalf("markdown anchor payload = %+v", applied)
	}
	if applied.MarkdownText != body {
		t.Fatalf("markdown payload text = %q", applied.MarkdownText)
	}
	if len(anchorRT.anchors) != 1 || anchorRT.anchors[0] != "sec_2" {
		t.Fatalf("scroll anchors = %v, want [sec_2]", anchorRT.anchors)
	}
}

func TestDesktopMarkdownFlushOnBlurTabSwitchAndClose(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	md, err := state.App().CreateMarkdownDocument(ctx, nil, "MD", "md.md", []byte("v1"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument: %v", err)
	}
	other, err := state.CreateDocument(ctx, "", "Other", testDocMap("other"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, md.ID); err != nil {
		t.Fatalf("OpenTab markdown: %v", err)
	}
	v := state.App().ActiveVault()
	readMD := func() string {
		t.Helper()
		_, raw, _, rerr := state.App().ReadMarkdownDocument(ctx, md.ID)
		if rerr != nil {
			t.Fatalf("ReadMarkdownDocument: %v", rerr)
		}
		return raw
	}
	setDirty := func(text string, seq int64) {
		rt.setBuffer(desktop.EditorBuffer{
			DocID: md.ID, DocType: "markdown", Dirty: true, EditSeq: seq,
			DirtyPayload: &desktop.PluginFlushPayload{Kind: "markdown_text", MarkdownText: text},
		})
	}

	// Blur synchronously flushes markdown text.
	setDirty("v2\r\n  kept\r\n", 1)
	blurRes, err := state.OnWindowBlur(ctx)
	if err != nil || !blurRes.Saved || blurRes.Rev != 2 || readMD() != "v2\r\n  kept\r\n" {
		t.Fatalf("OnWindowBlur markdown = %+v err=%v body=%q", blurRes, err, readMD())
	}

	// Switching tabs flushes the outgoing markdown tab.
	setDirty("v3\n\n", 2)
	if _, err := state.OpenTab(ctx, other.ID); err != nil {
		t.Fatalf("OpenTab other: %v", err)
	}
	if got := readMD(); got != "v3\n\n" {
		t.Fatalf("tab switch did not flush markdown: %q", got)
	}
	node, _ := state.App().GetNode(ctx, md.ID)
	if node.Rev != 3 || node.Payload == nil {
		t.Fatalf("markdown node after tab switch = %+v", node)
	}

	// Closing the active markdown tab flushes pending edits.
	if _, err := state.OpenTab(ctx, md.ID); err != nil {
		t.Fatalf("OpenTab markdown again: %v", err)
	}
	setDirty("v4", 3)
	if _, err := state.CloseTab(ctx, md.ID); err != nil {
		t.Fatalf("CloseTab markdown: %v", err)
	}
	if got := readMD(); got != "v4" {
		t.Fatalf("tab close did not flush markdown: %q", got)
	}
	if _, _, err := v.ReadObjectBytes(ctx, md.Payload.ObjectID); err == nil {
		// Old asset may still exist until GC, but the node must point at new text.
		_ = err
	}
}

func TestDesktopConvertMarkdownFlushesDirtyEditsAndUpdatesTabs(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	mdActive, err := state.App().CreateMarkdownDocument(ctx, nil, "Active MD", "active.md", []byte("# Old\n\nold text\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument(active): %v", err)
	}
	mdBg, err := state.App().CreateMarkdownDocument(ctx, nil, "Background MD", "bg.md", []byte("# Bg\n\nbg text\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument(bg): %v", err)
	}
	if _, err := state.OpenTab(ctx, mdBg.ID); err != nil {
		t.Fatalf("OpenTab(bg): %v", err)
	}
	if _, err := state.OpenTab(ctx, mdActive.ID); err != nil {
		t.Fatalf("OpenTab(active): %v", err)
	}

	// Dirty edits in active markdown tab must be flushed before converting to KDoc.
	rt.setBuffer(desktop.EditorBuffer{
		DocID:   mdActive.ID,
		DocType: "markdown",
		Dirty:   true,
		EditSeq: 1,
		DirtyPayload: &desktop.PluginFlushPayload{
			Kind:         "markdown_text",
			MarkdownText: "# Fresh Heading\n\nfresh markdown body\n",
		},
	})
	if err := state.NotifyEditorDirty(ctx, mdActive.ID); err != nil {
		t.Fatal(err)
	}

	convActive, err := state.ConvertNodeToKDoc(ctx, mdActive.ID)
	if err != nil {
		t.Fatalf("ConvertNodeToKDoc(active): %v", err)
	}
	if convActive.EffectiveDocType() != vault.DocTypeKDoc {
		t.Fatalf("converted active doc_type = %q, want kdoc", convActive.EffectiveDocType())
	}
	kdocBody := readDesktopNodeKDoc(t, state.App().ActiveVault(), &convActive)
	if !strings.Contains(string(mustJSON(t, kdocBody)), "fresh markdown body") {
		t.Fatalf("converted active kdoc missing flushed edits: %+v", kdocBody)
	}
	applied := rt.activeDocument()
	if applied.DocType != "kdoc" || applied.Kdoc == nil {
		t.Fatalf("runtime not switched to kdoc after conversion: %+v", applied)
	}

	// Converting a background open markdown tab updates its tab metadata without switching tabs.
	convBg, err := state.ConvertNodeToKDoc(ctx, mdBg.ID)
	if err != nil {
		t.Fatalf("ConvertNodeToKDoc(bg): %v", err)
	}
	if convBg.EffectiveDocType() != vault.DocTypeKDoc {
		t.Fatalf("converted bg doc_type = %q, want kdoc", convBg.EffectiveDocType())
	}
	if state.ActiveTabDocID() != mdActive.ID {
		t.Fatalf("background conversion switched active tab to %q", state.ActiveTabDocID())
	}
	tabs, err := state.ListTabs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundBg := false
	for _, tab := range tabs {
		if tab.DocID == mdBg.ID {
			foundBg = true
			if tab.DocType != "kdoc" || tab.Rev != convBg.Rev || tab.Dirty {
				t.Fatalf("background tab not updated after conversion: %+v", tab)
			}
		}
	}
	if !foundBg {
		t.Fatalf("background tab missing: %+v", tabs)
	}
}
