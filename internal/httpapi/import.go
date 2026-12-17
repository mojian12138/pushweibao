package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
	"maintenance-reminder/internal/importexport"
	"maintenance-reminder/internal/push"
	"maintenance-reminder/internal/systemlog"
	"maintenance-reminder/internal/template"
)

func uploadedFile(r *http.Request) (multipart.File, error) {
	const maxUploadBytes = 32 << 20
	r.Body = http.MaxBytesReader(nil, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		return nil, err
	}
	f, _, err := r.FormFile("file")
	return f, err
}

func failUpload(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		fail(w, http.StatusRequestEntityTooLarge, "IMPORT_TOO_LARGE", "Excel 文件超过 32 MB 限制")
		return
	}
	fail(w, http.StatusBadRequest, "IMPORT_FILE", "请选择有效的 Excel 文件")
}
func (s *Server) deviceTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename=devices-template.xlsx")
	if e := importexport.WriteDeviceTemplate(w, time.Now().In(mustLocation(s.timezone()))); e != nil {
		errorResponse(w, e)
	}
}

// deviceOptions lists the preset choices of the device form. The vendor list
// is shared with the import template so both offer the same starting names.
func (s *Server) deviceOptions(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{"vendors": importexport.VendorOptions})
}
func (s *Server) exportProjects(w http.ResponseWriter, r *http.Request) {
	f := excelize.NewFile()
	defer f.Close()
	for i, column := range importexport.ProjectColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue("Sheet1", cell, column)
	}
	rows, err := s.db.Query(`SELECT name,customer,contact,customer_phone,owner,contract_no,partner_type,partner_company,partner_contact,partner_phone,notes FROM projects ORDER BY name`)
	if err != nil {
		errorResponse(w, err)
		return
	}
	defer rows.Close()
	rowNumber := 2
	for rows.Next() {
		var values [11]string
		ptr := make([]any, len(values))
		for i := range values {
			ptr[i] = &values[i]
		}
		if err = rows.Scan(ptr...); err != nil {
			errorResponse(w, err)
			return
		}
		for i, value := range values {
			cell, _ := excelize.CoordinatesToCellName(i+1, rowNumber)
			_ = f.SetCellValue("Sheet1", cell, value)
		}
		rowNumber++
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename=projects.xlsx")
	if err = f.Write(w); err != nil {
		errorResponse(w, err)
	}
}
func (s *Server) importProjects(w http.ResponseWriter, r *http.Request) {
	f, e := uploadedFile(r)
	if e != nil {
		failUpload(w, e)
		return
	}
	defer f.Close()
	rows, e := importexport.ReadXLSX(f, importexport.ProjectColumns[:1])
	if e != nil {
		fail(w, 400, "IMPORT_FILE", e.Error())
		return
	}
	tx, e := s.db.Begin()
	if e != nil {
		errorResponse(w, e)
		return
	}
	result := importexport.Result{Errors: []importexport.RowError{}}
	for _, row := range rows {
		v := row.Values
		if strings.TrimSpace(v["项目名"]) == "" {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: "项目名不能为空"})
			continue
		}
		if _, e = tx.Exec(`INSERT INTO projects(name,customer,contact,customer_phone,owner,contract_no,partner_type,partner_company,partner_contact,partner_phone,notes) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			strings.TrimSpace(v["项目名"]), v["客户"], v["联系人"], v["客户联系方式"], v["项目负责人"], v["合同号"], v["代理/集成商类型"], v["代理/集成商公司"], v["代理/集成商联系人"], v["代理/集成商联系方式"], v["备注"]); e != nil {
			msg := e.Error()
			if isUniqueProjectNameError(e) {
				msg = "项目名称已存在"
			}
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: msg})
			continue
		}
		result.Imported++
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	s.log().Record(systemlog.Entry{Level: systemlog.LevelInfo, Category: systemlog.CategoryData, Action: "projects_imported", Message: fmt.Sprintf("项目导入完成：成功 %d 条，失败 %d 条", result.Imported, len(result.Errors)), Detail: importErrorSummary(result.Errors), Actor: currentUser(r).Username, IP: clientIP(r.Context())})
	ok(w, result)
}
func importStatus(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "active", nil
	}
	status, ok := map[string]string{"维保中": "active", "已续保": "renewed", "已下架": "retired"}[raw]
	if !ok {
		return "", fmt.Errorf("状态只能填写 维保中、已续保、已下架 或留空")
	}
	return status, nil
}

var importCostHeaderPattern = regexp.MustCompile(`^第\s*(\d+)\s*次维保(?:金额|费用)$`)

// parseImportCosts reads the optional maintenance amount columns of a
// spreadsheet: 第1次维保金额, 第2次维保金额 and any further numbered columns.
func parseImportCosts(values map[string]string) ([]MaintenanceCost, error) {
	type entry struct {
		seq  int
		raw  string
		name string
	}
	entries := []entry{}
	for name, raw := range values {
		m := importCostHeaderPattern.FindStringSubmatch(strings.TrimSpace(name))
		if m == nil || strings.TrimSpace(raw) == "" {
			continue
		}
		seq, e := strconv.Atoi(m[1])
		if e != nil || seq <= 0 {
			return nil, fmt.Errorf("维保金额列名无效：%s", name)
		}
		entries = append(entries, entry{seq: seq, raw: raw, name: strings.TrimSpace(name)})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].seq != entries[j].seq {
			return entries[i].seq < entries[j].seq
		}
		return entries[i].name < entries[j].name
	})
	costs := make([]MaintenanceCost, 0, len(entries))
	for _, x := range entries {
		amount, e := parseImportAmount(x.raw)
		if e != nil {
			return nil, fmt.Errorf("%s 无效：%s", x.name, e.Error())
		}
		costs = append(costs, MaintenanceCost{Seq: x.seq, Amount: amount})
	}
	return costs, nil
}

func parseImportAmount(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer("¥", "", "￥", "", ",", "", "，", "", "元", "", " ", "").Replace(s)
	if s == "" {
		return 0, nil
	}
	v, e := strconv.ParseFloat(s, 64)
	if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("金额应为数字，例如 1200 或 1200.50")
	}
	if v < 0 {
		return 0, fmt.Errorf("金额不能为负数")
	}
	return v, nil
}

// projectInfoFromImport reads the optional project detail columns of a
// device row. Blank columns leave the value out, so a second row of the same
// project does not overwrite what the first row already filled.
func projectInfoFromImport(v map[string]string) *ProjectInfo {
	info := &ProjectInfo{
		Customer:       v["客户名称"],
		Contact:        v["客户联系人"],
		CustomerPhone:  v["客户联系方式"],
		Owner:          v["项目负责人"],
		ContractNo:     v["项目合同号"],
		PartnerType:    v["代理/集成商类型"],
		PartnerCompany: v["代理/集成商公司"],
		PartnerContact: v["代理/集成商联系人"],
		PartnerPhone:   v["代理/集成商联系方式"],
		Notes:          v["项目备注"],
	}
	info.trim()
	if !info.hasData() {
		return nil
	}
	return info
}

// importProjectConflict records a non-empty spreadsheet value that was not
// applied because the project already has a different non-empty value.
type importProjectConflict struct {
	Field    string
	Existing string
	Incoming string
}

// mergeProjectInfo fills only the empty fields of dst from src. An existing
// non-empty value is never overwritten; a different incoming value is
// returned as a conflict so the import result can tell the operator. This
// makes importing a sheet with incomplete or outdated project details safe:
// it can complete a project archive but cannot blank or replace what the
// system already knows.
func mergeProjectInfo(dst, src *ProjectInfo) (bool, []importProjectConflict) {
	if src == nil {
		return false, nil
	}
	changed := false
	conflicts := []importProjectConflict{}
	mergeField := func(name string, target *string, incoming string) {
		incoming = strings.TrimSpace(incoming)
		if incoming == "" {
			return
		}
		current := strings.TrimSpace(*target)
		if current == "" {
			*target = incoming
			changed = true
			return
		}
		if current != incoming {
			conflicts = append(conflicts, importProjectConflict{Field: name, Existing: current, Incoming: incoming})
		}
	}
	mergeField("客户名称", &dst.Customer, src.Customer)
	mergeField("客户联系人", &dst.Contact, src.Contact)
	mergeField("客户联系方式", &dst.CustomerPhone, src.CustomerPhone)
	mergeField("项目负责人", &dst.Owner, src.Owner)
	mergeField("项目合同号", &dst.ContractNo, src.ContractNo)
	mergeField("代理/集成商类型", &dst.PartnerType, src.PartnerType)
	mergeField("代理/集成商公司", &dst.PartnerCompany, src.PartnerCompany)
	mergeField("代理/集成商联系人", &dst.PartnerContact, src.PartnerContact)
	mergeField("代理/集成商联系方式", &dst.PartnerPhone, src.PartnerPhone)
	mergeField("项目备注", &dst.Notes, src.Notes)
	return changed, conflicts
}

// importProjectID finds the project named in the 项目 column, creating it
// when the name is new. A blank name is a standalone device, so the query
// returns 0 and the device is stored without a project. Non-empty project
// details on the row fill a new project; for an existing project they only
// fill fields that are still empty, and values that differ from existing
// data are reported as conflicts instead of overwriting it.
//
// The import resolves many rows that belong to the same project. The cache
// keeps each project id and its merged details for the whole import, so the
// lookup and the update happen once per project instead of once per row.
type importProjectCache struct {
	ids   map[string]int64
	infos map[int64]*ProjectInfo
	dirty map[int64]bool
}

func newImportProjectCache() *importProjectCache {
	return &importProjectCache{
		ids:   map[string]int64{},
		infos: map[int64]*ProjectInfo{},
		dirty: map[int64]bool{},
	}
}

func (c *importProjectCache) id(ctx context.Context, tx *sql.Tx, name string, info *ProjectInfo) (int64, []importProjectConflict, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, nil, nil
	}
	cacheKey := strings.ToLower(name)
	if id, ok := c.ids[cacheKey]; ok {
		if info == nil {
			return id, nil, nil
		}
		changed, conflicts := mergeProjectInfo(c.infos[id], info)
		if changed {
			c.dirty[id] = true
		}
		return id, conflicts, nil
	}
	var id int64
	e := tx.QueryRowContext(ctx, `SELECT id FROM projects WHERE lower(trim(name))=lower(?) ORDER BY id LIMIT 1`, name).Scan(&id)
	if e == sql.ErrNoRows {
		id, e = insertProject(ctx, tx, name, info)
		if e != nil {
			return 0, nil, e
		}
		loaded, err := loadProjectInfo(ctx, tx, id)
		if err != nil {
			return 0, nil, err
		}
		c.ids[cacheKey] = id
		c.infos[id] = loaded
		return id, nil, nil
	}
	if e != nil {
		return 0, nil, e
	}
	loaded, e := loadProjectInfo(ctx, tx, id)
	if e != nil {
		return 0, nil, e
	}
	c.ids[cacheKey] = id
	c.infos[id] = loaded
	if info == nil {
		return id, nil, nil
	}
	changed, conflicts := mergeProjectInfo(loaded, info)
	if changed {
		c.dirty[id] = true
	}
	return id, conflicts, nil
}

// flush writes the project details merged across the rows of the import.
func (c *importProjectCache) flush(ctx context.Context, tx *sql.Tx) error {
	ids := make([]int64, 0, len(c.dirty))
	for id := range c.dirty {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if e := saveProjectInfo(ctx, tx, id, c.infos[id]); e != nil {
			return e
		}
	}
	return nil
}

func (s *Server) importDevices(w http.ResponseWriter, r *http.Request) {
	f, e := uploadedFile(r)
	if e != nil {
		failUpload(w, e)
		return
	}
	defer f.Close()
	rows, e := importexport.ReadXLSX(f, importexport.DeviceColumns[:6])
	if e != nil {
		fail(w, 400, "IMPORT_FILE", e.Error())
		return
	}
	tx, e := s.db.Begin()
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer tx.Rollback()
	result := importexport.Result{Errors: []importexport.RowError{}, Warnings: []importexport.RowError{}}
	projectCache := newImportProjectCache()
	for _, row := range rows {
		v := row.Values
		projectName := strings.TrimSpace(v["项目"])
		projectInfo := projectInfoFromImport(v)
		if projectName == "" && projectInfo != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: "填写项目信息时，需要在“项目”列填写项目名称"})
			continue
		}
		// Older templates had device-level 负责人/合同号 columns. For a
		// project row without the explicit project columns, use those legacy
		// values as a one-time project fallback; standalone rows keep them
		// in the legacy device columns as before.
		if projectName != "" {
			legacyOwner, legacyContract := strings.TrimSpace(v["负责人"]), strings.TrimSpace(v["合同号"])
			if projectInfo == nil && (legacyOwner != "" || legacyContract != "") {
				projectInfo = &ProjectInfo{}
			}
			if projectInfo != nil {
				if projectInfo.Owner == "" {
					projectInfo.Owner = legacyOwner
				}
				if projectInfo.ContractNo == "" {
					projectInfo.ContractNo = legacyContract
				}
				projectInfo.trim()
				if !projectInfo.hasData() {
					projectInfo = nil
				}
			}
		}
		status, err := importStatus(v["状态"])
		if err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: err.Error()})
			continue
		}
		costs, err := parseImportCosts(v)
		if err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: err.Error()})
			continue
		}
		owner, contractNo := "", ""
		if projectName == "" {
			owner, contractNo = strings.TrimSpace(v["负责人"]), strings.TrimSpace(v["合同号"])
		}
		d := Device{Vendor: v["厂商"], Model: v["型号"], Serial: v["SN"], Start: v["维保开始"], End: v["维保结束"], Status: status, Owner: owner, ContractNo: contractNo, Notes: v["备注"], MaintenanceCosts: costs}
		if err = validateDevice(&d); err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: err.Error()})
			continue
		}
		projectID, conflicts, err := projectCache.id(r.Context(), tx, projectName, projectInfo)
		if err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: "项目处理失败：" + err.Error()})
			continue
		}
		for _, conflict := range conflicts {
			result.Warnings = append(result.Warnings, importexport.RowError{Number: row.Number, Message: fmt.Sprintf("项目「%s」的「%s」已有内容「%s」，本次填写的「%s」未覆盖；如需修改请在网页端编辑项目信息", projectName, conflict.Field, conflict.Existing, conflict.Incoming)})
		}
		res, err := tx.ExecContext(r.Context(), `INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,owner,contract_no,notes) VALUES(?,?,?,?,?,?,?,?,?,?)`, nullableProjectID(FlexID(projectID)), d.Vendor, d.Model, d.Serial, d.Start, d.End, d.Status, d.Owner, d.ContractNo, d.Notes)
		if err != nil {
			msg := "导入失败：同一项目下 SN 可能重复"
			if projectID == 0 {
				msg = "导入失败：设备信息重复或不完整"
			}
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: msg})
			continue
		}
		deviceID, _ := res.LastInsertId()
		if err = insertMaintenanceCosts(r.Context(), tx, deviceID, d.MaintenanceCosts); err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: "维保金额保存失败：" + err.Error()})
			continue
		}
		result.Imported++
	}
	if e = projectCache.flush(r.Context(), tx); e != nil {
		errorResponse(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	s.log().Record(systemlog.Entry{Level: systemlog.LevelInfo, Category: systemlog.CategoryData, Action: "devices_imported", Message: fmt.Sprintf("设备导入完成：成功 %d 条，失败 %d 条", result.Imported, len(result.Errors)), Detail: importErrorSummary(result.Errors), Actor: currentUser(r).Username, IP: clientIP(r.Context())})
	ok(w, result)
}

var deviceImportColumns = []string{"厂商", "型号", "SN", "维保开始", "维保结束", "状态", "备注", "第1次维保金额", "第2次维保金额", "第3次维保金额"}

func (s *Server) projectDeviceTemplate(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "项目编号无效")
		return
	}
	var name, contract string
	if e = s.db.QueryRow(`SELECT name,contract_no FROM projects WHERE id=?`, id).Scan(&name, &contract); e != nil {
		fail(w, 404, "NOT_FOUND", "项目不存在")
		return
	}
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	// Row 1: project metadata (prefilled, read-only for the operator).
	info := []string{"项目名称", name, "合同号", contract}
	for i, v := range info {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue(sheet, cell, v)
	}
	_ = f.SetSheetName(sheet, "设备导入")
	for i, column := range deviceImportColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 3)
		_ = f.SetCellValue("设备导入", cell, column)
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename="+fmt.Sprintf("%s-devices-template.xlsx", url.PathEscape(name)))
	if e = f.Write(w); e != nil {
		errorResponse(w, e)
	}
}

func (s *Server) importProjectDevices(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "项目编号无效")
		return
	}
	var exists int
	if e = s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE id=?`, id).Scan(&exists); e != nil || exists == 0 {
		fail(w, 404, "NOT_FOUND", "项目不存在")
		return
	}
	f, e := uploadedFile(r)
	if e != nil {
		failUpload(w, e)
		return
	}
	defer f.Close()
	rows, e := importexport.ReadXLSX(f, deviceImportColumns[:5])
	if e != nil {
		fail(w, 400, "IMPORT_FILE", e.Error())
		return
	}
	tx, e := s.db.Begin()
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer tx.Rollback()
	result := importexport.Result{Errors: []importexport.RowError{}}
	for _, row := range rows {
		v := row.Values
		status, err := importStatus(v["状态"])
		if err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: err.Error()})
			continue
		}
		costs, err := parseImportCosts(v)
		if err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: err.Error()})
			continue
		}
		d := Device{ProjectID: FlexID(id), Vendor: v["厂商"], Model: v["型号"], Serial: v["SN"], Start: v["维保开始"], End: v["维保结束"], Status: status, Notes: v["备注"], MaintenanceCosts: costs}
		if e = validateDevice(&d); e != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: e.Error()})
			continue
		}
		res, err := tx.ExecContext(r.Context(), `INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,owner,contract_no,notes) VALUES(?,?,?,?,?,?,?,?,?,?)`, id, d.Vendor, d.Model, d.Serial, d.Start, d.End, d.Status, d.Owner, d.ContractNo, d.Notes)
		if err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: "导入失败：SN 可能在项目内重复"})
			continue
		}
		deviceID, _ := res.LastInsertId()
		if err = insertMaintenanceCosts(r.Context(), tx, deviceID, d.MaintenanceCosts); err != nil {
			result.Errors = append(result.Errors, importexport.RowError{Number: row.Number, Message: "维保金额保存失败：" + err.Error()})
			continue
		}
		result.Imported++
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	s.log().Record(systemlog.Entry{Level: systemlog.LevelInfo, Category: systemlog.CategoryData, Action: "project_devices_imported", Message: fmt.Sprintf("项目设备导入完成：项目 %d，成功 %d 条，失败 %d 条", id, result.Imported, len(result.Errors)), Detail: importErrorSummary(result.Errors), Actor: currentUser(r).Username, RefType: "project", RefID: id, IP: clientIP(r.Context())})
	ok(w, result)
}

