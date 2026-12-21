package app

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer"
	"github.com/jacktea/DocFabric/pkg/transfer/docx"
	"github.com/jacktea/DocFabric/pkg/transfer/epub"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/DocFabric/pkg/transfer/nativepkg"
	"github.com/jacktea/DocFabric/pkg/transfer/typst"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/vault"
)

// ExportFormat identifies one supported offline export format.
type ExportFormat string

const (
	ExportFormatDOCX  ExportFormat = "docx"
	ExportFormatPDF   ExportFormat = "pdf"
	ExportFormatMD    ExportFormat = "md"
	ExportFormatEPUB  ExportFormat = "epub"
	ExportFormatZIP   ExportFormat = "zip"
	ExportFormatDFPKG ExportFormat = "dfpkg"
)

// AllExportFormats is the ordered list of formats supported by ExportNodes.
var AllExportFormats = []ExportFormat{
	ExportFormatDOCX,
	ExportFormatPDF,
	ExportFormatMD,
	ExportFormatEPUB,
	ExportFormatZIP,
	ExportFormatDFPKG,
}

var localePattern = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)

var (
	// ErrUnsupportedExportFormat indicates an unknown target format.
	ErrUnsupportedExportFormat = errors.New("app: unsupported export format")
	// ErrInvalidExportRequest indicates missing nodes, path, or invalid locale.
	ErrInvalidExportRequest = errors.New("app: invalid export request")
	// ErrExportOutPathRequired indicates ExportRequest.OutPath was empty.
	ErrExportOutPathRequired = errors.New("app: export output path is required")
)

// ExportSettings stores local export toolchain configuration. TypstBinPath is
// optional (empty means auto-detect PATH and standard install locations).
type ExportSettings struct {
	TypstBinPath         string   `json:"typst_bin_path,omitempty"`
	TypstCacheDir        string   `json:"typst_cache_dir,omitempty"`
	TypstFontPaths       []string `json:"typst_font_paths,omitempty"`
	DisableTypstFallback bool     `json:"disable_typst_fallback,omitempty"`
	Locale               string   `json:"locale,omitempty"`
}

// ExportRequest selects one or more vault nodes (single document or subtree)
// and writes the chosen format to OutPath.
type ExportRequest struct {
	NodeIDs []string     `json:"node_ids,omitempty"`
	NodeID  string       `json:"node_id,omitempty"`
	Format  ExportFormat `json:"format"`
	OutPath string       `json:"out_path"`
	Locale  string       `json:"locale,omitempty"`
}

// ExportWarningInfo is the IPC/JSON-facing structured export warning.
type ExportWarningInfo struct {
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	DocumentIDs []string `json:"document_ids,omitempty"`
}

// ExportResult describes the written export artifact and any warnings.
type ExportResult struct {
	Format          ExportFormat        `json:"format"`
	OutPath         string              `json:"out_path"`
	Filename        string              `json:"filename"`
	MediaType       string              `json:"media_type"`
	ByteSize        int                 `json:"byte_size"`
	DocumentCount   int                 `json:"document_count"`
	MermaidDiagrams int                 `json:"mermaid_diagrams"`
	MermaidRendered int                 `json:"mermaid_rendered"`
	SpaceScope      bool                `json:"space_scope"`
	DFPKGKind       string              `json:"dfpkg_kind,omitempty"`
	Warnings        []ExportWarningInfo `json:"warnings,omitempty"`
}

// ParseExportFormat validates and normalizes a format string.
func ParseExportFormat(raw string) (ExportFormat, error) {
	switch ExportFormat(strings.ToLower(strings.TrimSpace(raw))) {
	case ExportFormatDOCX:
		return ExportFormatDOCX, nil
	case ExportFormatPDF:
		return ExportFormatPDF, nil
	case ExportFormatMD:
		return ExportFormatMD, nil
	case ExportFormatEPUB:
		return ExportFormatEPUB, nil
	case ExportFormatZIP:
		return ExportFormatZIP, nil
	case ExportFormatDFPKG:
		return ExportFormatDFPKG, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedExportFormat, raw)
	}
}

// SetExportSettings replaces the local export configuration.
func (a *App) SetExportSettings(settings ExportSettings) {
	a.settingsMu.Lock()
	a.exportSettings = settings
	a.exportSettings.TypstFontPaths = append([]string(nil), settings.TypstFontPaths...)
	a.settingsMu.Unlock()
}

