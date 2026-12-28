//go:build !local_lite

package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
)

//go:embed pi_models.json
var piModelsJSON []byte

type Compat struct {
	MaxTokensField                              string `json:"max_tokens_field,omitempty"`
	SupportsStore                               *bool  `json:"supports_store,omitempty"`
	SupportsDeveloperRole                       *bool  `json:"supports_developer_role,omitempty"`
	SupportsReasoningEffort                     *bool  `json:"supports_reasoning_effort,omitempty"`
	SupportsUsageInStreaming                    *bool  `json:"supports_usage_in_streaming,omitempty"`
	SupportsStrictMode                          *bool  `json:"supports_strict_mode,omitempty"`
	RequiresReasoningContentOnAssistantMessages *bool  `json:"requires_reasoning_content_on_assistant_messages,omitempty"`
	RequiresToolResultName                      *bool  `json:"requires_tool_result_name,omitempty"`
	RequiresAssistantAfterToolResult            *bool  `json:"requires_assistant_after_tool_result,omitempty"`
	ThinkingFormat                              string `json:"thinking_format,omitempty"`
}

type ModelMeta struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Provider         string             `json:"provider"`
	API              string             `json:"api"`
	BaseURL          string             `json:"base_url,omitempty"`
	Reasoning        bool               `json:"reasoning"`
	Input            []string           `json:"input"`
	ContextWindow    int                `json:"context_window"`
	MaxTokens        int                `json:"max_tokens"`
	ThinkingLevelMap map[string]*string `json:"thinking_level_map,omitempty"`
	Compat           *Compat            `json:"compat,omitempty"`
}

type ProviderBucket struct {
	BaseURLs []string    `json:"base_urls"`
	Models   []ModelMeta `json:"models"`
}

type RawCatalog struct {
	Source        string                    `json:"source"`
	Version       string                    `json:"version"`
	ProviderCount int                       `json:"provider_count"`
	ModelCount    int                       `json:"model_count"`
	Providers     map[string]ProviderBucket `json:"providers"`
}

type MatchResult struct {
	Matched        bool       `json:"matched"`
	Source         string     `json:"source,omitempty"` // provider_url | openrouter_exact | canonical_exact
	CatalogVersion string     `json:"catalog_version"`
	Provider       string     `json:"provider,omitempty"`
	Model          *ModelMeta `json:"model,omitempty"`
}

type CatalogInfo struct {
	Source        string `json:"source"`
	Version       string `json:"version"`
	ProviderCount int    `json:"provider_count"`
	ModelCount    int    `json:"model_count"`
}

type index struct {
	raw          RawCatalog
	byProvider   map[string]map[string]ModelMeta // provider -> lower(id) -> meta
	byExactURL   map[string]string               // norm(host+path) -> provider
	byUniqueHost map[string]string               // lower(host) -> provider (only when unambiguous)
}

var (
	once    sync.Once
	idx     *index
	loadErr error
)

// 仅保留真正第一方原厂供应商（严禁把 qwen-token-plan / together / groq / fireworks 等多模型托管商放进来，
// 避免中转站里的 DeepSeek/Claude 等模型误匹配到第三方托管商专属 thinking_format）。
var canonicalFirstParty = []string{
	"openai",
	"anthropic",
	"google",
	"deepseek",
	"xai",
	"mistral",
	"moonshotai",
	"moonshotai-cn",
	"minimax",
	"minimax-cn",
	"zai",
	"zai-coding-cn",
	"xiaomi",
}

