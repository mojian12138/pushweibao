package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenTightensDatabasePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.db")
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	database.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("database mode = %o, want 0600", info.Mode().Perm())
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO schema_migrations(name) VALUES('999_future.sql')`); err != nil {
		t.Fatal(err)
	}
	database.Close()
	if _, err = Open(path); err == nil || !strings.Contains(err.Error(), "999_future.sql") {
		t.Fatalf("expected newer-schema refusal, got %v", err)
	}
}

func TestOpenSnapshotsBeforePendingMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upgrade.db")
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO projects(name) VALUES('迁移前项目')`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`DROP INDEX idx_push_templates_name_nocase`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`DELETE FROM schema_migrations WHERE name='011_unique_template_names.sql'`); err != nil {
		t.Fatal(err)
	}
	database.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen with pending migration: %v", err)
	}
	defer reopened.Close()
	matches, err := filepath.Glob(path + ".pre-migrate-*.bak")
	if err != nil || len(matches) != 1 {
		t.Fatalf("pre-migration snapshots = %v, err=%v", matches, err)
	}
	info, err := os.Stat(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("snapshot mode = %o, want 0600", info.Mode().Perm())
	}
	snapshot, err := sql.Open("sqlite", "file:"+matches[0]+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var name string
	if err = snapshot.QueryRow(`SELECT name FROM projects LIMIT 1`).Scan(&name); err != nil || name != "迁移前项目" {
		t.Fatalf("snapshot project = %q, err=%v", name, err)
	}
	var indexCount int
	if err = reopened.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_push_templates_name_nocase'`).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("migration was not reapplied: count=%d err=%v", indexCount, err)
	}
}
