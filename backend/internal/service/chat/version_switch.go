package chat

import (
	"context"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// WaitForWake returns once no wake of id is in flight. Installer recovery
// holds its permit until the provider has started and drained queued messages.
func (s *Service) WaitForWake(ctx context.Context, id domain.SessionID) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.wakeMu.Lock()
		waking := s.backgroundWakes[id] || s.wakeRuns[id] != nil
		s.wakeMu.Unlock()
		if !waking {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
