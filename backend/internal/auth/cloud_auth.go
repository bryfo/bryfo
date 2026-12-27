package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"bryfo/internal/crypto"
	"bryfo/internal/i18n"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	gomail "github.com/wneessen/go-mail"
)

const (
	verificationCodeTTL    = 10 * time.Minute
	turnstileVerifyURL     = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	userActiveKeyPrefix    = "user:active:"
	verifySendIPRateMax    = 10
	verifySendEmailRateMax = 5
)

var (
	ErrTurnstileFailed   = errors.New("human verification failed")
	ErrEmailNotVerified  = errors.New("invalid or expired email verification code")
	ErrSMTPNotConfigured = errors.New("system transactional SMTP is not configured")
)

// TouchUserActivity 在 Redis 中节流刷新用户活跃 TTL 标记（供 Cloud 分级 IMAP IDLE 调度，30s 进程内防抖 + 零 DB/DNS 写放大）。
func (s *Service) TouchUserActivity(ctx context.Context, userID uuid.UUID) {
	if s == nil || s.rdb == nil || userID == uuid.Nil {
		return
	}
	now := time.Now()
	s.userActTouchMu.Lock()
	if s.memUserActTouch == nil {
		s.memUserActTouch = make(map[uuid.UUID]time.Time)
	}
	if last, ok := s.memUserActTouch[userID]; ok && now.Sub(last) < 30*time.Second {
		s.userActTouchMu.Unlock()
		return
	}
	if len(s.memUserActTouch) >= maxMemRateEntries {
		for k, ts := range s.memUserActTouch {
			if now.Sub(ts) >= 2*time.Minute {
				delete(s.memUserActTouch, k)
			}
		}
		if len(s.memUserActTouch) >= maxMemRateEntries {
			clear(s.memUserActTouch)
		}
	}
	s.memUserActTouch[userID] = now
	s.userActTouchMu.Unlock()

	mins := 30
	if s.cfg != nil && s.cfg.IDLEActiveWindowMinutes > 0 {
		mins = s.cfg.IDLEActiveWindowMinutes
	}
	if st := s.effectiveSettingsStore(); st != nil {
		var seed settings.ObservabilitySeed
		if s.cfg != nil {
			seed = settings.ObservabilitySeed{
				LogLevel:                       s.cfg.LogLevel,
				SentryDSN:                      s.cfg.SentryDSN,
				MetricsToken:                   s.cfg.MetricsToken,
				IDLEActiveWindowMinutes:        s.cfg.IDLEActiveWindowMinutes,
				IDLEOfflinePollIntervalMinutes: s.cfg.IDLEOfflinePollIntervalMinutes,
			}
		}
		if obs, err := st.ResolveObservabilityConfig(ctx, seed); err == nil && obs.IDLEActiveWindowMinutes > 0 {
			mins = obs.IDLEActiveWindowMinutes
		}
	}
	_ = s.rdb.Set(ctx, userActiveKeyPrefix+userID.String(), "1", time.Duration(mins)*time.Minute).Err()
}

// EffectiveTurnstileConfig resolves the active Cloudflare Turnstile configuration from database settings or .env seed.
func (s *Service) EffectiveTurnstileConfig(ctx context.Context) settings.TurnstileConfig {
	var seedSite, seedSecret string
	if s != nil && s.cfg != nil {
		seedSite = strings.TrimSpace(s.cfg.TurnstileSiteKey)
		seedSecret = strings.TrimSpace(s.cfg.TurnstileSecretKey)
	}
	if st := s.effectiveSettingsStore(); st != nil {
		if resolved, err := st.ResolveTurnstileConfig(ctx, seedSite, seedSecret); err == nil {
			return resolved
		}
	}
	source := "none"
	if seedSite != "" || seedSecret != "" {
		source = "env"
	}
	return settings.TurnstileConfig{
		SiteKey:   seedSite,
		SecretKey: seedSecret,
		SecretSet: seedSecret != "",
		Source:    source,
	}
}

// VerifyTurnstile 服务端向 Cloudflare 核验 Turnstile 人机令牌（接入 netguard.NewSafeHTTPClient）；未配置 Secret 时自动放行（兼容自托管）。
func (s *Service) VerifyTurnstile(ctx context.Context, token, remoteIP string) error {
	if s == nil {
		return nil
	}
	tc := s.EffectiveTurnstileConfig(ctx)
	secret := strings.TrimSpace(tc.SecretKey)
	if secret == "" {
		return nil
	}
	cli := netguard.NewSafeHTTPClient(8*time.Second, !s.isCloudMode(), 2)
	return verifyTurnstileEndpointWithClient(ctx, cli, turnstileVerifyURL, secret, strings.TrimSpace(token), strings.TrimSpace(remoteIP))
}

