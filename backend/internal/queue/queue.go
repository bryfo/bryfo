//go:build !local_lite

package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/dbx"
	"bryfo/internal/extras"
	"bryfo/internal/mail"
	"bryfo/internal/storage"

	"github.com/getsentry/sentry-go"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Client struct {
	ac            *asynq.Client
	inspector     *asynq.Inspector
	mu            sync.RWMutex
	taskRetention time.Duration
}

func NewClient(redisAddr, redisPassword string, redisDB int) *Client {
	return NewClientWithRetention(redisAddr, redisPassword, redisDB, 0)
}

func NewClientWithRetention(redisAddr, redisPassword string, redisDB int, retention time.Duration) *Client {
	opt := asynq.RedisClientOpt{
		Addr:     redisAddr,
		Password: redisPassword,
		DB:       redisDB,
	}
	return &Client{
		ac:            asynq.NewClient(opt),
		inspector:     asynq.NewInspector(opt),
		taskRetention: retention,
	}
}

func (c *Client) SetTaskRetention(d time.Duration) {
	c.mu.Lock()
	c.taskRetention = d
	c.mu.Unlock()
}

func (c *Client) getTaskRetention() time.Duration {
	c.mu.RLock()
	d := c.taskRetention
	c.mu.RUnlock()
	return d
}

func (c *Client) enqueueTask(ctx context.Context, task *asynq.Task, opts ...asynq.Option) error {
	if retention := c.getTaskRetention(); retention > 0 {
		merged := make([]asynq.Option, 0, len(opts)+1)
		merged = append(merged, asynq.Retention(retention))
		merged = append(merged, opts...)
		opts = merged
	}
	_, err := c.ac.EnqueueContext(ctx, task, opts...)
	return err
}

func (c *Client) purgeFinishedTask(ctx context.Context, queueName, taskID string) {
	if c == nil || c.inspector == nil || taskID == "" {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	info, err := c.inspector.GetTaskInfo(queueName, taskID)
	if err != nil || info == nil {
		return
	}
	if info.State == asynq.TaskStateCompleted || info.State == asynq.TaskStateArchived {
		_ = c.inspector.DeleteTask(queueName, taskID)
	}
}

func (c *Client) Close() error {
	if c.inspector != nil {
		_ = c.inspector.Close()
	}
	return c.ac.Close()
}

func ignoreDup(err error) error {
	if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

func (c *Client) EnqueueSync(ctx context.Context, userID, accountID uuid.UUID) error {
	payload, _ := json.Marshal(SyncPayload{UserID: userID, AccountID: accountID})
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskSyncIncremental, payload),
		asynq.Queue("critical"), asynq.Unique(5*time.Second), asynq.MaxRetry(3)))
}

func (c *Client) EnqueueBackfill(ctx context.Context, userID, accountID uuid.UUID) error {
	return c.EnqueueBackfillRole(ctx, userID, accountID, "inbox")
}

func (c *Client) EnqueueBackfillRole(ctx context.Context, userID, accountID uuid.UUID, folderRole string) error {
	payload, _ := json.Marshal(SyncPayload{UserID: userID, AccountID: accountID, FolderRole: folderRole})
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskSyncBackfill, payload),
		asynq.Queue("low"), asynq.Unique(30*time.Second), asynq.MaxRetry(2)))
}

func (c *Client) EnqueueUndoSend(ctx context.Context, userID, messageID uuid.UUID, undoToken string, delay time.Duration) error {
	payload, _ := json.Marshal(UndoSendPayload{
		UserID:    userID,
		MessageID: messageID,
		UndoToken: undoToken,
	})
	opts := []asynq.Option{
		asynq.Queue("critical"),
		asynq.TaskID("undo_send:" + undoToken),
		asynq.MaxRetry(3),
	}
	if delay > 0 {
		opts = append(opts, asynq.ProcessIn(delay))
	}
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskSendUndo, payload), opts...))
}

