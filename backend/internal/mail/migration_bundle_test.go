package mail

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/storage"

	"github.com/google/uuid"
)

func TestMigrationVaultRoundTripAndErrors(t *testing.T) {
	payload := &MigrationVaultPayload{
		Accounts: []MigrationVaultAccount{
			{Email: "alice@example.com", AuthType: "password", SecretJSON: json.RawMessage(`{"password":"super-secret-imap-pw"}`)},
		},
		ByokAPIKey:    "sk-byok-secret-value-123",
		AliasProvider: "simplelogin",
		AliasEndpoint: "https://alias.example.com",
		AliasAPIKey:   "sl-api-secret-456",
	}

	// Short passphrase rejected
	if _, err := EncryptMigrationVault(payload, "too-short"); !errors.Is(err, ErrPassphraseTooShort) {
		t.Fatalf("expected ErrPassphraseTooShort, got %v", err)
	}
	if _, err := EncryptMigrationVault(payload, "   short   "); !errors.Is(err, ErrPassphraseTooShort) {
		t.Fatalf("expected ErrPassphraseTooShort for whitespace-padded short passphrase, got %v", err)
	}

	pass := "correct-horse-battery-staple"
	env, err := EncryptMigrationVault(payload, pass)
	if err != nil {
		t.Fatalf("EncryptMigrationVault: %v", err)
	}
	if env.Version != 1 || env.KDF != "argon2id" || env.Time != 3 || env.MemoryKiB != 64*1024 || env.Threads != 2 {
		t.Fatalf("unexpected envelope metadata: %+v", env)
	}

	// Round-trip decrypt
	got, err := DecryptMigrationVault(env, pass)
	if err != nil {
		t.Fatalf("DecryptMigrationVault: %v", err)
	}
	if len(got.Accounts) != 1 || got.Accounts[0].Email != "alice@example.com" || got.ByokAPIKey != "sk-byok-secret-value-123" || got.AliasAPIKey != "sl-api-secret-456" {
		t.Fatalf("decrypted payload mismatch: %+v", got)
	}

	// Wrong passphrase rejected without leaking secret
	if _, err := DecryptMigrationVault(env, "wrong-passphrase-12345"); !errors.Is(err, ErrInvalidMigrationPassphrase) {
		t.Fatalf("expected ErrInvalidMigrationPassphrase, got %v", err)
	} else if strings.Contains(err.Error(), "wrong-passphrase") || strings.Contains(err.Error(), "sk-byok") {
		t.Fatalf("error leaked sensitive info: %v", err)
	}

	// Tampered ciphertext rejected
	ct, _ := base64.StdEncoding.DecodeString(env.CiphertextB64)
	ct[0] ^= 0xff
	tampered := *env
	tampered.CiphertextB64 = base64.StdEncoding.EncodeToString(ct)
	if _, err := DecryptMigrationVault(&tampered, pass); !errors.Is(err, ErrInvalidMigrationPassphrase) {
		t.Fatalf("expected ErrInvalidMigrationPassphrase on tampered ciphertext, got %v", err)
	}
}

func openMigrationTestEnv(t *testing.T) (dbx.DB, *Service, *crypto.KeyRing) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dsn := "sqlite://" + filepath.Join(tmp, "migration_test.db")
	d, err := dbx.Open(ctx, dsn, dbx.OpenOptions{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := db.MigrateDB(ctx, d, nil); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	rawKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x55}, 32))
	kr, err := crypto.NewKeyRing("v1:" + rawKey)
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	localStore, err := storage.NewLocalStore(filepath.Join(tmp, "blobs"))
	if err != nil {
		t.Fatalf("local store: %v", err)
	}
	dedup := storage.NewDedupStoreWithDB(localStore, d, nil)
	svc := NewServiceWithDB(d, nil, kr, dedup, nil, slog.Default())
	return d, svc, kr
}

