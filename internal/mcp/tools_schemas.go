package mcp

// --- schemas ---

func objSchema(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func stringArrayProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func toolVaultListTreeDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolVaultListTree,
		Description: "List lightweight vault node metadata (id, kind, doc_type, mime_type, byte_size, object_ready, payload, sidecars, meta, title, parent_id, tags, rev, deleted, anchors) without document bodies. Optionally filter by parent_id, tag, or include_deleted.",
		InputSchema: objSchema(map[string]any{
			"parent_id":       map[string]any{"type": []string{"string", "null"}, "description": "Parent node id; empty/null lists root nodes; omit to list all nodes."},
			"tag":             stringProp("Only return nodes with this tag."),
			"include_deleted": boolProp("Include soft-deleted trash nodes."),
		}),
	}
}

func toolVaultSearchDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolVaultSearch,
		Description: "Search the vault's unified sharded Chinese/English FTS5 index across all document types. Returns document hits with doc_type/mime_type/byte_size/object_ready plus highlighted snippet, block_id, anchor/anchors (sec_N, page_N, slide_N, drawing_text, pdf_comment_<id>).",
		InputSchema: objSchema(map[string]any{
			"query": stringProp("Search query (Chinese or English)."),
			"tags":  stringArrayProp("Optional tag filters (all must match)."),
			"limit": intProp("Maximum result count (default 20, max 200)."),
		}, "query"),
	}
}

func toolDocGetLinksDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocGetLinks,
		Description: "Return indexed outlinks and backlinks for a document (from documentLink marks).",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Document node id."),
		}, "doc_id"),
	}
}

func toolDocReadDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocRead,
		Description: "Read a document with its current rev, dispatched by doc_type. kdoc: markdown_annotated (default), outline, or kdoc_json. markdown: raw markdown/text (default), sections, or outline; block_ids slices sec_N sections. drawing: extracted text plus optional view_schema_json. file: indexed shard text supporting block_ids and page_range partial reads.",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Document node id."),
			"format": map[string]any{
				"type":        "string",
				"enum":        []string{"markdown_annotated", "outline", "kdoc_json", "markdown", "raw", "text", "sections", "view_schema_json"},
				"description": "Output format; valid values depend on doc_type (kdoc default markdown_annotated).",
			},
			"block_ids":           stringArrayProp("Optional block id/anchor filter for partial reads."),
			"page_range":          map[string]any{"type": []string{"array", "string"}, "description": "Optional inclusive page range [start,end] or \"start-end\" for file PDF partial reads."},
			"include_view_schema": boolProp("For drawing nodes: include view_schema_json in the response."),
		}, "doc_id"),
	}
}

func toolDocCreateDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocCreate,
		Description: "Create a new document or folder directly without stealing UI focus. doc_type defaults to kdoc: markdown is parsed and KDoc-validated or kdoc JSON is stored as a canonical JSON object in objects/. doc_type=markdown stores the raw markdown source bytes as a content-addressed object. Folders cannot have content.",
		InputSchema: objSchema(map[string]any{
			"title":     stringProp("Node title (non-empty)."),
			"kind":      map[string]any{"type": "string", "enum": []string{"document", "folder"}, "description": "Node kind (default document)."},
			"doc_type":  map[string]any{"type": "string", "enum": []string{"kdoc", "markdown"}, "description": "Document type (default kdoc)."},
			"parent_id": map[string]any{"type": []string{"string", "null"}, "description": "Optional parent node id (null/empty for root)."},
			"markdown":  stringProp("Markdown source: parsed into KDoc when doc_type=kdoc, stored verbatim as a content-addressed object when doc_type=markdown."),
			"kdoc":      map[string]any{"type": "object", "description": "Optional KDoc V1 JSON object (kdoc only)."},
			"tags":      stringArrayProp("Optional tags."),
		}, "title"),
	}
}

func toolDocUpdateMetaDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocUpdateMeta,
		Description: "Update document/folder metadata (title, parent_id, sort_order, tags). Default mode=apply; mode=propose stages a reviewable metadata proposal.",
		InputSchema: objSchema(map[string]any{
			"doc_id":     stringProp("Node id."),
			"title":      stringProp("New title."),
			"parent_id":  map[string]any{"type": []string{"string", "null"}, "description": "New parent id (null/empty moves to root)."},
			"sort_order": intProp("New sort order."),
			"tags":       stringArrayProp("Replacement tags list."),
			"mode":       map[string]any{"type": "string", "enum": []string{"apply", "propose"}, "description": "apply (default) or propose."},
		}, "doc_id"),
	}
}

