package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/jsonutil"
	"github.com/jacktea/guta/internal/llm"
	"github.com/jacktea/guta/internal/mcp"
	"github.com/jacktea/guta/internal/secretstore"
)

var (
	// ErrGenerationInProgress is returned when Send is called while another
	// generation is running.
	ErrGenerationInProgress = errors.New("agent: generation already in progress")
	// ErrNoProvider indicates no AI provider is configured/selected.
	ErrNoProvider = errors.New("agent: no AI provider configured")
	// ErrEmptyMessage indicates Send was called with blank text.
	ErrEmptyMessage = errors.New("agent: message text is required")
)

// Options constructs a sidebar Service.
type Options struct {
	App             *app.App
	Registry        *mcp.Registry
	UI              mcp.UIDriver
	SecretStore     secretstore.Store
	SettingsPath    string
	HTTPClient      *http.Client
	ContextProvider ContextProvider
}

// Service owns sidebar settings, conversation state, streaming events and tool
// execution. It is safe for concurrent use: Send runs one generation at a time
// while Stop/settings/snapshot queries may be called concurrently.
type Service struct {
	mu          sync.Mutex
	app         *app.App
	registry    *mcp.Registry
	ui          mcp.UIDriver
	store       secretstore.Store
	client      *llm.Client
	ctxProvider ContextProvider

	settingsStore *llm.SettingsStore
	settingsPath  string
	settings      llm.Settings

	messages        []Message
	generating      bool
	cancel          context.CancelFunc
	activeAuthoring map[string]context.CancelFunc
	attachDocument  bool
	statusMessage   string
	lastError       string
	subscribers     []func(Event)
	msgSeq          int64
}

const systemPrompt = `You are the built-in personal knowledge assistant for 谷塔.
Use the provided vault tools to search, read and edit the user's local knowledge base.
Prefer vault_search and doc_read before modifying a document, and cite document IDs and block IDs when helpful.
Document writes are permission-controlled by the application: doc_patch_blocks and doc_update_meta default to mode="propose" (creating a pending proposal for user review) unless the user enabled auto-apply. doc_create creates new nodes directly.
When a tool returns a proposal, tell the user it is ready for review instead of claiming it was applied.
Do not invent tool results; if a tool fails, explain the failure briefly.`

// NewService creates a sidebar service, loading local provider settings.
func NewService(opts Options) (*Service, error) {
	if opts.App == nil {
		return nil, errors.New("agent: app is required")
	}
	settingsPath := strings.TrimSpace(opts.SettingsPath)
	if settingsPath == "" {
		p, err := llm.DefaultSettingsPath()
		if err != nil {
			return nil, fmt.Errorf("agent: resolve settings path: %w", err)
		}
		settingsPath = p
	}
	settingsStore := llm.NewSettingsStore(settingsPath)
	settings, err := settingsStore.Load()
	if err != nil {
		return nil, err
	}
	store := opts.SecretStore
	if store == nil {
		store = secretstore.NewMemoryStore()
	}
	registry := opts.Registry
	if registry == nil {
		registry = mcp.NewRegistry()
		if err := mcp.RegisterCoreTools(registry, opts.App, opts.UI); err != nil {
			return nil, fmt.Errorf("agent: register tools: %w", err)
		}
	}
	return &Service{
		app:            opts.App,
		registry:       registry,
		ui:             opts.UI,
		store:          store,
		client:         llm.NewClient(opts.HTTPClient),
		ctxProvider:    opts.ContextProvider,
		settingsStore:  settingsStore,
		settingsPath:   settingsPath,
		settings:       settings,
		attachDocument: true,
		statusMessage:  "Ready",
	}, nil
}

// SetSecretStore swaps the credential store (e.g. when desktop sets Keychain).
func (s *Service) SetSecretStore(store secretstore.Store) {
	if s == nil || store == nil {
		return
	}
	s.mu.Lock()
	s.store = store
	s.mu.Unlock()
}

// SettingsPath returns the local settings file path.
func (s *Service) SettingsPath() string {
	if s == nil {
		return ""
	}
	return s.settingsPath
}

// Settings returns a copy of the current settings.
func (s *Service) Settings() llm.Settings {
	if s == nil {
		return llm.Settings{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.settings)
}

// Providers returns configured providers in registration order.
func (s *Service) Providers() []llm.ProviderConfig {
	return s.Settings().Providers
}

// ActiveProviderID returns the selected provider ID.
func (s *Service) ActiveProviderID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.ActiveProviderID
}

// AutoApply reports whether writes bypass proposals and apply directly.
func (s *Service) AutoApply() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.AutoApply
}

// AttachDocument reports whether active document context is attached by default.
func (s *Service) AttachDocument() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attachDocument
}

// SetAttachDocument changes the default context-attachment toggle.
func (s *Service) SetAttachDocument(enabled bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.attachDocument = enabled
	s.mu.Unlock()
	s.emitStateChanged()
}

