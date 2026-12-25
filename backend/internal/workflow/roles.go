package workflow

import (
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func readAgent(s *schemas, path string, m Record) Role {
	field := func(key string, limit int) string {
		v, _ := m[key].(string)
		if strings.TrimSpace(v) == "" || len(v) > limit || strings.ContainsRune(v, 0) {
			s.fail(path+"."+key, "expected nonblank bounded text")
		}
		return v
	}
	r := Role{Version: 1, Session: "fresh",
		Harness: field("harness", 80), Model: field("model", 256), Effort: field("effort", 80), Instructions: field("instructions", 8192),
		Inputs: s.object(path+".inputs", m["inputs"]), Result: field("returns", 100)}
	if !domain.AgentHarness(r.Harness).IsKnown() {
		s.fail(path+".harness", "choose a supported harness")
	}
	ports := s.fields(path+".inputs", r.Inputs, 0)
	for _, k := range keys(ports) {
		if !modelSafe(ports[k]) {
			s.fail(path+".inputs."+k, "use data or artifacts only")
		}
	}
	r.output = s.resolve(path+".returns", r.Result, 0)
	if !modelSafe(r.output) || r.output.optional {
		s.fail(path+".returns", "use a required data result or Artifact, never a decision or service receipt")
	}
	r.ports = ports
	return r
}

type TaskAgentSettings struct{ Model, Effort, AccountID string }
