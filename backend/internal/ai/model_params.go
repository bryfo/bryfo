package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/ai/catalog"
	"bryfo/internal/billing"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"
)

const (
	DefaultUserAgent    = "Bryfo/1.0"
	defaultMaxRetries   = 3
	defaultRetryBackoff = 500 * time.Millisecond
	maxRetryAfterDelay  = 60 * time.Second
)

var cloudMetadataIPs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"), // AWS / GCP / Azure / DigitalOcean IMDS
	netip.MustParseAddr("169.254.170.2"),   // AWS ECS Task Metadata
	netip.MustParseAddr("169.254.169.253"), // AWS DNS / Time
	netip.MustParseAddr("100.100.100.200"), // Alibaba Cloud Metadata
	netip.MustParseAddr("fd00:ec2::254"),   // AWS IMDSv2 IPv6
}

// validateAIEndpointIP 校验 AI 外呼目标 IP 的 SSRF 边界：
// 1) 始终强制拦截云元数据地址（即使 allowPrivate == true 兼容本机 Ollama/vLLM 时也不放行元数据）；
// 2) 当 allowPrivate == false 时，统一委托 netguard.IsBlockedIP 拦截所有私网/回环/CGNAT/NAT64 (64:ff9b::/96) 地址。
func validateAIEndpointIP(ip netip.Addr, allowPrivate bool) error {
	if !ip.IsValid() {
		return fmt.Errorf("blocked invalid AI endpoint IP")
	}
	if netguard.IsCloudMetadataAddr(ip) {
		return fmt.Errorf("blocked cloud metadata endpoint IP %s", ip.String())
	}
	unmapped := ip.Unmap()
	if allowPrivate {
		return nil
	}
	if netguard.IsBlockedIP(net.IP(unmapped.AsSlice())) {
		return fmt.Errorf("blocked private/internal AI endpoint IP %s (set AI_ALLOW_PRIVATE_ENDPOINTS=true to allow)", unmapped.String())
	}
	return nil
}

func validateAIEndpointHost(host string, allowPrivate bool) error {
	h := strings.TrimSuffix(strings.TrimSpace(strings.ToLower(strings.Trim(host, "[]"))), ".")
	if h == "" {
		return fmt.Errorf("empty AI endpoint host")
	}
	switch h {
	case "metadata.google.internal", "metadata.goog", "metadata.azure.internal", "instance-data":
		return fmt.Errorf("blocked cloud metadata host %q", h)
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return validateAIEndpointIP(ip, allowPrivate)
	}
	if !allowPrivate && (h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal")) {
		return fmt.Errorf("blocked private AI endpoint host %q (set AI_ALLOW_PRIVATE_ENDPOINTS=true to allow)", h)
	}
	return nil
}

func validateAIEndpointURL(ctx context.Context, rawURL string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		if isZH(ctx) {
			return nil, fmt.Errorf("API Base URL 格式无效（需要以 http:// 或 https:// 开头）")
		}
		return nil, fmt.Errorf("invalid API Base URL format (must start with http:// or https://)")
	}
	if u.User != nil {
		if isZH(ctx) {
			return nil, fmt.Errorf("API Base URL 不允许包含认证信息")
		}
		return nil, fmt.Errorf("API Base URL must not contain userinfo credentials")
	}
	if err := validateAIEndpointHost(u.Hostname(), allowPrivate); err != nil {
		return nil, err
	}
	if _, err := netguard.ValidateEndpointURL(ctx, rawURL, false, allowPrivate); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, netguard.ErrInvalidTarget) {
			return nil, err
		}
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) {
			return nil, err
		}
	}
	return u, nil
}

// retryRoundTripper 对上游 429 Too Many Requests / 503 Service Unavailable 实施尊重 Retry-After 头的指数退避重试（最多 maxRetries 次）。
type retryRoundTripper struct {
	base        http.RoundTripper
	maxRetries  int
	baseBackoff time.Duration
	maxDelay    time.Duration
}

