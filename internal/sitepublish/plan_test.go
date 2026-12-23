package sitepublish

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

func strPtr(s string) *string { return &s }

func makeNode(id string, kind vault.NodeKind, docType vault.DocType, title string, parentID *string, sortOrder int64, createdSec int64, tags ...string) vault.Node {
	ts := time.Date(2026, 1, 1, 0, 0, int(createdSec), 0, time.UTC)
	return vault.Node{
		ID:        id,
		Kind:      kind,
		DocType:   docType,
		Title:     title,
		ParentID:  parentID,
		SortOrder: sortOrder,
		Tags:      tags,
		CreatedAt: ts,
		UpdatedAt: ts,
	}
}

func makeDeletedNode(id string, kind vault.NodeKind, title string, parentID *string) vault.Node {
	n := makeNode(id, kind, vault.DocTypeKDoc, title, parentID, 0, 1)
	del := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	n.DeletedAt = &del
	return n
}

func nodeIDs(nodes []SiteNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.ID)
	}
	return out
}

func TestPlanSiteExcludesTrashAndCascadesExcludeTagsCaseInsensitively(t *testing.T) {
	nodes := []vault.Node{
		makeNode("doc_pub", vault.NodeKindDocument, vault.DocTypeKDoc, "Public", nil, 1, 1, "Guide"),
		makeDeletedNode("doc_trash", vault.NodeKindDocument, "Trashed", nil),
		makeNode("folder_trash", vault.NodeKindFolder, "", "Trashed Folder", nil, 2, 2),
		makeNode("doc_under_trash", vault.NodeKindDocument, vault.DocTypeKDoc, "Under Trash", strPtr("folder_trash"), 1, 3),
		makeNode("folder_priv", vault.NodeKindFolder, "", "Private Area", nil, 3, 4, "PRIVATE"),
		makeNode("doc_under_priv", vault.NodeKindDocument, vault.DocTypeKDoc, "Secret Note", strPtr("folder_priv"), 1, 5, "public"),
		makeNode("paf_draft", vault.NodeKindDocument, vault.DocTypeMarkdown, "Draft Hub", nil, 4, 6, "DrAfT"),
		makeNode("doc_under_draft", vault.NodeKindDocument, vault.DocTypeKDoc, "Child Of Draft", strPtr("paf_draft"), 1, 7),
	}
	// Fix folder_trash to be deleted.
	del := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	nodes[2].DeletedAt = &del

	cfg := DefaultPublishConfig()
	plan, err := PlanSite(nodes, cfg)
	if err != nil {
		t.Fatalf("PlanSite failed: %v", err)
	}

	gotTree := nodeIDs(plan.Tree)
	wantTree := []string{"doc_pub"}
	if !reflect.DeepEqual(gotTree, wantTree) {
		t.Fatalf("tree IDs = %v, want %v", gotTree, wantTree)
	}
	for _, excluded := range []string{"doc_trash", "folder_trash", "doc_under_trash", "folder_priv", "doc_under_priv", "paf_draft", "doc_under_draft"} {
		if _, ok := plan.PublishedMap[excluded]; ok {
			t.Fatalf("excluded node %q leaked into PublishedMap", excluded)
		}
	}
	if plan.Stats.DocCount != 1 || plan.Stats.FolderCount != 0 {
		t.Fatalf("stats = %+v, want 1 doc, 0 folders", plan.Stats)
	}
	if len(plan.Tags) != 1 || plan.Tags[0].Tag != "guide" || plan.Tags[0].Display != "Guide" || plan.Tags[0].Count != 1 {
		t.Fatalf("unexpected tags summary: %+v", plan.Tags)
	}
}

func TestPlanSiteSortsSiblingsBySortOrderCreatedAtID(t *testing.T) {
	nodes := []vault.Node{
		makeNode("c", vault.NodeKindDocument, vault.DocTypeKDoc, "C", nil, 10, 5),
		makeNode("b", vault.NodeKindDocument, vault.DocTypeKDoc, "B", nil, 10, 5),
		makeNode("a", vault.NodeKindDocument, vault.DocTypeKDoc, "A", nil, 10, 2),
		makeNode("first", vault.NodeKindDocument, vault.DocTypeKDoc, "First", nil, 1, 99),
	}

	plan, err := PlanSite(nodes, DefaultPublishConfig())
	if err != nil {
		t.Fatalf("PlanSite failed: %v", err)
	}
	want := []string{"first", "a", "b", "c"}
	got := nodeIDs(plan.Tree)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted tree = %v, want %v", got, want)
	}
}

