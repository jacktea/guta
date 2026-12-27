// Package mcp implements the local Streamable HTTP MCP transport and the
// reusable Guta tool registry. The registry is transport-agnostic so the stdio
// proxy/headless CLI (ticket 09) and the built-in AI sidebar (ticket 10) share
// exactly the same tool definitions and handlers as the GUI HTTP server.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// ToolDefinition is the MCP tools/list entry with its JSON Schema.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ToolHandler executes one tool call with decoded JSON arguments.
type ToolHandler func(ctx context.Context, args map[string]any) (any, error)

// Tool binds a tool definition to its handler.
type Tool struct {
	Definition ToolDefinition
	Handler    ToolHandler
}

// ToolError is a structured tool execution error surfaced in content and
// structuredContent with isError=true.
type ToolError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
	Cause   error          `json:"-"`
}

func (e *ToolError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return e.Code
}

func (e *ToolError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// NewToolError constructs a structured tool error.
func NewToolError(code, message string) *ToolError {
	return &ToolError{Code: code, Message: message}
}

// NewToolErrorWithDetails constructs a structured tool error with extra fields.
func NewToolErrorWithDetails(code, message string, details map[string]any, cause error) *ToolError {
	return &ToolError{Code: code, Message: message, Details: details, Cause: cause}
}

// ToolErrorPayload converts an error into the stable structured error object
// used by both MCP results and AI tool-calling cards.
func ToolErrorPayload(err error) map[string]any {
	if err == nil {
		return map[string]any{}
	}
	var te *ToolError
	if errors.As(err, &te) {
		out := map[string]any{
			"code":    te.Code,
			"message": te.Error(),
		}
		for k, v := range te.Details {
			if k == "code" || k == "message" {
				continue
			}
			out[k] = v
		}
		return out
	}
	return map[string]any{
		"code":    "internal_error",
		"message": err.Error(),
	}
}

// CallResult is the transport-agnostic outcome of Registry.Call.
type CallResult struct {
	IsError bool
	Payload any
}

// Text renders the payload as compact JSON text for MCP content blocks.
func (r CallResult) Text() string {
	if r.Payload == nil {
		return "null"
	}
	raw, err := json.Marshal(r.Payload)
	if err != nil {
		return fmt.Sprintf(`{"code":"encode_error","message":%q}`, err.Error())
	}
	return string(raw)
}

// MCPResult returns the standard MCP tools/call result object shape.
func (r CallResult) MCPResult() map[string]any {
	out := map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": r.Text()},
		},
		"isError": r.IsError,
	}
	if _, ok := r.Payload.(map[string]any); ok {
		out["structuredContent"] = r.Payload
	}
	return out
}

// Registry stores the shared tool set.
type Registry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]Tool
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
}

// Register adds a tool. Duplicate or empty names return an error.
func (r *Registry) Register(def ToolDefinition, handler ToolHandler) error {
	if r == nil {
		return errors.New("mcp: nil registry")
	}
	if def.Name == "" {
		return errors.New("mcp: tool name must not be empty")
	}
	if handler == nil {
		return fmt.Errorf("mcp: tool %s has no handler", def.Name)
	}
	if def.InputSchema == nil {
		def.InputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[def.Name]; exists {
		return fmt.Errorf("mcp: duplicate tool %s", def.Name)
	}
	r.order = append(r.order, def.Name)
	r.tools[def.Name] = Tool{Definition: def, Handler: handler}
	return nil
}

// List returns tool definitions in registration order.
func (r *Registry) List() []ToolDefinition {
	if r == nil {
		return []ToolDefinition{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolDefinition, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.tools[name].Definition)
	}
	return out
}

// Names returns registered tool names in registration order.
func (r *Registry) Names() []string {
	if r == nil {
		return []string{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string{}, r.order...)
}

// Get returns one tool definition.
func (r *Registry) Get(name string) (ToolDefinition, bool) {
	if r == nil {
		return ToolDefinition{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t.Definition, ok
}

// Has reports whether a tool name is registered.
func (r *Registry) Has(name string) bool {
	_, ok := r.Get(name)
	return ok
}

// Call executes a registered tool with decoded arguments.
func (r *Registry) Call(ctx context.Context, name string, args map[string]any) CallResult {
	if r == nil {
		return CallResult{IsError: true, Payload: ToolErrorPayload(NewToolError("unknown_tool", "tool registry is unavailable"))}
	}
	r.mu.RLock()
	tool, ok := r.tools[name]
	r.mu.RUnlock()
	if !ok {
		return CallResult{IsError: true, Payload: ToolErrorPayload(NewToolError("unknown_tool", fmt.Sprintf("unknown tool %q", name)))}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if args == nil {
		args = map[string]any{}
	}
	value, err := tool.Handler(ctx, args)
	if err != nil {
		return CallResult{IsError: true, Payload: ToolErrorPayload(err)}
	}
	return CallResult{IsError: false, Payload: normalizePayload(value)}
}

// CallJSON executes a tool with raw JSON argument bytes (used by AI SDKs and
// transport layers).
func (r *Registry) CallJSON(ctx context.Context, name string, rawArgs json.RawMessage) CallResult {
	args := map[string]any{}
	if len(rawArgs) > 0 {
		trimmed := string(rawArgs)
		if trimmed != "" && trimmed != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return CallResult{IsError: true, Payload: ToolErrorPayload(NewToolError("invalid_arguments", "arguments must be a JSON object: "+err.Error()))}
			}
			if args == nil {
				args = map[string]any{}
			}
		}
	}
	return r.Call(ctx, name, args)
}

func normalizePayload(value any) any {
	if value == nil {
		return map[string]any{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return map[string]any{"error": "failed to encode tool result: " + err.Error()}
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{"error": "failed to decode tool result: " + err.Error()}
	}
	return out
}

// SortedNames is a deterministic helper for diagnostics/tests.
func (r *Registry) SortedNames() []string {
	names := r.Names()
	sort.Strings(names)
	return names
}