// UpsertProvider creates or updates a provider configuration and optionally
// stores its API key in the SecretStore. The API key is never written to the
// settings JSON file. Passing an empty apiKey preserves an existing secret.
func (s *Service) UpsertProvider(ctx context.Context, cfg llm.ProviderConfig, apiKey string) (llm.ProviderConfig, error) {
	if s == nil {
		return llm.ProviderConfig{}, errors.New("agent: nil service")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if cfg.SecretRef == "" {
		for _, existing := range s.settings.Providers {
			if existing.ID == strings.TrimSpace(cfg.ID) && existing.SecretRef != "" {
				cfg.SecretRef = existing.SecretRef
				break
			}
		}
	}
	normalized, err := llm.NormalizeProviderConfig(cfg)
	if err != nil {
		s.mu.Unlock()
		return llm.ProviderConfig{}, err
	}
	if apiKey != "" {
		if s.store == nil {
			s.mu.Unlock()
			return llm.ProviderConfig{}, errors.New("agent: secret store unavailable")
		}
		if err := s.store.Set(ctx, normalized.SecretRef, apiKey); err != nil {
			s.mu.Unlock()
			return llm.ProviderConfig{}, fmt.Errorf("agent: store API key: %w", err)
		}
	}
	next := cloneSettings(s.settings)
	replaced := false
	for i := range next.Providers {
		if next.Providers[i].ID == normalized.ID {
			next.Providers[i] = normalized
			replaced = true
			break
		}
	}
	if !replaced {
		next.Providers = append(next.Providers, normalized)
	}
	if next.ActiveProviderID == "" {
		next.ActiveProviderID = normalized.ID
	}
	if err := s.settingsStore.Save(next); err != nil {
		s.mu.Unlock()
		return llm.ProviderConfig{}, err
	}
	s.settings = next
	s.statusMessage = "Provider saved: " + normalized.Name
	s.lastError = ""
	s.mu.Unlock()
	s.emitStateChanged()
	return normalized, nil
}

// DeleteProvider removes a provider and its secret entry. If it was active,
// the first remaining provider becomes active.
func (s *Service) DeleteProvider(ctx context.Context, id string) error {
	if s == nil {
		return errors.New("agent: nil service")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return llm.ErrProviderNotFound
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	next := cloneSettings(s.settings)
	idx := -1
	for i := range next.Providers {
		if next.Providers[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return llm.ErrProviderNotFound
	}
	removed := next.Providers[idx]
	next.Providers = append(next.Providers[:idx], next.Providers[idx+1:]...)
	if next.ActiveProviderID == id {
		next.ActiveProviderID = ""
		if len(next.Providers) > 0 {
			next.ActiveProviderID = next.Providers[0].ID
		}
	}
	if err := s.settingsStore.Save(next); err != nil {
		s.mu.Unlock()
		return err
	}
	s.settings = next
	if s.store != nil && removed.SecretRef != "" {
		_ = s.store.Delete(ctx, removed.SecretRef)
	}
	s.statusMessage = "Provider removed"
	s.mu.Unlock()
	s.emitStateChanged()
	return nil
}

// SetActiveProvider selects the active provider.
func (s *Service) SetActiveProvider(ctx context.Context, id string) error {
	if s == nil {
		return errors.New("agent: nil service")
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	found := false
	for _, p := range s.settings.Providers {
		if p.ID == id {
			found = true
			break
		}
	}
	if !found {
		s.mu.Unlock()
		return llm.ErrProviderNotFound
	}
	next := cloneSettings(s.settings)
	next.ActiveProviderID = id
	if err := s.settingsStore.Save(next); err != nil {
		s.mu.Unlock()
		return err
	}
	s.settings = next
	s.statusMessage = "Active provider switched"
	s.lastError = ""
	s.mu.Unlock()
	s.emitStateChanged()
	return nil
}

// SetAutoApply persists the write policy. false (default) forces proposals;
// true applies document writes directly.
func (s *Service) SetAutoApply(ctx context.Context, enabled bool) error {
	if s == nil {
		return errors.New("agent: nil service")
	}
	s.mu.Lock()
	next := cloneSettings(s.settings)
	next.AutoApply = enabled
	if err := s.settingsStore.Save(next); err != nil {
		s.mu.Unlock()
		return err
	}
	s.settings = next
	if enabled {
		s.statusMessage = "Auto-apply AI edits enabled"
	} else {
		s.statusMessage = "AI edits require proposal review"
	}
	s.lastError = ""
	s.mu.Unlock()
	s.emitStateChanged()
	return nil
}

// HasAPIKey reports whether a provider's secret exists in SecretStore.
func (s *Service) HasAPIKey(ctx context.Context, providerID string) (bool, error) {
	if s == nil {
		return false, nil
	}
	s.mu.Lock()
	store := s.store
	ref := ""
	for _, p := range s.settings.Providers {
		if p.ID == strings.TrimSpace(providerID) {
			ref = p.SecretRef
			break
		}
	}
	s.mu.Unlock()
	if ref == "" {
		return false, llm.ErrProviderNotFound
	}
	if store == nil {
		return false, nil
	}
	_, found, err := store.Get(ctx, ref)
	return found, err
}

// Subscribe registers an event listener and returns an unsubscribe func.
func (s *Service) Subscribe(fn func(Event)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	s.mu.Lock()
	idx := len(s.subscribers)
	s.subscribers = append(s.subscribers, fn)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if idx >= 0 && idx < len(s.subscribers) {
			s.subscribers[idx] = nil
		}
		s.mu.Unlock()
	}
}

func (s *Service) emit(ev Event) {
	if s == nil {
		return
	}
	s.mu.Lock()
	subs := append([]func(Event){}, s.subscribers...)
	s.mu.Unlock()
	for _, fn := range subs {
		if fn != nil {
			fn(ev)
		}
	}
}

func (s *Service) emitStateChanged() {
	s.emit(Event{Type: EventStateChanged})
}

// Snapshot returns a concurrency-safe copy of sidebar state.
func (s *Service) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{
		Providers:        append([]llm.ProviderConfig{}, s.settings.Providers...),
		ActiveProviderID: s.settings.ActiveProviderID,
		AutoApply:        s.settings.AutoApply,
		AttachDocument:   s.attachDocument,
		Generating:       s.generating,
		StatusMessage:    s.statusMessage,
		Error:            s.lastError,
		SettingsPath:     s.settingsPath,
		Messages:         make([]Message, 0, len(s.messages)),
	}
	for _, m := range s.messages {
		out.Messages = append(out.Messages, cloneMessage(m))
	}
	return out
}

// ClearConversation resets the chat history while keeping provider settings.
func (s *Service) ClearConversation() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.generating {
		s.mu.Unlock()
		return
	}
	s.messages = nil
	s.lastError = ""
	s.statusMessage = "Ready"
	s.mu.Unlock()
	s.emitStateChanged()
}

// Stop cancels the active generation, if any.
func (s *Service) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Send runs one complete user turn: context injection, streaming model calls,
// tool execution over the shared MCP registry, and write-policy enforcement.
// On user abort it returns context.Canceled with Aborted=true.
func (s *Service) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	if s == nil {
		return SendResult{}, errors.New("agent: nil service")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return SendResult{}, ErrEmptyMessage
	}

	// Reserve generation and snapshot configuration.
	s.mu.Lock()
	if s.generating {
		s.mu.Unlock()
		return SendResult{}, ErrGenerationInProgress
	}
	provider, ok := s.selectProviderLocked(req.ProviderID)
	if !ok {
		s.mu.Unlock()
		return SendResult{}, ErrNoProvider
	}
	store := s.store
	attach := s.attachDocument
	if req.AttachDocument != nil {
		attach = *req.AttachDocument
	}
	history := make([]Message, 0, len(s.messages))
	for _, m := range s.messages {
		if m.Role == RoleUser || (m.Role == RoleAssistant && strings.TrimSpace(m.Content) != "") {
			history = append(history, cloneMessage(m))
		}
	}
	genCtx, cancel := context.WithCancel(ctx)
	s.generating = true
	s.cancel = cancel
	s.lastError = ""
	s.statusMessage = "Preparing..."
	s.mu.Unlock()

	released := false
	release := func() {
		if released {
			return
		}
		released = true
		cancel()
		s.mu.Lock()
		s.generating = false
		s.cancel = nil
		s.mu.Unlock()
	}
	defer release()

	failStart := func(err error) (SendResult, error) {
		s.mu.Lock()
		s.lastError = err.Error()
		s.statusMessage = "Error: " + err.Error()
		if s.store == nil {
			s.store = store
		}
		s.mu.Unlock()
		release()
		s.emitStateChanged()
		return SendResult{}, err
	}

	// Resolve API key from SecretStore only.
	apiKey := ""
	if store != nil && provider.SecretRef != "" {
		val, found, err := store.Get(genCtx, provider.SecretRef)
		if err != nil {
			return failStart(fmt.Errorf("agent: load API key: %w", err))
		}
		if found {
			apiKey = val
		}
	}

	// Resolve current document context (default-on) through doc_read.
	var contextPayload *ContextPayload
	if attach {
		docID, blockIDs := s.resolveContextTarget(req)
		if docID != "" {
			cp, err := s.buildContext(genCtx, docID, blockIDs)
			if err != nil {
				if genCtx.Err() != nil {
					return failStart(genCtx.Err())
				}
				return failStart(fmt.Errorf("agent: build document context: %w", err))
			}
			contextPayload = cp
		}
	}

	now := time.Now().UTC()
	s.mu.Lock()
	s.msgSeq++
	userID := fmt.Sprintf("msg_%d_%d", now.UnixNano(), s.msgSeq)
	s.msgSeq++
	assistantID := fmt.Sprintf("msg_%d_%d", now.UnixNano(), s.msgSeq)
	userMsg := Message{
		ID:        userID,
		Role:      RoleUser,
		Content:   text,
		Status:    MessageStatusComplete,
		Context:   cloneContext(contextPayload),
		CreatedAt: now,
	}
	assistantMsg := Message{
		ID:        assistantID,
		Role:      RoleAssistant,
		Status:    MessageStatusStreaming,
		CreatedAt: now,
	}
	s.messages = append(s.messages, userMsg, assistantMsg)
	s.statusMessage = "Thinking..."
	s.mu.Unlock()

	startCopy := cloneMessage(assistantMsg)
	s.emit(Event{Type: EventAssistantStart, MessageID: assistantID, Message: &startCopy})
	s.emitStateChanged()

	finalizeAborted := func() (SendResult, error) {
		msg, _ := s.updateMessage(assistantID, func(m *Message) {
			m.Status = MessageStatusAborted
		})
		s.mu.Lock()
		s.statusMessage = "Stopped"
		s.mu.Unlock()
		release()
		msgCopy := cloneMessage(msg)
		s.emit(Event{Type: EventAssistantFinish, MessageID: assistantID, Message: &msgCopy, Aborted: true})
		s.emitStateChanged()
		err := genCtx.Err()
		if err == nil {
			err = context.Canceled
		}
		return SendResult{Message: userMsg, Assistant: msgCopy, Context: cloneContext(contextPayload), Aborted: true}, err
	}
	finalizeError := func(err error) (SendResult, error) {
		errText := err.Error()
		msg, _ := s.updateMessage(assistantID, func(m *Message) {
			m.Status = MessageStatusError
			m.Error = errText
		})
		s.mu.Lock()
		s.lastError = errText
		s.statusMessage = "Error: " + errText
		s.mu.Unlock()
		release()
		msgCopy := cloneMessage(msg)
		s.emit(Event{Type: EventAssistantError, MessageID: assistantID, Message: &msgCopy, Error: errText})
		s.emitStateChanged()
		return SendResult{Message: userMsg, Assistant: msgCopy, Context: cloneContext(contextPayload)}, err
	}

	// Build provider-neutral messages for the first round.
	llmMessages := make([]llm.Message, 0, len(history)+3)
	llmMessages = append(llmMessages, llm.Message{Role: "system", Content: systemPrompt})
	for _, m := range history {
		role := m.Role
		content := m.Content
		if m.Role == RoleAssistant && m.Error != "" && content == "" {
			continue
		}
		llmMessages = append(llmMessages, llm.Message{Role: role, Content: content})
	}
	llmMessages = append(llmMessages, llm.Message{Role: "user", Content: formatUserPrompt(text, contextPayload)})

	tools := toolSpecsFromDefinitions(filterLLMTools(s.registry.List()))

	for round := 0; round < MaxToolRounds; round++ {
		if genCtx.Err() != nil {
			return finalizeAborted()
		}
		autoApply := s.AutoApply()
		result, streamErr := s.client.Stream(genCtx, llm.ChatRequest{
			Provider: provider,
			APIKey:   apiKey,
			Messages: llmMessages,
			Tools:    tools,
		}, func(ev llm.StreamEvent) {
			switch ev.Type {
			case llm.EventTextDelta:
				msg, _ := s.updateMessage(assistantID, func(m *Message) {
					m.Content += ev.Text
				})
				msgCopy := cloneMessage(msg)
				s.emit(Event{Type: EventAssistantAppend, MessageID: assistantID, Message: &msgCopy, Delta: ev.Text})
			case llm.EventReasoningDelta:
				msg, _ := s.updateMessage(assistantID, func(m *Message) {
					m.Reasoning += ev.Text
				})
				msgCopy := cloneMessage(msg)
				s.emit(Event{Type: EventAssistantAppend, MessageID: assistantID, Message: &msgCopy, Delta: ev.Text, Reasoning: true})
			}
		})
		if streamErr != nil {
			if genCtx.Err() != nil || errors.Is(streamErr, context.Canceled) {
				return finalizeAborted()
			}
			return finalizeError(streamErr)
		}
		if len(result.ToolCalls) == 0 {
			msg, _ := s.updateMessage(assistantID, func(m *Message) {
				m.Status = MessageStatusComplete
			})
			s.mu.Lock()
			s.statusMessage = "Completed"
			s.mu.Unlock()
			release()
			msgCopy := cloneMessage(msg)
			s.emit(Event{Type: EventAssistantFinish, MessageID: assistantID, Message: &msgCopy})
			s.emitStateChanged()
			return SendResult{Message: userMsg, Assistant: msgCopy, Context: cloneContext(contextPayload)}, nil
		}

		// Normalize tool call IDs so assistant tool_calls and tool results match.
		for i := range result.ToolCalls {
			if strings.TrimSpace(result.ToolCalls[i].ID) == "" {
				result.ToolCalls[i].ID = fmt.Sprintf("call_%d_%d", round, i)
			}
		}
		llmMessages = append(llmMessages, llm.Message{
			Role:      "assistant",
			Content:   result.Content,
			ToolCalls: append([]llm.ToolCall{}, result.ToolCalls...),
		})

		for _, tc := range result.ToolCalls {
			if genCtx.Err() != nil {
				return finalizeAborted()
			}
			card := ToolCallCard{
				ID:           tc.ID,
				Name:         tc.Name,
				RawArguments: tc.Arguments,
				ArgsSummary:  summarizeRawArgs(tc.Arguments),
				Status:       ToolStatusRunning,
				Round:        round + 1,
			}
			card, _ = s.appendToolCard(assistantID, card)
			cardCopy := cloneToolCard(card)
			s.emit(Event{Type: EventToolStart, MessageID: assistantID, ToolCall: &cardCopy})

			args, parseErr := parseToolArguments(tc.Arguments)
			if parseErr != nil {
				resPayload := map[string]any{"code": "invalid_arguments", "message": parseErr.Error()}
				card, _ = s.updateToolCardByID(assistantID, tc.ID, func(c *ToolCallCard) {
					c.Status = ToolStatusFailed
					c.Error = parseErr.Error()
					c.ResultSummary = parseErr.Error()
					c.Result = jsonutil.CloneMap(resPayload)
				})
				cardCopy = cloneToolCard(card)
				s.emit(Event{Type: EventToolFinish, MessageID: assistantID, ToolCall: &cardCopy, Proposal: cloneProposal(card.Proposal)})
				llmMessages = append(llmMessages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Content:    callResultText(mcp.CallResult{IsError: true, Payload: resPayload}),
					IsError:    true,
				})
				continue
			}
			if !llmToolAllowed(tc.Name) {
				denyErr := fmt.Sprintf("tool %q is user-only and cannot be called by the model", tc.Name)
				resPayload := map[string]any{"code": "tool_not_allowed", "message": denyErr}
				card, _ = s.updateToolCardByID(assistantID, tc.ID, func(c *ToolCallCard) {
					c.Args = jsonutil.CloneMap(args)
					c.ArgsSummary = summarizeArgs(args)
					c.Status = ToolStatusFailed
					c.Error = denyErr
					c.ResultSummary = denyErr
					c.Result = resPayload
				})
				cardCopy = cloneToolCard(card)
				s.emit(Event{Type: EventToolFinish, MessageID: assistantID, ToolCall: &cardCopy})
				llmMessages = append(llmMessages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Content:    callResultText(mcp.CallResult{IsError: true, Payload: resPayload}),
					IsError:    true,
				})
				continue
			}
			enforceWritePolicy(tc.Name, args, autoApply)
			argsRaw, _ := json.Marshal(args)
			card, _ = s.updateToolCardByID(assistantID, tc.ID, func(c *ToolCallCard) {
				c.Args = jsonutil.CloneMap(args)
				c.ArgsSummary = summarizeArgs(args)
			})
			cardCopy = cloneToolCard(card)
			s.emit(Event{Type: EventToolUpdate, MessageID: assistantID, ToolCall: &cardCopy})

			s.mu.Lock()
			s.statusMessage = "Running tool: " + tc.Name
			s.mu.Unlock()
			callRes := s.registry.CallJSON(genCtx, tc.Name, argsRaw)
			if genCtx.Err() != nil {
				return finalizeAborted()
			}
			resultMap, _ := callRes.Payload.(map[string]any)
			resultSummary := summarizeCallResult(callRes)
			var proposalCard *ProposalCard
			if !callRes.IsError && resultMap != nil {
				proposalCard = proposalFromResult(resultMap)
			}
			errText := ""
			if callRes.IsError {
				if resultMap != nil {
					if msg, ok := resultMap["message"].(string); ok && msg != "" {
						errText = msg
					}
				}
				if errText == "" {
					errText = callRes.Text()
				}
			}
			card, _ = s.updateToolCardByID(assistantID, tc.ID, func(c *ToolCallCard) {
				if callRes.IsError {
					c.Status = ToolStatusFailed
					c.Error = errText
				} else {
					c.Status = ToolStatusSucceeded
				}
				c.Result = jsonutil.CloneMap(resultMap)
				c.ResultSummary = resultSummary
				c.Proposal = cloneProposal(proposalCard)
			})
			cardCopy = cloneToolCard(card)
			s.emit(Event{Type: EventToolFinish, MessageID: assistantID, ToolCall: &cardCopy, Proposal: cloneProposal(cardCopy.Proposal)})

			llmMessages = append(llmMessages, llm.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    callResultText(callRes),
				IsError:    callRes.IsError,
			})
		}
		s.mu.Lock()
		s.statusMessage = "Thinking..."
		s.mu.Unlock()
	}

	return finalizeError(fmt.Errorf("agent: tool calling exceeded maximum of %d rounds", MaxToolRounds))
}

