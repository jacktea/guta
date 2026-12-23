package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/DocFabric/pkg/transfer/docx"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/DocFabric/pkg/transfer/nativepkg"
	"github.com/jacktea/gota/internal/vault"
)

var (
	// ErrUnsupportedImportFormat indicates the file extension is not a supported import format.
	ErrUnsupportedImportFormat = errors.New("app: unsupported import format")
	// ErrImportFileRequired indicates ImportFileRequest.FilePath was empty.
	ErrImportFileRequired = errors.New("app: import file path is required")
	// ErrInvalidDrawingFile indicates a .drawing.json file failed ViewSchema validation.
	ErrInvalidDrawingFile = errors.New("app: invalid drawing file")
)

var (
	pureAssetSHA256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	safeImportExtPattern   = regexp.MustCompile(`^[a-z0-9]{1,12}$`)
)

// ImportFileRequest selects one offline file to import under a vault parent node.
type ImportFileRequest struct {
	FilePath       string  `json:"file_path"`
	ParentID       *string `json:"parent_id,omitempty"`
	Title          string  `json:"title,omitempty"`
	PreserveFormat *bool   `json:"preserve_format,omitempty"`
}

// preserveFormat reports whether the file should be stored as its native
// document type (default) instead of converting to KDoc.
func (r ImportFileRequest) preserveFormat() bool {
	return r.PreserveFormat == nil || *r.PreserveFormat
}

// ImportWarningInfo is the IPC/JSON-facing structured import degradation warning.
type ImportWarningInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}

// ImportResult reports all vault nodes, objects, drawings, and warnings produced
// by an offline import operation.
type ImportResult struct {
	Format       string                  `json:"format"`
	Title        string                  `json:"title"`
	RootNodeID   string                  `json:"root_node_id,omitempty"`
	RootNodeIDs  []string                `json:"root_node_ids,omitempty"`
	NodeIDs      []string                `json:"node_ids"`
	SourceSHA256 string                  `json:"source_sha256,omitempty"`
	ByteSize     int64                   `json:"byte_size,omitempty"`
	Warnings     []ImportWarningInfo     `json:"warnings,omitempty"`
	Objects      []vault.ObjectRecord    `json:"objects,omitempty"`
	Drawings     []vault.DrawingSnapshot `json:"drawings,omitempty"`
}

type importState struct {
	ctx      context.Context
	v        *vault.Vault
	warnings []ImportWarningInfo
	warnSeen map[string]bool

	objects    []vault.ObjectRecord
	objectSeen map[string]bool
	drawings   []vault.DrawingSnapshot
	drawingSet map[string]bool
}

func newImportState(ctx context.Context, v *vault.Vault) *importState {
	return &importState{
		ctx:        ctx,
		v:          v,
		warnSeen:   make(map[string]bool),
		objectSeen: make(map[string]bool),
		drawingSet: make(map[string]bool),
	}
}

func (s *importState) warn(code, message, path string) {
	key := code + "|" + path + "|" + message
	if s.warnSeen[key] {
		return
	}
	s.warnSeen[key] = true
	if len(s.warnings) >= transfer.MaxImportWarnings {
		return
	}
	s.warnings = append(s.warnings, ImportWarningInfo{Code: code, Message: message, Path: path})
}

func (s *importState) addTransferWarnings(list []transfer.ImportWarning) {
	for _, w := range list {
		s.warn(string(w.Code), w.Message, w.Path)
	}
}

func (s *importState) storeImage(filename, mediaType string, data []byte) (*vault.ObjectRecord, error) {
	rec, err := s.v.StoreImportedObject(s.ctx, filename, mediaType, data)
	if err != nil {
		return nil, err
	}
	if !s.objectSeen[rec.SHA256] {
		s.objectSeen[rec.SHA256] = true
		s.objects = append(s.objects, *rec)
	}
	return rec, nil
}

func (s *importState) storeDrawing(in vault.DrawingInput) (*vault.DrawingSnapshot, error) {
	snap, err := s.v.StoreDrawing(s.ctx, in)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s#%d", snap.DrawingID, snap.Version)
	if !s.drawingSet[key] {
		s.drawingSet[key] = true
		s.drawings = append(s.drawings, *snap)
	}
	return snap, nil
}

func (s *importState) storeBlobForImport(filename, mediaType string, data []byte) (*vault.ObjectRecord, error) {
	rec, err := s.v.StoreBlobObject(s.ctx, filename, mediaType, data)
	if err != nil {
		return nil, err
	}
	if !s.objectSeen[rec.SHA256] {
		s.objectSeen[rec.SHA256] = true
		s.objects = append(s.objects, *rec)
	}
	return rec, nil
}

