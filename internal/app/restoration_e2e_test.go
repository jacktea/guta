package app_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

type aesGCMCipher struct {
	aead cipher.AEAD
}

func newAESGCMCipher(t *testing.T, passphrase string) *aesGCMCipher {
	t.Helper()
	key := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatalf("aes.NewCipher: %v", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("cipher.NewGCM: %v", err)
	}
	return &aesGCMCipher{aead: aead}
}

func (c *aesGCMCipher) Encrypt(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func (c *aesGCMCipher) Decrypt(ciphertext []byte) ([]byte, error) {
	ns := c.aead.NonceSize()
	if len(ciphertext) < ns {
		return nil, io.ErrUnexpectedEOF
	}
	return c.aead.Open(nil, ciphertext[:ns], ciphertext[ns:], nil)
}

func copySyncedLayoutOnly(t *testing.T, srcRoot, dstRoot string) {
	t.Helper()
	if err := os.MkdirAll(dstRoot, 0o755); err != nil {
		t.Fatalf("mkdir dstRoot: %v", err)
	}
	copyFile := func(src, dst string) {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
	}
	copyFile(filepath.Join(srcRoot, vault.VaultMetaFilename), filepath.Join(dstRoot, vault.VaultMetaFilename))
	for _, dir := range []string{vault.NodesDirName, vault.ObjectsDirName} {
		srcDir := filepath.Join(srcRoot, dir)
		err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			rel, err := filepath.Rel(srcRoot, path)
			if err != nil {
				return err
			}
			target := filepath.Join(dstRoot, rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			copyFile(path, target)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", srcDir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dstRoot, vault.RuntimeDirName)); !os.IsNotExist(err) {
		t.Fatalf("expected no %s in restored directory, stat err=%v", vault.RuntimeDirName, err)
	}
}

func TestNewDeviceRestorationWithoutLocalState(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		encrypted bool
	}{
		{name: "plaintext", encrypted: false},
		{name: "encrypted", encrypted: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			clock := &testClock{now: time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)}

			var opts []vault.Option
			opts = append(opts, vault.WithClock(clock.Now))
			if tc.encrypted {
				opts = append(opts, vault.WithCipher(newAESGCMCipher(t, "test-passphrase-v3")))
			}

			srcRoot := filepath.Join(t.TempDir(), "source-vault")
			srcApp := app.New()
			srcVault, err := srcApp.CreateVault(ctx, srcRoot, opts...)
			if err != nil {
				t.Fatalf("CreateVault(src): %v", err)
			}

			// 1. Multi-level Folder + Page-as-Folder tree.
			rootFolder, err := srcApp.CreateFolder(ctx, nil, "KnowledgeRoot")
			if err != nil {
				t.Fatalf("CreateFolder(root): %v", err)
			}
			subFolder, err := srcApp.CreateFolder(ctx, &rootFolder.ID, "SubFolder")
			if err != nil {
				t.Fatalf("CreateFolder(sub): %v", err)
			}

			// 2. Inline image assets for KDoc and Markdown.
			kdocImgBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
			kdocImgRec, err := srcVault.StoreObject(ctx, "kdoc-inline.png", "image/png", kdocImgBytes)
			if err != nil {
				t.Fatalf("StoreObject(kdoc img): %v", err)
			}
			mdImgBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 5, 6, 7, 8}
			mdImgRec, err := srcVault.StoreObject(ctx, "md-inline.png", "image/png", mdImgBytes)
			if err != nil {
				t.Fatalf("StoreObject(md img): %v", err)
			}

			// 3. Create Markdown node first so KDoc can link to it.
			mdBody := []byte("# Native Markdown Note\n\nSearchTokenMD 中文双链正文\n\n![cover](kdoc://asset/" + mdImgRec.SHA256 + ")\n")
			mdRec, err := srcVault.StoreBlobObject(ctx, "note.md", "text/markdown", mdBody)
			if err != nil {
				t.Fatalf("StoreBlobObject(md): %v", err)
			}
			mdNode, err := srcApp.CreateNode(ctx, vault.CreateNodeInput{
				Kind:     vault.NodeKindDocument,
				DocType:  vault.DocTypeMarkdown,
				Title:    "Markdown Guide",
				ParentID: &subFolder.ID,
				Tags:     []string{"markdown", "guide"},
				Payload: &vault.ObjectRef{
					ObjectID: mdRec.SHA256,
					Filename: "note.md",
					MimeType: "text/markdown",
					ByteSize: mdRec.ByteSize,
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(md): %v", err)
			}

			// 4. Create KDoc Page-as-Folder container with inline image, documentLink to Markdown, and embedded drawing.
			kdocBody := map[string]any{
				"schema":  "kdoc",
				"version": 1,
				"type":    "document",
				"content": []any{
					map[string]any{
						"type": "paragraph",
						"id":   "p-intro",
						"content": []any{
							map[string]any{"type": "text", "text": "SearchTokenKDoc 架构总览 "},
							map[string]any{
								"type": "text",
								"text": "Markdown Guide",
								"marks": []any{
									map[string]any{
										"type": "documentLink",
										"attrs": map[string]any{
											"occurrenceId": "occ-1",
											"documentId":   mdNode.ID,
										},
									},
								},
							},
						},
					},
					map[string]any{
						"type": "image",
						"id":   "img-1",
						"attrs": map[string]any{
							"assetId": kdocImgRec.SHA256,
							"altText": "diagram",
						},
					},
					map[string]any{
						"type": "drawingBlock",
						"id":   "draw-blk-1",
						"attrs": map[string]any{
							"drawingId": "drw_e2e",
							"version":   float64(2),
							"title":     "Flowchart Title",
							"width":     float64(640),
							"align":     "center",
						},
					},
				},
			}
			kdocNode, err := srcApp.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
				Title:    "Architecture Hub",
				ParentID: &rootFolder.ID,
				Tags:     []string{"arch", "hub"},
				Kdoc:     kdocBody,
			})
			if err != nil {
				t.Fatalf("CreateKDocNode: %v", err)
			}
			// Add child folder under the KDoc container (Page-as-Folder).
			pageChildFolder, err := srcApp.CreateFolder(ctx, &kdocNode.ID, "InsideContainer")
			if err != nil {
				t.Fatalf("CreateFolder(pageChildFolder): %v", err)
			}
			// Save embedded drawing on the KDoc node.
			embSchema := []byte(`{"schemaVersion":1,"elements":[{"id":"e-emb","text":"EmbeddedFlowLabel"}],"edges":[]}`)
			embSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="640" height="360" viewBox="0 0 640 360"></svg>`)
			embPNG := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 9, 9, 9, 9}
			kdocNode, embRec, err := srcVault.SaveEmbeddedDrawing(ctx, kdocNode.ID, vault.EmbeddedDrawingInput{
				DrawingID:  "drw_e2e",
				Version:    2,
				Title:      "Flowchart Title",
				SchemaData: embSchema,
				SVGData:    embSVG,
				PNGData:    embPNG,
			})
			if err != nil {
				t.Fatalf("SaveEmbeddedDrawing: %v", err)
			}
			embRef := embRec.Entry

			// Update Markdown so it links back to KDoc too (bidirectional backlink graph).
			updatedMDBody := []byte("# Native Markdown Note\n\nSearchTokenMD 中文双链正文\n\nSee [Hub](kdoc://doc/" + kdocNode.ID + ")\n\n![cover](kdoc://asset/" + mdImgRec.SHA256 + ")\n")
			updatedMDRec, err := srcVault.StoreBlobObject(ctx, "note.md", "text/markdown", updatedMDBody)
			if err != nil {
				t.Fatalf("StoreBlobObject(md updated): %v", err)
			}
			mdNode, err = srcVault.UpdateObjectDocument(ctx, mdNode.ID, vault.ObjectDocumentUpdate{
				Payload: &vault.ObjectRef{
					ObjectID: updatedMDRec.SHA256,
					Filename: "note.md",
					MimeType: "text/markdown",
					ByteSize: updatedMDRec.ByteSize,
				},
			})
			if err != nil {
				t.Fatalf("UpdateObjectDocument(md): %v", err)
			}

			// 5. Standalone Drawing inside Page-as-Folder child folder.
			drawSchema := []byte(`{"schemaVersion":1,"elements":[{"id":"d1","text":"StandaloneDrawingToken"}],"edges":[]}`)
			drawSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="600" viewBox="0 0 800 600"></svg>`)
			drawPNG := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 4, 3, 2, 1}
			drawNode, err := srcVault.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
				Title:      "System Diagram",
				ParentID:   &pageChildFolder.ID,
				Tags:       []string{"drawing"},
				SchemaData: drawSchema,
				SVGData:    drawSVG,
				PNGData:    drawPNG,
			})
			if err != nil {
				t.Fatalf("CreateDrawingNode: %v", err)
			}

			// 6. PDF document with sidecars["annotations"].
			pdfBytes := []byte("%PDF-1.4\n% e2e immutable body\n")
			pdfRec, err := srcVault.StoreBlobObject(ctx, "spec.pdf", "application/pdf", pdfBytes)
			if err != nil {
				t.Fatalf("StoreBlobObject(pdf): %v", err)
			}
			annBytes := []byte(`{"version":"1.0","annotations":[{"id":"ann-1","pageIndex":0,"type":"highlight","metadata":{"createdAt":100,"updatedAt":200,"content":"SearchTokenPDFHighlight"},"commentThread":{"id":"ann-1","targetAnnotationId":"ann-1","comments":[{"id":"cmt-1","authorId":"u1","content":{"text":"SearchTokenPDFComment 中文批注"},"createdAt":101,"updatedAt":201}]}}]}`)
			annRec, err := srcVault.StoreBlobObject(ctx, "annotations.json", "application/json", annBytes)
			if err != nil {
				t.Fatalf("StoreBlobObject(annotations): %v", err)
			}
			pdfNode, err := srcApp.CreateNode(ctx, vault.CreateNodeInput{
				Kind:     vault.NodeKindDocument,
				DocType:  vault.DocTypeFile,
				Title:    "Design Spec PDF",
				ParentID: &subFolder.ID,
				Tags:     []string{"pdf"},
				Payload: &vault.ObjectRef{
					ObjectID: pdfRec.SHA256,
					Filename: "spec.pdf",
					MimeType: "application/pdf",
					ByteSize: pdfRec.ByteSize,
				},
				Sidecars: map[string]vault.ObjectRef{
					vault.SidecarAnnotations: {
						ObjectID: annRec.SHA256,
						Filename: "annotations.json",
						MimeType: "application/json",
						ByteSize: annRec.ByteSize,
					},
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(pdf): %v", err)
			}

			// 7. Unknown doc_type node with custom payload, sidecars, and meta.
			unknownPayload := []byte(`{"version":2,"nodes":[{"id":"root","label":"MindmapRoot"}]}`)
			unknownPayloadRec, err := srcVault.StoreBlobObject(ctx, "brain.mindmap.json", "application/vnd.example.mindmap+json", unknownPayload)
			if err != nil {
				t.Fatalf("StoreBlobObject(unknown payload): %v", err)
			}
			unknownSidecar := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><text>Thumb</text></svg>`)
			unknownSidecarRec, err := srcVault.StoreBlobObject(ctx, "thumb.svg", "image/svg+xml", unknownSidecar)
			if err != nil {
				t.Fatalf("StoreBlobObject(unknown sidecar): %v", err)
			}
			unknownNode, err := srcApp.CreateNode(ctx, vault.CreateNodeInput{
				Kind:     vault.NodeKindDocument,
				DocType:  vault.DocType("mindmap.v1"),
				Title:    "UnknownMindmapToken",
				ParentID: &rootFolder.ID,
				Tags:     []string{"custom"},
				Payload: &vault.ObjectRef{
					ObjectID:      unknownPayloadRec.SHA256,
					Filename:      "brain.mindmap.json",
					MimeType:      "application/vnd.example.mindmap+json",
					ByteSize:      unknownPayloadRec.ByteSize,
					SchemaVersion: 2,
					Meta:          map[string]any{"engine": "example-mindmap"},
				},
				Sidecars: map[string]vault.ObjectRef{
					"custom/thumbnail": {
						ObjectID: unknownSidecarRec.SHA256,
						Filename: "thumb.svg",
						MimeType: "image/svg+xml",
						ByteSize: unknownSidecarRec.ByteSize,
						Meta:     map[string]any{"theme": "dark"},
					},
				},
				Meta: map[string]any{"layout": "radial", "zoom": float64(1.5)},
			})
			if err != nil {
				t.Fatalf("CreateNode(unknown): %v", err)
			}

			// 8. Intentional orphan object to verify GC identifies only true orphans.
			orphanRec, err := srcVault.StoreBlobObject(ctx, "orphan.bin", "application/octet-stream", []byte("unused-orphan-object"))
			if err != nil {
				t.Fatalf("StoreBlobObject(orphan): %v", err)
			}

			// Snapshot source queries for comparison after restoration.
			srcNodes, err := srcVault.ListNodes(ctx, vault.ListFilter{IncludeDeleted: true})
			if err != nil {
				t.Fatalf("src ListNodes: %v", err)
			}
			srcBacklinksToMD, err := srcVault.GetDocumentLinks(ctx, mdNode.ID)
			if err != nil {
				t.Fatalf("src GetDocumentLinks(md): %v", err)
			}
			srcBacklinksToKDoc, err := srcVault.GetDocumentLinks(ctx, kdocNode.ID)
			if err != nil {
				t.Fatalf("src GetDocumentLinks(kdoc): %v", err)
			}

			if err := srcApp.Close(); err != nil {
				t.Fatalf("srcApp.Close: %v", err)
			}

			// Verify encryption on disk when enabled.
			if tc.encrypted {
				rawNodeFile, err := os.ReadFile(filepath.Join(srcRoot, vault.NodesDirName, kdocNode.ID+vault.NodeFileSuffix))
				if err != nil {
					t.Fatalf("read encrypted node: %v", err)
				}
				if bytes.Contains(rawNodeFile, []byte("Architecture Hub")) {
					t.Fatalf("encrypted node envelope leaked plaintext title")
				}
			}

			// Copy ONLY {vault.json, nodes/, objects/} — explicitly NO .vault/.
			dstRoot := filepath.Join(t.TempDir(), "restored-vault")
			copySyncedLayoutOnly(t, srcRoot, dstRoot)

			// Reopen as a fresh device installation.
			dstApp := app.New()
			t.Cleanup(func() { _ = dstApp.Close() })
			dstVault, err := dstApp.OpenVault(ctx, dstRoot, opts...)
			if err != nil {
				t.Fatalf("OpenVault(dst): %v", err)
			}
			if _, err := os.Stat(filepath.Join(dstRoot, vault.RuntimeDirName, "index.db")); err != nil {
				t.Fatalf("rebuilt index.db missing: %v", err)
			}

			// Verify exact tree structure.
			dstNodes, err := dstVault.ListNodes(ctx, vault.ListFilter{IncludeDeleted: true})
			if err != nil {
				t.Fatalf("dst ListNodes: %v", err)
			}
			if len(dstNodes) != len(srcNodes) {
				t.Fatalf("node count = %d, want %d", len(dstNodes), len(srcNodes))
			}
			nodeByID := func(list []vault.Node) map[string]vault.Node {
				m := make(map[string]vault.Node, len(list))
				for _, n := range list {
					m[n.ID] = n
				}
				return m
			}
			srcByID, dstByID := nodeByID(srcNodes), nodeByID(dstNodes)
			for id, sn := range srcByID {
				dn, ok := dstByID[id]
				if !ok {
					t.Fatalf("missing restored node %s (%s)", id, sn.Title)
				}
				if dn.Kind != sn.Kind || dn.EffectiveDocType() != sn.EffectiveDocType() ||
					dn.Title != sn.Title || dn.Rev != sn.Rev || dn.ContentHash != sn.ContentHash ||
					!reflect.DeepEqual(dn.ParentID, sn.ParentID) || !slices.Equal(dn.Tags, sn.Tags) {
					t.Fatalf("node %s mismatch:\n got=%+v\nwant=%+v", id, dn, sn)
				}
			}

			// Verify KDoc payload, inline image, and Embedded Drawing sidecars/meta.
			restoredKDoc, body, err := dstVault.ReadKDocBody(ctx, kdocNode.ID)
			if err != nil {
				t.Fatalf("ReadKDocBody(dst): %v", err)
			}
			if body == nil || restoredKDoc.ContentHash != kdocNode.ContentHash {
				t.Fatalf("restored kdoc mismatch: node=%+v body=%v", restoredKDoc, body)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, kdocImgRec.SHA256); err != nil || !bytes.Equal(raw, kdocImgBytes) {
				t.Fatalf("kdoc inline image mismatch: err=%v", err)
			}
			embRefs := vault.ExtractEmbeddedDrawingRefs(restoredKDoc.Sidecars)
			gotEmb, ok := embRefs["drw_e2e#2"]
			if !ok || gotEmb.Title != embRef.Title || gotEmb.WidthPx != embRef.WidthPx || gotEmb.HeightPx != embRef.HeightPx ||
				gotEmb.SchemaObjectID != embRef.SchemaObjectID || gotEmb.SVGObjectID != embRef.SVGObjectID || gotEmb.PNGObjectID != embRef.PNGObjectID {
				t.Fatalf("embedded drawing ref mismatch: got=%+v want=%+v", gotEmb, embRef)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, embRef.SchemaObjectID); err != nil || !bytes.Equal(raw, embSchema) {
				t.Fatalf("embedded drawing schema mismatch: err=%v", err)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, embRef.SVGObjectID); err != nil || !bytes.Equal(raw, embSVG) {
				t.Fatalf("embedded drawing svg mismatch: err=%v", err)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, embRef.PNGObjectID); err != nil || !bytes.Equal(raw, embPNG) {
				t.Fatalf("embedded drawing png mismatch: err=%v", err)
			}

			// Verify native Markdown payload and inline image.
			if _, raw, err := dstVault.ReadObjectBytes(ctx, mdNode.Payload.ObjectID); err != nil || !bytes.Equal(raw, updatedMDBody) {
				t.Fatalf("markdown payload mismatch: err=%v", err)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, mdImgRec.SHA256); err != nil || !bytes.Equal(raw, mdImgBytes) {
				t.Fatalf("markdown inline image mismatch: err=%v", err)
			}

			// Verify standalone Drawing payload, preview sidecars, and meta dimensions.
			restoredDraw := dstByID[drawNode.ID]
			if w := vault.MetaInt(restoredDraw.Meta, "width_px"); w != 800 {
				t.Fatalf("drawing width_px = %d, want 800", w)
			}
			if h := vault.MetaInt(restoredDraw.Meta, "height_px"); h != 600 {
				t.Fatalf("drawing height_px = %d, want 600", h)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, restoredDraw.Payload.ObjectID); err != nil || !bytes.Equal(raw, drawSchema) {
				t.Fatalf("drawing schema mismatch: err=%v", err)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, restoredDraw.SidecarObjectID(vault.SidecarPreviewSVG)); err != nil || !bytes.Equal(raw, drawSVG) {
				t.Fatalf("drawing preview svg mismatch: err=%v", err)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, restoredDraw.SidecarObjectID(vault.SidecarPreviewPNG)); err != nil || !bytes.Equal(raw, drawPNG) {
				t.Fatalf("drawing preview png mismatch: err=%v", err)
			}

			// Verify PDF payload and annotations sidecar.
			restoredPDF := dstByID[pdfNode.ID]
			if _, raw, err := dstVault.ReadObjectBytes(ctx, restoredPDF.Payload.ObjectID); err != nil || !bytes.Equal(raw, pdfBytes) {
				t.Fatalf("pdf payload mismatch: err=%v", err)
			}
			var gotAnn, wantAnn map[string]any
			_, rawAnn, err := dstVault.ReadObjectBytes(ctx, restoredPDF.SidecarObjectID(vault.SidecarAnnotations))
			if err != nil {
				t.Fatalf("read pdf annotations: %v", err)
			}
			if err := json.Unmarshal(rawAnn, &gotAnn); err != nil {
				t.Fatalf("unmarshal got annotations: %v", err)
			}
			if err := json.Unmarshal(annBytes, &wantAnn); err != nil {
				t.Fatalf("unmarshal want annotations: %v", err)
			}
			if !reflect.DeepEqual(gotAnn, wantAnn) {
				t.Fatalf("pdf annotations mismatch")
			}

			// Verify unknown doc_type lossless preservation + structural edit safety.
			restoredUnknown := dstByID[unknownNode.ID]
			if restoredUnknown.DocType != vault.DocType("mindmap.v1") ||
				!reflect.DeepEqual(restoredUnknown.Payload, unknownNode.Payload) ||
				!reflect.DeepEqual(restoredUnknown.Sidecars, unknownNode.Sidecars) ||
				!reflect.DeepEqual(restoredUnknown.Meta, unknownNode.Meta) {
				t.Fatalf("unknown node mismatch:\n got=%+v\nwant=%+v", restoredUnknown, unknownNode)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, unknownPayloadRec.SHA256); err != nil || !bytes.Equal(raw, unknownPayload) {
				t.Fatalf("unknown payload bytes mismatch: err=%v", err)
			}
			if _, raw, err := dstVault.ReadObjectBytes(ctx, unknownSidecarRec.SHA256); err != nil || !bytes.Equal(raw, unknownSidecar) {
				t.Fatalf("unknown sidecar bytes mismatch: err=%v", err)
			}
			// Renaming unknown doc_type must preserve payload, sidecars, and meta.
			renamedTitle := "UnknownMindmapToken Renamed"
			renamed, err := dstVault.UpdateNodeMeta(ctx, unknownNode.ID, nil, vault.MetaUpdate{Title: &renamedTitle})
			if err != nil {
				t.Fatalf("UpdateNodeMeta(unknown): %v", err)
			}
			if renamed.DocType != vault.DocType("mindmap.v1") ||
				!reflect.DeepEqual(renamed.Payload, unknownNode.Payload) ||
				!reflect.DeepEqual(renamed.Sidecars, unknownNode.Sidecars) ||
				!reflect.DeepEqual(renamed.Meta, unknownNode.Meta) {
				t.Fatalf("structural edit dropped unknown node data: %+v", renamed)
			}

			// Verify FTS5 search results.
			searchCases := []struct {
				query  string
				wantID string
			}{
				{query: "SearchTokenKDoc", wantID: kdocNode.ID},
				{query: "EmbeddedFlowLabel", wantID: kdocNode.ID},
				{query: "SearchTokenMD", wantID: mdNode.ID},
				{query: "StandaloneDrawingToken", wantID: drawNode.ID},
				{query: "SearchTokenPDFComment", wantID: pdfNode.ID},
				{query: "UnknownMindmapToken", wantID: unknownNode.ID},
			}
			for _, sc := range searchCases {
				resp, err := dstVault.Search(ctx, vault.SearchRequest{Query: sc.query, Limit: 10})
				if err != nil {
					t.Fatalf("Search(%q): %v", sc.query, err)
				}
				found := false
				for _, h := range resp.Results {
					if h.DocID == sc.wantID {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("Search(%q) missed node %s; hits=%+v", sc.query, sc.wantID, resp.Results)
				}
			}

			// Verify bidirectional backlink graph matches source vault.
			dstBacklinksToMD, err := dstVault.GetDocumentLinks(ctx, mdNode.ID)
			if err != nil {
				t.Fatalf("dst GetDocumentLinks(md): %v", err)
			}
			if !reflect.DeepEqual(dstBacklinksToMD, srcBacklinksToMD) {
				t.Fatalf("backlinks for md mismatch:\n got=%+v\nwant=%+v", dstBacklinksToMD, srcBacklinksToMD)
			}
			dstBacklinksToKDoc, err := dstVault.GetDocumentLinks(ctx, kdocNode.ID)
			if err != nil {
				t.Fatalf("dst GetDocumentLinks(kdoc): %v", err)
			}
			if !reflect.DeepEqual(dstBacklinksToKDoc, srcBacklinksToKDoc) {
				t.Fatalf("backlinks for kdoc mismatch:\n got=%+v\nwant=%+v", dstBacklinksToKDoc, srcBacklinksToKDoc)
			}

			// Verify GC safety: no live object unreferenced, Unsafe == false, orphan detected.
			scan, err := dstVault.ScanObjectReferences(ctx)
			if err != nil {
				t.Fatalf("ScanObjectReferences: %v", err)
			}
			if scan.Unsafe || len(scan.Warnings) > 0 {
				t.Fatalf("GC scan unexpectedly unsafe: unsafe=%v warnings=%v", scan.Unsafe, scan.Warnings)
			}
			liveIDs := []string{
				kdocNode.Payload.ObjectID,
				kdocImgRec.SHA256,
				embRef.SchemaObjectID,
				embRef.SVGObjectID,
				embRef.PNGObjectID,
				mdNode.Payload.ObjectID,
				mdImgRec.SHA256,
				drawNode.Payload.ObjectID,
				drawNode.SidecarObjectID(vault.SidecarPreviewSVG),
				drawNode.SidecarObjectID(vault.SidecarPreviewPNG),
				pdfNode.Payload.ObjectID,
				pdfNode.SidecarObjectID(vault.SidecarAnnotations),
				unknownNode.Payload.ObjectID,
				unknownSidecarRec.SHA256,
			}
			for _, id := range liveIDs {
				if !scan.Referenced[id] {
					t.Fatalf("live object %s was NOT marked referenced by GC scan", id)
				}
			}
			if scan.Referenced[orphanRec.SHA256] {
				t.Fatalf("orphan object %s was unexpectedly marked referenced", orphanRec.SHA256)
			}
		})
	}
}

func TestConflictStageEagerlyFetchesInlinePayloadAndKeepsGCSafe(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()
	if err := a.SetLazyObjectThreshold(ctx, 64); err != nil {
		t.Fatalf("SetLazyObjectThreshold: %v", err)
	}

	// Create and sync a markdown doc larger than lazy threshold.
	baseBody := []byte("# Conflict Base\n\n" + string(bytes.Repeat([]byte("a"), 128)))
	baseRec, err := v.StoreBlobObject(ctx, "doc.md", "text/markdown", baseBody)
	if err != nil {
		t.Fatalf("StoreBlobObject(base): %v", err)
	}
	mdNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeMarkdown,
		Title:   "Conflict MD",
		Payload: &vault.ObjectRef{ObjectID: baseRec.SHA256, Filename: "doc.md", MimeType: "text/markdown", ByteSize: baseRec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	// Modify locally and remotely with bodies larger than threshold.
	localBody := []byte("# Conflict Local\n\n" + string(bytes.Repeat([]byte("L"), 128)))
	localRec, err := v.StoreBlobObject(ctx, "doc.md", "text/markdown", localBody)
	if err != nil {
		t.Fatalf("StoreBlobObject(local): %v", err)
	}
	updateLocalNode(t, v, mdNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Payload = &vault.ObjectRef{ObjectID: localRec.SHA256, Filename: "doc.md", MimeType: "text/markdown", ByteSize: localRec.ByteSize}
	})
	remoteBody := []byte("# Conflict Remote\n\n" + string(bytes.Repeat([]byte("R"), 128)))
	remoteSHA, remoteSize := storeRemoteBlobOnServer(t, srv, "doc.md", "text/markdown", remoteBody)
	remote := fetchRemoteAppNode(t, srv, mdNode.ID)
	remote.Payload = &vault.ObjectRef{ObjectID: remoteSHA, Filename: "doc.md", MimeType: "text/markdown", ByteSize: remoteSize}
	remote.ContentHash = vault.ObjectContentHash(remoteSHA)
	remote.Rev++
	remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
	putRemoteAppNodeAny(t, srv, remote)

	res, err := a.SyncNow(ctx)
	if err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	if !v.HasLocalObject(ctx, remoteSHA) {
		t.Fatalf("conflict staging did not eagerly fetch remote markdown payload %s", remoteSHA)
	}
	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	if scan.Unsafe {
		t.Fatalf("GC scan unexpectedly unsafe after staging markdown conflict: %v", scan.Warnings)
	}
	if !scan.Referenced[remoteSHA] {
		t.Fatalf("GC scan did not reference staged remote payload %s", remoteSHA)
	}
}
