package chat_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

func TestCooperativePauseHoldsDirectAutomationAndSteering(t *testing.T) {
	h, provider := steerHarness(t)
	p, err := h.st.ReserveCooperativePause(t.Context(), domain.CooperativePause{ID: "checkpoint", CallerSessionID: "requester", TargetSessionID: testSession, Checkpoint: "Before publication", Reason: "Wait", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.WithPauseBoundary(t.Context(), testSession, func() error {
		p.State = "acknowledged"
		p.UpdatedAt = time.Now()
		return h.st.TransitionCooperativePause(t.Context(), p, "requested")
	}); err != nil {
		t.Fatal(err)
	}
	msg := ports.ChatUserMessage{Text: "Automated correction", ClientMessageID: "automated-steer", Origin: domain.MessageOriginAutomation}
	if _, err := h.svc.Steer(t.Context(), testSession, msg); !errors.Is(err, chatsvc.ErrCooperativePauseHeld) {
		t.Fatal("automated steering bypassed pause", err)
	}
	if len(provider.steers()) != 0 {
		t.Fatal("held steer contacted provider")
	}
	msg.ClientMessageID = "held-send"
	turn, err := h.svc.Send(t.Context(), testSession, msg)
	if err != nil || turn.State != domain.TurnStateQueued {
		t.Fatal("automation was not retained", turn, err)
	}
	if _, err := h.st.NextQueuedTurn(t.Context(), h.ctrl.ConversationID()); !errors.Is(err, domain.ErrNoQueuedTurn) {
		t.Fatal("held input eligible for drain", err)
	}
	if _, err := h.svc.Steer(t.Context(), testSession, ports.ChatUserMessage{Text: "Human correction", ClientMessageID: "human-steer", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal("pause hid human control", err)
	}
	if len(provider.steers()) != 1 {
		t.Fatal("human steering missing")
	}
}
