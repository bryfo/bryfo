package mail

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/dbx"
	"bryfo/internal/netguard"
	"bryfo/internal/privacy"

	"github.com/google/uuid"
)

type ExportScope string

const (
	ExportScopeFull       ExportScope = "full"
	ExportScopeConfigOnly ExportScope = "config_only"

	migrationBundleVersion    = 1
	maxMigrationJSONEntrySize = int64(64 << 20) // 64 MiB cap for bundle/metadata JSON entries
	maxMigrationVaultSize     = int64(16 << 20) // 16 MiB cap for encrypted vault envelope

	// Upper bounds enforced on bryfo_bundle.json collections during restore.
	maxRestoreAccounts    = 100
	maxRestoreLabels      = 500
	maxRestoreRules       = 500
	maxRestoreTemplates   = 500
	maxRestoreContacts    = 10000
	maxRestoreNotes       = 5000
	maxRestoreSenderLists = 10000
)

type MigrationExportOptions struct {
	Scope              ExportScope
	IncludeCredentials bool
	Passphrase         string // must be >= 12 runes when IncludeCredentials is true
}

type MigrationRestoreOptions struct {
	RestoreConfig   bool
	RestoreMail     bool
	Passphrase      string
	SkipCredentials bool
	MaxMessages     int   // default 2000; local mode caller can pass 50000
	MaxArchiveBytes int64 // default 256<<20; local mode caller can pass 2<<30
	// AllowPrivateAI permits private/loopback BYOK base URLs ONLY when explicitly enabled
	// (e.g. local mode with AI_ALLOW_PRIVATE_ENDPOINTS=true). Must stay false in cloud and self_hosted.
	AllowPrivateAI bool
}

type MigrationRestoreSummary struct {
	Scope                       string   `json:"scope"`
	AccountsCreated             int      `json:"accounts_created"`
	AccountsUpdated             int      `json:"accounts_updated"`
	AccountsCredentialsRestored int      `json:"accounts_credentials_restored"`
	AuthRequiredAccounts        []string `json:"auth_required_accounts"`
	LabelsRestored              int      `json:"labels_restored"`
	RulesRestored               int      `json:"rules_restored"`
	TemplatesRestored           int      `json:"templates_restored"`
	ContactsRestored            int      `json:"contacts_restored"`
	TrustedSendersRestored      int      `json:"trusted_senders_restored"`
	ScreenerSendersRestored     int      `json:"screener_senders_restored"`
	UnsubscribedRestored        int      `json:"unsubscribed_restored"`
	NotesRestored               int      `json:"notes_restored"`
	PrivacyRestored             bool     `json:"privacy_restored"`
	AIConfigRestored            bool     `json:"ai_config_restored"`
	AIKeyRestored               bool     `json:"ai_key_restored"`
	AliasKeyRestored            bool     `json:"alias_key_restored"`
	HasCredentialsVault         bool     `json:"has_credentials_vault"`
	CredentialsUnlocked         bool     `json:"credentials_unlocked"`
	MessagesImported            int      `json:"messages_imported"`
	MessagesSkipped             int      `json:"messages_skipped"`
	MessagesFailed              int      `json:"messages_failed"`
	OmittedRemoteAttachments    int      `json:"omitted_remote_attachments"`
	Warnings                    []string `json:"warnings,omitempty"`
}

// PreparedMigrationExport holds all preflighted metadata and encrypted vault envelope so HTTP
// handlers can fail with proper JSON error status codes before sending HTTP 200 ZIP bytes.
type PreparedMigrationExport struct {
	svc                               *Service
	userID                            uuid.UUID
	scope                             ExportScope
	nowUTC                            time.Time
	bundle                            *migrationBundle
	vaultEnv                          *MigrationVaultEnvelope
	accounts                          []Account
	folders                           []Folder
	labels                            []Label
	legacyContacts                    []Contact
	EstimatedOmittedRemoteAttachments int
}

type migrationBundle struct {
	BundleVersion       int                           `json:"bundle_version"`
	Scope               ExportScope                   `json:"scope"`
	ExportedAt          time.Time                     `json:"exported_at"`
	User                *migrationUserPrefs           `json:"user,omitempty"`
	Accounts            []migrationAccount            `json:"accounts"`
	Labels              []migrationLabel              `json:"labels"`
	Rules               []migrationRule               `json:"rules"`
	Templates           []migrationTemplate           `json:"templates"`
	Contacts            []migrationContact            `json:"contacts"`
	TrustedSenders      []migrationTrustedSender      `json:"trusted_senders"`
	ScreenerSenders     []migrationScreenerSender     `json:"screener_senders"`
	UnsubscribedSenders []migrationUnsubscribedSender `json:"unsubscribed_senders"`
	Privacy             *migrationPrivacyConfig       `json:"privacy,omitempty"`
	AIConfig            *migrationAIConfig            `json:"ai_config,omitempty"`
	Notes               []migrationNote               `json:"notes"`
}

type migrationUserPrefs struct {
	DisplayName     string          `json:"display_name"`
	ScreenerEnabled bool            `json:"screener_enabled"`
	SettingsJSON    json.RawMessage `json:"settings_json"`
}

type migrationAccount struct {
	ID              uuid.UUID       `json:"id"`
	Email           string          `json:"email"`
	DisplayName     string          `json:"display_name"`
	ProviderPreset  string          `json:"provider_preset"`
	AuthType        string          `json:"auth_type"`
	IMAPHost        string          `json:"imap_host"`
	IMAPPort        int             `json:"imap_port"`
	IMAPSecurity    string          `json:"imap_security"`
	SMTPHost        string          `json:"smtp_host"`
	SMTPPort        int             `json:"smtp_port"`
	SMTPSecurity    string          `json:"smtp_security"`
	Username        string          `json:"username"`
	ServerSavesSent bool            `json:"server_saves_sent"`
	ColorHex        string          `json:"color_hex"`
	SignatureHTML   string          `json:"signature_html"`
	SignatureText   string          `json:"signature_text"`
	SendAsAliases   json.RawMessage `json:"send_as_aliases"`
	UndoSendSeconds int             `json:"undo_send_seconds"`
}

type migrationLabel struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	ColorHex    string    `json:"color_hex"`
	IMAPKeyword string    `json:"imap_keyword,omitempty"`
}

type migrationRule struct {
	Name       string          `json:"name"`
	Priority   int             `json:"priority"`
	Enabled    bool            `json:"enabled"`
	MatchMode  string          `json:"match_mode"`
	Conditions json.RawMessage `json:"conditions"`
	Actions    json.RawMessage `json:"actions"`
}

type migrationTemplate struct {
	Name     string `json:"name"`
	Subject  string `json:"subject"`
	BodyHTML string `json:"body_html"`
}

type migrationContact struct {
	Email            string     `json:"email"`
	DisplayName      string     `json:"display_name"`
	InteractionCount int        `json:"interaction_count"`
	LastContactedAt  *time.Time `json:"last_contacted_at,omitempty"`
	Notes            string     `json:"notes"`
}

type migrationTrustedSender struct {
	SenderPattern string `json:"sender_pattern"`
}

type migrationScreenerSender struct {
	SenderMatch string `json:"sender_match"`
	Decision    string `json:"decision"`
	DisplayName string `json:"display_name"`
	SampleSubj  string `json:"sample_subj"`
}

type migrationUnsubscribedSender struct {
	SenderEmail    string    `json:"sender_email"`
	Method         string    `json:"method"`
	UnsubscribedAt time.Time `json:"unsubscribed_at"`
}

type migrationPrivacyConfig struct {
	Enabled         bool            `json:"enabled"`
	Mode            string          `json:"mode"`
	AllowlistJSON   json.RawMessage `json:"allowlist_json"`
	CustomRulesJSON json.RawMessage `json:"custom_rules_json"`
}

type migrationAIConfig struct {
	Mode                string `json:"mode"`
	SiteChatModel       string `json:"site_chat_model"`
	ByokBaseURL         string `json:"byok_base_url"`
	ByokChatModel       string `json:"byok_chat_model"`
	ByokClassifyModel   string `json:"byok_classify_model"`
	ByokUserAgent       string `json:"byok_user_agent"`
	WritingStyleEnabled bool   `json:"writing_style_enabled"`
	WritingStyleProfile string `json:"writing_style_profile"`
	AutoPredraftEnabled bool   `json:"auto_predraft_enabled"`
	DigestEnabled       bool   `json:"digest_enabled"`
}

type migrationNote struct {
	AccountEmail string `json:"account_email"`
	ThreadKey    string `json:"thread_key"`
	Content      string `json:"content"`
	Color        string `json:"color"`
	IsPinned     bool   `json:"is_pinned"`
}

type migrationMsgMeta struct {
	ID             uuid.UUID      `json:"id"`
	AccountID      uuid.UUID      `json:"account_id"`
	AccountEmail   string         `json:"account_email"`
	ThreadID       uuid.UUID      `json:"thread_id"`
	ThreadKey      string         `json:"thread_key"`
	FolderPath     string         `json:"folder_path"`
	FolderRole     string         `json:"folder_role"`
	RFCMessageID   string         `json:"rfc_message_id,omitempty"`
	FromName       string         `json:"from_name,omitempty"`
	FromEmail      string         `json:"from_email,omitempty"`
	To             []Address      `json:"to,omitempty"`
	Cc             []Address      `json:"cc,omitempty"`
	Subject        string         `json:"subject"`
	IsRead         bool           `json:"is_read"`
	IsStarred      bool           `json:"is_starred"`
	IsDraft        bool           `json:"is_draft"`
	SentAt         time.Time      `json:"sent_at"`
	Calendar       *CalendarEvent `json:"calendar_event,omitempty"`
	LabelNames     []string       `json:"label_names,omitempty"`
	AICategory     string         `json:"ai_category,omitempty"`
	SnoozedUntil   *time.Time     `json:"snoozed_until,omitempty"`
	ScreenerStatus string         `json:"screener_status,omitempty"`
}

func normalizeJSONObject(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trimmed)
}

func normalizeJSONArray(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(trimmed)
}

func (s *Service) ExportUserMigrationArchive(ctx context.Context, userID uuid.UUID, w io.Writer, opts MigrationExportOptions) error {
	prepared, err := s.PrepareUserMigrationExport(ctx, userID, opts)
	if err != nil {
		return err
	}
	_, err = prepared.WriteTo(ctx, w)
	return err
}