// embeddedDrawingSidecarsForBody content-addresses imported drawingBlock revisions
// into objects/ and returns the host KDoc envelope sidecars map. The KDoc V1 AST
// itself is preserved verbatim.
func (s *importState) embeddedDrawingSidecarsForBody(body map[string]any) (map[string]vault.ObjectRef, error) {
	idx := kdoc.ExtractIndex(body)
	if len(idx.DrawingRefs) == 0 {
		return nil, nil
	}
	out := make(map[string]vault.ObjectRef)
	for _, ref := range idx.DrawingRefs {
		data, err := s.v.GetDrawing(s.ctx, ref.DrawingID, ref.Version)
		if err != nil {
			continue
		}
		meta := make(map[string]any)
		if title := strings.TrimSpace(data.Snapshot.Title); title != "" {
			meta["title"] = title
		}
		widthPx := data.Snapshot.WidthPx
		heightPx := data.Snapshot.HeightPx
		var schemaKey, svgKey, pngKey string
		if len(data.Schema) > 0 {
			rec, rerr := s.storeBlobForImport(
				fmt.Sprintf("%s-v%d.drawing.json", ref.DrawingID, ref.Version),
				vault.DrawingMimeType,
				data.Schema,
			)
			if rerr != nil {
				return nil, rerr
			}
			schemaKey = vault.EmbeddedDrawingSidecarKey(ref.DrawingID, ref.Version, "schema")
			out[schemaKey] = vault.ObjectRef{
				ObjectID: rec.SHA256,
				MimeType: rec.MediaType,
				ByteSize: rec.ByteSize,
			}
		}
		if len(data.SVG) > 0 {
			rec, rerr := s.storeBlobForImport(
				fmt.Sprintf("%s-v%d.svg", ref.DrawingID, ref.Version),
				"image/svg+xml",
				data.SVG,
			)
			if rerr != nil {
				return nil, rerr
			}
			svgKey = vault.EmbeddedDrawingSidecarKey(ref.DrawingID, ref.Version, "svg")
			out[svgKey] = vault.ObjectRef{
				ObjectID: rec.SHA256,
				MimeType: rec.MediaType,
				ByteSize: rec.ByteSize,
			}
			if widthPx <= 0 || heightPx <= 0 {
				widthPx, heightPx = transfer.ExtractSVGDimensions(data.SVG)
			}
		}
		if len(data.PNG) > 0 {
			rec, rerr := s.storeBlobForImport(
				fmt.Sprintf("%s-v%d.png", ref.DrawingID, ref.Version),
				"image/png",
				data.PNG,
			)
			if rerr != nil {
				return nil, rerr
			}
			pngKey = vault.EmbeddedDrawingSidecarKey(ref.DrawingID, ref.Version, "png")
			out[pngKey] = vault.ObjectRef{
				ObjectID: rec.SHA256,
				MimeType: rec.MediaType,
				ByteSize: rec.ByteSize,
			}
		}
		if widthPx > 0 {
			meta["width_px"] = widthPx
		}
		if heightPx > 0 {
			meta["height_px"] = heightPx
		}
		metaKey := schemaKey
		if metaKey == "" {
			if pngKey != "" {
				metaKey = pngKey
			} else {
				metaKey = svgKey
			}
		}
		if metaKey != "" && len(meta) > 0 {
			entry := out[metaKey]
			entry.Meta = meta
			out[metaKey] = entry
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// ImportFile imports a local file into the active vault. By default
// (preserve_format=true) .md becomes a native markdown Node, valid
// .drawing.json becomes a drawing Node, and .pdf/.docx/.pptx/other safe files
// create streamed blob-backed file Nodes. preserve_format=false keeps the
// legacy convert-to-KDoc path for .md/.docx (.dfpkg always imports as a package).
func (a *App) ImportFile(ctx context.Context, req ImportFileRequest) (*ImportResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	filePath := strings.TrimSpace(req.FilePath)
	if filePath == "" {
		return nil, ErrImportFileRequired
	}
	if req.ParentID != nil {
		trimmed := strings.TrimSpace(*req.ParentID)
		if trimmed == "" {
			req.ParentID = nil
		} else {
			req.ParentID = &trimmed
		}
	}
	base := filepath.Base(filePath)
	lowerBase := strings.ToLower(base)
	ext := strings.ToLower(filepath.Ext(base))

	// DFPKG is a multi-node package format and always uses the package importer.
	if ext == ".dfpkg" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("app: read import file: %w", err)
		}
		return a.importDFPKG(ctx, v, base, raw, req)
	}
	if req.preserveFormat() {
		switch {
		case ext == ".md" || ext == ".markdown":
			return a.importPreservedMarkdown(ctx, v, filePath, base, req)
		case strings.HasSuffix(lowerBase, ".drawing.json"):
			return a.importPreservedDrawing(ctx, v, filePath, base, req)
		default:
			return a.importPreservedFile(ctx, v, filePath, base, ext, req)
		}
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("app: read import file: %w", err)
	}
	switch ext {
	case ".md", ".markdown":
		return a.importMarkdown(ctx, v, filePath, base, raw, req)
	case ".docx":
		return a.importDocx(ctx, v, base, raw, req)
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedImportFormat, ext)
	}
}

