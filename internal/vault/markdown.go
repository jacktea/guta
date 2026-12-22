package vault

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

// MarkdownSection is one lightweight section shard of a native Markdown
// document anchored at sec_<n>.
type MarkdownSection struct {
	BlockID   string `json:"block_id"`
	Anchor    string `json:"anchor"`
	Index     int    `json:"index"`
	Level     int    `json:"heading_level,omitempty"`
	Heading   string `json:"heading,omitempty"`
	Text      string `json:"text"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

var markdownDocumentRefPattern = regexp.MustCompile(`(?i)kdoc://doc/([A-Za-z0-9][A-Za-z0-9_-]{0,127})(?:#([A-Za-z0-9_.:-]+))?`)

func parseATXHeading(line string) (level int, text string, ok bool) {
	trimmedLeft := strings.TrimLeft(line, " ")
	if len(line)-len(trimmedLeft) > 3 {
		return 0, "", false
	}
	if !strings.HasPrefix(trimmedLeft, "#") {
		return 0, "", false
	}
	i := 0
	for i < len(trimmedLeft) && trimmedLeft[i] == '#' {
		i++
	}
	if i == 0 || i > 6 {
		return 0, "", false
	}
	if i < len(trimmedLeft) && trimmedLeft[i] != ' ' && trimmedLeft[i] != '\t' {
		return 0, "", false
	}
	rest := strings.TrimSpace(trimmedLeft[i:])
	// Strip an optional closing hash sequence preceded by whitespace.
	if strings.HasSuffix(rest, "#") {
		trimmedRight := strings.TrimRight(rest, "#")
		if trimmedRight == "" || strings.HasSuffix(trimmedRight, " ") || strings.HasSuffix(trimmedRight, "\t") {
			rest = strings.TrimSpace(trimmedRight)
		}
	}
	return i, rest, true
}

func isFenceLine(line string) (marker byte, length int, ok bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return 0, 0, false
	}
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		marker = trimmed[0]
		n := 0
		for n < len(trimmed) && trimmed[n] == marker {
			n++
		}
		if n >= 3 {
			return marker, n, true
		}
	}
	return 0, 0, false
}

func trimBlankEdgeLines(lines []string) []string {
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

// ParseMarkdownSections splits raw Markdown into sec_<n> sections at ATX
// headings while ignoring headings inside fenced code blocks. The preamble
// before the first heading becomes its own section when non-empty.
func ParseMarkdownSections(content []byte) []MarkdownSection {
	normalized := strings.ReplaceAll(string(content), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if normalized == "" {
		return nil
	}
	lines := strings.Split(normalized, "\n")
	// A trailing newline produces a final empty element that should not count.
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var sections []MarkdownSection
	var (
		currentLines []string
		currentStart int
		currentLevel int
		currentHead  string
		currentSet   bool
		fenceMarker  byte
		fenceLen     int
	)
	flush := func(endLine int) {
		if !currentSet {
			return
		}
		trimmed := trimBlankEdgeLines(currentLines)
		if len(trimmed) == 0 {
			currentLines = nil
			currentSet = false
			currentLevel = 0
			currentHead = ""
			return
		}
		idx := len(sections) + 1
		anchor := fmt.Sprintf("sec_%d", idx)
		sections = append(sections, MarkdownSection{
			BlockID:   anchor,
			Anchor:    anchor,
			Index:     idx,
			Level:     currentLevel,
			Heading:   currentHead,
			Text:      strings.Join(trimmed, "\n"),
			StartLine: currentStart,
			EndLine:   endLine,
		})
		currentLines = nil
		currentSet = false
		currentLevel = 0
		currentHead = ""
	}

	for i, line := range lines {
		lineNo := i + 1
		if marker, n, ok := isFenceLine(line); ok {
			if fenceMarker == 0 {
				fenceMarker = marker
				fenceLen = n
			} else if marker == fenceMarker && n >= fenceLen {
				fenceMarker = 0
				fenceLen = 0
			}
			if !currentSet {
				currentSet = true
				currentStart = lineNo
			}
			currentLines = append(currentLines, line)
			continue
		}
		if fenceMarker == 0 {
			if level, heading, ok := parseATXHeading(line); ok {
				flush(lineNo - 1)
				currentSet = true
				currentStart = lineNo
				currentLevel = level
				currentHead = heading
				currentLines = []string{line}
				continue
			}
		}
		if !currentSet {
			if strings.TrimSpace(line) == "" {
				continue
			}
			currentSet = true
			currentStart = lineNo
		}
		currentLines = append(currentLines, line)
	}
	flush(len(lines))
	return sections
}

// ExtractMarkdownDocumentLinks extracts kdoc://doc/<node_id>[#<anchor>]
// references from Markdown text in document order, attributing each to its
// containing section block.
func ExtractMarkdownDocumentLinks(content []byte, sections []MarkdownSection) []kdoc.DocumentLinkRef {
	if len(content) == 0 {
		return nil
	}
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	matches := markdownDocumentRefPattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []kdoc.DocumentLinkRef
	seenOcc := 0
	for _, m := range matches {
		start := m[0]
		if start > 0 && isRFC3986SchemeChar(text[start-1]) {
			continue
		}
		docID := text[m[2]:m[3]]
		if !IsValidNodeID(docID) {
			continue
		}
		fragment := ""
		if m[4] >= 0 && m[5] >= 0 {
			fragment = strings.TrimSpace(text[m[4]:m[5]])
		}
		seenOcc++
		sourceBlock := markdownSectionForOffset(text, sections, start)
		out = append(out, kdoc.DocumentLinkRef{
			OccurrenceID:  fmt.Sprintf("md_link_%d", seenOcc),
			SourceBlockID: sourceBlock,
			DocumentID:    docID,
			BlockID:       fragment,
		})
	}
	return out
}

func markdownSectionForOffset(normalized string, sections []MarkdownSection, offset int) string {
	if len(sections) == 0 {
		return ""
	}
	if offset > len(normalized) {
		offset = len(normalized)
	}
	lineNo := 1 + strings.Count(normalized[:offset], "\n")
	for _, sec := range sections {
		if lineNo >= sec.StartLine && lineNo <= sec.EndLine {
			return sec.BlockID
		}
	}
	if len(sections) > 0 {
		return sections[len(sections)-1].BlockID
	}
	return ""
}