// testPushBody carries the text of a test push. The preview that the user
// confirmed is sent as it is, so that what they saw is what arrives.
type testPushBody struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	// Format is the way the message is written: html, txt or markdown. It
	// decides the PushPlus template the message is sent with.
	Format string `json:"format"`
	// AutoRender asks the server to render the strategy's live template with
	// the real devices, so the card's test button sends exactly what the
	// strategy would send when it fires, without opening an editor.
	AutoRender bool `json:"auto_render"`
}

// sendTestPush sends a message with the token of the current account and
// records the attempt in the log.
func (s *Server) sendTestPush(ctx context.Context, token push.Token, title, content string, actor string, format string) (string, error) {
	defaults := s.pushDefaults(ctx)
	out := push.Message{
		Token:   token.Token,
		Title:   title,
		Content: content,
		// The format of the message wins over the template of the token, so
		// that a message written in markdown is not sent as html. Markdown
		// is the format the messages default to.
		Template:    firstNonEmpty(format, token.Template, defaults["template"], template.FormatMarkdown),
		Channel:     firstNonEmpty(token.Channel, defaults["channel"], "wechat"),
		Option:      token.Option,
		CallbackURL: firstNonEmpty(token.CallbackURL, defaults["callback_url"]),
	}
	if out.Token == "" {
		out.Token = s.globalToken(ctx)
	}
	if token.Kind == push.KindGroup {
		out.Topic = token.TopicCode
	}
	res, err := push.NewClientWithTimeout(timeoutSeconds(defaults["timeout_seconds"])).Send(ctx, out)
	if err != nil {
		s.log().Record(systemlog.Entry{
			Level:    systemlog.LevelError,
			Category: systemlog.CategoryPush,
			Action:   "test_push",
			Message:  "测试推送失败：" + err.Error(),
			Detail:   title + "｜" + content,
			Actor:    actor,
			IP:       clientIP(ctx),
		})
		return "", err
	}
	s.log().Record(systemlog.Entry{
		Level:    systemlog.LevelInfo,
		Category: systemlog.CategoryPush,
		Action:   "test_push",
		Message:  "测试推送已发送：" + title,
		Detail:   content,
		Actor:    actor,
		RefType:  "push_token",
		RefID:    token.ID,
		IP:       clientIP(ctx),
	})
	return res.MsgID, nil
}

