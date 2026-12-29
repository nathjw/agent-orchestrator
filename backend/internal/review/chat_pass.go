package review

import (
	"context"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// AcquireReviewPass serializes a verified chat mutation with triggers,
// workflow reservations and cancellation. Read the catalogue under the same
// worker lock, after the HTTP body (possibly an image) has arrived.
func (e *Engine) AcquireReviewPass(ctx context.Context, reviewID, runID string) (func(), error) {
	run, found, err := e.store.GetReviewRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if !found || run.ReviewID != reviewID {
		return nil, ErrConflict
	}
	release := e.lockWorker(run.SessionID)
	runs, err := e.store.ListReviewRunsBySession(ctx, run.SessionID)
	if err != nil {
		release()
		return nil, err
	}
	if !currentChatPass(runs, reviewID, runID) {
		release()
		return nil, ErrConflict
	}
	return release, nil
}

func currentChatPass(runs []domain.ReviewRun, reviewID, runID string) bool {
	byID := make(map[string]domain.ReviewRun, len(runs))
	for _, run := range runs {
		byID[run.ID] = run
	}
	selected, ok := byID[runID]
	if !ok || selected.ReviewID != reviewID || !chatPassEligible(selected) {
		return false
	}
	root := selected
	if selected.ParentRunID != "" {
		// All internal reports point at the first PR in the parent batch.
		// The primary's own draft is evidence, never a separate destination.
		parent, found := byID[selected.ParentRunID]
		if !found || parent.ParentRunID != "" || parent.ReviewID == reviewID {
			return false
		}
		for _, candidate := range runs {
			if candidate.ParentRunID == "" && sameRound(candidate, parent) &&
				candidate.PRURL == selected.PRURL && candidate.TargetSHA == selected.TargetSHA {
				root = candidate
				break
			}
		}
		if root.ParentRunID != "" || !chatPassEligible(root) {
			return false
		}
	}
	for _, other := range runs {
		if other.ParentRunID != "" || sameRound(other, root) {
			continue
		}
		// An ambiguous timestamp cannot prove which pass owns the chat.
		if !other.CreatedAt.Before(root.CreatedAt) && (other.ReviewID == root.ReviewID ||
			other.ReviewID == reviewID || other.PRURL == root.PRURL && other.Status != domain.ReviewRunCancelled) {
			return false
		}
	}
	return true
}

func sameRound(a, b domain.ReviewRun) bool {
	return a.ID == b.ID || a.BatchID != "" && a.BatchID == b.BatchID && a.ReviewID == b.ReviewID
}

func chatPassEligible(run domain.ReviewRun) bool {
	return !strings.HasPrefix(run.ID, WorkflowPrefix) && run.TargetSHA != "" && run.PRURL != "" &&
		(run.Status == domain.ReviewRunRunning || run.Status == domain.ReviewRunComplete || run.Status == domain.ReviewRunDelivered)
}
