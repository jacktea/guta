package kdocadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jacktea/gota/internal/vault"
	kdocadapter "github.com/jacktea/gota/internal/vault/adapters/kdoc"
)

func TestCanonicalizeAndValidate(t *testing.T) {
	a := []byte(`{"version":1,"type":"document","content":[],"schema":"kdoc"}`)
	b := []byte(`{"content":[],"schema":"kdoc","type":"document","version":1}`)
	canA, err := kdocadapter.CanonicalizeAndValidate(a)
	if err != nil {
		t.Fatalf("CanonicalizeAndValidate(a): %v", err)
	}
	canB, err := kdocadapter.CanonicalizeAndValidate(b)
	if err != nil {
		t.Fatalf("CanonicalizeAndValidate(b): %v", err)
	}
	if string(canA) != string(canB) {
		t.Fatalf("canonical outputs differ:\n%s\n%s", canA, canB)
	}

	// Schema violation returns *vault.ValidationError wrapping ErrInvalidDocument.
	bad := []byte(`{"schema":"kdoc","version":1,"type":"document","content":[{"type":"unknownBlock","id":"bad"}]}`)
	_, err = kdocadapter.CanonicalizeAndValidate(bad)
	if !errors.Is(err, vault.ErrInvalidDocument) {
		t.Fatalf("err = %v, want ErrInvalidDocument", err)
	}
	var ve *vault.ValidationError
	if !errors.As(err, &ve) || len(ve.Issues) == 0 {
		t.Fatalf("expected *vault.ValidationError with issues, got %T %v", err, err)
	}

	// Corrupt JSON / null / empty rejected.
	for name, raw := range map[string][]byte{
		"empty":   nil,
		"null":    []byte("null"),
		"corrupt": []byte("{not-json"),
		"array":   []byte("[]"),
	} {
		if _, err := kdocadapter.CanonicalizeAndValidate(raw); !errors.Is(err, vault.ErrInvalidDocument) {
			t.Fatalf("%s: err = %v, want ErrInvalidDocument", name, err)
		}
	}
}

func TestScanInlineObjectIDsAndCorruptRejection(t *testing.T) {
	imgSHA := strings.Repeat("a", 64)
	uriSHA := strings.Repeat("b", 64)
	attSHA := strings.Repeat("c", 64)
	doc := map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "image",
				"id":   "img1",
				"attrs": map[string]any{
					"assetId": strings.ToUpper(imgSHA),
					"altText": "diagram",
				},
			},
			map[string]any{
				"type": "attachment",
				"id":   "att1",
				"attrs": map[string]any{
					"assetId": attSHA,
				},
			},
			map[string]any{
				"type": "paragraph",
				"id":   "p1",
				"content": []any{
					map[string]any{
						"type": "text",
						"text": "see kdoc://asset/" + uriSHA,
					},
				},
			},
		},
	}
	raw, _ := json.Marshal(doc)
	got, err := kdocadapter.ScanInlineObjectIDs(raw)
	if err != nil {
		t.Fatalf("ScanInlineObjectIDs: %v", err)
	}
	want := []string{imgSHA, uriSHA, attSHA}
	if !slices.Equal(got, want) {
		t.Fatalf("ScanInlineObjectIDs = %v, want %v", got, want)
	}

	// Corrupt payloads must return an error so GC marks Unsafe=true.
	for name, bad := range map[string][]byte{
		"empty":   nil,
		"corrupt": []byte("{truncated"),
		"null":    []byte("null"),
	} {
		if _, err := kdocadapter.ScanInlineObjectIDs(bad); err == nil {
			t.Fatalf("%s: expected error for corrupt kdoc payload", name)
		}
	}
}

