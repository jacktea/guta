package app_test

import (
	"context"
	"encoding/json"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

func storeRemoteBlobOnServer(t *testing.T, srv *webtest.Server, filename, mediaType string, data []byte) (string, int64) {
	t.Helper()
	sha := vault.SumSHA256Hex(data)
	ext := "bin"
	if idx := strings.LastIndex(filename, "."); idx > 0 && idx < len(filename)-1 {
		ext = strings.ToLower(filename[idx+1:])
	}
	srv.SetFile("objects/"+sha[:2]+"/"+sha+"."+ext, data)
	return sha, int64(len(data))
}

func putRemoteAppNodeAny(t *testing.T, srv *webtest.Server, node *vault.Node) {
	t.Helper()
	if node.Tags == nil {
		node.Tags = []string{}
	}
	if node.Payload != nil {
		node.ContentHash = vault.ObjectContentHash(node.Payload.ObjectID)
	}
	raw, err := vault.CanonicalEnvelopeJSON(node)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON: %v", err)
	}
	srv.SetFile("nodes/"+node.ID+vault.NodeFileSuffix, raw)
}

func updateLocalNode(t *testing.T, v *vault.Vault, nodeID string, mutate func(in *vault.ResolvedNodeInput)) *vault.Node {
	t.Helper()
	ctx := context.Background()
	node, err := v.GetNode(ctx, nodeID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	in := vault.ResolvedNodeInput{
		Title:     node.Title,
		SortOrder: node.SortOrder,
		Tags:      append([]string(nil), node.Tags...),
	}
	if node.ParentID != nil {
		p := *node.ParentID
		in.ParentID = &p
	}
	if node.Payload != nil {
		p := *node.Payload
		p.Meta = vault.CloneMeta(node.Payload.Meta)
		in.Payload = &p
	}
	if len(node.Sidecars) > 0 {
		in.Sidecars = vault.CloneSidecars(node.Sidecars)
	}
	if len(node.Meta) > 0 {
		in.Meta = vault.CloneMeta(node.Meta)
	}
	if mutate != nil {
		mutate(&in)
	}
	updated, err := v.ApplyResolvedNode(ctx, nodeID, in)
	if err != nil {
		t.Fatalf("ApplyResolvedNode: %v", err)
	}
	return updated
}

func TestAppMarkdownConflictTextDiffClassificationAndSaveAsCopy(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()

	baseData := []byte("# Notes\n\nbase text\n")
	baseRec, err := v.StoreBlobObject(ctx, "notes.md", "text/markdown", baseData)
	if err != nil {
		t.Fatalf("StoreBlobObject(base): %v", err)
	}
	mdNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "Notes",
		Payload: &vault.ObjectRef{ObjectID: baseRec.SHA256, Filename: "notes.md", MimeType: "text/markdown", ByteSize: baseRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(markdown): %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}

	localData := []byte("# Notes\n\nlocal text\n")
	localRec, err := v.StoreBlobObject(ctx, "notes.md", "text/markdown", localData)
	if err != nil {
		t.Fatalf("StoreBlobObject(local): %v", err)
	}
	updateLocalNode(t, v, mdNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Payload = &vault.ObjectRef{ObjectID: localRec.SHA256, Filename: "notes.md", MimeType: "text/markdown", ByteSize: localRec.ByteSize}
	})

	remoteData := []byte("# Notes\n\nremote text\n")
	remoteSHA, remoteSize := storeRemoteBlobOnServer(t, srv, "notes.md", "text/markdown", remoteData)
	remote := fetchRemoteAppNode(t, srv, mdNode.ID)
	remote.Payload = &vault.ObjectRef{ObjectID: remoteSHA, Filename: "notes.md", MimeType: "text/markdown", ByteSize: remoteSize}
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	putRemoteAppNodeAny(t, srv, remote)

	res, err := a.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict SyncNow = %+v err=%v", res, err)
	}
	conflicts, err := a.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	c := conflicts[0]
	if c.DocType != "markdown" || c.Tier != websync.ConflictTierMarkdown || c.Kind != websync.ConflictContent {
		t.Fatalf("markdown conflict classification = %+v", c)
	}
	if c.LocalPayloadObjectID != localRec.SHA256 || c.RemotePayloadObjectID != remoteSHA {
		t.Fatalf("markdown conflict object ids = local %s remote %s", c.LocalPayloadObjectID, c.RemotePayloadObjectID)
	}

	detail, err := a.GetConflictDetail(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if detail.DocType != vault.DocTypeMarkdown || detail.Tier != websync.ConflictTierMarkdown ||
		!detail.ContentConflict || detail.MetadataOnly || detail.Markdown == nil {
		t.Fatalf("markdown detail = %+v", detail)
	}
	if !detail.Markdown.TextDiff || detail.Markdown.LocalObjectID != localRec.SHA256 ||
		detail.Markdown.RemoteObjectID != remoteSHA || !detail.Markdown.LocalTextAvailable ||
		detail.Markdown.LocalText != string(localData) {
		t.Fatalf("markdown detail payload = %+v", detail.Markdown)
	}
	// Fetch remote markdown object on demand; detail then exposes both texts for text diff.
	if rec, err := a.FetchObject(ctx, remoteSHA, nil); err != nil || rec.SHA256 != remoteSHA {
		t.Fatalf("FetchObject(remote markdown) = %+v err=%v", rec, err)
	}
	detail, err = a.GetConflictDetail(ctx, c.ID)
	if err != nil || detail.Markdown == nil || !detail.Markdown.RemoteTextAvailable || detail.Markdown.RemoteText != string(remoteData) {
		t.Fatalf("markdown detail after fetch = %+v err=%v", detail, err)
	}

	// Save-as-copy: keep local original, create copy from remote envelope + object.
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: c.ID,
		Action:     app.ConflictActionSaveAsCopy,
	})
	if err != nil {
		t.Fatalf("ResolveConflict(save_as_copy): %v", err)
	}
	if resolved == nil || resolved.ID != mdNode.ID || resolved.Payload == nil || resolved.Payload.ObjectID != localRec.SHA256 {
		t.Fatalf("save-as-copy altered local original: %+v", resolved)
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("save-as-copy did not clear conflict: %+v", cs)
	}
	nodes, err := a.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	var copyNode *vault.Node
	for i := range nodes {
		if nodes[i].ID != mdNode.ID && nodes[i].DocType == vault.DocTypeMarkdown {
			cp := nodes[i]
			copyNode = &cp
		}
	}
	if copyNode == nil {
		t.Fatalf("save-as-copy did not create a new markdown node: %+v", nodes)
	}
	if !strings.HasPrefix(copyNode.Title, "Notes (conflict ") || copyNode.Payload == nil || copyNode.Payload.ObjectID != remoteSHA {
		t.Fatalf("copy node = %+v", copyNode)
	}
	if !v.HasLocalObject(ctx, remoteSHA) {
		t.Fatalf("copy node remote object not fetched locally")
	}

	res2, err := a.SyncNow(ctx)
	if err != nil || res2.Pushed < 2 || res2.Conflicts != 0 {
		t.Fatalf("post save-as-copy SyncNow = %+v err=%v", res2, err)
	}
	remoteOriginal := fetchRemoteAppNode(t, srv, mdNode.ID)
	if remoteOriginal.Payload == nil || remoteOriginal.Payload.ObjectID != localRec.SHA256 {
		t.Fatalf("remote original not overwritten with kept local: %+v", remoteOriginal)
	}
	remoteCopyRaw, ok := srv.Data("nodes/" + copyNode.ID + vault.NodeFileSuffix)
	if !ok {
		t.Fatalf("remote copy envelope missing")
	}
	var remoteCopy vault.Node
	if err := json.Unmarshal(remoteCopyRaw, &remoteCopy); err != nil {
		t.Fatalf("decode remote copy: %v", err)
	}
	if remoteCopy.Payload == nil || remoteCopy.Payload.ObjectID != remoteSHA {
		t.Fatalf("remote copy node = %+v", remoteCopy)
	}
}

