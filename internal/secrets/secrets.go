// Package secrets encrypts small credentials before they are written to the
// database. It uses AES-256-GCM with a key loaded from the environment or a
// 0600 key file. Values written before encryption was configured stay
// readable; callers migrate them explicitly.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const prefix = "enc:v1:"

var (
	mu  sync.RWMutex
	key []byte
)

// Configure installs the process-wide 32-byte key. A nil or empty key
// disables encryption, which is useful for tests and local tooling.
func Configure(k []byte) error {
	mu.Lock()
	defer mu.Unlock()
	if len(k) == 0 {
		key = nil
		return nil
	}
	if len(k) != 32 {
		return fmt.Errorf("secret key must be 32 bytes, got %d", len(k))
	}
	key = append([]byte(nil), k...)
	return nil
}

// Enabled reports whether a key is configured.
func Enabled() bool {
	mu.RLock()
	defer mu.RUnlock()
	return len(key) == 32
}

// IsEncrypted reports whether a stored value already uses the encrypted
// envelope.
func IsEncrypted(stored string) bool { return strings.HasPrefix(stored, prefix) }

// Encrypt returns the encrypted envelope for plain. With no key configured
// the value is returned unchanged.
func Encrypt(plain string) (string, error) {
	if plain == "" || IsEncrypted(plain) {
		return plain, nil
	}
	mu.RLock()
	k := key
	mu.RUnlock()
	if len(k) != 32 {
		return plain, nil
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, []byte(plain), []byte(prefix))
	payload := append(nonce, sealed...)
	return prefix + base64.RawStdEncoding.EncodeToString(payload), nil
}

// Decrypt opens an encrypted envelope. Plain values are returned unchanged,
// so old databases keep working while they are being migrated.
func Decrypt(stored string) (string, error) {
	if !IsEncrypted(stored) {
		return stored, nil
	}
	mu.RLock()
	k := key
	mu.RUnlock()
	if len(k) != 32 {
		return "", errors.New("stored credential is encrypted but no secret key is configured")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, prefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted credential: %w", err)
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return "", errors.New("encrypted credential is truncated")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte(prefix))
	if err != nil {
		return "", errors.New("无法解密凭据：密钥不匹配或数据已损坏")
	}
	return string(plain), nil
}

// LoadKey resolves the master key in this order:
//  1. MAINTENANCE_SECRET_KEY (base64, 32 bytes after decoding)
//  2. an existing key file (base64 text or 32 raw bytes)
//  3. a newly generated random key written to keyFile with mode 0600
//
// The environment variable form is preferred for production because it can
// be kept out of the database and backup directories.
func LoadKey(keyFile, envValue string) ([]byte, error) {
	if raw := strings.TrimSpace(envValue); raw != "" {
		decoded, err := decodeKey(raw)
		if err != nil {
			return nil, fmt.Errorf("MAINTENANCE_SECRET_KEY: %w", err)
		}
		return decoded, nil
	}
	if strings.TrimSpace(keyFile) == "" {
		return nil, errors.New("secret key file path is empty")
	}
	if b, err := os.ReadFile(keyFile); err == nil {
		decoded, decodeErr := decodeKey(strings.TrimSpace(string(b)))
		if decodeErr != nil {
			return nil, fmt.Errorf("read secret key %s: %w", keyFile, decodeErr)
		}
		_ = os.Chmod(keyFile, 0600)
		return decoded, nil
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read secret key %s: %w", keyFile, err)
	}
	if err := os.MkdirAll(filepath.Dir(keyFile), 0700); err != nil {
		return nil, err
	}
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(keyFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if os.IsExist(err) {
			return LoadKey(keyFile, envValue)
		}
		return nil, fmt.Errorf("create secret key %s: %w", keyFile, err)
	}
	_, writeErr := f.WriteString(base64.StdEncoding.EncodeToString(fresh) + "\n")
	if syncErr := f.Sync(); writeErr == nil {
		writeErr = syncErr
	}
	if closeErr := f.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(keyFile)
		return nil, fmt.Errorf("write secret key %s: %w", keyFile, writeErr)
	}
	return fresh, nil
}

func decodeKey(raw string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if len(raw) == 32 {
		return []byte(raw), nil
	}
	return nil, errors.New("key must be base64-encoded 32 bytes")
}

// GenerateKey returns a new random base64 key, for operators provisioning
// MAINTENANCE_SECRET_KEY.
func GenerateKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}
