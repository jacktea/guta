package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/agent"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/llm"
	"github.com/jacktea/gota/internal/mcp"
	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
)

type fakeUI struct {
	mu               sync.Mutex
	editorNode       *vault.Node
	openedDocumentID string
	openProposalID   string
}

func (f *fakeUI) PrepareDocumentApply(context.Context, string) error { return nil }
func (f *fakeUI) ApplyDocument(_ context.Context, node *vault.Node) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if node != nil {
		cp := *node
		f.editorNode = &cp
	}
	return true, nil
}
func (f *fakeUI) OpenDocument(_ context.Context, docID, _ string) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openedDocumentID = docID
	return map[string]any{"opened": true, "doc_id": docID}, nil
}
func (f *fakeUI) OpenDiff(_ context.Context, proposalID string) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openProposalID = proposalID
	return map[string]any{"proposal_id": proposalID, "merge_open": true}, nil
}
func (f *fakeUI) currentEditorNode() *vault.Node {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.editorNode == nil {
		return nil
	}
	cp := *f.editorNode
	return &cp
}
func (f *fakeUI) currentOpenedDocument() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.openedDocumentID
}
func (f *fakeUI) currentDiffProposal() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.openProposalID
}

type staticContext struct {
	docID    string
	blockIDs []string
}

func (c staticContext) ActiveDocumentContext() (string, []string) {
	return c.docID, append([]string{}, c.blockIDs...)
}

type agentFixture struct {
	t          *testing.T
	ctx        context.Context
	app        *app.App
	registry   *mcp.Registry
	ui         *fakeUI
	secrets    *secretstore.MemoryStore
	settings   string
	service    *agent.Service
	doc        *vault.Node
	otherDoc   *vault.Node
	vaultRoot  string
	settingsRD string
}

func newAgentFixture(t *testing.T, ctxProvider agent.ContextProvider) *agentFixture {
	t.Helper()
	ctx := context.Background()
	a := app.New()
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := a.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := a.CreateDocument(ctx, nil, "Alpha Doc", agentTestDoc("p1", "Original body"))
	if err != nil {
		t.Fatalf("CreateDocument doc: %v", err)
	}
	other, err := a.CreateDocument(ctx, nil, "Beta Doc", agentTestDoc("b1", "Gota knowledge"))
	if err != nil {
		t.Fatalf("CreateDocument other: %v", err)
	}
	if err := a.RebuildIndex(ctx); err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	ui := &fakeUI{}
	reg := mcp.NewRegistry()
	if err := mcp.RegisterCoreTools(reg, a, ui); err != nil {
		t.Fatalf("RegisterCoreTools: %v", err)
	}
	secrets := secretstore.NewMemoryStore()
	settingsDir := t.TempDir()
	settingsPath := filepath.Join(settingsDir, "ai-settings.json")
	svc, err := agent.NewService(agent.Options{
		App:             a,
		Registry:        reg,
		UI:              ui,
		SecretStore:     secrets,
		SettingsPath:    settingsPath,
		ContextProvider: ctxProvider,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return &agentFixture{
		t:          t,
		ctx:        ctx,
		app:        a,
		registry:   reg,
		ui:         ui,
		secrets:    secrets,
		settings:   settingsPath,
		service:    svc,
		doc:        doc,
		otherDoc:   other,
		vaultRoot:  root,
		settingsRD: settingsDir,
	}
}

func agentTestDoc(blockID, text string) map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"id":   blockID,
				"content": []any{
					map[string]any{"type": "text", "text": text},
				},
			},
		},
	}
}

