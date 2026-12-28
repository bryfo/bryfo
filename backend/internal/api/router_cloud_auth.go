//go:build !mobile && !local_lite

package api

import (
	"errors"
	"net/http"
	"strings"

	"bryfo/internal/auth"
)

func (s *Server) registerPublicCloudAuthRoutes(r interface {
	Post(pattern string, h http.HandlerFunc)
}) {
	r.Post("/auth/send-code", s.handleSendVerificationCode)
	r.Post("/auth/forgot-password", s.handleForgotPassword)
	r.Post("/auth/reset-password", s.handleResetPassword)
}

func (s *Server) handleSendVerificationCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email          string `json:"email"`
		Purpose        string `json:"purpose"` // "register" | "reset_password"
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	if body.Purpose == "" {
		body.Purpose = "register"
	}
	if body.Purpose == "register" {
		pol := s.loadSitePolicy(r)
		if pol.EmergencyReadOnly {
			writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", "service is currently in emergency read-only mode", nil)
			return
		}
		if pol.InviteAndOIDCRegisterPaused {
			writeAPIError(w, http.StatusServiceUnavailable, "REGISTRATION_PAUSED", "new account registration is temporarily paused by administrator", nil)
			return
		}
		if !pol.OpenRegistration {
			writeAPIError(w, http.StatusForbidden, "REGISTRATION_CLOSED", "open self-registration is disabled on this instance", nil)
			return
		}
	}
	ip := clientIPFromRequest(r)
	if err := s.authSvc.VerifyTurnstile(r.Context(), body.TurnstileToken, ip); err != nil {
		writeAPIError(w, http.StatusBadRequest, "TURNSTILE_FAILED", err.Error(), nil)
		return
	}
	if err := s.authSvc.SendVerificationCode(r.Context(), body.Email, body.Purpose, ip); err != nil {
		switch {
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrEmailDomainBlocked):
			writeAPIError(w, http.StatusForbidden, "EMAIL_DOMAIN_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrSMTPNotConfigured):
			writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", err.Error(), nil)
		default:
			writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email          string `json:"email"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	ip := clientIPFromRequest(r)
	if err := s.authSvc.VerifyTurnstile(r.Context(), body.TurnstileToken, ip); err != nil {
		writeAPIError(w, http.StatusBadRequest, "TURNSTILE_FAILED", err.Error(), nil)
		return
	}
	if err := s.authSvc.SendVerificationCode(r.Context(), body.Email, "reset_password", ip); err != nil {
		if errors.Is(err, auth.ErrIPBlocked) {
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
			return
		}
		if errors.Is(err, auth.ErrRateLimited) {
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
			return
		}
		if errors.Is(err, auth.ErrSMTPNotConfigured) {
			writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", err.Error(), nil)
			return
		}
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	if err := s.authSvc.ResetPasswordWithCode(r.Context(), body.Email, body.Code, body.NewPassword); err != nil {
		switch {
		case errors.Is(err, auth.ErrEmailNotVerified):
			emailNorm := strings.ToLower(strings.TrimSpace(body.Email))
			s.recordAuditWithActor(r, nil, emailNorm, "auth.verify_code.failed", "verification_token", emailNorm, "failure", map[string]any{
				"purpose": "reset_password",
				"reason":  err.Error(),
			})
			writeAPIError(w, http.StatusBadRequest, "EMAIL_NOT_VERIFIED", err.Error(), nil)
		case errors.Is(err, auth.ErrWeakPassword):
			writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		default:
			writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		}
		return
	}
	s.recordAuditWithActor(r, nil, strings.TrimSpace(body.Email), "auth.password_reset", "user", "", "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
