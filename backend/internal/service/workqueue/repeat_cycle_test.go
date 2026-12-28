package workqueue

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func seedCycle(t *testing.T, st *sqlite.Store, i domain.WorkQueueItem) {
	t.Helper()
	now := time.Now()
	i.State, i.Phase, i.Outcome, i.CompletedAt, i.Error = "completed", "completed", "completed", &now, ""
	if err := sqlitetest.SeedDelivery(t.Context(), st, i); err != nil {
		t.Fatal(err)
	}
}
func followupFixture(t *testing.T, change ...func(*domain.WorkQueueSettings)) (*Service, *sqlite.Store, *fakeRuntime, domain.WorkQueueItem) {
	return followupFixtureRoot(t, "completed", change...)
}

func followupFixtureRoot(t *testing.T, outcome string, change ...func(*domain.WorkQueueSettings)) (*Service, *sqlite.Store, *fakeRuntime, domain.WorkQueueItem) {
	t.Helper()
	return followupFixtureWithGroup(t, outcome, false, change...)
}

func followupFixtureWithGroup(t *testing.T, outcome string, grouped bool, change ...func(*domain.WorkQueueSettings)) (*Service, *sqlite.Store, *fakeRuntime, domain.WorkQueueItem) {
	t.Helper()
	return followupFixtureAt(t, t.TempDir(), outcome, grouped, change...)
}

func followupFixtureAt(t *testing.T, dir string, outcome string, grouped bool, change ...func(*domain.WorkQueueSettings)) (*Service, *sqlite.Store, *fakeRuntime, domain.WorkQueueItem) {
	t.Helper()
	s, st, rt := fixtureAt(t, dir)
	settings := settingsFixture()
	settings.AutoMerge = true
	settings.AutoReview = true
	settings.Reviewer.Harness = domain.ReviewerClaudeCode
	for _, f := range change {
		f(&settings)
	}
	var group *domain.TaskGroupRef
	var launch *domain.TaskGroupLaunch
	if grouped {
		g, err := st.CreateTaskGroup(t.Context(), "p", "Shipment", "group")
		if err != nil {
			t.Fatal(err)
		}
		group = &domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
		launch = &domain.TaskGroupLaunch{Group: *group, SavedAssignment: true}
	}
	i, err := s.Create(t.Context(), "p", ItemInput{TaskGroup: group, Title: "Test work", ClientRequestID: "repeat", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{InitialTaskGroup: launch, ProjectID: "p", Kind: domain.KindWorker, Mode: settings.Mode, Harness: domain.HarnessCodex, ClientRequestCommitted: true, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()},
		ClientRequestID: "work:" + domain.WorkQueueLeadRequestID(i.ID), CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CommitClientRequestSession(t.Context(), lead.ID); err != nil {
		t.Fatal(err)
	}
	lead, _, err = st.GetSession(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	rt.leads[i.ID] = lead
	caller, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	i = read(t, s, i.ID)
	i.OrchestratorID, i.LeadSessionID = caller.ID, lead.ID
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	id := domain.WorkQueueLeadRequestID(i.ID)
	if _, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: id, RequestHash: "root-hash", PayloadJSON: "{}", CallerSessionID: caller.ID, TargetSessionID: lead.ID, Operation: "spawn", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), id, outcome, "", "original receipt", time.Now()); err != nil {
		t.Fatal(err)
	}
	root, found, err := st.GetCoordinationWork(t.Context(), id)
	if err != nil || !found {
		t.Fatal(root, err)
	}
	rt.work[id] = root
	if outcome != "completed" {
		// Model already-delivered history from before manual recovery became
		// mandatory. Do not make current failed requests bypass that policy.
		i = read(t, s, i.ID)
		i.Phase, i.Error = "blocked", "Legacy task request "+outcome
		if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
			t.Fatal(err)
		}
	}
	original := followupPR(t, st, read(t, s, i.ID), 1)
	if err := st.MarkPRMerged(t.Context(), original.URL, original.HeadSHA, "original-merge", time.Now()); err != nil {
		t.Fatal(err)
	}
	rt.ready[i.ID] = true
	rt.merged = map[string]bool{i.ID: true}
	seedCycle(t, st, read(t, s, i.ID))
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if i.State != "completed" || i.LeadSessionID != lead.ID {
		t.Fatal("first cycle did not complete", i)
	}
	return s, st, rt, i
}

func followupPR(t *testing.T, st *sqlite.Store, i domain.WorkQueueItem, number int) domain.PullRequest {
	t.Helper()
	pr := domain.PullRequest{URL: fmt.Sprintf("https://github.com/example/repo/pull/%d", number), Number: number,
		SessionID: i.LeadSessionID, HeadSHA: fmt.Sprintf("head-%d", number), UpdatedAt: time.Now()}
	if err := st.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	return pr
}

