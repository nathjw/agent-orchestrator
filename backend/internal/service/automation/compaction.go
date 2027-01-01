package automation

import (
	"context"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type compactionStore interface {
	AdvanceAutomationCompaction(context.Context, domain.AutomationRun, time.Time, *domain.CheckpointCompaction) (domain.CheckpointCompaction, domain.CompactionTarget, bool, error)
}

type compactionAgent interface {
	AutomationCompaction(context.Context, domain.SessionRecord, domain.CompactionTarget, bool) (string, error)
}

// Leave the scheduler claim and the ordinary controller alive until both the
// marker and the successful provider turn have committed. A lost start reply
// is indistinguishable from an accepted request. Never retry that effect.
func (s *Service) compactCandidate(ctx context.Context, run domain.AutomationRun, rec domain.SessionRecord, now time.Time) (string, error) {
	st, ok := s.store.(compactionStore)
	agent, available := s.agents.(compactionAgent)
	if !ok || !available {
		return "failed", nil
	}
	op, target, start, err := st.AdvanceAutomationCompaction(ctx, run, now, nil)
	if err != nil || op.Status != "compacting" {
		return op.Status, err
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	turn, err := agent.AutomationCompaction(probe, rec, target, start)
	switch {
	case err == nil && !start && turn != "":
		if target.CompletedTurnID != "" && target.CompletedTurnID != turn {
			op.Status = "failed"
		} else {
			op.Status, op.Recovered, op.ProviderTurnID = "compacted", target.CompletedTurnID == "", turn
		}
	case errors.Is(err, domain.ErrSessionChanged), errors.Is(err, domain.ErrCheckpointMissing), errors.Is(err, ports.ErrChatCapabilityUnavailable), errors.Is(err, ports.ErrAgentAccountSignedOut):
		op.Status = "failed"
	case !start && !now.Before(op.StartedAt.Add(5*time.Minute)):
		// Timeout is a failure to verify. Still require normal confirmed stop.
		op.Status = "failed"
	default:
		return "compacting", nil
	}
	saved, _, _, err := st.AdvanceAutomationCompaction(ctx, run, now, &op)
	return saved.Status, err
}
