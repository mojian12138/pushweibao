package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"maintenance-reminder/internal/importexport"
)

// TestCentsOfAmountProperty checks the conversion between yuan amounts and
// the integer cents stored in the database. Every non-negative amount with at
// most two decimals in range must round-trip exactly, and amounts that money
// cannot represent must be refused rather than rounded silently.
func TestCentsOfAmountProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261216))
	for i := 0; i < 3000; i++ {
		cents := rng.Int63n(100_000_000_001) // 0 .. 1e11 cents
		amount := float64(cents) / 100
		got, err := centsOfAmount(amount)
		if err != nil {
			t.Fatalf("centsOfAmount(%v) error: %v", amount, err)
		}
		if got != cents {
			t.Fatalf("centsOfAmount(%v) = %d, want %d", amount, got, cents)
		}
	}
	// Boundary values: zero, one cent, the largest accepted amount.
	for _, cents := range []int64{0, 1, 9, 10, 99, 100, 101, 99999, 100000, 100_000_000_000} {
		got, err := centsOfAmount(float64(cents) / 100)
		if err != nil || got != cents {
			t.Errorf("boundary cents %d: got %d err %v", cents, got, err)
		}
	}
	// Refused values.
	for _, v := range []float64{-0.01, -1, -1e9, math.NaN(), math.Inf(1), math.Inf(-1), 0.001, 1.234, 12.345, 1e9 + 0.01, 1e13} {
		if got, err := centsOfAmount(v); err == nil {
			t.Errorf("centsOfAmount(%v) = %d, want an error", v, got)
		}
	}
}

// TestMaintenanceTotalIsExactSum checks that the total is computed from the
// cents of every visit, not by adding floats, and that validation normalizes
// the visits into sequence order while preserving the total.
func TestMaintenanceTotalIsExactSum(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 200; round++ {
		n := rng.Intn(maxMaintenanceCosts) + 1
		costs := make([]MaintenanceCost, n)
		var wantCents int64
		for i := range costs {
			cents := rng.Int63n(50_000_000)
			wantCents += cents
			costs[i] = MaintenanceCost{Amount: float64(cents) / 100, Seq: 77 + i, Note: " 备注 "}
		}
		total := maintenanceTotal(costs)
		if got := int64(math.Round(total * 100)); got != wantCents {
			t.Fatalf("maintenanceTotal cents = %d, want %d", got, wantCents)
		}
		if err := validateMaintenanceCosts(costs); err != nil {
			t.Fatalf("validateMaintenanceCosts: %v", err)
		}
		for i, c := range costs {
			if c.Seq != i+1 {
				t.Errorf("cost %d seq = %d, want %d", i, c.Seq, i+1)
			}
			if c.Note != "备注" {
				t.Errorf("cost %d note = %q, want trimmed", i, c.Note)
			}
		}
		if got := int64(math.Round(maintenanceTotal(costs) * 100)); got != wantCents {
			t.Fatalf("total after validation = %d, want %d", got, wantCents)
		}
	}
	// More than the limit is refused; a single bad visit rejects the list.
	tooMany := make([]MaintenanceCost, maxMaintenanceCosts+1)
	if err := validateMaintenanceCosts(tooMany); err == nil {
		t.Error("more than maxMaintenanceCosts was accepted")
	}
	if err := validateMaintenanceCosts([]MaintenanceCost{{Amount: 1.234}}); err == nil {
		t.Error("a three-decimal amount was accepted")
	}
}

