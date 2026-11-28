package mailserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/mail"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MailBridge abstracts the narrow operations mailserver needs from mail.Service
// without introducing a circular package import.
type MailBridge interface {
	CreateManagedAccountTx(ctx context.Context, tx pgx.Tx, in mail.ManagedAccountCreateInput) (*mail.Account, error)
	DeleteManagedAccountLocal(ctx context.Context, userID, accountID uuid.UUID) error
	SetManagedAccountSyncStatus(ctx context.Context, userID, accountID uuid.UUID, syncStatus string, stopIDLE bool) error
	NotifyManagedAccountReady(ctx context.Context, acc mail.Account)
}

type Service struct {
	db            *pgxpool.Pool
	settingsSt    *settings.Store
	keyring       *crypto.KeyRing
	cfg           *config.Config
	billingSvc    *billing.Service
	mailBridge    MailBridge
	logger        *slog.Logger
	resolver      DNSResolver
	clientFactory ClientFactory
	probeFn       func(ctx context.Context, service string, ep Endpoint, defaultServerName string, allowPrivate bool) ConnectionCheck

	wakeCh     chan struct{}
	mu         sync.Mutex
	workerStop context.CancelFunc
	workerWG   sync.WaitGroup
}

func NewService(
	db *pgxpool.Pool,
	settingsSt *settings.Store,
	keyring *crypto.KeyRing,
	cfg *config.Config,
	billingSvc *billing.Service,
	mailBridge MailBridge,
	logger *slog.Logger,
) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg == nil {
		cfg = &config.Config{DeploymentMode: "self_hosted"}
	}
	return &Service{
		db:         db,
		settingsSt: settingsSt,
		keyring:    keyring,
		cfg:        cfg,
		billingSvc: billingSvc,
		mailBridge: mailBridge,
		logger:     logger,
		resolver:   DefaultDNSResolver(),
		clientFactory: func(mc Config, secret string, allowPrivate bool) (UpstreamClient, error) {
			return NewStalwartJMAPClient(mc, secret, allowPrivate)
		},
		probeFn: ProbeMailProtocol,
		wakeCh:  make(chan struct{}, 16),
	}
}

func (s *Service) SetDNSResolver(r DNSResolver) {
	if r != nil {
		s.resolver = r
	}
}

func (s *Service) SetClientFactory(f ClientFactory) {
	if f != nil {
		s.clientFactory = f
	}
}

func (s *Service) SetProbeFunc(fn func(ctx context.Context, service string, ep Endpoint, defaultServerName string, allowPrivate bool) ConnectionCheck) {
	if fn != nil {
		s.probeFn = fn
	}
}

func (s *Service) triggerWake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *Service) deploymentMode() string {
	if s.cfg != nil && s.cfg.IsCloud() {
		return "cloud"
	}
	return "self_hosted"
}

