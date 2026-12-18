package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/config"
)

func getMeStatus(t *testing.T, server *httptest.Server, cookie *http.Cookie) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestPasswordChangeRevokesAllSessionsAndRotatesCookie(t *testing.T) {
	server, database, _, _ := newPrivateTestServer(t)
	first, csrf1 := login(t, server, "admin", "SuperSecret12345")
	second, _ := login(t, server, "admin", "SuperSecret12345")

	body := strings.NewReader(`{"current_password":"SuperSecret12345","new_password":"AnotherStrongPass12345"}`)
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/password", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf1)
	req.AddCookie(first)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change password status %d: %s", res.StatusCode, raw)
	}
	var out struct {
		Data struct {
			CSRFToken string `json:"csrf_token"`
		} `json:"data"`
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Data.CSRFToken == "" || out.Data.CSRFToken == csrf1 {
		t.Errorf("password change did not rotate the CSRF token: %q", out.Data.CSRFToken)
	}
	var fresh *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "maintenance_session" {
			fresh = c
		}
	}
	if fresh == nil || fresh.Value == "" || fresh.Value == first.Value {
		t.Fatalf("password change did not issue a fresh session cookie: %+v", fresh)
	}
	setCookie := res.Header.Get("Set-Cookie")
	if !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Strict") {
		t.Errorf("fresh session cookie is missing security flags: %q", setCookie)
	}
	// Both old cookies are invalid now.
	if status := getMeStatus(t, server, first); status != http.StatusUnauthorized {
		t.Errorf("old current session status = %d, want 401", status)
	}
	if status := getMeStatus(t, server, second); status != http.StatusUnauthorized {
		t.Errorf("other device session status = %d, want 401", status)
	}
	// The fresh cookie still works and only one session remains.
	if status := getMeStatus(t, server, fresh); status != http.StatusOK {
		t.Errorf("fresh session status = %d, want 200", status)
	}
	var sessions int
	if err = database.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 1 {
		t.Errorf("sessions = %d, want 1", sessions)
	}
}

