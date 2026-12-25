package agentcli

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type workflowPolicyStore struct{ testStore }

func (workflowPolicyStore) GetSession(_ context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	s := domain.SessionRecord{ID: id, ProjectID: "p", Kind: domain.KindWorker}
	switch id {
	case "foreign":
		s.ProjectID = "other"
	case "orchestrator":
		s.Kind = domain.KindOrchestrator
	case "child", "sibling":
		s.TaskParentID = "lead"
		s.Kind = domain.KindTaskAgent
	case "locked":
		s.TaskAgentLocked = true
	case "archived":
		s.TaskAgentArchived = true
	case "exited":
		s.Activity.State = domain.ActivityExited
	case "stopped":
		s.IsTerminated = true
	case "standalone", "other-standalone":
		s.ProjectID = ""
	case "standalone-child":
		s.ProjectID = ""
		s.TaskParentID = "standalone"
		s.Kind = domain.KindTaskAgent
	}
	return s, id != "missing", nil
}

func TestWorkflowScopedTransportAuthorization(t *testing.T) {
	for _, filesystem := range []bool{false, true} {
		t.Run(map[bool]string{false: "socket", true: "filesystem"}[filesystem], func(t *testing.T) {
			b, _ := testBroker(t)
			b.store = workflowPolicyStore{}
			var calls atomic.Int32
			startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusNoContent) }))
			for _, tc := range []struct {
				name, actor, target, method, tail string
				allowed                           bool
			}{
				{"own read", "lead", "lead", "GET", "workflow", true},
				{"project read", "lead", "unrelated", "GET", "workflow", true},
				{"assigned agent", "child", "child", "POST", "workflow/agent", true},
				{"assigned file", "child", "child", "POST", "workflow/agent/artifact", true},
				{"sibling file", "child", "sibling", "POST", "workflow/agent/artifact", false},
				{"lead file", "lead", "child", "POST", "workflow/agent/artifact", false},
				{"reviewer file", "reviewer", "child", "POST", "workflow/agent/artifact", false},
				{"other agent", "child", "sibling", "POST", "workflow/agent", false},
				{"lead cannot submit", "lead", "child", "POST", "workflow/agent", false},
				{"root cannot submit", "lead", "lead", "POST", "workflow/agent", false},
				{"own delivery", "lead", "lead", "POST", "workflow/deliver", true},
				{"orchestrator delivery", "orchestrator", "lead", "POST", "workflow/deliver", true},
				{"foreign read", "lead", "foreign", "GET", "workflow", false},
				{"foreign delivery", "lead", "foreign", "POST", "workflow/deliver", false},
				{"orchestrator foreign delivery", "orchestrator", "foreign", "POST", "workflow/deliver", false},
				{"unrelated delivery", "lead", "unrelated", "POST", "workflow/deliver", false},
				{"child cannot deliver parent", "child", "lead", "POST", "workflow/deliver", false},
				{"reviewer read", "reviewer", "lead", "GET", "workflow", false},
				{"reviewer delivery", "reviewer", "lead", "POST", "workflow/deliver", false},
				{"locked delivery", "locked", "locked", "POST", "workflow/deliver", false},
				{"archived delivery", "archived", "archived", "POST", "workflow/deliver", false},
				{"stopped delivery", "stopped", "stopped", "POST", "workflow/deliver", false},
				{"stopped read", "stopped", "stopped", "GET", "workflow", true},
				{"worker cannot change workflow", "lead", "lead", "POST", "workflow/implement", false},
				{"orchestrator cannot change workflow", "orchestrator", "lead", "POST", "workflow/implement", false},
				{"lifecycle mutation", "lead", "lead", "POST", "workflow", false},
				{"orchestrator lifecycle mutation", "orchestrator", "lead", "POST", "workflow", false},
				{"recovery", "lead", "lead", "POST", "workflow/recover", false},
				{"wrong method", "lead", "lead", "PUT", "workflow/deliver", false},
				{"nested route", "lead", "lead", "POST", "workflow/deliver/accept", false},
				{"standalone read", "standalone", "standalone", "GET", "workflow", true},
				{"standalone delivery", "standalone", "standalone", "POST", "workflow/deliver", true},
				{"standalone child read", "standalone-child", "standalone", "GET", "workflow", true},
				{"foreign standalone read", "standalone", "other-standalone", "GET", "workflow", false},
				{"foreign standalone delivery", "standalone", "other-standalone", "POST", "workflow/deliver", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					p := Principal{SessionID: tc.actor, ProjectID: "p"}
					if strings.HasPrefix(tc.actor, "standalone") {
						p.ProjectID = ""
					}
					if tc.actor == "reviewer" {
						p.SessionID, p.ReviewID = "lead", "review"
					}
					tr, _ := testTransport(t, b, p, filesystem)
					before := calls.Load()
					status, body := doCall(t, tr, tc.method, "/api/v1/sessions/"+tc.target+"/"+tc.tail, `{"requestId":"delivery","command":"complete","reason":"accepted"}`)
					if tc.allowed {
						if status != http.StatusNoContent || calls.Load() != before+1 {
							t.Fatalf("allowed request: %d %s", status, body)
						}
					} else if status != http.StatusForbidden || !strings.Contains(body, "AGENT_CLI_SCOPE") || calls.Load() != before {
						t.Fatalf("request escaped scope: %d %s", status, body)
					}
				})
			}
		})
	}
}

