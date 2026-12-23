package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/gota/internal/platform"
	"github.com/jacktea/gota/internal/vault"
)

// WritebackExternalEdit writes the modified external copy back to the vault as
// a new Object, updates payload.object_id, increments Rev, reindexes, and triggers
// sync. It is a no-op when the copy still matches the original Object.
func (a *App) WritebackExternalEdit(ctx context.Context, nodeID string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	nodeID = strings.TrimSpace(nodeID)
	sess, ok := a.GetExternalEditSession(nodeID)
	if !ok {
		return nil, ErrExternalEditSessionNotFound
	}
	checked, err := a.CheckExternalEditCopy(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	sess = checked
	current, err := v.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if !sess.Changed || (current.Payload != nil && current.Payload.ObjectID == sess.CopySHA256) {
		return current, nil
	}
	f, err := os.Open(sess.CopyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrExternalEditFileMissing, sess.CopyPath)
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	updated, err := v.ReplaceObjectFromReader(ctx, nodeID, sess.Filename, sess.MimeType, f)
	if err != nil {
		return nil, err
	}
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m != nil {
		m.mu.Lock()
		if current := m.sessions[nodeID]; current != nil {
			current.ObjectID = updated.Payload.ObjectID
			current.OriginalSHA256 = sess.CopySHA256
			current.CopySHA256 = sess.CopySHA256
			current.Changed = false
			current.DetectedAt = ""
			current.ByteSize = updated.Payload.ByteSize
			snapshot := *current
			m.mu.Unlock()
			a.notifyExternalEditChanged(snapshot)
		} else {
			m.mu.Unlock()
		}
	}
	a.triggerSyncAfterWrite()
	return updated, nil
}

// ReplaceNodeOriginalFile manually replaces a node's original payload from a
// local file (streamed into a new Object), invalidating any external copy.
func (a *App) ReplaceNodeOriginalFile(ctx context.Context, nodeID, sourcePath string) (*vault.Node, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath == "" {
		return nil, fmt.Errorf("app: replace source path is required")
	}
	abs, err := filepath.Abs(sourcePath)
	if err != nil {
		return nil, err
	}
	clean, err := platform.ValidateLocalFilePath(abs)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(clean)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	updated, err := v.ReplaceObjectFromReader(ctx, strings.TrimSpace(nodeID), filepath.Base(clean), "", f)
	if err != nil {
		return nil, err
	}
	a.invalidateExternalSession(nodeID)
	a.triggerSyncAfterWrite()
	return updated, nil
}

func (a *App) invalidateExternalSession(nodeID string) {
	a.extMu.Lock()
	m := a.extManager
	a.extMu.Unlock()
	if m != nil {
		m.removeSession(strings.TrimSpace(nodeID))
	}
}

func (a *App) triggerSyncAfterWrite() {
	if a == nil {
		return
	}
	cfg, ok, err := a.WebDAVConfig()
	if err != nil || !ok || strings.TrimSpace(cfg.RemoteURL) == "" {
		return
	}
	go func() {
		_, _ = a.TriggerSync(context.Background())
	}()
}
