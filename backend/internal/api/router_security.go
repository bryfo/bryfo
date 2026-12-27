package api

import (
	"errors"
	"io"
	"net/http"

	"bryfo/internal/auth"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) registerSecurityRoutes(r chi.Router) {
	r.Patch("/auth/profile", s.handleUpdateProfile)
	r.Patch("/auth/password", s.handleChangePassword)
	r.With(s.requireStepUp).Post("/auth/totp/recovery-codes", s.handleRegenerateRecoveryCodes)
	r.Get("/security/sessions", s.handleListMySessions)
	r.Delete("/security/sessions/{hash}", s.handleRevokeMySession)
	s.registerAuthenticatedPasskeyRoutes(r)
}

func (s *Server) registerSecurityAdminRoutes(r chi.Router) {
	r.With(s.withAdminStepUp).Post("/users/{id}/status", s.handleAdminSetUserStatus)
	r.With(s.withAdminStepUp).Post("/users/{id}/reset-password", s.handleAdminResetPassword)
	r.With(s.withAdminStepUp).Post("/users/{id}/revoke-sessions", s.handleAdminRevokeUserSessions)
	r.Get("/audit-logs", s.handleListAuditLogs)
	s.registerAdminBlueTeamRoutes(r)
}

func writeDecodeErr(w http.ResponseWriter, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeErr(w, http.StatusRequestEntityTooLarge, "request body exceeds maximum allowed size")
		return
	}
	writeErr(w, http.StatusBadRequest, err.Error())
}

func (s *Server) recordAudit(r *http.Request, action, targetType, targetID, status string, meta map[string]any) {
	if s == nil || s.authSvc == nil {
		return
	}
	var actorID *uuid.UUID
	actorEmail := ""
	if sess := auth.SessionFromContext(r.Context()); sess != nil {
		uid := sess.UserID
		actorID = &uid
		actorEmail = sess.Email
	}
	s.recordAuditWithActor(r, actorID, actorEmail, action, targetType, targetID, status, meta)
}

