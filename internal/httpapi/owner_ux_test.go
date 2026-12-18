package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"maintenance-reminder/internal/auth"
)

// TestDashboardAttentionPagingAndFollowup covers the owner-facing dashboard,
// the mutually exclusive paging filters, renewal follow-up and the read-only
// redaction rules in one realistic data set.
func TestDashboardAttentionPagingAndFollowup(t *testing.T) {
	server, database := newTestServerWithDB(t)
	adminCookie, adminCSRF := login(t, server, "admin", "SuperSecret12345")

	hash, err := auth.HashPassword("ViewerSecret12345")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,active) VALUES('viewer',?,'viewer',0,1)`, hash); err != nil {
		t.Fatal(err)
	}
	viewerCookie, viewerCSRF := login(t, server, "viewer", "ViewerSecret12345")
	_ = viewerCSRF

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	todayTime := time.Now().In(loc)
	today := todayTime.Format("2006-01-02")
	month := todayTime.Format("2006-01")
	res, err := database.Exec(`INSERT INTO projects(name,customer,contact,customer_phone,owner,notes) VALUES('关注项目','客户甲','王经理','13800001111','张工','项目内部备注')`)
	if err != nil {
		t.Fatal(err)
	}
	projectID, _ := res.LastInsertId()

	type devSpec struct {
		serial string
		end    string
		status string
	}
	specs := []devSpec{
		{"SN-OVER", dateOffset(today, -5), "active"},
		{"SN-TODAY", today, "active"},
		{"SN-DUE3", dateOffset(today, 3), "active"},
		{"SN-DUE20", dateOffset(today, 20), "active"},
		{"SN-DUE60", dateOffset(today, 60), "active"},
		{"SN-SAFE", dateOffset(today, 120), "active"},
		{"SN-RENEWED", dateOffset(today, 30), "renewed"},
		{"SN-RETIRED", dateOffset(today, -10), "retired"},
	}
	ids := map[string]int64{}
	for i, spec := range specs {
		r, e := database.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes) VALUES(?,?,?,?,?,?,?,?)`,
			projectID, "华为", fmt.Sprintf("Model-%d", i), spec.serial, dateOffset(today, -365), spec.end, spec.status, "设备备注")
		if e != nil {
			t.Fatal(e)
		}
		ids[spec.serial], _ = r.LastInsertId()
	}

	status, out := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/dashboard", nil)
	if status != http.StatusOK {
		t.Fatalf("dashboard status=%d out=%v", status, out)
	}
	data := out["data"].(map[string]any)
	summary := data["summary"].(map[string]any)
	wants := map[string]float64{"total": 8, "overdue": 1, "due_30_days": 3, "due_31_90_days": 1, "safe": 1, "renewed": 1, "retired": 1, "active_total": 6}
	for k, want := range wants {
		if got := summary[k].(float64); got != want {
			t.Errorf("summary.%s=%v, want %v", k, got, want)
		}
	}
	if summary["today"] != today || summary["timezone"] != "Asia/Shanghai" || summary["rules"] == "" {
		t.Errorf("summary business context missing: %v", summary)
	}
	// The legacy metric names stay compatible with the old page.
	for k, want := range map[string]float64{"expired": 1, "within_30_days": 3, "within_90_days": 4, "maintenance_active": 5} {
		if got := data[k].(float64); got != want {
			t.Errorf("legacy %s=%v, want %v", k, got, want)
		}
	}
	monthlyDue := 0
	for _, spec := range specs {
		if spec.status == "active" && spec.end[:7] == month {
			monthlyDue++
		}
	}
	if got := int(summary["monthly_due"].(float64)); got != monthlyDue {
		t.Errorf("monthly_due=%d, want %d", got, monthlyDue)
	}
	attention := data["attention"].([]any)
	if len(attention) != 5 {
		t.Fatalf("attention rows=%d, want 5", len(attention))
	}
	first := attention[0].(map[string]any)
	if first["serial_number"] != "SN-OVER" || first["stage"] != "overdue" || first["chase_script"] == "" {
		t.Errorf("unexpected first attention row: %v", first)
	}
	if first["customer_phone"] != "13800001111" {
		t.Errorf("admin should see full customer phone, got %v", first["customer_phone"])
	}
	if second := attention[1].(map[string]any); second["serial_number"] != "SN-TODAY" || second["stage"] != "due7" {
		t.Errorf("second attention row=%v", second)
	}
	if data["system"] == nil {
		t.Error("admin dashboard should carry system status lights")
	}
	// Monthly chart is filled for 12 consecutive months.
	monthly := data["monthly"].([]any)
	if len(monthly) != 12 || monthly[0].(map[string]any)["month"] != month {
		t.Errorf("monthly series=%v", monthly)
	}

	status, limited := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/dashboard?attention_limit=2", nil)
	if status != http.StatusOK || len(limited["data"].(map[string]any)["attention"].([]any)) != 2 {
		t.Errorf("attention_limit ignored: status=%d data=%v", status, limited)
	}

	// Record a follow-up on the device due today.
	todayID := ids["SN-TODAY"]
	status, saved := do(t, server, adminCookie, adminCSRF, http.MethodPut, "/api/devices/"+strconv.FormatInt(todayID, 10)+"/followup", map[string]any{
		"status": "quoting", "owner": "李工", "estimated_amount": 1234.56, "next_follow_up": dateOffset(today, 1), "note": "客户说下周确认",
	})
	if status != http.StatusOK {
		t.Fatalf("save followup status=%d out=%v", status, saved)
	}
	if got := saved["data"].(map[string]any)["estimated_amount"].(float64); got != 1234.56 {
		t.Errorf("saved amount=%v", got)
	}
	var auditCount int
	if err = database.QueryRow(`SELECT COUNT(*) FROM system_logs WHERE action='followup_updated'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Errorf("followup audit count=%d err=%v", auditCount, err)
	}
	// Viewer cannot save a follow-up.
	if status, _ = do(t, server, viewerCookie, viewerCSRF, http.MethodPut, "/api/devices/"+strconv.FormatInt(todayID, 10)+"/followup", map[string]any{"status": "contacted"}); status != http.StatusForbidden {
		t.Errorf("viewer save followup status=%d, want 403", status)
	}

	// Dashboard expected amount and follow-up counts reflect the record.
	_, dash2 := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/dashboard", nil)
	d2 := dash2["data"].(map[string]any)["summary"].(map[string]any)
	if got := d2["monthly_expected_amount"].(float64); got != 1234.56 {
		t.Errorf("monthly_expected_amount=%v, want 1234.56", got)
	}
	if got := d2["followup_counts"].(map[string]any)["quoting"].(float64); got != 1 {
		t.Errorf("followup_counts.quoting=%v, want 1", got)
	}

	// Paged list keeps its summary and supports sorting.
	status, paged := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/devices?paged=1&limit=2&page=1&sort=end_desc", nil)
	if status != http.StatusOK {
		t.Fatalf("paged devices status=%d", status)
	}
	pageData := paged["data"].(map[string]any)
	if int(pageData["total"].(float64)) != 8 || len(pageData["items"].([]any)) != 2 || pageData["has_more"] != true {
		t.Errorf("unexpected page data: %v", pageData)
	}
	firstItem := pageData["items"].([]any)[0].(map[string]any)
	if firstItem["serial_number"] != "SN-SAFE" {
		t.Errorf("end_desc first item=%v", firstItem["serial_number"])
	}
	status, page2 := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/devices?paged=1&limit=2&page=2&sort=end_desc", nil)
	if status != http.StatusOK || int(page2["data"].(map[string]any)["page"].(float64)) != 2 {
		t.Errorf("page 2 failed: %v", page2)
	}
	status, bucketOut := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/devices?paged=1&bucket=due30", nil)
	if status != http.StatusOK {
		t.Fatalf("bucket due30 status=%d", status)
	}
	bd := bucketOut["data"].(map[string]any)
	if int(bd["total"].(float64)) != 3 || len(bd["items"].([]any)) != 3 {
		t.Errorf("due30 paged total=%v items=%d", bd["total"], len(bd["items"].([]any)))
	}

	// Admin detail has the follow-up fields and full contact details.
	status, detail := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/devices/"+strconv.FormatInt(todayID, 10), nil)
	if status != http.StatusOK {
		t.Fatalf("device detail status=%d", status)
	}
	adminDev := detail["data"].(map[string]any)
	adminFollow := adminDev["followup"].(map[string]any)
	if adminFollow["note"] != "客户说下周确认" || adminFollow["estimated_amount"].(float64) != 1234.56 {
		t.Errorf("admin followup=%v", adminFollow)
	}
	if adminDev["notes"] != "设备备注" {
		t.Errorf("admin notes=%v", adminDev["notes"])
	}

	// Viewer list and detail redact sensitive fields.
	status, viewerList := do(t, server, viewerCookie, viewerCSRF, http.MethodGet, "/api/devices?paged=1&limit=50", nil)
	if status != http.StatusOK {
		t.Fatalf("viewer list status=%d", status)
	}
	for _, row := range viewerList["data"].(map[string]any)["items"].([]any) {
		item := row.(map[string]any)
		if item["notes"] == "设备备注" {
			t.Errorf("viewer saw device notes: %v", item["notes"])
		}
		if info, ok := item["project_info"].(map[string]any); ok && info["customer_phone"] == "13800001111" {
			t.Errorf("viewer saw full customer phone in list")
		}
		if f, ok := item["followup"].(map[string]any); ok {
			if f["note"] == "客户说下周确认" || f["estimated_amount"].(float64) != 0 {
				t.Errorf("viewer saw followup money/note: %v", f)
			}
		}
	}
	_, viewerDetail := do(t, server, viewerCookie, viewerCSRF, http.MethodGet, "/api/devices/"+strconv.FormatInt(todayID, 10), nil)
	vd := viewerDetail["data"].(map[string]any)
	if vd["notes"] == "设备备注" {
		t.Errorf("viewer detail leaked notes: %v", vd["notes"])
	}
	pi := vd["project_info"].(map[string]any)
	if pi["customer_phone"] == "13800001111" || pi["notes"] == "项目内部备注" {
		t.Errorf("viewer detail leaked project contact/notes: %v", pi)
	}
	if !strings.Contains(pi["customer_phone"].(string), "*") {
		t.Errorf("masked phone looks unmasked: %v", pi["customer_phone"])
	}
	vf := vd["followup"].(map[string]any)
	if note, _ := vf["note"].(string); note != "" || vf["estimated_amount"].(float64) != 0 || vf["status"] != "quoting" {
		t.Errorf("viewer followup not redacted correctly: %v", vf)
	}
	// Viewer dashboard attention is redacted and has no admin system block.
	_, viewerDash := do(t, server, viewerCookie, viewerCSRF, http.MethodGet, "/api/dashboard", nil)
	vdata := viewerDash["data"].(map[string]any)
	if vdata["system"] != nil {
		t.Errorf("viewer dashboard should not expose system status: %v", vdata["system"])
	}
	for _, row := range vdata["attention"].([]any) {
		it := row.(map[string]any)
		if it["customer_phone"] == "13800001111" {
			t.Errorf("viewer attention leaked phone")
		}
		if f, ok := it["followup"].(map[string]any); ok {
			if note, _ := f["note"].(string); note != "" || f["estimated_amount"].(float64) != 0 {
				t.Errorf("viewer attention followup leaked: %v", f)
			}
		}
	}

	// Current month renewal list and Excel export are audited and redacted for viewers.
	status, listOut := do(t, server, adminCookie, adminCSRF, http.MethodGet, "/api/renewals/monthly", nil)
	if status != http.StatusOK {
		t.Fatalf("monthly list status=%d out=%v", status, listOut)
	}
	list := listOut["data"].(map[string]any)
	if list["month"] != month || int(list["count"].(float64)) == 0 {
		t.Errorf("monthly list=%v", list)
	}
	if got := list["expected_amount"].(float64); got != 1234.56 {
		t.Errorf("monthly expected=%v, want 1234.56", got)
	}
	foundToday := false
	for _, row := range list["items"].([]any) {
		item := row.(map[string]any)
		if item["serial_number"] == "SN-TODAY" {
			foundToday = true
			if item["followup_label"] != "报价中" || item["estimated_amount"].(float64) != 1234.56 || item["note"] != "客户说下周确认" {
				t.Errorf("monthly item followup fields=%v", item)
			}
		}
	}
	if !foundToday {
		t.Error("monthly list did not include today's device")
	}
	_, viewerRenewals := do(t, server, viewerCookie, viewerCSRF, http.MethodGet, "/api/renewals/monthly", nil)
	for _, row := range viewerRenewals["data"].(map[string]any)["items"].([]any) {
		item := row.(map[string]any)
		if note, _ := item["note"].(string); item["estimated_amount"].(float64) != 0 || note != "" {
			t.Errorf("viewer renewal list leaked money/note: %v", item)
		}
		if strings.Contains(item["contact_phone"].(string), "13800001111") {
			t.Error("viewer renewal list leaked contact phone")
		}
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/renewals/monthly.xlsx", nil)
	req.AddCookie(adminCookie)
	xlsxRes, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	xlsxBody, _ := io.ReadAll(xlsxRes.Body)
	xlsxRes.Body.Close()
	if xlsxRes.StatusCode != http.StatusOK || !strings.Contains(xlsxRes.Header.Get("Content-Type"), "spreadsheetml") || len(xlsxBody) < 4 || string(xlsxBody[:2]) != "PK" {
		t.Fatalf("xlsx export status=%d type=%q len=%d", xlsxRes.StatusCode, xlsxRes.Header.Get("Content-Type"), len(xlsxBody))
	}
	book, err := excelize.OpenReader(bytes.NewReader(xlsxBody))
	if err != nil {
		t.Fatalf("open exported workbook: %v", err)
	}
	defer book.Close()
	if sheets := book.GetSheetList(); len(sheets) == 0 || sheets[0] != "本月续保清单" {
		t.Errorf("workbook sheets=%v", sheets)
	}
	var exportAudit int
	if err = database.QueryRow(`SELECT COUNT(*) FROM system_logs WHERE action='renewal_list_exported'`).Scan(&exportAudit); err != nil || exportAudit != 1 {
		t.Errorf("renewal export audit count=%d err=%v", exportAudit, err)
	}
	// Invalid follow-up values are rejected before writing.
	if status, _ = do(t, server, adminCookie, adminCSRF, http.MethodPut, "/api/devices/"+strconv.FormatInt(todayID, 10)+"/followup", map[string]any{"status": "unknown"}); status != http.StatusBadRequest {
		t.Errorf("invalid follow-up status=%d, want 400", status)
	}
	if status, _ = do(t, server, adminCookie, adminCSRF, http.MethodPut, "/api/devices/99999/followup", map[string]any{"status": "contacted"}); status != http.StatusNotFound {
		t.Errorf("missing device follow-up status=%d, want 404", status)
	}
}

// TestStatusLightsBackupGuardsAndAudit verifies the traffic lights, backup
// overdue hint, typed restore confirmation and the download audit trail.
func TestStatusLightsBackupGuardsAndAudit(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, info := do(t, server, cookie, csrf, http.MethodGet, "/api/backup/info", nil)
	if status != http.StatusOK {
		t.Fatalf("backup info status=%d out=%v", status, info)
	}
	infoData := info["data"].(map[string]any)
	if infoData["restore_confirm"] != restoreConfirmPhrase {
		t.Errorf("restore_confirm=%v", infoData["restore_confirm"])
	}
	keySep, ok := infoData["key_separation"].(map[string]any)
	if !ok || keySep["title"] == "" || keySep["message"] == "" {
		t.Errorf("key_separation missing: %v", infoData["key_separation"])
	}
	latest := infoData["latest"].(map[string]any)
	if latest["overdue"] != true || latest["count"].(float64) != 0 {
		t.Errorf("fresh database backup should be overdue until a backup is downloaded: %v", latest)
	}
	status, freshStatus := do(t, server, cookie, csrf, http.MethodGet, "/api/system/status", nil)
	if status != http.StatusOK {
		t.Fatalf("fresh system status=%d", status)
	}
	for _, rawLight := range freshStatus["data"].(map[string]any)["lights"].([]any) {
		light := rawLight.(map[string]any)
		if light["code"] == "backup" && (light["title"] != "还没有下载过备份" || strings.Contains(light["message"].(string), "7 天")) {
			t.Errorf("fresh backup light should ask for a first backup: %v", light)
		}
	}

	// Download an export: last_export_at is stored and the backup light turns green.
	status, _, _ = rawHTTP(t, server, cookie, "", http.MethodGet, "/api/backup", "", nil)
	if status != http.StatusOK {
		t.Fatalf("backup export status=%d", status)
	}
	var lastExport string
	if err := database.QueryRow(`SELECT value FROM settings WHERE key='backup.last_export_at'`).Scan(&lastExport); err != nil || lastExport == "" {
		t.Errorf("backup.last_export_at not recorded: %q err=%v", lastExport, err)
	}
	status, stOut := do(t, server, cookie, csrf, http.MethodGet, "/api/system/status", nil)
	if status != http.StatusOK {
		t.Fatalf("system status=%d", status)
	}
	st := stOut["data"].(map[string]any)
	if st["backup"].(map[string]any)["overdue"] != false {
		t.Errorf("backup should be fresh after export: %v", st["backup"])
	}
	lights, ok := st["lights"].([]any)
	if !ok || len(lights) != 3 {
		t.Fatalf("lights=%v", st["lights"])
	}
	for _, rawLight := range lights {
		light := rawLight.(map[string]any)
		if light["code"] == "backup" && light["level"] != "green" {
			t.Errorf("backup light after fresh export=%v", light)
		}
		if light["fix"] == nil {
			t.Errorf("light %v has no fix entry", light["code"])
		}
	}
	if st["overall"] == "" || st["alerts"] == nil {
		t.Errorf("status missing overall/alerts: %v", st)
	}

	// Make the saved backup look old: it is reported as overdue with a fix.
	old := time.Now().Add(-8 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := database.Exec(`UPDATE settings SET value=? WHERE key='backup.last_export_at'`, old); err != nil {
		t.Fatal(err)
	}
	_, stOut = do(t, server, cookie, csrf, http.MethodGet, "/api/system/status", nil)
	st = stOut["data"].(map[string]any)
	backup := st["backup"].(map[string]any)
	if backup["overdue"] != true || backup["overdue_level"] != "yellow" {
		t.Errorf("old backup not flagged: %v", backup)
	}
	for _, rawLight := range st["lights"].([]any) {
		light := rawLight.(map[string]any)
		if light["code"] == "backup" && light["level"] != "yellow" {
			t.Errorf("overdue backup light=%v", light)
		}
	}

	// Three consecutive failed attempts turn the push light red and produce an alert.
	var outboxID int64
	res, err := database.Exec(`INSERT INTO notification_outbox(dedupe_key,message,status) VALUES('alert-test','x','failed')`)
	if err != nil {
		t.Fatal(err)
	}
	outboxID, _ = res.LastInsertId()
	for i := 0; i < 3; i++ {
		if _, err = database.Exec(`INSERT INTO notification_attempts(outbox_id,succeeded,detail) VALUES(?,0,'连接超时')`, outboxID); err != nil {
			t.Fatal(err)
		}
	}
	_, healthOut := do(t, server, cookie, csrf, http.MethodGet, "/api/health", nil)
	h := healthOut["data"].(map[string]any)
	if int(h["consecutive_failures"].(float64)) != 3 || h["overall"] != "red" {
		t.Errorf("health failure state=%v", h)
	}
	if len(h["alerts"].([]any)) == 0 {
		t.Error("health alerts empty after consecutive failures")
	}

	// Stuck sending lease is reported.
	if _, err = database.Exec(`INSERT INTO notification_outbox(dedupe_key,message,status,attempts,next_attempt) VALUES('stuck-test','x','sending',1,datetime('now','-10 minutes'))`); err != nil {
		t.Fatal(err)
	}
	_, stOut = do(t, server, cookie, csrf, http.MethodGet, "/api/system/status", nil)
	st = stOut["data"].(map[string]any)
	if int(st["outbox"].(map[string]any)["stuck_sending"].(float64)) != 1 {
		t.Errorf("stuck_sending=%v", st["outbox"])
	}

	// Replace restore needs the exact confirmation phrase.
	status, backupBody, _ := rawHTTP(t, server, cookie, "", http.MethodGet, "/api/backup", "", nil)
	if status != http.StatusOK {
		t.Fatalf("backup for restore status=%d", status)
	}
	status, missing := multipartUpload(t, server, cookie, csrf, "/api/backup/restore", map[string]string{"mode": "replace"}, "backup.json", backupBody)
	if status != http.StatusBadRequest || !strings.Contains(string(missing), "BACKUP_CONFIRM") {
		t.Errorf("restore without confirm status=%d body=%s", status, missing)
	}
	status, wrong := multipartUpload(t, server, cookie, csrf, "/api/backup/restore", map[string]string{"mode": "replace", "confirm": "确认"}, "backup.json", backupBody)
	if status != http.StatusBadRequest || !strings.Contains(string(wrong), "BACKUP_CONFIRM") {
		t.Errorf("restore with wrong confirm status=%d body=%s", status, wrong)
	}
	status, okBody := multipartUpload(t, server, cookie, csrf, "/api/backup/restore", map[string]string{"mode": "replace", "confirm": restoreConfirmPhrase}, "backup.json", backupBody)
	if status != http.StatusOK {
		t.Fatalf("restore with confirm status=%d body=%s", status, okBody)
	}
	var restored struct {
		Data struct {
			SafetyBackup string `json:"safety_backup"`
		} `json:"data"`
	}
	if err = json.Unmarshal(okBody, &restored); err != nil || restored.Data.SafetyBackup == "" {
		t.Fatalf("safety backup missing: %v %s", err, okBody)
	}
	// Safety backup download is audited.
	var safetyAfter int
	if err = database.QueryRow(`SELECT COUNT(*) FROM system_logs WHERE action='backup_safety_downloaded'`).Scan(&safetyAfter); err != nil || safetyAfter != 0 {
		t.Fatalf("unexpected initial safety download audit=%d err=%v", safetyAfter, err)
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/backup/safety/"+restored.Data.SafetyBackup, nil)
	req.AddCookie(cookie)
	dl, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, dl.Body)
	dl.Body.Close()
	if dl.StatusCode != http.StatusOK {
		t.Fatalf("safety download status=%d", dl.StatusCode)
	}
	if err = database.QueryRow(`SELECT COUNT(*) FROM system_logs WHERE action='backup_safety_downloaded'`).Scan(&safetyAfter); err != nil || safetyAfter != 1 {
		t.Errorf("safety download audit=%d err=%v", safetyAfter, err)
	}
	var exportAudit, restoreAudit int
	if err = database.QueryRow(`SELECT COUNT(*) FROM system_logs WHERE action='backup_exported'`).Scan(&exportAudit); err != nil || exportAudit < 2 {
		t.Errorf("backup_exported audits=%d err=%v", exportAudit, err)
	}
	if err = database.QueryRow(`SELECT COUNT(*) FROM system_logs WHERE action='backup_restored'`).Scan(&restoreAudit); err != nil || restoreAudit != 1 {
		t.Errorf("backup_restored audits=%d err=%v", restoreAudit, err)
	}
}

func TestRedactLogTextMasksCredentials(t *testing.T) {
	in := "token=abc123 password=hunter2 confirm=清空并恢复 Authorization=Bearer123"
	got := redactLogText(in)
	for _, leaked := range []string{"abc123", "hunter2", "清空并恢复", "Bearer123"} {
		if strings.Contains(got, leaked) {
			t.Errorf("redactLogText leaked %q in %q", leaked, got)
		}
	}
	if !strings.Contains(got, "token=***") || !strings.Contains(got, "password=***") {
		t.Errorf("redactLogText=%q", got)
	}
}
