package template

import (
	"fmt"
	"strings"
	"testing"
)

func benchDevice() Device {
	return Device{
		Project: "市第一医院机房维保项目", Customer: "市第一医院", Contact: "王主任",
		Vendor: "H3C", Model: "S5130S-52S-EI", SN: "SN-H3C-000001",
		Start: "2026-01-01", End: "2026-12-31", Notes: "三楼核心机房", Owner: "张工",
	}
}

func BenchmarkRenderDevice(b *testing.B) {
	body := DefaultBodyFor(FormatMarkdown, KindCycle)
	d := benchDevice()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = RenderAny(body, d, 30, "列表", Summary{Month: "2026-12", Count: 3})
	}
}

func BenchmarkValidate(b *testing.B) {
	body := DefaultBodyFor(FormatMarkdown, KindMonthly)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := Validate(KindMonthly, body, false); err != nil {
			b.Fatal(err)
		}
	}
}

func benchMilestoneHits(n int) []MilestoneHit {
	hits := make([]MilestoneHit, n)
	d := benchDevice()
	for i := range hits {
		d.SN = fmt.Sprintf("SN-%06d", i)
		hits[i] = MilestoneHit{Device: d, ID: int64(i + 1), Days: (i % 121) - 30}
	}
	return hits
}

func BenchmarkBuildMilestoneItems500(b *testing.B) {
	hits := benchMilestoneHits(500)
	offsets := []int{90, 60, 30, 7, 0}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BuildMilestoneItems(FormatMarkdown, offsets, hits)
	}
}

func BenchmarkBuildSummaryBlocks500(b *testing.B) {
	hits := benchMilestoneHits(500)
	rows := make([]SummaryRow, len(hits))
	for i, h := range hits {
		rows[i] = SummaryRow{Device: h.Device, Days: h.Days}
	}
	item := DefaultItemFor(FormatMarkdown)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = BuildSummaryBlocks(FormatMarkdown, item, rows)
		_, _ = BuildSummaryLines(item, rows)
	}
}

func benchMarkdownTable(rows int) string {
	var sb strings.Builder
	sb.WriteString("## 📅 2026-12 维保到期汇总\n\n本月共有 **")
	fmt.Fprintf(&sb, "%d", rows)
	sb.WriteString("** 台设备即将到期。\n\n### 🔔 即将到期 · 列表\n\n| 项目 | 型号 | SN | 到期 | 剩余 | 负责人 |\n| :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&sb, "| 项目%d | H3C S5130 | SN-%06d | 2026-12-31 | **%d 天** | 张工 |\n", i%20, i, i%90)
	}
	sb.WriteString("\n> 请及时核对设备状态，安排续保。")
	return sb.String()
}

func BenchmarkRenderMarkdown500(b *testing.B) {
	text := benchMarkdownTable(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RenderMarkdown(text)
	}
}

func BenchmarkRenderAsHTMLMarkdown500(b *testing.B) {
	text := benchMarkdownTable(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RenderAsHTML(FormatMarkdown, text)
	}
}

func BenchmarkRenderAsHTMLHTML500(b *testing.B) {
	text := "<div>" + strings.Repeat("<p>示例内容 <strong>30 天</strong></p>\n", 500) + "</div>"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RenderAsHTML(FormatHTML, text)
	}
}
