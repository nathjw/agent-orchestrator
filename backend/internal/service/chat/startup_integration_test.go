package chat_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type startupIntegrationConversation struct {
	*fakeConversation
	prepare func(context.Context, ports.ChatTurnSettings, func(context.Context, []ports.ChatEvent) error) error
	calls   atomic.Int32
}

func (c *startupIntegrationConversation) StartDeferredTurn(string) error { return nil }
func (c *startupIntegrationConversation) DiscardDeferredTurn(string)     {}

func (c *startupIntegrationConversation) PrepareStartupIntegration(ctx context.Context, settings ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
	c.calls.Add(1)
	return c.prepare(ctx, settings, guard)
}

func TestStartupIntegrationContinuationIsIdempotent(t *testing.T) {
	conv := &startupIntegrationConversation{fakeConversation: newFakeConversation()}
	h := newHarnessWithConversation(t, conv)
	conv.prepare = func(ctx context.Context, settings ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
		return guard(ctx, nil)
	}
	msg := ports.ChatUserMessage{ClientMessageID: "same-continuation", Text: "continue"}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, err := h.svc.Send(context.Background(), testSession, msg); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if conv.calls.Load() != 1 || len(conv.sentMessages()) != 1 {
		t.Fatalf("prepare=%d sends=%d", conv.calls.Load(), len(conv.sentMessages()))
	}
}

type startupBarrierStore struct {
	*sqlite.Store
	blocked atomic.Bool
	barrier string
}

func (s *startupBarrierStore) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	rec, found, err := s.Store.GetSession(ctx, id)
	if s.blocked.Load() {
		switch s.barrier {
		case "terminated":
			rec.IsTerminated = true
		case "locked":
			rec.TaskAgentLocked = true
		case "archived":
			rec.TaskAgentArchived = true
		case "hold":
			rec.WorkQueueHeld = true
		case "cost":
			rec.TaskCostLimitReached = true
		case "ownership":
			rec.Metadata.ControllerGeneration = "replacement"
		}
	}
	return rec, found, err
}
func (s *startupBarrierStore) CooperativePauseInputHeld(ctx context.Context, id domain.SessionID, key string) (bool, error) {
	if s.blocked.Load() && s.barrier == "pause" {
		return true, nil
	}
	return s.Store.CooperativePauseInputHeld(ctx, id, key)
}
func TestStartupIntegrationRechecksDurableBarriers(t *testing.T) {
	for _, name := range []string{"terminated", "locked", "archived", "hold", "cost", "ownership", "pause"} {
		t.Run(name, func(t *testing.T) {
			conv := &startupIntegrationConversation{fakeConversation: newFakeConversation()}
			var st *startupBarrierStore
			h := newHarnessWithConversationAndStore(t, conv, func(base *sqlite.Store) chatsvc.Store {
				st = &startupBarrierStore{Store: base, barrier: name}
				return st
			})
			conv.prepare = func(ctx context.Context, _ ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
				if err := guard(ctx, nil); err != nil {
					t.Fatalf("initial guard: %v", err)
				}
				st.blocked.Store(true)
				return guard(ctx, nil)
			}
			if _, err := h.svc.Send(t.Context(), testSession, ports.ChatUserMessage{Text: "continue", Origin: domain.MessageOriginAutomation}); err == nil {
				t.Fatal("lifecycle barrier ignored")
			}
			if len(conv.sentMessages()) != 0 {
				t.Fatal("prompt sent across changed lifecycle barrier")
			}
		})
	}
}

