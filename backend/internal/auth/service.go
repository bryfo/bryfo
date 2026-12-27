package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/dbx"
	"bryfo/internal/localbus"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"
	"bryfo/internal/sse"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	SessionCookieName         = "bryfo_session"
	SessionTTL                = 7 * 24 * time.Hour
	SessionAbsoluteMaxAge     = 30 * 24 * time.Hour
	sessionTouchInterval      = 2 * time.Minute
	loginIPRateLimitMax       = 15
	loginIPRateLimitWindow    = time.Minute
	loginEmailRateLimitMax    = 10
	loginEmailRateLimitWindow = 5 * time.Minute
	login2FAChallengeLimitMax = 10
	login2FAChallengeWindow   = 5 * time.Minute
	credRateLimitMax          = 5
	credRateLimitWindow       = 10 * time.Minute
	oidcIPRateLimitMax        = 20
	oidcIPRateLimitWindow     = time.Minute
	oidcTOTPChallengeTTL      = 5 * time.Minute
	oidcTOTPFailLimitMax      = 5
	maxMemRateEntries         = 4096
	userStateCacheTTL         = 15 * time.Second
	minPasswordLength         = 8
	maxPasswordLength         = 128
)

var (
	ErrInvalidCredentials            = errors.New("invalid email or password")
	ErrRateLimited                   = errors.New("too many login attempts, please retry later")
	ErrInvalidInvite                 = errors.New("invalid, expired, or exhausted invite code")
	ErrEmailExists                   = errors.New("email already registered")
	ErrUserDisabled                  = errors.New("user account is disabled")
	ErrUserNotFound                  = errors.New("user not found")
	ErrCannotDisableSelf             = errors.New("cannot disable your own account")
	ErrCannotDemoteSelf              = errors.New("cannot demote your own admin account")
	ErrInvalidRole                   = errors.New("invalid user role (expected admin or member)")
	ErrWeakPassword                  = errors.New("password must be at least 8 characters")
	ErrTOTPRequired                  = errors.New("totp verification code required")
	ErrInvalidTOTP                   = errors.New("invalid totp verification code")
	ErrTOTPReplayed                  = errors.New("totp verification code already used")
	ErrTOTPAlreadyEnabled            = errors.New("totp is already enabled; disable it first before reconfiguring")
	ErrTOTPNotEnabled                = errors.New("totp is not enabled")
	ErrTOTPPendingNotFound           = errors.New("no pending totp setup found or setup expired")
	ErrOIDCEmailNotVerified          = errors.New("oidc provider did not verify this email address")
	ErrOIDCAutoRegisterDisabled      = errors.New("automatic oidc registration is disabled; please request an invite from an administrator")
	ErrOIDCLinkRequiresLogin         = errors.New("existing password account requires signing in locally before linking oidc")
	ErrOIDCTOTPChallengeInvalid      = fmt.Errorf("%w: invalid or expired oidc totp challenge", ErrInvalidCredentials)
	ErrDesktopTicketInvalid          = fmt.Errorf("%w: invalid or expired desktop auth ticket", ErrInvalidCredentials)
	ErrDesktopPKCEInvalid            = errors.New("invalid PKCE code challenge or verifier")
	ErrEmergencyReadOnly             = errors.New("site is currently in emergency read-only mode")
	ErrAPITokenNotFound              = errors.New("api token not found")
	ErrSessionNotFound               = errors.New("user session not found")
	ErrIPBlocked                     = errors.New("ip address is blocked by security policy")
	ErrEmailDomainBlocked            = errors.New("email domain is not allowed")
	ErrInvalidBlockTarget            = errors.New("invalid blocklist target")
	ErrBlocklistNotFound             = errors.New("blocklist entry not found")
	ErrStepUpReauthRequired          = errors.New("recent oidc sign-in within 5 minutes or enabled totp is required for step-up")
	ErrSoleAdmin                     = errors.New("cannot delete or disable the last active administrator")
	ErrOIDCStateMismatch             = errors.New("oidc state browser binding mismatch")
	ErrInvalidDisplayName            = errors.New("display name must not exceed 64 characters or contain control characters")
	ErrFeatureUnavailableInLocalMode = errors.New("feature unavailable in local mode")
)

const OIDCStateCookieName = "bryfo_oidc_state"

type User struct {
	ID              uuid.UUID       `json:"id"`
	Email           string          `json:"email"`
	DisplayName     string          `json:"display_name"`
	Role            string          `json:"role"`
	TOTPEnabled     bool            `json:"totp_enabled"`
	HasPassword     bool            `json:"has_password"`
	HasOIDC         bool            `json:"has_oidc"`
	HasPasskeys     bool            `json:"has_passkeys"`
	IsActive        bool            `json:"is_active"`
	ScreenerEnabled bool            `json:"screener_enabled"`
	Settings        json.RawMessage `json:"settings"`
	ToSVersion      *string         `json:"tos_version,omitempty"`
	ToSAcceptedAt   *time.Time      `json:"tos_accepted_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
}

type AdminUserFilter struct {
	Query    string
	Role     string
	IsActive *bool
	Limit    int
	Offset   int
}

type AdminUserSummary struct {
	ID               uuid.UUID       `json:"id"`
	Email            string          `json:"email"`
	DisplayName      string          `json:"display_name"`
	Role             string          `json:"role"`
	TOTPEnabled      bool            `json:"totp_enabled"`
	IsActive         bool            `json:"is_active"`
	EmailVerifiedAt  *time.Time      `json:"email_verified_at,omitempty"`
	LastActiveAt     *time.Time      `json:"last_active_at,omitempty"`
	PlanID           string          `json:"plan_id"`
	TotalCredits     int64           `json:"total_credits"`
	PaidCredits      int64           `json:"paid_credits"`
	BonusCredits     int64           `json:"bonus_credits"`
	MailAccountCount int             `json:"mail_account_count"`
	StorageUsedBytes int64           `json:"storage_used_bytes"`
	Settings         json.RawMessage `json:"settings,omitempty"`
	ToSVersion       *string         `json:"tos_version,omitempty"`
	ToSAcceptedAt    *time.Time      `json:"tos_accepted_at,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
}

