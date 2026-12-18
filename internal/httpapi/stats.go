package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"maintenance-reminder/internal/systemlog"
)

// businessLocation is the single timezone used by every date calculation,
// chart bucket and monthly report. The timezone saved in the settings table
// wins over the config file, the same way the scheduler decides when a scan
// runs.
func (s *Server) businessLocation() *time.Location {
	return mustLocation(s.timezone())
}

// businessNow returns the current instant in the business timezone.
func (s *Server) businessNow() time.Time {
	return time.Now().In(s.businessLocation())
}

// daysBetween returns whole days from today to end. Both values are dates in
// the form YYYY-MM-DD.
func daysBetween(today, end string) int {
	a, e1 := time.Parse("2006-01-02", end)
	b, e2 := time.Parse("2006-01-02", today)
	if e1 != nil || e2 != nil {
		return 0
	}
	return int(a.Sub(b).Hours() / 24)
}

func dateAddDays(day string, days int) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, days).Format("2006-01-02")
}

// monthSpan returns the first and last date of a YYYY-MM month.
func monthSpan(month string) (string, string, error) {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return "", "", err
	}
	start := t.Format("2006-01-02")
	end := t.AddDate(0, 1, -1).Format("2006-01-02")
	return start, end, nil
}

// monthRange lists n consecutive months starting at the month of today.
func monthRange(today string, n int) []string {
	t, err := time.Parse("2006-01-02", today)
	if err != nil || n <= 0 {
		return []string{}
	}
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, first.AddDate(0, i, 0).Format("2006-01"))
	}
	return out
}

// DashboardSummary is the single, mutually exclusive set of numbers the
// dashboard and the wording of its cards are built from. Every active
// device falls into exactly one of overdue, due_30_days, due_31_90_days or
// safe; renewed and retired devices are counted separately and total is
// all devices.
type DashboardSummary struct {
	Total                 int            `json:"total"`
	Overdue               int            `json:"overdue"`
	Due30                 int            `json:"due_30_days"`
	Due31to90             int            `json:"due_31_90_days"`
	Safe                  int            `json:"safe"`
	Renewed               int            `json:"renewed"`
	Retired               int            `json:"retired"`
	ActiveTotal           int            `json:"active_total"`
	MonthlyDue            int            `json:"monthly_due"`
	MonthlyExpectedAmount float64        `json:"monthly_expected_amount"`
	FollowupCounts        map[string]int `json:"followup_counts"`
	StartOfToday          string         `json:"today"`
	Timezone              string         `json:"timezone"`
	Rules                 string         `json:"rules"`
}

// AttentionItem is one row of the "today's attention" list on the dashboard.
type AttentionItem struct {
	ID            int64            `json:"id"`
	ProjectID     FlexID           `json:"project_id"`
	Project       string           `json:"project"`
	Customer      string           `json:"customer"`
	Contact       string           `json:"contact"`
	CustomerPhone string           `json:"customer_phone,omitempty"`
	Vendor        string           `json:"vendor"`
	Model         string           `json:"model"`
	Serial        string           `json:"serial_number"`
	Start         string           `json:"maintenance_start,omitempty"`
	End           string           `json:"maintenance_end"`
	RemainingDays int              `json:"remaining_days"`
	Status        string           `json:"status"`
	Owner         string           `json:"owner"`
	Followup      *RenewalFollowup `json:"followup,omitempty"`
	Stage         string           `json:"stage"`
	StageLabel    string           `json:"stage_label"`
	Priority      int              `json:"priority"`
	ChaseScript   string           `json:"chase_script,omitempty"`
}

