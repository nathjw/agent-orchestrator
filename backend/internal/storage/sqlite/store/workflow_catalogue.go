package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func (s *Store) ReservedWorkflowVersions(ctx context.Context, id domain.ProjectID) ([]string, error) {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return nil, ErrWorkflowScope
	}
	return s.qr.ReservedWorkflowVersions(ctx, string(id))
}

func (s *Store) RetiredWorkflowFamilies(ctx context.Context, id domain.ProjectID) ([]string, error) {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return nil, ErrWorkflowScope
	}
	families, err := s.qr.RetiredWorkflowFamilies(ctx, string(id))
	return slices.DeleteFunc(families, func(f string) bool { return strings.HasPrefix(f, templatePrefix) }), err
}

func (s *Store) WorkflowDefinitions(ctx context.Context, id domain.ProjectID) ([]flow.Definition, error) {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return s.AgentWorkflowDefinitions(ctx, id)
	}
	return workflowDefinitions(ctx, s.qr, id)
}

func workflowDefinitions(ctx context.Context, q *gen.Queries, id domain.ProjectID) ([]flow.Definition, error) {
	rows, err := q.WorkflowCatalogue(ctx, string(id))
	if err != nil {
		return nil, err
	}
	return catalogueRows(rows)
}
func catalogueRows(rows []gen.WorkflowCatalogueRow) ([]flow.Definition, error) {
	templates, err := templateRows(rows, false)
	if err != nil {
		return nil, err
	}
	docs := flow.Builtins()
	for _, row := range rows {
		if strings.HasPrefix(row.Ref, templatePrefix) {
			continue
		}
		d := flow.Definition{
			Family: &flow.Family{Generation: row.Generation, Name: row.Name, Description: row.Description, Archived: row.Archived},
			Ref:    row.Ref, Source: row.Source, Published: row.Published, Revision: row.Revision,
		}

		docs = append(docs, d)
	}
	flow.AttachTemplates(docs, templates)
	return docs, nil
}

func (s *Store) EditWorkflow(ctx context.Context, id domain.ProjectID, op, base string, d flow.Definition) (flow.Preview, error) {
	return s.EditWorkflowFor(ctx, id, op, base, d, nil)
}

func (s *Store) EditWorkflowFor(ctx context.Context, id domain.ProjectID, op, base string, d flow.Definition, review *flow.ReviewerSelection) (flow.Preview, error) {
	return s.EditWorkflowDocument(ctx, id, op, base, d, review, nil)
}

