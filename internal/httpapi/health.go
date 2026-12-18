package httpapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"maintenance-reminder/internal/systemlog"
)

// statusThresholds keeps the alert rules in one place so the dashboard, the
// operator panel and the health endpoint agree on when something is wrong.
const (
	pushFailureAlertStreak = 3
	backupWarnAge          = 7 * 24 * time.Hour
	backupErrorAge         = 30 * 24 * time.Hour
)

// health is the readiness endpoint: it checks that the database answers and
// reports the scheduler and queue state operators need to tell whether the
// reminder service is actually working, not merely listening.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	data := map[string]any{
		"status":   "ok",
		"database": "ok",
		"time":     time.Now().Format(time.RFC3339),
	}
	if err := s.db.PingContext(ctx); err != nil {
		data["status"] = "error"
		data["database"] = "unavailable"
		writeJSON(w, http.StatusServiceUnavailable, envelope{OK: false, Data: data, Error: &apiError{Code: "NOT_READY", Message: "数据库不可用"}})
		return
	}
	var schema string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(name),'') FROM schema_migrations`).Scan(&schema)
	data["schema_version"] = schema
	var lastScan string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='scheduler.last_scan_at'`).Scan(&lastScan)
	if lastScan == "" {
		_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='scheduler.last_scan_date'`).Scan(&lastScan)
	}
	data["last_scan_at"] = lastScan
	var pending, failed, sending, stuck, permanent, due int
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='pending'),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='sending'),0),
		COALESCE(SUM(status='sending' AND next_attempt<=CURRENT_TIMESTAMP),0),
		COALESCE(SUM(status='failed' AND last_error LIKE '永久错误%'),0),
		COALESCE(SUM(status IN ('pending','failed') AND next_attempt<=CURRENT_TIMESTAMP),0) FROM notification_outbox`).
		Scan(&pending, &failed, &sending, &stuck, &permanent, &due)
	data["outbox"] = map[string]any{"pending": pending, "failed": failed, "sending": sending, "stuck_sending": stuck, "permanent_failed": permanent, "due": due}
	streak, lastError, lastFailure := s.pushFailureState(ctx)
	data["consecutive_failures"] = streak
	data["last_failure_at"] = lastFailure
	if lastError != "" {
		data["last_failure_error"] = truncateRunes(lastError, 120)
	}
	var lastSuccess string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sent_at),'') FROM notification_outbox WHERE status='sent'`).Scan(&lastSuccess)
	data["last_success_at"] = lastSuccess
	lights := s.statusLights(ctx, lastScan, lastSuccess, streak, lastError, permanent, stuck, failed, due)
	alerts := []map[string]any{}
	for _, l := range lights {
		if l["level"] != "green" {
			alerts = append(alerts, map[string]any{"code": l["code"], "level": l["level"], "title": l["title"], "message": l["message"]})
		}
	}
	data["alerts"] = alerts
	data["overall"] = overallLevel(lights)
	writeJSON(w, http.StatusOK, envelope{OK: true, Data: data})
}

// pushFailureState reads how many pushes have failed since the last success
// and the latest error text, so alerts can tell a single glitch from a
// broken token or network.
func (s *Server) pushFailureState(ctx context.Context) (streak int, lastError, lastFailureAt string) {
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notification_attempts WHERE succeeded=0 AND id > COALESCE((SELECT MAX(id) FROM notification_attempts WHERE succeeded=1),0)`).Scan(&streak)
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(attempted_at),'') FROM notification_attempts WHERE succeeded=0`).Scan(&lastFailureAt)
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(last_error,'') FROM notification_outbox WHERE status='failed' AND last_error<>'' ORDER BY id DESC LIMIT 1`).Scan(&lastError)
	if lastError == "" {
		_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(detail,'') FROM notification_attempts WHERE succeeded=0 AND detail<>'' ORDER BY id DESC LIMIT 1`).Scan(&lastError)
	}
	return streak, lastError, lastFailureAt
}

func truncateRunes(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

// statusSummary powers the status lights on the dashboard and the operator
// panel on the settings page.
func (s *Server) statusSummary(ctx context.Context, r *http.Request) map[string]any {
	status := map[string]any{}
	var schema, lastScan, lastScanDate string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(name),'') FROM schema_migrations`).Scan(&schema)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='scheduler.last_scan_at'`).Scan(&lastScan)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='scheduler.last_scan_date'`).Scan(&lastScanDate)
	status["schema_version"] = schema
	status["last_scan_at"] = lastScan
	status["last_scan_date"] = lastScanDate
	var pending, failed, sending, due, stuck, permanent int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='pending'),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='sending'),0),
		COALESCE(SUM(status IN ('pending','failed') AND next_attempt<=CURRENT_TIMESTAMP),0),
		COALESCE(SUM(status='sending' AND next_attempt<=CURRENT_TIMESTAMP),0),
		COALESCE(SUM(status='failed' AND last_error LIKE '永久错误%'),0) FROM notification_outbox`).Scan(&pending, &failed, &sending, &due, &stuck, &permanent); err == nil {
		status["outbox"] = map[string]int{"pending": pending, "failed": failed, "sending": sending, "due": due, "stuck_sending": stuck, "permanent_failed": permanent}
		status["stuck_sending"] = stuck
		status["permanent_failed"] = permanent
	}
	var lastSuccess string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sent_at),'') FROM notification_outbox WHERE status='sent'`).Scan(&lastSuccess)
	status["last_success_at"] = lastSuccess
	streak, lastError, lastFailure := s.pushFailureState(ctx)
	status["consecutive_failures"] = streak
	status["last_failure_at"] = lastFailure
	if lastError != "" {
		status["last_failure_error"] = truncateRunes(lastError, 200)
	}

	backup := s.latestBackupInfo(ctx)
	status["backup"] = backup
	diskPath := s.backupDir()
	if _, err := os.Stat(diskPath); err != nil && strings.TrimSpace(s.dbPath) != "" {
		diskPath = filepath.Dir(s.dbPath)
	}
	free, total, diskErr := diskSpace(diskPath)
	if diskErr == nil {
		status["disk"] = map[string]any{"free_bytes": free, "total_bytes": total}
	}
	status["retention_days"] = s.cfg.RetentionDays
	status["catch_up_window_minutes"] = int(time.Duration(s.cfg.ReminderCatchUpWindow) / time.Minute)
	status["scheduler"] = map[string]any{
		"scan_interval": time.Duration(s.cfg.ReminderScanInterval).String(),
	}
	lights := s.statusLights(ctx, firstNonEmpty(lastScan, lastScanDate), lastSuccess, streak, lastError, permanent, stuck, failed, due)
	status["lights"] = lights
	status["overall"] = overallLevel(lights)
	alerts := []map[string]any{}
	for _, l := range lights {
		if l["level"] != "green" {
			alerts = append(alerts, map[string]any{"code": l["code"], "level": l["level"], "title": l["title"], "message": l["message"], "fix": l["fix"]})
		}
	}
	status["alerts"] = alerts
	return status
}

