package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestChatRefusesProviderContextResetCommands(t *testing.T) {
	for _, text := range []string{"/new", " /clear \n", "/NEW title", "/clear\nhello"} {
		t.Run(text, func(t *testing.T) {
			h := newHarness(t)
			for _, msg := range []ports.ChatUserMessage{{Text: text}, {Text: "hello", Content: []ports.ChatContent{{Type: "text", Text: text}}}} {
				if _, err := h.svc.Send(context.Background(), testSession, msg); !errors.Is(err, chatsvc.ErrChatResetCommand) {
					t.Fatalf("Send: %v", err)
				}
				if _, err := h.svc.Steer(context.Background(), testSession, msg); !errors.Is(err, chatsvc.ErrChatResetCommand) {
					t.Fatalf("Steer: %v", err)
				}
			}
		})
	}
}

func TestQueuedEditRejectsResetCommandBeforeDraining(t *testing.T) {
	for _, command := range []string{"/clear", "/new"} {
		t.Run(command, func(t *testing.T) {
			h := newHarness(t)
			ctx := context.Background()
			active, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "active", Origin: domain.MessageOriginHuman})
			if err != nil {
				t.Fatal(err)
			}
			queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "safe queued message", Origin: domain.MessageOriginHuman})
			if err != nil || queued.State != domain.TurnStateQueued {
				t.Fatalf("queue: %+v, %v", queued, err)
			}
			if err := h.svc.EditQueuedTurn(ctx, testSession, queued.ID, chatsvc.QueuedMessageEdit{Text: command}); !errors.Is(err, chatsvc.ErrChatResetCommand) {
				t.Fatalf("edit reset command: %v", err)
			}
			saved, err := h.st.QueuedTurnMessage(ctx, h.ctrl.ConversationID(), queued.ID)
			if err != nil || saved.Text != "safe queued message" || saved.Revision != 0 {
				t.Fatalf("refused edit changed persisted message: %+v, %v", saved, err)
			}
			h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: active.ProviderTurnID, TurnState: domain.TurnStateCompleted})
			h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
				turn, found := turnByID(s, queued.ID)
				return found && turn.State == domain.TurnStateRunning && h.conv.sendCallCount() == 2
			})
			if got := h.conv.sentTexts(); len(got) != 2 || got[0] != "active" || got[1] != "safe queued message" {
				t.Fatalf("SendTurn received %v", got)
			}
		})
	}
}

func TestQueueDrainRejectsRetainedResetCommands(t *testing.T) {
	for _, command := range []string{"/clear", "/new"} {
		for _, tc := range []struct {
			name    string
			origin  domain.MessageOrigin
			content bool
		}{
			{"human text", domain.MessageOriginHuman, false},
			{"retained text block", domain.MessageOriginHuman, true},
			{"automation batch", domain.MessageOriginAutomation, false},
		} {
			t.Run(command+"/"+tc.name, func(t *testing.T) {
				h := newHarness(t)
				ctx := context.Background()
				active, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "active", Origin: domain.MessageOriginHuman})
				if err != nil {
					t.Fatal(err)
				}
				queued, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "original", Origin: tc.origin})
				if err != nil || queued.State != domain.TurnStateQueued {
					t.Fatalf("queue: %+v, %v", queued, err)
				}
				next, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "safe next message", Origin: tc.origin})
				if err != nil || next.State != domain.TurnStateQueued {
					t.Fatalf("next queue: %+v, %v", next, err)
				}
				// Simulate durable input accepted by the older queue-edit path.
				// Only the isolated store is changed; no live agent is involved.
				text, content := command, ""
				if tc.content {
					text = "retained command"
					encoded, err := json.Marshal([]ports.ChatContent{{Type: "text", Text: command}})
					if err != nil {
						t.Fatal(err)
					}
					content = string(encoded)
				}
				if err := h.st.UpdateQueuedTurnMessage(ctx, h.ctrl.ConversationID(), queued.ID, text, content, 0, h.now(), domain.ConversationQueuedEditDelivery{}); err != nil {
					t.Fatal(err)
				}
				if tc.content {
					// A harmless edit must validate text blocks retained from storage.
					if err := h.svc.EditQueuedTurn(ctx, testSession, queued.ID, chatsvc.QueuedMessageEdit{Text: "safe replacement"}); !errors.Is(err, chatsvc.ErrChatResetCommand) {
						t.Fatalf("edit with retained command: %v", err)
					}
				}
				h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: active.ProviderTurnID, TurnState: domain.TurnStateCompleted})
				snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
					blocked, found := turnByID(s, queued.ID)
					followup, nextFound := turnByID(s, next.ID)
					return found && blocked.State == domain.TurnStateFailed && nextFound && followup.State == domain.TurnStateRunning && h.conv.sendCallCount() == 2
				})
				blocked, _ := turnByID(snapshot, queued.ID)
				if !strings.Contains(blocked.ErrorMessage, chatsvc.ErrChatResetCommand.Error()) {
					t.Fatalf("failed queued turn has no command refusal: %+v", blocked)
				}
				if got := h.conv.sentTexts(); len(got) != 2 || got[0] != "active" || got[1] != "safe next message" {
					t.Fatalf("SendTurn received %v", got)
				}
			})
		}
	}
}

