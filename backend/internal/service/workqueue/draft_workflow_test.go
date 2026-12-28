package workqueue

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestAgentDraftWorkflowLifecycle(t *testing.T) {
	s, st, rt := fixture(t)
	s.d.Attachments = attachmentstore.New(t.TempDir())
	creator := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	editor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	operatorCtx := t.Context()
	defaults := settingsFixture()
	defaults.AutoReview, defaults.AutoMerge, defaults.UseMemories = true, true, true
	defaults.Reviewer = domain.ReviewerConfig{Harness: domain.ReviewerClaudeCode}
	defaults.AdditionalReviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}
	defaults.TaskAgents = []domain.AgentPreset{{Name: "Check", Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto}}}
	saveDefaults := func() {
		t.Helper()
		ok, err := st.UpdateProjectSettings(operatorCtx, "p", "Project", domain.ProjectConfig{WorkQueueDefaults: &defaults})
		require.NoError(t, err)
		require.True(t, ok)
	}
	saveDefaults()
	const published = "team.build@1"
	copy, err := st.EditWorkflow(operatorCtx, "p", "copy", domain.ImplementationWorkflow, workflow.Definition{Ref: published})
	require.NoError(t, err)
	_, err = st.EditWorkflow(operatorCtx, "p", "publish", "", copy.Definition)
	require.NoError(t, err)
	start(t, s)
	ctx := draftContext(t, creator.ID)
	editCtx := draftContext(t, editor.ID)
	proposal := AgentDraftInput{ClientRequestID: "trial", Title: "Trial", Description: "Test", WorkflowRef: draftString(domain.ImplementationWorkflow)}
	first, err := s.Raise(ctx, "p", creator.ID, proposal)
	require.NoError(t, err)
	require.Equal(t, domain.ImplementationWorkflow, first.Settings.WorkflowRef)
	require.NotEmpty(t, first.Settings.WorkflowSnapshot)
	defaults.AutoMerge = false
	defaults.WorkflowRef = published
	saveDefaults()
	replay, err := s.Raise(ctx, "p", creator.ID, proposal)
	require.NoError(t, err)
	require.Equal(t, first, replay)
	for _, choice := range []*string{nil, draftString(published)} {
		changed := proposal
		changed.WorkflowRef = choice
		_, err := s.Raise(ctx, "p", creator.ID, changed)
		var api *apierr.Error
		require.ErrorAs(t, err, &api)
		require.Equal(t, "WORK_QUEUE_CHANGED", api.Code)
	}
	defaults.AutoMerge = true
	defaults.WorkflowRef = ""
	saveDefaults()
	files := attachmentBytes("evidence.txt", "Keep me")
	original, err := s.Raise(ctx, "p", creator.ID, AgentDraftInput{ClientRequestID: "second", Title: "Follow-up", Description: "Brief", Attachments: &files, DependencyIDs: []string{first.ID}})
	require.NoError(t, err)
	require.Equal(t, defaults, original.Settings)
	item := original
	edit := func(patch AgentDraftEdit, ref, field string) {
		t.Helper()
		patch.Revision = item.Revision
		result, err := s.EditDraft(editCtx, "p", item.ID, editor.ID, patch)
		require.NoError(t, err)
		require.Equal(t, []string{field}, result.ChangedFields)
		item, err = s.ReadDraft(ctx, "p", item.ID, creator.ID)
		require.NoError(t, err)
		require.Equal(t, result.Item, item)
		want := original.Settings
		want.WorkflowRef = ref
		if ref != "" {
			require.NotEmpty(t, item.Settings.WorkflowSnapshot)
			want.WorkflowSnapshot = item.Settings.WorkflowSnapshot
		}
		require.Equal(t, want, item.Settings)
		require.Equal(t, original.Attachments, item.Attachments)
		require.Equal(t, original.DependencyIDs, item.DependencyIDs)
		require.Equal(t, original.RaisedByAgent, item.RaisedByAgent)
		require.Equal(t, original.LaneID, item.LaneID)
		require.True(t, item.Draft)
		require.Equal(t, defaults, view(t, s).Defaults)
		sweep(t, s, 2)
		require.Zero(t, rt.launches)
		require.Empty(t, rt.work)
	}
	edit(AgentDraftEdit{WorkflowRef: draftString(domain.ImplementationWorkflow)}, domain.ImplementationWorkflow, "workflowRef")
	require.Equal(t, first.Settings.WorkflowSnapshot, item.Settings.WorkflowSnapshot)
	edit(AgentDraftEdit{WorkflowRef: draftString(published)}, published, "workflowRef")
	snapshot := item.Settings.WorkflowSnapshot
	require.NotEqual(t, first.Settings.WorkflowSnapshot, snapshot)
	edit(AgentDraftEdit{Title: draftString("Revised")}, published, "title")
	require.Equal(t, snapshot, item.Settings.WorkflowSnapshot)
	// Clearing is the editor's Default even when new items inherit a specific revision.
	defaults.WorkflowRef = domain.ImplementationWorkflow
	saveDefaults()
	inherited, err := s.Raise(ctx, "p", creator.ID, AgentDraftInput{ClientRequestID: "inherited", Title: "Inherited", Description: "Brief"})
	require.NoError(t, err)
	require.Equal(t, first.Settings, inherited.Settings)
	edit(AgentDraftEdit{WorkflowRef: draftString("")}, "", "workflowRef")
	_, err = s.EditDraft(editCtx, "p", item.ID, editor.ID, AgentDraftEdit{Revision: original.Revision, WorkflowRef: draftString(published)})
	require.Error(t, err)
	require.Equal(t, item, read(t, s, item.ID))
}