func (s *Service) allowedSidecarHosts() []string {
	raw := ""
	if s != nil && s.cfg != nil {
		raw = strings.TrimSpace(s.cfg.MailserverSidecarHosts)
	}
	if raw == "" {
		return []string{"stalwart"}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if h := strings.ToLower(strings.TrimSpace(p)); h != "" {
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		return []string{"stalwart"}
	}
	return out
}

func (s *Service) isApprovedSidecarHostPort(host string, port int, service string) bool {
	norm := strings.ToLower(strings.TrimSpace(host))
	if !slices.Contains(s.allowedSidecarHosts(), norm) {
		return false
	}
	switch service {
	case "jmap":
		return port == 8080 || port == 443
	case "imap":
		return port == 993 || port == 143
	case "smtp":
		return port == 465 || port == 587
	default:
		return false
	}
}

func (s *Service) allowPrivateForConfig(mc Config) bool {
	if mc.ProviderKind == "sidecar" {
		_, parsed, err := canonicalOrigin(mc.JMAPBaseURL)
		if err != nil {
			return false
		}
		port := 80
		if strings.EqualFold(parsed.Scheme, "https") {
			port = 443
		}
		if p := parsed.Port(); p != "" {
			if n, err := strconv.Atoi(p); err == nil {
				port = n
			}
		}
		return s.isApprovedSidecarHostPort(parsed.Hostname(), port, "jmap") &&
			s.isApprovedSidecarHostPort(mc.InternalIMAP.Host, mc.InternalIMAP.Port, "imap") &&
			s.isApprovedSidecarHostPort(mc.InternalSMTP.Host, mc.InternalSMTP.Port, "smtp")
	}
	return s.cfg != nil && s.cfg.MailAllowPrivateServers
}

func (s *Service) computeCapabilities(mc *Config) Capabilities {
	mode := s.deploymentMode()
	enabled := mc != nil && mc.Enabled
	extAllowed := mode == "self_hosted" && enabled && mc != nil && mc.ExternalClient != nil
	return Capabilities{
		Mode:                  mode,
		Enabled:               enabled,
		ExternalClientAllowed: extAllowed,
	}
}

// loadStoredConfig reads config and encrypted admin secret from a single PostgreSQL MVCC snapshot
// so concurrent config updates can never mix an old endpoint with a newly rotated secret.
func (s *Service) loadStoredConfig(ctx context.Context) (*storedConfigDoc, string, bool, error) {
	if s.db != nil {
		rows, err := s.db.Query(ctx, `
			SELECT key, value_text, is_secret, secret_ver, secret_enc
			FROM system_settings
			WHERE key IN ($1, $2)
		`, ConfigSettingKey, AdminSecretSettingKey)
		if err != nil {
			return nil, "", false, err
		}
		defer rows.Close()

		var rawCfg string
		var hasCfg bool
		var secret string
		var hasSecret bool
		for rows.Next() {
			var k, valText string
			var isSec bool
			var ver int
			var enc []byte
			if err := rows.Scan(&k, &valText, &isSec, &ver, &enc); err != nil {
				return nil, "", false, err
			}
			switch k {
			case ConfigSettingKey:
				rawCfg = valText
				hasCfg = strings.TrimSpace(valText) != ""
			case AdminSecretSettingKey:
				if isSec && len(enc) > 0 && s.keyring != nil {
					plain, dErr := s.keyring.Decrypt(ver, enc)
					if dErr != nil {
						return nil, "", false, fmt.Errorf("mailserver.loadStoredConfig: decrypt secret: %w", dErr)
					}
					secret = string(plain)
					hasSecret = strings.TrimSpace(secret) != ""
				}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, "", false, err
		}
		if !hasCfg {
			return nil, secret, hasSecret, nil
		}
		var doc storedConfigDoc
		if err := json.Unmarshal([]byte(rawCfg), &doc); err != nil {
			return nil, "", false, fmt.Errorf("mailserver.loadStoredConfig: decode: %w", err)
		}
		return &doc, secret, hasSecret, nil
	}

	if s.settingsSt == nil {
		return nil, "", false, nil
	}
	rawCfg, found, err := s.settingsSt.Get(ctx, ConfigSettingKey)
	if err != nil {
		return nil, "", false, err
	}
	secret, hasSecret, err := s.settingsSt.Get(ctx, AdminSecretSettingKey)
	if err != nil {
		return nil, "", false, err
	}
	hasSecret = hasSecret && strings.TrimSpace(secret) != ""
	if !found || strings.TrimSpace(rawCfg) == "" {
		return nil, secret, hasSecret, nil
	}
	var doc storedConfigDoc
	if err := json.Unmarshal([]byte(rawCfg), &doc); err != nil {
		return nil, "", false, fmt.Errorf("mailserver.loadStoredConfig: decode: %w", err)
	}
	return &doc, secret, hasSecret, nil
}

func (s *Service) GetConfig(ctx context.Context) (*ConfigResponse, error) {
	doc, _, hasSecret, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return &ConfigResponse{
			Capabilities:   s.computeCapabilities(nil),
			ProviderID:     nil,
			Config:         nil,
			AdminSecretSet: hasSecret,
		}, nil
	}
	cfgCopy := doc.Config
	pid := doc.ProviderID
	return &ConfigResponse{
		Capabilities:   s.computeCapabilities(&cfgCopy),
		ProviderID:     &pid,
		Config:         &cfgCopy,
		AdminSecretSet: hasSecret,
	}, nil
}

func (s *Service) validateConfig(ctx context.Context, in Config) (Config, error) {
	out := in
	out.ProviderKind = strings.ToLower(strings.TrimSpace(in.ProviderKind))
	if out.ProviderKind != "sidecar" && out.ProviderKind != "external" {
		return out, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "provider_kind must be sidecar or external", map[string]any{"field": "provider_kind"})
	}
	pubHost, err := NormalizeHostname(in.PublicHostname, "public_hostname")
	if err != nil {
		return out, err
	}
	out.PublicHostname = pubHost

	out.PublicIPv4 = strings.TrimSpace(in.PublicIPv4)
	if out.PublicIPv4 != "" {
		ip := net.ParseIP(out.PublicIPv4)
		if ip == nil || ip.To4() == nil {
			return out, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "public_ipv4 must be a valid IPv4 address", map[string]any{"field": "public_ipv4"})
		}
		out.PublicIPv4 = ip.To4().String()
	}
	out.PublicIPv6 = strings.TrimSpace(in.PublicIPv6)
	if out.PublicIPv6 != "" {
		ip := net.ParseIP(out.PublicIPv6)
		if ip == nil || ip.To4() != nil {
			return out, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "public_ipv6 must be a valid IPv6 address", map[string]any{"field": "public_ipv6"})
		}
		out.PublicIPv6 = ip.String()
	}

	out.JMAPBaseURL = strings.TrimRight(strings.TrimSpace(in.JMAPBaseURL), "/")
	_, parsedJMAP, err := canonicalOrigin(out.JMAPBaseURL)
	if err != nil {
		return out, err
	}
	if out.ProviderKind == "external" && strings.ToLower(parsedJMAP.Scheme) != "https" {
		return out, newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "external Stalwart jmap_base_url must use https", map[string]any{"field": "jmap_base_url"})
	}
	allowPriv := s.allowPrivateForConfig(out)
	if !allowPriv {
		if _, err := netguard.ValidateEndpointURL(ctx, out.JMAPBaseURL, out.ProviderKind == "external", false); err != nil {
			return out, newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "jmap_base_url is blocked by SSRF policy", map[string]any{"field": "jmap_base_url"})
		}
	}

	out.JMAPAuth = strings.ToLower(strings.TrimSpace(in.JMAPAuth))
	if out.JMAPAuth == "basic" {
		if in.AdminUsername == nil || strings.TrimSpace(*in.AdminUsername) == "" {
			return out, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "admin_username is required when jmap_auth is basic", map[string]any{"field": "admin_username"})
		}
		u := strings.TrimSpace(*in.AdminUsername)
		out.AdminUsername = &u
	} else if out.JMAPAuth == "bearer" {
		if in.AdminUsername != nil && strings.TrimSpace(*in.AdminUsername) != "" {
			return out, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "admin_username must be null when jmap_auth is bearer", map[string]any{"field": "admin_username"})
		}
		out.AdminUsername = nil
	} else {
		return out, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "jmap_auth must be basic or bearer", map[string]any{"field": "jmap_auth"})
	}

	imapEP, err := validateEndpoint(in.InternalIMAP, "internal_imap")
	if err != nil {
		return out, err
	}
	if !allowPriv {
		if err := netguard.ValidateHostPort(ctx, imapEP.Host, imapEP.Port, false); err != nil {
			return out, newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "internal_imap endpoint is blocked by SSRF policy", map[string]any{"field": "internal_imap"})
		}
	}
	out.InternalIMAP = imapEP

	smtpEP, err := validateEndpoint(in.InternalSMTP, "internal_smtp")
	if err != nil {
		return out, err
	}
	if !allowPriv {
		if err := netguard.ValidateHostPort(ctx, smtpEP.Host, smtpEP.Port, false); err != nil {
			return out, newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "internal_smtp endpoint is blocked by SSRF policy", map[string]any{"field": "internal_smtp"})
		}
	}
	out.InternalSMTP = smtpEP

	if s.deploymentMode() == "cloud" {
		if in.ExternalClient != nil {
			return out, newDomainErr(http.StatusForbidden, "EXTERNAL_CLIENT_NOT_ALLOWED", "external client endpoints are disabled in cloud deployment mode", map[string]any{"field": "external_client"})
		}
		out.ExternalClient = nil
	} else if in.ExternalClient != nil {
		extIMAP, err := validateExternalEndpoint(in.ExternalClient.IMAP, "external_client.imap")
		if err != nil {
			return out, err
		}
		extSMTP, err := validateExternalEndpoint(in.ExternalClient.SMTP, "external_client.smtp")
		if err != nil {
			return out, err
		}
		out.ExternalClient = &ExternalClientSettings{IMAP: extIMAP, SMTP: extSMTP}
	}
	return out, nil
}

func (s *Service) hasActiveResourcesOrTasks(ctx context.Context, tx pgx.Tx, providerID uuid.UUID) (bool, error) {
	if tx == nil {
		return false, nil
	}
	var cnt int
	if err := tx.QueryRow(ctx, `
		SELECT (
			(SELECT COUNT(*) FROM mailserver_domains WHERE provider_id = $1) +
			(SELECT COUNT(*) FROM managed_mailboxes WHERE provider_id = $1) +
			(SELECT COUNT(*) FROM mailserver_cleanup_tasks WHERE provider_id = $1 AND status IN ('pending', 'running', 'retrying'))
		)
	`, providerID).Scan(&cnt); err != nil {
		return false, err
	}
	return cnt > 0, nil
}

