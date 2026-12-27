package vault_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/vault"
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
	if node.EffectiveDocType() != vault.DocTypeDrawing || node.Payload == nil ||
		node.SidecarObjectID(vault.SidecarPreviewSVG) == "" || node.SidecarObjectID(vault.SidecarPreviewPNG) == "" ||
		vault.MetaInt(node.Meta, "width_px") != 640 || vault.MetaInt(node.Meta, "height_px") != 480 {
		t.Fatalf("created drawing node = %+v", node)
	}
	if node.Payload.MimeType != vault.DrawingMimeType || !strings.HasSuffix(node.Payload.Filename, ".drawing.json") {
		t.Fatalf("drawing payload = %+v", node.Payload)
	}
	if node.ContentHash != vault.ObjectContentHash(node.Payload.ObjectID) {
		t.Fatalf("content_hash = %q", node.ContentHash)
	}
	refs := node.ReferencedObjectIDs()
	for _, sha := range []string{node.Payload.ObjectID, node.SidecarObjectID(vault.SidecarPreviewSVG), node.SidecarObjectID(vault.SidecarPreviewPNG)} {
		found := false
		for _, ref := range refs {
			if ref == sha {
				found = true
			}
		}
		if !found {
			t.Fatalf("ReferencedObjectIDs missing %s: %v", sha, refs)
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

	// Save new revision validates and updates payload/previews/meta/rev/hash.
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
	if updated.Rev != node.Rev+1 || updated.Payload.ObjectID == node.Payload.ObjectID ||
		updated.SidecarObjectID(vault.SidecarPreviewSVG) == node.SidecarObjectID(vault.SidecarPreviewSVG) ||
		vault.MetaInt(updated.Meta, "width_px") != 320 || vault.MetaInt(updated.Meta, "height_px") != 200 {
		t.Fatalf("updated drawing = %+v", updated)
	}
	if err := v.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing after update: %v", err)
	}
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
	if after.Rev != before.Rev || after.Payload.ObjectID != before.Payload.ObjectID {
		t.Fatalf("invalid save mutated node: before=%+v after=%+v", before, after)
	}
}

func TestEmbeddedDrawingSidecarPersistenceResolutionAndStandaloneCopy(t *testing.T) {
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
	host, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Host KDoc", Kdoc: kdocBody,
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(host): %v", err)
	}
	originalKdocHash := host.ContentHash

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
	if unchanged.Rev != host.Rev || len(unchanged.Sidecars) != 0 {
		t.Fatalf("invalid embedded save mutated host: %+v", unchanged)
	}

	// Auto-allocate version 1 and persist objects in objects/.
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
	if err := vault.ValidateNodeInvariants(updated); err != nil {
		t.Fatalf("ValidateNodeInvariants: %v", err)
	}
	entry := vault.ExtractEmbeddedDrawingRefs(updated.Sidecars)["drw_emb#1"]
	if entry.SchemaObjectID == "" || entry.SVGObjectID == "" || entry.PNGObjectID == "" ||
		entry.WidthPx != 640 || entry.HeightPx != 480 || entry.Title != "Embedded Board" {
		t.Fatalf("embedded entry = %+v", entry)
	}
	// Verify meta is attached on /schema sidecar entry.
	schemaSidecar, ok := updated.Sidecar(vault.EmbeddedDrawingSidecarKey("drw_emb", 1, "schema"))
	if !ok || vault.MetaString(schemaSidecar.Meta, "title") != "Embedded Board" ||
		vault.MetaInt(schemaSidecar.Meta, "width_px") != 640 ||
		vault.MetaInt(schemaSidecar.Meta, "height_px") != 480 {
		t.Fatalf("schema sidecar meta = %+v", schemaSidecar)
	}
	for _, sha := range []string{entry.SchemaObjectID, entry.SVGObjectID, entry.PNGObjectID} {
		if _, err := v.GetObjectRecord(ctx, sha); err != nil {
			t.Fatalf("embedded object %s missing: %v", sha, err)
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

	// Resolution prefers envelope synced sidecar objects even when .vault/cache is empty.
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

	// Save embedded as standalone drawing shares content-addressed objects.
	standalone, err := v.CreateDrawingNodeFromEmbedded(ctx, host.ID, "drw_emb", 2, "Standalone Copy", nil)
	if err != nil {
		t.Fatalf("CreateDrawingNodeFromEmbedded: %v", err)
	}
	node2, _ := v.GetNode(ctx, host.ID)
	entry2 := vault.ExtractEmbeddedDrawingRefs(node2.Sidecars)["drw_emb#2"]
	if standalone.EffectiveDocType() != vault.DocTypeDrawing || standalone.Title != "Standalone Copy" ||
		standalone.Payload == nil || standalone.Payload.ObjectID != entry2.SchemaObjectID ||
		standalone.SidecarObjectID(vault.SidecarPreviewSVG) != entry2.SVGObjectID ||
		standalone.SidecarObjectID(vault.SidecarPreviewPNG) != entry2.PNGObjectID ||
		vault.MetaInt(standalone.Meta, "width_px") != 300 || vault.MetaInt(standalone.Meta, "height_px") != 150 {
		t.Fatalf("standalone drawing = %+v entry=%+v", standalone, entry2)
	}

	// Point the KDoc drawingBlock at revision 2 and verify embedded drawing text
	// is indexed into host KDoc FTS; GC protects all referenced objects.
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
	scan, err := v.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	for _, sha := range []string{entry.SchemaObjectID, entry.SVGObjectID, entry.PNGObjectID, entry2.SchemaObjectID, entry2.SVGObjectID, entry2.PNGObjectID} {
		if !scan.Referenced[sha] {
			t.Fatalf("embedded drawing object %s not protected by GC", sha)
		}
	}
}