func TestAgentDraftWorkflowValidation(t *testing.T) {
	s, st, _ := implementationFixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	operatorCtx := t.Context()
	require.NoError(t, st.UpsertProject(operatorCtx, domain.ProjectRecord{ID: "other", Path: t.TempDir(), RegisteredAt: time.Now()}))
	for _, project := range []domain.ProjectID{"p", "other"} {
		copy, err := st.EditWorkflow(operatorCtx, project, "copy", domain.ImplementationWorkflow, workflow.Definition{Ref: "team.private@1"})
		require.NoError(t, err)
		if project == "other" {
			_, err = st.EditWorkflow(operatorCtx, project, "publish", "", copy.Definition)
			require.NoError(t, err)
		}
	}
	for _, example := range workflow.ExampleDefinitions() {
		if example.Ref == "team.review-panel@1" {
			_, err := st.EditWorkflow(operatorCtx, "p", "publish", "", example)
			require.NoError(t, err)
		}
	}
	ctx := draftContext(t, actor.ID)
	input := AgentDraftInput{ClientRequestID: "original", Title: "Trial", Description: "Brief"}
	original, err := s.Raise(ctx, "p", actor.ID, input)
	require.NoError(t, err)
	input.ClientRequestID = "rejected"
	input.WorkflowRef = draftString(domain.ImplementationWorkflow)
	_, err = s.Raise(t.Context(), "p", actor.ID, input)
	var api *apierr.Error
	require.ErrorAs(t, err, &api)
	require.Equal(t, "WORK_QUEUE_AGENT_REQUIRED", api.Code)
	for _, ref := range []string{"bad", "team.test@0", "unknown@1", "team.private@1", "team.review-panel@1", domain.PlanningWorkflow} {
		input.WorkflowRef = &ref
		_, err = s.Raise(ctx, "p", actor.ID, input)
		require.ErrorAs(t, err, &api, ref)
		require.Equal(t, "INVALID_WORK_QUEUE", api.Code, ref)
		if ref == "team.review-panel@1" {
			require.Contains(t, api.Message, "callable only")
		}
		if ref == "team.private@1" {
			require.Contains(t, api.Message, "publish team.private@1 in this project")
		}
		_, err = s.EditDraft(ctx, "p", original.ID, actor.ID, AgentDraftEdit{Revision: original.Revision, Title: draftString("Rejected"), WorkflowRef: &ref})
		require.ErrorAs(t, err, &api, ref)
		require.Equal(t, "INVALID_WORK_QUEUE", api.Code, ref)
		require.Equal(t, original, read(t, s, original.ID))
	}
	input.WorkflowRef = draftString("")
	_, err = s.Raise(ctx, "p", actor.ID, input)
	require.Error(t, err)
	require.Len(t, view(t, s).Items, 1)
	planning := settingsFixture()
	planning.TaskType = domain.TaskPlanning
	s.d.Defaults = func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return planning, nil }
	input.WorkflowRef = draftString(domain.PlanningWorkflow)
	item, err := s.Raise(ctx, "p", actor.ID, input)
	require.NoError(t, err)
	require.Equal(t, domain.TaskPlanning, item.Settings.TaskType)
	require.Equal(t, domain.PlanningWorkflow, item.Settings.WorkflowRef)
	require.NotEmpty(t, item.Settings.WorkflowSnapshot)
}

