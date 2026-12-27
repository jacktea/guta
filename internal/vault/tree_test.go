package vault_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jacktea/guta/internal/vault"
)

func sampleKDoc(text string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "p1",
				"content": []any{
					map[string]any{"type": "text", "text": text},
				},
			},
		},
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readEnvelopeFile(t *testing.T, root, nodeID string) (map[string]any, []byte) {
	t.Helper()
	path := filepath.Join(root, "nodes", nodeID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read node envelope %s: %v", path, err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("node envelope %s is not valid JSON: %v", path, err)
	}
	return envelope, raw
}

func mustCreateKDoc(t *testing.T, v *vault.Vault, in vault.CreateKDocNodeInput) *vault.Node {
	t.Helper()
	n, err := v.CreateKDocNode(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateKDocNode(%q) failed: %v", in.Title, err)
	}
	return n
}

func TestCreateNodesEnvelopeValidationAndDoubleLayerHashes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault() failed: %v", err)
	}
	defer v.Close()

	// 1. Folder node: no doc_type/payload/sidecars/meta, content_hash empty, stable file name.
	folder, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:  vault.NodeKindFolder,
		Title: "Projects",
		Tags:  []string{"root-tag"},
	})
	if err != nil {
		t.Fatalf("CreateNode(folder) failed: %v", err)
	}
	if folder.Kind != vault.NodeKindFolder {
		t.Fatalf("folder.Kind = %q, want folder", folder.Kind)
	}
	if folder.Rev != 1 {
		t.Fatalf("folder.Rev = %d, want 1", folder.Rev)
	}
	if folder.ContentHash != "" {
		t.Fatalf("folder.ContentHash = %q, want empty", folder.ContentHash)
	}
	if folder.DocType != "" || folder.Payload != nil || len(folder.Sidecars) > 0 || folder.Meta != nil {
		t.Fatalf("folder has unexpected content fields: %+v", folder)
	}
	if !vault.IsValidNodeID(folder.ID) {
		t.Fatalf("folder ID %q is not a valid stable ID", folder.ID)
	}
	envelope, raw := readEnvelopeFile(t, root, folder.ID)
	if got := envelope["kind"]; got != "folder" {
		t.Fatalf("envelope kind = %v, want folder", got)
	}
	for _, forbidden := range []string{"doc_type", "payload", "sidecars", "meta", "kdoc"} {
		if _, exists := envelope[forbidden]; exists {
			t.Fatalf("folder envelope must not contain %q: %+v", forbidden, envelope)
		}
	}
	if got := envelope["content_hash"]; got != "" {
		t.Fatalf("envelope content_hash = %v, want empty", got)
	}
	if got := envelope["title"]; got != "Projects" {
		t.Fatalf("envelope title = %v, want Projects", got)
	}
	if got := envelope["rev"]; got != float64(1) {
		t.Fatalf("envelope rev = %v, want 1", got)
	}
	if got := envelope["parent_id"]; got != nil {
		t.Fatalf("envelope parent_id = %v, want null", got)
	}
	tags, ok := envelope["tags"].([]any)
	if !ok || len(tags) != 1 || tags[0] != "root-tag" {
		t.Fatalf("envelope tags = %#v, want [root-tag]", envelope["tags"])
	}

	rec, found, err := v.SyncState().Get(ctx, folder.ID)
	if err != nil {
		t.Fatalf("SyncState.Get(folder) failed: %v", err)
	}
	if !found {
		t.Fatalf("sync state missing for folder %s", folder.ID)
	}
	if rec.Path != "nodes/"+folder.ID+".json" {
		t.Fatalf("sync path = %q, want nodes/%s.json", rec.Path, folder.ID)
	}
	if rec.FileSHA256 != sha256Hex(raw) {
		t.Fatalf("sync file_sha256 = %q, want sha256(file bytes) %q", rec.FileSHA256, sha256Hex(raw))
	}
	if rec.ContentHash != "" || rec.Rev != 1 || !rec.LocalDirty {
		t.Fatalf("sync record = %+v, want empty content_hash, rev=1, local_dirty=true", rec)
	}

	// 2. Document under folder (folder as parent).
	doc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:     "Design Notes",
		ParentID:  &folder.ID,
		SortOrder: func() *int64 { val := int64(1000); return &val }(),
		Tags:      []string{"architecture", "go"},
		Kdoc:      sampleKDoc("hello"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(document) failed: %v", err)
	}
	if doc.Rev != 1 || doc.Kind != vault.NodeKindDocument || doc.Payload == nil {
		t.Fatalf("document node = %+v, want kind document rev 1 with payload", doc)
	}
	docEnvelope, docRaw := readEnvelopeFile(t, root, doc.ID)
	if _, hasInline := docEnvelope["kdoc"]; hasInline {
		t.Fatalf("document envelope must not contain inline kdoc")
	}
	wantContentHash := "sha256:" + doc.Payload.ObjectID
	if got := docEnvelope["content_hash"]; got != wantContentHash {
		t.Fatalf("document content_hash = %v, want %s", got, wantContentHash)
	}
	if doc.ContentHash != wantContentHash {
		t.Fatalf("doc.ContentHash = %q, want %q", doc.ContentHash, wantContentHash)
	}
	// Verify externalized KDoc bytes match canonical JSON hash.
	_, bodyBytes, err := v.ReadObjectBytes(ctx, doc.Payload.ObjectID)
	if err != nil {
		t.Fatalf("ReadObjectBytes(kdoc): %v", err)
	}
	if sha256Hex(bodyBytes) != doc.Payload.ObjectID {
		t.Fatalf("stored object sha mismatch")
	}
	docRec, found, err := v.SyncState().Get(ctx, doc.ID)
	if err != nil || !found {
		t.Fatalf("SyncState.Get(document) = found %v err %v", found, err)
	}
	if docRec.FileSHA256 != sha256Hex(docRaw) {
		t.Fatalf("document file_sha256 = %q, want %q", docRec.FileSHA256, sha256Hex(docRaw))
	}
	if docRec.ContentHash != wantContentHash {
		t.Fatalf("document sync content_hash = %q, want %q", docRec.ContentHash, wantContentHash)
	}
	if docRec.FileSHA256 == docRec.ContentHash {
		t.Fatalf("file_sha256 must hash the full envelope, not just payload")
	}

	// 3. Document as parent (Page-as-Folder).
	child, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "Child Page",
		ParentID: &doc.ID,
		Kdoc:     sampleKDoc("nested child"),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(child under document) failed: %v", err)
	}
	if child.ParentID == nil || *child.ParentID != doc.ID {
		t.Fatalf("child.ParentID = %v, want %s", child.ParentID, doc.ID)
	}
	if _, err := os.Stat(filepath.Join(root, "nodes", child.ID+".json")); err != nil {
		t.Fatalf("child envelope missing: %v", err)
	}

	// 4. Invalid document is rejected before writing any file or sync record.
	beforeEntries, err := os.ReadDir(filepath.Join(root, "nodes"))
	if err != nil {
		t.Fatalf("read nodes dir: %v", err)
	}
	_, err = v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Broken",
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": 1,
			"type":    "document",
			"content": []any{
				map[string]any{"type": "unknownBlock", "id": "bad"},
			},
		},
	})
	if !errors.Is(err, vault.ErrInvalidDocument) {
		t.Fatalf("invalid document error = %v, want ErrInvalidDocument", err)
	}
	var validationErr *vault.ValidationError
	if !errors.As(err, &validationErr) || len(validationErr.Issues) == 0 {
		t.Fatalf("expected *ValidationError with issues, got %T %v", err, err)
	}
	afterEntries, err := os.ReadDir(filepath.Join(root, "nodes"))
	if err != nil {
		t.Fatalf("read nodes dir after rejection: %v", err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("nodes dir changed after invalid document rejection: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}

	// 5. GetNode round-trips the persisted envelope.
	gotDoc, err := v.GetNode(ctx, doc.ID)
	if err != nil {
		t.Fatalf("GetNode() failed: %v", err)
	}
	if gotDoc.ID != doc.ID || gotDoc.Title != "Design Notes" || gotDoc.ContentHash != wantContentHash {
		t.Fatalf("GetNode() = %+v, want persisted document", gotDoc)
	}
}

func assertSyncMatchesDisk(t *testing.T, v *vault.Vault, nodeID string) (vault.Node, vault.SyncRecord, map[string]any, []byte) {
	t.Helper()
	node, err := v.GetNode(context.Background(), nodeID)
	if err != nil {
		t.Fatalf("GetNode(%s) failed: %v", nodeID, err)
	}
	envelope, raw := readEnvelopeFile(t, v.Root(), nodeID)
	rec, found, err := v.SyncState().Get(context.Background(), nodeID)
	if err != nil || !found {
		t.Fatalf("SyncState.Get(%s) found=%v err=%v", nodeID, found, err)
	}
	if rec.FileSHA256 != sha256Hex(raw) {
		t.Fatalf("sync file_sha256 = %q, want sha256(file) %q", rec.FileSHA256, sha256Hex(raw))
	}
	if rec.ContentHash != node.ContentHash {
		t.Fatalf("sync content_hash = %q, want %q", rec.ContentHash, node.ContentHash)
	}
	if rec.Rev != node.Rev {
		t.Fatalf("sync rev = %d, want %d", rec.Rev, node.Rev)
	}
	if rec.Path != "nodes/"+nodeID+".json" {
		t.Fatalf("sync path = %q, want nodes/%s.json", rec.Path, nodeID)
	}
	return *node, rec, envelope, raw
}

func TestMetadataOperationsPreserveFilenameAndUpdateHashes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault() failed: %v", err)
	}
	defer v.Close()

	folderA, err := v.CreateNode(ctx, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Folder A"})
	if err != nil {
		t.Fatalf("create folder A: %v", err)
	}
	folderB, err := v.CreateNode(ctx, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Folder B"})
	if err != nil {
		t.Fatalf("create folder B: %v", err)
	}
	doc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "Doc One",
		ParentID: &folderA.ID,
		Tags:     []string{"one"},
		Kdoc:     sampleKDoc("original"),
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	originalPath := filepath.Join(root, "nodes", doc.ID+".json")
	originalContentHash := doc.ContentHash

	entriesBefore, err := os.ReadDir(filepath.Join(root, "nodes"))
	if err != nil {
		t.Fatalf("read nodes: %v", err)
	}

	// Rename: metadata-only, rev++, content_hash stable, file_sha256 changes, filename stable.
	renamed, err := v.RenameNode(ctx, doc.ID, "Doc Renamed")
	if err != nil {
		t.Fatalf("RenameNode() failed: %v", err)
	}
	if renamed.ID != doc.ID || renamed.Title != "Doc Renamed" {
		t.Fatalf("renamed node = %+v", renamed)
	}
	if renamed.Rev != 2 {
		t.Fatalf("renamed rev = %d, want 2", renamed.Rev)
	}
	if renamed.ContentHash != originalContentHash {
		t.Fatalf("rename changed content_hash: %q -> %q", originalContentHash, renamed.ContentHash)
	}
	if _, err := os.Stat(originalPath); err != nil {
		t.Fatalf("filename changed after rename: %v", err)
	}
	_, recAfterRename, envelopeAfterRename, _ := assertSyncMatchesDisk(t, v, doc.ID)
	if recAfterRename.FileSHA256 == doc.ContentHash {
		t.Fatalf("file_sha256 unexpectedly equal to content_hash")
	}
	if envelopeAfterRename["title"] != "Doc Renamed" {
		t.Fatalf("disk title = %v, want Doc Renamed", envelopeAfterRename["title"])
	}

	// Sort order update: metadata-only.
	sorted, err := v.SetSortOrder(ctx, doc.ID, 250)
	if err != nil {
		t.Fatalf("SetSortOrder() failed: %v", err)
	}
	if sorted.Rev != 3 || sorted.SortOrder != 250 {
		t.Fatalf("sorted node = %+v, want rev 3 sort 250", sorted)
	}
	if sorted.ContentHash != originalContentHash {
		t.Fatalf("sort changed content_hash")
	}
	_, recAfterSort, _, _ := assertSyncMatchesDisk(t, v, doc.ID)
	if recAfterSort.FileSHA256 == recAfterRename.FileSHA256 {
		t.Fatalf("file_sha256 did not change after sort update")
	}

	// Move to another folder: metadata-only, filename/ID stable.
	moved, err := v.MoveNode(ctx, doc.ID, &folderB.ID)
	if err != nil {
		t.Fatalf("MoveNode() failed: %v", err)
	}
	if moved.Rev != 4 || moved.ParentID == nil || *moved.ParentID != folderB.ID {
		t.Fatalf("moved node = %+v, want rev 4 parent %s", moved, folderB.ID)
	}
	if moved.ContentHash != originalContentHash {
		t.Fatalf("move changed content_hash")
	}
	if _, err := os.Stat(originalPath); err != nil {
		t.Fatalf("filename changed after move: %v", err)
	}
	_, recAfterMove, envelopeAfterMove, _ := assertSyncMatchesDisk(t, v, doc.ID)
	if recAfterMove.FileSHA256 == recAfterSort.FileSHA256 {
		t.Fatalf("file_sha256 did not change after move")
	}
	if envelopeAfterMove["parent_id"] != folderB.ID {
		t.Fatalf("disk parent_id = %v, want %s", envelopeAfterMove["parent_id"], folderB.ID)
	}

	entriesAfter, err := os.ReadDir(filepath.Join(root, "nodes"))
	if err != nil {
		t.Fatalf("read nodes after: %v", err)
	}
	if len(entriesAfter) != len(entriesBefore) {
		t.Fatalf("metadata ops changed nodes file count: before=%d after=%d", len(entriesBefore), len(entriesAfter))
	}

	// Move document under a container document (Page-as-Folder).
	container, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "Container Doc",
		ParentID: &folderB.ID,
		Kdoc:     sampleKDoc("container body"),
	})
	if err != nil {
		t.Fatalf("create container document: %v", err)
	}
	movedUnderDoc, err := v.MoveNode(ctx, doc.ID, &container.ID)
	if err != nil {
		t.Fatalf("MoveNode under document failed: %v", err)
	}
	if movedUnderDoc.ParentID == nil || *movedUnderDoc.ParentID != container.ID {
		t.Fatalf("movedUnderDoc.ParentID = %v, want %s", movedUnderDoc.ParentID, container.ID)
	}

	// Content update: content_hash and file_sha256 both change, rev increments.
	updated, err := v.UpdateDocument(ctx, doc.ID, sampleKDoc("updated body"))
	if err != nil {
		t.Fatalf("UpdateDocument() failed: %v", err)
	}
	if updated.Rev != movedUnderDoc.Rev+1 {
		t.Fatalf("updated rev = %d, want %d", updated.Rev, movedUnderDoc.Rev+1)
	}
	if updated.ContentHash == originalContentHash {
		t.Fatalf("UpdateDocument did not change content_hash")
	}
	_, recAfterUpdate, _, _ := assertSyncMatchesDisk(t, v, doc.ID)
	if recAfterUpdate.FileSHA256 == recAfterMove.FileSHA256 {
		t.Fatalf("UpdateDocument did not change file_sha256")
	}
	if recAfterUpdate.ContentHash != updated.ContentHash {
		t.Fatalf("sync content_hash = %q, want %q", recAfterUpdate.ContentHash, updated.ContentHash)
	}
	_, kdocAfterUpdate, err := v.ReadKDocBody(ctx, doc.ID)
	if err != nil {
		t.Fatalf("ReadKDocBody: %v", err)
	}
	paragraph := kdocAfterUpdate["content"].([]any)[0].(map[string]any)
	text := paragraph["content"].([]any)[0].(map[string]any)["text"]
	if text != "updated body" {
		t.Fatalf("stored kdoc text = %v, want updated body", text)
	}

	// Invalid content update is rejected and leaves disk unchanged.
	_, rawBeforeInvalid := readEnvelopeFile(t, root, doc.ID)
	_, err = v.UpdateDocument(ctx, doc.ID, map[string]any{
		"schema": "kdoc", "version": 1, "type": "document", "content": "not-an-array",
	})
	if !errors.Is(err, vault.ErrInvalidDocument) {
		t.Fatalf("invalid UpdateDocument error = %v, want ErrInvalidDocument", err)
	}
	_, rawAfterInvalid := readEnvelopeFile(t, root, doc.ID)
	if string(rawBeforeInvalid) != string(rawAfterInvalid) {
		t.Fatalf("invalid update modified node file")
	}
	unchanged, err := v.GetNode(ctx, doc.ID)
	if err != nil || unchanged.Rev != updated.Rev || unchanged.ContentHash != updated.ContentHash {
		t.Fatalf("node changed after rejected update: %+v err=%v", unchanged, err)
	}

	// Updating a folder as document is rejected.
	if _, err := v.UpdateDocument(ctx, folderA.ID, sampleKDoc("nope")); !errors.Is(err, vault.ErrNotDocument) {
		t.Fatalf("UpdateDocument(folder) error = %v, want ErrNotDocument", err)
	}
}

