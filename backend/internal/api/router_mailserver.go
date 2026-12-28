//go:build !mobile && !local_lite

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"bryfo/internal/auth"
	"bryfo/internal/mailserver"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// WithMailServerService injects the optional managed mailserver control plane into the HTTP router.
func WithMailServerService(svc *mailserver.Service) RouterOption {
	return func(s *Server) {
		s.mailserverSvc = svc
	}
}

func mailserverNoStoreMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerMailServerAdminRoutes(r chi.Router) {
	r.Route("/mailserver", func(r chi.Router) {
		r.Use(mailserverNoStoreMiddleware)
		r.Get("/config", s.handleAdminMailServerGetConfig)
		r.With(s.withAdminStepUp).Put("/config", s.handleAdminMailServerSaveConfig)
		r.With(s.withAdminStepUp).Post("/test", s.handleAdminMailServerTest)

		r.Get("/domains", s.handleAdminMailServerListDomains)
		r.With(s.withAdminStepUp).Post("/domains", s.handleAdminMailServerCreateDomain)
		r.With(s.withAdminStepUp).Patch("/domains/{id}", s.handleAdminMailServerPatchDomain)
		r.With(s.withAdminStepUp).Delete("/domains/{id}", s.handleAdminMailServerDeleteDomain)
		r.With(s.withAdminStepUp).Post("/domains/{id}/verify-dns", s.handleAdminMailServerVerifyDNS)

		r.Get("/mailboxes", s.handleAdminMailServerListMailboxes)
		r.With(s.withAdminStepUp).Post("/mailboxes", s.handleAdminMailServerAssignMailbox)
		r.With(s.withAdminStepUp).Patch("/mailboxes/{id}", s.handleAdminMailServerPatchMailbox)
		r.With(s.withAdminStepUp).Delete("/mailboxes/{id}", s.handleAdminMailServerDeleteMailbox)

		r.Get("/cleanup-tasks", s.handleAdminMailServerListOperations)
		r.Get("/cleanup-tasks/{id}", s.handleAdminMailServerGetOperation)
	})
}

func (s *Server) registerMailServerUserRoutes(r chi.Router) {
	r.Route("/mailserver", func(r chi.Router) {
		r.Use(mailserverNoStoreMiddleware)
		r.Get("/claimable-domains", s.handleUserMailServerClaimableDomains)
		r.Post("/claim", s.handleUserMailServerClaim)
		r.With(s.requireStepUp).Post("/mailboxes/{id}/reset-client-password", s.handleUserMailServerResetClientPassword)
		r.With(s.requireStepUp).Delete("/mailboxes/{id}", s.handleUserMailServerDeleteMailbox)
		r.Get("/cleanup-tasks/{id}", s.handleUserMailServerGetOperation)
	})
}

func decodeStrictJSON(r *http.Request, dst any, allowEmpty bool) error {
	if r.Body == nil {
		if allowEmpty {
			return nil
		}
		return errors.New("request body is required")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > MaxJSONBodyBytes {
		return errors.New("request body too large")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		if allowEmpty {
			return nil
		}
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing JSON content")
	}
	return nil
}

func writeMailServerErr(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if de, ok := mailserver.AsDomainError(err); ok {
		writeAPIError(w, de.Status, de.Code, de.Message, de.Details)
		return
	}
	if writeBillingDomainError(w, err) {
		return
	}
	writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "mailserver operation failed", nil)
}

func parsePageParams(r *http.Request) (int, int, error) {
	limit := mailserver.DefaultPageLimit
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > mailserver.MaxPageLimit {
			return 0, 0, errors.New("limit must be an integer between 1 and 100")
		}
		limit = v
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer")
		}
		offset = v
	}
	return limit, offset, nil
}

func (s *Server) ensureMailServerService(w http.ResponseWriter) bool {
	if s.mailserverSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "MAILSERVER_UNAVAILABLE", "mailserver service is not initialized", nil)
		return false
	}
	return true
}

