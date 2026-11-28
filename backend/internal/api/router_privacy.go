package api

import (
	"net/http"
	"strconv"
	"strings"

	"bryfo/internal/ai"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"

	"github.com/go-chi/chi/v5"
)

// registerPrivacyRoutes 将隐私过滤与 AI 用量管理端接口挂到 /api/v1/admin 路由组下（已由 RequireAuth + RequireAdmin 保护）。
func (s *Server) registerPrivacyRoutes(r chi.Router) {
	r.Get("/privacy/config", s.handleGetPrivacyConfig)
	r.With(s.withAdminStepUp).Patch("/privacy/config", s.handleUpdatePrivacyConfig)
	r.Post("/privacy/test", s.handleTestPrivacyFilter)
	r.Get("/privacy/rules/export", s.handleExportPrivacyRules)
	r.With(s.withAdminStepUp).Post("/privacy/rules/import", s.handleImportPrivacyRules)
	r.Get("/privacy/stats", s.handleGetPrivacyStats)
	r.Get("/ai/usage", s.handleGetAIUsage)
	r.With(s.withAdminStepUp).Patch("/ai/limits", s.handleUpdateAILimits)
}

func (s *Server) handleGetPrivacyConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.settingsSt.GetPrivacyConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": cfg,
	})
}

func (s *Server) handleUpdatePrivacyConfig(w http.ResponseWriter, r *http.Request) {
	var patch privacy.ConfigPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.settingsSt.PatchPrivacyConfig(r.Context(), patch)
	if err != nil {
		s.recordAudit(r, "admin.privacy_config.update", "system_settings", "privacy_config", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.privacy_config.update", "system_settings", "privacy_config", "success", map[string]any{
		"enabled": updated.Enabled,
		"mode":    updated.Mode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"config": updated,
	})
}

func (s *Server) handleTestPrivacyFilter(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text         string          `json:"text"`
		Config       *privacy.Config `json:"config"`
		HighRiskOnly bool            `json:"high_risk_only"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	draftCfg := body.Config
	if draftCfg == nil {
		saved, err := s.settingsSt.GetPrivacyConfig(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		draftCfg = saved
	}
	res, err := privacy.TryIt(r.Context(), draftCfg, body.Text, body.HighRiskOnly)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleExportPrivacyRules(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.settingsSt.GetPrivacyConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	customOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("custom_only")), "true") ||
		strings.TrimSpace(r.URL.Query().Get("custom_only")) == "1"
	exported := privacy.ExportRules(cfg, customOnly)
	w.Header().Set("Content-Disposition", `attachment; filename="bryfo-privacy-rules.json"`)
	writeJSON(w, http.StatusOK, exported)
}

func (s *Server) handleImportPrivacyRules(w http.ResponseWriter, r *http.Request) {
	var req privacy.RulesImportRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cur, err := s.settingsSt.GetPrivacyConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	merged, importedCount, err := privacy.ImportRules(cur, req)
	if err != nil {
		s.recordAudit(r, "admin.privacy_rules.import", "system_settings", "privacy_config", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.settingsSt.SavePrivacyConfig(r.Context(), merged)
	if err != nil {
		s.recordAudit(r, "admin.privacy_rules.import", "system_settings", "privacy_config", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.privacy_rules.import", "system_settings", "privacy_config", "success", map[string]any{
		"mode":     req.Mode,
		"imported": importedCount,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": importedCount,
		"config":   saved,
	})
}

func (s *Server) handleGetPrivacyStats(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	stats, err := s.aiSvc.GetPrivacyStats(r.Context(), days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleGetAIUsage(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	usage, err := s.aiSvc.GetUsageSummary(r.Context(), days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	type topUserSummaryDTO struct {
		ai.TenantUsageItem
		Email string `json:"email"`
	}
	topUsers := make([]topUserSummaryDTO, 0, len(usage.TopUsers))
	for _, u := range usage.TopUsers {
		topUsers = append(topUsers, topUserSummaryDTO{
			TenantUsageItem: u,
			Email:           u.UserEmail,
		})
	}
	errCodes := usage.ByErrorCode
	if errCodes == nil {
		errCodes = map[string]int64{}
	}
	summary := map[string]any{
		"calls":             usage.Totals.Calls,
		"error_calls":       usage.Totals.ErrorCalls,
		"error_rate":        usage.Totals.ErrorRate,
		"avg_latency_ms":    usage.Totals.AvgLatencyMs,
		"prompt_tokens":     usage.Totals.PromptTokens,
		"completion_tokens": usage.Totals.CompletionTokens,
		"total_tokens":      usage.Totals.TotalTokens,
		"privacy_hits":      usage.Totals.PrivacyHits,
		"by_error_code":     errCodes,
		"top_users":         topUsers,
	}
	writeJSON(w, http.StatusOK, struct {
		*ai.AIUsageStatsResponse
		Summary map[string]any `json:"summary"`
	}{
		AIUsageStatsResponse: usage,
		Summary:              summary,
	})
}

func (s *Server) handleUpdateAILimits(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DailyChatLimit     *int `json:"daily_chat_limit"`
		DailyClassifyLimit *int `json:"daily_classify_limit"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.settingsSt.UpdateAIConfig(r.Context(), settings.AIConfigPatch{
		DailyChatLimit:     body.DailyChatLimit,
		DailyClassifyLimit: body.DailyClassifyLimit,
	})
	if err != nil {
		s.recordAudit(r, "admin.ai_limits.update", "system_settings", "ai_limits", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai_limits.update", "system_settings", "ai_limits", "success", map[string]any{
		"daily_chat_limit":     cfg.DailyChatLimit,
		"daily_classify_limit": cfg.DailyClassifyLimit,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"daily_chat_limit":     cfg.DailyChatLimit,
		"daily_classify_limit": cfg.DailyClassifyLimit,
	})
}