func (s *Service) selectProviderLocked(providerID string) (llm.ProviderConfig, bool) {
	id := strings.TrimSpace(providerID)
	if id == "" {
		id = s.settings.ActiveProviderID
	}
	if id == "" && len(s.settings.Providers) > 0 {
		return s.settings.Providers[0], true
	}
	for _, p := range s.settings.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return llm.ProviderConfig{}, false
}

func (s *Service) resolveContextTarget(req SendRequest) (string, []string) {
	var activeDoc string
	var activeBlocks []string
	if s.ctxProvider != nil {
		activeDoc, activeBlocks = s.ctxProvider.ActiveDocumentContext()
	}
	docID := strings.TrimSpace(req.DocumentID)
	blocks := append([]string{}, req.BlockIDs...)
	if docID == "" {
		docID = strings.TrimSpace(activeDoc)
		if len(blocks) == 0 {
			blocks = append([]string{}, activeBlocks...)
		}
	} else if len(blocks) == 0 && docID == strings.TrimSpace(activeDoc) {
		blocks = append([]string{}, activeBlocks...)
	}
	cleaned := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b = strings.TrimSpace(b); b != "" {
			cleaned = append(cleaned, b)
		}
	}
	return docID, cleaned
}

func (s *Service) buildContext(ctx context.Context, docID string, blockIDs []string) (*ContextPayload, error) {
	args := map[string]any{
		"doc_id": docID,
		"format": "markdown_annotated",
	}
	if len(blockIDs) > 0 {
		args["block_ids"] = blockIDs
	}
	res := s.registry.Call(ctx, mcp.ToolDocRead, args)
	if res.IsError {
		return nil, errors.New(callErrorText(res))
	}
	payload, _ := res.Payload.(map[string]any)
	if payload == nil {
		return nil, errors.New("doc_read returned no payload")
	}
	content, _ := payload["content"].(string)
	title, _ := payload["title"].(string)
	docIDOut, _ := payload["doc_id"].(string)
	if docIDOut == "" {
		docIDOut = docID
	}
	format, _ := payload["format"].(string)
	if format == "" {
		format = "markdown_annotated"
	}
	return &ContextPayload{
		DocID:    docIDOut,
		DocTitle: title,
		Rev:      jsonutil.ToInt64OrZero(payload["rev"]),
		BlockIDs: append([]string{}, blockIDs...),
		Format:   format,
		Markdown: content,
	}, nil
}

