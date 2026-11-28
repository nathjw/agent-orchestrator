package session

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// createdByStore persists created_by for ao.sessions.ended. It is optional so
// focused service fakes need not implement it.
type createdByStore interface {
	RecordSessionCreatedBy(ctx context.Context, id domain.SessionID, createdBy domain.SessionCreator) error
}

// spawnCreatedBy says who caused this spawn. Only daemon-side facts count: an
// explicit unattended source, a schedule occurrence, or the AO session that ran
// `ao spawn` (validated against the store, never trusted from the caller).
func (s *Service) spawnCreatedBy(ctx context.Context, cfg ports.SpawnConfig) domain.SessionCreator {
	switch {
	case cfg.CreatedBy.Valid():
		return cfg.CreatedBy
	case cfg.AutomationRunID != nil:
		return domain.SessionCreatedByScheduled
	case cfg.ParentSessionID != "":
		if s.store != nil {
			if parent, ok, err := s.store.GetSession(ctx, cfg.ParentSessionID); err == nil && ok && parent.Kind != domain.KindOrchestrator {
				return domain.SessionCreatedByAutomation
			}
		}
		return domain.SessionCreatedByOrchestrator
	default:
		return domain.SessionCreatedByUser
	}
}

func (s *Service) recordCreatedBy(ctx context.Context, id domain.SessionID, createdBy domain.SessionCreator) {
	store, ok := s.store.(createdByStore)
	if !ok || id == "" {
		return
	}
	if err := store.RecordSessionCreatedBy(context.WithoutCancel(ctx), id, createdBy); err != nil && s.logger != nil {
		s.logger.Warn("telemetry: record created_by", "session", id, "err", err)
	}
}