func (s *Store) EditWorkflowDocument(ctx context.Context, id domain.ProjectID, op, base string, d flow.Definition, review *flow.ReviewerSelection, move *flow.DraftOrigin) (flow.Preview, error) {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return flow.Preview{}, ErrWorkflowScope
	}
	if move != nil && (op != "draft" && op != "publish" || move.Ref == d.Ref || !domain.ValidWorkflowRevision(move.Ref) || strings.HasPrefix(move.Ref, "ao.") || move.Revision < 1 || d.Revision != 0) {
		return flow.Preview{}, errors.New("choose a saved draft and an unused destination")
	}
	if review != nil && len(review.Reviewers) > 9 {
		return flow.Preview{}, errors.New("at most 8 additional reviewers are supported")
	}
	if len(d.Source) > 256<<10 || d.Revision < 0 {
		return flow.Preview{}, errors.New("invalid workflow size or revision")
	}
	docs, err := s.WorkflowDefinitions(ctx, id)
	if err != nil {
		return flow.Preview{}, err
	}
	var launch *flow.LaunchCheck
	if review != nil && review.Launch != nil {
		if op != "preview" {
			return flow.Preview{}, errors.New("launch checks require a preview")
		}
		launch = review.Launch
		selected, err := (flow.Selection{Ref: d.Ref, Task: launch.Task}).ForRoot(domain.KindWorker, "")
		if err != nil {
			return flow.Preview{}, err
		}
		d.Ref = selected.Ref
		if launch.FileCount < 0 || launch.FileCount > attachmentstore.MaxFiles {
			return flow.Preview{}, errors.New("invalid launch input size or attachment count")
		}
		i := slices.IndexFunc(docs, func(candidate flow.Definition) bool {
			return candidate.Published && candidate.Ref == d.Ref && (candidate.Family == nil || !candidate.Family.Archived)
		})
		if i < 0 {
			return flow.Preview{}, fmt.Errorf("publish %s in this project first", d.Ref)
		}
		d = docs[i]
		// Check the real task wrapper and delivery rule, independently of source validation.
		_, err = (flow.Selection{Ref: d.Ref, Task: launch.Task, Harness: "task", Queued: launch.Queued, Merge: launch.Merge}).Resolve(docs)
		if err != nil {
			return flow.Preview{}, err
		}
	}
	if op == "replaceReview" {
		d, err = flow.ReplaceReview(d, base, docs)
		if err != nil {
			return flow.Preview{}, err
		}
		op, base, review = "validate", "", nil
	}
	if op == "copy" {
		copied, err := flow.CopyDefinition(docs, base, d.Ref)
		if err != nil {
			return flow.Preview{}, err
		}
		d.Source, d.Revision = copied.Source, 0
	}
	if op == "preview" || op == "validate" || op == "draft" || op == "parse" {
		// Importing new YAML proposes a new revision, never an overwrite.
		doc, parseErr := flow.Import(d.Source)
		if parseErr == nil && doc.Fields["id"] != d.Ref {
			if move != nil {
				return flow.Preview{}, errors.New("review the imported destination before moving this draft")
			}
			d.Ref, _ = doc.Fields["id"].(string)
			d.Revision = 0
			d.Published = false
		}
		if op == "draft" {
			// Drafts may be incomplete or even syntactically invalid. Only
			// return a projection of the source that was actually saved.
			d.Document = ""
			if parseErr == nil {
				d.Document = doc.Canonical()
			}
		}
		if op == "parse" {
			if parseErr != nil {
				return flow.Preview{}, parseErr
			}
			d.Document = doc.Canonical()
			return flow.Preview{Definition: d}, nil
		}
		if op != "draft" {
			agents := map[string]flow.TaskAgentSettings{}
			// Library validation has no launch roster or consent. Resolve the
			// definition's roles, leaving reviewer and publisher checks to preview.
			authoring := op == "validate" && review == nil
			var plan flow.Plan
			var setup *flow.PanelSetup
			var current []domain.ReviewerConfig
			check := func(p flow.Plan) error {
				plan = p
				if authoring || len(p.PanelRoles()) == 0 {
					return nil
				}
				if review == nil {
					review = &flow.ReviewerSelection{}
				}
				project, found, e := s.GetProject(ctx, string(id))
				if e != nil || !found {
					return errors.New("review project unavailable")
				}
				active := project.Config.AutoReview
				if review.AutoReview != nil {
					active = *review.AutoReview
				}
				if !active {
					setup = &flow.PanelSetup{}
					return nil
				}
				roster, source := panelRoster(project.Config, review)
				if launch != nil && !launch.Queued && review.Reviewers != nil {
					source = "Task reviewers"
				}
				current = roster
				setup = s.comparePanel(ctx, id, p, roster, source, agents)
				if e = s.panelRepository(ctx, id, project); e != nil {
					setup.Blocker = e.Error()
					return e
				}
				if !setup.Matches {
					e = p.CheckReviewers(panelMembers(roster))
					if e == nil {
						e = errors.New("Check the effective model, effort and account for each reviewer")
					}
					setup.CurrentIssue = e.Error()
					return e
				}
				return nil
			}
			v, err := flow.InspectWithChecks(d, docs, base, check)
			v.Panel = setup
			if launch != nil && err == nil {
				v.InputIssues = plan.AssignmentIssues(launch.PromptProvided, launch.FileCount)
			}
			if err == nil {
				if authoring {
					v.CheckDelivery(docs)
				}
				if setup != nil && !setup.Active {
					v.Readers = plan.RequiredReaders(false)
				}
				for i, agent := range v.Readers {
					cfg, bound := agents[agent.Key()]
					var e error
					if !bound && setup != nil && setup.Active && v.PanelWorkflow == agent.Workflow && slices.Contains(v.PanelRoles, agent.Role) {
						for _, row := range setup.Rows {
							if row.Role == agent.Role {
								v.Issues = append(v.Issues, agent.Role+": "+row.Blocker)
								break
							}
						}
						continue
					}
					if !bound {
						cfg, e = s.resolveAgent(ctx, id, plan.Role(agent.Key()))
					}
					if e != nil {
						issue := flow.AgentUnavailable{Workflow: agent.Workflow, Agent: agent.Role, Cause: e}
						v.IssueOwners = append(v.IssueOwners, flow.IssueOwner{Index: len(v.Issues), Workflow: agent.Workflow, Agent: agent.Role, Reason: issue.Reason()})
						v.Issues = append(v.Issues, issue.Error())
						continue
					}
					agents[agent.Key()] = cfg
					v.Readers[i].Account = cfg.AccountID
					if cfg.Model != "" {
						v.Readers[i].Model = cfg.Model
					}
					if cfg.Effort != "" {
						v.Readers[i].Effort = cfg.Effort
					}
					v.Bindings = append(v.Bindings, agent.Role+" · Shares the task worktree · "+cfg.AccountID)
				}
				if launch != nil && len(agents) == len(v.Readers) {
					v.ReaderKey = readerKey(id, d.Ref, agents, launch.Queued, review)
				}
				if setup != nil && setup.Active {
					if setup.Blocker == "" && len(agents) == len(v.Readers) {
						// An explicit roster must match the filled fields. An
						// inherited launch derives the proposal again on the host.
						if review.Reviewers != nil {
							current = setup.Reviewers
						}
						setup.Key = plan.PanelKey(id, review.Worker, current, setup.Reviewers, agents)
					}
					if launch != nil && launch.Draft {
						return v, nil
					}
					publisher, lookup := s.currentPublisher(ctx)
					if lookup != nil {
						v.Issues = append(v.Issues, lookup.Error())
					} else {
						v.WorkflowPublisher = &publisher
					}
				}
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
	return s.saveWorkflow(ctx, id, d, v, move, workflowProject)
}

var errWorkflowDetailsExist = errors.New("this workflow already exists. Review its details or choose a new ID")

// Both entry points use the same family and revision fences. Check the
// appropriate principal again inside the transaction before touching any row.
func (s *Store) saveWorkflow(ctx context.Context, id domain.ProjectID, d flow.Definition, v flow.Preview, move *flow.DraftOrigin, authorize func(context.Context, *gen.Queries, domain.ProjectID) error) (flow.Preview, error) {
	// Compile and parse outside the writer. Published sources are immutable.
	// At commit only retirement can invalidate a previously valid dependency.
	if !d.Published && !strings.HasPrefix(d.Ref, templatePrefix) {
		if doc, err := flow.Import(d.Source); err == nil {
			for _, field := range []string{"roles", "presets"} {
				if _, old := doc.Fields[field]; old {
					return flow.Preview{}, fmt.Errorf("obsolete workflow field %q: declare local agents under agents", field)
				}
			}
		}
	}
	var links []flow.TemplateUse
	if d.Published && !strings.HasPrefix(d.Ref, templatePrefix) {
		var err error
		links, err = flow.DirectTemplates(d)
		if err != nil {
			return flow.Preview{}, err
		}
	}
	calls := v.Calls
	if !d.Published {
		// An incomplete draft may not parse. An unreadable draft blocks
		// future deletion until repaired or explicitly discarded.
		calls, _ = flow.DirectCalls(d.Source)
	}
	var details flow.Details
	if d.InitialDetails != nil {
		// Moving the only draft temporarily empties its family. It still owns
		// its details even when the destination is a new version.
		if move != nil && flow.FamilyID(move.Ref) == flow.FamilyID(d.Ref) {
			return flow.Preview{}, errWorkflowDetailsExist
		}
		details = *d.InitialDetails
		if err := details.Validate(); err != nil {
			return flow.Preview{}, err
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	err := s.inTx(ctx, "save workflow", func(q *gen.Queries) error {
		if err := authorize(ctx, q, id); err != nil {
			return err
		}
		if err := checkTemplateWrite(ctx, q, id, d, links); err != nil {
			return err
		}
		retired, err := q.RetiredWorkflowFamilies(ctx, string(id))
		if err != nil {
			return err
		}
		for _, call := range calls {
			if slices.Contains(retired, flow.FamilyID(call)) {
				return fmt.Errorf("%s was permanently deleted", call)
			}
		}
		// Remove the source and advance its token floor in this transaction.
		// A collision or a stale source rolls back both sides of the move.
		if move != nil {
			project := string(id)
			f, e := q.WorkflowFamily(ctx, gen.WorkflowFamilyParams{ProjectID: project, Family: flow.FamilyID(move.Ref)})
			if errors.Is(e, sql.ErrNoRows) || f.Deleted {
				return errLibraryChanged
			}
			if e != nil {
				return e
			}
			rows, e := q.WorkflowCatalogue(ctx, project)
			if e != nil {
				return e
			}
			if e = removeDraft(ctx, q, &f, rows, *move, flow.FamilyID(d.Ref)); e != nil {
				return e
			}
			n, e := q.UpdateWorkflowFamily(ctx, gen.UpdateWorkflowFamilyParams{ProjectID: project, Family: f.Family, Generation: f.Generation, Name: f.Name, Description: f.Description, Archived: f.Archived, DraftFloor: f.DraftFloor})
			if e != nil {
				return e
			}
			if n != 1 {
				return errLibraryChanged
			}
		}
		f, err := q.TouchWorkflowFamily(ctx, gen.TouchWorkflowFamilyParams{ProjectID: string(id), Family: flow.FamilyID(d.Ref), Name: strings.TrimSpace(details.Name), Description: details.Description})
		if errors.Is(err, sql.ErrNoRows) {
			if d.InitialDetails != nil && !slices.Contains(retired, flow.FamilyID(d.Ref)) {
				return errWorkflowDetailsExist
			}
			return errors.New("this workflow ID was permanently deleted. Choose another ID")
		}
		if err != nil {
			return err
		}
		if d.Published && f.Archived {
			return errors.New("restore this workflow from Archived before publishing")
		}
		revision := d.Revision + 1
		var n int64
		if d.Revision == 0 {
			revision = f.DraftFloor + 1
			n, err = q.CreateWorkflowDefinition(ctx, gen.CreateWorkflowDefinitionParams{ProjectID: string(id), Ref: d.Ref, Revision: revision, Source: d.Source, Published: d.Published})
		} else {
			n, err = q.SaveWorkflowDefinition(ctx, gen.SaveWorkflowDefinitionParams{ProjectID: string(id), Ref: d.Ref, Revision: d.Revision, Source: d.Source, Published: d.Published})
		}
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("revision changed or published, reload the draft or choose a new revision")
		}
		v.Definition.Revision = revision
		v.Definition.InitialDetails = nil
		v.Definition.Family = &flow.Family{Generation: f.Generation, Name: f.Name, Description: f.Description, Archived: f.Archived}
		return nil
	})
	return v, err
}

var ErrWorkflowScope = errors.New("workflow access requires an active project lead or orchestrator")

// AuthorizeWorkflowAgent checks the same actor inside the read snapshot
// and again inside the compare-and-swap transaction.
func AuthorizeWorkflowAgent(ctx context.Context, q *gen.Queries, id domain.ProjectID) error {
	actor := caller.From(ctx)
	if !caller.AgentScopeMatches(ctx, actor, string(id)) {
		return ErrWorkflowScope
	}
	row, err := q.GetSession(ctx, domain.SessionID(actor))
	if err != nil || row.ProjectID == nil || *row.ProjectID != id || !flow.AuthorAllowed(getSessionRowToRecord(row)) {
		return ErrWorkflowScope
	}
	if row.CreatedAt.IsZero() || !caller.AgentEpochMatches(ctx, row.CreatedAt.UTC().Format(time.RFC3339Nano)) {
		return ErrWorkflowScope
	}
	project, err := q.GetProject(ctx, id)
	if err != nil || project.ArchivedAt.Valid || AdmitWorkflow(ctx, q, row.ID) != nil {
		return ErrWorkflowScope
	}
	item, err := q.FindWorkQueueItemForSession(ctx, row.ID)
	if err == nil {
		if held, e := queueItemHeld(ctx, q, item); e != nil || held || item.LeadSessionID != string(row.ID) {
			return ErrWorkflowScope
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ErrWorkflowScope
	}
	if held, err := WorkflowLeadHeld(ctx, q, row.ID); err != nil || held {
		return ErrWorkflowScope
	}
	return nil
}

func (s *Store) AgentWorkflowDefinitions(ctx context.Context, id domain.ProjectID) (docs []flow.Definition, err error) {
	err = s.WorkflowRead(ctx, func(q *gen.Queries) error {
		if e := AuthorizeWorkflowAgent(ctx, q, id); e != nil {
			return e
		}
		docs, err = workflowDefinitions(ctx, q, id)
		return err
	})
	return
}

func (s *Store) SaveAgentWorkflowDraft(ctx context.Context, id domain.ProjectID, d flow.Definition) (flow.Definition, error) {
	if d.InitialDetails != nil || d.Family != nil || d.Published || !domain.ValidWorkflowRevision(d.Ref) || strings.HasPrefix(d.Ref, "ao.") || d.Revision < 0 || len(d.Source) > 256<<10 {
		return flow.Definition{}, errors.New("choose an unpublished project revision such as team.build@1")
	}
	doc, err := flow.Import(d.Source)
	if err != nil {
		return flow.Definition{}, err
	}
	if doc.Fields["id"] != d.Ref {
		return flow.Definition{}, errors.New("YAML id must match the draft ref")
	}
	v, err := s.saveWorkflow(ctx, id, d, flow.Preview{Definition: d}, nil, AuthorizeWorkflowAgent)
	return v.Definition, err
}

// Only deterministic selection and compatibility failures are safe to show as
// queue validation errors. Preserve the normal handling of host and store errors.
type workflowSelectionError struct{ error }

func (e workflowSelectionError) Unwrap() error { return e.error }

// Bind explicit direct reviewers even with native or manual review. Hosts
// that ignore the new spawn field cannot accept this preview's key. Leave
// inherited launches and work item previews byte-compatible.
func readerKey(id domain.ProjectID, ref string, agents map[string]flow.TaskAgentSettings, queued bool, review *flow.ReviewerSelection) string {
	if !queued && review != nil && review.Reviewers != nil {
		return flow.Identity("task-reviewers-v1", id, ref, agents, review.Reviewers)
	}
	return flow.Identity(id, ref, agents)
}

func (s *Store) ResolveWorkflow(ctx context.Context, id domain.ProjectID, selection flow.Selection) (domain.WorkflowLaunch, error) {
	_, launch, err := s.ResolveRootWorkflow(ctx, id, domain.KindWorker, "", selection)
	return launch, err
}

func (s *Store) resolveWorkflow(ctx context.Context, id domain.ProjectID, selection flow.Selection, docs []flow.Definition) (domain.WorkflowLaunch, error) {
	launch, err := selection.Resolve(docs)
	if err != nil {
		return launch, workflowSelectionError{err}
	}
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	if err != nil {
		return domain.WorkflowLaunch{}, err
	}
	// Forking copies the workflow revision, never consent to publish from
	// the new root. Native review keeps its usual project default.
	panel := len(plan.PanelRoles()) > 0
	manualFork := selection.Fork && panel
	automatic := !manualFork
	if panel && automatic {
		if selection.Review == nil {
			selection.Review = &flow.ReviewerSelection{Worker: selection.Harness}
		}
		automatic, err = s.panelAutomatic(ctx, id, selection.Review)
		if err != nil {
			return domain.WorkflowLaunch{}, err
		}
	}
	if selection.ReviewedAutomation {
		if selection.ReaderKey == "" || selection.Queued || selection.Fork || selection.Draft || selection.Task.WithDefault() != domain.TaskImplementation {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrTaskChanged}
		}
		active := panel && automatic
		if active != (selection.PanelKey != "") || !active && selection.Publisher != nil {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
		}
	}
	agents := map[string]flow.TaskAgentSettings{}
	var chosen *domain.TaskReviewerSettings
	// A proposal derived below must not replace the reviewed input when
	// checking the reader key.
	requested := selection.Review
	explicit := !selection.Queued && requested != nil && requested.Reviewers != nil
	if explicit {
		if !selection.ReviewedAutomation || len(requested.Reviewers) == 0 || requested.Override != nil {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
		}
		chosen = &domain.TaskReviewerSettings{Reviewers: panelMembers(requested.Reviewers)}
	}
	var before, after []domain.ReviewerConfig
	if selection.PanelKey != "" {
		if !panel || !automatic || selection.Fork || selection.Task.WithDefault() != domain.TaskImplementation || selection.Review.Override != nil {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
		}
		project, ok, e := s.GetProject(ctx, string(id))
		if e != nil {
			return domain.WorkflowLaunch{}, e
		}
		if !ok || !selection.Queued && !project.Config.AutoReview && !selection.ReviewedAutomation {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
		}
		var source string
		before, source = panelRoster(project.Config, selection.Review)
		proposal := s.comparePanel(ctx, id, plan, before, source, agents)
		if proposal.Blocker != "" || len(agents) != len(plan.PanelRoles()) || (selection.Queued || explicit) && !proposal.Matches {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
		}
		after = proposal.Reviewers
		if !proposal.Matches {
			chosen = &domain.TaskReviewerSettings{Reviewers: panelMembers(after)}
			selection.Review = &flow.ReviewerSelection{Reviewers: after, Worker: selection.Harness}
		}
	}
	if automatic && selection.Review != nil {
		if err := s.workflowAccess(ctx, id, plan, selection.Review, agents); err != nil {
			return domain.WorkflowLaunch{}, err
		}
	}
	for _, reader := range plan.RequiredReaders(automatic) {
		if _, bound := agents[reader.Key()]; bound {
			continue
		}
		cfg, err := s.resolveAgent(ctx, id, plan.Role(reader.Key()))
		if err != nil {
			if errors.Is(err, flow.ErrReviewerModel) || errors.Is(err, flow.ErrReviewerAccount) || errors.Is(err, flow.ErrReviewerUnavailable) {
				return domain.WorkflowLaunch{}, workflowSelectionError{flow.AgentUnavailable{Workflow: reader.Workflow, Agent: reader.Role, Cause: err}}
			}
			return domain.WorkflowLaunch{}, fmt.Errorf("%s: %w", reader.Role, err)
		}
		agents[reader.Key()] = cfg
	}
	if selection.ReaderKey != "" && selection.ReaderKey != readerKey(id, selection.Ref, agents, selection.Queued, requested) {
		if selection.PanelKey != "" && explicit {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
		}
		return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrTaskChanged}
	}
	if selection.PanelKey != "" && selection.PanelKey != plan.PanelKey(id, selection.Harness, before, after, agents) {
		return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPanelChanged}
	}
	var publisher domain.WorkflowPublisher
	if panel && automatic && !selection.Draft {
		if selection.Publisher == nil || !selection.Publisher.Approved() {
			return domain.WorkflowLaunch{}, workflowSelectionError{domain.ErrPublisherMissing}
		}
		publisher, err = s.currentPublisher(ctx)
		if err == nil {
			err = selection.Publisher.Check(publisher)
		}
		if err != nil {
			return domain.WorkflowLaunch{}, workflowSelectionError{err}
		}
	}
	bound, err := plan.WithAgents(agents, publisher)
	if err != nil {
		return domain.WorkflowLaunch{}, err
	}
	return domain.WorkflowLaunch{
		Reviewers: chosen, NativeReviewers: explicit && !(panel && automatic),
		Snapshot: bound.Digest(), Graph: bound.Snapshot(), Publisher: publisher, ManualPanelFork: manualFork,
	}, nil
}

func (s *Store) panelAutomatic(ctx context.Context, id domain.ProjectID, review *flow.ReviewerSelection) (bool, error) {
	if review != nil && review.AutoReview != nil {
		return *review.AutoReview, nil
	}
	project, found, err := s.GetProject(ctx, string(id))
	if err != nil || !found {
		return false, errors.Join(err, errors.New("review project unavailable"))
	}
	return project.Config.AutoReview, nil
}

type WorkflowPublisherResolver func(context.Context) (domain.WorkflowPublisher, error)

func (s *Store) SetWorkflowPublisherResolver(resolve WorkflowPublisherResolver) {
	s.workflowPublisher = resolve
}

func (s *Store) currentPublisher(ctx context.Context) (domain.WorkflowPublisher, error) {
	if s.workflowPublisher != nil {
		if p, err := s.workflowPublisher(ctx); err == nil && p.Approved() {
			return p, nil
		}
	}
	return domain.WorkflowPublisher{}, domain.ErrPublisherUnavailable
}

// Validate registered access without opening a checkout. File contents and
// GitHub comparison identity can only be checked at the pinned commit.
func (s *Store) workflowAccess(ctx context.Context, id domain.ProjectID, p flow.Plan, selection *flow.ReviewerSelection, agents map[string]flow.TaskAgentSettings) error {
	panel := len(p.PanelRoles()) > 0
	if !panel || selection != nil && selection.AutoReview != nil && !*selection.AutoReview {
		return nil
	}
	project, ok, err := s.GetProject(ctx, string(id))
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("review project unavailable")
	}
	if err := s.panelRepository(ctx, id, project); err != nil {
		return err
	}
	if selection == nil {
		selection = &flow.ReviewerSelection{}
	}
	roster, _ := panelRoster(project.Config, selection)
	return s.bindPanel(ctx, id, p, panelMembers(roster), agents)
}

