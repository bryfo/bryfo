package crypto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"
)

func TestKeyRingEncryptDecryptAndRotation(t *testing.T) {
	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32))

	kr1, err := NewKeyRing("1:" + k1)
	if err != nil {
		t.Fatalf("NewKeyRing v1: %v", err)
	}
	ver1, ct1, err := kr1.Encrypt([]byte("app-password-v1"))
	if err != nil {
		t.Fatalf("Encrypt v1: %v", err)
	}
	if ver1 != 1 {
		t.Fatalf("expected version 1, got %d", ver1)
	}

	// 轮换到 v2 后，新加密使用 v2，仍能解密 v1 密文
	kr2, err := NewKeyRing("1:" + k1 + ",2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v1+v2: %v", err)
	}
	if kr2.CurrentVersion() != 2 {
		t.Fatalf("expected currentVersion=2, got %d", kr2.CurrentVersion())
	}

	plain1, err := kr2.Decrypt(ver1, ct1)
	if err != nil {
		t.Fatalf("Decrypt v1 with rotated ring: %v", err)
	}
	if string(plain1) != "app-password-v1" {
		t.Fatalf("unexpected plaintext: %q", string(plain1))
	}

	ver2, ct2, err := kr2.Encrypt([]byte("app-password-v2"))
	if err != nil || ver2 != 2 {
		t.Fatalf("Encrypt v2: ver=%d err=%v", ver2, err)
	}
	plain2, err := kr2.Decrypt(ver2, ct2)
	if err != nil || string(plain2) != "app-password-v2" {
		t.Fatalf("Decrypt v2: plain=%q err=%v", string(plain2), err)
	}

	// 篡改密文必须报错
	ct2[len(ct2)-1] ^= 0xff
	if _, err := kr2.Decrypt(ver2, ct2); err == nil {
		t.Fatal("expected tampered ciphertext to fail authentication")
	}
}

func TestArgon2idPasswordHashVerify(t *testing.T) {
	hash, err := HashPassword("StrongPass!2026")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	ok, err := VerifyPassword("StrongPass!2026", hash)
	if err != nil || !ok {
		t.Fatalf("expected valid password to verify: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword("WrongPass!2026", hash)
	if err != nil || ok {
		t.Fatalf("expected wrong password to fail: ok=%v err=%v", ok, err)
	}
}

func TestKeyRingFormatsAllZeroRejectionAndHKDF(t *testing.T) {
	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x33}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x44}, 32))

	// Bare 32-byte base64 defaults to version 1
	krBare, err := NewKeyRing(k1)
	if err != nil || krBare.CurrentVersion() != 1 {
		t.Fatalf("expected bare base64 key to parse as version 1: ver=%v err=%v", krBare, err)
	}
	ver, ct, err := krBare.Encrypt([]byte("hello-bare"))
	if err != nil || ver != 1 {
		t.Fatalf("Encrypt with bare key: ver=%d err=%v", ver, err)
	}

	// v1: and V2: prefixes must interoperate seamlessly with bare/numeric versions
	krPrefixed, err := NewKeyRing("v1:" + k1 + ", V2:" + k2)
	if err != nil || krPrefixed.CurrentVersion() != 2 {
		t.Fatalf("expected v1/V2 prefixed keys to parse: err=%v", err)
	}
	plain, err := krPrefixed.Decrypt(1, ct)
	if err != nil || string(plain) != "hello-bare" {
		t.Fatalf("Decrypt bare v1 ciphertext via v1+V2 ring: plain=%q err=%v", string(plain), err)
	}

	// Duplicate version must fail
	if _, err := NewKeyRing(k1 + ",1:" + k2); err == nil {
		t.Fatal("expected duplicate version 1 to fail")
	}

	// All-zero keys must be rejected across bare, 1:, and v1: formats
	zeroB64 := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	for _, spec := range []string{zeroB64, "1:" + zeroB64, "v1:" + zeroB64, "1:" + k1 + ",2:" + zeroB64} {
		if _, err := NewKeyRing(spec); !errors.Is(err, ErrAllZeroKey) {
			t.Fatalf("NewKeyRing(%q) expected ErrAllZeroKey, got %v", spec, err)
		}
	}

	// HKDF subkey derivation must be deterministic and domain-separated
	subA1, err := krBare.DeriveSubKey("bryfo/session-secret/v1", 32)
	if err != nil || len(subA1) != 32 {
		t.Fatalf("DeriveSubKey failed: len=%d err=%v", len(subA1), err)
	}
	subA2, err := krBare.DeriveSubKey("bryfo/session-secret/v1", 32)
	if err != nil || !bytes.Equal(subA1, subA2) {
		t.Fatal("expected deterministic HKDF output")
	}
	subOtherDomain, err := krBare.DeriveSubKey("bryfo/other-purpose/v1", 32)
	if err != nil || bytes.Equal(subA1, subOtherDomain) {
		t.Fatal("expected distinct HKDF output for different domain info")
	}
	// Adding a newer key version during key rotation must keep DeriveSubKey pinned to the earliest version
	subDuringRot, err := krPrefixed.DeriveSubKey("bryfo/session-secret/v1", 32)
	if err != nil || !bytes.Equal(subA1, subDuringRot) {
		t.Fatal("expected DeriveSubKey to remain stable when a higher key version is added to the ring")
	}
}
