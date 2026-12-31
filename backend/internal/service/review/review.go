// Package review is the daemon's HTTP-facing code-review service boundary. The
// core orchestration lives in internal/review; this layer is the thin contract
// the API controller depends on and delegates to the engine, so the same engine
// can also back a future in-process CLI trigger.
package review

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
)

// errRunSuperseded marks a run that became terminal before its result arrived.
// SubmitMany treats it as stale input so it cannot strand valid sibling results
// in the same reviewer submission.
var errRunSuperseded = errors.New("review: run is no longer running")

// ErrInvalid and ErrNotFound re-export the engine sentinels so the HTTP
// controller maps service failures to 422/404 without importing the core.
var (
	ErrInvalid              = reviewcore.ErrInvalid
	ErrNotFound             = reviewcore.ErrNotFound
	ErrConflict             = reviewcore.ErrConflict
	ErrReviewAlreadyRunning = reviewcore.ErrReviewAlreadyRunning
	ErrFeedbackOutstanding  = reviewcore.ErrFeedbackOutstanding
	ErrHeadAlreadyReviewed  = reviewcore.ErrHeadAlreadyReviewed
	ErrPROwnedElsewhere     = reviewcore.ErrPROwnedElsewhere
	ErrAgentBinaryNotFound  = ports.ErrAgentBinaryNotFound
)

// Manager is the reviews surface the HTTP controller depends on.
type Manager interface {
	TaskReviewerSettings(context.Context, domain.SessionID) (domain.TaskReviewerSettings, error)
	TaskReviewerMode(context.Context, domain.SessionID) (string, error)
	SaveTaskReviewerSettings(context.Context, domain.SessionID, domain.TaskReviewerSettings) (domain.TaskReviewerSettings, error)
	RecoverChatReviewers(ctx context.Context) error
	TriggerRequested(ctx context.Context, workerID domain.SessionID, req TriggerRequest) (TriggerOutcome, error)
	RequestRereview(ctx context.Context, workerID domain.SessionID, prURL, reviewer string) error
	ResolveReviewComment(ctx context.Context, workerID domain.SessionID, prURL, commentURL string) error
	Cancel(ctx context.Context, workerID domain.SessionID) (reviewcore.CancelResult, error)
	TerminateReviewer(ctx context.Context, workerID domain.SessionID, body string) error
	ArchiveReviewer(ctx context.Context, workerID domain.SessionID) error
	TeardownReviewerTerminal(ctx context.Context, workerID domain.SessionID) error
	RestoreReviewer(ctx context.Context, workerID domain.SessionID) error
	ResumeReviewer(ctx context.Context, workerID domain.SessionID) error
	SwitchReviewer(ctx context.Context, workerID domain.SessionID, harness domain.ReviewerHarness, config domain.AgentConfig) (reviewcore.SessionReviews, error)
	ApplyReviewActivitySignal(ctx context.Context, reviewSessionID string, signal ActivitySignal) error
	Submit(ctx context.Context, workerID domain.SessionID, runID string, verdict domain.ReviewVerdict, body, githubReviewID string) (domain.ReviewRun, error)
	SubmitMany(ctx context.Context, workerID domain.SessionID, reviews []SubmittedReview) ([]domain.ReviewRun, error)
	List(ctx context.Context, workerID domain.SessionID) (reviewcore.SessionReviews, error)
}

// Service is the API-facing review service. It delegates to the core engine.
type Service struct {
	DispatchGate        *dispatch.Gate
	requestReview       func(context.Context, domain.SessionID, string, string, bool) (domain.ReviewRequest, error)
	engine              *reviewcore.Engine
	store               Store
	requester           ports.SCMReviewRequester
	resolver            ports.SCMReviewResolver
	clock               func() time.Time
	codexOperationGate  ports.CodexOperationGate
	notifications       reviewNotificationSink
	prRefresher         PRRefresher
	reviewRefresher     ThreadRefresher
	publicationVerifier PublicationVerifier
	// engineTrigger indirects the engine's source-tagged trigger so the
	// instrumented path can be exercised without standing up a full engine and
	// its eighteen-method store. Defaulted in New; only tests replace it.
	engineTrigger func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error)
}

type reviewNotificationSink interface {
	Notify(context.Context, ports.NotificationIntent) error
}

var _ Manager = (*Service)(nil)

// RecoverChatReviewers restores durable reviewer-owned Chat controllers after
// daemon startup. It is intentionally part of the required manager contract so
// startup wiring cannot silently omit it.
func (s *Service) RecoverChatReviewers(ctx context.Context) error {
	return s.engine.RecoverChatReviewers(ctx)
}

// Store is the review_run persistence surface owned by the service submit path.
type Store interface {
	GetReviewByID(ctx context.Context, id string) (domain.Review, bool, error)
	UpdateReviewActivity(ctx context.Context, id string, state domain.ActivityState, agentSessionID, launchID string) (bool, error)
	GetReviewRun(ctx context.Context, id string) (domain.ReviewRun, bool, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error)
	SetSessionAutoInjectReview(ctx context.Context, id domain.SessionID, autoInject bool, updatedAt time.Time) (bool, error)
	UpdateReviewRunResult(ctx context.Context, id string, status domain.ReviewRunStatus, verdict domain.ReviewVerdict, body, githubReviewID string, autoInjectReview bool) (bool, error)
	ListPRsBySession(ctx context.Context, id domain.SessionID) ([]domain.PullRequest, error)
	ListPRReviews(ctx context.Context, prURL string) ([]domain.PullRequestReview, error)
	ListPRComments(ctx context.Context, prURL string) ([]domain.PullRequestComment, error)
	// MarkPRReviewThreadResolved records a thread resolved along with all its
	// comments; the PR summary reads a thread's state from the thread row.
	MarkPRReviewThreadResolved(ctx context.Context, prURL, threadID string) error
}

