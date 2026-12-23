package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
)

func reactionFact(head, episode flow.Subject, n Reaction) flow.Fact {
	event := "ao.ciFailure"
	subjects := []flow.Subject{head}
	if len(n.FeedbackItems) > 0 {
		event = "ao.feedbackReady"
	}
	if n.Urgent {
		event = "ao.stackConflict"
		subjects = append(subjects, episode)
	}
	return flow.Evidence(event, flow.Check{State: flow.Ready, Reason: "actionable", PRURL: strings.TrimPrefix(head.Scope, "pr/"), HeadSHA: head.Identity}, flow.Identity(n.Key, n.Signature), subjects...)
}

func mirrorReaction(facts ReactionFacts, n Reaction) {
	op := "ao.sendCI"
	if strings.HasPrefix(n.Key, "feedback:") {
		op = "ao.sendFeedback"
	}
	if strings.HasPrefix(n.Key, "merge-conflict:") {
		op = "ao.sendConflict"
	}
	head := flow.HeadSubject(nil, facts.Observation.URL, facts.HeadSHA)
	f := reactionFact(head, flow.Revision(nil, "episode", "conflict"), n)
	shadow.Compare(f, op, flow.Check{State: flow.Ready, Reason: "actionable"})
}

// Bind the command to the actual saved payload when a complete snapshot
// overlaps an outstanding delivery. A later snapshot can then select the
// full new batch, or suppress it if the accepted items already cover it.
func boundReactions(gate ReactionGate, facts ReactionFacts, state reactionPayload) []Reaction {
	nudges := PlanReactions(gate, facts)
	for i, n := range nudges {
		if len(n.FeedbackItems) == 0 {
			continue
		}
		prior := PriorReaction(n, state.Feedback, state.Seen, state.Attempts)
		if prior.ReconcileSelection {
			n.Key, n.Signature, n.FeedbackItems = prior.Key, prior.Signature, prior.Items
			n.Message = state.FeedbackPayloads[prior.Key]
			nudges[i] = n
		}
	}
	return nudges
}

// SCMFacts is taken after persistence and before acknowledgement. A terminal
// observation retires head-bound commands even when there are no reactions.
func (m *Manager) SCMFacts(ctx context.Context, id domain.SessionID, o ports.SCMObservation, prev map[string]flow.Subject) ([]flow.Subject, []flow.Fact, error) {
	pr := scmToPRObservation(o)
	if !pr.Fetched || pr.URL == "" || o.PR.HeadSHA == "" && !pr.Closed && !pr.Merged {
		return nil, nil, domain.ErrTaskChanged
	}
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, domain.ErrTaskChanged
	}
	tracked, found, err := m.store.GetPR(ctx, pr.URL)
	if err != nil {
		return nil, nil, err
	}
	if !found || tracked.SessionID != id || tracked.HeadSHA != o.PR.HeadSHA || tracked.Merged != pr.Merged || tracked.Closed != pr.Closed {
		return nil, nil, domain.ErrTaskChanged
	}
	gate := PlanObservation(rec, pr)
	head := flow.HeadSubject(prev, pr.URL, o.PR.HeadSHA)
	if pr.Closed || pr.Merged {
		return []flow.Subject{flow.HeadSubject(prev, pr.URL, "closed/"+o.PR.HeadSHA)}, nil, nil
	}
	subjects := []flow.Subject{head}
	scope := "conflict/" + pr.URL
	episode := prev[scope]
	if gate.Rearm {
		episode = flow.Revision(prev, scope, "clear")
	} else if pr.Mergeability == domain.MergeConflicting {
		episode = flow.Revision(prev, scope, "conflict")
	}
	if episode.Version > 0 {
		subjects = append(subjects, episode)
	}
	if !gate.Deliver {
		return subjects, nil, nil
	}
	facts, fatal, ci, feedback, conflict := m.collectReactions(ctx, id, pr, gate, m.RecordedFeedbackReady)
	if fatal != nil {
		return nil, nil, fatal
	}
	if facts.HeadSHA != head.Identity {
		return nil, nil, domain.ErrTaskChanged
	}
	var out []flow.Fact
	state, err := m.recordedReactions(ctx, pr.URL)
	if err != nil {
		return subjects, nil, err
	}
	nudges := boundReactions(gate, facts, state)
	// A check rerun and a review edit are independent even on one SHA.
	// Only complete reads can replace a revision. While a source is partial,
	// keep its previous obligation but make it unavailable for dispatch.
	ciKnown := ci == nil && !o.CI.Partial && (o.CI.HeadSHA == "" || o.CI.HeadSHA == head.Identity) &&
		(pr.CI == domain.CIPassing || pr.CI == domain.CIPending || pr.CI == domain.CIFailing && gate.CheckCI && len(pr.Checks) > 0)
	feedbackKnown := feedback == nil && facts.FeedbackReady && !o.Review.Partial && !tracked.ReviewPartial
	if o.Review.Partial && feedback == nil {
		feedback = domain.ErrReviewFeedbackSnapshotPending
	}
	revisions := map[string]flow.Subject{}
	for _, event := range []string{"ao.ciFailure", "ao.feedbackReady"} {
		scope := event + "/" + pr.URL
		if event == "ao.ciFailure" && !ciKnown || event == "ao.feedbackReady" && !feedbackKnown {
			old := prev[scope]
			if old.Version > 0 && old.Identity != "clear" && prev[head.Scope] == head {
				out = append(out, flow.Evidence(event, flow.Check{State: flow.Unknown, Reason: "snapshot_pending", PRURL: pr.URL, HeadSHA: head.Identity}, old.Identity, head, old))
			}
			continue
		}
		identity := "clear"
		for _, n := range nudges {
			if f := reactionFact(head, episode, n); f.Name == event {
				identity = f.Occurrence
				break
			}
		}
		revisions[event] = flow.Revision(prev, scope, identity)
		subjects = append(subjects, revisions[event])
	}
	for _, n := range nudges {
		f := reactionFact(head, episode, n)
		if !n.Urgent {
			sub, known := revisions[f.Name]
			if !known {
				continue
			}
			f = flow.Evidence(f.Name, f.Check, f.Occurrence, head, sub)
		}
		if n.Urgent {
			n.Signature = conflictReceipt(n.Signature, episode)
		}
		prior := PriorReaction(n, state.Feedback, state.Seen, state.Attempts)
		if prior.Skip != "" {
			if prior.Skip == "delivery_blocked" {
				feedback = domain.ErrReviewFeedbackDeliveryBlocked
			}
			continue
		}
		out = append(out, f)
	}
	return subjects, out, errors.Join(ci, feedback, conflict)
}

