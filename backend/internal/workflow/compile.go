package workflow

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const ReducerVersion = 2

// Snapshot pins only reachable documents, and the host registry used to
// validate them. Recompile from this snapshot, never from a floating catalogue.
type Snapshot struct {
	Version  int
	Root     string
	Sources  map[string]string
	Registry Registry
}
type Plan struct {
	panelOwner      string
	expanded, depth int
	observed        map[string]bool
	panel           []string
	root            *program
	facts           scope
	snapshot        Snapshot
	hash            string
}

// Observes reports watches and waits in the expanded graph, excluding unused registry entries.
func (p Plan) Observes(event string) bool { return p.observed[event] }
func (p Plan) Digest() string             { return p.hash }
func (p Plan) Snapshot() string           { return canonical(p.snapshot) }

// GuardedSignal returns the queue binding only when the registered fact
// requires fresh settlement evidence. Compilation verifies the root port.
func (p Plan) GuardedSignal() (name, result string) {
	r := p.snapshot.Registry
	for _, spec := range r.Facts {
		if spec.Barrier && spec.Result == r.RequiredType {
			return r.RequiredSignal, r.RequiredType
		}
	}
	return "", ""
}

type program struct {
	deliverable              string
	needsDeliverable         bool
	taskEffects              bool
	requirements             map[string]InputRequirement
	leadInputs               bindings
	inputs, outputs, signals scope
	handlers                 []handler
	steps                    []*node
	emitted                  map[string]bool
}
type handler struct {
	id, event string
	steps     []*node
}
type node struct {
	with                                      Record
	returns                                   string
	workflow                                  string
	id, kind, name, prompt, session, resource string
	ending                                    ExitEvidence
	steady, final, review                     bool
	result                                    *schema
	inputs, next                              bindings
	expr                                      *expression
	body, other                               []*node
	child                                     *program
	forward, choices, notes                   []string
	count                                     int
}

type compiler struct {
	resolved   map[string]Role
	panelOwner string
	templates  map[string]string
	used       map[string]bool
	panel      []string
	catalogue  map[string]string
	Snapshot
	base                             scope
	contracts                        *schemas
	stack, routes, actions, observed map[string]bool
	cost, writers, depth             int
}
type block struct {
	*compiler
	*schemas
	owner       string
	fn          *program
	event       string
	weight      int
	parallel    bool
	underWatch  bool
	conditional bool
}

