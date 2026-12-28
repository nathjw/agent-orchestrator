package chat_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

// Steering scenarios.
//
// The promise under test is not "the provider was called". It is that guidance goes
// to the turn the user is actually watching, that it shows up on the timeline so
// they can see it landed, and that every refusal is a typed answer rather than a
// failure — because the moment someone steers is the moment a turn is ending
// underneath them.

/* ---- a provider double that can be steered ----------------------------- */

type steerCall struct {
	turnID string
	msg    ports.ChatUserMessage
}

type steerRecorder struct {
	*fakeConversation

	mu     sync.Mutex
	calls  []steerCall
	err    error
	landed string
}

type cancelAfterSteerRecorder struct {
	*steerRecorder
	cancel context.CancelFunc
}

func (s *cancelAfterSteerRecorder) Steer(
	ctx context.Context,
	providerTurnID string,
	msg ports.ChatUserMessage,
) (ports.ChatTurnRef, error) {
	ref, err := s.steerRecorder.Steer(ctx, providerTurnID, msg)
	s.cancel()
	return ref, err
}

func newSteerRecorder() *steerRecorder {
	conv := newFakeConversation()
	caps := productionCaps()
	caps[ports.ChatCapabilitySteer] = true
	conv.setCapabilities(caps)
	return &steerRecorder{fakeConversation: conv}
}

func (s *steerRecorder) Steer(
	_ context.Context,
	providerTurnID string,
	msg ports.ChatUserMessage,
) (ports.ChatTurnRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, steerCall{turnID: providerTurnID, msg: msg})
	if strings.TrimSpace(msg.Text) == "" {
		return ports.ChatTurnRef{}, errors.New("empty steer")
	}
	if s.err != nil {
		return ports.ChatTurnRef{}, s.err
	}
	landed := s.landed
	if landed == "" {
		landed = providerTurnID
	}
	return ports.ChatTurnRef{ProviderTurnID: landed}, nil
}

func (s *steerRecorder) steers() []steerCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]steerCall(nil), s.calls...)
}

func (s *steerRecorder) failWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// steerHarness starts a session whose provider can be steered, and puts a turn in
// flight — the only state steering is meaningful in.
func steerHarness(t *testing.T) (*harness, *steerRecorder) {
	t.Helper()
	return steerHarnessWithStore(t, func(st *store.Store) chatsvc.Store { return st })
}

