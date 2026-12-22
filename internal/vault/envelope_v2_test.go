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

	"github.com/jacktea/gota/internal/vault"
)

func testSHA(ch byte) string {
	return strings.Repeat(string(ch), 64)
}

func TestCreateAndRoundTripEnvelopeV2DocumentTypes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-v2")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer func() { _ = v.Close() }()

	// 1. KDoc document defaults DocType to "kdoc" and stores embedded_drawings.
	drwSchema := testSHA('1')
	drwSVG := testSHA('2')
	drwPNG := testSHA('3')
	kdocNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:  vault.NodeKindDocument,
		Title: "Arch Spec",
		Tags:  []string{"arch"},
		Kdoc:  sampleKDoc("hello kdoc"),
		EmbeddedDrawings: map[string]vault.EmbeddedDrawing{
			"drw_01#2": {
				Title:         "Sync FSM",
				WidthPx:       1200,
				HeightPx:      720,
				SchemaAssetID: strings.ToUpper(drwSchema),
				SVGAssetID:    drwSVG,
				PNGAssetID:    drwPNG,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(kdoc): %v", err)
	}
	if kdocNode.DocType != vault.DocTypeKDoc {
		t.Fatalf("kdocNode.DocType = %q, want %q", kdocNode.DocType, vault.DocTypeKDoc)
	}
	kdocEnv, _ := readEnvelopeFile(t, root, kdocNode.ID)
	if kdocEnv["doc_type"] != "kdoc" {
		t.Fatalf("kdoc envelope doc_type = %#v, want kdoc", kdocEnv["doc_type"])
	}
	if got := kdocNode.EmbeddedDrawings["drw_01#2"].SchemaAssetID; got != drwSchema {
		t.Fatalf("embedded drawing schema_asset_id = %q, want normalized lowercase %q", got, drwSchema)
	}

	// 2. Native Markdown document stores kdoc=null, blob, content_hash="sha256:"+blob.asset_id.
	mdSHA := testSHA('4')
	mdNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeMarkdown,
		Title:   "Notes",
		Blob: &vault.NodeBlob{
			AssetID:  strings.ToUpper(mdSHA),
			Filename: "notes.md",
			MimeType: "text/markdown",
			ByteSize: 128,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(markdown): %v", err)
	}
	if mdNode.Kdoc != nil {
		t.Fatalf("mdNode.Kdoc = %#v, want nil", mdNode.Kdoc)
	}
	if mdNode.Blob == nil || mdNode.Blob.AssetID != mdSHA {
		t.Fatalf("mdNode.Blob = %+v, want asset_id=%s", mdNode.Blob, mdSHA)
	}
	if mdNode.ContentHash != "sha256:"+mdSHA {
		t.Fatalf("mdNode.ContentHash = %q, want sha256:%s", mdNode.ContentHash, mdSHA)
	}
	mdPath := filepath.Join(root, vault.DocsDirName, mdNode.ID+".kdoc.json")
	mdRaw, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("expected markdown envelope at %s: %v", mdPath, err)
	}
	var mdEnv map[string]any
	if err := json.Unmarshal(mdRaw, &mdEnv); err != nil {
		t.Fatalf("unmarshal markdown envelope: %v", err)
	}
	if kdocVal, exists := mdEnv["kdoc"]; !exists || kdocVal != nil {
		t.Fatalf("markdown envelope kdoc = exists:%v val:%#v, want explicit null", exists, kdocVal)
	}
	if mdEnv["doc_type"] != "markdown" || mdEnv["content_hash"] != "sha256:"+mdSHA {
		t.Fatalf("markdown envelope fields mismatch: %+v", mdEnv)
	}

	// 3. Drawing document stores preview snapshots and dimensions.
	drawingSHA := testSHA('5')
	prevSVG := testSHA('6')
	prevPNG := testSHA('7')
	drawingNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeDrawing,
		Title:   "Diagram",
		Blob: &vault.NodeBlob{
			AssetID:  drawingSHA,
			Filename: "architecture.drawing.json",
			MimeType: "application/vnd.drawing-board.view+json",
			ByteSize: 34800,
		},
		PreviewSVGAssetID: prevSVG,
		PreviewPNGAssetID: prevPNG,
		WidthPx:           1200,
		HeightPx:          720,
	})
	if err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}
	gotDrawing, err := v.GetNode(ctx, drawingNode.ID)
	if err != nil {
		t.Fatalf("GetNode(drawing): %v", err)
	}
	if gotDrawing.PreviewSVGAssetID != prevSVG || gotDrawing.PreviewPNGAssetID != prevPNG ||
		gotDrawing.WidthPx != 1200 || gotDrawing.HeightPx != 720 || gotDrawing.Kdoc != nil {
		t.Fatalf("round-tripped drawing = %+v", gotDrawing)
	}
	if err := vault.ValidateNodeInvariants(gotDrawing); err != nil {
		t.Fatalf("ValidateNodeInvariants(drawing): %v", err)
	}

	// 4. File document (PDF) stores annotations_asset_id sidecar reference.
	pdfSHA := testSHA('8')
	annSHA := testSHA('9')
	fileNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Design Paper",
		Blob: &vault.NodeBlob{
			AssetID:  pdfSHA,
			Filename: "design-paper.pdf",
			MimeType: "application/pdf",
			ByteSize: 18432000,
		},
		AnnotationsAssetID: annSHA,
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	gotFile, err := v.GetNode(ctx, fileNode.ID)
	if err != nil {
		t.Fatalf("GetNode(file): %v", err)
	}
	if gotFile.AnnotationsAssetID != annSHA || gotFile.ContentHash != "sha256:"+pdfSHA || gotFile.Kdoc != nil {
		t.Fatalf("round-tripped file = %+v", gotFile)
	}

	// Reopening the vault must rebuild index including all v2 document types.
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
	// Verify KDoc-only mutators reject non-KDoc documents.
	if _, err := reopened.UpdateDocument(ctx, mdNode.ID, sampleKDoc("nope")); !errors.Is(err, vault.ErrInvalidDocType) {
		t.Fatalf("UpdateDocument(markdown) err = %v, want ErrInvalidDocType", err)
	}
	if _, err := reopened.UpdateDocumentIfRev(ctx, fileNode.ID, fileNode.Rev, sampleKDoc("nope")); !errors.Is(err, vault.ErrInvalidDocType) {
		t.Fatalf("UpdateDocumentIfRev(file) err = %v, want ErrInvalidDocType", err)
	}
}

