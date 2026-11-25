package daemon

import (
	"errors"
	"fmt"
	"testing"

	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

func TestWorkQueueDefersUnpublishedChatController(t *testing.T) {
	err := coordinationDeliveryError(fmt.Errorf("send startup: %w", chatsvc.ErrNoController))
	if !errors.Is(err, coordinationsvc.ErrDeliveryDeferred) {
		t.Fatal("fresh async controller was reported as a failed assignment", err)
	}
}
