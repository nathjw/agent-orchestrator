package chat_test

import (
	"context"
	"sync"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestIntentionalControllerStopInterruptsWorkWhileCrashStillFails(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		for _, stoppedEvent := range []bool{false, true} {
			name := "crash"
			if explicit {
				name = "intentional-stop"
			}
			if stoppedEvent {
				name += "-with-stopped-event"
			}
			t.Run(name, func(t *testing.T) {
				h := newHarness(t)
				ctx := context.Background()
				if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "running", ClientMessageID: "running"}); err != nil {
					t.Fatal(err)
				}
				h.conv.emit(
					ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-1"},
					ports.ChatEvent{Kind: ports.ChatEventMessageDelta, ProviderTurnID: "provider-turn-1", ProviderItemID: "reply", Delta: "partial answer"},
					startedCommand("provider-turn-1", "command", "work in progress"),
				)
				h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(s.Activities) == 1 && len(s.Messages) == 2 })
				if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "queued", ClientMessageID: "queued"}); err != nil {
					t.Fatal(err)
				}
				if stoppedEvent {
					var stoppedOnce sync.Once
					h.conv.mu.Lock()
					h.conv.onClose = func() {
						stoppedOnce.Do(func() {
							h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventControllerState, ControllerState: ports.ChatControllerStopped})
						})
					}
					h.conv.mu.Unlock()
				}
				if explicit {
					if err := h.svc.Stop(ctx, testSession); err != nil {
						t.Fatal(err)
					}
				} else if err := h.conv.Close(); err != nil {
					t.Fatal(err)
				}
				h.ctrl.Wait()
				snapshot, err := h.st.LoadConversationSnapshot(ctx, h.ctrl.ConversationID())
				if err != nil {
					t.Fatal(err)
				}
				wantTurn, wantActivity := domain.TurnStateFailed, domain.ActivityStatusFailed
				if explicit {
					wantTurn, wantActivity = domain.TurnStateInterrupted, domain.ActivityStatusCancelled
				}
				if len(snapshot.Turns) != 2 {
					t.Fatalf("lost retained work: %+v", snapshot.Turns)
				}
				for _, turn := range snapshot.Turns {
					if turn.State != wantTurn || explicit && turn.ErrorMessage != "" || !explicit && turn.ErrorMessage == "" {
						t.Errorf("turn should settle as %s: %+v", wantTurn, turn)
					}
				}
				if got := findActivity(t, snapshot, "command"); got.Status != wantActivity {
					t.Errorf("activity = %+v, want %s", got, wantActivity)
				}
				for _, message := range snapshot.Messages {
					if message.ProviderItemID == "reply" && (message.Text != "partial answer" || message.Streaming) {
						t.Errorf("partial reply did not settle intact: %+v", message)
					}
				}
				if got := h.conv.sentTexts(); len(got) != 1 {
					t.Fatalf("shutdown dispatched queued work: %v", got)
				}
			})
		}
	}
}
