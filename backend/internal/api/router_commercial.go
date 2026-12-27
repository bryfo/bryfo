package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/ai"
	"bryfo/internal/auth"
	"bryfo/internal/billing"
	"bryfo/internal/mail"
	"bryfo/internal/settings"
	"bryfo/internal/storage"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// WithBillingService 注入商业套餐、双池点数钱包、BYOK、收款与卡密服务。
func WithBillingService(b *billing.Service) RouterOption {
	return func(s *Server) {
		s.billingSvc = b
	}
}

// WithDedupStore 注入去重对象存储统计源（供 /admin/infra 查看去重率与冷热统计）。
func WithDedupStore(d *storage.DedupStore) RouterOption {
	return func(s *Server) {
		s.dedupStore = d
	}
}

func writeBillingDomainError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, billing.ErrBillingDisabled):
		writeAPIError(w, http.StatusForbidden, "BILLING_DISABLED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrInsufficientCredits):
		writeAPIError(w, http.StatusPaymentRequired, "INSUFFICIENT_CREDITS", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrBYOKNotAllowed):
		writeAPIError(w, http.StatusForbidden, "BYOK_NOT_ALLOWED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrModelNotAllowed):
		writeAPIError(w, http.StatusForbidden, "MODEL_NOT_ALLOWED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrPlanUpgradeRequired):
		writeAPIError(w, http.StatusForbidden, "PLAN_UPGRADE_REQUIRED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrMCPNotAllowed):
		writeAPIError(w, http.StatusForbidden, "MCP_NOT_ALLOWED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrPersonalPrivacyNotAllowed):
		writeAPIError(w, http.StatusForbidden, "PERSONAL_PRIVACY_NOT_ALLOWED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrBackfillQuotaExceeded):
		writeAPIError(w, http.StatusForbidden, "BACKFILL_QUOTA_EXCEEDED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrBYOKSSRFBlocked):
		writeAPIError(w, http.StatusBadRequest, "BYOK_SSRF_BLOCKED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrAPIKeyReentryRequired):
		writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED", err.Error(), nil)
		return true
	case errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange):
		writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrAccountQuotaExceeded):
		writeAPIError(w, http.StatusForbidden, "ACCOUNT_QUOTA_EXCEEDED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrStorageQuotaExceeded):
		writeAPIError(w, http.StatusForbidden, "STORAGE_QUOTA_EXCEEDED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrDailySendLimitExceeded):
		writeAPIError(w, http.StatusTooManyRequests, "DAILY_SEND_LIMIT_EXCEEDED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrConcurrencyLimited), errors.Is(err, billing.ErrTooManyPendingOrders):
		writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrRecipientLimitExceeded):
		writeAPIError(w, http.StatusBadRequest, "RECIPIENT_LIMIT_EXCEEDED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrRedeemAlreadyUsed):
		writeAPIError(w, http.StatusBadRequest, "REDEEM_ALREADY_USED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrRedeemInvalid):
		writeAPIError(w, http.StatusBadRequest, "REDEEM_INVALID", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrOrderNotPending):
		writeAPIError(w, http.StatusConflict, "ORDER_NOT_PENDING", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrRefundInsufficientCredits):
		writeAPIError(w, http.StatusConflict, "REFUND_INSUFFICIENT_CREDITS", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrOrderNotRefundable):
		writeAPIError(w, http.StatusBadRequest, "ORDER_NOT_REFUNDABLE", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrDefaultPricingProtected):
		writeAPIError(w, http.StatusBadRequest, "DEFAULT_PRICING_PROTECTED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrGracePeriodReadOnly):
		writeAPIError(w, http.StatusForbidden, "GRACE_PERIOD_READ_ONLY", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrProrationStateChanged):
		writeAPIError(w, http.StatusConflict, "PRORATION_STATE_CHANGED", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrInvalidPlanChange):
		writeAPIError(w, http.StatusBadRequest, "INVALID_PLAN_CHANGE", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrOrderNotFound), errors.Is(err, billing.ErrPlanNotFound), errors.Is(err, billing.ErrPackageNotFound):
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", err.Error(), nil)
		return true
	case errors.Is(err, billing.ErrPaymentProviderOff), errors.Is(err, billing.ErrInvalidCallback):
		writeAPIError(w, http.StatusBadRequest, "PAYMENT_FAILED", err.Error(), nil)
		return true
	default:
		return false
	}
}

// requireBillingEnabled 门禁：self_hosted 未开启商业计费时后端明确拒绝商业专属接口。
func (s *Server) requireBillingEnabled(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.billingSvc == nil || !s.billingSvc.IsEnabled() {
			writeAPIError(w, http.StatusForbidden, "BILLING_DISABLED", "commercial billing is disabled", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireStepUp 管理员与用户高危写操作二次身份验证门禁（密码或 TOTP，10 分钟有效）。
func (s *Server) requireStepUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := auth.SessionFromContext(r.Context())
		if sess == nil || s.authSvc == nil {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "unauthorized", nil)
			return
		}
		tok := r.Header.Get(auth.StepUpHeaderName)
		if !s.authSvc.ValidateStepUpToken(r.Context(), sess.UserID, tok) {
			if strings.TrimSpace(tok) != "" {
				s.recordAudit(r, "auth.step_up.token_rejected", "user", sess.UserID.String(), "failure", map[string]any{
					"path":   r.URL.Path,
					"method": r.Method,
				})
			}
			writeAPIError(w, http.StatusForbidden, "STEP_UP_REQUIRED", "security re-verification required", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithStepUpVerified(r.Context())))
	})
}

// registerPublicPaymentRoutes 挂载支付平台服务端异步回调（由通道签名+金额双校验保护，不走浏览器 Cookie/CSRF）。
func (s *Server) registerPublicPaymentRoutes(r chi.Router) {
	r.HandleFunc("/payments/callback/{provider}", s.handlePaymentCallback)
	r.Post("/webhooks/stripe", s.handleStripeWebhook)
}

// registerCommercialUserRoutes 挂载已登录用户的商业中心、个人 AI BYOK 与 Step-up 验证端点。
func (s *Server) registerCommercialUserRoutes(r chi.Router) {
	r.Post("/auth/step-up", s.handleStepUpVerify)

	// 用户个人 AI 配置（站点模型选择 & BYOK 0 扣点 + 强公网 SSRF 防护 + 个人写作风格 & 自然语言规则生成 & 主动预起草/AI 简报）
	r.Get("/ai/my-config", s.handleGetMyAIConfig)
	r.Put("/ai/my-config", s.handleSaveMyAIConfig)
	r.Post("/ai/my-config/probe", s.handleProbeMyBYOKModels)
	r.Post("/ai/my-style/learn", s.handleLearnMyWritingStyle)
	r.Post("/ai/rules/generate", s.handleGenerateMailRule)
	r.Get("/ai/digests", s.handleListAIDigests)
	r.Post("/ai/digests/generate", s.handleGenerateAIDigest)
	r.Post("/ai/digests/{id}/archive-low-priority", s.handleArchiveDigestLowPriority)

	// 个人商业中心（self_hosted 下 /billing/summary 仍可读用于展示状态，下单/兑换受计费模式门禁控制）
	r.Get("/billing/summary", s.handleBillingSummary)
	r.Get("/billing/plans", s.handleListPublicPlans)
	r.Get("/billing/packages", s.handleListPublicPackages)
	r.Get("/billing/ledger", s.handleListMyLedger)
	r.With(s.requireBillingEnabled).Get("/billing/orders", s.handleListMyOrders)
	r.With(s.requireBillingEnabled).Post("/billing/orders", s.handleCreatePaymentOrder)
	r.With(s.requireBillingEnabled).Get("/billing/orders/{order_no}", s.handleGetMyPaymentOrder)
	r.With(s.requireBillingEnabled).Get("/billing/orders/{order_no}/receipt", s.handleGetMyOrderReceipt)
	r.With(s.requireBillingEnabled).Post("/billing/plan/preview", s.handlePreviewPlanChange)
	r.With(s.requireBillingEnabled).Post("/billing/plan/downgrade", s.handleScheduleDowngrade)
	r.With(s.requireBillingEnabled).Delete("/billing/plan/downgrade", s.handleCancelScheduledDowngrade)
	r.With(s.requireBillingEnabled).Post("/billing/stripe/checkout", s.handleCreateStripeCheckout)
	r.With(s.requireBillingEnabled).Post("/billing/stripe/portal", s.handleCreateStripePortal)
	r.With(s.requireBillingEnabled).Post("/billing/redeem", s.handleRedeemCode)
}

// registerCommercialAdminRoutes 挂载 /api/v1/admin 下的运营总览、基础设施、站点策略与商业管理接口。
func (s *Server) registerCommercialAdminRoutes(r chi.Router) {
	// 双模式通用（self_hosted & cloud）
	r.Get("/overview", s.handleAdminOverview)
	r.Get("/infra/storage", s.handleAdminStorageStats)
	r.Get("/infra/storage-config", s.handleAdminGetStorageConfig)
	r.With(s.withAdminStepUp).Put("/infra/storage-config", s.handleAdminSaveStorageConfig)
	r.With(s.withAdminStepUp).Post("/infra/storage-config/test", s.handleAdminTestStorageConfig)
	r.Get("/infra/observability", s.handleAdminGetObservabilityConfig)
	r.With(s.withAdminStepUp).Put("/infra/observability", s.handleAdminSaveObservabilityConfig)
	r.With(s.withAdminStepUp).Post("/infra/gc", s.handleAdminTriggerGC)
	r.Get("/site-policy", s.handleAdminGetSitePolicy)
	r.With(s.withAdminStepUp).Put("/site-policy", s.handleAdminSaveSitePolicy)

	// 商业模式专属（self_hosted 默认隐藏且后端返回 BILLING_DISABLED）
	r.Group(func(r chi.Router) {
		r.Use(s.requireBillingEnabled)

		r.Get("/plans", s.handleAdminListPlans)
		r.With(s.withAdminStepUp).Put("/plans", s.handleAdminUpsertPlan)
		r.Get("/packages", s.handleAdminListPackages)
		r.With(s.withAdminStepUp).Put("/packages", s.handleAdminUpsertPackage)

		r.Get("/ai/pricing", s.handleAdminListModelPricing)
		r.With(s.withAdminStepUp).Put("/ai/pricing", s.handleAdminUpsertModelPricing)
		r.With(s.withAdminStepUp).Delete("/ai/pricing/{model_id}", s.handleAdminDeleteModelPricing)
		r.With(s.withAdminStepUp).Delete("/ai/pricing/*", s.handleAdminDeleteModelPricing)

		r.Get("/orders", s.handleAdminListOrders)
		r.With(s.withAdminStepUp).Post("/orders/{order_no}/fulfill", s.handleAdminFulfillOrder)
		r.With(s.withAdminStepUp).Post("/orders/{order_no}/refund", s.handleAdminRefundOrder)

		r.Get("/payments/config", s.handleAdminGetPaymentConfig)
		r.With(s.withAdminStepUp).Put("/payments/config", s.handleAdminSavePaymentConfig)

		r.Get("/redeem-codes", s.handleAdminListRedeemCodes)
		r.Get("/redeem-codes/{id}/usages", s.handleAdminListRedeemCodeUsages)
		r.With(s.withAdminStepUp).Post("/redeem-codes", s.handleAdminGenerateRedeemCodes)
		r.With(s.withAdminStepUp).Delete("/redeem-codes/{id}", s.handleAdminRevokeRedeemCode)

		r.With(s.withAdminStepUp).Post("/users/{id}/credits", s.handleAdminAdjustUserCredits)
		r.With(s.withAdminStepUp).Put("/users/{id}/plan", s.handleAdminSetUserPlan)
		r.Get("/users/{id}/ledger", s.handleAdminUserLedger)
	})
}

// ============================================================
// Step-up Auth & User AI BYOK
// ============================================================

func (s *Server) handleStepUpVerify(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	token, ttl, err := s.authSvc.VerifyStepUpWithIP(r.Context(), sess.UserID, body.Password, body.TOTPCode, clientIPFromRequest(r))
	if err != nil {
		s.recordAudit(r, "auth.step_up", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPReplayed):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REPLAYED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPRequired):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REQUIRED", err.Error(), nil)
		case errors.Is(err, auth.ErrStepUpReauthRequired):
			writeAPIError(w, http.StatusForbidden, "STEP_UP_REAUTH_REQUIRED", err.Error(), nil)
		default:
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "password or 2FA verification failed", nil)
		}
		return
	}
	s.recordAudit(r, "auth.step_up", "user", sess.UserID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_in": ttl})
}

func (s *Server) deploymentMode() string {
	if s != nil && s.authSvc != nil {
		if cfg := s.authSvc.Config(); cfg != nil && strings.TrimSpace(cfg.DeploymentMode) != "" {
			return strings.ToLower(strings.TrimSpace(cfg.DeploymentMode))
		}
	}
	return "self_hosted"
}

func (s *Server) handleGetMyAIConfig(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.billingSvc == nil {
		if s.aiSvc != nil {
			cfg, err := s.aiSvc.GetPersonalAIConfig(r.Context(), sess.UserID, false)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"config":      cfg,
				"site_models": []billing.AIModelPricing{},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"config":      billing.UserAIConfig{UserID: sess.UserID, Mode: "site", AllowBYOK: true},
			"site_models": []billing.AIModelPricing{},
		})
		return
	}
	cfg, err := s.billingSvc.GetUserAIConfig(r.Context(), sess.UserID, false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	models, _ := s.billingSvc.ListModelPricing(r.Context(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"config":      cfg,
		"site_models": models,
	})
}

func (s *Server) handleSaveMyAIConfig(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var upd billing.UserAIConfigUpdate
	if err := decodeJSON(r, &upd); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	var (
		cfg *billing.UserAIConfig
		err error
	)
	if s.billingSvc == nil {
		if s.aiSvc == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
			return
		}
		cfg, err = s.aiSvc.SavePersonalAIConfig(r.Context(), sess.UserID, upd)
	} else {
		cfg, err = s.billingSvc.SaveUserAIConfig(r.Context(), sess.UserID, upd)
	}
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "ai.my_config.update", "user_ai_config", sess.UserID.String(), "success", map[string]any{
		"mode":                  cfg.Mode,
		"writing_style_enabled": cfg.WritingStyleEnabled,
		"auto_predraft_enabled": cfg.AutoPreDraftEnabled,
		"digest_enabled":        cfg.DigestEnabled,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleLearnMyWritingStyle(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "ai_style_learn", 10, 10*time.Minute) {
		return
	}
	if s.aiSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	res, err := s.aiSvc.LearnWritingStyle(r.Context(), sess.UserID)
	if err != nil {
		if errors.Is(err, ai.ErrInsufficientSentSamples) {
			writeAPIError(w, http.StatusBadRequest, "INSUFFICIENT_SENT_SAMPLES", err.Error(), nil)
			return
		}
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "ai.writing_style.learn", "user_ai_config", sess.UserID.String(), "success", map[string]any{
		"sample_count": res.SampleCount,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"writing_style_profile": res.Profile,
		"sample_count":          res.SampleCount,
		"writing_style_enabled": true,
	})
}

func (s *Server) handleGenerateMailRule(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "ai_rule_gen", 30, time.Minute) {
		return
	}
	if s.aiSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var req struct {
		Prompt string `json:"prompt"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "prompt is required", nil)
		return
	}

	var existingLabels []string
	if s.mailSvc != nil {
		if labels, lErr := s.mailSvc.ListLabels(r.Context(), sess.UserID); lErr == nil {
			existingLabels = make([]string, 0, len(labels))
			for _, l := range labels {
				if name := strings.TrimSpace(l.Name); name != "" {
					existingLabels = append(existingLabels, name)
				}
			}
		}
	}

	rule, err := s.aiSvc.GenerateMailRuleFromPrompt(r.Context(), sess.UserID, prompt, existingLabels)
	if err != nil {
		if errors.Is(err, ai.ErrInvalidGeneratedRule) {
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
			return
		}
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (s *Server) handleListAIDigests(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.aiSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"digests":        []ai.DigestRecord{},
			"digest_enabled": false,
		})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, enabled, err := s.aiSvc.ListDigests(r.Context(), sess.UserID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"digests":        list,
		"digest_enabled": enabled,
	})
}

func (s *Server) handleGenerateAIDigest(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "ai_digest_gen", 10, 10*time.Minute) {
		return
	}
	if s.aiSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	rec, err := s.aiSvc.GenerateDigest(r.Context(), sess.UserID, "manual")
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"digest": rec})
}

func (s *Server) handleArchiveDigestLowPriority(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil || s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	digestID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid digest id", nil)
		return
	}

	lowIDs, err := s.aiSvc.GetDigestLowPriorityThreadIDs(r.Context(), sess.UserID, digestID)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "digest not found", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(lowIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"archived_threads": 0,
		})
		return
	}

	inboxIDs, err := s.aiSvc.FilterInboxThreadIDs(r.Context(), sess.UserID, lowIDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(inboxIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"archived_threads": 0,
		})
		return
	}

	if err := s.mailSvc.BatchUpdateThreads(r.Context(), sess.UserID, inboxIDs, "mark_read"); err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mailSvc.BatchUpdateThreads(r.Context(), sess.UserID, inboxIDs, "archive"); err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"archived_threads": len(inboxIDs),
	})
}

func (s *Server) handleProbeMyBYOKModels(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var req struct {
		BaseURL   string `json:"base_url"`
		APIKey    string `json:"api_key"`
		UserAgent string `json:"user_agent"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	res, err := s.aiSvc.ProbeBYOKModels(r.Context(), sess.UserID, req.BaseURL, req.APIKey, req.UserAgent)
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ============================================================
// User Billing Center & Public Payment Callback
// ============================================================

func (s *Server) handleBillingSummary(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.billingSvc == nil {
		mode := s.deploymentMode()
		resp := map[string]any{
			"deployment_mode":   mode,
			"billing_enabled":   false,
			"payment_providers": []any{},
		}
		if mode == "local" {
			var connectedAccounts int
			if s.mailSvc != nil {
				if accs, err := s.mailSvc.ListAccounts(r.Context(), sess.UserID); err == nil {
					connectedAccounts = len(accs)
				}
			} else if s.dbxDB != nil {
				_ = s.dbxDB.QueryRow(r.Context(), `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, sess.UserID).Scan(&connectedAccounts)
			}
			var storageUsedBytes int64
			if s.dbxDB != nil {
				_ = s.dbxDB.QueryRow(r.Context(), `SELECT COALESCE(storage_used_bytes, 0) FROM users WHERE id = $1`, sess.UserID).Scan(&storageUsedBytes)
			}
			resp["entitlements"] = &billing.UserEntitlements{
				DeploymentMode:         mode,
				BillingEnabled:         false,
				ConnectedAccountsCount: connectedAccounts,
				StorageUsedBytes:       storageUsedBytes,
				Buckets:                []billing.CreditBucket{},
			}
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	ent, err := s.billingSvc.GetEntitlements(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	gwCfg, _ := s.billingSvc.GetPaymentGatewayConfig(r.Context())
	scfg, _ := s.billingSvc.GetStripeConfig(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"entitlements":           ent,
		"payment_providers":      gwCfg.EnabledProviders(),
		"stripe_enabled":         scfg.Enabled && strings.TrimSpace(scfg.SecretKey) != "",
		"stripe_publishable_key": scfg.PublishableKey,
	})
}

func (s *Server) handlePublicCatalogPlans(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	pol := s.loadSitePolicy(r)
	if !pol.BillingEnabled || s.billingSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{"plans": []billing.Plan{}})
		return
	}
	plans, err := s.billingSvc.ListPlans(r.Context(), false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range plans {
		plans[i].ActiveSubscribers = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

func (s *Server) handleListPublicPlans(w http.ResponseWriter, r *http.Request) {
	if s.billingSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{"plans": []billing.Plan{}})
		return
	}
	plans, err := s.billingSvc.ListPlans(r.Context(), false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

func (s *Server) handleListPublicPackages(w http.ResponseWriter, r *http.Request) {
	if s.billingSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{"packages": []billing.CreditPackage{}})
		return
	}
	pkgs, err := s.billingSvc.ListCreditPackages(r.Context(), false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": pkgs})
}

func (s *Server) handleListMyLedger(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.billingSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{"entries": []billing.CreditLedgerEntry{}})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	entries, err := s.billingSvc.ListLedger(r.Context(), sess.UserID, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleListMyOrders(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	orders, err := s.billingSvc.ListUserOrders(r.Context(), sess.UserID, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": orders})
}

func (s *Server) handleGetMyOrderReceipt(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	orderNo := chi.URLParam(r, "order_no")
	order, err := s.billingSvc.GetUserOrderForReceipt(r.Context(), sess.UserID, orderNo)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	htmlBody := billing.RenderOrderReceiptHTML(order, sess.Email)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", SandboxMediaCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(htmlBody))
}

func (s *Server) handlePreviewPlanChange(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		TargetPlanID string `json:"target_plan_id"`
		BillingCycle string `json:"billing_cycle"`
		Currency     string `json:"currency"`
		Provider     string `json:"provider"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(body.Currency))
	if currency == "" && strings.EqualFold(strings.TrimSpace(body.Provider), "stripe") {
		currency = "USD"
	}
	if currency == "" {
		currency = "CNY"
	}
	if currency != "CNY" && currency != "USD" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "unsupported currency (expected CNY or USD)", nil)
		return
	}
	preview, err := s.billingSvc.PreviewPlanChangeWithCurrency(r.Context(), sess.UserID, body.TargetPlanID, body.BillingCycle, currency)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": preview})
}

func (s *Server) handleScheduleDowngrade(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		TargetPlanID string `json:"target_plan_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	sub, err := s.billingSvc.ScheduleDowngrade(r.Context(), sess.UserID, body.TargetPlanID)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "billing.plan.downgrade_schedule", "user", sess.UserID.String(), "success", map[string]any{"target_plan_id": body.TargetPlanID})
	writeJSON(w, http.StatusOK, map[string]any{"subscription": sub})
}

func (s *Server) handleCancelScheduledDowngrade(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	sub, err := s.billingSvc.CancelScheduledDowngrade(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "billing.plan.downgrade_cancel", "user", sess.UserID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"subscription": sub})
}

func (s *Server) handleCreateStripeCheckout(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var req billing.StripeCheckoutRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	if strings.TrimSpace(req.UserEmail) == "" {
		req.UserEmail = sess.Email
	}
	res, err := s.billingSvc.CreateStripeCheckoutSession(r.Context(), sess.UserID, req)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeAPIError(w, http.StatusBadRequest, "PAYMENT_FAILED", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleCreateStripePortal(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		ReturnURL string `json:"return_url"`
	}
	_ = decodeJSON(r, &body)
	res, err := s.billingSvc.CreateStripePortalSession(r.Context(), sess.UserID, body.ReturnURL)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeAPIError(w, http.StatusBadRequest, "PAYMENT_FAILED", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	if s.billingSvc == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	payload, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.billingSvc.HandleStripeWebhook(r.Context(), payload, r.Header.Get("Stripe-Signature")); err != nil {
		ip := clientIPFromRequest(r)
		if s.logger != nil {
			s.logger.Warn("stripe webhook rejected", "ip", ip, "err", err)
		}
		s.recordAuditWithActor(r, nil, "", "billing.webhook.invalid", "payment_webhook", "stripe", "failure", map[string]any{
			"provider": "stripe",
			"ip":       ip,
			"reason":   err.Error(),
		})
		writeErr(w, http.StatusBadRequest, "invalid webhook")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true})
}

func (s *Server) handleCreatePaymentOrder(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var req billing.CreateOrderRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	order, err := s.billingSvc.CreatePaymentOrder(r.Context(), sess.UserID, req)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeAPIError(w, http.StatusBadRequest, "PAYMENT_FAILED", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"order": order})
}

func (s *Server) handleGetMyPaymentOrder(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	orderNo := chi.URLParam(r, "order_no")
	order, err := s.billingSvc.GetPaymentOrder(r.Context(), sess.UserID, orderNo)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": order})
}

func (s *Server) handleRedeemCode(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	res, err := s.billingSvc.RedeemCode(r.Context(), sess.UserID, body.Code)
	if err != nil {
		s.recordAudit(r, "billing.redeem", "user", sess.UserID.String(), "failure", map[string]any{
			"reason": err.Error(),
		})
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "billing.redeem", "user", sess.UserID.String(), "success", map[string]any{"reward_type": res.RewardType})
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handlePaymentCallback(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "provider")))
	if s.billingSvc == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := s.billingSvc.HandlePaymentCallback(r.Context(), provider, r); err != nil {
		ip := clientIPFromRequest(r)
		if s.logger != nil {
			s.logger.Warn("payment callback rejected", "provider", provider, "ip", ip, "err", err)
		}
		s.recordAuditWithActor(r, nil, "", "billing.webhook.invalid", "payment_webhook", provider, "failure", map[string]any{
			"provider": provider,
			"ip":       ip,
			"reason":   err.Error(),
		})
		if provider == "wxpay" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"code": "FAIL", "message": "verification failed"})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("fail"))
		return
	}
	switch provider {
	case "wxpay":
		writeJSON(w, http.StatusOK, map[string]string{"code": "SUCCESS", "message": "OK"})
	default:
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("success"))
	}
}

// ============================================================
// Admin Console Endpoints (/api/v1/admin/*)
// ============================================================

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if s.billingSvc == nil {
		writeJSON(w, http.StatusOK, &billing.AdminOverview{DeploymentMode: s.deploymentMode(), Trend: []billing.AdminOverviewDay{}})
		return
	}
	ov, err := s.billingSvc.GetAdminOverview(r.Context(), days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleAdminStorageStats(w http.ResponseWriter, r *http.Request) {
	var dedup storage.DedupStats
	if s.dedupStore != nil {
		if st, err := s.dedupStore.Stats(r.Context()); err == nil && st != nil {
			dedup = *st
		}
	}
	var threshold int64
	if s.billingSvc != nil {
		threshold = s.billingSvc.OnDemandThresholdBytes()
	}
	if s.settingsSt != nil {
		if stCfg, err := s.settingsSt.ResolveObjectStorageConfig(r.Context(), s.objectStorageSeed()); err == nil {
			threshold = stCfg.OnDemandThresholdBytes
		}
	}
	var sysStatus any
	if s.opsSvc != nil {
		sysStatus = s.opsSvc.CollectSystemStatus(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dedup":                    dedup,
		"ondemand_threshold_bytes": threshold,
		"system_status":            sysStatus,
	})
}

func (s *Server) handleAdminTriggerGC(w http.ResponseWriter, r *http.Request) {
	if s.queueCli == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "queue unavailable", nil)
		return
	}
	if err := s.queueCli.EnqueueMaintenanceGC(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.infra.gc", "system", "maintenance_gc", "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type SitePolicy struct {
	OpenRegistration            bool   `json:"open_registration"`
	RequireEmailVerify          bool   `json:"require_email_verify"`
	EmergencyReadOnly           bool   `json:"emergency_read_only"`
	OutboundSMTPPaused          bool   `json:"outbound_smtp_paused"`
	MCPDisabled                 bool   `json:"mcp_disabled"`
	AIDisabled                  bool   `json:"ai_disabled"`
	InviteAndOIDCRegisterPaused bool   `json:"invite_and_oidc_register_paused"`
	MaintenanceBanner           string `json:"maintenance_banner"`
	DeploymentMode              string `json:"deployment_mode"`
	BillingEnabled              bool   `json:"billing_enabled"`
	TurnstileConfigured         bool   `json:"turnstile_configured"`
	SystemSMTPConfigured        bool   `json:"system_smtp_configured"`
	SentryConfigured            bool   `json:"sentry_configured"`
	OIDCEnabled                 bool   `json:"oidc_enabled"`
	OIDCAutoRegister            bool   `json:"oidc_auto_register"`
	IDLEActiveWindowMinutes     int    `json:"idle_active_window_minutes"`
}

type storedSitePolicyConfig struct {
	BillingEnabled              *bool   `json:"billing_enabled"`
	OpenRegistration            *bool   `json:"open_registration"`
	RequireEmailVerify          *bool   `json:"require_email_verify"`
	EmergencyReadOnly           *bool   `json:"emergency_read_only"`
	OutboundSMTPPaused          *bool   `json:"outbound_smtp_paused"`
	MCPDisabled                 *bool   `json:"mcp_disabled"`
	AIDisabled                  *bool   `json:"ai_disabled"`
	InviteAndOIDCRegisterPaused *bool   `json:"invite_and_oidc_register_paused"`
	MaintenanceBanner           *string `json:"maintenance_banner"`
}

const (
	sitePolicySettingsKey    = "site_policy_config"
	maxMaintenanceBannerRune = 500
)

func sanitizeMaintenanceBanner(raw string) string {
	s := strings.TrimSpace(raw)
	if utf8.RuneCountInString(s) > maxMaintenanceBannerRune {
		s = string([]rune(s)[:maxMaintenanceBannerRune])
	}
	return s
}

func (s *Server) hasSystemSMTPConfigured(r *http.Request) bool {
	if s == nil {
		return false
	}
	if s.authSvc != nil {
		return s.authSvc.HasSystemSMTP(r.Context())
	}
	if s.settingsSt != nil {
		return s.settingsSt.HasSystemSMTP(r.Context())
	}
	return false
}

func (s *Server) loadSitePolicy(r *http.Request) SitePolicy {
	pol := SitePolicy{
		DeploymentMode:          "self_hosted",
		IDLEActiveWindowMinutes: 30,
	}
	if s == nil {
		return pol
	}
	hasSMTP := s.hasSystemSMTPConfigured(r)
	pol.SystemSMTPConfigured = hasSMTP
	if s.authSvc != nil {
		if cfg := s.authSvc.Config(); cfg != nil {
			pol.DeploymentMode = cfg.DeploymentMode
			pol.BillingEnabled = cfg.IsBillingEnabled()
			pol.OpenRegistration = cfg.IsCloud()
			pol.RequireEmailVerify = cfg.IsCloud() && hasSMTP
			pol.TurnstileConfigured = cfg.TurnstileSiteKey != "" && cfg.TurnstileSecretKey != ""
			pol.SentryConfigured = cfg.SentryDSN != ""
			pol.OIDCEnabled = cfg.OIDCEnabled
			pol.OIDCAutoRegister = cfg.OIDCAutoRegister
			pol.IDLEActiveWindowMinutes = cfg.IDLEActiveWindowMinutes
		}
	}
	if s.settingsSt != nil {
		var seedSite, seedSec string
		if s.authSvc != nil && s.authSvc.Config() != nil {
			seedSite = s.authSvc.Config().TurnstileSiteKey
			seedSec = s.authSvc.Config().TurnstileSecretKey
		}
		if oidcCfg, err := s.settingsSt.ResolveOIDCConfig(r.Context(), s.oidcSeed()); err == nil {
			pol.OIDCEnabled = oidcCfg.Enabled && oidcCfg.IssuerURL != "" && oidcCfg.ClientID != "" && oidcCfg.SecretSet
			pol.OIDCAutoRegister = oidcCfg.AutoRegister
		}
		if tsCfg, err := s.settingsSt.ResolveTurnstileConfig(r.Context(), seedSite, seedSec); err == nil {
			pol.TurnstileConfigured = tsCfg.SiteKey != "" && tsCfg.SecretSet
		}
		if obsCfg, err := s.settingsSt.ResolveObservabilityConfig(r.Context(), s.observabilitySeed()); err == nil {
			pol.SentryConfigured = obsCfg.SentryConfigured
			pol.IDLEActiveWindowMinutes = obsCfg.IDLEActiveWindowMinutes
		}
		raw, ok, err := s.settingsSt.Get(r.Context(), sitePolicySettingsKey)
		if err != nil {
			// Fail closed when database read fails and no last-known-good snapshot exists in settings cache.
			pol.BillingEnabled = true
			pol.EmergencyReadOnly = true
			pol.OutboundSMTPPaused = true
			pol.MCPDisabled = true
			pol.AIDisabled = true
			pol.InviteAndOIDCRegisterPaused = true
		} else if ok && raw != "" {
			var stored storedSitePolicyConfig
			if json.Unmarshal([]byte(raw), &stored) == nil {
				if stored.BillingEnabled != nil {
					pol.BillingEnabled = *stored.BillingEnabled
				}
				if stored.OpenRegistration != nil {
					pol.OpenRegistration = *stored.OpenRegistration
				}
				if stored.RequireEmailVerify != nil {
					pol.RequireEmailVerify = *stored.RequireEmailVerify
				}
				if stored.EmergencyReadOnly != nil {
					pol.EmergencyReadOnly = *stored.EmergencyReadOnly
				}
				if stored.OutboundSMTPPaused != nil {
					pol.OutboundSMTPPaused = *stored.OutboundSMTPPaused
				}
				if stored.MCPDisabled != nil {
					pol.MCPDisabled = *stored.MCPDisabled
				}
				if stored.AIDisabled != nil {
					pol.AIDisabled = *stored.AIDisabled
				}
				if stored.InviteAndOIDCRegisterPaused != nil {
					pol.InviteAndOIDCRegisterPaused = *stored.InviteAndOIDCRegisterPaused
				}
				if stored.MaintenanceBanner != nil {
					pol.MaintenanceBanner = sanitizeMaintenanceBanner(*stored.MaintenanceBanner)
				}
			}
		}
	}
	return pol
}

func (s *Server) handleAdminGetSitePolicy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"policy": s.loadSitePolicy(r)})
}

func (s *Server) handleAdminSaveSitePolicy(w http.ResponseWriter, r *http.Request) {
	var body storedSitePolicyConfig
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	merged := s.loadSitePolicy(r)
	if body.BillingEnabled != nil {
		merged.BillingEnabled = *body.BillingEnabled
	}
	if body.OpenRegistration != nil {
		merged.OpenRegistration = *body.OpenRegistration
	}
	if body.RequireEmailVerify != nil {
		merged.RequireEmailVerify = *body.RequireEmailVerify
	}
	if body.EmergencyReadOnly != nil {
		merged.EmergencyReadOnly = *body.EmergencyReadOnly
	}
	if body.OutboundSMTPPaused != nil {
		merged.OutboundSMTPPaused = *body.OutboundSMTPPaused
	}
	if body.MCPDisabled != nil {
		merged.MCPDisabled = *body.MCPDisabled
	}
	if body.AIDisabled != nil {
		merged.AIDisabled = *body.AIDisabled
	}
	if body.InviteAndOIDCRegisterPaused != nil {
		merged.InviteAndOIDCRegisterPaused = *body.InviteAndOIDCRegisterPaused
	}
	if body.MaintenanceBanner != nil {
		merged.MaintenanceBanner = sanitizeMaintenanceBanner(*body.MaintenanceBanner)
	}

	if merged.RequireEmailVerify && !s.hasSystemSMTPConfigured(r) {
		writeAPIError(w, http.StatusBadRequest, "SMTP_REQUIRED", "system transactional SMTP must be configured before requiring email verification", nil)
		return
	}

	persisted := map[string]any{
		"billing_enabled":                 merged.BillingEnabled,
		"open_registration":               merged.OpenRegistration,
		"require_email_verify":            merged.RequireEmailVerify,
		"emergency_read_only":             merged.EmergencyReadOnly,
		"outbound_smtp_paused":            merged.OutboundSMTPPaused,
		"mcp_disabled":                    merged.MCPDisabled,
		"ai_disabled":                     merged.AIDisabled,
		"invite_and_oidc_register_paused": merged.InviteAndOIDCRegisterPaused,
		"maintenance_banner":              merged.MaintenanceBanner,
	}
	raw, _ := json.Marshal(persisted)
	if err := s.settingsSt.Set(r.Context(), sitePolicySettingsKey, string(raw), false); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.site_policy.update", "system", "site_policy", "success", map[string]any{
		"billing_enabled":                 merged.BillingEnabled,
		"open_registration":               merged.OpenRegistration,
		"require_email_verify":            merged.RequireEmailVerify,
		"emergency_read_only":             merged.EmergencyReadOnly,
		"outbound_smtp_paused":            merged.OutboundSMTPPaused,
		"mcp_disabled":                    merged.MCPDisabled,
		"ai_disabled":                     merged.AIDisabled,
		"invite_and_oidc_register_paused": merged.InviteAndOIDCRegisterPaused,
		"has_maintenance_banner":          merged.MaintenanceBanner != "",
	})
	writeJSON(w, http.StatusOK, map[string]any{"policy": s.loadSitePolicy(r)})
}

func (s *Server) handleAdminListPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.billingSvc.ListPlans(r.Context(), true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

func (s *Server) handleAdminUpsertPlan(w http.ResponseWriter, r *http.Request) {
	var p billing.Plan
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	saved, err := s.billingSvc.UpsertPlan(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.plan.upsert", "plan", saved.ID, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"plan": saved})
}

func (s *Server) handleAdminListPackages(w http.ResponseWriter, r *http.Request) {
	pkgs, err := s.billingSvc.ListCreditPackages(r.Context(), true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": pkgs})
}

func (s *Server) handleAdminUpsertPackage(w http.ResponseWriter, r *http.Request) {
	var p billing.CreditPackage
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	saved, err := s.billingSvc.UpsertCreditPackage(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.package.upsert", "credit_package", saved.ID, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"package": saved})
}

func (s *Server) handleAdminListModelPricing(w http.ResponseWriter, r *http.Request) {
	models, err := s.billingSvc.ListModelPricing(r.Context(), false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) handleAdminUpsertModelPricing(w http.ResponseWriter, r *http.Request) {
	var p billing.AIModelPricing
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	saved, err := s.billingSvc.UpsertModelPricing(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai_pricing.upsert", "ai_model_pricing", saved.ModelID, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"model": saved})
}

func (s *Server) handleAdminDeleteModelPricing(w http.ResponseWriter, r *http.Request) {
	rawModelID := chi.URLParam(r, "model_id")
	if rawModelID == "" {
		rawModelID = chi.URLParam(r, "*")
	}
	if decoded, err := url.PathUnescape(rawModelID); err == nil {
		rawModelID = decoded
	}
	modelID := strings.TrimSpace(rawModelID)
	if modelID == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "model_id is required", nil)
		return
	}
	if err := s.billingSvc.DeleteModelPricing(r.Context(), modelID); err != nil {
		s.recordAudit(r, "admin.ai_pricing.delete", "ai_model_pricing", modelID, "failure", map[string]any{"reason": err.Error()})
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai_pricing.delete", "ai_model_pricing", modelID, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListOrders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	searchQuery := strings.TrimSpace(q.Get("q"))
	if searchQuery == "" {
		searchQuery = strings.TrimSpace(q.Get("query"))
	}
	status := strings.TrimSpace(q.Get("status"))
	if strings.EqualFold(status, "all") {
		status = ""
	}
	provider := strings.ToLower(strings.TrimSpace(q.Get("provider")))
	if provider == "all" {
		provider = ""
	}
	orders, total, err := s.billingSvc.ListAdminOrdersPaginated(r.Context(), billing.AdminOrderFilter{
		Status:   status,
		Provider: provider,
		Query:    searchQuery,
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"orders": orders,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (s *Server) handleAdminFulfillOrder(w http.ResponseWriter, r *http.Request) {
	orderNo := chi.URLParam(r, "order_no")
	var body struct {
		ProviderTradeNo string `json:"provider_trade_no"`
	}
	_ = decodeJSON(r, &body)
	if err := s.billingSvc.FulfillOrder(r.Context(), orderNo, body.ProviderTradeNo, -1, "admin_manual"); err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.order.fulfill", "payment_order", orderNo, "success", map[string]any{"provider_trade_no": body.ProviderTradeNo})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminRefundOrder(w http.ResponseWriter, r *http.Request) {
	orderNo := chi.URLParam(r, "order_no")
	var body struct {
		Reason string `json:"reason"`
		Force  bool   `json:"force"`
	}
	_ = decodeJSON(r, &body)
	order, err := s.billingSvc.AdminRefundOrderWithOptions(r.Context(), orderNo, body.Reason, billing.RefundOrderOptions{
		Force: body.Force,
	})
	if err != nil {
		s.recordAudit(r, "admin.order.refund", "payment_order", orderNo, "failure", map[string]any{
			"reason": strings.TrimSpace(body.Reason),
			"force":  body.Force,
			"error":  err.Error(),
		})
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.order.refund", "payment_order", orderNo, "success", map[string]any{
		"reason": strings.TrimSpace(body.Reason),
		"force":  body.Force,
	})
	writeJSON(w, http.StatusOK, map[string]any{"order": order})
}

func (s *Server) handleAdminGetPaymentConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.billingSvc.GetMaskedPaymentGatewayConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleAdminSavePaymentConfig(w http.ResponseWriter, r *http.Request) {
	var cfg billing.PaymentGatewayConfig
	if err := decodeJSON(r, &cfg); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	saved, err := s.billingSvc.SavePaymentGatewayConfig(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.payments.config.update", "system", "payment_gateways", "success", map[string]any{
		"epay_enabled":   saved.EPay.Enabled,
		"alipay_enabled": saved.Alipay.Enabled,
		"wxpay_enabled":  saved.WxPay.Enabled,
		"stripe_enabled": saved.Stripe.Enabled,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": saved})
}

func (s *Server) handleAdminListRedeemCodes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	searchQuery := strings.TrimSpace(q.Get("q"))
	if searchQuery == "" {
		searchQuery = strings.TrimSpace(q.Get("query"))
	}
	rewardType := strings.ToLower(strings.TrimSpace(q.Get("reward_type")))
	if rewardType == "all" {
		rewardType = ""
	}
	switch rewardType {
	case "", "credits", "plan_days":
	default:
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid reward_type filter", nil)
		return
	}
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	if status == "all" {
		status = ""
	}
	switch status {
	case "", "active", "exhausted", "expired", "revoked":
	default:
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid status filter", nil)
		return
	}
	codes, total, err := s.billingSvc.ListRedeemCodesPaginated(r.Context(), billing.RedeemCodeFilter{
		Query:      searchQuery,
		BatchLabel: strings.TrimSpace(q.Get("batch_label")),
		RewardType: rewardType,
		Status:     status,
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"codes":  codes,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (s *Server) handleAdminListRedeemCodeUsages(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid code id", nil)
		return
	}
	records, err := s.billingSvc.ListRedeemCodeUsages(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	type redeemUsageDTO struct {
		ID string `json:"id"`
		billing.RedeemCodeUsageRecord
	}
	usages := make([]redeemUsageDTO, 0, len(records))
	for _, item := range records {
		usages = append(usages, redeemUsageDTO{
			ID:                    item.CodeID.String() + ":" + item.UserID.String(),
			RedeemCodeUsageRecord: item,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"usages": usages})
}

func (s *Server) handleAdminGenerateRedeemCodes(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var req billing.GenerateRedeemRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	items, err := s.billingSvc.GenerateRedeemCodes(r.Context(), sess.UserID, req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.redeem.generate", "redeem_code", sess.UserID.String(), "success", map[string]any{
		"count":       len(items),
		"reward_type": req.RewardType,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"codes": items})
}

func (s *Server) handleAdminRevokeRedeemCode(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid code id", nil)
		return
	}
	if err := s.billingSvc.RevokeRedeemCode(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.redeem.revoke", "redeem_code", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminAdjustUserCredits(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid user id", nil)
		return
	}
	var body struct {
		DeltaCredits int64  `json:"delta_credits"`
		Pool         string `json:"pool"` // "paid" | "bonus"
		Reason       string `json:"reason"`
		ExpiresDays  int    `json:"expires_days"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	var exp *time.Time
	if body.Pool == "bonus" && body.ExpiresDays > 0 {
		t := time.Now().UTC().Add(time.Duration(body.ExpiresDays) * 24 * time.Hour)
		exp = &t
	}
	balanceAfter, err := s.billingSvc.GrantCredits(
		r.Context(),
		targetID,
		body.DeltaCredits,
		body.Pool,
		"admin_adjust",
		strings.TrimSpace(body.Reason),
		"admin_adjust:"+uuid.NewString(),
		exp,
		map[string]any{"note": strings.TrimSpace(body.Reason)},
	)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.user.credits_adjust", "user", targetID.String(), "success", map[string]any{
		"delta_credits": body.DeltaCredits,
		"pool":          body.Pool,
		"balance_after": balanceAfter,
		"reason":        strings.TrimSpace(body.Reason),
	})
	writeJSON(w, http.StatusOK, map[string]any{"balance_after": balanceAfter})
}

func (s *Server) handleAdminSetUserPlan(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid user id", nil)
		return
	}
	var body struct {
		PlanID       string `json:"plan_id"`
		DurationDays int    `json:"duration_days"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	if err := s.billingSvc.SetUserPlan(r.Context(), targetID, body.PlanID, body.DurationDays, "admin_plan:"+uuid.NewString()); err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.user.plan_change", "user", targetID.String(), "success", map[string]any{
		"plan_id":       body.PlanID,
		"duration_days": body.DurationDays,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminUserLedger(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid user id", nil)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	entries, err := s.billingSvc.ListLedger(r.Context(), targetID, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"limit":   limit,
		"offset":  offset,
	})
}
