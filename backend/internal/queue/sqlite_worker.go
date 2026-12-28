package queue

import (
	"context"
	"encoding/json"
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

	"github.com/google/uuid"
)

const (
	sqliteDefaultConcurrency  = 3
	sqliteDefaultPollInterval = 1 * time.Second
	sqliteDefaultRetryBase    = 5 * time.Second
	sqliteJobRetentionAge     = 7 * 24 * time.Hour
)

// SQLiteWorkerOptions tunes polling, retry backoff, and concurrency for single-process local mode.
type SQLiteWorkerOptions struct {
	Concurrency  int
	PollInterval time.Duration
	RetryBase    time.Duration
	GCInterval   time.Duration
	DigestSweep  time.Duration
}

// SQLiteWorker persists and executes background tasks using SQLite's local_jobs table
// without requiring Redis or Asynq. It implements both Dispatcher and Runner.
type SQLiteWorker struct {
	db           dbx.DB
	concurrency  int
	pollInterval time.Duration
	retryBase    time.Duration
	gcInterval   time.Duration
	digestSweep  time.Duration
	exec         *Worker // reuses all 18 task handlers without instantiating an asynq.Server
	blobs        storage.Store
	logger       *slog.Logger

	customMu sync.RWMutex
	custom   map[string]func(ctx context.Context, payload []byte) error

	notifyCh chan struct{}
	stopMu   sync.Mutex
	started  bool
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// NewSQLiteWorker constructs a zero-Redis persistent task queue & worker backed by local_jobs.
func NewSQLiteWorker(
	db dbx.DB,
	mailSvc *mail.Service,
	bimiSvc *extras.BIMIService,
	pushSvc *extras.PushService,
	aiSvc *ai.Service,
	blobs storage.Store,
	logger *slog.Logger,
	opts SQLiteWorkerOptions,
) *SQLiteWorker {
	conc := opts.Concurrency
	if conc <= 0 {
		conc = sqliteDefaultConcurrency
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = sqliteDefaultPollInterval
	}
	retryBase := opts.RetryBase
	if retryBase <= 0 {
		retryBase = sqliteDefaultRetryBase
	}
	gcInterval := opts.GCInterval
	if gcInterval <= 0 {
		gcInterval = 6 * time.Hour
	}
	digestSweep := opts.DigestSweep
	if digestSweep <= 0 {
		digestSweep = 1 * time.Hour
	}
	return &SQLiteWorker{
		db:           db,
		concurrency:  conc,
		pollInterval: poll,
		retryBase:    retryBase,
		gcInterval:   gcInterval,
		digestSweep:  digestSweep,
		blobs:        blobs,
		logger:       logger,
		exec: &Worker{
			mailSvc: mailSvc,
			bimiSvc: bimiSvc,
			pushSvc: pushSvc,
			aiSvc:   aiSvc,
			gcDB:    db,
			gcBlobs: blobs,
			logger:  logger,
		},
		custom:   make(map[string]func(ctx context.Context, payload []byte) error),
		notifyCh: make(chan struct{}, 64),
	}
}

// RegisterHandler overrides or registers a handler for taskType (used by unit/integration tests).
func (w *SQLiteWorker) RegisterHandler(taskType string, fn func(ctx context.Context, payload []byte) error) {
	w.customMu.Lock()
	w.custom[taskType] = fn
	w.customMu.Unlock()
}

// SetBIMIService wires the BIMI service after construction to avoid circular init with BIMIEnqueuer.
func (w *SQLiteWorker) SetBIMIService(bimiSvc *extras.BIMIService) {
	if w != nil && w.exec != nil {
		w.exec.bimiSvc = bimiSvc
	}
}

// Start recovers interrupted running jobs, launches worker goroutines, and starts periodic maintenance.
func (w *SQLiteWorker) Start() error {
	w.stopMu.Lock()
	defer w.stopMu.Unlock()
	if w.started {
		return nil
	}
	if w.db == nil {
		return fmt.Errorf("queue.SQLiteWorker.Start: database is nil")
	}

	// Recover tasks left in 'running' state after a crash or abrupt termination.
	now := dbx.NowUTC()
	if tag, err := w.db.Exec(context.Background(), `
		UPDATE local_jobs
		SET status = 'pending', updated_at = $1
		WHERE status = 'running'
	`, now); err != nil {
		return fmt.Errorf("queue.SQLiteWorker.Start: recover running jobs: %w", err)
	} else if tag.RowsAffected() > 0 && w.logger != nil {
		w.logger.Info("sqlite worker recovered interrupted jobs", "count", tag.RowsAffected())
	}

	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.started = true

	for i := 0; i < w.concurrency; i++ {
		w.wg.Add(1)
		go w.workerLoop(ctx)
	}
	w.wg.Add(1)
	go w.periodicLoop(ctx)

	w.wake()
	return nil
}

// Shutdown cancels worker polling and waits for in-flight tasks to complete cleanly.
func (w *SQLiteWorker) Shutdown() {
	w.stopMu.Lock()
	if !w.started {
		w.stopMu.Unlock()
		return
	}
	cancel := w.cancel
	w.started = false
	w.cancel = nil
	w.stopMu.Unlock()

	if cancel != nil {
		cancel()
	}
	w.wg.Wait()
}

// Close satisfies Dispatcher; Shutdown manages worker goroutine lifecycle.
func (w *SQLiteWorker) Close() error {
	w.Shutdown()
	return nil
}

func (w *SQLiteWorker) wake() {
	select {
	case w.notifyCh <- struct{}{}:
	default:
	}
}

func (w *SQLiteWorker) enqueue(ctx context.Context, queueName, taskType string, payload any, dedupKey string, runAt time.Time, maxRetries int) error {
	if w == nil || w.db == nil {
		return fmt.Errorf("queue.SQLiteWorker: database unavailable")
	}
	if queueName == "" {
		queueName = "default"
	}
	if maxRetries <= 0 {
		maxRetries = 1
	}
	var raw []byte
	if payload == nil {
		raw = []byte("{}")
	} else if b, ok := payload.([]byte); ok {
		if len(b) == 0 {
			raw = []byte("{}")
		} else {
			raw = b
		}
	} else {
		var err error
		raw, err = json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("queue.SQLiteWorker.enqueue(%s): marshal: %w", taskType, err)
		}
	}
	now := dbx.NowUTC()
	if runAt.IsZero() {
		runAt = now
	} else {
		runAt = runAt.UTC()
	}
	var dedupParam any
	if strings.TrimSpace(dedupKey) != "" {
		dedupParam = strings.TrimSpace(dedupKey)
	}

	_, err := w.db.Exec(ctx, `
		INSERT INTO local_jobs (id, queue, task_type, payload_json, dedup_key, run_at, status, attempts, max_retries, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', 0, $7, $8, $8)
	`, uuid.New(), queueName, taskType, json.RawMessage(raw), dedupParam, runAt, maxRetries, now)
	if err != nil {
		if dbx.IsUniqueViolation(err) {
			return nil
		}
		return fmt.Errorf("queue.SQLiteWorker.enqueue(%s): insert: %w", taskType, err)
	}
	if !runAt.After(now.Add(50 * time.Millisecond)) {
		w.wake()
	}
	return nil
}