type SessionData struct {
	SessionID     string    `json:"session_id"`
	SessionIDHash string    `json:"session_id_hash,omitempty"`
	UserID        uuid.UUID `json:"user_id"`
	Email         string    `json:"email"`
	DisplayName   string    `json:"display_name"`
	Role          string    `json:"role"`
	LoginMethod   string    `json:"login_method,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
}

type cachedUserState struct {
	IsActive    bool   `json:"is_active"`
	Role        string `json:"role"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

type Invite struct {
	ID        uuid.UUID  `json:"id"`
	CodeHint  string     `json:"code_hint"`
	MaxUses   int        `json:"max_uses"`
	UsedCount int        `json:"used_count"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type clientMeta struct {
	ip        string
	userAgent string
}

type clientMetaCtxKey struct{}

// WithClientMeta attaches client IP and User-Agent metadata to ctx so session creation,
// token authentication, OIDC callbacks, and audit logging correlate forensic metadata automatically.
func WithClientMeta(ctx context.Context, ip, userAgent string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	ua := strings.TrimSpace(userAgent)
	if len(ua) > 512 {
		ua = ua[:512]
	}
	return context.WithValue(ctx, clientMetaCtxKey{}, clientMeta{
		ip:        strings.TrimSpace(ip),
		userAgent: ua,
	})
}

func ClientIPFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if m, ok := ctx.Value(clientMetaCtxKey{}).(clientMeta); ok && m.ip != "" {
		return m.ip
	}
	return stepUpClientIPFromContext(ctx)
}

func UserAgentFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if m, ok := ctx.Value(clientMetaCtxKey{}).(clientMeta); ok {
		return m.userAgent
	}
	return ""
}

// HashSessionID computes the irreversible SHA-256 hex digest stored in user_sessions and security_audit_logs.
func HashSessionID(sid string) string {
	trimmed := strings.TrimSpace(sid)
	if trimmed == "" {
		return ""
	}
	return crypto.SHA256Hex(trimmed)
}

type Service struct {
	db            *pgxpool.Pool
	dbxDB         dbx.DB
	rdb           *redis.Client
	keyring       *crypto.KeyRing
	cfg           *config.Config
	settingsStore *settings.Store
	sseHub        *sse.Hub
	cookieSecure  bool
	logger        *slog.Logger

	localSessMu      sync.RWMutex
	localSessions    map[string]*localSessionEntry
	passkeyKV        *localbus.KV
	passkeySweepOnce sync.Once
	passkeyStopOnce  sync.Once
	passkeyStopCh    chan struct{}

	// 测试钩子与运行时扩展回调
	userStateFetcher     func(ctx context.Context, userID uuid.UUID) (*cachedUserState, error)
	stepUpCredsFetcher   func(ctx context.Context, userID uuid.UUID) (passHash string, totpEnabled bool, totpEnc []byte, err error)
	recoveryCodeConsumer func(ctx context.Context, userID uuid.UUID, code string) (bool, error)
	userDisconnectHook   func(ctx context.Context, userID uuid.UUID)
	userContainmentHook  func(ctx context.Context, userID uuid.UUID)

	blocklistMu     sync.RWMutex
	memBlocklist    map[uuid.UUID]BlocklistEntry
	cachedBlockSnap *blocklistSnapshot

	sessTouchMu  sync.Mutex
	memSessTouch map[string]sessTouchEntry

	userActTouchMu  sync.Mutex
	memUserActTouch map[uuid.UUID]time.Time

	memRateMu         sync.Mutex
	memRate           map[string]memRateBucket
	memOIDCTOTP       map[string]memOIDCTOTPEntry
	memDesktopTickets map[string]memDesktopTicketEntry

	alertMu       sync.RWMutex
	alertObserver func(ctx context.Context, evt AuditEvent)
	alertSem      chan struct{}
	alertDedupMu  sync.Mutex
	memAlertDedup map[string]time.Time
}

type memRateBucket struct {
	count     int
	expiresAt time.Time
}

type memOIDCTOTPEntry struct {
	userID    uuid.UUID
	prevSID   string
	expiresAt time.Time
}

type memDesktopTicketEntry struct {
	payload   desktopOIDCTicket
	expiresAt time.Time
}

func NewService(db *pgxpool.Pool, rdb *redis.Client, keyring *crypto.KeyRing, cfg *config.Config, logger *slog.Logger) *Service {
	cookieSecure := false
	if cfg != nil {
		cookieSecure = cfg.CookieSecure
	}
	var wrapped dbx.DB
	if db != nil {
		wrapped = dbx.WrapPG(db)
	}
	return &Service{
		db:              db,
		dbxDB:           wrapped,
		rdb:             rdb,
		keyring:         keyring,
		cfg:             cfg,
		cookieSecure:    cookieSecure,
		logger:          logger,
		localSessions:   make(map[string]*localSessionEntry),
		passkeyKV:       localbus.NewKV(),
		passkeyStopCh:   make(chan struct{}),
		memBlocklist:    make(map[uuid.UUID]BlocklistEntry),
		memSessTouch:    make(map[string]sessTouchEntry),
		memUserActTouch: make(map[uuid.UUID]time.Time),
		memRate:         make(map[string]memRateBucket),
		memOIDCTOTP:     make(map[string]memOIDCTOTPEntry),
		alertSem:        make(chan struct{}, 16),
		memAlertDedup:   make(map[string]time.Time),
	}
}

func (s *Service) SetSettingsStore(st *settings.Store) {
	if s == nil {
		return
	}
	s.settingsStore = st
}

func (s *Service) SetSSEHub(hub *sse.Hub) {
	if s == nil {
		return
	}
	s.sseHub = hub
	if hub != nil {
		hub.SetUserActiveChecker(func(ctx context.Context, userID uuid.UUID) bool {
			if s.coreDB() == nil && s.userStateFetcher == nil {
				return true
			}
			st, err := s.getUserState(ctx, userID)
			if err != nil {
				return true
			}
			return st != nil && st.IsActive
		})
		hub.SetIPBlockedChecker(func(ctx context.Context, ip string) bool {
			blocked, _ := s.IsIPBlocked(ctx, ip)
			return blocked
		})
	}
}

func (s *Service) SetUserDisconnectHook(fn func(ctx context.Context, userID uuid.UUID)) {
	if s == nil {
		return
	}
	s.userDisconnectHook = fn
}

// SetUserContainmentHook registers a containment callback invoked ONLY when an account is disabled
// or permanently deleted (e.g., freezing mail accounts/IDLE, cancelling scheduled outbound mail, and
// rejecting pending MCP write actions). Routine password resets or session revocations do NOT call this.
func (s *Service) SetUserContainmentHook(fn func(ctx context.Context, userID uuid.UUID)) {
	if s == nil {
		return
	}
	s.userContainmentHook = fn
}

func (s *Service) effectiveSettingsStore() *settings.Store {
	if s == nil {
		return nil
	}
	if s.settingsStore != nil {
		return s.settingsStore
	}
	if cdb := s.coreDB(); cdb != nil {
		return settings.NewStoreWithDB(cdb, s.keyring, s.cfg)
	}
	return nil
}

func (s *Service) isCloudMode() bool {
	return s != nil && s.cfg != nil && s.cfg.IsCloud()
}

// IsLocal reports whether the auth service is running in single-user desktop local mode.
func (s *Service) IsLocal() bool {
	return s != nil && s.cfg != nil && s.cfg.IsLocal()
}

func (s *Service) startPasskeySweeper() {
	if s == nil || s.passkeyKV == nil || s.passkeyStopCh == nil {
		return
	}
	s.passkeySweepOnce.Do(func() {
		s.passkeyKV.StartSweeper(s.passkeyStopCh)
	})
}

// Stop releases background goroutines owned by Service (such as the in-memory passkey challenge sweeper).
func (s *Service) Stop() {
	if s == nil || s.passkeyStopCh == nil {
		return
	}
	s.passkeyStopOnce.Do(func() {
		close(s.passkeyStopCh)
	})
}

func (s *Service) safeHTTPClient(timeout time.Duration) *http.Client {
	return netguard.NewSafeHTTPClient(timeout, !s.isCloudMode(), 3)
}

func (s *Service) notifyUserDisconnect(ctx context.Context, userID uuid.UUID) {
	if s == nil || userID == uuid.Nil {
		return
	}
	if s.sseHub != nil {
		_ = s.sseHub.DisconnectUser(ctx, userID)
	}
	if s.userDisconnectHook != nil {
		s.userDisconnectHook(ctx, userID)
	}
}

func (s *Service) notifyUserContainment(ctx context.Context, userID uuid.UUID) {
	if s == nil || userID == uuid.Nil {
		return
	}
	if s.userContainmentHook != nil {
		s.userContainmentHook(ctx, userID)
	}
}

func (s *Service) Config() *config.Config {
	if s == nil {
		return nil
	}
	return s.cfg
}

func (s *Service) Redis() *redis.Client {
	if s == nil {
		return nil
	}
	return s.rdb
}

// ValidatePassword 校验密码长度（至少 8 个字符，不超过 128 字节）。
func ValidatePassword(password string) error {
	if utf8.RuneCountInString(password) < minPasswordLength {
		return ErrWeakPassword
	}
	if len(password) > maxPasswordLength {
		return fmt.Errorf("password must be at most %d bytes", maxPasswordLength)
	}
	return nil
}

func (s *Service) EnsureBootstrapAdmin(ctx context.Context, email, password, displayName string) error {
	if email == "" || password == "" {
		return nil
	}
	cdb := s.coreDB()
	if cdb == nil {
		return fmt.Errorf("auth.EnsureBootstrapAdmin: database unavailable")
	}
	var count int
	if err := cdb.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return fmt.Errorf("auth.EnsureBootstrapAdmin: count users: %w", err)
	}
	if count > 0 {
		return nil
	}
	if err := ValidatePassword(password); err != nil {
		return fmt.Errorf("auth.EnsureBootstrapAdmin: %w", err)
	}
	hash, err := crypto.HashPassword(password)
	if err != nil {
		return fmt.Errorf("auth.EnsureBootstrapAdmin: hash password: %w", err)
	}
	now := dbx.NowUTC()
	_, err = cdb.Exec(ctx, `
		INSERT INTO users (id, email, display_name, password_hash, role, email_verified_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'admin', $5, $5, $5)
	`, uuid.New(), strings.ToLower(strings.TrimSpace(email)), displayName, hash, now)
	if err != nil {
		return fmt.Errorf("auth.EnsureBootstrapAdmin: insert admin %q: %w", email, err)
	}
	if s.logger != nil {
		s.logger.Info("bootstrapped initial admin user", "email", email)
	}
	return nil
}

func verifyLoginPasswordAndActive(password string, passHash *string, isActive bool) error {
	if passHash == nil || strings.TrimSpace(*passHash) == "" {
		return ErrInvalidCredentials
	}
	ok, err := crypto.VerifyPassword(password, *passHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	if !isActive {
		return ErrUserDisabled
	}
	return nil
}

func (s *Service) Login(ctx context.Context, email, password, totpCode, clientIP string) (*SessionData, *User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		clientIP = ClientIPFromContext(ctx)
	}
	if clientIP != "" {
		if err := s.CheckIPBlocked(ctx, clientIP); err != nil {
			return nil, nil, err
		}
	}
	if err := s.checkLoginRateLimit(ctx, clientIP, email); err != nil {
		return nil, nil, err
	}

	cdb := s.coreDB()
	if cdb == nil {
		return nil, nil, fmt.Errorf("auth.Login: database unavailable")
	}
	var u User
	var passHash *string
	var totpEnc []byte
	err := cdb.QueryRow(ctx, `
		SELECT id, email, display_name, role, totp_enabled, totp_secret_enc, is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, password_hash, created_at
		FROM users
		WHERE email = $1
	`, email).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &totpEnc, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &passHash, &u.CreatedAt)
	if dbx.IsNoRows(err) {
		s.bumpLoginFail(ctx, clientIP, email)
		return nil, nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, nil, fmt.Errorf("auth.Login: query user %q: %w", email, err)
	}
	// 先校验密码哈希，再检查 is_active，防止未授权枚举禁用账号
	if authErr := verifyLoginPasswordAndActive(password, passHash, u.IsActive); authErr != nil {
		s.bumpLoginFail(ctx, clientIP, email)
		return nil, nil, authErr
	}
	u.HasPassword = passHash != nil && strings.TrimSpace(*passHash) != ""

	if u.TOTPEnabled {
		totpCode = strings.TrimSpace(totpCode)
		if totpCode == "" {
			// 主密码撞中 2FA 账号时独立限流（10 次/5 分钟），严防无痕批量测密
			if err := s.checkAndBump2FAChallenge(ctx, clientIP, email); err != nil {
				return nil, nil, err
			}
			return nil, nil, ErrTOTPRequired
		}
		usedRecovery, err := s.verifyTOTPWithSecret(ctx, u.ID, totpCode, totpEnc)
		if err != nil {
			s.bumpLoginFail(ctx, clientIP, email)
			return nil, nil, err
		}
		if usedRecovery {
			uid := u.ID
			s.RecordAudit(ctx, AuditEvent{
				ActorUserID: &uid,
				ActorEmail:  u.Email,
				Action:      "auth.totp.recovery_used",
				TargetType:  "user",
				TargetID:    u.ID.String(),
				IPAddress:   clientIP,
				UserAgent:   UserAgentFromContext(ctx),
				Status:      "success",
			})
		}
	}

	s.clearLoginEmailFail(ctx, email)
	s.clear2FAChallenge(ctx, clientIP, email)
	s.checkAdminNewIPLoginBeforeSession(ctx, &u, clientIP, "password")

	sess, err := s.createSessionWithMeta(ctx, &u, clientIP, UserAgentFromContext(ctx), "password")
	if err != nil {
		return nil, nil, err
	}
	return sess, &u, nil
}

func (s *Service) RegisterWithInvite(ctx context.Context, email, displayName, password, inviteCode string) (*SessionData, *User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	displayName = strings.TrimSpace(displayName)
	inviteCode = strings.TrimSpace(inviteCode)
	if email == "" || !strings.Contains(email, "@") {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: invalid email")
	}
	if err := s.CheckEmailDomainBlocked(ctx, email); err != nil {
		return nil, nil, err
	}
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	if inviteCode == "" {
		return nil, nil, ErrInvalidInvite
	}
	if err := ValidatePassword(password); err != nil {
		return nil, nil, err
	}
	if s.db == nil {
		return nil, nil, ErrFeatureUnavailableInLocalMode
	}
	passHash, err := crypto.HashPassword(password)
	if err != nil {
		return nil, nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	codeHash := crypto.SHA256Hex(inviteCode)
	var inviteID uuid.UUID
	var maxUses, usedCount int
	var expiresAt, revokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, max_uses, used_count, expires_at, revoked_at
		FROM invite_codes
		WHERE code_hash = $1
		FOR UPDATE
	`, codeHash).Scan(&inviteID, &maxUses, &usedCount, &expiresAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrInvalidInvite
	}
	if err != nil {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: lock invite: %w", err)
	}
	if revokedAt != nil || usedCount >= maxUses || (expiresAt != nil && time.Now().After(*expiresAt)) {
		return nil, nil, ErrInvalidInvite
	}

	var existing bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE email = $1)`, email).Scan(&existing); err != nil {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: check email: %w", err)
	}
	if existing {
		return nil, nil, ErrEmailExists
	}

	var u User
	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, display_name, password_hash, role)
		VALUES ($1, $2, $3, 'member')
		RETURNING id, email, display_name, role, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
	`, email, displayName, passHash).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.HasPassword, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt)
	if err != nil {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: insert user %q: %w", email, err)
	}

	if _, err := tx.Exec(ctx, `UPDATE invite_codes SET used_count = used_count + 1 WHERE id = $1`, inviteID); err != nil {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: increment invite usage: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, fmt.Errorf("auth.RegisterWithInvite: commit: %w", err)
	}

	sess, err := s.createSessionWithMeta(ctx, &u, ClientIPFromContext(ctx), UserAgentFromContext(ctx), "invite")
	if err != nil {
		return nil, nil, err
	}
	return sess, &u, nil
}