func toolDocPatchBlocksDef() ToolDefinition {
	opsSchema := map[string]any{
		"type":        "array",
		"description": "Atomic block operations applied sequentially via kdoc.ApplyBlockOps.",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"op": map[string]any{
					"type": "string",
					"enum": []string{"insert_after", "insert_before", "replace", "delete", "move"},
				},
				"target_block_id": stringProp("Target block id (empty with insert_after appends, empty with insert_before prepends)."),
				"after_block_id":  stringProp("For move: destination anchor block id (empty moves to start)."),
				"markdown":        stringProp("Markdown payload parsed into KDoc blocks."),
				"blocks":          map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			},
			"required": []string{"op"},
		},
	}
	return ToolDefinition{
		Name:        ToolDocPatchBlocks,
		Description: "Atomically patch blocks (insert_after/insert_before/replace/delete/move) on kdoc documents only with optimistic base_rev locking. Non-kdoc document types return capability_unsupported. Default mode=propose persists a reviewable proposal; mode=apply persists directly and hot-updates the active editor.",
		InputSchema: objSchema(map[string]any{
			"doc_id":   stringProp("Document node id."),
			"base_rev": intProp("Expected current document rev for optimistic locking."),
			"ops":      opsSchema,
			"mode":     map[string]any{"type": "string", "enum": []string{"propose", "apply"}, "description": "propose (default) or apply."},
		}, "doc_id", "base_rev", "ops"),
	}
}

func toolDocUpdateTextDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocUpdateText,
		Description: "Replace the raw Markdown text of a markdown document with optimistic base_rev locking. Default mode=propose stages a reviewable text proposal (stale base_rev requires merged_text resolution); mode=apply writes the new text object directly and bumps rev. Non-markdown document types return capability_unsupported.",
		InputSchema: objSchema(map[string]any{
			"doc_id":   stringProp("Markdown document node id."),
			"base_rev": intProp("Expected current document rev for optimistic locking."),
			"text":     stringProp("Replacement raw Markdown text (may be empty)."),
			"mode":     map[string]any{"type": "string", "enum": []string{"propose", "apply"}, "description": "propose (default) or apply."},
		}, "doc_id", "base_rev", "text"),
	}
}

func toolProposalListDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolProposalList,
		Description: "List pending local-only proposals (patch or metadata) with base_rev and computed stale status.",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Optional document id filter."),
		}),
	}
}

func toolProposalResolveDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolProposalResolve,
		Description: "Accept or reject a proposal. A fresh accept writes the target document (rev bump, hash/index update) and clears the proposal. Accepting a stale proposal never overwrites: it returns status=stale, requires_merge=true and opens the kdoc-diff merge view when the GUI is available.",
		InputSchema: objSchema(map[string]any{
			"proposal_id":  stringProp("Proposal id."),
			"action":       map[string]any{"type": "string", "enum": []string{"accept", "reject"}},
			"merged_kdoc":  map[string]any{"type": "object", "description": "Optional manually merged KDoc V1 (validated before persist)."},
			"merged_text":  stringProp("Optional manually merged raw Markdown text for stale text proposals."),
			"expected_rev": intProp("Optional expected current rev guard when applying merged_kdoc or merged_text."),
		}, "proposal_id", "action"),
	}
}

func toolSyncStatusDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolSyncStatus,
		Description: "Return current WebDAV sync status and unresolved conflict records.",
		InputSchema: objSchema(map[string]any{}),
	}
}

func toolSyncTriggerDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolSyncTrigger,
		Description: "Trigger one immediate WebDAV pull+push sync cycle (or dry_run=true to inspect pending status without syncing).",
		InputSchema: objSchema(map[string]any{
			"dry_run": boolProp("When true, only report status/conflicts without starting sync."),
		}),
	}
}

func toolUIOpenDocDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolUIOpenDoc,
		Description: "Open a document in the running Gota GUI (selects/activates its editor tab and optionally scrolls to block_id). Requires a running GUI; headless mode returns ui_unavailable.",
		InputSchema: objSchema(map[string]any{
			"doc_id":   stringProp("Document node id."),
			"block_id": stringProp("Optional block id to scroll/highlight."),
		}, "doc_id"),
	}
}

func toolUIOpenDiffDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolUIOpenDiff,
		Description: "Open the proposal review KdocDiffView (merge mode) in the running Gota GUI. If proposal_id is omitted, opens the latest pending proposal for doc_id. Stale proposals show latest local doc vs proposal target for manual block-level merge. Requires a running GUI; headless mode returns ui_unavailable.",
		InputSchema: objSchema(map[string]any{
			"doc_id":      stringProp("Document id (used to pick the latest pending proposal if proposal_id omitted)."),
			"proposal_id": stringProp("Proposal id to review."),
		}),
	}
}
