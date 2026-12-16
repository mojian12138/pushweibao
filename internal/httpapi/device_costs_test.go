package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"maintenance-reminder/internal/importexport"
)

func TestDeviceMaintenanceCostsAndStandaloneProject(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_name":      "",
		"vendor":            "浪潮",
		"model":             "NF5280M6",
		"serial_number":     "SN-SOLO-1",
		"maintenance_start": "2026-01-01",
		"maintenance_end":   "2027-01-01",
		"status":            "active",
		"maintenance_costs": []map[string]any{{"amount": 800}, {"amount": 1200.5}, {"amount": 99.99}},
		"strategy_override": 0,
	})
	if status != http.StatusCreated || out["ok"] != true {
		t.Fatalf("create standalone device status=%d out=%v", status, out)
	}
	data := out["data"].(map[string]any)
	id := int64(data["id"].(float64))
	if pid, _ := data["project_id"].(float64); pid != 0 {
		t.Errorf("project_id = %v, want 0", data["project_id"])
	}
	if p, ok := data["project"]; ok && p != "" {
		t.Errorf("standalone device project = %v, want empty", p)
	}
	costs := data["maintenance_costs"].([]any)
	if len(costs) != 3 {
		t.Fatalf("costs = %v, want 3 rows", costs)
	}
	for i, raw := range costs {
		row := raw.(map[string]any)
		if int(row["seq"].(float64)) != i+1 {
			t.Errorf("cost %d seq = %v", i, row["seq"])
		}
	}
	if total := data["maintenance_total"].(float64); math.Abs(total-2100.49) > 1e-9 {
		t.Errorf("maintenance_total = %v, want 2100.49", total)
	}

	// The standalone filter finds it, and the detail endpoint carries the
	// same rows.
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/devices?project_id=none", nil)
	if status != http.StatusOK {
		t.Fatalf("list standalone status=%d out=%v", status, out)
	}
	list := out["data"].([]any)
	if len(list) != 1 {
		t.Fatalf("standalone list len=%d, want 1", len(list))
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/devices/"+strconv.FormatInt(id, 10), nil)
	if status != http.StatusOK {
		t.Fatalf("get device status=%d out=%v", status, out)
	}
	if got := out["data"].(map[string]any)["maintenance_total"].(float64); math.Abs(got-2100.49) > 1e-9 {
		t.Errorf("detail total = %v", got)
	}

	// A test-push preview of a standalone device shows 单采 as its project
	// instead of dropping the device.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/preview/device/"+strconv.FormatInt(id, 10), map[string]any{
		"content": "项目：{{project}}｜型号：{{model}}｜SN：{{sn}}",
	})
	if status != http.StatusOK {
		t.Fatalf("preview status=%d out=%v", status, out)
	}
	content := out["data"].(map[string]any)["content"].(string)
	if !strings.Contains(content, "项目：单采") || !strings.Contains(content, "NF5280M6") {
		t.Errorf("standalone preview = %q", content)
	}

	// Updating the device without mentioning amounts keeps them.
	base := map[string]any{
		"project_id":        0,
		"project_name":      "",
		"vendor":            "浪潮",
		"model":             "NF5280M6",
		"serial_number":     "SN-SOLO-1",
		"maintenance_start": "2026-01-01",
		"maintenance_end":   "2027-01-01",
		"status":            "renewed",
		"owner":             "李工",
		"contract_no":       "DD-1",
		"strategy_override": 0,
	}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/devices/"+strconv.FormatInt(id, 10), base)
	if status != http.StatusOK {
		t.Fatalf("update without costs status=%d out=%v", status, out)
	}
	updated := out["data"].(map[string]any)
	if len(updated["maintenance_costs"].([]any)) != 3 || math.Abs(updated["maintenance_total"].(float64)-2100.49) > 1e-9 {
		t.Errorf("update without costs dropped amounts: %v", updated)
	}

	// Too many decimals are refused and leave the stored rows as they were.
	bad := map[string]any{}
	for k, v := range base {
		bad[k] = v
	}
	bad["maintenance_costs"] = []map[string]any{{"amount": 1.234}}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/devices/"+strconv.FormatInt(id, 10), bad)
	if status != http.StatusBadRequest {
		t.Fatalf("three-decimal amount status=%d out=%v, want 400", status, out)
	}
	var stored int
	if err := database.QueryRow(`SELECT COUNT(*) FROM device_maintenance_costs WHERE device_id=?`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 3 {
		t.Errorf("rejected update changed stored costs to %d", stored)
	}

	// An explicit empty list clears the amounts.
	clear := map[string]any{}
	for k, v := range base {
		clear[k] = v
	}
	clear["maintenance_costs"] = []map[string]any{}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/devices/"+strconv.FormatInt(id, 10), clear)
	if status != http.StatusOK {
		t.Fatalf("clear costs status=%d out=%v", status, out)
	}
	cleared := out["data"].(map[string]any)
	if len(cleared["maintenance_costs"].([]any)) != 0 || cleared["maintenance_total"].(float64) != 0 {
		t.Errorf("clearing costs failed: %v", cleared)
	}

	// The same serial number is refused for a second standalone device.
	dup := map[string]any{
		"vendor": "浪潮", "model": "NF5280M6", "serial_number": "SN-SOLO-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2027-01-01",
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", dup)
	if status != http.StatusBadRequest {
		t.Fatalf("duplicate standalone SN status=%d out=%v, want 400", status, out)
	}

	// A named project is created on demand and can hold the same SN.
	named := map[string]any{
		"project_name": "自动建立项目", "vendor": "华为", "model": "S5720", "serial_number": "SN-SOLO-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2027-01-01",
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", named)
	if status != http.StatusCreated {
		t.Fatalf("named project device status=%d out=%v", status, out)
	}
	namedData := out["data"].(map[string]any)
	if namedData["project"] != "自动建立项目" || namedData["project_id"].(float64) == 0 {
		t.Errorf("named project was not resolved: %v", namedData)
	}
}

func TestDeviceImportCostsAndStandalone(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	book := excelize.NewFile()
	defer book.Close()
	for i, header := range importexport.DeviceColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := book.SetCellValue("Sheet1", cell, header); err != nil {
			t.Fatal(err)
		}
	}
	rows := []map[string]string{
		{"厂商": "浪潮", "型号": "NF5280M6", "SN": "SN-IMPORT-1", "维保开始": "2026/6/11", "维保结束": "2027/6/10", "负责人": "李工", "合同号": "DD-1", "备注": "单采设备", "第1次维保金额": "600", "第2次维保金额": "¥900.50"},
		{"项目": "导入项目A", "厂商": "华为", "型号": "S5720", "SN": "SN-IMPORT-2", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "状态": "维保中", "负责人": "张工", "合同号": "HT-1",
			"客户名称": "客户A", "客户联系人": "王主任", "客户联系方式": "13800000001", "项目负责人": "李工", "项目合同号": "PHT-1",
			"代理/集成商类型": "集成商", "代理/集成商公司": "XX系统集成", "代理/集成商联系人": "赵经理", "代理/集成商联系方式": "13900000001", "项目备注": "项目备注A",
			"第1次维保金额": "1,200"},
		{"厂商": "H3C", "型号": "S5130", "SN": "SN-IMPORT-3", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "状态": "错误状态"},
		{"厂商": "H3C", "型号": "S5130", "SN": "SN-IMPORT-4", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "客户名称": "孤客户"},
	}
	for r, row := range rows {
		for c, header := range importexport.DeviceColumns {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+2)
			if err := book.SetCellValue("Sheet1", cell, row[header]); err != nil {
				t.Fatal(err)
			}
		}
	}
	var buf bytes.Buffer
	if err := book.Write(&buf); err != nil {
		t.Fatal(err)
	}

	status, out := postDeviceWorkbook(t, server, cookie, csrf, "/api/devices/import", "devices.xlsx", buf.Bytes())
	if status != http.StatusOK {
		t.Fatalf("import status=%d out=%v", status, out)
	}
	result := out["data"].(map[string]any)
	if result["imported"].(float64) != 2 {
		t.Fatalf("imported = %v, want 2 (out=%v)", result["imported"], result)
	}
	importErrors := result["errors"].([]any)
	if len(importErrors) != 2 {
		t.Fatalf("import errors = %v, want two row errors", importErrors)
	}
	errorByRow := map[int]string{}
	for _, raw := range importErrors {
		rowErr := raw.(map[string]any)
		errorByRow[int(rowErr["row"].(float64))] = rowErr["message"].(string)
	}
	if !strings.Contains(errorByRow[4], "状态") {
		t.Errorf("row 4 error = %q, want status error", errorByRow[4])
	}
	if !strings.Contains(errorByRow[5], "项目名称") {
		t.Errorf("row 5 error = %q, want project-name error", errorByRow[5])
	}

	var projectID sql.NullInt64
	if err := database.QueryRow(`SELECT project_id FROM devices WHERE serial_number='SN-IMPORT-1'`).Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	if projectID.Valid {
		t.Errorf("standalone imported device got project_id %d", projectID.Int64)
	}
	var rejected int
	if err := database.QueryRow(`SELECT COUNT(*) FROM devices WHERE serial_number='SN-IMPORT-4'`).Scan(&rejected); err != nil {
		t.Fatal(err)
	}
	if rejected != 0 {
		t.Errorf("device with project details but no project name was imported")
	}
	var soloDeviceID int64
	if err := database.QueryRow(`SELECT id FROM devices WHERE serial_number='SN-IMPORT-1'`).Scan(&soloDeviceID); err != nil {
		t.Fatal(err)
	}
	costRows, err := database.Query(`SELECT seq,amount_cents FROM device_maintenance_costs WHERE device_id=? ORDER BY seq`, soloDeviceID)
	if err != nil {
		t.Fatal(err)
	}
	var seqs, cents []int64
	for costRows.Next() {
		var seq, amount int64
		if err = costRows.Scan(&seq, &amount); err != nil {
			costRows.Close()
			t.Fatal(err)
		}
		seqs = append(seqs, seq)
		cents = append(cents, amount)
	}
	costRows.Close()
	if len(cents) != 2 || seqs[0] != 1 || seqs[1] != 2 || cents[0] != 60000 || cents[1] != 90050 {
		t.Errorf("imported standalone costs = seq %v cents %v", seqs, cents)
	}

	var projectName string
	if err := database.QueryRow(`SELECT p.name FROM devices d JOIN projects p ON p.id=d.project_id WHERE d.serial_number='SN-IMPORT-2'`).Scan(&projectName); err != nil {
		t.Fatal(err)
	}
	if projectName != "导入项目A" {
		t.Errorf("project name = %q, want 导入项目A", projectName)
	}
	var secondTotal int64
	if err := database.QueryRow(`SELECT amount_cents FROM device_maintenance_costs WHERE device_id=(SELECT id FROM devices WHERE serial_number='SN-IMPORT-2')`).Scan(&secondTotal); err != nil {
		t.Fatal(err)
	}
	if secondTotal != 120000 {
		t.Errorf("second device amount = %d, want 120000", secondTotal)
	}
	var customer, contact, customerPhone, owner, projectContract, partnerType, partnerCompany, partnerContact, partnerPhone, notes string
	if err := database.QueryRow(`SELECT customer,contact,customer_phone,owner,contract_no,partner_type,partner_company,partner_contact,partner_phone,notes FROM projects WHERE name='导入项目A'`).
		Scan(&customer, &contact, &customerPhone, &owner, &projectContract, &partnerType, &partnerCompany, &partnerContact, &partnerPhone, &notes); err != nil {
		t.Fatal(err)
	}
	if customer != "客户A" || contact != "王主任" || customerPhone != "13800000001" || owner != "李工" || projectContract != "PHT-1" ||
		partnerType != "集成商" || partnerCompany != "XX系统集成" || partnerContact != "赵经理" || partnerPhone != "13900000001" || notes != "项目备注A" {
		t.Errorf("imported project details = %q %q %q %q %q %q %q %q %q %q", customer, contact, customerPhone, owner, projectContract, partnerType, partnerCompany, partnerContact, partnerPhone, notes)
	}
}