func getIndex() *index {
	once.Do(func() {
		var raw RawCatalog
		if err := json.Unmarshal(piModelsJSON, &raw); err != nil {
			loadErr = fmt.Errorf("catalog: unmarshal embedded pi_models.json: %w", err)
			return
		}
		i := &index{
			raw:          raw,
			byProvider:   make(map[string]map[string]ModelMeta, len(raw.Providers)),
			byExactURL:   make(map[string]string),
			byUniqueHost: make(map[string]string),
		}
		hostProviders := make(map[string]map[string]struct{})

		providerKeys := make([]string, 0, len(raw.Providers))
		for pk := range raw.Providers {
			providerKeys = append(providerKeys, pk)
		}
		sort.Strings(providerKeys)

		for _, pk := range providerKeys {
			bucket := raw.Providers[pk]
			m := make(map[string]ModelMeta, len(bucket.Models))
			for _, model := range bucket.Models {
				m[strings.ToLower(model.ID)] = model
			}
			i.byProvider[pk] = m

			for _, u := range bucket.BaseURLs {
				nu, host := normalizeURL(u)
				if nu != "" {
					if _, exists := i.byExactURL[nu]; !exists {
						i.byExactURL[nu] = pk
					}
				}
				if host != "" {
					if hostProviders[host] == nil {
						hostProviders[host] = make(map[string]struct{})
					}
					hostProviders[host][pk] = struct{}{}
				}
			}
		}

		for host, pset := range hostProviders {
			if len(pset) == 1 {
				for pk := range pset {
					i.byUniqueHost[host] = pk
				}
			}
		}
		idx = i
	})
	if loadErr != nil {
		panic(loadErr)
	}
	return idx
}

func normalizeURL(raw string) (hostPath string, host string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", ""
	}
	h := strings.ToLower(u.Hostname())
	p := strings.TrimRight(strings.ToLower(u.Path), "/")
	for _, suffix := range []string{"/chat/completions", "/embeddings", "/models", "/responses"} {
		p = strings.TrimSuffix(p, suffix)
	}
	return h + p, h
}

func Info() CatalogInfo {
	i := getIndex()
	return CatalogInfo{
		Source:        i.raw.Source,
		Version:       i.raw.Version,
		ProviderCount: i.raw.ProviderCount,
		ModelCount:    i.raw.ModelCount,
	}
}

// IdentifyProvider 根据 baseURL 识别 Pi 内置供应商标识；自建中转站/未识别域名返回空字符串。
func IdentifyProvider(baseURL string) string {
	i := getIndex()
	hp, host := normalizeURL(baseURL)
	if hp == "" {
		return ""
	}
	if pk, ok := i.byExactURL[hp]; ok {
		return pk
	}
	if pk, ok := i.byUniqueHost[host]; ok {
		return pk
	}
	return ""
}

// SuggestForBaseURL 当 baseURL 识别为 Pi 内置供应商时，返回该供应商的内置模型列表。
func SuggestForBaseURL(baseURL string, limit int) []ModelMeta {
	pk := IdentifyProvider(baseURL)
	if pk == "" {
		return nil
	}
	i := getIndex()
	bucket, ok := i.raw.Providers[pk]
	if !ok || len(bucket.Models) == 0 {
		return nil
	}
	if limit <= 0 || limit >= len(bucket.Models) {
		out := make([]ModelMeta, len(bucket.Models))
		copy(out, bucket.Models)
		return out
	}
	out := make([]ModelMeta, limit)
	copy(out, bucket.Models[:limit])
	return out
}