func TestMigrationBundleExportAndRestoreEndToEnd(t *testing.T) {
	ctx := context.Background()
	d, svc, kr := openMigrationTestEnv(t)
	now := time.Now().UTC().Truncate(time.Second)

	const (
		acc1Secret    = "imap-password-one-secret"
		acc2Secret    = "imap-password-two-secret"
		byokSecret    = "sk-byok-migration-secret-999"
		aliasSecret   = "alias-api-secret-token-777"
		vaultPass     = "Migrate-Vault-2026!"
	)

	// Seed source user with all 12 personal data domains + privacy_alias_configs.
	srcUserID := uuid.New()
	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, display_name, role, is_active, screener_enabled, settings_json, created_at, updated_at)
		VALUES ($1, 'src@example.com', 'hash', 'Source User', 'member', 1, 1, $2, $3, $3)
	`, srcUserID, json.RawMessage(`{"theme":"dark","density":"compact"}`), now); err != nil {
		t.Fatalf("seed src user: %v", err)
	}

	seedAccount := func(email, disp, pw, color string) (*Account, map[string]uuid.UUID) {
		secBytes, _ := json.Marshal(AccountSecret{Password: pw})
		ver, enc, err := kr.Encrypt(secBytes)
		if err != nil {
			t.Fatalf("encrypt account secret: %v", err)
		}
		accID := uuid.New()
		if _, err := d.Exec(ctx, `
			INSERT INTO mail_accounts (
				id, user_id, email, display_name, provider_preset, auth_type,
				imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
				username, secret_key_version, secret_enc, server_saves_sent, color_hex,
				sync_status, signature_html, signature_text, send_as_aliases, undo_send_seconds,
				created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, 'custom', 'password',
				'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls',
				$3, $5, $6, 1, $7,
				'idle', '<p>Sig</p>', 'Sig', $8, 12,
				$9, $9
			)
		`, accID, srcUserID, email, disp, ver, enc, color, json.RawMessage(`["alias@example.com"]`), now); err != nil {
			t.Fatalf("seed account %s: %v", email, err)
		}
		folders := make(map[string]uuid.UUID)
		for _, f := range []struct{ role, path, name string }{
			{"inbox", "INBOX", "Inbox"},
			{"sent", "Sent", "Sent"},
			{"archive", "Archive", "Archive"},
		} {
			fid := uuid.New()
			if _, err := d.Exec(ctx, `
				INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
				VALUES ($1, $2, $3, $4, $5, $6)
			`, fid, srcUserID, accID, f.path, f.name, f.role); err != nil {
				t.Fatalf("seed folder: %v", err)
			}
			folders[f.role] = fid
		}
		acc, _, err := svc.GetAccountWithSecret(ctx, srcUserID, accID)
		if err != nil {
			t.Fatalf("get seeded account: %v", err)
		}
		return acc, folders
	}

	acc1, acc1Folders := seedAccount("work@example.com", "Work", acc1Secret, "#3b82f6")
	acc2, acc2Folders := seedAccount("home@example.com", "Home", acc2Secret, "#10b981")

	// Labels
	lblVIP, err := svc.CreateLabel(ctx, srcUserID, "VIP", "#ef4444")
	if err != nil {
		t.Fatalf("create VIP label: %v", err)
	}
	lblTax, err := svc.CreateLabel(ctx, srcUserID, "Tax", "#f59e0b")
	if err != nil {
		t.Fatalf("create Tax label: %v", err)
	}

	// Mail rule referencing VIP label by UUID
	if _, err := svc.CreateMailRule(ctx, srcUserID, MailRuleInput{
		Name:       "Tag VIP senders",
		MatchMode:  "all",
		Conditions: []RuleCondition{{Field: "from", Operator: "contains", Value: "vip@boss.example"}},
		Actions:    []RuleAction{{Type: "add_label", Value: lblVIP.ID.String()}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}

	// Template
	if _, err := d.Exec(ctx, `
		INSERT INTO mail_templates (id, user_id, name, subject, body_html, created_at, updated_at)
		VALUES ($1, $2, 'Weekly Update', 'Weekly Status', '<p>Hello team</p>', $3, $3)
	`, uuid.New(), srcUserID, now); err != nil {
		t.Fatalf("seed template: %v", err)
	}

	// Contact
	if _, err := d.Exec(ctx, `
		INSERT INTO contacts (id, user_id, email, display_name, interaction_count, last_contacted_at, notes, created_at, updated_at)
		VALUES ($1, $2, 'carol@partner.example', 'Carol', 17, $3, 'Key partner', $3, $3)
	`, uuid.New(), srcUserID, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	// Trusted, screener, unsubscribed
	if _, err := d.Exec(ctx, `
		INSERT INTO trusted_senders (id, user_id, sender_pattern, created_at) VALUES ($1, $2, '@trusted.example', $3)
	`, uuid.New(), srcUserID, now); err != nil {
		t.Fatalf("seed trusted: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO screener_senders (id, user_id, sender_match, decision, display_name, sample_subj, created_at, updated_at)
		VALUES ($1, $2, 'allowed@new.example', 'allow', 'Allowed Sender', 'Hi there', $3, $3)
	`, uuid.New(), srcUserID, now); err != nil {
		t.Fatalf("seed screener: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO unsubscribed_senders (user_id, sender_email, method, unsubscribed_at)
		VALUES ($1, 'spammy@list.example', 'one_click', $2)
	`, srcUserID, now); err != nil {
		t.Fatalf("seed unsubscribed: %v", err)
	}

	// Privacy overlay
	if _, err := d.Exec(ctx, `
		INSERT INTO user_privacy_configs (user_id, enabled, mode, allowlist_json, custom_rules_json, updated_at)
		VALUES ($1, 1, 'redact', $2, $3, $4)
	`, srcUserID, json.RawMessage(`["safe@example.com"]`), json.RawMessage(`[{"id":"r1","pattern":"ACME-\\d+"}]`), now); err != nil {
		t.Fatalf("seed privacy config: %v", err)
	}

	// AI config with encrypted BYOK key
	byokVer, byokEnc, err := kr.Encrypt([]byte(byokSecret))
	if err != nil {
		t.Fatalf("encrypt byok key: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO user_ai_configs (
			user_id, mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
			byok_chat_model, byok_classify_model, byok_user_agent,
			writing_style_enabled, writing_style_profile, auto_predraft_enabled, digest_enabled, updated_at
		) VALUES (
			$1, 'byok', 'gpt-site', 'https://api.openai.example/v1', $2, $3,
			'gpt-chat', 'gpt-mini', 'BryfoTest/1.0',
			1, 'Concise and direct', 1, 1, $4
		)
	`, srcUserID, byokVer, byokEnc, now); err != nil {
		t.Fatalf("seed ai config: %v", err)
	}

	// Privacy alias config with encrypted API key
	aliasVer, aliasEnc, err := kr.Encrypt([]byte(aliasSecret))
	if err != nil {
		t.Fatalf("encrypt alias key: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO privacy_alias_configs (user_id, provider, endpoint, api_key_version, api_key_enc, updated_at)
		VALUES ($1, 'simplelogin', 'https://sl.example.com', $2, $3, $4)
	`, srcUserID, aliasVer, aliasEnc, now); err != nil {
		t.Fatalf("seed alias config: %v", err)
	}

	// Messages across inbox, sent, archive
	ingestMsg := func(acc *Account, folderID uuid.UUID, role, rfcID, from, to, subj, body string, isRead, isStarred bool) {
		raw := []byte("From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subj + "\r\nMessage-ID: <" + rfcID + ">\r\nDate: " + now.Format(time.RFC1123Z) + "\r\n\r\n" + body + "\r\n")
		ins, err := svc.ingestStreamedMessageWithResult(ctx, acc, folderID, role, 0, raw, int64(len(raw)), false, now, isRead, isStarred, false, true)
		if err != nil || !ins {
			t.Fatalf("ingest %s: ins=%v err=%v", rfcID, ins, err)
		}
	}
	ingestMsg(acc1, acc1Folders["inbox"], "inbox", "work-inbox-1@example.com", "boss@corp.example", "work@example.com", "Q4 Roadmap", "Please review Q4 plan.", false, true)
	ingestMsg(acc1, acc1Folders["sent"], "sent", "work-sent-1@example.com", "work@example.com", "boss@corp.example", "Re: Q4 Roadmap", "Reviewed and approved.", true, false)
	ingestMsg(acc2, acc2Folders["archive"], "archive", "home-arch-1@example.com", "irs@gov.example", "home@example.com", "2025 Tax Receipt", "Receipt attached summary.", true, true)

	// Attach labels to messages and a note to work-inbox-1 thread
	var workInboxMsgID, workInboxThreadID, homeArchMsgID uuid.UUID
	if err := d.QueryRow(ctx, `SELECT id, thread_id FROM messages WHERE user_id = $1 AND rfc_message_id = 'work-inbox-1@example.com'`, srcUserID).Scan(&workInboxMsgID, &workInboxThreadID); err != nil {
		t.Fatalf("lookup work inbox msg: %v", err)
	}
	if err := d.QueryRow(ctx, `SELECT id FROM messages WHERE user_id = $1 AND rfc_message_id = 'home-arch-1@example.com'`, srcUserID).Scan(&homeArchMsgID); err != nil {
		t.Fatalf("lookup home archive msg: %v", err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO message_labels (message_id, label_id) VALUES ($1, $2)`, workInboxMsgID, lblVIP.ID); err != nil {
		t.Fatalf("label work msg: %v", err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO message_labels (message_id, label_id) VALUES ($1, $2)`, homeArchMsgID, lblTax.ID); err != nil {
		t.Fatalf("label home msg: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO mail_notes (id, user_id, thread_id, content, color, is_pinned, created_at, updated_at)
		VALUES ($1, $2, $3, 'Follow up next Tuesday', 'amber', 1, $4, $4)
	`, uuid.New(), srcUserID, workInboxThreadID, now); err != nil {
		t.Fatalf("seed note: %v", err)
	}

	// ---------- Test A: config_only export WITHOUT credentials ----------
	var cfgZip bytes.Buffer
	if err := svc.ExportUserMigrationArchive(ctx, srcUserID, &cfgZip, MigrationExportOptions{
		Scope:              ExportScopeConfigOnly,
		IncludeCredentials: false,
	}); err != nil {
		t.Fatalf("Export config_only: %v", err)
	}

	// Verify ZERO plaintext secrets appear anywhere in zip entries (and mail.mbox absent).
	zr, err := zip.NewReader(bytes.NewReader(cfgZip.Bytes()), int64(cfgZip.Len()))
	if err != nil {
		t.Fatalf("open config_only zip: %v", err)
	}
	for _, zf := range zr.File {
		if zf.Name == "mail.mbox" || zf.Name == "credentials_vault.json" {
			t.Fatalf("config_only without creds must not include %s", zf.Name)
		}
		rc, _ := zf.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		for _, secret := range []string{acc1Secret, acc2Secret, byokSecret, aliasSecret} {
			if bytes.Contains(b, []byte(secret)) {
				t.Fatalf("plaintext secret leaked in %s", zf.Name)
			}
		}
	}

	dstUserA := uuid.New()
	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, display_name, role, is_active, created_at, updated_at)
		VALUES ($1, 'dsta@example.com', 'hash', 'User', 'member', 1, $2, $2)
	`, dstUserA, now); err != nil {
		t.Fatalf("seed dstUserA: %v", err)
	}
	sumA, err := svc.RestoreUserMigrationArchive(ctx, dstUserA, "config.zip", bytes.NewReader(cfgZip.Bytes()), MigrationRestoreOptions{
		RestoreConfig: true,
		RestoreMail:   true,
	})
	if err != nil {
		t.Fatalf("Restore config_only: %v", err)
	}
	if sumA.AccountsCreated != 2 || sumA.AccountsCredentialsRestored != 0 || len(sumA.AuthRequiredAccounts) != 2 {
		t.Fatalf("unexpected account restore summary A: %+v", sumA)
	}
	if sumA.MessagesImported != 0 || sumA.LabelsRestored != 2 || sumA.RulesRestored != 1 || sumA.TemplatesRestored != 1 ||
		sumA.ContactsRestored < 1 || sumA.TrustedSendersRestored != 1 || sumA.ScreenerSendersRestored != 1 ||
		sumA.UnsubscribedRestored != 1 || !sumA.PrivacyRestored || !sumA.AIConfigRestored || sumA.AIKeyRestored || sumA.AliasKeyRestored {
		t.Fatalf("unexpected config_only summary A: %+v", sumA)
	}
	var carolCount int
	var carolNotes string
	if err := d.QueryRow(ctx, `SELECT interaction_count, notes FROM contacts WHERE user_id = $1 AND email = 'carol@partner.example'`, dstUserA).Scan(&carolCount, &carolNotes); err != nil || carolCount != 17 || carolNotes != "Key partner" {
		t.Fatalf("carol contact mismatch on dstUserA: count=%d notes=%q err=%v", carolCount, carolNotes, err)
	}
	var dstADisp string
	var dstAScreener bool
	if err := d.QueryRow(ctx, `SELECT display_name, screener_enabled FROM users WHERE id = $1`, dstUserA).Scan(&dstADisp, &dstAScreener); err != nil {
		t.Fatalf("query dstUserA: %v", err)
	}
	if dstADisp != "Source User" || !dstAScreener {
		t.Fatalf("expected user prefs restored, got display=%q screener=%v", dstADisp, dstAScreener)
	}

	// Verify restored rule remapped VIP UUID to target user's new VIP label ID.
	var dstAVIPID uuid.UUID
	if err := d.QueryRow(ctx, `SELECT id FROM labels WHERE user_id = $1 AND name = 'VIP'`, dstUserA).Scan(&dstAVIPID); err != nil {
		t.Fatalf("query dstA VIP label: %v", err)
	}
	var dstARuleActsRaw json.RawMessage
	if err := d.QueryRow(ctx, `SELECT actions FROM mail_rules WHERE user_id = $1 AND name = 'Tag VIP senders'`, dstUserA).Scan(&dstARuleActsRaw); err != nil {
		t.Fatalf("query dstA rule: %v", err)
	}
	var dstARuleActs []RuleAction
	if err := json.Unmarshal(dstARuleActsRaw, &dstARuleActs); err != nil || len(dstARuleActs) != 1 || dstARuleActs[0].Value != dstAVIPID.String() {
		t.Fatalf("expected rule label UUID remapped to %s, got %s", dstAVIPID, string(dstARuleActsRaw))
	}

	// ---------- Test B: full export WITH passphrase ----------
	var fullZip bytes.Buffer
	if err := svc.ExportUserMigrationArchive(ctx, srcUserID, &fullZip, MigrationExportOptions{
		Scope:              ExportScopeFull,
		IncludeCredentials: true,
		Passphrase:         vaultPass,
	}); err != nil {
		t.Fatalf("Export full with creds: %v", err)
	}

	// Verify zero plaintext secrets in full zip too
	zrFull, err := zip.NewReader(bytes.NewReader(fullZip.Bytes()), int64(fullZip.Len()))
	if err != nil {
		t.Fatalf("open full zip: %v", err)
	}
	for _, zf := range zrFull.File {
		rc, _ := zf.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		for _, secret := range []string{acc1Secret, acc2Secret, byokSecret, aliasSecret} {
			if bytes.Contains(b, []byte(secret)) {
				t.Fatalf("plaintext secret leaked in full zip entry %s", zf.Name)
			}
		}
	}

	dstUserB := uuid.New()
	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, display_name, role, is_active, created_at, updated_at)
		VALUES ($1, 'dstb@example.com', 'hash', 'User', 'member', 1, $2, $2)
	`, dstUserB, now); err != nil {
		t.Fatalf("seed dstUserB: %v", err)
	}

	// Wrong passphrase fails with ErrInvalidMigrationPassphrase WITHOUT mutating DB.
	if _, err := svc.RestoreUserMigrationArchive(ctx, dstUserB, "full.zip", bytes.NewReader(fullZip.Bytes()), MigrationRestoreOptions{
		RestoreConfig: true,
		RestoreMail:   true,
		Passphrase:    "wrong-password-12345",
	}); !errors.Is(err, ErrInvalidMigrationPassphrase) {
		t.Fatalf("expected ErrInvalidMigrationPassphrase, got %v", err)
	}
	var cntAfterFail int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, dstUserB).Scan(&cntAfterFail); err != nil || cntAfterFail != 0 {
		t.Fatalf("expected 0 accounts after wrong passphrase, got %d (err=%v)", cntAfterFail, err)
	}

	// Correct passphrase restores everything.
	sumB, err := svc.RestoreUserMigrationArchive(ctx, dstUserB, "full.zip", bytes.NewReader(fullZip.Bytes()), MigrationRestoreOptions{
		RestoreConfig: true,
		RestoreMail:   true,
		Passphrase:    vaultPass,
	})
	if err != nil {
		t.Fatalf("Restore full with creds: %v", err)
	}
	if !sumB.HasCredentialsVault || !sumB.CredentialsUnlocked {
		t.Fatalf("expected vault unlocked, got %+v", sumB)
	}
	if sumB.AccountsCreated != 2 || sumB.AccountsCredentialsRestored != 2 || len(sumB.AuthRequiredAccounts) != 0 {
		t.Fatalf("unexpected account creds summary B: %+v", sumB)
	}
	if !sumB.AIKeyRestored || !sumB.AliasKeyRestored || sumB.MessagesImported != 3 || sumB.NotesRestored != 1 {
		t.Fatalf("unexpected full summary B: %+v", sumB)
	}

	// Verify decrypted account secrets, BYOK key, and alias key on dstUserB.
	dstBAccounts, err := svc.ListAccounts(ctx, dstUserB)
	if err != nil || len(dstBAccounts) != 2 {
		t.Fatalf("list dstB accounts: %v (len=%d)", err, len(dstBAccounts))
	}
	for _, a := range dstBAccounts {
		_, sec, err := svc.GetAccountWithSecret(ctx, dstUserB, a.ID)
		if err != nil {
			t.Fatalf("GetAccountWithSecret %s: %v", a.Email, err)
		}
		if a.Email == "work@example.com" && sec.Password != acc1Secret {
			t.Fatalf("wrong restored password for work: %q", sec.Password)
		}
		if a.Email == "home@example.com" && sec.Password != acc2Secret {
			t.Fatalf("wrong restored password for home: %q", sec.Password)
		}
	}
	var bByokVer, bAliasVer int
	var bByokEnc, bAliasEnc []byte
	if err := d.QueryRow(ctx, `SELECT byok_api_key_version, byok_api_key_enc FROM user_ai_configs WHERE user_id = $1`, dstUserB).Scan(&bByokVer, &bByokEnc); err != nil {
		t.Fatalf("query dstB ai key: %v", err)
	}
	if dec, err := kr.Decrypt(bByokVer, bByokEnc); err != nil || string(dec) != byokSecret {
		t.Fatalf("wrong restored BYOK key: %q err=%v", string(dec), err)
	}
	if err := d.QueryRow(ctx, `SELECT api_key_version, api_key_enc FROM privacy_alias_configs WHERE user_id = $1`, dstUserB).Scan(&bAliasVer, &bAliasEnc); err != nil {
		t.Fatalf("query dstB alias key: %v", err)
	}
	if dec, err := kr.Decrypt(bAliasVer, bAliasEnc); err != nil || string(dec) != aliasSecret {
		t.Fatalf("wrong restored alias key: %q err=%v", string(dec), err)
	}

	// Verify restored messages' folders, read/starred flags, labels, and notes.
	var inboxRead, inboxStarred bool
	var inboxRole string
	if err := d.QueryRow(ctx, `
		SELECT f.role, m.is_read, m.is_starred
		FROM messages m JOIN folders f ON f.id = m.folder_id
		WHERE m.user_id = $1 AND m.rfc_message_id = 'work-inbox-1@example.com'
	`, dstUserB).Scan(&inboxRole, &inboxRead, &inboxStarred); err != nil {
		t.Fatalf("query restored work inbox msg: %v", err)
	}
	if inboxRole != "inbox" || inboxRead || !inboxStarred {
		t.Fatalf("work-inbox-1 mismatch: role=%s read=%v starred=%v", inboxRole, inboxRead, inboxStarred)
	}
	var archRole string
	var archLabels int
	if err := d.QueryRow(ctx, `
		SELECT f.role, (SELECT COUNT(*) FROM message_labels ml JOIN labels l ON l.id = ml.label_id WHERE ml.message_id = m.id AND l.name = 'Tax')
		FROM messages m JOIN folders f ON f.id = m.folder_id
		WHERE m.user_id = $1 AND m.rfc_message_id = 'home-arch-1@example.com'
	`, dstUserB).Scan(&archRole, &archLabels); err != nil {
		t.Fatalf("query restored home archive msg: %v", err)
	}
	if archRole != "archive" || archLabels != 1 {
		t.Fatalf("home-arch-1 mismatch: role=%s taxLabels=%d", archRole, archLabels)
	}
	var noteContent string
	if err := d.QueryRow(ctx, `SELECT content FROM mail_notes WHERE user_id = $1`, dstUserB).Scan(&noteContent); err != nil || noteContent != "Follow up next Tuesday" {
		t.Fatalf("restored note mismatch: %q err=%v", noteContent, err)
	}

	// ---------- Test C: Second restore is fully idempotent ----------
	sumC, err := svc.RestoreUserMigrationArchive(ctx, dstUserB, "full.zip", bytes.NewReader(fullZip.Bytes()), MigrationRestoreOptions{
		RestoreConfig: true,
		RestoreMail:   true,
		Passphrase:    vaultPass,
	})
	if err != nil {
		t.Fatalf("Second restore (idempotency): %v", err)
	}
	if sumC.AccountsCreated != 0 || sumC.AccountsUpdated != 2 || sumC.MessagesImported != 0 || sumC.MessagesSkipped != 3 {
		t.Fatalf("expected idempotent second restore, got %+v", sumC)
	}

	for _, check := range []struct {
		table string
		want  int
	}{
		{"mail_accounts", 2},
		{"labels", 2},
		{"mail_rules", 1},
		{"mail_templates", 1},
		{"contacts", sumB.ContactsRestored},
		{"trusted_senders", 1},
		{"screener_senders", 1},
		{"unsubscribed_senders", 1},
		{"messages", 3},
		{"mail_notes", 1},
	} {
		var got int
		if err := d.QueryRow(ctx, "SELECT COUNT(*) FROM "+check.table+" WHERE user_id = $1", dstUserB).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", check.table, err)
		}
		if got != check.want {
			t.Fatalf("idempotency check %s: got %d, want %d", check.table, got, check.want)
		}
	}
}
