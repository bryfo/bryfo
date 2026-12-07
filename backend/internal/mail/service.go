package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bryfo/internal/billing"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/netguard"
	"bryfo/internal/ops"
	"bryfo/internal/settings"
	"bryfo/internal/sse"
	"bryfo/internal/storage"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

const (
	initialSyncMaxPerFolder     = 80
	syncLockTTL                 = 120 * time.Second
	defaultMaxRecipientsPerMail = 50
)

var (
	ErrNotFound             = errors.New("resource not found")
	ErrUserDisabled         = errors.New("user account is disabled")
	ErrSyncInProgress       = errors.New("account sync is already in progress")
	ErrTooManyRecipients    = errors.New("recipient count exceeds limit")
	ErrAttachmentTooLarge   = errors.New("total attachment size exceeds 25MB limit")
	ErrStorageQuotaExceeded = billing.ErrStorageQuotaExceeded
	ErrDraftAlreadySending  = errors.New("draft is already being sent")
	ErrEmergencyReadOnly    = errors.New("emergency read-only mode is enabled")
	ErrOutboundSMTPPaused   = errors.New("outbound email sending is temporarily paused")
)

var syncLockUnlockLua = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

func decodeStringSliceJSON(raw []byte) []string {
	out := make([]string, 0)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		return []string{}
	}
	return out
}

type AccountSecret struct {
	Password     string    `json:"password,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
}

type Account struct {
	ID              uuid.UUID  `json:"id"`
	UserID          uuid.UUID  `json:"user_id"`
	Email           string     `json:"email"`
	DisplayName     string     `json:"display_name"`
	ProviderPreset  string     `json:"provider_preset"`
	AuthType        string     `json:"auth_type"`
	IMAPHost        string     `json:"imap_host"`
	IMAPPort        int        `json:"imap_port"`
	IMAPSecurity    string     `json:"imap_security"`
	SMTPHost        string     `json:"smtp_host"`
	SMTPPort        int        `json:"smtp_port"`
	SMTPSecurity    string     `json:"smtp_security"`
	Username        string     `json:"username"`
	ServerSavesSent bool       `json:"server_saves_sent"`
	ColorHex        string     `json:"color_hex"`
	SyncStatus      string     `json:"sync_status"`
	LastError       *string    `json:"last_error,omitempty"`
	LastSyncAt      *time.Time `json:"last_sync_at,omitempty"`
	SignatureHTML   string     `json:"signature_html"`
	SignatureText   string     `json:"signature_text"`
	SendAsAliases   []string   `json:"send_as_aliases"`
	UndoSendSeconds int        `json:"undo_send_seconds"`
	IsManaged       bool       `json:"is_managed"`
	ManagedMailbox  any        `json:"managed_mailbox"`
	CreatedAt       time.Time  `json:"created_at"`
}

type CreateAccountInput struct {
	Email           string `json:"email"`
	DisplayName     string `json:"display_name"`
	ProviderPreset  string `json:"provider_preset"`
	IMAPHost        string `json:"imap_host"`
	IMAPPort        int    `json:"imap_port"`
	IMAPSecurity    string `json:"imap_security"`
	SMTPHost        string `json:"smtp_host"`
	SMTPPort        int    `json:"smtp_port"`
	SMTPSecurity    string `json:"smtp_security"`
	Username        string `json:"username"`
	Password        string `json:"password"`
	ServerSavesSent *bool  `json:"server_saves_sent,omitempty"`
	ColorHex        string `json:"color_hex"`
}

type Folder struct {
	ID          uuid.UUID  `json:"id"`
	AccountID   uuid.UUID  `json:"account_id"`
	RemotePath  string     `json:"remote_path"`
	DisplayName string     `json:"display_name"`
	Role        string     `json:"role"`
	IsAllMail   bool       `json:"is_all_mail,omitempty"`
	UnreadCount int        `json:"unread_count"`
	TotalCount  int        `json:"total_count"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
}

type ThreadSummary struct {
	ID                uuid.UUID  `json:"id"`
	AccountID         uuid.UUID  `json:"account_id"`
	AccountEmail      string     `json:"account_email"`
	AccountName       string     `json:"account_name"`
	AccountColor      string     `json:"account_color"`
	Subject           string     `json:"subject"`
	Snippet           string     `json:"snippet"`
	OTPCode           string     `json:"otp_code,omitempty"`
	Participants      []Address  `json:"participants"`
	PrimarySender     string     `json:"primary_sender"`
	MessageCount      int        `json:"message_count"`
	UnreadCount       int        `json:"unread_count"`
	IsStarred         bool       `json:"is_starred"`
	HasAttachments    bool       `json:"has_attachments"`
	PrimaryRole       string     `json:"primary_role"`
	AICategory        string     `json:"ai_category,omitempty"`
	SnoozedUntil      *time.Time `json:"snoozed_until,omitempty"`
	FollowupAt        *time.Time `json:"followup_at,omitempty"`
	FollowupTriggered bool       `json:"followup_triggered"`
	ScreenerStatus    string     `json:"screener_status"`
	Labels            []Label    `json:"labels"`
	LastMessageAt     time.Time  `json:"last_message_at"`
}

type AttachmentMeta struct {
	ID             uuid.UUID `json:"id"`
	MessageID      uuid.UUID `json:"message_id"`
	Filename       string    `json:"filename"`
	ContentType    string    `json:"content_type"`
	SizeBytes      int64     `json:"size_bytes"`
	ContentID      string    `json:"content_id,omitempty"`
	IsInline       bool      `json:"is_inline"`
	StoredRemotely bool      `json:"stored_remotely,omitempty"`
}

type MessageDetail struct {
	ID                  uuid.UUID        `json:"id"`
	AccountID           uuid.UUID        `json:"account_id"`
	ThreadID            uuid.UUID        `json:"thread_id"`
	FolderID            uuid.UUID        `json:"folder_id"`
	RFCMessageID        string           `json:"rfc_message_id"`
	InReplyTo           string           `json:"in_reply_to"`
	References          []string         `json:"references"`
	FromName            string           `json:"from_name"`
	FromEmail           string           `json:"from_email"`
	FromAlias           string           `json:"from_alias,omitempty"`
	To                  []Address        `json:"to"`
	Cc                  []Address        `json:"cc"`
	ReplyTo             []Address        `json:"reply_to"`
	Subject             string           `json:"subject"`
	BodyText            string           `json:"body_text"`
	BodyHTML            string           `json:"body_html"`
	IsRead              bool             `json:"is_read"`
	IsStarred           bool             `json:"is_starred"`
	IsDraft             bool             `json:"is_draft"`
	SendStatus          string           `json:"send_status,omitempty"`
	SendError           *string          `json:"send_error,omitempty"`
	SentAt              time.Time        `json:"sent_at"`
	ListUnsubscribeURL  string           `json:"list_unsubscribe_url,omitempty"`
	ListUnsubscribePost bool             `json:"list_unsubscribe_post,omitempty"`
	AuthResults         *AuthResults     `json:"auth_results,omitempty"`
	CalendarEvent       *CalendarEvent   `json:"calendar_event,omitempty"`
	Attachments         []AttachmentMeta `json:"attachments"`
}

type ThreadDetail struct {
	Thread   ThreadSummary   `json:"thread"`
	Messages []MessageDetail `json:"messages"`
	Drafts   []Draft         `json:"drafts,omitempty"`
}

type ThreadFilter struct {
	IncludeOTP bool
	Scope      string // "all" or account UUID
	Folder     string // inbox | sent | drafts | archive | trash | spam | starred | snoozed
	FolderID   *uuid.UUID
	Category   string // primary | updates | newsletters | promotions | social
	LabelID    string
	Query      string
	Limit      int
	Offset     int
}

type UnreadSummary struct {
	TotalInbox       int            `json:"total_inbox"`
	ByAccount        map[string]int `json:"by_account"`
	ByRole           map[string]int `json:"by_role"`
	TotalByRole      map[string]int `json:"total_by_role"`
	AwaitingCount    int            `json:"awaiting_count"`
	FollowupDueCount int            `json:"followup_due_count"`
	ScreenerCount    int            `json:"screener_count"`
}

type Label struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	ColorHex    string    `json:"color_hex"`
	IMAPKeyword string    `json:"imap_keyword,omitempty"`
}

type SendRequest struct {
	AccountID        uuid.UUID            `json:"account_id"`
	FromAlias        string               `json:"from_alias,omitempty"`
	To               []string             `json:"to"`
	Cc               []string             `json:"cc"`
	Bcc              []string             `json:"bcc"`
	Subject          string               `json:"subject"`
	BodyHTML         string               `json:"body_html"`
	BodyText         string               `json:"body_text"`
	InReplyTo        string               `json:"in_reply_to"`
	References       []string             `json:"references"`
	AttachmentIDs    []uuid.UUID          `json:"attachment_ids"`
	ScheduledAt      *time.Time           `json:"scheduled_at,omitempty"`
	FollowupAt       *time.Time           `json:"followup_at,omitempty"`
	DraftID          *uuid.UUID           `json:"draft_id,omitempty"`
	UndoSeconds      *int                 `json:"undo_seconds,omitempty"`
	ExtraAttachments []OutgoingAttachment `json:"-"`
}

type SyncNotifier interface {
	EnqueueSync(ctx context.Context, userID, accountID uuid.UUID) error
}

type Service struct {
	db            *pgxpool.Pool
	rdb           *redis.Client
	keyring       *crypto.KeyRing
	blobs         storage.Store
	hub           *sse.Hub
	logger        *slog.Logger
	oauthCfg      *config.Config
	settingsStore *settings.Store

	notifier     SyncNotifier
	scheduler    ScheduleEnqueuer
	undoEnqueuer UndoEnqueuer
	onAdded      func(acc Account)
	onRemove     func(accountID uuid.UUID)
	onIngested   func(ctx context.Context, evt IngestEvent)

	oauthMu             sync.Mutex
	oauthLocks          map[uuid.UUID]*sync.Mutex
	oauthReloadSecretFn func(ctx context.Context, userID, accountID uuid.UUID) (*AccountSecret, error)
	oauthRefreshTokenFn func(ctx context.Context, acc *Account, sec *AccountSecret) (*oauth2.Token, error)
	oauthSaveSecretFn   func(ctx context.Context, userID, accountID uuid.UUID, sec AccountSecret) error

	proxyHTTPClient *http.Client
	aliasHTTPClient *http.Client

	onDemandThresholdBytes  int64
	quotaChecker            func(ctx context.Context, userID uuid.UUID, addBytes int64) error
	accountQuotaChecker     func(ctx context.Context, userID uuid.UUID) error
	accountQuotaPolicy      func(ctx context.Context, userID uuid.UUID) (inGrace bool, maxAccounts int, err error)
	onFirstAccountConnected func(ctx context.Context, userID uuid.UUID)
	writebackEnqueuer       IMAPWritebackEnqueuer
	recipientLimitFn        func(ctx context.Context, userID uuid.UUID) int
	outboundSendGuard       func(ctx context.Context, userID uuid.UUID, recipientCount int) error
	onEmailSent             func(ctx context.Context, userID uuid.UUID)
	emergencyReadOnlyFn     func(ctx context.Context) bool
	defaultMaxRecipients    int
	maxCustomFolders        int
	allowPrivateServers     bool
	opsSvc                  *ops.Service
	managedDialResolver     func(ctx context.Context, acc *Account) (*ManagedDialOverride, error)
	managedSendGuard        func(ctx context.Context, acc *Account) error
	managedResumeCheck      func(ctx context.Context, acc *Account) error
	managedEnricher         func(ctx context.Context, userID uuid.UUID, accounts []Account)

	rawFetchGroup inFlightBytesGroup
	attFetchGroup inFlightBytesGroup
}

func NewService(
	db *pgxpool.Pool,
	rdb *redis.Client,
	keyring *crypto.KeyRing,
	blobs storage.Store,
	hub *sse.Hub,
	logger *slog.Logger,
) *Service {
	return &Service{
		db:      db,
		rdb:     rdb,
		keyring: keyring,
		blobs:   blobs,
		hub:     hub,
		logger:  logger,
	}
}

func (s *Service) SetSettingsStore(st *settings.Store) {
	if s == nil {
		return
	}
	s.settingsStore = st
}

func (s *Service) SetSyncHooks(notifier SyncNotifier, onAdded func(Account), onRemove func(uuid.UUID)) {
	s.notifier = notifier
	s.onAdded = onAdded
	s.onRemove = onRemove
}

// SetAllowPrivateServers configures whether IMAP/SMTP connections may target private/loopback IP ranges.
func (s *Service) SetAllowPrivateServers(allow bool) {
	s.allowPrivateServers = allow
}

// SetAccountQuotaChecker injects a per-user account count quota check invoked on new account creation (including OAuth).
func (s *Service) SetAccountQuotaChecker(fn func(ctx context.Context, userID uuid.UUID) error) {
	s.accountQuotaChecker = fn
}

// SetAccountQuotaPolicy injects a deadlock-free quota limit reader called before opening DB transactions.
func (s *Service) SetAccountQuotaPolicy(fn func(ctx context.Context, userID uuid.UUID) (inGrace bool, maxAccounts int, err error)) {
	s.accountQuotaPolicy = fn
}

// SetOnFirstAccountConnected registers an optional callback invoked when a user connects a mail account (e.g. claim welcome credits).
func (s *Service) SetOnFirstAccountConnected(fn func(ctx context.Context, userID uuid.UUID)) {
	s.onFirstAccountConnected = fn
}

// SetIMAPWritebackEnqueuer injects a persistent Asynq client for IMAP writeback and Sent-folder APPEND tasks.
func (s *Service) SetIMAPWritebackEnqueuer(enq IMAPWritebackEnqueuer) {
	s.writebackEnqueuer = enq
}

// SetRecipientLimitChecker injects a dynamic per-user recipient limit lookup (overriding default 50).
func (s *Service) SetRecipientLimitChecker(fn func(ctx context.Context, userID uuid.UUID) int) {
	s.recipientLimitFn = fn
}

// SetOutboundSendGuard injects a unified domain-level outbound send guard (e.g. outbound_smtp_paused + CheckSendAllowed)
// enforced across instant send, undo send, scheduled send, calendar RSVP, and MCP email sending.
func (s *Service) SetOutboundSendGuard(fn func(ctx context.Context, userID uuid.UUID, recipientCount int) error) {
	s.outboundSendGuard = fn
}

// SetOnEmailSent registers a post-SMTP callback (e.g. billing.RecordEmailSent) invoked after each email is sent.
func (s *Service) SetOnEmailSent(fn func(ctx context.Context, userID uuid.UUID)) {
	s.onEmailSent = fn
}

// SetEmergencyReadOnlyChecker injects a site-wide emergency read-only circuit-breaker check.
func (s *Service) SetEmergencyReadOnlyChecker(fn func(ctx context.Context) bool) {
	s.emergencyReadOnlyFn = fn
}

// IsEmergencyReadOnly reports whether the site-wide emergency read-only circuit breaker is active.
func (s *Service) IsEmergencyReadOnly(ctx context.Context) bool {
	return s != nil && s.emergencyReadOnlyFn != nil && s.emergencyReadOnlyFn(ctx)
}

func (s *Service) checkEmergencyReadOnly(ctx context.Context) error {
	if s.IsEmergencyReadOnly(ctx) {
		return ErrEmergencyReadOnly
	}
	return nil
}

// SetDefaultMaxRecipients sets the fallback per-email recipient limit when no plan override applies.
func (s *Service) SetDefaultMaxRecipients(limit int) {
	if limit > 0 {
		s.defaultMaxRecipients = limit
	}
}

// SetMaxCustomFoldersPerSync overrides the maximum number of custom folders synced per account (default 100).
func (s *Service) SetMaxCustomFoldersPerSync(limit int) {
	if limit > 0 {
		s.maxCustomFolders = limit
	}
}

func (s *Service) effectiveMaxCustomFolders() int {
	if s.maxCustomFolders > 0 {
		return s.maxCustomFolders
	}
	return defaultMaxCustomFolders
}

func (s *Service) publishIDLEControl(ctx context.Context, action string, userID, accountID uuid.UUID) {
	if s.rdb == nil || accountID == uuid.Nil {
		return
	}
	_ = PublishIDLEControl(ctx, s.rdb, action, userID, accountID)
}

func (s *Service) DialIMAP(host string, port int, security, authType, username, secret string, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	return s.dialIMAPInternal(host, port, security, authType, username, secret, s.allowPrivateServers, "", handler)
}

