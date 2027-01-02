package coordination

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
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
	sender    domain.SessionID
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

func (m *testMessenger) Submit(ctx context.Context, target domain.SessionID, text, key string, sender domain.SessionID, metadata *domain.MessageMetadata) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.seen[key] {
		m.seen[key] = true
		m.deliveries = append(m.deliveries, deliveredMessage{target: target, key: key, text: text, sender: sender})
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
			now := time.Now()
			m.st.turns[string(target)+":"+key] = domain.ConversationTurn{ID: "turn-" + id, State: state, ProviderTurnID: "provider-" + id, StartedAt: &now}
		}
		m.st.mu.Unlock()
		return nil
	}
	err := m.wakeErr
	m.wakeErr = nil
	return err
}

func (m *testMessenger) Steer(ctx context.Context, target domain.SessionID, text, key string, caller domain.SessionID, recoverOnly bool, metadata *domain.MessageMetadata) (string, error) {
	m.recoveredSteer = recoverOnly
	if m.steerErr != nil {
		return "", m.steerErr
	}
	if err := m.Submit(ctx, target, text, key, caller, metadata); err != nil {
		return "", err
	}
	id, _ := domain.CoordinationWorkID(key)
	return "turn-" + id, nil
}

type testSpawner struct {
	onSpawn      func()
	st           *testTurns
	calls        int
	cfg          ports.SpawnConfig
	native       bool
	finishNative bool
	admitNative  bool
	nativeErr    error
}

func (p *testSpawner) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	if p.onSpawn != nil {
		p.onSpawn()
	}
	p.calls++
	p.cfg = cfg
	if cfg.Prompt != "" {
		return domain.Session{}, 0, 0, errors.New("spawn dispatched prompt outside tracked delivery")
	}
	if p.native {
		now := time.Now().UTC()
		rec, err := p.st.CreateSession(ctx, domain.SessionRecord{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessDeepSeek, Mode: domain.SessionModeTUI,
			ClientRequestID: cfg.ClientRequestID, ClientRequestHash: cfg.ClientRequestHash,
			Metadata: domain.SessionMetadata{RuntimeLaunchID: "native-launch", AgentSessionID: "native-one", AgentSessionIDLaunchID: "native-launch"},
			Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			return domain.Session{}, 0, 0, err
		}
		if err := p.st.BindCoordinationSpawn(ctx, cfg.CoordinationRequestID, rec, "native-launch", now); err != nil {
			return domain.Session{}, 0, 0, err
		}
		if p.finishNative || p.admitNative {
			signal := ports.ActivitySignal{CoordinationProtocol: 1, CoordinationID: domain.CoordinationWorkDeliveryID(cfg.CoordinationRequestID), Event: "user-prompt-submit", ProviderTurnID: "native-turn", Timestamp: now.Add(time.Millisecond)}
			if _, err := p.st.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, signal.CoordinationID, signal); err != nil {
				return domain.Session{}, 0, 0, err
			}
			rec, _, _ = p.st.GetSession(ctx, rec.ID)
			if p.finishNative {
				signal.Event = "stop"
				signal.Timestamp = now.Add(2 * time.Millisecond)
				signal.FinalAssistantMessage = "Native launch response"
				if _, err := p.st.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, "", signal); err != nil {
					return domain.Session{}, 0, 0, err
				}
			}
		}
		return domain.Session{SessionRecord: rec}, 0, 0, p.nativeErr
	}
	rec, err := p.st.CreateSession(ctx, domain.SessionRecord{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: time.Now()},
		Metadata: domain.SessionMetadata{WorkspacePath: "/fixture/child"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	return domain.Session{SessionRecord: rec}, 0, 1, err
}

func TestQueueStartupLeaseExcludesReceiptProcessing(t *testing.T) {
	svc, _, _, caller, _ := coordinationFixture(t)
	const id = "queue-startup-lease"
	wakes := map[domain.ProjectID]int{}
	svc.d.OnDispatchReleased = func(project domain.ProjectID) {
		if svc.QueueRequestInFlight(id, project) {
			t.Error("queue woke before release")
		}
		wakes[project]++
	}
	svc.d.HoldWork = func(_ context.Context, w domain.CoordinationWork) (bool, error) {
		if w.Phase == "running" && svc.QueueRequestInFlight(w.ID, "coord") {
			t.Error("receipt observation reported as an in-flight startup")
		}
		return false, nil
	}
	svc.d.Spawner.(*testSpawner).onSpawn = func() {
		// Two Stop passes for one project and one for the other endpoint.
		for _, project := range []domain.ProjectID{"coord", "coord", "other"} {
			if !svc.QueueRequestInFlight(id, project) {
				t.Error("seedless spawn did not reserve its startup lease")
			}
		}
	}
	w, err := svc.Submit(t.Context(), Input{RequestID: id, CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "work"}})
	if err != nil || w.Phase != "running" {
		t.Fatalf("launch: %+v %v", w, err)
	}
	if svc.QueueRequestInFlight(id, "coord") {
		t.Fatal("startup lease survived the spawn")
	}
	if err := svc.Process(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 2 || wakes["coord"] != 1 || wakes["other"] != 1 {
		t.Fatalf("expected one wake per blocked project and no receipt wake, got %v", wakes)
	}
}

func TestQueueStopBeforeSpawnPreventsControllerCreation(t *testing.T) {
	svc, _, _, caller, _ := coordinationFixture(t)
	checks := 0
	svc.d.HoldWork = func(context.Context, domain.CoordinationWork) (bool, error) {
		checks++
		return checks > 1, nil
	}
	_, err := svc.Submit(t.Context(), Input{RequestID: "queue-stop-before-spawn", CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "work"}})
	if err != nil {
		t.Fatal(err)
	}
	if svc.d.Spawner.(*testSpawner).calls != 0 {
		t.Fatal("spawn bypassed Stop before acquiring its startup lease")
	}
}

