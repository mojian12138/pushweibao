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
	var pending, failed, sending, stuck int
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='pending'),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='sending'),0),COALESCE(SUM(status IN ('pending','failed') AND next_attempt<=CURRENT_TIMESTAMP),0) FROM notification_outbox`).Scan(&pending, &failed, &sending, &stuck)
	data["outbox"] = map[string]int{"pending": pending, "failed": failed, "sending": sending, "due": stuck}
	var lastSuccess string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sent_at),'') FROM notification_outbox WHERE status='sent'`).Scan(&lastSuccess)
	data["last_success_at"] = lastSuccess
	writeJSON(w, http.StatusOK, envelope{OK: true, Data: data})
}

// systemStatus powers the operator panel on the settings page: it combines
// scheduler health, queue backlog, backup age and disk space in one place.
func (s *Server) systemStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status := map[string]any{}
	var schema, lastScan, lastScanDate string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(name),'') FROM schema_migrations`).Scan(&schema)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='scheduler.last_scan_at'`).Scan(&lastScan)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='scheduler.last_scan_date'`).Scan(&lastScanDate)
	status["schema_version"] = schema
	status["last_scan_at"] = lastScan
	status["last_scan_date"] = lastScanDate
	var pending, failed, sending, due int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='pending'),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='sending'),0),COALESCE(SUM(status IN ('pending','failed') AND next_attempt<=CURRENT_TIMESTAMP),0) FROM notification_outbox`).Scan(&pending, &failed, &sending, &due); err == nil {
		status["outbox"] = map[string]int{"pending": pending, "failed": failed, "sending": sending, "due": due}
	}
	var lastSuccess string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sent_at),'') FROM notification_outbox WHERE status='sent'`).Scan(&lastSuccess)
	status["last_success_at"] = lastSuccess

	backup := s.latestBackupInfo()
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
	ok(w, status)
}

func (s *Server) latestBackupInfo() map[string]any {
	entries, err := s.listSafetyBackups()
	if err != nil || len(entries) == 0 {
		return map[string]any{"count": 0}
	}
	latest := entries[0]
	return map[string]any{
		"count":      len(entries),
		"name":       latest["name"],
		"created_at": latest["created_at"],
		"age_hours":  latest["age_hours"],
	}
}

func (s *Server) recordLifecycle(action, message string) {
	s.log().Record(systemlog.Entry{Level: systemlog.LevelInfo, Category: systemlog.CategorySystem, Action: action, Message: message})
}
