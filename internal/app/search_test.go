package app_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

func richSearchDoc() map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type":  "heading",
				"id":    "h-arch",
				"attrs": map[string]any{"level": float64(1)},
				"content": []any{
					map[string]any{"type": "text", "text": "系统架构总览 Architecture"},
				},
			},
			map[string]any{
				"type": "paragraph",
				"id":   "p-mixed",
				"content": []any{
					map[string]any{"type": "text", "text": "本地知识库支持中文与英文混合检索及 FTS5 块级定位。"},
				},
			},
			map[string]any{
				"type":  "callout",
				"id":    "callout-1",
				"attrs": map[string]any{"kind": "info"},
				"content": []any{
					map[string]any{
						"type": "paragraph",
						"id":   "p-zh-nested",
						"content": []any{
							map[string]any{"type": "text", "text": "中文词组与二元切片测试。"},
						},
					},
				},
			},
		},
	}
}

func englishSearchDoc() map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "p-en",
				"content": []any{
					map[string]any{"type": "text", "text": "Architecture decisions for the Gota desktop knowledge base with SQLite FTS5 indexing."},
				},
			},
		},
	}
}

func linkedSourceDoc(targetDocID, targetBlockID string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "src-p1",
				"content": []any{
					map[string]any{"type": "text", "text": "参见 "},
					map[string]any{
						"type": "text",
						"text": "目标文档",
						"marks": []any{
							map[string]any{
								"type": "documentLink",
								"attrs": map[string]any{
									"occurrenceId": "occ_link_1",
									"documentId":   targetDocID,
									"blockId":      targetBlockID,
								},
							},
						},
					},
					map[string]any{"type": "text", "text": " 了解更多"},
				},
			},
		},
	}
}

