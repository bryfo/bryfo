package mail

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	netmail "net/mail"
	"strings"
	"testing"
	"time"

	"bryfo/internal/billing"

	"github.com/google/uuid"
)

func buildMigrationZip(t *testing.T, entries map[string]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, val := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		switch v := val.(type) {
		case []byte:
			if _, err := w.Write(v); err != nil {
				t.Fatalf("write zip entry %s: %v", name, err)
			}
		case string:
			if _, err := w.Write([]byte(v)); err != nil {
				t.Fatalf("write zip entry %s: %v", name, err)
			}
		default:
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Fatalf("encode zip entry %s: %v", name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func seedMigrationTestUser(t *testing.T, svc *Service, email, displayName string) uuid.UUID {
	t.Helper()
	uid := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := svc.db.Exec(context.Background(), `
		INSERT INTO users (id, email, password_hash, display_name, role, is_active, created_at, updated_at)
		VALUES ($1, $2, 'hash', $3, 'member', 1, $4, $4)
	`, uid, email, displayName, now); err != nil {
		t.Fatalf("seed user %s: %v", email, err)
	}
	return uid
}

func TestVaultArgon2idBoundsHardening(t *testing.T) {
	pass := "correct-horse-battery-staple"
	env, err := EncryptMigrationVault(&MigrationVaultPayload{ByokAPIKey: "sk-test"}, pass)
	if err != nil {
		t.Fatalf("EncryptMigrationVault: %v", err)
	}
	if env.MemoryKiB != 64*1024 || env.Time != 3 || env.Threads != 2 {
		t.Fatalf("expected emitter defaults 64MiB/3/2, got %+v", env)
	}

	cases := []struct {
		name string
		mod  func(e *MigrationVaultEnvelope)
	}{
		{"memory_above_128mib", func(e *MigrationVaultEnvelope) { e.MemoryKiB = 128*1024 + 1 }},
		{"memory_512mib_legacy", func(e *MigrationVaultEnvelope) { e.MemoryKiB = 512 * 1024 }},
		{"time_above_6", func(e *MigrationVaultEnvelope) { e.Time = 7 }},
		{"threads_above_4", func(e *MigrationVaultEnvelope) { e.Threads = 5 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := *env
			tc.mod(&bad)
			if _, err := DecryptMigrationVault(&bad, pass); !errors.Is(err, ErrInvalidMigrationPassphrase) {
				t.Fatalf("%s: expected ErrInvalidMigrationPassphrase, got %v", tc.name, err)
			}
		})
	}
}

func TestRestoreBYOKSSRFAndOriginChangeClearsKey(t *testing.T) {
	ctx := context.Background()
	d, svc, kr := openMigrationTestEnv(t)
	uid := seedMigrationTestUser(t, svc, "byok@example.com", "BYOK User")

	// Seed existing BYOK key bound to https://api.openai.example/v1.
	ver, enc, err := kr.Encrypt([]byte("sk-existing-secret-key"))
	if err != nil {
		t.Fatalf("encrypt existing key: %v", err)
	}
	now := time.Now().UTC()
	if _, err := d.Exec(ctx, `
		INSERT INTO user_ai_configs (user_id, mode, byok_base_url, byok_api_key_version, byok_api_key_enc, updated_at)
		VALUES ($1, 'byok', 'https://api.openai.example/v1', $2, $3, $4)
	`, uid, ver, enc, now); err != nil {
		t.Fatalf("seed user_ai_configs: %v", err)
	}

	// 1. SSRF URLs blocked when AllowPrivateAI=false.
	for _, badURL := range []string{
		"http://127.0.0.1:11434/v1",
		"http://10.0.0.1/v1",
		"http://169.254.169.254/latest/meta-data",
		"http://localhost:8080/v1",
		"https://user:pass@api.openai.example/v1",
	} {
		bundle := &migrationBundle{
			BundleVersion: 1,
			Scope:         ExportScopeConfigOnly,
			AIConfig: &migrationAIConfig{
				Mode:        "byok",
				ByokBaseURL: badURL,
			},
		}
		rawZip := buildMigrationZip(t, map[string]any{"bryfo_bundle.json": bundle})
		_, rErr := svc.RestoreUserMigrationArchive(ctx, uid, "ssrf.zip", bytes.NewReader(rawZip), MigrationRestoreOptions{
			RestoreConfig:  true,
			AllowPrivateAI: false,
		})
		if !errors.Is(rErr, ErrInvalidMigrationArchive) {
			t.Fatalf("expected SSRF rejection for %q, got %v", badURL, rErr)
		}
	}

	// 2. Same origin without new vault key preserves existing key.
	sameOrigin := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		AIConfig: &migrationAIConfig{
			Mode:          "byok",
			ByokBaseURL:   "https://api.openai.example:443/v1",
			ByokChatModel: "gpt-4o-mini",
		},
	}
	sumSame, err := svc.RestoreUserMigrationArchive(ctx, uid, "same.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json": sameOrigin,
	})), MigrationRestoreOptions{RestoreConfig: true})
	if err != nil {
		t.Fatalf("same-origin restore failed: %v", err)
	}
	if len(sumSame.Warnings) != 0 {
		t.Fatalf("unexpected warnings on same-origin restore: %v", sumSame.Warnings)
	}
	var gotEnc []byte
	if err := d.QueryRow(ctx, `SELECT byok_api_key_enc FROM user_ai_configs WHERE user_id = $1`, uid).Scan(&gotEnc); err != nil || len(gotEnc) == 0 {
		t.Fatalf("expected existing key preserved on same origin, got len=%d err=%v", len(gotEnc), err)
	}

	// 3. Different origin without new vault key CLEARS existing key (API_KEY_REQUIRED_ON_ORIGIN_CHANGE).
	diffOrigin := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		AIConfig: &migrationAIConfig{
			Mode:        "byok",
			ByokBaseURL: "https://attacker.example/v1",
		},
	}
	sumDiff, err := svc.RestoreUserMigrationArchive(ctx, uid, "diff.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json": diffOrigin,
	})), MigrationRestoreOptions{RestoreConfig: true})
	if err != nil {
		t.Fatalf("origin-change restore failed: %v", err)
	}
	if len(sumDiff.Warnings) == 0 || !strings.Contains(strings.Join(sumDiff.Warnings, " "), "API_KEY_REQUIRED_ON_ORIGIN_CHANGE") {
		t.Fatalf("expected API_KEY_REQUIRED_ON_ORIGIN_CHANGE warning, got %v", sumDiff.Warnings)
	}
	var clearedVer int
	var clearedEnc []byte
	if err := d.QueryRow(ctx, `SELECT byok_api_key_version, byok_api_key_enc FROM user_ai_configs WHERE user_id = $1`, uid).Scan(&clearedVer, &clearedEnc); err != nil {
		t.Fatalf("query cleared ai config: %v", err)
	}
	if clearedVer != 0 || len(clearedEnc) != 0 {
		t.Fatalf("expected old BYOK key cleared on origin change, got ver=%d len=%d", clearedVer, len(clearedEnc))
	}

	// 4. Local loopback allowed ONLY when AllowPrivateAI=true.
	localBundle := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		AIConfig: &migrationAIConfig{
			Mode:        "byok",
			ByokBaseURL: "http://127.0.0.1:11434/v1",
		},
	}
	if _, err := svc.RestoreUserMigrationArchive(ctx, uid, "local.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json": localBundle,
	})), MigrationRestoreOptions{RestoreConfig: true, AllowPrivateAI: true}); err != nil {
		t.Fatalf("expected loopback BYOK allowed when AllowPrivateAI=true, got %v", err)
	}
}

