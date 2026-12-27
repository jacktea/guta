package app_test

import (
	"bytes"
	"context"
	"image/color"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

const appDrawingSchema = `{"schemaVersion":1,"elements":[{"id":"e1","text":"App Drawing Label"}],"edges":[]}`
const appDrawingSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="240" height="160" viewBox="0 0 240 160"></svg>`
const appDrawingSVG2 = `<svg xmlns="http://www.w3.org/2000/svg" width="260" height="170" viewBox="0 0 260 170"></svg>`

func TestAppDrawingConflictKeepLocalAndSaveAsCopy(t *testing.T) {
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
	createDrawing := func(title string) *vault.Node {
		node, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
			Title: title, SchemaData: []byte(appDrawingSchema), SVGData: []byte(appDrawingSVG),
		})
		if err != nil {
			t.Fatalf("CreateDrawingNode: %v", err)
		}
		return node
	}
	makeConflict := func(node *vault.Node) (string, string, string, string) {
		local, err := v.SaveDrawingDocument(ctx, node.ID, vault.DrawingBundle{
			SchemaData: []byte(appDrawingSchema), SVGData: []byte(appDrawingSVG2),
		})
		if err != nil {
			t.Fatalf("SaveDrawingDocument(local): %v", err)
		}
		remoteSchema := storeObject("remote.drawing.json", vault.DrawingMimeType, []byte(`{"schemaVersion":1,"elements":[{"id":"r1","text":"Remote Drawing Label"}],"edges":[]}`))
		remoteSVG := storeObject("remote.svg", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="200"></svg>`))
		remotePNG := storeObject("remote.png", "image/png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0})
		remote := fetchRemoteAppNode(t, srv, node.ID)
		remote.Payload = &vault.ObjectRef{ObjectID: remoteSchema.SHA256, Filename: "remote.drawing.json", MimeType: vault.DrawingMimeType, ByteSize: remoteSchema.ByteSize}
		remote.SetSidecar(vault.SidecarPreviewSVG, vault.ObjectRef{ObjectID: remoteSVG.SHA256, MimeType: remoteSVG.MediaType, ByteSize: remoteSVG.ByteSize})
		remote.SetSidecar(vault.SidecarPreviewPNG, vault.ObjectRef{ObjectID: remotePNG.SHA256, MimeType: remotePNG.MediaType, ByteSize: remotePNG.ByteSize})
		remote.Rev++
		remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
		putRemoteAppNodeAny(t, srv, remote)
		res, err := a.SyncNow(ctx)
		if err != nil || res.Conflicts != 1 {
			t.Fatalf("conflict sync = %+v err=%v", res, err)
		}
		conflicts, _ := a.ListConflicts(ctx)
		if len(conflicts) != 1 || conflicts[0].Tier != websync.ConflictTierDrawing {
			t.Fatalf("conflicts = %+v", conflicts)
		}
		return conflicts[0].ID, local.Payload.ObjectID, remoteSchema.SHA256, remoteSVG.SHA256
	}

	// 1. keep_local preserves the local drawing and pushes it on the next sync.
	nodeA := createDrawing("Drawing A")
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync A: %v", err)
	}
	conflictA, localPayloadA, _, _ := makeConflict(nodeA)
	kept, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflictA, Action: app.ConflictActionKeepLocal,
	})
	if err != nil {
		t.Fatalf("ResolveConflict(keep_local): %v", err)
	}
	if kept.Payload == nil || kept.Payload.ObjectID != localPayloadA {
		t.Fatalf("keep_local changed local drawing: %+v", kept)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("post keep_local sync = %+v err=%v", res, err)
	}
	if remoteAfter := fetchRemoteAppNode(t, srv, nodeA.ID); remoteAfter.Payload == nil || remoteAfter.Payload.ObjectID != localPayloadA {
		t.Fatalf("keep_local did not push local payload: %+v", remoteAfter)
	}

	// 2. save_as_copy keeps local node untouched and creates a new drawing from remote.
	nodeB := createDrawing("Drawing B")
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync B: %v", err)
	}
	conflictB, localPayloadB, remotePayloadB, remoteSVGB := makeConflict(nodeB)
	keptB, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflictB, Action: app.ConflictActionSaveAsCopy,
	})
	if err != nil {
		t.Fatalf("ResolveConflict(save_as_copy): %v", err)
	}
	if keptB.Payload == nil || keptB.Payload.ObjectID != localPayloadB {
		t.Fatalf("save_as_copy mutated local drawing: %+v", keptB)
	}
	list, _ := v.ListNodes(ctx, vault.ListFilter{})
	var copyNode *vault.Node
	for i := range list {
		if list[i].ID != nodeB.ID && strings.Contains(list[i].Title, "Drawing B (conflict") {
			copyNode = &list[i]
		}
	}
	if copyNode == nil {
		t.Fatalf("save_as_copy did not create conflict copy node: %+v", list)
	}
	if copyNode.EffectiveDocType() != vault.DocTypeDrawing || copyNode.Payload == nil ||
		copyNode.Payload.ObjectID != remotePayloadB || copyNode.SidecarObjectID(vault.SidecarPreviewSVG) != remoteSVGB {
		t.Fatalf("conflict copy node = %+v", copyNode)
	}
}

