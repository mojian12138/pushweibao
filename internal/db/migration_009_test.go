package db

import (
	"path/filepath"
	"testing"
)

// TestDefaultStrategiesGetExplicitMorningSchedules locks migration 009: the
// built-in strategies of earlier releases had no time of day and fired on the
// scheduler's first scan after midnight. They now carry a concrete morning
// schedule that the strategy dialog shows and lets the user edit.
func TestDefaultStrategiesGetExplicitMorningSchedules(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	cases := []struct {
		name string
		want string
	}{
		{"默认里程碑提醒", "0 9 * * *"},
		{"月度汇总", "0 9 1 * *"},
	}
	for _, tc := range cases {
		var got string
		if err := database.QueryRow(`SELECT cron_expr FROM strategies WHERE name=?`, tc.name).Scan(&got); err != nil {
			t.Fatalf("read %s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s cron_expr = %q, want %q", tc.name, got, tc.want)
		}
	}
	// The cycle strategy stays on its interval trigger and has no cron.
	var cycle string
	if err := database.QueryRow(`SELECT cron_expr FROM strategies WHERE type='cycle'`).Scan(&cycle); err != nil {
		t.Fatal(err)
	}
	if cycle != "" {
		t.Errorf("cycle strategy got cron_expr %q, want empty", cycle)
	}
	var applied string
	if err := database.QueryRow(`SELECT name FROM schema_migrations WHERE name='009_strategy_schedules.sql'`).Scan(&applied); err != nil {
		t.Fatalf("migration 009 was not recorded: %v", err)
	}
}
