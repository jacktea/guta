package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/vault"
)

// Trash filter keys.
const (
	TrashFilterAll      = ""
	TrashFilterFolder   = "folder"
	TrashFilterKDoc     = "kdoc"
	TrashFilterMarkdown = "markdown"
	TrashFilterDrawing  = "drawing"
	TrashFilterFile     = "file"
)

const (
	trashConfirmSelected = "selected"
	trashConfirmSingle   = "single"
	trashConfirmEmpty    = "empty"
	trashConfirmExpired  = "expired"
)

// OpenTrashView switches the shell into the mutually exclusive full-width Trash view.
// Existing tabs and active document state are preserved intact.
func (st *ShellState) OpenTrashView() {
	st.publish(func() {
		st.TrashOpen.Set(true)
	})
	if st.app != nil && st.app.ActiveVault() != nil {
		go func() {
			_ = st.refresh(context.Background(), "", "")
		}()
	}
}

// CloseTrashView returns from Trash view to the normal File Explorer + workspace view.
func (st *ShellState) CloseTrashView() {
	st.publish(func() {
		st.TrashConfirmOpen.Set(false)
		st.TrashConfirmAction.Set("")
		st.TrashConfirmIDs.Set(nil)
		st.TrashBatchRestoreOpen.Set(false)
		st.TrashBatchRestoreIDs.Set(nil)
		st.TrashOpen.Set(false)
	})
}

// ToggleTrashView toggles the full-width Trash view on or off.
func (st *ShellState) ToggleTrashView() {
	if st.TrashOpen.Peek() {
		st.CloseTrashView()
		return
	}
	st.OpenTrashView()
}

func (st *ShellState) resetTrashViewState() {
	st.TrashOpen.Set(false)
	st.TrashSelectedIDs.Set(nil)
	st.TrashSearchQuery.Set("")
	st.TrashTypeFilter.Set(TrashFilterAll)
	st.TrashConfirmOpen.Set(false)
	st.TrashConfirmAction.Set("")
	st.TrashConfirmIDs.Set(nil)
	st.TrashBatchRestoreOpen.Set(false)
	st.TrashBatchRestoreIDs.Set(nil)
}

func trashItemBadge(it TrashItem) string {
	return treeNodeBadgeText(TreeItem{
		Kind:     it.Kind,
		DocType:  it.DocType,
		MimeType: it.MimeType,
		Filename: it.Filename,
	})
}

