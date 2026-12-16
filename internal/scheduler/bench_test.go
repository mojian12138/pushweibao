package scheduler

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"maintenance-reminder/internal/config"
	"maintenance-reminder/internal/db"
	"maintenance-reminder/internal/push"
)

func newBenchScheduler(b *testing.B, devices int, strategyKind string) *Scheduler {
	b.Helper()
	database, err := db.Open(filepath.Join(b.TempDir(), "sched.db"))
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	b.Cleanup(func() { database.Close() })
	cfg := config.Config{Timezone: "Asia/Shanghai"}
	fixed := time.Date(2026, 12, 16, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	s := &Scheduler{DB: database, Config: cfg, Push: push.NewClient(), Now: func() time.Time { return fixed }}
	if _, err = database.Exec(`UPDATE strategies SET enabled=0`); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err = database.Exec(`INSERT INTO users(username,password_hash,role,must_change_password,active) VALUES(?, 'x','admin',0,1)`, fmt.Sprintf("user%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	if _, err = database.Exec(`INSERT INTO push_tokens(name,kind,token_value,enabled) VALUES('默认令牌','user','bench-token',1)`); err != nil {
		b.Fatal(err)
	}
	tx, err := database.Begin()
	if err != nil {
		b.Fatal(err)
	}
	projectIDs := make([]int64, 10)
	for i := range projectIDs {
		res, e := tx.Exec(`INSERT INTO projects(name,customer,contact,owner) VALUES(?,?,?,?)`, fmt.Sprintf("项目-%02d", i), "客户", "联系人", "负责人")
		if e != nil {
			b.Fatal(e)
		}
		projectIDs[i], _ = res.LastInsertId()
	}
	today := fixed.Format("2006-01-02")
	for i := 0; i < devices; i++ {
		days := (i % 121) - 30
		if strategyKind == "per" {
			days = 0
		}
		end := fixed.AddDate(0, 0, days).Format("2006-01-02")
		if _, err = tx.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes,owner,contract_no) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			projectIDs[i%len(projectIDs)], "H3C", "S5130", fmt.Sprintf("SN-%08d", i), today, end, "active", "备注", "张工", fmt.Sprintf("HT-%06d", i)); err != nil {
			b.Fatal(err)
		}
	}
	var templateBody, title string
	switch strategyKind {
	case "window":
		templateBody = "## {{month}} 月度汇总\n\n共 {{count}} 台即将到期。\n\n{{upcoming_section}}\n\n{{expired_section}}"
		title = "共 {{count}} 台"
	default:
		templateBody = "项目：{{project}}｜设备：{{vendor}} {{model}}｜SN：{{sn}}｜剩余：{{days}} 天｜负责人：{{owner}}"
		title = "剩余 {{days}} 天"
	}
	if _, err = tx.Exec(`INSERT INTO strategies(name,type,enabled,sort_order,offsets,monthly_day,horizon_days,cycle_threshold,cycle_interval,template,title_template,recipients,format) VALUES(?,?,1,1,'[90,60,30,7,0]',1,90,30,7,?,?,?,?)`,
		"基准策略", "milestone", templateBody, title, `["user0","user1","user2"]`, "markdown"); err != nil {
		b.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkScanWindow500(b *testing.B) {
	s := newBenchScheduler(b, 500, "window")
	ctx := context.Background()
	// Warm up: the first scan sets last_scan_date and queues the messages.
	if err := s.Scan(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Scan(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScanPerDevice500(b *testing.B) {
	s := newBenchScheduler(b, 500, "per")
	ctx := context.Background()
	if err := s.Scan(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Scan(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