func (c *Client) CancelUndoSendTask(_ context.Context, undoToken string) error {
	if c.inspector == nil || undoToken == "" {
		return nil
	}
	err := c.inspector.DeleteTask("critical", "undo_send:"+undoToken)
	if errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound) {
		return nil
	}
	return err
}

func (c *Client) EnqueueMaintenanceGC(ctx context.Context) error {
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskMaintenanceGC, nil),
		asynq.Queue("low"), asynq.Unique(10*time.Minute), asynq.MaxRetry(1)))
}

func (c *Client) EnqueueSend(ctx context.Context, userID uuid.UUID, req mail.SendRequest) error {
	payload, _ := json.Marshal(SendPayload{UserID: userID, Request: req})
	return c.enqueueTask(ctx, asynq.NewTask(TaskSendEmail, payload),
		asynq.Queue("critical"), asynq.MaxRetry(3))
}

func (c *Client) EnqueueScheduledSend(ctx context.Context, userID, messageID uuid.UUID, sendAt time.Time) error {
	return c.EnqueueScheduledSendWithToken(ctx, userID, messageID, "", sendAt)
}

func (c *Client) EnqueueScheduledSendWithToken(ctx context.Context, userID, messageID uuid.UUID, scheduleToken string, sendAt time.Time) error {
	tok := strings.TrimSpace(scheduleToken)
	payload, _ := json.Marshal(ScheduledSendPayload{
		UserID:        userID,
		MessageID:     messageID,
		ScheduleToken: tok,
	})
	taskKey := messageID.String()
	if tok != "" {
		taskKey = tok
	}
	opts := []asynq.Option{
		asynq.Queue("critical"),
		asynq.TaskID("sched_send:" + taskKey),
		asynq.MaxRetry(3),
	}
	if time.Until(sendAt) > 0 {
		opts = append(opts, asynq.ProcessAt(sendAt))
	}
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskSendScheduled, payload), opts...))
}

func (c *Client) CancelScheduledSendTask(_ context.Context, scheduleToken string, messageID uuid.UUID) error {
	if c == nil || c.inspector == nil {
		return nil
	}
	var firstErr error
	if tok := strings.TrimSpace(scheduleToken); tok != "" {
		if err := c.inspector.DeleteTask("critical", "sched_send:"+tok); err != nil &&
			!errors.Is(err, asynq.ErrTaskNotFound) && !errors.Is(err, asynq.ErrQueueNotFound) {
			firstErr = err
		}
	}
	if messageID != uuid.Nil {
		if err := c.inspector.DeleteTask("critical", "sched_send:"+messageID.String()); err != nil &&
			!errors.Is(err, asynq.ErrTaskNotFound) && !errors.Is(err, asynq.ErrQueueNotFound) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *Client) EnqueueSnoozeWakeup(ctx context.Context, userID, threadID uuid.UUID, wakeupAt time.Time) error {
	payload, _ := json.Marshal(SnoozePayload{UserID: userID, ThreadID: threadID})
	opts := []asynq.Option{
		asynq.Queue("critical"),
		asynq.TaskID(fmt.Sprintf("snooze:%s:%d", threadID.String(), wakeupAt.Unix())),
		asynq.MaxRetry(3),
	}
	if time.Until(wakeupAt) > 0 {
		opts = append(opts, asynq.ProcessAt(wakeupAt))
	}
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskSnoozeWakeup, payload), opts...))
}

func (c *Client) EnqueueFollowupWakeup(ctx context.Context, userID, threadID uuid.UUID, followupAt time.Time) error {
	payload, _ := json.Marshal(FollowupPayload{UserID: userID, ThreadID: threadID})
	opts := []asynq.Option{
		asynq.Queue("critical"),
		asynq.TaskID(fmt.Sprintf("followup:%s:%d", threadID.String(), followupAt.UTC().Unix())),
		asynq.MaxRetry(3),
	}
	if time.Until(followupAt) > 0 {
		opts = append(opts, asynq.ProcessAt(followupAt.UTC()))
	}
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskFollowupWakeup, payload), opts...))
}