func (s *Store) panelRepository(ctx context.Context, id domain.ProjectID, project domain.ProjectRecord) error {
	var err error
	if project.Kind == domain.ProjectKindScratch {
		return workflowSelectionError{errors.New("Choose a registered Git project for automatic review.")}
	}
	var repos []domain.WorkspaceRepoRecord
	if project.Kind == domain.ProjectKindWorkspace {
		repos, err = s.ListWorkspaceRepos(ctx, string(id))
		if err != nil {
			return err
		}
	}
	github := func(origin string) bool {
		repo, err := domain.ParseRepositoryIdentity(origin)
		return err == nil && repo.Host == "github.com"
	}
	root := (github(project.RepoOriginURL) || github(project.Config.CanonicalRepoURL))
	if !root && !slices.ContainsFunc(repos, func(r domain.WorkspaceRepoRecord) bool {
		return r.GitStatus.WithDefault() == domain.GitStatusReady && github(r.RepoOriginURL)
	}) {
		return workflowSelectionError{errors.New("Choose a project with a registered GitHub repository for panel comparisons.")}
	}
	return nil
}

type WorkflowAgentResolver func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error)

func (s *Store) SetWorkflowAgentResolver(resolve WorkflowAgentResolver) { s.workflowAgent = resolve }
func (s *Store) resolveAgent(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
	if s.workflowAgent == nil {
		return flow.TaskAgentSettings{}, errors.New("task agent catalogue unavailable")
	}
	return s.workflowAgent(ctx, id, r)
}

