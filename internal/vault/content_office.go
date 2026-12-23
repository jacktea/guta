package vault

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/DocFabric/pkg/transfer/docx"
)

const (
	docxMimeType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	pptxMimeType = "application/vnd.openxmlformats-officedocument.presentationml.presentation"

	maxPPTXEntries            = 4096
	maxPPTXUncompressedBytes  = int64(256 << 20)
	maxPPTXExpansionRatio     = 20
	maxOfficeExtractedTextLen = 4 << 20
)

func fileNodeExtension(node *Node) string {
	if node == nil || node.Payload == nil {
		return ""
	}
	name := strings.TrimSpace(node.Payload.Filename)
	if name == "" {
		return ""
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(strings.ReplaceAll(name, "\\", "/")), "."))
	return ext
}

func isDocxFileNode(node *Node) bool {
	if node == nil || node.Payload == nil {
		return false
	}
	if fileNodeExtension(node) == "docx" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(node.Payload.MimeType), docxMimeType)
}

func isPptxFileNode(node *Node) bool {
	if node == nil || node.Payload == nil {
		return false
	}
	if fileNodeExtension(node) == "pptx" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(node.Payload.MimeType), pptxMimeType)
}

func blockPlainText(block map[string]any) string {
	if block == nil {
		return ""
	}
	var out strings.Builder
	collectBlockPlainText(block, &out)
	return strings.TrimSpace(out.String())
}

func collectBlockPlainText(node map[string]any, out *strings.Builder) {
	if node == nil {
		return
	}
	typ, _ := node["type"].(string)
	switch typ {
	case "text":
		if text, ok := node["text"].(string); ok {
			out.WriteString(text)
		}
		return
	case "hardBreak":
		out.WriteByte('\n')
		return
	case "inlineMath", "mathBlock":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if latex, ok := attrs["latex"].(string); ok && latex != "" {
				out.WriteString(latex)
				if typ == "mathBlock" {
					out.WriteByte('\n')
				}
			}
		}
		return
	case "mermaidBlock":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if code, ok := attrs["code"].(string); ok && code != "" {
				out.WriteString(code)
				out.WriteByte('\n')
			}
		}
		return
	case "image":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if alt, ok := attrs["altText"].(string); ok && alt != "" {
				out.WriteString(alt)
				out.WriteByte('\n')
			}
		}
		return
	case "divider", "snippetRef", "documentRef", "apiRef", "embed", "attachment", "mention":
		return
	case "tab":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if label, ok := attrs["label"].(string); ok && label != "" {
				out.WriteString(label)
				out.WriteByte('\n')
			}
		}
	case "details":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if summary, ok := attrs["summary"].(string); ok && summary != "" {
				out.WriteString(summary)
				out.WriteByte('\n')
			}
		}
	}
	if content, ok := node["content"].([]any); ok {
		for _, raw := range content {
			child, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			collectBlockPlainText(child, out)
		}
		if typ == "paragraph" || typ == "heading" || typ == "codeBlock" {
			out.WriteByte('\n')
		}
	}
}