func verifyTurnstileEndpoint(ctx context.Context, endpoint, secret, token, remoteIP string) error {
	cli := netguard.NewSafeHTTPClient(8*time.Second, true, 2)
	return verifyTurnstileEndpointWithClient(ctx, cli, endpoint, secret, token, remoteIP)
}

func verifyTurnstileEndpointWithClient(ctx context.Context, cli *http.Client, endpoint, secret, token, remoteIP string) error {
	if token == "" {
		return ErrTurnstileFailed
	}
	form := url.Values{}
	form.Set("secret", secret)
	form.Set("response", token)
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ErrTurnstileFailed
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if cli == nil {
		cli = netguard.NewSafeHTTPClient(8*time.Second, false, 2)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTurnstileFailed, err)
	}
	defer resp.Body.Close()

	var parsed struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || !parsed.Success {
		return ErrTurnstileFailed
	}
	return nil
}

func generateSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func hashVerificationCode(email, purpose, code string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email)) + ":" + purpose + ":" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

func formatVerificationEmail(locale, purpose, code string) (string, string) {
	if i18n.Normalize(locale) == i18n.LocaleZH {
		if purpose == "reset_password" {
			return "Bryfo 重置密码验证码",
				fmt.Sprintf("您的 Bryfo 重置密码 6 位验证码为：%s\n\n验证码 10 分钟内有效。如非本人操作，请忽略此邮件。", code)
		}
		return "Bryfo 邮箱注册验证码",
			fmt.Sprintf("欢迎注册 Bryfo！您的 6 位邮箱验证码为：%s\n\n验证码 10 分钟内有效。", code)
	}
	if purpose == "reset_password" {
		return "Bryfo Password Reset Code",
			fmt.Sprintf("Your Bryfo password reset verification code is: %s\n\nThis code expires in 10 minutes. If you did not request this, you can safely ignore this email.", code)
	}
	return "Bryfo Email Verification Code",
		fmt.Sprintf("Welcome to Bryfo! Your 6-digit registration verification code is: %s\n\nThis code expires in 10 minutes.", code)
}

func (s *Service) resolveSystemSMTPConfig(ctx context.Context) (*settings.SystemSMTPConfig, error) {
	if st := s.effectiveSettingsStore(); st != nil {
		cfg, err := st.GetSystemSMTPConfig(ctx)
		if err != nil {
			return nil, err
		}
		if cfg != nil && strings.TrimSpace(cfg.Host) != "" {
			return cfg, nil
		}
	}
	if s == nil || s.cfg == nil || strings.TrimSpace(s.cfg.SystemSMTPHost) == "" {
		return nil, ErrSMTPNotConfigured
	}
	port := s.cfg.SystemSMTPPort
	if port <= 0 {
		port = 587
	}
	sec := strings.ToLower(strings.TrimSpace(s.cfg.SystemSMTPSecurity))
	if sec == "" {
		sec = "starttls"
	}
	return &settings.SystemSMTPConfig{
		Host:        strings.TrimSpace(s.cfg.SystemSMTPHost),
		Port:        port,
		Username:    strings.TrimSpace(s.cfg.SystemSMTPUsername),
		Password:    s.cfg.SystemSMTPPassword,
		HasPassword: s.cfg.SystemSMTPPassword != "",
		From:        strings.TrimSpace(s.cfg.SystemSMTPFrom),
		Security:    sec,
		Source:      "env",
	}, nil
}

// HasSystemSMTP 判断系统事务 SMTP（数据库热配置或 .env）是否已配置可用。
func (s *Service) HasSystemSMTP(ctx context.Context) bool {
	cfg, err := s.resolveSystemSMTPConfig(ctx)
	return err == nil && cfg != nil && strings.TrimSpace(cfg.Host) != ""
}

func isApprovedSidecarSMTPTarget(host string, port int) bool {
	return settings.IsApprovedSidecarSMTPTarget(host, port)
}

func (s *Service) resolveSidecarSMTPTLSServerName(ctx context.Context, fallbackHost string) string {
	st := s.effectiveSettingsStore()
	if st == nil {
		return fallbackHost
	}
	raw, ok, err := st.Get(ctx, "mailserver_config")
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return fallbackHost
	}
	var doc struct {
		Config struct {
			PublicHostname string `json:"public_hostname"`
			InternalSMTP   struct {
				TLSServerName string `json:"tls_server_name"`
			} `json:"internal_smtp"`
		} `json:"config"`
	}
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return fallbackHost
	}
	if sni := strings.TrimSpace(doc.Config.InternalSMTP.TLSServerName); sni != "" {
		return sni
	}
	if pub := strings.TrimSpace(doc.Config.PublicHostname); pub != "" {
		return pub
	}
	return fallbackHost
}

