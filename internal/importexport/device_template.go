package importexport

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// deviceColumnGuides is the explanation shown in the comment of every
// header cell and in the instruction sheet. A person filling the sheet for
// the first time should not have to guess what a column means.
var deviceColumnGuides = []struct {
	Name     string
	Required bool
	Guide    string
	Example  string
	FAQ      string
}{
	{"项目", false, "设备所属的项目或客户名称，直接填写即可。没有对应项目、单独采购的设备留空（即单采设备）。填写新名称时，系统会自动建立项目档案；右侧的项目信息列也依赖此名称归到项目下。", "市第一医院机房维保项目", "同一项目的多台设备填相同项目名即可；留空就是单采设备。"},
	{"厂商", true, "设备品牌或生产厂商，不能为空。可点击单元格下拉选择常用厂商（H3C 排在首位），也可以直接手动输入其他厂商。", "H3C", "同一厂商请尽量使用相同写法，看板统计会更准确。"},
	{"型号", true, "设备的具体型号，不能为空。", "S5720", "型号写错会影响识别，请照设备铭牌或合同填写。"},
	{"SN", true, "设备序列号，不能为空。同一项目下不能重复。", "SN-HW-001", "单采设备也建议填写唯一的 SN，方便以后查找和提醒。"},
	{"维保开始", true, "本次维保开始日期。支持 2026-06-11、2026/6/11，或直接在 Excel 里选择日期。", "2026-06-11", "日期不用写“年/月/日”文字，直接填日期即可。"},
	{"维保结束", true, "本次维保到期日期，不能早于开始日期。到期前系统会按策略提醒。", "2027-06-10", "结束日期越早，越早进入到期提醒；请确认不是开始日期。"},
	{"状态", false, "维保中 / 已续保 / 已下架。留空默认按“维保中”处理，可点击单元格下拉选择。", "维保中", "不要填写 active 等英文状态，请用中文下拉值或留空。"},
	{"负责人", false, "跟进这台设备的内部负责人，可留空。", "张工", "负责人姓名会出现在提醒消息里。"},
	{"合同号", false, "维保合同编号，可留空。", "HT-2026-001", "没有合同号可以不填，不影响导入。"},
	{"备注", false, "设备位置、配置、注意事项等补充信息，可留空。", "核心交换机，位于三楼机房", "备注可以写长一些，但不要用换行破坏表格。"},
	{"客户名称", false, "项目所属客户或最终用户的名称，可留空；同一项目多台设备填相同项目即可。", "市第一医院", "只在“项目”列有项目名时生效；留空不会覆盖项目已有资料。"},
	{"客户联系人", false, "客户方的联系人姓名，可留空。", "王主任", "可与设备行的“负责人”不同。"},
	{"客户联系方式", false, "客户联系人的电话、手机或邮箱，可留空。", "13800000001", "可填写多个联系方式，建议用逗号分隔。"},
	{"项目负责人", false, "本公司负责这个项目的内部人员，可与设备负责人不同，可留空。", "张工", "导入后会显示在设备管理的项目信息里。"},
	{"项目合同号", false, "项目维保合同编号，可留空；与设备行的“合同号”分开保存。", "HT-P-2026-001", "项目合同和设备合同可以不同。"},
	{"代理/集成商类型", false, "项目通过代理或集成商合作时填写，例如“代理”“集成商”“其他”；可留空。", "集成商", "网页端可选择常用类型，也可直接输入。"},
	{"代理/集成商公司", false, "代理或集成商的公司名称，可留空。", "XX系统集成有限公司", "项目由我方直接供货时可留空。"},
	{"代理/集成商联系人", false, "代理或集成商的联系人姓名，可留空。", "赵经理", "与客户联系人分开记录。"},
	{"代理/集成商联系方式", false, "代理或集成商的电话、手机或邮箱，可留空。", "13900000001", "方便后续通过代理或集成商协调续保。"},
	{"项目备注", false, "项目的补充说明，如合作范围、交付或开票注意事项，可留空。", "机房整体交付，我方负责设备供货", "与设备行的“备注”分开保存。"},
	{"第1次维保金额", false, "第一次维保的费用（元），只填数字，最多保留两位小数；没填可不填。", "800 或 800.50", "金额不要带“元”也可以；不要填文字或负数。"},
	{"第2次维保金额", false, "第二次维保的费用（元）。不填表示第二次未填写。", "1200", "次数按第1次、第2次、第3次顺序对应。"},
	{"第3次维保金额", false, "第三次维保的费用（元）。需要更多次时，可在后面继续新增“第4次维保金额”“第5次维保金额”列，系统会自动识别。", "1500", "新增列名必须是“第N次维保金额”或“第N次维保费用”。"},
}

