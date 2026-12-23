package sitepublish

import "time"

const (
	// ManifestFilename tracks every relative file path written by Gota inside
	// a static site output directory for safe incremental cleanup.
	ManifestFilename = ".gota-site-manifest.json"
	// NoJekyllFilename disables Jekyll processing on GitHub Pages.
	NoJekyllFilename = ".nojekyll"
	// ManifestSchemaVersion is the current schema version of .gota-site-manifest.json.
	ManifestSchemaVersion = 1
	// SiteDataSchemaVersion is the current schema version of data/site.json.
	SiteDataSchemaVersion = 1
	// SearchIndexSchemaVersion is the current schema version of data/search.json.
	SearchIndexSchemaVersion = 1
	// PublishConfigFilename is the local per-vault publish config filename under .vault/.
	PublishConfigFilename = "publish_config.json"
)

// ThemeTokens mirrors the 35 semantic color tokens shared by internal/desktop
// and frontend/src/theme.ts. No omitempty tags are used so exported site.json
// always contains the complete 35-token contract.
type ThemeTokens struct {
	Background     string `json:"background"`
	Surface        string `json:"surface"`
	SurfaceHover   string `json:"surface_hover"`
	SurfacePressed string `json:"surface_pressed"`
	Border         string `json:"border"`
	BorderStrong   string `json:"border_strong"`
	Canvas         string `json:"canvas"`
	Text           string `json:"text"`
	TextMuted      string `json:"text_muted"`
	Accent         string `json:"accent"`
	AccentHover    string `json:"accent_hover"`
	AccentPressed  string `json:"accent_pressed"`
	AccentText     string `json:"accent_text"`
	InactiveAccent string `json:"inactive_accent"`
	Selection      string `json:"selection"`
	Focus          string `json:"focus"`
	Danger         string `json:"danger"`
	Warning        string `json:"warning"`
	Success        string `json:"success"`
	Scrollbar      string `json:"scrollbar"`
	Link           string `json:"link"`
	QuoteBg        string `json:"quote_bg"`
	QuoteBorder    string `json:"quote_border"`
	CodeBg         string `json:"code_bg"`
	CodeBar        string `json:"code_bar"`
	CodeBorder     string `json:"code_border"`
	CodeText       string `json:"code_text"`
	CodeMuted      string `json:"code_muted"`
	TokKw          string `json:"tok_kw"`
	TokStr         string `json:"tok_str"`
	TokNum         string `json:"tok_num"`
	TokCom         string `json:"tok_com"`
	TokFn          string `json:"tok_fn"`
	TokKey         string `json:"tok_key"`
	TokPun         string `json:"tok_pun"`
}

// ThemeDefinition describes a resolved light or dark theme embedded into site.json.
type ThemeDefinition struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	NameZH      string      `json:"name_zh,omitempty"`
	NameEN      string      `json:"name_en,omitempty"`
	Description string      `json:"description,omitempty"`
	Mode        string      `json:"mode"`
	Builtin     bool        `json:"builtin,omitempty"`
	Tokens      ThemeTokens `json:"tokens"`
}

// ThemePair carries the default color mode and paired light/dark themes in site.json.
type ThemePair struct {
	Mode  string          `json:"mode"`
	Light ThemeDefinition `json:"light"`
	Dark  ThemeDefinition `json:"dark"`
}

// SiteNode represents a node in the exported navigation tree inside data/site.json.
type SiteNode struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	DocType        string     `json:"doc_type,omitempty"`
	Title          string     `json:"title"`
	ParentID       string     `json:"parent_id,omitempty"`
	SortOrder      int64      `json:"sort_order"`
	Tags           []string   `json:"tags,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	HasContent     bool       `json:"has_content"`
	IsFolder       bool       `json:"is_folder"`
	IsPageAsFolder bool       `json:"is_page_as_folder"`
	Children       []SiteNode `json:"children,omitempty"`
}

// SiteTag summarizes one normalized tag across published nodes.
type SiteTag struct {
	Tag     string   `json:"tag"`
	Display string   `json:"display"`
	Count   int      `json:"count"`
	NodeIDs []string `json:"node_ids"`
}

// SiteStats holds aggregate counters displayed in the overview page and report.
type SiteStats struct {
	DocCount    int   `json:"doc_count"`
	FolderCount int   `json:"folder_count"`
	ObjectCount int   `json:"object_count"`
	TagCount    int   `json:"tag_count"`
	TotalBytes  int64 `json:"total_bytes"`
	PDFCount    int   `json:"pdf_count"`
	HasPDF      bool  `json:"has_pdf"`
}

// SiteData is the JSON payload stored at data/site.json.
type SiteData struct {
	SchemaVersion  int        `json:"schema_version"`
	Title          string     `json:"title"`
	Subtitle       string     `json:"subtitle,omitempty"`
	Locale         string     `json:"locale"`
	VaultID        string     `json:"vault_id"`
	GeneratedAt    time.Time  `json:"generated_at"`
	RootNodeID     string     `json:"root_node_id,omitempty"`
	HomeNodeID     string     `json:"home_node_id,omitempty"`
	HomeIsOverview bool       `json:"home_is_overview"`
	HasPDF         bool       `json:"has_pdf"`
	Themes         ThemePair  `json:"themes"`
	Tree           []SiteNode `json:"tree"`
	Tags           []SiteTag  `json:"tags"`
	Stats          SiteStats  `json:"stats"`
}

// BreadcrumbItem describes one ancestor or self entry in a document breadcrumb trail.
type BreadcrumbItem struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
}

// DocChildItem summarizes a direct published child of a folder or page-as-folder node.
type DocChildItem struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	DocType   string    `json:"doc_type,omitempty"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DocLink describes an outlink or backlink between two published nodes.
type DocLink struct {
	NodeID  string `json:"node_id"`
	Title   string `json:"title"`
	BlockID string `json:"block_id,omitempty"`
	Kind    string `json:"kind,omitempty"`
	DocType string `json:"doc_type,omitempty"`
}

