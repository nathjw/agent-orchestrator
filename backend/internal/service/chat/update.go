package chat

import (
	"context"
	"maps"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// UpdateIdle checks all controllers, including reviews and side conversations.
// A durable idle row alone cannot establish provider quiescence.
func (s *Service) UpdateIdle(ctx context.Context, expected []domain.SessionID) bool {
	// Side providers have independent, launch-scoped queues and recovery.
	// An open side can still own work outside the main controller inventory.
	if m := s.sides; m != nil {
		m.mu.Lock()
		sides, err := m.store.ListOpenSidesForRun(ctx, m.runID)
		unsafe := err != nil || len(sides) > 0 || len(m.restoring) > 0 || len(m.runtimes) > 0 || len(m.cleanupWork) > 0
		m.mu.Unlock()
		if unsafe {
			return false
		}
	}
	s.mu.RLock()
	controllers := maps.Clone(s.ownerControllers)
	s.mu.RUnlock()
	live := make(map[domain.SessionID]bool)
	for owner, c := range controllers {
		if !c.updateIdle(ctx) {
			return false
		}
		id := owner.ID
		if owner.Kind == domain.ConversationOwnerReview {
			id = "review-" + id
		}
		live[domain.SessionID(id)] = true
	}
	for _, id := range expected {
		if !live[id] {
			return false
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Equal(controllers, s.ownerControllers)
}

func (c *Controller) updateIdle(ctx context.Context) bool {
	probe, ok := c.conv.(ports.ChatProviderHibernator)
	if !ok || !c.sendMu.TryLock() {
		return false
	}

	idle := func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.state == ports.ChatControllerReady && c.handoff == controllerHandoffNone && c.pendingTurnID == "" && c.dispatchingTurnID == "" && !c.compactionPending && c.operations == 0, c.sendingTurnID
	}
	quiet, previous := idle()
	if !quiet {
		c.sendMu.Unlock()
		return false
	}

	release := c.beginOperation()
	c.sendMu.Unlock()
	ready, err := probe.CanHibernate(ctx)
	release()
	if err != nil || !ready || !c.sendMu.TryLock() {
		return false
	}
	defer c.sendMu.Unlock()
	quiet, current := idle()
	return quiet && previous == current
}
