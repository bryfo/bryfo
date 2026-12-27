package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"bryfo/internal/crypto"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	StepUpHeaderName         = "X-Bryfo-Step-Up"
	StepUpTokenTTL           = 10 * time.Minute
	stepUpFailLimitMax       = 5
	stepUpFailWindow         = 15 * time.Minute
	oidcFreshStepUpMaxWindow = 5 * time.Minute
	maxMemStepUpEntries      = 2048
)

var (
	memStepUpMu       sync.Mutex
	memStepUpTokens   = make(map[string]time.Time)
	memUserStepUpKeys = make(map[uuid.UUID]map[string]struct{})
	memSessStepUpKeys = make(map[string]map[string]struct{})
)

type stepUpClientIPCtxKey struct{}
type stepUpVerifiedCtxKey struct{}

// WithStepUpVerified 标记当前请求上下文已完成 Step-Up 二次认证校验。
func WithStepUpVerified(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, stepUpVerifiedCtxKey{}, true)
}

// StepUpVerifiedFromContext 读取当前上下文是否已标记通过 Step-Up 校验。
func StepUpVerifiedFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(stepUpVerifiedCtxKey{}).(bool)
	return v
}

func sweepMemStepUpLocked(now time.Time) {
	if len(memStepUpTokens) < maxMemStepUpEntries {
		return
	}
	for k, exp := range memStepUpTokens {
		if !now.Before(exp) {
			delete(memStepUpTokens, k)
		}
	}
	for uid, set := range memUserStepUpKeys {
		for k := range set {
			if _, ok := memStepUpTokens[k]; !ok {
				delete(set, k)
			}
		}
		if len(set) == 0 {
			delete(memUserStepUpKeys, uid)
		}
	}
	for sh, set := range memSessStepUpKeys {
		for k := range set {
			if _, ok := memStepUpTokens[k]; !ok {
				delete(set, k)
			}
		}
		if len(set) == 0 {
			delete(memSessStepUpKeys, sh)
		}
	}
}

// WithStepUpClientIP 将客户端 IP 注入 context，供不直接传 clientIP 的 VerifyStepUp 调用实施限流。
func WithStepUpClientIP(ctx context.Context, clientIP string) context.Context {
	ip := strings.TrimSpace(clientIP)
	if ip == "" {
		return ctx
	}
	return context.WithValue(ctx, stepUpClientIPCtxKey{}, ip)
}

func stepUpClientIPFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	ip, _ := ctx.Value(stepUpClientIPCtxKey{}).(string)
	return strings.TrimSpace(ip)
}

func sessionIDForStepUpContext(ctx context.Context, userID uuid.UUID) string {
	sess := SessionFromContext(ctx)
	if sess != nil && sess.UserID == userID {
		return strings.TrimSpace(sess.SessionID)
	}
	return ""
}

func hashStepUpToken(userID uuid.UUID, rawToken string) string {
	sum := sha256.Sum256([]byte(userID.String() + ":" + strings.TrimSpace(rawToken)))
	return hex.EncodeToString(sum[:])
}

func hashStepUpTokenWithSession(userID uuid.UUID, sessionID, rawToken string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return hashStepUpToken(userID, rawToken)
	}
	sum := sha256.Sum256([]byte(userID.String() + ":" + HashSessionID(sid) + ":" + strings.TrimSpace(rawToken)))
	return hex.EncodeToString(sum[:])
}

func stepUpFailKey(userID uuid.UUID, clientIP string) string {
	return "stepup_fail:" + userID.String() + ":" + strings.TrimSpace(clientIP)
}

func userStepUpSetKey(userID uuid.UUID) string {
	return "user_stepup:" + userID.String()
}

func sessionStepUpSetKey(sessionID string) string {
	return "sess_stepup:" + HashSessionID(sessionID)
}

// VerifyStepUp 通过重新验证管理员密码或 TOTP 动态码签发 10 分钟有效的会话绑定 Step-Up 令牌。
func (s *Service) VerifyStepUp(ctx context.Context, userID uuid.UUID, password, totpCode string) (string, int, error) {
	return s.VerifyStepUpWithIP(ctx, userID, password, totpCode, ClientIPFromContext(ctx))
}

// VerifyStepUpWithIP 带客户端 IP 维度的 Step-Up 二次认证（自动从 Context 提取当前 SessionID 进行会话绑定）。
func (s *Service) VerifyStepUpWithIP(ctx context.Context, userID uuid.UUID, password, totpCode, clientIP string) (string, int, error) {
	return s.VerifyStepUpForSession(ctx, userID, sessionIDForStepUpContext(ctx, userID), password, totpCode, clientIP)
}

