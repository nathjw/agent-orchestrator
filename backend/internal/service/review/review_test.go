package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
)

type fakeStore struct {
	run                     domain.ReviewRun
	ok                      bool
	review                  domain.Review
	reviewOK                bool
	batchRuns               []domain.ReviewRun
	prs                     []domain.PullRequest
	prReviews               map[string][]domain.PullRequestReview
	prComments              map[string][]domain.PullRequestComment
	sessionAutoInjectReview *bool
	autoInjectSets          []bool

	updateCalls       int
	activityUpdates   int
	resolvedThreadIDs []string
}

type fakeNotificationSink struct {
	intents []ports.NotificationIntent
}

func (f *fakeNotificationSink) Notify(_ context.Context, intent ports.NotificationIntent) error {
	f.intents = append(f.intents, intent)
	return nil
}

func (f *fakeStore) GetReviewByID(_ context.Context, id string) (domain.Review, bool, error) {
	if f.reviewOK && f.review.ID == id {
		return f.review, true, nil
	}
	return domain.Review{}, false, nil
}

func (f *fakeStore) UpdateReviewActivity(_ context.Context, id string, state domain.ActivityState, agentSessionID, launchID string) (bool, error) {
	if !f.reviewOK || f.review.ID != id {
		return false, nil
	}
	switch {
	case f.review.ReviewerLaunchID != "" && launchID != f.review.ReviewerLaunchID:
		return false, nil
	case f.review.ReviewerLaunchID == "" && launchID != "":
		return false, nil
	}
	f.activityUpdates++
	if agentSessionID != "" {
		f.review.AgentSessionID = agentSessionID
	}
	if state != "" {
		f.review.ReviewerActivityState = state
	}
	if launchID != "" {
		f.review.ReviewerLaunchID = launchID
	}
	return true, nil
}

func (f *fakeStore) GetReviewRun(_ context.Context, id string) (domain.ReviewRun, bool, error) {
	for _, run := range f.batchRuns {
		if run.ID == id {
			return run, true, nil
		}
	}
	if f.ok && f.run.ID == id {
		return f.run, true, nil
	}
	return domain.ReviewRun{}, false, nil
}

func (f *fakeStore) GetSession(_ context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	enabled := true
	if f.sessionAutoInjectReview != nil {
		enabled = *f.sessionAutoInjectReview
	}
	return domain.SessionRecord{ID: id, AutoInjectReview: enabled}, true, nil
}

func (f *fakeStore) SetSessionAutoInjectReview(_ context.Context, _ domain.SessionID, autoInject bool, _ time.Time) (bool, error) {
	f.autoInjectSets = append(f.autoInjectSets, autoInject)
	f.sessionAutoInjectReview = &autoInject
	return true, nil
}

func (f *fakeStore) UpdateReviewRunResult(_ context.Context, id string, status domain.ReviewRunStatus, verdict domain.ReviewVerdict, body, githubReviewID string, autoInjectReview bool) (bool, error) {
	for i := range f.batchRuns {
		if f.batchRuns[i].ID == id {
			if f.batchRuns[i].Status != domain.ReviewRunRunning {
				return false, nil
			}
			f.updateCalls++
			f.batchRuns[i].Status = status
			f.batchRuns[i].Verdict = verdict
			f.batchRuns[i].Body = body
			f.batchRuns[i].GithubReviewID = githubReviewID
			f.batchRuns[i].AutoInjectReview = autoInjectReview
			if f.run.ID == id {
				f.run = f.batchRuns[i]
			}
			return true, nil
		}
	}
	if f.run.Status != domain.ReviewRunRunning {
		return false, nil
	}
	f.updateCalls++
	f.run.Status = status
	f.run.Verdict = verdict
	f.run.Body = body
	f.run.GithubReviewID = githubReviewID
	f.run.AutoInjectReview = autoInjectReview
	return true, nil
}

func (f *fakeStore) ListReviewRunsByBatch(context.Context, domain.SessionID, string) ([]domain.ReviewRun, error) {
	out := append([]domain.ReviewRun(nil), f.batchRuns...)
	return out, nil
}

func (f *fakeStore) ListPRsBySession(context.Context, domain.SessionID) ([]domain.PullRequest, error) {
	out := append([]domain.PullRequest(nil), f.prs...)
	return out, nil
}

func (f *fakeStore) ListPRReviews(_ context.Context, prURL string) ([]domain.PullRequestReview, error) {
	out := append([]domain.PullRequestReview(nil), f.prReviews[prURL]...)
	return out, nil
}

func (f *fakeStore) ListPRComments(_ context.Context, prURL string) ([]domain.PullRequestComment, error) {
	out := append([]domain.PullRequestComment(nil), f.prComments[prURL]...)
	return out, nil
}

func (f *fakeStore) MarkPRReviewThreadResolved(_ context.Context, prURL, threadID string) error {
	f.resolvedThreadIDs = append(f.resolvedThreadIDs, threadID)
	comments := f.prComments[prURL]
	for i := range comments {
		if comments[i].ThreadID == threadID {
			comments[i].Resolved = true
		}
	}
	f.prComments[prURL] = comments
	return nil
}

type fakeReviewResolver struct {
	request ports.SCMReviewResolveRequest
	err     error
}

func (f *fakeReviewResolver) ResolveReviewThread(_ context.Context, request ports.SCMReviewResolveRequest) error {
	f.request = request
	return f.err
}

type fakeReviewRequester struct {
	request ports.SCMReviewRequest
	err     error
}

func (f *fakeReviewRequester) RequestReview(_ context.Context, request ports.SCMReviewRequest) error {
	f.request = request
	return f.err
}

