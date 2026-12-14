package workqueue

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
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

func TestReviewDeliveryReleasesQueueWhileTaskStaysOpen(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	s, st, base := fixture(t)
	settings := settingsFixture()
	settings.TaskType, settings.Mode = domain.TaskPRReview, domain.SessionModeTUI
	lane := view(t, s).Lanes[0].ID
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "review", LaneID: lane, Prompt: "Review PRs", Settings: &settings})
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
		Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, TerminateOnPRMerge: true, ClientRequestCommitted: true, Activity: domain.Activity{State: domain.ActivityIdle},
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

	target := domain.NewReviewTarget(lead.ID, "p", domain.PullRequest{URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "reviewed"}, time.Now())
	req, err := st.SaveReviewRequest(t.Context(), target, "first", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertReview(t.Context(), domain.Review{ID: "native-review", SessionID: lead.ID, ProjectID: lead.ProjectID, Harness: domain.ReviewerCodex, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertReviewRun(t.Context(), domain.ReviewRun{ID: req.ID, ReviewID: "native-review", SessionID: lead.ID, PRURL: target.PR.URL, TargetSHA: "reviewed", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	target.PR.HeadSHA = "new-head"
	target.UpdatedAt = time.Now()
	if err := st.ObserveReviewTarget(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: lead.ID, Kind: domain.KindTaskAgent, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	sessions := reviewReadinessSessions{members: map[domain.SessionID]domain.Session{
		lead.ID:  {SessionRecord: lead, StatusReadiness: "checking"},
		child.ID: {SessionRecord: child, StatusReadiness: "unavailable"},
	}}
	runtime := SessionRuntime{Store: st, Sessions: sessions}
	s.d.Runtime = reviewCompletionRuntime{fakeRuntime: base, real: runtime}
	// Ready is evaluated before Progress. Neither an unverified lead nor an
	// unverified child may hand the lane to the next queued task during recovery.
	for _, member := range []domain.SessionID{lead.ID, child.ID} {
		sweep(t, s, 1)
		if got := read(t, s, item.ID); got.State != "in_progress" || read(t, s, next.ID).State != "pending" {
			t.Fatalf("unverified member %s released lane: %+v", member, got)
		}
		live := sessions.members[member]
		live.StatusReadiness = "ready"
		sessions.members[member] = live
	}
	sweep(t, s, 2)
	if got := read(t, s, item.ID); got.State != "completed" || got.Outcome != "completed" {
		t.Fatalf("completed review kept its queue lane: %+v", got)
	}
	if got := read(t, s, next.ID); got.State != "in_progress" {
		t.Fatalf("next assignment did not acquire the released lane: %+v", got)
	}
	workflow, _, err := st.GetTaskWorkflow(t.Context(), lead.ID)
	if err != nil || workflow.Lifecycle != domain.TaskOpen || workflow.ReviewRequests[0].TargetSHA != "reviewed" || workflow.ReviewTarget.HeadSHA != "new-head" {
		t.Fatalf("retained task: %+v %v", workflow, err)
	}
	// Completed queue history cannot create a follow-up cycle for this review target.
	sweep(t, s, 3)
	if got := read(t, s, item.ID); got.PRCycle != 0 || got.State != "completed" {
		t.Fatalf("review follow-up: %+v", got)
	}
}

func TestReviewReadyRequiresResultAndSettledWork(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		delivered, unsettled, want bool
	}{
		{"completed", true, false, true}, {"not delivered", false, false, false}, {"active work", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := readyStore{reviewDelivered: tc.delivered}
			if tc.unsettled {
				st.requests = []domain.CoordinationWork{{ID: "child", Phase: "running"}}
			}
			runtime := SessionRuntime{Store: st, Sessions: readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", TaskType: domain.TaskPRReview, TaskLifecycle: domain.TaskOpen}, StatusReadiness: "ready"}}}
			item := domain.WorkQueueItem{ID: "review", LeadSessionID: "lead", Settings: domain.WorkQueueSettings{AutoMerge: true, AutoReview: true}}
			if ready, err := runtime.Ready(t.Context(), item); err != nil || ready != tc.want {
				t.Fatalf("ready=%v err=%v", ready, err)
			}
			if ready, err := runtime.MergeReady(t.Context(), item); err != nil || ready {
				t.Fatalf("merge eligible: %v %v", ready, err)
			}
		})
	}
}

// Saved idle facts cannot establish runtime quiescence after restart.
func TestReviewReadyRequiresVerifiedLiveMembers(t *testing.T) {
	for _, member := range []domain.SessionID{"lead", "child"} {
		for _, readiness := range []string{"checking", "unavailable", "ready"} {
			t.Run(string(member)+"/"+readiness, func(t *testing.T) {
				lead := domain.SessionRecord{ID: "lead", TaskType: domain.TaskPRReview, TaskLifecycle: domain.TaskOpen, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}}
				child := domain.SessionRecord{ID: "child", TaskParentID: "lead", Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}}
				sessions := reviewReadinessSessions{members: map[domain.SessionID]domain.Session{
					"lead":  {SessionRecord: lead, StatusReadiness: "ready"},
					"child": {SessionRecord: child, StatusReadiness: "ready"},
				}}
				unverified := sessions.members[member]
				unverified.StatusReadiness = readiness
				sessions.members[member] = unverified
				runtime := SessionRuntime{Store: readyStore{reviewDelivered: true, agents: []domain.SessionRecord{lead, child}}, Sessions: sessions}
				ready, err := runtime.Ready(t.Context(), domain.WorkQueueItem{ID: "review", LeadSessionID: "lead"})
				if err != nil || ready != (readiness == "ready") {
					t.Fatalf("ready=%v err=%v", ready, err)
				}
			})
		}
	}
}

type reviewReadinessSessions struct {
	queueSessions
	members map[domain.SessionID]domain.Session
}

func (s reviewReadinessSessions) Get(_ context.Context, id domain.SessionID) (domain.Session, error) {
	return s.members[id], nil
}
