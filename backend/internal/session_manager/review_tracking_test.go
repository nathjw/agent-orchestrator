package sessionmanager

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestReviewArchiveRequiresMergePreferenceAndSettledWork(t *testing.T) {
	for _, scenario := range []string{"merge", "closed", "disabled", "active lead", "active child", "locked child", "pending review", "pause", "cost", "restart after completion", "stopped"} {
		t.Run(scenario, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			now := time.Now().UTC()
			if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir(), RuntimeHandleID: "review-pane"}, ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, FirstSignalAt: now, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			editPath := filepath.Join(rec.Metadata.WorkspacePath, "local-edit.txt")
			if err := os.WriteFile(editPath, []byte("retain this edit"), 0600); err != nil {
				t.Fatal(err)
			}
			m := New(Deps{Store: st, Runtime: &fakeRuntime{}, DataDir: t.TempDir()})
			m.statusRecoveries[rec.ID] = statusRecovery{}
			target := domain.NewReviewTarget(rec.ID, "", domain.PullRequest{URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "reviewed"}, now)
			req, err := st.SaveReviewRequest(t.Context(), target, "first", false)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.UpsertReview(t.Context(), domain.Review{ID: "native-review", SessionID: rec.ID, ProjectID: rec.ProjectID, Harness: domain.ReviewerCodex, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := st.InsertReviewRun(t.Context(), domain.ReviewRun{ID: req.ID, ReviewID: "native-review", SessionID: rec.ID, PRURL: target.PR.URL, TargetSHA: "reviewed", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, Body: "retained findings", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			target.PR.HeadSHA = "new-head"
			target.PR.Merged = scenario != "closed"
			target.PR.Closed = true
			target.UpdatedAt = time.Now()
			if err := st.ObserveReviewTarget(t.Context(), target); err != nil {
				t.Fatal(err)
			}
			task, _, err := st.GetTaskWorkflow(t.Context(), rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if task.Lifecycle != domain.TaskOpen || !task.ReviewAutoArchiveOnMerge {
				t.Fatalf("default workflow: %+v", task)
			}
			switch scenario {
			case "stopped":
				_, err = st.MutateSessionRecord(t.Context(), rec.ID, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = domain.ActivityExited
					return true, nil
				})
			case "disabled":
				_, err = st.SetReviewAutoArchive(t.Context(), rec.ID, false, task.Revision)
			case "active lead":
				_, err = st.MutateSessionRecord(t.Context(), rec.ID, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = domain.ActivityActive
					return true, nil
				})
			case "active child", "locked child":
				child, e := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: rec.ID, TaskType: domain.TaskPRReview, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, CreatedAt: now, UpdatedAt: now})
				err = e
				m.statusRecoveries[child.ID] = statusRecovery{}
				if scenario == "locked child" && err == nil {
					err = st.SetTaskAgentState(t.Context(), child.ID, true, false, now)
				}
			case "pending review":
				target.PR.Merged = false
				target.PR.Closed = false
				_, err = st.SaveReviewRequest(t.Context(), target, "second", false)
			case "pause":
				_, err = st.ReserveCooperativePause(t.Context(), domain.CooperativePause{ID: "pause", CallerSessionID: "caller", TargetSessionID: rec.ID, Checkpoint: "wait", Reason: "wait", CreatedAt: now})
			case "cost":
				limit := int64(0)
				_, err = st.SetTaskCostLimit(t.Context(), rec.ID, &limit)
			case "restart after completion":
				_, err = m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "merge", Command: domain.TaskComplete, Reason: "review_merged", ExpectedRevision: task.Revision})
				m = New(Deps{Store: st, Runtime: &fakeRuntime{}, DataDir: t.TempDir()})
			}
			if err != nil {
				t.Fatal(err)
			}
			err = m.ArchiveReviewedTarget(t.Context(), rec.ID)
			if err != nil && !errors.Is(err, domain.ErrTaskUnsettled) && !errors.Is(err, domain.ErrTaskCostLimitReached) {
				t.Fatal(err)
			}
			task, _, err = st.GetTaskWorkflow(t.Context(), rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := domain.TaskOpen
			if scenario == "merge" || scenario == "restart after completion" {
				want = domain.TaskArchived
			}
			if task.Lifecycle != want {
				t.Fatalf("lifecycle=%s want=%s operation=%+v", task.Lifecycle, want, task.Operation)
			}
			if task.ReviewRequests[len(task.ReviewRequests)-1].TargetSHA != "reviewed" || task.ReviewRequests[len(task.ReviewRequests)-1].Result.Body != "retained findings" {
				t.Fatalf("lost review: %+v", task)
			}
			if contents, err := os.ReadFile(editPath); err != nil || string(contents) != "retain this edit" {
				t.Fatalf("local edit lost: %q %v", contents, err)
			}
			if want == domain.TaskArchived {
				revision := task.Revision
				if err := m.ArchiveReviewedTarget(t.Context(), rec.ID); err != nil {
					t.Fatal(err)
				}
				target.PR.HeadSHA = "later"
				target.UpdatedAt = time.Now()
				if err := st.ObserveReviewTarget(t.Context(), target); !errors.Is(err, domain.ErrTaskExecutionClosed) {
					t.Fatalf("archived observation: %v", err)
				}
				task, _, _ = st.GetTaskWorkflow(t.Context(), rec.ID)
				if task.Revision != revision || task.Lifecycle != domain.TaskArchived {
					t.Fatal("archive repeated or reopened")
				}
				targets, err := st.ListOpenReviewTargets(t.Context())
				if err != nil || len(targets) != 0 {
					t.Fatalf("archived targets: %+v %v", targets, err)
				}
			}
		})
	}
}