func (s *Server) recordAuditWithActor(r *http.Request, actorID *uuid.UUID, actorEmail, action, targetType, targetID, status string, meta map[string]any) {
	if s == nil || s.authSvc == nil {
		return
	}
	s.authSvc.RecordAudit(r.Context(), auth.AuditEvent{
		ActorUserID: actorID,
		ActorEmail:  actorEmail,
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		IPAddress:   clientIPFromRequest(r),
		UserAgent:   r.UserAgent(),
		Status:      status,
		Metadata:    meta,
	})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	if s.loadSitePolicy(r).EmergencyReadOnly {
		writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", "site is currently in emergency read-only mode", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		DisplayName string `json:"display_name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	user, err := s.authSvc.UpdateDisplayName(r.Context(), sess.UserID, body.DisplayName)
	if err != nil {
		s.recordAudit(r, "auth.profile.update", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrInvalidDisplayName):
			writeAPIError(w, http.StatusBadRequest, "INVALID_DISPLAY_NAME", err.Error(), nil)
		case errors.Is(err, auth.ErrUserNotFound):
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", err.Error(), nil)
		default:
			writeErr(w, http.StatusInternalServerError, "failed to update profile")
		}
		return
	}
	s.recordAudit(r, "auth.profile.update", "user", sess.UserID.String(), "success", map[string]any{
		"display_name": user.DisplayName,
	})
	rpID, _, _ := s.authSvc.ResolveWebAuthnRP()
	writeJSON(w, http.StatusOK, map[string]any{
		"user":            user,
		"rp_id":           rpID,
		"passkey_user_id": auth.EncodePasskeyUserID(user.ID),
	})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		CurrentPassword string `json:"current_password"`
		OldPassword     string `json:"old_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	currentPwd := body.CurrentPassword
	if currentPwd == "" {
		currentPwd = body.OldPassword
	}
	currentSID := ""
	if c, err := r.Cookie(auth.SessionCookieName); err == nil {
		currentSID = c.Value
	}

	err := s.authSvc.ChangePasswordWithIP(r.Context(), sess.UserID, currentPwd, body.NewPassword, currentSID, s.clientIP(r))
	if err != nil {
		s.recordAudit(r, "auth.password.change", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeErr(w, http.StatusUnauthorized, "current password is incorrect")
		case errors.Is(err, auth.ErrWeakPassword):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.recordAudit(r, "auth.password.change", "user", sess.UserID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if r.Body != nil {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeDecodeErr(w, err)
			return
		}
	}
	codes, err := s.authSvc.RegenerateRecoveryCodesVerified(r.Context(), sess.UserID, body.Password, body.TOTPCode, s.clientIP(r))
	if err != nil {
		s.recordAudit(r, "auth.totp.recovery_regenerated", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPReplayed):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REPLAYED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPRequired):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REQUIRED", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidTOTP):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_TOTP", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeErr(w, http.StatusUnauthorized, "invalid password")
		case errors.Is(err, auth.ErrTOTPNotEnabled):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(r, "auth.totp.recovery_regenerated", "user", sess.UserID.String(), "success", map[string]any{"count": len(codes)})
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Server) handleAdminSetUserStatus(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var body struct {
		IsActive *bool `json:"is_active"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if body.IsActive == nil {
		writeErr(w, http.StatusBadRequest, "is_active is required")
		return
	}
	user, err := s.authSvc.AdminSetUserStatus(r.Context(), sess.UserID, targetID, *body.IsActive)
	if err != nil {
		s.recordAudit(r, "admin.user.status", "user", targetID.String(), "failure", map[string]any{
			"is_active": *body.IsActive,
			"reason":    err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrCannotDisableSelf):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, auth.ErrSoleAdmin):
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot disable the last active administrator account", nil)
		case errors.Is(err, auth.ErrUserNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	auditMeta := map[string]any{
		"is_active": *body.IsActive,
	}
	if !*body.IsActive {
		containment := map[string]any{
			"sessions_revoked": true,
		}
		if s.sseHub != nil {
			if cErr := s.sseHub.DisconnectUser(r.Context(), targetID); cErr != nil {
				containment["sse_disconnected"] = false
				containment["sse_error"] = cErr.Error()
			} else {
				containment["sse_disconnected"] = true
			}
		}
		if s.mailSvc != nil {
			if cErr := s.mailSvc.ContainmentFreezeUserMail(r.Context(), targetID); cErr != nil {
				containment["mail_frozen"] = false
				containment["mail_error"] = cErr.Error()
			} else {
				containment["mail_frozen"] = true
			}
		}
		if s.toolSvc != nil {
			if rejected, cErr := s.toolSvc.RejectAllPendingActionsForUser(r.Context(), targetID); cErr != nil {
				containment["mcp_pending_rejected_error"] = cErr.Error()
			} else {
				containment["mcp_pending_rejected"] = rejected
			}
		}
		if revokedTokens, cErr := s.authSvc.RevokeAllUserAPITokens(r.Context(), targetID); cErr != nil {
			containment["api_tokens_revoked_error"] = cErr.Error()
		} else {
			containment["api_tokens_revoked"] = revokedTokens
		}
		if s.mailserverSvc != nil {
			if queued, cErr := s.mailserverSvc.HandleUserStatusChanged(r.Context(), sess.UserID, targetID, false); cErr != nil {
				containment["managed_mailboxes_suspended_error"] = cErr.Error()
				s.recordAudit(r, "admin.user.status", "user", targetID.String(), "failure", auditMeta)
				writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "user disabled locally but failed to schedule managed mailbox suspension", nil)
				return
			} else {
				containment["managed_mailboxes_suspended"] = queued
			}
		}
		auditMeta["containment"] = containment
	} else if s.mailserverSvc != nil {
		queued, cErr := s.mailserverSvc.HandleUserStatusChanged(r.Context(), sess.UserID, targetID, true)
		if cErr != nil {
			auditMeta["managed_mailboxes_restore_error"] = cErr.Error()
			s.recordAudit(r, "admin.user.status", "user", targetID.String(), "failure", auditMeta)
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "user re-enabled locally but failed to schedule managed mailbox restoration", nil)
			return
		}
		if queued > 0 {
			auditMeta["managed_mailboxes_restored"] = queued
		}
	}

	s.recordAudit(r, "admin.user.status", "user", targetID.String(), "success", auditMeta)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var body struct {
		NewPassword string `json:"new_password"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	newPwd := body.NewPassword
	if newPwd == "" {
		newPwd = body.Password
	}
	if err := s.authSvc.AdminResetPassword(r.Context(), targetID, newPwd); err != nil {
		s.recordAudit(r, "admin.user.reset_password", "user", targetID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrWeakPassword):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, auth.ErrUserNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.recordAudit(r, "admin.user.reset_password", "user", targetID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	revoked, err := s.authSvc.AdminRevokeUserSessions(r.Context(), targetID)
	if err != nil {
		s.recordAudit(r, "admin.user.revoke_sessions", "user", targetID.String(), "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.user.revoke_sessions", "user", targetID.String(), "success", map[string]any{"revoked_count": revoked})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked_count": revoked})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	filter, errMsg := parseAuditLogFilter(r)
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}

	logs, total, err := s.authSvc.ListAuditLogs(r.Context(), filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":   logs,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}
