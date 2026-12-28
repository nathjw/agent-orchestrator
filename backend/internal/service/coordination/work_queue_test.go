package coordination

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type noSelfLease struct{ t *testing.T }

func (g noSelfLease) AcquireSessionInput(domain.SessionID) (func(), bool) {
	g.t.Fatal("internal self input tried to hold its own caller lease")
	return func() {}, false
}
func TestQueueStartupTracksOneTurnWithoutSelfCallback(t *testing.T) {
	svc, st, msg, caller, _ := coordinationFixture(t)
	svc.d.InputGate = noSelfLease{t}
	for range 2 {
		w, err := svc.TrackQueueInput(t.Context(), "queue-start", caller, "Run the saved launch once")
		if err != nil || w.WakeState != "unavailable" {
			t.Fatal(w, err)
		}
	}
	for range 3 {
		if err := svc.Process(t.Context(), "queue-start"); err != nil {
			t.Fatal(err)
		}
	}
	if len(msg.deliveries) != 1 {
		t.Fatal("startup duplicated", msg.deliveries)
	}
	st.mu.Lock()
	st.turns[string(caller)+":work:queue-start"] = domain.ConversationTurn{ID: "startup-turn", State: domain.TurnStateCompleted}
	st.mu.Unlock()
	for range 3 {
		if err := svc.Process(t.Context(), "queue-start"); err != nil {
			t.Fatal(err)
		}
	}
	if len(msg.deliveries) != 1 {
		t.Fatal("startup woke itself")
	}
}
func TestQueuePausedTurnWaitsForItsDurableContinuation(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	held := false
	svc.d.HoldWork = func(context.Context, domain.CoordinationWork) (bool, error) { return held, nil }
	w, err := svc.Submit(t.Context(), Input{RequestID: "queue-original", CallerSessionID: caller, TargetSessionID: target, Operation: "send", Message: "Implement the assignment", NotificationPolicy: "on-completion"})
	if err != nil {
		t.Fatal(err)
	}
	held = true
	st.mu.Lock()
	st.turns[string(target)+":work:"+w.ID] = domain.ConversationTurn{ID: w.TargetTurnID, State: domain.TurnStateInterrupted}
	st.mu.Unlock()
	if err = svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	current, _, _ := st.GetCoordinationWork(t.Context(), w.ID)
	if current.Phase != "running" {
		t.Fatal("reported pause as completion")
	}
	// Continuations require a queue FK; seed its ordinary saved item.
	p, _, err := st.GetSession(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.EnsureWorkQueue(t.Context(), p.ProjectID, "queue-lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	settings := domain.WorkQueueSettings{Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat}
	if _, err = st.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: "queue-item", ProjectID: p.ProjectID, LaneID: "queue-lane", CreationHash: "hash", Prompt: "Implement", Settings: settings, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = svc.ContinueQueueWork(t.Context(), "queue-item", 3, current); err != nil {
			t.Fatal(err)
		}
	}
	replacement, found, err := st.WorkQueueContinuation(t.Context(), w.ID)
	if err != nil || !found {
		t.Fatal(replacement, found, err)
	}
	held = false
	if err = svc.Process(t.Context(), replacement); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	turn := st.turns[string(target)+":work:"+replacement]
	turn.State = domain.TurnStateCompleted
	st.turns[string(target)+":work:"+replacement] = turn
	st.mu.Unlock()
	for _, id := range []string{replacement, w.ID, w.ID, replacement} {
		if err = svc.Process(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	current, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if current.Outcome != "completed" || current.TargetTurnID != turn.ID || current.WakeState != "accepted" {
		t.Fatal("wrong original result", current)
	}
	if len(msg.deliveries) != 3 {
		t.Fatal("expected original input, continuation, one callback", msg.deliveries)
	}
}

func TestQueueStartupWaitsForAsynchronousOrchestratorProvisioning(t *testing.T) {
	svc, st, msg, _, target := coordinationFixture(t)
	rec, _, err := st.GetSession(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	rec.ProvisionState = domain.SessionProvisionProvisioning
	st.overrides[target] = rec
	w, err := svc.TrackQueueInput(t.Context(), "queue-start-provisioning", target, "Run the exact launch")
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	saved, _, _ := st.GetCoordinationWork(t.Context(), w.ID)
	if len(msg.deliveries) != 0 || saved.Phase != "pending" {
		t.Fatal("provisioning became an unavailable controller error", saved, msg.deliveries)
	}
	rec.ProvisionState = domain.SessionProvisionReady
	st.overrides[target] = rec
	if err = svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 1 {
		t.Fatal("ready orchestrator was not given its saved startup")
	}
}

func TestImplementationProvisionBeforeAssignment(t *testing.T) {
	svc, _, msg, caller, _ := coordinationFixture(t)
	item := domain.WorkQueueItem{ID: "work", OrchestratorID: caller}
	id := domain.WorkQueueLeadRequestID(item.ID)
	input := Input{RequestID: id, CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "saved brief", DeferInitialPrompt: true, WorkflowRef: domain.ImplementationWorkflow, WorkflowItem: "work", WorkflowSnapshot: "approved", QueueGroupID: "group"}}
	w, err := svc.Provision(t.Context(), input)
	if err != nil || w.TargetSessionID == "" || w.AcceptedAt != nil || w.Phase != "pending" {
		t.Fatal(w, err)
	}
	item.LeadSessionID = w.TargetSessionID
	if err := svc.Process(t.Context(), id); err != nil || len(msg.deliveries) != 0 {
		t.Fatal("background dispatcher assigned the lead", err)
	}
	if err := svc.AssignProvisioned(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	w, err = svc.Get(t.Context(), id)
	if err != nil || w.AcceptedAt == nil || len(msg.deliveries) != 1 || msg.deliveries[0].text != "saved brief" || svc.d.Spawner.(*testSpawner).calls != 1 {
		t.Fatal(w, err, msg.deliveries)
	}
}

func TestImplementationDeferredChatReceipt(t *testing.T) {
	svc, st, msg, caller, _ := coordinationFixture(t)
	id := domain.WorkQueueLeadRequestID("work")
	w, err := svc.Provision(t.Context(), Input{RequestID: id, CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "brief", DeferInitialPrompt: true, WorkflowRef: domain.ImplementationWorkflow, WorkflowItem: "work", WorkflowSnapshot: "approved", QueueGroupID: "group"}})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := st.BeginCoordinationDispatch(t.Context(), id, domain.SessionModeChat, "", svc.d.Now()); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := svc.Process(t.Context(), id); err != nil || len(msg.deliveries) != 0 {
		t.Fatal("replayed with no receipt", err)
	}
	st.turns[string(w.TargetSessionID)+":"+domain.CoordinationWorkDeliveryID(id)] = domain.ConversationTurn{ID: "saved", State: domain.TurnStateRunning}
	if err := svc.Process(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	saved, err := svc.Get(t.Context(), id)
	if err != nil || saved.AcceptedAt == nil || saved.TargetTurnID != "saved" || len(msg.deliveries) != 0 {
		t.Fatal(err, saved.Phase, saved.TargetTurnID, msg.deliveries)
	}
}

func TestPendingQueueLeadMemories(t *testing.T) {
	for _, h := range []domain.AgentHarness{domain.HarnessClaudeCode, domain.HarnessCodex} {
		t.Run(string(h), func(t *testing.T) {
			svc, _, _, caller, _ := coordinationFixture(t)
			held := true
			svc.d.HoldWork = func(context.Context, domain.CoordinationWork) (bool, error) { return held, nil }
			input := Input{RequestID: domain.WorkQueueLeadRequestID("item"), CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn",
				Spawn: &SpawnSpec{Harness: h, Mode: domain.SessionModeChat, Prompt: "saved", WorkflowRef: domain.ImplementationWorkflow, WorkflowItem: "item", WorkflowSnapshot: "approved", QueueGroupID: "group", DeferInitialPrompt: true, UseMemories: new(true)}}
			pending, err := svc.Provision(t.Context(), input)
			if err != nil || pending.TargetSessionID != "" {
				t.Fatal("reserve pending lead", err)
			}
			held = false
			if err := svc.ProvisionLead(t.Context(), "item"); err != nil {
				t.Fatal(err)
			}
			spawner := svc.d.Spawner.(*testSpawner)
			choice := spawner.cfg.UseMemoriesOverride
			if spawner.calls != 1 || choice == nil || *choice != (h == domain.HarnessCodex) {
				t.Fatalf("wrong pending AO memory choice for %s", h)
			}
			saved, err := svc.Get(t.Context(), pending.ID)
			if err != nil || saved.PayloadJSON != pending.PayloadJSON || saved.RequestHash != pending.RequestHash {
				t.Fatal("saved request changed", err)
			}
		})
	}
}

func TestImplementationUpgradeFencesOldDispatchAndWake(t *testing.T) {
	for phase, outcome := range map[string]string{"pending": "failed", "dispatching": "delivery_unknown"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			svc, st, msg, caller, target := coordinationFixture(t)
			w, _, err := st.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: "legacy", RequestHash: "saved", PayloadJSON: `{"spawn":{"prompt":"legacy"}}`, CallerSessionID: caller, TargetSessionID: target, TargetMode: domain.SessionModeChat, Operation: "spawn", WakeState: "pending", CreatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			if phase == "dispatching" {
				if ok, err := st.BeginCoordinationDispatch(ctx, w.ID, domain.SessionModeChat, "", time.Now()); err != nil || !ok {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := svc.Process(ctx, w.ID); err != nil {
					t.Fatal(err)
				}
			}
			saved, ok, err := st.GetCoordinationWork(ctx, w.ID)
			if err != nil || !ok || saved.Phase != "finished" || saved.Outcome != outcome || saved.WakeState != "unavailable" || len(msg.deliveries) != 0 {
				t.Fatal(saved, err, msg.deliveries)
			}
		})
	}
}
