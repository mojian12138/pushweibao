package httpapi

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"maintenance-reminder/internal/cron"
	"maintenance-reminder/internal/template"
)

// The message templates. A template holds the words of a reminder: the
// title, the body and the line of a summary. The strategies point at the
// template they send, so the words and the triggers can be managed apart.
//
// The built-in templates carry the detailed window layout the program
// starts with; they can be viewed, edited, copied and reset, but not
// deleted, so that the strategies of a fresh install always have a template
// to point at.

// TemplateReference is one strategy that points at a template, so the page
// can show where a template is used and what blocks a deletion.
type TemplateReference struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// PushTemplate is one message template.
type PushTemplate struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Format        string `json:"format"`
	TitleTemplate string `json:"title_template"`
	BodyTemplate  string `json:"body_template"`
	ItemTemplate  string `json:"item_template"`
	Builtin       bool   `json:"builtin"`
	// References counts the strategies that send this template.
	References int `json:"references"`
	// ReferenceStrategies names those strategies, so a delete prompt can
	// list them instead of only saying the template is in use.
	ReferenceStrategies []TemplateReference `json:"reference_strategies"`
	// Default* is what a reset restores, so the editor can show a diff
	// before anything is overwritten.
	DefaultTitleTemplate string `json:"default_title_template"`
	DefaultBodyTemplate  string `json:"default_body_template"`
	DefaultItemTemplate  string `json:"default_item_template"`
}

// validTemplateKind reports whether the kind of a template is one the
// program renders.
func validTemplateKind(kind string) bool {
	return kind == template.KindMilestone || kind == template.KindMonthly || kind == template.KindCycle
}

// defaultTemplateContent returns the words a template of the kind and
// format is reset to. The seeded built-in templates are markdown, and their
// titles are the ones migration 005 shipped, so resetting an unchanged
// built-in template restores exactly its original words.
func defaultTemplateContent(format, kind string) (title, body, item string) {
	format = template.NormalizeFormat(format)
	if format == template.FormatMarkdown {
		switch kind {
		case template.KindMilestone:
			title = "【维保提醒】剩余 {{days}} 天 · 共 {{count}} 台"
		case template.KindMonthly:
			title = "【月度维保汇总】{{month}}"
		case template.KindCycle:
			title = "【维保提醒】剩余 {{days}} 天"
		}
	}
	if title == "" {
		title = template.DefaultTitleFor(format, kind)
	}
	body = template.DefaultBodyFor(format, kind)
	if kind == template.KindMonthly {
		item = template.DefaultItemFor(format)
	}
	return title, body, item
}

// fillTemplateDefaults adds the reset target and the references to a
// template view.
func (t *PushTemplate) fillTemplateDefaults() {
	format := template.NormalizeFormat(t.Format)
	t.Format = format
	t.DefaultTitleTemplate, t.DefaultBodyTemplate, t.DefaultItemTemplate = defaultTemplateContent(format, t.Kind)
	if t.ReferenceStrategies == nil {
		t.ReferenceStrategies = []TemplateReference{}
	}
	t.References = len(t.ReferenceStrategies)
}

