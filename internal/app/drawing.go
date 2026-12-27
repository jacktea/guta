package app

import (
	"context"

	"github.com/jacktea/guta/internal/vault"
)

// CreateDrawingDocument creates a standalone Drawing node with an empty valid
// ViewSchema v1 payload and a safe empty SVG preview.
func (a *App) CreateDrawingDocument(ctx context.Context, parentID *string, title string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title:    title,
		ParentID: parentID,
	})
}

// SaveDrawingDocument validates and persists a standalone Drawing node revision.
func (a *App) SaveDrawingDocument(ctx context.Context, docID string, bundle vault.DrawingBundle) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.SaveDrawingDocument(ctx, docID, bundle)
}

// ReadDrawingSchemaJSON returns the raw ViewSchema JSON payload for a Drawing node.
func (a *App) ReadDrawingSchemaJSON(ctx context.Context, docID string) (*vault.Node, []byte, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, nil, err
	}
	return v.ReadDrawingSchemaJSON(ctx, docID)
}

// SaveEmbeddedDrawing validates and records one embedded drawing revision under
// a host KDoc node's sidecars without mutating the KDoc AST.
func (a *App) SaveEmbeddedDrawing(ctx context.Context, hostDocID string, in vault.EmbeddedDrawingInput) (*vault.Node, *vault.EmbeddedDrawingRecord, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, nil, err
	}
	return v.SaveEmbeddedDrawing(ctx, hostDocID, in)
}

// GetEmbeddedDrawing resolves an embedded drawing revision from the active node
// envelopes, falling back to the historical .vault/cache/drawings snapshots.
func (a *App) GetEmbeddedDrawing(ctx context.Context, drawingID string, version int64) (*vault.DrawingData, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.GetDrawing(ctx, drawingID, version)
}

// SaveEmbeddedDrawingAsNode creates a standalone Drawing node from an embedded
// drawing revision, sharing its content-addressed objects.
func (a *App) SaveEmbeddedDrawingAsNode(ctx context.Context, hostDocID, drawingID string, version int64, title string, parentID *string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	return v.CreateDrawingNodeFromEmbedded(ctx, hostDocID, drawingID, version, title, parentID)
}
