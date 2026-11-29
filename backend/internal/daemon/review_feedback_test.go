package daemon

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

type feedbackProvider struct {
	feedback    ports.SCMReviewObservation
	observation ports.SCMObservation
	err         error
	published   bool
	lookedUp    string
}

func (p *feedbackProvider) HasPublishedReview(_ context.Context, _ ports.SCMPRRef, id string) (bool, error) {
	p.lookedUp = id
	return p.published, p.err
}

func (p *feedbackProvider) FetchReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	return p.feedback, p.err
}
func (p *feedbackProvider) FetchPullRequests(context.Context, []ports.SCMPRRef) ([]ports.SCMObservation, error) {
	return []ports.SCMObservation{p.observation}, p.err
}

func TestReviewFeedbackBarrier(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*feedbackProvider)
		blocked bool
	}{
		{"complete clear snapshot", func(*feedbackProvider) {}, false},
		{"one of two findings still open", func(p *feedbackProvider) {
			p.feedback.Threads = []ports.SCMReviewThreadObservation{
				{ID: "fixed", Resolved: true, Comments: []ports.SCMReviewCommentObservation{{Body: "fixed"}}},
				{ID: "remaining", Comments: []ports.SCMReviewCommentObservation{{Body: "required", URL: "https://example.test/thread"}}},
			}
		}, true},
		{"partial feedback", func(p *feedbackProvider) { p.feedback.Partial = true }, true},
		{"provider unavailable", func(p *feedbackProvider) { p.err = errors.New("offline") }, true},
		{"head changed during check", func(p *feedbackProvider) { p.observation.PR.HeadSHA = "new" }, true},
		{"missing observation", func(p *feedbackProvider) { p.observation.Fetched = false }, true},
		{"closed during check", func(p *feedbackProvider) { p.observation.PR.Closed = true }, true},
		{"body-only request on same head", func(p *feedbackProvider) {
			p.feedback.Decision = string(domain.ReviewChangesRequest)
			p.feedback.Reviews = []ports.SCMReviewSummaryObservation{{ID: "review", State: string(domain.ReviewChangesRequest), TargetSHA: "head"}}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &feedbackProvider{observation: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{HeadSHA: "head"}}}
			tc.change(p)
			err := checkReviewFeedback(t.Context(), p, domain.PullRequest{URL: "pr", HeadSHA: "head"})
			if errors.Is(err, reviewcore.ErrFeedbackOutstanding) != tc.blocked {
				t.Fatalf("blocked=%v, err=%v", tc.blocked, err)
			}
		})
	}
}

type feedbackChat struct {
	calls int
	msg   ports.ChatUserMessage
	err   error
}

func (c *feedbackChat) SteerOrSend(_ context.Context, _ domain.SessionID, msg ports.ChatUserMessage, recoverOnly bool) (chatsvc.SteerOrSendResult, error) {
	c.calls++
	c.msg = msg
	return chatsvc.SteerOrSendResult{}, c.err
}
func TestLifecycleFeedbackUsesSteeringWithoutQueueFallback(t *testing.T) {
	chat := &feedbackChat{err: chatsvc.ErrSteerDeliveryUncertain}
	m := sessionLifecycleMessenger{feedback: chat}
	err := m.SteerFeedback(t.Context(), "lead", "first finding\nsecond finding", "batch")
	if !errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) || !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) || chat.calls != 1 || chat.msg.ClientMessageID != "batch" || !strings.Contains(chat.msg.Text, "second finding") || chat.msg.Origin != domain.MessageOriginAutomation {
		t.Fatalf("steering = %+v, %v", chat, err)
	}
}

func TestReviewBarrierWaitsForPublishedNativeResult(t *testing.T) {
	p := &feedbackProvider{observation: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{HeadSHA: "new"}}}
	pr := domain.PullRequest{URL: "pr", HeadSHA: "new"}
	run := domain.ReviewRun{PRURL: "pr", TargetSHA: "old", Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, GithubReviewID: "6102896316"}
	if err := checkReviewFeedback(t.Context(), p, pr, run); !errors.Is(err, reviewcore.ErrFeedbackOutstanding) {
		t.Fatal("missing review was treated as clear", err)
	}
	p.feedback.Reviews = []ports.SCMReviewSummaryObservation{{ID: "PRR_kwDOV2jm3c8AAAABa8MvnA", URL: "https://github.com/o/r/pull/76#pullrequestreview-6102896316", TargetSHA: "old"}}
	if err := checkReviewFeedback(t.Context(), p, pr, run); err != nil {
		t.Fatal(err)
	}
	p.feedback.Reviews = nil
	p.published = true
	if err := checkReviewFeedback(t.Context(), p, pr, run); err != nil || p.lookedUp != "6102896316" {
		t.Fatalf("aged-out published result blocked admission: %v lookup=%s", err, p.lookedUp)
	}
}

type completeFeedbackProvider struct {
	feedbackProvider
	complete      ports.SCMReviewObservation
	completeCalls int
}

func (p *completeFeedbackProvider) FetchCompleteReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	p.completeCalls++
	return p.complete, p.err
}

func TestReviewBarrierUsesCompleteHistory(t *testing.T) {
	p := &completeFeedbackProvider{feedbackProvider: feedbackProvider{
		feedback:    ports.SCMReviewObservation{Partial: true},
		observation: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{HeadSHA: "head"}},
	}}
	for range 51 {
		p.complete.Threads = append(p.complete.Threads, ports.SCMReviewThreadObservation{Resolved: true, Comments: []ports.SCMReviewCommentObservation{{Body: "addressed"}}})
	}
	pr := domain.PullRequest{URL: "pr", HeadSHA: "head"}
	if err := checkReviewFeedback(t.Context(), p, pr); err != nil || p.completeCalls != 1 {
		t.Fatalf("resolved history blocked by bounded window: %v calls=%d", err, p.completeCalls)
	}
	p.complete.Threads[0].Resolved = false
	if err := checkReviewFeedback(t.Context(), p, pr); !errors.Is(err, reviewcore.ErrFeedbackOutstanding) {
		t.Fatalf("older unresolved thread ignored: %v", err)
	}
}

func TestFeedbackReceiptBlockerClassification(t *testing.T) {
	for _, cause := range []error{chatsvc.ErrTurnNotSteerable, chatsvc.ErrSteerUnsupported, chatsvc.ErrSteerDeliveryUncertain, chatsvc.ErrProviderRefused, domain.ErrClientMessageConflict} {
		messenger := sessionLifecycleMessenger{feedback: &feedbackChat{err: cause}}
		if err := messenger.SteerFeedback(t.Context(), "lead", "feedback", "batch"); !errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) || !errors.Is(err, cause) {
			t.Fatal(err)
		}
	}
	cause := errors.New("temporary storage failure before reservation")
	messenger := sessionLifecycleMessenger{feedback: &feedbackChat{err: cause}}
	if err := messenger.SteerFeedback(t.Context(), "lead", "feedback", "batch"); errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) || !errors.Is(err, cause) {
		t.Fatal(err)
	}
}
