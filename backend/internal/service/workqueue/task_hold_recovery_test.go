package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type capturedHoldReviewer struct {
	reviewsvc.Manager
	starts int
}

func (r *capturedHoldReviewer) TriggerRequested(context.Context, domain.SessionID, reviewsvc.TriggerRequest) (reviewsvc.TriggerOutcome, error) {
	r.starts++
	return reviewsvc.TriggerOutcome{}, nil
}

type holdReviewCaptureStore struct{ *sqlite.Store }

func (s holdReviewCaptureStore) ListCurrentHeadReviewRunsForSession(context.Context, domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	return []domain.CurrentHeadReviewRun{{Status: domain.ReviewRunRunning}}, nil
}

func TestCompletedFollowupHoldDiscardsCapturedExecution(t *testing.T) {
	s, st, base, initial := followupFixture(t, func(settings *domain.WorkQueueSettings) { settings.Mode = domain.SessionModeTUI })
	_, err := st.MutateSessionRecord(t.Context(), initial.LeadSessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityActive
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions := &followupSessions{store: st, caller: initial.OrchestratorID, lead: initial.LeadSessionID}
	reviewer := &capturedHoldReviewer{}
	runtime := SessionRuntime{Store: holdReviewCaptureStore{st}, Sessions: sessions, Reviews: reviewer, Coordination: coordination.New(coordination.Deps{Store: st, HoldWork: s.HoldWork})}
	s.d.Runtime = &followupRuntime{fakeRuntime: base, real: runtime}
	owners, err := st.ListWorkQueueFollowupOwners(t.Context(), "p")
	if err != nil || len(owners) != 1 {
		t.Fatalf("followup owners: %+v %v", owners, err)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	pause, found, err := st.GetWorkQueuePause(t.Context(), initial.ID)
	if err != nil || !found || !pause.Stopped || len(pause.Agents) != 1 || len(pause.Active) != 1 || !pause.Reviewer {
		t.Fatalf("pause=%+v found=%v err=%v", pause, found, err)
	}
	before := read(t, s, initial.ID)
	task, _, err := st.GetTaskWorkflow(t.Context(), initial.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	reservation := observedHoldStore{Store: st, afterReservation: func() {
		if read(t, s, initial.ID).Revision <= before.Revision {
			t.Error("reservation did not fence completed followup snapshots")
		}
	}}
	if _, err := taskworkflow.New(reservation, queueHoldEffects{store: st}).Run(t.Context(), taskworkflow.Request{TaskID: initial.LeadSessionID, RequestID: "hold-completed-followup", Command: domain.TaskHold, ExpectedRevision: task.Revision}); err != nil {
		t.Fatal(err)
	}
	held := read(t, s, initial.ID)
	if held.Revision <= before.Revision {
		t.Error("hold did not fence completed followup snapshots")
	}
	start(t, s)
	sweep(t, s, 3)
	manager := sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: t.TempDir()})
	task, _, err = st.GetTaskWorkflow(t.Context(), initial.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: initial.LeadSessionID, RequestID: "release-completed-followup", Command: domain.TaskReleaseHold, ExpectedRevision: task.Revision}); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 4)
	got := read(t, s, initial.ID)
	if got.State != "completed" || got.Outcome != initial.Outcome || !got.CompletedAt.Equal(*initial.CompletedAt) || got.LaneID != initial.LaneID {
		t.Fatal("hold rewrote completed history", got)
	}
	if len(sessions.resumed) != 0 || reviewer.starts != 0 {
		t.Fatalf("release restarted held execution: agents=%v reviewer=%d", sessions.resumed, reviewer.starts)
	}
	requests, err := st.ListWorkQueueOwnedRequests(t.Context(), initial.ID)
	if err != nil || len(requests) != 1 {
		t.Fatalf("release created continuation inputs: %+v %v", requests, err)
	}
	if _, found, err := st.GetWorkQueuePause(t.Context(), initial.ID); err != nil || found {
		t.Fatal("held snapshot survived release", found, err)
	}
}

type holdCrashSessions struct{ *followupSessions }