func (s *Service) SaveConfig(ctx context.Context, in ConfigInput) (*ConfigResponse, error) {
	cleanCfg, err := s.validateConfig(ctx, in.Config)
	if err != nil {
		return nil, err
	}

	existingDoc, existingSecret, hasSecret, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}

	newOrigin, _, _ := canonicalOrigin(cleanCfg.JMAPBaseURL)
	providerChanged := false
	authBindingChanged := false
	providerID := uuid.New()

	if existingDoc != nil {
		providerID = existingDoc.ProviderID
		oldOrigin, _, _ := canonicalOrigin(existingDoc.Config.JMAPBaseURL)
		if oldOrigin != newOrigin || existingDoc.Config.ProviderKind != cleanCfg.ProviderKind {
			providerChanged = true
			authBindingChanged = true
		}
		if existingDoc.Config.JMAPAuth != cleanCfg.JMAPAuth {
			authBindingChanged = true
		}
		oldUser := ""
		if existingDoc.Config.AdminUsername != nil {
			oldUser = *existingDoc.Config.AdminUsername
		}
		newUser := ""
		if cleanCfg.AdminUsername != nil {
			newUser = *cleanCfg.AdminUsername
		}
		if oldUser != newUser {
			authBindingChanged = true
		}
	} else {
		authBindingChanged = true
	}

	var finalSecret string
	secretProvided := false
	if in.AdminSecret != nil {
		if isMaskedSecret(*in.AdminSecret) {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "admin_secret cannot be empty or masked", map[string]any{"field": "admin_secret"})
		}
		finalSecret = strings.TrimSpace(*in.AdminSecret)
		secretProvided = true
	} else if authBindingChanged || !hasSecret {
		return nil, newDomainErr(http.StatusBadRequest, "MAILSERVER_CREDENTIAL_REQUIRED", "admin_secret is required on initial setup or when changing JMAP origin/auth binding", map[string]any{"field": "admin_secret"})
	} else {
		finalSecret = existingSecret
	}

	if s.db != nil {
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback(ctx) }()

		// Serialize provider rebinding against concurrent domain creation.
		var lockKey string
		_ = tx.QueryRow(ctx, `SELECT key FROM system_settings WHERE key = $1 FOR UPDATE`, ConfigSettingKey).Scan(&lockKey)

		if providerChanged && existingDoc != nil {
			inUse, err := s.hasActiveResourcesOrTasks(ctx, tx, existingDoc.ProviderID)
			if err != nil {
				return nil, err
			}
			if inUse {
				return nil, newDomainErr(http.StatusConflict, "MAILSERVER_PROVIDER_IN_USE", "cannot rebind mailserver provider while domains, mailboxes, or cleanup tasks exist", nil)
			}
			providerID = uuid.New()
		}

		// Invalidate cached DNS verifications if public hostname or IPs changed.
		dnsAffected := existingDoc != nil && (existingDoc.Config.PublicHostname != cleanCfg.PublicHostname ||
			existingDoc.Config.PublicIPv4 != cleanCfg.PublicIPv4 ||
			existingDoc.Config.PublicIPv6 != cleanCfg.PublicIPv6)

		doc := storedConfigDoc{ProviderID: providerID, Config: cleanCfg}
		rawDoc, err := json.Marshal(doc)
		if err != nil {
			return nil, err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO system_settings (key, value_text, is_secret, secret_ver, secret_enc, updated_at)
			VALUES ($1, $2, FALSE, 0, NULL, now())
			ON CONFLICT (key) DO UPDATE
				SET value_text = EXCLUDED.value_text, is_secret = FALSE, secret_ver = 0, secret_enc = NULL, updated_at = now()
		`, ConfigSettingKey, string(rawDoc)); err != nil {
			return nil, err
		}

		if secretProvided {
			if s.keyring == nil {
				return nil, newDomainErr(http.StatusInternalServerError, "INTERNAL_ERROR", "encryption keyring unavailable", nil)
			}
			ver, enc, err := s.keyring.Encrypt([]byte(finalSecret))
			if err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO system_settings (key, value_text, is_secret, secret_ver, secret_enc, updated_at)
				VALUES ($1, '', TRUE, $2, $3, now())
				ON CONFLICT (key) DO UPDATE
					SET value_text = '', is_secret = TRUE, secret_ver = EXCLUDED.secret_ver, secret_enc = EXCLUDED.secret_enc, updated_at = now()
			`, AdminSecretSettingKey, ver, enc); err != nil {
				return nil, err
			}
		}

		if dnsAffected {
			_, _ = tx.Exec(ctx, `
				UPDATE mailserver_domains
				SET dns_verified = FALSE, updated_at = now()
				WHERE provider_id = $1
			`, providerID)
		}

		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
	} else if s.settingsSt != nil {
		doc := storedConfigDoc{ProviderID: providerID, Config: cleanCfg}
		rawDoc, _ := json.Marshal(doc)
		if err := s.settingsSt.Set(ctx, ConfigSettingKey, string(rawDoc), false); err != nil {
			return nil, err
		}
		if secretProvided {
			if err := s.settingsSt.Set(ctx, AdminSecretSettingKey, finalSecret, true); err != nil {
				return nil, err
			}
		}
	}

	return s.GetConfig(ctx)
}

func (s *Service) TestConnection(ctx context.Context, draft *ConfigInput) (*ConnectionTest, error) {
	existingDoc, existingSecret, hasSecret, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}

	var targetCfg Config
	var secret string

	if draft == nil {
		if existingDoc == nil {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "mailserver is not configured yet", nil)
		}
		if !hasSecret {
			return nil, newDomainErr(http.StatusBadRequest, "MAILSERVER_CREDENTIAL_REQUIRED", "admin_secret is not configured", map[string]any{"field": "admin_secret"})
		}
		targetCfg = existingDoc.Config
		secret = existingSecret
	} else {
		clean, err := s.validateConfig(ctx, draft.Config)
		if err != nil {
			return nil, err
		}
		targetCfg = clean
		if draft.AdminSecret != nil {
			if isMaskedSecret(*draft.AdminSecret) {
				return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "admin_secret cannot be empty or masked", map[string]any{"field": "admin_secret"})
			}
			secret = strings.TrimSpace(*draft.AdminSecret)
		} else {
			sameBinding := false
			if existingDoc != nil && hasSecret {
				oldOrigin, _, _ := canonicalOrigin(existingDoc.Config.JMAPBaseURL)
				newOrigin, _, _ := canonicalOrigin(clean.JMAPBaseURL)
				oldUser := ""
				if existingDoc.Config.AdminUsername != nil {
					oldUser = *existingDoc.Config.AdminUsername
				}
				newUser := ""
				if clean.AdminUsername != nil {
					newUser = *clean.AdminUsername
				}
				sameBinding = oldOrigin == newOrigin &&
					existingDoc.Config.ProviderKind == clean.ProviderKind &&
					existingDoc.Config.JMAPAuth == clean.JMAPAuth &&
					oldUser == newUser
			}
			if !sameBinding {
				return nil, newDomainErr(http.StatusBadRequest, "MAILSERVER_CREDENTIAL_REQUIRED", "admin_secret is required to test a new origin or auth binding", map[string]any{"field": "admin_secret"})
			}
			secret = existingSecret
		}
	}

	allowPriv := s.allowPrivateForConfig(targetCfg)
	checks := make([]ConnectionCheck, 0, 3)

	// 1. JMAP check
	jmapStart := time.Now()
	cli, err := s.clientFactory(targetCfg, secret, allowPriv)
	if err != nil {
		ms := time.Since(jmapStart).Milliseconds()
		code := "MAILSERVER_UPSTREAM_ERROR"
		if de, ok := AsDomainError(err); ok {
			code = de.Code
		}
		checks = append(checks, ConnectionCheck{Service: "jmap", Status: "fail", DurationMS: &ms, Code: code})
	} else if err := cli.Ping(ctx); err != nil {
		ms := time.Since(jmapStart).Milliseconds()
		code := "MAILSERVER_UNAVAILABLE"
		if de, ok := AsDomainError(err); ok {
			code = de.Code
		}
		checks = append(checks, ConnectionCheck{Service: "jmap", Status: "fail", DurationMS: &ms, Code: code})
	} else {
		ms := time.Since(jmapStart).Milliseconds()
		checks = append(checks, ConnectionCheck{Service: "jmap", Status: "pass", DurationMS: &ms})
	}

	// 2. Internal IMAP check
	checks = append(checks, s.probeFn(ctx, "imap", targetCfg.InternalIMAP, targetCfg.PublicHostname, allowPriv))
	// 3. Internal SMTP check
	checks = append(checks, s.probeFn(ctx, "smtp", targetCfg.InternalSMTP, targetCfg.PublicHostname, allowPriv))

	return &ConnectionTest{Checks: checks}, nil
}

