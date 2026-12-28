//go:build !local_lite

package catalog

import "testing"

func TestCatalogLoadAndLookup(t *testing.T) {
	info := Info()
	if info.ModelCount < 500 || info.ProviderCount < 20 {
		t.Fatalf("expected rich pi catalog, got %+v", info)
	}

	// 1. 识别官方 Base URL + 精确匹配
	if p := IdentifyProvider("https://api.deepseek.com/v1"); p != "deepseek" {
		t.Fatalf("expected deepseek provider, got %q", p)
	}
	if p := IdentifyProvider("https://api.openai.com/v1/"); p != "openai" {
		t.Fatalf("expected openai provider, got %q", p)
	}
	if p := IdentifyProvider("https://openrouter.ai/api/v1"); p != "openrouter" {
		t.Fatalf("expected openrouter provider, got %q", p)
	}
	if p := IdentifyProvider("https://relay.example.com/v1"); p != "" {
		t.Fatalf("expected empty provider for custom relay, got %q", p)
	}

	// 2. OpenAI 官方模型匹配
	mOpenAI := Lookup("https://api.openai.com/v1", "gpt-4.1-mini")
	if !mOpenAI.Matched || mOpenAI.Source != "provider_url" || mOpenAI.Model == nil {
		t.Fatalf("expected provider_url match for gpt-4.1-mini, got %+v", mOpenAI)
	}
	if mOpenAI.Model.ContextWindow < 100000 {
		t.Errorf("unexpected contextWindow: %d", mOpenAI.Model.ContextWindow)
	}

	// 3. OpenRouter vendor/model 匹配
	mOR := Lookup("https://openrouter.ai/api/v1", "openai/gpt-4.1-nano")
	if !mOR.Matched || mOR.Model == nil {
		t.Fatalf("expected match for openai/gpt-4.1-nano on openrouter, got %+v", mOR)
	}

	// 4. 自建中转站精确原厂匹配（含 compat 隔离验证）
	mRelay := Lookup("https://my-new-api.internal/v1", "o3")
	if !mRelay.Matched || mRelay.Source != "canonical_exact" || mRelay.Model == nil || !mRelay.Model.Reasoning {
		t.Fatalf("expected reasoning match for o3 on relay, got %+v", mRelay)
	}

	// 4b. 中转站 deepseek-v4.1-flash 绝不能误配到 qwen-token-plan 或带 thinking:qwen
	mDSRelay := Lookup("https://relay.example.com/v1", "deepseek-v4.1-flash")
	if !mDSRelay.Matched || mDSRelay.Model == nil {
		t.Fatalf("expected match for deepseek-v4.1-flash on relay, got %+v", mDSRelay)
	}
	if mDSRelay.Provider != "deepseek" {
		t.Fatalf("expected provider deepseek (not qwen-token-plan), got %q", mDSRelay.Provider)
	}
	if mDSRelay.Model.Compat != nil && mDSRelay.Model.Compat.ThinkingFormat != "" {
		t.Fatalf("expected gateway-specific thinking_format stripped on custom relay, got %q", mDSRelay.Model.Compat.ThinkingFormat)
	}
	if !mDSRelay.Model.Reasoning || mDSRelay.Model.ContextWindow < 1000000 {
		t.Fatalf("expected intrinsic specs preserved, got %+v", mDSRelay.Model)
	}

	// 5. 未识别自定义模型严禁乱猜
	mCustom := Lookup("https://my-new-api.internal/v1", "my-private-finetune-7b")
	if mCustom.Matched || mCustom.Model != nil {
		t.Fatalf("expected unmatched for custom model, got %+v", mCustom)
	}
}
