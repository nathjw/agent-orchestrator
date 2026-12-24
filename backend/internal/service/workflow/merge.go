package workflow

import (
	"context"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Only typed, conclusive refusals may reopen a watch. Never journal a provider
// message, including errors from readiness reads or a cancelled transport.
func mergeResult(c Claim, err error) Result {
	m := &flow.MergeAttempt{Occurrence: c.Effect.Occurrence}
	switch {
	case err == nil:
		m.Outcome, m.Reason = flow.MergeAccepted, "Merge request accepted"
		r := result(c.Effect.Key, nil)
		r.merge = m
		return r
	case errors.Is(err, workqueue.ErrMergeNotSubmitted):
		m.Outcome, m.Reason = flow.MergeUnsent, "Merge not sent. Waiting for fresh eligibility"
	case errors.Is(err, context.DeadlineExceeded):
		m.Outcome, m.Reason = flow.MergeUnknown, "Merge response timed out"
	case errors.Is(err, context.Canceled):
		m.Outcome, m.Reason = flow.MergeUnknown, "Merge interrupted during submission"
	case errors.Is(err, ports.ErrSCMForbidden), errors.Is(err, ports.ErrSCMRejected), errors.Is(err, ports.ErrSCMNotFound), errors.Is(err, ports.ErrSCMUnsupported):
		m.Outcome, m.Reason = flow.MergeDenied, "Merge refused. Check repository access, limits and merge policy"
	case errors.Is(err, prsvc.ErrPRHeadChanged), errors.Is(err, ports.ErrSCMHeadChanged):
		m.Outcome, m.Reason = flow.MergeRefused, "Provider rejected the merge head"
	case errors.Is(err, prsvc.ErrPRNotMergeable), errors.Is(err, ports.ErrSCMNotMergeable):
		m.Outcome, m.Reason = flow.MergeRefused, "Provider could not merge this PR"
	default:
		m.Outcome, m.Reason = flow.MergeUnknown, "Merge response unconfirmed"
	}
	return Result{merge: m, Failure: m.Reason, Unknown: m.Outcome == flow.MergeUnknown, NotAccepted: m.Outcome != flow.MergeUnknown}
}

// Refusal consumes a command, never the watch. Count actual rejections for
// this versioned head and consent only. A preflight veto costs no write.
func (a *Implementation) guardMergeRetry(ctx context.Context, s flow.RunState, f *flow.Fact) error {
	key := f.Key()
	var last *flow.MergeAttempt
	refusals := 0
	for _, reply := range s.Replies {
		m := reply.Merge
		if m == nil || m.Occurrence != key {
			continue
		}
		if !reply.Retryable {
			return nil
		}
		if last == nil || m.At > last.At {
			last = m
		}
		if m.Outcome == flow.MergeRefused {
			refusals++
		}
	}
	if last == nil {
		return nil
	}
	const waiting = "Waiting for fresh PR eligibility after merge refusal"
	block := func(reason string) { f.Check.State, f.Check.Reason = flow.Blocked, reason }
	const refusalLimit = 3
	if last.Outcome == flow.MergeDenied || refusals >= refusalLimit {
		block(flow.MergeIntervention)
		return nil
	}
	delay := 30 * time.Second
	if refusals > 1 {
		delay = time.Minute
	}
	if a.Coordinator.now() < last.At+delay.Milliseconds() {
		block(last.Reason)
		return nil
	}
	pr, ok, err := a.Coordinator.Store.GetPR(ctx, f.Check.PRURL)
	if err != nil {
		return err
	}
	if !ok || pr.SessionID != a.Run.Root || pr.URL != f.Check.PRURL || pr.HeadSHA != f.Check.HeadSHA ||
		pr.Merged || pr.Closed || pr.Draft || pr.Mergeability != domain.MergeMergeable || pr.ReviewPartial {
		block(waiting)
		return nil
	}
	if pr.ObservedAt.UnixMilli() > last.At {
		return nil
	}

	// Unchanged polls are not persisted. Ask the provider read-only instead
	// of interpreting the age of a cached green row as permission to retry.
	probe, ok := a.Merge.Runtime.Merger.(interface {
		CheckWorkflowMerge(context.Context, domain.PullRequest, string) error
	})
	if !ok {
		block(waiting)
		return nil
	}
	// Another obligation may defer dispatch even after a successful read.
	// Reuse it only for the same check. MergeOne still repeats preflight.
	previous := s.Facts[key].Check
	if a.Coordinator.now() < previous.MergeProbeAfter {
		f.Check.MergeProbeAfter = previous.MergeProbeAfter
		if f.Check != previous {
			block(waiting)
		}
		return nil
	}
	if err := probe.CheckWorkflowMerge(ctx, pr, f.Check.BaseSHA); err != nil {
		block(waiting)
	}
	f.Check.MergeProbeAfter = a.Coordinator.now() + time.Minute.Milliseconds()
	return nil
}
