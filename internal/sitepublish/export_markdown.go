package sitepublish

import (
	"fmt"
	"regexp"
	"strings"

	mdtransfer "github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/gota/internal/vault"
)

var mygoAssetURIPattern = regexp.MustCompile(`(?i)mygo://asset/([0-9a-f]{64})`)

// normalizeMarkdownAssetURIs rewrites mygo://asset/<sha256> to lowercase
// kdoc://asset/<sha256> so DocFabric/pkg/transfer/markdown preserves them as
// asset references instead of stripping an unrecognized scheme.
func normalizeMarkdownAssetURIs(src string) string {
	return mygoAssetURIPattern.ReplaceAllStringFunc(src, func(match string) string {
		sub := mygoAssetURIPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		return "kdoc://asset/" + strings.ToLower(sub[1])
	})
}

func hasYAMLFrontmatter(src string) bool {
	s := strings.TrimPrefix(src, "\xEF\xBB\xBF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return false
	}
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" || trimmed == "..." {
			return true
		}
	}
	return false
}

func stripEmptyFrontmatter(src string) (string, bool) {
	s := strings.TrimPrefix(src, "\xEF\xBB\xBF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return s, false
	}
	lines := strings.Split(s, "\n")
	if len(lines) >= 2 && (strings.TrimSpace(lines[1]) == "---" || strings.TrimSpace(lines[1]) == "...") {
		return strings.TrimLeft(strings.Join(lines[2:], "\n"), "\n"), true
	}
	return s, false
}

type mdConverted struct {
	body    map[string]any
	anchors map[string]string
}

// convertMarkdownToKDoc applies all 4 spec engineering rules:
//  1. Normalize mygo://asset/<sha256> -> kdoc://asset/<sha256>.
//  2. Strip YAML frontmatter so it never renders raw at the top of the body.
//  3. Call DocFabric/pkg/transfer/markdown.ParseBlocks (retaining top-level H1).
//  4. Align vault.ParseMarkdownSections sec_<n> anchors to KDoc block IDs.
func convertMarkdownToKDoc(raw []byte) (mdConverted, error) {
	original := string(raw)
	hadFrontmatter := hasYAMLFrontmatter(original)
	sections := vault.ParseMarkdownSections(raw)

	src := normalizeMarkdownAssetURIs(original)
	if cleaned, strippedEmpty := stripEmptyFrontmatter(src); strippedEmpty {
		src = cleaned
	}

	blocks, err := mdtransfer.ParseBlocks(src)
	if err != nil {
		return mdConverted{}, fmt.Errorf("convert markdown: %w", err)
	}

	content := make([]any, 0, len(blocks))
	for _, blk := range blocks {
		content = append(content, map[string]any(blk))
	}
	body := map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": content,
	}

	anchors := alignMarkdownSectionAnchors(sections, content, hadFrontmatter)
	return mdConverted{
		body:    body,
		anchors: anchors,
	}, nil
}

type kdocHeadingInfo struct {
	id    string
	level int
	text  string
}

func alignMarkdownSectionAnchors(sections []vault.MarkdownSection, blocks []any, hadFrontmatter bool) map[string]string {
	if len(sections) == 0 || len(blocks) == 0 {
		return nil
	}

	var headings []kdocHeadingInfo
	firstNonHeadingID := ""
	for i, raw := range blocks {
		blk, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id, _ := blk["id"].(string)
		typ, _ := blk["type"].(string)
		if i == 0 && typ != "heading" && id != "" {
			firstNonHeadingID = id
		}
		if typ != "heading" || id == "" {
			continue
		}
		attrs, _ := blk["attrs"].(map[string]any)
		level := 0
		switch lv := attrs["level"].(type) {
		case float64:
			level = int(lv)
		case int:
			level = lv
		case int64:
			level = int(lv)
		}
		headings = append(headings, kdocHeadingInfo{
			id:    id,
			level: level,
			text:  strings.TrimSpace(extractKDocPlainText(blk)),
		})
	}

	anchors := make(map[string]string)
	cursor := 0
	for i, sec := range sections {
		if sec.Anchor == "" {
			continue
		}
		if sec.Level == 0 {
			if i == 0 && !hadFrontmatter && firstNonHeadingID != "" {
				anchors[sec.Anchor] = firstNonHeadingID
			}
			continue
		}
		wantHeading := strings.TrimSpace(sec.Heading)
		matched := -1
		for j := cursor; j < len(headings); j++ {
			if headings[j].level == sec.Level && strings.EqualFold(headings[j].text, wantHeading) {
				matched = j
				break
			}
		}
		if matched < 0 && cursor < len(headings) {
			matched = cursor
		}
		if matched >= 0 {
			anchors[sec.Anchor] = headings[matched].id
			cursor = matched + 1
		}
	}
	if len(anchors) == 0 {
		return nil
	}
	return anchors
}