func guideForColumn(name string) (string, string) {
	for _, g := range deviceColumnGuides {
		if g.Name == name {
			return g.Guide, g.Example
		}
	}
	return "按列名填写即可。", ""
}

// WriteDeviceTemplate writes the device import workbook: a data sheet with
// fixed headers, dropdown validation and cell comments, an instruction
// sheet that explains every column and answers common questions, and a
// filled example sheet. Only the first sheet is read by the importer.
func WriteDeviceTemplate(w io.Writer, start time.Time) error {
	if start.IsZero() {
		start = time.Now()
	}
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, 0)
	f := excelize.NewFile()
	defer f.Close()
	const dataSheet = "设备导入"
	if err := f.SetSheetName("Sheet1", dataSheet); err != nil {
		return err
	}

	headerStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFFFF", Size: 11},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FF187D78"}},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border:    thinBorders("FFB7C9C7"),
	})
	if err != nil {
		return err
	}
	requiredHeaderStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFFFF", Size: 11},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFA4453F"}},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border:    thinBorders("FFE0B4B2"),
	})
	if err != nil {
		return err
	}
	titleStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 15, Color: "FF173C3D"},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	if err != nil {
		return err
	}
	hintStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: "FF506066"},
		Alignment: &excelize.Alignment{WrapText: true, Vertical: "center"},
	})
	if err != nil {
		return err
	}
	sectionStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 12, Color: "FF187D78"},
	})
	if err != nil {
		return err
	}
	bodyStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: "FF1C2930"},
		Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"},
		Border:    thinBorders("FFDCE3E5"),
	})
	if err != nil {
		return err
	}
	labelStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "FF40545A"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFF5F8F8"}},
		Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"},
		Border:    thinBorders("FFDCE3E5"),
	})
	if err != nil {
		return err
	}
	dateFormat := "yyyy-mm-dd"
	dateStyle, err := f.NewStyle(&excelize.Style{
		CustomNumFmt: &dateFormat,
		Alignment:    &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:       thinBorders("FFDCE3E5"),
	})
	if err != nil {
		return err
	}

	// Row 1: title. Row 2: short reminder. Row 3: the header the importer
	// looks for. Data starts at row 4.
	lastCol, _ := excelize.ColumnNumberToName(len(DeviceColumns))
	_ = f.MergeCell(dataSheet, "A1", lastCol+"1")
	_ = f.SetCellValue(dataSheet, "A1", "设备批量导入表")
	_ = f.SetCellStyle(dataSheet, "A1", lastCol+"1", titleStyle)
	_ = f.SetRowHeight(dataSheet, 1, 28)

	_ = f.MergeCell(dataSheet, "A2", lastCol+"2")
	_ = f.SetCellValue(dataSheet, "A2", "请从第 4 行起逐行填写设备。第 4 行已预设默认值（厂商/型号 H3C、维保开始为导出当天、维保结束为一年后），可按实际修改或删除；不要删除或修改第 3 行表头。带 ★ 的红色表头为必填项；厂商和状态可下拉选择（厂商也可手动输入）；项目留空表示单采设备；项目信息列在填写项目名称后生效；日期格式为 YYYY-MM-DD；金额只填数字。详细说明见“填写说明”工作表。")
	_ = f.SetCellStyle(dataSheet, "A2", lastCol+"2", hintStyle)
	_ = f.SetRowHeight(dataSheet, 2, 44)

	statusCol := 0
	vendorCol := 0
	amountCols := []int{}
	for i, column := range DeviceColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 3)
		label := column
		if isRequiredDeviceColumn(column) {
			label = "★ " + column
		}
		_ = f.SetCellValue(dataSheet, cell, label)
		if isRequiredDeviceColumn(column) {
			_ = f.SetCellStyle(dataSheet, cell, cell, requiredHeaderStyle)
		} else {
			_ = f.SetCellStyle(dataSheet, cell, cell, headerStyle)
		}
		guide, example := guideForColumn(column)
		_ = f.AddComment(dataSheet, excelize.Comment{
			Cell:   cell,
			Author: "维保提醒系统",
			Text:   fmt.Sprintf("%s\n填写说明：%s\n示例：%s", column, guide, example),
			Width:  300,
			Height: 140,
		})
		if column == "状态" {
			statusCol = i + 1
		}
		if column == "厂商" {
			vendorCol = i + 1
		}
		if strings.HasPrefix(column, "第") && strings.Contains(column, "次维保") && strings.HasSuffix(column, "金额") {
			amountCols = append(amountCols, i+1)
		}
	}
	_ = f.SetRowHeight(dataSheet, 3, 30)
	// Row 4 shows what a filled row looks like: common vendor/model preset,
	// maintenance starting on the export day and ending one year later.
	// The date cells carry a yyyy-mm-dd number format, so editing them keeps
	// the format the importer expects.
	_ = f.SetCellValue(dataSheet, "B4", "H3C")
	_ = f.SetCellValue(dataSheet, "C4", "H3C")
	_ = f.SetCellValue(dataSheet, "E4", start)
	_ = f.SetCellValue(dataSheet, "F4", end)
	_ = f.SetCellValue(dataSheet, "G4", "维保中")
	_ = f.SetCellStyle(dataSheet, "A4", lastCol+"4", bodyStyle)
	_ = f.SetCellStyle(dataSheet, "E4", "F4", dateStyle)
	_ = f.SetPanes(dataSheet, &excelize.Panes{Freeze: true, Split: false, YSplit: 3, TopLeftCell: "A4", ActivePane: "bottomLeft"})
	_ = f.AutoFilter(dataSheet, "A3:"+lastCol+"1000", nil)
	widths := map[string]float64{"项目": 28, "厂商": 16, "型号": 16, "SN": 20, "维保开始": 14, "维保结束": 14, "状态": 12, "负责人": 12, "合同号": 18, "备注": 30,
		"客户名称": 24, "客户联系人": 14, "客户联系方式": 18, "项目负责人": 14, "项目合同号": 18,
		"代理/集成商类型": 16, "代理/集成商公司": 24, "代理/集成商联系人": 16, "代理/集成商联系方式": 18, "项目备注": 30,
		"第1次维保金额": 16, "第2次维保金额": 16, "第3次维保金额": 16}
	for i, column := range DeviceColumns {
		col, _ := excelize.ColumnNumberToName(i + 1)
		width := widths[column]
		if width == 0 {
			width = 16
		}
		_ = f.SetColWidth(dataSheet, col, col, width)
	}

	// Dropdown suggestions for 厂商 and 状态, plus non-negative numbers for the
	// amount columns. The vendor dropdown deliberately has no blocking error
	// rule, so the operator can still type a vendor that is not in the list.
	if vendorCol > 0 {
		vendorName, _ := excelize.ColumnNumberToName(vendorCol)
		dv := excelize.NewDataValidation(true)
		dv.Sqref = vendorName + "4:" + vendorName + "1000"
		if err = dv.SetDropList(VendorOptions); err != nil {
			return err
		}
		dv.SetInput("选择或输入厂商", "可从下拉列表选择常用厂商（H3C 排在首位），也可以直接手动输入其他厂商名称。")
		_ = f.AddDataValidation(dataSheet, dv)
	}
	if statusCol > 0 {
		statusName, _ := excelize.ColumnNumberToName(statusCol)
		dv := excelize.NewDataValidation(true)
		dv.Sqref = statusName + "4:" + statusName + "1000"
		if err = dv.SetDropList([]string{"维保中", "已续保", "已下架"}); err == nil {
			dv.SetError(excelize.DataValidationErrorStyleStop, "状态填写有误", "请从下拉列表选择：维保中、已续保、已下架，或留空（默认维保中）。")
			_ = f.AddDataValidation(dataSheet, dv)
		}
	}
	for _, colNum := range amountCols {
		name, _ := excelize.ColumnNumberToName(colNum)
		dv := excelize.NewDataValidation(true)
		dv.Sqref = name + "4:" + name + "1000"
		_ = dv.SetRange(0, 999999999.99, excelize.DataValidationTypeDecimal, excelize.DataValidationOperatorBetween)
		dv.SetError(excelize.DataValidationErrorStyleStop, "金额填写有误", "维保金额只能填写 0 到 999999999.99 之间的数字，最多保留两位小数，例如 800 或 800.50。")
		_ = f.AddDataValidation(dataSheet, dv)
	}

	// Instruction sheet: put the questions a first-time user asks in one
	// place, above the column reference table.
	const guideSheet = "填写说明"
	if _, err = f.NewSheet(guideSheet); err != nil {
		return err
	}
	rows := [][]string{
		{"设备批量导入填写说明", "", "", "", ""},
		{"一、先看这里：三步完成导入", "", "", "", ""},
		{"1. 在“设备导入”工作表的第 4 行起，一行填写一台设备。", "", "", "", ""},
		{"2. 带 ★ 的红色表头列（厂商、型号、SN、维保开始、维保结束）必须填写；其余列可留空。", "", "", "", ""},
		{"3. 第 4 行已预设示例默认值（厂商/型号 H3C，维保开始为导出当天，维保结束为一年后），可按实际直接修改或删除；保存文件后回到系统“设备管理”，点击“批量导入 Excel”，选择这份文件即可。", "", "", "", ""},
		{"二、填写时最容易问的问题", "", "", "", ""},
		{"问：项目需要先在哪里建立吗？", "答：不需要。直接在“项目”列填写项目或客户名称即可；填写不存在的名称时系统会自动建立，留空就是单采设备。", "", "", ""},
		{"问：项目信息这些列怎么填？", "答：客户名称、客户联系人、客户联系方式、项目负责人、项目合同号、代理/集成商信息和项目备注都在“项目”列有项目名称时生效。同一项目多台设备填相同项目名，项目信息只需在第一行填写一次，后续行留空不会覆盖已有项目资料；不同项目名的设备会各自建立项目档案。", "", "", ""},
		{"问：厂商怎么填？", "答：点击“厂商”单元格会显示常用厂商下拉列表（H3C 排在首位），可以鼠标选择，也可以直接手动输入其他厂商名称。网页端新增/编辑设备时同样支持下拉选择或手动输入。", "", "", ""},
		{"问：日期怎么写？", "答：日期列已设置 YYYY-MM-DD 格式（例如 2026-12-16），模板预设开始日期为导出当天、结束日期为一年后；点击单元格直接修改即可，结束日期不能早于开始日期。", "", "", ""},
		{"问：状态怎么填？", "答：点击“状态”单元格可从下拉列表选择“维保中 / 已续保 / 已下架”，留空默认“维保中”。", "", "", ""},
		{"问：维保金额怎么填？", "答：在“第1次维保金额、第2次维保金额、第3次维保金额”列填数字（元），不需要写“元”，最多两位小数。需要更多次时可在右侧继续新增“第4次维保金额”等列。", "", "", ""},
		{"问：SN 可以重复吗？", "答：同一项目下 SN 不能重复；不同项目可以各有自己的 SN。建议每台单采设备也使用唯一 SN。", "", "", "", ""},
		{"问：导入失败怎么办？", "答：系统会提示失败行号和原因，改正后可以重新导入；已成功导入的行如果再次导入会因 SN 重复而提示失败，可先删除表中已成功的行再补导失败的设备。", "", "", "", ""},
		{"问：金额、负责人、合同号这些列可以删掉吗？", "答：建议保留所有表头。不想填的列留空即可；不要删除或修改第 3 行表头文字，否则系统可能无法识别。", "", "", "", ""},
		{"问：模板预设的厂商、型号和时间要改吗？", "答：厂商、型号默认 H3C，维保开始默认导出当天，结束默认一年后，只是方便直接修改；请按实际设备调整，SN 等项目必填信息需自行填写。", "", "", "", ""},
		{"三、每一列怎么填", "", "", "", ""},
		{"列名", "是否必填", "填写要求", "填写示例", "常见问题 / 说明"},
	}
	for i, row := range rows {
		for j, value := range row {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
			_ = f.SetCellValue(guideSheet, cell, value)
		}
	}
	_ = f.MergeCell(guideSheet, "A1", "E1")
	_ = f.SetCellStyle(guideSheet, "A1", "E1", titleStyle)
	_ = f.SetRowHeight(guideSheet, 1, 30)
	headerRow := len(rows)
	for _, r := range []int{2, 6, headerRow - 1} {
		_ = f.MergeCell(guideSheet, fmt.Sprintf("A%d", r), fmt.Sprintf("E%d", r))
		_ = f.SetCellStyle(guideSheet, fmt.Sprintf("A%d", r), fmt.Sprintf("E%d", r), sectionStyle)
		_ = f.SetRowHeight(guideSheet, r, 22)
	}
	// Merge the long FAQ answer cells across B:E so they are readable.
	for r := 7; r < headerRow-1; r++ {
		_ = f.SetCellStyle(guideSheet, fmt.Sprintf("A%d", r), fmt.Sprintf("A%d", r), labelStyle)
		_ = f.MergeCell(guideSheet, fmt.Sprintf("B%d", r), fmt.Sprintf("E%d", r))
		_ = f.SetCellStyle(guideSheet, fmt.Sprintf("B%d", r), fmt.Sprintf("E%d", r), bodyStyle)
		_ = f.SetRowHeight(guideSheet, r, 36)
	}
	_ = f.SetCellStyle(guideSheet, fmt.Sprintf("A%d", headerRow), fmt.Sprintf("E%d", headerRow), headerStyle)
	_ = f.SetRowHeight(guideSheet, headerRow, 24)
	for i, g := range deviceColumnGuides {
		r := headerRow + i + 1
		required := "选填"
		if g.Required {
			required = "必填"
		}
		values := []string{g.Name, required, g.Guide, g.Example, g.FAQ}
		for j, value := range values {
			cell, _ := excelize.CoordinatesToCellName(j+1, r)
			_ = f.SetCellValue(guideSheet, cell, value)
			_ = f.SetCellStyle(guideSheet, cell, cell, bodyStyle)
		}
		_ = f.SetRowHeight(guideSheet, r, 42)
	}
	_ = f.SetColWidth(guideSheet, "A", "A", 18)
	_ = f.SetColWidth(guideSheet, "B", "B", 10)
	_ = f.SetColWidth(guideSheet, "C", "C", 46)
	_ = f.SetColWidth(guideSheet, "D", "D", 24)
	_ = f.SetColWidth(guideSheet, "E", "E", 36)

	// Example sheet: filled rows that a new user can imitate. The importer
	// only reads the first sheet, so these examples can never be imported
	// unless the user copies them into the data sheet on purpose.
	const exampleSheet = "填写示例"
	if _, err = f.NewSheet(exampleSheet); err != nil {
		return err
	}
	examples := [][]string{
		DeviceColumns,
		{"市第一医院机房维保项目", "华为", "S5720", "SN-HW-001", "2026-01-01", "2026-12-31", "维保中", "张工", "HT-2026-001", "核心交换机，位于三楼机房", "市第一医院", "王主任", "13800000001", "张工", "HT-P-2026-001", "集成商", "XX系统集成有限公司", "赵经理", "13900000001", "机房核心网络维保", "800", "1200", "1500"},
		{"", "浪潮", "NF5280M6", "SN-LC-002", "2026/6/11", "2027/6/10", "", "李工", "DD-2026-018", "单采服务器，没有所属项目", "", "", "", "", "", "", "", "", "", "", "600", "900", ""},
		{"市政府办公网维保", "H3C", "WA7220H-EI", "SN-H3C-003", "2026-03-01", "2027-02-28", "已续保", "王工", "HT-2026-009", "无线AP，已续保一年", "市政府办公厅", "刘科长", "0571-12345678", "王工", "HT-P-2026-009", "代理", "杭州XX科技有限公司", "陈经理", "13700000002", "无线办公网覆盖维护", "300", "", ""},
	}
	for i, row := range examples {
		for j, value := range row {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
			_ = f.SetCellValue(exampleSheet, cell, value)
			if i == 0 {
				_ = f.SetCellStyle(exampleSheet, cell, cell, headerStyle)
			} else {
				_ = f.SetCellStyle(exampleSheet, cell, cell, bodyStyle)
			}
		}
		if i == 0 {
			_ = f.SetRowHeight(exampleSheet, 1, 30)
		} else {
			_ = f.SetRowHeight(exampleSheet, i+1, 26)
		}
	}
	for i, column := range DeviceColumns {
		col, _ := excelize.ColumnNumberToName(i + 1)
		width := widths[column]
		if width == 0 {
			width = 16
		}
		_ = f.SetColWidth(exampleSheet, col, col, width)
	}

	f.SetActiveSheet(0)
	return f.Write(w)
}

func isRequiredDeviceColumn(name string) bool {
	return name == "厂商" || name == "型号" || name == "SN" || name == "维保开始" || name == "维保结束"
}

func thinBorders(color string) []excelize.Border {
	return []excelize.Border{
		{Type: "left", Color: color, Style: 1},
		{Type: "top", Color: color, Style: 1},
		{Type: "right", Color: color, Style: 1},
		{Type: "bottom", Color: color, Style: 1},
	}
}
