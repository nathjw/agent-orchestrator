package httpd

import (
	"net/http"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

// Refuse remaining excluded capabilities until their handlers are removed.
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
