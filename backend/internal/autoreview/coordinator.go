// Package autoreview collects workflow evidence for a
// worker's current pull-request heads.
package autoreview

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

const (
	// DefaultIdleThreshold is how long a worker must remain idle before an
	// automatic review may start.
	DefaultIdleThreshold = time.Minute
	// autoReviewFailedRetryLimit bounds retries for the same current PR head.
	autoReviewFailedRetryLimit = domain.AutoReviewFailedRetryLimit
)

// Store provides the durable session, project, PR, and review facts used by
// the coordinator.
type Store interface {
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
	ListPRsBySession(context.Context, domain.SessionID) ([]domain.PullRequest, error)
	ListReviewRunsBySession(context.Context, domain.SessionID) ([]domain.ReviewRun, error)
}

// Collector reads review policy and current targets without starting reviews.
type Collector struct {
	store Store
	clock func() time.Time
}

func New(store Store, clock func() time.Time) *Collector {
	if clock == nil {
		clock = time.Now
	}
	return &Collector{store: store, clock: clock}
}

// Snapshot contains the actual clock sample and the corresponding review facts.
type Snapshot struct {
	Worker   domain.SessionID
	Harness  domain.ReviewerHarness
	PRs      []domain.PullRequest
	Runs     []domain.ReviewRun
	Decision ReviewDecision
	Now, Due time.Time
}

func (c *Collector) Collect(ctx context.Context, id domain.SessionID) (s Snapshot, err error) {
	s.Worker = id
	skip := func(reason string) (Snapshot, error) { s.Decision.Reason = reason; return s, nil }
	session, ok, err := c.store.GetSession(ctx, id)
	if err != nil || !ok {
		if err == nil {
			return skip("session_not_found")
		}
		return s, err
	}
	s.Now = c.clock()
	if !session.Activity.LastActivityAt.IsZero() {
		s.Due = session.Activity.LastActivityAt.Add(DefaultIdleThreshold)
	}
	if reason := SessionGate(session, s.Now, DefaultIdleThreshold); reason != "" {
		return skip(reason)
	}
	project, ok, err := c.store.GetProject(ctx, string(session.ProjectID))
	if err != nil || !ok {
		if err == nil {
			return skip("missing_reviewer_harness")
		}
		return s, err
	}
	harness := EffectiveReviewerHarness(session, project.Config)
	if harness == "" {
		return skip("missing_reviewer_harness")
	}
	prs, err := c.store.ListPRsBySession(ctx, id)
	if err != nil {
		return s, err
	}
	runs, err := c.store.ListReviewRunsBySession(ctx, id)
	if err != nil {
		return s, err
	}
	s.PRs, s.Runs, s.Harness = prs, runs, harness
	s.Decision = PlanReview(prs, runs, harness)
	return s, nil
}

// ReviewEvidence uses a per-head pass ordinal. A running panel remains a
// native reconciliation candidate even without another eligible head.
func (s Snapshot) ReviewEvidence(prev map[string]workflow.Subject, custom bool) []workflow.Fact {
	d := s.Decision
	check := workflow.Check{State: workflow.Blocked, Reason: d.Reason}
	if d.ShouldTrigger() {
		check.State = workflow.Ready
	}
	targets := slices.Clone(d.Targets)
	slices.SortFunc(targets, func(a, b ReviewHead) int { return cmp.Or(cmp.Compare(a.URL, b.URL), cmp.Compare(a.SHA, b.SHA)) })
	var heads []workflow.Subject
	var passes []string
	var out []workflow.Fact
	for _, t := range targets {
		count := 0
		for _, run := range s.Runs {
			if run.ParentRunID == "" && run.PRURL == t.URL && run.TargetSHA == t.SHA && (run.Harness == "" || run.Harness == s.Harness) {
				count++
			}
		}
		head := workflow.HeadSubject(prev, t.URL, t.SHA)
		heads = append(heads, head)
		pass := workflow.Identity(s.Harness, t.URL, t.SHA, count+1)
		passes = append(passes, pass)
		if custom {
			target := check
			target.PRURL, target.HeadSHA = t.URL, t.SHA
			i := slices.IndexFunc(s.PRs, func(pr domain.PullRequest) bool {
				return reviewcore.WorkflowTargetReady(pr, t.URL, t.SHA)
			})
			if i < 0 {
				target.State, target.Reason = workflow.Blocked, "review_target_unavailable"
			}
			// A selection failure can precede reservation. Retargeting the
			// comparison must supersede it even at the same pass ordinal.
			revision := workflow.Identity(pass, target.State)
			if i >= 0 && s.PRs[i].BaseSHA != "" {
				revision = workflow.Identity(pass, target.State, s.PRs[i].BaseSHA)
			}
			eligibility := workflow.Revision(prev, "review-eligibility/"+t.URL, revision)
			fact := workflow.Evidence("ao.reviewTarget", target, pass, head, eligibility)
			// The tracked provider URL includes the repository. Neither a
			// model result nor a new comparison can redirect this identity.
			fact.ConversationSubject = head.Scope
			out = append(out, fact)
		}
	}
	if custom {
		return out
	}
	// A report can arrive while the target set remains empty. Identify the
	// next reconciliation by panel progress, never by generated row IDs.
	var progress []string
	if d.Running {
		active := map[string]bool{}
		parents := map[string]bool{}
		for _, run := range s.Runs {
			if run.ParentRunID == "" && run.Status == domain.ReviewRunRunning && (run.Harness == s.Harness || run.Harness == "") {
				active[run.BatchID] = true
				parents[run.ID] = true
				if len(targets) == 0 && run.PanelSnapshot != "" && run.Harness == s.Harness && check.Evidence == "" {
					check.Evidence = run.BatchID
				}
			}
		}
		for _, run := range s.Runs {
			// Each supporting reader has a separate batch.
			if active[run.BatchID] || parents[run.ParentRunID] {
				progress = append(progress, workflow.Identity(run.PRURL, run.TargetSHA, run.ParentRunID != "", run.Harness, run.Status, run.Verdict, run.PanelDispatched))
			}
		}
		slices.Sort(progress)
	}
	worker := workflow.Revision(prev, "review/"+string(s.Worker), workflow.Identity(s.Harness, passes, d.Running, d.Reason, progress))
	return []workflow.Fact{workflow.Evidence("ao.reviewBatch", check, worker.Identity, append(heads, worker)...)}
}

