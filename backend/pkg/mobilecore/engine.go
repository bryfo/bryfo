// Package mobilecore provides a gomobile-compatible, zero-CGO embedded Bryfo engine
// for future iOS (.xcframework) and Android (.aar) native apps.
//
// All exported types and method signatures strictly adhere to gomobile bind constraints
// (only basic scalars, string, []byte, error, exported structs with basic fields, and
// exported interfaces with basic parameter/return types).
package mobilecore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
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
	"bryfo/internal/privacy"
	"bryfo/internal/queue"
	"bryfo/internal/settings"
	"bryfo/internal/sse"
	"bryfo/internal/storage"
	"bryfo/internal/tools"

	"github.com/google/uuid"
)

// Config holds startup options for the embedded mobile Bryfo engine.
// All fields are basic types compatible with gomobile bind and JSON serialization.
type Config struct {
	DataDir           string `json:"data_dir"`
	WebDistDir        string `json:"web_dist_dir"`
	EncryptionKey     string `json:"encryption_key"`
	PreferredPort     int    `json:"preferred_port"`
	WorkerConcurrency int    `json:"worker_concurrency"`
	EnableIDLE        bool   `json:"enable_idle"`
	LogLevel          string `json:"log_level"`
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

// Engine manages an embedded single-process SQLite Bryfo server bound strictly to 127.0.0.1.
type Engine struct {
	mu           sync.Mutex
	metaMu       sync.RWMutex
	running      atomic.Bool
	paused       atomic.Bool
	shuttingDown atomic.Bool

	port       int
	baseURL    string
	bootToken  string
	enableIDLE bool
	userID     uuid.UUID

	ctx        context.Context
	cancel     context.CancelFunc
	idleCancel context.CancelFunc
	kvStopCh   chan struct{}

	logger       *slog.Logger
	events       *eventBridge
	database     dbx.DB
	sseHub       *sse.Hub
	mailSvc      *mail.Service
	idleMgr      *mail.IDLEManager
	sqliteWorker *queue.SQLiteWorker
	handler      http.Handler
	httpSrv      *http.Server
	listener     net.Listener
}

// Start parses a JSON-encoded Config and boots an embedded Bryfo SQLite engine.
func Start(configJSON string) (*Engine, error) {
	var cfg Config
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, fmt.Errorf("mobilecore.Start: parse config json: %w", err)
	}
	return StartWithConfig(&cfg)
}

