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

func isDeletedMailResource(err error) bool {
	return err != nil && (errors.Is(err, mail.ErrNotFound) || errors.Is(err, mail.ErrUserDisabled))
}

func (w *Worker) handleSyncIncremental(ctx context.Context, t *asynq.Task) error {
	var p SyncPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleSyncBackfill(ctx context.Context, t *asynq.Task) error {
	var p SyncPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleSendEmail(ctx context.Context, t *asynq.Task) error {
	var p SendPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleSendScheduled(ctx context.Context, t *asynq.Task) error {
	var p ScheduledSendPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleSendUndo(ctx context.Context, t *asynq.Task) error {
	var p UndoSendPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	if w.mailSvc == nil {
		return nil
	}
	return w.mailSvc.ExecuteUndoSend(ctx, p.UserID, p.MessageID, p.UndoToken)
}

func (w *Worker) handleIMAPWriteback(ctx context.Context, t *asynq.Task) error {
	var p IMAPWritebackPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleAppendSent(ctx context.Context, t *asynq.Task) error {
	var p AppendSentPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleMaintenanceGC(ctx context.Context, _ *asynq.Task) error {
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

func (w *Worker) handleSnoozeWakeup(ctx context.Context, t *asynq.Task) error {
	var p SnoozePayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleFollowupWakeup(ctx context.Context, t *asynq.Task) error {
	var p FollowupPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleFetchBIMI(ctx context.Context, t *asynq.Task) error {
	var p BIMIPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	if w.bimiSvc == nil {
		return nil
	}
	return w.bimiSvc.FetchAndCache(ctx, p.Domain)
}

func (w *Worker) handleWebPush(ctx context.Context, t *asynq.Task) error {
	var p PushTaskPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	if w.pushSvc == nil {
		return nil
	}
	return w.pushSvc.SendToUser(ctx, p.UserID, p.Payload)
}

func (w *Worker) handleAIClassify(ctx context.Context, t *asynq.Task) error {
	var p ClassifyPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleAIClassifyBackfill(ctx context.Context, t *asynq.Task) error {
	var p ClassifyBackfillPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	return w.aiSvc.RunClassifyBackfill(ctx, p.UserID, p.Force)
}

func (w *Worker) handleAIEmbedSingle(ctx context.Context, t *asynq.Task) error {
	var p EmbedSinglePayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	return w.aiSvc.EmbedSingleMessage(ctx, p.MessageID)
}

func (w *Worker) handleAIReindexAll(ctx context.Context, t *asynq.Task) error {
	var p ReindexPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	if w.aiSvc == nil {
		return nil
	}
	return w.aiSvc.RunReindexJob(ctx, p.ModelID)
}

func (w *Worker) handleAIAutoPreDraft(ctx context.Context, t *asynq.Task) error {
	var p AutoPreDraftPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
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

func (w *Worker) handleAIDigestSweep(ctx context.Context, _ *asynq.Task) error {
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
