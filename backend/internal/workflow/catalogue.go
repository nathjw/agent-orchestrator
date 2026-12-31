package workflow

import (
	"cmp"
	"embed"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"gopkg.in/yaml.v3"
)

//go:embed planning.yaml testdata/design.yaml testdata/specification.yaml testdata/panel.yaml testdata/research.yaml testdata/open-research.yaml testdata/replacement.yaml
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
type Definition struct {
	ReviewPanel      bool   `json:"reviewPanel,omitempty" description:"Automatic review uses workflow task agents with project worker permissions and configured memories."`
	Deliverable      string `json:"deliverable,omitempty"`
	NeedsDeliverable bool   `json:"needsDeliverable,omitempty"`

	templates       TemplateCatalogue
	Requirements    map[string]InputRequirement `json:"requirements,omitempty"`
	InspectionIssue string                      `json:"inspectionIssue,omitempty"`
	Family          *Family                     `json:"family,omitempty"`
	InitialDetails  *Details                    `json:"initialDetails,omitempty"`
	Ref             string                      `json:"ref"`
	Source          string                      `json:"source"`
	Document        string                      `json:"document,omitempty"`
	Revision        int64                       `json:"revision"`
	Published       bool                        `json:"published"`
	TaskType        string                      `json:"taskType,omitempty"`
}
type ReaderContract struct {
	Workflow string            `json:"workflow,omitempty"`
	Template string            `json:"template,omitempty"`
	Role     string            `json:"role"`
	Inputs   map[string]string `json:"inputs"`
	Returns  string            `json:"returns"`
	Output   string            `json:"output"`
}

