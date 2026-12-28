package mail

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"bryfo/internal/dbx"
	"bryfo/internal/netguard"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrManagedMailboxReleaseRequired = errors.New("managed mailbox must be deleted through dedicated release endpoint")
	ErrManagedAccountConflict        = errors.New("email address belongs to a managed mailbox")
	ErrManagedAccountFieldReadOnly   = errors.New("field is read-only on managed mail accounts")
	ErrManagedMailboxSuspended       = errors.New("managed mailbox is suspended or unavailable")
)

type ManagedSendDisabledError struct {
	Reasons []string
}

func (e *ManagedSendDisabledError) Error() string {
	return "managed mailbox outbound sending is disabled"
}

type ManagedDialOverride struct {
	IMAPHost          string
	IMAPPort          int
	IMAPSecurity      string
	IMAPTLSServerName string
	SMTPHost          string
	SMTPPort          int
	SMTPSecurity      string
	SMTPTLSServerName string
	AllowPrivate      bool
}

type ManagedAccountCreateInput struct {
	UserID       uuid.UUID
	Email        string
	DisplayName  string
	ColorHex     string
	IMAPHost     string
	IMAPPort     int
	IMAPSecurity string
	SMTPHost     string
	SMTPPort     int
	SMTPSecurity string
	Username     string
	Password     string
}

// SetManagedHooks registers callbacks provided by internal/mailserver without creating a package cycle.
func (s *Service) SetManagedHooks(
	dialResolver func(ctx context.Context, acc *Account) (*ManagedDialOverride, error),
	sendGuard func(ctx context.Context, acc *Account) error,
	resumeCheck func(ctx context.Context, acc *Account) error,
	enricher func(ctx context.Context, userID uuid.UUID, accounts []Account),
) {
	s.managedDialResolver = dialResolver
	s.managedSendGuard = sendGuard
	s.managedResumeCheck = resumeCheck
	s.managedEnricher = enricher
}

// DialAccountIMAP connects to an account's IMAP server, resolving trusted internal endpoints
// exclusively for verified managed_mailboxes while keeping custom accounts under strict netguard.
func (s *Service) DialAccountIMAP(ctx context.Context, acc *Account, secret string, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	if acc == nil {
		return nil, fmt.Errorf("mail.DialAccountIMAP: nil account")
	}
	host := acc.IMAPHost
	port := acc.IMAPPort
	security := acc.IMAPSecurity
	allowPrivate := s.allowPrivateServers
	tlsServerName := ""

	if acc.IsManaged {
		if s.managedDialResolver == nil {
			return nil, ErrManagedMailboxSuspended
		}
		ov, err := s.managedDialResolver(ctx, acc)
		if err != nil {
			return nil, err
		}
		if ov == nil {
			return nil, ErrManagedMailboxSuspended
		}
		host = ov.IMAPHost
		port = ov.IMAPPort
		security = ov.IMAPSecurity
		allowPrivate = ov.AllowPrivate
		tlsServerName = ov.IMAPTLSServerName
	}

	return s.dialIMAPInternal(host, port, security, acc.AuthType, acc.Username, secret, allowPrivate, tlsServerName, handler)
}

