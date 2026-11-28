package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/auth"
	"bryfo/internal/mail"
	"bryfo/internal/settings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) registerAdminBlueTeamRoutes(r chi.Router) {
	// 用户全生命周期治理、救援、权限与设备/MCP Token/邮箱取证处置
	r.With(s.withAdminStepUp).Delete("/users/{id}", s.handleAdminDeleteUser)
	r.With(s.withAdminStepUp).Post("/users/{id}/verify-email", s.handleAdminVerifyUserEmail)
	r.With(s.withAdminStepUp).Post("/users/{id}/disable-totp", s.handleAdminDisableUserTOTP)
	r.With(s.withAdminStepUp).Patch("/users/{id}/role", s.handleAdminSetUserRole)
	r.Get("/users/{id}/sessions", s.handleAdminListUserSessions)
	r.With(s.withAdminStepUp).Delete("/users/{id}/sessions/{hash}", s.handleAdminRevokeUserSessionByHash)
	r.Get("/users/{id}/mcp-tokens", s.handleAdminListUserMCPTokens)
	r.With(s.withAdminStepUp).Delete("/users/{id}/mcp-tokens/{token_id}", s.handleAdminRevokeUserMCPToken)
	r.Get("/users/{id}/mail-accounts", s.handleAdminListUserMailAccounts)
	r.With(s.withAdminStepUp).Post("/users/{id}/mail-accounts/{acc_id}/sync", s.handleAdminSyncUserMailAccount)

	// 系统事务发信热配置与连通性测试
	r.Get("/smtp/config", s.handleAdminGetSMTPConfig)
	r.With(s.withAdminStepUp).Put("/smtp/config", s.handleAdminSaveSMTPConfig)
	r.With(s.withAdminStepUp).Post("/smtp/test", s.handleAdminTestSMTP)

	// 高危事件异步告警、动态封禁墙、OIDC/XOAUTH2/Turnstile 热配置与 24h 安全态势
	r.Get("/security/oidc", s.handleAdminGetOIDCConfig)
	r.With(s.withAdminStepUp).Put("/security/oidc", s.handleAdminSaveOIDCConfig)
	r.With(s.withAdminStepUp).Post("/security/oidc/test", s.handleAdminTestOIDCDiscovery)
	r.Get("/security/oauth", s.handleAdminGetMailOAuthConfig)
	r.With(s.withAdminStepUp).Put("/security/oauth", s.handleAdminSaveMailOAuthConfig)
	r.Get("/security/turnstile", s.handleAdminGetTurnstileConfig)
	r.With(s.withAdminStepUp).Put("/security/turnstile", s.handleAdminSaveTurnstileConfig)
	r.Get("/security/alerts", s.handleAdminGetSecurityAlerts)
	r.With(s.withAdminStepUp).Put("/security/alerts", s.handleAdminSaveSecurityAlerts)
	r.Get("/security/blocklist", s.handleAdminListBlocklist)
	r.With(s.withAdminStepUp).Post("/security/blocklist", s.handleAdminAddBlocklistEntry)
	r.With(s.withAdminStepUp).Delete("/security/blocklist/{id}", s.handleAdminRemoveBlocklistEntry)
	r.Get("/security/posture", s.handleAdminGetSecurityPosture)

	// 审计动作枚举与 JSONL 流式取证导出
	r.Get("/audit-logs/actions", s.handleAdminListAuditActions)
	r.With(s.withAdminStepUp).Get("/audit-logs/export", s.handleAdminExportAuditLogs)
}

// ============================================================
// 用户端在线设备管理 (/api/v1/security/sessions)
// ============================================================

