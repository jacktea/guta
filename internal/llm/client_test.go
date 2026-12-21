package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/llm"
)

func sseWrite(w http.ResponseWriter, flusher http.Flusher, payload string) {
	_, _ = io.WriteString(w, payload)
	if flusher != nil {
		flusher.Flush()
	}
}

func TestOpenAICompatibleStreamTextUsageAndAbort(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	var gotPath, gotAuth string

	firstDelta := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		sseWrite(w, flusher, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello \"}}]}\n\n")
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		sseWrite(w, flusher, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Gota\"},\"finish_reason\":\"stop\"}]}\n\n")
		sseWrite(w, flusher, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":2,\"total_tokens\":13}}\n\n")
		sseWrite(w, flusher, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg, err := llm.NormalizeProviderConfig(llm.ProviderConfig{
		ID:          "openai-1",
		Name:        "OpenAI Test",
		Type:        llm.ProviderOpenAICompatible,
		BaseURL:     srv.URL + "/v1",
		Model:       "test-model",
		Temperature: 0.3,
		MaxTokens:   321,
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	client := llm.NewClient(srv.Client())
	var events []llm.StreamEvent
	var muEvents sync.Mutex
	appendEvent := func(ev llm.StreamEvent) {
		muEvents.Lock()
		events = append(events, ev)
		muEvents.Unlock()
	}
	resultCh := make(chan struct {
		res llm.StreamResult
		err error
	}, 1)
	go func() {
		res, err := client.Stream(context.Background(), llm.ChatRequest{
			Provider: cfg,
			APIKey:   "sk-test-openai",
			Messages: []llm.Message{
				{Role: "system", Content: "be helpful"},
				{Role: "user", Content: "hi"},
			},
			Tools: []llm.ToolSpec{{
				Name:        "vault_search",
				Description: "search",
				InputSchema: map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}},
			}},
		}, func(ev llm.StreamEvent) {
			appendEvent(ev)
			if ev.Type == llm.EventTextDelta && ev.Text == "Hello " {
				close(firstDelta)
				<-release
			}
		})
		resultCh <- struct {
			res llm.StreamResult
			err error
		}{res, err}
	}()

	select {
	case <-firstDelta:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first streamed text delta")
	}
	// The first delta must be delivered before the server finishes the stream.
	muEvents.Lock()
	sawEarlyDelta := false
	for _, ev := range events {
		if ev.Type == llm.EventTextDelta && ev.Text == "Hello " {
			sawEarlyDelta = true
		}
		if len(events) > 0 && ev.Type == llm.EventDone {
			t.Fatalf("done event emitted before server finished")
		}
	}
	muEvents.Unlock()
	if !sawEarlyDelta {
		t.Fatal("first text delta was not delivered while stream was open")
	}
	close(release)
	outcome := <-resultCh
	if outcome.err != nil {
		t.Fatalf("Stream error: %v", outcome.err)
	}
	res := outcome.res
	if res.Content != "Hello Gota" {
		t.Fatalf("Content = %q, want %q", res.Content, "Hello Gota")
	}
	if res.Usage.InputTokens != 11 || res.Usage.OutputTokens != 2 || res.Usage.TotalTokens != 13 {
		t.Fatalf("Usage = %+v", res.Usage)
	}
	if res.FinishReason != "stop" {
		t.Fatalf("FinishReason = %q", res.FinishReason)
	}

	mu.Lock()
	if gotPath != "/v1/chat/completions" {
		t.Errorf("request path = %q", gotPath)
	}
	if gotAuth != "Bearer sk-test-openai" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotBody["model"] != "test-model" || gotBody["stream"] != true {
		t.Errorf("request body = %v", gotBody)
	}
	if gotBody["max_tokens"].(float64) != 321 || gotBody["temperature"].(float64) != 0.3 {
		t.Errorf("sampling params = %v", gotBody)
	}
	tools, _ := gotBody["tools"].([]any)
	if len(tools) != 1 {
		t.Errorf("tools = %v", gotBody["tools"])
	}
	messages, _ := gotBody["messages"].([]any)
	if len(messages) != 2 {
		t.Errorf("messages = %v", gotBody["messages"])
	}
	mu.Unlock()

	muEvents.Lock()
	var types []llm.EventType
	for _, ev := range events {
		types = append(types, ev.Type)
	}
	muEvents.Unlock()
	wantPrefix := []llm.EventType{llm.EventStart, llm.EventTextDelta, llm.EventTextDelta, llm.EventUsage, llm.EventDone}
	if len(types) != len(wantPrefix) {
		t.Fatalf("event types = %v, want %v", types, wantPrefix)
	}
	for i := range wantPrefix {
		if types[i] != wantPrefix[i] {
			t.Fatalf("event[%d] = %q, want %q (all=%v)", i, types[i], wantPrefix[i], types)
		}
	}

	// Abort via context cancellation while the server stalls after one delta.
	started := make(chan struct{})
	blockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		sseWrite(w, flusher, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n")
		close(started)
		<-r.Context().Done()
	}))
	defer blockSrv.Close()
	blockCfg := cfg
	blockCfg.BaseURL = blockSrv.URL + "/v1"
	ctx, cancel := context.WithCancel(context.Background())
	abortEvents := make(chan llm.StreamEvent, 16)
	abortDone := make(chan error, 1)
	go func() {
		_, err := llm.NewClient(blockSrv.Client()).Stream(ctx, llm.ChatRequest{
			Provider: blockCfg,
			APIKey:   "sk-test",
			Messages: []llm.Message{{Role: "user", Content: "abort me"}},
		}, func(ev llm.StreamEvent) {
			abortEvents <- ev
		})
		abortDone <- err
	}()
	<-started
	// Wait for the first delta to reach the handler.
	sawPartial := false
	deadline := time.After(3 * time.Second)
