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

// SetReviewPublicationVerifier is wired before the SCM observer starts. It
// resolves native results outside the provider's recent review-summary window.
func (m *Manager) SetReviewPublicationVerifier(verify func(context.Context, domain.PullRequest, string) (bool, error)) {
	m.reviewPublicationVerifier = verify
}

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
	pr.URL = prURL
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
				observed, err := m.reviewPublicationObserved(ctx, pr, run.GithubReviewID, reviews)
				if err != nil || !observed {
					return false, err
				}
			}
		}
	}
	return true, nil
}

func (m *Manager) reviewPublicationObserved(ctx context.Context, pr domain.PullRequest, id string, reviews []domain.PullRequestReview) (bool, error) {
	m.react.mu.Lock()
	defer m.react.mu.Unlock()
	if !m.react.loaded[pr.URL] {
		if err := m.loadPRSignaturesLocked(ctx, pr.URL); err != nil {
			return false, err
		}
		m.react.loaded[pr.URL] = true
	}
	key := "published-review:" + pr.URL + ":" + id
	if m.react.seen[key] == id {
		return true, nil
	}
	observed := false
	for _, review := range reviews {
		if domain.ReviewMatchesPublishedID(id, review.ID, review.URL) {
			observed = true
			break
		}
	}
	if !observed && m.reviewPublicationVerifier != nil {
		var err error
		observed, err = m.reviewPublicationVerifier(ctx, pr, id)
		if err != nil {
			return false, err
		}
	}
	if !observed {
		return false, nil
	}
	// Publication is monotonic evidence, separate from delivery. Retain it in
	// the existing durable reaction payload after the summary ages out.
	m.react.seen[key] = id
	if err := m.persistPRSignaturesLocked(ctx, pr.URL); err != nil {
		delete(m.react.seen, key)
		return false, err
	}
	return true, nil
}
