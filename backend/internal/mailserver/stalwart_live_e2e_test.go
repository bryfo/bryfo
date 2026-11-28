package mailserver

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveStalwartV121E2E exercises every StalwartJMAPClient method against a live
// pinned Stalwart v1.2.1 container when STALWART_E2E_URL, STALWART_E2E_USER, and
// STALWART_E2E_SECRET are provided. Skipped automatically during normal offline `go test`.
func TestLiveStalwartV121E2E(t *testing.T) {
	baseURL := strings.TrimSpace(os.Getenv("STALWART_E2E_URL"))
	user := strings.TrimSpace(os.Getenv("STALWART_E2E_USER"))
	secret := strings.TrimSpace(os.Getenv("STALWART_E2E_SECRET"))
	if baseURL == "" || secret == "" {
		t.Skip("STALWART_E2E_URL/STALWART_E2E_SECRET not set")
	}
	if user == "" {
		user = "admin"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cfg := Config{
		Enabled:        true,
		ProviderKind:   "sidecar",
		PublicHostname: "mx.e2e.test",
		JMAPBaseURL:    baseURL,
		JMAPAuth:       "basic",
		AdminUsername:  &user,
	}
	cli, err := NewStalwartJMAPClient(cfg, secret, true)
	if err != nil {
		t.Fatalf("NewStalwartJMAPClient: %v", err)
	}

	if err := cli.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	t.Log("Ping OK")

	domID, err := cli.CreateDomain(ctx, "bryfo-e2e.test")
	if err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
	t.Logf("CreateDomain OK: id=%s", domID)

	privPEM, pubB64, err := GenerateDKIMKeyPair("ed25519")
	if err != nil {
		t.Fatalf("GenerateDKIMKeyPair: %v", err)
	}
	if pubB64 == "" {
		t.Fatalf("expected non-empty DKIM public key")
	}
	dkimID, err := cli.CreateDkimSignature(ctx, domID, "bryfo", "ed25519", privPEM)
	if err != nil {
		t.Fatalf("CreateDkimSignature: %v", err)
	}
	t.Logf("CreateDkimSignature OK: id=%s", dkimID)

	hasBefore, err := cli.DomainHasPrincipals(ctx, domID)
	if err != nil {
		t.Fatalf("DomainHasPrincipals(before): %v", err)
	}
	if hasBefore {
		t.Fatalf("expected DomainHasPrincipals=false on fresh domain")
	}

	accID, primaryCredID, err := cli.CreateUserAccount(ctx, domID, "alice", "BryfoE2EStrongPass!2026", 1073741824)
	if err != nil {
		t.Fatalf("CreateUserAccount: %v", err)
	}
	t.Logf("CreateUserAccount OK: id=%s primaryCred=%s", accID, primaryCredID)

	foundID, found, err := cli.FindUserAccount(ctx, domID, "alice")
	if err != nil {
		t.Fatalf("FindUserAccount(alice): %v", err)
	}
	if !found || foundID != accID {
		t.Fatalf("FindUserAccount(alice) expected (%s, true), got (%s, %v)", accID, foundID, found)
	}
	_, foundMissing, err := cli.FindUserAccount(ctx, domID, "nobody")
	if err != nil {
		t.Fatalf("FindUserAccount(nobody): %v", err)
	}
	if foundMissing {
		t.Fatalf("expected FindUserAccount(nobody)=false")
	}
	t.Log("FindUserAccount OK")

	hasAfter, err := cli.DomainHasPrincipals(ctx, domID)
	if err != nil {
		t.Fatalf("DomainHasPrincipals(after): %v", err)
	}
	if !hasAfter {
		t.Fatalf("expected DomainHasPrincipals=true after creating alice")
	}

	if err := cli.UpdateUserQuota(ctx, accID, 2147483648); err != nil {
		t.Fatalf("UpdateUserQuota: %v", err)
	}
	t.Log("UpdateUserQuota OK")

	if err := cli.UpdateUserPermissions(ctx, accID, false, true); err != nil {
		t.Fatalf("UpdateUserPermissions(disableSend): %v", err)
	}
	if err := cli.UpdateUserPermissions(ctx, accID, true, true); err != nil {
		t.Fatalf("UpdateUserPermissions(suspend): %v", err)
	}
	if err := cli.UpdateUserPermissions(ctx, accID, false, false); err != nil {
		t.Fatalf("UpdateUserPermissions(restore): %v", err)
	}
	t.Log("UpdateUserPermissions OK")

	cred1, sec1, err := cli.ReplaceExternalAppPassword(ctx, accID, "")
	if err != nil {
		t.Fatalf("ReplaceExternalAppPassword(1st): %v", err)
	}
	if cred1 == "" || sec1 == "" {
		t.Fatalf("expected non-empty cred1/sec1, got (%q, len=%d)", cred1, len(sec1))
	}
	t.Logf("ReplaceExternalAppPassword(1st) OK: credID=%s secretLen=%d", cred1, len(sec1))

	cred2, sec2, err := cli.ReplaceExternalAppPassword(ctx, accID, cred1)
	if err != nil {
		t.Fatalf("ReplaceExternalAppPassword(2nd): %v", err)
	}
	if cred2 == "" || sec2 == "" || cred2 == cred1 {
		t.Fatalf("expected distinct cred2/sec2, got (%q, len=%d)", cred2, len(sec2))
	}
	t.Logf("ReplaceExternalAppPassword(2nd) OK: credID=%s secretLen=%d", cred2, len(sec2))

	if err := cli.RevokeAppPassword(ctx, accID, cred2); err != nil {
		t.Fatalf("RevokeAppPassword: %v", err)
	}
	t.Log("RevokeAppPassword OK")

	if err := cli.DeleteUserAccount(ctx, accID); err != nil {
		t.Fatalf("DeleteUserAccount: %v", err)
	}
	t.Log("DeleteUserAccount OK")

	hasEnd, err := cli.DomainHasPrincipals(ctx, domID)
	if err != nil {
		t.Fatalf("DomainHasPrincipals(end): %v", err)
	}
	if hasEnd {
		t.Fatalf("expected DomainHasPrincipals=false after deleting alice")
	}

	if err := cli.DeleteDkimSignature(ctx, dkimID); err != nil {
		t.Fatalf("DeleteDkimSignature: %v", err)
	}
	t.Log("DeleteDkimSignature OK")

	if err := cli.DeleteDomain(ctx, domID); err != nil {
		t.Fatalf("DeleteDomain: %v", err)
	}
	t.Log("DeleteDomain OK")
}