func (s *Service) requireEnabledConfig(ctx context.Context) (*storedConfigDoc, string, error) {
	doc, secret, hasSecret, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	if doc == nil || !doc.Config.Enabled {
		return nil, "", newDomainErr(http.StatusServiceUnavailable, "MAILSERVER_DISABLED", "managed mailserver is not enabled", nil)
	}
	if !hasSecret {
		return nil, "", newDomainErr(http.StatusBadRequest, "MAILSERVER_CREDENTIAL_REQUIRED", "mailserver admin_secret is not configured", map[string]any{"field": "admin_secret"})
	}
	return doc, secret, nil
}

func (s *Service) upstreamClientForDoc(doc *storedConfigDoc, secret string) (UpstreamClient, error) {
	return s.clientFactory(doc.Config, secret, s.allowPrivateForConfig(doc.Config))
}

// --- Domain Management ---

func (s *Service) ListDomains(ctx context.Context, limit, offset int) (*Page[Domain], error) {
	limit, offset = clampPagination(limit, offset)
	if s.db == nil {
		return &Page[Domain]{Items: []Domain{}, NextOffset: nil}, nil
	}
	doc, _, _, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, domain, status, allocation_mode, min_plan_id, max_mailboxes_per_user, default_quota_bytes,
		       custom_reserved_localparts, is_active, dkim_algorithm, dkim_selector, dkim_public_key,
		       verify_token, dns_verified, dns_verified_at, dns_checked_at, last_dns_check,
		       created_at, updated_at
		FROM mailserver_domains
		WHERE status <> 'deleting'
		ORDER BY created_at DESC, id DESC
		LIMIT $1 OFFSET $2
	`, limit+1, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Domain, 0)
	for rows.Next() {
		d, err := scanDomainRow(rows, doc)
		if err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var nextOffset *int
	if len(items) > limit {
		items = items[:limit]
		n := offset + limit
		nextOffset = &n
	}
	return &Page[Domain]{Items: items, NextOffset: nextOffset}, nil
}

func scanDomainRow(row pgx.Row, doc *storedConfigDoc) (Domain, error) {
	var d Domain
	var customRaw, dnsRaw []byte
	var pubKey, verifyToken string
	err := row.Scan(
		&d.ID, &d.Domain, &d.Status, &d.AllocationMode, &d.MinPlanID, &d.MaxMailboxesPerUser, &d.DefaultQuotaBytes,
		&customRaw, &d.IsActive, &d.DKIMAlgorithm, &d.DKIMSelector, &pubKey,
		&verifyToken, &d.DNSVerified, &d.DNSVerifiedAt, &d.DNSCheckedAt, &dnsRaw,
		&d.CreatedAt, &d.UpdatedAt,
	)
	if err != nil {
		return d, err
	}
	d.CustomReservedLocalparts = decodeStringsJSON(customRaw)
	var records []DNSRecord
	if len(dnsRaw) > 0 {
		_ = json.Unmarshal(dnsRaw, &records)
	}
	if len(records) == 0 && doc != nil {
		records = BuildExpectedDNSRecords(DomainDNSInput{
			Domain:         d.Domain,
			PublicHostname: doc.Config.PublicHostname,
			PublicIPv4:     doc.Config.PublicIPv4,
			PublicIPv6:     doc.Config.PublicIPv6,
			DKIMSelector:   d.DKIMSelector,
			DKIMAlgorithm:  d.DKIMAlgorithm,
			DKIMPublicKey:  pubKey,
			VerifyToken:    verifyToken,
		})
	}
	if records == nil {
		records = []DNSRecord{}
	}
	d.DNSRecords = records
	return d, nil
}

func (s *Service) CreateDomain(ctx context.Context, actorUserID uuid.UUID, idempotencyKey string, in DomainCreate) (*OperationAccepted, error) {
	if err := ValidateIdempotencyKey(idempotencyKey); err != nil {
		return nil, err
	}
	doc, _, err := s.requireEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}
	normDomain, err := NormalizeDomain(in.Domain)
	if err != nil {
		return nil, err
	}
	alg := "ed25519"
	if in.DKIMAlgorithm != nil {
		alg = strings.ToLower(strings.TrimSpace(*in.DKIMAlgorithm))
		if err := validateDKIMAlgorithm(alg); err != nil {
			return nil, err
		}
	}
	allocMode := "admin_only"
	if in.AllocationMode != nil {
		allocMode = strings.ToLower(strings.TrimSpace(*in.AllocationMode))
		if err := validateAllocationMode(allocMode); err != nil {
			return nil, err
		}
		if allocMode == "self_claim" {
			return nil, newDomainErr(http.StatusConflict, "DOMAIN_NOT_VERIFIED", "domain must pass DNS verification before enabling self_claim", map[string]any{"field": "allocation_mode"})
		}
	}
	minPlan := "pro"
	if in.MinPlanID != nil {
		minPlan = strings.ToLower(strings.TrimSpace(*in.MinPlanID))
		if err := validatePlanID(minPlan); err != nil {
			return nil, err
		}
	}
	maxPerUser := 1
	if in.MaxMailboxesPerUser != nil {
		if *in.MaxMailboxesPerUser < 1 || *in.MaxMailboxesPerUser > MaxMailboxesPerUserLimit {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "max_mailboxes_per_user must be between 1 and 50", map[string]any{"field": "max_mailboxes_per_user"})
		}
		maxPerUser = *in.MaxMailboxesPerUser
	}
	defaultQuota := DefaultMailboxQuotaBytes
	if in.DefaultQuotaBytes != nil {
		if *in.DefaultQuotaBytes <= 0 {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "default_quota_bytes must be positive", map[string]any{"field": "default_quota_bytes"})
		}
		defaultQuota = *in.DefaultQuotaBytes
	}
	customReserved, err := NormalizeCustomReserved(in.CustomReservedLocalparts)
	if err != nil {
		return nil, err
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	reqHash := hashCanonicalJSON(map[string]any{
		"domain":                     normDomain,
		"dkim_algorithm":             alg,
		"allocation_mode":            allocMode,
		"min_plan_id":                minPlan,
		"max_mailboxes_per_user":     maxPerUser,
		"default_quota_bytes":        defaultQuota,
		"custom_reserved_localparts": customReserved,
		"is_active":                  isActive,
	})

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Share-lock mailserver_config so concurrent provider rebind cannot race with domain creation.
	var lockKey string
	_ = tx.QueryRow(ctx, `SELECT key FROM system_settings WHERE key = $1 FOR SHARE`, ConfigSettingKey).Scan(&lockKey)

	if existingOp, hit, err := checkIdempotencyTx(ctx, tx, actorUserID, "admin:domain:create", idempotencyKey, reqHash, true); err != nil {
		return nil, err
	} else if hit {
		return existingOp, nil
	}

	var planExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plans WHERE id = $1)`, minPlan).Scan(&planExists); err != nil {
		return nil, err
	} else if !planExists {
		return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "min_plan_id does not reference an existing plan", map[string]any{"field": "min_plan_id"})
	}

	var dupCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM mailserver_domains WHERE domain = $1`, normDomain).Scan(&dupCount); err != nil {
		return nil, err
	}
	if dupCount > 0 {
		return nil, newDomainErr(http.StatusConflict, "DOMAIN_UNAVAILABLE", "domain is already registered", map[string]any{"field": "domain"})
	}

	verifyToken, err := randomHexToken(16)
	if err != nil {
		return nil, err
	}
	selector := DefaultDKIMSelector
	customJSON, _ := json.Marshal(customReserved)
	domID := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO mailserver_domains (
			id, provider_id, domain, dkim_selector, dkim_algorithm, verify_token,
			allocation_mode, min_plan_id, max_mailboxes_per_user, default_quota_bytes,
			custom_reserved_localparts, is_active, status
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'provisioning')
	`, domID, doc.ProviderID, normDomain, selector, alg, verifyToken,
		allocMode, minPlan, maxPerUser, defaultQuota, customJSON, isActive); err != nil {
		return nil, err
	}

	opID := uuid.New()
	payloadJSON, _ := json.Marshal(map[string]any{
		"domain":         normDomain,
		"dkim_selector":  selector,
		"dkim_algorithm": alg,
	})
	if _, err := tx.Exec(ctx, `
		INSERT INTO mailserver_cleanup_tasks (
			id, provider_id, kind, status, actor_user_id, domain_id,
			route_scope, idempotency_key, request_hash, payload
		)
		VALUES ($1,$2,'domain_create','pending',$3,$4,'admin:domain:create',$5,$6,$7)
	`, opID, doc.ProviderID, actorUserID, domID, idempotencyKey, reqHash, payloadJSON); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.triggerWake()

	return &OperationAccepted{
		OperationID: opID,
		StatusURL:   "/api/v1/admin/mailserver/cleanup-tasks/" + opID.String(),
		DomainID:    &domID,
		MailboxID:   nil,
	}, nil
}

