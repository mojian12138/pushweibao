package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/cron"
	"maintenance-reminder/internal/push"
	"maintenance-reminder/internal/secrets"
	"maintenance-reminder/internal/systemlog"
	"maintenance-reminder/internal/template"
)

type Project struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Customer       string `json:"customer"`
	Contact        string `json:"contact"`
	CustomerPhone  string `json:"customer_phone"`
	Notes          string `json:"notes"`
	ContractNo     string `json:"contract_no"`
	Owner          string `json:"owner"`
	PartnerType    string `json:"partner_type"`
	PartnerCompany string `json:"partner_company"`
	PartnerContact string `json:"partner_contact"`
	PartnerPhone   string `json:"partner_phone"`
	DeviceCount    int    `json:"device_count,omitempty"`
	NearestDue     string `json:"nearest_due,omitempty"`
}

// ProjectInfo is the project record as it travels with a device: the device
// page shows and edits the customer and partner details of the project
// without needing a second lookup.
type ProjectInfo struct {
	ID             int64  `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	Customer       string `json:"customer"`
	Contact        string `json:"contact"`
	CustomerPhone  string `json:"customer_phone"`
	Notes          string `json:"notes"`
	ContractNo     string `json:"contract_no"`
	Owner          string `json:"owner"`
	PartnerType    string `json:"partner_type"`
	PartnerCompany string `json:"partner_company"`
	PartnerContact string `json:"partner_contact"`
	PartnerPhone   string `json:"partner_phone"`
}

func (p *ProjectInfo) trim() {
	p.Name = strings.TrimSpace(p.Name)
	p.Customer = strings.TrimSpace(p.Customer)
	p.Contact = strings.TrimSpace(p.Contact)
	p.CustomerPhone = strings.TrimSpace(p.CustomerPhone)
	p.Notes = strings.TrimSpace(p.Notes)
	p.ContractNo = strings.TrimSpace(p.ContractNo)
	p.Owner = strings.TrimSpace(p.Owner)
	p.PartnerType = strings.TrimSpace(p.PartnerType)
	p.PartnerCompany = strings.TrimSpace(p.PartnerCompany)
	p.PartnerContact = strings.TrimSpace(p.PartnerContact)
	p.PartnerPhone = strings.TrimSpace(p.PartnerPhone)
}

func (p *ProjectInfo) hasData() bool {
	if p == nil {
		return false
	}
	p.trim()
	return p.Customer != "" || p.Contact != "" || p.CustomerPhone != "" || p.Notes != "" ||
		p.ContractNo != "" || p.Owner != "" || p.PartnerType != "" || p.PartnerCompany != "" ||
		p.PartnerContact != "" || p.PartnerPhone != ""
}

// MaintenanceCost is one maintenance visit of a device: the first visit,
// the second and so on, with the amount agreed for it. Seq is the order of
// the visit; amount is stored in cents and returned as a two-decimal number.
type MaintenanceCost struct {
	Seq    int     `json:"seq"`
	Amount float64 `json:"amount"`
	Note   string  `json:"note,omitempty"`
}

type Device struct {
	ID        int64  `json:"id"`
	ProjectID FlexID `json:"project_id"`
	Project   string `json:"project,omitempty"`
	// ProjectName is the form-friendly project field: a name creates or
	// finds the project, and an empty name means the device is a single
	// purchase with no project at all.
	ProjectName      string            `json:"project_name,omitempty"`
	Customer         string            `json:"customer,omitempty"`
	Vendor           string            `json:"vendor"`
	Model            string            `json:"model"`
	Serial           string            `json:"serial_number"`
	Start            string            `json:"maintenance_start"`
	End              string            `json:"maintenance_end"`
	Status           string            `json:"status"`
	Notes            string            `json:"notes"`
	Owner            string            `json:"owner"`
	ContractNo       string            `json:"contract_no"`
	StrategyOverride int               `json:"strategy_override"`
	Remaining        int               `json:"remaining_days"`
	MaintenanceCosts []MaintenanceCost `json:"maintenance_costs"`
	MaintenanceTotal float64           `json:"maintenance_total"`
	ProjectInfo      *ProjectInfo      `json:"project_info,omitempty"`
	Followup         *RenewalFollowup  `json:"followup,omitempty"`
}

const maxMaintenanceCosts = 100

// centsOfAmount turns a yuan amount into cents, refusing more precision
// than money has so a typo cannot silently round a price.
func centsOfAmount(v float64) (int64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("金额无效")
	}
	if v < 0 {
		return 0, fmt.Errorf("金额不能为负数")
	}
	scaled := v * 100
	cents := math.Round(scaled)
	if math.Abs(scaled-cents) > 1e-4 {
		return 0, fmt.Errorf("金额最多保留两位小数")
	}
	if cents > 1e11 {
		return 0, fmt.Errorf("金额过大")
	}
	return int64(cents), nil
}

func maintenanceTotal(costs []MaintenanceCost) float64 {
	var cents int64
	for _, c := range costs {
		if n, e := centsOfAmount(c.Amount); e == nil {
			cents += n
		}
	}
	return float64(cents) / 100
}

func validateMaintenanceCosts(costs []MaintenanceCost) error {
	if len(costs) > maxMaintenanceCosts {
		return fmt.Errorf("维保金额最多填写 %d 次", maxMaintenanceCosts)
	}
	for i := range costs {
		costs[i].Seq = i + 1
		costs[i].Note = strings.TrimSpace(costs[i].Note)
		cents, e := centsOfAmount(costs[i].Amount)
		if e != nil {
			return fmt.Errorf("第 %d 次维保%s", i+1, e.Error())
		}
		costs[i].Amount = float64(cents) / 100
	}
	return nil
}

func insertMaintenanceCosts(ctx context.Context, tx *sql.Tx, deviceID int64, costs []MaintenanceCost) error {
	for i, c := range costs {
		cents := int64(math.Round(c.Amount * 100))
		if _, e := tx.ExecContext(ctx, `INSERT INTO device_maintenance_costs(device_id,seq,amount_cents,note) VALUES(?,?,?,?)`, deviceID, i+1, cents, c.Note); e != nil {
			return e
		}
	}
	return nil
}

func (s *Server) loadMaintenanceCosts(ctx context.Context, ids []int64) (map[int64][]MaintenanceCost, error) {
	out := map[int64][]MaintenanceCost{}
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		marks := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			marks[i] = "?"
			args[i] = id
		}
		rows, e := s.db.QueryContext(ctx, `SELECT device_id,seq,amount_cents,note FROM device_maintenance_costs WHERE device_id IN (`+strings.Join(marks, ",")+`) ORDER BY device_id,seq`, args...)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var id, cents int64
			var seq int
			var c MaintenanceCost
			var note string
			if e = rows.Scan(&id, &seq, &cents, &note); e != nil {
				rows.Close()
				return nil, e
			}
			c = MaintenanceCost{Seq: seq, Amount: float64(cents) / 100, Note: note}
			out[id] = append(out[id], c)
		}
		if e = rows.Err(); e != nil {
			rows.Close()
			return nil, e
		}
		rows.Close()
	}
	return out, nil
}

func fillMaintenanceCosts(d *Device, costs map[int64][]MaintenanceCost) {
	list := costs[d.ID]
	if list == nil {
		list = []MaintenanceCost{}
	}
	d.MaintenanceCosts = list
	d.MaintenanceTotal = maintenanceTotal(list)
}

func nullableProjectID(id FlexID) any {
	if id <= 0 {
		return nil
	}
	return int64(id)
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// loadProjectInfo reads the whole project record of a device.
func loadProjectInfo(ctx context.Context, q rowQueryer, id int64) (*ProjectInfo, error) {
	p := &ProjectInfo{}
	err := q.QueryRowContext(ctx, `SELECT id,name,customer,contact,customer_phone,notes,contract_no,owner,partner_type,partner_company,partner_contact,partner_phone FROM projects WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.Customer, &p.Contact, &p.CustomerPhone, &p.Notes, &p.ContractNo, &p.Owner, &p.PartnerType, &p.PartnerCompany, &p.PartnerContact, &p.PartnerPhone)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func saveProjectInfo(ctx context.Context, tx *sql.Tx, id int64, info *ProjectInfo) error {
	info.trim()
	_, err := tx.ExecContext(ctx, `UPDATE projects SET customer=?,contact=?,customer_phone=?,notes=?,contract_no=?,owner=?,partner_type=?,partner_company=?,partner_contact=?,partner_phone=? WHERE id=?`,
		info.Customer, info.Contact, info.CustomerPhone, info.Notes, info.ContractNo, info.Owner, info.PartnerType, info.PartnerCompany, info.PartnerContact, info.PartnerPhone, id)
	return err
}