func TestSearchMixedTokenizerRecallAndBlockLevelHits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault-search")
	if _, err := a.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer a.Close()

	doc1, err := a.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "架构设计笔记",
		Tags:  []string{"architecture", "go"},
		Kdoc:  richSearchDoc(),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(doc1): %v", err)
	}
	doc2, err := a.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Gota Desktop Knowledge Base",
		Tags:  []string{"notes"},
		Kdoc:  englishSearchDoc(),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(doc2): %v", err)
	}

	// Chinese phrase recall hits the exact nested block and reports both IDs.
	resp, err := a.Search(ctx, vault.SearchRequest{Query: "中文词组"})
	if err != nil {
		t.Fatalf("Search(中文词组): %v", err)
	}
	hit := findBlockHit(resp, "p-zh-nested")
	if hit == nil {
		t.Fatalf("Search(中文词组) missing nested block hit: %+v", resp.Results)
	}
	if hit.DocID != doc1.ID || hit.TopLevelBlockID != "callout-1" {
		t.Fatalf("nested hit = %+v, want doc=%s top=callout-1", hit, doc1.ID)
	}
	if !strings.Contains(hit.Snippet, "<mark>中文词组</mark>") {
		t.Fatalf("nested hit snippet not highlighted: %q", hit.Snippet)
	}
	if !strings.Contains(hit.PlainSnippet, "中文词组") || strings.Contains(hit.PlainSnippet, "<mark>") {
		t.Fatalf("nested hit plain snippet = %q", hit.PlainSnippet)
	}

	// Chinese bigram / two-character recall.
	for _, q := range []string{"知识库", "检索"} {
		resp, err := a.Search(ctx, vault.SearchRequest{Query: q})
		if err != nil {
			t.Fatalf("Search(%s): %v", q, err)
		}
		if findBlockHit(resp, "p-mixed") == nil {
			t.Fatalf("Search(%s) missing block p-mixed: %+v", q, resp.Results)
		}
	}

	// English prefix recall and case-insensitive term recall.
	resp, err = a.Search(ctx, vault.SearchRequest{Query: "arch"})
	if err != nil {
		t.Fatalf("Search(arch): %v", err)
	}
	if findBlockHit(resp, "p-en") == nil {
		t.Fatalf("Search(arch) missing English prefix block hit: %+v", resp.Results)
	}
	resp, err = a.Search(ctx, vault.SearchRequest{Query: "fts5"})
	if err != nil {
		t.Fatalf("Search(fts5): %v", err)
	}
	if findBlockHit(resp, "p-mixed") == nil {
		t.Fatalf("Search(fts5) missing mixed block hit: %+v", resp.Results)
	}

	// Mixed Chinese + English query requires both terms in the same block.
	resp, err = a.Search(ctx, vault.SearchRequest{Query: "中文 FTS5"})
	if err != nil {
		t.Fatalf("Search(中文 FTS5): %v", err)
	}
	if findBlockHit(resp, "p-mixed") == nil {
		t.Fatalf("Search(中文 FTS5) missing block hit: %+v", resp.Results)
	}
	if findBlockHit(resp, "p-zh-nested") != nil {
		t.Fatalf("Search(中文 FTS5) unexpectedly matched block without FTS5: %+v", resp.Results)
	}

	// Document title hit.
	resp, err = a.Search(ctx, vault.SearchRequest{Query: "架构"})
	if err != nil {
		t.Fatalf("Search(架构): %v", err)
	}
	titleHit := findTitleHit(resp, doc1.ID)
	if titleHit == nil || titleHit.MatchType != "title" || !strings.Contains(titleHit.Snippet, "<mark>架构</mark>") {
		t.Fatalf("title hit = %+v, want title hit for doc1", resp.Results)
	}

	// Tag filters.
	resp, err = a.Search(ctx, vault.SearchRequest{Query: "arch", Tags: []string{"notes"}})
	if err != nil {
		t.Fatalf("Search(tags): %v", err)
	}
	for _, r := range resp.Results {
		if r.DocID != doc2.ID {
			t.Fatalf("tag filter leaked doc %s: %+v", r.DocID, resp.Results)
		}
	}
	if findBlockHit(resp, "p-en") == nil {
		t.Fatalf("tag-filtered search missing doc2 block: %+v", resp.Results)
	}
	resp, err = a.Search(ctx, vault.SearchRequest{Tags: []string{"go"}})
	if err != nil {
		t.Fatalf("Search(empty query tags): %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].DocID != doc1.ID {
		t.Fatalf("empty query tag filter = %+v, want doc1", resp.Results)
	}

	// Update, delete, restore, and purge all keep the index in sync.
	updatedDoc := sampleKDoc("全新的检索词条 Unicorns")
	updatedDoc["content"].([]any)[0].(map[string]any)["id"] = "p-new"
	if _, err := a.UpdateDocument(ctx, doc1.ID, updatedDoc); err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "中文词组"})
	if findBlockHit(resp, "p-zh-nested") != nil {
		t.Fatalf("old term still indexed after update: %+v", resp.Results)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "unicorn"})
	if findBlockHit(resp, "p-new") == nil {
		t.Fatalf("updated term missing after update: %+v", resp.Results)
	}

	if _, err := a.RenameNode(ctx, doc2.ID, "Renamed Desktop Notes"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "renamed"})
	if findTitleHit(resp, doc2.ID) == nil {
		t.Fatalf("renamed title missing: %+v", resp.Results)
	}

	if _, err := a.DeleteNode(ctx, doc1.ID); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "unicorn"})
	if len(resp.Results) != 0 {
		t.Fatalf("deleted doc still indexed: %+v", resp.Results)
	}
	if _, err := a.RestoreNode(ctx, doc1.ID, vault.RestoreStrategyRoot); err != nil {
		t.Fatalf("RestoreNode: %v", err)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "unicorn"})
	if findBlockHit(resp, "p-new") == nil {
		t.Fatalf("restored doc not indexed: %+v", resp.Results)
	}
}

func findBlockHit(resp vault.SearchResponse, blockID string) *vault.SearchResult {
	for i := range resp.Results {
		if resp.Results[i].MatchType == "block" && resp.Results[i].BlockID == blockID {
			return &resp.Results[i]
		}
	}
	return nil
}

func findTitleHit(resp vault.SearchResponse, docID string) *vault.SearchResult {
	for i := range resp.Results {
		if resp.Results[i].MatchType == "title" && resp.Results[i].DocID == docID {
			return &resp.Results[i]
		}
	}
	return nil
}

