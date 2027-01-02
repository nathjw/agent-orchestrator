package daemon

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
)

func TestHeapProfileLocalControl(t *testing.T) {
	const path = "/api/v1/dev/heap-profile"
	if !httpd.IsLANControlBlockedPathForTest(path) {
		t.Fatal("heap profiling is reachable on the secondary listener")
	}
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	p := newHeapProfiler(dir, "", log)
	defer p.close()
	router := httpd.NewRouterWithControl(config.Config{RequestTimeout: time.Minute}, log, nil,
		httpd.APIDeps{HeapProfiles: p}, httpd.ControlDeps{})
	for _, tc := range []struct {
		method, actor, body, query string
		code                       int
		state                      string
	}{
		{"GET", "", "", "", 200, "idle"},
		{"POST", "browser", "", "", 403, ""},
		{"POST", "foreign-host", "", "", 403, ""},
		{"POST", "header-only", "", "", 403, ""},
		{"POST", "lead", `{"dir":"bad"}`, "", 400, ""},
		{"POST", "lead", "", "?file=name", 400, ""},
		{"POST", "lead", "", "", 200, "running"},
		{"GET", "lead", "", "", 200, "running"},
		{"POST", "lead", "", "", 409, ""},
		{"DELETE", "other", "", "", 403, ""},
		{"DELETE", "lead", "", "", 200, "stopped"},
		{"POST", "lead", "", "", 429, ""},
	} {
		r := httptest.NewRequest(tc.method, "http://127.0.0.1"+path+tc.query, strings.NewReader(tc.body))
		switch tc.actor {
		case "browser":
			r.Header.Set("Origin", "http://localhost")
		case "foreign-host":
			r.Host = "other.test"
		case "header-only":
			r.Header.Set(caller.Header, "lead")
		case "lead", "other":
			r.Header.Set(caller.Header, tc.actor)
			r = r.WithContext(caller.WithAgentIdentity(r.Context(), tc.actor, "proj", "epoch"))
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.code || strings.Contains(w.Body.String(), dir) {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
		if w.Code == http.StatusOK {
			var status controllers.HeapProfileStatus
			if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.State != tc.state {
				t.Fatalf("%+v: %s", tc, w.Body.String())
			}
			if tc.state != "idle" && (status.Samples != 1 || status.Latest != "baseline.pprof") {
				t.Fatalf("bad progress: %+v", status)
			}
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "heap-profiles", "baseline.pprof")); err != nil || fi.Size() == 0 {
		t.Fatal("missing baseline", err)
	}
}