func (s *Service) AddAccount(ctx context.Context, userID uuid.UUID, in CreateAccountInput) (*Account, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" || !strings.Contains(email, "@") {
		return nil, fmt.Errorf("mail.AddAccount: valid email is required")
	}
	in.Password = strings.TrimSpace(in.Password)
	if in.Password == "" {
		return nil, fmt.Errorf("mail.AddAccount: password or app password is required")
	}

	presetID := strings.TrimSpace(in.ProviderPreset)
	if presetID == "" {
		presetID = "custom"
	}
	if presetID == "gmail" {
		in.Password = strings.ReplaceAll(in.Password, " ", "")
	}
	if preset, ok := FindPreset(presetID); ok {
		if in.IMAPHost == "" {
			in.IMAPHost = preset.IMAPHost
		}
		if in.IMAPPort == 0 {
			in.IMAPPort = preset.IMAPPort
		}
		if in.IMAPSecurity == "" {
			in.IMAPSecurity = preset.IMAPSecurity
		}
		if in.SMTPHost == "" {
			in.SMTPHost = preset.SMTPHost
		}
		if in.SMTPPort == 0 {
			in.SMTPPort = preset.SMTPPort
		}
		if in.SMTPSecurity == "" {
			in.SMTPSecurity = preset.SMTPSecurity
		}
		if in.ServerSavesSent == nil {
			v := preset.ServerSavesSent
			in.ServerSavesSent = &v
		}
		if in.ColorHex == "" {
			in.ColorHex = preset.DefaultColor
		}
	}

	if in.IMAPHost == "" || in.SMTPHost == "" {
		return nil, fmt.Errorf("mail.AddAccount: imap_host and smtp_host are required")
	}
	if in.IMAPPort == 0 {
		in.IMAPPort = 993
	}
	if in.SMTPPort == 0 {
		in.SMTPPort = 465
	}
	if in.IMAPSecurity == "" {
		in.IMAPSecurity = "tls"
	}
	if in.SMTPSecurity == "" {
		in.SMTPSecurity = "tls"
	}
	if in.Username == "" {
		in.Username = email
	}
	if in.DisplayName == "" {
		in.DisplayName = email
	}
	if in.ColorHex == "" {
		in.ColorHex = "#6366f1"
	}
	serverSavesSent := false
	if in.ServerSavesSent != nil {
		serverSavesSent = *in.ServerSavesSent
	}

	if err := netguard.ValidateHostPort(ctx, in.IMAPHost, in.IMAPPort, s.allowPrivateServers); err != nil {
		return nil, fmt.Errorf("mail.AddAccount: invalid imap server: %w", err)
	}
	if err := netguard.ValidateHostPort(ctx, in.SMTPHost, in.SMTPPort, s.allowPrivateServers); err != nil {
		return nil, fmt.Errorf("mail.AddAccount: invalid smtp server: %w", err)
	}
	if s.accountQuotaChecker != nil {
		if err := s.accountQuotaChecker(ctx, userID); err != nil {
			return nil, err
		}
	}

	// 入库前实测 IMAP 连接，防止存错凭据
	testClient, err := s.DialIMAP(in.IMAPHost, in.IMAPPort, in.IMAPSecurity, "password", in.Username, in.Password, nil)
	if err != nil {
		return nil, fmt.Errorf("mail.AddAccount: connection test failed: %w", err)
	}
	_ = testClient.Close()

	secretBytes, err := json.Marshal(AccountSecret{Password: in.Password})
	if err != nil {
		return nil, fmt.Errorf("mail.AddAccount: marshal secret: %w", err)
	}
	keyVer, secretEnc, err := s.keyring.Encrypt(secretBytes)
	if err != nil {
		return nil, fmt.Errorf("mail.AddAccount: encrypt secret: %w", err)
	}

	// Pre-fetch billing quota policy outside tx so we never hold a tx while querying the same pool.
	var inGrace bool
	var maxAccounts int
	if s.accountQuotaPolicy != nil {
		var pErr error
		inGrace, maxAccounts, pErr = s.accountQuotaPolicy(ctx, userID)
		if pErr != nil {
			return nil, pErr
		}
		if inGrace {
			return nil, billing.ErrGracePeriodReadOnly
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("mail.AddAccount: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Shared per-user serialization lock coordinating manual add, OAuth add, admin assign, and self-claim.
	var lockUID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&lockUID); err != nil {
		return nil, fmt.Errorf("mail.AddAccount: lock user: %w", err)
	}
	if err := checkManagedAddressConflictTx(ctx, tx, userID, email); err != nil {
		return nil, err
	}
	if maxAccounts > 0 {
		var usedSlots int
		if err := tx.QueryRow(ctx, `
			SELECT (SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1)
			     + (SELECT COUNT(*) FROM managed_mailboxes WHERE user_id = $1 AND mail_account_id IS NULL AND status IN ('provisioning', 'failed'))
		`, userID).Scan(&usedSlots); err != nil {
			return nil, fmt.Errorf("mail.AddAccount: count quota: %w", err)
		}
		if usedSlots >= maxAccounts {
			return nil, billing.ErrAccountQuotaExceeded
		}
	} else if s.accountQuotaPolicy == nil && s.accountQuotaChecker != nil {
		if err := s.accountQuotaChecker(ctx, userID); err != nil {
			return nil, err
		}
	}

	var acc Account
	var aliasesRaw []byte
	err = tx.QueryRow(ctx, `
		INSERT INTO mail_accounts (
			user_id, email, display_name, provider_preset, auth_type,
			imap_host, imap_port, imap_security,
			smtp_host, smtp_port, smtp_security,
			username, secret_key_version, secret_enc,
			server_saves_sent, color_hex, sync_status, is_managed
		)
		VALUES ($1,$2,$3,$4,'password',$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'idle',FALSE)
		RETURNING id, user_id, email, display_name, provider_preset, auth_type,
		          imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
		          username, server_saves_sent, color_hex, sync_status, last_error, last_sync_at, created_at,
		          signature_html, signature_text, send_as_aliases, undo_send_seconds, is_managed
	`, userID, email, in.DisplayName, presetID,
		in.IMAPHost, in.IMAPPort, in.IMAPSecurity,
		in.SMTPHost, in.SMTPPort, in.SMTPSecurity,
		in.Username, keyVer, secretEnc,
		serverSavesSent, in.ColorHex,
	).Scan(
		&acc.ID, &acc.UserID, &acc.Email, &acc.DisplayName, &acc.ProviderPreset, &acc.AuthType,
		&acc.IMAPHost, &acc.IMAPPort, &acc.IMAPSecurity, &acc.SMTPHost, &acc.SMTPPort, &acc.SMTPSecurity,
		&acc.Username, &acc.ServerSavesSent, &acc.ColorHex, &acc.SyncStatus, &acc.LastError, &acc.LastSyncAt, &acc.CreatedAt,
		&acc.SignatureHTML, &acc.SignatureText, &aliasesRaw, &acc.UndoSendSeconds, &acc.IsManaged,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.AddAccount: insert account %q: %w", email, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("mail.AddAccount: commit: %w", err)
	}
	acc.SendAsAliases = decodeStringSliceJSON(aliasesRaw)

	s.notifyFirstAccountConnectedIfNeeded(ctx, userID)
	s.publishIDLEControl(ctx, "watch", userID, acc.ID)
	if s.onAdded != nil {
		s.onAdded(acc)
	}
	if s.notifier != nil {
		_ = s.notifier.EnqueueSync(ctx, userID, acc.ID)
	}
	return &acc, nil
}

func (s *Service) notifyFirstAccountConnectedIfNeeded(ctx context.Context, userID uuid.UUID) {
	if s.onFirstAccountConnected == nil || s.db == nil {
		return
	}
	var cnt int
	if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, userID).Scan(&cnt); err == nil && cnt == 1 {
		s.onFirstAccountConnected(ctx, userID)
	}
}

func (s *Service) ListAccounts(ctx context.Context, userID uuid.UUID) ([]Account, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, user_id, email, display_name, provider_preset, auth_type,
		       imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
		       username, server_saves_sent, color_hex, sync_status, last_error, last_sync_at, created_at,
		       signature_html, signature_text, send_as_aliases, undo_send_seconds, is_managed
		FROM mail_accounts
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListAccounts: %w", err)
	}
	defer rows.Close()

	out := make([]Account, 0)
	for rows.Next() {
		var a Account
		var aliasesRaw []byte
		if err := rows.Scan(
			&a.ID, &a.UserID, &a.Email, &a.DisplayName, &a.ProviderPreset, &a.AuthType,
			&a.IMAPHost, &a.IMAPPort, &a.IMAPSecurity, &a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity,
			&a.Username, &a.ServerSavesSent, &a.ColorHex, &a.SyncStatus, &a.LastError, &a.LastSyncAt, &a.CreatedAt,
			&a.SignatureHTML, &a.SignatureText, &aliasesRaw, &a.UndoSendSeconds, &a.IsManaged,
		); err != nil {
			return nil, fmt.Errorf("mail.ListAccounts: scan: %w", err)
		}
		a.SendAsAliases = decodeStringSliceJSON(aliasesRaw)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.managedEnricher != nil && len(out) > 0 {
		s.managedEnricher(ctx, userID, out)
	}
	return out, nil
}

// AdminListUserMailAccounts returns all connected mail accounts (including paused/error/auth_required or disabled-user accounts)
// for admin troubleshooting without exposing encrypted credentials.
func (s *Service) AdminListUserMailAccounts(ctx context.Context, targetUserID uuid.UUID) ([]Account, error) {
	if s == nil || s.db == nil {
		return []Account{}, nil
	}
	return s.ListAccounts(ctx, targetUserID)
}

// GetThreadPushMeta returns lightweight (accountID, hasUnread, exists) metadata for deferred primary-only Web Push dispatch.
func (s *Service) GetThreadPushMeta(ctx context.Context, userID, threadID uuid.UUID) (string, bool, bool) {
	if s == nil || s.db == nil || userID == uuid.Nil || threadID == uuid.Nil {
		return "", true, false
	}
	var accID string
	var hasUnread bool
	err := s.db.QueryRow(ctx, `
		SELECT account_id::text, (unread_count > 0)
		FROM threads
		WHERE id = $1 AND user_id = $2
	`, threadID, userID).Scan(&accID, &hasUnread)
	if err != nil {
		return "", false, false
	}
	return accID, hasUnread, true
}

func (s *Service) ensureUserActive(ctx context.Context, userID uuid.UUID) error {
	if s == nil || s.db == nil || userID == uuid.Nil {
		return nil
	}
	var isActive bool
	err := s.db.QueryRow(ctx, `SELECT is_active FROM users WHERE id = $1`, userID).Scan(&isActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.ensureUserActive: %w", err)
	}
	if !isActive {
		return ErrUserDisabled
	}
	return nil
}

// ContainmentFreezeUserMail immediately stops all active IMAP IDLE watches for userID,
// removes the Redis user activity key, and reverts all pending scheduled/queued outgoing
// emails back to drafts so a disabled or compromised account cannot emit any delayed mail.
func (s *Service) ContainmentFreezeUserMail(ctx context.Context, userID uuid.UUID) error {
	if s == nil || userID == uuid.Nil {
		return nil
	}
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, "user:active:"+userID.String()).Err()
	}
	if s.db == nil {
		return nil
	}

	accRows, err := s.db.Query(ctx, `SELECT id FROM mail_accounts WHERE user_id = $1`, userID)
	if err != nil {
		return fmt.Errorf("mail.ContainmentFreezeUserMail: list accounts: %w", err)
	}
	accIDs := make([]uuid.UUID, 0, 4)
	for accRows.Next() {
		var aid uuid.UUID
		if accRows.Scan(&aid) == nil && aid != uuid.Nil {
			accIDs = append(accIDs, aid)
		}
	}
	if rErr := accRows.Err(); rErr != nil {
		accRows.Close()
		return fmt.Errorf("mail.ContainmentFreezeUserMail: scan accounts: %w", rErr)
	}
	accRows.Close()

	for _, accID := range accIDs {
		_ = PublishIDLEControl(ctx, s.rdb, "stop", userID, accID)
		if s.onRemove != nil {
			s.onRemove(accID)
		}
	}

	type revertedTask struct {
		msgID      uuid.UUID
		undoToken  string
		schedToken string
	}
	mRows, err := s.db.Query(ctx, `
		WITH target AS (
			SELECT id, COALESCE(undo_token, '') AS prev_undo_token, COALESCE(schedule_token, '') AS prev_schedule_token
			FROM messages
			WHERE user_id = $1 AND send_status IN ('scheduled', 'queued')
			FOR UPDATE
		)
		UPDATE messages m
		SET send_status = 'draft',
		    is_draft = TRUE,
		    scheduled_send_at = NULL,
		    undo_token = NULL,
		    schedule_token = NULL,
		    send_error = 'cancelled: account disabled'
		FROM target t
		WHERE m.id = t.id AND m.user_id = $1
		RETURNING m.id, t.prev_undo_token, t.prev_schedule_token
	`, userID)
	if err != nil {
		return fmt.Errorf("mail.ContainmentFreezeUserMail: revert pending mail: %w", err)
	}
	reverted := make([]revertedTask, 0)
	for mRows.Next() {
		var rt revertedTask
		if mRows.Scan(&rt.msgID, &rt.undoToken, &rt.schedToken) == nil {
			reverted = append(reverted, rt)
		}
	}
	if rErr := mRows.Err(); rErr != nil {
		mRows.Close()
		return fmt.Errorf("mail.ContainmentFreezeUserMail: scan reverted mail: %w", rErr)
	}
	mRows.Close()

	for _, rt := range reverted {
		if rt.undoToken != "" {
			s.cancelUndoSendTaskByToken(ctx, rt.undoToken)
		}
		if rt.schedToken != "" || rt.msgID != uuid.Nil {
			s.cancelScheduledSendTask(ctx, rt.schedToken, rt.msgID)
		}
	}
	return nil
}

func (s *Service) ListAllActiveAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.Query(ctx, `
		SELECT ma.id, ma.user_id, ma.email, ma.display_name, ma.provider_preset, ma.auth_type,
		       ma.imap_host, ma.imap_port, ma.imap_security, ma.smtp_host, ma.smtp_port, ma.smtp_security,
		       ma.username, ma.server_saves_sent, ma.color_hex, ma.sync_status, ma.last_error, ma.last_sync_at, ma.created_at,
		       ma.signature_html, ma.signature_text, ma.send_as_aliases, ma.undo_send_seconds, ma.is_managed
		FROM mail_accounts ma
		JOIN users u ON u.id = ma.user_id
		WHERE ma.sync_status NOT IN ('paused', 'auth_required')
		  AND u.is_active = TRUE
	`)
	if err != nil {
		return nil, fmt.Errorf("mail.ListAllActiveAccounts: %w", err)
	}
	defer rows.Close()

	out := make([]Account, 0)
	for rows.Next() {
		var a Account
		var aliasesRaw []byte
		if err := rows.Scan(
			&a.ID, &a.UserID, &a.Email, &a.DisplayName, &a.ProviderPreset, &a.AuthType,
			&a.IMAPHost, &a.IMAPPort, &a.IMAPSecurity, &a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity,
			&a.Username, &a.ServerSavesSent, &a.ColorHex, &a.SyncStatus, &a.LastError, &a.LastSyncAt, &a.CreatedAt,
			&a.SignatureHTML, &a.SignatureText, &aliasesRaw, &a.UndoSendSeconds, &a.IsManaged,
		); err != nil {
			return nil, fmt.Errorf("mail.ListAllActiveAccounts: scan: %w", err)
		}
		a.SendAsAliases = decodeStringSliceJSON(aliasesRaw)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) DeleteAccount(ctx context.Context, userID, accountID uuid.UUID) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.DeleteAccount(%s): begin tx: %w", accountID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var isManaged bool
	err = tx.QueryRow(ctx, `SELECT is_managed FROM mail_accounts WHERE id = $1 AND user_id = $2 FOR UPDATE`, accountID, userID).Scan(&isManaged)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.DeleteAccount(%s): lookup: %w", accountID, err)
	}
	if isManaged {
		return ErrManagedMailboxReleaseRequired
	}

	// Snapshot disk blob keys and local storage bytes before CASCADE deletes messages & attachments rows.
	blobKeys, freedBytes := s.snapshotAccountBlobsAndBytesTx(ctx, tx, userID, accountID)

	tag, err := tx.Exec(ctx, `DELETE FROM mail_accounts WHERE id = $1 AND user_id = $2`, accountID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteAccount(%s): %w", accountID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if freedBytes > 0 {
		_, _ = tx.Exec(ctx, `
			UPDATE users
			SET storage_used_bytes = GREATEST(0, COALESCE(storage_used_bytes, 0) - $2)
			WHERE id = $1
		`, userID, freedBytes)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.DeleteAccount(%s): commit: %w", accountID, err)
	}

	s.deleteBlobKeys(blobKeys)
	s.publishIDLEControl(ctx, "stop", userID, accountID)
	if s.onRemove != nil {
		s.onRemove(accountID)
	}
	return nil
}

