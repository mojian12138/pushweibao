package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"maintenance-reminder/internal/push"
)

func TestCronDescribeReturnsNextThreeAndTimezone(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/cron-describe", map[string]any{"expr": "0 9 * * *"})
	if status != 200 {
		t.Fatalf("status %d: %v", status, out)
	}
	data := out["data"].(map[string]any)
	if data["timezone"] != "Asia/Shanghai" {
		t.Errorf("timezone = %v, want Asia/Shanghai", data["timezone"])
	}
	if offset, _ := data["timezone_offset"].(string); offset == "" {
		t.Errorf("timezone_offset is missing")
	}
	fires, _ := data["next_fires"].([]any)
	if len(fires) != 3 {
		t.Fatalf("next_fires has %d items, want 3: %v", len(fires), data["next_fires"])
	}
	if data["next"] != fires[0] {
		t.Errorf("next = %v, want %v", data["next"], fires[0])
	}
	for i := 1; i < len(fires); i++ {
		if fires[i] == fires[i-1] {
			t.Errorf("next_fires repeats %v", fires[i])
		}
	}

	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/cron-describe", map[string]any{"expr": "61 * * * *"})
	if status != 400 {
		t.Fatalf("invalid cron status %d: %v", status, out)
	}
}

func TestStrategyListCarriesBuiltinNextFiresRecipientsAndLastPush(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodGet, "/api/strategies", nil)
	if status != 200 {
		t.Fatalf("list status %d: %v", status, out)
	}
	list := out["data"].([]any)
	if len(list) < 3 {
		t.Fatalf("expected the seeded strategies, got %d", len(list))
	}
	var builtinID int64
	for _, item := range list {
		x := item.(map[string]any)
		if x["name"] == "默认里程碑提醒" {
			builtinID = int64(x["id"].(float64))
			if x["builtin"] != true {
				t.Errorf("seeded strategy %v is not marked builtin", x["name"])
			}
			if x["next_fire"] == "" || x["next_fire"] == nil {
				t.Errorf("builtin strategy has no next_fire: %v", x)
			}
			if fires, _ := x["next_fires"].([]any); len(fires) != 3 {
				t.Errorf("builtin strategy next_fires = %v, want 3", x["next_fires"])
			}
			recipients, _ := x["resolved_recipients"].([]any)
			if len(recipients) != 1 || recipients[0] != "admin" {
				t.Errorf("resolved_recipients = %v, want [admin]", x["resolved_recipients"])
			}
		}
	}
	if builtinID == 0 {
		t.Fatal("seeded builtin strategy not found")
	}

	// A user strategy is not marked builtin.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "用户策略", "type": "monthly", "enabled": true, "cron_expr": "0 9 1 * *",
	})
	if status != 200 {
		t.Fatalf("create strategy: %d %v", status, out)
	}
	custom := out["data"].(map[string]any)
	if custom["builtin"] != false {
		t.Errorf("custom strategy has builtin=%v", custom["builtin"])
	}
	customID := int64(custom["id"].(float64))

	// A queued record linked to the strategy shows as its latest push and in
	// its own record list.
	if _, err := database.Exec(`INSERT INTO notification_outbox(dedupe_key,strategy_id,strategy_name,trigger_point,recipient,title,message,status,attempts,next_attempt,last_error,created_at,sent_at) VALUES('ux-1',?,'用户策略','30 天','admin','标题','正文','failed',2,CURRENT_TIMESTAMP,'推送失败','2026-01-02 09:00:00','')`, customID); err != nil {
		t.Fatal(err)
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies", nil)
	if status != 200 {
		t.Fatalf("list after outbox: %d %v", status, out)
	}
	for _, item := range out["data"].([]any) {
		x := item.(map[string]any)
		if int64(x["id"].(float64)) != customID {
			continue
		}
		last, _ := x["last_push"].(map[string]any)
		if last == nil || last["status"] != "failed" || last["at"] != "2026-01-02 09:00:00" {
			t.Errorf("last_push = %v, want the failed queued record", x["last_push"])
		}
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies/"+itoa(customID)+"/notifications", nil)
	if status != 200 {
		t.Fatalf("strategy notifications status %d: %v", status, out)
	}
	rows, _ := out["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("strategy notifications = %v, want 1 row", out["data"])
	}
	row := rows[0].(map[string]any)
	if int64(row["strategy_id"].(float64)) != customID || row["title"] != "标题" || row["attempts"].(float64) != 2 {
		t.Errorf("unexpected record row: %v", row)
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/notifications?strategy_id="+itoa(customID), nil)
	if status != 200 {
		t.Fatalf("filtered notifications status %d: %v", status, out)
	}
	if rows, _ := out["data"].([]any); len(rows) != 1 {
		t.Errorf("filtered notifications returned %d rows, want 1", len(rows))
	}
	// Deleting the strategy leaves the record, with the link cleared.
	status, _ = do(t, server, cookie, csrf, http.MethodDelete, "/api/strategies/"+itoa(customID), nil)
	if status != 200 {
		t.Fatalf("delete strategy status %d", status)
	}
	var linked int
	var outboxCount int
	if err := database.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN strategy_id IS NULL THEN 1 ELSE 0 END),0) FROM notification_outbox WHERE dedupe_key='ux-1'`).Scan(&outboxCount, &linked); err != nil {
		t.Fatal(err)
	}
	if outboxCount != 1 || linked != 1 {
		t.Errorf("outbox after strategy delete: count=%d linkedCleared=%d", outboxCount, linked)
	}
}

func TestStrategyResetPreviewAndReset(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodGet, "/api/strategies", nil)
	if status != 200 {
		t.Fatalf("list: %d %v", status, out)
	}
	var builtin map[string]any
	for _, item := range out["data"].([]any) {
		x := item.(map[string]any)
		if x["builtin"] == true {
			builtin = x
			break
		}
	}
	if builtin == nil {
		t.Fatal("no builtin strategy")
	}
	id := int64(builtin["id"].(float64))
	// Change the builtin strategy through the API.
	payload := map[string]any{
		"name": "改过的名字", "type": builtin["type"], "enabled": false,
		"offsets": []int{30, 7}, "monthly_day": 5, "horizon_days": 30,
		"cycle_threshold": 10, "cycle_interval": 3, "template": builtin["template"],
		"title_template": builtin["title_template"], "item_template": builtin["item_template"],
		"recipients": []string{"admin"}, "token_id": 0, "format": builtin["format"],
		"cron_expr": "15 8 * * *", "template_id": builtin["template_id"], "sort_order": builtin["sort_order"],
	}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/strategies/"+itoa(id), payload)
	if status != 200 {
		t.Fatalf("update builtin: %d %v", status, out)
	}

	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies/"+itoa(id)+"/reset-preview", nil)
	if status != 200 {
		t.Fatalf("reset preview: %d %v", status, out)
	}
	defaults := out["data"].(map[string]any)["defaults"].(map[string]any)
	if defaults["name"] != "默认里程碑提醒" || defaults["cron_expr"] != "0 9 * * *" || defaults["enabled"] != true {
		t.Errorf("unexpected reset defaults: %v", defaults)
	}
	if defaults["template_id"].(float64) <= 0 || defaults["template_name"] == "" {
		t.Errorf("reset defaults do not name the builtin template: %v", defaults)
	}

	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/"+itoa(id)+"/reset", map[string]any{})
	if status != 200 {
		t.Fatalf("reset: %d %v", status, out)
	}
	_, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies", nil)
	for _, item := range out["data"].([]any) {
		x := item.(map[string]any)
		if int64(x["id"].(float64)) != id {
			continue
		}
		if x["name"] != "默认里程碑提醒" || x["cron_expr"] != "0 9 * * *" || x["enabled"] != true {
			t.Errorf("strategy was not reset: %v", x)
		}
		if recips, _ := x["recipients"].([]any); len(recips) != 0 {
			t.Errorf("reset did not clear recipients: %v", x["recipients"])
		}
	}

	// A user strategy cannot be reset.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "自定义", "type": "milestone", "enabled": true,
	})
	if status != 200 {
		t.Fatalf("create custom: %d %v", status, out)
	}
	customID := int64(out["data"].(map[string]any)["id"].(float64))
	status, _ = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies/"+itoa(customID)+"/reset-preview", nil)
	if status != 400 {
		t.Errorf("reset preview of custom status %d, want 400", status)
	}
	status, _ = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/"+itoa(customID)+"/reset", map[string]any{})
	if status != 400 {
		t.Errorf("reset of custom status %d, want 400", status)
	}
}

func TestTemplateReferencesCopyResetPreviewAndDuplicateName(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	_, out := do(t, server, cookie, csrf, http.MethodGet, "/api/push-templates", nil)
	list := out["data"].([]any)
	var builtin map[string]any
	for _, item := range list {
		x := item.(map[string]any)
		if x["builtin"] == true && x["kind"] == "milestone" {
			builtin = x
			break
		}
	}
	if builtin == nil {
		t.Fatal("no builtin milestone template")
	}
	tplID := int64(builtin["id"].(float64))
	for _, field := range []string{"default_title_template", "default_body_template", "references", "reference_strategies"} {
		if _, ok := builtin[field]; !ok {
			t.Errorf("template list is missing %q", field)
		}
	}

	// A strategy pointing at the template makes it referenced.
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "引用策略", "type": "milestone", "enabled": true, "template_id": tplID,
	})
	if status != 200 {
		t.Fatalf("create strategy: %d %v", status, out)
	}
	_, out = do(t, server, cookie, csrf, http.MethodGet, "/api/push-templates", nil)
	for _, item := range out["data"].([]any) {
		x := item.(map[string]any)
		if int64(x["id"].(float64)) != tplID {
			continue
		}
		if int(x["references"].(float64)) < 1 {
			t.Errorf("references = %v, want >= 1", x["references"])
		}
		found := false
		for _, ref := range x["reference_strategies"].([]any) {
			r := ref.(map[string]any)
			if r["name"] == "引用策略" {
				found = true
			}
		}
		if !found {
			t.Errorf("reference_strategies does not name the strategy: %v", x["reference_strategies"])
		}
	}

	// Edit the builtin template; reset-preview shows current and default, and
	// reset restores the default words.
	current := map[string]any{
		"name": builtin["name"], "kind": builtin["kind"], "format": builtin["format"],
		"title_template": "改过的标题", "body_template": "改过的正文\n{{milestone_items}}", "item_template": "",
	}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/push-templates/"+itoa(tplID), current)
	if status != 200 {
		t.Fatalf("edit builtin template: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/push-templates/"+itoa(tplID)+"/reset-preview", nil)
	if status != 200 {
		t.Fatalf("reset preview status %d: %v", status, out)
	}
	preview := out["data"].(map[string]any)
	cur := preview["current"].(map[string]any)
	def := preview["default"].(map[string]any)
	if cur["title_template"] != "改过的标题" {
		t.Errorf("current title = %v", cur["title_template"])
	}
	if def["title_template"] == cur["title_template"] || !strings.Contains(def["body_template"].(string), "{{milestone_items}}") {
		t.Errorf("default content is not the shipped one: %v", def)
	}
	if refs, _ := preview["references"].([]any); len(refs) < 1 {
		t.Errorf("reset preview references = %v", preview["references"])
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates/"+itoa(tplID)+"/reset", map[string]any{})
	if status != 200 {
		t.Fatalf("reset status %d: %v", status, out)
	}
	var restoredTitle, restoredBody string
	if status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/push-templates", nil); status != 200 {
		t.Fatalf("list templates: %d %v", status, out)
	}
	for _, item := range out["data"].([]any) {
		x := item.(map[string]any)
		if int64(x["id"].(float64)) == tplID {
			restoredTitle, _ = x["title_template"].(string)
			restoredBody, _ = x["body_template"].(string)
		}
	}
	if restoredTitle != def["title_template"] || restoredBody != def["body_template"] {
		t.Errorf("reset did not restore defaults: title=%q body=%q", restoredTitle, restoredBody)
	}

	// Copy creates a user template with a free name; copying twice numbers it.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates/"+itoa(tplID)+"/copy", map[string]any{})
	if status != 200 {
		t.Fatalf("copy status %d: %v", status, out)
	}
	copied := out["data"].(map[string]any)
	copyID := int64(copied["id"].(float64))
	if copied["builtin"] != false || copied["name"] != builtin["name"].(string)+" 副本" {
		t.Errorf("unexpected copy: %v", copied)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates/"+itoa(tplID)+"/copy", map[string]any{})
	if status != 200 {
		t.Fatalf("second copy status %d: %v", status, out)
	}
	second := out["data"].(map[string]any)
	if second["name"] == copied["name"] {
		t.Errorf("second copy reused the name %v", second["name"])
	}
	// A custom template cannot be reset.
	status, _ = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates/"+itoa(copyID)+"/reset", map[string]any{})
	if status != 400 {
		t.Errorf("reset custom template status %d, want 400", status)
	}
	// The built-in template itself stays protected.
	status, out = do(t, server, cookie, csrf, http.MethodDelete, "/api/push-templates/"+itoa(tplID), nil)
	if status != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "内置模板") {
		t.Errorf("delete builtin template: %d %v", status, out)
	}
	// A user template that a strategy points at names the referencing
	// strategies and is not deleted. Point the strategy at the copy.
	_, listOut := do(t, server, cookie, csrf, http.MethodGet, "/api/strategies", nil)
	var refStrategyID int64
	for _, item := range listOut["data"].([]any) {
		x := item.(map[string]any)
		if x["name"] == "引用策略" {
			refStrategyID = int64(x["id"].(float64))
		}
	}
	if refStrategyID == 0 {
		t.Fatal("referencing strategy not found")
	}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/strategies/"+itoa(refStrategyID), map[string]any{
		"name": "引用策略", "type": "milestone", "enabled": true, "template_id": copyID,
	})
	if status != 200 {
		t.Fatalf("point strategy at copy: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodDelete, "/api/push-templates/"+itoa(copyID), nil)
	if status != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "引用策略") {
		t.Errorf("delete referenced custom template: %d %v", status, out)
	}
	// Detach the strategy before deleting the copy below.
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/strategies/"+itoa(refStrategyID), map[string]any{
		"name": "引用策略", "type": "milestone", "enabled": true, "template_id": 0,
	})
	if status != 200 {
		t.Fatalf("detach strategy from copy: %d %v", status, out)
	}

	// Duplicate names are refused; the same template keeping its name is fine.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates", map[string]any{
		"name": copied["name"], "kind": "milestone", "format": "markdown", "body_template": "{{milestone_items}}",
	})
	if status != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "已存在") {
		t.Errorf("duplicate template name: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/push-templates/"+itoa(copyID), map[string]any{
		"name": copyIDName(copied["name"]), "kind": "milestone", "format": "markdown", "body_template": copied["body_template"], "title_template": copied["title_template"],
	})
	if status != 200 {
		t.Errorf("updating a template with its own name failed: %d %v", status, out)
	}
	// An unreferenced custom template can be deleted.
	status, _ = do(t, server, cookie, csrf, http.MethodDelete, "/api/push-templates/"+itoa(copyID), nil)
	if status != 200 {
		t.Errorf("delete unreferenced copy status %d", status)
	}
}

func copyIDName(v any) string {
	s, _ := v.(string)
	return s
}

func TestStrategySaveRejectsMonthlyDayOutsideOneToTwentyEight(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "每月29日", "type": "monthly", "enabled": true, "monthly_day": 29, "cron_expr": "0 9 29 * *",
	})
	if status != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "1-28") {
		t.Fatalf("monthly_day 29 accepted: %d %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "每月28日", "type": "monthly", "enabled": true, "monthly_day": 28, "cron_expr": "0 9 28 * *",
	})
	if status != 200 {
		t.Fatalf("monthly_day 28 refused: %d %v", status, out)
	}
	// Editing via PUT is validated too.
	id := int64(out["data"].(map[string]any)["id"].(float64))
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/strategies/"+itoa(id), map[string]any{
		"name": "每月30日", "type": "monthly", "enabled": true, "monthly_day": 30, "cron_expr": "0 9 30 * *",
	})
	if status != 400 {
		t.Fatalf("monthly_day 30 accepted on update: %d %v", status, out)
	}
}

func TestStrategyTestPushReportsActualReceiver(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"msg":"执行成功","data":"msg-ux-1"}`))
	}))
	defer fake.Close()
	original := push.Endpoint
	push.Endpoint = fake.URL
	defer func() { push.Endpoint = original }()

	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	_, out := do(t, server, cookie, csrf, http.MethodPost, "/api/push-tokens", map[string]any{
		"name": "运维组", "kind": "user", "token": "secret-token", "channel": "wechat", "template": "txt", "enabled": true,
	})
	if out["ok"] != true {
		t.Fatalf("create token: %v", out)
	}
	tokenID := int64(out["data"].(map[string]any)["id"].(float64))
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "接收人测试", "type": "milestone", "enabled": true, "recipients": []string{"admin"}, "token_id": tokenID,
	})
	if out["ok"] != true {
		t.Fatalf("create strategy: %v", out)
	}
	strategyID := int64(out["data"].(map[string]any)["id"].(float64))

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/"+itoa(strategyID)+"/test", map[string]any{
		"title": "测试标题", "content": "测试正文",
	})
	if status != 200 {
		t.Fatalf("test push status %d: %v", status, out)
	}
	data := out["data"].(map[string]any)
	if data["sent"] != true || data["msg_id"] != "msg-ux-1" {
		t.Errorf("unexpected test push result: %v", data)
	}
	if data["receiver"] != "运维组" || data["token_name"] != "运维组" || data["channel"] != "wechat" {
		t.Errorf("test push did not report the real receiver/channel: %v", data)
	}
	if data["recipients_text"] != "admin" {
		t.Errorf("recipients_text = %v, want admin", data["recipients_text"])
	}
	recips, _ := data["recipients"].([]any)
	if len(recips) != 1 || recips[0] != "admin" {
		t.Errorf("recipients = %v, want [admin]", data["recipients"])
	}
}