func (c *Client) EnqueueIMAPWriteback(ctx context.Context, userID uuid.UUID, action string, targets []mail.IMAPSyncTarget, destRemotePath string) error {
	payload, _ := json.Marshal(IMAPWritebackPayload{
		UserID:         userID,
		Action:         action,
		Targets:        targets,
		DestRemotePath: destRemotePath,
	})
	return c.enqueueTask(ctx, asynq.NewTask(TaskIMAPWriteback, payload),
		asynq.Queue("default"), asynq.MaxRetry(5))
}

func (c *Client) EnqueueAppendSent(ctx context.Context, userID, accountID uuid.UUID, sentPath string, rawMIME []byte) error {
	payload, _ := json.Marshal(AppendSentPayload{
		UserID:    userID,
		AccountID: accountID,
		SentPath:  sentPath,
		RawMIME:   rawMIME,
	})
	return c.enqueueTask(ctx, asynq.NewTask(TaskAppendSent, payload),
		asynq.Queue("default"), asynq.MaxRetry(5))
}

func (c *Client) EnqueueBIMI(ctx context.Context, domain string) error {
	payload, _ := json.Marshal(BIMIPayload{Domain: domain})
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskFetchBIMI, payload),
		asynq.Queue("default"), asynq.Unique(10*time.Minute), asynq.MaxRetry(1)))
}

func (c *Client) EnqueueWebPush(ctx context.Context, userID uuid.UUID, p extras.PushPayload) error {
	payload, _ := json.Marshal(PushTaskPayload{UserID: userID, Payload: p})
	return c.enqueueTask(ctx, asynq.NewTask(TaskWebPush, payload),
		asynq.Queue("default"), asynq.MaxRetry(2))
}

func (c *Client) EnqueueClassify(ctx context.Context, p ClassifyPayload) error {
	payload, _ := json.Marshal(p)
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskAIClassify, payload),
		asynq.Queue("default"), asynq.Unique(5*time.Minute), asynq.MaxRetry(5)))
}

func (c *Client) EnqueueClassifyBackfill(ctx context.Context, userID *uuid.UUID, force bool) error {
	payload, _ := json.Marshal(ClassifyBackfillPayload{UserID: userID, Force: force})
	scope := "all"
	if userID != nil {
		scope = userID.String()
	}
	taskID := fmt.Sprintf("ai_classify_backfill:%s", scope)
	c.purgeFinishedTask(ctx, "low", taskID)
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskAIClassifyBackfill, payload),
		asynq.Queue("low"),
		asynq.TaskID(taskID),
		asynq.Retention(0),
		asynq.Timeout(30*time.Minute),
		asynq.MaxRetry(1),
	))
}

func (c *Client) EnqueueEmbedSingle(ctx context.Context, messageID uuid.UUID) error {
	payload, _ := json.Marshal(EmbedSinglePayload{MessageID: messageID})
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskAIEmbedSingle, payload),
		asynq.Queue("default"), asynq.Unique(5*time.Minute), asynq.MaxRetry(5)))
}

func (c *Client) EnqueueReindexEmbeddings(ctx context.Context, modelID int) error {
	payload, _ := json.Marshal(ReindexPayload{ModelID: modelID})
	taskID := fmt.Sprintf("ai_reindex:%d", modelID)
	c.purgeFinishedTask(ctx, "low", taskID)
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskAIReindexAll, payload),
		asynq.Queue("low"),
		asynq.TaskID(taskID),
		asynq.Retention(0),
		asynq.Timeout(6*time.Hour),
		asynq.MaxRetry(1),
	))
}

func (c *Client) EnqueueAutoPreDraft(ctx context.Context, userID, threadID uuid.UUID) error {
	payload, _ := json.Marshal(AutoPreDraftPayload{
		UserID:   userID,
		ThreadID: threadID,
	})
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskAIAutoPreDraft, payload),
		asynq.Queue("low"),
		asynq.ProcessIn(4*time.Second),
		asynq.Unique(5*time.Minute),
		asynq.MaxRetry(1),
	))
}

