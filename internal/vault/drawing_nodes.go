package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

const (
	// DrawingMimeType is the canonical media type for ViewSchema v1 payloads.
	DrawingMimeType = "application/vnd.drawing-board.view+json"
	// DefaultDrawingSchemaJSON is the canonical empty ViewSchema v1 document.
	// Matches @drawing-board/designer's createEmptyViewSchema() output, including
	// the required settings object so freshly created boards remain editable.
	DefaultDrawingSchemaJSON = `{"schemaVersion":1,"settings":{"background":"#ffffff","grid":{"visible":true,"size":10,"color":"#e5e7eb","snap":false}},"elements":[],"edges":[]}`
	// DefaultDrawingSVG is a minimal safe empty SVG preview for new drawings.
	DefaultDrawingSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="800" height="600" viewBox="0 0 800 600"></svg>`
)

// CreateDrawingNodeInput describes a standalone Drawing document node.
type CreateDrawingNodeInput struct {
	ID         string
	Title      string
	ParentID   *string
	SortOrder  *int64
	Tags       []string
	Filename   string
	SchemaData []byte
	SVGData    []byte
	PNGData    []byte
	WidthPx    int
	HeightPx   int
}

// DrawingBundle is the save payload for a standalone Drawing node.
type DrawingBundle struct {
	SchemaData []byte
	SVGData    []byte
	PNGData    []byte
	Title      string
	WidthPx    int
	HeightPx   int
}

// EmbeddedDrawingInput describes one content-addressed embedded drawing revision.
type EmbeddedDrawingInput struct {
	DrawingID  string
	Version    int64
	Title      string
	SchemaData []byte
	SVGData    []byte
	PNGData    []byte
	WidthPx    int
	HeightPx   int
}

// EmbeddedDrawingRef holds the resolved object IDs and metadata for one
// embedded drawing revision stored across node.Sidecars.
type EmbeddedDrawingRef struct {
	Title          string `json:"title,omitempty"`
	WidthPx        int    `json:"width_px,omitempty"`
	HeightPx       int    `json:"height_px,omitempty"`
	SchemaObjectID string `json:"schema_object_id,omitempty"`
	SVGObjectID    string `json:"svg_object_id,omitempty"`
	PNGObjectID    string `json:"png_object_id,omitempty"`
}

// EmbeddedDrawingRecord reports the persisted envelope key and metadata for one
// embedded drawing revision.
type EmbeddedDrawingRecord struct {
	HostNodeID string             `json:"host_node_id"`
	Key        string             `json:"key"`
	DrawingID  string             `json:"drawing_id"`
	Version    int64              `json:"version"`
	Title      string             `json:"title,omitempty"`
	WidthPx    int                `json:"width_px,omitempty"`
	HeightPx   int                `json:"height_px,omitempty"`
	Entry      EmbeddedDrawingRef `json:"entry"`
}

// ExtractEmbeddedDrawingRefs aggregates sidecar entries matching
// "embedded_drawing/<id>#<ver>/<schema|svg|png>" into a map keyed by "<id>#<ver>".
func ExtractEmbeddedDrawingRefs(sidecars map[string]ObjectRef) map[string]EmbeddedDrawingRef {
	if len(sidecars) == 0 {
		return nil
	}
	type group struct {
		ref      EmbeddedDrawingRef
		keys     []string
		hasMeta  bool
		schemaOK bool
	}
	groups := map[string]*group{}
	for key, obj := range sidecars {
		drwID, ver, art, ok := ParseEmbeddedDrawingSidecarKey(key)
		if !ok {
			continue
		}
		gKey := transfer.DrawingKey(drwID, ver)
		g := groups[gKey]
		if g == nil {
			g = &group{}
			groups[gKey] = g
		}
		g.keys = append(g.keys, key)
		switch art {
		case "schema":
			g.ref.SchemaObjectID = obj.ObjectID
			g.schemaOK = true
			if len(obj.Meta) > 0 {
				g.ref.Title = MetaString(obj.Meta, "title")
				g.ref.WidthPx = MetaInt(obj.Meta, "width_px")
				g.ref.HeightPx = MetaInt(obj.Meta, "height_px")
				g.hasMeta = true
			}
		case "svg":
			g.ref.SVGObjectID = obj.ObjectID
		case "png":
			g.ref.PNGObjectID = obj.ObjectID
		}
	}
	if len(groups) == 0 {
		return nil
	}
	out := make(map[string]EmbeddedDrawingRef, len(groups))
	for gKey, g := range groups {
		if !g.hasMeta && !g.schemaOK && len(g.keys) > 0 {
			sort.Strings(g.keys)
			first := sidecars[g.keys[0]]
			if len(first.Meta) > 0 {
				g.ref.Title = MetaString(first.Meta, "title")
				g.ref.WidthPx = MetaInt(first.Meta, "width_px")
				g.ref.HeightPx = MetaInt(first.Meta, "height_px")
			}
		}
		out[gKey] = g.ref
	}
	return out
}

func embeddedDrawingMeta(title string, width, height int) map[string]any {
	meta := map[string]any{}
	if t := strings.TrimSpace(title); t != "" {
		meta["title"] = t
	}
	if width > 0 {
		meta["width_px"] = width
	}
	if height > 0 {
		meta["height_px"] = height
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

func validateDrawingArtifacts(schema, svg, png []byte, width, height int) (map[string]any, int, int, error) {
	if len(schema) == 0 {
		return nil, 0, 0, fmt.Errorf("%w: missing drawing schema", ErrInvalidDrawing)
	}
	if len(schema) > transfer.MaxDrawingSchemaBytes {
		return nil, 0, 0, fmt.Errorf("%w: drawing schema exceeds %d bytes", ErrInvalidDrawing, transfer.MaxDrawingSchemaBytes)
	}
	parsed, err := transfer.ValidateDrawingSchema(string(schema))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("%w: %v", ErrInvalidDrawing, err)
	}
	if len(svg) > 0 {
		if len(svg) > transfer.MaxDrawingSvgBytes {
			return nil, 0, 0, fmt.Errorf("%w: drawing svg exceeds %d bytes", ErrInvalidDrawing, transfer.MaxDrawingSvgBytes)
		}
		if err := transfer.ValidateDrawingSVG(svg); err != nil {
			return nil, 0, 0, fmt.Errorf("%w: %v", ErrInvalidDrawing, err)
		}
		width, height = transfer.ExtractSVGDimensions(svg)
	}
	if len(png) > 0 {
		if len(png) > transfer.MaxDrawingPngBytes {
			return nil, 0, 0, fmt.Errorf("%w: drawing png exceeds %d bytes", ErrInvalidDrawing, transfer.MaxDrawingPngBytes)
		}
		if !hasPNGMagic(png) {
			return nil, 0, 0, fmt.Errorf("%w: drawing png payload is invalid", ErrInvalidDrawing)
		}
	}
	if width < 0 || height < 0 {
		return nil, 0, 0, fmt.Errorf("%w: drawing dimensions must not be negative", ErrInvalidDrawing)
	}
	if width > transfer.MaxDrawingDimensionPx {
		width = transfer.MaxDrawingDimensionPx
	}
	if height > transfer.MaxDrawingDimensionPx {
		height = transfer.MaxDrawingDimensionPx
	}
	return parsed, width, height, nil
}

func drawingFilename(title, explicit string) string {
	name := strings.TrimSpace(explicit)
	if name == "" {
		name = strings.TrimSpace(title)
	}
	if name == "" {
		name = "drawing"
	}
	name = strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(name)
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".drawing.json") {
		if strings.HasSuffix(lower, ".json") {
			name = strings.TrimSuffix(name, filepath.Ext(name)) + ".drawing.json"
		} else {
			name += ".drawing.json"
		}
	}
	return name
}

// CreateDrawingNode stores validated ViewSchema/SVG/PNG objects and creates a
// standalone Drawing document node with previews in sidecars and dimensions in meta.
func (v *Vault) CreateDrawingNode(ctx context.Context, in CreateDrawingNodeInput) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, ErrInvalidTitle
	}
	schema := in.SchemaData
	if len(schema) == 0 {
		schema = []byte(DefaultDrawingSchemaJSON)
	}
	svg := in.SVGData
	if len(svg) == 0 && len(in.PNGData) == 0 {
		svg = []byte(DefaultDrawingSVG)
	}
	_, width, height, err := validateDrawingArtifacts(schema, svg, in.PNGData, in.WidthPx, in.HeightPx)
	if err != nil {
		return nil, err
	}
	filename := drawingFilename(in.Title, in.Filename)
	payloadRec, err := v.StoreBlobObject(ctx, filename, DrawingMimeType, schema)
	if err != nil {
		return nil, err
	}
	var sidecars map[string]ObjectRef
	setSidecar := func(key string, rec *ObjectRecord) {
		if sidecars == nil {
			sidecars = map[string]ObjectRef{}
		}
		sidecars[key] = ObjectRef{
			ObjectID: rec.SHA256,
			MimeType: rec.MediaType,
			ByteSize: rec.ByteSize,
		}
	}
	if len(svg) > 0 {
		rec, err := v.StoreBlobObject(ctx, "preview.svg", "image/svg+xml", svg)
		if err != nil {
			return nil, err
		}
		setSidecar(SidecarPreviewSVG, rec)
	}
	if len(in.PNGData) > 0 {
		rec, err := v.StoreBlobObject(ctx, "preview.png", "image/png", in.PNGData)
		if err != nil {
			return nil, err
		}
		setSidecar(SidecarPreviewPNG, rec)
	}
	var meta map[string]any
	if width > 0 || height > 0 {
		meta = map[string]any{}
		if width > 0 {
			meta["width_px"] = width
		}
		if height > 0 {
			meta["height_px"] = height
		}
	}
	return v.CreateNode(ctx, CreateNodeInput{
		ID:        in.ID,
		Kind:      NodeKindDocument,
		DocType:   DocTypeDrawing,
		Title:     in.Title,
		ParentID:  in.ParentID,
		SortOrder: in.SortOrder,
		Tags:      in.Tags,
		Payload: &ObjectRef{
			ObjectID: payloadRec.SHA256,
			Filename: filename,
			MimeType: DrawingMimeType,
			ByteSize: payloadRec.ByteSize,
		},
		Sidecars: sidecars,
		Meta:     meta,
	})
}

// SaveDrawingDocument validates and persists a standalone Drawing node revision.
func (v *Vault) SaveDrawingDocument(ctx context.Context, id string, bundle DrawingBundle) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	node, err := v.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	if node.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	if node.Kind != NodeKindDocument {
		return nil, ErrNotDocument
	}
	if node.EffectiveDocType() != DocTypeDrawing {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDocType, node.EffectiveDocType())
	}
	schema := bundle.SchemaData
	if len(schema) == 0 {
		return nil, fmt.Errorf("%w: missing drawing schema", ErrInvalidDrawing)
	}
	_, width, height, err := validateDrawingArtifacts(schema, bundle.SVGData, bundle.PNGData, bundle.WidthPx, bundle.HeightPx)
	if err != nil {
		return nil, err
	}
	filename := drawingFilename(node.Title, "")
	if node.Payload != nil && strings.TrimSpace(node.Payload.Filename) != "" {
		filename = node.Payload.Filename
	}
	payloadRec, err := v.StoreBlobObject(ctx, filename, DrawingMimeType, schema)
	if err != nil {
		return nil, err
	}
	update := ObjectDocumentUpdate{
		Payload: &ObjectRef{
			ObjectID: payloadRec.SHA256,
			Filename: filename,
			MimeType: DrawingMimeType,
			ByteSize: payloadRec.ByteSize,
		},
	}
	if len(bundle.SVGData) > 0 {
		svgRec, err := v.StoreBlobObject(ctx, "preview.svg", "image/svg+xml", bundle.SVGData)
		if err != nil {
			return nil, err
		}
		if update.SetSidecars == nil {
			update.SetSidecars = map[string]ObjectRef{}
		}
		update.SetSidecars[SidecarPreviewSVG] = ObjectRef{
			ObjectID: svgRec.SHA256,
			MimeType: svgRec.MediaType,
			ByteSize: svgRec.ByteSize,
		}
	}
	if len(bundle.PNGData) > 0 {
		pngRec, err := v.StoreBlobObject(ctx, "preview.png", "image/png", bundle.PNGData)
		if err != nil {
			return nil, err
		}
		if update.SetSidecars == nil {
			update.SetSidecars = map[string]ObjectRef{}
		}
		update.SetSidecars[SidecarPreviewPNG] = ObjectRef{
			ObjectID: pngRec.SHA256,
			MimeType: pngRec.MediaType,
			ByteSize: pngRec.ByteSize,
		}
	}
	if width > 0 || height > 0 {
		update.Meta = map[string]any{}
		if width > 0 {
			update.Meta["width_px"] = width
		}
		if height > 0 {
			update.Meta["height_px"] = height
		}
	}
	return v.UpdateObjectDocument(ctx, id, update)
}

func newDrawingID(now time.Time) (string, error) {
	id, err := NewID(now)
	if err != nil {
		return "", err
	}
	return "drw_" + strings.ToLower(id), nil
}

// SaveEmbeddedDrawing validates a drawing revision and records its
// content-addressed schema/SVG/PNG objects under
// sidecars["embedded_drawing/<id>#<v>/<schema|svg|png>"] on a host KDoc node
// without touching the KDoc V1 AST.
func (v *Vault) SaveEmbeddedDrawing(ctx context.Context, hostDocID string, in EmbeddedDrawingInput) (*Node, *EmbeddedDrawingRecord, error) {
	if v == nil {
		return nil, nil, fmt.Errorf("vault: nil vault")
	}
	schema := in.SchemaData
	if len(schema) == 0 {
		return nil, nil, fmt.Errorf("%w: missing drawing schema", ErrInvalidDrawing)
	}
	_, width, height, err := validateDrawingArtifacts(schema, in.SVGData, in.PNGData, in.WidthPx, in.HeightPx)
	if err != nil {
		return nil, nil, err
	}
	drawingID := strings.TrimSpace(in.DrawingID)
	if drawingID != "" && !IsValidDrawingID(drawingID) {
		return nil, nil, fmt.Errorf("%w: invalid drawing id %q", ErrInvalidDrawing, drawingID)
	}
	if in.Version < 0 {
		return nil, nil, fmt.Errorf("%w: invalid drawing version %d", ErrInvalidDrawing, in.Version)
	}
	var cacheMaxVersion int64
	if drawingID != "" && in.Version <= 0 {
		if snaps, lerr := v.ListDrawings(ctx); lerr == nil {
			for _, snap := range snaps {
				if snap.DrawingID == drawingID && snap.Version > cacheMaxVersion {
					cacheMaxVersion = snap.Version
				}
			}
		}
	}
	schemaRec, err := v.StoreBlobObject(ctx, "embedded-drawing.drawing.json", DrawingMimeType, schema)
	if err != nil {
		return nil, nil, err
	}
	var svgRec, pngRec *ObjectRecord
	if len(in.SVGData) > 0 {
		svgRec, err = v.StoreBlobObject(ctx, "embedded-preview.svg", "image/svg+xml", in.SVGData)
		if err != nil {
			return nil, nil, err
		}
	}
	if len(in.PNGData) > 0 {
		pngRec, err = v.StoreBlobObject(ctx, "embedded-preview.png", "image/png", in.PNGData)
		if err != nil {
			return nil, nil, err
		}
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	node, err := v.loadActiveNodeLocked(hostDocID)
	if err != nil {
		return nil, nil, err
	}
	if node.Kind != NodeKindDocument || node.EffectiveDocType() != DocTypeKDoc {
		return nil, nil, fmt.Errorf("%w: host document must be kdoc", ErrInvalidDocType)
	}
	if drawingID == "" {
		drawingID, err = newDrawingID(v.now())
		if err != nil {
			return nil, nil, err
		}
	}
	version := in.Version
	if version <= 0 {
		maxVersion := cacheMaxVersion
		for key := range node.Sidecars {
			if id, ver, _, ok := ParseEmbeddedDrawingSidecarKey(key); ok && id == drawingID && ver > maxVersion {
				maxVersion = ver
			}
		}
		version = maxVersion + 1
		if version < 1 {
			version = 1
		}
	}
	title := strings.TrimSpace(in.Title)
	meta := embeddedDrawingMeta(title, width, height)
	node.SetSidecar(EmbeddedDrawingSidecarKey(drawingID, version, "schema"), ObjectRef{
		ObjectID: schemaRec.SHA256,
		MimeType: "application/json",
		ByteSize: schemaRec.ByteSize,
		Meta:     meta,
	})
	entry := EmbeddedDrawingRef{
		Title:          title,
		WidthPx:        width,
		HeightPx:       height,
		SchemaObjectID: schemaRec.SHA256,
	}
	if svgRec != nil {
		node.SetSidecar(EmbeddedDrawingSidecarKey(drawingID, version, "svg"), ObjectRef{
			ObjectID: svgRec.SHA256,
			MimeType: svgRec.MediaType,
			ByteSize: svgRec.ByteSize,
		})
		entry.SVGObjectID = svgRec.SHA256
	}
	if pngRec != nil {
		node.SetSidecar(EmbeddedDrawingSidecarKey(drawingID, version, "png"), ObjectRef{
			ObjectID: pngRec.SHA256,
			MimeType: pngRec.MediaType,
			ByteSize: pngRec.ByteSize,
		})
		entry.PNGObjectID = pngRec.SHA256
	}
	if err := normalizeNodePayload(node); err != nil {
		return nil, nil, err
	}
	if err := validateNodePayload(node); err != nil {
		return nil, nil, err
	}
	bumpNode(node, v.now())
	v.attachObjectReader(node)
	if err := v.writeNodeLocked(ctx, node); err != nil {
		return nil, nil, err
	}
	if err := v.syncNodeIndexLocked(ctx, node); err != nil {
		return nil, nil, err
	}
	rec := &EmbeddedDrawingRecord{
		HostNodeID: node.ID,
		Key:        transfer.DrawingKey(drawingID, version),
		DrawingID:  drawingID,
		Version:    version,
		Title:      entry.Title,
		WidthPx:    entry.WidthPx,
		HeightPx:   entry.HeightPx,
		Entry:      entry,
	}
	return node, rec, nil
}

// CreateDrawingNodeFromEmbedded creates a standalone Drawing node reusing the
// content-addressed objects of an embedded drawing revision.
func (v *Vault) CreateDrawingNodeFromEmbedded(ctx context.Context, hostDocID, drawingID string, version int64, title string, parentID *string) (*Node, error) {
	if v == nil {
		return nil, fmt.Errorf("vault: nil vault")
	}
	if !IsValidDrawingID(drawingID) || version < 1 {
		return nil, fmt.Errorf("%w: invalid drawing reference %q#%d", ErrInvalidDrawing, drawingID, version)
	}
	host, err := v.GetNode(ctx, hostDocID)
	if err != nil {
		return nil, err
	}
	if host.IsDeleted() {
		return nil, ErrNodeDeleted
	}
	refs := ExtractEmbeddedDrawingRefs(host.Sidecars)
	entry, ok := refs[transfer.DrawingKey(drawingID, version)]
	if !ok {
		return nil, ErrDrawingNotFound
	}
	if entry.SchemaObjectID == "" {
		return nil, fmt.Errorf("%w: embedded drawing has no schema object", ErrInvalidDrawing)
	}
	rec, err := v.GetObjectRecord(ctx, entry.SchemaObjectID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(title)
	if name == "" {
		name = strings.TrimSpace(entry.Title)
	}
	if name == "" {
		name = "Drawing " + drawingID
	}
	filename := drawingFilename(name, fmt.Sprintf("%s-v%d.drawing.json", drawingID, version))
	width, height := entry.WidthPx, entry.HeightPx
	if width <= 0 || height <= 0 {
		if entry.SVGObjectID != "" {
			if _, svg, rerr := v.ReadObjectBytes(ctx, entry.SVGObjectID); rerr == nil {
				width, height = transfer.ExtractSVGDimensions(svg)
			}
		}
	}
	var sidecars map[string]ObjectRef
	if entry.SVGObjectID != "" {
		if svgRec, serr := v.GetObjectRecord(ctx, entry.SVGObjectID); serr == nil {
			sidecars = map[string]ObjectRef{}
			sidecars[SidecarPreviewSVG] = ObjectRef{
				ObjectID: svgRec.SHA256,
				MimeType: svgRec.MediaType,
				ByteSize: svgRec.ByteSize,
			}
		} else if svgRef, exists := host.Sidecar(EmbeddedDrawingSidecarKey(drawingID, version, "svg")); exists {
			sidecars = map[string]ObjectRef{}
			sidecars[SidecarPreviewSVG] = ObjectRef{
				ObjectID: svgRef.ObjectID,
				MimeType: svgRef.MimeType,
				ByteSize: svgRef.ByteSize,
			}
		}
	}
	if entry.PNGObjectID != "" {
		if sidecars == nil {
			sidecars = map[string]ObjectRef{}
		}
		if pngRec, perr := v.GetObjectRecord(ctx, entry.PNGObjectID); perr == nil {
			sidecars[SidecarPreviewPNG] = ObjectRef{
				ObjectID: pngRec.SHA256,
				MimeType: pngRec.MediaType,
				ByteSize: pngRec.ByteSize,
			}
		} else if pngRef, exists := host.Sidecar(EmbeddedDrawingSidecarKey(drawingID, version, "png")); exists {
			sidecars[SidecarPreviewPNG] = ObjectRef{
				ObjectID: pngRef.ObjectID,
				MimeType: pngRef.MimeType,
				ByteSize: pngRef.ByteSize,
			}
		}
	}
	var meta map[string]any
	if width > 0 || height > 0 {
		meta = map[string]any{}
		if width > 0 {
			meta["width_px"] = width
		}
		if height > 0 {
			meta["height_px"] = height
		}
	}
	return v.CreateNode(ctx, CreateNodeInput{
		Kind:     NodeKindDocument,
		DocType:  DocTypeDrawing,
		Title:    name,
		ParentID: parentID,
		Payload: &ObjectRef{
			ObjectID: rec.SHA256,
			Filename: filename,
			MimeType: DrawingMimeType,
			ByteSize: rec.ByteSize,
		},
		Sidecars: sidecars,
		Meta:     meta,
	})
}

// ReadDrawingSchemaJSON returns the raw ViewSchema JSON bytes for a Drawing node.
func (v *Vault) ReadDrawingSchemaJSON(ctx context.Context, docID string) (*Node, []byte, error) {
	node, err := v.requireDocumentNode(ctx, docID, DocTypeDrawing, "drawing_read")
	if err != nil {
		return nil, nil, err
	}
	data, err := v.readNodePayloadBytes(node)
	if err != nil {
		return node, nil, err
	}
	return node, data, nil
}

func embeddedDrawingData(ctx context.Context, v *Vault, drawingID string, version int64) (*DrawingData, error) {
	if v == nil {
		return nil, ErrDrawingNotFound
	}
	v.mu.RLock()
	nodes, err := v.loadAllNodesLocked()
	v.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	key := transfer.DrawingKey(drawingID, version)
	var chosen *Node
	var entry EmbeddedDrawingRef
	for _, node := range nodes {
		if node == nil || node.IsDeleted() {
			continue
		}
		refs := ExtractEmbeddedDrawingRefs(node.Sidecars)
		e, ok := refs[key]
		if !ok {
			continue
		}
		if chosen == nil || node.UpdatedAt.After(chosen.UpdatedAt) {
			chosen = node
			entry = e
		}
	}
	if chosen == nil {
		return nil, ErrDrawingNotFound
	}
	read := func(objectID string) ([]byte, error) {
		if objectID == "" {
			return nil, ErrNotFound
		}
		return readObjectBytesDirect(v.ObjectsDir(), v.Cipher(), v.MaxObjectBytes(), objectID)
	}
	snap := DrawingSnapshot{
		DrawingID: drawingID,
		Version:   version,
		Title:     entry.Title,
		WidthPx:   entry.WidthPx,
		HeightPx:  entry.HeightPx,
		StoredAt:  chosen.UpdatedAt,
	}
	data := &DrawingData{Snapshot: snap}
	if raw, rerr := read(entry.SchemaObjectID); rerr == nil && len(raw) > 0 {
		data.Schema = raw
		snap.HasSchema = true
		snap.SchemaSHA256 = SumSHA256Hex(raw)
		snap.SchemaBytes = len(raw)
		var schema map[string]any
		if json.Unmarshal(raw, &schema) == nil {
			snap.ExtractedText = strings.TrimSpace(transfer.ExtractDrawingText(schema))
		}
	}
	if raw, rerr := read(entry.SVGObjectID); rerr == nil && len(raw) > 0 {
		data.SVG = raw
		snap.HasSVG = true
		snap.SVGSHA256 = SumSHA256Hex(raw)
		snap.SVGBytes = len(raw)
		if snap.WidthPx <= 0 || snap.HeightPx <= 0 {
			snap.WidthPx, snap.HeightPx = transfer.ExtractSVGDimensions(raw)
		}
	}
	if raw, rerr := read(entry.PNGObjectID); rerr == nil && len(raw) > 0 {
		data.PNG = raw
		snap.HasPNG = true
		snap.PNGSHA256 = SumSHA256Hex(raw)
		snap.PNGBytes = len(raw)
	}
	if !snap.HasSchema && !snap.HasSVG && !snap.HasPNG {
		return nil, ErrDrawingNotFound
	}
	data.Snapshot = snap
	return data, nil
}