func TestRestoreMailServerSSRFPrivacyAndQuota(t *testing.T) {
	ctx := context.Background()
	d, svc, _ := openMigrationTestEnv(t)
	svc.SetAllowPrivateServers(false)
	uid := seedMigrationTestUser(t, svc, "sec@example.com", "Security User")

	// 1. Mail server SSRF rejection (and transactional rollback ensures labels aren't committed!).
	ssrfBundle := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		Labels:        []migrationLabel{{Name: "ShouldRollback", ColorHex: "#ff0000"}},
		Accounts: []migrationAccount{{
			Email:    "evil@example.com",
			IMAPHost: "127.0.0.1",
			IMAPPort: 993,
			SMTPHost: "smtp.example.com",
			SMTPPort: 465,
		}},
	}
	if _, err := svc.RestoreUserMigrationArchive(ctx, uid, "mail_ssrf.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json": ssrfBundle,
	})), MigrationRestoreOptions{RestoreConfig: true}); !errors.Is(err, ErrInvalidMigrationArchive) {
		t.Fatalf("expected mail server SSRF rejection, got %v", err)
	}
	var labelCnt int
	_ = d.QueryRow(ctx, `SELECT COUNT(*) FROM labels WHERE user_id = $1`, uid).Scan(&labelCnt)
	if labelCnt != 0 {
		t.Fatalf("expected 0 labels after rejected restore, got %d", labelCnt)
	}

	// 2. Privacy regex validation rejection (empty-matching RE2 and broad wildcard).
	for _, tc := range []struct {
		name string
		priv *migrationPrivacyConfig
	}{
		{
			name: "empty_matching_regex",
			priv: &migrationPrivacyConfig{
				Enabled:         true,
				Mode:            "obfuscate",
				CustomRulesJSON: json.RawMessage(`[{"id":"bad","name":"empty","pattern":"a*"}]`),
			},
		},
		{
			name: "broad_wildcard_allowlist",
			priv: &migrationPrivacyConfig{
				Enabled:       true,
				Mode:          "obfuscate",
				AllowlistJSON: json.RawMessage(`["*@*"]`),
			},
		},
	} {
		bundle := &migrationBundle{
			BundleVersion: 1,
			Scope:         ExportScopeConfigOnly,
			Privacy:       tc.priv,
		}
		if _, err := svc.RestoreUserMigrationArchive(ctx, uid, tc.name+".zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
			"bryfo_bundle.json": bundle,
		})), MigrationRestoreOptions{RestoreConfig: true}); !errors.Is(err, ErrInvalidMigrationArchive) {
			t.Fatalf("%s: expected ErrInvalidMigrationArchive, got %v", tc.name, err)
		}
	}

	// 3. Collection count cap rejection (accounts > 100).
	tooManyAccounts := make([]migrationAccount, maxRestoreAccounts+1)
	for i := range tooManyAccounts {
		tooManyAccounts[i] = migrationAccount{Email: "a@example.com", IMAPHost: "imap.example.com", SMTPHost: "smtp.example.com"}
	}
	capBundle := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		Accounts:      tooManyAccounts,
	}
	if _, err := svc.RestoreUserMigrationArchive(ctx, uid, "cap.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json": capBundle,
	})), MigrationRestoreOptions{RestoreConfig: true}); !errors.Is(err, ErrInvalidMigrationArchive) {
		t.Fatalf("expected collection cap rejection, got %v", err)
	}

	// 4. Privacy alias provider & endpoint validation.
	const pass = "Alias-Vault-Passphrase-2026"
	badAliasEnv, err := EncryptMigrationVault(&MigrationVaultPayload{
		AliasProvider: "unknown_provider",
		AliasEndpoint: "https://alias.example.com",
		AliasAPIKey:   "key-1",
	}, pass)
	if err != nil {
		t.Fatalf("EncryptMigrationVault: %v", err)
	}
	if _, err := svc.RestoreUserMigrationArchive(ctx, uid, "alias.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json":      &migrationBundle{BundleVersion: 1, Scope: ExportScopeConfigOnly},
		"credentials_vault.json": badAliasEnv,
	})), MigrationRestoreOptions{RestoreConfig: true, Passphrase: pass}); !errors.Is(err, ErrInvalidMigrationArchive) {
		t.Fatalf("expected unsupported alias provider rejection, got %v", err)
	}

	// 5. Cloud account quota enforcement rolls back full transaction.
	svc.SetAccountQuotaPolicy(func(ctx context.Context, userID uuid.UUID) (bool, int, error) {
		return false, 1, nil
	})
	quotaBundle := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		Labels:        []migrationLabel{{Name: "QuotaRollback", ColorHex: "#00ff00"}},
		Accounts: []migrationAccount{
			{Email: "one@example.com", IMAPHost: "imap.example.com", IMAPPort: 993, SMTPHost: "smtp.example.com", SMTPPort: 465},
			{Email: "two@example.com", IMAPHost: "imap.example.com", IMAPPort: 993, SMTPHost: "smtp.example.com", SMTPPort: 465},
		},
	}
	if _, err := svc.RestoreUserMigrationArchive(ctx, uid, "quota.zip", bytes.NewReader(buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json": quotaBundle,
	})), MigrationRestoreOptions{RestoreConfig: true}); !errors.Is(err, billing.ErrAccountQuotaExceeded) {
		t.Fatalf("expected ErrAccountQuotaExceeded, got %v", err)
	}
	var accCnt, lblCnt int
	_ = d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, uid).Scan(&accCnt)
	_ = d.QueryRow(ctx, `SELECT COUNT(*) FROM labels WHERE user_id = $1`, uid).Scan(&lblCnt)
	if accCnt != 0 || lblCnt != 0 {
		t.Fatalf("expected full rollback on quota exceeded, got accounts=%d labels=%d", accCnt, lblCnt)
	}
}

