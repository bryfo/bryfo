package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/auth"
	"bryfo/internal/extras"
	"bryfo/internal/mail"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// registerMailUXRoutes mounts all Proton-grade mail UX, privacy, rules, profile,
// raw-source, and alias-provider endpoints inside the authenticated /api/v1 group.
func (s *Server) registerMailUXRoutes(r chi.Router) {
	// 1.7 追踪防护：信任发件人 & 服务端图片代理
	r.Get("/privacy/trusted-senders", s.handleListTrustedSenders)
	r.Post("/privacy/trusted-senders", s.handleAddTrustedSender)
	r.Delete("/privacy/trusted-senders", s.handleDeleteTrustedSender)
	r.Delete("/privacy/trusted-senders/{id}", s.handleDeleteTrustedSenderByID)
	r.Get("/proxy/image", s.handleProxyImage)

	// 1.8 一键退订 & 发送撤回（Undo Send）
	r.Post("/threads/{id}/unsubscribe", s.handleUnsubscribeThread)
	r.Delete("/threads/{id}", s.handleDeleteThreadPermanent)
	r.Post("/send/cancel/{token}", s.handleCancelUndoSend)

	// 1.10 服务端自动分拣规则
	r.Get("/rules", s.handleListMailRules)
	r.Post("/rules", s.handleCreateMailRule)
	r.Patch("/rules/{id}", s.handleUpdateMailRule)
	r.Delete("/rules/{id}", s.handleDeleteMailRule)

	// 1.11 账号签名、发件别名与撤回窗口设置
	r.Patch("/accounts/{id}/profile", s.handleUpdateAccountProfile)

	// 1.12 原始邮件源码查看（.eml）
	r.Get("/messages/{id}/raw", s.handleGetRawMessage)

	// 1.13 隐私别名服务集成（SimpleLogin / Addy.io）
	r.Get("/aliases/provider", s.handleGetAliasProvider)
	r.Put("/aliases/provider", s.handleSaveAliasProvider)
	r.Get("/aliases", s.handleListPrivacyAliases)
	r.Post("/aliases", s.handleCreatePrivacyAlias)
	r.Patch("/aliases/{id}", s.handleUpdatePrivacyAlias)

	// M3/M4 自定义文件夹、通讯录、日历邀请 RSVP 与精细化 Web Push 偏好
	r.Post("/folders", s.handleCreateCustomFolder)
	r.Patch("/folders/{id}", s.handleRenameCustomFolder)
	r.Delete("/folders/{id}", s.handleDeleteCustomFolder)
	r.Post("/threads/move-folder", s.handleMoveThreadsToFolder)
	r.Get("/contacts", s.handleListContacts)
	r.Post("/contacts", s.handleUpsertContact)
	r.Delete("/contacts/{id}", s.handleDeleteContact)
	r.Post("/messages/{id}/rsvp", s.handleCalendarRSVP)
	r.Get("/push/preferences", s.handleGetPushPreferences)
	r.Put("/push/preferences", s.handleSavePushPreferences)

	// M5 全局订阅体检与一键批量退订、无人回复跟进提醒、The Screener 陌生发件人门禁
	r.Get("/subscriptions", s.handleListSubscriptions)
	r.Post("/subscriptions/bulk-unsubscribe", s.handleBulkUnsubscribe)
	r.Post("/threads/{id}/followup", s.handleSetThreadFollowup)
	r.Get("/screener", s.handleGetScreener)
	r.Put("/screener/settings", s.handleUpdateScreenerSettings)
	r.Post("/screener/decide", s.handleDecideScreenerSender)
	r.Delete("/screener/senders/{id}", s.handleDeleteScreenerSender)

	// M6 订阅阅读流 (The Feed)
	r.Get("/feed", s.handleListFeed)
}

