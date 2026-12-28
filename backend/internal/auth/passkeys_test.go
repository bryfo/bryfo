//go:build !local_lite

package auth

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
	"errors"
	"testing"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/google/uuid"
)

type virtualPasskeyAuthenticator struct {
	credID    []byte
	privKey   *ecdsa.PrivateKey
	aaguid    [16]byte
	signCount uint32
	rpID      string
	origin    string
}

func newVirtualAuthenticator(t *testing.T, rpID, origin string) *virtualPasskeyAuthenticator {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	credID := make([]byte, 32)
	_, _ = rand.Read(credID)
	// Google Password Manager AAGUID for UX provider resolution test
	gpmUUID := uuid.MustParse("ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4")
	var aaguid [16]byte
	copy(aaguid[:], gpmUUID[:])
	return &virtualPasskeyAuthenticator{
		credID:  credID,
		privKey: priv,
		aaguid:  aaguid,
		rpID:    rpID,
		origin:  origin,
	}
}

func pad32(b []byte) []byte {
	if len(b) >= 32 {
		return b[len(b)-32:]
	}
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}

func (a *virtualPasskeyAuthenticator) buildRegistrationJSON(t *testing.T, challengeB64 string) []byte {
	t.Helper()
	clientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.create",
		"challenge": challengeB64,
		"origin":    a.origin,
	})

	// COSE EC2 P-256 public key (alg=-7 ES256, kty=2, crv=1)
	coseKeyMap := map[int]any{
		1:  2,
		3:  -7,
		-1: 1,
		-2: pad32(a.privKey.PublicKey.X.Bytes()),
		-3: pad32(a.privKey.PublicKey.Y.Bytes()),
	}
	cosePub, err := cbor.Marshal(coseKeyMap)
	if err != nil {
		t.Fatalf("cbor.Marshal coseKey: %v", err)
	}

	rpHash := sha256.Sum256([]byte(a.rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	// Flags: UP(0x01) | UV(0x04) | BE(0x08) | BS(0x10) | AT(0x40) = 0x5d
	authData.WriteByte(0x5d)
	_ = binary.Write(&authData, binary.BigEndian, a.signCount)
	authData.Write(a.aaguid[:])
	_ = binary.Write(&authData, binary.BigEndian, uint16(len(a.credID)))
	authData.Write(a.credID)
	authData.Write(cosePub)

	attObj, err := cbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData.Bytes(),
	})
	if err != nil {
		t.Fatalf("cbor.Marshal attObj: %v", err)
	}

	idB64 := base64.RawURLEncoding.EncodeToString(a.credID)
	raw, _ := json.Marshal(map[string]any{
		"id":    idB64,
		"rawId": idB64,
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
			"transports":        []string{"internal", "hybrid"},
		},
	})
	return raw
}

