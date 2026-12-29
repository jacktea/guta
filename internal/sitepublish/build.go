package sitepublish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jacktea/guta/internal/vault"
)

const (
	maxSearchBodyRunes    = 8000
	maxSearchExcerptRunes = 240
)

// ObjectFetcher fetches missing content-addressed objects on demand (for
// example via WebDAV Lazy Object Fetch).
type ObjectFetcher interface {
	FetchObject(ctx context.Context, objectID string) error
}

// ObjectFetcherFunc adapts a function to ObjectFetcher.
type ObjectFetcherFunc func(ctx context.Context, objectID string) error

// FetchObject implements ObjectFetcher.
func (f ObjectFetcherFunc) FetchObject(ctx context.Context, objectID string) error {
	return f(ctx, objectID)
}

// NodeObjectEnsurer is optionally implemented by an ObjectFetcher that can
// prefetch all referenced objects for a node in a single call.
type NodeObjectEnsurer interface {
	EnsureNodeObjects(ctx context.Context, nodeID string) error
}

// BuildOptions configures a static site export run.
type BuildOptions struct {
	Vault       *vault.Vault
	Config      PublishConfig
	OutputDir   string
	Force       bool
	SiteFS      fs.FS
	Themes      ThemePair
	Fetcher     ObjectFetcher
	GeneratedAt time.Time
}

type exportedObject struct {
	rec      vault.ObjectRecord
	relPath  string
	assetURL string
}

type exportContext struct {
	ctx        context.Context
	vault      *vault.Vault
	cfg        PublishConfig
	plan       *SitePlan
	fetcher    ObjectFetcher
	localObjs  map[string]vault.ObjectRecord
	usedObjs   map[string]exportedObject
	missingErr map[string]string
	warnings   []PublishWarning
	warned     map[string]struct{}
	now        time.Time
}

