package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

// DefaultWatcherDebounce coalesces rapid fsnotify events from external writers.
const DefaultWatcherDebounce = 80 * time.Millisecond

// EditorBlockScroller is an optional editor runtime capability used to
// scroll/highlight a block after opening a search hit or document link.
type EditorBlockScroller interface {
	ScrollToBlock(ctx context.Context, blockID string, highlightMs int) (bool, error)
}

// EditorDocumentRefresher is an optional editor runtime capability used for
// clean-editor hot refresh after an external disk update.
type EditorDocumentRefresher interface {
	RefreshDocument(ctx context.Context, doc ActiveNodePayload) error
}

// EditorAnchorScroller is an optional plugin runtime capability used to jump
// to generic anchors (page_N, slide_N, sec_N, block ids) after search/startup.
type EditorAnchorScroller interface {
	ScrollToAnchor(ctx context.Context, anchor string, highlightMs int) (bool, error)
}

// SetWatcherDebounce overrides the vault watcher coalescing delay (for tests).
func (st *ShellState) SetWatcherDebounce(d time.Duration) {
	if st == nil || d <= 0 {
		return
	}
	st.tabMu.Lock()
	st.watcherDebounce = d
	st.tabMu.Unlock()
}

func (st *ShellState) watcherDelay() time.Duration {
	st.tabMu.Lock()
	defer st.tabMu.Unlock()
	if st.watcherDebounce <= 0 {
		return DefaultWatcherDebounce
	}
	return st.watcherDebounce
}

func (st *ShellState) startVaultWatcher(v *vault.Vault) {
	if st == nil || v == nil {
		return
	}
	st.stopVaultWatcher()
	w, err := v.StartWatcher(context.Background(),
		vault.WithWatcherDebounce(st.watcherDelay()),
		vault.WithWatcherOnChange(func(change vault.ExternalChange) {
			st.handleVaultExternalChange(change)
		}),
		vault.WithWatcherOnWarning(func(warning vault.ExternalWarning) {
			st.watcherMu.Lock()
			st.watcherWarnings = append(st.watcherWarnings, warning)
			st.watcherMu.Unlock()
			st.setStatus("Warning: external file ignored: " + warning.Message)
		}),
	)
	if err != nil {
		st.setStatusError(err)
		return
	}
	st.watcherMu.Lock()
	st.watcher = w
	st.watcherMu.Unlock()
}

func (st *ShellState) stopVaultWatcher() {
	if st == nil {
		return
	}
	st.watcherMu.Lock()
	w := st.watcher
	st.watcher = nil
	st.watcherMu.Unlock()
	if w != nil {
		_ = w.Close()
	}
}

// StopWatcher stops any running nodes/ watcher without closing the vault.
func (st *ShellState) StopWatcher() {
	st.stopVaultWatcher()
}

// WatcherWarnings returns ignored external file warnings observed so far.
func (st *ShellState) WatcherWarnings() []vault.ExternalWarning {
	st.watcherMu.Lock()
	defer st.watcherMu.Unlock()
	out := make([]vault.ExternalWarning, len(st.watcherWarnings))
	copy(out, st.watcherWarnings)
	return out
}

func (st *ShellState) handleVaultExternalChange(change vault.ExternalChange) {
	if st == nil || st.app == nil {
		return
	}
	// Keep the native tree/trash in sync with the disk change.
	_ = st.refresh(context.Background(), "", "")

	switch change.Kind {
	case vault.ExternalChangeDelete:
		st.setStatus("External delete: " + change.NodeID)
		return
	case vault.ExternalChangeUpdate:
		if change.Node == nil {
			return
		}
		node := change.Node
		if node.IsDeleted() {
			st.setStatus("External change: " + node.Title + " moved to trash")
			return
		}
		if node.Kind != vault.NodeKindDocument {
			return
		}
		st.handleExternalNodeUpdate(context.Background(), node)
	}
}

func (st *ShellState) handleExternalNodeUpdate(ctx context.Context, node *vault.Node) {
	st.tabMu.Lock()
	tab := st.findTabCopyByDocLocked(node.ID)
	activeID := st.activeTabID
	st.tabMu.Unlock()
	if tab == nil {
		return
	}
	if tab.ID != activeID {
		// Inactive tab metadata is refreshed when it is activated and reloaded.
		st.tabMu.Lock()
		if rec := st.findTabByDocLocked(node.ID); rec != nil {
			rec.Title = node.Title
			rec.Rev = node.Rev
			rec.ContentHash = node.ContentHash
		}
		st.tabMu.Unlock()
		st.publishTabs()
		st.setStatus("External update: " + node.Title)
		return
	}

	status, err := st.ProbeDirtyBuffer(ctx)
	if err != nil {
		st.setStatus("External change detected; kept unsaved editor buffer: " + err.Error())
		return
	}
	if status.Dirty {
		st.setStatus("External change detected; kept unsaved editor buffer for " + node.Title)
		return
	}

	rt := st.EditorRuntime()
	doc, buildErr := st.buildActiveDocument(ctx, tab)
	if buildErr != nil {
		return
	}
	if rt != nil {
		if refresher, ok := rt.(EditorDocumentRefresher); ok {
			if err := refresher.RefreshDocument(ctx, doc); err != nil {
				st.setStatusError(err)
				return
			}
		} else if err := rt.ApplyDocument(ctx, doc); err != nil {
			st.setStatusError(err)
			return
		}
	}
	// Hot refresh succeeded: update tab metadata and the persisted baseline so
	// the refreshed live editor content stays clean against the new content hash.
	st.tabMu.Lock()
	if rec := st.findTabByIDLocked(tab.ID); rec != nil {
		rec.Title = node.Title
		rec.Rev = node.Rev
		rec.ContentHash = node.ContentHash
		rec.Dirty = false
	}
	st.tabMu.Unlock()
	st.publishTabs()
	st.setStatus("Externally refreshed: " + node.Title)
}

