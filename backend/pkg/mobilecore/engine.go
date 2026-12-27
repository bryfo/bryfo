// Package mobilecore provides a gomobile-compatible, zero-CGO embedded Bryfo engine
// for future iOS (.xcframework) and Android (.aar) native apps.
//
// All exported types and method signatures strictly adhere to gomobile bind constraints
// (only basic scalars, string, []byte, error, and exported structs with basic fields).
package mobilecore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
}

// Engine manages an embedded single-process SQLite Bryfo server bound strictly to 127.0.0.1.
type Engine struct {
	mu           sync.Mutex
	running      atomic.Bool
	shuttingDown atomic.Bool

	port      int
	baseURL   string
	bootToken string
	userID    uuid.UUID

	ctx      context.Context
	cancel   context.CancelFunc
	kvStopCh chan struct{}

	database     dbx.DB
	sseHub       *sse.Hub
	mailSvc      *mail.Service
	idleMgr      *mail.IDLEManager
	sqliteWorker *queue.SQLiteWorker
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
		CookieSecure:              false,
		StorageBackend:            "local",
		MailAllowPrivateServers:   true,
		AIAllowPrivateEndpoints:   true,
		WorkerConcurrency:         concurrency,
	}
	privacy.SetAllowPrivateNER(true)

	ctx, cancel := context.WithCancel(context.Background())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	aiSvc.SetAllowPrivateEndpoints(true)
	aiSvc.StartMaintenance(ctx)

	mailSvc := mail.NewServiceWithDB(database, nil, kr, blobs, sseHub, logger)
	mailSvc.SetLocalKV(localKV)
	mailSvc.SetOAuthConfig(appCfg)
	mailSvc.SetSettingsStore(settingsStore)
	mailSvc.SetAllowPrivateServers(true)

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

	toolSvc := tools.NewServiceWithDB(database, mailSvc, extSvc, aiSvc, pushSvc, sseHub)
	mcpserver.SetMCPDisabledChecker(func(context.Context) bool { return false })

	if err := sqliteWorker.Start(); err != nil {
		sseHub.Shutdown()
		close(kvStopCh)
		cancel()
		_ = database.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("mobilecore.StartWithConfig: start worker: %w", err)
	}
	if idleMgr != nil {
		if err := idleMgr.Start(ctx); err != nil {
			sqliteWorker.Shutdown()
			sseHub.Shutdown()
			close(kvStopCh)
			cancel()
			_ = database.Close()
			_ = listener.Close()
			return nil, fmt.Errorf("mobilecore.StartWithConfig: start idle manager: %w", err)
		}
	}

	eng := &Engine{
		port:         port,
		baseURL:      baseURL,
		bootToken:    bootToken,
		userID:       localUser.ID,
		ctx:          ctx,
		cancel:       cancel,
		kvStopCh:     kvStopCh,
		database:     database,
		sseHub:       sseHub,
		mailSvc:      mailSvc,
		idleMgr:      idleMgr,
		sqliteWorker: sqliteWorker,
		listener:     listener,
	}

	router := api.NewRouter(
		authSvc, mailSvc, extSvc, bimiSvc, pushSvc,
		aiSvc, toolSvc, settingsStore, sqliteWorker, sseHub,
		appCfg.WebDistDir, logger,
		api.WithDedupStore(dedupStore),
		api.WithBlobStore(blobs),
		api.WithDBReadiness(database, eng.shuttingDown.Load),
	)
	eng.httpSrv = &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	eng.running.Store(true)
	go func() {
		if err := eng.httpSrv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			eng.running.Store(false)
		}
	}()

	return eng, nil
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

// BaseURL returns the loopback HTTP base URL (e.g. "http://127.0.0.1:18470").
func (e *Engine) BaseURL() string {
	if e == nil {
		return ""
	}
	return e.baseURL
}

// Port returns the bound TCP loopback port.
func (e *Engine) Port() int {
	if e == nil {
		return 0
	}
	return e.port
}

// BootToken returns the random loopback-only token for /api/v1/auth/local/bootstrap.
func (e *Engine) BootToken() string {
	if e == nil {
		return ""
	}
	return e.bootToken
}

// IsRunning reports whether the embedded engine is currently serving requests.
func (e *Engine) IsRunning() bool {
	return e != nil && e.running.Load()
}

// HealthJSON returns a JSON snapshot of engine state for native mobile shells.
func (e *Engine) HealthJSON() string {
	if e == nil {
		return `{"running":false}`
	}
	raw, _ := json.Marshal(map[string]any{
		"running":  e.running.Load(),
		"db":       "sqlite",
		"port":     e.port,
		"base_url": e.baseURL,
	})
	return string(raw)
}

// GetUnreadSummaryJSON returns the local user's unread counts as JSON without launching a WebView.
func (e *Engine) GetUnreadSummaryJSON() (string, error) {
	if e == nil || !e.running.Load() || e.mailSvc == nil {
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
// Designed for iOS BGAppRefreshTask / Android WorkManager background fetch hooks.
func (e *Engine) SyncNow() (int, error) {
	if e == nil || !e.running.Load() || e.mailSvc == nil {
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
		if sErr != nil && firstErr == nil {
			firstErr = sErr
			continue
		}
		total += n
	}
	return total, firstErr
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
func (e *Engine) Stop() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running.Swap(false) {
		return nil
	}
	e.shuttingDown.Store(true)
	if e.sseHub != nil {
		e.sseHub.Shutdown()
	}
	if e.cancel != nil {
		e.cancel()
	}

	var wg sync.WaitGroup
	if e.httpSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = e.httpSrv.Shutdown(shutCtx)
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
