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
	s, st, _ := fixture(t)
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