func insertProject(ctx context.Context, tx *sql.Tx, name string, info *ProjectInfo) (int64, error) {
	if info == nil {
		info = &ProjectInfo{}
	}
	info.trim()
	res, err := tx.ExecContext(ctx, `INSERT INTO projects(name,customer,contact,customer_phone,notes,contract_no,owner,partner_type,partner_company,partner_contact,partner_phone) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		name, info.Customer, info.Contact, info.CustomerPhone, info.Notes, info.ContractNo, info.Owner, info.PartnerType, info.PartnerCompany, info.PartnerContact, info.PartnerPhone)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// resolveDeviceProject turns either an existing project id or a project
// name typed in the device form into the project the device belongs to.
// When the form carries project_info it also saves the customer and partner
// details, for a new project or an existing one alike. A blank name leaves
// the device standalone, the way a single purchase has no project.
func resolveDeviceProject(ctx context.Context, tx *sql.Tx, d *Device) error {
	info := d.ProjectInfo
	if info != nil {
		info.trim()
	}
	name := strings.TrimSpace(d.ProjectName)
	if d.ProjectID <= 0 && name == "" && info != nil {
		name = info.Name
	}
	var projectID int64
	if d.ProjectID > 0 {
		projectID = int64(d.ProjectID)
		var existingName string
		e := tx.QueryRowContext(ctx, `SELECT name FROM projects WHERE id=?`, projectID).Scan(&existingName)
		if e == sql.ErrNoRows {
			return fmt.Errorf("所属项目不存在")
		}
		if e != nil {
			return e
		}
		if info != nil {
			if e = saveProjectInfo(ctx, tx, projectID, info); e != nil {
				return e
			}
		}
	} else if name != "" {
		e := tx.QueryRowContext(ctx, `SELECT id FROM projects WHERE lower(trim(name))=lower(?) ORDER BY id LIMIT 1`, name).Scan(&projectID)
		if e == sql.ErrNoRows {
			projectID, e = insertProject(ctx, tx, name, info)
			if e != nil {
				return e
			}
		} else if e != nil {
			return e
		} else if info != nil {
			if e = saveProjectInfo(ctx, tx, projectID, info); e != nil {
				return e
			}
		}
	} else {
		if info != nil && info.hasData() {
			return fmt.Errorf("填写项目信息时项目名称必填")
		}
		d.ProjectID = 0
		d.Project = ""
		d.Customer = ""
		d.ProjectInfo = nil
		return nil
	}
	loaded, e := loadProjectInfo(ctx, tx, projectID)
	if e != nil {
		return e
	}
	d.ProjectID = FlexID(projectID)
	d.Project = loaded.Name
	d.Customer = loaded.Customer
	d.ProjectInfo = loaded
	return nil
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, err := s.db.Query(`SELECT p.id,p.name,p.customer,p.contact,p.customer_phone,p.notes,p.contract_no,p.owner,p.partner_type,p.partner_company,p.partner_contact,p.partner_phone,COUNT(d.id),COALESCE(MIN(CASE WHEN d.status='active' THEN d.maintenance_end END),'') FROM projects p LEFT JOIN devices d ON d.project_id=p.id WHERE (?='' OR p.name LIKE ? OR p.customer LIKE ? OR p.contact LIKE ? OR p.customer_phone LIKE ? OR p.partner_company LIKE ? OR p.partner_contact LIKE ? OR p.owner LIKE ?) GROUP BY p.id ORDER BY p.name`,
		q, "%"+q+"%", "%"+q+"%", "%"+q+"%", "%"+q+"%", "%"+q+"%", "%"+q+"%", "%"+q+"%")
	if err != nil {
		errorResponse(w, err)
		return
	}
	defer rows.Close()
	out := []Project{}
	isAdmin := currentUser(r).Role == "admin"
	for rows.Next() {
		var p Project
		if err = rows.Scan(&p.ID, &p.Name, &p.Customer, &p.Contact, &p.CustomerPhone, &p.Notes, &p.ContractNo, &p.Owner, &p.PartnerType, &p.PartnerCompany, &p.PartnerContact, &p.PartnerPhone, &p.DeviceCount, &p.NearestDue); err != nil {
			errorResponse(w, err)
			return
		}
		if !isAdmin {
			redactProjectForViewer(&p)
		}
		out = append(out, p)
	}
	if err = rows.Err(); err != nil {
		errorResponse(w, err)
		return
	}
	ok(w, out)
}
func trimProjectFields(p *Project) {
	p.Name = strings.TrimSpace(p.Name)
	p.Customer = strings.TrimSpace(p.Customer)
	p.Contact = strings.TrimSpace(p.Contact)
	p.CustomerPhone = strings.TrimSpace(p.CustomerPhone)
	p.Notes = strings.TrimSpace(p.Notes)
	p.ContractNo = strings.TrimSpace(p.ContractNo)
	p.Owner = strings.TrimSpace(p.Owner)
	p.PartnerType = strings.TrimSpace(p.PartnerType)
	p.PartnerCompany = strings.TrimSpace(p.PartnerCompany)
	p.PartnerContact = strings.TrimSpace(p.PartnerContact)
	p.PartnerPhone = strings.TrimSpace(p.PartnerPhone)
}

// isUniqueProjectNameError reports whether the case-insensitive project
// name index rejected a duplicate.
func isUniqueProjectNameError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") && strings.Contains(msg, "projects.name")
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var p Project
	if decode(r, &p) != nil || strings.TrimSpace(p.Name) == "" {
		fail(w, 400, "VALIDATION", "项目名必填")
		return
	}
	trimProjectFields(&p)
	res, err := s.db.Exec(`INSERT INTO projects(name,customer,contact,customer_phone,notes,contract_no,owner,partner_type,partner_company,partner_contact,partner_phone) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		p.Name, p.Customer, p.Contact, p.CustomerPhone, p.Notes, p.ContractNo, p.Owner, p.PartnerType, p.PartnerCompany, p.PartnerContact, p.PartnerPhone)
	if err != nil {
		if isUniqueProjectNameError(err) {
			fail(w, 400, "VALIDATION", "项目名称已存在")
			return
		}
		errorResponse(w, err)
		return
	}
	p.ID, _ = res.LastInsertId()
	s.auditMutation(r, systemlog.CategoryData, "project_created", "project", p.ID, fmt.Sprintf("项目=%s 客户=%s 联系人=%s 负责人=%s", p.Name, p.Customer, p.Contact, p.Owner))
	writeJSON(w, 201, envelope{OK: true, Data: p})
}
func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var p Project
	if e != nil || decode(r, &p) != nil || strings.TrimSpace(p.Name) == "" {
		fail(w, 400, "VALIDATION", "项目数据无效")
		return
	}
	trimProjectFields(&p)
	res, err := s.db.Exec(`UPDATE projects SET name=?,customer=?,contact=?,customer_phone=?,notes=?,contract_no=?,owner=?,partner_type=?,partner_company=?,partner_contact=?,partner_phone=? WHERE id=?`,
		p.Name, p.Customer, p.Contact, p.CustomerPhone, p.Notes, p.ContractNo, p.Owner, p.PartnerType, p.PartnerCompany, p.PartnerContact, p.PartnerPhone, id)
	if err != nil {
		if isUniqueProjectNameError(err) {
			fail(w, 400, "VALIDATION", "项目名称已存在")
			return
		}
		errorResponse(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", "项目不存在")
		return
	}
	p.ID = id
	s.auditMutation(r, systemlog.CategoryData, "project_updated", "project", id, fmt.Sprintf("项目=%s 客户=%s 联系人=%s 负责人=%s", p.Name, p.Customer, p.Contact, p.Owner))
	ok(w, p)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	deleteByID(w, r, s, "projects", "项目")
}
func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	params := r.URL.Query()
	q := strings.TrimSpace(params.Get("q"))
	project := params.Get("project_id")
	status := params.Get("status")
	bucket := strings.TrimSpace(params.Get("bucket"))
	vendor := strings.TrimSpace(params.Get("vendor"))
	from, to := params.Get("from"), params.Get("to")
	now := s.businessNow()
	today := now.Format("2006-01-02")
	query := `SELECT d.id,COALESCE(d.project_id,0),COALESCE(p.name,''),COALESCE(p.customer,''),d.vendor,d.model,d.serial_number,d.maintenance_start,d.maintenance_end,d.status,d.notes,d.owner,d.contract_no,d.strategy_override,CAST(julianday(d.maintenance_end)-julianday(?) AS INTEGER),
		COALESCE(p.contact,''),COALESCE(p.customer_phone,''),COALESCE(p.owner,''),COALESCE(p.contract_no,''),COALESCE(p.partner_type,''),COALESCE(p.partner_company,''),COALESCE(p.partner_contact,''),COALESCE(p.partner_phone,''),COALESCE(p.notes,'')
		FROM devices d LEFT JOIN projects p ON p.id=d.project_id WHERE 1=1`
	countFrom := ` FROM devices d LEFT JOIN projects p ON p.id=d.project_id WHERE 1=1`
	args := []any{today}
	if project != "" {
		switch project {
		case "none", "null", "0":
			query += ` AND d.project_id IS NULL`
			countFrom += ` AND d.project_id IS NULL`
		default:
			query += ` AND d.project_id=?`
			countFrom += ` AND d.project_id=?`
			args = append(args, project)
		}
	}
	if status != "" {
		query += ` AND d.status=?`
		countFrom += ` AND d.status=?`
		args = append(args, status)
	}
	if vendor != "" {
		query += ` AND d.vendor LIKE ?`
		countFrom += ` AND d.vendor LIKE ?`
		args = append(args, "%"+vendor+"%")
	}
	if from != "" {
		query += ` AND d.maintenance_end>=?`
		countFrom += ` AND d.maintenance_end>=?`
		args = append(args, from)
	}
	if to != "" {
		query += ` AND d.maintenance_end<=?`
		countFrom += ` AND d.maintenance_end<=?`
		args = append(args, to)
	}
	bucketClause := ""
	switch bucket {
	case "overdue", "expired":
		bucketClause = ` AND d.status='active' AND d.maintenance_end<?`
		args = append(args, today)
	case "due30", "soon30":
		bucketClause = ` AND d.status='active' AND d.maintenance_end>=? AND d.maintenance_end<=date(?,'+30 day')`
		args = append(args, today, today)
	case "due31_90":
		bucketClause = ` AND d.status='active' AND d.maintenance_end>date(?,'+30 day') AND d.maintenance_end<=date(?,'+90 day')`
		args = append(args, today, today)
	case "soon90":
		bucketClause = ` AND d.status='active' AND d.maintenance_end>=? AND d.maintenance_end<=date(?,'+90 day')`
		args = append(args, today, today)
	case "safe":
		bucketClause = ` AND d.status='active' AND d.maintenance_end>date(?,'+90 day')`
		args = append(args, today)
	case "active":
		bucketClause = ` AND d.status='active' AND d.maintenance_end>=?`
		args = append(args, today)
	case "renewed":
		bucketClause = ` AND d.status='renewed'`
	case "retired":
		bucketClause = ` AND d.status='retired'`
	}
	query += bucketClause
	countFrom += bucketClause
	if q != "" {
		like := "%" + q + "%"
		cols := []string{"d.vendor", "d.model", "d.serial_number", "p.name", "p.customer", "p.contact", "p.customer_phone", "d.owner", "p.owner", "d.contract_no", "p.contract_no", "d.notes", "p.notes", "p.partner_type", "p.partner_company", "p.partner_contact", "p.partner_phone"}
		parts := make([]string, 0, len(cols))
		for _, col := range cols {
			parts = append(parts, col+" LIKE ?")
			args = append(args, like)
		}
		clause := ` AND (` + strings.Join(parts, " OR ") + `)`
		query += clause
		countFrom += clause
	}
	orderBy, orderArgs := deviceOrder(params.Get("sort"), today)
	query += orderBy
	queryArgs := append(append([]any{}, args...), orderArgs...)

	paged := params.Get("paged") == "1" || params.Get("page") != "" || params.Get("limit") != "" || params.Get("page_size") != ""
	limit, offset, page := 20, 0, 1
	if paged {
		limit = 20
		if raw := firstNonEmpty(params.Get("page_size"), params.Get("limit")); raw != "" {
			if n, e := strconv.Atoi(raw); e == nil && n > 0 {
				limit = n
			}
		}
		if limit > 200 {
			limit = 200
		}
		if raw := params.Get("offset"); raw != "" {
			if n, e := strconv.Atoi(raw); e == nil && n > 0 {
				offset = n
			}
		}
		if raw := params.Get("page"); raw != "" {
			if n, e := strconv.Atoi(raw); e == nil && n > 1 {
				page = n
				offset = (n - 1) * limit
			}
		} else {
			page = offset/limit + 1
		}
		query += ` LIMIT ? OFFSET ?`
		queryArgs = append(queryArgs, limit, offset)
	}

	rows, err := s.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		errorResponse(w, err)
		return
	}
	out := []Device{}
	ids := []int64{}
	for rows.Next() {
		var d Device
		var contact, customerPhone, projectOwner, projectContract, partnerType, partnerCompany, partnerContact, partnerPhone, projectNotes string
		if err = rows.Scan(&d.ID, (*int64)(&d.ProjectID), &d.Project, &d.Customer, &d.Vendor, &d.Model, &d.Serial, &d.Start, &d.End, &d.Status, &d.Notes, &d.Owner, &d.ContractNo, &d.StrategyOverride, &d.Remaining,
			&contact, &customerPhone, &projectOwner, &projectContract, &partnerType, &partnerCompany, &partnerContact, &partnerPhone, &projectNotes); err != nil {
			rows.Close()
			errorResponse(w, err)
			return
		}
		if d.ProjectID > 0 {
			d.ProjectInfo = &ProjectInfo{ID: int64(d.ProjectID), Name: d.Project, Customer: d.Customer, Contact: contact, CustomerPhone: customerPhone, Notes: projectNotes, ContractNo: projectContract, Owner: projectOwner, PartnerType: partnerType, PartnerCompany: partnerCompany, PartnerContact: partnerContact, PartnerPhone: partnerPhone}
		}
		out = append(out, d)
		ids = append(ids, d.ID)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		errorResponse(w, err)
		return
	}
	// Close the rows before reading the related records: the database has a
	// single connection, so a second query while the rows are open would
	// wait on itself.
	rows.Close()
	costs, err := s.loadMaintenanceCosts(ctx, ids)
	if err != nil {
		errorResponse(w, err)
		return
	}
	followups, err := s.loadFollowups(ctx, ids)
	if err != nil {
		errorResponse(w, err)
		return
	}
	isAdmin := currentUser(r).Role == "admin"
	for i := range out {
		fillMaintenanceCosts(&out[i], costs)
		if f := followups[out[i].ID]; f != nil {
			out[i].Followup = f
		}
		if !isAdmin {
			redactDeviceForViewer(&out[i])
		}
	}
	if !paged {
		ok(w, out)
		return
	}
	var counts struct {
		Total, Active, Overdue, Due30, Renewed, Retired int
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(status='active'),0),
		COALESCE(SUM(status='active' AND maintenance_end<?),0),
		COALESCE(SUM(status='active' AND maintenance_end>=? AND maintenance_end<=date(?,'+30 day')),0),
		COALESCE(SUM(status='renewed'),0),
		COALESCE(SUM(status='retired'),0)`+countFrom, append([]any{today, today, today}, args[1:]...)...).
		Scan(&counts.Total, &counts.Active, &counts.Overdue, &counts.Due30, &counts.Renewed, &counts.Retired)
	if err != nil {
		errorResponse(w, err)
		return
	}
	ok(w, map[string]any{
		"items":     out,
		"total":     counts.Total,
		"limit":     limit,
		"offset":    offset,
		"page":      page,
		"page_size": limit,
		"has_more":  offset+len(out) < counts.Total,
		"summary": map[string]int{
			"total": counts.Total, "active": counts.Active, "overdue": counts.Overdue,
			"due_30_days": counts.Due30, "renewed": counts.Renewed, "retired": counts.Retired,
		},
	})
}

// deviceOrder maps the sort parameter to a whitelisted SQL clause. The
// argument list for date comparisons is returned separately so it can be
// appended after the arguments of the filter.
func deviceOrder(sort string, today string) (string, []any) {
	switch strings.TrimSpace(sort) {
	case "end_desc", "remaining_desc":
		return ` ORDER BY d.maintenance_end DESC,d.id DESC`, nil
	case "project":
		return ` ORDER BY COALESCE(p.name,'') COLLATE NOCASE,d.maintenance_end,d.id`, nil
	case "customer":
		return ` ORDER BY COALESCE(p.customer,'') COLLATE NOCASE,d.maintenance_end,d.id`, nil
	case "vendor":
		return ` ORDER BY d.vendor COLLATE NOCASE,d.model COLLATE NOCASE,d.id`, nil
	case "owner":
		return ` ORDER BY COALESCE(NULLIF(p.owner,''),NULLIF(d.owner,''),'') COLLATE NOCASE,d.maintenance_end,d.id`, nil
	case "status":
		return ` ORDER BY d.status COLLATE NOCASE,d.maintenance_end,d.id`, nil
	case "priority", "urgency":
		return ` ORDER BY CASE WHEN d.status='active' AND d.maintenance_end<? THEN 0 WHEN d.status='active' AND d.maintenance_end<=date(?,'+7 day') THEN 1 WHEN d.status='active' AND d.maintenance_end<=date(?,'+30 day') THEN 2 WHEN d.status='active' AND d.maintenance_end<=date(?,'+90 day') THEN 3 ELSE 4 END,d.maintenance_end,d.id`, []any{today, today, today, today}
	default:
		return ` ORDER BY d.maintenance_end,d.id`, nil
	}
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request) {
	var d Device
	if decode(r, &d) != nil {
		fail(w, 400, "BAD_REQUEST", "请求格式错误")
		return
	}
	if err := validateDevice(&d); err != nil {
		fail(w, 400, "VALIDATION", err.Error())
		return
	}
	if d.Followup != nil {
		if err := normalizeFollowup(d.Followup); err != nil {
			fail(w, 400, "VALIDATION", err.Error())
			return
		}
	}
	tx, e := s.db.BeginTx(r.Context(), nil)
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer tx.Rollback()
	if e = resolveDeviceProject(r.Context(), tx, &d); e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	res, err := tx.ExecContext(r.Context(), `INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes,owner,contract_no,strategy_override) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, nullableProjectID(d.ProjectID), d.Vendor, d.Model, d.Serial, d.Start, d.End, d.Status, d.Notes, d.Owner, d.ContractNo, d.StrategyOverride)
	if err != nil {
		if isUniqueDeviceError(err) {
			fail(w, 400, "VALIDATION", "SN 已存在：同一项目下或单采设备之间的 SN 不能重复")
			return
		}
		errorResponse(w, err)
		return
	}
	d.ID, _ = res.LastInsertId()
	if err = insertMaintenanceCosts(r.Context(), tx, d.ID, d.MaintenanceCosts); err != nil {
		errorResponse(w, err)
		return
	}
	if d.Followup != nil {
		if err = saveFollowup(r.Context(), tx, d.ID, d.Followup); err != nil {
			errorResponse(w, err)
			return
		}
		d.Followup.DeviceID = d.ID
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	fillMaintenanceCosts(&d, map[int64][]MaintenanceCost{d.ID: d.MaintenanceCosts})
	s.auditMutation(r, systemlog.CategoryData, "device_created", "device", d.ID, fmt.Sprintf("项目=%s 厂商=%s 型号=%s SN=%s 到期=%s 状态=%s 维保次数=%d 维保总额=%.2f", projectLogName(d.Project), d.Vendor, d.Model, d.Serial, d.End, d.Status, len(d.MaintenanceCosts), d.MaintenanceTotal))
	writeJSON(w, 201, envelope{OK: true, Data: d})
}

