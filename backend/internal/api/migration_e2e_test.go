package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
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

func TestMigrationExportAndRestoreFullHTTPFlow(t *testing.T) {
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

	const bootToken = "test-migration-boot-token-0123456789abcdef"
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
		Concurrency:  1,
		PollInterval: 30 * time.Millisecond,
	})
	bimiSvc := extras.NewBIMIServiceWithDB(database, nil, dedupStore, sqliteWorker)
	sqliteWorker.SetBIMIService(bimiSvc)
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

	ts := httptest.NewServer(router)
	defer ts.Close()
	cfg.AppPublicURL = ts.URL

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}

	// Bootstrap local session.
	bootReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/local/bootstrap", nil)
	bootReq.Header.Set("X-Bryfo-Local-Boot", bootToken)
	resp, err := client.Do(bootReq)
	if err != nil {
		t.Fatalf("POST /auth/local/bootstrap: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap status = %d, want 200", resp.StatusCode)
	}

	doJSON := func(method, path, body, stepUp string) (int, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, ts.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", ts.URL)
		if stepUp != "" {
			req.Header.Set(auth.StepUpHeaderName, stepUp)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, b
	}

	// Seed label, rule, template, and contact.
	status, b := doJSON(http.MethodPost, "/api/v1/labels", `{"name":"MigVIP","color_hex":"#2563eb"}`, "")
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("POST /labels status=%d body=%s", status, string(b))
	}
	var labelResp struct {
		Label struct {
			ID string `json:"id"`
		} `json:"label"`
	}
	_ = json.Unmarshal(b, &labelResp)

	status, b = doJSON(http.MethodPost, "/api/v1/rules", `{"name":"AutoVIP","match_mode":"any","conditions":[{"field":"from","operator":"contains","value":"vip@example.com"}],"actions":[{"type":"add_label","value":"MigVIP"}]}`, "")
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("POST /rules status=%d body=%s", status, string(b))
	}
	var ruleResp struct {
		Rule struct {
			ID string `json:"id"`
		} `json:"rule"`
	}
	_ = json.Unmarshal(b, &ruleResp)

	status, b = doJSON(http.MethodPost, "/api/v1/templates", `{"name":"QuickAck","subject":"Got it","body_html":"<p>Received.</p>"}`, "")
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("POST /templates status=%d body=%s", status, string(b))
	}
	var tplResp struct {
		Template struct {
			ID string `json:"id"`
		} `json:"template"`
	}
	_ = json.Unmarshal(b, &tplResp)

	status, b = doJSON(http.MethodPost, "/api/v1/contacts", `{"email":"alice@partner.example","display_name":"Alice","notes":"Partner"}`, "")
	if status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("POST /contacts status=%d body=%s", status, string(b))
	}
	var contactResp struct {
		Contact struct {
			ID string `json:"id"`
		} `json:"contact"`
	}
	_ = json.Unmarshal(b, &contactResp)

	// 1. Obtain Step-Up token.
	status, b = doJSON(http.MethodPost, "/api/v1/auth/step-up", `{}`, "")
	var stepResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(b, &stepResp)
	if status != http.StatusOK || stepResp.Token == "" {
		t.Fatalf("POST /auth/step-up status=%d body=%s", status, string(b))
	}
	stepToken := stepResp.Token

	// 2. POST /api/v1/account/export with short passphrase -> 400 INVALID_MIGRATION_PASSPHRASE.
	status, b = doJSON(http.MethodPost, "/api/v1/account/export", `{"scope":"config_only","include_credentials":true,"passphrase":"short"}`, stepToken)
	var errResp struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(b, &errResp)
	if status != http.StatusBadRequest || errResp.Code != "INVALID_MIGRATION_PASSPHRASE" {
		t.Fatalf("short passphrase export: status=%d code=%s body=%s", status, errResp.Code, string(b))
	}

	// 3. POST /api/v1/account/export with valid 16-char passphrase -> 200 application/zip.
	const passphrase = "CorrectHorse1234"
	expReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/account/export", strings.NewReader(`{"scope":"config_only","include_credentials":true,"passphrase":"`+passphrase+`"}`))
	expReq.Header.Set("Content-Type", "application/json")
	expReq.Header.Set("Origin", ts.URL)
	expReq.Header.Set(auth.StepUpHeaderName, stepToken)
	resp, err = client.Do(expReq)
	if err != nil {
		t.Fatalf("POST /account/export: %v", err)
	}
	archiveBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /account/export status=%d body=%s", resp.StatusCode, string(archiveBytes))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/zip") {
		t.Fatalf("POST /account/export content-type=%q, want application/zip", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "bryfo-config-") {
		t.Fatalf("POST /account/export content-disposition=%q, want bryfo-config-", cd)
	}

	uploadRestore := func(data []byte, pass, stepUp string) (int, []byte) {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, err := mw.CreateFormFile("file", "bryfo-config-test.zip")
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatalf("write zip: %v", err)
		}
		_ = mw.WriteField("restore_config", "true")
		_ = mw.WriteField("restore_mail", "false")
		_ = mw.WriteField("skip_credentials", "false")
		if pass != "" {
			_ = mw.WriteField("passphrase", pass)
		}
		if err := mw.Close(); err != nil {
			t.Fatalf("close multipart: %v", err)
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/account/restore", &buf)
		if err != nil {
			t.Fatalf("new restore request: %v", err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", ts.URL)
		if stepUp != "" {
			req.Header.Set(auth.StepUpHeaderName, stepUp)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /account/restore: %v", err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}

	// 4a. POST /api/v1/account/restore without Step-Up token -> 403 STEP_UP_REQUIRED.
	status, b = uploadRestore(archiveBytes, passphrase, "")
	errResp.Code = ""
	_ = json.Unmarshal(b, &errResp)
	if status != http.StatusForbidden || errResp.Code != "STEP_UP_REQUIRED" {
		t.Fatalf("missing step-up restore: status=%d code=%s body=%s", status, errResp.Code, string(b))
	}

	// 4b. POST /api/v1/account/restore with wrong passphrase -> 400 INVALID_MIGRATION_PASSPHRASE.
	status, b = uploadRestore(archiveBytes, "WrongPassphrase99", stepToken)
	errResp.Code = ""
	_ = json.Unmarshal(b, &errResp)
	if status != http.StatusBadRequest || errResp.Code != "INVALID_MIGRATION_PASSPHRASE" {
		t.Fatalf("wrong passphrase restore: status=%d code=%s body=%s", status, errResp.Code, string(b))
	}

	// Delete seeded config before restore to verify restoration brings everything back.
	if labelResp.Label.ID != "" {
		_, _ = doJSON(http.MethodDelete, "/api/v1/labels/"+labelResp.Label.ID, "", "")
	}
	if ruleResp.Rule.ID != "" {
		_, _ = doJSON(http.MethodDelete, "/api/v1/rules/"+ruleResp.Rule.ID, "", "")
	}
	if tplResp.Template.ID != "" {
		_, _ = doJSON(http.MethodDelete, "/api/v1/templates/"+tplResp.Template.ID, "", "")
	}
	if contactResp.Contact.ID != "" {
		_, _ = doJSON(http.MethodDelete, "/api/v1/contacts/"+contactResp.Contact.ID, "", "")
	}

	// 5. POST /api/v1/account/restore with correct passphrase -> 200, credentials_unlocked == true, config restored.
	status, b = uploadRestore(archiveBytes, passphrase, stepToken)
	if status != http.StatusOK {
		t.Fatalf("correct passphrase restore: status=%d body=%s", status, string(b))
	}
	var restoreResp struct {
		Result struct {
			CredentialsUnlocked bool `json:"credentials_unlocked"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &restoreResp); err != nil {
		t.Fatalf("decode restore response: %v body=%s", err, string(b))
	}
	if !restoreResp.Result.CredentialsUnlocked {
		t.Fatalf("expected credentials_unlocked=true, got body=%s", string(b))
	}

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/api/v1/labels", "MigVIP"},
		{"/api/v1/rules", "AutoVIP"},
		{"/api/v1/templates", "QuickAck"},
		{"/api/v1/contacts", "alice@partner.example"},
	} {
		status, b = doJSON(http.MethodGet, tc.path, "", "")
		if status != http.StatusOK || !strings.Contains(string(b), tc.want) {
			t.Fatalf("GET %s after restore: status=%d missing %q body=%s", tc.path, status, tc.want, string(b))
		}
	}

	// 6. GET /api/v1/account/export?scope=config_only -> 200 application/zip, zero credentials vault.
	getExpReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/account/export?scope=config_only", nil)
	getExpReq.Header.Set(auth.StepUpHeaderName, stepToken)
	resp, err = client.Do(getExpReq)
	if err != nil {
		t.Fatalf("GET /account/export?scope=config_only: %v", err)
	}
	cfgOnlyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /account/export?scope=config_only status=%d body=%s", resp.StatusCode, string(cfgOnlyBytes))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/zip") {
		t.Fatalf("GET /account/export content-type=%q, want application/zip", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "bryfo-config-") {
		t.Fatalf("GET /account/export content-disposition=%q, want bryfo-config-", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(cfgOnlyBytes), int64(len(cfgOnlyBytes)))
	if err != nil {
		t.Fatalf("open config_only zip: %v", err)
	}
	for _, f := range zr.File {
		lower := strings.ToLower(f.Name)
		if strings.Contains(lower, "credentials") || strings.Contains(lower, "vault") {
			t.Fatalf("config_only GET export unexpectedly contained credentials vault entry %q", f.Name)
		}
	}
}
