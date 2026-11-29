package store_test

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestQueuedMessageMetadataPreservesSourcesAndContent(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "", domain.MessagePurpose{Intent: domain.MessageIntentGuidance, Summary: "Keep this"}, domain.MessageIdentity{Kind: "session", SessionID: "sender", DisplayName: "At send time"})
	msg := domain.ConversationMessage{ID: "metadata-message", Text: "Full original text", ClientMessageID: "metadata-client", Origin: domain.MessageOriginAutomation, MessageMetadata: metadata, DeliveryContentJSON: `[{"type":"image","mimeType":"image/png","data":"keep"}]`}
	if created, err := s.AppendUserMessage(t.Context(), conversation, session, "gen-1", msg, "metadata-turn", histClock); err != nil || !created {
		t.Fatal(created, err)
	}
	batch, err := s.ClaimQueuedBatch(t.Context(), conversation, true, 0, histClock)
	if err != nil || len(batch) != 1 {
		t.Fatal(batch, err)
	}
	m := batch[0].MessageMetadata
	if m == nil || m.ID != "metadata-client" || m.Emitter.DisplayName != "At send time" || batch[0].Text != msg.Text || batch[0].DeliveryContentJSON != msg.DeliveryContentJSON {
		t.Fatalf("queued source lost: %+v", batch[0])
	}
	if err := s.BindTurnToProvider(t.Context(), "metadata-turn", "provider", histClock); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadConversationSnapshot(t.Context(), conversation)
	if err != nil || len(snapshot.Messages) != 1 || snapshot.Messages[0].MessageMetadata.JSON() != m.JSON() {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
}