func (a *App) importPreservedMarkdown(ctx context.Context, v *vault.Vault, filePath, base string, req ImportFileRequest) (*ImportResult, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("app: read import file: %w", err)
	}
	rec, err := v.StoreBlobObject(ctx, base, "text/markdown", raw)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		for _, sec := range vault.ParseMarkdownSections(raw) {
			if sec.Level > 0 && strings.TrimSpace(sec.Heading) != "" {
				title = sec.Heading
				break
			}
		}
	}
	if title == "" {
		title = transfer.TitleFromFilename(base)
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeMarkdown,
		Title:    title,
		ParentID: req.ParentID,
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: base,
			MimeType: rec.MediaType,
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		return nil, err
	}
	return &ImportResult{
		Format:       "md",
		Title:        node.Title,
		RootNodeID:   node.ID,
		RootNodeIDs:  []string{node.ID},
		NodeIDs:      []string{node.ID},
		SourceSHA256: rec.SHA256,
		ByteSize:     rec.ByteSize,
		Objects:      []vault.ObjectRecord{*rec},
	}, nil
}

func drawingFileTitle(base string) string {
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".drawing.json") {
		stem := strings.TrimSpace(base[:len(base)-len(".drawing.json")])
		if stem != "" {
			return stem
		}
	}
	return transfer.TitleFromFilename(base)
}

func (a *App) importPreservedDrawing(ctx context.Context, v *vault.Vault, filePath, base string, req ImportFileRequest) (*ImportResult, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("app: read import file: %w", err)
	}
	if _, err := transfer.ValidateDrawingSchema(string(raw)); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDrawingFile, err)
	}
	rec, err := v.StoreBlobObject(ctx, base, "application/vnd.drawing-board.view+json", raw)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = drawingFileTitle(base)
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeDrawing,
		Title:    title,
		ParentID: req.ParentID,
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: base,
			MimeType: rec.MediaType,
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		return nil, err
	}
	return &ImportResult{
		Format:       "drawing",
		Title:        node.Title,
		RootNodeID:   node.ID,
		RootNodeIDs:  []string{node.ID},
		NodeIDs:      []string{node.ID},
		SourceSHA256: rec.SHA256,
		ByteSize:     rec.ByteSize,
		Objects:      []vault.ObjectRecord{*rec},
	}, nil
}

func (a *App) importPreservedFile(ctx context.Context, v *vault.Vault, filePath, base, ext string, req ImportFileRequest) (*ImportResult, error) {
	cleanExt := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if cleanExt == "" || !safeImportExtPattern.MatchString(cleanExt) {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedImportFormat, ext)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("app: read import file: %w", err)
	}
	defer func() { _ = f.Close() }()
	if info, statErr := f.Stat(); statErr == nil && info.IsDir() {
		return nil, fmt.Errorf("app: read import file: %q is a directory", filePath)
	}
	rec, err := v.StoreBlobObjectFromReader(ctx, base, "", f)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = transfer.TitleFromFilename(base)
	}
	node, err := v.CreateNode(ctx, vault.CreateNodeInput{
		Kind:     vault.NodeKindDocument,
		DocType:  vault.DocTypeFile,
		Title:    title,
		ParentID: req.ParentID,
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: base,
			MimeType: rec.MediaType,
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		return nil, err
	}
	return &ImportResult{
		Format:       cleanExt,
		Title:        node.Title,
		RootNodeID:   node.ID,
		RootNodeIDs:  []string{node.ID},
		NodeIDs:      []string{node.ID},
		SourceSHA256: rec.SHA256,
		ByteSize:     rec.ByteSize,
		Objects:      []vault.ObjectRecord{*rec},
	}, nil
}

type convertedKDoc struct {
	Body         map[string]any
	Title        string
	SourceSHA256 string
	ByteSize     int64
	State        *importState
	Sidecars     map[string]vault.ObjectRef
}

