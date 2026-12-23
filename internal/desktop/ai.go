package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/internal/agent"
	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/llm"
	"github.com/jacktea/gota/internal/mcp"
)

var (
	aiSidebarSt = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.Background(s.Palette.Surface),
	)
	aiMessageSt = s.Of(
		s.Padding(8, 10),
		s.Gap(4),
		s.Radius(6),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	aiToolCardSt = s.Of(
		s.Padding(6, 8),
		s.Gap(2),
		s.Radius(6),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
)

// AIProviderInput is the settings/UI input for adding or editing a provider.
// APIKey is written only to secretstore.Store and never persisted in settings.
type AIProviderInput struct {
	ID          string  `json:"id,omitempty"`
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	BaseURL     string  `json:"base_url,omitempty"`
	Model       string  `json:"model"`
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
	APIKey      string  `json:"api_key,omitempty"`
}

func providersEqual(a, b []llm.ProviderConfig) bool {
	return reflect.DeepEqual(a, b)
}

func messagesEqual(a, b []agent.Message) bool {
	return reflect.DeepEqual(a, b)
}

// SetAISettingsPath overrides the local AI settings file path (tests and
// custom deployments). Call before the first AI operation.
func (st *ShellState) SetAISettingsPath(path string) {
	if st == nil {
		return
	}
	st.aiMu.Lock()
	st.aiSettingsPath = strings.TrimSpace(path)
	st.aiService = nil
	st.aiMu.Unlock()
}

// SetAIHTTPClient overrides the HTTP client used for LLM requests (tests).
func (st *ShellState) SetAIHTTPClient(hc *http.Client) {
	if st == nil {
		return
	}
	st.aiMu.Lock()
	st.aiHTTPClient = hc
	st.aiService = nil
	st.aiMu.Unlock()
}

// ensureAIService lazily constructs the sidebar service over the active app
// and shared MCP tool registry.
func (st *ShellState) ensureAIService() (*agent.Service, error) {
	if st == nil || st.app == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	st.aiMu.Lock()
	if st.aiService != nil {
		svc := st.aiService
		st.aiMu.Unlock()
		return svc, nil
	}
	settingsPath := st.aiSettingsPath
	store := st.secretStore
	if store == nil {
		store = st.app.SecretStore()
	}
	httpClient := st.aiHTTPClient
	registry := mcp.NewRegistry()
	if err := mcp.RegisterCoreTools(registry, st.app, st); err != nil {
		st.aiMu.Unlock()
		return nil, fmt.Errorf("desktop: register AI tools: %w", err)
	}
	svc, err := agent.NewService(agent.Options{
		App:             st.app,
		Registry:        registry,
		UI:              st,
		SecretStore:     store,
		SettingsPath:    settingsPath,
		HTTPClient:      httpClient,
		ContextProvider: st,
	})
	if err != nil {
		st.aiMu.Unlock()
		return nil, err
	}
	st.aiService = svc
	st.aiMu.Unlock()
	svc.Subscribe(func(ev agent.Event) {
		st.syncAISignals(svc)
	})
	st.syncAISignals(svc)
	return svc, nil
}

// AIService returns the lazily-created AI sidebar service.
func (st *ShellState) AIService() (*agent.Service, error) {
	return st.ensureAIService()
}

func (st *ShellState) syncAISignals(svc *agent.Service) {
	if st == nil || svc == nil {
		return
	}
	snap := svc.Snapshot()
	st.publish(func() {
		st.AIProviders.Set(snap.Providers)
		st.AIActiveProviderID.Set(snap.ActiveProviderID)
		st.AIAutoApply.Set(snap.AutoApply)
		st.AIAttachDocument.Set(snap.AttachDocument)
		st.AIMessages.Set(snap.Messages)
		st.AIGenerating.Set(snap.Generating)
		st.AIStatus.Set(snap.StatusMessage)
		st.AIError.Set(snap.Error)
	})
}

// ActiveDocumentContext implements agent.ContextProvider using the currently
// active editor tab plus selected block IDs captured from the frontend editor
// selection hook (or explicit API calls). Empty block IDs select the whole
// document; an unset selection toggle also falls back to the whole document.
func (st *ShellState) ActiveDocumentContext() (string, []string) {
	if st == nil {
		return "", nil
	}
	st.tabMu.Lock()
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	docID := ""
	if active != nil {
		docID = active.DocID
	}
	st.aiMu.Lock()
	blocks := append([]string{}, st.aiSelectedBlocks...)
	blocksDocID := st.aiSelectedBlocksDocID
	st.aiMu.Unlock()
	if blocksDocID != "" && blocksDocID != docID {
		blocks = nil
	}
	if st.AIAttachSelection != nil && !st.AIAttachSelection.Peek() {
		blocks = nil
	}
	return docID, blocks
}

func normalizeAISelectedBlocks(blockIDs []string) []string {
	seen := make(map[string]bool, len(blockIDs))
	cleaned := make([]string, 0, len(blockIDs))
	for _, id := range blockIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cleaned = append(cleaned, id)
	}
	return cleaned
}