// Build exports a Vault snapshot into a self-contained static site directory,
// writing data/site.json, data/search.json, data/docs/<id>.json, deduplicated
// assets/<sha256>.<ext>, optional frontend runtime files from SiteFS (skipping
// pdfjs/ when no PDF is published), .nojekyll, and .guta-site-manifest.json.
func Build(ctx context.Context, opts BuildOptions) (*PublishReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Vault == nil {
		return nil, errors.New("sitepublish: nil vault")
	}

	cfg := opts.Config
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Title == "" {
		cfg.Title = defaultSiteTitle(opts.Vault.Root())
	}

	outDir := strings.TrimSpace(opts.OutputDir)
	if outDir == "" {
		outDir = cfg.OutputDir
	}
	if outDir == "" {
		return nil, errors.New("sitepublish: empty output directory")
	}

	now := opts.GeneratedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	meta := opts.Vault.Meta()

	// Validate target directory and manifest before fetching or writing anything.
	writer, err := OpenSiteWriter(outDir, WriteOptions{
		Force:       opts.Force,
		VaultID:     meta.VaultID,
		GeneratedAt: now,
	})
	if err != nil {
		return nil, err
	}

	nodes, err := opts.Vault.ListNodes(ctx, vault.ListFilter{IncludeDeleted: false})
	if err != nil {
		return nil, fmt.Errorf("sitepublish: list nodes: %w", err)
	}
	plan, err := PlanSite(nodes, cfg)
	if err != nil {
		return nil, err
	}

	ec := &exportContext{
		ctx:        ctx,
		vault:      opts.Vault,
		cfg:        cfg,
		plan:       plan,
		fetcher:    opts.Fetcher,
		localObjs:  make(map[string]vault.ObjectRecord),
		usedObjs:   make(map[string]exportedObject),
		missingErr: make(map[string]string),
		warnings:   append([]PublishWarning(nil), plan.Warnings...),
		warned:     make(map[string]struct{}),
		now:        now,
	}

	ec.resolveNodeObjects()

	docs := make([]DocPayload, 0, len(plan.PublishedDocs))
	searchEntries := make([]SearchEntry, 0, len(plan.PublishedDocs))
	for _, node := range plan.PublishedDocs {
		doc, searchBody := ec.exportDoc(node)
		docs = append(docs, doc)
		searchEntries = append(searchEntries, buildSearchEntry(node, doc, searchBody))
	}
	rebuildBacklinks(docs)

	// Write deduplicated immutable objects first so sizes are accurate.
	objIDs := make([]string, 0, len(ec.usedObjs))
	for sha := range ec.usedObjs {
		objIDs = append(objIDs, sha)
	}
	slices.Sort(objIDs)
	var assetBytes int64
	for _, sha := range objIDs {
		obj := ec.usedObjs[sha]
		of, err := ec.vault.OpenObject(ctx, sha)
		if err != nil {
			ec.addWarning("", sha, "missing_object", fmt.Sprintf("open object failed: %v", err))
			continue
		}
		err = writer.WriteStream(obj.relPath, of)
		_ = of.Close()
		if err != nil {
			return nil, fmt.Errorf("sitepublish: write asset %q: %w", obj.relPath, err)
		}
		assetBytes += obj.rec.ByteSize
	}

	for _, doc := range docs {
		raw, err := json.Marshal(doc)
		if err != nil {
			return nil, fmt.Errorf("sitepublish: encode doc %q: %w", doc.ID, err)
		}
		if err := writer.WriteFile("data/docs/"+doc.ID+".json", raw); err != nil {
			return nil, err
		}
	}

	searchIndex := SearchIndex{
		SchemaVersion: SearchIndexSchemaVersion,
		GeneratedAt:   now.UTC(),
		Entries:       searchEntries,
	}
	searchBytes, err := json.Marshal(searchIndex)
	if err != nil {
		return nil, fmt.Errorf("sitepublish: encode search index: %w", err)
	}
	if err := writer.WriteFile("data/search.json", searchBytes); err != nil {
		return nil, err
	}

	plan.Stats.ObjectCount = len(objIDs)
	plan.Stats.TotalBytes = assetBytes
	themes := normalizeThemePair(opts.Themes, cfg.ThemeMode)
	siteData := SiteData{
		SchemaVersion:  SiteDataSchemaVersion,
		Title:          cfg.Title,
		Subtitle:       cfg.Subtitle,
		Locale:         cfg.Locale,
		VaultID:        meta.VaultID,
		GeneratedAt:    now.UTC(),
		RootNodeID:     plan.RootNodeID,
		HomeNodeID:     plan.HomeNodeID,
		HomeIsOverview: plan.HomeIsOverview,
		HasPDF:         plan.Stats.HasPDF,
		Themes:         themes,
		Tree:           plan.Tree,
		Tags:           plan.Tags,
		Stats:          plan.Stats,
	}
	siteBytes, err := json.Marshal(siteData)
	if err != nil {
		return nil, fmt.Errorf("sitepublish: encode site data: %w", err)
	}
	if err := writer.WriteFile("data/site.json", siteBytes); err != nil {
		return nil, err
	}

	if opts.SiteFS != nil {
		if err := copySiteRuntime(writer, opts.SiteFS, plan.Stats.HasPDF); err != nil {
			return nil, err
		}
	}

	res, err := writer.Commit()
	if err != nil {
		return nil, err
	}

	absOut, err := filepath.Abs(outDir)
	if err != nil {
		absOut = outDir
	}
	return &PublishReport{
		OutputDir:      absOut,
		VaultID:        meta.VaultID,
		DocCount:       plan.Stats.DocCount,
		FolderCount:    plan.Stats.FolderCount,
		ObjectCount:    len(objIDs),
		TotalBytes:     res.TotalBytes,
		HasPDF:         plan.Stats.HasPDF,
		HomeNodeID:     plan.HomeNodeID,
		HomeIsOverview: plan.HomeIsOverview,
		WrittenFiles:   res.WrittenFiles,
		RemovedFiles:   res.RemovedFiles,
		Warnings:       ec.warnings,
	}, nil
}