// systemStatus is the admin endpoint behind the operator panel and the
// dashboard status lights.
func (s *Server) systemStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	ok(w, s.statusSummary(ctx, r))
}

// latestBackupInfo combines a backup downloaded by the administrator with
// the automatic copies taken before a restore. A backup downloaded earlier
// than the warning window is reported so the page can ask for a fresh one.
func (s *Server) latestBackupInfo(ctx context.Context) map[string]any {
	entries, err := s.listSafetyBackups()
	out := map[string]any{"count": 0, "warn_days": int(backupWarnAge / (24 * time.Hour)), "overdue": true}
	var safetyAge float64
	var safetyName string
	if err == nil && len(entries) > 0 {
		latest := entries[0]
		safetyAge = toFloat(latest["age_hours"])
		safetyName = toString(latest["name"])
		out["count"] = len(entries)
		out["name"] = safetyName
		out["created_at"] = latest["created_at"]
		out["age_hours"] = safetyAge
	}
	var lastExport string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='backup.last_export_at'`).Scan(&lastExport)
	if strings.TrimSpace(lastExport) != "" {
		out["last_export_at"] = lastExport
		if t, e := time.Parse(time.RFC3339, lastExport); e == nil {
			exportAge := time.Since(t).Hours()
			out["export_age_hours"] = exportAge
			if safetyAge == 0 || exportAge < safetyAge {
				out["age_hours"] = exportAge
				out["source"] = "export"
			} else {
				out["source"] = "safety"
			}
		}
	} else if safetyAge > 0 {
		out["source"] = "safety"
	}
	age, hasAge := out["age_hours"].(float64)
	if !hasAge || age < 0 {
		age = 0
	}
	out["overdue"] = !hasAge || age > backupWarnAge.Hours()
	if age > backupErrorAge.Hours() {
		out["overdue_level"] = "red"
	} else if out["overdue"].(bool) {
		out["overdue_level"] = "yellow"
	} else {
		out["overdue_level"] = "green"
	}
	return out
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	}
	return 0
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

// statusLights turns the raw metrics into three traffic lights with a plain
// explanation and a concrete place to click when something needs fixing.
func (s *Server) statusLights(ctx context.Context, lastScan, lastSuccess string, streak int, lastError string, permanent, stuck, failed, due int) []map[string]any {
	lights := []map[string]any{}
	scanInterval := time.Duration(s.cfg.ReminderScanInterval)
	if scanInterval <= 0 {
		scanInterval = time.Hour
	}
	// 1. Reminder service: is the scheduler still scanning on time?
	serviceLevel := "green"
	serviceTitle := "提醒服务运行正常"
	serviceMsg := "最近一次扫描：" + firstNonEmpty(lastScan, "尚未扫描")
	if strings.TrimSpace(lastScan) == "" {
		serviceLevel = "yellow"
		serviceTitle = "提醒服务还没有扫描记录"
		serviceMsg = "新安装或尚未运行扫描，可查看系统日志确认扫描是否启动。"
	} else {
		scanTime, parseErr := time.Parse(time.RFC3339, lastScan)
		if parseErr != nil {
			if d, e := time.Parse("2006-01-02", lastScan); e == nil {
				scanTime, parseErr = d, nil
			}
		}
		if parseErr == nil {
			maxGap := scanInterval*2 + 10*time.Minute
			if gap := time.Since(scanTime); gap > maxGap {
				serviceLevel = "yellow"
				serviceTitle = "提醒服务可能没有按时扫描"
				serviceMsg = "上次扫描在 " + humanDuration(gap) + "前，超过预期间隔，请查看系统日志。"
			}
		}
	}
	lights = append(lights, map[string]any{
		"code": "service", "label": "提醒服务", "level": serviceLevel, "title": serviceTitle, "message": serviceMsg,
		"fix": map[string]any{"label": "查看系统日志", "page": "logs"},
	})
	// 2. Push delivery: streak of failures, permanent errors or leased sends.
	pushLevel := "green"
	pushTitle := "消息推送正常"
	pushMsg := "最近一次成功推送：" + firstNonEmpty(lastSuccess, "暂无推送记录")
	fix := map[string]any{"label": "查看系统日志", "page": "logs"}
	if lastSuccess == "" {
		pushMsg = "还没有成功推送记录。"
	}
	switch {
	case streak >= pushFailureAlertStreak || permanent > 0:
		pushLevel = "red"
		pushTitle = "消息推送出现异常"
		if permanent > 0 {
			pushTitle = "有消息因令牌或配置问题无法发送"
		}
		pushMsg = "连续失败 " + intText(streak) + " 次"
		if permanent > 0 {
			pushMsg += "，永久错误 " + intText(permanent) + " 条"
		}
		if lastError != "" {
			pushMsg += "；最近错误：" + truncateRunes(lastError, 80)
		}
		if permanent > 0 {
			fix = map[string]any{"label": "检查推送令牌", "page": "settings", "section": "tokens"}
		}
	case failed > 0 || stuck > 0:
		pushLevel = "yellow"
		pushTitle = "有消息等待重试或卡住"
		pushMsg = "失败 " + intText(failed) + " 条，发送中卡住 " + intText(stuck) + " 条"
		if streak > 0 {
			pushMsg += "，连续失败 " + intText(streak) + " 次"
		}
		if lastError != "" {
			pushMsg += "；最近错误：" + truncateRunes(lastError, 80)
		}
		if stuck > 0 {
			pushMsg += "。系统会在下一次投递周期自动回收过期租约。"
		}
	case due > 0:
		pushLevel = "yellow"
		pushTitle = "有消息正在排队等待发送"
		pushMsg = "待发送 " + intText(due) + " 条，通常几秒内会开始发送。"
	}
	lights = append(lights, map[string]any{
		"code": "push", "label": "消息推送", "level": pushLevel, "title": pushTitle, "message": pushMsg, "fix": fix,
	})
	// 3. Backup freshness.
	backup := s.latestBackupInfo(ctx)
	backupLevel := "yellow"
	backupTitle := "还没有下载过备份"
	backupMsg := "建议现在下载一次备份，并保存在另一台电脑或网盘上。"
	if _, hasAge := backup["age_hours"].(float64); hasAge {
		level, _ := backup["overdue_level"].(string)
		switch level {
		case "green":
			backupLevel = "green"
			backupTitle = "备份及时"
			backupMsg = "最近备份在 " + humanDuration(time.Duration(toFloat(backup["age_hours"])*float64(time.Hour))) + "前。"
		case "red":
			backupLevel = "red"
			backupTitle = "备份已经过期"
			backupMsg = "最近备份在 " + humanDuration(time.Duration(toFloat(backup["age_hours"])*float64(time.Hour))) + "前，超过 30 天，请立即重新备份。"
		default:
			backupTitle = "备份需要更新"
			backupMsg = "最近备份在 " + humanDuration(time.Duration(toFloat(backup["age_hours"])*float64(time.Hour))) + "前，超过 7 天，建议重新下载一次。"
		}
	}
	lights = append(lights, map[string]any{
		"code": "backup", "label": "数据备份", "level": backupLevel, "title": backupTitle, "message": backupMsg,
		"fix": map[string]any{"label": "去备份数据", "page": "settings", "section": "dataBackup"},
	})
	return lights
}

func overallLevel(lights []map[string]any) string {
	overall := "green"
	for _, l := range lights {
		switch l["level"] {
		case "red":
			return "red"
		case "yellow":
			overall = "yellow"
		}
	}
	return overall
}

func intText(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := [20]byte{}
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return "不到 1 分钟"
	}
	if d < time.Hour {
		return intText(int(d/time.Minute)) + " 分钟"
	}
	if d < 24*time.Hour {
		return intText(int(d/time.Hour)) + " 小时"
	}
	return intText(int(d/(24*time.Hour))) + " 天"
}

func (s *Server) recordLifecycle(action, message string) {
	s.log().Record(systemlog.Entry{Level: systemlog.LevelInfo, Category: systemlog.CategorySystem, Action: action, Message: message})
}