// Compile takes a catalogue indexed by immutable workflow ID.
func Compile(root string, catalogue map[string]string, r Registry) (plan Plan, err error) {
	return compile(root, catalogue, r, false)
}
func compile(root string, catalogue map[string]string, r Registry, restore bool) (plan Plan, err error) {
	defer diagnose(&err)
	if r.Version != 1 {
		return plan, fmt.Errorf("unsupported registry version")
	}
	// Deep-copy host bindings, including input schemas.
	templates := r.Templates
	if !restore {
		templates = maps.Clone(templates)
		if templates == nil {
			templates = map[string]string{}
		}
		for _, t := range IncludedTemplates() {
			templates[t.Ref] = t.Source
		}
	}
	r.Templates = nil
	var pinned Registry
	if err = json.Unmarshal([]byte(canonical(r)), &pinned); err != nil {
		return
	}
	c := &compiler{resolved: map[string]Role{}, templates: templates, used: map[string]bool{}, observed: map[string]bool{}, catalogue: catalogue, Snapshot: Snapshot{ReducerVersion, root, map[string]string{}, pinned}, stack: map[string]bool{}, routes: map[string]bool{}, actions: map[string]bool{}}
	c.base, c.contracts = pinned.schemas()
	facts := scope{}
	for _, name := range keys(pinned.Facts) {
		spec := pinned.Facts[name]
		if spec.Version != 1 {
			return plan, fmt.Errorf("facts.%s: unsupported version", name)
		}
		facts[name] = c.contracts.resolve("facts."+name, spec.Result, 0)
	}
	fn := c.compile(root, 1, false, false)
	// Recheck pinned wrappers too. An old sorted-key choice is not consent
	// to present one of several files.
	if r.OutputOwner != "" {
		if r.OutputOwner != root || len(fn.steps) == 0 || fn.steps[0].kind != "if" || !reference(fn.steps[0].expr, "ctx", "assign") {
			return plan, fmt.Errorf("invalid Planning wrapper")
		}
		body := fn.steps[0].body
		if len(body) != 2 || body[0].kind != "call" || body[0].name != "ao.output@1" ||
			body[0].child.deliverable == "" || body[1].kind != "action" || body[1].name != "ao.present" ||
			!reference(body[1].inputs["file"], body[0].id, body[0].child.deliverable) {
			return plan, fmt.Errorf("$.deliverable: Choose the file to present")
		}
		prompt, files, ok := fn.taskPorts()
		childPrompt, childFiles, childOK := body[0].child.taskPorts()
		if !ok || !childOK || !reference(body[0].inputs[childPrompt], "in", prompt) || !reference(body[0].inputs[childFiles], "in", files) {
			return plan, fmt.Errorf("invalid Planning inputs")
		}
	}
	if err := r.checkDelivery(fn, func(name string) bool { return c.actions[name] }); err != nil {
		return plan, err
	}
	// The live host can send facts without a subscription, including in
	// batches with subject updates. Keep the full host fact contract.
	if !restore {
		maps.DeleteFunc(c.Registry.Actions, func(k string, _ Action) bool { return !c.actions[k] })
	}
	// Compiling the sources recreates every declaration. Only older approved
	// envelopes that actually pinned unused roles should retain them.
	maps.DeleteFunc(c.Registry.Roles, func(k string, _ Role) bool {
		_, previouslyPinned := r.Roles[k]
		return !c.used[k] && !(restore && previouslyPinned)
	})
	return Plan{panelOwner: c.panelOwner, expanded: c.cost, depth: c.depth, observed: c.observed, panel: c.panel, root: fn, facts: facts, snapshot: c.Snapshot, hash: digest(c.Snapshot)}, nil
}

func (r Registry) checkDelivery(fn *program, hasAction func(string) bool) error {
	if r.RequiredAction != "" && !hasAction(r.RequiredAction) {
		return fmt.Errorf("steps: missing guarded action %s", r.RequiredAction)
	}
	if k := r.RequiredSignal; k != "" {
		if !fn.emitted[k] || fn.signals[k].optional || fn.signals[k].kind != r.RequiredType {
			return fmt.Errorf("signals.%s: missing or incompatible offer", k)
		}
	}
	return nil
}