func TestResolveReviewCommentResolvesTrackedThread(t *testing.T) {
	prURL := "https://github.com/acme/widget/pull/7"
	commentURL := "https://github.com/acme/widget/pull/7#discussion_r1"
	store := &fakeStore{
		prs: []domain.PullRequest{{URL: prURL, Number: 7, Provider: "github", Repo: "acme/widget"}},
		prComments: map[string][]domain.PullRequestComment{
			prURL: {
				{ThreadID: "thread-1", ID: "comment-1", URL: commentURL},
				{ThreadID: "thread-1", ID: "comment-2", URL: commentURL + "-reply"},
			},
		},
	}
	resolver := &fakeReviewResolver{}
	svc := New(nil, store, WithReviewResolver(resolver))

	if err := svc.ResolveReviewComment(context.Background(), "mer-1", prURL, commentURL); err != nil {
		t.Fatal(err)
	}
	if resolver.request.ThreadID != "thread-1" || resolver.request.PR.Number != 7 {
		t.Fatalf("request = %#v", resolver.request)
	}
	// The whole thread is marked, replies included, so the summary shows it resolved at once.
	if got := store.resolvedThreadIDs; len(got) != 1 || got[0] != "thread-1" {
		t.Fatalf("resolved thread ids = %#v", got)
	}
	for _, comment := range store.prComments[prURL] {
		if !comment.Resolved {
			t.Fatalf("comment was not marked resolved: %#v", comment)
		}
	}
}

func TestResolveReviewCommentMarksThreadWhenCommentIsAlreadyResolved(t *testing.T) {
	prURL := "https://github.com/acme/widget/pull/7"
	commentURL := "https://github.com/acme/widget/pull/7#discussion_r1"
	store := &fakeStore{
		prs: []domain.PullRequest{{URL: prURL, Number: 7, Provider: "github", Repo: "acme/widget"}},
		prComments: map[string][]domain.PullRequestComment{
			prURL: {{ThreadID: "thread-1", ID: "comment-1", URL: commentURL, Resolved: true}},
		},
	}
	resolver := &fakeReviewResolver{}
	svc := New(nil, store, WithReviewResolver(resolver))

	if err := svc.ResolveReviewComment(context.Background(), "mer-1", prURL, commentURL); err != nil {
		t.Fatal(err)
	}
	if resolver.request.ThreadID != "" {
		t.Fatalf("provider asked again for a resolved comment: %#v", resolver.request)
	}
	if got := store.resolvedThreadIDs; len(got) != 1 || got[0] != "thread-1" {
		t.Fatalf("resolved thread ids = %#v, want the thread marked locally", got)
	}
}

func TestResolveReviewCommentDoesNotPersistWhenProviderFails(t *testing.T) {
	prURL := "https://github.com/acme/widget/pull/7"
	commentURL := "https://github.com/acme/widget/pull/7#discussion_r1"
	store := &fakeStore{
		prs: []domain.PullRequest{{URL: prURL, Number: 7, Provider: "github", Repo: "acme/widget"}},
		prComments: map[string][]domain.PullRequestComment{
			prURL: {{ThreadID: "thread-1", ID: "comment-1", URL: commentURL}},
		},
	}
	resolver := &fakeReviewResolver{err: errors.New("provider down")}
	svc := New(nil, store, WithReviewResolver(resolver))

	if err := svc.ResolveReviewComment(context.Background(), "mer-1", prURL, commentURL); err == nil {
		t.Fatal("ResolveReviewComment error = nil, want provider failure")
	}
	if len(store.resolvedThreadIDs) != 0 {
		t.Fatalf("resolved thread ids = %#v, want none", store.resolvedThreadIDs)
	}
	if store.prComments[prURL][0].Resolved {
		t.Fatalf("comment was marked resolved after provider failure")
	}
}

func TestRequestRereviewRequestsReviewerForTrackedPR(t *testing.T) {
	prURL := "https://github.com/acme/widget/pull/7"
	store := &fakeStore{
		prs: []domain.PullRequest{{
			URL:      prURL,
			Number:   7,
			Provider: "github",
			Host:     "github.com",
			Repo:     "acme/widget",
		}},
		prReviews: map[string][]domain.PullRequestReview{
			prURL: {{Author: "prateek"}},
		},
	}
	requester := &fakeReviewRequester{}
	svc := New(nil, store, WithReviewRequester(requester))

	if err := svc.RequestRereview(context.Background(), "mer-1", prURL, "@prateek"); err != nil {
		t.Fatal(err)
	}
	if requester.request.Reviewer != "prateek" || requester.request.PR.Number != 7 || requester.request.PR.Repo.Owner != "acme" || requester.request.PR.Repo.Name != "widget" {
		t.Fatalf("request = %#v", requester.request)
	}
}

func TestRequestRereviewRejectsUnknownReviewer(t *testing.T) {
	prURL := "https://github.com/acme/widget/pull/7"
	store := &fakeStore{
		prs:       []domain.PullRequest{{URL: prURL, Number: 7, Provider: "github", Repo: "acme/widget"}},
		prReviews: map[string][]domain.PullRequestReview{prURL: {{Author: "someone-else"}}},
	}
	svc := New(nil, store, WithReviewRequester(&fakeReviewRequester{}))

	if err := svc.RequestRereview(context.Background(), "mer-1", prURL, "prateek"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v, want ErrInvalid", err)
	}
}

