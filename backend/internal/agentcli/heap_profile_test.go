package agentcli

import (
	"net/http"
	"testing"
)

func TestHeapProfileScopedTransport(t *testing.T) {
	b, _ := testBroker(t)
	b.store = workflowPolicyStore{}
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	const path = "/api/v1/dev/heap-profile"
	for _, actor := range []string{"lead", "orchestrator", "locked", "stopped", "archived", "exited", "child", "foreign", "standalone", "reviewer", "missing"} {
		p := Principal{SessionID: actor, ProjectID: "p"}
		if actor == "standalone" {
			p.ProjectID = ""
		}
		if actor == "reviewer" {
			p.SessionID, p.ReviewID = "lead", "review"
		}
		tr, _ := testTransport(t, b, p, actor == "orchestrator")
		allowed := actor == "lead" || actor == "orchestrator"
		for _, tc := range []struct {
			method, path, body string
			allowed            bool
		}{
			{"POST", path, "", allowed}, {"GET", path, "", allowed}, {"DELETE", path, "", allowed},
			{"POST", path, `{"dir":"/tmp"}`, false}, {"GET", path + "?file=baseline.pprof", "", false},
			{"GET", path + "/baseline.pprof", "", false}, {"PUT", path, "", false}, {"POST", "/api/v1/dev/other", "", false},
		} {
			code, body := doCall(t, tr, tc.method, tc.path, tc.body)
			if tc.allowed && code != 204 || !tc.allowed && code != 403 {
				t.Fatalf("%s %+v: %d %s", actor, tc, code, body)
			}
		}
	}
}