func (s *Store) CheckPinnedAgent(ctx context.Context, id domain.ProjectID, r flow.Role) error {
	if r.Agent == nil {
		return errors.New("missing pinned task agent settings")
	}
	r.Model, r.Effort = r.Agent.Model, r.Agent.Effort
	cfg, err := s.resolveAgent(ctx, id, r)
	if err != nil {
		return err
	}
	if cfg != *r.Agent {
		return fmt.Errorf("restore the approved model, effort and account for %s", r.Harness)
	}
	return nil
}

// An inconclusive host lookup cannot revoke a durable agent assignment.
var ErrPanelLookup = errors.New("reviewer settings unavailable")

// CheckPanel compares effective host settings, including defaults. Neither
// a blank model nor a blank effort grants a role permission to choose one.
func (s *Store) CheckPanel(ctx context.Context, id domain.ProjectID, p flow.Plan, members []domain.TaskReviewer) error {
	return s.bindPanel(ctx, id, p, members, nil)
}

func (s *Store) bindPanel(ctx context.Context, id domain.ProjectID, p flow.Plan, members []domain.TaskReviewer, agents map[string]flow.TaskAgentSettings) error {
	if err := p.CheckReviewers(members); err != nil {
		return workflowSelectionError{err}
	}
	roles := p.PanelRoles()
	if len(roles) == 0 {
		return nil
	}
	i := 0
	for _, member := range members {
		if member.Disabled {
			continue
		}
		name := roles[i]
		i++
		role := p.PanelRole(name)
		want := reviewerRole(domain.ReviewerConfig{Harness: member.Harness, AgentConfig: member.AgentConfig})
		saved, err := s.resolveAgent(ctx, id, want)
		if err != nil {
			return fmt.Errorf("reviewers[%d]: %s: %w: %w", i-1, name, ErrPanelLookup, err)
		}
		// An unspecified role constraint inherits this reviewer's effective
		// selection. Explicit constraints must resolve to that same agent.
		if role.Model == "default" {
			role.Model = want.Model
		}
		if role.Effort == "default" {
			role.Effort = want.Effort
		}
		actual := saved
		if role.Model != want.Model || role.Effort != want.Effort {
			actual, err = s.resolveAgent(ctx, id, role)
			if err != nil {
				return fmt.Errorf("%s: %w: %w", name, ErrPanelLookup, err)
			}
		}
		if actual != saved || role.Agent != nil && *role.Agent != actual {
			return workflowSelectionError{fmt.Errorf("reviewers[%d]: match %s to %s · %s · %s and the approved host account", i-1, name, want.Harness, saved.Model, saved.Effort)}
		}
		if agents != nil {
			agents[p.PanelAgentKey(name)] = actual
		}
	}
	return nil
}

