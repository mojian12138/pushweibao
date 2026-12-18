package httpapi

import "strings"

// maskContact hides most of a phone number or e-mail address so a read-only
// account can still see that there is a way to reach the customer without
// reading the whole contact detail.
func maskContact(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if at := strings.Index(v, "@"); at > 0 {
		local, domain := []rune(v[:at]), v[at+1:]
		if len(local) <= 1 {
			return "*@" + domain
		}
		return string(local[:1]) + "***@" + domain
	}
	runes := []rune(v)
	if len(runes) <= 3 {
		return "***"
	}
	if len(runes) <= 6 {
		return string(runes[:1]) + "***"
	}
	return string(runes[:3]) + "****" + string(runes[len(runes)-2:])
}

func redactText(v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	return "（只读账号不显示）"
}

// redactProjectForViewer masks the contact details and free-text notes on a
// project list row for a read-only account.
func redactProjectForViewer(p *Project) {
	if p == nil {
		return
	}
	p.CustomerPhone = maskContact(p.CustomerPhone)
	p.PartnerPhone = maskContact(p.PartnerPhone)
	p.Notes = redactText(p.Notes)
}

// redactProjectInfoForViewer masks the same fields on the copy of a project
// that travels with a device.
func redactProjectInfoForViewer(p *ProjectInfo) {
	if p == nil {
		return
	}
	p.CustomerPhone = maskContact(p.CustomerPhone)
	p.PartnerPhone = maskContact(p.PartnerPhone)
	p.Notes = redactText(p.Notes)
}

// redactDeviceForViewer hides sensitive fields from a read-only account while
// leaving the business information (project, owner, dates, progress) visible.
func redactDeviceForViewer(d *Device) {
	if d == nil {
		return
	}
	d.Notes = redactText(d.Notes)
	redactProjectInfoForViewer(d.ProjectInfo)
	if d.Followup != nil {
		redactFollowupForViewer(d.Followup)
	}
}
