package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"testing"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

func newTestSQLiteAuthService(t *testing.T) (*Service, dbx.DB) {
	t.Helper()
	d := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(context.Background(), d, nil); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	kr, err := crypto.NewKeyRing("v1:" + base64.StdEncoding.EncodeToString(rawKey))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}
	cfg := &config.Config{
		DeploymentMode: "local",
		CookieSecure:   false,
	}
	return NewServiceWithDB(d, nil, kr, cfg, nil), d
}

func TestLocalModeSQLiteSessionStepUpAndAPITokens(t *testing.T) {
	ctx := context.Background()
	svc, d := newTestSQLiteAuthService(t)

	// 1. Idempotent local user bootstrap
	u1, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatalf("EnsureLocalUser #1: %v", err)
	}
	u2, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatalf("EnsureLocalUser #2: %v", err)
	}
	if u1.ID != u2.ID || u1.Email != DefaultLocalUserEmail || u1.Role != "admin" {
		t.Fatalf("unexpected local user: %+v vs %+v", u1, u2)
	}

	// 2. Local session creation, authentication, display name update, listing, and revocation (zero Redis)
	sess, u, err := svc.BootstrapLocalSession(ctx, "127.0.0.1", "BryfoDesktop/1.0")
	if err != nil {
		t.Fatalf("BootstrapLocalSession: %v", err)
	}
	if sess.SessionID == "" || sess.LoginMethod != "local_boot" || u.ID != u1.ID {
		t.Fatalf("unexpected session: %+v", sess)
	}

	authSess, err := svc.AuthenticateSession(ctx, sess.SessionID, "127.0.0.1", "BryfoDesktop/1.0")
	if err != nil || authSess == nil || authSess.UserID != u1.ID {
		t.Fatalf("AuthenticateSession = (%+v, %v)", authSess, err)
	}

	updated, err := svc.UpdateDisplayName(ctx, u1.ID, "My Local Desk")
	if err != nil || updated.DisplayName != "My Local Desk" {
		t.Fatalf("UpdateDisplayName = (%+v, %v)", updated, err)
	}

	sessCtx := WithSession(ctx, authSess)
	sessions, err := svc.ListUserSessions(sessCtx, u1.ID)
	if err != nil || len(sessions) != 1 || !sessions[0].IsCurrent {
		t.Fatalf("ListUserSessions = (%+v, %v)", sessions, err)
	}

	// 3. Step-Up works for passwordless local_boot session without Redis
	stepTok, ttlSec, err := svc.VerifyStepUpForSession(sessCtx, u1.ID, sess.SessionID, "", "", "127.0.0.1")
	if err != nil || stepTok == "" || ttlSec <= 0 {
		t.Fatalf("VerifyStepUpForSession = (%q, %d, %v)", stepTok, ttlSec, err)
	}
	if !svc.ValidateStepUpTokenForSession(sessCtx, u1.ID, sess.SessionID, stepTok) {
		t.Fatal("ValidateStepUpTokenForSession should return true")
	}

	// 4. MCP API token CRUD + account scoping + Bearer auth on SQLite
	accID := uuid.New()
	now := dbx.NowUTC()
	if _, err := d.Exec(ctx, `
		INSERT INTO mail_accounts (id, user_id, email, display_name, imap_host, smtp_host, username, secret_enc, created_at, updated_at)
		VALUES ($1, $2, 'me@example.com', 'Me', 'imap.example.com', 'smtp.example.com', 'me@example.com', $3, $4, $4)
	`, accID, u1.ID, []byte("enc"), now); err != nil {
		t.Fatalf("seed mail_account: %v", err)
	}

	plain, tok, err := svc.CreateAPITokenWithMeta(ctx, u1.ID, "Claude Local", "confirm_write", []uuid.UUID{accID}, 30, true, "127.0.0.1")
	if err != nil || plain == "" || tok == nil || len(tok.AllowedAccountIDs) != 1 || tok.AllowedAccountIDs[0] != accID {
		t.Fatalf("CreateAPITokenWithMeta = (%q, %+v, %v)", plain, tok, err)
	}

	listed, err := svc.ListAPITokens(ctx, u1.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != tok.ID {
		t.Fatalf("ListAPITokens = (%+v, %v)", listed, err)
	}

	ident, err := svc.AuthenticateAPITokenWithMeta(ctx, "Bearer "+plain, "127.0.0.1", "ClaudeDesktop")
	if err != nil || ident == nil || ident.UserID != u1.ID || ident.Scope != "confirm_write" || !ident.ApplyPrivacyFilter {
		t.Fatalf("AuthenticateAPITokenWithMeta = (%+v, %v)", ident, err)
	}

	if err := svc.UpdateAPITokenPrivacyFilter(ctx, u1.ID, tok.ID, false); err != nil {
		t.Fatalf("UpdateAPITokenPrivacyFilter: %v", err)
	}
	ident2, err := svc.AuthenticateAPITokenWithMeta(ctx, plain, "127.0.0.1", "ClaudeDesktop")
	if err != nil || ident2.ApplyPrivacyFilter {
		t.Fatalf("expected ApplyPrivacyFilter=false, got (%+v, %v)", ident2, err)
	}

	if err := svc.RevokeAPIToken(ctx, u1.ID, tok.ID); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}
	if _, err := svc.AuthenticateAPITokenWithMeta(ctx, plain, "127.0.0.1", "ClaudeDesktop"); err == nil {
		t.Fatal("revoked API token must fail authentication")
	}

	// 5. Revoke session and verify authentication stops working
	if err := svc.RevokeSession(ctx, sess.SessionID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if after, err := svc.AuthenticateSession(ctx, sess.SessionID, "127.0.0.1", "BryfoDesktop/1.0"); err != nil || after != nil {
		t.Fatalf("revoked session should return nil, got (%+v, %v)", after, err)
	}
}

func TestSQLiteBootstrapAdminAndPasswordLogin(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestSQLiteAuthService(t)

	if err := svc.EnsureBootstrapAdmin(ctx, "admin@bryfo.example", "StrongPass123!", "Solo Admin"); err != nil {
		t.Fatalf("EnsureBootstrapAdmin: %v", err)
	}
	sess, u, err := svc.Login(ctx, "admin@bryfo.example", "StrongPass123!", "", "127.0.0.1")
	if err != nil || sess == nil || u == nil || u.Email != "admin@bryfo.example" {
		t.Fatalf("Login on SQLite = (%+v, %+v, %v)", sess, u, err)
	}
	got, err := svc.AuthenticateSession(ctx, sess.SessionID, "127.0.0.1", "Mozilla")
	if err != nil || got == nil || got.UserID != u.ID {
		t.Fatalf("AuthenticateSession after password login = (%+v, %v)", got, err)
	}
}
