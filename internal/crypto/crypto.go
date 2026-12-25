// Package crypto provides authenticated symmetric encryption for secrets that
// must be stored at rest, including site credentials and plugin secrets.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// encPrefix marks a value as ciphertext produced by this package. Values without
// it are read as plaintext.
const encPrefix = "enc::"

var key []byte

var ErrNotInitialized = errors.New("crypto: encryption key not initialized")

// Init derives the encryption key from the application secret. It must be called
// once during startup before any encrypted field is read or written.
func Init(secret string) {
	hash := sha256.Sum256([]byte(secret))
	key = hash[:]
}

func Initialized() bool {
	return len(key) > 0
}

func IsEncrypted(value string) bool {
	return strings.HasPrefix(value, encPrefix)
}

// EncryptString encrypts plaintext and returns a prefixed, base64-encoded blob.
// Empty input returns empty output, and already-encrypted input is returned
// unchanged so the operation is idempotent.
func EncryptString(plaintext string) (string, error) {
	if plaintext == "" || IsEncrypted(plaintext) {
		return plaintext, nil
	}
	if len(key) == 0 {
		return "", ErrNotInitialized
	}

	encrypted, err := encrypt(key, []byte(plaintext))
	if err != nil {
		return "", err
	}
	return encPrefix + encrypted, nil
}

// DecryptString reverses EncryptString. Values without the encryption prefix are
// plaintext and returned unchanged.
func DecryptString(value string) (string, error) {
	if value == "" || !IsEncrypted(value) {
		return value, nil
	}
	if len(key) == 0 {
		return "", ErrNotInitialized
	}

	plain, err := decrypt(key, strings.TrimPrefix(value, encPrefix))
	return string(plain), err
}

func encrypt(key, plaintext []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func decrypt(key []byte, value string) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	if len(decoded) < gcm.NonceSize() {
		return nil, errors.New("crypto: ciphertext too short")
	}

	nonce, payload := decoded[:gcm.NonceSize()], decoded[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, payload, nil)
	if err != nil {
		return nil, err
	}
	return plain, nil
}

// EncryptMap encrypts plugin secrets with an explicit application secret.
// The unprefixed base64 representation matches the plugin storage format.
func EncryptMap(secret string, values map[string]string) (string, error) {
	if len(values) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(secret))
	return encrypt(hash[:], encoded)
}

func DecryptMap(secret, ciphertext string) (map[string]string, error) {
	if ciphertext == "" {
		return map[string]string{}, nil
	}
	hash := sha256.Sum256([]byte(secret))
	plain, err := decrypt(hash[:], ciphertext)
	if err != nil {
		return nil, err
	}
	var values map[string]string
	if err := json.Unmarshal(plain, &values); err != nil {
		return nil, err
	}
	if values == nil {
		values = map[string]string{}
	}
	return values, nil
}

func HashSHA256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func RandomToken(size int) (string, error) {
	if size <= 0 {
		return "", errors.New("crypto: token size must be positive")
	}
	value := make([]byte, size)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}