func TestAdminPasswordResetAndDisableRevokeUserSessions(t *testing.T) {
	server, database, _, _ := newPrivateTestServer(t)
	adminCookie, adminCSRF := login(t, server, "admin", "SuperSecret12345")
	hash, err := auth.HashPassword("ViewerPassword12345")
	if err != nil {
		t.Fatal(err)
	}
	res, err := database.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,active) VALUES('viewer',?,'viewer',0,1)`, hash)
	if err != nil {
		t.Fatal(err)
	}
	viewerID, _ := res.LastInsertId()
	viewerCookie, _ := login(t, server, "viewer", "ViewerPassword12345")

	status, out := do(t, server, adminCookie, adminCSRF, http.MethodPut, "/api/users/"+itoa64(viewerID), map[string]any{"password": "NewViewerPass12345"})
	if status != http.StatusOK {
		t.Fatalf("reset viewer password: status=%d out=%v", status, out)
	}
	if got := getMeStatus(t, server, viewerCookie); got != http.StatusUnauthorized {
		t.Errorf("viewer session survived password reset: status %d", got)
	}
	// Old password no longer works, new one does and requires a change.
	rawLogin := func(password string) int {
		body, _ := json.Marshal(map[string]string{"username": "viewer", "password": password})
		r, e := http.Post(server.URL+"/api/login", "application/json", bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if code := rawLogin("ViewerPassword12345"); code != http.StatusUnauthorized {
		t.Errorf("old viewer password login status = %d, want 401", code)
	}
	if code := rawLogin("NewViewerPass12345"); code != http.StatusOK {
		t.Errorf("new viewer password login status = %d, want 200", code)
	}
	viewerCookie2, _ := login(t, server, "viewer", "NewViewerPass12345")
	if got := getMeStatus(t, server, viewerCookie2); got != http.StatusOK {
		t.Errorf("new viewer session status = %d, want 200", got)
	}
	// Disabling the account revokes its live session too.
	status, out = do(t, server, adminCookie, adminCSRF, http.MethodPut, "/api/users/"+itoa64(viewerID), map[string]any{"active": false})
	if status != http.StatusOK {
		t.Fatalf("disable viewer: status=%d out=%v", status, out)
	}
	if got := getMeStatus(t, server, viewerCookie2); got != http.StatusUnauthorized {
		t.Errorf("disabled viewer session status = %d, want 401", got)
	}
	if code := rawLogin("NewViewerPass12345"); code != http.StatusUnauthorized {
		t.Errorf("disabled viewer login status = %d, want 401", code)
	}
	var sessions int
	if err = database.QueryRow(`SELECT COUNT(*) FROM sessions WHERE user_id=?`, viewerID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Errorf("viewer sessions = %d, want 0", sessions)
	}
}

func itoa64(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func TestSecurityHeadersCSPHSTSAndJSONBodyLimit(t *testing.T) {
	cfg := config.Defaults()
	cfg.Timezone = "Asia/Shanghai"
	cfg.HTTP.SessionHours = 24
	server := httptest.NewServer(New(nil, "", cfg).Handler())
	defer server.Close()

	req, _ := http.NewRequest(http.MethodGet, server.URL+"/", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP = %q", csp)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("missing security headers: %v", res.Header)
	}
	if res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("Referrer-Policy = %q", res.Header.Get("Referrer-Policy"))
	}
	if !strings.Contains(res.Header.Get("Strict-Transport-Security"), "max-age=") {
		t.Errorf("trusted proxy HTTPS request has no HSTS: %v", res.Header)
	}
	if res.Header.Get("X-Request-ID") == "" {
		t.Error("response has no X-Request-ID")
	}

	// A plain HTTP request without the forwarded header gets no HSTS.
	plain, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	plain.Body.Close()
	if hsts := plain.Header.Get("Strict-Transport-Security"); hsts != "" {
		t.Errorf("plain HTTP response sent HSTS: %q", hsts)
	}

	// Oversized JSON bodies are rejected before reaching the handler.
	big := bytes.Repeat([]byte("a"), 2<<20+1)
	up, err := http.Post(server.URL+"/api/login", "application/json", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	defer up.Body.Close()
	body, _ := io.ReadAll(up.Body)
	if up.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(body), "PAYLOAD_TOO_LARGE") {
		t.Errorf("oversized JSON status=%d body=%s", up.StatusCode, body)
	}
}

func TestStaticAssetsAvoidInlineHandlersAndCarryNewPanels(t *testing.T) {
	server, _ := newTestServer(t)
	fetch := func(name string) string {
		t.Helper()
		res, err := http.Get(server.URL + "/static/" + name)
		if err != nil {
			t.Fatalf("fetch %s: %v", name, err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	inlineHandler := regexp.MustCompile(`(?i)<[a-z][^>]*\son[a-z]+\s*=`)
	for _, name := range []string{"core.js", "app.js", "dashboard.js", "devices.js", "settings.js", "notifications.js", "editor.js", "strategy-editor.js", "data.js", "logs.js", "device-test.js", "token-test.js", "index.html"} {
		body := fetch(name)
		if match := inlineHandler.FindString(body); match != "" {
			t.Errorf("%s contains an inline event handler forbidden by CSP: %q", name, match)
		}
		if strings.Contains(strings.ToLower(body), "javascript:") {
			t.Errorf("%s contains a javascript: URL forbidden by CSP", name)
		}
	}
	app := ""
	for _, name := range []string{"core.js", "app.js", "dashboard.js", "devices.js", "settings.js"} {
		app += fetch(name)
	}
	for _, marker := range []string{"runtimePanel", "运行状态", "/system/status", "retry-render"} {
		if !strings.Contains(app, marker) {
			t.Errorf("page scripts are missing %q", marker)
		}
	}
	data := fetch("data.js")
	for _, marker := range []string{"dataExportEncrypted", "MRBAK1", "isEncryptedBackup", "askBackupPassword", "inspectBackupFile", "handleBackupFile", "dataDrop", "/backup/export", "/backup/inspect", "askRestorePhrase", "confirm_phrase", "renewal_followups", "key_separation"} {
		if !strings.Contains(data, marker) {
			t.Errorf("data.js is missing %q", marker)
		}
	}
}