func (s *Service) UpdateDomain(ctx context.Context, domainID uuid.UUID, patch DomainPatch) (*Domain, error) {
	doc, _, _, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Share-lock mailserver_config so concurrent provider rebind cannot race with domain creation.
	var lockKey string
	_ = tx.QueryRow(ctx, `SELECT key FROM system_settings WHERE key = $1 FOR SHARE`, ConfigSettingKey).Scan(&lockKey)

	var curDomain, curAlloc, curMinPlan, curAlg, curSelector, curPubKey, curVerifyTok, curStatus string
	var curMax int
	var curQuota int64
	var curActive, curDNSVerified bool
	var curCustomRaw, curDNSRaw []byte
	var curDNSVerifiedAt, curDNSCheckedAt *time.Time
	var curCreatedAt, curUpdatedAt time.Time

	err = tx.QueryRow(ctx, `
		SELECT domain, allocation_mode, min_plan_id, max_mailboxes_per_user, default_quota_bytes,
		       custom_reserved_localparts, is_active, dkim_algorithm, dkim_selector, dkim_public_key,
		       verify_token, status, dns_verified, dns_verified_at, dns_checked_at, last_dns_check,
		       created_at, updated_at
		FROM mailserver_domains
		WHERE id = $1
		FOR UPDATE
	`, domainID).Scan(
		&curDomain, &curAlloc, &curMinPlan, &curMax, &curQuota,
		&curCustomRaw, &curActive, &curAlg, &curSelector, &curPubKey,
		&curVerifyTok, &curStatus, &curDNSVerified, &curDNSVerifiedAt, &curDNSCheckedAt, &curDNSRaw,
		&curCreatedAt, &curUpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "domain not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if curStatus == "deleting" {
		return nil, newDomainErr(http.StatusConflict, "DOMAIN_UNAVAILABLE", "domain is currently being deleted", nil)
	}

	if patch.AllocationMode != nil {
		v := strings.ToLower(strings.TrimSpace(*patch.AllocationMode))
		if err := validateAllocationMode(v); err != nil {
			return nil, err
		}
		if v == "self_claim" && !curDNSVerified {
			return nil, newDomainErr(http.StatusConflict, "DOMAIN_NOT_VERIFIED", "domain must pass DNS verification before enabling self_claim", map[string]any{"field": "allocation_mode"})
		}
		curAlloc = v
	}
	if patch.MinPlanID != nil {
		v := strings.ToLower(strings.TrimSpace(*patch.MinPlanID))
		if err := validatePlanID(v); err != nil {
			return nil, err
		}
		var planExists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plans WHERE id = $1)`, v).Scan(&planExists); err != nil {
			return nil, err
		} else if !planExists {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "min_plan_id does not reference an existing plan", map[string]any{"field": "min_plan_id"})
		}
		curMinPlan = v
	}
	if patch.MaxMailboxesPerUser != nil {
		if *patch.MaxMailboxesPerUser < 1 || *patch.MaxMailboxesPerUser > MaxMailboxesPerUserLimit {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "max_mailboxes_per_user must be between 1 and 50", map[string]any{"field": "max_mailboxes_per_user"})
		}
		curMax = *patch.MaxMailboxesPerUser
	}
	if patch.DefaultQuotaBytes != nil {
		if *patch.DefaultQuotaBytes <= 0 {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "default_quota_bytes must be positive", map[string]any{"field": "default_quota_bytes"})
		}
		curQuota = *patch.DefaultQuotaBytes
	}
	customReserved := decodeStringsJSON(curCustomRaw)
	if patch.CustomReservedLocalparts != nil {
		norm, err := NormalizeCustomReserved(*patch.CustomReservedLocalparts)
		if err != nil {
			return nil, err
		}
		customReserved = norm
	}
	if patch.IsActive != nil {
		curActive = *patch.IsActive
	}

	customJSON, _ := json.Marshal(customReserved)
	if err := tx.QueryRow(ctx, `
		UPDATE mailserver_domains
		SET allocation_mode = $1, min_plan_id = $2, max_mailboxes_per_user = $3,
		    default_quota_bytes = $4, custom_reserved_localparts = $5, is_active = $6, updated_at = now()
		WHERE id = $7
		RETURNING updated_at
	`, curAlloc, curMinPlan, curMax, curQuota, customJSON, curActive, domainID).Scan(&curUpdatedAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	var records []DNSRecord
	if len(curDNSRaw) > 0 {
		_ = json.Unmarshal(curDNSRaw, &records)
	}
	if len(records) == 0 && doc != nil {
		records = BuildExpectedDNSRecords(DomainDNSInput{
			Domain:         curDomain,
			PublicHostname: doc.Config.PublicHostname,
			PublicIPv4:     doc.Config.PublicIPv4,
			PublicIPv6:     doc.Config.PublicIPv6,
			DKIMSelector:   curSelector,
			DKIMAlgorithm:  curAlg,
			DKIMPublicKey:  curPubKey,
			VerifyToken:    curVerifyTok,
		})
	}
	if records == nil {
		records = []DNSRecord{}
	}
	return &Domain{
		ID:                       domainID,
		Domain:                   curDomain,
		Status:                   curStatus,
		AllocationMode:           curAlloc,
		MinPlanID:                curMinPlan,
		MaxMailboxesPerUser:      curMax,
		DefaultQuotaBytes:        curQuota,
		CustomReservedLocalparts: customReserved,
		IsActive:                 curActive,
		DKIMAlgorithm:            curAlg,
		DKIMSelector:             curSelector,
		DNSVerified:              curDNSVerified,
		DNSVerifiedAt:            curDNSVerifiedAt,
		DNSCheckedAt:             curDNSCheckedAt,
		DNSRecords:               records,
		CreatedAt:                curCreatedAt,
		UpdatedAt:                curUpdatedAt,
	}, nil
}

func (s *Service) VerifyDomainDNS(ctx context.Context, domainID uuid.UUID) (*Domain, error) {
	doc, _, err := s.requireEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}

	var configUpdatedAt time.Time
	if err := s.db.QueryRow(ctx, `SELECT updated_at FROM system_settings WHERE key = $1`, ConfigSettingKey).Scan(&configUpdatedAt); err != nil {
		return nil, newDomainErr(http.StatusServiceUnavailable, "MAILSERVER_UNAVAILABLE", "mailserver configuration unavailable", nil)
	}

	var domainName, dkimAlg, dkimSelector, dkimPubKey, verifyToken, status string
	err = s.db.QueryRow(ctx, `
		SELECT domain, dkim_algorithm, dkim_selector, dkim_public_key, verify_token, status
		FROM mailserver_domains
		WHERE id = $1
	`, domainID).Scan(&domainName, &dkimAlg, &dkimSelector, &dkimPubKey, &verifyToken, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "domain not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if status != "active" {
		return nil, newDomainErr(http.StatusConflict, "DOMAIN_UNAVAILABLE", "domain is not active yet", nil)
	}

	records, allPass := VerifyDomainDNS(ctx, s.resolver, DomainDNSInput{
		Domain:         domainName,
		PublicHostname: doc.Config.PublicHostname,
		PublicIPv4:     doc.Config.PublicIPv4,
		PublicIPv6:     doc.Config.PublicIPv6,
		DKIMSelector:   dkimSelector,
		DKIMAlgorithm:  dkimAlg,
		DKIMPublicKey:  dkimPubKey,
		VerifyToken:    verifyToken,
	})
	recordsJSON, _ := json.Marshal(records)
	now := time.Now().UTC()

	var row pgx.Row
	if allPass {
		row = s.db.QueryRow(ctx, `
			UPDATE mailserver_domains
			SET dns_verified = TRUE, dns_verified_at = $1, dns_checked_at = $1, last_dns_check = $2, updated_at = now()
			WHERE id = $3
			  AND (SELECT updated_at FROM system_settings WHERE key = $4) = $5
			RETURNING id, domain, status, allocation_mode, min_plan_id, max_mailboxes_per_user, default_quota_bytes,
			          custom_reserved_localparts, is_active, dkim_algorithm, dkim_selector, dkim_public_key,
			          verify_token, dns_verified, dns_verified_at, dns_checked_at, last_dns_check,
			          created_at, updated_at
		`, now, recordsJSON, domainID, ConfigSettingKey, configUpdatedAt)
	} else {
		row = s.db.QueryRow(ctx, `
			UPDATE mailserver_domains
			SET dns_verified = FALSE, dns_checked_at = $1, last_dns_check = $2, updated_at = now()
			WHERE id = $3
			  AND (SELECT updated_at FROM system_settings WHERE key = $4) = $5
			RETURNING id, domain, status, allocation_mode, min_plan_id, max_mailboxes_per_user, default_quota_bytes,
			          custom_reserved_localparts, is_active, dkim_algorithm, dkim_selector, dkim_public_key,
			          verify_token, dns_verified, dns_verified_at, dns_checked_at, last_dns_check,
			          created_at, updated_at
		`, now, recordsJSON, domainID, ConfigSettingKey, configUpdatedAt)
	}
	d, err := scanDomainRow(row, doc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusConflict, "MANAGED_MAILBOX_STATE_CONFLICT", "mailserver configuration changed during DNS verification; please retry", nil)
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *Service) DeleteDomain(ctx context.Context, actorUserID, domainID uuid.UUID) (*OperationAccepted, error) {
	doc, _, err := s.requireEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Share-lock mailserver_config so concurrent provider rebind cannot race with domain creation.
	var lockKey string
	_ = tx.QueryRow(ctx, `SELECT key FROM system_settings WHERE key = $1 FOR SHARE`, ConfigSettingKey).Scan(&lockKey)

	var stalwartDomID, dkimID, status string
	var providerID uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT provider_id, stalwart_domain_id, dkim_stalwart_id, status
		FROM mailserver_domains
		WHERE id = $1
		FOR UPDATE
	`, domainID).Scan(&providerID, &stalwartDomID, &dkimID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "domain not found", nil)
	}
	if err != nil {
		return nil, err
	}

	// If an active delete operation is already in flight, return it idempotently.
	var existingOpID uuid.UUID
	if err := tx.QueryRow(ctx, `
		SELECT id FROM mailserver_cleanup_tasks
		WHERE domain_id = $1 AND kind = 'domain_delete' AND status IN ('pending', 'running', 'retrying')
		ORDER BY created_at DESC LIMIT 1
	`, domainID).Scan(&existingOpID); err == nil {
		return &OperationAccepted{
			OperationID: existingOpID,
			StatusURL:   "/api/v1/admin/mailserver/cleanup-tasks/" + existingOpID.String(),
			DomainID:    &domainID,
		}, nil
	}

	var mboxCnt, pendingOps int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM managed_mailboxes WHERE domain_id = $1`, domainID).Scan(&mboxCnt); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM mailserver_cleanup_tasks
		WHERE domain_id = $1 AND status IN ('pending', 'running', 'retrying')
	`, domainID).Scan(&pendingOps); err != nil {
		return nil, err
	}
	if mboxCnt > 0 || pendingOps > 0 {
		return nil, newDomainErr(http.StatusConflict, "DOMAIN_IN_USE", "domain still has managed mailboxes or pending operations", nil)
	}

	if _, err := tx.Exec(ctx, `UPDATE mailserver_domains SET status = 'deleting', is_active = FALSE, updated_at = now() WHERE id = $1`, domainID); err != nil {
		return nil, err
	}
	opID := uuid.New()
	payloadJSON, _ := json.Marshal(map[string]any{
		"dkim_stalwart_id": dkimID,
	})
	if _, err := tx.Exec(ctx, `
		INSERT INTO mailserver_cleanup_tasks (
			id, provider_id, kind, status, actor_user_id, domain_id, stalwart_object_id, payload
		)
		VALUES ($1,$2,'domain_delete','pending',$3,$4,$5,$6)
	`, opID, doc.ProviderID, actorUserID, domainID, stalwartDomID, payloadJSON); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.triggerWake()

	return &OperationAccepted{
		OperationID: opID,
		StatusURL:   "/api/v1/admin/mailserver/cleanup-tasks/" + opID.String(),
		DomainID:    &domainID,
	}, nil
}

