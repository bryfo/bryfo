package queue

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"bryfo/internal/extras"
	"bryfo/internal/mail"

	"github.com/google/uuid"
)

const (
	TaskSyncIncremental    = "mail:sync_incremental"
	TaskSyncBackfill       = "mail:sync_backfill"
	TaskSendEmail          = "mail:send"
	TaskSendScheduled      = "mail:send_scheduled"
	TaskSendUndo           = "mail:send_undo"
	TaskSnoozeWakeup       = "mail:snooze_wakeup"
	TaskFollowupWakeup     = "mail:followup_wakeup"
	TaskIMAPWriteback      = "mail:imap_writeback"
	TaskAppendSent         = "mail:append_sent"
	TaskFetchBIMI          = "bimi:fetch"
	TaskWebPush            = "push:web"
	TaskAIClassify         = "ai:classify"
	TaskAIClassifyBackfill = "ai:classify_backfill"
	TaskAIEmbedSingle      = "ai:embed_single"
	TaskAIReindexAll       = "ai:reindex_embeddings"
	TaskAIAutoPreDraft     = "ai:auto_predraft"
	TaskAIDigestSweep      = "ai:digest_sweep"
)

type SyncPayload struct {
	UserID     uuid.UUID `json:"user_id"`
	AccountID  uuid.UUID `json:"account_id"`
	FolderRole string    `json:"folder_role,omitempty"`
}

type SendPayload struct {
	UserID  uuid.UUID        `json:"user_id"`
	Request mail.SendRequest `json:"request"`
}

type ScheduledSendPayload struct {
	UserID        uuid.UUID `json:"user_id"`
	MessageID     uuid.UUID `json:"message_id"`
	ScheduleToken string    `json:"schedule_token,omitempty"`
}

type UndoSendPayload struct {
	UserID    uuid.UUID `json:"user_id"`
	MessageID uuid.UUID `json:"message_id"`
	UndoToken string    `json:"undo_token"`
}

type SnoozePayload struct {
	UserID   uuid.UUID `json:"user_id"`
	ThreadID uuid.UUID `json:"thread_id"`
}

type FollowupPayload struct {
	UserID   uuid.UUID `json:"user_id"`
	ThreadID uuid.UUID `json:"thread_id"`
}

type IMAPWritebackPayload struct {
	UserID         uuid.UUID             `json:"user_id"`
	Action         string                `json:"action"`
	Targets        []mail.IMAPSyncTarget `json:"targets"`
	DestRemotePath string                `json:"dest_remote_path,omitempty"`
}

type AppendSentPayload struct {
	UserID    uuid.UUID `json:"user_id"`
	AccountID uuid.UUID `json:"account_id"`
	SentPath  string    `json:"sent_path,omitempty"`
	RawMIME   []byte    `json:"raw_mime"`
}

type BIMIPayload struct {
	Domain string `json:"domain"`
}

type PushTaskPayload struct {
	UserID  uuid.UUID          `json:"user_id"`
	Payload extras.PushPayload `json:"payload"`
}

type ClassifyPayload struct {
	OTPMessageID string    `json:"otp_message_id,omitempty"`
	UserID       uuid.UUID `json:"user_id"`
	ThreadID     uuid.UUID `json:"thread_id"`
	AccountID    string    `json:"account_id,omitempty"`
	Subject      string    `json:"subject"`
	FromEmail    string    `json:"from_email"`
	Snippet      string    `json:"snippet"`
}

type ClassifyBackfillPayload struct {
	UserID *uuid.UUID `json:"user_id,omitempty"`
	Force  bool       `json:"force"`
}

type EmbedSinglePayload struct {
	MessageID uuid.UUID `json:"message_id"`
}

type ReindexPayload struct {
	ModelID int `json:"model_id"`
}

type AutoPreDraftPayload struct {
	UserID   uuid.UUID `json:"user_id"`
	ThreadID uuid.UUID `json:"thread_id"`
}

type proactiveAIRunner interface {
	ProcessAutoPreDraft(ctx context.Context, userID, threadID uuid.UUID) error
	RunScheduledDigestSweep(ctx context.Context) error
}

func isDeletedMailResource(err error) bool {
	return err != nil && (errors.Is(err, mail.ErrNotFound) || errors.Is(err, mail.ErrUserDisabled))
}

func (w *Worker) handleSyncIncrementalPayload(ctx context.Context, payload []byte) error {
	var p SyncPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	n, err := w.mailSvc.SyncAccount(ctx, p.UserID, p.AccountID)
	if err != nil {
		if isDeletedMailResource(err) {
			if w.logger != nil {
				w.logger.Info("skipping task for deleted mail resource", "task_type", TaskSyncIncremental, "account_id", p.AccountID, "err", err)
			}
			return nil
		}
		if w.logger != nil {
			w.logger.Warn("sync task failed", "account_id", p.AccountID, "err", err)
		}
		return err
	}
	if n > 0 && w.logger != nil {
		w.logger.Info("synced new messages", "account_id", p.AccountID, "count", n)
	}
	return nil
}

