package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func deliveredReview(t *testing.T) (*sqlite.Store, domain.SessionID, domain.ReviewTarget) {
	t.Helper()
	s := newTestStore(t)
	now := time.Now()
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	target := domain.NewReviewTarget(rec.ID, "", domain.PullRequest{URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "old"}, now)
	req, err := s.SaveReviewRequest(t.Context(), target, "first", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertReview(t.Context(), domain.Review{ID: "review", SessionID: rec.ID, ProjectID: "p", Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertReviewRun(t.Context(), domain.ReviewRun{ID: req.ID, ReviewID: "review", SessionID: rec.ID, Harness: domain.ReviewerCodex, PRURL: target.PR.URL, TargetSHA: "old", Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return s, rec.ID, target
}
func TestReviewTrackingPreferenceAndObservationRaces(t *testing.T) {
	s, id, target := deliveredReview(t)
	before := taskWorkflow(t, s, id)
	if !before.ReviewAutoArchiveOnMerge {
		t.Fatal("preference not enabled by default")
	}
	disabled, err := s.SetReviewAutoArchive(t.Context(), id, false, before.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetReviewAutoArchive(t.Context(), id, true, before.Revision); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatalf("stale preference: %v", err)
	}
	target.PR.Merged = true
	target.PR.HeadSHA = "new"
	target.UpdatedAt = time.Now()
	if err := s.ObserveReviewTarget(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, id)
	if _, _, err := s.BeginTaskOperation(t.Context(), id, "disabled", domain.TaskComplete, "review_merged", task.Revision, time.Now()); !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
		t.Fatalf("disabled archive: %v", err)
	}
	if task.ReviewAutoArchiveOnMerge || task.ReviewRequests[0].TargetSHA != "old" || task.ReviewTarget.HeadSHA != "new" || task.Lifecycle != domain.TaskOpen {
		t.Fatalf("observation mutated workflow: %+v", task)
	}
	target.PR.Merged = false
	target.PR.HeadSHA = "late"
	target.UpdatedAt = time.Now()
	if err := s.ObserveReviewTarget(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	if got := taskWorkflow(t, s, id); !got.ReviewTarget.PR.Merged || got.ReviewTarget.HeadSHA != "new" {
		t.Fatal("confirmed merge regressed")
	}
	_, err = s.SetReviewAutoArchive(t.Context(), id, true, task.Revision)
	if err != nil {
		t.Fatal(err)
	}
	task = taskWorkflow(t, s, id)
	if _, _, err := s.BeginTaskOperation(t.Context(), id, "stale", domain.TaskComplete, "review_merged", disabled.Revision, time.Now()); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatal(err)
	}
	_, _, err = s.BeginTaskOperation(t.Context(), id, "archive", domain.TaskComplete, "review_merged", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetReviewAutoArchive(t.Context(), id, false, task.Revision); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("preference crossed operation: %v", err)
	}
	if err := s.ObserveReviewTarget(t.Context(), target); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("observation crossed operation: %v", err)
	}
}
func TestReviewSettlementRejectsNewRequestAfterReadiness(t *testing.T) {
	s, id, target := deliveredReview(t)
	if ready, err := s.ReviewAssignmentReady(t.Context(), id); err != nil || !ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
	target.PR.HeadSHA = "next"
	if _, err := s.SaveReviewRequest(t.Context(), target, "second", false); err != nil {
		t.Fatal(err)
	}
	if ready, err := s.ReviewAssignmentReady(t.Context(), id); err != nil || ready {
		t.Fatalf("pending review settled: %v %v", ready, err)
	}
}

func TestReviewArchiveRechecksPreferenceAtCommit(t *testing.T) {
	s, id, target := deliveredReview(t)
	target.PR.Merged = true
	target.UpdatedAt = time.Now()
	if err := s.ObserveReviewTarget(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, id)
	op, _, err := s.BeginTaskOperation(t.Context(), id, "merge", domain.TaskComplete, "review_merged", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	owner, err := s.TaskOperationContext(t.Context(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MutateSessionRecord(owner, id, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityExited
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	members, err := s.ListTaskOperationMembers(t.Context(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range members {
		if err := s.ConfirmTaskMemberStopped(owner, member, op.Revision); err != nil {
			t.Fatal(err)
		}
	}
	op = advanceTask(t, s, op, domain.TaskOperationCommitting)
	task = taskWorkflow(t, s, id)
	if _, err := s.SetReviewAutoArchive(owner, id, false, task.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitTaskOperation(owner, op.ID, op.Revision, time.Now()); !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
		t.Fatalf("revoked preference committed archive: %v", err)
	}
	if task := taskWorkflow(t, s, id); task.Lifecycle != domain.TaskOpen {
		t.Fatalf("revoked task lifecycle: %s", task.Lifecycle)
	}
}
func TestReviewQueueCommitRejectsRequestArrivingAfterReady(t *testing.T) {
	s, id, target := deliveredReview(t)
	if err := s.EnsureWorkQueue(t.Context(), "p", "lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, "p", "review", "lane")
	enableQueue(t, s, "p")
	item, claimed, err := s.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", time.Now())
	if err != nil || !claimed {
		t.Fatal(err)
	}
	item.LeadSessionID = id
	if err := s.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	item = readQueueItem(t, s, item.ID)
	if ready, err := s.ReviewAssignmentReady(t.Context(), id); err != nil || !ready {
		t.Fatalf("ready=%v %v", ready, err)
	}
	target.PR.HeadSHA = "next"
	if _, err := s.SaveReviewRequest(t.Context(), target, "second", false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	item.State, item.Phase, item.Outcome, item.CompletedAt = "completed", "completed", "completed", &now
	if err := s.UpdateWorkQueueItem(t.Context(), item); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatalf("late request released lane: %v", err)
	}
	if got := readQueueItem(t, s, item.ID); got.State == "completed" {
		t.Fatal("late request lost execution lane")
	}
}

func TestReviewSettlementDefersExplicitlyStoppedOpenTask(t *testing.T) {
	s, id, _ := deliveredReview(t)
	if _, err := s.MutateSessionRecord(t.Context(), id, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityExited
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if ready, err := s.ReviewAssignmentReady(t.Context(), id); err != nil || ready {
		t.Fatalf("stopped task settled: %v %v", ready, err)
	}
}

func TestReviewObservationHealthSurvivesRestartWithoutChangingAssignment(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	pr := domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "reviewed", CI: domain.CIFailing, CIObservedAt: now, Review: domain.ReviewChangesRequest, ReviewObservedAt: now}
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview, Mode: domain.SessionModeTUI, InitialReviewPR: &pr, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	before := taskWorkflow(t, s, rec.ID)
	failedAt := now.Add(time.Minute)
	if err := s.RecordReviewObservationUnavailable(t.Context(), rec.ID, failedAt); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	after := taskWorkflow(t, s, rec.ID)
	target := after.ReviewTarget
	if !target.ObservationUnavailable || target.LastAttemptAt == nil || !target.LastAttemptAt.Equal(failedAt) || target.CI != domain.CIFailing || target.Review != domain.ReviewChangesRequest || target.HeadSHA != "reviewed" || after.Lifecycle != domain.TaskOpen || len(after.ReviewRequests) != 1 || after.ReviewRequests[0].ID != before.ReviewRequests[0].ID {
		t.Fatalf("lost evidence or changed assignment: %+v target=%+v", after, target)
	}
	// A response older than the failure cannot clear the notice.
	stale := domain.NewReviewTarget(rec.ID, "p", pr, now.Add(time.Second))
	if err := s.ObserveReviewTarget(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if !taskWorkflow(t, s, rec.ID).ReviewTarget.ObservationUnavailable {
		t.Fatal("stale success cleared failure")
	}
	pr.HeadSHA = "new-head"
	fresh := domain.NewReviewTarget(rec.ID, "p", pr, failedAt.Add(time.Minute))
	if err := s.ObserveReviewTarget(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	final := taskWorkflow(t, s, rec.ID)
	if final.ReviewTarget.ObservationUnavailable || final.ReviewTarget.HeadSHA != "new-head" || final.ReviewRequests[0].TargetSHA != "reviewed" || len(final.ReviewRequests) != 1 {
		t.Fatalf("refresh silently requested review: %+v", final)
	}
}

type breachBeforeReviewCommit struct {
	*sqlite.Store
	breach func()
}

func (s breachBeforeReviewCommit) CommitTaskOperation(ctx context.Context, id string, revision int64, now time.Time) (domain.TaskWorkflow, error) {
	s.breach()
	return s.Store.CommitTaskOperation(ctx, id, revision, now)
}

func TestGroupBudgetDuringReviewMerge(t *testing.T) {
	for _, cmd := range []domain.TaskCommand{domain.TaskComplete, domain.TaskArchive} {
		t.Run(string(cmd), func(t *testing.T) {
			ctx := t.Context()
			s, id, target := deliveredReview(t)
			target.PR.Merged = true
			target.UpdatedAt = time.Now()
			mustNoError(t, s.ObserveReviewTarget(ctx, target))
			g := testGroup(t, s, "p", "Feature")
			mustNoError(t, s.SetTaskGroup(ctx, "p", id, 0, g))
			peer := sampleRecord("p")
			peer.Activity.State = domain.ActivityExited
			peer.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g}
			peer, err := s.CreateSession(ctx, peer)
			mustNoError(t, err)
			conv, err := s.CreateConversation(ctx, "peer", domain.ConversationScopeSession, "p", peer.ID, testNow)
			mustNoError(t, err)
			limit := int64(1)
			mustNoError(t, s.SetTaskGroupLimit(ctx, "p", g, &limit))
			req := taskworkflow.Request{TaskID: id, RequestID: "merge", Command: domain.TaskComplete, Reason: "review_merged", ExpectedRevision: taskWorkflow(t, s, id).Revision}
			before := domain.TaskOpen
			if cmd == domain.TaskArchive {
				task, err := taskworkflow.New(s, fixtureTaskEffects{s}).Run(ctx, req)
				mustNoError(t, err)
				req.RequestID, req.Command, req.ExpectedRevision = "archive", cmd, task.Revision
				before = domain.TaskCompleted
			}
			store := breachBeforeReviewCommit{s, func() {
				amount := 1.0
				mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{
					ID: "late", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(peer.ID),
					Harness: domain.HarnessCodex, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true,
					Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"},
				}))
			}}
			task, err := taskworkflow.New(store, fixtureTaskEffects{s}).Run(ctx, req)
			if !errors.Is(err, domain.ErrTaskCostLimitReached) || task.Operation != nil || task.Lifecycle != before {
				t.Fatalf("lifecycle=%s, owner=%+v, err=%v", task.Lifecycle, task.Operation, err)
			}
			for _, root := range []domain.SessionID{id, peer.ID} {
				b, err := s.ShutdownBudget(ctx, root)
				mustNoError(t, err)
				if b.GroupStopID == "" {
					t.Fatal("missing shutdown request", root)
				}
				mustNoError(t, s.ConfirmTaskCostStop(ctx, b))
			}
			refresh := func() domain.TaskGroupRef {
				costs, err := s.TaskGroupCosts(ctx, "p", g.ID)
				mustNoError(t, err)
				g.Revision = costs[0].Revision
				return g
			}
			mustNoError(t, s.SetTaskGroupLimit(ctx, "p", refresh(), nil))
			mustNoError(t, s.ResumeTaskGroup(ctx, "p", refresh()))
			if task := taskWorkflow(t, s, id); task.Operation != nil || task.Lifecycle != before {
				t.Fatal(task)
			}
		})
	}
}

func TestGroupBudgetDuringReviewMergeRequiresStopEvidence(t *testing.T) {
	ctx := t.Context()
	s, id, target := deliveredReview(t)
	target.PR.Merged = true
	target.UpdatedAt = time.Now()
	mustNoError(t, s.ObserveReviewTarget(ctx, target))
	g := testGroup(t, s, "p", "Feature")
	mustNoError(t, s.SetTaskGroup(ctx, "p", id, 0, g))
	task := taskWorkflow(t, s, id)
	op, _, err := s.BeginTaskOperation(ctx, id, "merge", domain.TaskComplete, "review_merged", task.Revision, time.Now())
	mustNoError(t, err)
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	// A hold cannot substitute for the missing controller stop receipt.
	op = advanceTask(t, s, op, domain.TaskOperationCommitting)
	zero := int64(0)
	mustNoError(t, s.SetTaskGroupLimit(ctx, "p", g, &zero))
	if _, err := s.CommitTaskOperation(ctx, op.ID, op.Revision, time.Now()); !errors.Is(err, domain.ErrTaskStopUnconfirmed) {
		t.Fatal("expected missing stop evidence", err)
	}
	if task := taskWorkflow(t, s, id); task.Operation == nil || task.Operation.ID != op.ID || task.Lifecycle != domain.TaskOpen {
		t.Fatal("released uncertain owner", task)
	}
}