// reflectTemplateReferences reads the strategies that point at a template
// and fills the counts. It returns the references keyed by template id, so
// the list can fill every template with one query.
func (s *Server) templateReferences() (map[int64][]TemplateReference, error) {
	out := map[int64][]TemplateReference{}
	rows, err := s.db.Query(`SELECT COALESCE(template_id,0),id,name,enabled FROM strategies WHERE COALESCE(template_id,0)>0 ORDER BY sort_order,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var templateID int64
		var ref TemplateReference
		var enabled int
		if err := rows.Scan(&templateID, &ref.ID, &ref.Name, &enabled); err != nil {
			return nil, err
		}
		ref.Enabled = enabled == 1
		out[templateID] = append(out[templateID], ref)
	}
	return out, rows.Err()
}

// cronDescribe names a cron expression in plain words and lists the next
// three fires in the configured timezone, so that the editor can show what
// a schedule means before it is saved.
func (s *Server) cronDescribe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Expr string `json:"expr"`
	}
	if decode(r, &req) != nil {
		fail(w, 400, "BAD_REQUEST", "请求格式错误")
		return
	}
	expr := strings.TrimSpace(req.Expr)
	sched, err := cron.Parse(expr)
	if err != nil {
		fail(w, 400, "VALIDATION", err.Error())
		return
	}
	loc := mustLocation(s.timezone())
	now := time.Now().In(loc)
	nextFires := []string{}
	next := ""
	cursor := now
	for i := 0; i < 3; i++ {
		fire := sched.Next(cursor)
		if fire.IsZero() {
			break
		}
		formatted := fire.In(loc).Format("2006-01-02 15:04")
		if i == 0 {
			next = formatted
		}
		nextFires = append(nextFires, formatted)
		cursor = fire
	}
	ok(w, map[string]any{
		"describe":        cron.Describe(expr),
		"next":            next,
		"next_fires":      nextFires,
		"timezone":        s.timezone(),
		"timezone_offset": now.Format("-07:00"),
	})
}

// createTemplate writes a new template.
func (s *Server) createTemplate(w http.ResponseWriter, r *http.Request) {
	s.saveTemplate(w, r, 0, true)
}

// updateTemplate writes a template back.
func (s *Server) updateTemplate(w http.ResponseWriter, r *http.Request) {
	s.saveTemplate(w, r, templateID(r), false)
}

// deleteTemplateHandler removes a template the user wrote.
func (s *Server) deleteTemplateHandler(w http.ResponseWriter, r *http.Request) {
	s.deleteTemplate(w, r, templateID(r))
}

// resetTemplateHandler puts a built-in template back to its shipped words.
func (s *Server) resetTemplateHandler(w http.ResponseWriter, r *http.Request) {
	s.resetTemplate(w, r, templateID(r))
}

// copyTemplateHandler duplicates a template as a user template, so a
// built-in layout can be adjusted without losing the original.
func (s *Server) copyTemplateHandler(w http.ResponseWriter, r *http.Request) {
	id := templateID(r)
	orig, err := s.templateByID(id)
	if err != nil {
		fail(w, 404, "NOT_FOUND", "模板不存在")
		return
	}
	// The unique index is the final judge of a free name: two copies made at
	// the same moment can pick the same candidate, so retry with the next
	// free one instead of failing the second request.
	var name string
	var res sql.Result
	for attempt := 0; attempt < 20; attempt++ {
		name, err = s.uniqueTemplateName(orig.Name + " 副本")
		if err != nil {
			errorResponse(w, err)
			return
		}
		res, err = s.db.Exec(`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES(?,?,?,?,?,?,0)`,
			name, orig.Kind, orig.Format, orig.TitleTemplate, orig.BodyTemplate, orig.ItemTemplate)
		if err == nil {
			break
		}
		if !isUniqueTemplateNameError(err) {
			errorResponse(w, err)
			return
		}
	}
	if err != nil {
		errorResponse(w, err)
		return
	}
	newID, _ := res.LastInsertId()
	created, err := s.templateByID(newID)
	if err != nil {
		errorResponse(w, err)
		return
	}
	created.fillTemplateDefaults()
	s.auditMutation(r, "strategy", "template_copied", "template", newID, fmt.Sprintf("来源模板=%d 新模板=%s", orig.ID, name))
	ok(w, created)
}

// resetPreviewHandler returns the current and default words of a built-in
// template, so the interface can show a diff before resetting it.
func (s *Server) resetPreviewHandler(w http.ResponseWriter, r *http.Request) {
	t, err := s.templateByID(templateID(r))
	if err != nil {
		fail(w, 404, "NOT_FOUND", "模板不存在")
		return
	}
	if !t.Builtin {
		fail(w, 400, "VALIDATION", "只有内置模板可以重置，自定义模板请直接编辑")
		return
	}
	t.fillTemplateDefaults()
	defTitle, defBody, defItem := t.DefaultTitleTemplate, t.DefaultBodyTemplate, t.DefaultItemTemplate
	ok(w, map[string]any{
		"id":     t.ID,
		"name":   t.Name,
		"kind":   t.Kind,
		"format": t.Format,
		"current": map[string]string{
			"title_template": t.TitleTemplate,
			"body_template":  t.BodyTemplate,
			"item_template":  t.ItemTemplate,
		},
		"default": map[string]string{
			"title_template": defTitle,
			"body_template":  defBody,
			"item_template":  defItem,
		},
		"references": t.ReferenceStrategies,
	})
}

// templateByID reads one template and its references.
func (s *Server) templateByID(id int64) (PushTemplate, error) {
	var t PushTemplate
	var builtin int
	err := s.db.QueryRow(`SELECT id,name,kind,format,title_template,body_template,item_template,builtin FROM push_templates WHERE id=?`, id).
		Scan(&t.ID, &t.Name, &t.Kind, &t.Format, &t.TitleTemplate, &t.BodyTemplate, &t.ItemTemplate, &builtin)
	if err != nil {
		return t, err
	}
	t.Builtin = builtin == 1
	refRows, err := s.db.Query(`SELECT id,name,enabled FROM strategies WHERE template_id=? ORDER BY sort_order,id`, id)
	if err != nil {
		return t, err
	}
	t.ReferenceStrategies = []TemplateReference{}
	for refRows.Next() {
		var ref TemplateReference
		var enabled int
		if err := refRows.Scan(&ref.ID, &ref.Name, &enabled); err != nil {
			refRows.Close()
			return t, err
		}
		ref.Enabled = enabled == 1
		t.ReferenceStrategies = append(t.ReferenceStrategies, ref)
	}
	if err := refRows.Err(); err != nil {
		refRows.Close()
		return t, err
	}
	refRows.Close()
	t.fillTemplateDefaults()
	return t, nil
}

// uniqueTemplateName appends a number until a template name is free.
func (s *Server) uniqueTemplateName(base string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "未命名模板"
	}
	candidate := base
	for i := 2; i < 1000; i++ {
		var used int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM push_templates WHERE name=? COLLATE NOCASE`, candidate).Scan(&used); err != nil {
			return "", err
		}
		if used == 0 {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s %d", base, i)
	}
	return base + " " + strconv.FormatInt(time.Now().UnixNano(), 36), nil
}