func (s *Service) PrepareUserMigrationExport(ctx context.Context, userID uuid.UUID, opts MigrationExportOptions) (*PreparedMigrationExport, error) {
	if s.db == nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: db unavailable")
	}
	scope := opts.Scope
	if scope == "" {
		scope = ExportScopeFull
	}
	if scope != ExportScopeFull && scope != ExportScopeConfigOnly {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: unsupported scope %q", scope)
	}
	// Validate passphrase BEFORE writing any ZIP headers/bytes so HTTP callers can return 400 cleanly.
	if opts.IncludeCredentials {
		if err := ValidateMigrationPassphrase(opts.Passphrase); err != nil {
			return nil, err
		}
	}

	nowUTC := dbx.NowUTC()
	bundle := &migrationBundle{
		BundleVersion:       migrationBundleVersion,
		Scope:               scope,
		ExportedAt:          nowUTC,
		Accounts:            []migrationAccount{},
		Labels:              []migrationLabel{},
		Rules:               []migrationRule{},
		Templates:           []migrationTemplate{},
		Contacts:            []migrationContact{},
		TrustedSenders:      []migrationTrustedSender{},
		ScreenerSenders:     []migrationScreenerSender{},
		UnsubscribedSenders: []migrationUnsubscribedSender{},
		Notes:               []migrationNote{},
	}

	// 1. User preferences
	var up migrationUserPrefs
	var settingsRaw json.RawMessage
	if err := s.db.QueryRow(ctx, `
		SELECT display_name, screener_enabled, settings_json
		FROM users
		WHERE id = $1
	`, userID).Scan(&up.DisplayName, &up.ScreenerEnabled, &settingsRaw); err == nil {
		up.SettingsJSON = normalizeJSONObject(settingsRaw)
		bundle.User = &up
	} else if !dbx.IsNoRows(err) {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query user: %w", err)
	}

	// 2. Mail accounts (redacted config shells; NEVER export secret_enc into bryfo_bundle.json)
	vaultAccounts := make([]MigrationVaultAccount, 0)
	accRows, err := s.db.Query(ctx, `
		SELECT id, email, display_name, provider_preset, auth_type,
		       imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
		       username, server_saves_sent, color_hex, signature_html, signature_text,
		       send_as_aliases, undo_send_seconds, secret_key_version, secret_enc
		FROM mail_accounts
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query accounts: %w", err)
	}
	defer accRows.Close()
	for accRows.Next() {
		var (
			ma         migrationAccount
			aliasesRaw json.RawMessage
			secretVer  int
			secretEnc  []byte
		)
		if err := accRows.Scan(
			&ma.ID, &ma.Email, &ma.DisplayName, &ma.ProviderPreset, &ma.AuthType,
			&ma.IMAPHost, &ma.IMAPPort, &ma.IMAPSecurity, &ma.SMTPHost, &ma.SMTPPort, &ma.SMTPSecurity,
			&ma.Username, &ma.ServerSavesSent, &ma.ColorHex, &ma.SignatureHTML, &ma.SignatureText,
			&aliasesRaw, &ma.UndoSendSeconds, &secretVer, &secretEnc,
		); err != nil {
			return nil, err
		}
		ma.SendAsAliases = normalizeJSONArray(aliasesRaw)
		bundle.Accounts = append(bundle.Accounts, ma)

		if opts.IncludeCredentials && s.keyring != nil && len(secretEnc) > 0 && secretVer > 0 {
			if dec, dErr := s.keyring.Decrypt(secretVer, secretEnc); dErr == nil && json.Valid(dec) {
				trimmed := bytes.TrimSpace(dec)
				if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("{}")) {
					vaultAccounts = append(vaultAccounts, MigrationVaultAccount{
						Email:      ma.Email,
						AuthType:   ma.AuthType,
						SecretJSON: json.RawMessage(append([]byte(nil), trimmed...)),
					})
				}
				clear(dec)
			}
		}
	}
	if err := accRows.Err(); err != nil {
		return nil, err
	}

	// 3. Labels
	labelNameByID := make(map[string]string)
	lblRows, err := s.db.Query(ctx, `
		SELECT id, name, color_hex, COALESCE(imap_keyword, '')
		FROM labels
		WHERE user_id = $1
		ORDER BY name ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query labels: %w", err)
	}
	defer lblRows.Close()
	for lblRows.Next() {
		var l migrationLabel
		if err := lblRows.Scan(&l.ID, &l.Name, &l.ColorHex, &l.IMAPKeyword); err != nil {
			return nil, err
		}
		bundle.Labels = append(bundle.Labels, l)
		labelNameByID[l.ID.String()] = l.Name
	}
	if err := lblRows.Err(); err != nil {
		return nil, err
	}

	// 4. Mail rules (normalize label UUID references by attaching label_name)
	ruleRows, err := s.db.Query(ctx, `
		SELECT name, priority, enabled, match_mode, conditions, actions
		FROM mail_rules
		WHERE user_id = $1
		ORDER BY priority ASC, created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query rules: %w", err)
	}
	defer ruleRows.Close()
	for ruleRows.Next() {
		var (
			r       migrationRule
			condRaw json.RawMessage
			actRaw  json.RawMessage
		)
		if err := ruleRows.Scan(&r.Name, &r.Priority, &r.Enabled, &r.MatchMode, &condRaw, &actRaw); err != nil {
			return nil, err
		}
		r.Conditions = normalizeJSONArray(condRaw)
		r.Actions = annotateRuleActionsForExport(normalizeJSONArray(actRaw), labelNameByID)
		bundle.Rules = append(bundle.Rules, r)
	}
	if err := ruleRows.Err(); err != nil {
		return nil, err
	}

	// 5. Templates
	tplRows, err := s.db.Query(ctx, `
		SELECT name, subject, body_html
		FROM mail_templates
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query templates: %w", err)
	}
	defer tplRows.Close()
	for tplRows.Next() {
		var tpl migrationTemplate
		if err := tplRows.Scan(&tpl.Name, &tpl.Subject, &tpl.BodyHTML); err != nil {
			return nil, err
		}
		bundle.Templates = append(bundle.Templates, tpl)
	}
	if err := tplRows.Err(); err != nil {
		return nil, err
	}

	// 6. Contacts
	contactRows, err := s.db.Query(ctx, `
		SELECT email, display_name, interaction_count, last_contacted_at, notes
		FROM contacts
		WHERE user_id = $1
		ORDER BY interaction_count DESC, email ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query contacts: %w", err)
	}
	defer contactRows.Close()
	for contactRows.Next() {
		var c migrationContact
		if err := contactRows.Scan(&c.Email, &c.DisplayName, &c.InteractionCount, &c.LastContactedAt, &c.Notes); err != nil {
			return nil, err
		}
		bundle.Contacts = append(bundle.Contacts, c)
	}
	if err := contactRows.Err(); err != nil {
		return nil, err
	}

	// 7. Trusted senders
	tsRows, err := s.db.Query(ctx, `
		SELECT sender_pattern
		FROM trusted_senders
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query trusted senders: %w", err)
	}
	defer tsRows.Close()
	for tsRows.Next() {
		var ts migrationTrustedSender
		if err := tsRows.Scan(&ts.SenderPattern); err != nil {
			return nil, err
		}
		bundle.TrustedSenders = append(bundle.TrustedSenders, ts)
	}
	if err := tsRows.Err(); err != nil {
		return nil, err
	}

	// 8. Screener senders
	scRows, err := s.db.Query(ctx, `
		SELECT sender_match, decision, display_name, sample_subj
		FROM screener_senders
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query screener senders: %w", err)
	}
	defer scRows.Close()
	for scRows.Next() {
		var sc migrationScreenerSender
		if err := scRows.Scan(&sc.SenderMatch, &sc.Decision, &sc.DisplayName, &sc.SampleSubj); err != nil {
			return nil, err
		}
		bundle.ScreenerSenders = append(bundle.ScreenerSenders, sc)
	}
	if err := scRows.Err(); err != nil {
		return nil, err
	}

	// 9. Unsubscribed senders
	unsubRows, err := s.db.Query(ctx, `
		SELECT sender_email, method, unsubscribed_at
		FROM unsubscribed_senders
		WHERE user_id = $1
		ORDER BY unsubscribed_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query unsubscribed senders: %w", err)
	}
	defer unsubRows.Close()
	for unsubRows.Next() {
		var u migrationUnsubscribedSender
		if err := unsubRows.Scan(&u.SenderEmail, &u.Method, &u.UnsubscribedAt); err != nil {
			return nil, err
		}
		bundle.UnsubscribedSenders = append(bundle.UnsubscribedSenders, u)
	}
	if err := unsubRows.Err(); err != nil {
		return nil, err
	}

	// 10. Personal privacy overlay
	var (
		privCfg        migrationPrivacyConfig
		allowlistRaw   json.RawMessage
		customRulesRaw json.RawMessage
	)
	if err := s.db.QueryRow(ctx, `
		SELECT enabled, mode, allowlist_json, custom_rules_json
		FROM user_privacy_configs
		WHERE user_id = $1
	`, userID).Scan(&privCfg.Enabled, &privCfg.Mode, &allowlistRaw, &customRulesRaw); err == nil {
		privCfg.AllowlistJSON = normalizeJSONArray(allowlistRaw)
		privCfg.CustomRulesJSON = normalizeJSONArray(customRulesRaw)
		bundle.Privacy = &privCfg
	} else if !dbx.IsNoRows(err) {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query privacy config: %w", err)
	}

	// 11. User AI config (NEVER export byok_api_key_enc into bryfo_bundle.json)
	var (
		aiCfg          migrationAIConfig
		byokKeyVersion int
		byokKeyEnc     []byte
	)
	if err := s.db.QueryRow(ctx, `
		SELECT mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
		       byok_chat_model, byok_classify_model, byok_user_agent,
		       writing_style_enabled, writing_style_profile,
		       auto_predraft_enabled, digest_enabled
		FROM user_ai_configs
		WHERE user_id = $1
	`, userID).Scan(
		&aiCfg.Mode, &aiCfg.SiteChatModel, &aiCfg.ByokBaseURL, &byokKeyVersion, &byokKeyEnc,
		&aiCfg.ByokChatModel, &aiCfg.ByokClassifyModel, &aiCfg.ByokUserAgent,
		&aiCfg.WritingStyleEnabled, &aiCfg.WritingStyleProfile,
		&aiCfg.AutoPredraftEnabled, &aiCfg.DigestEnabled,
	); err == nil {
		bundle.AIConfig = &aiCfg
	} else if !dbx.IsNoRows(err) {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query ai config: %w", err)
	}

	// 12. Mail notes (join threads + mail_accounts)
	noteRows, err := s.db.Query(ctx, `
		SELECT a.email, t.thread_key, n.content, n.color, n.is_pinned
		FROM mail_notes n
		JOIN threads t ON t.id = n.thread_id
		JOIN mail_accounts a ON a.id = t.account_id
		WHERE n.user_id = $1
		ORDER BY n.created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query mail notes: %w", err)
	}
	defer noteRows.Close()
	for noteRows.Next() {
		var n migrationNote
		if err := noteRows.Scan(&n.AccountEmail, &n.ThreadKey, &n.Content, &n.Color, &n.IsPinned); err != nil {
			return nil, err
		}
		bundle.Notes = append(bundle.Notes, n)
	}
	if err := noteRows.Err(); err != nil {
		return nil, err
	}

	// Build encrypted credentials vault if requested.
	var vaultEnv *MigrationVaultEnvelope
	if opts.IncludeCredentials && s.keyring != nil {
		vaultPayload := &MigrationVaultPayload{
			Accounts: vaultAccounts,
		}
		if len(byokKeyEnc) > 0 && byokKeyVersion > 0 {
			if dec, dErr := s.keyring.Decrypt(byokKeyVersion, byokKeyEnc); dErr == nil {
				vaultPayload.ByokAPIKey = string(dec)
				clear(dec)
			}
		}
		var (
			aliasProvider string
			aliasEndpoint string
			aliasKeyVer   int
			aliasKeyEnc   []byte
		)
		if err := s.db.QueryRow(ctx, `
			SELECT provider, endpoint, api_key_version, api_key_enc
			FROM privacy_alias_configs
			WHERE user_id = $1
		`, userID).Scan(&aliasProvider, &aliasEndpoint, &aliasKeyVer, &aliasKeyEnc); err == nil {
			if len(aliasKeyEnc) > 0 && aliasKeyVer > 0 {
				if dec, dErr := s.keyring.Decrypt(aliasKeyVer, aliasKeyEnc); dErr == nil {
					vaultPayload.AliasProvider = aliasProvider
					vaultPayload.AliasEndpoint = aliasEndpoint
					vaultPayload.AliasAPIKey = string(dec)
					clear(dec)
				}
			}
		} else if !dbx.IsNoRows(err) {
			return nil, fmt.Errorf("mail.ExportUserMigrationArchive: query alias config: %w", err)
		}

		vaultEnv, err = EncryptMigrationVault(vaultPayload, opts.Passphrase)
		if err != nil {
			return nil, err
		}
	}

	// Legacy manifest collections for backwards compatibility.
	accounts, err := s.ListAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	folders, err := s.ListFolders(ctx, userID, nil)
	if err != nil {
		return nil, err
	}
	labels, err := s.ListLabels(ctx, userID)
	if err != nil {
		return nil, err
	}
	legacyContacts, err := s.listAllContactsForExport(ctx, userID)
	if err != nil {
		return nil, err
	}

	estOmitted := 0
	if scope == ExportScopeFull {
		var remoteMsgCount int
		_ = s.db.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM messages
			WHERE user_id = $1 AND COALESCE(raw_stored_remotely, FALSE) = TRUE
			  AND (COALESCE(raw_blob_key, '') = '' OR (raw_cached_until IS NOT NULL AND raw_cached_until <= $2))
		`, userID, nowUTC).Scan(&remoteMsgCount)
		if remoteMsgCount > maxExportOnDemandFetches {
			estOmitted = remoteMsgCount - maxExportOnDemandFetches
		}
	}

	return &PreparedMigrationExport{
		svc:                               s,
		userID:                            userID,
		scope:                             scope,
		nowUTC:                            nowUTC,
		bundle:                            bundle,
		vaultEnv:                          vaultEnv,
		accounts:                          accounts,
		folders:                           folders,
		labels:                            labels,
		legacyContacts:                    legacyContacts,
		EstimatedOmittedRemoteAttachments: estOmitted,
	}, nil
}

