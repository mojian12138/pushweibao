package scheduler

import (
	"strings"
	"testing"
)

// TestStrategySendsTheEditedTemplate checks that a strategy bound to a
// template follows later edits of that template. The scan used to read the
// snapshot copied into the strategy when it was saved, so the list showed
// the new words while the phone kept receiving the old ones.
func TestStrategySendsTheEditedTemplate(t *testing.T) {
	s := newScheduler(t)
	s.Config.PushPlusToken = "global-test-token"
	seedDevicesForMilestones(t, s, 5)
	id := seedStrategy(t, s, "[90,60,30,7,0]", "快照旧正文 {{project}} {{milestone_items}}")
	res, err := s.DB.Exec(`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES('绑定模板','milestone','txt','旧标题','模板旧正文 {{project}} {{milestone_items}}','',0)`)
	if err != nil {
		t.Fatalf("insert template: %v", err)
	}
	tplID, _ := res.LastInsertId()
	if _, err = s.DB.Exec(`UPDATE strategies SET template_id=?,title_template='快照旧标题',format='txt',cron_expr='' WHERE id=?`, tplID, id); err != nil {
		t.Fatalf("bind template: %v", err)
	}
	// Edit the template after it was bound; the strategy snapshot stays old.
	if _, err = s.DB.Exec(`UPDATE push_templates SET format='markdown',title_template='【新模板】{{project}} 剩余 {{days}} 天',body_template='新模板正文：{{project}} {{sn}}\n\n{{milestone_items}}' WHERE id=?`, tplID); err != nil {
		t.Fatalf("edit template: %v", err)
	}

	scanAt(t, s, 15, 9)
	var title, msg, format string
	if err = s.DB.QueryRow(`SELECT title,message,format FROM notification_outbox LIMIT 1`).Scan(&title, &msg, &format); err != nil {
		t.Fatalf("read queued message: %v", err)
	}
	if title != "【新模板】项目A 剩余 5 天" {
		t.Errorf("title = %q, want the edited template title", title)
	}
	for _, want := range []string{"新模板正文", "项目A", "SN-A", "###"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message did not use the edited template, missing %q: %q", want, msg)
		}
	}
	for _, stale := range []string{"快照旧", "模板旧", "旧标题"} {
		if strings.Contains(title+"\n"+msg, stale) {
			t.Errorf("message still carries stale snapshot text %q: title=%q body=%q", stale, title, msg)
		}
	}
	if format != "markdown" {
		t.Errorf("format = %q, want the format of the live template", format)
	}
}