// listTemplates hands the templates to the interface, the built-in ones
// first, then the ones the user wrote. Each one carries its references and
// the default words a reset restores.
func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request) {
	rows, e := s.db.Query(`SELECT id,name,kind,format,title_template,body_template,item_template,builtin FROM push_templates ORDER BY builtin DESC, name, id`)
	if e != nil {
		errorResponse(w, e)
		return
	}
	out := []PushTemplate{}
	for rows.Next() {
		var x PushTemplate
		var builtin int
		if e = rows.Scan(&x.ID, &x.Name, &x.Kind, &x.Format, &x.TitleTemplate, &x.BodyTemplate, &x.ItemTemplate, &builtin); e != nil {
			rows.Close()
			errorResponse(w, e)
			return
		}
		x.Builtin = builtin == 1
		x.Format = template.NormalizeFormat(x.Format)
		x.ReferenceStrategies = []TemplateReference{}
		out = append(out, x)
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		errorResponse(w, e)
		return
	}
	rows.Close()
	refs, err := s.templateReferences()
	if err != nil {
		errorResponse(w, err)
		return
	}
	for i := range out {
		if list, ok := refs[out[i].ID]; ok {
			out[i].ReferenceStrategies = list
		}
		out[i].fillTemplateDefaults()
	}
	ok(w, out)
}