func buildMarkdownKDoc(ctx context.Context, v *vault.Vault, filePath, base string, raw []byte, titleOverride string) (*convertedKDoc, error) {
	opts := markdown.ParseOptions{FileName: base, EntryPath: base}
	if strings.TrimSpace(filePath) != "" {
		baseDir := filepath.Dir(filePath)
		if baseDir != "" {
			opts.ResolveLocalImage = func(rawDest string) (string, []byte, string, bool) {
				cleanDest := strings.TrimSpace(rawDest)
				if cleanDest == "" || strings.Contains(cleanDest, "://") {
					return "", nil, "", false
				}
				target := cleanDest
				if !filepath.IsAbs(target) {
					target = filepath.Join(baseDir, filepath.FromSlash(cleanDest))
				}
				target = filepath.Clean(target)
				info, err := os.Stat(target)
				if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > vault.MaxObjectBytes {
					return "", nil, "", false
				}
				data, err := os.ReadFile(target)
				if err != nil {
					return "", nil, "", false
				}
				mediaType, ok := transfer.SniffImportImageMediaType(data, target)
				if !ok || !transfer.SupportedImportImageMediaTypes[mediaType] {
					return "", nil, "", false
				}
				return filepath.ToSlash(target), data, mediaType, true
			}
		}
	}
	parsed, err := markdown.Parse(raw, opts)
	if err != nil {
		return nil, fmt.Errorf("app: parse markdown: %w", err)
	}
	st := newImportState(ctx, v)
	st.addTransferWarnings(parsed.Warnings)

	assetMap := make(map[string]string)
	refs := make(map[string]transfer.ImportImageRef, len(parsed.Images))
	for _, ref := range parsed.Images {
		refs[ref.PlaceholderAssetID] = ref
	}
	for placeholder, data := range parsed.ImageBytes {
		ref := refs[placeholder]
		filename := ref.SourceRef
		if filename == "" {
			filename = placeholder
		}
		rec, err := st.storeImage(filename, ref.MediaType, data)
		if err != nil {
			st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("image %q could not be stored: %v", ref.SourceRef, err), base)
			continue
		}
		assetMap[placeholder] = rec.SHA256
	}
	body, _, unresolved := rewriteImportedAssetRefs(parsed.Body, assetMap)
	for _, item := range unresolved {
		st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("unresolved %s degraded to text", item), base)
	}
	body = normalizeClonedKDoc(body)
	if err := transfer.ValidateKDocBody(body); err != nil {
		return nil, fmt.Errorf("app: imported markdown kdoc invalid: %w", err)
	}

	for _, drw := range parsed.Drawings {
		in := vault.DrawingInput{
			DrawingID:  drw.PlaceholderDrawingID,
			Version:    1,
			Title:      drw.Title,
			WidthPx:    drw.WidthPx,
			HeightPx:   drw.HeightPx,
			SchemaData: drw.SchemaBytes,
			SVGData:    drw.SvgBytes,
		}
		if _, err := st.storeDrawing(in); err != nil {
			st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("drawing snapshot %q could not be cached: %v", drw.PlaceholderDrawingID, err), base)
		}
	}

	title := strings.TrimSpace(titleOverride)
	if title == "" {
		title = parsed.SuggestedTitle
	}
	if title == "" {
		title = transfer.TitleFromFilename(base)
	}
	sidecars, embErr := st.embeddedDrawingSidecarsForBody(body)
	if embErr != nil {
		return nil, embErr
	}
	return &convertedKDoc{
		Body:         body,
		Title:        title,
		SourceSHA256: parsed.SourceSHA256,
		ByteSize:     int64(parsed.ByteSize),
		State:        st,
		Sidecars:     sidecars,
	}, nil
}

func buildDocxKDoc(ctx context.Context, v *vault.Vault, base string, raw []byte, titleOverride string) (*convertedKDoc, error) {
	parsed, err := docx.Parse(raw, docx.ParseOptions{FileName: base})
	if err != nil {
		return nil, fmt.Errorf("app: parse docx: %w", err)
	}
	st := newImportState(ctx, v)
	st.addTransferWarnings(parsed.Warnings)

	assetMap := make(map[string]string)
	refs := make(map[string]transfer.ImportImageRef, len(parsed.Images))
	for _, ref := range parsed.Images {
		refs[ref.PlaceholderAssetID] = ref
	}
	for placeholder, data := range parsed.ImageBytes {
		ref := refs[placeholder]
		filename := ref.SourceRef
		if filename == "" {
			filename = placeholder
		}
		rec, err := st.storeImage(filename, ref.MediaType, data)
		if err != nil {
			st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("embedded image %q could not be stored: %v", ref.SourceRef, err), base)
			continue
		}
		assetMap[placeholder] = rec.SHA256
	}
	body, _, unresolved := rewriteImportedAssetRefs(parsed.Body, assetMap)
	for _, item := range unresolved {
		st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("unresolved %s degraded to text", item), base)
	}
	body = normalizeClonedKDoc(body)
	if err := transfer.ValidateKDocBody(body); err != nil {
		return nil, fmt.Errorf("app: imported docx kdoc invalid: %w", err)
	}

	title := strings.TrimSpace(titleOverride)
	if title == "" {
		title = parsed.SuggestedTitle
	}
	if title == "" {
		title = transfer.TitleFromFilename(base)
	}
	sidecars, embErr := st.embeddedDrawingSidecarsForBody(body)
	if embErr != nil {
		return nil, embErr
	}
	return &convertedKDoc{
		Body:         body,
		Title:        title,
		SourceSHA256: parsed.SourceSHA256,
		ByteSize:     int64(parsed.ByteSize),
		State:        st,
		Sidecars:     sidecars,
	}, nil
}