func formatUserPrompt(text string, cp *ContextPayload) string {
	if cp == nil {
		return text
	}
	var b strings.Builder
	b.WriteString("[谷塔 Current Document Context]\n")
	fmt.Fprintf(&b, "document_id: %s\n", cp.DocID)
	if cp.DocTitle != "" {
		fmt.Fprintf(&b, "title: %s\n", cp.DocTitle)
	}
	fmt.Fprintf(&b, "rev: %d\n", cp.Rev)
	if len(cp.BlockIDs) > 0 {
		fmt.Fprintf(&b, "selected_block_ids: %s\n", strings.Join(cp.BlockIDs, ", "))
	}
	fmt.Fprintf(&b, "format: %s\n", cp.Format)
	b.WriteString("markdown_annotated:\n")
	b.WriteString(cp.Markdown)
	b.WriteString("\n[/谷塔 Current Document Context]\n\n")
	b.WriteString("User message:\n")
	b.WriteString(text)
	return b.String()
}

// llmToolAllowed is the model-facing tool allowlist. proposal_resolve accepts,
// rejects or merges pending proposals and is a user-review action, so the model
// must neither see it in its tool list nor be able to invoke it during
// execution (defense-in-depth, independent of the auto-apply toggle).
// doc_patch_blocks and doc_update_meta remain exposed but are forced to
// propose/apply by enforceWritePolicy; doc_create and doc_import only create new
// nodes directly, which the ticket-10 write contract explicitly allows.
func llmToolAllowed(name string) bool {
	switch name {
	case mcp.ToolProposalResolve:
		return false
	default:
		return true
	}
}

