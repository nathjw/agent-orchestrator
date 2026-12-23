package workflow

import (
	"strconv"
	"strings"
)

// Location decodes a journal path against the immutable graph. It never
// infers membership or order from which branches have replied.
type Location struct {
	Calls   []string `json:"calls,omitempty"`
	Group   string   `json:"group,omitempty"`
	Branch  string   `json:"branch,omitempty"`
	Members []string `json:"members,omitempty"`
	Round   int      `json:"round,omitempty"`
}

func (p Plan) Location(path string) (loc Location) {
	if p.root == nil {
		return
	}
	fn := p.root
	steps := fn.steps
	parts := strings.Split(strings.TrimPrefix(path, "$/"), "/")
	for len(parts) > 0 {
		if parts[0] == "watch" && len(parts) >= 3 {
			steps = nil
			for _, h := range fn.handlers {
				if h.id == parts[1] {
					steps = h.steps
					break
				}
			}
			parts = parts[3:]
			continue
		}
		i, err := strconv.Atoi(parts[0])
		if err != nil || i < 0 || i >= len(steps) {
			return
		}
		n := steps[i]
		parts = parts[1:]
		if len(parts) == 0 {
			return
		}
		switch n.kind {
		case "call":
			loc.Calls = append(loc.Calls, n.id+" · "+n.name)
			fn = n.child
			steps = fn.steps
		case "if":
			steps = n.body
			if parts[0] == "else" {
				steps = n.other
			}
		case "repeat":
			if len(parts) < 2 {
				return
			}
			loc.Round, _ = strconv.Atoi(parts[1])
			parts = parts[1:]
			steps = n.body
		case "parallel":
			loc.Group = strings.TrimSuffix(path, "/"+strings.Join(parts, "/"))
			loc.Branch = parts[0]
			for _, branch := range n.body {
				loc.Members = append(loc.Members, branch.id)
			}
			return
		default:
			return
		}
		parts = parts[1:]
	}
	return
}

func (e Effect) MatchesEvidence() bool { return e.Evidence == digest(e.Inputs) }
