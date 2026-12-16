package importexport

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func BenchmarkWriteDeviceTemplate(b *testing.B) {
	start := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		if err := WriteDeviceTemplate(&buf, start); err != nil {
			b.Fatal(err)
		}
	}
}

func benchWorkbookBytes(b *testing.B, rows int) []byte {
	b.Helper()
	f := excelize.NewFile()
	defer f.Close()
	for i, column := range DeviceColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue("Sheet1", cell, column)
	}
	for r := 0; r < rows; r++ {
		row := r + 2
		values := map[string]string{
			"项目": fmt.Sprintf("项目%d", r%10), "厂商": "H3C", "型号": "S5130",
			"SN": fmt.Sprintf("SN-%06d", r), "维保开始": "2026-01-01", "维保结束": "2026-12-31",
			"状态": "维保中", "负责人": "张工", "合同号": "HT-1", "备注": "备注",
			"客户名称": "客户", "客户联系方式": "13800000000", "项目负责人": "李工",
			"代理/集成商公司": "集成公司", "第1次维保金额": "800", "第2次维保金额": "1200.50",
		}
		for i, column := range DeviceColumns {
			if value, ok := values[column]; ok {
				cell, _ := excelize.CoordinatesToCellName(i+1, row)
				_ = f.SetCellValue("Sheet1", cell, value)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func BenchmarkReadXLSX500(b *testing.B) {
	raw := benchWorkbookBytes(b, 500)
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := ReadXLSX(bytes.NewReader(raw), DeviceColumns[:6])
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != 500 {
			b.Fatalf("rows = %d", len(rows))
		}
	}
}

func BenchmarkTemplateRoundTrip(b *testing.B) {
	var buf bytes.Buffer
	if err := WriteTemplate(&buf, DeviceColumns); err != nil {
		b.Fatal(err)
	}
	raw := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ReadXLSX(bytes.NewReader(raw), DeviceColumns[:6]); err != nil {
			b.Fatal(err)
		}
	}
}