func (s *Service) sendSystemEmail(ctx context.Context, toEmail, subject, bodyText string) error {
	return s.sendSystemMailMessage(ctx, toEmail, subject, bodyText, "")
}

// SendSystemHTMLMail sends a transactional system email with RFC 2046 text/plain + optional text/html
// multipart/alternative bodies, honoring sidecar SMTP allowlists, SNI resolution, and STARTTLS verification.
func (s *Service) SendSystemHTMLMail(ctx context.Context, toEmail, subject, textBody, htmlBody string) error {
	return s.sendSystemMailMessage(ctx, toEmail, subject, textBody, htmlBody)
}

func (s *Service) sendSystemMailMessage(ctx context.Context, toEmail, subject, bodyText, bodyHTML string) error {
	toEmail = strings.TrimSpace(toEmail)
	if toEmail == "" || strings.ContainsAny(toEmail, "\r\n\x00") {
		return fmt.Errorf("auth.sendSystemEmail: invalid recipient email address")
	}
	smtpCfg, err := s.resolveSystemSMTPConfig(ctx)
	if err != nil {
		return err
	}
	sidecarApproved := isApprovedSidecarSMTPTarget(smtpCfg.Host, smtpCfg.Port)
	allowPrivate := !s.isCloudMode() || sidecarApproved
	if err := netguard.ValidateHostPort(ctx, smtpCfg.Host, smtpCfg.Port, allowPrivate); err != nil {
		return fmt.Errorf("auth.sendSystemEmail: invalid smtp target %s:%d: %w", smtpCfg.Host, smtpCfg.Port, err)
	}
	tlsServerName := strings.TrimSpace(smtpCfg.Host)
	if sidecarApproved {
		tlsServerName = s.resolveSidecarSMTPTLSServerName(ctx, tlsServerName)
	}

	from := strings.TrimSpace(smtpCfg.From)
	if from == "" {
		from = strings.TrimSpace(smtpCfg.Username)
	}
	if from == "" {
		from = "noreply@bryfo.local"
	}

	msg := gomail.NewMsg()
	if err := msg.From(from); err != nil {
		return fmt.Errorf("auth.sendSystemEmail: from: %w", err)
	}
	if err := msg.To(toEmail); err != nil {
		return fmt.Errorf("auth.sendSystemEmail: to: %w", err)
	}
	msg.Subject(strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(subject))
	msg.SetBodyString(gomail.TypeTextPlain, bodyText)
	if strings.TrimSpace(bodyHTML) != "" {
		msg.AddAlternativeString(gomail.TypeTextHTML, bodyHTML)
	}

	baseDial := netguard.NewSafeDialContext(15*time.Second, allowPrivate)
	opts := []gomail.Option{
		gomail.WithPort(smtpCfg.Port),
		gomail.WithTimeout(15 * time.Second),
	}
	switch strings.ToLower(strings.TrimSpace(smtpCfg.Security)) {
	case "tls", "ssl":
		tlsDial := func(dCtx context.Context, network, addr string) (net.Conn, error) {
			rawConn, dErr := baseDial(dCtx, network, addr)
			if dErr != nil {
				return nil, dErr
			}
			tlsConn := tls.Client(rawConn, &tls.Config{
				ServerName: tlsServerName,
				MinVersion: tls.VersionTLS12,
			})
			if hErr := tlsConn.HandshakeContext(dCtx); hErr != nil {
				_ = rawConn.Close()
				return nil, hErr
			}
			return tlsConn, nil
		}
		opts = append(opts, gomail.WithSSL(), gomail.WithDialContextFunc(tlsDial))
	case "none":
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS), gomail.WithDialContextFunc(baseDial))
	default:
		opts = append(opts,
			gomail.WithTLSPolicy(gomail.TLSMandatory),
			gomail.WithTLSConfig(&tls.Config{ServerName: tlsServerName, MinVersion: tls.VersionTLS12}),
			gomail.WithDialContextFunc(baseDial),
		)
	}
	if strings.TrimSpace(smtpCfg.Username) != "" {
		opts = append(opts,
			gomail.WithSMTPAuth(gomail.SMTPAuthPlain),
			gomail.WithUsername(strings.TrimSpace(smtpCfg.Username)),
			gomail.WithPassword(smtpCfg.Password),
		)
	}

	cli, err := gomail.NewClient(smtpCfg.Host, opts...)
	if err != nil {
		return fmt.Errorf("auth.sendSystemEmail: new client: %w", err)
	}
	if err := cli.DialAndSendWithContext(ctx, msg); err != nil {
		return fmt.Errorf("auth.sendSystemEmail: send: %w", err)
	}
	return nil
}

