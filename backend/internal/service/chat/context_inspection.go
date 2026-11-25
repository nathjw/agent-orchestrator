package chat

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// InspectLiveContext never admits, wakes or starts a controller. A replaced or
// unavailable provider falls back to recorded inspection data on the caller.
func (s *Service) InspectLiveContext(ctx context.Context, owner domain.ConversationOwner) (ports.ChatUsage, bool) {
	controller, err := s.ControllerForOwner(owner)
	if err != nil || controller.State() == ports.ChatControllerStopped {
		return ports.ChatUsage{}, false
	}
	reader, ok := controller.conv.(ports.ChatContextInspector)
	if !ok {
		return ports.ChatUsage{}, false
	}
	usage, err := reader.InspectContext(ctx)
	if err != nil {
		return ports.ChatUsage{}, false
	}
	current, err := s.ControllerForOwner(owner)
	if err != nil || current != controller {
		return ports.ChatUsage{}, false
	}
	// Retain this measured read independently of the execution projection. The
	// outer live usage row stays under its existing provider-generation fence.
	controller.mu.Lock()
	sampleUsage := controller.usage
	controller.mu.Unlock()
	sampleUsage.ContextUsed, sampleUsage.ContextWindow = usage.ContextUsed, usage.ContextWindow
	controller.recordUsageSample(ctx, usage, sampleUsage)
	return usage, true
}