// StartWithConfig boots an embedded Bryfo SQLite engine using the provided Config struct.
func StartWithConfig(mcfg *Config) (*Engine, error) {
	config.ApplyRuntimeMemoryTuning(48<<20, 40)
	if mcfg == nil {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: config is nil")
	}
	dataDir := strings.TrimSpace(mcfg.DataDir)
	if dataDir == "" {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: data_dir is required")
	}
	encKey := strings.TrimSpace(mcfg.EncryptionKey)
	if encKey == "" {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: encryption_key is required")
	}
	kr, err := crypto.NewKeyRing(encKey)
	if err != nil {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: invalid encryption_key: %w", err)
	}
	sessionSubKey, err := kr.DeriveSubKey("bryfo/session-secret/v1", 32)
	if err != nil {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: derive session secret: %w", err)
	}
	sessionSecret := hex.EncodeToString(sessionSubKey)

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: mkdir data_dir: %w", err)
	}
	blobDir := filepath.Join(dataDir, "blobs")
	if err := os.MkdirAll(blobDir, 0o700); err != nil {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: mkdir blob_dir: %w", err)
	}

	listener, port, err := listenLoopback(mcfg.PreferredPort)
	if err != nil {
		return nil, fmt.Errorf("mobilecore.StartWithConfig: listen loopback: %w", err)
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	var rawBoot [32]byte
	if _, err := rand.Read(rawBoot[:]); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: generate boot token: %w", err)
	}
	bootToken := hex.EncodeToString(rawBoot[:])

	concurrency := mcfg.WorkerConcurrency
	if concurrency <= 0 {
		concurrency = 2
	}

	dbPath := filepath.Join(dataDir, "bryfo.db")
	dbURL := "sqlite://" + filepath.ToSlash(dbPath)
	appCfg := &config.Config{
		AppMode:                   "all",
		DeploymentMode:            "local",
		BillingEnabled:            false,
		LocalBootToken:            bootToken,
		ListenAddr:                fmt.Sprintf("127.0.0.1:%d", port),
		WebDistDir:                strings.TrimSpace(mcfg.WebDistDir),
		AppPublicURL:              baseURL,
		DatabaseURL:               dbURL,
		DBMaxConns:                4,
		AutoMigrate:               true,
		BlobDir:                   blobDir,
		CredentialsEncryptionKeys: encKey,
		SessionSecret:             sessionSecret,
		CookieSecure:              false,
		StorageBackend:            "local",
		MailAllowPrivateServers:   true,
		AIAllowPrivateEndpoints:   true,
		WorkerConcurrency:         concurrency,
	}
	privacy.SetAllowPrivateNER(true)

	ctx, cancel := context.WithCancel(context.Background())
	events := newEventBridge()
	logger := slog.New(newBridgeLogHandler(events, parseLogLevel(mcfg.LogLevel)))

	database, err := dbx.Open(ctx, dbURL, dbx.OpenOptions{MaxConns: 4})
	if err != nil {
		cancel()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: open sqlite: %w", err)
	}

	if err := db.MigrateDB(ctx, database, logger); err != nil {
		cancel()
		_ = database.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: migrate sqlite: %w", err)
	}

	kvStopCh := make(chan struct{})
	localKV := localbus.NewKV()
	localKV.StartSweeper(kvStopCh)

	settingsStore := settings.NewStoreWithDB(database, kr, appCfg)
	localStore, err := storage.NewLocalStore(blobDir)
	if err != nil {
		close(kvStopCh)
		cancel()
		_ = database.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: init blob store: %w", err)
	}
	if err := localStore.ProbeWritable(); err != nil {
		close(kvStopCh)
		cancel()
		_ = database.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: blob dir not writable: %w", err)
	}
	dedupStore := storage.NewDedupStoreWithDB(localStore, database, nil)
	var blobs storage.Store = dedupStore

	sseHub := sse.NewHub(nil, logger)
	authSvc := auth.NewServiceWithDB(database, nil, kr, appCfg, logger)
	authSvc.SetSettingsStore(settingsStore)
	authSvc.SetSSEHub(sseHub)

	localUser, err := authSvc.EnsureLocalUser(ctx)
	if err != nil {
		sseHub.Shutdown()
		close(kvStopCh)
		cancel()
		_ = database.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: ensure local user: %w", err)
	}

	extSvc := extras.NewServiceWithDB(database)
	pushSvc := extras.NewPushServiceWithDB(database, settingsStore, logger)
	aiSvc := ai.NewServiceWithDB(database, settingsStore, sseHub, logger)
	aiSvc.SetLocalKV(localKV)
	aiSvc.SetKeyRing(kr)
	aiSvc.SetLocalMode(true)
	aiSvc.SetAllowPrivateEndpoints(true)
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

	mailSvc := mail.NewServiceWithDB(database, nil, kr, blobs, sseHub, logger)
	mailSvc.SetLocalKV(localKV)
	mailSvc.SetOAuthConfig(appCfg)
	mailSvc.SetSettingsStore(settingsStore)
	mailSvc.SetAllowPrivateServers(true)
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
			Concurrency: concurrency,
		},
	)
	bimiSvc := extras.NewBIMIServiceWithDB(database, nil, blobs, sqliteWorker)
	sqliteWorker.SetBIMIService(bimiSvc)

	aiSvc.SetReindexEnqueuer(sqliteWorker)
	aiSvc.SetClassifyEnqueuer(sqliteWorker)
	mailSvc.SetScheduleEnqueuer(sqliteWorker)
	mailSvc.SetUndoEnqueuer(sqliteWorker)
	mailSvc.SetIMAPWritebackEnqueuer(sqliteWorker)

	var idleMgr *mail.IDLEManager
	if mcfg.EnableIDLE {
		idleMgr = mail.NewIDLEManager(mailSvc, sqliteWorker, logger)
		mailSvc.SetSyncHooks(
			sqliteWorker,
			func(acc mail.Account) { idleMgr.WatchAccount(acc) },
			func(accountID uuid.UUID) { idleMgr.StopAccount(accountID) },
		)
	} else {
		mailSvc.SetSyncHooks(sqliteWorker, nil, nil)
	}

	eng := &Engine{
		port:         port,
		baseURL:      baseURL,
		bootToken:    bootToken,
		enableIDLE:   mcfg.EnableIDLE,
		userID:       localUser.ID,
		ctx:          ctx,
		cancel:       cancel,
		kvStopCh:     kvStopCh,
		logger:       logger,
		events:       events,
		database:     database,
		sseHub:       sseHub,
		mailSvc:      mailSvc,
		idleMgr:      idleMgr,
		sqliteWorker: sqliteWorker,
		listener:     listener,
	}

	mailSvc.SetIngestHook(eng.buildIngestHook(sqliteWorker))

	toolSvc := tools.NewServiceWithDB(database, mailSvc, extSvc, aiSvc, pushSvc, sseHub)
	isMCPDisabled := func(mctx context.Context) bool {
		return readRuntimeKillSwitches(mctx, settingsStore).MCPDisabled
	}
	mcpserver.SetMCPDisabledChecker(isMCPDisabled)
	toolSvc.SetMCPDisabledChecker(isMCPDisabled)

	if err := sqliteWorker.Start(); err != nil {
		sseHub.Shutdown()
		close(kvStopCh)
		cancel()
		_ = database.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: start worker: %w", err)
	}
	if err := mailSvc.ReconcileScheduledWork(ctx); err != nil {
		logger.Warn("mobilecore: reconcile scheduled work failed", "err", err)
		events.emitEvent("engine.error", map[string]any{
			"scope": "reconcile_scheduled_work",
			"error": err.Error(),
		})
	}
	if idleMgr != nil {
		idleCtx, idleCancel := context.WithCancel(ctx)
		if err := idleMgr.Start(idleCtx); err != nil {
			idleCancel()
			sqliteWorker.Shutdown()
			sseHub.Shutdown()
			close(kvStopCh)
			cancel()
			_ = database.Close()
			_ = listener.Close()
			return nil, fmt.Errorf("mobilecore.StartWithConfig: start idle manager: %w", err)
		}
		eng.idleCancel = idleCancel
	}

	router := api.NewRouter(
		authSvc, mailSvc, extSvc, bimiSvc, pushSvc,
		aiSvc, toolSvc, settingsStore, sqliteWorker, sseHub,
		appCfg.WebDistDir, logger,
		api.WithDedupStore(dedupStore),
		api.WithBlobStore(blobs),
		api.WithDBReadiness(database, eng.shuttingDown.Load),
	)
	eng.handler = router
	eng.httpSrv = eng.newHTTPServer()

	eng.running.Store(true)
	eng.serveHTTP(eng.httpSrv, listener)

	return eng, nil
}

