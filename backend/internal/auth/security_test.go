package auth

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"

	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
)

// miniRedis 是零依赖的内存 RESP2 测试服务器，用于端到端验证 go-redis 逻辑。
type miniRedis struct {
	ln   net.Listener
	mu   sync.Mutex
	kv   map[string]miniEntry
	sets map[string]map[string]struct{}
	exp  map[string]time.Time
}

type miniEntry struct {
	val string
}

func startMiniRedis(t *testing.T) (*redis.Client, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen miniRedis: %v", err)
	}
	srv := &miniRedis{
		ln:   ln,
		kv:   make(map[string]miniEntry),
		sets: make(map[string]map[string]struct{}),
		exp:  make(map[string]time.Time),
	}
	go srv.acceptLoop()

	rdb := redis.NewClient(&redis.Options{
		Addr:            ln.Addr().String(),
		Protocol:        2,
		DisableIdentity: true,
	})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		_ = ln.Close()
		t.Fatalf("ping miniRedis: %v", err)
	}
	return rdb, func() {
		_ = rdb.Close()
		_ = ln.Close()
	}
}

func (m *miniRedis) acceptLoop() {
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		go m.serveConn(conn)
	}
}

func (m *miniRedis) isExpiredLocked(key string) bool {
	if t, ok := m.exp[key]; ok && time.Now().After(t) {
		delete(m.kv, key)
		delete(m.sets, key)
		delete(m.exp, key)
		return true
	}
	return false
}