func parseRetryAfterHeader(val string, now time.Time) (time.Duration, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(val); err == nil {
		if secs < 0 {
			return 0, true
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(val); err == nil {
		d := t.Sub(now)
		if d < 0 {
			return 0, true
		}
		return d, true
	}
	return 0, false
}

func (rt *retryRoundTripper) computeDelay(attempt int, resp *http.Response) time.Duration {
	maxDelay := rt.maxDelay
	if maxDelay <= 0 {
		maxDelay = maxRetryAfterDelay
	}
	if resp != nil {
		if d, ok := parseRetryAfterHeader(resp.Header.Get("Retry-After"), time.Now()); ok {
			if d > maxDelay {
				d = maxDelay
			}
			return d
		}
	}
	base := rt.baseBackoff
	if base <= 0 {
		base = defaultRetryBackoff
	}
	delay := base << attempt
	if delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

func (rt *retryRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	maxRetries := rt.maxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	// 若请求含 body 但未设置 GetBody，先缓冲至内存以支持 429/503 安全重放
	var bufferedBody []byte
	hasBufferedBody := false
	if req.Body != nil && req.GetBody == nil && maxRetries > 0 {
		data, err := io.ReadAll(io.LimitReader(req.Body, 16<<20))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		bufferedBody = data
		hasBufferedBody = true
	}

	for attempt := 0; ; attempt++ {
		attemptReq := req.Clone(req.Context())
		if hasBufferedBody {
			attemptReq.Body = io.NopCloser(bytes.NewReader(bufferedBody))
			attemptReq.ContentLength = int64(len(bufferedBody))
		} else if attempt > 0 && req.GetBody != nil {
			bodyRC, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			attemptReq.Body = bodyRC
		}

		resp, err := base.RoundTrip(attemptReq)
		if err != nil {
			return nil, err
		}
		if (resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable) || attempt >= maxRetries {
			return resp, nil
		}

		delay := rt.computeDelay(attempt, resp)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()

		timer := time.NewTimer(delay)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		case <-timer.C:
		}
	}
}

// uaRoundTripper 强制在每条出站 HTTP 请求上设置最终 User-Agent（防止 SDK 或 net/http 覆盖）。
type uaRoundTripper struct {
	base      http.RoundTripper
	userAgent string
}

func (rt *uaRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	ua := strings.TrimSpace(rt.userAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	clone.Header.Set("User-Agent", ua)
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func newHTTPClient(userAgent string, timeout time.Duration) *http.Client {
	return newHTTPClientWithPolicy(userAgent, timeout, true, defaultMaxRetries, defaultRetryBackoff)
}

func newHTTPClientWithPolicy(userAgent string, timeout time.Duration, allowPrivate bool, maxRetries int, baseBackoff time.Duration) *http.Client {
	// 统一基于 netguard.NewSafeHTTPClient 构建防 DNS Rebinding / 防 NAT64 的安全传输层
	safeCli := netguard.NewSafeHTTPClient(timeout, allowPrivate, 5)
	baseTr, ok := safeCli.Transport.(*http.Transport)
	if !ok {
		baseTr = http.DefaultTransport.(*http.Transport).Clone()
	} else {
		baseTr = baseTr.Clone()
		// 流式长对话需要允许持续读取 SSE chunk，不以短 ResponseHeaderTimeout 误断慢速推理首包，由客户端整体 Timeout 控制
		baseTr.ResponseHeaderTimeout = timeout
	}

	safeDial := netguard.NewSafeDialContext(15*time.Second, allowPrivate)
	baseTr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid AI endpoint address %q: %w", addr, err)
		}
		// 即使 allowPrivate == true 仍强制拦截云元数据地址（169.254.169.254 / 100.100.100.200 / fd00:ec2::254）
		if err := validateAIEndpointHost(host, allowPrivate); err != nil {
			return nil, err
		}
		if allowPrivate {
			ips, lerr := netguard.LookupPublicIPs(ctx, host, true)
			if lerr != nil {
				return nil, lerr
			}
			for _, ip := range ips {
				if addrIP, ok := netip.AddrFromSlice(ip); ok {
					if err := validateAIEndpointIP(addrIP, true); err != nil {
						return nil, err
					}
				}
			}
			_ = portStr
		}
		return safeDial(ctx, network, addr)
	}

	retrying := &retryRoundTripper{
		base:        baseTr,
		maxRetries:  maxRetries,
		baseBackoff: baseBackoff,
		maxDelay:    maxRetryAfterDelay,
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &uaRoundTripper{
			base:      retrying,
			userAgent: userAgent,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if err := validateAIEndpointHost(req.URL.Hostname(), allowPrivate); err != nil {
				return err
			}
			if _, err := netguard.ValidateEndpointURL(req.Context(), req.URL.String(), false, allowPrivate); err != nil {
				return err
			}
			// 跨源重定向自动剥离鉴权头，防止上游 302 把 API Key 泄露给第三方站点
			if len(via) > 0 && !billing.SameEndpointOrigin(via[0].URL.String(), req.URL.String()) {
				req.Header.Del("Authorization")
				req.Header.Del("X-API-Key")
				req.Header.Del("Cookie")
			}
			return nil
		},
	}
}

// isApprovedEmbeddingSidecarURL delegates to settings.IsApprovedEmbeddingSidecarURL
// so save-time validation and runtime probing/embedding share one single source of truth.
func isApprovedEmbeddingSidecarURL(rawURL string) bool {
	return settings.IsApprovedEmbeddingSidecarURL(rawURL)
}

func (s *Service) newServiceHTTPClient(userAgent string, timeout time.Duration) *http.Client {
	backoff := s.retryBaseBackoff
	if backoff <= 0 {
		backoff = defaultRetryBackoff
	}
	return newHTTPClientWithPolicy(userAgent, timeout, s.allowPrivateEndpoints, defaultMaxRetries, backoff)
}

func (s *Service) newEmbeddingHTTPClient(baseURL, userAgent string, timeout time.Duration) *http.Client {
	backoff := s.retryBaseBackoff
	if backoff <= 0 {
		backoff = defaultRetryBackoff
	}
	allowPrivate := s.allowPrivateEndpoints || isApprovedEmbeddingSidecarURL(baseURL)
	return newHTTPClientWithPolicy(userAgent, timeout, allowPrivate, defaultMaxRetries, backoff)
}

func (s *Service) newOpenAIClient(baseURL, apiKey, userAgent string) openai.Client {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithHeader("User-Agent", ua),
		option.WithMaxRetries(0), // 重试由 retryRoundTripper 统一控制（429/503 + Retry-After）
		option.WithHTTPClient(s.newServiceHTTPClient(ua, 120*time.Second)),
	}
	if strings.TrimSpace(baseURL) != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(strings.TrimSpace(baseURL), "/")+"/"))
	}
	return openai.NewClient(opts...)
}