// DashboardData is the payload of GET /api/dashboard: summary cards, the
// first screen of things to handle, and chart series in one response.
type DashboardData struct {
	// Legacy fields kept for older pages and scripts.
	Expired        int              `json:"expired"`
	Within30       int              `json:"within_30_days"`
	Within90       int              `json:"within_90_days"`
	Active         int              `json:"maintenance_active"`
	Vendors        []map[string]any `json:"vendors"`
	Monthly        []map[string]any `json:"monthly"`
	Summary        DashboardSummary `json:"summary"`
	Attention      []AttentionItem  `json:"attention"`
	System         any              `json:"system,omitempty"`
	AttentionLimit int              `json:"attention_limit"`
	ServerTime     string           `json:"server_time"`
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.businessNow()
	today := now.Format("2006-01-02")
	tzName := s.timezone()
	month := now.Format("2006-01")
	monthStart, monthEnd, _ := monthSpan(month)

	var sum DashboardSummary
	err := s.db.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN status='active' AND maintenance_end<? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='active' AND maintenance_end>=? AND maintenance_end<=date(?,'+30 day') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='active' AND maintenance_end>date(?,'+30 day') AND maintenance_end<=date(?,'+90 day') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='active' AND maintenance_end>date(?,'+90 day') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='renewed' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='retired' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='active' THEN 1 ELSE 0 END),0)
		FROM devices`, today, today, today, today, today, today).Scan(
		&sum.Total, &sum.Overdue, &sum.Due30, &sum.Due31to90, &sum.Safe, &sum.Renewed, &sum.Retired, &sum.ActiveTotal)
	if err != nil {
		errorResponse(w, err)
		return
	}
	sum.StartOfToday = today
	sum.Timezone = tzName
	sum.Rules = "按维保结束日与今天比较：已过期、30 天内到期、31–90 天内到期、90 天以后四类互不重复；已续保和已下架单独统计。"
	sum.FollowupCounts = map[string]int{"not_contacted": 0, "contacted": 0, "quoting": 0, "renewed": 0, "abandoned": 0}

	// Follow-up state counts and the expected renewal amount of the current
	// month live in one query so a dashboard call never opens nested rows.
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(f.status,'not_contacted'),COUNT(*),COALESCE(SUM(f.estimated_amount_cents),0)
		FROM devices d LEFT JOIN renewal_followups f ON f.device_id=d.id
		WHERE d.status='active' GROUP BY COALESCE(f.status,'not_contacted')`)
	if err != nil {
		errorResponse(w, err)
		return
	}
	for rows.Next() {
		var st string
		var n int
		var cents int64
		if err = rows.Scan(&st, &n, &cents); err != nil {
			rows.Close()
			errorResponse(w, err)
			return
		}
		sum.FollowupCounts[st] = n
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		errorResponse(w, err)
		return
	}
	rows.Close()

	var expectedCents int64
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE((SELECT SUM(f.estimated_amount_cents) FROM renewal_followups f JOIN devices d2 ON d2.id=f.device_id
			WHERE d2.status='active' AND d2.maintenance_end>=? AND d2.maintenance_end<=? AND f.status<>'abandoned'),0)
		FROM devices d WHERE d.status='active' AND d.maintenance_end>=? AND d.maintenance_end<=?`,
		monthStart, monthEnd, monthStart, monthEnd).Scan(&sum.MonthlyDue, &expectedCents); err != nil {
		errorResponse(w, err)
		return
	}
	sum.MonthlyExpectedAmount = float64(expectedCents) / 100

	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("attention_limit")); raw != "" {
		if n, e := strconv.Atoi(raw); e == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	attention, err := s.attentionList(ctx, today, limit, currentUser(r))
	if err != nil {
		errorResponse(w, err)
		return
	}

	vendors, err := s.vendorBreakdown(ctx)
	if err != nil {
		errorResponse(w, err)
		return
	}
	monthly, err := s.monthlyBreakdown(ctx, today)
	if err != nil {
		errorResponse(w, err)
		return
	}

	data := DashboardData{
		Expired:        sum.Overdue,
		Within30:       sum.Due30,
		Within90:       sum.Due30 + sum.Due31to90,
		Active:         sum.Due30 + sum.Due31to90 + sum.Safe,
		Vendors:        vendors,
		Monthly:        monthly,
		Summary:        sum,
		Attention:      attention,
		AttentionLimit: limit,
		ServerTime:     now.Format(time.RFC3339),
	}
	if currentUser(r).Role == "admin" {
		data.System = s.statusSummary(ctx, r)
	}
	ok(w, data)
}

// attentionList returns the devices a person should look at first: overdue
// devices first, then within 7 days, then 30 days, then 90 days. A device
// that is already renewed or taken off the list is never in it.
func (s *Server) attentionList(ctx context.Context, today string, limit int, user User) ([]AttentionItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,COALESCE(d.project_id,0),COALESCE(p.name,''),COALESCE(p.customer,''),COALESCE(p.contact,''),COALESCE(p.customer_phone,''),
		d.vendor,d.model,d.serial_number,d.maintenance_start,d.maintenance_end,d.status,COALESCE(d.owner,''),COALESCE(p.owner,''),
		CASE WHEN d.maintenance_end<? THEN 0 WHEN d.maintenance_end<=date(?,'+7 day') THEN 1 WHEN d.maintenance_end<=date(?,'+30 day') THEN 2 ELSE 3 END AS priority
		FROM devices d LEFT JOIN projects p ON p.id=d.project_id
		WHERE d.status='active' AND d.maintenance_end<=date(?,'+90 day')
		ORDER BY priority,d.maintenance_end,d.id LIMIT ?`, today, today, today, today, limit)
	if err != nil {
		return nil, err
	}
	out := []AttentionItem{}
	ids := []int64{}
	for rows.Next() {
		var x AttentionItem
		var projectOwner, deviceOwner string
		if err = rows.Scan(&x.ID, (*int64)(&x.ProjectID), &x.Project, &x.Customer, &x.Contact, &x.CustomerPhone,
			&x.Vendor, &x.Model, &x.Serial, &x.Start, &x.End, &x.Status, &deviceOwner, &projectOwner, &x.Priority); err != nil {
			rows.Close()
			return nil, err
		}
		x.RemainingDays = daysBetween(today, x.End)
		x.Owner = firstNonEmpty(deviceOwner, projectOwner)
		x.Stage, x.StageLabel = attentionStage(x.Priority)
		out = append(out, x)
		ids = append(ids, x.ID)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	followups, err := s.loadFollowups(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if f := followups[out[i].ID]; f != nil {
			if user.Role != "admin" {
				copyItem := *f
				redactFollowupForViewer(&copyItem)
				f = &copyItem
			}
			out[i].Followup = f
			if strings.TrimSpace(f.Owner) != "" {
				out[i].Owner = f.Owner
			}
		}
		if user.Role != "admin" {
			out[i].CustomerPhone = maskContact(out[i].CustomerPhone)
		}
		out[i].ChaseScript = chaseScript(out[i])
	}
	return out, nil
}