// saveTemplate writes a template back. A built-in template can be edited,
// so that its layout can be adjusted without copying it first; deleting
// one is refused, because fresh installs point at it.
func (s *Server) saveTemplate(w http.ResponseWriter, r *http.Request, id int64, create bool) {
	var x PushTemplate
	if decode(r, &x) != nil || strings.TrimSpace(x.Name) == "" {
		fail(w, 400, "VALIDATION", "模板名称必填")
		return
	}
	x.Name = strings.TrimSpace(x.Name)
	if len([]rune(x.Name)) > 100 {
		fail(w, 400, "VALIDATION", "模板名称不能超过 100 个字符")
		return
	}
	if !validTemplateKind(x.Kind) {
		fail(w, 400, "VALIDATION", "模板类型无效")
		return
	}
	// A duplicate name makes the strategy picker ambiguous, so it is
	// refused with a message the editor can show next to the field.
	var duplicate int
	if create {
		if e := s.db.QueryRow(`SELECT COUNT(*) FROM push_templates WHERE name=? COLLATE NOCASE`, x.Name).Scan(&duplicate); e != nil {
			errorResponse(w, e)
			return
		}
	} else {
		if e := s.db.QueryRow(`SELECT COUNT(*) FROM push_templates WHERE name=? COLLATE NOCASE AND id<>?`, x.Name, id).Scan(&duplicate); e != nil {
			errorResponse(w, e)
			return
		}
	}
	if duplicate > 0 {
		fail(w, 400, "VALIDATION", "模板名称已存在，请换一个名称")
		return
	}
	// The body of a template has to be one the renderer knows, so markers
	// nothing can fill are rejected here instead of reaching a phone.
	if e := template.Validate(x.Kind, x.BodyTemplate, false); e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	if e := template.ValidateTitle(x.TitleTemplate); e != nil {
		fail(w, 400, "VALIDATION", e.Error())
		return
	}
	if x.ItemTemplate != "" {
		if e := template.ValidateItem(x.ItemTemplate); e != nil {
			fail(w, 400, "VALIDATION", e.Error())
			return
		}
	}
	if x.Format != "" && !template.ValidFormat(x.Format) {
		fail(w, 400, "VALIDATION", "消息格式无效，可选：html、txt、markdown")
		return
	}
	x.Format = template.NormalizeFormat(x.Format)
	if create {
		res, e := s.db.Exec(`INSERT INTO push_templates(name,kind,format,title_template,body_template,item_template,builtin) VALUES(?,?,?,?,?,?,0)`, x.Name, x.Kind, x.Format, x.TitleTemplate, x.BodyTemplate, x.ItemTemplate)
		if e != nil {
			if isUniqueTemplateNameError(e) {
				fail(w, 400, "VALIDATION", "模板名称已存在，请换一个名称")
				return
			}
			errorResponse(w, e)
			return
		}
		x.ID, _ = res.LastInsertId()
		s.auditMutation(r, "strategy", "template_created", "template", x.ID, "模板="+x.Name+" 类型="+x.Kind+" 格式="+x.Format)
	} else {
		var builtin int
		if e := s.db.QueryRow(`SELECT builtin FROM push_templates WHERE id=?`, id).Scan(&builtin); e != nil {
			fail(w, 404, "NOT_FOUND", "模板不存在")
			return
		}
		res, e := s.db.Exec(`UPDATE push_templates SET name=?,kind=?,format=?,title_template=?,body_template=?,item_template=? WHERE id=?`, x.Name, x.Kind, x.Format, x.TitleTemplate, x.BodyTemplate, x.ItemTemplate, id)
		if e != nil {
			if isUniqueTemplateNameError(e) {
				fail(w, 400, "VALIDATION", "模板名称已存在，请换一个名称")
				return
			}
			errorResponse(w, e)
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			fail(w, 404, "NOT_FOUND", "模板不存在")
			return
		}
		x.ID = id
		x.Builtin = builtin == 1
		s.auditMutation(r, "strategy", "template_updated", "template", id, "模板="+x.Name+" 类型="+x.Kind+" 格式="+x.Format)
	}
	created, err := s.templateByID(x.ID)
	if err != nil {
		errorResponse(w, err)
		return
	}
	created.fillTemplateDefaults()
	ok(w, created)
}