func (c *compiler) compile(id string, weight int, parallel, underWatch bool) *program {
	d, err := Import(c.catalogue[id])
	if err != nil {
		if diagnostic, ok := err.(Diagnostic); ok {
			diagnostic.Document = id
			panic(diagnostic)
		}
		panic(Diagnostic{Document: id, Path: "$", Problem: err.Error()})
	}
	d.closed("$", d.Fields, "apiVersion id types validate agents inputs outputs deliverable signals watch steps")
	if d.Fields["apiVersion"] != "ao/v1" {
		d.fail("$.apiVersion", "expected ao/v1")
	}
	if d.Fields["id"] != id || !revisionPattern.MatchString(id) {
		d.fail("$.id", "expected pinned revision "+id)
	}
	c.stack[id] = true
	c.depth = max(c.depth, len(c.stack))
	defer delete(c.stack, id)
	c.Sources[id] = d.Canonical()
	if len(c.Sources[id]) > maxBytes {
		d.fail("$", "canonical source too large")
	}
	s := d.types(c.base)
	owner := id
	if id == "ao.output@1" && c.Registry.OutputOwner != "" {
		owner = c.Registry.OutputOwner
	}
	if d.Fields["agents"] != nil {
		c.declareAgents(s, owner)
	}
	fn := &program{outputs: s.fields("$.outputs", d.Fields["outputs"], 0), emitted: map[string]bool{}}
	fn.compileDeliverable(d)
	s.workflowInputs(fn)
	if v, ok := d.Fields["signals"]; ok {
		fn.signals = s.fields("$.signals", v, 0)
	}
	b := block{owner: owner, compiler: c, schemas: s, fn: fn, weight: weight, parallel: parallel, underWatch: underWatch}
	env := scope{"in": record(fn.inputs), "ctx": record(scope{"assign": boolType})}
	if v, ok := d.Fields["watch"]; ok {
		// Each occurrence creates a frame. A second subscription in that
		// frame would multiply two unbounded occurrence sets.
		if underWatch {
			d.fail("$.watch", "nested watch expansion is unbounded")
		}
		seen := map[string]bool{}
		for i, x := range d.array("$.watch", v) {
			p := fmt.Sprintf("$.watch.%d", i)
			m := d.object(p, x)
			d.closed(p, m, "id event steps")
			name, _ := m["id"].(string)
			event, _ := m["event"].(string)
			if !namePattern.MatchString(name) || seen[name] {
				d.fail(p+".id", "invalid or duplicate handler")
			}
			seen[name] = true
			fact := b.fact(p+".event", event)
			if key := fact.Exclusive; key != "" {
				if c.routes[key] {
					d.fail(p+".event", "conflicting route "+key)
				}
				c.routes[key] = true
			}
			local := maps.Clone(env)
			local["event"] = c.contracts.resolve(p, fact.Result, 0)
			h := b
			h.event = event
			h.underWatch = true
			steps, _ := h.sequence(p+".steps", m["steps"], local)
			if event == "ao.reviewTarget" && len(c.panel) > 0 {
				if err := reviewEffects(steps); err != nil {
					d.fail(p+".steps", err.Error())
				}
			}
			fn.handlers = append(fn.handlers, handler{name, event, steps})
		}
	}
	var terminal bool
	fn.steps, terminal = b.sequence("$.steps", d.Fields["steps"], env)
	// The handler and lead can now be compared within the same invocation.
	for i, h := range fn.handlers {
		if h.event != "ao.reviewTarget" {
			continue
		}
		for j, n := range h.steps {
			if n.kind == "call" {
				b.checkPanelInputs(fmt.Sprintf("$.watch.%d.steps.%d", i, j), n)
			}
		}
	}
	if !terminal {
		d.fail("$.steps", "missing terminal path")
	}
	fn.taskEffects = fn.taskEffects || len(fn.handlers) != 0 || fn.signals["planAccepted"] != nil && fn.signals["planAccepted"].kind == "Acceptance"
	if fn.taskEffects {
		if _, declared := d.Fields["deliverable"]; declared {
			d.reject("$.deliverable", "only a finite workflow can present a file", "delivery_contract", "", "")
		}
		fn.deliverable, fn.needsDeliverable = "", false
	}
	return fn
}

// A delivery port belongs to this invocation alone. A caller sees the
// entire output record, including when this program is callable only.
func (fn *program) compileDeliverable(d Document) {
	raw, declared := d.Fields["deliverable"]
	if declared {
		name, _ := raw.(string)
		t := fn.outputs[name]
		if t == nil || t.optional || t.kind != "Artifact" {
			d.reject("$.deliverable", "choose the exact name of a required Artifact output", "deliverable", "Artifact", name)
		}
		fn.deliverable = name
		return
	}
	for name, t := range fn.outputs {
		if t.kind != "Artifact" || t.optional {
			continue
		}
		if fn.deliverable != "" {
			fn.deliverable, fn.needsDeliverable = "", true
			return
		}
		fn.deliverable = name
	}
}

func (b block) fact(p, name string) FactSpec {
	b.observed[name] = true
	f := b.Registry.Facts[name]
	if f.Version != 1 || f.Admission == "" || f.Subject == "" || f.Occurrence == "" {
		b.fail(p, "unknown or incomplete fact "+name)
	}
	return f
}
func (b block) sequence(p string, v any, env scope) ([]*node, bool) {
	var steps []*node
	terminal := false
	for i, x := range b.array(p, v) {
		path := fmt.Sprintf("%s.%d", p, i)
		if terminal {
			b.fail(path, "unreachable step")
		}
		n, ends := b.step(path, x, env)
		if n.id != "" {
			bound := *n.result
			bound.producer = n.kind
			if n.kind == "action" {
				bound.producer = n.name
			}
			env[n.id] = &bound
		}
		steps = append(steps, n)
		terminal = ends
	}
	return steps, terminal
}

var fieldsByKind = map[string]string{
	"agent": "id session prompt with returns", "action": "id with", "call": "id with forward roster",
	"parallel": "id join", "transform": "id", "if": "then else", "human": "id with choices requireNotes",
	"repeat": "initial steps next", "wait": "id", "emit": "value", "end": "reason guidance",
}

