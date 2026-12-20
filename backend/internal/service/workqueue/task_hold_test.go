package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type heldQueueRuntime struct {
	*followupRuntime
	readyHook func()
}

func (r *heldQueueRuntime) Starting(context.Context, domain.WorkQueueItem) (bool, error) {
	return false, nil
}
func (r *heldQueueRuntime) Lead(ctx context.Context, id string) (domain.SessionRecord, bool, error) {
	return r.real.Lead(ctx, id)
}
func (r *heldQueueRuntime) Work(ctx context.Context, id string) (domain.CoordinationWork, bool, error) {
	w, found, err := r.real.Work(ctx, id)
	if found || err != nil {
		return w, found, err
	}
	return r.fakeRuntime.Work(ctx, id)
}
func (r *heldQueueRuntime) Ready(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	ready, err := r.fakeRuntime.Ready(ctx, i)
	if r.readyHook != nil {
		hook := r.readyHook
		r.readyHook = nil
		hook()
	}
	return ready, err
}

type queueHoldEffects struct {
	store      *sqlite.Store
	beforeStop func()
}

func (e queueHoldEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (e queueHoldEffects) StopMember(ctx context.Context, _ domain.TaskOperation, member domain.TaskStoppedMember) error {
	if e.beforeStop != nil {
		e.beforeStop()
	}
	_, err := e.store.MutateSessionRecord(ctx, member.SessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityExited
		return true, nil
	})
	return err
}
func queueTaskCommand(t *testing.T, st *sqlite.Store, id domain.SessionID, command domain.TaskCommand) domain.TaskWorkflow {
	t.Helper()
	task, _, err := st.GetTaskWorkflow(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	result, err := taskworkflow.New(st, queueHoldEffects{store: st}).Run(t.Context(), taskworkflow.Request{TaskID: id, RequestID: string(command) + time.Now().String(), Command: command, ExpectedRevision: task.Revision})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func heldQueueFixture(t *testing.T, types ...domain.TaskType) (*Service, *sqlite.Store, *heldQueueRuntime, *followupSessions, domain.WorkQueueItem, domain.WorkQueueItem) {
	t.Helper()
	s, st, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	i := add(t, s, "hold-first", lane)
	next := add(t, s, "hold-next", lane)
	start(t, s)
	sweep(t, s, 6)
	i = read(t, s, i.ID)
	now := time.Now()
	caller := coordinationActor(t, st)
	typ := domain.TaskImplementation
	if len(types) > 0 {
		typ = types[0]
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{TaskType: typ, ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex, ClientRequestID: domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(i.ID)), Activity: domain.Activity{State: domain.ActivityActive}, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CommitClientRequestSession(t.Context(), lead.ID); err != nil {
		t.Fatal(err)
	}
	i.LeadSessionID = lead.ID
	i.OrchestratorID = caller
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	_, _, err = st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: domain.WorkQueueLeadRequestID(i.ID), CallerSessionID: caller, TargetSessionID: lead.ID, Operation: "spawn", RequestHash: "hold-root", PayloadJSON: "{}", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	sessions := &followupSessions{store: st, caller: caller, lead: lead.ID}
	runtime := &heldQueueRuntime{followupRuntime: &followupRuntime{fakeRuntime: rt, real: SessionRuntime{Store: st, Sessions: sessions}}}
	s.d.Runtime = runtime
	return s, st, runtime, sessions, read(t, s, i.ID), next
}
func TestInitialQueueTurnHoldReleaseAndExplicitResumeCompletes(t *testing.T) {
	s, st, rt, sessions, i, next := heldQueueFixture(t)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
	i = read(t, s, i.ID)
	if i.RootHoldOperationID == "" {
		t.Fatal("missing intentional interruption receipt")
	}
	root, _, err := st.GetCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID))
	if err != nil || root.Outcome != "interrupted" {
		t.Fatalf("root=%+v error=%v", root, err)
	}
	sweep(t, s, 5)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
	sweep(t, s, 5)
	i = read(t, s, i.ID)
	if i.Phase != "running" || i.RuntimeFailures != 0 || i.Error != "" || read(t, s, next.ID).State != "pending" {
		t.Fatalf("hold poisoned queue: %+v", i)
	}
	if len(sessions.resumed) != 0 || rt.messages != 0 || rt.launches != 1 {
		t.Fatal("hold/release replayed work")
	}
	// Explicit user resume completes new work without rewriting the cancelled root.
	if _, err := sessions.ResumeAgent(t.Context(), i.LeadSessionID); err != nil {
		t.Fatal(err)
	}
	rt.ready[i.ID] = true
	sweep(t, s, 2)
	if read(t, s, i.ID).State != "completed" || read(t, s, next.ID).State != "in_progress" {
		t.Fatal("successful work did not free lane")
	}
	root, _, err = st.GetCoordinationWork(t.Context(), root.ID)
	if err != nil || root.Outcome != "interrupted" {
		t.Fatal("cancelled input was replayed")
	}
}
func TestQueueStopHoldStartReleaseDiscardsInterruptedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		holdFirst, releaseBeforeStart bool
	}{
		{name: "stop_hold_start_release"},
		{name: "hold_stop_start_release", holdFirst: true},
		{name: "stop_hold_release_start", releaseBeforeStart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, rt, sessions, i, next := heldQueueFixture(t)
			rt.real.Coordination = coordination.New(coordination.Deps{Store: st})
			beforeHold := read(t, s, i.ID)
			if tc.holdFirst {
				queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
			}
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			snapshot, found, err := st.GetWorkQueuePause(t.Context(), i.ID)
			wantCaptured := 1
			if tc.holdFirst {
				wantCaptured = 0
			}
			if err != nil || !found || !snapshot.Stopped || len(snapshot.Agents) != wantCaptured || len(snapshot.Active) != wantCaptured {
				t.Fatalf("pause=%+v found=%v err=%v", snapshot, found, err)
			}
			if !tc.holdFirst {
				queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
			}
			if !tc.releaseBeforeStart {
				start(t, s)
			}
			sweep(t, s, 5)
			i = read(t, s, i.ID)
			if i.Phase != "paused" || i.RuntimeFailures != 0 || i.Error != "" || read(t, s, next.ID).State != "pending" {
				t.Fatalf("held queue restoration failed: %+v", i)
			}
			if err := rt.real.Resume(t.Context(), i, view(t, s).Queue.Generation); !errors.Is(err, errRecoveryPending) {
				t.Fatalf("direct resume while held: %v", err)
			}
			// Exercise the public manager admission, including WorkQueueHeld derived
			// from the retained stopped snapshot, rather than bypassing it with Engine.
			manager := sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: t.TempDir()})
			task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			released, err := manager.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: i.LeadSessionID, RequestID: "release-queue-hold", Command: domain.TaskReleaseHold, ExpectedRevision: task.Revision})
			if err != nil || released.Lifecycle != domain.TaskOpen {
				t.Fatalf("manager release: %+v %v", released, err)
			}
			rec, _, err := st.GetSession(t.Context(), i.LeadSessionID)
			if err != nil || !rec.WorkQueueHeld || rec.Activity.State != domain.ActivityExited {
				t.Fatalf("release removed execution fence or started task: %+v %v", rec, err)
			}
			if err := manager.ReopenTaskForResume(t.Context(), i.LeadSessionID); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
				t.Fatalf("release bypassed queue execution fence: %v", err)
			}
			if tc.releaseBeforeStart {
				start(t, s)
			}
			// Even a caller holding the pre-hold item must discard the saved inputs.
			if err := rt.real.Resume(t.Context(), beforeHold, view(t, s).Queue.Generation); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 4)
			i = read(t, s, i.ID)
			if i.Phase != "running" || i.RuntimeFailures != 0 || i.Error != "" || len(sessions.resumed) != 0 || rt.messages != 0 {
				t.Fatalf("release replayed snapshot or blocked queue: %+v resumed=%v", i, sessions.resumed)
			}
			if _, found, err := st.GetWorkQueuePause(t.Context(), i.ID); err != nil || found {
				t.Fatalf("stale snapshot retained: %v %v", found, err)
			}
			requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
			if err != nil || len(requests) != 1 || requests[0].Outcome != "interrupted" {
				t.Fatalf("release replayed cancelled input: %+v %v", requests, err)
			}
			rec, _, err = st.GetSession(t.Context(), i.LeadSessionID)
			if err != nil || rec.WorkQueueHeld {
				t.Fatalf("queue restoration retained execution fence: %+v %v", rec, err)
			}
			if _, err := sessions.ResumeAgent(t.Context(), i.LeadSessionID); err != nil {
				t.Fatal(err)
			}
			rt.ready[i.ID] = true
			sweep(t, s, 2)
			if read(t, s, i.ID).State != "completed" {
				t.Fatal("released work did not complete")
			}
		})
	}
}
func TestQueueCompletionRechecksHoldAfterReadiness(t *testing.T) {
	s, st, rt, _, i, next := heldQueueFixture(t)
	if err := st.FinishCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID), "completed", "", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	rt.ready[i.ID] = true
	rt.readyHook = func() { queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold) }
	// A concurrent hold can yield a CAS conflict; reconciliation must retain the lane.
	_, err := s.Reconcile(t.Context(), "p")
	if err != nil && !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal(err)
	}
	sweep(t, s, 4)
	if read(t, s, i.ID).State != "in_progress" || read(t, s, next.ID).State != "pending" {
		t.Fatal("held completion freed lane")
	}
}
func TestQueueCompletionRejectsHeldTaskAndActiveOperation(t *testing.T) {
	for _, typ := range []domain.TaskType{domain.TaskImplementation, domain.TaskPlanning, domain.TaskPRReview} {
		for _, active := range []bool{false, true} {
			t.Run(string(typ)+map[bool]string{false: "/held", true: "/operation"}[active], func(t *testing.T) {
				s, st, _, _, i, _ := heldQueueFixture(t, typ)
				if active {
					task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
					if err != nil {
						t.Fatal(err)
					}
					if _, _, err = st.BeginTaskOperation(t.Context(), i.LeadSessionID, "reserve-hold", domain.TaskHold, "", task.Revision, time.Now()); err != nil {
						t.Fatal(err)
					}
				} else {
					queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
				}
				// Use a fresh queue revision: lifecycle admission must stand independently of CAS.
				i = read(t, s, i.ID)
				now := time.Now()
				i.State = "completed"
				i.Phase = "completed"
				i.Outcome = "completed"
				i.CompletedAt = &now
				if err := st.UpdateWorkQueueItem(t.Context(), i); !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatalf("completion admitted: %v", err)
				}
			})
		}
	}
}
func TestHoldDoesNotHideEarlierQueueFailure(t *testing.T) {
	for _, outcome := range []string{"failed", "cancelled", "interrupted"} {
		t.Run(outcome, func(t *testing.T) {
			s, st, _, _, i, _ := heldQueueFixture(t)
			if err := st.FinishCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID), outcome, "failed", "failed before hold", time.Now()); err != nil {
				t.Fatal(err)
			}
			queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
			queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
			sweep(t, s, 2)
			i = read(t, s, i.ID)
			if i.RootHoldOperationID != "" || !strings.HasPrefix(i.Error, manualInterventionPrefix) {
				t.Fatalf("hold hid previous failure: %+v", i)
			}

		})
	}
}