// ExportSettings returns a copy of the current local export configuration.
func (a *App) ExportSettings() ExportSettings {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	out := a.exportSettings
	out.TypstFontPaths = append([]string(nil), a.exportSettings.TypstFontPaths...)
	return out
}

// SetMermaidRenderer installs the offscreen hidden-WebView Mermaid renderer.
func (a *App) SetMermaidRenderer(r export.MermaidRenderer) {
	a.settingsMu.Lock()
	a.mermaidRenderer = r
	a.settingsMu.Unlock()
}

// MermaidRenderer returns the currently configured Mermaid renderer, if any.
func (a *App) MermaidRenderer() export.MermaidRenderer {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	return a.mermaidRenderer
}

// ProbeTypst resolves the local typst binary, system font paths, and embedded
// offline mitex package cache according to current export settings.
func (a *App) ProbeTypst(ctx context.Context) (export.TypstStatus, error) {
	_ = ctx
	settings := a.ExportSettings()
	explicit := strings.TrimSpace(settings.TypstBinPath)
	return export.ProbeTypstEnvironment(export.ProbeOptions{
		ExplicitBinPath: explicit,
		// An explicit path is authoritative: if the user configured a broken
		// path we surface guidance instead of silently using another binary.
		DisableFallback: settings.DisableTypstFallback || explicit != "",
		FontPaths:       settings.TypstFontPaths,
		CacheDir:        settings.TypstCacheDir,
	})
}

// TypstStatus is an alias for ProbeTypst used by settings and IPC surfaces.
func (a *App) TypstStatus(ctx context.Context) (export.TypstStatus, error) {
	return a.ProbeTypst(ctx)
}

// SetTypstBinPath updates the explicit Typst binary path and immediately probes.
func (a *App) SetTypstBinPath(ctx context.Context, binPath string) (export.TypstStatus, error) {
	settings := a.ExportSettings()
	settings.TypstBinPath = strings.TrimSpace(binPath)
	a.SetExportSettings(settings)
	return a.ProbeTypst(ctx)
}

// ExportNode is a convenience wrapper exporting a single node ID.
func (a *App) ExportNode(ctx context.Context, nodeID string, format ExportFormat, outPath string) (*ExportResult, error) {
	return a.ExportNodes(ctx, ExportRequest{NodeID: nodeID, Format: format, OutPath: outPath})
}

type exportSource struct {
	v         *vault.Vault
	locale    string
	single    bool
	spaceName string
	rootID    string
	roots     []*transfer.TreeNodeInput
	singleDoc *transfer.DocumentContent
	rawBodies map[string]map[string]any
}

func (s *exportSource) build(ctx context.Context, resolver transfer.Resolver) (*transfer.ExportBundle, error) {
	if s.single && s.singleDoc != nil {
		bundle, err := transfer.BuildSingleDocumentBundle(ctx, s.singleDoc, resolver)
		if err != nil {
			return nil, err
		}
		if bundle.SpaceName == "" {
			bundle.SpaceName = bundle.OrderedDocs[0].SanitizedName
		}
		return bundle, nil
	}
	return transfer.BuildSpaceBundle(ctx, transfer.SpaceBundleInput{
		SpaceID:     s.v.Meta().VaultID,
		SpaceName:   s.spaceName,
		ProjectName: "Gota",
		RootNodeID:  s.rootID,
		Locale:      s.locale,
		ContentMode: transfer.ContentModeLatestDraft,
		Roots:       s.roots,
	}, resolver)
}

func (s *exportSource) resolver(mermaidRenders map[string]*transfer.MermaidRender) transfer.FuncResolver {
	return transfer.FuncResolver{
		Asset: func(ctx context.Context, assetID string) (*transfer.ExportAsset, error) {
			rec, data, err := s.v.ReadAssetBytes(ctx, assetID)
			if err != nil {
				return nil, err
			}
			filename := rec.SHA256 + "." + rec.Extension
			return &transfer.ExportAsset{
				AssetID:   rec.SHA256,
				Filename:  filename,
				MediaType: rec.MediaType,
				ByteSize:  rec.ByteSize,
				Data:      data,
				SHA256:    rec.SHA256,
			}, nil
		},
		Drawing: func(ctx context.Context, drawingID string, version int64) (*transfer.ExportDrawing, error) {
			data, err := s.v.GetDrawing(ctx, drawingID, version)
			if err != nil {
				return nil, err
			}
			dr := &transfer.ExportDrawing{
				DrawingID:  drawingID,
				Version:    version,
				Title:      data.Snapshot.Title,
				WidthPx:    data.Snapshot.WidthPx,
				HeightPx:   data.Snapshot.HeightPx,
				SvgData:    data.SVG,
				PngData:    data.PNG,
				SchemaData: data.Schema,
				ZipSvgPath: transfer.DrawingZipSvgPath(drawingID, version),
			}
			return dr, nil
		},
		Mermaid: export.MermaidResolverFromRenders(mermaidRenders),
	}
}

