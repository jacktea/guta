package vault_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jacktea/gota/internal/vault"
)

var validDrawingSchema = []byte(`{"schemaVersion":1,"elements":[{"id":"e1","text":"uniqueDrawingLabel Alpha"},{"id":"e2","label":"Second label"}],"edges":[]}`)
var validDrawingSVG = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="640" height="480" viewBox="0 0 640 480"><rect width="640" height="480" fill="#ffffff"/><text>Alpha</text></svg>`)
var validDrawingPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1}

func TestDrawingNodeDefaultSchemaIncludesSettings(t *testing.T) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(vault.DefaultDrawingSchemaJSON), &parsed); err != nil {
		t.Fatalf("unmarshal DefaultDrawingSchemaJSON: %v", err)
	}
	settings, ok := parsed["settings"].(map[string]any)
	if !ok || settings == nil {
		t.Fatalf("DefaultDrawingSchemaJSON missing settings object: %s", vault.DefaultDrawingSchemaJSON)
	}
	if _, ok := settings["background"].(string); !ok {
		t.Fatalf("DefaultDrawingSchemaJSON settings.background missing: %v", settings)
	}
	if _, ok := settings["grid"].(map[string]any); !ok {
		t.Fatalf("DefaultDrawingSchemaJSON settings.grid missing: %v", settings)
	}
}

func TestDrawingNodeSaveValidationPersistenceAndFTS(t *testing.T) {
	ctx := context.Background()
	v := newTestVault(t)

	// Invalid schema / unsafe SVG are rejected before creating a node.
	if _, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title: "Bad Schema", SchemaData: []byte(`{"version":1,"nodes":[]}`),
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("CreateDrawingNode(invalid schema) err = %v, want ErrInvalidDrawing", err)
	}
	if _, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title: "XSS SVG", SchemaData: validDrawingSchema,
		SVGData: []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`),
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("CreateDrawingNode(xss svg) err = %v, want ErrInvalidDrawing", err)
	}

	node, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title:      "Architecture",
		SchemaData: validDrawingSchema,
		SVGData:    validDrawingSVG,
		PNGData:    validDrawingPNG,
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	if node.EffectiveDocType() != vault.DocTypeDrawing || node.Blob == nil ||
		node.PreviewSVGAssetID == "" || node.PreviewPNGAssetID == "" ||
		node.WidthPx != 640 || node.HeightPx != 480 || node.Kdoc != nil {
		t.Fatalf("created drawing node = %+v", node)
	}
	if node.Blob.MimeType != vault.DrawingMimeType || !strings.HasSuffix(node.Blob.Filename, ".drawing.json") {
		t.Fatalf("drawing blob = %+v", node.Blob)
	}
	if node.ContentHash != vault.BlobContentHash(node.Blob.AssetID) {
		t.Fatalf("content_hash = %q", node.ContentHash)
	}
	refs := node.ReferencedAssetIDs()
	for _, sha := range []string{node.Blob.AssetID, node.PreviewSVGAssetID, node.PreviewPNGAssetID} {
		found := false
		for _, ref := range refs {
			if ref == sha {
				found = true
			}
		}
		if !found {
			t.Fatalf("ReferencedAssetIDs missing %s: %v", sha, refs)
		}
	}

	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	resp, err := v.Search(ctx, vault.SearchRequest{Query: "uniqueDrawingLabel"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, hit := range resp.Results {
		if hit.DocID == node.ID && hit.BlockID == "drawing_text" && hit.DocType == "drawing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("drawing_text FTS hit missing: %+v", resp.Results)
	}
	_, text, schema, err := v.ReadDrawingDocument(ctx, node.ID, true)
	if err != nil {
		t.Fatalf("ReadDrawingDocument: %v", err)
	}
	if !strings.Contains(text, "uniqueDrawingLabel") || schema == nil || schema["schemaVersion"] == nil {
		t.Fatalf("drawing read text=%q schema=%+v", text, schema)
	}

	// Save new revision validates and updates blob/previews/dimensions/rev/hash.
	newSchema := []byte(`{"schemaVersion":1,"elements":[{"id":"e1","text":"uniqueUpdatedDrawing Beta"}],"edges":[]}`)
	newSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200" viewBox="0 0 320 200"></svg>`)
	updated, err := v.SaveDrawingDocument(ctx, node.ID, vault.DrawingBundle{
		SchemaData: newSchema,
		SVGData:    newSVG,
		PNGData:    validDrawingPNG,
		WidthPx:    999,
		HeightPx:   999,
	})
	if err != nil {
		t.Fatalf("SaveDrawingDocument: %v", err)
	}
	if updated.Rev != node.Rev+1 || updated.Blob.AssetID == node.Blob.AssetID ||
		updated.PreviewSVGAssetID == node.PreviewSVGAssetID ||
		updated.WidthPx != 320 || updated.HeightPx != 200 {
		t.Fatalf("updated drawing = %+v", updated)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing after update: %v", err)
	}
	// Old text must be removed and new text indexed.
	oldResp, _ := v.Search(ctx, vault.SearchRequest{Query: "uniqueDrawingLabel"})
	for _, hit := range oldResp.Results {
		if hit.DocID == node.ID {
			t.Fatalf("old drawing text still indexed: %+v", hit)
		}
	}
	newResp, _ := v.Search(ctx, vault.SearchRequest{Query: "uniqueUpdatedDrawing"})
	newHit := false
	for _, hit := range newResp.Results {
		if hit.DocID == node.ID && hit.BlockID == "drawing_text" {
			newHit = true
		}
	}
	if !newHit {
		t.Fatalf("new drawing text not indexed: %+v", newResp.Results)
	}

	// Invalid updates leave the persisted revision untouched.
	before, _ := v.GetNode(ctx, node.ID)
	if _, err := v.SaveDrawingDocument(ctx, node.ID, vault.DrawingBundle{
		SchemaData: []byte(`{"schemaVersion":1,"elements":[]}`),
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("SaveDrawingDocument(invalid) err = %v", err)
	}
	if _, err := v.SaveDrawingDocument(ctx, node.ID, vault.DrawingBundle{
		SchemaData: validDrawingSchema,
		SVGData:    []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("SaveDrawingDocument(xss svg) err = %v", err)
	}
	after, _ := v.GetNode(ctx, node.ID)
	if after.Rev != before.Rev || after.Blob.AssetID != before.Blob.AssetID {
		t.Fatalf("invalid save mutated node: before=%+v after=%+v", before, after)
	}
}

func TestEmbeddedDrawingEnvelopePersistenceResolutionAndStandaloneCopy(t *testing.T) {
	ctx := context.Background()
	v := newTestVault(t)

	kdocBody := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Host"}}},
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{
				"drawingId": "drw_emb", "version": float64(1), "title": "Embedded Board", "width": float64(320),
			}},
		},
	}
	host, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, Title: "Host KDoc", Kdoc: kdocBody,
	})
	if err != nil {
		t.Fatalf("CreateNode(host): %v", err)
	}
	originalKdocHash := host.ContentHash
	originalKdocJSON, _ := json.Marshal(host.Kdoc)

	// Reject invalid schema/SVG without mutating host envelope.
	if _, _, err := v.SaveEmbeddedDrawing(ctx, host.ID, vault.EmbeddedDrawingInput{
		DrawingID: "drw_emb", SchemaData: []byte(`{"version":1}`),
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("SaveEmbeddedDrawing(invalid) err = %v", err)
	}
	if _, _, err := v.SaveEmbeddedDrawing(ctx, host.ID, vault.EmbeddedDrawingInput{
		DrawingID: "drw_emb", SchemaData: validDrawingSchema,
		SVGData: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div>x</div></foreignObject></svg>`),
	}); !errors.Is(err, vault.ErrInvalidDrawing) {
		t.Fatalf("SaveEmbeddedDrawing(xss) err = %v", err)
	}
	unchanged, _ := v.GetNode(ctx, host.ID)
	if unchanged.Rev != host.Rev || len(unchanged.EmbeddedDrawings) != 0 {
		t.Fatalf("invalid embedded save mutated host: %+v", unchanged)
	}

	// Auto-allocate version 1 and persist assets in assets/.
	updated, rec, err := v.SaveEmbeddedDrawing(ctx, host.ID, vault.EmbeddedDrawingInput{
		DrawingID:  "drw_emb",
		Title:      "Embedded Board",
		SchemaData: validDrawingSchema,
		SVGData:    validDrawingSVG,
		PNGData:    validDrawingPNG,
	})
	if err != nil {
		t.Fatalf("SaveEmbeddedDrawing: %v", err)
	}
	if rec.Key != "drw_emb#1" || rec.Version != 1 || updated.Rev != host.Rev+1 {
		t.Fatalf("embedded save rec=%+v nodeRev=%d", rec, updated.Rev)
	}
	if updated.ContentHash != originalKdocHash {
		t.Fatalf("embedded drawing save changed KDoc content_hash: %q vs %q", updated.ContentHash, originalKdocHash)
	}
	afterKdocJSON, _ := json.Marshal(updated.Kdoc)
	if !bytes.Equal(originalKdocJSON, afterKdocJSON) {
		t.Fatalf("embedded drawing save mutated KDoc AST: %s vs %s", afterKdocJSON, originalKdocJSON)
	}
	if err := vault.ValidateNodeInvariants(updated); err != nil {
		t.Fatalf("ValidateNodeInvariants: %v", err)
	}
	entry := updated.EmbeddedDrawings["drw_emb#1"]
	if entry.SchemaAssetID == "" || entry.SVGAssetID == "" || entry.PNGAssetID == "" ||
		entry.WidthPx != 640 || entry.HeightPx != 480 || entry.Title != "Embedded Board" {
		t.Fatalf("embedded entry = %+v", entry)
	}
	for _, sha := range []string{entry.SchemaAssetID, entry.SVGAssetID, entry.PNGAssetID} {
		if _, err := v.GetAssetRecord(ctx, sha); err != nil {
			t.Fatalf("embedded asset %s missing: %v", sha, err)
		}
	}

	// Save second revision auto-allocates version 2.
	_, rec2, err := v.SaveEmbeddedDrawing(ctx, host.ID, vault.EmbeddedDrawingInput{
		DrawingID:  "drw_emb",
		Title:      "Embedded Board v2",
		SchemaData: []byte(`{"schemaVersion":1,"elements":[{"id":"e9","text":"Version Two Label"}],"edges":[]}`),
		SVGData:    []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="150"></svg>`),
		PNGData:    validDrawingPNG,
	})
	if err != nil || rec2.Key != "drw_emb#2" || rec2.Version != 2 {
		t.Fatalf("second embedded save rec=%+v err=%v", rec2, err)
	}

	// Resolution prefers envelope synced assets even when .vault/cache is empty.
	if _, err := v.GetDrawing(ctx, "drw_emb", 1); err != nil {
		t.Fatalf("GetDrawing embedded v1: %v", err)
	}
	data, err := v.GetDrawing(ctx, "drw_emb", 2)
	if err != nil {
		t.Fatalf("GetDrawing embedded v2: %v", err)
	}
	if !bytes.Contains(data.Schema, []byte("Version Two Label")) ||
		!bytes.Equal(data.SVG, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="150"></svg>`)) ||
		!bytes.Equal(data.PNG, validDrawingPNG) || data.Snapshot.WidthPx != 300 || data.Snapshot.HeightPx != 150 {
		t.Fatalf("embedded resolved data = %+v", data.Snapshot)
	}

	// Historical cache fallback remains readable.
	if _, err := v.StoreDrawing(ctx, vault.DrawingInput{
		DrawingID: "drw_cache", Version: 3, Title: "Cached",
		SchemaData: validDrawingSchema, SVGData: validDrawingSVG, PNGData: validDrawingPNG,
	}); err != nil {
		t.Fatalf("StoreDrawing(cache): %v", err)
	}
	cached, err := v.GetDrawing(ctx, "drw_cache", 3)
	if err != nil || cached.Snapshot.Title != "Cached" || !bytes.Equal(cached.SVG, validDrawingSVG) {
		t.Fatalf("cache fallback = %+v err=%v", cached, err)
	}

	// Save embedded as standalone drawing shares content-addressed assets.
	standalone, err := v.CreateDrawingNodeFromEmbedded(ctx, host.ID, "drw_emb", 2, "Standalone Copy", nil)
	if err != nil {
		t.Fatalf("CreateDrawingNodeFromEmbedded: %v", err)
	}
	entry2 := updated.EmbeddedDrawings["drw_emb#2"]
	_ = entry2
	node2, _ := v.GetNode(ctx, host.ID)
	entry2 = node2.EmbeddedDrawings["drw_emb#2"]
	if standalone.EffectiveDocType() != vault.DocTypeDrawing || standalone.Title != "Standalone Copy" ||
		standalone.Blob == nil || standalone.Blob.AssetID != entry2.SchemaAssetID ||
		standalone.PreviewSVGAssetID != entry2.SVGAssetID || standalone.PreviewPNGAssetID != entry2.PNGAssetID ||
		standalone.WidthPx != 300 || standalone.HeightPx != 150 {
		t.Fatalf("standalone drawing = %+v entry=%+v", standalone, entry2)
	}

	// Point the KDoc drawingBlock at revision 2 and verify embedded drawing text
	// is indexed into host KDoc FTS; GC protects all referenced assets.
	kdocBodyV2 := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Host"}}},
			map[string]any{"type": "drawingBlock", "id": "d1", "attrs": map[string]any{
				"drawingId": "drw_emb", "version": float64(2), "title": "Embedded Board", "width": float64(320),
			}},
		},
	}
	if _, err := v.UpdateDocument(ctx, host.ID, kdocBodyV2); err != nil {
		t.Fatalf("UpdateDocument(host v2): %v", err)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing embedded: %v", err)
	}
	searchResp, err := v.Search(ctx, vault.SearchRequest{Query: "Version Two Label"})
	if err != nil {
		t.Fatalf("Search embedded drawing text: %v", err)
	}
	foundHost := false
	for _, hit := range searchResp.Results {
		if hit.DocID == host.ID {
			foundHost = true
		}
	}
	if !foundHost {
		t.Fatalf("embedded drawing text not indexed on host KDoc: %+v", searchResp.Results)
	}
	scan, err := v.ScanAssetReferences(ctx)
	if err != nil {
		t.Fatalf("ScanAssetReferences: %v", err)
	}
	for _, sha := range []string{entry.SchemaAssetID, entry.SVGAssetID, entry.PNGAssetID, entry2.SchemaAssetID, entry2.SVGAssetID, entry2.PNGAssetID} {
		if !scan.Referenced[sha] {
			t.Fatalf("embedded drawing asset %s not protected by GC", sha)
		}
	}
}