// AO never sends the worker a separate verdict message: the reviewer's posted
// review reaches the worker through the SCM observer like any other review. A
// submitted result is recorded and stays complete.
func TestSubmitRecordsTheResultWithoutASeparateDelivery(t *testing.T) {
	st := &fakeStore{
		ok:  true,
		run: domain.ReviewRun{ID: "run-1", SessionID: "mer-1", BatchID: "batch-1", PRURL: "pr1", TargetSHA: "sha1", Status: domain.ReviewRunRunning},
		prs: []domain.PullRequest{{URL: "pr1", HeadSHA: "sha1"}},
	}
	svc := New(nil, st, WithPublicationVerifier(acceptTestPublication))

	for _, verdict := range []domain.ReviewVerdict{domain.VerdictChangesRequested, domain.VerdictApproved} {
		st.run.Status, st.run.Verdict, st.run.Body = domain.ReviewRunRunning, domain.VerdictNone, ""
		run, err := svc.Submit(context.Background(), "mer-1", "run-1", verdict, "body", "987")
		if err != nil {
			t.Fatalf("%s: Submit: %v", verdict, err)
		}
		if run.Status != domain.ReviewRunComplete || run.DeliveredAt != nil {
			t.Fatalf("%s: run = %+v, want complete and never stamped delivered", verdict, run)
		}
	}
}

func TestApplyReviewActivitySignalPersistsNativeReviewerSessionID(t *testing.T) {
	st := &fakeStore{
		reviewOK: true,
		review:   domain.Review{ID: "review-1", SessionID: "worker-1", Harness: domain.ReviewerOpenCodeV2, AgentSessionID: "old-native"},
	}
	svc := New(nil, st)

	if err := svc.ApplyReviewActivitySignal(context.Background(), "review-1", ActivitySignal{
		Event:          "session-start",
		AgentSessionID: "opencode-native-2",
	}); err != nil {
		t.Fatalf("ApplyReviewActivitySignal: %v", err)
	}
	if st.activityUpdates != 1 || st.review.AgentSessionID != "opencode-native-2" {
		t.Fatalf("activity update calls=%d review=%+v", st.activityUpdates, st.review)
	}
	if st.review.SessionID != "worker-1" {
		t.Fatalf("worker session id changed: %+v", st.review)
	}
}

func TestApplyReviewActivitySignalPersistsReviewerActivityState(t *testing.T) {
	st := &fakeStore{
		reviewOK: true,
		review:   domain.Review{ID: "review-1", SessionID: "worker-1", Harness: domain.ReviewerOpenCodeV2},
	}
	svc := New(nil, st)

	if err := svc.ApplyReviewActivitySignal(context.Background(), "review-1", ActivitySignal{
		Event: "stop",
		State: domain.ActivityIdle,
	}); err != nil {
		t.Fatalf("ApplyReviewActivitySignal: %v", err)
	}
	if st.activityUpdates != 1 || st.review.ReviewerActivityState != domain.ActivityIdle {
		t.Fatalf("activity update calls=%d review=%+v", st.activityUpdates, st.review)
	}
}

func TestApplyReviewActivitySignalIgnoresStaleLaunchGeneration(t *testing.T) {
	st := &fakeStore{
		reviewOK: true,
		review: domain.Review{
			ID:                    "review-1",
			SessionID:             "worker-1",
			Harness:               domain.ReviewerOpenCodeV2,
			ReviewerLaunchID:      "launch-current",
			ReviewerActivityState: domain.ActivityActive,
		},
	}
	svc := New(nil, st)

	if err := svc.ApplyReviewActivitySignal(context.Background(), "review-1", ActivitySignal{
		Event:    "stop",
		State:    domain.ActivityIdle,
		LaunchID: "launch-stale",
	}); err != nil {
		t.Fatalf("ApplyReviewActivitySignal stale generation: %v", err)
	}
	if st.activityUpdates != 0 {
		t.Fatalf("stale generation performed update calls=%d review=%+v", st.activityUpdates, st.review)
	}
	if st.review.ReviewerActivityState != domain.ActivityActive || st.review.ReviewerLaunchID != "launch-current" {
		t.Fatalf("stale generation changed persisted review = %+v", st.review)
	}
}

func TestApplyReviewActivitySignalIgnoresMissingLaunchIDAfterGenerationClaimed(t *testing.T) {
	st := &fakeStore{
		reviewOK: true,
		review: domain.Review{
			ID:                    "review-1",
			SessionID:             "worker-1",
			Harness:               domain.ReviewerOpenCodeV2,
			ReviewerLaunchID:      "launch-current",
			ReviewerActivityState: domain.ActivityActive,
			AgentSessionID:        "native-current",
		},
	}
	svc := New(nil, st)

	if err := svc.ApplyReviewActivitySignal(context.Background(), "review-1", ActivitySignal{
		Event:          "session-start",
		AgentSessionID: "legacy-native",
	}); err != nil {
		t.Fatalf("ApplyReviewActivitySignal missing launch id: %v", err)
	}
	if st.activityUpdates != 0 {
		t.Fatalf("missing launch id performed update calls=%d review=%+v", st.activityUpdates, st.review)
	}
	if st.review.ReviewerActivityState != domain.ActivityActive || st.review.ReviewerLaunchID != "launch-current" || st.review.AgentSessionID != "native-current" {
		t.Fatalf("missing launch id changed persisted review = %+v", st.review)
	}
}

