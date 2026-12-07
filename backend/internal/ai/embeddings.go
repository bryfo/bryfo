package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/crypto"
	"bryfo/internal/ops"
	"bryfo/internal/settings"
	"bryfo/internal/sse"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/openai/openai-go/v3"
	"github.com/pgvector/pgvector-go"
	"github.com/redis/go-redis/v9"
)

const (
	defaultStaleReindexAfter = 30 * time.Minute
	maxVectorHNSWDim         = 2000
	maxHalfvecHNSWDim        = 4000
)

var (
	ErrAIDisabled            = errors.New("AI features are temporarily disabled by administrator")
	ErrUserDisabled          = errors.New("user account is disabled")
	ErrReindexAlreadyRunning = errors.New("embedding reindex job is already building")
)

type EmbeddingModelRecord struct {
	ID            int        `json:"id"`
	BaseURL       string     `json:"base_url"`
	ModelName     string     `json:"model_name"`
	Dimensions    int        `json:"dimensions"`
	IndexName     string     `json:"index_name"`
	Status        string     `json:"status"`
	TotalMessages int        `json:"total_messages"`
	DoneMessages  int        `json:"done_messages"`
	LastError     *string    `json:"last_error,omitempty"`
	ActivatedAt   *time.Time `json:"activated_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type ReindexEnqueuer interface {
	EnqueueReindexEmbeddings(ctx context.Context, modelID int) error
}

type ClassifyEnqueuer interface {
	EnqueueClassifyBackfill(ctx context.Context, userID *uuid.UUID, force bool) error
}

type Service struct {
	db                    *pgxpool.Pool
	rdb                   *redis.Client
	keyring               *crypto.KeyRing
	settings              *settings.Store
	billing               *billing.Service
	opsSvc                *ops.Service
	hub                   *sse.Hub
	logger                *slog.Logger
	enqueuer              ReindexEnqueuer
	classifyEnq           ClassifyEnqueuer
	allowPrivateEndpoints bool
	retryBaseBackoff      time.Duration

	classifyMu     sync.RWMutex
	classifyLocks  map[string]bool
	classifyStates map[string]classifyProgressState

	jevMu      sync.RWMutex
	jevSignals map[uuid.UUID]JevTriageSignal

	usageMu       sync.Mutex
	memDailyCalls map[string]int

	guardMu           sync.RWMutex
	aiDisabledChecker func(ctx context.Context) bool
	userActiveChecker func(ctx context.Context, userID uuid.UUID) bool
	sentSamplesLoader func(ctx context.Context, userID uuid.UUID) ([]string, error)
	writingStyleLoad  func(ctx context.Context, userID uuid.UUID) (bool, string, error)
	writingStyleSave  func(ctx context.Context, userID uuid.UUID, enabled bool, profile string) error
	otpTargetLoader   func(ctx context.Context, userID, threadID uuid.UUID) (*pendingOTPTarget, bool)
	otpTargetSaver    func(ctx context.Context, userID, msgID uuid.UUID, code string) error
}

func NewService(db *pgxpool.Pool, settingsStore *settings.Store, hub *sse.Hub, logger *slog.Logger) *Service {
	return &Service{
		db:                    db,
		settings:              settingsStore,
		hub:                   hub,
		logger:                logger,
		allowPrivateEndpoints: true, // 默认兼容本机 Ollama/vLLM；可通过 AI_ALLOW_PRIVATE_ENDPOINTS=false 关闭
		retryBaseBackoff:      defaultRetryBackoff,
	}
}

func (s *Service) SetRedis(rdb *redis.Client) {
	s.rdb = rdb
}

func (s *Service) SetKeyRing(kr *crypto.KeyRing) {
	s.keyring = kr
}

func (s *Service) SetAllowPrivateEndpoints(allow bool) {
	s.allowPrivateEndpoints = allow
}

func (s *Service) SetRetryBaseBackoff(d time.Duration) {
	s.retryBaseBackoff = d
}

func (s *Service) SetReindexEnqueuer(enq ReindexEnqueuer) {
	s.enqueuer = enq
}

func (s *Service) SetClassifyEnqueuer(enq ClassifyEnqueuer) {
	s.classifyEnq = enq
}

// SetAIDisabledChecker 注入全局 AI 紧急熔断开关检查器（覆盖 HTTP、MCP 与后台 Asynq Worker）。
func (s *Service) SetAIDisabledChecker(fn func(ctx context.Context) bool) {
	if s == nil {
		return
	}
	s.guardMu.Lock()
	s.aiDisabledChecker = fn
	s.guardMu.Unlock()
}

// SetUserActiveChecker 注入用户账号活跃状态检查器，用于在后台队列与实时调用入口拦截已封禁账号。
func (s *Service) SetUserActiveChecker(fn func(ctx context.Context, userID uuid.UUID) bool) {
	if s == nil {
		return
	}
	s.guardMu.Lock()
	s.userActiveChecker = fn
	s.guardMu.Unlock()
}

// IsAIDisabled 返回全局 AI 紧急熔断开关是否开启（优先调用注入的检查器，未注入时回退读取 system_settings.site_policy_config）。
func (s *Service) IsAIDisabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	s.guardMu.RLock()
	fn := s.aiDisabledChecker
	s.guardMu.RUnlock()
	if fn != nil {
		return fn(ctx)
	}
	if s.settings != nil {
		if raw, ok, err := s.settings.Get(ctx, "site_policy_config"); err == nil && ok && strings.TrimSpace(raw) != "" {
			var pol struct {
				AIDisabled *bool `json:"ai_disabled"`
			}
			if json.Unmarshal([]byte(raw), &pol) == nil && pol.AIDisabled != nil {
				return *pol.AIDisabled
			}
		}
	}
	return false
}

// IsUserActive 检查指定用户是否处于未禁用状态（优先调用注入的检查器，未注入且存在 DB 连接池时核查 users.is_active）。
func (s *Service) IsUserActive(ctx context.Context, userID uuid.UUID) bool {
	if s == nil || userID == uuid.Nil {
		return true
	}
	s.guardMu.RLock()
	fn := s.userActiveChecker
	s.guardMu.RUnlock()
	if fn != nil {
		return fn(ctx, userID)
	}
	if s.db != nil {
		var active bool
		err := s.db.QueryRow(ctx, `SELECT is_active FROM users WHERE id = $1`, userID).Scan(&active)
		if err == nil {
			return active
		}
	}
	return true
}

func (s *Service) checkAIGuards(ctx context.Context, userID uuid.UUID) error {
	if s.IsAIDisabled(ctx) {
		return ErrAIDisabled
	}
	if userID != uuid.Nil && !s.IsUserActive(ctx, userID) {
		return ErrUserDisabled
	}
	return nil
}

// StartMaintenance 在启动时立即巡检并每 10 分钟清理卡死超过 30 分钟的 building 向量重建任务（[4.2 P1]）。
func (s *Service) StartMaintenance(ctx context.Context) {
	if s.db == nil {
		return
	}
	if recovered, err := s.RecoverStaleReindexJobs(ctx, defaultStaleReindexAfter); err != nil {
		if s.logger != nil {
			s.logger.Warn("ai.StartMaintenance: initial stale reindex recovery failed", "err", err)
		}
	} else if recovered > 0 && s.logger != nil {
		s.logger.Warn("ai.StartMaintenance: marked stale building embedding jobs as failed", "count", recovered)
	}

	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if recovered, err := s.RecoverStaleReindexJobs(ctx, defaultStaleReindexAfter); err != nil {
					if s.logger != nil {
						s.logger.Warn("ai.StartMaintenance: periodic stale reindex recovery failed", "err", err)
					}
				} else if recovered > 0 && s.logger != nil {
					s.logger.Warn("ai.StartMaintenance: recovered stale building embedding jobs", "count", recovered)
				}
			}
		}
	}()
}

// RecoverStaleReindexJobs 巡检卡在 building 超过 staleAfter（默认 30 分钟）的重建任务并标为失败。
func (s *Service) RecoverStaleReindexJobs(ctx context.Context, staleAfter time.Duration) (int, error) {
	if s.db == nil {
		return 0, nil
	}
	if staleAfter <= 0 {
		staleAfter = defaultStaleReindexAfter
	}
	cutoff := time.Now().Add(-staleAfter)
	errMsg := fmt.Sprintf("Embedding reindex job timed out after %d minutes without progress and was automatically marked as failed. Please trigger reindexing again.", int(staleAfter.Minutes()))
	if isZH(ctx) {
		errMsg = fmt.Sprintf("向量重建任务中断超时（超过 %d 分钟未更新进度），已自动标记为失败，请重新触发重建", int(staleAfter.Minutes()))
	}
	rows, err := s.db.Query(ctx, `
		UPDATE embedding_models
		SET status = 'failed',
		    last_error = $1,
		    updated_at = now()
		WHERE status = 'building'
		  AND COALESCE(updated_at, created_at) < $2
		RETURNING id
	`, errMsg, cutoff)
	if err != nil {
		return 0, fmt.Errorf("ai.RecoverStaleReindexJobs: %w", err)
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if scanErr := rows.Scan(&id); scanErr == nil {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		s.broadcastReindexProgress(ctx, id, "failed", 0, 0)
	}
	return len(ids), rows.Err()
}

// buildHNSWIndexSQL 按维度生成部分表达式 HNSW 索引 DDL：
// - 1..2000 维：vector(dim) + vector_cosine_ops
// - 2001..4000 维：halfvec(dim) + halfvec_cosine_ops（pgvector >= 0.7）
// - >4000 维：不支持 HNSW，返回 false 回退精确扫描
func buildHNSWIndexSQL(indexName string, dim, modelID int) (string, bool) {
	if dim <= 0 || indexName == "" {
		return "", false
	}
	if dim <= maxVectorHNSWDim {
		return fmt.Sprintf(
			`CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON message_embeddings USING hnsw ((embedding::vector(%d)) vector_cosine_ops) WHERE (model_id = %d)`,
			indexName, dim, modelID,
		), true
	}
	if dim <= maxHalfvecHNSWDim {
		return fmt.Sprintf(
			`CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON message_embeddings USING hnsw ((embedding::halfvec(%d)) halfvec_cosine_ops) WHERE (model_id = %d)`,
			indexName, dim, modelID,
		), true
	}
	return "", false
}

func (s *Service) EmbedTexts(ctx context.Context, baseURL, apiKey, userAgent, model string, texts []string) ([][]float32, error) {
	vecs, _, _, err := s.embedTextsRaw(ctx, baseURL, apiKey, userAgent, model, texts)
	return vecs, err
}

const maxEmbedInputsPerRequest = 8

func (s *Service) embedTextsRaw(ctx context.Context, baseURL, apiKey, userAgent, model string, texts []string) ([][]float32, int64, int64, error) {
	if apiKey == "" {
		return nil, 0, 0, fmt.Errorf("ai.EmbedTexts: Embedding API key not configured")
	}
	if strings.TrimSpace(baseURL) == "" {
		return nil, 0, 0, fmt.Errorf("ai.EmbedTexts: Embedding Base URL not configured")
	}
	if len(texts) == 0 {
		return nil, 0, 0, nil
	}
	client := s.newEmbeddingOpenAIClient(baseURL, apiKey, userAgent)
	out := make([][]float32, 0, len(texts))
	var promptTokens, totalTokens int64
	for start := 0; start < len(texts); start += maxEmbedInputsPerRequest {
		end := start + maxEmbedInputsPerRequest
		if end > len(texts) {
			end = len(texts)
		}
		resp, err := client.Embeddings.New(ctx, openai.EmbeddingNewParams{
			Model: openai.EmbeddingModel(model),
			Input: openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: texts[start:end]},
		})
		if err != nil {
			return nil, 0, 0, fmt.Errorf("ai.EmbedTexts(%s): %w", model, err)
		}
		promptTokens += resp.Usage.PromptTokens
		totalTokens += resp.Usage.TotalTokens
		for _, item := range resp.Data {
			vec := make([]float32, len(item.Embedding))
			for j, f := range item.Embedding {
				vec[j] = float32(f)
			}
			out = append(out, vec)
		}
	}
	return out, promptTokens, totalTokens, nil
}

// embedTextsWithPrivacy 根据隐私策略（high_risk_only | full | off）先对出站文本做脱敏再调用 Embedding API，并异步记录用量、错误码与耗时统计。
func (s *Service) embedTextsWithPrivacy(ctx context.Context, userID *uuid.UUID, baseURL, apiKey, userAgent, model string, texts []string) ([][]float32, []string, *privacyContext, error) {
	if userID != nil && *userID != uuid.Nil && usageUserIDFromContext(ctx) == nil {
		ctx = WithUsageUserID(ctx, *userID)
	}
	pc := s.preparePrivacy(ctx, "embedding", "")
	masked := make([]string, len(texts))
	for i, t := range texts {
		masked[i] = pc.MaskText(ctx, t)
	}
	startedAt := time.Now()
	vecs, promptTok, totalTok, err := s.embedTextsRaw(ctx, baseURL, apiKey, userAgent, model, masked)
	latency := time.Since(startedAt)
	if s.opsSvc != nil {
		s.opsSvc.RecordAILatency("site", "embedding", latency.Seconds())
	}
	if err != nil {
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest("site", "embedding", "error")
		}
		s.recordAIUsageTelemetryWithMode(userID, "site", "embedding", model, 0, 0, 0, pc.HitsByKind(), "error", classifyAIErrorCode(err), int(latency.Milliseconds()))
		return nil, masked, pc, err
	}
	s.recordAIUsageTelemetryWithMode(userID, "site", "embedding", model, promptTok, 0, totalTok, pc.HitsByKind(), "ok", "", int(latency.Milliseconds()))
	return vecs, masked, pc, nil
}

func ChunkText(text string, maxRunes, overlap int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if maxRunes <= 0 {
		maxRunes = 800
	}
	if overlap < 0 || overlap >= maxRunes {
		overlap = 100
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	step := maxRunes - overlap
	for start := 0; start < len(runes); start += step {
		end := start + maxRunes
		if end > len(runes) {
			end = len(runes)
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		if end == len(runes) || len(chunks) >= 16 {
			break
		}
	}
	return chunks
}

const maxAttachmentEmbedRunes = 4000

type attachmentEmbedSnippet struct {
	Filename      string
	ExtractedText string
}

func composeMessageEmbeddingText(subject, fromEmail, bodyText string, atts []attachmentEmbedSnippet) string {
	base := strings.TrimSpace(subject + "\nFrom: " + fromEmail + "\n" + bodyText)
	if len(atts) == 0 {
		return base
	}
	var attBuilder strings.Builder
	usedRunes := 0
	for _, att := range atts {
		if usedRunes >= maxAttachmentEmbedRunes {
			break
		}
		text := strings.TrimSpace(att.ExtractedText)
		if text == "" {
			continue
		}
		name := strings.TrimSpace(att.Filename)
		header := "[Attachment]"
		if name != "" {
			header = "[Attachment: " + name + "]"
		}
		remaining := maxAttachmentEmbedRunes - usedRunes
		textRunes := []rune(text)
		if len(textRunes) > remaining {
			text = strings.TrimSpace(string(textRunes[:remaining]))
			if text == "" {
				break
			}
			usedRunes = maxAttachmentEmbedRunes
		} else {
			usedRunes += len(textRunes)
		}
		if attBuilder.Len() > 0 {
			attBuilder.WriteString("\n\n")
		}
		attBuilder.WriteString(header)
		attBuilder.WriteByte('\n')
		attBuilder.WriteString(text)
	}
	if attBuilder.Len() == 0 {
		return base
	}
	if base == "" {
		return attBuilder.String()
	}
	return base + "\n\n" + attBuilder.String()
}

func (s *Service) loadAttachmentTextsForMessages(ctx context.Context, msgIDs []uuid.UUID) map[uuid.UUID][]attachmentEmbedSnippet {
	if s == nil || s.db == nil || len(msgIDs) == 0 {
		return nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT message_id, COALESCE(filename, ''), COALESCE(extracted_text, '')
		FROM attachments
		WHERE message_id = ANY($1)
		  AND extracted_text <> ''
		ORDER BY created_at ASC, id ASC
	`, msgIDs)
	if err != nil {
		if s.logger != nil {
			s.logger.Debug("ai.loadAttachmentTextsForMessages: query skipped", "err", err)
		}
		return nil
	}
	defer rows.Close()

	out := make(map[uuid.UUID][]attachmentEmbedSnippet)
	for rows.Next() {
		var mid uuid.UUID
		var sn attachmentEmbedSnippet
		if err := rows.Scan(&mid, &sn.Filename, &sn.ExtractedText); err != nil {
			continue
		}
		if strings.TrimSpace(sn.ExtractedText) == "" {
			continue
		}
		out[mid] = append(out[mid], sn)
	}
	return out
}

