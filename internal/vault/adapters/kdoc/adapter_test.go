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
		"empty":    nil,
		"null":     []byte("null"),
		"corrupt":  []byte("{not-json"),
		"array":    []byte("[]"),
		"trailing": []byte(`{"schema":"kdoc","version":1,"type":"document","content":[]} trailing`),
	} {
		if _, err := kdocadapter.CanonicalizeAndValidate(raw); !errors.Is(err, vault.ErrInvalidDocument) {
			t.Fatalf("%s: err = %v, want ErrInvalidDocument", name, err)
		}
	}
}

func TestLargeIntegerPrecisionPreserved(t *testing.T) {
	// 1) DecodeJSONObjectUseNumber + CanonicalJSON preserves 64-bit integers verbatim
	//    (beyond float64's 2^53-1 safe range) and rejects trailing tokens.
	const bigInt = "9007199254740993" // 2^53 + 1; float64 would round to 9007199254740992
	const hugeInt = "1152921504606846983" // 1<<60 + 7
	raw := []byte(`{"big":` + bigInt + `,"huge":` + hugeInt + `}`)
	decoded, err := vault.DecodeJSONObjectUseNumber(raw)
	if err != nil {
		t.Fatalf("DecodeJSONObjectUseNumber: %v", err)
	}
	canonical, err := vault.CanonicalJSON(decoded)
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	want := `{"big":` + bigInt + `,"huge":` + hugeInt + `}`
	if string(canonical) != want {
		t.Fatalf("canonical = %s, want %s", canonical, want)
	}
	if _, err := vault.DecodeJSONObjectUseNumber([]byte(`{"big":1} {}`)); err == nil {
		t.Fatalf("expected trailing JSON error")
	}

	// 2) KDoc V1 max safe integer (9007199254740991) survives CanonicalizeAndValidate verbatim
	//    (no scientific notation), while 9007199254740993 is rejected by KDoc V1 maximum.
	kdocMax := []byte(`{"schema":"kdoc","version":1,"type":"document","content":[{"type":"orderedList","id":"ol1","attrs":{"start":9007199254740991},"content":[{"type":"listItem","id":"li1","content":[{"type":"paragraph","id":"p1","content":[]}]}]}]}`)
	canMax, err := kdocadapter.CanonicalizeAndValidate(kdocMax)
	if err != nil {
		t.Fatalf("CanonicalizeAndValidate(max safe int): %v", err)
	}
	if !strings.Contains(string(canMax), `"start":9007199254740991`) {
		t.Fatalf("canonical max safe int lost literal representation: %s", canMax)
	}
	kdocOver := []byte(`{"schema":"kdoc","version":1,"type":"document","content":[{"type":"orderedList","id":"ol1","attrs":{"start":9007199254740993},"content":[{"type":"listItem","id":"li1","content":[{"type":"paragraph","id":"p1","content":[]}]}]}]}`)
	if _, err := kdocadapter.CanonicalizeAndValidate(kdocOver); !errors.Is(err, vault.ErrInvalidDocument) {
		t.Fatalf("CanonicalizeAndValidate(over max): err = %v, want ErrInvalidDocument", err)
	}

	// 3) StoreKDocPayload passes the original map (without float64 downcasting) to the adapter.
	ctx := context.Background()
	v, err := vault.CreateVault(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer v.Close()
	if err := v.RegisterDocTypeAdapter(vault.DocTypeAdapter{
		DocType:             vault.DocTypeKDoc,
		HasInlineObjectRefs: true,
		DefaultFilename:     vault.KDocPayloadFilename,
		DefaultMimeType:     vault.KDocMimeType,
		DefaultExtension:    "json",
		CanonicalizeAndValidate: func(in []byte) ([]byte, error) {
			doc, derr := vault.DecodeJSONObjectUseNumber(in)
			if derr != nil {
				return nil, derr
			}
			return vault.CanonicalJSON(doc)
		},
	}); err != nil {
		t.Fatalf("RegisterDocTypeAdapter: %v", err)
	}
	ref, err := v.StoreKDocPayload(ctx, map[string]any{
		"schema":  "kdoc",
		"version": 1,
		"type":    "document",
		"content": []any{},
		"seq":     int64(1)<<60 + 7,
	})
	if err != nil {
		t.Fatalf("StoreKDocPayload: %v", err)
	}
	_, stored, err := v.ReadObjectBytes(ctx, ref.ObjectID)
	if err != nil {
		t.Fatalf("ReadObjectBytes: %v", err)
	}
	if !strings.Contains(string(stored), `"seq":`+hugeInt) {
		t.Fatalf("stored payload lost 64-bit integer precision: %s", stored)
	}
	reDecoded, err := vault.DecodeJSONObjectUseNumber(stored)
	if err != nil {
		t.Fatalf("DecodeJSONObjectUseNumber(stored): %v", err)
	}
	num, ok := reDecoded["seq"].(json.Number)
	if !ok || num.String() != hugeInt {
		t.Fatalf("decoded stored seq = %T(%v), want json.Number(%s)", reDecoded["seq"], reDecoded["seq"], hugeInt)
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
