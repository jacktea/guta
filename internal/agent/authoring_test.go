package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/guta/internal/agent"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/llm"
	"github.com/jacktea/guta/internal/secretstore"
)

func newAuthoringFixture(t *testing.T, hc *http.Client) (*agent.Service, *app.App, string) {
	t.Helper()
	ctx := context.Background()
	a := app.New()
	vaultDir := filepath.Join(t.TempDir(), "vault")
	if _, err := a.CreateVault(ctx, vaultDir); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := a.CreateDocument(ctx, nil, "Active Note", map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "p1",
				"content": []any{
					map[string]any{"type": "text", "text": "Current note body."},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument active: %v", err)
	}
	_, err = a.CreateDocument(ctx, nil, "Reference Architecture", map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   "ref-p1",
				"content": []any{
					map[string]any{"type": "text", "text": "WebDAV uses ETag and content hash for conflict detection."},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDocument ref: %v", err)
	}

	svc, err := agent.NewService(agent.Options{
		App:          a,
		SecretStore:  secretstore.NewMemoryStore(),
		SettingsPath: filepath.Join(t.TempDir(), "ai-settings.json"),
		HTTPClient:   hc,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc, a, doc.ID
}

func writeOpenAIAuthoringSSE(w http.ResponseWriter, chunks []string) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	for _, chunk := range chunks {
		raw, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"delta": map[string]any{"content": chunk}},
			},
		})
		_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{
			{"delta": map[string]any{}, "finish_reason": "stop"},
		},
	})
	_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func TestAuthoringStreamsDeltaAndValidatedKdocPreview(t *testing.T) {
	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &seenBody)
		writeOpenAIAuthoringSSE(w, []string{
			"```markdown\n",
			"## 优化后的标题\n\n",
			"润色后的 **正文** 内容。\n",
			"```",
		})
	}))
	defer srv.Close()

	svc, _, docID := newAuthoringFixture(t, srv.Client())
	if _, err := svc.UpsertProvider(context.Background(), llm.ProviderConfig{
		Name:    "Mock",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL,
		Model:   "mock-model",
	}, "sk-test"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}

	var events []agent.AuthoringEvent
	res, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
		StreamID:     "s1",
		DocID:        docID,
		Action:       agent.ActionPolish,
		Scope:        "selection",
		SelectedText: "原文标题和正文",
		Instruction:  "简洁一些",
	}, func(ev agent.AuthoringEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Authoring: %v", err)
	}
	if res.KdocPreview == nil {
		t.Fatalf("expected validated kdocPreview")
	}
	if verdict, issues := kdoc.NewFormal().Validate(res.KdocPreview); verdict != kdoc.VerdictValid {
		t.Fatalf("invalid kdocPreview: %v %+v", verdict, issues)
	}
	if _, hasTools := seenBody["tools"]; hasTools {
		t.Fatalf("direct authoring must not send agent tool definitions")
	}
	var gotDelta, gotPreview, gotDone bool
	for _, ev := range events {
		switch ev.Type {
		case "delta":
			gotDelta = true
		case "kdocPreview":
			gotPreview = true
		case "done":
			gotDone = true
		}
	}
	if !gotDelta || !gotPreview || !gotDone {
		t.Fatalf("missing expected events: delta=%v preview=%v done=%v", gotDelta, gotPreview, gotDone)
	}
}

