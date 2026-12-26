package workflow

import (
	"fmt"
	"slices"
	"strings"
)

// AgentKey is internal to the registry and host settings maps. The separator
// is illegal in both ID grammars.
func AgentKey(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "/" + name
}
func (v Reader) Key() string { return AgentKey(v.Workflow, v.Role) }
func (p Plan) EffectRole(e Effect) Role {
	if e.Workflow == "" && e.Name != "task.lead" {
		return Role{}
	}
	return p.Role(AgentKey(e.Workflow, e.Name))
}
func (p Plan) PanelAgentKey(name string) string { return AgentKey(p.panelOwner, name) }
func (p Plan) PanelRole(name string) Role {
	if p.panelOwner == "" || !slices.Contains(p.panel, name) {
		return Role{}
	}
	return p.Role(p.PanelAgentKey(name))
}

const agentFields = "harness model effort instructions inputs returns"

type Template struct {
	Ref         string `json:"ref"`
	Source      string `json:"source,omitempty"`
	Revision    int64  `json:"revision"`
	Generation  int64  `json:"generation"`
	Published   bool   `json:"published"`
	Archived    bool   `json:"archived"`
	Included    bool   `json:"included,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// Templates are a separate, trusted input. Never accept a resolver supplied
// by an editor, or make a template a callable program.
type TemplateCatalogue map[string]Template

func AttachTemplates(docs []Definition, templates TemplateCatalogue) {
	if len(templates) == 0 {
		templates = nil
	}
	for i := range docs {
		docs[i].templates = templates
	}
}
func PublishedTemplates(docs []Definition) TemplateCatalogue {
	if len(docs) == 0 {
		return nil
	}
	return docs[0].templates
}

func parseTemplate(source, ref string, base scope) (s *schemas, r Role, err error) {
	defer diagnose(&err)
	d, err := Import(source)
	if err != nil {
		return nil, r, err
	}
	d.closed("$", d.Fields, "apiVersion id name description types validate "+agentFields)
	if d.Fields["apiVersion"] != "ao/v1" {
		d.fail("$.apiVersion", "expected ao/v1")
	}
	if d.Fields["id"] != ref || !revisionPattern.MatchString(ref) {
		d.fail("$.id", "expected exact template revision "+ref)
	}
	for _, key := range []string{"name", "description"} {
		if v, ok := d.Fields[key]; ok {
			text, ok := v.(string)
			if !ok || strings.ContainsRune(text, 0) || len(text) > 1024 {
				d.fail("$."+key, "expected bounded text")
			}
		}
	}
	if len(d.Canonical()) > maxBytes {
		d.fail("$", "canonical source too large")
	}
	s = d.types(base)
	for _, name := range keys(s.defs) {
		if !modelSafe(s.known[name]) {
			s.fail("$.types."+name, "use data and Artifact references only")
		}
	}
	r = readAgent(s, "$", d.Fields)
	return
}

func (c *compiler) declareAgents(s *schemas, id string) {
	if c.Registry.Roles == nil {
		c.Registry.Roles = map[string]Role{}
	}
	declarations := s.object("$.agents", s.Fields["agents"])
	if len(declarations) > maxNodes {
		s.fail("$.agents", "too many agent declarations")
	}
	for _, name := range keys(declarations) {
		path := "$.agents." + name
		m := s.object(path, declarations[name])
		var r Role
		if v, link := m["template"]; link {
			s.closed(path, m, "template")
			ref, _ := v.(string)
			if !revisionPattern.MatchString(ref) {
				s.fail(path+".template", "choose an exact published template such as team.impact@2")
			}
			r = c.link(s, path+".template", ref)
		} else {
			s.closed(path, m, agentFields)
			r = readAgent(s, path, m)
		}
		// Structural aliases share the host review constraint. A local
		// record name or a step's session policy cannot opt out of it.
		r.review = r.output.same(c.contracts.known["ReviewResult"])
		r.reviewPR = r.review && r.ports["pr"].accepts(c.contracts.known["PullRequest"])
		r.Owner = id
		key := AgentKey(id, name)
		r.Agent = c.Registry.Roles[key].Agent
		c.Registry.Roles[key] = r
	}
}

// Resolve each reachable revision once, even across repeated calls. Copy
// the result before adding the workflow owner or an approved host account.
func (c *compiler) link(s *schemas, path, ref string) Role {
	if r, ok := c.resolved[ref]; ok {
		return r
	}
	if len(c.resolved) >= maxNodes {
		s.fail(path, "too many template dependencies")
	}
	source := c.templates[ref]
	if source == "" {
		s.reject(path, "publish or restore "+ref+" in this project, or link an available version", "missing_template", "", "")
	}
	schema, r, err := parseTemplate(source, ref, c.base)
	if err != nil {
		s.fail(path, ref+": "+err.Error())
	}
	if c.Registry.Templates == nil {
		c.Registry.Templates = map[string]string{}
	}
	c.Registry.Templates[ref] = schema.Canonical()
	r.Template = ref
	r.templateName, _ = schema.Fields["name"].(string)
	c.resolved[ref] = r
	return r
}

// Extract just the transitive type and predicate closure. Never include
// invocation data, task policy or selected host accounts in a copy.
func agentClosure(s *schemas, r Role) (Record, Record) {
	types, rules := Record{}, Record{}
	var visit func(any)
	visit = func(raw any) {
		name, _ := raw.(string)
		name = strings.TrimRight(name, "?[]")
		if s.defs[name] == nil || types[name] != nil {
			return
		}
		types[name] = s.defs[name]
		if rule := s.rules[name]; rule != nil {
			rules[name] = rule
		}
		for _, field := range s.defs[name].(Record) {
			visit(field)
		}
	}
	visit(r.Result)
	for _, field := range r.Inputs {
		visit(field)
	}
	return types, rules
}

type AgentDefinition struct {
	Harness      string `json:"harness"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Instructions string `json:"instructions"`
	Inputs       Record `json:"inputs"`
	Returns      string `json:"returns"`
}

