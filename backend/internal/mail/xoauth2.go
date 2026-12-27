package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/dbx"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/emersion/go-sasl"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"golang.org/x/oauth2/microsoft"
)

const (
	oauthLockTTL         = 30 * time.Second
	oauthLockWaitTimeout = 10 * time.Second
)

var oauthUnlockLua = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

// xoauth2Client 实现 Google / Microsoft 标准的 IMAP XOAUTH2 SASL 认证协议。
type xoauth2Client struct {
	username string
	token    string
	failed   bool
}

func NewXOAUTH2Client(username, accessToken string) sasl.Client {
	return &xoauth2Client{username: username, token: accessToken}
}

func (a *xoauth2Client) Start() (mech string, ir []byte, err error) {
	ir = []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", a.username, a.token))
	return "XOAUTH2", ir, nil
}

func (a *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	if a.failed {
		return nil, fmt.Errorf("xoauth2 authentication rejected: %s", string(challenge))
	}
	a.failed = true
	// 按 XOAUTH2 规范，遇到服务端错误 challenge 时发空响应让服务端返回最终 NO 错误消息
	return []byte{}, nil
}

type MailOAuthProviderInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type MailOAuthState struct {
	UserID   uuid.UUID `json:"user_id"`
	Provider string    `json:"provider"`
	Desktop  bool      `json:"desktop,omitempty"`
}

func (s *Service) SetOAuthConfig(cfg *config.Config) {
	s.oauthCfg = cfg
}

func (s *Service) effectiveMailOAuthConfig(ctx context.Context) settings.MailOAuthConfig {
	var seed settings.MailOAuthSeed
	if s != nil && s.oauthCfg != nil {
		seed = settings.MailOAuthSeed{
			GoogleClientID:        s.oauthCfg.GoogleOAuthClientID,
			GoogleClientSecret:    s.oauthCfg.GoogleOAuthClientSecret,
			MicrosoftClientID:     s.oauthCfg.MicrosoftOAuthClientID,
			MicrosoftClientSecret: s.oauthCfg.MicrosoftOAuthClientSecret,
		}
	}
	if s != nil && s.settingsStore != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if resolved, err := s.settingsStore.ResolveMailOAuthConfig(ctx, seed); err == nil {
			return resolved
		}
	}
	return settings.MailOAuthConfig{
		GoogleClientID:        seed.GoogleClientID,
		GoogleClientSecret:    seed.GoogleClientSecret,
		GoogleSecretSet:       seed.GoogleClientSecret != "",
		MicrosoftClientID:     seed.MicrosoftClientID,
		MicrosoftClientSecret: seed.MicrosoftClientSecret,
		MicrosoftSecretSet:    seed.MicrosoftClientSecret != "",
	}
}

func (s *Service) MailOAuthProviders() []MailOAuthProviderInfo {
	oc := s.effectiveMailOAuthConfig(context.Background())
	return []MailOAuthProviderInfo{
		{
			ID:      "google",
			Name:    "Google (Gmail)",
			Enabled: strings.TrimSpace(oc.GoogleClientID) != "" && (strings.TrimSpace(oc.GoogleClientSecret) != "" || oc.GoogleSecretSet),
		},
		{
			ID:      "microsoft",
			Name:    "Microsoft (Outlook / M365)",
			Enabled: strings.TrimSpace(oc.MicrosoftClientID) != "" && (strings.TrimSpace(oc.MicrosoftClientSecret) != "" || oc.MicrosoftSecretSet),
		},
	}
}

