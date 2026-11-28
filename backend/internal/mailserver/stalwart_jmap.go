package mailserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bryfo/internal/netguard"
)

const (
	stalwartJMAPCapability = "urn:stalwart:jmap"
	jmapCoreCapability     = "urn:ietf:params:jmap:core"
)

// UpstreamClient abstracts Stalwart v1.2.1 management JMAP operations for testability.
type UpstreamClient interface {
	Ping(ctx context.Context) error
	CreateDomain(ctx context.Context, domain string) (string, error)
	DomainHasPrincipals(ctx context.Context, domainID string) (bool, error)
	DeleteDomain(ctx context.Context, domainID string) error
	CreateDkimSignature(ctx context.Context, domainID, selector, algorithm, privateKeyPEM string) (string, error)
	DeleteDkimSignature(ctx context.Context, dkimID string) error
	CreateUserAccount(ctx context.Context, domainID, localpart, password string, quotaBytes int64) (accountID string, primaryCredID string, err error)
	FindUserAccount(ctx context.Context, domainID, localpart string) (accountID string, found bool, err error)
	UpdateUserPassword(ctx context.Context, accountID, password string) error
	UpdateUserQuota(ctx context.Context, accountID string, quotaBytes int64) error
	UpdateUserPermissions(ctx context.Context, accountID string, disableAuth, disableSend bool) error
	ReplaceExternalAppPassword(ctx context.Context, accountID, prevCredID string) (newCredID string, secret string, err error)
	RevokeAppPassword(ctx context.Context, accountID, credID string) error
	DeleteUserAccount(ctx context.Context, accountID string) error
}

// ClientFactory builds an UpstreamClient from a validated Config + admin secret.
type ClientFactory func(cfg Config, adminSecret string, allowPrivate bool) (UpstreamClient, error)

// StalwartJMAPClient speaks Stalwart v1.2.1 urn:stalwart:jmap over pinned HTTP(S).
type StalwartJMAPClient struct {
	baseURL        string
	pinnedOrigin   string
	providerKind   string
	publicHostname string
	authMode       string // "basic" | "bearer"
	username       string
	secret         string
	allowPrivate   bool
	httpClient     *http.Client
	apiURL         string
}

func NewStalwartJMAPClient(cfg Config, adminSecret string, allowPrivate bool) (*StalwartJMAPClient, error) {
	origin, parsed, err := canonicalOrigin(cfg.JMAPBaseURL)
	if err != nil {
		return nil, err
	}
	if cfg.ProviderKind == "external" && strings.ToLower(parsed.Scheme) != "https" {
		return nil, newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "external Stalwart jmap_base_url must use HTTPS", map[string]any{"field": "jmap_base_url"})
	}
	if !allowPrivate {
		if _, err := netguard.ValidateEndpointURL(context.Background(), cfg.JMAPBaseURL, cfg.ProviderKind == "external", false); err != nil {
			return nil, newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "jmap_base_url is blocked by network policy", map[string]any{"field": "jmap_base_url"})
		}
	}

	dialCtx := netguard.NewSafeDialContext(10*time.Second, allowPrivate)
	transport := &http.Transport{
		Proxy:                 nil, // Never obey ambient HTTP_PROXY/HTTPS_PROXY
		DialContext:           dialCtx,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}

	cli := &StalwartJMAPClient{
		baseURL:        strings.TrimRight(cfg.JMAPBaseURL, "/"),
		pinnedOrigin:   origin,
		providerKind:   strings.ToLower(strings.TrimSpace(cfg.ProviderKind)),
		publicHostname: strings.ToLower(strings.TrimSpace(cfg.PublicHostname)),
		authMode:       cfg.JMAPAuth,
		secret:         adminSecret,
		allowPrivate:   allowPrivate,
	}
	if cfg.AdminUsername != nil {
		cli.username = strings.TrimSpace(*cfg.AdminUsername)
	}
	cli.httpClient = &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			// Enforce same-origin pinning and forbid HTTPS -> HTTP downgrade on redirects (e.g. /.well-known/jmap 307 -> /jmap/session).
			redirOrigin, redirURL, oErr := canonicalOrigin(req.URL.String())
			if oErr != nil || redirOrigin != cli.pinnedOrigin {
				return newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "JMAP redirect crossed trusted origin boundary", map[string]any{"field": "jmap_base_url"})
			}
			if strings.HasPrefix(cli.pinnedOrigin, "https://") && strings.ToLower(redirURL.Scheme) != "https" {
				return newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "JMAP redirect downgraded from HTTPS to HTTP", map[string]any{"field": "jmap_base_url"})
			}
			cli.applyAuth(req)
			return nil
		},
	}
	return cli, nil
}

