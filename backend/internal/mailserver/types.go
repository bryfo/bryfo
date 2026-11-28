package mailserver

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/idna"
)

const (
	ConfigSettingKey      = "mailserver_config"
	AdminSecretSettingKey = "mailserver_admin_secret"

	DefaultMailboxQuotaBytes int64 = 1073741824 // 1 GiB
	MaxMailboxesPerUserLimit       = 50
	MaxCustomReservedEntries       = 100
	DefaultPageLimit               = 50
	MaxPageLimit                   = 100
	DefaultDKIMSelector            = "bryfo1"
)

// DefaultReservedLocalparts lists system-enforced prefixes blocked for user self-claim
// using startsWith semantics (contract Rev 2).
var DefaultReservedLocalparts = []string{
	"abuse",
	"postmaster",
	"mailer-daemon",
	"root",
	"admin",
	"webmaster",
	"hostmaster",
	"noc",
	"security",
	"noreply",
	"no-reply",
	"system",
	"support",
	"billing",
	"sales",
	"info",
	"contact",
	"legal",
	"privacy",
	"dmarc",
	"tlsrpt",
	"autoconfig",
	"autodiscover",
	"bryfo",
}

var (
	localpartRE      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$`)
	idempotencyKeyRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	colorHexRE       = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	domainLabelRE    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// DomainError carries a structured API status, machine code, and optional details map.
type DomainError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *DomainError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func newDomainErr(status int, code, msg string, details map[string]any) *DomainError {
	return &DomainError{
		Status:  status,
		Code:    code,
		Message: msg,
		Details: details,
	}
}

func AsDomainError(err error) (*DomainError, bool) {
	var de *DomainError
	if errors.As(err, &de) && de != nil {
		return de, true
	}
	return nil, false
}

// --- Contract DTOs ---

type Capabilities struct {
	Mode                  string `json:"mode"`
	Enabled               bool   `json:"enabled"`
	ExternalClientAllowed bool   `json:"external_client_allowed"`
}

type Endpoint struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Security      string `json:"security"` // "tls" | "starttls"
	TLSServerName string `json:"tls_server_name,omitempty"`
}

type ExternalEndpoint struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // "tls" | "starttls"
}

type ExternalClientSettings struct {
	IMAP ExternalEndpoint `json:"imap"`
	SMTP ExternalEndpoint `json:"smtp"`
}

type Config struct {
	Enabled        bool                    `json:"enabled"`
	ProviderKind   string                  `json:"provider_kind"` // "sidecar" | "external"
	PublicHostname string                  `json:"public_hostname"`
	PublicIPv4     string                  `json:"public_ipv4,omitempty"`
	PublicIPv6     string                  `json:"public_ipv6,omitempty"`
	JMAPBaseURL    string                  `json:"jmap_base_url"`
	JMAPAuth       string                  `json:"jmap_auth"` // "basic" | "bearer"
	AdminUsername  *string                 `json:"admin_username"`
	InternalIMAP   Endpoint                `json:"internal_imap"`
	InternalSMTP   Endpoint                `json:"internal_smtp"`
	ExternalClient *ExternalClientSettings `json:"external_client"`
}

type ConfigInput struct {
	Config
	AdminSecret *string `json:"admin_secret,omitempty"`
}

type storedConfigDoc struct {
	ProviderID uuid.UUID `json:"provider_id"`
	Config     Config    `json:"config"`
}

type ConfigResponse struct {
	Capabilities   Capabilities `json:"capabilities"`
	ProviderID     *uuid.UUID   `json:"provider_id"`
	Config         *Config      `json:"config"`
	AdminSecretSet bool         `json:"admin_secret_set"`
}

type ConnectionCheck struct {
	Service    string `json:"service"` // "jmap" | "imap" | "smtp"
	Status     string `json:"status"`  // "pass" | "fail" | "skipped"
	DurationMS *int64 `json:"duration_ms"`
	Code       string `json:"code,omitempty"`
}

type ConnectionTest struct {
	Checks []ConnectionCheck `json:"checks"`
}

type Page[T any] struct {
	Items      []T  `json:"items"`
	NextOffset *int `json:"next_offset"`
}

type DNSRecord struct {
	Purpose  string   `json:"purpose"` // "ownership" | "mx" | "spf" | "dkim" | "dmarc"
	Name     string   `json:"name"`
	Type     string   `json:"type"` // "TXT" | "MX"
	Expected string   `json:"expected"`
	Found    []string `json:"found"`
	Status   string   `json:"status"` // "unchecked" | "pass" | "missing" | "mismatch" | "error"
}

type Domain struct {
	ID                       uuid.UUID   `json:"id"`
	Domain                   string      `json:"domain"`
	Status                   string      `json:"status"`
	AllocationMode           string      `json:"allocation_mode"`
	MinPlanID                string      `json:"min_plan_id"`
	MaxMailboxesPerUser      int         `json:"max_mailboxes_per_user"`
	DefaultQuotaBytes        int64       `json:"default_quota_bytes"`
	CustomReservedLocalparts []string    `json:"custom_reserved_localparts"`
	IsActive                 bool        `json:"is_active"`
	DKIMAlgorithm            string      `json:"dkim_algorithm"`
	DKIMSelector             string      `json:"dkim_selector"`
	DNSVerified              bool        `json:"dns_verified"`
	DNSVerifiedAt            *time.Time  `json:"dns_verified_at"`
	DNSCheckedAt             *time.Time  `json:"dns_checked_at"`
	DNSRecords               []DNSRecord `json:"dns_records"`
	CreatedAt                time.Time   `json:"created_at"`
	UpdatedAt                time.Time   `json:"updated_at"`
}

type DomainCreate struct {
	Domain                   string   `json:"domain"`
	DKIMAlgorithm            *string  `json:"dkim_algorithm,omitempty"`
	AllocationMode           *string  `json:"allocation_mode,omitempty"`
	MinPlanID                *string  `json:"min_plan_id,omitempty"`
	MaxMailboxesPerUser      *int     `json:"max_mailboxes_per_user,omitempty"`
	DefaultQuotaBytes        *int64   `json:"default_quota_bytes,omitempty"`
	CustomReservedLocalparts []string `json:"custom_reserved_localparts,omitempty"`
	IsActive                 *bool    `json:"is_active,omitempty"`
}

type DomainPatch struct {
	AllocationMode           *string   `json:"allocation_mode,omitempty"`
	MinPlanID                *string   `json:"min_plan_id,omitempty"`
	MaxMailboxesPerUser      *int      `json:"max_mailboxes_per_user,omitempty"`
	DefaultQuotaBytes        *int64    `json:"default_quota_bytes,omitempty"`
	CustomReservedLocalparts *[]string `json:"custom_reserved_localparts,omitempty"`
	IsActive                 *bool     `json:"is_active,omitempty"`
}

type ClaimableDomain struct {
	ID                  uuid.UUID `json:"id"`
	Domain              string    `json:"domain"`
	AllocationMode      string    `json:"allocation_mode"`
	MinPlanID           string    `json:"min_plan_id"`
	MaxMailboxesPerUser int       `json:"max_mailboxes_per_user"`
	ClaimedCount        int       `json:"claimed_count"`
	DNSVerified         bool      `json:"dns_verified"`
	ClaimAllowed        bool      `json:"claim_allowed"`
	ClaimBlockReason    *string   `json:"claim_block_reason"`
	ReservedLocalparts  []string  `json:"reserved_localparts"`
}

type ClaimableDomainsResponse struct {
	Capabilities Capabilities      `json:"capabilities"`
	Domains      []ClaimableDomain `json:"domains"`
}

type MailboxClaim struct {
	DomainID    uuid.UUID `json:"domain_id"`
	Localpart   string    `json:"localpart"`
	DisplayName *string   `json:"display_name,omitempty"`
	ColorHex    *string   `json:"color_hex,omitempty"`
}

type MailboxAssign struct {
	DomainID              uuid.UUID `json:"domain_id"`
	Localpart             string    `json:"localpart"`
	UserID                uuid.UUID `json:"user_id"`
	DisplayName           *string   `json:"display_name,omitempty"`
	ColorHex              *string   `json:"color_hex,omitempty"`
	QuotaBytes            *int64    `json:"quota_bytes,omitempty"`
	ExternalClientEnabled *bool     `json:"external_client_enabled,omitempty"`
}

type MailboxPatch struct {
	QuotaBytes            *int64 `json:"quota_bytes,omitempty"`
	Suspended             *bool  `json:"suspended,omitempty"`
	ExternalClientEnabled *bool  `json:"external_client_enabled,omitempty"`
}

type ManagedMailbox struct {
	ID                    uuid.UUID  `json:"id"`
	DomainID              uuid.UUID  `json:"domain_id"`
	MailAccountID         *uuid.UUID `json:"mail_account_id"`
	Localpart             string     `json:"localpart"`
	Email                 string     `json:"email"`
	QuotaBytes            int64      `json:"quota_bytes"`
	Status                string     `json:"status"`
	SendDisabledReasons   []string   `json:"send_disabled_reasons"`
	ExternalClientAllowed bool       `json:"external_client_allowed"`
	ExternalClientEnabled bool       `json:"external_client_enabled"`
	CreatedBy             string     `json:"created_by"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type AdminMailbox struct {
	ManagedMailbox
	UserID    uuid.UUID `json:"user_id"`
	UserEmail string    `json:"user_email,omitempty"`
}

type ClientPasswordResponse struct {
	MailboxID uuid.UUID        `json:"mailbox_id"`
	Username  string           `json:"username"`
	Password  string           `json:"password"`
	IMAP      ExternalEndpoint `json:"imap"`
	SMTP      ExternalEndpoint `json:"smtp"`
}

type OperationAccepted struct {
	OperationID uuid.UUID  `json:"operation_id"`
	StatusURL   string     `json:"status_url"`
	DomainID    *uuid.UUID `json:"domain_id"`
	MailboxID   *uuid.UUID `json:"mailbox_id"`
}

type Operation struct {
	OperationAccepted
	Kind          string     `json:"kind"`
	Status        string     `json:"status"`
	MailAccountID *uuid.UUID `json:"mail_account_id"`
	Attempts      int        `json:"attempts"`
	NextRetryAt   *time.Time `json:"next_retry_at"`
	ErrorCode     *string    `json:"error_code"`
	LastError     string     `json:"last_error,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// --- Validators & Normalizers ---

// ValidateLocalpart checks strict ASCII format and forbids consecutive dots and trailing newlines.
func ValidateLocalpart(s string) error {
	if len(s) < 1 || len(s) > 64 {
		return newDomainErr(http.StatusBadRequest, "INVALID_LOCALPART", "localpart must be 1-64 lowercase ASCII characters", map[string]any{"field": "localpart"})
	}
	if strings.ContainsAny(s, "\r\n\t ") || strings.Contains(s, "..") {
		return newDomainErr(http.StatusBadRequest, "INVALID_LOCALPART", "localpart contains disallowed whitespace or consecutive dots", map[string]any{"field": "localpart"})
	}
	if !localpartRE.MatchString(s) {
		return newDomainErr(http.StatusBadRequest, "INVALID_LOCALPART", "localpart must match ^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$", map[string]any{"field": "localpart"})
	}
	return nil
}

// MergedReservedLocalparts combines built-in and custom domain prefixes without duplicates.
func MergedReservedLocalparts(custom []string) []string {
	out := make([]string, 0, len(DefaultReservedLocalparts)+len(custom))
	seen := make(map[string]struct{}, len(DefaultReservedLocalparts)+len(custom))
	for _, p := range DefaultReservedLocalparts {
		out = append(out, p)
		seen[p] = struct{}{}
	}
	for _, c := range custom {
		if _, ok := seen[c]; !ok {
			out = append(out, c)
			seen[c] = struct{}{}
		}
	}
	return out
}

// IsReservedLocalpart checks startsWith semantics against built-in + custom prefixes.
func IsReservedLocalpart(localpart string, custom []string) bool {
	for _, prefix := range DefaultReservedLocalparts {
		if strings.HasPrefix(localpart, prefix) {
			return true
		}
	}
	for _, prefix := range custom {
		if prefix != "" && strings.HasPrefix(localpart, prefix) {
			return true
		}
	}
	return false
}

// NormalizeCustomReserved validates and deduplicates custom reserved localpart prefixes.
func NormalizeCustomReserved(in []string) ([]string, error) {
	if len(in) > MaxCustomReservedEntries {
		return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("custom_reserved_localparts cannot exceed %d entries", MaxCustomReservedEntries), map[string]any{"field": "custom_reserved_localparts"})
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		if err := ValidateLocalpart(raw); err != nil {
			return nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "each custom reserved prefix must be a valid localpart", map[string]any{"field": "custom_reserved_localparts"})
		}
		if _, ok := seen[raw]; !ok {
			seen[raw] = struct{}{}
			out = append(out, raw)
		}
	}
	return out, nil
}

// NormalizeDomain converts Unicode/uppercase domains into canonical lowercase ASCII Punycode.
func NormalizeDomain(raw string) (string, error) {
	trimmed := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if trimmed == "" || len(trimmed) > 253 {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "invalid domain name", map[string]any{"field": "domain"})
	}
	ascii, err := idna.Lookup.ToASCII(trimmed)
	if err != nil {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "invalid domain name", map[string]any{"field": "domain"})
	}
	ascii = strings.ToLower(strings.TrimSuffix(ascii, "."))
	parts := strings.Split(ascii, ".")
	if len(parts) < 2 {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "domain must include at least one dot", map[string]any{"field": "domain"})
	}
	for _, p := range parts {
		if !domainLabelRE.MatchString(p) {
			return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "domain contains invalid label", map[string]any{"field": "domain"})
		}
	}
	return ascii, nil
}

// NormalizeHostname validates a public hostname (ASCII DNS name, not an IP literal).
func NormalizeHostname(raw, field string) (string, error) {
	trimmed := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if trimmed == "" || len(trimmed) > 253 {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+" is required", map[string]any{"field": field})
	}
	if net.ParseIP(trimmed) != nil {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+" must be a DNS hostname, not an IP address", map[string]any{"field": field})
	}
	ascii, err := idna.Lookup.ToASCII(trimmed)
	if err != nil {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "invalid "+field, map[string]any{"field": field})
	}
	parts := strings.Split(strings.ToLower(ascii), ".")
	if len(parts) < 2 {
		return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+" must be a fully qualified hostname", map[string]any{"field": field})
	}
	for _, p := range parts {
		if !domainLabelRE.MatchString(p) {
			return "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "invalid "+field, map[string]any{"field": field})
		}
	}
	return strings.ToLower(ascii), nil
}

// ValidateIdempotencyKey checks the optional Idempotency-Key HTTP header.
func ValidateIdempotencyKey(key string) error {
	if key == "" {
		return nil
	}
	if !idempotencyKeyRE.MatchString(key) {
		return newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "Idempotency-Key must be 1-128 ASCII [A-Za-z0-9._-] characters", map[string]any{"field": "Idempotency-Key"})
	}
	return nil
}

var planSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func validatePlanID(planID string) error {
	if !planSlugRE.MatchString(planID) {
		return newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "min_plan_id must be a valid lowercase plan slug", map[string]any{"field": "min_plan_id"})
	}
	return nil
}

func validateAllocationMode(mode string) error {
	switch mode {
	case "admin_only", "self_claim":
		return nil
	default:
		return newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "allocation_mode must be admin_only or self_claim", map[string]any{"field": "allocation_mode"})
	}
}

func validateDKIMAlgorithm(alg string) error {
	switch alg {
	case "ed25519", "rsa2048":
		return nil
	default:
		return newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "dkim_algorithm must be ed25519 or rsa2048", map[string]any{"field": "dkim_algorithm"})
	}
}

func validateEndpoint(ep Endpoint, field string) (Endpoint, error) {
	ep.Host = strings.TrimSpace(ep.Host)
	ep.TLSServerName = strings.TrimSpace(ep.TLSServerName)
	ep.Security = strings.ToLower(strings.TrimSpace(ep.Security))
	if ep.Host == "" || strings.ContainsAny(ep.Host, " \t\r\n/@:") && net.ParseIP(ep.Host) == nil {
		return ep, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+".host is invalid", map[string]any{"field": field + ".host"})
	}
	if ep.Port < 1 || ep.Port > 65535 {
		return ep, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+".port must be between 1 and 65535", map[string]any{"field": field + ".port"})
	}
	if ep.Security != "tls" && ep.Security != "starttls" {
		return ep, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+".security must be tls or starttls", map[string]any{"field": field + ".security"})
	}
	return ep, nil
}

func validateExternalEndpoint(ep ExternalEndpoint, field string) (ExternalEndpoint, error) {
	host, err := NormalizeHostname(ep.Host, field+".host")
	if err != nil {
		return ep, err
	}
	ep.Host = host
	ep.Security = strings.ToLower(strings.TrimSpace(ep.Security))
	if ep.Port < 1 || ep.Port > 65535 {
		return ep, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+".port must be between 1 and 65535", map[string]any{"field": field + ".port"})
	}
	if ep.Security != "tls" && ep.Security != "starttls" {
		return ep, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", field+".security must be tls or starttls", map[string]any{"field": field + ".security"})
	}
	return ep, nil
}

// canonicalOrigin returns scheme://host:port (lowercase) for origin pinning comparisons.
func canonicalOrigin(rawURL string) (string, *url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil || u.Host == "" || u.User != nil {
		return "", nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "jmap_base_url must be a valid HTTP(S) URL without userinfo", map[string]any{"field": "jmap_base_url"})
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", nil, newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "jmap_base_url scheme must be http or https", map[string]any{"field": "jmap_base_url"})
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return fmt.Sprintf("%s://%s:%s", scheme, host, port), u, nil
}

func isMaskedSecret(s string) bool {
	if s == "" {
		return true
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return true
	}
	allMask := true
	for _, r := range trimmed {
		if r != '*' && r != '•' && r != '●' {
			allMask = false
			break
		}
	}
	return allMask
}

func randomHexToken(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func randomStrongPassword(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	// Guarantee upper, lower, digit, and symbol mix for Stalwart password strength validation.
	return "Bf9!" + base64.RawURLEncoding.EncodeToString(buf), nil
}

func addReason(reasons []string, r string) []string {
	if slices.Contains(reasons, r) {
		return reasons
	}
	out := make([]string, len(reasons)+1)
	copy(out, reasons)
	out[len(reasons)] = r
	return out
}

func removeReason(reasons []string, r string) []string {
	out := make([]string, 0, len(reasons))
	for _, item := range reasons {
		if item != r {
			out = append(out, item)
		}
	}
	return out
}
