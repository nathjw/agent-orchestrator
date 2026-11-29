package chat_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestArchiveFenceChecksProviderAfterSettledTurn(t *testing.T) {
	for _, scenario := range []string{"quiet", "busy", "inventory error", "canceled", "new provider turn"} {
		t.Run(scenario, func(t *testing.T) {
			h, provider := settledHibernationHarness(t, domain.TurnStateCompleted)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			provider.onBackgroundCheck = func(context.Context) {
				// Cached controller references and queue-only admission must stay
				// fenced even though inventory releases the dispatch mutex for I/O.
				if _, err := h.ctrl.Send(t.Context(), ports.ChatUserMessage{Text: "during inventory"}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
					t.Fatalf("controller intake during inventory = %v", err)
				}
				if _, err := h.svc.QueueUserMessage(t.Context(), testSession, ports.ChatUserMessage{Text: "queue during inventory"}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
					t.Fatalf("queue intake during inventory = %v", err)
				}
				switch scenario {
				case "canceled":
					cancel() // Even an affirmative inventory must not ignore cancellation.
				case "new provider turn":
					provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "native-new-work"})
					h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
						return len(s.Turns) == 2 && h.ctrl.State() == ports.ChatControllerBusy
					})
				}
			}
			provider.backgroundRunning = scenario == "busy"
			if scenario == "inventory error" {
				provider.backgroundErr = errors.New("provider inventory unavailable")
			}
			release, err := h.svc.FenceIdleChat(ctx, testSession)
			if provider.backgroundChecks.Load() != 1 {
				t.Fatal("settled turn did not reach provider inventory")
			}
			if scenario == "quiet" {
				if err != nil || release == nil {
					t.Fatalf("verified quiet provider rejected: %v", err)
				}
				if _, err := h.svc.Send(t.Context(), testSession, ports.ChatUserMessage{Text: "while fenced"}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
					t.Fatalf("successful fence reopened early: %v", err)
				}
				release()
				release() // Release is safe even if cleanup paths converge.
			} else {
				if err == nil || release != nil {
					t.Fatalf("unsafe fence accepted: %v", err)
				}
				if scenario == "canceled" && !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled inventory = %v", err)
				}
			}
			if !h.svc.HasLiveChatController(testSession) || provider.calls.Load() != 0 {
				t.Fatal("verification stopped the provider")
			}
			if _, err := h.svc.Send(t.Context(), testSession, ports.ChatUserMessage{Text: "after release"}); err != nil {
				t.Fatalf("release retained intake fence: %v", err)
			}
		})
	}
}
