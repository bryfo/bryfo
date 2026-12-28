package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/api"
	"bryfo/internal/auth"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/extras"
	"bryfo/internal/localbus"
	"bryfo/internal/mail"
	mcpserver "bryfo/internal/mcp"
	"bryfo/internal/netguard"
	"bryfo/internal/queue"
	"bryfo/internal/settings"
	"bryfo/internal/sse"
	"bryfo/internal/storage"
	"bryfo/internal/tools"

	"github.com/google/uuid"
)

// runLocalMode boots a zero-Redis, zero-PostgreSQL single-process Bryfo instance backed by SQLite,
// in-process localbus.KV, in-process SSE hub, and persistent SQLiteWorker (local_jobs).
func runLocalMode(
	ctx context.Context,
	stop context.CancelFunc,
	cfg *config.Config,
	keyring *crypto.KeyRing,
	logLevelVar *slog.LevelVar,
	logger *slog.Logger,
) error {
	config.ApplyRuntimeMemoryTuning(96<<20, 50)
	database, err := dbx.Open(ctx, cfg.DatabaseURL, dbx.OpenOptions{MaxConns: cfg.DBMaxConns})
	if err != nil {
		return fmt.Errorf("open sqlite database: %w", err)
	}
	defer func() {
		// Shrink SQLite page cache and checkpoint WAL cleanly on graceful shutdown so the single .db file is self-contained.
		cpCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = dbx.ShrinkSQLiteMemory(cpCtx, database)
		_, _ = database.Exec(cpCtx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		cancel()
		_ = database.Close()
	}()

	if cfg.AutoMigrate {
		if err := db.MigrateDB(ctx, database, logger); err != nil {
			return fmt.Errorf("sqlite migration: %w", err)
		}
	}

	kvStopCh := make(chan struct{})
	defer close(kvStopCh)
	localKV := localbus.NewKV()
	localKV.StartSweeper(kvStopCh)

	settingsStore := settings.NewStoreWithDB(database, keyring, cfg)
	if obs, oErr := settingsStore.ResolveObservabilityConfig(ctx, settings.ObservabilitySeed{}); oErr == nil {
		applyLogLevel(logLevelVar, obs.LogLevel)
	}

	localStore, err := storage.NewLocalStore(cfg.BlobDir)
	if err != nil {
		return fmt.Errorf("init local blob store: %w", err)
	}
	if wErr := localStore.ProbeWritable(); wErr != nil {
		logger.Warn(
			"local blob storage directory is not writable; mail sync and attachment storage will fail until directory permissions are fixed",
			"blob_dir", cfg.BlobDir,
			"err", wErr,
		)
	}
	dedupStore := storage.NewDedupStoreWithDB(localStore, database, nil)
	var blobs storage.Store = dedupStore

	sseHub := sse.NewHub(nil, logger)
	authSvc := auth.NewServiceWithDB(database, nil, keyring, cfg, logger)
	authSvc.SetSettingsStore(settingsStore)
	authSvc.SetSSEHub(sseHub)

	var (
		ssrfDedupMu sync.Mutex
		ssrfDedup   = make(map[string]time.Time)
	)
	netguard.SetBlockedObserver(func(bctx context.Context, target, ip string) {
		if bctx == nil {
			bctx = context.Background()
		}
		var actorID *uuid.UUID
		actorEmail := ""
		actorKey := "anon"
		if sess := auth.SessionFromContext(bctx); sess != nil {
			uid := sess.UserID
			actorID = &uid
			actorEmail = sess.Email
			actorKey = uid.String()
		}
		clientIP := auth.ClientIPFromContext(bctx)
		dedupKey := clientIP + "|" + actorKey + "|" + target
		now := time.Now()
		ssrfDedupMu.Lock()
		if exp, exists := ssrfDedup[dedupKey]; exists && now.Before(exp) {
			ssrfDedupMu.Unlock()
			return
		}
		if len(ssrfDedup) > 512 {
			for k, exp := range ssrfDedup {
				if !now.Before(exp) {
					delete(ssrfDedup, k)
				}
			}
		}
		ssrfDedup[dedupKey] = now.Add(15 * time.Second)
		ssrfDedupMu.Unlock()

		logger.Warn("security.ssrf.blocked",
			"target", target,
			"resolved_ip", ip,
			"client_ip", clientIP,
			"actor_id", actorID,
			"actor_email", actorEmail,
		)
	})

	if cfg.BootstrapAdminEmail != "" && cfg.BootstrapAdminPassword != "" {
		if err := authSvc.EnsureBootstrapAdmin(ctx, cfg.BootstrapAdminEmail, cfg.BootstrapAdminPassword, cfg.BootstrapAdminName); err != nil {
			return fmt.Errorf("bootstrap local admin: %w", err)
		}
	} else {
		if _, err := authSvc.EnsureLocalUser(ctx); err != nil {
			return fmt.Errorf("ensure local user: %w", err)
		}
	}

	extSvc := extras.NewServiceWithDB(database)
	pushSvc := extras.NewPushServiceWithDB(database, settingsStore, logger)

	aiSvc := ai.NewServiceWithDB(database, settingsStore, sseHub, logger)
	aiSvc.SetLocalKV(localKV)
	aiSvc.SetLocalMode(true)
	aiSvc.SetKeyRing(keyring)
	aiSvc.SetAllowPrivateEndpoints(cfg.AIAllowPrivateEndpoints)
	aiSvc.SetAIDisabledChecker(func(actx context.Context) bool {
		return readRuntimeKillSwitches(actx, settingsStore).AIDisabled
	})
	aiSvc.SetUserActiveChecker(func(actx context.Context, userID uuid.UUID) bool {
		if userID == uuid.Nil {
			return false
		}
		u, gErr := authSvc.GetUserByID(actx, userID)
		return gErr == nil && u != nil && u.IsActive
	})
	aiSvc.StartMaintenance(ctx)

	mailSvc := mail.NewServiceWithDB(database, nil, keyring, blobs, sseHub, logger)
	mailSvc.SetLocalKV(localKV)
	mailSvc.SetOAuthConfig(cfg)
	mailSvc.SetSettingsStore(settingsStore)
	mailSvc.SetAllowPrivateServers(cfg.MailAllowPrivateServers)
	mailSvc.SetOutboundSendGuard(func(gctx context.Context, _ uuid.UUID, _ int) error {
		if readRuntimeKillSwitches(gctx, settingsStore).OutboundSMTPPaused {
			return mail.ErrOutboundSMTPPaused
		}
		return nil
	})
	mailSvc.SetEmergencyReadOnlyChecker(func(ectx context.Context) bool {
		if sess := auth.SessionFromContext(ectx); sess != nil && sess.Role == "admin" {
			return false
		}
		return readRuntimeKillSwitches(ectx, settingsStore).EmergencyReadOnly
	})

	sqliteWorker := queue.NewSQLiteWorker(
		database,
		mailSvc,
		nil,
		pushSvc,
		aiSvc,
		blobs,
		logger,
		queue.SQLiteWorkerOptions{
			Concurrency: cfg.WorkerConcurrency,
		},
	)
	bimiSvc := extras.NewBIMIServiceWithDB(database, nil, blobs, sqliteWorker)
	sqliteWorker.SetBIMIService(bimiSvc)

	aiSvc.SetReindexEnqueuer(sqliteWorker)
	aiSvc.SetClassifyEnqueuer(sqliteWorker)
	mailSvc.SetScheduleEnqueuer(sqliteWorker)
	mailSvc.SetUndoEnqueuer(sqliteWorker)
	mailSvc.SetIMAPWritebackEnqueuer(sqliteWorker)

	idleMgr := mail.NewIDLEManager(mailSvc, sqliteWorker, logger)
	mailSvc.SetSyncHooks(
		sqliteWorker,
		func(acc mail.Account) { idleMgr.WatchAccount(acc) },
		func(accountID uuid.UUID) { idleMgr.StopAccount(accountID) },
	)

	mailSvc.SetIngestHook(func(hctx context.Context, evt mail.IngestEvent) {
		if domain := extras.NormalizeDomain(evt.FromEmail); domain != "" {
			_ = sqliteWorker.EnqueueBIMI(hctx, domain)
		}
		if evt.FolderRole == "inbox" {
			if evt.LiveOTP {
				_ = sseHub.PublishLive(hctx, evt.UserID, "mail.otp", map[string]any{
					"thread_id": evt.ThreadID, "otp_code": evt.OTPCode,
				})
			}
			if !evt.SkipAI {
				classification := queue.ClassifyPayload{
					UserID:    evt.UserID,
					ThreadID:  evt.ThreadID,
					AccountID: evt.AccountID.String(),
					Subject:   evt.Subject,
					FromEmail: evt.FromEmail,
					Snippet:   evt.Snippet,
				}
				if !evt.IsRead {
					classification.OTPMessageID = evt.MessageID.String()
				}
				_ = sqliteWorker.EnqueueClassify(hctx, classification)
				_ = sqliteWorker.EnqueueAutoPreDraft(hctx, evt.UserID, evt.ThreadID)
			}
		}
		if !evt.SkipAI {
			_ = sqliteWorker.EnqueueEmbedSingle(hctx, evt.MessageID)
		}
	})

	toolSvc := tools.NewServiceWithDB(database, mailSvc, extSvc, aiSvc, pushSvc, sseHub)
	isMCPDisabled := func(mctx context.Context) bool {
		return readRuntimeKillSwitches(mctx, settingsStore).MCPDisabled
	}
	mcpserver.SetMCPDisabledChecker(isMCPDisabled)
	toolSvc.SetMCPDisabledChecker(isMCPDisabled)

	authSvc.SetUserDisconnectHook(func(dctx context.Context, userID uuid.UUID) {
		if dctx == nil {
			dctx = context.Background()
		}
		_ = sseHub.DisconnectUser(dctx, userID)
	})
	authSvc.SetUserContainmentHook(func(cctx context.Context, userID uuid.UUID) {
		if cctx == nil {
			cctx = context.Background()
		}
		tctx, cancel := context.WithTimeout(context.WithoutCancel(cctx), 10*time.Second)
		defer cancel()
		_ = sseHub.DisconnectUser(tctx, userID)
		if cErr := mailSvc.ContainmentFreezeUserMail(tctx, userID); cErr != nil {
			logger.Warn("containment freeze user mail failed", "user_id", userID, "err", cErr)
		}
		if _, cErr := toolSvc.RejectAllPendingActionsForUser(tctx, userID); cErr != nil {
			logger.Warn("reject pending mcp actions on user containment failed", "user_id", userID, "err", cErr)
		}
	})

	settingsStore.OnChange(func(_ string) {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if obs, rErr := settingsStore.ResolveObservabilityConfig(rctx, settings.ObservabilitySeed{}); rErr == nil {
			applyLogLevel(logLevelVar, obs.LogLevel)
		}
	})

	if err := sqliteWorker.Start(); err != nil {
		return fmt.Errorf("start sqlite worker: %w", err)
	}
	if err := mailSvc.ReconcileScheduledWork(ctx); err != nil {
		logger.Warn("local mode: reconcile scheduled work failed", "err", err)
	}
	if err := idleMgr.Start(ctx); err != nil {
		sqliteWorker.Shutdown()
		return fmt.Errorf("start imap idle manager: %w", err)
	}

	if os.Getenv("BRYFO_WATCH_STDIN_EOF") == "1" {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			select {
			case <-ctx.Done():
			default:
				logger.Info("parent stdin closed; initiating graceful local shutdown")
				stop()
			}
		}()
	}

	var shuttingDown atomic.Bool
	router := api.NewRouter(
		authSvc, mailSvc, extSvc, bimiSvc, pushSvc,
		aiSvc, toolSvc, settingsStore, sqliteWorker, sseHub,
		cfg.WebDistDir, logger,
		api.WithDedupStore(dedupStore),
		api.WithBlobStore(blobs),
		api.WithDBReadiness(database, shuttingDown.Load),
		api.WithLocalShutdown(stop),
	)
	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           router,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	go func() {
		logger.Info("bryfo local engine listening",
			"addr", cfg.ListenAddr,
			"deployment_mode", cfg.DeploymentMode,
			"db", "sqlite",
			"web_dist_dir", cfg.WebDistDir,
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("local http server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down bryfo local engine")
	shuttingDown.Store(true)
	sseHub.Shutdown()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()
	go func() {
		defer wg.Done()
		idleMgr.StopAll()
	}()
	go func() {
		defer wg.Done()
		sqliteWorker.Shutdown()
	}()
	wg.Wait()
	logger.Info("bryfo local engine stopped cleanly")
	return nil
}
