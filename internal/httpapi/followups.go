package httpapi

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"maintenance-reminder/internal/systemlog"
)

// RenewalFollowup is the lightweight renewal follow-up attached to a device.
// It is deliberately small: who is handling it, how far it has progressed,
// the expected amount and the next date to check back.
type RenewalFollowup struct {
	DeviceID        int64   `json:"device_id,omitempty"`
	Status          string  `json:"status"`
	Owner           string  `json:"owner"`
	EstimatedAmount float64 `json:"estimated_amount"`
	NextFollowUp    string  `json:"next_follow_up"`
	Note            string  `json:"note,omitempty"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
}

// followupStatuses are the allowed follow-up states. The first is the state
// of a device without a record, so an empty status is normalised to it.
var followupStatuses = map[string]bool{
	"not_contacted": true,
	"contacted":     true,
	"quoting":       true,
	"renewed":       true,
	"abandoned":     true,
}

// followupLabels gives each state the words the interface shows.
var followupLabels = map[string]string{
	"not_contacted": "未联系",
	"contacted":     "已联系",
	"quoting":       "报价中",
	"renewed":       "已续保",
	"abandoned":     "已放弃",
}

func normalizeFollowup(f *RenewalFollowup) error {
	f.Status = strings.TrimSpace(f.Status)
	if f.Status == "" {
		f.Status = "not_contacted"
	}
	if !followupStatuses[f.Status] {
		return fmt.Errorf("跟进状态无效")
	}
	f.Owner = strings.TrimSpace(f.Owner)
	if len([]rune(f.Owner)) > 100 {
		return fmt.Errorf("跟进负责人不能超过 100 个字符")
	}
	f.Note = strings.TrimSpace(f.Note)
	if len([]rune(f.Note)) > 2000 {
		return fmt.Errorf("跟进备注不能超过 2000 个字符")
	}
	if f.EstimatedAmount < 0 {
		return fmt.Errorf("预计续保金额不能为负数")
	}
	cents, err := centsOfAmount(f.EstimatedAmount)
	if err != nil {
		return fmt.Errorf("预计续保金额%s", err.Error())
	}
	f.EstimatedAmount = float64(cents) / 100
	f.NextFollowUp = strings.TrimSpace(f.NextFollowUp)
	if f.NextFollowUp != "" {
		t, err := parseFlexibleDate(f.NextFollowUp)
		if err != nil {
			return fmt.Errorf("下次跟进日期格式应为 YYYY-MM-DD")
		}
		f.NextFollowUp = t.Format("2006-01-02")
	}
	return nil
}

// loadFollowups reads the follow-up records of a set of devices. Rows are
// closed before returning, because the database has a single connection.
func (s *Server) loadFollowups(ctx context.Context, ids []int64) (map[int64]*RenewalFollowup, error) {
	out := map[int64]*RenewalFollowup{}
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
		rows, err := s.db.QueryContext(ctx, `SELECT device_id,status,owner,estimated_amount_cents,next_follow_up,note,updated_at FROM renewal_followups WHERE device_id IN (`+strings.Join(marks, ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var f RenewalFollowup
			var cents int64
			if err = rows.Scan(&f.DeviceID, &f.Status, &f.Owner, &cents, &f.NextFollowUp, &f.Note, &f.UpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			f.EstimatedAmount = float64(cents) / 100
			copyItem := f
			out[f.DeviceID] = &copyItem
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// redactFollowupForViewer hides the money and the free-text note from a
// read-only account, while keeping the progress and the next date so the
// page can still show what needs attention.
func redactFollowupForViewer(f *RenewalFollowup) {
	if f == nil {
		return
	}
	f.EstimatedAmount = 0
	f.Note = ""
}

// updateFollowup saves the follow-up of one device. Only an administrator
// can record a follow-up; the viewer account sees the progress read-only.
func (s *Server) updateFollowup(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, 400, "BAD_REQUEST", "设备编号无效")
		return
	}
	var f RenewalFollowup
	if decode(r, &f) != nil {
		fail(w, 400, "BAD_REQUEST", "跟进数据无效")
		return
	}
	if err = normalizeFollowup(&f); err != nil {
		fail(w, 400, "VALIDATION", err.Error())
		return
	}
	var exists int
	if err = s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM devices WHERE id=?`, id).Scan(&exists); err != nil {
		errorResponse(w, err)
		return
	}
	if exists == 0 {
		fail(w, 404, "NOT_FOUND", "设备不存在")
		return
	}
	if err = saveFollowup(r.Context(), s.db, id, &f); err != nil {
		errorResponse(w, err)
		return
	}
	f.DeviceID = id
	f.UpdatedAt = time.Now().In(s.businessLocation()).Format("2006-01-02 15:04:05")
	s.auditMutation(r, systemlog.CategoryData, "followup_updated", "device", id, fmt.Sprintf("跟进状态=%s 负责人=%s 预计金额=%.2f 下次跟进=%s", followupLabels[f.Status], f.Owner, f.EstimatedAmount, f.NextFollowUp))
	ok(w, f)
}

// followupExecer is satisfied by both the database handle and a transaction,
// so a device and its follow-up can be saved in one transaction.
type followupExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func saveFollowup(ctx context.Context, exec followupExecer, deviceID int64, f *RenewalFollowup) error {
	cents := int64(f.EstimatedAmount * 100)
	_, err := exec.ExecContext(ctx, `INSERT INTO renewal_followups(device_id,status,owner,estimated_amount_cents,next_follow_up,note,updated_at)
		VALUES(?,?,?,?,?,?,CURRENT_TIMESTAMP)
		ON CONFLICT(device_id) DO UPDATE SET status=excluded.status,owner=excluded.owner,estimated_amount_cents=excluded.estimated_amount_cents,next_follow_up=excluded.next_follow_up,note=excluded.note,updated_at=CURRENT_TIMESTAMP`,
		deviceID, f.Status, f.Owner, cents, f.NextFollowUp, f.Note)
	return err
}
