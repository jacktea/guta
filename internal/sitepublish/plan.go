package sitepublish

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jacktea/gota/internal/vault"
)

var (
	// ErrRootNodeNotFound is returned when cfg.RootNodeID does not match any live node.
	ErrRootNodeNotFound = errors.New("sitepublish: root node not found or deleted")
	// ErrRootNodeExcluded is returned when cfg.RootNodeID (or one of its ancestors) is excluded by exclude_tags.
	ErrRootNodeExcluded = errors.New("sitepublish: root node is excluded by exclude_tags")
)

// SitePlan captures the filtered, sorted publish set, navigation tree,
// breadcrumbs, tag index, and resolved home page before content export.
type SitePlan struct {
	RootNodeID         string
	RootIsPageAsFolder bool
	HomeNodeID         string
	HomeIsOverview     bool
	Tree               []SiteNode
	PublishedNodes     []vault.Node
	PublishedMap       map[string]vault.Node
	PublishedDocs      []vault.Node
	ChildrenByParent   map[string][]vault.Node
	Breadcrumbs        map[string][]BreadcrumbItem
	Tags               []SiteTag
	Stats              SiteStats
	Warnings           []PublishWarning
}

// PlanSite filters nodes against trash and exclude_tags rules, applies
// root_node_id subtree cropping (unwrapping pure folder roots while keeping
// page-as-folder roots), sorts siblings by (sort_order, created_at, id),
// aggregates tags and stats, and resolves the home page priority chain.
func PlanSite(nodes []vault.Node, cfg PublishConfig) (*SitePlan, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	excludedTags := make(map[string]struct{}, len(cfg.ExcludeTags))
	for _, t := range cfg.ExcludeTags {
		excludedTags[t] = struct{}{}
	}

	liveByID := make(map[string]vault.Node, len(nodes))
	for _, n := range nodes {
		if n.DeletedAt != nil {
			continue
		}
		liveByID[n.ID] = n
	}

	// Build raw adjacency list only among live nodes; children of deleted or missing
	// parents are unreachable from roots and therefore never exposed.
	rawChildren := make(map[string][]vault.Node, len(liveByID))
	var topRaw []vault.Node
	for _, n := range liveByID {
		if n.ParentID == nil || strings.TrimSpace(*n.ParentID) == "" {
			topRaw = append(topRaw, n)
			continue
		}
		pid := *n.ParentID
		if _, parentAlive := liveByID[pid]; !parentAlive {
			continue
		}
		rawChildren[pid] = append(rawChildren[pid], n)
	}
	sortVaultNodes(topRaw)
	for pid := range rawChildren {
		sortVaultNodes(rawChildren[pid])
	}

	plan := &SitePlan{
		RootNodeID:       cfg.RootNodeID,
		Tree:             []SiteNode{},
		PublishedNodes:   []vault.Node{},
		PublishedMap:     make(map[string]vault.Node),
		PublishedDocs:    []vault.Node{},
		ChildrenByParent: make(map[string][]vault.Node),
		Breadcrumbs:      make(map[string][]BreadcrumbItem),
		Tags:             []SiteTag{},
	}

	visited := make(map[string]bool)
	var build func(n vault.Node, trail []BreadcrumbItem) SiteNode
	build = func(n vault.Node, trail []BreadcrumbItem) SiteNode {
		visited[n.ID] = true
		plan.PublishedNodes = append(plan.PublishedNodes, n)
		plan.PublishedMap[n.ID] = n
		if n.Kind == vault.NodeKindDocument {
			plan.PublishedDocs = append(plan.PublishedDocs, n)
			plan.Stats.DocCount++
			if vault.IsPDFNode(&n) {
				plan.Stats.PDFCount++
			}
		} else {
			plan.Stats.FolderCount++
		}

		crumb := make([]BreadcrumbItem, len(trail)+1)
		copy(crumb, trail)
		crumb[len(trail)] = BreadcrumbItem{
			ID:    n.ID,
			Kind:  string(n.Kind),
			Title: n.Title,
		}
		plan.Breadcrumbs[n.ID] = crumb

		childrenRaw := rawChildren[n.ID]
		var children []SiteNode
		var pubChildren []vault.Node
		for _, ch := range childrenRaw {
			if visited[ch.ID] || hasExcludedTag(ch, excludedTags) {
				continue
			}
			pubChildren = append(pubChildren, ch)
			children = append(children, build(ch, crumb))
		}
		if len(pubChildren) > 0 {
			plan.ChildrenByParent[n.ID] = pubChildren
		}

		parentID := ""
		if n.ParentID != nil {
			parentID = *n.ParentID
		}
		isFolder := n.Kind == vault.NodeKindFolder
		isDoc := n.Kind == vault.NodeKindDocument
		return SiteNode{
			ID:             n.ID,
			Kind:           string(n.Kind),
			DocType:        string(n.DocType),
			Title:          n.Title,
			ParentID:       parentID,
			SortOrder:      n.SortOrder,
			Tags:           append([]string(nil), n.Tags...),
			CreatedAt:      n.CreatedAt,
			UpdatedAt:      n.UpdatedAt,
			HasContent:     isDoc,
			IsFolder:       isFolder,
			IsPageAsFolder: isDoc && len(children) > 0,
			Children:       children,
		}
	}

	if cfg.RootNodeID != "" {
		root, ok := liveByID[cfg.RootNodeID]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrRootNodeNotFound, cfg.RootNodeID)
		}
		if isExcludedWithAncestors(root, liveByID, excludedTags) {
			return nil, fmt.Errorf("%w: %s", ErrRootNodeExcluded, cfg.RootNodeID)
		}
		if root.Kind == vault.NodeKindFolder {
			// Pure folder root: unwrap shell and lift direct published children to top level.
			plan.RootIsPageAsFolder = false
			for _, ch := range rawChildren[root.ID] {
				if visited[ch.ID] || hasExcludedTag(ch, excludedTags) {
					continue
				}
				plan.Tree = append(plan.Tree, build(ch, nil))
			}
		} else {
			// Page-as-folder (or standalone doc) root: retain node as single top-level item.
			plan.RootIsPageAsFolder = true
			plan.Tree = append(plan.Tree, build(root, nil))
		}
	} else {
		for _, n := range topRaw {
			if visited[n.ID] || hasExcludedTag(n, excludedTags) {
				continue
			}
			plan.Tree = append(plan.Tree, build(n, nil))
		}
	}

	plan.Stats.HasPDF = plan.Stats.PDFCount > 0
	plan.Tags = aggregateTags(plan.PublishedNodes)
	plan.Stats.TagCount = len(plan.Tags)

	resolveHome(plan, cfg)
	return plan, nil
}

