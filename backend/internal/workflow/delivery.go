// Package workflow evaluates recorded observations without performing effects.
package workflow

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

type State string

const (
	Ready   State = "ready"
	Blocked State = "blocked"
	Unknown State = "unknown"
	Failed  State = "failed"
)

// Check identifies the first decisive observation. Evidence is a request,
// member or review run ID. A sibling can block an otherwise ready target.
type Check struct {
	State          State
	Reason         string
	Evidence       string
	PRURL, HeadSHA string
}

func (c Check) OK() bool { return c.State == Ready }

type Owner string

const (
	Direct Owner = "task"
	Queue  Owner = "queue"
)

type DeliveryPolicy struct {
	Owner                                     Owner
	ItemID                                    string
	Revision                                  int64
	AutoMerge, RequireFeedback, RequireReview bool
	Reviewer                                  domain.ReviewerHarness
}

// DeliveryFacts is a read-only snapshot. Collectors copy the slices before
// handing them off. Reviews are scoped to the current heads by the store.
type DeliveryFacts struct {
	Lead                                domain.SessionID
	Held, CostLimit, Checkpoint, Paused bool
	Kanban                              domain.KanbanColumn
	StatusMerged                        bool
	PRs                                 []domain.PRFacts
	Feedback                            []Check // paired with PRs in snapshot order
	Work                                OwnedWork
	ReviewsKnown                        bool
	Reviews                             []HeadReview
}

// HeadReview binds the store's current-head projection to the snapshot
// for replay. The store already filters review runs by SHA.
type HeadReview struct {
	domain.CurrentHeadReviewRun
	HeadSHA string
}

func BindReviews(prs []domain.PRFacts, runs []domain.CurrentHeadReviewRun) []HeadReview {
	heads := make(map[string]string, len(prs))
	for _, pr := range prs {
		heads[pr.URL] = pr.HeadSHA
	}
	result := make([]HeadReview, len(runs))
	for n, run := range runs {
		result[n] = HeadReview{run, heads[run.PRURL]}
	}
	return result
}

type Target struct {
	URL, HeadSHA string
	Number       int
	Eligibility  Check
	ApprovalID   string
}

type Delivery struct {
	Lead   domain.SessionID
	Policy DeliveryPolicy
	// Readiness is the shared admission check used by MergeReady. Even
	// when it passes, a merged target or manual policy offers no merge.
	Readiness  Check
	Targets    []Target
	Assignment Check
}

func AllMerged(prs []domain.PRFacts) bool {
	for _, pr := range prs {
		if !pr.Merged {
			return false
		}
	}
	return len(prs) > 0
}

func (f DeliveryFacts) Hold() Check {
	switch {
	case f.Paused:
		return Check{State: Blocked, Reason: "paused"}
	case f.Held:
		return Check{State: Blocked, Reason: "on_hold"}
	case f.CostLimit:
		return Check{State: Blocked, Reason: "cost_limit"}
	case f.Checkpoint:
		return Check{State: Blocked, Reason: "checkpoint"}
	}
	return Check{State: Ready, Reason: "unheld"}
}

func (f DeliveryFacts) merged(p DeliveryPolicy) bool {
	if p.AutoMerge {
		return AllMerged(f.PRs)
	}
	return f.StatusMerged
}

func (f DeliveryFacts) NeedsReviews(p DeliveryPolicy) bool {
	return p.AutoMerge || !f.StatusMerged && p.RequireReview
}

// Admission also controls lazy collection. A release check on an open
// auto-merge item stops before reading feedback, work and reviews.
func (f DeliveryFacts) Admission(p DeliveryPolicy, releasing bool) Check {
	if hold := f.Hold(); !hold.OK() {
		return hold
	}
	switch {
	case f.merged(p):
		return Check{State: Ready, Reason: "merged"}
	case len(f.PRs) == 0:
		return Check{State: Blocked, Reason: "no_pr"}
	case releasing && p.AutoMerge:
		for _, pr := range f.PRs {
			if !pr.Merged {
				reason := "awaiting_merge"
				if pr.Closed {
					reason = "closed_unmerged"
				}
				return Check{State: Blocked, Reason: reason, PRURL: pr.URL, HeadSHA: pr.HeadSHA}
			}
		}
	case f.Kanban != domain.KanbanReady:
		return Check{State: Blocked, Reason: "kanban_not_ready"}
	}
	return Check{State: Ready, Reason: "ready"}
}

