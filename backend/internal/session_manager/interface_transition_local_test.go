//go:build ao_local

package sessionmanager

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type stableAfterStopAgent struct {
	transitionAgent
	runtime *transitionRuntime
	calls   atomic.Int64
}

func (a *stableAfterStopAgent) NativeConversationID(ctx context.Context, session ports.SessionRef, mode domain.SessionMode, id string) (string, bool, error) {
	if a.calls.Add(1) > 1 && a.runtime.destroyed == 0 {
		return "", false, errors.New("native history is busy while CLI is alive")
	}
	return a.transitionAgent.NativeConversationID(ctx, session, mode, id)
}
func TestLocalTerminalStopsBeforeHistoryStabilityProbe(t *testing.T) {
	manager, store, runtime, chat, _ := newTransitionManager(t, domain.SessionModeTUI)
	useFastInterfaceTransitionTimings(manager)
	agent := &stableAfterStopAgent{runtime: runtime}
	manager.agents = singleAgent{agent: agent}
	transition, err := manager.StartInterfaceTransition(t.Context(), "session-1", domain.SessionModeChat, domain.SessionInterfaceTransitionDrain, domain.SessionInterfaceTransitionHistoryStrict)
	if err != nil {
		t.Fatal(err)
	}
	settled := awaitTransition(t, store, transition.ID)
	if settled.Phase != domain.SessionInterfaceTransitionCompleted {
		t.Fatalf("transition=%+v", settled)
	}
	if runtime.destroyed != 1 || agent.calls.Load() < 2 || chat.start.ProviderConversationID != "native-1" {
		t.Fatalf("stops=%d probes=%d native=%s", runtime.destroyed, agent.calls.Load(), chat.start.ProviderConversationID)
	}
}
func TestLocalStopFirstRestoresTerminalWhenChatStartFails(t *testing.T) {
	manager, store, runtime, chat, _ := newTransitionManager(t, domain.SessionModeTUI)
	useFastInterfaceTransitionTimings(manager)
	chat.startErr = errors.New("provider failed to resume")
	transition, err := manager.StartInterfaceTransition(t.Context(), "session-1", domain.SessionModeChat, domain.SessionInterfaceTransitionDrain, domain.SessionInterfaceTransitionHistoryStrict)
	if err != nil {
		t.Fatal(err)
	}
	settled := awaitTransition(t, store, transition.ID)
	if settled.Phase != domain.SessionInterfaceTransitionFailed || settled.ErrorCode != "TARGET_RESUME_FAILED" {
		t.Fatalf("transition=%+v", settled)
	}
	if store.sessions["session-1"].Mode != domain.SessionModeTUI || runtime.created != 1 {
		t.Fatalf("terminal not restored; created=%d", runtime.created)
	}
}
