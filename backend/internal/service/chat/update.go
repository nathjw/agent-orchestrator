package chat

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// UpdateIdle reports every obstacle to proving quiescence. Only an empty
// inventory permits an update. Never start, reconnect or stop a provider here.
func (s *Service) UpdateIdle(ctx context.Context, expected domain.UpdateOwners) []domain.UpdateBlocker {
	var found domain.UpdateFindings
	add := func(b domain.UpdateBlocker, kind, state string) {
		b.Kind, b.Probe, b.EvaluatedAt = kind, state, time.Now().UnixMilli()
		found.Add(b)
	}
	if m := s.sides; m != nil {
		m.mu.Lock()
		sides, err := m.store.ListOpenSidesForRun(ctx, m.runID)
		if err != nil {
			add(domain.UpdateBlocker{}, "side-chat", "probe-error")
		}
		seen := make(map[string]bool)
		for _, side := range sides {
			b := expected[domain.SessionConversationOwner(side.SessionID)]
			b.ID, b.SessionID, b.Harness = side.ID, string(side.SessionID), string(side.Harness)
			add(b, "side-chat", "open")
			seen[side.ID] = true
		}
		pending := func(id string) {
			if !seen[id] {
				add(domain.UpdateBlocker{ID: id}, "side-chat", "in-flight")
				seen[id] = true
			}
		}
		for id := range m.restoring {
			pending(id)
		}
		for id := range m.runtimes {
			pending(id)
		}
		if len(m.cleanupWork) > 0 {
			add(domain.UpdateBlocker{}, "side-chat", "cleanup")
		}
		m.mu.Unlock()
	}
	s.mu.RLock()
	controllers := maps.Clone(s.ownerControllers)
	s.mu.RUnlock()
	for _, owner := range orderedOwners(expected) {
		b := expected[owner]
		if controllers[owner] == nil {
			add(b, "provider", "missing-owner")
		}
	}
	for _, owner := range orderedOwners(controllers) {
		c := controllers[owner]
		b, known := expected[owner]
		if !known {
			b.SessionID, b.ReviewID, b.Harness = string(c.sessionID), c.reviewID, string(c.harness)
			b.ProjectID = string(c.conversation.ProjectID)
		}
		if state := c.updateIdle(ctx); state != "" {
			add(b, "provider", state)
		}
	}
	s.mu.RLock()
	if !maps.Equal(controllers, s.ownerControllers) {
		add(domain.UpdateBlocker{}, "provider", "inventory-changed")
	}
	s.mu.RUnlock()
	return found.Rows
}

func (c *Controller) updateIdle(ctx context.Context) string {
	if !c.sendMu.TryLock() {
		return "in-flight"
	}
	inspect := func() (string, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.state == ports.ChatControllerBusy {
			return "in-flight", ""
		}
		if c.state != ports.ChatControllerReady {
			return "not-ready", ""
		}
		if c.handoff != controllerHandoffNone || c.pendingTurnID != "" || c.dispatchingTurnID != "" || c.compactionPending || c.operations != 0 {
			return "in-flight", ""
		}
		return "", c.sendingTurnID
	}
	state, previous := inspect()
	if state != "" {
		c.sendMu.Unlock()
		return state
	}
	probe, ok := c.conv.(ports.ChatProviderHibernator)
	if !ok {
		c.sendMu.Unlock()
		return "unsupported"
	}
	if ctx.Err() != nil {
		c.sendMu.Unlock()
		return "unchecked"
	}
	release := c.beginOperation()
	c.sendMu.Unlock()
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Keep the operation counted until I/O actually returns, even if the
	// adapter misses cancellation. A subsequent check cannot start a second one.
	result := make(chan string, 1)
	go func() {
		ready, err := probe.CanHibernate(probeCtx)
		release()
		switch {
		case errors.Is(err, ports.ErrIdleCheckUnsupported):
			result <- "unsupported"
		case errors.Is(err, context.DeadlineExceeded):
			result <- "timeout"
		case err != nil:
			result <- "probe-error"
		case !ready:
			result <- "busy"
		default:
			result <- ""
		}
	}()
	select {
	case <-probeCtx.Done():
		return "timeout"
	case state = <-result:
	}
	if probeCtx.Err() != nil {
		return "timeout"
	}
	if state != "" {
		return state
	}
	if !c.sendMu.TryLock() {
		return "in-flight"
	}
	defer c.sendMu.Unlock()
	state, current := inspect()
	if state != "" {
		return state
	}
	if current != previous {
		return "inventory-changed"
	}
	return ""
}

// Stable samples across refreshes, including hosts beyond the detail limit.
func orderedOwners[V any](owners map[domain.ConversationOwner]V) []domain.ConversationOwner {
	return slices.SortedFunc(maps.Keys(owners), func(a, b domain.ConversationOwner) int {
		if a.Kind != b.Kind {
			return cmp.Compare(a.Kind, b.Kind)
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
