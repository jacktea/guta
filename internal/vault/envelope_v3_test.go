package vault_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

func testSHA(ch byte) string {
	return strings.Repeat(string(ch), 64)
}

func TestCreateAndRoundTripEnvelopeV3DocumentTypes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-v3")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	// 1. KDoc document externalizes canonical JSON into objects/ with schema_version=1.
	drwSchema := testSHA('1')
	drwSVG := testSHA('2')
	drwPNG := testSHA('3')
	kdocNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Arch Spec",
		Tags:  []string{"arch"},
		Kdoc:  sampleKDoc("hello kdoc"),
		Sidecars: map[string]vault.ObjectRef{
			vault.EmbeddedDrawingSidecarKey("drw_01", 2, "schema"): {
				ObjectID: strings.ToUpper(drwSchema),
				MimeType: "application/json",
				ByteSize: 842,
				Meta:     map[string]any{"title": "Sync FSM", "width_px": 1200, "height_px": 720},
			},
			vault.EmbeddedDrawingSidecarKey("drw_01", 2, "svg"): {
				ObjectID: drwSVG,
				MimeType: "image/svg+xml",
				ByteSize: 2104,
			},
			vault.EmbeddedDrawingSidecarKey("drw_01", 2, "png"): {
				ObjectID: drwPNG,
				MimeType: "image/png",
				ByteSize: 4096,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode: %v", err)
	}
	if kdocNode.DocType != vault.DocTypeKDoc {
		t.Fatalf("kdocNode.DocType = %q, want %q", kdocNode.DocType, vault.DocTypeKDoc)
	}
	if kdocNode.Payload == nil || kdocNode.Payload.SchemaVersion != 1 || kdocNode.Payload.MimeType != vault.KDocMimeType {
		t.Fatalf("kdocNode.Payload = %+v", kdocNode.Payload)
	}
	if kdocNode.ContentHash != "sha256:"+kdocNode.Payload.ObjectID {
		t.Fatalf("kdocNode.ContentHash = %q, want sha256:%s", kdocNode.ContentHash, kdocNode.Payload.ObjectID)
	}
	kdocEnv, _ := readEnvelopeFile(t, root, kdocNode.ID)
	if kdocEnv["doc_type"] != "kdoc" {
		t.Fatalf("kdoc envelope doc_type = %#v, want kdoc", kdocEnv["doc_type"])
	}
	if _, hasInline := kdocEnv["kdoc"]; hasInline {
		t.Fatalf("v3 envelope must not contain inline kdoc field")
	}
	for _, legacyKey := range []string{"blob", "preview_svg_asset_id", "preview_png_asset_id", "width_px", "height_px", "annotations_asset_id", "embedded_drawings"} {
		if _, exists := kdocEnv[legacyKey]; exists {
			t.Fatalf("v3 envelope must not contain legacy field %q", legacyKey)
		}
	}
	schemaKey := vault.EmbeddedDrawingSidecarKey("drw_01", 2, "schema")
	if got := kdocNode.Sidecars[schemaKey].ObjectID; got != drwSchema {
		t.Fatalf("sidecar schema object_id = %q, want normalized lowercase %q", got, drwSchema)
	}

	// Verify canonical KDoc serialization produces identical object_id and content_hash.
	docA := map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "same"}}},
		},
	}
	docB := map[string]any{
		"content": []any{
			map[string]any{"content": []any{map[string]any{"text": "same", "type": "text"}}, "id": "p1", "type": "paragraph"},
		},
		"type":    "document",
		"version": float64(1),
		"schema":  "kdoc",
	}
	refA, err := v.StoreKDocPayload(ctx, docA)
	if err != nil {
		t.Fatalf("StoreKDocPayload(docA): %v", err)
	}
	refB, err := v.StoreKDocPayload(ctx, docB)
	if err != nil {
		t.Fatalf("StoreKDocPayload(docB): %v", err)
	}
	if refA.ObjectID != refB.ObjectID {
		t.Fatalf("canonical KDoc object_id mismatch: %s vs %s", refA.ObjectID, refB.ObjectID)
	}
	rec, err := v.GetObjectRecord(ctx, refA.ObjectID)
	if err != nil {
		t.Fatalf("GetObjectRecord(kdoc payload): %v", err)
	}
	if rec.RelPath != "objects/"+refA.ObjectID[:2]+"/"+refA.ObjectID+".json" {
		t.Fatalf("kdoc object RelPath = %q", rec.RelPath)
	}

	// 2. Native Markdown document stores payload + content_hash="sha256:"+payload.object_id.
	mdSHA := testSHA('4')
	mdNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeMarkdown,
		Title:   "Notes",
		Payload: &vault.ObjectRef{
			ObjectID: strings.ToUpper(mdSHA),
			Filename: "notes.md",
			MimeType: "text/markdown",
			ByteSize: 128,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(markdown): %v", err)
	}
	if mdNode.Payload == nil || mdNode.Payload.ObjectID != mdSHA {
		t.Fatalf("mdNode.Payload = %+v, want object_id=%s", mdNode.Payload, mdSHA)
	}
	if mdNode.ContentHash != "sha256:"+mdSHA {
		t.Fatalf("mdNode.ContentHash = %q, want sha256:%s", mdNode.ContentHash, mdSHA)
	}
	mdPath := filepath.Join(root, vault.NodesDirName, mdNode.ID+".json")
	mdRaw, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("expected markdown envelope at %s: %v", mdPath, err)
	}
	var mdEnv map[string]any
	if err := json.Unmarshal(mdRaw, &mdEnv); err != nil {
		t.Fatalf("unmarshal markdown envelope: %v", err)
	}
	if mdEnv["doc_type"] != "markdown" || mdEnv["content_hash"] != "sha256:"+mdSHA {
		t.Fatalf("markdown envelope fields mismatch: %+v", mdEnv)
	}

	// 3. Drawing document stores previews in sidecars and dimensions in meta.
	drawingSHA := testSHA('5')
	prevSVG := testSHA('6')
	prevPNG := testSHA('7')
	drawingNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeDrawing,
		Title:   "Diagram",
		Payload: &vault.ObjectRef{
			ObjectID: drawingSHA,
			Filename: "architecture.drawing.json",
			MimeType: "application/vnd.drawing-board.view+json",
			ByteSize: 34800,
		},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarPreviewSVG: {ObjectID: prevSVG, MimeType: "image/svg+xml", ByteSize: 100},
			vault.SidecarPreviewPNG: {ObjectID: prevPNG, MimeType: "image/png", ByteSize: 200},
		},
		Meta: map[string]any{"width_px": 1200, "height_px": 720},
	})
	if err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}
	gotDrawing, err := v.GetNode(ctx, drawingNode.ID)
	if err != nil {
		t.Fatalf("GetNode(drawing): %v", err)
	}
	if gotDrawing.SidecarObjectID(vault.SidecarPreviewSVG) != prevSVG ||
		gotDrawing.SidecarObjectID(vault.SidecarPreviewPNG) != prevPNG ||
		vault.MetaInt(gotDrawing.Meta, "width_px") != 1200 ||
		vault.MetaInt(gotDrawing.Meta, "height_px") != 720 {
		t.Fatalf("round-tripped drawing = %+v", gotDrawing)
	}
	if err := vault.ValidateNodeInvariants(gotDrawing); err != nil {
		t.Fatalf("ValidateNodeInvariants(drawing): %v", err)
	}

	// 4. File document (PDF) stores annotations sidecar in sidecars["annotations"].
	pdfSHA := testSHA('8')
	annSHA := testSHA('9')
	fileNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Design Paper",
		Payload: &vault.ObjectRef{
			ObjectID: pdfSHA,
			Filename: "design-paper.pdf",
			MimeType: "application/pdf",
			ByteSize: 18432000,
		},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annSHA, MimeType: "application/json", ByteSize: 512},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	gotFile, err := v.GetNode(ctx, fileNode.ID)
	if err != nil {
		t.Fatalf("GetNode(file): %v", err)
	}
	if gotFile.SidecarObjectID(vault.SidecarAnnotations) != annSHA || gotFile.ContentHash != "sha256:"+pdfSHA {
		t.Fatalf("round-tripped file = %+v", gotFile)
	}

	// Reopening the vault must rebuild index including all v3 document types.
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	listed, err := reopened.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	if len(listed) != 4 {
		t.Fatalf("ListNodes after reopen = %d, want 4", len(listed))
	}
	if _, err := reopened.UpdateDocument(ctx, mdNode.ID, sampleKDoc("nope")); !errors.Is(err, vault.ErrInvalidDocType) {
		t.Fatalf("UpdateDocument(markdown) err = %v, want ErrInvalidDocType", err)
	}
	if _, err := reopened.UpdateDocumentIfRev(ctx, fileNode.ID, fileNode.Rev, sampleKDoc("nope")); !errors.Is(err, vault.ErrInvalidDocType) {
		t.Fatalf("UpdateDocumentIfRev(file) err = %v, want ErrInvalidDocType", err)
	}
}

