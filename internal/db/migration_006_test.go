package db

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"
)

// TestMigration006KeepsDevicesAndReferences builds a database at the schema
// before the optional-project migration, puts rows in it that point at a
// device, and checks that opening the database upgrades the devices table
// without losing the device, its strategy link or the notification that
// points at it.
func TestMigration006KeepsDevicesAndReferences(t *testing.T) {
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
		if filepath.Base(name) >= "006" {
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
	for _, statement := range []string{
		`INSERT INTO projects(id,name) VALUES(1,'旧项目')`,
		`INSERT INTO devices(id,project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,owner) VALUES(10,1,'华为','S5720','SN-OLD','2026-01-01','2026-12-31','active','张工')`,
		`INSERT INTO device_strategies(device_id,strategy_id) VALUES(10,1)`,
		`INSERT INTO notification_outbox(dedupe_key,device_id,project_name,message) VALUES('old-key',10,'旧项目','旧消息')`,
	} {
		if _, err = old.Exec(statement); err != nil {
			t.Fatalf("seed old schema: %v", err)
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

	var projectID sql.NullInt64
	var serial, owner string
	if err = database.QueryRow(`SELECT project_id,serial_number,owner FROM devices WHERE id=10`).Scan(&projectID, &serial, &owner); err != nil {
		t.Fatalf("old device lost: %v", err)
	}
	if !projectID.Valid || projectID.Int64 != 1 || serial != "SN-OLD" || owner != "张工" {
		t.Errorf("old device changed: project=%v serial=%q owner=%q", projectID, serial, owner)
	}
	var linked int
	if err = database.QueryRow(`SELECT COUNT(*) FROM device_strategies WHERE device_id=10`).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked != 1 {
		t.Errorf("strategy link lost: %d", linked)
	}
	var outboxDevice sql.NullInt64
	if err = database.QueryRow(`SELECT device_id FROM notification_outbox WHERE dedupe_key='old-key'`).Scan(&outboxDevice); err != nil {
		t.Fatal(err)
	}
	if !outboxDevice.Valid || outboxDevice.Int64 != 10 {
		t.Errorf("outbox link changed: %v", outboxDevice)
	}

	// New standalone devices and their cost rows work, and deleting the
	// device cascades to the costs while the outbox keeps its row with a
	// cleared link.
	res, err := database.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end) VALUES(NULL,'浪潮','NF5280M6','SN-SOLO','2026-01-01','2026-12-31')`)
	if err != nil {
		t.Fatalf("insert standalone device: %v", err)
	}
	soloID, _ := res.LastInsertId()
	if _, err = database.Exec(`INSERT INTO device_maintenance_costs(device_id,seq,amount_cents) VALUES(?,1,120050)`, soloID); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end) VALUES(NULL,'浪潮','NF5280M6','SN-SOLO','2026-01-01','2026-12-31')`); err == nil {
		t.Error("a duplicate standalone serial number was accepted")
	}
	if _, err = database.Exec(`DELETE FROM devices WHERE id=10`); err != nil {
		t.Fatal(err)
	}
	if err = database.QueryRow(`SELECT device_id FROM notification_outbox WHERE dedupe_key='old-key'`).Scan(&outboxDevice); err != nil {
		t.Fatal(err)
	}
	if outboxDevice.Valid {
		t.Errorf("deleting the device did not clear the outbox link: %v", outboxDevice)
	}
	if err = database.QueryRow(`SELECT COUNT(*) FROM device_strategies WHERE device_id=10`).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked != 0 {
		t.Errorf("deleting the device left %d strategy links; the rebuild lost the cascade", linked)
	}
	if _, err = database.Exec(`DELETE FROM devices WHERE id=?`, soloID); err != nil {
		t.Fatal(err)
	}
	var costs int
	if err = database.QueryRow(`SELECT COUNT(*) FROM device_maintenance_costs WHERE device_id=?`, soloID).Scan(&costs); err != nil {
		t.Fatal(err)
	}
	if costs != 0 {
		t.Errorf("deleting the device left %d cost rows", costs)
	}
}
