package coordination

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type testTurns struct {
	*sqlite.Store
	mu        sync.Mutex
	turns     map[string]domain.ConversationTurn
	overrides map[domain.SessionID]domain.SessionRecord
}

func (s *testTurns) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	s.mu.Lock()
	r, ok := s.overrides[id]
	s.mu.Unlock()
	if ok {
		return r, true, nil
	}
	return s.Store.GetSession(ctx, id)
}

func (s *testTurns) CoordinationChatTurn(_ context.Context, id domain.SessionID, key string) (domain.ConversationTurn, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.turns[string(id)+":"+key]
	return t, "Final review response", ok, nil
}

func (s *testTurns) CoordinationChatTurnByID(_ context.Context, id domain.SessionID, turnID string) (domain.ConversationTurn, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, t := range s.turns {
		if strings.HasPrefix(key, string(id)+":") && t.ID == turnID {
			return t, "Final review response", true, nil
		}
	}
	return domain.ConversationTurn{}, "", false, nil
}

type deliveredMessage struct {
	target    domain.SessionID
	key, text string
}
type testMessenger struct {
	st             *testTurns
	mu             sync.Mutex
	deliveries     []deliveredMessage
	seen           map[string]bool
	fast           bool
	workErr        error
	wakeErr        error
	steerErr       error
	recoveredSteer bool
}

func (m *testMessenger) Submit(ctx context.Context, target domain.SessionID, text, key string, _ domain.SessionID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.seen[key] {
		m.seen[key] = true
		m.deliveries = append(m.deliveries, deliveredMessage{target, key, text})
	}
	if id, work := domain.CoordinationWorkID(key); work {
		if _, found, err := m.st.GetCoordinationWork(ctx, id); err != nil || !found {
			return errors.New("work reached provider before callback was registered")
		}
		if m.workErr != nil {
			return m.workErr
		}
		state := domain.TurnStateRunning
		if m.fast {
			state = domain.TurnStateCompleted
		}
		m.st.mu.Lock()
		if _, exists := m.st.turns[string(target)+":"+key]; !exists {
			m.st.turns[string(target)+":"+key] = domain.ConversationTurn{ID: "turn-" + id, State: state}
		}
		m.st.mu.Unlock()
		return nil
	}
	err := m.wakeErr
	m.wakeErr = nil
	return err
}

func (m *testMessenger) Steer(ctx context.Context, target domain.SessionID, text, key string, caller domain.SessionID, recoverOnly bool) (string, error) {
	m.recoveredSteer = recoverOnly
	if m.steerErr != nil {
		return "", m.steerErr
	}
	if err := m.Submit(ctx, target, text, key, caller); err != nil {
		return "", err
	}
	id, _ := domain.CoordinationWorkID(key)
	return "turn-" + id, nil
}

type testSpawner struct {
	st    *testTurns
	calls int
	cfg   ports.SpawnConfig
}

