//go:build !local_lite

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/api"
	"bryfo/internal/auth"
	"bryfo/internal/billing"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/extras"
	"bryfo/internal/mail"
	"bryfo/internal/mailserver"
	mcpserver "bryfo/internal/mcp"
	"bryfo/internal/netguard"
	"bryfo/internal/ops"
	"bryfo/internal/privacy"
	"bryfo/internal/queue"
	"bryfo/internal/settings"
	"bryfo/internal/sse"
	"bryfo/internal/storage"
	"bryfo/internal/tools"

	"github.com/getsentry/sentry-go"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func applyLogLevel(lv *slog.LevelVar, raw string) {
	if lv == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		lv.Set(slog.LevelDebug)
	case "warn", "warning":
		lv.Set(slog.LevelWarn)
	case "error":
		lv.Set(slog.LevelError)
	default:
		lv.Set(slog.LevelInfo)
	}
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "rotate-keys":
			os.Exit(runRotateKeysCLI(os.Args[2:]))
		case "migrate":
			os.Exit(runMigrateCLI(os.Args[2:]))
		}
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config failed", "err", err)
		os.Exit(1)
	}
	privacy.SetAllowPrivateNER(cfg.DeploymentMode == "self_hosted" || cfg.DeploymentMode == "local")

	logLevelVar := &slog.LevelVar{}
	applyLogLevel(logLevelVar, cfg.LogLevel)
	handlerOpts := &slog.HandlerOptions{Level: logLevelVar}
	var logHandler slog.Handler
	if cfg.LogFormat == "json" {
		logHandler = slog.NewJSONHandler(os.Stdout, handlerOpts)
	} else {
		logHandler = slog.NewTextHandler(os.Stdout, handlerOpts)
	}
	logger := slog.New(logHandler)
	defer sentry.Flush(2 * time.Second)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	keyring, err := crypto.NewKeyRing(cfg.CredentialsEncryptionKeys)
	if err != nil {
		logger.Error("init keyring failed", "err", err)
		os.Exit(1)
	}

	if cfg.IsLocal() {
		if err := runLocalMode(ctx, stop, cfg, keyring, logLevelVar, logger); err != nil {
			logger.Error("local mode failed", "err", err)
			os.Exit(1)
		}
		return
	}

	config.ApplyContainerMemoryLimit(0)

	pool, err := db.ConnectWithMaxConns(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		logger.Error("connect postgres failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if cfg.AutoMigrate {
		if err := db.Migrate(ctx, pool, logger); err != nil {
			logger.Error("database migration failed", "err", err)
			os.Exit(1)
		}
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})
	if err := rdb.Ping(ctx).Err(); err != nil {
		logger.Error("connect redis/valkey failed", "addr", cfg.RedisAddr, "err", err)
		os.Exit(1)
	}
	defer func() { _ = rdb.Close() }()

	settingsStore := settings.NewStore(pool, keyring, cfg)
	settingsStore.SetRedis(rdb)
	_, _, _ = settingsStore.Get(ctx, settings.SitePolicyConfigKey)

	obsInit, err := settingsStore.ResolveObservabilityConfig(ctx, settings.ObservabilitySeed{})
	if err != nil {
		logger.Warn("resolve initial observability settings failed; falling back to env", "err", err)
		obsInit = settings.ObservabilityConfig{
			LogLevel:                       cfg.LogLevel,
			SentryDSN:                      cfg.SentryDSN,
			SentryConfigured:               strings.TrimSpace(cfg.SentryDSN) != "",
			MetricsToken:                   cfg.MetricsToken,
			MetricsTokenSet:                strings.TrimSpace(cfg.MetricsToken) != "",
			IDLEActiveWindowMinutes:        cfg.IDLEActiveWindowMinutes,
			IDLEOfflinePollIntervalMinutes: cfg.IDLEOfflinePollIntervalMinutes,
		}
	}
	applyLogLevel(logLevelVar, obsInit.LogLevel)

	var (
		sentryMu      sync.Mutex
		lastSentryDSN string
	)
	applySentryDSN := func(dsn string) {
		dsn = strings.TrimSpace(dsn)
		sentryMu.Lock()
		defer sentryMu.Unlock()
		if dsn == lastSentryDSN {
			return
		}
		if serr := sentry.Init(sentry.ClientOptions{
			Dsn:              dsn,
			Environment:      cfg.DeploymentMode,
			TracesSampleRate: 0.05,
			SendDefaultPII:   false,
			HTTPClient:       netguard.NewSafeHTTPClient(10*time.Second, !cfg.IsCloud(), 3),
		}); serr != nil {
			logger.Warn("init sentry failed", "err", serr)
			return
		}
		lastSentryDSN = dsn
		if dsn != "" {
			logger.Info("sentry error tracking enabled")
		}
	}
	applySentryDSN(obsInit.SentryDSN)

	storageInit, err := settingsStore.ResolveObjectStorageConfig(ctx, settings.ObjectStorageSeed{})
	if err != nil {
		logger.Warn("resolve initial storage settings failed; falling back to env", "err", err)
		storageInit = settings.ObjectStorageConfig{
			Backend:                cfg.StorageBackend,
			S3Endpoint:             cfg.S3Endpoint,
			S3Bucket:               cfg.S3Bucket,
			S3Region:               cfg.S3Region,
			S3AccessKeyID:          cfg.S3AccessKeyID,
			S3SecretAccessKey:      cfg.S3SecretAccessKey,
			S3ForcePathStyle:       cfg.S3ForcePathStyle,
			S3PresignDownload:      cfg.S3PresignDownload,
			OnDemandThresholdBytes: cfg.StorageOnDemandThresholdBytes,
		}
	}

	opsSvc := ops.NewService(pool, rdb, cfg.BlobDir, obsInit.MetricsToken, logger)
	opsSvc.SetBlobStorageMode(storageInit.Backend)

	localStore, err := storage.NewLocalStore(cfg.BlobDir)
	if err != nil {
		logger.Error("init local blob storage failed", "err", err)
		os.Exit(1)
	}
	if storageInit.Backend != "s3" {
		if wErr := localStore.ProbeWritable(); wErr != nil {
			logger.Warn(
				"local blob storage directory is not writable; mail sync and attachment storage will fail until directory ownership is fixed",
				"blob_dir", cfg.BlobDir,
				"remediation", "use named volume mail-blobs or run: docker compose exec -u 0 app chown -R bryfo:bryfo /data/blobs",
				"err", wErr,
			)
		}
	}
	dynStore := storage.NewDynamicStore(localStore)
	if storageInit.Backend == "s3" {
		s3Cfg := storage.S3Config{
			Endpoint:        storageInit.S3Endpoint,
			Bucket:          storageInit.S3Bucket,
			Region:          storageInit.S3Region,
			AccessKeyID:     storageInit.S3AccessKeyID,
			SecretAccessKey: storageInit.S3SecretAccessKey,
			ForcePathStyle:  storageInit.S3ForcePathStyle,
			PresignDownload: storageInit.S3PresignDownload,
		}
		s3Store, sErr := storage.NewSafeS3Store(ctx, s3Cfg, !cfg.IsCloud())
		if sErr != nil {
			logger.Error("init s3 blob storage failed", "err", sErr)
			os.Exit(1)
		}
		dynStore.SetS3(s3Store, s3Cfg, true)
	}
	dedupStore := storage.NewDedupStore(dynStore, pool, opsSvc.RecordStorageDedupHit)
	var blobs storage.Store = dedupStore

	sseHub := sse.NewHub(rdb, logger)
	authSvc := auth.NewService(pool, rdb, keyring, cfg, logger)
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
		ua := auth.UserAgentFromContext(bctx)
		dedupKey := clientIP + "|" + actorKey + "|" + strings.TrimSpace(target)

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

		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(bctx), 5*time.Second)
		defer cancel()
		authSvc.RecordAudit(auditCtx, auth.AuditEvent{
			ActorUserID: actorID,
			ActorEmail:  actorEmail,
			Action:      "security.ssrf.blocked",
			TargetType:  "network_target",
			TargetID:    strings.TrimSpace(target),
			IPAddress:   clientIP,
			UserAgent:   ua,
			Status:      "blocked",
			Metadata: map[string]any{
				"target":      strings.TrimSpace(target),
				"resolved_ip": strings.TrimSpace(ip),
			},
		})
	})

	if err := authSvc.EnsureBootstrapAdmin(ctx, cfg.BootstrapAdminEmail, cfg.BootstrapAdminPassword, cfg.BootstrapAdminName); err != nil {
		logger.Error("bootstrap admin failed", "err", err)
		os.Exit(1)
	}

	billingSvc := billing.NewService(pool, rdb, keyring, cfg, settingsStore, opsSvc, sseHub, logger)

	queueCli := queue.NewClientWithRetention(cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB, cfg.AsynqTaskRetention)
	defer func() { _ = queueCli.Close() }()

	extSvc := extras.NewService(pool)
	bimiSvc := extras.NewBIMIService(pool, rdb, blobs, queueCli)
	pushSvc := extras.NewPushService(pool, settingsStore, logger)

	expiryNoticeFn := func(nctx context.Context, userID uuid.UUID, planID string, daysLeft int) {
		if userID == uuid.Nil {
			return
		}
		notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(nctx), 15*time.Second)
		defer cancel()

		titleZH := "订阅即将到期提醒"
		bodyZH := fmt.Sprintf("您的 Bryfo %s 套餐将于 %d 天后到期，请及时续费以免进入只读宽限期。", strings.ToUpper(planID), daysLeft)
		titleEN := "Subscription Expiry Reminder"
		bodyEN := fmt.Sprintf("Your Bryfo %s plan expires in %d day(s). Renew in Billing Center to avoid read-only grace period.", strings.ToUpper(planID), daysLeft)

		if err := pushSvc.SendToUser(notifyCtx, userID, extras.PushPayload{
			Title:   titleZH,
			TitleEN: titleEN,
			Body:    bodyZH,
			BodyEN:  bodyEN,
			URL:     "/billing",
			Tag:     fmt.Sprintf("billing-expiry-%s-%dd", planID, daysLeft),
		}); err != nil {
			logger.Warn("expiry webpush notice failed", "user_id", userID, "err", err)
		}

		if authSvc.HasSystemSMTP(notifyCtx) {
			if u, err := authSvc.GetUserByID(notifyCtx, userID); err == nil && u != nil && strings.TrimSpace(u.Email) != "" {
				prefs, _ := pushSvc.GetPushPreferences(notifyCtx, userID)
				billingURL := strings.TrimRight(cfg.AppPublicURL, "/") + "/billing"
				subject := "[Bryfo] " + titleEN
				mailBody := bodyEN + "\n\n" + billingURL + "\n"
				if prefs != nil && prefs.Locale == "zh-CN" {
					subject = "[Bryfo] " + titleZH
					mailBody = bodyZH + "\n\n" + billingURL + "\n"
				}
				if mErr := sendSystemNoticeEmail(notifyCtx, authSvc, u.Email, subject, mailBody); mErr != nil {
					logger.Warn("expiry system email failed", "user_id", userID, "err", mErr)
				}
			}
		}
	}
	billingSvc.SetExpiryNoticeCallback(expiryNoticeFn)
	aiSvc := ai.NewService(pool, settingsStore, sseHub, logger)
	aiSvc.SetRedis(rdb)
	aiSvc.SetKeyRing(keyring)
	aiSvc.SetAllowPrivateEndpoints(cfg.AIAllowPrivateEndpoints)
	aiSvc.SetBillingService(billingSvc)
	aiSvc.SetOpsService(opsSvc)
	aiSvc.SetReindexEnqueuer(queueCli)
	aiSvc.SetClassifyEnqueuer(queueCli)
	aiSvc.SetAIDisabledChecker(func(actx context.Context) bool {
		return readRuntimeKillSwitches(actx, settingsStore).AIDisabled
	})
	aiSvc.SetUserActiveChecker(func(actx context.Context, userID uuid.UUID) bool {
		if userID == uuid.Nil {
			return false
		}
		u, gErr := authSvc.GetUserByID(actx, userID)
		if gErr != nil {
			return false
		}
		return u != nil && u.IsActive
	})
	aiSvc.StartMaintenance(ctx)

	mailSvc := mail.NewService(pool, rdb, keyring, blobs, sseHub, logger)
	mailSvc.SetOAuthConfig(cfg)
	mailSvc.SetSettingsStore(settingsStore)
	mailSvc.SetAllowPrivateServers(cfg.MailAllowPrivateServers)
	mailSvc.SetStorageGovernance(storageInit.OnDemandThresholdBytes, billingSvc.CheckStorageQuota, opsSvc)
	mailSvc.SetAccountQuotaChecker(billingSvc.CheckAccountQuota)
	mailSvc.SetAccountQuotaPolicy(billingSvc.GetAccountQuotaLimit)
	mailSvc.SetOutboundSendGuard(func(gctx context.Context, userID uuid.UUID, recipientCount int) error {
		if readRuntimeKillSwitches(gctx, settingsStore).OutboundSMTPPaused {
			return mail.ErrOutboundSMTPPaused
		}
		if billingSvc != nil && billingSvc.IsEnabled() {
			return billingSvc.CheckSendAllowed(gctx, userID, recipientCount)
		}
		return nil
	})
	mailSvc.SetOnEmailSent(func(sctx context.Context, userID uuid.UUID) {
		if billingSvc != nil {
			_ = billingSvc.RecordEmailSent(sctx, userID)
		}
	})
	mailSvc.SetEmergencyReadOnlyChecker(func(ectx context.Context) bool {
		if sess := auth.SessionFromContext(ectx); sess != nil && sess.Role == "admin" {
			return false
		}
		return readRuntimeKillSwitches(ectx, settingsStore).EmergencyReadOnly
	})
	mailSvc.SetRecipientLimitChecker(func(c context.Context, uid uuid.UUID) int {
		ent, gErr := billingSvc.GetEntitlements(c, uid)
		if gErr == nil && ent != nil && ent.Plan.MaxRecipientsPerEmail > 0 {
			return ent.Plan.MaxRecipientsPerEmail
		}
		return 0
	})
	mailSvc.SetOnFirstAccountConnected(func(c context.Context, uid uuid.UUID) {
		if _, wErr := billingSvc.ClaimWelcomeCredits(c, uid); wErr != nil {
			logger.Warn("claim welcome credits failed", "user_id", uid, "err", wErr)
		}
	})
	mailSvc.SetScheduleEnqueuer(queueCli)
	mailSvc.SetUndoEnqueuer(queueCli)
	mailSvc.SetIMAPWritebackEnqueuer(queueCli)

	mailserverSvc := mailserver.NewService(pool, settingsStore, keyring, cfg, billingSvc, mailSvc, logger)
	opsSvc.SetMailserverQueueStatsFunc(mailserverSvc.CleanupQueueStats)
	mailSvc.SetManagedHooks(
		mailserverSvc.ResolveManagedDial,
		mailserverSvc.CheckManagedSendAllowed,
		mailserverSvc.CheckManagedResumeAllowed,
		mailserverSvc.EnrichAccounts,
	)
	billingSvc.SetPlanChangedCallback(func(pctx context.Context, uid uuid.UUID, newPlan billing.Plan) {
		if mErr := mailserverSvc.SyncUserPlanEntitlements(pctx, uid, newPlan); mErr != nil {
			logger.Warn("sync managed mailbox plan entitlements failed", "user_id", uid, "plan_id", newPlan.ID, "err", mErr)
		}
	})

	idleMgr := mail.NewIDLEManager(mailSvc, queueCli, logger)
	opsSvc.SetIDLEActiveCountFunc(idleMgr.ActiveCount)
	idleMgr.ConfigureCloudTiering(
		rdb,
		cfg.IsCloud(),
		time.Duration(obsInit.IDLEActiveWindowMinutes)*time.Minute,
		time.Duration(obsInit.IDLEOfflinePollIntervalMinutes)*time.Minute,
	)
	mailSvc.SetSyncHooks(
		queueCli,
		func(acc mail.Account) {
			idleMgr.WatchAccount(acc)
			opsSvc.MarkIDLEWatched(acc.ID)
		},
		func(accountID uuid.UUID) {
			idleMgr.StopAccount(accountID)
			opsSvc.MarkIDLEStopped(accountID)
		},
	)

	var reloadMu sync.Mutex
	reloadRuntimeSettings := func(_ string) {
		reloadMu.Lock()
		defer reloadMu.Unlock()
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		if obs, rErr := settingsStore.ResolveObservabilityConfig(rctx, settings.ObservabilitySeed{}); rErr == nil {
			applyLogLevel(logLevelVar, obs.LogLevel)
			opsSvc.SetMetricsToken(obs.MetricsToken)
			idleMgr.ConfigureCloudTiering(
				rdb,
				cfg.IsCloud(),
				time.Duration(obs.IDLEActiveWindowMinutes)*time.Minute,
				time.Duration(obs.IDLEOfflinePollIntervalMinutes)*time.Minute,
			)
			applySentryDSN(obs.SentryDSN)
		}
		if stCfg, rErr := settingsStore.ResolveObjectStorageConfig(rctx, settings.ObjectStorageSeed{}); rErr == nil {
			mailSvc.SetStorageGovernance(stCfg.OnDemandThresholdBytes, billingSvc.CheckStorageQuota, opsSvc)
			opsSvc.SetBlobStorageMode(stCfg.Backend)
			if stCfg.Backend == "s3" {
				nextS3Cfg := storage.S3Config{
					Endpoint:        stCfg.S3Endpoint,
					Bucket:          stCfg.S3Bucket,
					Region:          stCfg.S3Region,
					AccessKeyID:     stCfg.S3AccessKeyID,
					SecretAccessKey: stCfg.S3SecretAccessKey,
					ForcePathStyle:  stCfg.S3ForcePathStyle,
					PresignDownload: stCfg.S3PresignDownload,
				}
				curS3, hasCur := dynStore.ActiveS3Config()
				if !hasCur || curS3.Endpoint != nextS3Cfg.Endpoint || curS3.Bucket != nextS3Cfg.Bucket ||
					curS3.Region != nextS3Cfg.Region || curS3.AccessKeyID != nextS3Cfg.AccessKeyID ||
					curS3.SecretAccessKey != nextS3Cfg.SecretAccessKey || curS3.ForcePathStyle != nextS3Cfg.ForcePathStyle ||
					curS3.PresignDownload != nextS3Cfg.PresignDownload || dynStore.BackendName() != "s3" {
					if s3Store, sErr := storage.NewSafeS3Store(rctx, nextS3Cfg, !cfg.IsCloud()); sErr == nil {
						dynStore.SetS3(s3Store, nextS3Cfg, true)
					} else {
						logger.Warn("hot-reload s3 store failed", "err", sErr)
					}
				}
			} else {
				dynStore.SetLocal(!stCfg.S3SecretSet)
			}
		}
	}
	settingsStore.OnChange(reloadRuntimeSettings)
	settingsStore.SubscribeChanges(ctx, reloadRuntimeSettings)

	// 新邮件入库后统一触发后台任务：BIMI 抓头像、AI 自动分类、AI 单封向量化、未读收件箱 Web Push
	mailSvc.SetIngestHook(func(hctx context.Context, evt mail.IngestEvent) {
		if domain := extras.NormalizeDomain(evt.FromEmail); domain != "" {
			_ = queueCli.EnqueueBIMI(hctx, domain)
		}
		if evt.FolderRole == "inbox" {
			if evt.LiveOTP {
				if err := sseHub.PublishLive(hctx, evt.UserID, "mail.otp", map[string]any{
					"thread_id": evt.ThreadID, "otp_code": evt.OTPCode,
				}); err != nil {
					logger.Warn("publish live mail OTP failed", "thread_id", evt.ThreadID, "message_id", evt.MessageID, "err", err)
				}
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
				if err := queueCli.EnqueueClassify(hctx, classification); err != nil {
					logger.Warn("enqueue mail classification failed", "thread_id", evt.ThreadID, "err", err)
				}
				_ = queueCli.EnqueueAutoPreDraft(hctx, evt.UserID, evt.ThreadID)
			}
			if !evt.IsRead {
				if !evt.SkipAI && pushSvc.ShouldDeferInboxPushForPrimaryOnly(hctx, evt.UserID) {
					// 交由队列 AI 分类为 primary 后精准推送
				} else {
					bodyZH, bodyEN := extras.MailPushPreview(evt.Subject, evt.OTPCode)
					if err := queueCli.EnqueueWebPush(hctx, evt.UserID, extras.PushPayload{
						Title:     evt.FromEmail,
						Body:      bodyZH,
						BodyEN:    bodyEN,
						URL:       "/mail?thread=" + evt.ThreadID.String(),
						Tag:       "mail-" + evt.ThreadID.String(),
						ThreadID:  evt.ThreadID.String(),
						AccountID: evt.AccountID.String(),
					}); err != nil {
						logger.Warn("enqueue mail web push failed", "thread_id", evt.ThreadID, "err", err)
					}
				}
			}
		}
		if !evt.SkipAI {
			_ = queueCli.EnqueueEmbedSingle(hctx, evt.MessageID)
		}
	})

	toolSvc := tools.NewService(pool, mailSvc, extSvc, aiSvc, pushSvc, sseHub)
	isMCPDisabled := func(mctx context.Context) bool {
		return readRuntimeKillSwitches(mctx, settingsStore).MCPDisabled
	}
	mcpserver.SetMCPDisabledChecker(isMCPDisabled)
	toolSvc.SetMCPDisabledChecker(isMCPDisabled)

	// SetUserDisconnectHook 仅用于改密/会话注销/2FA 重置场景，只断开在线 SSE 连接，绝不暂停邮箱或误拒待批 MCP 动作。
	authSvc.SetUserDisconnectHook(func(dctx context.Context, userID uuid.UUID) {
		if dctx == nil {
			dctx = context.Background()
		}
		_ = sseHub.DisconnectUser(dctx, userID)
	})
	// SetUserContainmentHook 专用于账号封禁或注销（5 维安全遏制：断流 + 冻结邮箱/IDLE + 拒绝待批 MCP 动作）。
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

	var shuttingDown atomic.Bool

	var worker *queue.Worker
	var workerMetricsSrv *http.Server
	if cfg.AppMode == "all" || cfg.AppMode == "worker" {
		worker = queue.NewWorkerWithOptions(
			cfg.RedisAddr,
			cfg.RedisPassword,
			cfg.RedisDB,
			mailSvc,
			bimiSvc,
			pushSvc,
			aiSvc,
			logger,
			queue.WorkerOptions{
				Concurrency: cfg.WorkerConcurrency,
			},
		)
		worker.SetOnPlanChanged(func(pctx context.Context, uid uuid.UUID, newPlanID string) {
			var targetPlan billing.Plan
			if plans, lErr := billingSvc.ListPlans(pctx, true); lErr == nil {
				for _, p := range plans {
					if p.ID == newPlanID {
						targetPlan = p
						break
					}
				}
			}
			if targetPlan.ID == "" {
				if ent, eErr := billingSvc.GetEntitlements(pctx, uid); eErr == nil && ent != nil {
					targetPlan = ent.Plan
				}
			}
			if targetPlan.ID != "" {
				if mErr := mailserverSvc.SyncUserPlanEntitlements(pctx, uid, targetPlan); mErr != nil {
					logger.Warn("sync managed mailbox entitlements on maintenance plan change failed", "user_id", uid, "plan_id", newPlanID, "err", mErr)
				}
			}
		})
		if err := worker.EnableMaintenanceGC(pool, blobs, cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB); err != nil {
			logger.Warn("enable maintenance gc scheduler failed", "err", err)
		}
		if err := worker.Start(); err != nil {
			logger.Error("start asynq worker failed", "err", err)
			os.Exit(1)
		}
		if err := mailSvc.ReconcileScheduledWork(ctx); err != nil {
			logger.Warn("reconcile scheduled work failed", "err", err)
		}
		if err := idleMgr.Start(ctx); err != nil {
			logger.Error("start imap idle manager failed", "err", err)
			os.Exit(1)
		}
		mailserverSvc.StartWorker(ctx)
		opsSvc.SetWorkerRunning(true)
		if activeAccs, err := mailSvc.ListAllActiveAccounts(ctx); err == nil {
			ids := make([]uuid.UUID, 0, len(activeAccs))
			for _, acc := range activeAccs {
				ids = append(ids, acc.ID)
			}
			opsSvc.SeedIDLEWatched(ids)
		}
		logger.Info("worker, scheduler reconciler, and imap idle manager started", "concurrency", cfg.WorkerConcurrency)

		if cfg.AppMode == "worker" {
			wmAddr := strings.TrimSpace(cfg.WorkerMetricsAddr)
			if wmAddr == "" {
				wmAddr = strings.TrimSpace(cfg.ListenAddr)
			}
			if wmAddr == "" {
				wmAddr = ":8080"
			}
			wmMux := http.NewServeMux()
			wmMux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			})
			wmMux.HandleFunc("/readyz", ops.ReadinessHandler(pool, rdb, shuttingDown.Load))
			wmMux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
				if !opsSvc.HasMetricsToken() || !opsSvc.ValidateMetricsToken(r.Header.Get("Authorization")) {
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusUnauthorized)
					_ = json.NewEncoder(w).Encode(map[string]string{
						"code":  "UNAUTHORIZED",
						"error": "unauthorized",
					})
					return
				}
				w.Header().Set("Content-Type", ops.PrometheusContentType)
				_, _ = w.Write([]byte(opsSvc.RenderPrometheus(r.Context())))
			})
			workerMetricsSrv = &http.Server{
				Addr:              wmAddr,
				Handler:           wmMux,
				ReadHeaderTimeout: 10 * time.Second,
			}
			go func() {
				logger.Info("worker health and metrics server listening", "addr", wmAddr)
				if err := workerMetricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Warn("worker metrics server stopped", "err", err)
				}
			}()
		}
	}

	var httpSrv *http.Server
	if cfg.AppMode == "all" || cfg.AppMode == "api" {
		router := api.NewRouter(
			authSvc, mailSvc, extSvc, bimiSvc, pushSvc,
			aiSvc, toolSvc, settingsStore, queueCli, sseHub,
			cfg.WebDistDir, logger,
			api.WithOpsService(opsSvc),
			api.WithBillingService(billingSvc),
			api.WithMailServerService(mailserverSvc),
			api.WithDedupStore(dedupStore),
			api.WithBlobStore(blobs),
			api.WithReadinessDependencies(pool, rdb, shuttingDown.Load),
		)
		httpSrv = &http.Server{
			Addr:              cfg.ListenAddr,
			Handler:           router,
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       90 * time.Second,
		}
		go func() {
			logger.Info("bryfo server listening", "addr", cfg.ListenAddr, "web_dist_dir", cfg.WebDistDir)
			if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("http server error", "err", err)
				stop()
			}
		}()
	}

	<-ctx.Done()
	logger.Info("shutting down bryfo")
	shuttingDown.Store(true)
	sseHub.Shutdown()

	var wg sync.WaitGroup
	if httpSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(shutCtx)
		}()
	}
	if workerMetricsSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = workerMetricsSrv.Shutdown(shutCtx)
		}()
	}
	if worker != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			idleMgr.StopAll()
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker.Shutdown()
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if mErr := mailserverSvc.Shutdown(shutCtx); mErr != nil {
				logger.Warn("mailserver worker shutdown timed out", "err", mErr)
			}
		}()
	}
	wg.Wait()
	_ = opsSvc.ReportIDLEActiveCount(context.Background(), 0)
	logger.Info("bryfo stopped cleanly")
}

