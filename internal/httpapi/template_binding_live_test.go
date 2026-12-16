package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"maintenance-reminder/internal/push"
)

// TestStrategyTestPushUsesTheEditedTemplate checks that testing a saved
// strategy sends the current words of its bound template, not the snapshot
// left in the strategy when the template was edited afterwards.
func TestStrategyTestPushUsesTheEditedTemplate(t *testing.T) {
	captured := &capturedRequest{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		captured.set(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"msg":"执行成功","data":"msg-live-1"}`))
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
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/push-templates", map[string]any{
		"name": "测试模板", "kind": "milestone", "format": "txt",
		"title_template": "标题", "body_template": "旧模板内容",
	})
	if out["ok"] != true {
		t.Fatalf("create template: %v", out)
	}
	tplID := int64(out["data"].(map[string]any)["id"].(float64))
	_, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies", map[string]any{
		"name": "测试策略", "type": "milestone", "enabled": true, "template_id": tplID,
	})
	if out["ok"] != true {
		t.Fatalf("create strategy: %v", out)
	}
	strategyID := int64(out["data"].(map[string]any)["id"].(float64))

	// Edit the template after the strategy was saved.
	status, out := do(t, server, cookie, csrf, http.MethodPut, "/api/push-templates/"+itoa(tplID), map[string]any{
		"name": "测试模板", "kind": "milestone", "format": "html",
		"title_template": "标题", "body_template": "新模板内容",
	})
	if status != 200 {
		t.Fatalf("edit template: %d %v", status, out)
	}

	// No custom content in the body: the server falls back to the strategy
	// template, which must be the edited one.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/strategies/"+itoa(strategyID)+"/test", map[string]any{
		"title": "测试标题",
	})
	if status != 200 {
		t.Fatalf("test push: %d %v", status, out)
	}
	body, _ := captured.get()
	if body["content"] != "新模板内容" {
		t.Errorf("content = %v, want the edited template words", body["content"])
	}
	if body["template"] != "html" {
		t.Errorf("template = %v, want the edited template format html", body["template"])
	}
}
