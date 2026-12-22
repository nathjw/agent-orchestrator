package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Feedback uses a stable handle so a lost acknowledgement/restart cannot turn
// a retry into another provider input. Ordinary Send is deliberately not a fallback.
type feedbackMessenger struct{ ports.AgentMessenger }

// Producer fields are separate from reviewer-controlled bodies. The renderer
// never needs to infer author boundaries or strip metadata from authored text.
type reviewFeedbackComment struct {
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Author   string `json:"author"`
	Body     string `json:"body"`
	URL      string `json:"url,omitempty"`
	ThreadID string `json:"threadId,omitempty"`
	ID       string `json:"id,omitempty"`
}
type reviewFeedbackReview struct {
	Author string `json:"author"`
	Body   string `json:"body"`
	URL    string `json:"url,omitempty"`
	ID     string `json:"id,omitempty"`
	Commit string `json:"commit,omitempty"`
}
type reviewFeedbackPayload struct {
	PR       string                  `json:"pr"`
	Comments []reviewFeedbackComment `json:"comments"`
	Reviews  []reviewFeedbackReview  `json:"reviews"`
}

func formatReviewFeedbackMessage(prURL string, comments []ports.PRCommentObservation, reviews []domain.PullRequestReview) string {
	clean := domain.SanitizeControlChars
	author := func(value string) string {
		value = clean(value)
		if strings.TrimSpace(value) == "" {
			return "unknown reviewer"
		}
		return value
	}
	payload := reviewFeedbackPayload{PR: clean(prURL), Comments: []reviewFeedbackComment{}, Reviews: []reviewFeedbackReview{}}
	for _, c := range comments {
		line := c.Line
		if c.File == "" || line < 0 {
			line = 0
		}
		payload.Comments = append(payload.Comments, reviewFeedbackComment{Path: clean(c.File), Line: line, Author: author(c.Author), Body: clean(c.Body), URL: clean(c.URL), ThreadID: clean(c.ThreadID), ID: clean(c.ID)})
	}
	for _, r := range reviews {
		payload.Reviews = append(payload.Reviews, reviewFeedbackReview{Author: author(r.Author), Body: clean(r.Body), URL: clean(r.URL), ID: clean(r.ID), Commit: clean(r.TargetSHA)})
	}
	encoded, _ := json.Marshal(payload)
	return "Orchestrator review feedback (v1):\n" + string(encoded) + "\n\n" + domain.ReviewFeedbackGuidance
}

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
	return m.feedbackBarrier(ctx, id, prURL, m.reviewPublicationObserved)
}

// RecordedFeedbackReady cannot fetch a missing publication or persist a first
// sighting. Those remain the responsibility of publication reconciliation.
func (m *Manager) RecordedFeedbackReady(ctx context.Context, id domain.SessionID, url string) (bool, error) {
	return m.feedbackBarrier(ctx, id, url, func(ctx context.Context, pr domain.PullRequest, id string, _ []domain.PullRequestReview) (bool, error) {
		p, err := m.recordedReactions(ctx, pr.URL)
		if err != nil {
			return false, err
		}
		at, err := time.Parse(time.RFC3339Nano, p.Seen["published-review:"+pr.URL+":"+id])
		return err == nil && pr.ReviewObservedAt.After(at), nil
	})
}

func (m *Manager) feedbackBarrier(ctx context.Context, id domain.SessionID, prURL string, publication func(context.Context, domain.PullRequest, string, []domain.PullRequestReview) (bool, error)) (bool, error) {
	pr, found, err := m.store.GetPR(ctx, prURL)
	if err != nil {
		return false, err
	}
	pr.URL = prURL
	if store, ok := m.store.(interface {
		ListReviewRunsBySession(context.Context, domain.SessionID) ([]domain.ReviewRun, error)
	}); ok {
		runs, err := store.ListReviewRunsBySession(ctx, id)
		if err != nil {
			return false, err
		}
		// A running panel cannot be released by fetching more provider history.
		// Keep lifecycle pending, but defer snapshot refresh until it finishes.
		for _, run := range runs {
			if run.PRURL == prURL && run.ParentRunID == "" && run.Status == domain.ReviewRunRunning {
				return false, domain.ErrReviewFeedbackPanelPending
			}
		}
		if found && pr.ReviewPartial {
			return false, nil
		}
		reviews, err := m.store.ListPRReviews(ctx, prURL)
		if err != nil {
			return false, err
		}
		ready := true
		for _, run := range runs {
			if run.PRURL != prURL || run.ParentRunID != "" {
				continue
			}
			if run.Verdict == domain.VerdictChangesRequested && run.GithubReviewID != "" {
				observed, err := publication(ctx, pr, run.GithubReviewID, reviews)
				if err != nil {
					return false, err
				}
				ready = ready && observed
			}
		}
		return ready, nil
	}
	return !found || !pr.ReviewPartial, nil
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
	if verifiedAt, err := time.Parse(time.RFC3339Nano, m.react.seen[key]); err == nil {
		return pr.ReviewObservedAt.After(verifiedAt), nil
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
	m.react.seen[key] = m.clock().UTC().Format(time.RFC3339Nano)
	if err := m.persistPRSignaturesLocked(ctx, pr.URL); err != nil {
		delete(m.react.seen, key)
		return false, err
	}
	// A publication lookup does not prove the cached threads include that
	// result. Only a later complete provider snapshot releases the batch.
	return false, nil
}

// Display anchors move after pushes; they are not new feedback. Inputs are
// sorted by stable id at selection time. Payload bytes are persisted separately.
func reviewFeedbackSignature(comments []ports.PRCommentObservation, reviews []domain.PullRequestReview) string {
	type finding struct{ ID, ThreadID, ReviewID, Body string }
	items := struct{ Comments, Reviews []finding }{}
	for _, c := range comments {
		items.Comments = append(items.Comments, finding{c.ID, c.ThreadID, c.ReviewID, c.Body})
	}
	for _, r := range reviews {
		items.Reviews = append(items.Reviews, finding{ID: r.ID, Body: r.Body})
	}
	raw, _ := json.Marshal(items)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func reviewFeedbackItems(comments []ports.PRCommentObservation, reviews []domain.PullRequestReview) []domain.ReviewFeedbackItem {
	items := make([]domain.ReviewFeedbackItem, 0, len(comments)+len(reviews))
	for _, c := range comments {
		items = append(items, domain.ReviewFeedbackItem{Kind: "comment", ID: c.ID, ThreadID: c.ThreadID, ReviewID: c.ReviewID, Body: c.Body})
	}
	for _, r := range reviews {
		items = append(items, domain.ReviewFeedbackItem{Kind: "review", ID: r.ID, Body: r.Body})
	}
	return items
}

// ReviewFeedbackReady exposes the same complete publication/snapshot barrier to
// daemon merge orchestration; review approval alone cannot release this barrier.
func (m *Manager) ReviewFeedbackReady(ctx context.Context, id domain.SessionID, url string) (bool, error) {
	return m.reviewFeedbackReady(ctx, id, url)
}
