package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jacktea/gota/internal/vault"
)

// ConvertNodeToKDoc converts an existing markdown or DOCX node in place into a
// KDoc node (validating the KDoc body, incrementing Rev, reindexing).
func (a *App) ConvertNodeToKDoc(ctx context.Context, nodeID string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	nodeID = strings.TrimSpace(nodeID)
	node, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Kind != vault.NodeKindDocument || node.Payload == nil {
		return nil, ErrUnsupportedConversion
	}
	var conv *convertedKDoc
	switch node.EffectiveDocType() {
	case vault.DocTypeMarkdown:
		_, raw, err := v.ReadObjectBytes(ctx, node.Payload.ObjectID)
		if err != nil {
			return nil, err
		}
		conv, err = buildMarkdownKDoc(ctx, v, "", node.Payload.Filename, raw, node.Title)
		if err != nil {
			return nil, err
		}
	case vault.DocTypeFile:
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(node.Payload.Filename), "."))
		_, raw, err := v.ReadObjectBytes(ctx, node.Payload.ObjectID)
		if err != nil {
			return nil, err
		}
		switch ext {
		case "docx":
			conv, err = buildDocxKDoc(ctx, v, node.Payload.Filename, raw, node.Title)
			if err != nil {
				return nil, err
			}
		case "md", "markdown":
			conv, err = buildMarkdownKDoc(ctx, v, "", node.Payload.Filename, raw, node.Title)
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedConversion, node.Payload.Filename)
		}
	default:
		return nil, fmt.Errorf("%w: doc_type %s", ErrUnsupportedConversion, node.EffectiveDocType())
	}
	updated, err := v.ConvertNodeToKDoc(ctx, nodeID, conv.Body)
	if err != nil {
		return nil, err
	}
	a.invalidateExternalSession(nodeID)
	a.triggerSyncAfterWrite()
	return updated, nil
}
