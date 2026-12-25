package workflow

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Details holds the editable name and description shared by all project versions.
type Details struct {
	Name        string `json:"name" minLength:"1" maxLength:"90"`
	Description string `json:"description" maxLength:"300"`
}

// Validate checks display text in Unicode code points.
func (d Details) Validate() error {
	if strings.TrimSpace(d.Name) == "" || utf8.RuneCountInString(d.Name) > 90 || utf8.RuneCountInString(d.Description) > 300 || strings.ContainsAny(d.Name, "\x00\r\n") || strings.ContainsRune(d.Description, 0) {
		return errors.New("enter a name of 1–90 characters and a description of up to 300 characters")
	}
	return nil
}

// DraftOrigin guards a move to a different exact ID.
type DraftOrigin struct {
	Generation int64  `json:"generation"`
	Ref        string `json:"ref"`
	Revision   int64  `json:"revision"`
}

// Family describes mutable library state outside the immutable document.
type Family struct {
	Generation  int64  `json:"generation"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
}

// LibraryRequest targets an exact row and the generation of its family.
type LibraryRequest struct {
	Action     string   `json:"action" enum:"assess,details,archive,restore,deleteDraft,deletePermanently"`
	Ref        string   `json:"ref"`
	Generation int64    `json:"generation"`
	Revision   int64    `json:"revision"`
	Details    *Details `json:"details,omitempty"`
}

// Usage separates known saved references from checks that could not be completed.
type Usage struct {
	Versions  int      `json:"versions"`
	Uses      []string `json:"uses"`
	Uncertain []string `json:"uncertain"`
}

// FamilyID removes the version suffix from an exact workflow reference.
func FamilyID(ref string) string {
	name, _, _ := strings.Cut(ref, "@")
	return name
}

// DirectCalls follows executable positions, ignoring comments, prompt text,
// and fields named call in input records. Drafts need not compile.
func DirectCalls(source string) ([]string, error) {
	d, err := Import(source)
	if err != nil {
		return nil, err
	}
	var calls []string
	var walk func(Record)
	walk = func(node Record) {
		if value, ok := node["call"]; ok {
			ref, _ := value.(string)
			if !domain.ValidWorkflowRevision(ref) {
				err = errors.New("invalid call target")
			} else {
				calls = append(calls, ref)
			}
		}
		for _, key := range []string{"steps", "watch", "parallel", "then", "else"} {
			value, exists := node[key]
			if !exists {
				continue
			}
			steps, ok := value.([]any)
			if !ok {
				err = errors.New("invalid step list")
				continue
			}
			for _, step := range steps {
				child, ok := step.(Record)
				if !ok {
					err = errors.New("invalid step")
					continue
				}
				walk(child)
			}
		}
	}
	walk(d.Fields)
	return calls, err
}

// ReferencesFamily checks the entire pinned source graph, including nested calls.
func (p Plan) ReferencesFamily(family string) bool {
	for ref := range p.snapshot.Sources {
		if FamilyID(ref) == family {
			return true
		}
	}
	return false
}

// RetiredDependency checks only the sealed dependency inventory of a
// migration-marked graph. It cannot create a plan or grant any bindings.
func RetiredDependency(raw, approved, family string, template bool) (bool, error) {
	snap, err := verifiedSnapshot(raw, approved)
	if err != nil {
		return false, err
	}
	if _, ok := snap.Sources[snap.Root]; !ok {
		return false, errors.New("missing workflow root")
	}
	validSource := func(ref, source string) bool {
		d, e := Import(source)
		return e == nil && revisionPattern.MatchString(ref) && d.Fields["id"] == ref && d.Fields["apiVersion"] == "ao/v1" && d.Canonical() == source
	}
	used := false
	for ref, source := range snap.Sources {
		if !validSource(ref, source) {
			return false, errors.New("invalid workflow source")
		}
		calls, e := DirectCalls(source)
		if e != nil {
			return false, e
		}
		for _, call := range calls {
			if _, ok := snap.Sources[call]; !ok {
				return false, errors.New("missing workflow source")
			}
		}
		links, e := DirectTemplates(Definition{Ref: ref, Source: source})
		if e != nil {
			return false, e
		}
		for _, link := range links {
			if _, ok := snap.Registry.Templates[link.Template]; !ok {
				return false, errors.New("missing agent template")
			}
		}
		used = used || !template && FamilyID(ref) == family
	}
	for ref, source := range snap.Registry.Templates {
		if !validSource(ref, source) {
			return false, errors.New("invalid template source")
		}
		used = used || template && FamilyID(ref) == family
	}
	return used, nil
}
