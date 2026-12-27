package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/auth"
	"bryfo/internal/mail"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) registerGDPRRoutes(r chi.Router) {
	r.With(s.requireStepUp).Post("/auth/account/delete", s.handleDeleteMyAccount)
	r.With(s.requireStepUp).Get("/account/export", s.handleExportMyData)
	r.With(s.requireStepUp).Post("/account/export", s.handleExportMyDataPost)
	r.Post("/account/import", s.handleImportMailData)
	r.With(s.requireStepUp).Post("/account/restore", s.handleRestoreMyData)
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

func parseExportScope(raw string) (mail.ExportScope, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(mail.ExportScopeFull):
		return mail.ExportScopeFull, true
	case string(mail.ExportScopeConfigOnly):
		return mail.ExportScopeConfigOnly, true
	default:
		return "", false
	}
}

func parseBoolFormDefault(raw string, def bool) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return def
	}
	v, err := strconv.ParseBool(trimmed)
	if err != nil {
		return def
	}
	return v
}

func (s *Server) streamMigrationExport(w http.ResponseWriter, r *http.Request, userID uuid.UUID, opts mail.MigrationExportOptions) {
	// Preflight bundle queries and vault encryption BEFORE sending HTTP 200 / ZIP headers
	// so errors return proper JSON HTTP error codes instead of truncated corrupt ZIP streams.
	prepared, err := s.mailSvc.PrepareUserMigrationExport(r.Context(), userID, opts)
	if err != nil {
		s.logger.Warn("gdpr export preflight failed", "user_id", userID, "scope", string(opts.Scope), "err", err)
		s.recordAudit(r, "account.export", "user", userID.String(), "failure", map[string]any{
			"scope":               string(opts.Scope),
			"include_credentials": opts.IncludeCredentials,
			"reason":              err.Error(),
		})
		if errors.Is(err, mail.ErrPassphraseTooShort) || errors.Is(err, mail.ErrInvalidMigrationPassphrase) {
			writeAPIError(w, http.StatusBadRequest, "INVALID_MIGRATION_PASSPHRASE", "passphrase must be at least 12 characters when including credentials", nil)
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "EXPORT_FAILED", err.Error(), nil)
		return
	}

	prefix := "bryfo-export-"
	if opts.Scope == mail.ExportScopeConfigOnly {
		prefix = "bryfo-config-"
	}
	filename := prefix + time.Now().UTC().Format("20060102-150405") + ".zip"
	s.recordAudit(r, "account.export.started", "user", userID.String(), "success", map[string]any{
		"filename":            filename,
		"scope":               string(opts.Scope),
		"include_credentials": opts.IncludeCredentials,
	})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Bryfo-Export-Omitted-Attachments", strconv.Itoa(prepared.EstimatedOmittedRemoteAttachments))
	omitted, err := prepared.WriteTo(r.Context(), w)
	if err != nil {
		s.logger.Warn("gdpr export failed", "user_id", userID, "scope", string(opts.Scope), "err", err)
		s.recordAudit(r, "account.export", "user", userID.String(), "failure", map[string]any{
			"scope":                      string(opts.Scope),
			"include_credentials":        opts.IncludeCredentials,
			"omitted_remote_attachments": omitted,
			"reason":                     err.Error(),
		})
		return
	}
	s.recordAudit(r, "account.export", "user", userID.String(), "success", map[string]any{
		"scope":                      string(opts.Scope),
		"include_credentials":        opts.IncludeCredentials,
		"omitted_remote_attachments": omitted,
	})
}

func (s *Server) handleExportMyData(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "mail service unavailable", nil)
		return
	}
	scope, ok := parseExportScope(r.URL.Query().Get("scope"))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid scope; expected full or config_only", nil)
		return
	}
	// Never accept passphrase or credentials via GET query string.
	s.streamMigrationExport(w, r, sess.UserID, mail.MigrationExportOptions{
		Scope: scope,
	})
}

