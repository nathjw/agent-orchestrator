//go:build ao_local

package httpd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalProfileRefusesExcludedRoutesBeforeHandlers(t *testing.T) {
	for _, path := range []string{
		"/api/v1/remote-host/account-token", "/api/v1/mobile/remote-access", "/api/v1/mobile/enable-tunnel-only",
		"/api/v1/mobile/secure-pairing", "/api/v1/mobile/browser-control", "/api/v1/browser/commands",
		"/api/v1/sessions/test/browser/live", "/api/v1/agents/unreal-agent/models", "/internal/telemetry/identity",
		"/api/v1/computer-use/status", "/api/v1/settings/computer-use",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rr := httptest.NewRecorder()
			localProfileMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Errorf("excluded handler ran: %s", path) })).ServeHTTP(rr, httptest.NewRequest(method, path, nil))
			if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "LOCAL_PROFILE_DISABLED") {
				t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
			}
		}
	}
	for _, path := range []string{"/api/v1/identity", "/api/v1/mobile/enable-lan-only", "/api/v1/mobile/enable-loopback-only", "/api/v1/mobile/pairing-code", "/api/v1/remote-host/devices", "/api/v1/sessions/test/conversation", "/api/v1/agents/opencode-v2/models", "/api/v1/telemetry/identity"} {
		rr := httptest.NewRecorder()
		localProfileMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusNoContent {
			t.Fatalf("required host route blocked: %s", path)
		}
	}
}

func TestLocalProfileDoesNotAcceptLegacyCloudAccountTokens(t *testing.T) {
	m := NewMobileLAN(http.NotFoundHandler(), "test-host", 3011, nil, nil)
	m.SetAccountTokenHash("legacy-cloud-token-hash")
	if m.state.accountHash() != "" {
		t.Fatal("legacy Cloud credential was accepted")
	}
}
