package deepseekharness

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDeepSeekReviewerUsesChatAndRejectsWorkerTerminalFallback(t *testing.T) {
	r := New()
	if r.Harness() != domain.ReviewerDeepSeek || r.ReviewChatHarness() != domain.HarnessDeepSeek {
		t.Fatal("wrong native driver")
	}
	inv := ports.ReviewInvocation{Prompt: "independent report", AgentSessionID: "native-id"}
	if _, err := r.ReviewCommand(t.Context(), inv); !errors.Is(err, ports.ErrChatUnsupported) {
		t.Fatalf("terminal launch: %v", err)
	}
	if _, ok, err := r.ReviewRestoreCommand(t.Context(), inv); ok || !errors.Is(err, ports.ErrChatUnsupported) {
		t.Fatalf("terminal restore: %v/%v", ok, err)
	}
	if got, err := r.ReviewMessage(t.Context(), inv); err != nil || got != inv.Prompt {
		t.Fatalf("message=%q error=%v", got, err)
	}
}
