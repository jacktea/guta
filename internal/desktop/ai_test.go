package desktop_test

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

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/agent"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/llm"
	"github.com/jacktea/guta/internal/secretstore"
)

type desktopAIFixture struct {
	t            *testing.T
	ctx          context.Context
	state        *desktop.ShellState
	rt           *fakeEditorRuntime
	docID        string
	mem          *secretstore.MemoryStore
	settingsDir  string
	settingsFile string
}

func newDesktopAIFixture2(t *testing.T) *desktopAIFixture {
	t.Helper()
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	mem := secretstore.NewMemoryStore()
	state.SetSecretStore(mem)
	dir := t.TempDir()
	settingsFile := filepath.Join(dir, "ai-settings.json")
	state.SetAISettingsPath(settingsFile)
	rt := &fakeEditorRuntime{}
	state.SetEditorRuntime(rt)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	doc, err := state.CreateDocument(ctx, "", "AI Doc", testDocMap("Original body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := state.OpenTab(ctx, doc.ID); err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	return &desktopAIFixture{
		t:            t,
		ctx:          ctx,
		state:        state,
		rt:           rt,
		docID:        doc.ID,
		mem:          mem,
		settingsDir:  dir,
		settingsFile: settingsFile,
	}
}

func openAIDataSSE(w http.ResponseWriter, flusher http.Flusher, payload any) {
	raw, _ := json.Marshal(payload)
	_, _ = io.WriteString(w, "data: "+string(raw)+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func configureDesktopOpenAI(f *desktopAIFixture, baseURL string, apiKey string) llm.ProviderConfig {
	f.t.Helper()
	cfg, err := f.state.SaveAIProvider(f.ctx, desktop.AIProviderInput{
		Name:        "Mock OpenAI",
		Type:        string(llm.ProviderOpenAICompatible),
		BaseURL:     baseURL,
		Model:       "mock-gpt",
		Temperature: 0.2,
		MaxTokens:   512,
		APIKey:      apiKey,
	})
	if err != nil {
		f.t.Fatalf("SaveAIProvider: %v", err)
	}
	return cfg
}

func assertNoSecretOnDisk(t *testing.T, dir, secret string) {
	t.Helper()
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return err
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "api_key") {
			t.Fatalf("secret leaked into file %s: %s", path, raw)
		}
		return nil
	})
}