func (a *App) importMarkdown(ctx context.Context, v *vault.Vault, filePath, base string, raw []byte, req ImportFileRequest) (*ImportResult, error) {
	conv, err := buildMarkdownKDoc(ctx, v, filePath, base, raw, req.Title)
	if err != nil {
		return nil, err
	}
	node, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    conv.Title,
		ParentID: req.ParentID,
		Kdoc:     conv.Body,
		Sidecars: conv.Sidecars,
	})
	if err != nil {
		return nil, err
	}
	return &ImportResult{
		Format:       "md",
		Title:        node.Title,
		RootNodeID:   node.ID,
		RootNodeIDs:  []string{node.ID},
		NodeIDs:      []string{node.ID},
		SourceSHA256: conv.SourceSHA256,
		ByteSize:     conv.ByteSize,
		Warnings:     conv.State.warnings,
		Objects:      conv.State.objects,
		Drawings:     conv.State.drawings,
	}, nil
}

func (a *App) importDocx(ctx context.Context, v *vault.Vault, base string, raw []byte, req ImportFileRequest) (*ImportResult, error) {
	conv, err := buildDocxKDoc(ctx, v, base, raw, req.Title)
	if err != nil {
		return nil, err
	}
	node, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title:    conv.Title,
		ParentID: req.ParentID,
		Kdoc:     conv.Body,
		Sidecars: conv.Sidecars,
	})
	if err != nil {
		return nil, err
	}
	return &ImportResult{
		Format:       "docx",
		Title:        node.Title,
		RootNodeID:   node.ID,
		RootNodeIDs:  []string{node.ID},
		NodeIDs:      []string{node.ID},
		SourceSHA256: conv.SourceSHA256,
		ByteSize:     conv.ByteSize,
		Warnings:     conv.State.warnings,
		Objects:      conv.State.objects,
		Drawings:     conv.State.drawings,
	}, nil
}

