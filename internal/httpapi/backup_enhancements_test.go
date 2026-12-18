package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/config"
	"maintenance-reminder/internal/db"
)

// newPrivateTestServer creates a server whose database lives in its own
// directory, so the safety-backup folder can be inspected without touching
// the shared temp directory.
func newPrivateTestServer(t *testing.T) (*httptest.Server, *sql.DB, *Server, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "api.db")
	database, err := db.Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	hash, err := auth.HashPassword("SuperSecret12345")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,active) VALUES('admin',?,'admin',0,1)`, hash); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Timezone = "Asia/Shanghai"
	cfg.HTTP.SessionHours = 24
	core := New(database, path, cfg)
	server := httptest.NewServer(core.Handler())
	t.Cleanup(server.Close)
	return server, database, core, dir
}

func uploadBackup(t *testing.T, server *httptest.Server, cookie *http.Cookie, csrf, path, filename string, content []byte, fields map[string]string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(content); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err = writer.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+path, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, raw
}

func TestBackupChecksumRoundTripTamperAndLegacy(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	if _, err := database.Exec(`INSERT INTO projects(name,customer) VALUES('校验项目','客户甲')`); err != nil {
		t.Fatal(err)
	}
	_, raw := fetchBackup(t, server, cookie, csrf)
	if !bytes.Contains(raw, []byte(`"checksum":"sha256:`)) {
		t.Fatalf("backup has no sha256 checksum: %s", raw[:min(len(raw), 200)])
	}
	if _, err := parseBackup(bytes.NewReader(raw)); err != nil {
		t.Fatalf("parse freshly exported backup: %v", err)
	}
	tampered := bytes.Replace(raw, []byte("客户甲"), []byte("客户乙"), 1)
	if _, err := parseBackup(bytes.NewReader(tampered)); err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("tampered backup was accepted or wrong error: %v", err)
	}

	// Older backups have no checksum field and must stay restorable.
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "checksum")
	legacy, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parseBackup(bytes.NewReader(legacy)); err != nil {
		t.Fatalf("legacy backup without checksum rejected: %v", err)
	}
}

func TestEncryptedBackupExportInspectAndRestore(t *testing.T) {
	server, database, _, _ := newPrivateTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	if _, err := database.Exec(`INSERT INTO projects(name,customer) VALUES('加密项目','客户甲')`); err != nil {
		t.Fatal(err)
	}

	// Short passwords are rejected before any expensive work.
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/backup/export", map[string]any{"password": "short"})
	if status != http.StatusBadRequest || out["ok"] != false {
		t.Fatalf("short export password: status=%d out=%v", status, out)
	}

	const password = "VeryStrongBackupPassword1"
	body, _ := json.Marshal(map[string]string{"password": password})
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/backup/export", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("encrypted export status %d: %s", res.StatusCode, sealed)
	}
	if got := res.Header.Get("Content-Type"); got != "application/octet-stream" {
		t.Errorf("Content-Type = %q", got)
	}
	if res.Header.Get("X-Backup-Encrypted") != "1" {
		t.Errorf("X-Backup-Encrypted = %q", res.Header.Get("X-Backup-Encrypted"))
	}
	if !strings.Contains(res.Header.Get("Content-Disposition"), ".mrbak") {
		t.Errorf("Content-Disposition = %q", res.Header.Get("Content-Disposition"))
	}
	if !bytes.HasPrefix(sealed, []byte(encryptedBackupMagic)) {
		t.Fatalf("encrypted backup does not start with the magic header")
	}
	if bytes.Contains(sealed, []byte("加密项目")) {
		t.Fatalf("plaintext data leaked into the encrypted backup")
	}

	// Inspection requires the password and reports the header on success.
	status, raw := uploadBackup(t, server, cookie, csrf, "/api/backup/inspect", "backup.mrbak", sealed, nil)
	if status != http.StatusBadRequest || !strings.Contains(string(raw), "BACKUP_PASSWORD") || !strings.Contains(string(raw), "需要输入密码") {
		t.Fatalf("inspect without password: status=%d body=%s", status, raw)
	}
	status, raw = uploadBackup(t, server, cookie, csrf, "/api/backup/inspect", "backup.mrbak", sealed, map[string]string{"password": "WrongPassword123"})
	if status != http.StatusBadRequest || !strings.Contains(string(raw), "密码错误") {
		t.Fatalf("inspect with wrong password: status=%d body=%s", status, raw)
	}
	status, raw = uploadBackup(t, server, cookie, csrf, "/api/backup/inspect", "backup.mrbak", sealed, map[string]string{"password": password})
	if status != http.StatusOK {
		t.Fatalf("inspect with password: status=%d body=%s", status, raw)
	}
	var inspected map[string]any
	if err = json.Unmarshal(raw, &inspected); err != nil {
		t.Fatal(err)
	}
	data := inspected["data"].(map[string]any)
	if data["encrypted"] != true {
		t.Errorf("inspect encrypted = %v", data["encrypted"])
	}
	source := data["source"].(map[string]any)
	if source["format"] != backupFormat {
		t.Errorf("source format = %v", source["format"])
	}

	// A modified ciphertext is rejected before any restore is attempted.
	broken := append([]byte(nil), sealed...)
	broken[len(broken)-1] ^= 0xff
	status, raw = uploadBackup(t, server, cookie, csrf, "/api/backup/inspect", "broken.mrbak", broken, map[string]string{"password": password})
	if status != http.StatusBadRequest || !strings.Contains(string(raw), "密码错误") {
		t.Fatalf("tampered ciphertext inspection: status=%d body=%s", status, raw)
	}

	// Delete the data, then restore from the encrypted file.
	if _, err = database.Exec(`DELETE FROM projects`); err != nil {
		t.Fatal(err)
	}
	status, raw = uploadBackup(t, server, cookie, csrf, "/api/backup/restore", "backup.mrbak", sealed, map[string]string{"mode": "replace", "password": "WrongPassword123", "confirm": restoreConfirmPhrase})
	if status != http.StatusBadRequest {
		t.Fatalf("restore with wrong password: status=%d body=%s", status, raw)
	}
	var count int
	if err = database.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("wrong password changed data: count=%d err=%v", count, err)
	}
	status, raw = uploadBackup(t, server, cookie, csrf, "/api/backup/restore", "backup.mrbak", sealed, map[string]string{"mode": "replace", "password": password, "confirm": restoreConfirmPhrase})
	if status != http.StatusOK {
		t.Fatalf("encrypted restore status=%d body=%s", status, raw)
	}
	var customer string
	if err = database.QueryRow(`SELECT customer FROM projects WHERE name='加密项目'`).Scan(&customer); err != nil || customer != "客户甲" {
		t.Fatalf("restored project missing: customer=%q err=%v", customer, err)
	}
}