func filterLLMTools(defs []mcp.ToolDefinition) []mcp.ToolDefinition {
	out := make([]mcp.ToolDefinition, 0, len(defs))
	for _, d := range defs {
		if llmToolAllowed(d.Name) {
			out = append(out, d)
		}
	}
	return out
}

func toolSpecsFromDefinitions(defs []mcp.ToolDefinition) []llm.ToolSpec {
	out := make([]llm.ToolSpec, 0, len(defs))
	for _, d := range defs {
		out = append(out, llm.ToolSpec{
			Name:        d.Name,
			Description: d.Description,
			InputSchema: d.InputSchema,
		})
	}
	return out
}

// enforceWritePolicy enforces the default propose boundary for existing-doc
// writes regardless of the mode requested by the model. doc_create and other
// tools are untouched. Auto-apply forces mode=apply.
func enforceWritePolicy(tool string, args map[string]any, autoApply bool) {
	if args == nil {
		return
	}
	switch tool {
	case mcp.ToolDocPatchBlocks, mcp.ToolDocUpdateMeta:
		if autoApply {
			args["mode"] = app.PatchModeApply
		} else {
			args["mode"] = app.PatchModePropose
		}
	}
}

func parseToolArguments(raw string) (map[string]any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return map[string]any{}, nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(trimmed), &args); err != nil {
		return nil, fmt.Errorf("arguments must be a JSON object: %w", err)
	}
	if args == nil {
		args = map[string]any{}
	}
	return args, nil
}

