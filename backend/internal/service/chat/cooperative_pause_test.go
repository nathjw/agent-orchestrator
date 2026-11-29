package chat_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func pausedCheckpoint(t *testing.T, h *harness) domain.CooperativePause {
	t.Helper()
	ctx := t.Context()
	caller, err := h.st.CreateSession(ctx, domain.SessionRecord{ProjectID: testProject, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: h.now(), UpdatedAt: h.now()})
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.st.ReserveCooperativePause(ctx, domain.CooperativePause{ID: "paused-checkpoint", CallerSessionID: caller.ID, TargetSessionID: testSession, Checkpoint: "Before publication", Reason: "Wait", CreatedAt: h.now()})
	if err != nil {
		t.Fatal(err)
	}
	p.State, p.UpdatedAt = "paused", h.now()
	if err := h.st.TransitionCooperativePause(ctx, p, "requested"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.PublishCooperativePause(ctx, p.ID, "paused"); err != nil {
		t.Fatal(err)
	}
	return p
}

type blockedResumeConversation struct {
	*fakeConversation
	started, release         chan struct{}
	startedOnce, releaseOnce sync.Once
}

func (c *blockedResumeConversation) unblock() { c.releaseOnce.Do(func() { close(c.release) }) }

func (c *blockedResumeConversation) SendTurn(ctx context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	if !strings.HasPrefix(msg.Text, "[AO resume:") {
		return c.fakeConversation.SendTurn(ctx, msg)
	}
	c.startedOnce.Do(func() { close(c.started) })
	select {
	case <-c.release:
		return ports.ChatTurnRef{}, errors.New("resume refused before acceptance")
	case <-ctx.Done():
		return ports.ChatTurnRef{}, ctx.Err()
	}
}

type checkpointMessenger struct{ service *chatsvc.Service }

func (m checkpointMessenger) Submit(ctx context.Context, target domain.SessionID, text, key string, caller domain.SessionID, metadata *domain.MessageMetadata) error {
	_, err := m.service.Send(ctx, target, ports.ChatUserMessage{Text: text, ClientMessageID: key, Origin: domain.MessageOriginAutomation, SenderSessionID: string(caller)})
	return err
}

func (checkpointMessenger) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	return "", errors.New("unexpected steering during resume test")
}

func TestCooperativePauseQueuedResumeWaitsForProviderAcceptance(t *testing.T) {
	provider := &blockedResumeConversation{fakeConversation: newFakeConversation(), started: make(chan struct{}), release: make(chan struct{})}
	h := newHarnessWithConversation(t, provider)
	t.Cleanup(provider.unblock)
	ctx := t.Context()
	p := pausedCheckpoint(t, h)
	coordinator := coordination.New(coordination.Deps{Store: h.st, Messenger: checkpointMessenger{h.svc}, PauseBoundary: h.svc.WithPauseBoundary})
	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "Allowed human turn", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.ActOnPause(ctx, p.ID, "resume", coordination.PauseAction{CallerSessionID: p.CallerSessionID}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	held, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "Retained automation", ClientMessageID: "retained", Origin: domain.MessageOriginAutomation})
	if err != nil || held.State != domain.TurnStateQueued {
		t.Fatal("automation was not held", held, err)
	}
	provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-1", TurnState: domain.TurnStateCompleted})
	select {
	case <-provider.started:
	case <-time.After(5 * time.Second):
		t.Fatal("queued resume never entered the provider call")
	}
	if err := coordinator.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := coordinator.GetPause(ctx, p.ID)
	if err != nil || state.State != "resuming" {
		t.Fatal("optimistic queue claim released the pause", state, err)
	}
	provider.unblock()
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		for _, turn := range s.Turns {
			if turn.State == domain.TurnStateFailed {
				return true
			}
		}
		return false
	})
	if err := coordinator.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if state, err := coordinator.ActOnPause(ctx, p.ID, "cancel", coordination.PauseAction{CallerSessionID: p.CallerSessionID}); err != nil || state.State != "cancelled" {
		t.Fatal("unaccepted resume could not be withdrawn", state, err)
	}
	if got := provider.sentTexts(); len(got) != 1 || got[0] != "Allowed human turn" {
		t.Fatal("retained automation escaped a failed resume", got)
	}
}

func TestCooperativePauseAllowsUserAuthoredRelays(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(map[bool]string{false: "idle", true: "queued behind human"}[busy], func(t *testing.T) {
			h := newHarness(t)
			ctx := t.Context()
			pausedCheckpoint(t, h)
			if busy {
				if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "Human work", Origin: domain.MessageOriginHuman}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := h.svc.RelayChatTurn(ctx, testSession, "Held automation"); err != nil {
				t.Fatal(err)
			}
			turnID, err := h.svc.RelayUserAuthoredChatTurn(ctx, testSession, "User annotation")
			if err != nil {
				t.Fatal(err)
			}
			if busy {
				queued, err := h.st.NextQueuedTurn(ctx, h.ctrl.ConversationID())
				if err != nil || queued.TurnID != turnID || !queued.AuthoredByUser {
					t.Fatal("user-authored feedback was ineligible", queued, err)
				}
				h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-1", TurnState: domain.TurnStateCompleted})
			}
			snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
				for _, turn := range s.Turns {
					if turn.ID == turnID {
						return turn.StartedAt != nil && turn.ProviderTurnID != ""
					}
				}
				return false
			})
			for _, msg := range snapshot.Messages {
				if msg.TurnID == turnID && (msg.Origin != domain.MessageOriginAutomation || !msg.AuthoredByUser) {
					t.Fatal("relay attribution changed", msg)
				}
			}
			for _, msg := range h.conv.sentMessages() {
				if msg.Text == "Held automation" {
					t.Fatal("ordinary automation crossed pause")
				}
				if msg.Text == "User annotation" && !msg.AuthoredByUser {
					t.Fatal("drain lost trusted attribution")
				}
			}
		})
	}
}

func TestCooperativePauseAllowsHibernatedUserAuthoredInput(t *testing.T) {
	h, _ := settledHibernationHarness(t, domain.TurnStateCompleted)
	ctx := t.Context()
	if slept, err := h.svc.HibernateChat(ctx, testSession); err != nil || !slept {
		t.Fatal("hibernate fixture", slept, err)
	}
	pausedCheckpoint(t, h)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.svc.SetWakeCallback(func(ctx context.Context, _ domain.SessionID) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return errors.New("fixture wake released")
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "Held automation", Origin: domain.MessageOriginAutomation}); !errors.Is(err, chatsvc.ErrCooperativePauseHeld) {
		t.Fatal("hibernated automation bypassed the pause", err)
	}
	sent, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "User feedback", Origin: domain.MessageOriginAutomation, AuthoredByUser: true})
	if err != nil || sent.State != domain.TurnStateQueued {
		t.Fatal("hibernated human send was refused", sent, err)
	}
	if _, err := h.svc.RelayUserAuthoredChatTurn(ctx, testSession, "User annotation"); err != nil {
		t.Fatal("hibernated annotation was refused", err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("human feedback did not request a wake")
	}
	batch, err := h.st.ListQueuedBatch(ctx, h.ctrl.ConversationID(), 0)
	if err != nil || len(batch) != 2 || !batch[0].AuthoredByUser || !batch[1].AuthoredByUser {
		t.Fatal("hibernated human feedback became ineligible", batch, err)
	}
}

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