func (m *miniRedis) serveConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)

	for {
		args, err := readRESPCommand(r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		m.mu.Lock()
		switch cmd {
		case "PING":
			_, _ = w.WriteString("+PONG\r\n")
		case "CLIENT":
			_, _ = w.WriteString("+OK\r\n")
		case "GET":
			key := args[1]
			if m.isExpiredLocked(key) {
				_, _ = w.WriteString("$-1\r\n")
			} else if e, ok := m.kv[key]; ok {
				writeBulkString(w, e.val)
			} else {
				_, _ = w.WriteString("$-1\r\n")
			}
		case "GETDEL":
			key := args[1]
			if m.isExpiredLocked(key) {
				_, _ = w.WriteString("$-1\r\n")
			} else if e, ok := m.kv[key]; ok {
				delete(m.kv, key)
				delete(m.exp, key)
				writeBulkString(w, e.val)
			} else {
				_, _ = w.WriteString("$-1\r\n")
			}
		case "SET":
			key, val := args[1], args[2]
			m.isExpiredLocked(key)
			nx := false
			var ttl time.Duration
			for i := 3; i < len(args); i++ {
				opt := strings.ToUpper(args[i])
				switch opt {
				case "NX":
					nx = true
				case "EX":
					if i+1 < len(args) {
						secs, _ := strconv.Atoi(args[i+1])
						ttl = time.Duration(secs) * time.Second
						i++
					}
				case "PX":
					if i+1 < len(args) {
						ms, _ := strconv.Atoi(args[i+1])
						ttl = time.Duration(ms) * time.Millisecond
						i++
					}
				}
			}
			if nx {
				if _, exists := m.kv[key]; exists {
					_, _ = w.WriteString("$-1\r\n")
					break
				}
			}
			m.kv[key] = miniEntry{val: val}
			if ttl > 0 {
				m.exp[key] = time.Now().Add(ttl)
			} else {
				delete(m.exp, key)
			}
			_, _ = w.WriteString("+OK\r\n")
		case "SETNX":
			key, val := args[1], args[2]
			m.isExpiredLocked(key)
			if _, exists := m.kv[key]; exists {
				_, _ = w.WriteString(":0\r\n")
			} else {
				m.kv[key] = miniEntry{val: val}
				_, _ = w.WriteString(":1\r\n")
			}
		case "INCR":
			key := args[1]
			m.isExpiredLocked(key)
			cur := 0
			if e, ok := m.kv[key]; ok {
				cur, _ = strconv.Atoi(e.val)
			}
			cur++
			m.kv[key] = miniEntry{val: strconv.Itoa(cur)}
			_, _ = fmt.Fprintf(w, ":%d\r\n", cur)
		case "EXPIRE":
			key := args[1]
			secs, _ := strconv.Atoi(args[2])
			m.isExpiredLocked(key)
			_, inKV := m.kv[key]
			_, inSet := m.sets[key]
			if !inKV && !inSet {
				_, _ = w.WriteString(":0\r\n")
			} else {
				m.exp[key] = time.Now().Add(time.Duration(secs) * time.Second)
				_, _ = w.WriteString(":1\r\n")
			}
		case "TTL":
			key := args[1]
			m.isExpiredLocked(key)
			_, inKV := m.kv[key]
			_, inSet := m.sets[key]
			if !inKV && !inSet {
				_, _ = w.WriteString(":-2\r\n")
			} else if t, ok := m.exp[key]; !ok {
				_, _ = w.WriteString(":-1\r\n")
			} else {
				rem := int(time.Until(t).Seconds())
				if rem < 0 {
					rem = 0
				}
				_, _ = fmt.Fprintf(w, ":%d\r\n", rem)
			}
		case "DEL":
			deleted := 0
			for _, key := range args[1:] {
				_, inKV := m.kv[key]
				_, inSet := m.sets[key]
				if inKV || inSet {
					delete(m.kv, key)
					delete(m.sets, key)
					delete(m.exp, key)
					deleted++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", deleted)
		case "EXISTS":
			cnt := 0
			for _, key := range args[1:] {
				m.isExpiredLocked(key)
				_, inKV := m.kv[key]
				_, inSet := m.sets[key]
				if inKV || inSet {
					cnt++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", cnt)
		case "SADD":
			key := args[1]
			m.isExpiredLocked(key)
			if m.sets[key] == nil {
				m.sets[key] = make(map[string]struct{})
			}
			added := 0
			for _, member := range args[2:] {
				if _, ok := m.sets[key][member]; !ok {
					m.sets[key][member] = struct{}{}
					added++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", added)
		case "SREM":
			key := args[1]
			m.isExpiredLocked(key)
			removed := 0
			if set := m.sets[key]; set != nil {
				for _, member := range args[2:] {
					if _, ok := set[member]; ok {
						delete(set, member)
						removed++
					}
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
		case "SMEMBERS":
			key := args[1]
			m.isExpiredLocked(key)
			set := m.sets[key]
			_, _ = fmt.Fprintf(w, "*%d\r\n", len(set))
			for member := range set {
				writeBulkString(w, member)
			}
		default:
			_, _ = fmt.Fprintf(w, "-ERR unknown command %s\r\n", cmd)
		}
		m.mu.Unlock()
		if err := w.Flush(); err != nil {
			return
		}
	}
}

func readRESPCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, io.ErrUnexpectedEOF
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if !strings.HasPrefix(hdr, "$") {
			return nil, io.ErrUnexpectedEOF
		}
		sz, err := strconv.Atoi(hdr[1:])
		if err != nil || sz < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:sz]))
	}
	return args, nil
}

func writeBulkString(w *bufio.Writer, s string) {
	_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
}

func newTestKeyRing(t *testing.T) *crypto.KeyRing {
	t.Helper()
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 7)
	}
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}
	return kr
}

