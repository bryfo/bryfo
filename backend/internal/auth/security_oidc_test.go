//go:build !local_lite

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
)

func TestOIDCStateCookieMismatchRejected(t *testing.T) {
	rdb, cleanup := startMiniRedis(t)
	defer cleanup()

	svc := NewService(nil, rdb, newTestKeyRing(t), &config.Config{}, nil)
	ctx := context.Background()

	// OIDC Login CSRF browser-binding cookie check rejects missing/mismatched cookie
	rawState, _ := json.Marshal(oidcState{
		Verifier:    "pkce-verifier",
		Nonce:       "nonce-123",
		BindingHash: crypto.SHA256Hex("browser-secret-cookie"),
	})
	_ = rdb.Set(ctx, "oidc:state:st1", rawState, time.Minute).Err()
	if _, err := svc.CompleteOIDCWithOptions(ctx, "code-1", "st1", "198.51.100.99", "UA", OIDCCompleteOptions{
		RequireStateCookie: true,
		StateCookieValue:   "attacker-wrong-cookie",
	}); !errors.Is(err, ErrOIDCStateMismatch) {
		t.Fatalf("expected ErrOIDCStateMismatch on mismatched OIDC state cookie, got %v", err)
	}
}
