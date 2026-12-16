package db

import (
	"path/filepath"
	"testing"
)

// TestLookupIndexesExist checks the indexes added in 008: device saves and
// imports look projects up by name, and the log page reads attempts by
// outbox id.
func TestLookupIndexesExist(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, name := range []string{"idx_projects_name", "idx_attempts_outbox"} {
		var count int
		if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, name).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("index %s is missing", name)
		}
	}
}

// TestDeletingAProjectKeepsItsDevices locks the ON DELETE SET NULL rule:
// deleting a project turns its devices into standalone devices; it must not
// delete them.
func TestDeletingAProjectKeepsItsDevices(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	res, err := database.Exec(`INSERT INTO projects(name) VALUES('待删除项目')`)
	if err != nil {
		t.Fatal(err)
	}
	projectID, _ := res.LastInsertId()
	res, err = database.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end) VALUES(?,?,?,?,?,?)`,
		projectID, "H3C", "S5130", "SN-SET-NULL", "2026-01-01", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	deviceID, _ := res.LastInsertId()
	if _, err = database.Exec(`DELETE FROM projects WHERE id=?`, projectID); err != nil {
		t.Fatal(err)
	}
	var gotProjectID any
	if err = database.QueryRow(`SELECT project_id FROM devices WHERE id=?`, deviceID).Scan(&gotProjectID); err != nil {
		t.Fatalf("device disappeared with its project: %v", err)
	}
	if gotProjectID != nil {
		t.Errorf("project_id after project delete = %v, want NULL", gotProjectID)
	}
}