func (w *Worker) handleSyncBackfillPayload(ctx context.Context, payload []byte) error {
	var p SyncPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	res, err := w.mailSvc.BackfillAccount(ctx, p.UserID, p.AccountID, p.FolderRole)
	if err != nil {
		if isDeletedMailResource(err) {
			if w.logger != nil {
				w.logger.Info("skipping task for deleted mail resource", "task_type", TaskSyncBackfill, "account_id", p.AccountID, "err", err)
			}
			return nil
		}
		if w.logger != nil {
			w.logger.Warn("backfill task failed", "account_id", p.AccountID, "folder_role", p.FolderRole, "err", err)
		}
		return err
	}
	if res != nil && res.Fetched > 0 && w.logger != nil {
		w.logger.Info("backfilled older messages", "account_id", p.AccountID, "folder_role", res.FolderRole, "count", res.Fetched, "has_more", res.HasMore)
	}
	return nil
}

func (w *Worker) handleSendEmailPayload(ctx context.Context, payload []byte) error {
	var p SendPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	_, err := w.mailSvc.SendEmail(ctx, p.UserID, p.Request)
	if errors.Is(err, mail.ErrUserDisabled) {
		return nil
	}
	return err
}

func (w *Worker) handleSendScheduledPayload(ctx context.Context, payload []byte) error {
	var p ScheduledSendPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	if strings.TrimSpace(p.ScheduleToken) != "" {
		return w.mailSvc.ExecuteScheduledEmailWithToken(ctx, p.UserID, p.MessageID, p.ScheduleToken)
	}
	return w.mailSvc.ExecuteScheduledEmail(ctx, p.UserID, p.MessageID)
}

func (w *Worker) handleSendUndoPayload(ctx context.Context, payload []byte) error {
	var p UndoSendPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	return w.mailSvc.ExecuteUndoSend(ctx, p.UserID, p.MessageID, p.UndoToken)
}

func (w *Worker) handleIMAPWritebackPayload(ctx context.Context, payload []byte) error {
	var p IMAPWritebackPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	err := w.mailSvc.ExecuteIMAPWriteback(ctx, p.UserID, p.Action, p.Targets, p.DestRemotePath)
	if isDeletedMailResource(err) {
		return nil
	}
	return err
}

func (w *Worker) handleAppendSentPayload(ctx context.Context, payload []byte) error {
	var p AppendSentPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	err := w.mailSvc.ExecuteAppendSent(ctx, p.UserID, p.AccountID, p.SentPath, p.RawMIME)
	if isDeletedMailResource(err) {
		if w.logger != nil {
			w.logger.Info("skipping task for deleted mail resource", "task_type", TaskAppendSent, "account_id", p.AccountID, "err", err)
		}
		return nil
	}
	return err
}

func (w *Worker) handleMaintenanceGCPayload(ctx context.Context, _ []byte) error {
	if w.gcBlobs == nil {
		return nil
	}
	if w.gcDB != nil {
		_, err := RunMaintenanceGCWithDB(ctx, w.gcDB, w.gcBlobs, w.logger, w.getOnPlanChanged())
		return err
	}
	if w.gcPool == nil {
		return nil
	}
	_, err := RunMaintenanceGCWithHook(ctx, w.gcPool, w.gcBlobs, w.logger, w.getOnPlanChanged())
	return err
}

func (w *Worker) handleSnoozeWakeupPayload(ctx context.Context, payload []byte) error {
	var p SnoozePayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	subject, err := w.mailSvc.WakeupSnoozedThread(ctx, p.UserID, p.ThreadID)
	if err != nil {
		if isDeletedMailResource(err) {
			if w.logger != nil {
				w.logger.Info("skipping task for deleted mail resource", "task_type", TaskSnoozeWakeup, "thread_id", p.ThreadID, "err", err)
			}
			return nil
		}
		return err
	}
	if subject != "" && w.pushSvc != nil {
		_ = w.pushSvc.SendToUser(ctx, p.UserID, extras.PushPayload{
			Title:    "延后邮件已重新浮现",
			TitleEN:  "Snoozed email resurfaced",
			Body:     subject,
			BodyEN:   subject,
			ThreadID: p.ThreadID.String(),
			URL:      "/mail?thread=" + p.ThreadID.String(),
			Tag:      "snooze-" + p.ThreadID.String(),
		})
	}
	return nil
}

func (w *Worker) handleFollowupWakeupPayload(ctx context.Context, payload []byte) error {
	var p FollowupPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	subject, err := w.mailSvc.WakeupFollowupThread(ctx, p.UserID, p.ThreadID)
	if err != nil {
		if isDeletedMailResource(err) {
			if w.logger != nil {
				w.logger.Info("skipping task for deleted mail resource", "task_type", TaskFollowupWakeup, "thread_id", p.ThreadID, "err", err)
			}
			return nil
		}
		return err
	}
	if subject != "" && w.pushSvc != nil {
		_ = w.pushSvc.SendToUser(ctx, p.UserID, extras.PushPayload{
			Title:    "跟进提醒：尚未收到回复",
			TitleEN:  "Follow-up reminder: No reply yet",
			Body:     subject,
			BodyEN:   subject,
			ThreadID: p.ThreadID.String(),
			URL:      "/mail?thread=" + p.ThreadID.String(),
			Tag:      "followup-" + p.ThreadID.String(),
		})
	}
	return nil
}