func summarizeRawArgs(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "{}"
	}
	return truncate(trimmed, 240)
}

func summarizeArgs(args map[string]any) string {
	raw, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return truncate(string(raw), 240)
}

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func callResultText(res mcp.CallResult) string {
	return res.Text()
}

func callErrorText(res mcp.CallResult) string {
	if m, ok := res.Payload.(map[string]any); ok {
		if msg, ok := m["message"].(string); ok && msg != "" {
			return msg
		}
	}
	return res.Text()
}

func summarizeCallResult(res mcp.CallResult) string {
	if res.IsError {
		return truncate(callErrorText(res), 240)
	}
	if m, ok := res.Payload.(map[string]any); ok {
		if rawProp, ok := m["proposal"].(map[string]any); ok {
			id, _ := rawProp["id"].(string)
			kind, _ := rawProp["kind"].(string)
			status, _ := rawProp["status"].(string)
			if status == "" {
				status = ProposalCardStatusPending
			}
			if id != "" {
				return truncate(fmt.Sprintf("proposal %s (%s) %s", id, kind, status), 240)
			}
		}
		if applied, _ := m["applied"].(bool); applied {
			return truncate(fmt.Sprintf("applied rev=%v", m["rev"]), 240)
		}
	}
	return truncate(res.Text(), 300)
}

