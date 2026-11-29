package sessionmanager

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// Only the relay is exercised; the embedded launcher leaves runtime startup unavailable.
type transitionMetadataChat struct {
	*transitionChat
	service *chatsvc.Service
}

func (c transitionMetadataChat) RelaySessionChatTurn(ctx context.Context, id domain.SessionID, text, clientMessageID string, options ports.MessageDeliveryOptions) (string, error) {
	return c.service.RelaySessionChatTurn(ctx, id, text, clientMessageID, options)
}

func TestTransitionOutboxMetadataReachesChatAfterRestart(t *testing.T) {
	for _, name := range []string{"completed", "rolled_back"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dataDir := t.TempDir()
			st, err := sqlite.Open(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			now := time.Now().UTC()
			if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "proj", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			source, target := domain.SessionModeTUI, domain.SessionModeChat
			if name == "rolled_back" {
				source, target = target, source
			}
			rec, err := st.CreateSession(ctx, domain.SessionRecord{
				ProjectID: "proj", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode,
				Mode: source, DisplayName: "Recipient", CreatedAt: now, UpdatedAt: now,
				Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now},
			})
			if err != nil {
				t.Fatal(err)
			}
			sender, err := st.CreateSession(ctx, domain.SessionRecord{
				ProjectID: "proj", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode,
				Mode: domain.SessionModeChat, DisplayName: "Sender", CreatedAt: now, UpdatedAt: now,
			})
			if err != nil {
				t.Fatal(err)
			}
			senderConversation, err := st.CreateConversation(ctx, "sender-conversation", domain.ConversationScopeSession, "proj", sender.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			outgoing := func(want string) string {
				t.Helper()
				snapshot, err := st.LoadConversationSnapshot(ctx, senderConversation.ID)
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				id := ""
				for _, a := range snapshot.Activities {
					var d map[string]any
					_ = json.Unmarshal(a.Detail, &d)
					if d["action"] == "message.outgoing" {
						count++
						id = a.ID
						if d["state"] != want {
							t.Fatalf("outgoing=%v want=%s", d, want)
						}
					}
				}
				if count != 1 {
					t.Fatalf("outgoing count=%d", count)
				}
				return id
			}
			transition, created, err := st.CreateSessionInterfaceTransition(ctx, domain.SessionInterfaceTransition{
				ID: "handoff", SessionID: rec.ID, SourceMode: source, TargetMode: target,
				Policy: domain.SessionInterfaceTransitionDrain, HistoryPolicy: domain.SessionInterfaceTransitionHistoryStrict,
				Phase: domain.SessionInterfaceTransitionRequested, CreatedAt: now, UpdatedAt: now,
			})
			if err != nil || !created {
				t.Fatalf("create transition: created=%v err=%v", created, err)
			}
			purpose := domain.MessagePurpose{Intent: domain.MessageIntentGuidance, Summary: "Keep the existing branch"}
			producer := domain.NewMessageMetadata(domain.MessageSourceResult, "work-wake:request", domain.MessagePurpose{
				Intent: domain.MessageIntentResponseResult, Summary: "Requested turn ended",
			}, domain.DaemonMessageIdentity())
			subject := domain.SessionMessageIdentity(sender)
			producer.Subject = &subject
			producer.RequestID, producer.ReplyTo = "request", "work:request"
			producer.RequestedTurnOutcome = domain.RequestedTurnOutcome("completed")
			inputs := []struct {
				id, text string
				opts     ports.MessageDeliveryOptions
			}{
				{"authored", "Full original guidance\nincluding details", ports.MessageDeliveryOptions{SenderSessionID: string(sender.ID), Purpose: purpose}},
				{"callback", "Full callback content", ports.MessageDeliveryOptions{MessageMetadata: producer}},
				{"human", "[AO completion] user-authored text", ports.MessageDeliveryOptions{AuthoredByUser: true}},
			}
			manager := New(Deps{Store: st})
			for _, input := range inputs {
				if err := manager.send(ctx, rec.ID, input.text, input.id, input.opts); err != nil {
					t.Fatalf("queue %s: %v", input.id, err)
				}
			}
			originalOutgoingID := outgoing("pending")
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			st, err = sqlite.Open(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			// Complete the controller epoch or restore the original Chat epoch.
			changed, err := st.CommitSessionControllerEpoch(ctx, rec.ID, source, target, "native", now)
			if err != nil || !changed {
				t.Fatalf("commit epoch: changed=%v err=%v", changed, err)
			}
			phase := domain.SessionInterfaceTransitionCompleted
			if name == "rolled_back" {
				changed, err = st.RestoreSessionControllerEpoch(ctx, rec.ID, target, source, "native", now)
				if err != nil || !changed {
					t.Fatalf("restore epoch: changed=%v err=%v", changed, err)
				}
				phase = domain.SessionInterfaceTransitionFailed
			}
			changed, err = st.AdvanceSessionInterfaceTransition(ctx, transition.ID, transition.Phase, phase, "native", "", "", now)
			if err != nil || !changed {
				t.Fatalf("settle transition: changed=%v err=%v", changed, err)
			}
			rec, _, err = st.GetSession(ctx, rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			// A sleeping Chat records queued turns without a provider or model call.
			if changed, err := st.SetSessionHibernated(ctx, rec.ID, rec.Revision, &now); err != nil || !changed {
				t.Fatalf("hibernate: changed=%v err=%v", changed, err)
			}
			chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, NewID: uuid.NewString})
			manager = New(Deps{Store: st, Chat: transitionMetadataChat{service: chat}})
			if err := manager.deliverAllTransitionMessages(ctx); err != nil {
				t.Fatalf("replay: %v", err)
			}
			if id := outgoing("sent"); id != originalOutgoingID {
				t.Fatalf("outgoing identity changed: %s -> %s", originalOutgoingID, id)
			}
			conversation, err := st.ConversationForSession(ctx, rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			messages, err := st.ConversationMessages(ctx, conversation.ID)
			if err != nil || len(messages) != len(inputs) {
				t.Fatalf("conversation messages: %+v err=%v", messages, err)
			}
			for i, message := range messages {
				if message.Text != inputs[i].text || message.ClientMessageID != inputs[i].id {
					t.Fatalf("lost original content or identity: %+v", message)
				}
			}
			metadata := messages[0].MessageMetadata
			if metadata == nil || metadata.Intent != purpose.Intent || metadata.Summary != purpose.Summary || metadata.SourceKind != domain.MessageSourceAgent || metadata.Sender == nil || metadata.Sender.SessionID != sender.ID || metadata.Recipient == nil || metadata.Recipient.SessionID != rec.ID {
				t.Fatalf("lost authored purpose or identity: %+v", metadata)
			}
			recipient := domain.SessionMessageIdentity(rec)
			producer.Recipient = &recipient
			if !reflect.DeepEqual(messages[1].MessageMetadata, producer) {
				t.Fatalf("lost producer metadata: got %+v want %+v", messages[1].MessageMetadata, producer)
			}
			if messages[2].MessageMetadata != nil || !messages[2].AuthoredByUser {
				t.Fatalf("legacy human text became agent metadata: %+v", messages[2])
			}
			pending, err := st.ListPendingSessionInterfaceTransitionMessages(ctx, transition.ID)
			if err != nil || len(pending) != 0 {
				t.Fatalf("pending after replay: %+v err=%v", pending, err)
			}
		})
	}
}
