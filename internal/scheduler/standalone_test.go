package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestScanQueuesMilestoneForStandaloneDevice(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=0`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE strategies SET enabled=1,offsets='[10]',recipients='["admin"]',template='{{project}}|{{vendor}}|{{model}}|{{sn}}|剩余{{days}}天',title_template='',cron_expr='' WHERE name='默认里程碑提醒'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO users(username,password_hash,role,active) VALUES('admin','x','admin',1)`); err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(time.FixedZone("CST", 8*60*60)).Format("2006-01-02")
	end := dateOffset(today, 10)
	if _, err := s.DB.Exec(`INSERT INTO devices(project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status) VALUES(NULL,?,?,?,?,?,?)`, "浪潮", "NF5280M6", "SN-SOLO", today, end, "active"); err != nil {
		t.Fatal(err)
	}
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	var msg string
	if err := s.DB.QueryRow(`SELECT message FROM notification_outbox LIMIT 1`).Scan(&msg); err != nil {
		t.Fatalf("standalone device did not queue a message: %v", err)
	}
	if !strings.Contains(msg, "单采") || !strings.Contains(msg, "SN-SOLO") || strings.Contains(msg, "{{") {
		t.Errorf("unexpected standalone message: %q", msg)
	}
}
