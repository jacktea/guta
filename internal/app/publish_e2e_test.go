package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/sitepublish"
	"github.com/jacktea/gota/internal/vault"
)

var e2eTinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

type publishE2EFixture struct {
	app                 *app.App
	vault               *vault.Vault
	rootFolder          *vault.Node
	subFolder           *vault.Node
	kdocNode            *vault.Node
	kdocChildNode       *vault.Node
	mdNode              *vault.Node
	drawingNode         *vault.Node
	degradedDrawingNode *vault.Node
	pdfNode             *vault.Node
	textFileNode        *vault.Node
	unknownDocNode      *vault.Node
	missingObjNode      *vault.Node
	removableDoc        *vault.Node
	privateFolder       *vault.Node
	privateNode         *vault.Node
	privateChildNode    *vault.Node
	trashedNode         *vault.Node

	kdocImgSHA      string
	mdImgSHA        string
	embSVGSHA       string
	drawSVGSHA      string
	pdfSHA          string
	pdfAnnSHA       string
	privateImgSHA   string
	trashedImgSHA   string
	missingObjSHA   string
	mdSec2Anchor    string
	pdfBodyToken    string
	pdfHighlightTok string
	pdfCommentTok   string
	textExcerptTok  string
}

func setupPublishE2EFixture(t *testing.T) *publishE2EFixture {
	t.Helper()
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "e2e-vault")
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })

	pdfBodyToken := "PUBLIC_PDF_BODY_TEXT_TOKEN"
	pdfHighlightTok := "SECRET_PDF_ANN_HIGHLIGHT_TOKEN"
	pdfCommentTok := "SECRET_PDF_COMMENT_TOKEN_中文批注"
	textExcerptTok := "PLAIN_FILE_CONTENT_EXCERPT_TOKEN"

	a.SetPDFPageExtractor(vault.PDFPageExtractorFunc(func(_ context.Context, req vault.PDFPageExtractionRequest) (vault.PDFPageExtraction, error) {
		return vault.PDFPageExtraction{
			Pages: []vault.PDFPage{
				{Page: 1, Text: "Specification overview " + pdfBodyToken},
			},
		}, nil
	}))

	// 1. Folders: rootFolder (pure folder) -> subFolder (pure folder).
	rootFolder, err := a.CreateFolder(ctx, nil, "Knowledge Hub")
	if err != nil {
		t.Fatalf("CreateFolder rootFolder: %v", err)
	}
	subFolder, err := a.CreateFolder(ctx, &rootFolder.ID, "Specs")
	if err != nil {
		t.Fatalf("CreateFolder subFolder: %v", err)
	}

	// 2. Private subtree (tag on folder must cascade to untagged descendants) and trashed node.
	privateFolder, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:  vault.NodeKindFolder,
		Title: "SECRET_PRIVATE_FOLDER_TITLE",
		Tags:  []string{"Private"},
	})
	if err != nil {
		t.Fatalf("CreateNode privateFolder: %v", err)
	}
	privateImgRec, err := v.StoreBlobObject(ctx, "secret-private.png", "image/png", append(slices.Clone(e2eTinyPNG), 1, 2, 3))
	if err != nil {
		t.Fatalf("StoreBlobObject privateImg: %v", err)
	}
	privateNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "SECRET_PRIVATE_DOC_TITLE",
		ParentID: &privateFolder.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"id":      "priv_p1",
					"content": []any{map[string]any{"type": "text", "text": "SECRET_PRIVATE_DOC_BODY_TOKEN"}},
				},
				map[string]any{
					"type":  "image",
					"id":    "priv_img",
					"attrs": map[string]any{"assetId": privateImgRec.SHA256, "altText": "SECRET_PRIVATE_IMG_ALT"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode privateNode: %v", err)
	}
	privateChildNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "SECRET_PRIVATE_CHILD_TITLE",
		ParentID: &privateNode.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"id":      "priv_c1",
					"content": []any{map[string]any{"type": "text", "text": "SECRET_PRIVATE_CHILD_BODY_TOKEN"}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode privateChildNode: %v", err)
	}

	trashedImgRec, err := v.StoreBlobObject(ctx, "secret-trashed.png", "image/png", append(slices.Clone(e2eTinyPNG), 4, 5, 6))
	if err != nil {
		t.Fatalf("StoreBlobObject trashedImg: %v", err)
	}
	trashedNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "SECRET_TRASHED_DOC_TITLE",
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"id":      "trash_p1",
					"content": []any{map[string]any{"type": "text", "text": "SECRET_TRASHED_DOC_BODY_TOKEN"}},
				},
				map[string]any{
					"type":  "image",
					"id":    "trash_img",
					"attrs": map[string]any{"assetId": trashedImgRec.SHA256, "altText": "SECRET_TRASHED_IMG_ALT"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode trashedNode: %v", err)
	}
	if _, err := v.DeleteNode(ctx, trashedNode.ID); err != nil {
		t.Fatalf("DeleteNode trashedNode: %v", err)
	}

	// 3. Markdown doc with YAML frontmatter, single top-level H1, GFM table,
	// mygo://asset/<sha> image, and section anchor #sec_2.
	mdImgRec, err := v.StoreBlobObject(ctx, "md-diagram.png", "image/png", append(slices.Clone(e2eTinyPNG), 7, 8, 9))
	if err != nil {
		t.Fatalf("StoreBlobObject mdImg: %v", err)
	}
	mdRaw := []byte("---\nauthor: alice\nfrontmatter_secret: YAML_HEADER_SHOULD_STRIP\n---\n# Markdown Top Heading\n\nIntro with image ![diagram](mygo://asset/" + mdImgRec.SHA256 + ")\n\n## Details Section\n\n| Key | Value |\n| --- | --- |\n| Mode | Static |\n")
	mdRec, err := v.StoreBlobObject(ctx, "handbook.md", "text/markdown", mdRaw)
	if err != nil {
		t.Fatalf("StoreBlobObject md: %v", err)
	}
	mdNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeMarkdown,
		Title:    "Markdown Handbook",
		ParentID: &subFolder.ID,
		Tags:     []string{"Guide", "Markdown"},
		Payload: &vault.ObjectRef{
			ObjectID: mdRec.SHA256,
			Filename: "handbook.md",
			MimeType: "text/markdown",
			ByteSize: mdRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode mdNode: %v", err)
	}
	sections := vault.ParseMarkdownSections(mdRaw)
	mdSec2Anchor := ""
	for _, sec := range sections {
		if sec.Level == 2 && strings.Contains(sec.Heading, "Details Section") {
			mdSec2Anchor = sec.Anchor
			break
		}
	}
	if mdSec2Anchor == "" {
		t.Fatalf("expected markdown sec anchor for 'Details Section', got %+v", sections)
	}

	// 4. KDoc Page-as-Folder with image, code, math, mermaid, embedded drawing SVG sidecar,
	// internal documentLink to markdown #sec_2, and links/refs to private & trashed docs.
	kdocImgRec, err := v.StoreBlobObject(ctx, "kdoc-hero.png", "image/png", append(slices.Clone(e2eTinyPNG), 10, 11, 12))
	if err != nil {
		t.Fatalf("StoreBlobObject kdocImg: %v", err)
	}
	kdocNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "Architecture Guide",
		ParentID: &subFolder.ID,
		Tags:     []string{"Guide", "Architecture"},
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "heading",
					"id":      "h_arch",
					"attrs":   map[string]any{"level": float64(1)},
					"content": []any{map[string]any{"type": "text", "text": "Architecture Guide"}},
				},
				map[string]any{
					"type":  "image",
					"id":    "img_hero",
					"attrs": map[string]any{"assetId": kdocImgRec.SHA256, "altText": "Hero Image"},
				},
				map[string]any{
					"type":    "codeBlock",
					"id":      "cb_go",
					"attrs":   map[string]any{"language": "go"},
					"content": []any{map[string]any{"type": "text", "text": `fmt.Println("hello static site")`}},
				},
				map[string]any{
					"type":  "mathBlock",
					"id":    "math_1",
					"attrs": map[string]any{"latex": "E = mc^2"},
				},
				map[string]any{
					"type":  "mermaidBlock",
					"id":    "mmd_1",
					"attrs": map[string]any{"code": "flowchart TD\n  A[Vault] --> B[Static]"},
				},
				map[string]any{
					"type":  "drawingBlock",
					"id":    "drw_blk_1",
					"attrs": map[string]any{"drawingId": "drw_embed_e2e", "version": float64(1), "title": "Embedded Flow"},
				},
				map[string]any{
					"type": "paragraph",
					"id":   "p_links",
					"content": []any{
						map[string]any{"type": "text", "text": "Valid: "},
						map[string]any{
							"type": "text",
							"text": "Handbook Details",
							"marks": []any{
								map[string]any{
									"type": "documentLink",
									"attrs": map[string]any{
										"documentId":   mdNode.ID,
										"blockId":      mdSec2Anchor,
										"occurrenceId": "occ_md_1",
									},
								},
							},
						},
						map[string]any{"type": "text", "text": " | Hidden: "},
						map[string]any{
							"type": "text",
							"text": "plain private link text",
							"marks": []any{
								map[string]any{
									"type":  "documentLink",
									"attrs": map[string]any{"documentId": privateNode.ID, "occurrenceId": "occ_priv_1"},
								},
							},
						},
						map[string]any{"type": "text", "text": " | Trashed: "},
						map[string]any{
							"type": "text",
							"text": "plain trashed link text",
							"marks": []any{
								map[string]any{
									"type":  "documentLink",
									"attrs": map[string]any{"documentId": trashedNode.ID, "occurrenceId": "occ_trash_1"},
								},
							},
						},
					},
				},
				map[string]any{
					"type":  "documentRef",
					"id":    "ref_private",
					"attrs": map[string]any{"documentId": privateChildNode.ID, "blockId": "priv_c1"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode kdocNode: %v", err)
	}
	embSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="180"><text>EmbeddedSVGToken</text></svg>`)
	kdocNode, embRec, err := v.SaveEmbeddedDrawing(ctx, kdocNode.ID, vault.EmbeddedDrawingInput{
		DrawingID:  "drw_embed_e2e",
		Version:    1,
		Title:      "Embedded Flow",
		SchemaData: []byte(`{"schemaVersion":1,"elements":[{"id":"e1","text":"EmbFlow"}],"edges":[]}`),
		SVGData:    embSVG,
		PNGData:    e2eTinyPNG,
	})
	if err != nil {
		t.Fatalf("SaveEmbeddedDrawing: %v", err)
	}
	embSVGSHA := embRec.Entry.SVGObjectID

	// Child node under kdocNode makes it a Page-as-Folder.
	kdocChildNode, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "Sub-page Note",
		ParentID: &kdocNode.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"id":      "sub_p1",
					"content": []any{map[string]any{"type": "text", "text": "Child page inside Page-as-Folder."}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode kdocChildNode: %v", err)
	}

	// Update markdown doc so it also links back to kdocNode (bidirectional graph).
	mdUpdated := append(slices.Clone(mdRaw), []byte("\nBack to [Arch](kdoc://doc/"+kdocNode.ID+").\n")...)
	mdUpdatedRec, err := v.StoreBlobObject(ctx, "handbook.md", "text/markdown", mdUpdated)
	if err != nil {
		t.Fatalf("StoreBlobObject mdUpdated: %v", err)
	}
	mdNode, err = v.UpdateObjectDocument(ctx, mdNode.ID, vault.ObjectDocumentUpdate{
		Payload: &vault.ObjectRef{
			ObjectID: mdUpdatedRec.SHA256,
			Filename: "handbook.md",
			MimeType: "text/markdown",
			ByteSize: mdUpdatedRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("UpdateObjectDocument mdNode: %v", err)
	}

	// 5. Standalone drawing with preview_svg AND degraded drawing missing preview sidecars.
	drawSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="640" height="480"><text>StandaloneSVGToken</text></svg>`)
	drawingNode, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title:      "System Diagram",
		ParentID:   &subFolder.ID,
		Tags:       []string{"Drawing"},
		SchemaData: []byte(`{"schemaVersion":1,"elements":[{"id":"d1","text":"DiagramNode"}],"edges":[]}`),
		SVGData:    drawSVG,
		PNGData:    e2eTinyPNG,
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	drawSVGSHA := drawingNode.SidecarObjectID(vault.SidecarPreviewSVG)

	degradedSchemaRec, err := v.StoreBlobObject(ctx, "degraded.drawing.json", "application/json", []byte(`{"schemaVersion":1,"elements":[],"edges":[]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject degradedSchema: %v", err)
	}
	degradedDrawingNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeDrawing,
		Title:    "Degraded Drawing",
		ParentID: &subFolder.ID,
		Payload: &vault.ObjectRef{
			ObjectID: degradedSchemaRec.SHA256,
			Filename: "degraded.drawing.json",
			MimeType: "application/json",
			ByteSize: degradedSchemaRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode degradedDrawingNode: %v", err)
	}

	// 6. PDF document with annotations sidecar.
	pdfBytes := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	pdfRec, err := v.StoreBlobObject(ctx, "spec.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject pdf: %v", err)
	}
	annJSON := `{"version":"1.0","annotations":[{"id":"ann-e2e-1","pageIndex":0,"type":"highlight","metadata":{"createdAt":100,"updatedAt":200,"content":"` + pdfHighlightTok + `"},"commentThread":{"id":"ann-e2e-1","targetAnnotationId":"ann-e2e-1","comments":[{"id":"cmt-1","authorId":"u1","authorName":"Reviewer","content":{"text":"` + pdfCommentTok + `"},"createdAt":101,"updatedAt":201}]}}]}`
	annRec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(annJSON))
	if err != nil {
		t.Fatalf("StoreBlobObject pdf annotations: %v", err)
	}
	pdfNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		Title:    "Design Spec PDF",
		ParentID: &subFolder.ID,
		Tags:     []string{"PDF"},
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
		t.Fatalf("CreateNode pdfNode: %v", err)
	}

	// 7. Plain text file (with extracted text excerpt) and unknown doc_type node.
	textBytes := []byte(textExcerptTok + "\nSecond line for search excerpt verification.")
	textRec, err := v.StoreBlobObject(ctx, "notes.txt", "text/plain", textBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject textFile: %v", err)
	}
	textFileNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		Title:    "Release Notes",
		ParentID: &rootFolder.ID,
		Payload: &vault.ObjectRef{
			ObjectID: textRec.SHA256,
			Filename: "notes.txt",
			MimeType: "text/plain",
			ByteSize: textRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode textFileNode: %v", err)
	}

	unknownBytes := []byte(`{"version":2,"nodes":[{"id":"r","label":"MindmapRoot"}]}`)
	unknownRec, err := v.StoreBlobObject(ctx, "map.mindmap.json", "application/vnd.example.mindmap+json", unknownBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject unknownDoc: %v", err)
	}
	unknownDocNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocType("mindmap.v1"),
		Title:    "Custom Mindmap",
		ParentID: &rootFolder.ID,
		Payload: &vault.ObjectRef{
			ObjectID: unknownRec.SHA256,
			Filename: "map.mindmap.json",
			MimeType: "application/vnd.example.mindmap+json",
			ByteSize: unknownRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode unknownDocNode: %v", err)
	}

	// 8. Node referencing a locally missing object (simulates deferred Lazy Object Fetch target).
	missingBytes := []byte("this object will be evicted locally before publish")
	missingRec, err := v.StoreBlobObject(ctx, "deferred.bin", "application/octet-stream", missingBytes)
	if err != nil {
		t.Fatalf("StoreBlobObject missingObj: %v", err)
	}
	missingObjNode, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		Title:    "Deferred Binary",
		ParentID: &rootFolder.ID,
		Payload: &vault.ObjectRef{
			ObjectID: missingRec.SHA256,
			Filename: "deferred.bin",
			MimeType: "application/octet-stream",
			ByteSize: missingRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode missingObjNode: %v", err)
	}
	if _, err := v.RemoveObject(ctx, missingRec.SHA256); err != nil {
		t.Fatalf("RemoveObject missingObj: %v", err)
	}

	// 9. Removable doc for incremental cleanup assertion (#5).
	removableDoc, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    "Temporary Page",
		ParentID: &rootFolder.ID,
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": float64(1),
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"id":      "tmp_p1",
					"content": []any{map[string]any{"type": "text", "text": "Remove me before second publish."}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode removableDoc: %v", err)
	}

	if err := a.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	return &publishE2EFixture{
		app:                 a,
		vault:               v,
		rootFolder:          rootFolder,
		subFolder:           subFolder,
		kdocNode:            kdocNode,
		kdocChildNode:       kdocChildNode,
		mdNode:              mdNode,
		drawingNode:         drawingNode,
		degradedDrawingNode: degradedDrawingNode,
		pdfNode:             pdfNode,
		textFileNode:        textFileNode,
		unknownDocNode:      unknownDocNode,
		missingObjNode:      missingObjNode,
		removableDoc:        removableDoc,
		privateFolder:       privateFolder,
		privateNode:         privateNode,
		privateChildNode:    privateChildNode,
		trashedNode:         trashedNode,
		kdocImgSHA:          kdocImgRec.SHA256,
		mdImgSHA:            mdImgRec.SHA256,
		embSVGSHA:           embSVGSHA,
		drawSVGSHA:          drawSVGSHA,
		pdfSHA:              pdfRec.SHA256,
		pdfAnnSHA:           annRec.SHA256,
		privateImgSHA:       privateImgRec.SHA256,
		trashedImgSHA:       trashedImgRec.SHA256,
		missingObjSHA:       missingRec.SHA256,
		mdSec2Anchor:        mdSec2Anchor,
		pdfBodyToken:        pdfBodyToken,
		pdfHighlightTok:     pdfHighlightTok,
		pdfCommentTok:       pdfCommentTok,
		textExcerptTok:      textExcerptTok,
	}
}

func TestPublishE2E_ComprehensiveVaultAndSubpathHTTP(t *testing.T) {
	ctx := context.Background()
	fx := setupPublishE2EFixture(t)

	// Confirm WebDAV is not configured so missing object falls back to warning.
	if fx.app.SyncStatus().Configured {
		t.Fatalf("expected WebDAV not configured in E2E fixture")
	}

	fullOut := filepath.Join(t.TempDir(), "full-site")
	baseCfg := sitepublish.DefaultPublishConfig()
	baseCfg.Title = "E2E Knowledge Site"
	baseCfg.Subtitle = "Comprehensive verification vault"
	baseCfg.ExcludeTags = []string{"private", "draft"}
	baseCfg.IncludePDFAnnotations = true

	// --- Publish 1: Full Vault with PDF annotations enabled ---
	report, err := fx.app.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    baseCfg,
		OutputDir: fullOut,
	}, nil)
	if err != nil {
		t.Fatalf("full publish: %v", err)
	}

	// Assertion 1a: Full vault publish includes expected docs, folders, and markdown/kdoc fidelity.
	siteData := readE2EJSON[sitepublish.SiteData](t, filepath.Join(fullOut, "data", "site.json"))
	if report.DocCount != 10 || siteData.Stats.DocCount != 10 {
		t.Fatalf("full publish doc_count=%d (site=%d), want 10", report.DocCount, siteData.Stats.DocCount)
	}
	if !siteData.HasPDF || !report.HasPDF {
		t.Fatalf("expected HasPDF=true on full publish")
	}
	// Verify markdown conversion rules: frontmatter stripped, top-level H1 kept, mygo://asset normalized, sec_2 mapped.
	mdPayload := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.mdNode.ID+".json"))
	rawMDJSON, _ := os.ReadFile(filepath.Join(fullOut, "data", "docs", fx.mdNode.ID+".json"))
	if strings.Contains(string(rawMDJSON), "YAML_HEADER_SHOULD_STRIP") {
		t.Fatalf("markdown YAML frontmatter leaked into doc payload")
	}
	if mdPayload.Assets[fx.mdImgSHA].URL != "./assets/"+fx.mdImgSHA+".png" {
		t.Fatalf("markdown mygo://asset image not normalized/exported: %+v", mdPayload.Assets)
	}
	if mdPayload.MarkdownAnchors[fx.mdSec2Anchor] == "" {
		t.Fatalf("expected markdown_anchors[%q] to map to a block ID, got %+v", fx.mdSec2Anchor, mdPayload.MarkdownAnchors)
	}
	if !kdocHasHeadingLevel(mdPayload.Body, 1, "Markdown Top Heading") {
		t.Fatalf("expected converted markdown to retain top-level H1, body=%+v", mdPayload.Body)
	}
	// Verify kdoc embedded drawing SVG sidecar, standalone drawing, degraded drawing, plain text file, unknown doc_type.
	kdocPayload := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.kdocNode.ID+".json"))
	if kdocPayload.Assets[fx.kdocImgSHA].URL != "./assets/"+fx.kdocImgSHA+".png" {
		t.Fatalf("kdoc inline image missing: %+v", kdocPayload.Assets)
	}
	if kdocPayload.Drawings["drw_embed_e2e#1"].SVGURL != "./assets/"+fx.embSVGSHA+".svg" {
		t.Fatalf("kdoc embedded drawing SVG missing: %+v", kdocPayload.Drawings)
	}
	drawPayload := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.drawingNode.ID+".json"))
	if drawPayload.Drawings[fx.drawingNode.ID].SVGURL != "./assets/"+fx.drawSVGSHA+".svg" {
		t.Fatalf("standalone drawing SVG missing: %+v", drawPayload.Drawings)
	}
	degradedPayload := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.degradedDrawingNode.ID+".json"))
	if !degradedPayload.Degraded || !degradedPayload.Drawings[fx.degradedDrawingNode.ID].Missing {
		t.Fatalf("expected degraded drawing payload, got %+v", degradedPayload)
	}
	txtPayload := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.textFileNode.ID+".json"))
	if txtPayload.File == nil || !strings.Contains(txtPayload.File.Excerpt, fx.textExcerptTok) {
		t.Fatalf("expected text file excerpt containing %q, got %+v", fx.textExcerptTok, txtPayload.File)
	}
	unkPayload := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.unknownDocNode.ID+".json"))
	if unkPayload.File == nil || unkPayload.File.DocType != "mindmap.v1" || unkPayload.File.URL == "" {
		t.Fatalf("expected unknown doc_type exported as generic file card, got %+v", unkPayload.File)
	}
	// Full publish with include_pdf_annotations=true includes annotations sidecar & comment text in search.json.
	pdfPayloadFull := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(fullOut, "data", "docs", fx.pdfNode.ID+".json"))
	if pdfPayloadFull.PDF == nil || !pdfPayloadFull.PDF.HasAnnotations || pdfPayloadFull.PDF.AnnotationsURL != "./assets/"+fx.pdfAnnSHA+".json" {
		t.Fatalf("expected PDF annotations exported when enabled, got %+v", pdfPayloadFull.PDF)
	}
	searchFullBytes, _ := os.ReadFile(filepath.Join(fullOut, "data", "search.json"))
	if !strings.Contains(string(searchFullBytes), fx.pdfBodyToken) || !strings.Contains(string(searchFullBytes), fx.pdfCommentTok) {
		t.Fatalf("expected search.json to include PDF body and comments when include_pdf_annotations=true")
	}

	// Assertion 1b: Pure Folder subtree unwraps wrapper folder so direct children become top-level.
	folderOut := filepath.Join(t.TempDir(), "folder-subtree")
	folderCfg := baseCfg
	folderCfg.RootNodeID = fx.subFolder.ID
	folderReport, err := fx.app.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    folderCfg,
		OutputDir: folderOut,
	}, nil)
	if err != nil {
		t.Fatalf("pure folder subtree publish: %v", err)
	}
	folderSite := readE2EJSON[sitepublish.SiteData](t, filepath.Join(folderOut, "data", "site.json"))
	topIDs := nodeIDs(folderSite.Tree)
	if slices.Contains(topIDs, fx.subFolder.ID) {
		t.Fatalf("expected pure folder %s to be unwrapped, top tree=%v", fx.subFolder.ID, topIDs)
	}
	for _, wantTop := range []string{fx.kdocNode.ID, fx.mdNode.ID, fx.drawingNode.ID, fx.degradedDrawingNode.ID, fx.pdfNode.ID} {
		if !slices.Contains(topIDs, wantTop) {
			t.Fatalf("expected %s at top level of unwrapped pure folder tree, got %v", wantTop, topIDs)
		}
	}
	if folderReport.DocCount != 6 { // kdoc + kdocChild + md + drawing + degradedDrawing + pdf
		t.Fatalf("folder subtree doc_count=%d, want 6", folderReport.DocCount)
	}

	// Assertion 1c: Page-as-Folder subtree keeps root node at top and selects it as default home.
	pafOut := filepath.Join(t.TempDir(), "paf-subtree")
	pafCfg := baseCfg
	pafCfg.RootNodeID = fx.kdocNode.ID
	pafReport, err := fx.app.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    pafCfg,
		OutputDir: pafOut,
	}, nil)
	if err != nil {
		t.Fatalf("page-as-folder subtree publish: %v", err)
	}
	pafSite := readE2EJSON[sitepublish.SiteData](t, filepath.Join(pafOut, "data", "site.json"))
	if len(pafSite.Tree) != 1 || pafSite.Tree[0].ID != fx.kdocNode.ID || !pafSite.Tree[0].IsPageAsFolder {
		t.Fatalf("expected single Page-as-Folder top node %s, got %+v", fx.kdocNode.ID, pafSite.Tree)
	}
	if pafSite.HomeNodeID != fx.kdocNode.ID || pafSite.HomeIsOverview || pafReport.HomeNodeID != fx.kdocNode.ID {
		t.Fatalf("expected Page-as-Folder node as default home, got site=%q overview=%v", pafSite.HomeNodeID, pafSite.HomeIsOverview)
	}
	if pafReport.DocCount != 2 {
		t.Fatalf("paf subtree doc_count=%d, want 2", pafReport.DocCount)
	}

	// Assertion 4a: Subtree without PDF skips pdfjs/.
	if pafReport.HasPDF || pafSite.HasPDF {
		t.Fatalf("expected HasPDF=false for Page-as-Folder subtree without PDF")
	}
	if _, err := os.Stat(filepath.Join(pafOut, "pdfjs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected pdfjs/ absent when HasPDF=false, err=%v", err)
	}

	// Assertion 2: include_pdf_annotations == false omits annotations sidecar and comment text from search.json.
	noAnnOut := filepath.Join(t.TempDir(), "no-pdf-ann")
	noAnnCfg := baseCfg
	noAnnCfg.IncludePDFAnnotations = false
	if _, err := fx.app.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    noAnnCfg,
		OutputDir: noAnnOut,
	}, nil); err != nil {
		t.Fatalf("publish without pdf annotations: %v", err)
	}
	noAnnPDF := readE2EJSON[sitepublish.DocPayload](t, filepath.Join(noAnnOut, "data", "docs", fx.pdfNode.ID+".json"))
	if noAnnPDF.PDF == nil || noAnnPDF.PDF.HasAnnotations || noAnnPDF.PDF.AnnotationsURL != "" {
		t.Fatalf("expected no annotations URL/flag when disabled, got %+v", noAnnPDF.PDF)
	}
	if _, err := os.Stat(filepath.Join(noAnnOut, "assets", fx.pdfAnnSHA+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected annotations asset absent when disabled, err=%v", err)
	}
	noAnnSearchBytes, err := os.ReadFile(filepath.Join(noAnnOut, "data", "search.json"))
	if err != nil {
		t.Fatalf("read no-ann search.json: %v", err)
	}
	noAnnSearch := string(noAnnSearchBytes)
	if !strings.Contains(noAnnSearch, fx.pdfBodyToken) {
		t.Fatalf("expected PDF body text preserved in search.json when annotations disabled")
	}
	for _, secret := range []string{fx.pdfHighlightTok, fx.pdfCommentTok, fx.pdfAnnSHA} {
		if strings.Contains(noAnnSearch, secret) {
			t.Fatalf("PDF annotation secret %q leaked into search.json", secret)
		}
	}

	// Assertion 3: Zero leakage of excluded tags and trashed nodes across site.json, docs/*.json, search.json, assets/,
	// plus broken-link sanitization degrading links to plain text.
	leakTokens := []string{
		fx.privateFolder.ID,
		fx.privateNode.ID,
		fx.privateChildNode.ID,
		fx.trashedNode.ID,
		fx.privateImgSHA,
		fx.trashedImgSHA,
		"SECRET_PRIVATE_FOLDER_TITLE",
		"SECRET_PRIVATE_DOC_TITLE",
		"SECRET_PRIVATE_DOC_BODY_TOKEN",
		"SECRET_PRIVATE_IMG_ALT",
		"SECRET_PRIVATE_CHILD_TITLE",
		"SECRET_PRIVATE_CHILD_BODY_TOKEN",
		"SECRET_TRASHED_DOC_TITLE",
		"SECRET_TRASHED_DOC_BODY_TOKEN",
		"SECRET_TRASHED_IMG_ALT",
	}
	assertNoLeaksInDir(t, fullOut, leakTokens)
	// Confirm valid internal link to markdown sec_2 survived while private/trashed links were stripped.
	if len(kdocPayload.Outlinks) != 1 || kdocPayload.Outlinks[0].NodeID != fx.mdNode.ID || kdocPayload.Outlinks[0].BlockID != fx.mdSec2Anchor {
		t.Fatalf("expected only valid outlink to markdown %s#%s, got %+v", fx.mdNode.ID, fx.mdSec2Anchor, kdocPayload.Outlinks)
	}
	if !kdocHasPlainTextWithoutLinkMark(kdocPayload.Body, "plain private link text") ||
		!kdocHasPlainTextWithoutLinkMark(kdocPayload.Body, "plain trashed link text") {
		t.Fatalf("expected links to excluded/trashed nodes degraded to plain text without documentLink mark")
	}

	// Assertion 4b: Full publish with PDF contains read-only pdfjs/ and excludes pdf_tools_bg.wasm.
	for _, rel := range []string{"pdfjs/pdf.worker.min.mjs"} {
		if _, err := os.Stat(filepath.Join(fullOut, rel)); err != nil {
			t.Fatalf("expected %s in full publish output: %v", rel, err)
		}
	}
	for _, dir := range []string{"pdfjs/cmaps", "pdfjs/standard_fonts"} {
		entries, err := os.ReadDir(filepath.Join(fullOut, dir))
		if err != nil || len(entries) == 0 {
			t.Fatalf("expected non-empty %s in full publish output, err=%v", dir, err)
		}
	}
	if err := filepath.WalkDir(fullOut, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(d.Name(), "pdf_tools_bg.wasm") {
			t.Fatalf("forbidden wasm asset found in output: %s", p)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk output dir: %v", err)
	}

	// Assertion 6: Missing object without WebDAV does not abort publish and appears in PublishReport.Warnings.
	foundMissingWarn := false
	for _, w := range report.Warnings {
		if w.NodeID == fx.missingObjNode.ID && w.ObjectID == fx.missingObjSHA && w.Kind == "missing_object" {
			foundMissingWarn = true
		}
	}
	if !foundMissingWarn {
		t.Fatalf("expected missing_object warning for node=%s obj=%s, got %+v", fx.missingObjNode.ID, fx.missingObjSHA, report.Warnings)
	}
	foundDrwWarn := false
	for _, w := range report.Warnings {
		if w.NodeID == fx.degradedDrawingNode.ID && w.Kind == "drawing_preview_missing" {
			foundDrwWarn = true
		}
	}
	if !foundDrwWarn {
		t.Fatalf("expected drawing_preview_missing warning for %s, got %+v", fx.degradedDrawingNode.ID, report.Warnings)
	}

	// Assertion 7: Serve published output under subpath /docs-site/ via net/http and verify HTTP 200 & zero root-path leaks.
	verifySubpathHTTP(t, fullOut, "/docs-site/")

	// Assertion 5: Incremental re-publish removes deleted doc from data/docs/ and manifest while preserving .git and CNAME.
	if err := os.MkdirAll(filepath.Join(fullOut, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	gitHeadContent := "ref: refs/heads/gh-pages\n"
	cnameContent := "docs.example.com\n"
	if err := os.WriteFile(filepath.Join(fullOut, ".git", "HEAD"), []byte(gitHeadContent), 0o644); err != nil {
		t.Fatalf("write .git/HEAD: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fullOut, "CNAME"), []byte(cnameContent), 0o644); err != nil {
		t.Fatalf("write CNAME: %v", err)
	}
	oldDocRel := "data/docs/" + fx.removableDoc.ID + ".json"
	if _, err := os.Stat(filepath.Join(fullOut, oldDocRel)); err != nil {
		t.Fatalf("expected %s to exist before deletion", oldDocRel)
	}

	if _, err := fx.vault.DeleteNode(ctx, fx.removableDoc.ID); err != nil {
		t.Fatalf("DeleteNode removableDoc: %v", err)
	}
	report2, err := fx.app.PublishStaticSite(ctx, app.PublishStaticSiteOptions{
		Config:    baseCfg,
		OutputDir: fullOut,
	}, nil)
	if err != nil {
		t.Fatalf("re-publish after delete: %v", err)
	}
	if report2.DocCount != 9 {
		t.Fatalf("re-publish doc_count=%d, want 9", report2.DocCount)
	}
	if !slices.Contains(report2.RemovedFiles, oldDocRel) {
		t.Fatalf("expected %s in RemovedFiles, got %v", oldDocRel, report2.RemovedFiles)
	}
	if _, err := os.Stat(filepath.Join(fullOut, oldDocRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected deleted doc %s removed from disk, err=%v", oldDocRel, err)
	}
	manifest := readE2EJSON[sitepublish.Manifest](t, filepath.Join(fullOut, sitepublish.ManifestFilename))
	if slices.Contains(manifest.Files, oldDocRel) {
		t.Fatalf("expected deleted doc %s removed from manifest", oldDocRel)
	}
	if got, err := os.ReadFile(filepath.Join(fullOut, ".git", "HEAD")); err != nil || string(got) != gitHeadContent {
		t.Fatalf(".git/HEAD altered or deleted: got=%q err=%v", string(got), err)
	}
	if got, err := os.ReadFile(filepath.Join(fullOut, "CNAME")); err != nil || string(got) != cnameContent {
		t.Fatalf("CNAME altered or deleted: got=%q err=%v", string(got), err)
	}
}

func verifySubpathHTTP(t *testing.T, outDir, mountPath string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(mountPath, http.StripPrefix(mountPath, http.FileServer(http.Dir(outDir))))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	baseURL, err := url.Parse(srv.URL + mountPath)
	if err != nil {
		t.Fatalf("parse baseURL: %v", err)
	}
	client := srv.Client()

	httpGet := func(targetURL string) (int, []byte) {
		t.Helper()
		resp, err := client.Get(targetURL)
		if err != nil {
			t.Fatalf("GET %s: %v", targetURL, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body %s: %v", targetURL, err)
		}
		return resp.StatusCode, body
	}

	// 1. Fetch index.html at subpath root and verify all HTML asset refs are relative & return 200.
	code, indexBytes := httpGet(baseURL.String())
	if code != http.StatusOK {
		t.Fatalf("GET %s = HTTP %d, want 200", baseURL.String(), code)
	}
	indexHTML := string(indexBytes)
	attrRe := regexp.MustCompile(`\b(?:src|href)="([^"]+)"`)
	matches := attrRe.FindAllStringSubmatch(indexHTML, -1)
	if len(matches) == 0 {
		t.Fatalf("expected relative src/href references in index.html:\n%s", indexHTML)
	}
	for _, m := range matches {
		ref := m[1]
		if strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
			t.Fatalf("index.html leaked absolute root path %q", ref)
		}
		if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "#") || strings.HasPrefix(ref, "data:") {
			continue
		}
		u, err := baseURL.Parse(ref)
		if err != nil {
			t.Fatalf("invalid relative ref %q in index.html: %v", ref, err)
		}
		if !strings.HasPrefix(u.Path, mountPath) {
			t.Fatalf("relative ref %q escaped subpath %q -> %q", ref, mountPath, u.Path)
		}
		if st, _ := httpGet(u.String()); st != http.StatusOK {
			t.Fatalf("GET %s (from index.html ref %q) = HTTP %d, want 200", u.String(), ref, st)
		}
	}

	// 2. Verify data/site.json, data/search.json, and no root-path leaks in JSON files.
	rootLeakPatterns := []string{`"/app/`, `"/data/`, `"/assets/`, `"/pdfjs/`, `src="/`, `href="/`}
	siteCode, siteBytes := httpGet(baseURL.String() + "data/site.json")
	if siteCode != http.StatusOK {
		t.Fatalf("GET data/site.json = HTTP %d, want 200", siteCode)
	}
	for _, pat := range rootLeakPatterns {
		if strings.Contains(string(siteBytes), pat) {
			t.Fatalf("data/site.json leaked absolute root path pattern %q", pat)
		}
	}
	searchCode, searchBytes := httpGet(baseURL.String() + "data/search.json")
	if searchCode != http.StatusOK {
		t.Fatalf("GET data/search.json = HTTP %d, want 200", searchCode)
	}
	for _, pat := range rootLeakPatterns {
		if strings.Contains(string(searchBytes), pat) {
			t.Fatalf("data/search.json leaked absolute root path pattern %q", pat)
		}
	}

	// 3. Verify every CSS url(...) reference under app/ is relative (no url(/...)) and resolves to 200 under subpath.
	cssURLRe := regexp.MustCompile(`url\(([^)]+)\)`)
	for _, dir := range []string{"app", "data/docs", "assets", "pdfjs"} {
		absDir := filepath.Join(outDir, filepath.FromSlash(dir))
		if err := filepath.WalkDir(absDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(outDir, p)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			fileURL := baseURL.String() + relSlash
			st, body := httpGet(fileURL)
			if st != http.StatusOK {
				t.Fatalf("GET %s = HTTP %d, want 200", fileURL, st)
			}
			if dir == "data/docs" {
				for _, pat := range rootLeakPatterns {
					if strings.Contains(string(body), pat) {
						t.Fatalf("%s leaked absolute root path pattern %q", relSlash, pat)
					}
				}
			}
			if dir == "app" && strings.HasSuffix(relSlash, ".css") {
				cssBase, _ := url.Parse(fileURL)
				for _, cm := range cssURLRe.FindAllStringSubmatch(string(body), -1) {
					raw := strings.Trim(strings.TrimSpace(cm[1]), `"'`)
					if raw == "" || strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
						continue
					}
					if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
						t.Fatalf("CSS %s leaked absolute root path url(%s)", relSlash, raw)
					}
					resolved, err := cssBase.Parse(raw)
					if err != nil {
						t.Fatalf("invalid CSS url(%s) in %s: %v", raw, relSlash, err)
					}
					if !strings.HasPrefix(resolved.Path, mountPath) {
						t.Fatalf("CSS url(%s) in %s escaped subpath %q -> %q", raw, relSlash, mountPath, resolved.Path)
					}
					if path.Ext(resolved.Path) != "" {
						if cst, _ := httpGet(resolved.String()); cst != http.StatusOK {
							t.Fatalf("GET %s (from CSS %s) = HTTP %d, want 200", resolved.String(), relSlash, cst)
						}
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}

func assertNoLeaksInDir(t *testing.T, outDir string, forbidden []string) {
	t.Helper()
	var filesToCheck []string
	for _, rel := range []string{"data/site.json", "data/search.json"} {
		filesToCheck = append(filesToCheck, filepath.Join(outDir, filepath.FromSlash(rel)))
	}
	docsEntries, err := os.ReadDir(filepath.Join(outDir, "data", "docs"))
	if err != nil {
		t.Fatalf("read data/docs: %v", err)
	}
	for _, e := range docsEntries {
		if !e.IsDir() {
			filesToCheck = append(filesToCheck, filepath.Join(outDir, "data", "docs", e.Name()))
		}
	}
	for _, p := range filesToCheck {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		text := string(raw)
		for _, tok := range forbidden {
			if strings.Contains(text, tok) {
				t.Fatalf("leak detected: %q appeared in %s", tok, p)
			}
		}
	}
	assetsEntries, err := os.ReadDir(filepath.Join(outDir, "assets"))
	if err != nil {
		t.Fatalf("read assets/: %v", err)
	}
	for _, e := range assetsEntries {
		for _, tok := range forbidden {
			if strings.Contains(e.Name(), tok) {
				t.Fatalf("leak detected: forbidden asset %q present in assets/", e.Name())
			}
		}
	}
}

func readE2EJSON[T any](t *testing.T, filePath string) T {
	t.Helper()
	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read %s: %v", filePath, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", filePath, err)
	}
	return out
}