func (ec *exportContext) exportDoc(node vault.Node) (DocPayload, string) {
	doc := DocPayload{
		ID:          node.ID,
		Kind:        string(node.Kind),
		DocType:     string(node.DocType),
		Title:       node.Title,
		Tags:        append([]string(nil), node.Tags...),
		CreatedAt:   node.CreatedAt,
		UpdatedAt:   node.UpdatedAt,
		ContentHash: node.ContentHash,
		Breadcrumbs: ec.plan.Breadcrumbs[node.ID],
	}
	if children := ec.plan.ChildrenByParent[node.ID]; len(children) > 0 {
		doc.Children = make([]DocChildItem, 0, len(children))
		for _, ch := range children {
			doc.Children = append(doc.Children, DocChildItem{
				ID:        ch.ID,
				Kind:      string(ch.Kind),
				DocType:   string(ch.DocType),
				Title:     ch.Title,
				UpdatedAt: ch.UpdatedAt,
			})
		}
	}

	switch node.EffectiveDocType() {
	case vault.DocTypeKDoc:
		return ec.exportKDoc(node, doc)
	case vault.DocTypeMarkdown:
		return ec.exportMarkdown(node, doc)
	case vault.DocTypeDrawing:
		return ec.exportDrawing(node, doc)
	case vault.DocTypeFile:
		if vault.IsPDFNode(&node) {
			return ec.exportPDF(node, doc)
		}
		return ec.exportGenericFile(node, doc)
	default:
		return ec.exportGenericFile(node, doc)
	}
}

func (ec *exportContext) exportKDoc(node vault.Node, doc DocPayload) (DocPayload, string) {
	ec.collectEmbeddedDrawings(node, &doc)
	raw, ok := ec.readObjectBytes(node.ID, node.Payload)
	if !ok {
		doc.Degraded = true
		doc.DegradedReason = "document payload unavailable"
		if node.Payload != nil {
			if sha, err := vault.NormalizeObjectSHA256(node.Payload.ObjectID); err == nil {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
			}
		}
		return doc, ""
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		ec.addWarning(node.ID, payloadObjectID(node.Payload), "invalid_payload", "kdoc payload is not valid JSON")
		doc.Degraded = true
		doc.DegradedReason = "invalid kdoc payload"
		return doc, ""
	}
	doc.Body = body
	doc.Outlinks = sanitizeKDocLinks(body, ec.plan.PublishedMap, ec.cfg.Locale)
	ec.collectKDocAssets(node.ID, &doc, body)
	for _, sha := range vault.ExtractMarkdownObjectIDs(raw) {
		ec.registerDocAsset(node.ID, &doc, sha, "", "")
	}
	plain := extractKDocPlainText(body)
	return doc, plain
}

func (ec *exportContext) exportMarkdown(node vault.Node, doc DocPayload) (DocPayload, string) {
	raw, ok := ec.readObjectBytes(node.ID, node.Payload)
	if !ok {
		doc.Degraded = true
		doc.DegradedReason = "document payload unavailable"
		if node.Payload != nil {
			if sha, err := vault.NormalizeObjectSHA256(node.Payload.ObjectID); err == nil {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
			}
		}
		return doc, ""
	}
	converted, err := convertMarkdownToKDoc(raw)
	if err != nil {
		ec.addWarning(node.ID, payloadObjectID(node.Payload), "invalid_payload", err.Error())
		doc.Degraded = true
		doc.DegradedReason = "failed to convert markdown"
		return doc, ""
	}
	doc.Body = converted.body
	doc.MarkdownAnchors = converted.anchors
	doc.Outlinks = sanitizeKDocLinks(converted.body, ec.plan.PublishedMap, ec.cfg.Locale)
	ec.collectKDocAssets(node.ID, &doc, converted.body)
	for _, sha := range vault.ExtractMarkdownObjectIDs(raw) {
		ec.registerDocAsset(node.ID, &doc, sha, "", "")
	}
	plain := extractKDocPlainText(converted.body)
	return doc, plain
}

