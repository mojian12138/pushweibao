package config

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadResolvesSecurityAndSchedulingFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `http:
  listen: 127.0.0.1:2443
  session_hours: 8
  secure_cookie: true
  tls_cert: certs/server.crt
  tls_key: certs/server.key
  trusted_proxies: ["127.0.0.1/32", "10.0.0.0/8"]
database: data/app.db
timezone: UTC
secret_key_file: keys/master.key
reminder_scan_interval: 30s
reminder_catch_up_window: 45m
retention_days: 30
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Database != filepath.Join(dir, "data/app.db") {
		t.Errorf("database = %q", c.Database)
	}
	if c.HTTP.TLSCert != filepath.Join(dir, "certs/server.crt") || c.HTTP.TLSKey != filepath.Join(dir, "certs/server.key") {
		t.Errorf("tls paths = %q %q", c.HTTP.TLSCert, c.HTTP.TLSKey)
	}
	if c.SecretKeyFile != filepath.Join(dir, "keys/master.key") {
		t.Errorf("secret key file = %q", c.SecretKeyFile)
	}
	if time.Duration(c.ReminderCatchUpWindow) != 45*time.Minute || c.RetentionDays != 30 {
		t.Errorf("catch-up=%s retention=%d", time.Duration(c.ReminderCatchUpWindow), c.RetentionDays)
	}
	if !c.HTTP.SecureCookie || c.HTTP.SessionHours != 8 {
		t.Errorf("http settings not loaded: %+v", c.HTTP)
	}
	if !c.IsTrustedProxy(netIP("10.1.2.3")) || c.IsTrustedProxy(netIP("192.168.1.1")) {
		t.Errorf("trusted proxy ranges are wrong: %+v", c.TrustedProxyNets)
	}
}

func TestLoadRejectsUnsafeOrInconsistentSettings(t *testing.T) {
	cases := map[string]string{
		"negative catch-up":  "reminder_catch_up_window: -5m\n",
		"huge catch-up":      "reminder_catch_up_window: 48h\n",
		"negative retention": "retention_days: -1\n",
		"bad proxy":          "http:\n  trusted_proxies: [\"not-an-ip\"]\n",
		"tls cert only":      "http:\n  tls_cert: cert.pem\n",
		"tls key only":       "http:\n  tls_key: key.pem\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("Load accepted invalid configuration %q", body)
			}
		})
	}
}

func TestSavePreservesNewFieldsAndDoesNotWriteDerivedNets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	c := Defaults()
	c.HTTP.Listen = "127.0.0.1:23456"
	c.HTTP.SecureCookie = true
	c.HTTP.TLSCert = "/etc/app/cert.pem"
	c.HTTP.TLSKey = "/etc/app/key.pem"
	c.SecretKeyFile = "/etc/app/maintenance.key"
	c.ReminderCatchUpWindow = Duration(15 * time.Minute)
	c.RetentionDays = 0
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "TrustedProxyNets") || strings.Contains(string(raw), "trustedproxynets") {
		t.Errorf("derived field leaked into config file:\n%s", raw)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReminderCatchUpWindow != c.ReminderCatchUpWindow || got.RetentionDays != 0 || got.SecretKeyFile != c.SecretKeyFile || got.HTTP.TLSCert != c.HTTP.TLSCert {
		t.Errorf("round-trip lost settings: %+v", got)
	}
	if len(got.TrustedProxyNets) == 0 {
		t.Error("default trusted proxy ranges were lost on save/load")
	}
}

func netIP(text string) net.IP { return net.ParseIP(text) }
