package sessioninsights

import (
	"context"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type sessionCostReader interface {
	SessionCost(context.Context, domain.SessionID) (domain.SessionCost, error)
}
type costEntry struct {
	binding string
	value   domain.SessionCost
	at      time.Time
}
type nativeCostCache struct {
	mu      sync.Mutex
	entries map[domain.SessionID]costEntry
}

// Existing host-owned pricing also covers old/archived native sessions. Reads
// have a shared six-second request budget, at most four concurrent helpers and
// a short cache; no agent is resumed and no goroutine outlives this request.
func (s *Service) nativeCosts(ctx context.Context, records []domain.SessionRecord) map[domain.SessionID]domain.SessionCost {
	out := map[domain.SessionID]domain.SessionCost{}
	reader, ok := s.native.(sessionCostReader)
	if !ok {
		return out
	}
	s.costs.mu.Lock()
	if s.costs.entries == nil {
		s.costs.entries = map[domain.SessionID]costEntry{}
	}
	now := time.Now()
	pending := []domain.SessionID{}
	bindings := map[domain.SessionID]string{}
	for _, rec := range records {
		if rec.Harness != domain.HarnessClaudeCode {
			continue
		}
		binding := rec.Metadata.ProviderConversationID + "\x00" + rec.Metadata.AgentSessionID
		bindings[rec.ID] = binding
		if cached, found := s.costs.entries[rec.ID]; found && cached.binding == binding && now.Sub(cached.at) < 30*time.Second {
			out[rec.ID] = cached.value
		} else {
			pending = append(pending, rec.ID)
		}
	}
	// Bound resident metadata even for hosts with a large archive.
	if len(s.costs.entries) > 4096 {
		for id, entry := range s.costs.entries {
			if now.Sub(entry.at) > time.Minute {
				delete(s.costs.entries, id)
			}
		}
	}
	s.costs.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	jobs := make(chan domain.SessionID)
	var workers sync.WaitGroup
	var resultMu sync.Mutex
	for range 4 {
		workers.Go(func() {
			for id := range jobs {
				if ctx.Err() != nil {
					return
				}
				value, err := reader.SessionCost(ctx, id)
				if err != nil {
					continue
				}
				resultMu.Lock()
				out[id] = value
				resultMu.Unlock()
				s.costs.mu.Lock()
				s.costs.entries[id] = costEntry{binding: bindings[id], value: value, at: time.Now()}
				s.costs.mu.Unlock()
			}
		})
	}
loop:
	for _, id := range pending {
		select {
		case jobs <- id:
		case <-ctx.Done():
			break loop
		}
	}
	close(jobs)
	workers.Wait()
	return out
}