func (s *Service) GetAccountWithSecret(ctx context.Context, userID, accountID uuid.UUID) (*Account, *AccountSecret, error) {
	var acc Account
	var aliasesRaw []byte
	var keyVer int
	var secretEnc []byte
	err := s.db.QueryRow(ctx, `
		SELECT ma.id, ma.user_id, ma.email, ma.display_name, ma.provider_preset, ma.auth_type,
		       ma.imap_host, ma.imap_port, ma.imap_security, ma.smtp_host, ma.smtp_port, ma.smtp_security,
		       ma.username, ma.server_saves_sent, ma.color_hex, ma.sync_status, ma.last_error, ma.last_sync_at, ma.created_at,
		       ma.signature_html, ma.signature_text, ma.send_as_aliases, ma.undo_send_seconds, ma.is_managed,
		       ma.secret_key_version, ma.secret_enc
		FROM mail_accounts ma
		JOIN users u ON u.id = ma.user_id
		WHERE ma.id = $1 AND ma.user_id = $2 AND u.is_active = TRUE
	`, accountID, userID).Scan(
		&acc.ID, &acc.UserID, &acc.Email, &acc.DisplayName, &acc.ProviderPreset, &acc.AuthType,
		&acc.IMAPHost, &acc.IMAPPort, &acc.IMAPSecurity, &acc.SMTPHost, &acc.SMTPPort, &acc.SMTPSecurity,
		&acc.Username, &acc.ServerSavesSent, &acc.ColorHex, &acc.SyncStatus, &acc.LastError, &acc.LastSyncAt, &acc.CreatedAt,
		&acc.SignatureHTML, &acc.SignatureText, &aliasesRaw, &acc.UndoSendSeconds, &acc.IsManaged,
		&keyVer, &secretEnc,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("mail.GetAccountWithSecret(%s): %w", accountID, err)
	}
	acc.SendAsAliases = decodeStringSliceJSON(aliasesRaw)
	if s.keyring == nil {
		return nil, nil, fmt.Errorf("mail.GetAccountWithSecret(%s): keyring not configured", accountID)
	}
	plain, err := s.keyring.Decrypt(keyVer, secretEnc)
	if err != nil {
		return nil, nil, fmt.Errorf("mail.GetAccountWithSecret(%s): decrypt: %w", accountID, err)
	}
	var sec AccountSecret
	if err := json.Unmarshal(plain, &sec); err != nil {
		return nil, nil, fmt.Errorf("mail.GetAccountWithSecret(%s): unmarshal secret: %w", accountID, err)
	}
	return &acc, &sec, nil
}

func acquireAccountSyncLock(ctx context.Context, rdb *redis.Client, accountID uuid.UUID, waitTimeout time.Duration) (func(), bool, error) {
	if rdb == nil {
		return func() {}, true, nil
	}
	lockKey := "lock:sync:" + accountID.String()
	token := uuid.NewString()
	deadline := time.Now().Add(waitTimeout)
	for {
		ok, err := rdb.SetNX(ctx, lockKey, token, syncLockTTL).Result()
		if err != nil {
			return nil, false, err
		}
		if ok {
			return func() {
				_, _ = syncLockUnlockLua.Run(context.Background(), rdb, []string{lockKey}, token).Result()
			}, true, nil
		}
		if waitTimeout <= 0 || time.Now().After(deadline) {
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (s *Service) SyncAccount(ctx context.Context, userID, accountID uuid.UUID) (int, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return 0, err
	}
	unlock, locked, err := acquireAccountSyncLock(ctx, s.rdb, accountID, 0)
	if err != nil {
		return 0, fmt.Errorf("mail.SyncAccount(%s): acquire lock: %w", accountID, err)
	}
	if !locked {
		return 0, nil
	}
	defer unlock()

	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return 0, err
	}

	s.setSyncStatus(ctx, userID, accountID, "syncing", nil)

	token, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		errMsg := err.Error()
		s.setSyncStatus(ctx, userID, accountID, "auth_required", &errMsg)
		return 0, fmt.Errorf("mail.SyncAccount(%s): %w", acc.Email, err)
	}

	c, err := s.DialAccountIMAP(ctx, acc, token, nil)
	if err != nil {
		errMsg := err.Error()
		s.setSyncStatus(ctx, userID, accountID, "error", &errMsg)
		return 0, fmt.Errorf("mail.SyncAccount(%s): %w", acc.Email, err)
	}
	defer func() {
		_ = c.Close()
	}()

	mailboxes, err := c.List("", "*", nil).Collect()
	if err != nil {
		errMsg := err.Error()
		s.setSyncStatus(ctx, userID, accountID, "error", &errMsg)
		return 0, fmt.Errorf("mail.SyncAccount(%s): list folders: %w", acc.Email, err)
	}

	type syncTarget struct {
		folderID    uuid.UUID
		remotePath  string
		role        string
		isAllMail   bool
		uidValidity int64
		lastUID     int64
	}
	targets := make([]syncTarget, 0, len(mailboxes))

	customSynced := 0
	hasDedicatedInboxOrSent := false
	for _, mb := range mailboxes {
		if slices.Contains(mb.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(mb.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		role := DetectFolderRole(mb.Mailbox, mb.Attrs)
		isAllMail := IsAllMailFolder(mb.Mailbox, mb.Attrs)
		if !isAllMail && (role == "inbox" || role == "sent") {
			hasDedicatedInboxOrSent = true
		}
		delim := "/"
		if mb.Delim != 0 {
			delim = string(mb.Delim)
		}
		display := mb.Mailbox
		if idx := strings.LastIndex(display, delim); idx >= 0 && idx+1 < len(display) {
			display = display[idx+1:]
		}

		var fid uuid.UUID
		var uidVal, lastUID int64
		err := s.db.QueryRow(ctx, `
			INSERT INTO folders (user_id, account_id, remote_path, display_name, role, delimiter, is_all_mail)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (account_id, remote_path) DO UPDATE
				SET display_name = EXCLUDED.display_name,
				    role = EXCLUDED.role,
				    delimiter = EXCLUDED.delimiter,
				    is_all_mail = EXCLUDED.is_all_mail
			RETURNING id, uid_validity, last_uid
		`, userID, accountID, mb.Mailbox, display, role, delim, isAllMail).Scan(&fid, &uidVal, &lastUID)
		if err != nil {
			s.logger.Warn("upsert folder failed", "account", acc.Email, "folder", mb.Mailbox, "err", err)
			continue
		}

		if shouldSyncFolder(mb.Mailbox, role, mb.Attrs) {
			if role == "custom" {
				if customSynced >= s.effectiveMaxCustomFolders() {
					continue
				}
				customSynced++
			}
			targets = append(targets, syncTarget{
				folderID:    fid,
				remotePath:  mb.Mailbox,
				role:        role,
				isAllMail:   isAllMail,
				uidValidity: uidVal,
				lastUID:     lastUID,
			})
		}
	}

	// 按优先级排序：INBOX -> Sent -> Drafts -> Archive -> Custom -> Spam -> Trash
	slices.SortFunc(targets, func(a, b syncTarget) int {
		pa, pb := folderSyncPriority(a.role), folderSyncPriority(b.role)
		if pa != pb {
			if pa < pb {
				return -1
			}
			return 1
		}
		return strings.Compare(a.remotePath, b.remotePath)
	})

	totalNew := 0
	for _, t := range targets {
		select {
		case <-ctx.Done():
			return totalNew, ctx.Err()
		default:
		}
		// Skip routine full/incremental ingestion of virtual \All ("[Gmail]/All Mail") when the account
		// already exposes real INBOX / Sent folders, keeping the Folder row only for Archive MOVE & on-demand lookup.
		if t.isAllMail && hasDedicatedInboxOrSent {
			continue
		}
		n, err := s.syncSingleFolder(ctx, c, acc, t.folderID, t.remotePath, t.role, t.uidValidity, t.lastUID)
		if err != nil {
			s.logger.Warn("sync folder failed", "account", acc.Email, "folder", t.remotePath, "err", err)
			continue
		}
		totalNew += n
	}

	s.setSyncStatus(ctx, userID, accountID, "idle", nil)
	if totalNew > 0 && s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "mail.new", map[string]any{
			"account_id": accountID,
			"count":      totalNew,
		})
	}
	return totalNew, nil
}

func (s *Service) syncSingleFolder(
	ctx context.Context,
	c *imapclient.Client,
	acc *Account,
	folderID uuid.UUID,
	remotePath, role string,
	prevUIDValidity, prevLastUID int64,
) (int, error) {
	sel, err := c.Select(remotePath, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return 0, fmt.Errorf("select %q: %w", remotePath, err)
	}

	uidValidity := int64(sel.UIDValidity)
	if prevUIDValidity != 0 && prevUIDValidity != uidValidity {
		s.logger.Warn("imap UIDVALIDITY changed, clearing stale local UID mappings",
			"account", acc.Email, "folder", remotePath,
			"old_uid_validity", prevUIDValidity, "new_uid_validity", uidValidity)
		if _, err := s.db.Exec(ctx, `
			UPDATE messages SET imap_uid = NULL WHERE folder_id = $1 AND imap_uid IS NOT NULL
		`, folderID); err != nil {
			return 0, fmt.Errorf("clear stale imap_uid %q: %w", remotePath, err)
		}
		if _, err := s.db.Exec(ctx, `
			UPDATE folders SET uid_validity = $1, last_uid = 0 WHERE id = $2
		`, uidValidity, folderID); err != nil {
			return 0, fmt.Errorf("reset folder cursor %q: %w", remotePath, err)
		}
		prevLastUID = 0
	}

	if sel.NumMessages == 0 {
		if prevLastUID > 0 {
			// Remote folder became empty: reconcile known local UIDs so deletions sync back.
			_ = s.reconcileRecentFolderFlags(ctx, c, acc, folderID, remotePath)
		}
		_, _ = s.db.Exec(ctx, `
			UPDATE folders SET uid_validity = $1, total_count = 0, unread_count = 0, synced_at = now()
			WHERE id = $2
		`, uidValidity, folderID)
		return 0, nil
	}

	// 对最近一窗口（最新 100 个已知 UID）执行轻量 FLAGS 拉取对账，同步其他客户端的已读/星标/删除状态
	if prevLastUID > 0 {
		if err := s.reconcileRecentFolderFlags(ctx, c, acc, folderID, remotePath); err != nil {
			s.logger.Warn("reconcile recent flags failed", "account", acc.Email, "folder", remotePath, "err", err)
		}
	}

	var fetchSet imap.NumSet
	if prevLastUID == 0 {
		// 首次同步直接按序号范围 FETCH max(1, NumMessages-79):NumMessages，避免全量 UID SEARCH ALL 超时/内存膨胀
		startSeq := uint32(1)
		if sel.NumMessages > uint32(initialSyncMaxPerFolder) {
			startSeq = sel.NumMessages - uint32(initialSyncMaxPerFolder) + 1
		}
		var seqSet imap.SeqSet
		seqSet.AddRange(startSeq, sel.NumMessages)
		fetchSet = seqSet
	} else {
		var criteria imap.SearchCriteria
		var uidSet imap.UIDSet
		uidSet.AddRange(imap.UID(prevLastUID+1), 0)
		criteria.UID = []imap.UIDSet{uidSet}

		searchData, err := c.UIDSearch(&criteria, nil).Wait()
		if err != nil {
			return 0, fmt.Errorf("uid search %q: %w", remotePath, err)
		}

		uids := searchData.AllUIDs()
		filtered := make([]imap.UID, 0, len(uids))
		for _, u := range uids {
			if int64(u) > prevLastUID {
				filtered = append(filtered, u)
			}
		}
		if len(filtered) == 0 {
			_, _ = s.db.Exec(ctx, `
				UPDATE folders
				SET uid_validity = $1,
				    total_count = $2,
				    unread_count = (SELECT COUNT(*) FROM messages WHERE folder_id = $3 AND NOT is_read),
				    synced_at = now()
				WHERE id = $3
			`, uidValidity, sel.NumMessages, folderID)
			return 0, nil
		}
		var uidFetchSet imap.UIDSet
		uidFetchSet.AddNum(filtered...)
		fetchSet = uidFetchSet
	}

	bodySection := &imap.FetchItemBodySection{Peek: true}
	fetchOpts := &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		InternalDate: true,
		RFC822Size:   true,
		BodySection:  []*imap.FetchItemBodySection{bodySection},
	}

	// 流式逐封拉取、解析并落盘，避免 .Collect() 一次性把整批大附件读入内存导致 OOM
	fetchCmd := c.Fetch(fetchSet, fetchOpts)
	maxUID := prevLastUID
	ingested := 0
	hadError := false
	for {
		msg := fetchCmd.Next()
		if msg == nil {
			break
		}
		sm, readErr := readStreamedFetchMessage(msg, maxRawEmailBytes)
		if readErr != nil {
			hadError = true
			s.logger.Warn("stream fetch message failed", "account", acc.Email, "folder", remotePath, "err", readErr)
			continue
		}
		if len(sm.Raw) == 0 {
			continue
		}
		if sm.Oversized {
			s.logger.Warn("oversized email skipped raw body storage",
				"account", acc.Email, "folder", remotePath, "uid", sm.UID, "size_bytes", sm.RFC822Size)
		}
		isRead := slices.Contains(sm.Flags, imap.FlagSeen)
		isStarred := slices.Contains(sm.Flags, imap.FlagFlagged)
		isDraft := role == "drafts" || slices.Contains(sm.Flags, imap.FlagDraft)

		if err := s.ingestStreamedMessage(ctx, acc, folderID, role, int64(sm.UID), sm.Raw, sm.RFC822Size, sm.Oversized, sm.InternalDate, isRead, isStarred, isDraft, prevLastUID == 0 || prevUIDValidity != uidValidity); err != nil {
			hadError = true
			s.logger.Warn("ingest message failed", "account", acc.Email, "uid", sm.UID, "err", err)
			continue
		}
		sm.Raw = nil // prompt GC reclamation
		ingested++
		if !hadError && int64(sm.UID) > maxUID {
			maxUID = int64(sm.UID)
		}
	}
	if err := fetchCmd.Close(); err != nil {
		return ingested, fmt.Errorf("fetch %q: %w", remotePath, err)
	}

	_, err = s.db.Exec(ctx, `
		UPDATE folders
		SET uid_validity = $1,
		    last_uid = GREATEST(last_uid, $2),
		    total_count = $3,
		    unread_count = (SELECT COUNT(*) FROM messages WHERE folder_id = $4 AND NOT is_read),
		    synced_at = now()
		WHERE id = $4
	`, uidValidity, maxUID, sel.NumMessages, folderID)
	if err != nil {
		return ingested, fmt.Errorf("update folder cursor %q: %w", remotePath, err)
	}
	return ingested, nil
}

func (s *Service) ingestRawMessage(
	ctx context.Context,
	acc *Account,
	folderID uuid.UUID,
	folderRole string,
	imapUID int64,
	raw []byte,
	internalDate time.Time,
	isRead, isStarred, isDraft bool,
) error {
	return s.ingestStreamedMessage(ctx, acc, folderID, folderRole, imapUID, raw, int64(len(raw)), false, internalDate, isRead, isStarred, isDraft, false)
}

func (s *Service) ingestStreamedMessage(
	ctx context.Context,
	acc *Account,
	folderID uuid.UUID,
	folderRole string,
	imapUID int64,
	raw []byte,
	totalBytes int64,
	oversized bool,
	internalDate time.Time,
	isRead, isStarred, isDraft, historical bool,
) error {
	_, err := s.ingestStreamedMessageWithResult(ctx, acc, folderID, folderRole, imapUID, raw, totalBytes, oversized, internalDate, isRead, isStarred, isDraft, historical)
	return err
}