func runMigrateCLI(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "list pending migrations and verify checksums without applying")
	statusOnly := fs.Bool("status", false, "print migration status for all embedded migrations")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("migrate: load config failed", "err", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	database, err := dbx.Open(ctx, cfg.DatabaseURL, dbx.OpenOptions{MaxConns: cfg.DBMaxConns})
	if err != nil {
		slog.Error("migrate: connect database failed", "err", err)
		return 1
	}
	defer func() { _ = database.Close() }()

	if *statusOnly {
		items, err := db.GetMigrationStatusDB(ctx, database)
		if err != nil {
			slog.Error("migrate: status failed", "err", err)
			return 1
		}
		out, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	if *dryRun {
		pending, err := db.MigrateDryRunDB(ctx, database)
		if err != nil {
			slog.Error("migrate: dry-run failed", "err", err)
			return 1
		}
		out, _ := json.MarshalIndent(pending, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	if err := db.MigrateDB(ctx, database, slog.Default()); err != nil {
		slog.Error("migrate: apply failed", "err", err)
		return 1
	}
	fmt.Println(`{"status":"ok","applied":true}`)
	return 0
}

func runRotateKeysCLI(args []string) int {
	fs := flag.NewFlagSet("rotate-keys", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "scan and report rows needing re-encryption without modifying the database")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("rotate-keys: load config failed", "err", err)
		return 1
	}
	keyring, err := crypto.NewKeyRing(cfg.CredentialsEncryptionKeys)
	if err != nil {
		slog.Error("rotate-keys: init keyring failed", "err", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	database, err := dbx.Open(ctx, cfg.DatabaseURL, dbx.OpenOptions{MaxConns: cfg.DBMaxConns})
	if err != nil {
		slog.Error("rotate-keys: connect database failed", "err", err)
		return 1
	}
	defer func() { _ = database.Close() }()

	report, err := crypto.RotateDatabaseKeysDB(ctx, database, keyring, *dryRun)
	if err != nil {
		slog.Error("rotate-keys: failed", "err", err)
		return 1
	}

	var redisPrivacyStats *crypto.TableRotationStats
	var redisPendingTOTPStats *crypto.TableRotationStats
	if strings.TrimSpace(cfg.RedisAddr) != "" {
		rdb := redis.NewClient(&redis.Options{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
		defer func() { _ = rdb.Close() }()
		if err := rdb.Ping(ctx).Err(); err != nil {
			slog.Error("rotate-keys: connect redis/valkey failed", "addr", cfg.RedisAddr, "err", err)
			return 1
		}
		stats, rErr := crypto.RotateRedisPrivacySessionsWithOptions(ctx, rdb, keyring, *dryRun)
		if rErr != nil {
			slog.Error("rotate-keys: rotate redis privacy sessions failed", "err", rErr)
			return 1
		}
		redisPrivacyStats = stats
		totpStats, tErr := crypto.RotateRedisPendingTOTPWithOptions(ctx, rdb, keyring, *dryRun)
		if tErr != nil {
			slog.Error("rotate-keys: rotate redis pending totp failed", "err", tErr)
			return 1
		}
		redisPendingTOTPStats = totpStats
	}

	outPayload := struct {
		*crypto.RotationReport
		RedisPrivacySessions *crypto.TableRotationStats `json:"redis_privacy_sessions,omitempty"`
		RedisPendingTOTP     *crypto.TableRotationStats `json:"redis_pending_totp,omitempty"`
	}{
		RotationReport:       report,
		RedisPrivacySessions: redisPrivacyStats,
		RedisPendingTOTP:     redisPendingTOTPStats,
	}
	out, _ := json.MarshalIndent(outPayload, "", "  ")
	fmt.Println(string(out))
	return 0
}

type runtimeKillSwitches struct {
	EmergencyReadOnly  bool `json:"emergency_read_only"`
	OutboundSMTPPaused bool `json:"outbound_smtp_paused"`
	MCPDisabled        bool `json:"mcp_disabled"`
	AIDisabled         bool `json:"ai_disabled"`
}

func readRuntimeKillSwitches(ctx context.Context, st *settings.Store) runtimeKillSwitches {
	var ks runtimeKillSwitches
	if st == nil {
		return ks
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, ok, err := st.Get(ctx, settings.SitePolicyConfigKey)
	if err != nil {
		// Fail closed when database read fails and no last-known-good snapshot exists in cache.
		return runtimeKillSwitches{
			EmergencyReadOnly:  true,
			OutboundSMTPPaused: true,
			MCPDisabled:        true,
			AIDisabled:         true,
		}
	}
	if ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &ks)
	}
	return ks
}

func sendSystemNoticeEmail(ctx context.Context, authSvc *auth.Service, toEmail, subject, bodyText string) error {
	if authSvc == nil {
		return fmt.Errorf("auth service unavailable")
	}
	escaped := strings.ReplaceAll(html.EscapeString(bodyText), "\n", "<br/>")
	htmlBody := `<div style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;font-size:14px;line-height:1.6;color:#18181b;">` + escaped + `</div>`
	return authSvc.SendSystemHTMLMail(ctx, toEmail, subject, bodyText, htmlBody)
}
