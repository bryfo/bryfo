package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"bryfo/internal/ai/catalog"
	"bryfo/internal/dbx"
	"bryfo/internal/mail"
	"bryfo/internal/settings"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/shared"
)

type Conversation struct {
	ID              uuid.UUID  `json:"id"`
	Title           string     `json:"title"`
	ContextThreadID *uuid.UUID `json:"context_thread_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type ChatMessage struct {
	ID        uuid.UUID       `json:"id"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

type AgentToolExecutor interface {
	ExecuteForSidebar(ctx context.Context, userID uuid.UUID, toolName string, rawArgs string) (string, error)
	GetThreadSummaryForContext(ctx context.Context, userID, threadID uuid.UUID) (string, error)
}

func (s *Service) ListConversations(ctx context.Context, userID uuid.UUID) ([]Conversation, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, title, context_thread_id, created_at, updated_at
		FROM ai_conversations
		WHERE user_id = $1
		ORDER BY updated_at DESC
		LIMIT 50
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("ai.ListConversations: %w", err)
	}
	defer rows.Close()
	out := make([]Conversation, 0)
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.ID, &c.Title, &c.ContextThreadID, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) CreateConversation(ctx context.Context, userID uuid.UUID, title string, contextThreadID *uuid.UUID) (*Conversation, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "New Chat"
		if isZH(ctx) {
			title = "新对话"
		}
	}
	var c Conversation
	now := dbx.NowUTC()
	err := s.db.QueryRow(ctx, `
		INSERT INTO ai_conversations (id, user_id, title, context_thread_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		RETURNING id, title, context_thread_id, created_at, updated_at
	`, uuid.New(), userID, title, contextThreadID, now).Scan(&c.ID, &c.Title, &c.ContextThreadID, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("ai.CreateConversation: %w", err)
	}
	return &c, nil
}

func (s *Service) GetConversation(ctx context.Context, userID, convID uuid.UUID) (*Conversation, []ChatMessage, error) {
	var c Conversation
	err := s.db.QueryRow(ctx, `
		SELECT id, title, context_thread_id, created_at, updated_at
		FROM ai_conversations
		WHERE id = $1 AND user_id = $2
	`, convID, userID).Scan(&c.ID, &c.Title, &c.ContextThreadID, &c.CreatedAt, &c.UpdatedAt)
	if dbx.IsNoRows(err) {
		return nil, nil, mail.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, role, content, tool_calls_json, created_at
		FROM ai_messages
		WHERE conversation_id = $1
		ORDER BY created_at ASC
	`, convID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	msgs := make([]ChatMessage, 0)
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.ToolCalls, &m.CreatedAt); err != nil {
			return nil, nil, err
		}
		msgs = append(msgs, m)
	}
	return &c, msgs, rows.Err()
}

func (s *Service) DeleteConversation(ctx context.Context, userID, convID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM ai_conversations WHERE id = $1 AND user_id = $2`, convID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return mail.ErrNotFound
	}
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, "privacy:sess:conv:"+convID.String()).Err()
	} else if s.localKV != nil {
		s.localKV.Del("privacy:sess:conv:" + convID.String())
	}
	return nil
}