waitPartial:
	for {
		select {
		case ev := <-abortEvents:
			if ev.Type == llm.EventTextDelta && ev.Text == "partial" {
				sawPartial = true
				break waitPartial
			}
		case <-deadline:
			t.Fatal("timed out waiting for partial abort delta")
		}
	}
	if !sawPartial {
		t.Fatal("missing partial delta")
	}
	cancel()
	select {
	case err := <-abortDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("aborted Stream error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Stream did not return promptly after context cancel")
	}
}

func TestOpenAICompatibleToolCallsStreamedDeltasAndRoundTrip(t *testing.T) {
	requests := make(chan map[string]any, 4)
	var reqCount int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		reqCount++
		n := reqCount
		mu.Unlock()
		requests <- body

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			chunks := []string{
				`{"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"doc_read","arguments":""}}]}}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"doc_"}}]}}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"id\":\"d1\"}"}}]}}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"vault_search","arguments":"{\"query\":\"x\"}"}}]}}]}`,
				`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":7,"total_tokens":27}}`,
			}
			for _, c := range chunks {
				sseWrite(w, flusher, "data: "+c+"\n\n")
			}
			sseWrite(w, flusher, "data: [DONE]\n\n")
			return
		}
		sseWrite(w, flusher, `data: {"choices":[{"index":0,"delta":{"content":"final answer"},"finish_reason":"stop"}]}`+"\n\n")
		sseWrite(w, flusher, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg, _ := llm.NormalizeProviderConfig(llm.ProviderConfig{
		ID:      "openai-tool",
		Type:    llm.ProviderOpenAICompatible,
		BaseURL: srv.URL + "/v1",
		Model:   "tool-model",
	})
	client := llm.NewClient(srv.Client())
	var toolEventTypes []llm.EventType
	res, err := client.Stream(context.Background(), llm.ChatRequest{
		Provider: cfg,
		APIKey:   "sk-tool",
		Messages: []llm.Message{{Role: "user", Content: "read d1 and search"}},
		Tools:    []llm.ToolSpec{{Name: "doc_read", Description: "read"}, {Name: "vault_search", Description: "search"}},
	}, func(ev llm.StreamEvent) {
		if strings.HasPrefix(string(ev.Type), "tool_call_") {
			toolEventTypes = append(toolEventTypes, ev.Type)
		}
	})
	if err != nil {
		t.Fatalf("Stream 1: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
	if res.ToolCalls[0].ID != "call_1" || res.ToolCalls[0].Name != "doc_read" || res.ToolCalls[0].Arguments != `{"doc_id":"d1"}` {
		t.Fatalf("tool call 0 = %+v", res.ToolCalls[0])
	}
	if res.ToolCalls[1].ID != "call_2" || res.ToolCalls[1].Name != "vault_search" || res.ToolCalls[1].Arguments != `{"query":"x"}` {
		t.Fatalf("tool call 1 = %+v", res.ToolCalls[1])
	}
	if res.FinishReason != "tool_calls" {
		t.Fatalf("FinishReason = %q", res.FinishReason)
	}
	counts := map[llm.EventType]int{}
	for _, typ := range toolEventTypes {
		counts[typ]++
	}
	if counts[llm.EventToolCallStart] != 2 || counts[llm.EventToolCallDone] != 2 || counts[llm.EventToolCallDelta] < 3 {
		t.Fatalf("tool event counts = %v (all=%v)", counts, toolEventTypes)
	}

	// Second round: feed assistant tool_calls + tool results back to the model.
	second := []llm.Message{
		{Role: "user", Content: "read d1 and search"},
		{Role: "assistant", Content: "", ToolCalls: res.ToolCalls},
		{Role: "tool", ToolCallID: "call_1", Name: "doc_read", Content: `{"title":"Doc"}`},
		{Role: "tool", ToolCallID: "call_2", Name: "vault_search", Content: `{"results":[]}`},
	}
	res2, err := client.Stream(context.Background(), llm.ChatRequest{
		Provider: cfg,
		APIKey:   "sk-tool",
		Messages: second,
		Tools:    []llm.ToolSpec{{Name: "doc_read", Description: "read"}},
	}, nil)
	if err != nil {
		t.Fatalf("Stream 2: %v", err)
	}
	if res2.Content != "final answer" {
		t.Fatalf("Content 2 = %q", res2.Content)
	}
	<-requests
	req2 := <-requests
	msgs, _ := req2["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("request 2 messages = %s", mustJSON(req2))
	}
	assistant := msgs[1].(map[string]any)
	tcs, _ := assistant["tool_calls"].([]any)
	if len(tcs) != 2 {
		t.Fatalf("assistant tool_calls not encoded: %v", assistant)
	}
	fn := tcs[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "doc_read" || fn["arguments"] != `{"doc_id":"d1"}` {
		t.Fatalf("assistant function encoding = %v", fn)
	}
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" || toolMsg["content"] != `{"title":"Doc"}` {
		t.Fatalf("tool result encoding = %v", toolMsg)
	}
}

func TestAnthropicMessagesStreamTextToolUseAndToolResultRoundTrip(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q, want /v1/messages", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		headers = append(headers, r.Header.Clone())
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			events := []string{
				"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-test\",\"content\":[],\"usage\":{\"input_tokens\":17,\"output_tokens\":1}}}\n\n",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"considering\"}}\n\n",
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"Reading \"}}\n\n",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"now\"}}\n\n",
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"doc_read\",\"input\":{}}}\n\n",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"doc_id\\\":\"}}\n\n",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"d1\\\"}\"}}\n\n",
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":2}\n\n",
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":9}}\n\n",
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
			}
			for _, ev := range events {
				sseWrite(w, flusher, ev)
			}
			return
		}
		events := []string{
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_2\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-test\",\"content\":[],\"usage\":{\"input_tokens\":25,\"output_tokens\":1}}}\n\n",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"done\"}}\n\n",
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		}
		for _, ev := range events {
			sseWrite(w, flusher, ev)
		}
	}))
	defer srv.Close()

	cfg, _ := llm.NormalizeProviderConfig(llm.ProviderConfig{
		ID:          "anth-1",
		Type:        llm.ProviderAnthropic,
		BaseURL:     srv.URL,
		Model:       "claude-test",
		Temperature: 0.5,
		MaxTokens:   512,
	})
	client := llm.NewClient(srv.Client())
	var eventTypes []llm.EventType
	res, err := client.Stream(context.Background(), llm.ChatRequest{
		Provider: cfg,
		APIKey:   "sk-ant-secret",
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "user", Content: "read d1"},
		},
		Tools: []llm.ToolSpec{{
			Name:        "doc_read",
			Description: "read a doc",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"doc_id": map[string]any{"type": "string"}}},
		}},
	}, func(ev llm.StreamEvent) {
		eventTypes = append(eventTypes, ev.Type)
	})
	if err != nil {
		t.Fatalf("Anthropic Stream 1: %v", err)
	}
	if res.Content != "Reading now" {
		t.Fatalf("Content = %q", res.Content)
	}
	if res.Reasoning != "considering" {
		t.Fatalf("Reasoning = %q", res.Reasoning)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "toolu_1" || res.ToolCalls[0].Name != "doc_read" ||
		res.ToolCalls[0].Arguments != `{"doc_id":"d1"}` {
		t.Fatalf("ToolCalls = %+v", res.ToolCalls)
	}
	if res.FinishReason != "tool_use" {
		t.Fatalf("FinishReason = %q", res.FinishReason)
	}
	if res.Usage.InputTokens != 17 || res.Usage.OutputTokens != 9 || res.Usage.TotalTokens != 26 {
		t.Fatalf("Usage = %+v", res.Usage)
	}
	foundThinking := false
	for _, typ := range eventTypes {
		if typ == llm.EventReasoningDelta {
			foundThinking = true
		}
	}
	if !foundThinking {
		t.Fatalf("expected reasoning delta event, got %v", eventTypes)
	}

	// Second round includes assistant tool_use and user tool_result blocks.
	res2, err := client.Stream(context.Background(), llm.ChatRequest{
		Provider: cfg,
		APIKey:   "sk-ant-secret",
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "user", Content: "read d1"},
			{Role: "assistant", Content: "Reading now", ToolCalls: res.ToolCalls},
			{Role: "tool", ToolCallID: "toolu_1", Name: "doc_read", Content: `{"title":"Doc","content":"body"}`},
		},
		Tools: []llm.ToolSpec{{Name: "doc_read", Description: "read a doc"}},
	}, nil)
	if err != nil {
		t.Fatalf("Anthropic Stream 2: %v", err)
	}
	if res2.Content != "done" || res2.FinishReason != "end_turn" {
		t.Fatalf("result 2 = %+v", res2)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || len(headers) != 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
	h := headers[0]
	if h.Get("x-api-key") != "sk-ant-secret" || h.Get("anthropic-version") == "" {
		t.Fatalf("anthropic headers = %+v", h)
	}
	req1 := bodies[0]
	if req1["system"] != "system prompt" || req1["model"] != "claude-test" || req1["stream"] != true {
		t.Fatalf("request 1 = %v", req1)
	}
	if req1["max_tokens"].(float64) != 512 || req1["temperature"].(float64) != 0.5 {
		t.Fatalf("request 1 sampling = %v", req1)
	}
	if msgs, _ := req1["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("request 1 messages = %v (system must not be in messages)", req1["messages"])
	}
	req2 := bodies[1]
	msgs, _ := req2["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("request 2 messages = %s", mustJSON(req2))
	}
	assistant := msgs[1].(map[string]any)
	if assistant["role"] != "assistant" {
		t.Fatalf("assistant message = %v", assistant)
	}
	blocks, _ := assistant["content"].([]any)
	var toolUse map[string]any
	for _, b := range blocks {
		bm := b.(map[string]any)
		if bm["type"] == "tool_use" {
			toolUse = bm
		}
	}
	if toolUse == nil || toolUse["id"] != "toolu_1" || toolUse["name"] != "doc_read" {
		t.Fatalf("assistant tool_use block = %v", blocks)
	}
	input, _ := toolUse["input"].(map[string]any)
	if input["doc_id"] != "d1" {
		t.Fatalf("tool_use input = %v", toolUse["input"])
	}
	toolResultMsg := msgs[2].(map[string]any)
	if toolResultMsg["role"] != "user" {
		t.Fatalf("tool result must be encoded as user message: %v", toolResultMsg)
	}
	trBlocks, _ := toolResultMsg["content"].([]any)
	if len(trBlocks) != 1 {
		t.Fatalf("tool_result blocks = %v", trBlocks)
	}
	tr := trBlocks[0].(map[string]any)
	if tr["type"] != "tool_result" || tr["tool_use_id"] != "toolu_1" || tr["content"] != `{"title":"Doc","content":"body"}` {
		t.Fatalf("tool_result block = %v", tr)
	}
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestEndpointResolutionConventions(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	client := llm.NewClient(srv.Client())
	for _, base := range []string{srv.URL, srv.URL + "/v1", srv.URL + "/custom/v1", srv.URL + "/openai/v1/chat/completions"} {
		cfg := llm.ProviderConfig{ID: "x", Type: llm.ProviderOpenAICompatible, BaseURL: base, Model: "m"}
		if _, err := client.Stream(context.Background(), llm.ChatRequest{Provider: cfg, Messages: []llm.Message{{Role: "user", Content: "hi"}}}, nil); err != nil {
			t.Fatalf("base %s: %v", base, err)
		}
	}
	want := []string{"/v1/chat/completions", "/v1/chat/completions", "/custom/v1/chat/completions", "/openai/v1/chat/completions"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}
