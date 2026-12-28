//go:build local_lite

package queue

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/dbx"
	"bryfo/internal/extras"
	"bryfo/internal/mail"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrAsynqUnavailableInLocalLite is returned when Redis/Asynq client methods are called in local_lite builds.
var ErrAsynqUnavailableInLocalLite = errors.New("asynq redis queue is unavailable in local_lite builds")

// Client is a stub satisfying Dispatcher in local_lite builds (SQLiteWorker is used instead).
type Client struct{}

func (*Client) EnqueueSync(context.Context, uuid.UUID, uuid.UUID) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueBackfill(context.Context, uuid.UUID, uuid.UUID) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueBackfillRole(context.Context, uuid.UUID, uuid.UUID, string) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueUndoSend(context.Context, uuid.UUID, uuid.UUID, string, time.Duration) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) CancelUndoSendTask(context.Context, string) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueMaintenanceGC(context.Context) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueSend(context.Context, uuid.UUID, mail.SendRequest) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueScheduledSend(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueScheduledSendWithToken(context.Context, uuid.UUID, uuid.UUID, string, time.Time) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) CancelScheduledSendTask(context.Context, string, uuid.UUID) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueSnoozeWakeup(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueFollowupWakeup(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueIMAPWriteback(context.Context, uuid.UUID, string, []mail.IMAPSyncTarget, string) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueAppendSent(context.Context, uuid.UUID, uuid.UUID, string, []byte) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueBIMI(context.Context, string) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueWebPush(context.Context, uuid.UUID, extras.PushPayload) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueClassify(context.Context, ClassifyPayload) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueClassifyBackfill(context.Context, *uuid.UUID, bool) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueEmbedSingle(context.Context, uuid.UUID) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueReindexEmbeddings(context.Context, int) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueAutoPreDraft(context.Context, uuid.UUID, uuid.UUID) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) EnqueueDigestSweep(context.Context) error {
	return ErrAsynqUnavailableInLocalLite
}
func (*Client) Close() error { return nil }

// Worker holds shared task handler dependencies for SQLiteWorker without linking asynq or sentry-go.
type Worker struct {
	mailSvc         *mail.Service
	bimiSvc         *extras.BIMIService
	pushSvc         *extras.PushService
	aiSvc           *ai.Service
	proactiveRunner proactiveAIRunner
	gcPool          *pgxpool.Pool
	gcDB            dbx.DB
	gcBlobs         storage.Store
	logger          *slog.Logger
	errMu           sync.RWMutex
	onPlanChanged   func(ctx context.Context, userID uuid.UUID, newPlanID string)
}

func (*Worker) Start() error { return ErrAsynqUnavailableInLocalLite }
func (*Worker) Shutdown()    {}
