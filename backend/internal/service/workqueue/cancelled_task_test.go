package workqueue

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func acceptCancelledTask(t *testing.T, st *sqlite.Store, id domain.SessionID) {
	t.Helper()
	task, _, err := st.GetTaskWorkflow(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = taskworkflow.New(st, queueHoldEffects{store: st}).Run(t.Context(), taskworkflow.Request{
		TaskID: id, RequestID: "accept", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCancelledQueueTaskRequiresExplicitReopen(t *testing.T) {
	ctx := t.Context()
	s, st, _, sessions, item, _ := heldQueueFixture(t)
	id := item.LeadSessionID
	manager := sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: t.TempDir()})
	item.Error = manualInterventionPrefix + "task request interrupted."
	if err := st.UpdateWorkQueueItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	item = read(t, s, item.ID)
	if err := s.Cancel(ctx, "p", item.ID, item.Revision); err != nil {
		t.Fatal(err)
	}
	if err := manager.ReopenTaskForResume(ctx, id); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("resume during shutdown: %v", err)
	}
	sweep(t, s, 1)
	cancelled := read(t, s, item.ID)
	if cancelled.State != "completed" || cancelled.Outcome != "cancelled" || !cancelled.CancelRequested || sessions.stops != 1 {
		t.Fatalf("cancellation did not settle: %+v", cancelled)
	}
	acceptCancelledTask(t, st, id)
	queueTaskCommand(t, st, id, domain.TaskArchive)
	if _, err := manager.RestoreWithMode(ctx, id); err != nil {
		t.Fatal(err)
	}
	task, _, err := st.GetTaskWorkflow(ctx, id)
	if err != nil || task.Lifecycle != domain.TaskCompleted {
		t.Fatalf("restored task: %+v %v", task, err)
	}
	if err := manager.ReopenTaskForResume(ctx, id); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("background resume released cancellation: %v", err)
	}
	req := taskworkflow.Request{TaskID: id, RequestID: "manual-reopen", Command: domain.TaskReopen, ExpectedRevision: task.Revision}
	if _, err := manager.ApplyTaskCommand(ctx, req); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("reopen without human authority: %v", err)
	}
	manual := taskworkflow.WithCancelledLeadReopen(ctx, id)
	req.ExpectedRevision--
	if _, err := manager.ApplyTaskCommand(manual, req); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatalf("stale reopen: %v", err)
	}
	if rec, _, err := st.GetSession(ctx, id); err != nil || !rec.WorkQueueHeld {
		t.Fatalf("history or stale command released cancellation: %+v %v", rec, err)
	}
	req.ExpectedRevision = task.Revision
	reopened, err := manager.ApplyTaskCommand(manual, req)
	if err != nil || reopened.Lifecycle != domain.TaskOpen || reopened.Epoch != task.Epoch+1 {
		t.Fatalf("explicit reopen: %+v %v", reopened, err)
	}
	if retry, err := manager.ApplyTaskCommand(ctx, req); err != nil || retry.Epoch != reopened.Epoch {
		t.Fatalf("duplicate reopen: %+v %v", retry, err)
	}
	if err := manager.ReopenTaskForResume(ctx, id); err != nil {
		t.Fatal(err)
	}
	if blocked, err := st.TaskAgentInputBlocked(ctx, id); err != nil || blocked {
		t.Fatalf("input still blocked after reopen: %v %v", blocked, err)
	}
	sweep(t, New(s.d), 2)
	history := read(t, s, item.ID)
	if history.Outcome != "cancelled" || history.State != "completed" || history.LaneID != cancelled.LaneID || !history.CompletedAt.Equal(*cancelled.CompletedAt) || history.Error != cancelled.Error {
		t.Fatalf("reopened queue assignment: %+v", history)
	}
	requests, err := st.ListWorkQueueOwnedRequests(ctx, item.ID)
	if err != nil || len(requests) != 1 || requests[0].Outcome != "cancelled" || len(sessions.resumed) != 0 {
		t.Fatalf("replayed cancelled work: %+v %v", requests, err)
	}
	if held, err := s.HoldWork(ctx, requests[0]); err != nil || !held {
		t.Fatalf("cancelled receipt was released: %v %v", held, err)
	}
	fresh, _, err := st.ReserveCoordinationWork(ctx, domain.CoordinationWork{
		ID: "fresh-work", CallerSessionID: item.OrchestratorID, TargetSessionID: id,
		Operation: "send", RequestHash: "new-input", PayloadJSON: "{}", CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if held, err := s.HoldWork(ctx, fresh); err != nil || held {
		t.Fatalf("new work still held by old cancellation: %v %v", held, err)
	}
}

func TestCancelledQueueTaskDirectResume(t *testing.T) {
	for _, completed := range []bool{false, true} {
		name := "open"
		if completed {
			name = "accepted"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, st, _, _, item, _ := heldQueueFixture(t)
			id := item.LeadSessionID
			if err := s.Cancel(ctx, "p", item.ID, item.Revision); err != nil {
				t.Fatal(err)
			}
			manager := sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: t.TempDir()})
			resume := taskworkflow.WithCancelledLeadReopen(ctx, id)
			if err := manager.ReopenTaskForResume(resume, id); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
				t.Fatalf("released pending shutdown: %v", err)
			}
			sweep(t, s, 1)
			if completed {
				acceptCancelledTask(t, st, id)
			}
			if err := manager.ReopenTaskForResume(resume, id); err != nil {
				t.Fatal(err)
			}
			rec, _, err := st.GetSession(ctx, id)
			if err != nil || rec.ExecutionBlocked() || rec.TaskLifecycle != domain.TaskOpen || rec.Activity.State != domain.ActivityExited {
				t.Fatalf("manual resume admission: %+v %v", rec, err)
			}
		})
	}
}
