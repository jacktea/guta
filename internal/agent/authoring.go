package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/DocFabric/pkg/transfer/markdown"
	"github.com/jacktea/gota/internal/llm"
	"github.com/jacktea/gota/internal/vault"
)

const (
	// MaxAuthoringKnowledgeHits caps local FTS5 snippets injected when
	// UseProjectKnowledge is enabled.
	MaxAuthoringKnowledgeHits = 5
	// MaxAuthoringKnowledgeQueryRunes caps the search query extracted from
	// instruction/selection text.
	MaxAuthoringKnowledgeQueryRunes = 80
)

// AuthoringAction names a direct in-document AI writing/editing operation,
// matching @docfabric/kdoc-editor KdocAiAction.
type AuthoringAction = string

const (
	ActionDraft              AuthoringAction = "draft"
	ActionContinue           AuthoringAction = "continue"
	ActionRewrite            AuthoringAction = "rewrite"
	ActionPolish             AuthoringAction = "polish"
	ActionExpand             AuthoringAction = "expand"
	ActionShorten            AuthoringAction = "shorten"
	ActionTone               AuthoringAction = "tone"
	ActionFixGrammar         AuthoringAction = "fix_grammar"
	ActionTranslateSelection AuthoringAction = "translate_selection"
	ActionStructurize        AuthoringAction = "structurize"
)

// AuthoringRequest mirrors KdocAiAuthoringRequest for single-shot direct
// streaming inside the editor or full-document AI modal (no agent tool loop).
type AuthoringRequest struct {
	StreamID            string         `json:"stream_id"`
	DocID               string         `json:"doc_id,omitempty"`
	Action              string         `json:"action"`
	Scope               string         `json:"scope,omitempty"`
	Instruction         string         `json:"instruction,omitempty"`
	SelectedText        string         `json:"selected_text,omitempty"`
	SelectedKdoc        map[string]any `json:"selected_kdoc,omitempty"`
	SurroundingContext  string         `json:"surrounding_context,omitempty"`
	TargetLocale        string         `json:"target_locale,omitempty"`
	Tone                string         `json:"tone,omitempty"`
	UseProjectKnowledge bool           `json:"use_project_knowledge,omitempty"`
}

// AuthoringContextMeta reports whether local vault knowledge retrieval ran or
// gracefully degraded.
type AuthoringContextMeta struct {
	KnowledgeRequested bool   `json:"knowledgeRequested"`
	KnowledgeAvailable bool   `json:"knowledgeAvailable"`
	DegradedReason     string `json:"degradedReason,omitempty"`
}

// AuthoringError is the structured error payload forwarded to KdocEditor's
// onError handler.
type AuthoringError struct {
	Code    string `json:"code,omitempty"`
	Status  int    `json:"status,omitempty"`
	Message string `json:"message"`
}

// AuthoringEvent is pushed sequentially to the WebView during streaming.
type AuthoringEvent struct {
	StreamID     string                `json:"stream_id"`
	Type         string                `json:"type"` // "delta" | "kdocPreview" | "citations" | "done" | "error"
	Delta        string                `json:"delta,omitempty"`
	KdocPreview  map[string]any        `json:"kdoc_preview,omitempty"`
	Citations    []map[string]any      `json:"citations,omitempty"`
	FinishReason string                `json:"finish_reason,omitempty"`
	ContextMeta  *AuthoringContextMeta `json:"context_meta,omitempty"`
	Error        *AuthoringError       `json:"error,omitempty"`
}

// AuthoringResult summarizes a completed authoring run (returned as a fallback
// alongside streamed AuthoringEvents).
type AuthoringResult struct {
	StreamID     string                `json:"stream_id"`
	Text         string                `json:"text,omitempty"`
	KdocPreview  map[string]any        `json:"kdoc_preview,omitempty"`
	Citations    []map[string]any      `json:"citations,omitempty"`
	ContextMeta  *AuthoringContextMeta `json:"context_meta,omitempty"`
	FinishReason string                `json:"finish_reason,omitempty"`
	Aborted      bool                  `json:"aborted,omitempty"`
	Error        *AuthoringError       `json:"error,omitempty"`
}

func isValidAuthoringAction(action string) bool {
	switch action {
	case ActionDraft, ActionContinue, ActionRewrite, ActionPolish, ActionExpand,
		ActionShorten, ActionTone, ActionFixGrammar, ActionTranslateSelection, ActionStructurize:
		return true
	default:
		return false
	}
}

func normalizeAuthoringScope(scope string) string {
	if strings.EqualFold(strings.TrimSpace(scope), "document") {
		return "document"
	}
	return "selection"
}