func attentionStage(priority int) (string, string) {
	switch priority {
	case 0:
		return "overdue", "已过期，尽快处理"
	case 1:
		return "due7", "7 天内到期"
	case 2:
		return "due30", "30 天内到期"
	default:
		return "due90", "90 天内到期"
	}
}

// chaseScript writes the short message a person can send to the customer or
// the responsible colleague without typing it from scratch.
func chaseScript(x AttentionItem) string {
	subject := strings.TrimSpace(x.Project)
	if subject == "" {
		subject = "单采设备"
	}
	who := strings.TrimSpace(x.Contact)
	greeting := "您好"
	if who != "" {
		greeting = who + "，您好"
	}
	when := x.End
	switch {
	case x.RemainingDays < 0:
		when = fmt.Sprintf("%s 已到期 %d 天", x.End, -x.RemainingDays)
	case x.RemainingDays == 0:
		when = x.End + "（今天到期）"
	default:
		when = fmt.Sprintf("%s（还有 %d 天到期）", x.End, x.RemainingDays)
	}
	owner := strings.TrimSpace(x.Owner)
	sign := ""
	if owner != "" {
		sign = "，负责人：" + owner
	}
	return fmt.Sprintf("%s，%s的 %s %s（SN：%s）维保将于 %s，请确认是否续保以及续保安排%s。", greeting, subject, x.Vendor, x.Model, x.Serial, when, sign)
}