func (s *Server) handleExportMyDataPost(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "mail service unavailable", nil)
		return
	}
	var body struct {
		Scope              string `json:"scope"`
		IncludeCredentials bool   `json:"include_credentials"`
		Passphrase         string `json:"passphrase"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	scope, ok := parseExportScope(body.Scope)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid scope; expected full or config_only", nil)
		return
	}
	if body.IncludeCredentials && utf8.RuneCountInString(strings.TrimSpace(body.Passphrase)) < 12 {
		writeAPIError(w, http.StatusBadRequest, "INVALID_MIGRATION_PASSPHRASE", "passphrase must be at least 12 characters when including credentials", nil)
		return
	}
	s.streamMigrationExport(w, r, sess.UserID, mail.MigrationExportOptions{
		Scope:              scope,
		IncludeCredentials: body.IncludeCredentials,
		Passphrase:         body.Passphrase,
	})
}

func (s *Server) handleRestoreMyData(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "mail service unavailable", nil)
		return
	}
	isLocal := s.authSvc != nil && s.authSvc.Config() != nil && s.authSvc.Config().DeploymentMode == "local"
	allowPrivateAI := isLocal && s.authSvc.Config().AIAllowPrivateEndpoints
	var (
		maxBytes    int64 = 256 << 20
		maxMessages       = 2000
	)
	if isLocal {
		maxBytes = 2 << 30
		maxMessages = 50000
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid multipart form: "+err.Error(), nil)
		return
	}

	const maxFormFieldBytes = 64 << 10
	fields := make(map[string]string, 4)
	var (
		tmpPath  string
		filename string
		hasFile  bool
	)
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	for {
		part, pErr := mr.NextPart()
		if errors.Is(pErr, io.EOF) {
			break
		}
		if pErr != nil {
			writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid multipart stream: "+pErr.Error(), nil)
			return
		}
		formName := part.FormName()
		if formName == "file" {
			if hasFile {
				_ = part.Close()
				continue
			}
			filename = part.FileName()
			tmpFile, cErr := os.CreateTemp("", "bryfo-restore-upload-*.zip")
			if cErr != nil {
				_ = part.Close()
				writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to create temp file", nil)
				return
			}
			tmpPath = tmpFile.Name()
			_ = tmpFile.Chmod(0o600)
			written, copyErr := io.Copy(tmpFile, io.LimitReader(part, maxBytes+1))
			_ = part.Close()
			if closeErr := tmpFile.Close(); closeErr != nil && copyErr == nil {
				copyErr = closeErr
			}
			if copyErr != nil {
				writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "failed to read upload stream: "+copyErr.Error(), nil)
				return
			}
			if written > maxBytes {
				limitLabel := "256 MiB"
				if isLocal {
					limitLabel = "2 GiB"
				}
				writeAPIError(w, http.StatusBadRequest, "INVALID_MIGRATION_ARCHIVE", "import archive exceeds "+limitLabel+" cumulative size limit", nil)
				return
			}
			hasFile = true
			continue
		}

		b, rErr := io.ReadAll(io.LimitReader(part, maxFormFieldBytes+1))
		_ = part.Close()
		if rErr != nil {
			writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "failed to read form field: "+rErr.Error(), nil)
			return
		}
		if len(b) > maxFormFieldBytes {
			writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "form field exceeds size limit", nil)
			return
		}
		switch formName {
		case "passphrase", "restore_config", "restore_mail", "skip_credentials":
			fields[formName] = string(b)
		}
	}

	if !hasFile || tmpPath == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "file field is required", nil)
		return
	}
	uploadFile, err := os.Open(tmpPath)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to open uploaded archive", nil)
		return
	}
	defer func() { _ = uploadFile.Close() }()

	restoreConfig := parseBoolFormDefault(fields["restore_config"], true)
	restoreMail := parseBoolFormDefault(fields["restore_mail"], true)
	skipCredentials := parseBoolFormDefault(fields["skip_credentials"], false)
	passphrase := fields["passphrase"]

	summary, err := s.mailSvc.RestoreUserMigrationArchive(r.Context(), sess.UserID, filename, uploadFile, mail.MigrationRestoreOptions{
		RestoreConfig:   restoreConfig,
		RestoreMail:     restoreMail,
		Passphrase:      passphrase,
		SkipCredentials: skipCredentials,
		MaxMessages:     maxMessages,
		MaxArchiveBytes: maxBytes,
		AllowPrivateAI:  allowPrivateAI,
	})
	if err != nil {
		if errors.Is(err, mail.ErrInvalidMigrationPassphrase) || errors.Is(err, mail.ErrPassphraseTooShort) {
			writeAPIError(w, http.StatusBadRequest, "INVALID_MIGRATION_PASSPHRASE", "invalid migration passphrase", nil)
			return
		}
		if errors.Is(err, mail.ErrInvalidMigrationArchive) {
			writeAPIError(w, http.StatusBadRequest, "INVALID_MIGRATION_ARCHIVE", err.Error(), nil)
			return
		}
		if writeBillingDomainError(w, err) {
			return
		}
		writeAPIError(w, http.StatusBadRequest, "RESTORE_FAILED", err.Error(), nil)
		return
	}
	s.recordAudit(r, "account.restore", "user", sess.UserID.String(), "success", map[string]any{
		"filename":         filename,
		"restore_config":   restoreConfig,
		"restore_mail":     restoreMail,
		"skip_credentials": skipCredentials,
	})
	writeJSON(w, http.StatusOK, map[string]any{"result": summary})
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