func TestMoveAndCreateRejectInvalidHierarchy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault() failed: %v", err)
	}
	defer v.Close()

	rootFolder, err := v.CreateNode(ctx, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Root"})
	if err != nil {
		t.Fatalf("create root folder: %v", err)
	}
	childFolder, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindFolder, Title: "Child", ParentID: &rootFolder.ID,
	})
	if err != nil {
		t.Fatalf("create child folder: %v", err)
	}
	doc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Doc", ParentID: &childFolder.ID, Kdoc: sampleKDoc("x"),
	})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// Self move and descendant move create cycles.
	if _, err := v.MoveNode(ctx, rootFolder.ID, &rootFolder.ID); !errors.Is(err, vault.ErrCycle) {
		t.Fatalf("self move error = %v, want ErrCycle", err)
	}
	if _, err := v.MoveNode(ctx, rootFolder.ID, &doc.ID); !errors.Is(err, vault.ErrCycle) {
		t.Fatalf("descendant move error = %v, want ErrCycle", err)
	}
	if _, err := v.MoveNode(ctx, rootFolder.ID, &childFolder.ID); !errors.Is(err, vault.ErrCycle) {
		t.Fatalf("child move error = %v, want ErrCycle", err)
	}

	// Unknown parent.
	missing := "01MISSINGNODE0000000000000"
	if _, err := v.MoveNode(ctx, doc.ID, &missing); !errors.Is(err, vault.ErrParentNotFound) {
		t.Fatalf("move to missing parent error = %v, want ErrParentNotFound", err)
	}
	if _, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindFolder, Title: "Orphan", ParentID: &missing,
	}); !errors.Is(err, vault.ErrParentNotFound) {
		t.Fatalf("create under missing parent error = %v, want ErrParentNotFound", err)
	}

	// Basic validation errors.
	if _, err := v.CreateNode(ctx, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "   "}); !errors.Is(err, vault.ErrInvalidTitle) {
		t.Fatalf("empty title error = %v, want ErrInvalidTitle", err)
	}
	if _, err := v.CreateNode(ctx, vault.CreateNodeInput{Kind: "page", Title: "x"}); !errors.Is(err, vault.ErrInvalidKind) {
		t.Fatalf("invalid kind error = %v, want ErrInvalidKind", err)
	}
	if _, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindFolder, Title: "Bad Folder", DocType: vault.DocTypeKDoc,
	}); !errors.Is(err, vault.ErrFolderHasContent) {
		t.Fatalf("folder with doc_type error = %v, want ErrFolderHasContent", err)
	}
	if _, err := v.GetNode(ctx, "../escape"); !errors.Is(err, vault.ErrInvalidID) {
		t.Fatalf("invalid id error = %v, want ErrInvalidID", err)
	}
	if _, err := v.GetNode(ctx, missing); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("missing node error = %v, want ErrNotFound", err)
	}

	// Deleted parents reject creation and moves; deleted nodes reject mutations.
	if _, err := v.DeleteNode(ctx, childFolder.ID); err != nil {
		t.Fatalf("DeleteNode(childFolder) failed: %v", err)
	}
	if _, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindFolder, Title: "Under Trash", ParentID: &childFolder.ID,
	}); !errors.Is(err, vault.ErrParentDeleted) {
		t.Fatalf("create under deleted parent error = %v, want ErrParentDeleted", err)
	}
	if _, err := v.MoveNode(ctx, rootFolder.ID, &childFolder.ID); !errors.Is(err, vault.ErrParentDeleted) {
		t.Fatalf("move under deleted parent error = %v, want ErrParentDeleted", err)
	}
	if _, err := v.RenameNode(ctx, doc.ID, "Nope"); !errors.Is(err, vault.ErrNodeDeleted) {
		t.Fatalf("rename deleted node error = %v, want ErrNodeDeleted", err)
	}
	if _, err := v.SetSortOrder(ctx, doc.ID, 1); !errors.Is(err, vault.ErrNodeDeleted) {
		t.Fatalf("sort deleted node error = %v, want ErrNodeDeleted", err)
	}
	if _, err := v.UpdateDocument(ctx, doc.ID, sampleKDoc("nope")); !errors.Is(err, vault.ErrNodeDeleted) {
		t.Fatalf("update deleted node error = %v, want ErrNodeDeleted", err)
	}
	if _, err := v.MoveNode(ctx, doc.ID, nil); !errors.Is(err, vault.ErrNodeDeleted) {
		t.Fatalf("move deleted node error = %v, want ErrNodeDeleted", err)
	}
}
