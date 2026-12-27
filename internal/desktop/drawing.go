package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/guta/internal/vault"
)

// DrawingSchemaPayload carries a standalone Drawing node's ViewSchema JSON.
type DrawingSchemaPayload struct {
	DocID       string `json:"doc_id"`
	Title       string `json:"title"`
	SchemaJSON  string `json:"schema_json"`
	WidthPx     int    `json:"width_px,omitempty"`
	HeightPx    int    `json:"height_px,omitempty"`
	Rev         int64  `json:"rev"`
	ContentHash string `json:"content_hash"`
}

// EmbeddedDrawingPayload describes one embedded drawing revision for editing.
type EmbeddedDrawingPayload struct {
	Available      bool   `json:"available"`
	DrawingID      string `json:"drawing_id"`
	Version        int64  `json:"version"`
	Title          string `json:"title,omitempty"`
	SchemaJSON     string `json:"schema_json,omitempty"`
	WidthPx        int    `json:"width_px,omitempty"`
	HeightPx       int    `json:"height_px,omitempty"`
	SchemaObjectID string `json:"schema_object_id,omitempty"`
	SVGObjectID    string `json:"svg_object_id,omitempty"`
	PNGObjectID    string `json:"png_object_id,omitempty"`
}

// SaveDrawingRequest is the HostBridge payload for saving a standalone drawing.
type SaveDrawingRequest struct {
	DocID            string `json:"doc_id"`
	Title            string `json:"title,omitempty"`
	SchemaJSON       string `json:"schema_json,omitempty"`
	PreviewSVG       string `json:"preview_svg,omitempty"`
	PreviewPNGBase64 string `json:"preview_png_base64,omitempty"`
	WidthPx          int    `json:"width_px,omitempty"`
	HeightPx         int    `json:"height_px,omitempty"`
}

// SaveEmbeddedDrawingRequest is the HostBridge payload for saving an embedded
// drawing revision on a host KDoc node envelope.
type SaveEmbeddedDrawingRequest struct {
	HostDocID        string `json:"host_doc_id"`
	DrawingID        string `json:"drawing_id,omitempty"`
	Version          int64  `json:"version,omitempty"`
	Title            string `json:"title,omitempty"`
	SchemaJSON       string `json:"schema_json,omitempty"`
	PreviewSVG       string `json:"preview_svg,omitempty"`
	PreviewPNGBase64 string `json:"preview_png_base64,omitempty"`
	WidthPx          int    `json:"width_px,omitempty"`
	HeightPx         int    `json:"height_px,omitempty"`
}

// EmbeddedDrawingSaveResult reports the persisted embedded revision identity.
type EmbeddedDrawingSaveResult struct {
	HostNodeID     string `json:"host_node_id"`
	HostRev        int64  `json:"host_rev"`
	Key            string `json:"key"`
	DrawingID      string `json:"drawing_id"`
	Version        int64  `json:"version"`
	Title          string `json:"title,omitempty"`
	WidthPx        int    `json:"width_px,omitempty"`
	HeightPx       int    `json:"height_px,omitempty"`
	SchemaObjectID string `json:"schema_object_id,omitempty"`
	SVGObjectID    string `json:"svg_object_id,omitempty"`
	PNGObjectID    string `json:"png_object_id,omitempty"`
}

func decodeDrawingPNG(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	data, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: decode preview_png_base64: %v", vault.ErrInvalidDrawing, err)
	}
	return data, nil
}

// CreateDrawing creates a standalone Drawing node under parentID.
func (st *ShellState) CreateDrawing(ctx context.Context, parentID, title string) (vault.Node, error) {
	if st == nil || st.app == nil {
		return vault.Node{}, errors.New("desktop: missing shell state")
	}
	node, err := st.app.CreateDrawingDocument(ctx, parentPtr(parentID), title)
	if err != nil {
		st.setStatusError(err)
		return vault.Node{}, err
	}
	if err := st.refresh(ctx, node.ID, "Drawing created: "+node.Title); err != nil {
		return vault.Node{}, err
	}
	return *node, nil
}