func TestAppMarkdownConflictMergeTextCreatesNewAssetAndPushes(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()
	baseRec, _ := v.StoreBlobObject(ctx, "merge.md", "text/markdown", []byte("base"))
	mdNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "Merge MD",
		Payload: &vault.ObjectRef{ObjectID: baseRec.SHA256, Filename: "merge.md", MimeType: "text/markdown", ByteSize: baseRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	localRec, _ := v.StoreBlobObject(ctx, "merge.md", "text/markdown", []byte("local"))
	updateLocalNode(t, v, mdNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Payload = &vault.ObjectRef{ObjectID: localRec.SHA256, Filename: "merge.md", MimeType: "text/markdown", ByteSize: localRec.ByteSize}
	})
	remoteSHA, remoteSize := storeRemoteBlobOnServer(t, srv, "merge.md", "text/markdown", []byte("remote"))
	remote := fetchRemoteAppNode(t, srv, mdNode.ID)
	remote.Payload = &vault.ObjectRef{ObjectID: remoteSHA, Filename: "merge.md", MimeType: "text/markdown", ByteSize: remoteSize}
	remote.Rev++
	putRemoteAppNodeAny(t, srv, remote)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	merged := "local\nremote merged"
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID:   conflicts[0].ID,
		Action:       app.ConflictActionMerge,
		MarkdownText: &merged,
		Metadata:     app.DefaultMetadataMergeChoice(mustDetail(t, a, conflicts[0].ID).Local, mustDetail(t, a, conflicts[0].ID).Remote),
	})
	if err != nil {
		t.Fatalf("ResolveConflict(markdown merge): %v", err)
	}
	if resolved.Payload == nil || resolved.Payload.ObjectID == localRec.SHA256 || resolved.Payload.ObjectID == remoteSHA {
		t.Fatalf("merged markdown payload = %+v", resolved.Payload)
	}
	_, got, err := v.ReadObjectBytes(ctx, resolved.Payload.ObjectID)
	if err != nil || string(got) != merged {
		t.Fatalf("merged markdown object = %q err=%v", got, err)
	}
	if res2, err := a.SyncNow(ctx); err != nil || res2.Pushed != 1 || res2.Conflicts != 0 {
		t.Fatalf("post merge sync = %+v err=%v", res2, err)
	}
	remoteAfter := fetchRemoteAppNode(t, srv, mdNode.ID)
	if remoteAfter.Payload == nil || remoteAfter.Payload.ObjectID != resolved.Payload.ObjectID {
		t.Fatalf("remote merged markdown = %+v", remoteAfter)
	}
}