func TestCompletedAutoMergeItemRepeatsPRCyclesInSameLead(t *testing.T) {
	s, st, rt, initial := followupFixtureWithGroup(t, "completed", true)
	i := initial
	if err := st.SetTaskGroup(t.Context(), "p", i.LeadSessionID, 1, domain.TaskGroupRef{}); err != nil {
		t.Fatal(err)
	}
	for cycle := 2; cycle <= 4; cycle++ {
		rt.ready[i.ID], rt.merged[i.ID] = false, false
		pr := followupPR(t, st, i, cycle)
		// A replacement service must discover the new PR from persisted facts.
		s = New(s.d)
		sweep(t, s, 1)
		i = read(t, s, i.ID)
		if i.State != "in_progress" || i.Phase != "running" || i.CompletedAt != nil || i.Outcome != "" {
			t.Fatal("follow-up PR did not restore supervision", i)
		}
		if i.LeadSessionID != initial.LeadSessionID || i.Attempt != initial.Attempt || i.DispatchID != initial.DispatchID || !reflect.DeepEqual(i.Settings, initial.Settings) {
			t.Fatal("follow-up replaced saved execution identity", i)
		}
		lead, found, err := st.GetSession(t.Context(), i.LeadSessionID)
		if err != nil || !found || lead.TaskGroupID != "" || i.TaskGroupID == "" || i.TaskGroupID != initial.TaskGroupID {
			t.Fatal("follow-up changed assignment or reapplied membership", i.TaskGroupID, lead.TaskGroupID, err)
		}
		before := rt.readyCalls
		sweep(t, s, 3)
		if rt.readyCalls != before || read(t, s, i.ID).State != "in_progress" {
			t.Fatal("previous cycle completed or merged the new PR")
		}
		rt.ready[i.ID] = true
		sweep(t, s, 1)
		if rt.readyCalls != before || read(t, s, i.ID).State != "in_progress" {
			t.Fatal("queue checked readiness outside the workflow", rt.readyCalls)
		}
		if err := st.MarkPRMerged(t.Context(), pr.URL, pr.HeadSHA, "merge", time.Now()); err != nil {
			t.Fatal(err)
		}
		rt.merged[i.ID] = true
		seedCycle(t, st, read(t, s, i.ID))
		sweep(t, s, 2)
		i = read(t, s, i.ID)
		if i.State != "completed" || i.CompletedAt == nil {
			t.Fatal("follow-up did not complete after confirmed merge", i)
		}
		sweep(t, s, 3)
		if read(t, s, i.ID).Revision != i.Revision || rt.launches != 1 || rt.resumes != 0 {
			t.Fatal("completed cycle replayed or launched another controller")
		}
	}
}

