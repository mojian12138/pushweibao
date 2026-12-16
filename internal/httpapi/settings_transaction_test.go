package httpapi

import (
	"net/http"
	"testing"
)

// TestRejectedSettingsLeaveNothingSaved checks that an invalid field does
// not leave the fields before it written to the database.
func TestRejectedSettingsLeaveNothingSaved(t *testing.T) {
	server, database := newTestServerWithDB(t)
	cookie, csrf := login(t, server, "admin", "SuperSecret12345")

	status, out := do(t, server, cookie, csrf, http.MethodPut, "/api/settings", map[string]any{
		"timezone":             "UTC",
		"pushplus_token":       "must-not-be-stored",
		"push.channel":         "not-a-channel",
		"push.template":        "markdown",
		"push.timeout_seconds": 30,
	})
	if status != 400 {
		t.Fatalf("status %d, want 400: %v", status, out)
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM settings WHERE key IN ('timezone','pushplus_token','push.timeout_seconds')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("a rejected settings form wrote %d settings", count)
	}

	// A valid form still saves every field.
	status, out = do(t, server, cookie, csrf, http.MethodPut, "/api/settings", map[string]any{
		"timezone":             "UTC",
		"push.channel":         "mail",
		"push.template":        "txt",
		"push.timeout_seconds": 30,
		"push.retry_limit":     4,
	})
	if status != 200 || out["ok"] != true {
		t.Fatalf("save settings: %d %v", status, out)
	}
	_, out = do(t, server, cookie, csrf, http.MethodGet, "/api/settings", nil)
	data := out["data"].(map[string]any)
	if data["timezone"] != "UTC" || data["push.channel"] != "mail" || data["push.template"] != "txt" || data["push.timeout_seconds"] != "30" || data["push.retry_limit"] != "4" {
		t.Errorf("settings did not persist: %v", data)
	}
}
