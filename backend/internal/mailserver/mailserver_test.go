package mailserver

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/settings"
)

func TestLocalpartContractMatrix(t *testing.T) {
	valid := []string{
		"a",
		"hi",
		"a.b",
		"a_b",
		"a-b",
		"x9",
		strings.Repeat("a", 64),
	}
	for _, tc := range valid {
		if err := ValidateLocalpart(tc); err != nil {
			t.Fatalf("expected localpart %q to be valid, got %v", tc, err)
		}
	}

	invalid := []string{
		"",
		strings.Repeat("a", 65),
		"a..b",
		".ab",
		"ab.",
		"-ab",
		"ab_",
		"a+b",
		"A",
		"中文",
		" hi",
		"hi ",
		"hi\n",
	}
	for _, tc := range invalid {
		err := ValidateLocalpart(tc)
		de, ok := AsDomainError(err)
		if !ok || de.Code != "INVALID_LOCALPART" {
			t.Fatalf("expected INVALID_LOCALPART for %q, got %v", tc, err)
		}
	}

	reserved := []string{"admin", "admin-team", "abuse2", "noreply", "no-reply", "postmaster"}
	for _, tc := range reserved {
		if !IsReservedLocalpart(tc, nil) {
			t.Fatalf("expected %q to be reserved by built-in denylist", tc)
		}
	}
	if !IsReservedLocalpart("team1", []string{"team"}) {
		t.Fatalf("expected team1 to match custom reserved prefix 'team'")
	}
	if IsReservedLocalpart("alice", []string{"team"}) {
		t.Fatalf("expected alice not to be reserved")
	}
}

func TestGenerateDKIMKeyPairEd25519AndRSA(t *testing.T) {
	privPEM, pubB64, err := GenerateDKIMKeyPair("ed25519")
	if err != nil {
		t.Fatalf("GenerateDKIMKeyPair(ed25519): %v", err)
	}
	block, _ := pem.Decode([]byte(privPEM))
	if block == nil {
		t.Fatalf("expected valid PEM block for ed25519")
	}
	pubRaw, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		t.Fatalf("expected 32-byte raw ed25519 pubkey, got len=%d err=%v", len(pubRaw), err)
	}

	rsaPEM, rsaPubB64, err := GenerateDKIMKeyPair("rsa2048")
	if err != nil {
		t.Fatalf("GenerateDKIMKeyPair(rsa2048): %v", err)
	}
	rBlock, _ := pem.Decode([]byte(rsaPEM))
	if rBlock == nil {
		t.Fatalf("expected valid PEM block for rsa2048")
	}
	spki, err := base64.StdEncoding.DecodeString(rsaPubB64)
	if err != nil {
		t.Fatalf("decode rsa pubkey: %v", err)
	}
	if _, err := x509.ParsePKIXPublicKey(spki); err != nil {
		t.Fatalf("expected valid PKIX SPKI DER for rsa2048: %v", err)
	}
}

type fakeDNSResolver struct {
	mx  map[string][]*net.MX
	txt map[string][]string
}