func TestBacklinksOutlinksExtractionAndUpdates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := app.New()
	if _, err := a.CreateVault(ctx, filepath.Join(t.TempDir(), "vault-links")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer a.Close()

	target, err := a.CreateDocument(ctx, nil, "目标文档", sampleKDoc("目标块内容"))
	if err != nil {
		t.Fatalf("CreateDocument(target): %v", err)
	}
	// Give target a known block id.
	targetDoc := map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "b-block",
				"content": []any{
					map[string]any{"type": "text", "text": "目标块内容 链接目标"},
				},
			},
		},
	}
	if _, err := a.UpdateDocument(ctx, target.ID, targetDoc); err != nil {
		t.Fatalf("UpdateDocument(target): %v", err)
	}

	source, err := a.CreateDocument(ctx, nil, "源文档", linkedSourceDoc(target.ID, "b-block"))
	if err != nil {
		t.Fatalf("CreateDocument(source): %v", err)
	}

	links, err := a.GetDocumentLinks(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetDocumentLinks(source): %v", err)
	}
	if len(links.Outlinks) != 1 {
		t.Fatalf("outlinks = %+v, want 1", links.Outlinks)
	}
	out := links.Outlinks[0]
	if out.DocID != target.ID || out.Title != "目标文档" || out.BlockID != "b-block" ||
		out.SourceBlockID != "src-p1" || out.OccurrenceID != "occ_link_1" {
		t.Fatalf("outlink = %+v", out)
	}
	if !strings.Contains(out.Snippet, "目标块内容") {
		t.Fatalf("outlink snippet = %q, want target block text", out.Snippet)
	}

	backlinks, err := a.GetDocumentLinks(ctx, target.ID)
	if err != nil {
		t.Fatalf("GetDocumentLinks(target): %v", err)
	}
	if len(backlinks.Backlinks) != 1 {
		t.Fatalf("backlinks = %+v, want 1", backlinks.Backlinks)
	}
	back := backlinks.Backlinks[0]
	if back.DocID != source.ID || back.Title != "源文档" || back.BlockID != "src-p1" || back.SourceBlockID != "src-p1" {
		t.Fatalf("backlink = %+v", back)
	}
	if !strings.Contains(back.Snippet, "参见") {
		t.Fatalf("backlink snippet = %q", back.Snippet)
	}

	if title, err := a.ResolveDocumentTitle(ctx, target.ID); err != nil || title != "目标文档" {
		t.Fatalf("ResolveDocumentTitle = %q err=%v, want 目标文档", title, err)
	}

	// Renaming the target updates outlink titles dynamically.
	if _, err := a.RenameNode(ctx, target.ID, "改名目标"); err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	links, _ = a.GetDocumentLinks(ctx, source.ID)
	if len(links.Outlinks) != 1 || links.Outlinks[0].Title != "改名目标" {
		t.Fatalf("outlink title after rename = %+v", links.Outlinks)
	}

	// Deleting the source removes its backlink; restoring restores it.
	if _, err := a.DeleteNode(ctx, source.ID); err != nil {
		t.Fatalf("DeleteNode(source): %v", err)
	}
	backlinks, _ = a.GetDocumentLinks(ctx, target.ID)
	if len(backlinks.Backlinks) != 0 {
		t.Fatalf("backlinks after source delete = %+v, want none", backlinks.Backlinks)
	}
	if _, err := a.RestoreNode(ctx, source.ID, vault.RestoreStrategyRoot); err != nil {
		t.Fatalf("RestoreNode(source): %v", err)
	}
	backlinks, _ = a.GetDocumentLinks(ctx, target.ID)
	if len(backlinks.Backlinks) != 1 {
		t.Fatalf("backlinks after restore = %+v, want 1", backlinks.Backlinks)
	}

	// Editing the source body to drop the link clears both directions.
	if _, err := a.UpdateDocument(ctx, source.ID, sampleKDoc("不再有链接")); err != nil {
		t.Fatalf("UpdateDocument(source): %v", err)
	}
	backlinks, _ = a.GetDocumentLinks(ctx, target.ID)
	if len(backlinks.Backlinks) != 0 {
		t.Fatalf("backlinks after link removal = %+v", backlinks.Backlinks)
	}
	links, _ = a.GetDocumentLinks(ctx, source.ID)
	if len(links.Outlinks) != 0 {
		t.Fatalf("outlinks after link removal = %+v", links.Outlinks)
	}
}

