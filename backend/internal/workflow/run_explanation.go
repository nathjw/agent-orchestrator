package workflow

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Only immutable plans are shared between polls. Re-read storage even on a
// hit so removal or corruption cannot be masked by an earlier compilation.
type InspectionPlans struct {
	sync.Mutex
	entries []inspectionPlan
}
type inspectionPlan struct {
	digest   string
	checksum [32]byte
	plan     Plan
}

func (cache *InspectionPlans) Load(raw, digest string) Plan {
	checksum := sha256.Sum256([]byte(raw))
	cache.Lock()
	defer cache.Unlock()
	for _, entry := range cache.entries {
		if entry.digest == digest && entry.checksum == checksum {
			return entry.plan
		}
	}
	plan, err := Recompile(raw, digest)
	if err != nil {
		plan = Plan{}
	}
	if len(cache.entries) == 8 {
		cache.entries = slices.Delete(cache.entries, 0, 1)
	}
	cache.entries = append(cache.entries, inspectionPlan{digest, checksum, plan})
	return plan
}

// ExitEvidence is copied from the pinned scalar end at execution. Location
// identifies the exact call site, branch, iterations and event occurrence.
type ExitEvidence struct {
	Workflow string   `json:"workflow"`
	Location Location `json:"location"`
	Outcome  string   `json:"outcome" enum:"insufficient,rejected,exhausted"`
	Reason   string   `json:"reason,omitempty"`
	Guidance string   `json:"guidance,omitempty"`
}

func reference(e *expression, path ...string) bool {
	return e != nil && e.op == "ref" && slices.Equal(e.path, path)
}

// DecisionGuidance describes a pending gate, never a receipt or permission.
// The iteration belongs to this exact invocation, including its outer rounds.
type DecisionGuidance struct {
	Round   int            `json:"round,omitempty"`
	Limit   int            `json:"limit,omitempty"`
	Draft   bool           `json:"draft,omitempty"`
	Choices []ChoiceEffect `json:"choices"`
}

type ChoiceEffect struct {
	Choice        string `json:"choice"`
	Kind          string `json:"kind" enum:"unknown,decision,agent,revision,present,deliverable,implement,end,complete,handled,handlerEnd"`
	NextRound     int    `json:"nextRound,omitempty"`
	Outcome       string `json:"outcome,omitempty" enum:"rejected,exhausted,insufficient"`
	Reason        string `json:"reason,omitempty"`
	FinalRevision bool   `json:"finalRevision,omitempty"`
}

// An unresolved text field can travel unchanged through typed bindings.
// Comparing one must stop evaluation, even when comparing it with itself.
// The private type cannot be supplied by a decoded workflow or response.
type unknownText uint8

const (
	unknownNotes unknownText = iota
	unknownActor
)

type decisionPreview struct {
	locationParents
	gate                                      Effect
	round                                     int
	choice, candidate, nextWriter, nextPrefix string
	writerState                               map[*expression]bool
	feedsWriter                               bool
}

// Follow transparent projections back through this writer's callers. A
// field carried only for comparison at the gate is not a writer input.
func writerStateSources(inputs bindings, calls []bindings) map[*expression]bool {
	sources := make(map[*expression]bool)
	for _, input := range inputs {
		for i := len(calls) - 1; i >= 0 && input != nil && input.inputPort != ""; i-- {
			input = calls[i][input.inputPort]
		}
		if input != nil && input.stateSource != nil {
			sources[input.stateSource] = true
		}
	}
	return sources
}

func (v *decisionPreview) decision() Ref {
	return Ref{Kind: "Decision", ID: v.gate.Key, Fields: Record{
		"choice": v.choice, "evidence": v.gate.Evidence, "notes": unknownNotes, "actor": unknownActor,
	}}
}

func (v *decisionPreview) matches(value any) bool {
	file, ok := value.(Ref)
	return ok && file.Kind == "Artifact" && v.candidate != "" && file.ID == v.candidate
}

func (v *decisionPreview) revisionInputs(inputs Record, state bindings) bool {
	var file, notes bool
	for name, value := range inputs {
		if state != nil && !v.writerState[state[name]] {
			continue
		}
		file = file || v.matches(value)
		notes = notes || value == unknownNotes
	}
	return file && notes
}