func TestDesktopAISidebarProviderSecretContextStreamingAndAbort(t *testing.T) {
	f := newDesktopAIFixture2(t)
	firstDelta := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var bodies []map[string]any
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		openAIDataSSE(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Hello "}}},
		})
		close(firstDelta)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		openAIDataSSE(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "from AI"}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	cfg := configureDesktopOpenAI(f, srv.URL+"/v1", "sk-desktop-secret")
	if cfg.ID == "" || f.state.AIActiveProviderID.Peek() != cfg.ID {
		t.Fatalf("provider active signal = %q cfg=%+v", f.state.AIActiveProviderID.Peek(), cfg)
	}
	providers := f.state.AIProviders.Peek()
	if len(providers) != 1 || providers[0].Model != "mock-gpt" {
		t.Fatalf("providers signal = %+v", providers)
	}
	if val, ok, _ := f.mem.Get(f.ctx, cfg.SecretRef); !ok || val != "sk-desktop-secret" {
		t.Fatalf("secret store = (%q,%v)", val, ok)
	}
	assertNoSecretOnDisk(t, f.settingsDir, "sk-desktop-secret")

	// Selected block IDs are attached as current document context.
	f.state.SetAISelectedBlocks([]string{"p1"})
	done := make(chan struct {
		res agent.SendResult
		err error
	}, 1)
	go func() {
		res, err := f.state.SendAIMessage(f.ctx, "Say hello")
		done <- struct {
			res agent.SendResult
			err error
		}{res, err}
	}()
	select {
	case <-firstDelta:
	case <-time.After(3 * time.Second):
		t.Fatal("mock LLM never started streaming")
	}
	eventually(t, 3*time.Second, "streaming assistant delta in native signals", func() bool {
		if !f.state.AIGenerating.Peek() {
			return false
		}
		msgs := f.state.AIMessages.Peek()
		return len(msgs) == 2 && msgs[1].Status == agent.MessageStatusStreaming && msgs[1].Content == "Hello "
	})
	close(release)
	var out struct {
		res agent.SendResult
		err error
	}
	select {
	case out = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("SendAIMessage did not finish")
	}
	if out.err != nil {
		t.Fatalf("SendAIMessage: %v", out.err)
	}
	if out.res.Assistant.Content != "Hello from AI" || out.res.Context == nil || out.res.Context.DocID != f.docID {
		t.Fatalf("SendResult = %+v", out.res)
	}
	if out.res.Context.Rev != 1 || len(out.res.Context.BlockIDs) != 1 || out.res.Context.BlockIDs[0] != "p1" {
		t.Fatalf("context payload = %+v", out.res.Context)
	}
	if !strings.Contains(out.res.Context.Markdown, "Original body") {
		t.Fatalf("context markdown = %q", out.res.Context.Markdown)
	}
	eventually(t, 2*time.Second, "AIGenerating false and complete message signal", func() bool {
		msgs := f.state.AIMessages.Peek()
		return !f.state.AIGenerating.Peek() && len(msgs) == 2 &&
			msgs[0].Role == agent.RoleUser && msgs[1].Status == agent.MessageStatusComplete &&
			msgs[1].Content == "Hello from AI"
	})
	msgs := f.state.AIMessages.Peek()
	if msgs[0].Context == nil || msgs[0].Context.DocID != f.docID {
		t.Fatalf("user message context signal = %+v", msgs[0])
	}
	mu.Lock()
	if len(bodies) != 1 || auths[0] != "Bearer sk-desktop-secret" {
		mu.Unlock()
		t.Fatalf("requests = %d auth=%v", len(bodies), auths)
	}
	requestMessages, _ := bodies[0]["messages"].([]any)
	mu.Unlock()
	foundContext := false
	for _, raw := range requestMessages {
		m := raw.(map[string]any)
		if c, _ := m["content"].(string); strings.Contains(c, "Original body") && strings.Contains(c, f.docID) && strings.Contains(c, "p1") {
			foundContext = true
		}
	}
	if !foundContext {
		t.Fatalf("LLM request did not include injected document context: %v", requestMessages)
	}

	// Abort generation through ShellState.StopAIGeneration and verify UI state.
	started := make(chan struct{})
	blockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		openAIDataSSE(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}}},
		})
		close(started)
		<-r.Context().Done()
	}))
	defer blockSrv.Close()
	if _, err := f.state.SaveAIProvider(f.ctx, desktop.AIProviderInput{
		ID: cfg.ID, Name: "Abort", Type: string(llm.ProviderOpenAICompatible),
		BaseURL: blockSrv.URL + "/v1", Model: "mock",
	}); err != nil {
		t.Fatalf("SaveAIProvider abort: %v", err)
	}
	abortDone := make(chan error, 1)
	go func() {
		_, err := f.state.SendAIMessage(f.ctx, "abort please")
		abortDone <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("abort server never started")
	}
	eventually(t, 2*time.Second, "partial streaming state", func() bool {
		msgs := f.state.AIMessages.Peek()
		return f.state.AIGenerating.Peek() && len(msgs) == 4 && msgs[3].Content == "partial"
	})
	f.state.StopAIGeneration()
	select {
	case err := <-abortDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("aborted SendAIMessage err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("abort did not return")
	}
	eventually(t, 2*time.Second, "aborted message state", func() bool {
		msgs := f.state.AIMessages.Peek()
		return !f.state.AIGenerating.Peek() && len(msgs) == 4 &&
			msgs[3].Status == agent.MessageStatusAborted
	})
}

