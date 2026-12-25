package workflow

import (
	"crypto/sha256"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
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

// ExitEvidence identifies an actual terminal guard. No input values, expressions
// or model output leave the checkpoint. Paths here are static topology IDs.
type ExitEvidence struct {
	Kind      string `json:"kind" enum:"empty_files,empty_findings"`
	Workflow  string `json:"workflow"`
	Condition string `json:"condition"`
	End       string `json:"end"`
	Summary   string `json:"summary"`
}

func reference(e *expression, path ...string) bool {
	return e != nil && e.op == "ref" && slices.Equal(e.path, path)
}

func emptyExit(n *node, path ...string) bool {
	return n.kind == "if" && n.expr.op == "empty" && reference(n.expr.args[0], path...) &&
		len(n.body) == 1 && n.body[0].kind == "end" && n.body[0].outcome != ""
}

// Planning wraps a finite file-producing workflow in a single call before
// presentation. Only follow that entry call, never search for a similar guard.
func (p Plan) entry() (*program, string) {
	fn := p.root
	if fn != nil && p.Planning() && len(fn.steps) > 0 {
		n := fn.steps[0]
		if n.kind == "if" && reference(n.expr, "ctx", "assign") && len(n.body) == 2 {
			c := n.body[0]
			if c.kind == "call" && reference(c.inputs["files"], "in", "files") && n.body[1].kind == "action" && n.body[1].name == "ao.present" {
				return c.child, "$/0/then/0/call"
			}
		}
	}
	return fn, "$"
}

// Follow only an unconditional first call forwarding the exact task input.
// An empty result after any agent, alternative branch or computed file list
// cannot establish an initial requirement.
func (p Plan) fileGuard() (*program, string, string) {
	fn, prefix := p.entry()
	ports := map[string]bool{"files": true}
	// Main steps run before watch handlers, including on a Planning copy.
	for fn != nil && len(fn.steps) > 0 {
		first := fn.steps[0]
		for name := range ports {
			if fn.inputs[name].displayType() == "Artifact[]" && emptyExit(first, "in", name) {
				return fn, prefix, name
			}
		}
		if first.kind != "call" {
			break
		}
		next := map[string]bool{}
		for name, e := range first.inputs {
			if ports[e.inputPort] && fn.inputs[e.inputPort].displayType() == "Artifact[]" {
				next[name] = true
			}
		}
		fn, prefix, ports = first.child, prefix+"/0/call", next
	}
	return nil, "", ""
}

// RequiresSourceFiles is a structural prerequisite, independent of any run.
func (p Plan) RequiresSourceFiles() bool {
	fn, _, _ := p.fileGuard()
	return fn != nil
}

var ErrSourceFiles = errors.New("Add at least one source file or choose another workflow.")

func (p Plan) CheckAssignment(hasFiles bool) error {
	if !hasFiles && p.RequiresSourceFiles() {
		return ErrSourceFiles
	}
	return nil
}

func HasQueueFiles(files []domain.WorkQueueAttachment) bool {
	return slices.ContainsFunc(files, func(f domain.WorkQueueAttachment) bool { return f.Path != "" && f.Bytes > 0 })
}

func (p Plan) ExplainExit(s RunState) *ExitEvidence {
	fn, prefix, port := p.fileGuard()
	if s.Outcome == "" || s.Plan != p.hash || fn == nil {
		return nil
	}
	if p.Planning() && prefix != "$" && s.Context["assign"] != true {
		return nil
	}
	files, ok := s.Frames[prefix][port].([]any)
	if !ok {
		return nil
	}
	evidence := func(i int, kind, summary string) *ExitEvidence {
		path := prefix + "/" + strconv.Itoa(i)
		if _, settled := s.Results[path]; settled || fn.steps[i].body[0].outcome != s.Outcome {
			return nil
		}
		return &ExitEvidence{Kind: kind, Workflow: p.snapshot.Root, Condition: path, End: path + "/then/0", Summary: summary}
	}
	if len(files) == 0 && len(s.Attempts) == 0 {
		return evidence(0, "empty_files", "This workflow needed at least one source file. No agents started.")
	}
	// Prove the whole data path: supplied files, completed readers, a join,
	// flattened cited claims, then a guard before the briefing writer.
	if len(files) == 0 || len(fn.steps) != 6 {
		return nil
	}
	for _, path := range []string{"/0", "/1", "/2"} {
		if _, ok := s.Results[prefix+path]; !ok {
			return nil
		}
	}
	group, combine, guard, writer, end := fn.steps[1], fn.steps[2], fn.steps[3], fn.steps[4], fn.steps[5]
	flat := combine.inputs["claims"]
	if group.kind != "parallel" || combine.kind != "transform" || flat == nil || flat.op != "flatten" ||
		!reference(flat.args[0], group.id+"[]", "claims") || !emptyExit(guard, combine.id, "claims") ||
		writer.kind != "agent" || !reference(writer.inputs["evidence"], combine.id) || end.kind != "end" || !reference(end.inputs["briefing"], writer.id) {
		return nil
	}
	for _, reader := range group.body {
		if reader.kind != "agent" || !reference(reader.inputs["sources"], "in", port) || reader.result.fields["claims"] == nil || reader.result.fields["claims"].elem == nil || reader.result.fields["claims"].elem.fields["source"].displayType() != "Artifact" {
			return nil
		}
	}
	material, _ := s.Results[prefix+"/2"].(Record)
	if claims, ok := material["claims"].([]any); !ok || len(claims) != 0 {
		return nil
	}
	return evidence(3, "empty_findings", "The readers found no evidence for an answer. No briefing was written.")
}

// Match the compiled data flow, including the caller's continuation. Unknown
// author-defined branches retain their exact choices without predictions.
type DraftLoop struct {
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
			if n.kind != "repeat" || path+"/round/1" != loc.Node || len(n.body) != 4 || loc.Round > n.count || i+1 >= len(fn.steps) || fn.steps[i+1].outcome != "exhausted" {
				continue
			}
			writer, gate := n.body[0], n.body[1]
			if writer.kind != "agent" || gate.kind != "human" || !reference(gate.inputs["candidate"], writer.id) ||
				!reference(n.next["previous"], writer.id) || !reference(n.next["notes"], gate.id, "notes") ||
				!reference(writer.inputs["changes"], "state", "notes") || !reference(writer.inputs["previous"], "state", "previous") {
				return nil
			}
			hint := &DraftLoop{Limit: n.count, Continuation: continuation}
			for _, condition := range n.body[2:] {
				if condition.kind != "if" || condition.expr.op != "eq" || !reference(condition.expr.args[0], gate.id, "choice") || len(condition.other) != 0 || len(condition.body) != 1 || condition.body[0].kind != "end" {
					return nil
				}
				choice, _ := condition.expr.args[1].literal.(string)
				end := condition.body[0]
				if !slices.Contains(gate.choices, choice) {
					return nil
				}
				if end.outcome == "rejected" {
					hint.Stops = choice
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
