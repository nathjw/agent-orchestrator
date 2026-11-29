package chat_test

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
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
