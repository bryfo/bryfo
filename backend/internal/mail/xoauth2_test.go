package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func buildTestJWT(t *testing.T, header, payload map[string]any) string {
	t.Helper()
	hRaw, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	pRaw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(hRaw) + "." +
		base64.RawURLEncoding.EncodeToString(pRaw) + "." +
		base64.RawURLEncoding.EncodeToString([]byte("test-signature"))
}

func TestResolveOAuthUserInfoMicrosoftIDToken(t *testing.T) {
	now := time.Now()
	clientID := "00000000-1111-2222-3333-444444444444"

	// Transport fails immediately if Graph userinfo is ever dialed for an Outlook-scoped token.
	failTransport := roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		t.Fatal("resolveOAuthUserInfo must not call graph.microsoft.com/oidc/userinfo when id_token carries email")
		return nil, nil
	})
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Transport: failTransport})
	oc := &oauth2.Config{ClientID: clientID}

	// 1. Personal Microsoft Account (MSA tenant 9188040d-...)
	msaIDToken := buildTestJWT(t,
		map[string]any{"alg": "RS256", "typ": "JWT"},
		map[string]any{
			"iss":                "https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0",
			"aud":                clientID,
			"exp":                now.Add(1 * time.Hour).Unix(),
			"email":              "User.Name@Outlook.example",
			"preferred_username": "User.Name@Outlook.example",
			"name":               "Outlook User",
		},
	)
	tok := (&oauth2.Token{AccessToken: "EwB4A8l6BAAU-compact-outlook-msa-token"}).WithExtra(map[string]any{
		"id_token": msaIDToken,
	})
	email, name, err := resolveOAuthUserInfo(ctx, oc, tok, "microsoft")
	if err != nil {
		t.Fatalf("MSA resolveOAuthUserInfo failed: %v", err)
	}
	if email != "user.name@outlook.example" || name != "Outlook User" {
		t.Fatalf("got (%q, %q), want (user.name@outlook.example, Outlook User)", email, name)
	}

	// 2. Microsoft 365 tenant where email claim is absent and preferred_username holds the mailbox address
	m365IDToken := buildTestJWT(t,
		map[string]any{"alg": "RS256"},
		map[string]any{
			"iss":                "https://login.microsoftonline.com/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/v2.0",
			"aud":                []string{clientID},
			"exp":                now.Add(1 * time.Hour).Unix(),
			"preferred_username": "member@corp.example",
			"name":               "Corp Member",
		},
	)
	tokM365 := (&oauth2.Token{AccessToken: "eyJ-outlook-resource-jwt"}).WithExtra(map[string]any{
		"id_token": m365IDToken,
	})
	email2, name2, err := resolveOAuthUserInfo(ctx, oc, tokM365, "microsoft")
	if err != nil || email2 != "member@corp.example" || name2 != "Corp Member" {
		t.Fatalf("M365 resolveOAuthUserInfo = (%q, %q, %v)", email2, name2, err)
	}

	// 3. Reject audience mismatch, expired token, alg=none, and spoofed issuer
	badCases := []struct {
		name    string
		header  map[string]any
		payload map[string]any
	}{
		{
			name:   "wrong audience",
			header: map[string]any{"alg": "RS256"},
			payload: map[string]any{
				"iss":   "https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0",
				"aud":   "other-client-id",
				"exp":   now.Add(1 * time.Hour).Unix(),
				"email": "user@outlook.example",
			},
		},
		{
			name:   "expired token",
			header: map[string]any{"alg": "RS256"},
			payload: map[string]any{
				"iss":   "https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0",
				"aud":   clientID,
				"exp":   now.Add(-5 * time.Minute).Unix(),
				"email": "user@outlook.example",
			},
		},
		{
			name:   "alg none",
			header: map[string]any{"alg": "none"},
			payload: map[string]any{
				"iss":   "https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0",
				"aud":   clientID,
				"exp":   now.Add(1 * time.Hour).Unix(),
				"email": "user@outlook.example",
			},
		},
		{
			name:   "wrong issuer",
			header: map[string]any{"alg": "RS256"},
			payload: map[string]any{
				"iss":   "https://evil.example/v2.0",
				"aud":   clientID,
				"exp":   now.Add(1 * time.Hour).Unix(),
				"email": "user@outlook.example",
			},
		},
	}
	for _, bc := range badCases {
		t.Run(bc.name, func(t *testing.T) {
			badTok := (&oauth2.Token{AccessToken: "tok"}).WithExtra(map[string]any{
				"id_token": buildTestJWT(t, bc.header, bc.payload),
			})
			if _, _, err := resolveOAuthUserInfo(ctx, oc, badTok, "microsoft"); err == nil {
				t.Fatalf("expected validation error for %s", bc.name)
			}
		})
	}
}
