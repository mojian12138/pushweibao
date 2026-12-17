package scheduler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"maintenance-reminder/internal/config"
	"maintenance-reminder/internal/push"
)

func TestScanWithCatchUpReplaysMissedCronFireWithinWindow(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	s.Config.ReminderCatchUpWindow = config.Duration(24 * time.Hour)
	seedDevicesForMilestones(t, s, 5)
	id := seedStrategy(t, s, "[90,60,30,7,0]", "## 📌 维保到期提醒\n\n{{milestone_items}}")
	if _, err := s.DB.Exec(`UPDATE strategies SET cron_expr='0 9 * * *' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("CST", 8*60*60)
	nowLocal := time.Now().In(loc)
	at := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 10, 0, 0, 0, loc)
	previous := at.Add(-25 * time.Hour) // yesterday 09:00, inside the 24h window only from 10:00
	// Set the previous scan to yesterday 09:00:30: the missed fire is today 09:00.
	previous = time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()-1, 9, 0, 30, 0, loc)
	if _, err := s.DB.Exec(`INSERT INTO settings(key,value) VALUES('scheduler.last_scan_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, previous.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return at }
	if err := s.scanWithCatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("catch-up queued %d messages, want 1 for today 09:00", count)
	}
	var key string
	if err := s.DB.QueryRow(`SELECT dedupe_key FROM notification_outbox LIMIT 1`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	wantFire := at.Format("2006-01-02") + "T09:00"
	if !strings.Contains(key, wantFire) {
		t.Errorf("dedupe key = %q, want the caught-up fire minute %q", key, wantFire)
	}
	var recorded string
	if err := s.DB.QueryRow(`SELECT value FROM settings WHERE key='scheduler.last_scan_at'`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != at.UTC().Format(time.RFC3339) {
		t.Errorf("last_scan_at = %q, want %q", recorded, at.UTC().Format(time.RFC3339))
	}

	// Running the catch-up scan again at the same minute must not duplicate.
	if err := s.scanWithCatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("repeated catch-up scan queued %d messages, want 1", count)
	}
}

func TestScanCatchUpDisabledOrOutsideWindowDoesNotReplay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cron   string
		window time.Duration
		missed time.Duration
		want   int
	}{
		{"disabled", "* * * * *", 0, 30 * time.Minute, 1},
		{"outside window", "0 * * * *", 30 * time.Minute, 3 * time.Hour, 1},
		{"trimmed to window", "* * * * *", 30 * time.Minute, 3 * time.Hour, 31},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScheduler(t)
			s.Config.PushPlusToken = "global-test-token"
			s.Config.ReminderCatchUpWindow = config.Duration(tc.window)
			seedDevicesForMilestones(t, s, 5)
			id := seedStrategy(t, s, "[90,60,30,7,0]", "## 📌 维保到期提醒\n\n{{milestone_items}}")
			if _, err := s.DB.Exec(`UPDATE strategies SET cron_expr=? WHERE id=?`, tc.cron, id); err != nil {
				t.Fatal(err)
			}
			loc := time.FixedZone("CST", 8*60*60)
			nowLocal := time.Now().In(loc)
			at := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 10, 0, 0, 0, loc)
			previous := at.Add(-tc.missed)
			if _, err := s.DB.Exec(`INSERT INTO settings(key,value) VALUES('scheduler.last_scan_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, previous.UTC().Format(time.RFC3339)); err != nil {
				t.Fatal(err)
			}
			s.Now = func() time.Time { return at }
			if err := s.scanWithCatchUp(context.Background()); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != tc.want {
				t.Fatalf("queued %d messages, want %d", count, tc.want)
			}
			var newest string
			if err := s.DB.QueryRow(`SELECT dedupe_key FROM notification_outbox ORDER BY id DESC LIMIT 1`).Scan(&newest); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(newest, at.Format("2006-01-02")+"T10:00") {
				t.Errorf("latest queued key = %q, want the current 10:00 fire", newest)
			}
		})
	}
}

func TestPermanentPushErrorIsNotRetriedAutomatically(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "test-token"
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":903,"msg":"无效的用户token","data":""}`))
	}))
	defer server.Close()
	s.Push = &push.Client{HTTP: server.Client(), Endpoint: server.URL}
	id := queueOutbox(t, s, 0)
	if err := s.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	var status, lastError, nextAttempt string
	var attempts int
	if err := s.DB.QueryRow(`SELECT status,attempts,last_error,next_attempt FROM notification_outbox WHERE id=?`, id).Scan(&status, &attempts, &lastError, &nextAttempt); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || attempts != 1 || !strings.HasPrefix(lastError, "永久错误：") {
		t.Fatalf("permanent error state = %q, %d, %q", status, attempts, lastError)
	}
	if err := s.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("permanent error was retried: %d HTTP requests", hits)
	}
}