func (a *App) importDFPKG(ctx context.Context, v *vault.Vault, base string, raw []byte, req ImportFileRequest) (*ImportResult, error) {
	arch, err := nativepkg.OpenArchiveBytes(raw, nil)
	if err != nil {
		return nil, fmt.Errorf("app: open dfpkg: %w", err)
	}
	st := newImportState(ctx, v)

	assetMap := make(map[string]string)
	for _, ae := range arch.Assets {
		data, err := arch.ReadBlobBytes(ae.SHA256)
		if err != nil {
			return nil, fmt.Errorf("app: read dfpkg asset %q: %w", ae.OriginalID, err)
		}
		rec, err := st.storeImage(ae.Name, ae.MediaType, data)
		if err != nil {
			st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("asset %q could not be stored: %v", ae.OriginalID, err), base)
			continue
		}
		assetMap[ae.OriginalID] = rec.SHA256
		assetMap[ae.SHA256] = rec.SHA256
	}

	for _, de := range arch.Drawings {
		schema, err := arch.ReadBlobBytes(de.SchemaSHA256)
		if err != nil {
			return nil, fmt.Errorf("app: read drawing schema %q: %w", de.OriginalID, err)
		}
		svg, err := arch.ReadBlobBytes(de.SVGSHA256)
		if err != nil {
			return nil, fmt.Errorf("app: read drawing svg %q: %w", de.OriginalID, err)
		}
		var png []byte
		if de.PNGSHA256 != nil {
			png, err = arch.ReadBlobBytes(*de.PNGSHA256)
			if err != nil {
				return nil, fmt.Errorf("app: read drawing png %q: %w", de.OriginalID, err)
			}
		}
		extracted := ""
		if de.ExtractedText != nil {
			extracted = *de.ExtractedText
		}
		in := vault.DrawingInput{
			DrawingID:     de.OriginalID,
			Version:       int64(de.Version),
			Title:         de.Title,
			WidthPx:       de.WidthPx,
			HeightPx:      de.HeightPx,
			ExtractedText: extracted,
			SchemaData:    schema,
			SVGData:       svg,
			PNGData:       png,
		}
		if _, err := st.storeDrawing(in); err != nil {
			// Unsafe/unsupported SVG snapshots degrade to PNG-only preview while
			// the drawingBlock AST node itself is still preserved verbatim.
			if len(png) > 0 {
				in.SVGData = nil
				if _, err2 := st.storeDrawing(in); err2 == nil {
					st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("drawing %q SVG snapshot rejected: %v", de.OriginalID, err), base)
					continue
				}
			}
			st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("drawing %q snapshot could not be cached: %v", de.OriginalID, err), base)
		}
	}

	snippetBodies := make(map[nativepkg.SnippetRef]map[string]any)
	for _, se := range arch.Snippets {
		for _, sv := range se.Variants {
			snippetBodies[nativepkg.SnippetRef{SnippetID: se.OriginalID, Revision: se.Revision}] = sv.Body
		}
	}

	targetLocale := "zh-CN"
	if len(arch.Manifest.Locales) > 0 {
		targetLocale = arch.Manifest.Locales[0]
	}
	type pendingNode struct {
		originalNodeID   string
		originalParentID *string
		documentID       string
		kind             nativepkg.SpaceNodeKind
		position         int
		title            string
		body             map[string]any
		newID            string
	}
	var pending []*pendingNode
	if arch.Space != nil {
		for _, sn := range arch.Space.Nodes {
			switch sn.Kind {
			case nativepkg.NodeKindFolder:
				pending = append(pending, &pendingNode{
					originalNodeID:   sn.OriginalID,
					originalParentID: sn.ParentOriginalID,
					kind:             sn.Kind,
					position:         sn.Position,
					title:            spaceNodeTitle(sn, targetLocale),
				})
			case nativepkg.NodeKindDocument:
				docID := sn.OriginalID
				if sn.DocumentID != nil && strings.TrimSpace(*sn.DocumentID) != "" {
					docID = *sn.DocumentID
				}
				bundle, ok := arch.DocumentByID(docID)
				if !ok && sn.DocumentID == nil {
					bundle, ok = arch.DocumentByID(sn.OriginalID)
				}
				if !ok {
					st.warn(string(transfer.ImportWarningLinkTargetUnresolved), fmt.Sprintf("space document node %q references missing document %q", sn.OriginalID, docID), base)
					continue
				}
				variant, vok := chooseVariant(bundle, targetLocale)
				if !vok {
					st.warn(string(transfer.ImportWarningLinkTargetUnresolved), fmt.Sprintf("document %q has no variants", bundle.Document.OriginalID), base)
					continue
				}
				body, _, unresolved := rewriteImportedAssetRefs(variant.Body, assetMap)
				for _, item := range unresolved {
					st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("unresolved %s degraded to text", item), base)
				}
				body = normalizeClonedKDoc(body)
				title := strings.TrimSpace(variant.Title)
				if title == "" {
					title = spaceNodeTitle(sn, targetLocale)
				}
				pending = append(pending, &pendingNode{
					originalNodeID:   sn.OriginalID,
					originalParentID: sn.ParentOriginalID,
					documentID:       bundle.Document.OriginalID,
					kind:             sn.Kind,
					position:         sn.Position,
					title:            title,
					body:             body,
				})
			}
		}
		// Defensive: include any packaged document not referenced by space nodes.
		referencedDocs := make(map[string]bool)
		for _, p := range pending {
			if p.kind == nativepkg.NodeKindDocument {
				referencedDocs[p.documentID] = true
			}
		}
		for _, bundle := range arch.Documents {
			if referencedDocs[bundle.Document.OriginalID] {
				continue
			}
			variant, vok := chooseVariant(bundle, targetLocale)
			if !vok {
				continue
			}
			body, _, unresolved := rewriteImportedAssetRefs(variant.Body, assetMap)
			for _, item := range unresolved {
				st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("unresolved %s degraded to text", item), base)
			}
			body = normalizeClonedKDoc(body)
			title := strings.TrimSpace(variant.Title)
			if title == "" {
				title = transfer.TitleFromFilename(base)
			}
			pending = append(pending, &pendingNode{
				originalNodeID: bundle.Document.OriginalID,
				documentID:     bundle.Document.OriginalID,
				kind:           nativepkg.NodeKindDocument,
				position:       1,
				title:          title,
				body:           body,
			})
		}
	} else {
		if len(arch.Documents) == 0 {
			return nil, fmt.Errorf("app: dfpkg document package has no documents")
		}
		bundle := arch.Documents[0]
		variant, vok := chooseVariant(bundle, targetLocale)
		if !vok {
			return nil, fmt.Errorf("app: dfpkg document %q has no variants", bundle.Document.OriginalID)
		}
		body, _, unresolved := rewriteImportedAssetRefs(variant.Body, assetMap)
		for _, item := range unresolved {
			st.warn(string(transfer.ImportWarningImageUnavailable), fmt.Sprintf("unresolved %s degraded to text", item), base)
		}
		body = normalizeClonedKDoc(body)
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = strings.TrimSpace(variant.Title)
		}
		if title == "" {
			title = transfer.TitleFromFilename(base)
		}
		pending = append(pending, &pendingNode{
			originalNodeID: bundle.Document.OriginalID,
			documentID:     bundle.Document.OriginalID,
			kind:           nativepkg.NodeKindDocument,
			position:       1,
			title:          title,
			body:           body,
		})
	}

	// Pre-allocate vault node IDs so all cross-document links/references can be
	// remapped before the first envelope is written (keeps fresh imports at rev 1).
	usedNewIDs := make(map[string]bool)
	allocNodeID := func() (string, error) {
		for i := 0; i < 16; i++ {
			id, err := vault.NewID(time.Now().UTC())
			if err != nil {
				return "", err
			}
			if usedNewIDs[id] {
				continue
			}
			if _, err := os.Stat(filepath.Join(v.NodesDir(), vault.NodeFilename(id))); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			usedNewIDs[id] = true
			return id, nil
		}
		return "", errors.New("app: could not allocate unique import node id")
	}
	pendingByOriginal := make(map[string]*pendingNode, len(pending))
	for _, p := range pending {
		id, err := allocNodeID()
		if err != nil {
			return nil, err
		}
		p.newID = id
		if p.originalNodeID != "" {
			pendingByOriginal[p.originalNodeID] = p
		}
	}
	docIDMap := make(map[string]string)
	for _, p := range pending {
		if p.kind != nativepkg.NodeKindDocument {
			continue
		}
		if p.originalNodeID != "" {
			docIDMap[p.originalNodeID] = p.newID
		}
		if p.documentID != "" {
			docIDMap[p.documentID] = p.newID
		}
	}
	readableExternal := make(map[string]bool)
	for _, p := range pending {
		if p.body == nil {
			continue
		}
		refs := nativepkg.InspectReferences(p.body)
		for _, id := range refs.DocumentLinkDocIDs {
			if _, ok := docIDMap[id]; !ok {
				readableExternal[id] = true
			}
		}
		for _, id := range refs.DocumentRefDocIDs {
			if _, ok := docIDMap[id]; !ok {
				readableExternal[id] = true
			}
		}
	}
	for _, p := range pending {
		if p.kind != nativepkg.NodeKindDocument || p.body == nil {
			continue
		}
		remapped, res, err := nativepkg.RemapKDocBody(p.body, nativepkg.RemapOptions{
			DocumentIDMap:          docIDMap,
			AssetIDMap:             assetMap,
			ExpandSnippets:         true,
			SnippetBodies:          snippetBodies,
			ReadableExternalDocIDs: readableExternal,
		})
		if err != nil {
			return nil, fmt.Errorf("app: remap imported dfpkg document: %w", err)
		}
		for _, w := range res.Warnings {
			st.warn(string(w.Code), w.Message, w.Path)
		}
		p.body = normalizeClonedKDoc(remapped)
	}

	var nodeIDs []string
	var rootNodeIDs []string
	for _, p := range pending {
		parentID := req.ParentID
		if p.originalParentID != nil {
			if parent := pendingByOriginal[*p.originalParentID]; parent != nil {
				mapped := parent.newID
				parentID = &mapped
			}
		}
		sortOrder := int64(p.position) * 1000
		if sortOrder < 1000 {
			sortOrder = 1000
		}
		so := sortOrder
		if p.kind == nativepkg.NodeKindDocument {
			sidecars, embErr := st.embeddedDrawingSidecarsForBody(p.body)
			if embErr != nil {
				return nil, embErr
			}
			if _, err := v.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
				ID:        p.newID,
				Title:     p.title,
				ParentID:  parentID,
				SortOrder: &so,
				Kdoc:      p.body,
				Sidecars:  sidecars,
			}); err != nil {
				return nil, err
			}
		} else {
			if _, err := v.CreateNode(ctx, vault.CreateNodeInput{
				ID:        p.newID,
				Kind:      vault.NodeKindFolder,
				Title:     p.title,
				ParentID:  parentID,
				SortOrder: &so,
			}); err != nil {
				return nil, err
			}
		}
		nodeIDs = append(nodeIDs, p.newID)
		if p.originalParentID == nil {
			rootNodeIDs = append(rootNodeIDs, p.newID)
		}
	}

	title := strings.TrimSpace(req.Title)
	rootNodeID := ""
	if len(rootNodeIDs) == 1 {
		rootNodeID = rootNodeIDs[0]
	}
	if title == "" {
		if rootNodeID != "" {
			if n, err := v.GetNode(ctx, rootNodeID); err == nil {
				title = n.Title
			}
		}
		if title == "" {
			title = transfer.TitleFromFilename(base)
		}
	}
	return &ImportResult{
		Format:       "dfpkg",
		Title:        title,
		RootNodeID:   rootNodeID,
		RootNodeIDs:  rootNodeIDs,
		NodeIDs:      nodeIDs,
		SourceSHA256: transfer.SHA256Hex(raw),
		ByteSize:     int64(len(raw)),
		Warnings:     st.warnings,
		Objects:      st.objects,
		Drawings:     st.drawings,
	}, nil
}