func (s *Service) GetUserByID(ctx context.Context, userID uuid.UUID) (*User, error) {
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.GetUserByID(%s): database unavailable", userID)
	}
	var u User
	var err error
	if cdb.Dialect().IsSQLite() {
		var passHash *string
		err = cdb.QueryRow(ctx, `
			SELECT id, email, display_name, role, totp_enabled, password_hash,
			       is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
			FROM users
			WHERE id = $1
		`, userID).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &passHash, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt)
		if err == nil {
			u.HasPassword = passHash != nil && strings.TrimSpace(*passHash) != ""
			u.HasOIDC = false
		}
	} else {
		err = cdb.QueryRow(ctx, `
			SELECT id, email, display_name, role, totp_enabled,
			       (COALESCE(password_hash, '') <> ''),
			       EXISTS(SELECT 1 FROM user_identities WHERE user_id = users.id),
			       is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
			FROM users
			WHERE id = $1
		`, userID).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &u.HasPassword, &u.HasOIDC, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt)
	}
	if dbx.IsNoRows(err) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("auth.GetUserByID(%s): %w", userID, err)
	}
	if cnt, pErr := s.CountPasskeys(ctx, userID); pErr == nil && cnt > 0 {
		u.HasPasskeys = true
	}
	return &u, nil
}

// NormalizeDisplayName trims surrounding whitespace and rejects control characters or names over 64 runes.
func NormalizeDisplayName(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if utf8.RuneCountInString(cleaned) > 64 {
		return "", ErrInvalidDisplayName
	}
	for _, r := range cleaned {
		if r < 0x20 || r == 0x7f {
			return "", ErrInvalidDisplayName
		}
	}
	return cleaned, nil
}

// UpdateDisplayName updates a user's self-service display name and invalidates cached session state.
func (s *Service) UpdateDisplayName(ctx context.Context, userID uuid.UUID, rawDisplayName string) (*User, error) {
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.UpdateDisplayName: database unavailable")
	}
	if userID == uuid.Nil {
		return nil, ErrUserNotFound
	}
	cleaned, err := NormalizeDisplayName(rawDisplayName)
	if err != nil {
		return nil, err
	}
	tag, qerr := cdb.Exec(ctx, `
		UPDATE users
		SET display_name = $1, updated_at = $2
		WHERE id = $3
	`, cleaned, dbx.NowUTC(), userID)
	if qerr != nil {
		return nil, fmt.Errorf("auth.UpdateDisplayName(%s): %w", userID, qerr)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrUserNotFound
	}
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, userStateKey(userID)).Err()
	}
	return s.GetUserByID(ctx, userID)
}

