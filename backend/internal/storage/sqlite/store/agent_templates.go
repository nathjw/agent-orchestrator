package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The colon cannot occur in a user revision. Partition the existing immutable
// catalogue at the storage boundary to share generation, draft floor, change
// triggers and compare-and-swap semantics without a second lifecycle.
const templatePrefix = "template:"

func templateRows(rows []gen.WorkflowCatalogueRow, drafts bool) (flow.TemplateCatalogue, error) {
	out := flow.TemplateCatalogue{}
	for _, t := range flow.IncludedTemplates() {
		if !strings.HasPrefix(t.Ref, "ao.") || out[t.Ref].Ref != "" {
			return nil, errors.New("ambiguous included agent template")
		}
		t.Included, t.Published = true, true
		out[t.Ref] = t
	}
	for _, row := range rows {
		ref, ok := strings.CutPrefix(row.Ref, templatePrefix)
		if !ok || !drafts && !row.Published {
			continue
		}
		if strings.HasPrefix(ref, "ao.") || !domain.ValidWorkflowRevision(ref) || out[ref].Ref != "" {
			return nil, errors.New("ambiguous project agent template")
		}
		out[ref] = flow.Template{Ref: ref, Source: row.Source, Revision: row.Revision, Generation: row.Generation, Published: row.Published, Archived: row.Archived}
	}
	return out, nil
}

func (s *Store) AgentTemplates(ctx context.Context, id domain.ProjectID, in flow.TemplateRequest) (out flow.TemplateResponse, err error) {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return out, ErrWorkflowScope
	}
	if err = workflowProject(ctx, s.qr, id); err != nil {
		return
	}
	if len(in.Source) > 256<<10 || in.Revision < 0 || in.Operation != "list" && !domain.ValidWorkflowRevision(in.Ref) {
		return out, errors.New("choose an exact template revision and source up to 256 KiB")
	}
	rows, err := s.qr.WorkflowCatalogue(ctx, string(id))
	if err != nil {
		return
	}
	all, err := templateRows(rows, true)
	if err != nil {
		return
	}
	current, exists := all[in.Ref]
	switch in.Operation {
	case "list":
		out.Templates = flow.TemplateSummaries(all, in.IncludeArchived)
		return
	case "get", "uses":
		if !exists {
			return out, flow.TemplateError(in.Ref)
		}
		out.Template = &current
		if in.Operation == "uses" {
			docs, e := catalogueRows(rows)
			if e != nil {
				return out, e
			}
			for _, d := range docs {
				uses, e := flow.DirectTemplates(d)
				if e == nil {
					_, e = flow.InspectDefinition(d, docs, "")
				}
				if e != nil {
					out.Uncertain = append(out.Uncertain, d.Ref)
				}
				for _, use := range uses {
					if use.Template == in.Ref {
						out.Uses = append(out.Uses, use)
					}
				}
			}
		}
		return
	case "preview", "validate":
		saved := in.Source == "" && exists
		if saved {
			if in.Revision != 0 && current.Revision != in.Revision {
				return out, errLibraryChanged
			}
			in.Source = current.Source
		}
		out, err = flow.PreviewTemplate(in.Ref, in.Source)
		if err != nil {
			return out, err
		}
		if saved {
			current.Source = out.Template.Source
			current.Name = out.Template.Name
			current.Description = out.Template.Description
			out.Template = &current
		}
		if in.Operation == "preview" {
			def := out.Copy.Definition
			r := flow.Role{Template: in.Ref, Harness: def.Harness, Model: def.Model, Effort: def.Effort}
			cfg, e := s.resolveAgent(ctx, id, r)
			if e != nil {
				out.Issues = []string{e.Error()}
			} else {
				out.Effective = &flow.Reader{Template: in.Ref, Harness: r.Harness, Model: cfg.Model, Effort: cfg.Effort, Account: cfg.AccountID, Instructions: def.Instructions}
			}
		}
		return
	case "independent":
		return independentTemplate(in, all)
	}
	if strings.HasPrefix(in.Ref, "ao.") {
		return out, errors.New("included templates are read-only, duplicate to a project revision")
	}
	switch in.Operation {
	case "discard", "archive", "restore", "deletePermanently":
		action := in.Operation
		if action == "discard" {
			action = "deleteDraft"
		}
		_, err = s.manageWorkflow(ctx, id, flow.LibraryRequest{Action: action, Ref: templatePrefix + in.Ref, Revision: in.Revision, Generation: in.Generation})
		if err == nil && (action == "archive" || action == "restore") {
			current.Archived = action == "archive"
			current.Generation++
			out.Template = &current
		}
		return
	case "duplicate", "extract":
		if exists || in.Revision != 0 {
			return out, errLibraryChanged
		}
		if in.Operation == "duplicate" {
			base := all[in.Base]
			if !base.Published {
				return out, flow.TemplateError(in.Base)
			}
			in.Source, err = flow.DuplicateTemplate(base, in.Ref)
		} else {
			var c flow.AgentCopy
			c, err = flow.Independent(in.Source, in.Agent, "", all)
			if err == nil {
				in.Source = c.Source(in.Ref)
			}
		}
		if err != nil {
			return out, err
		}
	case "draft", "publish":
	default:
		return out, errors.New("unknown template operation")
	}
	if len(in.Source) > 256<<10 {
		return out, errors.New("template exceeds 256 KiB")
	}
	published := in.Operation == "publish"
	if published {
		if in.Source == "" && current.Revision == in.Revision {
			in.Source = current.Source
		}
		out, err = flow.PreviewTemplate(in.Ref, in.Source)
		if err != nil {
			return out, err
		}
		in.Source = out.Template.Source
	}
	d := flow.Definition{Ref: templatePrefix + in.Ref, Revision: in.Revision, Source: in.Source, Published: published}
	v, err := s.saveWorkflow(ctx, id, d, flow.Preview{Definition: d}, nil, workflowProject)
	if err != nil {
		return flow.TemplateResponse{}, err
	}
	out.Template = &flow.Template{Ref: in.Ref, Source: d.Source, Revision: v.Definition.Revision, Published: published, Generation: v.Definition.Family.Generation, Archived: v.Definition.Family.Archived}
	return
}

func independentTemplate(in flow.TemplateRequest, all flow.TemplateCatalogue) (out flow.TemplateResponse, err error) {
	c, err := flow.Independent(in.Source, in.Agent, in.Ref, all)
	if err == nil {
		out.Copy = &c
	}
	return
}

// Recheck new links in the same transaction as publication. An immutable
// callee's existing pins survive archival. Drafts may contain broken links.
func checkTemplateWrite(ctx context.Context, q *gen.Queries, id domain.ProjectID, d flow.Definition, links []flow.TemplateUse) error {
	family := flow.FamilyID(d.Ref)
	other := templatePrefix + family
	if name, ok := strings.CutPrefix(family, templatePrefix); ok {
		other = name
	}
	if _, err := q.WorkflowFamily(ctx, gen.WorkflowFamilyParams{ProjectID: string(id), Family: other}); err == nil {
		return errors.New("choose a distinct workflow and template family ID")
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if len(links) == 0 {
		return nil
	}
	rows, err := q.WorkflowCatalogue(ctx, string(id))
	if err != nil {
		return err
	}
	templates, err := templateRows(rows, false)
	if err != nil {
		return err
	}
	for _, link := range links {
		t := templates[link.Template]
		if !t.Published || t.Archived {
			return flow.Diagnostic{Document: d.Ref, Path: "$.agents." + link.Agent + ".template", Problem: fmt.Sprintf("publish or restore %s before linking", link.Template)}
		}
	}
	return nil
}