// WriteTo streams the preflighted migration ZIP archive to w and returns the exact count of
// remote-only attachments/messages omitted due to fetch limits or transient IMAP failures.
func (p *PreparedMigrationExport) WriteTo(ctx context.Context, w io.Writer) (int, error) {
	s := p.svc
	userID := p.userID
	scope := p.scope
	nowUTC := p.nowUTC
	bundle := p.bundle
	vaultEnv := p.vaultEnv
	accounts := p.accounts
	folders := p.folders
	labels := p.labels
	legacyContacts := p.legacyContacts

	zw := zip.NewWriter(w)
	writeJSONEntry := func(name string, v any) error {
		entryW, err := zw.Create(name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(entryW)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}

	metas := make([]migrationMsgMeta, 0)
	omittedRemoteAttachments := 0
	if scope == ExportScopeFull {
		// Single bulk query for all message labels (no N+1).
		labelsByMsg := make(map[uuid.UUID][]string)
		mlRows, mlErr := s.db.Query(ctx, `
			SELECT ml.message_id, l.name
			FROM message_labels ml
			JOIN labels l ON l.id = ml.label_id
			JOIN messages m ON m.id = ml.message_id
			WHERE m.user_id = $1
			ORDER BY l.name ASC
		`, userID)
		if mlErr != nil {
			return omittedRemoteAttachments, fmt.Errorf("mail.ExportUserMigrationArchive: query message labels: %w", mlErr)
		}
		for mlRows.Next() {
			var msgID uuid.UUID
			var lName string
			if err := mlRows.Scan(&msgID, &lName); err != nil {
				mlRows.Close()
				return omittedRemoteAttachments, err
			}
			labelsByMsg[msgID] = append(labelsByMsg[msgID], lName)
		}
		if err := mlRows.Err(); err != nil {
			mlRows.Close()
			return omittedRemoteAttachments, err
		}
		mlRows.Close()

		// Bulk count uncached remote-only attachments per message (no N+1).
		remoteOnlyAttsByMsg := make(map[uuid.UUID]int)
		if raRows, raErr := s.db.Query(ctx, `
			SELECT message_id, COUNT(*)
			FROM attachments
			WHERE user_id = $1 AND COALESCE(stored_remotely, FALSE) = TRUE
			  AND (COALESCE(blob_key, '') = '' OR (cached_until IS NOT NULL AND cached_until <= $2))
			GROUP BY message_id
		`, userID, nowUTC); raErr == nil {
			for raRows.Next() {
				var msgID uuid.UUID
				var cnt int
				if raRows.Scan(&msgID, &cnt) == nil && cnt > 0 {
					remoteOnlyAttsByMsg[msgID] = cnt
				}
			}
			raRows.Close()
		}

		rows, err := s.db.Query(ctx, `
			SELECT m.id, m.account_id, a.email, m.thread_id, t.thread_key,
			       f.remote_path, f.role,
			       COALESCE(m.rfc_message_id, ''), COALESCE(m.in_reply_to, ''), m.references_ids,
			       m.from_name, m.from_email, m.to_json, m.cc_json,
			       m.subject, m.body_text, m.body_html_clean,
			       m.is_read, m.is_starred, m.is_draft, m.sent_at,
			       COALESCE(m.raw_blob_key, ''), COALESCE(m.raw_stored_remotely, FALSE), m.raw_cached_until,
			       m.attachment_ids, m.calendar_event_json,
			       COALESCE(t.ai_category, ''), t.snoozed_until, COALESCE(t.screener_status, '')
			FROM messages m
			JOIN folders f ON f.id = m.folder_id
			JOIN threads t ON t.id = m.thread_id
			JOIN mail_accounts a ON a.id = m.account_id
			WHERE m.user_id = $1
			ORDER BY m.account_id, m.sent_at ASC
		`, userID)
		if err != nil {
			return omittedRemoteAttachments, fmt.Errorf("mail.ExportUserMigrationArchive: query messages: %w", err)
		}
		defer rows.Close()

		mboxW, err := zw.Create("mail.mbox")
		if err != nil {
			return omittedRemoteAttachments, err
		}

		unreachableAccounts := make(map[uuid.UUID]bool)
		remoteFetchCount := 0

		for rows.Next() {
			var (
				meta              migrationMsgMeta
				inReplyTo         string
				refs              []string
				toRaw             []byte
				ccRaw             []byte
				bodyText          string
				bodyHTML          string
				rawBlobKey        string
				rawStoredRemotely bool
				rawCachedUntil    *time.Time
				draftAttIDs       []uuid.UUID
				calRaw            []byte
			)
			if err := rows.Scan(
				&meta.ID, &meta.AccountID, &meta.AccountEmail, &meta.ThreadID, &meta.ThreadKey,
				&meta.FolderPath, &meta.FolderRole,
				&meta.RFCMessageID, &inReplyTo, &refs,
				&meta.FromName, &meta.FromEmail, &toRaw, &ccRaw,
				&meta.Subject, &bodyText, &bodyHTML,
				&meta.IsRead, &meta.IsStarred, &meta.IsDraft, &meta.SentAt,
				&rawBlobKey, &rawStoredRemotely, &rawCachedUntil,
				&draftAttIDs, &calRaw,
				&meta.AICategory, &meta.SnoozedUntil, &meta.ScreenerStatus,
			); err != nil {
				return omittedRemoteAttachments, err
			}
			_ = json.Unmarshal(toRaw, &meta.To)
			_ = json.Unmarshal(ccRaw, &meta.Cc)
			if len(calRaw) > 0 {
				var ce CalendarEvent
				if json.Unmarshal(calRaw, &ce) == nil {
					meta.Calendar = &ce
				}
			}
			if lbls := labelsByMsg[meta.ID]; len(lbls) > 0 {
				meta.LabelNames = lbls
			}
			metas = append(metas, meta)

			var rawBytes []byte
			if rawBlobKey != "" && s.blobs != nil && (!rawStoredRemotely || rawCachedUntil == nil || nowUTC.Before(*rawCachedUntil)) {
				if rc, openErr := s.blobs.Open(rawBlobKey); openErr == nil {
					rawBytes, _ = io.ReadAll(io.LimitReader(rc, maxRawEmailBytes))
					_ = rc.Close()
				}
			}
			if len(rawBytes) == 0 && rawStoredRemotely && !unreachableAccounts[meta.AccountID] && remoteFetchCount < maxExportOnDemandFetches && ctx.Err() == nil {
				fetchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
				fetched, fErr := s.fetchRawFromIMAP(fetchCtx, userID, meta.ID)
				cancel()
				remoteFetchCount++
				if fErr == nil && len(fetched) > 0 {
					rawBytes = fetched
				} else if fErr != nil && !errors.Is(fErr, ErrNotFound) {
					unreachableAccounts[meta.AccountID] = true
				}
			}
			if len(rawBytes) == 0 {
				if cnt := remoteOnlyAttsByMsg[meta.ID]; cnt > 0 {
					omittedRemoteAttachments += cnt
				} else if rawStoredRemotely {
					omittedRemoteAttachments++
				}
				localAtts := s.loadLocalAttachmentsForExport(ctx, userID, meta.ID, draftAttIDs)
				rawBytes = synthesizeRichRFC2822Message(
					meta.FromName, meta.FromEmail, meta.To, meta.Cc,
					meta.Subject, meta.RFCMessageID, inReplyTo, refs,
					meta.SentAt, bodyText, bodyHTML, localAtts,
				)
			}

			envSender := strings.TrimSpace(meta.FromEmail)
			if envSender == "" {
				envSender = "MAILER-DAEMON"
			}
			if _, err := fmt.Fprintf(mboxW, "From %s %s\n", envSender, meta.SentAt.UTC().Format(time.ANSIC)); err != nil {
				return omittedRemoteAttachments, err
			}
			if err := writeMboxEscapedMessage(mboxW, rawBytes); err != nil {
				return omittedRemoteAttachments, err
			}
			if _, err := io.WriteString(mboxW, "\n"); err != nil {
				return omittedRemoteAttachments, err
			}
		}
		if err := rows.Err(); err != nil {
			return omittedRemoteAttachments, err
		}
	}

	if err := writeJSONEntry("messages_metadata.json", metas); err != nil {
		return omittedRemoteAttachments, err
	}
	if err := writeJSONEntry("contacts.json", legacyContacts); err != nil {
		return omittedRemoteAttachments, err
	}
	if err := writeJSONEntry("bryfo_bundle.json", bundle); err != nil {
		return omittedRemoteAttachments, err
	}
	if vaultEnv != nil {
		if err := writeJSONEntry("credentials_vault.json", vaultEnv); err != nil {
			return omittedRemoteAttachments, err
		}
	}

	manifest := map[string]any{
		"bundle_version":             migrationBundleVersion,
		"scope":                      string(scope),
		"has_credentials_vault":      vaultEnv != nil,
		"omitted_remote_attachments": omittedRemoteAttachments,
		"exported_at":                nowUTC,
		"user_id":                    userID,
		"accounts":                   accounts,
		"folders":                    folders,
		"labels":                     labels,
		"messages_count":             len(metas),
		"contacts_count":             len(legacyContacts),
	}
	if err := writeJSONEntry("manifest.json", manifest); err != nil {
		return omittedRemoteAttachments, err
	}

	return omittedRemoteAttachments, zw.Close()
}

func annotateRuleActionsForExport(raw json.RawMessage, labelNameByID map[string]string) json.RawMessage {
	var actions []map[string]any
	if err := json.Unmarshal(raw, &actions); err != nil || len(actions) == 0 {
		return raw
	}
	changed := false
	for _, act := range actions {
		t, _ := act["type"].(string)
		if t != "add_label" && t != "apply_label" {
			continue
		}
		val, _ := act["value"].(string)
		val = strings.TrimSpace(val)
		if name, ok := labelNameByID[val]; ok && name != "" {
			act["label_name"] = name
			changed = true
		} else if val != "" {
			if _, hasName := act["label_name"]; !hasName {
				act["label_name"] = val
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(actions)
	if err != nil {
		return raw
	}
	return json.RawMessage(out)
}

func remapRuleActionsForRestore(raw json.RawMessage, labelIDByName map[string]uuid.UUID) json.RawMessage {
	var actions []map[string]any
	if err := json.Unmarshal(raw, &actions); err != nil || len(actions) == 0 {
		return raw
	}
	outActions := make([]map[string]any, 0, len(actions))
	for _, act := range actions {
		cleaned := make(map[string]any, len(act))
		for k, v := range act {
			if k == "label_name" {
				continue
			}
			cleaned[k] = v
		}
		t, _ := act["type"].(string)
		if t == "add_label" || t == "apply_label" {
			origVal, _ := act["value"].(string)
			origVal = strings.TrimSpace(origVal)
			labelName, _ := act["label_name"].(string)
			labelName = strings.TrimSpace(labelName)
			lookupName := labelName
			if lookupName == "" {
				lookupName = origVal
			}
			if localID, ok := labelIDByName[strings.ToLower(lookupName)]; ok {
				if _, err := uuid.Parse(origVal); err == nil {
					cleaned["value"] = localID.String()
				} else if labelName != "" {
					cleaned["value"] = labelName
				}
			} else if labelName != "" {
				cleaned["value"] = labelName
			}
		}
		outActions = append(outActions, cleaned)
	}
	out, err := json.Marshal(outActions)
	if err != nil {
		return raw
	}
	return json.RawMessage(out)
}

func mergeSettingsJSON(localRaw, importedRaw json.RawMessage) json.RawMessage {
	localMap := make(map[string]any)
	if len(bytes.TrimSpace(localRaw)) > 0 {
		_ = json.Unmarshal(localRaw, &localMap)
	}
	importedMap := make(map[string]any)
	if len(bytes.TrimSpace(importedRaw)) > 0 {
		_ = json.Unmarshal(importedRaw, &importedMap)
	}
	for k, v := range importedMap {
		localMap[k] = v
	}
	out, err := json.Marshal(localMap)
	if err != nil {
		return normalizeJSONObject(localRaw)
	}
	return json.RawMessage(out)
}

func mergeJSONArrayDedup(localRaw, importedRaw json.RawMessage, idKey string) json.RawMessage {
	var localItems []any
	var importedItems []any
	_ = json.Unmarshal(localRaw, &localItems)
	_ = json.Unmarshal(importedRaw, &importedItems)

	seen := make(map[string]bool)
	out := make([]any, 0, len(localItems)+len(importedItems))

	itemKey := func(item any) string {
		if idKey != "" {
			if m, ok := item.(map[string]any); ok {
				if idVal, has := m[idKey]; has {
					if s, isStr := idVal.(string); isStr && strings.TrimSpace(s) != "" {
						return "id:" + strings.ToLower(strings.TrimSpace(s))
					}
				}
				if pVal, has := m["pattern"]; has {
					if s, isStr := pVal.(string); isStr && strings.TrimSpace(s) != "" {
						return "pat:" + strings.ToLower(strings.TrimSpace(s))
					}
				}
			}
		}
		if s, ok := item.(string); ok {
			return "str:" + strings.ToLower(strings.TrimSpace(s))
		}
		b, _ := json.Marshal(item)
		return "raw:" + string(b)
	}

	for _, item := range localItems {
		k := itemKey(item)
		if !seen[k] {
			seen[k] = true
			out = append(out, item)
		}
	}
	for _, item := range importedItems {
		k := itemKey(item)
		if !seen[k] {
			seen[k] = true
			out = append(out, item)
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return normalizeJSONArray(importedRaw)
	}
	return json.RawMessage(b)
}

func isSafeZipEntryPath(name string) bool {
	cleaned := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "/") {
		return false
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func readZipEntryBounded(zf *zip.File, limit int64, used *int64, archiveLimit int64) ([]byte, error) {
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	cum := &cumulativeBudgetReader{r: rc, used: used, limit: archiveLimit}
	lim := &singleEntryLimitReader{r: io.LimitReader(cum, limit+1), limit: limit}
	data, err := io.ReadAll(lim)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errImportEntryTooLarge
	}
	return data, nil
}

func extractHeaderMessageID(raw []byte) string {
	end := bytes.Index(raw, []byte("\r\n\r\n"))
	if end < 0 {
		end = bytes.Index(raw, []byte("\n\n"))
	}
	hdr := raw
	if end > 0 {
		hdr = raw[:end]
	}
	if len(hdr) > 64*1024 {
		hdr = hdr[:64*1024]
	}
	msg, err := mail.ReadMessage(bytes.NewReader(append(append([]byte(nil), hdr...), '\r', '\n', '\r', '\n')))
	if err != nil {
		return ""
	}
	return NormalizeMessageID(msg.Header.Get("Message-ID"))
}

func defaultDisplayNameForRole(role, remotePath string) string {
	switch role {
	case "inbox":
		return "Inbox"
	case "sent":
		return "Sent"
	case "drafts":
		return "Drafts"
	case "trash":
		return "Trash"
	case "spam":
		return "Spam"
	case "archive":
		return "Archive"
	case "starred":
		return "Starred"
	default:
		if strings.TrimSpace(remotePath) != "" {
			return strings.TrimSpace(remotePath)
		}
		return "Imported"
	}
}

func (s *Service) ensureLocalFolderForRestore(ctx context.Context, userID, accountID uuid.UUID, role, remotePath string) (uuid.UUID, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = "inbox"
	}
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		remotePath = defaultDisplayNameForRole(role, "")
		if role == "inbox" {
			remotePath = "INBOX"
		}
	}
	displayName := defaultDisplayNameForRole(role, remotePath)

	if role == "custom" {
		var id uuid.UUID
		err := s.db.QueryRow(ctx, `
			SELECT id FROM folders
			WHERE user_id = $1 AND account_id = $2 AND remote_path = $3
			LIMIT 1
		`, userID, accountID, remotePath).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !dbx.IsNoRows(err) {
			return uuid.Nil, err
		}
		err = s.db.QueryRow(ctx, `
			INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
			VALUES ($1, $2, $3, $4, $5, 'custom')
			ON CONFLICT (account_id, remote_path) DO UPDATE SET display_name = EXCLUDED.display_name
			RETURNING id
		`, uuid.New(), userID, accountID, remotePath, displayName).Scan(&id)
		return id, err
	}
	return s.ensureLocalFolder(ctx, userID, accountID, role, remotePath, displayName)
}

func validateMigrationBundleBounds(bundle *migrationBundle) error {
	if bundle == nil {
		return nil
	}
	checks := []struct {
		name  string
		count int
		max   int
	}{
		{"accounts", len(bundle.Accounts), maxRestoreAccounts},
		{"labels", len(bundle.Labels), maxRestoreLabels},
		{"rules", len(bundle.Rules), maxRestoreRules},
		{"templates", len(bundle.Templates), maxRestoreTemplates},
		{"contacts", len(bundle.Contacts), maxRestoreContacts},
		{"notes", len(bundle.Notes), maxRestoreNotes},
		{"trusted_senders", len(bundle.TrustedSenders), maxRestoreSenderLists},
		{"screener_senders", len(bundle.ScreenerSenders), maxRestoreSenderLists},
		{"unsubscribed_senders", len(bundle.UnsubscribedSenders), maxRestoreSenderLists},
	}
	for _, c := range checks {
		if c.count > c.max {
			return fmt.Errorf("%w: bundle %s count %d exceeds limit %d", ErrInvalidMigrationArchive, c.name, c.count, c.max)
		}
	}
	return nil
}

func validateMigrationEndpointWithDNSTolerance(ctx context.Context, rawURL string, requireHTTPS, allowPrivate bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty url", ErrInvalidMigrationArchive)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: invalid url", ErrInvalidMigrationArchive)
	}
	scheme := strings.ToLower(u.Scheme)
	if requireHTTPS {
		if scheme != "https" {
			return nil, fmt.Errorf("%w: https required", ErrInvalidMigrationArchive)
		}
	} else if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidMigrationArchive, u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: url userinfo is not allowed", ErrInvalidMigrationArchive)
	}
	if _, vErr := netguard.ValidateEndpointURL(ctx, trimmed, requireHTTPS, allowPrivate); vErr != nil {
		if errors.Is(vErr, netguard.ErrBlockedAddress) || errors.Is(vErr, netguard.ErrInvalidTarget) {
			return nil, fmt.Errorf("%w: %v", ErrInvalidMigrationArchive, vErr)
		}
		// Allow pure DNS resolution errors in offline test environments; blocked literals/hostnames fail above.
		var dnsErr *net.DNSError
		if !errors.As(vErr, &dnsErr) {
			return nil, fmt.Errorf("%w: %v", ErrInvalidMigrationArchive, vErr)
		}
	}
	return u, nil
}