// --- User Claimable Domains ---

func (s *Service) ListClaimableDomains(ctx context.Context, userID uuid.UUID) (*ClaimableDomainsResponse, error) {
	doc, _, _, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}
	var mc *Config
	if doc != nil {
		c := doc.Config
		mc = &c
	}
	caps := s.computeCapabilities(mc)
	if !caps.Enabled || s.db == nil {
		return &ClaimableDomainsResponse{Capabilities: caps, Domains: []ClaimableDomain{}}, nil
	}

	var ent *billing.UserEntitlements
	planOrders := map[string]int{}
	if s.billingSvc != nil && s.billingSvc.IsEnabled() {
		if e, eErr := s.billingSvc.GetEntitlements(ctx, userID); eErr == nil && e != nil {
			ent = e
		}
		if pRows, pErr := s.db.Query(ctx, `SELECT id, sort_order FROM plans`); pErr == nil {
			for pRows.Next() {
				var pid string
				var ord int
				if pRows.Scan(&pid, &ord) == nil {
					planOrders[pid] = ord
				}
			}
			pRows.Close()
		}
		if len(planOrders) == 0 {
			planOrders = map[string]int{"free": 1, "pro": 2, "ultra": 3}
		}
	}

	rows, err := s.db.Query(ctx, `
		SELECT d.id, d.domain, d.allocation_mode, d.min_plan_id, d.max_mailboxes_per_user,
		       d.dns_verified, d.custom_reserved_localparts,
		       (SELECT COUNT(*) FROM managed_mailboxes m
		        WHERE m.user_id = $1 AND m.domain_id = d.id AND m.status IN ('provisioning','active','suspended','failed'))
		FROM mailserver_domains d
		WHERE d.is_active = TRUE AND d.status = 'active' AND d.allocation_mode = 'self_claim'
		ORDER BY d.domain ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	domains := make([]ClaimableDomain, 0)
	for rows.Next() {
		var cd ClaimableDomain
		var customRaw []byte
		if err := rows.Scan(
			&cd.ID, &cd.Domain, &cd.AllocationMode, &cd.MinPlanID,
			&cd.MaxMailboxesPerUser, &cd.DNSVerified, &customRaw, &cd.ClaimedCount,
		); err != nil {
			return nil, err
		}
		cd.ReservedLocalparts = MergedReservedLocalparts(decodeStringsJSON(customRaw))

		var blockReason string
		if !cd.DNSVerified {
			blockReason = "DOMAIN_NOT_VERIFIED"
		} else if ent != nil && ent.InGracePeriod {
			blockReason = "GRACE_PERIOD_READ_ONLY"
		} else if ent != nil {
			userOrd, hasUser := planOrders[ent.Plan.ID]
			minOrd, hasMin := planOrders[cd.MinPlanID]
			if !hasUser || !hasMin || userOrd < minOrd {
				blockReason = "PLAN_REQUIRED"
			}
		}
		if blockReason == "" {
			if cd.ClaimedCount >= cd.MaxMailboxesPerUser {
				blockReason = "MANAGED_MAILBOX_LIMIT_REACHED"
			} else if ent != nil && ent.Plan.MaxMailAccounts > 0 && ent.ConnectedAccountsCount >= ent.Plan.MaxMailAccounts {
				blockReason = "ACCOUNT_QUOTA_EXCEEDED"
			}
		}

		if blockReason == "" {
			cd.ClaimAllowed = true
			cd.ClaimBlockReason = nil
		} else {
			cd.ClaimAllowed = false
			r := blockReason
			cd.ClaimBlockReason = &r
		}
		domains = append(domains, cd)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &ClaimableDomainsResponse{Capabilities: caps, Domains: domains}, nil
}

// --- Mail Service Integration Hooks ---

// ResolveManagedDial returns trusted internal IMAP/SMTP connection parameters strictly for
// verified managed_mailboxes rows, blocking suspended/deleting/failed mailboxes.
func (s *Service) ResolveManagedDial(ctx context.Context, acc *mail.Account) (*mail.ManagedDialOverride, error) {
	if acc == nil || !acc.IsManaged || s.db == nil {
		return nil, nil
	}
	var providerID uuid.UUID
	var status string
	err := s.db.QueryRow(ctx, `
		SELECT provider_id, status
		FROM managed_mailboxes
		WHERE mail_account_id = $1 AND user_id = $2
	`, acc.ID, acc.UserID).Scan(&providerID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, mail.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "active" {
		return nil, mail.ErrManagedMailboxSuspended
	}
	doc, _, _, err := s.loadStoredConfig(ctx)
	if err != nil {
		return nil, err
	}
	if doc == nil || !doc.Config.Enabled || doc.ProviderID != providerID {
		return nil, mail.ErrManagedMailboxSuspended
	}
	allowPriv := s.allowPrivateForConfig(doc.Config)
	imapSNI := strings.TrimSpace(doc.Config.InternalIMAP.TLSServerName)
	if imapSNI == "" {
		imapSNI = doc.Config.PublicHostname
	}
	smtpSNI := strings.TrimSpace(doc.Config.InternalSMTP.TLSServerName)
	if smtpSNI == "" {
		smtpSNI = doc.Config.PublicHostname
	}
	return &mail.ManagedDialOverride{
		IMAPHost:          doc.Config.InternalIMAP.Host,
		IMAPPort:          doc.Config.InternalIMAP.Port,
		IMAPSecurity:      doc.Config.InternalIMAP.Security,
		IMAPTLSServerName: imapSNI,
		SMTPHost:          doc.Config.InternalSMTP.Host,
		SMTPPort:          doc.Config.InternalSMTP.Port,
		SMTPSecurity:      doc.Config.InternalSMTP.Security,
		SMTPTLSServerName: smtpSNI,
		AllowPrivate:      allowPriv,
	}, nil
}

// CheckManagedSendAllowed rejects outbound sending for suspended/deleting or send-restricted managed mailboxes.
func (s *Service) CheckManagedSendAllowed(ctx context.Context, acc *mail.Account) error {
	if acc == nil || !acc.IsManaged || s.db == nil {
		return nil
	}
	var status string
	var reasonsRaw []byte
	err := s.db.QueryRow(ctx, `
		SELECT status, send_disabled_reasons
		FROM managed_mailboxes
		WHERE mail_account_id = $1 AND user_id = $2
	`, acc.ID, acc.UserID).Scan(&status, &reasonsRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return mail.ErrNotFound
	}
	if err != nil {
		return err
	}
	reasons := decodeStringsJSON(reasonsRaw)
	if status != "active" || len(reasons) > 0 {
		return &mail.ManagedSendDisabledError{Reasons: reasons}
	}
	return nil
}

// CheckManagedResumeAllowed prevents a user from unpausing sync via PATCH /accounts/{id}
// when the mailbox is suspended by admin/user containment.
func (s *Service) CheckManagedResumeAllowed(ctx context.Context, acc *mail.Account) error {
	if acc == nil || !acc.IsManaged || s.db == nil {
		return nil
	}
	var status string
	err := s.db.QueryRow(ctx, `
		SELECT status FROM managed_mailboxes WHERE mail_account_id = $1 AND user_id = $2
	`, acc.ID, acc.UserID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return mail.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "active" {
		return mail.ErrManagedMailboxSuspended
	}
	return nil
}

// EnrichAccounts populates Account.ManagedMailbox for /api/v1/accounts responses.
func (s *Service) EnrichAccounts(ctx context.Context, userID uuid.UUID, accounts []mail.Account) {
	if s.db == nil || len(accounts) == 0 {
		return
	}
	doc, _, _, _ := s.loadStoredConfig(ctx)
	var mc *Config
	if doc != nil {
		c := doc.Config
		mc = &c
	}
	siteExtAllowed := s.computeCapabilities(mc).ExternalClientAllowed

	rows, err := s.db.Query(ctx, `
		SELECT id, domain_id, mail_account_id, localpart, email, quota_bytes, status,
		       send_disabled_reasons, external_client_enabled, created_by, created_at, updated_at
		FROM managed_mailboxes
		WHERE user_id = $1 AND mail_account_id IS NOT NULL
	`, userID)
	if err != nil {
		return
	}
	defer rows.Close()

	byAccID := make(map[uuid.UUID]*ManagedMailbox)
	for rows.Next() {
		var m ManagedMailbox
		var reasonsRaw []byte
		if err := rows.Scan(
			&m.ID, &m.DomainID, &m.MailAccountID, &m.Localpart, &m.Email, &m.QuotaBytes, &m.Status,
			&reasonsRaw, &m.ExternalClientEnabled, &m.CreatedBy, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			continue
		}
		m.SendDisabledReasons = decodeStringsJSON(reasonsRaw)
		m.ExternalClientAllowed = siteExtAllowed
		if m.MailAccountID != nil {
			copyM := m
			byAccID[*m.MailAccountID] = &copyM
		}
	}
	for i := range accounts {
		if mb, ok := byAccID[accounts[i].ID]; ok {
			accounts[i].IsManaged = true
			accounts[i].ManagedMailbox = mb
		}
	}
}

// --- Operation Queries ---

func (s *Service) GetOperation(ctx context.Context, opID uuid.UUID, actorUserID uuid.UUID, isAdmin bool) (*Operation, error) {
	if s.db == nil {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "operation not found", nil)
	}
	var op Operation
	var targetUID, actorUID *uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT id, kind, status, actor_user_id, target_user_id, domain_id, mailbox_id,
		       mail_account_id, attempts, next_retry_at, error_code, COALESCE(last_error, ''), created_at, updated_at
		FROM mailserver_cleanup_tasks
		WHERE id = $1
	`, opID).Scan(
		&op.OperationID, &op.Kind, &op.Status, &actorUID, &targetUID,
		&op.DomainID, &op.MailboxID, &op.MailAccountID,
		&op.Attempts, &op.NextRetryAt, &op.ErrorCode, &op.LastError, &op.CreatedAt, &op.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "operation not found", nil)
	}
	if err != nil {
		return nil, err
	}
	if !isAdmin {
		owned := (actorUID != nil && *actorUID == actorUserID) || (targetUID != nil && *targetUID == actorUserID)
		if !owned {
			return nil, newDomainErr(http.StatusNotFound, "NOT_FOUND", "operation not found", nil)
		}
		op.StatusURL = "/api/v1/mailserver/cleanup-tasks/" + op.OperationID.String()
	} else {
		op.StatusURL = "/api/v1/admin/mailserver/cleanup-tasks/" + op.OperationID.String()
	}
	return &op, nil
}

