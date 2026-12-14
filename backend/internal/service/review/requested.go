package review

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
)

// WithReviewTargetResolver connects verified review attachment without implementation ownership.
func WithReviewTargetResolver(resolve func(context.Context, domain.SessionID, string, string, bool) (domain.ReviewRequest, error)) Option {
	return func(s *Service) { s.requestReview = resolve }
}

// Only persisted requests enter this dispatcher. Head observations never do.
func (s *Service) reconcileRequestedReviews(ctx context.Context) error {
	store, ok := s.store.(ports.ReviewTargetStore)
	if !ok {
		return nil
	}
	requests, err := store.ListPendingReviewRequests(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, req := range requests {
		if !domain.PRReviewWorkflowEnabled {
			failures = append(failures, store.FailReviewRequest(ctx, req.ID, "cancelled", "PR Review workflow is temporarily disabled"))
			continue
		}
		rec, found, err := s.store.GetSession(ctx, req.TaskID)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !found || rec.IsTerminated || !rec.TaskType.Eligibility().RequestedPRReview {
			failures = append(failures, store.FailReviewRequest(ctx, req.ID, "cancelled", "Task no longer permits review execution"))
			continue
		}
		if rec.ProvisionState == domain.SessionProvisionFailed {
			failures = append(failures, store.FailReviewRequest(ctx, req.ID, "failed", "Task workspace preparation failed"))
			continue
		}
		if (rec.ClientRequestID != "" && !rec.ClientRequestCommitted) || rec.ExecutionBlocked() || rec.ProvisionState.IsProvisioning() || rec.IsTaskPreparation || rec.Metadata.WorkspacePath == "" {
			continue
		}
		_, err = s.engineTrigger(ctx, req.TaskID, reviewcore.TriggerOptions{RequestedReview: &req, Source: domain.ReviewTriggerManual, Rerun: true})
		if errors.Is(err, domain.ErrTaskUnsettled) || errors.Is(err, domain.ErrTaskCostLimitReached) || errors.Is(err, domain.ErrTaskOperationActive) || errors.Is(err, domain.ErrTaskExecutionClosed) {
			continue
		}
		if err != nil {
			// A durable run, if created, owns the outcome. Never launch another attempt
			// for this request even after launch failure or uncertain process startup.
			failures = append(failures, store.FailReviewRequest(ctx, req.ID, "failed", err.Error()))
		}
	}
	return errors.Join(failures...)
}
func (s *Service) cancelPendingReviews(ctx context.Context, id domain.SessionID) error {
	store, ok := s.store.(ports.ReviewTargetStore)
	if !ok {
		return nil
	}
	requests, err := store.ListPendingReviewRequests(ctx)
	if err != nil {
		return err
	}
	for _, req := range requests {
		if req.TaskID == id {
			if err := store.FailReviewRequest(ctx, req.ID, "cancelled", "Review cancelled"); err != nil {
				return err
			}
		}
	}
	return nil
}
