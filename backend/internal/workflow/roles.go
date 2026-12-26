package workflow

import (
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Session on a pinned role is the registry default. Lifetime belongs to
// each invocation, even when two steps bind the same declaration.
func taskAgentSession(session string) bool { return session == "fresh" || session == "reuse" }
func (e Effect) TaskAgent() bool           { return taskAgentSession(e.Session) }
func (r Role) TaskAgent() bool             { return r.Owner != "" && taskAgentSession(r.Session) }

func readAgent(s *schemas, path string, m Record) Role {
	field := func(key string, limit int) string {
		v, _ := m[key].(string)
		if strings.TrimSpace(v) == "" || len(v) > limit || strings.ContainsRune(v, 0) {
			s.reject(path+"."+key, "expected nonblank bounded text", "agent_field", "", "")
		}
		return v
	}
	r := Role{Version: 1, Session: "fresh",
		Harness: field("harness", 80), Model: field("model", 256), Effort: field("effort", 80), Instructions: field("instructions", 8192),
		Inputs: s.object(path+".inputs", m["inputs"]), Result: field("returns", 100)}
	if !domain.AgentHarness(r.Harness).IsKnown() {
		s.reject(path+".harness", "choose a supported harness", "agent_field", "", "")
	}
	ports := s.fields(path+".inputs", r.Inputs, 0)
	for _, k := range keys(ports) {
		if !modelSafe(ports[k]) {
			s.reject(path+".inputs."+k, "use data or artifacts only", "agent_field", "", "")
		}
	}
	r.output = s.resolve(path+".returns", r.Result, 0)
	if !modelSafe(r.output) || r.output.optional {
		s.reject(path+".returns", "use a required data result or Artifact, never a decision or service receipt", "agent_field", "", "")
	}
	r.ports = ports
	return r
}

type TaskAgentSettings struct{ Model, Effort, AccountID string }
