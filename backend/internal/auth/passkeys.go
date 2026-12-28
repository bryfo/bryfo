//go:build !local_lite

package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/dbx"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	passkeyChallengeTTL       = 5 * time.Minute
	passkeyIPRateLimitMax     = 20
	passkeyIPRateLimitWindow  = time.Minute
	maxPasskeyNameRunes       = 64
	zeroAAGUID                = "00000000-0000-0000-0000-000000000000"
	passkeyChallengeKeyPrefix = "webauthn:chal:"
)

var (
	ErrPasskeyNotFound          = errors.New("passkey credential not found")
	ErrPasskeyAlreadyExists     = errors.New("passkey credential already registered")
	ErrPasskeyLastFactor        = errors.New("cannot delete the last sign-in method")
	ErrNoPasskeysRegistered     = errors.New("no passkeys registered for this account")
	ErrWebAuthnUnavailable      = errors.New("webauthn is not available for the configured relying party and origin")
	ErrPasskeyChallengeInvalid  = fmt.Errorf("%w: invalid or expired passkey challenge", ErrInvalidCredentials)
	ErrPasskeyOwnershipMismatch = fmt.Errorf("%w: passkey does not belong to current user", ErrInvalidCredentials)
	ErrInvalidPasskeyName       = errors.New("passkey name must be 1-64 characters without control characters")
)

// curatedAAGUIDProviders maps well-known non-zero authenticator AAGUIDs to UX display names only.
// Per Modern Web Guidance, AAGUID is strictly a UX hint and never used for security decisions.
var curatedAAGUIDProviders = map[string]string{
	"ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4": "Google Password Manager",
	"fbfc3007-154e-4ecc-8c0b-6e020557d7bd": "iCloud Keychain",
	"adce0002-35bc-c60a-648b-0b25f1f05503": "Chrome on macOS",
	"08987058-cadc-4b81-b6e1-30de50dcbe96": "Windows Hello",
	"9ddd1817-af5a-4672-a2b9-3e3dd95000a9": "Windows Hello",
	"6028b017-b1d4-4c02-b4b3-afcdafc96bb2": "Windows Hello",
	"bada5566-a7aa-401f-bd96-45619a55120d": "1Password",
	"d548826e-79b4-db40-a3d8-11116f7e8349": "Bitwarden",
	"531126d6-e717-415c-9320-3d9aa6981239": "Dashlane",
	"2fc0579f-8113-47ea-b116-bb5a8db9202a": "YubiKey 5 Series",
	"cb69481e-8ff7-4039-93ec-0a2729a154a8": "YubiKey 5 Series",
	"ee882879-721c-4913-9775-3dfcce97072a": "YubiKey 5 Series",
}