func (st *ShellState) activeDocIDForAI() string {
	if st == nil {
		return ""
	}
	st.tabMu.Lock()
	active := st.activeTabCopyLocked()
	st.tabMu.Unlock()
	if active == nil {
		return ""
	}
	return active.DocID
}

// SetAISelectedBlocks sets selected block IDs to include in attached document
// context for the currently active document (empty selects the whole document).
func (st *ShellState) SetAISelectedBlocks(blockIDs []string) {
	if st == nil {
		return
	}
	cleaned := normalizeAISelectedBlocks(blockIDs)
	docID := st.activeDocIDForAI()
	st.aiMu.Lock()
	st.aiSelectedBlocks = cleaned
	st.aiSelectedBlocksDocID = docID
	st.aiMu.Unlock()
	if st.AISelectedBlockIDs != nil {
		cp := append([]string{}, cleaned...)
		st.publish(func() { st.AISelectedBlockIDs.Set(cp) })
	}
}

// UpdateEditorSelection receives editor selection block IDs captured by the
// frontend host and stores them for the matching active document.
func (st *ShellState) UpdateEditorSelection(docID string, blockIDs []string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return nil
	}
	activeDoc := st.activeDocIDForAI()
	if activeDoc != docID {
		// Ignore stale selection events from a tab that is no longer active.
		return nil
	}
	cleaned := normalizeAISelectedBlocks(blockIDs)
	st.aiMu.Lock()
	same := st.aiSelectedBlocksDocID == docID && len(st.aiSelectedBlocks) == len(cleaned)
	if same {
		for i := range cleaned {
			if st.aiSelectedBlocks[i] != cleaned[i] {
				same = false
				break
			}
		}
	}
	if same {
		st.aiMu.Unlock()
		return nil
	}
	st.aiSelectedBlocks = cleaned
	st.aiSelectedBlocksDocID = docID
	st.aiMu.Unlock()
	if st.AISelectedBlockIDs != nil {
		cp := append([]string{}, cleaned...)
		st.publish(func() { st.AISelectedBlockIDs.Set(cp) })
	}
	return nil
}

// ClearAISelectedBlocks clears the selected block context so AI context falls
// back to the whole active document (when document context attachment is on).
func (st *ShellState) ClearAISelectedBlocks() {
	if st == nil {
		return
	}
	st.aiMu.Lock()
	st.aiSelectedBlocks = nil
	st.aiSelectedBlocksDocID = ""
	st.aiMu.Unlock()
	if st.AISelectedBlockIDs != nil {
		st.publish(func() { st.AISelectedBlockIDs.Set([]string(nil)) })
	}
}

// SetAIAttachSelection toggles whether selected block IDs are attached as the
// focused document context (when off, the whole document is attached instead).
func (st *ShellState) SetAIAttachSelection(enabled bool) {
	if st == nil {
		return
	}
	if st.AIAttachSelection != nil {
		st.publish(func() { st.AIAttachSelection.Set(enabled) })
	}
}

func (st *ShellState) clearAISelectionForDoc(docID string) {
	if st == nil {
		return
	}
	st.aiMu.Lock()
	changed := st.aiSelectedBlocksDocID != "" && st.aiSelectedBlocksDocID != strings.TrimSpace(docID)
	if changed {
		st.aiSelectedBlocks = nil
		st.aiSelectedBlocksDocID = ""
	}
	st.aiMu.Unlock()
	if changed && st.AISelectedBlockIDs != nil {
		st.publish(func() { st.AISelectedBlockIDs.Set([]string(nil)) })
	}
}

// AISelectedBlocks returns a copy of the selected context block IDs.
func (st *ShellState) AISelectedBlocks() []string {
	if st == nil {
		return nil
	}
	st.aiMu.Lock()
	defer st.aiMu.Unlock()
	return append([]string{}, st.aiSelectedBlocks...)
}

// ListAIProviders returns configured AI providers.
func (st *ShellState) ListAIProviders(ctx context.Context) ([]llm.ProviderConfig, error) {
	svc, err := st.ensureAIService()
	if err != nil {
		return nil, err
	}
	return svc.Providers(), nil
}

