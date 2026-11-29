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
	if !errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) || chat.calls != 1 || chat.msg.ClientMessageID != "batch" || !strings.Contains(chat.msg.Text, "second finding") || chat.msg.Origin != domain.MessageOriginAutomation {
		t.Fatalf("steering = %+v, %v", chat, err)
	}
}

func TestReviewBarrierWaitsForPublishedNativeResult(t *testing.T) {
	p := &feedbackProvider{observation: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{HeadSHA: "new"}}}
	pr := domain.PullRequest{URL: "pr", HeadSHA: "new"}
	run := domain.ReviewRun{PRURL: "pr", TargetSHA: "old", Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, GithubReviewID: "result"}
	if err := checkReviewFeedback(t.Context(), p, pr, run); !errors.Is(err, reviewcore.ErrFeedbackOutstanding) {
		t.Fatal("missing review was treated as clear", err)
	}
	p.feedback.Reviews = []ports.SCMReviewSummaryObservation{{ID: "result", TargetSHA: "old"}}
	if err := checkReviewFeedback(t.Context(), p, pr, run); err != nil {
		t.Fatal(err)
	}
}
