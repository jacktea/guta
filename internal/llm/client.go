package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// ToolSpec is a provider-neutral function/tool definition.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
}

// ToolCall is a model-requested tool invocation with raw JSON arguments.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Message is one provider-neutral chat message. Tool result messages use Role
// "tool" with ToolCallID set; assistants with tool calls use Role "assistant"
// and ToolCalls. The client encodes these into OpenAI or Anthropic shapes.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	IsError    bool       `json:"is_error,omitempty"`
}

// ChatRequest is one streaming completion request.
type ChatRequest struct {
	Provider ProviderConfig
	APIKey   string
	Messages []Message
	Tools    []ToolSpec
}

// Usage reports token counts when the provider supplies them.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// EventType identifies one streaming event.
type EventType string

const (
	EventStart          EventType = "start"
	EventTextDelta      EventType = "text_delta"
	EventReasoningDelta EventType = "reasoning_delta"
	EventToolCallStart  EventType = "tool_call_start"
	EventToolCallDelta  EventType = "tool_call_delta"
	EventToolCallDone   EventType = "tool_call_done"
	EventUsage          EventType = "usage"
	EventDone           EventType = "done"
	EventError          EventType = "error"
)

// StreamEvent is one incremental streaming event delivered in order.
type StreamEvent struct {
	Type         EventType `json:"type"`
	Text         string    `json:"text,omitempty"`
	Index        int       `json:"index,omitempty"`
	Delta        string    `json:"delta,omitempty"`
	ToolCall     *ToolCall `json:"tool_call,omitempty"`
	Usage        *Usage    `json:"usage,omitempty"`
	FinishReason string    `json:"finish_reason,omitempty"`
	Err          error     `json:"-"`
}