type AgentCopy struct {
	Definition AgentDefinition `json:"definition"`
	Types      Record          `json:"types,omitempty"`
	Validate   Record          `json:"validate,omitempty"`
	Add        []string        `json:"add,omitempty"`
	Reuse      []string        `json:"reuse,omitempty"`
	Conflict   []string        `json:"conflict,omitempty"`
}

func (a AgentCopy) Source(ref string) string {
	return canonical(struct {
		AgentDefinition
		ID       string `json:"id"`
		Version  string `json:"apiVersion"`
		Types    Record `json:"types,omitempty"`
		Validate Record `json:"validate,omitempty"`
	}{a.Definition, ref, "ao/v1", a.Types, a.Validate})
}

// Independent can also be called on a draft with incomplete steps.
func Independent(source, name, ref string, templates TemplateCatalogue) (copy AgentCopy, err error) {
	defer diagnose(&err)
	d, err := Import(source)
	if err != nil {
		return copy, err
	}
	base, _ := projectRegistry().schemas()
	local := d.types(base)
	var r Role
	s := local
	if ref == "" {
		path := "$.agents." + name
		m := d.object(path, d.object("$.agents", d.Fields["agents"])[name])
		if m["template"] != nil {
			d.closed(path, m, "template")
			ref, _ = m["template"].(string)
			if ref == "" {
				d.fail(path, "expected exact template")
			}
		} else {
			d.closed(path, m, agentFields)
			r = readAgent(s, path, m)
		}
	}
	if ref != "" {
		t := templates[ref]
		if !t.Published {
			return copy, fmt.Errorf("publish %s in this project first", ref)
		}
		s, r, err = parseTemplate(t.Source, ref, base)
		if err != nil {
			return copy, err
		}
	}
	return agentCopy(s, r, local.known), nil
}
func agentCopy(s *schemas, r Role, local scope) (copy AgentCopy) {
	copy.Types, copy.Validate = agentClosure(s, r)
	copy.Definition = AgentDefinition{Harness: r.Harness, Model: r.Model, Effort: r.Effort, Instructions: r.Instructions, Inputs: r.Inputs, Returns: r.Result}
	for _, k := range keys(copy.Types) {
		switch {
		case local[k] == nil:
			copy.Add = append(copy.Add, k)
		case local[k].same(s.known[k]):
			copy.Reuse = append(copy.Reuse, k)
		default:
			copy.Conflict = append(copy.Conflict, k)
		}
	}
	return
}

func (p Plan) PanelMember(e Effect) bool {
	loc := p.Location(e.Path)
	if e.Workflow != p.panelOwner || !e.TaskAgent() || loc.Event != "ao.reviewTarget" || loc.Branch == "" || loc.Occurrence == "" {
		return false
	}
	for i, name := range p.panel {
		if name == e.Name && i < len(loc.Members) && loc.Members[i] == loc.Branch {
			return true
		}
	}
	return false
}

type Assignment struct {
	Session  string `json:"session"`
	With     Record `json:"with"`
	Returns  string `json:"returns"`
	Path     string `json:"path"`
	Workflow string `json:"workflow"`
	Agent    string `json:"agent"`
	Template string `json:"template,omitempty"`
	Step     string `json:"step"`
	Prompt   string `json:"prompt"`
}

func agentContext(name, step string) {
	if v := recover(); v != nil {
		if d, ok := v.(Diagnostic); ok {
			d.Agent, d.Step = name, step
			d.Problem = fmt.Sprintf("agent %s, step %s: %s", name, step, d.Problem)
			panic(d)
		}
		panic(v)
	}
}
func checkTemplateLinks(def Definition, docs []Definition) error {
	doc, err := Import(def.Source)
	if err != nil {
		return err
	}
	if doc.Fields["agents"] == nil {
		return nil
	}

	var original Record
	for _, saved := range docs {
		if saved.Ref == def.Ref && saved.Published {
			prior, _ := Import(saved.Source)
			original, _ = prior.Fields["agents"].(Record)
			break
		}
	}
	agents, _ := doc.Fields["agents"].(Record)
	for _, name := range keys(agents) {
		link, _ := agents[name].(Record)
		ref, _ := link["template"].(string)
		if PublishedTemplates(docs)[ref].Archived && canonical(original[name]) != canonical(link) {
			return Diagnostic{Document: def.Ref, Path: "$.agents." + name + ".template", Problem: "restore archived " + ref + " or choose an available version"}
		}
	}
	return nil
}