func validateMigrationMailHostPort(ctx context.Context, host string, port int, allowPrivate bool) error {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return fmt.Errorf("%w: empty mail server host", ErrInvalidMigrationArchive)
	}
	if err := netguard.ValidateHostPort(ctx, trimmed, port, allowPrivate); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, netguard.ErrInvalidTarget) {
			return fmt.Errorf("%w: invalid mail server %s:%d: %v", ErrInvalidMigrationArchive, trimmed, port, err)
		}
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) {
			return fmt.Errorf("%w: invalid mail server %s:%d: %v", ErrInvalidMigrationArchive, trimmed, port, err)
		}
	}
	return nil
}

func validateMigrationAliasConfig(ctx context.Context, provider, endpoint string, allowPrivate bool) (string, string, error) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov != "simplelogin" && prov != "addy" {
		return "", "", fmt.Errorf("%w: unsupported alias provider %q", ErrInvalidMigrationArchive, provider)
	}
	ep := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if ep == "" {
		ep = defaultAliasEndpoint(prov)
	}
	if _, err := validateMigrationEndpointWithDNSTolerance(ctx, ep, !allowPrivate, allowPrivate); err != nil {
		return "", "", fmt.Errorf("%w: invalid alias endpoint: %v", ErrInvalidMigrationArchive, err)
	}
	return prov, ep, nil
}

func parseAndValidateMigrationPrivacyOverlay(p *migrationPrivacyConfig) (*privacy.UserPrivacyOverlay, error) {
	var inAllow []string
	if raw := bytes.TrimSpace(p.AllowlistJSON); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &inAllow); err != nil {
			return nil, fmt.Errorf("%w: invalid privacy allowlist_json", ErrInvalidMigrationArchive)
		}
	}
	var inCustom []privacy.Rule
	if raw := bytes.TrimSpace(p.CustomRulesJSON); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &inCustom); err != nil {
			return nil, fmt.Errorf("%w: invalid privacy custom_rules_json", ErrInvalidMigrationArchive)
		}
	}
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode != "" && mode != privacy.ModeObfuscate && mode != privacy.ModePlaceholder {
		mode = privacy.ModeObfuscate
	}
	validated, err := privacy.ValidateUserOverlay(&privacy.UserPrivacyOverlay{
		Enabled:     p.Enabled,
		Mode:        mode,
		Allowlist:   inAllow,
		CustomRules: inCustom,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: invalid privacy overlay: %v", ErrInvalidMigrationArchive, err)
	}
	return validated, nil
}