func TestPreviewReportsWindowCount(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	_, out := do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"vendor": "华为", "model": "S5720", "serial_number": "SN-PV-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2026-12-31", "status": "active",
	})
	if out["ok"] != true {
		t.Fatalf("create device: %v", out)
	}
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/preview/strategy", map[string]any{
		"kind": "milestone", "mode": "real", "title": "", "content": "{{milestone_items}}", "format": "markdown",
		"offsets": []int{400}, "window_days": 400,
	})
	if status != 200 {
		t.Fatalf("preview status %d: %v", status, out)
	}
	data := out["data"].(map[string]any)
	if count, ok := data["window_count"]; !ok {
		t.Errorf("preview response has no window_count: %v", data)
	} else if int(count.(float64)) != 1 {
		t.Errorf("window_count = %v, want 1", count)
	}
}

func TestStrategyCardTestPushRendersRealMessageAndRecords(t *testing.T) {
	captured := &capturedRequest{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		captured.set(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"msg":"执行成功","data":"msg-auto-1"}`))
	}))
	defer fake.Close()
	original := push.Endpoint
	push.Endpoint = fake.URL
	defer func() { push.Endpoint = original }()

	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	_, out := do(t, server, cookie, csrf, http.MethodPost, "/api/projects", map[string]any{
		"name": "自动渲染项目", "customer": "自动渲染客户",
	})
	if out["ok"] != true {
		t.Fatalf("create project: %v", out)
	}
	projectID := int64(out["data"].(map[string]any)["id"].(float64))
	end := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).AddDate(0, 0, 10).Format("2006-01-02")
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_id": projectID, "vendor": "华为", "model": "S5720", "serial_number": "SN-AUTO-1",
		"maintenance_start": "2026-01-01", "maintenance_end": end, "status": "active",
	})
	if out["ok"] != true {
		t.Fatalf("create device: %v", out)
	}
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-tokens", map[string]any{
		"name": "自动测试令牌", "kind": "user", "token": "secret-token", "channel": "wechat", "template": "txt", "enabled": true,
	})
	if out["ok"] != true {
		t.Fatalf("create token: %v", out)
	}
	tokenID := int64(out["data"].(map[string]any)["id"].(float64))
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates", map[string]any{
		"name": "自动测试模板", "kind": "milestone", "format": "txt",
		"title_template": "设备 {{device}} 提醒",
		"body_template":  "项目 {{project}} 设备 {{model}} SN {{sn}} 剩余 {{days}} 天",
	})
	if out["ok"] != true {
		t.Fatalf("create template: %v", out)
	}
	templateID := int64(out["data"].(map[string]any)["id"].(float64))
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "自动测试策略", "type": "milestone", "enabled": true, "template_id": templateID,
		"offsets": []int{30}, "recipients": []string{"admin"}, "token_id": tokenID, "cron_expr": "0 9 * * *",
	})
	if out["ok"] != true {
		t.Fatalf("create strategy: %v", out)
	}
	strategyID := int64(out["data"].(map[string]any)["id"].(float64))

	// No title or content: the server renders the strategy's live template
	// with the real devices, the same message a trigger would send.
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/"+itoa(strategyID)+"/test", map[string]any{})
	if status != 200 {
		t.Fatalf("auto-render test push status %d: %v", status, out)
	}
	data := out["data"].(map[string]any)
	if data["sent"] != true || data["msg_id"] != "msg-auto-1" {
		t.Errorf("unexpected test push result: %v", data)
	}
	if data["recorded"] != true || data["record_id"].(float64) <= 0 {
		t.Errorf("test push was not recorded: %v", data)
	}
	if data["receiver"] != "自动测试令牌" || data["channel"] != "wechat" {
		t.Errorf("receiver/channel = %v/%v", data["receiver"], data["channel"])
	}
	if data["window_count"].(float64) != 1 {
		t.Errorf("window_count = %v, want 1", data["window_count"])
	}
	body, _ := captured.get()
	content, _ := body["content"].(string)
	title, _ := body["title"].(string)
	if strings.Contains(content, "{{") || strings.Contains(title, "{{") {
		t.Errorf("auto-rendered test message still has markers: %q / %q", title, content)
	}
	for _, want := range []string{"自动渲染项目", "S5720", "SN-AUTO-1"} {
		if !strings.Contains(content, want) {
			t.Errorf("auto-rendered content %q missing %q", content, want)
		}
	}
	if title != "设备 华为 S5720 提醒" {
		t.Errorf("auto-rendered title = %q", title)
	}

	// The strategy's record dialog now lists the test push as sent.
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies/"+itoa(strategyID)+"/notifications", nil)
	if status != 200 {
		t.Fatalf("strategy notifications status %d: %v", status, out)
	}
	rows, _ := out["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("strategy notifications = %v, want 1 test row", out["data"])
	}
	row := rows[0].(map[string]any)
	if row["trigger"] != "测试推送" || row["status"] != "sent" || row["title"] != title || row["message"] != content {
		t.Errorf("unexpected test record: %v", row)
	}
	if row["token_name"] != "自动测试令牌" || row["channel"] != "wechat" || row["msg_id"] != "msg-auto-1" {
		t.Errorf("test record is missing delivery details: %v", row)
	}
	if int64(row["strategy_id"].(float64)) != strategyID {
		t.Errorf("test record strategy_id = %v, want %d", row["strategy_id"], strategyID)
	}

	// The card's latest push now reflects the test push.
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies", nil)
	if status != 200 {
		t.Fatalf("list strategies: %d %v", status, out)
	}
	found := false
	for _, item := range out["data"].([]any) {
		x := item.(map[string]any)
		if int64(x["id"].(float64)) != strategyID {
			continue
		}
		last, _ := x["last_push"].(map[string]any)
		if last == nil || last["status"] != "sent" || last["trigger"] != "测试推送" {
			t.Errorf("last_push = %v, want the test push", x["last_push"])
		}
		found = true
	}
	if !found {
		t.Fatal("test strategy not found in list")
	}
}

func TestDraftStrategyTestPushRecordsAgainstExistingStrategy(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"msg":"执行成功","data":"msg-draft-1"}`))
	}))
	defer fake.Close()
	original := push.Endpoint
	push.Endpoint = fake.URL
	defer func() { push.Endpoint = original }()

	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	_, out := do(t, server, cookie, csrf, http.MethodPost, "/api/push-tokens", map[string]any{
		"name": "草稿测试令牌", "kind": "user", "token": "secret-token", "channel": "wechat", "template": "txt", "enabled": true,
	})
	tokenID := int64(out["data"].(map[string]any)["id"].(float64))
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "草稿记录策略", "type": "milestone", "enabled": true, "recipients": []string{"admin"},
	})
	if out["ok"] != true {
		t.Fatalf("create strategy: %v", out)
	}
	strategyID := int64(out["data"].(map[string]any)["id"].(float64))

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/test", map[string]any{
		"title": "编辑中的标题", "content": "编辑中的正文", "name": "草稿记录策略",
		"token_id": tokenID, "recipients": `["admin"]`, "format": "txt", "strategy_id": strategyID,
	})
	if status != 200 {
		t.Fatalf("draft test status %d: %v", status, out)
	}
	data := out["data"].(map[string]any)
	if data["recorded"] != true || data["record_id"].(float64) <= 0 {
		t.Errorf("draft test was not recorded: %v", data)
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies/"+itoa(strategyID)+"/notifications", nil)
	if status != 200 {
		t.Fatalf("records status %d: %v", status, out)
	}
	rows, _ := out["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("records = %v, want 1 draft test row", out["data"])
	}
	row := rows[0].(map[string]any)
	if row["trigger"] != "测试推送（编辑界面）" || row["status"] != "sent" || row["title"] != "编辑中的标题" || row["message"] != "编辑中的正文" {
		t.Errorf("unexpected draft test record: %v", row)
	}
	if row["token_name"] != "草稿测试令牌" || row["msg_id"] != "msg-draft-1" {
		t.Errorf("draft test record missing delivery details: %v", row)
	}
}

func TestFailedStrategyTestPushIsRecorded(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":903,"msg":"invalid token","data":""}`))
	}))
	defer fake.Close()
	original := push.Endpoint
	push.Endpoint = fake.URL
	defer func() { push.Endpoint = original }()

	server, _ := newTestServer(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	_, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "失败记录策略", "type": "milestone", "enabled": true, "recipients": []string{"admin"},
	})
	if out["ok"] != true {
		t.Fatalf("create strategy: %v", out)
	}
	strategyID := int64(out["data"].(map[string]any)["id"].(float64))

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/"+itoa(strategyID)+"/test", map[string]any{
		"title": "会失败的标题", "content": "会失败的正文", "format": "txt",
	})
	if status != 502 {
		t.Fatalf("failed test push status %d, want 502: %v", status, out)
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/strategies/"+itoa(strategyID)+"/notifications", nil)
	if status != 200 {
		t.Fatalf("records status %d: %v", status, out)
	}
	rows, _ := out["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("records = %v, want 1 failed row", out["data"])
	}
	row := rows[0].(map[string]any)
	if row["status"] != "failed" || row["last_error"] == "" || row["title"] != "会失败的标题" {
		t.Errorf("unexpected failed test record: %v", row)
	}
}
