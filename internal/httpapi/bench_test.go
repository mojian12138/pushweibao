package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/config"
	"maintenance-reminder/internal/db"
	"maintenance-reminder/internal/importexport"
)

type benchEnv struct {
	handler http.Handler
	db      *sql.DB
	cookie  *http.Cookie
	csrf    string
}

// emptyResponseWriter discards the response body while keeping the handler
// path identical to a real request. The JSON encoding cost stays in the
// measurement; only the network and buffer allocation are left out.
type emptyResponseWriter struct {
	header http.Header
	status int
}

func (w *emptyResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}
func (w *emptyResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *emptyResponseWriter) WriteHeader(status int)      { w.status = status }

func newBenchEnv(b *testing.B, devices int) *benchEnv {
	b.Helper()
	database, err := db.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	b.Cleanup(func() { database.Close() })
	hash, err := auth.HashPassword("BenchSecret12345")
	if err != nil {
		b.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,active) VALUES('admin',?,'admin',0,1)`, hash); err != nil {
		b.Fatal(err)
	}
	const sessionToken = "bench-session-token"
	const csrf = "bench-csrf-token"
	expires := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	if _, err = database.Exec(`INSERT INTO sessions(token_hash,user_id,csrf_token,expires_at) VALUES(?,1,?,?)`, auth.TokenHash(sessionToken), csrf, expires); err != nil {
		b.Fatal(err)
	}
	cfg := config.Config{Timezone: "Asia/Shanghai"}
	cfg.HTTP.SessionHours = 24
	srv := New(database, "", cfg)

	// Seed data in one transaction so setup does not dominate the benchmark.
	tx, err := database.Begin()
	if err != nil {
		b.Fatal(err)
	}
	today := time.Now().In(time.FixedZone("CST", 8*3600))
	const projects = 20
	projectIDs := make([]int64, projects)
	for i := 0; i < projects; i++ {
		res, e := tx.Exec(`INSERT INTO projects(name,customer,contact,customer_phone,notes,contract_no,owner,partner_type,partner_company,partner_contact,partner_phone) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("项目-%02d", i), fmt.Sprintf("客户-%02d", i), "王主任", "13800000000", "项目备注", fmt.Sprintf("PHT-%03d", i), "李工", "集成商", "XX集成", "赵经理", "13900000000")
		if e != nil {
			b.Fatal(e)
		}
		projectIDs[i], _ = res.LastInsertId()
	}
	for i := 0; i < devices; i++ {
		pid := projectIDs[i%projects]
		end := today.AddDate(0, 0, (i%180)-30).Format("2006-01-02")
		start := today.AddDate(-1, 0, 0).Format("2006-01-02")
		status := "active"
		if i%10 == 0 {
			status = "renewed"
		}
		res, e := tx.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes,owner,contract_no,strategy_override) VALUES(?,?,?,?,?,?,?,?,?,?,0)`,
			pid, []string{"H3C", "华为", "思科", "浪潮"}[i%4], fmt.Sprintf("Model-%03d", i%25), fmt.Sprintf("SN-%08d", i), start, end, status, "设备备注", "张工", fmt.Sprintf("HT-%05d", i))
		if e != nil {
			b.Fatal(e)
		}
		deviceID, _ := res.LastInsertId()
		if i%2 == 0 {
			if _, e = tx.Exec(`INSERT INTO device_maintenance_costs(device_id,seq,amount_cents,note) VALUES(?,?,?,?),(?,?,?,?)`,
				deviceID, 1, int64(80000+i), "首次维保", deviceID, 2, int64(120050+i), ""); e != nil {
				b.Fatal(e)
			}
		}
	}
	// A few extra strategies bound to the grouped template exercise the
	// preview render done by the strategy list.
	for i := 0; i < 8; i++ {
		kind := "milestone"
		if i%2 == 1 {
			kind = "monthly"
		}
		if _, err = tx.Exec(`INSERT INTO strategies(name,type,enabled,sort_order,offsets,monthly_day,horizon_days,cycle_threshold,cycle_interval,recipients,format,cron_expr,template_id) VALUES(?,?,1,?,?,?,?,?,?,?,?,?,1)`,
			fmt.Sprintf("基准策略-%02d", i), kind, 100+i*10, "[90,60,30,7,0]", 1, 90, 30, 7, `["admin"]`, "markdown", ""); err != nil {
			b.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return &benchEnv{
		handler: srv.Handler(),
		db:      database,
		cookie:  &http.Cookie{Name: "maintenance_session", Value: sessionToken},
		csrf:    csrf,
	}
}

func (e *benchEnv) serve(method, path string, body []byte, contentType string) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, "http://bench.local"+path, reader)
	if err != nil {
		panic(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	req.AddCookie(e.cookie)
	w := &emptyResponseWriter{}
	e.handler.ServeHTTP(w, req)
	if w.status >= 400 {
		panic(fmt.Sprintf("%s %s returned %d", method, path, w.status))
	}
}

func BenchmarkListDevices1000(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/devices", nil, "")
	}
}

func BenchmarkListDevicesSearch1000(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/devices?q=Model-01", nil, "")
	}
}

func BenchmarkListDevicesProjectFilter1000(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/devices?project_id=1", nil, "")
	}
}

func BenchmarkDashboard1000(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/dashboard", nil, "")
	}
}

func BenchmarkListProjects(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/projects", nil, "")
	}
}

func BenchmarkListStrategies(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/strategies", nil, "")
	}
}

func BenchmarkBackupExport(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodGet, "/api/backup", nil, "")
	}
}

func BenchmarkCreateDevice(b *testing.B) {
	env := newBenchEnv(b, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		payload := fmt.Sprintf(`{"project_name":"项目-00","vendor":"H3C","model":"S5130","serial_number":"SN-NEW-%08d","maintenance_start":"2026-01-01","maintenance_end":"2027-01-01","status":"active","maintenance_costs":[{"amount":800},{"amount":1200.5}],"project_info":{"customer":"客户-00"}}`, i)
		env.serve(http.MethodPost, "/api/devices", []byte(payload), "application/json")
	}
}

func BenchmarkUpdateDevice(b *testing.B) {
	env := newBenchEnv(b, 1000)
	payload := []byte(`{"project_id":1,"vendor":"H3C","model":"S5130","serial_number":"SN-00000000","maintenance_start":"2026-01-01","maintenance_end":"2027-01-01","status":"active","notes":"备注","owner":"张工","contract_no":"HT-1","maintenance_costs":[{"amount":800},{"amount":1200.5}],"project_info":{"customer":"客户-00","contact":"王主任"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodPut, "/api/devices/1", payload, "application/json")
	}
}

