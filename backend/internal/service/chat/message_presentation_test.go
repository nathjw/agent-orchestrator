package chat_test

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestMessagePresentationCapturesOnlyAuthoritativeSendReceipt(t *testing.T) {
	for _, tc := range []struct {
		name           string
		deferred, fail bool
		want           string
	}{
		{"eager accepted", false, false, "processed"},
		{"eager uncertain", false, true, "unconfirmed"},
		{"deferred locally started", true, false, "unconfirmed"},
		{"deferred failed", true, true, "unconfirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeConversation()
			var conv ports.ChatConversation = fake
			if tc.deferred {
				conv = &deferredConversation{fakeConversation: fake, start: func(string) error {
					if tc.fail {
						return errors.New("uncertain deferred start")
					}
					return nil
				}}
			} else if tc.fail {
				fake.sendErr = errors.New("uncertain send")
			}
			h := newHarnessWithConversation(t, conv)
			metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "send", domain.MessagePurpose{Intent: domain.MessageIntentGuidance}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})
			_, err := h.ctrl.Send(t.Context(), ports.ChatUserMessage{Text: "message", ClientMessageID: "send", Origin: domain.MessageOriginAutomation, MessageMetadata: metadata})
			if (err != nil) != tc.fail {
				t.Fatal(err)
			}
			// Reads require only the store, including after the provider has stopped.
			rows, err := h.st.LoadConversationSnapshot(t.Context(), h.ctrl.ConversationID())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows.Messages) != 1 || rows.Messages[0].Presentation == nil || rows.Messages[0].Presentation.Delivery.State != tc.want {
				t.Fatalf("messages: %+v", rows.Messages)
			}
			p := rows.Messages[0].Presentation
			if (p.Delivery.ProcessedAt != nil) != (tc.want == "processed") {
				t.Fatalf("delivery: %+v", p.Delivery)
			}
		})
	}
}

func TestMessagePresentationDrainInvalidatesQueuedFollowers(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	active, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "active", ClientMessageID: "active"})
	if err != nil {
		t.Fatal(err)
	}
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "send", domain.MessagePurpose{Intent: domain.MessageIntentGuidance}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})
	for _, text := range []string{"first", "second"} {
		turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: text, ClientMessageID: text, Origin: domain.MessageOriginAutomation, MessageMetadata: metadata})
		if err != nil || turn.State != domain.TurnStateQueued {
			t.Fatalf("queue: %+v, %v", turn, err)
		}
	}
	before, err := h.st.LoadConversationSnapshot(ctx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatal(err)
	}
	h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: active.ProviderTurnID, TurnState: domain.TurnStateCompleted})
	// Exercise dispatch's real ordering: provider admission, receipt, batch links.
	h.awaitSnapshot(t, func(snapshot store.ConversationSnapshot) bool {
		processed := 0
		for _, m := range snapshot.Messages {
			if m.Presentation != nil && m.Presentation.Delivery.State == "processed" {
				processed++
			}
		}
		return processed == 2
	})
	after, err := h.st.LoadConversationSnapshot(ctx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatal(err)
	}
	var carrierReceipt *domain.MessageDelivery
	for _, m := range after.Messages {
		if m.Presentation == nil {
			continue
		}
		d := m.Presentation.Delivery
		if d.CarrierTurnID == "" {
			carrierReceipt = &d
		}
		if d.ProcessedAt == nil || d.QueuedAt == nil || !d.QueuedAt.Equal(m.CreatedAt) {
			t.Fatalf("delivery times: %+v", d)
		}
		for _, old := range before.Messages {
			if old.ID == m.ID && m.Revision <= old.Revision {
				t.Fatalf("queued message %s was not invalidated", m.Text)
			}
		}
	}
	if carrierReceipt == nil {
		t.Fatal("missing carrier receipt")
	}
	followers := 0
	for _, m := range after.Messages {
		if m.Presentation != nil && m.Presentation.Delivery.CarrierTurnID != "" {
			followers++
			if !m.Presentation.Delivery.ProcessedAt.Equal(*carrierReceipt.ProcessedAt) {
				t.Fatal("follower receipt differs from carrier")
			}
		}
	}
	if followers != 1 {
		t.Fatalf("batch followers = %d", followers)
	}
}