func (s *Service) newEmbeddingOpenAIClient(baseURL, apiKey, userAgent string) openai.Client {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithHeader("User-Agent", ua),
		option.WithMaxRetries(0),
		option.WithHTTPClient(s.newEmbeddingHTTPClient(baseURL, ua, 120*time.Second)),
	}
	if strings.TrimSpace(baseURL) != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(strings.TrimSpace(baseURL), "/")+"/"))
	}
	return openai.NewClient(opts...)
}

// applyModelParams 基于 Pi 模型目录元数据自动设置请求参数（max_tokens vs max_completion_tokens、
// 推理模型分类时的思考档位抑制与 token 预算、store 兼容性等）。
func applyModelParams(params *openai.ChatCompletionNewParams, meta *catalog.ModelMeta, purpose string) []option.RequestOption {
	var opts []option.RequestOption

	useLegacyMaxTokens := false
	if meta != nil && meta.Compat != nil && meta.Compat.MaxTokensField == "max_tokens" {
		useLegacyMaxTokens = true
	}

	setMaxTokens := func(n int64) {
		if n <= 0 {
			return
		}
		if meta != nil && meta.MaxTokens > 0 && int64(meta.MaxTokens) < n {
			n = int64(meta.MaxTokens)
		}
		if useLegacyMaxTokens {
			params.MaxTokens = openai.Int(n)
		} else {
			params.MaxCompletionTokens = openai.Int(n)
		}
	}

	if meta != nil && meta.Compat != nil && meta.Compat.SupportsStore != nil && !*meta.Compat.SupportsStore {
		// 显式不支持 store 的接口不发送 store 字段
		params.Store = param.Opt[bool]{}
	}

	switch purpose {
	case "classify":
		if meta != nil && meta.Reasoning {
			// 推理模型用于单字分类时，按 Pi 整理的 thinkingFormat 自动尽量压低或关闭思考，同时给足输出预算避免空回复
			thinkingFormat := ""
			if meta.Compat != nil {
				thinkingFormat = meta.Compat.ThinkingFormat
			}
			switch thinkingFormat {
			case "deepseek", "zai":
				opts = append(opts, option.WithJSONSet("thinking", map[string]any{"type": "disabled"}))
			case "qwen":
				opts = append(opts, option.WithJSONSet("enable_thinking", false))
			case "qwen-chat-template":
				opts = append(opts, option.WithJSONSet("chat_template_kwargs", map[string]any{"enable_thinking": false}))
			case "openrouter":
				opts = append(opts, option.WithJSONSet("reasoning", map[string]any{"effort": lowestThinkingEffort(meta)}))
			default:
				if effort := lowestThinkingEffort(meta); effort != "" {
					params.ReasoningEffort = shared.ReasoningEffort(effort)
				}
			}
			setMaxTokens(512)
		} else {
			setMaxTokens(32)
		}
	case "summarize":
		setMaxTokens(2048)
	case "compose":
		setMaxTokens(2048)
	case "digest":
		if meta != nil && meta.Reasoning {
			thinkingFormat := ""
			if meta.Compat != nil {
				thinkingFormat = meta.Compat.ThinkingFormat
			}
			switch thinkingFormat {
			case "deepseek", "zai":
				opts = append(opts, option.WithJSONSet("thinking", map[string]any{"type": "disabled"}))
			case "qwen":
				opts = append(opts, option.WithJSONSet("enable_thinking", false))
			case "qwen-chat-template":
				opts = append(opts, option.WithJSONSet("chat_template_kwargs", map[string]any{"enable_thinking": false}))
			case "openrouter":
				opts = append(opts, option.WithJSONSet("reasoning", map[string]any{"effort": lowestThinkingEffort(meta)}))
			default:
				if effort := lowestThinkingEffort(meta); effort != "" {
					params.ReasoningEffort = shared.ReasoningEffort(effort)
				}
			}
		}
		setMaxTokens(4096)
	case "chat":
		// 对话按模型上限给合理上限（避免某些模型默认截断太短或超过自身 maxTokens）
		if meta != nil && meta.MaxTokens > 0 {
			limit := int64(meta.MaxTokens)
			if limit > 8192 {
				limit = 8192
			}
			setMaxTokens(limit)
		}
	}

	return opts
}