func (s *Service) oauth2ConfigFor(provider string) (*oauth2.Config, error) {
	oc := s.effectiveMailOAuthConfig(context.Background())
	appPublicURL := ""
	if s != nil && s.oauthCfg != nil {
		appPublicURL = strings.TrimRight(strings.TrimSpace(s.oauthCfg.AppPublicURL), "/")
	}
	switch provider {
	case "google", "xoauth2_google":
		if strings.TrimSpace(oc.GoogleClientID) == "" || strings.TrimSpace(oc.GoogleClientSecret) == "" {
			return nil, fmt.Errorf("google oauth is not configured")
		}
		return &oauth2.Config{
			ClientID:     strings.TrimSpace(oc.GoogleClientID),
			ClientSecret: strings.TrimSpace(oc.GoogleClientSecret),
			RedirectURL:  appPublicURL + "/api/v1/accounts/oauth/google/callback",
			Endpoint:     google.Endpoint,
			Scopes: []string{
				"https://mail.google.com/",
				"openid",
				"email",
				"profile",
			},
		}, nil
	case "microsoft", "xoauth2_microsoft":
		if strings.TrimSpace(oc.MicrosoftClientID) == "" || strings.TrimSpace(oc.MicrosoftClientSecret) == "" {
			return nil, fmt.Errorf("microsoft oauth is not configured")
		}
		return &oauth2.Config{
			ClientID:     strings.TrimSpace(oc.MicrosoftClientID),
			ClientSecret: strings.TrimSpace(oc.MicrosoftClientSecret),
			RedirectURL:  appPublicURL + "/api/v1/accounts/oauth/microsoft/callback",
			Endpoint:     microsoft.AzureADEndpoint("common"),
			Scopes: []string{
				"offline_access",
				"openid",
				"email",
				"profile",
				"https://outlook.office.com/IMAP.AccessAsUser.All",
				"https://outlook.office.com/SMTP.Send",
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported oauth mail provider %q", provider)
	}
}

func (s *Service) oauthContext(ctx context.Context) context.Context {
	safeClient := netguard.NewSafeHTTPClient(15*time.Second, s.allowPrivateServers, 3)
	return context.WithValue(ctx, oauth2.HTTPClient, safeClient)
}

func (s *Service) hasReconnectableOAuthAccount(ctx context.Context, userID uuid.UUID, provider string) bool {
	if s.db == nil || userID == uuid.Nil {
		return false
	}
	authType := "xoauth2_google"
	if provider == "microsoft" || provider == "xoauth2_microsoft" {
		authType = "xoauth2_microsoft"
	}
	var exists bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM mail_accounts
			WHERE user_id = $1 AND auth_type = $2 AND sync_status = 'auth_required'
		)
	`, userID, authType).Scan(&exists)
	return err == nil && exists
}

func (s *Service) StartMailOAuth(ctx context.Context, userID uuid.UUID, provider string) (string, error) {
	return s.StartMailOAuthWithOptions(ctx, userID, provider, false)
}

func (s *Service) StartMailOAuthWithOptions(ctx context.Context, userID uuid.UUID, provider string, desktop bool) (string, error) {
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return "", err
	}
	oc, err := s.oauth2ConfigFor(provider)
	if err != nil {
		return "", err
	}
	if s.accountQuotaChecker != nil {
		if err := s.accountQuotaChecker(ctx, userID); err != nil {
			if !s.hasReconnectableOAuthAccount(ctx, userID, provider) {
				return "", err
			}
		}
	}
	state, err := crypto.RandomToken(24)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(MailOAuthState{UserID: userID, Provider: provider, Desktop: desktop})
	if s.rdb != nil {
		if err := s.rdb.Set(ctx, "oauth:mail:"+state, raw, 10*time.Minute).Err(); err != nil {
			return "", fmt.Errorf("mail.StartMailOAuth: store state: %w", err)
		}
	} else if s.localKV != nil {
		s.localKV.Set("oauth:mail:"+state, raw, 10*time.Minute)
	} else {
		return "", fmt.Errorf("mail.StartMailOAuth: oauth state store unavailable")
	}
	return oc.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent")), nil
}

func (s *Service) CompleteMailOAuth(ctx context.Context, provider, state, code string) (*Account, error) {
	acc, _, err := s.CompleteMailOAuthWithMeta(ctx, provider, state, code)
	return acc, err
}

func (s *Service) CompleteMailOAuthWithMeta(ctx context.Context, provider, state, code string) (*Account, bool, error) {
	if state == "" || code == "" {
		return nil, false, fmt.Errorf("mail.CompleteMailOAuth: missing state or code")
	}
	var raw []byte
	if s.rdb != nil {
		var err error
		raw, err = s.rdb.GetDel(ctx, "oauth:mail:"+state).Bytes()
		if err != nil {
			return nil, false, fmt.Errorf("mail.CompleteMailOAuth: invalid or expired state")
		}
	} else if s.localKV != nil {
		var ok bool
		raw, ok = s.localKV.GetDel("oauth:mail:" + state)
		if !ok {
			return nil, false, fmt.Errorf("mail.CompleteMailOAuth: invalid or expired state")
		}
	} else {
		return nil, false, fmt.Errorf("mail.CompleteMailOAuth: invalid or expired state")
	}
	var st MailOAuthState
	if err := json.Unmarshal(raw, &st); err != nil || st.Provider != provider {
		return nil, false, fmt.Errorf("mail.CompleteMailOAuth: mismatched state")
	}
	isDesktop := st.Desktop
	if err := s.ensureUserActive(ctx, st.UserID); err != nil {
		return nil, isDesktop, err
	}

	oc, err := s.oauth2ConfigFor(provider)
	if err != nil {
		return nil, isDesktop, err
	}
	octx := s.oauthContext(ctx)
	tok, err := oc.Exchange(octx, code)
	if err != nil {
		return nil, isDesktop, fmt.Errorf("mail.CompleteMailOAuth: exchange code: %w", err)
	}

	email, displayName, err := resolveOAuthUserInfo(octx, oc, tok, provider)
	if err != nil {
		return nil, isDesktop, fmt.Errorf("mail.CompleteMailOAuth: fetch profile: %w", err)
	}

	acc, err := s.upsertMailOAuthAccount(ctx, st.UserID, provider, email, displayName, tok)
	return acc, isDesktop, err
}

func (s *Service) upsertMailOAuthAccount(ctx context.Context, userID uuid.UUID, provider, email, displayName string, tok *oauth2.Token) (*Account, error) {
	st := MailOAuthState{UserID: userID, Provider: provider}

	presetID := "gmail"
	authType := "xoauth2_google"
	if provider == "microsoft" {
		presetID = "outlook"
		authType = "xoauth2_microsoft"
	}
	preset, _ := FindPreset(presetID)
	if err := netguard.ValidateHostPort(ctx, preset.IMAPHost, preset.IMAPPort, s.allowPrivateServers); err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: invalid imap server: %w", err)
	}
	if err := netguard.ValidateHostPort(ctx, preset.SMTPHost, preset.SMTPPort, s.allowPrivateServers); err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: invalid smtp server: %w", err)
	}

	// Pre-fetch billing quota policy outside tx to avoid nested pool queries while holding a tx.
	var inGrace bool
	var maxAccounts int
	if s.accountQuotaPolicy != nil {
		var pErr error
		inGrace, maxAccounts, pErr = s.accountQuotaPolicy(ctx, st.UserID)
		if pErr != nil {
			return nil, pErr
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockUID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1`+tx.Dialect().ForUpdate(), st.UserID).Scan(&lockUID); err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: lock user: %w", err)
	}
	if err := checkManagedAddressConflictTx(ctx, tx, st.UserID, email); err != nil {
		return nil, err
	}

	var alreadyExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mail_accounts WHERE user_id = $1 AND email = $2)`, st.UserID, email).Scan(&alreadyExists); err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: check existing account: %w", err)
	}
	if !alreadyExists {
		if s.accountQuotaPolicy != nil {
			if inGrace {
				return nil, billing.ErrGracePeriodReadOnly
			}
			if maxAccounts > 0 {
				var usedSlots int
				var qErr error
				if tx.Dialect().IsSQLite() {
					qErr = tx.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, st.UserID).Scan(&usedSlots)
				} else {
					qErr = tx.QueryRow(ctx, `
						SELECT (SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1)
						     + (SELECT COUNT(*) FROM managed_mailboxes WHERE user_id = $1 AND mail_account_id IS NULL AND status IN ('provisioning', 'failed'))
					`, st.UserID).Scan(&usedSlots)
				}
				if qErr != nil {
					return nil, fmt.Errorf("mail.CompleteMailOAuth: count quota: %w", qErr)
				}
				if usedSlots >= maxAccounts {
					return nil, billing.ErrAccountQuotaExceeded
				}
			}
		} else if s.accountQuotaChecker != nil {
			if err := s.accountQuotaChecker(ctx, st.UserID); err != nil {
				return nil, err
			}
		}
	}

	secretBytes, err := json.Marshal(AccountSecret{
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		Expiry:       tok.Expiry,
	})
	if err != nil {
		return nil, err
	}
	keyVer, secretEnc, err := s.keyring.Encrypt(secretBytes)
	if err != nil {
		return nil, err
	}

	if displayName == "" {
		displayName = email
	}

	var acc Account
	var aliasesRaw []byte
	now := dbx.NowUTC()
	err = tx.QueryRow(ctx, `
		INSERT INTO mail_accounts (
			id, user_id, email, display_name, provider_preset, auth_type,
			imap_host, imap_port, imap_security,
			smtp_host, smtp_port, smtp_security,
			username, secret_key_version, secret_enc,
			server_saves_sent, color_hex, sync_status, is_managed, created_at, updated_at
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,'idle',FALSE,$18,$18)
		ON CONFLICT (user_id, email) DO UPDATE
			SET auth_type = EXCLUDED.auth_type,
			    secret_key_version = EXCLUDED.secret_key_version,
			    secret_enc = EXCLUDED.secret_enc,
			    sync_status = 'idle',
			    last_error = NULL,
			    updated_at = $18
		WHERE mail_accounts.is_managed = FALSE
		RETURNING id, user_id, email, display_name, provider_preset, auth_type,
		          imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
		          username, server_saves_sent, color_hex, sync_status, last_error, last_sync_at, created_at,
		          signature_html, signature_text, send_as_aliases, undo_send_seconds, is_managed
	`,
		uuid.New(), st.UserID, email, displayName, presetID, authType,
		preset.IMAPHost, preset.IMAPPort, preset.IMAPSecurity,
		preset.SMTPHost, preset.SMTPPort, preset.SMTPSecurity,
		email, keyVer, secretEnc,
		preset.ServerSavesSent, preset.DefaultColor, now,
	).Scan(
		&acc.ID, &acc.UserID, &acc.Email, &acc.DisplayName, &acc.ProviderPreset, &acc.AuthType,
		&acc.IMAPHost, &acc.IMAPPort, &acc.IMAPSecurity, &acc.SMTPHost, &acc.SMTPPort, &acc.SMTPSecurity,
		&acc.Username, &acc.ServerSavesSent, &acc.ColorHex, &acc.SyncStatus, &acc.LastError, &acc.LastSyncAt, &acc.CreatedAt,
		&acc.SignatureHTML, &acc.SignatureText, &aliasesRaw, &acc.UndoSendSeconds, &acc.IsManaged,
	)
	if dbx.IsNoRows(err) {
		return nil, ErrManagedAccountConflict
	}
	if err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: upsert account: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("mail.CompleteMailOAuth: commit: %w", err)
	}
	acc.SendAsAliases = decodeStringSliceJSON(aliasesRaw)

	if !alreadyExists {
		s.notifyFirstAccountConnectedIfNeeded(ctx, st.UserID)
	}
	s.publishIDLEControl(ctx, "watch", st.UserID, acc.ID)
	if s.onAdded != nil {
		s.onAdded(acc)
	}
	if s.notifier != nil {
		_ = s.notifier.EnqueueSync(ctx, st.UserID, acc.ID)
	}
	return &acc, nil
}

func (s *Service) oauthAccountMutex(accountID uuid.UUID) *sync.Mutex {
	s.oauthMu.Lock()
	defer s.oauthMu.Unlock()
	if s.oauthLocks == nil {
		s.oauthLocks = make(map[uuid.UUID]*sync.Mutex)
	}
	mu, ok := s.oauthLocks[accountID]
	if !ok {
		mu = &sync.Mutex{}
		s.oauthLocks[accountID] = mu
	}
	return mu
}

func (s *Service) acquireOAuthDistLock(ctx context.Context, accountID uuid.UUID) (func(), error) {
	if s.rdb == nil {
		return func() {}, nil
	}
	lockKey := "lock:oauth:" + accountID.String()
	lockVal := uuid.NewString()
	deadline := time.Now().Add(oauthLockWaitTimeout)

	for {
		ok, err := s.rdb.SetNX(ctx, lockKey, lockVal, oauthLockTTL).Result()
		if err != nil {
			// If Redis is momentarily unreachable, fall back to in-process lock rather than failing auth.
			return func() {}, nil
		}
		if ok {
			return func() {
				_, _ = oauthUnlockLua.Run(context.Background(), s.rdb, []string{lockKey}, lockVal).Result()
			}, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timeout waiting for oauth refresh lock for account %s", accountID)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}
}

func (s *Service) resolveValidSecret(ctx context.Context, acc *Account, sec *AccountSecret) (string, error) {
	if acc.AuthType == "password" || acc.AuthType == "" {
		return sec.Password, nil
	}
	// 令牌距离过期还有 2 分钟以上直接复用
	if sec.AccessToken != "" && time.Until(sec.Expiry) > 2*time.Minute {
		return sec.AccessToken, nil
	}

	// 按 account_id 加进程内互斥锁 + Redis 分布式锁（lock:oauth:<accountID>），保护 Rotating Refresh Token
	accMu := s.oauthAccountMutex(acc.ID)
	accMu.Lock()
	defer accMu.Unlock()

	releaseDist, err := s.acquireOAuthDistLock(ctx, acc.ID)
	if err != nil {
		return "", err
	}
	defer releaseDist()

	// 拿锁后重读 DB 确认未被其他协程/实例刷新过
	currentSec := sec
	if s.oauthReloadSecretFn != nil {
		if fresh, err := s.oauthReloadSecretFn(ctx, acc.UserID, acc.ID); err == nil && fresh != nil {
			currentSec = fresh
		}
	} else if s.db != nil {
		if _, freshSec, err := s.GetAccountWithSecret(ctx, acc.UserID, acc.ID); err == nil && freshSec != nil {
			currentSec = freshSec
		}
	}
	if currentSec.AccessToken != "" && time.Until(currentSec.Expiry) > 2*time.Minute {
		*sec = *currentSec
		return currentSec.AccessToken, nil
	}
	if currentSec.RefreshToken == "" {
		return "", errors.New("oauth refresh token missing; please reconnect account")
	}

	var newTok *oauth2.Token
	if s.oauthRefreshTokenFn != nil {
		newTok, err = s.oauthRefreshTokenFn(ctx, acc, currentSec)
	} else {
		oc, cfgErr := s.oauth2ConfigFor(acc.AuthType)
		if cfgErr != nil {
			return "", cfgErr
		}
		octx := s.oauthContext(ctx)
		src := oc.TokenSource(octx, &oauth2.Token{
			AccessToken:  currentSec.AccessToken,
			RefreshToken: currentSec.RefreshToken,
			Expiry:       currentSec.Expiry,
		})
		newTok, err = src.Token()
	}
	if err != nil {
		errMsg := "oauth token refresh failed: " + err.Error()
		if s.db != nil {
			s.setSyncStatus(ctx, acc.UserID, acc.ID, "auth_required", &errMsg)
		}
		return "", fmt.Errorf("refresh oauth token for %s: %w", acc.Email, err)
	}

	if newTok.RefreshToken == "" {
		newTok.RefreshToken = currentSec.RefreshToken
	}
	updated := AccountSecret{
		AccessToken:  newTok.AccessToken,
		RefreshToken: newTok.RefreshToken,
		Expiry:       newTok.Expiry,
	}
	*sec = updated

	if s.oauthSaveSecretFn != nil {
		_ = s.oauthSaveSecretFn(ctx, acc.UserID, acc.ID, updated)
	} else if s.db != nil && s.keyring != nil {
		raw, _ := json.Marshal(updated)
		ver, enc, encErr := s.keyring.Encrypt(raw)
		if encErr == nil {
			_, _ = s.db.Exec(ctx, `
				UPDATE mail_accounts SET secret_key_version = $1, secret_enc = $2, updated_at = $3
				WHERE id = $4 AND user_id = $5
			`, ver, enc, dbx.NowUTC(), acc.ID, acc.UserID)
		}
	}
	return newTok.AccessToken, nil
}

func extractIDTokenProfile(rawIDToken, expectedClientID, provider string, now time.Time) (string, string, error) {
	parts := strings.Split(strings.TrimSpace(rawIDToken), ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", fmt.Errorf("malformed id_token JWT")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", "", fmt.Errorf("decode id_token header: %w", err)
	}
	var hdr struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return "", "", fmt.Errorf("parse id_token header: %w", err)
	}
	if alg := strings.TrimSpace(hdr.Alg); alg == "" || strings.EqualFold(alg, "none") {
		return "", "", fmt.Errorf("unsupported id_token alg %q", hdr.Alg)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", fmt.Errorf("decode id_token payload: %w", err)
	}
	var claims struct {
		Iss               string          `json:"iss"`
		Aud               json.RawMessage `json:"aud"`
		Exp               int64           `json:"exp"`
		Email             string          `json:"email"`
		PreferredUsername string          `json:"preferred_username"`
		UPN               string          `json:"upn"`
		Name              string          `json:"name"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return "", "", fmt.Errorf("parse id_token claims: %w", err)
	}

	switch provider {
	case "microsoft", "xoauth2_microsoft":
		if !strings.HasPrefix(claims.Iss, "https://login.microsoftonline.com/") || !strings.HasSuffix(claims.Iss, "/v2.0") {
			return "", "", fmt.Errorf("unexpected microsoft id_token issuer %q", claims.Iss)
		}
	case "google", "xoauth2_google":
		if claims.Iss != "https://accounts.google.com" && claims.Iss != "accounts.google.com" {
			return "", "", fmt.Errorf("unexpected google id_token issuer %q", claims.Iss)
		}
	}

	if expectedClientID = strings.TrimSpace(expectedClientID); expectedClientID != "" {
		var audSingle string
		var audList []string
		matchedAud := false
		if json.Unmarshal(claims.Aud, &audSingle) == nil && audSingle != "" {
			matchedAud = audSingle == expectedClientID
		} else if json.Unmarshal(claims.Aud, &audList) == nil {
			matchedAud = slices.Contains(audList, expectedClientID)
		}
		if !matchedAud {
			return "", "", fmt.Errorf("id_token audience mismatch")
		}
	}

	if claims.Exp <= 0 || now.Unix() > claims.Exp+60 {
		return "", "", fmt.Errorf("id_token is expired")
	}

	for _, candidate := range []string{claims.Email, claims.PreferredUsername, claims.UPN} {
		candidate = strings.ToLower(strings.TrimSpace(candidate))
		if candidate == "" || !strings.Contains(candidate, "@") {
			continue
		}
		if parsed, parseErr := mail.ParseAddress(candidate); parseErr == nil && strings.EqualFold(parsed.Address, candidate) {
			return candidate, strings.TrimSpace(claims.Name), nil
		}
	}
	return "", strings.TrimSpace(claims.Name), nil
}

