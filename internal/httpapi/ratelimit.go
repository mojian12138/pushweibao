package httpapi

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// loginLimiter keeps a bounded sliding window of failed login attempts. It
// tracks the client IP, the account name and the pair, so password spraying
// across accounts and guessing one account from many IPs are both slowed down
// without letting an attacker lock a known account forever.
type loginLimiter struct {
	mu         sync.Mutex
	entries    map[string][]time.Time
	window     time.Duration
	maxPerKey  int
	maxEntries int
	now        func() time.Time
	ops        int
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		entries:    make(map[string][]time.Time),
		window:     15 * time.Minute,
		maxPerKey:  10,
		maxEntries: 4096,
		now:        time.Now,
	}
}

func (l *loginLimiter) allow(ip, username string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	for _, key := range limiterKeys(ip, username) {
		if len(l.entries[key]) >= limiterLimit(key, l.maxPerKey) {
			return false
		}
	}
	return true
}

func (l *loginLimiter) fail(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	now := l.now()
	for _, key := range limiterKeys(ip, username) {
		l.entries[key] = append(l.entries[key], now)
	}
	for len(l.entries) > l.maxEntries {
		l.evictOldestLocked()
	}
}

// succeed clears the account and pair counters. The IP counter stays, so a
// successful login to an attacker-controlled account cannot reset a password
// spray against other accounts.
func (l *loginLimiter) succeed(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, key := range limiterUserKeys(ip, username) {
		delete(l.entries, key)
	}
}

// limiterLimit lets an office NAT share one public IP while each account and
// each IP/account pair still gets the tight per-account budget.
func limiterLimit(key string, base int) int {
	if strings.HasPrefix(key, "ip:") {
		return base * 2
	}
	return base
}

func limiterKeys(ip, username string) []string {
	keys := make([]string, 0, 3)
	if ip != "" {
		keys = append(keys, "ip:"+ip)
	}
	user := strings.ToLower(strings.TrimSpace(username))
	if user != "" {
		keys = append(keys, "user:"+user)
		if ip != "" {
			keys = append(keys, "pair:"+ip+"|"+user)
		}
	}
	return keys
}

func limiterUserKeys(ip, username string) []string {
	user := strings.ToLower(strings.TrimSpace(username))
	if user == "" {
		return nil
	}
	keys := []string{"user:" + user}
	if ip != "" {
		keys = append(keys, "pair:"+ip+"|"+user)
	}
	return keys
}

func (l *loginLimiter) pruneLocked() {
	cut := l.now().Add(-l.window)
	for key, times := range l.entries {
		kept := times[:0]
		for _, at := range times {
			if at.After(cut) {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(l.entries, key)
		} else {
			l.entries[key] = kept
		}
	}
	l.ops++
}

func (l *loginLimiter) evictOldestLocked() {
	oldestKey, oldest := "", time.Time{}
	for key, times := range l.entries {
		if len(times) == 0 {
			delete(l.entries, key)
			continue
		}
		last := times[len(times)-1]
		if oldestKey == "" || last.Before(oldest) {
			oldestKey, oldest = key, last
		}
	}
	if oldestKey != "" {
		delete(l.entries, oldestKey)
	}
}

// clientIP returns the caller's IP without the ephemeral port. Forwarded
// headers are honoured only when the direct peer is in the configured trusted
// proxy ranges; the chain is walked from the right so a client cannot spoof
// its way through by prepending addresses.
func (s *Server) clientIP(r *http.Request) string {
	peer := parseIPHost(r.RemoteAddr)
	if peer == nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	if !s.cfg.IsTrustedProxy(peer) {
		return peer.String()
	}
	chain := []net.IP{}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			if ip := net.ParseIP(strings.TrimSpace(part)); ip != nil {
				chain = append(chain, ip)
			}
		}
	}
	if len(chain) == 0 {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
			chain = append(chain, ip)
		}
	}
	chain = append(chain, peer)
	for i := len(chain) - 1; i >= 0; i-- {
		if !s.cfg.IsTrustedProxy(chain[i]) {
			return chain[i].String()
		}
	}
	return chain[0].String()
}

func parseIPHost(addr string) net.IP {
	addr = strings.TrimSpace(addr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		addr = host
	}
	addr = strings.Trim(addr, "[]")
	return net.ParseIP(addr)
}