func (p *testSpawner) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	p.calls++
	p.cfg = cfg
	if cfg.Prompt != "" {
		return domain.Session{}, 0, 0, errors.New("spawn dispatched prompt outside tracked delivery")
	}
	rec, err := p.st.CreateSession(ctx, domain.SessionRecord{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessFake,
		Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: time.Now()},
		Metadata: domain.SessionMetadata{WorkspacePath: "/fixture/child"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	return domain.Session{SessionRecord: rec}, 0, 1, err
}

func coordinationFixture(t *testing.T) (*Service, *testTurns, *testMessenger, domain.SessionID, domain.SessionID) {
	t.Helper()
	db := sqlitetest.MustOpen(t)
	if err := db.UpsertProject(t.Context(), domain.ProjectRecord{ID: "coord", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	create := func() domain.SessionID {
		rec, err := db.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessFake,
			Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: time.Now()},
			Metadata: domain.SessionMetadata{WorkspacePath: "/fixture/shared"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		return rec.ID
	}
	caller, target := create(), create()
	st := &testTurns{Store: db, turns: make(map[string]domain.ConversationTurn), overrides: make(map[domain.SessionID]domain.SessionRecord)}
	messenger := &testMessenger{st: st, seen: make(map[string]bool)}
	svc := New(Deps{Store: st, Spawner: &testSpawner{st: st}, Messenger: messenger})
	return svc, st, messenger, caller, target
}

func sendRequest(caller, target domain.SessionID) Input {
	return Input{RequestID: "review-1", CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "send", TargetSessionID: target, Message: "Review cancellation only"}
}

func TestCoordinationRequiresExplicitNotificationBeforeAnyWork(t *testing.T) {
	svc := New(Deps{})
	_, err := svc.Submit(t.Context(), Input{})
	var apiError *apierr.Error
	if !errors.As(err, &apiError) || apiError.Code != "NOTIFICATION_POLICY_REQUIRED" {
		t.Fatalf("missing policy = %v", err)
	}
}

func TestCoordinationFastCompletionIsDurableBeforeNotification(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil || w.Phase != "finished" || w.Outcome != "completed" || w.WakeState != "pending" {
		t.Fatalf("fast work: %+v %v", w, err)
	}
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "accepted" || len(msg.deliveries) != 2 || msg.deliveries[1].target != caller ||
		!strings.Contains(msg.deliveries[1].text, "Final review response") || !strings.Contains(msg.deliveries[1].text, "not completion of the wider task") {
		t.Fatalf("lost or misleading wakeup: %+v %+v", w, msg.deliveries)
	}
}

func TestCoordinationExactRetriesDoNotRepeatWorkOrWake(t *testing.T) {
	svc, _, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	input := sendRequest(caller, target)
	for i := 0; i < 3; i++ {
		if _, err := svc.Submit(t.Context(), input); err != nil {
			t.Fatal(err)
		}
		if err := svc.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(msg.deliveries) != 2 {
		t.Fatalf("duplicate work/wake: %+v", msg.deliveries)
	}
	input.Message = "Different work"
	_, err := svc.Submit(t.Context(), input)
	var apiError *apierr.Error
	if !errors.As(err, &apiError) || apiError.Code != "WORK_REQUEST_ID_CONFLICT" {
		t.Fatalf("conflicting retry = %v", err)
	}
}

func TestCoordinationPendingCallerFenceDoesNotLoseCompletedWork(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ := st.GetSession(t.Context(), caller)
	rec.IsTerminated = true
	st.overrides[caller] = rec
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "pending" || len(msg.deliveries) != 1 {
		t.Fatalf("archived caller was woken: %+v", w)
	}
	rec.IsTerminated = false
	rec.Activity.State = domain.ActivityExited
	st.overrides[caller] = rec
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 1 {
		t.Fatal("explicitly stopped caller was automatically resumed")
	}
	rec.Activity.State = domain.ActivityIdle
	st.overrides[caller] = rec
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "accepted" || len(msg.deliveries) != 2 {
		t.Fatalf("receipt lost after caller restored: %+v", w)
	}
}

func TestCoordinationRestartRetriesChatWakeWithSameIdentity(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil {
		t.Fatal(err)
	}
	msg.wakeErr = ErrDeliveryUncertain
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc = New(svc.d)
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "accepted" || len(msg.deliveries) != 2 {
		t.Fatalf("wake replay duplicated logical message: %+v %+v", w, msg.deliveries)
	}
}

func TestCoordinationSpawnRegistersBeforeStartingAndUsesTrackedPrompt(t *testing.T) {
	svc, _, msg, caller, _ := coordinationFixture(t)
	msg.fast = true
	input := Input{RequestID: "spawn-1", CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn",
		Spawn: &SpawnSpec{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessFake, Prompt: "Implement this small change", DisplayName: "Implementation"}}
	w, err := svc.Submit(t.Context(), input)
	spawner := svc.d.Spawner.(*testSpawner)
	if err != nil || w.TargetSessionID == "" || w.Outcome != "completed" || spawner.calls != 1 ||
		spawner.cfg.ClientRequestID != domain.CoordinationWorkDeliveryID(input.RequestID) || spawner.cfg.ParentSessionID != caller {
		t.Fatalf("spawn was not correlated: %+v calls=%d err=%v", w, spawner.calls, err)
	}
	if _, err := svc.Submit(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	if spawner.calls != 1 {
		t.Fatal("retry created another child")
	}
}

func TestCoordinationProviderFailureWakesCallerWithoutChildReport(t *testing.T) {
	svc, _, msg, caller, target := coordinationFixture(t)
	msg.workErr = errors.New("Provider refused model")
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil || w.Outcome != "failed" {
		t.Fatalf("failed dispatch: %+v %v", w, err)
	}
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 2 || !strings.Contains(msg.deliveries[1].text, "Provider refused model") {
		t.Fatalf("failure report missing: %+v", msg.deliveries)
	}
}

func TestCoordinationRestartDoesNotResendUncertainTerminalInput(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	input := sendRequest(caller, target)
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: input.RequestID, CallerSessionID: caller, TargetSessionID: target,
		Operation: "send", RequestHash: "fixture", PayloadJSON: string(payload), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginCoordinationDispatch(t.Context(), w.ID, domain.SessionModeTUI, "launch-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := st.GetSession(t.Context(), target)
	rec.Mode = domain.SessionModeTUI
	rec.Metadata.RuntimeLaunchID = "launch-1"
	st.overrides[target] = rec
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.Outcome != "delivery_unknown" || len(msg.deliveries) != 0 {
		t.Fatalf("uncertain input was resent: %+v %+v", w, msg.deliveries)
	}
}

func TestCoordinationCallerLockCancelsUndispatchedWorkWithoutReplayingOnUnlock(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	input := sendRequest(caller, target)
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: input.RequestID, CallerSessionID: caller, TargetSessionID: target,
		Operation: "send", RequestHash: "fixture", PayloadJSON: string(payload), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ := st.GetSession(t.Context(), caller)
	rec.TaskAgentLocked = true
	st.overrides[caller] = rec
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.Outcome != "cancelled" || len(msg.deliveries) != 0 {
		t.Fatalf("locked caller dispatched work: %+v", w)
	}
	rec.TaskAgentLocked = false
	st.overrides[caller] = rec
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 1 || msg.deliveries[0].target != caller {
		t.Fatalf("unlock replayed child work: %+v", msg.deliveries)
	}
}

func TestCoordinationWakeAcceptanceSurvivesCallerChangingToStoppedTerminal(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginCoordinationWake(t.Context(), w.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The Chat queue accepted before the daemon recorded outbox acknowledgement.
	st.turns[string(caller)+":"+domain.CoordinationWakeDeliveryID(w.ID)] = domain.ConversationTurn{ID: "queued-wake", State: domain.TurnStateQueued}
	rec, _, _ := st.GetSession(t.Context(), caller)
	rec.Mode, rec.Activity.State = domain.SessionModeTUI, domain.ActivityExited
	st.overrides[caller] = rec
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "accepted" || len(msg.deliveries) != 1 {
		t.Fatalf("already queued wake was treated as another Terminal write: %+v %+v", w, msg.deliveries)
	}
}

func TestCoordinationUncertainSteerRecoversWithoutResendingGuidance(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	input := sendRequest(caller, target)
	input.Operation = "steer"
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: input.RequestID, CallerSessionID: caller, TargetSessionID: target,
		Operation: "steer", RequestHash: "fixture", PayloadJSON: string(payload), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginCoordinationDispatch(t.Context(), w.ID, domain.SessionModeChat, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	msg.steerErr = ErrDeliveryUncertain
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if !msg.recoveredSteer || w.Outcome != "delivery_unknown" || len(msg.deliveries) != 0 {
		t.Fatalf("uncertain steer resent or lost: %+v recovered=%v", w, msg.recoveredSteer)
	}
}
