package session

import (
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/pkg/contract"
)

// Batch session reads retain the launch request ID but omit queue flags.
func isQueueLead(rec domain.SessionRecord) bool {
	return rec.TaskParentID == "" && (rec.WorkQueueOwned || strings.HasPrefix(rec.ClientRequestID, "work:queue-lead-"))
}

func deriveKanbanPresentation(
	rec domain.SessionRecord,
	prs []domain.PRFacts,
	runs []domain.CurrentHeadReviewRun,
	interrupted bool,
	now time.Time,
	signalCapable bool,
) contract.KanbanPresentation {
	var primary domain.ReviewerHarness
	if isQueueLead(rec) {
		primary = rec.PreferredReviewerHarness()
	}
	return contract.DeriveKanbanPresentation(
		toContractKanbanSessionFacts(rec, interrupted, signalCapable),
		toContractKanbanPRFacts(prs, runs, primary),
		now,
		noSignalGrace,
	)
}

// toContractKanbanSessionFacts reads rec.OutputType, the persisted column
// lifecycle.Manager.ReconcileSessionOutputType maintains, as the source of
// truth for artifact-output placement rather than re-scanning the artifact
// directory on every Kanban derivation.
func toContractKanbanSessionFacts(rec domain.SessionRecord, interrupted, signalCapable bool) contract.KanbanSessionFacts {
	return contract.KanbanSessionFacts{
		SessionFacts:      toContractSessionFacts(rec, signalCapable),
		Interrupted:       interrupted,
		HasArtifactOutput: rec.OutputType.HasArtifact(),
		AutoReview:        rec.AutoReviewEnabled,
		AutoInjectReview:  rec.AutoInjectReview,
		AutoInjectCI:      rec.AutoInjectCI,
	}
}

func toContractKanbanPRFacts(prs []domain.PRFacts, runs []domain.CurrentHeadReviewRun, primary domain.ReviewerHarness) []contract.KanbanPRFacts {
	byPR := make(map[string]contract.KanbanReviewRunFacts, len(runs))
	for _, run := range runs {
		facts := byPR[run.PRURL]
		facts.Present = true
		facts.Running = facts.Running || run.Status == domain.ReviewRunRunning
		facts.ChangesRequested = facts.ChangesRequested || run.Verdict == domain.VerdictChangesRequested
		facts.Outcome = facts.Outcome || run.Verdict.Valid()
		facts.Failed = facts.Failed || run.Status == domain.ReviewRunFailed
		facts.Cancelled = facts.Cancelled || run.Status == domain.ReviewRunCancelled
		facts.RetryExhausted = facts.RetryExhausted ||
			(run.Status == domain.ReviewRunFailed && (run.AutoRetryBlocked || run.FailedAutoRuns >= domain.AutoReviewFailedRetryLimit))
		byPR[run.PRURL] = facts
	}

	out := make([]contract.KanbanPRFacts, len(prs))
	for i, pr := range prs {
		review := byPR[pr.URL]
		// The store returns one latest pass per harness and head. If the
		// primary approved, a cancellation belongs to another reviewer.
		// Keep all running passes and requests for changes as barriers.
		if primary != "" && review.Cancelled && slices.ContainsFunc(runs, func(run domain.CurrentHeadReviewRun) bool {
			return run.Approves(pr.URL, pr.HeadSHA, primary)
		}) {
			review.Cancelled = false
		}
		out[i] = contract.KanbanPRFacts{
			URL:          pr.URL,
			Draft:        pr.Draft,
			Merged:       pr.Merged,
			Closed:       pr.Closed,
			CI:           pr.CI,
			Review:       pr.Review,
			Mergeability: pr.Mergeability,
			UpdatedAt:    pr.UpdatedAt,
			ReviewRun:    review,
			ExternalReview: contract.KanbanExternalReviewFacts{
				Approved:         pr.ExternalApproved,
				ChangesRequested: pr.ExternalChangesRequested,
				Comments:         pr.ExternalComments,
			},
			ReviewComments: pr.ReviewComments,
		}
	}
	return out
}