func (c *StalwartJMAPClient) applyAuth(req *http.Request) {
	if c.authMode == "bearer" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
		return
	}
	req.SetBasicAuth(c.username, c.secret)
}

func (c *StalwartJMAPClient) discoverAPIURL(ctx context.Context) (string, error) {
	if c.apiURL != "" {
		return c.apiURL, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/.well-known/jmap", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if de, ok := AsDomainError(err); ok {
			return "", de
		}
		return "", newDomainErr(http.StatusServiceUnavailable, "MAILSERVER_UNAVAILABLE", "unable to reach Stalwart JMAP discovery endpoint", nil)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "Stalwart rejected JMAP management credentials", nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", fmt.Sprintf("Stalwart discovery returned HTTP %d", resp.StatusCode), nil)
	}
	var sess struct {
		APIURL       string         `json:"apiUrl"`
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(body, &sess); err != nil || strings.TrimSpace(sess.APIURL) == "" {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid JMAP session payload from Stalwart", nil)
	}
	resolved, err := url.Parse(strings.TrimSpace(sess.APIURL))
	if err != nil {
		return "", newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "invalid JMAP apiUrl from Stalwart", map[string]any{"field": "jmap_base_url"})
	}
	if !resolved.IsAbs() {
		baseParsed, _ := url.Parse(c.baseURL)
		resolved = baseParsed.ResolveReference(resolved)
	}
	apiOrigin, apiParsed, err := canonicalOrigin(resolved.String())
	if err != nil {
		return "", newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "invalid JMAP session apiUrl origin", map[string]any{"field": "jmap_base_url"})
	}
	if apiOrigin != c.pinnedOrigin {
		// In sidecar mode (e.g. http://stalwart:8080), Stalwart v1.2.1 advertises its configured
		// defaultHostname (https://<public_hostname>/jmap) in /.well-known/jmap. Keep traffic pinned
		// to the internal sidecar baseURL while still rejecting any unrelated third-party origin.
		if c.providerKind == "sidecar" && c.publicHostname != "" && strings.EqualFold(apiParsed.Hostname(), c.publicHostname) {
			baseParsed, bErr := url.Parse(c.baseURL)
			if bErr != nil {
				return "", newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "invalid sidecar jmap_base_url", map[string]any{"field": "jmap_base_url"})
			}
			apiPath := apiParsed.Path
			if !strings.HasPrefix(apiPath, "/") {
				apiPath = "/jmap"
			}
			rebound := *baseParsed
			rebound.Path = apiPath
			rebound.RawQuery = ""
			rebound.Fragment = ""
			c.apiURL = rebound.String()
			return c.apiURL, nil
		}
		return "", newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "JMAP session apiUrl origin does not match configured origin", map[string]any{"field": "jmap_base_url"})
	}
	if strings.HasPrefix(c.pinnedOrigin, "https://") && strings.ToLower(apiParsed.Scheme) != "https" {
		return "", newDomainErr(http.StatusBadRequest, "MAILSERVER_ENDPOINT_BLOCKED", "JMAP session apiUrl downgraded from HTTPS to HTTP", map[string]any{"field": "jmap_base_url"})
	}
	c.apiURL = resolved.String()
	return c.apiURL, nil
}

type jmapRequest struct {
	Using       []string `json:"using"`
	MethodCalls [][]any  `json:"methodCalls"`
}

type jmapResponse struct {
	MethodResponses [][]json.RawMessage `json:"methodResponses"`
}

