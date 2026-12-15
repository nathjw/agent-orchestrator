package taskworkflow_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type effects struct {
	store                       *sqlite.Store
	prepareErr                  error
	stopErr                     error
	afterStop                   func()
	prepared, released, stopped int
}

func (e *effects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	e.prepared++
	if e.prepareErr != nil {
		return nil, e.prepareErr
	}
	return func() { e.released++ }, nil
}
func (e *effects) StopMember(ctx context.Context, op domain.TaskOperation, member domain.TaskStoppedMember) error {
	e.stopped++
	if e.stopErr != nil {
		return e.stopErr
	}
	_, err := e.store.MutateSessionRecord(ctx, member.SessionID, func(rec *domain.SessionRecord) (bool, error) {
		if rec.Metadata.RuntimeLaunchID != member.RuntimeLaunchID || rec.Metadata.ControllerGeneration != member.ControllerGeneration {
			return false, domain.ErrTaskChanged
		}
		rec.Activity.State = domain.ActivityExited
		return true, nil
	})
	if e.afterStop != nil {
		e.afterStop()
	}
	return err
}
func fixture(t *testing.T) (*sqlite.Store, *effects, taskworkflow.Request) {
	t.Helper()
	s := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: "task", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "task", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, Metadata: domain.SessionMetadata{RuntimeLaunchID: "first-launch"}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	task, found, err := s.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil || !found {
		t.Fatalf("workflow %v %v", found, err)
	}
	return s, &effects{store: s}, taskworkflow.Request{TaskID: rec.ID, RequestID: "complete-request", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision}
}

func TestCompletionAndArchiveUseOneWorkflow(t *testing.T) {
	s, effect, request := fixture(t)
	engine := taskworkflow.New(s, effect)
	completed, err := engine.Run(t.Context(), request)
	if err != nil || completed.Lifecycle != domain.TaskCompleted || completed.Operation != nil {
		t.Fatalf("complete: %+v %v", completed, err)
	}
	if effect.stopped != 1 || effect.prepared != effect.released {
		t.Fatalf("effects: %+v", effect)
	}
	// Retrying a committed request does not reacquire runtime leases or stop again.
	effect.prepareErr = errors.New("must not prepare a committed retry")
	if _, err = engine.Run(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if effect.stopped != 1 || effect.prepared != 1 {
		t.Fatalf("retry repeated effects: %+v", effect)
	}
	effect.prepareErr = nil
	request.RequestID = "archive-request"
	request.Command = domain.TaskArchive
	request.ExpectedRevision = completed.Revision
	archived, err := engine.Run(t.Context(), request)
	if err != nil || archived.Lifecycle != domain.TaskArchived {
		t.Fatalf("archive: %+v %v", archived, err)
	}
	if effect.stopped != 1 {
		t.Fatal("archiving completed task stopped execution again")
	}
}

func TestUnknownStopRetainsOwnershipAndRecoveryRetriesRecordedIntent(t *testing.T) {
	s, effect, request := fixture(t)
	engine := taskworkflow.New(s, effect)
	unknown := errors.New("runtime stop outcome is unknown")
	effect.stopErr = unknown
	task, err := engine.Run(t.Context(), request)
	if !errors.Is(err, unknown) || task.Lifecycle != domain.TaskOpen || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("unknown stop: %+v %v", task, err)
	}
	if effect.released != 1 {
		t.Fatal("local admission lease leaked")
	}
	other := request
	other.RequestID = "competing-request"
	other.Command = domain.TaskStopAndArchive
	if _, err = engine.Run(t.Context(), other); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("competing command: %v", err)
	}
	// New executor has no memory of the first attempt. It must use durable intent.
	effect.stopErr = nil
	restarted := taskworkflow.New(s, effect)
	if err = restarted.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	task, _, err = s.GetTaskWorkflow(t.Context(), request.TaskID)
	if err != nil || task.Lifecycle != domain.TaskCompleted || task.Operation != nil || effect.stopped != 2 {
		t.Fatalf("recovered: %+v stops=%d err=%v", task, effect.stopped, err)
	}
}