// VerifyStepUpForSession 显式绑定指定 sessionID 的 Step-Up 认证：
// 1) 当 totp_enabled == true 时，强制要求校验有效 totp_code（含一次性恢复码并记录审计），严禁仅凭密码绕过 2FA；
// 2) 当 !totp_enabled 时，允许有效本地密码校验通过 或 近 5 分钟内新登录的 OIDC 会话免密签发 Step-Up（消除混合管理员死锁）。
func (s *Service) VerifyStepUpForSession(ctx context.Context, userID uuid.UUID, sessionID, password, totpCode, clientIP string) (string, int, error) {
	if userID == uuid.Nil {
		return "", 0, ErrInvalidCredentials
	}
	sessionID = strings.TrimSpace(sessionID)
	if strings.TrimSpace(clientIP) == "" {
		clientIP = ClientIPFromContext(ctx)
	}
	failKey := stepUpFailKey(userID, clientIP)
	if s.rateGetCount(ctx, failKey) >= stepUpFailLimitMax {
		return "", 0, ErrRateLimited
	}

	var (
		userEmail   string
		passHash    string
		totpEnabled bool
		totpEnc     []byte
		err         error
	)
	if s.stepUpCredsFetcher != nil {
		passHash, totpEnabled, totpEnc, err = s.stepUpCredsFetcher(ctx, userID)
	} else {
		cdb := s.coreDB()
		if cdb == nil {
			return "", 0, fmt.Errorf("auth.VerifyStepUp: database unavailable")
		}
		err = cdb.QueryRow(ctx, `
			SELECT email, COALESCE(password_hash, ''), totp_enabled, totp_secret_enc
			FROM users
			WHERE id = $1 AND is_active = TRUE
		`, userID).Scan(&userEmail, &passHash, &totpEnabled, &totpEnc)
	}
	if err != nil {
		return "", 0, ErrInvalidCredentials
	}
	passHash = strings.TrimSpace(passHash)
	password = strings.TrimSpace(password)
	totpCode = strings.TrimSpace(totpCode)

	verified := false
	var stepErr error

	switch {
	case totpEnabled:
		// 开启 2FA 的用户：无论是否提交密码，必须提供有效 TOTP 或一次性恢复码，严禁仅凭密码绕过 2FA！
		if password != "" && passHash != "" {
			if ok, _ := crypto.VerifyPassword(password, passHash); !ok {
				stepErr = ErrInvalidCredentials
				break
			}
		}
		if totpCode == "" {
			stepErr = ErrTOTPRequired
			break
		}
		if usedRecovery, tErr := s.verifyTOTPWithSecret(ctx, userID, totpCode, totpEnc); tErr == nil {
			verified = true
			if usedRecovery {
				s.recordRecoveryCodeUsedAudit(ctx, userID, userEmail, clientIP, "step_up")
			}
		} else {
			stepErr = tErr
		}

	default:
		// !totpEnabled：(有密码且输入正确密码) 或 (未输入密码且当前处于近 5 分钟内新建立的 OIDC 会话) 任一成立即可签发 Step-Up
		if passHash != "" && password != "" {
			if ok, _ := crypto.VerifyPassword(password, passHash); ok {
				verified = true
			} else {
				stepErr = ErrInvalidCredentials
			}
		} else if password == "" && s.isFreshOIDCSession(ctx, userID, sessionID) {
			verified = true
		} else if password == "" && passHash == "" && s.isLocalBootSession(ctx, userID, sessionID) {
			verified = true
		} else if password == "" && (passHash == "" || s.isOIDCSession(ctx, userID, sessionID)) {
			stepErr = ErrStepUpReauthRequired
		} else {
			stepErr = ErrInvalidCredentials
		}
	}

	if !verified {
		if !(errors.Is(stepErr, ErrStepUpReauthRequired) && password == "" && totpCode == "") {
			s.rateIncr(ctx, failKey, stepUpFailWindow)
		}
		if errors.Is(stepErr, ErrTOTPReplayed) {
			return "", 0, ErrTOTPReplayed
		}
		if errors.Is(stepErr, ErrTOTPRequired) {
			return "", 0, ErrTOTPRequired
		}
		if errors.Is(stepErr, ErrStepUpReauthRequired) {
			return "", 0, ErrStepUpReauthRequired
		}
		return "", 0, ErrInvalidCredentials
	}

	s.rateDel(ctx, failKey)
	return s.mintStepUpToken(ctx, userID, sessionID)
}