func proposalFromResult(payload map[string]any) *ProposalCard {
	rawProp, ok := payload["proposal"].(map[string]any)
	if !ok || rawProp == nil {
		return nil
	}
	id, _ := rawProp["id"].(string)
	if id == "" {
		return nil
	}
	kind, _ := rawProp["kind"].(string)
	docID, _ := rawProp["doc_id"].(string)
	docTitle, _ := rawProp["doc_title"].(string)
	summary, _ := rawProp["summary"].(string)
	status, _ := rawProp["status"].(string)
	if status == "" {
		status = ProposalCardStatusPending
	}
	mode, _ := payload["mode"].(string)
	baseRev := jsonutil.ToInt64OrZero(rawProp["base_rev"])
	return &ProposalCard{
		ID:       id,
		Kind:     kind,
		DocID:    docID,
		DocTitle: docTitle,
		BaseRev:  baseRev,
		Mode:     mode,
		Summary:  summary,
		Status:   status,
		Actions: []string{
			ProposalActionOpenDiff,
			ProposalActionAccept,
			ProposalActionReject,
		},
	}
}

// OpenProposalDiff opens the ticket-08 KdocDiffView review for a proposal.
func (s *Service) OpenProposalDiff(ctx context.Context, proposalID string) (map[string]any, error) {
	if s == nil {
		return nil, errors.New("agent: nil service")
	}
	if s.ui == nil {
		return nil, errors.New("agent: proposal diff UI is unavailable")
	}
	info, err := s.ui.OpenDiff(ctx, strings.TrimSpace(proposalID))
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.statusMessage = "Error: " + err.Error()
		s.mu.Unlock()
		s.emitStateChanged()
		return nil, err
	}
	stale, _ := info["stale"].(bool)
	if stale {
		s.updateProposalCards(proposalID, func(p *ProposalCard) {
			p.Stale = true
			p.Status = ProposalCardStatusNeedsMerge
		})
	}
	s.emitStateChanged()
	return info, nil
}