func toneLabel(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "formal":
		return "正式、严谨、书面化"
	case "plain":
		return "通俗易懂、简洁自然"
	case "technical":
		return "专业技术文档风格、准确克制、结构清晰"
	default:
		return "清晰自然、与原文风格协调"
	}
}

func actionInstruction(action, scope, tone, targetLocale string) string {
	scopeLabel := "所选文本"
	if scope == "document" {
		scopeLabel = "整篇文档"
	}
	switch action {
	case ActionDraft:
		if scope == "document" {
			return "根据补充指令重新编写或重构" + scopeLabel + "正文。"
		}
		return "根据补充指令与上下文直接起草新的 Markdown 正文。"
	case ActionContinue:
		return "紧接" + scopeLabel + "或上文语义自然续写下文，保持术语与语气一致，不要重复已有原文。"
	case ActionRewrite:
		return "重构" + scopeLabel + "的表达与行文逻辑，保持核心事实与技术语义不变。"
	case ActionPolish:
		return "润色" + scopeLabel + "，优化流畅度、准确性和可读性，尽量保持原有结构与信息量。"
	case ActionExpand:
		return "在保持原意的基础上扩写" + scopeLabel + "，补充必要的背景说明、细节解释或实用例子。"
	case ActionShorten:
		return "精简" + scopeLabel + "，提炼核心要点并删除冗余表述，使文字更紧凑。"
	case ActionTone:
		return fmt.Sprintf("将%s的写作风格统一调整为：%s。保持原意与事实准确。", scopeLabel, toneLabel(tone))
	case ActionFixGrammar:
		return "修正" + scopeLabel + "中的错别字、语法错误和标点问题，尽量保持原有措辞与结构。"
	case ActionTranslateSelection:
		target := strings.TrimSpace(targetLocale)
		if target == "" {
			target = "zh-CN"
		}
		return fmt.Sprintf("将%s准确翻译为 %s，保留专有名词、代码块、公式与 Markdown 结构。", scopeLabel, target)
	case ActionStructurize:
		return "将" + scopeLabel + "整理为清晰易读的 Markdown 结构（如标题、列表、表格、引用块或代码块），不要遗漏关键信息。"
	default:
		return "优化" + scopeLabel + "的表达。"
	}
}

func buildAuthoringPrompts(req AuthoringRequest, citations []map[string]any) (string, string) {
	scope := normalizeAuthoringScope(req.Scope)
	sysLines := []string{
		"你是 Gota 知识库编辑器内的 AI 写作助手。",
		"任务：" + actionInstruction(req.Action, scope, req.Tone, req.TargetLocale),
		"输出规则：",
		"1. 直接输出最终可插入文档的 Markdown 正文，不要输出寒暄、解释、前言、总结或“以下是修改后的内容”。",
		"2. 不要用最外层 ```markdown 或 ``` 代码块包裹整篇输出。",
		"3. 尽量保持原有语言、术语和格式标记（行内代码、链接、公式、列表、表格等）一致；仅在局部翻译动作时切换为目标语言。",
		"4. 严禁输出原始 HTML 标签（如 <script>、<div> 等）。",
	}
	if scope == "document" {
		sysLines = append(sysLines, "5. 当前为整篇文档处理模式，请保持整体章节层级合理完整。")
	}

	var userParts []string
	if len(citations) > 0 {
		var kbLines []string
		kbLines = append(kbLines, "【本地知识库参考片段（仅作上下文参考，勿逐字照搬）】")
		for i, c := range citations {
			title, _ := c["title"].(string)
			snippet, _ := c["snippet"].(string)
			kbLines = append(kbLines, fmt.Sprintf("%d. 《%s》: %s", i+1, title, snippet))
		}
		userParts = append(userParts, strings.Join(kbLines, "\n"))
	}
	if surrounding := strings.TrimSpace(req.SurroundingContext); surrounding != "" {
		userParts = append(userParts, "【周边上下文】\n"+surrounding)
	}
	if selected := strings.TrimSpace(req.SelectedText); selected != "" {
		label := "【当前选区】"
		if scope == "document" {
			label = "【当前文档正文】"
		}
		userParts = append(userParts, label+"\n"+selected)
	}
	if instruction := strings.TrimSpace(req.Instruction); instruction != "" {
		userParts = append(userParts, "【补充指令】\n"+instruction)
	}
	if len(userParts) == 0 {
		userParts = append(userParts, "请根据当前任务直接生成一段简洁清晰的 Markdown 示例正文。")
	}
	return strings.Join(sysLines, "\n"), strings.Join(userParts, "\n\n")
}