func resolveHome(plan *SitePlan, cfg PublishConfig) {
	// Priority 1: explicit home_node_id must exist in published set and be a document.
	if cfg.HomeNodeID != "" {
		if n, ok := plan.PublishedMap[cfg.HomeNodeID]; ok && n.Kind == vault.NodeKindDocument {
			plan.HomeNodeID = n.ID
			plan.HomeIsOverview = false
			return
		}
		plan.Warnings = append(plan.Warnings, PublishWarning{
			Kind:    "home_fallback",
			Message: "configured home_node_id is unavailable in the published site; falling back to default home resolution",
		})
	}

	// Priority 2: page-as-folder root node itself.
	if plan.RootIsPageAsFolder && plan.RootNodeID != "" {
		if n, ok := plan.PublishedMap[plan.RootNodeID]; ok && n.Kind == vault.NodeKindDocument {
			plan.HomeNodeID = n.ID
			plan.HomeIsOverview = false
			return
		}
	}

	// Priority 3: first publishable document at the top level of the navigation tree.
	for _, item := range plan.Tree {
		if item.Kind == string(vault.NodeKindDocument) {
			plan.HomeNodeID = item.ID
			plan.HomeIsOverview = false
			return
		}
	}

	// Priority 4: overview page.
	plan.HomeNodeID = ""
	plan.HomeIsOverview = true
}

func hasExcludedTag(n vault.Node, excluded map[string]struct{}) bool {
	if len(excluded) == 0 || len(n.Tags) == 0 {
		return false
	}
	for _, t := range n.Tags {
		norm := strings.ToLower(strings.TrimSpace(t))
		if norm == "" {
			continue
		}
		if _, hit := excluded[norm]; hit {
			return true
		}
	}
	return false
}

func isExcludedWithAncestors(n vault.Node, liveByID map[string]vault.Node, excluded map[string]struct{}) bool {
	seen := make(map[string]bool)
	cur := n
	for {
		if seen[cur.ID] {
			return false
		}
		seen[cur.ID] = true
		if hasExcludedTag(cur, excluded) {
			return true
		}
		if cur.ParentID == nil || strings.TrimSpace(*cur.ParentID) == "" {
			return false
		}
		parent, ok := liveByID[*cur.ParentID]
		if !ok {
			// Parent missing or deleted means this node is unreachable from live roots.
			return true
		}
		cur = parent
	}
}

func aggregateTags(nodes []vault.Node) []SiteTag {
	type acc struct {
		display string
		nodeIDs []string
		seen    map[string]struct{}
	}
	byKey := make(map[string]*acc)
	for _, n := range nodes {
		for _, raw := range n.Tags {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			a, ok := byKey[key]
			if !ok {
				a = &acc{
					display: trimmed,
					seen:    make(map[string]struct{}),
				}
				byKey[key] = a
			}
			if _, dup := a.seen[n.ID]; dup {
				continue
			}
			a.seen[n.ID] = struct{}{}
			a.nodeIDs = append(a.nodeIDs, n.ID)
		}
	}

	out := make([]SiteTag, 0, len(byKey))
	for key, a := range byKey {
		slices.Sort(a.nodeIDs)
		out = append(out, SiteTag{
			Tag:     key,
			Display: a.display,
			Count:   len(a.nodeIDs),
			NodeIDs: a.nodeIDs,
		})
	}
	slices.SortFunc(out, func(a, b SiteTag) int {
		if a.Count != b.Count {
			if a.Count > b.Count {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Tag, b.Tag)
	})
	return out
}

func sortVaultNodes(nodes []vault.Node) {
	slices.SortFunc(nodes, func(a, b vault.Node) int {
		if a.SortOrder != b.SortOrder {
			if a.SortOrder < b.SortOrder {
				return -1
			}
			return 1
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			if a.CreatedAt.Before(b.CreatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
}