func matchesTrashFilter(it TrashItem, filter, query string) bool {
	if filter != TrashFilterAll {
		switch filter {
		case TrashFilterFolder:
			if it.Kind != vault.NodeKindFolder {
				return false
			}
		case TrashFilterKDoc:
			if it.Kind != vault.NodeKindDocument || (it.DocType != "" && it.DocType != string(vault.DocTypeKDoc)) {
				return false
			}
		case TrashFilterMarkdown, TrashFilterDrawing, TrashFilterFile:
			if it.Kind != vault.NodeKindDocument || it.DocType != filter {
				return false
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(it.Title), q) ||
		strings.Contains(strings.ToLower(it.ParentTitle), q) ||
		strings.Contains(strings.ToLower(it.Filename), q) ||
		strings.Contains(strings.ToLower(trashItemBadge(it)), q) {
		return true
	}
	return false
}

// FilteredTrashItems returns trash items matching the current search query and type filter.
func (st *ShellState) FilteredTrashItems() []TrashItem {
	items := st.TrashItems.Get()
	if len(items) == 0 {
		return nil
	}
	filter := st.TrashTypeFilter.Get()
	query := st.TrashSearchQuery.Get()
	out := make([]TrashItem, 0, len(items))
	for _, it := range items {
		if matchesTrashFilter(it, filter, query) {
			out = append(out, it)
		}
	}
	return out
}

func (st *ShellState) filteredTrashItemsPeek() []TrashItem {
	items := st.TrashItems.Peek()
	if len(items) == 0 {
		return nil
	}
	filter := st.TrashTypeFilter.Peek()
	query := st.TrashSearchQuery.Peek()
	out := make([]TrashItem, 0, len(items))
	for _, it := range items {
		if matchesTrashFilter(it, filter, query) {
			out = append(out, it)
		}
	}
	return out
}

// IsTrashItemSelected reports whether id is currently checked in the Trash view.
func (st *ShellState) IsTrashItemSelected(id string) bool {
	return slices.Contains(st.TrashSelectedIDs.Peek(), id)
}

// ToggleTrashSelection toggles selection for a single trash item ID.
func (st *ShellState) ToggleTrashSelection(id string) {
	if id == "" {
		return
	}
	st.TrashSelectedIDs.Update(func(cur []string) []string {
		if idx := slices.Index(cur, id); idx >= 0 {
			next := make([]string, 0, len(cur)-1)
			next = append(next, cur[:idx]...)
			return append(next, cur[idx+1:]...)
		}
		return append(append([]string(nil), cur...), id)
	})
}

// ClearTrashSelection deselects all trash items.
func (st *ShellState) ClearTrashSelection() {
	st.TrashSelectedIDs.Set(nil)
}

// ToggleSelectAllVisibleTrash selects every currently filtered trash item, or
// clears those visible items if all of them are already selected.
func (st *ShellState) ToggleSelectAllVisibleTrash() {
	visible := st.filteredTrashItemsPeek()
	if len(visible) == 0 {
		return
	}
	visibleSet := make(map[string]struct{}, len(visible))
	for _, it := range visible {
		visibleSet[it.ID] = struct{}{}
	}
	cur := st.TrashSelectedIDs.Peek()
	curSet := make(map[string]struct{}, len(cur))
	for _, id := range cur {
		curSet[id] = struct{}{}
	}
	allSelected := true
	for _, it := range visible {
		if _, ok := curSet[it.ID]; !ok {
			allSelected = false
			break
		}
	}
	if allSelected {
		next := make([]string, 0, len(cur))
		for _, id := range cur {
			if _, vis := visibleSet[id]; !vis {
				next = append(next, id)
			}
		}
		st.TrashSelectedIDs.Set(next)
		return
	}
	next := append([]string(nil), cur...)
	for _, it := range visible {
		if _, ok := curSet[it.ID]; !ok {
			next = append(next, it.ID)
		}
	}
	st.TrashSelectedIDs.Set(next)
}

func trashHeaderCheckState(visible []TrashItem, selected []string) ui.CheckState {
	if len(visible) == 0 || len(selected) == 0 {
		return ui.CheckOff
	}
	selSet := make(map[string]struct{}, len(selected))
	for _, id := range selected {
		selSet[id] = struct{}{}
	}
	hit := 0
	for _, it := range visible {
		if _, ok := selSet[it.ID]; ok {
			hit++
		}
	}
	if hit == 0 {
		return ui.CheckOff
	}
	if hit == len(visible) {
		return ui.CheckOn
	}
	return ui.CheckMixed
}

func expiredTrashIDs(items []TrashItem) []string {
	var ids []string
	for _, it := range items {
		if it.Expired {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

func allTrashIDs(items []TrashItem) []string {
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	return ids
}

// orphanChildrenCount counts deleted items outside targetIDs that descend from
// any folder inside targetIDs.
func orphanChildrenCount(items []TrashItem, targetIDs []string) int {
	if len(items) == 0 || len(targetIDs) == 0 {
		return 0
	}
	targetSet := make(map[string]struct{}, len(targetIDs))
	for _, id := range targetIDs {
		targetSet[id] = struct{}{}
	}
	parentByID := make(map[string]string, len(items))
	for _, it := range items {
		parentByID[it.ID] = it.ParentID
	}
	count := 0
	for _, it := range items {
		if _, inTarget := targetSet[it.ID]; inTarget {
			continue
		}
		cur := it.ParentID
		seen := make(map[string]bool)
		for cur != "" && !seen[cur] {
			seen[cur] = true
			if _, inTarget := targetSet[cur]; inTarget {
				count++
				break
			}
			cur = parentByID[cur]
		}
	}
	return count
}

func (st *ShellState) openTrashConfirm(action string, ids []string) {
	clean := append([]string(nil), ids...)
	if len(clean) == 0 {
		return
	}
	st.publish(func() {
		st.TrashConfirmAction.Set(action)
		st.TrashConfirmIDs.Set(clean)
		st.TrashConfirmOpen.Set(true)
	})
}

// ConfirmDeleteSelectedTrash opens the permanent-delete confirmation for checked items.
func (st *ShellState) ConfirmDeleteSelectedTrash() {
	st.openTrashConfirm(trashConfirmSelected, st.TrashSelectedIDs.Peek())
}

// ConfirmDeleteSingleTrash opens the permanent-delete confirmation for one item.
func (st *ShellState) ConfirmDeleteSingleTrash(id string) {
	if id == "" {
		return
	}
	st.openTrashConfirm(trashConfirmSingle, []string{id})
}

// ConfirmEmptyTrash opens the confirmation dialog for emptying the entire Trash.
func (st *ShellState) ConfirmEmptyTrash() {
	st.openTrashConfirm(trashConfirmEmpty, allTrashIDs(st.TrashItems.Peek()))
}

// ConfirmPurgeExpiredTrash opens the confirmation dialog for purging expired items.
func (st *ShellState) ConfirmPurgeExpiredTrash() {
	st.openTrashConfirm(trashConfirmExpired, expiredTrashIDs(st.TrashItems.Peek()))
}

// CancelTrashConfirm dismisses the permanent-delete confirmation dialog.
func (st *ShellState) CancelTrashConfirm() {
	st.publish(func() {
		st.TrashConfirmOpen.Set(false)
		st.TrashConfirmAction.Set("")
		st.TrashConfirmIDs.Set(nil)
	})
}

// ExecuteTrashConfirm performs the pending permanent-delete action confirmed by the user.
func (st *ShellState) ExecuteTrashConfirm(ctx context.Context) error {
	action := st.TrashConfirmAction.Peek()
	ids := append([]string(nil), st.TrashConfirmIDs.Peek()...)
	st.CancelTrashConfirm()

	var err error
	switch action {
	case trashConfirmEmpty:
		_, err = st.EmptyTrash(ctx)
	case trashConfirmExpired:
		_, err = st.PurgeExpiredTrash(ctx)
	case trashConfirmSelected, trashConfirmSingle:
		_, err = st.PurgeTrashNodes(ctx, ids)
	}
	return err
}

// batchRestoreNeedsChoice returns the number of selected items whose original
// parent is still deleted and NOT included in the selected batch.
func batchRestoreNeedsChoice(items []TrashItem, selectedIDs []string) int {
	if len(items) == 0 || len(selectedIDs) == 0 {
		return 0
	}
	selSet := make(map[string]struct{}, len(selectedIDs))
	for _, id := range selectedIDs {
		selSet[id] = struct{}{}
	}
	needs := 0
	for _, it := range items {
		if _, ok := selSet[it.ID]; !ok {
			continue
		}
		if it.ParentDeleted && it.ParentID != "" {
			if _, parentSelected := selSet[it.ParentID]; !parentSelected {
				needs++
			}
		}
	}
	return needs
}

// RequestBatchRestore restores all selected items directly when no item has an
// unselected deleted parent, or opens the batch restore strategy dialog.
func (st *ShellState) RequestBatchRestore(ctx context.Context, ids []string) (bool, error) {
	seen := make(map[string]struct{}, len(ids))
	clean := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return false, nil
	}
	if batchRestoreNeedsChoice(st.TrashItems.Peek(), clean) > 0 {
		st.publish(func() {
			st.TrashBatchRestoreIDs.Set(clean)
			st.TrashBatchRestoreOpen.Set(true)
		})
		return true, nil
	}
	_, err := st.RestoreTrashNodes(ctx, clean, vault.RestoreStrategyRoot)
	return false, err
}

// RestoreSelectedTrashFromUI triggers batch restore for the currently checked items.
func (st *ShellState) RestoreSelectedTrashFromUI() {
	_, _ = st.RequestBatchRestore(context.Background(), st.TrashSelectedIDs.Peek())
}

// ResolveBatchRestore executes the pending batch restore with the chosen strategy.
func (st *ShellState) ResolveBatchRestore(ctx context.Context, strategy vault.RestoreStrategy) (int, error) {
	ids := append([]string(nil), st.TrashBatchRestoreIDs.Peek()...)
	st.publish(func() {
		st.TrashBatchRestoreOpen.Set(false)
		st.TrashBatchRestoreIDs.Set(nil)
	})
	return st.RestoreTrashNodes(ctx, ids, strategy)
}

// CancelBatchRestore closes the batch restore strategy dialog without restoring.
func (st *ShellState) CancelBatchRestore() {
	st.publish(func() {
		st.TrashBatchRestoreOpen.Set(false)
		st.TrashBatchRestoreIDs.Set(nil)
	})
}

// RestoreTrashNodes restores multiple soft-deleted nodes shallowest-first so
// selected child items stay inside selected parent folders regardless of strategy.
func (st *ShellState) RestoreTrashNodes(ctx context.Context, ids []string, strategy vault.RestoreStrategy) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	trash := st.TrashItems.Peek()
	parentByID := make(map[string]string, len(trash))
	for _, it := range trash {
		parentByID[it.ID] = it.ParentID
	}
	depthOf := func(id string) int {
		d := 0
		cur := parentByID[id]
		seen := make(map[string]bool)
		for cur != "" && !seen[cur] {
			seen[cur] = true
			d++
			cur = parentByID[cur]
		}
		return d
	}
	ordered := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ordered = append(ordered, id)
	}
	slices.SortStableFunc(ordered, func(a, b string) int {
		da, db := depthOf(a), depthOf(b)
		if da != db {
			return da - db
		}
		return strings.Compare(a, b)
	})

	restored := 0
	var firstErr error
	for _, id := range ordered {
		_, err := st.app.RestoreNode(ctx, id, strategy)
		if err != nil {
			if errors.Is(err, vault.ErrNotDeleted) {
				// Already restored as part of an earlier item's ancestor chain.
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		restored++
	}
	if firstErr != nil {
		st.setStatusError(firstErr)
	}
	_ = st.refresh(ctx, "", fmt.Sprintf("Restored: %d node(s)", restored))
	return restored, firstErr
}

func formatTrashRetentionText(t UITexts, it TrashItem, now time.Time) (string, bool) {
	if it.DeletedAt.IsZero() {
		return "—", it.Expired
	}
	daysAgo := int(math.Floor(now.Sub(it.DeletedAt).Hours() / 24))
	if daysAgo < 0 {
		daysAgo = 0
	}
	deletedPart := t.TrashDeletedToday
	if daysAgo > 0 {
		deletedPart = fmt.Sprintf(t.TrashDeletedDaysAgoFmt, daysAgo)
	}
	if it.Expired {
		return deletedPart + " · " + t.TrashExpiredTag, true
	}
	if !it.ExpiresAt.IsZero() {
		rem := int(math.Ceil(it.ExpiresAt.Sub(now).Hours() / 24))
		if rem < 0 {
			rem = 0
		}
		return fmt.Sprintf("%s · %s", deletedPart, fmt.Sprintf(t.TrashRemainingDaysFmt, rem)), false
	}
	return deletedPart, false
}

// trashView renders the full-width Trash management workspace that mutually
// excludes the File Explorer, main editor workspace, and AI sidebar while
// keeping the 40px activity ribbon visible for seamless navigation.
func trashView(st *ShellState) {
	ic := icons()
	ui.Column().
		Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(s.Palette.Background)).
		OverlayShortcut(0, ui.KeyEscape, func() {
			if !st.TrashConfirmOpen.Peek() && !st.TrashBatchRestoreOpen.Peek() {
				st.CloseTrashView()
			}
		}).
		Children(func() {
			// Header bar.
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(48),
				s.NoShrink(true),
				s.Padding(0, 18),
				s.Gap(10),
				s.Align(s.Center),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.Dynamic(func() {
					t := st.T()
					allItems := st.TrashItems.Get()
					expiredCount := len(expiredTrashIDs(allItems))

					backBtn := ui.Row().
						Style(s.Padding(5, 10), s.Gap(5), s.Align(s.Center), s.Radius(6), s.Cursor(s.CursorPointer), s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))).
						Role(ui.RoleButton).
						Label(t.TrashBack).
						Focusable().
						OnClick(st.CloseTrashView)
					backBtn.Children(func() {
						ui.Icon(ic.arrowLeft).Style(s.Width(14), s.Height(14), s.NoShrink(true))
						ui.Text(t.TrashBack).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
					})

					ui.Box().Style(s.Width(1), s.Height(18), s.Background(s.Palette.Border))

					ui.Icon(ic.trash).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
					ui.Text(t.TrashTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true))
					ui.Text(fmt.Sprintf(t.TrashItemCountFmt, len(allItems))).Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.Padding(1, 6),
						s.Radius(10),
						s.Background(s.Palette.Background),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.TextColor(s.Palette.TextMuted),
						s.NoShrink(true),
					)

					ui.Text(t.TrashDesc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0), s.Grow(1))

					purgeExpiredBtn := ui.Button(t.PurgeExpired).Style(compactChipSt).OnClick(st.ConfirmPurgeExpiredTrash)
					if expiredCount == 0 {
						purgeExpiredBtn.Disabled(true)
					}
					emptyBtn := ui.Button(t.EmptyTrash).Style(s.Of(compactChipSt, s.Padding(5, 10), s.FontSize(12), s.TextColor(s.Palette.Danger), s.BorderWidth(1), s.BorderColor(s.Palette.Border))).OnClick(st.ConfirmEmptyTrash)
					if len(allItems) == 0 {
						emptyBtn.Disabled(true)
					}
				})
			})

			// Filter + batch action bar.
			ui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(10, 18),
				s.Gap(10),
				s.Align(s.Center),
				s.Wrap(true),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.Row().Style(s.Width(240), s.NoShrink(true), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.TextInput(st.TrashSearchQuery).
						Placeholder(st.T().TrashSearchPlaceholder).
						Style(s.Width(s.Fill), s.FontSize(12))
				})
				ui.Dynamic(func() {
					t := st.T()
					curFilter := st.TrashTypeFilter.Get()
					filters := []struct {
						key   string
						label string
					}{
						{TrashFilterAll, t.TrashFilterAll},
						{TrashFilterKDoc, t.TrashFilterDoc},
						{TrashFilterFolder, t.TrashFilterFolder},
						{TrashFilterMarkdown, t.TrashFilterMarkdown},
						{TrashFilterDrawing, t.TrashFilterDrawing},
						{TrashFilterFile, t.TrashFilterFile},
					}
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
						for _, f := range filters {
							ff := f
							chipSt := s.Of(compactChipSt, s.Padding(4, 9), s.FontSize(12))
							if curFilter == ff.key {
								chipSt = s.Of(chipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent), s.FontWeight(s.Medium))
							}
							ui.Button(ff.label).Style(chipSt).OnClick(func() {
								st.TrashTypeFilter.Set(ff.key)
							})
						}
					})

					ui.Spacer()

					selected := st.TrashSelectedIDs.Get()
					if len(selected) > 0 {
						ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							ui.Text(fmt.Sprintf(t.TrashSelectedCountFmt, len(selected))).Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.TextColor(s.Palette.Accent),
								s.Padding(3, 8),
								s.Radius(5),
								s.Background(s.Palette.Selection),
							)
							ui.PrimaryButton(t.TrashRestoreSelected).OnClick(st.RestoreSelectedTrashFromUI)
							ui.Button(t.TrashDeleteSelected).
								Style(s.Of(compactChipSt, s.Padding(5, 10), s.FontSize(12), s.TextColor(s.Palette.Danger), s.BorderWidth(1), s.BorderColor(s.Palette.Danger))).
								OnClick(st.ConfirmDeleteSelectedTrash)
							ui.Button(t.TrashClearSelection).Style(compactChipSt).OnClick(st.ClearTrashSelection)
						})
					}
				})
			})

			// Table header + scrollable rows.
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				// Table header row.
				ui.Row().Style(
					s.Width(s.Fill),
					s.Height(34),
					s.NoShrink(true),
					s.Padding(0, 18),
					s.Gap(12),
					s.Align(s.Center),
					s.Background(s.Palette.Surface),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(s.Palette.Border),
				).Children(func() {
					ui.Dynamic(func() {
						t := st.T()
						visible := st.FilteredTrashItems()
						selected := st.TrashSelectedIDs.Get()
						headerState := ui.NewSignal(trashHeaderCheckState(visible, selected))
						cb := ui.CheckboxState(headerState, "")
						cb.Label(t.TrashSelectAll)
						cb.OnClick(st.ToggleSelectAllVisibleTrash)
						if len(visible) == 0 {
							cb.Disabled(true)
						}

						colSt := s.Of(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						ui.Text(t.TrashColName).Style(colSt, s.Grow(3), s.MinWidth(160))
						ui.Text(t.TrashColLocation).Style(colSt, s.Grow(2), s.MinWidth(110))
						ui.Text(t.TrashColDeletedAt).Style(colSt, s.Width(170), s.NoShrink(true))
						ui.Text(t.TrashColActions).Style(colSt, s.Width(136), s.NoShrink(true))
					})
				})

				// Scrollable list body.
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 20, 0)).Children(func() {
						ui.Dynamic(func() {
							t := st.T()
							if strings.TrimSpace(st.VaultPath.Get()) == "" {
								ui.Column().Style(s.Width(s.Fill), s.Padding(64, 24), s.Align(s.Center), s.Gap(8)).Children(func() {
									ui.Icon(ic.trash).Style(s.Width(32), s.Height(32), s.TextColor(s.Palette.TextMuted))
									ui.Text(t.TrashNoVault).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
								})
								return
							}
							allItems := st.TrashItems.Get()
							if len(allItems) == 0 {
								ui.Column().Style(s.Width(s.Fill), s.Padding(64, 24), s.Align(s.Center), s.Gap(8)).Children(func() {
									ui.Icon(ic.trash).Style(s.Width(32), s.Height(32), s.TextColor(s.Palette.TextMuted))
									ui.Text(t.TrashEmptyState).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
									ui.Text(t.TrashEmptyStateDesc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
								})
								return
							}
							visible := st.FilteredTrashItems()
							if len(visible) == 0 {
								ui.Column().Style(s.Width(s.Fill), s.Padding(48, 24), s.Align(s.Center), s.Gap(6)).Children(func() {
									ui.Text(t.TrashNoMatch).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
								})
								return
							}

							selected := st.TrashSelectedIDs.Get()
							selSet := make(map[string]struct{}, len(selected))
							for _, id := range selected {
								selSet[id] = struct{}{}
							}
							now := time.Now().UTC()

							for _, item := range visible {
								it := item
								_, isChecked := selSet[it.ID]
								rowSt := s.Of(
									s.Width(s.Fill),
									s.Height(40),
									s.Padding(0, 18),
									s.Gap(12),
									s.Align(s.Center),
									s.BorderWidth(0, 0, 1, 0),
									s.BorderColor(s.Palette.Border),
									s.Hover(s.Background(s.Palette.SurfaceHover)),
								)
								if isChecked {
									rowSt = s.Of(rowSt, s.Background(s.Palette.Selection))
								}

								ui.Row().Style(rowSt).Children(func() {
									checkedSig := ui.NewSignal(isChecked)
									cb := ui.Checkbox(checkedSig, "")
									cb.Label(fmt.Sprintf(t.TrashSelectItemFmt, it.Title))
									cb.OnClick(func() {
										st.ToggleTrashSelection(it.ID)
									})

									// Name + icon + type badge.
									ui.Row().Style(s.Grow(3), s.MinWidth(160), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).
										OnClick(func() { st.ToggleTrashSelection(it.ID) }).
										Children(func() {
											nodeIcon := documentTypeIcon(ic, it.DocType)
											if it.Kind == vault.NodeKindFolder {
												nodeIcon = ic.folder
											}
											ui.Icon(nodeIcon).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
											ui.Text(it.Title).Style(
												s.MinWidth(0),
												s.FontSize(13),
												s.FontWeight(s.Medium),
												s.SingleLine(true),
											)
											if badge := trashItemBadge(it); badge != "" {
												ui.Text(badge).Style(
													s.FontSize(9.5),
													s.FontWeight(s.Semibold),
													s.Padding(1, 4),
													s.Radius(3),
													s.Background(s.Palette.Surface),
													s.BorderWidth(1),
													s.BorderColor(s.Palette.Border),
													s.TextColor(s.Palette.TextMuted),
													s.NoShrink(true),
												)
											}
										})

									// Original location.
									ui.Row().Style(s.Grow(2), s.MinWidth(110), s.Gap(6), s.Align(s.Center)).Children(func() {
										loc := strings.TrimSpace(it.ParentTitle)
										if loc == "" {
											loc = t.TrashRootLocation
										}
										ui.Text(loc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0))
										if it.ParentDeleted {
											ui.Text(t.TrashParentDeletedTag).Style(
												s.FontSize(10),
												s.Padding(1, 5),
												s.Radius(3),
												s.Background(s.Palette.Surface),
												s.TextColor(s.Palette.Warning),
												s.NoShrink(true),
											)
										}
									})

									// Deleted time / retention.
									retText, isExpired := formatTrashRetentionText(t, it, now)
									retColor := s.Palette.TextMuted
									if isExpired {
										retColor = s.Palette.Danger
									}
									ui.Text(retText).Style(s.Width(170), s.NoShrink(true), s.FontSize(12), s.TextColor(retColor), s.SingleLine(true))

									// Inline actions.
									ui.Row().Style(s.Width(136), s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
										ui.Button(t.TrashRestoreBtn).
											Style(s.Of(compactChipSt, s.Padding(3, 8), s.FontSize(11), s.BorderWidth(1), s.BorderColor(s.Palette.Border))).
											Label(t.RestorePrefix + it.Title).
											OnClick(func() { st.RequestRestoreFromTrash(it.ID) })
										ui.Button(t.TrashDeletePermanently).
											Style(s.Of(compactChipSt, s.Padding(3, 8), s.FontSize(11), s.TextColor(s.Palette.Danger))).
											OnClick(func() { st.ConfirmDeleteSingleTrash(it.ID) })
									})
								})
							}
						})
					})
				})
			})
		})
}