func (w *SQLiteWorker) cancelByDedupKey(ctx context.Context, dedupKey string) error {
	if w == nil || w.db == nil || strings.TrimSpace(dedupKey) == "" {
		return nil
	}
	_, err := w.db.Exec(ctx, `
		UPDATE local_jobs
		SET status = 'cancelled', updated_at = $1
		WHERE dedup_key = $2 AND status = 'pending'
	`, dbx.NowUTC(), strings.TrimSpace(dedupKey))
	return err
}

type claimedLocalJob struct {
	id         uuid.UUID
	taskType   string
	payload    []byte
	attempts   int
	maxRetries int
}

func (w *SQLiteWorker) claimNextDue(ctx context.Context) (*claimedLocalJob, error) {
	tx, err := w.db.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := dbx.NowUTC()
	var job claimedLocalJob
	var payloadStr string
	err = tx.QueryRow(ctx, `
		SELECT id, task_type, payload_json, attempts, max_retries
		FROM local_jobs
		WHERE status = 'pending' AND run_at <= $1
		ORDER BY
			CASE queue WHEN 'critical' THEN 0 WHEN 'default' THEN 1 ELSE 2 END ASC,
			run_at ASC,
			created_at ASC
		LIMIT 1
	`, now).Scan(&job.id, &job.taskType, &payloadStr, &job.attempts, &job.maxRetries)
	if dbx.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	job.payload = []byte(payloadStr)

	tag, err := tx.Exec(ctx, `
		UPDATE local_jobs
		SET status = 'running', attempts = attempts + 1, updated_at = $1
		WHERE id = $2 AND status = 'pending'
	`, now, job.id)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	job.attempts++
	return &job, nil
}

