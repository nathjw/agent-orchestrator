package workflow

import (
	"strconv"
	"strings"
)

// Location decodes a journal path against the immutable graph. It never
// infers membership or order from which branches have replied.
type Location struct {
	Node       string   `json:"node,omitempty"`
	Handler    string   `json:"handler,omitempty"`
	Event      string   `json:"event,omitempty"`
	Occurrence string   `json:"occurrence,omitempty"`
	Iterations []int    `json:"iterations,omitempty"`
	Calls      []string `json:"calls,omitempty"`
	Group      string   `json:"group,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	Members    []string `json:"members,omitempty"`
	Round      int      `json:"round,omitempty"`
}

func (p Plan) Location(path string) Location {
	return p.locate(path, nil, nil, nil)
}

// Invocation identifies one dynamic call including its enclosing rounds,
// handlers and parent calls. Path is for deduplication, never display.
type Invocation struct {
	Ref, Path, Label string
}

func (p Plan) Invocations(path string) []Invocation {
	var calls []Invocation
	loc := p.locate(path, func(call Invocation) { calls = append(calls, call) }, nil, nil)
	if loc.Node == "" {
		return nil
	}
	return calls
}

func (p Plan) locate(path string, visit func(Invocation), resolved **node, parents *locationParents) (loc Location) {
	if p.root == nil || !strings.HasPrefix(path, "$/") {
		return
	}
	fn := p.root
	steps := fn.steps
	parts := strings.Split(path[2:], "/")
	prefix := "$"
	for len(parts) > 0 {
		if parts[0] == "watch" && len(parts) >= 2 {
			steps = nil
			for _, h := range fn.handlers {
				if h.id == parts[1] {
					steps = h.steps
					loc.Event = h.event
					break
				}
			}
			if steps == nil {
				return Location{}
			}
			prefix += "/watch/" + parts[1]
			loc.Handler = prefix
			if len(parts) == 2 {
				loc.Node = prefix
				return
			}
			if parents != nil {
				if loc.Occurrence != "" {
					parents.events = append(parents.events, loc.Occurrence)
				}
				parents.rounds = len(loc.Iterations)
				parents.handler = strings.TrimSuffix(path, "/"+strings.Join(parts[3:], "/"))
				parents.repeat, parents.limit = "", 0
			}
			loc.Occurrence = parts[2]
			parts = parts[3:]
			continue
		}
		i, err := strconv.Atoi(parts[0])
		if err != nil || i < 0 || i >= len(steps) {
			return Location{}
		}
		n := steps[i]
		prefix += "/" + parts[0]
		parts = parts[1:]
		for n.kind == "parallel" && len(parts) > 0 {
			loc.Group = strings.TrimSuffix(path, "/"+strings.Join(parts, "/"))
			loc.Branch = parts[0]
			loc.Members = nil
			var member *node
			for _, branch := range n.body {
				loc.Members = append(loc.Members, branch.id)
				if branch.id == loc.Branch {
					member = branch
				}
			}
			if member == nil {
				return Location{}
			}
			n = member
			prefix += "/" + loc.Branch
			parts = parts[1:]
		}
		if len(parts) == 0 {
			if resolved != nil {
				*resolved = n
			}
			break
		}
		prefix += "/" + parts[0]
		switch n.kind {
		case "call":
			if parts[0] != "call" {
				return Location{}
			}
			loc.Calls = append(loc.Calls, n.id+" · "+n.name)
			if parents != nil {
				parents.callInputs = append(parents.callInputs, n.inputs)
			}
			if visit != nil {
				visit(Invocation{Ref: n.name, Path: strings.TrimSuffix(path, "/"+strings.Join(parts[1:], "/")), Label: strings.Join(loc.Calls, " → ")})
			}
			fn = n.child
			steps = fn.steps
		case "if":
			steps = n.body
			if parts[0] == "else" {
				steps = n.other
			} else if parts[0] != "then" {
				return Location{}
			}
		case "repeat":
			if len(parts) < 2 || parts[0] != "round" {
				return Location{}
			}
			loc.Round, _ = strconv.Atoi(parts[1])
			if loc.Round < 1 || loc.Round > n.count {
				return Location{}
			}
			if parents != nil {
				parents.repeat = strings.TrimSuffix(path, "/"+strings.Join(parts, "/"))
				parents.limit = n.count
			}
			loc.Iterations = append(loc.Iterations, loc.Round)
			parts = parts[1:]
			steps = n.body
		default:
			return Location{}
		}
		parts = parts[1:]
	}
	loc.Node = prefix
	return
}

func (e Effect) MatchesEvidence() bool { return e.Evidence == digest(e.Inputs) }

// InputOrigins describes references from this invocation's pinned graph.
// Never return literal values or infer a source by matching file contents.
func (p Plan) InputOrigins(path string) map[string]string {
	var step *node
	p.locate(path, nil, &step, nil)
	if step == nil {
		return nil
	}
	origins := map[string]string{}
	for k, expr := range step.inputs {
		if expr.op == "ref" {
			origins[k] = "$" + strings.Join(expr.path, ".")
		} else if expr.op != "" {
			origins[k] = expr.op
		}
	}
	return origins
}

// A watch entered inside another invocation owns its own subscription.
// Preserve all enclosing watch occurrences and rounds before that boundary.
type locationParents struct {
	callInputs []bindings
	repeat     string
	limit      int
	handler    string
	events     []string
	rounds     int
}

func (p Plan) conversationScope(s RunState, e Effect, waits []Subject) (string, string) {
	var parents locationParents
	loc := p.locate(e.Path, nil, nil, &parents)
	rounds := loc.Iterations
	basis, subject := "step", ""
	if len(rounds) > parents.rounds {
		// Only the innermost revision loop varies within one conversation.
		rounds = rounds[:len(rounds)-1]
		basis = "revision"
	}
	if loc.Occurrence != "" {
		basis, subject = "subject", s.Facts[loc.Occurrence].ConversationSubject
		if subject == "" {
			basis, subject = "occurrence", loc.Occurrence
		}
	}
	if len(waits) > 0 {
		// A handler can also inherit or select a wait. Include both
		// identities without mixing event eligibility or head revisions
		// from the combined effect subjects into the conversation.
		scopes := make([]string, len(waits))
		for i, sub := range waits {
			scopes[i] = sub.Scope
		}
		if loc.Occurrence == "" {
			basis, subject = "wait", Identity(scopes)
		} else {
			basis, subject = basis+"+wait", Identity(subject, scopes)
		}
	}
	return "conversation/" + Identity(s.Run, s.Plan, e.Workflow, loc.Node, parents.events, rounds, basis, subject), basis
}
