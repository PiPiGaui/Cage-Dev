package mobilelink

import (
	"net/url"
	"testing"
)

func TestPhoneRestartExposesOnlyItsOwnRoute(t *testing.T) {
	for _, method := range []string{"GET", "POST", "DELETE", "PATCH"} {
		for _, path := range []string{"/api/mobile/cli/environment/restart", "/api/mobile/cli/environment/restart?reset=true", "/api/mobile/cli/environment/restart/", "/api/environment/restart", "/api/stop", "/api/start", "/api/status"} {
			u, err := url.Parse(path)
			if err != nil {
				t.Fatal(err)
			}
			expect := path == "/api/mobile/cli/environment/restart" && (method == "GET" || method == "POST")
			if allowed(method, u) != expect {
				t.Errorf("%s %s", method, path)
			}
		}
	}
}