func TestParseFlexibleDateProperty(t *testing.T) {
	layouts := []string{"2006-01-02", "2006/1/2", "2006-1-2", "2006/01/02"}
	rng := rand.New(rand.NewSource(42))
	start := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 500; i++ {
		d := start.AddDate(0, 0, rng.Intn(50000))
		want := d.Format("2006-01-02")
		for _, layout := range layouts {
			raw := d.Format(layout)
			got, err := parseFlexibleDate("  " + raw + " ")
			if err != nil {
				t.Fatalf("parseFlexibleDate(%q) error: %v", raw, err)
			}
			if got.Format("2006-01-02") != want {
				t.Fatalf("parseFlexibleDate(%q) = %s, want %s", raw, got.Format("2006-01-02"), want)
			}
		}
	}
	for _, raw := range []string{"", "abc", "2026-02-30", "2026-13-01", "2026-00-10", "2026/1", "2026.1.2", "2026-01-02T00:00:00", "26-1-1"} {
		if got, err := parseFlexibleDate(raw); err == nil {
			t.Errorf("parseFlexibleDate(%q) = %v, want an error", raw, got)
		}
	}
}

func FuzzParseFlexibleDate(f *testing.F) {
	for _, seed := range []string{"2026-01-02", "2026/1/2", "2026-2-29", "2026-02-30", "", " 2026-12-31 "} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		parsed, err := parseFlexibleDate(raw)
		if err != nil {
			return
		}
		if parsed.Hour() != 0 || parsed.Minute() != 0 || parsed.Second() != 0 || parsed.Nanosecond() != 0 {
			t.Fatalf("parsed time carries a clock: %v", parsed)
		}
		canonical := parsed.Format("2006-01-02")
		again, err := parseFlexibleDate(canonical)
		if err != nil {
			t.Fatalf("canonical %q is not accepted: %v", canonical, err)
		}
		if !again.Equal(parsed) {
			t.Fatalf("canonical round trip changed %v into %v", parsed, again)
		}
	})
}

func TestFlexIDUnmarshalJSONProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	values := []int64{0, 1, -1, math.MaxInt64, math.MinInt64}
	for i := 0; i < 300; i++ {
		values = append(values, rng.Int63()-(1<<62))
	}
	for _, want := range values {
		var fromNumber FlexID
		if err := json.Unmarshal([]byte(fmt.Sprintf("%d", want)), &fromNumber); err != nil {
			t.Fatalf("number %d: %v", want, err)
		}
		if int64(fromNumber) != want {
			t.Errorf("number %d decoded to %d", want, fromNumber)
		}
		var fromString FlexID
		if err := json.Unmarshal([]byte(fmt.Sprintf(`" %d "`, want)), &fromString); err != nil {
			t.Fatalf("string %d: %v", want, err)
		}
		if int64(fromString) != want {
			t.Errorf("string %d decoded to %d", want, fromString)
		}
	}
	for _, raw := range []string{`""`, `"   "`, `null`} {
		var got FlexID = 99
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got != 0 {
			t.Errorf("decoding %s: got %d err %v, want 0 nil", raw, got, err)
		}
	}
	for _, raw := range []string{`1.5`, `1.0`, `1e3`, `"1.5"`, `"abc"`, `true`, `[]`, `{}`, `9223372036854775808`, `"-9223372036854775809"`} {
		var got FlexID
		if err := json.Unmarshal([]byte(raw), &got); err == nil {
			t.Errorf("decoding %s should have failed, got %d", raw, got)
		}
	}
}

func FuzzFlexIDUnmarshalJSON(f *testing.F) {
	for _, seed := range []string{`0`, `12`, `"34"`, `""`, `null`, `1.5`, `"abc"`, `-7`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var id FlexID
		if err := json.Unmarshal(raw, &id); err != nil {
			return
		}
		encoded, err := json.Marshal(id)
		if err != nil {
			t.Fatalf("marshal decoded id: %v", err)
		}
		var again FlexID
		if err := json.Unmarshal(encoded, &again); err != nil {
			t.Fatalf("decode %s: %v", encoded, err)
		}
		if again != id {
			t.Fatalf("round trip changed %d into %d", id, again)
		}
	})
}

func TestValidateDeviceProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(101))
	for round := 0; round < 300; round++ {
		start := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, rng.Intn(20000))
		end := start.AddDate(0, 0, rng.Intn(3650))
		d := Device{
			ProjectID:        FlexID(rng.Intn(50)),
			ProjectName:      "  项目名  ",
			Vendor:           "  H3C  ",
			Model:            "  S5130  ",
			Serial:           "  SN-001  ",
			Start:            " " + start.Format([]string{"2006-01-02", "2006/1/2", "2006-1-2", "2006/01/02"}[rng.Intn(4)]) + " ",
			End:              " " + end.Format([]string{"2006-01-02", "2006/1/2", "2006-1-2", "2006/01/02"}[rng.Intn(4)]) + " ",
			Status:           []string{"", " active ", "renewed", "retired", "  "}[rng.Intn(5)],
			Owner:            "  张工  ",
			ContractNo:       "  HT-1  ",
			Notes:            "  备注  ",
			MaintenanceCosts: []MaintenanceCost{{Amount: 800, Note: " a "}, {Amount: 1200.5, Note: " b "}},
		}
		if err := validateDevice(&d); err != nil {
			t.Fatalf("round %d: validateDevice: %v", round, err)
		}
		if d.Vendor != "H3C" || d.Model != "S5130" || d.Serial != "SN-001" || d.Owner != "张工" || d.ContractNo != "HT-1" || d.Notes != "备注" || d.ProjectName != "项目名" {
			t.Fatalf("round %d: fields not trimmed: %+v", round, d)
		}
		if d.Start != start.Format("2006-01-02") || d.End != end.Format("2006-01-02") {
			t.Fatalf("round %d: dates = %q %q", round, d.Start, d.End)
		}
		if d.Status != "active" && d.Status != "renewed" && d.Status != "retired" {
			t.Fatalf("round %d: status = %q", round, d.Status)
		}
		if d.Status == "" {
			t.Fatal("blank status was not defaulted")
		}
		if d.MaintenanceTotal != 2000.5 {
			t.Fatalf("round %d: total = %v", round, d.MaintenanceTotal)
		}
	}
	base := Device{Vendor: "H3C", Model: "S5130", Serial: "SN-1", Start: "2026-01-01", End: "2026-12-31"}
	bad := []struct {
		name string
		edit func(*Device)
	}{
		{"missing vendor", func(d *Device) { d.Vendor = "   " }},
		{"missing model", func(d *Device) { d.Model = "" }},
		{"missing serial", func(d *Device) { d.Serial = " \t " }},
		{"end before start", func(d *Device) { d.End = "2025-12-31" }},
		{"bad start", func(d *Device) { d.Start = "2026-02-30" }},
		{"bad end", func(d *Device) { d.End = "not-a-date" }},
		{"bad status", func(d *Device) { d.Status = "deleted" }},
		{"negative project", func(d *Device) { d.ProjectID = -1 }},
		{"bad cost", func(d *Device) { d.MaintenanceCosts = []MaintenanceCost{{Amount: -1}} }},
	}
	for _, tc := range bad {
		d := base
		tc.edit(&d)
		if err := validateDevice(&d); err == nil {
			t.Errorf("%s: validateDevice accepted %+v", tc.name, d)
		}
	}
}