func TestApplyReviewActivitySignalRequiresExistingReviewSession(t *testing.T) {
	svc := New(nil, &fakeStore{})

	err := svc.ApplyReviewActivitySignal(context.Background(), "missing-review", ActivitySignal{AgentSessionID: "native-1"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSubmitSnapshotsDisabledPolicyAndNeverDeliversOnRetry(t *testing.T) {
	disabled := false
	st := &fakeStore{
		ok:                      true,
		sessionAutoInjectReview: &disabled,
		run: domain.ReviewRun{
			ID: "run-1", SessionID: "mer-1", BatchID: "batch-1", PRURL: "pr1", TargetSHA: "sha1", Status: domain.ReviewRunRunning,
		},
		prs: []domain.PullRequest{{URL: "pr1", HeadSHA: "sha1"}},
	}
	svc := New(nil, st, WithPublicationVerifier(acceptTestPublication))

	run, err := svc.Submit(context.Background(), "mer-1", "run-1", domain.VerdictChangesRequested, "fix it", "987")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.ReviewRunComplete || run.AutoInjectReview {
		t.Fatalf("disabled review = %+v", run)
	}

	enabled := true
	st.sessionAutoInjectReview = &enabled
	run, err = svc.Submit(context.Background(), "mer-1", "run-1", domain.VerdictChangesRequested, "fix it", "987")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.ReviewRunComplete || run.AutoInjectReview {
		t.Fatalf("retry rewrote disabled review = %+v", run)
	}
}

func TestSubmitEmitsIdempotentReviewResultNotification(t *testing.T) {
	st := &fakeStore{
		ok:  true,
		run: domain.ReviewRun{ID: "run-1", SessionID: "mer-1", PRURL: "https://github.com/acme/app/pull/42", Status: domain.ReviewRunRunning},
		prs: []domain.PullRequest{{URL: "https://github.com/acme/app/pull/42", Number: 42, Title: "Fix checkout"}},
	}
	sink := &fakeNotificationSink{}
	svc := New(nil, st, WithPublicationVerifier(acceptTestPublication), WithNotificationSink(sink))

	for range 2 {
		if _, err := svc.Submit(context.Background(), "mer-1", "run-1", domain.VerdictApproved, "looks good", "987"); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	if len(sink.intents) != 2 {
		t.Fatalf("notification attempts = %d, want 2 so durable source-key dedupe can recover retries", len(sink.intents))
	}
	for _, intent := range sink.intents {
		if intent.Type != domain.NotificationReviewCompleted || intent.SourceKey != "review_run:run-1" || intent.PRNumber != 42 || intent.PRTitle != "Fix checkout" {
			t.Fatalf("notification intent = %+v", intent)
		}
	}
}

func TestSubmitEmitsChangesRequestedNotification(t *testing.T) {
	st := &fakeStore{ok: true, run: domain.ReviewRun{
		ID: "run-2", SessionID: "mer-1", PRURL: "https://github.com/acme/app/pull/43", Status: domain.ReviewRunRunning,
	}}
	sink := &fakeNotificationSink{}
	svc := New(nil, st, WithNotificationSink(sink))

	if _, err := svc.Submit(context.Background(), "mer-1", "run-2", domain.VerdictChangesRequested, "fix it", ""); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if len(sink.intents) != 1 || sink.intents[0].Type != domain.NotificationReviewChangesRequested {
		t.Fatalf("notification intents = %+v", sink.intents)
	}
}

func TestSubmitManySkipsSupersededRunAndRecordsSiblings(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	st := &fakeStore{
		ok: true,
		batchRuns: []domain.ReviewRun{
			{ID: "run-1", SessionID: "mer-1", BatchID: "batch-1", PRURL: "pr1", TargetSHA: "sha1", Status: domain.ReviewRunRunning},
			// A newer-commit trigger superseded run-2 while the reviewer was still
			// working on the original batch.
			{ID: "run-2", SessionID: "mer-1", BatchID: "batch-1", PRURL: "pr2", TargetSHA: "sha2", Status: domain.ReviewRunFailed},
		},
		prs: []domain.PullRequest{{URL: "pr1", HeadSHA: "sha1"}, {URL: "pr2", HeadSHA: "sha2-new"}},
	}
	svc := New(nil, st, WithClock(func() time.Time { return now }))

	runs, err := svc.SubmitMany(context.Background(), "mer-1", []SubmittedReview{
		{RunID: "run-1", Verdict: domain.VerdictChangesRequested, Body: "fix pr1"},
		{RunID: "run-2", Verdict: domain.VerdictChangesRequested, Body: "fix pr2"},
	})
	if err != nil {
		t.Fatalf("SubmitMany must record valid siblings when one run was superseded: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != "run-1" || runs[0].Status != domain.ReviewRunComplete {
		t.Fatalf("want only run-1 recorded, got %+v", runs)
	}
}

func TestSubmitManyRejectsOnlySupersededRuns(t *testing.T) {
	st := &fakeStore{
		ok: true,
		batchRuns: []domain.ReviewRun{{
			ID: "run-1", SessionID: "mer-1", BatchID: "batch-1", PRURL: "pr1", TargetSHA: "sha1", Status: domain.ReviewRunCancelled,
		}},
	}
	svc := New(nil, st)

	if _, err := svc.SubmitMany(context.Background(), "mer-1", []SubmittedReview{{
		RunID: "run-1", Verdict: domain.VerdictApproved,
	}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	} else if !strings.Contains(err.Error(), "superseded: run-1") {
		t.Fatalf("err = %v, want rejected run id", err)
	}
}

func TestSubmitCompletedRetryRejectsDifferentRecordedFields(t *testing.T) {
	tests := []struct {
		name           string
		body           string
		githubReviewID string
	}{
		{name: "different body", body: "different", githubReviewID: "987"},
		{name: "different review id", body: "fix it", githubReviewID: "654"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &fakeStore{ok: true, run: domain.ReviewRun{
				ID: "run-1", SessionID: "mer-1", PRURL: "pr1", TargetSHA: "sha1",
				Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested,
				Body: "fix it", GithubReviewID: "987",
			}}
			svc := New(nil, st)

			if _, err := svc.Submit(context.Background(), "mer-1", "run-1", domain.VerdictChangesRequested, tt.body, tt.githubReviewID); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
			if st.updateCalls != 0 {
				t.Fatalf("mismatched retry should not rewrite: update=%d", st.updateCalls)
			}
		})
	}
}

func TestTriggerRejectsInvalidReviewerConfigBeforeEngine(t *testing.T) {
	svc := New(nil, &fakeStore{})
	called := false
	svc.engineTrigger = func(
		_ context.Context, _ domain.SessionID, _ reviewcore.TriggerOptions,
	) (reviewcore.TriggerResult, error) {
		called = true
		return reviewcore.TriggerResult{}, nil
	}

	if _, err := svc.TriggerRequested(context.Background(), "worker-1", TriggerRequest{Config: domain.AgentConfig{Mode: "turbo"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if called {
		t.Fatal("engineTrigger should not run for invalid config")
	}

}

func TestTriggerRequestedEnablesAutoInjectOnlyAfterAPassStarts(t *testing.T) {
	off := false
	st := &fakeStore{sessionAutoInjectReview: &off}
	svc := New(nil, st)
	var gotOpts reviewcore.TriggerOptions
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, opts reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		gotOpts = opts
		return reviewcore.TriggerResult{Created: true, CreatedRuns: []domain.ReviewRun{{ID: "run-1"}}}, nil
	}

	out, err := svc.TriggerRequested(context.Background(), "worker-1", TriggerRequest{
		Harness: domain.ReviewerCodex, Source: domain.ReviewTriggerAgent, RejectReviewedHead: true, EnableAutoInject: true,
	})
	if err != nil {
		t.Fatalf("TriggerRequested: %v", err)
	}
	if !out.AutoInjectEnabled || len(st.autoInjectSets) != 1 || !st.autoInjectSets[0] {
		t.Fatalf("outcome=%+v sets=%v, want auto-inject turned on once", out, st.autoInjectSets)
	}
	if gotOpts.Source != domain.ReviewTriggerAgent || !gotOpts.RejectReviewedHead || gotOpts.Harness != domain.ReviewerCodex {
		t.Fatalf("engine opts = %+v, want the request forwarded", gotOpts)
	}

	// Already on: nothing to change and nothing to report.
	out, err = svc.TriggerRequested(context.Background(), "worker-1", TriggerRequest{Source: domain.ReviewTriggerAgent, EnableAutoInject: true})
	if err != nil {
		t.Fatalf("second TriggerRequested: %v", err)
	}
	if out.AutoInjectEnabled || len(st.autoInjectSets) != 1 {
		t.Fatalf("outcome=%+v sets=%v, want no second write", out, st.autoInjectSets)
	}
}

func TestTriggerRequestedLeavesAutoInjectWhenTheTriggerIsRejected(t *testing.T) {
	for _, tc := range []struct {
		name  string
		req   TriggerRequest
		cause error
		want  error
	}{
		{"reviewed", TriggerRequest{RejectReviewedHead: true}, reviewcore.ErrHeadAlreadyReviewed, ErrHeadAlreadyReviewed},
		{"running", TriggerRequest{RejectReviewedHead: true}, reviewcore.ErrReviewAlreadyRunning, ErrReviewAlreadyRunning},
		{"running-rerun", TriggerRequest{Rerun: true}, reviewcore.ErrReviewAlreadyRunning, ErrReviewAlreadyRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			off := false
			st := &fakeStore{sessionAutoInjectReview: &off}
			svc := New(nil, st)
			svc.engineTrigger = func(_ context.Context, _ domain.SessionID, _ reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
				return reviewcore.TriggerResult{}, fmt.Errorf("%w: PR #1 head abc is covered", tc.cause)
			}
			tc.req.Source = domain.ReviewTriggerAgent
			tc.req.EnableAutoInject = true
			_, err := svc.TriggerRequested(context.Background(), "worker-1", tc.req)
			if !errors.Is(err, tc.want) || !errors.Is(err, ErrConflict) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(st.autoInjectSets) != 0 {
				t.Fatalf("a rejected trigger changed auto-inject: %v", st.autoInjectSets)
			}
		})
	}
}

func TestTriggerRequestedRejectsDaemonOnlySourceAndContradictoryPolicy(t *testing.T) {
	svc := New(nil, &fakeStore{})
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, _ reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		t.Fatal("engine must not run")
		return reviewcore.TriggerResult{}, nil
	}
	for _, req := range []TriggerRequest{
		{Source: domain.ReviewTriggerAuto},
		{Source: "robot"},
		{Rerun: true, RejectReviewedHead: true},
	} {
		if _, err := svc.TriggerRequested(context.Background(), "worker-1", req); !errors.Is(err, ErrInvalid) {
			t.Fatalf("req %+v: err = %v, want ErrInvalid", req, err)
		}
	}
}

type fakePRRefresher struct {
	calls []string
	err   map[string]error
	// order records refreshes relative to the engine trigger.
	order *[]string
	// branchPRs, otherAuthorPRs, and findErr answer FindBranchPRs; finds
	// counts the lookups.
	branchPRs      []string
	otherAuthorPRs []string
	findErr        error
	finds          int
}

func (f *fakePRRefresher) FindBranchPRs(context.Context, domain.SessionID) (BranchPRs, error) {
	f.finds++
	return BranchPRs{Own: f.branchPRs, OtherAuthor: f.otherAuthorPRs}, f.findErr
}

func (f *fakePRRefresher) RefreshPR(_ context.Context, _ domain.SessionID, prURL string) error {
	f.calls = append(f.calls, prURL)
	if f.order != nil {
		*f.order = append(*f.order, "refresh "+prURL)
	}
	return f.err[prURL]
}

// A requested review fetches the worker's open PRs fresh first, so it reviews
// the commit really on the PR, and only then plans the pass.
func TestTriggerRequestedRefreshesOpenPRsBeforePlanning(t *testing.T) {
	var order []string
	st := &fakeStore{prs: []domain.PullRequest{
		{URL: "https://api/pr/1", HTMLURL: "https://github.com/o/r/pull/1"},
		{URL: "https://api/pr/2", HTMLURL: "https://github.com/o/r/pull/2", Merged: true},
	}}
	refresher := &fakePRRefresher{order: &order, err: map[string]error{"https://github.com/o/r/pull/1": errors.New("provider down")}}
	svc := New(nil, st, WithPRRefresher(refresher))
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, _ reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		order = append(order, "trigger")
		return reviewcore.TriggerResult{Created: true}, nil
	}

	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent, RejectReviewedHead: true}); err != nil {
		t.Fatalf("a failed best-effort refresh must fall back to stored facts: %v", err)
	}
	if strings.Join(order, ",") != "refresh https://github.com/o/r/pull/1,trigger" {
		t.Fatalf("order = %v, want the open PR refreshed (merged one skipped) before planning", order)
	}

	order = nil
	if _, err := svc.TriggerBatch(context.Background(), "mer-1", "claude-code", reviewcore.AutoBatch{EffectKey: "requested"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "trigger" {
		t.Fatalf("auto-review must not refresh (the observer just ran): %v", order)
	}
}

// Naming a PR AO does not track yet attaches it and reviews only it. If it
// cannot be fetched there is nothing to review, so that is an error.
func TestTriggerRequestedNamedPRAttachesItAndTargetsIt(t *testing.T) {
	st := &fakeStore{}
	refresher := &fakePRRefresher{}
	svc := New(nil, st, WithPRRefresher(refresher))
	var got reviewcore.TriggerOptions
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, opts reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		got = opts
		return reviewcore.TriggerResult{Created: true}, nil
	}
	url := "https://github.com/o/r/pull/9"
	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent, PRURL: " " + url + " "}); err != nil {
		t.Fatalf("TriggerRequested: %v", err)
	}
	if len(refresher.calls) != 1 || refresher.calls[0] != url || got.PRURL != url {
		t.Fatalf("refresh=%v target=%q, want the named PR attached then targeted", refresher.calls, got.PRURL)
	}

	refresher.err = map[string]error{url: fmt.Errorf("%w: owned", reviewcore.ErrPROwnedElsewhere)}
	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{PRURL: url}); !errors.Is(err, ErrPROwnedElsewhere) {
		t.Fatalf("err = %v, want the attach failure for an untracked PR", err)
	}
}

