package importexport

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestDeviceTemplateHasGuideSheetsAndStarredHeaders(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteDeviceTemplate(&buf); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	sheets := book.GetSheetList()
	if len(sheets) != 3 || sheets[0] != "设备导入" || sheets[1] != "填写说明" || sheets[2] != "填写示例" {
		t.Fatalf("unexpected sheets: %v", sheets)
	}
	if got, _ := book.GetCellValue("设备导入", "A3"); got != "项目" {
		t.Errorf("optional header = %q, want 项目", got)
	}
	if got, _ := book.GetCellValue("设备导入", "B3"); got != "★ 厂商" {
		t.Errorf("required header = %q, want ★ 厂商", got)
	}
	if got, _ := book.GetCellValue("填写说明", "A7"); !strings.Contains(got, "项目需要先在哪里建立吗") {
		t.Errorf("instruction sheet FAQ = %q", got)
	}
	if got, _ := book.GetCellValue("填写示例", "B2"); got != "华为" {
		t.Errorf("example row vendor = %q, want 华为", got)
	}

	dvs, err := book.GetDataValidations("设备导入")
	if err != nil {
		t.Fatal(err)
	}
	if len(dvs) < 4 {
		t.Errorf("expected a status dropdown and three amount checks, got %d", len(dvs))
	}
	comments, err := book.GetComments("设备导入")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != len(DeviceColumns) {
		t.Errorf("header comments = %d, want %d", len(comments), len(DeviceColumns))
	}

	// ReadXLSX must find the starred header row and read a filled row below
	// the title and hint rows.
	for col, value := range []string{"", "华为", "S5720", "SN-TPL-1", "2026-06-11", "2027-06-10", "维保中", "张工", "HT-1", "说明", "800", "1,200.50", ""} {
		cell, _ := excelize.CoordinatesToCellName(col+1, 4)
		if err := book.SetCellValue("设备导入", cell, value); err != nil {
			t.Fatal(err)
		}
	}
	var filled bytes.Buffer
	if err := book.Write(&filled); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadXLSX(bytes.NewReader(filled.Bytes()), DeviceColumns[:6])
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("data rows = %d, want 1", len(rows))
	}
	if rows[0].Number != 4 || rows[0].Values["厂商"] != "华为" || rows[0].Values["项目"] != "" || rows[0].Values["第1次维保金额"] != "800" || rows[0].Values["第2次维保金额"] != "1,200.50" {
		t.Fatalf("unexpected imported row: %+v", rows[0])
	}
}

func TestDeviceTemplateHasNoDataRowsOnItsOwn(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteDeviceTemplate(&buf); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadXLSX(bytes.NewReader(buf.Bytes()), DeviceColumns[:6])
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("template should have no data rows, got %d", len(rows))
	}
}