func TestPlanSiteRootFolderUnwrapsDirectChildren(t *testing.T) {
	nodes := []vault.Node{
		makeNode("outside", vault.NodeKindDocument, vault.DocTypeKDoc, "Outside", nil, 0, 1),
		makeNode("root_folder", vault.NodeKindFolder, "", "Docs", nil, 1, 2),
		makeNode("child_b", vault.NodeKindDocument, vault.DocTypeMarkdown, "Child B", strPtr("root_folder"), 2, 3),
		makeNode("child_a", vault.NodeKindDocument, vault.DocTypeKDoc, "Child A", strPtr("root_folder"), 1, 4),
		makeNode("child_hidden", vault.NodeKindDocument, vault.DocTypeKDoc, "Hidden", strPtr("root_folder"), 0, 5, "draft"),
	}

	cfg := DefaultPublishConfig()
	cfg.RootNodeID = "root_folder"
	plan, err := PlanSite(nodes, cfg)
	if err != nil {
		t.Fatalf("PlanSite failed: %v", err)
	}

	if plan.RootIsPageAsFolder {
		t.Fatalf("RootIsPageAsFolder = true, want false")
	}
	if _, ok := plan.PublishedMap["root_folder"]; ok {
		t.Fatalf("pure folder root should be unwrapped and excluded from PublishedMap")
	}
	if _, ok := plan.PublishedMap["outside"]; ok {
		t.Fatalf("node outside root subtree leaked into PublishedMap")
	}
	if got, want := nodeIDs(plan.Tree), []string{"child_a", "child_b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unwrapped tree = %v, want %v", got, want)
	}
	if plan.HomeNodeID != "child_a" || plan.HomeIsOverview {
		t.Fatalf("home = (%q, overview=%v), want (\"child_a\", false)", plan.HomeNodeID, plan.HomeIsOverview)
	}
	// Breadcrumbs should not include the unwrapped folder shell.
	if bc := plan.Breadcrumbs["child_a"]; len(bc) != 1 || bc[0].ID != "child_a" {
		t.Fatalf("breadcrumbs[child_a] = %+v, want only self", bc)
	}
}

func TestPlanSiteRootPageAsFolderStaysTopLevelAndDefaultHome(t *testing.T) {
	nodes := []vault.Node{
		makeNode("paf", vault.NodeKindDocument, vault.DocTypeKDoc, "Handbook", nil, 1, 1),
		makeNode("sub1", vault.NodeKindDocument, vault.DocTypeKDoc, "Chapter 1", strPtr("paf"), 1, 2),
		makeNode("sub2", vault.NodeKindDocument, vault.DocTypeKDoc, "Chapter 2", strPtr("paf"), 2, 3),
	}

	cfg := DefaultPublishConfig()
	cfg.RootNodeID = "paf"
	plan, err := PlanSite(nodes, cfg)
	if err != nil {
		t.Fatalf("PlanSite failed: %v", err)
	}
	if !plan.RootIsPageAsFolder {
		t.Fatalf("RootIsPageAsFolder = false, want true")
	}
	if len(plan.Tree) != 1 || plan.Tree[0].ID != "paf" || !plan.Tree[0].IsPageAsFolder {
		t.Fatalf("tree = %+v, want single page-as-folder root paf", plan.Tree)
	}
	if got, want := nodeIDs(plan.Tree[0].Children), []string{"sub1", "sub2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("children = %v, want %v", got, want)
	}
	if plan.HomeNodeID != "paf" || plan.HomeIsOverview {
		t.Fatalf("home = (%q, overview=%v), want (\"paf\", false)", plan.HomeNodeID, plan.HomeIsOverview)
	}
}