func TestAgentDraftWorkflowReaderTransitions(t *testing.T) {
	for _, action := range []string{"mark-pending", "return-to-draft"} {
		t.Run(action, func(t *testing.T) {
			s, st, _ := fixture(t)
			s.d.Attachments = attachmentstore.New(t.TempDir())
			actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
			ctx := draftContext(t, actor.ID)
			reader := workflow.TaskAgentSettings{Model: "survey", Effort: "low", AccountID: "reviewed"}
			st.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, workflow.Role) (workflow.TaskAgentSettings, error) {
				return reader, nil
			})
			settings := settingsFixture()
			settings.TaskType, settings.WorkflowRef = domain.TaskPlanning, "team.research@1"
			for _, example := range workflow.ExampleDefinitions() {
				if example.Ref == settings.WorkflowRef {
					_, err := st.EditWorkflow(t.Context(), "p", "publish", "", example)
					require.NoError(t, err)
				}
			}
			files := attachmentBytes("notes.txt", "Source")
			draft := action == "mark-pending"
			item, err := s.Create(t.Context(), "p", ItemInput{ClientRequestID: "research", Title: "Review", Prompt: "Compare", LaneID: view(t, s).Lanes[0].ID, Settings: &settings, Draft: &draft, Attachments: &files})
			require.NoError(t, err)
			saved, err := s.ReadDraft(ctx, "p", item.ID, actor.ID)
			require.NoError(t, err)
			require.NotEmpty(t, saved.Settings.WorkflowSnapshot)
			change := AgentDraftEdit{Revision: saved.Revision, Transition: &action}
			if draft {
				for _, field := range []*string{&reader.AccountID, &reader.Model, &reader.Effort} {
					original := *field
					*field = "changed"
					_, err = s.EditDraft(ctx, "p", item.ID, actor.ID, change)
					var conflict *apierr.Error
					require.ErrorAs(t, err, &conflict)
					require.Equal(t, "WORKFLOW_READERS_CHANGED", conflict.Code)
					require.Equal(t, saved, read(t, s, item.ID))
					*field = original
				}
			} else {
				st.SetWorkflowAgentResolver(nil)
			}
			result, err := s.EditDraft(ctx, "p", item.ID, actor.ID, change)
			require.NoError(t, err)
			require.Equal(t, !draft, result.Item.Draft)
			require.Equal(t, saved.Settings, result.Item.Settings)
			require.Equal(t, result.Item, read(t, s, item.ID))
			if !draft {
				cleared, err := s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: result.Item.Revision, WorkflowRef: draftString("")})
				require.NoError(t, err)
				require.True(t, cleared.Item.Draft)
				require.Empty(t, cleared.Item.Settings.WorkflowRef)
				require.Empty(t, cleared.Item.Settings.WorkflowSnapshot)
				require.Equal(t, saved.Attachments, cleared.Item.Attachments)
			}
		})
	}
}