func TestDesktopAISelectedBlockContextReachesLLMRequest(t *testing.T) {
	f := newDesktopAIFixture2(t)
	// Replace the fixture body with two blocks so BlockIDFilter can prove only
	// the selected block reaches the model.
	docBody := map[string]any{
		"schema": "kdoc", "version": float64(1), "type": "document",
		"content": []any{
			map[string]any{"type": "paragraph", "id": "p1", "content": []any{map[string]any{"type": "text", "text": "Selected alpha context"}}},
			map[string]any{"type": "paragraph", "id": "p2", "content": []any{map[string]any{"type": "text", "text": "Unselected beta context"}}},
		},
	}
	if _, err := f.state.UpdateDocument(f.ctx, f.docID, docBody); err != nil {
		t.Fatalf("UpdateDocument two-block body: %v", err)
	}
	bridge := desktop.NewHostBridge(f.state, "sample")
	if err := bridge.UpdateEditorSelection(f.ctx, f.docID, []string{"p1"}); err != nil {
		t.Fatalf("UpdateEditorSelection: %v", err)
	}
	if got := f.state.AISelectedBlocks(); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("selected blocks = %v, want [p1]", got)
	}
	if sig := f.state.AISelectedBlockIDs.Peek(); len(sig) != 1 || sig[0] != "p1" {
		t.Fatalf("AISelectedBlockIDs signal = %v, want [p1]", sig)
	}
	// Stale selection events from a non-active document are ignored.
	if err := bridge.UpdateEditorSelection(f.ctx, "some_other_doc", []string{"p2"}); err != nil {
		t.Fatalf("stale UpdateEditorSelection: %v", err)
	}
	if got := f.state.AISelectedBlocks(); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("stale selection overwrote active selection: %v", got)
	}

	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		openAIDataSSE(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Selection summarized."}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()
	configureDesktopOpenAI(f, srv.URL+"/v1", "sk-selection")

	res, err := f.state.SendAIMessage(f.ctx, "summarize selected blocks")
	if err != nil {
		t.Fatalf("SendAIMessage(selected): %v", err)
	}
	if res.Context == nil || len(res.Context.BlockIDs) != 1 || res.Context.BlockIDs[0] != "p1" {
		t.Fatalf("selected context payload = %+v", res.Context)
	}
	if !strings.Contains(res.Context.Markdown, "Selected alpha context") || !strings.Contains(res.Context.Markdown, "id=p1") {
		t.Fatalf("selected context markdown missing selected block: %q", res.Context.Markdown)
	}
	if strings.Contains(res.Context.Markdown, "Unselected beta context") {
		t.Fatalf("selected context markdown leaked unselected block: %q", res.Context.Markdown)
	}
	mu.Lock()
	if len(bodies) != 1 {
		mu.Unlock()
		t.Fatalf("LLM requests = %d, want 1", len(bodies))
	}
	req1 := bodies[0]
	mu.Unlock()
	userContent := lastUserMessageContent(t, req1)
	for _, want := range []string{"selected_block_ids: p1", "Selected alpha context", "id=p1"} {
		if !strings.Contains(userContent, want) {
			t.Fatalf("LLM request missing selected-block context %q:\n%s", want, userContent)
		}
	}
	if strings.Contains(userContent, "Unselected beta context") {
		t.Fatalf("LLM request leaked unselected block context:\n%s", userContent)
	}

	// Turning off the selected-block toggle falls back to the whole document.
	if err := bridge.SetAIAttachSelection(f.ctx, false); err != nil {
		t.Fatalf("SetAIAttachSelection(false): %v", err)
	}
	resWhole, err := f.state.SendAIMessage(f.ctx, "summarize whole doc")
	if err != nil {
		t.Fatalf("SendAIMessage(whole): %v", err)
	}
	if resWhole.Context == nil || len(resWhole.Context.BlockIDs) != 0 {
		t.Fatalf("whole-doc context payload = %+v", resWhole.Context)
	}
	if !strings.Contains(resWhole.Context.Markdown, "Selected alpha context") || !strings.Contains(resWhole.Context.Markdown, "Unselected beta context") {
		t.Fatalf("whole-doc context markdown = %q", resWhole.Context.Markdown)
	}
	mu.Lock()
	if len(bodies) != 2 {
		mu.Unlock()
		t.Fatalf("LLM requests = %d, want 2", len(bodies))
	}
	req2 := bodies[1]
	mu.Unlock()
	userContent2 := lastUserMessageContent(t, req2)
	if !strings.Contains(userContent2, "Unselected beta context") || strings.Contains(userContent2, "selected_block_ids:") {
		t.Fatalf("whole-doc LLM request unexpected:\n%s", userContent2)
	}
}

