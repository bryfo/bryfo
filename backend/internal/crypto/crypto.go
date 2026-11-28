package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/hkdf"
)

// ErrAllZeroKey 表示检测到全零占位密钥（如示例中的 AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=）。
var ErrAllZeroKey = errors.New("crypto.NewKeyRing: insecure all-zero placeholder key is prohibited")

// KeyRing 管理多版本 AES-256-GCM 密钥，Encrypt 总是使用最高版本密钥，Decrypt 按历史版本解密。
type KeyRing struct {
	keys           map[int][]byte
	minVersion     int
	currentVersion int
}

func NewKeyRing(spec string) (*KeyRing, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, fmt.Errorf("crypto.NewKeyRing: empty key specification")
	}
	kr := &KeyRing{keys: make(map[int][]byte)}
	for _, entry := range strings.Split(spec, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		var ver int
		var b64 string
		if verStr, rest, ok := strings.Cut(entry, ":"); ok {
			trimmedVer := strings.TrimSpace(verStr)
			trimmedVer = strings.TrimPrefix(strings.TrimPrefix(trimmedVer, "v"), "V")
			parsedVer, err := strconv.Atoi(trimmedVer)
			if err != nil || parsedVer <= 0 {
				return nil, fmt.Errorf("crypto.NewKeyRing: invalid key version %q", verStr)
			}
			ver = parsedVer
			b64 = rest
		} else {
			ver = 1
			b64 = entry
		}
		if _, exists := kr.keys[ver]; exists {
			return nil, fmt.Errorf("crypto.NewKeyRing: duplicate key version %d", ver)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
		if err != nil {
			return nil, fmt.Errorf("crypto.NewKeyRing: decode base64 for version %d: %w", ver, err)
		}
		if len(raw) != 32 {
			return nil, fmt.Errorf("crypto.NewKeyRing: key version %d must be 32 bytes, got %d", ver, len(raw))
		}
		if isAllZeroBytes(raw) {
			return nil, fmt.Errorf("%w (version %d)", ErrAllZeroKey, ver)
		}
		kr.keys[ver] = raw
		if kr.minVersion == 0 || ver < kr.minVersion {
			kr.minVersion = ver
		}
		if ver > kr.currentVersion {
			kr.currentVersion = ver
		}
	}
	if len(kr.keys) == 0 {
		return nil, fmt.Errorf("crypto.NewKeyRing: no valid keys parsed")
	}
	return kr, nil
}

func isAllZeroBytes(b []byte) bool {
	var acc byte
	for _, x := range b {
		acc |= x
	}
	return acc == 0
}

// DeriveSubKey 使用 HKDF-SHA256 从主密钥环中最早（最低版本号）的有效密钥确定性派生指定用途与长度的子密钥，
// 保证在追加新加密密钥版本执行平滑轮换期间派生子密钥保持稳定。
func (kr *KeyRing) DeriveSubKey(info string, length int) ([]byte, error) {
	if kr == nil || len(kr.keys) == 0 {
		return nil, fmt.Errorf("crypto.DeriveSubKey: nil or empty keyring")
	}
	if length <= 0 || length > 255*sha256.Size {
		return nil, fmt.Errorf("crypto.DeriveSubKey: invalid length %d", length)
	}
	ver := kr.minVersion
	if ver == 0 {
		ver = kr.currentVersion
	}
	ikm := kr.keys[ver]
	r := hkdf.New(sha256.New, ikm, []byte("bryfo-hkdf-v1"), []byte(info))
	out := make([]byte, length)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, fmt.Errorf("crypto.DeriveSubKey: %w", err)
	}
	return out, nil
}

func (kr *KeyRing) CurrentVersion() int {
	return kr.currentVersion
}

func (kr *KeyRing) Encrypt(plaintext []byte) (int, []byte, error) {
	key := kr.keys[kr.currentVersion]
	block, err := aes.NewCipher(key)
	if err != nil {
		return 0, nil, fmt.Errorf("crypto.Encrypt: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return 0, nil, fmt.Errorf("crypto.Encrypt: new gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return 0, nil, fmt.Errorf("crypto.Encrypt: generate nonce: %w", err)
	}
	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return kr.currentVersion, ciphertext, nil
}

func (kr *KeyRing) Decrypt(version int, ciphertext []byte) ([]byte, error) {
	key, ok := kr.keys[version]
	if !ok {
		return nil, fmt.Errorf("crypto.Decrypt: unknown key version %d", version)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto.Decrypt: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto.Decrypt: new gcm: %w", err)
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("crypto.Decrypt: ciphertext too short (%d bytes)", len(ciphertext))
	}
	nonce, body := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return nil, fmt.Errorf("crypto.Decrypt: gcm open (version %d): %w", version, err)
	}
	return plaintext, nil
}

const (
	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", fmt.Errorf("crypto.HashPassword: password must be at least 8 characters")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("crypto.HashPassword: generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, fmt.Errorf("crypto.VerifyPassword: invalid hash format")
	}
	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false, fmt.Errorf("crypto.VerifyPassword: parse params: %w", err)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("crypto.VerifyPassword: decode salt: %w", err)
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("crypto.VerifyPassword: decode hash: %w", err)
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

func RandomToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("crypto.RandomToken: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func SHA256Hex(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}
