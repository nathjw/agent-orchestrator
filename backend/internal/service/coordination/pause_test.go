package coordination

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestCooperativePauseDeliveryFailureNotifiesRequesterOnce(t *testing.T) {
	s, _, m, in, _ := pauseFixture(t)
	m.steerErr = errors.New("provider does not support active steering")
	if _, err := s.RequestPause(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.GetPause(t.Context(), in.ID)
	if err != nil || p.State != "requested" || p.DeliveryOutcome != "failed" || p.DeliveryError == "" {
		t.Fatal("failure was hidden or invented a pause", p, err)
	}
	if len(m.deliveries) != 1 || m.deliveries[0].target != in.CallerSessionID {
		t.Fatal("failed instruction did not notify requester exactly once", m.deliveries)
	}
}

func TestCooperativePauseInspectionDoesNotExposeCollidingWork(t *testing.T) {
	s, st, _, in, _ := pauseFixture(t)
	if _, err := s.RequestPause(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	foreign := domain.CoordinationWork{ID: domain.PauseDeliveryID(in.ID, "request"), CallerSessionID: "foreign", TargetSessionID: "foreign-target", Operation: "send", PayloadJSON: `{}`, RequestHash: "other-work", CreatedAt: time.Now()}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), foreign.ID, "failed", "private result", "private error", time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetPause(t.Context(), in.ID)
	if err != nil || p.DeliveryPhase != "conflict" || p.DeliveryOutcome != "" || p.DeliveryError == "private error" {
		t.Fatal("pause inspection exposed unrelated work", p, err)
	}
}

func TestCooperativePauseQueuedResumeDoesNotReleaseAutomation(t *testing.T) {
	s, st, _, in, turn := pauseFixture(t)
	ctx := t.Context()
	if _, err := s.RequestPause(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err != nil {
		t.Fatal(err)
	}
	if err := st.SettleTurnByID(ctx, turn, domain.TurnStateCompleted, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID}); err != nil {
		t.Fatal(err)
	}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	key := string(in.TargetSessionID) + ":" + domain.CoordinationWorkDeliveryID(domain.PauseDeliveryID(in.ID, "resume"))
	st.mu.Lock()
	queued := st.turns[key]
	queued.State = domain.TurnStateQueued
	st.turns[key] = queued
	st.mu.Unlock()
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetPause(ctx, in.ID)
	if err != nil || p.State != "resuming" {
		t.Fatal("queue acceptance released checkpoint hold", p, err)
	}
	held, err := st.CooperativePauseInputHeld(ctx, in.TargetSessionID, "ordinary-input")
	if err != nil || !held {
		t.Fatal("automation escaped queued resume", held, err)
	}
}

func TestCooperativePauseFailedResumeCanBeWithdrawn(t *testing.T) {
	s, st, m, in, turn := pauseFixture(t)
	ctx := t.Context()
	if _, err := s.RequestPause(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err != nil {
		t.Fatal(err)
	}
	if err := st.SettleTurnByID(ctx, turn, domain.TurnStateCompleted, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	m.workErr = errors.New("resume was refused before acceptance")
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.ActOnPause(ctx, in.ID, "cancel", PauseAction{CallerSessionID: in.CallerSessionID})
	if err != nil || p.State != "cancelled" {
		t.Fatal("failed resume trapped its checkpoint hold", p, err)
	}
	held, err := st.CooperativePauseInputHeld(ctx, in.TargetSessionID, "ordinary-input")
	if err != nil || held {
		t.Fatal("cancel retained failed resume hold", held, err)
	}
}

func TestCooperativePauseDoesNotResumeTerminatedLead(t *testing.T) {
	s, st, _, in, turn := pauseFixture(t)
	ctx := t.Context()
	if _, err := s.RequestPause(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err != nil {
		t.Fatal(err)
	}
	if err := st.SettleTurnByID(ctx, turn, domain.TurnStateCompleted, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rec, _, err := st.GetSession(ctx, in.TargetSessionID)
	if err != nil {
		t.Fatal(err)
	}
	rec.IsTerminated = true
	st.mu.Lock()
	st.overrides[in.TargetSessionID] = rec
	st.mu.Unlock()
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID}); err == nil {
		t.Fatal("checkpoint release resumed terminated lead")
	}
	p, _ := s.GetPause(ctx, in.ID)
	if p.State != "paused" {
		t.Fatal(p)
	}
}

func pauseFixture(t *testing.T) (*Service, *testTurns, *testMessenger, PauseInput, string) {
	t.Helper()
	s, st, m, caller, target := coordinationFixture(t)
	s.d.PauseBoundary = func(_ context.Context, _ domain.SessionID, f func() error) error { return f() }
	conv, err := st.CreateConversation(t.Context(), "pause-conversation", domain.ConversationScopeSession, "coord", target, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimChatControllerGeneration(t.Context(), target, "pause-gen"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendUserMessage(t.Context(), conv.ID, target, "pause-gen", domain.ConversationMessage{ID: "original", Text: "Implement the task", Origin: domain.MessageOriginHuman}, "original-turn", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.BindTurnToProvider(t.Context(), "original-turn", "provider-original", time.Now()); err != nil {
		t.Fatal(err)
	}
	return s, st, m, PauseInput{ID: "frontend-checkpoint", CallerSessionID: caller, TargetSessionID: target, Checkpoint: "After focused checks, before publication", Reason: "Wait for the requested coordination decision"}, "original-turn"
}

func TestCooperativePauseRequiresAcknowledgementAndEndedTurn(t *testing.T) {
	s, st, m, in, turn := pauseFixture(t)
	ctx := t.Context()
	p, err := s.RequestPause(ctx, in)
	if err != nil || p.State != "requested" {
		t.Fatal(p, err)
	}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.deliveries) != 1 {
		t.Fatal("expected one checkpoint instruction", m.deliveries)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID}); err == nil {
		t.Fatal("released an unacknowledged pause")
	}
	if _, err := s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.CallerSessionID}); err == nil {
		t.Fatal("requester acknowledged for lead")
	}
	p, err = s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID})
	if err != nil || p.State != "acknowledged" {
		t.Fatal(p, err)
	}
	for range 2 {
		if err := s.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.deliveries) != 1 {
		t.Fatal("announced pause while lead still running", m.deliveries)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID}); err == nil {
		t.Fatal("released before acknowledged turn ended")
	}
	w, err := s.Submit(ctx, Input{RequestID: "held-followup", CallerSessionID: in.CallerSessionID, TargetSessionID: in.TargetSessionID, Operation: "send", NotificationPolicy: "on-completion", Message: "Later follow-up"})
	if err != nil || w.Phase != "pending" {
		t.Fatal(w, err)
	}
	if err := st.SettleTurnByID(ctx, turn, domain.TurnStateCompleted, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	// A new service instance recovers the durable acknowledgement and outbox.
	s = New(s.d)
	for range 3 {
		if err := s.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p, err = s.GetPause(ctx, in.ID)
	if err != nil || p.State != "paused" || len(m.deliveries) != 2 {
		t.Fatal(p, err, m.deliveries)
	}
	if m.deliveries[1].target != in.CallerSessionID || m.deliveries[1].sender != in.TargetSessionID {
		t.Fatal("paused notice sent to wrong participant", m.deliveries)
	}
	ready, found, err := st.GetCoordinationWork(ctx, domain.PauseDeliveryID(in.ID, "ready"))
	if err != nil || !found || ready.CallerSessionID != in.CallerSessionID || ready.TargetSessionID != in.CallerSessionID {
		t.Fatal("ready notification became lead-owned delegation", ready, err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.TargetSessionID}); err == nil {
		t.Fatal("lead released its own pause")
	}
	for range 2 {
		if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID, Message: "Continue publication"}); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		if err := s.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p, err = s.GetPause(ctx, in.ID)
	if err != nil || p.State != "resumed" {
		t.Fatal(p, err)
	}
	if len(m.deliveries) != 4 {
		t.Fatal("resume/follow-up duplicated or missing", m.deliveries)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "resume", PauseAction{CallerSessionID: in.CallerSessionID, Message: "Different instructions"}); err == nil {
		t.Fatal("conflicting release accepted")
	}
	if _, err := s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err == nil {
		t.Fatal("late acknowledgement revived released pause")
	}
}