// SendTestSystemEmail 供管理后台「发送测试邮件」按钮调用，使用当前生效的数据库热配置（或 .env 回退）SMTP 发送连通性测试邮件。
func (s *Service) SendTestSystemEmail(ctx context.Context, toEmail string) error {
	toEmail = strings.TrimSpace(toEmail)
	if toEmail == "" || strings.ContainsAny(toEmail, "\r\n\x00") {
		return fmt.Errorf("invalid recipient email address")
	}
	parsed, err := mail.ParseAddress(toEmail)
	if err != nil || parsed.Address == "" {
		return fmt.Errorf("invalid recipient email address: %w", err)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	subject := "Bryfo System Transactional SMTP Test"
	body := fmt.Sprintf("This is a transactional SMTP connectivity test email sent from your Bryfo admin console.\n\nTime (UTC): %s\n", nowStr)
	if i18n.FromContext(ctx) == i18n.LocaleZH {
		subject = "Bryfo 系统事务邮件测试"
		body = fmt.Sprintf("这是一封来自 Bryfo 管理后台的系统事务 SMTP 连通性测试邮件。\n\nTime (UTC): %s\n", nowStr)
	}
	return s.sendSystemEmail(ctx, parsed.Address, subject, body)
}

// SendVerificationCode 生成 6 位一次性验证码（哈希存库 + 邮箱域名黑名单拦截 + IP/邮箱双维限流）并通过系统 SMTP 发送中英模板邮件。
func (s *Service) SendVerificationCode(ctx context.Context, rawEmail, purpose, clientIP string) error {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	if email == "" || !strings.Contains(email, "@") {
		return fmt.Errorf("invalid email address")
	}
	if purpose != "register" && purpose != "reset_password" {
		return fmt.Errorf("invalid verification purpose")
	}
	if clientIP != "" {
		if err := s.CheckIPBlocked(ctx, clientIP); err != nil {
			return err
		}
	}
	if purpose == "register" {
		if err := s.CheckEmailDomainBlocked(ctx, email); err != nil {
			return err
		}
	}
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}

	// IP + Email 双维度防刷限流（Redis 异常或 nil 时自动回退进程内带容量上限计数桶）
	if clientIP != "" {
		if s.rateIncr(ctx, "rl:vcode:ip:"+clientIP, 10*time.Minute) > verifySendIPRateMax {
			return ErrRateLimited
		}
	}
	if s.rateIncr(ctx, "rl:vcode:email:"+email, 10*time.Minute) > verifySendEmailRateMax {
		return ErrRateLimited
	}

	if purpose == "reset_password" {
		var exists bool
		_ = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE email = $1 AND is_active = TRUE)`, email).Scan(&exists)
		if !exists {
			// 不暴露邮箱是否已注册，直接静默返回成功防止账号枚举
			return nil
		}
	}

	code, err := generateSixDigitCode()
	if err != nil {
		return err
	}
	hash := hashVerificationCode(email, purpose, code)
	exp := time.Now().UTC().Add(verificationCodeTTL)

	if _, err := s.db.Exec(ctx, `
		INSERT INTO auth_verification_tokens (email, purpose, code_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, email, purpose, hash, exp); err != nil {
		return fmt.Errorf("auth.SendVerificationCode: insert: %w", err)
	}

	subject, body := formatVerificationEmail(i18n.FromContext(ctx), purpose, code)
	return s.sendSystemEmail(ctx, email, subject, body)
}