func TestQueueStopDuringSpawnKeepsLeadWithoutSendingItsPrompt(t *testing.T) {
	svc, _, messenger, caller, _ := coordinationFixture(t)
	const id = "queue-stop-during-spawn"
	wakes := 0
	svc.d.OnDispatchReleased = func(domain.ProjectID) { wakes++ }
	held := false
	svc.d.HoldWork = func(context.Context, domain.CoordinationWork) (bool, error) { return held, nil }
	svc.d.Spawner.(*testSpawner).onSpawn = func() {
		held = true
		if !svc.QueueRequestInFlight(id, "coord") {
			t.Error("Stop could not see the in-flight spawn")
		}
	}
	w, err := svc.Submit(t.Context(), Input{RequestID: id, CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "work"}})
	if err != nil || w.Phase != "pending" || w.TargetSessionID == "" {
		t.Fatalf("retained startup: %+v %v", w, err)
	}
	if len(messenger.deliveries) != 0 || svc.QueueRequestInFlight(id, "coord") {
		t.Fatal("paused spawn sent work or retained its startup lease")
	}
	held = false
	if err := svc.Process(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if svc.d.Spawner.(*testSpawner).calls != 1 || len(messenger.deliveries) != 1 || messenger.deliveries[0].target != w.TargetSessionID {
		t.Fatal("resume did not use the same retained lead exactly once")
	}
	if wakes != 1 {
		t.Fatalf("wanted one wake for the blocked stop and none for the unobserved resume, got %d", wakes)
	}
}

func TestCoordinationNativeLaunchCanFinishBeforeSpawnReturnsWithoutSecondPrompt(t *testing.T) {
	svc, st, msg, caller, _ := coordinationFixture(t)
	spawner := &testSpawner{st: st, native: true, finishNative: true}
	svc.d.Spawner = spawner
	w, err := svc.Submit(t.Context(), Input{RequestID: "native-start", CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Harness: domain.HarnessDeepSeek, Prompt: "Review only"}})
	if err != nil || w.Outcome != "completed" || w.ResultExcerpt != "Native launch response" || spawner.cfg.CoordinationPrompt != "Review only" {
		t.Fatal(w, err)
	}
	if len(msg.deliveries) != 0 {
		t.Fatal("native opening prompt was typed a second time", msg.deliveries)
	}
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 1 || msg.deliveries[0].target != caller {
		t.Fatal("native completion failed to wake caller", msg.deliveries)
	}
}

