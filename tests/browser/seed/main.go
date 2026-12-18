// Command seed prepares a throw-away database for the browser regression
// tests. It is only used by CI and local browser checks; the production binary
// still creates its first administrator through the interactive console.
package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/db"
)

func main() {
	dbPath := flag.String("db", "browser.db", "database file to create")
	password := flag.String("password", "BrowserAdmin12345", "initial admin password")
	flag.Parse()

	database, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer database.Close()

	hash, err := auth.HashPassword(*password)
	if err != nil {
		log.Fatalf("hash password: %v", err)
	}
	if _, err = database.Exec(`INSERT OR REPLACE INTO users(id,username,password_hash,role,must_change_password,active) VALUES(1,'admin',?,'admin',0,1)`, hash); err != nil {
		log.Fatalf("insert admin: %v", err)
	}
	project, err := database.Exec(`INSERT INTO projects(name,customer,contact,customer_phone,owner,notes) VALUES('E2E 维保项目','E2E 客户','王经理','13800001111','张工','浏览器测试项目')`)
	if err != nil {
		log.Fatalf("insert project: %v", err)
	}
	projectID, _ := project.LastInsertId()

	today := time.Now().In(time.FixedZone("CST", 8*3600))
	start := today.AddDate(0, 0, -365).Format("2006-01-02")
	end := today.AddDate(0, 0, 3).Format("2006-01-02")
	if _, err = database.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes) VALUES(?,?,?,?,?,?,'active','浏览器测试设备')`,
		projectID, "华为", "E2E-Model", "SN-E2E-0001", start, end); err != nil {
		log.Fatalf("insert device: %v", err)
	}
	fmt.Println("seeded browser database")
}
