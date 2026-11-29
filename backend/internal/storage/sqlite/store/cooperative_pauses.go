package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func pauseFromGen(p gen.CooperativePause) domain.CooperativePause {
	return domain.CooperativePause{ID: p.ID, CallerSessionID: domain.SessionID(p.CallerSessionID), TargetSessionID: domain.SessionID(p.TargetSessionID), Checkpoint: p.Checkpoint, Reason: p.Reason, State: p.State, AcknowledgedTurnID: p.AcknowledgedTurnID, ResumeMessage: p.ResumeMessage, PublishedState: p.PublishedState, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

// GetCooperativePause reads the durable handoff without waking a controller.
func (s *Store) GetCooperativePause(ctx context.Context, id string) (domain.CooperativePause, bool, error) {
	p, err := s.qr.GetCooperativePause(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CooperativePause{}, false, nil
	}
	return pauseFromGen(p), err == nil, err
}

// ReserveCooperativePause atomically binds an ID and one active pause per lead.
func (s *Store) ReserveCooperativePause(ctx context.Context, p domain.CooperativePause) (domain.CooperativePause, error) {
	return taskExecutionWrite(ctx, s, p.TargetSessionID, func(ctx context.Context, q *gen.Queries) (domain.CooperativePause, error) {
		old, err := q.GetCooperativePause(ctx, p.ID)
		if err == nil {
			if old.CallerSessionID != string(p.CallerSessionID) || old.TargetSessionID != string(p.TargetSessionID) || old.Checkpoint != p.Checkpoint || old.Reason != p.Reason {
				return p, apierr.Conflict("PAUSE_ID_CONFLICT", "Pause ID belongs to a different checkpoint", nil)
			}
			return pauseFromGen(old), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return p, err
		}
		rows, err := q.ListCooperativePauses(ctx)
		if err != nil {
			return p, err
		}
		for _, old := range rows {
			if old.TargetSessionID == string(p.TargetSessionID) && old.State != "resumed" && old.State != "cancelled" {
				return p, apierr.Conflict("PAUSE_ALREADY_REQUESTED", "This lead already has an active pause", map[string]any{"pauseId": old.ID})
			}
		}
		err = q.InsertCooperativePause(ctx, gen.InsertCooperativePauseParams{ID: p.ID, ResumeDeliveryID: domain.CoordinationWorkDeliveryID(domain.PauseDeliveryID(p.ID, "resume")), CallerSessionID: string(p.CallerSessionID), TargetSessionID: string(p.TargetSessionID), Checkpoint: p.Checkpoint, Reason: p.Reason, CreatedAt: p.CreatedAt, UpdatedAt: p.CreatedAt})
		p.State = "requested"
		p.UpdatedAt = p.CreatedAt
		return p, err
	})
}

// TransitionCooperativePause uses compare-and-set so late acknowledgements and
// releases cannot alter a newer stage or another pause.
func (s *Store) TransitionCooperativePause(ctx context.Context, p domain.CooperativePause, previous string) error {
	current, err := s.qr.GetCooperativePause(ctx, p.ID)
	if err != nil {
		return err
	}
	if current.TargetSessionID != string(p.TargetSessionID) || current.CallerSessionID != string(p.CallerSessionID) {
		return domain.ErrTaskChanged
	}
	_, err = taskAcknowledgementWrite(ctx, s, p.TargetSessionID, func(ctx context.Context, q *gen.Queries) (struct{}, error) {

		n, err := q.TransitionCooperativePause(ctx, gen.TransitionCooperativePauseParams{ID: p.ID, PreviousState: previous, NextState: p.State, Now: p.UpdatedAt, AcknowledgedTurnID: p.AcknowledgedTurnID, ResumeMessage: p.ResumeMessage})
		if err == nil && n == 0 {
			return struct{}{}, apierr.Conflict("PAUSE_STATE_CHANGED", "Pause changed; inspect its current state", nil)
		}
		return struct{}{}, err
	})
	return err
}

// ListCooperativePauses lists active handoffs and unpublished terminal transitions.
func (s *Store) ListCooperativePauses(ctx context.Context) ([]domain.CooperativePause, error) {
	rows, err := s.qr.ListCooperativePauses(ctx)
	result := make([]domain.CooperativePause, 0, len(rows))
	for _, p := range rows {
		result = append(result, pauseFromGen(p))
	}
	return result, err
}

// PublishCooperativePause records a stage after its idempotent outbox and notice writes.
func (s *Store) PublishCooperativePause(ctx context.Context, id, state string) error {
	p, err := s.qr.GetCooperativePause(ctx, id)
	if err != nil {
		return err
	}
	_, err = taskAcknowledgementWrite(ctx, s, domain.SessionID(p.TargetSessionID), func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		return struct{}{}, q.PublishCooperativePause(ctx, gen.PublishCooperativePauseParams{ID: id, PublishedState: state, State: state})
	})
	return err
}

// CooperativePauseHeld reports an acknowledged checkpoint automation hold.
func (s *Store) CooperativePauseHeld(ctx context.Context, id domain.SessionID) (bool, error) {
	held, err := s.qr.CooperativePauseHeld(ctx, string(id))
	return held, err
}

// CooperativePauseTurn finds the current main Chat turn for a lead.
func (s *Store) CooperativePauseTurn(ctx context.Context, id domain.SessionID) (string, error) {
	turn, err := s.qr.CooperativePauseTurn(ctx, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return turn, err
}

// CooperativePauseTurnEnded checks the acknowledged turn’s durable settlement.
func (s *Store) CooperativePauseTurnEnded(ctx context.Context, id string) (bool, error) {
	ended, err := s.qr.CooperativePauseTurnEnded(ctx, id)
	return ended, err
}

// CooperativePauseConsumesCompletion identifies ordinary callbacks replaced by a pause notice.
func (s *Store) CooperativePauseConsumesCompletion(ctx context.Context, caller, session domain.SessionID, turn string) (bool, error) {
	if turn == "" {
		return false, nil
	}
	consumes, err := s.qr.CooperativePauseConsumesCompletion(ctx, gen.CooperativePauseConsumesCompletionParams{CallerSessionID: string(caller), TargetSessionID: string(session), AcknowledgedTurnID: turn})
	return consumes, err
}

// CooperativePauseInputHeld fences direct automation; queued input is filtered
// by the same durable facts inside the queue claim transaction.
func (s *Store) CooperativePauseInputHeld(ctx context.Context, session domain.SessionID, key string) (bool, error) {
	rows, err := s.qr.ListCooperativePauses(ctx)
	for _, p := range rows {
		if p.TargetSessionID != string(session) {
			continue
		}
		if p.State == "resuming" && key == domain.CoordinationWorkDeliveryID(domain.PauseDeliveryID(p.ID, "resume")) {
			continue
		}
		if p.State == "acknowledged" || p.State == "paused" || p.State == "resuming" {
			return true, err
		}
	}
	return false, err
}

// CooperativePauseActive reports an unreleased checkpoint for queue supervision.
func (s *Store) CooperativePauseActive(ctx context.Context, id domain.SessionID) (bool, error) {
	return s.qr.CooperativePauseActive(ctx, string(id))
}
