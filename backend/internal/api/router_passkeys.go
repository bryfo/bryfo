package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"bryfo/internal/auth"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) requirePasskeysEnabled(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isLocalMode() {
			writeAPIError(w, http.StatusForbidden, "LOCAL_SINGLE_USER", "passkeys are disabled in local single-user mode", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerPublicPasskeyRoutes(r chi.Router) {
	r.With(s.requirePasskeysEnabled).Post("/auth/passkeys/login/begin", s.handlePasskeyLoginBegin)
	r.With(s.requirePasskeysEnabled).Post("/auth/passkeys/login/finish", s.handlePasskeyLoginFinish)
}

func (s *Server) registerAuthenticatedPasskeyRoutes(r chi.Router) {
	r.With(s.requirePasskeysEnabled).Get("/auth/passkeys", s.handleListPasskeys)
	r.With(s.requirePasskeysEnabled, s.requireStepUp).Post("/auth/passkeys/register/begin", s.handlePasskeyRegisterBegin)
	r.With(s.requirePasskeysEnabled, s.requireStepUp).Post("/auth/passkeys/register/finish", s.handlePasskeyRegisterFinish)
	r.With(s.requirePasskeysEnabled).Patch("/auth/passkeys/{id}", s.handleRenamePasskey)
	r.With(s.requirePasskeysEnabled, s.requireStepUp).Delete("/auth/passkeys/{id}", s.handleDeletePasskey)
	r.With(s.requirePasskeysEnabled).Post("/auth/passkeys/step-up/begin", s.handlePasskeyStepUpBegin)
	r.With(s.requirePasskeysEnabled).Post("/auth/passkeys/step-up/finish", s.handlePasskeyStepUpFinish)
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	resp, err := s.authSvc.ListPasskeys(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to load passkeys")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.effectiveRedis() == nil {
		if err := s.authSvc.CheckPasskeyActionRateLimit(r.Context(), "register_begin", sess.UserID, s.clientIP(r), 15, 15*time.Minute); err != nil {
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
			return
		}
	}
	var body struct {
		Promotion bool `json:"promotion"`
	}
	if r.Body != nil {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeDecodeErr(w, err)
			return
		}
	}
	challengeID, options, err := s.authSvc.BeginPasskeyRegistration(r.Context(), sess.UserID, body.Promotion)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrWebAuthnUnavailable):
			writeAPIError(w, http.StatusServiceUnavailable, "WEBAUTHN_UNAVAILABLE", err.Error(), nil)
		default:
			if s.logger != nil {
				s.logger.Error("passkey register begin failed", "user_id", sess.UserID, "err", err)
			}
			writeErr(w, http.StatusInternalServerError, "failed to start passkey registration")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": challengeID,
		"options":      options,
	})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		ChallengeID string          `json:"challenge_id"`
		Name        string          `json:"name"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if len(body.Credential) == 0 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "credential payload is required", nil)
		return
	}
	rec, err := s.authSvc.FinishPasskeyRegistration(r.Context(), sess.UserID, body.ChallengeID, body.Name, body.Credential)
	if err != nil {
		s.recordAudit(r, "auth.passkey.registered", "passkey", "", "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrWebAuthnUnavailable):
			writeAPIError(w, http.StatusServiceUnavailable, "WEBAUTHN_UNAVAILABLE", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyAlreadyExists):
			writeAPIError(w, http.StatusConflict, "PASSKEY_ALREADY_EXISTS", err.Error(), nil)
		case errors.Is(err, auth.ErrInvalidPasskeyName):
			writeAPIError(w, http.StatusBadRequest, "INVALID_PASSKEY_NAME", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyChallengeInvalid), errors.Is(err, auth.ErrInvalidCredentials):
			writeAPIError(w, http.StatusBadRequest, "PASSKEY_VERIFY_FAILED", err.Error(), nil)
		default:
			if s.logger != nil {
				s.logger.Error("passkey register finish failed", "user_id", sess.UserID, "err", err)
			}
			writeErr(w, http.StatusInternalServerError, "failed to verify passkey registration")
		}
		return
	}
	s.recordAudit(r, "auth.passkey.registered", "passkey", rec.ID.String(), "success", map[string]any{
		"name":   rec.Name,
		"aaguid": rec.AAGUID,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": rec})
}

func (s *Server) handleRenamePasskey(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	passkeyID, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid passkey id", nil)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	rec, err := s.authSvc.RenamePasskey(r.Context(), sess.UserID, passkeyID, body.Name)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidPasskeyName):
			writeAPIError(w, http.StatusBadRequest, "INVALID_PASSKEY_NAME", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyNotFound):
			writeAPIError(w, http.StatusNotFound, "PASSKEY_NOT_FOUND", err.Error(), nil)
		default:
			writeErr(w, http.StatusInternalServerError, "failed to rename passkey")
		}
		return
	}
	s.recordAudit(r, "auth.passkey.renamed", "passkey", rec.ID.String(), "success", map[string]any{"name": rec.Name})
	writeJSON(w, http.StatusOK, map[string]any{"passkey": rec})
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	passkeyID, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid passkey id", nil)
		return
	}
	if err := s.authSvc.DeletePasskey(r.Context(), sess.UserID, passkeyID); err != nil {
		switch {
		case errors.Is(err, auth.ErrPasskeyNotFound):
			writeAPIError(w, http.StatusNotFound, "PASSKEY_NOT_FOUND", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyLastFactor):
			writeAPIError(w, http.StatusConflict, "PASSKEY_LAST_FACTOR", err.Error(), nil)
		default:
			writeErr(w, http.StatusInternalServerError, "failed to delete passkey")
		}
		return
	}
	s.recordAudit(r, "auth.passkey.deleted", "passkey", passkeyID.String(), "success", nil)
	listResp, err := s.authSvc.ListPasskeys(r.Context(), sess.UserID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"rp_id":           listResp.RPID,
		"passkey_user_id": listResp.PasskeyUserID,
		"passkeys":        listResp.Passkeys,
	})
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	challengeID, options, err := s.authSvc.BeginPasskeyLogin(r.Context(), ip)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrWebAuthnUnavailable):
			writeAPIError(w, http.StatusServiceUnavailable, "WEBAUTHN_UNAVAILABLE", err.Error(), nil)
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		default:
			if s.logger != nil {
				s.logger.Error("passkey login begin failed", "err", err)
			}
			writeErr(w, http.StatusInternalServerError, "failed to start passkey sign-in")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": challengeID,
		"options":      options,
	})
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChallengeID string          `json:"challenge_id"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if len(body.Credential) == 0 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "credential payload is required", nil)
		return
	}
	ip := s.clientIP(r)
	sess, user, err := s.authSvc.FinishPasskeyLogin(r.Context(), body.ChallengeID, body.Credential, ip, r.UserAgent())
	if err != nil {
		s.recordAuditWithActor(r, nil, "", "auth.login", "session", "", "failure", map[string]any{
			"method": "passkey",
			"reason": err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrWebAuthnUnavailable):
			writeAPIError(w, http.StatusServiceUnavailable, "WEBAUTHN_UNAVAILABLE", err.Error(), nil)
		case errors.Is(err, auth.ErrIPBlocked):
			writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyNotFound):
			// Explicit HTTP 404 per passkey-authentication spec so client invokes Signal API signalUnknownCredential.
			writeAPIError(w, http.StatusNotFound, "PASSKEY_NOT_FOUND", "passkey credential not found", nil)
		case errors.Is(err, auth.ErrUserDisabled):
			writeAPIError(w, http.StatusForbidden, "USER_DISABLED", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyChallengeInvalid), errors.Is(err, auth.ErrInvalidCredentials):
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "passkey verification failed", nil)
		default:
			if s.logger != nil {
				s.logger.Error("passkey login finish failed", "err", err)
			}
			writeErr(w, http.StatusInternalServerError, "passkey sign-in failed")
		}
		return
	}
	if oldCookie, cErr := r.Cookie(auth.SessionCookieName); cErr == nil {
		if oldSID := strings.TrimSpace(oldCookie.Value); oldSID != "" && oldSID != sess.SessionID {
			_ = s.authSvc.RevokeSessionWithReason(r.Context(), oldSID, "login_session_rotated")
		}
	}
	if user != nil {
		if s.billingSvc != nil {
			_ = s.billingSvc.EnsureUserBilling(r.Context(), user.ID)
		}
		uid := user.ID
		s.recordAuditWithActor(r, &uid, user.Email, "auth.login", "session", "", "success", map[string]any{"method": "passkey"})
	}
	s.authSvc.SetSessionCookie(w, sess.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handlePasskeyStepUpBegin(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.effectiveRedis() == nil {
		if err := s.authSvc.CheckPasskeyActionRateLimit(r.Context(), "stepup_begin", sess.UserID, s.clientIP(r), 15, 15*time.Minute); err != nil {
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
			return
		}
	}
	challengeID, options, err := s.authSvc.BeginPasskeyStepUp(r.Context(), sess.UserID, sess.SessionID)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrWebAuthnUnavailable):
			writeAPIError(w, http.StatusServiceUnavailable, "WEBAUTHN_UNAVAILABLE", err.Error(), nil)
		case errors.Is(err, auth.ErrNoPasskeysRegistered):
			writeAPIError(w, http.StatusBadRequest, "NO_PASSKEYS", err.Error(), nil)
		default:
			if s.logger != nil {
				s.logger.Error("passkey step-up begin failed", "user_id", sess.UserID, "err", err)
			}
			writeErr(w, http.StatusInternalServerError, "failed to start passkey verification")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": challengeID,
		"options":      options,
	})
}

