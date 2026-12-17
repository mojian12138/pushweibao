package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptDecryptRoundTripAndPlainCompatibility(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	if err := Configure(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Configure(nil) })
	if !Enabled() {
		t.Fatal("expected encryption to be enabled")
	}
	encrypted, err := Encrypt("my-pushplus-token")
	if err != nil {
		t.Fatal(err)
	}
	if !IsEncrypted(encrypted) || strings.Contains(encrypted, "my-pushplus-token") {
		t.Fatalf("unexpected envelope: %q", encrypted)
	}
	if again, err := Encrypt(encrypted); err != nil || again != encrypted {
		t.Fatalf("encrypting an envelope must be a no-op: %q %v", again, err)
	}
	plain, err := Decrypt(encrypted)
	if err != nil || plain != "my-pushplus-token" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	if plain, err := Decrypt("legacy-plain-token"); err != nil || plain != "legacy-plain-token" {
		t.Fatalf("legacy plain value = %q, %v", plain, err)
	}
}

func TestDecryptFailsWithWrongOrMissingKey(t *testing.T) {
	key := make([]byte, 32)
	if err := Configure(key); err != nil {
		t.Fatal(err)
	}
	encrypted, err := Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}
	_ = Configure(nil)
	if _, err := Decrypt(encrypted); err == nil {
		t.Fatal("expected decrypt without key to fail")
	}
	key[0] = 9
	if err := Configure(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Configure(nil) })
	if _, err := Decrypt(encrypted); err == nil {
		t.Fatal("expected decrypt with wrong key to fail")
	}
}

func TestLoadKeyCreatesAndReusesFileWithTightPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "maintenance.key")
	first, err := LoadKey(path, "")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("key file mode = %o, want 0600", info.Mode().Perm())
	}
	second, err := LoadKey(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("reload returned a different key")
	}
}

func TestLoadKeyPrefersEnvironment(t *testing.T) {
	env, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := LoadKey(filepath.Join(t.TempDir(), "unused.key"), env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(t.TempDir(), "unused.key")); !os.IsNotExist(err) {
		t.Fatal("unexpected key file")
	}
	if len(key) != 32 {
		t.Fatalf("key length = %d", len(key))
	}
	if _, err := LoadKey("", "not-a-key"); err == nil {
		t.Fatal("expected invalid env key to fail")
	}
}