func TestTOTPPendingInRedisAndAntiReplay(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	kr := newTestKeyRing(t)
	svc := NewService(nil, rdb, kr, &config.Config{}, nil)
	uid := uuid.New()
	ctx := context.Background()

	// 1. SetupTOTP 待绑定密钥暂存在 Redis 中（10 分钟过期），不触碰数据库
	setupResp, err := svc.setupPendingTOTPForEmail(ctx, uid, "alice@example.com")
	if err != nil {
		t.Fatalf("setupPendingTOTPForEmail: %v", err)
	}
	if setupResp.Secret == "" || !strings.HasPrefix(setupResp.URL, "otpauth://totp/") {
		t.Fatalf("unexpected setup response: %+v", setupResp)
	}
	storedEnc, err := rdb.Get(ctx, totpPendingKey(uid)).Bytes()
	if err != nil {
		t.Fatalf("expected pending secret in redis: %v", err)
	}
	decrypted, err := svc.decryptTOTPSecret(storedEnc)
	if err != nil || decrypted != setupResp.Secret {
		t.Fatalf("pending secret decrypt mismatch: got %q err=%v", decrypted, err)
	}
	if ttl, err := rdb.TTL(ctx, totpPendingKey(uid)).Result(); err != nil || ttl <= 0 {
		t.Fatalf("expected positive TTL on pending totp key, got %v err=%v", ttl, err)
	}

	// 2. 同码重放防护：同一 30 秒窗口内同码第二次使用必须拒绝
	code, err := totp.GenerateCode(setupResp.Secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	usedRecovery, err := svc.verifyTOTPWithSecret(ctx, uid, code, storedEnc)
	if err != nil || usedRecovery {
		t.Fatalf("first valid TOTP code should succeed: usedRecovery=%v err=%v", usedRecovery, err)
	}
	_, err = svc.verifyTOTPWithSecret(ctx, uid, code, storedEnc)
	if !errors.Is(err, ErrTOTPReplayed) {
		t.Fatalf("replayed TOTP code must return ErrTOTPReplayed, got %v", err)
	}
}

func TestRecoveryCodeGenerationAndNormalization(t *testing.T) {
	codes, err := generateRecoveryCodes(totpRecoveryCodeCount)
	if err != nil {
		t.Fatalf("generateRecoveryCodes: %v", err)
	}
	if len(codes) != 10 {
		t.Fatalf("expected 10 recovery codes, got %d", len(codes))
	}
	seen := make(map[string]bool)
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' {
			t.Fatalf("unexpected recovery code format: %q", c)
		}
		norm := normalizeRecoveryCode(c)
		if len(norm) != 10 {
			t.Fatalf("unexpected normalized length for %q -> %q", c, norm)
		}
		if seen[norm] {
			t.Fatalf("duplicate recovery code generated: %q", c)
		}
		seen[norm] = true
		// 大小写、连字符与空格变体必须映射到同一哈希
		variant := " " + strings.ToLower(strings.ReplaceAll(c, "-", " ")) + " "
		if crypto.SHA256Hex(normalizeRecoveryCode(variant)) != crypto.SHA256Hex(norm) {
			t.Fatalf("recovery code normalization mismatch for %q", variant)
		}
	}
}

func TestOIDCResolutionPolicyAndClaimsParsing(t *testing.T) {
	// 解析各种 email_verified JSON 形态
	claimCases := []struct {
		raw  string
		want bool
	}{
		{`{"sub":"1","email":"a@b.com","email_verified":true}`, true},
		{`{"sub":"1","email":"a@b.com","email_verified":false}`, false},
		{`{"sub":"1","email":"a@b.com","email_verified":"true"}`, true},
		{`{"sub":"1","email":"a@b.com","email_verified":"false"}`, false},
		{`{"sub":"1","email":"a@b.com"}`, false},
		{`{"sub":"1","email":"a@b.com","email_verified":null}`, false},
	}
	for _, tc := range claimCases {
		var c oidcIDTokenClaims
		if err := json.Unmarshal([]byte(tc.raw), &c); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.raw, err)
		}
		if bool(c.EmailVerified) != tc.want {
			t.Errorf("claims %s: email_verified=%v want %v", tc.raw, c.EmailVerified, tc.want)
		}
	}

	// 策略矩阵：email_verified 与 OIDC_AUTO_REGISTER
	policyCases := []struct {
		name         string
		hasIdentity  bool
		hasEmail     bool
		verified     bool
		autoRegister bool
		wantAction   oidcResolutionAction
		wantErr      error
	}{
		{"already linked identity bypasses email check", true, false, false, false, oidcActionUseIdentity, nil},
		{"existing email with unverified claim rejected", false, true, false, false, 0, ErrOIDCEmailNotVerified},
		{"existing email with unverified claim rejected even if autoRegister=true", false, true, false, true, 0, ErrOIDCEmailNotVerified},
		{"existing email with verified claim linked", false, true, true, false, oidcActionLinkExisting, nil},
		{"new email with autoRegister=false rejected", false, false, true, false, 0, ErrOIDCAutoRegisterDisabled},
		{"new email with autoRegister=true but unverified rejected", false, false, false, true, 0, ErrOIDCEmailNotVerified},
		{"new email with autoRegister=true and verified allowed", false, false, true, true, oidcActionCreateUser, nil},
	}
	for _, tc := range policyCases {
		t.Run(tc.name, func(t *testing.T) {
			act, err := decideOIDCResolution(tc.hasIdentity, tc.hasEmail, tc.verified, tc.autoRegister)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err=%v want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && act != tc.wantAction {
				t.Fatalf("action=%v want %v", act, tc.wantAction)
			}
		})
	}
}