func (w *Worker) handleFetchBIMIPayload(ctx context.Context, payload []byte) error {
	var p BIMIPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.bimiSvc == nil {
		return nil
	}
	return w.bimiSvc.FetchAndCache(ctx, p.Domain)
}

func (w *Worker) handleWebPushPayload(ctx context.Context, payload []byte) error {
	var p PushTaskPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.pushSvc == nil {
		return nil
	}
	return w.pushSvc.SendToUser(ctx, p.UserID, p.Payload)
}

func (w *Worker) handleAIClassifyPayload(ctx context.Context, payload []byte) error {
	var p ClassifyPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	cat, err := w.aiSvc.ClassifyThread(ctx, p.UserID, p.ThreadID, p.Subject, p.FromEmail, p.Snippet)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(cat), "primary") && w.pushSvc != nil && w.pushSvc.ShouldDeferInboxPushForPrimaryOnly(ctx, p.UserID) {
		accID := strings.TrimSpace(p.AccountID)
		shouldPush := true
		if w.mailSvc != nil {
			resolvedAccID, hasUnread, exists := w.mailSvc.GetThreadPushMeta(ctx, p.UserID, p.ThreadID)
			if exists {
				if !hasUnread {
					shouldPush = false
				}
				if accID == "" {
					accID = resolvedAccID
				}
			}
		}
		if shouldPush {
			title := strings.TrimSpace(p.FromEmail)
			titleEN := title
			if title == "" {
				title = "新主要邮件"
				titleEN = "New Primary Email"
			}
			body := strings.TrimSpace(p.Subject)
			if body == "" {
				body = strings.TrimSpace(p.Snippet)
			}
			code := ""
			if w.mailSvc != nil && p.OTPMessageID != "" {
				codes, err := w.mailSvc.ThreadOTPs(ctx, p.UserID, []uuid.UUID{p.ThreadID})
				if err != nil && w.logger != nil {
					w.logger.Warn("load deferred web push OTP failed", "thread_id", p.ThreadID, "message_id", p.OTPMessageID, "err", err)
				}
				if otp := codes[p.ThreadID]; otp.MessageID.String() == p.OTPMessageID && otp.UnreadCount > 0 {
					code = otp.Code
				}
			}
			bodyZH, bodyEN := extras.MailPushPreview(body, code)
			if err := w.pushSvc.SendToUser(ctx, p.UserID, extras.PushPayload{
				Title:     title,
				TitleEN:   titleEN,
				Body:      bodyZH,
				BodyEN:    bodyEN,
				ThreadID:  p.ThreadID.String(),
				URL:       "/mail?thread=" + p.ThreadID.String(),
				Tag:       "mail-" + p.ThreadID.String(),
				AccountID: accID,
				Category:  "primary",
			}); err != nil && w.logger != nil {
				w.logger.Warn("send deferred web push failed", "thread_id", p.ThreadID, "err", err)
			}
		}
	}
	return nil
}

func (w *Worker) handleAIClassifyBackfillPayload(ctx context.Context, payload []byte) error {
	var p ClassifyBackfillPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	return w.aiSvc.RunClassifyBackfill(ctx, p.UserID, p.Force)
}

func (w *Worker) handleAIEmbedSinglePayload(ctx context.Context, payload []byte) error {
	var p EmbedSinglePayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	return w.aiSvc.EmbedSingleMessage(ctx, p.MessageID)
}

func (w *Worker) handleAIReindexAllPayload(ctx context.Context, payload []byte) error {
	var p ReindexPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	return w.aiSvc.RunReindexJob(ctx, p.ModelID)
}

func (w *Worker) handleAIAutoPreDraftPayload(ctx context.Context, payload []byte) error {
	var p AutoPreDraftPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	if w.proactiveRunner != nil {
		return w.proactiveRunner.ProcessAutoPreDraft(ctx, p.UserID, p.ThreadID)
	}
	if w.aiSvc == nil {
		return nil
	}
	if runner, ok := any(w.aiSvc).(proactiveAIRunner); ok {
		return runner.ProcessAutoPreDraft(ctx, p.UserID, p.ThreadID)
	}
	return nil
}

func (w *Worker) handleAIDigestSweepPayload(ctx context.Context, _ []byte) error {
	if w.proactiveRunner != nil {
		return w.proactiveRunner.RunScheduledDigestSweep(ctx)
	}
	if w.aiSvc == nil {
		return nil
	}
	if runner, ok := any(w.aiSvc).(proactiveAIRunner); ok {
		return runner.RunScheduledDigestSweep(ctx)
	}
	return nil
}
