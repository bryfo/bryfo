package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestLocalModeNilSafetyAndSessionRevokeByHash(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestSQLiteAuthService(t)
	defer svc.Stop()
	// Local mode has s.db == nil and s.rdb == nil.
	if svc.db != nil || svc.rdb != nil {
		t.Fatalf("expected nil pg pool and nil redis in local mode")
	}

	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatalf("EnsureLocalUser: %v", err)
	}

	// Verify zero panics and ErrFeatureUnavailableInLocalMode on all PG/Redis-only methods.
	cases := []struct {
		name string
		fn   func() error
	}{
		{"StartOIDC", func() error { _, err := svc.StartOIDC(ctx); return err }},
		{"StartOIDCSession", func() error { _, _, err := svc.StartOIDCSession(ctx); return err }},
		{"StartOIDCDesktopSession", func() error {
			_, _, err := svc.StartOIDCDesktopSession(ctx, "a1234567890123456789012345678901234567890123")
			return err
		}},
		{"CompleteOIDC", func() error { _, _, err := svc.CompleteOIDC(ctx, "state", "code"); return err }},
		{"CompleteOIDCWithOptions", func() error {
			_, err := svc.CompleteOIDCWithOptions(ctx, "code", "state", "127.0.0.1", "test", OIDCCompleteOptions{})
			return err
		}},
		{"RegisterWithInvite", func() error {
			_, _, err := svc.RegisterWithInvite(ctx, "new@example.com", "New", "StrongPass123!", "INV123")
			return err
		}},
		{"RegisterOpen", func() error {
			_, _, err := svc.RegisterOpen(ctx, "new@example.com", "New", "StrongPass123!", "", false)
			return err
		}},
		{"SendVerificationCode", func() error { return svc.SendVerificationCode(ctx, "new@example.com", "register", "127.0.0.1") }},
		{"VerifyAndConsumeCode", func() error { return svc.VerifyAndConsumeCode(ctx, "new@example.com", "register", "123456") }},
		{"ResetPasswordWithCode", func() error { return svc.ResetPasswordWithCode(ctx, "new@example.com", "123456", "StrongPass123!") }},
		{"CreateInvite", func() error { _, _, err := svc.CreateInvite(ctx, u.ID, 1, 24); return err }},
		{"ListInvites", func() error { _, err := svc.ListInvites(ctx); return err }},
		{"RevokeInvite", func() error { return svc.RevokeInvite(ctx, uuid.New()) }},
		{"ListUsers", func() error { _, err := svc.ListUsers(ctx); return err }},
		{"ListUsersPaginated", func() error { _, _, err := svc.ListUsersPaginated(ctx, AdminUserFilter{}); return err }},
		{"AdminCreateUser", func() error {
			_, err := svc.AdminCreateUser(ctx, "a@example.com", "A", "StrongPass123!", "member", true)
			return err
		}},
		{"AdminResetPassword", func() error { return svc.AdminResetPassword(ctx, u.ID, "StrongPass123!") }},
		{"AdminRevokeUserSessions", func() error { _, err := svc.AdminRevokeUserSessions(ctx, u.ID); return err }},
		{"AdminSetUserStatus", func() error { _, err := svc.AdminSetUserStatus(ctx, u.ID, uuid.New(), false); return err }},
		{"AdminSetUserRole", func() error { _, err := svc.AdminSetUserRole(ctx, u.ID, uuid.New(), "admin"); return err }},
		{"AdminSetEmailVerified", func() error { return svc.AdminSetEmailVerified(ctx, u.ID, true) }},
		{"AdminDisableUserTOTP", func() error { return svc.AdminDisableUserTOTP(ctx, u.ID, u.ID) }},
		{"AdminListUserSessions", func() error { _, err := svc.AdminListUserSessions(ctx, u.ID); return err }},
		{"AdminListUserAPITokens", func() error { _, err := svc.AdminListUserAPITokens(ctx, u.ID); return err }},
		{"AdminRevokeUserAPIToken", func() error { return svc.AdminRevokeUserAPIToken(ctx, u.ID, uuid.New()) }},
		{"SetupTOTP", func() error { _, err := svc.SetupTOTP(ctx, u.ID); return err }},
		{"EnableTOTPWithIP", func() error { _, err := svc.EnableTOTPWithIP(ctx, u.ID, "123456", "127.0.0.1"); return err }},
		{"VerifyTOTP", func() error { _, err := svc.VerifyTOTP(ctx, u.ID, "123456"); return err }},
		{"DisableTOTPWithIP", func() error { return svc.DisableTOTPWithIP(ctx, u.ID, "123456", "127.0.0.1") }},
		{"RegenerateRecoveryCodesVerified", func() error {
			_, err := svc.RegenerateRecoveryCodesVerified(ctx, u.ID, "StrongPass123!", "123456", "127.0.0.1")
			return err
		}},
		{"DeleteUserCascade", func() error { _, err := svc.DeleteUserCascade(ctx, u.ID); return err }},
	}
	for _, tc := range cases {
		if err := tc.fn(); !errors.Is(err, ErrFeatureUnavailableInLocalMode) {
			t.Fatalf("%s: got err=%v, want ErrFeatureUnavailableInLocalMode", tc.name, err)
		}
	}

	// Verify localSessions revocation by hash works cleanly.
	sess, _, err := svc.BootstrapLocalSession(ctx, "127.0.0.1", "TestDesktop")
	if err != nil {
		t.Fatalf("BootstrapLocalSession: %v", err)
	}
	if err := svc.RevokeUserSessionByHashWithReason(ctx, u.ID, sess.SessionIDHash, "user_revoked_device"); err != nil {
		t.Fatalf("RevokeUserSessionByHashWithReason: %v", err)
	}
	if got, err := svc.AuthenticateSession(ctx, sess.SessionID, "127.0.0.1", "TestDesktop"); err != nil || got != nil {
		t.Fatalf("revoked local session should be nil, got (%+v, %v)", got, err)
	}
	if err := svc.RevokeUserSessionByHashWithReason(ctx, u.ID, sess.SessionIDHash, "user_revoked_device"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("second revoke should return ErrSessionNotFound, got %v", err)
	}
}

func TestChangePasswordWorksOnSQLite(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestSQLiteAuthService(t)
	defer svc.Stop()

	if err := svc.EnsureBootstrapAdmin(ctx, "admin@bryfo.example", "InitialPass123!", "Solo Admin"); err != nil {
		t.Fatalf("EnsureBootstrapAdmin: %v", err)
	}
	sess, u, err := svc.Login(ctx, "admin@bryfo.example", "InitialPass123!", "", "127.0.0.1")
	if err != nil {
		t.Fatalf("Login initial: %v", err)
	}
	if err := svc.ChangePasswordWithIP(ctx, u.ID, "InitialPass123!", "UpdatedPass456!", sess.SessionID, "127.0.0.1"); err != nil {
		t.Fatalf("ChangePasswordWithIP: %v", err)
	}
	if _, _, err := svc.Login(ctx, "admin@bryfo.example", "InitialPass123!", "", "127.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected old password to fail, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "admin@bryfo.example", "UpdatedPass456!", "", "127.0.0.1"); err != nil {
		t.Fatalf("Login updated: %v", err)
	}
	// Stop is idempotent.
	svc.Stop()
}