func benchImportWorkbook(b *testing.B, rows int) []byte {
	b.Helper()
	f := excelize.NewFile()
	defer f.Close()
	for i, column := range importexport.DeviceColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue("Sheet1", cell, column)
	}
	for r := 0; r < rows; r++ {
		row := r + 2
		values := map[string]string{
			"项目": fmt.Sprintf("项目-%02d", r%20), "厂商": "H3C", "型号": "S5130",
			"SN": fmt.Sprintf("SN-IMP-%06d", r), "维保开始": "2026-01-01", "维保结束": "2027-01-01",
			"状态": "维保中", "负责人": "张工", "合同号": "HT-IMP", "备注": "导入备注",
			"客户名称": fmt.Sprintf("客户-%02d", r%20), "客户联系人": "王主任", "客户联系方式": "13800000000",
			"项目负责人": "李工", "项目合同号": "PHT-IMP", "代理/集成商类型": "集成商",
			"代理/集成商公司": "XX集成", "代理/集成商联系人": "赵经理", "代理/集成商联系方式": "13900000000",
			"项目备注": "项目备注", "第1次维保金额": "800", "第2次维保金额": "1200.50",
		}
		for i, column := range importexport.DeviceColumns {
			if value, ok := values[column]; ok {
				cell, _ := excelize.CoordinatesToCellName(i+1, row)
				_ = f.SetCellValue("Sheet1", cell, value)
			}
		}
	}
	var wb bytes.Buffer
	if err := f.Write(&wb); err != nil {
		b.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "devices.xlsx")
	if err != nil {
		b.Fatal(err)
	}
	if _, err = part.Write(wb.Bytes()); err != nil {
		b.Fatal(err)
	}
	if err = mw.Close(); err != nil {
		b.Fatal(err)
	}
	// Prepend nothing: the caller needs the boundary too.
	return append([]byte(mw.FormDataContentType()+"\n"), body.Bytes()...)
}

func BenchmarkImportDevices200(b *testing.B) {
	env := newBenchEnv(b, 0)
	packed := benchImportWorkbook(b, 200)
	nl := bytes.IndexByte(packed, '\n')
	contentType, body := string(packed[:nl]), packed[nl+1:]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Import appends rows, so clear them outside the timed section to
		// keep every iteration importing the same 200 new devices.
		b.StopTimer()
		if _, err := env.db.Exec(`DELETE FROM devices`); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		env.serve(http.MethodPost, "/api/devices/import", body, contentType)
	}
}

func BenchmarkPreviewStrategySample(b *testing.B) {
	env := newBenchEnv(b, 100)
	body := []byte(`{"kind":"monthly","mode":"sample","title":"【月度维保汇总】{{month}}","content":"## 📅 {{month}} 维保到期汇总\n\n本月共有 **{{count}}** 台设备即将到期。\n\n{{upcoming_section}}\n\n{{expired_section}}\n\n> 请及时核对设备状态，安排续保。","format":"markdown"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env.serve(http.MethodPost, "/api/preview/strategy", body, "application/json")
	}
}

var _ = json.Marshal
var _ = strings.Contains
var _ = httptest.NewRecorder