// ErrReactionDeferred means the selected input was not sent. A guard can
// refuse delivery or another pending receipt can take priority.
var ErrReactionDeferred = errors.New("selected reaction deferred")

// SendReaction rechecks policy and the complete snapshot, then applies just
// the selected occurrence through the existing durable guard and dedup path.
func (m *Manager) SendReaction(ctx context.Context, id domain.SessionID, o ports.SCMObservation, selected flow.Fact) error {
	pr := scmToPRObservation(o)
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return errors.Join(ErrReactionDeferred, err)
	}
	if !found || rec.ExecutionBlocked() || !selected.Check.OK() || selected.Check.HeadSHA != o.PR.HeadSHA || selected.Check.PRURL != pr.URL {
		return ErrReactionDeferred
	}
	gate := PlanObservation(rec, pr)
	if !gate.Deliver {
		return ErrReactionDeferred
	}
	facts, err, ciErr, feedbackErr, conflictErr := m.collectReactions(ctx, id, pr, gate, m.RecordedFeedbackReady)
	// Each policy read gates only its own selected occurrence.
	switch selected.Name {
	case "ao.ciFailure":
		err = errors.Join(err, ciErr)
	case "ao.feedbackReady":
		err = errors.Join(err, feedbackErr)
	case "ao.stackConflict":
		err = errors.Join(err, conflictErr)
	}
	if err != nil {
		return errors.Join(ErrReactionDeferred, err)
	}
	tracked, found, err := m.store.GetPR(ctx, pr.URL)
	if err != nil {
		return errors.Join(ErrReactionDeferred, err)
	}
	if !found || tracked.SessionID != id || tracked.Merged || tracked.Closed || tracked.HeadSHA != facts.HeadSHA || facts.HeadSHA != o.PR.HeadSHA || tracked.CI != pr.CI || tracked.Mergeability != pr.Mergeability || tracked.Review != pr.Review {
		return ErrReactionDeferred
	}
	state, err := m.recordedReactions(ctx, pr.URL)
	if err != nil {
		return errors.Join(ErrReactionDeferred, err)
	}
	for _, n := range boundReactions(gate, facts, state) {
		f := reactionFact(flow.HeadSubject(nil, pr.URL, facts.HeadSHA), flow.Subject{}, n)
		if f.Name != selected.Name || f.Occurrence != selected.Occurrence {
			continue
		}
		if n.Urgent {
			var episode flow.Subject
			for _, sub := range selected.Subjects {
				if sub.Scope == "conflict/"+pr.URL {
					episode = sub
				}
			}
			if len(selected.Subjects) != 2 || episode.Identity != "conflict" {
				return errors.Join(ErrReactionDeferred, domain.ErrTaskChanged)
			}
			// Advance the durable signature only after a confirmed clear. An
			// unknown observation or replacement head keeps the same episode.
			n.Signature = conflictReceipt(n.Signature, episode)
		}
		if m.guard == nil || n.Message == "" {
			return errors.Join(ErrReactionDeferred, domain.ErrTaskChanged)
		}
		outcome, err := m.sendOnceWithReceipt(ctx, id, pr.URL, n.Key, n.Signature, n.Message, n.MaxAttempts, n.Urgent, n.FeedbackItems, flow.Identity(id, selected.Check.HeadSHA, selected.Key()))
		if outcome == sendOnceSuppressed || outcome == sendOnceReconciled {
			return errors.Join(ErrReactionDeferred, err)
		}
		// An attempted write or a failed receipt save requires inspection.
		return err
	}
	// Revalidation can remove a selected nudge before the guard is
	// reached, for example when a dialog disables CI input.
	return ErrReactionDeferred
}