type jmapSetResponse struct {
	Created      map[string]json.RawMessage `json:"created"`
	Updated      map[string]json.RawMessage `json:"updated"`
	Destroyed    []string                   `json:"destroyed"`
	NotCreated   map[string]jmapSetError    `json:"notCreated"`
	NotUpdated   map[string]jmapSetError    `json:"notUpdated"`
	NotDestroyed map[string]jmapSetError    `json:"notDestroyed"`
}

type jmapSetError struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

type jmapQueryResponse struct {
	IDs []string `json:"ids"`
}

type jmapGetResponse struct {
	List []json.RawMessage `json:"list"`
}

func (c *StalwartJMAPClient) call(ctx context.Context, method string, args map[string]any) (string, json.RawMessage, error) {
	apiURL, err := c.discoverAPIURL(ctx)
	if err != nil {
		return "", nil, err
	}
	payload := jmapRequest{
		Using: []string{jmapCoreCapability, stalwartJMAPCapability},
		MethodCalls: [][]any{
			{method, args, "c0"},
		},
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return "", nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(rawReq))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if de, ok := AsDomainError(err); ok {
			return "", nil, de
		}
		return "", nil, newDomainErr(http.StatusServiceUnavailable, "MAILSERVER_UNAVAILABLE", "Stalwart JMAP endpoint is unavailable", nil)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", nil, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "Stalwart denied JMAP management authorization", nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", fmt.Sprintf("Stalwart JMAP returned HTTP %d", resp.StatusCode), nil)
	}

	var parsed jmapResponse
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.MethodResponses) == 0 || len(parsed.MethodResponses[0]) < 2 {
		return "", nil, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "malformed JMAP response from Stalwart", nil)
	}
	var respName string
	if err := json.Unmarshal(parsed.MethodResponses[0][0], &respName); err != nil {
		return "", nil, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "malformed JMAP method name", nil)
	}
	if respName == "error" {
		return "", nil, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "Stalwart rejected JMAP method call", nil)
	}
	if respName != method {
		return "", nil, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "unexpected JMAP method response", nil)
	}
	return respName, parsed.MethodResponses[0][1], nil
}

func (c *StalwartJMAPClient) Ping(ctx context.Context) error {
	_, raw, err := c.call(ctx, "x:Domain/query", map[string]any{"limit": 1})
	if err != nil {
		return err
	}
	var qr jmapQueryResponse
	if err := json.Unmarshal(raw, &qr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid JMAP query response", nil)
	}
	return nil
}

func (c *StalwartJMAPClient) CreateDomain(ctx context.Context, domain string) (string, error) {
	_, raw, err := c.call(ctx, "x:Domain/set", map[string]any{
		"create": map[string]any{
			"d0": map[string]any{
				"name":           domain,
				"enable":         true,
				"dkimManagement": map[string]any{"@type": "Manual"},
			},
		},
	})
	if err != nil {
		return "", err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Domain/set response", nil)
	}
	if setErr, failed := sr.NotCreated["d0"]; failed {
		if strings.Contains(strings.ToLower(setErr.Type+setErr.Description), "exist") || strings.Contains(strings.ToLower(setErr.Type), "conflict") {
			return "", newDomainErr(http.StatusConflict, "DOMAIN_UNAVAILABLE", "domain already exists on upstream mail server", nil)
		}
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream mail server rejected domain creation", nil)
	}
	createdRaw, ok := sr.Created["d0"]
	if !ok {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream mail server did not confirm domain creation", nil)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createdRaw, &created); err != nil || strings.TrimSpace(created.ID) == "" {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream mail server returned empty domain id", nil)
	}
	return created.ID, nil
}

func (c *StalwartJMAPClient) DomainHasPrincipals(ctx context.Context, domainID string) (bool, error) {
	if strings.TrimSpace(domainID) == "" {
		return false, nil
	}
	_, raw, err := c.call(ctx, "x:Account/query", map[string]any{
		"filter": map[string]any{
			"domainId": domainID,
		},
		"limit": 1,
	})
	if err != nil {
		return false, err
	}
	var qr jmapQueryResponse
	if err := json.Unmarshal(raw, &qr); err != nil {
		return false, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/query response", nil)
	}
	return len(qr.IDs) > 0, nil
}

