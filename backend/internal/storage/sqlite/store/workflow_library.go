package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

var errLibraryChanged = errors.New("workflow changed, was published or no longer exists. Reload and review the current version")

func workflowProject(ctx context.Context, q *gen.Queries, id domain.ProjectID) error {
	p, err := q.GetProject(ctx, id)
	if err != nil || p.ArchivedAt.Valid || strings.TrimSpace(string(id)) == "" {
		return errors.New("choose an active project")
	}
	return nil
}

// Read the complete project, including archived callers and historical runs.
// Do the potentially expensive YAML/graph analysis without a writer lock.
// Before deletion compare both sets again inside the write transaction.
// Snapshots are immutable and verified by digest, so equality of their keys
// suffices. A concurrent change to either set requires a new assessment.
type libraryFacts struct {
	docs       []gen.WorkflowCatalogueRow
	selections []gen.WorkflowSelectionsRow
}

func readLibraryFacts(ctx context.Context, q *gen.Queries, project string) (libraryFacts, error) {
	docs, err := q.WorkflowCatalogue(ctx, project)
	if err != nil {
		return libraryFacts{}, err
	}
	selections, err := q.WorkflowSelections(ctx, project)
	return libraryFacts{docs, selections}, err
}

// ManageWorkflow assesses or changes one project family at the expected generation.
func (s *Store) ManageWorkflow(ctx context.Context, id domain.ProjectID, in flow.LibraryRequest) (flow.Usage, error) {
	usage := flow.Usage{Uses: []string{}, Uncertain: []string{}}
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return usage, ErrWorkflowScope
	}
	if !domain.ValidWorkflowRevision(in.Ref) || strings.HasPrefix(in.Ref, "ao.") || in.Generation < 1 || in.Revision < 1 || id == "" {
		return usage, errors.New("choose a saved project workflow")
	}
	return s.manageWorkflow(ctx, id, in)
}
func (s *Store) manageWorkflow(ctx context.Context, id domain.ProjectID, in flow.LibraryRequest) (flow.Usage, error) {
	usage := flow.Usage{Uses: []string{}, Uncertain: []string{}}
	if err := workflowProject(ctx, s.qr, id); err != nil {
		return usage, err
	}
	project, family := string(id), flow.FamilyID(in.Ref)
	var facts libraryFacts
	if in.Action == "assess" || in.Action == "deletePermanently" {
		err := s.WorkflowRead(ctx, func(q *gen.Queries) error {
			var e error
			facts, e = readLibraryFacts(ctx, q, project)
			return e
		})
		if err != nil {
			return usage, err
		}
		if !slices.ContainsFunc(facts.docs, func(d gen.WorkflowCatalogueRow) bool {
			return d.Ref == in.Ref && d.Generation == in.Generation && d.Revision == in.Revision && d.Published
		}) {
			return usage, errLibraryChanged
		}
		usage = s.assessWorkflow(ctx, facts, family)
		if in.Action == "assess" {
			return usage, ctx.Err()
		}
		if len(usage.Uses)+len(usage.Uncertain) > 0 {
			return usage, errors.New("saved uses or incomplete checks prevent permanent deletion. Review current uses")
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	err := s.inTx(ctx, "manage workflow", func(q *gen.Queries) error {
		if err := workflowProject(ctx, q, id); err != nil {
			return err
		}
		f, err := q.WorkflowFamily(ctx, gen.WorkflowFamilyParams{ProjectID: project, Family: family})
		if errors.Is(err, sql.ErrNoRows) || err == nil && (f.Deleted || f.Generation != in.Generation) {
			return errLibraryChanged
		}
		if err != nil {
			return err
		}
		rows, err := q.WorkflowCatalogue(ctx, project)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(rows, func(r gen.WorkflowCatalogueRow) bool { return r.Ref == in.Ref && r.Revision == in.Revision })
		if index < 0 {
			return errLibraryChanged
		}
		published := rows[index].Published
		switch in.Action {
		case "details":
			if in.Details == nil {
				return errors.New("provide workflow details")
			}
			if err := in.Details.Validate(); err != nil {
				return err
			}
			f.Name, f.Description = strings.TrimSpace(in.Details.Name), in.Details.Description
		case "deleteDraft":
			if published {
				return errLibraryChanged
			}
			if e := removeDraft(ctx, q, &f, rows, flow.DraftOrigin{Ref: in.Ref, Revision: in.Revision, Generation: in.Generation}, ""); e != nil {
				return e
			}
		case "archive", "restore":
			if !published || f.Archived == (in.Action == "archive") {
				return errLibraryChanged
			}
			f.Archived = !f.Archived
		case "deletePermanently":
			if !published || !f.Archived {
				return errors.New("archive the workflow first")
			}
			selections, e := q.WorkflowSelections(ctx, project)
			if e != nil {
				return e
			}
			if !slices.Equal(facts.docs, rows) || !slices.Equal(facts.selections, selections) {
				return errors.New("saved uses changed. Check again before deleting")
			}
			n, e := q.DeleteWorkflowPublications(ctx, gen.DeleteWorkflowPublicationsParams{ProjectID: project, Family: family})
			if e != nil {
				return e
			}
			if n == 0 || int(n) != usage.Versions {
				return errLibraryChanged
			}
			f.Deleted = true
			f.Name, f.Description = "", ""
		default:
			return errors.New("unknown workflow management action")
		}
		n, err := q.UpdateWorkflowFamily(ctx, gen.UpdateWorkflowFamilyParams{ProjectID: project, Family: family, Generation: f.Generation, Name: f.Name, Description: f.Description, Archived: f.Archived, Deleted: f.Deleted, DraftFloor: f.DraftFloor})
		if err == nil && n != 1 {
			return errLibraryChanged
		}
		return err
	})
	return usage, err
}

func removeDraft(ctx context.Context, q *gen.Queries, f *gen.WorkflowFamily, rows []gen.WorkflowCatalogueRow, from flow.DraftOrigin, destinationFamily string) error {
	// A move within the family keeps its details. Clearing the last row
	// across families also needs the generation the operator actually saw.
	clearDetails := destinationFamily != f.Family && !slices.ContainsFunc(rows, func(d gen.WorkflowCatalogueRow) bool {
		return d.Ref != from.Ref && flow.FamilyID(d.Ref) == f.Family
	})
	if clearDetails && from.Generation != f.Generation {
		return errLibraryChanged
	}
	n, e := q.DeleteWorkflowDraft(ctx, gen.DeleteWorkflowDraftParams{ProjectID: f.ProjectID, Ref: from.Ref, Revision: from.Revision})
	if e != nil {
		return e
	}
	if n != 1 {
		return errLibraryChanged
	}
	f.DraftFloor = max(f.DraftFloor, from.Revision)
	if clearDetails {
		f.Name, f.Description = "", ""
	}

	return nil
}

func (s *Store) assessWorkflow(ctx context.Context, facts libraryFacts, family string) flow.Usage {
	result := flow.Usage{Uses: []string{}, Uncertain: []string{}}
	// Traverse reverse edges by exact version. An unrelated version of a
	// caller need not use this workflow. Own drafts are independent blockers.
	var catalogue []flow.Definition
	if strings.HasPrefix(family, templatePrefix) {
		var err error
		catalogue, err = catalogueRows(facts.docs)
		if err != nil {
			result.Uncertain = append(result.Uncertain, "Cannot verify template usage")
			return result
		}
	}
	parents := map[string][]string{}
	affected := map[string]bool{}
	var queue []string
	for _, d := range facts.docs {
		if ctx.Err() != nil {
			break
		}
		if flow.FamilyID(d.Ref) == family {
			affected[d.Ref] = true
			queue = append(queue, d.Ref)
			if d.Published {
				result.Versions++
			}
		}
		if strings.HasPrefix(d.Ref, templatePrefix) {
			continue
		}
		calls, err := flow.DirectCalls(d.Source)
		if strings.HasPrefix(family, templatePrefix) {
			def := flow.Definition{Ref: d.Ref, Source: d.Source}
			links, e := flow.DirectTemplates(def)
			if e == nil && !d.Published {
				_, e = flow.InspectDefinition(def, catalogue, "")
			}
			if e != nil {
				err = e
			}
			for _, link := range links {
				calls = append(calls, templatePrefix+link.Template)
			}
		}
		if err != nil {
			result.Uncertain = append(result.Uncertain, "Cannot read "+d.Ref)
		}
		for _, ref := range calls {
			parents[ref] = append(parents[ref], d.Ref)
			if flow.FamilyID(ref) == family && !affected[ref] {
				queue = append(queue, ref)
				affected[ref] = true
			}
		}
	}
	for len(queue) > 0 {
		for _, ref := range parents[queue[0]] {
			if !affected[ref] {
				queue = append(queue, ref)
				affected[ref] = true
			}
		}
		queue = queue[1:]
	}
	for _, d := range facts.docs {
		if !affected[d.Ref] {
			continue
		}
		if !d.Published {
			result.Uses = append(result.Uses, "Draft · "+d.Ref)
		} else if flow.FamilyID(d.Ref) != family {
			result.Uses = append(result.Uses, "Workflow · "+d.Ref)
		}
	}
	type check struct{ used, unknown bool }
	graphs := map[string]check{}
	for _, r := range facts.selections {
		if ctx.Err() != nil {
			break
		}
		label := fmt.Sprintf("%s · %s", r.Kind, r.ID)
		used := affected[r.Ref] || flow.FamilyID(r.Ref) == family
		unknown := r.Invalid != 0 || r.Ref != "" && !domain.ValidWorkflowRevision(r.Ref)
		if r.Snapshot != "" {
			g, ok := graphs[r.Snapshot]
			if !ok {
				raw, err := s.qr.WorkflowGraph(ctx, r.Snapshot)
				ref, template := strings.CutPrefix(family, templatePrefix)
				if err == nil && r.Obsolete != 0 {
					g.used, err = flow.RetiredDependency(raw, r.Snapshot, ref, template)
				} else if err == nil {
					var plan flow.Plan
					plan, err = flow.Recompile(raw, r.Snapshot)
					if template {
						g.used = plan.ReferencesTemplate(ref)
					} else {
						g.used = plan.ReferencesFamily(ref)
					}
				}
				g.unknown = err != nil
				graphs[r.Snapshot] = g
			}
			used = used || g.used
			unknown = unknown || g.unknown
		}
		if used {
			result.Uses = append(result.Uses, label)
		}
		if unknown {
			result.Uncertain = append(result.Uncertain, "Cannot verify "+label)
		}
	}
	if ctx.Err() != nil {
		result.Uncertain = append(result.Uncertain, "Check interrupted")
	}
	return result
}