func (s *Service) retrieveAuthoringKnowledge(ctx context.Context, req AuthoringRequest) ([]map[string]any, *AuthoringContextMeta) {
	if !req.UseProjectKnowledge {
		return nil, nil
	}
	meta := &AuthoringContextMeta{
		KnowledgeRequested: true,
		KnowledgeAvailable: false,
	}
	if s == nil || s.app == nil || s.app.ActiveVault() == nil {
		meta.DegradedReason = "no_active_vault"
		return nil, meta
	}
	query := strings.TrimSpace(req.Instruction)
	if query == "" {
		query = strings.TrimSpace(req.SelectedText)
	}
	if query == "" {
		query = strings.TrimSpace(req.SurroundingContext)
	}
	query = truncateRunes(strings.Join(strings.Fields(query), " "), MaxAuthoringKnowledgeQueryRunes)
	if query == "" {
		meta.DegradedReason = "empty_query"
		return nil, meta
	}
	resp, err := s.app.Search(ctx, vault.SearchRequest{
		Query: query,
		Limit: MaxAuthoringKnowledgeHits * 2,
	})
	if err != nil {
		meta.DegradedReason = "search_failed"
		return nil, meta
	}
	citations := make([]map[string]any, 0, MaxAuthoringKnowledgeHits)
	seen := make(map[string]bool)
	for _, hit := range resp.Results {
		if req.DocID != "" && hit.DocID == req.DocID {
			continue
		}
		key := hit.DocID + "|" + hit.BlockID
		if seen[key] {
			continue
		}
		snippet := strings.TrimSpace(hit.PlainSnippet)
		if snippet == "" {
			snippet = strings.TrimSpace(hit.Snippet)
		}
		if snippet == "" {
			continue
		}
		seen[key] = true
		citations = append(citations, map[string]any{
			"doc_id":   hit.DocID,
			"title":    hit.Title,
			"block_id": hit.BlockID,
			"snippet":  truncateRunes(snippet, 260),
		})
		if len(citations) >= MaxAuthoringKnowledgeHits {
			break
		}
	}
	if len(citations) == 0 {
		meta.DegradedReason = "no_matching_notes"
		return nil, meta
	}
	meta.KnowledgeAvailable = true
	return citations, meta
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

// stripOuterMarkdownFence removes a single wrapping ```markdown ... ``` fence
// if the model enclosed its entire output in one.
func stripOuterMarkdownFence(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	nl := strings.IndexByte(trimmed, '\n')
	if nl < 0 {
		return trimmed
	}
	header := strings.ToLower(strings.TrimSpace(trimmed[3:nl]))
	if header != "" && header != "markdown" && header != "md" {
		return trimmed
	}
	if !strings.HasSuffix(trimmed, "```") {
		return trimmed
	}
	body := trimmed[nl+1 : len(trimmed)-3]
	return strings.TrimSpace(body)
}

// markdownToValidatedKdoc parses AI-generated Markdown into a validated KDoc V1
// document map suitable for KdocEditor preview/apply transactions.
func markdownToValidatedKdoc(raw string) (map[string]any, error) {
	cleaned := stripOuterMarkdownFence(raw)
	if cleaned == "" {
		return nil, errors.New("AI 返回内容为空，未修改草稿")
	}
	blocks, err := markdown.ParseBlocks(cleaned)
	if err != nil {
		return nil, fmt.Errorf("解析 AI 生成的 Markdown 失败: %w", err)
	}
	if len(blocks) == 0 {
		return nil, errors.New("AI 未生成有效文档块，未修改草稿")
	}
	content := make([]any, 0, len(blocks))
	for _, b := range blocks {
		content = append(content, b)
	}
	doc := map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": content,
	}
	// Normalize via JSON round-trip so nested typed slices become []any as
	// expected by kdoc.Validator.
	encoded, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("序列化 AI 预览文档失败: %w", err)
	}
	var normalized map[string]any
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		return nil, fmt.Errorf("规范化 AI 预览文档失败: %w", err)
	}
	if verdict, issues := kdoc.NewFormal().Validate(normalized); verdict != kdoc.VerdictValid {
		if len(issues) > 0 {
			return nil, fmt.Errorf("AI 生成结果未通过 KDoc V1 校验: %s", issues[0].Message)
		}
		return nil, errors.New("AI 生成结果未通过 KDoc V1 校验，未修改草稿")
	}
	return normalized, nil
}