func TestCoordinationNativeLaunchWaitsForAdmissionAndNeverReplays(t *testing.T) {
	svc, st, msg, caller, _ := coordinationFixture(t)
	svc.d.Spawner = &testSpawner{st: st, native: true}
	w, err := svc.Submit(t.Context(), Input{RequestID: "native-start", CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Harness: domain.HarnessDeepSeek, Prompt: "Review only"}})
	if err != nil || w.Phase != "dispatching" || w.DispatchStartedAt == nil {
		t.Fatal(w, err)
	}
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.Phase != "dispatching" || len(msg.deliveries) != 0 {
		t.Fatal("native startup was replayed or prematurely declared finished", w)
	}
	deadline := w.DispatchStartedAt.Add(31 * time.Second)
	svc.d.Now = func() time.Time { return deadline }
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.Outcome != "delivery_unknown" || len(msg.deliveries) != 0 {
		t.Fatal("uncertain native startup was replayed", w)
	}
}

func TestCoordinationNativeAdmissionWinsOverStartupConfirmationFailure(t *testing.T) {
	svc, st, msg, caller, _ := coordinationFixture(t)
	svc.d.Spawner = &testSpawner{st: st, native: true, admitNative: true, nativeErr: errors.New("runtime probe could not confirm startup")}
	w, err := svc.Submit(t.Context(), Input{RequestID: "native-start", CallerSessionID: caller, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Harness: domain.HarnessDeepSeek, Prompt: "Review only"}})
	if err != nil || w.Phase != "running" || w.Outcome != "" || len(msg.deliveries) != 0 {
		t.Fatal("startup uncertainty invented a finished turn", w, err)
	}
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.Phase != "running" || w.Outcome != "" || len(msg.deliveries) != 0 {
		t.Fatal("admitted native prompt was replayed or failed", w)
	}
}