func TestBackupRoundTripKeepsMaintenanceCosts(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_name": "备份金额项目", "vendor": "华为", "model": "S5720", "serial_number": "SN-BACKUP-COST",
		"maintenance_start": "2026-01-01", "maintenance_end": "2026-12-31",
		"maintenance_costs": []map[string]any{{"amount": 1000}, {"amount": 1000.5}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create device status=%d out=%v", status, out)
	}
	doc, raw := fetchBackup(t, server, cookie, csrf)
	if doc.Meta.Counts["device_maintenance_costs"] != 2 || len(doc.Data["device_maintenance_costs"]) != 2 {
		t.Fatalf("backup costs count=%v rows=%d", doc.Meta.Counts["device_maintenance_costs"], len(doc.Data["device_maintenance_costs"]))
	}
	if _, err := database.Exec(`DELETE FROM devices`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM device_maintenance_costs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("deleting devices left %d cost rows", count)
	}
	status, out = postBackup(t, server, cookie, csrf, "backup.json", raw, "replace")
	if status != http.StatusOK {
		t.Fatalf("restore status=%d out=%v", status, out)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM device_maintenance_costs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("restored cost rows = %d, want 2", count)
	}
	var total int64
	if err := database.QueryRow(`SELECT SUM(amount_cents) FROM device_maintenance_costs WHERE device_id=(SELECT id FROM devices WHERE serial_number='SN-BACKUP-COST')`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 200050 {
		t.Errorf("restored total cents = %d, want 200050", total)
	}
	// An older backup without the amounts table still restores.
	old := `{"meta":{"format":"` + backupFormat + `","version":1,"created_at":"2026-01-01T00:00:00+08:00","created_by":"boss","tables":[],"counts":{}},` +
		`"data":{"projects":[{"id":200,"name":"旧备份项目","customer":"","contact":"","notes":"","contract_no":"","owner":""}]}}`
	status, out = postBackup(t, server, cookie, csrf, "old.json", []byte(old), "replace")
	if status != http.StatusOK {
		t.Fatalf("restore old backup status=%d out=%v", status, out)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM device_maintenance_costs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("old backup left %d cost rows", count)
	}
}

func postDeviceWorkbook(t *testing.T, server *httptest.Server, cookie *http.Cookie, csrf, path, name string, data []byte) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+path, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}