func (c *StalwartJMAPClient) DeleteDomain(ctx context.Context, domainID string) error {
	_, raw, err := c.call(ctx, "x:Domain/set", map[string]any{
		"destroy": []string{domainID},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Domain/set destroy response", nil)
	}
	if setErr, failed := sr.NotDestroyed[domainID]; failed {
		if strings.EqualFold(setErr.Type, "notFound") {
			return nil
		}
		lower := strings.ToLower(setErr.Type + " " + setErr.Description)
		if strings.Contains(lower, "inuse") || strings.Contains(lower, "reference") || strings.Contains(lower, "has") {
			return newDomainErr(http.StatusConflict, "DOMAIN_IN_USE", "upstream domain still has referenced objects", nil)
		}
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected domain deletion", nil)
	}
	for _, d := range sr.Destroyed {
		if d == domainID {
			return nil
		}
	}
	return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream did not confirm domain deletion", nil)
}

func (c *StalwartJMAPClient) CreateDkimSignature(ctx context.Context, domainID, selector, algorithm, privateKeyPEM string) (string, error) {
	sigType := "Dkim1Ed25519Sha256"
	if algorithm == "rsa2048" {
		sigType = "Dkim1RsaSha256"
	}
	_, raw, err := c.call(ctx, "x:DkimSignature/set", map[string]any{
		"create": map[string]any{
			"k0": map[string]any{
				"@type":    sigType,
				"domainId": domainID,
				"selector": selector,
				"privateKey": map[string]any{
					"@type":  "Text",
					"secret": privateKeyPEM,
				},
				"stage": "active",
			},
		},
	})
	if err != nil {
		return "", err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:DkimSignature/set response", nil)
	}
	if _, failed := sr.NotCreated["k0"]; failed {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected DKIM signature creation", nil)
	}
	createdRaw, ok := sr.Created["k0"]
	if !ok {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream did not confirm DKIM creation", nil)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createdRaw, &created); err != nil || strings.TrimSpace(created.ID) == "" {
		return "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream returned empty DKIM id", nil)
	}
	return created.ID, nil
}

func (c *StalwartJMAPClient) DeleteDkimSignature(ctx context.Context, dkimID string) error {
	if strings.TrimSpace(dkimID) == "" {
		return nil
	}
	_, raw, err := c.call(ctx, "x:DkimSignature/set", map[string]any{
		"destroy": []string{dkimID},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:DkimSignature/set destroy response", nil)
	}
	if setErr, failed := sr.NotDestroyed[dkimID]; failed {
		if strings.EqualFold(setErr.Type, "notFound") {
			return nil
		}
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected DKIM deletion", nil)
	}
	return nil
}

func (c *StalwartJMAPClient) CreateUserAccount(ctx context.Context, domainID, localpart, password string, quotaBytes int64) (string, string, error) {
	// Stalwart v1.2.1 List<Credential> expects numeric string keys ("0", "1", ...).
	_, raw, err := c.call(ctx, "x:Account/set", map[string]any{
		"create": map[string]any{
			"a0": map[string]any{
				"@type":    "User",
				"name":     localpart,
				"domainId": domainID,
				"roles":    map[string]any{"@type": "User"},
				"quotas": map[string]any{
					"maxDiskQuota": quotaBytes,
				},
				"credentials": map[string]any{
					"0": map[string]any{
						"@type":  "Password",
						"secret": password,
					},
				},
			},
		},
	})
	if err != nil {
		return "", "", err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/set response", nil)
	}
	if setErr, failed := sr.NotCreated["a0"]; failed {
		lower := strings.ToLower(setErr.Type + " " + setErr.Description)
		if strings.Contains(lower, "exist") || strings.Contains(lower, "duplicate") || strings.Contains(lower, "conflict") {
			return "", "", newDomainErr(http.StatusConflict, "ADDRESS_UNAVAILABLE", "address already exists on upstream mail server", nil)
		}
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected mailbox account creation", nil)
	}
	createdRaw, ok := sr.Created["a0"]
	if !ok {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream did not confirm mailbox creation", nil)
	}
	var created struct {
		ID          string `json:"id"`
		Credentials map[string]struct {
			CredentialID string `json:"credentialId"`
		} `json:"credentials"`
	}
	if err := json.Unmarshal(createdRaw, &created); err != nil || strings.TrimSpace(created.ID) == "" {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream returned empty account id", nil)
	}
	credID := "0"
	if entry, ok := created.Credentials["0"]; ok && strings.TrimSpace(entry.CredentialID) != "" {
		credID = entry.CredentialID
	}
	return created.ID, credID, nil
}

// FindUserAccount queries accounts in domainID and verifies an exact (domainId, name) match.
func (c *StalwartJMAPClient) FindUserAccount(ctx context.Context, domainID, localpart string) (string, bool, error) {
	_, raw, err := c.call(ctx, "x:Account/query", map[string]any{
		"filter": map[string]any{
			"domainId": domainID,
			"name":     strings.ToLower(strings.TrimSpace(localpart)),
		},
		"limit": 10,
	})
	if err != nil {
		return "", false, err
	}
	var qr jmapQueryResponse
	if err := json.Unmarshal(raw, &qr); err != nil {
		return "", false, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/query response", nil)
	}
	if len(qr.IDs) == 0 {
		return "", false, nil
	}
	_, getRaw, err := c.call(ctx, "x:Account/get", map[string]any{
		"ids":        qr.IDs,
		"properties": []string{"id", "name", "domainId"},
	})
	if err != nil {
		return "", false, err
	}
	var gr jmapGetResponse
	if err := json.Unmarshal(getRaw, &gr); err != nil {
		return "", false, newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/get response", nil)
	}
	targetName := strings.ToLower(strings.TrimSpace(localpart))
	for _, item := range gr.List {
		var acc struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			DomainID string `json:"domainId"`
		}
		if json.Unmarshal(item, &acc) == nil && acc.DomainID == domainID && strings.EqualFold(acc.Name, targetName) {
			return acc.ID, true, nil
		}
	}
	return "", false, nil
}