// IssueOwner links a host setup issue to an agent without deriving identity from its message.
type IssueOwner struct {
	Reason   string `json:"reason,omitempty" enum:"model,account,availability"`
	Index    int    `json:"index"`
	Workflow string `json:"workflow"`
	Agent    string `json:"agent"`
}
type Preview struct {
	ReaderKey   string       `json:"readerKey,omitempty" description:"Checks the effective reader accounts, models and efforts on this published launch."`
	HumanSteps  []string     `json:"humanSteps,omitempty"`
	InputIssues []InputIssue `json:"inputIssues,omitempty"`

	IssueOwners       []IssueOwner              `json:"issueOwners,omitempty"`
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

var bundledExamples = sync.OnceValue(func() []Definition {
	out := []Definition{}
	for _, name := range []string{"specification", "research", "panel", "design", "open-research"} {
		source := template("testdata/" + name + ".yaml")
		d, _ := Import(source)
		def := Definition{Ref: d.Fields["id"].(string), Source: source, Document: d.Canonical()}
		switch name {
		case "research":
			def.InitialDetails = &Details{Name: "Document research", Description: "Analyse and compare files you attach"}
		case "open-research":
			def.InitialDetails = &Details{Name: "Open research", Description: "Investigate a question and find sources"}
		}
		out = append(out, def)
	}
	// Compile examples together so sample calls resolve just as published calls do.
	catalogue := Builtins()
	for _, d := range out {
		d.Published = true
		catalogue = append(catalogue, d)
	}
	for i, d := range out {
		v, err := InspectDefinition(d, catalogue, "")
		if err != nil {
			panic(err)
		}
		out[i].Deliverable, out[i].NeedsDeliverable = v.Definition.Deliverable, v.Definition.NeedsDeliverable
		out[i].TaskType, out[i].Requirements = v.Definition.TaskType, v.Definition.Requirements
		out[i].ReviewPanel = v.Definition.ReviewPanel
	}
	return out
})

func ExampleDefinitions() []Definition {
	out := slices.Clone(bundledExamples())
	for i, d := range out {
		out[i].Requirements = maps.Clone(d.Requirements)
		for k, r := range d.Requirements {
			if r.MinItems != nil {
				minimum := *r.MinItems
				r.MinItems = &minimum
				out[i].Requirements[k] = r
			}
		}
		if d.InitialDetails != nil {
			details := *d.InitialDetails
			out[i].InitialDetails = &details
		}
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
	r := ImplementationRegistry()
	r.BindLead(Role{Harness: "task", Model: "saved"})
	r.Opaque["Acceptance"] = nil
	r.Facts["ao.planAccepted"] = FactSpec{Version: 1, Result: "Acceptance", Subject: "task", Occurrence: "epoch", Admission: "accepted", Barrier: true}
	r.Actions["ao.present"] = Action{Version: 1, Inputs: Record{"file": "Artifact"}, Result: "Receipt", Authority: "planning", Admission: "task", Resource: "presentation", Cancel: "fence", RetryOwner: "service", Reconcile: "presentation"}
	return r
}

func (p Plan) Role(name string) Role { return p.snapshot.Registry.Roles[name] }
func (p Plan) Planning() bool {
	return p.root != nil && p.root.signals["planAccepted"] != nil && p.root.signals["planAccepted"].kind == "Acceptance"
}
func (p Plan) describe() Preview { return p.describeFor(true) }

// An agent may also be called outside the review handler. Exclude only
// inactive occurrences, never a local alias across the whole graph.
func (p Plan) describeFor(automatic bool) Preview {
	v := Preview{PanelWorkflow: p.panelOwner, PanelRoles: p.PanelRoles(), Digest: p.hash, Calls: keys(p.snapshot.Sources)}
	var paths map[*node]string
	seen := map[string]bool{}
	var walk func([]*node, int, bool)
	var visit func(*program, int, bool)
	visit = func(fn *program, n int, reactive bool) {
		walk(fn.steps, n, reactive)
		for _, h := range fn.handlers {
			v.Reactive = true
			if !automatic && h.event == "ao.reviewTarget" {
				continue
			}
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
					v.Assignments = append(v.Assignments, Assignment{Session: x.session, Path: paths[x], Workflow: x.workflow, Agent: x.name, Template: role.Template, Step: x.id, Prompt: x.prompt, With: x.with, Returns: x.returns})
				}
				v.UsesLead = v.UsesLead || role.Session == "lead"
				v.Bindings = append(v.Bindings, fmt.Sprintf("%s · %s · %s → %s", x.name, x.session, strings.Join(keys(x.inputs), ", "), role.Result))
				if role.TaskAgent() && !seen[key] {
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
			case "human":
				v.HumanSteps = append(v.HumanSteps, x.id)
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
func (p Plan) RequiredReaders(automatic bool) []Reader { return p.describeFor(automatic).Readers }
func (p Plan) Readers() []Reader                       { return p.describe().Readers }
func (p Plan) binding() string {
	if _, _, ok := p.root.taskPorts(); !ok {
		return ""
	}
	if _, err := p.ImplementationRoute(); err == nil && !p.Planning() {
		return "implementation"
	}
	if p.Planning() || p.root.deliverable != "" {
		return "planning"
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

// Only immutable callees participate.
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
	for _, d := range catalogue {
		if d.Published {
			sources[d.Ref] = d.Source
		}
	}
	if err := checkTemplateLinks(def, catalogue); err != nil {
		return Plan{}, err
	}
	sources[def.Ref] = def.Source
	first, err := Compile(def.Ref, sources, r)
	if err != nil {
		return Plan{}, err
	}
	if task != "" {
		if task == domain.TaskPlanning && first.root.needsDeliverable {
			return Plan{}, errors.New("$.deliverable: Choose the file to present")
		}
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
				r.OutputOwner = def.Ref
				inner.Fields["id"] = child
				sources[child] = inner.Canonical()
				port := first.root.deliverable
				prompt, files, _ := first.root.taskPorts()
				fields := inner.Fields["inputs"].(Record)
				wrapper.Fields["inputs"] = Record{prompt: fields[prompt], files: fields[files]}
				steps := wrapper.Fields["steps"].([]any)
				// Replace only the assignment body. Interactive and reopened
				// tasks still wait for completion without producing a new document.
				steps[0].(Record)["then"] = []any{
					Record{"id": "output", "call": child, "with": Record{prompt: "$in." + prompt, files: "$in." + files}},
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
	def.ReviewPanel = len(p.PanelRoles()) != 0
	def.Deliverable, def.NeedsDeliverable = p.root.deliverable, p.root.needsDeliverable
	def.Requirements = p.root.requirements
	def.InspectionIssue = ""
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
				return v, nil
			}
		}
		return Preview{}, errors.New("unknown base revision")
	}
	return v, nil
}

// LaunchCheck is advisory. No caller-supplied file state is carried over
// into resolution or stored with a selection.
type LaunchCheck struct {
	Task           domain.TaskType `json:"taskType"`
	Queued         bool            `json:"queued"`
	Merge          bool            `json:"autoMerge"`
	FileCount      int             `json:"fileCount" minimum:"0" maximum:"8"`
	PromptProvided bool            `json:"promptProvided"`
	Draft          bool            `json:"draft"`
}

type ReviewerSelection struct {
	Launch     *LaunchCheck            `json:"-"`
	AutoReview *bool                   `json:"autoReview,omitempty"`
	Worker     string                  `json:"worker,omitempty"`
	Reviewers  []domain.ReviewerConfig `json:"reviewers,omitempty"`
	Override   *domain.ReviewerConfig  `json:"-"`
}
type Selection struct {
	// ReviewedAutomation requires the paired direct launch to confirm the exact
	// active panel. Queue admission and older direct launches have separate rules.
	ReviewedAutomation                  bool
	ReaderKey                           string
	PanelKey                            string
	Publisher                           *domain.WorkflowPublisher
	Draft, Fork                         bool
	Assign                              bool
	Prompt                              string
	FileCount                           int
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
			if s.Assign && !s.Draft {
				if err := p.CheckAssignment(s.Prompt, s.FileCount); err != nil {
					return domain.WorkflowLaunch{}, err
				}
			}
			return domain.WorkflowLaunch{Graph: p.Snapshot(), Snapshot: p.Digest()}, nil
		}
	}
	return domain.WorkflowLaunch{}, fmt.Errorf("publish %s in this project first", s.Ref)
}

func (p Plan) WithAgents(agents map[string]TaskAgentSettings, publisher domain.WorkflowPublisher) (Plan, error) {
	r := p.snapshot.Registry
	r.Publisher = publisher
	r.Roles = maps.Clone(r.Roles)
	for name, id := range agents {
		role := r.Roles[name]
		if !role.TaskAgent() {
			return Plan{}, fmt.Errorf("unknown workflow agent binding")
		}
		role.Agent = &id
		r.Roles[name] = role
	}
	return compile(p.snapshot.Root, p.snapshot.Sources, r, true)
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
	Producers map[string]string `json:"producers,omitempty"`
	Event     string            `json:"event,omitempty"`
	Barrier   bool              `json:"barrier,omitempty"`
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Inputs    map[string]string `json:"inputs,omitempty"`
	Result    string            `json:"result"`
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
		out = append(out, NodeContract{Producers: r.Actions[name].Producers, Name: name, Kind: kind, Inputs: inputs, Result: result, Event: r.Actions[name].Event, Barrier: r.Facts[name].Barrier})
	}
	for _, name := range keys(r.Roles) {
		role := r.Roles[name]
		add(name, "agent", role.Result, role.Inputs)
	}
	for _, name := range keys(r.Actions) {
		if name == "ao.present" {
			continue
		}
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
		return Definition{Ref: ref, Source: doc.Canonical()}, nil
	}
	return Definition{}, errors.New("unknown published source")
}

// PresentationPort is set only for the synthetic Planning task wrapper.
// Compilation verifies its action against the child's output contract.
func (p Plan) PresentationPort() string {
	if p.snapshot.Registry.OutputOwner == "" {
		return ""
	}
	return p.root.steps[0].body[0].child.deliverable
}

// PresentationEvidence pairs the exact successful call result with the
// trusted action's receipt. A pending effect has no such receipt.
func (p Plan) PresentationEvidence(s RunState) (source, receipt string) {
	if port := p.PresentationPort(); port != "" && s.Plan == p.hash {
		outputs, _ := s.Results["$/0/then/0"].(Record)
		file, _ := outputs[port].(Ref)
		result, _ := s.Results["$/0/then/1"].(Ref)
		if file.Kind == "Artifact" && result.Kind == "Receipt" {
			return file.ID, result.ID
		}
	}
	return "", ""
}