func (s *Service) ingestStreamedMessageWithResult(
	ctx context.Context,
	acc *Account,
	folderID uuid.UUID,
	folderRole string,
	imapUID int64,
	raw []byte,
	totalBytes int64,
	oversized bool,
	internalDate time.Time,
	isRead, isStarred, isDraft, historical bool,
) (bool, error) {
	// 写磁盘与插入附件前先去重：若 (folder_id, imap_uid) 已存在则只更新可变标志，避免重写 .eml 与附件翻倍
	if imapUID > 0 {
		var existingID, existingThreadID uuid.UUID
		var oldRead, oldStarred bool
		err := s.db.QueryRow(ctx, `
			SELECT id, thread_id, is_read, is_starred
			FROM messages
			WHERE folder_id = $1 AND imap_uid = $2
		`, folderID, imapUID).Scan(&existingID, &existingThreadID, &oldRead, &oldStarred)
		if err == nil {
			if oldRead != isRead || oldStarred != isStarred {
				tx, txErr := s.db.Begin(ctx)
				if txErr == nil {
					_, _ = tx.Exec(ctx, `UPDATE messages SET is_read = $1, is_starred = $2 WHERE id = $3`, isRead, isStarred, existingID)
					_ = recomputeThreadTx(ctx, tx, existingThreadID)
					_ = tx.Commit(ctx)
				}
			}
			return false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("check duplicate message: %w", err)
		}
	}

	var parsed *ParsedEmail
	var err error
	if oversized {
		parsed = ParseOversizedEmailSummary(raw, totalBytes, internalDate)
	} else {
		parsed, err = ParseRawEmail(raw, internalDate)
		if err != nil {
			return false, err
		}
	}

	isOfflineImport := imapUID <= 0
	if isOfflineImport && parsed.RFCMessageID == "" && len(raw) > 0 {
		parsed.RFCMessageID = syntheticOfflineMessageID(raw)
	}

	// 检查本地移动或发信落库后 imap_uid 为 NULL 的同文件夹同 Message-ID 行，优先原地回填 UID 防止重复入库，
	// 并在本地尚缺 raw_blob_key 或 attachments 子记录时用远端完整 MIME 自动自愈补齐！
	if imapUID > 0 && parsed.RFCMessageID != "" {
		tx, txErr := s.db.Begin(ctx)
		if txErr == nil {
			var existingID, existingThreadID uuid.UUID
			var existingRawKey string
			var existingRawRemote bool
			uErr := tx.QueryRow(ctx, `
				UPDATE messages
				SET imap_uid = $1, is_read = $2, is_starred = $3, otp_hint = COALESCE(otp_hint, NULLIF($8, ''))
				WHERE id = (
					SELECT id FROM messages
					WHERE user_id = $7 AND account_id = $4 AND folder_id = $5 AND rfc_message_id = $6 AND imap_uid IS NULL
					ORDER BY received_at DESC
					LIMIT 1
					FOR UPDATE SKIP LOCKED
				)
				RETURNING id, thread_id, COALESCE(raw_blob_key, ''), COALESCE(raw_stored_remotely, FALSE)
			`, imapUID, isRead, isStarred, acc.ID, folderID, parsed.RFCMessageID, acc.UserID, parsed.OTPHint).Scan(
				&existingID, &existingThreadID, &existingRawKey, &existingRawRemote,
			)
			if uErr == nil {
				var backfillBlobs []string
				var backfillAddedBytes int64

				if existingRawKey == "" && !existingRawRemote && !oversized && len(raw) > 0 && s.blobs != nil {
					rawLen := int64(len(raw))
					if s.shouldStoreRemotely(rawLen) || (s.quotaChecker != nil && s.quotaChecker(ctx, acc.UserID, rawLen) != nil) {
						_, _ = tx.Exec(ctx, `
							UPDATE messages
							SET raw_stored_remotely = TRUE, raw_size_bytes = $1, size_bytes = GREATEST(size_bytes, $1)
							WHERE id = $2 AND user_id = $3
						`, rawLen, existingID, acc.UserID)
					} else if k, pErr := s.blobs.Put(acc.UserID.String(), "raw", raw); pErr == nil {
						backfillBlobs = append(backfillBlobs, k)
						backfillAddedBytes += rawLen
						_, _ = tx.Exec(ctx, `
							UPDATE messages
							SET raw_blob_key = $1, raw_blob_sha256 = $2, raw_size_bytes = $3,
							    raw_stored_remotely = FALSE, size_bytes = GREATEST(size_bytes, $3)
							WHERE id = $4 AND user_id = $5
						`, k, storage.SHA256Hex(raw), rawLen, existingID, acc.UserID)
					}
				}

				if !oversized && len(parsed.Attachments) > 0 && s.blobs != nil {
					var existingAttCnt int
					_ = tx.QueryRow(ctx, `SELECT COUNT(*) FROM attachments WHERE message_id = $1 AND user_id = $2`, existingID, acc.UserID).Scan(&existingAttCnt)
					if existingAttCnt == 0 {
						remainingAttRunes := MaxAttachmentSearchTextRunes
						var bfAttNames []string
						var bfAttTexts []string
						for idx, att := range parsed.Attachments {
							attSize := int64(len(att.Content))
							partSpec := fmt.Sprintf("idx:%d:%s", idx, att.Filename)
							if !att.IsInline {
								bfAttNames = append(bfAttNames, att.Filename)
							}
							remoteOnly := s.shouldStoreRemotely(attSize) || (s.quotaChecker != nil && s.quotaChecker(ctx, acc.UserID, backfillAddedBytes+attSize) != nil)
							if remoteOnly {
								_, _ = tx.Exec(ctx, `
									INSERT INTO attachments (
										user_id, message_id, filename, content_type, size_bytes, content_id, is_inline,
										blob_key, stored_remotely, imap_part_spec, extracted_text
									)
									VALUES ($1, $2, $3, $4, $5, $6, $7, '', TRUE, $8, '')
								`, acc.UserID, existingID, att.Filename, att.ContentType, attSize, att.ContentID, att.IsInline, partSpec)
								continue
							}
							bKey, pErr := s.blobs.Put(acc.UserID.String(), "att", att.Content)
							if pErr != nil {
								continue
							}
							backfillBlobs = append(backfillBlobs, bKey)
							backfillAddedBytes += attSize
							extText := ""
							if ShouldExtractAttachmentText(att.IsInline, false, attSize) && remainingAttRunes > 0 {
								extText = truncateSearchRunes(ExtractAttachmentSearchText(att.Filename, att.ContentType, att.Content), remainingAttRunes)
								remainingAttRunes -= utf8.RuneCountInString(extText)
								if extText != "" {
									bfAttTexts = append(bfAttTexts, extText)
								}
							}
							_, _ = tx.Exec(ctx, `
								INSERT INTO attachments (
									user_id, message_id, filename, content_type, size_bytes, content_id, is_inline,
									blob_key, blob_sha256, stored_remotely, imap_part_spec, extracted_text
								)
								VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, FALSE, $10, $11)
							`, acc.UserID, existingID, att.Filename, att.ContentType, attSize, att.ContentID, att.IsInline, bKey, storage.SHA256Hex(att.Content), partSpec, extText)
						}
						if len(bfAttNames) > 0 || len(bfAttTexts) > 0 {
							updatedSearch := BuildSearchTextWithAttachments(
								parsed.Subject,
								parsed.From,
								parsed.To,
								effectiveSearchBodyText(parsed.BodyText, parsed.BodyHTML),
								bfAttNames,
								bfAttTexts,
							)
							_, _ = tx.Exec(ctx, `UPDATE messages SET search_text = $1 WHERE id = $2 AND user_id = $3`, updatedSearch, existingID, acc.UserID)
						}
					}
				}

				if backfillAddedBytes > 0 {
					_, _ = tx.Exec(ctx, `UPDATE users SET storage_used_bytes = COALESCE(storage_used_bytes, 0) + $2 WHERE id = $1`, acc.UserID, backfillAddedBytes)
				}
				_ = recomputeThreadTx(ctx, tx, existingThreadID)
				if cErr := tx.Commit(ctx); cErr == nil {
					return false, nil
				}
				s.deleteBlobKeys(backfillBlobs)
			} else {
				_ = tx.Rollback(ctx)
			}
		}
	} else if isOfflineImport && parsed.RFCMessageID != "" {
		// 离线导入去重：避免重复导入同一封 .eml/.mbox/.zip 邮件
		var dup bool
		if err := s.db.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM messages WHERE user_id = $1 AND account_id = $2 AND folder_id = $3 AND rfc_message_id = $4)
		`, acc.UserID, acc.ID, folderID, parsed.RFCMessageID).Scan(&dup); err == nil && dup {
			return false, nil
		}
	}

	// Gmail [Gmail]/All Mail & archive 兜底去重：同步 archive 角色文件夹时，若同账号已存在非草稿同 Message-ID 消息，
	// 跳过插入重复 messages 行与重复累加 storage_used_bytes。
	if !isOfflineImport && folderRole == "archive" && parsed.RFCMessageID != "" {
		var existsInAccount bool
		if err := s.db.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM messages
				WHERE user_id = $1 AND account_id = $2 AND rfc_message_id = $3 AND is_draft = FALSE
			)
		`, acc.UserID, acc.ID, parsed.RFCMessageID).Scan(&existsInAccount); err == nil && existsInAccount {
			return false, nil
		}
	}

	writtenBlobs := make([]string, 0, 1+len(parsed.Attachments))
	committed := false
	cleanupBlobs := false
	defer func() {
		if !committed || cleanupBlobs {
			s.deleteBlobKeys(writtenBlobs)
		}
	}()

	var rawBlobKey *string
	var rawBlobSHA *string
	rawStoredRemotely := false
	rawSizeBytes := int64(len(raw))
	var addedStorageBytes int64

	if !oversized && len(raw) > 0 && s.blobs != nil {
		if isOfflineImport {
			if s.quotaChecker != nil {
				if qErr := s.quotaChecker(ctx, acc.UserID, rawSizeBytes); qErr != nil {
					return false, wrapStorageQuotaError(qErr)
				}
			}
			k, err := s.blobs.Put(acc.UserID.String(), "raw", raw)
			if err != nil {
				return false, fmt.Errorf("store raw eml: %w", err)
			}
			writtenBlobs = append(writtenBlobs, k)
			rawBlobKey = &k
			sha := storage.SHA256Hex(raw)
			rawBlobSHA = &sha
			addedStorageBytes += rawSizeBytes
		} else if s.shouldStoreRemotely(rawSizeBytes) {
			rawStoredRemotely = true
		} else if s.quotaChecker != nil && s.quotaChecker(ctx, acc.UserID, rawSizeBytes) != nil {
			// 超配额时自动降级为远端按需拉取，既不丢邮件正文也不突破云存储成本上限
			rawStoredRemotely = true
		} else {
			k, err := s.blobs.Put(acc.UserID.String(), "raw", raw)
			if err != nil {
				return false, fmt.Errorf("store raw eml: %w", err)
			}
			writtenBlobs = append(writtenBlobs, k)
			rawBlobKey = &k
			sha := storage.SHA256Hex(raw)
			rawBlobSHA = &sha
			addedStorageBytes += rawSizeBytes
		}
	}

	type storedAtt struct {
		meta           ParsedAttachment
		blobKey        string
		blobSHA        string
		storedRemotely bool
		imapPartSpec   string
		extractedText  string
	}
	storedAtts := make([]storedAtt, 0, len(parsed.Attachments))
	remainingAttRunes := MaxAttachmentSearchTextRunes
	var attNames []string
	var attTexts []string

	if !oversized && s.blobs != nil {
		for idx, att := range parsed.Attachments {
			attSize := int64(len(att.Content))
			partSpec := fmt.Sprintf("idx:%d:%s", idx, att.Filename)
			if !att.IsInline {
				attNames = append(attNames, att.Filename)
			}
			if isOfflineImport {
				if s.quotaChecker != nil {
					if qErr := s.quotaChecker(ctx, acc.UserID, addedStorageBytes+attSize); qErr != nil {
						return false, wrapStorageQuotaError(qErr)
					}
				}
				bKey, err := s.blobs.Put(acc.UserID.String(), "att", att.Content)
				if err != nil {
					return false, fmt.Errorf("store imported attachment %q: %w", att.Filename, err)
				}
				writtenBlobs = append(writtenBlobs, bKey)
				addedStorageBytes += attSize
				extText := ""
				if ShouldExtractAttachmentText(att.IsInline, false, attSize) && remainingAttRunes > 0 {
					extText = truncateSearchRunes(ExtractAttachmentSearchText(att.Filename, att.ContentType, att.Content), remainingAttRunes)
					remainingAttRunes -= utf8.RuneCountInString(extText)
					if extText != "" {
						attTexts = append(attTexts, extText)
					}
				}
				storedAtts = append(storedAtts, storedAtt{
					meta:          att,
					blobKey:       bKey,
					blobSHA:       storage.SHA256Hex(att.Content),
					imapPartSpec:  partSpec,
					extractedText: extText,
				})
				continue
			}

			remoteOnly := s.shouldStoreRemotely(attSize)
			if !remoteOnly && s.quotaChecker != nil && s.quotaChecker(ctx, acc.UserID, addedStorageBytes+attSize) != nil {
				remoteOnly = true
			}
			if remoteOnly {
				storedAtts = append(storedAtts, storedAtt{
					meta:           att,
					storedRemotely: true,
					imapPartSpec:   partSpec,
				})
				continue
			}
			bKey, err := s.blobs.Put(acc.UserID.String(), "att", att.Content)
			if err != nil {
				if s.logger != nil {
					s.logger.Warn("store attachment failed", "filename", att.Filename, "err", err)
				}
				continue
			}
			writtenBlobs = append(writtenBlobs, bKey)
			addedStorageBytes += attSize
			extText := ""
			if ShouldExtractAttachmentText(att.IsInline, false, attSize) && remainingAttRunes > 0 {
				extText = truncateSearchRunes(ExtractAttachmentSearchText(att.Filename, att.ContentType, att.Content), remainingAttRunes)
				remainingAttRunes -= utf8.RuneCountInString(extText)
				if extText != "" {
					attTexts = append(attTexts, extText)
				}
			}
			storedAtts = append(storedAtts, storedAtt{
				meta:          att,
				blobKey:       bKey,
				blobSHA:       storage.SHA256Hex(att.Content),
				imapPartSpec:  partSpec,
				extractedText: extText,
			})
		}
	} else if !oversized && len(parsed.Attachments) > 0 {
		for _, att := range parsed.Attachments {
			if att.IsInline {
				continue
			}
			attNames = append(attNames, att.Filename)
			attSize := int64(len(att.Content))
			if ShouldExtractAttachmentText(false, false, attSize) && remainingAttRunes > 0 {
				extText := truncateSearchRunes(ExtractAttachmentSearchText(att.Filename, att.ContentType, att.Content), remainingAttRunes)
				remainingAttRunes -= utf8.RuneCountInString(extText)
				if extText != "" {
					attTexts = append(attTexts, extText)
				}
			}
		}
	}
	if len(attNames) > 0 || len(attTexts) > 0 {
		parsed.SearchText = BuildSearchTextWithAttachments(
			parsed.Subject,
			parsed.From,
			parsed.To,
			effectiveSearchBodyText(parsed.BodyText, parsed.BodyHTML),
			attNames,
			attTexts,
		)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin ingest tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 解析归属线程：优先命中同账号已有消息的 Message-ID / References
	var threadID uuid.UUID
	threadAlreadyApproved := false
	candidateRefs := CollectCandidateRefIDs(parsed.RFCMessageID, parsed.InReplyTo, parsed.References)
	if len(candidateRefs) > 0 {
		err = tx.QueryRow(ctx, `
			SELECT thread_id FROM messages
			WHERE user_id = $1 AND account_id = $2 AND rfc_message_id = ANY($3)
			LIMIT 1
		`, acc.UserID, acc.ID, candidateRefs).Scan(&threadID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("lookup thread by ref: %w", err)
		}
		if threadID != uuid.Nil {
			var curStatus string
			if sErr := tx.QueryRow(ctx, `SELECT COALESCE(screener_status, 'approved') FROM threads WHERE id = $1 AND user_id = $2`, threadID, acc.UserID).Scan(&curStatus); sErr == nil && curStatus == "approved" {
				threadAlreadyApproved = true
			}
		}
	}

	threadKey := DeriveThreadKey(parsed.RFCMessageID, parsed.InReplyTo, parsed.References, parsed.Subject)
	if threadID == uuid.Nil {
		participantsJSON, _ := json.Marshal([]Address{parsed.From})
		var createdThread bool
		var curStatus string
		err = tx.QueryRow(ctx, `
			INSERT INTO threads (
				user_id, account_id, thread_key, subject, snippet,
				participants_json, primary_sender, primary_role, last_message_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (account_id, thread_key) DO UPDATE
				SET thread_key = EXCLUDED.thread_key
			RETURNING id, (xmax = 0) AS created_thread, COALESCE(screener_status, 'approved')
		`, acc.UserID, acc.ID, threadKey, parsed.Subject, parsed.Snippet,
			participantsJSON, parsed.From.Email, folderRole, parsed.SentAt,
		).Scan(&threadID, &createdThread, &curStatus)
		if err != nil {
			return false, fmt.Errorf("upsert thread: %w", err)
		}
		if !createdThread && curStatus == "approved" {
			threadAlreadyApproved = true
		}
	}

	toJSON, _ := json.Marshal(parsed.To)
	ccJSON, _ := json.Marshal(parsed.Cc)
	replyToJSON, _ := json.Marshal(parsed.ReplyTo)
	refs := parsed.References
	if refs == nil {
		refs = []string{}
	}
	var authResultsJSON []byte
	if parsed.AuthResults != nil {
		authResultsJSON, _ = json.Marshal(parsed.AuthResults)
	}
	var calEventJSON []byte
	if parsed.CalendarEvent != nil {
		calEventJSON, _ = json.Marshal(parsed.CalendarEvent)
	}
	var unsubURLPtr *string
	if parsed.ListUnsubscribeURL != "" {
		u := parsed.ListUnsubscribeURL
		unsubURLPtr = &u
	}
	sizeBytes := totalBytes
	if sizeBytes <= 0 {
		sizeBytes = int64(len(raw))
	}
	var imapUIDPtr *int64
	if imapUID > 0 {
		uidVal := imapUID
		imapUIDPtr = &uidVal
	}

	var msgID uuid.UUID
	var initialOTPCode string
	var initialOTPChecked bool
	if isDraft || folderRole == "sent" || folderRole == "drafts" {
		initialOTPChecked = true
	} else {
		otpAnalysis := AnalyzeOTP(parsed.Subject, parsed.BodyText, parsed.BodyHTML, parsed.OTPHint, parsed.AuthResults)
		initialOTPCode = otpAnalysis.BestCode
		initialOTPChecked = otpAnalysis.AuthFailed || otpAnalysis.Tier0 || len(otpAnalysis.Candidates) == 0
	}

	var inserted bool
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (
			user_id, account_id, thread_id, folder_id, imap_uid,
			rfc_message_id, in_reply_to, references_ids,
			from_name, from_email, to_json, cc_json, reply_to_json,
			subject, snippet, body_text, body_html_clean, search_text,
			raw_blob_key, raw_stored_remotely, raw_size_bytes, raw_blob_sha256,
			size_bytes, is_read, is_starred, is_draft, sent_at,
			list_unsubscribe_url, list_unsubscribe_post, auth_results, calendar_event_json,
			otp_hint, otp_code, otp_checked
		)
		VALUES (
			$1,$2,$3,$4,$5,
			$6,$7,$8,
			$9,$10,$11,$12,$13,
			$14,$15,$16,$17,$18,
			$19,$20,$21,$22,
			$23,$24,$25,$26,$27,
			$28,$29,$30,$31,
			NULLIF($32, ''),$33,$34
		)
		ON CONFLICT (folder_id, imap_uid) DO UPDATE
			SET is_read = EXCLUDED.is_read,
			    is_starred = EXCLUDED.is_starred,
			    otp_hint = COALESCE(messages.otp_hint, EXCLUDED.otp_hint),
			    otp_code = CASE WHEN messages.otp_checked THEN messages.otp_code ELSE COALESCE(messages.otp_code, EXCLUDED.otp_code) END,
			    otp_checked = messages.otp_checked OR EXCLUDED.otp_checked
		RETURNING id, (xmax = 0) AS inserted
	`,
		acc.UserID, acc.ID, threadID, folderID, imapUIDPtr,
		parsed.RFCMessageID, parsed.InReplyTo, refs,
		parsed.From.Name, parsed.From.Email, toJSON, ccJSON, replyToJSON,
		parsed.Subject, parsed.Snippet, parsed.BodyText, parsed.BodyHTML, parsed.SearchText,
		rawBlobKey, rawStoredRemotely, rawSizeBytes, rawBlobSHA,
		sizeBytes, isRead, isStarred, isDraft, parsed.SentAt,
		unsubURLPtr, parsed.ListUnsubscribePost, authResultsJSON, calEventJSON,
		parsed.OTPHint, initialOTPCode, initialOTPChecked,
	).Scan(&msgID, &inserted)
	if err != nil {
		return false, fmt.Errorf("insert message: %w", err)
	}

	screenerStatus := "approved"
	if inserted {
		for _, sa := range storedAtts {
			_, err := tx.Exec(ctx, `
				INSERT INTO attachments (
					user_id, message_id, filename, content_type, size_bytes, content_id, is_inline,
					blob_key, blob_sha256, stored_remotely, imap_part_spec, extracted_text
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), $10, $11, $12)
			`, acc.UserID, msgID, sa.meta.Filename, sa.meta.ContentType, int64(len(sa.meta.Content)), sa.meta.ContentID, sa.meta.IsInline,
				sa.blobKey, sa.blobSHA, sa.storedRemotely, sa.imapPartSpec, sa.extractedText)
			if err != nil {
				return false, fmt.Errorf("insert attachment: %w", err)
			}
		}
		if addedStorageBytes > 0 {
			_, _ = tx.Exec(ctx, `UPDATE users SET storage_used_bytes = COALESCE(storage_used_bytes, 0) + $2 WHERE id = $1`, acc.UserID, addedStorageBytes)
		}

		isOwnSender := isOwnSenderAddressTx(ctx, tx, acc, parsed.From.Email)
		if !isDraft && !isOwnSender {
			_, _ = tx.Exec(ctx, `
				UPDATE threads
				SET followup_at = NULL, followup_triggered = FALSE
				WHERE id = $1 AND user_id = $2 AND followup_at IS NOT NULL
			`, threadID, acc.UserID)
		}

		screenerStatus = s.evaluateScreenerOnIngestTx(
			ctx, tx, acc, msgID, folderRole, isDraft, isOwnSender, parsed.From.Email, threadAlreadyApproved,
		)
		if screenerStatus == "blocked" {
			_, _ = tx.Exec(ctx, `UPDATE messages SET is_read = TRUE WHERE id = $1 AND user_id = $2`, msgID, acc.UserID)
			if archiveFolderID := s.resolveTargetFolderIDTx(ctx, tx, acc.UserID, acc.ID, "archive"); archiveFolderID != uuid.Nil && archiveFolderID != folderID {
				_, _ = tx.Exec(ctx, `
					UPDATE messages
					SET folder_id = $1, imap_uid = NULL
					WHERE id = $2 AND user_id = $3
				`, archiveFolderID, msgID, acc.UserID)
			}
		}
	} else {
		// Concurrent duplicate hit: clean up newly written redundant blobs after commit.
		cleanupBlobs = true
	}

	// 重算线程聚合字段
	if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
		return false, err
	}
	if inserted {
		switch screenerStatus {
		case "blocked":
			_, _ = tx.Exec(ctx, `
				UPDATE threads
				SET screener_status = 'blocked',
				    primary_role = 'archive',
				    unread_count = 0,
				    updated_at = now()
				WHERE id = $1 AND user_id = $2
			`, threadID, acc.UserID)
		case "pending":
			_, _ = tx.Exec(ctx, `
				UPDATE threads
				SET screener_status = 'pending',
				    updated_at = now()
				WHERE id = $1 AND user_id = $2
			`, threadID, acc.UserID)
		default:
			if !isDraft {
				_, _ = tx.Exec(ctx, `
					UPDATE threads
					SET screener_status = 'approved',
					    updated_at = now()
					WHERE id = $1 AND user_id = $2 AND screener_status = 'pending'
				`, threadID, acc.UserID)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	committed = true

	if !inserted {
		return false, nil
	}

	if screenerStatus == "blocked" {
		if imapUID > 0 {
			var srcRemotePath string
			if s.db.QueryRow(ctx, `SELECT remote_path FROM folders WHERE id = $1 AND user_id = $2`, folderID, acc.UserID).Scan(&srcRemotePath) == nil && srcRemotePath != "" {
				targets := []IMAPSyncTarget{{
					AccountID:  acc.ID,
					RemotePath: srcRemotePath,
					FolderRole: folderRole,
					UID:        imapUID,
					MessageID:  msgID,
				}}
				s.dispatchIMAPWriteback(ctx, acc.UserID, "mark_read", targets, "")
				s.dispatchIMAPWriteback(ctx, acc.UserID, "archive", targets, "")
			}
		}
		if s.onIngested != nil {
			s.onIngested(ctx, IngestEvent{
				UserID:     acc.UserID,
				AccountID:  acc.ID,
				ThreadID:   threadID,
				MessageID:  msgID,
				FolderRole: "archive",
				FromEmail:  parsed.From.Email,
				Subject:    parsed.Subject,
				Snippet:    parsed.Snippet,
				BodyText:   parsed.BodyText,
				IsNew:      true,
				IsRead:     true,
				SkipAI:     true,
			})
		}
		return true, nil
	}

	if screenerStatus == "approved" {
		s.recordContactsFromParsedEmail(ctx, acc.UserID, acc.Email, parsed)
	}

	// 新邮件入库后按优先级执行服务端分拣规则（archive / mark_read / add_label / move_trash / skip_ai）
	ruleRes := s.applyRulesToIngestedMessage(ctx, acc.UserID, threadID, folderRole, parsed)
	effectiveRead := isRead || ruleRes.MarkRead
	effectiveRole := folderRole
	if screenerStatus == "pending" {
		effectiveRole = "screener"
	}
	if ruleRes.MoveTrash {
		effectiveRole = "trash"
	} else if ruleRes.Archive {
		effectiveRole = "archive"
	}

	otpCode := ""
	if effectiveRole == "inbox" && !effectiveRead && !isDraft && !isOfflineImport && !historical {
		otpCode = initialOTPCode
	}
	if s.onIngested != nil {
		s.onIngested(ctx, IngestEvent{
			OTPCode:    otpCode,
			LiveOTP:    otpCode != "" && recentOTPArrival(parsed.SentAt, time.Now(), historical),
			UserID:     acc.UserID,
			AccountID:  acc.ID,
			ThreadID:   threadID,
			MessageID:  msgID,
			FolderRole: effectiveRole,
			FromEmail:  parsed.From.Email,
			Subject:    parsed.Subject,
			Snippet:    parsed.Snippet,
			BodyText:   parsed.BodyText,
			IsNew:      true,
			IsRead:     effectiveRead,
			SkipAI:     ruleRes.SkipAI || screenerStatus != "approved",
		})
	}
	return true, nil
}

func recomputeThreadTx(ctx context.Context, tx pgx.Tx, threadID uuid.UUID) error {
	var userID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT user_id FROM threads WHERE id = $1 FOR UPDATE`, threadID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("recomputeThreadTx(%s): lock thread: %w", threadID, err)
	}

	_, err = tx.Exec(ctx, `
		UPDATE threads t
		SET message_count = CASE WHEN sub.non_draft_cnt > 0 THEN sub.non_draft_cnt ELSE sub.total_cnt END,
		    unread_count = sub.unread_cnt,
		    is_starred = sub.starred,
		    has_attachments = sub.has_att,
		    last_message_at = CASE
		        WHEN COALESCE(t.followup_triggered, FALSE) = TRUE
		        THEN GREATEST(t.last_message_at, COALESCE(sub.non_draft_last_at, sub.last_at))
		        ELSE COALESCE(sub.non_draft_last_at, sub.last_at)
		    END,
		    snippet = COALESCE(sub.latest_snippet, t.snippet),
		    primary_sender = COALESCE(NULLIF(sub.latest_from, ''), t.primary_sender),
		    primary_role = CASE
		        WHEN COALESCE(t.followup_triggered, FALSE) = TRUE
		         AND t.primary_role = 'inbox'
		         AND sub.best_role IN ('sent', 'archive')
		        THEN 'inbox'
		        WHEN t.primary_role = 'archive'
		         AND sub.best_role = 'inbox'
		         AND NOT EXISTS (
		             SELECT 1 FROM messages mn
		             JOIN folders fn ON fn.id = mn.folder_id
		             WHERE mn.thread_id = $1
		               AND mn.user_id = $2
		               AND fn.role = 'inbox'
		               AND mn.is_draft = FALSE
		               AND mn.received_at > t.updated_at
		         )
		        THEN 'archive'
		        ELSE COALESCE(sub.best_role, t.primary_role)
		    END,
		    participants_json = COALESCE(sub.participants, t.participants_json),
		    updated_at = now()
		FROM (
			SELECT
				COUNT(*)::int AS total_cnt,
				COUNT(*) FILTER (WHERE NOT m.is_draft)::int AS non_draft_cnt,
				COUNT(*) FILTER (WHERE NOT m.is_read AND NOT m.is_draft)::int AS unread_cnt,
				BOOL_OR(m.is_starred) AS starred,
				EXISTS(SELECT 1 FROM attachments a JOIN messages m2 ON m2.id = a.message_id WHERE m2.thread_id = $1 AND m2.user_id = $2 AND a.user_id = $2 AND NOT a.is_inline) AS has_att,
				MAX(m.sent_at) AS last_at,
				MAX(m.sent_at) FILTER (WHERE NOT m.is_draft) AS non_draft_last_at,
				COALESCE(
					(SELECT m3.snippet FROM messages m3 WHERE m3.thread_id = $1 AND m3.user_id = $2 AND NOT m3.is_draft ORDER BY m3.sent_at DESC LIMIT 1),
					(SELECT m3d.snippet FROM messages m3d WHERE m3d.thread_id = $1 AND m3d.user_id = $2 ORDER BY m3d.sent_at DESC LIMIT 1)
				) AS latest_snippet,
				COALESCE(
					(SELECT m3.from_email FROM messages m3 WHERE m3.thread_id = $1 AND m3.user_id = $2 AND NOT m3.is_draft ORDER BY m3.sent_at DESC LIMIT 1),
					(SELECT m3d.from_email FROM messages m3d WHERE m3d.thread_id = $1 AND m3d.user_id = $2 ORDER BY m3d.sent_at DESC LIMIT 1)
				) AS latest_from,
				COALESCE(
					(
						SELECT CASE WHEN m4.is_draft = FALSE AND f.role = 'drafts' THEN 'sent' ELSE f.role END
						FROM messages m4
						JOIN folders f ON f.id = m4.folder_id
						WHERE m4.thread_id = $1 AND m4.user_id = $2 AND NOT m4.is_draft
						ORDER BY CASE
							WHEN m4.is_draft = FALSE AND f.role = 'drafts' THEN 2
							WHEN f.role = 'inbox' THEN 1
							WHEN f.role = 'sent' THEN 2
							WHEN f.role = 'archive' THEN 3
							WHEN f.role = 'spam' THEN 4
							WHEN f.role = 'trash' THEN 5
							ELSE 6
						END, m4.sent_at DESC
						LIMIT 1
					),
					(
						SELECT f.role
						FROM messages m4d
						JOIN folders f ON f.id = m4d.folder_id
						WHERE m4d.thread_id = $1 AND m4d.user_id = $2
						ORDER BY m4d.sent_at DESC
						LIMIT 1
					)
				) AS best_role,
				(
					SELECT jsonb_agg(DISTINCT jsonb_build_object('name', m5.from_name, 'email', m5.from_email))
					FROM messages m5
					WHERE m5.thread_id = $1 AND m5.user_id = $2 AND m5.from_email != ''
				) AS participants
			FROM messages m
			WHERE m.thread_id = $1 AND m.user_id = $2
		) sub
		WHERE t.id = $1 AND t.user_id = $2 AND sub.total_cnt > 0
	`, threadID, userID)
	if err != nil {
		return fmt.Errorf("recomputeThreadTx(%s): %w", threadID, err)
	}
	return nil
}