func (ec *exportContext) collectEmbeddedDrawings(node vault.Node, doc *DocPayload) {
	embedded := vault.ExtractEmbeddedDrawingRefs(node.Sidecars)
	if len(embedded) == 0 {
		return
	}
	if doc.Drawings == nil {
		doc.Drawings = make(map[string]DocDrawingRef, len(embedded))
	}
	for key, ref := range embedded {
		drwID, verStr, ok := strings.Cut(key, "#")
		var ver int64
		if ok {
			ver, _ = strconv.ParseInt(verStr, 10, 64)
		} else {
			drwID = key
		}
		out := DocDrawingRef{
			ID:       drwID,
			Version:  ver,
			Title:    ref.Title,
			WidthPx:  ref.WidthPx,
			HeightPx: ref.HeightPx,
		}
		if ref.SVGObjectID != "" {
			if obj, ok := ec.ensureExportedObject(node.ID, ref.SVGObjectID); ok {
				out.SVGURL = obj.assetURL
			} else if sha, err := vault.NormalizeObjectSHA256(ref.SVGObjectID); err == nil {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
			}
		}
		if ref.PNGObjectID != "" {
			if obj, ok := ec.ensureExportedObject(node.ID, ref.PNGObjectID); ok {
				out.PNGURL = obj.assetURL
			} else if sha, err := vault.NormalizeObjectSHA256(ref.PNGObjectID); err == nil {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
			}
		}
		if out.SVGURL == "" && out.PNGURL == "" {
			out.Missing = true
			ec.addWarning(node.ID, "", "drawing_preview_missing", fmt.Sprintf("embedded drawing %s has no available svg or png preview", key))
		}
		doc.Drawings[key] = out
	}
}

func (ec *exportContext) exportDrawing(node vault.Node, doc DocPayload) (DocPayload, string) {
	drw := DocDrawingRef{
		ID:       node.ID,
		Title:    node.Title,
		WidthPx:  vault.MetaInt(node.Meta, "width_px"),
		HeightPx: vault.MetaInt(node.Meta, "height_px"),
	}
	if svgRef, ok := node.Sidecar(vault.SidecarPreviewSVG); ok {
		if obj, exported := ec.ensureExportedObject(node.ID, svgRef.ObjectID); exported {
			drw.SVGURL = obj.assetURL
		} else if sha, err := vault.NormalizeObjectSHA256(svgRef.ObjectID); err == nil {
			doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
		}
	}
	if pngRef, ok := node.Sidecar(vault.SidecarPreviewPNG); ok {
		if obj, exported := ec.ensureExportedObject(node.ID, pngRef.ObjectID); exported {
			drw.PNGURL = obj.assetURL
		} else if sha, err := vault.NormalizeObjectSHA256(pngRef.ObjectID); err == nil {
			doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
		}
	}
	if drw.SVGURL == "" && drw.PNGURL == "" {
		drw.Missing = true
		doc.Degraded = true
		doc.DegradedReason = "drawing preview unavailable"
		ec.addWarning(node.ID, "", "drawing_preview_missing", "drawing node has no available preview_svg or preview_png")
	}
	doc.Drawings = map[string]DocDrawingRef{
		node.ID: drw,
	}
	return doc, ec.indexedSearchText(node.ID, true)
}