func (e *Engine) buildIngestHook(sqliteWorker *queue.SQLiteWorker) func(ctx context.Context, evt mail.IngestEvent) {
	return func(hctx context.Context, evt mail.IngestEvent) {
		if sqliteWorker != nil {
			if domain := extras.NormalizeDomain(evt.FromEmail); domain != "" {
				_ = sqliteWorker.EnqueueBIMI(hctx, domain)
			}
		}
		if evt.FolderRole == "inbox" {
			if evt.LiveOTP {
				if e.sseHub != nil {
					_ = e.sseHub.PublishLive(hctx, evt.UserID, "mail.otp", map[string]any{
						"thread_id": evt.ThreadID,
						"otp_code":  evt.OTPCode,
					})
				}
				e.events.emitEvent("mail.otp", map[string]any{
					"account_id": evt.AccountID.String(),
					"thread_id":  evt.ThreadID.String(),
					"message_id": evt.MessageID.String(),
					"from_email": evt.FromEmail,
					"subject":    evt.Subject,
					"otp_code":   evt.OTPCode,
				})
			}
			if evt.IsNew && !evt.IsRead {
				e.events.emitEvent("mail.new", map[string]any{
					"account_id": evt.AccountID.String(),
					"thread_id":  evt.ThreadID.String(),
					"message_id": evt.MessageID.String(),
					"from_email": evt.FromEmail,
					"subject":    evt.Subject,
					"snippet":    evt.Snippet,
				})
			}
			if sqliteWorker != nil && !evt.SkipAI {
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
		if sqliteWorker != nil && !evt.SkipAI {
			_ = sqliteWorker.EnqueueEmbedSingle(hctx, evt.MessageID)
		}
	}
}

func (e *Engine) newHTTPServer() *http.Server {
	return &http.Server{
		Handler:           e.handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func (e *Engine) serveHTTP(srv *http.Server, ln net.Listener) {
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if !e.shuttingDown.Load() && !e.paused.Load() {
				e.running.Store(false)
				e.logger.Error("mobilecore: http server error", "err", err)
				e.events.emitEvent("engine.error", map[string]any{
					"scope": "http_server",
					"error": err.Error(),
				})
			}
		}
	}()
}

func listenLoopback(preferredPort int) (net.Listener, int, error) {
	if preferredPort >= 1024 && preferredPort <= 65535 {
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferredPort)); err == nil {
			return ln, ln.Addr().(*net.TCPAddr).Port, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

// SetEventListener attaches (or clears, when nil) the native event and log bridge listener.
// Safe to call concurrently at any point in the engine lifecycle.
func (e *Engine) SetEventListener(listener EventListener) {
	if e == nil {
		return
	}
	e.events.setListener(listener)
}

// BaseURL returns the loopback HTTP base URL (e.g. "http://127.0.0.1:18470").
func (e *Engine) BaseURL() string {
	if e == nil {
		return ""
	}
	e.metaMu.RLock()
	url := e.baseURL
	e.metaMu.RUnlock()
	return url
}

// Port returns the bound TCP loopback port.
func (e *Engine) Port() int {
	if e == nil {
		return 0
	}
	e.metaMu.RLock()
	port := e.port
	e.metaMu.RUnlock()
	return port
}

// BootToken returns the random loopback-only token for /api/v1/auth/local/bootstrap.
func (e *Engine) BootToken() string {
	if e == nil {
		return ""
	}
	return e.bootToken
}

// IsRunning reports whether the embedded HTTP server is currently serving requests.
func (e *Engine) IsRunning() bool {
	return e != nil && e.running.Load()
}

// IsPaused reports whether the engine is currently suspended in background mode.
func (e *Engine) IsPaused() bool {
	return e != nil && e.paused.Load()
}

// HealthJSON returns a JSON snapshot of engine state for native mobile shells.
func (e *Engine) HealthJSON() string {
	if e == nil {
		return `{"running":false,"paused":false}`
	}
	e.metaMu.RLock()
	port := e.port
	baseURL := e.baseURL
	e.metaMu.RUnlock()
	raw, _ := json.Marshal(map[string]any{
		"running":  e.running.Load(),
		"paused":   e.paused.Load(),
		"db":       "sqlite",
		"port":     port,
		"base_url": baseURL,
	})
	return string(raw)
}

// GetUnreadSummaryJSON returns the local user's unread counts as JSON without launching a WebView.
// Works while running or paused.
func (e *Engine) GetUnreadSummaryJSON() (string, error) {
	if e == nil || e.shuttingDown.Load() || e.mailSvc == nil {
		return "", fmt.Errorf("mobilecore: engine is not running")
	}
	ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	defer cancel()
	summary, err := e.mailSvc.GetUnreadSummary(ctx, e.userID, "")
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// SyncNow triggers an immediate bounded incremental sync across all active local accounts.
// Designed for iOS BGAppRefreshTask / Android WorkManager background fetch hooks; works even
// while the engine is Pause()'d without opening a loopback HTTP socket.
func (e *Engine) SyncNow() (int, error) {
	if e == nil || e.shuttingDown.Load() || e.mailSvc == nil {
		return 0, fmt.Errorf("mobilecore: engine is not running")
	}
	ctx, cancel := context.WithTimeout(e.ctx, 45*time.Second)
	defer cancel()
	accounts, err := e.mailSvc.ListAccounts(ctx, e.userID)
	if err != nil {
		return 0, err
	}
	total := 0
	var firstErr error
	for _, acc := range accounts {
		if acc.SyncStatus == "paused" {
			continue
		}
		n, sErr := e.mailSvc.SyncAccount(ctx, e.userID, acc.ID)
		if sErr != nil {
			e.logger.Warn("mobilecore: background sync account failed", "account_id", acc.ID.String(), "err", sErr)
			e.events.emitEvent("engine.error", map[string]any{
				"scope":      "sync_now",
				"account_id": acc.ID.String(),
				"error":      sErr.Error(),
			})
			if firstErr == nil {
				firstErr = sErr
			}
			continue
		}
		total += n
	}
	return total, firstErr
}

// Pause suspends IMAP IDLE and the loopback HTTP listener while keeping SQLite and configuration
// warm for background tasks such as SyncNow(). Checkpoints WAL cleanly before returning.
func (e *Engine) Pause() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	if e.shuttingDown.Load() {
		e.mu.Unlock()
		return fmt.Errorf("mobilecore: engine is stopped")
	}
	if e.paused.Load() {
		e.mu.Unlock()
		return nil
	}
	e.paused.Store(true)
	e.running.Store(false)

	srv := e.httpSrv
	e.httpSrv = nil
	e.listener = nil
	idleCancel := e.idleCancel
	e.idleCancel = nil
	idleMgr := e.idleMgr
	e.mu.Unlock()

	var wg sync.WaitGroup
	if srv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
		}()
	}
	if idleCancel != nil {
		idleCancel()
	}
	if idleMgr != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			idleMgr.StopAll()
		}()
	}
	wg.Wait()

	cpErr := e.CheckpointWAL()
	e.TrimMemory()
	port := e.Port()
	e.logger.Info("mobilecore: engine paused", "port", port)
	e.events.emitEvent("engine.paused", map[string]any{
		"port": port,
	})
	return cpErr
}