func TestDualDimensionLoginRateLimit(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	svc := NewService(nil, rdb, newTestKeyRing(t), &config.Config{}, nil)
	ctx := context.Background()

	// 1. 同一邮箱从不同 IP 连续失败 10 次 -> 第 11 次即便换全新 IP 也必须限流
	targetEmail := "victim@example.com"
	for i := 0; i < loginEmailRateLimitMax; i++ {
		ip := fmt.Sprintf("198.51.100.%d", i+1)
		if err := svc.checkLoginRateLimit(ctx, ip, targetEmail); err != nil {
			t.Fatalf("attempt %d should not be rate limited: %v", i, err)
		}
		svc.bumpLoginFail(ctx, ip, targetEmail)
	}
	if err := svc.checkLoginRateLimit(ctx, "203.0.113.99", targetEmail); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected email rate limit on new IP, got %v", err)
	}
	// 其他未受攻击邮箱从新 IP 仍可登录
	if err := svc.checkLoginRateLimit(ctx, "203.0.113.99", "other@example.com"); err != nil {
		t.Fatalf("unrelated email should not be rate limited: %v", err)
	}
	// 成功登录清理邮箱维度计数
	svc.clearLoginEmailFail(ctx, targetEmail)
	if err := svc.checkLoginRateLimit(ctx, "203.0.113.99", targetEmail); err != nil {
		t.Fatalf("email rate limit should clear after successful login: %v", err)
	}

	// 2. 同一 IP 扫不同邮箱连续失败 15 次 -> 第 16 次即便换新邮箱也必须限流
	attackerIP := "198.51.100.250"
	for i := 0; i < loginIPRateLimitMax; i++ {
		email := fmt.Sprintf("user%d@example.com", i)
		if err := svc.checkLoginRateLimit(ctx, attackerIP, email); err != nil {
			t.Fatalf("ip attempt %d should not be rate limited: %v", i, err)
		}
		svc.bumpLoginFail(ctx, attackerIP, email)
	}
	if err := svc.checkLoginRateLimit(ctx, attackerIP, "brandnew@example.com"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected IP rate limit on new email, got %v", err)
	}
}

func TestSessionRealTimeInvalidationAndRoleSync(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	svc := NewService(nil, rdb, newTestKeyRing(t), &config.Config{}, nil)
	ctx := context.Background()

	uid := uuid.New()
	liveState := &cachedUserState{
		IsActive:    true,
		Role:        "admin",
		Email:       "admin@example.com",
		DisplayName: "Admin",
	}
	var mu sync.Mutex
	svc.userStateFetcher = func(_ context.Context, id uuid.UUID) (*cachedUserState, error) {
		mu.Lock()
		defer mu.Unlock()
		if id != uid || liveState == nil {
			return nil, nil
		}
		cp := *liveState
		return &cp, nil
	}

	u := &User{ID: uid, Email: "admin@example.com", DisplayName: "Admin", Role: "admin", IsActive: true}
	sess1, err := svc.createSession(ctx, u)
	if err != nil {
		t.Fatalf("createSession 1: %v", err)
	}
	sess2, err := svc.createSession(ctx, u)
	if err != nil {
		t.Fatalf("createSession 2: %v", err)
	}

	// 验证两个会话均有效且角色为 admin
	got1, err := svc.ValidateSession(ctx, sess1.SessionID)
	if err != nil || got1 == nil || got1.Role != "admin" {
		t.Fatalf("expected valid admin session 1, got %+v err=%v", got1, err)
	}

	// 降权为 member 并清理缓存 -> ValidateSession 与 RequireAdmin 立即反映最新角色
	mu.Lock()
	liveState.Role = "member"
	mu.Unlock()
	svc.invalidateUserStateCache(ctx, uid)

	got1, err = svc.ValidateSession(ctx, sess1.SessionID)
	if err != nil || got1 == nil || got1.Role != "member" {
		t.Fatalf("expected refreshed member role, got %+v err=%v", got1, err)
	}

	// 通过 HTTP 中间件检查 RequireAdmin 已拦截降权后的会话
	handler := svc.RequireAuth(svc.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sess1.SessionID})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after role demotion, got %d", rec.Code)
	}

	// RevokeOtherUserSessions 保留 sess1，踢掉 sess2
	revoked, err := svc.RevokeOtherUserSessions(ctx, uid, sess1.SessionID)
	if err != nil || revoked != 1 {
		t.Fatalf("expected 1 revoked other session, got %d err=%v", revoked, err)
	}
	if s2, _ := svc.ValidateSession(ctx, sess2.SessionID); s2 != nil {
		t.Fatalf("expected sess2 to be revoked")
	}
	if s1, _ := svc.ValidateSession(ctx, sess1.SessionID); s1 == nil {
		t.Fatalf("expected sess1 to remain valid")
	}

	// 禁用用户并清理缓存 -> sess1 立即失效，RequireAuth 返回 401
	mu.Lock()
	liveState.IsActive = false
	mu.Unlock()
	svc.invalidateUserStateCache(ctx, uid)

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req2.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sess1.SessionID})
	rec2 := httptest.NewRecorder()
	svc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for disabled user session, got %d", rec2.Code)
	}

	// 重新启用并创建多个会话，RevokeAllUserSessions 全部清空
	mu.Lock()
	liveState.IsActive = true
	mu.Unlock()
	s3, _ := svc.createSession(ctx, u)
	s4, _ := svc.createSession(ctx, u)
	cnt, err := svc.RevokeAllUserSessions(ctx, uid)
	if err != nil || cnt < 2 {
		t.Fatalf("expected >=2 revoked sessions, got %d err=%v", cnt, err)
	}
	if v, _ := svc.ValidateSession(ctx, s3.SessionID); v != nil {
		t.Fatalf("expected s3 revoked")
	}
	if v, _ := svc.ValidateSession(ctx, s4.SessionID); v != nil {
		t.Fatalf("expected s4 revoked")
	}
}