func TestUnknownDocTypeRoundTripAndStructuralEditsAreLossless(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-unknown")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	folder := mustCreate(t, v, vault.CreateNodeInput{Kind: vault.NodeKindFolder, Title: "Target"})
	payloadSHA := testSHA('f')
	sidecarSHA := testSHA('e')
	customPayload := &vault.ObjectRef{
		ObjectID:      payloadSHA,
		Filename:      "deck.slides.json",
		MimeType:      "application/vnd.example.slides+json",
		ByteSize:      2048,
		SchemaVersion: 2,
		Meta:          map[string]any{"aspect": "16:9"},
	}
	customSidecars := map[string]vault.ObjectRef{
		"thumbnail": {
			ObjectID: sidecarSHA,
			MimeType: "image/webp",
			ByteSize: 512,
			Meta:     map[string]any{"quality": float64(80)},
		},
	}
	customMeta := map[string]any{
		"theme":  "midnight",
		"slides": float64(12),
		"nested": map[string]any{"author": "alice"},
	}

	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocType("custom.slides"),
		Title:    "Quarterly Deck",
		Tags:     []string{"deck", "q4"},
		Payload:  customPayload,
		Sidecars: customSidecars,
		Meta:     customMeta,
	})
	if err != nil {
		t.Fatalf("CreateNode(unknown doc_type): %v", err)
	}
	if node.ContentHash != "sha256:"+payloadSHA {
		t.Fatalf("content_hash = %q, want sha256:%s", node.ContentHash, payloadSHA)
	}

	// Structural updates must preserve payload, sidecars, and meta losslessly.
	if _, err := v.RenameNode(ctx, node.ID, "Q4 Deck Renamed"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	if _, err := v.SetSortOrder(ctx, node.ID, 42); err != nil {
		t.Fatalf("SetSortOrder: %v", err)
	}
	if _, err := v.MoveNode(ctx, node.ID, &folder.ID); err != nil {
		t.Fatalf("MoveNode: %v", err)
	}
	if _, err := v.SetTags(ctx, node.ID, []string{"deck", "updated"}); err != nil {
		t.Fatalf("SetTags: %v", err)
	}

	got, err := v.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if got.DocType != "custom.slides" || got.Title != "Q4 Deck Renamed" || got.SortOrder != 42 ||
		got.ParentID == nil || *got.ParentID != folder.ID || !slices.Equal(got.Tags, []string{"deck", "updated"}) {
		t.Fatalf("structural fields mismatch: %+v", got)
	}
	if got.Payload == nil || got.Payload.ObjectID != payloadSHA || got.Payload.SchemaVersion != 2 || got.Payload.Meta["aspect"] != "16:9" {
		t.Fatalf("payload lost or mutated: %+v", got.Payload)
	}
	if got.SidecarObjectID("thumbnail") != sidecarSHA || got.Sidecars["thumbnail"].MimeType != "image/webp" {
		t.Fatalf("sidecars lost or mutated: %+v", got.Sidecars)
	}
	if got.Meta["theme"] != "midnight" || vault.MetaInt(got.Meta, "slides") != 12 {
		t.Fatalf("meta lost or mutated: %+v", got.Meta)
	}
	wantRefs := []string{sidecarSHA, payloadSHA}
	if refs := got.ReferencedObjectIDs(); !slices.Equal(refs, wantRefs) {
		t.Fatalf("ReferencedObjectIDs = %v, want %v", refs, wantRefs)
	}

	// Verify index picked up title/tags/doc_type/mime_type/byte_size.
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "Renamed", Tags: []string{"updated"}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.DocType == "custom.slides" && hit.MimeType == "application/vnd.example.slides+json" && hit.ByteSize == 2048 {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown doc_type node not indexed as expected: %+v", resp.Results)
	}
}

