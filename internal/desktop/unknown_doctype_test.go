package desktop_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

func TestDesktopUnknownDocTypeTreeOpenAndPreservePayloadSidecarsMeta(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &anchorFakeRuntime{}
	state.SetPluginRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()

	payloadRec, err := v.StoreBlobObject(ctx, "map.mindmap.json", "application/x-mindmap+json", []byte(`{"root":"idea"}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(payload): %v", err)
	}
	thumbRec, err := v.StoreBlobObject(ctx, "thumb.png", "image/png", testPNGBytes(t))
	if err != nil {
		t.Fatalf("StoreBlobObject(thumb): %v", err)
	}
	folder, err := state.CreateFolder(ctx, "", "Archive")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	wantPayload := &vault.ObjectRef{
		ObjectID:      payloadRec.SHA256,
		Filename:      "map.mindmap.json",
		MimeType:      "application/x-mindmap+json",
		ByteSize:      payloadRec.ByteSize,
		SchemaVersion: 2,
		Meta:          map[string]any{"engine": "mindmap-v2"},
	}
	wantSidecars := map[string]vault.ObjectRef{
		"thumbnail": {
			ObjectID: thumbRec.SHA256,
			Filename: "thumb.png",
			MimeType: "image/png",
			ByteSize: thumbRec.ByteSize,
			Meta:     map[string]any{"width_px": float64(120)},
		},
	}
	wantMeta := map[string]any{"layout": "radial", "zoom": float64(1.5)}

	created, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocType("mindmap.v2"),
		Title:    "Future Mindmap",
		Tags:     []string{"future"},
		Payload:  wantPayload,
		Sidecars: wantSidecars,
		Meta:     wantMeta,
	})
	if err != nil {
		t.Fatalf("CreateNode(unknown doc_type): %v", err)
	}

	// Safe tree display and HostBridge exposure.
	if _, err := state.OpenTab(ctx, created.ID); err != nil {
		t.Fatalf("OpenTab(unknown doc_type): %v", err)
	}
	bridge := desktop.NewHostBridge(state, "")
	tree, err := bridge.ListTree(ctx)
	if err != nil {
		t.Fatalf("ListTree: %v", err)
	}
	var treeNode *desktop.NodeInfo
	for i := range tree {
		if tree[i].ID == created.ID {
			treeNode = &tree[i]
			break
		}
	}
	if treeNode == nil || treeNode.DocType != "mindmap.v2" || treeNode.ObjectID != payloadRec.SHA256 || !treeNode.ObjectReady {
		t.Fatalf("ListTree missing/corrupt unknown doc_type node: %+v", treeNode)
	}
	if !reflect.DeepEqual(treeNode.Payload, wantPayload) ||
		!reflect.DeepEqual(treeNode.Sidecars, wantSidecars) ||
		!reflect.DeepEqual(treeNode.Meta, wantMeta) {
		t.Fatalf("NodeInfo lost unknown slots:\npayload=%+v\nsidecars=%+v\nmeta=%+v", treeNode.Payload, treeNode.Sidecars, treeNode.Meta)
	}

	// ActiveNodePayload sent to WebView carries open doc_type/payload/sidecars/meta
	// so the frontend falls back to placeholderPlugin.
	active := rt.current
	if active.DocType != "mindmap.v2" || active.ObjectID != payloadRec.SHA256 || !active.ObjectReady ||
		active.ObjectURL != "mygo://asset/"+payloadRec.SHA256 ||
		!reflect.DeepEqual(active.Payload, wantPayload) ||
		!reflect.DeepEqual(active.Sidecars, wantSidecars) ||
		!reflect.DeepEqual(active.Meta, wantMeta) {
		t.Fatalf("ActiveNodePayload for unknown doc_type = %+v", active)
	}

	// Structural edits (rename, move, tags) must preserve unknown payload/sidecars/meta.
	if _, err := state.RenameNode(ctx, created.ID, "Renamed Mindmap"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	if _, err := state.MoveNode(ctx, created.ID, folder.ID); err != nil {
		t.Fatalf("MoveNode: %v", err)
	}
	if _, err := state.SetTags(ctx, created.ID, []string{"future", "kept"}); err != nil {
		t.Fatalf("SetTags: %v", err)
	}
	after, err := v.GetNode(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetNode after structural edits: %v", err)
	}
	if after.Title != "Renamed Mindmap" || after.ParentID == nil || *after.ParentID != folder.ID {
		t.Fatalf("structural edits did not apply: %+v", after)
	}
	if after.DocType != vault.DocType("mindmap.v2") ||
		!reflect.DeepEqual(after.Payload, wantPayload) ||
		!reflect.DeepEqual(after.Sidecars, wantSidecars) ||
		!reflect.DeepEqual(after.Meta, wantMeta) {
		t.Fatalf("structural edits lost unknown doc_type slots:\npayload=%+v\nsidecars=%+v\nmeta=%+v",
			after.Payload, after.Sidecars, after.Meta)
	}
}