func TestFollowupWaitsForLaneWithoutReplacingOtherWork(t *testing.T) {
	s, st, rt, i := followupFixture(t)
	next := add(t, s, "next", view(t, s).Lanes[0].ID)
	pending := add(t, s, "pending", view(t, s).Lanes[0].ID)
	sweep(t, s, 3)
	followupPR(t, st, i, 2)
	rt.ready[i.ID], rt.merged[i.ID] = false, false
	sweep(t, s, 3)
	if read(t, s, i.ID).State != "completed" || read(t, s, next.ID).Phase != "running" {
		t.Fatal("follow-up displaced occupied lane")
	}
	next = read(t, s, next.ID)
	if _, err := s.Launch(t.Context(), next.ID, next.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	rt.ready[next.ID] = true
	sweep(t, s, 3)
	if read(t, s, i.ID).State != "in_progress" || read(t, s, next.ID).State != "completed" || read(t, s, pending.ID).State != "pending" {
		t.Fatal("follow-up was lost after lane became available")
	}
}

func TestFollowupReactivationFencesCurrentIntent(t *testing.T) {
	for _, change := range []string{"stop", "stop-start", "cancel", "archived project", "terminated lead", "stale revision", "closed PR", "foreign owner", "no auto merge"} {
		t.Run(change, func(t *testing.T) {
			var changeSettings []func(*domain.WorkQueueSettings)
			if change == "no auto merge" {
				changeSettings = append(changeSettings, func(s *domain.WorkQueueSettings) { s.AutoMerge = false })
			}
			s, st, _, i := followupFixture(t, changeSettings...)
			pr := followupPR(t, st, i, 2)
			q := view(t, s).Queue
			switch change {
			case "stop", "stop-start":
				if _, err := s.SetRunning(t.Context(), "p", q.Revision, false); err != nil {
					t.Fatal(err)
				}
				if change == "stop-start" {
					start(t, s)
				}
			case "cancel":
				reopened, err := st.ReopenWorkQueueItemForPR(t.Context(), i, q.Generation, time.Now())
				if err != nil || !reopened {
					t.Fatal("setup reactivation", reopened, err)
				}
				i = read(t, s, i.ID)
				if err := s.Cancel(t.Context(), "p", i.ID, i.Revision); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 2)
				i = read(t, s, i.ID)
				if i.Outcome != "cancelled" {
					t.Fatal("setup cancellation", i)
				}
			case "stale revision":
				i.Revision--
			case "archived project":
				project, _, _ := st.GetProject(t.Context(), "p")
				project.ArchivedAt = time.Now()
				if err := st.UpsertProject(t.Context(), project); err != nil {
					t.Fatal(err)
				}
			case "terminated lead":
				lead, _, _ := st.GetSession(t.Context(), i.LeadSessionID)
				if err := sqlitetest.ArchiveTask(t.Context(), st, lead.ID); err != nil {
					t.Fatal(err)
				}
			case "closed PR":
				if err := st.MarkPRState(t.Context(), pr.URL, domain.PRStateClosed, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "foreign owner":
				other, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				if err != nil {
					t.Fatal(err)
				}
				pr.SessionID = other.ID
				if _, err := st.ClaimPR(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve, true); err != nil {
					t.Fatal(err)
				}

			}
			if reopened, err := st.ReopenWorkQueueItemForPR(t.Context(), i, q.Generation, time.Now()); err != nil || reopened {
				t.Fatal("reopened after changed intent", reopened, err)
			}
		})
	}
}

func TestSuccessfulCompletedItemAcceptsSupervisedFollowupWhileQueueRuns(t *testing.T) {
	s, _, rt, i := followupFixture(t)
	if _, err := s.Message(t.Context(), i.ID, i.OrchestratorID, "next-cycle", "Implement the follow-up in this lead", "queue"); err != nil {
		t.Fatal("completed successful workflow rejected follow-up", err)
	}
	if rt.messages != 1 || read(t, s, i.ID).State != "completed" {
		t.Fatal("message replayed startup or reopened without a PR")
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Message(t.Context(), i.ID, i.OrchestratorID, "stopped", "continue", "queue"); err == nil || rt.messages != 1 {
		t.Fatal("Stop did not fence completed-item follow-up", err)
	}
}

func TestCompletedFollowupDeliveryHonoursStop(t *testing.T) {
	s, st, _, i := followupFixture(t)
	sink := &queueMessageSink{}
	// Reserve before Stop with an older timestamp to model reservation racing
	// item completion. Subsequent fresh requests must be rejected by Stop.
	c := coordination.New(coordination.Deps{Store: st, Messenger: sink, HoldWork: s.HoldWork})
	input := coordination.Input{RequestID: "retained-followup", CallerSessionID: i.OrchestratorID,
		TargetSessionID: i.LeadSessionID, Operation: "send", NotificationPolicy: "on-completion", Message: "Implement another change"}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: input.RequestID,
		CallerSessionID: input.CallerSessionID, TargetSessionID: input.TargetSessionID, Operation: input.Operation,
		PayloadJSON: string(payload), RequestHash: "retained-hash", CreatedAt: i.CompletedAt.Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	r := SessionRuntime{Store: st, Coordination: c}
	if _, err := r.Message(t.Context(), i, "fresh-after-stop", "Implement another change", "queue"); err == nil {
		t.Fatal("Stop admitted a fresh follow-up")
	}
	if err := c.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	if held, err := s.HoldWork(t.Context(), w); err != nil || !held || sink.calls != 0 {
		t.Fatal("completed-item delivery bypassed Stop", held, sink.calls, err)
	}
	start(t, s)
	if err := c.Process(t.Context(), w.ID); err != nil || sink.calls != 1 {
		t.Fatal("follow-up did not deliver once after Start", sink.calls, err)
	}
}

func TestConcurrentFollowupReactivationAdmitsOnlyOneCycle(t *testing.T) {
	s, st, _, i := followupFixture(t)
	followupPR(t, st, i, 2)
	q := view(t, s).Queue
	results := make(chan bool, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			reopened, err := st.ReopenWorkQueueItemForPR(t.Context(), i, q.Generation, time.Now())
			if err != nil {
				t.Error(err)
			}
			results <- reopened
		})
	}
	wg.Wait()
	close(results)
	count := 0
	for reopened := range results {
		if reopened {
			count++
		}
	}
	if count != 1 || read(t, s, i.ID).Revision != i.Revision+1 {
		t.Fatal("concurrent reactivation admitted duplicate cycles", count)
	}
	stale := i
	stale.State, stale.Phase, stale.Outcome, stale.CompletedAt = "in_progress", "running", "", nil
	if err := st.UpdateWorkQueueItem(t.Context(), stale); err == nil {
		t.Fatal("previous completed revision overwrote the new cycle")
	}
}

