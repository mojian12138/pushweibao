package httpapi

import (
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestDeviceOptionsStartWithH3C(t *testing.T) {
	server, _ := newTestServer(t)
	cookie, _ := login(t, server, "admin", "SuperSecret12345")
	status, out := do(t, server, cookie, "", http.MethodGet, "/api/device-options", nil)
	if status != http.StatusOK {
		t.Fatalf("device-options status=%d out=%v", status, out)
	}
	vendors, ok := out["data"].(map[string]any)["vendors"].([]any)
	if !ok || len(vendors) < 2 {
		t.Fatalf("vendors = %v", out["data"])
	}
	if vendors[0] != "H3C" {
		t.Errorf("first vendor = %v, want H3C", vendors[0])
	}
	found := false
	for _, v := range vendors {
		if v == "华为" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("vendors missing 华为: %v", vendors)
	}
}

func TestProjectDetailsTravelWithDevicesAndCanBeEdited(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/projects", map[string]any{
		"name": "项目甲", "customer": "客户甲", "contact": "王主任", "customer_phone": "13800000001",
		"notes": "项目备注旧", "contract_no": "PHT-1", "owner": "李工",
		"partner_type": "集成商", "partner_company": "XX集成", "partner_contact": "赵经理", "partner_phone": "13900000001",
	})
	if status != http.StatusCreated {
		t.Fatalf("create project status=%d out=%v", status, out)
	}
	project := out["data"].(map[string]any)
	projectID := int64(project["id"].(float64))
	if project["customer_phone"] != "13800000001" || project["partner_company"] != "XX集成" || project["partner_contact"] != "赵经理" || project["partner_phone"] != "13900000001" {
		t.Fatalf("project response missing new details: %v", project)
	}

	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_id": projectID, "vendor": "H3C", "model": "S5130", "serial_number": "SN-PROJ-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2027-01-01",
	})
	if status != http.StatusCreated {
		t.Fatalf("create device with existing project status=%d out=%v", status, out)
	}
	device := out["data"].(map[string]any)
	deviceID := int64(device["id"].(float64))
	info, ok := device["project_info"].(map[string]any)
	if !ok {
		t.Fatalf("created device has no project_info: %v", device)
	}
	if info["customer"] != "客户甲" || info["contact"] != "王主任" || info["customer_phone"] != "13800000001" ||
		info["owner"] != "李工" || info["contract_no"] != "PHT-1" || info["partner_type"] != "集成商" ||
		info["partner_company"] != "XX集成" || info["partner_contact"] != "赵经理" || info["partner_phone"] != "13900000001" || info["notes"] != "项目备注旧" {
		t.Errorf("project_info on device = %v", info)
	}

	// The list endpoint carries the same project details, and the search
	// matches customer contact and partner fields.
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/devices?q="+url.QueryEscape("赵经理"), nil)
	if status != http.StatusOK {
		t.Fatalf("list devices by partner contact status=%d out=%v", status, out)
	}
	listed := out["data"].([]any)
	if len(listed) != 1 {
		t.Fatalf("search by partner contact matched %d devices, want 1", len(listed))
	}
	listedInfo, ok := listed[0].(map[string]any)["project_info"].(map[string]any)
	if !ok || listedInfo["partner_contact"] != "赵经理" {
		t.Errorf("listed device project_info = %v", listed[0])
	}
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/devices/"+strconv.FormatInt(deviceID, 10), nil)
	if status != http.StatusOK {
		t.Fatalf("get device status=%d out=%v", status, out)
	}
	gotInfo, ok := out["data"].(map[string]any)["project_info"].(map[string]any)
	if !ok || gotInfo["customer_phone"] != "13800000001" {
		t.Errorf("device detail project_info = %v", out["data"])
	}

	// Saving the device with project_info updates the referenced project.
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/devices/"+strconv.FormatInt(deviceID, 10), map[string]any{
		"project_id": projectID, "vendor": "H3C", "model": "S5130", "serial_number": "SN-PROJ-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2027-01-01", "status": "active",
		"project_info": map[string]any{
			"customer": "客户乙", "contact": "陈主任", "customer_phone": "13700000002",
			"notes": "项目备注新", "contract_no": "PHT-2", "owner": "周工",
			"partner_type": "代理", "partner_company": "YY科技", "partner_contact": "孙经理", "partner_phone": "13600000003",
		},
	})
	if status != http.StatusOK {
		t.Fatalf("update device project info status=%d out=%v", status, out)
	}
	updatedInfo := out["data"].(map[string]any)["project_info"].(map[string]any)
	if updatedInfo["customer"] != "客户乙" || updatedInfo["partner_company"] != "YY科技" || updatedInfo["notes"] != "项目备注新" {
		t.Errorf("updated project_info = %v", updatedInfo)
	}
	var customer, contact, customerPhone, owner, contractNo, partnerType, partnerCompany, partnerContact, partnerPhone, notes string
	if err := database.QueryRow(`SELECT customer,contact,customer_phone,owner,contract_no,partner_type,partner_company,partner_contact,partner_phone,notes FROM projects WHERE id=?`, projectID).
		Scan(&customer, &contact, &customerPhone, &owner, &contractNo, &partnerType, &partnerCompany, &partnerContact, &partnerPhone, &notes); err != nil {
		t.Fatal(err)
	}
	if customer != "客户乙" || contact != "陈主任" || customerPhone != "13700000002" || owner != "周工" ||
		contractNo != "PHT-2" || partnerType != "代理" || partnerCompany != "YY科技" || partnerContact != "孙经理" || partnerPhone != "13600000003" || notes != "项目备注新" {
		t.Errorf("stored project details = %q %q %q %q %q %q %q %q %q %q", customer, contact, customerPhone, owner, contractNo, partnerType, partnerCompany, partnerContact, partnerPhone, notes)
	}

	// A new project can be created together with a device.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_name": "项目乙", "vendor": "华为", "model": "S5720", "serial_number": "SN-PROJ-2",
		"maintenance_start": "2026-02-01", "maintenance_end": "2027-02-01",
		"project_info": map[string]any{
			"customer": "客户丙", "contact": "刘主任", "customer_phone": "13500000004",
			"owner": "吴工", "contract_no": "PHT-3", "partner_type": "厂商直签", "partner_company": "厂商直营",
			"partner_contact": "郑经理", "partner_phone": "13400000005", "notes": "新项目备注",
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("create device with new project info status=%d out=%v", status, out)
	}
	created := out["data"].(map[string]any)
	newProjectID := int64(created["project_id"].(float64))
	if newProjectID == 0 || created["project"] != "项目乙" {
		t.Errorf("new project was not created: %v", created)
	}
	if info := created["project_info"].(map[string]any); info["customer"] != "客户丙" || info["partner_phone"] != "13400000005" {
		t.Errorf("new project_info = %v", info)
	}

	// Project details without a project name are refused.
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_name": "", "vendor": "H3C", "model": "S5130", "serial_number": "SN-PROJ-3",
		"maintenance_start": "2026-03-01", "maintenance_end": "2027-03-01",
		"project_info": map[string]any{"customer": "没有项目的客户"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("device with project info but no project status=%d out=%v, want 400", status, out)
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM devices WHERE serial_number='SN-PROJ-3'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("rejected device was stored")
	}

	// Updating an existing project through the projects API also keeps the
	// new fields.
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/projects/"+strconv.FormatInt(newProjectID, 10), map[string]any{
		"name": "项目乙改名", "customer": "客户丁", "contact": "钱主任", "customer_phone": "13300000006",
		"owner": "冯工", "contract_no": "PHT-4", "partner_type": "集成商", "partner_company": "ZZ集成",
		"partner_contact": "褚经理", "partner_phone": "13200000007", "notes": "改后备注",
	})
	if status != http.StatusOK {
		t.Fatalf("update project status=%d out=%v", status, out)
	}
	updatedProject := out["data"].(map[string]any)
	if updatedProject["customer_phone"] != "13300000006" || updatedProject["partner_company"] != "ZZ集成" || updatedProject["partner_contact"] != "褚经理" {
		t.Errorf("project update response = %v", updatedProject)
	}

	// The project list search covers the new fields too.
	status, out = do(t, server, cookie, csrf, http.MethodGet, "/api/projects?q=ZZ%E9%9B%86%E6%88%90", nil)
	if status != http.StatusOK {
		t.Fatalf("list projects search status=%d out=%v", status, out)
	}
	projects := out["data"].([]any)
	if len(projects) != 1 || projects[0].(map[string]any)["name"] != "项目乙改名" {
		t.Errorf("project search result = %v", projects)
	}

	// Clearing project details is an explicit project_info object with
	// empty values, not an omitted field.
	var projectCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM projects WHERE name='项目甲'`).Scan(&projectCount); err != nil {
		t.Fatal(err)
	}
	if projectCount != 1 {
		t.Errorf("project count = %d", projectCount)
	}
	var nullProject sql.NullInt64
	if err := database.QueryRow(`SELECT project_id FROM devices WHERE serial_number='SN-PROJ-2'`).Scan(&nullProject); err != nil {
		t.Fatal(err)
	}
	if !nullProject.Valid || nullProject.Int64 != newProjectID {
		t.Errorf("new project device project_id = %v, want %d", nullProject, newProjectID)
	}
}

func TestProjectOwnerTakesPrecedenceOverLegacyDeviceOwner(t *testing.T) {
	server, _ := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")
	status, out := do(t, server, cookie, csrf, http.MethodPost, "/api/projects", map[string]any{
		"name": "负责人优先级项目", "owner": "项目负责人", "contract_no": "PHT-1",
	})
	if status != http.StatusCreated {
		t.Fatalf("create project status = %d: %v", status, out)
	}
	projectID := int64(out["data"].(map[string]any)["id"].(float64))
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/devices", map[string]any{
		"project_id": projectID, "vendor": "H3C", "model": "S5130", "serial_number": "SN-OWNER-1",
		"maintenance_start": "2026-01-01", "maintenance_end": "2026-12-31",
		"owner": "旧设备负责人", "contract_no": "旧设备合同",
	})
	if status != http.StatusCreated {
		t.Fatalf("create device status = %d: %v", status, out)
	}
	deviceID := int64(out["data"].(map[string]any)["id"].(float64))
	status, out = do(t, server, cookie, csrf, http.MethodPost, "/api/preview/device/"+strconv.FormatInt(deviceID, 10), map[string]any{
		"content": "负责人：{{owner}}",
	})
	if status != http.StatusOK {
		t.Fatalf("preview status = %d: %v", status, out)
	}
	content := out["data"].(map[string]any)["content"].(string)
	if !strings.Contains(content, "项目负责人") || strings.Contains(content, "旧设备负责人") {
		t.Errorf("preview owner = %q, want project owner", content)
	}
}