func trashConfirmDialogView(st *ShellState) {
	ui.Column().Style(s.Width(460), s.Padding(18), s.Gap(12)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			action := st.TrashConfirmAction.Get()
			ids := st.TrashConfirmIDs.Get()
			allItems := st.TrashItems.Get()

			title := t.TrashConfirmDeleteTitle
			switch action {
			case trashConfirmEmpty:
				title = t.TrashConfirmEmptyTitle
			case trashConfirmExpired:
				title = t.TrashConfirmExpiredTitle
			}

			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(fmt.Sprintf(t.TrashConfirmCountFmt, len(ids))).Style(s.FontSize(13), s.TextColor(s.Palette.Text))

			// Preview up to 5 target titles.
			titleByID := make(map[string]string, len(allItems))
			for _, it := range allItems {
				titleByID[it.ID] = it.Title
			}
			previewCount := min(len(ids), 5)
			if previewCount > 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(8, 10),
					s.Gap(3),
					s.Radius(6),
					s.Background(s.Palette.Surface),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Border),
				).Children(func() {
					for i := range previewCount {
						name := titleByID[ids[i]]
						if name == "" {
							name = ids[i]
						}
						ui.Text("• "+name).Style(s.FontSize(12), s.SingleLine(true))
					}
					if len(ids) > previewCount {
						ui.Text(fmt.Sprintf("... +%d", len(ids)-previewCount)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					}
				})
			}

			ui.Text(t.TrashConfirmIrreversible).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			if syncState := st.SyncState.Get(); syncState != "" && syncState != "unconfigured" {
				ui.Text(t.TrashConfirmSyncWarn).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
			}
			if orphans := orphanChildrenCount(allItems, ids); orphans > 0 {
				ui.Text(fmt.Sprintf(t.TrashConfirmOrphanFmt, orphans)).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
			}

			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.PaddingTop(4)).Children(func() {
				ui.Button(t.Cancel).OnClick(st.CancelTrashConfirm)
				ui.Button(t.TrashConfirmBtn).
					Style(s.Of(compactChipSt, s.Padding(6, 14), s.FontSize(12), s.FontWeight(s.Semibold), s.Background(s.Palette.Danger), s.TextColor(s.Palette.AccentText), s.Radius(6))).
					OnClick(func() {
						_ = st.ExecuteTrashConfirm(context.Background())
					})
			})
		})
	})
}

func trashBatchRestoreDialogView(st *ShellState) {
	ui.Column().Style(s.Width(460), s.Padding(18), s.Gap(12)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ids := st.TrashBatchRestoreIDs.Get()
			needs := batchRestoreNeedsChoice(st.TrashItems.Get(), ids)
			ui.Text(t.TrashBatchRestoreTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Text(fmt.Sprintf(t.TrashBatchRestoreDescFmt, len(ids), needs)).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.PaddingTop(4)).Children(func() {
				ui.Button(t.Cancel).OnClick(st.CancelBatchRestore)
				ui.Button(t.RestoreToRoot).OnClick(func() {
					_, _ = st.ResolveBatchRestore(context.Background(), vault.RestoreStrategyRoot)
				})
				ui.PrimaryButton(t.RestoreAncestors).OnClick(func() {
					_, _ = st.ResolveBatchRestore(context.Background(), vault.RestoreStrategyAncestorChain)
				})
			})
		})
	})
}