// SaveAIProvider adds/updates a provider and stores its API key in SecretStore.
func (st *ShellState) SaveAIProvider(ctx context.Context, input AIProviderInput) (llm.ProviderConfig, error) {
	svc, err := st.ensureAIService()
	if err != nil {
		return llm.ProviderConfig{}, err
	}
	cfg, err := svc.UpsertProvider(ctx, llm.ProviderConfig{
		ID:          strings.TrimSpace(input.ID),
		Name:        input.Name,
		Type:        llm.ProviderType(strings.TrimSpace(input.Type)),
		BaseURL:     input.BaseURL,
		Model:       input.Model,
		Temperature: input.Temperature,
		MaxTokens:   input.MaxTokens,
	}, input.APIKey)
	if err != nil {
		st.setAIError(err)
		return llm.ProviderConfig{}, err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	return cfg, nil
}

// DeleteAIProvider removes a provider (and its stored secret).
func (st *ShellState) DeleteAIProvider(ctx context.Context, id string) error {
	svc, err := st.ensureAIService()
	if err != nil {
		return err
	}
	if err := svc.DeleteProvider(ctx, id); err != nil {
		st.setAIError(err)
		return err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	return nil
}

// SetActiveAIProvider switches the active provider.
func (st *ShellState) SetActiveAIProvider(ctx context.Context, id string) error {
	svc, err := st.ensureAIService()
	if err != nil {
		return err
	}
	if err := svc.SetActiveProvider(ctx, id); err != nil {
		st.setAIError(err)
		return err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	return nil
}

// SetAIAutoApply persists the write policy toggle (false = default propose).
func (st *ShellState) SetAIAutoApply(ctx context.Context, enabled bool) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	svc, err := st.ensureAIService()
	if err != nil {
		return err
	}
	if err := svc.SetAutoApply(ctx, enabled); err != nil {
		st.setAIError(err)
		return err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	return nil
}

// SetAIAttachDocument toggles default current-document context injection.
func (st *ShellState) SetAIAttachDocument(enabled bool) {
	if st == nil {
		return
	}
	if svc, err := st.ensureAIService(); err == nil {
		svc.SetAttachDocument(enabled)
	}
	st.publish(func() { st.AIAttachDocument.Set(enabled) })
}

// SendAIMessage runs one AI chat turn using the configured provider and tools.
func (st *ShellState) SendAIMessage(ctx context.Context, text string) (agent.SendResult, error) {
	if st == nil {
		return agent.SendResult{}, errors.New("desktop: missing shell state")
	}
	svc, err := st.ensureAIService()
	if err != nil {
		st.setAIError(err)
		return agent.SendResult{}, err
	}
	attach := st.AIAttachDocument.Peek()
	res, err := svc.Send(ctx, agent.SendRequest{
		Text:           text,
		AttachDocument: &attach,
	})
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		st.setAIError(err)
	}
	st.syncAISignals(svc)
	return res, err
}

// StopAIGeneration aborts the in-flight assistant response.
func (st *ShellState) StopAIGeneration() {
	if st == nil {
		return
	}
	if svc, err := st.ensureAIService(); err == nil {
		svc.Stop()
	}
}

// ClearAIConversation resets the sidebar chat history.
func (st *ShellState) ClearAIConversation() {
	if st == nil {
		return
	}
	if svc, err := st.ensureAIService(); err == nil {
		svc.ClearConversation()
		st.syncAISignals(svc)
	}
}

// AISnapshot returns the current sidebar snapshot.
func (st *ShellState) AISnapshot(ctx context.Context) (agent.Snapshot, error) {
	svc, err := st.ensureAIService()
	if err != nil {
		return agent.Snapshot{}, err
	}
	return svc.Snapshot(), nil
}

// OpenAIProposalDiff opens the ticket-08 proposal diff review from a chat card.
func (st *ShellState) OpenAIProposalDiff(ctx context.Context, proposalID string) (map[string]any, error) {
	svc, err := st.ensureAIService()
	if err != nil {
		return nil, err
	}
	info, err := svc.OpenProposalDiff(ctx, proposalID)
	if err != nil {
		st.setAIError(err)
		return nil, err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	return info, nil
}

// AcceptAIProposal accepts a proposal from a chat card; stale proposals route
// to the diff merge view instead of overwriting newer local edits.
func (st *ShellState) AcceptAIProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	svc, err := st.ensureAIService()
	if err != nil {
		return app.ProposalResolveResult{}, err
	}
	res, err := svc.AcceptProposal(ctx, proposalID)
	if err != nil {
		st.setAIError(err)
		return res, err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	_ = st.refreshProposals(ctx)
	return res, nil
}

// RejectAIProposal rejects a proposal from a chat card.
func (st *ShellState) RejectAIProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	svc, err := st.ensureAIService()
	if err != nil {
		return app.ProposalResolveResult{}, err
	}
	res, err := svc.RejectProposal(ctx, proposalID)
	if err != nil {
		st.setAIError(err)
		return res, err
	}
	st.clearAIError()
	st.syncAISignals(svc)
	_ = st.refreshProposals(ctx)
	return res, nil
}

func (st *ShellState) setAIError(err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	st.publish(func() {
		st.AIError.Set(msg)
		st.AIStatus.Set("Error: " + msg)
	})
}

func (st *ShellState) clearAIError() {
	st.publish(func() { st.AIError.Set("") })
}

// --- provider form / native UI helpers ---

// ResetAIProviderForm clears the provider settings dialog inputs for a new
// OpenAI-Compatible provider.
func (st *ShellState) ResetAIProviderForm() {
	if st == nil {
		return
	}
	st.publish(func() {
		st.AIProviderEditID.Set("")
		st.AIProviderNameInput.Set("")
		st.AIProviderTypeInput.Set(string(llm.ProviderOpenAICompatible))
		st.AIProviderBaseURLInput.Set("")
		st.AIProviderModelInput.Set("")
		st.AIProviderTemperatureInput.Set("0.7")
		st.AIProviderMaxTokensInput.Set("2048")
		st.AIProviderAPIKeyInput.Set("")
	})
}

// EditAIProviderToForm loads an existing provider into the settings dialog
// inputs. The API key input stays empty (existing secret is preserved).
func (st *ShellState) EditAIProviderToForm(providerID string) error {
	if st == nil {
		return errors.New("desktop: missing shell state")
	}
	providers, err := st.ListAIProviders(context.Background())
	if err != nil {
		return err
	}
	for _, p := range providers {
		if p.ID != strings.TrimSpace(providerID) {
			continue
		}
		st.publish(func() {
			st.AIProviderEditID.Set(p.ID)
			st.AIProviderNameInput.Set(p.Name)
			st.AIProviderTypeInput.Set(string(p.Type))
			st.AIProviderBaseURLInput.Set(p.BaseURL)
			st.AIProviderModelInput.Set(p.Model)
			st.AIProviderTemperatureInput.Set(strconv.FormatFloat(p.Temperature, 'f', -1, 64))
			maxTokens := p.MaxTokens
			if maxTokens <= 0 {
				maxTokens = 2048
			}
			st.AIProviderMaxTokensInput.Set(strconv.Itoa(maxTokens))
			st.AIProviderAPIKeyInput.Set("")
		})
		return nil
	}
	return llm.ErrProviderNotFound
}

// SaveAIProviderFromInput parses the provider form signals and saves the
// provider, writing the API key only to SecretStore.
func (st *ShellState) SaveAIProviderFromInput(ctx context.Context) (llm.ProviderConfig, error) {
	if st == nil {
		return llm.ProviderConfig{}, errors.New("desktop: missing shell state")
	}
	tempRaw := strings.TrimSpace(st.AIProviderTemperatureInput.Peek())
	temp := 0.7
	if tempRaw != "" {
		parsed, err := strconv.ParseFloat(tempRaw, 64)
		if err != nil {
			err = fmt.Errorf("temperature must be a number: %w", err)
			st.setAIError(err)
			return llm.ProviderConfig{}, err
		}
		temp = parsed
	}
	maxTokens := 0
	if raw := strings.TrimSpace(st.AIProviderMaxTokensInput.Peek()); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			err = errors.New("max tokens must be a non-negative integer")
			st.setAIError(err)
			return llm.ProviderConfig{}, err
		}
		maxTokens = parsed
	}
	cfg, err := st.SaveAIProvider(ctx, AIProviderInput{
		ID:          st.AIProviderEditID.Peek(),
		Name:        st.AIProviderNameInput.Peek(),
		Type:        st.AIProviderTypeInput.Peek(),
		BaseURL:     st.AIProviderBaseURLInput.Peek(),
		Model:       st.AIProviderModelInput.Peek(),
		Temperature: temp,
		MaxTokens:   maxTokens,
		APIKey:      st.AIProviderAPIKeyInput.Peek(),
	})
	if err != nil {
		return cfg, err
	}
	st.publish(func() {
		st.AIProviderAPIKeyInput.Set("")
		st.AIProviderDialogOpen.Set(false)
		st.AISettingsFeedback.Set(fmt.Sprintf(textsForLocale(st.Locale.Peek()).AIProviderSavedMsg, cfg.Name))
	})
	return cfg, nil
}