func isUniqueDeviceError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") && strings.Contains(msg, "serial_number")
}

// projectLogName names a standalone device in the log without showing an
// empty project.
func projectLogName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "单采"
	}
	return name
}

// getDevice returns one device with its project, so that the test push can
// show the data of that device.
func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	var d Device
	var contact, customerPhone, projectOwner, projectContract, partnerType, partnerCompany, partnerContact, partnerPhone, projectNotes string
	e = s.db.QueryRow(`SELECT d.id,COALESCE(d.project_id,0),COALESCE(p.name,''),COALESCE(p.customer,''),d.vendor,d.model,d.serial_number,d.maintenance_start,d.maintenance_end,d.status,d.notes,d.owner,d.contract_no,d.strategy_override,
		COALESCE(p.contact,''),COALESCE(p.customer_phone,''),COALESCE(p.owner,''),COALESCE(p.contract_no,''),COALESCE(p.partner_type,''),COALESCE(p.partner_company,''),COALESCE(p.partner_contact,''),COALESCE(p.partner_phone,''),COALESCE(p.notes,'')
		FROM devices d LEFT JOIN projects p ON p.id=d.project_id WHERE d.id=?`, id).Scan(&d.ID, (*int64)(&d.ProjectID), &d.Project, &d.Customer, &d.Vendor, &d.Model, &d.Serial, &d.Start, &d.End, &d.Status, &d.Notes, &d.Owner, &d.ContractNo, &d.StrategyOverride,
		&contact, &customerPhone, &projectOwner, &projectContract, &partnerType, &partnerCompany, &partnerContact, &partnerPhone, &projectNotes)
	if e != nil {
		fail(w, 404, "NOT_FOUND", "设备不存在")
		return
	}
	if d.ProjectID > 0 {
		d.ProjectInfo = &ProjectInfo{ID: int64(d.ProjectID), Name: d.Project, Customer: d.Customer, Contact: contact, CustomerPhone: customerPhone, Notes: projectNotes, ContractNo: projectContract, Owner: projectOwner, PartnerType: partnerType, PartnerCompany: partnerCompany, PartnerContact: partnerContact, PartnerPhone: partnerPhone}
	}
	d.Remaining = s.daysUntil(d.End)
	costs, e := s.loadMaintenanceCosts(r.Context(), []int64{id})
	if e != nil {
		errorResponse(w, e)
		return
	}
	fillMaintenanceCosts(&d, costs)
	followups, e := s.loadFollowups(r.Context(), []int64{id})
	if e != nil {
		errorResponse(w, e)
		return
	}
	if f := followups[id]; f != nil {
		d.Followup = f
	}
	if currentUser(r).Role != "admin" {
		redactDeviceForViewer(&d)
	}
	ok(w, d)
}