type recordingReviewRefresher struct{ prURLs []string }

func (r *recordingReviewRefresher) RequestReviewRefresh(prURL string) {
	r.prURLs = append(r.prURLs, prURL)
}

func TestSubmitRequestsReviewRefreshForProviderPostedReview(t *testing.T) {
	const prURL = "https://github.com/acme/app/pull/42"
	st := &fakeStore{
		ok:  true,
		run: domain.ReviewRun{ID: "run-1", SessionID: "mer-1", PRURL: prURL, Status: domain.ReviewRunRunning},
		prs: []domain.PullRequest{{URL: prURL, Number: 42}},
	}
	refresher := &recordingReviewRefresher{}
	svc := New(nil, st, WithPublicationVerifier(acceptTestPublication), WithThreadRefresher(refresher))

	for range 2 {
		if _, err := svc.Submit(context.Background(), "mer-1", "run-1", domain.VerdictApproved, "looks good", "987"); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	if len(refresher.prURLs) != 1 || refresher.prURLs[0] != prURL {
		t.Fatalf("refresh requests = %v, want one for %s", refresher.prURLs, prURL)
	}

	st.run = domain.ReviewRun{ID: "run-2", SessionID: "mer-1", PRURL: prURL, Status: domain.ReviewRunRunning}
	if _, err := svc.Submit(context.Background(), "mer-1", "run-2", domain.VerdictApproved, "looks good", ""); err != nil {
		t.Fatalf("Submit without provider review: %v", err)
	}
	if len(refresher.prURLs) != 1 {
		t.Fatalf("a review not posted to the provider requested a refresh: %v", refresher.prURLs)
	}
}

// A review requested right after opening a PR, before the SCM observer has
// discovered it, attaches the one open PR from the worker's branch and
// reviews it instead of failing.
func TestTriggerRequestedAttachesTheBranchPRWhenNoneIsTracked(t *testing.T) {
	var order []string
	url := "https://github.com/o/r/pull/9"
	refresher := &fakePRRefresher{order: &order, branchPRs: []string{url}}
	svc := New(nil, &fakeStore{}, WithPRRefresher(refresher))
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, _ reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		order = append(order, "trigger")
		return reviewcore.TriggerResult{Created: true}, nil
	}
	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent}); err != nil {
		t.Fatalf("TriggerRequested: %v", err)
	}
	if strings.Join(order, ",") != "refresh "+url+",trigger" {
		t.Fatalf("order = %v, want the branch PR attached before planning", order)
	}

	// A failed lookup says so, with the exact retry, instead of claiming the
	// branch has no PR.
	order = nil
	refresher.branchPRs, refresher.findErr = nil, errors.New("provider down")
	_, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "could not look up open PRs") || !strings.Contains(err.Error(), "`ao review trigger mer-1 --pr <url>`") {
		t.Fatalf("err = %v, want a lookup failure with the exact retry", err)
	}
	if len(order) != 0 {
		t.Fatalf("order = %v, want no attach and no planning", order)
	}
}