func TestQueueHoldDiscardsSnapshotCapturedDuringStop(t *testing.T) {
	s, st, rt, sessions, i, _ := heldQueueFixture(t)
	task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	effects := queueHoldEffects{store: st, beforeStop: func() {
		if err := rt.real.Capture(t.Context(), i, view(t, s).Queue.Generation); err != nil {
			t.Fatal(err)
		}
	}}
	_, err = taskworkflow.New(st, effects).Run(t.Context(), taskworkflow.Request{TaskID: i.LeadSessionID, RequestID: "hold-capture-race", Command: domain.TaskHold, ExpectedRevision: task.Revision})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, found, err := st.GetWorkQueuePause(t.Context(), i.ID)
	if err != nil || !found || len(snapshot.Agents) != 1 {
		t.Fatalf("pause=%+v found=%v err=%v", snapshot, found, err)
	}
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
	if err := rt.real.Resume(t.Context(), i, view(t, s).Queue.Generation); err != nil {
		t.Fatal(err)
	}
	if len(sessions.resumed) != 0 {
		t.Fatal("replayed a controller captured during hold")
	}
	if _, found, err := st.GetWorkQueuePause(t.Context(), i.ID); err != nil || found {
		t.Fatal("retained superseded snapshot", err)
	}
}

// Cancel after durable reservation, before the engine can enter stopping.
// The engine must settle failure using its uncancelled bookkeeping context.
type cancelledHoldStore struct {
	*sqlite.Store
	cancelAt domain.TaskOperationPhase
	cancel   context.CancelFunc
}