func (s *Service) dialIMAPInternal(
	host string,
	port int,
	security, authType, username, secret string,
	allowPrivate bool,
	tlsServerName string,
	handler *imapclient.UnilateralDataHandler,
) (*imapclient.Client, error) {
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer dialCancel()

	if err := netguard.ValidateHostPort(dialCtx, host, port, allowPrivate); err != nil {
		return nil, fmt.Errorf("imap dial blocked %s:%d: %w", host, port, err)
	}

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	safeDial := netguard.NewSafeDialContext(15*time.Second, allowPrivate)
	rawConn, err := safeDial(dialCtx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("imap dial %s: %w", addr, err)
	}

	sni := strings.TrimSpace(tlsServerName)
	if sni == "" {
		sni = host
	}
	tlsCfg := &tls.Config{
		ServerName: sni,
		MinVersion: tls.VersionTLS12,
	}
	opts := &imapclient.Options{
		TLSConfig:             tlsCfg,
		UnilateralDataHandler: handler,
	}

	var c *imapclient.Client
	if security == "starttls" {
		c, err = imapclient.NewStartTLS(rawConn, opts)
		if err != nil {
			return nil, fmt.Errorf("imap starttls %s: %w", addr, err)
		}
	} else {
		tlsCfg.NextProtos = []string{"imap"}
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(dialCtx); err != nil {
			_ = rawConn.Close()
			return nil, fmt.Errorf("imap tls %s: %w", addr, err)
		}
		c = imapclient.New(tlsConn, opts)
	}

	done := make(chan error, 1)
	go func() {
		if err := c.WaitGreeting(); err != nil {
			done <- fmt.Errorf("imap greeting %s: %w", addr, err)
			return
		}
		if authType == "xoauth2_google" || authType == "xoauth2_microsoft" {
			if err := c.Authenticate(NewXOAUTH2Client(username, secret)); err != nil {
				done <- fmt.Errorf("imap xoauth2 %s: %w", username, err)
				return
			}
		} else {
			if err := c.Login(username, secret).Wait(); err != nil {
				done <- fmt.Errorf("imap login %s: %w", username, err)
				return
			}
		}
		if c.Caps().Has(imap.CapID) {
			_, _ = c.ID(&imap.IDData{
				Name:       "Bryfo",
				Version:    "0.4.0",
				Vendor:     "Bryfo",
				SupportURL: "https://bryfo.com",
			}).Wait()
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			_ = c.Close()
			return nil, err
		}
		return c, nil
	case <-time.After(20 * time.Second):
		_ = c.Close()
		return nil, fmt.Errorf("imap handshake/login timeout after 20s for %s", addr)
	}
}

// CreateManagedAccountTx inserts a backing is_managed=true mail_accounts row within caller's pgx transaction.
func (s *Service) CreateManagedAccountTx(ctx context.Context, tx pgx.Tx, in ManagedAccountCreateInput) (*Account, error) {
	return s.CreateManagedAccountWithTx(ctx, dbx.WrapPGTx(tx), in)
}