func lowestThinkingEffort(meta *catalog.ModelMeta) string {
	if meta == nil {
		return ""
	}
	if len(meta.ThinkingLevelMap) > 0 {
		for _, key := range []string{"off", "minimal", "low"} {
			if v, exists := meta.ThinkingLevelMap[key]; exists && v != nil && strings.TrimSpace(*v) != "" {
				return strings.TrimSpace(*v)
			}
		}
		return ""
	}
	if meta.Compat != nil && meta.Compat.SupportsReasoningEffort != nil && !*meta.Compat.SupportsReasoningEffort {
		return ""
	}
	return "low"
}

// historyMessageLimit 根据 Pi 目录中的 contextWindow 动态决定对话带入的历史消息条数与单封邮件截断长度。
func historyMessageLimit(meta *catalog.ModelMeta) (historyTurns int, mailBodyRunes int) {
	if meta == nil || meta.ContextWindow <= 0 {
		return 12, 2000
	}
	switch {
	case meta.ContextWindow >= 200000:
		return 24, 6000
	case meta.ContextWindow >= 64000:
		return 16, 4000
	case meta.ContextWindow <= 16384:
		return 6, 1200
	default:
		return 12, 2000
	}
}

func requiresReasoningContentReplay(meta *catalog.ModelMeta) bool {
	return meta != nil &&
		meta.Compat != nil &&
		meta.Compat.RequiresReasoningContentOnAssistantMessages != nil &&
		*meta.Compat.RequiresReasoningContentOnAssistantMessages
}