func (c *Client) EnqueueDigestSweep(ctx context.Context) error {
	return ignoreDup(c.enqueueTask(ctx, asynq.NewTask(TaskAIDigestSweep, nil),
		asynq.Queue("low"),
		asynq.Unique(10*time.Minute),
		asynq.MaxRetry(1),
	))
}

type WorkerOptions struct {
	Concurrency  int
	ErrorHandler func(ctx context.Context, task *asynq.Task, err error)
}

type Worker struct {
	redisOpt        asynq.RedisClientOpt
	concurrency     int
	srv             *asynq.Server
	mux             *asynq.ServeMux
	mailSvc         *mail.Service
	bimiSvc         *extras.BIMIService
	pushSvc         *extras.PushService
	aiSvc           *ai.Service
	proactiveRunner proactiveAIRunner
	gcPool          *pgxpool.Pool
	gcDB            dbx.DB
	gcBlobs         storage.Store
	scheduler       *asynq.Scheduler
	logger          *slog.Logger
	errMu           sync.RWMutex
	errorHandler    func(ctx context.Context, task *asynq.Task, err error)
	onPlanChanged   func(ctx context.Context, userID uuid.UUID, newPlanID string)
}

func NewWorker(
	redisAddr, redisPassword string,
	redisDB int,
	mailSvc *mail.Service,
	bimiSvc *extras.BIMIService,
	pushSvc *extras.PushService,
	aiSvc *ai.Service,
	logger *slog.Logger,
) *Worker {
	return NewWorkerWithOptions(redisAddr, redisPassword, redisDB, mailSvc, bimiSvc, pushSvc, aiSvc, logger, WorkerOptions{
		Concurrency: 4,
	})
}

func NewWorkerWithOptions(
	redisAddr, redisPassword string,
	redisDB int,
	mailSvc *mail.Service,
	bimiSvc *extras.BIMIService,
	pushSvc *extras.PushService,
	aiSvc *ai.Service,
	logger *slog.Logger,
	opts WorkerOptions,
) *Worker {
	conc := opts.Concurrency
	if conc <= 0 {
		conc = 4
	}
	redisOpt := asynq.RedisClientOpt{
		Addr:     redisAddr,
		Password: redisPassword,
		DB:       redisDB,
	}
	w := &Worker{
		redisOpt:     redisOpt,
		concurrency:  conc,
		mux:          asynq.NewServeMux(),
		mailSvc:      mailSvc,
		bimiSvc:      bimiSvc,
		pushSvc:      pushSvc,
		aiSvc:        aiSvc,
		logger:       logger,
		errorHandler: opts.ErrorHandler,
	}
	w.srv = w.buildServer(conc)
	w.mux.HandleFunc(TaskSyncIncremental, w.handleSyncIncremental)
	w.mux.HandleFunc(TaskSyncBackfill, w.handleSyncBackfill)
	w.mux.HandleFunc(TaskSendEmail, w.handleSendEmail)
	w.mux.HandleFunc(TaskSendScheduled, w.handleSendScheduled)
	w.mux.HandleFunc(TaskSendUndo, w.handleSendUndo)
	w.mux.HandleFunc(TaskSnoozeWakeup, w.handleSnoozeWakeup)
	w.mux.HandleFunc(TaskFollowupWakeup, w.handleFollowupWakeup)
	w.mux.HandleFunc(TaskIMAPWriteback, w.handleIMAPWriteback)
	w.mux.HandleFunc(TaskAppendSent, w.handleAppendSent)
	w.mux.HandleFunc(TaskFetchBIMI, w.handleFetchBIMI)
	w.mux.HandleFunc(TaskWebPush, w.handleWebPush)
	w.mux.HandleFunc(TaskAIClassify, w.handleAIClassify)
	w.mux.HandleFunc(TaskAIClassifyBackfill, w.handleAIClassifyBackfill)
	w.mux.HandleFunc(TaskAIEmbedSingle, w.handleAIEmbedSingle)
	w.mux.HandleFunc(TaskAIReindexAll, w.handleAIReindexAll)
	w.mux.HandleFunc(TaskAIAutoPreDraft, w.handleAIAutoPreDraft)
	w.mux.HandleFunc(TaskAIDigestSweep, w.handleAIDigestSweep)
	w.mux.HandleFunc(TaskMaintenanceGC, w.handleMaintenanceGC)
	return w
}