func (a *App) collectExportSource(ctx context.Context, v *vault.Vault, nodeIDs []string, locale string) (*exportSource, error) {
	nodes, err := v.ListNodes(ctx, vault.ListFilter{})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]vault.Node, len(nodes))
	children := make(map[string][]vault.Node)
	for _, n := range nodes {
		byID[n.ID] = n
		if n.ParentID != nil {
			children[*n.ParentID] = append(children[*n.ParentID], n)
		}
	}
	// ListNodes is already ordered by sort_order/created_at/id; keep that order.
	for pid := range children {
		sort.SliceStable(children[pid], func(i, j int) bool {
			a, b := children[pid][i], children[pid][j]
			if a.SortOrder != b.SortOrder {
				return a.SortOrder < b.SortOrder
			}
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.Before(b.CreatedAt)
			}
			return a.ID < b.ID
		})
	}
	rootNodes := make([]vault.Node, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		n, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: node %q not found", ErrInvalidExportRequest, id)
		}
		rootNodes = append(rootNodes, n)
	}

	src := &exportSource{v: v, locale: locale, rawBodies: make(map[string]map[string]any)}
	if len(rootNodes) == 1 {
		root := rootNodes[0]
		src.rootID = root.ID
		src.spaceName = root.Title
		hasChildren := len(children[root.ID]) > 0
		if root.Kind == vault.NodeKindDocument && !hasChildren {
			body, err := vault.NormalizeKDoc(root.Kdoc)
			if err != nil {
				return nil, err
			}
			src.single = true
			src.rawBodies[root.ID] = body
			src.singleDoc = &transfer.DocumentContent{
				DocumentID: root.ID,
				Locale:     locale,
				Title:      root.Title,
				Body:       body,
			}
			return src, nil
		}
	} else {
		src.spaceName = "Gota Export"
	}
	if src.spaceName == "" {
		src.spaceName = "Gota Export"
	}

	visited := make(map[string]bool)
	var buildNode func(n vault.Node, position int) (*transfer.TreeNodeInput, bool, error)
	buildNode = func(n vault.Node, position int) (*transfer.TreeNodeInput, bool, error) {
		if visited[n.ID] {
			return nil, false, nil
		}
		visited[n.ID] = true
		tn := &transfer.TreeNodeInput{ID: n.ID, Title: n.Title, Position: position}
		if n.Kind == vault.NodeKindFolder {
			tn.Kind = transfer.NodeKindFolder
		} else if n.Kind == vault.NodeKindDocument {
			body, err := vault.NormalizeKDoc(n.Kdoc)
			if err != nil {
				return nil, false, err
			}
			src.rawBodies[n.ID] = body
			tn.Kind = transfer.NodeKindDocument
			tn.DocumentID = n.ID
			tn.Readable = true
			tn.HasLocale = true
			tn.HasApprovedRevision = true
			tn.Content = &transfer.DocumentContent{
				DocumentID: n.ID,
				Locale:     locale,
				Title:      n.Title,
				Body:       body,
			}
		} else {
			return nil, false, fmt.Errorf("%w: unknown node kind %q", ErrInvalidExportRequest, n.Kind)
		}
		childNodes := children[n.ID]
		for i, ch := range childNodes {
			child, ok, err := buildNode(ch, i+1)
			if err != nil {
				return nil, false, err
			}
			if ok {
				tn.Children = append(tn.Children, child)
			}
		}
		return tn, true, nil
	}
	for i, root := range rootNodes {
		tn, ok, err := buildNode(root, i+1)
		if err != nil {
			return nil, err
		}
		if ok {
			src.roots = append(src.roots, tn)
		}
	}
	if len(src.roots) == 0 {
		return nil, transfer.ErrEmptyScope
	}
	return src, nil
}

