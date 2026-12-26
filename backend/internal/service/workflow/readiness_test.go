package workflow

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

// Exercise approval, retained references and real reader delivery. The
// insufficient outcome must now come from a completed pair of readers.
func launchQueueWithSource(t *testing.T) liveQueue {
	h := fixture(t, implementation, false)
	const ref = "team.comparison@8"
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref != "team.research@1" {
			continue
		}
		d.Source = strings.Replace(d.Source, d.Ref, ref, 1)
		d.Ref = ref
		v, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
		require.Equal(t, 1, *v.Definition.Requirements["files"].MinItems)
	}
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	svc := workqueue.New(workqueue.Deps{Store: h.Store, Attachments: attachmentstore.New(h.dir), Now: func() time.Time { return h.now }})
	draft := true
	in := workqueue.ItemInput{Title: "Compare", ClientRequestID: "question", LaneID: "lane", Prompt: "How could AO support foldable Android phones?", Draft: &draft,
		Settings: &domain.WorkQueueSettings{TaskType: domain.TaskPlanning, WorkflowRef: ref, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}}
	question := in.Prompt
	in.Prompt = ""
	item, err := svc.Create(h.ctx, "project", in)
	must(t, err)
	require.True(t, item.Draft)
	draft = false
	in.Revision = item.Revision
	require.Empty(t, item.Prompt)
	_, err = svc.Edit(h.ctx, "project", item.ID, in)
	require.ErrorContains(t, err, "enter a prompt")
	in.Prompt = question
	_, err = svc.Edit(h.ctx, "project", item.ID, in)
	require.ErrorContains(t, err, "Add 1 more file")
	saved, err := svc.Item(h.ctx, "project", item.ID)
	must(t, err)
	require.Equal(t, item.Revision, saved.Revision)
	require.True(t, saved.Draft)
	require.Empty(t, saved.Prompt)
	require.Empty(t, saved.LeadSessionID)
	draft = true
	in.Attachments = &[]workqueue.AttachmentInput{{Name: "question.txt", MimeType: "text/plain", Content: []byte("one source"), Ext: ".txt"}}
	saved, err = svc.Edit(h.ctx, "project", item.ID, in)
	must(t, err)
	draft = false
	in.Revision = saved.Revision
	in.Attachments = &[]workqueue.AttachmentInput{}
	_, err = svc.Edit(h.ctx, "project", item.ID, in)
	require.ErrorContains(t, err, "more file")
	in.Attachments = &[]workqueue.AttachmentInput{{Path: saved.Attachments[0].Path}}
	approved, err := svc.Edit(h.ctx, "project", item.ID, in)
	must(t, err)
	require.Equal(t, saved.Attachments, approved.Attachments)
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	var deliveries atomic.Int32
	t.Cleanup(func() { require.Equal(t, int32(2), deliveries.Load()) })
	h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
		deliveries.Add(1)
		if len(data.Files) != 1 {
			t.Errorf("expected one file, got %v", data.Files)
		}
		for key, file := range data.Files {
			data, err := h.AgentArtifact(ctx, id, request, key, 0)
			if err != nil || string(data) != "one source" || file.Name != "attachment-1.txt" {
				t.Errorf("unexpected source %v, %v", file, err)
			}
		}
	}
	testReaders(t, func(string, assignment) string { return `{"claims":[],"gaps":[]}` })
	return admitTestQueue(h, q, false, beforeTick, nil)
}