func TestExtractorIndexesBlocksLinksDrawingTextAndEmbeddedObjects(t *testing.T) {
	ctx := context.Background()
	v, err := vault.CreateVault(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer v.Close()

	target, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Target",
		Kdoc:  vault.EmptyDocument(),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(target): %v", err)
	}

	uriObj, err := v.StoreBlobObject(ctx, "ref.txt", "text/plain", []byte("uri object"))
	if err != nil {
		t.Fatalf("StoreBlobObject(uriObj): %v", err)
	}
	imgObj, err := v.StoreBlobObject(ctx, "pic.txt", "text/plain", []byte("img object"))
	if err != nil {
		t.Fatalf("StoreBlobObject(imgObj): %v", err)
	}
	drwSchema := []byte(`{"schemaVersion":1,"settings":{"background":"#fff","grid":{"visible":true,"size":10,"color":"#eee","snap":false}},"elements":[{"id":"t1","type":"text","x":0,"y":0,"width":120,"height":40,"text":"EmbeddedDiagramNeedle"}],"edges":[]}`)
	drwSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="40" viewBox="0 0 120 40"></svg>`)

	host, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Host",
		Kdoc: map[string]any{
			"schema":  "kdoc",
			"version": 1,
			"type":    "document",
			"content": []any{
				map[string]any{
					"type":    "heading",
					"id":      "h1",
					"attrs":   map[string]any{"level": 1},
					"content": []any{map[string]any{"type": "text", "text": "Architecture"}},
				},
				map[string]any{
					"type": "paragraph",
					"id":   "p1",
					"content": []any{
						map[string]any{
							"type": "text",
							"text": "See link kdoc://asset/" + uriObj.SHA256,
							"marks": []any{
								map[string]any{
									"type": "documentLink",
									"attrs": map[string]any{
										"occurrenceId": "occ_1",
										"documentId":   target.ID,
										"blockId":      "b1",
									},
								},
							},
						},
					},
				},
				map[string]any{
					"type": "image",
					"id":   "img1",
					"attrs": map[string]any{
						"assetId": imgObj.SHA256,
						"altText": "diagram alt",
					},
				},
				map[string]any{
					"type": "drawingBlock",
					"id":   "d1",
					"attrs": map[string]any{
						"drawingId": "drw_arch",
						"version":   1,
						"title":     "System Flow",
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(host): %v", err)
	}
	host, drwRec, err := v.SaveEmbeddedDrawing(ctx, host.ID, vault.EmbeddedDrawingInput{
		DrawingID:  "drw_arch",
		Version:    1,
		Title:      "System Flow",
		SchemaData: drwSchema,
		SVGData:    drwSVG,
	})
	if err != nil {
		t.Fatalf("SaveEmbeddedDrawing: %v", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}

	// Verify searchable blocks include heading and embedded drawing text overlay.
	for _, query := range []string{"Architecture", "EmbeddedDiagramNeedle"} {
		resp, err := v.Search(ctx, vault.SearchRequest{Query: query})
		if err != nil {
			t.Fatalf("Search(%q): %v", query, err)
		}
		if len(resp.Results) == 0 || resp.Results[0].DocID != host.ID {
			t.Fatalf("Search(%q) = %+v, want host %s", query, resp.Results, host.ID)
		}
	}

	// Verify backlinks extracted.
	links, err := v.GetDocumentLinks(ctx, target.ID)
	if err != nil {
		t.Fatalf("GetDocumentLinks: %v", err)
	}
	if len(links.Backlinks) != 1 || links.Backlinks[0].DocID != host.ID {
		t.Fatalf("Backlinks = %+v, want source %s", links.Backlinks, host.ID)
	}

	// Verify scan collects payload, image assetId, kdoc://asset/ URI, and embedded_drawing sidecars.
	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	if scan.Unsafe {
		t.Fatalf("unexpected unsafe scan: %v", scan.Warnings)
	}
	for name, sha := range map[string]string{
		"payload":   host.Payload.ObjectID,
		"uri_obj":   uriObj.SHA256,
		"img_obj":   imgObj.SHA256,
		"drwSchema": drwRec.Entry.SchemaObjectID,
		"drwSVG":    drwRec.Entry.SVGObjectID,
	} {
		if !scan.Referenced[sha] {
			t.Fatalf("%s object %s not protected by GC scan", name, sha)
		}
	}
}
