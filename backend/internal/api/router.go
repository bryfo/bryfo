package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/ai/catalog"
	"bryfo/internal/auth"
	"bryfo/internal/billing"
	"bryfo/internal/dbx"
	"bryfo/internal/extras"
	"bryfo/internal/i18n"
	"bryfo/internal/mail"
	"bryfo/internal/mailserver"
	mcpserver "bryfo/internal/mcp"
	"bryfo/internal/ops"
	"bryfo/internal/queue"
	"bryfo/internal/settings"
	"bryfo/internal/sse"
	"bryfo/internal/storage"
	"bryfo/internal/tools"

	sentry "github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	authSvc        *auth.Service
	mailSvc        *mail.Service
	extSvc         *extras.Service
	bimiSvc        *extras.BIMIService
	pushSvc        *extras.PushService
	aiSvc          *ai.Service
	toolSvc        *tools.Service
	settingsSt     *settings.Store
	queueCli       queue.Dispatcher
	sseHub         *sse.Hub
	opsSvc         *ops.Service
	billingSvc     *billing.Service
	mailserverSvc  *mailserver.Service
	dedupStore     *storage.DedupStore
	blobs          storage.Store
	dbPool         *pgxpool.Pool
	dbxDB          dbx.DB
	rdb            *redis.Client
	isShuttingDown func() bool
	localShutdown  func()
	webDistDir     string
	logger         *slog.Logger

	ipBlockAuditMu    sync.Mutex
	ipBlockAuditDedup map[string]time.Time
	idorScanMu        sync.Mutex
	idorScanWindows   map[string]*idorActorWindow
}

// WithLocalShutdown registers a loopback-authenticated graceful shutdown hook
// used by the desktop sidecar in DEPLOYMENT_MODE=local.
func WithLocalShutdown(fn func()) RouterOption {
	return func(s *Server) {
		s.localShutdown = fn
	}
}

func (s *Server) isLocalMode() bool {
	return s != nil && s.authSvc != nil && s.authSvc.Config() != nil && s.authSvc.Config().IsLocal()
}

func (s *Server) withAdminStepUp(next http.Handler) http.Handler {
	if s != nil && s.authSvc != nil {
		return s.requireStepUp(next)
	}
	return next
}

func (s *Server) effectiveRedis() *redis.Client {
	if s == nil {
		return nil
	}
	if s.rdb != nil {
		return s.rdb
	}
	if s.authSvc != nil {
		return s.authSvc.Redis()
	}
	return nil
}

func NewRouter(
	authSvc *auth.Service,
	mailSvc *mail.Service,
	extSvc *extras.Service,
	bimiSvc *extras.BIMIService,
	pushSvc *extras.PushService,
	aiSvc *ai.Service,
	toolSvc *tools.Service,
	settingsSt *settings.Store,
	queueCli queue.Dispatcher,
	sseHub *sse.Hub,
	webDistDir string,
	logger *slog.Logger,
	opts ...RouterOption,
) http.Handler {
	s := &Server{
		authSvc:    authSvc,
		mailSvc:    mailSvc,
		extSvc:     extSvc,
		bimiSvc:    bimiSvc,
		pushSvc:    pushSvc,
		aiSvc:      aiSvc,
		toolSvc:    toolSvc,
		settingsSt: settingsSt,
		queueCli:   queueCli,
		sseHub:     sseHub,
		webDistDir: webDistDir,
		logger:     logger,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.mailSvc != nil && s.billingSvc != nil {
		s.mailSvc.SetOnEmailSent(func(ctx context.Context, userID uuid.UUID) {
			_ = s.billingSvc.RecordEmailSent(ctx, userID)
		})
	}

	var trustedProxies []string
	appPublicURL := ""
	if authSvc != nil && authSvc.Config() != nil {
		trustedProxies = authSvc.Config().TrustedProxies
		appPublicURL = authSvc.Config().AppPublicURL
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(SecurityHeadersMiddleware)
	webBuild, webSince := loadWebBuildMeta(s.webDistDir)
	r.Use(WebBuildHeadersMiddleware(webBuild, webSince))
	r.Use(TrustedRealIPMiddleware(trustedProxies))
	r.Use(ClientMetaMiddleware)
	r.Use(s.IPBlocklistMiddleware)
	r.Use(s.accessLogAndIDORMiddleware(logger))
	r.Use(LocaleMiddleware)
	r.Use(middleware.Recoverer)
	sentryMiddleware := sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle
	r.Use(func(next http.Handler) http.Handler {
		withSentry := sentryMiddleware(next)
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if sentry.CurrentHub().Client() != nil {
				withSentry.ServeHTTP(w, req)
				return
			}
			next.ServeHTTP(w, req)
		})
	})
	if s.opsSvc != nil {
		r.Use(s.opsSvc.HTTPMiddleware)
	}
	r.Use(CSRFMiddleware(appPublicURL))
	r.Use(JSONBodyLimitMiddleware(MaxJSONBodyBytes))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	r.Get("/robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})
	s.registerOpsRoutes(r)

	// Streamable HTTP MCP 服务端点（Bearer Token 鉴权 + 套餐权限门禁 + 紧急熔断守卫）
	var mcpGuard mcpserver.MCPAccessChecker
	if s.billingSvc != nil {
		mcpGuard = s.billingSvc
		if toolSvc != nil {
			toolSvc.SetMCPAccessChecker(s.billingSvc.CheckMCPAllowed)
		}
	}
	mcpHandler := s.mcpEndpointGuardMiddleware(mcpserver.NewHTTPHandlerWithGuard(authSvc, toolSvc, mcpGuard, logger))
	r.Handle("/mcp", mcpHandler)
	r.Handle("/mcp/*", mcpHandler)

	var extraPublicCORS []string
	if authSvc != nil && authSvc.Config() != nil {
		extraPublicCORS = authSvc.Config().PublicCORSOrigins
	}

	r.Route("/api/v1", func(r chi.Router) {
		// 公开认证、Cloud 开放注册/找回密码与 OIDC 回调接口
		r.Group(func(r chi.Router) {
			r.Use(s.publicAuthRateLimitMiddleware)
			r.Use(s.publicWriteKillSwitchMiddleware)
			publicCORS := PublicCatalogCORSMiddleware(appPublicURL, extraPublicCORS...)
			r.With(publicCORS).Get("/auth/providers", s.handleAuthProviders)
			r.With(publicCORS).Options("/auth/providers", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			r.With(publicCORS).Get("/public/plans", s.handlePublicCatalogPlans)
			r.With(publicCORS).Options("/public/plans", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			r.Post("/auth/login", s.handleLogin)
			r.Post("/auth/register", s.handleRegister)
			r.Post("/auth/logout", s.handleLogout)
			s.registerPublicCloudAuthRoutes(r)
			r.Get("/auth/oidc/start", s.handleOIDCStart)
			r.Get("/auth/oidc/callback", s.handleOIDCCallback)
			r.Post("/auth/oidc/totp", s.handleOIDCTOTP)
			r.Post("/auth/desktop/exchange", s.handleDesktopOIDCExchange)
			r.Post("/auth/local/bootstrap", s.handleLocalBootstrap)
			r.Post("/auth/local/shutdown", s.handleLocalShutdown)
			s.registerPublicPasskeyRoutes(r)
		})

		// 邮箱 XOAUTH2 回调（通过一次性 Redis state 绑定 user_id）
		r.Get("/accounts/oauth/{provider}/callback", s.handleMailOAuthCallback)

		// 支付渠道服务端异步通知（签名 + 实付金额双校验）
		s.registerPublicPaymentRoutes(r)

		// 需登录接口
		r.Group(func(r chi.Router) {
			// Ensure Cache-Control: no-store is present on mailserver paths even if auth/rate-limit rejects early.
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if strings.HasPrefix(req.URL.Path, "/api/v1/mailserver") || strings.HasPrefix(req.URL.Path, "/api/v1/admin/mailserver") {
						w.Header().Set("Cache-Control", "no-store")
					}
					next.ServeHTTP(w, req)
				})
			})
			r.Use(s.authSvc.RequireAuth)
			r.Use(s.activityTrackingMiddleware)
			r.Use(s.authenticatedKillSwitchMiddleware)
			r.Use(s.routeRateLimitMiddleware)

			r.Get("/auth/me", s.handleMe)
			r.Post("/auth/totp/setup", s.handleTOTPSetup)
			r.Post("/auth/totp/enable", s.handleTOTPEnable)
			r.Post("/auth/totp/disable", s.handleTOTPDisable)
			s.registerPrivacyUserRoutes(r)
			s.registerGDPRRoutes(r)
			s.registerSecurityRoutes(r)
			s.registerCommercialUserRoutes(r)
			s.registerMailServerUserRoutes(r)

			r.Get("/events", s.handleEvents)

			// 管理员接口（邀请码、用户、AI 配置与可变维度 Embedding 重建、商业与运维管理）
			r.Route("/admin", func(r chi.Router) {
				r.Use(s.authSvc.RequireAdmin)
				r.Get("/invites", s.handleListInvites)
				r.With(s.withAdminStepUp).Post("/invites", s.handleCreateInvite)
				r.With(s.withAdminStepUp).Delete("/invites/{id}", s.handleRevokeInvite)
				r.Get("/users", s.handleListUsers)
				r.With(s.withAdminStepUp).Post("/users", s.handleAdminCreateUser)
				s.registerSecurityAdminRoutes(r)
				r.Get("/ai/config", s.handleGetAIConfig)
				r.With(s.withAdminStepUp).Patch("/ai/config", s.handleUpdateAIConfig)
				r.With(s.withAdminStepUp).Post("/ai/models/probe", s.handleProbeAIModels)
				r.With(s.withAdminStepUp).Post("/ai/jev/probe", s.handleProbeJev)
				r.Get("/ai/models/lookup", s.handleLookupAIModel)
				r.With(s.withAdminStepUp).Post("/ai/classify", s.handleAdminClassifyHistory)
				r.Get("/ai/embeddings", s.handleListEmbeddingModels)
				r.With(s.withAdminStepUp).Post("/ai/embeddings/reindex", s.handleReindexEmbeddings)
				r.With(s.withAdminStepUp).Delete("/ai/embeddings/{id}", s.handleDeleteEmbeddingModel)
				s.registerOpsAdminRoutes(r)
				s.registerPrivacyRoutes(r)
				s.registerCommercialAdminRoutes(r)
				s.registerMailServerAdminRoutes(r)
			})

			// 邮箱连接与 XOAUTH2
			r.Get("/accounts/presets", s.handlePresets)
			r.Get("/accounts/oauth/providers", s.handleMailOAuthProviders)
			r.Get("/accounts/oauth/{provider}/start", s.handleMailOAuthStart)
			r.Get("/accounts", s.handleListAccounts)
			r.Post("/accounts", s.handleAddAccount)
			r.Patch("/accounts/{id}", s.handleUpdateAccount)
			r.Delete("/accounts/{id}", s.handleDeleteAccount)
			r.Post("/accounts/{id}/sync", s.handleSyncAccount)
			r.Post("/accounts/{id}/backfill", s.handleBackfillAccount)

			// 文件夹与未读统计
			r.Get("/folders", s.handleListFolders)
			r.Get("/unread", s.handleUnreadSummary)

			// 统一收件箱、线程、Snooze、标签与私密笔记
			r.Get("/threads", s.handleListThreads)
			r.Get("/threads/{id}", s.handleGetThread)
			r.Patch("/threads/batch", s.handleBatchUpdateThreads)
			r.Post("/threads/{id}/snooze", s.handleSnoozeThread)
			r.Post("/threads/{id}/labels/{label_id}", s.handleAddThreadLabel)
			r.Delete("/threads/{id}/labels/{label_id}", s.handleRemoveThreadLabel)
			r.Get("/threads/{id}/notes", s.handleListThreadNotes)
			r.Post("/threads/{id}/notes", s.handleCreateNote)
			r.Patch("/notes/{id}", s.handleUpdateNote)
			r.Delete("/notes/{id}", s.handleDeleteNote)

			// 草稿、定时发信、发信与附件
			r.Get("/drafts", s.handleListDrafts)
			r.Post("/drafts", s.handleCreateDraft)
			r.Patch("/drafts/{id}", s.handleUpdateDraft)
			r.Delete("/drafts/{id}", s.handleDeleteDraft)
			r.Get("/messages/scheduled", s.handleListScheduled)
			r.Post("/messages/send", s.handleSendEmail)
			r.Post("/messages/{id}/cancel-schedule", s.handleCancelScheduled)
			r.Post("/attachments", s.handleUploadAttachment)
			r.Get("/attachments/{id}", s.handleDownloadAttachment)

			// 标签与邮件模板
			r.Get("/labels", s.handleListLabels)
			r.Post("/labels", s.handleCreateLabel)
			r.Delete("/labels/{id}", s.handleDeleteLabel)
			r.Get("/templates", s.handleListTemplates)
			r.Post("/templates", s.handleCreateTemplate)
			r.Patch("/templates/{id}", s.handleUpdateTemplate)
			r.Delete("/templates/{id}", s.handleDeleteTemplate)

			// Proton 级邮箱体验、规则、隐私代理、撤回发送与别名服务
			s.registerMailUXRoutes(r)

			// Web Push 与 BIMI 品牌头像代理
			r.Get("/push/vapid-key", s.handleVAPIDKey)
			r.Post("/push/subscribe", s.handlePushSubscribe)
			r.Delete("/push/subscribe", s.handlePushUnsubscribe)
			r.Get("/bimi/{domain}", s.handleBIMILogo)

			// AI 助手（对话、流式回答、总结、帮写、混合搜索、历史补分类）
			r.Get("/ai/status", s.handleAIStatus)
			r.Post("/ai/classify", s.handleClassifyHistory)
			r.Get("/ai/search", s.handleHybridSearch)
			r.Get("/ai/conversations", s.handleListConversations)
			r.Post("/ai/conversations", s.handleCreateConversation)
			r.Get("/ai/conversations/{id}", s.handleGetConversation)
			r.Delete("/ai/conversations/{id}", s.handleDeleteConversation)
			r.Post("/ai/conversations/{id}/messages", s.handleStreamChatMessage)
			r.Post("/ai/summarize/{thread_id}", s.handleSummarizeThread)
			r.Post("/ai/compose", s.handleComposeAssist)

			// MCP Token 管理与写操作网页人工审批
			r.Get("/mcp/tokens", s.handleListAPITokens)
			r.With(s.requireStepUp).Post("/mcp/tokens", s.handleCreateAPIToken)
			r.With(s.requireStepUp).Patch("/mcp/tokens/{id}", s.handleUpdateAPITokenPrivacy)
			r.Delete("/mcp/tokens/{id}", s.handleRevokeAPIToken)
			r.Get("/mcp/pending", s.handleListMCPPending)
			r.Post("/mcp/pending/{id}/approve", s.handleApproveMCPPending)
			r.Post("/mcp/pending/{id}/reject", s.handleRejectMCPPending)
		})
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		if clean == "/api" || strings.HasPrefix(clean, "/api/") || clean == "/mcp" || strings.HasPrefix(clean, "/mcp/") {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "endpoint not found", nil)
			return
		}
		if s.webDistDir != "" {
			spaHandler(s.webDistDir).ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})

	// Serve compiled frontend static SPA (reverse proxy and TLS are managed externally)
	if s.webDistDir != "" {
		r.Handle("/*", spaHandler(s.webDistDir))
	}

	return r
}