// ExplainDecision uses the ordinary evaluator on a private copy. Stop at
// competing reservations, missing evidence or the normal evaluation budget.
// Bound the additional work even for large authored lists and event streams.
func (p Plan) ExplainDecision(s RunState, gate Effect) *DecisionGuidance {
	if p.root == nil || s.Plan != p.hash || s.Run == "" || s.Outcome != "" || s.Hold != "" ||
		gate.Kind != "human" || gate.Key == "" || s.Pending[gate.Path].Key != gate.Key ||
		!gate.MatchesEvidence() || !s.GateSourceCurrent(gate) || len(s.Pending) != 1 ||
		len(gate.Choices) > 32 || len(s.Facts) > 128 || len(s.Results) > 4096 {
		return nil
	}
	if _, answered := s.Replies[gate.Key]; answered || !s.Pending[gate.Path].MatchesEvidence() ||
		p.root.checkInputs("$.inputs", s.Inputs, s.Context["assign"] == true) != nil {
		return nil
	}
	if _, known := s.Context["assign"].(bool); !known {
		return nil
	}
	v := decisionPreview{gate: gate}
	var n *node
	loc := p.locate(gate.Path, nil, &n, &v.locationParents)
	if n == nil || n.kind != "human" || n.name != gate.Name || loc.Occurrence != gate.Occurrence || !slices.Equal(n.choices, gate.Choices) ||
		!slices.Equal(n.notes, gate.RequireNotes) || s.Pending[gate.Path].Evidence != gate.Evidence {
		return nil
	}
	g := &DecisionGuidance{}
	if pin, ok := gate.Inputs["candidate"].(Ref); ok && pin.Kind == "Artifact" {
		v.candidate = pin.ID
	}
	if v.repeat != "" {
		v.round = loc.Round
		g.Round, g.Limit = v.round, v.limit
		prefix := v.repeat + "/round/" + strconv.Itoa(loc.Round) + "/"
		v.nextPrefix = v.repeat + "/round/" + strconv.Itoa(loc.Round+1) + "/"
		// A candidate is a draft only if this iteration actually produced
		// it. Identify the same writer in the next dynamic iteration.
		for path, value := range s.Results {
			if !strings.HasPrefix(path, prefix) || !v.matches(value) {
				continue
			}
			var writer *node
			var parents locationParents
			p.locate(path, nil, &writer, &parents)
			if writer != nil && writer.kind == "agent" && taskAgentSession(writer.session) {
				if g.Draft {
					g.Draft, v.nextWriter = false, ""
					break
				}
				g.Draft = true
				v.writerState = writerStateSources(writer.inputs, parents.callInputs)
				v.nextWriter = v.nextPrefix + strings.TrimPrefix(path, prefix)
			}
		}
	}
	for _, choice := range gate.Choices {
		v.choice = choice
		g.Choices = append(g.Choices, v.predict(p, s))
	}
	return g
}

func (v decisionPreview) predict(p Plan, s RunState) ChoiceEffect {
	effect := ChoiceEffect{Choice: v.choice, Kind: "unknown"}
	r := round{Decision: Decision{State: s.clone()}, plan: p, budget: 64, preview: &v}
	out := r.evaluate()
	if r.Yield || len(r.State.Pending) != 0 || len(r.queue) > 1 {
		return effect
	}
	// A successful handler may release the main sequence's pending end.
	if len(r.queue) == 0 && out.end != "" {
		if out.exit != nil {
			effect.Kind, effect.Outcome, effect.Reason = "end", out.exit.Outcome, out.exit.Reason
			effect.FinalRevision = v.round == v.limit && v.feedsWriter && v.nextWriter != "" && out.exit.Outcome == "exhausted"
		} else if out.end == "success" {
			effect.Kind = "complete"
			// Try can run a finite document directly, without the task
			// wrapper. Only describe the selected return value there.
			if outputs, ok := out.value.(Record); ok && v.matches(outputs[p.root.deliverable]) {
				effect.Kind = "deliverable"
			}
		}
		return effect
	}
	if v.handler != "" {
		if exit := r.State.HandlerExits[v.handler]; exit != nil {
			effect.Kind, effect.Outcome, effect.Reason = "handlerEnd", exit.Outcome, exit.Reason
			return effect
		}
		if r.State.Results[v.handler] == true {
			effect.Kind = "handled"
			return effect
		}
	}
	if len(r.State.Failures) != 0 || len(r.queue) == 0 {
		return effect
	}
	next := r.queue[0]
	if next.gated || next.signal != nil || next.effect.Occurrence != v.gate.Occurrence {
		return effect
	}
	e := next.effect
	switch {
	case e.Kind == "action" && e.Name == "ao.present" && v.matches(e.Inputs["file"]):
		effect.Kind = "present"
	case e.Session == "lead" && s.Context["assign"] == true && v.matches(e.Inputs["plan"]):
		effect.Kind = "implement"
	case e.TaskAgent() && e.Path == v.nextWriter && v.revisionInputs(e.Inputs, nil):
		effect.Kind = "revision"
	case e.Kind == "human":
		effect.Kind = "decision"
	case e.TaskAgent():
		effect.Kind = "agent"
	}
	if effect.Kind != "unknown" && v.nextPrefix != "" && strings.HasPrefix(e.Path, v.nextPrefix) {
		effect.NextRound = v.round + 1
	}
	return effect
}