// Resume re-binds the loopback HTTP listener (preferring the previous port, falling back to an
// ephemeral port), restarts IMAP IDLE if enabled, reconciles scheduled work, and resumes serving.
func (e *Engine) Resume() error {
	if e == nil {
		return fmt.Errorf("mobilecore: engine is nil")
	}
	e.mu.Lock()
	if e.shuttingDown.Load() {
		e.mu.Unlock()
		return fmt.Errorf("mobilecore: engine is stopped")
	}
	if !e.paused.Load() && e.running.Load() {
		e.mu.Unlock()
		return nil
	}

	e.metaMu.RLock()
	prevPort := e.port
	e.metaMu.RUnlock()

	ln, port, err := listenLoopback(prevPort)
	if err != nil {
		e.mu.Unlock()
		e.events.emitEvent("engine.error", map[string]any{
			"scope": "resume_listen",
			"error": err.Error(),
		})
		return fmt.Errorf("mobilecore.Resume: listen loopback: %w", err)
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	e.metaMu.Lock()
	e.port = port
	e.baseURL = baseURL
	e.metaMu.Unlock()

	srv := e.newHTTPServer()
	e.listener = ln
	e.httpSrv = srv
	e.paused.Store(false)
	e.running.Store(true)
	e.serveHTTP(srv, ln)

	var idleErr error
	if e.enableIDLE && e.idleMgr != nil {
		idleCtx, idleCancel := context.WithCancel(e.ctx)
		if sErr := e.idleMgr.Start(idleCtx); sErr != nil {
			idleCancel()
			idleErr = sErr
		} else {
			e.idleCancel = idleCancel
		}
	}
	e.mu.Unlock()

	if idleErr != nil {
		e.logger.Warn("mobilecore: restart idle manager failed", "err", idleErr)
		e.events.emitEvent("engine.error", map[string]any{
			"scope": "resume_idle",
			"error": idleErr.Error(),
		})
	}
	if e.mailSvc != nil {
		if rErr := e.mailSvc.ReconcileScheduledWork(e.ctx); rErr != nil {
			e.logger.Warn("mobilecore: reconcile scheduled work on resume failed", "err", rErr)
			e.events.emitEvent("engine.error", map[string]any{
				"scope": "reconcile_scheduled_work",
				"error": rErr.Error(),
			})
		}
	}

	e.logger.Info("mobilecore: engine resumed", "port", port, "base_url", baseURL)
	e.events.emitEvent("engine.resumed", map[string]any{
		"port":     port,
		"base_url": baseURL,
	})
	return nil
}

// TrimMemory shrinks SQLite page caches, forces a GC cycle, and returns unused
// Go heap pages to the operating system. Safe to call while running, paused, or nil.
func (e *Engine) TrimMemory() {
	if e == nil || e.shuttingDown.Load() {
		return
	}
	if e.database != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = dbx.ShrinkSQLiteMemory(ctx, e.database)
		cancel()
	}
	runtime.GC()
	debug.FreeOSMemory()
}