func steerHarnessWithStore(
	t *testing.T,
	wrapStore func(*store.Store) chatsvc.Store,
) (*harness, *steerRecorder) {
	t.Helper()
	provider := newSteerRecorder()
	h := newHarnessWithConversationAndStore(t, provider, wrapStore)

	if _, err := h.svc.Send(context.Background(), testSession, ports.ChatUserMessage{
		Text:            "do the long thing",
		ClientMessageID: "turn-1",
		Origin:          domain.MessageOriginHuman,
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	// The provider's own acknowledgement. Steering is refused for a turn the provider
	// has not announced, so nothing can be steered before this arrives.
	provider.emit(ports.ChatEvent{
		Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-1",
	})
	return h, provider
}

func restartSteerService(
	t *testing.T,
	h *harness,
	provider *steerRecorder,
) *chatsvc.Service {
	t.Helper()
	if err := h.svc.Stop(context.Background(), testSession); err != nil {
		t.Fatalf("stop original service: %v", err)
	}
	var (
		idMu sync.Mutex
		id   int
	)
	svc := chatsvc.New(chatsvc.Options{
		Store: h.st, Sessions: h.st,
		Drivers: fakeRegistry{driver: fakeDriver{conv: provider}},
		Log:     slog.New(slog.DiscardHandler),
		NewID: func() string {
			idMu.Lock()
			defer idMu.Unlock()
			id++
			return fmt.Sprintf("restart-steer-%d", id)
		},
		Now: h.now,
	})
	if _, err := svc.Start(context.Background(), chatsvc.StartConfig{
		SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessCodex,
		WorkspacePath: t.TempDir(), ProviderConversationID: "thread-1",
	}); err != nil {
		t.Fatalf("restart service: %v", err)
	}
	t.Cleanup(func() { _ = svc.Stop(context.Background(), testSession) })
	return svc
}

type failSteerCompletionStore struct {
	chatsvc.Store
}

func (s *failSteerCompletionStore) CompleteSteerDelivery(
	context.Context,
	string,
	string,
	string,
	domain.ConversationActivity,
	time.Time,
) error {
	return errors.New("injected steer completion failure")
}

// steerMarkers reads the steer entries out of a timeline the way a renderer must: by
// the discriminator in the detail payload. `system` is a general bucket, so the
// activity kind alone does not identify one.
func steerMarkers(s store.ConversationSnapshot) []struct {
	activity domain.ConversationActivity
	detail   struct {
		Event           string `json:"event"`
		Text            string `json:"text"`
		Origin          string `json:"origin"`
		ClientMessageID string `json:"clientMessageId"`
	}
} {
	type marker = struct {
		activity domain.ConversationActivity
		detail   struct {
			Event           string `json:"event"`
			Text            string `json:"text"`
			Origin          string `json:"origin"`
			ClientMessageID string `json:"clientMessageId"`
		}
	}
	var found []marker
	for _, a := range s.Activities {
		if a.Kind != domain.ActivityKindSystem || len(a.Detail) == 0 {
			continue
		}
		var m marker
		if err := json.Unmarshal(a.Detail, &m.detail); err != nil {
			continue
		}
		if m.detail.Event != "steer" {
			continue
		}
		m.activity = a
		found = append(found, m)
	}
	return found
}

/* ---- tests ------------------------------------------------------------- */

// The whole feature: guidance reaches the running turn and the timeline says so.
func TestSteerReachesTheRunningTurnAndLandsOnTheTimeline(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()

	result, err := h.svc.Steer(ctx, testSession, ports.ChatUserMessage{
		Text:            "actually, just summarize what you have",
		ClientMessageID: "steer-1",
		Origin:          domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if result.ProviderTurnID != "provider-turn-1" {
		t.Errorf("steered turn = %q, want provider-turn-1", result.ProviderTurnID)
	}
	if result.ActivityID == "" {
		t.Error("no activity id reported; a client cannot reconcile its own bubble")
	}

	calls := provider.steers()
	if len(calls) != 1 {
		t.Fatalf("provider saw %d steers, want 1", len(calls))
	}
	// The turn is named as a precondition rather than left to the provider to guess,
	// which is what stops a correction landing on work the user was not watching.
	if calls[0].turnID != "provider-turn-1" {
		t.Errorf("steered turn id = %q, want provider-turn-1", calls[0].turnID)
	}
	if calls[0].msg.Text != "actually, just summarize what you have" {
		t.Errorf("steer text = %q", calls[0].msg.Text)
	}
	if calls[0].msg.ClientMessageID != "steer-1" {
		t.Errorf("idempotency handle = %q, want steer-1", calls[0].msg.ClientMessageID)
	}

	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return len(steerMarkers(s)) == 1
	})
	markers := steerMarkers(snapshot)
	if markers[0].detail.Text != "actually, just summarize what you have" {
		t.Errorf("recorded text = %q", markers[0].detail.Text)
	}
	if markers[0].detail.Origin != string(domain.MessageOriginHuman) {
		t.Errorf("recorded origin = %q, want human", markers[0].detail.Origin)
	}
	if markers[0].detail.ClientMessageID != "steer-1" {
		t.Errorf("recorded client message id = %q", markers[0].detail.ClientMessageID)
	}
	if markers[0].activity.Summary == "" {
		t.Error("the row has no summary; a collapsed timeline would show an empty entry")
	}

	// Bound to the turn it steered, not floating: an unattached row would leave the
	// guidance rendering outside the conversation it changed.
	var running string
	for _, turn := range snapshot.Turns {
		if turn.ProviderTurnID == "provider-turn-1" {
			running = turn.ID
		}
	}
	if running == "" {
		t.Fatalf("no turn row for provider-turn-1:\n%+v", snapshot.Turns)
	}
	if markers[0].activity.TurnID != running {
		t.Errorf("steer recorded on turn %q, want the running turn %q",
			markers[0].activity.TurnID, running)
	}

	// And it must not have opened a turn of its own. A second turn row would be
	// dispatched by the drain loop later, sending the correction twice.
	if len(snapshot.Turns) != 1 {
		t.Errorf("steering produced %d turns, want 1:\n%+v", len(snapshot.Turns), snapshot.Turns)
	}
}

func TestSteerOrSendSteersAndRecoversOneAtomicOutcome(t *testing.T) {
	h, provider := steerHarness(t)
	msg := ports.ChatUserMessage{
		Text: "correct the active work", ClientMessageID: "atomic-steer-1",
		Origin: domain.MessageOriginHuman,
	}

	first, err := h.svc.SteerOrSend(context.Background(), testSession, msg, false)
	if err != nil {
		t.Fatalf("SteerOrSend: %v", err)
	}
	if !first.Steered || first.Steer.ProviderTurnID != "provider-turn-1" {
		t.Fatalf("result = %+v, want steered active turn", first)
	}
	recovered, err := h.svc.SteerOrSend(context.Background(), testSession,
		ports.ChatUserMessage{ClientMessageID: msg.ClientMessageID}, true)
	if err != nil {
		t.Fatalf("recover SteerOrSend: %v", err)
	}
	if !recovered.Steered || !recovered.Duplicate || !recovered.Steer.Replayed || withoutReplay(recovered.Steer) != first.Steer {
		t.Fatalf("recovered = %+v, want %+v", recovered, first)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d steers, want one", len(calls))
	}
}

func TestSteerOrSendSendsWhenIdleAndRecoversWithoutRedispatch(t *testing.T) {
	provider := newSteerRecorder()
	h := newHarnessWithConversation(t, provider)
	msg := ports.ChatUserMessage{
		Text: "start the next work", ClientMessageID: "atomic-send-1",
		Origin: domain.MessageOriginHuman,
	}

	first, err := h.svc.SteerOrSend(context.Background(), testSession, msg, false)
	if err != nil {
		t.Fatalf("SteerOrSend: %v", err)
	}
	if first.Steered || first.Turn.ID == "" || first.Turn.State != domain.TurnStateRunning {
		t.Fatalf("result = %+v, want running normal turn", first)
	}
	recovered, err := h.svc.SteerOrSend(context.Background(), testSession,
		ports.ChatUserMessage{ClientMessageID: msg.ClientMessageID}, true)
	if err != nil {
		t.Fatalf("recover SteerOrSend: %v", err)
	}
	if recovered.Steered || !recovered.Duplicate || recovered.Turn.ID != first.Turn.ID {
		t.Fatalf("recovered = %+v, want sent turn %s", recovered, first.Turn.ID)
	}
	for _, changed := range []ports.ChatUserMessage{
		{Text: "different work", ClientMessageID: msg.ClientMessageID, Origin: msg.Origin},
		{Text: msg.Text, ClientMessageID: msg.ClientMessageID, Origin: msg.Origin,
			Content: []ports.ChatContent{{Type: "image", Data: "aGVsbG8=", MIMEType: "image/png"}}},
		{Text: msg.Text, ClientMessageID: msg.ClientMessageID, Origin: msg.Origin, AuthoredByUser: true},
		{Text: msg.Text, ClientMessageID: msg.ClientMessageID, Origin: msg.Origin,
			Settings: ports.ChatTurnSettings{Model: "different-model"}},
	} {
		if _, err := h.svc.SteerOrSend(context.Background(), testSession, changed, false); !errors.Is(err, domain.ErrClientMessageConflict) {
			t.Fatalf("changed retry error = %v, want client message conflict", err)
		}
	}
	if calls := provider.sendCallCount(); calls != 1 {
		t.Fatalf("provider received %d sends, want one", calls)
	}
	if calls := provider.steers(); len(calls) != 0 {
		t.Fatalf("provider received %d steers, want none", len(calls))
	}
}

func TestSteerOrSendFallsBackWithoutLeavingAQueuedTurn(t *testing.T) {
	h, provider := steerHarness(t)
	provider.failWith(ports.ErrChatNoSteerableTurn)
	msg := ports.ChatUserMessage{
		Text: "continue as the next turn", ClientMessageID: "atomic-race-1",
		Origin: domain.MessageOriginHuman,
	}

	result, err := h.svc.SteerOrSend(context.Background(), testSession, msg, false)
	if err != nil {
		t.Fatalf("SteerOrSend: %v", err)
	}
	if result.Steered || result.Turn.ID == "" || result.Turn.State != domain.TurnStateRunning {
		t.Fatalf("result = %+v, want definitive running fallback", result)
	}
	recovered, err := h.svc.SteerOrSend(context.Background(), testSession,
		ports.ChatUserMessage{ClientMessageID: msg.ClientMessageID}, true)
	if err != nil {
		t.Fatalf("recover SteerOrSend: %v", err)
	}
	if recovered.Steered || recovered.Turn.ID != result.Turn.ID || !recovered.Duplicate {
		t.Fatalf("recovered = %+v, want sent turn %s", recovered, result.Turn.ID)
	}
	if calls := provider.sendCallCount(); calls != 2 {
		t.Fatalf("provider send calls = %d, want initial turn plus one fallback", calls)
	}
}

// A retry with the same handle is the same guidance, not a second piece of it.
func TestSteerIsIdempotentOnTheClientHandle(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()

	msg := ports.ChatUserMessage{Text: "narrow the search", ClientMessageID: "steer-retry"}
	first, err := h.svc.Steer(ctx, testSession, msg)
	if err != nil {
		t.Fatalf("first Steer: %v", err)
	}
	replayed, err := h.svc.Steer(ctx, testSession, msg)
	if err != nil {
		t.Fatalf("retried Steer: %v", err)
	}
	// Usage counting relies on the flag: only the accepted original is new.
	if first.Replayed || !replayed.Replayed {
		t.Fatalf("Replayed = %v then %v, want false then true", first.Replayed, replayed.Replayed)
	}
	replayed.Replayed = false
	if replayed != first {
		t.Fatalf("replayed result = %+v, want original %+v", replayed, first)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d steer attempts, want one", len(calls))
	}

	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return len(steerMarkers(s)) >= 1
	})
	if got := len(steerMarkers(snapshot)); got != 1 {
		t.Errorf("a retried steer produced %d timeline entries, want 1", got)
	}
}