func kdocFirstText(t *testing.T, a *app.App, node *vault.Node) string {
	t.Helper()
	if node == nil {
		return ""
	}
	doc, err := a.ReadNodeKDoc(node)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(%s): %v", node.ID, err)
	}
	paras, _ := doc["content"].([]any)
	if len(paras) == 0 {
		return ""
	}
	para, _ := paras[0].(map[string]any)
	content, _ := para["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

func sseData(w http.ResponseWriter, flusher http.Flusher, payload any) {
	raw, _ := json.Marshal(payload)
	_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func sseAnthropic(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	raw, _ := json.Marshal(payload)
	_, _ = io.WriteString(w, "event: "+event+"\ndata: "+string(raw)+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func TestServiceProviderSettingsSecretStoreAndPersistence(t *testing.T) {
	f := newAgentFixture(t, nil)
	cfg, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID:          "prov-openai",
		Name:        "My OpenAI",
		Type:        llm.ProviderOpenAICompatible,
		BaseURL:     "http://127.0.0.1:11434/v1",
		Model:       "qwen2.5",
		Temperature: 0.15,
		MaxTokens:   512,
	}, "sk-very-secret-12345")
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	if cfg.SecretRef != llm.SecretRefForProvider("prov-openai") {
		t.Fatalf("SecretRef = %q", cfg.SecretRef)
	}
	val, ok, err := f.secrets.Get(f.ctx, cfg.SecretRef)
	if err != nil || !ok || val != "sk-very-secret-12345" {
		t.Fatalf("secret store Get = (%q,%v,%v)", val, ok, err)
	}
	snap := f.service.Snapshot()
	if len(snap.Providers) != 1 || snap.ActiveProviderID != "prov-openai" {
		t.Fatalf("snapshot providers = %+v", snap)
	}

	// Secret must never appear in settings files on disk.
	raw, err := os.ReadFile(f.settings)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if strings.Contains(string(raw), "sk-very-secret-12345") || strings.Contains(string(raw), "api_key") {
		t.Fatalf("secret leaked into settings JSON: %s", raw)
	}
	err = filepath.Walk(f.settingsRD, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info == nil || info.IsDir() {
			return walkErr
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(data), "sk-very-secret-12345") {
			t.Fatalf("secret leaked into file %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk settings dir: %v", err)
	}

	// Editing the provider with an empty API key preserves the stored secret.
	cfg.Model = "qwen2.5:latest"
	if _, err := f.service.UpsertProvider(f.ctx, cfg, ""); err != nil {
		t.Fatalf("UpsertProvider edit: %v", err)
	}
	if val, ok, _ := f.secrets.Get(f.ctx, cfg.SecretRef); !ok || val != "sk-very-secret-12345" {
		t.Fatalf("secret lost after edit: %q %v", val, ok)
	}

	// Add Anthropic provider, switch active, enable auto-apply.
	anth, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID:      "prov-anth",
		Name:    "Claude",
		Type:    llm.ProviderAnthropic,
		Model:   "claude-sonnet-4-5",
		BaseURL: "http://127.0.0.1:9999",
	}, "sk-ant-999")
	if err != nil {
		t.Fatalf("UpsertProvider anthropic: %v", err)
	}
	if err := f.service.SetActiveProvider(f.ctx, anth.ID); err != nil {
		t.Fatalf("SetActiveProvider: %v", err)
	}
	if err := f.service.SetAutoApply(f.ctx, true); err != nil {
		t.Fatalf("SetAutoApply: %v", err)
	}
	snap = f.service.Snapshot()
	if snap.ActiveProviderID != "prov-anth" || !snap.AutoApply || len(snap.Providers) != 2 {
		t.Fatalf("snapshot after updates = %+v", snap)
	}

	// A fresh service with the same settings path loads persisted settings.
	svc2, err := agent.NewService(agent.Options{
		App:          f.app,
		Registry:     f.registry,
		UI:           f.ui,
		SecretStore:  f.secrets,
		SettingsPath: f.settings,
	})
	if err != nil {
		t.Fatalf("NewService reload: %v", err)
	}
	snap2 := svc2.Snapshot()
	if snap2.ActiveProviderID != "prov-anth" || !snap2.AutoApply || len(snap2.Providers) != 2 {
		t.Fatalf("reloaded snapshot = %+v", snap2)
	}
	if snap2.Providers[0].Model != "qwen2.5:latest" {
		t.Fatalf("reloaded provider model = %q", snap2.Providers[0].Model)
	}
}

func TestServiceOpenAIMultiRoundContextToolProposeAcceptStale(t *testing.T) {
	f := newAgentFixture(t, staticContext{docID: "", blockIDs: []string{"p1"}})
	// Use explicit context request to verify block IDs and markdown_annotated.
	var mu sync.Mutex
	var requestBodies []map[string]any
	var authHeaders []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		requestBodies = append(requestBodies, body)
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		round := len(requestBodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if round == 1 {
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Let me update. "}}},
			})
			// Model attempts mode=apply; the default policy must force propose.
			argsJSON := `{"doc_id":"` + f.doc.ID + `","base_rev":1,"mode":"apply","ops":[{"op":"replace","target_block_id":"p1","markdown":"AI proposed text"}]}`
			half := len(argsJSON) / 2
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call_patch_1", "type": "function",
						"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON[:half]},
					}},
				}}},
			})
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index":    0,
						"function": map[string]any{"arguments": argsJSON[half:]},
					}},
				}}},
			})
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
				"usage":   map[string]any{"prompt_tokens": 30, "completion_tokens": 12, "total_tokens": 42},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		sseData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Proposal ready for review."}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 80, "completion_tokens": 5, "total_tokens": 85},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	provider, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID:      "prov-openai",
		Name:    "Mock OpenAI",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL + "/v1",
		Model:   "mock-gpt",
	}, "sk-ctx-secret")
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	if provider.ID == "" {
		t.Fatal("missing provider id")
	}

	events := make(chan agent.Event, 64)
	unsub := f.service.Subscribe(func(ev agent.Event) { events <- ev })
	defer unsub()

	res, err := f.service.Send(f.ctx, agent.SendRequest{
		Text:       "Please rewrite the paragraph.",
		DocumentID: f.doc.ID,
		BlockIDs:   []string{"p1"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Context == nil || res.Context.DocID != f.doc.ID || res.Context.Rev != 1 ||
		res.Context.Format != "markdown_annotated" || len(res.Context.BlockIDs) != 1 || res.Context.BlockIDs[0] != "p1" {
		t.Fatalf("Context = %+v", res.Context)
	}
	if !strings.Contains(res.Context.Markdown, "Original body") || !strings.Contains(res.Context.Markdown, "<!-- id=p1 -->") && !strings.Contains(res.Context.Markdown, "id=p1") {
		t.Fatalf("Context markdown did not include annotated block: %q", res.Context.Markdown)
	}
	if res.Assistant.Status != agent.MessageStatusComplete {
		t.Fatalf("assistant status = %q", res.Assistant.Status)
	}
	if res.Assistant.Content != "Let me update. Proposal ready for review." {
		t.Fatalf("assistant content = %q", res.Assistant.Content)
	}
	if len(res.Assistant.ToolCalls) != 1 {
		t.Fatalf("assistant tool cards = %+v", res.Assistant.ToolCalls)
	}
	card := res.Assistant.ToolCalls[0]
	if card.Name != mcp.ToolDocPatchBlocks || card.Status != agent.ToolStatusSucceeded {
		t.Fatalf("tool card = %+v", card)
	}
	if card.Args["mode"] != app.PatchModePropose {
		t.Fatalf("policy did not force propose mode: args=%+v", card.Args)
	}
	if card.Proposal == nil || card.Proposal.Kind != app.ProposalKindPatch || card.Proposal.Status != agent.ProposalCardStatusPending {
		t.Fatalf("proposal card = %+v", card.Proposal)
	}
	if card.Proposal.ID == "" || card.Proposal.DocID != f.doc.ID {
		t.Fatalf("proposal card fields = %+v", card.Proposal)
	}
	for _, action := range []string{agent.ProposalActionOpenDiff, agent.ProposalActionAccept, agent.ProposalActionReject} {
		found := false
		for _, a := range card.Proposal.Actions {
			if a == action {
				found = true
			}
		}
		if !found {
			t.Fatalf("proposal actions %v missing %q", card.Proposal.Actions, action)
		}
	}
	if card.ArgsSummary == "" || card.ResultSummary == "" {
		t.Fatalf("missing summaries: args=%q result=%q", card.ArgsSummary, card.ResultSummary)
	}

	// Verify request 1 contained injected context and the shared MCP tools.
	mu.Lock()
	if len(requestBodies) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 LLM rounds, got %d", len(requestBodies))
	}
	body1 := requestBodies[0]
	body2 := requestBodies[1]
	auth1 := authHeaders[0]
	mu.Unlock()
	if auth1 != "Bearer sk-ctx-secret" {
		t.Fatalf("Authorization = %q", auth1)
	}
	msgs, _ := body1["messages"].([]any)
	if len(msgs) < 2 {
		t.Fatalf("request 1 messages = %v", body1["messages"])
	}
	userContent, _ := msgs[1].(map[string]any)["content"].(string)
	for _, want := range []string{f.doc.ID, "rev: 1", "p1", "Original body", "markdown_annotated", "Please rewrite the paragraph."} {
		if !strings.Contains(userContent, want) {
			t.Fatalf("injected context missing %q:\n%s", want, userContent)
		}
	}
	tools, _ := body1["tools"].([]any)
	toolNames := map[string]bool{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		fn := tool["function"].(map[string]any)
		toolNames[fn["name"].(string)] = true
	}
	for _, name := range []string{mcp.ToolVaultSearch, mcp.ToolDocRead, mcp.ToolDocPatchBlocks, mcp.ToolDocUpdateMeta, mcp.ToolProposalList} {
		if !toolNames[name] {
			t.Fatalf("request tools missing %q: %v", name, toolNames)
		}
	}
	// Verify request 2 fed the tool result (including proposal id) back to the model.
	msgs2, _ := body2["messages"].([]any)
	foundToolResult := false
	for _, raw := range msgs2 {
		m := raw.(map[string]any)
		if m["role"] == "tool" {
			foundToolResult = true
			if m["tool_call_id"] != "call_patch_1" {
				t.Fatalf("tool result id = %v", m["tool_call_id"])
			}
			content, _ := m["content"].(string)
			if !strings.Contains(content, card.Proposal.ID) || !strings.Contains(content, "propose") {
				t.Fatalf("tool result did not contain proposal summary: %s", content)
			}
		}
	}
	if !foundToolResult {
		t.Fatalf("request 2 missing tool result: %v", msgs2)
	}

	// Default propose boundary: document untouched and proposal listed.
	props, err := f.app.ListProposals(f.ctx)
	if err != nil || len(props) != 1 || props[0].ID != card.Proposal.ID {
		t.Fatalf("ListProposals = %+v err=%v", props, err)
	}
	nodeAfter, _ := f.app.GetNode(f.ctx, f.doc.ID)
	if kdocFirstText(t, f.app, nodeAfter) != "Original body" || nodeAfter.Rev != 1 {
		t.Fatalf("propose modified document: %q rev=%d", kdocFirstText(t, f.app, nodeAfter), nodeAfter.Rev)
	}

	// Event stream covers start/append/tool/finish.
	var seen []agent.EventType
	for {
		select {
		case ev := <-events:
			seen = append(seen, ev.Type)
			continue
		default:
		}
		break
	}
	hasEvent := func(t agent.EventType) bool {
		for _, e := range seen {
			if e == t {
				return true
			}
		}
		return false
	}
	for _, want := range []agent.EventType{agent.EventAssistantStart, agent.EventAssistantAppend, agent.EventToolStart, agent.EventToolFinish, agent.EventAssistantFinish} {
		if !hasEvent(want) {
			t.Fatalf("events missing %q: %v", want, seen)
		}
	}

	// Quick accept applies the proposal and updates the chat card.
	acceptRes, err := f.service.AcceptProposal(f.ctx, card.Proposal.ID)
	if err != nil {
		t.Fatalf("AcceptProposal: %v", err)
	}
	if acceptRes.Status != "accepted" || acceptRes.Rev != 2 {
		t.Fatalf("accept result = %+v", acceptRes)
	}
	nodeAccepted, _ := f.app.GetNode(f.ctx, f.doc.ID)
	if kdocFirstText(t, f.app, nodeAccepted) != "AI proposed text" {
		t.Fatalf("accepted doc text = %q", kdocFirstText(t, f.app, nodeAccepted))
	}
	props, _ = f.app.ListProposals(f.ctx)
	if len(props) != 0 {
		t.Fatalf("proposal not cleared after accept: %+v", props)
	}
	snap := f.service.Snapshot()
	if len(snap.Messages) == 0 {
		t.Fatal("no messages in snapshot")
	}
	last := snap.Messages[len(snap.Messages)-1]
	if last.Role != agent.RoleAssistant || len(last.ToolCalls) == 0 || last.ToolCalls[0].Proposal.Status != agent.ProposalCardStatusAccepted {
		t.Fatalf("proposal card status after accept = %+v", last.ToolCalls)
	}
	if applied := f.ui.currentEditorNode(); applied == nil || applied.ID != f.doc.ID || applied.Rev != 2 || kdocFirstText(t, f.app, applied) != "AI proposed text" {
		t.Fatalf("UI editor document after accept = %+v", applied)
	}

}

func TestServiceStaleProposalAcceptOpensDiffAndRejectClearsProposal(t *testing.T) {
	f := newAgentFixture(t, nil)
	var mu sync.Mutex
	round := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		round++
		n := round
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			argsJSON := `{"doc_id":"` + f.doc.ID + `","base_rev":1,"mode":"apply","ops":[{"op":"replace","target_block_id":"p1","markdown":"Stale target"}]}`
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call_stale_1", "type": "function",
						"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON},
					}},
				}}},
			})
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		sseData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Proposed."}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID: "prov-stale", Name: "Stale OpenAI", Type: llm.ProviderOpenAICompatible,
		BaseURL: srv.URL + "/v1", Model: "mock",
	}, "sk-stale"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	res, err := f.service.Send(f.ctx, agent.SendRequest{Text: "rewrite", AttachDocument: boolPtr(false)})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(res.Assistant.ToolCalls) != 1 || res.Assistant.ToolCalls[0].Proposal == nil {
		t.Fatalf("tool cards = %+v", res.Assistant.ToolCalls)
	}
	proposalID := res.Assistant.ToolCalls[0].Proposal.ID

	// User edits the document after the proposal was created -> base_rev becomes stale.
	if _, err := f.app.UpdateDocument(f.ctx, f.doc.ID, agentTestDoc("p1", "Latest human edit")); err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}
	staleRes, err := f.service.AcceptProposal(f.ctx, proposalID)
	if err != nil {
		t.Fatalf("AcceptProposal stale: %v", err)
	}
	if staleRes.Status != "stale" || !staleRes.Stale || !staleRes.RequiresMerge {
		t.Fatalf("stale accept result = %+v", staleRes)
	}
	if opened := f.ui.currentDiffProposal(); opened != proposalID {
		t.Fatalf("UI diff view proposal = %q, want %q", opened, proposalID)
	}
	node, _ := f.app.GetNode(f.ctx, f.doc.ID)
	if kdocFirstText(t, f.app, node) != "Latest human edit" {
		t.Fatalf("stale accept must not overwrite local edit: %q", kdocFirstText(t, f.app, node))
	}
	snap := f.service.Snapshot()
	last := snap.Messages[len(snap.Messages)-1]
	card := last.ToolCalls[0]
	if card.Proposal.Status != agent.ProposalCardStatusNeedsMerge || !card.Proposal.Stale {
		t.Fatalf("stale proposal card = %+v", card.Proposal)
	}

	rejectRes, err := f.service.RejectProposal(f.ctx, proposalID)
	if err != nil {
		t.Fatalf("RejectProposal: %v", err)
	}
	if rejectRes.Status != "rejected" {
		t.Fatalf("reject result = %+v", rejectRes)
	}
	props, _ := f.app.ListProposals(f.ctx)
	if len(props) != 0 {
		t.Fatalf("proposal still listed after reject: %+v", props)
	}
	snap = f.service.Snapshot()
	last = snap.Messages[len(snap.Messages)-1]
	if last.ToolCalls[0].Proposal.Status != agent.ProposalCardStatusRejected {
		t.Fatalf("proposal card status after reject = %+v", last.ToolCalls[0].Proposal)
	}
}