// extractDeltaReasoning 从流式 chunk delta 的扩展字段提取 reasoning_content / reasoning（兼容 DeepSeek / Kimi / Qwen / OpenRouter）。
func extractDeltaReasoning(delta openai.ChatCompletionChunkChoiceDelta) string {
	for _, field := range []string{"reasoning_content", "reasoning", "reasoning_text"} {
		f, ok := delta.JSON.ExtraFields[field]
		if !ok || !f.Valid() {
			continue
		}
		var s string
		if err := json.Unmarshal([]byte(f.Raw()), &s); err == nil && s != "" {
			return s
		}
	}
	return ""
}

// buildAssistantToolCallReplayMessage 在多轮 Tool Calling 回放 assistant 消息时，
// 若模型返回了 reasoning_content 或 Pi compat 要求必带 reasoning_content，则原样注入该字段避免上游报 400。
func buildAssistantToolCallReplayMessage(
	msg openai.ChatCompletionMessage,
	reasoningContent string,
	requireField bool,
) openai.ChatCompletionMessageParamUnion {
	base := msg.ToParam()
	if reasoningContent == "" && !requireField {
		return base
	}
	raw, err := json.Marshal(base)
	if err != nil {
		return base
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return base
	}
	m["reasoning_content"] = reasoningContent
	return param.Override[openai.ChatCompletionMessageParamUnion](m)
}

type ProbeModelsRequest struct {
	Kind      string `json:"kind"` // chat | embedding
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	UserAgent string `json:"user_agent"`
}

type ProbedModel struct {
	ID          string              `json:"id"`
	OwnedBy     string              `json:"owned_by,omitempty"`
	Recommended bool                `json:"recommended,omitempty"`
	PiMatch     catalog.MatchResult `json:"pi_match"`
}

type ProbeModelsResult struct {
	Kind             string              `json:"kind"`
	BaseURL          string              `json:"base_url"`
	DetectedProvider string              `json:"detected_provider,omitempty"`
	Catalog          catalog.CatalogInfo `json:"catalog"`
	Total            int                 `json:"total"`
	MatchedPiCount   int                 `json:"matched_pi_count"`
	Models           []ProbedModel       `json:"models"`
}

