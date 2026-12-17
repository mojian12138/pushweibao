package db

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestMigration011DeduplicatesTemplateNamesAndAddsUniqueIndex builds a
// database at the schema before migration 011 with case-insensitively
// duplicate template names (which the old check-then-insert could create),
// then opens it and checks the duplicates are renamed and the database
// itself refuses another duplicate.
func TestMigration011DeduplicatesTemplateNamesAndAddsUniqueIndex(t *testing.T) {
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
		if filepath.Base(name) >= "011" {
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
	seed := []string{
		`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('重复模板','milestone','markdown','t','b','',0)`,
		`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('重复模板','cycle','txt','t','b','',0)`,
		`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('重复模板 副本','monthly','markdown','t','b','',0)`,
		`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('CaseName','milestone','markdown','t','b','',0)`,
		`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('casename','milestone','markdown','t','b','',0)`,
	}
	for _, statement := range seed {
		if _, err = old.Exec(statement); err != nil {
			t.Fatalf("seed templates: %v", err)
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

	var recorded int
	if err = database.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name='011_unique_template_names.sql'`).Scan(&recorded); err != nil || recorded != 1 {
		t.Fatalf("migration 011 not recorded: %d %v", recorded, err)
	}
	var rows [][2]any
	query, err := database.Query(`SELECT id,name FROM push_templates ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for query.Next() {
		var id int64
		var name string
		if err = query.Scan(&id, &name); err != nil {
			query.Close()
			t.Fatal(err)
		}
		rows = append(rows, [2]any{id, name})
	}
	query.Close()
	if len(rows) != 8 {
		t.Fatalf("templates after migration=%d, want 3 builtins + 5 seeded", len(rows))
	}
	seen := map[string]bool{}
	names := []string{}
	for _, row := range rows {
		name := row[1].(string)
		names = append(names, name)
		key := strings.ToLower(name)
		if seen[key] {
			t.Fatalf("duplicate name survived migration: %v", names)
		}
		seen[key] = true
	}
	if rows[3][1] != "重复模板" {
		t.Errorf("first duplicate should keep its name, got %v", rows[3][1])
	}
	if rows[4][1] != "重复模板 副本 2" {
		t.Errorf("second duplicate = %v, want '重复模板 副本 2' (avoiding the existing 副本)", rows[4][1])
	}
	if rows[5][1] != "重复模板 副本" {
		t.Errorf("existing 副本 renamed unexpectedly: %v", rows[5][1])
	}
	// The index must reject a new duplicate regardless of case, and the
	// rename must be stable when the database is opened again.
	if _, err = database.Exec(`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('CASENAME','milestone','markdown','t','b','',0)`); err == nil {
		t.Fatal("unique index accepted a case-insensitive duplicate template name")
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer reopened.Close()
	var count int
	if err = reopened.QueryRow(`SELECT COUNT(*) FROM push_templates`).Scan(&count); err != nil || count != 8 {
		t.Fatalf("reopen changed template count: %d %v", count, err)
	}
}
