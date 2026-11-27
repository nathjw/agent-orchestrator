package chat_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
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
