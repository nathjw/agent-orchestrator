package workflow

import (
	"crypto/sha256"
	"slices"
	"strconv"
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

// Planning wraps a finite file-producing workflow in a single call before
// presentation. Only follow that entry call, never search for a similar guard.
func (p Plan) entry() (*program, string) {
	fn := p.root
	if fn != nil && p.Planning() && len(fn.steps) > 0 {
		n := fn.steps[0]
		if n.kind == "if" && reference(n.expr, "ctx", "assign") && len(n.body) == 2 {
			c := n.body[0]
			if c.kind == "call" && n.body[1].kind == "action" && n.body[1].name == "ao.present" {
				_, source, rootOK := fn.taskPorts()
				_, target, childOK := c.child.taskPorts()
				if rootOK && childOK && reference(c.inputs[target], "in", source) {
					return c.child, "$/0/then/0/call"
				}
			}
		}
	}
	return fn, "$"
}

// Match the compiled data flow, including the caller's continuation. Unknown
// author-defined branches retain their exact choices without predictions.
type DraftLoop struct {
	Rejection    string `json:"rejection,omitempty"`
	Exhaustion   string `json:"exhaustion,omitempty"`
	Limit        int    `json:"limit"`
	Returns      string `json:"returns"`
	Stops        string `json:"stops"`
	Continuation string `json:"continuation,omitempty" enum:"present,implement"`
}

func (p Plan) DraftDecision(loc Location, assigning bool) *DraftLoop {
	if loc.Round == 0 || loc.Handler != "" || p.root == nil {
		return nil
	}
	var visit func(*program, string, string) *DraftLoop
	visit = func(fn *program, prefix, continuation string) *DraftLoop {
		for i, n := range fn.steps {
			path := prefix + "/" + strconv.Itoa(i)
			if n.kind == "call" && i+1 < len(fn.steps) {
				next := fn.steps[i+1]
				action := ""
				if assigning && next.kind == "call" && reference(next.inputs["plan"], n.id, "spec") &&
					reference(next.child.leadInputs["plan"], "in", "plan") && len(next.child.steps) > 0 {
					start := next.child.steps[0]
					if start.kind == "if" && reference(start.expr, "ctx", "assign") && len(start.body) == 1 && start.body[0].session == "lead" {
						action = "implement"
					}
				}
				if hint := visit(n.child, path+"/call", action); hint != nil {
					return hint
				}
			}
			if n.kind != "repeat" || path+"/round/1" != loc.Node || len(n.body) != 4 || loc.Round > n.count || i+1 >= len(fn.steps) || fn.steps[i+1].ending.Outcome != "exhausted" {
				continue
			}
			writer, gate := n.body[0], n.body[1]
			if writer.kind != "agent" || gate.kind != "human" || !reference(gate.inputs["candidate"], writer.id) ||
				!reference(n.next["previous"], writer.id) || !reference(n.next["notes"], gate.id, "notes") ||
				!reference(writer.inputs["changes"], "state", "notes") || !reference(writer.inputs["previous"], "state", "previous") {
				return nil
			}
			hint := &DraftLoop{Exhaustion: fn.steps[i+1].ending.Reason, Limit: n.count, Continuation: continuation}
			for _, condition := range n.body[2:] {
				if condition.kind != "if" || condition.expr.op != "eq" || !reference(condition.expr.args[0], gate.id, "choice") || len(condition.other) != 0 || len(condition.body) != 1 || condition.body[0].kind != "end" {
					return nil
				}
				choice, _ := condition.expr.args[1].literal.(string)
				end := condition.body[0]
				if !slices.Contains(gate.choices, choice) {
					return nil
				}
				if end.ending.Outcome == "rejected" {
					hint.Stops = choice
					hint.Rejection = end.ending.Reason
				}
				if reference(end.inputs["spec"], writer.id) && reference(end.inputs["approval"], gate.id) {
					hint.Returns = choice
				}
			}
			if hint.Stops != "" && hint.Returns != "" && hint.Stops != hint.Returns {
				return hint
			}
		}
		return nil
	}
	fn, prefix := p.entry()
	action := ""
	if prefix != "$" && reference(p.root.steps[0].body[1].inputs["file"], p.root.steps[0].body[0].id, "spec") {
		action = "present"
	}
	return visit(fn, prefix, action)
}
