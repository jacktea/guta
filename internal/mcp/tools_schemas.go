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
		Description: "List lightweight vault node metadata (id, kind, title, parent_id, tags, rev, deleted) without document bodies. Optionally filter by parent_id, tag, or include_deleted.",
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
		Description: "Search the vault's block-level Chinese/English FTS5 index. Returns document hits with highlighted snippet and block_id/top_level_block_id for precise reads.",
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
		Description: "Read a document with its current rev. Formats: markdown_annotated (default; includes <!-- id=<block_id> --> anchors and kdoc://doc/<id> links), outline (headings), or kdoc_json. Optional block_ids uses BlockIDFilter for partial reads.",
		InputSchema: objSchema(map[string]any{
			"doc_id": stringProp("Document node id."),
			"format": map[string]any{
				"type":        "string",
				"enum":        []string{"markdown_annotated", "outline", "kdoc_json"},
				"description": "Output format (default markdown_annotated).",
			},
			"block_ids": stringArrayProp("Optional block id filter for partial reads."),
		}, "doc_id"),
	}
}

func toolDocCreateDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolDocCreate,
		Description: "Create a new document or folder directly without stealing UI focus. Provide markdown (parsed and KDoc-validated) or kdoc JSON; documents default to an empty KDoc document. Folders cannot have content.",
		InputSchema: objSchema(map[string]any{
			"title":     stringProp("Node title (non-empty)."),
			"kind":      map[string]any{"type": "string", "enum": []string{"document", "folder"}, "description": "Node kind (default document)."},
			"parent_id": map[string]any{"type": []string{"string", "null"}, "description": "Optional parent node id (null/empty for root)."},
			"markdown":  stringProp("Optional Markdown body to parse into KDoc V1."),
			"kdoc":      map[string]any{"type": "object", "description": "Optional KDoc V1 JSON object."},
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
		Description: "Atomically patch blocks (insert_after/insert_before/replace/delete/move) with optimistic base_rev locking. Default mode=propose persists a reviewable proposal; mode=apply persists directly and hot-updates the active editor with addToHistory so Cmd+Z undoes it. Protected structural shell errors return enclosing_block_id/type and self_heal hints.",
		InputSchema: objSchema(map[string]any{
			"doc_id":   stringProp("Document node id."),
			"base_rev": intProp("Expected current document rev for optimistic locking."),
			"ops":      opsSchema,
			"mode":     map[string]any{"type": "string", "enum": []string{"propose", "apply"}, "description": "propose (default) or apply."},
		}, "doc_id", "base_rev", "ops"),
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
			"expected_rev": intProp("Optional expected current rev guard when applying merged_kdoc."),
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