func TestFollowupUsesAvailableLaneAfterOriginalLaneDeleted(t *testing.T) {
	s, st, rt, item := followupFixture(t)
	original := view(t, s).Lanes[0].ID
	fallback, err := s.AddLane(t.Context(), "p", "Fallback")
	if err != nil {
		t.Fatal(err)
	}
	progressing, err := s.AddLane(t.Context(), "p", "Progressing")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteLane(t.Context(), "p", original); err != nil {
		t.Fatal(err)
	}
	rt.ready[item.ID], rt.merged[item.ID] = false, false

	// The first fallback lane is permanently blocked and never drains.
	blocked := add(t, s, "blocked", fallback.ID)
	if claimed, ok, err := st.ClaimWorkQueueItem(t.Context(), "p", "blocked-attempt", "blocked-dispatch", time.Now()); err != nil || !ok {
		t.Fatalf("claim blocked fallback = %+v %v %v", claimed, ok, err)
	} else {
		blocked = claimed
	}
	blocked.Phase, blocked.Error = "blocked", manualInterventionPrefix+"blocked fallback"
	if err := st.UpdateWorkQueueItem(t.Context(), blocked); err != nil {
		t.Fatal(err)
	}

	// The second fallback lane runs two parallelisable items staggered over
	// time while a replacement waits for capacity.
	first := addParallel(t, s, "first", progressing.ID, true)
	second := addParallel(t, s, "second", progressing.ID, true)
	replacement := addParallel(t, s, "replacement", progressing.ID, false)
	sweepUntil(t, s, "second fallback lane did not start its parallel items", func() bool {
		return read(t, s, first.ID).Phase == "running" && read(t, s, second.ID).Phase == "running"
	})
	if got := read(t, s, replacement.ID); got.State != "pending" {
		t.Fatalf("waiting replacement started before capacity: %+v", got)
	}

	// A new PR makes the completed item an eligible follow-up waiting for a
	// fallback lane to become empty.
	followupPR(t, st, item, 2)
	sweep(t, s, 3)
	if got := read(t, s, item.ID); got.State != "completed" {
		t.Fatalf("follow-up reopened before a lane drained: %+v", got)
	}
	rt.ready[first.ID] = true
	sweep(t, s, 3)
	if got := read(t, s, first.ID); got.State != "completed" {
		t.Fatalf("first progressing item did not complete: %+v", got)
	}
	if got := read(t, s, replacement.ID); got.State != "pending" {
		t.Fatalf("replacement refilled the progressing lane while the follow-up waited: %+v", got)
	}
	if got := read(t, s, item.ID); got.State != "completed" {
		t.Fatalf("follow-up reopened while both fallback lanes were occupied: %+v", got)
	}
	rt.ready[second.ID] = true
	sweepUntil(t, s, "follow-up did not reopen in the progressing lane", func() bool {
		got := read(t, s, item.ID)
		return read(t, s, second.ID).State == "completed" && got.State == "in_progress"
	})
	got := read(t, s, item.ID)
	if got.LaneID != progressing.ID || got.LeadSessionID != item.LeadSessionID || got.PRCycle != item.PRCycle+1 {
		t.Fatalf("follow-up ownership or fallback lane lost: %+v", got)
	}
	if replacement := read(t, s, replacement.ID); replacement.State != "pending" {
		t.Fatalf("replacement refilled the drain before the follow-up reopened: %+v", replacement)
	}
}

func TestGroupBudgetBlocksPRFollowupAdmission(t *testing.T) {
	s, st, rt, i := followupFixtureWithGroup(t, "completed", true)
	rt.ready[i.ID], rt.merged[i.ID] = false, false
	followupPR(t, st, i, 2)
	zero := int64(0)
	if err := st.SetTaskGroupLimit(t.Context(), "p", domain.TaskGroupRef{ID: i.TaskGroupID, Revision: 1}, &zero); err != nil {
		t.Fatal(err)
	}
	q, _, err := st.GetWorkQueue(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	current := read(t, s, i.ID)
	if admitted, err := st.ReopenWorkQueueItemForPR(t.Context(), current, q.Generation, time.Now()); err != nil || admitted {
		t.Fatal(admitted, err)
	}
	sweep(t, s, 3)
	got := read(t, s, i.ID)
	if got.State != "completed" || got.RuntimeFailures != 0 || got.Attempt != i.Attempt || got.LeadSessionID != i.LeadSessionID {
		t.Fatal(got)
	}
}