func isLikelyEmbeddingModel(id string) bool {
	s := strings.ToLower(id)
	for _, kw := range []string{
		"embed", "bge-", "bge_", "bge/", "e5-", "gte-", "jina-embeddings",
		"nomic-embed", "mxbai-embed", "snowflake-arctic-embed", "text-embedding",
		"multilingual-e5", "bce-embedding", "rerank",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func isLikelyNonChatModel(id string) bool {
	if isLikelyEmbeddingModel(id) {
		return true
	}
	s := strings.ToLower(id)
	for _, kw := range []string{"whisper", "tts-", "dall-e", "gpt-image", "moderation", "omni-moderation", "sora"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// ProbeModels 实时请求上游 GET <base_url>/models 探测可用模型列表：
// 若传入的 baseURL 与已存配置的 scheme://host:port 不同且未显式传入新 apiKey，拒绝注入已存系统密钥防跨站泄密！
func (s *Service) ProbeModels(ctx context.Context, req ProbeModelsRequest) (*ProbeModelsResult, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "embedding" {
		kind = "chat"
	}

	cfg, err := s.settings.GetAIConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("ai.ProbeModels: load config: %w", err)
	}

	reqBaseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	reqAPIKey := strings.TrimSpace(req.APIKey)
	ua := strings.TrimSpace(req.UserAgent)

	var savedBaseURL, savedAPIKey, savedUA string
	if kind == "embedding" {
		savedBaseURL = strings.TrimRight(strings.TrimSpace(cfg.EmbeddingBaseURL), "/")
		savedAPIKey = strings.TrimSpace(cfg.EmbeddingAPIKey)
		savedUA = strings.TrimSpace(cfg.EmbeddingUserAgent)
	} else {
		savedBaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		savedAPIKey = strings.TrimSpace(cfg.APIKey)
		savedUA = strings.TrimSpace(cfg.UserAgent)
	}

	baseURL := reqBaseURL
	if baseURL == "" {
		baseURL = savedBaseURL
	}
	if ua == "" {
		ua = savedUA
	}

	if baseURL == "" {
		if isZH(ctx) {
			return nil, fmt.Errorf("请先填写 API Base URL")
		}
		return nil, fmt.Errorf("please enter an API Base URL first")
	}
	allowPrivate := s.allowPrivateEndpoints || (kind == "embedding" && isApprovedEmbeddingSidecarURL(baseURL))
	if _, err := validateAIEndpointURL(ctx, baseURL, allowPrivate); err != nil {
		if isZH(ctx) {
			return nil, fmt.Errorf("API Base URL 被安全策略拦截: %w", err)
		}
		return nil, fmt.Errorf("API Base URL blocked by security policy: %w", err)
	}

	apiKey := reqAPIKey
	if apiKey == "" {
		if reqBaseURL != "" && savedAPIKey != "" && (savedBaseURL == "" || !billing.SameEndpointOrigin(reqBaseURL, savedBaseURL)) {
			if isZH(ctx) {
				return nil, fmt.Errorf("%w: API Base URL 已变更，请显式输入新端点的 API Key 后再探测模型", billing.ErrAPIKeyReentryRequired)
			}
			return nil, fmt.Errorf("%w: API Base URL changed; please explicitly enter the API Key for the new endpoint before probing models", billing.ErrAPIKeyReentryRequired)
		}
		if reqBaseURL == "" || (savedBaseURL != "" && billing.SameEndpointOrigin(reqBaseURL, savedBaseURL)) {
			apiKey = savedAPIKey
		}
	}
	if apiKey == "" {
		if isZH(ctx) {
			return nil, fmt.Errorf("请先填写或保存对应的 API Key 后再探测模型")
		}
		return nil, fmt.Errorf("please enter or save the corresponding API Key before probing models")
	}

	endpoint := baseURL + "/models"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("ai.ProbeModels: build request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Accept", "application/json")

	var cli *http.Client
	if kind == "embedding" {
		cli = s.newEmbeddingHTTPClient(baseURL, ua, 20*time.Second)
	} else {
		cli = s.newServiceHTTPClient(ua, 20*time.Second)
	}
	resp, err := cli.Do(httpReq)
	if err != nil {
		if isZH(ctx) {
			return nil, fmt.Errorf("请求 %s 失败: %w", endpoint, err)
		}
		return nil, fmt.Errorf("request to %s failed: %w", endpoint, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if isZH(ctx) {
			return nil, fmt.Errorf("读取 %s 响应失败: %w", endpoint, err)
		}
		return nil, fmt.Errorf("failed to read response from %s: %w", endpoint, err)
	}
	var rawModels []rawModelEntry
	if resp.StatusCode == http.StatusNotFound && kind == "embedding" {
		// Hugging Face Text Embeddings Inference (TEI) serves /v1/embeddings but exposes
		// model metadata at GET /info instead of /v1/models.
		if teiModels, teiOK := probeTEIInfoModels(ctx, cli, baseURL, apiKey); teiOK {
			rawModels = teiModels
		}
	}
	if len(rawModels) == 0 {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			snippet := strings.TrimSpace(string(body))
			if len([]rune(snippet)) > 240 {
				snippet = string([]rune(snippet)[:240]) + "…"
			}
			if isZH(ctx) {
				return nil, fmt.Errorf("探测失败（HTTP %d）: %s", resp.StatusCode, snippet)
			}
			return nil, fmt.Errorf("probe failed (HTTP %d): %s", resp.StatusCode, snippet)
		}

		rawModels, err = parseModelsListResponse(body)
		if err != nil {
			if isZH(ctx) {
				return nil, fmt.Errorf("解析 %s 返回的模型列表失败: %w", endpoint, err)
			}
			return nil, fmt.Errorf("failed to parse model list from %s: %w", endpoint, err)
		}
	}

	probed := make([]ProbedModel, 0, len(rawModels))
	matchedCount := 0
	for _, rm := range rawModels {
		match := catalog.Lookup(baseURL, rm.ID)
		if match.Matched {
			matchedCount++
		}
		rec := false
		if kind == "embedding" {
			rec = isLikelyEmbeddingModel(rm.ID)
		} else {
			rec = !isLikelyNonChatModel(rm.ID) && match.Matched
		}
		probed = append(probed, ProbedModel{
			ID:          rm.ID,
			OwnedBy:     rm.OwnedBy,
			Recommended: rec,
			PiMatch:     match,
		})
	}

	sort.SliceStable(probed, func(i, j int) bool {
		a, b := probed[i], probed[j]
		if kind == "embedding" {
			ae, be := isLikelyEmbeddingModel(a.ID), isLikelyEmbeddingModel(b.ID)
			if ae != be {
				return ae
			}
			return strings.ToLower(a.ID) < strings.ToLower(b.ID)
		}
		// chat 模式：非对话类沉底 -> Pi 命中优先 -> 字母序
		an, bn := isLikelyNonChatModel(a.ID), isLikelyNonChatModel(b.ID)
		if an != bn {
			return !an
		}
		if a.PiMatch.Matched != b.PiMatch.Matched {
			return a.PiMatch.Matched
		}
		return strings.ToLower(a.ID) < strings.ToLower(b.ID)
	})

	return &ProbeModelsResult{
		Kind:             kind,
		BaseURL:          baseURL,
		DetectedProvider: catalog.IdentifyProvider(baseURL),
		Catalog:          catalog.Info(),
		Total:            len(probed),
		MatchedPiCount:   matchedCount,
		Models:           probed,
	}, nil
}

type rawModelEntry struct {
	ID      string
	OwnedBy string
}

func probeTEIInfoModels(ctx context.Context, cli *http.Client, baseURL, apiKey string) ([]rawModelEntry, bool) {
	infoBase := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1"), "/")
	if infoBase == "" {
		return nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, infoBase+"/info", nil)
	if err != nil {
		return nil, false
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, false
	}
	var info struct {
		ServedModelName string `json:"served_model_name"`
		ModelID         string `json:"model_id"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, false
	}
	id := strings.TrimSpace(info.ServedModelName)
	if id == "" {
		id = strings.TrimSpace(info.ModelID)
	}
	if id == "" {
		return nil, false
	}
	return []rawModelEntry{{ID: id, OwnedBy: "text-embeddings-inference"}}, true
}

func parseModelsListResponse(body []byte) ([]rawModelEntry, error) {
	var envelope struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
		Models []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			OwnedBy string `json:"owned_by"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	out := make([]rawModelEntry, 0, len(envelope.Data)+len(envelope.Models))
	for _, item := range envelope.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, rawModelEntry{ID: id, OwnedBy: strings.TrimSpace(item.OwnedBy)})
	}
	for _, item := range envelope.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimPrefix(strings.TrimSpace(item.Name), "models/")
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, rawModelEntry{ID: id, OwnedBy: strings.TrimSpace(item.OwnedBy)})
	}
	return out, nil
}