func (ec *exportContext) exportPDF(node vault.Node, doc DocPayload) (DocPayload, string) {
	pdf := &DocPDFPayload{}
	if node.Payload != nil {
		pdf.Filename = node.Payload.Filename
		pdf.ByteSize = node.Payload.ByteSize
		if obj, ok := ec.ensureExportedObject(node.ID, node.Payload.ObjectID); ok {
			pdf.URL = obj.assetURL
			if pdf.Filename == "" {
				pdf.Filename = obj.rec.SHA256 + "." + obj.rec.Extension
			}
			if pdf.ByteSize <= 0 {
				pdf.ByteSize = obj.rec.ByteSize
			}
		} else {
			pdf.Missing = true
			doc.Degraded = true
			doc.DegradedReason = "pdf object unavailable"
			if sha, err := vault.NormalizeObjectSHA256(node.Payload.ObjectID); err == nil {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
			}
		}
	} else {
		pdf.Missing = true
		doc.Degraded = true
		doc.DegradedReason = "pdf payload missing"
	}

	// Privacy invariant: NEVER export annotations sidecar when disabled.
	if ec.cfg.IncludePDFAnnotations {
		if annRef, ok := node.Sidecar(vault.SidecarAnnotations); ok {
			if obj, exported := ec.ensureExportedObject(node.ID, annRef.ObjectID); exported {
				pdf.AnnotationsURL = obj.assetURL
				pdf.HasAnnotations = true
			} else if sha, err := vault.NormalizeObjectSHA256(annRef.ObjectID); err == nil {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
			}
		}
	}
	doc.PDF = pdf
	return doc, ec.indexedSearchText(node.ID, ec.cfg.IncludePDFAnnotations)
}

func (ec *exportContext) exportGenericFile(node vault.Node, doc DocPayload) (DocPayload, string) {
	searchBody := ec.indexedSearchText(node.ID, true)
	file := &DocFilePayload{
		DocType: string(node.DocType),
		Excerpt: truncateRunes(compactWhitespace(searchBody), maxSearchExcerptRunes),
	}
	if node.Payload != nil {
		file.Filename = node.Payload.Filename
		file.MimeType = node.Payload.MimeType
		file.ByteSize = node.Payload.ByteSize
		if sha, err := vault.NormalizeObjectSHA256(node.Payload.ObjectID); err == nil {
			file.SHA256 = sha
		}
		if obj, ok := ec.ensureExportedObject(node.ID, node.Payload.ObjectID); ok {
			file.URL = obj.assetURL
			if file.Filename == "" {
				file.Filename = obj.rec.SHA256 + "." + obj.rec.Extension
			}
			if file.MimeType == "" {
				file.MimeType = obj.rec.MediaType
			}
			if file.ByteSize <= 0 {
				file.ByteSize = obj.rec.ByteSize
			}
		} else {
			file.Missing = true
			doc.Degraded = true
			doc.DegradedReason = "file object unavailable"
			if file.SHA256 != "" {
				doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, file.SHA256)
			}
		}
	} else {
		file.Missing = true
		doc.Degraded = true
		doc.DegradedReason = "file payload missing"
	}
	doc.File = file
	return doc, searchBody
}

