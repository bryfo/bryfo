package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/ai/catalog"
	"bryfo/internal/billing"
	"bryfo/internal/ops"
	"bryfo/internal/settings"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

type resolvedAIRoute struct {
	Mode            string // "site" | "byok"
	Provider        string // "" (openai-compat) | "jev" (TypeSafe System One)
	BaseURL         string
	APIKey          string
	Model           string
	FallbackBaseURL string
	FallbackAPIKey  string
	FallbackModel   string
	UserAgent       string
	ForcePublicOnly bool
	Billed          bool
	RequestID       string
	Release         func()
	ExpandHold      func(ctx context.Context, minCredits int64) error
}

func (r *resolvedAIRoute) release() {
	if r != nil && r.Release != nil {
		r.Release()
		r.Release = nil
		r.ExpandHold = nil
	}
}

func (s *Service) SetBillingService(b *billing.Service) {
	s.billing = b
}

func (s *Service) SetOpsService(o *ops.Service) {
	s.opsSvc = o
}

// BillingSSEErrorCode 将领域计费/流控错误映射为稳定的前端机器可读错误码（如 INSUFFICIENT_CREDITS）。
func BillingSSEErrorCode(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, billing.ErrInsufficientCredits):
		return "INSUFFICIENT_CREDITS"
	case errors.Is(err, billing.ErrModelNotAllowed):
		return "MODEL_NOT_ALLOWED"
	case errors.Is(err, billing.ErrPlanUpgradeRequired):
		return "PLAN_UPGRADE_REQUIRED"
	case errors.Is(err, billing.ErrGracePeriodReadOnly):
		return "GRACE_PERIOD_READ_ONLY"
	case errors.Is(err, billing.ErrBYOKNotAllowed):
		return "BYOK_NOT_ALLOWED"
	case errors.Is(err, billing.ErrConcurrencyLimited):
		return "RATE_LIMITED"
	case errors.Is(err, ErrAIDisabled):
		return "AI_DISABLED"
	case errors.Is(err, ErrUserDisabled):
		return "ACCOUNT_DISABLED"
	default:
		return ""
	}
}

func classifyAIErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if code := BillingSSEErrorCode(err); code != "" {
		return code
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "CONTEXT_CANCELED"
	case errors.Is(err, context.DeadlineExceeded):
		return "UPSTREAM_TIMEOUT"
	case strings.Contains(err.Error(), "429") ||
		strings.Contains(strings.ToLower(err.Error()), "rate limit") ||
		strings.Contains(strings.ToLower(err.Error()), "quota exceeded") ||
		strings.Contains(strings.ToLower(err.Error()), "circuit-breaker") ||
		strings.Contains(err.Error(), "配额上限") ||
		strings.Contains(err.Error(), "熔断上限"):
		return "RATE_LIMITED"
	default:
		return "UPSTREAM_ERROR"
	}
}

func (s *Service) newOpenAIClientWithPolicy(baseURL, apiKey, userAgent string, allowPrivate bool) openai.Client {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	backoff := s.retryBaseBackoff
	if backoff <= 0 {
		backoff = defaultRetryBackoff
	}
	httpCli := newHTTPClientWithPolicy(ua, 120*time.Second, allowPrivate, defaultMaxRetries, backoff)
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithHeader("User-Agent", ua),
		option.WithMaxRetries(0),
		option.WithHTTPClient(httpCli),
	}
	if strings.TrimSpace(baseURL) != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(strings.TrimSpace(baseURL), "/")+"/"))
	}
	return openai.NewClient(opts...)
}

func (s *Service) clientForRoute(route *resolvedAIRoute) openai.Client {
	if route.ForcePublicOnly {
		return s.newOpenAIClientWithPolicy(route.BaseURL, route.APIKey, route.UserAgent, false)
	}
	return s.newOpenAIClient(route.BaseURL, route.APIKey, route.UserAgent)
}