// CheckpointWAL flushes and truncates the SQLite WAL file cleanly.
// Call this from mobile lifecycle hooks (iOS applicationDidEnterBackground / Android onStop).
func (e *Engine) CheckpointWAL() error {
	if e == nil || e.database == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := e.database.Exec(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// Stop gracefully shuts down HTTP, SSE, optional IMAP IDLE, SQLiteWorker, checkpoints WAL, and closes SQLite.
// Safe to call whether running or paused, and idempotent across repeated calls.
func (e *Engine) Stop() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shuttingDown.Swap(true) {
		return nil
	}
	e.running.Store(false)
	e.paused.Store(false)

	if e.sseHub != nil {
		e.sseHub.Shutdown()
	}
	if e.idleCancel != nil {
		e.idleCancel()
		e.idleCancel = nil
	}
	if e.cancel != nil {
		e.cancel()
	}

	var wg sync.WaitGroup
	if e.httpSrv != nil {
		srv := e.httpSrv
		e.httpSrv = nil
		wg.Add(1)
		go func() {
			defer wg.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
		}()
	}
	if e.idleMgr != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.idleMgr.StopAll()
		}()
	}
	if e.sqliteWorker != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.sqliteWorker.Shutdown()
		}()
	}
	wg.Wait()

	if e.kvStopCh != nil {
		close(e.kvStopCh)
		e.kvStopCh = nil
	}
	_ = e.CheckpointWAL()
	if e.database != nil {
		return e.database.Close()
	}
	return nil
}
