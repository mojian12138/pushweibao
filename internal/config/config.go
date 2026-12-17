package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Duration time.Duration

func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	parsed, err := time.ParseDuration(node.Value)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

type Config struct {
	HTTP struct {
		Listen         string   `yaml:"listen"`
		SessionHours   int      `yaml:"session_hours"`
		SecureCookie   bool     `yaml:"secure_cookie"`
		TrustedProxies []string `yaml:"trusted_proxies,omitempty"`
		TLSCert        string   `yaml:"tls_cert,omitempty"`
		TLSKey         string   `yaml:"tls_key,omitempty"`
	} `yaml:"http"`
	Database             string   `yaml:"database"`
	Timezone             string   `yaml:"timezone"`
	PushPlusToken        string   `yaml:"pushplus_token"`
	ReminderScanInterval Duration `yaml:"reminder_scan_interval"`
	// ReminderCatchUpWindow is how far back a missed cron minute may be
	// caught up after downtime. Zero disables catch-up and only fires the
	// exact current minute.
	ReminderCatchUpWindow Duration `yaml:"reminder_catch_up_window"`
	// RetentionDays prunes old log rows, delivery attempts and sent outbox
	// rows. Zero disables pruning.
	RetentionDays int `yaml:"retention_days"`
	// SecretKeyFile points at the 32-byte master key used to encrypt stored
	// PushPlus tokens. An empty value uses <config dir>/maintenance.key; the
	// MAINTENANCE_SECRET_KEY environment variable (base64) wins over both.
	SecretKeyFile string `yaml:"secret_key_file,omitempty"`
	// TrustedProxyNets is derived from HTTP.TrustedProxies for request IP
	// resolution. It is never written to YAML.
	TrustedProxyNets []*net.IPNet `yaml:"-"`
}

func Defaults() Config {
	var c Config
	c.HTTP.SessionHours = 12
	c.Database = "maintenance.db"
	c.Timezone = "Asia/Shanghai"
	c.ReminderScanInterval = Duration(time.Hour)
	c.HTTP.TrustedProxies = []string{"127.0.0.1/8", "::1/128"}
	c.ReminderCatchUpWindow = Duration(time.Hour)
	c.RetentionDays = 180
	for _, raw := range c.HTTP.TrustedProxies {
		if network, err := parseProxyNet(raw); err == nil {
			c.TrustedProxyNets = append(c.TrustedProxyNets, network)
		}
	}
	return c
}

// Load reads an existing YAML file or returns defaults without writing it.
func Load(path string) (Config, error) {
	c := Defaults()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return resolve(c, path)
	}
	if err != nil {
		return c, err
	}
	if err = yaml.Unmarshal(b, &c); err != nil {
		return c, err
	}
	return resolve(c, path)
}

func resolve(c Config, path string) (Config, error) {
	if (strings.TrimSpace(c.HTTP.TLSCert) == "") != (strings.TrimSpace(c.HTTP.TLSKey) == "") {
		return c, fmt.Errorf("http.tls_cert and http.tls_key must be set together")
	}
	if c.HTTP.SessionHours <= 0 {
		c.HTTP.SessionHours = 12
	}
	if c.Database == "" {
		c.Database = "maintenance.db"
	}
	if c.Timezone == "" {
		c.Timezone = "Asia/Shanghai"
	}
	if c.ReminderScanInterval <= 0 {
		c.ReminderScanInterval = Duration(time.Hour)
	}
	if c.ReminderCatchUpWindow < 0 {
		return c, fmt.Errorf("reminder_catch_up_window must not be negative")
	}
	if time.Duration(c.ReminderCatchUpWindow) > 24*time.Hour {
		return c, fmt.Errorf("reminder_catch_up_window must not exceed 24h")
	}
	if c.RetentionDays < 0 {
		return c, fmt.Errorf("retention_days must not be negative")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return c, fmt.Errorf("invalid timezone %q: %w", c.Timezone, err)
	}
	if len(c.HTTP.TrustedProxies) == 0 {
		c.HTTP.TrustedProxies = []string{"127.0.0.1/8", "::1/128"}
	}
	c.TrustedProxyNets = nil
	for _, raw := range c.HTTP.TrustedProxies {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		n, err := parseProxyNet(raw)
		if err != nil {
			return c, fmt.Errorf("invalid trusted proxy %q: %w", raw, err)
		}
		c.TrustedProxyNets = append(c.TrustedProxyNets, n)
	}
	dir := filepath.Dir(path)
	if !filepath.IsAbs(c.Database) {
		c.Database = filepath.Join(dir, c.Database)
	}
	if raw := strings.TrimSpace(c.SecretKeyFile); raw != "" && !filepath.IsAbs(raw) {
		c.SecretKeyFile = filepath.Join(dir, raw)
	}
	if raw := strings.TrimSpace(c.HTTP.TLSCert); raw != "" && !filepath.IsAbs(raw) {
		c.HTTP.TLSCert = filepath.Join(dir, raw)
	}
	if raw := strings.TrimSpace(c.HTTP.TLSKey); raw != "" && !filepath.IsAbs(raw) {
		c.HTTP.TLSKey = filepath.Join(dir, raw)
	}
	return c, nil
}

// parseProxyNet accepts both CIDR ranges and single IP addresses so a small
// deployment can list the reverse proxy by its exact address.
func parseProxyNet(raw string) (*net.IPNet, error) {
	if _, network, err := net.ParseCIDR(raw); err == nil {
		return network, nil
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return nil, fmt.Errorf("not an IP or CIDR")
	}
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)}, nil
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}, nil
}

// IsTrustedProxy reports whether the address is one of the configured
// reverse proxies whose forwarded client IP headers may be trusted.
func (c Config) IsTrustedProxy(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, n := range c.TrustedProxyNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func Save(path string, c Config) error {
	persisted := c
	if filepath.IsAbs(persisted.Database) {
		relative, err := filepath.Rel(filepath.Dir(path), persisted.Database)
		if err != nil {
			return err
		}
		persisted.Database = relative
	}
	b, err := yaml.Marshal(persisted)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.yaml")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(b)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