// A branch PR that cannot be attached right after the lookup found it (closed
// in between) is reported as found but not attached, keeping the claim's
// error class, and no review starts.
func TestTriggerRequestedReportsABranchPRThatCouldNotBeAttached(t *testing.T) {
	url := "https://github.com/o/r/pull/9"
	claimErr := fmt.Errorf("%w: pull request %s was not found on the provider", ErrNotFound, url)
	refresher := &fakePRRefresher{branchPRs: []string{url}, err: map[string]error{url: claimErr}}
	svc := New(nil, &fakeStore{}, WithPRRefresher(refresher))
	svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		t.Fatal("a PR that could not be attached must not start a review")
		return reviewcore.TriggerResult{}, nil
	}
	_, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want the claim's ErrNotFound kept", err)
	}
	for _, want := range []string{"found PR " + url + " on worker \"mer-1\"'s branch but could not attach it", "`ao review trigger mer-1 --pr " + url + "`"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to contain %s", err, want)
		}
	}
}

// The engine may say the worker's branch has no open PR only when a lookup
// ran and found none, not when it was skipped.
func TestTriggerRequestedTellsTheEngineWhetherTheBranchLookupFoundNone(t *testing.T) {
	var got []bool
	trigger := func(_ context.Context, _ domain.SessionID, opts reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		got = append(got, opts.BranchPRLookupFoundNone)
		return reviewcore.TriggerResult{Created: true}, nil
	}
	open := &fakeStore{prs: []domain.PullRequest{{URL: "https://github.com/o/r/pull/8"}}}
	for _, svc := range []*Service{
		New(nil, &fakeStore{}, WithPRRefresher(&fakePRRefresher{})),
		New(nil, &fakeStore{}, WithPRRefresher(namedPRRefresher{})),
		New(nil, open, WithPRRefresher(&fakePRRefresher{})),
		New(nil, &fakeStore{}),
	} {
		svc.engineTrigger = trigger
		if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent}); err != nil {
			t.Fatalf("TriggerRequested: %v", err)
		}
	}
	if fmt.Sprint(got) != "[true false false false]" {
		t.Fatalf("lookup found none = %v, want true only after a lookup that found nothing", got)
	}
}