// AcceptProposal quickly accepts a proposal card, routing stale proposals to
// the diff merge view and never silently overwriting newer local edits.
func (s *Service) AcceptProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if s == nil {
		return app.ProposalResolveResult{}, errors.New("agent: nil service")
	}
	proposalID = strings.TrimSpace(proposalID)
	var res app.ProposalResolveResult
	var err error
	if driver, ok := s.ui.(ProposalActionDriver); ok {
		res, err = driver.AcceptProposal(ctx, proposalID)
	} else {
		res, err = s.app.ResolveProposal(ctx, app.ProposalResolveRequest{
			ProposalID: proposalID,
			Action:     "accept",
		})
		if err == nil && res.Status == "stale" && res.RequiresMerge && s.ui != nil {
			_, _ = s.ui.OpenDiff(ctx, proposalID)
		}
		if err == nil && res.Status == "accepted" && res.Node != nil && s.ui != nil {
			_, _ = s.ui.ApplyDocument(ctx, res.Node)
		}
	}
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.statusMessage = "Error: " + err.Error()
		s.mu.Unlock()
		s.emitStateChanged()
		return res, err
	}
	s.updateProposalCards(proposalID, func(p *ProposalCard) {
		switch res.Status {
		case "accepted":
			p.Status = ProposalCardStatusAccepted
			p.Stale = false
		case "rejected":
			p.Status = ProposalCardStatusRejected
		case "stale":
			p.Status = ProposalCardStatusNeedsMerge
			p.Stale = true
		}
	})
	s.mu.Lock()
	switch res.Status {
	case "accepted":
		s.statusMessage = "Proposal accepted"
	case "stale":
		s.statusMessage = "Proposal requires merge review"
	default:
		s.statusMessage = "Proposal " + res.Status
	}
	s.lastError = ""
	s.mu.Unlock()
	s.emitStateChanged()
	return res, nil
}

// RejectProposal rejects a pending proposal and updates chat cards.
func (s *Service) RejectProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if s == nil {
		return app.ProposalResolveResult{}, errors.New("agent: nil service")
	}
	proposalID = strings.TrimSpace(proposalID)
	var res app.ProposalResolveResult
	var err error
	if driver, ok := s.ui.(ProposalActionDriver); ok {
		res, err = driver.RejectProposal(ctx, proposalID)
	} else {
		res, err = s.app.ResolveProposal(ctx, app.ProposalResolveRequest{
			ProposalID: proposalID,
			Action:     "reject",
		})
	}
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.statusMessage = "Error: " + err.Error()
		s.mu.Unlock()
		s.emitStateChanged()
		return res, err
	}
	s.updateProposalCards(proposalID, func(p *ProposalCard) {
		p.Status = ProposalCardStatusRejected
	})
	s.mu.Lock()
	s.statusMessage = "Proposal rejected"
	s.lastError = ""
	s.mu.Unlock()
	s.emitStateChanged()
	return res, nil
}

func (s *Service) updateProposalCards(proposalID string, fn func(*ProposalCard)) {
	if s == nil || proposalID == "" {
		return
	}
	s.mu.Lock()
	for mi := range s.messages {
		for ci := range s.messages[mi].ToolCalls {
			card := &s.messages[mi].ToolCalls[ci]
			if card.Proposal != nil && card.Proposal.ID == proposalID {
				fn(card.Proposal)
			}
		}
	}
	s.mu.Unlock()
}

// --- state helpers ---

func (s *Service) updateMessage(id string, fn func(*Message)) (Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if s.messages[i].ID == id {
			fn(&s.messages[i])
			return cloneMessage(s.messages[i]), true
		}
	}
	return Message{}, false
}

func (s *Service) appendToolCard(msgID string, card ToolCallCard) (ToolCallCard, Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if s.messages[i].ID == msgID {
			s.messages[i].ToolCalls = append(s.messages[i].ToolCalls, card)
			return cloneToolCard(card), cloneMessage(s.messages[i])
		}
	}
	return card, Message{}
}

func (s *Service) updateToolCardByID(msgID, cardID string, fn func(*ToolCallCard)) (ToolCallCard, Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if s.messages[i].ID != msgID {
			continue
		}
		for j := range s.messages[i].ToolCalls {
			if s.messages[i].ToolCalls[j].ID == cardID {
				fn(&s.messages[i].ToolCalls[j])
				return cloneToolCard(s.messages[i].ToolCalls[j]), cloneMessage(s.messages[i])
			}
		}
	}
	return ToolCallCard{}, Message{}
}

// --- cloning / conversion helpers ---

func cloneSettings(in llm.Settings) llm.Settings {
	out := in
	out.Providers = append([]llm.ProviderConfig{}, in.Providers...)
	return out
}

func cloneContext(cp *ContextPayload) *ContextPayload {
	if cp == nil {
		return nil
	}
	cpOut := *cp
	cpOut.BlockIDs = append([]string{}, cp.BlockIDs...)
	return &cpOut
}

func cloneProposal(p *ProposalCard) *ProposalCard {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Actions = append([]string{}, p.Actions...)
	return &cp
}

func cloneToolCard(c ToolCallCard) ToolCallCard {
	cp := c
	cp.Args = jsonutil.CloneMap(c.Args)
	cp.Result = jsonutil.CloneMap(c.Result)
	cp.Proposal = cloneProposal(c.Proposal)
	return cp
}

func cloneMessage(m Message) Message {
	cp := m
	cp.Context = cloneContext(m.Context)
	if len(m.ToolCalls) > 0 {
		cp.ToolCalls = make([]ToolCallCard, 0, len(m.ToolCalls))
		for _, card := range m.ToolCalls {
			cp.ToolCalls = append(cp.ToolCalls, cloneToolCard(card))
		}
	} else {
		cp.ToolCalls = nil
	}
	return cp
}
