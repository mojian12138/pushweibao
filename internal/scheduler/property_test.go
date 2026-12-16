package scheduler

import (
	"context"
	"math/rand"
	"testing"
	"time"

	"maintenance-reminder/internal/template"
)

func TestRemainingDaysProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(123))
	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 500; i++ {
		day := base.AddDate(0, 0, rng.Intn(40000))
		offset := rng.Intn(20001) - 10000
		end := day.AddDate(0, 0, offset)
		got, err := remaining(end.Format("2006-01-02"), day.Format("2006-01-02"))
		if err != nil {
			t.Fatalf("remaining(%s,%s): %v", end.Format("2006-01-02"), day.Format("2006-01-02"), err)
		}
		if got != offset {
			t.Fatalf("remaining(%s,%s) = %d, want %d", end.Format("2006-01-02"), day.Format("2006-01-02"), got, offset)
		}
	}
	// Leap-day boundaries.
	if got, err := remaining("2028-03-01", "2028-02-28"); err != nil || got != 2 {
		t.Errorf("leap-year remaining = %d, %v, want 2, nil", got, err)
	}
	if got, err := remaining("2027-03-01", "2027-02-28"); err != nil || got != 1 {
		t.Errorf("common-year remaining = %d, %v, want 1, nil", got, err)
	}
	for _, pair := range [][2]string{{"bad", "2026-01-01"}, {"2026-01-01", "bad"}, {"2026-02-30", "2026-01-01"}} {
		if _, err := remaining(pair[0], pair[1]); err == nil {
			t.Errorf("remaining(%q,%q) should fail", pair[0], pair[1])
		}
	}
}

// TestScanDelayAlignsToMinuteBoundary locks the scheduling rule fixed in
// 044dbbd: cron expressions fire on whole minutes, so the scheduler waits no
// longer than the next wall-clock minute boundary even when the configured
// scan interval is longer.
func TestScanDelayAlignsToMinuteBoundary(t *testing.T) {
	base := time.Date(2026, 12, 16, 12, 34, 0, 0, time.UTC)
	if got := scanDelay(base.Add(10*time.Second), time.Hour); got != 50*time.Second {
		t.Errorf("delay from :10 with 1h interval = %v, want 50s", got)
	}
	if got := scanDelay(base.Add(10*time.Second), 15*time.Second); got != 15*time.Second {
		t.Errorf("delay from :10 with 15s interval = %v, want 15s", got)
	}
	if got := scanDelay(base, 30*time.Second); got != 30*time.Second {
		t.Errorf("delay on the boundary with 30s interval = %v, want 30s", got)
	}
	if got := scanDelay(time.Time{}, 0); got <= 0 || got > time.Minute {
		t.Errorf("delay for default interval = %v, want (0, 1m]", got)
	}
}

func FuzzRemaining(f *testing.F) {
	for _, pair := range [][]string{{"2026-01-01", "2026-01-01"}, {"2026-12-31", "2026-01-01"}, {"bad", "2026-01-01"}} {
		f.Add(pair[0], pair[1])
	}
	f.Fuzz(func(t *testing.T, end, today string) {
		a, errA := remaining(end, today)
		if errA != nil {
			return
		}
		b, errB := remaining(today, end)
		if errB != nil {
			t.Fatalf("symmetric inputs gave asymmetric error: %v vs %v", errA, errB)
		}
		if a != -b {
			t.Fatalf("remaining(%q,%q)=%d, reverse=%d", end, today, a, b)
		}
	})
}

func TestEnqueueDeduplicatesByKey(t *testing.T) {
	s := newScheduler(t)
	ctx := context.Background()
	tg := target{Recipient: "alice"}
	dev := device{ID: 0, Project: "项目"}
	if err := s.enqueue(ctx, "same-key", dev, "策略", "30 天", tg, "第一标题", "第一正文", template.FormatMarkdown); err != nil {
		t.Fatal(err)
	}
	if err := s.enqueue(ctx, "same-key", dev, "策略", "30 天", tg, "第二标题", "第二正文", template.FormatMarkdown); err != nil {
		t.Fatal(err)
	}
	var count int
	var title, message string
	if err := s.DB.QueryRow(`SELECT COUNT(*), MIN(title), MIN(message) FROM notification_outbox WHERE dedupe_key='same-key'`).Scan(&count, &title, &message); err != nil {
		t.Fatal(err)
	}
	if count != 1 || title != "第一标题" || message != "第一正文" {
		t.Fatalf("duplicate key stored count=%d title=%q message=%q", count, title, message)
	}
	if err := s.enqueue(ctx, "other-key", dev, "策略", "30 天", tg, "另一标题", "另一正文", template.FormatMarkdown); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("outbox count = %d, want 2", count)
	}
	var deviceID any
	if err := s.DB.QueryRow(`SELECT device_id FROM notification_outbox WHERE dedupe_key='same-key'`).Scan(&deviceID); err != nil {
		t.Fatal(err)
	}
	if deviceID != nil {
		t.Errorf("device_id for standalone enqueue = %v, want NULL", deviceID)
	}
}
