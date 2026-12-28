//go:build !local_lite

package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"bryfo/internal/auth"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/settings"
	"bryfo/internal/sse"

	"github.com/fxamacker/cbor/v2"
	"github.com/google/uuid"
)

func buildTestPasskeyRegistration(t *testing.T, priv *ecdsa.PrivateKey, credID []byte, rpID, origin, challengeB64 string) json.RawMessage {
	t.Helper()
	pad32 := func(b []byte) []byte {
		if len(b) >= 32 {
			return b[len(b)-32:]
		}
		out := make([]byte, 32)
		copy(out[32-len(b):], b)
		return out
	}
	clientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.create",
		"challenge": challengeB64,
		"origin":    origin,
	})
	cosePub, _ := cbor.Marshal(map[int]any{
		1:  2,
		3:  -7,
		-1: 1,
		-2: pad32(priv.PublicKey.X.Bytes()),
		-3: pad32(priv.PublicKey.Y.Bytes()),
	})
	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x5d)
	_ = binary.Write(&authData, binary.BigEndian, uint32(0))
	authData.Write(make([]byte, 16))
	_ = binary.Write(&authData, binary.BigEndian, uint16(len(credID)))
	authData.Write(credID)
	authData.Write(cosePub)
	attObj, _ := cbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData.Bytes(),
	})
	idB64 := base64.RawURLEncoding.EncodeToString(credID)
	raw, _ := json.Marshal(map[string]any{
		"id":    idB64,
		"rawId": idB64,
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
			"transports":        []string{"internal"},
		},
	})
	return raw
}

func buildTestPasskeyAssertion(t *testing.T, priv *ecdsa.PrivateKey, credID, userHandle []byte, rpID, origin, challengeB64 string, signCount uint32) json.RawMessage {
	t.Helper()
	clientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.get",
		"challenge": challengeB64,
		"origin":    origin,
	})
	clientDataHash := sha256.Sum256(clientData)
	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x1d)
	_ = binary.Write(&authData, binary.BigEndian, signCount)
	var payload bytes.Buffer
	payload.Write(authData.Bytes())
	payload.Write(clientDataHash[:])
	digest := sha256.Sum256(payload.Bytes())
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("SignASN1: %v", err)
	}
	idB64 := base64.RawURLEncoding.EncodeToString(credID)
	raw, _ := json.Marshal(map[string]any{
		"id":    idB64,
		"rawId": idB64,
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"authenticatorData": base64.RawURLEncoding.EncodeToString(authData.Bytes()),
			"signature":         base64.RawURLEncoding.EncodeToString(sig),
			"userHandle":        base64.RawURLEncoding.EncodeToString(userHandle),
		},
	})
	return raw
}

