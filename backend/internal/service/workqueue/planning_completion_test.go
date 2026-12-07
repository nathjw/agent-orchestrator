package workqueue

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// These fixtures have no runtime and are already exited before each command.
type planningCompletionEffects struct{ historyRestoreEffects }

func (planningCompletionEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

func TestPlanningReadyPreservesAcceptanceAcrossArchive(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []domain.TaskCommand
		want     bool
	}{
		{"complete then archive", []domain.TaskCommand{domain.TaskComplete, domain.TaskArchive}, true},
		{"archive unfinished", []domain.TaskCommand{domain.TaskStopAndArchive}, false},
		{"reopen then archive", []domain.TaskCommand{domain.TaskComplete, domain.TaskReopen, domain.TaskStopAndArchive}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			lead, err := st.CreateSession(t.Context(), domain.SessionRecord{
				Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI,
				Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now(),
			})
			if err != nil {
				t.Fatal(err)
			}
			engine := taskworkflow.New(st, planningCompletionEffects{})
			for _, command := range tc.commands {
				workflow, found, err := st.GetTaskWorkflow(t.Context(), lead.ID)
				if err != nil || !found {
					t.Fatalf("workflow: found=%v err=%v", found, err)
				}
				_, err = engine.Run(t.Context(), taskworkflow.Request{TaskID: lead.ID, RequestID: string(command), Command: command, Reason: "accepted", ExpectedRevision: workflow.Revision})
				if err != nil {
					t.Fatalf("%s: %v", command, err)
				}
			}
			// The queue first observes the task after archive, using only saved facts.
			lead, _, err = st.GetSession(t.Context(), lead.ID)
			if err != nil || lead.TaskLifecycle != domain.TaskArchived {
				t.Fatalf("archived lead: %+v err=%v", lead, err)
			}
			runtime := SessionRuntime{Store: st, Sessions: readySessions{task: domain.Session{SessionRecord: lead}}}
			item := domain.WorkQueueItem{ID: "planning-item", LeadSessionID: lead.ID, Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning}}
			if ready, err := runtime.Ready(t.Context(), item); err != nil || ready != tc.want {
				t.Fatalf("Ready=%v want=%v err=%v", ready, tc.want, err)
			}
			if ready, err := runtime.MergeReady(t.Context(), item); err != nil || ready {
				t.Fatalf("planning became merge eligible: ready=%v err=%v", ready, err)
			}
		})
	}
}