func blockHeadingLevel(block map[string]any) int {
	attrs, _ := block["attrs"].(map[string]any)
	if attrs == nil {
		return 0
	}
	switch n := attrs["level"].(type) {
	case float64:
		if n > 0 {
			return int(n)
		}
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

func sectionsFromKDocBlockList(body map[string]any) ([]ExtractedBlock, []ExtractedHeading, string) {
	if body == nil {
		return nil, nil, ""
	}
	content, _ := body["content"].([]any)
	var (
		blocks   []ExtractedBlock
		headings []ExtractedHeading
		plain    []string

		curParts    []string
		curLevel    int
		curHeading  string
		curHasBlock bool
	)
	flush := func() {
		if !curHasBlock {
			return
		}
		text := strings.TrimSpace(strings.Join(curParts, "\n\n"))
		curParts = nil
		curHasBlock = false
		level := curLevel
		heading := curHeading
		curLevel = 0
		curHeading = ""
		if text == "" {
			return
		}
		idx := len(blocks) + 1
		id := fmt.Sprintf("sec_%d", idx)
		blocks = append(blocks, ExtractedBlock{
			BlockID:         id,
			TopLevelBlockID: id,
			BlockType:       "section",
			HeadingLevel:    level,
			Text:            text,
		})
		if level > 0 && heading != "" {
			headings = append(headings, ExtractedHeading{BlockID: id, Level: level, Text: heading})
		}
		plain = append(plain, text)
	}
	for _, raw := range content {
		blk, ok := raw.(map[string]any)
		if !ok || blk == nil {
			continue
		}
		typ, _ := blk["type"].(string)
		text := blockPlainText(blk)
		if typ == "heading" {
			flush()
			level := blockHeadingLevel(blk)
			if level <= 0 {
				level = 1
			}
			curLevel = level
			curHeading = strings.TrimSpace(text)
			curHasBlock = true
			if text != "" {
				curParts = append(curParts, text)
			}
			continue
		}
		if text == "" {
			continue
		}
		if curLevel == 0 {
			// Paragraph blocks outside any heading become their own sec_<n>
			// shard ("段落组"), keeping stable paragraph-level anchors.
			flush()
			curHasBlock = true
			curParts = append(curParts, text)
			flush()
			continue
		}
		curHasBlock = true
		curParts = append(curParts, text)
	}
	flush()
	return blocks, headings, strings.Join(plain, "\n\n")
}

// extractDOCXContent is the built-in ContentExtractor for DOCX file nodes. It
// reuses DocFabric's pure-Go DOCX parser to recover section/paragraph text and
// degrades gracefully into an extraction warning for encrypted/corrupt packages.
func extractDOCXContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	if ctx != nil && ctx.Err() != nil {
		return ExtractedContent{}, ctx.Err()
	}
	raw, err := input.ReadPayload(ctx)
	if err != nil {
		return ExtractedContent{}, err
	}
	filename := ""
	if input.Node != nil && input.Node.Payload != nil {
		filename = input.Node.Payload.Filename
	}
	parsed, err := docx.Parse(raw, docx.ParseOptions{FileName: filename})
	if err != nil {
		return ExtractedContent{
			Warnings: []string{"DOCX package could not be parsed: " + err.Error()},
		}, nil
	}
	blocks, headings, plain := sectionsFromKDocBlockList(parsed.Body)
	if len(plain) > maxOfficeExtractedTextLen {
		plain = plain[:maxOfficeExtractedTextLen]
	}
	return ExtractedContent{
		Blocks:    blocks,
		Headings:  headings,
		PlainText: plain,
	}, nil
}

var (
	pptxSlideEntryPattern = regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)
	pptxNotesEntryPattern = regexp.MustCompile(`^ppt/notesSlides/notesSlide(\d+)\.xml$`)
	pptxRelsEntryPattern  = regexp.MustCompile(`^ppt/slides/_rels/slide(\d+)\.xml\.rels$`)
	pptxNotesTargetRegex  = regexp.MustCompile(`notesSlide(\d+)\.xml`)
)

type pptxPackage struct {
	entries       map[string]*zip.File
	slideNumbers  []int
	notesByNumber map[int]string
}

func readPPTXPackage(raw []byte) (*pptxPackage, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty PPTX package")
	}
	// Encrypted OOXML packages are OLE compound documents rather than ZIP
	// archives; zip.NewReader rejects them cleanly.
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("PPTX package is encrypted or corrupt: %w", err)
	}
	if len(zr.File) > maxPPTXEntries {
		return nil, fmt.Errorf("PPTX package has too many entries: %d", len(zr.File))
	}
	pkg := &pptxPackage{
		entries:       make(map[string]*zip.File),
		notesByNumber: make(map[int]string),
	}
	slideSeen := map[int]bool{}
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("PPTX package contains forbidden symlink entry %q", f.Name)
		}
		clean := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if clean == "" || strings.HasPrefix(f.Name, "/") || strings.Contains(clean, "..") {
			return nil, fmt.Errorf("PPTX package contains unsafe entry path %q", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(clean, "/") {
			continue
		}
		if pptxSlideEntryPattern.MatchString(clean) ||
			pptxNotesEntryPattern.MatchString(clean) ||
			pptxRelsEntryPattern.MatchString(clean) {
			pkg.entries[clean] = f
		}
		if m := pptxSlideEntryPattern.FindStringSubmatch(clean); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && !slideSeen[n] {
				slideSeen[n] = true
				pkg.slideNumbers = append(pkg.slideNumbers, n)
			}
		}
	}
	sort.Ints(pkg.slideNumbers)
	return pkg, nil
}

func (p *pptxPackage) readEntry(f *zip.File, remaining *int64) ([]byte, error) {
	budget := *remaining
	if budget > maxPPTXUncompressedBytes {
		budget = maxPPTXUncompressedBytes
	}
	data, err := transfer.ReadZipEntryBounded(f, budget, maxPPTXExpansionRatio, transfer.ZipBombRatioThreshold)
	if err != nil {
		return nil, err
	}
	*remaining -= int64(len(data))
	return data, nil
}

