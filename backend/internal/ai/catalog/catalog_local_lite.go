//go:build local_lite

package catalog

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
	Source         string     `json:"source,omitempty"`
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

func Info() CatalogInfo {
	return CatalogInfo{Source: "local_lite"}
}

func IdentifyProvider(_ string) string {
	return ""
}

func SuggestForBaseURL(_ string, _ int) []ModelMeta {
	return nil
}

func Lookup(_, _ string) MatchResult {
	return MatchResult{Matched: false, CatalogVersion: "local_lite"}
}