func sidebarTools() []openai.ChatCompletionToolUnionParam {
	return []openai.ChatCompletionToolUnionParam{
		openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        "list_accounts",
			Description: openai.String("List all connected mail accounts for the current user (Gmail, Microsoft 365, LarkSuite, QQ Mail, IMAP, etc.)"),
			Parameters:  shared.FunctionParameters{"type": "object", "properties": map[string]any{}},
		}),
		openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        "list_threads",
			Description: openai.String("List recent email threads in reverse chronological order for a folder or unified inbox, ideal for summarizing recent, important, or unread emails and action items"),
			Parameters: shared.FunctionParameters{
				"type": "object",
				"properties": map[string]any{
					"account_id":  map[string]any{"type": "string", "description": "Optional: restrict listing to a specific mail account UUID"},
					"folder":      map[string]any{"type": "string", "description": "Folder: inbox (default) | unread | starred | snoozed | sent | drafts | archive | all"},
					"category":    map[string]any{"type": "string", "description": "Optional AI category: primary | updates | newsletters | promotions | social | all"},
					"unread_only": map[string]any{"type": "boolean", "description": "Optional: when true, only return threads with unread messages"},
					"query":       map[string]any{"type": "string", "description": "Optional additional search filter"},
					"limit":       map[string]any{"type": "integer", "description": "Number of threads to return (default 15, max 30)"},
				},
			},
		}),
		openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        "search_emails",
			Description: openai.String("Search emails across all connected accounts using keyword and semantic vector hybrid retrieval, returning the most relevant threads and snippets"),
			Parameters: shared.FunctionParameters{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Search keywords or natural-language query"},
					"limit": map[string]any{"type": "integer", "description": "Number of hits to return (default 8)"},
				},
				"required": []string{"query"},
			},
		}),
		openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        "get_thread",
			Description: openai.String("Read the complete email thread messages, authentication results, and private notes by thread_id"),
			Parameters: shared.FunctionParameters{
				"type": "object",
				"properties": map[string]any{
					"thread_id": map[string]any{"type": "string", "description": "Thread UUID"},
				},
				"required": []string{"thread_id"},
			},
		}),
		openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        "create_draft",
			Description: openai.String("Create an email draft for the user without sending it immediately"),
			Parameters: shared.FunctionParameters{
				"type": "object",
				"properties": map[string]any{
					"account_id": map[string]any{"type": "string", "description": "Sender account UUID (optional, defaults to first account)"},
					"to":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"subject":    map[string]any{"type": "string"},
					"body_text":  map[string]any{"type": "string"},
				},
				"required": []string{"to", "subject", "body_text"},
			},
		}),
		openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        "archive_thread",
			Description: openai.String("Archive the specified email thread"),
			Parameters: shared.FunctionParameters{
				"type": "object",
				"properties": map[string]any{
					"thread_id": map[string]any{"type": "string"},
				},
				"required": []string{"thread_id"},
			},
		}),
	}
}

type chatLoopResult struct {
	SavedUserContent      string
	SavedAssistantContent string
	RecordedTools         []map[string]any
	PromptTokens          int64
	CompletionTokens      int64
	TotalTokens           int64
	HitsByKind            map[string]int
}