func TestCooperativePauseEndedTurnWithoutAcknowledgementIsNotPaused(t *testing.T) {
	s, st, m, in, turn := pauseFixture(t)
	if _, err := s.RequestPause(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if err := st.SettleTurnByID(t.Context(), turn, domain.TurnStateCompleted, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := s.GetPause(t.Context(), in.ID)
	if p.State != "requested" || len(m.deliveries) != 1 {
		t.Fatal("ended turn invented an acknowledgement", p, m.deliveries)
	}
}

func TestCooperativePauseIdentityCancelAndStaleActions(t *testing.T) {
	s, _, m, in, _ := pauseFixture(t)
	for range 2 {
		if _, err := s.RequestPause(t.Context(), in); err != nil {
			t.Fatal(err)
		}
	}
	other := in
	other.Reason = "Conflicting reason"
	if _, err := s.RequestPause(t.Context(), other); err == nil {
		t.Fatal("changed retry accepted")
	}
	other = in
	other.ID = "another-pause"
	if _, err := s.RequestPause(t.Context(), other); err == nil {
		t.Fatal("two active pauses for lead")
	}
	for range 2 {
		if _, err := s.ActOnPause(t.Context(), in.ID, "cancel", PauseAction{CallerSessionID: in.CallerSessionID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(m.deliveries) != 1 {
		t.Fatal("cancel duplicated messages", m.deliveries)
	}
	if _, err := s.ActOnPause(t.Context(), in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err == nil {
		t.Fatal("ack revived cancelled pause")
	}
	if _, err := s.RequestPause(t.Context(), other); err != nil {
		t.Fatal("cancel did not release unique target", err)
	}
}

func TestCooperativePauseConsumesOnlyItsAcknowledgedTurnCallback(t *testing.T) {
	s, st, m, in, turn := pauseFixture(t)
	if _, err := s.RequestPause(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(t.Context(), in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err != nil {
		t.Fatal(err)
	}
	w := domain.CoordinationWork{ID: "original-work", CallerSessionID: in.CallerSessionID, TargetSessionID: in.TargetSessionID, Operation: "send", RequestHash: "original", PayloadJSON: `{}`, CreatedAt: time.Now()}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	if err := st.AcceptCoordinationChatTurn(t.Context(), w.ID, turn, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), w.ID, "completed", "Paused", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if err := s.deliverWake(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	if w.WakeState != "unavailable" || len(m.deliveries) != 0 {
		t.Fatal("ordinary completion escaped pause protocol", w, m.deliveries)
	}
}

func TestCooperativePauseCancelledBeforeSettlementKeepsOrdinaryCallback(t *testing.T) {
	s, st, _, in, turn := pauseFixture(t)
	ctx := t.Context()
	if _, err := s.RequestPause(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "ack", PauseAction{CallerSessionID: in.TargetSessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnPause(ctx, in.ID, "cancel", PauseAction{CallerSessionID: in.CallerSessionID}); err != nil {
		t.Fatal(err)
	}
	consumed, err := st.CooperativePauseConsumesCompletion(ctx, in.TargetSessionID, turn)
	if err != nil || consumed {
		t.Fatal("withdrawn pause swallowed the ordinary turn completion", consumed, err)
	}
}