func (a *virtualPasskeyAuthenticator) buildAssertionJSON(t *testing.T, challengeB64 string, userHandle []byte) []byte {
	t.Helper()
	a.signCount++
	clientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.get",
		"challenge": challengeB64,
		"origin":    a.origin,
	})
	clientDataHash := sha256.Sum256(clientData)

	rpHash := sha256.Sum256([]byte(a.rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	// Flags: UP(0x01) | UV(0x04) | BE(0x08) | BS(0x10) = 0x1d
	authData.WriteByte(0x1d)
	_ = binary.Write(&authData, binary.BigEndian, a.signCount)

	var signedPayload bytes.Buffer
	signedPayload.Write(authData.Bytes())
	signedPayload.Write(clientDataHash[:])
	digest := sha256.Sum256(signedPayload.Bytes())

	sig, err := ecdsa.SignASN1(rand.Reader, a.privKey, digest[:])
	if err != nil {
		t.Fatalf("ecdsa.SignASN1: %v", err)
	}

	idB64 := base64.RawURLEncoding.EncodeToString(a.credID)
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

func TestPasskeysRegistrationLoginStepUpOwnershipAndManagementSQLite(t *testing.T) {
	ctx := context.Background()
	d := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, d, nil); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	rawKey := make([]byte, 32)
	_, _ = rand.Read(rawKey)
	kr, err := crypto.NewKeyRing("v1:" + base64.StdEncoding.EncodeToString(rawKey))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	const rpID = "mail.bryfo.example"
	const origin = "https://mail.bryfo.example"
	cfg := &config.Config{
		DeploymentMode: "self_hosted",
		AppPublicURL:   origin,
	}
	svc := NewServiceWithDB(d, nil, kr, cfg, nil)

	// Seed two active users (Alice and Bob) to verify ownership isolation on Step-Up
	now := dbx.NowUTC()
	aliceID := uuid.New()
	bobID := uuid.New()
	for _, u := range []struct {
		id    uuid.UUID
		email string
		name  string
	}{
		{aliceID, "alice@bryfo.example", "Alice"},
		{bobID, "bob@bryfo.example", "Bob"},
	} {
		if _, err := d.Exec(ctx, `
			INSERT INTO users (id, email, display_name, role, is_active, settings_json, created_at, updated_at)
			VALUES ($1, $2, $3, 'admin', TRUE, '{}', $4, $4)
		`, u.id, u.email, u.name, now); err != nil {
			t.Fatalf("seed user %s: %v", u.email, err)
		}
	}

	aliceAuth := newVirtualAuthenticator(t, rpID, origin)
	bobAuth := newVirtualAuthenticator(t, rpID, origin)

	// 1. Register Alice's passkey
	regChalID, regOpts, err := svc.BeginPasskeyRegistration(ctx, aliceID, false)
	if err != nil {
		t.Fatalf("BeginPasskeyRegistration(alice): %v", err)
	}
	if regOpts.RelyingParty.ID != rpID {
		t.Fatalf("rp.id = %q, want %q", regOpts.RelyingParty.ID, rpID)
	}
	regRespJSON := aliceAuth.buildRegistrationJSON(t, base64.RawURLEncoding.EncodeToString(regOpts.Challenge))
	created, err := svc.FinishPasskeyRegistration(ctx, aliceID, regChalID, "", regRespJSON)
	if err != nil {
		t.Fatalf("FinishPasskeyRegistration(alice): %v", err)
	}
	if created.ProviderName != "Google Password Manager" || created.Name != "Google Password Manager" {
		t.Fatalf("expected AAGUID provider name Google Password Manager, got name=%q provider=%q", created.Name, created.ProviderName)
	}
	if !created.BackupEligible || !created.BackupState {
		t.Fatalf("expected backup flags true, got %+v", created)
	}

	// Register Bob's passkey too (used for cross-user Step-Up spoofing check)
	bobRegID, bobRegOpts, err := svc.BeginPasskeyRegistration(ctx, bobID, false)
	if err != nil {
		t.Fatalf("BeginPasskeyRegistration(bob): %v", err)
	}
	bobRegJSON := bobAuth.buildRegistrationJSON(t, base64.RawURLEncoding.EncodeToString(bobRegOpts.Challenge))
	if _, err := svc.FinishPasskeyRegistration(ctx, bobID, bobRegID, "Bob Key", bobRegJSON); err != nil {
		t.Fatalf("FinishPasskeyRegistration(bob): %v", err)
	}

	// 2. GetUserByID now reports HasPasskeys = true
	aliceUser, err := svc.GetUserByID(ctx, aliceID)
	if err != nil || !aliceUser.HasPasskeys {
		t.Fatalf("expected HasPasskeys=true for Alice, got (%+v, %v)", aliceUser, err)
	}

	// 3. Discoverable primary passkey login for Alice
	loginChalID, loginOpts, err := svc.BeginPasskeyLogin(ctx, "127.0.0.1")
	if err != nil {
		t.Fatalf("BeginPasskeyLogin: %v", err)
	}
	if len(loginOpts.AllowedCredentials) != 0 || loginOpts.RelyingPartyID != rpID {
		t.Fatalf("expected discoverable login options with rpId=%q and empty allowCredentials, got %+v", rpID, loginOpts)
	}
	loginAssert := aliceAuth.buildAssertionJSON(t, base64.RawURLEncoding.EncodeToString(loginOpts.Challenge), aliceID[:])
	sess, loggedInUser, err := svc.FinishPasskeyLogin(ctx, loginChalID, loginAssert, "127.0.0.1", "TestBrowser/1.0")
	if err != nil || sess == nil || loggedInUser == nil || loggedInUser.ID != aliceID || sess.LoginMethod != "passkey" {
		t.Fatalf("FinishPasskeyLogin = (%+v, %+v, %v)", sess, loggedInUser, err)
	}

	// 4. Unknown credential during login returns ErrPasskeyNotFound (HTTP 404 for Signal API)
	unkAuth := newVirtualAuthenticator(t, rpID, origin)
	unkChalID, unkOpts, err := svc.BeginPasskeyLogin(ctx, "127.0.0.1")
	if err != nil {
		t.Fatalf("BeginPasskeyLogin(unknown): %v", err)
	}
	unkAssert := unkAuth.buildAssertionJSON(t, base64.RawURLEncoding.EncodeToString(unkOpts.Challenge), aliceID[:])
	if _, _, err := svc.FinishPasskeyLogin(ctx, unkChalID, unkAssert, "127.0.0.1", "TestBrowser/1.0"); !errors.Is(err, ErrPasskeyNotFound) {
		t.Fatalf("expected ErrPasskeyNotFound for unknown credential, got %v", err)
	}

	// 5. Passkey Step-Up enforces strict allowCredentials AND user ownership
	stepChalID, stepOpts, err := svc.BeginPasskeyStepUp(ctx, aliceID, sess.SessionID)
	if err != nil {
		t.Fatalf("BeginPasskeyStepUp: %v", err)
	}
	if stepOpts.UserVerification != protocol.VerificationRequired {
		t.Fatalf("Step-Up userVerification = %q, want %q", stepOpts.UserVerification, protocol.VerificationRequired)
	}
	if len(stepOpts.AllowedCredentials) != 1 || base64.RawURLEncoding.EncodeToString(stepOpts.AllowedCredentials[0].CredentialID) != created.CredentialID {
		t.Fatalf("Step-Up allowCredentials must be strictly scoped to Alice's credential, got %+v", stepOpts.AllowedCredentials)
	}

	// Spoofing attempt: submit Bob's valid passkey against Alice's Step-Up challenge -> MUST BE REJECTED!
	spoofAssert := bobAuth.buildAssertionJSON(t, base64.RawURLEncoding.EncodeToString(stepOpts.Challenge), bobID[:])
	if _, _, err := svc.FinishPasskeyStepUp(ctx, aliceID, sess.SessionID, stepChalID, spoofAssert, "127.0.0.1"); !errors.Is(err, ErrPasskeyOwnershipMismatch) {
		t.Fatalf("expected ErrPasskeyOwnershipMismatch when Bob's passkey used for Alice's Step-Up, got %v", err)
	}

	// Legitimate Alice Step-Up succeeds and mints a valid session-bound X-Bryfo-Step-Up token
	stepChalID2, stepOpts2, err := svc.BeginPasskeyStepUp(ctx, aliceID, sess.SessionID)
	if err != nil {
		t.Fatalf("BeginPasskeyStepUp #2: %v", err)
	}
	aliceStepAssert := aliceAuth.buildAssertionJSON(t, base64.RawURLEncoding.EncodeToString(stepOpts2.Challenge), aliceID[:])
	stepTok, ttlSec, err := svc.FinishPasskeyStepUp(ctx, aliceID, sess.SessionID, stepChalID2, aliceStepAssert, "127.0.0.1")
	if err != nil || stepTok == "" || ttlSec <= 0 {
		t.Fatalf("FinishPasskeyStepUp = (%q, %d, %v)", stepTok, ttlSec, err)
	}
	if !svc.ValidateStepUpTokenForSession(ctx, aliceID, sess.SessionID, stepTok) {
		t.Fatal("ValidateStepUpTokenForSession should return true for passkey Step-Up token")
	}

	// 6. Management CRUD: List (server rp_id + unpadded Base64URL userId), Rename, Delete
	listResp, err := svc.ListPasskeys(ctx, aliceID)
	if err != nil || listResp.RPID != rpID || listResp.PasskeyUserID != EncodePasskeyUserID(aliceID) || len(listResp.Passkeys) != 1 {
		t.Fatalf("ListPasskeys = (%+v, %v)", listResp, err)
	}
	if listResp.Passkeys[0].LastUsedAt == nil {
		t.Fatal("expected LastUsedAt to be recorded after login & step-up")
	}
	renamed, err := svc.RenamePasskey(ctx, aliceID, created.ID, "MacBook Touch ID")
	if err != nil || renamed.Name != "MacBook Touch ID" {
		t.Fatalf("RenamePasskey = (%+v, %v)", renamed, err)
	}
	// Deleting the sole passkey on a passwordless account without OIDC MUST fail to prevent self-lockout.
	if err := svc.DeletePasskey(ctx, aliceID, created.ID); !errors.Is(err, ErrPasskeyLastFactor) {
		t.Fatalf("expected ErrPasskeyLastFactor deleting last factor, got %v", err)
	}
	// Once the account has a second sign-in factor (local password), deleting the passkey succeeds.
	if _, err := d.Exec(ctx, `UPDATE users SET password_hash = 'argon2id$test' WHERE id = $1`, aliceID); err != nil {
		t.Fatalf("set password_hash: %v", err)
	}
	if err := svc.DeletePasskey(ctx, aliceID, created.ID); err != nil {
		t.Fatalf("DeletePasskey: %v", err)
	}
	listAfter, err := svc.ListPasskeys(ctx, aliceID)
	if err != nil || len(listAfter.Passkeys) != 0 {
		t.Fatalf("expected 0 passkeys after delete, got (%+v, %v)", listAfter, err)
	}
	svc.Stop()
}

func TestPasskeysHardeningDuplicateCloneWarningAndOriginGuard(t *testing.T) {
	ctx := context.Background()
	d := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, d, nil); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	rawKey := make([]byte, 32)
	_, _ = rand.Read(rawKey)
	kr, err := crypto.NewKeyRing("v1:" + base64.StdEncoding.EncodeToString(rawKey))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	const rpID = "mail.bryfo.example"
	const origin = "https://mail.bryfo.example"
	svc := NewServiceWithDB(d, nil, kr, &config.Config{
		DeploymentMode: "self_hosted",
		AppPublicURL:   origin,
	}, nil)
	defer svc.Stop()

	var cloneEvents []AuditEvent
	svc.SetAlertObserver(func(_ context.Context, evt AuditEvent) {
		if evt.Action == "auth.passkey.clone_warning" {
			cloneEvents = append(cloneEvents, evt)
		}
	})

	now := dbx.NowUTC()
	uid := uuid.New()
	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, display_name, role, is_active, settings_json, created_at, updated_at)
		VALUES ($1, 'clone@bryfo.example', 'Clone Test', 'member', TRUE, '{}', $2, $2)
	`, uid, now); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	authDev := newVirtualAuthenticator(t, rpID, origin)
	authDev.signCount = 5

	regID, regOpts, err := svc.BeginPasskeyRegistration(ctx, uid, false)
	if err != nil {
		t.Fatalf("BeginPasskeyRegistration: %v", err)
	}
	regJSON := authDev.buildRegistrationJSON(t, base64.RawURLEncoding.EncodeToString(regOpts.Challenge))
	rec, err := svc.FinishPasskeyRegistration(ctx, uid, regID, "Primary Key", regJSON)
	if err != nil {
		t.Fatalf("FinishPasskeyRegistration: %v", err)
	}

	// Duplicate credential_id insert maps to ErrPasskeyAlreadyExists (409).
	dupID, dupOpts, err := svc.BeginPasskeyRegistration(ctx, uid, false)
	if err != nil {
		t.Fatalf("BeginPasskeyRegistration dup: %v", err)
	}
	dupJSON := authDev.buildRegistrationJSON(t, base64.RawURLEncoding.EncodeToString(dupOpts.Challenge))
	if _, err := svc.FinishPasskeyRegistration(ctx, uid, dupID, "Dup Key", dupJSON); !errors.Is(err, ErrPasskeyAlreadyExists) {
		t.Fatalf("expected ErrPasskeyAlreadyExists, got %v", err)
	}

	// Trigger CloneWarning by regressing signCount from 5 to 2 (buildAssertionJSON increments to 3).
	authDev.signCount = 2
	loginID, loginOpts, err := svc.BeginPasskeyLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("BeginPasskeyLogin: %v", err)
	}
	assertJSON := authDev.buildAssertionJSON(t, base64.RawURLEncoding.EncodeToString(loginOpts.Challenge), uid[:])
	if _, _, err := svc.FinishPasskeyLogin(ctx, loginID, assertJSON, "203.0.113.10", "CloneBrowser/1.0"); err != nil {
		t.Fatalf("FinishPasskeyLogin with lower signCount: %v", err)
	}
	if len(cloneEvents) != 1 {
		t.Fatalf("expected 1 auth.passkey.clone_warning event, got %d", len(cloneEvents))
	}
	evt := cloneEvents[0]
	if evt.TargetID != rec.ID.String() || evt.IPAddress != "203.0.113.10" || evt.Metadata["credential_id"] != rec.CredentialID || evt.Metadata["user_id"] != uid.String() {
		t.Fatalf("unexpected clone_warning event: %+v", evt)
	}

	// StandardAuditActions must include all passkey audit events.
	actionSet := make(map[string]bool, len(StandardAuditActions))
	for _, a := range StandardAuditActions {
		actionSet[a] = true
	}
	for _, want := range []string{
		"auth.passkey.registered",
		"auth.passkey.renamed",
		"auth.passkey.deleted",
		"auth.passkey.clone_warning",
	} {
		if !actionSet[want] {
			t.Fatalf("StandardAuditActions missing %q", want)
		}
	}

	// Origin & local mode guards.
	localSvc := NewServiceWithDB(d, nil, kr, &config.Config{
		DeploymentMode: "local",
		AppPublicURL:   "http://127.0.0.1:8080",
	}, nil)
	defer localSvc.Stop()
	if localSvc.IsWebAuthnAvailable() {
		t.Fatal("expected IsWebAuthnAvailable=false in local mode")
	}
	if _, _, err := localSvc.BeginPasskeyLogin(ctx, "127.0.0.1"); !errors.Is(err, ErrFeatureUnavailableInLocalMode) {
		t.Fatalf("expected ErrFeatureUnavailableInLocalMode in local mode, got %v", err)
	}

	for _, tc := range []struct {
		name string
		cfg  *config.Config
		want bool
	}{
		{
			name: "127.0.0.1 app url incompatible with localhost rp_id",
			cfg:  &config.Config{DeploymentMode: "self_hosted", AppPublicURL: "http://127.0.0.1:8080"},
			want: false,
		},
		{
			name: "explicit localhost rp_id paired with 127.0.0.1 origin",
			cfg:  &config.Config{DeploymentMode: "self_hosted", WebAuthnRPID: "localhost", WebAuthnRPOrigins: []string{"http://127.0.0.1:8080"}},
			want: false,
		},
		{
			name: "mismatched domain origin",
			cfg:  &config.Config{DeploymentMode: "self_hosted", WebAuthnRPID: "example.com", WebAuthnRPOrigins: []string{"https://other.com"}},
			want: false,
		},
		{
			name: "http localhost valid",
			cfg:  &config.Config{DeploymentMode: "self_hosted", AppPublicURL: "http://localhost:8080"},
			want: true,
		},
		{
			name: "subdomain matches rp_id",
			cfg:  &config.Config{DeploymentMode: "self_hosted", WebAuthnRPID: "bryfo.example", WebAuthnRPOrigins: []string{"https://mail.bryfo.example"}},
			want: true,
		},
	} {
		s := NewServiceWithDB(d, nil, kr, tc.cfg, nil)
		got := s.IsWebAuthnAvailable()
		s.Stop()
		if got != tc.want {
			t.Fatalf("%s: IsWebAuthnAvailable() = %v, want %v", tc.name, got, tc.want)
		}
	}
	ipSvc := NewServiceWithDB(d, nil, kr, &config.Config{
		DeploymentMode: "self_hosted",
		AppPublicURL:   "http://127.0.0.1:8080",
	}, nil)
	defer ipSvc.Stop()
	if _, _, err := ipSvc.BeginPasskeyLogin(ctx, "127.0.0.1"); !errors.Is(err, ErrWebAuthnUnavailable) {
		t.Fatalf("expected ErrWebAuthnUnavailable for 127.0.0.1 origin, got %v", err)
	}
}