func TestEnvelopeV3ValidationRejectsInvalidPayloads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v := newTestVault(t)

	validSHA := testSHA('a')
	validPayload := &vault.ObjectRef{ObjectID: validSHA, Filename: "a.pdf", MimeType: "application/pdf", ByteSize: 10}

	cases := []struct {
		name    string
		in      vault.CreateNodeInput
		wantErr error
	}{
		{
			name: "invalid doc_type with slash",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocType("../evil"),
				Title:   "Bad",
				Payload: validPayload,
			},
			wantErr: vault.ErrInvalidDocType,
		},
		{
			name: "folder with doc_type",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindFolder,
				DocType: vault.DocTypeMarkdown,
				Title:   "Folder",
			},
			wantErr: vault.ErrFolderHasContent,
		},
		{
			name: "folder with payload",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindFolder,
				Title:   "Folder",
				Payload: validPayload,
			},
			wantErr: vault.ErrFolderHasContent,
		},
		{
			name: "folder with sidecars",
			in: vault.CreateNodeInput{
				Kind:     vault.NodeKindFolder,
				Title:    "Folder",
				Sidecars: map[string]vault.ObjectRef{"ann": *validPayload},
			},
			wantErr: vault.ErrFolderHasContent,
		},
		{
			name: "folder with meta",
			in: vault.CreateNodeInput{
				Kind:  vault.NodeKindFolder,
				Title: "Folder",
				Meta:  map[string]any{"k": "v"},
			},
			wantErr: vault.ErrFolderHasContent,
		},
		{
			name: "markdown missing payload",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeMarkdown,
				Title:   "No Payload",
			},
			wantErr: vault.ErrInvalidObject,
		},
		{
			name: "unknown doc_type missing payload",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocType("custom.notes"),
				Title:   "No Payload",
			},
			wantErr: vault.ErrInvalidObject,
		},
		{
			name: "malformed payload object_id",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Bad Object",
				Payload: &vault.ObjectRef{ObjectID: "not-a-sha", Filename: "x.pdf", MimeType: "application/pdf", ByteSize: 10},
			},
			wantErr: vault.ErrInvalidObject,
		},
		{
			name: "negative payload byte_size",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Neg Size",
				Payload: &vault.ObjectRef{ObjectID: validSHA, Filename: "x.pdf", MimeType: "application/pdf", ByteSize: -1},
			},
			wantErr: vault.ErrInvalidObject,
		},
		{
			name: "negative payload schema_version",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Neg Schema",
				Payload: &vault.ObjectRef{ObjectID: validSHA, Filename: "x.pdf", MimeType: "application/pdf", ByteSize: 10, SchemaVersion: -1},
			},
			wantErr: vault.ErrInvalidObject,
		},
		{
			name: "blank sidecar key",
			in: vault.CreateNodeInput{
				Kind:     vault.NodeKindDocument,
				DocType:  vault.DocTypeFile,
				Title:    "Bad Sidecar Key",
				Payload:  validPayload,
				Sidecars: map[string]vault.ObjectRef{"   ": *validPayload},
			},
			wantErr: vault.ErrInvalidObject,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := v.CreateNode(ctx, tc.in); !errors.Is(err, tc.wantErr) {
				t.Fatalf("CreateNode(%s) err = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}
}

func TestNodeReferencedObjectIDsAggregatesAllSourcesSortedAndDeduped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	for _, tc := range []struct {
		name   string
		cipher vault.BlobCipher
	}{
		{name: "noop", cipher: vault.NoopCipher{}},
		{name: "encrypted", cipher: reverseCipher{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "vault-refs-"+tc.name)
			v, err := vault.CreateVault(ctx, root, vault.WithCipher(tc.cipher))
			if err != nil {
				t.Fatalf("CreateVault: %v", err)
			}
			defer func() { _ = v.Close() }()

			// 1. KDoc with inline image + multiple embedded drawing sidecars (dup + uppercase).
			imgID := testSHA('b')
			drwSchema1 := testSHA('1')
			drwSVG1 := testSHA('2')
			drwPNG1 := testSHA('3')
			drwSVG2 := testSHA('4')
			kdocNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
				Title: "KDoc Refs",
				Kdoc:  imageKDoc(strings.ToUpper(imgID)),
				Sidecars: map[string]vault.ObjectRef{
					vault.EmbeddedDrawingSidecarKey("drw", 1, "schema"): {ObjectID: drwSchema1, MimeType: "application/json"},
					vault.EmbeddedDrawingSidecarKey("drw", 1, "svg"):    {ObjectID: drwSVG1, MimeType: "image/svg+xml"},
					vault.EmbeddedDrawingSidecarKey("drw", 1, "png"):    {ObjectID: drwPNG1, MimeType: "image/png"},
					vault.EmbeddedDrawingSidecarKey("drw", 2, "schema"): {ObjectID: drwSchema1, MimeType: "application/json"}, // dup
					vault.EmbeddedDrawingSidecarKey("drw", 2, "svg"):    {ObjectID: strings.ToUpper(drwSVG2), MimeType: "image/svg+xml"},
				},
			})
			if err != nil {
				t.Fatalf("CreateKDocNode: %v", err)
			}
			wantKDoc := []string{kdocNode.Payload.ObjectID, drwSchema1, drwSVG1, drwPNG1, drwSVG2, imgID}
			slices.Sort(wantKDoc)
			if got := kdocNode.ReferencedObjectIDs(); !slices.Equal(got, wantKDoc) {
				t.Fatalf("kdoc ReferencedObjectIDs = %v, want %v", got, wantKDoc)
			}

			// 2. Drawing node with payload + preview sidecars.
			dPayload := testSHA('7')
			dSVG := testSHA('5')
			dPNG := testSHA('6')
			drawingNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeDrawing,
				Title:   "Drawing Refs",
				Payload: &vault.ObjectRef{
					ObjectID: dPayload, Filename: "d.drawing.json", MimeType: "application/json", ByteSize: 10,
				},
				Sidecars: map[string]vault.ObjectRef{
					vault.SidecarPreviewSVG: {ObjectID: dSVG, MimeType: "image/svg+xml"},
					vault.SidecarPreviewPNG: {ObjectID: dPNG, MimeType: "image/png"},
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(drawing): %v", err)
			}
			wantDrawing := []string{dSVG, dPNG, dPayload}
			if got := drawingNode.ReferencedObjectIDs(); !slices.Equal(got, wantDrawing) {
				t.Fatalf("drawing ReferencedObjectIDs = %v, want %v", got, wantDrawing)
			}

			// 3. File node with payload + annotations sidecar.
			fPayload := testSHA('9')
			fAnn := testSHA('8')
			fileNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "File Refs",
				Payload: &vault.ObjectRef{
					ObjectID: fPayload, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: 100,
				},
				Sidecars: map[string]vault.ObjectRef{
					vault.SidecarAnnotations: {ObjectID: fAnn, MimeType: "application/json"},
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(file): %v", err)
			}
			wantFile := []string{fAnn, fPayload}
			if got := fileNode.ReferencedObjectIDs(); !slices.Equal(got, wantFile) {
				t.Fatalf("file ReferencedObjectIDs = %v, want %v", got, wantFile)
			}

			// 4. Native Markdown node whose payload references kdoc://asset/ and mygo://asset/.
			refA := testSHA('c')
			refB := testSHA('a')
			tooLong := testSHA('d') + "f"
			fakeScheme := testSHA('e')
			mdBody := strings.Join([]string{
				"![img1](kdoc://asset/" + refA + ")",
				"![img2](mygo://asset/" + strings.ToUpper(refB) + ")",
				"dup: kdoc://asset/" + refA,
				"bad-len: kdoc://asset/" + tooLong,
				"bad-scheme: xkdoc://asset/" + fakeScheme,
				"bad-scheme2: my-mygo://asset/" + fakeScheme,
			}, "\n")
			mdRec, err := v.StoreImportedObject(ctx, "notes.md", "text/markdown", []byte(mdBody))
			if err != nil {
				t.Fatalf("StoreImportedObject(md): %v", err)
			}
			mdNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeMarkdown,
				Title:   "MD Refs",
				Payload: &vault.ObjectRef{
					ObjectID: mdRec.SHA256, Filename: "notes.md", MimeType: "text/markdown", ByteSize: mdRec.ByteSize,
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(md): %v", err)
			}
			wantMD := []string{mdRec.SHA256, refB, refA}
			slices.Sort(wantMD)
			if got := mdNode.ReferencedObjectIDs(); !slices.Equal(got, wantMD) {
				t.Fatalf("markdown CreateNode ReferencedObjectIDs = %v, want %v", got, wantMD)
			}

			reloaded, err := v.GetNode(ctx, mdNode.ID)
			if err != nil {
				t.Fatalf("GetNode(md): %v", err)
			}
			if got := reloaded.ReferencedObjectIDs(); !slices.Equal(got, wantMD) {
				t.Fatalf("markdown GetNode ReferencedObjectIDs = %v, want %v", got, wantMD)
			}

			rawJSON, err := vault.CanonicalEnvelopeJSON(mdNode)
			if err != nil {
				t.Fatalf("CanonicalEnvelopeJSON: %v", err)
			}
			var external vault.Node
			if err := json.Unmarshal(rawJSON, &external); err != nil {
				t.Fatalf("Unmarshal external node: %v", err)
			}
			if got := v.NodeReferencedObjectIDs(&external); !slices.Equal(got, wantMD) {
				t.Fatalf("NodeReferencedObjectIDs(external) = %v, want %v", got, wantMD)
			}
		})
	}
}

