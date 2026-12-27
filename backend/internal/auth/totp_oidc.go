package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bryfo/internal/crypto"
	"bryfo/internal/dbx"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

const (
	totpPendingTTL        = 10 * time.Minute
	totpUsedTTL           = 120 * time.Second // 覆盖 Skew: 1 的 90s 有效窗口并留余量防重放
	totpRecoveryCodeCount = 10
	desktopOIDCTicketTTL  = 60 * time.Second
)

type TOTPSetupResponse struct {
	Secret string `json:"secret"`
	URL    string `json:"otpauth_url"`
}

type AuthProvidersInfo struct {
	OIDCEnabled      bool   `json:"oidc_enabled"`
	OIDCProviderName string `json:"oidc_provider_name"`
}

type APIToken struct {
	ID                 uuid.UUID   `json:"id"`
	Name               string      `json:"name"`
	TokenPrefix        string      `json:"token_prefix"`
	Scope              string      `json:"scope"`
	AllowedAccountIDs  []uuid.UUID `json:"allowed_account_ids,omitempty"`
	ApplyPrivacyFilter bool        `json:"apply_privacy_filter"`
	CreatedIP          string      `json:"created_ip"`
	LastUsedIP         string      `json:"last_used_ip"`
	LastUsedUA         string      `json:"last_used_ua"`
	LastUsedAt         *time.Time  `json:"last_used_at,omitempty"`
	ExpiresAt          *time.Time  `json:"expires_at,omitempty"`
	RevokedAt          *time.Time  `json:"revoked_at,omitempty"`
	CreatedAt          time.Time   `json:"created_at"`
}

type TokenIdentity struct {
	TokenID            uuid.UUID
	UserID             uuid.UUID
	Scope              string
	AllowedAccountIDs  []uuid.UUID
	ApplyPrivacyFilter bool
}

// oidcBool 兼容部分 IdP 返回布尔或字符串形式 email_verified 声明；缺失或非 true 一律视为 false。
type oidcBool bool

func (b *oidcBool) UnmarshalJSON(data []byte) error {
	var bv bool
	if err := json.Unmarshal(data, &bv); err == nil {
		*b = oidcBool(bv)
		return nil
	}
	var sv string
	if err := json.Unmarshal(data, &sv); err == nil {
		*b = oidcBool(strings.EqualFold(strings.TrimSpace(sv), "true"))
		return nil
	}
	*b = false
	return nil
}

type oidcIDTokenClaims struct {
	Subject       string   `json:"sub"`
	Email         string   `json:"email"`
	EmailVerified oidcBool `json:"email_verified"`
	Name          string   `json:"name"`
}

type oidcResolutionAction int

const (
	oidcActionUseIdentity oidcResolutionAction = iota
	oidcActionLinkExisting
	oidcActionCreateUser
)

// OIDCCompleteOptions 控制 OIDC 回调的动态站点策略、浏览器同源状态 Cookie 绑定与当前会话上下文。
type OIDCCompleteOptions struct {
	AllowAutoRegister  bool
	EmergencyReadOnly  bool
	CurrentSessionSID  string
	StateCookieValue   string
	RequireStateCookie bool
}

// OIDCCompleteResult 表示 OIDC 回调处理结果：未启用 TOTP 时直接返回 Session，启用 TOTP 时返回一次性 ChallengeToken 要求二次验证；
// 当桌面模式发起 OIDC 时，返回 60s 一次性 DesktopTicket 由桌面端在隔离 WebView 内以 PKCE 换取 Session Cookie。
type OIDCCompleteResult struct {
	Session        *SessionData `json:"session,omitempty"`
	User           *User        `json:"user,omitempty"`
	TOTPRequired   bool         `json:"totp_required"`
	ChallengeToken string       `json:"challenge_token,omitempty"`
	DesktopMode    bool         `json:"desktop_mode,omitempty"`
	DesktopTicket  string       `json:"desktop_ticket,omitempty"`
}

type desktopOIDCTicket struct {
	UserID        uuid.UUID `json:"user_id"`
	CodeChallenge string    `json:"code_challenge"`
	TOTPRequired  bool      `json:"totp_required"`
}

// decideOIDCResolution 决定 OIDC 回调用户的绑定/建号策略（强校验 email_verified 与 OIDCAutoRegister）。
func decideOIDCResolution(hasIdentity, hasExistingEmail, emailVerified, autoRegister bool) (oidcResolutionAction, error) {
	if hasIdentity {
		return oidcActionUseIdentity, nil
	}
	if hasExistingEmail {
		if !emailVerified {
			return 0, ErrOIDCEmailNotVerified
		}
		return oidcActionLinkExisting, nil
	}
	if !autoRegister {
		return 0, ErrOIDCAutoRegisterDisabled
	}
	if !emailVerified {
		return 0, ErrOIDCEmailNotVerified
	}
	return oidcActionCreateUser, nil
}

type oidcAccountResolutionInput struct {
	HasIdentity             bool
	HasExistingEmail        bool
	IdPEmailVerified        bool
	ExistingEmailVerifiedAt *time.Time
	ExistingHasPassword     bool
	ExistingTOTPEnabled     bool
	ExistingHasSessions     bool
	ExistingRole            string
	SameUserLoggedIn        bool
	AllowAutoRegister       bool
	EmergencyReadOnly       bool
}

func evaluateOIDCAccountResolution(in oidcAccountResolutionInput) (oidcResolutionAction, error) {
	if in.HasIdentity {
		return oidcActionUseIdentity, nil
	}
	if in.HasExistingEmail {
		if !in.IdPEmailVerified {
			return 0, ErrOIDCEmailNotVerified
		}
		// Never silently link or wipe credentials on any existing account that has a local password,
		// enabled TOTP 2FA, or prior login session history (e.g., invite-registered or admin-created users),
		// even if email_verified_at is NULL.
		if (in.ExistingHasPassword || in.ExistingTOTPEnabled || in.ExistingHasSessions) && !in.SameUserLoggedIn {
			return 0, ErrOIDCLinkRequiresLogin
		}
		if in.ExistingEmailVerifiedAt == nil && !in.SameUserLoggedIn {
			if in.EmergencyReadOnly {
				return 0, ErrEmergencyReadOnly
			}
			if !in.AllowAutoRegister {
				return 0, ErrOIDCAutoRegisterDisabled
			}
			return oidcActionLinkExisting, nil
		}
		if in.EmergencyReadOnly && in.ExistingRole != "admin" {
			return 0, ErrEmergencyReadOnly
		}
		return oidcActionLinkExisting, nil
	}
	if in.EmergencyReadOnly {
		return 0, ErrEmergencyReadOnly
	}
	if !in.AllowAutoRegister {
		return 0, ErrOIDCAutoRegisterDisabled
	}
	if !in.IdPEmailVerified {
		return 0, ErrOIDCEmailNotVerified
	}
	return oidcActionCreateUser, nil
}

// shouldReclaimUnverifiedAccountForOIDC 判断同邮箱本地账号是否属于未验证邮箱且无既有 OIDC 绑定的预注册抢注态。
func shouldReclaimUnverifiedAccountForOIDC(emailVerifiedAt *time.Time, hasExistingOIDCSub bool) bool {
	return emailVerifiedAt == nil && !hasExistingOIDCSub
}

func totpPendingKey(userID uuid.UUID) string {
	return "totp:pending:" + userID.String()
}

func totpUsedKey(userID uuid.UUID, code string) string {
	return "totp:used:" + userID.String() + ":" + code
}

func normalizeRecoveryCode(code string) string {
	s := strings.TrimSpace(code)
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	return strings.ToUpper(s)
}

func generateRecoveryCodes(count int) ([]string, error) {
	codes := make([]string, 0, count)
	seen := make(map[string]struct{}, count)
	for len(codes) < count {
		var buf [5]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, fmt.Errorf("auth.generateRecoveryCodes: %w", err)
		}
		raw := strings.ToUpper(hex.EncodeToString(buf[:]))
		formatted := raw[:5] + "-" + raw[5:]
		if _, dup := seen[formatted]; dup {
			continue
		}
		seen[formatted] = struct{}{}
		codes = append(codes, formatted)
	}
	return codes, nil
}

func (s *Service) encryptTOTPSecret(secret string) ([]byte, error) {
	ver, ct, err := s.keyring.Encrypt([]byte(secret))
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 4+len(ct))
	binary.BigEndian.PutUint32(buf[:4], uint32(ver))
	copy(buf[4:], ct)
	return buf, nil
}

