package httpd

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
)

func TestRecoverPanicsLogsAndReturnsInternalError(t *testing.T) {
	for _, path := range []string{"/panic", "/api/v1/panic"} {
		t.Run(path, func(t *testing.T) {
			var logs bytes.Buffer
			r := NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(&logs, nil)), nil, APIDeps{}, ControlDeps{})
			r.Get(path, func(http.ResponseWriter, *http.Request) { panic("private panic detail") })
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
			req.Host = "127.0.0.1:3001"
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "private panic detail") {
				t.Fatalf("panic leaked into response: %s", rec.Body.String())
			}
			for _, want := range []string{"http handler panic", "private panic detail", "stack=", "http request", "status=500"} {
				if !strings.Contains(logs.String(), want) {
					t.Fatalf("log missing %q: %s", want, logs.String())
				}
			}
			if strings.HasPrefix(path, "/api/") && !strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
				t.Fatalf("missing API error envelope: %s", rec.Body.String())
			}
		})
	}
}