func mirrorCompletion(id domain.SessionID, prs []domain.PullRequest, done bool) {
	var inputs []flow.CompletionPR
	for _, pr := range prs {
		inputs = append(inputs, flow.CompletionPR{Merged: pr.Merged, Closed: pr.Closed})
	}
	check := flow.PRsSettled(inputs, time.Time{}, false)
	legacy := flow.Check{State: flow.Blocked, Reason: check.Reason}
	if done {
		legacy = flow.Check{State: flow.Ready, Reason: "prs_settled"}
	}
	shadow.Compare(flow.Evidence("ao.completionCandidate", check, string(id), flow.Revision(nil, "session", string(id))), "ao.requestCompletion", legacy)
}

func conflictReceipt(sig string, episode flow.Subject) string {
	if episode.Version == 1 {
		return sig
	}
	return flow.Identity(sig, episode.Version)
}

func (m *Manager) recordedReactions(ctx context.Context, url string) (reactionPayload, error) {
	var state reactionPayload
	raw, err := m.store.GetPRLastNudgeSignature(ctx, url)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &state)
	}
	return state, err
}

// ReactionCommandAccepted reconstructs the selected fact from the immutable
// command subjects. The latest checkpoint may already have retired it.
func (m *Manager) ReactionCommandAccepted(ctx context.Context, id domain.SessionID, e flow.Effect) bool {
	if len(e.Subjects) != 2 {
		return false
	}
	var head, source flow.Subject
	for _, sub := range e.Subjects {
		if strings.HasPrefix(sub.Scope, "pr/") {
			head = sub
		} else {
			source = sub
		}
	}
	url := strings.TrimPrefix(head.Scope, "pr/")
	if url == "" || head.Identity == "" {
		return false
	}
	var event string
	occurrence := source.Identity
	switch e.Name {
	case "ao.sendCI":
		event = "ao.ciFailure"
	case "ao.sendFeedback":
		event = "ao.feedbackReady"
	case "ao.sendConflict":
		event = "ao.stackConflict"
		occurrence = flow.Identity(mergeConflictKey(url), string(domain.MergeConflicting))
	default:
		return false
	}
	fact := flow.Evidence(event, flow.Check{State: flow.Ready, PRURL: url, HeadSHA: head.Identity}, occurrence, e.Subjects...)
	return fact.Key() == e.Occurrence && m.ReactionAccepted(ctx, id, fact)
}

// ReactionAccepted inspects the durable signature without asking the guard
// to send anything. A different or absent receipt leaves delivery uncertain.
func (m *Manager) ReactionAccepted(ctx context.Context, id domain.SessionID, selected flow.Fact) bool {
	url := selected.Check.PRURL
	state, err := m.recordedReactions(ctx, url)
	if err != nil {
		return false
	}
	if state.WorkflowReceipt == flow.Identity(id, selected.Check.HeadSHA, selected.Key()) {
		return true
	}
	// Older deliveries only have the per-PR signatures.
	pr, found, err := m.store.GetPR(ctx, url)
	if err != nil || !found || pr.SessionID != id || pr.HeadSHA != selected.Check.HeadSHA {
		return false
	}
	for key, sig := range state.Seen {
		if selected.Name == "ao.stackConflict" {
			if len(selected.Subjects) != 2 || key != mergeConflictKey(url) {
				continue
			}
			original := string(domain.MergeConflicting)
			for _, sub := range selected.Subjects {
				if sub.Scope == "conflict/"+url && sig == conflictReceipt(original, sub) && flow.Identity(key, original) == selected.Occurrence {
					return true
				}
			}
		} else if flow.Identity(key, sig) == selected.Occurrence {
			return true
		}
	}
	return false
}

// SetWorkflowObserver routes durable SCM evidence before the observer
// acknowledges its hash. Missing receivers during startup defer acknowledgement.
func (m *Manager) SetWorkflowObserver(fn func(context.Context, domain.SessionID, ports.SCMObservation) error) {
	m.workflowMu.Lock()
	defer m.workflowMu.Unlock()
	m.captureWorkflow = fn
}
