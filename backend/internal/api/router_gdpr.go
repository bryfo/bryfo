package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"bryfo/internal/auth"
	"bryfo/internal/mail"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) registerGDPRRoutes(r chi.Router) {
	r.With(s.requireStepUp).Post("/auth/account/delete", s.handleDeleteMyAccount)
	r.With(s.requireStepUp).Get("/account/export", s.handleExportMyData)
	r.Post("/account/import", s.handleImportMailData)
}

func (s *Server) handleDeleteMyAccount(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Confirmation string `json:"confirmation"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(body.Confirmation), "DELETE") &&
		!strings.EqualFold(strings.TrimSpace(body.Confirmation), sess.Email) {
		writeAPIError(w, http.StatusBadRequest, "CONFIRMATION_REQUIRED", "confirmation phrase DELETE or account email is required", nil)
		return
	}

	if s.authSvc != nil {
		soleAdmin, err := s.authSvc.IsSoleActiveAdmin(r.Context(), sess.UserID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to verify administrator count", nil)
			return
		}
		if soleAdmin {
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot delete the last active administrator account", nil)
			return
		}
	}

	var accIDs []uuid.UUID
	if s.mailSvc != nil {
		if accs, err := s.mailSvc.ListAccounts(r.Context(), sess.UserID); err == nil {
			for _, a := range accs {
				accIDs = append(accIDs, a.ID)
			}
		}
		s.mailSvc.ContainmentFreezeUserMail(r.Context(), sess.UserID)
	}

	if s.mailserverSvc != nil {
		if _, mErr := s.mailserverSvc.HandleUserDeleting(r.Context(), sess.UserID, sess.UserID); mErr != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to schedule managed mailbox cleanup before account deletion", nil)
			return
		}
	}

	blobKeys, err := s.authSvc.DeleteUserCascade(r.Context(), sess.UserID)
	if err != nil {
		if errors.Is(err, auth.ErrSoleAdmin) {
			writeAPIError(w, http.StatusConflict, "SOLE_ADMIN_CANNOT_DELETE", "cannot delete the last active administrator account", nil)
			return
		}
		if errors.Is(err, auth.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, "user not found")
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

	var rdb = s.rdb
	if rdb == nil && s.authSvc != nil {
		rdb = s.authSvc.Redis()
	}
	for _, aid := range accIDs {
		_ = mail.PublishIDLEControl(r.Context(), rdb, "stop", sess.UserID, aid)
	}

	s.recordAuditWithActor(r, nil, sess.Email, "auth.account.delete", "user", sess.UserID.String(), "success", map[string]any{
		"deleted_blobs": len(blobKeys),
	})
	s.authSvc.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleExportMyData(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "mail service unavailable", nil)
		return
	}
	filename := "bryfo-export-" + time.Now().UTC().Format("20060102-150405") + ".zip"
	s.recordAudit(r, "account.export.started", "user", sess.UserID.String(), "success", map[string]any{
		"filename": filename,
	})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.mailSvc.ExportUserMailArchive(r.Context(), sess.UserID, w); err != nil {
		s.logger.Warn("gdpr export failed", "user_id", sess.UserID, "err", err)
		s.recordAudit(r, "account.export", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		return
	}
	s.recordAudit(r, "account.export", "user", sess.UserID.String(), "success", nil)
}

func (s *Server) handleImportMailData(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "mail service unavailable", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid multipart form: "+err.Error(), nil)
		return
	}
	accRaw := strings.TrimSpace(r.FormValue("account_id"))
	accID, err := uuid.Parse(accRaw)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "valid account_id is required", nil)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "file field is required", nil)
		return
	}
	defer func() { _ = file.Close() }()

	res, err := s.mailSvc.ImportUserEMLOrMBOX(r.Context(), sess.UserID, accID, header.Filename, file)
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeAPIError(w, http.StatusBadRequest, "IMPORT_FAILED", err.Error(), nil)
		return
	}
	s.recordAudit(r, "account.import", "mail_account", accID.String(), "success", map[string]any{
		"imported": res.Imported,
		"skipped":  res.Skipped,
		"failed":   res.Failed,
	})
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) registerPrivacyUserRoutes(r chi.Router) {
	r.Get("/privacy/my-config", s.handleGetMyPrivacyConfig)
	r.Put("/privacy/my-config", s.handleSaveMyPrivacyConfig)
	r.Post("/privacy/test", s.handleTestMyPrivacyFilter)
}
