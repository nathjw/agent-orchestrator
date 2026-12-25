package workflow

import (
	"cmp"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"gopkg.in/yaml.v3"
)

//go:embed planning.yaml testdata/design.yaml testdata/specification.yaml testdata/panel.yaml testdata/research.yaml testdata/replacement.yaml
var examples embed.FS

type Reader struct {
	Account      string `json:"account,omitempty"`
	Workflow     string `json:"workflow,omitempty"`
	Template     string `json:"template,omitempty"`
	Role         string `json:"role"`
	Harness      string `json:"harness"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Instructions string `json:"instructions"`
}
type Preset struct {
	Role         string `json:"role"`
	Harness      string `json:"harness"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Instructions string `json:"instructions"`
}
type Definition struct {
	templates      TemplateCatalogue
	Family         *Family  `json:"family,omitempty"`
	InitialDetails *Details `json:"initialDetails,omitempty"`
	Ref            string   `json:"ref"`
	Source         string   `json:"source"`
	Document       string   `json:"document,omitempty"`
	Revision       int64    `json:"revision"`
	Published      bool     `json:"published"`
	TaskType       string   `json:"taskType,omitempty"`
	Presets        []Preset `json:"presets,omitempty"`
}
type ReaderContract struct {
	Workflow string            `json:"workflow,omitempty"`
	Template string            `json:"template,omitempty"`
	Role     string            `json:"role"`
	Inputs   map[string]string `json:"inputs"`
	Returns  string            `json:"returns"`
	Output   string            `json:"output"`
}
type Preview struct {
	PanelWorkflow     string                    `json:"panelWorkflow,omitempty"`
	Assignments       []Assignment              `json:"assignments,omitempty"`
	Panel             *PanelSetup               `json:"panel,omitempty"`
	UsesLead          bool                      `json:"usesLead,omitempty"`
	WorkflowPublisher *domain.WorkflowPublisher `json:"workflowPublisher,omitempty"`

	Delivery        []string         `json:"delivery,omitempty"`
	Issues          []string         `json:"issues,omitempty"`
	ReaderContracts []ReaderContract `json:"readerContracts,omitempty"`
	PanelRoles      []string         `json:"panelRoles,omitempty"`
	Definition      Definition       `json:"definition"`
	Digest          string           `json:"digest,omitempty"`
	Calls           []string         `json:"calls,omitempty"`
	Actions         []string         `json:"actions,omitempty"`
	Bindings        []string         `json:"bindings,omitempty"`
	Readers         []Reader         `json:"readers,omitempty"`
	Changes         []string         `json:"changes,omitempty"`
	MaxTurns        int              `json:"maxTurns"`
	Width           int              `json:"width"`
	Reactive        bool             `json:"reactive"`
}