func TestAcceptedSteerReplaysAfterControllerRestartWithoutProviderRedispatch(t *testing.T) {
	h, provider := steerHarness(t)
	msg := ports.ChatUserMessage{Text: "narrow the search", ClientMessageID: "steer-restart"}

	first, err := h.svc.Steer(context.Background(), testSession, msg)
	if err != nil {
		t.Fatalf("first Steer: %v", err)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("original provider received %d steer attempts, want one", len(calls))
	}

	restartedProvider := newSteerRecorder()
	restarted := restartSteerService(t, h, restartedProvider)
	replayed, err := restarted.Steer(context.Background(), testSession, msg)
	if err != nil {
		t.Fatalf("Steer after restart: %v", err)
	}
	// A retry after a daemon restart is still the original steer.
	if !replayed.Replayed || withoutReplay(replayed) != first {
		t.Fatalf("replayed result = %+v, want original %+v", replayed, first)
	}
	if calls := restartedProvider.steers(); len(calls) != 0 {
		t.Fatalf("restarted provider received %d steer attempts, want none", len(calls))
	}
}

func TestReservedSteerStaysUncertainAcrossRetryAndRestart(t *testing.T) {
	var flaky *failSteerCompletionStore
	h, provider := steerHarnessWithStore(t, func(st *store.Store) chatsvc.Store {
		flaky = &failSteerCompletionStore{Store: st}
		return flaky
	})
	msg := ports.ChatUserMessage{Text: "narrow the search", ClientMessageID: "steer-unknown"}
	msg.MessageMetadata = domain.NewMessageMetadata(domain.MessageSourceAgent, msg.ClientMessageID, domain.MessagePurpose{Intent: domain.MessageIntentGuidance}, domain.MessageIdentity{Kind: "session", SessionID: "author", DisplayName: "Original name"})

	_, err := h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) {
		t.Fatalf("first Steer error = %v, want ErrSteerDeliveryUncertain", err)
	}

	conversation, readErr := h.st.ConversationForSession(t.Context(), testSession)
	if readErr != nil {
		t.Fatal(readErr)
	}
	receipt, found, readErr := h.st.SteerDelivery(t.Context(), conversation.ID, msg.ClientMessageID)
	if readErr != nil || !found {
		t.Fatal(found, readErr)
	}
	var source struct {
		Metadata *domain.MessageMetadata `json:"messageMetadata"`
	}
	if readErr := json.Unmarshal([]byte(receipt.RequestJSON), &source); readErr != nil {
		t.Fatal(readErr)
	}
	if source.Metadata == nil || source.Metadata.Emitter.DisplayName != "Original name" || receipt.State != domain.ConversationSteerReserved {
		t.Fatalf("uncertain source lost: %+v", receipt)
	}
	msg.MessageMetadata.Emitter.DisplayName = "Renamed after reservation"
	_, err = h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) {
		t.Fatalf("same-process retry error = %v, want ErrSteerDeliveryUncertain", err)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d steer attempts after retry, want one", len(calls))
	}

	restartedProvider := newSteerRecorder()
	restarted := restartSteerService(t, h, restartedProvider)
	_, err = restarted.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) {
		t.Fatalf("restart retry error = %v, want ErrSteerDeliveryUncertain", err)
	}
	if calls := restartedProvider.steers(); len(calls) != 0 {
		t.Fatalf("restarted provider received %d steer attempts, want none", len(calls))
	}
}

func TestSteerClientHandleCannotBeReusedForDifferentGuidance(t *testing.T) {
	h, provider := steerHarness(t)
	if _, err := h.svc.Steer(context.Background(), testSession, ports.ChatUserMessage{
		Text: "narrow the search", ClientMessageID: "steer-collision",
	}); err != nil {
		t.Fatalf("first Steer: %v", err)
	}
	_, err := h.svc.Steer(context.Background(), testSession, ports.ChatUserMessage{
		Text: "search everything", ClientMessageID: "steer-collision",
	})
	if !errors.Is(err, chatsvc.ErrSteerIdempotencyConflict) {
		t.Fatalf("changed retry error = %v, want ErrSteerIdempotencyConflict", err)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d steer attempts, want one", len(calls))
	}
}

// A handoff refusal belongs to the original delivery handle. If the 409 response
// is lost, retrying after the source controller reopens or a new controller starts
// must replay that refusal rather than steering whichever turn happens to be live.
func TestSteerDuringInterfaceTransitionDurablyReplaysWithoutProviderDispatch(t *testing.T) {
	h, provider := steerHarness(t)
	msg := ports.ChatUserMessage{
		Text: "guidance typed during the switch", ClientMessageID: "steer-handoff",
		Origin: domain.MessageOriginHuman,
	}
	if err := h.ctrl.ArmHandoff(
		context.Background(), domain.SessionInterfaceTransitionDrain); err != nil {
		t.Fatalf("ArmHandoff: %v", err)
	}

	_, err := h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrControllerHandoff) {
		t.Fatalf("Steer during handoff error = %v, want ErrControllerHandoff", err)
	}
	if calls := provider.steers(); len(calls) != 0 {
		t.Fatalf("provider received %d steers during handoff, want none", len(calls))
	}

	// Model a lost 409: the caller did not observe it and retries only after the
	// transition was abandoned. The durable result still wins over current state.
	h.svc.AbortChatHandoff(testSession)
	_, err = h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrControllerHandoff) {
		t.Fatalf("same-controller replay error = %v, want durable ErrControllerHandoff", err)
	}
	if calls := provider.steers(); len(calls) != 0 {
		t.Fatalf("provider received %d steers after handoff reopened, want none", len(calls))
	}

	restartedProvider := newSteerRecorder()
	restarted := restartSteerService(t, h, restartedProvider)
	_, err = restarted.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrControllerHandoff) {
		t.Fatalf("new-controller replay error = %v, want durable ErrControllerHandoff", err)
	}
	if calls := restartedProvider.steers(); len(calls) != 0 {
		t.Fatalf("new provider received %d steers for prior handoff refusal, want none", len(calls))
	}
}