func lastUserMessageContent(t *testing.T, body map[string]any) string {
	t.Helper()
	msgs, _ := body["messages"].([]any)
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m != nil && m["role"] == "user" {
			text, _ := m["content"].(string)
			return text
		}
	}
	t.Fatalf("request missing user message: %v", body["messages"])
	return ""
}

func TestDesktopAIProposalQuickActionsStaleAndAutoApplyUndo(t *testing.T) {
	t.Run("default propose boundary quick reject accept and stale merge", func(t *testing.T) {
		f := newDesktopAIFixture2(t)
		var mu sync.Mutex
		round := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			round++
			n := round
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			if n%2 == 1 {
				target := "First proposal text"
				if n >= 3 {
					target = "Accepted proposal text"
				}
				argsJSON := `{"doc_id":"` + f.docID + `","base_rev":1,"mode":"apply","ops":[{"op":"replace","target_block_id":"p1","markdown":"` + target + `"}]}`
				openAIDataSSE(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "call_patch", "type": "function",
							"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON},
						}},
					}}},
				})
				openAIDataSSE(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
				})
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				flusher.Flush()
				return
			}
			openAIDataSSE(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Proposal ready."}, "finish_reason": "stop"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
		}))
		defer srv.Close()
		configureDesktopOpenAI(f, srv.URL+"/v1", "sk-propose")

		res, err := f.state.SendAIMessage(f.ctx, "rewrite paragraph")
		if err != nil {
			t.Fatalf("SendAIMessage: %v", err)
		}
		if len(res.Assistant.ToolCalls) != 1 || res.Assistant.ToolCalls[0].Proposal == nil {
			t.Fatalf("assistant cards = %+v", res.Assistant.ToolCalls)
		}
		card := res.Assistant.ToolCalls[0]
		if card.Args["mode"] != app.PatchModePropose {
			t.Fatalf("model requested apply but policy forced %v", card.Args["mode"])
		}
		proposalID := card.Proposal.ID
		node, _ := f.state.App().GetNode(f.ctx, f.docID)
		nodeKdoc := readDesktopNodeKDoc(t, f.state.App().ActiveVault(), node)
		if node.Rev != 1 || kdocTextForTest(nodeKdoc, "p1") != "Original body" {
			t.Fatalf("propose mode modified doc: rev=%d text=%q", node.Rev, kdocTextForTest(nodeKdoc, "p1"))
		}
		props, _ := f.state.App().ListProposals(f.ctx)
		if len(props) != 1 || props[0].ID != proposalID {
			t.Fatalf("proposals = %+v", props)
		}

		// Quick action: open diff review.
		info, err := f.state.OpenAIProposalDiff(f.ctx, proposalID)
		if err != nil {
			t.Fatalf("OpenAIProposalDiff: %v", err)
		}
		if info["proposal_id"] != proposalID || !f.state.ProposalDiffOpen.Peek() {
			t.Fatalf("open diff info=%v panelOpen=%v", info, f.state.ProposalDiffOpen.Peek())
		}
		if panel := f.state.ProposalMergePanel.Peek(); panel == nil || panel.ProposalID != proposalID {
			t.Fatalf("proposal merge panel = %+v", panel)
		}

		// Quick action: reject removes proposal and leaves document untouched.
		rejectRes, err := f.state.RejectAIProposal(f.ctx, proposalID)
		if err != nil {
			t.Fatalf("RejectAIProposal: %v", err)
		}
		if rejectRes.Status != "rejected" {
			t.Fatalf("reject result = %+v", rejectRes)
		}
		props, _ = f.state.App().ListProposals(f.ctx)
		if len(props) != 0 {
			t.Fatalf("proposal still listed: %+v", props)
		}
		lastMsg := f.state.AIMessages.Peek()[len(f.state.AIMessages.Peek())-1]
		if lastMsg.ToolCalls[0].Proposal.Status != agent.ProposalCardStatusRejected {
			t.Fatalf("card after reject = %+v", lastMsg.ToolCalls[0].Proposal)
		}

		// Second propose + quick accept applies and hot-updates active editor with undo.
		res2, err := f.state.SendAIMessage(f.ctx, "rewrite again")
		if err != nil {
			t.Fatalf("SendAIMessage 2: %v", err)
		}
		pid2 := res2.Assistant.ToolCalls[0].Proposal.ID
		acceptRes, err := f.state.AcceptAIProposal(f.ctx, pid2)
		if err != nil {
			t.Fatalf("AcceptAIProposal: %v", err)
		}
		if acceptRes.Status != "accepted" || acceptRes.Rev != 2 {
			t.Fatalf("accept result = %+v", acceptRes)
		}
		node, _ = f.state.App().GetNode(f.ctx, f.docID)
		nodeKdoc = readDesktopNodeKDoc(t, f.state.App().ActiveVault(), node)
		if node.Rev != 2 || kdocTextForTest(nodeKdoc, "p1") != "Accepted proposal text" {
			t.Fatalf("doc after accept = rev=%d text=%q", node.Rev, kdocTextForTest(nodeKdoc, "p1"))
		}
		applied := f.rt.activeDocument()
		if applied.Replace == nil || !applied.Replace.AddToHistory || !applied.Replace.PreserveSelection || applied.Replace.EmitUpdate {
			t.Fatalf("accept apply replace options = %+v", applied.Replace)
		}
		messages := f.state.AIMessages.Peek()
		lastMsg = messages[len(messages)-1]
		if lastMsg.ToolCalls[0].Proposal.Status != agent.ProposalCardStatusAccepted {
			t.Fatalf("card after accept = %+v", lastMsg.ToolCalls[0].Proposal)
		}
	})

	t.Run("stale proposal accept opens merge and never overwrites human edit", func(t *testing.T) {
		f := newDesktopAIFixture2(t)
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
				argsJSON := `{"doc_id":"` + f.docID + `","base_rev":1,"ops":[{"op":"replace","target_block_id":"p1","markdown":"Stale proposal"}]}`
				openAIDataSSE(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "call_stale", "type": "function",
							"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON},
						}},
					}}},
				})
				openAIDataSSE(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
				})
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				flusher.Flush()
				return
			}
			openAIDataSSE(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Stale ready."}, "finish_reason": "stop"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
		}))
		defer srv.Close()
		configureDesktopOpenAI(f, srv.URL+"/v1", "sk-stale")
		res, err := f.state.SendAIMessage(f.ctx, "edit")
		if err != nil {
			t.Fatalf("SendAIMessage: %v", err)
		}
		pid := res.Assistant.ToolCalls[0].Proposal.ID
		// User keeps editing: rev bumps to 2.
		if _, err := f.state.UpdateDocument(f.ctx, f.docID, testDocMapFor("p1", "Human latest edit")); err != nil {
			t.Fatalf("UpdateDocument: %v", err)
		}
		staleRes, err := f.state.AcceptAIProposal(f.ctx, pid)
		if err != nil {
			t.Fatalf("AcceptAIProposal stale: %v", err)
		}
		if staleRes.Status != "stale" || !staleRes.Stale || !staleRes.RequiresMerge {
			t.Fatalf("stale result = %+v", staleRes)
		}
		if !f.state.ProposalDiffOpen.Peek() {
			t.Fatalf("stale accept did not open proposal diff")
		}
		panel := f.state.ProposalMergePanel.Peek()
		if panel == nil || panel.ProposalID != pid || !panel.Stale || panel.CurrentRev != 2 {
			t.Fatalf("stale proposal merge panel = %+v", panel)
		}
		node, _ := f.state.App().GetNode(f.ctx, f.docID)
		nodeKdoc := readDesktopNodeKDoc(t, f.state.App().ActiveVault(), node)
		if kdocTextForTest(nodeKdoc, "p1") != "Human latest edit" || node.Rev != 2 {
			t.Fatalf("stale accept overwrote doc: rev=%d text=%q", node.Rev, kdocTextForTest(nodeKdoc, "p1"))
		}
		msgs := f.state.AIMessages.Peek()
		pcard := msgs[len(msgs)-1].ToolCalls[0].Proposal
		if pcard.Status != agent.ProposalCardStatusNeedsMerge || !pcard.Stale {
			t.Fatalf("stale proposal card = %+v", pcard)
		}
	})

	t.Run("auto-apply uses apply and active editor gets addToHistory undo contract", func(t *testing.T) {
		f := newDesktopAIFixture2(t)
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
				argsJSON := `{"doc_id":"` + f.docID + `","base_rev":1,"mode":"propose","ops":[{"op":"replace","target_block_id":"p1","markdown":"Auto applied text"}]}`
				openAIDataSSE(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "call_auto", "type": "function",
							"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON},
						}},
					}}},
				})
				openAIDataSSE(w, flusher, map[string]any{
					"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
				})
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				flusher.Flush()
				return
			}
			openAIDataSSE(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Applied."}, "finish_reason": "stop"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
		}))
		defer srv.Close()
		configureDesktopOpenAI(f, srv.URL+"/v1", "sk-auto")
		if err := f.state.SetAIAutoApply(f.ctx, true); err != nil {
			t.Fatalf("SetAIAutoApply: %v", err)
		}
		if !f.state.AIAutoApply.Peek() {
			t.Fatal("AIAutoApply signal not updated")
		}
		res, err := f.state.SendAIMessage(f.ctx, "auto update")
		if err != nil {
			t.Fatalf("SendAIMessage: %v", err)
		}
		card := res.Assistant.ToolCalls[0]
		if card.Args["mode"] != app.PatchModeApply || card.Result["applied"] != true || card.Proposal != nil {
			t.Fatalf("auto-apply card = %+v", card)
		}
		node, _ := f.state.App().GetNode(f.ctx, f.docID)
		nodeKdoc := readDesktopNodeKDoc(t, f.state.App().ActiveVault(), node)
		if node.Rev != 2 || kdocTextForTest(nodeKdoc, "p1") != "Auto applied text" {
			t.Fatalf("auto-applied doc rev=%d text=%q", node.Rev, kdocTextForTest(nodeKdoc, "p1"))
		}
		applied := f.rt.activeDocument()
		if applied.DocID != f.docID || applied.Replace == nil {
			t.Fatalf("fake editor not updated: %+v", applied)
		}
		if !applied.Replace.AddToHistory || !applied.Replace.PreserveSelection || applied.Replace.EmitUpdate {
			t.Fatalf("auto-apply replace options = %+v", applied.Replace)
		}
		props, _ := f.state.App().ListProposals(f.ctx)
		if len(props) != 0 {
			t.Fatalf("auto-apply created proposals: %+v", props)
		}
	})
}