func (s *Server) updateDevice(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var d Device
	if e != nil || decode(r, &d) != nil {
		fail(w, 400, "BAD_REQUEST", "设备数据无效")
		return
	}
	// A request that does not mention the maintenance amounts (a status
	// change from an older page or a script) keeps the amounts already
	// stored. An explicit empty list clears them.
	if d.MaintenanceCosts == nil {
		existing, loadErr := s.loadMaintenanceCosts(r.Context(), []int64{id})
		if loadErr != nil {
			errorResponse(w, loadErr)
			return
		}
		if list := existing[id]; list != nil {
			d.MaintenanceCosts = list
		} else {
			d.MaintenanceCosts = []MaintenanceCost{}
		}
	}
	if err := validateDevice(&d); err != nil {
		fail(w, 400, "VALIDATION", err.Error())
		return
	}
	if d.Followup != nil {
		if err := normalizeFollowup(d.Followup); err != nil {
			fail(w, 400, "VALIDATION", err.Error())
			return
		}
	}
	tx, e := s.db.BeginTx(r.Context(), nil)
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer tx.Rollback()
	if e = resolveDeviceProject(r.Context(), tx, &d); e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	// Device-level owner/contract_no are legacy columns: the project form is
	// the single editor for owner and contract number now, so a request that
	// leaves them empty keeps whatever an older build stored.
	res, err := tx.ExecContext(r.Context(), `UPDATE devices SET project_id=?,vendor=?,model=?,serial_number=?,maintenance_start=?,maintenance_end=?,status=?,notes=?,owner=CASE WHEN ?<>'' THEN ? ELSE owner END,contract_no=CASE WHEN ?<>'' THEN ? ELSE contract_no END,strategy_override=? WHERE id=?`, nullableProjectID(d.ProjectID), d.Vendor, d.Model, d.Serial, d.Start, d.End, d.Status, d.Notes, d.Owner, d.Owner, d.ContractNo, d.ContractNo, d.StrategyOverride, id)
	if err != nil {
		if isUniqueDeviceError(err) {
			fail(w, 400, "VALIDATION", "SN 已存在：同一项目下或单采设备之间的 SN 不能重复")
			return
		}
		errorResponse(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", "设备不存在")
		return
	}
	if _, e = tx.ExecContext(r.Context(), `DELETE FROM device_maintenance_costs WHERE device_id=?`, id); e != nil {
		errorResponse(w, e)
		return
	}
	if e = insertMaintenanceCosts(r.Context(), tx, id, d.MaintenanceCosts); e != nil {
		errorResponse(w, e)
		return
	}
	if d.Followup != nil {
		if e = saveFollowup(r.Context(), tx, id, d.Followup); e != nil {
			errorResponse(w, e)
			return
		}
		d.Followup.DeviceID = id
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	d.ID = id
	fillMaintenanceCosts(&d, map[int64][]MaintenanceCost{id: d.MaintenanceCosts})
	s.auditMutation(r, systemlog.CategoryData, "device_updated", "device", id, fmt.Sprintf("项目=%s 厂商=%s 型号=%s SN=%s 到期=%s 状态=%s 策略覆盖=%d 维保次数=%d 维保总额=%.2f", projectLogName(d.Project), d.Vendor, d.Model, d.Serial, d.End, d.Status, d.StrategyOverride, len(d.MaintenanceCosts), d.MaintenanceTotal))
	ok(w, d)
}
func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	deleteByID(w, r, s, "devices", "设备")
}
func deleteByID(w http.ResponseWriter, r *http.Request, s *Server, table, label string) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	objectName := ""
	if table == "projects" {
		_ = s.db.QueryRow(`SELECT name FROM projects WHERE id=?`, id).Scan(&objectName)
	}
	if table == "devices" {
		_ = s.db.QueryRow(`SELECT serial_number FROM devices WHERE id=?`, id).Scan(&objectName)
	}
	res, err := s.db.Exec(`DELETE FROM `+table+` WHERE id=?`, id)
	if err != nil {
		errorResponse(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", label+"不存在")
		return
	}
	s.auditMutation(r, systemlog.CategoryData, "record_deleted", strings.ToLower(label), id, fmt.Sprintf("%s=%s", label, objectName))
	ok(w, map[string]bool{"deleted": true})
}

// FlexID accepts a JSON number or a numeric string (the HTML form sends strings).
type FlexID int64

func (f *FlexID) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	switch v := raw.(type) {
	case nil:
		*f = 0
	case json.Number:
		// An id is a whole number. Rejecting a fractional or out-of-range
		// value here keeps a bad request from silently pointing at a
		// different project after the float is truncated.
		parsed, err := strconv.ParseInt(v.String(), 10, 64)
		if err != nil {
			return fmt.Errorf("项目编号无效")
		}
		*f = FlexID(parsed)
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			*f = 0
			return nil
		}
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("项目编号无效")
		}
		*f = FlexID(parsed)
	default:
		return fmt.Errorf("项目编号无效")
	}
	return nil
}

func validateDevice(d *Device) error {
	d.Vendor = strings.TrimSpace(d.Vendor)
	d.Model = strings.TrimSpace(d.Model)
	d.Serial = strings.TrimSpace(d.Serial)
	d.Notes = strings.TrimSpace(d.Notes)
	d.Owner = strings.TrimSpace(d.Owner)
	d.ContractNo = strings.TrimSpace(d.ContractNo)
	d.ProjectName = strings.TrimSpace(d.ProjectName)
	if d.ProjectID < 0 {
		return fmt.Errorf("项目编号无效")
	}
	if d.Vendor == "" || d.Model == "" || d.Serial == "" {
		return fmt.Errorf("厂商、型号和 SN 必填")
	}
	a, e := parseFlexibleDate(d.Start)
	if e != nil {
		return fmt.Errorf("维保开始日期格式应为 YYYY-MM-DD 或 YYYY/M/D")
	}
	b, e := parseFlexibleDate(d.End)
	if e != nil || b.Before(a) {
		return fmt.Errorf("维保结束日期无效")
	}
	d.Start, d.End = a.Format("2006-01-02"), b.Format("2006-01-02")
	d.Status = defaultStatus(strings.TrimSpace(d.Status))
	if d.Status != "active" && d.Status != "renewed" && d.Status != "retired" {
		return fmt.Errorf("设备状态无效")
	}
	if e = validateMaintenanceCosts(d.MaintenanceCosts); e != nil {
		return e
	}
	d.MaintenanceTotal = maintenanceTotal(d.MaintenanceCosts)
	return nil
}

func parseFlexibleDate(v string) (time.Time, error) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{"2006-01-02", "2006/1/2", "2006-1-2", "2006/01/02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("日期格式无效: %q", v)
}
func defaultStatus(v string) string {
	if v == "" {
		return "active"
	}
	return v
}
func mustLocation(name string) *time.Location {
	l, e := time.LoadLocation(name)
	if e != nil {
		return time.Local
	}
	return l
}