// Nothing in flight is an ordinary outcome — the turn finished while the user was
// typing — and the provider must not be asked.
func TestSteerWithNothingInFlightIsTypedAndNeverReachesTheProvider(t *testing.T) {
	provider := newSteerRecorder()
	h := newHarnessWithConversation(t, provider)
	msg := ports.ChatUserMessage{Text: "too late", ClientMessageID: "steer-no-active"}

	_, err := h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatalf("err = %v, want ErrNoActiveTurn", err)
	}
	if len(provider.steers()) != 0 {
		t.Error("asked the provider to steer with no turn in flight")
	}

	// Even if a different turn starts before recovery, the original handle owns the
	// durable refusal. A lost 409 must not turn into guidance for later work.
	if _, err := h.svc.Send(context.Background(), testSession, ports.ChatUserMessage{
		Text: "later work", ClientMessageID: "later-turn",
	}); err != nil {
		t.Fatalf("start later turn: %v", err)
	}
	provider.emit(ports.ChatEvent{
		Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-1",
	})
	_, err = h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatalf("retry after later turn error = %v, want durable ErrNoActiveTurn", err)
	}
	if len(provider.steers()) != 0 {
		t.Error("a recovered refusal was delivered into a later turn")
	}
}

func TestSteerOrSendIdleCrossSessionUsesAutomationOrigin(t *testing.T) {
	provider := newSteerRecorder()
	h := newHarnessWithConversation(t, provider)

	_, err := h.svc.SteerOrSend(context.Background(), testSession, ports.ChatUserMessage{
		Text:              "[from worker-1] use the simpler approach",
		ClientMessageID:   "idle-cross-session-steer",
		Origin:            domain.MessageOriginHuman,
		SenderSessionID:   "worker-1",
		SenderProjectID:   "project-1",
		SenderDisplayName: "Backend worker",
	}, false)
	if err != nil {
		t.Fatalf("SteerOrSend: %v", err)
	}

	snapshot, err := h.st.LoadConversationSnapshot(context.Background(), h.ctrl.ConversationID())
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if len(snapshot.Messages) == 0 {
		t.Fatal("idle steer did not persist a message")
	}
	message := snapshot.Messages[len(snapshot.Messages)-1]
	if message.Origin != domain.MessageOriginAutomation {
		t.Fatalf("idle cross-session steer origin = %q, want automation", message.Origin)
	}
	if message.SenderSessionID != "worker-1" || message.SenderProjectID != "project-1" || message.SenderDisplayName != "Backend worker" {
		t.Fatalf("idle cross-session sender metadata = (%q, %q, %q)", message.SenderSessionID, message.SenderProjectID, message.SenderDisplayName)
	}
}

// The provider is the authority on whether its turn is still steerable, and losing
// that race must read as "nothing to steer", not as a failure.
func TestSteerRaceLostToTheProviderIsReportedAsNoActiveTurn(t *testing.T) {
	h, provider := steerHarness(t)
	provider.failWith(ports.ErrChatNoSteerableTurn)
	msg := ports.ChatUserMessage{Text: "guidance", ClientMessageID: "steer-refused"}

	_, err := h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatalf("err = %v, want ErrNoActiveTurn", err)
	}
	_, err = h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatalf("retried err = %v, want ErrNoActiveTurn", err)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d refused steer attempts, want one", len(calls))
	}

	// Nothing recorded: a timeline claiming guidance the agent never received would
	// have the user waiting for an answer to something it never heard.
	snapshot, loadErr := h.st.LoadConversationSnapshot(context.Background(), h.ctrl.ConversationID())
	if loadErr != nil {
		t.Fatalf("load snapshot: %v", loadErr)
	}
	if got := len(steerMarkers(snapshot)); got != 0 {
		t.Errorf("recorded %d steers for a refused one", got)
	}

	restartedProvider := newSteerRecorder()
	restarted := restartSteerService(t, h, restartedProvider)
	_, err = restarted.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatalf("restart retry error = %v, want ErrNoActiveTurn", err)
	}
	if calls := restartedProvider.steers(); len(calls) != 0 {
		t.Fatalf("restarted provider received %d refused steer attempts, want none", len(calls))
	}
}

// A turn that is running but cannot take guidance (a compaction, a review) is a
// different answer: retryable once it ends, so it keeps its own sentinel.
func TestSteerOfAnUnsteerableTurnKeepsItsOwnOutcome(t *testing.T) {
	h, provider := steerHarness(t)
	provider.failWith(ports.ErrChatTurnNotSteerable)

	_, err := h.svc.Steer(context.Background(), testSession,
		ports.ChatUserMessage{Text: "guidance"})
	if !errors.Is(err, chatsvc.ErrTurnNotSteerable) {
		t.Fatalf("err = %v, want ErrTurnNotSteerable", err)
	}
	if errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Error("an unsteerable running turn was reported as no turn at all")
	}
}

// A definitive provider refusal (for example ACP JSON-RPC method-not-found for
// an optional steering extension) must settle the reserved delivery handle. Retry
// and recover-only must replay that refusal without another provider call.
func TestSteerProviderRefusalSettlesAndRecoversWithoutRedispatch(t *testing.T) {
	h, provider := steerHarness(t)
	provider.failWith(refusedError{msg: `"Method not found": _session/steering`})
	msg := ports.ChatUserMessage{Text: "guidance", ClientMessageID: "steer-refused-provider"}

	_, err := h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrProviderRefused) {
		t.Fatalf("err = %v, want ErrProviderRefused", err)
	}
	_, err = h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrProviderRefused) {
		t.Fatalf("retried err = %v, want ErrProviderRefused", err)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d refused steer attempts, want one", len(calls))
	}

	recovered, recoverErr := h.svc.RecoverSteer(context.Background(), testSession, msg.ClientMessageID)
	if !errors.Is(recoverErr, chatsvc.ErrProviderRefused) {
		t.Fatalf("RecoverSteer error = %v, want ErrProviderRefused", recoverErr)
	}
	if recovered != (chatsvc.SteerResult{}) {
		t.Fatalf("RecoverSteer result = %+v, want empty settled refusal", recovered)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d attempts after recover, want one", len(calls))
	}

	restartedProvider := newSteerRecorder()
	restarted := restartSteerService(t, h, restartedProvider)
	_, err = restarted.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrProviderRefused) {
		t.Fatalf("restart retry error = %v, want ErrProviderRefused", err)
	}
	if calls := restartedProvider.steers(); len(calls) != 0 {
		t.Fatalf("restarted provider received %d refused steer attempts, want none", len(calls))
	}
}

// Ambiguous transport failures must leave the reserved handle uncertain so AO
// neither claims delivery nor automatically resends guidance that may already
// have reached the provider.
func TestSteerTransportFailureStaysUncertain(t *testing.T) {
	h, provider := steerHarness(t)
	transportErr := errors.New("connection reset while waiting for steer reply")
	provider.failWith(transportErr)
	msg := ports.ChatUserMessage{Text: "guidance", ClientMessageID: "steer-transport"}

	_, err := h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) {
		t.Fatalf("err = %v, want ErrSteerDeliveryUncertain", err)
	}
	if !errors.Is(err, transportErr) {
		t.Fatalf("err = %v, want transport cause preserved", err)
	}
	_, err = h.svc.Steer(context.Background(), testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) {
		t.Fatalf("retried err = %v, want ErrSteerDeliveryUncertain", err)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d steer attempts after retry, want one", len(calls))
	}

	_, recoverErr := h.svc.RecoverSteer(context.Background(), testSession, msg.ClientMessageID)
	if !errors.Is(recoverErr, chatsvc.ErrSteerDeliveryUncertain) {
		t.Fatalf("RecoverSteer error = %v, want ErrSteerDeliveryUncertain", recoverErr)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d attempts after recover, want one", len(calls))
	}
}

