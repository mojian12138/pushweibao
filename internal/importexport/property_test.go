package importexport

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestNormalizeHeaderProperty(t *testing.T) {
	for _, column := range append(append([]string{}, DeviceColumns...), ProjectColumns...) {
		for _, raw := range []string{column, " " + column + " ", "★ " + column, " ★☆* " + column + " ", "***" + column + "***"} {
			if got := normalizeHeader(raw); got != column {
				t.Errorf("normalizeHeader(%q) = %q, want %q", raw, got, column)
			}
		}
	}
	// Whitespace after the stars is part of the template decoration too.
	for _, raw := range []string{"", "   ", "★★", "  ★  A  "} {
		got := normalizeHeader(raw)
		if again := normalizeHeader(got); again != got {
			t.Errorf("normalizeHeader not idempotent for %q: %q then %q", raw, got, again)
		}
	}
}

func FuzzNormalizeHeader(f *testing.F) {
	for _, seed := range []string{" 厂商 ", "★ 厂商", "***SN***", "", "★☆* 型号", "0*0"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got := normalizeHeader(raw)
		if strings.TrimSpace(got) != got {
			t.Fatalf("normalizeHeader(%q) = %q still has outer spaces", raw, got)
		}
		if trimmed := strings.Trim(got, "★☆*"); trimmed != "" || got != "" {
			// Only leading/trailing marks are template decoration; marks
			// inside a name must survive and must not be stripped by the
			// next pass either.
			if strings.TrimSpace(strings.Trim(got, "★☆*")) != got {
				t.Fatalf("normalizeHeader(%q) = %q still has outer marks", raw, got)
			}
		}
		if again := normalizeHeader(got); again != got {
			t.Fatalf("normalizeHeader not idempotent: %q -> %q -> %q", raw, got, again)
		}
	})
}

func TestReadXLSXHeaderDetectionAndTrimming(t *testing.T) {
	rng := rand.New(rand.NewSource(55))
	for round := 0; round < 20; round++ {
		columns := append([]string{}, DeviceColumns...)
		rng.Shuffle(len(columns), func(i, j int) { columns[i], columns[j] = columns[j], columns[i] })
		book := excelize.NewFile()
		// Metadata rows above the header, like the project-prefilled template.
		_ = book.SetCellValue("Sheet1", "A1", "项目名称")
		_ = book.SetCellValue("Sheet1", "B1", "项目甲")
		_ = book.SetCellValue("Sheet1", "A2", "合同号")
		_ = book.SetCellValue("Sheet1", "B2", "HT-1")
		for i, column := range columns {
			cell, _ := excelize.CoordinatesToCellName(i+1, 3)
			_ = book.SetCellValue("Sheet1", cell, "★ "+column)
		}
		row := map[string]string{
			"厂商": "H3C", "型号": "S5130", "SN": "SN-001",
			"维保开始": "2026-01-01", "维保结束": "2026-12-31",
			"项目负责人": " 张工 ", "备注": " 备注 ",
		}
		for i, column := range columns {
			if value, ok := row[column]; ok {
				cell, _ := excelize.CoordinatesToCellName(i+1, 4)
				_ = book.SetCellValue("Sheet1", cell, value)
			}
		}
		var buf bytes.Buffer
		if err := book.Write(&buf); err != nil {
			t.Fatal(err)
		}
		_ = book.Close()
		rows, err := ReadXLSX(bytes.NewReader(buf.Bytes()), DeviceColumns[:6])
		if err != nil {
			t.Fatalf("round %d: ReadXLSX: %v", round, err)
		}
		if len(rows) != 1 {
			t.Fatalf("round %d: rows = %d, want 1", round, len(rows))
		}
		if rows[0].Number != 4 {
			t.Errorf("round %d: row number = %d, want 4", round, rows[0].Number)
		}
		v := rows[0].Values
		if v["厂商"] != "H3C" || v["型号"] != "S5130" || v["SN"] != "SN-001" ||
			v["维保开始"] != "2026-01-01" || v["维保结束"] != "2026-12-31" ||
			v["项目负责人"] != "张工" || v["备注"] != "备注" {
			t.Errorf("round %d: values = %v", round, v)
		}
	}
}

func TestWriteTemplateRoundTripAndMissingColumns(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTemplate(&buf, DeviceColumns); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadXLSX(bytes.NewReader(buf.Bytes()), DeviceColumns[:6])
	if err != nil {
		t.Fatalf("ReadXLSX(WriteTemplate): %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("template has %d data rows, want 0", len(rows))
	}
	var required []string
	if err := WriteTemplate(&buf, required); err == nil {
		if _, err := ReadXLSX(bytes.NewReader(buf.Bytes()), DeviceColumns[:1]); err == nil {
			t.Error("empty header passed required column check")
		}
	}
}

func FuzzReadXLSX(f *testing.F) {
	for _, seed := range [][]byte{nil, []byte(""), []byte("not an xlsx"), []byte("PK\x03\x04")} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		// Arbitrary bytes must be rejected without a panic.
		_, _ = ReadXLSX(bytes.NewReader(raw), []string{"厂商", "型号", "SN"})
	})
}
