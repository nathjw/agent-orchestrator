package store

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestWorkflowPanelSourceAndIdentity(t *testing.T) {
	same := domain.ReviewerConfig{Harness: domain.ReviewerCodex}
	project := domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{same, same}}
	direct, source := panelRoster(project, &flow.ReviewerSelection{Worker: "codex"})
	require.Contains(t, source, "lead")
	require.Equal(t, []domain.ReviewerConfig{same, same, same}, direct)
	members := panelMembers(direct)
	require.Equal(t, "primary", members[0].ID)
	require.Equal(t, "additional-1", members[1].ID)
	require.Equal(t, "additional-2", members[2].ID)
	queued, source := panelRoster(project, &flow.ReviewerSelection{Worker: "codex", Reviewers: []domain.ReviewerConfig{}})
	require.Empty(t, queued)
	require.Equal(t, "Work item", source)
}

func TestWorkflowPanelKeyRequiresAutomaticQueueCaller(t *testing.T) {
	for _, settings := range []domain.WorkQueueSettings{
		{AutoReview: true}, {WorkflowRef: "team.caller@1", AutoMerge: true},
		{TaskType: domain.TaskPlanning, WorkflowRef: domain.PlanningWorkflow, AutoReview: true},
	} {
		settings.WorkflowPanelKey = "untrusted"
		_, err := new(Store).queueSnapshot(t.Context(), &domain.WorkQueueItem{ProjectID: "project", Settings: settings, Draft: true})
		require.ErrorIs(t, err, domain.ErrPanelChanged)
	}
}