func TestAppEmbeddedDrawingSavedEnvelopeExportsAndImportsDFPKG(t *testing.T) {
	ctx := context.Background()
	srcApp, srcVault, _ := newTestApp(t)
	tmp := t.TempDir()

	body := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Embedded host"}}},
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{
				"drawingId": "drw_embed_rt", "version": float64(1), "title": "Embedded RT", "width": float64(240), "align": "center",
			}},
		},
	}
	doc, err := srcApp.CreateDocument(ctx, nil, "Embedded Host", body)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	// Save only into the active Node Envelope sidecars["embedded_drawing/..."] (cache empty).
	png := testPNG(t, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	if _, _, err := srcVault.SaveEmbeddedDrawing(ctx, doc.ID, vault.EmbeddedDrawingInput{
		DrawingID: "drw_embed_rt", Title: "Embedded RT",
		SchemaData: []byte(appDrawingSchema), SVGData: []byte(appDrawingSVG), PNGData: png,
	}); err != nil {
		t.Fatalf("SaveEmbeddedDrawing: %v", err)
	}
	out := filepath.Join(tmp, "embedded.dfpkg")
	if _, err := srcApp.ExportNode(ctx, doc.ID, app.ExportFormatDFPKG, out); err != nil {
		t.Fatalf("ExportNode(dfpkg): %v", err)
	}

	dstApp := app.New()
	if _, err := dstApp.CreateVault(ctx, filepath.Join(tmp, "dst-vault")); err != nil {
		t.Fatalf("CreateVault(dst): %v", err)
	}
	defer dstApp.Close()
	res, err := dstApp.ImportFile(ctx, app.ImportFileRequest{FilePath: out})
	if err != nil {
		t.Fatalf("ImportFile(dfpkg): %v", err)
	}
	if len(res.NodeIDs) != 1 || len(res.Drawings) != 1 {
		t.Fatalf("import result = %+v", res)
	}
	imported, err := dstApp.GetNode(ctx, res.RootNodeID)
	if err != nil {
		t.Fatalf("GetNode(imported): %v", err)
	}
	if err := vault.ValidateNodeInvariants(imported); err != nil {
		t.Fatalf("imported KDoc invariants: %v", err)
	}
	if _, ok := vault.ExtractEmbeddedDrawingRefs(imported.Sidecars)["drw_embed_rt#1"]; !ok {
		t.Fatalf("imported KDoc missing embedded drawing sidecars: %+v", imported.Sidecars)
	}
	importedBody, err := dstApp.ReadNodeKDoc(imported)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(imported): %v", err)
	}
	if verdict := findDrawingBlock(t, importedBody); verdict == nil {
		t.Fatalf("imported KDoc missing drawingBlock: %+v", importedBody)
	}
	data, err := dstApp.ActiveVault().GetDrawing(ctx, "drw_embed_rt", 1)
	if err != nil {
		t.Fatalf("GetDrawing(imported): %v", err)
	}
	if !bytes.Equal(data.SVG, []byte(appDrawingSVG)) || !bytes.Equal(data.PNG, png) {
		t.Fatalf("imported embedded drawing snapshot mismatch")
	}
}

func findDrawingBlock(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	content, _ := doc["content"].([]any)
	for _, raw := range content {
		blk, _ := raw.(map[string]any)
		if blk != nil && blk["type"] == "drawingBlock" {
			return blk
		}
	}
	return nil
}