func TestValidatePasswordComplexity(t *testing.T) {
	if err := ValidatePassword("short7!"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("expected ErrWeakPassword for 7-char password, got %v", err)
	}
	if err := ValidatePassword("短密码测试"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("expected ErrWeakPassword for 5-rune CJK password, got %v", err)
	}
	if err := ValidatePassword("ValidPass1"); err != nil {
		t.Fatalf("expected valid 10-char password to pass, got %v", err)
	}
	if err := ValidatePassword(strings.Repeat("a", 129)); err == nil {
		t.Fatalf("expected >128 byte password to fail")
	}
}

func TestDisabledAccountPasswordCheckedBeforeActiveStatus(t *testing.T) {
	hash, err := crypto.HashPassword("CorrectPass123!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	// 错误密码针对禁用账号也必须返回 ErrInvalidCredentials，防止未授权枚举账号禁用态
	if err := verifyLoginPasswordAndActive("WrongPassword!", &hash, false); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password on disabled user must return ErrInvalidCredentials, got %v", err)
	}
	if err := verifyLoginPasswordAndActive("WrongPassword!", nil, false); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("missing hash on disabled user must return ErrInvalidCredentials, got %v", err)
	}
	// 正确密码针对禁用账号返回 ErrUserDisabled
	if err := verifyLoginPasswordAndActive("CorrectPass123!", &hash, false); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("correct password on disabled user must return ErrUserDisabled, got %v", err)
	}
	if err := verifyLoginPasswordAndActive("CorrectPass123!", &hash, true); err != nil {
		t.Fatalf("correct password on active user should pass, got %v", err)
	}
}

