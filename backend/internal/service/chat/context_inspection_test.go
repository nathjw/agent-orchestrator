package chat

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type inspectingConversation struct {
	ports.ChatConversation
	calls int
	read  func()
}

func (c *inspectingConversation) InspectContext(context.Context) (ports.ChatUsage, error) {
	c.calls++
	if c.read != nil {
		c.read()
	}
	return ports.ChatUsage{ContextKnown: true, ContextUsed: 100, ContextWindow: 1000}, nil
}

func TestContextInspectionDoesNotWakeAgentsAndDiscardsAReplacedProvider(t *testing.T) {
	owner := domain.SessionConversationOwner("lead")
	s := &Service{ownerControllers: map[domain.ConversationOwner]*Controller{}}
	if _, ok := s.InspectLiveContext(t.Context(), owner); ok {
		t.Fatal("inspected missing controller")
	}
	provider := &inspectingConversation{}
	c := &Controller{conv: provider, state: ports.ChatControllerReady}
	s.ownerControllers[owner] = c
	u, ok := s.InspectLiveContext(t.Context(), owner)
	if !ok || u.ContextUsed != 100 || provider.calls != 1 || c.State() != ports.ChatControllerReady {
		t.Fatal(u, ok, provider.calls)
	}
	provider.read = func() { s.mu.Lock(); delete(s.ownerControllers, owner); s.mu.Unlock() }
	if _, ok := s.InspectLiveContext(t.Context(), owner); ok {
		t.Fatal("returned replaced provider's context")
	}
	c.state = ports.ChatControllerStopped
	s.ownerControllers[owner] = c
	if _, ok := s.InspectLiveContext(t.Context(), owner); ok || provider.calls != 2 {
		t.Fatal("inspected stopped provider")
	}
}
