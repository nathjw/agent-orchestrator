package httpd

import (
	"net/http"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

// Keep the upstream routes/spec intact. This artifact refuses excluded
// capabilities before their handlers, even for authenticated loopback callers.
func localProfileMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if localprofile.Enabled && localProfileRouteDisabled(r.URL.Path) {
			envelope.WriteAPIError(w, r, http.StatusForbidden, "forbidden", "LOCAL_PROFILE_DISABLED", "This capability is excluded from the local daemon build", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func localProfileRouteDisabled(path string) bool {
	path = strings.TrimSuffix(path, "/")
	switch path {
	case "/api/v1/remote-host/account-token", "/api/v1/mobile/remote-access", "/api/v1/mobile/enable-tunnel-only", "/api/v1/mobile/secure-pairing":
		return true
	}
	if strings.HasPrefix(path, "/internal/telemetry/") {
		return true
	}
	if !strings.HasPrefix(path, "/api/v1/") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "browser" || part == "browser-control" || part == "computer-use" || part == "unreal-agent" {
			return true
		}
	}
	return false
}