func TestCancellationAfterEffectBeforeReceiptRequiresRecovery(t *testing.T) {
	s, effect, request := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	effect.afterStop = cancel
	engine := taskworkflow.New(s, effect)
	task, err := engine.Run(ctx, request)
	if !errors.Is(err, context.Canceled) || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("cancelled effect: %+v %v", task, err)
	}
	members, err := s.ListTaskOperationMembers(t.Context(), task.Operation.ID)
	if err != nil || len(members) != 1 || members[0].Stopped {
		t.Fatalf("uncommitted receipt: %+v %v", members, err)
	}
	effect.afterStop = nil
	completed, err := taskworkflow.New(s, effect).Resume(t.Context(), task.Operation.ID)
	if err != nil || completed.Lifecycle != domain.TaskCompleted || effect.stopped != 2 {
		t.Fatalf("repeated stop: %+v stops=%d err=%v", completed, effect.stopped, err)
	}
}

func TestPreparationFailureDoesNotPublishOwnership(t *testing.T) {
	s, effect, request := fixture(t)
	effect.prepareErr = errors.New("input still admitted")
	if _, err := taskworkflow.New(s, effect).Run(t.Context(), request); !errors.Is(err, effect.prepareErr) {
		t.Fatal(err)
	}
	task, _, err := s.GetTaskWorkflow(t.Context(), request.TaskID)
	if err != nil || task.Operation != nil || task.Revision != request.ExpectedRevision || effect.stopped != 0 {
		t.Fatalf("preparation changed durable state: %+v %v", task, err)
	}
}