func TestWorkflowPublishedPanelChoices(t *testing.T) {
	h := fixture(t, implementation, false)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RegisteredAt: h.now, RepoOriginURL: "https://github.com/org/alpha.git", Config: domain.ProjectConfig{AutoReview: true}}))
	h.Store.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { return testPublisher, nil })
	var security string
	for _, template := range flow.IncludedTemplates() {
		if template.Ref == "ao.security-reviewer@1" {
			security = template.Source
		}
	}
	const audit = "team.audit@2"
	edit := func(r flow.TemplateRequest) flow.Template {
		result, err := h.Store.AgentTemplates(h.ctx, "project", r)
		must(t, err)
		return *result.Template
	}
	edit(flow.TemplateRequest{Operation: "publish", Ref: audit, Source: strings.Replace(security, "ao.security-reviewer@1", audit, 1)})
	var before flow.Selection
	for v := 1; v <= 3; v++ {
		ref := fmt.Sprintf("team.votes@%d", v)
		name := fmt.Sprintf("team.build@%d", v)
		source := panelSources(t)["team.review-panel@1"]
		source = strings.NewReplacer("team.review-panel@1", ref, "ao.security-reviewer@1", audit, "general: {template", "impact-reader: {template", "agent: general", "agent: impact-reader").Replace(source)
		doc, err := flow.Import(source)
		must(t, err)
		inputs := doc.Fields["inputs"].(flow.Record)
		group := doc.Fields["steps"].([]any)[0].(flow.Record)
		branches := group["parallel"].([]any)
		var linked flow.Definition
		switch v {
		case 1:
			delete(inputs, "prompt")
			delete(inputs, "files")
			delete(inputs, "spec")
			group["parallel"] = []any{branches[3], branches[0]}
		case 2:
			delete(inputs, "spec")
			group["parallel"] = []any{branches[0], branches[1], branches[3]}
			linked = flow.Definition{Ref: ref, Source: doc.Canonical(), Published: true}
			// Make the context assignment independent without altering the contract.
			catalogue := flow.TemplateCatalogue{}
			for _, a := range flow.IncludedTemplates() {
				catalogue[a.Ref] = a
			}
			copy, err := flow.Independent(source, "intent", "", catalogue)
			must(t, err)
			doc.Fields["agents"].(flow.Record)["intent"] = copy.Definition
		}
		_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: doc.Canonical()})
		must(t, err)
		parent := flow.Definition{Ref: name, Source: strings.Replace(flow.Implementation, implementation, name, 1)}
		change, err := h.Store.EditWorkflow(h.ctx, "project", "replaceReview", ref, parent)
		must(t, err)
		require.Len(t, change.PanelRoles, v+1)
		require.Empty(t, change.Issues)
		require.Equal(t, ref, change.PanelWorkflow)
		require.Contains(t, change.PanelRoles, "impact-reader")
		if v == 2 {
			require.Empty(t, change.Assignments[1].Template)
			docs, err := h.Store.WorkflowDefinitions(h.ctx, "project")
			must(t, err)
			for i := range docs {
				if docs[i].Ref == ref {
					docs[i] = linked
				}
			}
			same, err := flow.ReplaceReview(parent, ref, docs)
			must(t, err)
			require.Equal(t, change.Definition.Document, same.Source)
			check, err := flow.InspectDefinition(same, docs, "")
			must(t, err)
			require.Equal(t, change.Definition.TaskType, check.Definition.TaskType)
			require.Equal(t, change.PanelRoles, check.PanelRoles)
			require.NotEmpty(t, check.Assignments[1].Template)
			for i, step := range check.Assignments {
				require.Equal(t, change.Assignments[i].With, step.With)
				reader := check.Readers[i]
				reader.Template = change.Readers[i].Template
				require.Equal(t, change.Readers[i], reader)
			}
		}
		_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", change.Definition)
		must(t, err)
		docs, err := h.Store.WorkflowDefinitions(h.ctx, "project")
		must(t, err)
		for _, d := range docs {
			if d.Ref == ref {
				_, c, e := flow.CatalogueEntry(d, docs)
				must(t, e)
				require.Empty(t, c.PanelIssue)
				require.Equal(t, change.PanelRoles, c.Reviewers)
			}
			if d.Ref == name {
				require.Equal(t, change.Definition.Document, d.Source)
			}
		}
		selection := flow.Selection{Ref: name, Harness: "codex", Assign: true}
		if v == 3 {
			_, err = h.Store.ResolveWorkflow(h.ctx, "project", selection)
			require.ErrorContains(t, err, "callable only")
			continue
		}
		review := &flow.ReviewerSelection{Worker: "codex", Launch: &flow.LaunchCheck{Task: domain.TaskImplementation}}
		preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", parent, review)
		must(t, err)
		require.Equal(t, ref, preview.PanelWorkflow)
		require.Equal(t, "implementation", preview.Definition.TaskType)
		selection.PanelKey, selection.Publisher = preview.Panel.Key, preview.WorkflowPublisher
		launch, err := h.Store.ResolveWorkflow(h.ctx, "project", selection)
		must(t, err)
		plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
		must(t, err)
		require.Equal(t, audit, plan.PanelRole("security").Template)
		require.NotNil(t, plan.PanelRole("security").Agent)
		if v == 1 {
			before = selection
			require.Equal(t, []string{"security", "impact-reader"}, plan.PanelRoles())
		}
	}
	later := edit(flow.TemplateRequest{Operation: "publish", Ref: "team.audit@3", Source: strings.Replace(security, "ao.security-reviewer@1", "team.audit@3", 1)})
	edit(flow.TemplateRequest{Operation: "archive", Ref: later.Ref, Revision: later.Revision, Generation: later.Generation})
	_, err := h.Store.ResolveWorkflow(h.ctx, "project", before)
	must(t, err)
	_, err = h.Store.ResolveWorkflow(h.ctx, "other", before)
	require.Error(t, err)
}