func template(path string) string {
	b, err := examples.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func ExampleDefinitions() []Definition {
	out := []Definition{}
	for _, name := range []string{"specification", "research", "panel", "design"} {
		source := template("testdata/" + name + ".yaml")
		d, _ := Import(source)
		out = append(out, Definition{Ref: d.Fields["id"].(string), Source: source, Document: d.Canonical()})
	}
	return out
}
func ReviewReplacement() string {
	d, _ := Import(template("testdata/replacement.yaml"))
	return d.Canonical()
}
func Builtins() []Definition {
	return []Definition{{Ref: domain.ImplementationWorkflow, Published: true, Source: Implementation, TaskType: "implementation"}, {Ref: domain.PlanningWorkflow, Published: true, Source: template("planning.yaml"), TaskType: "planning"}}
}

func projectRegistry() Registry {
	r := roleContracts("deepseek-harness", "default")
	r.Opaque["Acceptance"] = nil
	r.Facts["ao.planAccepted"] = FactSpec{Version: 1, Result: "Acceptance", Subject: "task", Occurrence: "epoch", Admission: "accepted", Barrier: true}
	r.Actions["ao.present"] = Action{Version: 1, Inputs: Record{"file": "Artifact"}, Result: "Receipt", Authority: "planning", Admission: "task", Resource: "presentation", Cancel: "fence", RetryOwner: "service", Reconcile: "presentation"}
	return r
}

func Presets() []Preset {
	r := projectRegistry()
	var out []Preset
	for _, name := range keys(r.Roles) {
		v := r.Roles[name]
		if v.Session == "fresh" {
			out = append(out, Preset{Role: name, Harness: v.Harness, Model: v.Model, Effort: v.Effort, Instructions: v.Instructions})
		}
	}
	return out
}
func (p Plan) Role(name string) Role { return p.snapshot.Registry.Roles[name] }
func (p Plan) Planning() bool {
	return p.root != nil && p.root.signals["planAccepted"] != nil && p.root.signals["planAccepted"].kind == "Acceptance"
}
func (p Plan) describe() Preview {
	v := Preview{PanelWorkflow: p.panelOwner, PanelRoles: p.PanelRoles(), Digest: p.hash, Calls: keys(p.snapshot.Sources)}
	var paths map[*node]string
	seen := map[string]bool{}
	var walk func([]*node, int, bool)
	var visit func(*program, int, bool)
	visit = func(fn *program, n int, reactive bool) {
		walk(fn.steps, n, reactive)
		for _, h := range fn.handlers {
			v.Reactive = true
			walk(h.steps, 1, true)
		}
	}
	walk = func(nodes []*node, n int, reactive bool) {
		for _, x := range nodes {
			switch x.kind {
			case "call":
				visit(x.child, n, reactive)
			case "parallel":
				v.Width = max(v.Width, len(x.body))
			case "agent":
				if !reactive {
					v.MaxTurns += n
				}
				key := AgentKey(x.workflow, x.name)
				role := p.Role(key)
				if x.workflow != "" {
					if paths == nil {
						paths = map[*node]string{}
						p.topology(paths)
					}
					v.Assignments = append(v.Assignments, Assignment{Path: paths[x], Workflow: x.workflow, Agent: x.name, Template: role.Template, Step: x.id, Prompt: x.prompt, With: x.with, Returns: x.returns})
				}
				v.UsesLead = v.UsesLead || role.Session == "lead"
				v.Bindings = append(v.Bindings, fmt.Sprintf("%s · %s · %s → %s", x.name, role.Session, strings.Join(keys(x.inputs), ", "), role.Result))
				if role.Session == "fresh" && !seen[key] {
					v.Readers = append(v.Readers, Reader{Workflow: x.workflow, Template: role.Template, Role: x.name, Harness: role.Harness, Model: role.Model, Effort: role.Effort, Instructions: role.Instructions})
					ports := map[string]string{}
					for k, t := range role.Inputs {
						if name, ok := t.(string); ok {
							ports[k] = name
						} else {
							ports[k] = canonical(t)
						}
					}
					v.ReaderContracts = append(v.ReaderContracts, ReaderContract{Workflow: x.workflow, Template: role.Template, Role: x.name, Inputs: ports, Returns: role.Result, Output: role.OutputContract()})
					seen[key] = true
				}
			case "action":
				v.Actions = append(v.Actions, x.name)
			}
			walk(x.body, n*max(x.count, 1), reactive)
			walk(x.other, n, reactive)
		}
	}
	visit(p.root, 1, false)
	return v
}
func (p Plan) Readers() []Reader { return p.describe().Readers }
func (p Plan) binding() string {
	if _, err := Start(p, "preview", Record{"prompt": "brief", "files": []any{}}, Record{"assign": true}, 0); err != nil {
		return ""
	}
	if _, err := p.ImplementationRoute(); err == nil && !p.Planning() {
		return "implementation"
	}
	if p.Planning() {
		return "planning"
	}
	for _, t := range p.root.outputs {
		if t.kind == "Artifact" && !t.optional {
			return "planning"
		}
	}
	return ""
}

func (r *Registry) requireQueueDelivery(task domain.TaskType, merge bool) {
	if task == domain.TaskPlanning {
		r.RequiredSignal, r.RequiredType = "planAccepted", "Acceptance"
	} else if merge {
		r.RequiredSignal, r.RequiredType, r.RequiredAction = "merged", "MergeProof", "ao.merge"
	} else {
		r.RequiredSignal, r.RequiredType = "ready", "ReadyProof"
	}
}

// Only immutable callees participate. Bind presets at their declaring
// document and reject incompatible settings for the same role.
func build(def Definition, catalogue []Definition, lead Role, queued, merge bool, task domain.TaskType) (Plan, error) {
	r := projectRegistry()
	lead.Bindings = map[string]string{"brief": "in.prompt", "files": "in.files"}
	r.BindLead(lead)
	r.Templates = map[string]string{}
	for ref, t := range PublishedTemplates(catalogue) {
		if t.Published {
			r.Templates[ref] = t.Source
		}
	}
	sources := map[string]string{}
	docs := map[string]Definition{}
	for _, d := range catalogue {
		if d.Published {
			docs[d.Ref] = d
			sources[d.Ref] = d.Source
		}
	}
	if err := checkTemplateLinks(def, catalogue); err != nil {
		return Plan{}, err
	}
	sources[def.Ref] = def.Source
	docs[def.Ref] = def
	first, err := Compile(def.Ref, sources, r)
	if err != nil {
		return Plan{}, err
	}
	// A caller cannot change an already published callee's role by
	// overriding the same name locally. Account for implicit defaults too.
	declarations := map[string]map[string]bool{}
	var visit func(string, *program)
	visit = func(id string, fn *program) {
		if declarations[id] != nil {
			return
		}
		declarations[id] = map[string]bool{}
		var walk func([]*node)
		walk = func(nodes []*node) {
			for _, n := range nodes {
				if n.child != nil {
					visit(n.name, n.child)
				}
				if n.session == "fresh" && n.workflow == "" {
					declarations[id][n.name] = true
				}
				walk(n.body)
				walk(n.other)
			}
		}
		walk(fn.steps)
		for _, h := range fn.handlers {
			walk(h.steps)
		}
	}
	visit(def.Ref, first.root)
	used := map[string]Preset{}
	for _, id := range keys(first.snapshot.Sources) {
		overrides := map[string]Preset{}
		for _, p := range docs[id].Presets {
			if !declarations[id][p.Role] || overrides[p.Role].Role != "" {
				return Plan{}, fmt.Errorf("%s: choose one preset per local reader, got %s", id, p.Role)
			}
			overrides[p.Role] = p
		}
		for _, name := range keys(declarations[id]) {
			v := first.Role(name)
			if v.Owner != "" {
				if _, ok := overrides[name]; ok {
					return Plan{}, fmt.Errorf("%s: edit roles.%s directly, remove preset override", id, name)
				}
				continue
			}
			p, ok := overrides[name]
			if !ok {
				p = Preset{Role: name, Harness: v.Harness, Model: v.Model, Effort: v.Effort, Instructions: v.Instructions}
			}
			role := r.Roles[p.Role]
			if role.Session != "fresh" || !domain.AgentHarness(p.Harness).IsKnown() || strings.TrimSpace(p.Model) == "" || strings.TrimSpace(p.Effort) == "" || strings.TrimSpace(p.Instructions) == "" || len(p.Instructions) > 8192 {
				return Plan{}, fmt.Errorf("unsupported task agent %q", p.Role)
			}
			if old, ok := used[p.Role]; ok && old != p {
				return Plan{}, fmt.Errorf("conflicting settings for %s", p.Role)
			}
			used[p.Role] = p
			role.Harness, role.Model, role.Effort, role.Instructions = p.Harness, p.Model, p.Effort, p.Instructions
			r.Roles[p.Role] = role
		}
	}
	if task != "" {
		if string(task) != first.binding() {
			return Plan{}, errors.New("workflow is callable only or incompatible with task type")
		}
		if task == domain.TaskPlanning {
			if !first.Planning() {
				// Wrap finite outputs only at root. A nested call returns immediately.
				wrapper, _ := Import(template("planning.yaml"))
				wrapper.Fields["id"] = def.Ref
				child := "ao.output@1"
				inner, _ := Import(def.Source)
				if inner.Fields["agents"] != nil {
					r.OutputOwner = def.Ref
				}
				inner.Fields["id"] = child
				sources[child] = inner.Canonical()
				var port string
				for _, k := range keys(first.root.outputs) {
					if t := first.root.outputs[k]; t.kind == "Artifact" && !t.optional {
						port = k
						break
					}
				}
				steps := wrapper.Fields["steps"].([]any)
				// Replace only the assignment body. Interactive and reopened
				// tasks still wait for completion without producing a new document.
				steps[0].(Record)["then"] = []any{
					Record{"id": "output", "call": child, "with": Record{"prompt": "$in.prompt", "files": "$in.files"}},
					Record{"action": "ao.present", "with": Record{"file": "$output." + port}},
				}
				sources[def.Ref] = wrapper.Canonical()
			}
		}
		if queued {
			r.requireQueueDelivery(task, merge)
		}
	}
	p, err := Compile(def.Ref, sources, r)
	if err != nil {
		return Plan{}, err
	}
	if task == domain.TaskPlanning {
		for _, a := range p.describe().Actions {
			if a != "ao.present" {
				return Plan{}, fmt.Errorf("Planning cannot execute %s", a)
			}
		}
	} else if task == domain.TaskImplementation && slices.Contains(p.describe().Actions, "ao.present") {
		return Plan{}, errors.New("presentation requires Planning")
	}
	return p, nil
}

func InspectDefinition(def Definition, catalogue []Definition, base string) (Preview, error) {
	return InspectWithChecks(def, catalogue, base, nil)
}

func InspectWithChecks(def Definition, catalogue []Definition, base string, check func(Plan) error) (Preview, error) {
	d, err := Import(def.Source)
	if err != nil {
		return Preview{}, err
	}
	if def.Ref == "" {
		def.Ref, _ = d.Fields["id"].(string)
	}
	p, err := build(def, catalogue, Role{Harness: "task", Model: "saved"}, false, false, "")
	if err != nil {
		return Preview{}, err
	}
	v := p.describe()
	if check != nil {
		if err := check(p); err != nil {
			v.Issues = append(v.Issues, err.Error())
		}
	}
	def.Document = d.Canonical()
	b, err := yaml.Marshal(d.Fields)
	if err != nil {
		return Preview{}, err
	}
	def.Source = string(b)
	def.TaskType = p.binding()
	v.Definition = def
	if base != "" {
		for _, old := range catalogue {
			if old.Ref == base {
				original, err := Import(old.Source)
				if err != nil {
					return Preview{}, err
				}
				both := maps.Clone(original.Fields)
				maps.Copy(both, d.Fields)
				for _, k := range keys(both) {
					if canonical(original.Fields[k]) != canonical(d.Fields[k]) {
						v.Changes = append(v.Changes, k)
					}
				}
				if canonical(old.Presets) != canonical(def.Presets) {
					v.Changes = append(v.Changes, "presets")
				}
				return v, nil
			}
		}
		return Preview{}, errors.New("unknown base revision")
	}
	return v, nil
}

type ReviewerSelection struct {
	AutoReview *bool                   `json:"autoReview,omitempty"`
	Worker     string                  `json:"worker,omitempty"`
	Reviewers  []domain.ReviewerConfig `json:"reviewers,omitempty"`
	Override   *domain.ReviewerConfig  `json:"-"`
}
type Selection struct {
	PanelKey                            string
	Publisher                           *domain.WorkflowPublisher
	Draft, Fork                         bool
	Review                              *ReviewerSelection
	Ref                                 string
	Task                                domain.TaskType
	Harness, Model, Effort, Permissions string
	Queued, Merge                       bool
}

func (s Selection) Resolve(docs []Definition) (domain.WorkflowLaunch, error) {
	if err := s.Task.ValidateWorkflow(s.Ref); err != nil {
		return domain.WorkflowLaunch{}, err
	}
	for _, d := range docs {
		if d.Published && d.Ref == s.Ref {
			lead := Role{Harness: s.Harness, Model: cmp.Or(s.Model, "default"), Effort: cmp.Or(s.Effort, "default"), Instructions: "saved task instructions / " + s.Permissions}
			p, err := build(d, docs, lead, s.Queued, s.Merge, s.Task.WithDefault())
			if err != nil {
				return domain.WorkflowLaunch{}, err
			}
			return domain.WorkflowLaunch{Graph: p.Snapshot(), Snapshot: p.Digest()}, nil
		}
	}
	return domain.WorkflowLaunch{}, fmt.Errorf("publish %s in this project first", s.Ref)
}
func (d Definition) EncodePresets() string { b, _ := json.Marshal(d.Presets); return string(b) }

func (p Plan) WithAgents(agents map[string]TaskAgentSettings, publisher domain.WorkflowPublisher) (Plan, error) {
	r := p.snapshot.Registry
	r.Publisher = publisher
	r.Roles = maps.Clone(r.Roles)
	for name, id := range agents {
		role := r.Roles[name]
		if role.Session != "fresh" {
			return Plan{}, fmt.Errorf("unknown workflow agent binding")
		}
		role.Agent = &id
		r.Roles[name] = role
	}
	return Compile(p.snapshot.Root, p.snapshot.Sources, r)
}
func (p Plan) Publisher() domain.WorkflowPublisher { return p.snapshot.Registry.Publisher }

// Preparation returns only settled ancestor results before a monitoring
// call. Never carry previous-cycle handlers, receipts or delivery proofs.
func (p Plan) Preparation(previous RunState) (Record, error) {
	results := Record{}
	if previous.Plan != p.hash {
		return nil, errors.New("incompatible monitoring snapshot")
	}
	for i, n := range p.root.steps {
		if n.child == nil {
			continue
		}
		monitor := Plan{root: n.child}
		if _, err := monitor.ImplementationRoute(); err != nil {
			continue
		}
		for j := 0; j < i; j++ {
			path := fmt.Sprintf("$/%d", j)
			value, ok := previous.Results[path]
			if !ok || len(previous.WaitSubjects[path]) > 0 {
				return nil, fmt.Errorf("missing settled preparation at %s", path)
			}
			results[path] = value
		}
		break
	}
	return results, nil
}

// NodeContract supplies the editor's input picker from the same trusted
// registry that checks the saved expression at compile time.
type NodeContract struct {
	Event   string            `json:"event,omitempty"`
	Barrier bool              `json:"barrier,omitempty"`
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Inputs  map[string]string `json:"inputs,omitempty"`
	Result  string            `json:"result"`
}

// RecordContracts exposes ordinary field types for editor projections.
func RecordContracts() map[string]map[string]string {
	records := map[string]map[string]string{}
	for name, raw := range projectRegistry().Types {
		fields, ok := raw.(Record)
		if !ok {
			continue
		}
		ports := map[string]string{}
		for k, v := range fields {
			if t, ok := v.(string); ok {
				ports[k] = t
			} else {
				ports[k] = canonical(v)
			}
		}
		records[name] = ports
	}
	return records
}

func Contracts() []NodeContract {
	r := projectRegistry()
	var out []NodeContract
	add := func(name, kind, result string, ports Record) {
		inputs := map[string]string{}
		for k, t := range ports {
			inputs[k] = fmt.Sprint(t)
		}
		out = append(out, NodeContract{Name: name, Kind: kind, Inputs: inputs, Result: result, Event: r.Actions[name].Event, Barrier: r.Facts[name].Barrier})
	}
	for _, name := range keys(r.Roles) {
		role := r.Roles[name]
		add(name, "agent", role.Result, role.Inputs)
	}
	for _, name := range keys(r.Actions) {
		a := r.Actions[name]
		add(name, "action", a.Result, a.Inputs)
	}
	for _, name := range keys(r.Facts) {
		add(name, "event", r.Facts[name].Result, nil)
	}
	return out
}

// CopyDefinition only carries authorable data to a fresh, unpublished ref.
func CopyDefinition(docs []Definition, base, ref string) (Definition, error) {
	for _, src := range docs {
		if src.Ref != base || !src.Published {
			continue
		}
		doc, err := Import(src.Source)
		if err != nil {
			return Definition{}, err
		}
		doc.Fields["id"] = ref
		return Definition{Ref: ref, Source: doc.Canonical(), Presets: slices.Clone(src.Presets)}, nil
	}
	return Definition{}, errors.New("unknown published source")
}
