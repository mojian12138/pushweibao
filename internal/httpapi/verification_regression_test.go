package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/xuri/excelize/v2"
	"maintenance-reminder/internal/importexport"
)

// concurrentPost runs the same POST in several goroutines and returns the
// status codes. It does not call t.Fatalf from a goroutine.
func concurrentPost(t *testing.T, server string, cookie *http.Cookie, csrf, path string, payload map[string]any, n int) []int {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	statuses := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req, reqErr := http.NewRequest(http.MethodPost, server+path, bytes.NewReader(raw))
			if reqErr != nil {
				statuses[i] = -1
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", csrf)
			req.AddCookie(cookie)
			res, doErr := http.DefaultClient.Do(req)
			if doErr != nil {
				statuses[i] = -1
				return
			}
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			statuses[i] = res.StatusCode
		}(i)
	}
	close(start)
	wg.Wait()
	return statuses
}

// rawHTTP sends a request and returns the response status, body and headers.
func rawHTTP(t *testing.T, server *httptest.Server, cookie *http.Cookie, csrf, method, path, contentType string, body io.Reader) (int, []byte, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, server.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, raw, res.Header
}

func multipartUpload(t *testing.T, server *httptest.Server, cookie *http.Cookie, csrf, path string, fields map[string]string, filename string, content []byte) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if filename != "" {
		part, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	status, raw, _ := rawHTTP(t, server, cookie, csrf, http.MethodPost, path, mw.FormDataContentType(), &buf)
	return status, raw
}

func attemptLogin(t *testing.T, server *httptest.Server, username, password string) int {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"username": username, "password": password})
	res, err := http.Post(server.URL+"/api/login", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestUserManagementValidationAndLifecycle(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	// Usernames are trimmed and follow the same no-whitespace rule as the
	// first-run prompt, otherwise the trimmed login could never match them.
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/users", map[string]any{"username": "  viewer1  ", "password": "StrongViewer12345", "role": "viewer"})
	if status != http.StatusCreated || out["data"].(map[string]any)["username"] != "viewer1" {
		t.Fatalf("create viewer: %d %v", status, out)
	}
	viewerID := int64(out["data"].(map[string]any)["id"].(float64))
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/users", map[string]any{"username": "viewer1", "password": "StrongViewer12345", "role": "viewer"})
	if status != http.StatusBadRequest || out["error"].(map[string]any)["code"] != "VALIDATION" {
		t.Fatalf("duplicate user should be 400 VALIDATION: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/users", map[string]any{"username": "bad name", "password": "StrongViewer12345", "role": "viewer"})
	if status != http.StatusBadRequest {
		t.Fatalf("username with space should be rejected: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/users", map[string]any{"username": "weakuser", "password": "short", "role": "viewer"})
	if status != http.StatusBadRequest || out["error"].(map[string]any)["code"] != "WEAK_PASSWORD" {
		t.Fatalf("weak password: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/users", map[string]any{"username": "badrole", "password": "StrongViewer12345", "role": "boss"})
	if status != http.StatusBadRequest {
		t.Fatalf("invalid role: %d %v", status, out)
	}

	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/users", nil)
	if status != http.StatusOK {
		t.Fatalf("list users: %d %v", status, out)
	}
	users := out["data"].([]any)
	found := false
	for _, item := range users {
		u := item.(map[string]any)
		if u["username"] == "viewer1" {
			found = true
			if u["role"] != "viewer" || u["active"] != true || u["must_change_password"] != true {
				t.Fatalf("unexpected viewer record: %v", u)
			}
			if _, hasHash := u["password_hash"]; hasHash {
				t.Fatal("user list leaked password_hash")
			}
		}
	}
	if !found {
		t.Fatal("viewer1 missing from user list")
	}

	// Disabling stops login; changing the password forces a change on next
	// login.
	status, _ = do(t, server, cookie, csrf, http.MethodPut, "/api/users/"+itoa(viewerID), map[string]any{"active": false})
	if status != http.StatusOK {
		t.Fatalf("disable viewer status=%d", status)
	}
	status = attemptLogin(t, server, "viewer1", "StrongViewer12345")
	if status != http.StatusUnauthorized {
		t.Fatalf("disabled user login status=%d, want 401", status)
	}
	status, _ = do(t, server, cookie, csrf, http.MethodPut, "/api/users/"+itoa(viewerID), map[string]any{"active": true, "role": "admin", "password": "AnotherStrong12345"})
	if status != http.StatusOK {
		t.Fatalf("re-enable viewer status=%d", status)
	}
	status = attemptLogin(t, server, "viewer1", "AnotherStrong12345")
	cookie2, _ := login(t, server, "viewer1", "AnotherStrong12345")
	_, out = do(t, server, cookie2, "", http.MethodGet, "/api/me", nil)
	if status != http.StatusOK || out["data"].(map[string]any)["role"] != "admin" || out["data"].(map[string]any)["must_change_password"] != true {
		t.Fatalf("updated user login: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/users/99999", map[string]any{"active": true})
	if status != http.StatusNotFound {
		t.Fatalf("unknown user update status=%d out=%v, want 404", status, out)
	}
}

func TestConcurrentTemplateCreateAndCopyKeepNamesUnique(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	statuses := concurrentPost(t, server.URL, cookie, csrf, "/api/push-templates", map[string]any{
		"name": "并发模板", "kind": "milestone", "format": "markdown", "title_template": "t", "body_template": "b",
	}, 16)
	created := 0
	for _, status := range statuses {
		switch status {
		case http.StatusOK:
			created++
		case http.StatusBadRequest:
		default:
			t.Fatalf("unexpected status in concurrent create: %v", statuses)
		}
	}
	if created != 1 {
		t.Fatalf("concurrent creates succeeded=%d, want exactly 1 (statuses=%v)", created, statuses)
	}

	// Copying the same template at once must give every request its own name
	// instead of failing on the unique index.
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates", map[string]any{
		"name": "待复制模板", "kind": "milestone", "format": "markdown", "title_template": "t", "body_template": "b",
	})
	if status != http.StatusOK {
		t.Fatalf("create source template: %d %v", status, out)
	}
	sourceID := int64(out["data"].(map[string]any)["id"].(float64))
	copied := concurrentPost(t, server.URL, cookie, csrf, "/api/push-templates/"+itoa(sourceID)+"/copy", map[string]any{}, 4)
	for i, s := range copied {
		if s != http.StatusOK {
			t.Fatalf("concurrent copy %d status=%d all=%v", i, s, copied)
		}
	}
	_, out = do(t, server, cookie, csrf, http.MethodGet, "/api/push-templates", nil)
	names := map[string]int{}
	for _, item := range out["data"].([]any) {
		name := item.(map[string]any)["name"].(string)
		names[name]++
	}
	if names["待复制模板 副本"] != 1 {
		t.Fatalf("first copy name count=%d all=%v", names["待复制模板 副本"], names)
	}
	for i := 2; i <= 4; i++ {
		if names[fmt.Sprintf("待复制模板 副本 %d", i)] != 1 {
			t.Fatalf("copy name %d missing: %v", i, names)
		}
	}

	// Renaming an existing template to another template's name is still
	// refused by the pre-check and leaves the original untouched.
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates", map[string]any{
		"name": "另一个模板", "kind": "milestone", "format": "markdown", "title_template": "t", "body_template": "b",
	})
	otherID := int64(out["data"].(map[string]any)["id"].(float64))
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/push-templates/"+itoa(otherID), map[string]any{
		"name": "并发模板", "kind": "milestone", "format": "markdown", "title_template": "t", "body_template": "b",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("rename to duplicate status=%d out=%v, want 400", status, out)
	}
}