func (s *Server) handleListMySessions(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	sessions, err := s.authSvc.ListUserSessions(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleRevokeMySession(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	hash := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "hash")))
	if hash == "" {
		writeErr(w, http.StatusBadRequest, "session hash is required")
		return
	}
	if err := s.authSvc.RevokeUserSessionByHash(r.Context(), sess.UserID, hash); err != nil {
		s.recordAudit(r, "auth.session.revoke", "session", hash, "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrSessionNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "auth.session.revoke", "session", hash, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// 管理端用户全生命周期治理、救援、角色变更、在线会话、绑定邮箱与 MCP Token 取证
// ============================================================

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email         string `json:"email"`
		DisplayName   string `json:"display_name"`
		Password      string `json:"password"`
		Role          string `json:"role"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	emailNorm := strings.ToLower(strings.TrimSpace(body.Email))
	user, err := s.authSvc.AdminCreateUser(r.Context(), body.Email, body.DisplayName, body.Password, body.Role, body.EmailVerified)
	if err != nil {
		s.recordAudit(r, "admin.user.create", "user", emailNorm, "failure", map[string]any{
			"role":           body.Role,
			"email_verified": body.EmailVerified,
			"reason":         err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrEmailExists):
			writeAPIError(w, http.StatusConflict, "EMAIL_EXISTS", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidRole), errors.Is(err, auth.ErrWeakPassword):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	if s.billingSvc != nil {
		_ = s.billingSvc.EnsureUserBilling(r.Context(), user.ID)
	}
	s.recordAudit(r, "admin.user.create", "user", user.ID.String(), "success", map[string]any{
		"email":          user.Email,
		"role":           user.Role,
		"email_verified": body.EmailVerified,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if sess != nil && sess.UserID == targetID {
		s.recordAudit(r, "admin.user.delete", "user", targetID.String(), "failure", map[string]any{"reason": "cannot delete own account"})
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "cannot delete your own account", nil)
		return
	}

	targetUser, err := s.authSvc.GetUserByID(r.Context(), targetID)
	if err != nil {
		s.recordAudit(r, "admin.user.delete", "user", targetID.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrSoleAdmin) {
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot delete the last active administrator account", nil)
			return
		}
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if targetUser.Role == "admin" && targetUser.IsActive {
		soleAdmin := false
		if s.dbPool != nil && s.authSvc != nil {
			if sa, saErr := s.authSvc.IsSoleActiveAdmin(r.Context(), targetID); saErr == nil {
				soleAdmin = sa
			}
		} else {
			activeTrue := true
			if _, cnt, cErr := s.authSvc.ListUsersPaginated(r.Context(), auth.AdminUserFilter{
				Role:     "admin",
				IsActive: &activeTrue,
				Limit:    2,
			}); cErr == nil && cnt <= 1 {
				soleAdmin = true
			}
		}
		if soleAdmin {
			s.recordAudit(r, "admin.user.delete", "user", targetID.String(), "failure", map[string]any{"reason": "cannot delete last active admin"})
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot delete the last active administrator account", nil)
			return
		}
	}

	var accIDs []uuid.UUID
	if s.mailSvc != nil {
		if accs, lErr := s.mailSvc.AdminListUserMailAccounts(r.Context(), targetID); lErr == nil {
			for _, a := range accs {
				accIDs = append(accIDs, a.ID)
			}
		}
		_ = s.mailSvc.ContainmentFreezeUserMail(r.Context(), targetID)
	}
	if s.toolSvc != nil {
		_, _ = s.toolSvc.RejectAllPendingActionsForUser(r.Context(), targetID)
	}
	if s.sseHub != nil {
		_ = s.sseHub.DisconnectUser(r.Context(), targetID)
	}
	if s.mailserverSvc != nil {
		var actorID uuid.UUID
		if sess != nil {
			actorID = sess.UserID
		}
		if _, mErr := s.mailserverSvc.HandleUserDeleting(r.Context(), actorID, targetID); mErr != nil {
			s.recordAudit(r, "admin.user.delete", "user", targetID.String(), "failure", map[string]any{"reason": "mailserver cleanup schedule failed: " + mErr.Error()})
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to schedule managed mailbox cleanup before user deletion", nil)
			return
		}
	}

	blobKeys, err := s.authSvc.DeleteUserCascade(r.Context(), targetID)
	if err != nil {
		s.recordAudit(r, "admin.user.delete", "user", targetID.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrSoleAdmin) {
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot delete the last active administrator account", nil)
			return
		}
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	blobStore := s.blobs
	if blobStore == nil && s.dedupStore != nil {
		blobStore = s.dedupStore
	}
	if blobStore != nil {
		for _, k := range blobKeys {
			_ = blobStore.Delete(k)
		}
	}
	rdb := s.effectiveRedis()
	for _, aid := range accIDs {
		_ = mail.PublishIDLEControl(r.Context(), rdb, "stop", targetID, aid)
	}
	if s.sseHub != nil {
		_ = s.sseHub.DisconnectUser(r.Context(), targetID)
	}

	s.recordAudit(r, "admin.user.delete", "user", targetID.String(), "success", map[string]any{
		"deleted_email": targetUser.Email,
		"deleted_blobs": len(blobKeys),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminVerifyUserEmail(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var body struct {
		Verified *bool `json:"verified"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if body.Verified == nil {
		writeErr(w, http.StatusBadRequest, "verified is required")
		return
	}
	if err := s.authSvc.AdminSetEmailVerified(r.Context(), targetID, *body.Verified); err != nil {
		s.recordAudit(r, "admin.user.verify_email", "user", targetID.String(), "failure", map[string]any{
			"verified": *body.Verified,
			"reason":   err.Error(),
		})
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.user.verify_email", "user", targetID.String(), "success", map[string]any{
		"verified": *body.Verified,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminRevokeUserSessionByHash(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "hash")))
	if hash == "" {
		writeErr(w, http.StatusBadRequest, "session hash is required")
		return
	}
	if err := s.authSvc.AdminRevokeUserSessionByHash(r.Context(), targetID, hash); err != nil {
		s.recordAudit(r, "admin.user.sessions_revoke", "session", hash, "failure", map[string]any{
			"target_user_id": targetID.String(),
			"reason":         err.Error(),
		})
		if errors.Is(err, auth.ErrSessionNotFound) || errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.sseHub != nil {
		_ = s.sseHub.DisconnectSession(r.Context(), targetID, hash)
	}
	s.recordAudit(r, "admin.user.sessions_revoke", "session", hash, "success", map[string]any{
		"target_user_id": targetID.String(),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListUserMailAccounts(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if s.mailSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{"accounts": []mail.Account{}})
		return
	}
	accs, err := s.mailSvc.AdminListUserMailAccounts(r.Context(), targetID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if accs == nil {
		accs = []mail.Account{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accs})
}

func (s *Server) handleAdminSyncUserMailAccount(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	accID, err := uuid.Parse(chi.URLParam(r, "acc_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid mail account id")
		return
	}
	if s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "mail service unavailable", nil)
		return
	}
	accs, err := s.mailSvc.AdminListUserMailAccounts(r.Context(), targetID)
	if err != nil {
		s.recordAudit(r, "admin.user.mail_sync", "mail_account", accID.String(), "failure", map[string]any{
			"target_user_id": targetID.String(),
			"reason":         err.Error(),
		})
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var matched *mail.Account
	for i := range accs {
		if accs[i].ID == accID && accs[i].UserID == targetID {
			matched = &accs[i]
			break
		}
	}
	if matched == nil {
		s.recordAudit(r, "admin.user.mail_sync", "mail_account", accID.String(), "failure", map[string]any{
			"target_user_id": targetID.String(),
			"reason":         "mail account not found for user",
		})
		writeErr(w, http.StatusNotFound, "mail account not found")
		return
	}

	if s.queueCli != nil {
		if err := s.queueCli.EnqueueSync(r.Context(), targetID, accID); err != nil {
			s.recordAudit(r, "admin.user.mail_sync", "mail_account", accID.String(), "failure", map[string]any{
				"target_user_id": targetID.String(),
				"reason":         err.Error(),
			})
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		go func(uid, aid uuid.UUID) {
			sctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, _ = s.mailSvc.SyncAccount(sctx, uid, aid)
		}(targetID, accID)
	}

	s.recordAudit(r, "admin.user.mail_sync", "mail_account", accID.String(), "success", map[string]any{
		"target_user_id": targetID.String(),
		"email":          matched.Email,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "queued": true})
}

func (s *Server) handleAdminDisableUserTOTP(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if err := s.authSvc.AdminDisableUserTOTP(r.Context(), sess.UserID, targetID); err != nil {
		s.recordAudit(r, "admin.user.totp_disable", "user", targetID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrUserNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		case errors.Is(err, auth.ErrTOTPNotEnabled):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.recordAudit(r, "admin.user.totp_disable", "user", targetID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminSetUserRole(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role == "user" {
		role = "member"
	}
	user, err := s.authSvc.AdminSetUserRole(r.Context(), sess.UserID, targetID, role)
	if err != nil {
		s.recordAudit(r, "admin.user.role", "user", targetID.String(), "failure", map[string]any{
			"role":   role,
			"reason": err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrUserNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		case errors.Is(err, auth.ErrSoleAdmin):
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot demote the last active administrator account", nil)
		case errors.Is(err, auth.ErrCannotDemoteSelf), errors.Is(err, auth.ErrInvalidRole):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(r, "admin.user.role", "user", targetID.String(), "success", map[string]any{"role": user.Role})
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleAdminListUserSessions(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	sessions, err := s.authSvc.AdminListUserSessions(r.Context(), targetID)
	if err != nil {
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleAdminListUserMCPTokens(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	tokens, err := s.authSvc.AdminListUserAPITokens(r.Context(), targetID)
	if err != nil {
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleAdminRevokeUserMCPToken(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	tokenID, err := uuid.Parse(chi.URLParam(r, "token_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid token id")
		return
	}
	if err := s.authSvc.AdminRevokeUserAPIToken(r.Context(), targetID, tokenID); err != nil {
		s.recordAudit(r, "api_token.revoke", "api_token", tokenID.String(), "failure", map[string]any{
			"target_user_id": targetID.String(),
			"reason":         err.Error(),
		})
		if errors.Is(err, auth.ErrAPITokenNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.toolSvc != nil {
		_, _ = s.toolSvc.RejectAllPendingActionsForUser(r.Context(), targetID)
	}
	s.recordAudit(r, "api_token.revoke", "api_token", tokenID.String(), "success", map[string]any{
		"target_user_id": targetID.String(),
		"revoked_by":     "admin",
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// 管理端系统事务 SMTP、安全告警、封禁墙、态势与审计导出
// ============================================================

func (s *Server) handleAdminGetSMTPConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.settingsSt.GetSystemSMTPConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleAdminSaveSMTPConfig(w http.ResponseWriter, r *http.Request) {
	var in settings.SystemSMTPConfigInput
	if err := decodeJSON(r, &in); err != nil {
		writeDecodeErr(w, err)
		return
	}
	saved, err := s.settingsSt.SaveSystemSMTPConfig(r.Context(), in)
	if err != nil {
		s.recordAudit(r, "admin.smtp_config.update", "system_settings", "system_smtp_config", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.smtp_config.update", "system_settings", "system_smtp_config", "success", map[string]any{
		"host":     saved.Host,
		"port":     saved.Port,
		"security": saved.Security,
		"source":   saved.Source,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": saved})
}

func (s *Server) handleAdminTestSMTP(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		ToEmail string `json:"to_email"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(r, &body)
	}
	toEmail := strings.TrimSpace(body.ToEmail)
	if toEmail == "" && sess != nil {
		toEmail = strings.TrimSpace(sess.Email)
	}
	if err := s.authSvc.SendTestSystemEmail(r.Context(), toEmail); err != nil {
		s.recordAudit(r, "admin.smtp_config.test", "system_settings", "system_smtp_config", "failure", map[string]any{
			"to_email": toEmail,
			"reason":   err.Error(),
		})
		if errors.Is(err, auth.ErrSMTPNotConfigured) {
			writeAPIError(w, http.StatusServiceUnavailable, "SMTP_NOT_CONFIGURED", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.smtp_config.test", "system_settings", "system_smtp_config", "success", map[string]any{
		"to_email": toEmail,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminGetSecurityAlerts(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.settingsSt.GetSecurityAlertConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	masked := *cfg
	masked.WebhookURL = ""
	writeJSON(w, http.StatusOK, map[string]any{"config": masked})
}

func (s *Server) handleAdminSaveSecurityAlerts(w http.ResponseWriter, r *http.Request) {
	var in settings.SecurityAlertConfig
	if err := decodeJSON(r, &in); err != nil {
		writeDecodeErr(w, err)
		return
	}
	saved, err := s.settingsSt.SaveSecurityAlertConfig(r.Context(), in)
	if err != nil {
		s.recordAudit(r, "admin.security_alerts.update", "system_settings", "security_alerts", "failure", map[string]any{"reason": err.Error()})
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "admin.security_alerts.update", "system_settings", "security_alerts", "success", map[string]any{
		"enabled":     saved.Enabled,
		"has_webhook": saved.WebhookConfigured,
		"has_email":   saved.AlertEmail != "",
	})
	masked := *saved
	masked.WebhookURL = ""
	writeJSON(w, http.StatusOK, map[string]any{"config": masked})
}

func (s *Server) handleAdminListBlocklist(w http.ResponseWriter, r *http.Request) {
	bt := strings.TrimSpace(r.URL.Query().Get("type"))
	if strings.EqualFold(bt, "all") {
		bt = ""
	}
	entries, err := s.authSvc.ListBlocklist(r.Context(), bt)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidBlockTarget) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []auth.BlocklistEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleAdminAddBlocklistEntry(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		BlockType      string     `json:"block_type"`
		Target         string     `json:"target"`
		Reason         string     `json:"reason"`
		ExpiresAt      *time.Time `json:"expires_at"`
		ExpiresInHours int        `json:"expires_in_hours"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	exp := body.ExpiresAt
	if exp == nil && body.ExpiresInHours > 0 {
		t := time.Now().UTC().Add(time.Duration(body.ExpiresInHours) * time.Hour)
		exp = &t
	}
	var createdBy *uuid.UUID
	if sess != nil {
		uid := sess.UserID
		createdBy = &uid
	}
	entry, err := s.authSvc.AddBlocklistEntry(r.Context(), auth.AddBlocklistInput{
		BlockType: body.BlockType,
		Target:    body.Target,
		Reason:    body.Reason,
		ExpiresAt: exp,
		CreatedBy: createdBy,
	})
	if err != nil {
		s.recordAudit(r, "admin.blocklist.add", "security_blocklist", strings.TrimSpace(body.Target), "failure", map[string]any{
			"block_type": body.BlockType,
			"reason":     err.Error(),
		})
		if errors.Is(err, auth.ErrInvalidBlockTarget) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.blocklist.add", "security_blocklist", entry.ID.String(), "success", map[string]any{
		"block_type": entry.BlockType,
		"target":     entry.Target,
		"reason":     entry.Reason,
		"expires_at": entry.ExpiresAt,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"entry": entry})
}

func (s *Server) handleAdminRemoveBlocklistEntry(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid blocklist entry id")
		return
	}
	if err := s.authSvc.RemoveBlocklistEntry(r.Context(), id); err != nil {
		s.recordAudit(r, "admin.blocklist.remove", "security_blocklist", id.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrBlocklistNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.blocklist.remove", "security_blocklist", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminGetSecurityPosture(w http.ResponseWriter, r *http.Request) {
	posture, err := s.authSvc.GetSecurityPosture24h(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"posture": posture})
}

func (s *Server) handleAdminListAuditActions(w http.ResponseWriter, r *http.Request) {
	actions, err := s.authSvc.ListAuditActions(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"actions": actions})
}

type lazyHeaderResponseWriter struct {
	http.ResponseWriter
	commitHeaders func(http.Header)
	committed     bool
}

func (lw *lazyHeaderResponseWriter) ensureCommitted() {
	if lw.committed {
		return
	}
	lw.committed = true
	if lw.commitHeaders != nil {
		lw.commitHeaders(lw.Header())
	}
	lw.ResponseWriter.WriteHeader(http.StatusOK)
}

func (lw *lazyHeaderResponseWriter) Write(p []byte) (int, error) {
	lw.ensureCommitted()
	return lw.ResponseWriter.Write(p)
}

const maxBufferedAuditExportBytes = 8 << 20

type boundedSpillAuditWriter struct {
	buf       bytes.Buffer
	maxBuffer int
	spilled   bool
	spillTo   *lazyHeaderResponseWriter
}

func (bw *boundedSpillAuditWriter) Write(p []byte) (int, error) {
	if !bw.spilled {
		if bw.buf.Len()+len(p) <= bw.maxBuffer {
			return bw.buf.Write(p)
		}
		bw.spilled = true
		if bw.buf.Len() > 0 {
			if _, err := bw.spillTo.Write(bw.buf.Bytes()); err != nil {
				return 0, err
			}
			bw.buf.Reset()
		}
	}
	return bw.spillTo.Write(p)
}

func (s *Server) handleAdminExportAuditLogs(w http.ResponseWriter, r *http.Request) {
	filter, errMsg := parseAuditLogFilter(r)
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}

	filename := "bryfo-audit-logs-" + time.Now().UTC().Format("20060102-150405") + ".jsonl"
	lw := &lazyHeaderResponseWriter{
		ResponseWriter: w,
		commitHeaders: func(h http.Header) {
			h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
			h.Set("Content-Disposition", formatContentDisposition("attachment", filename))
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Cache-Control", "no-store")
			h.Set("Trailer", "X-Audit-Export-SHA256, X-Audit-Export-Count")
		},
	}
	bw := &boundedSpillAuditWriter{
		maxBuffer: maxBufferedAuditExportBytes,
		spillTo:   lw,
	}

	sumHex, count, err := s.authSvc.StreamAuditLogsJSONL(r.Context(), bw, filter)
	if err != nil {
		s.recordAudit(r, "admin.audit_logs.export", "audit_logs", "jsonl", "failure", map[string]any{"reason": err.Error()})
		if !lw.committed {
			w.Header().Del("Trailer")
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	countStr := strconv.Itoa(count)
	if !bw.spilled {
		// Standard response headers (< 8 MiB) so browser fetch() res.headers can read SHA-256 and row count directly.
		h := w.Header()
		h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
		h.Set("Content-Disposition", formatContentDisposition("attachment", filename))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Audit-Export-SHA256", sumHex)
		h.Set("X-Audit-Export-Count", countStr)
		w.WriteHeader(http.StatusOK)
		if bw.buf.Len() > 0 {
			_, _ = w.Write(bw.buf.Bytes())
		}
	} else {
		w.Header().Set("X-Audit-Export-SHA256", sumHex)
		w.Header().Set("X-Audit-Export-Count", countStr)
	}

	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	s.recordAudit(r.WithContext(auditCtx), "admin.audit_logs.export", "audit_logs", "jsonl", "success", map[string]any{
		"count":    count,
		"sha256":   sumHex,
		"filename": filename,
	})
}

func parseAuditLogFilter(r *http.Request) (auth.AuditLogFilter, string) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	action := strings.TrimSpace(q.Get("action"))
	if strings.EqualFold(action, "all") {
		action = ""
	}
	status := strings.TrimSpace(q.Get("status"))
	if strings.EqualFold(status, "all") {
		status = ""
	}
	ipAddr := strings.TrimSpace(q.Get("ip_address"))
	if ipAddr == "" {
		ipAddr = strings.TrimSpace(q.Get("ip"))
	}
	searchQ := strings.TrimSpace(q.Get("q"))
	if searchQ == "" {
		searchQ = strings.TrimSpace(q.Get("query"))
	}

	filter := auth.AuditLogFilter{
		Action:        action,
		Status:        status,
		IPAddress:     ipAddr,
		Query:         searchQ,
		SessionIDHash: strings.ToLower(strings.TrimSpace(q.Get("session_id_hash"))),
		Limit:         limit,
		Offset:        offset,
	}

	if rawActor := strings.TrimSpace(q.Get("actor_user_id")); rawActor != "" {
		uid, err := uuid.Parse(rawActor)
		if err != nil {
			return filter, "invalid actor_user_id"
		}
		filter.ActorUserID = &uid
	}
	if rawTokenID := strings.TrimSpace(q.Get("token_id")); rawTokenID != "" {
		tid, err := uuid.Parse(rawTokenID)
		if err != nil {
			return filter, "invalid token_id"
		}
		filter.TokenID = &tid
	}
	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		ts, ok := parseFlexibleAuditTime(rawFrom, false)
		if !ok {
			return filter, "invalid from timestamp"
		}
		filter.From = &ts
	}
	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		ts, ok := parseFlexibleAuditTime(rawTo, true)
		if !ok {
			return filter, "invalid to timestamp"
		}
		filter.To = &ts
	}
	return filter, ""
}

func parseFlexibleAuditTime(raw string, endOfDay bool) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	if d, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			return d.UTC().Add(24*time.Hour - time.Nanosecond), true
		}
		return d.UTC(), true
	}
	if unixVal, err := strconv.ParseInt(raw, 10, 64); err == nil && unixVal > 0 {
		if unixVal > 1_000_000_000_000 {
			return time.UnixMilli(unixVal).UTC(), true
		}
		return time.Unix(unixVal, 0).UTC(), true
	}
	return time.Time{}, false
}