func TestCompletedTaskFencesExecutionAndRestorePreservesCompleted(t *testing.T) {
	s, e, req := fixture(t)
	if err := s.UpsertReview(t.Context(), domain.Review{ID: "existing-review", ProjectID: "task", SessionID: req.TaskID, Harness: domain.ReviewerCodex, ReviewerActivityState: domain.ActivityExited, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	current, _, err := s.GetTaskWorkflow(t.Context(), req.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	req.ExpectedRevision = current.Revision

	engine := taskworkflow.New(s, e)
	task, err := engine.Run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	id := req.TaskID
	checks := map[string]func() error{
		"child": func() error {
			_, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "task", TaskParentID: id, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex})
			return err
		},
		"controller": func() error {
			err := s.ClaimChatControllerGeneration(t.Context(), id, "new-controller")
			return err
		},
		"review": func() error {
			return s.UpsertReview(t.Context(), domain.Review{ID: "late-review", SessionID: id, Harness: domain.ReviewerCodex, CreatedAt: time.Now(), UpdatedAt: time.Now()})
		},
		"review panel": func() error {
			return s.CreateReviewPanel(t.Context(), nil, "snapshot", []domain.Review{{ID: "late-panel", SessionID: id, Harness: domain.ReviewerCodex}}, nil)
		},
		"review launch rollback": func() error {
			_, err := s.RestoreReviewLaunchState(t.Context(), domain.Review{ID: "existing-review", SessionID: id}, time.Now())
			return err
		},
		"pause": func() error {
			_, err := s.ReserveCooperativePause(t.Context(), domain.CooperativePause{ID: "late-pause", TargetSessionID: id, CallerSessionID: id, CreatedAt: time.Now()})
			return err
		},
		"coordination": func() error {
			_, _, err := s.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "late-work", CallerSessionID: id, TargetSessionID: id, Operation: "send", RequestHash: "hash", PayloadJSON: `{"text":"late"}`, CreatedAt: time.Now()})
			return err
		},
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			if err := check(); !errors.Is(err, domain.ErrTaskExecutionClosed) {
				t.Fatalf("closed admission: %v", err)
			}
		})
	}
	if projected, err := s.ProjectProviderEvent(t.Context(), "unused-closed-conversation", id, "old-generation", "late-event", "late", "{}", time.Now(), func(context.Context) error { t.Fatal("closed task projected late provider output"); return nil }); err != nil || projected {
		t.Fatalf("late provider event: %v %v", projected, err)
	}

	req.Command = domain.TaskArchive
	req.RequestID = "archive"
	req.ExpectedRevision = task.Revision
	task, err = engine.Run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	archived, _, err := s.GetSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	req.Command = domain.TaskRestore
	req.RequestID = "restore"
	req.ExpectedRevision = task.Revision
	task, err = engine.Run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	restored, _, err := s.GetSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if task.Lifecycle != domain.TaskCompleted || restored.IsTerminated || restored.Activity.State != domain.ActivityExited || restored.CleanupGeneration <= archived.CleanupGeneration || e.stopped != 1 {
		t.Fatalf("restore launched or reopened: %+v %+v stops=%d", task, restored, e.stopped)
	}
	if err := s.UpsertSessionWorktree(t.Context(), domain.SessionWorktreeRecord{SessionID: id, RepoName: "root", WorktreePath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if applied, err := s.FinalizeTaskWorkspaceCleanup(t.Context(), id, archived.CleanupGeneration); err != nil || applied {
		t.Fatalf("stale cleanup applied=%v err=%v", applied, err)
	}
	rows, err := s.ListSessionWorktrees(t.Context(), id)
	if err != nil || len(rows) != 1 {
		t.Fatalf("stale cleanup erased history: %v %v", rows, err)
	}
	req.Command = domain.TaskReopen
	req.RequestID = "reopen"
	req.ExpectedRevision = task.Revision
	opened, err := engine.Run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Lifecycle != domain.TaskOpen || opened.Epoch != task.Epoch+1 {
		t.Fatalf("reopen: %+v", opened)
	}
}

func TestCheckpointDeliveryObligationPreventsCompletionBeforeFailureCallback(t *testing.T) {
	s, effect, req := fixture(t)
	now := time.Now().UTC()
	other, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "task", Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	work, _, err := s.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "checkpoint-delivery", CallerSessionID: req.TaskID, TargetSessionID: other.ID, Operation: "send", RequestHash: "checkpoint-hash", PayloadJSON: `{"pauseId":"checkpoint","pauseStage":"instruction"}`, WakeState: "unavailable", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	engine := taskworkflow.New(s, effect)
	complete := func() (domain.TaskWorkflow, error) {
		t.Helper()
		task, _, err := s.GetTaskWorkflow(t.Context(), req.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		req.ExpectedRevision = task.Revision
		return engine.Run(t.Context(), req)
	}
	// Previously Begin succeeded here and failure during StopMember changed this
	// receipt to pending. Admission must account for that future callback first.
	for _, stage := range []string{"before delivery failure", "pending failure callback"} {
		task, err := complete()
		if !errors.Is(err, domain.ErrTaskUnsettled) || task.Operation != nil || effect.stopped != 0 {
			t.Fatalf("%s: task=%+v stop=%d err=%v", stage, task, effect.stopped, err)
		}
		if stage == "before delivery failure" {
			if err := s.FinishCoordinationWork(t.Context(), work.ID, "failed", "", "target delivery failed", now); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.SetCoordinationWakeState(t.Context(), work.ID, "accepted", "", now); err != nil {
		t.Fatal(err)
	}
	task, err := complete()
	if err != nil || task.Lifecycle != domain.TaskCompleted || effect.stopped != 1 {
		t.Fatalf("settled callback: %+v %v", task, err)
	}
}

type lateStopObservationStore struct {
	*sqlite.Store
	afterReceipt func(domain.TaskStoppedMember) error
}

func (s *lateStopObservationStore) ConfirmTaskMemberStopped(ctx context.Context, member domain.TaskStoppedMember, revision int64) error {
	if err := s.Store.ConfirmTaskMemberStopped(ctx, member, revision); err != nil {
		return err
	}
	return s.afterReceipt(member)
}

func TestConfirmedStopRejectsLateActivityBeforeRecovery(t *testing.T) {
	s, e, req := fixture(t)
	life := lifecycle.New(s, nil)
	injected := errors.New("crash after stop receipt")
	wrapped := &lateStopObservationStore{Store: s}
	wrapped.afterReceipt = func(member domain.TaskStoppedMember) error {
		// The process's final hook arrives after its conclusive stop receipt.
		if err := life.ApplyActivitySignal(t.Context(), member.SessionID, ports.ActivitySignal{Valid: true, State: domain.ActivityActive, Event: "user-prompt-submit", LatestUserPrompt: "late input", LaunchID: member.RuntimeLaunchID, Timestamp: time.Now().UTC()}); err != nil {
			return err
		}
		return injected
	}
	task, err := taskworkflow.New(wrapped, e).Run(t.Context(), req)
	if !errors.Is(err, injected) || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("receipt interruption: %+v %v", task, err)
	}
	rec, _, err := s.GetSession(t.Context(), req.TaskID)
	if err != nil || rec.Activity.State != domain.ActivityExited || rec.Metadata.LatestUserPrompt != "" {
		t.Fatalf("late hook revived stopped generation: %+v %v", rec, err)
	}
	completed, err := taskworkflow.New(s, e).Resume(t.Context(), task.Operation.ID)
	if err != nil || completed.Lifecycle != domain.TaskCompleted || e.stopped != 1 {
		t.Fatalf("recovery: %+v stops=%d err=%v", completed, e.stopped, err)
	}
}

func TestStaleCommandDoesNotPrepareExternalEffects(t *testing.T) {
	s, e, req := fixture(t)
	req.ExpectedRevision--
	if _, err := taskworkflow.New(s, e).Run(t.Context(), req); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatal(err)
	}
	if e.prepared != 0 {
		t.Fatal("stale command prepared external effects")
	}
}

func TestConflictingRequestDoesNotPrepareExternalEffects(t *testing.T) {
	for _, mutation := range []string{"task", "command", "reason", "revision"} {
		t.Run(mutation, func(t *testing.T) {
			s, effect, request := fixture(t)
			engine := taskworkflow.New(s, effect)
			effect.stopErr = errors.New("shutdown uncertain")
			task, err := engine.Run(t.Context(), request)
			if err == nil || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
				t.Fatalf("setup: %+v %v", task, err)
			}
			originalOperation := task.Operation.ID
			switch mutation {
			case "task":
				now := time.Now().UTC()
				rec, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "task", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex, CreatedAt: now, UpdatedAt: now})
				if err != nil {
					t.Fatal(err)
				}
				request.TaskID = rec.ID
				request.Command = domain.TaskStopAndArchive // preparation could cancel this other task's provisioning
			case "command":
				request.Command = domain.TaskStopAndArchive
			case "reason":
				request.Reason = "different"
			case "revision":
				request.ExpectedRevision++
			}
			prepared, stopped := effect.prepared, effect.stopped
			effect.prepareErr = errors.New("must not prepare conflicting request")
			if _, err := engine.Run(t.Context(), request); !errors.Is(err, domain.ErrTaskRequestConflict) {
				t.Fatalf("conflict: %v", err)
			}
			if effect.prepared != prepared || effect.stopped != stopped {
				t.Fatalf("conflict performed effects: %+v", effect)
			}
			op, _, err := s.GetTaskOperation(t.Context(), originalOperation)
			if err != nil || op.Phase != domain.TaskOperationRecovery {
				t.Fatalf("original operation: %+v %v", op, err)
			}
		})
	}
}