func TestParseImportCostsAndAmountProperty(t *testing.T) {
	values := map[string]string{
		"第10次维保费用":  "1,000",
		"第2次维保金额":   " 200 ",
		"第 1 次维保金额": "¥100",
		"第3次维保费用":   "300.50元",
		"厂商":        "H3C",
	}
	costs, err := parseImportCosts(values)
	if err != nil {
		t.Fatalf("parseImportCosts: %v", err)
	}
	if len(costs) != 4 {
		t.Fatalf("got %d costs, want 4: %+v", len(costs), costs)
	}
	wantSeq := []int{1, 2, 3, 10}
	wantAmount := []float64{100, 200, 300.5, 1000}
	for i, c := range costs {
		if c.Seq != wantSeq[i] || c.Amount != wantAmount[i] {
			t.Errorf("cost %d = %+v, want seq %d amount %v", i, c, wantSeq[i], wantAmount[i])
		}
	}
	// Two columns with the same number must sort deterministically, not by
	// the random map iteration order.
	dup := map[string]string{"第1次维保费用": "100", "第1次维保金额": "200"}
	first, err := parseImportCosts(dup)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		again, err := parseImportCosts(dup)
		if err != nil {
			t.Fatal(err)
		}
		if len(again) != len(first) {
			t.Fatalf("length changed: %v vs %v", again, first)
		}
		for j := range first {
			if again[j] != first[j] {
				t.Fatalf("order changed between calls: %v vs %v", again, first)
			}
		}
	}
	for _, bad := range []string{"abc", "-1", "NaN", "Inf", "+Inf", "-Infinity"} {
		if got, err := parseImportAmount(bad); err == nil {
			t.Errorf("parseImportAmount(%q) = %v, want error", bad, got)
		}
	}
	for _, ok := range []string{"", "  ", "0", "800", "¥1,200.50 元", "0.01"} {
		got, err := parseImportAmount(ok)
		if err != nil {
			t.Errorf("parseImportAmount(%q) error: %v", ok, err)
		}
		if got < 0 {
			t.Errorf("parseImportAmount(%q) negative: %v", ok, got)
		}
	}
}

func TestPreviewValidatesItemTemplate(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/preview/strategy", map[string]any{
		"kind": "monthly", "mode": "sample", "content": "{{month}} 共 {{count}} 台",
		"item": "{{nope}}", "format": "markdown",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("invalid item marker status = %d, want 400: %v", status, out)
	}
}

func TestImportMergesRepeatedProjectRows(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	payload := buildDeviceWorkbook(t, []map[string]string{
		{"项目": "合并项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-M1", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "客户名称": "客户甲", "项目负责人": "李工"},
		{"项目": "合并项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-M2", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "客户联系人": "王主任", "客户名称": ""},
		{"项目": "合并项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-M3", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "客户名称": "客户乙", "代理/集成商公司": "XX集成"},
		{"项目": "合并项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-M4", "维保开始": "2026-01-01", "维保结束": "2026-12-31", "项目合同号": "PHT-9", "客户联系人": ""},
	})
	status, out := postDeviceWorkbook(t, server, cookie, csrf, "/api/devices/import", "merge.xlsx", payload)
	if status != http.StatusOK {
		t.Fatalf("import status = %d: %v", status, out)
	}
	if imported := int(out["data"].(map[string]any)["imported"].(float64)); imported != 4 {
		t.Fatalf("imported = %d, want 4: %v", imported, out)
	}
	var names int
	if err := database.QueryRow(`SELECT COUNT(*) FROM projects WHERE name='合并项目'`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if names != 1 {
		t.Fatalf("project rows = %d, want 1", names)
	}
	var customer, contact, owner, company, contract string
	if err := database.QueryRow(`SELECT customer,contact,owner,partner_company,contract_no FROM projects WHERE name='合并项目'`).Scan(&customer, &contact, &owner, &company, &contract); err != nil {
		t.Fatal(err)
	}
	if customer != "客户甲" || contact != "王主任" || owner != "李工" || company != "XX集成" || contract != "PHT-9" {
		t.Errorf("merged project = %q %q %q %q %q", customer, contact, owner, company, contract)
	}
	warnings := out["data"].(map[string]any)["warnings"].([]any)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one conflict for 客户名称", warnings)
	}
	warning := warnings[0].(map[string]any)
	if int(warning["row"].(float64)) != 4 || !strings.Contains(warning["message"].(string), "客户名称") || !strings.Contains(warning["message"].(string), "未覆盖") {
		t.Errorf("warning = %v, want row 4 conflict on 客户名称", warning)
	}
	var withProject int
	if err := database.QueryRow(`SELECT COUNT(*) FROM devices WHERE project_id=(SELECT id FROM projects WHERE name='合并项目')`).Scan(&withProject); err != nil {
		t.Fatal(err)
	}
	if withProject != 4 {
		t.Errorf("devices under merged project = %d, want 4", withProject)
	}
}