// resolveAIRoute 按「用户个人 BYOK -> 站点托管 AI」双轨决策路由、强制校验站点模型白名单与套餐等级并申请原子并发槽位。
func (s *Service) resolveAIRoute(ctx context.Context, userID uuid.UUID, feature string) (*resolvedAIRoute, error) {
	if err := s.checkAIGuards(ctx, userID); err != nil {
		return nil, err
	}
	var userCfg *billing.UserAIConfig
	if s.billing != nil && userID != uuid.Nil {
		uc, err := s.billing.GetUserAIConfig(ctx, userID, true)
		if err != nil && s.logger != nil {
			s.logger.Warn("ai.resolveAIRoute: load user_ai_configs failed", "user_id", userID, "err", err)
		}
		userCfg = uc
	} else if s.db != nil && userID != uuid.Nil {
		uc, err := s.GetPersonalAIConfig(ctx, userID, true)
		if err != nil && s.logger != nil {
			s.logger.Warn("ai.resolveAIRoute: load personal user_ai_configs failed", "user_id", userID, "err", err)
		}
		userCfg = uc
	}

	// 模式 B：用户 BYOK（0 扣点；cloud/self_hosted 强制公网 netguard，仅 local 模式且允许私网时放行本机 Ollama/vLLM）
	if userCfg != nil && userCfg.Mode == "byok" {
		if !userCfg.AllowBYOK {
			return nil, billing.ErrBYOKNotAllowed
		}
		if strings.TrimSpace(userCfg.BYOKBaseURL) == "" || strings.TrimSpace(userCfg.BYOKAPIKeyPlain) == "" {
			if isZH(ctx) {
				return nil, fmt.Errorf("请先在「设置 → 我的 AI」补全自定义 Base URL 与 API Key")
			}
			return nil, fmt.Errorf("please configure your custom Base URL and API Key in Settings -> My AI")
		}
		allowPrivateBYOK := s.allowPrivateBYOK()
		if err := validateBYOKURLContext(ctx, userCfg.BYOKBaseURL, allowPrivateBYOK); err != nil {
			return nil, err
		}
		model := strings.TrimSpace(userCfg.BYOKChatModel)
		if feature == "classify" && strings.TrimSpace(userCfg.BYOKClassifyModel) != "" {
			model = strings.TrimSpace(userCfg.BYOKClassifyModel)
		}
		if model == "" {
			if isZH(ctx) {
				return nil, fmt.Errorf("请先在「设置 → 我的 AI」配置模型名称")
			}
			return nil, fmt.Errorf("please configure a model name in Settings -> My AI")
		}
		var slotRelease func()
		if s.billing != nil && userID != uuid.Nil {
			rel, serr := s.billing.AcquireAISlot(ctx, userID)
			if serr != nil {
				return nil, serr
			}
			slotRelease = rel
		}
		provider := ""
		if feature == "classify" && isTypeSafeJevEndpoint(userCfg.BYOKBaseURL) {
			provider = "jev"
		}
		return &resolvedAIRoute{
			Mode:            "byok",
			Provider:        provider,
			BaseURL:         userCfg.BYOKBaseURL,
			APIKey:          userCfg.BYOKAPIKeyPlain,
			Model:           model,
			UserAgent:       userCfg.BYOKUserAgent,
			ForcePublicOnly: !allowPrivateBYOK,
			Billed:          false,
			RequestID:       uuid.NewString(),
			Release:         slotRelease,
		}, nil
	}

	// 模式 A：站点托管 AI（按站点模型目录准入与套餐点数计费）
	if s.settings == nil {
		return nil, fmt.Errorf("AI settings unavailable")
	}
	cfg, err := s.settings.GetAIConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("ai.resolveAIRoute: load site config: %w", err)
	}
	useSiteJev := feature == "classify" && cfg.JevEnabled && cfg.HasJevAPIKey && strings.TrimSpace(cfg.JevAPIKey) != ""
	if cfg.APIKey == "" && !useSiteJev {
		if feature == "classify" {
			return nil, nil
		}
		if isZH(ctx) {
			return nil, fmt.Errorf("请先在管理后台配置站点 AI API Key，或在个人设置中开启 BYOK")
		}
		return nil, fmt.Errorf("please configure a site AI API key in Admin Console, or enable BYOK in Settings -> My AI")
	}

	provider := ""
	baseURL := cfg.BaseURL
	apiKey := cfg.APIKey
	fallbackBaseURL, fallbackAPIKey, fallbackModel := "", "", ""
	model := strings.TrimSpace(cfg.ChatModel)
	if feature == "classify" {
		genClassifyModel := strings.TrimSpace(cfg.ClassifyModel)
		if genClassifyModel == "" {
			genClassifyModel = model
		}
		if useSiteJev {
			provider = "jev"
			baseURL = cfg.JevBaseURL
			apiKey = cfg.JevAPIKey
			model = strings.TrimSpace(cfg.JevModel)
			if model == "" {
				model = "jev-latest"
			}
			if strings.TrimSpace(cfg.APIKey) != "" && genClassifyModel != "" {
				fallbackBaseURL = cfg.BaseURL
				fallbackAPIKey = cfg.APIKey
				fallbackModel = genClassifyModel
			}
		} else {
			model = genClassifyModel
		}
	} else if userCfg != nil && strings.TrimSpace(userCfg.SiteChatModel) != "" {
		userSelectedModel := strings.TrimSpace(userCfg.SiteChatModel)
		if s.billing != nil && s.billing.IsEnabled() && userID != uuid.Nil {
			if _, verr := s.billing.ValidateUserSiteModel(ctx, userID, feature, userSelectedModel); verr != nil {
				return nil, verr
			}
		}
		model = userSelectedModel
	}
	if model == "" {
		return nil, fmt.Errorf("AI model not configured")
	}

	var release func()
	var expandHold func(ctx context.Context, minCredits int64) error
	billed := false
	if s.billing != nil && userID != uuid.Nil {
		if s.billing.IsEnabled() && s.db != nil {
			rel, expFn, err := s.billing.CheckAndReserveAIWithHold(ctx, userID, feature, model)
			if err != nil {
				return nil, err
			}
			release = rel
			expandHold = expFn
			billed = true
		} else {
			slotRel, err := s.billing.AcquireAISlot(ctx, userID)
			if err != nil {
				return nil, err
			}
			release = slotRel
		}
	}

	return &resolvedAIRoute{
		Mode:            "site",
		Provider:        provider,
		BaseURL:         baseURL,
		APIKey:          apiKey,
		Model:           model,
		FallbackBaseURL: fallbackBaseURL,
		FallbackAPIKey:  fallbackAPIKey,
		FallbackModel:   fallbackModel,
		UserAgent:       cfg.UserAgent,
		ForcePublicOnly: false,
		Billed:          billed,
		RequestID:       uuid.NewString(),
		Release:         release,
		ExpandHold:      expandHold,
	}, nil
}

