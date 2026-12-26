package workflow

import (
	"slices"
	"strconv"
	"strings"
)

// Topology is scoped by the saved snapshot digest. IDs are opaque to clients.
// Children with the same parent and arm are in declaration order. A parallel
// node owns both the split and its all-members join.
type Topology struct {
	Root  string    `json:"root"`
	Nodes []RunNode `json:"nodes"`
}

type RunNode struct {
	TemplateName string   `json:"templateName,omitempty"`
	Origins      []string `json:"origins,omitempty"`
	Combines     []string `json:"combines,omitempty"`

	Template  string   `json:"template,omitempty"`
	ID        string   `json:"id"`
	Parent    string   `json:"parent,omitempty"`
	Arm       string   `json:"arm" enum:"main,watch,handler,then,else,body,branch,call"`
	Workflow  string   `json:"workflow"`
	Kind      string   `json:"kind" enum:"agent,action,call,parallel,transform,if,human,repeat,wait,emit,end,watch"`
	Binding   string   `json:"binding,omitempty"`
	Name      string   `json:"name,omitempty"`
	Session   string   `json:"session,omitempty"`
	Forward   []string `json:"forward,omitempty"`
	Choices   []string `json:"choices,omitempty"`
	Join      string   `json:"join,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	Condition string   `json:"condition,omitempty"`
}

// Walk the compiler-bounded graph once per call site. Only identifiers and
// structural metadata cross the wire, never literal bindings or instructions.
func (p Plan) Topology() *Topology { return p.topology(nil) }
func (p Plan) topology(paths map[*node]string) *Topology {
	if p.root == nil {
		return nil
	}
	out := &Topology{Root: p.snapshot.Root}
	var programNodes func(*program, string, string, string, string)
	var sequence func([]*node, string, string, string, string)
	sequence = func(steps []*node, ref, prefix, parent, arm string) {
		for i, n := range steps {
			id := prefix + "/" + strconv.Itoa(i)
			if arm == "branch" {
				id = prefix + "/" + n.id
			}
			v := RunNode{
				ID: id, Parent: parent, Arm: arm, Workflow: ref, Kind: n.kind, Binding: n.id,
				Session: n.session, Limit: n.count, Choices: slices.Clone(n.choices), Forward: slices.Clone(n.forward),
			}
			if n.workflow != "" {
				if paths != nil {
					paths[n] = id
				}
				v.Workflow = n.workflow
				role := p.Role(AgentKey(n.workflow, n.name))
				v.Template, v.TemplateName = role.Template, role.templateName
				for _, key := range keys(n.inputs) {
					if expr := n.inputs[key]; expr.op == "ref" {
						v.Origins = append(v.Origins, strings.Join(expr.path, "."))
					}
				}
			}
			switch n.kind {
			case "agent", "action", "call", "wait", "emit":
				v.Name = n.name
			case "transform":
				for _, key := range keys(n.inputs) {
					if op := n.inputs[key].op; op == "flatten" || op == "concat" {
						v.Combines = append(v.Combines, key)
					}
				}
				// A single concatenation can name the collection it produces
				// without exposing any input expressions or literal values.
				if len(n.inputs) == 1 {
					for key, value := range n.inputs {
						if value.op == "concat" {
							v.Name = "concat " + key
						}
					}
				}
			case "end":
				v.Name = n.ending.Outcome
			case "parallel":
				v.Join = "all"
			case "if":
				v.Condition = conditionSummary(n.expr, steps[:i])
			}
			out.Nodes = append(out.Nodes, v)
			switch n.kind {
			case "call":
				programNodes(n.child, n.name, id+"/call", id, "call")
			case "if":
				sequence(n.body, ref, id+"/then", id, "then")
				sequence(n.other, ref, id+"/else", id, "else")
			case "repeat":
				sequence(n.body, ref, id+"/round", id, "body")
			case "parallel":
				sequence(n.body, ref, id, id, "branch")
			}
		}
	}
	programNodes = func(fn *program, ref, prefix, parent, arm string) {
		sequence(fn.steps, ref, prefix, parent, arm)
		for _, h := range fn.handlers {
			id := prefix + "/watch/" + h.id
			out.Nodes = append(out.Nodes, RunNode{ID: id, Parent: parent, Workflow: ref, Arm: "watch", Kind: "watch", Binding: h.id, Name: h.event})
			sequence(h.steps, ref, id, id, "handler")
		}
	}
	programNodes(p.root, out.Root, "$", "", "main")
	return out
}

// Only declared choices are safe to display as literal values.
func conditionSummary(expr *expression, prior []*node) string {
	if expr.op == "ref" {
		return strings.Join(expr.path, ".")
	}
	if expr.op != "eq" || len(expr.args) != 2 {
		return expr.op
	}
	path := expr.args[0].path
	choice, _ := expr.args[1].literal.(string)
	if len(path) == 2 && path[1] == "choice" {
		for _, n := range prior {
			if n.kind == "human" && n.id == path[0] && slices.Contains(n.choices, choice) {
				return n.id + ".choice = " + choice
			}
		}
	}
	return expr.op
}