// A provider with no steering at all: a permanent answer, so a client hides the
// control instead of retrying.
func TestSteerIsRefusedWhenTheDriverCannotDoIt(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	msg := ports.ChatUserMessage{Text: "guidance", ClientMessageID: "steer-unsupported"}

	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "do the long thing", ClientMessageID: "turn-1",
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-1"})

	_, err := h.svc.Steer(ctx, testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerUnsupported) {
		t.Fatalf("err = %v, want ErrSteerUnsupported", err)
	}

	restartedProvider := newSteerRecorder()
	restarted := restartSteerService(t, h, restartedProvider)
	_, err = restarted.Steer(ctx, testSession, msg)
	if !errors.Is(err, chatsvc.ErrSteerUnsupported) {
		t.Fatalf("restart retry error = %v, want durable ErrSteerUnsupported", err)
	}
	if calls := restartedProvider.steers(); len(calls) != 0 {
		t.Fatalf("restarted capable provider received %d attempts for a prior refusal, want none", len(calls))
	}
}

// The ACP driver implements Steer for every agent, but only an agent that
// advertised the extension can take it. Without the capability AO refuses before
// reserving a delivery, so the agent is never called and the answer is not
// "uncertain".
func TestSteerIsRefusedWhenTheProviderDidNotAdvertiseIt(t *testing.T) {
	h, provider := steerHarness(t)
	provider.setCapabilities(productionCaps())
	ctx := context.Background()

	_, err := h.svc.Steer(ctx, testSession, ports.ChatUserMessage{
		Text: "guidance", ClientMessageID: "steer-unadvertised",
	})
	if !errors.Is(err, chatsvc.ErrSteerUnsupported) {
		t.Fatalf("Steer err = %v, want ErrSteerUnsupported", err)
	}

	queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "queued", ClientMessageID: "queued-1", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if _, err := h.svc.PromoteQueuedTurn(ctx, testSession, queued.ID); !errors.Is(err, chatsvc.ErrSteerUnsupported) {
		t.Fatalf("PromoteQueuedTurn err = %v, want ErrSteerUnsupported", err)
	}
	if calls := provider.steers(); len(calls) != 0 {
		t.Fatalf("provider received %d steer attempts, want none", len(calls))
	}
}

func TestSteerRejectsEmptyText(t *testing.T) {
	h, provider := steerHarness(t)

	_, err := h.svc.Steer(context.Background(), testSession,
		ports.ChatUserMessage{Text: "  \n "})
	if !errors.Is(err, chatsvc.ErrSteerTextRequired) {
		t.Fatalf("err = %v, want ErrSteerTextRequired", err)
	}
	if len(provider.steers()) != 0 {
		t.Error("sent an empty steer to the provider")
	}
}

// The trap this waits for is real: the provider refuses a steer for a turn it has
// accepted but not yet announced, and steering is most useful in exactly that
// window. So a steer that arrives between dispatch and acknowledgement must WAIT for
// the acknowledgement rather than being refused or fired early.
func TestSteerWaitsForTheProviderToAcknowledgeTheTurn(t *testing.T) {
	provider := newSteerRecorder()
	h := newHarnessWithConversation(t, provider)
	ctx := context.Background()

	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "do the long thing", ClientMessageID: "turn-1",
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	// Dispatched but NOT acknowledged: no turn/started has arrived.

	done := make(chan error, 1)
	go func() {
		_, err := h.svc.Steer(ctx, testSession, ports.ChatUserMessage{Text: "guidance"})
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("steer resolved before the provider acknowledged the turn (err=%v); "+
			"the provider would have refused it", err)
	case <-time.After(150 * time.Millisecond):
	}

	provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-1"})

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Steer after acknowledgement: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("steer never completed after the turn was acknowledged")
	}

	calls := provider.steers()
	if len(calls) != 1 || calls[0].turnID != "provider-turn-1" {
		t.Fatalf("provider saw %+v, want one steer for provider-turn-1", calls)
	}
}

// The provider names the turn its guidance joined, and AO attributes the row to
// that turn rather than to the one it asked about. Same id in practice; asserted so
// a provider that answered differently could not be silently misfiled.
func TestSteerRecordsTheTurnTheProviderNames(t *testing.T) {
	h, provider := steerHarness(t)
	provider.mu.Lock()
	provider.landed = "provider-turn-1"
	provider.mu.Unlock()

	result, err := h.svc.Steer(context.Background(), testSession,
		ports.ChatUserMessage{Text: "guidance"})
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if result.ProviderTurnID != "provider-turn-1" {
		t.Errorf("reported turn = %q, want the one the provider named", result.ProviderTurnID)
	}
}

// Promoting a selected queued turn must use AO's durable content, attach it to
// the running provider turn, and deliver every earlier message in queue order.
// Later messages must remain queued.
func TestPromoteSelectedQueuedTurnIntoTheRunningTurn(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()

	first, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "first queued", ClientMessageID: "queued-1", Origin: domain.MessageOriginHuman,
		Content: []ports.ChatContent{{Type: "image", Data: "Zmlyc3Q=", MIMEType: "image/jpeg"}},
	})
	if err != nil {
		t.Fatalf("queue first: %v", err)
	}
	selected, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "second queued", ClientMessageID: "queued-2", Origin: domain.MessageOriginHuman,
		Content: []ports.ChatContent{{Type: "image", Data: "aGVsbG8=", MIMEType: "image/png"}},
	})
	if err != nil {
		t.Fatalf("queue selected: %v", err)
	}

	later, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "third queued", ClientMessageID: "queued-3", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := h.svc.PromoteQueuedTurn(ctx, testSession, selected.ID)
	if err != nil {
		t.Fatalf("PromoteQueuedTurn: %v", err)
	}
	if result.SourceTurnID != selected.ID || result.ProviderTurnID != "provider-turn-1" || result.ActivityID == "" {
		t.Fatalf("promotion result = %+v", result)
	}
	calls := provider.steers()
	if len(calls) != 1 {
		t.Fatalf("provider steers = %+v, want one", calls)
	}
	if !strings.Contains(calls[0].msg.Text, `"text":"first queued"`) ||
		!strings.Contains(calls[0].msg.Text, `"text":"second queued"`) ||
		strings.Index(calls[0].msg.Text, "first queued") > strings.Index(calls[0].msg.Text, "second queued") ||
		strings.Contains(calls[0].msg.Text, "third queued") || calls[0].msg.ClientMessageID != "queued-2" {
		t.Fatalf("provider message = %+v, want selected durable message", calls[0].msg)
	}
	if len(calls[0].msg.Content) != 2 || calls[0].msg.Content[0].MIMEType != "image/jpeg" || calls[0].msg.Content[1].MIMEType != "image/png" {
		t.Fatalf("provider content = %+v, want stored image", calls[0].msg.Content)
	}

	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return len(steerMarkers(s)) == 1
	})
	for _, turn := range snapshot.Turns {
		if turn.ID == selected.ID || turn.ID == first.ID {
			t.Fatalf("promoted source turn remains visible: %+v", turn)
		}
	}
	next, err := h.st.NextQueuedTurn(ctx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatalf("remaining queue: %v", err)
	}
	if next.TurnID != later.ID {
		t.Fatalf("remaining queue head = %q, want %q", next.TurnID, later.ID)
	}
	if _, err := h.svc.PromoteQueuedTurn(ctx, testSession, selected.ID); !errors.Is(err, chatsvc.ErrTurnNotQueued) {
		t.Fatalf("repeat promotion = %v, want ErrTurnNotQueued", err)
	}
	if len(provider.steers()) != 1 {
		t.Fatal("repeat promotion reached the provider")
	}
	found := false
	for _, delivery := range snapshot.BatchedDeliveries {
		if delivery.TurnID == first.ID && delivery.SteerActivityID == result.ActivityID {
			found = true
		}
	}
	if !found {
		t.Fatalf("earlier delivery missing: %+v", snapshot.BatchedDeliveries)
	}
}