func TestBlocklistIPCIDRDomainCacheAnd2FAChallengeLimit(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	svc := NewService(nil, rdb, newTestKeyRing(t), &config.Config{DeploymentMode: "self_hosted"}, nil)
	ctx := context.Background()

	if totpUsedTTL != 120*time.Second {
		t.Fatalf("expected totpUsedTTL=120s to cover Skew:1 window, got %v", totpUsedTTL)
	}

	// 1. 2FA 主密码撞中限流（10 次/5m）
	for i := 0; i < login2FAChallengeLimitMax; i++ {
		if err := svc.checkAndBump2FAChallenge(ctx, "198.51.100.77", "2fa-user@example.com"); err != nil {
			t.Fatalf("2fa challenge %d should pass: %v", i+1, err)
		}
	}
	if err := svc.checkAndBump2FAChallenge(ctx, "198.51.100.77", "2fa-user@example.com"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected 11th 2FA password hit to return ErrRateLimited, got %v", err)
	}

	// 2. OIDC Pre-Account Takeover 判定
	now := time.Now().UTC()
	if !shouldReclaimUnverifiedAccountForOIDC(nil, false) {
		t.Fatal("unverified local account without existing OIDC identity must be reclaimed")
	}
	if shouldReclaimUnverifiedAccountForOIDC(&now, false) || shouldReclaimUnverifiedAccountForOIDC(nil, true) {
		t.Fatal("verified account or already OIDC-linked account must not wipe credentials")
	}

	// 3. 动态封禁墙 IP/CIDR/邮箱域名与 /0 误封拦截
	if _, err := svc.AddBlocklistEntry(ctx, AddBlocklistInput{BlockType: BlockTypeIP, Target: "0.0.0.0/0"}); !errors.Is(err, ErrInvalidBlockTarget) {
		t.Fatalf("expected /0 CIDR to be rejected, got %v", err)
	}
	cidrEnt, err := svc.AddBlocklistEntry(ctx, AddBlocklistInput{
		BlockType: BlockTypeIP,
		Target:    "203.0.113.0/24",
		Reason:    "scanner subnet",
	})
	if err != nil {
		t.Fatalf("AddBlocklistEntry CIDR: %v", err)
	}
	domEnt, err := svc.AddBlocklistEntry(ctx, AddBlocklistInput{
		BlockType: BlockTypeEmailDomain,
		Target:    "@TempMail.Example.org",
		Reason:    "disposable email",
	})
	if err != nil {
		t.Fatalf("AddBlocklistEntry domain: %v", err)
	}

	if err := svc.CheckIPBlocked(ctx, "203.0.113.42"); !errors.Is(err, ErrIPBlocked) {
		t.Fatalf("expected CIDR match to return ErrIPBlocked, got %v", err)
	}
	if err := svc.CheckIPBlocked(ctx, "198.51.100.1"); err != nil {
		t.Fatalf("expected clean IP to pass, got %v", err)
	}
	if err := svc.CheckEmailDomainBlocked(ctx, "bot@sub.tempmail.example.org"); !errors.Is(err, ErrEmailDomainBlocked) {
		t.Fatalf("expected subdomain of blocked email domain to be rejected, got %v", err)
	}
	if err := svc.RemoveBlocklistEntry(ctx, cidrEnt.ID); err != nil {
		t.Fatalf("RemoveBlocklistEntry: %v", err)
	}
	if err := svc.CheckIPBlocked(ctx, "203.0.113.42"); err != nil {
		t.Fatalf("expected removed CIDR block to take effect immediately, got %v", err)
	}
	_ = svc.RemoveBlocklistEntry(ctx, domEnt.ID)

	// 4. 标准动作枚举与高危告警触发回调
	actions, err := svc.ListAuditActions(ctx)
	if err != nil || len(actions) < 20 {
		t.Fatalf("unexpected ListAuditActions: len=%d err=%v", len(actions), err)
	}
	alerted := make(chan string, 2)
	svc.SetAlertObserver(func(_ context.Context, evt AuditEvent) {
		alerted <- evt.Action
	})
	svc.RecordAudit(ctx, AuditEvent{
		Action:    "security.ssrf.blocked",
		IPAddress: "198.51.100.88",
		Status:    "failure",
	})
	select {
	case got := <-alerted:
		if got != "security.ssrf.blocked" {
			t.Fatalf("unexpected alert action %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("expected high-risk audit event to trigger alert observer")
	}
}

func TestOIDCAccountResolutionHardeningAndCompleteOIDCTOTP(t *testing.T) {
	now := time.Now().UTC()

	// 1. AllowAutoRegister=false 时拒绝未验证预建账号首次激活
	if _, err := evaluateOIDCAccountResolution(oidcAccountResolutionInput{
		HasIdentity:             false,
		HasExistingEmail:        true,
		IdPEmailVerified:        true,
		ExistingEmailVerifiedAt: nil,
		AllowAutoRegister:       false,
	}); !errors.Is(err, ErrOIDCAutoRegisterDisabled) {
		t.Fatalf("expected unverified pre-built account rejected when AllowAutoRegister=false, got %v", err)
	}

	// 2. EmergencyReadOnly=true 时拒绝新注册
	if _, err := evaluateOIDCAccountResolution(oidcAccountResolutionInput{
		HasIdentity:       false,
		HasExistingEmail:  false,
		IdPEmailVerified:  true,
		AllowAutoRegister: true,
		EmergencyReadOnly: true,
	}); !errors.Is(err, ErrEmergencyReadOnly) {
		t.Fatalf("expected ErrEmergencyReadOnly on new registration during read-only mode, got %v", err)
	}

	// 3. 已验证本地密码账号：匿名回调拒绝静默合并，同一账号已登录会话允许显式绑定
	if _, err := evaluateOIDCAccountResolution(oidcAccountResolutionInput{
		HasIdentity:             false,
		HasExistingEmail:        true,
		IdPEmailVerified:        true,
		ExistingEmailVerifiedAt: &now,
		ExistingHasPassword:     true,
		SameUserLoggedIn:        false,
		AllowAutoRegister:       true,
	}); !errors.Is(err, ErrOIDCLinkRequiresLogin) {
		t.Fatalf("expected anonymous OIDC merge onto password account to return ErrOIDCLinkRequiresLogin, got %v", err)
	}
	if act, err := evaluateOIDCAccountResolution(oidcAccountResolutionInput{
		HasIdentity:             false,
		HasExistingEmail:        true,
		IdPEmailVerified:        true,
		ExistingEmailVerifiedAt: &now,
		ExistingHasPassword:     true,
		SameUserLoggedIn:        true,
		AllowAutoRegister:       false,
	}); err != nil || act != oidcActionLinkExisting {
		t.Fatalf("expected logged-in same user to link OIDC identity, got act=%v err=%v", act, err)
	}

	// 4. CompleteOIDCTOTP 一次性挑战令牌 + 旧会话轮换 + OIDC IP 20/min 限流
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	kr := newTestKeyRing(t)
	svc := NewService(nil, rdb, kr, &config.Config{}, nil)
	ctx := context.Background()
	uid := uuid.New()

	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Bryfo", AccountName: "sso@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	totpEnc, err := svc.encryptTOTPSecret(key.Secret())
	if err != nil {
		t.Fatal(err)
	}
	svc.stepUpCredsFetcher = func(_ context.Context, targetID uuid.UUID) (string, bool, []byte, error) {
		if targetID == uid {
			return "", true, totpEnc, nil
		}
		return "", false, nil, ErrUserNotFound
	}
	svc.userStateFetcher = func(_ context.Context, targetID uuid.UUID) (*cachedUserState, error) {
		if targetID == uid {
			return &cachedUserState{IsActive: true, Role: "admin", Email: "sso@example.com", DisplayName: "SSO"}, nil
		}
		return nil, nil
	}

	oldSess, err := svc.createSession(ctx, &User{ID: uid, Email: "sso@example.com", Role: "admin", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	chal, err := svc.issueOIDCTOTPChallenge(ctx, uid, oldSess.SessionID)
	if err != nil || chal == "" {
		t.Fatalf("issueOIDCTOTPChallenge: %v", err)
	}
	if gotUID, err := rdb.Get(ctx, "oidc_totp:"+chal).Result(); err != nil || gotUID != uid.String() {
		t.Fatalf("expected redis oidc_totp:<token> -> %s, got %q err=%v", uid, gotUID, err)
	}

	code, err := totp.GenerateCode(key.Secret(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	newSess, user, err := svc.CompleteOIDCTOTP(ctx, chal, code, "198.51.100.88", "TestUA")
	if err != nil || newSess == nil || user == nil || newSess.LoginMethod != "oidc" {
		t.Fatalf("CompleteOIDCTOTP failed: sess=%+v user=%+v err=%v", newSess, user, err)
	}
	// 旧会话必须已被自动吊销防孤儿会话
	if oldLoaded, _ := svc.ValidateSession(ctx, oldSess.SessionID); oldLoaded != nil {
		t.Fatal("expected previous session to be revoked on CompleteOIDCTOTP rotation")
	}
	// 同一 challengeToken 重放必须失败
	nextCode, _ := totp.GenerateCode(key.Secret(), time.Now().Add(30*time.Second))
	if _, _, err := svc.CompleteOIDCTOTP(ctx, chal, nextCode, "198.51.100.88", "TestUA"); !errors.Is(err, ErrOIDCTOTPChallengeInvalid) {
		t.Fatalf("expected replayed challenge token to fail with ErrOIDCTOTPChallengeInvalid, got %v", err)
	}

	// CheckOIDCRateLimit: 20 次/分钟
	for i := 0; i < oidcIPRateLimitMax; i++ {
		if err := svc.CheckOIDCRateLimit(ctx, "203.0.113.200"); err != nil {
			t.Fatalf("CheckOIDCRateLimit %d failed: %v", i+1, err)
		}
	}
	if err := svc.CheckOIDCRateLimit(ctx, "203.0.113.200"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected 21st CheckOIDCRateLimit call to return ErrRateLimited, got %v", err)
	}

	// 5. Invite-registered / admin-created accounts with email_verified_at=nil + password or TOTP must NEVER be auto-wiped
	for _, tc := range []oidcAccountResolutionInput{
		{HasExistingEmail: true, IdPEmailVerified: true, ExistingEmailVerifiedAt: nil, ExistingHasPassword: true, AllowAutoRegister: true},
		{HasExistingEmail: true, IdPEmailVerified: true, ExistingEmailVerifiedAt: nil, ExistingTOTPEnabled: true, AllowAutoRegister: true},
		{HasExistingEmail: true, IdPEmailVerified: true, ExistingEmailVerifiedAt: nil, ExistingHasSessions: true, AllowAutoRegister: true},
	} {
		if _, err := evaluateOIDCAccountResolution(tc); !errors.Is(err, ErrOIDCLinkRequiresLogin) {
			t.Fatalf("expected ErrOIDCLinkRequiresLogin when ExistingEmailVerifiedAt=nil has credentials/sessions (%+v), got %v", tc, err)
		}
	}

	// 6. RegenerateRecoveryCodes after inline Step-Up must honor HasValidSessionStepUp without ErrTOTPReplayed
	stepSess, err := svc.createSession(ctx, &User{ID: uid, Email: "sso@example.com", Role: "admin", IsActive: true})
	if err != nil {
		t.Fatalf("createSession for step-up regen: %v", err)
	}
	stepCode, err := totp.GenerateCode(key.Secret(), time.Now().Add(-30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	stepCtx := WithSession(WithStepUpClientIP(ctx, "198.51.100.88"), stepSess)
	stepTok, _, err := svc.VerifyStepUp(stepCtx, uid, "", stepCode)
	if err != nil || stepTok == "" {
		t.Fatalf("VerifyStepUp failed: tok=%q err=%v", stepTok, err)
	}
	stepVerifiedCtx := WithStepUpVerified(stepCtx)
	regenCodes, err := svc.RegenerateRecoveryCodesVerified(stepVerifiedCtx, uid, "", stepCode, "198.51.100.88")
	if err != nil || len(regenCodes) != totpRecoveryCodeCount {
		t.Fatalf("expected RegenerateRecoveryCodesVerified with valid Step-Up to succeed even when same totpCode passed, got len=%d err=%v", len(regenCodes), err)
	}

	// 7. OIDC Login CSRF browser-binding cookie check rejects missing/mismatched cookie
	rawState, _ := json.Marshal(oidcState{
		Verifier:    "pkce-verifier",
		Nonce:       "nonce-123",
		BindingHash: crypto.SHA256Hex("browser-secret-cookie"),
	})
	_ = rdb.Set(ctx, "oidc:state:st1", rawState, time.Minute).Err()
	if _, err := svc.CompleteOIDCWithOptions(ctx, "code-1", "st1", "198.51.100.99", "UA", OIDCCompleteOptions{
		RequireStateCookie: true,
		StateCookieValue:   "attacker-wrong-cookie",
	}); !errors.Is(err, ErrOIDCStateMismatch) {
		t.Fatalf("expected ErrOIDCStateMismatch on mismatched OIDC state cookie, got %v", err)
	}
}

func TestNormalizeDisplayName(t *testing.T) {
	got, err := NormalizeDisplayName("  Alex Chen  ")
	if err != nil || got != "Alex Chen" {
		t.Fatalf("expected trimmed display name, got %q err=%v", got, err)
	}
	empty, err := NormalizeDisplayName("   ")
	if err != nil || empty != "" {
		t.Fatalf("expected empty display name allowed, got %q err=%v", empty, err)
	}
	if _, err := NormalizeDisplayName("bad\nname"); !errors.Is(err, ErrInvalidDisplayName) {
		t.Fatalf("expected ErrInvalidDisplayName for control chars, got %v", err)
	}
	longName := strings.Repeat("明", 65)
	if _, err := NormalizeDisplayName(longName); !errors.Is(err, ErrInvalidDisplayName) {
		t.Fatalf("expected ErrInvalidDisplayName for >64 runes, got %v", err)
	}
}
