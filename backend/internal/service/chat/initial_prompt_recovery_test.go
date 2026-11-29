package chat_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestAttributedInitialPromptRecovery(t *testing.T) {
	for _, queued := range []bool{false, true} {
		for _, recovery := range []string{"retry", "auto_resume"} {
			name := "immediate/" + recovery
			if queued {
				name = "queued/" + recovery
			}
			t.Run(name, func(t *testing.T) {
				h := newHarness(t)
				ctx := t.Context()
				sender, err := h.st.CreateSession(ctx, domain.SessionRecord{ProjectID: testProject, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, DisplayName: "Parent", CreatedAt: h.now(), UpdatedAt: h.now()})
				if err != nil {
					t.Fatal(err)
				}
				conversation, err := h.st.CreateConversation(ctx, "parent", domain.ConversationScopeSession, testProject, sender.ID, h.now())
				if err != nil {
					t.Fatal(err)
				}
				child, found, err := h.st.GetSession(ctx, testSession)
				if err != nil || !found {
					t.Fatalf("child: found=%v err=%v", found, err)
				}
				if queued {
					if _, err := h.st.SetSessionProvisionState(ctx, testSession, domain.SessionProvisionProvisioning, "", h.now()); err != nil {
						t.Fatal(err)
					}
				}
				metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "spawn:"+string(child.ID), domain.MessagePurpose{Intent: domain.MessageIntentTaskStartRequest}, domain.SessionMessageIdentity(sender))
				metadata.Sender = &metadata.Emitter
				recipient := domain.SessionMessageIdentity(child)
				metadata.Recipient = &recipient
				const brief = "Implement the assigned task"
				id, err := h.svc.InitialChatPrompt(ctx, testSession, brief, metadata, queued)
				if err != nil {
					t.Fatal(err)
				}
				if queued {
					if _, err := h.st.SetSessionProvisionState(ctx, testSession, domain.SessionProvisionReady, "", h.now()); err != nil {
						t.Fatal(err)
					}
					if err := h.svc.DrainQueued(ctx, testSession); err != nil {
						t.Fatal(err)
					}
				}
				turn, err := h.st.TurnByID(ctx, id)
				if err != nil || turn.ProviderTurnID == "" {
					t.Fatalf("opening turn=%+v err=%v", turn, err)
				}
				outgoing, err := h.st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil || len(outgoing.Activities) != 1 {
					t.Fatalf("outgoing=%+v err=%v", outgoing.Activities, err)
				}
				var detail domain.OutgoingMessageDetail
				if err := json.Unmarshal(outgoing.Activities[0].Detail, &detail); err != nil {
					t.Fatal(err)
				}
				if detail.State != "sent" || detail.Text != brief || !reflect.DeepEqual(detail.MessageMetadata, metadata) {
					t.Fatalf("opening attribution/acceptance=%+v", detail)
				}
				failure := "temporary provider failure"
				if recovery == "auto_resume" {
					failure = timedUsageLimit
				}
				h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateFailed, Err: errors.New(failure)})
				failedTurnSnapshot(t, h, id)
				if recovery == "retry" {
					for range 2 {
						if _, err := h.svc.RetryTurn(ctx, testSession, id); err != nil {
							t.Fatalf("retry attributed opening prompt: %v", err)
						}
					}
				} else {
					if err := h.svc.SetTurnAutoResume(ctx, testSession, id, true); err != nil {
						t.Fatalf("schedule attributed opening prompt: %v", err)
					}
					if err := h.svc.ResumeUsageLimitedTurns(ctx); err != nil {
						t.Fatal(err)
					}
					if len(h.conv.sentMessages()) != 1 {
						t.Fatal("resumed before reset")
					}
					h.advance(time.Minute)
					for range 2 {
						if err := h.svc.ResumeUsageLimitedTurns(ctx); err != nil {
							t.Fatal(err)
						}
					}
				}
				sent := h.conv.sentMessages()
				if len(sent) != 2 || sent[1].Text != sent[0].Text {
					t.Fatalf("provider sends=%+v, want exactly one replay of original input", sent)
				}
				after := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(s.Turns) == 2 })
				original, _ := turnByID(after, id)
				if original.State != domain.TurnStateFailed || original.ErrorMessage != failure || (original.UsageLimit != nil && original.UsageLimit.AutoResume) {
					t.Fatalf("original failure/consent=%+v", original)
				}
				retryID, found, err := h.st.RetryTurnIDForSource(ctx, h.ctrl.ConversationID(), id)
				if err != nil || !found || retryID == id {
					t.Fatalf("retry identity=%q found=%v err=%v", retryID, found, err)
				}
				for _, msg := range after.Messages {
					if msg.TurnID == id && !reflect.DeepEqual(msg.MessageMetadata, metadata) {
						t.Fatalf("lost original author: %+v", msg)
					}
				}
				outgoingAfter, err := h.st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil || !reflect.DeepEqual(outgoing.Activities, outgoingAfter.Activities) {
					t.Fatalf("retry changed/duplicated accepted outgoing activity: %+v err=%v", outgoingAfter.Activities, err)
				}
			})
		}
	}
}