func (s *Service) decryptTOTPSecret(enc []byte) (string, error) {
	if len(enc) <= 4 {
		return "", fmt.Errorf("invalid encrypted totp secret")
	}
	ver := int(binary.BigEndian.Uint32(enc[:4]))
	plain, err := s.keyring.Decrypt(ver, enc[4:])
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// claimTOTPCode 防止 Skew: 1 (90s) 窗口内同码重放（TTL 120s；Redis 不可用时自动退回进程内定长桶）。
func (s *Service) claimTOTPCode(ctx context.Context, userID uuid.UUID, code string) error {
	if s == nil {
		return nil
	}
	if !s.rateSetNX(ctx, totpUsedKey(userID, code), totpUsedTTL) {
		return ErrTOTPReplayed
	}
	return nil
}

func (s *Service) consumeRecoveryCode(ctx context.Context, userID uuid.UUID, code string) (bool, error) {
	if s.recoveryCodeConsumer != nil {
		return s.recoveryCodeConsumer(ctx, userID, code)
	}
	if s.db == nil {
		return false, nil
	}
	norm := normalizeRecoveryCode(code)
	if len(norm) < 8 {
		return false, nil
	}
	hash := crypto.SHA256Hex(norm)
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		UPDATE user_totp_recovery_codes
		SET used_at = now()
		WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL
		RETURNING id
	`, userID, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("auth.consumeRecoveryCode: %w", err)
	}
	return true, nil
}

// SetupTOTP 生成待绑定 TOTP 密钥并暂存 Redis（10 分钟过期），绝不直接覆盖数据库已启用密钥。
func (s *Service) SetupTOTP(ctx context.Context, userID uuid.UUID) (*TOTPSetupResponse, error) {
	if s.rdb == nil || s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.TOTPEnabled {
		return nil, ErrTOTPAlreadyEnabled
	}
	return s.setupPendingTOTPForEmail(ctx, userID, u.Email)
}

func (s *Service) setupPendingTOTPForEmail(ctx context.Context, userID uuid.UUID, email string) (*TOTPSetupResponse, error) {
	if s.rdb == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "Bryfo",
		AccountName: email,
	})
	if err != nil {
		return nil, fmt.Errorf("auth.SetupTOTP: generate: %w", err)
	}
	enc, err := s.encryptTOTPSecret(key.Secret())
	if err != nil {
		return nil, fmt.Errorf("auth.SetupTOTP: encrypt: %w", err)
	}
	if err := s.rdb.Set(ctx, totpPendingKey(userID), enc, totpPendingTTL).Err(); err != nil {
		return nil, fmt.Errorf("auth.SetupTOTP: store pending secret: %w", err)
	}
	return &TOTPSetupResponse{
		Secret: key.Secret(),
		URL:    key.URL(),
	}, nil
}

// EnableTOTP 从 Redis 读取待绑定密钥校验通过后才落库，并一次性生成返回 10 个恢复码（按 userID+IP 限流 5 次/10m）。
func (s *Service) EnableTOTP(ctx context.Context, userID uuid.UUID, code string) ([]string, error) {
	return s.EnableTOTPWithIP(ctx, userID, code, ClientIPFromContext(ctx))
}

// EnableTOTPWithIP 带显式客户端 IP 限流的 TOTP 启用方法。
func (s *Service) EnableTOTPWithIP(ctx context.Context, userID uuid.UUID, code, clientIP string) ([]string, error) {
	if err := s.checkCredentialRateLimit(ctx, "totp_enable", userID, clientIP); err != nil {
		return nil, err
	}
	if s.rdb == nil || s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	var alreadyEnabled bool
	if err := s.db.QueryRow(ctx, `SELECT totp_enabled FROM users WHERE id = $1`, userID).Scan(&alreadyEnabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("auth.EnableTOTP: check user: %w", err)
	}
	if alreadyEnabled {
		return nil, ErrTOTPAlreadyEnabled
	}

	enc, err := s.rdb.Get(ctx, totpPendingKey(userID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrTOTPPendingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("auth.EnableTOTP: load pending secret: %w", err)
	}
	secret, err := s.decryptTOTPSecret(enc)
	if err != nil {
		return nil, fmt.Errorf("auth.EnableTOTP: decrypt: %w", err)
	}
	code = strings.TrimSpace(code)
	if !totp.Validate(code, secret) {
		return nil, ErrInvalidTOTP
	}
	if err := s.claimTOTPCode(ctx, userID, code); err != nil {
		return nil, err
	}

	recoveryCodes, err := generateRecoveryCodes(totpRecoveryCodeCount)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth.EnableTOTP: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE users
		SET totp_secret_enc = $1, totp_enabled = TRUE, updated_at = now()
		WHERE id = $2 AND totp_enabled = FALSE
	`, enc, userID)
	if err != nil {
		return nil, fmt.Errorf("auth.EnableTOTP: enable: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrTOTPAlreadyEnabled
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_totp_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, fmt.Errorf("auth.EnableTOTP: clear old recovery codes: %w", err)
	}
	for _, rc := range recoveryCodes {
		hash := crypto.SHA256Hex(normalizeRecoveryCode(rc))
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_totp_recovery_codes (user_id, code_hash)
			VALUES ($1, $2)
		`, userID, hash); err != nil {
			return nil, fmt.Errorf("auth.EnableTOTP: insert recovery code: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("auth.EnableTOTP: commit: %w", err)
	}

	_ = s.rdb.Del(ctx, totpPendingKey(userID)).Err()
	return recoveryCodes, nil
}

// VerifyTOTP 验证用户提交的 6 位 TOTP 码（防重放）或一次性恢复码（核销）。
func (s *Service) VerifyTOTP(ctx context.Context, userID uuid.UUID, code string) (bool, error) {
	if s.db == nil {
		return false, ErrFeatureUnavailableInLocalMode
	}
	var enabled bool
	var enc []byte
	err := s.db.QueryRow(ctx, `SELECT totp_enabled, totp_secret_enc FROM users WHERE id = $1`, userID).Scan(&enabled, &enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrUserNotFound
	}
	if err != nil {
		return false, fmt.Errorf("auth.VerifyTOTP: load: %w", err)
	}
	if !enabled {
		return false, ErrTOTPNotEnabled
	}
	return s.verifyTOTPWithSecret(ctx, userID, code, enc)
}

func (s *Service) verifyTOTPWithSecret(ctx context.Context, userID uuid.UUID, code string, totpEnc []byte) (bool, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return false, ErrTOTPRequired
	}
	if len(totpEnc) > 4 {
		secret, err := s.decryptTOTPSecret(totpEnc)
		if err == nil && totp.Validate(code, secret) {
			if err := s.claimTOTPCode(ctx, userID, code); err != nil {
				return false, err
			}
			return false, nil
		}
	}
	consumed, err := s.consumeRecoveryCode(ctx, userID, code)
	if err != nil {
		return false, err
	}
	if consumed {
		return true, nil
	}
	return false, ErrInvalidTOTP
}

func (s *Service) DisableTOTP(ctx context.Context, userID uuid.UUID, code string) error {
	return s.DisableTOTPWithIP(ctx, userID, code, ClientIPFromContext(ctx))
}

// DisableTOTPWithIP 按 (userID, ip) 实施 5 次/10 分钟防爆破限流并关闭 TOTP；使用恢复码解绑时写入 auth.totp.recovery_used 审计。
func (s *Service) DisableTOTPWithIP(ctx context.Context, userID uuid.UUID, code, clientIP string) error {
	if err := s.checkCredentialRateLimit(ctx, "totp_disable", userID, clientIP); err != nil {
		return err
	}
	var (
		email   string
		enc     []byte
		enabled bool
		err     error
	)
	if s.stepUpCredsFetcher != nil {
		_, enabled, enc, err = s.stepUpCredsFetcher(ctx, userID)
	} else {
		if s.db == nil {
			return ErrFeatureUnavailableInLocalMode
		}
		err = s.db.QueryRow(ctx, `SELECT email, totp_enabled, totp_secret_enc FROM users WHERE id = $1`, userID).Scan(&email, &enabled, &enc)
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrUserNotFound) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("auth.DisableTOTP: load: %w", err)
	}
	if !enabled {
		if s.rdb != nil {
			_ = s.rdb.Del(ctx, totpPendingKey(userID)).Err()
		}
		return nil
	}
	usedRecovery, err := s.verifyTOTPWithSecret(ctx, userID, code, enc)
	if err != nil {
		return err
	}
	if usedRecovery {
		s.recordRecoveryCodeUsedAudit(ctx, userID, email, clientIP, "totp_disable")
	}
	if s.db == nil {
		if s.rdb != nil {
			_ = s.rdb.Del(ctx, totpPendingKey(userID)).Err()
		}
		return nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("auth.DisableTOTP: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `UPDATE users SET totp_enabled = FALSE, totp_secret_enc = NULL, updated_at = now() WHERE id = $1`, userID); err != nil {
		return fmt.Errorf("auth.DisableTOTP: update user: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_totp_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("auth.DisableTOTP: delete recovery codes: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("auth.DisableTOTP: commit: %w", err)
	}
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, totpPendingKey(userID)).Err()
	}
	return nil
}

// AdminDisableUserTOTP 管理员紧急救援解绑指定用户丢失的 TOTP 2FA、清空全部恢复码并强制踢出全部在线会话。
func (s *Service) AdminDisableUserTOTP(ctx context.Context, adminID, targetUserID uuid.UUID) error {
	_ = adminID
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	if targetUserID == uuid.Nil {
		return ErrUserNotFound
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("auth.AdminDisableUserTOTP: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE users
		SET totp_enabled = FALSE, totp_secret_enc = NULL, updated_at = now()
		WHERE id = $1
	`, targetUserID)
	if err != nil {
		return fmt.Errorf("auth.AdminDisableUserTOTP: update user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_totp_recovery_codes WHERE user_id = $1`, targetUserID); err != nil {
		return fmt.Errorf("auth.AdminDisableUserTOTP: delete recovery codes: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("auth.AdminDisableUserTOTP: commit: %w", err)
	}

	if s.rdb != nil {
		_ = s.rdb.Del(ctx, totpPendingKey(targetUserID)).Err()
	}
	_, _ = s.RevokeAllUserSessionsWithReason(ctx, targetUserID, "admin_totp_disabled")
	s.notifyUserDisconnect(ctx, targetUserID)
	return nil
}

// RegenerateRecoveryCodes 校验密码与当前会话 Step-Up 状态后重新生成 10 个一次性恢复码（兼容旧签名并委托至 RegenerateRecoveryCodesVerified）。
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID uuid.UUID, password string) ([]string, error) {
	return s.RegenerateRecoveryCodesVerified(ctx, userID, password, "", ClientIPFromContext(ctx))
}

// RegenerateRecoveryCodesVerified 按 (userID, ip) 限流 5 次/10 分钟，强制校验本地密码（若有）且当 totp_enabled == true 时强制要求实时 TOTP/恢复码校验或当前会话已通过 Step-Up 二次认证。
func (s *Service) RegenerateRecoveryCodesVerified(ctx context.Context, userID uuid.UUID, password, totpCode, ip string) ([]string, error) {
	if err := s.checkCredentialRateLimit(ctx, "totp_recovery", userID, ip); err != nil {
		return nil, err
	}
	var (
		email    string
		enabled  bool
		passHash string
		totpEnc  []byte
		err      error
	)
	if s.stepUpCredsFetcher != nil {
		passHash, enabled, totpEnc, err = s.stepUpCredsFetcher(ctx, userID)
	} else {
		if s.db == nil {
			return nil, ErrFeatureUnavailableInLocalMode
		}
		var rawHash *string
		err = s.db.QueryRow(ctx, `SELECT email, totp_enabled, totp_secret_enc, password_hash FROM users WHERE id = $1`, userID).Scan(&email, &enabled, &totpEnc, &rawHash)
		if rawHash != nil {
			passHash = *rawHash
		}
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrUserNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("auth.RegenerateRecoveryCodes: load: %w", err)
	}
	if !enabled {
		return nil, ErrTOTPNotEnabled
	}
	passHash = strings.TrimSpace(passHash)
	if passHash != "" {
		ok, vErr := crypto.VerifyPassword(password, passHash)
		if vErr != nil || !ok {
			return nil, ErrInvalidCredentials
		}
	}

	totpCode = strings.TrimSpace(totpCode)
	if s.HasValidSessionStepUp(ctx, userID) {
		// Session-bound X-Bryfo-Step-Up already verified 2FA/reauth; avoid re-consuming the same single-use TOTP code.
	} else if totpCode != "" {
		usedRecovery, tErr := s.verifyTOTPWithSecret(ctx, userID, totpCode, totpEnc)
		if tErr != nil {
			return nil, tErr
		}
		if usedRecovery {
			s.recordRecoveryCodeUsedAudit(ctx, userID, email, ip, "recovery_regenerate")
		}
	} else {
		return nil, ErrTOTPRequired
	}

	recoveryCodes, err := generateRecoveryCodes(totpRecoveryCodeCount)
	if err != nil {
		return nil, err
	}
	if s.db == nil {
		return recoveryCodes, nil
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth.RegenerateRecoveryCodes: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM user_totp_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, fmt.Errorf("auth.RegenerateRecoveryCodes: clear old: %w", err)
	}
	for _, rc := range recoveryCodes {
		hash := crypto.SHA256Hex(normalizeRecoveryCode(rc))
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_totp_recovery_codes (user_id, code_hash)
			VALUES ($1, $2)
		`, userID, hash); err != nil {
			return nil, fmt.Errorf("auth.RegenerateRecoveryCodes: insert: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("auth.RegenerateRecoveryCodes: commit: %w", err)
	}
	return recoveryCodes, nil
}

// EffectiveOIDCConfig resolves the active OIDC SSO configuration from database settings or .env seed.
func (s *Service) EffectiveOIDCConfig(ctx context.Context) settings.OIDCConfig {
	var seed settings.OIDCSeed
	if s != nil && s.cfg != nil {
		seed = settings.OIDCSeed{
			Enabled:      s.cfg.OIDCEnabled,
			AutoRegister: s.cfg.OIDCAutoRegister,
			ProviderName: s.cfg.OIDCProviderName,
			IssuerURL:    s.cfg.OIDCIssuerURL,
			ClientID:     s.cfg.OIDCClientID,
			ClientSecret: s.cfg.OIDCClientSecret,
		}
	}
	if st := s.effectiveSettingsStore(); st != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if resolved, err := st.ResolveOIDCConfig(ctx, seed); err == nil {
			return resolved
		}
	}
	source := "none"
	if seed.Enabled || seed.IssuerURL != "" || seed.ClientID != "" || seed.ClientSecret != "" {
		source = "env"
	}
	return settings.OIDCConfig{
		Enabled:      seed.Enabled,
		AutoRegister: seed.AutoRegister,
		ProviderName: seed.ProviderName,
		IssuerURL:    seed.IssuerURL,
		ClientID:     seed.ClientID,
		ClientSecret: seed.ClientSecret,
		SecretSet:    seed.ClientSecret != "",
		Source:       source,
	}
}

func (s *Service) ProvidersInfo() AuthProvidersInfo {
	if s == nil {
		return AuthProvidersInfo{}
	}
	oc := s.EffectiveOIDCConfig(context.Background())
	enabled := oc.Enabled && strings.TrimSpace(oc.IssuerURL) != "" && strings.TrimSpace(oc.ClientID) != "" && (strings.TrimSpace(oc.ClientSecret) != "" || oc.SecretSet)
	return AuthProvidersInfo{
		OIDCEnabled:      enabled,
		OIDCProviderName: oc.ProviderName,
	}
}

type oidcState struct {
	Verifier             string `json:"verifier"`
	Nonce                string `json:"nonce,omitempty"`
	BindingHash          string `json:"binding_hash,omitempty"`
	DesktopMode          bool   `json:"desktop_mode,omitempty"`
	DesktopCodeChallenge string `json:"desktop_code_challenge,omitempty"`
}

func (s *Service) withOIDCSafeHTTPClient(ctx context.Context) context.Context {
	hc := s.safeHTTPClient(10 * time.Second)
	ctx = oidc.ClientContext(ctx, hc)
	return context.WithValue(ctx, oauth2.HTTPClient, hc)
}

func (s *Service) discoverOIDC(ctx context.Context) (*oidc.Provider, *oauth2.Config, settings.OIDCConfig, error) {
	ocfg := s.EffectiveOIDCConfig(ctx)
	issuerURL := strings.TrimSpace(ocfg.IssuerURL)
	clientID := strings.TrimSpace(ocfg.ClientID)
	clientSecret := strings.TrimSpace(ocfg.ClientSecret)
	if !ocfg.Enabled || issuerURL == "" || clientID == "" || clientSecret == "" {
		return nil, nil, ocfg, fmt.Errorf("OIDC is not enabled")
	}
	allowPrivate := !s.isCloudMode()
	if _, err := netguard.ValidateEndpointURL(ctx, issuerURL, s.isCloudMode(), allowPrivate); err != nil {
		return nil, nil, ocfg, fmt.Errorf("auth.oidcConfig: invalid issuer %s: %w", issuerURL, err)
	}
	oidcCtx := s.withOIDCSafeHTTPClient(ctx)
	provider, err := oidc.NewProvider(oidcCtx, issuerURL)
	if err != nil {
		return nil, nil, ocfg, fmt.Errorf("auth.oidcConfig: discovery %s: %w", issuerURL, err)
	}
	appPublicURL := ""
	if s.cfg != nil {
		appPublicURL = strings.TrimRight(strings.TrimSpace(s.cfg.AppPublicURL), "/")
	}
	oc := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  appPublicURL + "/api/v1/auth/oidc/callback",
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}
	return provider, oc, ocfg, nil
}

func (s *Service) oidcConfig(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	p, oc, _, err := s.discoverOIDC(ctx)
	return p, oc, err
}

// isValidPKCEParam validates RFC 7636 unreserved base64url characters (length 43..128).
func isValidPKCEParam(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func computePKCES256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func desktopOIDCTicketKey(ticket string) string {
	return "oidc:desktop_ticket:" + crypto.SHA256Hex(strings.TrimSpace(ticket))
}

// StartOIDCDesktopSession 发起桌面端系统浏览器 OIDC 登录：仍绑定系统浏览器防 CSRF Cookie，并额外绑定桌面端 PKCE S256 challenge。
func (s *Service) StartOIDCDesktopSession(ctx context.Context, codeChallenge string) (string, string, error) {
	codeChallenge = strings.TrimSpace(codeChallenge)
	if !isValidPKCEParam(codeChallenge) {
		return "", "", ErrDesktopPKCEInvalid
	}
	return s.startOIDCInternal(ctx, true, true, codeChallenge)
}

func (s *Service) StartOIDC(ctx context.Context) (string, error) {
	urlStr, _, err := s.startOIDCInternal(ctx, false, false, "")
	return urlStr, err
}

// StartOIDCSession 发起浏览器 OIDC 登录并返回重定向地址与绑定当前浏览器的随机 Cookie 载荷（防御 Login CSRF 与 ID Token 重放）。
func (s *Service) StartOIDCSession(ctx context.Context) (string, string, error) {
	return s.startOIDCInternal(ctx, true, false, "")
}

func (s *Service) startOIDCInternal(ctx context.Context, withBrowserBinding, desktopMode bool, desktopChallenge string) (string, string, error) {
	if s == nil || s.rdb == nil {
		return "", "", ErrFeatureUnavailableInLocalMode
	}
	_, oc, _, err := s.discoverOIDC(ctx)
	if err != nil {
		return "", "", err
	}
	state, err := crypto.RandomToken(24)
	if err != nil {
		return "", "", err
	}
	nonce, err := crypto.RandomToken(24)
	if err != nil {
		return "", "", err
	}
	var bindingToken, bindingHash string
	if withBrowserBinding {
		bindingToken, err = crypto.RandomToken(24)
		if err != nil {
			return "", "", err
		}
		bindingHash = crypto.SHA256Hex(bindingToken)
	}
	verifier := oauth2.GenerateVerifier()
	raw, _ := json.Marshal(oidcState{
		Verifier:             verifier,
		Nonce:                nonce,
		BindingHash:          bindingHash,
		DesktopMode:          desktopMode,
		DesktopCodeChallenge: desktopChallenge,
	})
	if err := s.rdb.Set(ctx, "oidc:state:"+state, raw, 10*time.Minute).Err(); err != nil {
		return "", "", fmt.Errorf("auth.StartOIDC: store state: %w", err)
	}
	return oc.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)), bindingToken, nil
}

func (s *Service) issueDesktopOIDCTicket(ctx context.Context, rec desktopOIDCTicket) (string, error) {
	ticket, err := crypto.RandomToken(32)
	if err != nil {
		return "", fmt.Errorf("auth.issueDesktopOIDCTicket: generate ticket: %w", err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return "", fmt.Errorf("auth.issueDesktopOIDCTicket: marshal: %w", err)
	}
	if s.rdb != nil {
		if err := s.rdb.Set(ctx, desktopOIDCTicketKey(ticket), raw, desktopOIDCTicketTTL).Err(); err == nil {
			return ticket, nil
		}
	}
	now := time.Now()
	s.memRateMu.Lock()
	if s.memDesktopTickets == nil {
		s.memDesktopTickets = make(map[string]memDesktopTicketEntry)
	}
	for k, e := range s.memDesktopTickets {
		if now.After(e.expiresAt) {
			delete(s.memDesktopTickets, k)
		}
	}
	if len(s.memDesktopTickets) >= maxMemRateEntries {
		s.memRateMu.Unlock()
		return "", fmt.Errorf("auth.issueDesktopOIDCTicket: memory store saturated")
	}
	s.memDesktopTickets[crypto.SHA256Hex(ticket)] = memDesktopTicketEntry{
		payload:   rec,
		expiresAt: now.Add(desktopOIDCTicketTTL),
	}
	s.memRateMu.Unlock()
	return ticket, nil
}

func (s *Service) consumeDesktopOIDCTicket(ctx context.Context, ticket string) (*desktopOIDCTicket, error) {
	ticket = strings.TrimSpace(ticket)
	if ticket == "" {
		return nil, ErrDesktopTicketInvalid
	}
	if s.rdb != nil {
		raw, err := s.rdb.GetDel(ctx, desktopOIDCTicketKey(ticket)).Bytes()
		if err == nil {
			var rec desktopOIDCTicket
			if jErr := json.Unmarshal(raw, &rec); jErr != nil || rec.UserID == uuid.Nil {
				return nil, ErrDesktopTicketInvalid
			}
			return &rec, nil
		}
		if !errors.Is(err, redis.Nil) {
			return nil, ErrDesktopTicketInvalid
		}
	}
	hashKey := crypto.SHA256Hex(ticket)
	now := time.Now()
	s.memRateMu.Lock()
	defer s.memRateMu.Unlock()
	entry, ok := s.memDesktopTickets[hashKey]
	if !ok {
		return nil, ErrDesktopTicketInvalid
	}
	delete(s.memDesktopTickets, hashKey)
	if now.After(entry.expiresAt) || entry.payload.UserID == uuid.Nil {
		return nil, ErrDesktopTicketInvalid
	}
	rec := entry.payload
	return &rec, nil
}

// ExchangeDesktopOIDCTicket 消费 60 秒一次性桌面 OIDC 票据并校验 PKCE S256 verifier，通过后在桌面隔离 WebView 中签发正常会话或 TOTP 挑战。
func (s *Service) ExchangeDesktopOIDCTicket(ctx context.Context, ticket, codeVerifier, currentSID, ip, ua string) (*OIDCCompleteResult, error) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		ip = ClientIPFromContext(ctx)
	}
	ua = strings.TrimSpace(ua)
	if ua == "" {
		ua = UserAgentFromContext(ctx)
	}
	if ip != "" {
		if err := s.CheckIPBlocked(ctx, ip); err != nil {
			return nil, err
		}
	}
	codeVerifier = strings.TrimSpace(codeVerifier)
	if !isValidPKCEParam(codeVerifier) {
		return nil, ErrDesktopPKCEInvalid
	}
	rec, err := s.consumeDesktopOIDCTicket(ctx, ticket)
	if err != nil {
		return nil, err
	}
	gotChallenge := computePKCES256(codeVerifier)
	if subtle.ConstantTimeCompare([]byte(gotChallenge), []byte(rec.CodeChallenge)) != 1 {
		return nil, ErrDesktopPKCEInvalid
	}
	u, err := s.GetUserByID(ctx, rec.UserID)
	if err != nil {
		return nil, err
	}
	if !u.IsActive {
		return nil, ErrUserDisabled
	}
	if rec.TOTPRequired || u.TOTPEnabled {
		challengeTok, err := s.issueOIDCTOTPChallenge(ctx, u.ID, currentSID)
		if err != nil {
			return nil, err
		}
		return &OIDCCompleteResult{
			User:           u,
			TOTPRequired:   true,
			ChallengeToken: challengeTok,
			DesktopMode:    true,
		}, nil
	}
	if curSID := strings.TrimSpace(currentSID); curSID != "" {
		_ = s.RevokeSessionWithReason(ctx, curSID, "oidc_session_rotated")
	}
	s.checkAdminNewIPLoginBeforeSession(ctx, u, ip, "oidc")
	sess, err := s.createSessionWithMeta(ctx, u, ip, ua, "oidc")
	if err != nil {
		return nil, err
	}
	return &OIDCCompleteResult{
		Session:     sess,
		User:        u,
		DesktopMode: true,
	}, nil
}

func oidcTOTPChallengeKey(token string) string {
	return "oidc_totp:" + strings.TrimSpace(token)
}

func oidcTOTPPrevSessionKey(token string) string {
	return "oidc_totp_prev_sid:" + strings.TrimSpace(token)
}

func (s *Service) issueOIDCTOTPChallenge(ctx context.Context, userID uuid.UUID, prevSID string) (string, error) {
	token, err := crypto.RandomToken(32)
	if err != nil {
		return "", fmt.Errorf("auth.CompleteOIDC: generate challenge token: %w", err)
	}
	prevSID = strings.TrimSpace(prevSID)
	if s.rdb != nil {
		pipe := s.rdb.Pipeline()
		pipe.Set(ctx, oidcTOTPChallengeKey(token), userID.String(), oidcTOTPChallengeTTL)
		if prevSID != "" {
			pipe.Set(ctx, oidcTOTPPrevSessionKey(token), prevSID, oidcTOTPChallengeTTL)
		}
		if _, err := pipe.Exec(ctx); err == nil {
			return token, nil
		}
	}
	now := time.Now()
	s.memRateMu.Lock()
	if s.memOIDCTOTP == nil {
		s.memOIDCTOTP = make(map[string]memOIDCTOTPEntry)
	}
	if len(s.memOIDCTOTP) >= 1024 {
		for k, ent := range s.memOIDCTOTP {
			if !now.Before(ent.expiresAt) {
				delete(s.memOIDCTOTP, k)
			}
		}
	}
	s.memOIDCTOTP[token] = memOIDCTOTPEntry{
		userID:    userID,
		prevSID:   prevSID,
		expiresAt: now.Add(oidcTOTPChallengeTTL),
	}
	s.memRateMu.Unlock()
	return token, nil
}

func (s *Service) peekOIDCTOTPChallenge(ctx context.Context, token string) (uuid.UUID, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return uuid.Nil, ErrOIDCTOTPChallengeInvalid
	}
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, oidcTOTPChallengeKey(token)).Result()
		if err == nil {
			uid, pErr := uuid.Parse(strings.TrimSpace(raw))
			if pErr == nil && uid != uuid.Nil {
				return uid, nil
			}
			return uuid.Nil, ErrOIDCTOTPChallengeInvalid
		}
		if errors.Is(err, redis.Nil) {
			return uuid.Nil, ErrOIDCTOTPChallengeInvalid
		}
	}
	now := time.Now()
	s.memRateMu.Lock()
	defer s.memRateMu.Unlock()
	ent, ok := s.memOIDCTOTP[token]
	if !ok {
		return uuid.Nil, ErrOIDCTOTPChallengeInvalid
	}
	if !now.Before(ent.expiresAt) {
		delete(s.memOIDCTOTP, token)
		return uuid.Nil, ErrOIDCTOTPChallengeInvalid
	}
	return ent.userID, nil
}

func (s *Service) consumeOIDCTOTPChallenge(ctx context.Context, token string) (uuid.UUID, string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return uuid.Nil, "", ErrOIDCTOTPChallengeInvalid
	}
	if s.rdb != nil {
		raw, err := s.rdb.GetDel(ctx, oidcTOTPChallengeKey(token)).Result()
		if err == nil {
			prevSID, _ := s.rdb.GetDel(ctx, oidcTOTPPrevSessionKey(token)).Result()
			uid, pErr := uuid.Parse(strings.TrimSpace(raw))
			if pErr == nil && uid != uuid.Nil {
				return uid, strings.TrimSpace(prevSID), nil
			}
			return uuid.Nil, "", ErrOIDCTOTPChallengeInvalid
		}
		if errors.Is(err, redis.Nil) {
			return uuid.Nil, "", ErrOIDCTOTPChallengeInvalid
		}
	}
	now := time.Now()
	s.memRateMu.Lock()
	defer s.memRateMu.Unlock()
	ent, ok := s.memOIDCTOTP[token]
	delete(s.memOIDCTOTP, token)
	if !ok || !now.Before(ent.expiresAt) {
		return uuid.Nil, "", ErrOIDCTOTPChallengeInvalid
	}
	return ent.userID, ent.prevSID, nil
}

func (s *Service) discardOIDCTOTPChallenge(ctx context.Context, token string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, oidcTOTPChallengeKey(token), oidcTOTPPrevSessionKey(token)).Err()
	}
	s.memRateMu.Lock()
	delete(s.memOIDCTOTP, token)
	s.memRateMu.Unlock()
}

func (s *Service) CompleteOIDC(ctx context.Context, state, code string) (*SessionData, *User, error) {
	allowAuto := false
	if s != nil {
		allowAuto = s.EffectiveOIDCConfig(ctx).AutoRegister
	}
	res, err := s.CompleteOIDCWithOptions(ctx, code, state, ClientIPFromContext(ctx), UserAgentFromContext(ctx), OIDCCompleteOptions{
		AllowAutoRegister: allowAuto,
	})
	if err != nil {
		return nil, nil, err
	}
	if res.TOTPRequired {
		return nil, res.User, ErrTOTPRequired
	}
	return res.Session, res.User, nil
}

// CompleteOIDCWithOptions 显式接收站点自动注册策略、应急只读熔断与当前 Cookie 会话，
// 防御未验证账号静默激活、匿名回调接管本地密码账号、跳过 TOTP 二次认证及重登孤儿会话。
func (s *Service) CompleteOIDCWithOptions(ctx context.Context, code, state, ip, ua string, opts OIDCCompleteOptions) (*OIDCCompleteResult, error) {
	if s == nil || s.rdb == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	state = strings.TrimSpace(state)
	code = strings.TrimSpace(code)
	if state == "" || code == "" {
		return nil, fmt.Errorf("auth.CompleteOIDC: missing state or code")
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		ip = ClientIPFromContext(ctx)
	}
	ua = strings.TrimSpace(ua)
	if ua == "" {
		ua = UserAgentFromContext(ctx)
	}
	if ip != "" {
		if err := s.CheckIPBlocked(ctx, ip); err != nil {
			return nil, err
		}
	}

	raw, err := s.rdb.GetDel(ctx, "oidc:state:"+state).Bytes()
	if err != nil {
		return nil, fmt.Errorf("auth.CompleteOIDC: invalid or expired state")
	}
	var st oidcState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("auth.CompleteOIDC: decode state: %w", err)
	}
	if opts.RequireStateCookie || st.BindingHash != "" {
		cookieVal := strings.TrimSpace(opts.StateCookieValue)
		if cookieVal == "" || st.BindingHash == "" ||
			subtle.ConstantTimeCompare([]byte(crypto.SHA256Hex(cookieVal)), []byte(st.BindingHash)) != 1 {
			return nil, ErrOIDCStateMismatch
		}
	}

	oidcCtx := s.withOIDCSafeHTTPClient(ctx)
	provider, oc, ocfg, err := s.discoverOIDC(oidcCtx)
	if err != nil {
		return nil, err
	}
	tok, err := oc.Exchange(oidcCtx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, fmt.Errorf("auth.CompleteOIDC: exchange token: %w", err)
	}
	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, fmt.Errorf("auth.CompleteOIDC: missing id_token")
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: strings.TrimSpace(ocfg.ClientID)})
	idToken, err := verifier.Verify(oidcCtx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("auth.CompleteOIDC: verify id_token: %w", err)
	}
	if st.Nonce != "" {
		if idToken.Nonce == "" || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(st.Nonce)) != 1 {
			return nil, fmt.Errorf("auth.CompleteOIDC: id_token nonce mismatch")
		}
	}

	var claims oidcIDTokenClaims
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("auth.CompleteOIDC: parse claims: %w", err)
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if email == "" || claims.Subject == "" {
		return nil, fmt.Errorf("auth.CompleteOIDC: id_token missing email or sub")
	}
	displayName := strings.TrimSpace(claims.Name)
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}

	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	providerKey := "oidc:" + strings.TrimSpace(ocfg.IssuerURL)
	var userID uuid.UUID
	hasIdentity := true
	err = s.db.QueryRow(ctx, `
		SELECT user_id FROM user_identities WHERE provider = $1 AND subject = $2
	`, providerKey, claims.Subject).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		hasIdentity = false
	} else if err != nil {
		return nil, fmt.Errorf("auth.CompleteOIDC: lookup identity: %w", err)
	}

	var (
		hasExistingEmail        bool
		existingEmailVerifiedAt *time.Time
		existingPassHash        string
		existingTOTPEnabled     bool
		existingHasSessions     bool
		existingRole            string
		sameUserLoggedIn        bool
	)
	if !hasIdentity {
		err = s.db.QueryRow(ctx, `
			SELECT id, email_verified_at, COALESCE(password_hash, ''), totp_enabled, role,
			       EXISTS(SELECT 1 FROM user_sessions WHERE user_id = users.id)
			FROM users
			WHERE email = $1
		`, email).Scan(&userID, &existingEmailVerifiedAt, &existingPassHash, &existingTOTPEnabled, &existingRole, &existingHasSessions)
		if err == nil {
			hasExistingEmail = true
			if curSID := strings.TrimSpace(opts.CurrentSessionSID); curSID != "" {
				if curSess, vErr := s.ValidateSession(ctx, curSID); vErr == nil && curSess != nil && curSess.UserID == userID {
					sameUserLoggedIn = true
				}
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("auth.CompleteOIDC: lookup email: %w", err)
		}
	}

	action, err := evaluateOIDCAccountResolution(oidcAccountResolutionInput{
		HasIdentity:             hasIdentity,
		HasExistingEmail:        hasExistingEmail,
		IdPEmailVerified:        bool(claims.EmailVerified),
		ExistingEmailVerifiedAt: existingEmailVerifiedAt,
		ExistingHasPassword:     strings.TrimSpace(existingPassHash) != "",
		ExistingTOTPEnabled:     existingTOTPEnabled,
		ExistingHasSessions:     existingHasSessions,
		ExistingRole:            existingRole,
		SameUserLoggedIn:        sameUserLoggedIn,
		AllowAutoRegister:       opts.AllowAutoRegister,
		EmergencyReadOnly:       opts.EmergencyReadOnly,
	})
	if err != nil {
		return nil, err
	}

	switch action {
	case oidcActionCreateUser:
		if err := s.CheckEmailDomainBlocked(ctx, email); err != nil {
			return nil, err
		}
		var total int
		_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&total)
		role := "member"
		if total == 0 {
			role = "admin"
		}
		err = s.db.QueryRow(ctx, `
			INSERT INTO users (email, display_name, role, email_verified_at)
			VALUES ($1, $2, $3, now())
			RETURNING id
		`, email, displayName, role).Scan(&userID)
		if err != nil {
			return nil, fmt.Errorf("auth.CompleteOIDC: create user: %w", err)
		}
		_, err = s.db.Exec(ctx, `
			INSERT INTO user_identities (user_id, provider, subject, email)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (provider, subject) DO NOTHING
		`, userID, providerKey, claims.Subject, email)
		if err != nil {
			return nil, fmt.Errorf("auth.CompleteOIDC: link identity: %w", err)
		}

	case oidcActionLinkExisting:
		if existingEmailVerifiedAt == nil {
			if err := s.CheckEmailDomainBlocked(ctx, email); err != nil {
				return nil, err
			}
		}
		reclaimed, err := s.linkExistingOIDCUserSafely(ctx, userID, providerKey, claims.Subject, email)
		if err != nil {
			return nil, err
		}
		if reclaimed {
			_, _ = s.RevokeAllUserSessionsWithReason(ctx, userID, "oidc_pre_account_reclaim")
			s.notifyUserDisconnect(ctx, userID)
			uid := userID
			s.RecordAudit(ctx, AuditEvent{
				ActorUserID: &uid,
				ActorEmail:  email,
				Action:      "auth.oidc.reclaimed_unverified_account",
				TargetType:  "user",
				TargetID:    userID.String(),
				IPAddress:   ip,
				UserAgent:   ua,
				Status:      "success",
			})
		}

	case oidcActionUseIdentity:
		// 已绑定身份直接使用
	}

	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !u.IsActive {
		return nil, ErrUserDisabled
	}

	if st.DesktopMode {
		ticket, err := s.issueDesktopOIDCTicket(ctx, desktopOIDCTicket{
			UserID:        u.ID,
			CodeChallenge: st.DesktopCodeChallenge,
			TOTPRequired:  u.TOTPEnabled,
		})
		if err != nil {
			return nil, err
		}
		return &OIDCCompleteResult{
			User:          u,
			TOTPRequired:  u.TOTPEnabled,
			DesktopMode:   true,
			DesktopTicket: ticket,
		}, nil
	}

	if u.TOTPEnabled {
		challengeTok, err := s.issueOIDCTOTPChallenge(ctx, u.ID, opts.CurrentSessionSID)
		if err != nil {
			return nil, err
		}
		return &OIDCCompleteResult{
			User:           u,
			TOTPRequired:   true,
			ChallengeToken: challengeTok,
		}, nil
	}

	if curSID := strings.TrimSpace(opts.CurrentSessionSID); curSID != "" {
		_ = s.RevokeSessionWithReason(ctx, curSID, "oidc_session_rotated")
	}
	s.checkAdminNewIPLoginBeforeSession(ctx, u, ip, "oidc")
	sess, err := s.createSessionWithMeta(ctx, u, ip, ua, "oidc")
	if err != nil {
		return nil, err
	}
	return &OIDCCompleteResult{
		Session:      sess,
		User:         u,
		TOTPRequired: false,
	}, nil
}

// CompleteOIDCTOTP 消费 5 分钟有效的一次性 oidc_totp:<token> 挑战令牌并校验用户的 TOTP / 恢复码，通过后才签发正式 OIDC 登录会话。
func (s *Service) CompleteOIDCTOTP(ctx context.Context, challengeToken, totpCode, ip, ua string) (*SessionData, *User, error) {
	challengeToken = strings.TrimSpace(challengeToken)
	totpCode = strings.TrimSpace(totpCode)
	ip = strings.TrimSpace(ip)
	if ip == "" {
		ip = ClientIPFromContext(ctx)
	}
	ua = strings.TrimSpace(ua)
	if ua == "" {
		ua = UserAgentFromContext(ctx)
	}
	if ip != "" {
		if err := s.CheckIPBlocked(ctx, ip); err != nil {
			return nil, nil, err
		}
	}
	if challengeToken == "" {
		return nil, nil, ErrOIDCTOTPChallengeInvalid
	}
	if totpCode == "" {
		return nil, nil, ErrTOTPRequired
	}

	userID, err := s.peekOIDCTOTPChallenge(ctx, challengeToken)
	if err != nil {
		return nil, nil, err
	}

	failKey := "rl:oidc_totp:" + crypto.SHA256Hex(challengeToken)
	if s.rateGetCount(ctx, failKey) >= oidcTOTPFailLimitMax {
		s.discardOIDCTOTPChallenge(ctx, challengeToken)
		return nil, nil, ErrRateLimited
	}

	var (
		u           *User
		totpEnabled bool
		totpEnc     []byte
	)
	if s.stepUpCredsFetcher != nil {
		passHash, enabled, enc, fErr := s.stepUpCredsFetcher(ctx, userID)
		if fErr != nil {
			return nil, nil, ErrInvalidCredentials
		}
		totpEnabled = enabled
		totpEnc = enc
		u = &User{
			ID:          userID,
			TOTPEnabled: enabled,
			HasPassword: strings.TrimSpace(passHash) != "",
			IsActive:    true,
			Role:        "member",
		}
		if s.userStateFetcher != nil {
			if st, stErr := s.userStateFetcher(ctx, userID); stErr == nil && st != nil {
				u.IsActive = st.IsActive
				u.Role = st.Role
				u.Email = st.Email
				u.DisplayName = st.DisplayName
			}
		}
	} else {
		if s.db == nil {
			return nil, nil, ErrFeatureUnavailableInLocalMode
		}
		var loaded User
		err = s.db.QueryRow(ctx, `
			SELECT id, email, display_name, role, totp_enabled, totp_secret_enc, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
			FROM users
			WHERE id = $1
		`, userID).Scan(
			&loaded.ID, &loaded.Email, &loaded.DisplayName, &loaded.Role,
			&loaded.TOTPEnabled, &totpEnc, &loaded.HasPassword, &loaded.IsActive,
			&loaded.ScreenerEnabled, &loaded.Settings, &loaded.ToSVersion, &loaded.ToSAcceptedAt, &loaded.CreatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			s.discardOIDCTOTPChallenge(ctx, challengeToken)
			return nil, nil, ErrUserNotFound
		}
		if err != nil {
			return nil, nil, fmt.Errorf("auth.CompleteOIDCTOTP: load user: %w", err)
		}
		u = &loaded
		totpEnabled = loaded.TOTPEnabled
	}

	if err := s.checkLoginRateLimit(ctx, ip, u.Email); err != nil {
		return nil, nil, err
	}
	if !u.IsActive {
		s.discardOIDCTOTPChallenge(ctx, challengeToken)
		return nil, nil, ErrUserDisabled
	}

	if totpEnabled {
		usedRecovery, vErr := s.verifyTOTPWithSecret(ctx, u.ID, totpCode, totpEnc)
		if vErr != nil {
			if s.rateIncr(ctx, failKey, oidcTOTPChallengeTTL) >= oidcTOTPFailLimitMax {
				s.discardOIDCTOTPChallenge(ctx, challengeToken)
			}
			s.bumpLoginFail(ctx, ip, u.Email)
			return nil, nil, vErr
		}
		consumedUID, prevSID, cErr := s.consumeOIDCTOTPChallenge(ctx, challengeToken)
		if cErr != nil || consumedUID != u.ID {
			return nil, nil, ErrOIDCTOTPChallengeInvalid
		}
		s.rateDel(ctx, failKey)
		if usedRecovery {
			s.recordRecoveryCodeUsedAudit(ctx, u.ID, u.Email, ip, "oidc_login")
		}
		if prevSID != "" {
			_ = s.RevokeSessionWithReason(ctx, prevSID, "oidc_session_rotated")
		}
	} else {
		consumedUID, prevSID, cErr := s.consumeOIDCTOTPChallenge(ctx, challengeToken)
		if cErr != nil || consumedUID != u.ID {
			return nil, nil, ErrOIDCTOTPChallengeInvalid
		}
		if prevSID != "" {
			_ = s.RevokeSessionWithReason(ctx, prevSID, "oidc_session_rotated")
		}
	}

	if cur := SessionFromContext(ctx); cur != nil && cur.SessionID != "" {
		_ = s.RevokeSessionWithReason(ctx, cur.SessionID, "oidc_session_rotated")
	}

	s.clearLoginEmailFail(ctx, u.Email)
	s.checkAdminNewIPLoginBeforeSession(ctx, u, ip, "oidc")
	sess, err := s.createSessionWithMeta(ctx, u, ip, ua, "oidc")
	if err != nil {
		return nil, nil, err
	}
	return sess, u, nil
}

// linkExistingOIDCUserSafely 防御 OIDC Pre-Account Takeover（预注册抢注接管）：
// 若本地同邮箱账号 email_verified_at IS NULL 且无既有 OIDC 绑定，清空其旧 password_hash=”、清除潜在抢注 TOTP、
// 吊销其全部旧 api_tokens（及关联 pending 动作），再完成 OIDC 绑定与 email_verified_at=now()。
func (s *Service) linkExistingOIDCUserSafely(ctx context.Context, userID uuid.UUID, providerKey, subject, email string) (bool, error) {
	if s.db == nil {
		return false, ErrFeatureUnavailableInLocalMode
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("auth.CompleteOIDC: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var emailVerifiedAt *time.Time
	var passHash string
	var totpEnabled bool
	var hasSessions bool
	if err := tx.QueryRow(ctx, `
		SELECT email_verified_at, COALESCE(password_hash, ''), totp_enabled,
		       EXISTS(SELECT 1 FROM user_sessions WHERE user_id = users.id)
		FROM users
		WHERE id = $1
		FOR UPDATE
	`, userID).Scan(&emailVerifiedAt, &passHash, &totpEnabled, &hasSessions); err != nil {
		return false, fmt.Errorf("auth.CompleteOIDC: lock user: %w", err)
	}
	var hasExistingOIDC bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_identities WHERE user_id = $1)`, userID).Scan(&hasExistingOIDC); err != nil {
		return false, fmt.Errorf("auth.CompleteOIDC: check identities: %w", err)
	}

	reclaimed := shouldReclaimUnverifiedAccountForOIDC(emailVerifiedAt, hasExistingOIDC) &&
		strings.TrimSpace(passHash) == "" && !totpEnabled && !hasSessions
	if reclaimed {
		if _, err := tx.Exec(ctx, `
			UPDATE users
			SET password_hash = '',
			    totp_enabled = FALSE,
			    totp_secret_enc = NULL,
			    email_verified_at = now(),
			    updated_at = now()
			WHERE id = $1 AND totp_enabled = FALSE AND COALESCE(password_hash, '') = ''
		`, userID); err != nil {
			return false, fmt.Errorf("auth.CompleteOIDC: reset unverified credentials: %w", err)
		}
		_, _ = tx.Exec(ctx, `DELETE FROM user_totp_recovery_codes WHERE user_id = $1`, userID)
		if _, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
			return false, fmt.Errorf("auth.CompleteOIDC: revoke pre-registered tokens: %w", err)
		}
		_, _ = tx.Exec(ctx, `
			UPDATE mcp_pending_actions
			SET status = 'rejected', result_text = 'rejected: account reclaimed via verified oidc', decided_at = now()
			WHERE user_id = $1 AND status = 'pending'
		`, userID)
	} else if emailVerifiedAt == nil {
		_, _ = tx.Exec(ctx, `UPDATE users SET email_verified_at = now(), updated_at = now() WHERE id = $1`, userID)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_identities (user_id, provider, subject, email)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (provider, subject) DO NOTHING
	`, userID, providerKey, subject, email); err != nil {
		return false, fmt.Errorf("auth.CompleteOIDC: link identity: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("auth.CompleteOIDC: commit link: %w", err)
	}
	return reclaimed, nil
}

// ============================================================
// API Token (供 MCP Server 鉴权与管理端审计)
// ============================================================

func (s *Service) CreateAPIToken(ctx context.Context, userID uuid.UUID, name, scope string, allowedAccounts []uuid.UUID, expiresInDays int) (string, *APIToken, error) {
	return s.CreateAPITokenWithPrivacy(ctx, userID, name, scope, allowedAccounts, expiresInDays, true)
}

// CreateAPITokenWithPrivacy 创建支持显式配置 apply_privacy_filter（MCP 只读脱敏开关）的 API Token。
func (s *Service) CreateAPITokenWithPrivacy(ctx context.Context, userID uuid.UUID, name, scope string, allowedAccounts []uuid.UUID, expiresInDays int, applyPrivacyFilter bool) (string, *APIToken, error) {
	return s.CreateAPITokenWithMeta(ctx, userID, name, scope, allowedAccounts, expiresInDays, applyPrivacyFilter, ClientIPFromContext(ctx))
}

// CreateAPITokenWithMeta 创建记录创建来源 IP 的 API Token。
func (s *Service) CreateAPITokenWithMeta(ctx context.Context, userID uuid.UUID, name, scope string, allowedAccounts []uuid.UUID, expiresInDays int, applyPrivacyFilter bool, createdIP string) (string, *APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, fmt.Errorf("auth.CreateAPIToken: name is required")
	}
	switch scope {
	case "read_only", "draft_only", "confirm_write", "full":
	default:
		return "", nil, fmt.Errorf("auth.CreateAPIToken: invalid scope %q", scope)
	}
	randPart, err := crypto.RandomToken(32)
	if err != nil {
		return "", nil, err
	}
	plain := "bry_" + randPart
	prefix := plain[:12]
	hash := crypto.SHA256Hex(plain)

	var expiresAt *time.Time
	if expiresInDays > 0 {
		t := time.Now().UTC().Add(time.Duration(expiresInDays) * 24 * time.Hour)
		expiresAt = &t
	}
	var allowedParam []uuid.UUID
	if len(allowedAccounts) > 0 {
		seenAcc := make(map[uuid.UUID]struct{}, len(allowedAccounts))
		deduped := make([]uuid.UUID, 0, len(allowedAccounts))
		for _, accID := range allowedAccounts {
			if accID == uuid.Nil {
				return "", nil, fmt.Errorf("auth.CreateAPIToken: invalid empty account id in allowed_account_ids")
			}
			if _, exists := seenAcc[accID]; !exists {
				seenAcc[accID] = struct{}{}
				deduped = append(deduped, accID)
			}
		}
		if cdb := s.coreDB(); cdb != nil {
			inExpr, _ := cdb.Dialect().InClause("id", 2, len(deduped))
			args := make([]any, 0, 1+len(deduped))
			args = append(args, userID)
			for _, id := range deduped {
				args = append(args, id)
			}
			var ownedCount int
			if err := cdb.QueryRow(ctx, `
				SELECT COUNT(DISTINCT id)
				FROM mail_accounts
				WHERE user_id = $1 AND `+inExpr, args...).Scan(&ownedCount); err != nil {
				return "", nil, fmt.Errorf("auth.CreateAPIToken: verify allowed accounts: %w", err)
			}
			if ownedCount != len(deduped) {
				return "", nil, fmt.Errorf("auth.CreateAPIToken: one or more allowed_account_ids do not belong to user")
			}
		}
		allowedParam = deduped
	}
	createdIP = strings.TrimSpace(createdIP)
	cdb := s.coreDB()
	if cdb == nil {
		return "", nil, fmt.Errorf("auth.CreateAPIToken: database unavailable")
	}

	tokenID := uuid.New()
	now := dbx.NowUTC()
	var out APIToken
	err = cdb.QueryRow(ctx, `
		INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, scope, allowed_account_ids, apply_privacy_filter, created_ip, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, name, token_prefix, scope, allowed_account_ids, apply_privacy_filter, created_ip, last_used_ip, last_used_ua, last_used_at, expires_at, revoked_at, created_at
	`, tokenID, userID, name, prefix, hash, scope, allowedParam, applyPrivacyFilter, createdIP, expiresAt, now).Scan(
		&out.ID, &out.Name, &out.TokenPrefix, &out.Scope, &out.AllowedAccountIDs, &out.ApplyPrivacyFilter,
		&out.CreatedIP, &out.LastUsedIP, &out.LastUsedUA, &out.LastUsedAt, &out.ExpiresAt, &out.RevokedAt, &out.CreatedAt,
	)
	if err != nil {
		return "", nil, fmt.Errorf("auth.CreateAPIToken: insert: %w", err)
	}
	return plain, &out, nil
}

func (s *Service) ListAPITokens(ctx context.Context, userID uuid.UUID) ([]APIToken, error) {
	cdb := s.coreDB()
	if s == nil || cdb == nil {
		return []APIToken{}, nil
	}
	rows, err := cdb.Query(ctx, `
		SELECT id, name, token_prefix, scope, allowed_account_ids, apply_privacy_filter, created_ip, last_used_ip, last_used_ua, last_used_at, expires_at, revoked_at, created_at
		FROM api_tokens
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("auth.ListAPITokens: %w", err)
	}
	defer rows.Close()
	out := make([]APIToken, 0)
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(
			&t.ID, &t.Name, &t.TokenPrefix, &t.Scope, &t.AllowedAccountIDs, &t.ApplyPrivacyFilter,
			&t.CreatedIP, &t.LastUsedIP, &t.LastUsedUA, &t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AdminListUserAPITokens 管理员查看指定用户全部 MCP API Token（含创建 IP、最后调用 IP 与 UA 取证字段）。
func (s *Service) AdminListUserAPITokens(ctx context.Context, targetUserID uuid.UUID) ([]APIToken, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, targetUserID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrUserNotFound
	}
	return s.ListAPITokens(ctx, targetUserID)
}

// AdminRevokeUserAPIToken 管理员吊销指定用户的单个 MCP API Token 并拒绝该 Token 待审批操作。
func (s *Service) AdminRevokeUserAPIToken(ctx context.Context, targetUserID, tokenID uuid.UUID) error {
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE api_tokens
		SET revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1 AND user_id = $2
	`, tokenID, targetUserID)
	if err != nil {
		return fmt.Errorf("auth.AdminRevokeUserAPIToken: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAPITokenNotFound
	}
	_, _ = s.db.Exec(ctx, `
		UPDATE mcp_pending_actions
		SET status = 'rejected', result_text = 'rejected: api token revoked by administrator', decided_at = now()
		WHERE token_id = $1 AND user_id = $2 AND status = 'pending'
	`, tokenID, targetUserID)
	return nil
}

// RevokeAllUserAPITokens 批量吊销指定用户全部未吊销的 MCP API Token 并拒绝关联的待审批操作（改密/重置密码/禁用账号联动调用）。
func (s *Service) RevokeAllUserAPITokens(ctx context.Context, userID uuid.UUID) (int, error) {
	cdb := s.coreDB()
	if s == nil || cdb == nil || userID == uuid.Nil {
		return 0, nil
	}
	now := dbx.NowUTC()
	tag, err := cdb.Exec(ctx, `
		UPDATE api_tokens
		SET revoked_at = $1
		WHERE user_id = $2 AND revoked_at IS NULL
	`, now, userID)
	if err != nil {
		return 0, fmt.Errorf("auth.RevokeAllUserAPITokens: %w", err)
	}
	_, _ = cdb.Exec(ctx, `
		UPDATE mcp_pending_actions
		SET status = 'rejected', result_text = 'rejected: credentials changed or user disabled', decided_at = $1
		WHERE user_id = $2 AND status = 'pending'
	`, now, userID)
	return int(tag.RowsAffected()), nil
}

// UpdateAPITokenPrivacyFilter 动态更新指定 API Token 的 MCP 只读隐私脱敏开关。
func (s *Service) UpdateAPITokenPrivacyFilter(ctx context.Context, userID, tokenID uuid.UUID, applyPrivacyFilter bool) error {
	cdb := s.coreDB()
	if cdb == nil {
		return fmt.Errorf("auth.UpdateAPITokenPrivacyFilter: database unavailable")
	}
	tag, err := cdb.Exec(ctx, `UPDATE api_tokens SET apply_privacy_filter = $1 WHERE id = $2 AND user_id = $3`, applyPrivacyFilter, tokenID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (s *Service) RevokeAPIToken(ctx context.Context, userID, tokenID uuid.UUID) error {
	cdb := s.coreDB()
	if cdb == nil {
		return fmt.Errorf("auth.RevokeAPIToken: database unavailable")
	}
	now := dbx.NowUTC()
	_, err := cdb.Exec(ctx, `UPDATE api_tokens SET revoked_at = $1 WHERE id = $2 AND user_id = $3`, now, tokenID, userID)
	if err == nil {
		_, _ = cdb.Exec(ctx, `
			UPDATE mcp_pending_actions
			SET status = 'rejected', result_text = 'rejected: api token revoked', decided_at = $1
			WHERE token_id = $2 AND user_id = $3 AND status = 'pending'
		`, now, tokenID, userID)
	}
	return err
}

func (s *Service) AuthenticateAPIToken(ctx context.Context, bearer string) (*TokenIdentity, error) {
	return s.AuthenticateAPITokenWithMeta(ctx, bearer, ClientIPFromContext(ctx), UserAgentFromContext(ctx))
}

func (s *Service) AuthenticateAPITokenWithMeta(ctx context.Context, bearer, clientIP, userAgent string) (*TokenIdentity, error) {
	if clientIP != "" {
		if err := s.CheckIPBlocked(ctx, clientIP); err != nil {
			return nil, err
		}
	}
	bearer = strings.TrimSpace(strings.TrimPrefix(bearer, "Bearer "))
	if bearer == "" {
		return nil, ErrInvalidCredentials
	}
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.AuthenticateAPIToken: database unavailable")
	}
	hash := crypto.SHA256Hex(bearer)
	var id TokenIdentity
	var expiresAt, revokedAt *time.Time
	var userActive bool
	err := cdb.QueryRow(ctx, `
		SELECT t.id, t.user_id, t.scope, t.allowed_account_ids, t.apply_privacy_filter, t.expires_at, t.revoked_at, u.is_active
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = $1
	`, hash).Scan(&id.TokenID, &id.UserID, &id.Scope, &id.AllowedAccountIDs, &id.ApplyPrivacyFilter, &expiresAt, &revokedAt, &userActive)
	if dbx.IsNoRows(err) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("auth.AuthenticateAPIToken: %w", err)
	}
	if !userActive || revokedAt != nil || (expiresAt != nil && time.Now().After(*expiresAt)) {
		return nil, ErrInvalidCredentials
	}

	// MCP Token 限流：每分钟最多 120 次调用（Redis 不可用时自动退回进程内定长桶）
	rlKey := "rl:mcp:" + id.TokenID.String()
	if s.rateIncr(ctx, rlKey, time.Minute) > 120 {
		return nil, ErrRateLimited
	}

	ua := strings.TrimSpace(userAgent)
	if len(ua) > 512 {
		ua = ua[:512]
	}
	_, _ = cdb.Exec(ctx, `
		UPDATE api_tokens
		SET last_used_at = $1,
		    last_used_ip = CASE WHEN $2 <> '' THEN $2 ELSE last_used_ip END,
		    last_used_ua = CASE WHEN $3 <> '' THEN $3 ELSE last_used_ua END
		WHERE id = $4
	`, dbx.NowUTC(), strings.TrimSpace(clientIP), ua, id.TokenID)
	return &id, nil
}
