package queue

import (
	"context"
	"time"

	"bryfo/internal/extras"
	"bryfo/internal/mail"

	"github.com/google/uuid"
)

// Dispatcher is the unified background task enqueueing contract implemented by both
// *Client (Redis/Asynq in cloud/self_hosted modes) and *SQLiteWorker (SQLite local_jobs in local mode).
type Dispatcher interface {
	EnqueueSync(ctx context.Context, userID, accountID uuid.UUID) error
	EnqueueBackfill(ctx context.Context, userID, accountID uuid.UUID) error
	EnqueueBackfillRole(ctx context.Context, userID, accountID uuid.UUID, folderRole string) error
	EnqueueUndoSend(ctx context.Context, userID, messageID uuid.UUID, undoToken string, delay time.Duration) error
	CancelUndoSendTask(ctx context.Context, undoToken string) error
	EnqueueMaintenanceGC(ctx context.Context) error
	EnqueueSend(ctx context.Context, userID uuid.UUID, req mail.SendRequest) error
	EnqueueScheduledSend(ctx context.Context, userID, messageID uuid.UUID, sendAt time.Time) error
	EnqueueScheduledSendWithToken(ctx context.Context, userID, messageID uuid.UUID, scheduleToken string, sendAt time.Time) error
	CancelScheduledSendTask(ctx context.Context, scheduleToken string, messageID uuid.UUID) error
	EnqueueSnoozeWakeup(ctx context.Context, userID, threadID uuid.UUID, wakeupAt time.Time) error
	EnqueueFollowupWakeup(ctx context.Context, userID, threadID uuid.UUID, followupAt time.Time) error
	EnqueueIMAPWriteback(ctx context.Context, userID uuid.UUID, action string, targets []mail.IMAPSyncTarget, destRemotePath string) error
	EnqueueAppendSent(ctx context.Context, userID, accountID uuid.UUID, sentPath string, rawMIME []byte) error
	EnqueueBIMI(ctx context.Context, domain string) error
	EnqueueWebPush(ctx context.Context, userID uuid.UUID, p extras.PushPayload) error
	EnqueueClassify(ctx context.Context, p ClassifyPayload) error
	EnqueueClassifyBackfill(ctx context.Context, userID *uuid.UUID, force bool) error
	EnqueueEmbedSingle(ctx context.Context, messageID uuid.UUID) error
	EnqueueReindexEmbeddings(ctx context.Context, modelID int) error
	EnqueueAutoPreDraft(ctx context.Context, userID, threadID uuid.UUID) error
	EnqueueDigestSweep(ctx context.Context) error
	Close() error
}

// Runner is the lifecycle contract implemented by both *Worker (Asynq) and *SQLiteWorker.
type Runner interface {
	Start() error
	Shutdown()
}

var (
	_ Dispatcher = (*Client)(nil)
	_ Runner     = (*Worker)(nil)
	_ Dispatcher = (*SQLiteWorker)(nil)
	_ Runner     = (*SQLiteWorker)(nil)
)