func (s *Server) vendorBreakdown(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT vendor,COUNT(*) FROM devices WHERE status='active' GROUP BY vendor ORDER BY COUNT(*) DESC,vendor`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var n string
		var c int
		if err = rows.Scan(&n, &c); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"name": n, "count": c, "vendor": n})
	}
	return out, rows.Err()
}

// monthlyBreakdown always returns twelve consecutive months starting with
// the current one, filling months without devices with zero so the chart
// never lies about a gap.
func (s *Server) monthlyBreakdown(ctx context.Context, today string) ([]map[string]any, error) {
	months := monthRange(today, 12)
	counts := map[string]int{}
	rows, err := s.db.QueryContext(ctx, `SELECT substr(maintenance_end,1,7),COUNT(*) FROM devices
		WHERE status='active' AND maintenance_end>=? GROUP BY substr(maintenance_end,1,7)`, months[0]+"-01")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m string
		var c int
		if err = rows.Scan(&m, &c); err != nil {
			rows.Close()
			return nil, err
		}
		counts[m] = c
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]map[string]any, 0, len(months))
	for _, m := range months {
		out = append(out, map[string]any{"month": m, "count": counts[m]})
	}
	return out, nil
}

// RenewalRow is one device of the current month's renewal list. It is used
// by the printable list and the Excel export.
type RenewalRow struct {
	ID             int64   `json:"id"`
	Project        string  `json:"project"`
	Customer       string  `json:"customer"`
	Contact        string  `json:"contact"`
	ContactPhone   string  `json:"contact_phone,omitempty"`
	Vendor         string  `json:"vendor"`
	Model          string  `json:"model"`
	Serial         string  `json:"serial_number"`
	End            string  `json:"maintenance_end"`
	RemainingDays  int     `json:"remaining_days"`
	Status         string  `json:"status"`
	Owner          string  `json:"owner"`
	FollowupStatus string  `json:"followup_status"`
	FollowupLabel  string  `json:"followup_label"`
	Estimated      float64 `json:"estimated_amount"`
	NextFollowUp   string  `json:"next_follow_up,omitempty"`
	Note           string  `json:"note,omitempty"`
}

type RenewalList struct {
	Month          string       `json:"month"`
	MonthStart     string       `json:"month_start"`
	MonthEnd       string       `json:"month_end"`
	Count          int          `json:"count"`
	ExpectedAmount float64      `json:"expected_amount"`
	Items          []RenewalRow `json:"items"`
	Label          string       `json:"label"`
}

func (s *Server) renewalList(ctx context.Context, now time.Time, user User) (RenewalList, error) {
	today := now.Format("2006-01-02")
	month := now.Format("2006-01")
	start, end, err := monthSpan(month)
	if err != nil {
		return RenewalList{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,COALESCE(p.name,''),COALESCE(p.customer,''),COALESCE(p.contact,''),COALESCE(p.customer_phone,''),
		d.vendor,d.model,d.serial_number,d.maintenance_end,d.status,COALESCE(d.owner,''),COALESCE(p.owner,''),
		COALESCE(f.status,'not_contacted'),COALESCE(f.owner,''),COALESCE(f.estimated_amount_cents,0),COALESCE(f.next_follow_up,''),COALESCE(f.note,'')
		FROM devices d LEFT JOIN projects p ON p.id=d.project_id LEFT JOIN renewal_followups f ON f.device_id=d.id
		WHERE d.maintenance_end>=? AND d.maintenance_end<=?
		ORDER BY d.maintenance_end,d.id`, start, end)
	if err != nil {
		return RenewalList{}, err
	}
	out := RenewalList{Month: month, MonthStart: start, MonthEnd: end, Items: []RenewalRow{}, Label: month + " 到期续保清单"}
	for rows.Next() {
		var x RenewalRow
		var cents int64
		var followupOwner, deviceOwner, projectOwner string
		if err = rows.Scan(&x.ID, &x.Project, &x.Customer, &x.Contact, &x.ContactPhone, &x.Vendor, &x.Model, &x.Serial,
			&x.End, &x.Status, &deviceOwner, &projectOwner, &x.FollowupStatus, &followupOwner, &cents, &x.NextFollowUp, &x.Note); err != nil {
			rows.Close()
			return RenewalList{}, err
		}
		x.RemainingDays = daysBetween(today, x.End)
		x.Owner = firstNonEmpty(followupOwner, projectOwner, deviceOwner)
		x.FollowupLabel = followupLabels[x.FollowupStatus]
		if x.FollowupLabel == "" {
			x.FollowupLabel = followupLabels["not_contacted"]
		}
		x.Estimated = float64(cents) / 100
		if user.Role != "admin" {
			x.ContactPhone = maskContact(x.ContactPhone)
			x.Estimated = 0
			x.Note = ""
		}
		if x.Status == "active" && x.FollowupStatus != "abandoned" {
			out.ExpectedAmount += x.Estimated
		}
		out.Items = append(out.Items, x)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return RenewalList{}, err
	}
	rows.Close()
	out.Count = len(out.Items)
	return out, nil
}