func (s *Service) setSyncStatus(ctx context.Context, userID, accountID uuid.UUID, status string, lastErr *string) {
	if status == "idle" {
		_, _ = s.db.Exec(ctx, `
			UPDATE mail_accounts
			SET sync_status = 'idle', last_error = NULL, last_sync_at = now(), updated_at = now()
			WHERE id = $1 AND user_id = $2
		`, accountID, userID)
	} else {
		_, _ = s.db.Exec(ctx, `
			UPDATE mail_accounts
			SET sync_status = $3, last_error = $4, updated_at = now()
			WHERE id = $1 AND user_id = $2
		`, accountID, userID, status, lastErr)
		if status == "auth_required" {
			s.publishIDLEControl(ctx, "stop", userID, accountID)
		}
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "account.sync_status", map[string]any{
			"account_id": accountID,
			"status":     status,
			"error":      lastErr,
		})
	}
}

func (s *Service) ListFolders(ctx context.Context, userID uuid.UUID, accountID *uuid.UUID) ([]Folder, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if accountID != nil {
		rows, err = s.db.Query(ctx, `
			SELECT id, account_id, remote_path, display_name, role, COALESCE(is_all_mail, FALSE), unread_count, total_count, synced_at
			FROM folders
			WHERE user_id = $1 AND account_id = $2
			ORDER BY role, display_name
		`, userID, *accountID)
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT id, account_id, remote_path, display_name, role, COALESCE(is_all_mail, FALSE), unread_count, total_count, synced_at
			FROM folders
			WHERE user_id = $1
			ORDER BY account_id, role, display_name
		`, userID)
	}
	if err != nil {
		return nil, fmt.Errorf("mail.ListFolders: %w", err)
	}
	defer rows.Close()

	out := make([]Folder, 0)
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.AccountID, &f.RemotePath, &f.DisplayName, &f.Role, &f.IsAllMail, &f.UnreadCount, &f.TotalCount, &f.SyncedAt); err != nil {
			return nil, fmt.Errorf("mail.ListFolders: scan: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Service) ListThreads(ctx context.Context, userID uuid.UUID, f ThreadFilter) ([]ThreadSummary, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	conds := []string{"t.user_id = $1"}
	args := []any{userID}
	argIdx := 2

	if f.Scope != "" && f.Scope != "all" {
		accID, err := uuid.Parse(f.Scope)
		if err != nil {
			return nil, fmt.Errorf("mail.ListThreads: invalid account scope %q", f.Scope)
		}
		conds = append(conds, fmt.Sprintf("t.account_id = $%d", argIdx))
		args = append(args, accID)
		argIdx++
	}

	if f.FolderID != nil && *f.FolderID != uuid.Nil {
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND m.folder_id = $%d
		)`, argIdx))
		args = append(args, *f.FolderID)
		argIdx++
	}

	orderByClause := "t.last_message_at DESC"
	if f.Folder != "" || f.FolderID == nil || *f.FolderID == uuid.Nil {
		switch f.Folder {
		case "", "inbox":
			conds = append(conds,
				"t.primary_role = 'inbox'",
				"COALESCE(t.screener_status, 'approved') = 'approved'",
				"(t.snoozed_until IS NULL OR t.snoozed_until <= now())",
			)
		case "awaiting":
			conds = append(conds, "t.followup_at IS NOT NULL", "t.primary_role NOT IN ('trash', 'spam')")
			orderByClause = "t.followup_triggered DESC, t.followup_at ASC, t.last_message_at DESC"
		case "screener":
			conds = append(conds, "t.screener_status = 'pending'", "t.primary_role NOT IN ('trash', 'spam')")
		case "snoozed":
			conds = append(conds, "t.snoozed_until IS NOT NULL AND t.snoozed_until > now()")
		case "starred":
			conds = append(conds, "t.is_starred = TRUE", "t.primary_role != 'trash'")
		case "all":
			conds = append(conds, "t.primary_role NOT IN ('trash', 'spam')")
		case "drafts":
			conds = append(conds, `(t.primary_role = 'drafts' OR EXISTS (
				SELECT 1 FROM messages md
				WHERE md.thread_id = t.id AND md.user_id = t.user_id AND md.is_draft = TRUE
				  AND COALESCE(md.send_status, 'draft') IN ('draft', 'failed')
			))`)
		default:
			conds = append(conds, fmt.Sprintf("t.primary_role = $%d", argIdx))
			args = append(args, f.Folder)
			argIdx++
		}
	}

	if cat := strings.TrimSpace(f.Category); cat != "" && cat != "all" {
		conds = append(conds, fmt.Sprintf("t.ai_category = $%d", argIdx))
		args = append(args, cat)
		argIdx++
	}

	if lidStr := strings.TrimSpace(f.LabelID); lidStr != "" {
		lid, err := uuid.Parse(lidStr)
		if err != nil {
			return nil, fmt.Errorf("mail.ListThreads: invalid label_id %q", lidStr)
		}
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			JOIN message_labels ml ON ml.message_id = m.id
			WHERE m.thread_id = t.id AND ml.label_id = $%d
		)`, argIdx))
		args = append(args, lid)
		argIdx++
	}

	if q := strings.TrimSpace(f.Query); q != "" {
		parsedQuery := ParseSearchQuery(q)
		if !parsedQuery.IsEmpty() {
			conds, args, argIdx = appendSearchSQL(parsedQuery, conds, args, argIdx)
		}
	}

	query := fmt.Sprintf(`
		SELECT t.id, t.account_id, a.email, a.display_name, a.color_hex,
		       t.subject, t.snippet, t.participants_json, COALESCE(t.primary_sender, ''),
		       t.message_count, t.unread_count, t.is_starred, t.has_attachments,
		       t.primary_role, COALESCE(t.ai_category, ''), t.snoozed_until,
		       t.followup_at, COALESCE(t.followup_triggered, FALSE), COALESCE(t.screener_status, 'approved'),
		       t.last_message_at
		FROM threads t
		JOIN mail_accounts a ON a.id = t.account_id
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, strings.Join(conds, " AND "), orderByClause, argIdx, argIdx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("mail.ListThreads: %w", err)
	}
	defer rows.Close()

	out := make([]ThreadSummary, 0)
	threadIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var ts ThreadSummary
		var partRaw []byte
		if err := rows.Scan(
			&ts.ID, &ts.AccountID, &ts.AccountEmail, &ts.AccountName, &ts.AccountColor,
			&ts.Subject, &ts.Snippet, &partRaw, &ts.PrimarySender,
			&ts.MessageCount, &ts.UnreadCount, &ts.IsStarred, &ts.HasAttachments,
			&ts.PrimaryRole, &ts.AICategory, &ts.SnoozedUntil,
			&ts.FollowupAt, &ts.FollowupTriggered, &ts.ScreenerStatus,
			&ts.LastMessageAt,
		); err != nil {
			return nil, fmt.Errorf("mail.ListThreads: scan: %w", err)
		}
		_ = json.Unmarshal(partRaw, &ts.Participants)
		ts.Labels = make([]Label, 0)
		out = append(out, ts)
		threadIDs = append(threadIDs, ts.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(threadIDs) > 0 {
		lRows, err := s.db.Query(ctx, `
			SELECT DISTINCT m.thread_id, l.id, l.name, l.color_hex
			FROM messages m
			JOIN message_labels ml ON ml.message_id = m.id
			JOIN labels l ON l.id = ml.label_id
			WHERE m.thread_id = ANY($1) AND l.user_id = $2
		`, threadIDs, userID)
		if err == nil {
			defer lRows.Close()
			byThread := make(map[uuid.UUID][]Label)
			for lRows.Next() {
				var tid uuid.UUID
				var lb Label
				if err := lRows.Scan(&tid, &lb.ID, &lb.Name, &lb.ColorHex); err == nil {
					byThread[tid] = append(byThread[tid], lb)
				}
			}
			for i := range out {
				if lbs, ok := byThread[out[i].ID]; ok {
					out[i].Labels = lbs
				}
			}
		}
	}
	if f.IncludeOTP && f.Folder != "spam" && f.Folder != "trash" {
		codes, err := s.threadOTPs(ctx, userID, threadIDs, f.FolderID)
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].OTPCode = codes[out[i].ID].Code
		}
	}
	return out, nil
}