// A provider refusal has not delivered anything, so the exact selected message
// must return to its original queue position instead of being lost or failed.
func TestPromoteQueuedTurnRefusalRestoresItsQueuePosition(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()
	first, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "first queued", ClientMessageID: "refusal-first", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "keep me queued", ClientMessageID: "queued-refused", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	later, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "later queued", ClientMessageID: "refusal-later", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatal(err)
	}
	provider.failWith(ports.ErrChatTurnNotSteerable)

	_, err = h.svc.PromoteQueuedTurn(ctx, testSession, queued.ID)
	if !errors.Is(err, chatsvc.ErrTurnNotSteerable) {
		t.Fatalf("promotion error = %v, want ErrTurnNotSteerable", err)
	}
	batch, err := h.st.ListQueuedBatch(ctx, h.ctrl.ConversationID(), 0)
	if err != nil || len(batch) != 3 || batch[0].TurnID != first.ID || batch[1].TurnID != queued.ID || batch[2].TurnID != later.ID {
		t.Fatalf("restored queue = %+v, %v; want original order", batch, err)
	}
}

// Promotion follows the current durable queue order, including automation before
// a selected human message. Reordering is authoritative over original send order.
func TestPromoteQueuedTurnUsesReorderedQueuePrefix(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()
	var ids []string
	for _, text := range []string{"a", "b", "report", "c"} {
		h.advance(time.Second)
		origin := domain.MessageOriginHuman
		if text == "report" {
			origin = domain.MessageOriginAutomation
		}
		turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
			Text: text, ClientMessageID: "reordered-" + text, Origin: origin,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, turn.ID)
	}
	if err := h.svc.ReorderQueuedTurns(ctx, testSession, []string{ids[2], ids[1], ids[0], ids[3]}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.PromoteQueuedTurn(ctx, testSession, ids[1]); err != nil {
		t.Fatal(err)
	}
	calls := provider.steers()
	if len(calls) != 1 {
		t.Fatalf("steers = %+v", calls)
	}
	items := parseDeliveredBatch(t, calls[0].msg.Text)
	if len(items) != 2 || items[0].Text != "report" || items[0].Origin != domain.MessageOriginAutomation || items[1].Text != "b" {
		t.Fatalf("delivered prefix = %+v", items)
	}
	queue, err := h.st.ListQueuedBatch(ctx, h.ctrl.ConversationID(), 0)
	if err != nil || len(queue) != 2 || queue[0].TurnID != ids[0] || queue[1].TurnID != ids[3] {
		t.Fatalf("remaining queue = %+v, %v", queue, err)
	}
}

func TestRemoveEarlierQueuedTurnBeforeSteering(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()
	var ids []string
	for _, text := range []string{"a", "b", "c"} {
		turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: text, ClientMessageID: "remove-" + text, Origin: domain.MessageOriginHuman})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, turn.ID)
	}
	if err := h.svc.CancelQueuedTurn(ctx, testSession, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.PromoteQueuedTurn(ctx, testSession, ids[1]); err != nil {
		t.Fatal(err)
	}
	calls := provider.steers()
	if len(calls) != 1 || calls[0].msg.Text != "b" {
		t.Fatalf("delivered = %+v", calls)
	}
	queue, err := h.st.ListQueuedBatch(ctx, h.ctrl.ConversationID(), 0)
	if err != nil || len(queue) != 1 || queue[0].TurnID != ids[2] {
		t.Fatalf("queue = %+v, %v", queue, err)
	}
}

// Only human-originated queue items are eligible for mid-turn guidance. The
// service must enforce that boundary even when a caller bypasses the frontend,
// without consuming or reordering the automation item.
func TestPromoteQueuedTurnRejectsNonHumanSourceWithoutContactingProvider(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()
	queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "automation follow-up", ClientMessageID: "queued-automation", Origin: domain.MessageOriginAutomation,
	})
	if err != nil {
		t.Fatalf("queue automation turn: %v", err)
	}

	_, err = h.svc.PromoteQueuedTurn(ctx, testSession, queued.ID)
	if !errors.Is(err, chatsvc.ErrTurnNotQueued) {
		t.Fatalf("promotion error = %v, want ErrTurnNotQueued", err)
	}
	if calls := provider.steers(); len(calls) != 0 {
		t.Fatalf("provider received %d steer attempts, want none", len(calls))
	}
	next, err := h.st.NextQueuedTurn(ctx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatalf("load queue after rejection: %v", err)
	}
	if next.TurnID != queued.ID || next.Origin != domain.MessageOriginAutomation {
		t.Fatalf("queue head after rejection = %+v, want unchanged automation turn %s", next, queued.ID)
	}
}

// Browser annotations are the user's own words relayed as automation. Their
// queued turn keeps its attribution but can be steered like a typed message.
func TestPromoteQueuedUserAuthoredAutomationTurnIntoTheRunningTurn(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := context.Background()
	queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "<browser_annotations>fix the label</browser_annotations>", ClientMessageID: "queued-annotation",
		Origin: domain.MessageOriginAutomation, AuthoredByUser: true,
	})
	if err != nil {
		t.Fatalf("queue annotation turn: %v", err)
	}
	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		for _, msg := range s.Messages {
			if msg.TurnID == queued.ID {
				return true
			}
		}
		return false
	})
	for _, msg := range snapshot.Messages {
		if msg.TurnID == queued.ID && (!msg.AuthoredByUser || msg.Origin != domain.MessageOriginAutomation) {
			t.Fatalf("queued annotation message = %+v, want automation origin authored by the user", msg)
		}
	}

	if _, err := h.svc.PromoteQueuedTurn(ctx, testSession, queued.ID); err != nil {
		t.Fatalf("PromoteQueuedTurn: %v", err)
	}
	calls := provider.steers()
	if len(calls) != 1 || calls[0].msg.ClientMessageID != "queued-annotation" ||
		calls[0].msg.Origin != domain.MessageOriginAutomation {
		t.Fatalf("provider steers = %+v, want the queued annotation as automation", calls)
	}
}

