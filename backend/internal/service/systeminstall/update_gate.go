package systeminstall

import (
	"context"
	"fmt"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// HarnessActiveError reports the live work that kept a harness operation from
// starting. It unwraps to ErrHarnessActive so existing callers keep matching.
type HarnessActiveError struct {
	Target      Target
	SessionIDs  []domain.SessionID
	ReviewerIDs []domain.SessionID
	// Starting means a session or reviewer launch holds the harness right now.
	Starting bool
}

func (e *HarnessActiveError) Error() string {
	switch {
	case e.Starting:
		return fmt.Sprintf("%v: a %s session is starting", ErrHarnessActive, e.Target)
	default:
		return fmt.Sprintf("%v: end %d %s session(s) before changing its installation", ErrHarnessActive, e.Count(), e.Target)
	}
}

func (e *HarnessActiveError) Unwrap() error { return ErrHarnessActive }

// Count is the number of distinct sessions running the harness, directly or
// through their reviewer.
func (e *HarnessActiveError) Count() int {
	return len(uniqueSessionIDs(append(slices.Clone(e.SessionIDs), e.ReviewerIDs...)))
}

// liveSession reports whether a session row may have a harness process
// running. Terminated, hibernated, and exited sessions start a fresh process
// on their next launch, so they never hold the installed binary open.
func liveSession(session domain.SessionRecord) bool {
	return !session.IsTerminated && !session.IsTaskPreparation &&
		session.HibernatedAt == nil && session.Activity.State != domain.ActivityExited
}

// harnessInUse lists the live sessions and reviewers that run target.
func (s *Service) harnessInUse(ctx context.Context, target Target) (sessions, reviewers []domain.SessionID, err error) {
	if s.sessions != nil {
		records, err := s.sessions.ListAllSessions(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("systeminstall: list sessions before harness operation: %w", err)
		}
		for _, record := range records {
			if record.Harness == domain.AgentHarness(target) && liveSession(record) {
				sessions = append(sessions, record.ID)
			}
		}
	}
	if s.reviewers != nil {
		handles, err := s.reviewers.ListLiveReviewerHandles(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("systeminstall: list reviewers before harness operation: %w", err)
		}
		for _, handle := range handles {
			if string(handle.Harness) == string(target) {
				reviewers = append(reviewers, handle.SessionID)
			}
		}
		chats, err := s.reviewers.ListRecoverableChatReviews(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("systeminstall: list reviewer chats before harness operation: %w", err)
		}
		for _, review := range chats {
			if string(review.Harness) == string(target) && review.ControllerGeneration != "" {
				reviewers = append(reviewers, review.SessionID)
			}
		}
	}
	return uniqueSessionIDs(sessions), uniqueSessionIDs(reviewers), nil
}

func uniqueSessionIDs(ids []domain.SessionID) []domain.SessionID {
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// gateRunningSessions refuses maintenance while sessions or reviewers use the harness.
func (s *Service) gateRunningSessions(ctx context.Context, target Target) error {
	sessions, reviewers, err := s.harnessInUse(ctx, target)
	if err != nil {
		return err
	}
	if len(sessions)+len(reviewers) == 0 {
		return nil
	}
	return &HarnessActiveError{Target: target, SessionIDs: sessions, ReviewerIDs: reviewers}
}