func TestIndexRebuildDeterministicAndRecoversAfterDeletingIndexDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault-rebuild")
	if _, err := a.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}

	doc1, err := a.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "架构设计笔记",
		Tags:  []string{"architecture", "go"},
		Kdoc:  richSearchDoc(),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(doc1): %v", err)
	}
	doc2, err := a.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Gota Desktop Knowledge Base",
		Tags:  []string{"notes"},
		Kdoc:  englishSearchDoc(),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode(doc2): %v", err)
	}
	source, err := a.CreateDocument(ctx, nil, "源文档", linkedSourceDoc(doc1.ID, "h-arch"))
	if err != nil {
		t.Fatalf("CreateDocument(source): %v", err)
	}
	_ = doc2

	queries := []string{"中文词组", "arch", "中文 FTS5", "架构", ""}
	capture := func() ([]vault.SearchResponse, vault.DocumentLinks, vault.DocumentLinks) {
		t.Helper()
		responses := make([]vault.SearchResponse, len(queries))
		for i, q := range queries {
			resp, err := a.Search(ctx, vault.SearchRequest{Query: q, Limit: 50})
			if err != nil {
				t.Fatalf("Search(%q): %v", q, err)
			}
			responses[i] = resp
		}
		srcLinks, err := a.GetDocumentLinks(ctx, source.ID)
		if err != nil {
			t.Fatalf("GetDocumentLinks(source): %v", err)
		}
		tgtLinks, err := a.GetDocumentLinks(ctx, doc1.ID)
		if err != nil {
			t.Fatalf("GetDocumentLinks(target): %v", err)
		}
		return responses, srcLinks, tgtLinks
	}
	beforeResponses, beforeSrc, beforeTgt := capture()

	// On-demand rebuild is deterministic.
	if err := a.RebuildIndex(ctx); err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	if err := a.RebuildIndex(ctx); err != nil {
		t.Fatalf("RebuildIndex second time: %v", err)
	}
	afterResponses, afterSrc, afterTgt := capture()
	if !reflect.DeepEqual(beforeResponses, afterResponses) {
		t.Fatalf("search results changed after RebuildIndex:\nbefore=%+v\nafter=%+v", beforeResponses, afterResponses)
	}
	if !reflect.DeepEqual(beforeSrc, afterSrc) || !reflect.DeepEqual(beforeTgt, afterTgt) {
		t.Fatalf("links changed after RebuildIndex:\nbefore=%+v/%+v\nafter=%+v/%+v", beforeSrc, beforeTgt, afterSrc, afterTgt)
	}

	// Deleting the local index database and reopening deterministically recovers all rows.
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(filepath.Join(root, ".vault", "index.db"+suffix))
	}
	if _, err := os.Stat(filepath.Join(root, ".vault", "index.db")); !os.IsNotExist(err) {
		t.Fatalf("index.db still exists after removal: %v", err)
	}
	reopened, err := a.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault after deleting index.db: %v", err)
	}
	_ = reopened
	recoveredResponses, recoveredSrc, recoveredTgt := capture()
	if !reflect.DeepEqual(beforeResponses, recoveredResponses) {
		t.Fatalf("search results changed after index.db rebuild:\nbefore=%+v\nafter=%+v", beforeResponses, recoveredResponses)
	}
	if !reflect.DeepEqual(beforeSrc, recoveredSrc) || !reflect.DeepEqual(beforeTgt, recoveredTgt) {
		t.Fatalf("links changed after index.db rebuild")
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}
}