// The annotation text is generated from the annotation UI, so it is not
// editable even though the user may steer or cancel it.
func TestQueuedUserAuthoredAutomationTurnCanBeCancelledButNotEdited(t *testing.T) {
	h, _ := steerHarness(t)
	ctx := context.Background()
	queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{
		Text: "<browser_annotations>fix the label</browser_annotations>", ClientMessageID: "queued-annotation-edit",
		Origin: domain.MessageOriginAutomation, AuthoredByUser: true,
	})
	if err != nil {
		t.Fatalf("queue annotation turn: %v", err)
	}
	if err := h.svc.EditQueuedTurn(ctx, testSession, queued.ID, chatsvc.QueuedMessageEdit{Text: "rewritten"}); err == nil {
		t.Fatal("EditQueuedTurn accepted a user-authored automation turn")
	}
	if err := h.svc.CancelQueuedTurn(ctx, testSession, queued.ID); err != nil {
		t.Fatalf("CancelQueuedTurn: %v", err)
	}
	if next, err := h.st.NextQueuedTurn(ctx, h.ctrl.ConversationID()); err == nil {
		t.Fatalf("queue head after cancel = %+v, want empty", next)
	}
}

// A transport failure after the request leaves delivery unknowable. Returning the
// source to the queue would let drain send guidance the provider may already have
// accepted, so it must settle failed and require an explicit user decision.
func TestPromoteQueuedTurnAmbiguousProviderFailureSettlesUncertainWithoutRedelivery(t *testing.T) {
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	t.Cleanup(cancelRequest)
	provider := &cancelAfterSteerRecorder{steerRecorder: newSteerRecorder(), cancel: cancelRequest}
	h := newHarnessWithConversation(t, provider)
	storeCtx := context.Background()
	if _, err := h.svc.Send(storeCtx, testSession, ports.ChatUserMessage{
		Text: "do the long thing", ClientMessageID: "turn-1", Origin: domain.MessageOriginHuman,
	}); err != nil {
		t.Fatalf("start running turn: %v", err)
	}
	provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-1"})
	earlier, err := h.svc.Send(storeCtx, testSession, ports.ChatUserMessage{
		Text: "earlier uncertain", ClientMessageID: "earlier-uncertain", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := h.svc.Send(storeCtx, testSession, ports.ChatUserMessage{
		Text: "deliver me at most once", ClientMessageID: "queued-uncertain", Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	transportErr := errors.New("connection lost after request write")
	provider.failWith(transportErr)

	_, err = h.svc.PromoteQueuedTurn(requestCtx, testSession, queued.ID)
	if !errors.Is(err, chatsvc.ErrPromotionUncertain) {
		t.Fatalf("promotion error = %v, want ErrPromotionUncertain", err)
	}
	if !errors.Is(err, transportErr) {
		t.Fatalf("promotion error = %v, want transport cause", err)
	}

	snapshot, err := h.st.LoadConversationSnapshot(storeCtx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	var source *domain.ConversationTurn
	for index := range snapshot.Turns {
		if snapshot.Turns[index].ID == queued.ID {
			source = &snapshot.Turns[index]
			break
		}
	}
	if source == nil {
		t.Fatalf("uncertain source turn %s is not visible", queued.ID)
		return
	}
	if source.State != domain.TurnStateFailed || source.ErrorMessage != chatsvc.ErrPromotionUncertain.Error() {
		t.Fatalf("uncertain source = %+v, want failed with promotion-uncertain error", *source)
	}
	previous, err := h.st.TurnByID(storeCtx, earlier.ID)
	if err != nil || previous.State != domain.TurnStateFailed || previous.ErrorMessage != chatsvc.ErrPromotionUncertain.Error() {
		t.Fatalf("earlier uncertain source = %+v, %v", previous, err)
	}
	if _, err := h.st.NextQueuedTurn(storeCtx, h.ctrl.ConversationID()); !errors.Is(err, domain.ErrNoQueuedTurn) {
		t.Fatalf("uncertain source remained drainable: %v", err)
	}

	_, retryErr := h.svc.PromoteQueuedTurn(storeCtx, testSession, queued.ID)
	if !errors.Is(retryErr, chatsvc.ErrTurnNotQueued) {
		t.Fatalf("retry error = %v, want ErrTurnNotQueued", retryErr)
	}
	if calls := provider.steers(); len(calls) != 1 {
		t.Fatalf("provider received %d steer attempts, want one", len(calls))
	}
}

func TestRecoverImageSteerWithoutControllerNeverRedispatches(t *testing.T) {
	for _, tc := range []struct {
		name          string
		providerError error
		wantError     error
	}{
		{name: "accepted"},
		{name: "rejected", providerError: ports.ErrChatNoSteerableTurn, wantError: chatsvc.ErrNoActiveTurn},
		{name: "uncertain", providerError: errors.New("response lost"), wantError: chatsvc.ErrSteerDeliveryUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, provider := steerHarness(t)
			provider.failWith(tc.providerError)
			ctx := context.Background()
			original, err := h.svc.Steer(ctx, testSession, ports.ChatUserMessage{
				Text: "use this image", ClientMessageID: "image-steer",
				Content: []ports.ChatContent{{Type: "image", MIMEType: "image/png", Data: "aW1hZ2U="}},
			})
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("steer error = %v, want %v", err, tc.wantError)
			}
			if err := h.svc.Stop(ctx, testSession); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				recovered, err := h.svc.RecoverSteer(ctx, testSession, "image-steer")
				if !errors.Is(err, tc.wantError) || withoutReplay(recovered) != original {
					t.Fatalf("recovery = %+v, %v; want %+v, %v", recovered, err, original, tc.wantError)
				}
			}
			for _, id := range []string{"", "never-reserved"} {
				if _, err := h.svc.RecoverSteer(ctx, testSession, id); !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) {
					t.Fatalf("missing receipt: %v", err)
				}
			}
			if len(provider.steers()) != 1 {
				t.Fatal("recovery redispatched guidance")
			}
		})
	}
}

// withoutReplay compares a replayed steer receipt with the original: they
// differ only in Replayed, which marks the retry.
func withoutReplay(r chatsvc.SteerResult) chatsvc.SteerResult {
	r.Replayed = false
	return r
}

func TestSteerOrSendRefusalAndUncertaintyRemainBlockedAfterTurnEnds(t *testing.T) {
	for _, tc := range []struct {
		name              string
		providerErr, want error
	}{
		{"refused during compaction", ports.ErrChatTurnNotSteerable, chatsvc.ErrTurnNotSteerable},
		{"uncertain transport", errors.New("lost acknowledgement"), chatsvc.ErrSteerDeliveryUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, provider := steerHarness(t)
			provider.failWith(tc.providerErr)
			msg := ports.ChatUserMessage{Text: "complete review feedback", ClientMessageID: "review-feedback-fixed", Origin: domain.MessageOriginAutomation}
			if _, err := h.svc.SteerOrSend(t.Context(), testSession, msg, false); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			provider.failWith(nil)
			provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-1", TurnState: domain.TurnStateCompleted})
			h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
				return turnStateByText(t, s)["do the long thing"] == domain.TurnStateCompleted
			})
			if _, err := h.svc.SteerOrSend(t.Context(), testSession, msg, false); !errors.Is(err, tc.want) {
				t.Fatalf("idle retry lost durable outcome: %v", err)
			}
			if len(provider.steers()) != 1 || provider.sendCallCount() != 1 {
				t.Fatal("receipt was redispatched or queued")
			}
			restartedProvider := newSteerRecorder()
			restarted := restartSteerService(t, h, restartedProvider)
			if _, err := restarted.SteerOrSend(t.Context(), testSession, msg, false); !errors.Is(err, tc.want) {
				t.Fatalf("restart lost durable outcome: %v", err)
			}
			if len(restartedProvider.steers()) != 0 || restartedProvider.sendCallCount() != 0 {
				t.Fatal("restart redispatched receipt")
			}
		})
	}
}