func (s *Service) RestoreUserMigrationArchive(
	ctx context.Context,
	userID uuid.UUID,
	filename string,
	r io.Reader,
	opts MigrationRestoreOptions,
) (*MigrationRestoreSummary, error) {
	if s.db == nil {
		return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: db unavailable")
	}
	if r == nil {
		return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: reader is required")
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return nil, err
	}
	if opts.MaxMessages <= 0 {
		opts.MaxMessages = maxImportMessagesPerRun
	}
	if opts.MaxArchiveBytes <= 0 {
		opts.MaxArchiveBytes = maxImportArchiveBytes
	}

	summary := &MigrationRestoreSummary{
		AuthRequiredAccounts: []string{},
	}

	br := bufio.NewReaderSize(r, 64*1024)
	peek, _ := br.Peek(512)
	if len(bytes.TrimSpace(peek)) == 0 {
		return nil, ErrInvalidMigrationArchive
	}

	lowerName := strings.ToLower(strings.TrimSpace(filename))
	isZip := strings.HasSuffix(lowerName, ".zip") || hasZipMagic(peek)
	isJSON := !isZip && (strings.HasSuffix(lowerName, ".json") || bytes.HasPrefix(bytes.TrimSpace(peek), []byte("{")))

	if isJSON {
		limit := maxMigrationJSONEntrySize
		if opts.MaxArchiveBytes < limit {
			limit = opts.MaxArchiveBytes
		}
		raw, err := io.ReadAll(io.LimitReader(br, limit+1))
		if err != nil {
			return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: read json: %w", err)
		}
		if int64(len(raw)) > limit {
			return nil, formatArchiveTooLargeErr(limit)
		}
		var bundle migrationBundle
		if err := json.Unmarshal(raw, &bundle); err != nil {
			return nil, fmt.Errorf("%w: invalid json bundle", ErrInvalidMigrationArchive)
		}
		if bundle.BundleVersion <= 0 {
			return nil, fmt.Errorf("%w: missing bundle_version", ErrInvalidMigrationArchive)
		}
		if err := validateMigrationBundleBounds(&bundle); err != nil {
			return nil, err
		}
		summary.Scope = string(bundle.Scope)
		if opts.RestoreConfig {
			state, err := s.restoreConfigDomains(ctx, userID, &bundle, nil, opts, summary, true)
			if err != nil {
				return summary, err
			}
			if err := s.restoreMailNotes(ctx, userID, bundle.Notes, state.accountIDByEmail, summary); err != nil {
				return summary, err
			}
			if s.onAdded != nil {
				for _, acc := range state.createdReadyAccounts {
					s.onAdded(acc)
				}
			}
		}
		return summary, nil
	}

	if !isZip {
		return nil, ErrInvalidMigrationArchive
	}

	releaseSlot, err := acquireZipImportSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseSlot()

	// Reuse caller-supplied regular *os.File directly to avoid double disk spooling (e.g. HTTP multipart upload).
	var tmpPath string
	if f, ok := r.(*os.File); ok {
		if st, sErr := f.Stat(); sErr == nil && st.Mode().IsRegular() {
			if st.Size() > opts.MaxArchiveBytes {
				return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: %w", formatArchiveTooLargeErr(opts.MaxArchiveBytes))
			}
			tmpPath = f.Name()
		}
	}
	if tmpPath == "" {
		tmpFile, err := os.CreateTemp("", "bryfo-restore-*.zip")
		if err != nil {
			return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: create temp file: %w", err)
		}
		tmpPath = tmpFile.Name()
		defer func() { _ = os.Remove(tmpPath) }()
		_ = tmpFile.Chmod(0o600)

		written, err := io.Copy(tmpFile, io.LimitReader(br, opts.MaxArchiveBytes+1))
		if closeErr := tmpFile.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: spool zip: %w", err)
		}
		if written > opts.MaxArchiveBytes {
			return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: %w", formatArchiveTooLargeErr(opts.MaxArchiveBytes))
		}
	}

	zr, err := zip.OpenReader(tmpPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidMigrationArchive, err)
	}
	defer func() { _ = zr.Close() }()

	if len(zr.File) > maxImportZipEntries {
		return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: %w (%d > %d)", errImportTooManyEntries, len(zr.File), maxImportZipEntries)
	}

	var (
		vaultFile    *zip.File
		bundleFile   *zip.File
		metaFile     *zip.File
		mboxFile     *zip.File
		manifestFile *zip.File
	)

	for _, zf := range zr.File {
		if !isSafeZipEntryPath(zf.Name) {
			return nil, fmt.Errorf("%w: unsafe entry path %q", ErrInvalidMigrationArchive, zf.Name)
		}
		cleanPath := strings.ReplaceAll(strings.TrimSpace(zf.Name), "\\", "/")
		lowerPath := strings.ToLower(cleanPath)
		baseName := path.Base(lowerPath)
		if strings.HasSuffix(lowerPath, ".zip") {
			return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: %w: %q", errImportNestedZip, zf.Name)
		}
		if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if strings.HasPrefix(lowerPath, "__macosx/") || strings.HasPrefix(baseName, "._") {
			continue
		}

		// Peek magic bytes on every file to reject disguised nested zips.
		if rc, oErr := zf.Open(); oErr == nil {
			var magic [4]byte
			n, _ := io.ReadFull(rc, magic[:])
			_ = rc.Close()
			if hasZipMagic(magic[:n]) {
				return nil, fmt.Errorf("mail.RestoreUserMigrationArchive: %w: %q", errImportNestedZip, zf.Name)
			}
		}

		switch baseName {
		case "credentials_vault.json":
			vaultFile = zf
		case "bryfo_bundle.json":
			bundleFile = zf
		case "messages_metadata.json":
			metaFile = zf
		case "mail.mbox":
			mboxFile = zf
		case "manifest.json":
			manifestFile = zf
		}
	}

	if vaultFile == nil && bundleFile == nil && metaFile == nil && mboxFile == nil {
		return nil, fmt.Errorf("%w: missing bryfo bundle entries", ErrInvalidMigrationArchive)
	}

	var totalDecompressed int64

	if manifestFile != nil {
		if manifestBytes, mErr := readZipEntryBounded(manifestFile, maxMigrationJSONEntrySize, &totalDecompressed, opts.MaxArchiveBytes); mErr == nil {
			var mf struct {
				OmittedRemoteAttachments int `json:"omitted_remote_attachments"`
			}
			if json.Unmarshal(manifestBytes, &mf) == nil && mf.OmittedRemoteAttachments > 0 {
				summary.OmittedRemoteAttachments = mf.OmittedRemoteAttachments
			}
		}
	}

	// Decrypt vault BEFORE any DB mutations so wrong passphrase fails cleanly and atomically.
	var vaultPayload *MigrationVaultPayload
	if vaultFile != nil {
		summary.HasCredentialsVault = true
		if !opts.SkipCredentials && strings.TrimSpace(opts.Passphrase) != "" {
			vaultBytes, err := readZipEntryBounded(vaultFile, maxMigrationVaultSize, &totalDecompressed, opts.MaxArchiveBytes)
			if err != nil {
				return summary, fmt.Errorf("%w: read vault failed", ErrInvalidMigrationArchive)
			}
			var env MigrationVaultEnvelope
			if err := json.Unmarshal(vaultBytes, &env); err != nil {
				return summary, ErrInvalidMigrationPassphrase
			}
			vaultPayload, err = DecryptMigrationVault(&env, opts.Passphrase)
			if err != nil {
				return summary, ErrInvalidMigrationPassphrase
			}
			summary.CredentialsUnlocked = true
		}
	}

	var bundle *migrationBundle
	if bundleFile != nil {
		bundleBytes, err := readZipEntryBounded(bundleFile, maxMigrationJSONEntrySize, &totalDecompressed, opts.MaxArchiveBytes)
		if err != nil {
			return summary, fmt.Errorf("%w: read bundle failed", ErrInvalidMigrationArchive)
		}
		var b migrationBundle
		if err := json.Unmarshal(bundleBytes, &b); err != nil {
			return summary, fmt.Errorf("%w: parse bryfo_bundle.json", ErrInvalidMigrationArchive)
		}
		if err := validateMigrationBundleBounds(&b); err != nil {
			return summary, err
		}
		bundle = &b
		summary.Scope = string(b.Scope)
	}

	var metas []migrationMsgMeta
	if metaFile != nil {
		metaBytes, err := readZipEntryBounded(metaFile, maxMigrationJSONEntrySize, &totalDecompressed, opts.MaxArchiveBytes)
		if err != nil {
			return summary, fmt.Errorf("%w: read metadata failed", ErrInvalidMigrationArchive)
		}
		if len(bytes.TrimSpace(metaBytes)) > 0 {
			if err := json.Unmarshal(metaBytes, &metas); err != nil {
				return summary, fmt.Errorf("%w: parse messages_metadata.json", ErrInvalidMigrationArchive)
			}
		}
	}

	deferRules := bundle != nil && opts.RestoreConfig && opts.RestoreMail && mboxFile != nil

	var state *restoreConfigState
	if bundle != nil && opts.RestoreConfig {
		state, err = s.restoreConfigDomains(ctx, userID, bundle, vaultPayload, opts, summary, !deferRules)
		if err != nil {
			return summary, err
		}
	} else {
		state = &restoreConfigState{
			accountIDByEmail: make(map[string]uuid.UUID),
			labelIDByName:    make(map[string]uuid.UUID),
		}
	}

	if opts.RestoreMail && mboxFile != nil {
		if err := s.restoreMboxFromZip(ctx, userID, mboxFile, metas, state, opts, &totalDecompressed, summary); err != nil {
			return summary, err
		}
	}

	if deferRules {
		if err := s.restoreMailRules(ctx, s.db, userID, bundle.Rules, state.labelIDByName, summary); err != nil {
			return summary, err
		}
	}

	if bundle != nil && opts.RestoreConfig {
		if err := s.restoreMailNotes(ctx, userID, bundle.Notes, state.accountIDByEmail, summary); err != nil {
			return summary, err
		}
	}

	if s.onAdded != nil && state != nil {
		for _, acc := range state.createdReadyAccounts {
			s.onAdded(acc)
		}
	}

	if summary.AuthRequiredAccounts == nil {
		summary.AuthRequiredAccounts = []string{}
	}
	return summary, nil
}

type restoreConfigState struct {
	accountIDByEmail     map[string]uuid.UUID
	labelIDByName        map[string]uuid.UUID
	createdReadyAccounts []Account
}

