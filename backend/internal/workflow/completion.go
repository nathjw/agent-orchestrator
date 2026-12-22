package workflow

import "time"

// CompletionPR is the evidence used for automatic task completion. A closed
// sibling does not veto a qualifying merge here, unlike auto-merge delivery.
type CompletionPR struct {
	Merged, Closed bool
	MergedAt       time.Time
	TimeKnown      bool
}

// PRsSettled only qualifies a candidate. Acceptance, budget, work and
// shutdown checks remain with task lifecycle and its storage transaction.
func PRsSettled(prs []CompletionPR, after time.Time, reopened bool) Check {
	accepted := false
	for _, pr := range prs {
		if !pr.Merged && !pr.Closed {
			return Check{State: Blocked, Reason: "open_pr"}
		}
		if pr.Merged && (!reopened || pr.TimeKnown && pr.MergedAt.After(after)) {
			accepted = true
		}
	}
	if !accepted {
		return Check{State: Blocked, Reason: "no_qualifying_merge"}
	}
	return Check{State: Ready, Reason: "prs_settled"}
}