func (s *Service) GetThread(ctx context.Context, userID, threadID uuid.UUID) (*ThreadDetail, error) {
	var ts ThreadSummary
	var partRaw []byte
	err := s.db.QueryRow(ctx, `
		SELECT t.id, t.account_id, a.email, a.display_name, a.color_hex,
		       t.subject, t.snippet, t.participants_json, COALESCE(t.primary_sender, ''),
		       t.message_count, t.unread_count, t.is_starred, t.has_attachments,
		       t.primary_role, COALESCE(t.ai_category, ''), t.snoozed_until,
		       t.followup_at, COALESCE(t.followup_triggered, FALSE), COALESCE(t.screener_status, 'approved'),
		       t.last_message_at
		FROM threads t
		JOIN mail_accounts a ON a.id = t.account_id
		WHERE t.id = $1 AND t.user_id = $2
	`, threadID, userID).Scan(
		&ts.ID, &ts.AccountID, &ts.AccountEmail, &ts.AccountName, &ts.AccountColor,
		&ts.Subject, &ts.Snippet, &partRaw, &ts.PrimarySender,
		&ts.MessageCount, &ts.UnreadCount, &ts.IsStarred, &ts.HasAttachments,
		&ts.PrimaryRole, &ts.AICategory, &ts.SnoozedUntil,
		&ts.FollowupAt, &ts.FollowupTriggered, &ts.ScreenerStatus,
		&ts.LastMessageAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.GetThread(%s): %w", threadID, err)
	}
	_ = json.Unmarshal(partRaw, &ts.Participants)
	ts.Labels = make([]Label, 0)
	if lRows, err := s.db.Query(ctx, `
		SELECT DISTINCT l.id, l.name, l.color_hex
		FROM messages m
		JOIN message_labels ml ON ml.message_id = m.id
		JOIN labels l ON l.id = ml.label_id
		WHERE m.thread_id = $1 AND l.user_id = $2
	`, threadID, userID); err == nil {
		defer lRows.Close()
		for lRows.Next() {
			var lb Label
			if err := lRows.Scan(&lb.ID, &lb.Name, &lb.ColorHex); err == nil {
				ts.Labels = append(ts.Labels, lb)
			}
		}
	}

	rows, err := s.db.Query(ctx, `
		SELECT id, account_id, thread_id, folder_id,
		       COALESCE(rfc_message_id, ''), COALESCE(in_reply_to, ''), references_ids,
		       from_name, from_email, COALESCE(from_alias, ''), to_json, cc_json, reply_to_json,
		       subject, body_text, body_html_clean,
		       is_read, is_starred, is_draft, COALESCE(send_status, ''), send_error, sent_at,
		       COALESCE(list_unsubscribe_url, ''), list_unsubscribe_post, auth_results, calendar_event_json
		FROM messages
		WHERE thread_id = $1 AND user_id = $2 AND is_draft = FALSE
		ORDER BY sent_at ASC
	`, threadID, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.GetThread(%s): list messages: %w", threadID, err)
	}
	defer rows.Close()

	msgs := make([]MessageDetail, 0)
	msgIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var m MessageDetail
		var toRaw, ccRaw, replyToRaw, authRaw, calRaw []byte
		if err := rows.Scan(
			&m.ID, &m.AccountID, &m.ThreadID, &m.FolderID,
			&m.RFCMessageID, &m.InReplyTo, &m.References,
			&m.FromName, &m.FromEmail, &m.FromAlias, &toRaw, &ccRaw, &replyToRaw,
			&m.Subject, &m.BodyText, &m.BodyHTML,
			&m.IsRead, &m.IsStarred, &m.IsDraft, &m.SendStatus, &m.SendError, &m.SentAt,
			&m.ListUnsubscribeURL, &m.ListUnsubscribePost, &authRaw, &calRaw,
		); err != nil {
			return nil, fmt.Errorf("mail.GetThread(%s): scan message: %w", threadID, err)
		}
		_ = json.Unmarshal(toRaw, &m.To)
		_ = json.Unmarshal(ccRaw, &m.Cc)
		_ = json.Unmarshal(replyToRaw, &m.ReplyTo)
		if m.To == nil {
			m.To = []Address{}
		}
		if m.Cc == nil {
			m.Cc = []Address{}
		}
		if m.ReplyTo == nil {
			m.ReplyTo = []Address{}
		}
		if len(authRaw) > 0 {
			var ar AuthResults
			if json.Unmarshal(authRaw, &ar) == nil {
				m.AuthResults = &ar
			}
		}
		if len(calRaw) > 0 {
			var ce CalendarEvent
			if json.Unmarshal(calRaw, &ce) == nil {
				m.CalendarEvent = &ce
			}
		}
		m.Attachments = make([]AttachmentMeta, 0)
		msgs = append(msgs, m)
		msgIDs = append(msgIDs, m.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(msgIDs) > 0 {
		attRows, err := s.db.Query(ctx, `
			SELECT id, message_id, filename, content_type, size_bytes, COALESCE(content_id, ''), is_inline, COALESCE(stored_remotely, FALSE)
			FROM attachments
			WHERE user_id = $1 AND message_id = ANY($2)
			ORDER BY created_at ASC
		`, userID, msgIDs)
		if err != nil {
			return nil, fmt.Errorf("mail.GetThread(%s): list attachments: %w", threadID, err)
		}
		defer attRows.Close()

		byMsg := make(map[uuid.UUID][]AttachmentMeta)
		for attRows.Next() {
			var a AttachmentMeta
			if err := attRows.Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.ContentID, &a.IsInline, &a.StoredRemotely); err != nil {
				return nil, fmt.Errorf("mail.GetThread(%s): scan attachment: %w", threadID, err)
			}
			byMsg[a.MessageID] = append(byMsg[a.MessageID], a)
		}
		for i := range msgs {
			atts := byMsg[msgs[i].ID]
			msgs[i].BodyHTML = ReplaceCIDReferences(msgs[i].BodyHTML, atts)
			for _, a := range atts {
				if !a.IsInline {
					msgs[i].Attachments = append(msgs[i].Attachments, a)
				}
			}
		}
	}

	drafts, _ := s.listThreadDrafts(ctx, userID, threadID)
	return &ThreadDetail{Thread: ts, Messages: msgs, Drafts: drafts}, nil
}

func (s *Service) resolveTargetFolderIDTx(ctx context.Context, tx pgx.Tx, userID, accountID uuid.UUID, role string) uuid.UUID {
	var fid uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM folders
		WHERE user_id = $1 AND account_id = $2 AND role = $3
		ORDER BY synced_at DESC NULLS LAST
		LIMIT 1
	`, userID, accountID, role).Scan(&fid)
	if err == nil {
		return fid
	}
	if role == "archive" {
		_ = tx.QueryRow(ctx, `
			SELECT id FROM folders
			WHERE user_id = $1 AND account_id = $2
			  AND (remote_path IN ('[Gmail]/All Mail', '[Google Mail]/All Mail')
			       OR LOWER(remote_path) IN ('archive', '[gmail]/all mail', '[google mail]/all mail'))
			ORDER BY synced_at DESC NULLS LAST
			LIMIT 1
		`, userID, accountID).Scan(&fid)
	}
	return fid
}

func (s *Service) snapshotThreadBlobsAndBytesTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, threadIDs []uuid.UUID) ([]string, int64) {
	if len(threadIDs) == 0 {
		return nil, 0
	}
	keys := make([]string, 0, len(threadIDs)*2)
	if rows, err := tx.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE user_id = $1 AND thread_id = ANY($2) AND raw_blob_key IS NOT NULL AND raw_blob_key != ''
	`, userID, threadIDs); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
		rows.Close()
	}
	if rows, err := tx.Query(ctx, `
		SELECT a.blob_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE a.user_id = $1 AND m.thread_id = ANY($2) AND a.blob_key != ''
	`, userID, threadIDs); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
		rows.Close()
	}
	var freedBytes int64
	_ = tx.QueryRow(ctx, `
		SELECT
			COALESCE((
				SELECT SUM(m.raw_size_bytes)
				FROM messages m
				WHERE m.user_id = $1 AND m.thread_id = ANY($2)
				  AND m.raw_blob_key IS NOT NULL AND m.raw_blob_key <> ''
				  AND COALESCE(m.raw_stored_remotely, FALSE) = FALSE
			), 0)
			+ COALESCE((
				SELECT SUM(a.size_bytes)
				FROM attachments a
				JOIN messages m ON m.id = a.message_id
				WHERE a.user_id = $1 AND m.thread_id = ANY($2)
				  AND COALESCE(a.stored_remotely, FALSE) = FALSE
			), 0)
	`, userID, threadIDs).Scan(&freedBytes)
	if uRows, uErr := tx.Query(ctx, `
		DELETE FROM upload_blobs ub
		WHERE ub.user_id = $1
		  AND EXISTS (
			SELECT 1 FROM messages m
			WHERE m.user_id = $1 AND m.thread_id = ANY($2) AND ub.id = ANY(m.attachment_ids)
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM messages m2
			WHERE m2.user_id = $1 AND NOT (m2.thread_id = ANY($2)) AND ub.id = ANY(m2.attachment_ids)
		  )
		RETURNING ub.blob_key, ub.size_bytes
	`, userID, threadIDs); uErr == nil {
		for uRows.Next() {
			var k string
			var sz int64
			if uRows.Scan(&k, &sz) == nil {
				if k != "" {
					keys = append(keys, k)
				}
				freedBytes += sz
			}
		}
		uRows.Close()
	}
	return keys, freedBytes
}

