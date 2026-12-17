package push

import (
	"path/filepath"
	"strings"
	"testing"

	"maintenance-reminder/internal/db"
	"maintenance-reminder/internal/secrets"
)

func TestStoreEncryptsTokensAtRestAndMigratesLegacyRows(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tokens.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 3)
	}
	if err = secrets.Configure(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Configure(nil) })

	store := NewStore(database)
	id, err := store.Create(Input{Name: "生产令牌", Kind: KindUser, Token: "very-secret-token", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = database.QueryRow(`SELECT token_value FROM push_tokens WHERE id=?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == "very-secret-token" || !secrets.IsEncrypted(raw) || strings.Contains(raw, "very-secret-token") {
		t.Fatalf("token was not encrypted at rest: %q", raw)
	}
	got, err := store.Get(id)
	if err != nil || got.Token != "very-secret-token" {
		t.Fatalf("Get token = %q, %v", got.Token, err)
	}
	if got.Masked == "very-secret-token" || !strings.Contains(got.Masked, "*") {
		t.Fatalf("masked token leaked: %q", got.Masked)
	}

	// Update with a blank value keeps the encrypted secret.
	if err = store.Update(id, Input{Name: "生产令牌", Kind: KindUser, Channel: "wechat", Template: "html", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	got, err = store.Get(id)
	if err != nil || got.Token != "very-secret-token" {
		t.Fatalf("token changed after blank update: %q, %v", got.Token, err)
	}

	// Simulate an old database with plaintext values, then migrate it.
	if _, err = database.Exec(`UPDATE push_tokens SET token_value='legacy-secret' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES('pushplus_token','legacy-secret')`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO users(username,password_hash,role,active,pushplus_token) VALUES('alice','x','admin',1,'legacy-secret')`); err != nil {
		t.Fatal(err)
	}
	if err = EncryptLegacyTokens(database); err != nil {
		t.Fatal(err)
	}
	if err = database.QueryRow(`SELECT token_value FROM push_tokens WHERE id=?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !secrets.IsEncrypted(raw) {
		t.Fatalf("legacy token was not encrypted: %q", raw)
	}
	var legacySettings, legacyUser string
	_ = database.QueryRow(`SELECT value FROM settings WHERE key='pushplus_token'`).Scan(&legacySettings)
	_ = database.QueryRow(`SELECT pushplus_token FROM users WHERE username='alice'`).Scan(&legacyUser)
	if legacySettings != "" || legacyUser != "" {
		t.Fatalf("legacy plaintext copies survived: %q %q", legacySettings, legacyUser)
	}
	got, err = store.Get(id)
	if err != nil || got.Token != "legacy-secret" {
		t.Fatalf("migrated token = %q, %v", got.Token, err)
	}
}
