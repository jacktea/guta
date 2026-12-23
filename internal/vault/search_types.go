package vault

// SearchRequest configures a block-level full-text search over the active vault.
type SearchRequest struct {
	Query string   `json:"query"`
	Limit int      `json:"limit,omitempty"`
	Tags  []string `json:"tags,omitempty"`
}

// SearchResult is one command-palette / MCP search hit. Title hits carry an
// empty BlockID; block hits carry the exact block_id and top_level_block_id so
// callers can scroll and highlight the owning block.
type SearchResult struct {
	DocID           string   `json:"doc_id"`
	Title           string   `json:"title"`
	DocType         string   `json:"doc_type"`
	MimeType        string   `json:"mime_type"`
	ByteSize        int64    `json:"byte_size"`
	ObjectReady     bool     `json:"object_ready"`
	MatchType       string   `json:"match_type"`
	BlockID         string   `json:"block_id,omitempty"`
	Anchor          string   `json:"anchor,omitempty"`
	Anchors         []string `json:"anchors,omitempty"`
	TopLevelBlockID string   `json:"top_level_block_id,omitempty"`
	BlockType       string   `json:"block_type,omitempty"`
	HeadingLevel    int      `json:"heading_level,omitempty"`
	Page            int      `json:"page,omitempty"`
	Snippet         string   `json:"snippet"`
	PlainSnippet    string   `json:"plain_snippet"`
	Tags            []string `json:"tags,omitempty"`
	Score           float64  `json:"score"`
}

// SearchResponse is the deterministic result list for one search request.
type SearchResponse struct {
	Query   string         `json:"query"`
	Results []SearchResult `json:"results"`
	Total   int            `json:"total"`
}

// DocumentLinkEntry describes one outgoing or incoming documentLink mark.
type DocumentLinkEntry struct {
	DocID         string `json:"doc_id"`
	Title         string `json:"title"`
	BlockID       string `json:"block_id,omitempty"`
	SourceBlockID string `json:"source_block_id,omitempty"`
	OccurrenceID  string `json:"occurrence_id,omitempty"`
	Snippet       string `json:"snippet,omitempty"`
}

// DocumentLinks is the outlink/backlink graph view for one document.
type DocumentLinks struct {
	DocID     string              `json:"doc_id"`
	Title     string              `json:"title"`
	Outlinks  []DocumentLinkEntry `json:"outlinks"`
	Backlinks []DocumentLinkEntry `json:"backlinks"`
}