func TestAuthoringKnowledgeInjectionAndDegradation(t *testing.T) {
	var seenMessages []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		seenMessages = payload.Messages
		writeOpenAIAuthoringSSE(w, []string{"Updated paragraph with WebDAV details."})
	}))
	defer srv.Close()

	svc, _, docID := newAuthoringFixture(t, srv.Client())
	if _, err := svc.UpsertProvider(context.Background(), llm.ProviderConfig{
		Name:    "Mock",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL,
		Model:   "mock-model",
	}, "sk-test"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}

	// 1. Matching local note hit -> citations injected and knowledgeAvailable=true.
	var sawCitations bool
	res, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
		StreamID:            "kb-hit",
		DocID:               docID,
		Action:              agent.ActionExpand,
		Scope:               "selection",
		SelectedText:        "WebDAV conflict detection",
		UseProjectKnowledge: true,
	}, func(ev agent.AuthoringEvent) {
		if ev.Type == "citations" && len(ev.Citations) > 0 {
			sawCitations = true
		}
	})
	if err != nil {
		t.Fatalf("Authoring with knowledge: %v", err)
	}
	if !sawCitations || len(res.Citations) == 0 {
		t.Fatalf("expected FTS5 citations, got %+v", res.Citations)
	}
	if res.ContextMeta == nil || !res.ContextMeta.KnowledgeRequested || !res.ContextMeta.KnowledgeAvailable {
		t.Fatalf("unexpected contextMeta: %+v", res.ContextMeta)
	}
	userPrompt, _ := seenMessages[len(seenMessages)-1]["content"].(string)
	if !strings.Contains(userPrompt, "Reference Architecture") {
		t.Fatalf("expected reference note title in prompt, got: %s", userPrompt)
	}

	// 2. No matching note -> graceful degradation, still succeeds.
	res2, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
		StreamID:            "kb-miss",
		DocID:               docID,
		Action:              agent.ActionPolish,
		Scope:               "selection",
		SelectedText:        "zzzzquantumunknownterm",
		UseProjectKnowledge: true,
	}, nil)
	if err != nil {
		t.Fatalf("Authoring graceful degradation failed: %v", err)
	}
	if res2.ContextMeta == nil || !res2.ContextMeta.KnowledgeRequested || res2.ContextMeta.KnowledgeAvailable {
		t.Fatalf("expected degraded contextMeta, got: %+v", res2.ContextMeta)
	}
}

func TestAuthoringErrorsAndEmptyOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOpenAIAuthoringSSE(w, []string{"   \n  "})
	}))
	defer srv.Close()

	svc, _, docID := newAuthoringFixture(t, srv.Client())

	// No provider configured.
	if _, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
		StreamID: "no-prov",
		Action:   agent.ActionRewrite,
	}, nil); !errors.Is(err, agent.ErrNoProvider) {
		t.Fatalf("expected ErrNoProvider, got %v", err)
	}

	// Invalid action.
	if res, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
		StreamID: "bad-act",
		Action:   "unknown_action",
	}, nil); err == nil || res.Error == nil || res.Error.Code != "invalid_action" {
		t.Fatalf("expected invalid_action error, got res=%+v err=%v", res, err)
	}

	// Empty LLM response fails closed with invalid_kdoc error.
	if _, err := svc.UpsertProvider(context.Background(), llm.ProviderConfig{
		Name:    "Mock",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL,
		Model:   "mock-model",
	}, "sk-test"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	res, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
		StreamID:     "empty",
		DocID:        docID,
		Action:       agent.ActionRewrite,
		SelectedText: "something",
	}, nil)
	if err == nil || res.Error == nil || res.Error.Code != "invalid_kdoc" {
		t.Fatalf("expected invalid_kdoc for empty response, got res=%+v err=%v", res, err)
	}
}

func TestAuthoringCancelByStreamID(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		raw, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "partial "}}},
		})
		_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	svc, _, docID := newAuthoringFixture(t, srv.Client())
	if _, err := svc.UpsertProvider(context.Background(), llm.ProviderConfig{
		Name:    "Mock",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL,
		Model:   "mock-model",
	}, "sk-test"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}

	var mu sync.Mutex
	var gotRes agent.AuthoringResult
	var gotErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		r, err := svc.Authoring(context.Background(), agent.AuthoringRequest{
			StreamID:     "cancel-me",
			DocID:        docID,
			Action:       agent.ActionDraft,
			Instruction:  "long draft",
		}, nil)
		mu.Lock()
		gotRes = r
		gotErr = err
		mu.Unlock()
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("stream did not start in time")
	}
	svc.CancelAuthoring("cancel-me")
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("stream did not abort in time")
	}
	mu.Lock()
	defer mu.Unlock()
	if !errors.Is(gotErr, context.Canceled) || !gotRes.Aborted {
		t.Fatalf("expected context.Canceled + Aborted=true, got res=%+v err=%v", gotRes, gotErr)
	}
}