// namedPRRefresher refreshes named PRs but cannot look up a branch's PRs.
type namedPRRefresher struct{}

func (namedPRRefresher) RefreshPR(context.Context, domain.SessionID, string) error { return nil }

// A session whose tracked PR was closed or merged may have opened a new PR on
// the same branch. With no open tracked PR, the branch lookup still runs and
// attaches it.
func TestTriggerRequestedAttachesTheBranchPRWhenOnlyAClosedPRIsTracked(t *testing.T) {
	var order []string
	url := "https://github.com/o/r/pull/9"
	st := &fakeStore{prs: []domain.PullRequest{{URL: "https://api/pr/8", HTMLURL: "https://github.com/o/r/pull/8", Closed: true}}}
	refresher := &fakePRRefresher{order: &order, branchPRs: []string{url}}
	svc := New(nil, st, WithPRRefresher(refresher))
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, _ reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		order = append(order, "trigger")
		return reviewcore.TriggerResult{Created: true}, nil
	}
	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent, RejectReviewedHead: true}); err != nil {
		t.Fatalf("TriggerRequested: %v", err)
	}
	if strings.Join(order, ",") != "refresh "+url+",trigger" {
		t.Fatalf("order = %v, want the open branch PR attached before planning", order)
	}
}

func TestTriggerRequestedNamesEachBranchPRWhenSeveralAreOpen(t *testing.T) {
	refresher := &fakePRRefresher{branchPRs: []string{"https://github.com/o/r/pull/9", "https://github.com/o/r/pull/10"}}
	svc := New(nil, &fakeStore{}, WithPRRefresher(refresher))
	svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		t.Fatal("ambiguous branch PRs must not start a review")
		return reviewcore.TriggerResult{}, nil
	}
	_, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	for _, want := range []string{"`ao review trigger mer-1 --pr https://github.com/o/r/pull/9`", "`ao review trigger mer-1 --pr https://github.com/o/r/pull/10`"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to contain %s", err, want)
		}
	}
	if len(refresher.calls) != 0 {
		t.Fatalf("attached %v, want nothing attached", refresher.calls)
	}
}

// A PR another developer opened on a branch of the same name is not attached
// on its own, the rule the SCM observer follows; the error says a PR from
// another author was found and gives the --pr override.
func TestTriggerRequestedDoesNotAttachAnotherAuthorsBranchPR(t *testing.T) {
	url := "https://github.com/o/r/pull/9"
	refresher := &fakePRRefresher{otherAuthorPRs: []string{url}}
	svc := New(nil, &fakeStore{}, WithPRRefresher(refresher))
	svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		t.Fatal("another author's PR must not start a review")
		return reviewcore.TriggerResult{}, nil
	}
	_, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	for _, want := range []string{"found a PR from another author on its branch", "`ao review trigger mer-1 --pr " + url + "`"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to contain %s", err, want)
		}
	}
	if len(refresher.calls) != 0 {
		t.Fatalf("attached %v, want nothing attached", refresher.calls)
	}
}

// The worker's own PR is still attached when another author also has one on
// a branch of the same name.
func TestTriggerRequestedAttachesTheOwnBranchPRBesideAnotherAuthors(t *testing.T) {
	var order []string
	own := "https://github.com/o/r/pull/9"
	refresher := &fakePRRefresher{order: &order, branchPRs: []string{own}, otherAuthorPRs: []string{"https://github.com/o/r/pull/10"}}
	svc := New(nil, &fakeStore{}, WithPRRefresher(refresher))
	svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		order = append(order, "trigger")
		return reviewcore.TriggerResult{Created: true}, nil
	}
	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent}); err != nil {
		t.Fatalf("TriggerRequested: %v", err)
	}
	if strings.Join(order, ",") != "refresh "+own+",trigger" {
		t.Fatalf("order = %v, want only the worker's own PR attached", order)
	}
}