func TestDesktopAISidebarNativeUIModelAndHostBridge(t *testing.T) {
	f := newDesktopAIFixture2(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		openAIDataSSE(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "UI reply"}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()
	configureDesktopOpenAI(f, srv.URL+"/v1", "sk-ui")
	bridge := desktop.NewHostBridge(f.state, "sample")

	providers, err := bridge.GetAIProviders(f.ctx)
	if err != nil || len(providers) != 1 || providers[0].Model != "mock-gpt" {
		t.Fatalf("GetAIProviders = %+v err=%v", providers, err)
	}
	if err := bridge.SetAISelectedBlocks(f.ctx, []string{"p1"}); err != nil {
		t.Fatalf("SetAISelectedBlocks: %v", err)
	}
	if got := f.state.AISelectedBlocks(); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("selected blocks = %v", got)
	}
	if sig := f.state.AISelectedBlockIDs.Peek(); len(sig) != 1 || sig[0] != "p1" {
		t.Fatalf("AISelectedBlockIDs signal = %v", sig)
	}
	if err := bridge.SetAIAttachDocument(f.ctx, true); err != nil {
		t.Fatalf("SetAIAttachDocument: %v", err)
	}
	if err := bridge.SetAIAutoApply(f.ctx, false); err != nil {
		t.Fatalf("SetAIAutoApply: %v", err)
	}
	res, err := bridge.SendAIMessage(f.ctx, "Hello from bridge")
	if err != nil {
		t.Fatalf("bridge.SendAIMessage: %v", err)
	}
	if res.Assistant.Content != "UI reply" || res.Context == nil || res.Context.DocID != f.docID {
		t.Fatalf("bridge send result = %+v", res)
	}
	snap, err := bridge.GetAISnapshot(f.ctx)
	if err != nil || len(snap.Messages) != 2 || snap.Generating {
		t.Fatalf("GetAISnapshot = %+v err=%v", snap, err)
	}

	// Native right sidebar UI rendered via ShellView (default locale: zh-CN).
	f.state.AISidebarOpen.Set(true)
	tt := ui.NewTester(desktop.ShellView(f.state), 1280, 800)
	tt.Frame()
	if !tt.HasText("AI 助手") || !tt.HasText("发送") || !tt.HasText("停止") {
		t.Fatalf("AI sidebar controls missing: %v", tt.Texts())
	}
	if !tt.HasText("Hello from bridge") || !tt.HasText("UI reply") {
		t.Fatalf("AI conversation messages missing from native UI: %v", tt.Texts())
	}
	if !tt.HasText("Mock OpenAI") {
		t.Fatalf("provider selector missing: %v", tt.Texts())
	}
	if !tt.HasText("已选 1 块") {
		t.Fatalf("selected block context count not shown in native sidebar: %v", tt.Texts())
	}
	if err := tt.Click("已选 1 块"); err != nil {
		t.Fatalf("Click selection toggle: %v", err)
	}
	tt.Frame()
	if f.state.AIAttachSelection.Peek() {
		t.Fatal("selection toggle did not update signal")
	}
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("Click clear selection: %v", err)
	}
	tt.Frame()
	if len(f.state.AISelectedBlocks()) != 0 {
		t.Fatalf("clear selection did not clear blocks: %v", f.state.AISelectedBlocks())
	}
	if err := tt.Click("当前文档"); err != nil {
		t.Fatalf("Click document context toggle: %v", err)
	}
	tt.Frame()
	if f.state.AIAttachDocument.Peek() {
		t.Fatal("document context toggle did not update signal")
	}
	if err := tt.Click("AI 设置"); err != nil {
		t.Fatalf("Click AI 设置: %v", err)
	}
	tt.Frame()
	if !f.state.SettingsOpen.Peek() || f.state.SettingsTab.Peek() != desktop.SettingsTabAI || !tt.HasText("AI 模型服务设置") {
		t.Fatalf("AI settings tab did not open inside Settings; open=%v tab=%q texts=%v", f.state.SettingsOpen.Peek(), f.state.SettingsTab.Peek(), tt.Texts())
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("Click 关闭: %v", err)
	}
	tt.Frame()
	if f.state.SettingsOpen.Peek() {
		t.Fatal("Settings dialog did not close")
	}

	// Sending from the native UI launches a turn and streams into the message list.
	f.state.AIInput.Set("Native send")
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("Click 发送: %v", err)
	}
	eventually(t, 3*time.Second, "native UI send completes", func() bool {
		tt.Frame()
		msgs := f.state.AIMessages.Peek()
		return len(msgs) == 4 && msgs[3].Content == "UI reply" && !f.state.AIGenerating.Peek()
	})
	if err := bridge.ClearAIConversation(f.ctx); err != nil {
		t.Fatalf("ClearAIConversation: %v", err)
	}
	tt.Frame()
	if len(f.state.AIMessages.Peek()) != 0 {
		t.Fatalf("messages not cleared: %+v", f.state.AIMessages.Peek())
	}
}

