package mail

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	migrationVaultVersion       = 1
	migrationVaultKDF           = "argon2id"
	migrationVaultTime          = uint32(3)
	migrationVaultMemoryKiB     = uint32(64 * 1024)
	migrationVaultThreads       = uint8(2)
	migrationVaultSaltLen       = 16
	migrationVaultNonceLen      = 12
	migrationVaultKeyLen        = uint32(32)
	minMigrationPassphraseRunes = 12

	// Upper bounds enforced when decrypting untrusted envelopes to prevent KDF DoS.
	maxMigrationVaultTime      = uint32(16)
	maxMigrationVaultMemoryKiB = uint32(512 * 1024)
	maxMigrationVaultThreads   = uint8(16)
)

var (
	migrationVaultAAD = []byte("bryfo-migration-vault-v1")

	ErrInvalidMigrationPassphrase = errors.New("invalid migration passphrase")
	ErrPassphraseTooShort         = errors.New("migration passphrase must be at least 12 characters")
	ErrInvalidMigrationArchive    = errors.New("invalid migration archive")
)

type MigrationVaultAccount struct {
	Email      string          `json:"email"`
	AuthType   string          `json:"auth_type"`
	SecretJSON json.RawMessage `json:"secret_json"`
}

type MigrationVaultPayload struct {
	Accounts      []MigrationVaultAccount `json:"accounts,omitempty"`
	ByokAPIKey    string                  `json:"byok_api_key,omitempty"`
	AliasProvider string                  `json:"alias_provider,omitempty"`
	AliasEndpoint string                  `json:"alias_endpoint,omitempty"`
	AliasAPIKey   string                  `json:"alias_api_key,omitempty"`
}

type MigrationVaultEnvelope struct {
	Version       int    `json:"version"`
	KDF           string `json:"kdf"`
	Time          uint32 `json:"time"`
	MemoryKiB     uint32 `json:"memory_kib"`
	Threads       uint8  `json:"threads"`
	SaltB64       string `json:"salt_b64"`
	NonceB64      string `json:"nonce_b64"`
	CiphertextB64 string `json:"ciphertext_b64"`
}

// ValidateMigrationPassphrase ensures the passphrase has at least 12 non-whitespace characters.
func ValidateMigrationPassphrase(passphrase string) error {
	if utf8.RuneCountInString(strings.TrimSpace(passphrase)) < minMigrationPassphraseRunes {
		return ErrPassphraseTooShort
	}
	return nil
}

// EncryptMigrationVault encrypts sensitive migration credentials with Argon2id + AES-256-GCM.
// Passphrase and plaintext are never included in returned errors.
func EncryptMigrationVault(payload *MigrationVaultPayload, passphrase string) (*MigrationVaultEnvelope, error) {
	if err := ValidateMigrationPassphrase(passphrase); err != nil {
		return nil, err
	}
	if payload == nil {
		payload = &MigrationVaultPayload{}
	}
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("mail.EncryptMigrationVault: marshal payload failed")
	}
	defer clear(plaintext)

	salt := make([]byte, migrationVaultSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("mail.EncryptMigrationVault: generate salt failed")
	}
	nonce := make([]byte, migrationVaultNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("mail.EncryptMigrationVault: generate nonce failed")
	}

	key := argon2.IDKey(
		[]byte(passphrase),
		salt,
		migrationVaultTime,
		migrationVaultMemoryKiB,
		migrationVaultThreads,
		migrationVaultKeyLen,
	)
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("mail.EncryptMigrationVault: cipher init failed")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("mail.EncryptMigrationVault: gcm init failed")
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, migrationVaultAAD)

	return &MigrationVaultEnvelope{
		Version:       migrationVaultVersion,
		KDF:           migrationVaultKDF,
		Time:          migrationVaultTime,
		MemoryKiB:     migrationVaultMemoryKiB,
		Threads:       migrationVaultThreads,
		SaltB64:       base64.StdEncoding.EncodeToString(salt),
		NonceB64:      base64.StdEncoding.EncodeToString(nonce),
		CiphertextB64: base64.StdEncoding.EncodeToString(ciphertext),
	}, nil
}

// DecryptMigrationVault authenticates and decrypts a MigrationVaultEnvelope using Argon2id + AES-256-GCM.
// Any envelope error, KDF bound violation, or GCM authentication failure returns ErrInvalidMigrationPassphrase.
func DecryptMigrationVault(env *MigrationVaultEnvelope, passphrase string) (*MigrationVaultPayload, error) {
	if env == nil || strings.TrimSpace(passphrase) == "" {
		return nil, ErrInvalidMigrationPassphrase
	}
	if env.Version != migrationVaultVersion || env.KDF != migrationVaultKDF {
		return nil, ErrInvalidMigrationPassphrase
	}
	if env.Time == 0 || env.Time > maxMigrationVaultTime ||
		env.MemoryKiB < 1024 || env.MemoryKiB > maxMigrationVaultMemoryKiB ||
		env.Threads == 0 || env.Threads > maxMigrationVaultThreads {
		return nil, ErrInvalidMigrationPassphrase
	}

	salt, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.SaltB64))
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return nil, ErrInvalidMigrationPassphrase
	}
	nonce, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.NonceB64))
	if err != nil || len(nonce) != migrationVaultNonceLen {
		return nil, ErrInvalidMigrationPassphrase
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.CiphertextB64))
	if err != nil || len(ciphertext) == 0 {
		return nil, ErrInvalidMigrationPassphrase
	}

	key := argon2.IDKey(
		[]byte(passphrase),
		salt,
		env.Time,
		env.MemoryKiB,
		env.Threads,
		migrationVaultKeyLen,
	)
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrInvalidMigrationPassphrase
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(nonce) != gcm.NonceSize() || len(ciphertext) < gcm.Overhead() {
		return nil, ErrInvalidMigrationPassphrase
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertext, migrationVaultAAD)
	if err != nil {
		return nil, ErrInvalidMigrationPassphrase
	}
	defer clear(plaintext)

	var payload MigrationVaultPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return nil, ErrInvalidMigrationPassphrase
	}
	return &payload, nil
}