// PRRefresher fetches one pull request fresh from its provider and records it
// on the worker session. It attaches a PR the session does not track yet, but
// never takes one over from another active session.
type PRRefresher interface {
	RefreshPR(ctx context.Context, workerID domain.SessionID, prURL string) error
}

// BranchPRFinder finds open PRs from the worker's own branch that AO does not
// track yet, so a review requested right after opening a PR can attach it
// instead of failing until the SCM observer's next poll.
type BranchPRFinder interface {
	FindBranchPRs(ctx context.Context, workerID domain.SessionID) (BranchPRs, error)
}

// BranchPRs are the open PR URLs a branch lookup found, split by who opened
// them.
type BranchPRs struct {
	// Own are the PRs opened by the account AO is signed in with.
	Own []string
	// OtherAuthor are the PRs another account opened on the same branch; they
	// are attached only when named with --pr.
	OtherAuthor []string
}

// prRefreshTimeout bounds the provider fetch a trigger waits for before
// falling back to the PR facts AO already has.
const prRefreshTimeout = 10 * time.Second

// Option customizes the review service.
type Option func(*Service)

// WithPRRefresher refreshes a worker's PRs from the provider before a
// requested review, so the pass covers the commit actually on the PR.
func WithPRRefresher(r PRRefresher) Option {
	return func(s *Service) { s.prRefresher = r }
}

// ThreadRefresher asks SCM observation to read one PR's review threads now
// rather than on its next scheduled poll. It must not block.
type ThreadRefresher interface {
	RequestReviewRefresh(prURL string)
}

// WithThreadRefresher refreshes a PR's review threads as soon as an AO review
// posted to the provider is submitted, so its comments reach the worker
// without waiting for the poller to notice them.
func WithThreadRefresher(r ThreadRefresher) Option {
	return func(s *Service) { s.reviewRefresher = r }
}

// WithClock overrides the service clock for tests.
func WithClock(clock func() time.Time) Option {
	return func(s *Service) { s.clock = clock }
}

// WithReviewRequester wires provider-backed re-review requests.
func WithReviewRequester(requester ports.SCMReviewRequester) Option {
	return func(s *Service) { s.requester = requester }
}

// WithReviewResolver wires provider-backed review-thread resolution.
func WithReviewResolver(resolver ports.SCMReviewResolver) Option {
	return func(s *Service) { s.resolver = resolver }
}

// A workflow supplies its verified receipt reader. Native reviews use the
// daemon's configured provider.
type PublicationVerifier func(context.Context, domain.ReviewRun, string, ports.SCMReviewPublicationVerifier) error

// WithPublicationVerifier confirms a canonical provider review ID belongs to
// this run's PR before making the result immutable.
func WithPublicationVerifier(verify PublicationVerifier) Option {
	return func(s *Service) { s.publicationVerifier = verify }
}

// WithNotificationSink publishes durable review results after their run has
// reached complete. The run id is the dedupe key, so submit retries are safe.
func WithNotificationSink(sink reviewNotificationSink) Option {
	return func(s *Service) { s.notifications = sink }
}

// WithCodexAccountOperationGate prevents new Codex reviewer controllers from
// entering while the device-global Codex credential is changing.
func WithCodexAccountOperationGate(gate ports.CodexOperationGate) Option {
	return func(s *Service) { s.codexOperationGate = gate }
}

// New wraps a core review engine as the API-facing service.
func New(engine *reviewcore.Engine, store Store, opts ...Option) *Service {
	s := &Service{
		engine: engine,
		store:  store,
		clock:  func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.engineTrigger == nil {
		s.engineTrigger = func(ctx context.Context, workerID domain.SessionID, opts reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
			return s.engine.TriggerWithOptions(ctx, workerID, opts)
		}
	}
	return s
}

// RequestRereview asks the SCM provider to request another review from reviewer
// on one of the worker session's tracked PRs.
func (s *Service) RequestRereview(ctx context.Context, workerID domain.SessionID, prURL, reviewer string) error {
	reviewer = strings.TrimSpace(strings.TrimPrefix(reviewer, "@"))
	if workerID == "" {
		return fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if reviewer == "" {
		return fmt.Errorf("%w: reviewer is required", ErrInvalid)
	}
	if s.requester == nil {
		return fmt.Errorf("%w: review request provider is unavailable", ErrInvalid)
	}
	prs, err := s.store.ListPRsBySession(ctx, workerID)
	if err != nil {
		return err
	}
	if len(prs) == 0 {
		return fmt.Errorf("%w: worker %q has no PR", ErrInvalid, workerID)
	}
	pr, ok := selectRereviewPR(prs, prURL)
	if !ok {
		return fmt.Errorf("%w: pull request is not tracked for worker %q", ErrNotFound, workerID)
	}
	if pr.Closed || pr.Merged {
		return fmt.Errorf("%w: pull request is not open", ErrInvalid)
	}
	if !reviewerReviewedPR(ctx, s.store, pr.URL, reviewer) {
		return fmt.Errorf("%w: reviewer %q has not reviewed this PR", ErrInvalid, reviewer)
	}
	ref, err := reviewRequestRef(pr)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := s.requester.RequestReview(ctx, ports.SCMReviewRequest{PR: ref, Reviewer: reviewer}); err != nil {
		if errors.Is(err, ports.ErrSCMNotFound) {
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		if errors.Is(err, ports.ErrSCMUnsupported) {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		return err
	}
	return nil
}

func selectRereviewPR(prs []domain.PullRequest, prURL string) (domain.PullRequest, bool) {
	want := strings.TrimSpace(prURL)
	if want == "" && len(prs) == 1 {
		return prs[0], true
	}
	for _, pr := range prs {
		if pr.URL == want || pr.HTMLURL == want {
			return pr, true
		}
	}
	return domain.PullRequest{}, false
}

func reviewerReviewedPR(ctx context.Context, store Store, prURL, reviewer string) bool {
	reviews, err := store.ListPRReviews(ctx, prURL)
	if err != nil {
		return false
	}
	for _, review := range reviews {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(review.Author), "@"), reviewer) {
			return true
		}
	}
	comments, err := store.ListPRComments(ctx, prURL)
	if err != nil {
		return false
	}
	for _, comment := range comments {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(comment.Author), "@"), reviewer) {
			return true
		}
	}
	return false
}