// Parallel branches and repeat bodies are mandatory. Conditional branches
// and event handlers validate their actual arguments only when entered.
func (b block) checkInputGuarantees(path string, n *node) {
	if b.conditional || b.event != "" {
		return
	}
	for _, key := range keys(n.inputs) {
		source := n.inputs[key].inputPort
		if source == "" {
			continue
		}
		have, want := b.fn.requirements[source], n.child.requirements[key]
		tooFew := want.MinItems != nil && *want.MinItems > 0 && (have.MinItems == nil || *have.MinItems < *want.MinItems)
		if want.NonBlank && !have.NonBlank || tooFew {
			b.reject(path+".with."+key, "Strengthen inputs."+source+" to meet "+n.name+" input "+key, "input_guarantee", canonical(want), canonical(have))
		}
	}
}

func (b block) step(p string, v any, env scope) (*node, bool) {
	b.cost += b.weight
	if b.cost > maxNodes || b.Registry.Limit > 0 && b.cost > b.Registry.Limit {
		b.fail(p, "expanded work limit")
	}
	m := b.object(p, v)
	n := &node{}
	if _, end := m["end"]; end {
		n.kind = "end"
	} else {
		for _, k := range keys(m) {
			if _, ok := fieldsByKind[k]; ok {
				if n.kind != "" {
					b.fail(p+"."+k, "multiple operations")
				}
				n.kind = k
			}
		}
		if n.kind == "" {
			b.fail(p, "missing operation")
		}
	}
	value := m[n.kind]
	fields := fieldsByKind[n.kind]
	if _, scalar := value.(string); n.kind == "end" && !scalar {
		fields = ""
	}
	b.closed(p, m, n.kind+" "+fields)
	if x, ok := m["id"]; ok {
		n.id, _ = x.(string)
		if !namePattern.MatchString(n.id) || env[n.id] != nil || slices.Contains([]string{"state", "event", "value"}, n.id) {
			b.fail(p+".id", "invalid or duplicate binding")
		}
	} else if strings.HasPrefix(fieldsByKind[n.kind], "id") && n.kind != "action" {
		b.fail(p+".id", "required binding")
	}
	n.name, _ = value.(string)
	path := p + "." + n.kind
	switch n.kind {
	case "agent":
		if n.name != "task.lead" {
			if !namePattern.MatchString(n.name) {
				b.fail(path, "expected local agent name")
			}
			n.workflow = b.owner
			declared, _ := b.Fields["agents"].(Record)
			if declared[n.name] == nil {
				b.reject(path, "declare agent "+n.name+" in this workflow", "unknown_agent", "", "")
			}
			defer agentContext(n.name, n.id)
			n.with, _ = m["with"].(Record)
			n.returns, _ = m["returns"].(string)
		}
		key := AgentKey(n.workflow, n.name)
		b.used[key] = true
		role := b.Registry.Roles[key]
		n.session, _ = m["session"].(string)
		n.prompt, _ = m["prompt"].(string)
		if role.Version != 1 || role.Model == "" || role.Harness == "" || n.session != role.Session || strings.TrimSpace(n.prompt) == "" {
			reason := "session"
			if strings.TrimSpace(n.prompt) == "" {
				reason = "prompt"
			}
			b.reject(path, "invalid agent, session or prompt", reason, "", "")
		}
		n.result = b.resolve(p+".returns", m["returns"], 0)
		ports := role.ports
		if ports == nil {
			role.output = b.contracts.resolve(path, role.Result, 0)
			ports = b.contracts.fields(path, role.Inputs, 0)
		}
		if !role.output.same(n.result) {
			b.reject(p+".returns", "agent contract mismatch", "result", role.Result, n.result.displayType())
		}

		switch n.session {
		case "fresh":
			// Structural aliases share the host review constraint. A local
			// record name alone does not opt into review validation.
			role.review = role.output.same(b.contracts.known["ReviewResult"])
			role.reviewPR = role.review && ports["pr"].accepts(b.contracts.known["PullRequest"])
			n.review = role.review
			b.Registry.Roles[key] = role
			if !modelSafe(n.result) {
				b.fail(path, "unsafe reader or result")
			}
		case "lead":
			b.writers++
			if b.parallel || b.weight > 1 || b.writers > 1 || b.underWatch || n.result.kind != "Receipt" {
				b.fail(path, "conflicting writer or invalid acknowledgement")
			}
			n.resource = "lead"
		default:
			b.fail(path, "unsupported session")
		}
		n.inputs = b.bind(p+".with", m["with"], env, ports)
		if n.session == "lead" {
			b.fn.taskEffects = true
			b.fn.leadInputs = n.inputs
		}
		for _, k := range keys(role.Bindings) {
			if e := n.inputs[k]; e == nil || strings.Join(e.path, ".") != role.Bindings[k] {
				b.fail(p+".with."+k, "outside agent context")
			}
		}
	case "action":
		b.fn.taskEffects = true
		if n.name == "ao.present" && (b.Registry.OutputOwner == "" || len(b.stack) != 1 || b.Registry.OutputOwner != b.Root || p != "$.steps.0.then.1") {
			b.fail(path, "only the Planning task wrapper may present a file")
		}
		a := b.Registry.Actions[n.name]
		if a.Version != 1 || a.Authority == "" || a.Admission == "" || a.RetryOwner == "" || a.Cancel == "" || a.Reconcile == "" || a.Event != "" && a.Event != b.event {
			b.fail(path, "unknown or unauthorised action "+n.name)
		}
		if a.Event != "" && (b.actions[n.name] || b.weight > 1) {
			b.fail(path, "duplicate event action")
		}
		if b.parallel && a.Resource != "" {
			b.fail(path, "parallel writer")
		}
		b.actions[n.name] = true
		n.resource = a.Resource
		n.steady = a.Exclusive
		n.final = a.Final
		n.inputs = b.bind(p+".with", m["with"], env, b.contracts.fields(path, a.Inputs, 0))
		if a.Event != "" {
			for _, k := range keys(n.inputs) {
				e := n.inputs[k]
				if e.typ.kind == b.Registry.Facts[a.Event].Result && !slices.Equal(e.path, []string{"event"}) {
					b.reject(p+".with."+k, "requires current event", "event", "", "")
				}
			}
		}
		for _, k := range keys(a.Producers) {
			e := n.inputs[k]
			if e == nil || len(e.path) == 0 || env[e.path[0]] == nil || env[e.path[0]].producer != a.Producers[k] {
				b.reject(p+".with."+k, "requires result from "+a.Producers[k], "producer", a.Producers[k], "")
			}
		}
		n.result = b.contracts.resolve(path, a.Result, 0)
	case "call":
		if b.stack[n.name] || len(b.stack) >= maxDepth || b.catalogue[n.name] == "" {
			reason := "missing_call"
			if b.stack[n.name] {
				reason = "recursive_call"
			} else if len(b.stack) >= maxDepth {
				reason = "call_depth"
			}
			b.reject(path, "recursive, missing or too deep call "+n.name, reason, "", "")
		}
		n.child = b.compile(n.name, b.weight, b.parallel, b.underWatch)
		b.fn.taskEffects = b.fn.taskEffects || n.child.taskEffects
		n.inputs = b.bind(p+".with", m["with"], env, n.child.inputs)
		b.checkInputGuarantees(p, n)
		n.result = record(n.child.outputs)
		if b.event == "ao.reviewTarget" {
			b.checkPanel(p, n, m)
		} else if _, ok := m["roster"]; ok {
			b.fail(p+".roster", "only review target calls have a roster")
		}
		if f, ok := m["forward"]; ok {
			n.forward = b.names(p+".forward", f)
			for _, k := range n.forward {
				if !n.child.emitted[k] || !b.fn.signals[k].same(n.child.signals[k]) {
					b.fail(p+".forward", "incompatible signal "+k)
				}
				b.fn.emitted[k] = true
			}
		}
	case "parallel":
		branches := b.array(path, value)
		if len(branches) > maxWidth || m["join"] != "all" {
			b.fail(path, "expected at most eight branches and join all")
		}
		b.parallel = true
		seen := map[string]bool{}
		for i, x := range branches {
			q := fmt.Sprintf("%s.%d", path, i)
			branch, _ := b.step(q, x, env)
			if branch.id == "" || seen[branch.id] || branch.result == nil {
				b.fail(q, "expected unique named result")
			}
			seen[branch.id] = true
			if n.result == nil {
				n.result = list(branch.result)
			} else if !n.result.elem.same(branch.result) {
				b.fail(q, "incompatible join type")
			}
			n.body = append(n.body, branch)
		}
	case "transform":
		n.inputs = b.bind(path, value, env, nil)
		n.result = record(n.inputs.shape())
		n.result.projections = n.inputs
	case "if":
		n.expr = b.expr(path, value, env)
		if !boolType.same(n.expr.typ) {
			b.reject(path, "expected Bool", "condition", "Bool", "")
		}
		b.conditional = true
		var left, right bool
		n.body, left = b.sequence(p+".then", m["then"], maps.Clone(env))
		if x, ok := m["else"]; ok {
			n.other, right = b.sequence(p+".else", x, maps.Clone(env))
		}
		return n, left && right
	case "human":
		if strings.TrimSpace(n.name) == "" {
			b.fail(path, "missing question")
		}
		n.inputs = b.bind(p+".with", m["with"], env, nil)
		n.choices = b.names(p+".choices", m["choices"])
		if x, ok := m["requireNotes"]; ok {
			n.notes = b.names(p+".requireNotes", x)
			for _, k := range n.notes {
				if !slices.Contains(n.choices, k) {
					b.reject(p+".requireNotes", "unknown choice "+k, "choice", "", "")
				}
			}
		}
		n.result = b.contracts.resolve(path, "Decision", 0)
	case "repeat":
		n.count, _ = value.(int)
		if n.count < 1 || n.count > maxRepeat {
			b.fail(path, "repeat outside 1..10")
		}
		b.weight *= n.count
		n.inputs = b.bind(p+".initial", m["initial"], env, nil)
		local := maps.Clone(env)
		local["state"] = record(n.inputs.shape())
		n.body, _ = b.sequence(p+".steps", m["steps"], local)
		n.next = b.bind(p+".next", m["next"], local, n.inputs.shape())
		if len(n.next) != len(n.inputs) {
			b.fail(p+".next", "incomplete state")
		}
	case "wait":
		b.fn.taskEffects = true
		n.result = b.contracts.resolve(path, b.fact(path, n.name).Result, 0)
	case "emit":
		n.expr = b.expr(p+".value", m["value"], env)
		if !b.fn.signals[n.name].same(n.expr.typ) {
			b.fail(path, "incompatible signal")
		}
		b.fn.emitted[n.name] = true
		for _, spec := range b.Registry.Facts {
			if spec.Barrier && spec.Result == n.expr.typ.kind {
				if b.Registry.Facts[b.event].Result != spec.Result || !slices.Equal(n.expr.path, []string{"event"}) {
					b.fail(path, "offer requires current registered evidence")
				}
				n.steady = true
			}
		}
	case "end":
		if b.event != "" {
			b.fail(path, "handler must return to listening")
		}
		if _, ok := value.(string); ok {
			if !slices.Contains([]string{"rejected", "insufficient", "exhausted"}, n.name) {
				b.fail(path, "invalid outcome")
			}
			text := func(key string, limit int) string {
				raw, present := m[key]
				if !present {
					return ""
				}
				v, _ := raw.(string)
				if strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > limit || strings.IndexFunc(v, func(r rune) bool {
					return unicode.IsControl(r) && r != '\n' && r != '\t'
				}) >= 0 {
					b.reject(p+"."+key, fmt.Sprintf("expected nonblank plain text up to %d characters", limit), "ending_text", fmt.Sprint(limit), "")
				}
				return v
			}
			n.ending = ExitEvidence{Workflow: b.owner, Outcome: n.name, Reason: text("reason", 500), Guidance: text("guidance", 1000)}
			if n.ending.Guidance != "" && n.ending.Reason == "" {
				b.reject(p+".reason", "provide a reason with guidance", "ending_reason", "", "")
			}
		} else {
			n.inputs = b.bind(path, value, env, b.fn.outputs)
			n.result = record(b.fn.outputs)
		}
		return n, true
	}
	return n, false
}
