package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// AdmitReviewChatRetirement records admission if ownership and durable work still match.
func (s *Store) AdmitReviewChatRetirement(ctx context.Context, id, generation, host string, now time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.AdmitReviewChatRetirement(ctx, gen.AdmitReviewChatRetirementParams{
		ReviewID: id, Generation: generation, HostIdentity: host, RetryAt: now,
	})
	return n == 1, err
}

// GetReviewChatRetirement returns only the current generation's admitted operation.
func (s *Store) GetReviewChatRetirement(ctx context.Context, id string) (domain.ReviewChatRetirement, bool, error) {
	r, err := s.qr.GetReviewChatRetirement(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewChatRetirement{}, false, nil
	}
	return domain.ReviewChatRetirement{ReviewID: r.ReviewID, ControllerGeneration: r.ControllerGeneration,
		HostIdentity: r.HostIdentity, Attempts: r.Attempts, RetryAt: r.RetryAt, State: r.State, LastError: r.LastError}, err == nil, err
}

// ClaimReviewChatRetirement leases one attempt against the expected host and attempt count.
func (s *Store) ClaimReviewChatRetirement(ctx context.Context, r domain.ReviewChatRetirement, now, retryAt time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.ClaimReviewChatRetirement(ctx, gen.ClaimReviewChatRetirementParams{
		ReviewID: r.ReviewID, Generation: r.ControllerGeneration, HostIdentity: r.HostIdentity,
		Attempts: r.Attempts, Now: now, NextRetryAt: retryAt,
	})
	return n == 1, err
}

// FinishReviewChatRetirement records an outcome only for the still-current leased attempt.
func (s *Store) FinishReviewChatRetirement(ctx context.Context, r domain.ReviewChatRetirement, state, message string, now time.Time) (applied bool, err error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	err = s.inTx(ctx, "record reviewer retirement outcome", func(q *gen.Queries) error {
		n, err := q.FinishReviewChatRetirement(ctx, gen.FinishReviewChatRetirementParams{
			ReviewID: r.ReviewID, Generation: r.ControllerGeneration, HostIdentity: r.HostIdentity,
			Attempts: r.Attempts, State: state, LastError: message,
		})
		if err != nil || n != 1 {
			return err
		}
		applied = true
		if state == "failed" || state == "confirmed" {
			_, err = q.RecordReviewChatControllerError(ctx, gen.RecordReviewChatControllerErrorParams{
				ID: r.ReviewID, ControllerError: message, UpdatedAt: now,
			})
		}
		return err
	})
	return applied, err
}

// CancelReviewChatRetirement revokes the specified generation's shutdown admission.
func (s *Store) CancelReviewChatRetirement(ctx context.Context, id, generation string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.CancelReviewChatRetirement(ctx, gen.CancelReviewChatRetirementParams{ReviewID: id, ControllerGeneration: generation})
}