func (s holdCrashSessions) ResumeAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	result, err := s.followupSessions.ResumeAgent(ctx, id)
	if err != nil {
		return result, err
	}
	rec, err := s.store.MutateSessionRecord(ctx, id, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.RuntimeLaunchID += "-recovered"
		return true, nil
	})
	result.Session.SessionRecord = rec
	return result, err
}

func TestCrashRecoveryAfterHoldRestoresNewExecution(t *testing.T) {
	s, st, rt, sessions, i, _ := heldQueueFixture(t)
	acceptHeldQueueTerminalRoot(t, st, i)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
	// Explicitly resumed work has a new controller generation and a distinct
	// accepted request. Simulate a crash leaving that request interrupted.
	rec, err := st.MutateSessionRecord(t.Context(), i.LeadSessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityActive
		rec.Metadata.RuntimeLaunchID = "post-hold-launch"
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	id := "post-hold-native-work"
	_, _, err = st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: id, CallerSessionID: i.OrchestratorID, TargetSessionID: i.LeadSessionID, Operation: "send", RequestHash: "new-work", PayloadJSON: "{}", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if started, err := st.BeginCoordinationDispatch(t.Context(), id, domain.SessionModeTUI, rec.Metadata.RuntimeLaunchID, time.Now()); err != nil || !started {
		t.Fatal(started, err)
	}
	signal := ports.ActivitySignal{CoordinationProtocol: 1, CoordinationID: domain.CoordinationWorkDeliveryID(id), Event: "user-prompt-submit", ProviderTurnID: "post-hold-turn", Timestamp: time.Now()}
	if applied, err := st.UpdateSessionFromActivitySignalAndRecordCoordination(t.Context(), rec, rec.Revision, signal.CoordinationID, signal); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if _, err := st.MutateSessionRecord(t.Context(), i.LeadSessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityExited
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	rt.real.Coordination = coordination.New(coordination.Deps{Store: st, HoldWork: s.HoldWork})
	rt.real.Sessions = holdCrashSessions{sessions}
	if _, found, err := st.GetWorkQueuePause(t.Context(), i.ID); err != nil || found {
		t.Fatal("unexpected pre-crash snapshot", found, err)
	}
	// No PrepareShutdown: recovery must infer only current, post-hold work.
	s = New(s.d)
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if len(sessions.resumed) != 1 || sessions.resumed[0] != i.LeadSessionID {
		t.Fatalf("historical hold suppressed current controller recovery: %v", sessions.resumed)
	}
	if _, linked, err := st.WorkQueueContinuation(t.Context(), id); err != nil || !linked {
		t.Fatal("post-hold work was not continued", linked, err)
	}
	root, _, err := st.GetCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID))
	if err != nil || root.Outcome != "interrupted" {
		t.Fatal("old held input was replayed", root, err)
	}
}

type nativeBoundaryBeforeHoldFailure struct {
	*sqlite.Store
	at       domain.TaskOperationPhase
	cancel   context.CancelFunc
	boundary func()
}

