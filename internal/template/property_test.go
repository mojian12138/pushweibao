package template

import (
	"regexp"
	"strings"
	"testing"
)

func sampleDeviceForTest() Device {
	return Device{
		Project: "项目", Customer: "客户", Contact: "联系人", Vendor: "H3C",
		Model: "S5130", SN: "SN-001", Start: "2026-01-01", End: "2026-12-31",
		Notes: "备注", Owner: "张工",
	}
}

func sampleSummaryForTest() Summary {
	return Summary{
		Month: "2026-12", Count: 3, Items: "UPCOMING", Expired: "GONE", ExpiredCount: 1,
		UpcomingSection: "UP_SECTION", ExpiredSection: "EX_SECTION",
		Device: sampleDeviceForTest(), Days: 12,
	}
}

// TestEveryKnownMarkerValidatesAndRenders checks the core safety promise:
// once a marker is known anywhere it renders, and a validated template never
// leaves a marker behind when the renderer knows all fields.
func TestEveryKnownMarkerValidatesAndRenders(t *testing.T) {
	all := AllMarkers()
	keys := make([]string, 0, len(all))
	for _, p := range all {
		if !KnownAnywhere(p.Key) {
			t.Errorf("marker %q is listed but not known anywhere", p.Key)
		}
		keys = append(keys, "{{"+p.Key+"}}")
	}
	text := "start " + strings.Join(keys, " | ") + " end"
	for _, kind := range []string{KindMilestone, KindMonthly, KindCycle, "unknown-kind"} {
		if err := Validate(kind, text, false); err != nil {
			t.Errorf("Validate(%q, all markers) = %v", kind, err)
		}
		for _, key := range Unknown(kind, text, false) {
			if !KnownAnywhere(key) {
				t.Errorf("Unknown(%q) reported known marker %q", kind, key)
			}
		}
	}
	rendered := RenderAny(text, sampleDeviceForTest(), 30, "ITEMS", sampleSummaryForTest())
	if left := markerPattern.FindAllString(rendered, -1); len(left) > 0 {
		t.Fatalf("RenderAny left markers behind: %v in %q", left, rendered)
	}
	for _, want := range []string{"H3C S5130", "SN-001", "30", "2026-12", "UP_SECTION", "EX_SECTION", "ITEMS"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered output missing %q: %q", want, rendered)
		}
	}
	var deviceParts []string
	for _, p := range deviceMarkers {
		deviceParts = append(deviceParts, "{{"+p.Key+"}}")
	}
	deviceText := strings.Join(deviceParts, " ")
	if got := Render(deviceText, sampleDeviceForTest(), 9); markerPattern.MatchString(got) {
		t.Errorf("Render left a marker: %q", got)
	}
	if got := RenderSummary("{{month}} {{count}} {{upcoming_section}}", sampleSummaryForTest()); strings.Contains(got, "{{") {
		t.Errorf("RenderSummary left a marker: %q", got)
	}
}

// TestDefaultPresetsValidateAndRender checks that every shipped preset of
// every format and kind is valid and comes out completely filled.
func TestDefaultPresetsValidateAndRender(t *testing.T) {
	for _, format := range Formats {
		for _, kind := range []string{KindMilestone, KindMonthly, KindCycle} {
			body := DefaultBodyFor(format, kind)
			if err := Validate(kind, body, false); err != nil {
				t.Errorf("default body %s/%s invalid: %v", format, kind, err)
			}
			out := RenderAny(body, sampleDeviceForTest(), 30, "ITEMS", sampleSummaryForTest())
			if strings.Contains(out, "{{") {
				t.Errorf("default body %s/%s left a marker: %q", format, kind, out)
			}
			title := DefaultTitleFor(format, kind)
			if err := ValidateTitle(title); err != nil {
				t.Errorf("default title %s/%s invalid: %v", format, kind, err)
			}
			titleOut := RenderTitleSummary(title, sampleSummaryForTest())
			if strings.Contains(titleOut, "{{") {
				t.Errorf("default title %s/%s left a marker: %q", format, kind, titleOut)
			}
			item := DefaultItemFor(format)
			if err := ValidateItem(item); err != nil {
				t.Errorf("default item %s invalid: %v", format, err)
			}
			itemOut := RenderItem(item, sampleDeviceForTest(), 30)
			if strings.Contains(itemOut, "{{") {
				t.Errorf("default item %s left a marker: %q", format, itemOut)
			}
		}
	}
}