func TestTransientPushErrorIsRetriedWithBackoff(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "test-token"
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	s.Push = &push.Client{HTTP: server.Client(), Endpoint: server.URL}
	id := queueOutbox(t, s, 0)
	if err := s.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	var status, lastError, nextAttempt string
	var attempts int
	if err := s.DB.QueryRow(`SELECT status,attempts,last_error,next_attempt FROM notification_outbox WHERE id=?`, id).Scan(&status, &attempts, &lastError, &nextAttempt); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || attempts != 1 || strings.HasPrefix(lastError, "永久错误") {
		t.Fatalf("transient error state = %q, %d, %q", status, attempts, lastError)
	}
	// next_attempt uses SQLite datetime('now', '+N seconds') in UTC, which
	// lexically compares correctly against CURRENT_TIMESTAMP.
	var future int
	if err := s.DB.QueryRow(`SELECT datetime(?) > datetime('now') FROM notification_outbox WHERE id=?`, nextAttempt, id).Scan(&future); err != nil {
		t.Fatal(err)
	}
	if future != 1 {
		t.Errorf("next_attempt %q is not in the future", nextAttempt)
	}
	// A second Deliver immediately should not send again before next_attempt.
	if err := s.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Errorf("transient error retried before backoff elapsed: %d requests", hits)
	}
}

func TestRetryDelayAddsJitterAndCapsAtSixHours(t *testing.T) {
	seen := map[int64]bool{}
	for i := 0; i < 40; i++ {
		d := retryDelaySeconds(1)
		if d < 240 || d > 360 {
			t.Fatalf("attempt 1 delay = %d, want within 5m ±20%% (240..360)", d)
		}
		seen[d] = true
	}
	if len(seen) < 2 {
		t.Errorf("retry jitter produced only one value: %v", seen)
	}
	if d := retryDelaySeconds(1000); d < 288*60 || d > 432*60 {
		t.Errorf("capped delay = %d, want within 6h ±20%%", d)
	}
}

func TestCleanupRemovesExpiredSessionsAndOldRetainedRows(t *testing.T) {
	s := newScheduler(t)
	s.Config.RetentionDays = 30
	if _, err := s.DB.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,active) VALUES('admin','x','admin',0,1)`); err != nil {
		t.Fatal(err)
	}
	expired := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	valid := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO sessions(token_hash,user_id,csrf_token,expires_at) VALUES('expired',1,'c',?),('valid',1,'c',?)`, expired, valid); err != nil {
		t.Fatal(err)
	}
	res, err := s.DB.Exec(`INSERT INTO notification_outbox(dedupe_key,message,status,sent_at,created_at) VALUES('old-sent','m','sent',datetime('now','-40 days'),datetime('now','-40 days')),('new-sent','m','sent',datetime('now','-1 days'),datetime('now','-1 days')),('old-pending','m','pending',CURRENT_TIMESTAMP,datetime('now','-40 days'))`)
	if err != nil {
		t.Fatal(err)
	}
	oldSentID, _ := res.LastInsertId()
	if _, err = s.DB.Exec(`INSERT INTO notification_attempts(outbox_id,succeeded,detail,attempted_at) VALUES(?,1,'old',datetime('now','-40 days')),(?,1,'new',datetime('now','-1 days'))`, oldSentID, oldSentID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO system_logs(level,category,action,message,created_at) VALUES('info','system','old','old',datetime('now','-40 days')),('info','system','new','new',datetime('now','-1 days'))`); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	check := func(query string, want int) {
		t.Helper()
		var got int
		if err := s.DB.QueryRow(query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	check(`SELECT COUNT(*) FROM sessions WHERE token_hash='expired'`, 0)
	check(`SELECT COUNT(*) FROM sessions WHERE token_hash='valid'`, 1)
	check(`SELECT COUNT(*) FROM notification_attempts`, 1)
	check(`SELECT COUNT(*) FROM system_logs`, 1)
	check(`SELECT COUNT(*) FROM notification_outbox WHERE dedupe_key='old-sent'`, 0)
	check(`SELECT COUNT(*) FROM notification_outbox WHERE dedupe_key='new-sent'`, 1)
	check(`SELECT COUNT(*) FROM notification_outbox WHERE dedupe_key='old-pending'`, 1)
}
