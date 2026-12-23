package sessionmanager_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/stretchr/testify/require"
)

type resumedSessions struct {
	*session.Service
	lead   domain.SessionRecord
	caller domain.SessionID
}

func (s resumedSessions) SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error) {
	return domain.Session{SessionRecord: domain.SessionRecord{ID: s.caller}}, nil
}

func (s resumedSessions) Get(context.Context, domain.SessionID) (domain.Session, error) {
	return domain.Session{SessionRecord: s.lead, KanbanColumn: domain.KanbanReady, StatusReadiness: "ready", PRs: []domain.PRFacts{{URL: "https://github.com/a/b/pull/1", Number: 1, HeadSHA: "A", CI: domain.CIPassing}}}, nil
}

func TestGroupBudgetDuringQueuedProvisioningWorkflow(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeTUI, domain.SessionModeChat} {
		t.Run(string(mode), func(t *testing.T) {
			st, lead := sessionmanager.ResumedWorkflowLead(t, mode)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			work, _, err := st.GetCoordinationWork(ctx, domain.WorkQueueLeadRequestID("queued"))
			require.NoError(t, err)
			runtime := workqueue.SessionRuntime{Store: st, Sessions: resumedSessions{lead: lead, caller: work.CallerSessionID}, Coordination: coordination.New(coordination.Deps{Store: st})}
			queue := workqueue.New(workqueue.Deps{Store: st, Runtime: runtime})
			for range 3 {
				_, err := queue.Reconcile(ctx, lead.ProjectID)
				require.NoError(t, err)
			}
			item, _, err := st.GetWorkQueueItem(ctx, "queued")
			require.NoError(t, err)
			require.Equal(t, "running", item.Phase)
			require.Equal(t, lead.ID, item.LeadSessionID)
			host := &workflow.Host{Coordinator: &workflow.Coordinator{Store: st}, Lifecycle: lifecycle.New(st, nil), Merge: &workqueue.TaskMergeService{Runtime: runtime, Store: st}}
			done := host.Start(ctx, slog.Default())
			defer func() { cancel(); <-done }()
			require.Eventually(t, func() bool {
				saved, _, err := st.GetWorkQueueItem(ctx, item.ID)
				return err == nil && saved.Outcome == "completed" && saved.LeadSessionID == lead.ID
			}, 5*time.Second, 10*time.Millisecond)
			owner, err := st.WorkflowOwner(ctx, lead.ID)
			require.NoError(t, err)
			view, err := host.View(ctx, workflow.Run{Root: lead.ID, ID: owner.RunID})
			require.NoError(t, err)
			require.Equal(t, false, view.State.Context["assign"])
			require.Empty(t, view.Commands)
			receipts := 0
			for _, sig := range view.Signals {
				if sig.Receipt != "" {
					receipts++
				}
			}
			require.Equal(t, 1, receipts)
		})
	}
}