func (ec *exportContext) indexedSearchText(nodeID string, includePDFComments bool) string {
	blocks, err := ec.vault.IndexedBlocks(ec.ctx, nodeID)
	if err != nil || len(blocks) == 0 {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if !includePDFComments && (strings.HasPrefix(b.BlockID, "pdf_comment_") || b.BlockType == "pdf_comment") {
			continue
		}
		t := strings.TrimSpace(b.Text)
		if t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func (ec *exportContext) resolveNodeObjects() {
	if ec.fetcher == nil {
		return
	}
	ensurer, hasEnsurer := ec.fetcher.(NodeObjectEnsurer)
	ensuredNodes := make(map[string]bool)
	attempted := make(map[string]bool)

	for _, node := range ec.plan.PublishedDocs {
		directIDs := ec.directNodeObjectIDs(node)
		if hasEnsurer && !ensuredNodes[node.ID] && ec.hasAnyMissingObject(directIDs) {
			ensuredNodes[node.ID] = true
			if err := ensurer.EnsureNodeObjects(ec.ctx, node.ID); err != nil {
				msg := fmt.Sprintf("object fetch failed: %v", err)
				for _, sha := range directIDs {
					if _, ok := ec.lookupLocalObject(sha); !ok && ec.missingErr[sha] == "" {
						ec.missingErr[sha] = msg
					}
				}
			}
		}

		// Iteratively discover inline object references (e.g., images/attachments
		// inside a payload that may itself have just been fetched) until convergence.
		for {
			progress := false
			candidateIDs := ec.discoverNodeObjectIDs(node)
			for _, sha := range candidateIDs {
				if _, ok := ec.lookupLocalObject(sha); ok {
					continue
				}
				if attempted[sha] {
					continue
				}
				attempted[sha] = true
				if err := ec.fetcher.FetchObject(ec.ctx, sha); err != nil {
					ec.missingErr[sha] = fmt.Sprintf("object fetch failed: %v", err)
					continue
				}
				delete(ec.localObjs, sha)
				if _, ok := ec.lookupLocalObject(sha); ok {
					delete(ec.missingErr, sha)
					progress = true
				}
			}
			if !progress {
				break
			}
		}
	}
}

func (ec *exportContext) hasAnyMissingObject(ids []string) bool {
	for _, sha := range ids {
		if _, ok := ec.lookupLocalObject(sha); !ok {
			return true
		}
	}
	return false
}

func (ec *exportContext) directNodeObjectIDs(node vault.Node) []string {
	var out []string
	add := func(raw string) {
		if sha, err := vault.NormalizeObjectSHA256(raw); err == nil {
			out = appendUniqueSorted(out, sha)
		}
	}
	if node.Payload != nil {
		add(node.Payload.ObjectID)
	}
	skipAnnotations := vault.IsPDFNode(&node) && !ec.cfg.IncludePDFAnnotations
	for key, sc := range node.Sidecars {
		if skipAnnotations && key == vault.SidecarAnnotations {
			continue
		}
		add(sc.ObjectID)
	}
	return out
}

func (ec *exportContext) discoverNodeObjectIDs(node vault.Node) []string {
	out := ec.directNodeObjectIDs(node)
	docType := node.EffectiveDocType()
	if node.Payload == nil || (docType != vault.DocTypeKDoc && docType != vault.DocTypeMarkdown) {
		return out
	}
	payloadSHA, err := vault.NormalizeObjectSHA256(node.Payload.ObjectID)
	if err != nil {
		return out
	}
	if _, ok := ec.lookupLocalObject(payloadSHA); !ok {
		return out
	}
	_, raw, err := ec.vault.ReadObjectBytes(ec.ctx, payloadSHA)
	if err != nil || len(raw) == 0 {
		return out
	}
	for _, sha := range vault.ExtractMarkdownObjectIDs(raw) {
		out = appendUniqueSorted(out, sha)
	}
	if docType == vault.DocTypeKDoc {
		var body map[string]any
		if json.Unmarshal(raw, &body) == nil && body != nil {
			for _, sha := range extractKDocAssetIDs(body) {
				out = appendUniqueSorted(out, sha)
			}
		}
	}
	return out
}

func extractKDocAssetIDs(body map[string]any) []string {
	var out []string
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if n == nil {
			return
		}
		typ, _ := n["type"].(string)
		if typ == "image" || typ == "attachment" {
			if attrs, ok := n["attrs"].(map[string]any); ok {
				if rawID, ok := attrs["assetId"].(string); ok {
					if sha, err := vault.NormalizeObjectSHA256(rawID); err == nil {
						out = appendUniqueSorted(out, sha)
					}
				}
			}
		}
		if content, ok := n["content"].([]any); ok {
			for _, item := range content {
				if child, ok := item.(map[string]any); ok {
					walk(child)
				}
			}
		}
	}
	walk(body)
	return out
}

func (ec *exportContext) collectKDocAssets(nodeID string, doc *DocPayload, body map[string]any) {
	for _, sha := range extractKDocAssetIDs(body) {
		ec.registerDocAsset(nodeID, doc, sha, "", "")
	}
}

func (ec *exportContext) registerDocAsset(nodeID string, doc *DocPayload, sha, filename, mimeType string) DocAssetRef {
	if doc.Assets == nil {
		doc.Assets = make(map[string]DocAssetRef)
	}
	if obj, ok := ec.ensureExportedObject(nodeID, sha); ok {
		ref := DocAssetRef{
			ObjectID: sha,
			URL:      obj.assetURL,
			Filename: firstNonEmpty(filename, sha+"."+obj.rec.Extension),
			MimeType: firstNonEmpty(mimeType, obj.rec.MediaType),
			ByteSize: obj.rec.ByteSize,
		}
		doc.Assets[sha] = ref
		return ref
	}
	ref := DocAssetRef{
		ObjectID: sha,
		Filename: filename,
		MimeType: mimeType,
		Missing:  true,
	}
	doc.Assets[sha] = ref
	doc.MissingObjects = appendUniqueSorted(doc.MissingObjects, sha)
	return ref
}

func (ec *exportContext) ensureExportedObject(nodeID, objectID string) (exportedObject, bool) {
	sha, err := vault.NormalizeObjectSHA256(objectID)
	if err != nil {
		return exportedObject{}, false
	}
	if existing, ok := ec.usedObjs[sha]; ok {
		return existing, true
	}
	rec, ok := ec.lookupLocalObject(sha)
	if !ok {
		ec.addWarning(nodeID, sha, "missing_object", ec.missingObjectMessage(sha))
		return exportedObject{}, false
	}
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(rec.Extension)), ".")
	if ext == "" {
		ext = "bin"
	}
	rel := "assets/" + sha + "." + ext
	obj := exportedObject{
		rec:      rec,
		relPath:  rel,
		assetURL: "./" + rel,
	}
	ec.usedObjs[sha] = obj
	return obj, true
}