func (s cancelledHoldStore) AdvanceTaskOperation(ctx context.Context, id string, revision int64, phase domain.TaskOperationPhase, message string, now time.Time) (domain.TaskOperation, error) {
	if phase == s.cancelAt {
		s.cancel()
	}
	return s.Store.AdvanceTaskOperation(ctx, id, revision, phase, message, now)
}
func TestFailedHoldBeforeStoppingPreservesQueueRestoration(t *testing.T) {
	for _, priorHold := range []bool{false, true} {
		for _, cancelAt := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping} {
			name := string(cancelAt)
			if priorHold {
				name += "/earlier_successful_hold"
			}
			t.Run(name, func(t *testing.T) {
				s, st, rt, sessions, i, _ := heldQueueFixture(t)
				rt.real.Coordination = coordination.New(coordination.Deps{Store: st})
				if priorHold {
					queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
					queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
					// New explicit work after the earlier successful hold is now active.
					_, err := st.MutateSessionRecord(t.Context(), i.LeadSessionID, func(rec *domain.SessionRecord) (bool, error) {
						rec.Activity.State = domain.ActivityActive
						return true, nil
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 3)
				before := read(t, s, i.ID)
				pause, found, err := st.GetWorkQueuePause(t.Context(), i.ID)
				if err != nil || !found || !pause.Stopped || len(pause.Agents) != 1 || len(pause.Active) != 1 {
					t.Fatalf("pause=%+v found=%v err=%v", pause, found, err)
				}
				task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				effects := queueHoldEffects{store: st, beforeStop: func() { t.Fatal("failed hold must not stop agents") }}
				engine := taskworkflow.New(cancelledHoldStore{Store: st, cancelAt: cancelAt, cancel: cancel}, effects)
				result, err := engine.Run(ctx, taskworkflow.Request{TaskID: i.LeadSessionID, RequestID: "cancel-reserved-hold", Command: domain.TaskHold, ExpectedRevision: task.Revision})
				if !errors.Is(err, context.Canceled) || result.Lifecycle != domain.TaskOpen || result.Operation != nil {
					t.Fatalf("cancelled hold=%+v err=%v", result, err)
				}
				op, found, err := st.GetTaskOperationByRequest(t.Context(), "cancel-reserved-hold")
				if err != nil || !found || op.Phase != domain.TaskOperationFailed {
					t.Fatalf("operation=%+v found=%v err=%v", op, found, err)
				}
				after := read(t, s, i.ID)
				if after.RootHoldOperationID != before.RootHoldOperationID || (after.LastTaskHoldAt == nil) != (before.LastTaskHoldAt == nil) || before.LastTaskHoldAt != nil && !after.LastTaskHoldAt.Equal(*before.LastTaskHoldAt) {
					t.Fatalf("failed reservation changed hold evidence: id %q -> %q, time %v -> %v", before.RootHoldOperationID, after.RootHoldOperationID, before.LastTaskHoldAt, after.LastTaskHoldAt)
				}
				start(t, s)
				sweep(t, s, 4)
				if len(sessions.resumed) != 1 || sessions.resumed[0] != i.LeadSessionID {
					t.Fatalf("queue failed to restore captured controller: %v", sessions.resumed)
				}
				if _, found, err := st.GetWorkQueuePause(t.Context(), i.ID); err != nil || found {
					t.Fatalf("restoration retained pause: %v %v", found, err)
				}
				requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
				if err != nil {
					t.Fatal(err)
				}
				restoredInput := false
				for _, w := range requests {
					if strings.HasPrefix(w.ID, "queue-resume-") && w.TargetSessionID == i.LeadSessionID {
						restoredInput = true
					}
				}
				if !restoredInput {
					t.Fatal("queue discarded captured active work instead of restoring it")
				}
			})
		}
	}
}

func acceptHeldQueueTerminalRoot(t *testing.T, st *sqlite.Store, i domain.WorkQueueItem) {
	t.Helper()
	rec, err := st.MutateSessionRecord(t.Context(), i.LeadSessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.RuntimeLaunchID = "hold-native-launch"
		rec.Metadata.AgentSessionID = "hold-native-session"
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	id := domain.WorkQueueLeadRequestID(i.ID)
	if started, err := st.BeginCoordinationDispatch(t.Context(), id, domain.SessionModeTUI, rec.Metadata.RuntimeLaunchID, time.Now()); err != nil || !started {
		t.Fatal("dispatch", started, err)
	}
	signal := ports.ActivitySignal{CoordinationProtocol: 1, CoordinationID: domain.CoordinationWorkDeliveryID(id), Event: "user-prompt-submit", ProviderTurnID: "hold-native-turn", Timestamp: time.Now()}
	if applied, err := st.UpdateSessionFromActivitySignalAndRecordCoordination(t.Context(), rec, rec.Revision, signal.CoordinationID, signal); err != nil || !applied {
		t.Fatal("accept native work", applied, err)
	}
	root, found, err := st.GetCoordinationWork(t.Context(), id)
	if err != nil || !found || root.Phase != "running" || root.TargetMode != domain.SessionModeTUI {
		t.Fatalf("root=%+v found=%v err=%v", root, found, err)
	}
}
func TestHeldInitializedLeadReleasesProjectStartupSlot(t *testing.T) {
	s, st, rt, sessions, i, next := heldQueueFixture(t)
	acceptHeldQueueTerminalRoot(t, st, i)
	// Persist the reachable window after native acceptance but before starting
	// reconciliation has acknowledged that initialized lead.
	i = read(t, s, i.ID)
	i.Phase = "starting"
	i.DispatchAccepted = false
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	lane, err := s.AddLane(t.Context(), "p", "Independent")
	if err != nil {
		t.Fatal(err)
	}
	parallel := add(t, s, "other-lane", lane.ID)
	queueTaskCommand(t, st, i.LeadSessionID, domain.TaskHold)
	sweep(t, s, 6)
	i = read(t, s, i.ID)
	task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
	if err != nil || task.Lifecycle != domain.TaskOnHold || i.State != "in_progress" || i.Phase != "running" || !i.DispatchAccepted || read(t, s, next.ID).State != "pending" {
		t.Fatalf("held lane/startup ownership: %+v task=%+v err=%v", i, task, err)
	}
	other := read(t, s, parallel.ID)
	if other.State != "in_progress" || other.Phase != "running" || rt.launches != 2 {
		t.Fatalf("held startup blocked other lane: %+v launches=%d", other, rt.launches)
	}
	if len(sessions.resumed) != 0 {
		t.Fatal("holding restarted a controller")
	}
}

type observedHoldStore struct {
	*sqlite.Store
	afterReservation func()
}

func (s observedHoldStore) BeginTaskOperation(ctx context.Context, id domain.SessionID, requestID string, command domain.TaskCommand, reason string, revision int64, now time.Time) (domain.TaskOperation, bool, error) {
	op, created, err := s.Store.BeginTaskOperation(ctx, id, requestID, command, reason, revision, now)
	if err == nil && created && s.afterReservation != nil {
		s.afterReservation()
	}
	return op, created, err
}
func TestCoordinationObservationDuringHoldPreservesQueueProgress(t *testing.T) {
	for _, phase := range []string{"reservation", "stopping"} {
		t.Run(phase, func(t *testing.T) {
			s, st, rt, sessions, i, _ := heldQueueFixture(t)
			acceptHeldQueueTerminalRoot(t, st, i)
			coord := coordination.New(coordination.Deps{Store: st, HoldWork: s.HoldWork})
			id := domain.WorkQueueLeadRequestID(i.ID)
			observed := false
			observe := func() {
				observed = true
				if err := coord.Process(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				root, _, err := st.GetCoordinationWork(t.Context(), id)
				if err != nil || root.Phase != "running" {
					t.Fatalf("observer settled root before hold owned its outcome: %+v %v", root, err)
				}
			}
			store := observedHoldStore{Store: st}
			effects := queueHoldEffects{store: st}
			if phase == "reservation" {
				store.afterReservation = observe
			} else {
				effects.beforeStop = observe
			}
			task, _, err := st.GetTaskWorkflow(t.Context(), i.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			_, err = taskworkflow.New(store, effects).Run(t.Context(), taskworkflow.Request{TaskID: i.LeadSessionID, RequestID: "observed-hold", Command: domain.TaskHold, ExpectedRevision: task.Revision})
			if err != nil || !observed {
				t.Fatal("hold observation", observed, err)
			}
			root, _, err := st.GetCoordinationWork(t.Context(), id)
			if err != nil || root.Outcome != "interrupted" {
				t.Fatalf("hold lost interruption: %+v %v", root, err)
			}
			queueTaskCommand(t, st, i.LeadSessionID, domain.TaskReleaseHold)
			sweep(t, s, 3)
			i = read(t, s, i.ID)
			if i.Error != "" || i.Phase != "running" || i.RuntimeFailures != 0 {
				t.Fatalf("hold became queue failure: %+v", i)
			}
			if _, err := sessions.ResumeAgent(t.Context(), i.LeadSessionID); err != nil {
				t.Fatal(err)
			}
			rt.ready[i.ID] = true
			sweep(t, s, 2)
			if read(t, s, i.ID).State != "completed" {
				t.Fatal("explicit new work could not complete")
			}
			requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
			if err != nil || len(requests) != 1 || requests[0].Outcome != "interrupted" {
				t.Fatalf("original request replayed: %+v %v", requests, err)
			}
		})
	}
}