func TestPlanSiteHomeResolutionPriorities(t *testing.T) {
	t.Run("priority 1 explicit home_node_id overrides page-as-folder root", func(t *testing.T) {
		nodes := []vault.Node{
			makeNode("paf", vault.NodeKindDocument, vault.DocTypeKDoc, "Root", nil, 1, 1),
			makeNode("custom_home", vault.NodeKindDocument, vault.DocTypeMarkdown, "Welcome", strPtr("paf"), 1, 2),
		}
		cfg := DefaultPublishConfig()
		cfg.RootNodeID = "paf"
		cfg.HomeNodeID = "custom_home"
		plan, err := PlanSite(nodes, cfg)
		if err != nil {
			t.Fatalf("PlanSite failed: %v", err)
		}
		if plan.HomeNodeID != "custom_home" || plan.HomeIsOverview {
			t.Fatalf("home = (%q, overview=%v), want (\"custom_home\", false)", plan.HomeNodeID, plan.HomeIsOverview)
		}
	})

	t.Run("explicit home_node_id pointing to folder or excluded node falls back with warning", func(t *testing.T) {
		nodes := []vault.Node{
			makeNode("f1", vault.NodeKindFolder, "", "Folder", nil, 1, 1),
			makeNode("d_priv", vault.NodeKindDocument, vault.DocTypeKDoc, "Secret", nil, 2, 2, "private"),
			makeNode("d_ok", vault.NodeKindDocument, vault.DocTypeKDoc, "OK", nil, 3, 3),
		}
		for _, badHome := range []string{"f1", "d_priv", "nonexistent"} {
			cfg := DefaultPublishConfig()
			cfg.HomeNodeID = badHome
			plan, err := PlanSite(nodes, cfg)
			if err != nil {
				t.Fatalf("PlanSite(%s) failed: %v", badHome, err)
			}
			if plan.HomeNodeID != "d_ok" || plan.HomeIsOverview {
				t.Fatalf("home for %q = (%q, overview=%v), want (\"d_ok\", false)", badHome, plan.HomeNodeID, plan.HomeIsOverview)
			}
			if len(plan.Warnings) == 0 {
				t.Fatalf("expected fallback warning when home_node_id=%q is unavailable", badHome)
			}
		}
	})

	t.Run("priority 4 top-level folders only yields overview page", func(t *testing.T) {
		nodes := []vault.Node{
			makeNode("f1", vault.NodeKindFolder, "", "Section A", nil, 1, 1),
			makeNode("nested_doc", vault.NodeKindDocument, vault.DocTypeKDoc, "Nested", strPtr("f1"), 1, 2),
		}
		plan, err := PlanSite(nodes, DefaultPublishConfig())
		if err != nil {
			t.Fatalf("PlanSite failed: %v", err)
		}
		if !plan.HomeIsOverview || plan.HomeNodeID != "" {
			t.Fatalf("home = (%q, overview=%v), want (\"\", true)", plan.HomeNodeID, plan.HomeIsOverview)
		}
	})

	t.Run("empty vault or all filtered out produces valid overview plan", func(t *testing.T) {
		emptyPlan, err := PlanSite(nil, DefaultPublishConfig())
		if err != nil {
			t.Fatalf("PlanSite(nil) failed: %v", err)
		}
		if !emptyPlan.HomeIsOverview || len(emptyPlan.Tree) != 0 || emptyPlan.Stats.DocCount != 0 {
			t.Fatalf("unexpected empty plan: %+v", emptyPlan)
		}

		filtered := []vault.Node{
			makeNode("only_draft", vault.NodeKindDocument, vault.DocTypeKDoc, "Draft", nil, 1, 1, "draft"),
		}
		filteredPlan, err := PlanSite(filtered, DefaultPublishConfig())
		if err != nil {
			t.Fatalf("PlanSite(filtered) failed: %v", err)
		}
		if !filteredPlan.HomeIsOverview || len(filteredPlan.Tree) != 0 || filteredPlan.Stats.DocCount != 0 {
			t.Fatalf("unexpected filtered plan: %+v", filteredPlan)
		}
	})
}

func TestPlanSiteRootNodeMissingOrExcludedReturnsError(t *testing.T) {
	nodes := []vault.Node{
		makeNode("priv_folder", vault.NodeKindFolder, "", "Private", nil, 1, 1, "private"),
		makeNode("child_inside_priv", vault.NodeKindDocument, vault.DocTypeKDoc, "Child", strPtr("priv_folder"), 1, 2),
		makeDeletedNode("deleted_root", vault.NodeKindFolder, "Deleted", nil),
	}

	cfgMissing := DefaultPublishConfig()
	cfgMissing.RootNodeID = "missing"
	if _, err := PlanSite(nodes, cfgMissing); !errors.Is(err, ErrRootNodeNotFound) {
		t.Fatalf("missing root err = %v, want ErrRootNodeNotFound", err)
	}

	cfgDeleted := DefaultPublishConfig()
	cfgDeleted.RootNodeID = "deleted_root"
	if _, err := PlanSite(nodes, cfgDeleted); !errors.Is(err, ErrRootNodeNotFound) {
		t.Fatalf("deleted root err = %v, want ErrRootNodeNotFound", err)
	}

	cfgExcluded := DefaultPublishConfig()
	cfgExcluded.RootNodeID = "child_inside_priv"
	if _, err := PlanSite(nodes, cfgExcluded); !errors.Is(err, ErrRootNodeExcluded) {
		t.Fatalf("excluded ancestor root err = %v, want ErrRootNodeExcluded", err)
	}
}

func TestPlanSiteCountsPDFDocuments(t *testing.T) {
	nodes := []vault.Node{
		{
			ID:        "pdf_1",
			Kind:      vault.NodeKindDocument,
			DocType:   vault.DocTypeFile,
			Title:     "Paper",
			CreatedAt: time.Unix(10, 0).UTC(),
			UpdatedAt: time.Unix(10, 0).UTC(),
			Payload: &vault.ObjectRef{
				ObjectID: "abc",
				Filename: "paper.pdf",
				MimeType: "application/pdf",
			},
		},
		makeNode("md_1", vault.NodeKindDocument, vault.DocTypeMarkdown, "Notes", nil, 1, 2),
	}
	plan, err := PlanSite(nodes, DefaultPublishConfig())
	if err != nil {
		t.Fatalf("PlanSite failed: %v", err)
	}
	if plan.Stats.PDFCount != 1 || !plan.Stats.HasPDF {
		t.Fatalf("stats = %+v, want PDFCount=1 HasPDF=true", plan.Stats)
	}
}