// CreateUntitledDrawing creates an untitled Drawing node and opens it in a tab.
func (st *ShellState) CreateUntitledDrawing(ctx context.Context, parentID string) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	if st.app.ActiveVault() == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return TabInfo{}, errors.New("desktop: no active vault")
	}
	title := st.uniqueSiblingTitle(ctx, parentID, st.defaultUntitledDrawingTitle())
	doc, err := st.CreateDrawing(ctx, parentID, title)
	if err != nil {
		return TabInfo{}, err
	}
	st.ensureFolderExpanded(parentID)
	return st.openTabInternal(ctx, doc.ID, false)
}

// CreateUntitledDrawingFromUI creates a new Drawing relative to the selection.
func (st *ShellState) CreateUntitledDrawingFromUI() {
	if st == nil || st.app == nil {
		return
	}
	if st.app.ActiveVault() == nil {
		st.OpenSettingsTab(SettingsTabVault)
		return
	}
	parentID := st.targetParentForCreate(st.SelectedNodeID.Peek())
	st.LeftSidebarOpen.Set(true)
	st.dispatchTabAction(func() {
		_, _ = st.CreateUntitledDrawing(context.Background(), parentID)
	})
}

// --- HostBridge bindings ---

// CreateDrawingNode creates a standalone Drawing node (HostBridge IPC).
func (b *HostBridge) CreateDrawingNode(ctx context.Context, parentID, title string) (NodeInfo, error) {
	if b == nil || b.state == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	if strings.TrimSpace(title) == "" {
		title = b.state.defaultUntitledDrawingTitle()
	}
	node, err := b.state.CreateDrawing(ctx, parentID, title)
	if err != nil {
		return NodeInfo{}, err
	}
	return nodeInfoFromNode(&node), nil
}

// CreateDrawing is an alias for CreateDrawingNode.
func (b *HostBridge) CreateDrawing(ctx context.Context, parentID, title string) (NodeInfo, error) {
	return b.CreateDrawingNode(ctx, parentID, title)
}

// GetDrawingSchema returns the raw ViewSchema JSON for a standalone Drawing node.
func (b *HostBridge) GetDrawingSchema(ctx context.Context, docID string) (DrawingSchemaPayload, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return DrawingSchemaPayload{}, errors.New("desktop: missing shell state")
	}
	node, raw, err := b.state.app.ReadDrawingSchemaJSON(ctx, docID)
	if err != nil {
		return DrawingSchemaPayload{}, err
	}
	return DrawingSchemaPayload{
		DocID:       node.ID,
		Title:       node.Title,
		SchemaJSON:  string(raw),
		WidthPx:     vault.MetaInt(node.Meta, "width_px"),
		HeightPx:    vault.MetaInt(node.Meta, "height_px"),
		Rev:         node.Rev,
		ContentHash: node.ContentHash,
	}, nil
}

// GetDrawingDocument is an alias for GetDrawingSchema used by plugin hosts.
func (b *HostBridge) GetDrawingDocument(ctx context.Context, docID string) (DrawingSchemaPayload, error) {
	return b.GetDrawingSchema(ctx, docID)
}

// SaveDrawingNode validates and persists a standalone Drawing revision directly.
func (b *HostBridge) SaveDrawingNode(ctx context.Context, req SaveDrawingRequest) (NodeInfo, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	pngData, err := decodeDrawingPNG(req.PreviewPNGBase64)
	if err != nil {
		return NodeInfo{}, err
	}
	node, err := b.state.app.SaveDrawingDocument(ctx, req.DocID, vault.DrawingBundle{
		SchemaData: []byte(req.SchemaJSON),
		SVGData:    []byte(req.PreviewSVG),
		PNGData:    pngData,
		Title:      req.Title,
		WidthPx:    req.WidthPx,
		HeightPx:   req.HeightPx,
	})
	if err != nil {
		b.state.setStatusError(err)
		return NodeInfo{}, err
	}
	_ = b.state.refresh(ctx, node.ID, "")
	return nodeInfoFromNode(node), nil
}