func (s *Service) snapshotAccountBlobsAndBytesTx(ctx context.Context, tx pgx.Tx, userID, accountID uuid.UUID) ([]string, int64) {
	keys := make([]string, 0)
	if rows, err := tx.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE user_id = $1 AND account_id = $2 AND raw_blob_key IS NOT NULL AND raw_blob_key != ''
	`, userID, accountID); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
		rows.Close()
	}
	if rows, err := tx.Query(ctx, `
		SELECT a.blob_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE a.user_id = $1 AND m.account_id = $2 AND a.blob_key != ''
	`, userID, accountID); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
		rows.Close()
	}
	var freedBytes int64
	_ = tx.QueryRow(ctx, `
		SELECT
			COALESCE((
				SELECT SUM(m.raw_size_bytes)
				FROM messages m
				WHERE m.user_id = $1 AND m.account_id = $2
				  AND m.raw_blob_key IS NOT NULL AND m.raw_blob_key <> ''
				  AND COALESCE(m.raw_stored_remotely, FALSE) = FALSE
			), 0)
			+ COALESCE((
				SELECT SUM(a.size_bytes)
				FROM attachments a
				JOIN messages m ON m.id = a.message_id
				WHERE a.user_id = $1 AND m.account_id = $2
				  AND COALESCE(a.stored_remotely, FALSE) = FALSE
			), 0)
	`, userID, accountID).Scan(&freedBytes)
	if uRows, uErr := tx.Query(ctx, `
		DELETE FROM upload_blobs ub
		WHERE ub.user_id = $1
		  AND EXISTS (
			SELECT 1 FROM messages m
			WHERE m.user_id = $1 AND m.account_id = $2 AND ub.id = ANY(m.attachment_ids)
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM messages m2
			WHERE m2.user_id = $1 AND m2.account_id <> $2 AND ub.id = ANY(m2.attachment_ids)
		  )
		RETURNING ub.blob_key, ub.size_bytes
	`, userID, accountID); uErr == nil {
		for uRows.Next() {
			var k string
			var sz int64
			if uRows.Scan(&k, &sz) == nil {
				if k != "" {
					keys = append(keys, k)
				}
				freedBytes += sz
			}
		}
		uRows.Close()
	}
	return keys, freedBytes
}

func (s *Service) snapshotMessageBlobsAndBytesTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, msgIDs []uuid.UUID) ([]string, int64) {
	if len(msgIDs) == 0 {
		return nil, 0
	}
	keys := make([]string, 0, len(msgIDs)*2)
	if rows, err := tx.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE user_id = $1 AND id = ANY($2) AND raw_blob_key IS NOT NULL AND raw_blob_key != ''
	`, userID, msgIDs); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
		rows.Close()
	}
	if rows, err := tx.Query(ctx, `
		SELECT blob_key FROM attachments
		WHERE user_id = $1 AND message_id = ANY($2) AND blob_key != ''
	`, userID, msgIDs); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
		rows.Close()
	}
	var freedBytes int64
	_ = tx.QueryRow(ctx, `
		SELECT
			COALESCE((
				SELECT SUM(raw_size_bytes) FROM messages
				WHERE user_id = $1 AND id = ANY($2)
				  AND raw_blob_key IS NOT NULL AND raw_blob_key <> ''
				  AND COALESCE(raw_stored_remotely, FALSE) = FALSE
			), 0)
			+ COALESCE((
				SELECT SUM(size_bytes) FROM attachments
				WHERE user_id = $1 AND message_id = ANY($2)
				  AND COALESCE(stored_remotely, FALSE) = FALSE
			), 0)
	`, userID, msgIDs).Scan(&freedBytes)
	if uRows, uErr := tx.Query(ctx, `
		DELETE FROM upload_blobs ub
		WHERE ub.user_id = $1
		  AND EXISTS (
			SELECT 1 FROM messages m
			WHERE m.user_id = $1 AND m.id = ANY($2) AND ub.id = ANY(m.attachment_ids)
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM messages m2
			WHERE m2.user_id = $1 AND NOT (m2.id = ANY($2)) AND ub.id = ANY(m2.attachment_ids)
		  )
		RETURNING ub.blob_key, ub.size_bytes
	`, userID, msgIDs); uErr == nil {
		for uRows.Next() {
			var k string
			var sz int64
			if uRows.Scan(&k, &sz) == nil {
				if k != "" {
					keys = append(keys, k)
				}
				freedBytes += sz
			}
		}
		uRows.Close()
	}
	return keys, freedBytes
}

func (s *Service) dispatchIMAPWriteback(ctx context.Context, userID uuid.UUID, action string, targets []IMAPSyncTarget, destRemotePath string) {
	if len(targets) == 0 {
		return
	}
	if s.writebackEnqueuer != nil {
		if err := s.writebackEnqueuer.EnqueueIMAPWriteback(ctx, userID, action, targets, destRemotePath); err == nil {
			return
		} else if s.logger != nil {
			s.logger.Warn("enqueue imap writeback failed, falling back to inline goroutine", "action", action, "err", err)
		}
	}
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		_ = s.runIMAPWriteback(bgCtx, userID, targets, action, destRemotePath)
	}()
}

func (s *Service) dispatchAppendSent(ctx context.Context, userID uuid.UUID, acc *Account, secret string, rawMIME []byte) {
	if len(rawMIME) == 0 {
		return
	}
	if s.writebackEnqueuer != nil {
		if err := s.writebackEnqueuer.EnqueueAppendSent(ctx, userID, acc.ID, "", rawMIME); err == nil {
			return
		} else if s.logger != nil {
			s.logger.Warn("enqueue append sent failed, falling back to inline goroutine", "account_id", acc.ID, "err", err)
		}
	}
	go s.appendToSentFolder(userID, acc, secret, rawMIME)
}

func (s *Service) BatchUpdateThreads(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID, action string) error {
	if len(threadIDs) == 0 {
		return nil
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}

	// Snapshot IMAP targets before mutating DB rows.
	imapTargets := s.snapshotThreadIMAPTargets(ctx, userID, threadIDs)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.BatchUpdateThreads: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var blobsToDelete []string
	var freedBytes int64

	moveMessagesAndRecompute := func(targetRole string) error {
		accRows, qErr := tx.Query(ctx, `
			SELECT DISTINCT account_id FROM threads WHERE user_id = $1 AND id = ANY($2)
		`, userID, threadIDs)
		if qErr != nil {
			return qErr
		}
		accIDs := make([]uuid.UUID, 0, 4)
		for accRows.Next() {
			var aid uuid.UUID
			if accRows.Scan(&aid) == nil {
				accIDs = append(accIDs, aid)
			}
		}
		accRows.Close()

		for _, aid := range accIDs {
			destFolderID := s.resolveTargetFolderIDTx(ctx, tx, userID, aid, targetRole)
			if destFolderID != uuid.Nil {
				if _, uErr := tx.Exec(ctx, `
					UPDATE messages
					SET folder_id = $1, imap_uid = NULL
					WHERE user_id = $2 AND thread_id = ANY($3) AND account_id = $4 AND is_draft = FALSE AND folder_id <> $1
				`, destFolderID, userID, threadIDs, aid); uErr != nil {
					return uErr
				}
			}
		}

		for _, tid := range threadIDs {
			if rErr := recomputeThreadTx(ctx, tx, tid); rErr != nil {
				return rErr
			}
		}
		if targetRole == "inbox" {
			_, uErr := tx.Exec(ctx, `UPDATE threads SET primary_role = 'inbox', snoozed_until = NULL, updated_at = now() WHERE user_id = $1 AND id = ANY($2)`, userID, threadIDs)
			return uErr
		}
		_, uErr := tx.Exec(ctx, `UPDATE threads SET primary_role = $3, updated_at = now() WHERE user_id = $1 AND id = ANY($2)`, userID, threadIDs, targetRole)
		return uErr
	}

	switch action {
	case "mark_read":
		_, err = tx.Exec(ctx, `UPDATE messages SET is_read = TRUE WHERE user_id = $1 AND thread_id = ANY($2)`, userID, threadIDs)
	case "mark_unread":
		_, err = tx.Exec(ctx, `UPDATE messages SET is_read = FALSE WHERE user_id = $1 AND thread_id = ANY($2)`, userID, threadIDs)
	case "star":
		_, err = tx.Exec(ctx, `UPDATE messages SET is_starred = TRUE WHERE user_id = $1 AND thread_id = ANY($2)`, userID, threadIDs)
	case "unstar":
		_, err = tx.Exec(ctx, `UPDATE messages SET is_starred = FALSE WHERE user_id = $1 AND thread_id = ANY($2)`, userID, threadIDs)
	case "archive", "trash", "spam", "inbox":
		err = moveMessagesAndRecompute(action)
	case "delete":
		blobsToDelete, freedBytes = s.snapshotThreadBlobsAndBytesTx(ctx, tx, userID, threadIDs)
		_, err = tx.Exec(ctx, `DELETE FROM threads WHERE user_id = $1 AND id = ANY($2)`, userID, threadIDs)
		if err == nil && freedBytes > 0 {
			_, err = tx.Exec(ctx, `
				UPDATE users
				SET storage_used_bytes = GREATEST(0, COALESCE(storage_used_bytes, 0) - $2)
				WHERE id = $1
			`, userID, freedBytes)
		}
	default:
		return fmt.Errorf("mail.BatchUpdateThreads: unsupported action %q", action)
	}
	if err != nil {
		return fmt.Errorf("mail.BatchUpdateThreads(%s): %w", action, err)
	}

	if action == "mark_read" || action == "mark_unread" || action == "star" || action == "unstar" {
		for _, tid := range threadIDs {
			if err := recomputeThreadTx(ctx, tx, tid); err != nil {
				return err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.BatchUpdateThreads: commit: %w", err)
	}

	if len(blobsToDelete) > 0 {
		s.deleteBlobKeys(blobsToDelete)
	}

	// 通过持久队列或回退协程异步将已读/星标/归档/移入回收站/垃圾邮件/彻底删除写回远端 IMAP
	if len(imapTargets) > 0 {
		s.dispatchIMAPWriteback(ctx, userID, action, imapTargets, "")
	}

	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": threadIDs,
			"action":     action,
		})
	}
	return nil
}

func (s *Service) syncFlagsBackToIMAP(userID uuid.UUID, threadIDs []uuid.UUID, action string) {
	targets := s.snapshotThreadIMAPTargets(context.Background(), userID, threadIDs)
	s.syncTargetsBackToIMAP(userID, targets, action)
}

func countNonEmptyRecipients(list []string) int {
	n := 0
	for _, r := range list {
		if strings.TrimSpace(r) != "" {
			n++
		}
	}
	return n
}

func (s *Service) effectiveMaxRecipients(ctx context.Context, userID uuid.UUID) int {
	if s.recipientLimitFn != nil {
		if n := s.recipientLimitFn(ctx, userID); n > 0 {
			return n
		}
	}
	if s.db != nil {
		var planLimit int
		err := s.db.QueryRow(ctx, `
			SELECT p.max_recipients_per_email
			FROM user_subscriptions us
			JOIN plans p ON p.id = us.plan_id
			WHERE us.user_id = $1
			  AND (us.status = 'active' OR (us.grace_period_end IS NOT NULL AND us.grace_period_end > now()))
			LIMIT 1
		`, userID).Scan(&planLimit)
		if err == nil && planLimit > 0 {
			return planLimit
		}
	}
	if s.defaultMaxRecipients > 0 {
		return s.defaultMaxRecipients
	}
	return defaultMaxRecipientsPerMail
}

func (s *Service) checkRecipientLimit(ctx context.Context, userID uuid.UUID, req SendRequest) error {
	total := countNonEmptyRecipients(req.To) + countNonEmptyRecipients(req.Cc) + countNonEmptyRecipients(req.Bcc)
	maxAllowed := s.effectiveMaxRecipients(ctx, userID)
	if total > maxAllowed {
		return fmt.Errorf("%w (%d > %d)", ErrTooManyRecipients, total, maxAllowed)
	}
	return nil
}

func (s *Service) checkOutboundSendAllowed(ctx context.Context, userID uuid.UUID, req SendRequest) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return err
	}
	recipientCount := countNonEmptyRecipients(req.To) + countNonEmptyRecipients(req.Cc) + countNonEmptyRecipients(req.Bcc)
	if s.outboundSendGuard != nil {
		if err := s.outboundSendGuard(ctx, userID, recipientCount); err != nil {
			return err
		}
	}
	return s.checkRecipientLimit(ctx, userID, req)
}

func (s *Service) deliverSMTPMessage(ctx context.Context, userID uuid.UUID, req SendRequest) (*Account, string, string, *SendResult, error) {
	acc, sec, err := s.GetAccountWithSecret(ctx, userID, req.AccountID)
	if err != nil {
		return nil, "", "", nil, err
	}
	if acc.IsManaged {
		if s.managedSendGuard != nil {
			if err := s.managedSendGuard(ctx, acc); err != nil {
				return nil, "", "", nil, err
			}
		}
	}
	fromEmail, err := resolveSendFromEmail(acc, req.FromAlias)
	if err != nil {
		return nil, "", "", nil, err
	}
	token, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return nil, "", "", nil, err
	}
	atts, err := s.loadOutgoingAttachments(ctx, userID, req.AttachmentIDs)
	if err != nil {
		return nil, "", "", nil, err
	}
	if len(req.ExtraAttachments) > 0 {
		atts = append(atts, req.ExtraAttachments...)
	}

	smtpCfg := SMTPConfig{
		Host:                acc.SMTPHost,
		Port:                acc.SMTPPort,
		Security:            acc.SMTPSecurity,
		AuthType:            acc.AuthType,
		Username:            acc.Username,
		Password:            token,
		AllowPrivateServers: s.allowPrivateServers,
	}
	if acc.IsManaged {
		if s.managedDialResolver == nil {
			return nil, "", "", nil, ErrManagedMailboxSuspended
		}
		ov, dErr := s.managedDialResolver(ctx, acc)
		if dErr != nil {
			return nil, "", "", nil, dErr
		}
		if ov == nil {
			return nil, "", "", nil, ErrManagedMailboxSuspended
		}
		smtpCfg.Host = ov.SMTPHost
		smtpCfg.Port = ov.SMTPPort
		smtpCfg.Security = ov.SMTPSecurity
		smtpCfg.TLSServerName = ov.SMTPTLSServerName
		smtpCfg.AllowPrivateServers = ov.AllowPrivate
	}

	res, err := SendViaSMTP(ctx, smtpCfg, OutgoingMessage{
		FromName:    acc.DisplayName,
		FromEmail:   fromEmail,
		To:          req.To,
		Cc:          req.Cc,
		Bcc:         req.Bcc,
		Subject:     req.Subject,
		BodyHTML:    req.BodyHTML,
		BodyText:    req.BodyText,
		InReplyTo:   req.InReplyTo,
		References:  req.References,
		Attachments: atts,
	})
	if err != nil {
		return nil, "", "", nil, err
	}
	return acc, fromEmail, token, res, nil
}

// deliverDeferredEmail performs unified outbound guard checks, SMTP delivery, contact collection,
// Sent APPEND, sync notification, and onEmailSent accounting for ExecuteUndoSend / ExecuteScheduledEmail
// without inserting a duplicate local Sent row (the caller finalizes its claimed message row in-place).
func (s *Service) deliverDeferredEmail(ctx context.Context, userID uuid.UUID, req SendRequest) (*SendResult, error) {
	if err := s.checkOutboundSendAllowed(ctx, userID, req); err != nil {
		return nil, err
	}
	acc, _, token, res, err := s.deliverSMTPMessage(ctx, userID, req)
	if err != nil {
		return nil, err
	}
	s.recordContactsFromSent(ctx, userID, acc.Email, req)
	if !acc.ServerSavesSent && len(res.RawMIME) > 0 {
		s.dispatchAppendSent(ctx, userID, acc, token, res.RawMIME)
	}
	if s.notifier != nil {
		_ = s.notifier.EnqueueSync(ctx, userID, acc.ID)
	}
	if s.onEmailSent != nil {
		s.onEmailSent(ctx, userID)
	}
	return res, nil
}

