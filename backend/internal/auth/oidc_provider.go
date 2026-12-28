//go:build !local_lite

package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bryfo/internal/crypto"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
)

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
