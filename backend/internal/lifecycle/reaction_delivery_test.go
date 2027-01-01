package lifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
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
	var episode flow.Subject
	if store, ok := m.store.(*fakeStore); ok {
		episode = conflictEpisode(store.subjects, o, gate)
		if episode.Version > 0 {
			store.subjects[episode.Scope] = episode
		}
	}
	if !gate.Deliver {
		return nil
	}
	facts, err, ciPolicyErr, feedbackErr, blockedCheckErr := m.collectReactions(ctx, id, o, gate, m.reviewFeedbackReady)
	if err != nil {
		return err
	}
	state, err := m.recordedReactions(ctx, o.URL)
	if err != nil {
		return err
	}
	for _, n := range PlanReactions(gate, facts, state.Seen) {
		if n.Urgent && episode.Version > 0 {
			n.Signature = conflictReceipt(n.Signature, episode)
		}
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
	return nil
}

func (m *Manager) exerciseSCMReactions(ctx context.Context, id domain.SessionID, o ports.SCMObservation) error {
	err := m.exerciseReactions(ctx, id, scmToPRObservation(o))
	if observe := m.ApplySCMObservation(ctx, id, o); observe != nil {
		return observe
	}
	return err
}