// CancelAuthoring aborts an in-flight inline/full-document AI authoring stream.
func (s *Service) CancelAuthoring(streamID string) {
	if s == nil {
		return
	}
	id := strings.TrimSpace(streamID)
	if id == "" {
		return
	}
	s.mu.Lock()
	cancel := s.activeAuthoring[id]
	if cancel != nil {
		delete(s.activeAuthoring, id)
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) registerAuthoringCancel(streamID string, cancel context.CancelFunc) {
	if s == nil || streamID == "" {
		return
	}
	s.mu.Lock()
	if s.activeAuthoring == nil {
		s.activeAuthoring = make(map[string]context.CancelFunc)
	}
	if prev := s.activeAuthoring[streamID]; prev != nil {
		prev()
	}
	s.activeAuthoring[streamID] = cancel
	s.mu.Unlock()
}

func (s *Service) unregisterAuthoringCancel(streamID string) {
	if s == nil || streamID == "" {
		return
	}
	s.mu.Lock()
	delete(s.activeAuthoring, streamID)
	s.mu.Unlock()
}

// Authoring runs one direct streaming AI authoring request (no agent tool
// loop) using the currently active BYOK provider and SecretStore key.
func (s *Service) Authoring(
	ctx context.Context,
	req AuthoringRequest,
	emit func(AuthoringEvent),
) (AuthoringResult, error) {
	res := AuthoringResult{StreamID: strings.TrimSpace(req.StreamID)}
	send := func(ev AuthoringEvent) {
		ev.StreamID = res.StreamID
		if emit != nil {
			emit(ev)
		}
	}
	fail := func(code, msg string, err error) (AuthoringResult, error) {
		aerr := &AuthoringError{Code: code, Message: msg}
		res.Error = aerr
		send(AuthoringEvent{Type: "error", Error: aerr})
		if err == nil {
			err = errors.New(msg)
		}
		return res, err
	}
	if s == nil {
		return fail("invalid_service", "AI 服务不可用", errors.New("agent: nil service"))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req.Action = strings.TrimSpace(req.Action)
	if !isValidAuthoringAction(req.Action) {
		return fail("invalid_action", fmt.Sprintf("不支持的 AI 动作：%q", req.Action), nil)
	}
	req.Scope = normalizeAuthoringScope(req.Scope)

	s.mu.Lock()
	provider, ok := s.selectProviderLocked("")
	store := s.store
	client := s.client
	s.mu.Unlock()
	if !ok {
		return fail("no_provider", "未配置 AI 模型服务，请先在右上角「AI 设置」中添加 Provider", ErrNoProvider)
	}
	var apiKey string
	if store != nil && provider.SecretRef != "" {
		val, _, err := store.Get(ctx, provider.SecretRef)
		if err != nil {
			return fail("secret_error", fmt.Sprintf("读取 API Key 失败: %v", err), err)
		}
		apiKey = val
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if res.StreamID != "" {
		s.registerAuthoringCancel(res.StreamID, cancel)
		defer s.unregisterAuthoringCancel(res.StreamID)
	}

	citations, contextMeta := s.retrieveAuthoringKnowledge(runCtx, req)
	res.Citations = citations
	res.ContextMeta = contextMeta
	if len(citations) > 0 {
		send(AuthoringEvent{Type: "citations", Citations: citations})
	}

	systemMsg, userMsg := buildAuthoringPrompts(req, citations)
	var textBuf strings.Builder
	streamRes, err := client.Stream(runCtx, llm.ChatRequest{
		Provider: provider,
		APIKey:   apiKey,
		Messages: []llm.Message{
			{Role: "system", Content: systemMsg},
			{Role: "user", Content: userMsg},
		},
	}, func(ev llm.StreamEvent) {
		if ev.Type == llm.EventTextDelta && ev.Text != "" {
			textBuf.WriteString(ev.Text)
			send(AuthoringEvent{Type: "delta", Delta: ev.Text})
		}
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
			res.Aborted = true
			return res, context.Canceled
		}
		return fail("llm_error", fmt.Sprintf("AI 生成失败: %v", err), err)
	}
	if errors.Is(runCtx.Err(), context.Canceled) {
		res.Aborted = true
		return res, context.Canceled
	}

	finalText := streamRes.Content
	if strings.TrimSpace(finalText) == "" {
		finalText = textBuf.String()
	}
	res.Text = finalText
	res.FinishReason = streamRes.FinishReason

	preview, err := markdownToValidatedKdoc(finalText)
	if err != nil {
		return fail("invalid_kdoc", err.Error(), err)
	}
	res.KdocPreview = preview
	send(AuthoringEvent{Type: "kdocPreview", KdocPreview: preview})
	send(AuthoringEvent{
		Type:         "done",
		FinishReason: streamRes.FinishReason,
		ContextMeta:  contextMeta,
	})
	return res, nil
}