func coordinationFixture(t testing.TB) (*Service, *testTurns, *testMessenger, domain.SessionID, domain.SessionID) {
	t.Helper()
	db := sqlitetest.MustOpen(t)
	if err := db.UpsertProject(t.Context(), domain.ProjectRecord{ID: "coord", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	create := func() domain.SessionID {
		rec, err := db.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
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

func TestCoordinationRecoveredHistoryNeverInventsSuccessfulOutcome(t *testing.T) {
	svc, st, _, caller, target := coordinationFixture(t)
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	key := string(target) + ":" + domain.CoordinationWorkDeliveryID(w.ID)
	turn := st.turns[key]
	turn.State = domain.TurnStateRecovered
	st.turns[key] = turn
	st.mu.Unlock()
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.Outcome != "delivery_unknown" || !strings.Contains(w.ErrorMessage, "did not prove its outcome") {
		t.Fatal(w)
	}
}

func TestCoordinationHonorsTaskParentArchiveAndParksItsCallback(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	parent, _, _ := st.GetSession(t.Context(), caller)
	child, _, _ := st.GetSession(t.Context(), target)
	child.TaskParentID = caller
	st.overrides[target] = child
	parent.IsTerminated = true
	st.overrides[caller] = parent
	// An independent agent under this parent cannot start more work.
	if _, err := svc.Submit(t.Context(), sendRequest(target, caller)); err == nil || len(msg.deliveries) != 0 {
		t.Fatal("archived parent allowed delegation", err)
	}
	parent.IsTerminated = false
	st.overrides[caller] = parent
	msg.fast = true
	w, err := svc.Submit(t.Context(), sendRequest(target, caller))
	if err != nil {
		t.Fatal(err)
	}
	parent.IsTerminated = true
	st.overrides[caller] = parent
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "pending" || len(msg.deliveries) != 1 {
		t.Fatal("callback crossed parent archive", w)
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
		Spawn: &SpawnSpec{ProjectID: "coord", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Prompt: "Implement this small change", DisplayName: "Implementation"}}
	w, err := svc.Submit(t.Context(), input)
	spawner := svc.d.Spawner.(*testSpawner)
	if err != nil || w.TargetSessionID == "" || w.Phase != "pending" || len(msg.deliveries) != 0 || spawner.cfg.WorkflowRef != domain.ImplementationWorkflow || spawner.calls != 1 ||
		spawner.cfg.ClientRequestID != domain.CoordinationWorkDeliveryID(input.RequestID) || spawner.cfg.ParentSessionID != caller {
		t.Fatalf("spawn was not correlated: %+v calls=%d err=%v", w, spawner.calls, err)
	}
	if _, err := svc.Submit(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	if err := svc.AssignBound(t.Context(), w.ID, caller, w.TargetSessionID); err != nil {
		t.Fatal(err)
	}
	if spawner.calls != 1 || len(msg.deliveries) == 0 {
		t.Fatal("retry created another child or lost assignment")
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

func TestFailedCompletionNeverDelegatesApplicationDiagnosis(t *testing.T) {
	for _, outcome := range []string{"failed", "delivery_unknown"} {
		message := completionMessage(domain.CoordinationWork{ID: "request", TargetSessionID: "worker", Outcome: outcome, ErrorMessage: "provider crashed"})
		if !strings.Contains(message, "Do not diagnose or delegate diagnosis") || !strings.Contains(message, "human intervention") {
			t.Fatal("failure callback lacks recovery boundary", message)
		}
	}
}

func TestSubmitRejectsDisabledPRReview(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, false)
	_, err := New(Deps{}).Submit(t.Context(), Input{
		RequestID: "review", CallerSessionID: "caller", NotificationPolicy: "on-completion",
		Operation: "spawn", Spawn: &SpawnSpec{Kind: domain.KindWorker, TaskType: domain.TaskPRReview},
	})
	if err == nil || !strings.Contains(err.Error(), "PR Review is temporarily disabled") {
		t.Fatalf("submit: %v", err)
	}
}

func BenchmarkCoordinationSweep(b *testing.B) {
	svc, _, _, caller, target := coordinationFixture(b)
	in := sendRequest(caller, target)
	in.Message = strings.Repeat("pending request ", 128)
	w, err := svc.Submit(b.Context(), in)
	if err != nil || w.Phase != "running" {
		b.Fatal(w.Phase, err)
	}
	for b.Loop() {
		if err := svc.RunOnce(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCoordinationSweepOnlyRotatesFullPages(t *testing.T) {
	svc, st, _, caller, target := coordinationFixture(t)
	svc.d.HoldWork = func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }
	first := time.Unix(1700000000, 0).UTC()
	add := func(n int) {
		t.Helper()
		_, fresh, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{
			ID: fmt.Sprintf("held-%03d", n), RequestHash: "hash", CallerSessionID: caller, TargetSessionID: target,
			Operation: "send", PayloadJSON: "{}", CreatedAt: first.Add(time.Duration(n) * time.Second),
		})
		if err != nil || !fresh {
			t.Fatal(n, err)
		}
	}
	add(0)
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, ok, err := st.GetCoordinationWork(t.Context(), "held-000")
	if err != nil || !ok || !w.UpdatedAt.Equal(first) {
		t.Fatalf("short page changed timestamp: %v %v", w.UpdatedAt, err)
	}
	for i := 1; i <= 100; i++ {
		add(i)
	}
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	next, err := st.ListOutstandingCoordinationWork(t.Context(), 1)
	if err != nil || len(next) != 1 || next[0].ID != "held-100" {
		t.Fatalf("full page failed to rotate: %v %v", next, err)
	}
}
