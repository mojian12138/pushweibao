package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fetchStaticAsset reads one embedded static file from a test server.
func fetchStaticAsset(t *testing.T, server *httptest.Server, name string) string {
	t.Helper()
	res, err := http.Get(server.URL + "/static/" + name)
	if err != nil {
		t.Fatalf("fetch %s: %v", name, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s status %d", name, res.StatusCode)
	}
	return string(body)
}

// pageJS is every page script after the split of app.js into one file per
// concern. Checks that protect the UI read the aggregate so a marker cannot
// disappear just because it moved to another file.
func pageJS(t *testing.T, server *httptest.Server) string {
	t.Helper()
	var b strings.Builder
	for _, name := range []string{"core.js", "app.js", "dashboard.js", "devices.js", "settings.js"} {
		b.WriteString(fetchStaticAsset(t, server, name))
		b.WriteString("\n")
	}
	return b.String()
}

// TestStaticAssetsServeTheCurrentBuild guards against shipping a binary whose
// embedded UI is out of sync with the Go code around it.
func TestStaticAssetsServeTheCurrentBuild(t *testing.T) {
	server, _ := newTestServer(t)

	res, err := http.Get(server.URL + "/static/app.js")
	if err != nil {
		t.Fatalf("fetch app.js: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("app.js status %d", res.StatusCode)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("expected the embedded assets to be revalidated, got Cache-Control %q", cc)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	_ = body
	js := pageJS(t, server)

	// Every one of these belongs to the push token work; if the UI is stale the
	// page silently falls back to the old single-token form.
	for _, marker := range []string{"'/push-tokens'", "tokenModal", "push_token_id", "token_masked", "令牌管理", "dataPanel", "wireDataPanel", "/backup/info", "psRes.data", "device-options", "toggleAllProjects", "project_mode", "project_info", "toggle-project-info", "projectEditFields", "partner_company", "customer_phone", "toggleExistingProjectInfo", "toggleNewProjectInfo", "existingProjectInfoWrap", "newProjectInfoFields", "展开项目信息", "隐藏项目信息", "d.project_info&&d.project_info.owner", "x.data.warnings"} {
		if !strings.Contains(js, marker) {
			t.Errorf("the embedded page scripts are missing %q", marker)
		}
	}
	// The device form no longer repeats owner/contract_no: the project
	// section is the single editor for both.
	for _, forbidden := range []string{`name="owner"`, `name="contract_no"`, `owner:f.get('owner')`, `contract_no:f.get('contract_no')`} {
		if strings.Contains(js, forbidden) {
			t.Errorf("the embedded page scripts still have duplicate device field %q", forbidden)
		}
	}
	// The new owner-facing pieces: attention list, status lights, follow-up,
	// monthly renewal export/print, page pagination/sorting and backup guards.
	for _, marker := range []string{
		"优先处理清单", "复制催办话术", "记录跟进", "openFollowupModal", "导出 Excel", "打印本月清单",
		"data-filter", "chart-conclusion", "statusLightsPanel", "fix-btn", "goPage",
		"nextPage", "prevPage", "pageSize", "sortOptions", "followupBadge", "askRestorePhrase", "renewal_followups",
	} {
		all := js + fetchStaticAsset(t, server, "data.js")
		if !strings.Contains(all, marker) {
			t.Errorf("the embedded new UI is missing %q", marker)
		}
	}
}

// TestEditorAssetsAreServed checks that the editor pieces the pages need are
// actually in the binary, and that the page loads them. A missing script
// leaves the editor half working, which is hard to spot by hand.
func TestEditorAssetsAreServed(t *testing.T) {
	server, _ := newTestServer(t)

	for _, name := range []string{"core.js", "editor.js", "strategy-editor.js", "device-test.js", "token-test.js", "logs.js", "data.js", "dashboard.js", "devices.js", "settings.js"} {
		res, err := http.Get(server.URL + "/static/" + name)
		if err != nil {
			t.Fatalf("fetch %s: %v", name, err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Errorf("%s status %d", name, res.StatusCode)
			continue
		}
		if len(body) == 0 {
			t.Errorf("%s is empty", name)
		}
	}

	// The page has to load every one of them, in an order that lets each one
	// use the helpers of the ones before it.
	res, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("fetch index: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	html := string(body)
	for _, name := range []string{"core.js", "editor.js", "strategy-editor.js", "device-test.js", "token-test.js", "logs.js", "data.js", "dashboard.js", "devices.js", "settings.js", "app.js"} {
		if !strings.Contains(html, "/static/"+name) {
			t.Errorf("index.html does not load %s", name)
		}
	}
	// The log page is called by name, so the file has to be loaded.
	if !strings.Contains(html, "logs.js") {
		t.Error("index.html does not load logs.js")
	}
}

// TestEditorOffersTheBuiltinMarkers checks that the marker buttons of the
// template and strategy editors include the markers the built-in templates
// actually use, so they can be inserted without typing them by hand.
func TestEditorOffersTheBuiltinMarkers(t *testing.T) {
	server, _ := newTestServer(t)
	res, err := http.Get(server.URL + "/static/editor.js")
	if err != nil {
		t.Fatalf("fetch editor.js: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	js := string(body)
	for _, marker := range []string{"milestone_items", "upcoming_section", "expired_section", "device"} {
		if !strings.Contains(js, "key:'"+marker+"'") {
			t.Errorf("editor.js does not offer the marker %q", marker)
		}
	}
}

// TestDownloadReadsTheResponseBody guards the download helper. It used to go
// through api(), which turns a json answer into an object, so saving the
// backup file failed with "Failed to execute 'createObjectURL' on 'URL'".
// A download has to take the bytes.
func TestDownloadReadsTheResponseBody(t *testing.T) {
	server, _ := newTestServer(t)
	js := fetchStaticAsset(t, server, "core.js")
	start := strings.Index(js, "async function download(")
	if start < 0 {
		t.Fatal("core.js has no download helper")
	}
	end := strings.Index(js[start:], "\n}")
	if end < 0 {
		t.Fatal("the download helper has no end")
	}
	helper := js[start : start+end]
	if !strings.Contains(helper, "res.blob()") {
		t.Error("download() does not read the response as a blob")
	}
	if strings.Contains(helper, "await api(") {
		t.Error("download() goes through api(), which parses a json answer instead of saving it")
	}
	if !strings.Contains(helper, "Content-Disposition") {
		t.Error("download() ignores the file name the server sends")
	}
}

// TestScheduleControlsReadTheirValues guards the fixes that stopped a saved
// trigger from falling back to 00:00: plain hour/minute selects instead of a
// native time input, picked() replacing every option, and uiToCron reading a
// control's .value rather than the element itself.
func TestScheduleControlsReadTheirValues(t *testing.T) {
	server, _ := newTestServer(t)
	res, err := http.Get(server.URL + "/static/notifications.js")
	if err != nil {
		t.Fatalf("fetch notifications.js: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read notifications.js: %v", err)
	}
	js := string(body)
	for _, marker := range []string{
		`name="daily_hour"`, `name="daily_min"`,
		`name="weekly_hour"`, `name="weekly_min"`,
		`name="monthly_hour"`, `name="monthly_min"`,
		`value="(\d+)"`, `/g`,
		`'value' in field`, `function formValue`,
	} {
		if !strings.Contains(js, marker) {
			t.Errorf("notifications.js is missing %q", marker)
		}
	}
	if strings.Contains(js, `type="time"`) {
		t.Error("notifications.js went back to a native time input")
	}
}

// TestStrategyEditorIsUnifiedAndShowsTheSchedule guards the strategy dialog:
// the default, new and edited strategies share one form with the same
// schedule choices and content picker, and the dialog shows the plain
// schedule together with its next fire time. The silent window mode that
// fired the default milestone at midnight must not come back.
func TestStrategyEditorIsUnifiedAndShowsTheSchedule(t *testing.T) {
	server, _ := newTestServer(t)
	res, err := http.Get(server.URL + "/static/notifications.js")
	if err != nil {
		t.Fatalf("fetch notifications.js: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read notifications.js: %v", err)
	}
	js := string(body)
	for _, marker := range []string{
		`'每月定时推送'`, `'每周定时推送'`, `'每天定时推送'`,
		`'自定义计划（Cron 表达式）'`, `'周期循环提醒'`,
		`name="template_id"`, `name="trigger_mode"`,
		`name="monthly_day2"`, `name="monthly_hour"`, `name="monthly_min"`,
		`推送时间：${r.data.describe}，下次 ${r.data.next}`,
		`function initialTriggerMode`, `return'monthly'`,
	} {
		if !strings.Contains(js, marker) {
			t.Errorf("notifications.js is missing %q", marker)
		}
	}
	for _, forbidden := range []string{`['window'`, `tf-window`, `x.type==='milestone'?'window'`} {
		if strings.Contains(js, forbidden) {
			t.Errorf("notifications.js still has the time-less window mode %q", forbidden)
		}
	}
	// The mode list is identical for every strategy: no mode is spliced in
	// only for one type.
	if strings.Contains(js, `...(type==='milestone'`) || strings.Contains(js, `...(type==='cycle'`) {
		t.Error("notifications.js still varies the trigger modes by strategy type")
	}
}

// TestBackupAnswersWithADownloadName checks the header the page reads, so the
// saved file keeps its date instead of a path fragment.
func TestBackupAnswersWithADownloadName(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, _ := login(t, server, "admin", "SuperSecret12345")
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/backup", nil)
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	disposition := res.Header.Get("Content-Disposition")
	if !strings.Contains(disposition, "filename*=UTF-8''") {
		t.Errorf("the backup sends no escaped file name: %q", disposition)
	}
	if !strings.Contains(disposition, "维保备份") && !strings.Contains(disposition, "%E7%BB%B4%E4%BF%9D%E5%A4%87%E4%BB%BD") {
		t.Errorf("the backup file name is not the one the page shows: %q", disposition)
	}
}

// TestNotificationUXAssets guards the interface of the notification page:
// two tabs, strategy cards with switches and previews, the four-section
// editor, template references/diff/copy, and the global toast/confirm and
// dialog accessibility pieces. The repository has no JavaScript runtime in
// CI, so these markers keep the embedded UI from silently drifting back to
// the old blocking dialogs or single-column page.
func TestNotificationUXAssets(t *testing.T) {
	server, _ := newTestServer(t)
	fetch := func(name string) string {
		t.Helper()
		res, err := http.Get(server.URL + "/static/" + name)
		if err != nil {
			t.Fatalf("fetch %s: %v", name, err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if res.StatusCode != 200 {
			t.Fatalf("%s status %d", name, res.StatusCode)
		}
		return string(body)
	}
	js := fetch("notifications.js")
	for _, marker := range []string{
		`class="tabs" role="tablist"`, `role="tab"`, `tab-count`, `aria-selected`,
		`duplicateMinuteGroups`, `注意重复推送`, `查看推送记录`, `strategyRecordsModal`,
		`resetStrategyModal`, `恢复默认设置`, `class="switch-inline"`, `role="switch"`,
		`strategy-preview-details`, `data-tab="strategies"`, `data-tab="templates"`,
		`editor-steps`, `sec-basic`, `sec-schedule`, `sec-content`, `sec-advanced`,
		`modal-sticky`, `monthlyDayHint`, `1–28`, `validateCronNow`, `cron-example`,
		`nextFires`, `templateChangeNotice`, `editSelectedTemplate`,
		`reference_strategies`, `templateResetModal`, `diffLines`, `diff-del`, `diff-add`,
		`showTemplateTools=ts.length>=5`, `templateKindFilter`, `templateSourceFilter`,
		`t-copy`, `模板名称已存在`, `attachPreviewExpand`, `preview-clamp`,
		`toast(`, `confirmDialog(`, `window_count`, `recipients_text`, `receiver`,
		`aria-live`, `aria-invalid`,
	} {
		if !strings.Contains(js, marker) {
			t.Errorf("notifications.js is missing %q", marker)
		}
	}
	app := pageJS(t, server)
	for _, marker := range []string{
		`function toast`, `function confirmDialog`, `role="alertdialog"`, `aria-modal`,
		`_onClose`, `focusableIn`, `e.key==='Escape'`, `登录已失效`,
		`const tokens=tk.data||[]`, `tokens.find(x=>x.id==b.dataset.id)`,
		`function tokenTable`, `令牌管理`, `新增令牌`,
	} {
		if !strings.Contains(app, marker) {
			t.Errorf("page scripts are missing %q", marker)
		}
	}
	// Push configuration lives on the tokens themselves; the old global
	// "推送默认设置" form must not come back into the settings page.
	for _, forbidden := range []string{`推送默认设置`, `id="settingsForm"`, `name="push.channel"`, `name="timezone"`} {
		if strings.Contains(app, forbidden) {
			t.Errorf("page scripts still carry the removed global push settings form %q", forbidden)
		}
	}
	editor := fetch("editor.js")
	if !strings.Contains(editor, `root._kind`) {
		t.Error("editor.js does not read the kind of the dialog from root._kind")
	}
	strategyEditor := fetch("strategy-editor.js")
	for _, marker := range []string{`strategyDirectTest`, `auto_render`, `实际接收`, `recipients_text`, `window_count`, `recorded`} {
		if !strings.Contains(strategyEditor, marker) {
			t.Errorf("strategy-editor.js is missing %q", marker)
		}
	}
	css := fetch("app.css")
	for _, marker := range []string{
		`.tabs`, `.tab-count`, `.toast-root`, `.switch-inline`, `.modal-sticky`,
		`.editor-steps`, `.preview-clamp`, `.diff-del`, `.diff-add`, `.test-result`,
		`.field-error`, `:focus-visible`, `@media(max-width:700px)`, `.state-box`,
		`.notice-warn`, `:root`, `--color-primary`, `.attention-card`, `.lights-grid`,
		`@media print`, `#printArea`,
	} {
		if !strings.Contains(css, marker) {
			t.Errorf("app.css is missing %q", marker)
		}
	}
	html := fetch("index.html")
	if !strings.Contains(html, "toastRoot") {
		t.Error("index.html does not carry the toast container")
	}
	// Native blocking dialogs are replaced by the toast and confirm helpers.
	for _, name := range []string{"core.js", "app.js", "dashboard.js", "devices.js", "settings.js", "notifications.js", "editor.js", "data.js", "strategy-editor.js", "device-test.js", "token-test.js", "logs.js"} {
		body := fetch(name)
		for _, forbidden := range []string{"alert(", "confirm(", "prompt("} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s still calls native %s", name, forbidden)
			}
		}
	}
}