// StrategyLastPush is the latest queued message of a strategy, so the
// strategy card can show whether the last run succeeded and when.
type StrategyLastPush struct {
	Status    string `json:"status"`
	At        string `json:"at"`
	Trigger   string `json:"trigger,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	Error     string `json:"last_error,omitempty"`
}

type Strategy struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	// Builtin marks the strategies seeded by the program. They can be reset
	// to their default settings; user-written strategies cannot.
	Builtin        bool     `json:"builtin"`
	Sort           int      `json:"sort_order"`
	Offsets        []int    `json:"offsets"`
	MonthlyDay     int      `json:"monthly_day"`
	Horizon        int      `json:"horizon_days"`
	CycleThreshold int      `json:"cycle_threshold"`
	CycleInterval  int      `json:"cycle_interval"`
	Template       string   `json:"template"`
	TitleTemplate  string   `json:"title_template"`
	ItemTemplate   string   `json:"item_template"`
	Recipients     []string `json:"recipients"`
	TokenID        int64    `json:"token_id"`
	// Format is the way the message is written: html, txt or markdown. It
	// also decides which PushPlus template the message is sent with.
	Format string `json:"format"`
	// CronExpr is the schedule the strategy fires on. An empty expression
	// keeps the trigger of the type: the milestone fires when a device
	// reaches a node, the monthly one fires on its monthly day.
	CronExpr string `json:"cron_expr"`
	// Describe names the schedule in plain words, so the list can show it
	// without the interface parsing the expression again.
	Describe string `json:"cron_describe,omitempty"`
	// TemplateID points at the message template the strategy sends. The
	// words of the message live with the template, so the strategies stay
	// small: a name, a trigger and a template.
	TemplateID int64 `json:"template_id"`
	// TemplateName is the name of the template the strategy points at, for
	// the list to show.
	TemplateName string `json:"template_name,omitempty"`
	// Preview is the body rendered with the sample data, so that the list
	// shows the layout of the message instead of its source.
	Preview string `json:"preview"`
	// NextFire is the next time the explicit schedule fires, computed in
	// the configured timezone. Empty for an interval-only strategy.
	NextFire string `json:"next_fire,omitempty"`
	// ResolvedRecipients is the concrete list of accounts the strategy
	// reaches. An empty recipients setting means every active account, so
	// the list is filled in for the card and the test dialog.
	ResolvedRecipients []string `json:"resolved_recipients"`
	// LastPush is the latest queued message this strategy produced.
	LastPush *StrategyLastPush `json:"last_push,omitempty"`
	// NextFires lists the next three fires of the schedule, so the card and
	// the editor can show when it will run and warn about two strategies
	// firing on the same minute.
	NextFires []string `json:"next_fires"`
	// TokenName is the name of the push token the strategy points at, for
	// the card to show which channel it uses.
	TokenName string `json:"token_name,omitempty"`
	// TokenIssue explains why the chosen token cannot be used (deleted,
	// disabled or expired), so the page can ask for a fix instead of
	// silently falling back to another token.
	TokenIssue string `json:"token_issue,omitempty"`
	// RecipientIssue explains why the strategy reaches nobody or names an
	// account that does not exist / is disabled.
	RecipientIssue string `json:"recipient_issue,omitempty"`
}

// strategySampleBody renders the body of a strategy with the sample data, so
// that the list can show the message the way it will look instead of the
// template source.
//
// What the template asks for decides the layout, because a strategy may point
// at a template written for another kind. A body that asks for a summary is
// laid out as a summary even when the strategy carries a milestone trigger,
// which is the whole point of the templates being shared.
func strategySampleBody(s *Server, x Strategy) string {
	device := template.SampleDevice()
	items := template.SampleMilestoneItems(x.Format)
	if template.AsksForSummary(x.Template) {
		return template.RenderAny(x.Template, device, 30, items, sampleSummary(x.Format, x.ItemTemplate, s.currentMonth()))
	}
	if template.KnownMarker(x.Template, "milestone_items") {
		return template.RenderAny(x.Template, device, 30, items, template.Summary{Device: device, Days: 30, Count: 1})
	}
	return template.RenderAny(x.Template, device, 30, "", template.Summary{})
}

// sampleSummary lays out the summary a preview shows: two devices about to
// expire and one already overdue, so that both blocks are visible.
func sampleSummary(format, itemTemplate, month string) template.Summary {
	if strings.TrimSpace(itemTemplate) == "" {
		itemTemplate = template.DefaultItemFor(format)
	}
	device := template.SampleDevice()
	overdue := device
	overdue.End = "2026-10-01"
	rows := []template.SummaryRow{
		{Device: device, Days: 30},
		{Device: device, Days: 7},
		{Device: overdue, Days: -5},
	}
	upcomingSection, expiredSection := template.BuildSummaryBlocks(format, itemTemplate, rows)
	upcomingLines, expiredLines := template.BuildSummaryLines(itemTemplate, rows)
	return template.Summary{
		Month:           month,
		Count:           2,
		Items:           upcomingLines,
		Expired:         expiredLines,
		ExpiredCount:    1,
		UpcomingSection: upcomingSection,
		ExpiredSection:  expiredSection,
		Device:          device,
		Days:            30,
	}
}

// nextFireTimes returns up to n fires of a cron expression in the given
// location, starting after now. The first item is the next fire.
func nextFireTimes(expr string, now time.Time, loc *time.Location, n int) []string {
	expr = strings.TrimSpace(expr)
	if expr == "" || n <= 0 {
		return []string{}
	}
	sched, err := cron.Parse(expr)
	if err != nil {
		return []string{}
	}
	out := []string{}
	cursor := now.In(loc)
	for i := 0; i < n; i++ {
		fire := sched.Next(cursor)
		if fire.IsZero() {
			break
		}
		out = append(out, fire.In(loc).Format("2006-01-02 15:04"))
		cursor = fire
	}
	return out
}

// tokenState is the subset of a push token the strategy list needs to tell
// whether it can be used.
type tokenState struct {
	Name      string
	Enabled   bool
	ExpiresAt string
}

// strategyTokenIssue describes why a chosen token is unusable, empty when it
// is fine. The scheduler falls back to the account binding or the default
// token when the chosen one is missing or disabled, so the message names the
// fallback rather than claiming no push will happen.
func strategyTokenIssue(tok tokenState, found bool, today string) string {
	if !found {
		return "所选推送令牌不存在，将回退到账号绑定或默认令牌；请到系统设置重新选择"
	}
	if !tok.Enabled {
		return "所选推送令牌已停用，将回退到账号绑定或默认令牌；请到系统设置启用该令牌或改选其他渠道"
	}
	expires := strings.TrimSpace(tok.ExpiresAt)
	if expires != "" && len(expires) >= 10 && expires[:10] < today {
		return "所选推送令牌已于 " + expires[:10] + " 过期；请到系统设置更新令牌"
	}
	return ""
}

func (s *Server) listStrategies(w http.ResponseWriter, r *http.Request) {
	// The words of a bound template travel with the strategy through one
	// LEFT JOIN. A query inside the row loop would need a second database
	// connection while the outer rows still hold the only one, and the
	// whole server would wait on itself.
	rows, e := s.db.Query(`SELECT s.id,s.name,s.type,s.enabled,s.sort_order,s.offsets,s.monthly_day,s.horizon_days,s.cycle_threshold,s.cycle_interval,s.template,s.title_template,s.item_template,s.recipients,COALESCE(s.token_id,0),s.format,COALESCE(s.cron_expr,''),COALESCE(s.template_id,0),s.builtin,
		COALESCE(t.name,''),COALESCE(t.format,''),COALESCE(t.title_template,''),COALESCE(t.body_template,''),COALESCE(t.item_template,'')
		FROM strategies s LEFT JOIN push_templates t ON t.id=s.template_id ORDER BY s.sort_order,s.id`)
	if e != nil {
		errorResponse(w, e)
		return
	}
	out := []Strategy{}
	for rows.Next() {
		var x Strategy
		var enabled, builtin int
		var offsets, recipients string
		var tName, tFormat, tTitle, tBody, tItem string
		if e = rows.Scan(&x.ID, &x.Name, &x.Type, &enabled, &x.Sort, &offsets, &x.MonthlyDay, &x.Horizon, &x.CycleThreshold, &x.CycleInterval, &x.Template, &x.TitleTemplate, &x.ItemTemplate, &recipients, &x.TokenID, &x.Format, &x.CronExpr, &x.TemplateID, &builtin,
			&tName, &tFormat, &tTitle, &tBody, &tItem); e != nil {
			rows.Close()
			errorResponse(w, e)
			return
		}
		if strings.TrimSpace(x.CronExpr) != "" {
			x.Describe = cron.Describe(x.CronExpr)
		}
		// A strategy that points at a living template sends the words of
		// that template, so the list shows them and the preview renders
		// them. The trigger type stays the one of the strategy: a template
		// written for another kind is allowed, and only its words travel.
		if x.TemplateID > 0 && tName != "" {
			x.TemplateName = tName
			x.Format = template.NormalizeFormat(tFormat)
			x.TitleTemplate = tTitle
			x.Template = tBody
			x.ItemTemplate = tItem
		}
		x.Enabled = enabled == 1
		x.Builtin = builtin == 1
		_ = json.Unmarshal([]byte(offsets), &x.Offsets)
		_ = json.Unmarshal([]byte(recipients), &x.Recipients)
		x.Format = template.NormalizeFormat(x.Format)
		x.Preview = template.RenderAsHTML(x.Format, strategySampleBody(s, x))
		x.ResolvedRecipients = []string{}
		x.NextFires = []string{}
		out = append(out, x)
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		errorResponse(w, e)
		return
	}
	rows.Close()

	// Resolve the recipient list, the next fire time and the latest push
	// once the outer rows are closed: SQLite has a single connection here.
	activeUsers := []string{}
	userState := map[string]bool{}
	userRows, err := s.db.Query(`SELECT username,active FROM users ORDER BY username,id`)
	if err == nil {
		for userRows.Next() {
			var name string
			var active int
			if userRows.Scan(&name, &active) == nil {
				userState[name] = active == 1
				if active == 1 {
					activeUsers = append(activeUsers, name)
				}
			}
		}
		userRows.Close()
	}
	tokens := map[int64]tokenState{}
	tokenRows, err := s.db.Query(`SELECT id,name,enabled,COALESCE(expires_at,'') FROM push_tokens`)
	if err == nil {
		for tokenRows.Next() {
			var id int64
			var t tokenState
			var enabled int
			if tokenRows.Scan(&id, &t.Name, &enabled, &t.ExpiresAt) == nil {
				t.Enabled = enabled == 1
				tokens[id] = t
			}
		}
		tokenRows.Close()
	}
	lastPushes := map[int64]StrategyLastPush{}
	lastRows, err := s.db.Query(`SELECT o.strategy_id,o.status,COALESCE(NULLIF(o.sent_at,''),o.created_at),o.trigger_point,o.recipient,o.last_error
		FROM notification_outbox o
		JOIN (SELECT MAX(id) AS id FROM notification_outbox WHERE strategy_id IS NOT NULL GROUP BY strategy_id) latest ON latest.id=o.id`)
	if err == nil {
		for lastRows.Next() {
			var id int64
			var item StrategyLastPush
			if lastRows.Scan(&id, &item.Status, &item.At, &item.Trigger, &item.Recipient, &item.Error) == nil {
				lastPushes[id] = item
			}
		}
		lastRows.Close()
	}
	loc := mustLocation(s.timezone())
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	for i := range out {
		if len(out[i].Recipients) == 0 {
			out[i].ResolvedRecipients = append([]string{}, activeUsers...)
			if len(out[i].ResolvedRecipients) == 0 {
				out[i].RecipientIssue = "没有可用的接收账号：请到系统设置启用至少一个账号，或在编辑策略中填写接收账号"
			}
		} else {
			out[i].ResolvedRecipients = append([]string{}, out[i].Recipients...)
			missing := []string{}
			for _, name := range out[i].Recipients {
				active, exists := userState[name]
				if !exists {
					missing = append(missing, name+"（不存在）")
				} else if !active {
					missing = append(missing, name+"（已停用）")
				}
			}
			if len(missing) > 0 {
				out[i].RecipientIssue = "以下接收账号不存在或已停用：" + strings.Join(missing, "、") + "；请修改接收账号或启用这些账号"
			}
		}
		if strings.TrimSpace(out[i].CronExpr) != "" {
			out[i].NextFires = nextFireTimes(out[i].CronExpr, now, loc, 3)
			if len(out[i].NextFires) > 0 {
				out[i].NextFire = out[i].NextFires[0]
			}
		}
		if out[i].TokenID > 0 {
			tok, found := tokens[out[i].TokenID]
			if found {
				out[i].TokenName = tok.Name
			}
			if issue := strategyTokenIssue(tok, found, today); issue != "" {
				out[i].TokenIssue = issue
			}
		}
		if item, ok := lastPushes[out[i].ID]; ok {
			copyItem := item
			out[i].LastPush = &copyItem
		}
	}
	ok(w, out)
}
func (s *Server) saveStrategy(w http.ResponseWriter, r *http.Request, id int64, create bool) {
	var x Strategy
	if decode(r, &x) != nil || strings.TrimSpace(x.Name) == "" {
		fail(w, 400, "VALIDATION", "策略名称必填")
		return
	}
	x.Name = strings.TrimSpace(x.Name)
	if x.Type != "milestone" && x.Type != "monthly" && x.Type != "cycle" {
		fail(w, 400, "VALIDATION", "策略类型无效")
		return
	}
	if x.MonthlyDay < 0 || x.MonthlyDay > 28 {
		fail(w, 400, "VALIDATION", "每月推送日期仅支持 1-28 日，避免小月没有该日")
		return
	}
	// A strategy that points at a template sends the words of that
	// template. The template may have been written for another kind: the
	// trigger of the strategy is what decides when the message goes out,
	// and the renderer fills whatever markers the template asks for. The
	// kind of the template therefore does not overwrite the type of the
	// strategy.
	if x.TemplateID > 0 {
		var format, title, body, item string
		if e := s.db.QueryRow(`SELECT format,title_template,body_template,item_template FROM push_templates WHERE id=?`, x.TemplateID).Scan(&format, &title, &body, &item); e != nil {
			fail(w, 400, "VALIDATION", "所选模板不存在")
			return
		}
		x.Format = format
		x.TitleTemplate = title
		x.Template = body
		x.ItemTemplate = item
	}
	// A template that uses a marker the type does not support is rejected
	// here, so that a message that would go out half empty never reaches
	// the queue.
	if e := template.Validate(x.Type, x.Template, false); e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	if e := template.ValidateTitle(x.TitleTemplate); e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	if x.ItemTemplate != "" {
		if e := template.ValidateItem(x.ItemTemplate); e != nil {
			fail(w, 400, "VALIDATION", e.Error())
			return
		}
	}
	// The schedule of a cron trigger has to be a readable expression, so a
	// broken one is refused here instead of failing the scan every time.
	x.CronExpr = strings.TrimSpace(x.CronExpr)
	if x.CronExpr != "" {
		if e := cron.Validate(x.CronExpr); e != nil {
			fail(w, 400, "VALIDATION", "触发计划无效："+e.Error())
			return
		}
	}
	// The format decides how the message is written, so an unknown one is
	// refused instead of being sent as plain text. A request that does not
	// name a format gets the default one, so that an old client keeps
	// working.
	if x.Format != "" && !template.ValidFormat(x.Format) {
		fail(w, 400, "VALIDATION", "消息格式无效，可选：html、txt、markdown")
		return
	}
	x.Format = template.NormalizeFormat(x.Format)
	// An empty message gets the ready-made template of the format, so that
	// every format works out of the box.
	if strings.TrimSpace(x.Template) == "" {
		x.Template = template.DefaultBodyFor(x.Format, x.Type)
	}
	if strings.TrimSpace(x.TitleTemplate) == "" {
		x.TitleTemplate = template.DefaultTitleFor(x.Format, x.Type)
	}
	if x.Type == "monthly" && strings.TrimSpace(x.ItemTemplate) == "" {
		x.ItemTemplate = template.DefaultItemFor(x.Format)
	}
	// The numbers a strategy needs have sensible defaults, so the editor of
	// a strategy only has to carry a name, a trigger and a template. The
	// offsets default to the five tiers, the horizon to the widest offset.
	if len(x.Offsets) == 0 {
		x.Offsets = []int{90, 60, 30, 7, 0}
	}
	if x.Horizon <= 0 {
		widest := 0
		for _, o := range x.Offsets {
			if o > widest {
				widest = o
			}
		}
		x.Horizon = widest
	}
	if x.MonthlyDay <= 0 {
		x.MonthlyDay = 1
	}
	if x.CycleThreshold <= 0 {
		x.CycleThreshold = 30
	}
	if x.CycleInterval <= 0 {
		x.CycleInterval = 7
	}
	off, _ := json.Marshal(x.Offsets)
	rec, _ := json.Marshal(x.Recipients)
	if create {
		res, e := s.db.Exec(`INSERT INTO strategies(name,type,enabled,sort_order,offsets,monthly_day,horizon_days,cycle_threshold,cycle_interval,template,title_template,item_template,recipients,token_id,format,cron_expr,template_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, x.Name, x.Type, boolInt(x.Enabled), x.Sort, string(off), x.MonthlyDay, x.Horizon, x.CycleThreshold, x.CycleInterval, x.Template, x.TitleTemplate, x.ItemTemplate, string(rec), nullInt(x.TokenID), x.Format, x.CronExpr, x.TemplateID)
		if e != nil {
			errorResponse(w, e)
			return
		}
		x.ID, _ = res.LastInsertId()
		s.auditMutation(r, systemlog.CategoryStrategy, "strategy_created", "strategy", x.ID, fmt.Sprintf("策略=%s 类型=%s 启用=%t 接收人=%s", x.Name, x.Type, x.Enabled, strings.Join(x.Recipients, ",")))
	} else {
		res, e := s.db.Exec(`UPDATE strategies SET name=?,type=?,enabled=?,sort_order=?,offsets=?,monthly_day=?,horizon_days=?,cycle_threshold=?,cycle_interval=?,template=?,title_template=?,item_template=?,recipients=?,token_id=?,format=?,cron_expr=?,template_id=? WHERE id=?`, x.Name, x.Type, boolInt(x.Enabled), x.Sort, string(off), x.MonthlyDay, x.Horizon, x.CycleThreshold, x.CycleInterval, x.Template, x.TitleTemplate, x.ItemTemplate, string(rec), nullInt(x.TokenID), x.Format, x.CronExpr, x.TemplateID, id)
		if e != nil {
			errorResponse(w, e)
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			fail(w, 404, "NOT_FOUND", "策略不存在")
			return
		}
		x.ID = id
		s.auditMutation(r, systemlog.CategoryStrategy, "strategy_updated", "strategy", id, fmt.Sprintf("策略=%s 类型=%s 启用=%t 接收人=%s", x.Name, x.Type, x.Enabled, strings.Join(x.Recipients, ",")))
	}
	ok(w, x)
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// nullInt maps a zero id to NULL so the foreign key stays optional.
func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}
func (s *Server) reorderStrategies(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if decode(r, &req) != nil || len(req.IDs) == 0 {
		fail(w, 400, "VALIDATION", "策略顺序无效")
		return
	}
	seen := map[int64]bool{}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		errorResponse(w, err)
		return
	}
	defer tx.Rollback()
	var strategyCount int
	if err = tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM strategies`).Scan(&strategyCount); err != nil {
		errorResponse(w, err)
		return
	}
	if len(req.IDs) != strategyCount {
		fail(w, 400, "VALIDATION", "排序必须包含全部策略")
		return
	}
	for i, id := range req.IDs {
		if id <= 0 || seen[id] {
			fail(w, 400, "VALIDATION", "策略顺序包含无效或重复编号")
			return
		}
		seen[id] = true
		res, e := tx.ExecContext(r.Context(), `UPDATE strategies SET sort_order=? WHERE id=?`, (i+1)*10, id)
		if e != nil {
			errorResponse(w, e)
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			fail(w, 400, "VALIDATION", "策略列表已变化，请刷新后重试")
			return
		}
	}
	if err = tx.Commit(); err != nil {
		errorResponse(w, err)
		return
	}
	ok(w, map[string]bool{"reordered": true})
}
func (s *Server) createStrategy(w http.ResponseWriter, r *http.Request) {
	s.saveStrategy(w, r, 0, true)
}
func (s *Server) updateStrategy(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	s.saveStrategy(w, r, id, false)
}
func (s *Server) deleteStrategy(w http.ResponseWriter, r *http.Request) {
	deleteByID(w, r, s, "strategies", "策略")
}

// strategyResetTarget is the default setting of a built-in strategy.
type strategyResetTarget struct {
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	SortOrder    int    `json:"sort_order"`
	CronExpr     string `json:"cron_expr"`
	TemplateID   int64  `json:"template_id"`
	TemplateName string `json:"template_name"`
	Offsets      []int  `json:"offsets"`
	MonthlyDay   int    `json:"monthly_day"`
	Horizon      int    `json:"horizon_days"`
	Threshold    int    `json:"cycle_threshold"`
	Interval     int    `json:"cycle_interval"`
}

// strategyDefaultsFor computes what a built-in strategy of a kind resets to,
// so the reset prompt and the reset endpoint cannot drift apart.
func (s *Server) strategyDefaultsFor(kind string) (strategyResetTarget, string, string, string, string, error) {
	defaults := map[string]struct {
		name      string
		enabled   bool
		sortOrder int
		cron      string
	}{
		"milestone": {"默认里程碑提醒", true, 10, "0 9 * * *"},
		"monthly":   {"月度汇总", true, 20, "0 9 1 * *"},
		"cycle":     {"周期循环提醒", false, 30, ""},
	}[kind]
	if defaults.name == "" {
		return strategyResetTarget{}, "", "", "", "", fmt.Errorf("内置策略类型无效")
	}
	target := strategyResetTarget{
		Name: defaults.name, Enabled: defaults.enabled, SortOrder: defaults.sortOrder,
		CronExpr: defaults.cron, Offsets: []int{90, 60, 30, 7, 0},
		MonthlyDay: 1, Horizon: 90, Threshold: 30, Interval: 7,
	}
	format := template.FormatMarkdown
	title, body, item := defaultTemplateContent(format, kind)
	var templateID int64
	var tName, tFormat, tTitle, tBody, tItem string
	if err := s.db.QueryRow(`SELECT id,name,format,title_template,body_template,item_template FROM push_templates WHERE builtin=1 AND kind=? ORDER BY id LIMIT 1`, kind).Scan(&templateID, &tName, &tFormat, &tTitle, &tBody, &tItem); err == nil {
		format = template.NormalizeFormat(tFormat)
		title, body, item = tTitle, tBody, tItem
		target.TemplateID = templateID
		target.TemplateName = tName
	} else {
		target.TemplateID = 0
	}
	return target, format, title, body, item, nil
}

// resetStrategyPreview returns the defaults a built-in strategy resets to,
// so the confirmation can name every setting that will be restored.
func (s *Server) resetStrategyPreview(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	var kind string
	var builtin int
	if e = s.db.QueryRow(`SELECT type,builtin FROM strategies WHERE id=?`, id).Scan(&kind, &builtin); e != nil {
		fail(w, 404, "NOT_FOUND", "策略不存在")
		return
	}
	if builtin != 1 {
		fail(w, 400, "VALIDATION", "只有内置策略可以重置，自定义策略请手动编辑")
		return
	}
	target, _, _, _, _, e := s.strategyDefaultsFor(kind)
	if e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	ok(w, map[string]any{"defaults": target})
}

// resetStrategy puts a built-in strategy back to the settings shipped with
// the program. Only the seeded strategies carry builtin=1; a user-written
// strategy is refused instead of being overwritten.
func (s *Server) resetStrategy(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	var kind string
	var builtin int
	if e = s.db.QueryRow(`SELECT type,builtin FROM strategies WHERE id=?`, id).Scan(&kind, &builtin); e != nil {
		fail(w, 404, "NOT_FOUND", "策略不存在")
		return
	}
	if builtin != 1 {
		fail(w, 400, "VALIDATION", "只有内置策略可以重置，自定义策略请手动编辑")
		return
	}
	target, format, title, body, item, e := s.strategyDefaultsFor(kind)
	if e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	offsets, _ := json.Marshal(target.Offsets)
	recipients, _ := json.Marshal([]string{})
	res, e := s.db.Exec(`UPDATE strategies SET name=?,enabled=?,sort_order=?,offsets=?,monthly_day=?,horizon_days=?,cycle_threshold=?,cycle_interval=?,template=?,title_template=?,item_template=?,recipients=?,token_id=NULL,format=?,cron_expr=?,template_id=? WHERE id=?`,
		target.Name, boolInt(target.Enabled), target.SortOrder, string(offsets), target.MonthlyDay, target.Horizon, target.Threshold, target.Interval, body, title, item, string(recipients), format, target.CronExpr, target.TemplateID, id)
	if e != nil {
		errorResponse(w, e)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", "策略不存在")
		return
	}
	s.auditMutation(r, systemlog.CategoryStrategy, "strategy_reset", "strategy", id, fmt.Sprintf("策略=%s 类型=%s 时间=%s 模板ID=%d", target.Name, kind, target.CronExpr, target.TemplateID))
	ok(w, map[string]any{"reset": true, "name": target.Name, "type": kind, "cron_expr": target.CronExpr, "template_id": target.TemplateID, "defaults": target})
}

// listStrategyNotifications returns the push records of one strategy, so
// the card can link straight to the messages that strategy produced.
func (s *Server) listStrategyNotifications(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil || id <= 0 {
		fail(w, 400, "BAD_REQUEST", "策略编号无效")
		return
	}
	rows, e := s.db.Query(`SELECT id,COALESCE(strategy_id,0),project_name,strategy_name,trigger_point,channel,recipient,title,message,status,last_error,created_at,sent_at,token_name,channel_detail,msg_id,attempts,next_attempt
		FROM notification_outbox WHERE strategy_id=? ORDER BY id DESC LIMIT 200`, id)
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer rows.Close()
	cols := []string{"id", "strategy_id", "project", "strategy", "trigger", "channel", "recipient", "title", "message", "status", "error", "created_at", "sent_at", "token_name", "channel_detail", "msg_id", "attempts", "next_attempt"}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			errorResponse(w, e)
			return
		}
		m := map[string]any{}
		for i, k := range cols {
			m[k] = vals[i]
		}
		out = append(out, m)
	}
	if e = rows.Err(); e != nil {
		errorResponse(w, e)
		return
	}
	ok(w, out)
}
func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	query := `SELECT id,COALESCE(strategy_id,0),project_name,strategy_name,trigger_point,channel,recipient,title,message,status,last_error,created_at,sent_at,token_name,channel_detail,msg_id,attempts,next_attempt FROM notification_outbox`
	args := []any{}
	if raw := strings.TrimSpace(r.URL.Query().Get("strategy_id")); raw != "" {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || id <= 0 {
			fail(w, 400, "VALIDATION", "策略编号无效")
			return
		}
		query += ` WHERE strategy_id=?`
		args = append(args, id)
	}
	query += ` ORDER BY id DESC LIMIT 500`
	rows, e := s.db.Query(query, args...)
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer rows.Close()
	cols := []string{"id", "strategy_id", "project", "strategy", "trigger", "channel", "recipient", "title", "message", "status", "error", "created_at", "sent_at", "token_name", "channel_detail", "msg_id", "attempts", "next_attempt"}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			errorResponse(w, e)
			return
		}
		m := map[string]any{}
		for i, k := range cols {
			m[k] = vals[i]
		}
		out = append(out, m)
	}
	ok(w, out)
}
func (s *Server) retryNotification(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		fail(w, 400, "BAD_REQUEST", "编号无效")
		return
	}
	// The attempt counter is reset as well, otherwise the automatic retry
	// limit would immediately park the message again without sending it.
	res, e := s.db.Exec(`UPDATE notification_outbox SET status='pending',next_attempt=CURRENT_TIMESTAMP,last_error='',attempts=0 WHERE id=? AND status!='sent'`, id)
	if e != nil {
		errorResponse(w, e)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "NOT_FOUND", "可重推记录不存在")
		return
	}
	s.auditMutation(r, systemlog.CategoryPush, "notification_retry_queued", "outbox", id, "管理员手动重试已排队")
	ok(w, map[string]bool{"queued": true})
}
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	rows, e := s.db.Query(`SELECT u.id,u.username,u.role,u.active,u.must_change_password,u.created_at,COALESCE(u.push_token_id,0),COALESCE(t.name,'') FROM users u LEFT JOIN push_tokens t ON t.id=u.push_token_id ORDER BY u.id`)
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var name, role, created, tokenName string
		var active, must int
		var tokenID int64
		if e = rows.Scan(&id, &name, &role, &active, &must, &created, &tokenID, &tokenName); e != nil {
			errorResponse(w, e)
			return
		}
		out = append(out, map[string]any{"id": id, "username": name, "role": role, "active": active == 1, "must_change_password": must == 1, "created_at": created, "push_token_id": tokenID, "push_token_name": tokenName})
	}
	ok(w, out)
}
func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
		Token    string `json:"pushplus_token"`
		TokenID  int64  `json:"push_token_id"`
	}
	if decode(r, &x) != nil || strings.TrimSpace(x.Username) == "" {
		fail(w, 400, "VALIDATION", "账号名必填")
		return
	}
	// Login looks the account up by the trimmed name, so a name with
	// surrounding whitespace could never be signed in to. The rules match the
	// first-run setup prompt.
	x.Username = strings.TrimSpace(x.Username)
	if len(x.Username) > 64 || strings.ContainsAny(x.Username, " \t\r\n") {
		fail(w, 400, "VALIDATION", "用户名不能包含空白且不能超过 64 个字符")
		return
	}
	if x.Role != "admin" && x.Role != "viewer" {
		fail(w, 400, "VALIDATION", "角色无效")
		return
	}
	hash, e := auth.HashPassword(x.Password)
	if e != nil {
		fail(w, 400, "WEAK_PASSWORD", e.Error())
		return
	}
	storedToken, e := secrets.Encrypt(x.Token)
	if e != nil {
		errorResponse(w, e)
		return
	}
	res, e := s.db.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,pushplus_token,push_token_id) VALUES(?,?,?,1,?,?)`, x.Username, hash, x.Role, storedToken, nullInt(x.TokenID))
	if e != nil {
		if msg := strings.ToLower(e.Error()); strings.Contains(msg, "unique constraint") && strings.Contains(msg, "users.username") {
			fail(w, 400, "VALIDATION", "账号名已存在")
			return
		}
		errorResponse(w, e)
		return
	}
	id, _ := res.LastInsertId()
	s.auditMutation(r, systemlog.CategoryAuth, "user_created", "user", id, fmt.Sprintf("账号=%s 角色=%s", x.Username, x.Role))
	writeJSON(w, 201, envelope{OK: true, Data: map[string]any{"id": id, "username": x.Username, "role": x.Role}})
}
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var x struct {
		Active   *bool   `json:"active"`
		Password string  `json:"password"`
		Token    *string `json:"pushplus_token"`
		TokenID  *int64  `json:"push_token_id"`
		Role     string  `json:"role"`
	}
	if e != nil || decode(r, &x) != nil {
		fail(w, 400, "BAD_REQUEST", "账号数据无效")
		return
	}
	if id == currentUser(r).ID && x.Active != nil && !*x.Active {
		fail(w, 400, "VALIDATION", "不能停用当前账号")
		return
	}
	if x.Role != "" && x.Role != "admin" && x.Role != "viewer" {
		fail(w, 400, "VALIDATION", "角色无效")
		return
	}
	tx, e := s.db.Begin()
	if e != nil {
		errorResponse(w, e)
		return
	}
	var existing int
	if e = tx.QueryRow(`SELECT COUNT(*) FROM users WHERE id=?`, id).Scan(&existing); e == nil && existing == 0 {
		_ = tx.Rollback()
		fail(w, 404, "NOT_FOUND", "账号不存在")
		return
	}
	if e != nil {
		_ = tx.Rollback()
		errorResponse(w, e)
		return
	}
	if x.Active != nil {
		_, e = tx.Exec(`UPDATE users SET active=? WHERE id=?`, boolInt(*x.Active), id)
	}
	if e == nil && x.Role != "" {
		_, e = tx.Exec(`UPDATE users SET role=? WHERE id=?`, x.Role, id)
	}
	if e == nil && x.Token != nil {
		storedToken := *x.Token
		if storedToken != "" {
			storedToken, e = secrets.Encrypt(storedToken)
		}
		if e == nil {
			_, e = tx.Exec(`UPDATE users SET pushplus_token=? WHERE id=?`, storedToken, id)
		}
	}
	if e == nil && x.TokenID != nil {
		_, e = tx.Exec(`UPDATE users SET push_token_id=? WHERE id=?`, nullInt(*x.TokenID), id)
	}
	revokeSessions := false
	if x.Active != nil && !*x.Active {
		revokeSessions = true
	}
	if e == nil && x.Password != "" {
		var h string
		h, e = auth.HashPassword(x.Password)
		if e == nil {
			_, e = tx.Exec(`UPDATE users SET password_hash=?,must_change_password=1 WHERE id=?`, h, id)
			revokeSessions = true
		}
	}
	if e == nil && revokeSessions {
		// Disabling an account or resetting its password must end every
		// session that was issued with the old credential, including
		// sessions on other devices. The role check already refuses a
		// disabled account, but deleting the sessions also frees them and
		// ensures a reset password cannot be bypassed by a stolen cookie.
		_, e = tx.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	}
	if e != nil {
		_ = tx.Rollback()
		errorResponse(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	changes := []string{}
	if x.Active != nil {
		changes = append(changes, fmt.Sprintf("启用=%t", *x.Active))
	}
	if x.Role != "" {
		changes = append(changes, "角色="+x.Role)
	}
	if x.TokenID != nil {
		changes = append(changes, fmt.Sprintf("令牌ID=%d", *x.TokenID))
	}
	if x.Password != "" {
		changes = append(changes, "密码已重置")
	}
	s.auditMutation(r, systemlog.CategoryAuth, "user_updated", "user", id, strings.Join(changes, "，"))
	ok(w, map[string]bool{"updated": true})
}
func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	var token string
	_ = s.db.QueryRowContext(r.Context(), `SELECT value FROM settings WHERE key='pushplus_token'`).Scan(&token)
	tokens, err := push.NewStore(s.db).List()
	if err != nil {
		errorResponse(w, err)
		return
	}
	enabled := 0
	for _, t := range tokens {
		if t.Enabled {
			enabled++
		}
	}
	defaults := s.pushDefaults(r.Context())
	out := map[string]any{
		"timezone":                  s.timezone(),
		"pushplus_token_configured": token != "" || s.cfg.PushPlusToken != "",
		"pushplus_token":            "",
		"tokens_configured":         len(tokens) > 0,
		"tokens_enabled":            enabled,
		"tokens_total":              len(tokens),
	}
	for k, v := range defaults {
		out["push."+k] = v
	}
	ok(w, out)
}
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Token    string `json:"pushplus_token"`
		Timezone string `json:"timezone"`
		Channel  string `json:"push.channel"`
		Template string `json:"push.template"`
		Option   string `json:"push.option"`
		Callback string `json:"push.callback_url"`
		Timeout  int    `json:"push.timeout_seconds"`
		Retries  int    `json:"push.retry_limit"`
	}
	if decode(r, &x) != nil {
		fail(w, 400, "BAD_REQUEST", "请求格式错误")
		return
	}
	// Validate every field before writing anything, then save the whole
	// form in one transaction. A later field failing must not leave the
	// earlier ones half saved.
	if x.Timezone != "" {
		if _, e := time.LoadLocation(x.Timezone); e != nil {
			fail(w, 400, "VALIDATION", "时区无效")
			return
		}
	}
	if x.Channel != "" && !push.ValidChannel(x.Channel) {
		fail(w, 400, "VALIDATION", "不支持的发送渠道："+x.Channel)
		return
	}
	if x.Template != "" && !push.ValidTemplate(x.Template) {
		fail(w, 400, "VALIDATION", "不支持的消息模板："+x.Template)
		return
	}
	tx, e := s.db.BeginTx(r.Context(), nil)
	if e != nil {
		errorResponse(w, e)
		return
	}
	defer tx.Rollback()
	set := func(key, value string) error {
		_, err := tx.ExecContext(r.Context(), `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
		return err
	}
	write := func(key, value string) bool {
		if err := set(key, value); err != nil {
			errorResponse(w, err)
			return false
		}
		return true
	}
	if x.Timezone != "" && !write("timezone", x.Timezone) {
		return
	}
	if x.Token != "" && !write("pushplus_token", strings.TrimSpace(x.Token)) {
		return
	}
	if x.Channel != "" && !write("push.channel", x.Channel) {
		return
	}
	if x.Template != "" && !write("push.template", x.Template) {
		return
	}
	if !write("push.option", x.Option) || !write("push.callback_url", x.Callback) {
		return
	}
	if x.Timeout > 0 && !write("push.timeout_seconds", strconv.Itoa(x.Timeout)) {
		return
	}
	if x.Retries > 0 && !write("push.retry_limit", strconv.Itoa(x.Retries)) {
		return
	}
	if e = tx.Commit(); e != nil {
		errorResponse(w, e)
		return
	}
	if x.Timezone != "" {
		s.setTimezone(x.Timezone)
	}
	changes := []string{}
	if x.Timezone != "" {
		changes = append(changes, "时区="+x.Timezone)
	}
	if x.Token != "" {
		changes = append(changes, "全局 PushPlus Token 已更新")
	}
	if x.Channel != "" {
		changes = append(changes, "默认渠道="+x.Channel)
	}
	if x.Template != "" {
		changes = append(changes, "默认模板="+x.Template)
	}
	if x.Timeout > 0 {
		changes = append(changes, fmt.Sprintf("超时=%d秒", x.Timeout))
	}
	if x.Retries > 0 {
		changes = append(changes, fmt.Sprintf("重试上限=%d", x.Retries))
	}
	if x.Option != "" {
		changes = append(changes, "渠道选项已更新")
	}
	if x.Callback != "" {
		changes = append(changes, "回调地址已更新")
	}
	if len(changes) > 0 {
		s.auditMutation(r, systemlog.CategorySystem, "settings_updated", "settings", 0, strings.Join(changes, "；"))
	}
	ok(w, map[string]bool{"saved": true})
}

// pushDefaults reads the global push settings with the documented defaults.
func (s *Server) pushDefaults(ctx context.Context) map[string]string {
	out := map[string]string{"template": "html", "channel": "wechat", "timeout_seconds": "15", "retry_limit": "6"}
	rows, err := s.db.QueryContext(ctx, `SELECT key,value FROM settings WHERE key LIKE 'push.%'`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return out
		}
		out[strings.TrimPrefix(k, "push.")] = v
	}
	return out
}

func (s *Server) globalToken(ctx context.Context) string {
	var token string
	if s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='pushplus_token'`).Scan(&token) == nil && strings.TrimSpace(token) != "" {
		return strings.TrimSpace(token)
	}
	return strings.TrimSpace(s.cfg.PushPlusToken)
}

func (s *Server) timezone() string {
	s.tzMu.RLock()
	tz := s.tz
	s.tzMu.RUnlock()
	if strings.TrimSpace(tz) != "" {
		return tz
	}
	return firstNonEmpty(s.cfg.Timezone, "Asia/Shanghai")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
func (s *Server) auditMutation(r *http.Request, category, action, object string, id int64, detail string) {
	_ = s.log().Record(systemlog.Entry{
		Level: systemlog.LevelInfo, Category: category, Action: action,
		Message: fmt.Sprintf("%s #%d %s", object, id, action), Detail: detail,
		Actor: currentUser(r).Username, RefType: object, RefID: id, IP: clientIP(r.Context()),
	})
}

var _ = context.Background