// CreateManagedAccountWithTx inserts a backing is_managed=true mail_accounts row within caller's dbx transaction.
func (s *Service) CreateManagedAccountWithTx(ctx context.Context, tx dbx.Tx, in ManagedAccountCreateInput) (*Account, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = email
	}
	colorHex := strings.TrimSpace(in.ColorHex)
	if colorHex == "" {
		colorHex = "#6366f1"
	}

	secretBytes, err := json.Marshal(AccountSecret{Password: in.Password})
	if err != nil {
		return nil, fmt.Errorf("mail.CreateManagedAccountTx: marshal secret: %w", err)
	}
	keyVer, secretEnc, err := s.keyring.Encrypt(secretBytes)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateManagedAccountTx: encrypt secret: %w", err)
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
		VALUES ($1,$2,$3,$4,'managed','password',$5,$6,$7,$8,$9,$10,$11,$12,$13,FALSE,$14,'idle',TRUE,$15,$15)
		RETURNING id, user_id, email, display_name, provider_preset, auth_type,
		          imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
		          username, server_saves_sent, color_hex, sync_status, last_error, last_sync_at, created_at,
		          signature_html, signature_text, send_as_aliases, undo_send_seconds, is_managed
	`, uuid.New(), in.UserID, email, displayName,
		in.IMAPHost, in.IMAPPort, in.IMAPSecurity,
		in.SMTPHost, in.SMTPPort, in.SMTPSecurity,
		in.Username, keyVer, secretEnc, colorHex, now,
	).Scan(
		&acc.ID, &acc.UserID, &acc.Email, &acc.DisplayName, &acc.ProviderPreset, &acc.AuthType,
		&acc.IMAPHost, &acc.IMAPPort, &acc.IMAPSecurity, &acc.SMTPHost, &acc.SMTPPort, &acc.SMTPSecurity,
		&acc.Username, &acc.ServerSavesSent, &acc.ColorHex, &acc.SyncStatus, &acc.LastError, &acc.LastSyncAt, &acc.CreatedAt,
		&acc.SignatureHTML, &acc.SignatureText, &aliasesRaw, &acc.UndoSendSeconds, &acc.IsManaged,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateManagedAccountTx: insert: %w", err)
	}
	acc.SendAsAliases = decodeStringSliceJSON(aliasesRaw)
	return &acc, nil
}

// NotifyManagedAccountReady starts IDLE watch, initial sync, and welcome credit check after commit.
func (s *Service) NotifyManagedAccountReady(ctx context.Context, acc Account) {
	s.notifyFirstAccountConnectedIfNeeded(ctx, acc.UserID)
	s.publishIDLEControl(ctx, "watch", acc.UserID, acc.ID)
	if s.onAdded != nil {
		s.onAdded(acc)
	}
	if s.notifier != nil {
		_ = s.notifier.EnqueueSync(ctx, acc.UserID, acc.ID)
	}
}

// SetManagedAccountSyncStatus updates a managed account's local sync_status and IDLE watch state.
func (s *Service) SetManagedAccountSyncStatus(ctx context.Context, userID, accountID uuid.UUID, syncStatus string, stopIDLE bool) error {
	if s.db == nil {
		return nil
	}
	_, err := s.db.Exec(ctx, `
		UPDATE mail_accounts
		SET sync_status = $1, updated_at = $2
		WHERE id = $3 AND user_id = $4 AND is_managed = TRUE
	`, syncStatus, dbx.NowUTC(), accountID, userID)
	if err != nil {
		return err
	}
	if stopIDLE {
		s.publishIDLEControl(ctx, "stop", userID, accountID)
		if s.onRemove != nil {
			s.onRemove(accountID)
		}
	} else {
		s.publishIDLEControl(ctx, "watch", userID, accountID)
		if acc, _, gErr := s.GetAccountWithSecret(ctx, userID, accountID); gErr == nil && acc != nil && s.onAdded != nil {
			s.onAdded(*acc)
		}
	}
	return nil
}

// DeleteManagedAccountLocal removes a managed mail_account and its cached blobs after release is approved.
func (s *Service) DeleteManagedAccountLocal(ctx context.Context, userID, accountID uuid.UUID) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.DeleteManagedAccountLocal(%s): begin tx: %w", accountID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	blobKeys, freedBytes := s.snapshotAccountBlobsAndBytesTx(ctx, tx, userID, accountID)
	tag, err := tx.Exec(ctx, `DELETE FROM mail_accounts WHERE id = $1 AND user_id = $2`, accountID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteManagedAccountLocal(%s): %w", accountID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if freedBytes > 0 {
		_ = deductUserStorageTx(ctx, tx, userID, freedBytes)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.DeleteManagedAccountLocal(%s): commit: %w", accountID, err)
	}

	s.deleteBlobKeys(blobKeys)
	s.publishIDLEControl(ctx, "stop", userID, accountID)
	if s.onRemove != nil {
		s.onRemove(accountID)
	}
	return nil
}

func checkManagedAddressConflictTx(ctx context.Context, tx dbx.Tx, userID uuid.UUID, email string) error {
	var conflict bool
	var err error
	if tx.Dialect().IsSQLite() {
		err = tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM mail_accounts WHERE user_id = $1 AND LOWER(email) = LOWER($2) AND is_managed = TRUE
			)
		`, userID, email).Scan(&conflict)
	} else {
		err = tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM mail_accounts WHERE user_id = $1 AND LOWER(email) = LOWER($2) AND is_managed = TRUE
				UNION ALL
				SELECT 1 FROM managed_mailboxes
				WHERE user_id = $1 AND LOWER(email) = LOWER($2)
				  AND status IN ('provisioning', 'active', 'suspended', 'deleting', 'failed')
			)
		`, userID, email).Scan(&conflict)
	}
	if err != nil {
		return err
	}
	if conflict {
		return ErrManagedAccountConflict
	}
	return nil
}
