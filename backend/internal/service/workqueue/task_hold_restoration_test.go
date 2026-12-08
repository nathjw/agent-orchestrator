package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type restorationReadHook struct {
	*sqlite.Store
	afterRead func()
}

func (s *restorationReadHook) GetWorkQueueItem(ctx context.Context, id string) (domain.WorkQueueItem, bool, error) {
	item, found, err := s.Store.GetWorkQueueItem(ctx, id)
	if s.afterRead != nil {
		hook := s.afterRead
		s.afterRead = nil
		hook()
	}
	return item, found, err
}

type restorationOrchestratorHook struct {
	*followupSessions
	duringOrchestrator func()
	beforeResume       func()
	manager            *sessionmanager.Manager
}

func (s *restorationOrchestratorHook) SpawnOrchestrator(ctx context.Context, project domain.ProjectID, force bool, mode domain.SessionMode, permissions domain.PermissionMode) (domain.Session, error) {
	if s.duringOrchestrator != nil {
		hook := s.duringOrchestrator
		s.duringOrchestrator = nil
		hook()
	}
	return s.followupSessions.SpawnOrchestrator(ctx, project, force, mode, permissions)
}

func (s *restorationOrchestratorHook) ResumeAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	if s.beforeResume != nil {
		hook := s.beforeResume
		s.beforeResume = nil
		hook()
		result, err := s.manager.ResumeAgentWithMode(ctx, id)
		if err == nil {
			s.resumed = append(s.resumed, id)
		}
		return sessionsvc.ResumeAgentOutcome{Session: domain.Session{SessionRecord: result.Session}}, err
	}
	return s.followupSessions.ResumeAgent(ctx, id)
}

func TestQueueRestorationRejectsConcurrentHoldRelease(t *testing.T) {
	for _, point := range []string{"initial_read", "orchestrator", "controller_admission"} {
		t.Run(point, func(t *testing.T) {
			s, st, rt, sessions, item, next := heldQueueFixture(t)
			acceptHeldQueueTerminalRoot(t, st, item)
			rt.real.Coordination = coordination.New(coordination.Deps{Store: st})
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			snapshot, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
			if err != nil || !found || !snapshot.Stopped || len(snapshot.Agents) != 1 || len(snapshot.Active) != 1 {
				t.Fatalf("pause=%+v found=%v err=%v", snapshot, found, err)
			}
			start(t, s)
			item = read(t, s, item.ID)
			called := false
			holdRelease := func() {
				called = true
				queueTaskCommand(t, st, item.LeadSessionID, domain.TaskHold)
				queueTaskCommand(t, st, item.LeadSessionID, domain.TaskReleaseHold)
			}
			switch point {
			case "initial_read":
				rt.real.Store = &restorationReadHook{Store: st, afterRead: holdRelease}
			case "controller_admission":
				rt.real.Sessions = &restorationOrchestratorHook{followupSessions: sessions, beforeResume: holdRelease, manager: sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: t.TempDir()})}
			default:
				rt.real.Sessions = &restorationOrchestratorHook{followupSessions: sessions, duringOrchestrator: holdRelease}
			}
			err = rt.real.Resume(t.Context(), item, view(t, s).Queue.Generation)
			if err != nil && !errors.Is(err, domain.ErrWorkQueueConflict) {
				t.Fatal(err)
			}
			if !called || len(sessions.resumed) != 0 {
				t.Fatalf("stale restoration restarted controllers: called=%v resumed=%v", called, sessions.resumed)
			}
			requests, err := st.ListWorkQueueOwnedRequests(t.Context(), item.ID)
			if err != nil || len(requests) != 1 || requests[0].Outcome != "interrupted" {
				t.Fatalf("stale restoration created input: %+v %v", requests, err)
			}
			// A fresh reconciliation consumes the superseded pause without execution
			// or a runtime-failure budget, while keeping the original lane assignment.
			sweep(t, s, 4)
			current := read(t, s, item.ID)
			if current.Phase != "running" || current.RuntimeFailures != 0 || current.Error != "" || len(sessions.resumed) != 0 || read(t, s, next.ID).State != "pending" {
				t.Fatalf("restoration did not settle quietly: %+v resumed=%v", current, sessions.resumed)
			}
		})
	}
}

func TestStaleQueueRestorationCannotWriteAfterHold(t *testing.T) {
	for _, failed := range []bool{false, true} {
		for _, effect := range []string{"pause_resume", "clear_pause", "input", "continuation"} {
			name := effect
			if failed {
				name += "/failed_hold"
			}
			t.Run(name, func(t *testing.T) {
				s, st, rt, _, item, _ := heldQueueFixture(t)
				acceptHeldQueueTerminalRoot(t, st, item)
				coord := coordination.New(coordination.Deps{Store: st})
				rt.real.Coordination = coord
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 3)
				start(t, s)
				item = read(t, s, item.ID)
				ctx, err := st.WorkQueueRestorationContext(t.Context(), item)
				if err != nil {
					t.Fatal(err)
				}
				pause, _, err := st.GetWorkQueuePause(t.Context(), item.ID)
				if err != nil {
					t.Fatal(err)
				}
				if failed {
					task, _, err := st.GetTaskWorkflow(t.Context(), item.LeadSessionID)
					if err != nil {
						t.Fatal(err)
					}
					holdCtx, cancel := context.WithCancel(t.Context())
					defer cancel()
					engine := taskworkflow.New(cancelledHoldStore{Store: st, cancelAt: domain.TaskOperationStopping, cancel: cancel}, queueHoldEffects{store: st})
					_, err = engine.Run(holdCtx, taskworkflow.Request{TaskID: item.LeadSessionID, RequestID: "failed-restoration-hold", Command: domain.TaskHold, ExpectedRevision: task.Revision})
					if !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				} else {
					queueTaskCommand(t, st, item.LeadSessionID, domain.TaskHold)
					queueTaskCommand(t, st, item.LeadSessionID, domain.TaskReleaseHold)
				}
				switch effect {
				case "pause_resume":
					err = st.MarkWorkQueuePauseResuming(ctx, item.ID, pause.Generation)
				case "clear_pause":
					err = st.ClearWorkQueuePause(ctx, item.ID)
				case "input":
					_, err = coord.TrackQueueInput(ctx, "stale-restore-input", item.LeadSessionID, "continue old work")
				case "continuation":
					_, err = st.ReserveWorkQueueContinuation(ctx, domain.WorkQueueLeadRequestID(item.ID), item.ID, view(t, s).Queue.Generation, domain.CoordinationWork{ID: "stale-restore-input", CallerSessionID: item.OrchestratorID, TargetSessionID: item.LeadSessionID, Operation: "send", RequestHash: "stale-restore-input", PayloadJSON: "{}", CreatedAt: time.Now()})
				}
				if !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatalf("stale %s admitted: %v", effect, err)
				}
				if _, found, err := st.GetCoordinationWork(t.Context(), "stale-restore-input"); err != nil || found {
					t.Fatal("stale input created", found, err)
				}
				saved, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
				if err != nil || !found || !saved.Stopped {
					t.Fatal("stale write removed pause fence", saved, found, err)
				}
			})
		}
	}
}
