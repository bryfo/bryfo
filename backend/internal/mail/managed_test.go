package mail

import (
	"context"
	"errors"
	"strings"
	"testing"

	"bryfo/internal/netguard"
)

func TestDialAccountIMAPManagedSSRFIsolation(t *testing.T) {
	svc := NewService(nil, nil, nil, nil, nil, nil)
	svc.SetAllowPrivateServers(false)

	// 1. Custom (non-managed) account targeting loopback MUST still be blocked by netguard.
	customAcc := &Account{
		IMAPHost:     "127.0.0.1",
		IMAPPort:     993,
		IMAPSecurity: "tls",
		AuthType:     "password",
		Username:     "user@example.com",
		IsManaged:    false,
	}
	_, err := svc.DialAccountIMAP(context.Background(), customAcc, "secret", nil)
	if err == nil || !errors.Is(err, netguard.ErrBlockedAddress) {
		t.Fatalf("expected custom account to be blocked by netguard.ErrBlockedAddress, got %v", err)
	}

	// 2. Managed account without resolver fails closed (ErrManagedMailboxSuspended).
	managedAcc := &Account{
		IMAPHost:     "127.0.0.1",
		IMAPPort:     1,
		IMAPSecurity: "tls",
		AuthType:     "password",
		Username:     "alice@example.com",
		IsManaged:    true,
	}
	_, err = svc.DialAccountIMAP(context.Background(), managedAcc, "secret", nil)
	if !errors.Is(err, ErrManagedMailboxSuspended) {
		t.Fatalf("expected managed account without resolver to fail closed with ErrManagedMailboxSuspended, got %v", err)
	}

	// 3. Managed account with trusted resolver uses derived endpoint and bypasses public-only block
	// (connection will fail at TCP dial refused rather than netguard.ErrBlockedAddress).
	resolverCalled := false
	svc.SetManagedHooks(
		func(_ context.Context, _ *Account) (*ManagedDialOverride, error) {
			resolverCalled = true
			return &ManagedDialOverride{
				IMAPHost:          "127.0.0.1",
				IMAPPort:          1,
				IMAPSecurity:      "tls",
				IMAPTLSServerName: "mx.example.com",
				AllowPrivate:      true,
			}, nil
		},
		nil,
		nil,
		nil,
	)
	_, err = svc.DialAccountIMAP(context.Background(), managedAcc, "secret", nil)
	if !resolverCalled {
		t.Fatalf("expected managedDialResolver to be invoked")
	}
	if err == nil || errors.Is(err, netguard.ErrBlockedAddress) || strings.Contains(err.Error(), "imap dial blocked") {
		t.Fatalf("expected managed account dial to bypass netguard block and attempt TCP dial, got %v", err)
	}
}