func (s nativeBoundaryBeforeHoldFailure) AdvanceTaskOperation(ctx context.Context, id string, revision int64, phase domain.TaskOperationPhase, message string, now time.Time) (domain.TaskOperation, error) {
	if phase == s.at {
		s.boundary()
		s.cancel()
	}
	return s.Store.AdvanceTaskOperation(ctx, id, revision, phase, message, now)
}
func TestNativeBoundarySurvivesPreStopHoldFailure(t *testing.T) {
	for _, phase := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping} {
		for _, event := range []string{"interrupt", "stop-failure"} {
			t.Run(string(phase)+"/"+event, func(t *testing.T) {
				_, st, _, _, i, _ := heldQueueFixture(t)
				acceptHeldQueueTerminalRoot(t, st, i)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				store := nativeBoundaryBeforeHoldFailure{Store: st, at: phase, cancel: cancel, boundary: func() {
					rec, _, err := st.GetSession(t.Context(), i.LeadSessionID)
					if err != nil {
						t.Fatal(err)
					}
					rec.Activity.State = domain.ActivityIdle
					signal := ports.ActivitySignal{CoordinationProtocol: 1, CoordinationID: domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(i.ID)), Event: event, ProviderTurnID: "hold-native-turn", Timestamp: time.Now()}
					if applied, err := st.UpdateSessionFromActivitySignalAndRecordCoordination(t.Context(), rec, rec.Revision, "", signal); err != nil || !applied {
						t.Fatal("native hook", applied, err)
					}
				}}
				task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
				if err != nil {
					t.Fatal(err)
				}
				result, err := taskworkflow.New(store, queueHoldEffects{store: st, beforeStop: func() { t.Fatal("cancelled hold reached stop effects") }}).Run(ctx, taskworkflow.Request{TaskID: i.LeadSessionID, RequestID: "failed-native-hold", Command: domain.TaskHold, ExpectedRevision: task.Revision})
				if !errors.Is(err, context.Canceled) || result.Operation != nil || result.Lifecycle != domain.TaskOpen {
					t.Fatal("failed hold", result, err)
				}
				rec, _, err := st.GetSession(t.Context(), i.LeadSessionID)
				if err != nil || rec.Activity.State != domain.ActivityIdle {
					t.Fatal("native activity not retained", rec, err)
				}
				root, _, err := st.GetCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID))
				want := "interrupted"
				if event == "stop-failure" {
					want = "failed"
				}
				if err != nil || root.Phase != "finished" || root.Outcome != want {
					t.Fatalf("genuine native outcome lost: %+v %v want=%s", root, err, want)
				}
			})
		}
	}
}

func TestRecoveryAfterHoldReleaseWithoutNewWorkDoesNotResume(t *testing.T) {
	s, st, rt, sessions, i, _ := heldQueueFixture(t)
	acceptHeldQueueTerminalRoot(t, st, i)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold) // idempotent hold has no new stop receipts
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
	rt.real.Coordination = coordination.New(coordination.Deps{Store: st, HoldWork: s.HoldWork})
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if len(sessions.resumed) != 0 {
		t.Fatal("recovery restarted hold-stopped generations", sessions.resumed)
	}
	requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
	if err != nil || len(requests) != 1 || requests[0].Outcome != "interrupted" {
		t.Fatalf("recovery replayed held work: %+v %v", requests, err)
	}
}

func TestImplementationResumeDoesNotRequestReviewOnChangedHead(t *testing.T) {
	ctx := t.Context()
	s, st, rt, co, _, item, root := ownedInputFixture(t)
	rt.Sessions = &followupSessions{store: st, caller: item.OrchestratorID, lead: root.TargetSessionID}
	sweep(t, s, 2)
	item = read(t, s, item.ID)
	now := time.Now()
	pr := domain.PullRequest{URL: "https://github.com/example/repo/pull/1", Number: 1, HeadSHA: "A", SessionID: item.LeadSessionID, UpdatedAt: now}
	if err := st.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertReview(ctx, domain.Review{ID: "primary", SessionID: item.LeadSessionID, ProjectID: item.ProjectID, Harness: domain.ReviewerCodex, PRURL: pr.URL, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertReviewRun(ctx, domain.ReviewRun{
		ID: "original", ReviewID: "primary", SessionID: item.LeadSessionID, Harness: domain.ReviewerCodex, PRURL: pr.URL,
		TargetSHA: pr.HeadSHA, TriggerSource: domain.ReviewTriggerAuto, Status: domain.ReviewRunRunning, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	reviewer := &capturedHoldReviewer{}
	runtime := SessionRuntime{Store: st, Sessions: rt.Sessions, Reviews: reviewer, Coordination: co}
	stopQueue(t, s)
	if err := runtime.Capture(ctx, item, view(t, s).Queue.Generation); err != nil {
		t.Fatal(err)
	}
	pause, found, err := st.GetWorkQueuePause(ctx, item.ID)
	if err != nil || !found || !pause.Reviewer {
		t.Fatal("expected saved reviewer", pause, err)
	}
	pr.HeadSHA = "B"
	if err := st.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	start(t, s)
	if err := runtime.Resume(ctx, read(t, s, item.ID), view(t, s).Queue.Generation); err != nil {
		t.Fatal(err)
	}
	if reviewer.starts != 0 {
		t.Fatal("resume requested a new review on the changed head")
	}
}