// SearchPalette runs a palette search and publishes results/status signals.
func (st *ShellState) SearchPalette(ctx context.Context, query string) (vault.SearchResponse, error) {
	if st == nil || st.app == nil {
		err := app.ErrNoActiveVault
		if st != nil {
			st.setStatusError(err)
		}
		return vault.SearchResponse{}, err
	}
	resp, err := st.app.Search(ctx, vault.SearchRequest{Query: query, Limit: 20})
	if err != nil {
		st.setStatusError(err)
		st.publish(func() { st.PaletteStatus.Set(err.Error()) })
		return vault.SearchResponse{}, err
	}
	st.publish(func() {
		st.PaletteQuery.Set(query)
		st.PaletteResults.Set(resp.Results)
		if len(resp.Results) == 0 {
			st.PaletteStatus.Set("No matches")
		} else {
			st.PaletteStatus.Set(fmt.Sprintf("%d result(s)", resp.Total))
		}
	})
	return resp, nil
}

// SetPaletteQuery updates the palette input and triggers a live search.
func (st *ShellState) SetPaletteQuery(ctx context.Context, query string) (vault.SearchResponse, error) {
	return st.SearchPalette(ctx, query)
}

// PaletteQueryChanged is the native TextInput.OnChange handler for live search.
func (st *ShellState) PaletteQueryChanged() {
	if st == nil {
		return
	}
	_, _ = st.SearchPalette(context.Background(), st.PaletteQuery.Peek())
}

// OpenPalette opens the native command palette and loads the current query.
func (st *ShellState) OpenPalette() {
	if st == nil {
		return
	}
	st.publish(func() { st.PaletteOpen.Set(true) })
	if st.app != nil && st.app.ActiveVault() != nil {
		_, _ = st.SearchPalette(context.Background(), st.PaletteQuery.Peek())
	}
}

// PaletteCommand represents a lightweight host command surfaced in Cmd+P.
type PaletteCommand struct {
	ID          string
	Title       string
	Description string
	Keywords    []string
}

const PaletteCommandPublishSite = "publish-static-site"

// PaletteCommands returns host commands matching query for the Cmd+P palette.
func (st *ShellState) PaletteCommands(query string) []PaletteCommand {
	if st == nil {
		return nil
	}
	t := textsForLocale(st.Locale.Peek())
	all := []PaletteCommand{
		{
			ID:          PaletteCommandPublishSite,
			Title:       t.PublishMenuItem,
			Description: t.PublishCommandDesc,
			Keywords:    []string{"publish", "static", "site", "html", "export", "preview", "发布", "静态", "站点", "网站", "预览", "导出"},
		},
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	var out []PaletteCommand
	for _, cmd := range all {
		hay := strings.ToLower(cmd.Title + " " + cmd.Description + " " + strings.Join(cmd.Keywords, " "))
		matched := true
		for _, term := range strings.Fields(q) {
			if !strings.Contains(hay, term) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, cmd)
		}
	}
	return out
}

// RunPaletteCommand executes a command palette action by ID.
func (st *ShellState) RunPaletteCommand(id string) bool {
	if st == nil {
		return false
	}
	switch id {
	case PaletteCommandPublishSite:
		st.publish(func() { st.PaletteOpen.Set(false) })
		st.OpenPublishDialog()
		return true
	default:
		return false
	}
}

// OpenSearchResult opens the hit's document tab and scrolls/highlights its block.
func (st *ShellState) OpenSearchResult(ctx context.Context, result vault.SearchResult) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	if strings.TrimSpace(result.DocID) == "" {
		return errors.New("desktop: search result missing doc_id")
	}
	anchor := strings.TrimSpace(result.Anchor)
	if anchor == "" {
		anchor = result.BlockID
	}
	_, err := st.OpenDocumentAt(ctx, result.DocID, anchor, 1600)
	if err != nil {
		return err
	}
	st.publish(func() { st.PaletteOpen.Set(false) })
	return nil
}

