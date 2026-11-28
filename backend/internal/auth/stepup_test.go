package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"

	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
)

func TestStepUpTokenValidationSessionBindingAndIsolation(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	kr := newTestKeyRing(t)
	svc := NewService(nil, rdb, kr, &config.Config{}, nil)
	passHash, err := crypto.HashPassword("AdminPass123!")
	if err != nil {
		t.Fatal(err)
	}
	uid1 := uuid.New()
	uid2 := uuid.New()
	svc.stepUpCredsFetcher = func(_ context.Context, targetID uuid.UUID) (string, bool, []byte, error) {
		if targetID == uid1 || targetID == uid2 {
			return passHash, false, nil, nil
		}
		return "", false, nil, ErrUserNotFound
	}

	u1 := &User{ID: uid1, Email: "admin1@example.com", Role: "admin", IsActive: true}
	sessA, err := svc.createSession(context.Background(), u1)
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := svc.createSession(context.Background(), u1)
	if err != nil {
		t.Fatal(err)
	}
	ctxA := WithSession(context.Background(), sessA)
	ctxB := WithSession(context.Background(), sessB)

	tokA, _, err := svc.VerifyStepUpWithIP(ctxA, uid1, "AdminPass123!", "", "198.51.100.1")
	if err != nil || tokA == "" {
		t.Fatalf("VerifyStepUpWithIP sessA failed: %v", err)
	}
	tokB, _, err := svc.VerifyStepUpWithIP(ctxB, uid1, "AdminPass123!", "", "198.51.100.2")
	if err != nil || tokB == "" {
		t.Fatalf("VerifyStepUpWithIP sessB failed: %v", err)
	}

	// Step-Up 必须严格绑定签发时的 sessionID，跨会话不可混用
	if !svc.ValidateStepUpToken(ctxA, uid1, tokA) {
		t.Fatal("expected tokA valid in sessA")
	}
	if svc.ValidateStepUpToken(ctxB, uid1, tokA) {
		t.Fatal("tokA must NOT validate in different session sessB")
	}
	if svc.ValidateStepUpToken(ctxA, uid2, tokA) {
		t.Fatal("tokA must NOT validate for different user")
	}

	// 单会话 RevokeSession 必须同步清除该会话的 Step-Up，且不影响同用户另一会话的 Step-Up
	if err := svc.RevokeSession(context.Background(), sessA.SessionID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if svc.ValidateStepUpToken(ctxA, uid1, tokA) {
		t.Fatal("expected RevokeSession(sessA) to revoke tokA")
	}
	if !svc.ValidateStepUpToken(ctxB, uid1, tokB) {
		t.Fatal("expected sessB step-up token tokB to remain valid")
	}
}

func TestVerifyStepUpStrict2FAAndPureOIDCFreshSession(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	kr := newTestKeyRing(t)
	svc := NewService(nil, rdb, kr, &config.Config{}, nil)
	ctx := context.Background()
	uid := uuid.New()
	oidcUID := uuid.New()

	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "Bryfo",
		AccountName: "admin@example.com",
	})
	if err != nil {
		t.Fatalf("totp.Generate: %v", err)
	}
	totpEnc, err := svc.encryptTOTPSecret(key.Secret())
	if err != nil {
		t.Fatalf("encryptTOTPSecret: %v", err)
	}
	passHash, err := crypto.HashPassword("CorrectPass123!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	recoveryCodes := map[string]bool{
		"ABCDE12345": true,
	}
	svc.stepUpCredsFetcher = func(_ context.Context, targetID uuid.UUID) (string, bool, []byte, error) {
		switch targetID {
		case uid:
			return passHash, true, totpEnc, nil
		case oidcUID:
			return "", false, nil, nil
		default:
			return "", false, nil, ErrUserNotFound
		}
	}
	svc.recoveryCodeConsumer = func(_ context.Context, targetID uuid.UUID, raw string) (bool, error) {
		if targetID != uid {
			return false, nil
		}
		norm := normalizeRecoveryCode(raw)
		if recoveryCodes[norm] {
			delete(recoveryCodes, norm)
			return true, nil
		}
		return false, nil
	}

	// 0. 当用户 totp_enabled == true 时，仅凭正确密码绝不允许绕过 2FA！
	if _, _, err := svc.VerifyStepUpWithIP(ctx, uid, "CorrectPass123!", "", "198.51.100.9"); !errors.Is(err, ErrTOTPRequired) {
		t.Fatalf("expected ErrTOTPRequired when totp_enabled=true and only password provided, got %v", err)
	}

	// 1. 6 位合法 TOTP 动态码校验通过
	code, err := totp.GenerateCode(key.Secret(), time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	tok1, ttl, err := svc.VerifyStepUpWithIP(ctx, uid, "", code, "198.51.100.10")
	if err != nil || tok1 == "" || ttl <= 0 {
		t.Fatalf("expected valid 6-digit TOTP step-up to succeed, got tok=%q ttl=%d err=%v", tok1, ttl, err)
	}
	if !svc.ValidateStepUpToken(ctx, uid, tok1) {
		t.Fatal("expected issued step-up token to validate")
	}

	// 2. 同码防重放（120s TTL）：第二次必须拒绝
	if _, _, err := svc.VerifyStepUpWithIP(ctx, uid, "", code, "198.51.100.10"); !errors.Is(err, ErrTOTPReplayed) {
		t.Fatalf("expected ErrTOTPReplayed on replayed 6-digit TOTP code, got %v", err)
	}

	// 3. 一次性恢复码消费（首次成功，第二次失败）
	tok2, _, err := svc.VerifyStepUpWithIP(ctx, uid, "", "abcde-12345", "198.51.100.11")
	if err != nil || tok2 == "" {
		t.Fatalf("expected valid recovery code to succeed, got err=%v", err)
	}
	if _, _, err := svc.VerifyStepUpWithIP(ctx, uid, "", "abcde-12345", "198.51.100.11"); err == nil {
		t.Fatal("expected consumed recovery code to be rejected on second use")
	}

	// 4. RevokeAllUserSessions 联动吊销所有 stepup:* 令牌
	if _, err := svc.RevokeAllUserSessions(ctx, uid); err != nil {
		t.Fatalf("RevokeAllUserSessions: %v", err)
	}
	if svc.ValidateStepUpToken(ctx, uid, tok1) || svc.ValidateStepUpToken(ctx, uid, tok2) {
		t.Fatal("expected RevokeAllUserSessions to revoke all step-up tokens")
	}

	// 5. 失败次数限流（stepup_fail:<userID>:<ip>，5 次/15 分钟）
	rlIP := "203.0.113.55"
	for i := 0; i < stepUpFailLimitMax; i++ {
		if _, _, err := svc.VerifyStepUpWithIP(ctx, uid, "WrongPassword", "", rlIP); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: expected ErrInvalidCredentials, got %v", i+1, err)
		}
	}
	nowStep := time.Now()
	nextCode, _ := totp.GenerateCode(key.Secret(), nowStep)
	if nextCode == code {
		nextCode, _ = totp.GenerateCode(key.Secret(), nowStep.Add(30*time.Second))
	}
	if _, _, err := svc.VerifyStepUpWithIP(ctx, uid, "", nextCode, rlIP); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited after 5 failed attempts, got %v", err)
	}
	if tok3, _, err := svc.VerifyStepUpWithIP(ctx, uid, "", nextCode, "203.0.113.56"); err != nil || tok3 == "" {
		t.Fatalf("different IP should not be rate limited, got err=%v", err)
	}
	if !strings.Contains(stepUpFailKey(uid, rlIP), "stepup_fail:"+uid.String()+":"+rlIP) {
		t.Fatalf("unexpected stepup fail key format: %s", stepUpFailKey(uid, rlIP))
	}

	// 6. 纯 OIDC 无密码且未启用 TOTP 管理员：近 5 分钟内 OIDC 会话允许签发 Step-Up，超时则拒绝
	freshOIDCCtx := WithSession(ctx, &SessionData{
		SessionID:   "oidc-sess-fresh",
		UserID:      oidcUID,
		Role:        "admin",
		LoginMethod: "oidc",
		CreatedAt:   time.Now().UTC().Add(-2 * time.Minute),
	})
	oidcTok, _, err := svc.VerifyStepUpWithIP(freshOIDCCtx, oidcUID, "", "", "198.51.100.20")
	if err != nil || oidcTok == "" {
		t.Fatalf("expected fresh (<5m) pure-OIDC admin session to issue step-up token, got err=%v", err)
	}
	staleOIDCCtx := WithSession(ctx, &SessionData{
		SessionID:   "oidc-sess-stale",
		UserID:      oidcUID,
		Role:        "admin",
		LoginMethod: "oidc",
		CreatedAt:   time.Now().UTC().Add(-6 * time.Minute),
	})
	if _, _, err := svc.VerifyStepUpWithIP(staleOIDCCtx, oidcUID, "", "", "198.51.100.21"); !errors.Is(err, ErrStepUpReauthRequired) {
		t.Fatalf("expected stale (>5m) pure-OIDC session to return ErrStepUpReauthRequired, got %v", err)
	}
}

