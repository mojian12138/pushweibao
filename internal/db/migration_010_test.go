package db

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"
)

// TestMigration010MarksBuiltinsAndBackfillsOutboxStrategyID builds a
// database at the schema before migration 010, records pushes with only the
// strategy name, and checks that opening the database marks the seeded
// strategies as built-in, links the old pushes to their strategy and keeps
// the link clearable when the strategy is later deleted.
func TestMigration010MarksBuiltinsAndBackfillsOutboxStrategyID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(DELETE)")
	if err != nil {
		t.Fatal(err)
	}
	old.SetMaxOpenConns(1)
	if _, err = old.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(entries)
	for _, name := range entries {
		base := filepath.Base(name)
		if base[:3] >= "010" {
			continue
		}
		content, readErr := migrations.ReadFile(name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err = applyMigration(old, name, string(content)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	// A user strategy created before the upgrade and pushes recorded only
	// by strategy name.
	res, err := old.Exec(`INSERT INTO strategies(name,type,enabled,sort_order,offsets,template) VALUES('我的策略','monthly',1,40,'[30]','月度 {{month}}')`)
	if err != nil {
		t.Fatalf("seed custom strategy: %v", err)
	}
	customID, _ := res.LastInsertId()
	for _, row := range []struct {
		key  string
		name string
	}{
		{"ux-builtin", "默认里程碑提醒"},
		{"ux-custom", "我的策略"},
		{"ux-unknown", "已删除的策略"},
	} {
		if _, err = old.Exec(`INSERT INTO notification_outbox(dedupe_key,strategy_name,message) VALUES(?,?,'正文')`, row.key, row.name); err != nil {
			t.Fatalf("seed outbox %s: %v", row.key, err)
		}
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}

	database, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade database: %v", err)
	}
	defer database.Close()

	// The three seeded strategies are built-in, the user's own is not.
	wantBuiltin := map[string]int{"默认里程碑提醒": 1, "月度汇总": 1, "周期循环提醒": 1, "我的策略": 0}
	for name, want := range wantBuiltin {
		var got int
		if err = database.QueryRow(`SELECT builtin FROM strategies WHERE name=?`, name).Scan(&got); err != nil {
			t.Fatalf("read builtin for %s: %v", name, err)
		}
		if got != want {
			t.Errorf("%s builtin = %d, want %d", name, got, want)
		}
	}

	// Old pushes are linked by name; the unknown name stays unlinked.
	linked := map[string]sql.NullInt64{}
	rows, err := database.Query(`SELECT dedupe_key,strategy_id FROM notification_outbox WHERE dedupe_key LIKE 'ux-%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key string
		var id sql.NullInt64
		if err = rows.Scan(&key, &id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		linked[key] = id
	}
	rows.Close()
	var milestoneID int64
	if err = database.QueryRow(`SELECT id FROM strategies WHERE name='默认里程碑提醒'`).Scan(&milestoneID); err != nil {
		t.Fatal(err)
	}
	if !linked["ux-builtin"].Valid || linked["ux-builtin"].Int64 != milestoneID {
		t.Errorf("builtin push strategy_id = %v, want %d", linked["ux-builtin"], milestoneID)
	}
	if !linked["ux-custom"].Valid || linked["ux-custom"].Int64 != customID {
		t.Errorf("custom push strategy_id = %v, want %d", linked["ux-custom"], customID)
	}
	if linked["ux-unknown"].Valid {
		t.Errorf("unknown strategy name got linked to %v", linked["ux-unknown"])
	}

	// Deleting the strategy keeps the push and clears the link.
	if _, err = database.Exec(`DELETE FROM strategies WHERE id=?`, customID); err != nil {
		t.Fatal(err)
	}
	var after sql.NullInt64
	var count int
	if err = database.QueryRow(`SELECT strategy_id FROM notification_outbox WHERE dedupe_key='ux-custom'`).Scan(&after); err != nil {
		t.Fatalf("push row lost after strategy delete: %v", err)
	}
	if after.Valid {
		t.Errorf("strategy_id not cleared on delete: %v", after)
	}
	if err = database.QueryRow(`SELECT COUNT(*) FROM notification_outbox WHERE dedupe_key='ux-custom'`).Scan(&count); err != nil || count != 1 {
		t.Errorf("push row count = %d, err %v", count, err)
	}

	var recorded string
	if err = database.QueryRow(`SELECT name FROM schema_migrations WHERE name=?`, fmt.Sprint("010_notification_ux.sql")).Scan(&recorded); err != nil {
		t.Fatalf("migration 010 was not recorded: %v", err)
	}
}
