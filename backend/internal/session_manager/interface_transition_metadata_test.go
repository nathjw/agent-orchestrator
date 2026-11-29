package sessionmanager

import (
	"context"
	"encoding/json"
	"errors"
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

func TestTransitionRequeuePreservesUnconfirmedNativeAttempt(t *testing.T) {
	for _, outcome := range []string{"late_receipt", "rollback_to_tui", "chat_unconfirmed", "chat_accepted"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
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
			createSession := func(mode domain.SessionMode) domain.SessionRecord {
				t.Helper()
				rec, err := st.CreateSession(ctx, domain.SessionRecord{
					ProjectID: "proj", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode,
					Mode: mode, CreatedAt: now, UpdatedAt: now, FirstSignalAt: now,
					Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now},
					Metadata: domain.SessionMetadata{RuntimeLaunchID: "original-launch"},
				})
				if err != nil {
					t.Fatal(err)
				}
				return rec
			}
			sender, recipient := createSession(domain.SessionModeChat), createSession(domain.SessionModeTUI)
			conversation, err := st.CreateConversation(ctx, "sender", domain.ConversationScopeSession, "proj", sender.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			outgoing := func(state string) domain.ConversationActivity {
				t.Helper()
				snapshot, err := st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil || len(snapshot.Activities) != 1 {
					t.Fatalf("sender activities=%+v err=%v", snapshot.Activities, err)
				}
				a := snapshot.Activities[0]
				var d domain.OutgoingMessageDetail
				if err := json.Unmarshal(a.Detail, &d); err != nil {
					t.Fatal(err)
				}
				if d.State != state || d.RuntimeLaunchID != "original-launch" || d.DeliveryMode != "native" {
					t.Fatalf("lost attempted state or launch: %+v", d)
				}
				return a
			}
			createTransition := func(id string) domain.SessionInterfaceTransition {
				t.Helper()
				tr, created, err := st.CreateSessionInterfaceTransition(ctx, domain.SessionInterfaceTransition{
					ID: id, SessionID: recipient.ID, SourceMode: domain.SessionModeTUI, TargetMode: domain.SessionModeChat,
					Policy: domain.SessionInterfaceTransitionDrain, HistoryPolicy: domain.SessionInterfaceTransitionHistoryStrict,
					Phase: domain.SessionInterfaceTransitionRequested, CreatedAt: now, UpdatedAt: now,
				})
				if err != nil || !created {
					t.Fatalf("create transition: %v %v", created, err)
				}
				return tr
			}
			failTransition := func(tr domain.SessionInterfaceTransition) {
				t.Helper()
				if changed, err := st.AdvanceSessionInterfaceTransition(ctx, tr.ID, tr.Phase, domain.SessionInterfaceTransitionFailed, "native", "", "", now); err != nil || !changed {
					t.Fatalf("fail transition: %v %v", changed, err)
				}
			}
			pending := func(id string, count int) {
				t.Helper()
				messages, err := st.ListPendingSessionInterfaceTransitionMessages(ctx, id)
				if err != nil || len(messages) != count {
					t.Fatalf("pending %s: %+v err=%v", id, messages, err)
				}
			}
			messenger := &fakeMessenger{err: ErrDeliveryUnconfirmed}
			manager := New(Deps{Store: st, Messenger: messenger})
			first := createTransition("first")
			if err := manager.send(ctx, recipient.ID, "original instruction", "stable-delivery", ports.MessageDeliveryOptions{SenderSessionID: string(sender.ID)}); err != nil {
				t.Fatal(err)
			}
			failTransition(first)
			if err := manager.deliverTransitionMessages(ctx, first); !errors.Is(err, ErrDeliveryUnconfirmed) {
				t.Fatalf("first native attempt: %v", err)
			}
			if len(messenger.msgs) != 1 {
				t.Fatalf("native writes=%d", len(messenger.msgs))
			}
			pending(first.ID, 1)
			original := outgoing("unconfirmed")

			second := createTransition("second")
			if err := manager.deliverTransitionMessages(ctx, first); err != nil {
				t.Fatalf("requeue during second transition: %v", err)
			}
			pending(first.ID, 0)
			pending(second.ID, 1)
			if requeued := outgoing("unconfirmed"); !reflect.DeepEqual(requeued, original) {
				t.Fatalf("requeue changed attempted activity: before=%+v after=%+v", original, requeued)
			}

			if outcome == "late_receipt" || outcome == "rollback_to_tui" {
				// Keep later human input behind the original uncertain attempt.
				if err := manager.send(ctx, recipient.ID, "human followup", "human-followup", ports.MessageDeliveryOptions{AuthoredByUser: true}); err != nil {
					t.Fatal(err)
				}
				pending(second.ID, 2)
			}

			if outcome == "chat_unconfirmed" || outcome == "chat_accepted" {
				state := "unconfirmed"
				if outcome == "chat_accepted" {
					// Acceptance can arrive before the old outbox is acknowledged.
					rec, _, err := st.GetSession(ctx, recipient.ID)
					if err != nil {
						t.Fatal(err)
					}
					if applied, err := st.UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(ctx, rec, rec.Revision, "stable-delivery"); err != nil || !applied {
						t.Fatalf("native receipt: %v %v", applied, err)
					}
					state = "sent"
				}
				beforeMove := outgoing(state)
				recipientConversation, err := st.CreateConversation(ctx, "recipient", domain.ConversationScopeSession, "proj", recipient.ID, now)
				if err != nil {
					t.Fatal(err)
				}
				if changed, err := st.CommitSessionControllerEpoch(ctx, recipient.ID, domain.SessionModeTUI, domain.SessionModeChat, "native", now); err != nil || !changed {
					t.Fatalf("commit Chat epoch: %v %v", changed, err)
				}
				if changed, err := st.AdvanceSessionInterfaceTransition(ctx, second.ID, second.Phase, domain.SessionInterfaceTransitionCompleted, "native", "", "", now); err != nil || !changed {
					t.Fatalf("complete transition: %v %v", changed, err)
				}
				rec, _, err := st.GetSession(ctx, recipient.ID)
				if err != nil {
					t.Fatal(err)
				}
				if changed, err := st.SetSessionHibernated(ctx, rec.ID, rec.Revision, &now); err != nil || !changed {
					t.Fatalf("hibernate Chat: %v %v", changed, err)
				}
				// A real sleeping Chat would queue an instruction if replay reached it.
				chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, NewID: uuid.NewString})
				manager = New(Deps{Store: st, Messenger: messenger, Chat: transitionMetadataChat{service: chat}})
				if err := manager.deliverTransitionMessages(ctx, second); err != nil {
					t.Fatalf("retired/accepted Chat replay: %v", err)
				}
				pending(second.ID, 0)
				if state == "unconfirmed" {
					// Scheduling exclusion is not acceptance: an explicit replay
					// still refuses the same send identity without another turn.
					if err := manager.send(ctx, recipient.ID, "original instruction", "stable-delivery", ports.MessageDeliveryOptions{SenderSessionID: string(sender.ID)}); !errors.Is(err, ErrDeliveryUnconfirmed) {
						t.Fatalf("direct uncertain replay: %v", err)
					}
				}
				if afterMove := outgoing(state); !reflect.DeepEqual(afterMove, beforeMove) {
					t.Fatalf("Chat changed native evidence: before=%+v after=%+v", beforeMove, afterMove)
				}
				if err := manager.send(ctx, recipient.ID, "conflicting content", "stable-delivery", ports.MessageDeliveryOptions{SenderSessionID: string(sender.ID)}); !errors.Is(err, domain.ErrClientMessageConflict) {
					t.Fatalf("conflicting Chat replay: %v", err)
				}
				snapshot, err := st.LoadConversationSnapshot(ctx, recipientConversation.ID)
				if err != nil || len(snapshot.Messages) != 0 || len(snapshot.Turns) != 0 {
					t.Fatalf("Chat redispatched native instruction: %+v err=%v", snapshot, err)
				}
				if len(messenger.msgs) != 1 {
					t.Fatalf("native writes=%d", len(messenger.msgs))
				}
				return
			}

			if outcome == "rollback_to_tui" {
				if changed, err := st.CommitSessionControllerEpoch(ctx, recipient.ID, domain.SessionModeTUI, domain.SessionModeChat, "native", now); err != nil || !changed {
					t.Fatalf("commit Chat epoch: %v %v", changed, err)
				}
				if changed, err := st.RestoreSessionControllerEpoch(ctx, recipient.ID, domain.SessionModeChat, domain.SessionModeTUI, "native", now); err != nil || !changed {
					t.Fatalf("rollback to TUI: %v %v", changed, err)
				}
				rec, _, err := st.GetSession(ctx, recipient.ID)
				if err != nil {
					t.Fatal(err)
				}
				rec.Metadata.RuntimeLaunchID = "replacement-launch"
				if err := st.UpdateSession(ctx, rec); err != nil {
					t.Fatal(err)
				}
				// Recovery must make the same decision from durable facts after restart.
				if err := st.Close(); err != nil {
					t.Fatal(err)
				}
				st, err = sqlite.Open(dataDir)
				if err != nil {
					t.Fatal(err)
				}
				messenger.err = nil
				manager = New(Deps{Store: st, Messenger: messenger})
			}
			failTransition(second)
			if err := manager.deliverTransitionMessages(ctx, second); outcome == "rollback_to_tui" && err != nil || outcome != "rollback_to_tui" && !errors.Is(err, ErrDeliveryUnconfirmed) {
				t.Fatalf("uncertain replay: %v", err)
			}
			if outcome == "late_receipt" {
				pending(second.ID, 2)
				if len(messenger.msgs) != 1 {
					t.Fatal("same-runtime uncertainty did not preserve input order")
				}
			} else {
				pending(second.ID, 0)
			}
			if current := outgoing("unconfirmed"); !reflect.DeepEqual(current, original) {
				t.Fatalf("retained attempt changed: before=%+v after=%+v", original, current)
			}

			// Exact receipts settle only the original launch; a replacement TUI
			// launch cannot take credit for its predecessor's uncertain write.
			rec, _, err := st.GetSession(ctx, recipient.ID)
			if err != nil {
				t.Fatal(err)
			}
			rec.UpdatedAt = now.Add(time.Minute)
			if applied, err := st.UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(ctx, rec, rec.Revision, "stable-delivery"); err != nil || !applied {
				t.Fatalf("late receipt: %v %v", applied, err)
			}
			if outcome == "late_receipt" {
				messenger.err = nil
				outgoing("sent")
				if err := manager.deliverTransitionMessages(ctx, second); err != nil {
					t.Fatalf("accepted replay: %v", err)
				}
				pending(second.ID, 0)
			} else {
				outgoing("unconfirmed")
			}
			wantWrites := 1
			if outcome == "rollback_to_tui" || outcome == "late_receipt" {
				wantWrites = 2
				if len(messenger.msgs) != wantWrites || messenger.msgs[1] != "human followup" {
					t.Fatalf("retired attempt blocked or replaced human input: %v", messenger.msgs)
				}
			}
			if outcome == "rollback_to_tui" {
				transitions, err := st.ListDeliverableSessionInterfaceTransitions(ctx)
				if err != nil || len(transitions) != 0 {
					t.Fatalf("retired attempt still scheduled: %+v err=%v", transitions, err)
				}
				// Even a stale dispatcher selection must return before readiness or
				// closing human input, both while idle and while the new runtime is busy.
				gate := &transitionInputGate{acquired: make(chan string, 2), released: make(chan string, 2)}
				manager.SetTerminalInputGate(gate)
				for _, state := range []domain.ActivityState{domain.ActivityIdle, domain.ActivityActive} {
					rec, _, err := st.GetSession(ctx, recipient.ID)
					if err != nil {
						t.Fatal(err)
					}
					rec.Metadata.RuntimeHandleID = "replacement-terminal"
					rec.Activity.State = state
					if err := st.UpdateSession(ctx, rec); err != nil {
						t.Fatal(err)
					}
					attemptCtx, cancel := context.WithTimeout(ctx, time.Second)
					err = manager.deliverTransitionMessages(attemptCtx, second)
					cancel()
					if err != nil || len(gate.acquired) != 0 {
						t.Fatalf("retired-only drain touched input/readiness: state=%s err=%v gates=%d", state, err, len(gate.acquired))
					}
				}
				pending(second.ID, 0)
				outgoing("unconfirmed")
			}
			if len(messenger.msgs) != wantWrites {
				t.Fatalf("requeue redispatched retained input: writes=%d want=%d", len(messenger.msgs), wantWrites)
			}
		})
	}
}