// resolveOAuthUserInfo extracts verified identity claims from the back-channel OIDC id_token first
// (essential for Microsoft XOAUTH2 where access_token is scoped to outlook.office.com rather than Microsoft Graph),
// falling back to the provider userinfo endpoint only when id_token is absent or omits an email claim.
func resolveOAuthUserInfo(ctx context.Context, oc *oauth2.Config, tok *oauth2.Token, provider string) (string, string, error) {
	if tok != nil {
		if rawIDToken, ok := tok.Extra("id_token").(string); ok && strings.TrimSpace(rawIDToken) != "" {
			clientID := ""
			if oc != nil {
				clientID = oc.ClientID
			}
			email, name, err := extractIDTokenProfile(rawIDToken, clientID, provider, time.Now())
			if err != nil {
				return "", "", fmt.Errorf("validate id_token: %w", err)
			}
			if email != "" {
				return email, name, nil
			}
		}
	}
	var client *http.Client
	if oc != nil && tok != nil {
		client = oc.Client(ctx, tok)
	}
	return fetchOAuthUserInfo(ctx, client, provider)
}

func fetchOAuthUserInfo(ctx context.Context, client *http.Client, provider string) (string, string, error) {
	if client == nil {
		client = netguard.NewSafeHTTPClient(15*time.Second, false, 3)
	}
	endpoint := "https://www.googleapis.com/oauth2/v2/userinfo"
	if provider == "microsoft" {
		endpoint = "https://graph.microsoft.com/oidc/userinfo"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("userinfo HTTP %d: %s", resp.StatusCode, truncateErrorBody(body, 200))
	}
	var data struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return "", "", err
	}
	email := strings.ToLower(strings.TrimSpace(data.Email))
	if email == "" {
		return "", "", fmt.Errorf("userinfo did not return email")
	}
	return email, strings.TrimSpace(data.Name), nil
}