func TestImportExistingProjectOnlyFillsBlankFieldsAndWarns(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/projects", map[string]any{
		"name": "已有项目", "customer": "原客户", "owner": "李工", "contract_no": "PHT-OLD",
	})
	if status != http.StatusCreated {
		t.Fatalf("create project status = %d: %v", status, out)
	}
	payload := buildDeviceWorkbook(t, []map[string]string{
		{"项目": "已有项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-EX-1", "维保开始": "2026-01-01", "维保结束": "2026-12-31",
			"客户名称": "表客户", "项目负责人": "表负责人", "客户联系人": "王主任", "代理/集成商公司": "新公司"},
		{"项目": "已有项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-EX-2", "维保开始": "2026-01-01", "维保结束": "2026-12-31",
			"客户名称": "表客户", "客户联系方式": "13900000009"},
		{"项目": "已有项目", "厂商": "H3C", "型号": "S5130", "SN": "SN-EX-3", "维保开始": "2026-01-01", "维保结束": "2026-12-31"},
	})
	status, out = postDeviceWorkbook(t, server, cookie, csrf, "/api/devices/import", "existing.xlsx", payload)
	if status != http.StatusOK {
		t.Fatalf("import status = %d: %v", status, out)
	}
	result := out["data"].(map[string]any)
	if imported := int(result["imported"].(float64)); imported != 3 {
		t.Fatalf("imported = %d, want 3: %v", imported, result)
	}
	warnings, ok := result["warnings"].([]any)
	if !ok || len(warnings) != 3 {
		t.Fatalf("warnings = %v, want 3 conflicts", result["warnings"])
	}
	warningRows := []int{}
	for _, raw := range warnings {
		w := raw.(map[string]any)
		warningRows = append(warningRows, int(w["row"].(float64)))
		msg := w["message"].(string)
		if !strings.Contains(msg, "未覆盖") || !strings.Contains(msg, "已有项目") {
			t.Errorf("warning message = %q", msg)
		}
	}
	if warningRows[0] != 2 || warningRows[1] != 2 || warningRows[2] != 3 {
		t.Errorf("warning rows = %v, want [2 2 3]", warningRows)
	}
	var customer, contact, customerPhone, owner, contract, company string
	if err := database.QueryRow(`SELECT customer,contact,customer_phone,owner,contract_no,partner_company FROM projects WHERE name='已有项目'`).
		Scan(&customer, &contact, &customerPhone, &owner, &contract, &company); err != nil {
		t.Fatal(err)
	}
	if customer != "原客户" || contact != "王主任" || customerPhone != "13900000009" || owner != "李工" || contract != "PHT-OLD" || company != "新公司" {
		t.Errorf("project after safe import = %q %q %q %q %q %q", customer, contact, customerPhone, owner, contract, company)
	}
	var projectCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM projects WHERE name='已有项目'`).Scan(&projectCount); err != nil {
		t.Fatal(err)
	}
	if projectCount != 1 {
		t.Errorf("project rows = %d, want 1", projectCount)
	}
}

func buildDeviceWorkbook(t *testing.T, rows []map[string]string) []byte {
	t.Helper()
	book := excelize.NewFile()
	defer book.Close()
	for i, header := range importexport.DeviceColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := book.SetCellValue("Sheet1", cell, header); err != nil {
			t.Fatal(err)
		}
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
	return buf.Bytes()
}

func FuzzParseBackup(f *testing.F) {
	valid := `{"meta":{"format":"` + backupFormat + `","version":1},"data":{"projects":[]}}`
	for _, seed := range []string{"", "{}", "null", "[]", valid, `{"meta":{"format":"x","version":1},"data":{}}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		bundle, err := parseBackup(bytes.NewReader(raw))
		if err != nil {
			return
		}
		if bundle == nil {
			t.Fatal("accepted backup with nil bundle")
		}
		if bundle.Meta.Format != backupFormat {
			t.Fatalf("accepted wrong format %q", bundle.Meta.Format)
		}
	})
}
