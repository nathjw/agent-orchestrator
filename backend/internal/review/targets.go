package review

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Review reads have their own association; ownership readers remain unchanged.
func (e *Engine) reviewPRs(ctx context.Context, id domain.SessionID) ([]domain.PullRequest, error) {
	worker, found, err := e.sessions.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if found && worker.TaskType.Eligibility().RequestedPRReview {
		store, ok := e.store.(ports.ReviewTargetStore)
		if !ok {
			return nil, nil
		}
		target, found, err := store.GetReviewTarget(ctx, id)
		if err != nil || !found {
			return nil, err
		}
		return []domain.PullRequest{target.PR}, nil
	}
	return e.prs.ListPRsBySession(ctx, id)
}

// Restoring a native conversation must retain the independent role and its saved
// publication policy. An idle surface with no request is internal-only.
func (e *Engine) restoredReviewPolicy(ctx context.Context, worker domain.SessionRecord, spec LaunchSpec) (LaunchSpec, error) {
	if !worker.TaskType.Eligibility().RequestedPRReview {
		return spec, nil
	}
	spec.Independent, spec.InternalOnly = true, true
	store, ok := e.store.(ports.ReviewTargetStore)
	if !ok {
		return spec, ErrInvalid
	}
	for _, run := range spec.PreviousRuns {
		id := run.ID
		if run.ParentRunID != "" {
			id = run.ParentRunID
		}
		req, found, err := store.GetReviewRequest(ctx, id)
		if err != nil {
			return spec, err
		}
		if found {
			spec.InternalOnly = !req.Publish
			spec.ReviewBrief = req.Brief
			return spec, nil
		}
	}
	return spec, nil
}