func TestSafetyBackupsArePrivateUniqueAndListed(t *testing.T) {
	_, _, core, dir := newPrivateTestServer(t)
	ctx := context.Background()
	first, err := core.writeSafetyBackup(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	second, err := core.writeSafetyBackup(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("two safety backups in the same second overwrote each other: %q", first)
	}
	backupDir := filepath.Join(dir, "backups")
	info, err := os.Stat(backupDir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("backup dir mode=%v err=%v, want 0700", info, err)
	}
	for _, name := range []string{first, second} {
		fileInfo, statErr := os.Stat(filepath.Join(backupDir, name))
		if statErr != nil {
			t.Fatal(statErr)
		}
		if fileInfo.Mode().Perm() != 0600 {
			t.Errorf("%s mode = %o, want 0600", name, fileInfo.Mode().Perm())
		}
		raw, readErr := os.ReadFile(filepath.Join(backupDir, name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, parseErr := parseBackup(bytes.NewReader(raw)); parseErr != nil {
			t.Errorf("%s is not a valid backup: %v", name, parseErr)
		}
	}
	entries, err := core.listSafetyBackups()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("listSafetyBackups returned %d entries, want 2", len(entries))
	}
	if entries[0]["name"] == "" || entries[0]["age_hours"] == nil {
		t.Errorf("safety backup entry is missing fields: %v", entries[0])
	}
}

func TestHealthAndSystemStatusReportOperatorInformation(t *testing.T) {
	server, database, _, _ := newPrivateTestServer(t)
	if _, err := database.Exec(`INSERT INTO projects(name) VALUES('状态项目')`); err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(server.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var healthOut map[string]any
	if err = json.NewDecoder(res.Body).Decode(&healthOut); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || healthOut["ok"] != true {
		t.Fatalf("health status=%d body=%v", res.StatusCode, healthOut)
	}
	hdata := healthOut["data"].(map[string]any)
	if hdata["status"] != "ok" || hdata["database"] != "ok" || hdata["schema_version"] == "" {
		t.Errorf("health data = %v", hdata)
	}
	if _, ok := hdata["outbox"]; !ok {
		t.Errorf("health has no outbox summary: %v", hdata)
	}

	// The operator status endpoint is admin-only.
	res2, err := http.Get(server.URL + "/api/system/status")
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous status endpoint status = %d, want 401", res2.StatusCode)
	}
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	status, out := do(t, server, cookie, csrf, http.MethodGet, "/api/system/status", nil)
	if status != http.StatusOK {
		t.Fatalf("system status %d: %v", status, out)
	}
	data := out["data"].(map[string]any)
	for _, key := range []string{"schema_version", "outbox", "backup", "disk", "retention_days", "catch_up_window_minutes", "scheduler"} {
		if _, ok := data[key]; !ok {
			t.Errorf("system status missing %q: %v", key, data)
		}
	}
	// A fresh install still gets disk numbers even before backups/ exists.
	disk := data["disk"].(map[string]any)
	if disk["total_bytes"].(float64) <= 0 {
		t.Errorf("disk total_bytes = %v", disk["total_bytes"])
	}
}