// monthlyRenewals answers with the current month's renewal list for the
// printable sheet.
func (s *Server) monthlyRenewals(w http.ResponseWriter, r *http.Request) {
	list, err := s.renewalList(r.Context(), s.businessNow(), currentUser(r))
	if err != nil {
		errorResponse(w, err)
		return
	}
	ok(w, list)
}

// exportMonthlyRenewals writes the current month's renewal list as an Excel
// workbook. The download is recorded in the system log.
func (s *Server) exportMonthlyRenewals(w http.ResponseWriter, r *http.Request) {
	now := s.businessNow()
	list, err := s.renewalList(r.Context(), now, currentUser(r))
	if err != nil {
		errorResponse(w, err)
		return
	}
	book := excelize.NewFile()
	defer book.Close()
	const sheet = "本月续保清单"
	book.SetSheetName("Sheet1", sheet)
	headers := []string{"序号", "项目", "客户", "设备", "SN", "维保到期日", "剩余天数", "设备状态", "负责人", "跟进状态", "预计金额（元）", "下次跟进", "客户联系人", "联系电话", "跟进备注"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = book.SetCellValue(sheet, cell, h)
	}
	statusLabels := map[string]string{"active": "维保中", "renewed": "已续保", "retired": "已下架"}
	for idx, item := range list.Items {
		row := idx + 2
		values := []any{
			idx + 1, item.Project, item.Customer, strings.TrimSpace(item.Vendor + " " + item.Model), item.Serial, item.End,
			item.RemainingDays, statusLabels[item.Status], item.Owner, item.FollowupLabel, item.Estimated,
			item.NextFollowUp, item.Contact, item.ContactPhone, item.Note,
		}
		for col, v := range values {
			cell, _ := excelize.CoordinatesToCellName(col+1, row)
			_ = book.SetCellValue(sheet, cell, v)
		}
	}
	_ = book.SetColWidth(sheet, "A", "A", 6)
	_ = book.SetColWidth(sheet, "B", "C", 22)
	_ = book.SetColWidth(sheet, "D", "D", 24)
	_ = book.SetColWidth(sheet, "N", "O", 24)
	buf, err := book.WriteToBuffer()
	if err != nil {
		errorResponse(w, err)
		return
	}
	stamp := now.Format("20060102-150405")
	filename := "renewals-" + list.Month + ".xlsx"
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, filename, url.PathEscape("本月续保清单-"+list.Month+".xlsx")))
	w.Header().Set("Cache-Control", "no-store")
	data := buf.Bytes()
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err = w.Write(data); err != nil {
		return
	}
	detail, _ := json.Marshal(map[string]any{"month": list.Month, "count": list.Count, "expected_amount": list.ExpectedAmount, "time": stamp})
	s.auditMutation(r, systemlog.CategoryData, "renewal_list_exported", "renewals", 0, string(detail))
}
