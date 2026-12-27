package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPKCEValidationAndS256(t *testing.T) {
	verifier := strings.Repeat("aB0-_", 10) // 50 chars, valid RFC 7636
	if !isValidPKCEParam(verifier) {
		t.Fatalf("expected valid verifier %q", verifier)
	}
	challenge := computePKCES256(verifier)
	if !isValidPKCEParam(challenge) {
		t.Fatalf("expected valid S256 challenge %q", challenge)
	}
	if isValidPKCEParam("too-short") {
		t.Fatalf("short string must be rejected")
	}
	if isValidPKCEParam(strings.Repeat("a", 44) + "!") {
		t.Fatalf("invalid character must be rejected")
	}
}

func TestDesktopOIDCTicketSingleUseAndExpiry(t *testing.T) {
	svc := NewService(nil, nil, nil, nil, nil)
	ctx := context.Background()

	uid := uuid.New()
	verifier := "abcdefghijklmnopqrstuvwxyz0123456789-_ABCDEFG"
	challenge := computePKCES256(verifier)

	ticket, err := svc.issueDesktopOIDCTicket(ctx, desktopOIDCTicket{
		UserID:        uid,
		CodeChallenge: challenge,
		TOTPRequired:  true,
	})
	if err != nil {
		t.Fatalf("issueDesktopOIDCTicket failed: %v", err)
	}
	if ticket == "" {
		t.Fatalf("expected non-empty ticket")
	}

	got, err := svc.consumeDesktopOIDCTicket(ctx, ticket)
	if err != nil {
		t.Fatalf("consumeDesktopOIDCTicket failed: %v", err)
	}
	if got.UserID != uid || got.CodeChallenge != challenge || !got.TOTPRequired {
		t.Fatalf("unexpected payload: %+v", got)
	}

	// Second consumption must fail (strictly single-use).
	if _, err := svc.consumeDesktopOIDCTicket(ctx, ticket); !errors.Is(err, ErrDesktopTicketInvalid) {
		t.Fatalf("expected ErrDesktopTicketInvalid on replay, got %v", err)
	}

	// Expired ticket must fail.
	expiredTicket, err := svc.issueDesktopOIDCTicket(ctx, desktopOIDCTicket{
		UserID:        uid,
		CodeChallenge: challenge,
	})
	if err != nil {
		t.Fatalf("issue expired ticket failed: %v", err)
	}
	svc.memRateMu.Lock()
	for k, v := range svc.memDesktopTickets {
		v.expiresAt = time.Now().Add(-time.Second)
		svc.memDesktopTickets[k] = v
	}
	svc.memRateMu.Unlock()
	if _, err := svc.consumeDesktopOIDCTicket(ctx, expiredTicket); !errors.Is(err, ErrDesktopTicketInvalid) {
		t.Fatalf("expected ErrDesktopTicketInvalid on expired ticket, got %v", err)
	}
}

func TestExchangeDesktopOIDCTicketRejectsBadPKCE(t *testing.T) {
	svc := NewService(nil, nil, nil, nil, nil)
	ctx := context.Background()

	// Invalid verifier format rejected before ticket lookup.
	if _, err := svc.ExchangeDesktopOIDCTicket(ctx, "some-ticket", "short", "", "127.0.0.1", "BryfoDesktop/1.0"); !errors.Is(err, ErrDesktopPKCEInvalid) {
		t.Fatalf("expected ErrDesktopPKCEInvalid, got %v", err)
	}

	uid := uuid.New()
	goodVerifier := "abcdefghijklmnopqrstuvwxyz0123456789-_ABCDEFG"
	wrongVerifier := "ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ"
	ticket, err := svc.issueDesktopOIDCTicket(ctx, desktopOIDCTicket{
		UserID:        uid,
		CodeChallenge: computePKCES256(goodVerifier),
	})
	if err != nil {
		t.Fatalf("issue ticket failed: %v", err)
	}
	if _, err := svc.ExchangeDesktopOIDCTicket(ctx, ticket, wrongVerifier, "", "127.0.0.1", "BryfoDesktop/1.0"); !errors.Is(err, ErrDesktopPKCEInvalid) {
		t.Fatalf("expected ErrDesktopPKCEInvalid for mismatched verifier, got %v", err)
	}
	// Ticket was consumed on the failed attempt; replaying even with the right verifier must fail.
	if _, err := svc.ExchangeDesktopOIDCTicket(ctx, ticket, goodVerifier, "", "127.0.0.1", "BryfoDesktop/1.0"); !errors.Is(err, ErrDesktopTicketInvalid) {
		t.Fatalf("expected ErrDesktopTicketInvalid after failed attempt consumed ticket, got %v", err)
	}
}
