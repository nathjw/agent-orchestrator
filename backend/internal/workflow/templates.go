package workflow

import (
	"embed"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// The bundled catalogue is populated separately from the project library.
// Included IDs live exclusively in the ao. namespace.
//
//go:embed templates/*.yaml
var included embed.FS

var bundled = sync.OnceValue(func() []Template {
	files, err := included.ReadDir("templates")
	if err != nil {
		panic(err)
	}
	seen := map[string]bool{}
	var out []Template
	for _, f := range files {
		data, err := included.ReadFile("templates/" + f.Name())
		if err != nil {
			panic(err)
		}
		doc, err := Import(string(data))
		if err != nil {
			panic(err)
		}
		ref, _ := doc.Fields["id"].(string)
		if !strings.HasPrefix(ref, "ao.") || seen[ref] {
			panic("invalid or duplicate included template: " + ref)
		}
		seen[ref] = true
		v, err := PreviewTemplate(ref, string(data))
		if err != nil {
			panic(err)
		}
		t := *v.Template
		t.Included, t.Published, t.Source = true, true, string(data)
		out = append(out, t)
	}
	return out
})

func IncludedTemplates() []Template { return slices.Clone(bundled()) }

type TemplateRequest struct {
	Operation       string `json:"operation" enum:"list,get,validate,preview,draft,publish,duplicate,extract,independent,discard,archive,restore,uses,deletePermanently"`
	Ref             string `json:"ref,omitempty"`
	Revision        int64  `json:"revision,omitempty"`
	Generation      int64  `json:"generation,omitempty"`
	Source          string `json:"source,omitempty"`
	Base            string `json:"base,omitempty"`
	Agent           string `json:"agent,omitempty"`
	IncludeArchived bool   `json:"includeArchived,omitempty"`
}

type TemplateResponse struct {
	Effective *Reader       `json:"effective,omitempty"`
	Issues    []string      `json:"issues,omitempty"`
	Templates []Template    `json:"templates,omitempty"`
	Template  *Template     `json:"template,omitempty"`
	Copy      *AgentCopy    `json:"copy,omitempty"`
	Uses      []TemplateUse `json:"uses,omitempty"`
	Uncertain []string      `json:"uncertain,omitempty"`
}

type TemplateUse struct {
	Template  string `json:"template"`
	Workflow  string `json:"workflow"`
	Published bool   `json:"published"`
	Agent     string `json:"agent"`
	Step      string `json:"step,omitempty"`
	Path      string `json:"path,omitempty"`
}

func PreviewTemplate(ref, source string) (TemplateResponse, error) {
	base, _ := projectRegistry().schemas()
	s, r, err := parseTemplate(source, ref, base)
	if err != nil {
		return TemplateResponse{}, err
	}
	t := Template{Ref: ref, Source: s.Canonical()}
	t.Name, _ = s.Fields["name"].(string)
	t.Description, _ = s.Fields["description"].(string)
	copy := agentCopy(s, r, nil)
	return TemplateResponse{Template: &t, Copy: &copy}, nil
}

func DuplicateTemplate(t Template, ref string) (string, error) {
	doc, err := Import(t.Source)
	if err != nil {
		return "", err
	}
	doc.Fields["id"] = ref
	return doc.Canonical(), nil
}

// Read only executable step positions. Keep the declaration even when
// currently unused, and retain repeated invocations and malformed drafts.
func DirectTemplates(d Definition) (uses []TemplateUse, err error) {
	doc, err := Import(d.Source)
	if err != nil {
		return nil, err
	}
	if doc.Fields["agents"] == nil {
		return nil, nil
	}
	agents, ok := doc.Fields["agents"].(Record)
	if !ok {
		return nil, fmt.Errorf("invalid agents")
	}
	links := map[string]string{}
	seen := map[string]bool{}
	for _, name := range keys(agents) {
		m, ok := agents[name].(Record)
		if !ok {
			err = fmt.Errorf("invalid agent %s", name)
			continue
		}
		if value, ok := m["template"]; ok {
			ref, _ := value.(string)
			if !revisionPattern.MatchString(ref) || len(m) != 1 {
				err = fmt.Errorf("invalid template for %s", name)
			}
			links[name] = ref
		}
	}
	var visit func(Record, string)
	visit = func(node Record, path string) {
		if raw, ok := node["agent"]; ok {
			name, _ := raw.(string)
			if ref, ok := links[name]; ok {
				step, _ := node["id"].(string)
				uses = append(uses, TemplateUse{ref, d.Ref, d.Published, name, step, path})
				seen[name] = true
			}
		}
		for _, key := range []string{"steps", "watch", "parallel", "then", "else"} {
			if raw, ok := node[key]; ok {
				a, ok := raw.([]any)
				if !ok {
					err = fmt.Errorf("invalid %s", key)
				}
				for i, v := range a {
					m, ok := v.(Record)
					if !ok {
						err = fmt.Errorf("invalid step")
						continue
					}
					visit(m, fmt.Sprintf("%s.%s.%d", path, key, i))
				}
			}
		}
	}
	visit(doc.Fields, "$")
	for _, name := range keys(links) {
		if !seen[name] {
			uses = append(uses, TemplateUse{links[name], d.Ref, d.Published, name, "", ""})
		}
	}
	return
}

func (p Plan) ReferencesTemplate(family string) bool {
	for ref := range p.snapshot.Registry.Templates {
		if FamilyID(ref) == family {
			return true
		}
	}
	return false
}

func TemplateSummaries(templates TemplateCatalogue, includeArchived bool) []Template {
	var out []Template
	for _, ref := range keys(templates) {
		t := templates[ref]
		if t.Archived && !includeArchived {
			continue
		}
		if d, err := Import(t.Source); err == nil {
			t.Name, _ = d.Fields["name"].(string)
			t.Description, _ = d.Fields["description"].(string)
		}
		t.Source = ""
		out = append(out, t)
	}
	return out
}

func TemplateError(ref string) error {
	return Diagnostic{Document: ref, Path: "$.id", Problem: "choose an available exact template version in this project"}
}