// OpenDocumentAt opens/switches to a document tab and scrolls/highlights the
// given block when the editor runtime supports scrollToBlock.
func (st *ShellState) OpenDocumentAt(ctx context.Context, docID, blockID string, highlightMs int) (TabInfo, error) {
	if st == nil || st.app == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	blockID = strings.TrimSpace(blockID)
	if strings.HasPrefix(blockID, "pdf_comment_") && st.app != nil {
		if v := st.app.ActiveVault(); v != nil {
			if blocks, berr := v.IndexedBlocks(ctx, docID); berr == nil {
				for _, b := range blocks {
					if b.BlockID == blockID && b.Page > 0 {
						blockID = fmt.Sprintf("page_%d", b.Page)
						break
					}
				}
			}
		}
	}
	tab, err := st.openTabInternalWithAnchor(ctx, docID, false, blockID)
	if err != nil {
		return TabInfo{}, err
	}
	if blockID == "" {
		st.setStatus("Opened: " + tab.Title)
		return tab, nil
	}
	if highlightMs <= 0 {
		highlightMs = 1600
	}
	rt := st.EditorRuntime()
	if rt == nil {
		st.setStatus(fmt.Sprintf("Opened: %s (block %s)", tab.Title, blockID))
		return tab, nil
	}
	if anchorScroller, ok := rt.(EditorAnchorScroller); ok && (strings.HasPrefix(blockID, "page_") || strings.HasPrefix(blockID, "slide_") || strings.HasPrefix(blockID, "sec_")) {
		if ok, err := anchorScroller.ScrollToAnchor(ctx, blockID, highlightMs); err != nil {
			st.setStatusError(err)
			return tab, err
		} else if !ok {
			st.setStatus(fmt.Sprintf("Opened: %s; anchor not found: %s", tab.Title, blockID))
			return tab, nil
		}
	} else if scroller, ok := rt.(EditorBlockScroller); ok {
		ok, err := scroller.ScrollToBlock(ctx, blockID, highlightMs)
		if err != nil {
			st.setStatusError(err)
			return tab, err
		}
		if !ok {
			st.setStatus(fmt.Sprintf("Opened: %s; block not found: %s", tab.Title, blockID))
			return tab, nil
		}
	} else if anchorScroller, ok := rt.(EditorAnchorScroller); ok {
		if ok, err := anchorScroller.ScrollToAnchor(ctx, blockID, highlightMs); err != nil {
			st.setStatusError(err)
			return tab, err
		} else if !ok {
			st.setStatus(fmt.Sprintf("Opened: %s; anchor not found: %s", tab.Title, blockID))
			return tab, nil
		}
	}
	st.setStatus(fmt.Sprintf("Opened: %s · %s", tab.Title, blockID))
	return tab, nil
}

// Search exposes the active vault search API to the WebView host bridge.
func (b *HostBridge) Search(ctx context.Context, req vault.SearchRequest) (vault.SearchResponse, error) {
	if b == nil || b.state == nil {
		return vault.SearchResponse{}, errors.New("desktop: missing shell state")
	}
	if b.state.app == nil || b.state.app.ActiveVault() == nil {
		return vault.SearchResponse{}, app.ErrNoActiveVault
	}
	return b.state.app.Search(ctx, req)
}

// GetDocumentLinks returns outlinks/backlinks for docID (or the active doc when
// docID is empty) to the WebView host bridge.
func (b *HostBridge) GetDocumentLinks(ctx context.Context, docID string) (vault.DocumentLinks, error) {
	if b == nil || b.state == nil {
		return vault.DocumentLinks{}, errors.New("desktop: missing shell state")
	}
	if b.state.app == nil || b.state.app.ActiveVault() == nil {
		return vault.DocumentLinks{}, app.ErrNoActiveVault
	}
	docID = strings.TrimSpace(docID)
	if docID == "" {
		b.state.tabMu.Lock()
		tab := b.state.activeTabCopyLocked()
		b.state.tabMu.Unlock()
		if tab != nil {
			docID = tab.DocID
		}
	}
	if docID == "" {
		return vault.DocumentLinks{}, errors.New("desktop: no active document")
	}
	return b.state.app.GetDocumentLinks(ctx, docID)
}

// ResolveDocumentTitle resolves a document title for resourceAdapter.resolveDocumentTitle.
func (b *HostBridge) ResolveDocumentTitle(ctx context.Context, docID string) (string, error) {
	if b == nil || b.state == nil {
		return "", errors.New("desktop: missing shell state")
	}
	if b.state.app == nil || b.state.app.ActiveVault() == nil {
		return "", app.ErrNoActiveVault
	}
	return b.state.app.ResolveDocumentTitle(ctx, docID)
}

// OpenDocumentAt opens/switches to docID and scrolls/highlights blockID.
func (b *HostBridge) OpenDocumentAt(ctx context.Context, docID, blockID string) (TabInfo, error) {
	if b == nil || b.state == nil {
		return TabInfo{}, errors.New("desktop: missing shell state")
	}
	return b.state.OpenDocumentAt(ctx, docID, blockID, 1600)
}