// DocAssetRef maps an object ID referenced by a document to its static asset path.
type DocAssetRef struct {
	ObjectID string `json:"object_id"`
	URL      string `json:"url,omitempty"`
	Filename string `json:"filename,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	ByteSize int64  `json:"byte_size,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}

// DocDrawingRef describes a standalone or embedded drawing preview reference.
type DocDrawingRef struct {
	ID       string `json:"id"`
	Version  int64  `json:"version,omitempty"`
	Title    string `json:"title,omitempty"`
	WidthPx  int    `json:"width_px,omitempty"`
	HeightPx int    `json:"height_px,omitempty"`
	SVGURL   string `json:"svg_url,omitempty"`
	PNGURL   string `json:"png_url,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}

// DocPDFPayload holds static paths and annotation flags for a PDF file node.
type DocPDFPayload struct {
	URL            string `json:"url,omitempty"`
	Filename       string `json:"filename,omitempty"`
	ByteSize       int64  `json:"byte_size,omitempty"`
	AnnotationsURL string `json:"annotations_url,omitempty"`
	HasAnnotations bool   `json:"has_annotations,omitempty"`
	Missing        bool   `json:"missing,omitempty"`
}

// DocFilePayload holds metadata and download link for non-PDF file or unknown doc_type nodes.
type DocFilePayload struct {
	URL      string `json:"url,omitempty"`
	Filename string `json:"filename,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	ByteSize int64  `json:"byte_size,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	DocType  string `json:"doc_type,omitempty"`
	Excerpt  string `json:"excerpt,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}

// DocPayload is the per-document JSON payload stored at data/docs/<node-id>.json.
type DocPayload struct {
	ID              string                   `json:"id"`
	Kind            string                   `json:"kind"`
	DocType         string                   `json:"doc_type,omitempty"`
	Title           string                   `json:"title"`
	Tags            []string                 `json:"tags,omitempty"`
	CreatedAt       time.Time                `json:"created_at"`
	UpdatedAt       time.Time                `json:"updated_at"`
	ContentHash     string                   `json:"content_hash,omitempty"`
	Breadcrumbs     []BreadcrumbItem         `json:"breadcrumbs,omitempty"`
	Children        []DocChildItem           `json:"children,omitempty"`
	Body            map[string]any           `json:"body,omitempty"`
	MarkdownAnchors map[string]string        `json:"markdown_anchors,omitempty"`
	Assets          map[string]DocAssetRef   `json:"assets,omitempty"`
	Drawings        map[string]DocDrawingRef `json:"drawings,omitempty"`
	PDF             *DocPDFPayload           `json:"pdf,omitempty"`
	File            *DocFilePayload          `json:"file,omitempty"`
	Outlinks        []DocLink                `json:"outlinks,omitempty"`
	Backlinks       []DocLink                `json:"backlinks,omitempty"`
	MissingObjects  []string                 `json:"missing_objects,omitempty"`
	Degraded        bool                     `json:"degraded,omitempty"`
	DegradedReason  string                   `json:"degraded_reason,omitempty"`
}

// SearchEntry is a single searchable record in data/search.json.
type SearchEntry struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Path    string   `json:"path"`
	Tags    []string `json:"tags"`
	DocType string   `json:"doc_type"`
	Excerpt string   `json:"excerpt"`
	Body    string   `json:"body"`
}

// SearchIndex is the offline search payload stored at data/search.json.
type SearchIndex struct {
	SchemaVersion int           `json:"schema_version"`
	GeneratedAt   time.Time     `json:"generated_at"`
	Entries       []SearchEntry `json:"entries"`
}

// PublishWarning reports a non-fatal warning produced while planning or exporting a site.
type PublishWarning struct {
	NodeID   string `json:"node_id,omitempty"`
	ObjectID string `json:"object_id,omitempty"`
	Kind     string `json:"kind"`
	Message  string `json:"message"`
}

// PublishReport summarizes the outcome of a static site publish run.
type PublishReport struct {
	OutputDir      string           `json:"output_dir"`
	VaultID        string           `json:"vault_id"`
	DocCount       int              `json:"doc_count"`
	FolderCount    int              `json:"folder_count"`
	ObjectCount    int              `json:"object_count"`
	TotalBytes     int64            `json:"total_bytes"`
	HasPDF         bool             `json:"has_pdf"`
	HomeNodeID     string           `json:"home_node_id,omitempty"`
	HomeIsOverview bool             `json:"home_is_overview"`
	WrittenFiles   []string         `json:"written_files"`
	RemovedFiles   []string         `json:"removed_files,omitempty"`
	Warnings       []PublishWarning `json:"warnings,omitempty"`
}

// Manifest is stored at .gota-site-manifest.json to record Gota-managed output files.
type Manifest struct {
	SchemaVersion int       `json:"schema_version"`
	GeneratedAt   time.Time `json:"generated_at"`
	VaultID       string    `json:"vault_id"`
	Files         []string  `json:"files"`
}