// AcceptToS 记录用户对指定版本服务条款与隐私政策的同意时间（GDPR 合规审计）。
func (s *Service) AcceptToS(ctx context.Context, userID uuid.UUID, version string) error {
	cdb := s.coreDB()
	if cdb == nil {
		return fmt.Errorf("auth.AcceptToS: database unavailable")
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return fmt.Errorf("auth.AcceptToS: version is required")
	}
	if userID == uuid.Nil {
		return ErrUserNotFound
	}
	now := dbx.NowUTC()
	tag, err := cdb.Exec(ctx, `
		UPDATE users
		SET tos_version = $1, tos_accepted_at = $2, updated_at = $2
		WHERE id = $3
	`, version, now, userID)
	if err != nil {
		return fmt.Errorf("auth.AcceptToS: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func lockActiveAdminsTx(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]struct{}, error) {
	rows, err := tx.Query(ctx, `
		SELECT id FROM users
		WHERE role = 'admin' AND is_active = TRUE
		ORDER BY id
		FOR UPDATE
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	activeAdmins := make(map[uuid.UUID]struct{}, 4)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		activeAdmins[id] = struct{}{}
	}
	return activeAdmins, rows.Err()
}

// IsSoleActiveAdmin reports whether userID is currently the last active administrator in users.
func (s *Service) IsSoleActiveAdmin(ctx context.Context, userID uuid.UUID) (bool, error) {
	if s == nil || s.db == nil || userID == uuid.Nil {
		return false, nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("auth.IsSoleActiveAdmin: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	activeAdmins, err := lockActiveAdminsTx(ctx, tx)
	if err != nil {
		return false, fmt.Errorf("auth.IsSoleActiveAdmin: lock active admins: %w", err)
	}
	if _, isTargetActiveAdmin := activeAdmins[userID]; !isTargetActiveAdmin {
		return false, nil
	}
	return len(activeAdmins) <= 1, nil
}

// DeleteUserCascade 事务级联注销账号并吊销全量会话/Token，同时在级联删除前收集所有附件与邮件原文的 blob_key 供调用方清理引用计数。
func (s *Service) DeleteUserCascade(ctx context.Context, userID uuid.UUID) ([]string, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	if userID == uuid.Nil {
		return nil, ErrUserNotFound
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	activeAdmins, err := lockActiveAdminsTx(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: lock active admins: %w", err)
	}
	if _, isTargetActiveAdmin := activeAdmins[userID]; isTargetActiveAdmin && len(activeAdmins) <= 1 {
		return nil, ErrSoleAdmin
	}

	var email string
	err = tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: lock user: %w", err)
	}
	s.notifyUserContainment(ctx, userID)

	// 注意：去重存储 sha256/ key 在每条记录均持有独立引用计数，不可去重跳过；非去重 key 按幂等去重避免重复删同一路径。
	nonDedupSeen := make(map[string]struct{})
	blobKeys := make([]string, 0)
	collectKeys := func(query string) error {
		rows, qErr := tx.Query(ctx, query, userID)
		if qErr != nil {
			return qErr
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			if sErr := rows.Scan(&key); sErr != nil {
				return sErr
			}
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if !strings.HasPrefix(key, "sha256/") {
				if _, dup := nonDedupSeen[key]; dup {
					continue
				}
				nonDedupSeen[key] = struct{}{}
			}
			blobKeys = append(blobKeys, key)
		}
		return rows.Err()
	}

	if err := collectKeys(`SELECT blob_key FROM attachments WHERE user_id = $1 AND blob_key <> ''`); err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: collect attachment blobs: %w", err)
	}
	if err := collectKeys(`SELECT raw_blob_key FROM messages WHERE user_id = $1 AND raw_blob_key IS NOT NULL AND raw_blob_key <> ''`); err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: collect raw message blobs: %w", err)
	}
	if err := collectKeys(`SELECT blob_key FROM upload_blobs WHERE user_id = $1 AND blob_key <> ''`); err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: collect upload blobs: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: revoke api tokens: %w", err)
	}
	if email != "" {
		if _, err := tx.Exec(ctx, `DELETE FROM auth_verification_tokens WHERE email = $1`, email); err != nil {
			return nil, fmt.Errorf("auth.DeleteUserCascade: clear verification tokens: %w", err)
		}
	}

	var convTable *string
	var convIDs []uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT to_regclass('public.ai_conversations')::text`).Scan(&convTable); err == nil && convTable != nil {
		cRows, cErr := tx.Query(ctx, `SELECT id FROM ai_conversations WHERE user_id = $1`, userID)
		if cErr == nil {
			for cRows.Next() {
				var cid uuid.UUID
				if cRows.Scan(&cid) == nil && cid != uuid.Nil {
					convIDs = append(convIDs, cid)
				}
			}
			cRows.Close()
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: delete user: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("auth.DeleteUserCascade: commit: %w", err)
	}

	_, _ = s.RevokeAllUserSessionsWithReason(ctx, userID, "account_deleted")
	if s.rdb != nil {
		delKeys := make([]string, 0, 5+len(convIDs))
		delKeys = append(delKeys,
			userActiveKeyPrefix+userID.String(),
			totpPendingKey(userID),
			userStateKey(userID),
			"privacy:sess:"+userID.String(),
			"privacy:sess:user:"+userID.String(),
		)
		for _, cid := range convIDs {
			delKeys = append(delKeys, "privacy:sess:conv:"+cid.String())
		}
		_ = s.rdb.Del(ctx, delKeys...).Err()
		if email != "" {
			s.clearLoginEmailFail(ctx, email)
		}
	}
	s.notifyUserDisconnect(ctx, userID)
	return blobKeys, nil
}

// ChangePassword 用户修改自身密码：校验防爆破限流、旧密码与新密码长度，修改后吊销该用户其他会话（含掐断其他 SSE 流）、全部 Step-Up 令牌与全部 MCP api_tokens。
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, currentPassword, newPassword, currentSID string) error {
	return s.ChangePasswordWithIP(ctx, userID, currentPassword, newPassword, currentSID, ClientIPFromContext(ctx))
}

// ChangePasswordWithIP 带显式客户端 IP 限流的密码修改方法。
func (s *Service) ChangePasswordWithIP(ctx context.Context, userID uuid.UUID, currentPassword, newPassword, currentSID, clientIP string) error {
	if err := s.checkCredentialRateLimit(ctx, "change_pwd", userID, clientIP); err != nil {
		return err
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	cdb := s.coreDB()
	if cdb == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	var passHash *string
	err := cdb.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&passHash)
	if dbx.IsNoRows(err) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("auth.ChangePassword: load user: %w", err)
	}
	if passHash == nil || strings.TrimSpace(*passHash) == "" {
		return fmt.Errorf("account does not have a local password")
	}
	ok, err := crypto.VerifyPassword(currentPassword, *passHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	if _, err := cdb.Exec(ctx, `UPDATE users SET password_hash = $1, updated_at = $2 WHERE id = $3`, newHash, dbx.NowUTC(), userID); err != nil {
		return fmt.Errorf("auth.ChangePassword: update password: %w", err)
	}
	_, _ = s.RevokeOtherUserSessionsWithReason(ctx, userID, currentSID, "password_changed")
	if s.sseHub != nil {
		if strings.TrimSpace(currentSID) == "" {
			_ = s.sseHub.DisconnectUser(ctx, userID)
		} else {
			_ = s.sseHub.DisconnectOtherSessions(ctx, userID, HashSessionID(currentSID))
		}
	}
	_ = s.RevokeStepUpTokens(ctx, userID)
	_, _ = s.RevokeAllUserAPITokens(ctx, userID)
	return nil
}

// AdminSetUserStatus 管理员启用/禁用用户；不可禁用自己或唯一活跃管理员，禁用时立即清除状态缓存并吊销全部会话、MCP Token 及 SSE 连接。
func (s *Service) AdminSetUserStatus(ctx context.Context, adminID, targetUserID uuid.UUID, isActive bool) (*User, error) {
	if adminID == targetUserID && !isActive {
		return nil, ErrCannotDisableSelf
	}
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth.AdminSetUserStatus: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if !isActive {
		activeAdmins, lErr := lockActiveAdminsTx(ctx, tx)
		if lErr != nil {
			return nil, fmt.Errorf("auth.AdminSetUserStatus: lock active admins: %w", lErr)
		}
		if _, isTargetActiveAdmin := activeAdmins[targetUserID]; isTargetActiveAdmin && len(activeAdmins) <= 1 {
			return nil, ErrSoleAdmin
		}
	}

	var u User
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET is_active = $1, updated_at = now()
		WHERE id = $2
		RETURNING id, email, display_name, role, totp_enabled, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
	`, isActive, targetUserID).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &u.HasPassword, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("auth.AdminSetUserStatus: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("auth.AdminSetUserStatus: commit: %w", err)
	}
	s.invalidateUserStateCache(ctx, targetUserID)
	if !isActive {
		_, _ = s.RevokeAllUserSessionsWithReason(ctx, targetUserID, "admin_disabled")
		_, _ = s.RevokeAllUserAPITokens(ctx, targetUserID)
		s.notifyUserContainment(ctx, targetUserID)
		s.notifyUserDisconnect(ctx, targetUserID)
	}
	return &u, nil
}

// AdminSetUserRole 管理员修改用户角色（禁止降权自己或唯一活跃管理员），并立即同步刷新该用户所有 Redis sess:* 角色缓存与清理 Step-Up。
func (s *Service) AdminSetUserRole(ctx context.Context, adminID, targetUserID uuid.UUID, role string) (*User, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role != "admin" && role != "member" {
		return nil, ErrInvalidRole
	}
	if adminID == targetUserID && role != "admin" {
		return nil, ErrCannotDemoteSelf
	}
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth.AdminSetUserRole: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if role != "admin" {
		activeAdmins, lErr := lockActiveAdminsTx(ctx, tx)
		if lErr != nil {
			return nil, fmt.Errorf("auth.AdminSetUserRole: lock active admins: %w", lErr)
		}
		if _, isTargetActiveAdmin := activeAdmins[targetUserID]; isTargetActiveAdmin && len(activeAdmins) <= 1 {
			return nil, ErrSoleAdmin
		}
	}

	var u User
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET role = $1, updated_at = now()
		WHERE id = $2
		RETURNING id, email, display_name, role, totp_enabled, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
	`, role, targetUserID).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &u.HasPassword, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("auth.AdminSetUserRole: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("auth.AdminSetUserRole: commit: %w", err)
	}
	s.invalidateUserStateCache(ctx, targetUserID)
	s.refreshUserRedisSessionsRole(ctx, targetUserID, role)
	_ = s.RevokeStepUpTokens(ctx, targetUserID)
	return &u, nil
}

func (s *Service) refreshUserRedisSessionsRole(ctx context.Context, userID uuid.UUID, newRole string) {
	if s == nil || s.rdb == nil || userID == uuid.Nil {
		return
	}
	sids, err := s.rdb.SMembers(ctx, userSessionsKey(userID)).Result()
	if err != nil {
		return
	}
	for _, sid := range sids {
		if sid == "" {
			continue
		}
		key := sessionKey(sid)
		raw, gErr := s.rdb.Get(ctx, key).Bytes()
		if gErr != nil {
			continue
		}
		var sess SessionData
		if json.Unmarshal(raw, &sess) != nil {
			_ = s.rdb.Del(ctx, key).Err()
			continue
		}
		sess.Role = newRole
		ttl, tErr := s.rdb.TTL(ctx, key).Result()
		if tErr != nil || ttl <= 0 {
			ttl = SessionTTL
		}
		if updated, mErr := json.Marshal(&sess); mErr == nil {
			_ = s.rdb.Set(ctx, key, updated, ttl).Err()
		}
	}
}

// AdminResetPassword 管理员重置指定用户密码并强制踢出全部会话与吊销全部 MCP api_tokens。
func (s *Service) AdminResetPassword(ctx context.Context, targetUserID uuid.UUID, newPassword string) error {
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `UPDATE users SET password_hash = $1, updated_at = now() WHERE id = $2`, newHash, targetUserID)
	if err != nil {
		return fmt.Errorf("auth.AdminResetPassword: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	_, _ = s.RevokeAllUserSessionsWithReason(ctx, targetUserID, "admin_password_reset")
	_, _ = s.RevokeAllUserAPITokens(ctx, targetUserID)
	s.notifyUserDisconnect(ctx, targetUserID)
	return nil
}

// AdminRevokeUserSessions 管理员强制踢出指定用户全部会话。
func (s *Service) AdminRevokeUserSessions(ctx context.Context, targetUserID uuid.UUID) (int, error) {
	if s.db == nil {
		return 0, ErrFeatureUnavailableInLocalMode
	}
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, targetUserID).Scan(&exists); err != nil {
		return 0, fmt.Errorf("auth.AdminRevokeUserSessions: %w", err)
	}
	if !exists {
		return 0, ErrUserNotFound
	}
	cnt, err := s.RevokeAllUserSessionsWithReason(ctx, targetUserID, "admin_revoked")
	s.notifyUserDisconnect(ctx, targetUserID)
	return cnt, err
}

// AdminCreateUser 管理员直接在后台创建新用户（支持显式指定角色与邮箱已验证状态）。
func (s *Service) AdminCreateUser(ctx context.Context, email, displayName, password, role string, emailVerified bool) (*User, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") || strings.ContainsAny(email, " \r\n\t\x00") {
		return nil, fmt.Errorf("auth.AdminCreateUser: invalid email address")
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" || role == "user" {
		role = "member"
	}
	if role != "admin" && role != "member" {
		return nil, ErrInvalidRole
	}
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	passHash, err := crypto.HashPassword(password)
	if err != nil {
		return nil, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	var verifiedAt *time.Time
	if emailVerified {
		t := time.Now().UTC()
		verifiedAt = &t
	}
	var u User
	err = s.db.QueryRow(ctx, `
		INSERT INTO users (email, display_name, password_hash, role, is_active, email_verified_at)
		VALUES ($1, $2, $3, $4, TRUE, $5)
		RETURNING id, email, display_name, role, totp_enabled, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
	`, email, displayName, passHash, role, verifiedAt).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &u.HasPassword, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique") {
			return nil, ErrEmailExists
		}
		return nil, fmt.Errorf("auth.AdminCreateUser: %w", err)
	}
	return &u, nil
}