// --- native UI event handlers ---

func (st *ShellState) ToggleAISidebarFromUI() {
	if st == nil {
		return
	}
	st.AISidebarOpen.Update(func(open bool) bool { return !open })
}

func (st *ShellState) OpenAIProviderDialogFromUI() {
	st.ResetAIProviderForm()
	st.publish(func() { st.AISettingsFeedback.Set("") })
	st.OpenSettingsTab(SettingsTabAI)
}

func (st *ShellState) NewAIProviderFromUI() {
	st.ResetAIProviderForm()
}

func (st *ShellState) EditAIProviderFromUI(id string) {
	_ = st.EditAIProviderToForm(id)
}

func (st *ShellState) SetAIProviderTypeFromUI(providerType string) {
	st.publish(func() { st.AIProviderTypeInput.Set(providerType) })
}

func (st *ShellState) SaveAIProviderFromUI() {
	go func() {
		_, _ = st.SaveAIProviderFromInput(context.Background())
	}()
}

func (st *ShellState) SetActiveAIProviderFromUI(id string) {
	go func() {
		_ = st.SetActiveAIProvider(context.Background(), id)
	}()
}

func (st *ShellState) DeleteAIProviderFromUI(id string) {
	go func() {
		_ = st.DeleteAIProvider(context.Background(), id)
	}()
}