func (s *Store) CheckWorkflowAgents(ctx context.Context, p flow.Plan, automatic bool) error {
	if automatic && len(p.PanelRoles()) > 0 && !p.Publisher().Approved() {
		return domain.ErrPublisherMissing
	}
	for _, agent := range p.RequiredReaders(automatic) {
		r := p.Role(agent.Key())
		if r.Agent == nil {
			return fmt.Errorf("missing task agent settings for %s", agent.Role)
		}
	}
	return nil
}

// Called before the daemon starts recovery. A failed stop leaves the entire
// set owned and fenced for the next startup, including already stopped peers.
func (s *Store) DeleteObsoleteWorkflows(ctx context.Context, stop func(context.Context, domain.SessionID) error) error {
	ids, err := s.qr.ObsoleteWorkflowSessions(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		// Background recovery cannot finish an interrupted operation until
		// startup returns. Use its validated identity only for teardown of
		// this fenced root and its children. Never resume the command.
		root, err := s.taskRoot(ctx, id)
		if err != nil {
			return err
		}
		stopCtx := ctx
		op, err := s.qr.GetActiveTaskOperation(ctx, string(root))
		if err == nil {
			stopCtx, err = s.TaskOperationContext(ctx, op.ID)
			if err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := stop(stopCtx, id); err != nil {
			return fmt.Errorf("confirm obsolete workflow shutdown for %s: %w", id, err)
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTxDB(ctx, "remove obsolete workflow state", func(q *gen.Queries, tx gen.DBTX) error {
		if err := retainObsoleteGroupCharges(ctx, q, tx); err != nil {
			return err
		}
		// Preserve account totals and session ID floors before the ordinary
		// cascades. Never let a late callback target a recycled session ID.
		for _, id := range ids {
			if err := foldDeletedSessionAccountUsage(ctx, q, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO session_num_floors(id_prefix,max_num)
 SELECT COALESCE(project_id,?),num FROM sessions WHERE id=?
 ON CONFLICT(id_prefix) DO UPDATE SET max_num=MAX(max_num,excluded.max_num)`, standaloneSessionIDPrefix, id); err != nil {
				return err
			}
			for _, stmt := range []string{
				`UPDATE conversation_branches SET parent_branch_id=NULL,fork_after_turn_id=NULL,replaced_turn_id=NULL WHERE conversation_id IN (SELECT id FROM conversations WHERE session_id=?)`,
				`UPDATE conversation_turns SET retry_of_turn_id=NULL WHERE conversation_id IN (SELECT id FROM conversations WHERE session_id=?)`,
				`DELETE FROM change_log WHERE session_id=?`,
			} {
				if _, err := tx.ExecContext(ctx, stmt, id); err != nil {
					return err
				}
			}
		}

		if err := q.ClearObsoleteStops(ctx); err != nil {
			return err
		}
		if err := q.ClearObsoleteSessions(ctx); err != nil {
			return err
		}
		if err := q.ClearObsoleteRoots(ctx); err != nil {
			return err
		}
		if err := q.ClearOldWorkflowSnapshots(ctx); err != nil {
			return err
		}
		return q.ClearObsoleteGraphs(ctx)
	})
}

// Transfer the same readings the group counted while these members existed.
// The transaction deletes the source sessions and the fence together with
// this write, so an interrupted startup cannot charge the group twice.
func retainObsoleteGroupCharges(ctx context.Context, q *gen.Queries, tx gen.DBTX) error {
	members, err := q.ObsoleteWorkflowGroups(ctx)
	if err != nil || len(members) == 0 {
		return err
	}
	groups := make(map[domain.SessionID]string, len(members))
	roots := make([]domain.SessionID, 0, len(members))
	for _, m := range members {
		roots = append(roots, m.TaskID)
		groups[m.TaskID] = m.GroupID
	}
	return forEachTaskCharge(ctx, q, roots, func(root domain.SessionID, harness string, amount float64) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO budget_charges(group_id,harness,amount) VALUES(?,?,?)`, groups[root], harness, amount)
		return err
	})
}

// SimulationDefinitions only reads the selected project's catalogue. In
// particular it never resolves launch settings, accounts or a worktree.
func (s *Store) SimulationDefinitions(ctx context.Context, id domain.ProjectID) ([]flow.Definition, error) {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return nil, ErrWorkflowScope
	}
	if _, found, err := s.GetProject(ctx, string(id)); err != nil || !found {
		return nil, errors.New("simulation project unavailable")
	}
	return workflowDefinitions(ctx, s.qr, id)
}

// ResolveRootWorkflow is for new launches and ordinary task handover only.
// Return the effective reference alongside its host-validated binding so
// admission, input reservation and persistence can all use the same choice.
func (s *Store) ResolveRootWorkflow(ctx context.Context, project domain.ProjectID, kind domain.SessionKind, parent domain.SessionID, selection flow.Selection) (string, domain.WorkflowLaunch, error) {
	effective, err := selection.ForRoot(kind, parent)
	if err != nil || effective.Ref == "" {
		return "", domain.WorkflowLaunch{}, err
	}
	docs, err := workflowDefinitions(ctx, s.qr, project)
	if err != nil {
		return "", domain.WorkflowLaunch{}, err
	}
	for _, d := range docs {
		if d.Ref == effective.Ref && d.Family != nil && d.Family.Archived {
			return "", domain.WorkflowLaunch{}, workflowSelectionError{errors.New("restore the archived workflow or choose a published revision")}
		}
	}
	launch, err := s.resolveWorkflow(ctx, project, effective, docs)
	if err != nil {
		return "", domain.WorkflowLaunch{}, err
	}
	return effective.Ref, launch, nil
}