// Lookup 基于 Pi 模型目录查找模型元数据：
// 1. 若 baseURL 命中具体 Pi 供应商，仅在该供应商内精确匹配（支持去/加 vendor 前缀）；
// 2. 否则（自定义中转站/聚合网关）先查 OpenRouter 或明确 vendor/model 前缀，再查原厂精确 ID；
// 3. 不做模糊前缀猜测，未命中返回 Matched=false。
func Lookup(baseURL, modelID string) MatchResult {
	i := getIndex()
	ver := fmt.Sprintf("%s@%s", i.raw.Source, i.raw.Version)
	id := strings.TrimSpace(modelID)
	if id == "" {
		return MatchResult{Matched: false, CatalogVersion: ver}
	}
	lowerID := strings.ToLower(id)

	// 1. 优先按 baseURL 确定供应商
	if pk := IdentifyProvider(baseURL); pk != "" {
		if m, ok := findInProvider(i, pk, lowerID); ok {
			cp := m
			return MatchResult{
				Matched:        true,
				Source:         "provider_url",
				CatalogVersion: ver,
				Provider:       pk,
				Model:          &cp,
			}
		}
		// 明确识别出第一方供应商但该供应商下无此模型，不跨供应商乱借用参数
		if pk != "openrouter" && pk != "vercel-ai-gateway" && pk != "cloudflare-ai-gateway" {
			return MatchResult{Matched: false, CatalogVersion: ver, Provider: pk}
		}
	}

	// 2. 聚合网关 / 自建中转站：支持 vendor/model 形式
	if strings.Contains(lowerID, "/") {
		if m, ok := i.byProvider["openrouter"][lowerID]; ok {
			cp := stripGatewayCompat(m)
			vendor, _, _ := strings.Cut(lowerID, "/")
			cp.Provider = vendor
			return MatchResult{
				Matched:        true,
				Source:         "openrouter_exact",
				CatalogVersion: ver,
				Provider:       vendor,
				Model:          &cp,
			}
		}
		vendor, bare, _ := strings.Cut(lowerID, "/")
		if m, ok := findInProvider(i, vendor, bare); ok {
			cp := stripGatewayCompat(m)
			return MatchResult{
				Matched:        true,
				Source:         "canonical_exact",
				CatalogVersion: ver,
				Provider:       vendor,
				Model:          &cp,
			}
		}
	}

	// 3. 中转站下按第一方原厂精确 ID 匹配（仅取模型固有规格，剥离原厂/托管商专有网关 hack）
	for _, pk := range canonicalFirstParty {
		if m, ok := findInProvider(i, pk, lowerID); ok {
			cp := stripGatewayCompat(m)
			return MatchResult{
				Matched:        true,
				Source:         "canonical_exact",
				CatalogVersion: ver,
				Provider:       pk,
				Model:          &cp,
			}
		}
	}

	// 4. 中转站裸模型名（如 deepseek-v4.1-flash、qwen3-235b-a22b-2507）：在 OpenRouter 中找唯一的 <vendor>/<lowerID> 精确条目，
	// 仅复用其模型固有规格（上下文/输出/多模态/推理），绝不继承 OpenRouter 或第三方托管商的专属网关 compat。
	if !strings.Contains(lowerID, "/") {
		if m, vendor, ok := findUniqueBareInOpenRouter(i, lowerID); ok {
			cp := stripGatewayCompat(m)
			cp.Provider = vendor
			return MatchResult{
				Matched:        true,
				Source:         "canonical_exact",
				CatalogVersion: ver,
				Provider:       vendor,
				Model:          &cp,
			}
		}
	}

	return MatchResult{Matched: false, CatalogVersion: ver}
}

// stripGatewayCompat 在中转站/未识别网关命中模型时，只保留模型固有规格和通用推理回放需求，
// 剥离具体网关专属参数（如 thinking_format: "qwen" / "openrouter" / "together"、max_tokens 专有字段等），防止跨网关错发参数。
func stripGatewayCompat(m ModelMeta) ModelMeta {
	cp := m
	cp.BaseURL = ""
	if m.Compat != nil && m.Compat.RequiresReasoningContentOnAssistantMessages != nil && *m.Compat.RequiresReasoningContentOnAssistantMessages {
		req := true
		cp.Compat = &Compat{
			RequiresReasoningContentOnAssistantMessages: &req,
		}
	} else {
		cp.Compat = nil
	}
	return cp
}

func findUniqueBareInOpenRouter(i *index, lowerID string) (ModelMeta, string, bool) {
	orBucket, ok := i.byProvider["openrouter"]
	if !ok {
		return ModelMeta{}, "", false
	}
	suffix := "/" + lowerID
	var matched ModelMeta
	var matchedVendor string
	count := 0
	for fullID, m := range orBucket {
		if strings.HasSuffix(fullID, suffix) {
			vendor, _, _ := strings.Cut(fullID, "/")
			matched = m
			matchedVendor = vendor
			count++
		}
	}
	if count == 1 {
		return matched, matchedVendor, true
	}
	return ModelMeta{}, "", false
}

func findInProvider(i *index, provider, lowerID string) (ModelMeta, bool) {
	bucket, ok := i.byProvider[provider]
	if !ok {
		return ModelMeta{}, false
	}
	if m, ok := bucket[lowerID]; ok {
		return m, true
	}
	// 如果供应商是 openrouter 但传入裸模型名，不随意猜测；
	// 如果供应商是第一方（如 openai）但用户带了 openai/ 前缀，则去掉该厂商前缀再查一次
	prefix := provider + "/"
	if strings.HasPrefix(lowerID, prefix) {
		if m, ok := bucket[strings.TrimPrefix(lowerID, prefix)]; ok {
			return m, true
		}
	}
	return ModelMeta{}, false
}
