package chat_test

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

func TestDisabledPromptSuggestionsNeverReadHistoryOrCallProvider(t *testing.T) {
	// No store/reader is wired: disabled suggestions must return before touching
	// history, even if a future wiring change accidentally installs a runner.
	svc := chatsvc.New(chatsvc.Options{PromptSuggestionsDisabled: true})
	svc.SetPromptSuggestionRunner(func(context.Context, domain.SessionID, string, string, string) (string, error) {
		t.Fatal("disabled suggestion called a model")
		return "", nil
	})
	text, err := svc.PromptSuggestion(t.Context(), "any-session", "any-turn")
	if err != nil || text != "" {
		t.Fatalf("disabled suggestion=%q %v", text, err)
	}
}