func (w *Worker) buildServer(concurrency int) *asynq.Server {
	if concurrency <= 0 {
		concurrency = 4
	}
	return asynq.NewServer(
		w.redisOpt,
		asynq.Config{
			Concurrency: concurrency,
			Queues: map[string]int{
				"critical": 6,
				"default":  3,
				"low":      1,
			},
			ErrorHandler: asynq.ErrorHandlerFunc(w.handleTaskError),
		},
	)
}

// SetConcurrency configures worker concurrency before Start() is called.
func (w *Worker) SetConcurrency(concurrency int) {
	if concurrency <= 0 {
		return
	}
	w.concurrency = concurrency
	w.srv = w.buildServer(concurrency)
}

// SetErrorHandler registers an additional callback invoked when any task returns an error or panics.
func (w *Worker) SetErrorHandler(fn func(ctx context.Context, task *asynq.Task, err error)) {
	w.errMu.Lock()
	w.errorHandler = fn
	w.errMu.Unlock()
}

func (w *Worker) handleTaskError(ctx context.Context, task *asynq.Task, err error) {
	if err == nil {
		return
	}
	retried, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	taskType := ""
	if task != nil {
		taskType = task.Type()
	}
	isPanic := asynq.IsPanicError(err)
	exhausted := maxRetry > 0 && retried >= maxRetry

	if w.logger != nil {
		if isPanic || exhausted {
			w.logger.Error("asynq task failed permanently",
				"task_type", taskType,
				"retried", retried,
				"max_retry", maxRetry,
				"panic", isPanic,
				"err", err,
			)
		} else {
			w.logger.Warn("asynq task failed, will retry",
				"task_type", taskType,
				"retried", retried,
				"max_retry", maxRetry,
				"err", err,
			)
		}
	}

	if isPanic || exhausted {
		sentry.WithScope(func(scope *sentry.Scope) {
			scope.SetTag("asynq.task_type", taskType)
			scope.SetContext("asynq", sentry.Context{
				"retried":   retried,
				"max_retry": maxRetry,
				"panic":     isPanic,
			})
			sentry.CaptureException(err)
		})
	}

	w.errMu.RLock()
	custom := w.errorHandler
	w.errMu.RUnlock()
	if custom != nil {
		custom(ctx, task, err)
	}
}

func registerPeriodicSchedulerTasks(sched *asynq.Scheduler) error {
	if _, err := sched.Register(
		"0 */6 * * *",
		asynq.NewTask(TaskMaintenanceGC, nil),
		asynq.Queue("low"),
		asynq.Unique(10*time.Minute),
		asynq.MaxRetry(1),
	); err != nil {
		return fmt.Errorf("queue.EnableMaintenanceGC: register cron: %w", err)
	}
	if _, err := sched.Register(
		"@every 1h",
		asynq.NewTask(TaskAIDigestSweep, nil),
		asynq.Queue("low"),
		asynq.Unique(10*time.Minute),
		asynq.MaxRetry(1),
	); err != nil {
		return fmt.Errorf("queue.EnableMaintenanceGC: register digest sweep cron: %w", err)
	}
	return nil
}