func TestWatcherObservesNodesDirForUpdatesAndDeletes(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-watcher")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	changes := make(chan vault.ExternalChange, 8)
	warnings := make(chan vault.ExternalWarning, 8)
	w, err := v.StartWatcher(ctx,
		vault.WithWatcherDebounce(20*time.Millisecond),
		vault.WithWatcherOnChange(func(c vault.ExternalChange) { changes <- c }),
		vault.WithWatcherOnWarning(func(warn vault.ExternalWarning) { warnings <- warn }),
	)
	if err != nil {
		t.Fatalf("StartWatcher: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Drop a valid external unknown doc_type node into nodes/<id>.json.
	extID := "01EXTWATCHERNODE0000000001"
	payloadSHA := testSHA('4')
	extNode := vault.Node{
		ID:          extID,
		Kind:        vault.NodeKindDocument,
		DocType:     "custom.card",
		Title:       "External Card",
		Tags:        []string{"ext"},
		Rev:         1,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
		ContentHash: vault.ObjectContentHash(payloadSHA),
		Payload:     &vault.ObjectRef{ObjectID: payloadSHA, Filename: "card.json", MimeType: "application/json", ByteSize: 42},
		Meta:        map[string]any{"color": "blue"},
	}
	raw, err := vault.CanonicalEnvelopeJSON(&extNode)
	if err != nil {
		t.Fatalf("CanonicalEnvelopeJSON: %v", err)
	}
	nodePath := filepath.Join(v.NodesDir(), extID+vault.NodeFileSuffix)
	if err := os.WriteFile(nodePath, raw, 0o644); err != nil {
		t.Fatalf("write external node: %v", err)
	}
	select {
	case ch := <-changes:
		if ch.Kind != vault.ExternalChangeUpdate || ch.NodeID != extID {
			t.Fatalf("unexpected change event: %+v", ch)
		}
		if ch.Node == nil || ch.Node.DocType != "custom.card" || ch.Node.Meta["color"] != "blue" {
			t.Fatalf("watcher lost unknown doc_type fields: %+v", ch.Node)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("watcher did not emit update for nodes/%s.json", extID)
	}

	// Remove the file externally and confirm delete event.
	if err := os.Remove(nodePath); err != nil {
		t.Fatalf("remove external node: %v", err)
	}
	select {
	case ch := <-changes:
		if ch.Kind != vault.ExternalChangeDelete || ch.NodeID != extID || !ch.Deleted {
			t.Fatalf("unexpected delete event: %+v", ch)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("watcher did not emit delete for nodes/%s.json", extID)
	}
}