// StreamResult is the accumulated outcome of one streamed completion.
type StreamResult struct {
	Content      string     `json:"content"`
	Reasoning    string     `json:"reasoning,omitempty"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	Usage        Usage      `json:"usage"`
	FinishReason string     `json:"finish_reason"`
}

// Client streams chat completions over HTTP/SSE.
type Client struct {
	HTTPClient *http.Client
}

// NewClient constructs a streaming client. A nil http.Client uses a client
// without an overall timeout so long streaming responses are not cut off.
func NewClient(hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{HTTPClient: hc}
}

// Stream performs one streaming chat request. handler (optional) receives
// events in order on the calling goroutine. The returned error is non-nil on
// HTTP/SSE failures or context cancellation; an EventError is emitted first.
func (c *Client) Stream(ctx context.Context, req ChatRequest, handler func(StreamEvent)) (StreamResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	emit := func(ev StreamEvent) {
		if handler != nil {
			handler(ev)
		}
	}
	fail := func(err error) (StreamResult, error) {
		if err != nil {
			emit(StreamEvent{Type: EventError, Err: err})
		}
		return StreamResult{}, err
	}
	cfg, err := NormalizeProviderConfig(req.Provider)
	if err != nil {
		return fail(err)
	}
	req.Provider = cfg
	emit(StreamEvent{Type: EventStart})
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	switch cfg.Type {
	case ProviderOpenAICompatible:
		return c.streamOpenAI(ctx, req, emit, fail)
	case ProviderAnthropic:
		return c.streamAnthropic(ctx, req, emit, fail)
	default:
		return fail(fmt.Errorf("llm: unsupported provider type %q", cfg.Type))
	}
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func providerError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	msg := strings.TrimSpace(string(body))
	var parsed struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error.Message != "" {
			msg = parsed.Error.Message
		} else if parsed.Message != "" {
			msg = parsed.Message
		}
	}
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("llm: HTTP %d: %s", resp.StatusCode, msg)
}

func readSSE(ctx context.Context, body io.Reader, process func(eventName, data string) (stop bool, err error)) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	eventName := ""
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			eventName = ""
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			stop, err := process(eventName, data)
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
			eventName = ""
			continue
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

// --- OpenAI-Compatible ---

type openAIRequestMessage map[string]any

func encodeOpenAIMessages(messages []Message) []openAIRequestMessage {
	out := make([]openAIRequestMessage, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case "tool":
			entry := openAIRequestMessage{
				"role":         "tool",
				"tool_call_id": m.ToolCallID,
				"content":      m.Content,
			}
			if m.Name != "" {
				entry["name"] = m.Name
			}
			out = append(out, entry)
		case "assistant":
			entry := openAIRequestMessage{"role": "assistant", "content": m.Content}
			if len(m.ToolCalls) > 0 {
				calls := make([]map[string]any, 0, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					id := tc.ID
					if id == "" {
						id = fmt.Sprintf("call_%d", i)
					}
					args := tc.Arguments
					if strings.TrimSpace(args) == "" {
						args = "{}"
					}
					calls = append(calls, map[string]any{
						"id":   id,
						"type": "function",
						"function": map[string]any{
							"name":      tc.Name,
							"arguments": args,
						},
					})
				}
				entry["tool_calls"] = calls
			}
			out = append(out, entry)
		default:
			role := m.Role
			if role == "" {
				role = "user"
			}
			out = append(out, openAIRequestMessage{"role": role, "content": m.Content})
		}
	}
	return out
}

func openAIEndpoint(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("llm: invalid base_url %q", base)
	}
	path := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
	case strings.HasSuffix(path, "/v1"):
		path += "/chat/completions"
	case path == "":
		path = "/v1/chat/completions"
	default:
		path += "/chat/completions"
	}
	u.Path = path
	return u.String(), nil
}

type openAIStreamChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type openAIToolState struct {
	id      string
	name    string
	args    strings.Builder
	started bool
	done    bool
}

func (c *Client) streamOpenAI(ctx context.Context, req ChatRequest, emit func(StreamEvent), fail func(error) (StreamResult, error)) (StreamResult, error) {
	endpoint, err := openAIEndpoint(req.Provider.BaseURL)
	if err != nil {
		return fail(err)
	}
	temperature := req.Provider.Temperature
	body := map[string]any{
		"model":          req.Provider.Model,
		"messages":       encodeOpenAIMessages(req.Messages),
		"stream":         true,
		"temperature":    temperature,
		"stream_options": map[string]any{"include_usage": true},
	}
	maxTokens := req.Provider.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	body["max_tokens"] = maxTokens
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  schema,
				},
			})
		}
		body["tools"] = tools
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return fail(fmt.Errorf("llm: encode OpenAI request: %w", err))
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return fail(fmt.Errorf("llm: create OpenAI request: %w", err))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if req.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
	}
	resp, err := c.httpClient().Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		return fail(fmt.Errorf("llm: OpenAI request: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(providerError(resp))
	}

	result := StreamResult{}
	toolStates := map[int]*openAIToolState{}
	var toolOrder []int
	usageSeen := false
	doneEmitted := false

	toolState := func(index int) *openAIToolState {
		st, ok := toolStates[index]
		if !ok {
			st = &openAIToolState{}
			toolStates[index] = st
			toolOrder = append(toolOrder, index)
		}
		return st
	}
	finalizeTools := func() {
		sort.Ints(toolOrder)
		for _, idx := range toolOrder {
			st := toolStates[idx]
			if st.done {
				continue
			}
			st.done = true
			if st.id == "" {
				st.id = fmt.Sprintf("call_%d", idx)
			}
			if st.name == "" {
				st.name = "unknown_tool"
			}
			args := st.args.String()
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			tc := ToolCall{ID: st.id, Name: st.name, Arguments: args}
			result.ToolCalls = append(result.ToolCalls, tc)
			cp := tc
			emit(StreamEvent{Type: EventToolCallDone, Index: idx, ToolCall: &cp})
		}
	}
	emitUsageAndDone := func() {
		if doneEmitted {
			return
		}
		finalizeTools()
		if result.FinishReason == "" {
			result.FinishReason = "stop"
		}
		if result.Usage.TotalTokens == 0 && (result.Usage.InputTokens > 0 || result.Usage.OutputTokens > 0) {
			result.Usage.TotalTokens = result.Usage.InputTokens + result.Usage.OutputTokens
		}
		if usageSeen || result.Usage.InputTokens > 0 || result.Usage.OutputTokens > 0 || result.Usage.TotalTokens > 0 {
			u := result.Usage
			emit(StreamEvent{Type: EventUsage, Usage: &u})
		}
		u := result.Usage
		doneEmitted = true
		emit(StreamEvent{Type: EventDone, FinishReason: result.FinishReason, Usage: &u})
	}

	var content, reasoning strings.Builder
	err = readSSE(ctx, resp.Body, func(eventName, data string) (bool, error) {
		if data == "[DONE]" {
			emitUsageAndDone()
			return true, nil
		}
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return false, fmt.Errorf("llm: decode OpenAI SSE chunk: %w", err)
		}
		if chunk.Error != nil {
			msg := chunk.Error.Message
			if msg == "" {
				msg = chunk.Error.Type
			}
			return false, errors.New("llm: provider stream error: " + msg)
		}
		if chunk.Usage != nil {
			usageSeen = true
			result.Usage = Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
				TotalTokens:  chunk.Usage.TotalTokens,
			}
		}
		for _, choice := range chunk.Choices {
			delta := choice.Delta
			if delta.Content != "" {
				content.WriteString(delta.Content)
				emit(StreamEvent{Type: EventTextDelta, Text: delta.Content})
			}
			reasonText := delta.ReasoningContent
			if reasonText == "" {
				reasonText = delta.Reasoning
			}
			if reasonText != "" {
				reasoning.WriteString(reasonText)
				emit(StreamEvent{Type: EventReasoningDelta, Text: reasonText})
			}
			for _, tc := range delta.ToolCalls {
				st := toolState(tc.Index)
				if tc.ID != "" {
					st.id = tc.ID
				}
				if tc.Function.Name != "" {
					st.name += tc.Function.Name
				}
				if !st.started && (st.id != "" || st.name != "" || tc.Function.Arguments != "") {
					st.started = true
					cp := ToolCall{ID: st.id, Name: st.name, Arguments: st.args.String()}
					emit(StreamEvent{Type: EventToolCallStart, Index: tc.Index, ToolCall: &cp})
				}
				if tc.Function.Arguments != "" {
					st.args.WriteString(tc.Function.Arguments)
					cp := ToolCall{ID: st.id, Name: st.name}
					emit(StreamEvent{Type: EventToolCallDelta, Index: tc.Index, Delta: tc.Function.Arguments, ToolCall: &cp})
				}
			}
			if choice.FinishReason != "" {
				result.FinishReason = choice.FinishReason
				finalizeTools()
			}
		}
		return false, nil
	})
	result.Content = content.String()
	result.Reasoning = reasoning.String()
	if err != nil {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		return fail(err)
	}
	emitUsageAndDone()
	return result, nil
}

// --- Anthropic Messages ---

func anthropicEndpoint(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("llm: invalid base_url %q", base)
	}
	path := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(path, "/messages"):
	case strings.HasSuffix(path, "/v1"):
		path += "/messages"
	case path == "":
		path = "/v1/messages"
	default:
		path += "/v1/messages"
	}
	u.Path = path
	return u.String(), nil
}

func encodeAnthropicMessages(messages []Message) (system string, out []map[string]any, err error) {
	var systemParts []string
	var toolResults []map[string]any
	flushToolResults := func() {
		if len(toolResults) == 0 {
			return
		}
		out = append(out, map[string]any{"role": "user", "content": toolResults})
		toolResults = nil
	}
	for _, m := range messages {
		switch m.Role {
		case "system":
			if strings.TrimSpace(m.Content) != "" {
				systemParts = append(systemParts, m.Content)
			}
		case "tool":
			content := m.Content
			if content == "" {
				content = "{}"
			}
			toolResults = append(toolResults, map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     content,
				"is_error":    m.IsError,
			})
		case "assistant":
			flushToolResults()
			blocks := make([]map[string]any, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := map[string]any{}
				rawArgs := strings.TrimSpace(tc.Arguments)
				if rawArgs != "" && rawArgs != "null" {
					if uerr := json.Unmarshal([]byte(rawArgs), &input); uerr != nil {
						return "", nil, fmt.Errorf("llm: invalid tool arguments for %s: %w", tc.Name, uerr)
					}
					if input == nil {
						input = map[string]any{}
					}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": input,
				})
			}
			if len(blocks) == 0 {
				blocks = append(blocks, map[string]any{"type": "text", "text": ""})
			}
			out = append(out, map[string]any{"role": "assistant", "content": blocks})
		default:
			flushToolResults()
			out = append(out, map[string]any{
				"role":    "user",
				"content": []map[string]any{{"type": "text", "text": m.Content}},
			})
		}
	}
	flushToolResults()
	return strings.Join(systemParts, "\n\n"), out, nil
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type anthropicEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage anthropicUsage `json:"usage"`
	} `json:"message"`
	ContentBlock struct {
		Type     string         `json:"type"`
		Text     string         `json:"text"`
		Thinking string         `json:"thinking"`
		ID       string         `json:"id"`
		Name     string         `json:"name"`
		Input    map[string]any `json:"input"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage anthropicUsage `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type anthropicToolState struct {
	id      string
	name    string
	args    strings.Builder
	started bool
	done    bool
}

func (c *Client) streamAnthropic(ctx context.Context, req ChatRequest, emit func(StreamEvent), fail func(error) (StreamResult, error)) (StreamResult, error) {
	endpoint, err := anthropicEndpoint(req.Provider.BaseURL)
	if err != nil {
		return fail(err)
	}
	system, msgs, err := encodeAnthropicMessages(req.Messages)
	if err != nil {
		return fail(err)
	}
	maxTokens := req.Provider.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	body := map[string]any{
		"model":       req.Provider.Model,
		"max_tokens":  maxTokens,
		"temperature": req.Provider.Temperature,
		"messages":    msgs,
		"stream":      true,
	}
	if system != "" {
		body["system"] = system
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": schema,
			})
		}
		body["tools"] = tools
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return fail(fmt.Errorf("llm: encode Anthropic request: %w", err))
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return fail(fmt.Errorf("llm: create Anthropic request: %w", err))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", DefaultAnthropicVersion)
	if req.APIKey != "" {
		httpReq.Header.Set("x-api-key", req.APIKey)
	}
	resp, err := c.httpClient().Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		return fail(fmt.Errorf("llm: Anthropic request: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(providerError(resp))
	}

	result := StreamResult{}
	toolStates := map[int]*anthropicToolState{}
	var toolOrder []int
	var content, reasoning strings.Builder
	doneEmitted := false

	toolState := func(index int) *anthropicToolState {
		st, ok := toolStates[index]
		if !ok {
			st = &anthropicToolState{}
			toolStates[index] = st
			toolOrder = append(toolOrder, index)
		}
		return st
	}
	emitToolDone := func(index int, st *anthropicToolState) {
		if st.done {
			return
		}
		st.done = true
		if st.id == "" {
			st.id = fmt.Sprintf("toolu_%d", index)
		}
		if st.name == "" {
			st.name = "unknown_tool"
		}
		args := st.args.String()
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		tc := ToolCall{ID: st.id, Name: st.name, Arguments: args}
		result.ToolCalls = append(result.ToolCalls, tc)
		cp := tc
		emit(StreamEvent{Type: EventToolCallDone, Index: index, ToolCall: &cp})
	}
	finalizeTools := func() {
		sort.Ints(toolOrder)
		for _, idx := range toolOrder {
			emitToolDone(idx, toolStates[idx])
		}
	}
	finishUsage := func() {
		if result.Usage.TotalTokens == 0 && (result.Usage.InputTokens > 0 || result.Usage.OutputTokens > 0) {
			result.Usage.TotalTokens = result.Usage.InputTokens + result.Usage.OutputTokens
		}
	}
	emitUsageAndDone := func() {
		if doneEmitted {
			return
		}
		finalizeTools()
		if result.FinishReason == "" {
			result.FinishReason = "end_turn"
		}
		finishUsage()
		if result.Usage.InputTokens > 0 || result.Usage.OutputTokens > 0 || result.Usage.TotalTokens > 0 {
			u := result.Usage
			emit(StreamEvent{Type: EventUsage, Usage: &u})
		}
		u := result.Usage
		doneEmitted = true
		emit(StreamEvent{Type: EventDone, FinishReason: result.FinishReason, Usage: &u})
	}

	err = readSSE(ctx, resp.Body, func(eventName, data string) (bool, error) {
		if data == "[DONE]" {
			emitUsageAndDone()
			return true, nil
		}
		var ev anthropicEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return false, fmt.Errorf("llm: decode Anthropic SSE chunk: %w", err)
		}
		typ := ev.Type
		if typ == "" {
			typ = eventName
		}
		switch typ {
		case "message_start":
			if ev.Message.Usage.InputTokens > 0 {
				result.Usage.InputTokens = ev.Message.Usage.InputTokens
			}
			if ev.Message.Usage.OutputTokens > 0 {
				result.Usage.OutputTokens = ev.Message.Usage.OutputTokens
			}
		case "content_block_start":
			switch ev.ContentBlock.Type {
			case "text":
				if ev.ContentBlock.Text != "" {
					content.WriteString(ev.ContentBlock.Text)
					emit(StreamEvent{Type: EventTextDelta, Text: ev.ContentBlock.Text})
				}
			case "thinking":
				if ev.ContentBlock.Thinking != "" {
					reasoning.WriteString(ev.ContentBlock.Thinking)
					emit(StreamEvent{Type: EventReasoningDelta, Text: ev.ContentBlock.Thinking})
				}
			case "tool_use":
				st := toolState(ev.Index)
				st.id = ev.ContentBlock.ID
				st.name = ev.ContentBlock.Name
				if len(ev.ContentBlock.Input) > 0 {
					if rawInput, merr := json.Marshal(ev.ContentBlock.Input); merr == nil {
						st.args.Write(rawInput)
					}
				}
				if !st.started {
					st.started = true
					cp := ToolCall{ID: st.id, Name: st.name}
					emit(StreamEvent{Type: EventToolCallStart, Index: ev.Index, ToolCall: &cp})
				}
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				if ev.Delta.Text != "" {
					content.WriteString(ev.Delta.Text)
					emit(StreamEvent{Type: EventTextDelta, Text: ev.Delta.Text})
				}
			case "thinking_delta":
				if ev.Delta.Thinking != "" {
					reasoning.WriteString(ev.Delta.Thinking)
					emit(StreamEvent{Type: EventReasoningDelta, Text: ev.Delta.Thinking})
				}
			case "input_json_delta":
				st := toolState(ev.Index)
				if !st.started {
					st.started = true
					cp := ToolCall{ID: st.id, Name: st.name}
					emit(StreamEvent{Type: EventToolCallStart, Index: ev.Index, ToolCall: &cp})
				}
				if ev.Delta.PartialJSON != "" {
					st.args.WriteString(ev.Delta.PartialJSON)
					cp := ToolCall{ID: st.id, Name: st.name}
					emit(StreamEvent{Type: EventToolCallDelta, Index: ev.Index, Delta: ev.Delta.PartialJSON, ToolCall: &cp})
				}
			}
		case "content_block_stop":
			if st, ok := toolStates[ev.Index]; ok && st.started {
				emitToolDone(ev.Index, st)
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				result.FinishReason = ev.Delta.StopReason
			}
			if ev.Usage.InputTokens > 0 && result.Usage.InputTokens == 0 {
				result.Usage.InputTokens = ev.Usage.InputTokens
			}
			if ev.Usage.OutputTokens > 0 {
				result.Usage.OutputTokens = ev.Usage.OutputTokens
			}
		case "message_stop":
			emitUsageAndDone()
			return true, nil
		case "error":
			msg := ev.Error.Message
			if msg == "" {
				msg = ev.Error.Type
			}
			if msg == "" {
				msg = "unknown error"
			}
			return false, errors.New("llm: Anthropic stream error: " + msg)
		case "ping", "":
			// ignore keepalive/unknown empty events
		}
		return false, nil
	})
	result.Content = content.String()
	result.Reasoning = reasoning.String()
	if err != nil {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		return fail(err)
	}
	emitUsageAndDone()
	return result, nil
}