// EnableMaintenanceGC configures periodic garbage collection (`maintenance:gc`) every 6 hours
// and proactive AI digest sweep (`ai:digest_sweep`) every hour.
func (w *Worker) EnableMaintenanceGC(pool *pgxpool.Pool, blobs storage.Store, redisAddr, redisPassword string, redisDB int) error {
	w.gcPool = pool
	w.gcBlobs = blobs

	sched := asynq.NewScheduler(
		asynq.RedisClientOpt{
			Addr:     redisAddr,
			Password: redisPassword,
			DB:       redisDB,
		},
		&asynq.SchedulerOpts{Location: time.UTC},
	)
	if err := registerPeriodicSchedulerTasks(sched); err != nil {
		return err
	}
	if err := sched.Start(); err != nil {
		return fmt.Errorf("queue.EnableMaintenanceGC: start scheduler: %w", err)
	}
	w.scheduler = sched
	return nil
}

func (w *Worker) Start() error {
	return w.srv.Start(w.mux)
}

func (w *Worker) Shutdown() {
	if w.scheduler != nil {
		w.scheduler.Shutdown()
	}
	w.srv.Shutdown()
}

func (w *Worker) handleSyncIncremental(ctx context.Context, t *asynq.Task) error {
	return w.handleSyncIncrementalPayload(ctx, t.Payload())
}

func (w *Worker) handleSyncBackfill(ctx context.Context, t *asynq.Task) error {
	return w.handleSyncBackfillPayload(ctx, t.Payload())
}

func (w *Worker) handleSendEmail(ctx context.Context, t *asynq.Task) error {
	return w.handleSendEmailPayload(ctx, t.Payload())
}

func (w *Worker) handleSendScheduled(ctx context.Context, t *asynq.Task) error {
	return w.handleSendScheduledPayload(ctx, t.Payload())
}

func (w *Worker) handleSendUndo(ctx context.Context, t *asynq.Task) error {
	return w.handleSendUndoPayload(ctx, t.Payload())
}

func (w *Worker) handleIMAPWriteback(ctx context.Context, t *asynq.Task) error {
	return w.handleIMAPWritebackPayload(ctx, t.Payload())
}

func (w *Worker) handleAppendSent(ctx context.Context, t *asynq.Task) error {
	return w.handleAppendSentPayload(ctx, t.Payload())
}

func (w *Worker) handleMaintenanceGC(ctx context.Context, _ *asynq.Task) error {
	return w.handleMaintenanceGCPayload(ctx, nil)
}

func (w *Worker) handleSnoozeWakeup(ctx context.Context, t *asynq.Task) error {
	return w.handleSnoozeWakeupPayload(ctx, t.Payload())
}

func (w *Worker) handleFollowupWakeup(ctx context.Context, t *asynq.Task) error {
	return w.handleFollowupWakeupPayload(ctx, t.Payload())
}

func (w *Worker) handleFetchBIMI(ctx context.Context, t *asynq.Task) error {
	return w.handleFetchBIMIPayload(ctx, t.Payload())
}

func (w *Worker) handleWebPush(ctx context.Context, t *asynq.Task) error {
	return w.handleWebPushPayload(ctx, t.Payload())
}

func (w *Worker) handleAIClassify(ctx context.Context, t *asynq.Task) error {
	return w.handleAIClassifyPayload(ctx, t.Payload())
}

func (w *Worker) handleAIClassifyBackfill(ctx context.Context, t *asynq.Task) error {
	return w.handleAIClassifyBackfillPayload(ctx, t.Payload())
}

func (w *Worker) handleAIEmbedSingle(ctx context.Context, t *asynq.Task) error {
	return w.handleAIEmbedSinglePayload(ctx, t.Payload())
}

func (w *Worker) handleAIReindexAll(ctx context.Context, t *asynq.Task) error {
	return w.handleAIReindexAllPayload(ctx, t.Payload())
}

func (w *Worker) handleAIAutoPreDraft(ctx context.Context, t *asynq.Task) error {
	return w.handleAIAutoPreDraftPayload(ctx, t.Payload())
}

func (w *Worker) handleAIDigestSweep(ctx context.Context, _ *asynq.Task) error {
	return w.handleAIDigestSweepPayload(ctx, nil)
}