func chooseVariant(bundle nativepkg.DocumentBundle, preferred string) (nativepkg.Variant, bool) {
	if len(bundle.Variants) == 0 {
		return nativepkg.Variant{}, false
	}
	for _, v := range bundle.Variants {
		if v.Locale == preferred {
			return v, true
		}
	}
	for _, v := range bundle.Variants {
		if v.Locale == "zh-CN" {
			return v, true
		}
	}
	for _, v := range bundle.Variants {
		if v.Locale == "en" {
			return v, true
		}
	}
	return bundle.Variants[0], true
}

func spaceNodeTitle(sn nativepkg.SpaceNode, locale string) string {
	if sn.Name != nil && strings.TrimSpace(*sn.Name) != "" {
		return transfer.ClampTitle(*sn.Name, sn.OriginalID)
	}
	if sn.Labels != nil {
		if label, ok := sn.Labels[locale]; ok && strings.TrimSpace(label) != "" {
			return transfer.ClampTitle(label, sn.OriginalID)
		}
		for _, label := range sn.Labels {
			if strings.TrimSpace(label) != "" {
				return transfer.ClampTitle(label, sn.OriginalID)
			}
		}
	}
	return transfer.ClampTitle(sn.OriginalID, "Untitled")
}

func normalizeClonedKDoc(doc map[string]any) map[string]any {
	if doc == nil {
		return map[string]any{"schema": "kdoc", "version": float64(1), "type": "document", "content": []any{}}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return doc
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return doc
	}
	transfer.NormalizeKDocArrays(out)
	return out
}