func TestServiceAnthropicMultiRoundToolUseToolResultRoundTrip(t *testing.T) {
	f := newAgentFixture(t, nil)
	var mu sync.Mutex
	var bodies []map[string]any
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		headers = append(headers, r.Header.Clone())
		round := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if round == 1 {
			sseAnthropic(w, flusher, "message_start", map[string]any{
				"type": "message_start",
				"message": map[string]any{
					"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-test", "content": []any{},
					"usage": map[string]any{"input_tokens": 22, "output_tokens": 1},
				},
			})
			sseAnthropic(w, flusher, "content_block_start", map[string]any{
				"type": "content_block_start", "index": 0,
				"content_block": map[string]any{"type": "text", "text": ""},
			})
			sseAnthropic(w, flusher, "content_block_delta", map[string]any{
				"type": "content_block_delta", "index": 0,
				"delta": map[string]any{"type": "text_delta", "text": "Searching vault. "},
			})
			sseAnthropic(w, flusher, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
			sseAnthropic(w, flusher, "content_block_start", map[string]any{
				"type": "content_block_start", "index": 1,
				"content_block": map[string]any{"type": "tool_use", "id": "toolu_search_1", "name": "vault_search", "input": map[string]any{}},
			})
			sseAnthropic(w, flusher, "content_block_delta", map[string]any{
				"type": "content_block_delta", "index": 1,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": `{"query":`},
			})
			sseAnthropic(w, flusher, "content_block_delta", map[string]any{
				"type": "content_block_delta", "index": 1,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": `"Gota"}`},
			})
			sseAnthropic(w, flusher, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
			sseAnthropic(w, flusher, "message_delta", map[string]any{
				"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use"},
				"usage": map[string]any{"output_tokens": 10},
			})
			sseAnthropic(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
			return
		}
		sseAnthropic(w, flusher, "message_start", map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id": "msg_2", "type": "message", "role": "assistant", "model": "claude-test", "content": []any{},
				"usage": map[string]any{"input_tokens": 40, "output_tokens": 1},
			},
		})
		sseAnthropic(w, flusher, "content_block_start", map[string]any{
			"type": "content_block_start", "index": 0,
			"content_block": map[string]any{"type": "text", "text": ""},
		})
		sseAnthropic(w, flusher, "content_block_delta", map[string]any{
			"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": "Found the Gota note."},
		})
		sseAnthropic(w, flusher, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		sseAnthropic(w, flusher, "message_delta", map[string]any{
			"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"},
			"usage": map[string]any{"output_tokens": 6},
		})
		sseAnthropic(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
	}))
	defer srv.Close()

	if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID:      "prov-anth",
		Name:    "Mock Anthropic",
		Type:    llm.ProviderAnthropic,
		BaseURL: srv.URL,
		Model:   "claude-test",
	}, "sk-ant-roundtrip"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	res, err := f.service.Send(f.ctx, agent.SendRequest{
		Text:           "Find notes about Gota",
		AttachDocument: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Assistant.Status != agent.MessageStatusComplete {
		t.Fatalf("assistant status = %q error=%q", res.Assistant.Status, res.Assistant.Error)
	}
	if res.Assistant.Content != "Searching vault. Found the Gota note." {
		t.Fatalf("assistant content = %q", res.Assistant.Content)
	}
	if len(res.Assistant.ToolCalls) != 1 || res.Assistant.ToolCalls[0].Name != mcp.ToolVaultSearch ||
		res.Assistant.ToolCalls[0].Status != agent.ToolStatusSucceeded {
		t.Fatalf("tool cards = %+v", res.Assistant.ToolCalls)
	}
	if !strings.Contains(res.Assistant.ToolCalls[0].ResultSummary, "Gota") {
		t.Fatalf("tool result summary = %q", res.Assistant.ToolCalls[0].ResultSummary)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || len(headers) != 2 {
		t.Fatalf("LLM rounds = %d", len(bodies))
	}
	if headers[0].Get("x-api-key") != "sk-ant-roundtrip" || headers[0].Get("anthropic-version") == "" {
		t.Fatalf("anthropic headers = %+v", headers[0])
	}
	msgs2, _ := bodies[1]["messages"].([]any)
	if len(msgs2) != 3 {
		t.Fatalf("round 2 messages = %v", msgs2)
	}
	assistantMsg := msgs2[len(msgs2)-2].(map[string]any)
	if assistantMsg["role"] != "assistant" {
		t.Fatalf("expected assistant before tool result: %v", msgs2)
	}
	blocks, _ := assistantMsg["content"].([]any)
	foundToolUse := false
	for _, raw := range blocks {
		bm := raw.(map[string]any)
		if bm["type"] == "tool_use" && bm["id"] == "toolu_search_1" && bm["name"] == "vault_search" {
			foundToolUse = true
			input, _ := bm["input"].(map[string]any)
			if input["query"] != "Gota" {
				t.Fatalf("tool_use input = %v", bm["input"])
			}
		}
	}
	if !foundToolUse {
		t.Fatalf("round 2 missing tool_use block: %v", blocks)
	}
	toolResultMsg := msgs2[len(msgs2)-1].(map[string]any)
	if toolResultMsg["role"] != "user" {
		t.Fatalf("tool_result must be in user message: %v", toolResultMsg)
	}
	trBlocks, _ := toolResultMsg["content"].([]any)
	if len(trBlocks) == 0 {
		t.Fatalf("missing tool_result blocks: %v", toolResultMsg)
	}
	tr := trBlocks[0].(map[string]any)
	if tr["type"] != "tool_result" || tr["tool_use_id"] != "toolu_search_1" {
		t.Fatalf("tool_result block = %v", tr)
	}
	content, _ := tr["content"].(string)
	if !strings.Contains(content, f.otherDoc.ID) && !strings.Contains(content, "Gota knowledge") {
		t.Fatalf("tool_result content missing search results: %s", content)
	}
}

func TestServiceAutoApplyForcesApplyAndSecretHeaders(t *testing.T) {
	f := newAgentFixture(t, nil)
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		round := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if round == 1 {
			argsJSON := `{"doc_id":"` + f.doc.ID + `","base_rev":1,"mode":"propose","ops":[{"op":"replace","target_block_id":"p1","markdown":"Auto applied text"}]}`
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call_apply_1", "type": "function",
						"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON},
					}},
				}}},
			})
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		sseData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Applied."}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID:      "prov-auto",
		Name:    "Auto OpenAI",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL + "/v1",
		Model:   "mock-gpt",
	}, "sk-auto-secret"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	if err := f.service.SetAutoApply(f.ctx, true); err != nil {
		t.Fatalf("SetAutoApply: %v", err)
	}
	res, err := f.service.Send(f.ctx, agent.SendRequest{Text: "apply update", AttachDocument: boolPtr(false)})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(res.Assistant.ToolCalls) != 1 {
		t.Fatalf("tool cards = %+v", res.Assistant.ToolCalls)
	}
	card := res.Assistant.ToolCalls[0]
	if card.Status != agent.ToolStatusSucceeded || card.Args["mode"] != app.PatchModeApply || card.Proposal != nil {
		t.Fatalf("auto-apply card = %+v", card)
	}
	if card.Result["applied"] != true {
		t.Fatalf("tool result = %+v", card.Result)
	}
	node, err := f.app.GetNode(f.ctx, f.doc.ID)
	if err != nil || node.Rev != 2 || kdocFirstText(t, f.app, node) != "Auto applied text" {
		t.Fatalf("doc after auto-apply = %q rev=%d err=%v", kdocFirstText(t, f.app, node), node.Rev, err)
	}
	if applied := f.ui.currentEditorNode(); applied == nil || applied.ID != f.doc.ID || applied.Rev != 2 || kdocFirstText(t, f.app, applied) != "Auto applied text" {
		t.Fatalf("UI editor document after auto-apply = %+v", applied)
	}
	props, _ := f.app.ListProposals(f.ctx)
	if len(props) != 0 {
		t.Fatalf("auto-apply created proposals: %+v", props)
	}
	mu.Lock()
	defer mu.Unlock()
	msgs, _ := bodies[0]["messages"].([]any)
	userMsg := msgs[len(msgs)-1].(map[string]any)
	if strings.Contains(userMsg["content"].(string), "Current Document Context") {
		t.Fatalf("context should not be attached when disabled: %s", userMsg["content"])
	}
}