func (s *Service) restoreConfigDomains(
	ctx context.Context,
	userID uuid.UUID,
	bundle *migrationBundle,
	vault *MigrationVaultPayload,
	opts MigrationRestoreOptions,
	summary *MigrationRestoreSummary,
	restoreRulesNow bool,
) (*restoreConfigState, error) {
	now := dbx.NowUTC()
	state := &restoreConfigState{
		accountIDByEmail: make(map[string]uuid.UUID),
		labelIDByName:    make(map[string]uuid.UUID),
	}

	// Pre-validate untrusted security boundaries BEFORE opening a DB transaction.
	var validatedPrivacy *privacy.UserPrivacyOverlay
	if bundle.Privacy != nil {
		vp, err := parseAndValidateMigrationPrivacyOverlay(bundle.Privacy)
		if err != nil {
			return state, err
		}
		validatedPrivacy = vp
	}

	var validatedByokURL string
	if bundle.AIConfig != nil && strings.TrimSpace(bundle.AIConfig.ByokBaseURL) != "" {
		u, err := validateMigrationEndpointWithDNSTolerance(ctx, bundle.AIConfig.ByokBaseURL, false, opts.AllowPrivateAI)
		if err != nil {
			return state, fmt.Errorf("%w: invalid byok_base_url: %v", ErrInvalidMigrationArchive, err)
		}
		validatedByokURL = strings.TrimRight(u.String(), "/")
	}

	var (
		validatedAliasProvider string
		validatedAliasEndpoint string
	)
	if vault != nil && strings.TrimSpace(vault.AliasProvider) != "" && vault.AliasAPIKey != "" && s.keyring != nil {
		prov, ep, err := validateMigrationAliasConfig(ctx, vault.AliasProvider, vault.AliasEndpoint, s.allowPrivateServers)
		if err != nil {
			return state, err
		}
		validatedAliasProvider = prov
		validatedAliasEndpoint = ep
	}

	for _, ma := range bundle.Accounts {
		emailKey := strings.ToLower(strings.TrimSpace(ma.Email))
		if emailKey == "" {
			continue
		}
		imapPort := ma.IMAPPort
		if imapPort <= 0 {
			imapPort = 993
		}
		smtpPort := ma.SMTPPort
		if smtpPort <= 0 {
			smtpPort = 465
		}
		if err := validateMigrationMailHostPort(ctx, ma.IMAPHost, imapPort, s.allowPrivateServers); err != nil {
			return state, err
		}
		if err := validateMigrationMailHostPort(ctx, ma.SMTPHost, smtpPort, s.allowPrivateServers); err != nil {
			return state, err
		}
	}

	// Pre-fetch billing quota policy outside tx so we never hold a tx while querying the same pool.
	var (
		quotaInGrace bool
		maxAccounts  int
	)
	if s.accountQuotaPolicy != nil {
		var pErr error
		quotaInGrace, maxAccounts, pErr = s.accountQuotaPolicy(ctx, userID)
		if pErr != nil {
			return state, pErr
		}
		if quotaInGrace {
			return state, billing.ErrGracePeriodReadOnly
		}
	} else if s.accountQuotaChecker != nil && len(bundle.Accounts) > 0 {
		// Check quota if any bundle account doesn't already exist for this user.
		if err := s.accountQuotaChecker(ctx, userID); err != nil {
			hasNew := false
			for _, ma := range bundle.Accounts {
				emailKey := strings.ToLower(strings.TrimSpace(ma.Email))
				if emailKey == "" {
					continue
				}
				var existing uuid.UUID
				if qErr := s.db.QueryRow(ctx, `SELECT id FROM mail_accounts WHERE user_id = $1 AND LOWER(email) = $2 LIMIT 1`, userID, emailKey).Scan(&existing); dbx.IsNoRows(qErr) {
					hasNew = true
					break
				}
			}
			if hasNew {
				return state, err
			}
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return state, fmt.Errorf("mail.RestoreUserMigrationArchive: begin config tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize concurrent account creation/restores for the same user (matches mail.AddAccount).
	var lockUID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1`+tx.Dialect().ForUpdate(), userID).Scan(&lockUID); err != nil && !dbx.IsNoRows(err) {
		return state, fmt.Errorf("mail.RestoreUserMigrationArchive: lock user: %w", err)
	}

	localSum := *summary
	localSum.AuthRequiredAccounts = append([]string(nil), summary.AuthRequiredAccounts...)
	localSum.Warnings = append([]string(nil), summary.Warnings...)

	vaultAccByEmail := make(map[string]MigrationVaultAccount)
	if vault != nil {
		for _, va := range vault.Accounts {
			emailKey := strings.ToLower(strings.TrimSpace(va.Email))
			if emailKey != "" && len(bytes.TrimSpace(va.SecretJSON)) > 0 && json.Valid(va.SecretJSON) {
				vaultAccByEmail[emailKey] = va
			}
		}
	}

	// 1. User preferences
	if bundle.User != nil {
		var (
			localDisplayName string
			localSettingsRaw json.RawMessage
		)
		if err := tx.QueryRow(ctx, `
			SELECT display_name, settings_json
			FROM users
			WHERE id = $1
		`, userID).Scan(&localDisplayName, &localSettingsRaw); err == nil {
			newDisplayName := localDisplayName
			trimmedLocal := strings.TrimSpace(localDisplayName)
			trimmedImported := strings.TrimSpace(bundle.User.DisplayName)
			// Overwrite empty or default placeholder display names including auth.DefaultLocalUserDisplayName ("Local Workspace").
			if trimmedImported != "" && (trimmedLocal == "" ||
				strings.EqualFold(trimmedLocal, "user") ||
				strings.EqualFold(trimmedLocal, "default") ||
				strings.EqualFold(trimmedLocal, "Local Workspace")) {
				newDisplayName = trimmedImported
			}
			mergedSettings := mergeSettingsJSON(localSettingsRaw, bundle.User.SettingsJSON)
			if _, err := tx.Exec(ctx, `
				UPDATE users
				SET display_name = $1, screener_enabled = $2, settings_json = $3, updated_at = $4
				WHERE id = $5
			`, newDisplayName, bundle.User.ScreenerEnabled, mergedSettings, now, userID); err != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: update user prefs: %w", err)
			}
		} else if !dbx.IsNoRows(err) {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: query user prefs: %w", err)
		}
	}

	// 2. Mail accounts
	for _, ma := range bundle.Accounts {
		emailKey := strings.ToLower(strings.TrimSpace(ma.Email))
		if emailKey == "" {
			continue
		}
		imapPort := ma.IMAPPort
		if imapPort <= 0 {
			imapPort = 993
		}
		smtpPort := ma.SMTPPort
		if smtpPort <= 0 {
			smtpPort = 465
		}
		imapSec := ma.IMAPSecurity
		if imapSec != "tls" && imapSec != "starttls" {
			imapSec = "tls"
		}
		smtpSec := ma.SMTPSecurity
		if smtpSec != "tls" && smtpSec != "starttls" {
			smtpSec = "tls"
		}
		authType := ma.AuthType
		if authType != "password" && authType != "xoauth2_google" && authType != "xoauth2_microsoft" {
			authType = "password"
		}
		colorHex := strings.TrimSpace(ma.ColorHex)
		if colorHex == "" {
			colorHex = "#6366f1"
		}
		providerPreset := strings.TrimSpace(ma.ProviderPreset)
		if providerPreset == "" {
			providerPreset = "custom"
		}
		displayName := strings.TrimSpace(ma.DisplayName)
		if displayName == "" {
			displayName = ma.Email
		}
		username := strings.TrimSpace(ma.Username)
		if username == "" {
			username = ma.Email
		}
		aliases := normalizeJSONArray(ma.SendAsAliases)
		undoSecs := ma.UndoSendSeconds
		if undoSecs < 0 {
			undoSecs = 8
		}

		vaultAcc, hasVaultCred := vaultAccByEmail[emailKey]

		var (
			existingID     uuid.UUID
			existingStatus string
		)
		err := tx.QueryRow(ctx, `
			SELECT id, sync_status
			FROM mail_accounts
			WHERE user_id = $1 AND LOWER(email) = $2
			LIMIT 1
		`, userID, emailKey).Scan(&existingID, &existingStatus)
		if err != nil && !dbx.IsNoRows(err) {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: lookup account %q: %w", ma.Email, err)
		}

		if dbx.IsNoRows(err) {
			if maxAccounts > 0 {
				var usedSlots int
				var qErr error
				if tx.Dialect().IsSQLite() {
					qErr = tx.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, userID).Scan(&usedSlots)
				} else {
					qErr = tx.QueryRow(ctx, `
						SELECT (SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1)
						     + (SELECT COUNT(*) FROM managed_mailboxes WHERE user_id = $1 AND mail_account_id IS NULL AND status IN ('provisioning', 'failed'))
					`, userID).Scan(&usedSlots)
				}
				if qErr != nil {
					return state, fmt.Errorf("mail.RestoreUserMigrationArchive: count quota: %w", qErr)
				}
				if usedSlots >= maxAccounts {
					return state, billing.ErrAccountQuotaExceeded
				}
			}

			newID := uuid.New()
			syncStatus := "auth_required"
			secretVer := 1
			var secretEnc []byte
			if hasVaultCred && s.keyring != nil {
				v, enc, eErr := s.keyring.Encrypt(vaultAcc.SecretJSON)
				if eErr != nil {
					return state, fmt.Errorf("mail.RestoreUserMigrationArchive: encrypt account secret: %w", eErr)
				}
				secretVer = v
				secretEnc = enc
				syncStatus = "idle"
			} else if s.keyring != nil {
				v, enc, eErr := s.keyring.Encrypt([]byte("{}"))
				if eErr != nil {
					return state, fmt.Errorf("mail.RestoreUserMigrationArchive: encrypt placeholder secret: %w", eErr)
				}
				secretVer = v
				secretEnc = enc
			} else {
				secretEnc = []byte("{}")
			}

			if _, err := tx.Exec(ctx, `
				INSERT INTO mail_accounts (
					id, user_id, email, display_name, provider_preset, auth_type,
					imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
					username, secret_key_version, secret_enc, server_saves_sent, color_hex,
					sync_status, signature_html, signature_text, send_as_aliases, undo_send_seconds,
					created_at, updated_at
				) VALUES (
					$1, $2, $3, $4, $5, $6,
					$7, $8, $9, $10, $11, $12,
					$13, $14, $15, $16, $17,
					$18, $19, $20, $21, $22,
					$23, $23
				)
			`, newID, userID, emailKey, displayName, providerPreset, authType,
				ma.IMAPHost, imapPort, imapSec, ma.SMTPHost, smtpPort, smtpSec,
				username, secretVer, secretEnc, ma.ServerSavesSent, colorHex,
				syncStatus, ma.SignatureHTML, ma.SignatureText, aliases, undoSecs, now); err != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: insert account %q: %w", ma.Email, err)
			}

			state.accountIDByEmail[emailKey] = newID
			localSum.AccountsCreated++
			if syncStatus == "idle" {
				localSum.AccountsCredentialsRestored++
				state.createdReadyAccounts = append(state.createdReadyAccounts, Account{
					ID:              newID,
					UserID:          userID,
					Email:           emailKey,
					DisplayName:     displayName,
					ProviderPreset:  providerPreset,
					AuthType:        authType,
					IMAPHost:        ma.IMAPHost,
					IMAPPort:        imapPort,
					IMAPSecurity:    imapSec,
					SMTPHost:        ma.SMTPHost,
					SMTPPort:        smtpPort,
					SMTPSecurity:    smtpSec,
					Username:        username,
					ServerSavesSent: ma.ServerSavesSent,
					ColorHex:        colorHex,
					SyncStatus:      syncStatus,
					SignatureHTML:   ma.SignatureHTML,
					SignatureText:   ma.SignatureText,
					UndoSendSeconds: undoSecs,
					CreatedAt:       now,
				})
			} else {
				localSum.AuthRequiredAccounts = append(localSum.AuthRequiredAccounts, emailKey)
			}
		} else {
			if hasVaultCred && s.keyring != nil {
				secretVer, secretEnc, eErr := s.keyring.Encrypt(vaultAcc.SecretJSON)
				if eErr != nil {
					return state, fmt.Errorf("mail.RestoreUserMigrationArchive: encrypt restored account secret: %w", eErr)
				}
				if _, err := tx.Exec(ctx, `
					UPDATE mail_accounts
					SET display_name = $1, provider_preset = $2, auth_type = $3,
					    imap_host = $4, imap_port = $5, imap_security = $6,
					    smtp_host = $7, smtp_port = $8, smtp_security = $9,
					    username = $10, secret_key_version = $11, secret_enc = $12,
					    server_saves_sent = $13, color_hex = $14, sync_status = 'idle',
					    signature_html = $15, signature_text = $16, send_as_aliases = $17,
					    undo_send_seconds = $18, updated_at = $19
					WHERE id = $20 AND user_id = $21
				`, displayName, providerPreset, authType,
					ma.IMAPHost, imapPort, imapSec,
					ma.SMTPHost, smtpPort, smtpSec,
					username, secretVer, secretEnc,
					ma.ServerSavesSent, colorHex,
					ma.SignatureHTML, ma.SignatureText, aliases,
					undoSecs, now, existingID, userID); err != nil {
					return state, fmt.Errorf("mail.RestoreUserMigrationArchive: update account %q with creds: %w", ma.Email, err)
				}
				localSum.AccountsCredentialsRestored++
				if existingStatus == "auth_required" {
					state.createdReadyAccounts = append(state.createdReadyAccounts, Account{
						ID:              existingID,
						UserID:          userID,
						Email:           emailKey,
						DisplayName:     displayName,
						ProviderPreset:  providerPreset,
						AuthType:        authType,
						IMAPHost:        ma.IMAPHost,
						IMAPPort:        imapPort,
						IMAPSecurity:    imapSec,
						SMTPHost:        ma.SMTPHost,
						SMTPPort:        smtpPort,
						SMTPSecurity:    smtpSec,
						Username:        username,
						ServerSavesSent: ma.ServerSavesSent,
						ColorHex:        colorHex,
						SyncStatus:      "idle",
						SignatureHTML:   ma.SignatureHTML,
						SignatureText:   ma.SignatureText,
						UndoSendSeconds: undoSecs,
						CreatedAt:       now,
					})
				}
			} else {
				// Preserve existing local credentials while merging non-secret profile fields.
				if _, err := tx.Exec(ctx, `
					UPDATE mail_accounts
					SET color_hex = $1, signature_html = $2, signature_text = $3,
					    send_as_aliases = $4, undo_send_seconds = $5, updated_at = $6
					WHERE id = $7 AND user_id = $8
				`, colorHex, ma.SignatureHTML, ma.SignatureText, aliases, undoSecs, now, existingID, userID); err != nil {
					return state, fmt.Errorf("mail.RestoreUserMigrationArchive: update account profile %q: %w", ma.Email, err)
				}
				if existingStatus == "auth_required" {
					localSum.AuthRequiredAccounts = append(localSum.AuthRequiredAccounts, emailKey)
				}
			}
			state.accountIDByEmail[emailKey] = existingID
			localSum.AccountsUpdated++
		}
	}

	// 3. Labels
	for _, l := range bundle.Labels {
		name := strings.TrimSpace(l.Name)
		if name == "" {
			continue
		}
		colorHex := strings.TrimSpace(l.ColorHex)
		if colorHex == "" {
			colorHex = "#64748b"
		}
		var imapKW *string
		if strings.TrimSpace(l.IMAPKeyword) != "" {
			v := strings.TrimSpace(l.IMAPKeyword)
			imapKW = &v
		}
		var localID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO labels (id, user_id, name, color_hex, imap_keyword, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id, name) DO UPDATE SET
				color_hex = EXCLUDED.color_hex,
				imap_keyword = COALESCE(EXCLUDED.imap_keyword, labels.imap_keyword)
			RETURNING id
		`, uuid.New(), userID, name, colorHex, imapKW, now).Scan(&localID); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: upsert label %q: %w", name, err)
		}
		state.labelIDByName[strings.ToLower(name)] = localID
		localSum.LabelsRestored++
	}

	// 4. Mail rules (optional deferred restore until after mail.mbox import)
	if restoreRulesNow {
		if err := s.restoreMailRules(ctx, tx, userID, bundle.Rules, state.labelIDByName, &localSum); err != nil {
			return state, err
		}
	}

	// 5. Templates (SELECT + UPDATE/INSERT for PG + SQLite parity)
	for _, tpl := range bundle.Templates {
		name := strings.TrimSpace(tpl.Name)
		if name == "" {
			continue
		}
		var existingID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT id FROM mail_templates
			WHERE user_id = $1 AND name = $2
			LIMIT 1
		`, userID, name).Scan(&existingID)
		if err == nil {
			if _, err := tx.Exec(ctx, `
				UPDATE mail_templates
				SET subject = $1, body_html = $2, updated_at = $3
				WHERE id = $4 AND user_id = $5
			`, tpl.Subject, tpl.BodyHTML, now, existingID, userID); err != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: update template %q: %w", name, err)
			}
		} else if dbx.IsNoRows(err) {
			if _, err := tx.Exec(ctx, `
				INSERT INTO mail_templates (id, user_id, name, subject, body_html, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $6)
			`, uuid.New(), userID, name, tpl.Subject, tpl.BodyHTML, now); err != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: insert template %q: %w", name, err)
			}
		} else {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: lookup template %q: %w", name, err)
		}
		localSum.TemplatesRestored++
	}

	// 6. Contacts (keep max interaction_count and non-empty notes/display_name)
	for _, c := range bundle.Contacts {
		emailKey := strings.ToLower(strings.TrimSpace(c.Email))
		if emailKey == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO contacts (id, user_id, email, display_name, interaction_count, last_contacted_at, notes, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
			ON CONFLICT (user_id, email) DO UPDATE SET
				display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE contacts.display_name END,
				interaction_count = CASE WHEN EXCLUDED.interaction_count > contacts.interaction_count THEN EXCLUDED.interaction_count ELSE contacts.interaction_count END,
				last_contacted_at = COALESCE(
					CASE
						WHEN contacts.last_contacted_at IS NULL THEN EXCLUDED.last_contacted_at
						WHEN EXCLUDED.last_contacted_at IS NULL THEN contacts.last_contacted_at
						WHEN EXCLUDED.last_contacted_at > contacts.last_contacted_at THEN EXCLUDED.last_contacted_at
						ELSE contacts.last_contacted_at
					END,
					contacts.last_contacted_at
				),
				notes = CASE WHEN EXCLUDED.notes <> '' THEN EXCLUDED.notes ELSE contacts.notes END,
				updated_at = EXCLUDED.updated_at
		`, uuid.New(), userID, emailKey, strings.TrimSpace(c.DisplayName), c.InteractionCount, c.LastContactedAt, c.Notes, now); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: upsert contact %q: %w", emailKey, err)
		}
		localSum.ContactsRestored++
	}

	// 7. Trusted senders
	for _, ts := range bundle.TrustedSenders {
		pattern := strings.ToLower(strings.TrimSpace(ts.SenderPattern))
		if pattern == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO trusted_senders (id, user_id, sender_pattern, created_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, sender_pattern) DO NOTHING
		`, uuid.New(), userID, pattern, now); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: insert trusted sender %q: %w", pattern, err)
		}
		localSum.TrustedSendersRestored++
	}

	// 8. Screener senders
	for _, sc := range bundle.ScreenerSenders {
		match := strings.ToLower(strings.TrimSpace(sc.SenderMatch))
		if match == "" || (sc.Decision != "allow" && sc.Decision != "block") {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO screener_senders (id, user_id, sender_match, decision, display_name, sample_subj, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
			ON CONFLICT (user_id, sender_match) DO UPDATE SET
				decision = EXCLUDED.decision,
				display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE screener_senders.display_name END,
				sample_subj = CASE WHEN EXCLUDED.sample_subj <> '' THEN EXCLUDED.sample_subj ELSE screener_senders.sample_subj END,
				updated_at = EXCLUDED.updated_at
		`, uuid.New(), userID, match, sc.Decision, sc.DisplayName, sc.SampleSubj, now); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: upsert screener sender %q: %w", match, err)
		}
		localSum.ScreenerSendersRestored++
	}

	// 9. Unsubscribed senders
	for _, u := range bundle.UnsubscribedSenders {
		senderEmail := strings.ToLower(strings.TrimSpace(u.SenderEmail))
		if senderEmail == "" {
			continue
		}
		method := strings.TrimSpace(u.Method)
		if method == "" {
			method = "one_click"
		}
		unsubAt := u.UnsubscribedAt
		if unsubAt.IsZero() {
			unsubAt = now
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO unsubscribed_senders (user_id, sender_email, method, unsubscribed_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, sender_email) DO NOTHING
		`, userID, senderEmail, method, unsubAt); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: insert unsubscribed sender %q: %w", senderEmail, err)
		}
		localSum.UnsubscribedRestored++
	}

	// 10. Personal privacy overlay (validated via privacy.ValidateUserOverlay; merge allowlist + custom rules)
	if validatedPrivacy != nil {
		var (
			localAllowRaw  json.RawMessage
			localCustomRaw json.RawMessage
		)
		err := tx.QueryRow(ctx, `
			SELECT allowlist_json, custom_rules_json
			FROM user_privacy_configs
			WHERE user_id = $1
		`, userID).Scan(&localAllowRaw, &localCustomRaw)
		if err != nil && !dbx.IsNoRows(err) {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: query privacy config: %w", err)
		}
		inAllowJSON, _ := json.Marshal(validatedPrivacy.Allowlist)
		inCustomJSON, _ := json.Marshal(validatedPrivacy.CustomRules)
		mergedAllowRaw := mergeJSONArrayDedup(localAllowRaw, inAllowJSON, "")
		mergedCustomRaw := mergeJSONArrayDedup(localCustomRaw, inCustomJSON, "id")

		var mergedAllow []string
		var mergedCustom []privacy.Rule
		_ = json.Unmarshal(mergedAllowRaw, &mergedAllow)
		_ = json.Unmarshal(mergedCustomRaw, &mergedCustom)
		finalOverlay, vErr := privacy.ValidateUserOverlay(&privacy.UserPrivacyOverlay{
			Enabled:     validatedPrivacy.Enabled,
			Mode:        validatedPrivacy.Mode,
			Allowlist:   mergedAllow,
			CustomRules: mergedCustom,
		})
		if vErr != nil {
			return state, fmt.Errorf("%w: merged privacy overlay invalid: %v", ErrInvalidMigrationArchive, vErr)
		}
		if finalOverlay.Mode == "" {
			finalOverlay.Mode = privacy.ModeObfuscate
		}
		finalAllowBytes, _ := json.Marshal(finalOverlay.Allowlist)
		finalCustomBytes, _ := json.Marshal(finalOverlay.CustomRules)
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_privacy_configs (user_id, enabled, mode, allowlist_json, custom_rules_json, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id) DO UPDATE SET
				enabled = EXCLUDED.enabled,
				mode = EXCLUDED.mode,
				allowlist_json = EXCLUDED.allowlist_json,
				custom_rules_json = EXCLUDED.custom_rules_json,
				updated_at = EXCLUDED.updated_at
		`, userID, finalOverlay.Enabled, finalOverlay.Mode, json.RawMessage(finalAllowBytes), json.RawMessage(finalCustomBytes), now); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: upsert privacy config: %w", err)
		}
		localSum.PrivacyRestored = true
	}

	// 11. User AI config (+ optional vault BYOK key with API_KEY_REQUIRED_ON_ORIGIN_CHANGE protection)
	if bundle.AIConfig != nil {
		mode := strings.TrimSpace(bundle.AIConfig.Mode)
		if mode != "site" && mode != "byok" {
			mode = "site"
		}
		var (
			hasExisting     bool
			existingBaseURL string
			keyVer          int
			keyEnc          []byte
		)
		err := tx.QueryRow(ctx, `
			SELECT byok_base_url, byok_api_key_version, byok_api_key_enc
			FROM user_ai_configs
			WHERE user_id = $1
		`, userID).Scan(&existingBaseURL, &keyVer, &keyEnc)
		if err == nil {
			hasExisting = true
		} else if !dbx.IsNoRows(err) {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: query ai config: %w", err)
		}

		if vault != nil && vault.ByokAPIKey != "" && s.keyring != nil {
			v, enc, eErr := s.keyring.Encrypt([]byte(vault.ByokAPIKey))
			if eErr != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: encrypt byok key: %w", eErr)
			}
			keyVer = v
			keyEnc = enc
			localSum.AIKeyRestored = true
		} else if hasExisting && len(keyEnc) > 0 {
			// Enforce API_KEY_REQUIRED_ON_ORIGIN_CHANGE: never keep an existing BYOK API key
			// when the bundle changes byok_base_url to a different scheme/host/port origin.
			exU, exErr := url.Parse(strings.TrimSpace(existingBaseURL))
			newU, newErr := url.Parse(validatedByokURL)
			originChanged := validatedByokURL == "" || strings.TrimSpace(existingBaseURL) == "" ||
				exErr != nil || newErr != nil || !isSameHTTPOrigin(exU, newU)
			if originChanged {
				keyVer = 0
				keyEnc = nil
				localSum.Warnings = append(localSum.Warnings, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE: cleared existing BYOK API key because byok_base_url origin changed")
			}
		}

		if hasExisting {
			if _, err := tx.Exec(ctx, `
				UPDATE user_ai_configs
				SET mode = $1, site_chat_model = $2, byok_base_url = $3,
				    byok_api_key_version = $4, byok_api_key_enc = $5,
				    byok_chat_model = $6, byok_classify_model = $7, byok_user_agent = $8,
				    writing_style_enabled = $9, writing_style_profile = $10,
				    auto_predraft_enabled = $11, digest_enabled = $12, updated_at = $13
				WHERE user_id = $14
			`, mode, bundle.AIConfig.SiteChatModel, validatedByokURL,
				keyVer, keyEnc,
				bundle.AIConfig.ByokChatModel, bundle.AIConfig.ByokClassifyModel, bundle.AIConfig.ByokUserAgent,
				bundle.AIConfig.WritingStyleEnabled, bundle.AIConfig.WritingStyleProfile,
				bundle.AIConfig.AutoPredraftEnabled, bundle.AIConfig.DigestEnabled, now, userID); err != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: update ai config: %w", err)
			}
		} else {
			if _, err := tx.Exec(ctx, `
				INSERT INTO user_ai_configs (
					user_id, mode, site_chat_model, byok_base_url,
					byok_api_key_version, byok_api_key_enc,
					byok_chat_model, byok_classify_model, byok_user_agent,
					writing_style_enabled, writing_style_profile,
					auto_predraft_enabled, digest_enabled, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			`, userID, mode, bundle.AIConfig.SiteChatModel, validatedByokURL,
				keyVer, keyEnc,
				bundle.AIConfig.ByokChatModel, bundle.AIConfig.ByokClassifyModel, bundle.AIConfig.ByokUserAgent,
				bundle.AIConfig.WritingStyleEnabled, bundle.AIConfig.WritingStyleProfile,
				bundle.AIConfig.AutoPredraftEnabled, bundle.AIConfig.DigestEnabled, now); err != nil {
				return state, fmt.Errorf("mail.RestoreUserMigrationArchive: insert ai config: %w", err)
			}
		}
		localSum.AIConfigRestored = true
	} else if vault != nil && vault.ByokAPIKey != "" && s.keyring != nil {
		keyVer, keyEnc, eErr := s.keyring.Encrypt([]byte(vault.ByokAPIKey))
		if eErr != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: encrypt standalone byok key: %w", eErr)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_ai_configs (user_id, byok_api_key_version, byok_api_key_enc, updated_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id) DO UPDATE SET
				byok_api_key_version = EXCLUDED.byok_api_key_version,
				byok_api_key_enc = EXCLUDED.byok_api_key_enc,
				updated_at = EXCLUDED.updated_at
		`, userID, keyVer, keyEnc, now); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: upsert standalone byok key: %w", err)
		}
		localSum.AIKeyRestored = true
	}

	// 12. Privacy alias config (from vault only; provider & endpoint validated above)
	if validatedAliasProvider != "" && vault != nil && vault.AliasAPIKey != "" && s.keyring != nil {
		ver, enc, eErr := s.keyring.Encrypt([]byte(vault.AliasAPIKey))
		if eErr != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: encrypt alias api key: %w", eErr)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO privacy_alias_configs (user_id, provider, endpoint, api_key_version, api_key_enc, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id) DO UPDATE SET
				provider = EXCLUDED.provider,
				endpoint = EXCLUDED.endpoint,
				api_key_version = EXCLUDED.api_key_version,
				api_key_enc = EXCLUDED.api_key_enc,
				updated_at = EXCLUDED.updated_at
		`, userID, validatedAliasProvider, validatedAliasEndpoint, ver, enc, now); err != nil {
			return state, fmt.Errorf("mail.RestoreUserMigrationArchive: upsert alias config: %w", err)
		}
		localSum.AliasKeyRestored = true
	}

	if err := tx.Commit(ctx); err != nil {
		return state, fmt.Errorf("mail.RestoreUserMigrationArchive: commit config tx: %w", err)
	}
	*summary = localSum
	return state, nil
}