func reviewRequestRef(pr domain.PullRequest) (ports.SCMPRRef, error) {
	repo := ports.SCMRepo{Provider: pr.Provider, Host: pr.Host, Repo: pr.Repo}
	if repo.Provider == "" {
		repo.Provider = providerFromPRURL(pr.URL)
	}
	if repo.Host == "" {
		repo.Host = hostFromPRURL(pr.URL)
	}
	if repo.Repo != "" {
		parts := strings.SplitN(repo.Repo, "/", 2)
		if len(parts) == 2 {
			repo.Owner = parts[0]
			repo.Name = parts[1]
		}
	}
	if repo.Provider == "github" && (repo.Owner == "" || repo.Name == "") {
		owner, name := githubOwnerRepoFromPRURL(pr.URL)
		repo.Owner, repo.Name = owner, name
		if repo.Repo == "" && owner != "" && name != "" {
			repo.Repo = owner + "/" + name
		}
	}
	if pr.Number <= 0 || repo.Provider == "" || repo.Owner == "" || repo.Name == "" {
		return ports.SCMPRRef{}, fmt.Errorf("invalid pull request reference")
	}
	return ports.SCMPRRef{Repo: repo, Number: pr.Number, URL: pr.URL}, nil
}

func providerFromPRURL(raw string) string {
	if strings.Contains(raw, "/-/merge_requests/") {
		return "gitlab"
	}
	if strings.Contains(raw, "/pull/") {
		return "github"
	}
	return ""
}

func hostFromPRURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func githubOwnerRepoFromPRURL(raw string) (string, string) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 4 && parts[2] == "pull" {
		return parts[0], parts[1]
	}
	return "", ""
}

