package mcp

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

const maxRequestBodyBytes = 8 << 20

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

// HTTPHandler serves MCP Streamable HTTP on /mcp with loopback + Bearer token
// authentication. It is intentionally decoupled from the tool registry.
type HTTPHandler struct {
	registry *Registry
	token    string
}

// NewHTTPHandler constructs the authenticated local MCP HTTP handler.
func NewHTTPHandler(registry *Registry, token string) http.Handler {
	return &HTTPHandler{registry: registry, token: token}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writePlainError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func constantTimeTokenEqual(got, want string) bool {
	if want == "" || got == "" {
		return false
	}
	if len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (h *HTTPHandler) authorized(r *http.Request) bool {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return false
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	return constantTimeTokenEqual(strings.TrimSpace(parts[1]), h.token)
}

func wantsSSE(r *http.Request) bool {
	accept := strings.ToLower(r.Header.Get("Accept"))
	if accept == "" {
		return false
	}
	hasSSE := strings.Contains(accept, "text/event-stream")
	hasJSON := strings.Contains(accept, "application/json") || strings.Contains(accept, "*/*") || strings.Contains(accept, "application/*")
	return hasSSE && !hasJSON
}

func writeSSE(w http.ResponseWriter, responses []rpcResponse) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	for _, resp := range responses {
		raw, err := json.Marshal(resp)
		if err != nil {
			continue
		}
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw)
	}
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != MCPPath {
		writePlainError(w, http.StatusNotFound, "not found")
		return
	}
	if !isLoopbackRemoteAddr(r.RemoteAddr) {
		writePlainError(w, http.StatusForbidden, "forbidden: loopback source required")
		return
	}
	if !h.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="gota-mcp"`)
		writePlainError(w, http.StatusUnauthorized, "unauthorized: valid Bearer token required")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writePlainError(w, http.StatusMethodNotAllowed, "method not allowed: use POST /mcp")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcErrorResponse(nil, rpcParseError, "request body too large"))
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		writeJSON(w, http.StatusBadRequest, rpcErrorResponse(nil, rpcParseError, "empty request body"))
		return
	}

	requests, batch, failure := parseRPCBody(body)
	if failure != nil {
		writeJSON(w, http.StatusBadRequest, *failure)
		return
	}
	responses := handleRPCRequests(r.Context(), h.registry, requests)

	if len(responses) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if wantsSSE(r) {
		writeSSE(w, responses)
		return
	}
	if batch {
		writeJSON(w, http.StatusOK, responses)
		return
	}
	writeJSON(w, http.StatusOK, responses[0])
}

// parseRPCBody parses one JSON-RPC request or batch payload. On malformed
// input it returns a ready-to-emit JSON-RPC error response.
func parseRPCBody(body []byte) ([]rpcRequest, bool, *rpcResponse) {
	var requests []rpcRequest
	batch := false
	if body[0] == '[' {
		batch = true
		if err := json.Unmarshal(body, &requests); err != nil {
			resp := rpcErrorResponse(nil, rpcParseError, "parse error: "+err.Error())
			return nil, true, &resp
		}
		if len(requests) == 0 {
			resp := rpcErrorResponse(nil, rpcInvalidRequest, "empty batch")
			return nil, true, &resp
		}
	} else {
		var req rpcRequest
		if err := json.Unmarshal(body, &req); err != nil {
			resp := rpcErrorResponse(nil, rpcParseError, "parse error: "+err.Error())
			return nil, false, &resp
		}
		requests = []rpcRequest{req}
	}
	return requests, batch, nil
}

// handleRPCRequests runs each request through the shared dispatch and returns
// only responses that should be sent back (notifications are omitted).
func handleRPCRequests(ctx context.Context, registry *Registry, requests []rpcRequest) []rpcResponse {
	responses := make([]rpcResponse, 0, len(requests))
	for i := range requests {
		resp, ok := handleRPCRequest(ctx, registry, requests[i])
		if ok {
			responses = append(responses, resp)
		}
	}
	return responses
}

func handleRPCRequest(ctx context.Context, registry *Registry, req rpcRequest) (rpcResponse, bool) {
	isNotification := len(req.ID) == 0
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		if !isNotification {
			return rpcErrorResponse(req.ID, rpcInvalidRequest, "jsonrpc must be \"2.0\""), true
		}
		return rpcResponse{}, false
	}
	if strings.TrimSpace(req.Method) == "" {
		if !isNotification {
			return rpcErrorResponse(req.ID, rpcInvalidRequest, "method is required"), true
		}
		return rpcResponse{}, false
	}
	resp, hasResp := dispatchRPCRequest(ctx, registry, req)
	if hasResp && !isNotification {
		return resp, true
	}
	return rpcResponse{}, false
}

func rpcErrorResponse(id json.RawMessage, code int, message string) rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	}
}

func rpcResultResponse(id json.RawMessage, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

func dispatchRPCRequest(ctx context.Context, registry *Registry, req rpcRequest) (rpcResponse, bool) {
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		version := ProtocolVersion
		switch params.ProtocolVersion {
		case "2024-11-05", "2025-03-26", "2025-06-18":
			version = params.ProtocolVersion
		}
		return rpcResultResponse(req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    ServerName,
				"version": ServerVersion,
			},
			"instructions": "Gota local-first knowledge vault MCP tools. Patch writes default to propose mode for user review.",
		}), true

	case "notifications/initialized", "notifications/cancelled", "logging/setLevel":
		if len(req.ID) == 0 {
			return rpcResponse{}, false
		}
		return rpcResultResponse(req.ID, map[string]any{}), true

	case "ping":
		return rpcResultResponse(req.ID, map[string]any{}), true

	case "tools/list":
		tools := registry.List()
		if tools == nil {
			tools = []ToolDefinition{}
		}
		return rpcResultResponse(req.ID, map[string]any{"tools": tools}), true

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if len(req.Params) == 0 {
			return rpcErrorResponse(req.ID, rpcInvalidParams, "params.name is required"), true
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcErrorResponse(req.ID, rpcInvalidParams, "invalid params: "+err.Error()), true
		}
		params.Name = strings.TrimSpace(params.Name)
		if params.Name == "" {
			return rpcErrorResponse(req.ID, rpcInvalidParams, "params.name is required"), true
		}
		if registry == nil || !registry.Has(params.Name) {
			return rpcErrorResponse(req.ID, rpcInvalidParams, fmt.Sprintf("unknown tool %q", params.Name)), true
		}
		args := map[string]any{}
		if len(params.Arguments) > 0 {
			trimmed := bytes.TrimSpace(params.Arguments)
			if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
				if err := json.Unmarshal(trimmed, &args); err != nil {
					return rpcErrorResponse(req.ID, rpcInvalidParams, "arguments must be a JSON object"), true
				}
				if args == nil {
					args = map[string]any{}
				}
			}
		}
		if ctx == nil {
			ctx = context.Background()
		}
		result := registry.Call(ctx, params.Name, args)
		return rpcResultResponse(req.ID, result.MCPResult()), true

	default:
		if len(req.ID) == 0 {
			return rpcResponse{}, false
		}
		return rpcErrorResponse(req.ID, rpcMethodNotFound, fmt.Sprintf("method not found: %s", req.Method)), true
	}
}