func TestRestoreLocalWorkspaceNameAndUnlockTriggersOnAdded(t *testing.T) {
	ctx := context.Background()
	d, svc, kr := openMigrationTestEnv(t)
	uid := seedMigrationTestUser(t, svc, "local@bryfo.local", "Local Workspace")

	var addedEmails []string
	svc.onAdded = func(acc Account) {
		addedEmails = append(addedEmails, acc.Email)
	}

	// Seed an existing auth_required account.
	now := time.Now().UTC()
	phVer, phEnc, err := kr.Encrypt([]byte("{}"))
	if err != nil {
		t.Fatalf("encrypt placeholder: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO mail_accounts (
			id, user_id, email, display_name, provider_preset, auth_type,
			imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
			username, secret_key_version, secret_enc, sync_status, created_at, updated_at
		) VALUES (
			$1, $2, 'resume@example.com', 'Resume', 'custom', 'password',
			'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls',
			'resume@example.com', $3, $4, 'auth_required', $5, $5
		)
	`, uuid.New(), uid, phVer, phEnc, now); err != nil {
		t.Fatalf("seed auth_required account: %v", err)
	}

	const pass = "Unlock-Existing-Account-2026"
	vaultEnv, err := EncryptMigrationVault(&MigrationVaultPayload{
		Accounts: []MigrationVaultAccount{{
			Email:      "resume@example.com",
			AuthType:   "password",
			SecretJSON: json.RawMessage(`{"password":"unlocked-password"}`),
		}},
	}, pass)
	if err != nil {
		t.Fatalf("EncryptMigrationVault: %v", err)
	}

	bundle := &migrationBundle{
		BundleVersion: 1,
		Scope:         ExportScopeConfigOnly,
		User:          &migrationUserPrefs{DisplayName: "Alice Real Name", ScreenerEnabled: true},
		Accounts: []migrationAccount{{
			Email:        "resume@example.com",
			DisplayName:  "Resume",
			IMAPHost:     "imap.example.com",
			IMAPPort:     993,
			IMAPSecurity: "tls",
			SMTPHost:     "smtp.example.com",
			SMTPPort:     465,
			SMTPSecurity: "tls",
		}},
	}
	rawZip := buildMigrationZip(t, map[string]any{
		"bryfo_bundle.json":      bundle,
		"credentials_vault.json": vaultEnv,
		"manifest.json":          map[string]any{"omitted_remote_attachments": 7},
	})
	sum, err := svc.RestoreUserMigrationArchive(ctx, uid, "unlock.zip", bytes.NewReader(rawZip), MigrationRestoreOptions{
		RestoreConfig: true,
		Passphrase:    pass,
	})
	if err != nil {
		t.Fatalf("restore unlock failed: %v", err)
	}
	if sum.OmittedRemoteAttachments != 7 {
		t.Fatalf("expected OmittedRemoteAttachments=7, got %d", sum.OmittedRemoteAttachments)
	}

	var dispName string
	if err := d.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, uid).Scan(&dispName); err != nil {
		t.Fatalf("query display_name: %v", err)
	}
	if dispName != "Alice Real Name" {
		t.Fatalf("expected Local Workspace overwritten with Alice Real Name, got %q", dispName)
	}
	if len(addedEmails) != 1 || addedEmails[0] != "resume@example.com" {
		t.Fatalf("expected onAdded called for unlocked auth_required account, got %v", addedEmails)
	}
}

func TestSynthesizeRFC2822UTF8HeadersAndLimitFormatting(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	raw := synthesizeRichRFC2822Message(
		"张三",
		"zhangsan@example.com",
		[]Address{{Email: "alice@example.com"}},
		nil,
		"你好，世界 — Q4 报告",
		"utf8-msg@example.com",
		"",
		nil,
		now,
		"正文内容",
		"",
		nil,
	)

	if !bytes.Contains(raw, []byte("Subject: =?utf-8?q?")) {
		t.Fatalf("expected RFC 2047 Q-encoded Subject header, got:\n%s", string(raw))
	}
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse synthesized message: %v", err)
	}
	fromAddr, err := netmail.ParseAddress(msg.Header.Get("From"))
	if err != nil || fromAddr.Address != "zhangsan@example.com" || fromAddr.Name != "张三" {
		t.Fatalf("unexpected parsed From header %q: addr=%+v err=%v", msg.Header.Get("From"), fromAddr, err)
	}

	if got := formatArchiveTooLargeErr(256 << 20).Error(); !strings.Contains(got, "256 MiB") {
		t.Fatalf("expected 256 MiB in error, got %q", got)
	}
	if got := formatArchiveTooLargeErr(2 << 30).Error(); !strings.Contains(got, "2 GiB") {
		t.Fatalf("expected 2 GiB in error, got %q", got)
	}
}