func (s *Service) mintStepUpToken(ctx context.Context, userID uuid.UUID, sessionID string) (string, int, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", 0, err
	}
	token := hex.EncodeToString(raw[:])
	key := "stepup:" + hashStepUpTokenWithSession(userID, sessionID, token)

	storedInRedis := false
	if s.rdb != nil {
		setKey := userStepUpSetKey(userID)
		pipe := s.rdb.Pipeline()
		pipe.Set(ctx, key, "1", StepUpTokenTTL)
		pipe.SAdd(ctx, setKey, key)
		pipe.Expire(ctx, setKey, StepUpTokenTTL)
		if sessionID != "" {
			sSetKey := sessionStepUpSetKey(sessionID)
			pipe.SAdd(ctx, sSetKey, key)
			pipe.Expire(ctx, sSetKey, StepUpTokenTTL)
		}
		if _, err := pipe.Exec(ctx); err == nil {
			storedInRedis = true
		}
	}
	if !storedInRedis {
		now := time.Now()
		memStepUpMu.Lock()
		sweepMemStepUpLocked(now)
		memStepUpTokens[key] = now.Add(StepUpTokenTTL)
		if memUserStepUpKeys[userID] == nil {
			memUserStepUpKeys[userID] = make(map[string]struct{})
		}
		memUserStepUpKeys[userID][key] = struct{}{}
		if sessionID != "" {
			sh := HashSessionID(sessionID)
			if memSessStepUpKeys[sh] == nil {
				memSessStepUpKeys[sh] = make(map[string]struct{})
			}
			memSessStepUpKeys[sh][key] = struct{}{}
		}
		memStepUpMu.Unlock()
	}
	return token, int(StepUpTokenTTL.Seconds()), nil
}

func (s *Service) loadStepUpSession(ctx context.Context, userID uuid.UUID, sessionID string) *SessionData {
	if ctxSess := SessionFromContext(ctx); ctxSess != nil && ctxSess.UserID == userID {
		return ctxSess
	}
	if sessionID != "" {
		if s.rdb != nil {
			if raw, err := s.rdb.Get(ctx, sessionKey(sessionID)).Bytes(); err == nil {
				var loaded SessionData
				if json.Unmarshal(raw, &loaded) == nil && loaded.UserID == userID {
					return &loaded
				}
			}
		} else if loaded := s.loadLocalSession(sessionID); loaded != nil && loaded.UserID == userID {
			return loaded
		}
	}
	return nil
}

func (s *Service) isLocalBootSession(ctx context.Context, userID uuid.UUID, sessionID string) bool {
	if s == nil || s.cfg == nil || s.cfg.DeploymentMode != "local" {
		return false
	}
	sess := s.loadStepUpSession(ctx, userID, sessionID)
	return sess != nil && strings.EqualFold(sess.LoginMethod, "local_boot")
}

func (s *Service) isOIDCSession(ctx context.Context, userID uuid.UUID, sessionID string) bool {
	sess := s.loadStepUpSession(ctx, userID, sessionID)
	return sess != nil && strings.EqualFold(sess.LoginMethod, "oidc")
}