// ExportNodes exports one or more vault nodes to the requested offline format.
func (a *App) ExportNodes(ctx context.Context, req ExportRequest) (*ExportResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	format, err := ParseExportFormat(string(req.Format))
	if err != nil {
		return nil, err
	}
	outPathRaw := strings.TrimSpace(req.OutPath)
	if outPathRaw == "" {
		return nil, ErrExportOutPathRequired
	}
	nodeIDs := make([]string, 0, len(req.NodeIDs)+1)
	seen := make(map[string]bool)
	addID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		nodeIDs = append(nodeIDs, id)
	}
	for _, id := range req.NodeIDs {
		addID(id)
	}
	addID(req.NodeID)
	if len(nodeIDs) == 0 {
		return nil, fmt.Errorf("%w: no node IDs provided", ErrInvalidExportRequest)
	}

	settings := a.ExportSettings()
	locale := strings.TrimSpace(req.Locale)
	if locale == "" {
		locale = strings.TrimSpace(settings.Locale)
	}
	if locale == "" {
		locale = "zh-CN"
	}
	if !localePattern.MatchString(locale) {
		return nil, fmt.Errorf("%w: invalid locale %q", ErrInvalidExportRequest, locale)
	}

	var typstStatus export.TypstStatus
	if format == ExportFormatPDF {
		status, err := a.ProbeTypst(ctx)
		if err != nil {
			return nil, err
		}
		if !status.Available {
			return nil, &export.TypstUnavailableError{Status: status}
		}
		typstStatus = status
	}

	src, err := a.collectExportSource(ctx, v, nodeIDs, locale)
	if err != nil {
		return nil, err
	}

	// Pass 1: build the bundle with assets/drawings resolved so Mermaid can be
	// deduplicated from the resolved document tree.
	bundle, err := src.build(ctx, src.resolver(nil))
	if err != nil {
		return nil, fmt.Errorf("app: build export bundle: %w", err)
	}
	diagrams := transfer.CollectUniqueMermaidDiagrams(bundle)
	renders := map[string]*transfer.MermaidRender{}
	renderer := a.MermaidRenderer()
	if (format == ExportFormatPDF || format == ExportFormatDOCX) && len(diagrams) > 0 && renderer != nil {
		report := export.RenderMermaidBatch(ctx, renderer, diagrams)
		for sha := range report.Renders {
			renders[sha] = report.Renders[sha]
		}
		if report.Rendered > 0 {
			bundle, err = src.build(ctx, src.resolver(renders))
			if err != nil {
				return nil, fmt.Errorf("app: rebuild export bundle with mermaid renders: %w", err)
			}
		}
	}
	finalResolver := src.resolver(renders)
	mermaidRendered := len(renders)

	var (
		data          []byte
		filename      string
		mediaType     string
		extraWarnings []ExportWarningInfo
		dfpkgKind     string
		spaceScope    = !src.single
	)
	singleName := ""
	if len(bundle.OrderedDocs) > 0 {
		if src.single {
			singleName = bundle.OrderedDocs[0].SanitizedName
		} else {
			singleName, _ = transfer.SanitizeFilename(bundle.SpaceName, "gota-export")
		}
	}
	if singleName == "" {
		singleName = "gota-export"
	}

	switch format {
	case ExportFormatDOCX:
		var res *docx.ExportResult
		if src.single {
			res, err = docx.ExportSingleDocument(bundle, docx.Options{})
		} else {
			res, err = docx.ExportSpaceSingleDocument(bundle, docx.Options{})
		}
		if err != nil {
			return nil, fmt.Errorf("app: export docx: %w", err)
		}
		data, filename, mediaType = res.Data, res.Filename, res.MediaType
	case ExportFormatPDF:
		compiler := typstStatus.Compiler()
		res, err := typst.ExportPDF(ctx, bundle, typst.Options{SingleDocument: src.single}, finalResolver, compiler)
		if err != nil {
			if errors.Is(err, typst.ErrRendererUnavailable) {
				status, _ := a.ProbeTypst(ctx)
				return nil, &export.TypstUnavailableError{Status: status}
			}
			return nil, fmt.Errorf("app: export pdf: %w", err)
		}
		data = res.PDF
		filename = singleName + ".pdf"
		mediaType = "application/pdf"
		for _, w := range res.Warnings {
			extraWarnings = append(extraWarnings, ExportWarningInfo{Code: string(w.Code), Message: w.Message, DocumentIDs: append([]string(nil), w.DocumentIDs...)})
		}
	case ExportFormatEPUB:
		bookTitle := bundle.SpaceName
		if src.single && len(bundle.OrderedDocs) > 0 {
			bookTitle = bundle.OrderedDocs[0].Title
		}
		res, err := epub.ExportSpaceWithResolver(ctx, bundle, epub.Options{BookTitle: bookTitle}, finalResolver)
		if err != nil {
			return nil, fmt.Errorf("app: export epub: %w", err)
		}
		data, filename, mediaType = res.Data, res.Filename, res.MediaType
	case ExportFormatMD:
		mdOpts := markdown.Options{
			IncludeBlockIDs:        true,
			UseKDocURIs:            true,
			IncludeDrawingMetadata: true,
		}
		if src.single {
			// Single-document Markdown is always a .md file (never silently zipped),
			// even when the document references drawings or assets. Block IDs and
			// kdoc:// URIs keep links reversible and drawing metadata comments retain
			// static drawing identity.
			md := markdown.RenderDocument(bundle, bundle.OrderedDocs[0], mdOpts)
			data = []byte(md)
			filename = bundle.OrderedDocs[0].SanitizedName + ".md"
			mediaType = "text/markdown; charset=utf-8"
		} else {
			if bundle.SpaceName == "" {
				bundle.SpaceName = singleName
			}
			res, err := markdown.ExportSpaceZip(bundle, mdOpts)
			if err != nil {
				return nil, fmt.Errorf("app: export markdown: %w", err)
			}
			data, filename, mediaType = res.Data, res.Filename, res.MediaType
		}
	case ExportFormatZIP:
		// Consistent ZIP contract: always a Markdown subtree ZIP tree (all docs at
		// their canonical FilePath(.md), plus deduplicated assets/ and drawings/).
		if bundle.SpaceName == "" {
			bundle.SpaceName = singleName
		}
		res, err := markdown.ExportSpaceZip(bundle, markdown.Options{IncludeBlockIDs: true, UseKDocURIs: true})
		if err != nil {
			return nil, fmt.Errorf("app: export zip: %w", err)
		}
		data, filename, mediaType = res.Data, res.Filename, res.MediaType
	case ExportFormatDFPKG:
		pkgData, kind, scope, warnings, err := buildDFPKGPackage(ctx, v, bundle, src)
		if err != nil {
			return nil, fmt.Errorf("app: export dfpkg: %w", err)
		}
		data = pkgData
		dfpkgKind = string(kind)
		spaceScope = scope != nativepkg.ScopeDocument
		extraWarnings = append(extraWarnings, warnings...)
		filename = singleName + ".dfpkg"
		mediaType = nativepkg.MIMEType
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedExportFormat, format)
	}

	warnings := collectExportWarnings(bundle, extraWarnings)
	resolvedOut, err := writeExportOutput(outPathRaw, filename, data)
	if err != nil {
		return nil, err
	}
	return &ExportResult{
		Format:          format,
		OutPath:         resolvedOut,
		Filename:        filename,
		MediaType:       mediaType,
		ByteSize:        len(data),
		DocumentCount:   bundle.DocumentCount,
		MermaidDiagrams: len(diagrams),
		MermaidRendered: mermaidRendered,
		SpaceScope:      spaceScope,
		DFPKGKind:       dfpkgKind,
		Warnings:        warnings,
	}, nil
}