func TestDeletesRetryAndSafetyBackupDownload(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	// Project deletion keeps the device as a standalone one; deleting the
	// device removes it and costs rows.
	_, out := do(t, server, cookie, csrf, http.MethodPost, "/api/projects", map[string]any{"name": "删除验证项目"})
	projectID := int64(out["data"].(map[string]any)["id"].(float64))
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_id": projectID, "vendor": "H3C", "model": "M1", "serial_number": "SN-DEL-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2027-01-01",
		"maintenance_costs": []map[string]any{{"seq": 1, "amount": 12.5}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create device: %d %v", status, out)
	}
	deviceID := int64(out["data"].(map[string]any)["id"].(float64))
	status, _ = do(t, server, cookie, csrf, http.MethodDelete, "/api/projects/"+itoa(projectID), nil)
	if status != http.StatusOK {
		t.Fatalf("delete project status=%d", status)
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/devices/"+itoa(deviceID), nil)
	if status != http.StatusOK || out["data"].(map[string]any)["project_id"].(float64) != 0 {
		t.Fatalf("device after project delete: %d %v", status, out)
	}
	status, _ = do(t, server, cookie, csrf, http.MethodDelete, "/api/devices/"+itoa(deviceID), nil)
	if status != http.StatusOK {
		t.Fatalf("delete device status=%d", status)
	}
	var costs int
	if err := database.QueryRow(`SELECT COUNT(*) FROM device_maintenance_costs WHERE device_id=?`, deviceID).Scan(&costs); err != nil || costs != 0 {
		t.Fatalf("costs not cascade deleted: %d %v", costs, err)
	}
	status, out = do(t, server, cookie, csrf, http.MethodDelete, "/api/devices/"+itoa(deviceID), nil)
	if status != http.StatusNotFound {
		t.Fatalf("delete missing device: %d %v", status, out)
	}

	// A failed notification can be queued again; a sent one or a missing id
	// cannot.
	res, err := database.Exec(`INSERT INTO notification_outbox(dedupe_key,message,status,attempts,last_error,next_attempt) VALUES('retry-test','正文','failed',5,'网络错误',CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	outboxID, _ := res.LastInsertId()
	res, err = database.Exec(`INSERT INTO notification_outbox(dedupe_key,message,status,attempts) VALUES('sent-test','正文','sent',1)`)
	if err != nil {
		t.Fatal(err)
	}
	sentID, _ := res.LastInsertId()
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/notifications/"+itoa(outboxID)+"/retry", map[string]any{})
	if status != http.StatusOK || out["data"].(map[string]any)["queued"] != true {
		t.Fatalf("retry notification: %d %v", status, out)
	}
	var state string
	var attempts int
	if err = database.QueryRow(`SELECT status,attempts FROM notification_outbox WHERE id=?`, outboxID).Scan(&state, &attempts); err != nil || state != "pending" || attempts != 0 {
		t.Fatalf("outbox after retry state=%q attempts=%d err=%v", state, attempts, err)
	}
	if status, _ = do(t, server, cookie, csrf, http.MethodPost, "/api/notifications/"+itoa(sentID)+"/retry", map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("retry sent status=%d, want 404", status)
	}
	if status, _ = do(t, server, cookie, csrf, http.MethodPost, "/api/notifications/99999/retry", map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("retry missing status=%d, want 404", status)
	}

	// Restoring with the default replace mode writes a safety copy that can
	// be downloaded, while bad names are refused.
	status, backup, _ := rawHTTP(t, server, cookie, csrf, http.MethodGet, "/api/backup", "", nil)
	if status != http.StatusOK {
		t.Fatalf("export backup status=%d", status)
	}
	status, body := multipartUpload(t, server, cookie, csrf, "/api/backup/restore", map[string]string{"confirm": restoreConfirmPhrase}, "backup.json", backup)
	if status != http.StatusOK {
		t.Fatalf("restore backup: %d %s", status, body)
	}
	var restored struct {
		Data struct {
			SafetyBackup string `json:"safety_backup"`
		} `json:"data"`
	}
	if err = json.Unmarshal(body, &restored); err != nil || restored.Data.SafetyBackup == "" {
		t.Fatalf("safety backup name missing: %v %s", err, body)
	}
	status, raw, headers := rawHTTP(t, server, cookie, csrf, http.MethodGet, "/api/backup/safety/"+restored.Data.SafetyBackup, "", nil)
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" || !bytes.HasPrefix(raw, []byte(`{"meta"`)) {
		t.Fatalf("download safety backup: %d %q %.40s", status, headers.Get("Cache-Control"), raw)
	}
	if status, _ = do(t, server, cookie, csrf, http.MethodGet, "/api/backup/safety/..%2Fconfig.yaml", nil); status != http.StatusBadRequest {
		t.Fatalf("unsafe backup name status=%d, want 400", status)
	}
	if status, _ = do(t, server, cookie, csrf, http.MethodGet, "/api/backup/safety/pre-restore-20990101-000000.json", nil); status != http.StatusNotFound {
		t.Fatalf("missing backup name status=%d, want 404", status)
	}
}

func workbookBytes(t *testing.T, sheet string, headerRow int, headers []string, rows []map[string]string) []byte {
	t.Helper()
	book := excelize.NewFile()
	defer book.Close()
	if sheet != "" && sheet != "Sheet1" {
		if err := book.SetSheetName("Sheet1", sheet); err != nil {
			t.Fatal(err)
		}
	}
	for i, header := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, headerRow)
		if err := book.SetCellValue(sheetOrDefault(sheet), cell, header); err != nil {
			t.Fatal(err)
		}
	}
	for r, row := range rows {
		for c, header := range headers {
			cell, _ := excelize.CoordinatesToCellName(c+1, headerRow+r+1)
			if err := book.SetCellValue(sheetOrDefault(sheet), cell, row[header]); err != nil {
				t.Fatal(err)
			}
		}
	}
	var buf bytes.Buffer
	if err := book.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sheetOrDefault(sheet string) string {
	if sheet == "" {
		return "Sheet1"
	}
	return sheet
}

func TestImportExportWorkbookEndpoints(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	// Device template download.
	status, raw, headers := rawHTTP(t, server, cookie, "", http.MethodGet, "/api/devices/template.xlsx", "", nil)
	if status != http.StatusOK || !bytes.HasPrefix(raw, []byte("PK")) || headers.Get("Content-Disposition") != "attachment; filename=devices-template.xlsx" {
		t.Fatalf("device template: %d %q %v", status, headers.Get("Content-Disposition"), raw[:min(len(raw), 10)])
	}

	// Project import creates rows; project export returns an xlsx of them.
	projectBook := workbookBytes(t, "Sheet1", 1, []string(importexport.ProjectColumns), []map[string]string{
		{"项目名": "批量项目", "客户名称": "批量客户", "客户联系人": "钱七", "项目负责人": "孙八", "合同号": "HT-9"},
		{"项目名": ""},
	})
	status, out := postDeviceWorkbook(t, server, cookie, csrf, "/api/projects/import", "projects.xlsx", projectBook)
	if status != http.StatusOK || out["ok"] != true {
		t.Fatalf("project import: %d %v", status, out)
	}
	result := out["data"].(map[string]any)
	if result["imported"].(float64) != 1 || len(result["errors"].([]any)) != 0 {
		t.Fatalf("project import result: %v", result)
	}
	status, raw, _ = rawHTTP(t, server, cookie, "", http.MethodGet, "/api/projects/export.xlsx", "", nil)
	if status != http.StatusOK || !bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatalf("project export: %d %.10s", status, raw)
	}
	_, list := do(t, server, cookie, csrf, http.MethodGet, "/api/projects", nil)
	var projectID int64
	for _, item := range list["data"].([]any) {
		p := item.(map[string]any)
		if p["name"] == "批量项目" {
			projectID = int64(p["id"].(float64))
		}
	}
	if projectID == 0 {
		t.Fatal("imported project not found")
	}

	// Project device template and import.
	status, raw, headers = rawHTTP(t, server, cookie, "", http.MethodGet, "/api/projects/"+itoa(projectID)+"/devices/template.xlsx", "", nil)
	if status != http.StatusOK || !bytes.HasPrefix(raw, []byte("PK")) || headers.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
		t.Fatalf("project device template: %d %v", status, headers)
	}
	if status, _ = do(t, server, cookie, csrf, http.MethodGet, "/api/projects/99999/devices/template.xlsx", nil); status != http.StatusNotFound {
		t.Fatalf("missing project template status=%d, want 404", status)
	}
	deviceHeaders := []string{"厂商", "型号", "SN", "维保开始", "维保结束", "状态", "备注", "第1次维保金额", "第2次维保金额", "第3次维保金额"}
	deviceBook := workbookBytes(t, "设备导入", 3, deviceHeaders, []map[string]string{
		{"厂商": "H3C", "型号": "S5130", "SN": "SN-PROJ-1", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "状态": "维保中", "第1次维保金额": "200"},
		{"厂商": "H3C", "型号": "S5130", "SN": "SN-PROJ-1", "维保开始": "2026-01-01", "维保结束": "2026-12-31"},
	})
	status, out = postDeviceWorkbook(t, server, cookie, csrf, "/api/projects/"+itoa(projectID)+"/devices/import", "devices.xlsx", deviceBook)
	if status != http.StatusOK || out["ok"] != true {
		t.Fatalf("project device import: %d %v", status, out)
	}
	result = out["data"].(map[string]any)
	if result["imported"].(float64) != 1 || len(result["errors"].([]any)) != 1 {
		t.Fatalf("project device import result: %v", result)
	}
	_, devices := do(t, server, cookie, csrf, http.MethodGet, "/api/devices?project_id="+itoa(projectID), nil)
	items := devices["data"].([]any)
	found := false
	for _, item := range items {
		dev := item.(map[string]any)
		if dev["serial_number"] == "SN-PROJ-1" {
			found = true
			if dev["maintenance_total"].(float64) != 200 || int64(dev["project_id"].(float64)) != projectID {
				t.Fatalf("imported project device: %v", dev)
			}
		}
	}
	if !found {
		t.Fatal("imported project device not listed")
	}
	if status, _ = postDeviceWorkbook(t, server, cookie, csrf, "/api/projects/99999/devices/import", "devices.xlsx", deviceBook); status != http.StatusNotFound {
		t.Fatalf("missing project import status=%d, want 404", status)
	}
	if status, _ = postDeviceWorkbook(t, server, cookie, csrf, "/api/projects/"+itoa(projectID)+"/devices/import", "devices.xlsx", []byte("not-xlsx")); status != http.StatusBadRequest {
		t.Fatalf("bad project import file status=%d, want 400", status)
	}
}