func (c *StalwartJMAPClient) UpdateUserPassword(ctx context.Context, accountID, password string) error {
	_, raw, err := c.call(ctx, "x:Account/set", map[string]any{
		"update": map[string]any{
			accountID: map[string]any{
				"credentials": map[string]any{
					"0": map[string]any{
						"@type":  "Password",
						"secret": password,
					},
				},
			},
		},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/set password update response", nil)
	}
	if _, failed := sr.NotUpdated[accountID]; failed {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected password update", nil)
	}
	return nil
}

func (c *StalwartJMAPClient) UpdateUserQuota(ctx context.Context, accountID string, quotaBytes int64) error {
	_, raw, err := c.call(ctx, "x:Account/set", map[string]any{
		"update": map[string]any{
			accountID: map[string]any{
				"quotas/maxDiskQuota": quotaBytes,
			},
		},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/set update response", nil)
	}
	if _, failed := sr.NotUpdated[accountID]; failed {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected quota update", nil)
	}
	return nil
}

// UpdateUserPermissions preserves any existing admin-configured permissions on the account
// and toggles only `authenticate` and `emailSend` inside disabledPermissions.
func (c *StalwartJMAPClient) UpdateUserPermissions(ctx context.Context, accountID string, disableAuth, disableSend bool) error {
	enabledPerms := map[string]bool{}
	disabledPerms := map[string]bool{}
	permType := "Inherit"

	if _, getRaw, err := c.call(ctx, "x:Account/get", map[string]any{
		"ids":        []string{accountID},
		"properties": []string{"permissions"},
	}); err == nil {
		var gr jmapGetResponse
		if json.Unmarshal(getRaw, &gr) == nil && len(gr.List) > 0 {
			var acc struct {
				Permissions struct {
					Type     string          `json:"@type"`
					Enabled  map[string]bool `json:"enabledPermissions"`
					Disabled map[string]bool `json:"disabledPermissions"`
				} `json:"permissions"`
			}
			if json.Unmarshal(gr.List[0], &acc) == nil && acc.Permissions.Type != "" {
				permType = acc.Permissions.Type
				for k, v := range acc.Permissions.Enabled {
					enabledPerms[k] = v
				}
				for k, v := range acc.Permissions.Disabled {
					disabledPerms[k] = v
				}
			}
		}
	}

	if disableAuth {
		disabledPerms["authenticate"] = true
	} else {
		delete(disabledPerms, "authenticate")
	}
	if disableSend {
		disabledPerms["emailSend"] = true
	} else {
		delete(disabledPerms, "emailSend")
	}

	var perms any
	if len(enabledPerms) == 0 && len(disabledPerms) == 0 && permType != "Replace" {
		perms = map[string]any{"@type": "Inherit"}
	} else {
		outType := "Merge"
		if permType == "Replace" {
			outType = "Replace"
		}
		perms = map[string]any{
			"@type":               outType,
			"enabledPermissions":  enabledPerms,
			"disabledPermissions": disabledPerms,
		}
	}
	_, raw, err := c.call(ctx, "x:Account/set", map[string]any{
		"update": map[string]any{
			accountID: map[string]any{
				"permissions": perms,
			},
		},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/set permissions response", nil)
	}
	if _, failed := sr.NotUpdated[accountID]; failed {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected permission update", nil)
	}
	return nil
}

// ReplaceExternalAppPassword mints a new secondary AppPassword via Stalwart v1.2.1 `x:AppPassword/set`
// (Stalwart generates and returns the secret once) and revokes prevCredID before returning.
func (c *StalwartJMAPClient) ReplaceExternalAppPassword(ctx context.Context, accountID, prevCredID string) (string, string, error) {
	args := map[string]any{
		"accountId": accountID,
		"create": map[string]any{
			"p0": map[string]any{
				"description": "Bryfo External Client",
			},
		},
	}
	if strings.TrimSpace(prevCredID) != "" {
		args["destroy"] = []string{strings.TrimSpace(prevCredID)}
	}
	_, raw, err := c.call(ctx, "x:AppPassword/set", args)
	if err != nil {
		return "", "", err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:AppPassword/set response", nil)
	}
	if _, failed := sr.NotCreated["p0"]; failed {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected external app password creation", nil)
	}
	if prev := strings.TrimSpace(prevCredID); prev != "" {
		if dErr, failed := sr.NotDestroyed[prev]; failed && !strings.EqualFold(dErr.Type, "notFound") {
			return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream failed to revoke previous app password", nil)
		}
	}
	createdRaw, ok := sr.Created["p0"]
	if !ok {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream did not confirm app password creation", nil)
	}
	var created struct {
		ID     string `json:"id"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(createdRaw, &created); err != nil || strings.TrimSpace(created.ID) == "" || strings.TrimSpace(created.Secret) == "" {
		return "", "", newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream returned incomplete app password credentials", nil)
	}
	return created.ID, created.Secret, nil
}

func (c *StalwartJMAPClient) RevokeAppPassword(ctx context.Context, accountID, credID string) error {
	if strings.TrimSpace(credID) == "" {
		return nil
	}
	_, raw, err := c.call(ctx, "x:AppPassword/set", map[string]any{
		"accountId": accountID,
		"destroy":   []string{strings.TrimSpace(credID)},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:AppPassword/set destroy response", nil)
	}
	if dErr, failed := sr.NotDestroyed[strings.TrimSpace(credID)]; failed && !strings.EqualFold(dErr.Type, "notFound") {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected app password revocation", nil)
	}
	return nil
}

func (c *StalwartJMAPClient) DeleteUserAccount(ctx context.Context, accountID string) error {
	if strings.TrimSpace(accountID) == "" {
		return nil
	}
	_, raw, err := c.call(ctx, "x:Account/set", map[string]any{
		"destroy": []string{accountID},
	})
	if err != nil {
		return err
	}
	var sr jmapSetResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "invalid x:Account/set destroy response", nil)
	}
	if setErr, failed := sr.NotDestroyed[accountID]; failed {
		if strings.EqualFold(setErr.Type, "notFound") {
			return nil
		}
		return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream rejected account deletion", nil)
	}
	for _, d := range sr.Destroyed {
		if d == accountID {
			return nil
		}
	}
	return newDomainErr(http.StatusBadGateway, "MAILSERVER_UPSTREAM_ERROR", "upstream did not confirm account deletion", nil)
}

// GenerateDKIMKeyPair creates an Ed25519 or RSA-2048 key pair and returns
// (privateKeyPEM, dnsPublicKeyBase64). Private key PEM is kept in memory only
// and handed directly to Stalwart via x:DkimSignature/set.
func GenerateDKIMKeyPair(algorithm string) (string, string, error) {
	switch algorithm {
	case "ed25519":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", "", err
		}
		pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			return "", "", err
		}
		pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
		return string(pemBytes), base64.StdEncoding.EncodeToString(pub), nil
	case "rsa2048":
		priv, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return "", "", err
		}
		pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			return "", "", err
		}
		spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
		if err != nil {
			return "", "", err
		}
		pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
		return string(pemBytes), base64.StdEncoding.EncodeToString(spki), nil
	default:
		return "", "", newDomainErr(http.StatusBadRequest, "VALIDATION_ERROR", "unsupported dkim_algorithm", map[string]any{"field": "dkim_algorithm"})
	}
}

// ProbeMailProtocol performs a safe TLS/STARTTLS banner handshake against an IMAP or SMTP endpoint.
func ProbeMailProtocol(ctx context.Context, service string, ep Endpoint, defaultServerName string, allowPrivate bool) ConnectionCheck {
	start := time.Now()
	if !allowPrivate {
		if err := netguard.ValidateHostPort(ctx, ep.Host, ep.Port, false); err != nil {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_ENDPOINT_BLOCKED"}
		}
	}
	dial := netguard.NewSafeDialContext(8*time.Second, allowPrivate)
	addr := net.JoinHostPort(ep.Host, fmt.Sprintf("%d", ep.Port))
	rawConn, err := dial(ctx, "tcp", addr)
	if err != nil {
		ms := time.Since(start).Milliseconds()
		return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UNAVAILABLE"}
	}
	defer func() { _ = rawConn.Close() }()
	_ = rawConn.SetDeadline(time.Now().Add(8 * time.Second))

	serverName := strings.TrimSpace(ep.TLSServerName)
	if serverName == "" {
		serverName = strings.TrimSpace(defaultServerName)
	}
	if serverName == "" {
		serverName = ep.Host
	}
	tlsCfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}

	buf := make([]byte, 512)
	if ep.Security == "tls" {
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_ENDPOINT_BLOCKED"}
		}
		n, err := tlsConn.Read(buf)
		ms := time.Since(start).Milliseconds()
		if err != nil || n == 0 {
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
		banner := string(buf[:n])
		if (service == "imap" && !strings.HasPrefix(banner, "* OK")) || (service == "smtp" && !strings.HasPrefix(banner, "220")) {
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
		return ConnectionCheck{Service: service, Status: "pass", DurationMS: &ms}
	}

	// STARTTLS handshake probe
	n, err := rawConn.Read(buf)
	if err != nil || n == 0 {
		ms := time.Since(start).Milliseconds()
		return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
	}
	if service == "imap" {
		if _, err := rawConn.Write([]byte("a1 STARTTLS\r\n")); err != nil {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
		n, err = rawConn.Read(buf)
		if err != nil || !strings.Contains(string(buf[:n]), "a1 OK") {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
	} else {
		if _, err := rawConn.Write([]byte("EHLO bryfo.probe\r\n")); err != nil {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
		_, _ = rawConn.Read(buf)
		if _, err := rawConn.Write([]byte("STARTTLS\r\n")); err != nil {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
		n, err = rawConn.Read(buf)
		if err != nil || !strings.HasPrefix(string(buf[:n]), "220") {
			ms := time.Since(start).Milliseconds()
			return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_UPSTREAM_ERROR"}
		}
	}
	tlsConn := tls.Client(rawConn, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		ms := time.Since(start).Milliseconds()
		return ConnectionCheck{Service: service, Status: "fail", DurationMS: &ms, Code: "MAILSERVER_ENDPOINT_BLOCKED"}
	}
	ms := time.Since(start).Milliseconds()
	return ConnectionCheck{Service: service, Status: "pass", DurationMS: &ms}
}