func (s *Service) ListOperations(ctx context.Context, limit, offset int, statusFilter, kindFilter string) (*Page[Operation], error) {
	limit, offset = clampPagination(limit, offset)
	if s.db == nil {
		return &Page[Operation]{Items: []Operation{}, NextOffset: nil}, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, kind, status, domain_id, mailbox_id, mail_account_id,
		       attempts, next_retry_at, error_code, COALESCE(last_error, ''), created_at, updated_at
		FROM mailserver_cleanup_tasks
		WHERE ($1 = '' OR status = $1)
		  AND ($2 = '' OR kind = $2)
		ORDER BY created_at DESC, id DESC
		LIMIT $3 OFFSET $4
	`, strings.TrimSpace(statusFilter), strings.TrimSpace(kindFilter), limit+1, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Operation, 0)
	for rows.Next() {
		var op Operation
		if err := rows.Scan(
			&op.OperationID, &op.Kind, &op.Status, &op.DomainID, &op.MailboxID, &op.MailAccountID,
			&op.Attempts, &op.NextRetryAt, &op.ErrorCode, &op.LastError, &op.CreatedAt, &op.UpdatedAt,
		); err != nil {
			return nil, err
		}
		op.StatusURL = "/api/v1/admin/mailserver/cleanup-tasks/" + op.OperationID.String()
		items = append(items, op)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var nextOffset *int
	if len(items) > limit {
		items = items[:limit]
		n := offset + limit
		nextOffset = &n
	}
	return &Page[Operation]{Items: items, NextOffset: nextOffset}, nil
}

// --- Helpers ---

func clampPagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	if limit > MaxPageLimit {
		limit = MaxPageLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func decodeStringsJSON(raw []byte) []string {
	out := make([]string, 0)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		return []string{}
	}
	return out
}

func hashCanonicalJSON(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func checkIdempotencyTx(ctx context.Context, tx pgx.Tx, actorUserID uuid.UUID, routeScope, key, reqHash string, isAdmin bool) (*OperationAccepted, bool, error) {
	if key == "" {
		return nil, false, nil
	}
	var opID uuid.UUID
	var storedHash string
	var domID, mbID *uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id, request_hash, domain_id, mailbox_id
		FROM mailserver_cleanup_tasks
		WHERE actor_user_id = $1 AND route_scope = $2 AND idempotency_key = $3
	`, actorUserID, routeScope, key).Scan(&opID, &storedHash, &domID, &mbID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if storedHash != reqHash {
		return nil, false, newDomainErr(http.StatusConflict, "IDEMPOTENCY_CONFLICT", "Idempotency-Key was already used with a different request payload", nil)
	}
	prefix := "/api/v1/mailserver/cleanup-tasks/"
	if isAdmin {
		prefix = "/api/v1/admin/mailserver/cleanup-tasks/"
	}
	return &OperationAccepted{
		OperationID: opID,
		StatusURL:   prefix + opID.String(),
		DomainID:    domID,
		MailboxID:   mbID,
	}, true, nil
}

func boolHas(reasons []string, r string) bool {
	return slices.Contains(reasons, r)
}