func TestImplementationLaunchPrecedence(t *testing.T) {
	s, _, _ := fixture(t)
	project := settingsFixture()
	project.WorkflowRef = "team.project@3"
	p := domain.ProjectRecord{Config: domain.ProjectConfig{WorkQueueDefaults: &project}}
	saved := settingsFixture()
	saved.WorkflowRef = "team.saved@1"
	cleared := settingsFixture()
	for _, tc := range []struct {
		saved    *domain.WorkQueueSettings
		override *string
		want     string
	}{
		{nil, nil, project.WorkflowRef},
		{nil, draftString(saved.WorkflowRef), saved.WorkflowRef},
		{&saved, nil, saved.WorkflowRef},
		{&cleared, nil, domain.ImplementationWorkflow},
	} {
		settings, err := s.launchSettings(t.Context(), p, tc.saved, tc.override)
		require.NoError(t, err)
		choice, err := (workflow.Selection{Ref: settings.WorkflowRef, Task: settings.TaskType}).ForRoot(domain.KindWorker, "")
		require.NoError(t, err)
		require.Equal(t, tc.want, choice.Ref)
	}
	require.Empty(t, cleared.WorkflowRef)
	require.Equal(t, "team.project@3", project.WorkflowRef)
}

func TestImplementationDefaultDraftApprovalRetry(t *testing.T) {
	s, st, _ := implementationFixture(t)
	ctx := t.Context()
	draft := true
	in := ItemInput{Title: "New work", LaneID: view(t, s).Lanes[0].ID, ClientRequestID: "blank", Draft: &draft}
	saved, err := s.Create(ctx, "p", in)
	require.NoError(t, err)
	require.Equal(t, domain.ImplementationWorkflow, saved.Settings.WorkflowRef)
	require.True(t, saved.Draft)
	in.Prompt = "Make the change"
	draft = false
	in.Revision = saved.Revision
	approved, err := s.Edit(ctx, "p", saved.ID, in)
	require.NoError(t, err)
	require.Equal(t, domain.ImplementationWorkflow, approved.Settings.WorkflowRef)
	require.NotEmpty(t, approved.Settings.WorkflowSnapshot)
	approved.Error = "transient failure"
	require.NoError(t, st.UpdateWorkQueueItem(ctx, approved))
	current := read(t, s, saved.ID)
	require.NoError(t, s.Retry(ctx, "p", current.ID, current.Revision))
	retried := read(t, s, current.ID)
	require.Empty(t, retried.Error)
	require.Equal(t, approved.Settings, retried.Settings)
	require.Error(t, s.Retry(ctx, "p", current.ID, current.Revision))
}

func TestImplementationAgentApprovalPinsOmittedDefault(t *testing.T) {
	s, st, _ := implementationFixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	ctx := draftContext(t, actor.ID)
	draft, err := s.Raise(ctx, "p", actor.ID, AgentDraftInput{ClientRequestID: "new", Title: "New work", Description: "Implement this"})
	require.NoError(t, err)
	require.Empty(t, draft.Settings.WorkflowRef)
	approved, err := s.EditDraft(ctx, "p", draft.ID, actor.ID, AgentDraftEdit{Revision: draft.Revision, Transition: draftString("mark-pending")})
	require.NoError(t, err)
	require.False(t, approved.Item.Draft)
	require.Equal(t, domain.ImplementationWorkflow, approved.Item.Settings.WorkflowRef)
	require.NotEmpty(t, approved.Item.Settings.WorkflowSnapshot)
	require.Equal(t, approved.Item.Settings, read(t, s, draft.ID).Settings)
}
