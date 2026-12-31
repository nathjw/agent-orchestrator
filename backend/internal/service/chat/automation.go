package chat

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// AutomationDriver never falls back to an ordinary driver or persistent host.
func (s *Service) AutomationDriver(ctx context.Context, harness domain.AgentHarness) (ports.AutomationChatDriver, error) {
	if s.drivers == nil || !s.drivers.SupportsChat(harness) {
		return nil, fmt.Errorf("%s Chat is unavailable on this host", harness)
	}
	driver, err := s.drivers.Driver(harness)
	if err != nil {
		return nil, err
	}
	isolated := s.automationDrivers[harness]
	if isolated == nil {
		isolated, _ = driver.(ports.AutomationChatDriver)
	}
	if isolated == nil || driver.Harness() != harness {
		return nil, fmt.Errorf("%s Chat cannot enforce automation isolation on this host", harness)
	}
	if err := isolated.PreflightAutomation(ctx); err != nil {
		return nil, fmt.Errorf("%s Chat automation isolation unavailable: %w", harness, err)
	}
	return isolated, nil
}