// estimateFallbackTokens 当上游流式或中转站未返回 usage 时，按 UTF-8 rune 保守估算 token 防 0 扣费套利。
func estimateFallbackTokens(inputText, outputText string) (int64, int64) {
	inRunes := int64(utf8.RuneCountInString(inputText))
	outRunes := int64(utf8.RuneCountInString(outputText))
	inTok := (inRunes + 1) / 2
	outTok := (outRunes + 1) / 2
	if inTok < 1 {
		inTok = 1
	}
	if outTok < 1 {
		outTok = 1
	}
	return inTok, outTok
}

func (s *Service) settleRouteUsage(
	ctx context.Context,
	route *resolvedAIRoute,
	userID uuid.UUID,
	feature string,
	promptTokens, completionTokens int64,
	fallbackInput, fallbackOutput string,
) int64 {
	if route == nil {
		return 0
	}
	if promptTokens == 0 && completionTokens == 0 {
		promptTokens, completionTokens = estimateFallbackTokens(fallbackInput, fallbackOutput)
	}
	if route.Mode == "byok" {
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest("byok", feature, "ok")
		}
		return 0
	}
	if route.Billed && s.billing != nil && userID != uuid.Nil {
		// 统一使用 WithoutCancel + 10s 超时执行真实扣点，防止客户端断连取消 r.Context() 导致逃单；
		// 扣点落库后立即释放 Redis 虚拟冻结额度与并发槽位，消除收尾窗口内并发新请求被误报 402。
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		charged, err := s.billing.SettleAIUsage(settleCtx, userID, route.RequestID, feature, route.Model, promptTokens, completionTokens)
		route.release()
		if err != nil && s.logger != nil {
			s.logger.Warn("ai.settleRouteUsage: settle failed", "user_id", userID, "feature", feature, "err", err)
		}
		return charged
	}
	route.release()
	if s.opsSvc != nil {
		s.opsSvc.RecordAIRequest("site", feature, "ok")
	}
	return 0
}