// StreamChat 运行最多 6 轮 Tool Calling 对话循环并强制第 7 轮（如需）完成最终文本汇总，实时推送 SSE 事件。
// 完整集成双向隐私脱敏、中途断连必结算（WithoutCancel + 10s 超时）与额度不足结构化错误码推送。
func (s *Service) StreamChat(
	ctx context.Context,
	userID, convID uuid.UUID,
	userText string,
	contextThreadID *uuid.UUID,
	executor AgentToolExecutor,
	emit func(event string, data any),
) error {
	startedAt := time.Now()
	if err := s.checkAIGuards(ctx, userID); err != nil {
		return err
	}
	route, err := s.resolveAIRoute(ctx, userID, "chat")
	if err != nil {
		return err
	}
	defer route.release()
	if err := s.checkDailyLimitForRoute(ctx, userID, "chat", route); err != nil {
		return err
	}
	cfg := routeToAIConfig(route)

	conv, history, err := s.GetConversation(ctx, userID, convID)
	if err != nil {
		return err
	}

	activeThreadID := contextThreadID
	if activeThreadID == nil {
		activeThreadID = conv.ContextThreadID
	}

	ctx, _, _ = s.ResolveUserLocation(ctx, userID)
	pc := s.preparePrivacy(WithUsageUserID(ctx, userID), "chat", "conv:"+convID.String())

	// 决定归档落库留存策略（默认 original 保留原文供用户回看；若设为 surrogate 则落库替身）
	userContentForArchive := userText
	maskedUserText := pc.MaskText(ctx, userText)
	if pc.ArchiveAsSurrogate() {
		userContentForArchive = maskedUserText
	}

	var insertedUserMsgID uuid.UUID
	if s.db != nil {
		err = s.db.QueryRow(ctx, `
			INSERT INTO ai_messages (id, conversation_id, role, content, created_at)
			VALUES ($1, $2, 'user', $3, $4)
			RETURNING id
		`, uuid.New(), convID, userContentForArchive, dbx.NowUTC()).Scan(&insertedUserMsgID)
		if err != nil {
			return err
		}
	}
	if len(history) == 0 && (conv.Title == "新对话" || conv.Title == "New Chat") {
		title := userContentForArchive
		if len([]rune(title)) > 24 {
			title = string([]rune(title)[:24]) + "…"
		}
		_, _ = s.db.Exec(ctx, `UPDATE ai_conversations SET title = $1, updated_at = $2 WHERE id = $3`, title, dbx.NowUTC(), convID)
	}

	var contextSummary string
	if activeThreadID != nil && executor != nil {
		if ctxSummary, ctxErr := executor.GetThreadSummaryForContext(ctx, userID, *activeThreadID); ctxErr == nil && ctxSummary != "" {
			contextSummary = ctxSummary
		}
	}

	sseEmitted := false
	var trackedEmit func(event string, data any)
	if emit != nil {
		trackedEmit = func(event string, data any) {
			sseEmitted = true
			emit(event, data)
		}
	}

	var loopRes *chatLoopResult
	settled := false
	// 断连/异常收尾保底：只要流中已产生真实 Token 消耗，一律使用 context.WithoutCancel(ctx) + 10s 超时强制真实扣点！
	defer func() {
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		pc.Save(settleCtx)
		if !settled && loopRes != nil && (loopRes.PromptTokens+loopRes.CompletionTokens > 0) {
			s.settleRouteUsage(
				settleCtx, route, userID, "chat",
				loopRes.PromptTokens, loopRes.CompletionTokens,
				userText+"\n"+contextSummary, loopRes.SavedAssistantContent,
			)
			settled = true
		}
	}()

	loopRes, err = s.executeChatLoopWithRoute(ctx, route, cfg, pc, userID, convID, history, userText, maskedUserText, contextSummary, executor, trackedEmit)
	latency := time.Since(startedAt)
	if s.opsSvc != nil {
		s.opsSvc.RecordAILatency(route.Mode, "chat", latency.Seconds())
	}

	if err != nil {
		errCode := classifyAIErrorCode(err)
		if s.opsSvc != nil {
			statusLabel := "error"
			if errCode == "INSUFFICIENT_CREDITS" {
				statusLabel = "insufficient_credits"
			} else if errCode == "RATE_LIMITED" {
				statusLabel = "rate_limited"
			}
			s.opsSvc.RecordAIRequest(route.Mode, "chat", statusLabel)
		}
		var pTok, cTok, tTok int64
		var hits map[string]int
		var partialAssistant string
		if loopRes != nil {
			pTok = loopRes.PromptTokens
			cTok = loopRes.CompletionTokens
			tTok = loopRes.TotalTokens
			hits = loopRes.HitsByKind
			partialAssistant = strings.TrimSpace(loopRes.SavedAssistantContent)
		}
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "chat", cfg.ChatModel, pTok, cTok, tTok, hits, "error", errCode, int(latency.Milliseconds()))

		// 若流式对话未产出任何 assistant 回复就报错中断，清理本轮刚插入的孤立 user 消息防下轮连续两条 user 报 400；
		// 若已产出部分回复则落库配对，保持 user/assistant 交替顺序。
		if s.db != nil {
			cleanCtx, cleanCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if partialAssistant == "" && insertedUserMsgID != uuid.Nil {
				_, _ = s.db.Exec(cleanCtx, `DELETE FROM ai_messages WHERE id = $1 AND conversation_id = $2 AND role = 'user'`, insertedUserMsgID, convID)
			} else if partialAssistant != "" {
				var toolJSON json.RawMessage
				if loopRes != nil && len(loopRes.RecordedTools) > 0 {
					toolJSON, _ = json.Marshal(loopRes.RecordedTools)
				}
				_, _ = s.db.Exec(cleanCtx, `
					INSERT INTO ai_messages (id, conversation_id, role, content, tool_calls_json, created_at)
					VALUES ($1, $2, 'assistant', $3, $4, $5)
				`, uuid.New(), convID, loopRes.SavedAssistantContent, toolJSON, dbx.NowUTC())
			}
			cleanCancel()
		}

		// 若 SSE 流已开启且中途因额度不足等商业门禁中断，先推送带 "code": "INSUFFICIENT_CREDITS" 的结构化 error 事件以便前端渲染充值按钮
		if sseEmitted && emit != nil {
			if domainCode := BillingSSEErrorCode(err); domainCode != "" {
				emit("error", map[string]string{
					"code":  domainCode,
					"error": err.Error(),
				})
			}
		}
		return err
	}

	settleCtx, settleCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer settleCancel()
	pc.Save(settleCtx)
	chargedCredits := s.settleRouteUsage(
		settleCtx, route, userID, "chat",
		loopRes.PromptTokens, loopRes.CompletionTokens,
		userText+"\n"+contextSummary, loopRes.SavedAssistantContent,
	)
	settled = true
	route.release()

	s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "chat", cfg.ChatModel, loopRes.PromptTokens, loopRes.CompletionTokens, loopRes.TotalTokens, loopRes.HitsByKind, "ok", "", int(latency.Milliseconds()))

	var toolJSON json.RawMessage
	if len(loopRes.RecordedTools) > 0 {
		toolJSON, _ = json.Marshal(loopRes.RecordedTools)
	}
	nowDone := dbx.NowUTC()
	_, _ = s.db.Exec(settleCtx, `
		INSERT INTO ai_messages (id, conversation_id, role, content, tool_calls_json, created_at)
		VALUES ($1, $2, 'assistant', $3, $4, $5)
	`, uuid.New(), convID, loopRes.SavedAssistantContent, toolJSON, nowDone)
	_, _ = s.db.Exec(settleCtx, `UPDATE ai_conversations SET updated_at = $1 WHERE id = $2`, nowDone, convID)

	totalHits := 0
	for _, v := range loopRes.HitsByKind {
		totalHits += v
	}
	if trackedEmit != nil {
		trackedEmit("done", map[string]any{
			"conversation_id": convID,
			"privacy_hits":    totalHits,
			"billing_mode":    route.Mode,
			"credits_charged": chargedCredits,
		})
	}
	return nil
}