func mustDetail(t *testing.T, a *app.App, conflictID string) *app.ConflictDetail {
	t.Helper()
	detail, err := a.GetConflictDetail(context.Background(), conflictID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	return detail
}

func TestAppDrawingConflictDualSVGSlotsAndTakeRemote(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()

	storeObject := func(name, mime string, data []byte) *vault.ObjectRecord {
		rec, err := v.StoreBlobObject(ctx, name, mime, data)
		if err != nil {
			t.Fatalf("StoreBlobObject(%s): %v", name, err)
		}
		return rec
	}
	baseBlob := storeObject("arch.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"version":1,"nodes":[]}`))
	baseSVG := storeObject("arch.svg", "image/svg+xml", []byte(`<svg><rect width="1" height="1"/></svg>`))
	basePNG := storeObject("arch.png", "image/png", []byte("base-png"))
	drawingNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeDrawing, Title: "Arch Drawing",
		Payload: &vault.ObjectRef{ObjectID: baseBlob.SHA256, Filename: "arch.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: baseBlob.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarPreviewSVG: {ObjectID: baseSVG.SHA256, MimeType: baseSVG.MediaType, ByteSize: baseSVG.ByteSize},
			vault.SidecarPreviewPNG: {ObjectID: basePNG.SHA256, MimeType: basePNG.MediaType, ByteSize: basePNG.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	localBlob := storeObject("arch.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"version":1,"nodes":[{"id":"local"}]}`))
	localSVG := storeObject("local.svg", "image/svg+xml", []byte(`<svg><rect width="2" height="2"/></svg>`))
	localPNG := storeObject("local.png", "image/png", []byte("local-png"))
	updateLocalNode(t, v, drawingNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Payload = &vault.ObjectRef{ObjectID: localBlob.SHA256, Filename: "arch.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: localBlob.ByteSize}
		in.Sidecars = map[string]vault.ObjectRef{
			vault.SidecarPreviewSVG: {ObjectID: localSVG.SHA256, MimeType: localSVG.MediaType, ByteSize: localSVG.ByteSize},
			vault.SidecarPreviewPNG: {ObjectID: localPNG.SHA256, MimeType: localPNG.MediaType, ByteSize: localPNG.ByteSize},
		}
	})

	remoteBlobSHA, remoteBlobSize := storeRemoteBlobOnServer(t, srv, "arch.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"version":1,"nodes":[{"id":"remote"}]}`))
	remoteSVGSHA, remoteSVGSize := storeRemoteBlobOnServer(t, srv, "remote.svg", "image/svg+xml", []byte(`<svg><rect width="3" height="3"/></svg>`))
	remotePNGSHA, remotePNGSize := storeRemoteBlobOnServer(t, srv, "remote.png", "image/png", []byte("remote-png"))
	remote := fetchRemoteAppNode(t, srv, drawingNode.ID)
	remote.Payload = &vault.ObjectRef{ObjectID: remoteBlobSHA, Filename: "arch.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: remoteBlobSize}
	remote.SetSidecar(vault.SidecarPreviewSVG, vault.ObjectRef{ObjectID: remoteSVGSHA, MimeType: "image/svg+xml", ByteSize: remoteSVGSize})
	remote.SetSidecar(vault.SidecarPreviewPNG, vault.ObjectRef{ObjectID: remotePNGSHA, MimeType: "image/png", ByteSize: remotePNGSize})
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	putRemoteAppNodeAny(t, srv, remote)

	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	c := conflicts[0]
	if c.Tier != websync.ConflictTierDrawing || c.DocType != "drawing" {
		t.Fatalf("drawing conflict classification = %+v", c)
	}
	if c.LocalPreviewSVGObjectID != localSVG.SHA256 || c.RemotePreviewSVGObjectID != remoteSVGSHA {
		t.Fatalf("conflict SVG slots = %+v", c)
	}
	detail, err := a.GetConflictDetail(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if detail.Tier != websync.ConflictTierDrawing || detail.Drawing == nil || !detail.Drawing.DualSVGCompare {
		t.Fatalf("drawing detail = %+v", detail)
	}
	if detail.Drawing.LocalPreviewSVGObjectID != localSVG.SHA256 || detail.Drawing.RemotePreviewSVGObjectID != remoteSVGSHA ||
		detail.Drawing.LocalPayloadObjectID != localBlob.SHA256 || detail.Drawing.RemotePayloadObjectID != remoteBlobSHA {
		t.Fatalf("drawing detail slots = %+v", detail.Drawing)
	}

	taken, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: c.ID, Action: app.ConflictActionTakeRemote})
	if err != nil {
		t.Fatalf("ResolveConflict(take_remote): %v", err)
	}
	if taken.Payload == nil || taken.Payload.ObjectID != remoteBlobSHA ||
		taken.SidecarObjectID(vault.SidecarPreviewSVG) != remoteSVGSHA || taken.SidecarObjectID(vault.SidecarPreviewPNG) != remotePNGSHA {
		t.Fatalf("take_remote drawing node = %+v", taken)
	}
	for _, sha := range []string{remoteBlobSHA, remoteSVGSHA, remotePNGSHA} {
		if !v.HasLocalObject(ctx, sha) {
			t.Fatalf("take_remote did not fetch remote drawing object %s", sha)
		}
	}
	if cs, _ := a.ListConflicts(ctx); len(cs) != 0 {
		t.Fatalf("take_remote did not clear conflict: %+v", cs)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 0 || res.Conflicts != 0 {
		t.Fatalf("post take_remote sync = %+v err=%v", res, err)
	}
	remoteAfter := fetchRemoteAppNode(t, srv, drawingNode.ID)
	if remoteAfter.Payload == nil || remoteAfter.Payload.ObjectID != remoteBlobSHA {
		t.Fatalf("take_remote unexpectedly pushed local over remote: %+v", remoteAfter)
	}
}

func TestAppPDFAnnotationsOnlyConflictClassificationAndActions(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()

	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\nbody\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	baseAnn, err := v.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{"annotations":[]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(ann): %v", err)
	}
	pdfNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "paper.annotations.json", MimeType: baseAnn.MediaType, ByteSize: baseAnn.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	localAnn, err := v.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{"annotations":[{"id":"local"}]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(local ann): %v", err)
	}
	updateLocalNode(t, v, pdfNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Sidecars = map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: localAnn.SHA256, Filename: "paper.annotations.json", MimeType: localAnn.MediaType, ByteSize: localAnn.ByteSize},
		}
	})
	remoteAnnSHA, remoteAnnSize := storeRemoteBlobOnServer(t, srv, "paper.annotations.json", "application/json", []byte(`{"annotations":[{"id":"remote"}]}`))
	remote := fetchRemoteAppNode(t, srv, pdfNode.ID)
	remote.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{ObjectID: remoteAnnSHA, Filename: "paper.annotations.json", MimeType: "application/json", ByteSize: remoteAnnSize})
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	putRemoteAppNodeAny(t, srv, remote)

	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("annotations conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	c := conflicts[0]
	if c.Kind != websync.ConflictContent || c.Tier != websync.ConflictTierPDFAnnotations ||
		!c.AnnotationsOnly || c.PayloadConflict || c.DocType != "file" {
		t.Fatalf("PDF annotations-only classification = %+v", c)
	}
	if c.LocalAnnotationsObjectID != localAnn.SHA256 || c.RemoteAnnotationsObjectID != remoteAnnSHA {
		t.Fatalf("annotations ids = %+v", c)
	}
	detail, err := a.GetConflictDetail(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if !detail.ContentConflict || detail.MetadataOnly || detail.File == nil ||
		!detail.File.AnnotationsOnly || detail.File.PayloadConflict || !detail.File.AnnotationsConflict {
		t.Fatalf("PDF annotations detail = %+v file=%+v", detail, detail.File)
	}
	if detail.File.Local == nil || detail.File.Remote == nil ||
		detail.File.Local.ObjectID != pdfRec.SHA256 || detail.File.Remote.ObjectID != pdfRec.SHA256 ||
		detail.File.Local.Filename != "paper.pdf" || detail.File.Remote.Filename != "paper.pdf" {
		t.Fatalf("PDF file metadata comparison = %+v / %+v", detail.File.Local, detail.File.Remote)
	}

	// Save-as-copy on PDF annotations-only conflict.
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: c.ID, Action: app.ConflictActionSaveAsCopy})
	if err != nil {
		t.Fatalf("ResolveConflict(save_as_copy PDF): %v", err)
	}
	if resolved.ID != pdfNode.ID || resolved.SidecarObjectID(vault.SidecarAnnotations) != localAnn.SHA256 {
		t.Fatalf("PDF save-as-copy altered local original: %+v", resolved)
	}
	if !v.HasLocalObject(ctx, remoteAnnSHA) {
		t.Fatalf("PDF copy annotations sidecar not fetched locally")
	}
	nodes, _ := a.ListNodes(ctx, vault.ListFilter{})
	var copyNode *vault.Node
	for i := range nodes {
		if nodes[i].ID != pdfNode.ID && nodes[i].DocType == vault.DocTypeFile {
			cp := nodes[i]
			copyNode = &cp
		}
	}
	if copyNode == nil || !strings.HasPrefix(copyNode.Title, "Paper (conflict ") ||
		copyNode.Payload == nil || copyNode.Payload.ObjectID != pdfRec.SHA256 || copyNode.SidecarObjectID(vault.SidecarAnnotations) != remoteAnnSHA {
		t.Fatalf("PDF save-as-copy node = %+v", copyNode)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed < 2 || res.Conflicts != 0 {
		t.Fatalf("post PDF save-as-copy sync = %+v err=%v", res, err)
	}

	// Second PDF node: keep-local pushes local annotations back over remote.
	pdf2, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper 2",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "paper.annotations.json", MimeType: baseAnn.MediaType, ByteSize: baseAnn.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf2): %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("pdf2 base sync: %v", err)
	}
	localAnn2, _ := v.StoreBlobObject(ctx, "paper2.annotations.json", "application/json", []byte(`{"annotations":[{"id":"local2"}]}`))
	updateLocalNode(t, v, pdf2.ID, func(in *vault.ResolvedNodeInput) {
		in.Sidecars = map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: localAnn2.SHA256, Filename: "paper2.annotations.json", MimeType: localAnn2.MediaType, ByteSize: localAnn2.ByteSize},
		}
	})
	remoteAnn2SHA, remoteAnn2Size := storeRemoteBlobOnServer(t, srv, "paper2.annotations.json", "application/json", []byte(`{"annotations":[{"id":"remote2"}]}`))
	remote2 := fetchRemoteAppNode(t, srv, pdf2.ID)
	remote2.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{ObjectID: remoteAnn2SHA, Filename: "paper2.annotations.json", MimeType: "application/json", ByteSize: remoteAnn2Size})
	remote2.Rev++
	putRemoteAppNodeAny(t, srv, remote2)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("pdf2 conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ = a.ListConflicts(ctx)
	var c2 websync.Conflict
	for _, item := range conflicts {
		if item.NodeID == pdf2.ID {
			c2 = item
		}
	}
	if c2.ID == "" || c2.Tier != websync.ConflictTierPDFAnnotations {
		t.Fatalf("pdf2 conflict = %+v", conflicts)
	}
	kept, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: c2.ID, Action: app.ConflictActionKeepLocal})
	if err != nil {
		t.Fatalf("ResolveConflict(keep_local PDF): %v", err)
	}
	if kept.SidecarObjectID(vault.SidecarAnnotations) != localAnn2.SHA256 {
		t.Fatalf("keep_local changed local annotations: %+v", kept)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("post keep_local PDF sync = %+v err=%v", res, err)
	}
	remote2After := fetchRemoteAppNode(t, srv, pdf2.ID)
	if remote2After.SidecarObjectID(vault.SidecarAnnotations) != localAnn2.SHA256 {
		t.Fatalf("keep_local did not push local annotations: %+v", remote2After)
	}
}