func TestServiceAbortCancelsGenerationAndAllowsNextTurn(t *testing.T) {
	f := newAgentFixture(t, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	round := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		round++
		n := round
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}}},
			})
			close(started)
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		sseData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "ok"}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()
	if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
		ID: "prov-abort", Name: "Abort", Type: llm.ProviderOpenAICompatible,
		BaseURL: srv.URL + "/v1", Model: "mock",
	}, "sk-abort"); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	events := make(chan agent.Event, 64)
	f.service.Subscribe(func(ev agent.Event) { events <- ev })

	sendDone := make(chan struct {
		res agent.SendResult
		err error
	}, 1)
	go func() {
		res, err := f.service.Send(f.ctx, agent.SendRequest{Text: "abort me", AttachDocument: boolPtr(false)})
		sendDone <- struct {
			res agent.SendResult
			err error
		}{res, err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("mock LLM server never started streaming")
	}
	// Wait until the assistant append event has been delivered.
waitAppend:
	for {
		select {
		case ev := <-events:
			if ev.Type == agent.EventAssistantAppend && ev.Delta == "partial" {
				break waitAppend
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for assistant append event")
		}
	}
	if !f.service.Snapshot().Generating {
		t.Fatal("snapshot Generating=false while streaming")
	}
	f.service.Stop()
	var outcome struct {
		res agent.SendResult
		err error
	}
	select {
	case outcome = <-sendDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Send did not return after Stop")
	}
	if !errors.Is(outcome.err, context.Canceled) {
		t.Fatalf("Send error = %v, want context.Canceled", outcome.err)
	}
	if !outcome.res.Aborted || outcome.res.Assistant.Status != agent.MessageStatusAborted {
		t.Fatalf("aborted result = %+v", outcome.res)
	}
	snap := f.service.Snapshot()
	if snap.Generating {
		t.Fatal("snapshot still Generating after abort")
	}
	if snap.Error != "" {
		t.Fatalf("abort should not set error status: %q", snap.Error)
	}
	sawAbortedFinish := false
	for {
		select {
		case ev := <-events:
			if ev.Type == agent.EventAssistantFinish && ev.Message != nil && ev.Message.Status == agent.MessageStatusAborted {
				sawAbortedFinish = true
			}
			continue
		default:
		}
		break
	}
	if !sawAbortedFinish {
		t.Fatal("missing assistant_finish event with aborted status")
	}
	close(release)

	// A follow-up turn must still work after abort.
	res2, err := f.service.Send(f.ctx, agent.SendRequest{Text: "second", AttachDocument: boolPtr(false)})
	if err != nil {
		t.Fatalf("Send after abort: %v", err)
	}
	if res2.Assistant.Content != "ok" || res2.Assistant.Status != agent.MessageStatusComplete {
		t.Fatalf("second assistant = %+v", res2.Assistant)
	}
}

func boolPtr(v bool) *bool { return &v }

func newToolThenFinalOpenAIServer(t *testing.T, toolName, argsJSON, finalText string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	round := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		round++
		n := round
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call_1", "type": "function",
						"function": map[string]any{"name": toolName, "arguments": argsJSON},
					}},
				}}},
			})
			sseData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		sseData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": finalText}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
}