func nodeIDs(nodes []sitepublish.SiteNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.ID)
	}
	return out
}

func kdocHasHeadingLevel(body map[string]any, wantLevel int, wantText string) bool {
	content, _ := body["content"].([]any)
	for _, raw := range content {
		blk, ok := raw.(map[string]any)
		if !ok || blk["type"] != "heading" {
			continue
		}
		attrs, _ := blk["attrs"].(map[string]any)
		lv, _ := attrs["level"].(float64)
		if int(lv) != wantLevel {
			continue
		}
		if strings.Contains(kdocBlockText(blk), wantText) {
			return true
		}
	}
	return false
}

func kdocHasPlainTextWithoutLinkMark(body map[string]any, wantText string) bool {
	found := false
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if n == nil || found {
			return
		}
		if typ, _ := n["type"].(string); typ == "text" {
			if txt, _ := n["text"].(string); txt == wantText {
				hasLink := false
				if marks, ok := n["marks"].([]any); ok {
					for _, rm := range marks {
						if m, ok := rm.(map[string]any); ok && m["type"] == "documentLink" {
							hasLink = true
						}
					}
				}
				if !hasLink {
					found = true
				}
				return
			}
		}
		if content, ok := n["content"].([]any); ok {
			for _, item := range content {
				if child, ok := item.(map[string]any); ok {
					walk(child)
				}
			}
		}
	}
	walk(body)
	return found
}

func kdocBlockText(n map[string]any) string {
	var b strings.Builder
	var walk func(node map[string]any)
	walk = func(node map[string]any) {
		if node == nil {
			return
		}
		if t, _ := node["type"].(string); t == "text" {
			if s, _ := node["text"].(string); s != "" {
				b.WriteString(s)
			}
			return
		}
		if content, ok := node["content"].([]any); ok {
			for _, item := range content {
				if child, ok := item.(map[string]any); ok {
					walk(child)
				}
			}
		}
	}
	walk(n)
	return b.String()
}