func (s *Server) handlePasskeyStepUpFinish(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		ChallengeID string          `json:"challenge_id"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if len(body.Credential) == 0 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "credential payload is required", nil)
		return
	}
	token, ttl, err := s.authSvc.FinishPasskeyStepUp(r.Context(), sess.UserID, sess.SessionID, body.ChallengeID, body.Credential, clientIPFromRequest(r))
	if err != nil {
		s.recordAudit(r, "auth.step_up", "user", sess.UserID.String(), "failure", map[string]any{
			"method": "passkey",
			"reason": err.Error(),
		})
		switch {
		case errors.Is(err, auth.ErrFeatureUnavailableInLocalMode):
			writeAPIError(w, http.StatusServiceUnavailable, "FEATURE_UNAVAILABLE_IN_LOCAL_MODE", err.Error(), nil)
		case errors.Is(err, auth.ErrWebAuthnUnavailable):
			writeAPIError(w, http.StatusServiceUnavailable, "WEBAUTHN_UNAVAILABLE", err.Error(), nil)
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrPasskeyNotFound):
			writeAPIError(w, http.StatusNotFound, "PASSKEY_NOT_FOUND", "passkey credential not found", nil)
		case errors.Is(err, auth.ErrPasskeyOwnershipMismatch):
			writeAPIError(w, http.StatusForbidden, "PASSKEY_OWNERSHIP_MISMATCH", err.Error(), nil)
		default:
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "passkey verification failed", nil)
		}
		return
	}
	s.recordAudit(r, "auth.step_up", "user", sess.UserID.String(), "success", map[string]any{"method": "passkey"})
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_in": ttl})
}