func (f DeliveryFacts) ReviewBarrier(p DeliveryPolicy) Check {
	if f.NeedsReviews(p) && !f.ReviewsKnown {
		return Check{State: Unknown, Reason: "reviews_unknown"}
	}
	if p.AutoMerge {
		for _, run := range f.Reviews {
			if run.Status == domain.ReviewRunRunning {
				return Check{State: Blocked, Reason: "review_running", Evidence: run.ID, PRURL: run.PRURL, HeadSHA: run.HeadSHA}
			}
		}
	}
	return Check{State: Ready, Reason: "review_idle"}
}

func (f DeliveryFacts) readiness(p DeliveryPolicy, targets []Target) Check {
	if gate := f.Admission(p, false); !gate.OK() {
		return gate
	}
	if p.RequireFeedback && p.AutoMerge {
		for n, pr := range f.PRs {
			if pr.Merged {
				continue
			}
			check := Check{State: Unknown, Reason: "feedback_unknown"}
			if n < len(f.Feedback) {
				evidence := f.Feedback[n]
				if evidence.State != "" && evidence.PRURL == pr.URL && evidence.HeadSHA == pr.HeadSHA {
					check = evidence
				}
			}
			if !check.OK() {
				check.PRURL, check.HeadSHA = pr.URL, pr.HeadSHA
				return check
			}
		}
	}
	if work := f.Work.Settlement(); !work.OK() {
		return work
	}
	if gate := f.ReviewBarrier(p); !gate.OK() {
		return gate
	}
	if !f.merged(p) && p.RequireReview {
		for n, pr := range f.PRs {
			if pr.Merged {
				continue
			}
			approved := false
			for _, run := range f.Reviews {
				if run.PRURL == pr.URL && run.HeadSHA == pr.HeadSHA && run.Harness == p.Reviewer && run.Verdict == domain.VerdictApproved && (run.Status == domain.ReviewRunComplete || run.Status == domain.ReviewRunDelivered) {
					targets[n].ApprovalID = run.ID
					approved = true
					break
				}
			}
			if !approved {
				return Check{State: Blocked, Reason: "approval_required", PRURL: pr.URL, HeadSHA: pr.HeadSHA}
			}
		}
	}
	return Check{State: Ready, Reason: "ready"}
}

// EvaluateDelivery selects candidates for the guarded PR service. Provider
// restrictions, parent ordering and live permission checks remain mandatory.
func EvaluateDelivery(f DeliveryFacts, p DeliveryPolicy) Delivery {
	d := Delivery{Lead: f.Lead, Policy: p, Targets: make([]Target, len(f.PRs))}
	d.Readiness = f.readiness(p, d.Targets)
	d.Assignment = f.Admission(p, true)
	switch {
	case p.Owner != Queue:
		d.Assignment = Check{State: Blocked, Reason: "no_assignment"}
	case d.Assignment.OK() && !d.Readiness.OK():
		d.Assignment = d.Readiness
	case d.Assignment.OK() && p.AutoMerge:
		d.Assignment.Reason = "merged_and_settled"
	case d.Assignment.OK():
		d.Assignment.Reason = "ready_for_human"
	}
	for n, pr := range f.PRs {
		t := &d.Targets[n]
		t.URL, t.Number, t.HeadSHA = pr.URL, pr.Number, pr.HeadSHA
		t.Eligibility = MergeEligibility(pr, p.AutoMerge)
		if t.Eligibility.OK() {
			t.Eligibility = d.Readiness
		}
	}
	return d
}

// MergeEligibility also applies to the fresh PR list read by both merge
// callers after admission. Each candidate still goes through BeforeMerge.
func MergeEligibility(pr domain.PRFacts, enabled bool) Check {
	switch {
	case pr.Merged:
		return Check{State: Blocked, Reason: "already_merged"}
	case !enabled:
		return Check{State: Blocked, Reason: "manual_merge"}
	}
	return Check{State: Ready, Reason: "candidate"}
}

func Feedback(items []domain.ReviewFeedbackItem, excluded bool) Check {
	if len(items) > 0 {
		return Check{State: Blocked, Reason: "feedback_outstanding", Evidence: items[0].Key()}
	}
	if excluded {
		return Check{State: Blocked, Reason: "feedback_excluded"}
	}
	return Check{State: Ready, Reason: "feedback_clear"}
}