func writeNodeFile(path string, node map[string]any) error {
	raw, err := json.MarshalIndent(node, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func waitForExternalChange(t *testing.T, ch <-chan vault.ExternalChange, nodeID string, kind vault.ExternalChangeKind) vault.ExternalChange {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case change := <-ch:
			if change.NodeID == nodeID && change.Kind == kind {
				return change
			}
		case <-deadline:
			t.Fatalf("timed out waiting for external %s change for %s", kind, nodeID)
		}
	}
}

func TestExternalFileWatcherValidInvalidOwnWritesAndDelete(t *testing.T) {
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault-watch")
	v, err := a.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer a.Close()

	docA, err := a.CreateDocument(ctx, nil, "外部更新前", sampleKDoc("旧内容 uniqueoldt"))
	if err != nil {
		t.Fatalf("CreateDocument(A): %v", err)
	}
	docB, err := a.CreateDocument(ctx, nil, "待删除文档", sampleKDoc("待删除 unique删除词"))
	if err != nil {
		t.Fatalf("CreateDocument(B): %v", err)
	}

	changes := make(chan vault.ExternalChange, 32)
	warnings := make(chan vault.ExternalWarning, 32)
	w, err := a.StartWatcher(ctx,
		vault.WithWatcherDebounce(10*time.Millisecond),
		vault.WithWatcherOnChange(func(c vault.ExternalChange) { changes <- c }),
		vault.WithWatcherOnWarning(func(warning vault.ExternalWarning) { warnings <- warning }),
	)
	if err != nil {
		t.Fatalf("StartWatcher: %v", err)
	}
	defer w.Close()

	// Own writes must not echo back as external changes.
	if _, err := a.UpdateDocument(ctx, docA.ID, sampleKDoc("自身写入 uniqueselft")); err != nil {
		t.Fatalf("UpdateDocument(self): %v", err)
	}
	select {
	case c := <-changes:
		t.Fatalf("own write echoed as external change: %+v", c)
	case warn := <-warnings:
		t.Fatalf("own write produced warning: %+v", warn)
	case <-time.After(120 * time.Millisecond):
	}

	// External atomic replace with a valid node envelope recalculates hashes and rev.
	nodePathA := filepath.Join(root, "nodes", docA.ID+".json")
	rawA, err := os.ReadFile(nodePathA)
	if err != nil {
		t.Fatalf("read node A: %v", err)
	}
	var extNodeA map[string]any
	if err := json.Unmarshal(rawA, &extNodeA); err != nil {
		t.Fatalf("decode node A: %v", err)
	}
	oldRev := int64(extNodeA["rev"].(float64))
	extNodeA["title"] = "外部更新标题"
	extNodeA["content_hash"] = ""
	extRefA, err := v.StoreKDocPayload(ctx, map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "ext-p1",
				"content": []any{
					map[string]any{"type": "text", "text": "外部进程写入 中文检索词 matexternal"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("StoreKDocPayload ext A: %v", err)
	}
	extNodeA["payload"] = extRefA
	tmpPath := filepath.Join(root, "nodes", "external-swap.tmp")
	if err := writeNodeFile(tmpPath, extNodeA); err != nil {
		t.Fatalf("write external tmp: %v", err)
	}
	if err := os.Rename(tmpPath, nodePathA); err != nil {
		t.Fatalf("rename external tmp: %v", err)
	}
	change := waitForExternalChange(t, changes, docA.ID, vault.ExternalChangeUpdate)
	wantRev := oldRev + 1
	if change.Rev != wantRev || change.ContentHash == "" || !strings.HasPrefix(change.ContentHash, "sha256:") {
		t.Fatalf("external change = %+v, want rev %d with content hash", change, wantRev)
	}
	// On-disk envelope was normalized with recomputed hash + deterministic rev.
	rawAfter, _ := os.ReadFile(nodePathA)
	var diskNode vault.Node
	if err := json.Unmarshal(rawAfter, &diskNode); err != nil {
		t.Fatalf("decode normalized node: %v", err)
	}
	if diskNode.Rev != wantRev || diskNode.Title != "外部更新标题" {
		t.Fatalf("normalized node = rev=%d title=%q, want rev=%d", diskNode.Rev, diskNode.Title, wantRev)
	}
	wantHash := vault.ObjectContentHash(extRefA.ObjectID)
	if diskNode.ContentHash != wantHash {
		t.Fatalf("normalized content_hash = %q, want %q", diskNode.ContentHash, wantHash)
	}
	rec, found, err := v.SyncState().Get(ctx, docA.ID)
	if err != nil || !found {
		t.Fatalf("sync state after external update found=%v err=%v", found, err)
	}
	wantFileSHA, err := vault.FileSHA256(&diskNode)
	if err != nil {
		t.Fatalf("FileSHA256: %v", err)
	}
	if rec.FileSHA256 != wantFileSHA || rec.ContentHash != wantHash || rec.Rev != wantRev || !rec.LocalDirty {
		t.Fatalf("sync state = %+v, want file=%s content=%s rev=%d dirty", rec, wantFileSHA, wantHash, wantRev)
	}
	resp, _ := a.Search(ctx, vault.SearchRequest{Query: "matexternal"})
	if findBlockHit(resp, "ext-p1") == nil {
		t.Fatalf("external content not indexed: %+v", resp.Results)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "uniqueoldt"})
	if len(resp.Results) != 0 {
		t.Fatalf("old external content still indexed: %+v", resp.Results)
	}

	// Respect a higher incoming rev.
	nodePathB := filepath.Join(root, "nodes", docB.ID+".json")
	rawB, _ := os.ReadFile(nodePathB)
	var extNodeB map[string]any
	_ = json.Unmarshal(rawB, &extNodeB)
	extNodeB["rev"] = float64(9)
	extRefB, err := v.StoreKDocPayload(ctx, sampleKDoc("高版本外部写入 highrevterm"))
	if err != nil {
		t.Fatalf("StoreKDocPayload ext B: %v", err)
	}
	extNodeB["payload"] = extRefB
	if err := writeNodeFile(nodePathB, extNodeB); err != nil {
		t.Fatalf("write node B: %v", err)
	}
	changeB := waitForExternalChange(t, changes, docB.ID, vault.ExternalChangeUpdate)
	if changeB.Rev != 9 {
		t.Fatalf("external higher rev = %d, want 9", changeB.Rev)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "highrevterm"})
	if findBlockHit(resp, "p1") == nil {
		t.Fatalf("higher-rev external content not indexed: %+v", resp.Results)
	}

	// New valid external file appears in the index.
	extRefNew, err := v.StoreKDocPayload(ctx, sampleKDoc("外部新文档 newfileterm"))
	if err != nil {
		t.Fatalf("StoreKDocPayload ext new: %v", err)
	}
	newNode := map[string]any{
		"id":           "extnewdoc",
		"kind":         "document",
		"doc_type":     "kdoc",
		"title":        "外部新增文档",
		"parent_id":    nil,
		"sort_order":   float64(1000),
		"tags":         []any{"external"},
		"rev":          float64(0),
		"created_at":   time.Now().UTC(),
		"updated_at":   time.Now().UTC(),
		"deleted_at":   nil,
		"content_hash": "",
		"payload":      extRefNew,
	}
	if err := writeNodeFile(filepath.Join(root, "nodes", "extnewdoc.json"), newNode); err != nil {
		t.Fatalf("write new external node: %v", err)
	}
	changeNew := waitForExternalChange(t, changes, "extnewdoc", vault.ExternalChangeUpdate)
	if changeNew.Rev != 1 {
		t.Fatalf("new external node rev = %d, want 1", changeNew.Rev)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "newfileterm"})
	if len(resp.Results) == 0 || resp.Results[0].DocID != "extnewdoc" {
		t.Fatalf("new external file not indexed: %+v", resp.Results)
	}

	// Invalid JSON and invalid payload files are ignored safely with warnings.
	if err := os.WriteFile(filepath.Join(root, "nodes", "badjson.json"), []byte(`{"id":`), 0o644); err != nil {
		t.Fatalf("write bad JSON: %v", err)
	}
	badSchema := map[string]any{
		"id":           "badschema",
		"kind":         "document",
		"doc_type":     "kdoc",
		"title":        "Bad Schema",
		"parent_id":    nil,
		"sort_order":   float64(1000),
		"tags":         []any{},
		"rev":          float64(1),
		"created_at":   time.Now().UTC(),
		"updated_at":   time.Now().UTC(),
		"deleted_at":   nil,
		"content_hash": "",
	}
	if err := writeNodeFile(filepath.Join(root, "nodes", "badschema.json"), badSchema); err != nil {
		t.Fatalf("write bad schema: %v", err)
	}
	gotWarnings := map[string]bool{}
	warnDeadline := time.After(3 * time.Second)
	for len(gotWarnings) < 2 {
		select {
		case warning := <-warnings:
			gotWarnings[warning.NodeID] = true
		case <-warnDeadline:
			t.Fatalf("timed out waiting for invalid file warnings, got %v", gotWarnings)
		}
	}
	if !gotWarnings["badjson"] || !gotWarnings["badschema"] {
		t.Fatalf("warnings = %v, want badjson and badschema", gotWarnings)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "matexternal"})
	if findBlockHit(resp, "ext-p1") == nil {
		t.Fatalf("valid index lost after invalid external files: %+v", resp.Results)
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "bad"})
	if len(resp.Results) != 0 {
		t.Fatalf("invalid file indexed: %+v", resp.Results)
	}

	// External delete removes rows from the index.
	if err := os.Remove(nodePathB); err != nil {
		t.Fatalf("remove node B: %v", err)
	}
	waitForExternalChange(t, changes, docB.ID, vault.ExternalChangeDelete)
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "highrevterm"})
	if len(resp.Results) != 0 {
		t.Fatalf("deleted external doc still indexed: %+v", resp.Results)
	}

	// Own write after external activity increments rev exactly once and is not echoed.
	before, err := a.GetNode(ctx, docA.ID)
	if err != nil {
		t.Fatalf("GetNode(A): %v", err)
	}
	afterOwn, err := a.UpdateDocument(ctx, docA.ID, sampleKDoc("自己的更新 uniqueown2"))
	if err != nil {
		t.Fatalf("UpdateDocument(own): %v", err)
	}
	if afterOwn.Rev != before.Rev+1 {
		t.Fatalf("own update rev = %d, want %d", afterOwn.Rev, before.Rev+1)
	}
	select {
	case c := <-changes:
		t.Fatalf("own update echoed as external change: %+v", c)
	case <-time.After(150 * time.Millisecond):
	}
	resp, _ = a.Search(ctx, vault.SearchRequest{Query: "uniqueown2"})
	if len(resp.Results) == 0 {
		t.Fatalf("own update not indexed: %+v", resp.Results)
	}

	// Own create, soft-delete and physical purge writes/deletes must not echo.
	docC, err := a.CreateDocument(ctx, nil, "Own Delete", sampleKDoc("own delete uniqueown3"))
	if err != nil {
		t.Fatalf("CreateDocument(C): %v", err)
	}
	if _, err := a.DeleteNode(ctx, docC.ID); err != nil {
		t.Fatalf("DeleteNode(C): %v", err)
	}
	if _, err := a.EmptyTrash(ctx); err != nil {
		t.Fatalf("EmptyTrash(C): %v", err)
	}
	select {
	case c := <-changes:
		t.Fatalf("own write/delete echoed as external change: %+v", c)
	case warn := <-warnings:
		t.Fatalf("own write/delete produced warning: %+v", warn)
	case <-time.After(150 * time.Millisecond):
	}

	// Clean shutdown: no callback after Close and no error.
	if err := w.Close(); err != nil {
		t.Fatalf("Watcher.Close: %v", err)
	}
	rawA, _ = os.ReadFile(nodePathA)
	var postClose map[string]any
	_ = json.Unmarshal(rawA, &postClose)
	postClose["kdoc"] = sampleKDoc("关闭后写入 afterclose")
	if err := writeNodeFile(nodePathA, postClose); err != nil {
		t.Fatalf("write after close: %v", err)
	}
	select {
	case c := <-changes:
		t.Fatalf("watcher emitted change after Close: %+v", c)
	case <-time.After(120 * time.Millisecond):
	}
}
