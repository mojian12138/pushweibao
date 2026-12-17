package httpapi

import "maintenance-reminder/internal/config"

// testConfigWithProxy configures loopback as a trusted proxy, matching the
// production default, so tests can exercise forwarded client IP handling.
func testConfigWithProxy() config.Config {
	cfg := config.Defaults()
	return cfg
}
