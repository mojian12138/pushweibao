package httpapi

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestLoginLimiterIsBoundedAndExpiresKeys(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := newLoginLimiter()
	l.now = func() time.Time { return now }
	l.maxEntries = 4
	for i := 0; i < 20; i++ {
		l.fail("198.51.100."+string(rune('A'+i)), "user")
	}
	if len(l.entries) > l.maxEntries {
		t.Fatalf("entries grew past cap: %d", len(l.entries))
	}
	now = now.Add(16 * time.Minute)
	l.allow("198.51.100.1", "user")
	if len(l.entries) != 0 {
		t.Fatalf("expired entries were not pruned: %v", l.entries)
	}
}

func TestLoginLimiterLimitsPairAndUserAndKeepsIPAfterSuccess(t *testing.T) {
	l := newLoginLimiter()
	for i := 0; i < 10; i++ {
		if !l.allow("203.0.113.7", "admin") {
			t.Fatalf("blocked early at attempt %d", i)
		}
		l.fail("203.0.113.7", "admin")
	}
	if l.allow("203.0.113.7", "admin") {
		t.Fatal("expected the pair to be limited")
	}
	if l.allow("203.0.113.8", "ADMIN") {
		t.Fatal("expected the account to be limited from another IP")
	}
	l.succeed("203.0.113.7", "admin")
	if !l.allow("203.0.113.7", "admin") {
		t.Fatal("expected the user/pair counters to clear after success")
	}
	// The IP counter remains, so 10 more failures from another account hit the IP cap.
	for i := 0; i < 10; i++ {
		l.fail("203.0.113.7", "other")
	}
	if l.allow("203.0.113.7", "third") {
		t.Fatal("expected the IP counter to survive a successful login")
	}
}

func TestClientIPStripsPortAndTrustsForwardedHeadersOnlyFromProxies(t *testing.T) {
	server := New(nil, "", testConfigWithProxy())
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "203.0.113.9:54321"
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	if got := server.clientIP(req); got != "203.0.113.9" {
		t.Fatalf("untrusted peer IP = %q", got)
	}
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Forwarded-For", "198.51.100.4, 127.0.0.1")
	if got := server.clientIP(req); got != "198.51.100.4" {
		t.Fatalf("trusted proxy client IP = %q", got)
	}
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	if got := server.clientIP(req); got != "127.0.0.1" {
		t.Fatalf("all-trusted chain should fall back to the left edge, got %q", got)
	}
	req.Header.Del("X-Forwarded-For")
	req.Header.Set("X-Real-IP", "198.51.100.8")
	if got := server.clientIP(req); got != "198.51.100.8" {
		t.Fatalf("X-Real-IP from trusted proxy = %q", got)
	}
}
