package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflowprofile"
)

func (s *Store) WorkflowDefinitions(ctx context.Context, id domain.ProjectID) ([]flow.Definition, error) {
	rows, err := s.qr.WorkflowCatalogue(ctx, string(id))
	if err != nil {
		return nil, err
	}
	docs := flow.Builtins()
	for _, row := range rows {
		d := flow.Definition{Ref: row.Ref, Source: row.Source, Published: row.Published, Revision: row.Revision}
		if err = json.Unmarshal([]byte(row.Presets), &d.Presets); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, nil
}

func (s *Store) EditWorkflow(ctx context.Context, id domain.ProjectID, op, base string, d flow.Definition) (flow.Preview, error) {
	return s.EditWorkflowFor(ctx, id, op, base, d, nil)
}

func (s *Store) EditWorkflowFor(ctx context.Context, id domain.ProjectID, op, base string, d flow.Definition, review *flow.ReviewerSelection) (flow.Preview, error) {
	if len(d.Source) > 256<<10 || len(d.Presets) > 32 || d.Revision < 0 {
		return flow.Preview{}, errors.New("invalid workflow size or revision")
	}
	docs, err := s.WorkflowDefinitions(ctx, id)
	if err != nil {
		return flow.Preview{}, err
	}
	if op == "copy" {
		found := false
		for _, src := range docs {
			if src.Ref == base && src.Published {
				doc, err := flow.Import(src.Source)
				if err != nil {
					return flow.Preview{}, err
				}
				doc.Fields["id"] = d.Ref
				d.Source = doc.Canonical()
				d.Presets = src.Presets
				found = true
				break
			}
		}
		if !found {
			return flow.Preview{}, errors.New("unknown published source")
		}
	}
	if op == "preview" || op == "validate" || op == "draft" || op == "parse" {
		// Importing new YAML proposes a new revision, never an overwrite.
		doc, parseErr := flow.Import(d.Source)
		if parseErr == nil && doc.Fields["id"] != d.Ref {
			d.Ref, _ = doc.Fields["id"].(string)
			d.Revision = 0
			d.Published = false
		}
		if op == "parse" {
			if parseErr != nil {
				return flow.Preview{}, parseErr
			}
			d.Document = doc.Canonical()
			return flow.Preview{Definition: d}, nil
		}
		if op != "draft" {
			v, err := flow.InspectWithChecks(d, docs, base, func(p flow.Plan) error { return s.workflowAccess(ctx, id, p, review) })
			if err == nil {
				workflowprofile.Preview(ctx, &v)
			}
			return v, err
		}
	}
	d.Published = op == "publish"
	if op != "publish" && op != "draft" && op != "copy" {
		return flow.Preview{}, errors.New("unknown workflow operation")
	}
	if d.Ref == "" || strings.HasPrefix(d.Ref, "ao.") || domain.TaskImplementation.ValidateWorkflow(d.Ref) != nil {
		return flow.Preview{}, errors.New("choose a project revision such as team.build@1")
	}
	v := flow.Preview{Definition: d}
	if d.Published {
		v, err = flow.InspectDefinition(d, docs, base)
		if err != nil {
			return flow.Preview{}, err
		}
		d.Source = v.Definition.Document
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.WriteWorkflowDefinition(ctx, gen.WriteWorkflowDefinitionParams{ProjectID: string(id), Ref: d.Ref, Expected: d.Revision, Source: d.Source, Presets: d.EncodePresets(), Published: d.Published})
	if err == nil && n != 1 {
		err = errors.New("revision changed or published, reload the draft or choose a new revision")
	}
	v.Definition.Revision++
	return v, err
}

func (s *Store) ResolveWorkflow(ctx context.Context, id domain.ProjectID, selection flow.Selection) (domain.WorkflowLaunch, error) {
	if selection.Ref == domain.ImplementationWorkflow && selection.Task.WithDefault() == domain.TaskImplementation {
		return flow.ResolveImplementation(selection.Ref, selection.Harness, selection.Model, selection.Effort, selection.Permissions, selection.Queued, selection.Merge)
	}
	docs, err := s.WorkflowDefinitions(ctx, id)
	if err != nil {
		return domain.WorkflowLaunch{}, err
	}
	launch, err := selection.Resolve(docs)
	if err != nil {
		return launch, err
	}
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	if err != nil {
		return domain.WorkflowLaunch{}, err
	}
	if selection.Review != nil {
		if err := s.workflowAccess(ctx, id, plan, selection.Review); err != nil {
			return domain.WorkflowLaunch{}, err
		}
	}
	bound, err := workflowprofile.Bind(ctx, plan)
	if err != nil {
		return domain.WorkflowLaunch{}, err
	}
	return domain.WorkflowLaunch{Snapshot: bound.Digest(), Graph: bound.Snapshot()}, nil
}

// Validate registered access without opening a checkout. File contents and
// GitHub comparison identity can only be checked at the pinned commit.
func (s *Store) workflowAccess(ctx context.Context, id domain.ProjectID, p flow.Plan, selection *flow.ReviewerSelection) error {
	panel := len(p.PanelRoles()) > 0
	if !panel && !p.NeedsSource() {
		return nil
	}
	project, ok, err := s.GetProject(ctx, string(id))
	if err != nil {
		return err
	}
	if !ok || project.Kind == domain.ProjectKindScratch {
		return errors.New("sourceScope: choose a registered Git project")
	}
	var repos []domain.WorkspaceRepoRecord
	if project.Kind == domain.ProjectKindWorkspace {
		repos, err = s.ListWorkspaceRepos(ctx, string(id))
		if err != nil {
			return err
		}
		if p.NeedsSource() && p.DesignSource().Repository == "" {
			return errors.New("sourceScope.design.repository: select a workspace repository")
		}
	}
	for _, scope := range []struct{ name, repo string }{{"design", p.DesignSource().Repository}, {"review", p.ReviewSource().Repository}} {
		if scope.repo != "" && scope.repo != domain.RootWorkspaceRepoName && !slices.ContainsFunc(repos, func(r domain.WorkspaceRepoRecord) bool {
			return r.Name == scope.repo && r.GitStatus.WithDefault() == domain.GitStatusReady
		}) {
			return fmt.Errorf("sourceScope.%s.repository: %s is not a ready registered repository", scope.name, scope.repo)
		}
	}
	if !panel {
		return nil
	}
	github := func(origin string) bool {
		repo, err := domain.ParseRepositoryIdentity(origin)
		return err == nil && repo.Host == "github.com"
	}
	selected := p.ReviewSource().Repository
	root := (selected == "" || selected == domain.RootWorkspaceRepoName) && (github(project.RepoOriginURL) || github(project.Config.CanonicalRepoURL))
	if !root && !slices.ContainsFunc(repos, func(r domain.WorkspaceRepoRecord) bool {
		return (selected == "" || r.Name == selected) && r.GitStatus.WithDefault() == domain.GitStatusReady && github(r.RepoOriginURL)
	}) {
		return errors.New("sourceScope.review.repository: select a registered GitHub repository for panel comparisons")
	}
	if selection == nil {
		selection = &flow.ReviewerSelection{}
	}
	roster := selection.Reviewers
	if roster == nil {
		primary := project.Config.ResolveReviewer(domain.AgentHarness(selection.Worker))
		if override := selection.Override; override != nil {
			if override.Harness != "" && override.Harness != primary.Harness {
				primary = *override
			} else {
				if override.AgentConfig.Model != "" {
					primary.AgentConfig.Model = override.AgentConfig.Model
				}
				if override.AgentConfig.Effort != "" {
					primary.AgentConfig.Effort = override.AgentConfig.Effort
				}
			}
		}
		roster = append([]domain.ReviewerConfig{primary}, project.Config.AdditionalReviewers...)
	}
	members := make([]domain.TaskReviewer, 0, len(roster))
	for _, v := range roster {
		members = append(members, domain.TaskReviewer{Harness: v.Harness, AgentConfig: v.AgentConfig})
	}
	return p.CheckReviewers(members)
}