// PasskeyRecord is the client-facing representation of a stored WebAuthn credential.
type PasskeyRecord struct {
	ID             uuid.UUID  `json:"id"`
	CredentialID   string     `json:"credential_id"`
	Name           string     `json:"name"`
	AAGUID         string     `json:"aaguid"`
	ProviderName   string     `json:"provider_name"`
	Transports     []string   `json:"transports"`
	BackupEligible bool       `json:"backup_eligible"`
	BackupState    bool       `json:"backup_state"`
	CloneWarning   bool       `json:"clone_warning"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// PasskeyListResponse includes server-provided rp_id and valid unpadded Base64URL passkey_user_id
// so clients never derive rpId from window.location.hostname when calling WebAuthn Signal APIs.
type PasskeyListResponse struct {
	RPID          string          `json:"rp_id"`
	PasskeyUserID string          `json:"passkey_user_id"`
	Passkeys      []PasskeyRecord `json:"passkeys"`
}

type storedPasskeyRow struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	CredentialID    string
	PublicKey       []byte
	AttestationType string
	AAGUID          string
	Name            string
	TransportsJSON  json.RawMessage
	SignCount       uint32
	CloneWarning    bool
	BackupEligible  bool
	BackupState     bool
	LastUsedAt      *time.Time
	CreatedAt       time.Time
}

type passkeyChallengeState struct {
	Purpose     string               `json:"purpose"` // "register" | "login" | "step_up"
	UserID      uuid.UUID            `json:"user_id,omitempty"`
	SessionID   string               `json:"session_id,omitempty"`
	SessionData webauthn.SessionData `json:"session_data"`
}

type webAuthnUserAdapter struct {
	user  *User
	creds []webauthn.Credential
}

func (u *webAuthnUserAdapter) WebAuthnID() []byte {
	id := u.user.ID
	out := make([]byte, len(id))
	copy(out, id[:])
	return out
}

func (u *webAuthnUserAdapter) WebAuthnName() string {
	return u.user.Email
}

func (u *webAuthnUserAdapter) WebAuthnDisplayName() string {
	if strings.TrimSpace(u.user.DisplayName) != "" {
		return u.user.DisplayName
	}
	return u.user.Email
}

func (u *webAuthnUserAdapter) WebAuthnCredentials() []webauthn.Credential {
	return u.creds
}

// EncodePasskeyUserID returns the canonical unpadded Base64URL user handle for WebAuthn & Signal API.
func EncodePasskeyUserID(userID uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString(userID[:])
}

func formatAAGUIDBytes(raw []byte) string {
	if len(raw) != 16 {
		return zeroAAGUID
	}
	if u, err := uuid.FromBytes(raw); err == nil {
		return strings.ToLower(u.String())
	}
	return zeroAAGUID
}

func lookupAAGUIDProvider(aaguid string) string {
	norm := strings.ToLower(strings.TrimSpace(aaguid))
	if norm == "" || norm == zeroAAGUID {
		return ""
	}
	return curatedAAGUIDProviders[norm]
}

func normalizePasskeyName(raw, fallback string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		cleaned = strings.TrimSpace(fallback)
	}
	if cleaned == "" {
		cleaned = "Passkey"
	}
	if utf8.RuneCountInString(cleaned) > maxPasskeyNameRunes {
		return "", ErrInvalidPasskeyName
	}
	for _, r := range cleaned {
		if r < 0x20 || r == 0x7f {
			return "", ErrInvalidPasskeyName
		}
	}
	return cleaned, nil
}

// ResolveWebAuthnRP derives the WebAuthn Relying Party ID, DisplayName, and permitted origins
// strictly from server configuration (APP_PUBLIC_URL and optional WEBAUTHN_RP_ID / WEBAUTHN_RP_ORIGINS).
func (s *Service) ResolveWebAuthnRP() (rpID string, rpDisplayName string, rpOrigins []string) {
	rpDisplayName = "Bryfo"
	if s != nil && s.cfg != nil {
		switch s.cfg.DeploymentMode {
		case "cloud":
			rpDisplayName = "Bryfo Cloud"
		case "local":
			rpDisplayName = "Bryfo Local"
		}
		rpID = strings.ToLower(strings.TrimSpace(s.cfg.WebAuthnRPID))
		if len(s.cfg.WebAuthnRPOrigins) > 0 {
			for _, o := range s.cfg.WebAuthnRPOrigins {
				if trimmed := strings.TrimRight(strings.TrimSpace(o), "/"); trimmed != "" {
					rpOrigins = append(rpOrigins, trimmed)
				}
			}
		}
		pub := strings.TrimRight(strings.TrimSpace(s.cfg.AppPublicURL), "/")
		if pub != "" {
			if u, err := url.Parse(pub); err == nil && u.Scheme != "" && u.Host != "" {
				origin := u.Scheme + "://" + u.Host
				if len(rpOrigins) == 0 {
					rpOrigins = append(rpOrigins, origin)
				}
				host := strings.ToLower(u.Hostname())
				if rpID == "" {
					if host == "" || net.ParseIP(host) != nil {
						rpID = "localhost"
					} else {
						rpID = host
					}
				}
			}
		}
	}
	if rpID == "" {
		rpID = "localhost"
	}
	if len(rpOrigins) == 0 {
		rpOrigins = []string{"http://localhost:8080", "http://localhost:18470"}
	}
	return rpID, rpDisplayName, rpOrigins
}

func isOriginCompatibleWithRPID(originStr, rpID string) bool {
	rpID = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rpID), "."))
	if rpID == "" || net.ParseIP(strings.Trim(rpID, "[]")) != nil {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(originStr))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || net.ParseIP(strings.Trim(host, "[]")) != nil {
		return false
	}
	if scheme != "https" && host != "localhost" {
		return false
	}
	return host == rpID || strings.HasSuffix(host, "."+rpID)
}

// IsWebAuthnAvailable reports whether WebAuthn/Passkeys can operate under the current
// deployment mode and configured RP ID / allowed origins.
func (s *Service) IsWebAuthnAvailable() bool {
	if s == nil || s.IsLocal() {
		return false
	}
	rpID, _, rpOrigins := s.ResolveWebAuthnRP()
	if len(rpOrigins) == 0 {
		return false
	}
	for _, o := range rpOrigins {
		if !isOriginCompatibleWithRPID(o, rpID) {
			return false
		}
	}
	return true
}

func (s *Service) buildWebAuthn() (*webauthn.WebAuthn, error) {
	if s.IsLocal() {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	if !s.IsWebAuthnAvailable() {
		return nil, ErrWebAuthnUnavailable
	}
	rpID, rpName, rpOrigins := s.ResolveWebAuthnRP()
	return webauthn.New(&webauthn.Config{
		RPDisplayName: rpName,
		RPID:          rpID,
		RPOrigins:     rpOrigins,
		Timeouts: webauthn.TimeoutsConfig{
			Login: webauthn.TimeoutConfig{
				Enforce:    true,
				Timeout:    passkeyChallengeTTL,
				TimeoutUVD: passkeyChallengeTTL,
			},
			Registration: webauthn.TimeoutConfig{
				Enforce:    true,
				Timeout:    passkeyChallengeTTL,
				TimeoutUVD: passkeyChallengeTTL,
			},
		},
	})
}

func (s *Service) storePasskeyChallenge(ctx context.Context, st passkeyChallengeState) (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	challengeID := hex.EncodeToString(raw[:])
	payload, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	key := passkeyChallengeKeyPrefix + challengeID
	if s.rdb != nil {
		if err := s.rdb.Set(ctx, key, payload, passkeyChallengeTTL).Err(); err != nil {
			return "", fmt.Errorf("auth.passkey: store challenge: %w", err)
		}
		return challengeID, nil
	}
	if s.passkeyKV == nil {
		return "", fmt.Errorf("auth.passkey: challenge store unavailable")
	}
	s.startPasskeySweeper()
	s.passkeyKV.Set(key, payload, passkeyChallengeTTL)
	return challengeID, nil
}

func (s *Service) consumePasskeyChallenge(ctx context.Context, challengeID string) (*passkeyChallengeState, error) {
	challengeID = strings.TrimSpace(challengeID)
	if challengeID == "" {
		return nil, ErrPasskeyChallengeInvalid
	}
	key := passkeyChallengeKeyPrefix + challengeID
	var payload []byte
	if s.rdb != nil {
		b, err := s.rdb.GetDel(ctx, key).Bytes()
		if errors.Is(err, redis.Nil) {
			return nil, ErrPasskeyChallengeInvalid
		}
		if err != nil {
			return nil, fmt.Errorf("auth.passkey: load challenge: %w", err)
		}
		payload = b
	} else if s.passkeyKV != nil {
		b, ok := s.passkeyKV.GetDel(key)
		if !ok {
			return nil, ErrPasskeyChallengeInvalid
		}
		payload = b
	} else {
		return nil, ErrPasskeyChallengeInvalid
	}
	var st passkeyChallengeState
	if err := json.Unmarshal(payload, &st); err != nil {
		return nil, ErrPasskeyChallengeInvalid
	}
	return &st, nil
}

func (s *Service) CheckPasskeyRateLimit(ctx context.Context, ip string) error {
	if s == nil {
		return nil
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		ip = ClientIPFromContext(ctx)
	}
	if ip == "" {
		return nil
	}
	if s.rateIncr(ctx, "rl:passkey:ip:"+ip, passkeyIPRateLimitWindow) > passkeyIPRateLimitMax {
		return ErrRateLimited
	}
	return nil
}

// CheckPasskeyActionRateLimit enforces a Redis-backed (with bounded in-memory fallback)
// per-user/IP rate limit for authenticated passkey ceremony endpoints.
func (s *Service) CheckPasskeyActionRateLimit(ctx context.Context, action string, userID uuid.UUID, ip string, limit int, window time.Duration) error {
	if s == nil || limit <= 0 || window <= 0 {
		return nil
	}
	actor := strings.TrimSpace(ip)
	if userID != uuid.Nil {
		actor = userID.String()
	}
	if actor == "" {
		actor = ClientIPFromContext(ctx)
	}
	if actor == "" {
		actor = "anonymous"
	}
	key := "rl:passkey:" + strings.TrimSpace(action) + ":" + actor
	if s.rateIncr(ctx, key, window) > limit {
		return ErrRateLimited
	}
	return nil
}

func rowToWebAuthnCredential(r storedPasskeyRow) (webauthn.Credential, error) {
	rawID, err := base64.RawURLEncoding.DecodeString(r.CredentialID)
	if err != nil {
		return webauthn.Credential{}, err
	}
	var transportNames []string
	if len(r.TransportsJSON) > 0 {
		_ = json.Unmarshal(r.TransportsJSON, &transportNames)
	}
	transports := make([]protocol.AuthenticatorTransport, 0, len(transportNames))
	for _, t := range transportNames {
		if strings.TrimSpace(t) != "" {
			transports = append(transports, protocol.AuthenticatorTransport(t))
		}
	}
	var aaguidBytes []byte
	if u, err := uuid.Parse(r.AAGUID); err == nil {
		aaguidBytes = u[:]
	}
	return webauthn.Credential{
		ID:              rawID,
		PublicKey:       r.PublicKey,
		AttestationType: r.AttestationType,
		Transport:       transports,
		Flags: webauthn.CredentialFlags{
			BackupEligible: r.BackupEligible,
			BackupState:    r.BackupState,
		},
		Authenticator: webauthn.Authenticator{
			AAGUID:       aaguidBytes,
			SignCount:    r.SignCount,
			CloneWarning: r.CloneWarning,
		},
	}, nil
}

func rowToPasskeyRecord(r storedPasskeyRow) PasskeyRecord {
	var transports []string
	if len(r.TransportsJSON) > 0 {
		_ = json.Unmarshal(r.TransportsJSON, &transports)
	}
	if transports == nil {
		transports = []string{}
	}
	return PasskeyRecord{
		ID:             r.ID,
		CredentialID:   r.CredentialID,
		Name:           r.Name,
		AAGUID:         r.AAGUID,
		ProviderName:   lookupAAGUIDProvider(r.AAGUID),
		Transports:     transports,
		BackupEligible: r.BackupEligible,
		BackupState:    r.BackupState,
		CloneWarning:   r.CloneWarning,
		LastUsedAt:     r.LastUsedAt,
		CreatedAt:      r.CreatedAt,
	}
}

func (s *Service) loadUserPasskeyRows(ctx context.Context, userID uuid.UUID) ([]storedPasskeyRow, error) {
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.loadUserPasskeyRows: database unavailable")
	}
	rows, err := cdb.Query(ctx, `
		SELECT id, user_id, credential_id, public_key, attestation_type, aaguid, name,
		       transports_json, sign_count, clone_warning, backup_eligible, backup_state,
		       last_used_at, created_at
		FROM user_passkeys
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]storedPasskeyRow, 0)
	for rows.Next() {
		var r storedPasskeyRow
		var signCount int64
		if err := rows.Scan(
			&r.ID, &r.UserID, &r.CredentialID, &r.PublicKey, &r.AttestationType, &r.AAGUID,
			&r.Name, &r.TransportsJSON, &signCount, &r.CloneWarning, &r.BackupEligible,
			&r.BackupState, &r.LastUsedAt, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		if signCount >= 0 {
			r.SignCount = uint32(signCount)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) findPasskeyByCredentialID(ctx context.Context, credentialID string) (*storedPasskeyRow, error) {
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.findPasskeyByCredentialID: database unavailable")
	}
	var r storedPasskeyRow
	var signCount int64
	err := cdb.QueryRow(ctx, `
		SELECT id, user_id, credential_id, public_key, attestation_type, aaguid, name,
		       transports_json, sign_count, clone_warning, backup_eligible, backup_state,
		       last_used_at, created_at
		FROM user_passkeys
		WHERE credential_id = $1
	`, credentialID).Scan(
		&r.ID, &r.UserID, &r.CredentialID, &r.PublicKey, &r.AttestationType, &r.AAGUID,
		&r.Name, &r.TransportsJSON, &signCount, &r.CloneWarning, &r.BackupEligible,
		&r.BackupState, &r.LastUsedAt, &r.CreatedAt,
	)
	if dbx.IsNoRows(err) {
		return nil, ErrPasskeyNotFound
	}
	if err != nil {
		return nil, err
	}
	if signCount >= 0 {
		r.SignCount = uint32(signCount)
	}
	return &r, nil
}

func (s *Service) loadWebAuthnUser(ctx context.Context, userID uuid.UUID) (*webAuthnUserAdapter, error) {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := s.loadUserPasskeyRows(ctx, userID)
	if err != nil {
		return nil, err
	}
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, r := range rows {
		if c, cErr := rowToWebAuthnCredential(r); cErr == nil {
			creds = append(creds, c)
		}
	}
	return &webAuthnUserAdapter{user: u, creds: creds}, nil
}

func (s *Service) updatePasskeyUsage(ctx context.Context, credentialID string, cred *webauthn.Credential) {
	cdb := s.coreDB()
	if cdb == nil || cred == nil {
		return
	}
	now := dbx.NowUTC()
	_, _ = cdb.Exec(ctx, `
		UPDATE user_passkeys
		SET sign_count = $1,
		    clone_warning = $2,
		    backup_eligible = $3,
		    backup_state = $4,
		    last_used_at = $5,
		    updated_at = $5
		WHERE credential_id = $6
	`, int64(cred.Authenticator.SignCount), cred.Authenticator.CloneWarning,
		cred.Flags.BackupEligible, cred.Flags.BackupState, now, credentialID)
}

// CountPasskeys reports how many passkeys are registered for userID.
func (s *Service) CountPasskeys(ctx context.Context, userID uuid.UUID) (int, error) {
	cdb := s.coreDB()
	if cdb == nil || userID == uuid.Nil {
		return 0, nil
	}
	var cnt int
	if err := cdb.QueryRow(ctx, `SELECT COUNT(*) FROM user_passkeys WHERE user_id = $1`, userID).Scan(&cnt); err != nil {
		return 0, err
	}
	return cnt, nil
}

// ListPasskeys returns all passkeys for userID along with server rp_id and Base64URL passkey_user_id.
func (s *Service) ListPasskeys(ctx context.Context, userID uuid.UUID) (*PasskeyListResponse, error) {
	rows, err := s.loadUserPasskeyRows(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth.ListPasskeys: %w", err)
	}
	rpID, _, _ := s.ResolveWebAuthnRP()
	items := make([]PasskeyRecord, 0, len(rows))
	for _, r := range rows {
		items = append(items, rowToPasskeyRecord(r))
	}
	return &PasskeyListResponse{
		RPID:          rpID,
		PasskeyUserID: EncodePasskeyUserID(userID),
		Passkeys:      items,
	}, nil
}

// RenamePasskey updates a passkey's custom display nickname on the server.
func (s *Service) RenamePasskey(ctx context.Context, userID, passkeyID uuid.UUID, rawName string) (*PasskeyRecord, error) {
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.RenamePasskey: database unavailable")
	}
	cleaned, err := normalizePasskeyName(rawName, "")
	if err != nil || strings.TrimSpace(rawName) == "" {
		return nil, ErrInvalidPasskeyName
	}
	now := dbx.NowUTC()
	tag, err := cdb.Exec(ctx, `
		UPDATE user_passkeys
		SET name = $1, updated_at = $2
		WHERE id = $3 AND user_id = $4
	`, cleaned, now, passkeyID, userID)
	if err != nil {
		return nil, fmt.Errorf("auth.RenamePasskey: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrPasskeyNotFound
	}
	rows, err := s.loadUserPasskeyRows(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.ID == passkeyID {
			rec := rowToPasskeyRecord(r)
			return &rec, nil
		}
	}
	return nil, ErrPasskeyNotFound
}

// DeletePasskey removes a registered passkey owned by userID after verifying that deleting it
// will not leave the account with zero sign-in methods.
func (s *Service) DeletePasskey(ctx context.Context, userID, passkeyID uuid.UUID) error {
	cdb := s.coreDB()
	if cdb == nil {
		return fmt.Errorf("auth.DeletePasskey: database unavailable")
	}
	tx, err := cdb.Begin(ctx)
	if err != nil {
		return fmt.Errorf("auth.DeletePasskey: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock user row on PostgreSQL to serialize concurrent passkey deletions.
	var passHash *string
	lockSQL := `SELECT password_hash FROM users WHERE id = $1`
	if !cdb.Dialect().IsSQLite() {
		lockSQL += ` FOR UPDATE`
	}
	if err := tx.QueryRow(ctx, lockSQL, userID).Scan(&passHash); err != nil {
		if dbx.IsNoRows(err) {
			return ErrUserNotFound
		}
		return fmt.Errorf("auth.DeletePasskey: load user: %w", err)
	}

	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM user_passkeys WHERE id = $1 AND user_id = $2`, passkeyID, userID).Scan(&exists); err != nil {
		if dbx.IsNoRows(err) {
			return ErrPasskeyNotFound
		}
		return fmt.Errorf("auth.DeletePasskey: check passkey: %w", err)
	}

	hasPassword := passHash != nil && strings.TrimSpace(*passHash) != ""
	var otherPasskeys int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_passkeys WHERE user_id = $1 AND id <> $2`, userID, passkeyID).Scan(&otherPasskeys); err != nil {
		return fmt.Errorf("auth.DeletePasskey: count other passkeys: %w", err)
	}
	hasOIDC := false
	if !cdb.Dialect().IsSQLite() {
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_identities WHERE user_id = $1)`, userID).Scan(&hasOIDC); err != nil {
			return fmt.Errorf("auth.DeletePasskey: check oidc identity: %w", err)
		}
	}
	if otherPasskeys == 0 && !hasPassword && !hasOIDC {
		return ErrPasskeyLastFactor
	}

	tag, err := tx.Exec(ctx, `DELETE FROM user_passkeys WHERE id = $1 AND user_id = $2`, passkeyID, userID)
	if err != nil {
		return fmt.Errorf("auth.DeletePasskey: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPasskeyNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("auth.DeletePasskey: commit: %w", err)
	}
	return nil
}

// BeginPasskeyRegistration generates WebAuthn creation options with excludeCredentials and discoverable resident key.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, userID uuid.UUID, promotion bool) (string, *protocol.PublicKeyCredentialCreationOptions, error) {
	waUser, err := s.loadWebAuthnUser(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	wa, err := s.buildWebAuthn()
	if err != nil {
		return "", nil, fmt.Errorf("auth.BeginPasskeyRegistration: init webauthn: %w", err)
	}
	exclusions := make([]protocol.CredentialDescriptor, 0, len(waUser.creds))
	for _, c := range waUser.creds {
		exclusions = append(exclusions, c.Descriptor())
	}
	authSel := protocol.AuthenticatorSelection{
		ResidentKey:        protocol.ResidentKeyRequirementRequired,
		RequireResidentKey: protocol.ResidentKeyRequired(),
		UserVerification:   protocol.VerificationPreferred,
	}
	if promotion {
		authSel.AuthenticatorAttachment = protocol.Platform
	}
	creation, sessData, err := wa.BeginRegistration(
		waUser,
		webauthn.WithAuthenticatorSelection(authSel),
		webauthn.WithExclusions(exclusions),
	)
	if err != nil {
		return "", nil, fmt.Errorf("auth.BeginPasskeyRegistration: %w", err)
	}
	challengeID, err := s.storePasskeyChallenge(ctx, passkeyChallengeState{
		Purpose:     "register",
		UserID:      userID,
		SessionData: *sessData,
	})
	if err != nil {
		return "", nil, err
	}
	return challengeID, &creation.Response, nil
}

// FinishPasskeyRegistration verifies the client attestation response and stores the credential.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, userID uuid.UUID, challengeID, rawName string, rawCredentialJSON []byte) (*PasskeyRecord, error) {
	st, err := s.consumePasskeyChallenge(ctx, challengeID)
	if err != nil {
		return nil, err
	}
	if st.Purpose != "register" || st.UserID != userID {
		return nil, ErrPasskeyChallengeInvalid
	}
	waUser, err := s.loadWebAuthnUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	wa, err := s.buildWebAuthn()
	if err != nil {
		return nil, fmt.Errorf("auth.FinishPasskeyRegistration: init webauthn: %w", err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(rawCredentialJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}
	cred, err := wa.CreateCredential(waUser, st.SessionData, parsed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}

	credIDB64 := base64.RawURLEncoding.EncodeToString(cred.ID)
	aaguid := formatAAGUIDBytes(cred.Authenticator.AAGUID)
	providerName := lookupAAGUIDProvider(aaguid)
	fallbackName := providerName
	if fallbackName == "" {
		fallbackName = "Passkey"
	}
	name, err := normalizePasskeyName(rawName, fallbackName)
	if err != nil {
		return nil, err
	}

	transports := make([]string, 0, len(cred.Transport))
	for _, t := range cred.Transport {
		if str := strings.TrimSpace(string(t)); str != "" {
			transports = append(transports, str)
		}
	}
	transportsRaw, _ := json.Marshal(transports)
	attType := strings.TrimSpace(cred.AttestationType)
	if attType == "" {
		attType = "none"
	}

	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.FinishPasskeyRegistration: database unavailable")
	}
	now := dbx.NowUTC()
	rowID := uuid.New()
	_, err = cdb.Exec(ctx, `
		INSERT INTO user_passkeys (
			id, user_id, credential_id, public_key, attestation_type, aaguid, name,
			transports_json, sign_count, clone_warning, backup_eligible, backup_state,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)
	`, rowID, userID, credIDB64, cred.PublicKey, attType, aaguid, name,
		json.RawMessage(transportsRaw), int64(cred.Authenticator.SignCount),
		cred.Authenticator.CloneWarning, cred.Flags.BackupEligible, cred.Flags.BackupState, now)
	if err != nil {
		if dbx.IsUniqueViolation(err) {
			return nil, ErrPasskeyAlreadyExists
		}
		return nil, fmt.Errorf("auth.FinishPasskeyRegistration: insert: %w", err)
	}

	rec := PasskeyRecord{
		ID:             rowID,
		CredentialID:   credIDB64,
		Name:           name,
		AAGUID:         aaguid,
		ProviderName:   providerName,
		Transports:     transports,
		BackupEligible: cred.Flags.BackupEligible,
		BackupState:    cred.Flags.BackupState,
		CloneWarning:   cred.Authenticator.CloneWarning,
		CreatedAt:      now,
	}
	return &rec, nil
}

// BeginPasskeyLogin initiates a discoverable (usernameless) passkey authentication ceremony.
func (s *Service) BeginPasskeyLogin(ctx context.Context, clientIP string) (string, *protocol.PublicKeyCredentialRequestOptions, error) {
	if clientIP != "" {
		if err := s.CheckIPBlocked(ctx, clientIP); err != nil {
			return "", nil, err
		}
	}
	if err := s.CheckPasskeyRateLimit(ctx, clientIP); err != nil {
		return "", nil, err
	}
	wa, err := s.buildWebAuthn()
	if err != nil {
		return "", nil, fmt.Errorf("auth.BeginPasskeyLogin: init webauthn: %w", err)
	}
	assertion, sessData, err := wa.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationPreferred),
	)
	if err != nil {
		return "", nil, fmt.Errorf("auth.BeginPasskeyLogin: %w", err)
	}
	// Ensure empty allowCredentials slice serializes cleanly as [] for discoverable flow.
	if assertion.Response.AllowedCredentials == nil {
		assertion.Response.AllowedCredentials = []protocol.CredentialDescriptor{}
	}
	challengeID, err := s.storePasskeyChallenge(ctx, passkeyChallengeState{
		Purpose:     "login",
		SessionData: *sessData,
	})
	if err != nil {
		return "", nil, err
	}
	return challengeID, &assertion.Response, nil
}

// FinishPasskeyLogin validates a discoverable passkey assertion and creates a standard HttpOnly session.
// Returns ErrPasskeyNotFound when the credential ID is unknown so the API returns HTTP 404 for Signal API sync.
func (s *Service) FinishPasskeyLogin(ctx context.Context, challengeID string, rawAssertionJSON []byte, clientIP, userAgent string) (*SessionData, *User, error) {
	if clientIP != "" {
		if err := s.CheckIPBlocked(ctx, clientIP); err != nil {
			return nil, nil, err
		}
	}
	if err := s.CheckPasskeyRateLimit(ctx, clientIP); err != nil {
		return nil, nil, err
	}
	st, err := s.consumePasskeyChallenge(ctx, challengeID)
	if err != nil {
		return nil, nil, err
	}
	if st.Purpose != "login" {
		return nil, nil, ErrPasskeyChallengeInvalid
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(rawAssertionJSON)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}
	credIDB64 := base64.RawURLEncoding.EncodeToString(parsed.RawID)
	stored, err := s.findPasskeyByCredentialID(ctx, credIDB64)
	if err != nil {
		return nil, nil, err
	}
	waUser, err := s.loadWebAuthnUser(ctx, stored.UserID)
	if err != nil {
		return nil, nil, err
	}
	if !waUser.user.IsActive {
		return nil, nil, ErrUserDisabled
	}

	wa, err := s.buildWebAuthn()
	if err != nil {
		return nil, nil, fmt.Errorf("auth.FinishPasskeyLogin: init webauthn: %w", err)
	}
	_, validatedCred, err := wa.ValidatePasskeyLogin(func(rawID, _ []byte) (webauthn.User, error) {
		if base64.RawURLEncoding.EncodeToString(rawID) != credIDB64 {
			return nil, ErrPasskeyNotFound
		}
		return waUser, nil
	}, st.SessionData, parsed)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}

	s.updatePasskeyUsage(ctx, credIDB64, validatedCred)
	if validatedCred != nil && validatedCred.Authenticator.CloneWarning {
		uid := waUser.user.ID
		s.RecordAudit(ctx, AuditEvent{
			ActorUserID: &uid,
			ActorEmail:  waUser.user.Email,
			Action:      "auth.passkey.clone_warning",
			TargetType:  "passkey",
			TargetID:    stored.ID.String(),
			IPAddress:   clientIP,
			UserAgent:   userAgent,
			Status:      "failure",
			Metadata: map[string]any{
				"credential_id": credIDB64,
				"user_id":       uid.String(),
				"ip":            clientIP,
				"sign_count":    validatedCred.Authenticator.SignCount,
				"context":       "login",
			},
		})
	}
	s.checkAdminNewIPLoginBeforeSession(ctx, waUser.user, clientIP, "passkey")
	sess, err := s.createSessionWithMeta(ctx, waUser.user, clientIP, userAgent, "passkey")
	if err != nil {
		return nil, nil, err
	}
	return sess, waUser.user, nil
}

// BeginPasskeyStepUp generates Step-Up reauthentication options strictly constrained via allowCredentials
// to the currently authenticated user's registered passkeys (preventing cross-account spoofing).
func (s *Service) BeginPasskeyStepUp(ctx context.Context, userID uuid.UUID, sessionID string) (string, *protocol.PublicKeyCredentialRequestOptions, error) {
	if userID == uuid.Nil {
		return "", nil, ErrInvalidCredentials
	}
	waUser, err := s.loadWebAuthnUser(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	if len(waUser.creds) == 0 {
		return "", nil, ErrNoPasskeysRegistered
	}
	wa, err := s.buildWebAuthn()
	if err != nil {
		return "", nil, fmt.Errorf("auth.BeginPasskeyStepUp: init webauthn: %w", err)
	}
	assertion, sessData, err := wa.BeginLogin(
		waUser,
		webauthn.WithUserVerification(protocol.VerificationRequired),
	)
	if err != nil {
		return "", nil, fmt.Errorf("auth.BeginPasskeyStepUp: %w", err)
	}
	challengeID, err := s.storePasskeyChallenge(ctx, passkeyChallengeState{
		Purpose:     "step_up",
		UserID:      userID,
		SessionID:   strings.TrimSpace(sessionID),
		SessionData: *sessData,
	})
	if err != nil {
		return "", nil, err
	}
	return challengeID, &assertion.Response, nil
}

// FinishPasskeyStepUp verifies a user-bound passkey assertion, enforces strict credential ownership
// matching the signed-in userID, and mints a 10-minute session-bound X-Bryfo-Step-Up token.
func (s *Service) FinishPasskeyStepUp(ctx context.Context, userID uuid.UUID, sessionID, challengeID string, rawAssertionJSON []byte, clientIP string) (string, int, error) {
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

	st, err := s.consumePasskeyChallenge(ctx, challengeID)
	if err != nil {
		s.rateIncr(ctx, failKey, stepUpFailWindow)
		return "", 0, err
	}
	if st.Purpose != "step_up" || st.UserID != userID || st.SessionID != sessionID {
		s.rateIncr(ctx, failKey, stepUpFailWindow)
		return "", 0, ErrPasskeyChallengeInvalid
	}

	parsed, err := protocol.ParseCredentialRequestResponseBytes(rawAssertionJSON)
	if err != nil {
		s.rateIncr(ctx, failKey, stepUpFailWindow)
		return "", 0, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}
	credIDB64 := base64.RawURLEncoding.EncodeToString(parsed.RawID)
	stored, err := s.findPasskeyByCredentialID(ctx, credIDB64)
	if err != nil {
		s.rateIncr(ctx, failKey, stepUpFailWindow)
		return "", 0, err
	}
	// Mandatory ownership check per passkey-reauthentication security contract:
	// reject immediately if a valid passkey belonging to a different user is submitted.
	if stored.UserID != userID {
		s.rateIncr(ctx, failKey, stepUpFailWindow)
		return "", 0, ErrPasskeyOwnershipMismatch
	}

	waUser, err := s.loadWebAuthnUser(ctx, userID)
	if err != nil {
		return "", 0, err
	}
	if !waUser.user.IsActive {
		return "", 0, ErrUserDisabled
	}

	wa, err := s.buildWebAuthn()
	if err != nil {
		return "", 0, fmt.Errorf("auth.FinishPasskeyStepUp: init webauthn: %w", err)
	}
	validatedCred, err := wa.ValidateLogin(waUser, st.SessionData, parsed)
	if err != nil {
		s.rateIncr(ctx, failKey, stepUpFailWindow)
		return "", 0, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}

	s.updatePasskeyUsage(ctx, credIDB64, validatedCred)
	if validatedCred != nil && validatedCred.Authenticator.CloneWarning {
		uid := waUser.user.ID
		s.RecordAudit(ctx, AuditEvent{
			ActorUserID: &uid,
			ActorEmail:  waUser.user.Email,
			Action:      "auth.passkey.clone_warning",
			TargetType:  "passkey",
			TargetID:    stored.ID.String(),
			IPAddress:   clientIP,
			UserAgent:   UserAgentFromContext(ctx),
			Status:      "failure",
			Metadata: map[string]any{
				"credential_id": credIDB64,
				"user_id":       uid.String(),
				"ip":            clientIP,
				"sign_count":    validatedCred.Authenticator.SignCount,
				"context":       "step_up",
			},
		})
	}
	s.rateDel(ctx, failKey)
	return s.mintStepUpToken(ctx, userID, sessionID)
}