func (st *ShellState) ToggleAIAutoApplyFromUI() {
	go func() {
		_ = st.SetAIAutoApply(context.Background(), !st.AIAutoApply.Peek())
	}()
}

func (st *ShellState) ToggleAIAttachDocumentFromUI() {
	st.SetAIAttachDocument(!st.AIAttachDocument.Peek())
}

func (st *ShellState) ToggleAIAttachSelectionFromUI() {
	if st == nil {
		return
	}
	st.SetAIAttachSelection(!st.AIAttachSelection.Peek())
}

func (st *ShellState) ClearAISelectedBlocksFromUI() {
	st.ClearAISelectedBlocks()
}

func (st *ShellState) SendAIMessageFromUI() {
	text := strings.TrimSpace(st.AIInput.Peek())
	if text == "" {
		return
	}
	st.publish(func() { st.AIInput.Set("") })
	go func() {
		_, _ = st.SendAIMessage(context.Background(), text)
	}()
}

func (st *ShellState) StopAIGenerationFromUI() {
	go st.StopAIGeneration()
}

func (st *ShellState) ClearAIConversationFromUI() {
	go st.ClearAIConversation()
}

func (st *ShellState) OpenAIProposalDiffFromUI(proposalID string) {
	go func() { _, _ = st.OpenAIProposalDiff(context.Background(), proposalID) }()
}

func (st *ShellState) AcceptAIProposalFromUI(proposalID string) {
	go func() { _, _ = st.AcceptAIProposal(context.Background(), proposalID) }()
}

func (st *ShellState) RejectAIProposalFromUI(proposalID string) {
	go func() { _, _ = st.RejectAIProposal(context.Background(), proposalID) }()
}

// --- HostBridge bindings ---

// GetAIProviders lists configured chat providers.
func (b *HostBridge) GetAIProviders(ctx context.Context) ([]llm.ProviderConfig, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.ListAIProviders(ctx)
}

// SaveAIProvider adds/updates a provider (API key stored via SecretStore only).
func (b *HostBridge) SaveAIProvider(ctx context.Context, input AIProviderInput) (llm.ProviderConfig, error) {
	if b == nil || b.state == nil {
		return llm.ProviderConfig{}, errors.New("desktop: missing shell state")
	}
	return b.state.SaveAIProvider(ctx, input)
}

// DeleteAIProvider removes a provider.
func (b *HostBridge) DeleteAIProvider(ctx context.Context, id string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.DeleteAIProvider(ctx, id)
}

// SetActiveAIProvider switches active provider.
func (b *HostBridge) SetActiveAIProvider(ctx context.Context, id string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.SetActiveAIProvider(ctx, id)
}

// SetAIAutoApply persists the AI write policy toggle.
func (b *HostBridge) SetAIAutoApply(ctx context.Context, enabled bool) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.SetAIAutoApply(ctx, enabled)
}

// SetAIAttachDocument toggles default current-document context attachment.
func (b *HostBridge) SetAIAttachDocument(_ context.Context, enabled bool) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.SetAIAttachDocument(enabled)
	return nil
}

// SetAISelectedBlocks selects block IDs to attach as document context.
func (b *HostBridge) SetAISelectedBlocks(_ context.Context, blockIDs []string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.SetAISelectedBlocks(blockIDs)
	return nil
}

// UpdateEditorSelection receives live editor selection block IDs from the
// frontend host (selectionchange hook) for the active document.
func (b *HostBridge) UpdateEditorSelection(_ context.Context, docID string, blockIDs []string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	return b.state.UpdateEditorSelection(docID, blockIDs)
}

// SetAIAttachSelection toggles whether selected block IDs are attached as AI
// document context.
func (b *HostBridge) SetAIAttachSelection(_ context.Context, enabled bool) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.SetAIAttachSelection(enabled)
	return nil
}

// ClearAISelectedBlocks clears the selected block context.
func (b *HostBridge) ClearAISelectedBlocks(_ context.Context) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.ClearAISelectedBlocks()
	return nil
}

// SendAIMessage sends one chat turn and returns the completed result.
func (b *HostBridge) SendAIMessage(ctx context.Context, text string) (agent.SendResult, error) {
	if b == nil || b.state == nil {
		return agent.SendResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.SendAIMessage(ctx, text)
}

// StopAIGeneration cancels the in-flight generation.
func (b *HostBridge) StopAIGeneration(_ context.Context) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.StopAIGeneration()
	return nil
}

// ClearAIConversation resets chat history.
func (b *HostBridge) ClearAIConversation(_ context.Context) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.ClearAIConversation()
	return nil
}