func (s *Server) handleBackfillAccountUX(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid account id")
		return
	}
	if s.billingSvc != nil {
		if err := s.billingSvc.CheckBackfillAllowed(r.Context(), sess.UserID, id); err != nil {
			if !writeBillingDomainError(w, err) {
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
	}

	var body struct {
		FolderRole string `json:"folder_role"`
		Async      bool   `json:"async"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(r, &body)
	}
	folderRole := strings.TrimSpace(body.FolderRole)
	if folderRole == "" {
		folderRole = strings.TrimSpace(r.URL.Query().Get("folder_role"))
	}
	if folderRole == "" {
		folderRole = "inbox"
	}
	asyncMode := body.Async || strings.EqualFold(r.URL.Query().Get("async"), "true")

	if asyncMode {
		if err := s.queueCli.EnqueueBackfillRole(r.Context(), sess.UserID, id, folderRole); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"queued":      true,
			"folder_role": folderRole,
		})
		return
	}

	res, err := s.mailSvc.BackfillAccount(r.Context(), sess.UserID, id, folderRole)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrNotFound):
			writeErr(w, http.StatusNotFound, "account not found")
		case errors.Is(err, mail.ErrSyncInProgress):
			writeErr(w, http.StatusConflict, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"fetched":     res.Fetched,
		"has_more":    res.HasMore,
		"folder_role": res.FolderRole,
		"oldest_uid":  res.OldestUID,
		"queued":      false,
	})
}

func writeMailSendDomainError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if writeBillingDomainError(w, err) {
		return true
	}
	switch {
	case errors.Is(err, mail.ErrDraftAlreadySending):
		writeAPIError(w, http.StatusConflict, "DRAFT_ALREADY_SENDING", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrEmergencyReadOnly):
		writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrOutboundSMTPPaused):
		writeAPIError(w, http.StatusServiceUnavailable, "OUTBOUND_SMTP_PAUSED", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrTooManyRecipients):
		writeAPIError(w, http.StatusBadRequest, "RECIPIENT_LIMIT_EXCEEDED", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrAttachmentTooLarge):
		writeAPIError(w, http.StatusRequestEntityTooLarge, "ATTACHMENT_TOO_LARGE", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrUserDisabled):
		writeAPIError(w, http.StatusForbidden, "USER_DISABLED", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrManagedMailboxReleaseRequired):
		writeAPIError(w, http.StatusConflict, "MANAGED_MAILBOX_RELEASE_REQUIRED", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrManagedAccountConflict):
		writeAPIError(w, http.StatusConflict, "MANAGED_ACCOUNT_CONFLICT", err.Error(), nil)
		return true
	case errors.Is(err, mail.ErrManagedAccountFieldReadOnly):
		details := map[string]any(nil)
		if _, field, ok := strings.Cut(err.Error(), ": "); ok && field != "" {
			details = map[string]any{"field": field}
		}
		writeAPIError(w, http.StatusConflict, "MANAGED_ACCOUNT_FIELD_READ_ONLY", err.Error(), details)
		return true
	case errors.Is(err, mail.ErrManagedMailboxSuspended):
		writeAPIError(w, http.StatusConflict, "MANAGED_MAILBOX_STATE_CONFLICT", err.Error(), map[string]any{"status": "suspended"})
		return true
	default:
		var sendDisabled *mail.ManagedSendDisabledError
		if errors.As(err, &sendDisabled) && sendDisabled != nil {
			writeAPIError(w, http.StatusForbidden, "MANAGED_MAILBOX_SEND_DISABLED", sendDisabled.Error(), map[string]any{
				"send_disabled_reasons": sendDisabled.Reasons,
			})
			return true
		}
		return false
	}
}

func (s *Server) handleSendEmailUX(w http.ResponseWriter, r *http.Request) {
	if s.loadSitePolicy(r).OutboundSMTPPaused {
		writeAPIError(w, http.StatusServiceUnavailable, "OUTBOUND_SMTP_PAUSED", "outbound email sending is temporarily paused by administrator", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var body mail.SendRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.AccountID == uuid.Nil {
		writeErr(w, http.StatusBadRequest, "account_id is required")
		return
	}
	recipientCount := len(body.To) + len(body.Cc) + len(body.Bcc)
	if s.billingSvc != nil {
		if err := s.billingSvc.CheckSendAllowed(r.Context(), sess.UserID, recipientCount); err != nil {
			if writeBillingDomainError(w, err) {
				return
			}
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
	}

	// 定时发送优先走定时通道
	if body.ScheduledAt != nil && body.ScheduledAt.After(time.Now().Add(5*time.Second)) {
		sm, err := s.mailSvc.ScheduleEmail(r.Context(), sess.UserID, body, *body.ScheduledAt)
		if err != nil {
			if writeMailSendDomainError(w, err) {
				return
			}
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"scheduled": true, "message": sm})
		return
	}

	// 发送撤回缓冲（Undo Send）：若显式传 undo_seconds 则以之为准（0 表示立即发送），否则读取账号设置
	undoSec := 0
	if body.UndoSeconds != nil {
		undoSec = *body.UndoSeconds
	} else {
		acc, _, err := s.mailSvc.GetAccountWithSecret(r.Context(), sess.UserID, body.AccountID)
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
		undoSec = acc.UndoSendSeconds
	}

	if undoSec > 0 {
		queued, err := s.mailSvc.QueueUndoSend(r.Context(), sess.UserID, body, time.Duration(undoSec)*time.Second)
		if err != nil {
			if writeMailSendDomainError(w, err) {
				return
			}
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":              true,
			"status":          queued.Status,
			"undo_token":      queued.UndoToken,
			"undo_expires_at": queued.UndoExpiresAt,
			"draft_id":        queued.DraftID,
		})
		return
	}

	res, err := s.mailSvc.SendEmail(r.Context(), sess.UserID, body)
	if err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"status":         "sent",
		"rfc_message_id": res.RFCMessageID,
	})
}

func (s *Server) handleCancelUndoSend(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	token := chi.URLParam(r, "token")
	draftID, err := s.mailSvc.CancelUndoSend(r.Context(), sess.UserID, token)
	if err != nil {
		if errors.Is(err, mail.ErrAlreadySentOrGone) || errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"status":   "cancelled",
		"draft_id": draftID,
	})
}

// ============================================================
// Trusted Senders & Privacy Image Proxy
// ============================================================

func (s *Server) handleListTrustedSenders(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	items, err := s.mailSvc.ListTrustedSenders(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"trusted_senders": items})
}

func (s *Server) handleAddTrustedSender(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		SenderPattern string `json:"sender_pattern"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	item, err := s.mailSvc.AddTrustedSender(r.Context(), sess.UserID, body.SenderPattern)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"trusted_sender": item})
}