// clientIP reads the address of the caller from the request context.
func clientIP(ctx context.Context) string {
	if v, ok := ctx.Value(remoteAddrKey).(string); ok {
		return v
	}
	return ""
}

func (s *Server) testDevicePush(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	var body testPushBody
	// The body is optional: without it the built-in test message is used.
	_ = decode(r, &body)
	var p, c, v, m, sn, end, owner string
	e = s.db.QueryRow(`SELECT COALESCE(NULLIF(p.name,''),'单采'),COALESCE(p.customer,''),d.vendor,d.model,d.serial_number,d.maintenance_end,COALESCE(NULLIF(p.owner,''),NULLIF(d.owner,''),'') FROM devices d LEFT JOIN projects p ON p.id=d.project_id WHERE d.id=?`, id).Scan(&p, &c, &v, &m, &sn, &end, &owner)
	if e != nil {
		fail(w, 404, "NOT_FOUND", "设备不存在")
		return
	}
	store := push.NewStore(s.db)
	token, e2 := store.ForUser(currentUser(r).Username)
	if e2 != nil || !token.Enabled {
		token = push.Token{}
	}
	if token.ID == 0 {
		// The account has no token of its own, so the fallback token is
		// used, the same way the strategy test does.
		if t, e3 := store.Default(); e3 == nil {
			token = t
		}
	}
	// The text the user confirmed wins over the built-in one.
	title := firstNonEmpty(body.Title, "维保提醒测试")
	content := firstNonEmpty(body.Content, fmt.Sprintf("测试推送｜项目：%s｜客户：%s｜设备：%s %s｜SN：%s｜到期：%s｜负责人：%s", p, c, v, m, sn, end, owner))

	// The message must already be rendered. The dialog renders it through
	// the preview before it sends it, so a marker that is still here means
	// the message was not rendered and would reach the phone as "{{project}}".
	if keys := unresolvedMarkers(title, content); len(keys) > 0 {
		fail(w, 400, "VALIDATION", "消息中还留有未替换的占位符："+strings.Join(keys, "、"))
		return
	}
	msgID, e := s.sendTestPush(r.Context(), token, title, content, currentUser(r).Username, body.Format)
	if e != nil {
		fail(w, 502, "PUSH_FAILED", e.Error())
		return
	}
	ok(w, testPushResult(msgID, s.describeTestPushTarget(r.Context(), token, []string{currentUser(r).Username})))
}
func (s *Server) testStrategyPush(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	var body testPushBody
	_ = decode(r, &body)
	var name, typ, offsetsRaw, msg, titleTemplate, itemTemplate, recipients string
	var horizon int
	var tokenID int64
	var format string
	// Use the live words of a bound template, the same way the list and the
	// scheduler do, so a test push does not send the snapshot left behind
	// when the template was edited.
	e = s.db.QueryRow(`SELECT s.name,s.type,s.offsets,s.horizon_days,
		CASE WHEN t.id IS NOT NULL THEN t.body_template ELSE s.template END,
		CASE WHEN t.id IS NOT NULL THEN t.title_template ELSE s.title_template END,
		CASE WHEN t.id IS NOT NULL THEN t.item_template ELSE s.item_template END,
		s.recipients,COALESCE(s.token_id,0),
		CASE WHEN t.id IS NOT NULL THEN t.format ELSE s.format END
		FROM strategies s LEFT JOIN push_templates t ON t.id=s.template_id WHERE s.id=?`, id).
		Scan(&name, &typ, &offsetsRaw, &horizon, &msg, &titleTemplate, &itemTemplate, &recipients, &tokenID, &format)
	if e != nil {
		fail(w, 404, "NOT_FOUND", "策略不存在")
		return
	}
	targets := []string{}
	_ = json.Unmarshal([]byte(recipients), &targets)
	store := push.NewStore(s.db)
	token := push.Token{}
	if len(targets) > 0 {
		if t, e2 := store.ForUser(targets[0]); e2 == nil && t.Enabled {
			token = t
		}
	}
	if token.ID == 0 && tokenID > 0 {
		if t, e2 := store.Get(tokenID); e2 == nil && t.Enabled {
			token = t
		}
	}
	if token.ID == 0 {
		if t, e2 := store.Default(); e2 == nil {
			token = t
		}
	}

	// The card's "测试推送" sends the message the strategy would really
	// send: the server renders the live template with the current devices,
	// the same way the preview and the scheduler do. An explicit title or
	// content from the editor still wins, so that dialog sends what the
	// user confirmed.
	autoRender := body.AutoRender || (strings.TrimSpace(body.Title) == "" && strings.TrimSpace(body.Content) == "")
	renderedTitle, renderedContent := "", ""
	windowCount := 0
	if autoRender {
		offsets := []int{}
		_ = json.Unmarshal([]byte(offsetsRaw), &offsets)
		if len(offsets) == 0 {
			offsets = template.DefaultOffsets
		}
		widest := 0
		for _, o := range offsets {
			if o > widest {
				widest = o
			}
		}
		if horizon <= 0 {
			horizon = 90
		}
		out, status, err := s.buildStrategyPreview(r, previewRequest{
			Kind: typ, Mode: "real", Title: titleTemplate, Content: msg,
			Item: itemTemplate, Format: format, Offsets: offsets,
			Window: widest, Horizon: horizon,
		})
		if err != nil {
			fail(w, status, previewErrorCode(status), err.Error())
			return
		}
		if strings.TrimSpace(out.Content) == "" {
			fail(w, 400, "VALIDATION", "策略当前没有可推送的消息内容")
			return
		}
		renderedTitle = firstNonEmpty(out.Title, "维保到期提醒")
		renderedContent = out.Content
		windowCount = out.WindowCount
	}
	title := firstNonEmpty(body.Title, renderedTitle, "策略测试："+name)
	content := firstNonEmpty(body.Content, renderedContent, msg)

	// The message must already be rendered. The dialog renders it through
	// the preview before it sends it, so a marker that is still here means
	// the message was not rendered and would reach the phone as "{{project}}".
	if keys := unresolvedMarkers(title, content); len(keys) > 0 {
		fail(w, 400, "VALIDATION", "消息中还留有未替换的占位符："+strings.Join(keys, "、"))
		return
	}
	msgID, sendErr := s.sendTestPush(r.Context(), token, title, content, currentUser(r).Username, firstNonEmpty(body.Format, format))
	recipientLabel := currentUser(r).Username
	if len(targets) > 0 {
		recipientLabel = targets[0]
	}
	if token.Kind == push.KindGroup && token.TopicCode != "" {
		recipientLabel = token.TopicCode
	}
	recordID := s.recordTestPush(r.Context(), id, name, "测试推送", token, recipientLabel, title, content, firstNonEmpty(body.Format, format), msgID, sendErr)
	if sendErr != nil {
		fail(w, 502, "PUSH_FAILED", sendErr.Error())
		return
	}
	s.log().Record(systemlog.Entry{
		Level:    systemlog.LevelInfo,
		Category: systemlog.CategoryStrategy,
		Action:   "strategy_test_push",
		Message:  "策略测试推送已发送：" + name,
		Detail:   content,
		Actor:    currentUser(r).Username,
		RefType:  "strategy",
		RefID:    id,
		IP:       clientIP(r.Context()),
	})
	result := testPushResult(msgID, s.describeTestPushTarget(r.Context(), token, targets))
	result["strategy_id"] = id
	result["record_id"] = recordID
	result["recorded"] = recordID > 0
	result["title"] = title
	result["content"] = content
	if autoRender {
		result["window_count"] = windowCount
	}
	ok(w, result)
}

