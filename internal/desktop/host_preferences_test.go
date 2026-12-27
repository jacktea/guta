package desktop_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/desktop"
)

type prefsFakeRuntime struct {
	*fakeEditorRuntime
	mu      sync.Mutex
	updates []desktop.HostPreferences
	ch      chan desktop.HostPreferences
}

func newPrefsFakeRuntime() *prefsFakeRuntime {
	return &prefsFakeRuntime{
		fakeEditorRuntime: &fakeEditorRuntime{},
		ch:                make(chan desktop.HostPreferences, 8),
	}
}

func (r *prefsFakeRuntime) ApplyHostPreferences(_ context.Context, prefs desktop.HostPreferences) error {
	r.mu.Lock()
	r.updates = append(r.updates, prefs)
	r.mu.Unlock()
	select {
	case r.ch <- prefs:
	default:
	}
	return nil
}

func TestHostBridgeAndShellPushHostPreferences(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := newPrefsFakeRuntime()
	state.SetPluginRuntime(rt)
	bridge := desktop.NewHostBridge(state, "")

	prefs, err := bridge.GetHostPreferences(ctx)
	if err != nil {
		t.Fatalf("GetHostPreferences: %v", err)
	}
	if prefs.Locale != desktop.LocaleZH || prefs.ThemeMode != desktop.ThemeModeSystem {
		t.Fatalf("default host preferences = %+v", prefs)
	}

	state.SetLocale(desktop.LocaleEN)
	select {
	case got := <-rt.ch:
		if got.Locale != desktop.LocaleEN || got.ThemeMode != desktop.ThemeModeSystem {
			t.Fatalf("locale update pushed = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for locale preference push")
	}
	prefs, err = bridge.GetHostPreferences(ctx)
	if err != nil || prefs.Locale != desktop.LocaleEN || prefs.ThemeMode != desktop.ThemeModeSystem {
		t.Fatalf("host preferences after locale = %+v err=%v", prefs, err)
	}

	state.SetThemeMode(desktop.ThemeModeDark)
	select {
	case got := <-rt.ch:
		if got.Locale != desktop.LocaleEN || got.ThemeMode != desktop.ThemeModeDark {
			t.Fatalf("theme update pushed = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for theme preference push")
	}
	prefs, err = bridge.GetHostPreferences(ctx)
	if err != nil || prefs.Locale != desktop.LocaleEN || prefs.ThemeMode != desktop.ThemeModeDark {
		t.Fatalf("host preferences after theme = %+v err=%v", prefs, err)
	}
}
