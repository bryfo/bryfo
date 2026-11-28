package auth

import (
	"encoding/base64"
	"testing"
	"time"

	"bryfo/internal/crypto"

	"github.com/pquerna/otp/totp"
)

func TestTOTPEncryptDecryptAndValidate(t *testing.T) {
	rawKey := make([]byte, 32)
	for i := range rawKey {
		rawKey[i] = byte(i + 1)
	}
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString(rawKey))
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}
	svc := &Service{keyring: kr}

	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "Bryfo",
		AccountName: "tester@example.com",
	})
	if err != nil {
		t.Fatalf("totp.Generate: %v", err)
	}

	enc, err := svc.encryptTOTPSecret(key.Secret())
	if err != nil {
		t.Fatalf("encryptTOTPSecret: %v", err)
	}
	dec, err := svc.decryptTOTPSecret(enc)
	if err != nil {
		t.Fatalf("decryptTOTPSecret: %v", err)
	}
	if dec != key.Secret() {
		t.Fatalf("decrypted secret mismatch: got %q want %q", dec, key.Secret())
	}

	code, err := totp.GenerateCode(dec, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	if !totp.Validate(code, dec) {
		t.Fatalf("expected generated TOTP code %s to validate", code)
	}
	if totp.Validate("000000", dec) && code != "000000" {
		t.Fatalf("expected wrong code to fail validation")
	}
}
