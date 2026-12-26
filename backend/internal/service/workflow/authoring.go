package workflow

import (
	"context"
	"errors"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The broker never serialises operator definitions, preview or panel setup.
// List omits source and overrides so it fits even for large documents.
type AuthorDefinition struct {
	Ref       string `json:"ref"`
	Name      string `json:"name,omitempty"`
	Archived  bool   `json:"archived,omitempty"`
	Kind      string `json:"kind"`
	Revision  int64  `json:"revision"`
	Published bool   `json:"published"`
}

type AuthorSource struct {
	AuthorDefinition
	Source string `json:"source"`
}

type AuthorCatalogue struct {
	Templates   []flow.Template    `json:"templates,omitempty"`
	Definitions []AuthorDefinition `json:"definitions"`
}

func describeDefinition(d flow.Definition, example bool) AuthorDefinition {
	kind := "draft"
	switch {
	case example:
		kind = "example"
	case strings.HasPrefix(d.Ref, "ao."):
		kind = "builtin"
	case d.Published:
		kind = "published"
	}
	out := AuthorDefinition{Ref: d.Ref, Kind: kind, Published: d.Published, Revision: d.Revision}
	if example && d.InitialDetails != nil {
		out.Name = d.InitialDetails.Name
	} else if d.Family != nil {
		out.Name, out.Archived = d.Family.Name, d.Family.Archived
	}
	return out
}

// Keep archived publications available to the compiler for pinned calls,
// but out of discovery, source reads and base selection.
func archivedPublication(d flow.Definition) bool {
	return d.Published && d.Family != nil && d.Family.Archived
}

func (c *Coordinator) AgentCatalogue(ctx context.Context, project domain.ProjectID, ref string, example bool) (any, error) {
	docs, err := c.Store.AgentWorkflowDefinitions(ctx, project)
	if err != nil {
		return nil, err
	}
	var out AuthorCatalogue
	for _, group := range []struct {
		docs    []flow.Definition
		example bool
	}{{docs, false}, {flow.ExampleDefinitions(), true}} {
		for _, d := range group.docs {
			if archivedPublication(d) {
				continue
			}
			v := describeDefinition(d, group.example)
			if ref == "" {
				out.Definitions = append(out.Definitions, v)
			} else if ref == d.Ref && example == group.example {
				return AuthorSource{AuthorDefinition: v, Source: d.Source}, nil
			}
		}
	}
	if ref != "" {
		return nil, errors.New("unknown workflow ref")
	}
	out.Templates = flow.TemplateSummaries(flow.PublishedTemplates(docs), false)
	return out, nil
}

func (c *Coordinator) AgentTemplate(ctx context.Context, project domain.ProjectID, ref string) (flow.Template, error) {
	docs, err := c.Store.AgentWorkflowDefinitions(ctx, project)
	if err != nil {
		return flow.Template{}, err
	}
	t := flow.PublishedTemplates(docs)[ref]
	if !t.Published || t.Archived {
		return flow.Template{}, flow.TemplateError(ref)
	}
	return t, nil
}

type StructuralPreview struct {
	Deliverable      string `json:"deliverable,omitempty"`
	NeedsDeliverable bool   `json:"needsDeliverable,omitempty"`

	Assignments     []flow.Assignment     `json:"assignments,omitempty"`
	PanelWorkflow   string                `json:"panelWorkflow,omitempty"`
	Definition      AuthorDefinition      `json:"definition"`
	LaunchChecks    string                `json:"launchChecks"`
	Inputs          flow.Record           `json:"inputs"`
	Outputs         flow.Record           `json:"outputs"`
	TaskType        string                `json:"taskType"`
	Calls           []string              `json:"calls"`
	Actions         []string              `json:"actions"`
	Readers         []flow.Reader         `json:"readers"`
	ReaderContracts []flow.ReaderContract `json:"readerContracts"`
	Bindings        []string              `json:"bindings"`
	PanelRoles      []string              `json:"panelRoles"`
	Changes         []string              `json:"changes"`
	Delivery        []string              `json:"delivery"`
	Issues          []string              `json:"issues"`
	MaxTurns        int                   `json:"maxTurns"`
	Width           int                   `json:"width"`
	Reactive        bool                  `json:"reactive"`
	UsesLead        bool                  `json:"usesLead"`
}

func (c *Coordinator) AgentAuthor(ctx context.Context, project domain.ProjectID, in flow.AgentEdit) (any, error) {
	if err := in.Check(); err != nil {
		return nil, err
	}
	docs, err := c.Store.AgentWorkflowDefinitions(ctx, project)
	if err != nil {
		return nil, err
	}
	data := in.Definition
	d := flow.Definition{Ref: data.Ref, Revision: data.Revision}
	var current, base flow.Definition
	for _, v := range docs {
		if archivedPublication(v) {
			continue
		}
		if v.Ref == d.Ref {
			current = v
		}
		if v.Ref == in.Base && v.Published {
			base = v
		}
	}
	if in.Base != "" && base.Ref == "" {
		return nil, errors.New("unknown published base")
	}
	if d.Revision > 0 && d.Revision != current.Revision {
		return nil, errors.New("draft revision changed or deleted, read it again with ao workflows get")
	}
	if in.Operation == "copy" {
		d, err = flow.CopyDefinition(docs, in.Base, d.Ref)
		if err != nil {
			return nil, err
		}
	} else if data.Source != nil {
		d.Source = *data.Source

	} else {
		if current.Ref == "" {
			return nil, errors.New("unknown saved workflow")
		}
		d = current
	}
	if in.Operation == "draft" || in.Operation == "copy" {
		saved, err := c.Store.SaveAgentWorkflowDraft(ctx, project, d)
		if err != nil {
			return nil, err
		}
		return describeDefinition(saved, false), nil
	}
	// Structural checks only. Do not resolve a launch roster, publisher,
	// account or even host defaults through the operator preview path.
	doc, err := flow.Import(d.Source)
	if err != nil {
		return nil, authorDiagnostic(d.Ref, err)
	}
	if d.Ref != "" && doc.Fields["id"] != d.Ref {
		return nil, errors.New("YAML id must match the workflow ref")
	}
	v, err := flow.InspectDefinition(d, docs, in.Base)
	if err != nil {
		return nil, authorDiagnostic(d.Ref, err)
	}
	v.CheckDelivery(docs)
	description := describeDefinition(v.Definition, false)
	if data.Source != nil {
		description.Kind = "document"
	}
	inputs, _ := doc.Fields["inputs"].(flow.Record)
	outputs, _ := doc.Fields["outputs"].(flow.Record)
	return StructuralPreview{
		Definition:  description,
		Deliverable: v.Definition.Deliverable, NeedsDeliverable: v.Definition.NeedsDeliverable,
		LaunchChecks: "Structural checks only. At launch a person must check agent availability, review settings and any publisher consent.",
		Inputs:       inputs, Outputs: outputs, TaskType: v.Definition.TaskType,
		Assignments: v.Assignments, PanelWorkflow: v.PanelWorkflow, Calls: v.Calls, Actions: v.Actions, Readers: v.Readers, ReaderContracts: v.ReaderContracts, Bindings: v.Bindings, PanelRoles: v.PanelRoles,
		Changes: v.Changes, Delivery: v.Delivery, Issues: v.Issues, MaxTurns: v.MaxTurns, Width: v.Width, Reactive: v.Reactive, UsesLead: v.UsesLead,
	}, nil
}

func authorDiagnostic(ref string, err error) error {
	var d flow.Diagnostic
	if errors.As(err, &d) {
		return err
	}
	return flow.Diagnostic{Document: ref, Path: "$", Problem: err.Error()}
}