func (w *SQLiteWorker) workerLoop(ctx context.Context) {
	defer w.wg.Done()
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		for {
			if ctx.Err() != nil {
				return
			}
			job, err := w.claimNextDue(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				if w.logger != nil {
					w.logger.Warn("sqlite worker claim job failed", "err", err)
				}
				break
			}
			if job == nil {
				break
			}
			w.runJob(ctx, job)
		}

		select {
		case <-ctx.Done():
			return
		case <-w.notifyCh:
		case <-ticker.C:
		}
	}
}

func (w *SQLiteWorker) runJob(ctx context.Context, job *claimedLocalJob) {
	err := w.dispatchTask(ctx, job.taskType, job.payload)
	now := dbx.NowUTC()
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err == nil {
		_, _ = w.db.Exec(updateCtx, `
			UPDATE local_jobs
			SET status = 'done', last_error = NULL, updated_at = $1
			WHERE id = $2
		`, now, job.id)
		return
	}

	errMsg := err.Error()
	if len(errMsg) > 1000 {
		errMsg = errMsg[:1000]
	}

	if job.attempts < job.maxRetries && ctx.Err() == nil {
		shift := job.attempts - 1
		if shift < 0 {
			shift = 0
		}
		if shift > 6 {
			shift = 6
		}
		nextRun := now.Add(w.retryBase * time.Duration(1<<shift))
		_, _ = w.db.Exec(updateCtx, `
			UPDATE local_jobs
			SET status = 'pending', run_at = $1, last_error = $2, updated_at = $3
			WHERE id = $4
		`, nextRun, errMsg, now, job.id)
		if w.logger != nil {
			w.logger.Warn("sqlite worker task failed, scheduled retry",
				"task_type", job.taskType, "attempt", job.attempts, "max_retries", job.maxRetries, "next_run", nextRun, "err", err)
		}
		return
	}

	_, _ = w.db.Exec(updateCtx, `
		UPDATE local_jobs
		SET status = 'failed', last_error = $1, updated_at = $2
		WHERE id = $3
	`, errMsg, now, job.id)
	if w.logger != nil {
		w.logger.Error("sqlite worker task failed permanently",
			"task_type", job.taskType, "attempts", job.attempts, "err", err)
	}
}

func (w *SQLiteWorker) dispatchTask(ctx context.Context, taskType string, payload []byte) (retErr error) {
	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("panic in task %s: %v", taskType, r)
		}
	}()

	w.customMu.RLock()
	customFn := w.custom[taskType]
	w.customMu.RUnlock()
	if customFn != nil {
		return customFn(ctx, payload)
	}

	switch taskType {
	case TaskSyncIncremental:
		return w.exec.handleSyncIncrementalPayload(ctx, payload)
	case TaskSyncBackfill:
		return w.exec.handleSyncBackfillPayload(ctx, payload)
	case TaskSendEmail:
		return w.exec.handleSendEmailPayload(ctx, payload)
	case TaskSendScheduled:
		return w.exec.handleSendScheduledPayload(ctx, payload)
	case TaskSendUndo:
		return w.exec.handleSendUndoPayload(ctx, payload)
	case TaskSnoozeWakeup:
		return w.exec.handleSnoozeWakeupPayload(ctx, payload)
	case TaskFollowupWakeup:
		return w.exec.handleFollowupWakeupPayload(ctx, payload)
	case TaskIMAPWriteback:
		return w.exec.handleIMAPWritebackPayload(ctx, payload)
	case TaskAppendSent:
		return w.exec.handleAppendSentPayload(ctx, payload)
	case TaskFetchBIMI:
		return w.exec.handleFetchBIMIPayload(ctx, payload)
	case TaskWebPush:
		return w.exec.handleWebPushPayload(ctx, payload)
	case TaskAIClassify:
		return w.exec.handleAIClassifyPayload(ctx, payload)
	case TaskAIClassifyBackfill:
		return w.exec.handleAIClassifyBackfillPayload(ctx, payload)
	case TaskAIEmbedSingle:
		return w.exec.handleAIEmbedSinglePayload(ctx, payload)
	case TaskAIReindexAll:
		return w.exec.handleAIReindexAllPayload(ctx, payload)
	case TaskAIAutoPreDraft:
		return w.exec.handleAIAutoPreDraftPayload(ctx, payload)
	case TaskAIDigestSweep:
		return w.exec.handleAIDigestSweepPayload(ctx, payload)
	case TaskMaintenanceGC:
		return w.exec.handleMaintenanceGCPayload(ctx, payload)
	default:
		return fmt.Errorf("unknown task type %q", taskType)
	}
}

