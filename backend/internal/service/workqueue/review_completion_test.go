package workqueue

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

type reviewCompletionRuntime struct {
	*fakeRuntime
	real SessionRuntime
}

func (r reviewCompletionRuntime) Ready(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	return r.real.Ready(ctx, item)
}
func (r reviewCompletionRuntime) Progress(ctx context.Context, item domain.WorkQueueItem) (Progress, error) {
	return r.real.Progress(ctx, item)
}

func TestReviewAutomaticArchiveReleasesQueueWithMergedAndClosedPRs(t *testing.T) {
	s, st, base := fixture(t)
	life := lifecycle.New(st, nil)
	manager := sessionmanager.New(sessionmanager.Deps{Store: st, Runtime: &mergeStopRuntime{}, Lifecycle: life, DataDir: t.TempDir()})
	// Finish startup with an empty runtime roster before creating this inert task.
	if err := manager.ReconcileBackground(t.Context()); err != nil {
		t.Fatal(err)
	}
	life.SetCompletionTerminator(manager)
	settings := settingsFixture()
	settings.TaskType, settings.Mode = domain.TaskPRReview, domain.SessionModeTUI
	lane := view(t, s).Lanes[0].ID
	item, err := s.Create(t.Context(), "p", ItemInput{ClientRequestID: "review", LaneID: lane, Prompt: "Review PRs", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	next := add(t, s, "next", lane)
	start(t, s)
	sweep(t, s, 6)
	item = read(t, s, item.ID)
	if item.Phase != "running" || read(t, s, next.ID).State != "pending" {
		t.Fatal("review did not own the lane", item)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{
		ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview, Mode: domain.SessionModeTUI,
		TerminateOnPRMerge: true, ClientRequestCommitted: true, Activity: domain.Activity{State: domain.ActivityExited},
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	item.LeadSessionID = lead.ID
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	base.leads[item.ID] = lead
	workID := domain.WorkQueueLeadRequestID(item.ID)
	base.work[workID] = domain.CoordinationWork{ID: workID, TargetSessionID: lead.ID, Phase: "finished", Outcome: "completed"}
	merged := followupPR(t, st, item, 1)
	if err := st.MarkPRMerged(t.Context(), merged.URL, "merged-head", time.Now()); err != nil {
		t.Fatal(err)
	}
	closed := followupPR(t, st, item, 2)
	closed.Closed = true
	if err := st.WritePR(t.Context(), closed, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := life.ApplyPRObservation(t.Context(), lead.ID, ports.PRObservation{Fetched: true, Merged: true, URL: merged.URL}); err != nil {
		t.Fatal(err)
	}
	workflow, found, err := st.GetTaskWorkflow(t.Context(), lead.ID)
	if err != nil || !found || workflow.Lifecycle != domain.TaskArchived || workflow.CompletionReason != "prs_settled" {
		t.Fatalf("automatic archive: %+v found=%v err=%v", workflow, found, err)
	}
	runtime := SessionRuntime{Store: st, Sessions: &completionPauseSessions{followupSessions: &followupSessions{store: st}}}
	s.d.Runtime = reviewCompletionRuntime{fakeRuntime: base, real: runtime}
	sweep(t, s, 2)
	if got := read(t, s, item.ID); got.State != "completed" || got.Outcome != "completed" {
		t.Fatalf("archived review kept its queue lane: %+v", got)
	}
	if got := read(t, s, next.ID); got.State != "in_progress" {
		t.Fatalf("next assignment did not acquire the released lane: %+v", got)
	}
}

func TestReviewReadyRequiresMergedDeliveryAndSettledWork(t *testing.T) {
	for _, tc := range []struct {
		name      string
		prs       []domain.PRFacts
		unsettled bool
		want      bool
	}{
		{"merged and closed", []domain.PRFacts{{Merged: true}, {Closed: true}}, false, true},
		{"merged and open", []domain.PRFacts{{Merged: true}, {}}, false, false},
		{"closed only", []domain.PRFacts{{Closed: true}}, false, false},
		{"no PRs", nil, false, false},
		{"owned work unsettled", []domain.PRFacts{{Merged: true}, {Closed: true}}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := readyStore{}
			if tc.unsettled {
				st.requests = []domain.CoordinationWork{{ID: "child", Phase: "running"}}
			}
			runtime := SessionRuntime{Store: st, Sessions: readySessions{task: domain.Session{
				SessionRecord: domain.SessionRecord{ID: "lead", TaskType: domain.TaskPRReview, TaskLifecycle: domain.TaskArchived}, PRs: tc.prs,
			}}}
			item := domain.WorkQueueItem{ID: "review", LeadSessionID: "lead"}
			if ready, err := runtime.Ready(t.Context(), item); err != nil || ready != tc.want {
				t.Fatalf("Ready=%v want=%v err=%v", ready, tc.want, err)
			}
			if ready, err := runtime.MergeReady(t.Context(), item); err != nil || ready {
				t.Fatalf("review became merge eligible: ready=%v err=%v", ready, err)
			}
		})
	}
}