type ReviewHead struct{ URL, SHA string }
type ReviewDecision struct {
	Targets []ReviewHead
	Running bool
	Reason  string
}

// Running panels need reconciliation even without a new head. The specialist
// rechecks drafts, feedback and the precise target set before launch.
func (d ReviewDecision) ShouldTrigger() bool { return d.Running || len(d.Targets) > 0 }

func PlanReview(prs []domain.PullRequest, runs []domain.ReviewRun, harness domain.ReviewerHarness) ReviewDecision {
	harnessRuns := make([]domain.ReviewRun, 0, len(runs))
	for _, run := range runs {
		if run.ParentRunID == "" && (run.Harness == harness || run.Harness == "") {
			harnessRuns = append(harnessRuns, run)
		}
	}
	states := reviewcore.Plan(prs, harnessRuns)
	harnessRuns = reviewcore.CurrentComparisons(prs, harnessRuns)
	if len(states) == 0 {
		return ReviewDecision{Reason: "no_pr"}
	}
	var decision ReviewDecision
	reason := "planner_ineligible"
	for _, state := range states {
		switch state.Status {
		case reviewcore.ReviewStateRunning:
			decision.Running = true
			reason = "review_running"
		case reviewcore.ReviewStateUpToDate:
			reason = "already_approved"
		case reviewcore.ReviewStateChangesRequested:
			reason = "changes_requested_same_sha"
		case reviewcore.ReviewStateIneligible:
			reason = ineligibleReason(prs, state.PRURL)
		case reviewcore.ReviewStateNeedsReview:
			if blocked := existingHeadReason(harnessRuns, state.PRURL, state.TargetSHA); blocked != "" {
				reason = blocked
				continue
			}
			decision.Targets = append(decision.Targets, ReviewHead{URL: state.PRURL, SHA: state.TargetSHA})
		}
	}
	if len(decision.Targets) > 0 {
		reason = "eligible"
	} else if decision.Running {
		reason = "review_running"
	}
	decision.Reason = reason
	return decision
}

func existingHeadReason(runs []domain.ReviewRun, prURL, targetSHA string) string {
	failedAutoRuns := 0
	for _, run := range runs {
		if run.ParentRunID != "" || run.PRURL != prURL || run.TargetSHA != targetSHA {
			continue
		}
		if run.Status == domain.ReviewRunRunning {
			return "review_running"
		}
		if run.Status == domain.ReviewRunCancelled {
			return "cancelled_same_sha"
		}
		if run.Verdict == domain.VerdictApproved {
			return "already_approved"
		}
		if run.Verdict == domain.VerdictChangesRequested {
			return "changes_requested_same_sha"
		}
		if run.Status == domain.ReviewRunFailed && run.TriggerSource == domain.ReviewTriggerAuto {
			failedAutoRuns++
		}
	}
	if failedAutoRuns >= autoReviewFailedRetryLimit {
		return "failed_same_sha_retry_limit"
	}
	return ""
}

func EffectiveReviewerHarness(session domain.SessionRecord, config domain.ProjectConfig) domain.ReviewerHarness {
	if preferred := session.PreferredReviewerHarness(); preferred != "" {
		return preferred
	}
	return config.ResolveReviewerHarness(session.Harness)
}

func ineligibleReason(prs []domain.PullRequest, url string) string {
	for _, pr := range prs {
		if pr.URL != url {
			continue
		}
		switch {
		case pr.Draft:
			return "draft_pr"
		case pr.Merged:
			return "merged_pr"
		case pr.Closed:
			return "closed_pr"
		case pr.HeadSHA == "":
			return "missing_head_sha"
		default:
			return "planner_ineligible"
		}
	}
	return "planner_ineligible"
}

func SessionGate(session domain.SessionRecord, now time.Time, threshold time.Duration) string {
	if !session.TaskType.Eligibility().ImplementationReview {
		return "task type does not allow implementation review"
	}
	if !session.AutoReviewEnabled {
		return "disabled"
	}
	if session.Kind != domain.KindWorker {
		return "not_worker"
	}
	if session.IsTerminated {
		return "terminated"
	}
	if session.Activity.State != domain.ActivityIdle {
		return "not_idle"
	}
	if session.Activity.LastActivityAt.IsZero() || now.Sub(session.Activity.LastActivityAt) < threshold {
		return "idle_threshold_not_met"
	}
	return ""
}