// deleteTemplate removes a template the user wrote. A built-in template is
// kept, and a template a strategy points at is refused, because deleting
// it would leave the strategy without words to send.
func (s *Server) deleteTemplate(w http.ResponseWriter, r *http.Request, id int64) {
	var builtin int
	var name string
	if e := s.db.QueryRow(`SELECT builtin,name FROM push_templates WHERE id=?`, id).Scan(&builtin, &name); e != nil {
		fail(w, 404, "NOT_FOUND", "模板不存在")
		return
	}
	if builtin == 1 {
		fail(w, 400, "VALIDATION", "内置模板不能删除，可以编辑或复制一份")
		return
	}
	names := []string{}
	rows, e := s.db.Query(`SELECT name FROM strategies WHERE template_id=? ORDER BY sort_order,id`, id)
	if e != nil {
		errorResponse(w, e)
		return
	}
	for rows.Next() {
		var n string
		if e = rows.Scan(&n); e != nil {
			rows.Close()
			errorResponse(w, e)
			return
		}
		names = append(names, n)
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		errorResponse(w, e)
		return
	}
	rows.Close()
	if len(names) > 0 {
		fail(w, 400, "VALIDATION", "有策略正在使用该模板："+strings.Join(names, "、")+"。请先在策略中更换模板再删除")
		return
	}
	if _, e := s.db.Exec(`DELETE FROM push_templates WHERE id=?`, id); e != nil {
		errorResponse(w, e)
		return
	}
	s.auditMutation(r, "strategy", "template_deleted", "template", id, "模板="+name)
	ok(w, map[string]any{"deleted": true})
}

// templateIDOf reads the id of a path value, so the router can hand the
// handler a number.
func templateID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

// resetTemplate puts a built-in template back to the words the program
// shipped with, so that an edit gone wrong can be undone without a
// reinstall. Only built-in templates can be reset; a user template is
// edited directly.
func (s *Server) resetTemplate(w http.ResponseWriter, r *http.Request, id int64) {
	var name, kind, format string
	var builtin int
	e := s.db.QueryRow(`SELECT name,kind,format,builtin FROM push_templates WHERE id=?`, id).Scan(&name, &kind, &format, &builtin)
	if e != nil {
		fail(w, 404, "NOT_FOUND", "模板不存在")
		return
	}
	if builtin != 1 {
		fail(w, 400, "VALIDATION", "只有内置模板可以重置，自定义模板请直接编辑")
		return
	}
	title, body, item := defaultTemplateContent(format, kind)
	if _, e = s.db.Exec(`UPDATE push_templates SET title_template=?,body_template=?,item_template=? WHERE id=?`, title, body, item, id); e != nil {
		errorResponse(w, e)
		return
	}
	s.auditMutation(r, "strategy", "template_reset", "template", id, "模板="+name)
	ok(w, map[string]any{
		"reset":          true,
		"title_template": title,
		"body_template":  body,
		"item_template":  item,
	})
}

// defaultItemForKind returns the item line a kind carries, empty for the
// kinds that do not lay a summary out.
func defaultItemForKind(format, kind string) string {
	if kind == template.KindMonthly {
		return template.DefaultItemFor(format)
	}
	return ""
}

// isUniqueTemplateNameError reports whether the unique index on template
// names rejected a write, so the handler can turn it into the same message
// as the pre-check.
func isUniqueTemplateNameError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") && strings.Contains(msg, "push_templates.name")
}