// ResolveReviewComment resolves the provider review thread that owns the given
// unresolved review comment.
func (s *Service) ResolveReviewComment(ctx context.Context, workerID domain.SessionID, prURL, commentURL string) error {
	commentURL = strings.TrimSpace(commentURL)
	if workerID == "" {
		return fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if commentURL == "" {
		return fmt.Errorf("%w: comment URL is required", ErrInvalid)
	}
	if s.resolver == nil {
		return fmt.Errorf("%w: review resolver provider is unavailable", ErrInvalid)
	}
	prs, err := s.store.ListPRsBySession(ctx, workerID)
	if err != nil {
		return err
	}
	pr, ok := selectRereviewPR(prs, prURL)
	if !ok {
		return fmt.Errorf("%w: pull request is not tracked for worker %q", ErrNotFound, workerID)
	}
	comments, err := s.store.ListPRComments(ctx, pr.URL)
	if err != nil {
		return err
	}
	var target domain.PullRequestComment
	for _, comment := range comments {
		if comment.URL == commentURL {
			target = comment
			break
		}
	}
	if target.ThreadID == "" {
		return fmt.Errorf("%w: review comment is not tracked for this PR", ErrNotFound)
	}
	if target.Resolved {
		// Already resolved on the provider; make sure the thread row agrees.
		return s.store.MarkPRReviewThreadResolved(ctx, pr.URL, target.ThreadID)
	}
	ref, err := reviewRequestRef(pr)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := s.resolver.ResolveReviewThread(ctx, ports.SCMReviewResolveRequest{PR: ref, ThreadID: target.ThreadID}); err != nil {
		if errors.Is(err, ports.ErrSCMNotFound) {
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		if errors.Is(err, ports.ErrSCMUnsupported) {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		return err
	}
	// Mark the whole thread, not just this comment: the summary takes a thread's
	// state from its row, so a comment-only mark left the card open until the next poll.
	if err := s.store.MarkPRReviewThreadResolved(ctx, pr.URL, target.ThreadID); err != nil {
		return err
	}
	return nil
}

// TriggerRequest is a client-requested review pass with its same-commit and
// feedback policy.
type TriggerRequest struct {
	RequestID string
	Publish   *bool
	Harness   domain.ReviewerHarness
	Config    domain.AgentConfig
	// Source is manual (a person) or agent (an AO session through the CLI).
	// Automatic passes come only from the daemon through TriggerBatch.
	Source        domain.ReviewTriggerSource
	InterfaceMode domain.ReviewerInterfaceMode
	// PRURL restricts the pass to one PR, attaching it to the worker first when
	// AO does not track it yet.
	PRURL              string
	RejectReviewedHead bool
	Rerun              bool
	// EnableAutoInject turns on the worker session's review auto-inject once a
	// pass has started, so the reviewer's PR review comments reach the worker.
	EnableAutoInject bool
}

// TriggerOutcome is the trigger result plus whether this request turned the
// session's review auto-inject on.
type TriggerOutcome struct {
	Requested *domain.ReviewRequest
	reviewcore.TriggerResult
	AutoInjectEnabled bool
}

// TriggerRequested starts a client-requested review pass.
func (s *Service) TriggerRequested(ctx context.Context, workerID domain.SessionID, req TriggerRequest) (TriggerOutcome, error) {
	if !s.DispatchGate.Enter() {
		return TriggerOutcome{}, dispatch.ErrPaused
	}
	defer s.DispatchGate.Leave()
	source := req.Source
	if source == "" {
		source = domain.ReviewTriggerManual
	}
	if source != domain.ReviewTriggerManual && source != domain.ReviewTriggerAgent {
		return TriggerOutcome{}, fmt.Errorf("%w: review trigger source must be %q or %q", ErrInvalid, domain.ReviewTriggerManual, domain.ReviewTriggerAgent)
	}
	if mode := req.InterfaceMode; mode != "" && mode != domain.ReviewerInterfaceChat && mode != domain.ReviewerInterfaceTUI {
		return TriggerOutcome{}, fmt.Errorf("%w: unknown reviewer interface mode %q", ErrInvalid, mode)
	}
	if req.Rerun && req.RejectReviewedHead {
		return TriggerOutcome{}, fmt.Errorf("%w: rerun cannot be combined with rejecting an already-reviewed head", ErrInvalid)
	}
	session, found, err := s.store.GetSession(ctx, workerID)
	if err != nil {
		return TriggerOutcome{}, err
	}
	if found && session.TaskType.Eligibility().RequestedPRReview {
		if !domain.PRReviewWorkflowEnabled {
			return TriggerOutcome{}, fmt.Errorf("%w: PR Review is temporarily disabled", ErrInvalid)
		}
		if s.requestReview == nil {
			return TriggerOutcome{}, fmt.Errorf("%w: review target resolver unavailable", ErrInvalid)
		}
		if req.Harness != "" || !req.Config.IsZero() || req.InterfaceMode != "" {
			return TriggerOutcome{}, fmt.Errorf("%w: configure the task reviewer settings before requesting an independent review", ErrInvalid)
		}
		if strings.TrimSpace(req.RequestID) == "" {
			return TriggerOutcome{}, fmt.Errorf("%w: requestId is required for a PR Review attempt", ErrInvalid)
		}
		publish := true
		if req.Publish != nil {
			publish = *req.Publish
		}
		requested, err := s.requestReview(ctx, workerID, req.PRURL, req.RequestID, publish)
		return TriggerOutcome{Requested: &requested}, err
	}
	branchLookupFoundNone, err := s.refreshPRs(ctx, workerID, strings.TrimSpace(req.PRURL))
	if err != nil {
		return TriggerOutcome{}, err
	}
	result, err := s.triggerWithOptions(ctx, workerID, reviewcore.TriggerOptions{
		Harness:                 req.Harness,
		Config:                  req.Config,
		Source:                  source,
		InterfaceMode:           req.InterfaceMode,
		PRURL:                   strings.TrimSpace(req.PRURL),
		RejectReviewedHead:      req.RejectReviewedHead,
		Rerun:                   req.Rerun,
		BranchPRLookupFoundNone: branchLookupFoundNone,
	})
	if err != nil {
		return TriggerOutcome{}, err
	}
	outcome := TriggerOutcome{TriggerResult: result}
	if !req.EnableAutoInject {
		return outcome, nil
	}
	// Only after a pass exists: a rejected or failed trigger must not change
	// the session's feedback policy. Delivery reads the session's live setting
	// when the result arrives, so turning it on now covers this pass.
	session, ok, err := s.store.GetSession(ctx, workerID)
	if err != nil {
		return TriggerOutcome{}, err
	}
	if !ok {
		return TriggerOutcome{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	if session.AutoInjectReview {
		return outcome, nil
	}
	updated, err := s.store.SetSessionAutoInjectReview(ctx, workerID, true, s.clock())
	if err != nil {
		return TriggerOutcome{}, fmt.Errorf("enable review auto-inject: %w", err)
	}
	outcome.AutoInjectEnabled = updated
	return outcome, nil
}

// refreshPRs fetches the worker's PRs fresh from the provider before a
// requested review, so the pass reviews the commit really on the PR rather than
// whatever the SCM observer last saw. A named PR is attached first when AO does
// not track it yet; failing to fetch it is an error, because there is nothing
// else to review. Refreshing already-tracked PRs is best effort: on failure the
// trigger proceeds with the facts AO has, and its same-commit checks still
// report a push AO has not observed. It reports whether a lookup of the
// worker's branch ran and found no open PR.
func (s *Service) refreshPRs(ctx context.Context, workerID domain.SessionID, prURL string) (bool, error) {
	if s.prRefresher == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, prRefreshTimeout)
	defer cancel()
	tracked, err := s.store.ListPRsBySession(ctx, workerID)
	if err != nil {
		return false, err
	}
	if prURL == "" && !hasOpenPR(tracked) {
		return s.attachBranchPR(ctx, workerID)
	}
	if prURL != "" {
		known := false
		for _, pr := range tracked {
			if pr.URL == prURL || pr.HTMLURL == prURL {
				known = true
				break
			}
		}
		if err := s.prRefresher.RefreshPR(ctx, workerID, prURL); err != nil && !known {
			return false, err
		} else if err != nil {
			slog.Default().WarnContext(ctx, "review trigger: refresh named PR failed; using stored facts", "session", workerID, "err", err)
		}
		return false, nil
	}
	for _, pr := range tracked {
		if pr.Merged || pr.Closed {
			continue
		}
		if err := s.prRefresher.RefreshPR(ctx, workerID, firstNonEmpty(pr.HTMLURL, pr.URL)); err != nil {
			slog.Default().WarnContext(ctx, "review trigger: refresh PR failed; using stored facts", "session", workerID, "err", err)
		}
	}
	return false, nil
}

// hasOpenPR reports whether any tracked PR is still open. A session whose
// only tracked PRs are closed or merged may have opened a new one on the same
// branch.
func hasOpenPR(prs []domain.PullRequest) bool {
	for _, pr := range prs {
		if !pr.Merged && !pr.Closed {
			return true
		}
	}
	return false
}

// attachBranchPR attaches the one open PR from the worker's branch when AO
// tracks no open PR yet, typically because the PR was opened moments ago. Finding
// nothing leaves the engine to report that no PR is tracked, and is reported
// as true so the engine can say the branch has none; a failed lookup, several
// candidates, and a PR another account opened are reported with the exact
// retry command. Another account's PR is never attached without --pr, the
// same rule the SCM observer follows.
func (s *Service) attachBranchPR(ctx context.Context, workerID domain.SessionID) (bool, error) {
	finder, ok := s.prRefresher.(BranchPRFinder)
	if !ok {
		return false, nil
	}
	found, err := finder.FindBranchPRs(ctx, workerID)
	if err != nil {
		// Nothing is tracked, so the review cannot go ahead; say the lookup
		// failed rather than that the branch has no PR.
		slog.Default().WarnContext(ctx, "review trigger: find PR on worker branch failed", "session", workerID, "err", err)
		return false, fmt.Errorf("%w: Orchestrator is not tracking an open PR for worker %q yet and could not look up open PRs from its branch (%w); if you just opened one, run `ao review trigger %s --pr <url>` with that PR's URL", ErrInvalid, workerID, err, workerID)
	}
	switch len(found.Own) {
	case 0:
		if len(found.OtherAuthor) > 0 {
			return false, fmt.Errorf("%w: Orchestrator is not tracking an open PR for worker %q yet; found a PR from another author on its branch, which Orchestrator does not attach automatically; to review it anyway, run %s", ErrInvalid, workerID, retryCommands(workerID, found.OtherAuthor))
		}
		return true, nil
	case 1:
		// The PR may have closed since the lookup, seconds ago; say it was
		// found, so a not-found or not-open error does not read as a miss.
		prURL := found.Own[0]
		if err := s.prRefresher.RefreshPR(ctx, workerID, prURL); err != nil {
			return false, fmt.Errorf("found PR %s on worker %q's branch but could not attach it: %w; run `ao review trigger %s --pr %s` to try again", prURL, workerID, err, workerID, prURL)
		}
		return false, nil
	}
	return false, fmt.Errorf("%w: worker %q has %d open PRs from its branch that Orchestrator does not track yet; name one: %s", ErrInvalid, workerID, len(found.Own), retryCommands(workerID, found.Own))
}

// retryCommands lists the `ao review trigger --pr` command for each URL.
func retryCommands(workerID domain.SessionID, urls []string) string {
	cmds := make([]string, len(urls))
	for i, prURL := range urls {
		cmds[i] = fmt.Sprintf("`ao review trigger %s --pr %s`", workerID, prURL)
	}
	return strings.Join(cmds, ", ")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// triggerWithOptions validates reviewer configuration and acquires the account gate.
func (s *Service) triggerWithOptions(
	ctx context.Context,
	workerID domain.SessionID,
	opts reviewcore.TriggerOptions,
) (reviewcore.TriggerResult, error) {
	// No engine call has happened on any of these admission exits.
	refused := reviewcore.TriggerResult{NotAccepted: opts.Expected != nil}
	if !s.DispatchGate.Enter() {
		return refused, dispatch.ErrPaused
	}
	defer s.DispatchGate.Leave()
	harness, config := opts.Harness, opts.Config
	if err := config.Validate(); err != nil {
		err = fmt.Errorf("%w: reviewer config: %w", ErrInvalid, err)
		return refused, err
	}
	usesCodex := s.codexReviewUsesCodex(ctx, workerID, harness)
	if !usesCodex && s.engine != nil {
		var err error
		usesCodex, err = s.engine.AdditionalReviewersUseCodex(ctx, workerID)
		if err != nil {
			return refused, err
		}
	}
	var release func()
	if usesCodex && s.codexOperationGate != nil {
		var err error
		release, err = s.codexOperationGate.AcquireSharedWait(ctx)
		if err != nil {
			return refused, err
		}
		defer release()
	}
	return s.engineTrigger(ctx, workerID, opts)
}

// Cancel stops the live reviewer pane and marks running review passes as failed.
func (s *Service) Cancel(ctx context.Context, workerID domain.SessionID) (reviewcore.CancelResult, error) {
	if err := s.cancelPendingReviews(ctx, workerID); err != nil {
		return reviewcore.CancelResult{}, err
	}
	return s.engine.Cancel(ctx, workerID)
}

// TerminateReviewer hard-destroys the reviewer pane for worker lifecycle
// teardown and marks any running review runs as cancelled.
func (s *Service) TerminateReviewer(ctx context.Context, workerID domain.SessionID, body string) error {
	if err := s.cancelPendingReviews(ctx, workerID); err != nil {
		return err
	}
	_, err := s.engine.TerminateReviewer(ctx, workerID, body)
	return err
}

// TeardownReviewerTerminal removes reviewer panes during recovery-oriented
// worker shutdown while preserving review rows and native reviewer session ids.
func (s *Service) TeardownReviewerTerminal(ctx context.Context, workerID domain.SessionID) error {
	return s.engine.TeardownReviewerTerminal(ctx, workerID)
}

// RestoreReviewer relaunches an idle reviewer pane after its worker has been restored.
func (s *Service) RestoreReviewer(ctx context.Context, workerID domain.SessionID) error {
	release, err := s.acquireReviewerCodexAdmission(ctx, workerID)
	if err != nil {
		return err
	}
	defer release()
	_, err = s.engine.RestoreReviewer(ctx, workerID)
	return err
}

// ResumeReviewer handles explicit reviewer Resume independently of worker restore.
func (s *Service) ResumeReviewer(ctx context.Context, workerID domain.SessionID) error {
	release, err := s.acquireReviewerCodexAdmission(ctx, workerID)
	if err != nil {
		return err
	}
	defer release()
	_, err = s.engine.ResumeReviewer(ctx, workerID)
	return err
}

// SwitchReviewer atomically persists a worker's reviewer preference and returns
// the authoritative post-switch review state.
func (s *Service) SwitchReviewer(ctx context.Context, workerID domain.SessionID, harness domain.ReviewerHarness, config domain.AgentConfig) (reviewcore.SessionReviews, error) {
	// A clear can restore Codex even when the current preference and lead
	// both use another harness. Hold admission across the write and restore.
	if s.codexOperationGate != nil && (harness == "" || harness == domain.ReviewerCodex) {
		release, err := s.codexOperationGate.AcquireSharedWait(ctx)
		if err != nil {
			return reviewcore.SessionReviews{}, err
		}
		defer release()
	}
	return s.engine.SwitchReviewer(ctx, workerID, harness, config)
}

func (s *Service) codexReviewUsesCodex(ctx context.Context, workerID domain.SessionID, harness domain.ReviewerHarness) bool {
	if harness == domain.ReviewerCodex {
		return true
	}
	if harness != "" {
		return false
	}
	rec, ok, err := s.store.GetSession(ctx, workerID)
	return err == nil && ok && (rec.Harness == domain.HarnessCodex || rec.PreferredReviewerHarness() == domain.ReviewerCodex)
}

func (s *Service) acquireReviewerCodexAdmission(ctx context.Context, workerID domain.SessionID) (func(), error) {
	if s.codexOperationGate == nil || !s.codexReviewUsesCodex(ctx, workerID, "") {
		return func() {}, nil
	}
	return s.codexOperationGate.AcquireSharedWait(ctx)
}

// ActivitySignal is reviewer-owned hook metadata.
type ActivitySignal struct {
	Event          string
	State          domain.ActivityState
	AgentSessionID string
	LaunchID       string
}

// ApplyReviewActivitySignal records reviewer-owned hook facts without touching
// the worker session lifecycle row.
func (s *Service) ApplyReviewActivitySignal(ctx context.Context, reviewSessionID string, signal ActivitySignal) error {
	if reviewSessionID == "" {
		return fmt.Errorf("%w: review session id is required", ErrInvalid)
	}
	_, ok, err := s.store.GetReviewByID(ctx, reviewSessionID)
	if err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("%w: review session %q", ErrNotFound, reviewSessionID)
	}
	if signal.AgentSessionID == "" && signal.State == "" {
		return nil
	}
	// A launch can stop or be replaced after the existence check. A
	// rejected generation is a successful no-op for a delayed hook.
	_, err = s.store.UpdateReviewActivity(ctx, reviewSessionID, signal.State, signal.AgentSessionID, signal.LaunchID)
	return err
}

// SubmittedReview is one review result supplied by the reviewer CLI.
type SubmittedReview struct {
	RunID          string
	Verdict        domain.ReviewVerdict
	Body           string
	GithubReviewID string
}

// Submit records a reviewer's result for a specific worker review pass.
func (s *Service) Submit(ctx context.Context, workerID domain.SessionID, runID string, verdict domain.ReviewVerdict, body, githubReviewID string) (domain.ReviewRun, error) {
	runs, err := s.SubmitMany(ctx, workerID, []SubmittedReview{{
		RunID:          runID,
		Verdict:        verdict,
		Body:           body,
		GithubReviewID: githubReviewID,
	}})
	if err != nil {
		return domain.ReviewRun{}, err
	}
	if len(runs) == 0 {
		return domain.ReviewRun{}, fmt.Errorf("%w: no review result submitted", ErrInvalid)
	}
	return runs[0], nil
}

// SubmitMany records one reviewer CLI submission containing results for one or
// more PR-scoped runs. Delivery is scoped to the runs in this submission, so a
// missing/stuck result for another PR in the same trigger cannot block feedback.
func (s *Service) SubmitMany(ctx context.Context, workerID domain.SessionID, reviews []SubmittedReview) ([]domain.ReviewRun, error) {
	if workerID == "" {
		return nil, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if len(reviews) == 0 {
		return nil, fmt.Errorf("%w: at least one review result is required", ErrInvalid)
	}
	if s.store == nil {
		return nil, fmt.Errorf("review service store is not configured")
	}
	runs := make([]domain.ReviewRun, 0, len(reviews))
	var supersededRunIDs []string
	for _, review := range reviews {
		if strings.HasPrefix(review.RunID, reviewcore.WorkflowPrefix) {
			return nil, ErrInvalid
		}
		run, err := s.submitOne(ctx, workerID, review, nil, nil)
		if err != nil {
			// A newer trigger or lifecycle cancellation may have made one queued
			// run terminal while the reviewer was working. That run is no longer
			// submittable, but it must not prevent valid siblings from delivery.
			if errors.Is(err, errRunSuperseded) {
				supersededRunIDs = append(supersededRunIDs, review.RunID)
				continue
			}
			return nil, err
		}
		runs = append(runs, run)
	}
	if len(runs) == 0 {
		if len(supersededRunIDs) > 0 {
			return nil, fmt.Errorf("%w: no submittable review runs in submission (superseded: %s)", ErrInvalid, strings.Join(supersededRunIDs, ", "))
		}
		return nil, fmt.Errorf("%w: no submittable review runs in submission", ErrInvalid)
	}
	if s.engine != nil {
		if err := s.ReconcileReviewPanels(ctx); err != nil {
			slog.Warn("advance review panel after submission", "error", err)
		}
	}
	// The result reaches the worker through the PR itself: the reviewer posts
	// its review on the provider, and the SCM observer forwards unresolved
	// review comments to the worker like any other reviewer's. AO does not send
	// a second, separate verdict message.
	return runs, nil
}

func (s *Service) submitOne(ctx context.Context, workerID domain.SessionID, review SubmittedReview, verifier ports.SCMReviewPublicationVerifier, recheck func() error) (domain.ReviewRun, error) {
	runID := review.RunID
	verdict := review.Verdict
	body := review.Body
	githubReviewID := strings.TrimSpace(review.GithubReviewID)
	if runID == "" {
		return domain.ReviewRun{}, fmt.Errorf("%w: review run id is required", ErrInvalid)
	}
	if !verdict.Valid() {
		return domain.ReviewRun{}, fmt.Errorf("%w: verdict must be %q or %q", ErrInvalid, domain.VerdictApproved, domain.VerdictChangesRequested)
	}
	if verdict == domain.VerdictChangesRequested && body == "" {
		return domain.ReviewRun{}, fmt.Errorf("%w: a changes_requested review requires a body", ErrInvalid)
	}
	run, ok, err := s.store.GetReviewRun(ctx, runID)
	if err != nil {
		return domain.ReviewRun{}, err
	}
	if !ok {
		return domain.ReviewRun{}, fmt.Errorf("%w: review run %q", ErrNotFound, runID)
	}
	if run.SessionID != workerID {
		return domain.ReviewRun{}, fmt.Errorf("%w: review run %q does not belong to worker %q", ErrInvalid, runID, workerID)
	}

	if run.TriggerSource == domain.ReviewTriggerAuto && run.Status == domain.ReviewRunRunning {
		// Internal drafts and supporting reports have independent batch IDs.
		// Their persisted synthesis parent owns the automatic reservation.
		owner := run
		if run.ParentRunID != "" {
			parent, found, err := s.store.GetReviewRun(ctx, run.ParentRunID)
			if err != nil {
				return domain.ReviewRun{}, err
			}
			if !found || parent.SessionID != workerID || parent.ParentRunID != "" || parent.TriggerSource != domain.ReviewTriggerAuto ||
				parent.Status != domain.ReviewRunRunning || parent.PanelSnapshot == "" || parent.PanelDispatched {
				return domain.ReviewRun{}, errRunSuperseded
			}
			owner = parent
		}
		if !strings.HasPrefix(owner.BatchID, reviewcore.WorkflowBatchID("")) && !strings.HasPrefix(owner.ID, reviewcore.WorkflowPrefix) {
			return domain.ReviewRun{}, errRunSuperseded
		}
	}
	if targets, ok := s.store.(ports.ReviewTargetStore); ok && run.ParentRunID == "" {
		req, found, err := targets.GetReviewRequest(ctx, run.ID)
		if err != nil {
			return domain.ReviewRun{}, err
		}
		if found && (req.Publish && githubReviewID == "" || !req.Publish && githubReviewID != "") {
			return domain.ReviewRun{}, fmt.Errorf("%w: submission does not satisfy the saved publication policy; result remains running", ErrInvalid)
		}
	}
	if run.ParentRunID != "" && githubReviewID != "" {
		return domain.ReviewRun{}, fmt.Errorf("%w: run %q is an internal report (primary draft or supporting review), not a final synthesis run; provider review IDs are not accepted here. Inspect `ao review ls %s --json`; use the final queue supplied by a synthesis task, or have the task owner rerun a failed panel. Preserve any already-posted review ID; do not publish a duplicate", ErrInvalid, run.ID, workerID)
	}
	if run.PanelSnapshot != "" && !run.PanelDispatched && run.Status == domain.ReviewRunRunning {
		return domain.ReviewRun{}, fmt.Errorf("%w: main reviewer is waiting for additional reports", ErrConflict)
	}
	if githubReviewID != "" && (run.Status == domain.ReviewRunRunning || run.Status == domain.ReviewRunComplete) {
		id, err := strconv.ParseUint(githubReviewID, 10, 64)
		if err != nil || id == 0 {
			return domain.ReviewRun{}, fmt.Errorf("%w: GitHub review ID must be the positive numeric REST review id; correct it and resubmit this running run", ErrInvalid)
		}
		githubReviewID = strconv.FormatUint(id, 10)
	}
	switch run.Status {
	case domain.ReviewRunRunning:
		if githubReviewID != "" {
			if targets, ok := s.store.(ports.ReviewTargetStore); ok {
				if err := targets.RecordReviewPublication(ctx, run.ID, githubReviewID, "Awaiting provider verification"); err != nil {
					return domain.ReviewRun{}, err
				}
			}
			if s.publicationVerifier == nil {
				return domain.ReviewRun{}, fmt.Errorf("%w: provider review validation is unavailable; result remains running", ErrInvalid)
			}
			verifyCtx, cancel := context.WithTimeout(ctx, prRefreshTimeout)
			err := s.publicationVerifier(verifyCtx, run, githubReviewID, verifier)
			cancel()
			// A verifier can return raw provider diagnostics. Redact before
			// recording either the publication status or the workflow receipt.
			if err != nil && strings.HasPrefix(run.ID, reviewcore.WorkflowPrefix) {
				err = domain.ErrPublisherVerification
			}
			if targets, ok := s.store.(ports.ReviewTargetStore); ok {
				message := ""
				if err != nil {
					message = err.Error()
				}
				if recordErr := targets.RecordReviewPublication(ctx, run.ID, githubReviewID, message); recordErr != nil {
					return domain.ReviewRun{}, recordErr
				}
			}
			if err == domain.ErrPublisherVerification {
				return domain.ReviewRun{}, err
			}
			if err != nil {
				return domain.ReviewRun{}, fmt.Errorf("%w: cannot verify review %s for %s: %w; correct the ID or retry validation before resubmitting this running run", ErrInvalid, githubReviewID, run.PRURL, err)
			}
		}
		session, found, err := s.store.GetSession(ctx, workerID)
		if err != nil {
			return domain.ReviewRun{}, err
		}
		if !found {
			return domain.ReviewRun{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
		}
		autoInject := session.TaskType.Eligibility().AutoFixReviewComments && session.AutoInjectReview && run.ParentRunID == ""
		if recheck != nil {
			if err := recheck(); err != nil {
				return domain.ReviewRun{}, err
			}
		}
		updated, err := s.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunComplete, verdict, body, githubReviewID, autoInject)
		if err != nil {
			return domain.ReviewRun{}, err
		}
		if !updated {
			return domain.ReviewRun{}, fmt.Errorf("%w: review run %q is not running", errRunSuperseded, runID)
		}
		run.Status = domain.ReviewRunComplete
		run.Verdict = verdict
		run.Body = body
		run.GithubReviewID = githubReviewID
		run.AutoInjectReview = autoInject
		if githubReviewID != "" && s.reviewRefresher != nil {
			s.reviewRefresher.RequestReviewRefresh(run.PRURL)
		}
	case domain.ReviewRunComplete:
		if run.Verdict != verdict {
			return domain.ReviewRun{}, fmt.Errorf("%w: review run %q already recorded verdict %q", ErrInvalid, runID, run.Verdict)
		}
		if body != "" && body != run.Body {
			return domain.ReviewRun{}, fmt.Errorf("%w: review run %q already recorded a different body", ErrInvalid, runID)
		}
		if githubReviewID != "" && githubReviewID != run.GithubReviewID {
			return domain.ReviewRun{}, fmt.Errorf("%w: review run %q already recorded GitHub review id %q", ErrInvalid, runID, run.GithubReviewID)
		}
	case domain.ReviewRunDelivered:
		return run, nil
	default:
		return domain.ReviewRun{}, fmt.Errorf("%w: review run %q is not running", errRunSuperseded, runID)
	}
	if run.ParentRunID == "" {
		s.emitReviewNotification(ctx, run)
	}
	return run, nil
}

func (s *Service) emitReviewNotification(ctx context.Context, run domain.ReviewRun) {
	if s.notifications == nil {
		return
	}
	session, ok, err := s.store.GetSession(ctx, run.SessionID)
	if err != nil || !ok {
		slog.Default().WarnContext(ctx, "review notification session lookup failed", "session", run.SessionID, "run", run.ID, "err", err)
		return
	}
	intent := ports.NotificationIntent{
		SessionID: session.ID, ProjectID: session.ProjectID, PRURL: run.PRURL,
		SessionDisplayName: session.DisplayName, CreatedAt: s.clock(), SourceKey: "review_run:" + run.ID,
	}
	if run.Verdict == domain.VerdictChangesRequested {
		intent.Type = domain.NotificationReviewChangesRequested
	} else {
		intent.Type = domain.NotificationReviewCompleted
	}
	prs, listErr := s.store.ListPRsBySession(ctx, run.SessionID)
	if listErr == nil {
		for _, pr := range prs {
			if pr.URL == run.PRURL || pr.HTMLURL == run.PRURL {
				intent.PRNumber, intent.PRTitle = pr.Number, pr.Title
				break
			}
		}
	}
	if err := s.notifications.Notify(ctx, intent); err != nil {
		slog.Default().WarnContext(ctx, "review notification failed", "session", run.SessionID, "run", run.ID, "err", err)
	}
}

// List returns a worker's review state.
func (s *Service) List(ctx context.Context, workerID domain.SessionID) (reviewcore.SessionReviews, error) {
	return s.engine.List(ctx, workerID)
}

// ArchiveReviewer retires the reviewer surface while preserving its history.
func (s *Service) ArchiveReviewer(ctx context.Context, workerID domain.SessionID) error {
	return s.engine.ArchiveReviewer(ctx, workerID)
}

// StartPanelReconciliation recovers existing panels and requested PR reviews.
func (s *Service) StartPanelReconciliation(ctx context.Context, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.ReconcileReviewPanels(ctx); err != nil {
					log.Error("reconcile review panels", "err", err)
				}
			}
		}
	}()
	return done
}

// ReconcileReviewPanels advances persisted panels independently of auto-review policy.
func (s *Service) ReconcileReviewPanels(ctx context.Context) error {
	if s.engine == nil {
		return nil
	}
	if s.codexOperationGate != nil {
		release, err := s.codexOperationGate.AcquireSharedWait(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	return errors.Join(s.reconcileRequestedReviews(ctx), s.engine.ReconcileReviewPanels(ctx))
}

// TaskReviewerSettings returns the task's effective reviewer roster.
func (s *Service) TaskReviewerSettings(ctx context.Context, id domain.SessionID) (domain.TaskReviewerSettings, error) {
	return s.engine.TaskReviewerSettings(ctx, id)
}

// TaskReviewerMode identifies native, pinned and reserved workflow rosters.
func (s *Service) TaskReviewerMode(ctx context.Context, id domain.SessionID) (string, error) {
	return s.engine.TaskReviewerMode(ctx, id)
}

// SaveTaskReviewerSettings validates and saves the task-local reviewer roster.
func (s *Service) SaveTaskReviewerSettings(ctx context.Context, id domain.SessionID, settings domain.TaskReviewerSettings) (domain.TaskReviewerSettings, error) {
	return s.engine.SaveTaskReviewerSettings(ctx, id, settings)
}

// TriggerBatch retains the ordinary automatic gates and reviewer roster.
// The engine compares all due heads under its worker lock before creation.
func (s *Service) TriggerBatch(ctx context.Context, id domain.SessionID, h domain.ReviewerHarness, b reviewcore.AutoBatch) (reviewcore.TriggerResult, error) {
	return s.triggerWithOptions(ctx, id, reviewcore.TriggerOptions{Source: domain.ReviewTriggerAuto, Harness: h, Expected: &b})
}

// AcquireReviewPass pins a native reviewer round through a chat mutation.
func (s *Service) AcquireReviewPass(ctx context.Context, reviewID, runID string) (func(), error) {
	return s.engine.AcquireReviewPass(ctx, reviewID, runID)
}