// GetAISnapshot returns the sidebar snapshot.
func (b *HostBridge) GetAISnapshot(ctx context.Context) (agent.Snapshot, error) {
	if b == nil || b.state == nil {
		return agent.Snapshot{}, errors.New("desktop: missing shell state")
	}
	return b.state.AISnapshot(ctx)
}

// OpenAIProposalDiff opens the proposal diff review view.
func (b *HostBridge) OpenAIProposalDiff(ctx context.Context, proposalID string) (map[string]any, error) {
	if b == nil || b.state == nil {
		return nil, errors.New("desktop: missing shell state")
	}
	return b.state.OpenAIProposalDiff(ctx, proposalID)
}

// AcceptAIProposal accepts a proposal card proposal.
func (b *HostBridge) AcceptAIProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if b == nil || b.state == nil {
		return app.ProposalResolveResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.AcceptAIProposal(ctx, proposalID)
}

// RejectAIProposal rejects a proposal card proposal.
func (b *HostBridge) RejectAIProposal(ctx context.Context, proposalID string) (app.ProposalResolveResult, error) {
	if b == nil || b.state == nil {
		return app.ProposalResolveResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.RejectAIProposal(ctx, proposalID)
}

// --- native UI ---

func (st *ShellState) isToolCardExpanded(id string) bool {
	return slices.Contains(st.ExpandedToolCards.Get(), id)
}

func (st *ShellState) toggleToolCardExpanded(id string) {
	if id == "" {
		return
	}
	st.ExpandedToolCards.Update(func(cur []string) []string {
		if idx := slices.Index(cur, id); idx >= 0 {
			next := make([]string, 0, len(cur)-1)
			next = append(next, cur[:idx]...)
			return append(next, cur[idx+1:]...)
		}
		return append(append([]string(nil), cur...), id)
	})
}

func aiSidebarView(st *ShellState) {
	ic := icons()
	ui.Column().Style(aiSidebarSt).Children(func() {
		ui.Row().Style(explorerHeaderSt).Children(func() {
			ui.Dynamic(func() {
				t := st.T()
				ui.Text(t.AITitle).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.PaddingLeft(4))
				ui.Spacer()
				iconButton(ic.plus, t.AINewChat, smallIconBtnSt, 14, st.ClearAIConversationFromUI)
				iconButton(ic.settings, t.AISettings, smallIconBtnSt, 14, st.OpenAIProviderDialogFromUI)
				iconButton(ic.close, t.AIClose, smallIconBtnSt, 14, st.ToggleAISidebarFromUI)
			})
		})

		// Compact provider & context pill strip (single clean row of context toggles).
		ui.Column().Style(s.Padding(6, 8), s.Gap(6), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.Dynamic(func() {
				t := st.T()
				activeID := st.AIActiveProviderID.Get()
				providers := st.AIProviders.Get()
				if len(providers) == 0 {
					ui.Text(t.AINoProvider).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				} else {
					ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
						for _, p := range providers {
							provider := p
							label := provider.Name
							chipSt := compactChipSt
							if activeID == provider.ID {
								label = "✓ " + provider.Name
								chipSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
							}
							ui.Button(label).Style(chipSt).OnClick(func() {
								st.SetActiveAIProviderFromUI(provider.ID)
							})
						}
					})
				}

				docSt := compactChipSt
				if st.AIAttachDocument.Get() {
					docSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
				}
				selSt := compactChipSt
				if st.AIAttachSelection.Get() {
					selSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
				}
				autoSt := compactChipSt
				if st.AIAutoApply.Get() {
					autoSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
				}
				blocks := st.AISelectedBlockIDs.Get()
				selLabel := t.AISelChip
				if len(blocks) > 0 {
					selLabel = fmt.Sprintf(t.AISelCountFmt, len(blocks))
				}

				ui.Row().Style(s.Wrap(true), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Button(t.AIDocChip).Style(docSt).OnClick(st.ToggleAIAttachDocumentFromUI)
					ui.Button(selLabel).Style(selSt).OnClick(st.ToggleAIAttachSelectionFromUI)
					if len(blocks) > 0 {
						ui.Button(t.AIClearSel).Style(compactChipSt).OnClick(st.ClearAISelectedBlocksFromUI)
					}
					ui.Button(t.AIAutoChip).Style(autoSt).OnClick(st.ToggleAIAutoApplyFromUI)
				})
			})
		})

		// Scrollable chat message list (clean human-readable cards; raw tool args collapsed).
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					t := st.T()
					msgs := st.AIMessages.Get()
					for _, m := range msgs {
						msg := m
						ui.Column().Style(aiMessageSt).Children(func() {
							role := t.AIRoleUser
							if msg.Role == agent.RoleAssistant {
								role = t.AIRoleAssistant
							}
							ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Text(role).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
								switch msg.Status {
								case agent.MessageStatusStreaming:
									ui.Text(t.AIStatusStreaming).Style(s.FontSize(10), s.TextColor(s.Palette.Accent))
								case agent.MessageStatusAborted:
									ui.Text(t.AIStatusAborted).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
								case agent.MessageStatusError:
									ui.Text(t.AIStatusError).Style(s.FontSize(10), s.TextColor(s.Palette.Danger))
								}
								ui.Spacer()
								if msg.Context != nil && msg.Context.Rev > 0 {
									ui.Text(fmt.Sprintf(t.AIContextAttached, msg.Context.Rev)).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
								}
							})
							if msg.Content != "" {
								ui.Text(msg.Content).Style(s.FontSize(13))
							}
							if msg.Reasoning != "" {
								ui.Text(msg.Reasoning).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
							}
							if msg.Error != "" {
								ui.Text(msg.Error).Style(s.FontSize(11), s.TextColor(s.Palette.Danger))
							}
							for _, c := range msg.ToolCalls {
								card := c
								expanded := st.isToolCardExpanded(card.ID)
								ui.Column().Style(aiToolCardSt).Children(func() {
									statusText := t.AIToolRunning
									statusColor := s.Palette.Accent
									switch card.Status {
									case agent.ToolStatusSucceeded:
										statusText = t.AIToolSucceeded
										statusColor = s.Palette.Success
									case agent.ToolStatusFailed:
										statusText = t.AIToolFailed
										statusColor = s.Palette.Danger
									}
									ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
										ui.Text(card.Name).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
										ui.Text(statusText).Style(s.FontSize(10), s.TextColor(statusColor), s.NoShrink(true))
										if card.ArgsSummary != "" || card.ResultSummary != "" {
											toggleLabel := t.AIToolShowDetails
											if expanded {
												toggleLabel = t.AIToolHideDetails
											}
											ui.Button(toggleLabel).Style(s.Of(compactChipSt, s.FontSize(10))).OnClick(func() {
												st.toggleToolCardExpanded(card.ID)
											})
										}
									})
									if expanded {
										if card.ArgsSummary != "" {
											ui.Text(card.ArgsSummary).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
										}
										if card.ResultSummary != "" {
											ui.Text(card.ResultSummary).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
										}
									}
									if card.Error != "" {
										ui.Text(card.Error).Style(s.FontSize(11), s.TextColor(s.Palette.Danger))
									}
									if card.Proposal != nil {
										prop := card.Proposal
										propLabel := t.AIProposalPending
										switch prop.Status {
										case agent.ProposalCardStatusAccepted:
											propLabel = t.AIProposalAccepted
										case agent.ProposalCardStatusRejected:
											propLabel = t.AIProposalRejected
										}
										ui.Text(propLabel).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent))
										ui.Row().Style(s.Gap(4)).Children(func() {
											ui.Button(t.AIProposalOpenDiff).Style(compactChipSt).OnClick(func() {
												st.OpenAIProposalDiffFromUI(prop.ID)
											})
											ui.Button(t.Accept).Style(compactChipSt).OnClick(func() {
												st.AcceptAIProposalFromUI(prop.ID)
											})
											ui.Button(t.Reject).Style(compactChipSt).OnClick(func() {
												st.RejectAIProposalFromUI(prop.ID)
											})
										})
									}
								})
							}
						})
					}
				})
			})
		})

		// Pinned composer bar at bottom.
		ui.Column().Style(s.Padding(8), s.Gap(6), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.Dynamic(func() {
				t := st.T()
				ui.TextInput(st.AIInput).Placeholder(t.AIInputPlaceholder).OnSubmit(st.SendAIMessageFromUI).Style(s.Width(s.Fill))
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					statusStr := st.AIStatus.Get()
					if statusStr == "Ready" {
						statusStr = ""
					}
					ui.Text(statusStr).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					ui.Button(t.AIStop).Style(compactChipSt).OnClick(st.StopAIGenerationFromUI)
					ui.PrimaryButton(t.AISend).Style(s.FontSize(12), s.Padding(4, 10)).OnClick(st.SendAIMessageFromUI)
				})
				if errText := st.AIError.Get(); errText != "" {
					ui.Text(errText).Style(s.FontSize(11), s.TextColor(s.Palette.Danger))
				}
			})
		})
	})
}

