package session

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/stretchr/testify/require"
)

func TestAndroidStandaloneReceipt(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := &Service{store: store}
	row := domain.SessionRecord{ID: "chat-1", Kind: domain.KindWorker, ClientRequestMode: domain.SessionModeChat, ClientRequestID: "exact", ClientRequestHash: "original"}
	for _, project := range []domain.ProjectID{"", " ", "__standalone__"} {
		_, err := svc.TaskLaunchDefaults(ctx, project, "")
		require.Error(t, err)
		_, err = svc.TaskReceipt(ctx, project, "exact")
		require.Error(t, err)
	}
	// Scope checks precede even the incomplete-receipt signal.
	for _, change := range []func(*domain.SessionRecord){
		func(r *domain.SessionRecord) { r.ProjectID = "project" },
		func(r *domain.SessionRecord) { r.Kind = domain.KindOrchestrator },
		func(r *domain.SessionRecord) { r.TaskParentID = "other" },
		func(r *domain.SessionRecord) { r.ClientRequestMode = domain.SessionModeTUI },
		func(r *domain.SessionRecord) { r.IsTaskPreparation = true },
	} {
		other := row
		change(&other)
		for _, committed := range []bool{false, true} {
			other.ClientRequestCommitted = committed
			store.sessions[row.ID] = other
			id, err := svc.StandaloneReceipt(ctx, "exact")
			require.NoError(t, err)
			require.Empty(t, id)
		}
	}
	store.sessions[row.ID] = row
	id, err := svc.StandaloneReceipt(ctx, "exact")
	var failure *apierr.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "CLIENT_REQUEST_INCOMPLETE", failure.Code)
	require.Empty(t, id)
	row.ClientRequestCommitted = true
	store.sessions[row.ID] = row
	id, err = svc.StandaloneReceipt(ctx, "different")
	require.NoError(t, err)
	require.Empty(t, id)
	id, err = svc.StandaloneReceipt(ctx, "exact")
	require.NoError(t, err)
	require.Equal(t, row.ID, id)
}

func TestReviewedAutomationBeforeDispatch(t *testing.T) {
	project := domain.ProjectRecord{ID: "lab", Config: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}}
	cmd := &fakeCommander{}
	readiness := &fakeAgentReadiness{snapshot: domain.AgentReadinessSnapshot{EffectiveReadiness: domain.AgentReadinessNotReady}}
	svc := &Service{manager: cmd, agentReadiness: readiness}
	cfg := ports.SpawnConfig{PairedTaskLaunch: true, ProjectID: "lab", Kind: domain.KindWorker, Harness: domain.HarnessCodex, WorkflowRef: "team.build@1", WorkflowReaderKey: "checked", AutoReviewOverride: new(true)}
	cfg.ExpectedLaunchKey = sessionmanager.LaunchDefaults(project, cfg.Harness).AutomationKey(cfg.AutoReviewOverride, false)
	spawn := func() error {
		_, _, _, err := svc.spawnWithPolicy(t.Context(), cfg, project)
		return err
	}
	require.Error(t, spawn())
	require.Equal(t, "claude-code", readiness.agentID)
	require.Zero(t, cmd.spawnCalls)
	cfg.TaskReviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}
	require.Error(t, spawn())
	require.Equal(t, "codex", readiness.agentID)
	require.Zero(t, cmd.spawnCalls)
	cfg.TaskReviewers = nil
	cfg.WorkflowPanelKey = "panel"
	require.Error(t, spawn())
	cfg.WorkflowPublisher = &domain.WorkflowPublisher{ID: 1, Login: "operator"}
	require.NoError(t, spawn())
	require.True(t, *cmd.spawnedCfg.AutoReviewOverride)
	require.Nil(t, cmd.spawnedCfg.ReviewerOverride)
	require.False(t, cmd.spawnedCfg.AutoMergeEnabled)
	cfg.PairedTaskLaunch = false
	require.Error(t, spawn())
	cfg.PairedTaskLaunch = true
	project.Config.AutoReview = true
	cfg.AutoReviewOverride = new(false)
	cfg.ExpectedLaunchKey = sessionmanager.LaunchDefaults(project, cfg.Harness).AutomationKey(cfg.AutoReviewOverride, false)
	require.Error(t, spawn())
	cfg.WorkflowPanelKey = ""
	cfg.WorkflowPublisher = nil
	require.NoError(t, spawn())
	require.False(t, *cmd.spawnedCfg.AutoReviewOverride)
	require.Equal(t, 2, cmd.spawnCalls)
	require.Equal(t, 2, readiness.calls)
}