func (s *Service) ListEmbeddingModels(ctx context.Context) ([]EmbeddingModelRecord, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, base_url, model_name, dimensions, index_name, status,
		       total_messages, done_messages, last_error, activated_at, created_at
		FROM embedding_models
		ORDER BY id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("ai.ListEmbeddingModels: %w", err)
	}
	defer rows.Close()

	out := make([]EmbeddingModelRecord, 0)
	for rows.Next() {
		var r EmbeddingModelRecord
		if err := rows.Scan(
			&r.ID, &r.BaseURL, &r.ModelName, &r.Dimensions, &r.IndexName, &r.Status,
			&r.TotalMessages, &r.DoneMessages, &r.LastError, &r.ActivatedAt, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) GetActiveEmbeddingModel(ctx context.Context) (*EmbeddingModelRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var r EmbeddingModelRecord
	err := s.db.QueryRow(ctx, `
		SELECT id, base_url, model_name, dimensions, index_name, status,
		       total_messages, done_messages, last_error, activated_at, created_at
		FROM embedding_models
		WHERE status = 'active'
		LIMIT 1
	`).Scan(
		&r.ID, &r.BaseURL, &r.ModelName, &r.Dimensions, &r.IndexName, &r.Status,
		&r.TotalMessages, &r.DoneMessages, &r.LastError, &r.ActivatedAt, &r.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ai.GetActiveEmbeddingModel: %w", err)
	}
	return &r, nil
}

// StartEmbeddingReindex 自动探测新模型维度、创建该维度的部分表达式 HNSW 索引（含 2001..4000 维 halfvec）并触发后台分批重建。
// 安全红线：严禁在此接口隐式覆写 system_settings 中的 ai_embedding_base_url；
// 若传入的 baseURLOverride 与已保存配置的 scheme://host:port 不同，直接拒绝将已存 Embedding API Key 发往新端点！
func (s *Service) StartEmbeddingReindex(ctx context.Context, modelOverride, baseURLOverride string, wipeOld bool) (*EmbeddingModelRecord, error) {
	if s.IsAIDisabled(ctx) {
		return nil, ErrAIDisabled
	}
	// 触发新重建前顺手清理卡死超时的旧 building 任务，并拦截并发重复 building 任务防烧双倍 API 费用
	_, _ = s.RecoverStaleReindexJobs(ctx, defaultStaleReindexAfter)
	if s.db != nil {
		var buildingID int
		if err := s.db.QueryRow(ctx, `SELECT id FROM embedding_models WHERE status = 'building' LIMIT 1`).Scan(&buildingID); err == nil {
			return nil, fmt.Errorf("%w (model_id=%d)", ErrReindexAlreadyRunning, buildingID)
		}
	}

	cfg, err := s.settings.GetAIConfig(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.EmbeddingAPIKey == "" {
		if isZH(ctx) {
			return nil, fmt.Errorf("请先在「Embedding 向量模型」中配置并保存独立的 Embedding API Key")
		}
		return nil, fmt.Errorf("please configure and save a dedicated Embedding API Key under Embedding Models first")
	}
	savedBaseURL := strings.TrimRight(strings.TrimSpace(cfg.EmbeddingBaseURL), "/")
	baseURL := savedBaseURL
	if override := strings.TrimRight(strings.TrimSpace(baseURLOverride), "/"); override != "" {
		if _, verr := validateAIEndpointURL(ctx, override, s.allowPrivateEndpoints || isApprovedEmbeddingSidecarURL(override)); verr != nil {
			if isZH(ctx) {
				return nil, fmt.Errorf("Embedding Base URL 被安全策略拦截: %w", verr)
			}
			return nil, fmt.Errorf("Embedding Base URL blocked by security policy: %w", verr)
		}
		if savedBaseURL == "" || !billing.SameEndpointOrigin(override, savedBaseURL) {
			if isZH(ctx) {
				return nil, fmt.Errorf("%w: Embedding Base URL 已变更，请先保存新的 Base URL 与 API Key 后再触发向量重建", billing.ErrAPIKeyReentryRequired)
			}
			return nil, fmt.Errorf("%w: Embedding Base URL changed; please save the new Base URL and API Key before triggering reindex", billing.ErrAPIKeyReentryRequired)
		}
		baseURL = override
	}
	if baseURL == "" {
		if isZH(ctx) {
			return nil, fmt.Errorf("请先在「Embedding 向量模型」中配置独立的 Embedding API Base URL")
		}
		return nil, fmt.Errorf("please configure a dedicated Embedding API Base URL under Embedding Models first")
	}
	if _, verr := validateAIEndpointURL(ctx, baseURL, s.allowPrivateEndpoints || isApprovedEmbeddingSidecarURL(baseURL)); verr != nil {
		if isZH(ctx) {
			return nil, fmt.Errorf("Embedding Base URL 被安全策略拦截: %w", verr)
		}
		return nil, fmt.Errorf("Embedding Base URL blocked by security policy: %w", verr)
	}

	modelName := strings.TrimSpace(cfg.EmbeddingModel)
	if strings.TrimSpace(modelOverride) != "" {
		modelName = strings.TrimSpace(modelOverride)
	}
	if modelName == "" {
		if isZH(ctx) {
			return nil, fmt.Errorf("请先选择或填写 Embedding 模型名称")
		}
		return nil, fmt.Errorf("please select or enter an Embedding model name")
	}

	// 1. 探测新模型实际返回维度，不写死任何固定维数
	vecs, err := s.EmbedTexts(ctx, baseURL, cfg.EmbeddingAPIKey, cfg.EmbeddingUserAgent, modelName, []string{"dimension probe"})
	if err != nil {
		return nil, fmt.Errorf("ai.StartEmbeddingReindex: probe model %q failed: %w", modelName, err)
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil, fmt.Errorf("ai.StartEmbeddingReindex: model %q returned empty embedding", modelName)
	}
	dim := len(vecs[0])
	if dim <= 0 || dim > 16000 {
		return nil, fmt.Errorf("ai.StartEmbeddingReindex: unsupported embedding dimension %d", dim)
	}

	var totalMsgs int
	if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE is_draft = FALSE`).Scan(&totalMsgs); err != nil {
		return nil, err
	}

	// 2. 原子插入新模型记录（若并发已有 building 任务则返回冲突错误）
	var rec EmbeddingModelRecord
	tmpIndexName := fmt.Sprintf("idx_msg_emb_hnsw_tmp_%d", time.Now().UnixNano())
	err = s.db.QueryRow(ctx, `
		INSERT INTO embedding_models (base_url, model_name, dimensions, index_name, status, total_messages, done_messages, updated_at)
		SELECT $1, $2, $3, $4, 'building', $5, 0, now()
		WHERE NOT EXISTS (SELECT 1 FROM embedding_models WHERE status = 'building')
		RETURNING id, base_url, model_name, dimensions, index_name, status, total_messages, done_messages, created_at
	`, baseURL, modelName, dim, tmpIndexName, totalMsgs).Scan(
		&rec.ID, &rec.BaseURL, &rec.ModelName, &rec.Dimensions, &rec.IndexName, &rec.Status,
		&rec.TotalMessages, &rec.DoneMessages, &rec.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReindexAlreadyRunning
	}
	if err != nil {
		return nil, fmt.Errorf("ai.StartEmbeddingReindex: insert model record: %w", err)
	}

	rec.IndexName = fmt.Sprintf("idx_msg_emb_hnsw_m%d", rec.ID)
	_, _ = s.db.Exec(ctx, `UPDATE embedding_models SET index_name = $1, updated_at = now() WHERE id = $2`, rec.IndexName, rec.ID)

	// 3. 动态创建该维度的部分表达式 HNSW 索引（<=2000 走 vector，2001..4000 走 halfvec，>4000 回退精确扫描）
	if createIdxSQL, ok := buildHNSWIndexSQL(rec.IndexName, dim, rec.ID); ok {
		if _, err := s.db.Exec(ctx, createIdxSQL); err != nil {
			if s.logger != nil {
				s.logger.Warn("create partial HNSW index failed, will fallback to seq scan",
					"index", rec.IndexName, "dimensions", dim, "err", err)
			}
		}
	}

	if wipeOld {
		oldModels, _ := s.ListEmbeddingModels(ctx)
		for _, om := range oldModels {
			if om.ID != rec.ID && om.Status != "active" && om.Status != "building" {
				_ = s.DeleteEmbeddingModel(ctx, om.ID)
			}
		}
	}

	if totalMsgs == 0 {
		if err := s.activateModel(ctx, rec.ID); err != nil {
			return nil, err
		}
		rec.Status = "active"
		return &rec, nil
	}

	if s.enqueuer != nil {
		if err := s.enqueuer.EnqueueReindexEmbeddings(ctx, rec.ID); err != nil {
			return nil, fmt.Errorf("ai.StartEmbeddingReindex: enqueue: %w", err)
		}
	}
	return &rec, nil
}

// RunReindexJob 由 asynq 低优队列执行，分批重算全库邮件向量，单批异常自动降级逐封跳过坏邮件，
// 激活切换前补扫重建期间新入库的增量邮件，并在成功激活时同步更新 ai_embedding_model。
func (s *Service) RunReindexJob(ctx context.Context, modelID int) error {
	if s.IsAIDisabled(ctx) {
		return ErrAIDisabled
	}
	cfg, err := s.settings.GetAIConfig(ctx)
	if err != nil || cfg.EmbeddingAPIKey == "" {
		return fmt.Errorf("ai.RunReindexJob: missing Embedding API key")
	}

	var rec EmbeddingModelRecord
	err = s.db.QueryRow(ctx, `
		SELECT id, base_url, model_name, dimensions, index_name, status, total_messages, done_messages
		FROM embedding_models WHERE id = $1
	`, modelID).Scan(&rec.ID, &rec.BaseURL, &rec.ModelName, &rec.Dimensions, &rec.IndexName, &rec.Status, &rec.TotalMessages, &rec.DoneMessages)
	if err != nil {
		return fmt.Errorf("ai.RunReindexJob: load model %d: %w", modelID, err)
	}
	if strings.TrimSpace(cfg.EmbeddingBaseURL) != "" && !billing.SameEndpointOrigin(rec.BaseURL, cfg.EmbeddingBaseURL) {
		return s.markReindexFailed(ctx, modelID, fmt.Errorf("%w: model base_url origin does not match configured Embedding Base URL", billing.ErrAPIKeyReentryRequired))
	}

	type msgRow struct {
		id, userID, accountID uuid.UUID
		text                  string
	}
	type chunkRef struct {
		msg      msgRow
		chunkIdx int
		text     string
	}
	type userChunkGroup struct {
		userID uuid.UUID
		msgs   []msgRow
		refs   []chunkRef
		inputs []string
	}

	var embeddedChunks int
	var consecutiveMsgFails int

	upsertEmbeddings := func(refs []chunkRef, vecs [][]float32, maskedInputs []string, pc *privacyContext) {
		for i, ref := range refs {
			if i >= len(vecs) || len(vecs[i]) != rec.Dimensions {
				continue
			}
			storedText := ref.text
			if pc.ArchiveAsSurrogate() && i < len(maskedInputs) {
				storedText = maskedInputs[i]
			}
			_, err := s.db.Exec(ctx, `
				INSERT INTO message_embeddings (user_id, account_id, message_id, model_id, chunk_index, chunk_text, embedding)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
				ON CONFLICT (message_id, chunk_index, model_id) DO UPDATE
					SET chunk_text = EXCLUDED.chunk_text, embedding = EXCLUDED.embedding
			`, ref.msg.userID, ref.msg.accountID, ref.msg.id, modelID, ref.chunkIdx, storedText, pgvector.NewVector(vecs[i]))
			if err != nil {
				if s.logger != nil {
					s.logger.Warn("upsert message embedding failed", "msg_id", ref.msg.id, "err", err)
				}
			} else {
				embeddedChunks++
			}
		}
	}

	processBatch := func(batch []msgRow) error {
		var groupOrder []uuid.UUID
		groups := make(map[uuid.UUID]*userChunkGroup)
		for _, m := range batch {
			if !s.IsUserActive(ctx, m.userID) {
				continue
			}
			chunks := ChunkText(m.text, 800, 100)
			if len(chunks) == 0 {
				continue
			}
			g, ok := groups[m.userID]
			if !ok {
				g = &userChunkGroup{userID: m.userID}
				groups[m.userID] = g
				groupOrder = append(groupOrder, m.userID)
			}
			g.msgs = append(g.msgs, m)
			for idx, ch := range chunks {
				g.refs = append(g.refs, chunkRef{msg: m, chunkIdx: idx, text: ch})
				g.inputs = append(g.inputs, ch)
			}
		}

		for _, uid := range groupOrder {
			if s.IsAIDisabled(ctx) {
				return ErrAIDisabled
			}
			g := groups[uid]
			if len(g.inputs) == 0 {
				continue
			}
			uidCopy := uid
			userCtx := WithUsageUserID(ctx, uid)
			vecs, maskedInputs, pc, err := s.embedTextsWithPrivacy(userCtx, &uidCopy, rec.BaseURL, cfg.EmbeddingAPIKey, cfg.EmbeddingUserAgent, rec.ModelName, g.inputs)
			if err == nil {
				consecutiveMsgFails = 0
				upsertEmbeddings(g.refs, vecs, maskedInputs, pc)
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if s.IsAIDisabled(ctx) {
				return ErrAIDisabled
			}
			if s.logger != nil {
				s.logger.Warn("ai.RunReindexJob: batch embedding failed, falling back to per-message retry",
					"model_id", modelID, "user_id", uid, "batch_msgs", len(g.msgs), "err", err)
			}

			// 单批报错时降级为逐封处理，跳过畸形/超长坏邮件而不中断全库重建
			for _, m := range g.msgs {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if s.IsAIDisabled(ctx) {
					return ErrAIDisabled
				}
				mChunks := ChunkText(m.text, 800, 100)
				if len(mChunks) == 0 {
					continue
				}
				mRefs := make([]chunkRef, len(mChunks))
				for idx, ch := range mChunks {
					mRefs[idx] = chunkRef{msg: m, chunkIdx: idx, text: ch}
				}
				mVecs, mMasked, mPC, mErr := s.embedTextsWithPrivacy(userCtx, &uidCopy, rec.BaseURL, cfg.EmbeddingAPIKey, cfg.EmbeddingUserAgent, rec.ModelName, mChunks)
				if mErr != nil {
					consecutiveMsgFails++
					if s.logger != nil {
						s.logger.Warn("ai.RunReindexJob: skipping bad message during reindex",
							"model_id", modelID, "msg_id", m.id, "consecutive_fails", consecutiveMsgFails, "err", mErr)
					}
					if embeddedChunks == 0 && consecutiveMsgFails >= 10 {
						return mErr
					}
					continue
				}
				consecutiveMsgFails = 0
				upsertEmbeddings(mRefs, mVecs, mMasked, mPC)
			}
		}
		return nil
	}

	const batchSize = 5
	var done int
	_ = s.db.QueryRow(ctx, `SELECT COUNT(DISTINCT message_id) FROM message_embeddings WHERE model_id = $1`, modelID).Scan(&done)
	if done > 0 {
		_, _ = s.db.Exec(ctx, `UPDATE embedding_models SET done_messages = $1, updated_at = now() WHERE id = $2`, done, modelID)
	}
	var lastID uuid.UUID

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if s.IsAIDisabled(ctx) {
			return ErrAIDisabled
		}
		var curModelStatus string
		if err := s.db.QueryRow(ctx, `SELECT status FROM embedding_models WHERE id = $1`, modelID).Scan(&curModelStatus); errors.Is(err, pgx.ErrNoRows) || (err == nil && curModelStatus != "building") {
			return nil
		}

		rows, err := s.db.Query(ctx, `
			SELECT m.id, m.user_id, m.account_id, m.subject, m.from_email, m.body_text
			FROM messages m
			JOIN users u ON u.id = m.user_id
			WHERE m.is_draft = FALSE
			  AND u.is_active = TRUE
			  AND m.id > $2
			  AND NOT EXISTS (
				SELECT 1 FROM message_embeddings e
				WHERE e.message_id = m.id AND e.model_id = $1
			  )
			ORDER BY m.id ASC
			LIMIT $3
		`, modelID, lastID, batchSize)
		if err != nil {
			return s.markReindexFailed(ctx, modelID, err)
		}

		type scannedMsg struct {
			row              msgRow
			subj, from, body string
		}
		scanned := make([]scannedMsg, 0, batchSize)
		batchIDs := make([]uuid.UUID, 0, batchSize)
		for rows.Next() {
			var sm scannedMsg
			if err := rows.Scan(&sm.row.id, &sm.row.userID, &sm.row.accountID, &sm.subj, &sm.from, &sm.body); err != nil {
				rows.Close()
				return s.markReindexFailed(ctx, modelID, err)
			}
			scanned = append(scanned, sm)
			batchIDs = append(batchIDs, sm.row.id)
			lastID = sm.row.id
		}
		rows.Close()

		if len(scanned) == 0 {
			break
		}
		attMap := s.loadAttachmentTextsForMessages(ctx, batchIDs)
		batch := make([]msgRow, len(scanned))
		for i, sm := range scanned {
			sm.row.text = composeMessageEmbeddingText(sm.subj, sm.from, sm.body, attMap[sm.row.id])
			batch[i] = sm.row
		}

		if err := processBatch(batch); err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			return s.markReindexFailed(ctx, modelID, err)
		}

		done += len(batch)
		_, _ = s.db.Exec(ctx, `UPDATE embedding_models SET done_messages = $1, updated_at = now() WHERE id = $2`, done, modelID)
		s.broadcastReindexProgress(ctx, modelID, "building", done, rec.TotalMessages)
	}

	// 激活切换前补扫重建期间新入库（随机 UUIDv4 落在游标前而缺失目标 model_id 向量）的增量邮件
	var catchupLastID uuid.UUID
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s.IsAIDisabled(ctx) {
			return s.markReindexFailed(ctx, modelID, ErrAIDisabled)
		}
		var curModelStatus string
		if err := s.db.QueryRow(ctx, `SELECT status FROM embedding_models WHERE id = $1`, modelID).Scan(&curModelStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("reindex aborted: embedding model %d was deleted", modelID)
			}
			return s.markReindexFailed(ctx, modelID, err)
		}
		if curModelStatus != "building" {
			return fmt.Errorf("reindex aborted: embedding model %d status changed to %s", modelID, curModelStatus)
		}
		cRows, err := s.db.Query(ctx, `
			SELECT m.id, m.user_id, m.account_id, m.subject, m.from_email, m.body_text
			FROM messages m
			JOIN users u ON u.id = m.user_id
			WHERE m.is_draft = FALSE
			  AND u.is_active = TRUE
			  AND m.id > $2
			  AND NOT EXISTS (
				SELECT 1 FROM message_embeddings e
				WHERE e.message_id = m.id AND e.model_id = $1
			  )
			ORDER BY m.id ASC
			LIMIT $3
		`, modelID, catchupLastID, batchSize)
		if err != nil {
			return s.markReindexFailed(ctx, modelID, err)
		}
		type catchupMsg struct {
			row              msgRow
			subj, from, body string
		}
		cScanned := make([]catchupMsg, 0, batchSize)
		cBatchIDs := make([]uuid.UUID, 0, batchSize)
		for cRows.Next() {
			var cm catchupMsg
			if err := cRows.Scan(&cm.row.id, &cm.row.userID, &cm.row.accountID, &cm.subj, &cm.from, &cm.body); err != nil {
				cRows.Close()
				return s.markReindexFailed(ctx, modelID, err)
			}
			cScanned = append(cScanned, cm)
			cBatchIDs = append(cBatchIDs, cm.row.id)
			catchupLastID = cm.row.id
		}
		cRows.Close()
		if len(cScanned) == 0 {
			break
		}
		cAttMap := s.loadAttachmentTextsForMessages(ctx, cBatchIDs)
		cBatch := make([]msgRow, len(cScanned))
		for i, cm := range cScanned {
			cm.row.text = composeMessageEmbeddingText(cm.subj, cm.from, cm.body, cAttMap[cm.row.id])
			cBatch[i] = cm.row
		}
		if err := processBatch(cBatch); err != nil {
			return s.markReindexFailed(ctx, modelID, err)
		}
		done += len(cBatch)
		if done > rec.TotalMessages {
			rec.TotalMessages = done
		}
		_, _ = s.db.Exec(ctx, `UPDATE embedding_models SET done_messages = $1, total_messages = GREATEST(total_messages, $1), updated_at = now() WHERE id = $2`, done, modelID)
	}

	if err := s.activateModel(ctx, modelID); err != nil {
		return s.markReindexFailed(ctx, modelID, err)
	}
	s.broadcastReindexProgress(ctx, modelID, "active", done, rec.TotalMessages)
	return nil
}

func (s *Service) activateModel(ctx context.Context, modelID int) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `UPDATE embedding_models SET status = 'deprecated', updated_at = now() WHERE status = 'active' AND id != $1`, modelID)
	if err != nil {
		return err
	}
	var activatedModelName string
	err = tx.QueryRow(ctx, `
		UPDATE embedding_models
		SET status = 'active', activated_at = now(), last_error = NULL, updated_at = now()
		WHERE id = $1
		RETURNING model_name
	`, modelID).Scan(&activatedModelName)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.settings != nil && strings.TrimSpace(activatedModelName) != "" {
		_ = s.settings.Set(ctx, "ai_embedding_model", strings.TrimSpace(activatedModelName), false)
	}
	return nil
}

func (s *Service) markReindexFailed(ctx context.Context, modelID int, cause error) error {
	_, _ = s.db.Exec(ctx, `UPDATE embedding_models SET status = 'failed', last_error = $1, updated_at = now() WHERE id = $2`, cause.Error(), modelID)
	s.broadcastReindexProgress(ctx, modelID, "failed", 0, 0)
	return cause
}

func (s *Service) broadcastReindexProgress(ctx context.Context, modelID int, status string, done, total int) {
	if s.hub == nil || s.db == nil {
		return
	}
	rows, err := s.db.Query(ctx, `SELECT id FROM users WHERE role = 'admin'`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var uid uuid.UUID
		if rows.Scan(&uid) == nil {
			_ = s.hub.Publish(ctx, uid, "ai.reindex_progress", map[string]any{
				"model_id": modelID,
				"status":   status,
				"done":     done,
				"total":    total,
			})
		}
	}
}

func (s *Service) DeleteEmbeddingModel(ctx context.Context, modelID int) error {
	var indexName, status string
	err := s.db.QueryRow(ctx, `SELECT index_name, status FROM embedding_models WHERE id = $1`, modelID).Scan(&indexName, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if status == "active" {
		return fmt.Errorf("ai.DeleteEmbeddingModel: cannot delete currently active model; switch to another model first")
	}
	if status == "building" {
		return fmt.Errorf("%w: cannot delete model while reindex is in progress", ErrReindexAlreadyRunning)
	}
	if strings.HasPrefix(indexName, "idx_msg_emb_hnsw_m") {
		_, _ = s.db.Exec(ctx, fmt.Sprintf(`DROP INDEX CONCURRENTLY IF EXISTS %s`, indexName))
	}
	_, err = s.db.Exec(ctx, `DELETE FROM embedding_models WHERE id = $1`, modelID)
	return err
}

// EmbedSingleMessage 对单封新入库邮件生成向量（使用当前 active 模型；注入所属 user_id 叠加个人隐私策略脱敏出站文本）。
func (s *Service) EmbedSingleMessage(ctx context.Context, messageID uuid.UUID) error {
	if s.IsAIDisabled(ctx) {
		return ErrAIDisabled
	}
	cfg, err := s.settings.GetAIConfig(ctx)
	if err != nil || cfg.EmbeddingAPIKey == "" {
		return nil
	}
	active, err := s.GetActiveEmbeddingModel(ctx)
	if err != nil || active == nil {
		return nil
	}
	if strings.TrimSpace(cfg.EmbeddingBaseURL) != "" && !billing.SameEndpointOrigin(active.BaseURL, cfg.EmbeddingBaseURL) {
		return nil
	}

	var userID, accountID uuid.UUID
	var subj, from, body string
	err = s.db.QueryRow(ctx, `
		SELECT user_id, account_id, subject, from_email, body_text
		FROM messages WHERE id = $1 AND is_draft = FALSE
	`, messageID).Scan(&userID, &accountID, &subj, &from, &body)
	if err != nil {
		return nil
	}
	if !s.IsUserActive(ctx, userID) {
		return ErrUserDisabled
	}
	attMap := s.loadAttachmentTextsForMessages(ctx, []uuid.UUID{messageID})
	chunks := ChunkText(composeMessageEmbeddingText(subj, from, body, attMap[messageID]), 800, 100)
	if len(chunks) == 0 {
		return nil
	}
	userCtx := WithUsageUserID(ctx, userID)
	vecs, maskedChunks, pc, err := s.embedTextsWithPrivacy(userCtx, &userID, active.BaseURL, cfg.EmbeddingAPIKey, cfg.EmbeddingUserAgent, active.ModelName, chunks)
	if err != nil {
		return err
	}
	for idx, vec := range vecs {
		if len(vec) != active.Dimensions {
			continue
		}
		storedText := chunks[idx]
		if pc.ArchiveAsSurrogate() && idx < len(maskedChunks) {
			storedText = maskedChunks[idx]
		}
		_, _ = s.db.Exec(ctx, `
			INSERT INTO message_embeddings (user_id, account_id, message_id, model_id, chunk_index, chunk_text, embedding)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (message_id, chunk_index, model_id) DO UPDATE
				SET chunk_text = EXCLUDED.chunk_text, embedding = EXCLUDED.embedding
		`, userID, accountID, messageID, active.ID, idx, storedText, pgvector.NewVector(vec))
	}
	return nil
}