func (ec *exportContext) lookupLocalObject(sha string) (vault.ObjectRecord, bool) {
	if rec, ok := ec.localObjs[sha]; ok {
		return rec, true
	}
	rec, err := ec.vault.GetObjectRecord(ec.ctx, sha)
	if err != nil {
		return vault.ObjectRecord{}, false
	}
	ec.localObjs[sha] = rec
	return rec, true
}

func (ec *exportContext) readObjectBytes(nodeID string, ref *vault.ObjectRef) ([]byte, bool) {
	if ref == nil {
		return nil, false
	}
	sha, err := vault.NormalizeObjectSHA256(ref.ObjectID)
	if err != nil {
		return nil, false
	}
	rec, data, err := ec.vault.ReadObjectBytes(ec.ctx, sha)
	if err != nil {
		ec.addWarning(nodeID, sha, "missing_object", ec.missingObjectMessage(sha))
		return nil, false
	}
	if rec != nil {
		ec.localObjs[sha] = *rec
	}
	return data, true
}

func (ec *exportContext) missingObjectMessage(sha string) string {
	if msg := ec.missingErr[sha]; msg != "" {
		return msg
	}
	if ec.fetcher == nil {
		return "object is missing locally and no object fetcher is configured"
	}
	return "object is missing locally"
}

func (ec *exportContext) addWarning(nodeID, objectID, kind, message string) {
	key := nodeID + "\x00" + objectID + "\x00" + kind
	if _, dup := ec.warned[key]; dup {
		return
	}
	ec.warned[key] = struct{}{}
	ec.warnings = append(ec.warnings, PublishWarning{
		NodeID:   nodeID,
		ObjectID: objectID,
		Kind:     kind,
		Message:  message,
	})
}

