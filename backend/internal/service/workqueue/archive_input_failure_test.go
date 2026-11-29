package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestArchivePreservesUnretiredQueueFailure(t *testing.T) {
	for _, diagnostic := range []string{"", "Managed by project work queue"} {
		t.Run(diagnostic, func(t *testing.T) {
			s, st, _, item := followupFixture(t)
			followupPR(t, st, item, 2)
			coord := coordination.New(coordination.Deps{Store: st})
			work, err := coord.TrackQueueInput(t.Context(), "queue-resume-failed", item.LeadSessionID, "Resume assigned work")
			if err != nil {
				t.Fatal(err)
			}
			if err := st.FinishCoordinationWork(t.Context(), work.ID, "failed", "", "provider refused", time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := st.SetCoordinationWakeState(t.Context(), work.ID, "unavailable", diagnostic, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := sqlitetest.ArchiveTask(t.Context(), st, item.LeadSessionID); err != nil {
				t.Fatal(err)
			}
			failures, err := st.ListFailedWorkQueueInputs(t.Context(), item.ID)
			if err != nil || len(failures) != 1 || failures[0].ID != work.ID || failures[0].WakeError != diagnostic {
				t.Fatalf("archive retired failure: %+v %v", failures, err)
			}
			task, _, err := st.GetTaskWorkflow(t.Context(), item.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			_, err = taskworkflow.New(st, historyRestoreEffects{}).Run(t.Context(), taskworkflow.Request{TaskID: item.LeadSessionID, RequestID: "restore-queue-history", Command: domain.TaskRestore, ExpectedRevision: task.Revision})
			if err != nil {
				t.Fatal(err)
			}
			if reopened, err := st.ReopenWorkQueueItemForPR(t.Context(), item, view(t, s).Queue.Generation, time.Now()); err != nil || reopened {
				t.Fatalf("failure bypassed follow-up admission: %v %v", reopened, err)
			}
			// The normal queue failure handler must still see and escalate this input.
			sweep(t, s, 1)
			current := read(t, s, item.ID)
			if !strings.HasPrefix(current.Error, manualInterventionPrefix) || current.PRCycle != item.PRCycle {
				t.Fatalf("failure no longer requires recovery: %+v", current)
			}
		})
	}
}

type historyRestoreEffects struct{}

func (historyRestoreEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (historyRestoreEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return errors.New("history restore must not stop execution")
}