func (p *pptxPackage) notesTargetForSlide(slideNum int, remaining *int64) (int, bool) {
	relsName := fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", slideNum)
	f, ok := p.entries[relsName]
	if !ok {
		return slideNum, true
	}
	data, err := p.readEntry(f, remaining)
	if err != nil {
		return slideNum, true
	}
	if m := pptxNotesTargetRegex.FindSubmatch(data); m != nil {
		if n, err := strconv.Atoi(string(m[1])); err == nil && n > 0 {
			return n, true
		}
	}
	return slideNum, true
}

// extractDrawingMLText extracts human-readable text runs from one DrawingML
// OOXML part, preserving paragraph boundaries.
func extractDrawingMLText(data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		lines  []string
		para   strings.Builder
		inText bool
		inPara bool
		hasAny bool
	)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				inPara = true
				para.Reset()
			case "t":
				inText = true
			case "br":
				para.WriteByte('\n')
			}
		case xml.CharData:
			if inText {
				hasAny = true
				para.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				line := strings.TrimSpace(para.String())
				if line != "" {
					lines = append(lines, line)
				}
				para.Reset()
				inPara = false
			}
		}
	}
	if inPara {
		if line := strings.TrimSpace(para.String()); line != "" {
			lines = append(lines, line)
		}
	}
	if !hasAny {
		return "", nil
	}
	return strings.Join(lines, "\n"), nil
}

// extractPPTXContent is the built-in ContentExtractor for PPTX file nodes. It
// parses slide_N body text and speaker notes using only archive/zip +
// encoding/xml, degrading gracefully with warnings for encrypted/corrupt
// packages or malformed slide parts.
func extractPPTXContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	if ctx != nil && ctx.Err() != nil {
		return ExtractedContent{}, ctx.Err()
	}
	raw, err := input.ReadPayload(ctx)
	if err != nil {
		return ExtractedContent{}, err
	}
	pkg, err := readPPTXPackage(raw)
	if err != nil {
		return ExtractedContent{Warnings: []string{err.Error()}}, nil
	}
	var (
		blocks   []ExtractedBlock
		plain    []string
		warnings []string
	)
	remaining := maxPPTXUncompressedBytes
	for _, slideNum := range pkg.slideNumbers {
		if ctx != nil && ctx.Err() != nil {
			return ExtractedContent{}, ctx.Err()
		}
		slideName := fmt.Sprintf("ppt/slides/slide%d.xml", slideNum)
		slideFile, ok := pkg.entries[slideName]
		if !ok {
			continue
		}
		slideData, err := pkg.readEntry(slideFile, &remaining)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", slideName, err))
			continue
		}
		bodyText, err := extractDrawingMLText(slideData)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: malformed slide XML: %v", slideName, err))
			continue
		}
		notesText := ""
		notesNum, _ := pkg.notesTargetForSlide(slideNum, &remaining)
		notesName := fmt.Sprintf("ppt/notesSlides/notesSlide%d.xml", notesNum)
		if notesFile, ok := pkg.entries[notesName]; ok {
			notesData, nerr := pkg.readEntry(notesFile, &remaining)
			if nerr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", notesName, nerr))
			} else if parsedNotes, perr := extractDrawingMLText(notesData); perr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: malformed notes XML: %v", notesName, perr))
			} else {
				notesText = parsedNotes
			}
		}
		text := strings.TrimSpace(bodyText)
		if strings.TrimSpace(notesText) != "" {
			if text != "" {
				text += "\n\n"
			}
			text += "Speaker notes:\n" + strings.TrimSpace(notesText)
		}
		if text == "" {
			continue
		}
		if len(text) > maxOfficeExtractedTextLen {
			text = text[:maxOfficeExtractedTextLen]
		}
		blockID := fmt.Sprintf("slide_%d", slideNum)
		blocks = append(blocks, ExtractedBlock{
			BlockID:         blockID,
			TopLevelBlockID: blockID,
			BlockType:       "slide",
			Text:            text,
		})
		plain = append(plain, text)
	}
	if len(blocks) == 0 && len(warnings) == 0 {
		if len(pkg.slideNumbers) == 0 {
			warnings = append(warnings, "PPTX package contains no slides")
		}
	}
	return ExtractedContent{
		Blocks:    blocks,
		PlainText: strings.Join(plain, "\n\n"),
		Warnings:  warnings,
	}, nil
}
