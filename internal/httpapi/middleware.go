package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

const requestIDKey contextKey = "request_id"

// slowRequestThreshold is the default limit above which a request is logged
// as a warning so slow endpoints can be spotted before users complain.
var slowRequestThreshold = 800 * time.Millisecond

func init() {
	if raw := strings.TrimSpace(os.Getenv("MAINTENANCE_SLOW_REQUEST_MS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			slowRequestThreshold = time.Duration(n) * time.Millisecond
		}
	}
}

var sensitiveLogPattern = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|authorization|cookie|api[_-]?key|confirm)=([^&\s"']+)`)

// redactLogText masks credential-looking key/value pairs before a string
// reaches the process log. Query strings and bodies are never logged, but a
// panic message or an error might embed one.
func redactLogText(text string) string {
	return sensitiveLogPattern.ReplaceAllString(text, "$1=***")
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach optional interfaces of the
// original writer, such as Flusher.
func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// requestContext resolves the client IP once, applies the JSON body limit
// and logs one structured line per request. The log line intentionally
// omits query strings, bodies and cookies so credentials never reach logs.
func (s *Server) requestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ip := s.clientIP(r)
		reqID := requestID()
		ctx := context.WithValue(r.Context(), remoteAddrKey, ip)
		ctx = context.WithValue(ctx, requestIDKey, reqID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", reqID)

		if isJSONBodyPath(r) {
			const maxJSONBytes = 2 << 20
			if r.ContentLength > maxJSONBytes {
				fail(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "请求体超过 2 MB 限制")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxJSONBytes)
		}
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		elapsed := time.Since(start)
		slow := elapsed >= slowRequestThreshold
		attrs := []any{
			"request_id", reqID,
			"method", r.Method,
			"path", redactLogText(r.URL.Path),
			"status", rec.status,
			"bytes", rec.bytes,
			"duration_ms", float64(elapsed.Microseconds()) / 1000,
			"client_ip", ip,
			"slow", slow,
		}
		switch {
		case slow:
			slog.Default().WarnContext(ctx, "slow_request", attrs...)
		case strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/health" && r.URL.Path != "/api/health/live":
			slog.Default().InfoContext(ctx, "http_request", attrs...)
		default:
			slog.Default().DebugContext(ctx, "http_request", attrs...)
		}
	})
}

// recoverPanics converts a handler panic into a generic 500 response and logs
// the stack, so one malformed request cannot take the server down.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.ErrorContext(r.Context(), "http_panic", "panic", redactLogText(fmt.Sprint(rec)), "path", redactLogText(r.URL.Path), "request_id", requestIDOf(r.Context()), "stack", redactLogText(string(debug.Stack())))
				fail(w, http.StatusInternalServerError, "INTERNAL", "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requestID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "req-fallback"
	}
	return hex.EncodeToString(b)
}

func requestIDOf(ctx context.Context) string {
	v, _ := ctx.Value(requestIDKey).(string)
	return v
}

// isJSONBodyPath reports whether the request body is a small JSON document.
// Upload endpoints (Excel imports and backups) enforce their own larger
// limits, so they must not be wrapped in the 2 MB JSON cap.
func isJSONBodyPath(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/") || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	if strings.HasSuffix(r.URL.Path, "/import") {
		return false
	}
	switch r.URL.Path {
	case "/api/backup/restore", "/api/backup/inspect":
		return false
	}
	return true
}

// isHTTPS reports whether the browser reached us over TLS, either directly
// or through a trusted reverse proxy that terminates TLS.
func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if peer := parseIPHost(r.RemoteAddr); peer == nil || !s.cfg.IsTrustedProxy(peer) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}
