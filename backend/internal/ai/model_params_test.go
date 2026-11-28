package ai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bryfo/internal/ai/catalog"

	"github.com/openai/openai-go/v3"
)

func TestUARoundTripperSetsExactUserAgent(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// 自定义 UA 覆盖
	cli := newHTTPClient("MyCustomAgent/2.0", 5*time.Second)
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("User-Agent", "ShouldBeOverridden/0.1")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("custom UA request failed: %v", err)
	}
	resp.Body.Close()
	if gotUA != "MyCustomAgent/2.0" {
		t.Fatalf("expected UA MyCustomAgent/2.0, got %q", gotUA)
	}

	// 留空使用默认 UA
	cliDef := newHTTPClient("", 5*time.Second)
	reqDef, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	respDef, err := cliDef.Do(reqDef)
	if err != nil {
		t.Fatalf("default UA request failed: %v", err)
	}
	respDef.Body.Close()
	if gotUA != DefaultUserAgent {
		t.Fatalf("expected default UA %q, got %q", DefaultUserAgent, gotUA)
	}
}

func TestApplyModelParamsFromPiCatalog(t *testing.T) {
	// 1. DeepSeek 推理模型：使用 max_tokens + thinking disabled + 512 上限
	dsMatch := catalog.Lookup("https://api.deepseek.com", "deepseek-flash")
	if !dsMatch.Matched || dsMatch.Model == nil {
		t.Fatalf("expected deepseek-flash in Pi catalog")
	}
	var dsParams openai.ChatCompletionNewParams
	dsOpts := applyModelParams(&dsParams, dsMatch.Model, "classify")
	if !dsParams.MaxTokens.Valid() || dsParams.MaxTokens.Value != 512 {
		t.Fatalf("expected max_tokens=512 for deepseek reasoning classify, got valid=%v val=%d", dsParams.MaxTokens.Valid(), dsParams.MaxTokens.Value)
	}
	if dsParams.MaxCompletionTokens.Valid() {
		t.Fatalf("expected max_completion_tokens unset when compat.max_tokens_field=max_tokens")
	}
	if len(dsOpts) == 0 {
		t.Fatalf("expected extra thinking disable option for deepseek")
	}

	// 2. OpenAI 非推理模型：max_completion_tokens=32
	oaMatch := catalog.Lookup("https://api.openai.com/v1", "gpt-4.1-nano")
	if !oaMatch.Matched || oaMatch.Model == nil {
		t.Fatalf("expected gpt-4.1-nano in Pi catalog")
	}
	var oaParams openai.ChatCompletionNewParams
	_ = applyModelParams(&oaParams, oaMatch.Model, "classify")
	if !oaParams.MaxCompletionTokens.Valid() || oaParams.MaxCompletionTokens.Value != 32 {
		t.Fatalf("expected max_completion_tokens=32 for gpt-4.1-nano, got valid=%v val=%d", oaParams.MaxCompletionTokens.Valid(), oaParams.MaxCompletionTokens.Value)
	}

	// 3. OpenAI 推理模型 o3-mini：reasoning_effort=low + max_completion_tokens=512
	o3Match := catalog.Lookup("https://api.openai.com/v1", "o3-mini")
	if !o3Match.Matched || o3Match.Model == nil {
		t.Fatalf("expected o3-mini in Pi catalog")
	}
	var o3Params openai.ChatCompletionNewParams
	_ = applyModelParams(&o3Params, o3Match.Model, "classify")
	if o3Params.ReasoningEffort != "low" {
		t.Fatalf("expected reasoning_effort=low for o3-mini, got %q", o3Params.ReasoningEffort)
	}
	if !o3Params.MaxCompletionTokens.Valid() || o3Params.MaxCompletionTokens.Value != 512 {
		t.Fatalf("expected max_completion_tokens=512 for o3-mini, got %v", o3Params.MaxCompletionTokens.Value)
	}
}

func TestBuildAssistantToolCallReplayMessage(t *testing.T) {
	msg := openai.ChatCompletionMessage{
		Role:    "assistant",
		Content: "",
		ToolCalls: []openai.ChatCompletionMessageToolCallUnion{
			{
				ID:   "call_1",
				Type: "function",
				Function: openai.ChatCompletionMessageFunctionToolCallFunction{
					Name:      "list_accounts",
					Arguments: "{}",
				},
			},
		},
	}

	replayed := buildAssistantToolCallReplayMessage(msg, "let me check accounts", true)
	raw, err := json.Marshal(replayed)
	if err != nil {
		t.Fatalf("marshal replayed assistant message: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal replayed json: %v", err)
	}
	if m["reasoning_content"] != "let me check accounts" {
		t.Fatalf("expected reasoning_content preserved, got %v (raw: %s)", m["reasoning_content"], string(raw))
	}
}

func TestParseModelsListResponse(t *testing.T) {
	openaiPayload := []byte(`{"object":"list","data":[{"id":"gpt-4.1-mini","owned_by":"openai"},{"id":"text-embedding-3-small","owned_by":"openai"},{"id":"gpt-4.1-mini","owned_by":"dup"}]}`)
	items, err := parseModelsListResponse(openaiPayload)
	if err != nil {
		t.Fatalf("parse openai payload failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 deduplicated models, got %d: %+v", len(items), items)
	}

	altPayload := []byte(`{"models":[{"name":"models/gemini-2.5-flash"},{"id":"bge-m3"}]}`)
	altItems, err := parseModelsListResponse(altPayload)
	if err != nil {
		t.Fatalf("parse alt payload failed: %v", err)
	}
	if len(altItems) != 2 || altItems[0].ID != "gemini-2.5-flash" || altItems[1].ID != "bge-m3" {
		t.Fatalf("unexpected alt items: %+v", altItems)
	}
}
