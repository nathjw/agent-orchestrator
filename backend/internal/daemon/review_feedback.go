package daemon

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
)

type reviewFeedbackProvider interface {
	FetchPullRequests(context.Context, []ports.SCMPRRef) ([]ports.SCMObservation, error)
	FetchReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error)
}

// This check is intentionally independent of the observer's cache. A newly
// pushed head is not evidence that the preceding review has been addressed.
func checkReviewFeedback(ctx context.Context, provider reviewFeedbackProvider, pr domain.PullRequest, runs ...domain.ReviewRun) error {
	blocked := func(reason string) error {
		return fmt.Errorf("%w: %s: %s. Reconcile all outstanding feedback before requesting review", reviewcore.ErrFeedbackOutstanding, pr.URL, reason)
	}
	if provider == nil {
		return blocked("provider feedback cannot be verified")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ref := reviewFeedbackRef(pr)
	fetchReviews := provider.FetchReviewThreads
	if complete, ok := provider.(ports.SCMCompleteReviewProvider); ok {
		fetchReviews = complete.FetchCompleteReviewThreads
	}
	feedback, err := fetchReviews(ctx, ref)
	if err != nil {
		return blocked("feedback refresh failed: " + err.Error())
	}
	if feedback.Partial {
		return blocked("provider returned incomplete review feedback")
	}
	var latest *domain.ReviewRun
	for i := range runs {
		run := &runs[i]
		if run.PRURL == pr.URL && run.ParentRunID == "" && run.Verdict == domain.VerdictChangesRequested && (latest == nil || run.CreatedAt.After(latest.CreatedAt)) {
			latest = run
		}
	}
	if latest != nil && latest.GithubReviewID != "" {
		visible := false
		for _, review := range feedback.Reviews {
			if domain.ReviewMatchesPublishedID(latest.GithubReviewID, review.ID, review.URL) {
				visible = true
			}
		}
		if !visible {
			visible, err = reviewPublished(ctx, provider, pr, latest.GithubReviewID)
			if err != nil || !visible {
				return blocked("latest review result is not yet verifiable in provider feedback")
			}
		}
	}
	var outstanding []string
	for _, thread := range feedback.Threads {
		for _, comment := range thread.Comments {
			if domain.IsActionableReviewComment(thread.Resolved, comment.IsBot, thread.Path, thread.Line) {
				outstanding = append(outstanding, thread.ID+" "+comment.URL)
				break
			}
		}
	}
	if len(outstanding) > 0 {
		return blocked("unresolved review threads: " + strings.Join(outstanding, ", "))
	}
	// Read the head after feedback: pushing while this check runs must not let
	// a pass silently review a different revision from the requested one.
	observations, err := provider.FetchPullRequests(ctx, []ports.SCMPRRef{ref})
	if err != nil {
		return blocked("head refresh failed: " + err.Error())
	}
	if len(observations) != 1 || !observations[0].Fetched {
		return blocked("current PR head is unavailable")
	}
	current := observations[0].PR
	if current.HeadSHA != pr.HeadSHA || current.Merged || current.Closed {
		return blocked("PR head or open state changed; refresh the PR")
	}
	// A body-only changes-requested review has no thread that can be resolved.
	// Require a new implementation head before asking to reassess that verdict.
	if feedback.Decision == string(domain.ReviewChangesRequest) {
		for _, review := range feedback.Reviews {
			if review.State == string(domain.ReviewChangesRequest) && (review.TargetSHA == "" || review.TargetSHA == pr.HeadSHA) {
				return blocked("changes-requested review " + review.ID + " still applies to this head")
			}
		}
	}
	return nil
}

func reviewFeedbackRef(pr domain.PullRequest) ports.SCMPRRef {
	owner, name := "", pr.Repo
	if slash := strings.LastIndex(pr.Repo, "/"); slash >= 0 {
		owner, name = pr.Repo[:slash], pr.Repo[slash+1:]
	}
	return ports.SCMPRRef{Repo: ports.SCMRepo{Provider: pr.Provider, Host: pr.Host, Repo: pr.Repo, Owner: owner, Name: name}, Number: pr.Number, URL: pr.URL}
}

func reviewPublished(ctx context.Context, provider any, pr domain.PullRequest, id string) (bool, error) {
	verifier, ok := provider.(ports.SCMReviewPublicationVerifier)
	if !ok {
		return false, ports.ErrSCMUnsupported
	}
	return verifier.HasPublishedReview(ctx, reviewFeedbackRef(pr), id)
}