func TestPasskeyHTTPFlowRegisterLoginStepUpAndDelete(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	rawKey := make([]byte, 32)
	_, _ = rand.Read(rawKey)
	kr, err := crypto.NewKeyRing("v1:" + base64.StdEncoding.EncodeToString(rawKey))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}
	cfg := &config.Config{
		DeploymentMode: "self_hosted",
		CookieSecure:   false,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := settings.NewStoreWithDB(database, kr, cfg)
	hub := sse.NewHub(nil, logger)
	defer hub.Shutdown()

	authSvc := auth.NewServiceWithDB(database, nil, kr, cfg, logger)
	authSvc.SetSettingsStore(st)
	authSvc.SetSSEHub(hub)
	const testEmail = "passkey-e2e@example.com"
	const testPassword = "Passkey-E2E-Password-123!"
	if err := authSvc.EnsureBootstrapAdmin(ctx, testEmail, testPassword, "Passkey Tester"); err != nil {
		t.Fatalf("EnsureBootstrapAdmin: %v", err)
	}
	var testUserID uuid.UUID
	if err := database.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, testEmail).Scan(&testUserID); err != nil {
		t.Fatalf("lookup test user: %v", err)
	}

	router := NewRouter(authSvc, nil, nil, nil, nil, nil, nil, st, nil, hub, "", logger)
	ts := httptest.NewServer(router)
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	rpID := "localhost"
	origin := "http://localhost:" + u.Port()
	cfg.AppPublicURL = origin
	cfg.WebAuthnRPID = rpID
	cfg.WebAuthnRPOrigins = []string{origin}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	postJSON := func(cli *http.Client, path string, body any, headers map[string]string) *http.Response {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(http.MethodPost, origin+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		return resp
	}

	// 1. Sign in with password & obtain initial Step-Up token
	resp := postJSON(client, "/api/v1/auth/login", map[string]any{"email": testEmail, "password": testPassword}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d", resp.StatusCode)
	}
	resp = postJSON(client, "/api/v1/auth/step-up", map[string]any{"password": testPassword}, nil)
	var initStep struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&initStep)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || initStep.Token == "" {
		t.Fatalf("initial step-up failed: status=%d", resp.StatusCode)
	}

	// 2. Register passkey via HTTP
	resp = postJSON(client, "/api/v1/auth/passkeys/register/begin", map[string]any{}, map[string]string{auth.StepUpHeaderName: initStep.Token})
	var regBegin struct {
		ChallengeID string `json:"challenge_id"`
		Options     struct {
			Challenge string `json:"challenge"`
			RP        struct {
				ID string `json:"id"`
			} `json:"rp"`
		} `json:"options"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&regBegin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || regBegin.ChallengeID == "" || regBegin.Options.RP.ID != rpID {
		t.Fatalf("register/begin unexpected: status=%d body=%+v", resp.StatusCode, regBegin)
	}

	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	credID := make([]byte, 32)
	_, _ = rand.Read(credID)
	regCred := buildTestPasskeyRegistration(t, priv, credID, rpID, origin, regBegin.Options.Challenge)

	resp = postJSON(client, "/api/v1/auth/passkeys/register/finish", map[string]any{
		"challenge_id": regBegin.ChallengeID,
		"name":         "Test Touch ID",
		"credential":   regCred,
	}, map[string]string{auth.StepUpHeaderName: initStep.Token})
	var regFin struct {
		Passkey auth.PasskeyRecord `json:"passkey"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&regFin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || regFin.Passkey.ID == uuid.Nil || regFin.Passkey.Name != "Test Touch ID" {
		t.Fatalf("register/finish unexpected: status=%d body=%+v", resp.StatusCode, regFin)
	}

	// 3. Fresh unauthenticated client signs in purely with Passkey
	jar2, _ := cookiejar.New(nil)
	client2 := &http.Client{Jar: jar2, Timeout: 10 * time.Second}
	resp = postJSON(client2, "/api/v1/auth/passkeys/login/begin", nil, nil)
	var loginBegin struct {
		ChallengeID string `json:"challenge_id"`
		Options     struct {
			Challenge string `json:"challenge"`
			RPID      string `json:"rpId"`
		} `json:"options"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginBegin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || loginBegin.Options.RPID != rpID {
		t.Fatalf("login/begin unexpected: status=%d body=%+v", resp.StatusCode, loginBegin)
	}

	loginAssert := buildTestPasskeyAssertion(t, priv, credID, testUserID[:], rpID, origin, loginBegin.Options.Challenge, 1)
	resp = postJSON(client2, "/api/v1/auth/passkeys/login/finish", map[string]any{
		"challenge_id": loginBegin.ChallengeID,
		"credential":   loginAssert,
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login/finish status = %d, want 200", resp.StatusCode)
	}

	// 4. Passkey Step-Up using the passkey-authenticated session
	resp = postJSON(client2, "/api/v1/auth/passkeys/step-up/begin", nil, nil)
	var stepBegin struct {
		ChallengeID string `json:"challenge_id"`
		Options     struct {
			Challenge        string `json:"challenge"`
			AllowCredentials []struct {
				ID string `json:"id"`
			} `json:"allowCredentials"`
		} `json:"options"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&stepBegin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(stepBegin.Options.AllowCredentials) != 1 {
		t.Fatalf("step-up/begin unexpected: status=%d body=%+v", resp.StatusCode, stepBegin)
	}

	stepAssert := buildTestPasskeyAssertion(t, priv, credID, testUserID[:], rpID, origin, stepBegin.Options.Challenge, 2)
	resp = postJSON(client2, "/api/v1/auth/passkeys/step-up/finish", map[string]any{
		"challenge_id": stepBegin.ChallengeID,
		"credential":   stepAssert,
	}, nil)
	var passkeyStep struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&passkeyStep)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || passkeyStep.Token == "" {
		t.Fatalf("step-up/finish failed: status=%d body=%+v", resp.StatusCode, passkeyStep)
	}

	// 5. Delete passkey using the passkey-minted Step-Up token (permitted because password factor exists)
	delReq, _ := http.NewRequest(http.MethodDelete, origin+"/api/v1/auth/passkeys/"+regFin.Passkey.ID.String(), nil)
	delReq.Header.Set("Origin", origin)
	delReq.Header.Set(auth.StepUpHeaderName, passkeyStep.Token)
	resp, err = client2.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE passkey: %v", err)
	}
	var delResp struct {
		OK       bool                 `json:"ok"`
		RPID     string               `json:"rp_id"`
		Passkeys []auth.PasskeyRecord `json:"passkeys"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&delResp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !delResp.OK || delResp.RPID != rpID || len(delResp.Passkeys) != 0 {
		t.Fatalf("DELETE passkey unexpected: status=%d body=%+v", resp.StatusCode, delResp)
	}

	// 6. Attempt login with now-deleted passkey -> MUST return HTTP 404 PASSKEY_NOT_FOUND for Signal API!
	resp = postJSON(client2, "/api/v1/auth/passkeys/login/begin", nil, nil)
	var loginBegin2 struct {
		ChallengeID string `json:"challenge_id"`
		Options     struct {
			Challenge string `json:"challenge"`
		} `json:"options"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginBegin2)
	resp.Body.Close()
	deletedAssert := buildTestPasskeyAssertion(t, priv, credID, testUserID[:], rpID, origin, loginBegin2.Options.Challenge, 3)
	resp = postJSON(client2, "/api/v1/auth/passkeys/login/finish", map[string]any{
		"challenge_id": loginBegin2.ChallengeID,
		"credential":   deletedAssert,
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted passkey login status = %d, want 404", resp.StatusCode)
	}
}