func (s *Service) persistInstantSentMessage(
	ctx context.Context,
	userID uuid.UUID,
	acc *Account,
	claimedDraftID uuid.UUID,
	req SendRequest,
	fromEmail string,
	res *SendResult,
) error {
	if s.db == nil || res == nil {
		return nil
	}

	cleanAlias := strings.ToLower(strings.TrimSpace(req.FromAlias))
	toAddrs := toAddressSliceFromStrings(req.To)
	ccAddrs := toAddressSliceFromStrings(req.Cc)
	bccAddrs := toAddressSliceFromStrings(req.Bcc)
	toJSON, _ := json.Marshal(toAddrs)
	ccJSON, _ := json.Marshal(ccAddrs)
	bccJSON, _ := json.Marshal(bccAddrs)
	cleanHTML := SanitizeEmailHTML(req.BodyHTML)
	if cleanHTML == "" && strings.TrimSpace(req.BodyText) != "" {
		cleanHTML = "<pre style=\"white-space:pre-wrap;font-family:inherit;margin:0\">" + htmlEscape(req.BodyText) + "</pre>"
	}
	snippet := buildSnippet(req.BodyText, cleanHTML)
	normReply, refs := normalizeOutgoingRefs(req.InReplyTo, req.References)
	searchBody := effectiveSearchBodyText(req.BodyText, cleanHTML)
	searchText := buildSearchText(req.Subject, Address{Name: acc.DisplayName, Email: fromEmail}, toAddrs, searchBody)
	attIDs := req.AttachmentIDs
	if attIDs == nil {
		attIDs = []uuid.UUID{}
	}

	// Case 1: DraftID was claimed into 'sending' prior to SMTP; update its latest compose fields and finalize in place.
	if claimedDraftID != uuid.Nil {
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return err
		}
		var oldThreadID uuid.UUID
		if qErr := tx.QueryRow(ctx, `SELECT thread_id FROM messages WHERE id = $1 AND user_id = $2 FOR UPDATE`, claimedDraftID, userID).Scan(&oldThreadID); qErr != nil {
			_ = tx.Rollback(ctx)
			if errors.Is(qErr, pgx.ErrNoRows) {
				claimedDraftID = uuid.Nil
			} else {
				return qErr
			}
		} else {
			targetThreadID := oldThreadID
			if replyTID, rErr := lookupExistingReplyThreadTx(ctx, tx, userID, acc.ID, normReply, refs); rErr == nil && replyTID != uuid.Nil {
				targetThreadID = replyTID
			}
			_, uErr := tx.Exec(ctx, `
				UPDATE messages
				SET account_id = $1, thread_id = $2,
				    from_name = $3, from_email = $4, from_alias = $5,
				    to_json = $6, cc_json = $7, bcc_json = $8,
				    in_reply_to = $9, references_ids = $10,
				    subject = $11, snippet = $12, body_text = $13, body_html_clean = $14, search_text = $15,
				    attachment_ids = $16
				WHERE id = $17 AND user_id = $18
			`,
				acc.ID, targetThreadID,
				acc.DisplayName, fromEmail, cleanAlias,
				toJSON, ccJSON, bccJSON,
				normReply, refs,
				req.Subject, snippet, req.BodyText, cleanHTML, searchText,
				attIDs,
				claimedDraftID, userID,
			)
			if uErr == nil && oldThreadID != targetThreadID {
				_ = cleanupOrRecomputeThreadTx(ctx, tx, userID, oldThreadID)
			}
			if uErr == nil && req.FollowupAt != nil && !req.FollowupAt.IsZero() && targetThreadID != uuid.Nil {
				_, uErr = tx.Exec(ctx, `
					UPDATE threads
					SET followup_at = $1, followup_triggered = FALSE, updated_at = now()
					WHERE id = $2 AND user_id = $3
				`, req.FollowupAt.UTC(), targetThreadID, userID)
			}
			if cErr := tx.Commit(ctx); cErr != nil {
				return cErr
			}
			if uErr != nil {
				return uErr
			}
			return s.finalizeDeferredSendSuccess(ctx, userID, acc.ID, targetThreadID, claimedDraftID, res, "sent")
		}
	}

	// Case 2: Instant 0s send without an existing draft row -> insert new Sent row + raw_blob_key + attachments.
	writtenBlobs := make([]string, 0, 2+len(req.ExtraAttachments))
	committed := false
	defer func() {
		if !committed {
			s.deleteBlobKeys(writtenBlobs)
		}
	}()

	var rawBlobKey *string
	var rawBlobSHA *string
	var rawSizeBytes int64
	if len(res.RawMIME) > 0 && s.blobs != nil {
		k, pErr := s.blobs.Put(userID.String(), "raw", res.RawMIME)
		if pErr != nil {
			if s.logger != nil {
				s.logger.Warn("mail.SendEmail: store sent raw mime failed after smtp delivery; persisting sent row without raw blob", "account_id", acc.ID, "err", pErr)
			}
		} else {
			writtenBlobs = append(writtenBlobs, k)
			rawBlobKey = &k
			sha := storage.SHA256Hex(res.RawMIME)
			rawBlobSHA = &sha
			rawSizeBytes = int64(len(res.RawMIME))
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	sentFolderID, err := s.ensureLocalFolderTx(ctx, tx, userID, acc.ID, "sent", "Sent", "Sent")
	if err != nil {
		return err
	}
	threadID, err := resolveOutgoingThreadTx(ctx, tx, userID, acc.ID, acc.DisplayName, fromEmail, req.Subject, snippet, normReply, refs, "sent")
	if err != nil {
		return err
	}

	var msgID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (
			user_id, account_id, thread_id, folder_id,
			rfc_message_id, in_reply_to, references_ids,
			from_name, from_email, from_alias, to_json, cc_json, bcc_json,
			subject, snippet, body_text, body_html_clean, search_text,
			raw_blob_key, raw_blob_sha256, raw_size_bytes, raw_stored_remotely,
			size_bytes, is_read, is_draft, send_status, attachment_ids, sent_at
		)
		VALUES (
			$1, $2, $3, $4,
			NULLIF($5, ''), $6, $7,
			$8, $9, $10, $11, $12, $13,
			$14, $15, $16, $17, $18,
			$19, $20, $21, FALSE,
			$21, TRUE, FALSE, 'sent', '{}', now()
		)
		RETURNING id
	`,
		userID, acc.ID, threadID, sentFolderID,
		res.RFCMessageID, normReply, refs,
		acc.DisplayName, fromEmail, cleanAlias, toJSON, ccJSON, bccJSON,
		req.Subject, snippet, req.BodyText, cleanHTML, searchText,
		rawBlobKey, rawBlobSHA, rawSizeBytes,
	).Scan(&msgID)
	if err != nil {
		return err
	}

	addedAttBytes, err := s.handoffUploadBlobsToAttachmentsTx(ctx, tx, userID, msgID, attIDs, req.ExtraAttachments, &writtenBlobs)
	if err != nil {
		return err
	}
	if totalDelta := rawSizeBytes + addedAttBytes; totalDelta > 0 {
		_, _ = tx.Exec(ctx, `UPDATE users SET storage_used_bytes = COALESCE(storage_used_bytes, 0) + $2 WHERE id = $1`, userID, totalDelta)
	}
	if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
		return err
	}
	if req.FollowupAt != nil && !req.FollowupAt.IsZero() && threadID != uuid.Nil {
		if _, err := tx.Exec(ctx, `
			UPDATE threads
			SET followup_at = $1, followup_triggered = FALSE, updated_at = now()
			WHERE id = $2 AND user_id = $3
		`, req.FollowupAt.UTC(), threadID, userID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	committed = true

	if req.FollowupAt != nil && !req.FollowupAt.IsZero() && threadID != uuid.Nil {
		_ = s.enqueueFollowupWakeupTask(ctx, userID, threadID, *req.FollowupAt)
	}

	res.MessageID = msgID
	res.ThreadID = threadID
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": []uuid.UUID{threadID},
			"message_id": msgID,
			"action":     "sent",
		})
	}
	return nil
}

func (s *Service) SendEmail(ctx context.Context, userID uuid.UUID, req SendRequest) (*SendResult, error) {
	if err := s.checkOutboundSendAllowed(ctx, userID, req); err != nil {
		return nil, err
	}

	var claimedDraftID uuid.UUID
	if s.db != nil && req.DraftID != nil && *req.DraftID != uuid.Nil {
		var prevUndo, prevSched string
		err := s.db.QueryRow(ctx, `
			WITH prev AS (
				SELECT id, COALESCE(undo_token, '') AS prev_undo, COALESCE(schedule_token, '') AS prev_sched
				FROM messages
				WHERE id = $1 AND user_id = $2 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
				FOR UPDATE
			)
			UPDATE messages m
			SET send_status = 'sending',
			    undo_token = NULL,
			    schedule_token = NULL,
			    sent_at = now()
			FROM prev
			WHERE m.id = prev.id AND m.user_id = $2
			RETURNING m.id, prev.prev_undo, prev.prev_sched
		`, *req.DraftID, userID).Scan(&claimedDraftID, &prevUndo, &prevSched)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDraftAlreadySending
		}
		if err != nil {
			return nil, fmt.Errorf("mail.SendEmail: lock draft: %w", err)
		}
		if prevUndo != "" {
			s.cancelUndoSendTaskByToken(ctx, prevUndo)
		}
		if prevSched != "" {
			s.cancelScheduledSendTask(ctx, prevSched, claimedDraftID)
		}
	}

	rollbackClaimedDraft := func(sendErr error) {
		if claimedDraftID == uuid.Nil || s.db == nil {
			return
		}
		errText := ""
		if sendErr != nil {
			errText = sendErr.Error()
		}
		_, _ = s.db.Exec(ctx, `
			UPDATE messages
			SET send_status = 'failed', send_error = NULLIF($1, ''), sent_at = now()
			WHERE id = $2 AND user_id = $3 AND is_draft = TRUE AND send_status = 'sending'
		`, errText, claimedDraftID, userID)
	}

	acc, fromEmail, token, res, err := s.deliverSMTPMessage(ctx, userID, req)
	if err != nil {
		rollbackClaimedDraft(err)
		return nil, err
	}

	if s.db != nil {
		if pErr := s.persistInstantSentMessage(ctx, userID, acc, claimedDraftID, req, fromEmail, res); pErr != nil && s.logger != nil {
			s.logger.Warn("persist local sent message failed after smtp delivery", "account_id", acc.ID, "err", pErr)
		}
	}

	s.recordContactsFromSent(ctx, userID, acc.Email, req)

	// 若服务端不会自动保存已发送，则通过持久队列或回退协程 IMAP APPEND 写入 Sent 文件夹
	if !acc.ServerSavesSent && len(res.RawMIME) > 0 {
		s.dispatchAppendSent(ctx, userID, acc, token, res.RawMIME)
	}
	if s.notifier != nil {
		_ = s.notifier.EnqueueSync(ctx, userID, acc.ID)
	}
	if s.onEmailSent != nil {
		s.onEmailSent(ctx, userID)
	}
	return res, nil
}

func (s *Service) appendToSentFolder(userID uuid.UUID, acc *Account, secret string, rawMIME []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := s.appendToSentFolderSync(ctx, userID, acc, secret, "", rawMIME); err != nil && s.logger != nil {
		s.logger.Warn("append Sent failed", "account", acc.Email, "err", err)
	}
}

func (s *Service) OpenAttachment(ctx context.Context, userID, attachmentID uuid.UUID) (*AttachmentMeta, io.ReadCloser, error) {
	var meta AttachmentMeta
	var blobKey string
	var partSpec string
	var cachedUntil *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT id, message_id, filename, content_type, size_bytes, COALESCE(content_id, ''), is_inline,
		       COALESCE(blob_key, ''), COALESCE(stored_remotely, FALSE), COALESCE(imap_part_spec, ''), cached_until
		FROM attachments
		WHERE id = $1 AND user_id = $2
	`, attachmentID, userID).Scan(
		&meta.ID, &meta.MessageID, &meta.Filename, &meta.ContentType,
		&meta.SizeBytes, &meta.ContentID, &meta.IsInline,
		&blobKey, &meta.StoredRemotely, &partSpec, &cachedUntil,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("mail.OpenAttachment(%s): %w", attachmentID, err)
	}

	if blobKey != "" && (!meta.StoredRemotely || cachedUntil == nil || time.Now().UTC().Before(*cachedUntil)) {
		rc, openErr := s.blobs.Open(blobKey)
		if openErr == nil {
			if meta.StoredRemotely && s.opsSvc != nil {
				s.opsSvc.RecordStorageOnDemandFetch("hit_cache")
			}
			return &meta, rc, nil
		}
		if !meta.StoredRemotely {
			return nil, nil, openErr
		}
	}

	if meta.StoredRemotely {
		rc, fetchErr := s.fetchAttachmentOnDemand(ctx, userID, meta.ID, meta.MessageID, partSpec, meta.Filename, meta.ContentID, meta.SizeBytes)
		if fetchErr != nil {
			return nil, nil, fetchErr
		}
		return &meta, rc, nil
	}
	return nil, nil, ErrNotFound
}

func (s *Service) GetUnreadSummary(ctx context.Context, userID uuid.UUID, scope string) (*UnreadSummary, error) {
	summary := &UnreadSummary{
		ByAccount:   make(map[string]int),
		ByRole:      make(map[string]int),
		TotalByRole: make(map[string]int),
	}

	rows, err := s.db.Query(ctx, `
		SELECT account_id::text, COUNT(*)::int
		FROM threads
		WHERE user_id = $1 AND primary_role = 'inbox'
		  AND COALESCE(screener_status, 'approved') = 'approved'
		  AND unread_count > 0
		  AND (snoozed_until IS NULL OR snoozed_until <= now())
		GROUP BY account_id
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.GetUnreadSummary(account): %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var accID string
		var cnt int
		if err := rows.Scan(&accID, &cnt); err != nil {
			return nil, err
		}
		summary.ByAccount[accID] = cnt
		summary.TotalInbox += cnt
	}

	whereClause := "user_id = $1"
	args := []any{userID}
	if scope != "" && scope != "all" {
		accID, err := uuid.Parse(scope)
		if err != nil {
			return nil, fmt.Errorf("mail.GetUnreadSummary: invalid scope %q", scope)
		}
		whereClause += " AND account_id = $2"
		args = append(args, accID)
	}

	var (
		inboxUnread, spamUnread                                                 int
		inboxTotal, sentTotal, draftsTotal, archiveTotal, spamTotal, trashTotal int
		snoozedTotal, starredTotal                                              int
		awaitingCount, followupDueCount, screenerCount                          int
	)
	err = s.db.QueryRow(ctx, fmt.Sprintf(`
		SELECT
			COUNT(*) FILTER (WHERE primary_role = 'inbox' AND COALESCE(screener_status, 'approved') = 'approved' AND unread_count > 0 AND (snoozed_until IS NULL OR snoozed_until <= now()))::int,
			COUNT(*) FILTER (WHERE primary_role = 'spam' AND unread_count > 0)::int,
			COUNT(*) FILTER (WHERE primary_role = 'inbox' AND COALESCE(screener_status, 'approved') = 'approved' AND (snoozed_until IS NULL OR snoozed_until <= now()))::int,
			COUNT(*) FILTER (WHERE primary_role = 'sent')::int,
			COUNT(*) FILTER (WHERE primary_role = 'drafts')::int,
			COUNT(*) FILTER (WHERE primary_role = 'archive')::int,
			COUNT(*) FILTER (WHERE primary_role = 'spam')::int,
			COUNT(*) FILTER (WHERE primary_role = 'trash')::int,
			COUNT(*) FILTER (WHERE snoozed_until IS NOT NULL AND snoozed_until > now())::int,
			COUNT(*) FILTER (WHERE is_starred = TRUE AND primary_role != 'trash')::int,
			COUNT(*) FILTER (WHERE followup_at IS NOT NULL AND primary_role NOT IN ('trash', 'spam'))::int,
			COUNT(*) FILTER (WHERE followup_at IS NOT NULL AND (COALESCE(followup_triggered, FALSE) = TRUE OR followup_at <= now()) AND primary_role NOT IN ('trash', 'spam'))::int,
			COUNT(*) FILTER (WHERE screener_status = 'pending' AND primary_role NOT IN ('trash', 'spam'))::int
		FROM threads
		WHERE %s
	`, whereClause), args...).Scan(
		&inboxUnread, &spamUnread,
		&inboxTotal, &sentTotal, &draftsTotal, &archiveTotal, &spamTotal, &trashTotal,
		&snoozedTotal, &starredTotal,
		&awaitingCount, &followupDueCount, &screenerCount,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.GetUnreadSummary(roles): %w", err)
	}

	summary.ByRole["inbox"] = inboxUnread
	summary.ByRole["spam"] = spamUnread
	summary.ByRole["awaiting"] = followupDueCount
	summary.ByRole["screener"] = screenerCount
	summary.TotalByRole["inbox"] = inboxTotal
	summary.TotalByRole["sent"] = sentTotal
	summary.TotalByRole["drafts"] = draftsTotal
	summary.TotalByRole["archive"] = archiveTotal
	summary.TotalByRole["spam"] = spamTotal
	summary.TotalByRole["trash"] = trashTotal
	summary.TotalByRole["snoozed"] = snoozedTotal
	summary.TotalByRole["starred"] = starredTotal
	summary.TotalByRole["awaiting"] = awaitingCount
	summary.TotalByRole["screener"] = screenerCount
	summary.AwaitingCount = awaitingCount
	summary.FollowupDueCount = followupDueCount
	summary.ScreenerCount = screenerCount
	return summary, nil
}

func (s *Service) ListLabels(ctx context.Context, userID uuid.UUID) ([]Label, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, color_hex, COALESCE(imap_keyword, '')
		FROM labels
		WHERE user_id = $1
		ORDER BY name ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListLabels: %w", err)
	}
	defer rows.Close()
	out := make([]Label, 0)
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.Name, &l.ColorHex, &l.IMAPKeyword); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Service) CreateLabel(ctx context.Context, userID uuid.UUID, name, colorHex string) (*Label, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("mail.CreateLabel: name is required")
	}
	if colorHex == "" {
		colorHex = "#64748b"
	}
	var l Label
	err := s.db.QueryRow(ctx, `
		INSERT INTO labels (user_id, name, color_hex)
		VALUES ($1, $2, $3)
		RETURNING id, name, color_hex, COALESCE(imap_keyword, '')
	`, userID, name, colorHex).Scan(&l.ID, &l.Name, &l.ColorHex, &l.IMAPKeyword)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateLabel(%q): %w", name, err)
	}
	return &l, nil
}

func (s *Service) DeleteLabel(ctx context.Context, userID, labelID uuid.UUID) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `DELETE FROM labels WHERE id = $1 AND user_id = $2`, labelID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteLabel(%s): %w", labelID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