func (s *Service) restoreMailRules(
	ctx context.Context,
	q dbx.Querier,
	userID uuid.UUID,
	rules []migrationRule,
	labelIDByName map[string]uuid.UUID,
	summary *MigrationRestoreSummary,
) error {
	now := dbx.NowUTC()
	for _, r := range rules {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			continue
		}
		matchMode := r.MatchMode
		if matchMode != "all" && matchMode != "any" {
			matchMode = "all"
		}
		conds := normalizeJSONArray(r.Conditions)
		acts := remapRuleActionsForRestore(normalizeJSONArray(r.Actions), labelIDByName)

		var existingID uuid.UUID
		err := q.QueryRow(ctx, `
			SELECT id FROM mail_rules
			WHERE user_id = $1 AND name = $2
			LIMIT 1
		`, userID, name).Scan(&existingID)
		if err == nil {
			if _, err := q.Exec(ctx, `
				UPDATE mail_rules
				SET priority = $1, enabled = $2, match_mode = $3,
				    conditions = $4, actions = $5, updated_at = $6
				WHERE id = $7 AND user_id = $8
			`, r.Priority, r.Enabled, matchMode, conds, acts, now, existingID, userID); err != nil {
				return fmt.Errorf("mail.RestoreUserMigrationArchive: update rule %q: %w", name, err)
			}
		} else if dbx.IsNoRows(err) {
			if _, err := q.Exec(ctx, `
				INSERT INTO mail_rules (id, user_id, name, priority, enabled, match_mode, conditions, actions, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
			`, uuid.New(), userID, name, r.Priority, r.Enabled, matchMode, conds, acts, now); err != nil {
				return fmt.Errorf("mail.RestoreUserMigrationArchive: insert rule %q: %w", name, err)
			}
		} else {
			return fmt.Errorf("mail.RestoreUserMigrationArchive: lookup rule %q: %w", name, err)
		}
		summary.RulesRestored++
	}
	return nil
}