// helper used by UI tests to render proposal quick action buttons
func TestDesktopAIProposalCardUIRendersQuickActions(t *testing.T) {
	f := newDesktopAIFixture2(t)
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
			argsJSON := `{"doc_id":"` + f.docID + `","base_rev":1,"ops":[{"op":"replace","target_block_id":"p1","markdown":"UI proposal"}]}`
			openAIDataSSE(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call_ui", "type": "function",
						"function": map[string]any{"name": "doc_patch_blocks", "arguments": argsJSON},
					}},
				}}},
			})
			openAIDataSSE(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		openAIDataSSE(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Review it."}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()
	configureDesktopOpenAI(f, srv.URL+"/v1", "sk-proposal-ui")
	if _, err := f.state.SendAIMessage(f.ctx, "propose change"); err != nil {
		t.Fatalf("SendAIMessage: %v", err)
	}
	f.state.AISidebarOpen.Set(true)
	tt := ui.NewTester(desktop.ShellView(f.state), 1280, 1200)
	tt.Frame()
	for _, label := range []string{"打开 Diff 审阅", "接受", "拒绝"} {
		if !tt.HasText(label) {
			t.Fatalf("proposal quick action %q missing from native UI; texts=%v", label, tt.Texts())
		}
	}
	if err := tt.Click("接受"); err != nil {
		t.Fatalf("Click 接受: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		tt.Frame()
		node, err := f.state.App().GetNode(f.ctx, f.docID)
		var nodeKdoc map[string]any
		if err == nil {
			nodeKdoc = readDesktopNodeKDoc(t, f.state.App().ActiveVault(), node)
		}
		if err == nil && node.Rev == 2 && kdocTextForTest(nodeKdoc, "p1") == "UI proposal" {
			break
		}
		if time.Now().After(deadline) {
			props, _ := f.state.App().ListProposals(f.ctx)
			t.Fatalf("UI accept did not apply proposal: rev=%d text=%q err=%v props=%+v aiErr=%q aiStatus=%q msgs=%+v", node.Rev, kdocTextForTest(nodeKdoc, "p1"), err, props, f.state.AIError.Peek(), f.state.AIStatus.Peek(), f.state.AIMessages.Peek())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func kdocTextForTest(doc map[string]any, _ string) string {
	content, _ := doc["content"].([]any)
	for _, raw := range content {
		block, _ := raw.(map[string]any)
		if block == nil {
			continue
		}
		inline, _ := block["content"].([]any)
		if len(inline) == 0 {
			continue
		}
		if text, _ := inline[0].(map[string]any)["text"].(string); text != "" {
			return text
		}
	}
	return ""
}
