// Package agent implements Guta's built-in AI sidebar workflow: provider
// settings (secrets via secretstore only), current-document context injection,
// a streaming tool-calling loop over the shared MCP registry, and the default
// propose/auto-apply write boundary.
package agent

import (
	"context"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/llm"
)

const (
	// MaxToolRounds bounds model/tool round trips for one user message.
	MaxToolRounds = 8

	// RoleUser and RoleAssistant are chat message roles.
	RoleUser      = "user"
	RoleAssistant = "assistant"

	// MessageStatusStreaming, MessageStatusComplete, MessageStatusAborted, MessageStatusError.
	MessageStatusStreaming = "streaming"
	MessageStatusComplete  = "complete"
	MessageStatusAborted   = "aborted"
	MessageStatusError     = "error"

	// ToolStatusRunning, ToolStatusSucceeded, ToolStatusFailed.
	ToolStatusRunning   = "running"
	ToolStatusSucceeded = "succeeded"
	ToolStatusFailed    = "failed"

	// ProposalActionOpenDiff, ProposalActionAccept, ProposalActionReject are
	// quick actions exposed on proposal cards in chat.
	ProposalActionOpenDiff = "open_diff"
	ProposalActionAccept   = "accept"
	ProposalActionReject   = "reject"

	// ProposalCardStatusPending, ProposalCardStatusAccepted, ProposalCardStatusRejected, ProposalCardStatusNeedsMerge.
	ProposalCardStatusPending    = "pending"
	ProposalCardStatusAccepted   = "accepted"
	ProposalCardStatusRejected   = "rejected"
	ProposalCardStatusNeedsMerge = "needs_merge"
)

// EventType identifies one sidebar streaming/state event.
type EventType string

const (
	EventAssistantStart  EventType = "assistant_start"
	EventAssistantAppend EventType = "assistant_append"
	EventAssistantFinish EventType = "assistant_finish"
	EventAssistantError  EventType = "assistant_error"
	EventToolStart       EventType = "tool_start"
	EventToolUpdate      EventType = "tool_update"
	EventToolFinish      EventType = "tool_finish"
	EventStateChanged    EventType = "state_changed"
)

// ContextPayload is the injected current-document context attached to a user
// message and included in the LLM request.
type ContextPayload struct {
	DocID    string   `json:"doc_id"`
	DocTitle string   `json:"doc_title,omitempty"`
	Rev      int64    `json:"rev"`
	BlockIDs []string `json:"block_ids,omitempty"`
	Format   string   `json:"format"`
	Markdown string   `json:"markdown"`
}

// ProposalCard is the chat-card representation of a pending proposal with
// quick actions wired to ticket 08 open diff/accept/reject.
type ProposalCard struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	DocID    string   `json:"doc_id"`
	DocTitle string   `json:"doc_title,omitempty"`
	BaseRev  int64    `json:"base_rev"`
	Mode     string   `json:"mode,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Status   string   `json:"status"`
	Stale    bool     `json:"stale,omitempty"`
	Actions  []string `json:"actions"`
}

// ToolCallCard tracks one model-requested tool execution and its outcome.
type ToolCallCard struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	RawArguments  string         `json:"raw_arguments,omitempty"`
	Args          map[string]any `json:"args,omitempty"`
	ArgsSummary   string         `json:"args_summary,omitempty"`
	Status        string         `json:"status"`
	Result        map[string]any `json:"result,omitempty"`
	ResultSummary string         `json:"result_summary,omitempty"`
	Error         string         `json:"error,omitempty"`
	Proposal      *ProposalCard  `json:"proposal,omitempty"`
	Round         int            `json:"round,omitempty"`
}

// Message is one chat message in the sidebar conversation.
type Message struct {
	ID        string          `json:"id"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Reasoning string          `json:"reasoning,omitempty"`
	Status    string          `json:"status"`
	Error     string          `json:"error,omitempty"`
	Context   *ContextPayload `json:"context,omitempty"`
	ToolCalls []ToolCallCard  `json:"tool_calls,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// Event is delivered to sidebar subscribers in stream order.
type Event struct {
	Type      EventType     `json:"type"`
	MessageID string        `json:"message_id,omitempty"`
	Message   *Message      `json:"message,omitempty"`
	Delta     string        `json:"delta,omitempty"`
	Reasoning bool          `json:"reasoning,omitempty"`
	ToolCall  *ToolCallCard `json:"tool_call,omitempty"`
	Proposal  *ProposalCard `json:"proposal,omitempty"`
	Error     string        `json:"error,omitempty"`
	Aborted   bool          `json:"aborted,omitempty"`
}

// SendRequest carries one user turn. AttachDocument overrides the service
// default; DocumentID/BlockIDs can explicitly select context (used by tests
// and one-click actions).
type SendRequest struct {
	Text           string   `json:"text"`
	AttachDocument *bool    `json:"attach_document,omitempty"`
	DocumentID     string   `json:"document_id,omitempty"`
	BlockIDs       []string `json:"block_ids,omitempty"`
	ProviderID     string   `json:"provider_id,omitempty"`
}

// SendResult is returned after one full user turn completes or aborts.
type SendResult struct {
	Message   Message         `json:"message"`
	Assistant Message         `json:"assistant"`
	Context   *ContextPayload `json:"context,omitempty"`
	Aborted   bool            `json:"aborted,omitempty"`
}

// Snapshot is the serializable sidebar state for native UI signals and IPC.
type Snapshot struct {
	Providers        []llm.ProviderConfig `json:"providers"`
	ActiveProviderID string               `json:"active_provider_id,omitempty"`
	AutoApply        bool                 `json:"auto_apply"`
	AttachDocument   bool                 `json:"attach_document"`
	Messages         []Message            `json:"messages"`
	Generating       bool                 `json:"generating"`
	StatusMessage    string               `json:"status_message,omitempty"`
	Error            string               `json:"error,omitempty"`
	SettingsPath     string               `json:"settings_path,omitempty"`
}

// ContextProvider exposes the shell's active editor document and selection.
type ContextProvider interface {
	ActiveDocumentContext() (docID string, blockIDs []string)
}

// ProposalActionDriver is an optional UI capability (implemented by the
// desktop ShellState) so proposal quick actions use the exact ticket-08
// accept/reject/open-diff behavior, including stale merge routing.
type ProposalActionDriver interface {
	AcceptProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error)
	RejectProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error)
}
