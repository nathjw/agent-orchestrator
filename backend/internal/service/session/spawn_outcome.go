package session

import (
	"context"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

// spawnAcceptance links asynchronous provisioning to the admitted limiter attempt.
type spawnAcceptance struct {
	autoSpawn *autoSpawnAttempt
	deferred  bool
	sessionID domain.SessionID
}
type spawnAcceptanceKey struct{}
type asyncSpawnAttempts struct {
	mu   sync.Mutex
	open map[domain.SessionID]*spawnAcceptance
}
type provisionObserverSetter interface {
	SetProvisionObserver(sessionmanager.ProvisionObserver)
}

func (s *Service) observeProvision(ctx context.Context, rec domain.SessionRecord, state domain.SessionProvisionState, cause error) {
	switch state {
	case domain.SessionProvisionProvisioning:
		s.openAsyncSpawn(ctx, rec)
	case domain.SessionProvisionReady, domain.SessionProvisionFailed:
		s.asyncSpawns.mu.Lock()
		attempt := s.asyncSpawns.open[rec.ID]
		delete(s.asyncSpawns.open, rec.ID)
		s.asyncSpawns.mu.Unlock()
		if attempt != nil {
			s.settleAutoSpawn(attempt.autoSpawn, state == domain.SessionProvisionReady, cause)
		}
	}
}

func (s *Service) openAsyncSpawn(ctx context.Context, rec domain.SessionRecord) {
	acc, ok := ctx.Value(spawnAcceptanceKey{}).(*spawnAcceptance)
	if !ok || acc.sessionID != "" {
		return
	}
	s.asyncSpawns.mu.Lock()
	defer s.asyncSpawns.mu.Unlock()
	if _, exists := s.asyncSpawns.open[rec.ID]; exists {
		return
	}
	acc.deferred, acc.sessionID = true, rec.ID
	if s.asyncSpawns.open == nil {
		s.asyncSpawns.open = map[domain.SessionID]*spawnAcceptance{}
	}
	s.asyncSpawns.open[rec.ID] = acc
}

func (s *Service) abandonAsyncSpawn(acc *spawnAcceptance) {
	s.asyncSpawns.mu.Lock()
	defer s.asyncSpawns.mu.Unlock()
	if s.asyncSpawns.open[acc.sessionID] == acc {
		delete(s.asyncSpawns.open, acc.sessionID)
	}
}