func collectExportWarnings(bundle *transfer.ExportBundle, extra []ExportWarningInfo) []ExportWarningInfo {
	var out []ExportWarningInfo
	seen := make(map[string]bool)
	add := func(code, message string, docIDs []string) {
		key := code + "|" + message
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ExportWarningInfo{Code: code, Message: message, DocumentIDs: append([]string(nil), docIDs...)})
	}
	if bundle != nil {
		for _, w := range bundle.Warnings {
			add(string(w.Code), w.Message, w.DocumentIDs)
		}
	}
	for _, w := range extra {
		add(w.Code, w.Message, w.DocumentIDs)
	}
	return out
}

func writeExportOutput(outPathRaw, filename string, data []byte) (string, error) {
	target := outPathRaw
	if strings.HasSuffix(target, string(os.PathSeparator)) || strings.HasSuffix(target, "/") {
		target = filepath.Join(target, filename)
	} else if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, filename)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("app: resolve export output path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", fmt.Errorf("app: create export output directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".gota-export-*.tmp")
	if err != nil {
		return "", fmt.Errorf("app: create export temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	w := bufio.NewWriter(tmp)
	if _, err := w.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("app: write export output: %w", err)
	}
	if err := w.Flush(); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("app: flush export output: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("app: sync export output: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", fmt.Errorf("app: close export output: %w", err)
	}
	if err := os.Rename(tmpName, abs); err != nil {
		cleanup()
		return "", fmt.Errorf("app: finalize export output: %w", err)
	}
	return abs, nil
}

type dfNode struct {
	node     *transfer.ExportNode
	children []*dfNode
}

// buildDFNodes normalizes the export tree to satisfy the .dfpkg space schema:
// folders may only have folder parents. Gota also allows pure folders under a
// container document (Page-as-Folder); for .dfpkg those folders are represented
// as empty container document nodes so the hierarchy is preserved instead of
// lifting/losing levels. Every converted folder is reported to addConverted.
func buildDFNodes(nodes []*transfer.ExportNode, parentKind transfer.NodeKind, isRoot bool, addConverted func(*transfer.ExportNode)) []*dfNode {
	out := make([]*dfNode, 0, len(nodes))
	for _, n := range nodes {
		if n == nil {
			continue
		}
		effectiveKind := n.Kind
		spaceNode := n
		if n.Kind == transfer.NodeKindFolder && !isRoot && parentKind == transfer.NodeKindDocument {
			addConverted(n)
			cp := *n
			cp.Kind = transfer.NodeKindDocument
			cp.DocumentID = n.ID
			spaceNode = &cp
			effectiveKind = transfer.NodeKindDocument
		}
		dn := &dfNode{node: spaceNode}
		dn.children = buildDFNodes(n.Children, effectiveKind, false, addConverted)
		out = append(out, dn)
	}
	return out
}

func buildDFPKGPackage(ctx context.Context, v *vault.Vault, bundle *transfer.ExportBundle, src *exportSource) ([]byte, nativepkg.PackageKind, nativepkg.PackageScope, []ExportWarningInfo, error) {
	blobs := make(map[string][]byte)
	var extraWarnings []ExportWarningInfo
	addWarning := func(code, message string, docIDs ...string) {
		extraWarnings = append(extraWarnings, ExportWarningInfo{Code: code, Message: message, DocumentIDs: docIDs})
	}

	// Assets
	var assets []nativepkg.AssetEntry
	for _, assetID := range bundle.AssetOrder {
		asset := bundle.Assets[assetID]
		if asset == nil {
			continue
		}
		data := asset.Data
		if len(data) == 0 && asset.OpenStream != nil {
			loaded, err := asset.LoadBytes(ctx)
			if err != nil {
				return nil, "", "", nil, fmt.Errorf("load asset %q: %w", assetID, err)
			}
			data = loaded
		}
		if len(data) == 0 {
			continue
		}
		if len(data) > int(nativepkg.DefaultMaxAssetBytes) {
			return nil, "", "", nil, fmt.Errorf("asset %q size %d exceeds .dfpkg limit %d", assetID, len(data), nativepkg.DefaultMaxAssetBytes)
		}
		sha := transfer.SHA256Hex(data)
		mediaType := normalizeMediaType(asset.MediaType)
		name := sanitizePackageName(asset.Filename, sha+"."+extensionForMediaType(mediaType))
		assets = append(assets, nativepkg.AssetEntry{
			OriginalID: asset.AssetID,
			Name:       name,
			MediaType:  mediaType,
			ByteSize:   int64(len(data)),
			SHA256:     sha,
			BlobPath:   "blobs/" + sha,
		})
		blobs[sha] = data
	}

	// Drawings
	var drawings []nativepkg.DrawingEntry
	for _, key := range bundle.DrawingOrder {
		dr := bundle.Drawings[key]
		if dr == nil {
			continue
		}
		if !vault.IsValidDrawingID(dr.DrawingID) {
			addWarning("drawing_metadata_skipped", fmt.Sprintf("drawing id %q is not valid for .dfpkg", dr.DrawingID))
			continue
		}
		schema := dr.SchemaData
		if len(schema) == 0 {
			schema = []byte(`{"schemaVersion":1,"elements":[],"edges":[]}`)
		}
		svg := dr.SvgData
		if len(svg) > 0 {
			if err := transfer.ValidateDrawingSVG(svg); err != nil {
				addWarning("drawing_snapshot_skipped", fmt.Sprintf("drawing %q SVG snapshot rejected: %v", dr.DrawingID, err))
				svg = nil
			}
		}
		width, height := dr.WidthPx, dr.HeightPx
		if width <= 0 || height <= 0 {
			if w, h := transfer.ExtractSVGDimensions(svg); w > 0 && h > 0 {
				width, height = w, h
			}
		}
		if width <= 0 {
			width = 400
		}
		if height <= 0 {
			height = 300
		}
		if width > 65536 {
			width = 65536
		}
		if height > 65536 {
			height = 65536
		}
		title := strings.TrimSpace(dr.Title)
		if title == "" {
			title = "Drawing " + dr.DrawingID
		}
		title = transfer.ClampTitle(title, dr.DrawingID)
		schemaSHA := transfer.SHA256Hex(schema)
		svgSHA := transfer.SHA256Hex(svg)
		entry := nativepkg.DrawingEntry{
			OriginalID:     dr.DrawingID,
			Version:        int(dr.Version),
			Title:          title,
			WidthPx:        width,
			HeightPx:       height,
			SchemaSHA256:   schemaSHA,
			SchemaBytes:    int64(len(schema)),
			SchemaBlobPath: "blobs/" + schemaSHA,
			SVGSHA256:      svgSHA,
			SVGBytes:       int64(len(svg)),
			SVGBlobPath:    "blobs/" + svgSHA,
		}
		blobs[schemaSHA] = schema
		blobs[svgSHA] = svg
		if len(dr.PngData) > 0 {
			if len(dr.PngData) > int(nativepkg.DefaultMaxDrawingPNGBytes) {
				addWarning("drawing_snapshot_skipped", fmt.Sprintf("drawing %q PNG snapshot exceeds .dfpkg limit", dr.DrawingID))
			} else {
				pngSHA := transfer.SHA256Hex(dr.PngData)
				pngBytes := int64(len(dr.PngData))
				pngPath := "blobs/" + pngSHA
				entry.PNGSHA256 = &pngSHA
				entry.PNGBytes = &pngBytes
				entry.PNGBlobPath = &pngPath
				blobs[pngSHA] = dr.PngData
			}
		}
		drawings = append(drawings, entry)
	}

	// Documents
	var documents []nativepkg.DocumentBundle
	for _, docNode := range bundle.OrderedDocs {
		body := src.rawBodies[docNode.DocumentID]
		if body == nil {
			return nil, "", "", nil, fmt.Errorf("missing raw KDoc body for document %q", docNode.DocumentID)
		}
		body = normalizeClonedKDoc(body)
		title := strings.TrimSpace(docNode.Title)
		if title == "" {
			title = docNode.DocumentID
		}
		title = transfer.ClampTitle(title, docNode.DocumentID)
		documents = append(documents, nativepkg.DocumentBundle{
			Document: nativepkg.DocumentMetadata{OriginalID: docNode.DocumentID},
			Variants: []nativepkg.Variant{{
				Locale:      src.locale,
				Title:       title,
				Audience:    "Internal",
				SourceState: nativepkg.ContentModeWorkingCopy,
				Body:        body,
			}},
		})
	}

	kind := nativepkg.KindSpace
	scope := nativepkg.ScopeSubtree
	var space *nativepkg.SpaceSnapshot
	if src.single {
		kind = nativepkg.KindDocument
		scope = nativepkg.ScopeDocument
	} else {
		convertedFolders := make([]*transfer.ExportNode, 0)
		normalized := buildDFNodes(bundle.Nodes, "", true, func(folder *transfer.ExportNode) {
			convertedFolders = append(convertedFolders, folder)
			addWarning("folder_converted_to_document_for_dfpkg", fmt.Sprintf("folder %q under a container document was converted to an empty container document to preserve hierarchy in .dfpkg", folder.Title), folder.ID)
		})
		for _, folder := range convertedFolders {
			title := strings.TrimSpace(folder.Title)
			if title == "" {
				title = folder.ID
			}
			title = transfer.ClampTitle(title, folder.ID)
			documents = append(documents, nativepkg.DocumentBundle{
				Document: nativepkg.DocumentMetadata{OriginalID: folder.ID},
				Variants: []nativepkg.Variant{{
					Locale:      src.locale,
					Title:       title,
					Audience:    "Internal",
					SourceState: nativepkg.ContentModeWorkingCopy,
					Body:        normalizeClonedKDoc(vault.EmptyDocument()),
				}},
			})
		}
		var spaceNodes []nativepkg.SpaceNode
		var emit func(list []*dfNode, parentID *string)
		emit = func(list []*dfNode, parentID *string) {
			for i, item := range list {
				n := item.node
				name := transfer.ClampTitle(strings.TrimSpace(n.Title), n.ID)
				sn := nativepkg.SpaceNode{
					OriginalID:       n.ID,
					ParentOriginalID: parentID,
					Position:         i + 1,
					Name:             &name,
				}
				if n.Kind == transfer.NodeKindDocument {
					sn.Kind = nativepkg.NodeKindDocument
					docID := n.DocumentID
					if docID == "" {
						docID = n.ID
					}
					sn.DocumentID = &docID
				} else {
					sn.Kind = nativepkg.NodeKindFolder
				}
				spaceNodes = append(spaceNodes, sn)
				if len(item.children) > 0 {
					childParent := n.ID
					emit(item.children, &childParent)
				}
			}
		}
		emit(normalized, nil)
		vaultID := v.Meta().VaultID
		if !transfer.IsValidKDocID(vaultID) {
			vaultID = "gota_space"
		}
		spaceName := strings.TrimSpace(bundle.SpaceName)
		if spaceName == "" {
			spaceName = "Gota Export"
		}
		spaceName = transfer.ClampTitle(spaceName, "Gota Export")
		space = &nativepkg.SpaceSnapshot{
			Space: nativepkg.SpaceMetadata{
				OriginalID:      vaultID,
				Name:            spaceName,
				Slug:            slugifySpaceName(spaceName),
				Description:     "",
				DefaultAudience: "Internal",
				DefaultLocale:   &src.locale,
			},
			Nodes: spaceNodes,
		}
	}

	cfg := nativepkg.WriterConfig{
		Kind:        kind,
		Scope:       scope,
		ContentMode: nativepkg.ContentModeWorkingCopy,
		ExportedAt:  time.Now().UTC(),
		Locales:     []string{src.locale},
	}
	if vaultID := v.Meta().VaultID; transfer.IsValidKDocID(vaultID) {
		spaceID := vaultID
		cfg.Source.SpaceID = &spaceID
	}
	if src.single && len(documents) == 1 {
		rootID := documents[0].Document.OriginalID
		cfg.Source.RootDocumentID = &rootID
	} else if src.rootID != "" && transfer.IsValidKDocID(src.rootID) {
		rootID := src.rootID
		cfg.Source.RootNodeID = &rootID
	}

	var buf bytes.Buffer
	if _, err := nativepkg.WritePackage(&buf, nativepkg.PackageInput{
		Config:    cfg,
		Space:     space,
		Documents: documents,
		Assets:    assets,
		Drawings:  drawings,
		Blobs:     blobs,
	}); err != nil {
		return nil, "", "", nil, err
	}
	return buf.Bytes(), kind, scope, extraWarnings, nil
}

func normalizeMediaType(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(raw, ';'); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	if raw == "" {
		return "application/octet-stream"
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '/' || c == '.' || c == '+' || c == '-') {
			return "application/octet-stream"
		}
	}
	if !strings.Contains(raw, "/") {
		return "application/octet-stream"
	}
	return raw
}

func extensionForMediaType(mediaType string) string {
	switch mediaType {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "image/svg+xml":
		return "svg"
	case "application/pdf":
		return "pdf"
	default:
		if idx := strings.IndexByte(mediaType, '/'); idx >= 0 {
			sub := mediaType[idx+1:]
			if plus := strings.IndexByte(sub, '+'); plus >= 0 {
				sub = sub[:plus]
			}
			if sub != "" && len(sub) <= 8 {
				return sub
			}
		}
		return "bin"
	}
}

func sanitizePackageName(name, fallback string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if idx := strings.LastIndexByte(name, '/'); idx >= 0 {
		name = name[idx+1:]
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = fallback
	}
	if len(name) > 255 {
		ext := filepath.Ext(name)
		name = name[:255-len(ext)] + ext
	}
	if name == "" {
		name = fallback
	}
	return name
}

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

func slugifySpaceName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = nonSlugChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-")
	}
	if s == "" {
		return "gota-space"
	}
	return s
}