func (s *Service) executeChatLoop(
	ctx context.Context,
	cfg *settings.AIConfig,
	pc *privacyContext,
	userID, convID uuid.UUID,
	history []ChatMessage,
	userText, maskedUserText, contextSummary string,
	executor AgentToolExecutor,
	emit func(event string, data any),
) (*chatLoopResult, error) {
	return s.executeChatLoopWithRoute(ctx, nil, cfg, pc, userID, convID, history, userText, maskedUserText, contextSummary, executor, emit)
}

func (s *Service) executeChatLoopWithRoute(
	ctx context.Context,
	route *resolvedAIRoute,
	cfg *settings.AIConfig,
	pc *privacyContext,
	userID, convID uuid.UUID,
	history []ChatMessage,
	userText, maskedUserText, contextSummary string,
	executor AgentToolExecutor,
	emit func(event string, data any),
) (*chatLoopResult, error) {
	_, userLoc, tzName := s.ResolveUserLocation(ctx, userID)
	baseIntro := "You are Bryfo's built-in AI mail assistant. You can call tools across the user's connected Gmail, Microsoft 365, LarkSuite, QQ Mail, and IMAP accounts to list threads, search emails, read full threads, and create drafts.\nTool-calling principles:\n1. For overview questions (recent emails, important emails, unread emails, action-item summaries), call list_threads first (e.g., folder=\"inbox\", limit=15), then call get_thread on relevant thread_ids to inspect full details (including auth_results and body) rather than repeatedly running broad search_emails queries.\n2. When calling search_emails, extract 1-3 focused keywords instead of long sentences.\n3. On any turn where you invoke tool_calls, emit ZERO preamble text before tool_calls; once information is gathered, provide a clear, accurate final response citing sender and subject, and never fabricate details not present in retrieved emails.\n"
	if isZH(ctx) {
		baseIntro = "你是 Bryfo 邮箱的内置 AI 助手。你可以调用工具跨用户连接的 Gmail、LarkSuite、QQ 等多个邮箱列出邮件会话、搜索邮件、阅读完整会话和起草草稿。\n工具使用原则：\n1. 当用户询问“最近邮件”“重要邮件”“未读邮件”“待办汇总”等概览问题时，优先调用 list_threads（例如 folder=\"inbox\", limit=15）查看最近会话，再按需对重点 thread_id 调用 get_thread 精读详情（含 auth_results 认证结果与正文），避免用宽泛词汇反复空搜 search_emails。\n2. 使用 search_emails 时请提取 1-3 个核心关键词（避免长句子或过多顿号/逗号条件导致零命中）。\n3. 决定调用工具的轮次严禁先输出“我先查看你最近的会话/我先查一下”等任何前置过渡文字，必须零文本直接发起 tool_calls；收集齐信息后一次性输出结构清晰、准确的最终答复，引用具体邮件时注明发件人与主题，绝不编造未查到的内容。\n"
	}
	sysPrompt := baseIntro +
		responseLanguageDirective(ctx) + "\n" +
		s.userTimeDirective(ctx, userLoc, tzName) + "\n" +
		promptInjectionGuard(ctx)
	if notice := pc.SystemPromptNotice(ctx); notice != "" {
		sysPrompt += "\n" + notice
	}
	if styleBlock := s.writingStylePromptBlock(ctx, userID); styleBlock != "" {
		sysPrompt += "\n\n" + styleBlock
	}
	if contextSummary != "" {
		maskedCtx := pc.MaskText(ctx, contextSummary)
		ctxHeader := "\n\n[Active Email Thread Context]\n"
		if isZH(ctx) {
			ctxHeader = "\n\n【用户当前正在阅读的邮件会话上下文】\n"
		}
		sysPrompt += ctxHeader + wrapUntrustedEmailContent("active_thread", maskedCtx)
	}

	piMatch := catalog.Lookup(cfg.BaseURL, cfg.ChatModel)
	historyLimit, _ := historyMessageLimit(piMatch.Model)
	needReasoningReplay := requiresReasoningContentReplay(piMatch.Model)

	includeUsage := true
	if piMatch.Model != nil && piMatch.Model.Compat != nil &&
		piMatch.Model.Compat.SupportsUsageInStreaming != nil &&
		!*piMatch.Model.Compat.SupportsUsageInStreaming {
		includeUsage = false
	}

	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(sysPrompt),
	}
	var approxInputBuilder strings.Builder
	approxInputBuilder.WriteString(sysPrompt)

	startIdx := 0
	if len(history) > historyLimit {
		startIdx = len(history) - historyLimit
	}
	var pendingUserParts []string
	flushPendingUsers := func() {
		if len(pendingUserParts) == 0 {
			return
		}
		messages = append(messages, openai.UserMessage(strings.Join(pendingUserParts, "\n\n")))
		pendingUserParts = nil
	}
	for _, h := range history[startIdx:] {
		maskedHist := pc.MaskText(ctx, h.Content)
		approxInputBuilder.WriteString("\n")
		approxInputBuilder.WriteString(maskedHist)
		switch h.Role {
		case "user":
			if strings.TrimSpace(maskedHist) != "" {
				pendingUserParts = append(pendingUserParts, maskedHist)
			}
		case "assistant":
			if maskedHist != "" {
				flushPendingUsers()
				messages = append(messages, openai.AssistantMessage(maskedHist))
			}
		}
	}
	pendingUserParts = append(pendingUserParts, maskedUserText)
	flushPendingUsers()
	approxInputBuilder.WriteString("\n")
	approxInputBuilder.WriteString(maskedUserText)
	// 首次出站脱敏后即刻持久化映射表，确保中途断连或下轮对话映射一致
	pc.Save(ctx)

	var client openai.Client
	if route != nil {
		client = s.clientForRoute(route)
	} else {
		client = s.newOpenAIClient(cfg.BaseURL, cfg.APIKey, cfg.UserAgent)
	}
	toolsDef := sidebarTools()
	var finalRestored strings.Builder
	var finalMasked strings.Builder

	res := &chatLoopResult{}
	snapshotResult := func() *chatLoopResult {
		savedAssistant := finalRestored.String()
		savedUser := userText
		if pc.ArchiveAsSurrogate() {
			savedAssistant = finalMasked.String()
			savedUser = maskedUserText
		}
		res.SavedUserContent = savedUser
		res.SavedAssistantContent = savedAssistant
		res.HitsByKind = pc.HitsByKind()
		return res
	}

	runStreamStep := func(params openai.ChatCompletionNewParams, step int) (openai.ChatCompletionAccumulator, string, int, error) {
		reqOpts := applyModelParams(&params, piMatch.Model, "chat")
		stream := client.Chat.Completions.NewStreaming(ctx, params, reqOpts...)

		var acc openai.ChatCompletionAccumulator
		var stepReasoning strings.Builder
		var stepRawOut strings.Builder
		unmasker := pc.NewStreamUnmasker()
		stepHasContent := false
		stepSawUsage := false
		var stepPromptTokens, stepCompletionTokens, stepTotalTokens int64
		emittedBytes := 0

		for stream.Next() {
			chunk := stream.Current()
			acc.AddChunk(chunk)
			if chunk.JSON.Usage.Valid() && (chunk.Usage.TotalTokens > 0 || chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0) {
				stepSawUsage = true
				stepPromptTokens = chunk.Usage.PromptTokens
				stepCompletionTokens = chunk.Usage.CompletionTokens
				stepTotalTokens = chunk.Usage.TotalTokens
			}
			if len(chunk.Choices) > 0 {
				if rDelta := extractDeltaReasoning(chunk.Choices[0].Delta); rDelta != "" {
					stepReasoning.WriteString(rDelta)
					stepRawOut.WriteString(rDelta)
				}
				if chunk.Choices[0].Delta.Content != "" {
					rawDelta := chunk.Choices[0].Delta.Content
					stepRawOut.WriteString(rawDelta)
					if !stepHasContent && step > 0 && finalRestored.Len() > 0 {
						cur := finalRestored.String()
						sep := "\n\n"
						if strings.HasSuffix(cur, "\n\n") {
							sep = ""
						} else if strings.HasSuffix(cur, "\n") {
							sep = "\n"
						}
						if sep != "" {
							finalMasked.WriteString(sep)
							finalRestored.WriteString(sep)
							emittedBytes += len(sep)
							if emit != nil {
								emit("delta", map[string]string{"text": sep})
							}
						}
					}
					stepHasContent = true
					finalMasked.WriteString(rawDelta)
					if restored := unmasker.Write(rawDelta); restored != "" {
						finalRestored.WriteString(restored)
						emittedBytes += len(restored)
						if emit != nil {
							emit("delta", map[string]string{"text": restored})
						}
					}
				}
			}
		}
		// 刷新流式尾部缓冲，确保末尾替身无遗漏还原
		if tail := unmasker.Flush(); tail != "" {
			finalRestored.WriteString(tail)
			emittedBytes += len(tail)
			if emit != nil {
				emit("delta", map[string]string{"text": tail})
			}
		}

		if stepSawUsage {
			res.PromptTokens += stepPromptTokens
			res.CompletionTokens += stepCompletionTokens
			res.TotalTokens += stepTotalTokens
		}

		// 若客户端中途断连或上游中转站未回传 usage，只要本轮已实际吐出文本或 ToolCalls，立即按保守估算累加本轮 Token 防逃单与多步透支
		hasToolCalls := len(acc.Choices) > 0 && len(acc.Choices[0].Message.ToolCalls) > 0
		if !stepSawUsage && (stepRawOut.Len() > 0 || hasToolCalls) {
			outSample := stepRawOut.String()
			if hasToolCalls {
				for _, tc := range acc.Choices[0].Message.ToolCalls {
					outSample += " " + tc.Function.Name + " " + tc.Function.Arguments
				}
			}
			estIn, estOut := estimateFallbackTokens(approxInputBuilder.String(), outSample)
			res.PromptTokens += estIn
			res.CompletionTokens += estOut
			res.TotalTokens += estIn + estOut
		}

		if err := stream.Err(); err != nil {
			return acc, stepReasoning.String(), emittedBytes, err
		}
		return acc, stepReasoning.String(), emittedBytes, nil
	}

	const maxToolSteps = 6
	for step := 0; step <= maxToolSteps; step++ {
		isFinalSynthesis := step == maxToolSteps

		// 每轮推理前按「本请求已累计消耗的真实估算点数 + 下一步最低扣点」同步扩容 Redis Hold 并复核剩余点数，彻底封堵并发多轮 Tool Calling 透支
		if route != nil && route.Billed && s.billing != nil && userID != uuid.Nil {
			var requiredCredits int64 = 1
			pricing := s.billing.ResolveModelPricing(ctx, cfg.ChatModel)
			stepMin := pricing.MinChargeCredits
			if stepMin < 1 {
				stepMin = 1
			}
			if step == 0 {
				requiredCredits = stepMin
			} else {
				estAccumulated := s.billing.EstimateAICredits(ctx, cfg.ChatModel, res.PromptTokens, res.CompletionTokens)
				if estAccumulated < int64(step)*stepMin {
					estAccumulated = int64(step) * stepMin
				}
				requiredCredits = estAccumulated + stepMin
			}
			if route.ExpandHold != nil {
				if err := route.ExpandHold(ctx, requiredCredits); err != nil {
					return snapshotResult(), err
				}
			} else if _, err := s.billing.CheckAICreditsAvailable(ctx, userID, cfg.ChatModel, requiredCredits); err != nil {
				return snapshotResult(), err
			}
		}

		reqParams := openai.ChatCompletionNewParams{
			Model:    shared.ChatModel(cfg.ChatModel),
			Messages: messages,
			Tools:    toolsDef,
		}
		if includeUsage {
			reqParams.StreamOptions = openai.ChatCompletionStreamOptionsParam{
				IncludeUsage: openai.Bool(true),
			}
		}

		if isFinalSynthesis {
			reqParams.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{
				OfAuto: openai.String("none"),
			}
			_, _, emittedBytes, err := runStreamStep(reqParams, step)
			if err != nil && emittedBytes == 0 && ctx.Err() == nil {
				// 部分网关不接受 tool_choice="none"，回退为依赖最后一条 ToolMessage 系统汇总提示重试一次
				reqParams.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{}
				_, _, _, err = runStreamStep(reqParams, step)
			}
			if err != nil {
				return snapshotResult(), fmt.Errorf("ai.StreamChat(step %d): %w", step, err)
			}
			break
		}

		acc, stepReasoningStr, _, err := runStreamStep(reqParams, step)
		if err != nil {
			return snapshotResult(), fmt.Errorf("ai.StreamChat(step %d): %w", step, err)
		}

		if len(acc.Choices) == 0 {
			break
		}
		choice := acc.Choices[0]
		if len(choice.Message.ToolCalls) == 0 {
			break
		}

		// 回放给上游 LLM 的 assistant tool_calls 保持脱敏形态（choice.Message 原样保留替身）
		messages = append(messages, buildAssistantToolCallReplayMessage(
			choice.Message,
			stepReasoningStr,
			needReasoningReplay,
		))

		for tcIdx, tc := range choice.Message.ToolCalls {
			fnName := tc.Function.Name
			maskedArgs := tc.Function.Arguments

			// [Magpie 闭环 1] Pre-tool revelation：将 LLM 吐出的替身入参还原为原文再调用本地工具
			realArgs := pc.UnmaskJSON(maskedArgs)

			emitArgs := realArgs
			if pc.ArchiveAsSurrogate() {
				emitArgs = maskedArgs
			}
			if emit != nil {
				emit("tool_call", map[string]any{"id": tc.ID, "name": fnName, "arguments": emitArgs})
			}

			var realResStr string
			if executor != nil {
				out, execErr := executor.ExecuteForSidebar(ctx, userID, fnName, realArgs)
				if execErr != nil {
					realResStr = `{"error":` + fmt.Sprintf("%q", execErr.Error()) + `}`
				} else {
					realResStr = out
				}
			} else {
				realResStr = `{"error":"tool executor unavailable"}`
			}

			// [Magpie 闭环 2] Post-tool redaction：本地工具执行结果再脱敏后喂回上游 LLM
			maskedResStr := pc.MaskJSON(ctx, realResStr)
			pc.Save(ctx)

			displayRes := realResStr
			if pc.ArchiveAsSurrogate() {
				displayRes = maskedResStr
			}
			res.RecordedTools = append(res.RecordedTools, map[string]any{
				"name":   fnName,
				"result": truncateRunes(displayRes, 300),
			})
			if emit != nil {
				emit("tool_result", map[string]any{"id": tc.ID, "name": fnName, "preview": truncateRunes(displayRes, 240)})
			}

			// 将再脱敏后的工具结果（附加防注入数据边界说明）喂回上游模型
			toolPayloadForLLM := maskedResStr
			if fnName == "search_emails" || fnName == "get_thread" || fnName == "list_threads" {
				toolPayloadForLLM = wrapUntrustedEmailContent("tool_"+fnName, maskedResStr)
			}
			if step == maxToolSteps-1 && tcIdx == len(choice.Message.ToolCalls)-1 {
				if isZH(ctx) {
					toolPayloadForLLM += "\n\n[系统提示：工具调用轮次已达上限，请勿再调用任何工具，直接基于以上已获取的邮件结果向用户输出完整、准确的总结回答。]"
				} else {
					toolPayloadForLLM += "\n\n[System Notice: Maximum tool-calling steps reached. Do not call any more tools; synthesize a complete, accurate final answer directly from the email results retrieved above.]"
				}
			}
			approxInputBuilder.WriteString("\n")
			approxInputBuilder.WriteString(toolPayloadForLLM)
			messages = append(messages, openai.ToolMessage(toolPayloadForLLM, tc.ID))
		}
	}

	if strings.TrimSpace(finalRestored.String()) == "" && len(res.RecordedTools) > 0 {
		fallback := "Mail tools finished running, but the model returned an empty reply. Please try again or start a new chat."
		if isZH(ctx) {
			fallback = "已完成邮件工具检索，但模型未生成最终文本回复，请稍后重试或新建对话再试。"
		}
		finalRestored.WriteString(fallback)
		finalMasked.WriteString(fallback)
		if emit != nil {
			emit("delta", map[string]string{"text": fallback})
		}
	}

	return snapshotResult(), nil
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
