package sessionmanager

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestTaskCompletionRequiresNewDeliveryAfterReopen(t *testing.T) {
	for _, acceptance := range []string{"new PR", "explicit acceptance"} {
		t.Run(acceptance, func(t *testing.T) {
			store := sqlitetest.MustOpen(t)
			now := time.Now().UTC()
			if err := store.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			rec, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			m := New(Deps{Store: store, DataDir: t.TempDir()})
			m.statusRecoveries[rec.ID] = statusRecovery{}
			pr := domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: rec.ID, Number: 1, Provider: "github", Host: "github.com", Repo: "o/r", Merged: true, MergedAtProvider: now.Add(-time.Hour), UpdatedAt: now}
			writePR := func() {
				t.Helper()
				if err := store.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
					t.Fatal(err)
				}
			}
			state := func(want domain.TaskLifecycle) domain.TaskWorkflow {
				t.Helper()
				task, found, err := store.GetTaskWorkflow(t.Context(), rec.ID)
				if err != nil || !found || task.Lifecycle != want || task.Operation != nil {
					t.Fatalf("task = %+v, found=%v err=%v; want %s", task, found, err, want)
				}
				return task
			}
			checkDelivery := func(want bool) {
				t.Helper()
				eligible, err := store.WorkflowCompletionEligible(t.Context(), rec.ID)
				if err != nil || eligible != want {
					t.Fatalf("delivery eligible=%v want=%v: %v", eligible, want, err)
				}
				if eligible {
					if err := completeFromDelivery(t, m, rec.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			writePR()
			checkDelivery(true)
			state(domain.TaskCompleted)
			if err := m.ReopenTaskForResume(t.Context(), rec.ID); err != nil {
				t.Fatal(err)
			}
			checkDelivery(false)
			state(domain.TaskOpen)
			// Refreshing old PR metadata and processing more work cannot make the
			// previous merge into fresh acceptance evidence.
			pr.Title, pr.UpdatedAt = "refreshed old delivery", time.Now().UTC()
			writePR()
			if _, err := store.RecordSessionLatestUserPrompt(t.Context(), rec.ID, "follow-up work", time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			checkDelivery(false)
			task := state(domain.TaskOpen)
			if _, err := m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "stale-delivery", Command: domain.TaskComplete, Reason: "prs_settled", ExpectedRevision: task.Revision}); !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
				t.Fatalf("old delivery accepted through direct command: %v", err)
			}
			if acceptance == "new PR" {
				pr.URL, pr.Number = "https://github.com/o/r/pull/2", 2
				// A newly discovered historical merge is also insufficient.
				writePR()
				checkDelivery(false)
				state(domain.TaskOpen)
				pr.URL, pr.Number = "https://github.com/o/r/pull/3", 3
				pr.MergedAtProvider = time.Now().UTC().Add(time.Second)
				writePR()
				checkDelivery(true)
			} else {
				task = state(domain.TaskOpen)
				if _, err := m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "accept-follow-up", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision}); err != nil {
					t.Fatal(err)
				}
			}
			state(domain.TaskCompleted)
		})
	}
}
