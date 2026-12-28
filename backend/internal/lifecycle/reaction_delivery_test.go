package lifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Exercise delivery and deduplication independently of the live selector.
// This driver is only linked into the lifecycle unit tests.
func (m *Manager) exerciseReactions(ctx context.Context, id domain.SessionID, o ports.PRObservation) error {
	if !o.Fetched {
		return nil
	}
	rec, ok, err := m.store.GetSession(ctx, id)
	if err != nil || !ok || rec.WorkflowRef != "" {
		return err
	}
	gate := PlanObservation(rec, o)
	if gate.CheckCompletion {
		done, err := m.sessionComplete(ctx, id)
		if err != nil {
			return err
		}
		if done {
			return m.terminateCompletedSession(ctx, id)
		}
		return nil
	}
	// Re-arm the merge-conflict dedup on a definitively-cleared observation
	// BEFORE the dead-session delivery gate below. Re-arming is non-delivery
	// bookkeeping — it only drops this PR's dedup entry in the store, it writes
	// nothing to a pane — so it must run even for a session that has exited or is
	// terminated. Otherwise conflicting -> agent exits -> mergeable -> agent
	// restored -> conflicting keeps the durable "conflicting" signature and
	// sendOnce swallows the recurrence: exited sessions are still polled, and a
	// terminated session that is later restored resumes polling, so the cleared
	// state must land regardless of current liveness. The error is deferred past
	// the nudge send loop (returned as rearmErr) so a persist failure here cannot
	// discard CI/review nudges an unstable PR still queues below.
	var rearmErr error
	if gate.Rearm {
		rearmErr = m.rearmMergeConflict(ctx, o.URL)
	}
	// A genuinely dead session — terminated, or its pane already exited to a
	// shell — has nowhere to deliver any nudge, merge-conflict included, so
	// return once the non-delivery re-arm above has run.
	if !gate.Deliver {
		return rearmErr
	}
	facts, err, ciPolicyErr, feedbackErr, blockedCheckErr := m.collectReactions(ctx, id, o, gate, m.reviewFeedbackReady)
	if err != nil {
		return err
	}
	for _, n := range PlanReactions(gate, facts) {
		mirrorReaction(facts, n)
		outcome, err := m.sendOnce(ctx, id, o.URL, n.Key, n.Signature, n.Message, n.MaxAttempts, n.Urgent, n.FeedbackItems)
		if err != nil {
			if strings.HasPrefix(n.Key, "feedback:") {
				feedbackErr = err
				continue
			}
			return err
		}
		if outcome != sendOnceAccounted && strings.HasPrefix(n.Key, "feedback:") {
			feedbackErr = fmt.Errorf("review feedback delivery is pending session readiness or receipt reconciliation")
		}
	}
	// Surface deferred policy/parent-stack read errors only after independent
	// nudges have been sent, so one failed lookup cannot hide another reaction.
	if ciPolicyErr != nil {
		return ciPolicyErr
	}
	if blockedCheckErr != nil {
		return blockedCheckErr
	}
	if feedbackErr != nil {
		return feedbackErr
	}
	return rearmErr
}

func (m *Manager) exerciseSCMReactions(ctx context.Context, id domain.SessionID, o ports.SCMObservation) error {
	err := m.exerciseReactions(ctx, id, scmToPRObservation(o))
	if observe := m.ApplySCMObservation(ctx, id, o); observe != nil {
		return observe
	}
	return err
}