// Naming a PR with --pr stays the override: it is attached as named, without
// a branch lookup or an authorship check.
func TestTriggerRequestedNamedPRSkipsTheBranchLookup(t *testing.T) {
	var order []string
	url := "https://github.com/o/r/pull/9"
	refresher := &fakePRRefresher{order: &order, otherAuthorPRs: []string{url}}
	svc := New(nil, &fakeStore{}, WithPRRefresher(refresher))
	svc.engineTrigger = func(_ context.Context, _ domain.SessionID, opts reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		order = append(order, "trigger "+opts.PRURL)
		return reviewcore.TriggerResult{Created: true}, nil
	}
	if _, err := svc.TriggerRequested(context.Background(), "mer-1", TriggerRequest{Source: domain.ReviewTriggerAgent, PRURL: url}); err != nil {
		t.Fatalf("TriggerRequested: %v", err)
	}
	if strings.Join(order, ",") != "refresh "+url+",trigger "+url || refresher.finds != 0 {
		t.Fatalf("order = %v finds = %d, want the named PR attached and reviewed without a branch lookup", order, refresher.finds)
	}
}

func TestAutomaticReportRequiresOwnedParent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session domain.SessionID
		batch   string
		status  domain.ReviewRunStatus
	}{
		{"another task", "other", reviewcore.WorkflowBatchID("effect"), domain.ReviewRunRunning},
		{"legacy panel", "worker", "old", domain.ReviewRunRunning},
		{"retired panel", "worker", reviewcore.WorkflowBatchID("effect"), domain.ReviewRunFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := domain.ReviewRun{ID: "parent", SessionID: tc.session, BatchID: tc.batch, PanelSnapshot: "saved", Status: tc.status, TriggerSource: domain.ReviewTriggerAuto}
			report := domain.ReviewRun{ID: "report", SessionID: "worker", ParentRunID: parent.ID, Status: domain.ReviewRunRunning, TriggerSource: domain.ReviewTriggerAuto}
			st := &fakeStore{batchRuns: []domain.ReviewRun{parent, report}}
			_, err := New(nil, st).SubmitMany(t.Context(), "worker", []SubmittedReview{{RunID: report.ID, Verdict: domain.VerdictApproved}})
			if !errors.Is(err, ErrInvalid) || st.updateCalls != 0 {
				t.Fatal("unowned report accepted", err, st.updateCalls)
			}
		})
	}
}

func TestPanelSubmissionGuards(t *testing.T) {
	for _, tc := range []struct {
		name       string
		run        domain.ReviewRun
		providerID string
		wantError  bool
	}{
		{name: "main waits for all reports", run: domain.ReviewRun{PanelSnapshot: "saved"}, wantError: true},
		{name: "support cannot submit a provider review ID", run: domain.ReviewRun{ParentRunID: "main"}, providerID: "123", wantError: true},
		{name: "support result is internal", run: domain.ReviewRun{ParentRunID: "main"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run.ID, tc.run.SessionID, tc.run.Status = "run", "worker", domain.ReviewRunRunning
			st := &fakeStore{run: tc.run, ok: true}
			notifications := &fakeNotificationSink{}
			svc := New(nil, st, WithNotificationSink(notifications))
			_, err := svc.Submit(t.Context(), "worker", "run", domain.VerdictApproved, "checked", tc.providerID)
			if (err != nil) != tc.wantError {
				t.Fatalf("error=%v", err)
			}
			if len(notifications.intents) != 0 {
				t.Fatal("internal or premature review notified worker")
			}
			if tc.wantError && st.updateCalls != 0 {
				t.Fatal("rejected result mutated review")
			}
		})
	}
}

func acceptTestPublication(context.Context, domain.ReviewRun, string, ports.SCMReviewPublicationVerifier) error {
	return nil
}

func TestSubmitKeepsUnverifiedResultRunning(t *testing.T) {
	providerErr := errors.New("provider unavailable")
	for _, unavailable := range []bool{false, true} {
		st := &fakeStore{ok: true, run: domain.ReviewRun{ID: "run", SessionID: "worker", PRURL: "pr", Status: domain.ReviewRunRunning}}
		svc := New(nil, st)
		if !unavailable {
			svc.publicationVerifier = func(context.Context, domain.ReviewRun, string, ports.SCMReviewPublicationVerifier) error {
				return providerErr
			}
		}
		_, err := svc.Submit(t.Context(), "worker", "run", domain.VerdictChangesRequested, "fix", "123")
		if !unavailable && !errors.Is(err, providerErr) {
			t.Fatalf("provider error was lost: %v", err)
		}
		if !errors.Is(err, ErrInvalid) || st.updateCalls != 0 || st.run.Status != domain.ReviewRunRunning {
			t.Fatalf("unverified result became immutable: %+v %v", st.run, err)
		}
	}
}

func TestDraftProviderIDErrorExplainsSynthesisRecovery(t *testing.T) {
	st := &fakeStore{ok: true, run: domain.ReviewRun{ID: "draft", SessionID: "worker", ParentRunID: "panel", Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved}}
	svc := New(nil, st)
	_, err := svc.Submit(t.Context(), "worker", "draft", domain.VerdictApproved, "ready", "123")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v", err)
	}
	for _, want := range []string{"primary draft", "ao review ls worker --json", "final queue", "rerun a failed panel", "do not publish a duplicate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q: %v", want, err)
		}
	}
	if st.updateCalls != 0 {
		t.Fatal("draft was changed")
	}
}

func TestFailedPanelSubmissionDoesNotClaimItIsWaiting(t *testing.T) {
	st := &fakeStore{ok: true, run: domain.ReviewRun{ID: "panel", SessionID: "worker", PanelSnapshot: "saved", Status: domain.ReviewRunFailed}}
	_, err := New(nil, st).Submit(t.Context(), "worker", "panel", domain.VerdictApproved, "ready", "123")
	if err == nil || strings.Contains(err.Error(), "waiting") || st.updateCalls != 0 {
		t.Fatalf("failed panel: %v; writes=%d", err, st.updateCalls)
	}
}