func (w *SQLiteWorker) periodicLoop(ctx context.Context) {
	defer w.wg.Done()
	gcTicker := time.NewTicker(w.gcInterval)
	digestTicker := time.NewTicker(w.digestSweep)
	defer gcTicker.Stop()
	defer digestTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-gcTicker.C:
			_ = w.EnqueueMaintenanceGC(ctx)
			cutoff := dbx.NowUTC().Add(-sqliteJobRetentionAge)
			_, _ = w.db.Exec(ctx, `
				DELETE FROM local_jobs
				WHERE status IN ('done', 'cancelled', 'failed') AND updated_at < $1
			`, cutoff)
		case <-digestTicker.C:
			_ = w.EnqueueDigestSweep(ctx)
		}
	}
}

// ============================================================
// Dispatcher Implementation
// ============================================================

func (w *SQLiteWorker) EnqueueSync(ctx context.Context, userID, accountID uuid.UUID) error {
	return w.enqueue(ctx, "critical", TaskSyncIncremental, SyncPayload{
		UserID: userID, AccountID: accountID,
	}, "sync:"+accountID.String(), time.Time{}, 3)
}

func (w *SQLiteWorker) EnqueueBackfill(ctx context.Context, userID, accountID uuid.UUID) error {
	return w.EnqueueBackfillRole(ctx, userID, accountID, "inbox")
}

func (w *SQLiteWorker) EnqueueBackfillRole(ctx context.Context, userID, accountID uuid.UUID, folderRole string) error {
	return w.enqueue(ctx, "low", TaskSyncBackfill, SyncPayload{
		UserID: userID, AccountID: accountID, FolderRole: folderRole,
	}, fmt.Sprintf("backfill:%s:%s", accountID.String(), folderRole), time.Time{}, 2)
}

func (w *SQLiteWorker) EnqueueUndoSend(ctx context.Context, userID, messageID uuid.UUID, undoToken string, delay time.Duration) error {
	runAt := dbx.NowUTC()
	if delay > 0 {
		runAt = runAt.Add(delay)
	}
	return w.enqueue(ctx, "critical", TaskSendUndo, UndoSendPayload{
		UserID: userID, MessageID: messageID, UndoToken: undoToken,
	}, "undo_send:"+undoToken, runAt, 3)
}

func (w *SQLiteWorker) CancelUndoSendTask(ctx context.Context, undoToken string) error {
	if strings.TrimSpace(undoToken) == "" {
		return nil
	}
	return w.cancelByDedupKey(ctx, "undo_send:"+strings.TrimSpace(undoToken))
}

func (w *SQLiteWorker) EnqueueMaintenanceGC(ctx context.Context) error {
	return w.enqueue(ctx, "low", TaskMaintenanceGC, nil, "maintenance:gc", time.Time{}, 1)
}

func (w *SQLiteWorker) EnqueueSend(ctx context.Context, userID uuid.UUID, req mail.SendRequest) error {
	return w.enqueue(ctx, "critical", TaskSendEmail, SendPayload{
		UserID: userID, Request: req,
	}, "", time.Time{}, 3)
}

func (w *SQLiteWorker) EnqueueScheduledSend(ctx context.Context, userID, messageID uuid.UUID, sendAt time.Time) error {
	return w.EnqueueScheduledSendWithToken(ctx, userID, messageID, "", sendAt)
}

func (w *SQLiteWorker) EnqueueScheduledSendWithToken(ctx context.Context, userID, messageID uuid.UUID, scheduleToken string, sendAt time.Time) error {
	tok := strings.TrimSpace(scheduleToken)
	taskKey := messageID.String()
	if tok != "" {
		taskKey = tok
	}
	return w.enqueue(ctx, "critical", TaskSendScheduled, ScheduledSendPayload{
		UserID: userID, MessageID: messageID, ScheduleToken: tok,
	}, "sched_send:"+taskKey, sendAt, 3)
}