func TestAppFileBlobConflictMetadataComparisonAndTakeRemote(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()

	baseData := []byte("base-docx-bytes")
	baseRec, err := v.StoreBlobObject(ctx, "report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", baseData)
	if err != nil {
		t.Fatalf("StoreBlobObject(base): %v", err)
	}
	fileNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Report",
		Payload: &vault.ObjectRef{ObjectID: baseRec.SHA256, Filename: "report.docx", MimeType: baseRec.MediaType, ByteSize: baseRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	localData := []byte("local-docx-bytes-longer")
	localRec, err := v.StoreBlobObject(ctx, "report-local.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", localData)
	if err != nil {
		t.Fatalf("StoreBlobObject(local): %v", err)
	}
	updateLocalNode(t, v, fileNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Payload = &vault.ObjectRef{ObjectID: localRec.SHA256, Filename: "report-local.docx", MimeType: localRec.MediaType, ByteSize: localRec.ByteSize}
	})
	remoteData := []byte("remote-docx-bytes")
	remoteSHA, remoteSize := storeRemoteBlobOnServer(t, srv, "report-remote.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", remoteData)
	remote := fetchRemoteAppNode(t, srv, fileNode.ID)
	remote.Payload = &vault.ObjectRef{ObjectID: remoteSHA, Filename: "report-remote.docx", MimeType: remote.Payload.MimeType, ByteSize: remoteSize}
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(2 * time.Minute)
	putRemoteAppNodeAny(t, srv, remote)

	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("file payload conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	c := conflicts[0]
	if c.DocType != "file" || c.Tier != websync.ConflictTierFileMetadata || !c.PayloadConflict || c.AnnotationsOnly {
		t.Fatalf("file payload conflict classification = %+v", c)
	}
	if c.LocalPayloadObjectID != localRec.SHA256 || c.RemotePayloadObjectID != remoteSHA {
		t.Fatalf("file payload ids = %+v", c)
	}
	detail, err := a.GetConflictDetail(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if detail.Tier != websync.ConflictTierFileMetadata || detail.File == nil || !detail.File.PayloadConflict || detail.File.AnnotationsOnly {
		t.Fatalf("file detail = %+v file=%+v", detail, detail.File)
	}
	if detail.File.Local == nil || detail.File.Remote == nil ||
		detail.File.Local.Filename != "report-local.docx" || detail.File.Remote.Filename != "report-remote.docx" ||
		detail.File.Local.ByteSize != int64(len(localData)) || detail.File.Remote.ByteSize != int64(len(remoteData)) ||
		detail.File.Local.SHA256 != localRec.SHA256 || detail.File.Remote.SHA256 != remoteSHA ||
		detail.File.Local.UpdatedAt.IsZero() || detail.File.Remote.UpdatedAt.IsZero() {
		t.Fatalf("file metadata comparison local=%+v remote=%+v", detail.File.Local, detail.File.Remote)
	}

	taken, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: c.ID, Action: app.ConflictActionTakeRemote})
	if err != nil {
		t.Fatalf("ResolveConflict(take_remote): %v", err)
	}
	if taken.Payload == nil || taken.Payload.ObjectID != remoteSHA || taken.Payload.Filename != "report-remote.docx" {
		t.Fatalf("take_remote file node = %+v", taken)
	}
	if !v.HasLocalObject(ctx, remoteSHA) {
		t.Fatalf("take_remote did not fetch remote file payload")
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 0 || res.Conflicts != 0 {
		t.Fatalf("post take_remote file sync = %+v err=%v", res, err)
	}
	remoteAfter := fetchRemoteAppNode(t, srv, fileNode.ID)
	if remoteAfter.Payload == nil || remoteAfter.Payload.ObjectID != remoteSHA {
		t.Fatalf("take_remote overwrote remote file: %+v", remoteAfter)
	}
	// Ensure unsupported explicit action is rejected.
	if _, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{ConflictID: c.ID, Action: app.ConflictResolveAction("bogus")}); err == nil {
		t.Fatalf("invalid conflict action unexpectedly succeeded")
	}
}