func TestWorkflowAnalystReadiness(t *testing.T) {
	h, _, definition, _, _ := setupDesignPanel(t, false, true)
	for _, automatic := range []bool{true, false} {
		for _, merge := range []bool{true, false} {
			review := &flow.ReviewerSelection{Worker: "codex", AutoReview: &automatic, Launch: &flow.LaunchCheck{Task: domain.TaskImplementation, Queued: true, Merge: merge}}
			h.Store.SetWorkflowAgentResolver(testAgentSettings)
			preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", definition, review)
			must(t, err)
			require.Empty(t, preview.IssueOwners)
			selection := flow.Selection{Ref: definition.Ref, Harness: "codex", Review: review, Merge: merge, Queued: true, PanelKey: preview.Panel.Key, Publisher: preview.WorkflowPublisher}
			if automatic {
				review.Reviewers = preview.Panel.Reviewers
				selection.PanelKey = ""
			}
			h.Store.SetWorkflowAgentResolver(func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
				if r.Template == "ao.impact-reader@1" {
					return flow.TaskAgentSettings{}, flow.ErrReviewerModel
				}
				return testAgentSettings(ctx, id, r)
			})
			blocked, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", definition, review)
			must(t, err)
			require.Len(t, blocked.IssueOwners, 1)
			require.Equal(t, "impact-reader", blocked.IssueOwners[0].Agent)
			require.Equal(t, "model", blocked.IssueOwners[0].Reason)
			require.Empty(t, blocked.Panel.Key)
			for _, draft := range []bool{true, false} {
				selection.Draft = draft
				_, err = h.Store.ResolveWorkflow(h.ctx, "project", selection)
				require.ErrorIs(t, err, flow.ErrReviewerModel)
			}
		}
	}
}

// A native Implementation handler has no panel setup. Its analysis agents
// must still resolve on every launch, regardless of their local names.
func TestWorkflowNativeAnalystReadiness(t *testing.T) {
	h, _, _, _, _ := setupDesignPanel(t, false, true)
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref != design {
			continue
		}
		d.Source = strings.NewReplacer("impact-reader: {template", "general: {template", "agent: impact-reader", "agent: general").Replace(d.Source)
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
		review := &flow.ReviewerSelection{Worker: "codex", Launch: &flow.LaunchCheck{Task: domain.TaskImplementation}}
		preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", d, review)
		must(t, err)
		require.Empty(t, preview.Issues)
		require.Nil(t, preview.Panel)
		h.Store.SetWorkflowAgentResolver(func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
			if r.Template == "ao.impact-reader@1" {
				return flow.TaskAgentSettings{}, flow.ErrReviewerAccount
			}
			return testAgentSettings(ctx, id, r)
		})
		_, err = h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: d.Ref, Harness: "codex", Assign: true})
		require.ErrorIs(t, err, flow.ErrReviewerAccount)
		preview, err = h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", d, review)
		must(t, err)
		require.Equal(t, []flow.IssueOwner{{Index: 0, Workflow: d.Ref, Agent: "general", Reason: "account"}}, preview.IssueOwners)

		h.Store.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
			return flow.TaskAgentSettings{}, flow.ErrReviewerUnavailable
		})
		_, err = h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: d.Ref, Harness: "codex", Assign: true})
		var unavailable flow.AgentUnavailable
		require.ErrorAs(t, err, &unavailable)
		require.Equal(t, "general", unavailable.Agent)
		must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
		queue := workqueue.New(workqueue.Deps{Store: h.Store, Now: func() time.Time { return h.now }})
		_, err = queue.Create(h.ctx, "project", workqueue.ItemInput{
			Title: "Build", Prompt: "Implement", LaneID: "lane", ClientRequestID: "unavailable", Draft: new(bool),
			Settings: &domain.WorkQueueSettings{WorkflowRef: d.Ref, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}},
		})
		var refusal *apierr.Error
		require.ErrorAs(t, err, &refusal)
		require.Equal(t, "INVALID_WORK_QUEUE", refusal.Code)
		require.Contains(t, refusal.Message, unavailable.Error())
		return
	}
	t.Fatal("missing Design first example")
}
