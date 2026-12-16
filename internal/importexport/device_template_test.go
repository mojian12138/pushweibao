package importexport

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestDeviceTemplateHasGuideSheetsAndStarredHeaders(t *testing.T) {
	start := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	if err := WriteDeviceTemplate(&buf, start); err != nil {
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
	// the title and hint rows, including the project detail columns.
	filledRow := map[string]string{
		"厂商": "华为", "型号": "S5720", "SN": "SN-TPL-1", "维保开始": "2026-06-11", "维保结束": "2027-06-10",
		"状态": "维保中", "负责人": "张工", "合同号": "HT-1", "备注": "说明",
		"客户名称": "市第一医院", "客户联系人": "王主任", "客户联系方式": "13800000001", "项目负责人": "李工",
		"项目合同号": "PHT-1", "代理/集成商类型": "集成商", "代理/集成商公司": "XX集成", "代理/集成商联系人": "赵经理",
		"代理/集成商联系方式": "13900000001", "项目备注": "项目备注内容",
		"第1次维保金额": "800", "第2次维保金额": "1,200.50",
	}
	for col, header := range DeviceColumns {
		cell, _ := excelize.CoordinatesToCellName(col+1, 4)
		if err := book.SetCellValue("设备导入", cell, filledRow[header]); err != nil {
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
	for _, header := range []string{"项目", "客户名称", "客户联系人", "客户联系方式", "项目负责人", "项目合同号", "代理/集成商类型", "代理/集成商公司", "代理/集成商联系人", "代理/集成商联系方式", "项目备注", "第1次维保金额", "第2次维保金额"} {
		want := filledRow[header]
		if got := rows[0].Values[header]; got != want {
			t.Errorf("imported %s = %q, want %q", header, got, want)
		}
	}
	if rows[0].Number != 4 || rows[0].Values["厂商"] != "华为" || rows[0].Values["项目"] != "" {
		t.Fatalf("unexpected imported row: %+v", rows[0])
	}
}

func TestDeviceTemplateHasNoDuplicateDeviceOwnerOrContractColumns(t *testing.T) {
	for _, column := range DeviceColumns {
		if column == "负责人" || column == "合同号" {
			t.Errorf("DeviceColumns still has duplicate device column %q", column)
		}
	}
	foundOwner, foundContract := false, false
	for _, column := range DeviceColumns {
		if column == "项目负责人" {
			foundOwner = true
		}
		if column == "项目合同号" {
			foundContract = true
		}
	}
	if !foundOwner || !foundContract {
		t.Errorf("DeviceColumns missing project owner/contract columns")
	}
}

func TestDeviceTemplateVendorDropdownAllowsTypedValues(t *testing.T) {
	start := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	if err := WriteDeviceTemplate(&buf, start); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	dvs, err := book.GetDataValidations("设备导入")
	if err != nil {
		t.Fatal(err)
	}
	vendorDV := false
	for _, dv := range dvs {
		if strings.HasPrefix(dv.Sqref, "B4:B") {
			vendorDV = true
			if dv.Type != "list" {
				t.Errorf("vendor validation type = %q, want list", dv.Type)
			}
			if !strings.HasPrefix(dv.Formula1, `"H3C,`) {
				t.Errorf("vendor dropdown should start with H3C: %q", dv.Formula1)
			}
			// No blocking error rule: Excel still accepts a typed vendor
			// that is not in the preset list.
			if dv.ShowErrorMessage || dv.Error != nil {
				t.Errorf("vendor dropdown must allow manually typed names: %+v", dv)
			}
		}
	}
	if !vendorDV {
		t.Fatal("template has no vendor dropdown on the 厂商 column")
	}
	for _, header := range []string{"客户名称", "客户联系人", "客户联系方式", "项目负责人", "项目合同号", "代理/集成商类型", "代理/集成商公司", "代理/集成商联系人", "代理/集成商联系方式", "项目备注"} {
		found := false
		for _, column := range DeviceColumns {
			if column == header {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("DeviceColumns missing project field %q", header)
		}
	}
}

func TestDeviceTemplateComesWithPresetRow(t *testing.T) {
	start := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	if err := WriteDeviceTemplate(&buf, start); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if hint, _ := book.GetCellValue("设备导入", "A2"); !strings.Contains(hint, "预设") {
		t.Errorf("hint does not mention the preset row: %q", hint)
	}
	for _, cell := range []string{"E4", "F4"} {
		idx, e := book.GetCellStyle("设备导入", cell)
		if e != nil {
			t.Fatal(e)
		}
		style, e := book.GetStyle(idx)
		if e != nil {
			t.Fatal(e)
		}
		if style.CustomNumFmt == nil || *style.CustomNumFmt != "yyyy-mm-dd" {
			t.Errorf("%s date format = %v, want yyyy-mm-dd", cell, style.CustomNumFmt)
		}
	}

	rows, err := ReadXLSX(bytes.NewReader(buf.Bytes()), DeviceColumns[:6])
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("template preset rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Number != 4 {
		t.Errorf("preset row number = %d, want 4", row.Number)
	}
	want := map[string]string{
		"项目": "", "厂商": "H3C", "型号": "H3C", "SN": "",
		"维保开始": "2026-12-16", "维保结束": "2027-12-16", "状态": "维保中",
	}
	for column, value := range want {
		if got := row.Values[column]; got != value {
			t.Errorf("preset %s = %q, want %q", column, got, value)
		}
	}
}
