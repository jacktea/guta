package sitepublish

import (
	"slices"
	"strings"

	"github.com/jacktea/guta/internal/vault"
)

func unavailableRefText(locale string) string {
	if strings.EqualFold(locale, "en") {
		return "[Unavailable reference]"
	}
	return "[引用内容不可用]"
}

// sanitizeKDocLinks strips documentLink marks and degrades documentRef blocks
// that target nodes outside publishedMap, returning deduplicated valid outlinks
// strictly within the published set.
func sanitizeKDocLinks(body map[string]any, published map[string]vault.Node, locale string) []DocLink {
	if body == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var outlinks []DocLink
	record := func(targetID, blockID string) {
		target, ok := published[targetID]
		if !ok {
			return
		}
		key := targetID + "\x00" + blockID
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		outlinks = append(outlinks, DocLink{
			NodeID:  target.ID,
			Title:   target.Title,
			BlockID: blockID,
			Kind:    string(target.Kind),
			DocType: string(target.DocType),
		})
	}

	placeholder := unavailableRefText(locale)
	var walk func(node map[string]any)
	walk = func(node map[string]any) {
		if node == nil {
			return
		}
		if marks, ok := node["marks"].([]any); ok && len(marks) > 0 {
			kept := make([]any, 0, len(marks))
			for _, rawMark := range marks {
				mark, ok := rawMark.(map[string]any)
				if !ok {
					kept = append(kept, rawMark)
					continue
				}
				if typ, _ := mark["type"].(string); typ == "documentLink" {
					attrs, _ := mark["attrs"].(map[string]any)
					targetID, _ := attrs["documentId"].(string)
					blockID, _ := attrs["blockId"].(string)
					if _, exists := published[targetID]; !exists {
						// Strip link mark, degrading text node to plain text.
						continue
					}
					record(targetID, blockID)
				}
				kept = append(kept, mark)
			}
			if len(kept) == 0 {
				delete(node, "marks")
			} else {
				node["marks"] = kept
			}
		}

		content, ok := node["content"].([]any)
		if !ok {
			return
		}
		for i, rawChild := range content {
			child, ok := rawChild.(map[string]any)
			if !ok {
				continue
			}
			if typ, _ := child["type"].(string); typ == "documentRef" {
				attrs, _ := child["attrs"].(map[string]any)
				targetID, _ := attrs["documentId"].(string)
				blockID, _ := attrs["blockId"].(string)
				if _, exists := published[targetID]; !exists {
					degraded := map[string]any{
						"type": "paragraph",
						"content": []any{
							map[string]any{
								"type": "text",
								"text": placeholder,
							},
						},
					}
					if id, ok := child["id"].(string); ok && id != "" {
						degraded["id"] = id
					}
					content[i] = degraded
					continue
				}
				record(targetID, blockID)
				continue
			}
			walk(child)
		}
	}
	walk(body)

	slices.SortFunc(outlinks, compareDocLinks)
	return outlinks
}

func rebuildBacklinks(docs []DocPayload) {
	indexByID := make(map[string]int, len(docs))
	for i := range docs {
		indexByID[docs[i].ID] = i
	}
	seenByTarget := make(map[string]map[string]struct{})
	for _, src := range docs {
		for _, out := range src.Outlinks {
			ti, ok := indexByID[out.NodeID]
			if !ok || out.NodeID == src.ID {
				continue
			}
			seen := seenByTarget[out.NodeID]
			if seen == nil {
				seen = make(map[string]struct{})
				seenByTarget[out.NodeID] = seen
			}
			key := src.ID + "\x00" + out.BlockID
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			docs[ti].Backlinks = append(docs[ti].Backlinks, DocLink{
				NodeID:  src.ID,
				Title:   src.Title,
				BlockID: out.BlockID,
				Kind:    src.Kind,
				DocType: src.DocType,
			})
		}
	}
	for i := range docs {
		if len(docs[i].Backlinks) > 1 {
			slices.SortFunc(docs[i].Backlinks, compareDocLinks)
		}
	}
}

func compareDocLinks(a, b DocLink) int {
	if c := strings.Compare(a.NodeID, b.NodeID); c != 0 {
		return c
	}
	return strings.Compare(a.BlockID, b.BlockID)
}
