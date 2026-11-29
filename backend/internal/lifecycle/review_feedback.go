package lifecycle

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Feedback uses a stable handle so a lost acknowledgement/restart cannot turn
// a retry into another provider input. Ordinary Send is deliberately not a fallback.
type feedbackMessenger struct{ ports.AgentMessenger }

func (m feedbackMessenger) Send(ctx context.Context, id domain.SessionID, message string) error {
	sender, ok := m.AgentMessenger.(interface {
		SteerFeedback(context.Context, domain.SessionID, string, string) error
	})
	if !ok {
		return fmt.Errorf("review feedback steering is unavailable")
	}
	key := fmt.Sprintf("review-feedback:%x", sha256.Sum256([]byte(string(id)+"\n"+message)))
	return sender.SteerFeedback(ctx, id, message, key)
}

func (m *Manager) reviewFeedbackReady(ctx context.Context, id domain.SessionID, prURL string) (bool, error) {
	pr, found, err := m.store.GetPR(ctx, prURL)
	if err != nil {
		return false, err
	}
	if found && pr.ReviewPartial {
		return false, nil
	}
	if store, ok := m.store.(interface {
		ListReviewRunsBySession(context.Context, domain.SessionID) ([]domain.ReviewRun, error)
	}); ok {
		runs, err := store.ListReviewRunsBySession(ctx, id)
		if err != nil {
			return false, err
		}
		reviews, err := m.store.ListPRReviews(ctx, prURL)
		if err != nil {
			return false, err
		}
		for _, run := range runs {
			if run.PRURL != prURL || run.ParentRunID != "" {
				continue
			}
			if run.Status == domain.ReviewRunRunning {
				return false, nil
			}
			if run.Verdict == domain.VerdictChangesRequested && run.GithubReviewID != "" {
				observed := false
				for _, review := range reviews {
					if review.ID == run.GithubReviewID {
						observed = true
					}
				}
				if !observed {
					return false, nil
				}
			}
		}
	}
	return true, nil
}