// testDraftStrategyPush sends the message of a strategy that is being
// edited, before it is saved. The text is the one the user confirmed in the
// editor, so that the test shows what the saved strategy would send.
func (s *Server) testDraftStrategyPush(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title      string `json:"title"`
		Content    string `json:"content"`
		Name       string `json:"name"`
		TokenID    int64  `json:"token_id"`
		Recipients string `json:"recipients"`
		// Format is the way the message is written: html, txt or markdown.
		Format string `json:"format"`
		// StrategyID is set when the editor was opened for an existing
		// strategy, so the test push is listed in that strategy's records.
		StrategyID int64 `json:"strategy_id"`
	}
	if decode(r, &body) != nil {
		fail(w, 400, "BAD_REQUEST", "请求格式错误")
		return
	}
	if strings.TrimSpace(body.Content) == "" {
		fail(w, 400, "VALIDATION", "消息内容不能为空")
		return
	}
	store := push.NewStore(s.db)
	token := push.Token{}
	targets := []string{}
	_ = json.Unmarshal([]byte(body.Recipients), &targets)
	if len(targets) > 0 {
		if t, e := store.ForUser(targets[0]); e == nil && t.Enabled {
			token = t
		}
	}
	if token.ID == 0 && body.TokenID > 0 {
		if t, e := store.Get(body.TokenID); e == nil && t.Enabled {
			token = t
		}
	}
	if token.ID == 0 {
		if t, e := store.Default(); e == nil {
			token = t
		}
	}
	title := firstNonEmpty(body.Title, "策略测试")

	// The message must already be rendered. The editor renders it through
	// the preview before it sends it, so a marker that is still here means
	// the message was not rendered and would reach the phone as "{{project}}".
	if keys := unresolvedMarkers(title, body.Content); len(keys) > 0 {
		fail(w, 400, "VALIDATION", "消息中还留有未替换的占位符："+strings.Join(keys, "、"))
		return
	}
	msgID, sendErr := s.sendTestPush(r.Context(), token, title, body.Content, currentUser(r).Username, body.Format)
	// A draft test of an existing strategy is recorded against it, so the
	// "测试当前内容" button leaves a row in "查看推送记录" too. A brand new
	// strategy has no row to link yet, so only the system log keeps it.
	recordID := int64(0)
	if body.StrategyID > 0 {
		strategyName := ""
		if queryErr := s.db.QueryRow(`SELECT name FROM strategies WHERE id=?`, body.StrategyID).Scan(&strategyName); queryErr == nil {
			recipientLabel := currentUser(r).Username
			if len(targets) > 0 {
				recipientLabel = targets[0]
			}
			if token.Kind == push.KindGroup && token.TopicCode != "" {
				recipientLabel = token.TopicCode
			}
			recordID = s.recordTestPush(r.Context(), body.StrategyID, strategyName, "测试推送（编辑界面）", token, recipientLabel, title, body.Content, body.Format, msgID, sendErr)
		}
	}
	if sendErr != nil {
		fail(w, 502, "PUSH_FAILED", sendErr.Error())
		return
	}
	s.log().Record(systemlog.Entry{
		Level:    systemlog.LevelInfo,
		Category: systemlog.CategoryStrategy,
		Action:   "strategy_draft_test_push",
		Message:  "策略草稿测试推送已发送：" + firstNonEmpty(body.Name, "未命名策略"),
		Detail:   title + "｜" + body.Content,
		Actor:    currentUser(r).Username,
		IP:       clientIP(r.Context()),
	})
	result := testPushResult(msgID, s.describeTestPushTarget(r.Context(), token, targets))
	result["strategy_id"] = body.StrategyID
	result["record_id"] = recordID
	result["recorded"] = recordID > 0
	ok(w, result)
}

func importErrorSummary(errors []importexport.RowError) string {
	const maxDetails = 10
	var summary strings.Builder
	for i, item := range errors {
		if i == maxDetails {
			fmt.Fprintf(&summary, "\n其余 %d 条错误未写入日志", len(errors)-maxDetails)
			break
		}
		fmt.Fprintf(&summary, "第 %d 行：%s\n", item.Number, item.Message)
	}
	return strings.TrimSpace(summary.String())
}
