package scheduler

import (
	"context"
	"testing"
)

// TestDefaultMilestoneDoesNotFireAtMidnight reproduces the report: the
// built-in milestone strategy was enabled without a time, so the first scan
// after midnight queued a push. Migration 009 gives it 09:00; a scan at
// 00:00 must stay silent and the scan at 09:00 must send it.
func TestDefaultMilestoneDoesNotFireAtMidnight(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	seedDevicesForMilestones(t, s, 10)
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=0`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=1 WHERE name='默认里程碑提醒'`); err != nil {
		t.Fatal(err)
	}
	var cronExpr string
	if err := s.DB.QueryRow(`SELECT cron_expr FROM strategies WHERE name='默认里程碑提醒'`).Scan(&cronExpr); err != nil {
		t.Fatal(err)
	}
	if cronExpr != "0 9 * * *" {
		t.Fatalf("default milestone cron_expr = %q, want 0 9 * * *", cronExpr)
	}

	fixedTime(t, s, 0, 0)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("the default milestone queued %d messages at midnight", count)
	}

	fixedTime(t, s, 9, 0)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("the default milestone queued %d messages at 09:00, want 1", count)
	}
	var queuedStrategyID, strategyID int64
	if err := s.DB.QueryRow(`SELECT strategy_id FROM notification_outbox LIMIT 1`).Scan(&queuedStrategyID); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT id FROM strategies WHERE name='默认里程碑提醒'`).Scan(&strategyID); err != nil {
		t.Fatal(err)
	}
	if queuedStrategyID != strategyID {
		t.Fatalf("outbox strategy_id = %d, want %d", queuedStrategyID, strategyID)
	}
}

// TestLegacyEmptyScheduleStillFiresOnFirstScan keeps the compatibility path:
// a strategy without any expression (a legacy row or a test fixture) still
// behaves as the releases before schedules did.
func TestLegacyEmptyScheduleStillFiresOnFirstScan(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	seedDevicesForMilestones(t, s, 10)
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=0`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=1,cron_expr='' WHERE name='默认里程碑提醒'`); err != nil {
		t.Fatal(err)
	}
	fixedTime(t, s, 0, 0)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("a legacy schedule queued %d messages, want 1", count)
	}
}

// TestCycleStrategyHonorsExplicitCronSchedule checks that choosing a time on
// a cycle strategy is not ignored: the interval is evaluated only at the
// scheduled minute.
func TestCycleStrategyHonorsExplicitCronSchedule(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	seedDevicesForMilestones(t, s, 20)
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=0`); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.DB.QueryRow(`SELECT id FROM strategies WHERE type='cycle'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=1,cron_expr='5 8 * * *' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	fixedTime(t, s, 8, 4)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("the cycle strategy queued %d messages before its minute", count)
	}
	fixedTime(t, s, 8, 5)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("the cycle strategy queued %d messages at its minute, want 1", count)
	}
}

// TestPerDeviceMilestoneHonorsExplicitCronSchedule covers the non-grouped
// template path: a scheduled milestone reminder must also wait for its time
// on the offset day.
func TestPerDeviceMilestoneHonorsExplicitCronSchedule(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	seedDevicesForMilestones(t, s, 10)
	id := seedStrategy(t, s, "[10]", "设备 {{sn}} 剩余 {{days}} 天")
	if _, err := s.DB.Exec(`UPDATE strategies SET cron_expr='5 8 * * *' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	fixedTime(t, s, 8, 4)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("the per-device reminder queued %d messages before its minute", count)
	}
	fixedTime(t, s, 8, 5)
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("the per-device reminder queued %d messages at its minute, want 1", count)
	}
}