func aiSettingsContentView(st *ShellState) {
	t := st.T()
	activeID := st.AIActiveProviderID.Get()
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10)).Children(func() {
		ui.Text(t.AIProviderTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold))
		ui.Text(t.AIProviderDesc).Style(fieldHintSt)
		if feedback := st.AISettingsFeedback.Get(); feedback != "" {
			ui.Text(feedback).Style(s.FontSize(12), s.TextColor(s.Palette.Success))
		}
		if errText := st.AIError.Get(); errText != "" {
			ui.Text(errText).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(t.AIProviderName).Style(fieldLabelSt)
			ui.TextInput(st.AIProviderNameInput).Style(s.Width(s.Fill))
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(t.AIProviderType + ": " + st.AIProviderTypeInput.Get()).Style(fieldHintSt)
			ui.Row().Style(s.Gap(6)).Children(func() {
				curType := st.AIProviderTypeInput.Get()
				oaSt := compactChipSt
				if curType != string(llm.ProviderAnthropic) {
					oaSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
				}
				anSt := compactChipSt
				if curType == string(llm.ProviderAnthropic) {
					anSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
				}
				ui.Button("OpenAI-Compatible").Style(s.Of(oaSt, s.Padding(5, 10), s.FontSize(12))).OnClick(func() {
					st.SetAIProviderTypeFromUI(string(llm.ProviderOpenAICompatible))
				})
				ui.Button("Anthropic").Style(s.Of(anSt, s.Padding(5, 10), s.FontSize(12))).OnClick(func() {
					st.SetAIProviderTypeFromUI(string(llm.ProviderAnthropic))
				})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(t.AIProviderBaseURL).Style(fieldLabelSt)
			ui.TextInput(st.AIProviderBaseURLInput).Style(s.Width(s.Fill))
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(t.AIProviderModel).Style(fieldLabelSt)
			ui.TextInput(st.AIProviderModelInput).Style(s.Width(s.Fill))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(t.AIProviderTemp).Style(fieldLabelSt)
				ui.TextInput(st.AIProviderTemperatureInput).Style(s.Width(s.Fill))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(t.AIProviderMaxTokens).Style(fieldLabelSt)
				ui.TextInput(st.AIProviderMaxTokensInput).Style(s.Width(s.Fill))
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(t.AIProviderAPIKey).Style(fieldLabelSt)
			ui.TextInput(st.AIProviderAPIKeyInput).Password(true).Style(s.Width(s.Fill))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.PrimaryButton(t.AIProviderSave).OnClick(st.SaveAIProviderFromUI)
			ui.Button(t.AIProviderNew).OnClick(st.NewAIProviderFromUI)
			autoLabel := t.AIProviderAutoApply + ": " + t.AIAutoApplyOff
			autoSt := compactChipSt
			if st.AIAutoApply.Get() {
				autoLabel = t.AIProviderAutoApply + ": " + t.AIAutoApplyOn
				autoSt = s.Of(compactChipSt, s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent))
			}
			ui.Button(autoLabel).Style(s.Of(autoSt, s.Padding(6, 10), s.FontSize(12))).OnClick(st.ToggleAIAutoApplyFromUI)
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 0), s.Background(s.Palette.Border))
		ui.Text(t.AIProviderListTitle).Style(fieldLabelSt)
		providers := st.AIProviders.Get()
		if len(providers) == 0 {
			ui.Text(t.AINoProvider).Style(fieldHintSt)
		} else {
			for _, p := range providers {
				provider := p
				isActive := activeID == provider.ID
				rowSt := s.Of(
					s.Width(s.Fill),
					s.Padding(8, 10),
					s.Gap(8),
					s.Align(s.Center),
					s.Radius(6),
					s.Background(s.Palette.Surface),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Border),
				)
				if isActive {
					rowSt = s.Of(rowSt, s.BorderColor(s.Palette.Accent))
				}
				ui.Row().Style(rowSt).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(provider.Name).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
							if isActive {
								ui.Text(t.AIProviderActiveTag).Style(s.FontSize(10), s.Padding(1, 6), s.Radius(4), s.Background(s.Palette.Selection), s.TextColor(s.Palette.Accent), s.NoShrink(true))
							}
						})
						ui.Textf("%s · %s", provider.Model, provider.BaseURL).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
					ui.Button(t.AIProviderEdit).Style(compactChipSt).OnClick(func() {
						st.EditAIProviderFromUI(provider.ID)
					})
					if !isActive {
						ui.Button(t.AIProviderUse).Style(compactChipSt).OnClick(func() {
							st.SetActiveAIProviderFromUI(provider.ID)
						})
					}
					ui.Button(t.AIProviderDelete).Style(s.Of(compactChipSt, s.TextColor(s.Palette.Danger))).OnClick(func() {
						st.DeleteAIProviderFromUI(provider.ID)
					})
				})
			}
		}
	})
}

func aiProviderDialogView(st *ShellState) {
	ui.Column().Style(s.Width(s.Fill), s.Height(500), s.Gap(0)).Children(func() {
		ui.Dynamic(func() {
			t := st.T()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Gap(0)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(42), s.NoShrink(true), s.Padding(0, 14), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.Text(t.AIProviderTitle).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
					iconButton(icons().close, t.Close, smallIconBtnSt, 15, func() { st.AIProviderDialogOpen.Set(false) })
				})
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(16, 18), s.Gap(8)).Children(func() {
						aiSettingsContentView(st)
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
							ui.Button(t.Close).OnClick(func() { st.AIProviderDialogOpen.Set(false) })
						})
					})
				})
			})
		})
	})
}