// AdminSetEmailVerified 管理员人工设置或撤销目标用户的邮箱验证状态。
func (s *Service) AdminSetEmailVerified(ctx context.Context, targetUID uuid.UUID, verified bool) error {
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	if targetUID == uuid.Nil {
		return ErrUserNotFound
	}
	var sql string
	if verified {
		sql = `UPDATE users SET email_verified_at = COALESCE(email_verified_at, now()), updated_at = now() WHERE id = $1`
	} else {
		sql = `UPDATE users SET email_verified_at = NULL, updated_at = now() WHERE id = $1`
	}
	tag, err := s.db.Exec(ctx, sql, targetUID)
	if err != nil {
		return fmt.Errorf("auth.AdminSetEmailVerified: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	s.invalidateUserStateCache(ctx, targetUID)
	return nil
}

// AdminRevokeUserSessionByHash 管理员按 session_id_hash 精准踢出目标用户的单个在线设备会话并同步掐断对应 SSE 流。
func (s *Service) AdminRevokeUserSessionByHash(ctx context.Context, targetUID uuid.UUID, hash string) error {
	return s.RevokeUserSessionByHashWithReason(ctx, targetUID, hash, "admin_revoked_device")
}

func (s *Service) CreateInvite(ctx context.Context, creatorID uuid.UUID, maxUses int, expiresInHours int) (string, *Invite, error) {
	if s.db == nil {
		return "", nil, ErrFeatureUnavailableInLocalMode
	}
	if maxUses <= 0 {
		maxUses = 1
	}
	rawCode, err := crypto.RandomToken(18)
	if err != nil {
		return "", nil, err
	}
	codeHash := crypto.SHA256Hex(rawCode)
	hint := rawCode
	if len(hint) > 8 {
		hint = hint[:8] + "..."
	}
	var expiresAt *time.Time
	if expiresInHours > 0 {
		t := time.Now().UTC().Add(time.Duration(expiresInHours) * time.Hour)
		expiresAt = &t
	}

	var inv Invite
	err = s.db.QueryRow(ctx, `
		INSERT INTO invite_codes (code_hash, code_hint, created_by, max_uses, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, code_hint, max_uses, used_count, expires_at, revoked_at, created_at
	`, codeHash, hint, creatorID, maxUses, expiresAt).Scan(
		&inv.ID, &inv.CodeHint, &inv.MaxUses, &inv.UsedCount, &inv.ExpiresAt, &inv.RevokedAt, &inv.CreatedAt,
	)
	if err != nil {
		return "", nil, fmt.Errorf("auth.CreateInvite: %w", err)
	}
	return rawCode, &inv, nil
}

func (s *Service) ListInvites(ctx context.Context) ([]Invite, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, code_hint, max_uses, used_count, expires_at, revoked_at, created_at
		FROM invite_codes
		ORDER BY created_at DESC
		LIMIT 100
	`)
	if err != nil {
		return nil, fmt.Errorf("auth.ListInvites: %w", err)
	}
	defer rows.Close()

	out := make([]Invite, 0)
	for rows.Next() {
		var inv Invite
		if err := rows.Scan(&inv.ID, &inv.CodeHint, &inv.MaxUses, &inv.UsedCount, &inv.ExpiresAt, &inv.RevokedAt, &inv.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth.ListInvites: scan: %w", err)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *Service) RevokeInvite(ctx context.Context, inviteID uuid.UUID) error {
	if s.db == nil {
		return ErrFeatureUnavailableInLocalMode
	}
	_, err := s.db.Exec(ctx, `UPDATE invite_codes SET revoked_at = now() WHERE id = $1`, inviteID)
	if err != nil {
		return fmt.Errorf("auth.RevokeInvite(%s): %w", inviteID, err)
	}
	return nil
}

func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, email, display_name, role, totp_enabled, (COALESCE(password_hash, '') <> ''), is_active, COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
		FROM users
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("auth.ListUsers: %w", err)
	}
	defer rows.Close()

	out := make([]User, 0)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &u.HasPassword, &u.IsActive, &u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth.ListUsers: scan: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func escapeILIKEPattern(raw string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.TrimSpace(raw)) + "%"
}

// ListUsersPaginated 管理后台富用户分页检索：支持邮箱/昵称模糊匹配，返回套餐、点数余额、邮箱连接数、存储用量与最近活跃时间。
func (s *Service) ListUsersPaginated(ctx context.Context, filter AdminUserFilter) ([]AdminUserSummary, int, error) {
	if s.db == nil {
		return nil, 0, ErrFeatureUnavailableInLocalMode
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	argIdx := 1

	if q := strings.TrimSpace(filter.Query); q != "" {
		conds = append(conds, fmt.Sprintf(`(u.email ILIKE $%d ESCAPE '\' OR u.display_name ILIKE $%d ESCAPE '\')`, argIdx, argIdx))
		args = append(args, escapeILIKEPattern(q))
		argIdx++
	}
	if role := strings.ToLower(strings.TrimSpace(filter.Role)); role != "" {
		conds = append(conds, fmt.Sprintf("u.role = $%d", argIdx))
		args = append(args, role)
		argIdx++
	}
	if filter.IsActive != nil {
		conds = append(conds, fmt.Sprintf("u.is_active = $%d", argIdx))
		args = append(args, *filter.IsActive)
		argIdx++
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	countSQL := fmt.Sprintf("SELECT COUNT(*) FROM users u %s", whereClause)
	if err := s.db.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("auth.ListUsersPaginated: count: %w", err)
	}

	querySQL := fmt.Sprintf(`
		SELECT
			u.id,
			u.email,
			u.display_name,
			u.role,
			u.totp_enabled,
			u.is_active,
			u.email_verified_at,
			GREATEST(u.last_active_at, (SELECT MAX(us2.last_active_at) FROM user_sessions us2 WHERE us2.user_id = u.id)),
			COALESCE((SELECT sub.plan_id FROM user_subscriptions sub WHERE sub.user_id = u.id), 'free'),
			COALESCE(cw.paid_credits, 0),
			CASE
				WHEN EXISTS (SELECT 1 FROM credit_buckets cb2 WHERE cb2.user_id = u.id)
				THEN COALESCE((SELECT SUM(cb.remaining_credits) FROM credit_buckets cb WHERE cb.user_id = u.id AND cb.remaining_credits > 0 AND cb.expires_at > now()), 0)
				ELSE COALESCE(cw.bonus_credits, 0)
			END AS active_bonus,
			(SELECT COUNT(*) FROM mail_accounts ma WHERE ma.user_id = u.id),
			u.storage_used_bytes,
			u.settings_json,
			u.tos_version,
			u.tos_accepted_at,
			u.created_at
		FROM users u
		LEFT JOIN credit_wallets cw ON cw.user_id = u.id
		%s
		ORDER BY u.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)
	queryArgs := append(args, limit, offset)

	rows, err := s.db.Query(ctx, querySQL, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("auth.ListUsersPaginated: query: %w", err)
	}
	defer rows.Close()

	out := make([]AdminUserSummary, 0)
	for rows.Next() {
		var item AdminUserSummary
		if err := rows.Scan(
			&item.ID,
			&item.Email,
			&item.DisplayName,
			&item.Role,
			&item.TOTPEnabled,
			&item.IsActive,
			&item.EmailVerifiedAt,
			&item.LastActiveAt,
			&item.PlanID,
			&item.PaidCredits,
			&item.BonusCredits,
			&item.MailAccountCount,
			&item.StorageUsedBytes,
			&item.Settings,
			&item.ToSVersion,
			&item.ToSAcceptedAt,
			&item.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("auth.ListUsersPaginated: scan: %w", err)
		}
		item.TotalCredits = item.PaidCredits + item.BonusCredits
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Service) createSession(ctx context.Context, u *User) (*SessionData, error) {
	return s.createSessionWithMeta(ctx, u, ClientIPFromContext(ctx), UserAgentFromContext(ctx), "password")
}

func (s *Service) createSessionWithMeta(ctx context.Context, u *User, ip, ua, loginMethod string) (*SessionData, error) {
	sid, err := crypto.RandomToken(32)
	if err != nil {
		return nil, fmt.Errorf("auth.createSession: %w", err)
	}
	now := time.Now().UTC()
	absExpires := now.Add(SessionAbsoluteMaxAge)
	method := strings.TrimSpace(loginMethod)
	if method == "" {
		method = "password"
	}
	ip = strings.TrimSpace(ip)
	ua = strings.TrimSpace(ua)
	if len(ua) > 512 {
		ua = ua[:512]
	}
	sidHash := HashSessionID(sid)

	sess := &SessionData{
		SessionID:     sid,
		SessionIDHash: sidHash,
		UserID:        u.ID,
		Email:         u.Email,
		DisplayName:   u.DisplayName,
		Role:          u.Role,
		LoginMethod:   method,
		CreatedAt:     now,
		ExpiresAt:     absExpires,
	}
	payload, err := json.Marshal(sess)
	if err != nil {
		return nil, fmt.Errorf("auth.createSession: marshal: %w", err)
	}
	slidingExpires := now.Add(SessionTTL)
	if slidingExpires.After(absExpires) {
		slidingExpires = absExpires
	}
	if s.rdb != nil {
		pipe := s.rdb.Pipeline()
		pipe.Set(ctx, sessionKey(sid), payload, SessionTTL)
		pipe.SAdd(ctx, userSessionsKey(u.ID), sid)
		pipe.Expire(ctx, userSessionsKey(u.ID), SessionAbsoluteMaxAge)
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, fmt.Errorf("auth.createSession: redis set: %w", err)
		}
	} else {
		s.storeLocalSession(sess, ip, ua, now, slidingExpires)
	}
	s.persistUserSessionRow(ctx, sidHash, u.ID, ip, ua, method, now, slidingExpires)
	return sess, nil
}

// ValidateSession 校验 Session 有效性（含 30 天绝对过期上限），结合短时用户态缓存核实 is_active 与最新 role，并节流刷新设备活跃时间。
func (s *Service) ValidateSession(ctx context.Context, sid string) (*SessionData, error) {
	return s.AuthenticateSession(ctx, sid, ClientIPFromContext(ctx), UserAgentFromContext(ctx))
}

// AuthenticateSession 校验 Session 有效性并节流同步更新 user_sessions 的 last_used_ip 与 last_active_at。
func (s *Service) AuthenticateSession(ctx context.Context, sid, ip, userAgent string) (*SessionData, error) {
	if sid == "" {
		return nil, nil
	}
	var sess SessionData
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, sessionKey(sid)).Bytes()
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("auth.ValidateSession: redis get: %w", err)
		}
		if err := json.Unmarshal(raw, &sess); err != nil {
			return nil, fmt.Errorf("auth.ValidateSession: unmarshal: %w", err)
		}
	} else {
		loaded := s.loadLocalSession(sid)
		if loaded == nil {
			return nil, nil
		}
		sess = *loaded
	}
	if sess.SessionIDHash == "" {
		sess.SessionIDHash = HashSessionID(sid)
	}
	now := time.Now().UTC()
	absExp := sess.ExpiresAt
	if absExp.IsZero() && !sess.CreatedAt.IsZero() {
		absExp = sess.CreatedAt.Add(SessionAbsoluteMaxAge)
	}
	if !absExp.IsZero() && !now.Before(absExp) {
		_ = s.RevokeSessionWithReason(ctx, sid, "expired_absolute")
		return nil, nil
	}

	state, err := s.getUserState(ctx, sess.UserID)
	if err != nil {
		return nil, fmt.Errorf("auth.ValidateSession: user state: %w", err)
	}
	if state == nil || !state.IsActive {
		_ = s.RevokeSessionWithReason(ctx, sid, "user_disabled")
		return nil, nil
	}

	sess.Role = state.Role
	if state.Email != "" {
		sess.Email = state.Email
	}
	if state.DisplayName != "" {
		sess.DisplayName = state.DisplayName
	}

	nextTTL := SessionTTL
	if !absExp.IsZero() {
		if rem := absExp.Sub(now); rem < nextTTL {
			nextTTL = rem
		}
	}
	if nextTTL > 0 {
		if s.rdb != nil {
			_ = s.rdb.Expire(ctx, sessionKey(sid), nextTTL).Err()
			_ = s.rdb.Expire(ctx, userSessionsKey(sess.UserID), SessionAbsoluteMaxAge).Err()
		} else {
			s.touchLocalSession(sid, ip, userAgent, nextTTL)
		}
	}

	s.touchSessionForensicsThrottled(ctx, sess.SessionIDHash, sess.UserID, ip, userAgent)
	return &sess, nil
}

func (s *Service) GetSession(ctx context.Context, sid string) (*SessionData, error) {
	return s.ValidateSession(ctx, sid)
}

func (s *Service) getUserState(ctx context.Context, userID uuid.UUID) (*cachedUserState, error) {
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, userStateKey(userID)).Bytes()
		if err == nil {
			var st cachedUserState
			if json.Unmarshal(raw, &st) == nil {
				return &st, nil
			}
		}
	}

	var st *cachedUserState
	var err error
	if s.userStateFetcher != nil {
		st, err = s.userStateFetcher(ctx, userID)
	} else if cdb := s.coreDB(); cdb != nil {
		var row cachedUserState
		qerr := cdb.QueryRow(ctx, `
			SELECT is_active, role, email, display_name
			FROM users
			WHERE id = $1
		`, userID).Scan(&row.IsActive, &row.Role, &row.Email, &row.DisplayName)
		if dbx.IsNoRows(qerr) {
			return nil, nil
		}
		if qerr != nil {
			return nil, qerr
		}
		st = &row
	} else {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, nil
	}

	if s.rdb != nil {
		if b, mErr := json.Marshal(st); mErr == nil {
			_ = s.rdb.Set(ctx, userStateKey(userID), b, userStateCacheTTL).Err()
		}
	}
	return st, nil
}

func (s *Service) invalidateUserStateCache(ctx context.Context, userID uuid.UUID) {
	if s.rdb == nil {
		return
	}
	_ = s.rdb.Del(ctx, userStateKey(userID)).Err()
}

func (s *Service) RevokeSession(ctx context.Context, sid string) error {
	return s.RevokeSessionWithReason(ctx, sid, "logout")
}

// RevokeAllUserSessions 清理用户态缓存、吊销全部 Step-Up 令牌并立即删除该用户所有活跃 Session，同时在 user_sessions 保留取证记录。
func (s *Service) RevokeAllUserSessions(ctx context.Context, userID uuid.UUID) (int, error) {
	return s.RevokeAllUserSessionsWithReason(ctx, userID, "revoke_all")
}

// RevokeOtherUserSessions 吊销该用户除 keepSID 以外的全部会话，同时清理对应会话的 Step-Up 令牌并在 user_sessions 保留取证记录。
func (s *Service) RevokeOtherUserSessions(ctx context.Context, userID uuid.UUID, keepSID string) (int, error) {
	return s.RevokeOtherUserSessionsWithReason(ctx, userID, keepSID, "revoke_other_sessions")
}

func (s *Service) SetSessionCookie(w http.ResponseWriter, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(SessionTTL.Seconds()),
	})
}

func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Service) SetOIDCStateCookie(w http.ResponseWriter, binding string) {
	http.SetCookie(w, &http.Cookie{
		Name:     OIDCStateCookieName,
		Value:    binding,
		Path:     "/api/v1/auth/oidc",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
}

func (s *Service) ClearOIDCStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     OIDCStateCookieName,
		Value:    "",
		Path:     "/api/v1/auth/oidc",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Service) sweepMemRateLocked(now time.Time) {
	if len(s.memRate) < maxMemRateEntries {
		return
	}
	var oldestKey string
	var oldestExp time.Time
	for k, b := range s.memRate {
		if !now.Before(b.expiresAt) {
			delete(s.memRate, k)
			continue
		}
		if oldestKey == "" || b.expiresAt.Before(oldestExp) {
			oldestKey = k
			oldestExp = b.expiresAt
		}
	}
	if len(s.memRate) >= maxMemRateEntries && oldestKey != "" {
		delete(s.memRate, oldestKey)
	}
}

func (s *Service) memRateGet(key string) int {
	if s == nil || key == "" {
		return 0
	}
	now := time.Now()
	s.memRateMu.Lock()
	defer s.memRateMu.Unlock()
	if s.memRate == nil {
		return 0
	}
	b, ok := s.memRate[key]
	if !ok {
		return 0
	}
	if !now.Before(b.expiresAt) {
		delete(s.memRate, key)
		return 0
	}
	return b.count
}

func (s *Service) memRateIncr(key string, window time.Duration) int {
	if s == nil || key == "" {
		return 0
	}
	now := time.Now()
	s.memRateMu.Lock()
	defer s.memRateMu.Unlock()
	if s.memRate == nil {
		s.memRate = make(map[string]memRateBucket)
	}
	b, ok := s.memRate[key]
	if !ok || !now.Before(b.expiresAt) {
		if !ok {
			s.sweepMemRateLocked(now)
		}
		b = memRateBucket{count: 1, expiresAt: now.Add(window)}
	} else {
		b.count++
	}
	s.memRate[key] = b
	return b.count
}

func (s *Service) memRateSetNX(key string, window time.Duration) bool {
	if s == nil || key == "" {
		return false
	}
	now := time.Now()
	s.memRateMu.Lock()
	defer s.memRateMu.Unlock()
	if s.memRate == nil {
		s.memRate = make(map[string]memRateBucket)
	}
	if b, ok := s.memRate[key]; ok && now.Before(b.expiresAt) {
		return false
	}
	s.sweepMemRateLocked(now)
	s.memRate[key] = memRateBucket{count: 1, expiresAt: now.Add(window)}
	return true
}

func (s *Service) memRateDel(keys ...string) {
	if s == nil || len(keys) == 0 {
		return
	}
	s.memRateMu.Lock()
	if s.memRate != nil {
		for _, k := range keys {
			delete(s.memRate, k)
		}
	}
	s.memRateMu.Unlock()
}

func (s *Service) rateGetCount(ctx context.Context, key string) int {
	if s == nil || key == "" {
		return 0
	}
	if s.rdb != nil {
		cnt, err := s.rdb.Get(ctx, key).Int()
		if err == nil {
			return cnt
		}
		if errors.Is(err, redis.Nil) {
			return 0
		}
	}
	return s.memRateGet(key)
}

func (s *Service) rateIncr(ctx context.Context, key string, window time.Duration) int {
	if s == nil || key == "" {
		return 0
	}
	if s.rdb != nil {
		cnt, err := s.rdb.Incr(ctx, key).Result()
		if err == nil {
			if cnt == 1 {
				_ = s.rdb.Expire(ctx, key, window).Err()
			} else if ttl, ttlErr := s.rdb.TTL(ctx, key).Result(); ttlErr == nil && ttl < 0 {
				_ = s.rdb.Expire(ctx, key, window).Err()
			}
			return int(cnt)
		}
	}
	return s.memRateIncr(key, window)
}

func (s *Service) rateSetNX(ctx context.Context, key string, window time.Duration) bool {
	if s == nil || key == "" {
		return false
	}
	if s.rdb != nil {
		ok, err := s.rdb.SetNX(ctx, key, "1", window).Result()
		if err == nil {
			return ok
		}
	}
	return s.memRateSetNX(key, window)
}

func (s *Service) rateDel(ctx context.Context, keys ...string) {
	if s == nil || len(keys) == 0 {
		return
	}
	s.memRateDel(keys...)
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, keys...).Err()
	}
}

// CheckOIDCRateLimit 对 /auth/oidc/start 与 /auth/oidc/callback 实施按客户端 IP 20 次/分钟防刷限流（Redis 故障时自动回退进程内定长桶）。
func (s *Service) CheckOIDCRateLimit(ctx context.Context, ip string) error {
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
	if s.rateIncr(ctx, "rl:oidc:ip:"+ip, oidcIPRateLimitWindow) > oidcIPRateLimitMax {
		return ErrRateLimited
	}
	return nil
}

func (s *Service) checkCredentialRateLimit(ctx context.Context, action string, userID uuid.UUID, ip string) error {
	if s == nil || userID == uuid.Nil {
		return nil
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		ip = ClientIPFromContext(ctx)
	}
	key := "rl:cred:" + action + ":" + userID.String() + ":" + ip
	if s.rateIncr(ctx, key, credRateLimitWindow) > credRateLimitMax {
		return ErrRateLimited
	}
	return nil
}

func (s *Service) recordRecoveryCodeUsedAudit(ctx context.Context, userID uuid.UUID, email, clientIP, source string) {
	if s == nil || userID == uuid.Nil {
		return
	}
	email = strings.TrimSpace(email)
	if email == "" {
		if sess := SessionFromContext(ctx); sess != nil && sess.UserID == userID {
			email = sess.Email
		}
	}
	if email == "" && s.db != nil {
		_ = s.db.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, userID).Scan(&email)
	}
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		clientIP = ClientIPFromContext(ctx)
	}
	uid := userID
	meta := map[string]any{}
	if source != "" {
		meta["source"] = source
	}
	s.RecordAudit(ctx, AuditEvent{
		ActorUserID: &uid,
		ActorEmail:  email,
		Action:      "auth.totp.recovery_used",
		TargetType:  "user",
		TargetID:    userID.String(),
		IPAddress:   clientIP,
		UserAgent:   UserAgentFromContext(ctx),
		Status:      "success",
		Metadata:    meta,
	})
}

func (s *Service) checkLoginRateLimit(ctx context.Context, ip, email string) error {
	if s == nil {
		return nil
	}
	if ip != "" {
		if s.rateGetCount(ctx, loginIPRateKey(ip)) >= loginIPRateLimitMax {
			return ErrRateLimited
		}
	}
	if email != "" {
		if s.rateGetCount(ctx, loginEmailRateKey(email)) >= loginEmailRateLimitMax {
			return ErrRateLimited
		}
	}
	return nil
}

func (s *Service) checkAndBump2FAChallenge(ctx context.Context, ip, email string) error {
	if s == nil {
		return nil
	}
	key := login2FAChallengeRateKey(ip, email)
	if s.rateIncr(ctx, key, login2FAChallengeWindow) > login2FAChallengeLimitMax {
		return ErrRateLimited
	}
	return nil
}

func (s *Service) clear2FAChallenge(ctx context.Context, ip, email string) {
	if s == nil {
		return
	}
	s.rateDel(ctx, login2FAChallengeRateKey(ip, email))
}

func (s *Service) bumpLoginFail(ctx context.Context, ip, email string) {
	if s == nil {
		return
	}
	if ip != "" {
		s.bumpRateKey(ctx, loginIPRateKey(ip), loginIPRateLimitWindow)
	}
	if email != "" {
		cnt := s.bumpRateKeyWithCount(ctx, loginEmailRateKey(email), loginEmailRateLimitWindow)
		if cnt == loginEmailRateLimitMax {
			s.RecordAudit(ctx, AuditEvent{
				ActorEmail: email,
				Action:     "security.account.locked",
				TargetType: "user_email",
				TargetID:   email,
				IPAddress:  ip,
				UserAgent:  UserAgentFromContext(ctx),
				Status:     "failure",
				Metadata: map[string]any{
					"window_seconds": int(loginEmailRateLimitWindow.Seconds()),
					"failed_count":   cnt,
				},
			})
		}
	}
}

func (s *Service) bumpRateKey(ctx context.Context, key string, window time.Duration) {
	_ = s.bumpRateKeyWithCount(ctx, key, window)
}

func (s *Service) bumpRateKeyWithCount(ctx context.Context, key string, window time.Duration) int {
	return s.rateIncr(ctx, key, window)
}

func (s *Service) clearLoginEmailFail(ctx context.Context, email string) {
	if s == nil || email == "" {
		return
	}
	s.rateDel(ctx, loginEmailRateKey(email))
}

func loginIPRateKey(ip string) string {
	return "rl:login:ip:" + ip
}

func loginEmailRateKey(email string) string {
	return "rl:login:email:" + crypto.SHA256Hex(strings.ToLower(strings.TrimSpace(email)))
}

func login2FAChallengeRateKey(ip, email string) string {
	return "rl:login:2fa:" + strings.TrimSpace(ip) + ":" + crypto.SHA256Hex(strings.ToLower(strings.TrimSpace(email)))
}

func sessionKey(sid string) string {
	return "sess:" + sid
}

func userSessionsKey(userID uuid.UUID) string {
	return "user_sessions:" + userID.String()
}

func userStateKey(userID uuid.UUID) string {
	return "user_state:" + userID.String()
}

func extractRequestIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	raw := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(raw); err == nil && h != "" {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(raw, "[]")
}

type ctxKey struct{}

func WithSession(ctx context.Context, sess *SessionData) context.Context {
	return context.WithValue(ctx, ctxKey{}, sess)
}

func SessionFromContext(ctx context.Context) *SessionData {
	if ctx == nil {
		return nil
	}
	sess, _ := ctx.Value(ctxKey{}).(*SessionData)
	return sess
}

func writeAuthJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":  code,
		"error": msg,
	})
}

func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := extractRequestIP(r)
		if ip != "" {
			if err := s.CheckIPBlocked(r.Context(), ip); err != nil {
				writeAuthJSONError(w, http.StatusForbidden, "IP_BLOCKED", "forbidden")
				return
			}
		}
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil || cookie.Value == "" {
			writeAuthJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "unauthorized")
			return
		}
		reqCtx := WithClientMeta(r.Context(), ip, r.UserAgent())
		sess, err := s.AuthenticateSession(reqCtx, cookie.Value, ip, r.UserAgent())
		if err != nil {
			if s.logger != nil {
				s.logger.Error("session lookup failed", "err", err)
			}
			writeAuthJSONError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
			return
		}
		if sess == nil {
			writeAuthJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "unauthorized")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithSession(reqCtx, sess)))
	})
}

func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := SessionFromContext(r.Context())
		if sess == nil || sess.Role != "admin" {
			writeAuthJSONError(w, http.StatusForbidden, "FORBIDDEN", "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}