func (w *SQLiteWorker) CancelScheduledSendTask(ctx context.Context, scheduleToken string, messageID uuid.UUID) error {
	var firstErr error
	if tok := strings.TrimSpace(scheduleToken); tok != "" {
		if err := w.cancelByDedupKey(ctx, "sched_send:"+tok); err != nil {
			firstErr = err
		}
	}
	if messageID != uuid.Nil {
		if err := w.cancelByDedupKey(ctx, "sched_send:"+messageID.String()); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (w *SQLiteWorker) EnqueueSnoozeWakeup(ctx context.Context, userID, threadID uuid.UUID, wakeupAt time.Time) error {
	return w.enqueue(ctx, "critical", TaskSnoozeWakeup, SnoozePayload{
		UserID: userID, ThreadID: threadID,
	}, fmt.Sprintf("snooze:%s:%d", threadID.String(), wakeupAt.UTC().Unix()), wakeupAt, 3)
}

func (w *SQLiteWorker) EnqueueFollowupWakeup(ctx context.Context, userID, threadID uuid.UUID, followupAt time.Time) error {
	return w.enqueue(ctx, "critical", TaskFollowupWakeup, FollowupPayload{
		UserID: userID, ThreadID: threadID,
	}, fmt.Sprintf("followup:%s:%d", threadID.String(), followupAt.UTC().Unix()), followupAt, 3)
}

func (w *SQLiteWorker) EnqueueIMAPWriteback(ctx context.Context, userID uuid.UUID, action string, targets []mail.IMAPSyncTarget, destRemotePath string) error {
	return w.enqueue(ctx, "default", TaskIMAPWriteback, IMAPWritebackPayload{
		UserID: userID, Action: action, Targets: targets, DestRemotePath: destRemotePath,
	}, "", time.Time{}, 5)
}

func (w *SQLiteWorker) EnqueueAppendSent(ctx context.Context, userID, accountID uuid.UUID, sentPath string, rawMIME []byte) error {
	return w.enqueue(ctx, "default", TaskAppendSent, AppendSentPayload{
		UserID: userID, AccountID: accountID, SentPath: sentPath, RawMIME: rawMIME,
	}, "", time.Time{}, 5)
}

func (w *SQLiteWorker) EnqueueBIMI(ctx context.Context, domain string) error {
	return w.enqueue(ctx, "default", TaskFetchBIMI, BIMIPayload{Domain: domain}, "bimi:"+strings.ToLower(strings.TrimSpace(domain)), time.Time{}, 1)
}

func (w *SQLiteWorker) EnqueueWebPush(ctx context.Context, userID uuid.UUID, p extras.PushPayload) error {
	return w.enqueue(ctx, "default", TaskWebPush, PushTaskPayload{UserID: userID, Payload: p}, "", time.Time{}, 2)
}

func (w *SQLiteWorker) EnqueueClassify(ctx context.Context, p ClassifyPayload) error {
	return w.enqueue(ctx, "default", TaskAIClassify, p, "classify:"+p.ThreadID.String(), time.Time{}, 5)
}

func (w *SQLiteWorker) EnqueueClassifyBackfill(ctx context.Context, userID *uuid.UUID, force bool) error {
	scope := "all"
	if userID != nil {
		scope = userID.String()
	}
	return w.enqueue(ctx, "low", TaskAIClassifyBackfill, ClassifyBackfillPayload{
		UserID: userID, Force: force,
	}, "ai_classify_backfill:"+scope, time.Time{}, 1)
}

func (w *SQLiteWorker) EnqueueEmbedSingle(ctx context.Context, messageID uuid.UUID) error {
	return w.enqueue(ctx, "default", TaskAIEmbedSingle, EmbedSinglePayload{MessageID: messageID}, "embed:"+messageID.String(), time.Time{}, 5)
}

func (w *SQLiteWorker) EnqueueReindexEmbeddings(ctx context.Context, modelID int) error {
	return w.enqueue(ctx, "low", TaskAIReindexAll, ReindexPayload{ModelID: modelID}, fmt.Sprintf("ai_reindex:%d", modelID), time.Time{}, 1)
}

func (w *SQLiteWorker) EnqueueAutoPreDraft(ctx context.Context, userID, threadID uuid.UUID) error {
	return w.enqueue(ctx, "low", TaskAIAutoPreDraft, AutoPreDraftPayload{
		UserID: userID, ThreadID: threadID,
	}, "auto_predraft:"+threadID.String(), dbx.NowUTC().Add(4*time.Second), 1)
}

func (w *SQLiteWorker) EnqueueDigestSweep(ctx context.Context) error {
	return w.enqueue(ctx, "low", TaskAIDigestSweep, nil, "ai:digest_sweep", time.Time{}, 1)
}
