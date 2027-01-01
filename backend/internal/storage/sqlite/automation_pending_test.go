package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestAutomationPendingTransaction(t *testing.T) {
	ctx := t.Context()
	db := openForkBaselineTestDB(t)
	require.NoError(t, migrate(db))
	st := store.NewStore(db, db)
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	require.NoError(t, st.EnsureWorkQueue(ctx, "p", "lane", now))
	queue, _, err := st.GetWorkQueue(ctx, "p")
	require.NoError(t, err)
	_, err = st.SetWorkQueueRunning(ctx, "p", queue.Revision, true, queue.CompletionRule, now)
	require.NoError(t, err)
	grant := &domain.AutomationDraftGrant{HostID: "host", ProjectID: "p", LaneID: "lane", MaxDrafts: 3, ExpiresAt: now.Add(time.Hour), MarkPending: true,
		Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "reviewed", Permissions: domain.PermissionModeDefault}}}
	a, err := st.CreateAutomation(ctx, domain.Automation{ID: "a", DisplayName: "Daily", Prompt: "work", Target: domain.AutomationStandalone,
		Kind: domain.KindWorker, Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DraftGrant: grant,
		Enabled: true, RRuleText: "FREQ=DAILY", Timezone: "UTC", NextRunAt: now, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	run, _, err := st.CreateAutomationRun(ctx, domain.AutomationRun{ID: "run", AutomationID: a.ID, Status: domain.AutomationRunSpawning, ScheduledFor: now, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{AutomationInvocation: true, AutomationRunID: &run.ID,
		Kind: domain.KindWorker, Harness: a.Harness, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	c, err := st.CreateConversation(ctx, "chat", domain.ConversationScopeSession, "", rec.ID, now)
	require.NoError(t, err)
	require.NoError(t, st.AdoptProviderTurn(ctx, c.ID, rec.ID, "generation", "turn", "provider", now))
	require.NoError(t, st.BindAutomationTurn(ctx, run.ID, rec.ID, "turn"))
	_, err = st.MarkAutomationRunRunning(ctx, run.ID, rec.ID, now)
	require.NoError(t, err)
	signed := caller.WithAutomationIdentity(ctx, string(rec.ID), "", rec.CreatedAt.Format(time.RFC3339Nano), string(run.ID))
	create := func(id string) domain.WorkQueueItem {
		t.Helper()
		item, err := st.CreateAutomationDraft(signed, domain.WorkQueueItem{ID: id, ProjectID: "p", LaneID: "lane", Draft: true,
			Title: id, Prompt: "propose", Category: "other", CreatedAt: now,
			CreationHash:  domain.AutomationDraftFingerprint("p", "lane", id, "propose", "other"),
			RaisedByAgent: &domain.WorkQueueAgent{SessionID: rec.ID, RunID: run.ID, Name: "worker"}}, "host", id)
		require.NoError(t, err)
		item.Draft = false
		return item
	}
	mark := func(item domain.WorkQueueItem) error {
		return st.TransitionAutomationDraft(signed, &item, rec.ID, "host")
	}
	edited := create("edited")
	original := edited
	edited.Draft = true
	edited.Prompt = "human edit"
	require.NoError(t, st.EditWorkQueueItem(ctx, edited))
	require.ErrorIs(t, mark(original), domain.ErrWorkQueueConflict)
	edited.Revision++
	edited.Draft = false
	require.ErrorIs(t, mark(edited), domain.ErrAutomationDraftDenied)
	item := create("proposal")
	require.ErrorIs(t, st.TransitionWorkQueueDraft(signed, &item, rec.ID), domain.ErrAutomationDraftDenied)
	require.ErrorIs(t, st.TransitionAutomationDraft(signed, &item, "different", "host"), domain.ErrAutomationDraftDenied)
	require.ErrorIs(t, st.TransitionAutomationDraft(signed, &item, rec.ID, "other"), domain.ErrAutomationDraftDenied)
	for _, tc := range []struct{ name, change, restore string }{
		{"lost turn", "UPDATE automation_runs SET chat_turn_id='other'", "UPDATE automation_runs SET chat_turn_id='turn'"},
		{"previous admission", "UPDATE work_queue_items SET attempt='old'", "UPDATE work_queue_items SET attempt=''"},
		{"creator", "UPDATE work_queue_items SET raised_by_run_id='earlier'", "UPDATE work_queue_items SET raised_by_run_id='run'"},
		{"settings", `UPDATE work_queue_items SET settings_json=json_set(settings_json,'$.lead.agentConfig.model','different')`, `UPDATE work_queue_items SET settings_json=json_set(settings_json,'$.lead.agentConfig.model','reviewed')`},
		{"dependency", "INSERT INTO work_queue_dependencies(item_id,dependency_id) VALUES('proposal','edited')", "DELETE FROM work_queue_dependencies"},
		{"origin", `UPDATE automation_runs SET event_input='{"origin":["upstream"]}'`, "UPDATE automation_runs SET event_input=''"},
		{"completion", `UPDATE automation_runs SET event_input='{"fields":{"automationOrigin":{"boolean":true}}}'`, "UPDATE automation_runs SET event_input=''"},
		{"released after edit", "UPDATE automation_runs SET released_from=1", "UPDATE automation_runs SET released_from=NULL"},
		{"opt out", "UPDATE automation_runs SET mark_pending_override=FALSE", "UPDATE automation_runs SET mark_pending_override=NULL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forkExec(t, db, tc.change)
			defer forkExec(t, db, tc.restore)
			require.Error(t, mark(item))
			forkCount(t, db, "SELECT count(*) FROM work_queue_items WHERE id='proposal' AND draft AND revision=1", 1)
		})
	}
	// An injected workflow must still pass normal reader resolution, even
	// before the transaction rejects settings outside the grant.
	for _, example := range workflow.ExampleDefinitions() {
		if example.Ref == "team.research@1" {
			_, err := st.EditWorkflow(ctx, "p", "publish", "", example)
			require.NoError(t, err)
		}
	}
	readerErr := errors.New("reader unavailable")
	st.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, workflow.Role) (workflow.TaskAgentSettings, error) {
		return workflow.TaskAgentSettings{}, readerErr
	})
	injected := item
	injected.Settings.WorkflowRef = "team.research@1"
	injected.Attachments = []domain.WorkQueueAttachment{{Path: "source.txt", Bytes: 1}}
	require.ErrorIs(t, mark(injected), readerErr)
	forkCount(t, db, "SELECT count(*) FROM work_queue_draft_mutations", 0)

	// Concurrent deliveries can both acknowledge the same transition.
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- mark(item) }()
	}
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	forkCount(t, db, "SELECT count(*) FROM work_queue_draft_mutations", 1)
	forkCount(t, db, "SELECT count(*) FROM work_queue_items WHERE id='proposal' AND NOT draft AND revision=2", 1)
	revoked := create("revoked")
	_, err = st.AutomationPendingReceipt(signed, "host", "p", revoked.ID)
	require.NoError(t, err)
	a.DraftGrant = nil
	_, updated, err := st.UpdateAutomation(ctx, a, nil)
	require.NoError(t, err)
	require.True(t, updated)
	require.ErrorIs(t, mark(revoked), domain.ErrAutomationDraftDenied)
	require.ErrorIs(t, mark(item), domain.ErrAutomationDraftDenied)
}