func TestEnvelopeV2ValidationRejectsInvalidPayloads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	v := newTestVault(t)

	validSHA := testSHA('a')
	validBlob := &vault.NodeBlob{AssetID: validSHA, Filename: "a.pdf", MimeType: "application/pdf", ByteSize: 10}

	cases := []struct {
		name    string
		in      vault.CreateNodeInput
		wantErr error
	}{
		{
			name: "unknown doc_type",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocType("slides"),
				Title:   "Bad",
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
			name: "folder with blob",
			in: vault.CreateNodeInput{
				Kind:  vault.NodeKindFolder,
				Title: "Folder",
				Blob:  validBlob,
			},
			wantErr: vault.ErrFolderHasContent,
		},
		{
			name: "kdoc with blob",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeKDoc,
				Title:   "Mixed",
				Kdoc:    sampleKDoc("hi"),
				Blob:    validBlob,
			},
			wantErr: vault.ErrInvalidDocument,
		},
		{
			name: "markdown missing blob",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeMarkdown,
				Title:   "No Blob",
			},
			wantErr: vault.ErrInvalidAsset,
		},
		{
			name: "file with non-nil kdoc",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Mixed File",
				Kdoc:    sampleKDoc("bad"),
				Blob:    validBlob,
			},
			wantErr: vault.ErrInvalidDocument,
		},
		{
			name: "malformed blob asset_id",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Bad Asset",
				Blob:    &vault.NodeBlob{AssetID: "not-a-sha", Filename: "x.pdf", MimeType: "application/pdf", ByteSize: 10},
			},
			wantErr: vault.ErrInvalidAsset,
		},
		{
			name: "negative blob byte_size",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "Neg Size",
				Blob:    &vault.NodeBlob{AssetID: validSHA, Filename: "x.pdf", MimeType: "application/pdf", ByteSize: -1},
			},
			wantErr: vault.ErrInvalidAsset,
		},
		{
			name: "empty embedded drawing entry",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeKDoc,
				Title:   "Empty Drw",
				EmbeddedDrawings: map[string]vault.EmbeddedDrawing{
					"drw#1": {Title: "Empty"},
				},
			},
			wantErr: vault.ErrInvalidAsset,
		},
		{
			name: "negative drawing width_px",
			in: vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeDrawing,
				Title:   "Neg Width",
				Blob:    validBlob,
				WidthPx: -5,
			},
			wantErr: vault.ErrInvalidDocument,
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