func TestServiceDocCreateDirectMetaPolicyAndErrorEvent(t *testing.T) {
	t.Run("doc_create stays direct", func(t *testing.T) {
		f := newAgentFixture(t, nil)
		srv := newToolThenFinalOpenAIServer(t, mcp.ToolDocCreate, `{"title":"AI Created","markdown":"hello from AI"}`, "Created.")
		defer srv.Close()
		if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
			ID: "prov-create", Name: "Mock", Type: llm.ProviderOpenAICompatible, BaseURL: srv.URL + "/v1", Model: "mock",
		}, "sk-create"); err != nil {
			t.Fatalf("UpsertProvider: %v", err)
		}
		res, err := f.service.Send(f.ctx, agent.SendRequest{Text: "create a note", AttachDocument: boolPtr(false)})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if len(res.Assistant.ToolCalls) != 1 || res.Assistant.ToolCalls[0].Status != agent.ToolStatusSucceeded {
			t.Fatalf("tool cards = %+v", res.Assistant.ToolCalls)
		}
		if res.Assistant.ToolCalls[0].Proposal != nil {
			t.Fatalf("doc_create must not create a proposal: %+v", res.Assistant.ToolCalls[0].Proposal)
		}
		props, _ := f.app.ListProposals(f.ctx)
		if len(props) != 0 {
			t.Fatalf("doc_create created proposals: %+v", props)
		}
		matches, err := f.app.ListNodes(f.ctx, vault.ListFilter{})
		if err != nil {
			t.Fatalf("ListNodes: %v", err)
		}
		found := false
		for _, n := range matches {
			if n.Title == "AI Created" {
				found = true
			}
		}
		if !found {
			t.Fatalf("doc_create did not create document: %+v", matches)
		}
	})

	t.Run("doc_update_meta defaults to propose even when model requests apply", func(t *testing.T) {
		f := newAgentFixture(t, nil)
		argsJSON := `{"doc_id":"` + f.doc.ID + `","title":"AI Renamed","mode":"apply"}`
		srv := newToolThenFinalOpenAIServer(t, mcp.ToolDocUpdateMeta, argsJSON, "Metadata proposed.")
		defer srv.Close()
		if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
			ID: "prov-meta", Name: "Mock", Type: llm.ProviderOpenAICompatible, BaseURL: srv.URL + "/v1", Model: "mock",
		}, "sk-meta"); err != nil {
			t.Fatalf("UpsertProvider: %v", err)
		}
		res, err := f.service.Send(f.ctx, agent.SendRequest{Text: "rename it", AttachDocument: boolPtr(false)})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		card := res.Assistant.ToolCalls[0]
		if card.Args["mode"] != app.PatchModePropose || card.Proposal == nil ||
			card.Proposal.Kind != app.ProposalKindMeta || card.Proposal.Status != agent.ProposalCardStatusPending {
			t.Fatalf("meta tool card = %+v proposal=%+v", card, card.Proposal)
		}
		node, _ := f.app.GetNode(f.ctx, f.doc.ID)
		if node.Title != "Alpha Doc" {
			t.Fatalf("meta propose modified title to %q", node.Title)
		}
		props, _ := f.app.ListProposals(f.ctx)
		if len(props) != 1 || props[0].Kind != app.ProposalKindMeta || props[0].ID != card.Proposal.ID {
			t.Fatalf("meta proposals = %+v", props)
		}
		rejectRes, err := f.service.RejectProposal(f.ctx, card.Proposal.ID)
		if err != nil || rejectRes.Status != "rejected" {
			t.Fatalf("RejectProposal = %+v err=%v", rejectRes, err)
		}
		props, _ = f.app.ListProposals(f.ctx)
		if len(props) != 0 {
			t.Fatalf("meta proposal not removed after reject: %+v", props)
		}
	})

	t.Run("stream failure emits assistant_error and leaves a usable service", func(t *testing.T) {
		f := newAgentFixture(t, nil)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"upstream exploded"}}`)
		}))
		defer srv.Close()
		if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
			ID: "prov-err", Name: "Mock", Type: llm.ProviderOpenAICompatible, BaseURL: srv.URL + "/v1", Model: "mock",
		}, "sk-err"); err != nil {
			t.Fatalf("UpsertProvider: %v", err)
		}
		events := make(chan agent.Event, 16)
		f.service.Subscribe(func(ev agent.Event) { events <- ev })
		_, err := f.service.Send(f.ctx, agent.SendRequest{Text: "trigger error", AttachDocument: boolPtr(false)})
		if err == nil || !strings.Contains(err.Error(), "upstream exploded") {
			t.Fatalf("Send error = %v", err)
		}
		snap := f.service.Snapshot()
		if snap.Generating {
			t.Fatal("generating stuck after error")
		}
		if snap.Error == "" || len(snap.Messages) != 2 || snap.Messages[1].Status != agent.MessageStatusError {
			t.Fatalf("error snapshot = %+v", snap)
		}
		sawErrorEvent := false
		for {
			select {
			case ev := <-events:
				if ev.Type == agent.EventAssistantError && ev.Message != nil && ev.Message.Status == agent.MessageStatusError {
					sawErrorEvent = true
				}
				continue
			default:
			}
			break
		}
		if !sawErrorEvent {
			t.Fatal("missing assistant_error event")
		}
	})
}

func TestServiceExcludesAndBlocksUserOnlyProposalResolve(t *testing.T) {
	for _, autoApply := range []bool{false, true} {
		name := "propose-default"
		if autoApply {
			name = "auto-apply"
		}
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t, nil)
			if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
				ID: "prov-policy", Name: "Policy OpenAI", Type: llm.ProviderOpenAICompatible,
				BaseURL: "http://127.0.0.1:1/v1", Model: "mock",
			}, "sk-policy"); err != nil {
				t.Fatalf("UpsertProvider: %v", err)
			}
			if err := f.service.SetAutoApply(f.ctx, autoApply); err != nil {
				t.Fatalf("SetAutoApply: %v", err)
			}
			proposeArgs, _ := json.Marshal(map[string]any{
				"doc_id": f.doc.ID, "base_rev": 1,
				"ops": []any{map[string]any{"op": "replace", "target_block_id": "p1", "markdown": "Pending proposed text"}},
			})
			proposeRes := f.registry.CallJSON(f.ctx, mcp.ToolDocPatchBlocks, proposeArgs)
			if proposeRes.IsError {
				t.Fatalf("propose helper failed: %s", proposeRes.Text())
			}
			proposePayload := proposeRes.Payload.(map[string]any)
			proposal := proposePayload["proposal"].(map[string]any)
			proposalID := proposal["id"].(string)
			if proposalID == "" {
				t.Fatalf("pending proposal missing: %+v", proposePayload)
			}

			var mu sync.Mutex
			var firstBody map[string]any
			round := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				mu.Lock()
				round++
				n := round
				if n == 1 {
					firstBody = body
				}
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				if n == 1 {
					argsJSON := `{"proposal_id":"` + proposalID + `","action":"accept"}`
					sseData(w, flusher, map[string]any{
						"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
							"tool_calls": []any{map[string]any{
								"index": 0, "id": "call_resolve", "type": "function",
								"function": map[string]any{"name": mcp.ToolProposalResolve, "arguments": argsJSON},
							}},
						}}},
					})
					sseData(w, flusher, map[string]any{
						"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
					})
					_, _ = io.WriteString(w, "data: [DONE]\n\n")
					flusher.Flush()
					return
				}
				sseData(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Blocked."}, "finish_reason": "stop"}},
				})
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				flusher.Flush()
			}))
			defer srv.Close()

			// Re-save provider with the mock server URL.
			if _, err := f.service.UpsertProvider(f.ctx, llm.ProviderConfig{
				ID: "prov-policy", Name: "Policy OpenAI", Type: llm.ProviderOpenAICompatible,
				BaseURL: srv.URL + "/v1", Model: "mock",
			}, ""); err != nil {
				t.Fatalf("UpsertProvider server: %v", err)
			}

			res, err := f.service.Send(f.ctx, agent.SendRequest{Text: "accept the proposal", AttachDocument: boolPtr(false)})
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if len(res.Assistant.ToolCalls) != 1 {
				t.Fatalf("tool cards = %+v", res.Assistant.ToolCalls)
			}
			card := res.Assistant.ToolCalls[0]
			if card.Name != mcp.ToolProposalResolve || card.Status != agent.ToolStatusFailed {
				t.Fatalf("blocked tool card = %+v", card)
			}
			if card.Result["code"] != "tool_not_allowed" {
				t.Fatalf("blocked tool result = %+v, want tool_not_allowed", card.Result)
			}
			mu.Lock()
			body := firstBody
			mu.Unlock()
			tools, _ := body["tools"].([]any)
			for _, raw := range tools {
				tool := raw.(map[string]any)
				fn := tool["function"].(map[string]any)
				if fn["name"] == mcp.ToolProposalResolve {
					t.Fatalf("LLM tool list must not expose proposal_resolve")
				}
			}
			props, err := f.app.ListProposals(f.ctx)
			if err != nil || len(props) != 1 || props[0].ID != proposalID || props[0].Status != app.ProposalStatusPending {
				t.Fatalf("proposal was not left pending: %+v err=%v", props, err)
			}
			node, err := f.app.GetNode(f.ctx, f.doc.ID)
			if err != nil || node.Rev != 1 || kdocFirstText(t, f.app, node) != "Original body" {
				t.Fatalf("proposal_resolve bypass modified document: %+v err=%v", node, err)
			}
		})
	}
}