func (s *Server) handleDeleteTrustedSender(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	pattern := strings.TrimSpace(r.URL.Query().Get("sender_pattern"))
	if pattern == "" {
		pattern = strings.TrimSpace(r.URL.Query().Get("pattern"))
	}
	idStr := strings.TrimSpace(r.URL.Query().Get("id"))
	if pattern == "" && idStr == "" && r.Body != nil && r.ContentLength != 0 {
		var body struct {
			ID            string `json:"id"`
			SenderPattern string `json:"sender_pattern"`
		}
		_ = decodeJSON(r, &body)
		pattern = strings.TrimSpace(body.SenderPattern)
		idStr = strings.TrimSpace(body.ID)
	}

	var err error
	if idStr != "" {
		id, parseErr := uuid.Parse(idStr)
		if parseErr != nil {
			writeErr(w, http.StatusBadRequest, "invalid trusted sender id")
			return
		}
		err = s.mailSvc.DeleteTrustedSender(r.Context(), sess.UserID, id)
	} else if pattern != "" {
		err = s.mailSvc.DeleteTrustedSenderByPattern(r.Context(), sess.UserID, pattern)
	} else {
		writeErr(w, http.StatusBadRequest, "sender_pattern or id is required")
		return
	}
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "trusted sender not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteTrustedSenderByID(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid trusted sender id")
		return
	}
	if err := s.mailSvc.DeleteTrustedSender(r.Context(), sess.UserID, id); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "trusted sender not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleProxyImage(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		writeErr(w, http.StatusBadRequest, "url query parameter is required")
		return
	}
	img, err := s.mailSvc.ProxyRemoteImage(r.Context(), rawURL)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrImageTooLarge):
			writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
		case errors.Is(err, mail.ErrUnsupportedMedia):
			writeErr(w, http.StatusUnsupportedMediaType, err.Error())
		default:
			writeErr(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	w.Header().Set("Content-Type", sanitizeContentType(img.ContentType))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", SandboxMediaCSP)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if mail.IsSafeInlineRasterImage(img.Data, img.ContentType) {
		w.Header().Set("Content-Disposition", formatContentDisposition("inline", "proxied-image"))
	} else {
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", "proxied-asset"))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img.Data)
}

// ============================================================
// Unsubscribe & Permanent Thread Delete
// ============================================================