type retainedResetRetryStore struct {
	chatsvc.Store
	command string
}

func (s *retainedResetRetryStore) RetryPrompt(ctx context.Context, conversationID, turnID string) (domain.RetryPrompt, error) {
	prompt, err := s.Store.RetryPrompt(ctx, conversationID, turnID)
	// Simulate provider input retained by an older daemon, independently of
	// the harmless transcript text that the current intake already validated.
	prompt.ProviderInputText = s.command
	return prompt, err
}

func TestRetryRefusesRetainedResetProviderInput(t *testing.T) {
	for _, command := range []string{"/clear", "/new"} {
		t.Run(command, func(t *testing.T) {
			h := newHarnessWithConversationAndStore(t, nil, func(st *store.Store) chatsvc.Store {
				return &retainedResetRetryStore{Store: st, command: command}
			})
			ctx := context.Background()
			original, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "original safe prompt", Origin: domain.MessageOriginHuman})
			if err != nil {
				t.Fatal(err)
			}
			h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: original.ProviderTurnID, TurnState: domain.TurnStateFailed})
			failedTurnSnapshot(t, h, original.ID)
			if _, err := h.svc.RetryTurn(ctx, testSession, original.ID); !errors.Is(err, chatsvc.ErrChatResetCommand) {
				t.Fatalf("retry retained reset input: %v", err)
			}
			retryID, found, err := h.st.RetryTurnIDForSource(ctx, h.ctrl.ConversationID(), original.ID)
			if err != nil || !found {
				t.Fatalf("retry receipt: %q, %v, %v", retryID, found, err)
			}
			refused, err := h.st.TurnByID(ctx, retryID)
			if err != nil || refused.State != domain.TurnStateFailed {
				t.Fatalf("refused replay left a dispatchable turn: %+v, %v", refused, err)
			}
			if got := h.conv.sentTexts(); h.conv.sendCallCount() != 1 || len(got) != 1 || got[0] != "original safe prompt" {
				t.Fatalf("SendTurn received reset replay: %v", got)
			}
		})
	}
}

func TestSkillsExcludeProviderContextResetCommands(t *testing.T) {
	conv := &skillfulConversation{fakeConversation: newFakeConversation(), skills: []ports.ChatSkill{{Name: "new"}, {Name: "clear"}, {Name: "compact"}, {Name: "review"}}}
	h := newHarnessWithConversation(t, conv)
	skills, err := h.svc.Skills(context.Background(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || skills[0].Name != "compact" || skills[1].Name != "review" {
		t.Fatalf("skills: %+v", skills)
	}
}