func TestAndroidReviewedPromotion(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := t.Context()
	var ids []string
	for i, text := range []string{"same", "same", "later"} {
		h.advance(time.Millisecond)
		turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: text, ClientMessageID: fmt.Sprintf("queued-%d", i), Origin: domain.MessageOriginHuman})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, turn.ID)
	}
	read := func() chatsvc.PromotionReview {
		snap, err := h.st.LoadConversationSnapshotPage(ctx, h.ctrl.ConversationID(), 0, 1)
		if err != nil || !snap.HasMoreBefore {
			t.Fatalf("page: %v, %v", snap.HasMoreBefore, err)
		}
		review := chatsvc.PromotionReview{ConversationID: h.ctrl.ConversationID()}
		for _, turn := range snap.Turns {
			if turn.State == domain.TurnStateRunning {
				review.ActiveTurnID, review.ProviderTurnID = turn.ID, turn.ProviderTurnID
			}
			if turn.State == domain.TurnStateQueued {
				ref := turn.QueuedPrompt
				if ref == nil || ref.Sequence == 0 {
					t.Fatal("missing off-page reference")
				}
				review.Prefix = append(review.Prefix, chatsvc.ReviewedPrompt{TurnID: turn.ID, MessageID: ref.MessageID, Revision: ref.Revision})
				if turn.ID == ids[1] {
					break
				}
			}
		}
		return review
	}
	reject := func(review chatsvc.PromotionReview) {
		t.Helper()
		if _, err := h.svc.PromoteReviewedTurn(ctx, testSession, ids[1], review); !errors.Is(err, chatsvc.ErrPromotionChanged) || len(provider.steers()) != 0 {
			t.Fatalf("changed review: %v", err)
		}
	}
	review := read()
	wrong := review
	wrong.ProviderTurnID = "other"
	reject(wrong)
	wrong = review
	wrong.ActiveTurnID = ids[0]
	reject(wrong)
	if err := h.svc.ReorderQueuedTurns(ctx, testSession, []string{ids[2], ids[1], ids[0]}); err != nil {
		t.Fatal(err)
	}
	reject(review)
	review = read()
	if err := h.svc.EditQueuedTurn(ctx, testSession, ids[2], chatsvc.QueuedMessageEdit{Text: "edited"}); err != nil {
		t.Fatal(err)
	}
	reject(review)
	review = read()
	if len(review.Prefix) != 2 || review.Prefix[0].TurnID != ids[2] {
		t.Fatal("incorrect delivery order")
	}
	result, err := h.svc.PromoteReviewedTurn(ctx, testSession, ids[1], review)
	if err != nil || result.SourceTurnID != ids[1] || result.ProviderTurnID != review.ProviderTurnID || result.ActivityID == "" {
		t.Fatalf("result %+v: %v", result, err)
	}
	if _, err = h.svc.PromoteReviewedTurn(ctx, testSession, ids[1], review); !errors.Is(err, chatsvc.ErrTurnNotQueued) {
		t.Fatal(err)
	}
	calls := provider.steers()
	if len(calls) != 1 {
		t.Fatalf("provider calls %d", len(calls))
	}
	items := parseDeliveredBatch(t, calls[0].msg.Text)
	if len(items) != 2 || items[0].Text != "edited" || items[1].Text != "same" {
		t.Fatal("wrong batch")
	}
}

func TestAndroidSteerSnapshot(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := t.Context()
	data := base64.StdEncoding.EncodeToString(make([]byte, 500<<10))
	turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "Read the map", Origin: domain.MessageOriginHuman, ClientMessageID: "desktop", Content: []ports.ChatContent{{Type: "image", Name: "map.png", MIMEType: "image/png", Data: data}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.svc.PromoteQueuedTurn(ctx, testSession, turn.ID)
	if err != nil || len(provider.steers()) != 1 {
		t.Fatalf("promotion: %v", err)
	}
	router := chi.NewRouter()
	controller := controllers.ConversationsController{Svc: h.svc}
	router.Route("/api/v1", controller.Register)
	read := func(query string) []byte {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/sessions/"+string(testSession)+"/conversation?limit=1&outputLimit=1024"+query, nil))
		if w.Code != 200 {
			t.Fatalf("snapshot status %d", w.Code)
		}
		return w.Body.Bytes()
	}
	mobile := read("&steerSummaries=true")
	t.Logf("Android snapshot: %d bytes", len(mobile))
	if len(mobile) > 524288 || strings.Contains(string(mobile), "providerInput") || strings.Contains(string(mobile), `"data"`) {
		t.Fatalf("Android snapshot includes replay data (%d bytes)", len(mobile))
	}
	var snapshot controllers.ConversationSnapshotResponse
	if err := json.Unmarshal(mobile, &snapshot); err != nil || len(snapshot.Activities) != 1 {
		t.Fatalf("activity missing: %v", err)
	}
	a := snapshot.Activities[0]
	if a.ID != result.ActivityID || a.Detail["sourceTurnId"] != turn.ID || a.Detail["clientMessageId"] != "desktop" || a.Detail["text"] != "Read the map" || len(a.Content) != 1 || a.Content[0].Name != "map.png" || a.Content[0].MIMEType != "image/png" {
		t.Fatal("missing summary or receipt")
	}
	if strings.Count(string(read("")), data) != 2 {
		t.Fatal("original replay content changed")
	}
}