func TestHybridOIDCStepUpRecoveryAuditAndRegenerateProtection(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	kr := newTestKeyRing(t)
	svc := NewService(nil, rdb, kr, &config.Config{}, nil)
	ctx := context.Background()

	hybridUID := uuid.New()
	totpUID := uuid.New()

	passHash, err := crypto.HashPassword("HybridPass123!")
	if err != nil {
		t.Fatal(err)
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Bryfo", AccountName: "totp@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	totpEnc, err := svc.encryptTOTPSecret(key.Secret())
	if err != nil {
		t.Fatal(err)
	}

	svc.stepUpCredsFetcher = func(_ context.Context, targetID uuid.UUID) (string, bool, []byte, error) {
		switch targetID {
		case hybridUID:
			return passHash, false, nil, nil
		case totpUID:
			return passHash, true, totpEnc, nil
		default:
			return "", false, nil, ErrUserNotFound
		}
	}
	recoverySet := map[string]bool{"RECOV12345": true, "RECOV67890": true}
	svc.recoveryCodeConsumer = func(_ context.Context, targetID uuid.UUID, raw string) (bool, error) {
		if targetID != totpUID {
			return false, nil
		}
		norm := normalizeRecoveryCode(raw)
		if recoverySet[norm] {
			delete(recoverySet, norm)
			return true, nil
		}
		return false, nil
	}

	// 1. 曾设密码后改用 OIDC 登录的混合管理员：5m 内免密签发 Step-Up，输入正确密码也可签发 Step-Up
	freshHybridCtx := WithSession(ctx, &SessionData{
		SessionID:   "hybrid-oidc-fresh",
		UserID:      hybridUID,
		Role:        "admin",
		LoginMethod: "oidc",
		CreatedAt:   time.Now().UTC().Add(-1 * time.Minute),
	})
	if tok, _, err := svc.VerifyStepUpWithIP(freshHybridCtx, hybridUID, "", "", "198.51.100.30"); err != nil || tok == "" {
		t.Fatalf("expected fresh hybrid OIDC session to issue step-up without password, got err=%v", err)
	}
	staleHybridCtx := WithSession(ctx, &SessionData{
		SessionID:   "hybrid-oidc-stale",
		UserID:      hybridUID,
		Role:        "admin",
		LoginMethod: "oidc",
		CreatedAt:   time.Now().UTC().Add(-10 * time.Minute),
	})
	if _, _, err := svc.VerifyStepUpWithIP(staleHybridCtx, hybridUID, "", "", "198.51.100.30"); !errors.Is(err, ErrStepUpReauthRequired) {
		t.Fatalf("expected stale hybrid OIDC session with empty password to return ErrStepUpReauthRequired, got %v", err)
	}
	if tok, _, err := svc.VerifyStepUpWithIP(staleHybridCtx, hybridUID, "HybridPass123!", "", "198.51.100.30"); err != nil || tok == "" {
		t.Fatalf("expected stale hybrid OIDC session with valid password to succeed, got err=%v", err)
	}

	// 2. RegenerateRecoveryCodes 禁止仅凭密码绕过 2FA，要求实时 TOTP 或已通过当前会话 Step-Up
	sessTOTP, err := svc.createSession(ctx, &User{ID: totpUID, Email: "totp@example.com", Role: "member", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	totpSessCtx := WithSession(ctx, sessTOTP)

	if _, err := svc.RegenerateRecoveryCodes(totpSessCtx, totpUID, "HybridPass123!"); !errors.Is(err, ErrTOTPRequired) {
		t.Fatalf("expected RegenerateRecoveryCodes with password-only to return ErrTOTPRequired, got %v", err)
	}

	// 使用恢复码完成 Step-Up 后可正常重置恢复码
	if _, _, err := svc.VerifyStepUpWithIP(totpSessCtx, totpUID, "HybridPass123!", "recov-12345", "198.51.100.31"); err != nil {
		t.Fatalf("VerifyStepUpWithIP with recovery code: %v", err)
	}
	codes, err := svc.RegenerateRecoveryCodes(totpSessCtx, totpUID, "HybridPass123!")
	if err != nil || len(codes) != 10 {
		t.Fatalf("expected RegenerateRecoveryCodes after Step-Up to succeed, got len=%d err=%v", len(codes), err)
	}

	// 3. 凭据接口 5 次/10m 限流（包含无 Redis 内存回退桶）
	memOnlySvc := NewService(nil, nil, kr, &config.Config{}, nil)
	memOnlySvc.stepUpCredsFetcher = svc.stepUpCredsFetcher
	for i := 0; i < credRateLimitMax; i++ {
		_ = memOnlySvc.DisableTOTPWithIP(ctx, totpUID, "000000", "203.0.113.88")
	}
	if err := memOnlySvc.DisableTOTPWithIP(ctx, totpUID, "000000", "203.0.113.88"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected 6th DisableTOTP attempt on nil-redis fallback limiter to return ErrRateLimited, got %v", err)
	}
}