func (s *Server) handleUnsubscribeThread(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	res, err := s.mailSvc.UnsubscribeThread(r.Context(), sess.UserID, id)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "thread not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteThreadPermanent(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid thread id")
		return
	}
	if err := s.mailSvc.DeleteThreadPermanent(r.Context(), sess.UserID, id); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "thread not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Mail Filtering Rules CRUD
// ============================================================

func (s *Server) handleListMailRules(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	rules, err := s.mailSvc.ListMailRules(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) handleCreateMailRule(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body mail.MailRuleInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rule, err := s.mailSvc.CreateMailRule(r.Context(), sess.UserID, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rule": rule})
}

func (s *Server) handleUpdateMailRule(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	var body mail.MailRuleInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rule, err := s.mailSvc.UpdateMailRule(r.Context(), sess.UserID, id, body)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "rule not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (s *Server) handleDeleteMailRule(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	if err := s.mailSvc.DeleteMailRule(r.Context(), sess.UserID, id); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "rule not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Account Profile & Raw EML Viewer
// ============================================================

func (s *Server) handleUpdateAccountProfile(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid account id")
		return
	}
	var body mail.UpdateAccountProfileInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	acc, err := s.mailSvc.UpdateAccountProfile(r.Context(), sess.UserID, id, body)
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

func (s *Server) handleGetRawMessage(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid message id")
		return
	}
	rc, err := s.mailSvc.OpenRawMessage(r.Context(), sess.UserID, id)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "raw message not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = rc.Close() }()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

// ============================================================
// Privacy Alias Provider (SimpleLogin / Addy.io)
// ============================================================

func (s *Server) handleGetAliasProvider(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	cfg, err := s.mailSvc.GetPrivacyAliasProvider(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSaveAliasProvider(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body mail.PrivacyAliasProviderInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.mailSvc.SavePrivacyAliasProvider(r.Context(), sess.UserID, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleListPrivacyAliases(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	aliases, err := s.mailSvc.ListPrivacyAliases(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"aliases": aliases})
}

func (s *Server) handleCreatePrivacyAlias(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body mail.CreatePrivacyAliasInput
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	alias, err := s.mailSvc.CreatePrivacyAlias(r.Context(), sess.UserID, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"alias": alias})
}

func (s *Server) handleUpdatePrivacyAlias(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id := chi.URLParam(r, "id")
	var body mail.UpdatePrivacyAliasInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	alias, err := s.mailSvc.UpdatePrivacyAlias(r.Context(), sess.UserID, id, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alias": alias})
}

// ============================================================
// Custom IMAP Folders, Contacts, Calendar RSVP & Push Prefs
// ============================================================

func (s *Server) handleCreateCustomFolder(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		AccountID uuid.UUID `json:"account_id"`
		Name      string    `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := s.mailSvc.CreateCustomFolder(r.Context(), sess.UserID, body.AccountID, body.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"folder": folder})
}

func (s *Server) handleRenameCustomFolder(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid folder id")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := s.mailSvc.RenameCustomFolder(r.Context(), sess.UserID, id, body.Name)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "folder not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder": folder})
}

func (s *Server) handleDeleteCustomFolder(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid folder id")
		return
	}
	if err := s.mailSvc.DeleteCustomFolder(r.Context(), sess.UserID, id); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "folder not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMoveThreadsToFolder(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		ThreadIDs []uuid.UUID `json:"thread_ids"`
		FolderID  uuid.UUID   `json:"folder_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mailSvc.MoveThreadsToFolder(r.Context(), sess.UserID, body.ThreadIDs, body.FolderID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListContacts(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.mailSvc.ListContacts(r.Context(), sess.UserID, q, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": items})
}

func (s *Server) handleUpsertContact(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body mail.UpsertContactInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := s.mailSvc.UpsertContact(r.Context(), sess.UserID, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contact": c})
}

func (s *Server) handleDeleteContact(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid contact id")
		return
	}
	if err := s.mailSvc.DeleteContact(r.Context(), sess.UserID, id); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "contact not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCalendarRSVP(w http.ResponseWriter, r *http.Request) {
	if s.loadSitePolicy(r).OutboundSMTPPaused {
		writeAPIError(w, http.StatusServiceUnavailable, "OUTBOUND_SMTP_PAUSED", "outbound email sending is temporarily paused by administrator", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	msgID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid message id")
		return
	}
	var body struct {
		Status string `json:"status"` // ACCEPTED | TENTATIVE | DECLINED
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.billingSvc != nil {
		if err := s.billingSvc.CheckSendAllowed(r.Context(), sess.UserID, 1); err != nil {
			if writeBillingDomainError(w, err) {
				return
			}
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
	}
	if err := s.mailSvc.SendCalendarRSVP(r.Context(), sess.UserID, msgID, body.Status); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": strings.ToUpper(strings.TrimSpace(body.Status))})
}

func (s *Server) handleGetPushPreferences(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	prefs, err := s.pushSvc.GetPushPreferences(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preferences": prefs})
}

func (s *Server) handleSavePushPreferences(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body extras.PushPreferences
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.pushSvc.SavePushPreferences(r.Context(), sess.UserID, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preferences": saved})
}

// ============================================================
// M5 Bulk Unsubscriber, Follow-up Reminders & The Screener
// ============================================================

func (s *Server) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	items, err := s.mailSvc.ListSubscriptions(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": items})
}

func (s *Server) handleBulkUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "bulk_unsub", 10, 10*time.Minute) {
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var body mail.BulkUnsubscribeInput
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	res, err := s.mailSvc.BulkUnsubscribe(r.Context(), sess.UserID, body)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrInvalidBulkUnsubscribeCount):
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		case writeMailSendDomainError(w, err):
			return
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSetThreadFollowup(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid thread id", nil)
		return
	}
	var body struct {
		FollowupAt *string `json:"followup_at"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}

	var parsedAt *time.Time
	if body.FollowupAt != nil {
		raw := strings.TrimSpace(*body.FollowupAt)
		if raw != "" {
			t, parseErr := time.Parse(time.RFC3339Nano, raw)
			if parseErr != nil {
				t, parseErr = time.Parse(time.RFC3339, raw)
			}
			if parseErr != nil {
				writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid followup_at timestamp (expected RFC3339)", nil)
				return
			}
			utc := t.UTC()
			parsedAt = &utc
		}
	}

	saved, err := s.mailSvc.SetThreadFollowup(r.Context(), sess.UserID, id, parsedAt)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrNotFound):
			writeErr(w, http.StatusNotFound, "thread not found")
		case writeMailSendDomainError(w, err):
			return
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK         bool       `json:"ok"`
		FollowupAt *time.Time `json:"followup_at"`
	}{
		OK:         true,
		FollowupAt: saved,
	})
}

func (s *Server) handleGetScreener(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	ov, err := s.mailSvc.GetScreenerOverview(r.Context(), sess.UserID)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleUpdateScreenerSettings(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Enabled == nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "enabled boolean is required", nil)
		return
	}
	enabled, err := s.mailSvc.SetScreenerEnabled(r.Context(), sess.UserID, *body.Enabled)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrNotFound):
			writeErr(w, http.StatusNotFound, "user not found")
		case writeMailSendDomainError(w, err):
			return
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
}

func (s *Server) handleDecideScreenerSender(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		SenderMatch string `json:"sender_match"`
		Decision    string `json:"decision"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		return
	}
	affected, err := s.mailSvc.DecideScreenerSender(r.Context(), sess.UserID, body.SenderMatch, body.Decision)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrInvalidScreenerInput):
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
		case writeMailSendDomainError(w, err):
			return
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"affected_threads": affected,
	})
}

func (s *Server) handleDeleteScreenerSender(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid screener rule id", nil)
		return
	}
	if err := s.mailSvc.DeleteScreenerSender(r.Context(), sess.UserID, id); err != nil {
		switch {
		case errors.Is(err, mail.ErrNotFound):
			writeErr(w, http.StatusNotFound, "screener sender rule not found")
		case writeMailSendDomainError(w, err):
			return
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// M6 Newsletter Magazine Stream (The Feed)
// ============================================================

func (s *Server) handleListFeed(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	q := r.URL.Query()
	rawUnread := strings.TrimSpace(q.Get("unread_only"))
	unreadOnly := rawUnread == "1" || strings.EqualFold(rawUnread, "true")
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(q.Get("offset")))

	items, err := s.mailSvc.ListFeed(r.Context(), sess.UserID, mail.FeedFilter{
		Scope:      q.Get("scope"),
		UnreadOnly: unreadOnly,
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		if errors.Is(err, mail.ErrInvalidFeedScope) {
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []mail.FeedItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