// rewriteImportedAssetRefs deep-copies body and rewrites image/attachment
// assetIds from parser/package placeholder IDs to content-addressed sha256
// values. Any unresolved non-sha reference is degraded to a placeholder
// paragraph so imported AST assetIds only ever hold pure sha256 digests.
func rewriteImportedAssetRefs(body map[string]any, assetMap map[string]string) (map[string]any, int, []string) {
	cloned := normalizeClonedKDoc(body)
	changed := 0
	var unresolved []string
	var walkBlocks func(blocks any)
	walkBlocks = func(v any) {
		arr, ok := v.([]any)
		if !ok {
			return
		}
		for i, raw := range arr {
			blk, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := blk["type"].(string)
			if typ == "image" || typ == "attachment" {
				attrs, _ := blk["attrs"].(map[string]any)
				if attrs == nil {
					attrs = map[string]any{}
					blk["attrs"] = attrs
				}
				oldID, _ := attrs["assetId"].(string)
				newID, mapped := assetMap[oldID]
				if !mapped && !pureAssetSHA256Pattern.MatchString(strings.ToLower(strings.TrimSpace(oldID))) {
					// Unresolved image/attachment: degrade to a neutral paragraph
					// carrying the alt text/name so no non-sha placeholder remains.
					text := "Image unavailable"
					if typ == "image" {
						if alt, ok := attrs["altText"].(string); ok && strings.TrimSpace(alt) != "" {
							text = alt
						}
					} else if name, ok := attrs["name"].(string); ok && strings.TrimSpace(name) != "" {
						text = name
					}
					id, _ := blk["id"].(string)
					arr[i] = map[string]any{
						"type":    "paragraph",
						"id":      id,
						"content": []any{map[string]any{"type": "text", "text": text}},
					}
					unresolved = append(unresolved, fmt.Sprintf("%s %q", typ, text))
					changed++
					continue
				}
				if mapped {
					attrs["assetId"] = newID
					changed++
				} else {
					attrs["assetId"] = strings.ToLower(strings.TrimSpace(oldID))
				}
			}
			if content, ok := blk["content"]; ok {
				walkBlocks(content)
			}
		}
	}
	walkBlocks(cloned["content"])
	transfer.NormalizeKDocArrays(cloned)
	return cloned, changed, unresolved
}