func TestWorkflowAuthoringPolicy(t *testing.T) {
	b, _ := testBroker(t)
	b.store = workflowPolicyStore{}
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	const path = "/api/v1/projects/p/workflows"
	const draft = `{"operation":"draft","definition":{"ref":"team.new@1","source":"id: team.new@1"}}`
	const run = "/api/v1/sessions/unrelated/workflow/run"
	for _, actor := range []string{"lead", "orchestrator", "child", "reviewer", "locked", "stopped", "exited", "archived", "standalone", "foreign", "missing"} {
		p := Principal{SessionID: actor, ProjectID: "p"}
		if actor == "reviewer" {
			p.SessionID, p.ReviewID = "lead", "review"
		}
		if actor == "standalone" {
			p.ProjectID = ""
		}
		tr, _ := testTransport(t, b, p, actor == "orchestrator")
		allowed := actor == "lead" || actor == "orchestrator"
		for _, tc := range []struct {
			method, path, body string
			allowed            bool
		}{
			{"GET", path, "", allowed}, {"POST", path, draft, allowed}, {"GET", run, "", allowed},
			{"GET", run + "?operation=decide", "", false}, {"GET", run, `{"choice":"approve"}`, false},
			{"POST", "/api/v1/sessions/lead/workflow/run", "", false},
			{"DELETE", "/api/v1/sessions/lead/workflow/run", "", false},
			{"POST", run, `{"operation":"recheck"}`, false}, {"GET", "/api/v1/sessions/foreign/workflow/run", "", false},
			{"POST", path + "/manage", `{"action":"deleteDraft"}`, false}, {"GET", path + "?includeArchived=true", "", false},
			{"GET", path + "/future", "", false}, {"GET", path + "?publisher=true", "", false}, {"DELETE", path, "", false},
			{"POST", "/api/v1/projects/other/workflows", draft, false},
			{"POST", path, strings.Replace(draft, "draft", "publish", 1), false},
			{"POST", path, strings.Replace(draft, "draft", "delete", 1), false},
			{"POST", path, strings.Replace(draft, "draft", "approve", 1), false},
			{"POST", path, strings.Replace(draft, "draft", "simulate", 1), false},
			{"POST", path, strings.Replace(draft, `"definition"`, `"review":{},"definition"`, 1), false},
			{"POST", path, strings.Replace(draft, `"ref"`, `"published":false,"ref"`, 1), false},
			{"POST", path, strings.Replace(draft, `"definition"`, `"operation":"draft","definition"`, 1), false},
		} {
			status, body := doCall(t, tr, tc.method, tc.path, tc.body)
			if tc.allowed && status != 204 || !tc.allowed && status != 403 {
				t.Fatalf("%s %v: %d %s", actor, tc, status, body)
			}
		}
	}
}