// ProbeBYOKModels 结合用户已保存的 BYOK 配置安全探测 /models：
// 当传入 base_url 与已保存的 byok_base_url 不同源且 api_key 留空时，拒绝注入已存旧密钥防跨站泄密。
func (s *Service) ProbeBYOKModels(ctx context.Context, userID uuid.UUID, baseURL, apiKey, userAgent string) (*ProbeModelsResult, error) {
	if s.billing != nil && userID != uuid.Nil {
		resolvedBase, resolvedKey, resolvedUA, err := s.billing.ResolveBYOKProbeCredentials(ctx, userID, baseURL, apiKey, userAgent)
		if err != nil {
			return nil, err
		}
		return s.probeUserBYOKModelsWithPolicy(ctx, resolvedBase, resolvedKey, resolvedUA, false)
	}
	allowPrivate := s.allowPrivateBYOK()
	if s.db != nil && userID != uuid.Nil {
		resolvedBase, resolvedKey, resolvedUA, err := s.ResolvePersonalBYOKProbeCredentials(ctx, userID, baseURL, apiKey)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(userAgent) != "" {
			resolvedUA = strings.TrimSpace(userAgent)
		}
		return s.probeUserBYOKModelsWithPolicy(ctx, resolvedBase, resolvedKey, resolvedUA, allowPrivate)
	}
	return s.probeUserBYOKModelsWithPolicy(ctx, baseURL, apiKey, userAgent, allowPrivate)
}

// ProbeUserBYOKModels 为普通用户个人 BYOK 配置探测 /models，始终强制公网直连（allowPrivate = false）防 SSRF。
func (s *Service) ProbeUserBYOKModels(ctx context.Context, baseURL, apiKey, userAgent string) (*ProbeModelsResult, error) {
	return s.probeUserBYOKModelsWithPolicy(ctx, baseURL, apiKey, userAgent, false)
}

func (s *Service) probeUserBYOKModelsWithPolicy(ctx context.Context, baseURL, apiKey, userAgent string, allowPrivate bool) (*ProbeModelsResult, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if err := validateBYOKURLContext(ctx, baseURL, allowPrivate); err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("API Key is required to probe models")
	}

	endpoint := baseURL + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	req.Header.Set("Accept", "application/json")

	// cloud/self_hosted 强制 allowPrivate = false；仅 local 模式且 allowPrivateEndpoints = true 时允许本机 Ollama/vLLM
	httpCli := newHTTPClientWithPolicy(userAgent, 15*time.Second, allowPrivate, 1, 200*time.Millisecond)
	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("probe BYOK models failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}

	rawModels, err := parseModelsListResponse(body)
	if err != nil {
		return nil, fmt.Errorf("invalid /models response JSON: %w", err)
	}

	items := make([]ProbedModel, 0, len(rawModels))
	matchedCount := 0
	for _, row := range rawModels {
		match := catalog.Lookup(baseURL, row.ID)
		if match.Matched {
			matchedCount++
		}
		items = append(items, ProbedModel{
			ID:          row.ID,
			OwnedBy:     row.OwnedBy,
			Recommended: !isLikelyNonChatModel(row.ID),
			PiMatch:     match,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return &ProbeModelsResult{
		Kind:             "chat",
		BaseURL:          baseURL,
		DetectedProvider: catalog.IdentifyProvider(baseURL),
		Catalog:          catalog.Info(),
		Total:            len(items),
		MatchedPiCount:   matchedCount,
		Models:           items,
	}, nil
}

// responseLanguageDirective 根据请求上下文的 Accept-Language 返回默认回复语言约束。
func responseLanguageDirective(ctx context.Context) string {
	if isZH(ctx) {
		return "默认使用自然简洁的简体中文回复，除非用户明确指定其他语言。"
	}
	return "Respond in clear, concise English unless the user explicitly asks for another language."
}

// routeToAIConfig 将解析后的路由投影为 settings.AIConfig 供现有执行循环使用。
func routeToAIConfig(route *resolvedAIRoute) *settings.AIConfig {
	return &settings.AIConfig{
		BaseURL:       route.BaseURL,
		APIKey:        route.APIKey,
		ChatModel:     route.Model,
		ClassifyModel: route.Model,
		UserAgent:     route.UserAgent,
	}
}
