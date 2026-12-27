package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/auth"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/extras"
	"bryfo/internal/localbus"
	"bryfo/internal/mail"
	"bryfo/internal/queue"
	"bryfo/internal/settings"
	"bryfo/internal/sse"
	"bryfo/internal/storage"
	"bryfo/internal/tools"
)

func TestLocalModeFullHTTPStackSQLiteZeroRedis(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}

	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	encKey := "v1:" + base64.StdEncoding.EncodeToString(rawKey)
	kr, err := crypto.NewKeyRing(encKey)
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	const bootToken = "test-local-boot-token-0123456789abcdef"
	cfg := &config.Config{
		AppMode:                   "all",
		DeploymentMode:            "local",
		LocalBootToken:            bootToken,
		DatabaseURL:               "sqlite://:memory:",
		CredentialsEncryptionKeys: encKey,
		CookieSecure:              false,
		MailAllowPrivateServers:   true,
		AIAllowPrivateEndpoints:   true,
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	localKV := localbus.NewKV()
	settingsSt := settings.NewStoreWithDB(database, kr, cfg)
	localStore, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	dedupStore := storage.NewDedupStoreWithDB(localStore, database, nil)
	sseHub := sse.NewHub(nil, logger)
	defer sseHub.Shutdown()

	authSvc := auth.NewServiceWithDB(database, nil, kr, cfg, logger)
	authSvc.SetSettingsStore(settingsSt)
	authSvc.SetSSEHub(sseHub)
	if _, err := authSvc.EnsureLocalUser(ctx); err != nil {
		t.Fatalf("EnsureLocalUser: %v", err)
	}

	extSvc := extras.NewServiceWithDB(database)
	pushSvc := extras.NewPushServiceWithDB(database, settingsSt, logger)
	aiSvc := ai.NewServiceWithDB(database, settingsSt, sseHub, logger)
	aiSvc.SetLocalKV(localKV)
	aiSvc.SetKeyRing(kr)

	mailSvc := mail.NewServiceWithDB(database, nil, kr, dedupStore, sseHub, logger)
	mailSvc.SetLocalKV(localKV)
	mailSvc.SetOAuthConfig(cfg)
	mailSvc.SetSettingsStore(settingsSt)

	sqliteWorker := queue.NewSQLiteWorker(database, mailSvc, nil, pushSvc, aiSvc, dedupStore, logger, queue.SQLiteWorkerOptions{
		Concurrency:  2,
		PollInterval: 30 * time.Millisecond,
	})
	bimiSvc := extras.NewBIMIServiceWithDB(database, nil, dedupStore, sqliteWorker)
	sqliteWorker.SetBIMIService(bimiSvc)

	var gcRan atomic.Int32
	sqliteWorker.RegisterHandler(queue.TaskMaintenanceGC, func(tctx context.Context, _ []byte) error {
		if _, err := queue.RunMaintenanceGCWithDB(tctx, database, dedupStore, logger, nil); err != nil {
			return err
		}
		gcRan.Add(1)
		return nil
	})
	if err := sqliteWorker.Start(); err != nil {
		t.Fatalf("sqliteWorker.Start: %v", err)
	}
	defer sqliteWorker.Shutdown()

	toolSvc := tools.NewServiceWithDB(database, mailSvc, extSvc, aiSvc, pushSvc, sseHub)

	var shuttingDown atomic.Bool
	router := NewRouter(
		authSvc, mailSvc, extSvc, bimiSvc, pushSvc,
		aiSvc, toolSvc, settingsSt, sqliteWorker, sseHub,
		"", logger,
		WithDedupStore(dedupStore),
		WithBlobStore(dedupStore),
		WithDBReadiness(database, shuttingDown.Load),
	)

	// Guard: non-loopback peer must be rejected on /auth/local/bootstrap
	nonLoopReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/local/bootstrap", nil)
	nonLoopReq.RemoteAddr = "203.0.113.10:55555"
	nonLoopReq.Header.Set("X-Bryfo-Local-Boot", bootToken)
	nonLoopRec := httptest.NewRecorder()
	router.ServeHTTP(nonLoopRec, nonLoopReq)
	if nonLoopRec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback bootstrap status = %d, want 403", nonLoopRec.Code)
	}

	ts := httptest.NewServer(router)
	defer ts.Close()
	cfg.AppPublicURL = ts.URL

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	// 1. /readyz reports SQLite ready
	resp, err := client.Get(ts.URL + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz: %v", err)
	}
	var readyBody map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&readyBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || readyBody["db"] != "sqlite" {
		t.Fatalf("unexpected /readyz: status=%d body=%v", resp.StatusCode, readyBody)
	}

	// 2. /api/v1/auth/providers advertises local mode and local_bootstrap capability
	resp, err = client.Get(ts.URL + "/api/v1/auth/providers")
	if err != nil {
		t.Fatalf("GET /auth/providers: %v", err)
	}
	var provBody struct {
		SiteName            string              `json:"site_name"`
		DeploymentMode      string              `json:"deployment_mode"`
		BillingEnabled      bool                `json:"billing_enabled"`
		DesktopCapabilities DesktopCapabilities `json:"desktop_capabilities"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&provBody)
	resp.Body.Close()
	if provBody.DeploymentMode != "local" || provBody.SiteName != "Bryfo Local" || provBody.BillingEnabled || !provBody.DesktopCapabilities.LocalBootstrap {
		t.Fatalf("unexpected providers response: %+v", provBody)
	}

	// 3. Registration is blocked in local single-user mode
	regReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/register", strings.NewReader(`{"email":"other@example.com","password":"Password123!"}`))
	regReq.Header.Set("Content-Type", "application/json")
	regReq.Header.Set("Origin", ts.URL)
	resp, err = client.Do(regReq)
	if err != nil {
		t.Fatalf("POST /auth/register: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /auth/register status = %d, want 403", resp.StatusCode)
	}

	// 4. Local bootstrap rejects invalid token
	badBootReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/local/bootstrap", nil)
	badBootReq.Header.Set("X-Bryfo-Local-Boot", "wrong-token")
	resp, err = client.Do(badBootReq)
	if err != nil {
		t.Fatalf("POST /auth/local/bootstrap (bad): %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad boot token status = %d, want 401", resp.StatusCode)
	}

	// 5. Local bootstrap with valid token mints HttpOnly session cookie
	bootReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/local/bootstrap", nil)
	bootReq.Header.Set("X-Bryfo-Local-Boot", bootToken)
	resp, err = client.Do(bootReq)
	if err != nil {
		t.Fatalf("POST /auth/local/bootstrap: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid boot token status = %d, want 200", resp.StatusCode)
	}

	// 6. Authenticated core endpoints work against SQLite with zero Redis
	for _, path := range []string{"/api/v1/auth/me", "/api/v1/unread", "/api/v1/threads", "/api/v1/labels", "/api/v1/ai/status", "/api/v1/ai/conversations"} {
		r, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", path, r.StatusCode, string(body))
		}
	}

	// 7. Mutating request (create label) succeeds with same-origin Origin header
	lblReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/labels", strings.NewReader(`{"name":"LocalVIP","color_hex":"#2563eb"}`))
	lblReq.Header.Set("Content-Type", "application/json")
	lblReq.Header.Set("Origin", ts.URL)
	resp, err = client.Do(lblReq)
	if err != nil {
		t.Fatalf("POST /labels: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /labels status = %d, want 200/201", resp.StatusCode)
	}

	// 8. Local Step-Up + MCP token creation + authenticated /mcp initialize call
	stepReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/step-up", strings.NewReader(`{}`))
	stepReq.Header.Set("Content-Type", "application/json")
	stepReq.Header.Set("Origin", ts.URL)
	resp, err = client.Do(stepReq)
	if err != nil {
		t.Fatalf("POST /auth/step-up: %v", err)
	}
	var stepResp struct {
		Token     string `json:"token"`
		ExpiresIn int    `json:"expires_in"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&stepResp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || stepResp.Token == "" {
		t.Fatalf("POST /auth/step-up failed: status=%d resp=%+v", resp.StatusCode, stepResp)
	}

	tokReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/mcp/tokens", strings.NewReader(`{"name":"LocalClaude","scope":"read_only"}`))
	tokReq.Header.Set("Content-Type", "application/json")
	tokReq.Header.Set("Origin", ts.URL)
	tokReq.Header.Set(auth.StepUpHeaderName, stepResp.Token)
	resp, err = client.Do(tokReq)
	if err != nil {
		t.Fatalf("POST /mcp/tokens: %v", err)
	}
	var tokResp struct {
		Token      string `json:"token"`
		PlainToken string `json:"plain_token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&tokResp)
	resp.Body.Close()
	mcpToken := tokResp.Token
	if mcpToken == "" {
		mcpToken = tokResp.PlainToken
	}
	if (resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK) || !strings.HasPrefix(mcpToken, "bry_") {
		t.Fatalf("POST /mcp/tokens failed: status=%d resp=%+v", resp.StatusCode, tokResp)
	}

	// /mcp rejects unauthenticated request
	mcpNoAuth, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)))
	mcpNoAuth.Header.Set("Content-Type", "application/json")
	mcpNoAuth.Header.Set("Accept", "application/json, text/event-stream")
	resp, err = http.DefaultClient.Do(mcpNoAuth)
	if err != nil {
		t.Fatalf("POST /mcp unauth: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /mcp unauth status = %d, want 401", resp.StatusCode)
	}

	// /mcp accepts newly minted SQLite API token
	mcpAuth, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)))
	mcpAuth.Header.Set("Content-Type", "application/json")
	mcpAuth.Header.Set("Accept", "application/json, text/event-stream")
	mcpAuth.Header.Set("Authorization", "Bearer "+mcpToken)
	resp, err = http.DefaultClient.Do(mcpAuth)
	if err != nil {
		t.Fatalf("POST /mcp auth: %v", err)
	}
	mcpBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(mcpBody), "protocolVersion") {
		t.Fatalf("POST /mcp auth failed: status=%d body=%s", resp.StatusCode, string(mcpBody))
	}

	// 9. Verify SQLiteWorker executes queued maintenance GC job
	if err := sqliteWorker.EnqueueMaintenanceGC(ctx); err != nil {
		t.Fatalf("EnqueueMaintenanceGC: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for gcRan.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if gcRan.Load() == 0 {
		t.Fatal("expected SQLiteWorker to execute queued maintenance GC job")
	}

	// 10. Graceful shutdown flips /readyz to 503
	shuttingDown.Store(true)
	resp, err = client.Get(ts.URL + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz shutdown: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("/readyz during shutdown = %d, want 503", resp.StatusCode)
	}
}
