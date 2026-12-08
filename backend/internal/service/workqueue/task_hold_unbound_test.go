package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type unboundHoldSpawner struct {
	store  *sqlite.Store
	spawns int
}

func (d *unboundHoldSpawner) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	d.spawns++
	if cfg.Prompt != "" || cfg.CoordinationPrompt != "" || cfg.CoordinationRequestID != "" {
		return domain.Session{}, 0, 0, errors.New("queue prompt was not deferred")
	}
	now := time.Now()
	rec, err := d.store.CreateSession(ctx, domain.SessionRecord{ProjectID: cfg.ProjectID, Kind: domain.KindWorker,
		Mode: cfg.RequestedMode, Harness: domain.HarnessCodex, ClientRequestID: cfg.ClientRequestID,
		ClientRequestHash: cfg.ClientRequestHash, ClientRequestCommitted: true,
		Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	return domain.Session{SessionRecord: rec, StatusReadiness: "ready"}, 0, 0, err
}

type holdBeforeBindingStore struct {
	*sqlite.Store
	beforeBind func(string, domain.SessionID)
}

func (s *holdBeforeBindingStore) SetCoordinationTarget(ctx context.Context, id string, target domain.SessionID, mode domain.SessionMode, now time.Time) (bool, error) {
	if s.beforeBind != nil {
		hook := s.beforeBind
		s.beforeBind = nil
		hook(id, target)
	}
	return s.Store.SetCoordinationTarget(ctx, id, target, mode, now)
}

func TestHoldBetweenSpawnAndBindingReleasesStartupSlot(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(mode), func(t *testing.T) {
			s, st, fake := fixture(t)
			lane := view(t, s).Lanes[0].ID
			i := add(t, s, "unbound-hold", lane)
			next := add(t, s, "same-lane", lane)
			start(t, s)
			sweep(t, s, 6)
			i = read(t, s, i.ID)
			i.Phase, i.DispatchAccepted, i.LeadSessionID = "starting", false, ""
			now := time.Now()
			caller, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			i.OrchestratorID = caller.ID
			i.Settings.Mode = mode
			if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
				t.Fatal(err)
			}
			parallelLane, err := s.AddLane(t.Context(), "p", "Independent")
			if err != nil {
				t.Fatal(err)
			}
			parallel := add(t, s, "independent", parallelLane.ID)
			sessions := &followupSessions{store: st, caller: i.OrchestratorID}
			rt := &heldQueueRuntime{followupRuntime: &followupRuntime{fakeRuntime: fake, real: SessionRuntime{Store: st, Sessions: sessions}}}
			s.d.Runtime = rt
			driver := &unboundHoldSpawner{store: st}
			hookStore := &holdBeforeBindingStore{Store: st}
			var held domain.SessionID
			hookStore.beforeBind = func(id string, target domain.SessionID) {
				root, _, err := st.GetCoordinationWork(t.Context(), id)
				if err != nil || root.Phase != "pending" || root.TargetSessionID != "" || driver.spawns != 1 {
					t.Fatalf("not in post-spawn/pre-bind window: %+v %v", root, err)
				}
				held = target
				sessions.lead = target
				queueTaskCommand(t, st, target, domain.TaskHold)
			}
			coord := coordination.New(coordination.Deps{Store: hookStore, Spawner: driver, HoldWork: s.HoldWork})
			rt.real.Coordination = coord
			// The stale binding attempt can be refused by the hold execution fence;
			// its durable request must already be terminal when Process returns.
			_, err = rt.real.Launch(t.Context(), i)
			if err != nil && !errors.Is(err, domain.ErrTaskExecutionClosed) {
				t.Fatal(err)
			}
			sweep(t, s, 6)
			current := read(t, s, i.ID)
			other := read(t, s, parallel.ID)
			if held == "" || current.Phase != "running" || current.LeadSessionID != held || current.Error != "" || current.RuntimeFailures != 0 || other.Phase != "running" || read(t, s, next.ID).State != "pending" {
				t.Fatalf("held startup blocked lanes: held=%s first=%+v other=%+v", held, current, other)
			}
			task, _, err := st.GetTaskWorkflow(t.Context(), held)
			if err != nil || task.Lifecycle != domain.TaskOnHold {
				t.Fatal("task lost hold", task, err)
			}
			root, _, err := st.GetCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID))
			if err != nil || root.Phase != "finished" || root.Outcome != "interrupted" || root.TargetSessionID != held || root.TargetMode != mode || root.MessageMetadata == nil || root.MessageMetadata.Recipient == nil || root.MessageMetadata.Recipient.SessionID != held {
				t.Fatalf("unbound input not settled with recipient: %+v %v", root, err)
			}
			// Acknowledge the separate completion notification; inspect input replay only.
			if err := st.SetCoordinationWakeState(t.Context(), root.ID, "accepted", "", time.Now()); err != nil {
				t.Fatal(err)
			}
			queueTaskCommand(t, st, held, domain.TaskReleaseHold)
			if err := coord.Process(t.Context(), root.ID); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
			if err != nil || len(requests) != 1 || requests[0].Outcome != "interrupted" || driver.spawns != 1 || len(sessions.resumed) != 0 || read(t, s, i.ID).Phase != "running" {
				t.Fatalf("release replayed startup: %+v spawns=%d resumed=%v err=%v", requests, driver.spawns, sessions.resumed, err)
			}
		})
	}
}