func TestExplicitArchiveSuppressesOutboundCheckpointCallback(t *testing.T) {
	for _, timing := range []string{"unfinished", "failure during stop", "failure after reopen"} {
		t.Run(timing, func(t *testing.T) {
			s, effect, req := fixture(t)
			now := time.Now().UTC()
			other, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "task", Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			work, _, err := s.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "outbound-checkpoint", CallerSessionID: req.TaskID, TargetSessionID: other.ID, Operation: "send", RequestHash: "checkpoint-hash", PayloadJSON: `{"pauseId":"checkpoint","pauseStage":"instruction"}`, WakeState: "unavailable", CreatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			engine := taskworkflow.New(s, effect)
			run := func(command domain.TaskCommand, requestID string) domain.TaskWorkflow {
				t.Helper()
				task, _, err := s.GetTaskWorkflow(t.Context(), req.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				req.Command, req.RequestID, req.ExpectedRevision = command, requestID, task.Revision
				task, err = engine.Run(t.Context(), req)
				if err != nil || task.Operation != nil {
					t.Fatalf("%s: %+v %v", command, task, err)
				}
				return task
			}
			if timing == "failure during stop" {
				effect.afterStop = func() {
					if err := s.FinishCoordinationWork(t.Context(), work.ID, "failed", "", "delivery failed", now); err != nil {
						t.Fatal(err)
					}
				}
			}
			task := run(domain.TaskStopAndArchive, "archive-checkpoint-caller")
			if task.Lifecycle != domain.TaskArchived {
				t.Fatalf("archive: %+v", task)
			}
			assertSuppressed := func() domain.CoordinationWork {
				t.Helper()
				w, found, err := s.GetCoordinationWork(t.Context(), work.ID)
				if err != nil || !found || w.WakeState != "unavailable" || w.WakeError != "Task stopped" {
					t.Fatalf("callback: %+v %v", w, err)
				}
				return w
			}
			w := assertSuppressed()
			if timing != "failure during stop" && (w.Phase != "pending" || w.CompletedAt != nil) {
				t.Fatalf("archive cancelled another task's delivery: %+v", w)
			}
			otherTask, _, err := s.GetTaskWorkflow(t.Context(), other.ID)
			if err != nil || otherTask.Lifecycle != domain.TaskOpen || otherTask.Operation != nil {
				t.Fatalf("target mutated: %+v %v", otherTask, err)
			}
			if timing == "failure after reopen" {
				run(domain.TaskRestore, "restore-checkpoint-caller")
				run(domain.TaskReopen, "reopen-checkpoint-caller")
			}
			outcome := "failed"
			if timing == "unfinished" {
				outcome = "delivery_unknown"
			}
			if err := s.FinishCoordinationWork(t.Context(), work.ID, outcome, "late outcome", "late delivery failure", now); err != nil {
				t.Fatal(err)
			}
			w = assertSuppressed()
			if w.Phase != "finished" || (timing != "failure during stop" && w.Outcome != outcome) {
				t.Fatalf("lost target outcome: %+v", w)
			}
			// A stale dispatcher cannot undo suppression either, even after reopen.
			if err := s.SetCoordinationWakeState(t.Context(), work.ID, "pending", "late retry", now); err != nil {
				t.Fatal(err)
			}
			assertSuppressed()
			if timing == "failure after reopen" {
				began, err := s.BeginCoordinationWake(t.Context(), work.ID, now)
				if err != nil || began {
					t.Fatalf("suppressed callback dispatched: %v %v", began, err)
				}
			}
		})
	}
}

func TestHoldStopsTaskAndReleasePreservesUnfinishedHistory(t *testing.T) {
	s, effect, request := fixture(t)
	engine := taskworkflow.New(s, effect)
	request.Command = domain.TaskHold
	request.Reason = ""
	held, err := engine.Run(t.Context(), request)
	if err != nil || held.Lifecycle != domain.TaskOnHold || held.Operation != nil || held.CompletedAt != nil {
		t.Fatalf("hold: %+v %v", held, err)
	}
	rec, found, err := s.GetSession(t.Context(), request.TaskID)
	if err != nil || !found || rec.IsTerminated || !rec.ExecutionBlocked() || rec.Activity.State != domain.ActivityExited {
		t.Fatalf("held execution: %+v %v", rec, err)
	}
	child := rec
	child.ID = ""
	child.TaskParentID = rec.ID
	if _, err := s.CreateSession(t.Context(), child); !errors.Is(err, domain.ErrTaskExecutionClosed) {
		t.Fatalf("held execution mutation: %v", err)
	}
	if _, err := engine.Run(t.Context(), request); err != nil || effect.stopped != 1 {
		t.Fatalf("hold retry repeated effects: %d %v", effect.stopped, err)
	}
	request.RequestID = "release"
	request.Command = domain.TaskReleaseHold
	request.ExpectedRevision = held.Revision
	released, err := engine.Run(t.Context(), request)
	if err != nil || released.Lifecycle != domain.TaskOpen || released.Epoch != held.Epoch || released.CompletedAt != nil || effect.stopped != 1 {
		t.Fatalf("release: %+v %v", released, err)
	}
	rec, _, err = s.GetSession(t.Context(), request.TaskID)
	if err != nil || rec.IsTerminated || rec.ExecutionBlocked() || rec.Activity.State != domain.ActivityExited {
		t.Fatalf("release must not launch execution: %+v %v", rec, err)
	}
}

func TestHoldUnknownStopRemainsRecoverable(t *testing.T) {
	s, effect, request := fixture(t)
	request.Command = domain.TaskHold
	effect.stopErr = errors.New("runtime outcome unknown")
	engine := taskworkflow.New(s, effect)
	task, err := engine.Run(t.Context(), request)
	if err == nil || task.Lifecycle != domain.TaskOpen || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("uncertain hold: %+v %v", task, err)
	}
	effect.stopErr = nil
	recovered, err := taskworkflow.New(s, effect).Resume(t.Context(), task.Operation.ID)
	if err != nil || recovered.Lifecycle != domain.TaskOnHold || recovered.Operation != nil {
		t.Fatalf("hold recovery: %+v %v", recovered, err)
	}
}