func (s *Service) isFreshOIDCSession(ctx context.Context, userID uuid.UUID, sessionID string) bool {
	sess := s.loadStepUpSession(ctx, userID, sessionID)
	if sess == nil || sess.CreatedAt.IsZero() {
		return false
	}
	age := time.Since(sess.CreatedAt)
	if age < -time.Minute || age > oidcFreshStepUpMaxWindow {
		return false
	}
	if strings.EqualFold(sess.LoginMethod, "oidc") {
		return true
	}
	if sess.LoginMethod != "" {
		return false
	}
	if s.db != nil {
		var hasOIDC bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_identities WHERE user_id = $1)`, userID).Scan(&hasOIDC); err == nil {
			return hasOIDC
		}
	}
	return false
}

// HasValidSessionStepUp 检查当前请求绑定的会话是否已持有未过期的 Step-Up 认证状态。
func (s *Service) HasValidSessionStepUp(ctx context.Context, userID uuid.UUID) bool {
	if userID == uuid.Nil {
		return false
	}
	if StepUpVerifiedFromContext(ctx) {
		return true
	}
	sessionID := sessionIDForStepUpContext(ctx, userID)
	if sessionID == "" {
		return false
	}
	sh := HashSessionID(sessionID)
	if s != nil && s.rdb != nil {
		sSetKey := "sess_stepup:" + sh
		keys, err := s.rdb.SMembers(ctx, sSetKey).Result()
		if err == nil && len(keys) > 0 {
			for _, k := range keys {
				if k == "" {
					continue
				}
				if n, eErr := s.rdb.Exists(ctx, k).Result(); eErr == nil && n > 0 {
					return true
				}
			}
		}
	}
	now := time.Now()
	memStepUpMu.Lock()
	defer memStepUpMu.Unlock()
	if keys, ok := memSessStepUpKeys[sh]; ok {
		for k := range keys {
			if exp, exists := memStepUpTokens[k]; exists && now.Before(exp) {
				return true
			}
		}
	}
	return false
}

// ValidateStepUpToken 校验请求头 X-Bryfo-Step-Up 是否有效（自动绑定当前 SessionID）。
func (s *Service) ValidateStepUpToken(ctx context.Context, userID uuid.UUID, rawToken string) bool {
	return s.ValidateStepUpTokenForSession(ctx, userID, sessionIDForStepUpContext(ctx, userID), rawToken)
}

// ValidateStepUpTokenForSession 校验与特定 sessionID 绑定的 Step-Up 令牌。
func (s *Service) ValidateStepUpTokenForSession(ctx context.Context, userID uuid.UUID, sessionID, rawToken string) bool {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" || userID == uuid.Nil {
		return false
	}
	key := "stepup:" + hashStepUpTokenWithSession(userID, sessionID, rawToken)
	if s.rdb != nil {
		n, err := s.rdb.Exists(ctx, key).Result()
		if err == nil {
			return n > 0
		}
	}
	memStepUpMu.Lock()
	exp, ok := memStepUpTokens[key]
	if ok && time.Now().After(exp) {
		delete(memStepUpTokens, key)
		if userKeys, exists := memUserStepUpKeys[userID]; exists {
			delete(userKeys, key)
		}
		if sessionID != "" {
			if sk, exists := memSessStepUpKeys[HashSessionID(sessionID)]; exists {
				delete(sk, key)
			}
		}
		ok = false
	}
	memStepUpMu.Unlock()
	return ok
}

// RevokeSessionStepUpTokens 吊销单个会话（按原始 sid 或其 SHA-256 哈希）关联的全部 Step-Up 令牌。
func (s *Service) RevokeSessionStepUpTokens(ctx context.Context, userID uuid.UUID, sessionID string) error {
	return s.revokeStepUpBySessionHash(ctx, userID, HashSessionID(sessionID))
}

func (s *Service) revokeStepUpBySessionHash(ctx context.Context, userID uuid.UUID, sessionHash string) error {
	sessionHash = strings.TrimSpace(sessionHash)
	if sessionHash == "" {
		return nil
	}
	memStepUpMu.Lock()
	if keys, ok := memSessStepUpKeys[sessionHash]; ok {
		for k := range keys {
			delete(memStepUpTokens, k)
			if userID != uuid.Nil {
				if uks, exists := memUserStepUpKeys[userID]; exists {
					delete(uks, k)
				}
			}
		}
		delete(memSessStepUpKeys, sessionHash)
	}
	memStepUpMu.Unlock()

	if s == nil || s.rdb == nil {
		return nil
	}
	sSetKey := "sess_stepup:" + sessionHash
	keys, err := s.rdb.SMembers(ctx, sSetKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	pipe := s.rdb.Pipeline()
	for _, k := range keys {
		if k != "" {
			pipe.Del(ctx, k)
			if userID != uuid.Nil {
				pipe.SRem(ctx, userStepUpSetKey(userID), k)
			}
		}
	}
	pipe.Del(ctx, sSetKey)
	_, err = pipe.Exec(ctx)
	return err
}

// RevokeStepUpTokens 吊销指定用户的全部 Step-Up 令牌（改密/角色变更/重置密码/强制下线联动）。
func (s *Service) RevokeStepUpTokens(ctx context.Context, userID uuid.UUID) error {
	if userID == uuid.Nil {
		return nil
	}
	memStepUpMu.Lock()
	if keys, ok := memUserStepUpKeys[userID]; ok {
		for k := range keys {
			delete(memStepUpTokens, k)
		}
		delete(memUserStepUpKeys, userID)
	}
	memStepUpMu.Unlock()

	if s == nil || s.rdb == nil {
		return nil
	}
	setKey := userStepUpSetKey(userID)
	keys, err := s.rdb.SMembers(ctx, setKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("auth.RevokeStepUpTokens: smembers: %w", err)
	}
	pipe := s.rdb.Pipeline()
	for _, k := range keys {
		if k != "" {
			pipe.Del(ctx, k)
		}
	}
	pipe.Del(ctx, setKey)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("auth.RevokeStepUpTokens: exec: %w", err)
	}
	return nil
}