func TestTitleAndItemMarkersRenderCompletely(t *testing.T) {
	var titleParts []string
	for _, p := range titleMarkers {
		titleParts = append(titleParts, "{{"+p.Key+"}}")
	}
	titleText := strings.Join(titleParts, " ")
	if err := ValidateTitle(titleText); err != nil {
		t.Fatalf("ValidateTitle(all) = %v", err)
	}
	s := sampleSummaryForTest()
	if out := RenderTitleSummary(titleText, s); markerPattern.MatchString(out) {
		t.Errorf("RenderTitleSummary left a marker: %q", out)
	}
	if out := RenderTitle(titleText, sampleDeviceForTest(), 5); markerPattern.MatchString(out) {
		t.Errorf("RenderTitle left a marker: %q", out)
	}
	if out := SampleTitle(titleText); markerPattern.MatchString(out) {
		t.Errorf("SampleTitle left a marker: %q", out)
	}
	var itemParts []string
	for _, p := range itemMarkers {
		itemParts = append(itemParts, "{{"+p.Key+"}}")
	}
	itemText := strings.Join(itemParts, " ")
	if err := ValidateItem(itemText); err != nil {
		t.Fatalf("ValidateItem(all) = %v", err)
	}
	if out := RenderItem(itemText, sampleDeviceForTest(), 4); markerPattern.MatchString(out) {
		t.Errorf("RenderItem left a marker: %q", out)
	}
	if out := SampleItem(itemText); markerPattern.MatchString(out) {
		t.Errorf("SampleItem left a marker: %q", out)
	}
	if err := ValidateTitle("{{nope}}"); err == nil {
		t.Error("ValidateTitle accepted an unknown marker")
	}
	if err := ValidateItem("{{nope}}"); err == nil {
		t.Error("ValidateItem accepted an unknown marker")
	}
}

// TestValidateMatchesKnownAnywhere is the property the validation rule
// claims: a template is refused exactly when it carries a marker nothing can
// fill, regardless of the kind it was written for.
func TestValidateMatchesKnownAnywhere(t *testing.T) {
	keys := []string{"project", "days", "milestone_items", "upcoming_section", "count", "nope_x", "raw_unknown", "filePath"}
	for _, kind := range []string{KindMilestone, KindMonthly, KindCycle} {
		for _, forTitle := range []bool{false, true} {
			for _, a := range keys {
				for _, b := range keys {
					text := "{{" + a + "}} and {{ " + b + " }}"
					err := Validate(kind, text, forTitle)
					shouldFail := !KnownAnywhere(a) || !KnownAnywhere(b)
					if shouldFail && err == nil {
						t.Errorf("Validate(%q,%q,%v) accepted unknown markers", kind, text, forTitle)
					}
					if !shouldFail && err != nil {
						t.Errorf("Validate(%q,%q,%v) rejected known markers: %v", kind, text, forTitle, err)
					}
				}
			}
		}
	}
	// Unknown markers are left visible by the renderer so a validation
	// mistake stays visible in the preview.
	if got := RenderAny("{{unknown}}", sampleDeviceForTest(), 1, "", sampleSummaryForTest()); got != "{{unknown}}" {
		t.Errorf("unknown marker rendered as %q, want kept", got)
	}
	// Text without markers is returned unchanged.
	plain := "没有占位符的正文 100%"
	if got := RenderAny(plain, sampleDeviceForTest(), 1, "x", sampleSummaryForTest()); got != plain {
		t.Errorf("plain text changed: %q -> %q", plain, got)
	}
}

func TestAsksForSummaryAndListEncoding(t *testing.T) {
	cases := []struct {
		text     string
		wantSum  bool
		wantList bool
	}{
		{"项目 {{project}} 剩余 {{days}} 天", false, false},
		{"{{milestone_items}}", false, true},
		{"{{month}} {{count}}", true, true},
		{"{{upcoming_section}}", true, true},
		{"{{expired}}", true, true},
	}
	for _, tc := range cases {
		if got := AsksForSummary(tc.text); got != tc.wantSum {
			t.Errorf("AsksForSummary(%q) = %v, want %v", tc.text, got, tc.wantSum)
		}
		if got := AsksForList(tc.text); got != tc.wantList {
			t.Errorf("AsksForList(%q) = %v, want %v", tc.text, got, tc.wantList)
		}
	}
}

var dangerousOpeningTag = regexp.MustCompile(`(?i)<\s*/?\s*(script|style|iframe|object|embed|link|meta)\b[^>]*>`)

func TestStripDangerousTagsRegression(t *testing.T) {
	cases := map[string]string{
		`<div onclick="x">safeblock</div>`:  `<div onclick="x">safeblock</div>`,
		`<script>alert(1)</script>ok`:       `ok`,
		`<SCRIPT src=x>alert(1)</SCRIPT>ok`: `ok`,
		`<style>body{}</style>ok`:           `ok`,
		`<img src=x onerror=alert(1)>`:      `<img src=x onerror=alert(1)>`,
		`a<iframe src="x"></iframe>b`:       `ab`,
		`a<br>b`:                            `a<br>b`,
	}
	for input, want := range cases {
		if got := stripDangerousTags(input); got != want {
			t.Errorf("stripDangerousTags(%q) = %q, want %q", input, got, want)
		}
	}
}

func FuzzMarkdownSafety(f *testing.F) {
	for _, seed := range []string{
		"", "<script>alert(1)</script>", "**粗体** _斜体_ `code`",
		"| 项目 | SN |\n| :--- | :--- |\n| A | B |",
		"<iframe src=x></iframe><style>*{}</style>",
		"[x](javascript:alert(1)) [y](https://example.com)",
		"## 标题\n> 引用\n- 列表\n1. 有序",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		for _, out := range []string{
			RenderMarkdown(raw),
			RenderHTMLText(raw),
			RenderAsHTML(FormatMarkdown, raw),
			RenderAsHTML(FormatTxt, raw),
			RenderAsHTML(FormatHTML, raw),
		} {
			if m := dangerousOpeningTag.FindString(out); m != "" {
				t.Fatalf("dangerous tag %q survived from %q in %q", m, raw, out)
			}
		}
	})
}
