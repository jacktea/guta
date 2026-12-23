package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/app"
)

// CleanupUnreferencedObjects runs manual safe object GC through the app facade
// and updates native UI report/status signals.
func (st *ShellState) CleanupUnreferencedObjects(ctx context.Context, opts ...app.ObjectGCOptions) (app.ObjectGCResult, error) {
	if st == nil || st.app == nil {
		return app.ObjectGCResult{}, errors.New("desktop: missing shell state")
	}
	res, err := st.app.CleanupUnreferencedObjects(ctx, opts...)
	if err != nil {
		st.setStatusError(err)
		return res, err
	}
	report := formatObjectGCReport(res)
	st.publish(func() { st.AssetGCReport.Set(report) })
	st.setStatus(fmt.Sprintf("Unreferenced object cleanup: removed %d, kept %d, skipped %d", res.Removed, res.Kept, res.Skipped))
	return res, nil
}

func formatObjectGCReport(res app.ObjectGCResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "removed=%d (local=%d, remote=%d) kept=%d skipped=%d", res.Removed, res.RemovedLocal, res.RemovedRemote, res.Kept, res.Skipped)
	if len(res.RemovedIDs) > 0 {
		b.WriteString("\nremoved: " + strings.Join(res.RemovedIDs, ", "))
	}
	if len(res.SkippedIDs) > 0 {
		b.WriteString("\nskipped: " + strings.Join(res.SkippedIDs, ", "))
	}
	if len(res.Warnings) > 0 {
		b.WriteString("\nwarnings: " + strings.Join(res.Warnings, "; "))
	}
	if len(res.RemoteErrors) > 0 {
		b.WriteString("\nerrors: " + strings.Join(res.RemoteErrors, "; "))
	}
	return b.String()
}

// SetObjectGCSafetyDays updates the active vault's object GC safety window (days).
func (st *ShellState) SetObjectGCSafetyDays(_ context.Context, days int) error {
	if st == nil || st.app == nil {
		return errors.New("desktop: missing shell state")
	}
	if days < 0 {
		return errors.New("desktop: object GC safety days must be >= 0")
	}
	if err := st.app.SetObjectGCSafetyWindow(time.Duration(days) * 24 * time.Hour); err != nil {
		st.setStatusError(err)
		return err
	}
	st.publish(func() { st.AssetGCSafetyDaysInput.Set(strconv.Itoa(days)) })
	st.setStatus(fmt.Sprintf("Object GC safety window set to %d day(s)", days))
	return nil
}

// SaveAssetGCSafetyDaysFromUI parses the settings input and applies the window.
func (st *ShellState) SaveAssetGCSafetyDaysFromUI() {
	raw := strings.TrimSpace(st.AssetGCSafetyDaysInput.Peek())
	days, err := strconv.Atoi(raw)
	if err != nil || days < 0 {
		st.setStatus("Invalid object GC safety days: " + raw)
		return
	}
	if err := st.SetObjectGCSafetyDays(context.Background(), days); err != nil {
		return
	}
}

// CleanupAssetsFromUI triggers manual object GC from the native UI.
func (st *ShellState) CleanupAssetsFromUI() {
	go func() {
		_, _ = st.CleanupUnreferencedObjects(context.Background())
	}()
}

func formatSafetyDays(window time.Duration) string {
	if window <= 0 {
		return "0"
	}
	days := int(window / (24 * time.Hour))
	if days <= 0 {
		days = 1
	}
	return strconv.Itoa(days)
}