// VerifyAndConsumeCode 原子核验并消费 6 位验证码（带最大尝试次数防暴破与锁定审计）。
func (s *Service) VerifyAndConsumeCode(ctx context.Context, rawEmail, purpose, rawCode string) error {
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	code := strings.TrimSpace(rawCode)
	if email == "" || len(code) != 6 {
		return ErrEmailNotVerified
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		id          uuid.UUID
		codeHash    string
		attempts    int
		maxAttempts int
		expiresAt   time.Time
	)
	err = tx.QueryRow(ctx, `
		SELECT id, code_hash, attempts, max_attempts, expires_at
		FROM auth_verification_tokens
		WHERE email = $1 AND purpose = $2 AND consumed_at IS NULL
		ORDER BY created_at DESC
		LIMIT 1
		FOR UPDATE
	`, email, purpose).Scan(&id, &codeHash, &attempts, &maxAttempts, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrEmailNotVerified
	}
	if err != nil {
		return err
	}
	if time.Now().UTC().After(expiresAt) || attempts >= maxAttempts {
		return ErrEmailNotVerified
	}

	gotHash := hashVerificationCode(email, purpose, code)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(codeHash)) != 1 {
		newAttempts := attempts + 1
		_, _ = tx.Exec(ctx, `UPDATE auth_verification_tokens SET attempts = $2 WHERE id = $1`, id, newAttempts)
		_ = tx.Commit(ctx)
		if newAttempts >= maxAttempts {
			s.RecordAudit(ctx, AuditEvent{
				ActorEmail: email,
				Action:     "security.vcode.locked",
				TargetType: "verification_token",
				TargetID:   id.String(),
				IPAddress:  ClientIPFromContext(ctx),
				UserAgent:  UserAgentFromContext(ctx),
				Status:     "failure",
				Metadata: map[string]any{
					"purpose":      purpose,
					"max_attempts": maxAttempts,
				},
			})
		}
		return ErrEmailNotVerified
	}

	if _, err := tx.Exec(ctx, `UPDATE auth_verification_tokens SET consumed_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RegisterWithVerification 校验邮箱域名黑名单与验证码后完成开放注册（RegisterOpen 的语义化别名）。
func (s *Service) RegisterWithVerification(ctx context.Context, rawEmail, displayName, password, verifyCode string, requireEmailVerify bool) (*SessionData, *User, error) {
	return s.RegisterOpen(ctx, rawEmail, displayName, password, verifyCode, requireEmailVerify)
}

// RegisterOpen 面向 Cloud 开放自助注册（免邀请码；拦截黑名单邮箱域名并按站点策略校验 6 位邮箱验证码）并直接签发登录会话。
func (s *Service) RegisterOpen(ctx context.Context, rawEmail, displayName, password, verifyCode string, requireEmailVerify bool) (*SessionData, *User, error) {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	if email == "" || !strings.Contains(email, "@") {
		return nil, nil, fmt.Errorf("invalid email address")
	}
	if err := s.CheckEmailDomainBlocked(ctx, email); err != nil {
		return nil, nil, err
	}
	if err := ValidatePassword(password); err != nil {
		return nil, nil, err
	}
	if s.db == nil {
		return nil, nil, ErrFeatureUnavailableInLocalMode
	}
	if requireEmailVerify {
		if err := s.VerifyAndConsumeCode(ctx, email, "register", verifyCode); err != nil {
			return nil, nil, err
		}
	}

	hash, err := crypto.HashPassword(password)
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = strings.Split(email, "@")[0]
	}

	var verifiedAt *time.Time
	if requireEmailVerify {
		t := time.Now().UTC()
		verifiedAt = &t
	}

	var u User
	err = s.db.QueryRow(ctx, `
		INSERT INTO users (email, display_name, password_hash, role, is_active, email_verified_at)
		VALUES ($1, $2, $3, 'member', TRUE, $4)
		RETURNING id, email, display_name, role, totp_enabled, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
	`, email, name, hash, verifiedAt).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &u.HasPassword, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique") {
			return nil, nil, ErrEmailExists
		}
		return nil, nil, fmt.Errorf("auth.RegisterOpen: %w", err)
	}
	sess, err := s.createSessionWithMeta(ctx, &u, ClientIPFromContext(ctx), UserAgentFromContext(ctx), "register")
	if err != nil {
		return nil, nil, err
	}
	return sess, &u, nil
}

// ResetPasswordWithCode 校验邮箱找回密码验证码、更新 Argon2id 哈希并吊销该用户所有活跃会话与全部 MCP api_tokens。
func (s *Service) ResetPasswordWithCode(ctx context.Context, rawEmail, verifyCode, newPassword string) error {
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	if err := s.VerifyAndConsumeCode(ctx, email, "reset_password", verifyCode); err != nil {
		return err
	}
	hash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	var userID uuid.UUID
	err = s.db.QueryRow(ctx, `
		UPDATE users
		SET password_hash = $2, updated_at = now()
		WHERE email = $1 AND is_active = TRUE
		RETURNING id
	`, email, hash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	_, _ = s.RevokeAllUserSessionsWithReason(ctx, userID, "password_reset")
	_, _ = s.RevokeAllUserAPITokens(ctx, userID)
	s.invalidateUserStateCache(ctx, userID)
	s.notifyUserDisconnect(ctx, userID)
	return nil
}
