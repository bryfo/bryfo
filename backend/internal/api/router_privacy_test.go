package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bryfo/internal/ai"
	"bryfo/internal/config"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"

	"github.com/go-chi/chi/v5"
)

func newPrivacyTestHandler() http.Handler {
	st := settings.NewMemoryStore(&config.Config{}, nil)
	aiSvc := ai.NewService(nil, st, nil, slog.Default())
	srv := &Server{
		aiSvc:      aiSvc,
		settingsSt: st,
		logger:     slog.Default(),
	}
	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) {
		srv.registerPrivacyRoutes(r)
	})
	return r
}

func TestPrivacyAdminRoutesEndToEnd(t *testing.T) {
	h := newPrivacyTestHandler()

	// 1. GET /api/v1/admin/privacy/config 默认返回 enabled=false
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/privacy/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET config status=%d body=%s", rec.Code, rec.Body.String())
	}
	var cfgResp struct {
		Config privacy.Config `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfgResp); err != nil {
		t.Fatal(err)
	}
	if cfgResp.Config.Enabled || cfgResp.Config.Mode != privacy.ModeObfuscate {
		t.Fatalf("unexpected default config: %+v", cfgResp.Config)
	}

	// 2. PATCH /api/v1/admin/privacy/config 拒绝非法正则
	badPatch := `{"rules":[{"name":"bad","kind":"BAD","pattern":"[invalid","enabled":true}]}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/v1/admin/privacy/config", strings.NewReader(badPatch)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid custom regex, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. POST /api/v1/admin/privacy/test 使用草稿配置试测，不污染生产配置
	testPayload := map[string]any{
		"text": "请发给 alice@corp.io，验证码 739204，工号 EMP-123456",
		"config": map[string]any{
			"enabled": true,
			"mode":    "placeholder",
			"rules": []map[string]any{
				{"id": "custom_emp", "name": "工号", "kind": "EMP_ID", "pattern": `EMP-\d{6}`, "enabled": true},
			},
		},
	}
	rawTest, _ := json.Marshal(testPayload)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/admin/privacy/test", bytes.NewReader(rawTest)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST test status=%d body=%s", rec.Code, rec.Body.String())
	}
	var tryRes privacy.TryItResult
	if err := json.Unmarshal(rec.Body.Bytes(), &tryRes); err != nil {
		t.Fatal(err)
	}
	if len(tryRes.Hits) != 3 || tryRes.RestoredText != testPayload["text"] {
		t.Fatalf("unexpected Try-It result: %+v", tryRes)
	}
	if !strings.Contains(tryRes.MaskedText, "{{EMAIL_") || !strings.Contains(tryRes.MaskedText, "{{EMP_ID_") {
		t.Fatalf("expected placeholder surrogates in Try-It output: %s", tryRes.MaskedText)
	}

	// 确认 Try-It 未污染已保存配置（仍为 enabled=false、mode=obfuscate）
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/privacy/config", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &cfgResp)
	if cfgResp.Config.Enabled || cfgResp.Config.Mode != privacy.ModeObfuscate {
		t.Fatalf("Try-It polluted saved config: %+v", cfgResp.Config)
	}

	// 4. POST /api/v1/admin/privacy/rules/import & GET /export
	impBody := `{"mode":"merge","allowlist":["noreply@example.com"],"rules":[{"id":"c1","name":"订单","kind":"ORDER","pattern":"ORD-\\d{6}","enabled":true}]}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/admin/privacy/rules/import", strings.NewReader(impBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST import status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/privacy/rules/export", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ORD-") {
		t.Fatalf("GET export failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 5. GET /api/v1/admin/privacy/stats & GET /api/v1/admin/ai/usage & PATCH /api/v1/admin/ai/limits
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/privacy/stats?days=7", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET privacy stats status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/v1/admin/ai/limits", strings.NewReader(`{"daily_chat_limit":100,"daily_classify_limit":500}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH limits status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/ai/usage?days=7", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"daily_chat_limit":100`) {
		t.Fatalf("GET ai usage status=%d body=%s", rec.Code, rec.Body.String())
	}
}