func copySiteRuntime(writer *SiteWriter, siteFS fs.FS, hasPDF bool) error {
	return fs.WalkDir(siteFS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." || d.IsDir() {
			return nil
		}
		cleaned := path.Clean(p)
		isIndex := cleaned == "index.html"
		isRootFile := !strings.Contains(cleaned, "/")
		isApp := strings.HasPrefix(cleaned, "app/")
		isPDFJS := strings.HasPrefix(cleaned, "pdfjs/")
		if isPDFJS {
			if !hasPDF {
				return nil
			}
		} else if !isIndex && !isRootFile && !isApp {
			return nil
		}
		f, err := siteFS.Open(p)
		if err != nil {
			return fmt.Errorf("sitepublish: open runtime asset %q: %w", p, err)
		}
		err = writer.WriteStream(cleaned, f)
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("sitepublish: copy runtime asset %q: %w", cleaned, err)
		}
		return nil
	})
}

func buildSearchEntry(node vault.Node, doc DocPayload, rawBody string) SearchEntry {
	pathParts := make([]string, 0, len(doc.Breadcrumbs))
	for _, b := range doc.Breadcrumbs {
		if strings.TrimSpace(b.Title) != "" {
			pathParts = append(pathParts, b.Title)
		}
	}
	body := compactWhitespace(rawBody)
	excerpt := truncateRunes(body, maxSearchExcerptRunes)
	body = truncateRunes(body, maxSearchBodyRunes)
	tags := append([]string{}, node.Tags...)
	if tags == nil {
		tags = []string{}
	}
	return SearchEntry{
		ID:      node.ID,
		Title:   node.Title,
		Path:    strings.Join(pathParts, " / "),
		Tags:    tags,
		DocType: string(node.DocType),
		Excerpt: excerpt,
		Body:    body,
	}
}

func extractKDocPlainText(node map[string]any) string {
	var b strings.Builder
	collectKDocText(node, &b)
	return strings.TrimSpace(b.String())
}

func collectKDocText(node map[string]any, b *strings.Builder) {
	if node == nil {
		return
	}
	typ, _ := node["type"].(string)
	switch typ {
	case "text":
		if text, ok := node["text"].(string); ok {
			b.WriteString(text)
		}
		return
	case "hardBreak":
		b.WriteByte('\n')
		return
	case "inlineMath", "mathBlock":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if latex, ok := attrs["latex"].(string); ok && latex != "" {
				b.WriteString(latex)
				b.WriteByte(' ')
			}
		}
		return
	case "mermaidBlock":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if code, ok := attrs["code"].(string); ok && code != "" {
				b.WriteString(code)
				b.WriteByte('\n')
			}
		}
		return
	case "image":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if alt, ok := attrs["altText"].(string); ok && alt != "" {
				b.WriteString(alt)
				b.WriteByte('\n')
			}
		}
		return
	case "documentRef":
		return
	case "tab":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if label, ok := attrs["label"].(string); ok && label != "" {
				b.WriteString(label)
				b.WriteByte('\n')
			}
		}
	case "details":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			if summary, ok := attrs["summary"].(string); ok && summary != "" {
				b.WriteString(summary)
				b.WriteByte('\n')
			}
		}
	}
	if content, ok := node["content"].([]any); ok {
		for _, item := range content {
			if child, ok := item.(map[string]any); ok {
				collectKDocText(child, b)
			}
		}
		switch typ {
		case "paragraph", "heading", "codeBlock", "blockquote", "listItem", "taskItem", "tableRow":
			b.WriteByte('\n')
		}
	}
}

func defaultSiteTitle(vaultRoot string) string {
	base := filepath.Base(filepath.Clean(strings.TrimSpace(vaultRoot)))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "谷塔站点"
	}
	return base
}

func normalizeThemePair(in ThemePair, mode string) ThemePair {
	out := in
	if strings.TrimSpace(out.Mode) == "" {
		out.Mode = mode
	}
	return out
}

func payloadObjectID(ref *vault.ObjectRef) string {
	if ref == nil {
		return ""
	}
	return ref.ObjectID
}

func compactWhitespace(s string) string {
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max]))
}

func appendUniqueSorted(slice []string, val string) []string {
	if slices.Contains(slice, val) {
		return slice
	}
	slice = append(slice, val)
	slices.Sort(slice)
	return slice
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