// GetEmbeddedDrawing resolves one embedded drawing revision for modal editing.
func (b *HostBridge) GetEmbeddedDrawing(ctx context.Context, drawingID string, version int64) (EmbeddedDrawingPayload, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return EmbeddedDrawingPayload{}, errors.New("desktop: missing shell state")
	}
	if !vault.IsValidDrawingID(drawingID) || version < 1 {
		return EmbeddedDrawingPayload{Available: false, DrawingID: drawingID, Version: version}, nil
	}
	data, err := b.state.app.GetEmbeddedDrawing(ctx, drawingID, version)
	if err != nil {
		if errors.Is(err, vault.ErrDrawingNotFound) || errors.Is(err, vault.ErrInvalidDrawing) || errors.Is(err, vault.ErrNotFound) {
			return EmbeddedDrawingPayload{Available: false, DrawingID: drawingID, Version: version}, nil
		}
		return EmbeddedDrawingPayload{}, err
	}
	return EmbeddedDrawingPayload{
		Available:  data.Snapshot.HasSchema || data.Snapshot.HasSVG || data.Snapshot.HasPNG,
		DrawingID:  drawingID,
		Version:    version,
		Title:      data.Snapshot.Title,
		SchemaJSON: string(data.Schema),
		WidthPx:    data.Snapshot.WidthPx,
		HeightPx:   data.Snapshot.HeightPx,
	}, nil
}

// SaveEmbeddedDrawing validates and stores one embedded drawing revision on the
// host KDoc node envelope (HostBridge IPC).
func (b *HostBridge) SaveEmbeddedDrawing(ctx context.Context, req SaveEmbeddedDrawingRequest) (EmbeddedDrawingSaveResult, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return EmbeddedDrawingSaveResult{}, errors.New("desktop: missing shell state")
	}
	pngData, err := decodeDrawingPNG(req.PreviewPNGBase64)
	if err != nil {
		return EmbeddedDrawingSaveResult{}, err
	}
	node, rec, err := b.state.app.SaveEmbeddedDrawing(ctx, req.HostDocID, vault.EmbeddedDrawingInput{
		DrawingID:  req.DrawingID,
		Version:    req.Version,
		Title:      req.Title,
		SchemaData: []byte(req.SchemaJSON),
		SVGData:    []byte(req.PreviewSVG),
		PNGData:    pngData,
		WidthPx:    req.WidthPx,
		HeightPx:   req.HeightPx,
	})
	if err != nil {
		b.state.setStatusError(err)
		return EmbeddedDrawingSaveResult{}, err
	}
	_ = b.state.refresh(ctx, node.ID, "")
	return EmbeddedDrawingSaveResult{
		HostNodeID:     node.ID,
		HostRev:        node.Rev,
		Key:            rec.Key,
		DrawingID:      rec.DrawingID,
		Version:        rec.Version,
		Title:          rec.Title,
		WidthPx:        rec.WidthPx,
		HeightPx:       rec.HeightPx,
		SchemaObjectID: rec.Entry.SchemaObjectID,
		SVGObjectID:    rec.Entry.SVGObjectID,
		PNGObjectID:    rec.Entry.PNGObjectID,
	}, nil
}

// SaveEmbeddedDrawingAsNode creates a standalone Drawing node from an embedded
// drawing revision (HostBridge IPC).
func (b *HostBridge) SaveEmbeddedDrawingAsNode(ctx context.Context, hostDocID, drawingID string, version int64, title string) (NodeInfo, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return NodeInfo{}, errors.New("desktop: missing shell state")
	}
	var parentID *string
	if node, err := b.state.app.GetNode(ctx, hostDocID); err == nil && node != nil && node.ParentID != nil {
		p := *node.ParentID
		parentID = &p
	}
	node, err := b.state.app.SaveEmbeddedDrawingAsNode(ctx, hostDocID, drawingID, version, title, parentID)
	if err != nil {
		b.state.setStatusError(err)
		return NodeInfo{}, err
	}
	_ = b.state.refresh(ctx, node.ID, "Saved embedded drawing as standalone node")
	return nodeInfoFromNode(node), nil
}