func TestAppKDocConflictRetainsTierAndDualLayerMerge(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	doc, err := a.CreateDocument(ctx, nil, "KDoc Tier", sampleKDoc("base"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if _, err := a.UpdateDocument(ctx, doc.ID, sampleKDoc("local body")); err != nil {
		t.Fatalf("UpdateDocument local: %v", err)
	}
	remote := fetchRemoteAppNode(t, srv, doc.ID)
	remote.Title = "Remote KDoc Title"
	setRemoteNodeKDoc(t, a, srv, remote, sampleKDoc("remote body"))
	remote.Rev++
	putRemoteAppNode(t, srv, remote)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("kdoc conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	c := conflicts[0]
	if c.Tier != websync.ConflictTierKDoc || c.DocType != "kdoc" || c.Kind != websync.ConflictContent {
		t.Fatalf("kdoc conflict classification = %+v", c)
	}
	detail, err := a.GetConflictDetail(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if detail.Tier != websync.ConflictTierKDoc || detail.Markdown != nil || detail.Drawing != nil || detail.File != nil {
		t.Fatalf("kdoc detail tier payload = %+v", detail)
	}
	choice := detail.DefaultChoice
	choice.Title = app.ChoiceRemote
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: c.ID,
		Metadata:   choice,
		Kdoc:       sampleKDoc("merged body"),
	})
	if err != nil {
		t.Fatalf("ResolveConflict(kdoc merge): %v", err)
	}
	if resolved.Title != "Remote KDoc Title" || nodeKDocText(t, a, resolved) != "merged body" {
		t.Fatalf("kdoc merge result = %+v", resolved)
	}
	if c.Kind != websync.ConflictContent {
		t.Fatalf("kdoc conflict kind = %q, want content", c.Kind)
	}
}

func TestAppAssetGCPreservesMultiTypeReferences(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	clock := websync.NewFakeClock(start)
	a, _, _, _ := newAppWithServer(t, clock, vault.WithObjectGCSafetyWindow(24*time.Hour))
	v := a.ActiveVault()

	mdImage, _ := v.StoreObject(ctx, "md.png", "image/png", samplePNGData(t, color.RGBA{R: 1, A: 255}))
	mdBlob, _ := v.StoreBlobObject(ctx, "notes.md", "text/markdown", []byte("![x](kdoc://asset/"+mdImage.SHA256+")"))
	drawBlob, _ := v.StoreBlobObject(ctx, "d.drawing.json", "application/vnd.drawing-board.view+json", []byte(`{"version":1}`))
	drawSVG, _ := v.StoreBlobObject(ctx, "d.svg", "image/svg+xml", []byte("<svg/>"))
	drawPNG, _ := v.StoreObject(ctx, "d.png", "image/png", samplePNGData(t, color.RGBA{R: 2, A: 255}))
	fileBlob, _ := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4"))
	annBlob, _ := v.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{}`))
	embSchema, _ := v.StoreBlobObject(ctx, "emb.json", "application/json", []byte(`{"version":1}`))
	embSVG, _ := v.StoreBlobObject(ctx, "emb.svg", "image/svg+xml", []byte("<svg/>"))
	embPNG, _ := v.StoreObject(ctx, "emb.png", "image/png", samplePNGData(t, color.RGBA{R: 3, A: 255}))
	orphan, _ := v.StoreObject(ctx, "orphan.png", "image/png", samplePNGData(t, color.RGBA{R: 4, A: 255}))

	if _, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "MD",
		Payload: &vault.ObjectRef{ObjectID: mdBlob.SHA256, Filename: "notes.md", MimeType: "text/markdown", ByteSize: mdBlob.ByteSize},
	}); err != nil {
		t.Fatalf("CreateNode(md): %v", err)
	}
	if _, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeDrawing, Title: "Drawing",
		Payload: &vault.ObjectRef{ObjectID: drawBlob.SHA256, Filename: "d.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: drawBlob.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarPreviewSVG: {ObjectID: drawSVG.SHA256, MimeType: drawSVG.MediaType, ByteSize: drawSVG.ByteSize},
			vault.SidecarPreviewPNG: {ObjectID: drawPNG.SHA256, MimeType: drawPNG.MediaType, ByteSize: drawPNG.ByteSize},
		},
	}); err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}
	if _, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper",
		Payload: &vault.ObjectRef{ObjectID: fileBlob.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: fileBlob.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annBlob.SHA256, Filename: "paper.annotations.json", MimeType: annBlob.MediaType, ByteSize: annBlob.ByteSize},
		},
	}); err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	if _, err := a.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "KDoc",
		Kdoc:  sampleKDoc("embedded"),
		Sidecars: map[string]vault.ObjectRef{
			vault.EmbeddedDrawingSidecarKey("drw", 1, "schema"): {ObjectID: embSchema.SHA256, MimeType: embSchema.MediaType, ByteSize: embSchema.ByteSize},
			vault.EmbeddedDrawingSidecarKey("drw", 1, "svg"):    {ObjectID: embSVG.SHA256, MimeType: embSVG.MediaType, ByteSize: embSVG.ByteSize},
			vault.EmbeddedDrawingSidecarKey("drw", 1, "png"):    {ObjectID: embPNG.SHA256, MimeType: embPNG.MediaType, ByteSize: embPNG.ByteSize},
		},
	}); err != nil {
		t.Fatalf("CreateKDocNode(kdoc): %v", err)
	}
	clock.Advance(48 * time.Hour)
	report, err := a.CleanupUnreferencedObjects(ctx)
	if err != nil {
		t.Fatalf("CleanupUnreferencedObjects: %v", err)
	}
	protected := []string{mdImage.SHA256, mdBlob.SHA256, drawBlob.SHA256, drawSVG.SHA256, drawPNG.SHA256, fileBlob.SHA256, annBlob.SHA256, embSchema.SHA256, embSVG.SHA256, embPNG.SHA256}
	for _, sha := range protected {
		if !slices.Contains(report.KeptIDs, sha) {
			t.Fatalf("multi-type referenced object %s not protected: %+v", sha, report)
		}
	}
	if !slices.Contains(report.RemovedIDs, orphan.SHA256) {
		t.Fatalf("orphan object not removed: %+v", report)
	}
}