func (f *fakeDNSResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if recs, ok := f.mx[name]; ok {
		return recs, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *fakeDNSResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if recs, ok := f.txt[name]; ok {
		return recs, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestVerifyDomainDNS(t *testing.T) {
	_, pubKey, err := GenerateDKIMKeyPair("ed25519")
	if err != nil {
		t.Fatalf("GenerateDKIMKeyPair: %v", err)
	}
	in := DomainDNSInput{
		Domain:         "example.com",
		PublicHostname: "mx.example.com",
		PublicIPv4:     "203.0.113.10",
		DKIMSelector:   "bryfo1",
		DKIMAlgorithm:  "ed25519",
		DKIMPublicKey:  pubKey,
		VerifyToken:    "tok123456",
	}

	// Split DKIM TXT into two chunks to confirm segmented TXT reassembly.
	fullDKIM := "v=DKIM1; k=ed25519; p=" + pubKey
	half := len(fullDKIM) / 2
	resolver := &fakeDNSResolver{
		mx: map[string][]*net.MX{
			"example.com": {{Host: "mx.example.com.", Pref: 10}},
		},
		txt: map[string][]string{
			"_bryfo-verify.example.com":     {"bryfo-site-verification=tok123456"},
			"example.com":                   {"v=spf1 mx ip4:203.0.113.10 ~all"},
			"bryfo1._domainkey.example.com": {fullDKIM[:half], fullDKIM[half:]},
			"_dmarc.example.com":            {"v=DMARC1; p=quarantine; rua=mailto:postmaster@example.com"},
		},
	}

	recs, ok := VerifyDomainDNS(context.Background(), resolver, in)
	if !ok {
		t.Fatalf("expected all DNS records to pass, got %+v", recs)
	}
	for _, r := range recs {
		if r.Status != "pass" {
			t.Fatalf("expected purpose=%s pass, got %s (found=%v)", r.Purpose, r.Status, r.Found)
		}
	}

	// Multiple SPF records must fail (RFC 7208 PermError).
	resolver.txt["example.com"] = []string{"v=spf1 mx ~all", "v=spf1 ip4:203.0.113.10 -all"}
	recs, ok = VerifyDomainDNS(context.Background(), resolver, in)
	if ok {
		t.Fatalf("expected duplicate SPF records to fail verification")
	}
	for _, r := range recs {
		if r.Purpose == "spf" && r.Status != "mismatch" {
			t.Fatalf("expected spf mismatch on duplicate SPF, got %s", r.Status)
		}
	}

	// Revoked DKIM empty p= and duplicate DKIM tags must fail verification.
	resolver.txt["example.com"] = []string{"v=spf1 mx -all"}
	for _, badDKIM := range []string{
		"v=DKIM1; k=ed25519; p=",
		"v=DKIM1; k=ed25519; p=MCowBQYDK2VwAyEA1234567890abcdef; p=SECONDKEY",
	} {
		resolver.txt["bryfo1._domainkey.example.com"] = []string{badDKIM}
		recs, ok = VerifyDomainDNS(context.Background(), resolver, in)
		if ok {
			t.Fatalf("expected bad DKIM record %q to fail verification", badDKIM)
		}
		for _, r := range recs {
			if r.Purpose == "dkim" && r.Status != "mismatch" {
				t.Fatalf("expected dkim mismatch for %q, got %s", badDKIM, r.Status)
			}
		}
	}
}

func TestStalwartJMAPClientAndOriginPinning(t *testing.T) {
	var srvURL string
	var lastMethod string
	var lastArgs map[string]any
	crossOriginAPI := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/.well-known/jmap":
			http.Redirect(w, r, "/jmap/session", http.StatusTemporaryRedirect)
		case "/jmap/session":
			apiURL := srvURL + "/jmap"
			if crossOriginAPI {
				apiURL = "https://evil.example.net/jmap"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"apiUrl": apiURL,
				"capabilities": map[string]any{
					jmapCoreCapability:     map[string]any{},
					stalwartJMAPCapability: map[string]any{},
				},
			})
		case "/jmap":
			var req struct {
				MethodCalls [][]json.RawMessage `json:"methodCalls"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.Unmarshal(req.MethodCalls[0][0], &lastMethod)
			lastArgs = map[string]any{}
			_ = json.Unmarshal(req.MethodCalls[0][1], &lastArgs)

			switch lastMethod {
			case "x:Domain/query":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"methodResponses": [][]any{{"x:Domain/query", map[string]any{"ids": []string{}}, "c0"}},
				})
			case "x:Domain/set":
				if _, ok := lastArgs["create"]; ok {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"methodResponses": [][]any{{"x:Domain/set", map[string]any{
							"created": map[string]any{"d0": map[string]any{"id": "dom-opaque-1"}},
						}, "c0"}},
					})
				} else {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"methodResponses": [][]any{{"x:Domain/set", map[string]any{
							"destroyed": []string{"dom-opaque-1"},
						}, "c0"}},
					})
				}
			case "x:Account/get":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"methodResponses": [][]any{{"x:Account/get", map[string]any{
						"list": []map[string]any{
							{
								"id":       "acc-opaque-42",
								"name":     "alice",
								"domainId": "dom-opaque-1",
								"permissions": map[string]any{
									"@type":               "Merge",
									"enabledPermissions":  map[string]bool{"jmapAccess": true},
									"disabledPermissions": map[string]bool{"customAdminFlag": true},
								},
							},
						},
					}, "c0"}},
				})
			case "x:Account/set":
				if createMap, ok := lastArgs["create"].(map[string]any); ok {
					entry := createMap["a0"].(map[string]any)
					creds := entry["credentials"].(map[string]any)
					if _, hasZero := creds["0"]; !hasZero {
						t.Errorf("expected numeric key '0' in credentials List, got %+v", creds)
					}
					if entry["name"] == "taken" {
						_ = json.NewEncoder(w).Encode(map[string]any{
							"methodResponses": [][]any{{"x:Account/set", map[string]any{
								"notCreated": map[string]any{"a0": map[string]any{"type": "alreadyExists", "description": "duplicate"}},
							}, "c0"}},
						})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"methodResponses": [][]any{{"x:Account/set", map[string]any{
							"created": map[string]any{"a0": map[string]any{
								"id": "acc-opaque-42",
								"credentials": map[string]any{
									"0": map[string]any{"credentialId": "cred-1"},
								},
							}},
						}, "c0"}},
					})
					return
				}
				if updMap, ok := lastArgs["update"].(map[string]any); ok {
					if accUpd, ok := updMap["acc-opaque-42"].(map[string]any); ok {
						if perms, ok := accUpd["permissions"].(map[string]any); ok {
							dis := perms["disabledPermissions"].(map[string]any)
							if dis["customAdminFlag"] != true || dis["authenticate"] != true {
								t.Errorf("expected UpdateUserPermissions to preserve customAdminFlag and set authenticate, got %+v", perms)
							}
						}
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"methodResponses": [][]any{{"x:Account/set", map[string]any{
						"updated":   map[string]any{"acc-opaque-42": map[string]any{}},
						"destroyed": []string{"acc-opaque-42"},
					}, "c0"}},
				})
			case "x:AppPassword/set":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"methodResponses": [][]any{{"x:AppPassword/set", map[string]any{
						"created": map[string]any{
							"p0": map[string]any{"id": "app-cred-9", "secret": "stalwart-minted-app-pass"},
						},
						"destroyed": []string{"app-cred-1"},
					}, "c0"}},
				})
			}
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfg := Config{
		Enabled:        true,
		ProviderKind:   "sidecar",
		PublicHostname: "mx.example.com",
		JMAPBaseURL:    srv.URL,
		JMAPAuth:       "bearer",
		InternalIMAP:   Endpoint{Host: "stalwart", Port: 993, Security: "tls"},
		InternalSMTP:   Endpoint{Host: "stalwart", Port: 465, Security: "tls"},
	}

	cli, err := NewStalwartJMAPClient(cfg, "test-api-key", true)
	if err != nil {
		t.Fatalf("NewStalwartJMAPClient: %v", err)
	}
	if err := cli.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	domID, err := cli.CreateDomain(context.Background(), "example.com")
	if err != nil || domID != "dom-opaque-1" {
		t.Fatalf("CreateDomain got id=%q err=%v", domID, err)
	}
	accID, credID, err := cli.CreateUserAccount(context.Background(), domID, "alice", "StrongPass!1234", 1073741824)
	if err != nil || accID != "acc-opaque-42" || credID != "cred-1" {
		t.Fatalf("CreateUserAccount got acc=%q cred=%q err=%v", accID, credID, err)
	}
	if _, _, err := cli.CreateUserAccount(context.Background(), domID, "taken", "StrongPass!1234", 1073741824); err == nil {
		t.Fatalf("expected ADDRESS_UNAVAILABLE on duplicate upstream account")
	} else if de, ok := AsDomainError(err); !ok || de.Code != "ADDRESS_UNAVAILABLE" {
		t.Fatalf("expected ADDRESS_UNAVAILABLE, got %v", err)
	}
	if err := cli.UpdateUserPermissions(context.Background(), accID, true, true); err != nil {
		t.Fatalf("UpdateUserPermissions: %v", err)
	}
	if err := cli.UpdateUserPassword(context.Background(), accID, "RotatedRetryPass!99"); err != nil {
		t.Fatalf("UpdateUserPassword: %v", err)
	}
	newAppID, newAppSecret, err := cli.ReplaceExternalAppPassword(context.Background(), accID, "app-cred-1")
	if err != nil || newAppID != "app-cred-9" || newAppSecret != "stalwart-minted-app-pass" {
		t.Fatalf("ReplaceExternalAppPassword got id=%q secret=%q err=%v", newAppID, newAppSecret, err)
	}
	if err := cli.RevokeAppPassword(context.Background(), accID, "app-cred-1"); err != nil {
		t.Fatalf("RevokeAppPassword: %v", err)
	}
	if err := cli.DeleteUserAccount(context.Background(), accID); err != nil {
		t.Fatalf("DeleteUserAccount: %v", err)
	}

	// Cross-origin apiUrl must be rejected by origin pinning!
	crossOriginAPI = true
	cli2, err := NewStalwartJMAPClient(cfg, "test-api-key", true)
	if err != nil {
		t.Fatalf("NewStalwartJMAPClient(2): %v", err)
	}
	err = cli2.Ping(context.Background())
	if de, ok := AsDomainError(err); !ok || de.Code != "MAILSERVER_ENDPOINT_BLOCKED" {
		t.Fatalf("expected MAILSERVER_ENDPOINT_BLOCKED for cross-origin apiUrl, got %v", err)
	}
}

func TestConfigSecurityRulesCloudVsSelfHosted(t *testing.T) {
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	// 1. Cloud mode must reject external_client != nil.
	cloudCfg := &config.Config{DeploymentMode: "cloud", MailAllowPrivateServers: false}
	cloudSvc := NewService(nil, settings.NewMemoryStore(cloudCfg, kr), kr, cloudCfg, nil, nil, nil)
	secret := "super-secret-token"
	_, err = cloudSvc.SaveConfig(context.Background(), ConfigInput{
		Config: Config{
			Enabled:        true,
			ProviderKind:   "sidecar",
			PublicHostname: "mx.example.com",
			JMAPBaseURL:    "http://stalwart:8080",
			JMAPAuth:       "bearer",
			InternalIMAP:   Endpoint{Host: "stalwart", Port: 993, Security: "tls"},
			InternalSMTP:   Endpoint{Host: "stalwart", Port: 465, Security: "tls"},
			ExternalClient: &ExternalClientSettings{
				IMAP: ExternalEndpoint{Host: "mx.example.com", Port: 993, Security: "tls"},
				SMTP: ExternalEndpoint{Host: "mx.example.com", Port: 465, Security: "tls"},
			},
		},
		AdminSecret: &secret,
	})
	if de, ok := AsDomainError(err); !ok || de.Code != "EXTERNAL_CLIENT_NOT_ALLOWED" {
		t.Fatalf("expected EXTERNAL_CLIENT_NOT_ALLOWED in cloud mode, got %v", err)
	}

	// 2. Self-hosted mode requires secret initially, preserves it on non-origin updates, requires re-entry on origin change.
	shCfg := &config.Config{DeploymentMode: "self_hosted", MailAllowPrivateServers: true}
	shSvc := NewService(nil, settings.NewMemoryStore(shCfg, kr), kr, shCfg, nil, nil, nil)
	base := Config{
		Enabled:        true,
		ProviderKind:   "sidecar",
		PublicHostname: "mx.example.com",
		JMAPBaseURL:    "http://stalwart:8080",
		JMAPAuth:       "bearer",
		InternalIMAP:   Endpoint{Host: "stalwart", Port: 993, Security: "tls"},
		InternalSMTP:   Endpoint{Host: "stalwart", Port: 465, Security: "tls"},
		ExternalClient: &ExternalClientSettings{
			IMAP: ExternalEndpoint{Host: "mx.example.com", Port: 993, Security: "tls"},
			SMTP: ExternalEndpoint{Host: "mx.example.com", Port: 465, Security: "tls"},
		},
	}
	if _, err := shSvc.SaveConfig(context.Background(), ConfigInput{Config: base}); err == nil {
		t.Fatalf("expected MAILSERVER_CREDENTIAL_REQUIRED on initial save without secret")
	} else if de, ok := AsDomainError(err); !ok || de.Code != "MAILSERVER_CREDENTIAL_REQUIRED" {
		t.Fatalf("expected MAILSERVER_CREDENTIAL_REQUIRED, got %v", err)
	}

	masked := "********"
	if _, err := shSvc.SaveConfig(context.Background(), ConfigInput{Config: base, AdminSecret: &masked}); err == nil {
		t.Fatalf("expected VALIDATION_ERROR on masked secret")
	}

	resp, err := shSvc.SaveConfig(context.Background(), ConfigInput{Config: base, AdminSecret: &secret})
	if err != nil {
		t.Fatalf("SaveConfig initial: %v", err)
	}
	if !resp.AdminSecretSet || !resp.Capabilities.ExternalClientAllowed {
		t.Fatalf("expected admin_secret_set=true and external_client_allowed=true, got %+v", resp)
	}

	// Update hostname without re-entering secret -> allowed.
	base.PublicHostname = "mail.example.com"
	if _, err := shSvc.SaveConfig(context.Background(), ConfigInput{Config: base}); err != nil {
		t.Fatalf("expected non-origin update without secret to succeed, got %v", err)
	}

	// Sidecar mode MUST still block arbitrary private hosts like postgres:5432 or cloud metadata IP.
	_, err = cloudSvc.SaveConfig(context.Background(), ConfigInput{
		Config: Config{
			Enabled:        true,
			ProviderKind:   "sidecar",
			PublicHostname: "mx.example.com",
			JMAPBaseURL:    "http://169.254.169.254:8080",
			JMAPAuth:       "bearer",
			InternalIMAP:   Endpoint{Host: "postgres", Port: 5432, Security: "tls"},
			InternalSMTP:   Endpoint{Host: "valkey", Port: 6379, Security: "tls"},
		},
		AdminSecret: &secret,
	})
	if de, ok := AsDomainError(err); !ok || de.Code != "MAILSERVER_ENDPOINT_BLOCKED" {
		t.Fatalf("expected MAILSERVER_ENDPOINT_BLOCKED when sidecar points to non-approved internal host, got %v", err)
	}

	// Change JMAP origin without secret -> must reject.
	base.JMAPBaseURL = "http://stalwart:443"
	if _, err := shSvc.SaveConfig(context.Background(), ConfigInput{Config: base}); err == nil {
		t.Fatalf("expected MAILSERVER_CREDENTIAL_REQUIRED when changing origin")
	} else if de, ok := AsDomainError(err); !ok || de.Code != "MAILSERVER_CREDENTIAL_REQUIRED" {
		t.Fatalf("expected MAILSERVER_CREDENTIAL_REQUIRED on origin change, got %v", err)
	}
}

func TestSPFMechanismOrderAndQualifiers(t *testing.T) {
	if !spfMatchesOutbound("v=spf1 mx -all", "203.0.113.10", "") {
		t.Fatalf("expected v=spf1 mx -all to pass")
	}
	if !spfMatchesOutbound("v=spf1 +mx ~all", "203.0.113.10", "") {
		t.Fatalf("expected v=spf1 +mx ~all to pass")
	}
	if spfMatchesOutbound("v=spf1 -all mx", "203.0.113.10", "") {
		t.Fatalf("expected mx after -all to be rejected")
	}
	if spfMatchesOutbound("v=spf1 -mx -all", "203.0.113.10", "") {
		t.Fatalf("expected -mx fail qualifier to be rejected")
	}
	if spfMatchesOutbound("v=spf1 mx +all", "203.0.113.10", "") {
		t.Fatalf("expected permissive +all to be rejected")
	}
}