// --- Admin Handlers ---

func (s *Server) handleAdminMailServerGetConfig(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	res, err := s.mailserverSvc.GetConfig(r.Context())
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminMailServerSaveConfig(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	var body mailserver.ConfigInput
	if err := decodeStrictJSON(r, &body, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	res, err := s.mailserverSvc.SaveConfig(r.Context(), body)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.config.update", "mailserver", "config", "failure", map[string]any{
			"provider_kind": body.ProviderKind,
			"enabled":       body.Enabled,
		})
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.config.update", "mailserver", "config", "success", map[string]any{
		"provider_kind":   body.ProviderKind,
		"public_hostname": body.PublicHostname,
		"enabled":         body.Enabled,
		"secret_updated":  body.AdminSecret != nil,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminMailServerTest(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	var body struct {
		Config *mailserver.ConfigInput `json:"config,omitempty"`
	}
	if err := decodeStrictJSON(r, &body, true); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	res, err := s.mailserverSvc.TestConnection(r.Context(), body.Config)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.test", "mailserver", "config", "failure", map[string]any{"draft": body.Config != nil})
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.test", "mailserver", "config", "success", map[string]any{"draft": body.Config != nil})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminMailServerListDomains(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	limit, offset, err := parsePageParams(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	page, err := s.mailserverSvc.ListDomains(r.Context(), limit, offset)
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleAdminMailServerCreateDomain(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var body mailserver.DomainCreate
	if err := decodeStrictJSON(r, &body, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	accepted, err := s.mailserverSvc.CreateDomain(r.Context(), sess.UserID, idemKey, body)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.domain.create", "mailserver_domain", strings.TrimSpace(body.Domain), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.domain.create", "mailserver_domain", accepted.DomainID.String(), "success", map[string]any{
		"domain":       strings.ToLower(strings.TrimSpace(body.Domain)),
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleAdminMailServerPatchDomain(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid domain id", map[string]any{"field": "id"})
		return
	}
	var body mailserver.DomainPatch
	if err := decodeStrictJSON(r, &body, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	dom, err := s.mailserverSvc.UpdateDomain(r.Context(), id, body)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.domain.update", "mailserver_domain", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.domain.update", "mailserver_domain", id.String(), "success", map[string]any{
		"allocation_mode": dom.AllocationMode,
		"min_plan_id":     dom.MinPlanID,
		"is_active":       dom.IsActive,
	})
	writeJSON(w, http.StatusOK, dom)
}

func (s *Server) handleAdminMailServerDeleteDomain(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid domain id", map[string]any{"field": "id"})
		return
	}
	accepted, err := s.mailserverSvc.DeleteDomain(r.Context(), sess.UserID, id)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.domain.delete", "mailserver_domain", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.domain.delete", "mailserver_domain", id.String(), "success", map[string]any{
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleAdminMailServerVerifyDNS(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid domain id", map[string]any{"field": "id"})
		return
	}
	dom, err := s.mailserverSvc.VerifyDomainDNS(r.Context(), id)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.domain.verify_dns", "mailserver_domain", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.domain.verify_dns", "mailserver_domain", id.String(), "success", map[string]any{
		"dns_verified": dom.DNSVerified,
	})
	writeJSON(w, http.StatusOK, dom)
}

func (s *Server) handleAdminMailServerListMailboxes(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	limit, offset, err := parsePageParams(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	var domainID, userID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("domain_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid domain_id", map[string]any{"field": "domain_id"})
			return
		}
		domainID = &id
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("user_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid user_id", map[string]any{"field": "user_id"})
			return
		}
		userID = &id
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	page, err := s.mailserverSvc.ListAdminMailboxes(r.Context(), limit, offset, domainID, userID, status, q)
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleAdminMailServerAssignMailbox(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var body mailserver.MailboxAssign
	if err := decodeStrictJSON(r, &body, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	accepted, err := s.mailserverSvc.AssignMailbox(r.Context(), sess.UserID, idemKey, body)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.mailbox.assign", "managed_mailbox", body.UserID.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.mailbox.assign", "managed_mailbox", accepted.MailboxID.String(), "success", map[string]any{
		"user_id":      body.UserID.String(),
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleAdminMailServerPatchMailbox(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid mailbox id", map[string]any{"field": "id"})
		return
	}
	var body mailserver.MailboxPatch
	if err := decodeStrictJSON(r, &body, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	accepted, err := s.mailserverSvc.UpdateMailbox(r.Context(), sess.UserID, id, body)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.mailbox.update", "managed_mailbox", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.mailbox.update", "managed_mailbox", id.String(), "success", map[string]any{
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleAdminMailServerDeleteMailbox(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid mailbox id", map[string]any{"field": "id"})
		return
	}
	accepted, err := s.mailserverSvc.DeleteMailbox(r.Context(), sess.UserID, id, true)
	if err != nil {
		s.recordAudit(r, "admin.mailserver.mailbox.delete", "managed_mailbox", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "admin.mailserver.mailbox.delete", "managed_mailbox", id.String(), "success", map[string]any{
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleAdminMailServerListOperations(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	limit, offset, err := parsePageParams(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	page, err := s.mailserverSvc.ListOperations(r.Context(), limit, offset, status, kind)
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleAdminMailServerGetOperation(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid operation id", map[string]any{"field": "id"})
		return
	}
	op, err := s.mailserverSvc.GetOperation(r.Context(), id, sess.UserID, true)
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, op)
}

// --- User Handlers ---

func (s *Server) handleUserMailServerClaimableDomains(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	res, err := s.mailserverSvc.ListClaimableDomains(r.Context(), sess.UserID)
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUserMailServerClaim(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var body mailserver.MailboxClaim
	if err := decodeStrictJSON(r, &body, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	accepted, err := s.mailserverSvc.ClaimMailbox(r.Context(), sess.UserID, idemKey, body)
	if err != nil {
		s.recordAudit(r, "mailserver.mailbox.claim", "managed_mailbox", body.DomainID.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "mailserver.mailbox.claim", "managed_mailbox", accepted.MailboxID.String(), "success", map[string]any{
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleUserMailServerResetClientPassword(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid mailbox id", map[string]any{"field": "id"})
		return
	}
	res, err := s.mailserverSvc.ResetExternalClientPassword(r.Context(), sess.UserID, id)
	if err != nil {
		s.recordAudit(r, "mailserver.mailbox.reset_client_password", "managed_mailbox", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	// Never record the one-time password in audit logs.
	s.recordAudit(r, "mailserver.mailbox.reset_client_password", "managed_mailbox", id.String(), "success", nil)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUserMailServerDeleteMailbox(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid mailbox id", map[string]any{"field": "id"})
		return
	}
	accepted, err := s.mailserverSvc.DeleteMailbox(r.Context(), sess.UserID, id, false)
	if err != nil {
		s.recordAudit(r, "mailserver.mailbox.delete", "managed_mailbox", id.String(), "failure", nil)
		writeMailServerErr(w, err)
		return
	}
	s.recordAudit(r, "mailserver.mailbox.delete", "managed_mailbox", id.String(), "success", map[string]any{
		"operation_id": accepted.OperationID.String(),
	})
	w.Header().Set("Location", accepted.StatusURL)
	writeJSON(w, http.StatusAccepted, accepted)
}

func (s *Server) handleUserMailServerGetOperation(w http.ResponseWriter, r *http.Request) {
	if !s.ensureMailServerService(w) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid operation id", map[string]any{"field": "id"})
		return
	}
	op, err := s.mailserverSvc.GetOperation(r.Context(), id, sess.UserID, false)
	if err != nil {
		writeMailServerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, op)
}
