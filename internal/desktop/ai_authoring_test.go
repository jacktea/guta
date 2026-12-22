package desktop_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/agent"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/llm"
	"github.com/jacktea/gota/internal/secretstore"
)

type authoringFakeRuntime struct {
	fakeEditorRuntime
	mu           sync.Mutex
	events       []agent.AuthoringEvent
	openedAction chan string
}

func (r *authoringFakeRuntime) EmitAiAuthoringEvent(_ context.Context, ev agent.AuthoringEvent) error {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
	return nil
}

func (r *authoringFakeRuntime) OpenDocumentAiModal(_ context.Context, action string) error {
	select {
	case r.openedAction <- action:
	default:
	}
	return nil
}

func TestHostBridgeStartAiAuthoringEmitsEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, chunk := range []string{"# Title\n\n", "Refined body."} {
			raw, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": chunk}}},
			})
			_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	state := desktop.NewShellState(nil)
	state.SetSecretStore(secretstore.NewMemoryStore())
	state.SetAISettingsPath(filepath.Join(t.TempDir(), "ai-settings.json"))
	state.SetAIHTTPClient(srv.Client())
	rt := &authoringFakeRuntime{openedAction: make(chan string, 1)}
	state.SetEditorRuntime(rt)

	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "Test Doc", testDocMap("Hello world"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	if _, err := state.SaveAIProvider(ctx, desktop.AIProviderInput{
		Name:    "Mock",
		Type:    string(llm.ProviderOpenAICompatible),
		BaseURL: srv.URL,
		Model:   "mock-gpt",
		APIKey:  "sk-mock",
	}); err != nil {
		t.Fatalf("SaveAIProvider: %v", err)
	}

	bridge := desktop.NewHostBridge(state, "")
	res, err := bridge.StartAiAuthoring(ctx, agent.AuthoringRequest{
		StreamID:     "bridge-s1",
		Action:       agent.ActionRewrite,
		Scope:        "document",
		SelectedText: "Hello world",
	})
	if err != nil {
		t.Fatalf("StartAiAuthoring: %v", err)
	}
	if res.KdocPreview == nil {
		t.Fatalf("expected kdocPreview in result")
	}

	rt.mu.Lock()
	defer rt.mu.Unlock()
	var sawDelta, sawPreview, sawDone bool
	for _, ev := range rt.events {
		switch ev.Type {
		case "delta":
			sawDelta = true
		case "kdocPreview":
			sawPreview = true
		case "done":
			sawDone = true
		}
	}
	if !sawDelta || !sawPreview || !sawDone {
		t.Fatalf("expected delta+kdocPreview+done emitted to runtime, got %+v", rt.events)
	}

	state.OpenDocumentAiFromUI("polish")
	select {
	case act := <-rt.openedAction:
		if act != "polish" {
			t.Fatalf("expected polish action, got %q", act)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("OpenDocumentAiFromUI did not invoke runtime")
	}
}