func (s *Service) restoreMailNotes(
	ctx context.Context,
	userID uuid.UUID,
	notes []migrationNote,
	accountIDByEmail map[string]uuid.UUID,
	summary *MigrationRestoreSummary,
) error {
	if len(notes) == 0 {
		return nil
	}
	now := dbx.NowUTC()
	for _, n := range notes {
		emailKey := strings.ToLower(strings.TrimSpace(n.AccountEmail))
		threadKey := strings.TrimSpace(n.ThreadKey)
		if emailKey == "" || threadKey == "" || strings.TrimSpace(n.Content) == "" {
			continue
		}
		accID, ok := accountIDByEmail[emailKey]
		if !ok {
			if err := s.db.QueryRow(ctx, `
				SELECT id FROM mail_accounts
				WHERE user_id = $1 AND LOWER(email) = $2
				LIMIT 1
			`, userID, emailKey).Scan(&accID); err != nil {
				continue
			}
			accountIDByEmail[emailKey] = accID
		}
		var threadID uuid.UUID
		if err := s.db.QueryRow(ctx, `
			SELECT id FROM threads
			WHERE user_id = $1 AND account_id = $2 AND thread_key = $3
			LIMIT 1
		`, userID, accID, threadKey).Scan(&threadID); err != nil {
			continue
		}
		color := strings.TrimSpace(n.Color)
		if color == "" {
			color = "default"
		}
		var existingNoteID uuid.UUID
		err := s.db.QueryRow(ctx, `
			SELECT id FROM mail_notes
			WHERE user_id = $1 AND thread_id = $2 AND content = $3
			LIMIT 1
		`, userID, threadID, n.Content).Scan(&existingNoteID)
		if err == nil {
			if _, err := s.db.Exec(ctx, `
				UPDATE mail_notes
				SET color = $1, is_pinned = $2, updated_at = $3
				WHERE id = $4 AND user_id = $5
			`, color, n.IsPinned, now, existingNoteID, userID); err != nil {
				return fmt.Errorf("mail.RestoreUserMigrationArchive: update note: %w", err)
			}
		} else if dbx.IsNoRows(err) {
			if _, err := s.db.Exec(ctx, `
				INSERT INTO mail_notes (id, user_id, thread_id, content, color, is_pinned, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
			`, uuid.New(), userID, threadID, n.Content, color, n.IsPinned, now); err != nil {
				return fmt.Errorf("mail.RestoreUserMigrationArchive: insert note: %w", err)
			}
		} else {
			return fmt.Errorf("mail.RestoreUserMigrationArchive: lookup note: %w", err)
		}
		summary.NotesRestored++
	}
	return nil
}

func (s *Service) restoreMboxFromZip(
	ctx context.Context,
	userID uuid.UUID,
	mboxFile *zip.File,
	metas []migrationMsgMeta,
	state *restoreConfigState,
	opts MigrationRestoreOptions,
	totalDecompressed *int64,
	summary *MigrationRestoreSummary,
) error {
	// Load all local accounts for user so mail-only restores work too.
	accounts, err := s.ListAccounts(ctx, userID)
	if err != nil {
		return err
	}
	accByEmail := make(map[string]*Account, len(accounts))
	accByID := make(map[uuid.UUID]*Account, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		key := strings.ToLower(strings.TrimSpace(a.Email))
		accByEmail[key] = a
		accByID[a.ID] = a
		if _, ok := state.accountIDByEmail[key]; !ok {
			state.accountIDByEmail[key] = a.ID
		}
	}
	var defaultAcc *Account
	if len(accounts) > 0 {
		defaultAcc = &accounts[0]
	}

	// Load existing label IDs by lower-case name.
	if existingLabels, lErr := s.ListLabels(ctx, userID); lErr == nil {
		for _, l := range existingLabels {
			k := strings.ToLower(strings.TrimSpace(l.Name))
			if _, ok := state.labelIDByName[k]; !ok {
				state.labelIDByName[k] = l.ID
			}
		}
	}

	// Index metadata by normalized RFCMessageID for fallback lookup.
	metaByRFCID := make(map[string][]*migrationMsgMeta)
	for i := range metas {
		m := &metas[i]
		if norm := NormalizeMessageID(m.RFCMessageID); norm != "" {
			metaByRFCID[norm] = append(metaByRFCID[norm], m)
		}
	}
	usedMeta := make(map[*migrationMsgMeta]bool, len(metas))

	resolveMeta := func(idx int, rfcID string) *migrationMsgMeta {
		if idx < len(metas) {
			cand := &metas[idx]
			if !usedMeta[cand] {
				candRFC := NormalizeMessageID(cand.RFCMessageID)
				if rfcID == "" || candRFC == "" || candRFC == rfcID {
					usedMeta[cand] = true
					return cand
				}
			}
		}
		if rfcID != "" {
			for _, cand := range metaByRFCID[rfcID] {
				if !usedMeta[cand] {
					usedMeta[cand] = true
					return cand
				}
			}
		}
		if idx < len(metas) && !usedMeta[&metas[idx]] {
			usedMeta[&metas[idx]] = true
			return &metas[idx]
		}
		return nil
	}

	rc, err := mboxFile.Open()
	if err != nil {
		return fmt.Errorf("mail.RestoreUserMigrationArchive: open mail.mbox: %w", err)
	}
	defer func() { _ = rc.Close() }()

	cumReader := &cumulativeBudgetReader{
		r:     rc,
		used:  totalDecompressed,
		limit: opts.MaxArchiveBytes,
	}

	folderCache := make(map[string]uuid.UUID)
	msgIdx := 0

	streamErr := streamMBOXReader(ctx, cumReader, opts.MaxMessages, func(msgBytes []byte, totalBytes int64, oversized bool) error {
		idx := msgIdx
		msgIdx++
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(bytes.TrimSpace(msgBytes)) == 0 {
			return nil
		}

		rfcID := extractHeaderMessageID(msgBytes)
		meta := resolveMeta(idx, rfcID)

		var targetAcc *Account
		if meta != nil {
			if a, ok := accByEmail[strings.ToLower(strings.TrimSpace(meta.AccountEmail))]; ok {
				targetAcc = a
			}
		}
		if targetAcc == nil {
			targetAcc = defaultAcc
		}
		if targetAcc == nil {
			summary.MessagesFailed++
			return nil
		}

		folderRole := "inbox"
		folderPath := "INBOX"
		isRead := true
		isStarred := false
		isDraft := false
		sentAt := dbx.NowUTC()
		if meta != nil {
			if strings.TrimSpace(meta.FolderRole) != "" {
				folderRole = strings.ToLower(strings.TrimSpace(meta.FolderRole))
			}
			if strings.TrimSpace(meta.FolderPath) != "" {
				folderPath = strings.TrimSpace(meta.FolderPath)
			}
			isRead = meta.IsRead
			isStarred = meta.IsStarred
			isDraft = meta.IsDraft
			if !meta.SentAt.IsZero() {
				sentAt = meta.SentAt.UTC()
			}
		}

		cacheKey := targetAcc.ID.String() + "|" + folderRole + "|" + folderPath
		folderID, ok := folderCache[cacheKey]
		if !ok {
			fid, fErr := s.ensureLocalFolderForRestore(ctx, userID, targetAcc.ID, folderRole, folderPath)
			if fErr != nil {
				summary.MessagesFailed++
				return nil
			}
			folderID = fid
			folderCache[cacheKey] = fid
		}

		inserted, iErr := s.ingestStreamedMessageWithResult(
			ctx, targetAcc, folderID, folderRole, 0,
			msgBytes, totalBytes, oversized, sentAt,
			isRead, isStarred, isDraft, true,
		)
		if iErr != nil {
			if errors.Is(iErr, ErrStorageQuotaExceeded) || errors.Is(iErr, context.Canceled) || errors.Is(iErr, context.DeadlineExceeded) {
				return iErr
			}
			summary.MessagesFailed++
			return nil
		}
		if inserted {
			summary.MessagesImported++
		} else {
			summary.MessagesSkipped++
		}

		if meta != nil {
			lookupRFC := rfcID
			if lookupRFC == "" {
				lookupRFC = NormalizeMessageID(meta.RFCMessageID)
			}
			if lookupRFC == "" {
				lookupRFC = syntheticOfflineMessageID(msgBytes)
			}
			s.reconcileRestoredMessageMeta(ctx, userID, targetAcc.ID, folderID, lookupRFC, meta, state.labelIDByName)
		}
		return nil
	})
	return streamErr
}

func (s *Service) reconcileRestoredMessageMeta(
	ctx context.Context,
	userID, accountID, folderID uuid.UUID,
	rfcMsgID string,
	meta *migrationMsgMeta,
	labelIDByName map[string]uuid.UUID,
) {
	if rfcMsgID == "" || meta == nil {
		return
	}
	var (
		msgID      uuid.UUID
		threadID   uuid.UUID
		curRead    bool
		curStarred bool
		curDraft   bool
	)
	if err := s.db.QueryRow(ctx, `
		SELECT id, thread_id, is_read, is_starred, is_draft
		FROM messages
		WHERE user_id = $1 AND account_id = $2 AND folder_id = $3 AND rfc_message_id = $4
		LIMIT 1
	`, userID, accountID, folderID, rfcMsgID).Scan(&msgID, &threadID, &curRead, &curStarred, &curDraft); err != nil {
		return
	}

	if curRead != meta.IsRead || curStarred != meta.IsStarred || curDraft != meta.IsDraft {
		if tx, err := s.db.Begin(ctx); err == nil {
			_, _ = tx.Exec(ctx, `
				UPDATE messages
				SET is_read = $1, is_starred = $2, is_draft = $3
				WHERE id = $4 AND user_id = $5
			`, meta.IsRead, meta.IsStarred, meta.IsDraft, msgID, userID)
			_ = recomputeThreadTx(ctx, tx, threadID)
			_ = tx.Commit(ctx)
		}
	}

	now := dbx.NowUTC()
	for _, rawName := range meta.LabelNames {
		lName := strings.TrimSpace(rawName)
		if lName == "" {
			continue
		}
		key := strings.ToLower(lName)
		lID, ok := labelIDByName[key]
		if !ok {
			if err := s.db.QueryRow(ctx, `
				INSERT INTO labels (id, user_id, name, color_hex, created_at)
				VALUES ($1, $2, $3, '#64748b', $4)
				ON CONFLICT (user_id, name) DO UPDATE SET name = EXCLUDED.name
				RETURNING id
			`, uuid.New(), userID, lName, now).Scan(&lID); err != nil {
				continue
			}
			labelIDByName[key] = lID
		}
		_, _ = s.db.Exec(ctx, `
			INSERT INTO message_labels (message_id, label_id)
			VALUES ($1, $2)
			ON CONFLICT DO NOTHING
		`, msgID, lID)
	}

	if strings.TrimSpace(meta.AICategory) != "" || meta.SnoozedUntil != nil || strings.TrimSpace(meta.ScreenerStatus) != "" {
		if strings.TrimSpace(meta.AICategory) != "" {
			_, _ = s.db.Exec(ctx, `UPDATE threads SET ai_category = $1, updated_at = $2 WHERE id = $3 AND user_id = $4`, strings.TrimSpace(meta.AICategory), now, threadID, userID)
		}
		if meta.SnoozedUntil != nil {
			_, _ = s.db.Exec(ctx, `UPDATE threads SET snoozed_until = $1, updated_at = $2 WHERE id = $3 AND user_id = $4`, meta.SnoozedUntil.UTC(), now, threadID, userID)
		}
		if strings.TrimSpace(meta.ScreenerStatus) != "" {
			_, _ = s.db.Exec(ctx, `UPDATE threads SET screener_status = $1, updated_at = $2 WHERE id = $3 AND user_id = $4`, strings.TrimSpace(meta.ScreenerStatus), now, threadID, userID)
		}
	}
}