func TestNodeReferencedAssetIDsAggregatesAllSourcesSortedAndDeduped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Test both plaintext and encrypted vault (ensures lock-free assetReader uses cipher).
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

			// 1. KDoc with inline image + multiple embedded drawing revisions (including dup + uppercase).
			imgID := testSHA('b')
			drwSchema1 := testSHA('1')
			drwSVG1 := testSHA('2')
			drwPNG1 := testSHA('3')
			drwSchema2 := testSHA('1') // duplicate
			drwSVG2 := testSHA('4')
			kdocNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:  vault.NodeKindDocument,
				Title: "KDoc Refs",
				Kdoc:  imageKDoc(strings.ToUpper(imgID)),
				EmbeddedDrawings: map[string]vault.EmbeddedDrawing{
					"drw#1": {SchemaAssetID: drwSchema1, SVGAssetID: drwSVG1, PNGAssetID: drwPNG1},
					"drw#2": {SchemaAssetID: drwSchema2, SVGAssetID: strings.ToUpper(drwSVG2)},
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(kdoc): %v", err)
			}
			wantKDoc := []string{drwSchema1, drwSVG1, drwPNG1, drwSVG2, imgID}
			slices.Sort(wantKDoc)
			if got := kdocNode.ReferencedAssetIDs(); !slices.Equal(got, wantKDoc) {
				t.Fatalf("kdoc ReferencedAssetIDs = %v, want %v", got, wantKDoc)
			}

			// 2. Drawing node with blob + preview svg + preview png.
			dBlob := testSHA('7')
			dSVG := testSHA('5')
			dPNG := testSHA('6')
			drawingNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeDrawing,
				Title:   "Drawing Refs",
				Blob: &vault.NodeBlob{
					AssetID: dBlob, Filename: "d.drawing.json", MimeType: "application/json", ByteSize: 10,
				},
				PreviewSVGAssetID: dSVG,
				PreviewPNGAssetID: dPNG,
			})
			if err != nil {
				t.Fatalf("CreateNode(drawing): %v", err)
			}
			wantDrawing := []string{dSVG, dPNG, dBlob}
			if got := drawingNode.ReferencedAssetIDs(); !slices.Equal(got, wantDrawing) {
				t.Fatalf("drawing ReferencedAssetIDs = %v, want %v", got, wantDrawing)
			}

			// 3. File node with blob + annotations sidecar.
			fBlob := testSHA('9')
			fAnn := testSHA('8')
			fileNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "File Refs",
				Blob: &vault.NodeBlob{
					AssetID: fBlob, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: 100,
				},
				AnnotationsAssetID: fAnn,
			})
			if err != nil {
				t.Fatalf("CreateNode(file): %v", err)
			}
			wantFile := []string{fAnn, fBlob}
			if got := fileNode.ReferencedAssetIDs(); !slices.Equal(got, wantFile) {
				t.Fatalf("file ReferencedAssetIDs = %v, want %v", got, wantFile)
			}

			// 4. Native Markdown node whose blob references kdoc://asset/ and uppercase mygo://asset/,
			// plus duplicate, 65-char hex, and xkdoc:// scheme prefix (must be rejected).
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
			mdRec, err := v.StoreImportedAsset(ctx, "notes.md", "text/markdown", []byte(mdBody))
			if err != nil {
				t.Fatalf("StoreImportedAsset(md): %v", err)
			}
			mdNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeMarkdown,
				Title:   "MD Refs",
				Blob: &vault.NodeBlob{
					AssetID: mdRec.SHA256, Filename: "notes.md", MimeType: "text/markdown", ByteSize: mdRec.ByteSize,
				},
			})
			if err != nil {
				t.Fatalf("CreateNode(md): %v", err)
			}
			wantMD := []string{mdRec.SHA256, refB, refA}
			slices.Sort(wantMD)
			if got := mdNode.ReferencedAssetIDs(); !slices.Equal(got, wantMD) {
				t.Fatalf("markdown CreateNode ReferencedAssetIDs = %v, want %v", got, wantMD)
			}

			// Reload via GetNode and ListNodes.
			reloaded, err := v.GetNode(ctx, mdNode.ID)
			if err != nil {
				t.Fatalf("GetNode(md): %v", err)
			}
			if got := reloaded.ReferencedAssetIDs(); !slices.Equal(got, wantMD) {
				t.Fatalf("markdown GetNode ReferencedAssetIDs = %v, want %v", got, wantMD)
			}
			listed, err := v.ListNodes(ctx, vault.ListFilter{})
			if err != nil {
				t.Fatalf("ListNodes: %v", err)
			}
			foundMD := false
			for _, n := range listed {
				if n.ID == mdNode.ID {
					foundMD = true
					if got := n.ReferencedAssetIDs(); !slices.Equal(got, wantMD) {
						t.Fatalf("markdown ListNodes ReferencedAssetIDs = %v, want %v", got, wantMD)
					}
				}
			}
			if !foundMD {
				t.Fatalf("markdown node not returned by ListNodes")
			}

			// Externally unmarshaled node uses Vault.NodeReferencedAssetIDs.
			rawJSON, err := vault.CanonicalEnvelopeJSON(mdNode)
			if err != nil {
				t.Fatalf("CanonicalEnvelopeJSON: %v", err)
			}
			var external vault.Node
			if err := json.Unmarshal(rawJSON, &external); err != nil {
				t.Fatalf("Unmarshal external node: %v", err)
			}
			if got := v.NodeReferencedAssetIDs(ctx, &external); !slices.Equal(got, wantMD) {
				t.Fatalf("NodeReferencedAssetIDs(external) = %v, want %v", got, wantMD)
			}
		})
	}
}
