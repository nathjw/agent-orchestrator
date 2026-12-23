package workflow

import (
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// A declaration supplies data contracts and inference settings only. The
// daemon owns the session, tool ceiling, access policy and profile binding.
func (c *compiler) declareReaders(s *schemas, id string) {
	raw, ok := s.Fields["roles"]
	if !ok {
		return
	}
	roles := s.object("$.roles", raw)
	if c.Registry.Roles == nil {
		c.Registry.Roles = map[string]Role{}
	}
	for _, name := range keys(roles) {
		path := "$.roles." + name
		old, exists := c.Registry.Roles[name]
		if exists && old.Owner != id {
			s.fail(path, "choose a unique role name across presets and called workflows")
		}
		m := s.object(path, roles[name])
		s.closed(path, m, "harness model effort instructions inputs returns")
		field := func(key string, limit int) string {
			v, _ := m[key].(string)
			if strings.TrimSpace(v) == "" || len(v) > limit || strings.ContainsRune(v, 0) {
				s.fail(path+"."+key, "expected nonblank bounded text")
			}
			return v
		}
		r := Role{Version: 1, Owner: id, Profile: old.Profile, Session: "fresh", Tools: "read-only", Context: "selected", Isolated: true,
			Harness: field("harness", 80), Model: field("model", 256), Effort: field("effort", 80), Instructions: field("instructions", 8192),
			Inputs: s.object(path+".inputs", m["inputs"]), Result: field("returns", 100)}
		if !domain.AgentHarness(r.Harness).IsKnown() {
			s.fail(path+".harness", "choose a supported harness")
		}
		ports := s.fields(path+".inputs", r.Inputs, 0)
		for _, k := range keys(ports) {
			if !readerSafe(ports[k], true) {
				s.fail(path+".inputs."+k, "use data, artifacts, Head or Snapshot only")
			}
		}
		r.output = s.resolve(path+".returns", r.Result, 0)
		if !modelSafe(r.output) || r.output.optional {
			s.fail(path+".returns", "use a required data result or Artifact, never a decision or service receipt")
		}
		c.Registry.Roles[name] = r
	}
}
