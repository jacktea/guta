package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

// PDFNoTextLayerNotice is the user-facing explanation for scanned/image-only
// PDFs that have no extractable text layer in this phase.
const PDFNoTextLayerNotice = "No text layer detected (scanned/image-only PDF). OCR is not supported yet; only the title and tags are indexed. 未检测到文本层（扫描件/图片型 PDF），暂不支持 OCR，仅索引标题与标签。"

// PDFPage is one 1-based page of text extracted from a PDF document.
type PDFPage struct {
	Page int    `json:"page"`
	Text string `json:"text"`
}

// PDFPageExtraction is the offscreen extractor result for one PDF payload.
type PDFPageExtraction struct {
	Pages []PDFPage `json:"pages"`
}

// PDFPageExtractionRequest identifies the PDF payload to extract.
type PDFPageExtractionRequest struct {
	DocID    string `json:"doc_id"`
	AssetID  string `json:"asset_id"`
	Filename string `json:"filename,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

// PDFPageExtractor extracts deterministic per-page text from one PDF asset.
// Production uses the hidden offscreen WebView; tests inject deterministic fakes.
type PDFPageExtractor interface {
	ExtractPDFPages(ctx context.Context, req PDFPageExtractionRequest) (PDFPageExtraction, error)
}

// PDFPageExtractorFunc adapts a function to PDFPageExtractor.
type PDFPageExtractorFunc func(ctx context.Context, req PDFPageExtractionRequest) (PDFPageExtraction, error)

func (f PDFPageExtractorFunc) ExtractPDFPages(ctx context.Context, req PDFPageExtractionRequest) (PDFPageExtraction, error) {
	return f(ctx, req)
}

// IsPDFNode reports whether node is a generic PDF file document node.
func IsPDFNode(node *Node) bool {
	return isPDFFileNode(node)
}

func isPDFFileNode(node *Node) bool {
	if node == nil || node.Kind != NodeKindDocument || node.EffectiveDocType() != DocTypeFile || node.Blob == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(node.Blob.MimeType), "application/pdf") {
		return true
	}
	name := strings.ToLower(strings.TrimSpace(node.Blob.Filename))
	return strings.HasSuffix(name, ".pdf")
}

func extractPDFContent(ctx context.Context, input ContentExtractionInput) (ExtractedContent, error) {
	node := input.Node
	if !isPDFFileNode(node) {
		return ExtractedContent{}, ErrExtractorNotApplicable
	}
	commentBlocks, commentPages := pdfAnnotationBlocks(ctx, node, input.ReadAsset)
	out := ExtractedContent{}
	if input.Node.Blob == nil || !input.AssetAvailable || input.PDFPageExtractor == nil {
		out.Blocks = commentBlocks
		out.BlockPages = commentPages
		return out, nil
	}
	assetID, err := NormalizeAssetSHA256(node.Blob.AssetID)
	if err != nil {
		return ExtractedContent{}, nil
	}
	res, err := input.PDFPageExtractor.ExtractPDFPages(ctx, PDFPageExtractionRequest{
		DocID:    node.ID,
		AssetID:  assetID,
		Filename: node.Blob.Filename,
		MimeType: node.Blob.MimeType,
	})
	if err != nil {
		return ExtractedContent{}, err
	}
	pages := normalizePDFPages(res.Pages)
	pageBlocks := make([]kdoc.ExtractedBlock, 0, len(pages))
	blockPages := map[string]int{}
	for id, page := range commentPages {
		blockPages[id] = page
	}
	hasText := false
	maxPage := 0
	for _, p := range pages {
		if p.Page > maxPage {
			maxPage = p.Page
		}
		text := normalizePDFPageText(p.Text)
		if text == "" {
			continue
		}
		hasText = true
		blockID := fmt.Sprintf("page_%d", p.Page)
		blockPages[blockID] = p.Page
		pageBlocks = append(pageBlocks, kdoc.ExtractedBlock{
			BlockID:         blockID,
			TopLevelBlockID: blockID,
			BlockType:       "page",
			Text:            text,
		})
	}
	out.Blocks = append(pageBlocks, commentBlocks...)
	out.BlockPages = blockPages
	out.PageCount = maxPage
	if out.PageCount < len(pages) {
		out.PageCount = len(pages)
	}
	out.ExtractionComplete = true
	if len(pages) > 0 && !hasText {
		out.NoTextLayer = true
	}
	return out, nil
}

func normalizePDFPageText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimSpace(text)
}

func normalizePDFPages(in []PDFPage) []PDFPage {
	if len(in) == 0 {
		return nil
	}
	pages := make([]PDFPage, 0, len(in))
	for i, p := range in {
		if p.Page <= 0 {
			p.Page = i + 1
		}
		p.Text = normalizePDFPageText(p.Text)
		pages = append(pages, p)
	}
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].Page < pages[j].Page })
	out := make([]PDFPage, 0, len(pages))
	seen := map[int]bool{}
	for _, p := range pages {
		if p.Page <= 0 || seen[p.Page] {
			continue
		}
		seen[p.Page] = true
		out = append(out, p)
	}
	return out
}

func pdfAnnotationBlocks(ctx context.Context, node *Node, readAsset func(context.Context, string) ([]byte, error)) ([]kdoc.ExtractedBlock, map[string]int) {
	if node == nil || strings.TrimSpace(node.AnnotationsAssetID) == "" || readAsset == nil {
		return nil, nil
	}
	raw, err := readAsset(ctx, node.AnnotationsAssetID)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	return parsePDFAnnotationBlocks(raw)
}

func parsePDFAnnotationBlocks(raw []byte) ([]kdoc.ExtractedBlock, map[string]int) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return nil, nil
	}
	annotations, ok := root["annotations"].([]any)
	if !ok {
		return nil, nil
	}
	blocks := make([]kdoc.ExtractedBlock, 0, len(annotations))
	pages := map[string]int{}
	seen := map[string]int{}
	for i, rawAnn := range annotations {
		ann, ok := rawAnn.(map[string]any)
		if !ok || ann == nil {
			continue
		}
		id := pdfStringValue(ann["id"])
		if id == "" {
			id = fmt.Sprintf("ann_%d", i+1)
		}
		blockID := "pdf_comment_" + id
		if count := seen[blockID]; count > 0 {
			seen[blockID] = count + 1
			blockID = fmt.Sprintf("%s_%d", blockID, count+1)
		} else {
			seen[blockID] = 1
		}
		page := 0
		if idxRaw, ok := ann["pageIndex"]; ok {
			if idx, ok := pdfIntValue(idxRaw); ok && idx >= 0 {
				page = idx + 1
			}
		}
		var parts []string
		if meta, ok := ann["metadata"].(map[string]any); ok {
			if text := pdfTextValue(meta["content"]); text != "" {
				parts = append(parts, text)
			}
		}
		if text := pdfTextValue(ann["content"]); text != "" && !containsString(parts, text) {
			parts = append(parts, text)
		}
		commentsRaw, _ := ann["comments"].([]any)
		if thread, ok := ann["commentThread"].(map[string]any); ok {
			if list, ok := thread["comments"].([]any); ok {
				commentsRaw = list
			}
		}
		for _, rawComment := range commentsRaw {
			comment, ok := rawComment.(map[string]any)
			if !ok || comment == nil {
				continue
			}
			if status := strings.ToLower(strings.TrimSpace(pdfStringValue(comment["status"]))); status == "deleted" {
				continue
			}
			text := pdfCommentText(comment["content"])
			if text == "" {
				continue
			}
			if author := strings.TrimSpace(pdfStringValue(comment["authorName"])); author != "" {
				text = author + ": " + text
			}
			parts = append(parts, text)
		}
		text := strings.TrimSpace(strings.Join(parts, "\n"))
		if text == "" {
			continue
		}
		blocks = append(blocks, kdoc.ExtractedBlock{
			BlockID:         blockID,
			TopLevelBlockID: blockID,
			BlockType:       "pdf_comment",
			Text:            text,
		})
		pages[blockID] = page
	}
	return blocks, pages
}

var pdfHTMLTagPattern = regexp.MustCompile(`<[^>]+>`)

func pdfCommentText(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		if text := strings.TrimSpace(pdfStringValue(v["text"])); text != "" {
			return text
		}
		if html := strings.TrimSpace(pdfStringValue(v["html"])); html != "" {
			return strings.TrimSpace(pdfHTMLTagPattern.ReplaceAllString(html, " "))
		}
	}
	return ""
}

func pdfTextValue(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		return pdfCommentText(v)
	}
	return ""
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func pdfStringValue(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func pdfIntValue(raw any) (int, bool) {
	switch v := raw.(type) {
	case float64:
		if float64(int(v)) == v {
			return int(v), true
		}
	case float32:
		if float32(int(v)) == v {
			return int(v), true
		}
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n, true
		}
	}
	return 0, false
}