func TestGroupBudgetBreachDuringCompletion(t *testing.T) {
	ctx := t.Context()
	s, effect, req := fixture(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	g, err := s.CreateTaskGroup(ctx, "task", "Feature", "feature")
	check(err)
	ref := domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
	check(s.SetTaskGroup(ctx, "task", req.TaskID, 0, ref))
	now := time.Now()
	peer, err := s.CreateSession(ctx, domain.SessionRecord{ProjectID: "task", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now, InitialTaskGroup: &domain.TaskGroupLaunch{Group: ref}})
	check(err)
	conv, err := s.CreateConversation(ctx, "sibling", domain.ConversationScopeSession, "task", peer.ID, now)
	check(err)
	limit := int64(1)
	check(s.SetTaskGroupLimit(ctx, "task", ref, &limit))
	effect.afterStop = func() {
		amount := 1.0
		check(s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: "late", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(peer.ID), Harness: domain.HarnessCodex, ControllerGeneration: "gen", SampledAt: now, CostReported: true, Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"}}))
	}
	task, err := taskworkflow.New(s, effect).Run(ctx, req)
	if !errors.Is(err, domain.ErrTaskCostLimitReached) || task.Lifecycle != domain.TaskOpen || task.Operation != nil {
		t.Fatalf("completion retained ownership: %+v %v", task.Operation, err)
	}
	for _, id := range []domain.SessionID{req.TaskID, peer.ID} {
		b, err := s.ShutdownBudget(ctx, id)
		check(err)
		if b.GroupStopID == "" {
			t.Fatal("lost budget stop", id)
		}
		check(s.ConfirmTaskCostStop(ctx, b))
	}
	costs, err := s.TaskGroupCosts(ctx, "task", g.ID)
	check(err)
	ref.Revision = costs[0].Revision
	check(s.SetTaskGroupLimit(ctx, "task", ref, nil))
	costs, err = s.TaskGroupCosts(ctx, "task", g.ID)
	check(err)
	ref.Revision = costs[0].Revision
	check(s.ResumeTaskGroup(ctx, "task", ref))
	for _, id := range []domain.SessionID{req.TaskID, peer.ID} {
		r, ok, err := s.GetSession(ctx, id)
		if err != nil || !ok || r.ExecutionBlocked() {
			t.Fatal("blocked after recovery", id, err)
		}
	}
}