// ============================================================
// Auth / OIDC / TOTP
// ============================================================

// ServerVersion is reported by GET /api/v1/auth/providers for desktop client discovery (overridable via -ldflags).
var ServerVersion = "0.2.0"

type DesktopCapabilities struct {
	OAuthExchange    bool `json:"oauth_exchange"`
	MailOAuthDesktop bool `json:"mail_oauth_desktop"`
	LocalBootstrap   bool `json:"local_bootstrap,omitempty"`
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	pol := s.loadSitePolicy(r)
	var info auth.AuthProvidersInfo
	turnstileSiteKey := ""
	localBootstrap := false
	if s.authSvc != nil {
		oidcCfg := s.authSvc.EffectiveOIDCConfig(r.Context())
		info = auth.AuthProvidersInfo{
			OIDCEnabled:      oidcCfg.Enabled && strings.TrimSpace(oidcCfg.IssuerURL) != "" && strings.TrimSpace(oidcCfg.ClientID) != "" && (strings.TrimSpace(oidcCfg.ClientSecret) != "" || oidcCfg.SecretSet),
			OIDCProviderName: oidcCfg.ProviderName,
		}
		turnstileSiteKey = strings.TrimSpace(s.authSvc.EffectiveTurnstileConfig(r.Context()).SiteKey)
		if cfg := s.authSvc.Config(); cfg != nil && cfg.IsLocal() && cfg.LocalBootToken != "" {
			localBootstrap = true
		}
	}
	siteName := "Bryfo"
	switch pol.DeploymentMode {
	case "cloud":
		siteName = "Bryfo Cloud"
	case "local":
		siteName = "Bryfo Local"
	}
	passkeysEnabled := false
	if s.authSvc != nil && !s.isLocalMode() {
		passkeysEnabled = s.authSvc.IsWebAuthnAvailable()
	}
	writeJSON(w, http.StatusOK, struct {
		auth.AuthProvidersInfo
		PasskeysEnabled             bool                `json:"passkeys_enabled"`
		SiteName                    string              `json:"site_name"`
		ServerVersion               string              `json:"server_version"`
		DesktopCapabilities         DesktopCapabilities `json:"desktop_capabilities"`
		DeploymentMode              string              `json:"deployment_mode"`
		BillingEnabled              bool                `json:"billing_enabled"`
		OpenRegistration            bool                `json:"open_registration"`
		RequireEmailVerify          bool                `json:"require_email_verify"`
		TurnstileSiteKey            string              `json:"turnstile_site_key,omitempty"`
		SystemSMTPConfigured        bool                `json:"system_smtp_configured"`
		EmergencyReadOnly           bool                `json:"emergency_read_only"`
		OutboundSMTPPaused          bool                `json:"outbound_smtp_paused"`
		MCPDisabled                 bool                `json:"mcp_disabled"`
		AIDisabled                  bool                `json:"ai_disabled"`
		InviteAndOIDCRegisterPaused bool                `json:"invite_and_oidc_register_paused"`
		MaintenanceBanner           string              `json:"maintenance_banner"`
	}{
		AuthProvidersInfo: info,
		PasskeysEnabled:   passkeysEnabled,
		SiteName:          siteName,
		ServerVersion:     ServerVersion,
		DesktopCapabilities: DesktopCapabilities{
			OAuthExchange:    true,
			MailOAuthDesktop: true,
			LocalBootstrap:   localBootstrap,
		},
		DeploymentMode:              pol.DeploymentMode,
		BillingEnabled:              pol.BillingEnabled,
		OpenRegistration:            pol.OpenRegistration,
		RequireEmailVerify:          pol.RequireEmailVerify,
		TurnstileSiteKey:            turnstileSiteKey,
		SystemSMTPConfigured:        pol.SystemSMTPConfigured,
		EmergencyReadOnly:           pol.EmergencyReadOnly,
		OutboundSMTPPaused:          pol.OutboundSMTPPaused,
		MCPDisabled:                 pol.MCPDisabled,
		AIDisabled:                  pol.AIDisabled,
		InviteAndOIDCRegisterPaused: pol.InviteAndOIDCRegisterPaused,
		MaintenanceBanner:           pol.MaintenanceBanner,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	ip := clientIPFromRequest(r)
	sess, user, err := s.authSvc.Login(r.Context(), body.Email, body.Password, body.TOTPCode, ip)
	if err != nil {
		emailNorm := strings.ToLower(strings.TrimSpace(body.Email))
		if errors.Is(err, auth.ErrTOTPRequired) {
			s.recordAuditWithActor(r, nil, emailNorm, "auth.login.password_ok_await_totp", "session", "", "success", map[string]any{"method": "password"})
			writeJSON(w, http.StatusAccepted, map[string]any{"totp_required": true})
			return
		}
		s.recordAuditWithActor(r, nil, emailNorm, "auth.login", "session", "", "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPReplayed):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REPLAYED", "2FA code already used", nil)
		case errors.Is(err, auth.ErrInvalidTOTP):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_TOTP", "invalid 2FA code", nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", err.Error(), nil)
		case errors.Is(err, auth.ErrUserDisabled):
			writeAPIError(w, http.StatusForbidden, "USER_DISABLED", err.Error(), nil)
		default:
			s.logger.Error("login failed", "err", err)
			writeErr(w, http.StatusInternalServerError, "login failed")
		}
		return
	}
	if oldCookie, cErr := r.Cookie(auth.SessionCookieName); cErr == nil {
		if oldSID := strings.TrimSpace(oldCookie.Value); oldSID != "" && oldSID != sess.SessionID {
			_ = s.authSvc.RevokeSessionWithReason(r.Context(), oldSID, "login_session_rotated")
		}
	}
	uid := user.ID
	s.recordAuditWithActor(r, &uid, user.Email, "auth.login", "session", "", "success", map[string]any{"method": "password"})
	s.authSvc.SetSessionCookie(w, sess.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.authSvc != nil && s.authSvc.Config() != nil && s.authSvc.Config().IsLocal() {
		writeAPIError(w, http.StatusForbidden, "LOCAL_SINGLE_USER", "registration is disabled in local single-user mode", nil)
		return
	}
	pol := s.loadSitePolicy(r)
	if pol.InviteAndOIDCRegisterPaused {
		writeAPIError(w, http.StatusServiceUnavailable, "REGISTRATION_PAUSED", "new account registration is temporarily paused by administrator", nil)
		return
	}
	var body struct {
		Email          string `json:"email"`
		DisplayName    string `json:"display_name"`
		Password       string `json:"password"`
		InviteCode     string `json:"invite_code"`
		VerifyCode     string `json:"verify_code"`
		TurnstileToken string `json:"turnstile_token"`
		ToSAccepted    *bool  `json:"tos_accepted"`
		ToSVersion     string `json:"tos_version"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.ToSAccepted != nil && !*body.ToSAccepted {
		writeAPIError(w, http.StatusBadRequest, "TOS_REQUIRED", "please accept Terms of Service and Privacy Policy", nil)
		return
	}
	ip := clientIPFromRequest(r)
	if err := s.authSvc.VerifyTurnstile(r.Context(), body.TurnstileToken, ip); err != nil {
		writeAPIError(w, http.StatusBadRequest, "TURNSTILE_FAILED", err.Error(), nil)
		return
	}
	if pol.DeploymentMode == "cloud" && strings.TrimSpace(body.InviteCode) == "" && pol.OpenRegistration && (body.ToSAccepted == nil || !*body.ToSAccepted) {
		writeAPIError(w, http.StatusBadRequest, "TOS_REQUIRED", "please accept Terms of Service and Privacy Policy", nil)
		return
	}
	var (
		sess *auth.SessionData
		user *auth.User
		err  error
	)
	if strings.TrimSpace(body.InviteCode) != "" || !pol.OpenRegistration {
		sess, user, err = s.authSvc.RegisterWithInvite(r.Context(), body.Email, body.DisplayName, body.Password, body.InviteCode)
	} else {
		sess, user, err = s.authSvc.RegisterOpen(r.Context(), body.Email, body.DisplayName, body.Password, body.VerifyCode, pol.RequireEmailVerify)
	}
	if err != nil {
		emailNorm := strings.ToLower(strings.TrimSpace(body.Email))
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrEmailDomainBlocked):
			writeAPIError(w, http.StatusForbidden, "EMAIL_DOMAIN_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidInvite):
			writeAPIError(w, http.StatusForbidden, "INVALID_INVITE", err.Error(), nil)
		case errors.Is(err, auth.ErrEmailExists):
			writeAPIError(w, http.StatusConflict, "EMAIL_EXISTS", err.Error(), nil)
		case errors.Is(err, auth.ErrEmailNotVerified):
			s.recordAuditWithActor(r, nil, emailNorm, "auth.verify_code.failed", "verification_token", emailNorm, "failure", map[string]any{
				"purpose": "register",
				"reason":  err.Error(),
			})
			writeAPIError(w, http.StatusBadRequest, "EMAIL_NOT_VERIFIED", err.Error(), nil)
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	if strings.TrimSpace(body.ToSVersion) != "" || (body.ToSAccepted != nil && *body.ToSAccepted) {
		ver := strings.TrimSpace(body.ToSVersion)
		if ver == "" {
			ver = "2026-11"
		}
		_ = s.authSvc.AcceptToS(r.Context(), user.ID, ver)
	}
	if s.billingSvc != nil {
		_ = s.billingSvc.EnsureUserBilling(r.Context(), user.ID)
	}
	uid := user.ID
	s.recordAuditWithActor(r, &uid, user.Email, "auth.register", "user", user.ID.String(), "success", map[string]any{"open_registration": pol.OpenRegistration})
	s.authSvc.SetSessionCookie(w, sess.SessionID)
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		_ = s.authSvc.RevokeSession(r.Context(), c.Value)
	}
	s.authSvc.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	user, err := s.authSvc.GetUserByID(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// writeDesktopOAuthHandoffHTML renders a CSP-compliant (zero inline script) completion page
// that triggers the `bryfo://` custom protocol deep-link back to the desktop application.
func writeDesktopOAuthHandoffHTML(w http.ResponseWriter, deepLink, heading, message string) {
	escapedLink := html.EscapeString(deepLink)
	escapedHeading := html.EscapeString(heading)
	escapedMessage := html.EscapeString(message)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="color-scheme" content="light dark">
<meta http-equiv="refresh" content="0;url=%s">
<title>%s — Bryfo</title>
<style>
body{font-family:system-ui,-apple-system,sans-serif;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0;padding:24px;background:#09090b;color:#f4f4f5}
@media (prefers-color-scheme:light){body{background:#fafafa;color:#18181b}}
.card{max-width:420px;width:100%%;padding:28px;border-radius:16px;border:1px solid rgba(128,128,128,.25);text-align:center}
h1{font-size:18px;margin:0 0 10px}
p{font-size:14px;opacity:.8;margin:0 0 20px;line-height:1.5}
a.btn{display:inline-block;padding:10px 18px;border-radius:10px;background:#2563eb;color:#fff;text-decoration:none;font-weight:600;font-size:14px}
</style>
</head>
<body>
<div class="card">
<h1>%s</h1>
<p>%s</p>
<a class="btn" href="%s">Open Bryfo Desktop</a>
</div>
</body>
</html>`, escapedLink, escapedHeading, escapedHeading, escapedMessage, escapedLink)
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if err := s.authSvc.CheckOIDCRateLimit(r.Context(), s.clientIP(r)); err != nil {
		writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("client")), "desktop") {
		challenge := strings.TrimSpace(r.URL.Query().Get("code_challenge"))
		redirectURL, bindingToken, err := s.authSvc.StartOIDCDesktopSession(r.Context(), challenge)
		if err != nil {
			if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
				writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
				return
			}
			if errors.Is(err, auth.ErrDesktopPKCEInvalid) {
				writeAPIError(w, http.StatusBadRequest, "INVALID_PKCE", err.Error(), nil)
				return
			}
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		s.authSvc.SetOIDCStateCookie(w, bindingToken)
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return
	}
	redirectURL, bindingToken, err := s.authSvc.StartOIDCSession(r.Context())
	if err != nil {
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.authSvc.SetOIDCStateCookie(w, bindingToken)
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if err := s.authSvc.CheckOIDCRateLimit(r.Context(), ip); err != nil {
		writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		return
	}

	pol := s.loadSitePolicy(r)
	oidcCfg := s.authSvc.EffectiveOIDCConfig(r.Context())
	if pol.InviteAndOIDCRegisterPaused && (s.effectiveRedis() == nil || !oidcCfg.Enabled || strings.TrimSpace(oidcCfg.IssuerURL) == "") {
		writeAPIError(w, http.StatusServiceUnavailable, "REGISTRATION_PAUSED", "new account registration is temporarily paused by administrator", nil)
		return
	}

	allowAuto := oidcCfg.AutoRegister && !pol.InviteAndOIDCRegisterPaused
	curSID := ""
	if c, cErr := r.Cookie(auth.SessionCookieName); cErr == nil {
		curSID = strings.TrimSpace(c.Value)
	}
	stateCookieVal := ""
	if sc, scErr := r.Cookie(auth.OIDCStateCookieName); scErr == nil {
		stateCookieVal = strings.TrimSpace(sc.Value)
	}
	s.authSvc.ClearOIDCStateCookie(w)

	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	res, err := s.authSvc.CompleteOIDCWithOptions(r.Context(), code, state, ip, r.UserAgent(), auth.OIDCCompleteOptions{
		AllowAutoRegister:  allowAuto,
		EmergencyReadOnly:  pol.EmergencyReadOnly,
		CurrentSessionSID:  curSID,
		StateCookieValue:   stateCookieVal,
		RequireStateCookie: true,
	})
	if err != nil {
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		if pol.InviteAndOIDCRegisterPaused && errors.Is(err, auth.ErrOIDCAutoRegisterDisabled) {
			s.recordAuditWithActor(r, nil, "", "auth.register", "user", "", "failure", map[string]any{"method": "oidc", "reason": "registration_paused"})
			writeAPIError(w, http.StatusServiceUnavailable, "REGISTRATION_PAUSED", "new account registration is temporarily paused by administrator", nil)
			return
		}
		s.logger.Warn("oidc callback failed", "err", err)
		s.recordAuditWithActor(r, nil, "", "auth.login", "session", "", "failure", map[string]any{"method": "oidc", "reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrOIDCLinkRequiresLogin):
			http.Redirect(w, r, "/auth/login?error=oidc_link_requires_login", http.StatusFound)
		case errors.Is(err, auth.ErrEmergencyReadOnly):
			http.Redirect(w, r, "/auth/login?error=emergency_read_only", http.StatusFound)
		default:
			http.Redirect(w, r, "/?auth_error="+url.QueryEscape(err.Error()), http.StatusFound)
		}
		return
	}

	if res.DesktopMode {
		q := url.Values{}
		q.Set("ticket", res.DesktopTicket)
		deepLink := "bryfo://oidc-callback?" + q.Encode()
		if res.User != nil {
			uid := res.User.ID
			s.recordAuditWithActor(r, &uid, res.User.Email, "auth.login.oidc_desktop_ticket", "session", "", "success", map[string]any{"method": "oidc_desktop"})
		}
		writeDesktopOAuthHandoffHTML(w, deepLink, "Sign-in approved", "Returning you to Bryfo Desktop. You can close this browser tab once the app opens.")
		return
	}

	if res.TOTPRequired {
		var actorID *uuid.UUID
		actorEmail := ""
		if res.User != nil {
			uid := res.User.ID
			actorID = &uid
			actorEmail = res.User.Email
		}
		s.recordAuditWithActor(r, actorID, actorEmail, "auth.login.oidc_ok_await_totp", "session", "", "success", map[string]any{"method": "oidc"})
		http.Redirect(w, r, "/auth/login?oidc_totp="+url.QueryEscape(res.ChallengeToken), http.StatusFound)
		return
	}

	if res.User != nil {
		if s.billingSvc != nil {
			_ = s.billingSvc.EnsureUserBilling(r.Context(), res.User.ID)
		}
		uid := res.User.ID
		s.recordAuditWithActor(r, &uid, res.User.Email, "auth.login", "session", "", "success", map[string]any{"method": "oidc"})
	}
	if res.Session != nil {
		s.authSvc.SetSessionCookie(w, res.Session.SessionID)
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleDesktopOIDCExchange(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if err := s.authSvc.CheckOIDCRateLimit(r.Context(), ip); err != nil {
		writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		return
	}
	var body struct {
		Ticket       string `json:"ticket"`
		CodeVerifier string `json:"code_verifier"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	curSID := ""
	if c, cErr := r.Cookie(auth.SessionCookieName); cErr == nil {
		curSID = strings.TrimSpace(c.Value)
	}
	res, err := s.authSvc.ExchangeDesktopOIDCTicket(r.Context(), body.Ticket, body.CodeVerifier, curSID, ip, r.UserAgent())
	if err != nil {
		s.recordAuditWithActor(r, nil, "", "auth.login", "session", "", "failure", map[string]any{
			"method": "oidc_desktop",
			"reason": err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrUserDisabled):
			writeAPIError(w, http.StatusForbidden, "USER_DISABLED", err.Error(), nil)
		case errors.Is(err, auth.ErrDesktopPKCEInvalid):
			writeAPIError(w, http.StatusBadRequest, "INVALID_PKCE", err.Error(), nil)
		case errors.Is(err, auth.ErrDesktopTicketInvalid):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", err.Error(), nil)
		default:
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", err.Error(), nil)
		}
		return
	}
	if res.TOTPRequired {
		var actorID *uuid.UUID
		actorEmail := ""
		if res.User != nil {
			uid := res.User.ID
			actorID = &uid
			actorEmail = res.User.Email
		}
		s.recordAuditWithActor(r, actorID, actorEmail, "auth.login.oidc_ok_await_totp", "session", "", "success", map[string]any{"method": "oidc_desktop"})
		writeJSON(w, http.StatusOK, map[string]any{
			"totp_required":   true,
			"challenge_token": res.ChallengeToken,
		})
		return
	}
	if res.User != nil {
		if s.billingSvc != nil {
			_ = s.billingSvc.EnsureUserBilling(r.Context(), res.User.ID)
		}
		uid := res.User.ID
		s.recordAuditWithActor(r, &uid, res.User.Email, "auth.login", "session", "", "success", map[string]any{"method": "oidc_desktop"})
	}
	if res.Session != nil {
		s.authSvc.SetSessionCookie(w, res.Session.SessionID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": res.User})
}

func (s *Server) handleOIDCTOTP(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if err := s.authSvc.CheckOIDCRateLimit(r.Context(), ip); err != nil {
		writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		return
	}
	var body struct {
		ChallengeToken string `json:"challenge_token"`
		TOTPCode       string `json:"totp_code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	sess, user, err := s.authSvc.CompleteOIDCTOTP(r.Context(), body.ChallengeToken, body.TOTPCode, ip, r.UserAgent())
	if err != nil {
		s.recordAuditWithActor(r, nil, "", "auth.login", "session", "", "failure", map[string]any{
			"method": "oidc_totp",
			"reason": err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPReplayed):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REPLAYED", "2FA code already used", nil)
		case errors.Is(err, auth.ErrTOTPRequired):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REQUIRED", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidTOTP):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_TOTP", "invalid 2FA code", nil)
		case errors.Is(err, auth.ErrUserDisabled):
			writeAPIError(w, http.StatusForbidden, "USER_DISABLED", err.Error(), nil)
		case errors.Is(err, auth.ErrOIDCTOTPChallengeInvalid), errors.Is(err, auth.ErrInvalidCredentials):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", err.Error(), nil)
		default:
			s.logger.Error("oidc totp verification failed", "err", err)
			writeErr(w, http.StatusInternalServerError, "oidc 2FA verification failed")
		}
		return
	}
	if oldCookie, cErr := r.Cookie(auth.SessionCookieName); cErr == nil {
		if oldSID := strings.TrimSpace(oldCookie.Value); oldSID != "" && oldSID != sess.SessionID {
			_ = s.authSvc.RevokeSessionWithReason(r.Context(), oldSID, "oidc_session_rotated")
		}
	}
	if user != nil {
		if s.billingSvc != nil {
			_ = s.billingSvc.EnsureUserBilling(r.Context(), user.ID)
		}
		uid := user.ID
		s.recordAuditWithActor(r, &uid, user.Email, "auth.login", "session", "", "success", map[string]any{"method": "oidc_totp"})
	}
	s.authSvc.SetSessionCookie(w, sess.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// handleLocalBootstrap mints a standard HttpOnly bryfo_session cookie for the Electron desktop
// sidecar in DEPLOYMENT_MODE=local after verifying both loopback peer IP and constant-time BRYFO_LOCAL_BOOT_TOKEN.
func (s *Server) handleLocalBootstrap(w http.ResponseWriter, r *http.Request) {
	if s.authSvc == nil || s.authSvc.Config() == nil || !s.authSvc.Config().IsLocal() {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "endpoint not found", nil)
		return
	}
	expected := strings.TrimSpace(s.authSvc.Config().LocalBootToken)
	if expected == "" {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "endpoint not found", nil)
		return
	}
	peer, ok := extractPeerAddr(r.RemoteAddr)
	if !ok || !peer.IsLoopback() {
		writeAPIError(w, http.StatusForbidden, "FORBIDDEN", "local bootstrap requires loopback peer", nil)
		return
	}
	provided := strings.TrimSpace(r.Header.Get("X-Bryfo-Local-Boot"))
	if provided == "" && r.Body != nil {
		var body struct {
			BootToken string `json:"boot_token"`
		}
		if err := decodeJSON(r, &body); err == nil {
			provided = strings.TrimSpace(body.BootToken)
		}
	}
	if len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid local boot token", nil)
		return
	}

	sess, user, err := s.authSvc.BootstrapLocalSession(r.Context(), peer.String(), r.UserAgent())
	if err != nil {
		if s.logger != nil {
			s.logger.Error("local bootstrap session failed", "err", err)
		}
		writeErr(w, http.StatusInternalServerError, "local bootstrap failed")
		return
	}
	s.authSvc.SetSessionCookie(w, sess.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": user})
}

// handleLocalShutdown triggers graceful sidecar shutdown in DEPLOYMENT_MODE=local after
// verifying both loopback peer IP and constant-time X-Bryfo-Local-Boot header match.
func (s *Server) handleLocalShutdown(w http.ResponseWriter, r *http.Request) {
	if !s.isLocalMode() || s.localShutdown == nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "endpoint not found", nil)
		return
	}
	expected := strings.TrimSpace(s.authSvc.Config().LocalBootToken)
	if expected == "" {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "endpoint not found", nil)
		return
	}
	peer, ok := extractPeerAddr(r.RemoteAddr)
	if !ok || !peer.IsLoopback() {
		writeAPIError(w, http.StatusForbidden, "FORBIDDEN", "local shutdown requires loopback peer", nil)
		return
	}
	provided := strings.TrimSpace(r.Header.Get("X-Bryfo-Local-Boot"))
	if len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid local boot token", nil)
		return
	}

	shutdownFn := s.localShutdown
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "shutting_down"})
	go func() {
		time.Sleep(50 * time.Millisecond)
		shutdownFn()
	}()
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	res, err := s.authSvc.SetupTOTP(r.Context(), sess.UserID)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPAlreadyEnabled):
			writeErr(w, http.StatusConflict, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	codes, err := s.authSvc.EnableTOTPWithIP(r.Context(), sess.UserID, body.Code, s.clientIP(r))
	if err != nil {
		s.recordAudit(r, "auth.totp.enable", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPAlreadyEnabled):
			writeErr(w, http.StatusConflict, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.recordAudit(r, "auth.totp.enable", "user", sess.UserID.String(), "success", map[string]any{"recovery_codes_generated": len(codes)})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "recovery_codes": codes})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if err := s.authSvc.DisableTOTPWithIP(r.Context(), sess.UserID, body.Code, s.clientIP(r)); err != nil {
		s.recordAudit(r, "auth.totp.disable", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		if errors.Is(err, auth.ErrRateLimited) {
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "auth.totp.disable", "user", sess.UserID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	s.sseHub.ServeStream(w, r, sess.UserID)
}

// ============================================================
// Admin: Invites, Users, AI Config, Dynamic Embeddings
// ============================================================

func (s *Server) handleListInvites(w http.ResponseWriter, r *http.Request) {
	invites, err := s.authSvc.ListInvites(r.Context())
	if err != nil {
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": invites})
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		MaxUses        int `json:"max_uses"`
		ExpiresInHours int `json:"expires_in_hours"`
	}
	_ = decodeJSON(r, &body)
	rawCode, inv, err := s.authSvc.CreateInvite(r.Context(), sess.UserID, body.MaxUses, body.ExpiresInHours)
	if err != nil {
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		s.recordAudit(r, "admin.invite.create", "invite", "", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	invID := ""
	if inv != nil {
		invID = inv.ID.String()
	}
	s.recordAudit(r, "admin.invite.create", "invite", invID, "success", map[string]any{
		"max_uses":         body.MaxUses,
		"expires_in_hours": body.ExpiresInHours,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"code": rawCode, "invite": inv})
}

func (s *Server) handleRevokeInvite(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid invite id")
		return
	}
	if err := s.authSvc.RevokeInvite(r.Context(), id); err != nil {
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		s.recordAudit(r, "admin.invite.revoke", "invite", id.String(), "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.invite.revoke", "invite", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	role := strings.ToLower(strings.TrimSpace(q.Get("role")))
	switch role {
	case "all":
		role = ""
	case "user":
		role = "member"
	}
	var isActivePtr *bool
	if rawActive := strings.TrimSpace(q.Get("is_active")); rawActive != "" && !strings.EqualFold(rawActive, "all") {
		parsed, err := strconv.ParseBool(rawActive)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid is_active filter")
			return
		}
		isActivePtr = &parsed
	}
	users, total, err := s.authSvc.ListUsersPaginated(r.Context(), auth.AdminUserFilter{
		Query:    strings.TrimSpace(q.Get("q")),
		Role:     role,
		IsActive: isActivePtr,
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		if errors.Is(err, auth.ErrFeatureUnavailableInLocalMode) {
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	hasPwdByID := make(map[uuid.UUID]bool, len(users))
	if len(users) > 0 {
		if s.dbPool != nil {
			ids := make([]uuid.UUID, 0, len(users))
			for _, u := range users {
				ids = append(ids, u.ID)
			}
			if rows, qErr := s.dbPool.Query(r.Context(), `SELECT id, (COALESCE(password_hash, '') <> '') FROM users WHERE id = ANY($1)`, ids); qErr == nil {
				for rows.Next() {
					var uid uuid.UUID
					var hp bool
					if rows.Scan(&uid, &hp) == nil {
						hasPwdByID[uid] = hp
					}
				}
				rows.Close()
			}
		} else if s.authSvc != nil {
			for _, u := range users {
				if fullU, gErr := s.authSvc.GetUserByID(r.Context(), u.ID); gErr == nil && fullU != nil {
					hasPwdByID[u.ID] = fullU.HasPassword
				}
			}
		}
	}

	type adminUserListItemDTO struct {
		auth.AdminUserSummary
		HasPassword     bool       `json:"has_password"`
		EmailVerifiedAt *time.Time `json:"email_verified_at"`
	}
	items := make([]adminUserListItemDTO, 0, len(users))
	for _, u := range users {
		items = append(items, adminUserListItemDTO{
			AdminUserSummary: u,
			HasPassword:      hasPwdByID[u.ID],
			EmailVerifiedAt:  u.EmailVerifiedAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"users":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (s *Server) handleGetAIConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.settingsSt.GetAIConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":                cfg,
		"default_user_agent":    ai.DefaultUserAgent,
		"catalog":               catalog.Info(),
		"detected_provider":     catalog.IdentifyProvider(cfg.BaseURL),
		"chat_model_meta":       catalog.Lookup(cfg.BaseURL, cfg.ChatModel),
		"classify_model_meta":   catalog.Lookup(cfg.BaseURL, cfg.ClassifyModel),
		"suggested_chat_models": catalog.SuggestForBaseURL(cfg.BaseURL, 200),
	})
}

func (s *Server) handleUpdateAIConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL              *string `json:"base_url"`
		APIKey               *string `json:"api_key"`
		ClearAPIKey          bool    `json:"clear_api_key"`
		ChatModel            *string `json:"chat_model"`
		ClassifyModel        *string `json:"classify_model"`
		UserAgent            *string `json:"user_agent"`
		EmbeddingBaseURL     *string `json:"embedding_base_url"`
		EmbeddingAPIKey      *string `json:"embedding_api_key"`
		ClearEmbeddingAPIKey bool    `json:"clear_embedding_api_key"`
		EmbeddingModel       *string `json:"embedding_model"`
		EmbeddingUserAgent   *string `json:"embedding_user_agent"`
		JevEnabled           *bool   `json:"jev_enabled"`
		JevBaseURL           *string `json:"jev_base_url"`
		JevAPIKey            *string `json:"jev_api_key"`
		ClearJevAPIKey       bool    `json:"clear_jev_api_key"`
		JevModel             *string `json:"jev_model"`
		ResetToDefaults      bool    `json:"reset_to_defaults"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.settingsSt.UpdateAIConfig(r.Context(), settings.AIConfigPatch{
		BaseURL:              body.BaseURL,
		APIKey:               body.APIKey,
		ClearAPIKey:          body.ClearAPIKey,
		ChatModel:            body.ChatModel,
		ClassifyModel:        body.ClassifyModel,
		UserAgent:            body.UserAgent,
		EmbeddingBaseURL:     body.EmbeddingBaseURL,
		EmbeddingAPIKey:      body.EmbeddingAPIKey,
		ClearEmbeddingAPIKey: body.ClearEmbeddingAPIKey,
		EmbeddingModel:       body.EmbeddingModel,
		EmbeddingUserAgent:   body.EmbeddingUserAgent,
		JevEnabled:           body.JevEnabled,
		JevBaseURL:           body.JevBaseURL,
		JevAPIKey:            body.JevAPIKey,
		ClearJevAPIKey:       body.ClearJevAPIKey,
		JevModel:             body.JevModel,
		ResetToDefaults:      body.ResetToDefaults,
	})
	if err != nil {
		if errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange) {
			writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	classifyQueued := 0
	chatTouched := body.BaseURL != nil || body.APIKey != nil || body.ChatModel != nil || body.ClassifyModel != nil || body.UserAgent != nil || body.JevEnabled != nil || body.JevBaseURL != nil || body.JevAPIKey != nil || body.JevModel != nil
	isCommercialBilling := s.billingSvc != nil && s.billingSvc.IsEnabled()
	if chatTouched && (cfg.HasAPIKey || (cfg.JevEnabled && cfg.HasJevAPIKey)) && !isCommercialBilling {
		n, err := s.aiSvc.StartClassifyBackfill(r.Context(), nil, false)
		if err != nil {
			s.logger.Warn("api.handleUpdateAIConfig: auto classify backfill skipped", "err", err)
		} else {
			classifyQueued = n
		}
	}
	s.recordAudit(r, "admin.ai_config.update", "system_settings", "ai_config", "success", map[string]any{
		"base_url":                cfg.BaseURL,
		"chat_model":              cfg.ChatModel,
		"classify_model":          cfg.ClassifyModel,
		"jev_enabled":             cfg.JevEnabled,
		"jev_base_url":            cfg.JevBaseURL,
		"jev_model":               cfg.JevModel,
		"clear_api_key":           body.ClearAPIKey,
		"clear_embedding_api_key": body.ClearEmbeddingAPIKey,
		"clear_jev_api_key":       body.ClearJevAPIKey,
		"reset_to_defaults":       body.ResetToDefaults,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"config":              cfg,
		"chat_model_meta":     catalog.Lookup(cfg.BaseURL, cfg.ChatModel),
		"classify_model_meta": catalog.Lookup(cfg.BaseURL, cfg.ClassifyModel),
		"classify_queued":     classifyQueued,
	})
}

func writeAIDomainError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if writeBillingDomainError(w, err) {
		return true
	}
	switch {
	case errors.Is(err, ai.ErrAIDisabled):
		writeAPIError(w, http.StatusServiceUnavailable, "AI_DISABLED", err.Error(), nil)
		return true
	case errors.Is(err, ai.ErrUserDisabled):
		writeAPIError(w, http.StatusForbidden, "USER_DISABLED", err.Error(), nil)
		return true
	case errors.Is(err, ai.ErrReindexAlreadyRunning):
		writeAPIError(w, http.StatusConflict, "REINDEX_ALREADY_RUNNING", err.Error(), nil)
		return true
	default:
		return false
	}
}

func (s *Server) handleProbeAIModels(w http.ResponseWriter, r *http.Request) {
	var body ai.ProbeModelsRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.aiSvc.ProbeModels(r.Context(), body)
	if err != nil {
		s.recordAudit(r, "admin.ai.models.probe", "ai_provider", strings.TrimSpace(body.BaseURL), "failure", map[string]any{
			"kind":   body.Kind,
			"reason": err.Error(),
		})
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai.models.probe", "ai_provider", res.BaseURL, "success", map[string]any{
		"kind":  res.Kind,
		"total": res.Total,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleProbeJev(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL   string `json:"base_url"`
		APIKey    string `json:"api_key"`
		Model     string `json:"model"`
		UserAgent string `json:"user_agent"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.aiSvc.ProbeJev(r.Context(), body.BaseURL, body.APIKey, body.Model, body.UserAgent)
	if err != nil {
		s.recordAudit(r, "admin.ai.jev.probe", "ai_provider", body.BaseURL, "failure", map[string]any{
			"reason": err.Error(),
		})
		if errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange) {
			writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE", err.Error(), nil)
			return
		}
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai.jev.probe", "ai_provider", res.BaseURL, "success", map[string]any{
		"resolved_model": res.ResolvedModel,
		"latency_ms":     res.LatencyMs,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLookupAIModel(w http.ResponseWriter, r *http.Request) {
	baseURL := strings.TrimSpace(r.URL.Query().Get("base_url"))
	modelID := strings.TrimSpace(r.URL.Query().Get("model"))
	if baseURL == "" {
		if cfg, err := s.settingsSt.GetAIConfig(r.Context()); err == nil {
			baseURL = cfg.BaseURL
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"base_url":          baseURL,
		"detected_provider": catalog.IdentifyProvider(baseURL),
		"catalog":           catalog.Info(),
		"match":             catalog.Lookup(baseURL, modelID),
		"suggested_models":  catalog.SuggestForBaseURL(baseURL, 200),
	})
}

func (s *Server) handleAdminClassifyHistory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	_ = decodeJSON(r, &body)
	queued, err := s.aiSvc.StartClassifyBackfill(r.Context(), nil, body.Force)
	if err != nil {
		s.recordAudit(r, "admin.ai.classify", "ai_classifier", "backfill", "failure", map[string]any{
			"force":  body.Force,
			"reason": err.Error(),
		})
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai.classify", "ai_classifier", "backfill", "success", map[string]any{
		"force":  body.Force,
		"queued": queued,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": queued})
}

func (s *Server) handleListEmbeddingModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.aiSvc.ListEmbeddingModels(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) handleReindexEmbeddings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ModelName string `json:"model_name"`
		BaseURL   string `json:"base_url"`
		WipeOld   bool   `json:"wipe_old"`
	}
	_ = decodeJSON(r, &body)
	rec, err := s.aiSvc.StartEmbeddingReindex(r.Context(), body.ModelName, body.BaseURL, body.WipeOld)
	if err != nil {
		s.recordAudit(r, "admin.ai.embeddings.reindex", "embedding_model", strings.TrimSpace(body.ModelName), "failure", map[string]any{
			"wipe_old": body.WipeOld,
			"reason":   err.Error(),
		})
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	targetID := strings.TrimSpace(body.ModelName)
	if rec != nil {
		targetID = strconv.Itoa(rec.ID)
	}
	s.recordAudit(r, "admin.ai.embeddings.reindex", "embedding_model", targetID, "success", map[string]any{
		"model_name": body.ModelName,
		"base_url":   body.BaseURL,
		"wipe_old":   body.WipeOld,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"model": rec})
}

func (s *Server) handleDeleteEmbeddingModel(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid model id")
		return
	}
	if err := s.aiSvc.DeleteEmbeddingModel(r.Context(), id); err != nil {
		s.recordAudit(r, "admin.ai.embeddings.delete", "embedding_model", strconv.Itoa(id), "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.ai.embeddings.delete", "embedding_model", strconv.Itoa(id), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Mail Accounts & XOAUTH2
// ============================================================

func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"presets": mail.PresetsForLocale(i18n.FromContext(r.Context()))})
}

func (s *Server) handleMailOAuthProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": s.mailSvc.MailOAuthProviders()})
}

func (s *Server) handleMailOAuthStart(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	provider := chi.URLParam(r, "provider")
	isDesktop := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("client")), "desktop")
	authURL, err := s.mailSvc.StartMailOAuthWithOptions(r.Context(), sess.UserID, provider, isDesktop)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if isDesktop {
		writeJSON(w, http.StatusOK, map[string]any{"auth_url": authURL})
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleMailOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if s.loadSitePolicy(r).EmergencyReadOnly {
		writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", "site is currently in emergency read-only mode", nil)
		return
	}
	provider := chi.URLParam(r, "provider")
	acc, isDesktop, err := s.mailSvc.CompleteMailOAuthWithMeta(r.Context(), provider, r.URL.Query().Get("state"), r.URL.Query().Get("code"))
	if err != nil {
		if errors.Is(err, mail.ErrEmergencyReadOnly) {
			writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", err.Error(), nil)
			return
		}
		if isDesktop {
			q := url.Values{}
			q.Set("provider", provider)
			q.Set("status", "error")
			if errors.Is(err, mail.ErrManagedAccountConflict) {
				q.Set("error", "MANAGED_ACCOUNT_CONFLICT")
			} else {
				q.Set("error", err.Error())
			}
			writeDesktopOAuthHandoffHTML(w, "bryfo://oauth-done?"+q.Encode(), "Account connection failed", "Returning you to Bryfo Desktop to view the error details.")
			return
		}
		if errors.Is(err, mail.ErrManagedAccountConflict) {
			http.Redirect(w, r, "/?oauth_error=MANAGED_ACCOUNT_CONFLICT", http.StatusFound)
			return
		}
		s.logger.Warn("mail oauth callback failed", "provider", provider, "err", err)
		http.Redirect(w, r, "/?oauth_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	if acc != nil {
		uid := acc.UserID
		s.recordAuditWithActor(r, &uid, "", "mail_account.create", "mail_account", acc.ID.String(), "success", map[string]any{
			"email":     acc.Email,
			"provider":  provider,
			"auth_type": "oauth2",
		})
	}
	if isDesktop {
		q := url.Values{}
		q.Set("provider", provider)
		q.Set("status", "ok")
		writeDesktopOAuthHandoffHTML(w, "bryfo://oauth-done?"+q.Encode(), "Mailbox connected", "Your mailbox is connected. Returning you to Bryfo Desktop.")
		return
	}
	http.Redirect(w, r, "/?oauth_connected="+url.QueryEscape(provider), http.StatusFound)
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	accounts, err := s.mailSvc.ListAccounts(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (s *Server) handleAddAccount(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.billingSvc != nil {
		if err := s.billingSvc.CheckAccountQuota(r.Context(), sess.UserID); err != nil {
			if writeBillingDomainError(w, err) {
				return
			}
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
	}
	var body mail.CreateAccountInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	acc, err := s.mailSvc.AddAccount(r.Context(), sess.UserID, body)
	if err != nil {
		s.recordAudit(r, "mail_account.create", "mail_account", strings.TrimSpace(body.Email), "failure", map[string]any{"reason": err.Error()})
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "mail_account.create", "mail_account", acc.ID.String(), "success", map[string]any{"email": acc.Email})
	writeJSON(w, http.StatusCreated, map[string]any{"account": acc})
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid account id")
		return
	}
	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawBytes, &rawMap); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var body mail.UpdateAccountInput
	if err := json.Unmarshal(rawBytes, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	managedForbiddenKeys := []string{
		"password", "server_saves_sent", "username", "auth_type", "is_managed", "email",
		"imap_host", "imap_port", "imap_security", "smtp_host", "smtp_port", "smtp_security",
	}
	for _, k := range managedForbiddenKeys {
		if _, present := rawMap[k]; present {
			body.ForbiddenManagedFields = append(body.ForbiddenManagedFields, k)
		}
	}
	acc, err := s.mailSvc.UpdateAccount(r.Context(), sess.UserID, id, body)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "account not found")
			return
		}
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": acc})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid account id")
		return
	}
	if err := s.mailSvc.DeleteAccount(r.Context(), sess.UserID, id); err != nil {
		s.recordAudit(r, "mail_account.delete", "mail_account", id.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "account not found")
			return
		}
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "mail_account.delete", "mail_account", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncAccount(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid account id")
		return
	}
	if err := s.queueCli.EnqueueSync(r.Context(), sess.UserID, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": true})
}

func (s *Server) handleBackfillAccount(w http.ResponseWriter, r *http.Request) {
	s.handleBackfillAccountUX(w, r)
}

// ============================================================
// Threads, Folders, Snooze, Labels, Notes
// ============================================================

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var accPtr *uuid.UUID
	if raw := r.URL.Query().Get("account_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid account_id")
			return
		}
		accPtr = &id
	}
	folders, err := s.mailSvc.ListFolders(r.Context(), sess.UserID, accPtr)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}

func (s *Server) handleUnreadSummary(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	summary, err := s.mailSvc.GetUnreadSummary(r.Context(), sess.UserID, r.URL.Query().Get("scope"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	var folderIDPtr *uuid.UUID
	if rawFID := strings.TrimSpace(q.Get("folder_id")); rawFID != "" {
		fid, err := uuid.Parse(rawFID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid folder_id")
			return
		}
		folderIDPtr = &fid
	}

	threads, err := s.mailSvc.ListThreads(r.Context(), sess.UserID, mail.ThreadFilter{
		IncludeOTP: true,
		Scope:      q.Get("scope"),
		Folder:     q.Get("folder"),
		FolderID:   folderIDPtr,
		Category:   q.Get("category"),
		LabelID:    q.Get("label_id"),
		Query:      q.Get("q"),
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (s *Server) handleGetThread(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	detail, err := s.mailSvc.GetThread(r.Context(), sess.UserID, id)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "thread not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	codes, err := s.mailSvc.ThreadOTPs(r.Context(), sess.UserID, []uuid.UUID{id})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	detail.Thread.OTPCode = codes[id].Code
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleBatchUpdateThreads(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		ThreadIDs []uuid.UUID `json:"thread_ids"`
		Action    string      `json:"action"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mailSvc.BatchUpdateThreads(r.Context(), sess.UserID, body.ThreadIDs, body.Action); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSnoozeThread(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	var body struct {
		Until *time.Time `json:"until"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mailSvc.SnoozeThread(r.Context(), sess.UserID, id, body.Until); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "thread not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddThreadLabel(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tid, err1 := uuid.Parse(chi.URLParam(r, "id"))
	lid, err2 := uuid.Parse(chi.URLParam(r, "label_id"))
	if err1 != nil || err2 != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread or label id")
		return
	}
	if err := s.mailSvc.SetThreadLabel(r.Context(), sess.UserID, tid, lid, true); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveThreadLabel(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tid, err1 := uuid.Parse(chi.URLParam(r, "id"))
	lid, err2 := uuid.Parse(chi.URLParam(r, "label_id"))
	if err1 != nil || err2 != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread or label id")
		return
	}
	if err := s.mailSvc.SetThreadLabel(r.Context(), sess.UserID, tid, lid, false); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListThreadNotes(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	notes, err := s.extSvc.ListThreadNotes(r.Context(), sess.UserID, tid)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notes": notes})
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	var body struct {
		Content  string `json:"content"`
		Color    string `json:"color"`
		IsPinned bool   `json:"is_pinned"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	note, err := s.extSvc.CreateNote(r.Context(), sess.UserID, tid, body.Content, body.Color, body.IsPinned)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"note": note})
}

func (s *Server) handleUpdateNote(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	nid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid note id")
		return
	}
	var body struct {
		Content  string `json:"content"`
		Color    string `json:"color"`
		IsPinned bool   `json:"is_pinned"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	note, err := s.extSvc.UpdateNote(r.Context(), sess.UserID, nid, body.Content, body.Color, body.IsPinned)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"note": note})
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	nid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid note id")
		return
	}
	if err := s.extSvc.DeleteNote(r.Context(), sess.UserID, nid); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Drafts, Scheduled Send, Send, Attachments
// ============================================================

func (s *Server) handleListDrafts(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	drafts, err := s.mailSvc.ListDrafts(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
}

func (s *Server) handleCreateDraft(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body mail.DraftInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	draft, err := s.mailSvc.CreateDraft(r.Context(), sess.UserID, body)
	if err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"draft": draft})
}

func (s *Server) handleUpdateDraft(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid draft id")
		return
	}
	var body mail.DraftInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	draft, err := s.mailSvc.UpdateDraft(r.Context(), sess.UserID, id, body)
	if err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": draft})
}

func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid draft id")
		return
	}
	if err := s.mailSvc.DeleteDraft(r.Context(), sess.UserID, id); err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListScheduled(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	items, err := s.mailSvc.ListScheduledEmails(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scheduled": items})
}

func (s *Server) handleCancelScheduled(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid message id")
		return
	}
	if err := s.mailSvc.CancelScheduledEmail(r.Context(), sess.UserID, id); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSendEmail(w http.ResponseWriter, r *http.Request) {
	s.handleSendEmailUX(w, r)
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if err := r.ParseMultipartForm(26 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, 25<<20+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	blob, err := s.mailSvc.UploadAttachment(r.Context(), sess.UserID, header.Filename, header.Header.Get("Content-Type"), data)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"attachment": blob})
}

func (s *Server) handleDownloadAttachment(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid attachment id")
		return
	}
	q := r.URL.Query()
	previewReq := strings.EqualFold(strings.TrimSpace(q.Get("preview")), "1") ||
		strings.EqualFold(strings.TrimSpace(q.Get("preview")), "true")
	explicitDownload := strings.TrimSpace(q.Get("download")) == "1" && !previewReq
	presignEnabled := s.authSvc != nil && s.authSvc.Config() != nil && s.authSvc.Config().S3PresignDownload
	if s.settingsSt != nil {
		if stCfg, stErr := s.settingsSt.ResolveObjectStorageConfig(r.Context(), s.objectStorageSeed()); stErr == nil {
			presignEnabled = stCfg.S3PresignDownload
		}
	}
	if explicitDownload && presignEnabled {
		presigned, perr := s.mailSvc.PresignAttachmentURL(r.Context(), sess.UserID, id, 15*time.Minute)
		if perr != nil {
			if errors.Is(perr, mail.ErrNotFound) {
				writeErr(w, http.StatusNotFound, "attachment not found")
				return
			}
			s.logger.Warn("presign attachment failed, falling back to proxy stream", "attachment_id", id, "err", perr)
		} else if presigned != "" {
			http.Redirect(w, r, presigned, http.StatusFound)
			return
		}
	}
	meta, rc, err := s.mailSvc.OpenAttachment(r.Context(), sess.UserID, id)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "attachment not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = rc.Close() }()

	applySandboxDownloadHeaders(w, meta.ContentType, meta.Filename, meta.IsInline || previewReq)
	_, _ = io.Copy(w, rc)
}

// ============================================================
// Labels & Templates
// ============================================================

func (s *Server) handleListLabels(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	labels, err := s.mailSvc.ListLabels(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"labels": labels})
}

func (s *Server) handleCreateLabel(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Name     string `json:"name"`
		ColorHex string `json:"color_hex"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	label, err := s.mailSvc.CreateLabel(r.Context(), sess.UserID, body.Name, body.ColorHex)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"label": label})
}

func (s *Server) handleDeleteLabel(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid label id")
		return
	}
	if err := s.mailSvc.DeleteLabel(r.Context(), sess.UserID, id); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tpls, err := s.extSvc.ListTemplates(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": tpls})
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Name     string `json:"name"`
		Subject  string `json:"subject"`
		BodyHTML string `json:"body_html"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tpl, err := s.extSvc.CreateTemplate(r.Context(), sess.UserID, body.Name, body.Subject, body.BodyHTML)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"template": tpl})
}

func (s *Server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid template id")
		return
	}
	var body struct {
		Name     string `json:"name"`
		Subject  string `json:"subject"`
		BodyHTML string `json:"body_html"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tpl, err := s.extSvc.UpdateTemplate(r.Context(), sess.UserID, id, body.Name, body.Subject, body.BodyHTML)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"template": tpl})
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid template id")
		return
	}
	if err := s.extSvc.DeleteTemplate(r.Context(), sess.UserID, id); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Web Push & BIMI
// ============================================================

func (s *Server) handleVAPIDKey(w http.ResponseWriter, r *http.Request) {
	pub, err := s.pushSvc.PublicKey(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": pub})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.pushSvc.Subscribe(r.Context(), sess.UserID, body.Endpoint, body.Keys.P256dh, body.Keys.Auth, r.UserAgent()); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.pushSvc.Unsubscribe(r.Context(), sess.UserID, body.Endpoint)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleBIMILogo(w http.ResponseWriter, r *http.Request) {
	domain := chi.URLParam(r, "domain")
	ctype, rc, err := s.bimiSvc.GetLogo(r.Context(), domain)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer func() { _ = rc.Close() }()
	applySandboxBIMIHeaders(w, ctype)
	_, _ = io.Copy(w, rc)
}

// ============================================================
// AI Chat, Summarize, Compose, Hybrid Search
// ============================================================

func (s *Server) handleAIStatus(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	cfg, err := s.settingsSt.GetAIConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	activeEmb, _ := s.aiSvc.GetActiveEmbeddingModel(r.Context())
	clsStats, err := s.aiSvc.GetClassificationStats(r.Context(), sess.UserID)
	if err != nil {
		s.logger.Warn("api.handleAIStatus: classification stats failed", "user_id", sess.UserID, "err", err)
	}
	configured := cfg.HasAPIKey
	chatModel := cfg.ChatModel
	classifyModel := cfg.ClassifyModel
	mode := "site"
	allowBYOK := false
	if eff, eErr := s.aiSvc.GetEffectiveUserStatus(r.Context(), sess.UserID); eErr == nil && eff != nil {
		configured = eff.Configured
		if eff.ChatModel != "" {
			chatModel = eff.ChatModel
		}
		if eff.ClassifyModel != "" {
			classifyModel = eff.ClassifyModel
		}
		mode = eff.Mode
		allowBYOK = eff.AllowBYOK
	}
	pol := s.loadSitePolicy(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":           configured,
		"site_configured":      cfg.HasAPIKey,
		"ai_disabled":          pol.AIDisabled,
		"mode":                 mode,
		"allow_byok":           allowBYOK,
		"embedding_configured": cfg.HasEmbeddingAPIKey && cfg.EmbeddingBaseURL != "",
		"chat_model":           chatModel,
		"classify_model":       classifyModel,
		"embedding_active":     activeEmb,
		"classification":       clsStats,
	})
}

func (s *Server) handleClassifyHistory(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Force bool `json:"force"`
	}
	_ = decodeJSON(r, &body)
	uid := sess.UserID
	queued, err := s.aiSvc.StartClassifyBackfill(r.Context(), &uid, body.Force)
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": queued})
}

func (s *Server) handleHybridSearch(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var allowedAccounts []uuid.UUID
	if rawAcc := strings.TrimSpace(r.URL.Query().Get("account_id")); rawAcc != "" && !strings.EqualFold(rawAcc, "all") {
		parsed, err := uuid.Parse(rawAcc)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid account_id")
			return
		}
		allowedAccounts = []uuid.UUID{parsed}
	}
	hits, err := s.aiSvc.HybridSearch(r.Context(), sess.UserID, q, allowedAccounts, limit)
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	threadIDs := make([]uuid.UUID, len(hits))
	for i, hit := range hits {
		threadIDs[i] = hit.ThreadID
	}
	codes, err := s.mailSvc.ThreadOTPs(r.Context(), sess.UserID, threadIDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Enrich the web response without adding credentials to AI or MCP search results.
	type webSearchHit struct {
		ai.SearchHit
		OTPCode     string `json:"otp_code,omitempty"`
		UnreadCount int    `json:"unread_count,omitempty"`
	}
	out := make([]webSearchHit, len(hits))
	for i, hit := range hits {
		otp := codes[hit.ThreadID]
		out[i] = webSearchHit{SearchHit: hit, OTPCode: otp.Code, UnreadCount: otp.UnreadCount}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": out})
}

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	convs, err := s.aiSvc.ListConversations(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": convs})
}

func (s *Server) handleCreateConversation(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Title           string     `json:"title"`
		ContextThreadID *uuid.UUID `json:"context_thread_id"`
	}
	_ = decodeJSON(r, &body)
	conv, err := s.aiSvc.CreateConversation(r.Context(), sess.UserID, body.Title, body.ContextThreadID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"conversation": conv})
}

func (s *Server) handleGetConversation(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid conversation id")
		return
	}
	conv, msgs, err := s.aiSvc.GetConversation(r.Context(), sess.UserID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "conversation not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": conv, "messages": msgs})
}

func (s *Server) handleDeleteConversation(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid conversation id")
		return
	}
	if err := s.aiSvc.DeleteConversation(r.Context(), sess.UserID, id); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStreamChatMessage(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid conversation id")
		return
	}
	var body struct {
		Content         string     `json:"content"`
		ContextThreadID *uuid.UUID `json:"context_thread_id"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Content) == "" {
		writeErr(w, http.StatusBadRequest, "content is required")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	sseStarted := false
	emit := func(event string, data any) {
		if !sseStarted {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache, no-transform")
			w.Header().Set("Connection", "keep-alive")
			w.Header().Set("X-Accel-Buffering", "no")
			sseStarted = true
		}
		raw, _ := json.Marshal(data)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}

	if err := s.aiSvc.StreamChat(r.Context(), sess.UserID, convID, body.Content, body.ContextThreadID, s.toolSvc, emit); err != nil {
		if !sseStarted && writeAIDomainError(w, err) {
			return
		}
		errPayload := map[string]string{"error": err.Error()}
		if code := ai.BillingSSEErrorCode(err); code != "" {
			errPayload["code"] = code
		}
		emit("error", errPayload)
	}
}

func (s *Server) handleSummarizeThread(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tid, err := uuid.Parse(chi.URLParam(r, "thread_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	detail, err := s.mailSvc.GetThread(r.Context(), sess.UserID, tid)
	if err != nil {
		writeErr(w, http.StatusNotFound, "thread not found")
		return
	}
	summary, err := s.aiSvc.SummarizeThread(ai.WithUsageUserID(r.Context(), sess.UserID), detail)
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"summary": summary})
}

func (s *Server) handleComposeAssist(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Instruction     string     `json:"instruction"`
		DraftText       string     `json:"draft_text"`
		ContextThreadID *uuid.UUID `json:"context_thread_id"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Instruction) == "" {
		writeErr(w, http.StatusBadRequest, "instruction is required")
		return
	}
	ctxText := ""
	if body.ContextThreadID != nil {
		ctxText, _ = s.toolSvc.GetThreadSummaryForContext(r.Context(), sess.UserID, *body.ContextThreadID)
	}
	res, err := s.aiSvc.ComposeAssist(ai.WithUsageUserID(r.Context(), sess.UserID), body.Instruction, body.DraftText, ctxText)
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ============================================================
// MCP Tokens & Pending Write Approvals
// ============================================================

func (s *Server) handleListAPITokens(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	tokens, err := s.authSvc.ListAPITokens(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	billingEnabled := false
	allowMCP := true
	if s.billingSvc != nil {
		billingEnabled = s.billingSvc.IsEnabled()
		if billingEnabled {
			if err := s.billingSvc.CheckMCPAllowed(r.Context(), sess.UserID); err != nil {
				allowMCP = false
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tokens":          tokens,
		"allow_mcp":       allowMCP,
		"billing_enabled": billingEnabled,
	})
}

func (s *Server) handleCreateAPIToken(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.billingSvc != nil {
		if err := s.billingSvc.CheckMCPAllowed(r.Context(), sess.UserID); err != nil {
			if !writeBillingDomainError(w, err) {
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
	}
	var body struct {
		Name               string      `json:"name"`
		Scope              string      `json:"scope"`
		AllowedAccountIDs  []uuid.UUID `json:"allowed_account_ids"`
		ExpiresInDays      int         `json:"expires_in_days"`
		ApplyPrivacyFilter *bool       `json:"apply_privacy_filter"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Scope == "" {
		body.Scope = "confirm_write"
	}
	applyPrivacy := true
	if body.ApplyPrivacyFilter != nil {
		applyPrivacy = *body.ApplyPrivacyFilter
	}
	plain, tok, err := s.authSvc.CreateAPITokenWithPrivacy(r.Context(), sess.UserID, body.Name, body.Scope, body.AllowedAccountIDs, body.ExpiresInDays, applyPrivacy)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "api_token.create", "api_token", tok.ID.String(), "success", map[string]any{"name": tok.Name, "scope": tok.Scope, "apply_privacy_filter": applyPrivacy})
	writeJSON(w, http.StatusCreated, map[string]any{"token": plain, "record": tok})
}

func (s *Server) handleUpdateAPITokenPrivacy(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid token id")
		return
	}
	var body struct {
		ApplyPrivacyFilter bool `json:"apply_privacy_filter"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.authSvc.UpdateAPITokenPrivacyFilter(r.Context(), sess.UserID, id, body.ApplyPrivacyFilter); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "api_token.privacy_update", "api_token", id.String(), "success", map[string]any{"apply_privacy_filter": body.ApplyPrivacyFilter})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRevokeAPIToken(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid token id")
		return
	}
	_ = s.authSvc.RevokeAPIToken(r.Context(), sess.UserID, id)
	s.recordAudit(r, "api_token.revoke", "api_token", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListMCPPending(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	actions, err := s.toolSvc.ListPendingActions(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"actions": actions})
}

func (s *Server) handleApproveMCPPending(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid action id")
		return
	}
	act, err := s.toolSvc.ApprovePendingAction(r.Context(), sess.UserID, id)
	if err != nil {
		s.recordAudit(r, "mcp.pending.approve", "mcp_pending_action", id.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, tools.ErrMCPDisabled) {
			writeAPIError(w, http.StatusServiceUnavailable, "MCP_DISABLED", err.Error(), nil)
			return
		}
		if writeBillingDomainError(w, err) || writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "mcp.pending.approve", "mcp_pending_action", id.String(), "success", map[string]any{"tool_name": act.ToolName, "status": act.Status})
	writeJSON(w, http.StatusOK, map[string]any{"action": act})
}

func (s *Server) handleRejectMCPPending(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid action id")
		return
	}
	if err := s.toolSvc.RejectPendingAction(r.Context(), sess.UserID, id); err != nil {
		s.recordAudit(r, "mcp.pending.reject", "mcp_pending_action", id.String(), "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "mcp.pending.reject", "mcp_pending_action", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Static SPA & Helpers
// ============================================================

type webBuildMeta struct {
	Build string `json:"build"`
	Since int64  `json:"since"`
}

func loadWebBuildMeta(distDir string) (string, string) {
	if strings.TrimSpace(distDir) == "" {
		return "", ""
	}
	raw, err := os.ReadFile(filepath.Join(distDir, "version.json"))
	if err != nil {
		return "", ""
	}
	var meta webBuildMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", ""
	}
	build := strings.TrimSpace(meta.Build)
	if build == "" {
		return "", ""
	}
	since := ""
	if meta.Since > 0 {
		since = strconv.FormatInt(meta.Since, 10)
	}
	return build, since
}

// WebBuildHeadersMiddleware attaches the active web build fingerprint on responses
// so open tabs notice deployments immediately via API calls as well as SW updates.
func WebBuildHeadersMiddleware(build, since string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if build == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Bryfo-Web-Build", build)
			if since != "" {
				w.Header().Set("X-Bryfo-Web-Target-Since", since)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func serveIndexHTML(w http.ResponseWriter, r *http.Request, distDir string) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	indexPath := filepath.Join(distDir, "index.html")
	f, err := os.Open(indexPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "index.html", info.ModTime(), f)
}

func isHiddenDotPath(rel string) (isDot bool, isWellKnown bool) {
	if rel == "" {
		return false, false
	}
	segs := strings.Split(rel, "/")
	if segs[0] == ".well-known" {
		if len(segs) < 2 || segs[1] == "" {
			return true, false
		}
		for _, sub := range segs[1:] {
			if sub == "" || strings.HasPrefix(sub, ".") {
				return true, false
			}
		}
		return false, true
	}
	for _, seg := range segs {
		if strings.HasPrefix(seg, ".") {
			return true, false
		}
	}
	return false, false
}

func spaHandler(distDir string) http.Handler {
	fs := http.FileServer(http.Dir(distDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanPath := path.Clean("/" + r.URL.Path)
		if cleanPath == "/api" || strings.HasPrefix(cleanPath, "/api/") || cleanPath == "/mcp" || strings.HasPrefix(cleanPath, "/mcp/") {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "endpoint not found", nil)
			return
		}
		rel := strings.TrimPrefix(cleanPath, "/")
		if rel == "" || rel == "index.html" {
			serveIndexHTML(w, r, distDir)
			return
		}
		isDot, isWellKnown := isHiddenDotPath(rel)
		if isDot {
			http.NotFound(w, r)
			return
		}
		full := filepath.Join(distDir, filepath.FromSlash(rel))
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			switch {
			case strings.HasPrefix(rel, "assets/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			case rel == "version.json":
				w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			case strings.HasSuffix(rel, ".html"):
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			case rel == "sw.js", rel == "push-sw.js", rel == "registerSW.js", rel == "theme-init.js", rel == "manifest.webmanifest":
				w.Header().Set("Cache-Control", "no-cache")
			}
			fs.ServeHTTP(w, r)
			return
		}
		if isWellKnown || isStaticSubresourcePath(rel) {
			http.NotFound(w, r)
			return
		}
		serveIndexHTML(w, r, distDir)
	})
}

func isStaticSubresourcePath(rel string) bool {
	if strings.HasPrefix(rel, "assets/") || strings.HasPrefix(rel, "workbox-") {
		return true
	}
	switch rel {
	case "sw.js", "push-sw.js", "registerSW.js", "theme-init.js", "manifest.webmanifest", "version.json":
		return true
	default:
		return false
	}
}

func decodeJSON(r *http.Request, dst any) error {
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil {
			return fmt.Errorf("invalid Content-Type header")
		}
		mt := strings.ToLower(strings.TrimSpace(mediaType))
		if mt != "application/json" && !strings.HasSuffix(mt, "+json") {
			return fmt.Errorf("unsupported Content-Type %q: expected application/json", mediaType)
		}
	}
	body := http.MaxBytesReader(nil, r.Body, MaxJSONBodyBytes)
	dec := json.NewDecoder(body)
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeAPIError(w, status, defaultErrorCode(status), msg, nil)
}