func TestStartupIntegrationStopCancelsPreparation(t *testing.T) {
	conv := &startupIntegrationConversation{fakeConversation: newFakeConversation()}
	h := newHarnessWithConversation(t, conv)
	entered := make(chan struct{})
	conv.prepare = func(ctx context.Context, _ ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
		if err := guard(ctx, nil); err != nil {
			return err
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	sent := make(chan error, 1)
	go func() {
		_, err := h.svc.Send(context.Background(), testSession, ports.ChatUserMessage{Text: "continue"})
		sent <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("preparation did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.ctrl.Interrupt(ctx); err != nil && !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatal(err)
	}
	if err := <-sent; !errors.Is(err, context.Canceled) {
		t.Fatalf("send: %v", err)
	}
	if len(conv.sentMessages()) != 0 {
		t.Fatal("Stop allowed a continuation prompt")
	}
}

func TestStartupIntegrationCannotLoseCompletedNativeHistory(t *testing.T) {
	conv := &startupIntegrationConversation{fakeConversation: newFakeConversation()}
	h := newHarnessWithConversation(t, conv)
	conv.prepare = func(ctx context.Context, _ ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
		return guard(ctx, nil)
	}
	turn, err := h.svc.Send(t.Context(), testSession, ports.ChatUserMessage{Text: "original request"})
	if err != nil {
		t.Fatal(err)
	}
	conv.events <- ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: turn.ProviderTurnID, ProviderItemID: "answer", Text: "original answer"}
	conv.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted}
	deadline := time.Now().Add(5 * time.Second)
	for {
		saved, err := h.st.TurnByID(t.Context(), turn.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.State == domain.TurnStateCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("turn not settled")
		}
		time.Sleep(time.Millisecond)
	}
	conv.prepare = func(ctx context.Context, _ ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
		return guard(ctx, []ports.ChatEvent{{Kind: ports.ChatEventUserMessageCompleted, Text: "wrong history"}})
	}
	if _, err := h.svc.Send(t.Context(), testSession, ports.ChatUserMessage{Text: "continue"}); !errors.Is(err, ports.ErrChatHistoryUnavailable) {
		t.Fatalf("history loss: %v", err)
	}
	if len(conv.sentMessages()) != 1 {
		t.Fatal("sent continuation with missing history")
	}
}

func TestStartupIntegrationCancelledQueueDoesNotDispatch(t *testing.T) {
	conv := &startupIntegrationConversation{fakeConversation: newFakeConversation()}
	h := newHarnessWithConversation(t, conv)
	conv.prepare = func(ctx context.Context, _ ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
		if err := guard(ctx, nil); err != nil {
			return err
		}
		if err := h.st.CancelQueuedTurns(ctx, h.ctrl.ConversationID(), time.Now(), time.Now()); err != nil {
			return err
		}
		return guard(ctx, nil)
	}
	if _, err := h.svc.Send(t.Context(), testSession, ports.ChatUserMessage{Text: "continue"}); err == nil {
		t.Fatal("cancelled queue continuation sent")
	}
	if len(conv.sentMessages()) != 0 {
		t.Fatal("cancelled prompt reached provider")
	}
}

func TestStartupIntegrationCompatibleProviderDrainsHandoffQueue(t *testing.T) {
	conv := &startupIntegrationConversation{fakeConversation: newFakeConversation()}
	h := newHarnessWithConversation(t, conv)
	// A compatible DSH integration returns immediately; the service must still
	// preserve the drain exception in its final pre-dispatch guard.
	conv.prepare = func(context.Context, ports.ChatTurnSettings, func(context.Context, []ports.ChatEvent) error) error {
		return nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first, err := h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "first"})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "accepted before switch"})
	if err != nil || queued.State != domain.TurnStateQueued {
		t.Fatalf("queue: %+v %v", queued, err)
	}
	if err := h.ctrl.ArmHandoff(ctx, domain.SessionInterfaceTransitionDrain); err != nil {
		t.Fatal(err)
	}
	handoff := make(chan error, 1)
	go func() { handoff <- h.ctrl.BeginHandoff(ctx, domain.SessionInterfaceTransitionDrain) }()
	conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: first.ProviderTurnID, TurnState: domain.TurnStateCompleted})
	var drained domain.ConversationTurn
	for {
		drained, err = h.st.TurnByID(ctx, queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		if drained.State != domain.TurnStateQueued && drained.ProviderTurnID != "" {
			break
		}
		if drained.State == domain.TurnStateFailed {
			t.Fatalf("compatible integration failed accepted drain: %s", drained.ErrorMessage)
		}
		select {
		case <-ctx.Done():
			t.Fatal("accepted queue did not drain")
		case <-time.After(time.Millisecond):
		}
	}
	if drained.State != domain.TurnStateRunning || len(conv.sentMessages()) != 2 || conv.calls.Load() != 2 {
		t.Fatalf("drain=%+v sends=%d preparations=%d", drained, len(conv.sentMessages()), conv.calls.Load())
	}
	if _, err := h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "new input during handoff"}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
		t.Fatalf("handoff admitted new input: %v", err)
	}
	select {
	case err := <-handoff:
		t.Fatalf("handoff finished before accepted turn settled: %v", err)
	default:
	}
	conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: drained.ProviderTurnID, TurnState: domain.TurnStateCompleted})
	if err := <-handoff; err != nil {
		t.Fatal(err)
	}
}
