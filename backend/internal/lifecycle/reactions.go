package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionguard"
)

const reviewMaxNudge = 3

type reactionState struct {
	workflowReceipts map[string]string
	mu               sync.Mutex
	seen             map[string]string
	attempts         map[string]int
	feedbackPayloads map[string]string
	feedbackStates   map[string]domain.ReviewFeedbackDeliveryState
	// loaded tracks PR URLs whose persisted dedup payload has been merged into
	// seen/attempts during this process. Lazy: we only pay the DB read on the
	// first reaction touching each PR after startup.
	loaded map[string]bool
	// pendingRearm tracks PR URLs whose merge-conflict re-arm has been applied
	// in memory but whose durable write failed. The in-memory delete stands (a
	// conflict returning in this process must still nudge), so without this the
	// next re-arm would see nothing armed, take the early return, and never
	// retry the store — leaving the stale "conflicting" signature on disk to
	// suppress the nudge after a restart. Cleared once the write lands.
	pendingRearm map[string]bool
}

func newReactionState() reactionState {
	return reactionState{workflowReceipts: map[string]string{}, seen: map[string]string{}, attempts: map[string]int{}, feedbackPayloads: map[string]string{}, feedbackStates: map[string]domain.ReviewFeedbackDeliveryState{}, loaded: map[string]bool{}, pendingRearm: map[string]bool{}}
}

// reactionPayload is the JSON document persisted in pr.last_nudge_signature.
// Keeping the schema explicit (and stable) lets the daemon restart and resume
// the existing dedup state without re-nudging an agent.
type reactionPayload struct {
	WorkflowReceipt  string                             `json:"workflowReceipt,omitempty"`
	Feedback         domain.ReviewFeedbackDeliveryState `json:"feedback,omitempty"`
	Seen             map[string]string                  `json:"seen,omitempty"`
	Attempts         map[string]int                     `json:"attempts,omitempty"`
	FeedbackPayloads map[string]string                  `json:"feedbackPayloads,omitempty"`
}

// Reaction carries the existing receipt identity and exact input.
type Reaction struct {
	FeedbackItems           []domain.ReviewFeedbackItem
	Key, Signature, Message string
	MaxAttempts             int
	Urgent                  bool
}

// ReactionGate is evaluated before loading feedback or policies. A confirmed
// clear re-arms conflict delivery even while a controller is dead.
type ReactionGate struct {
	CheckCompletion, Rearm, Deliver, CheckCI bool
}

func PlanObservation(rec domain.SessionRecord, o ports.PRObservation) ReactionGate {
	if !o.Fetched {
		return ReactionGate{}
	}
	if o.Merged || o.Closed {
		return ReactionGate{CheckCompletion: !rec.IsTerminated && rec.TerminateOnPRMerge && rec.Activity.State != domain.ActivityActive}
	}
	eligibility := rec.TaskType.Eligibility()
	live := !rec.IsTerminated && rec.Activity.State != domain.ActivityExited
	deliver := live && (eligibility.AutoFixCI || eligibility.AutoFixReviewComments || eligibility.AutoFixConflicts)
	return ReactionGate{Rearm: mergeabilityClearsConflict(o.Mergeability), Deliver: deliver,
		CheckCI: deliver && !rec.Activity.State.NeedsInput() && o.CI == domain.CIFailing}
}

type ReactionFacts struct {
	HeadSHA                                     string
	Observation                                 ports.PRObservation
	Reviews                                     []domain.PullRequestReview
	FeedbackReady, InjectCI, ConflictActionable bool
}

// ApplyPRObservation reacts to a fetched PR observation after the PR service has
// persisted it. It does not write PR rows; it owns PR-driven lifecycle effects
// and sends actionable agent nudges such as rebase, fix-CI, and
// address-review-feedback prompts.
func (m *Manager) ApplyPRObservation(ctx context.Context, id domain.SessionID, o ports.PRObservation) error {
	if !o.Fetched {
		return nil
	}
	// A PR observation is this session's earliest opportunity to durably record
	// "this session produced a PR" — reconcile immediately rather than waiting
	// for the artifact-output poller's next tick. A failure here must not
	// swallow the nudge delivery below, so it is logged, not returned.
	if err := m.ReconcileSessionOutputType(ctx, id); err != nil {
		slog.Default().Warn("lifecycle: reconcile session output type", "session", id, "err", err)
	}
	// A PR reaching a terminal state (merged or closed) no longer ends the
	// session on its own: a session may own several PRs. Terminate only when no
	// open PR remains and at least one of them merged. The observer persists the
	// PR row before calling lifecycle, so the store already reflects this
	// transition when sessionComplete reads it.
	rec, ok, err := m.store.GetSession(ctx, id)
	if err != nil || !ok {
		return err
	}
	if rec.WorkflowRef != "" {
		return nil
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

// collectReactions has no delivery, teardown or acknowledgement path. Keep
// policy errors separate so one missing input cannot hide another.
func (m *Manager) collectReactions(ctx context.Context, id domain.SessionID, o ports.PRObservation, gate ReactionGate, barrier func(context.Context, domain.SessionID, string) (bool, error)) (facts ReactionFacts, fatal, ciPolicyErr, feedbackErr, blockedCheckErr error) {

	reviews, err := m.store.ListPRReviews(ctx, o.URL)
	if err != nil {
		return facts, fmt.Errorf("list persisted reviews for %s: %w", o.URL, err), nil, nil, nil
	}
	comments, err := m.store.ListPRComments(ctx, o.URL)
	if err != nil {
		return facts, fmt.Errorf("list persisted comments for %s: %w", o.URL, err), nil, nil, nil
	}
	// The worker posts with the PR author's account, so its own replies
	// ("Fixed in abc123") come back as review comments; never inject them.
	// Unknown author (no PR row yet): nothing is filtered.
	var prAuthor string
	if pr, ok, err := m.store.GetPR(ctx, o.URL); err == nil && ok {
		prAuthor = pr.Author
		facts.HeadSHA = pr.HeadSHA
	}
	o.Comments = prCommentObservations(domain.WithoutPRAuthorReviewReplies(comments, prAuthor))

	if gate.CheckCI {
		pr, ok, err := m.store.GetPR(ctx, o.URL)
		switch {
		case err != nil:
			ciPolicyErr = fmt.Errorf("load CI injection policy for %s: %w", o.URL, err)
		case !ok:
			ciPolicyErr = fmt.Errorf("load CI injection policy for %s: PR not found", o.URL)
		case pr.AutoInjectCI:
			facts.InjectCI = true
		}
	}

	// One complete snapshot is one provider input. Never wake the lead on
	// the first inline comment while the rest of the review is still queued.
	ready, err := barrier(ctx, id, o.URL)
	if err != nil {
		feedbackErr = err
	} else if !ready {
		feedbackErr = domain.ErrReviewFeedbackSnapshotPending
	}
	facts.Observation = o
	facts.Reviews = reviews
	facts.FeedbackReady = ready

	// Only the merge-conflict nudge needs a store read (the parent-stack check).
	// A read error there must NOT discard the CI/review nudges already queued
	// above — returning early here would re-introduce the "one condition
	// suppresses the others" coupling this queue was built to remove. So on error
	// we skip only the merge-conflict nudge (it self-heals on the next poll) and
	// defer the error past the send loop, still surfacing it so the observer logs
	// and re-polls.

	if o.Mergeability == domain.MergeConflicting {
		// The session's "Automatically fix CI failures" switch also covers merge
		// conflicts, so a session reviewing someone else's PR with the switch off
		// is never told to rebase it. Fail closed: an unreadable policy skips
		// this nudge and is surfaced below, like the parent-stack check.
		pr, prFound, prErr := m.store.GetPR(ctx, o.URL)
		var skip bool
		var err error
		switch {
		case prErr != nil:
			err = fmt.Errorf("load CI injection policy for %s: %w", o.URL, prErr)
		case !prFound:
			err = fmt.Errorf("load CI injection policy for %s: PR not found", o.URL)
		case !pr.AutoInjectCI:
			skip = true
		default:
			// Only the bottom of a stack is eligible for the rebase nudge. A PR
			// stacked on an open parent is expected to report conflicts against
			// its parent branch until the parent merges and it retargets, so
			// nudging the agent to rebase it now would be noise. Mergeability
			// UNKNOWN (the brief post-retarget recompute window) never reaches
			// here.
			var prs []domain.PullRequest
			prs, err = m.store.ListPRsBySession(ctx, id)
			skip = BlockedByOpenParent(prs, o.URL)
		}
		switch {
		case err != nil:
			blockedCheckErr = err
		case !skip:
			facts.ConflictActionable = true
		}
	}
	return facts, nil, ciPolicyErr, feedbackErr, blockedCheckErr
}

// PlanReactions keeps CI, complete feedback and urgent conflict independent,
// in delivery order. A policy or stack lookup failure disables only that input.
func PlanReactions(gate ReactionGate, f ReactionFacts) []Reaction {
	if !gate.Deliver {
		return nil
	}
	o := f.Observation
	ident := prIdentity(o)
	var nudges []Reaction
	if gate.CheckCI && f.InjectCI {
		checks := failedPRChecks(o.Checks)
		if len(checks) > 0 {
			msg := formatCIFailureMessage(checks)
			if ident != "your PR" {
				msg = strings.Replace(msg, "your PR", ident, 1)
			}
			if o.URL != "" {
				msg += "\nPR: " + domain.SanitizeControlChars(o.URL)
			}
			nudges = append(nudges, Reaction{Key: "ci:" + o.URL, Signature: ciFailureSignature(checks), Message: msg, MaxAttempts: 0})
		}
	}
	if f.FeedbackReady {
		reviews := slices.Clone(f.Reviews)
		var selected []ports.PRCommentObservation
		for _, comment := range unresolvedReviewComments(o.Comments) {
			if comment.AutoInjectReview {
				selected = append(selected, comment)
			}
		}
		sort.Slice(selected, func(i, j int) bool { return selected[i].ID < selected[j].ID })
		sort.Slice(reviews, func(i, j int) bool { return reviews[i].ID < reviews[j].ID })
		var selectedReviews []domain.PullRequestReview
		if o.Review == domain.ReviewChangesRequest {
			for _, review := range reviews {
				if review.State == domain.ReviewChangesRequest && review.AutoInjectReview {
					selectedReviews = append(selectedReviews, review)
				}
			}
		}
		if len(selected) > 0 || len(selectedReviews) > 0 {
			msg := formatReviewFeedbackMessage(o.URL, selected, selectedReviews)
			sig := reviewFeedbackSignature(selected, selectedReviews)
			nudges = append(nudges, Reaction{Key: "feedback:" + o.URL + ":" + sig, Signature: sig, Message: msg, MaxAttempts: reviewMaxNudge, FeedbackItems: reviewFeedbackItems(selected, selectedReviews)})
		}
	}
	if o.Mergeability == domain.MergeConflicting && f.ConflictActionable {
		msg := "There are merge conflicts on " + ident + ". Rebase onto the base branch and resolve them."
		if o.URL != "" {
			msg += "\nPR: " + domain.SanitizeControlChars(o.URL)
		}
		nudges = append(nudges, Reaction{Key: mergeConflictKey(o.URL), Signature: string(o.Mergeability), Message: msg, MaxAttempts: 0, Urgent: true})
	}
	return nudges
}

// ArchiveWorkflowDelivery handles the optional archive after the engine
// has confirmed task completion. Keep it pending while a mutation owns the lead.
func (m *Manager) ArchiveWorkflowDelivery(ctx context.Context, id domain.SessionID) (bool, error) {
	done, err := m.sessionComplete(ctx, id)
	if err != nil || !done {
		return false, err
	}
	return true, m.terminateCompletedSession(ctx, id)
}

func (m *Manager) terminateCompletedSession(ctx context.Context, id domain.SessionID) error {
	if m.sessionMutationInProgress(id) {
		return nil
	}
	m.mu.Lock()
	terminator := m.completionTerminator
	m.mu.Unlock()
	if terminator == nil {
		return fmt.Errorf("terminate completed session %s: session terminator is not configured", id)
	}
	_, err := terminator.ArchiveCompletedDelivery(ctx, id)
	if err != nil {
		return fmt.Errorf("terminate completed session %s: %w", id, err)
	}
	return nil
}

// sessionComplete reports whether the session has reached the multi-PR
// completion bar: at least one PR merged and no PR still open. A session with no
// PRs, or with any open PR, is not complete.
func (m *Manager) sessionComplete(ctx context.Context, id domain.SessionID) (bool, error) {
	prs, err := m.store.ListPRsBySession(ctx, id)
	if err != nil {
		return false, err
	}
	done := SessionComplete(prs)
	mirrorCompletion(id, prs, done)
	return done, nil
}

func SessionComplete(prs []domain.PullRequest) bool {
	merged := false
	for _, pr := range prs {
		if !pr.Merged && !pr.Closed {
			return false
		}
		if pr.Merged {
			merged = true
		}
	}
	return merged
}

// mergeConflictKey is the reaction-dedup key for a PR's merge-conflict nudge.
// The send path and the re-arm path share it so the two cannot drift.
func mergeConflictKey(prURL string) string { return "merge-conflict:" + prURL }

// mergeabilityClearsConflict reports whether an observation positively
// establishes that a PR is no longer conflicting, which is what re-arms its
// merge-conflict nudge (#4528).
//
// Only states the provider actually computed count. `unknown` is the transient
// GitHub reports while it recomputes mergeability after a push or a retarget;
// re-arming on it would defeat the dedup entirely, since a conflict that never
// went away flaps unknown → conflicting and would re-nudge on every poll.
// `blocked` is excluded on the same grounds even though it is not literally a
// conflict: the observer synthesizes it locally from draft / failing-CI /
// changes-requested facts (see mergeabilityFromProviderFacts), so it is reported
// even while provider mergeability is still unknown and cannot be read as proof
// the conflict is gone. `mergeable` and `unstable` both require a computed
// provider rollup that ruled conflicts out first, so both are definitive.
func mergeabilityClearsConflict(state domain.Mergeability) bool {
	return state == domain.MergeMergeable || state == domain.MergeUnstable
}

// rearmMergeConflict clears the merge-conflict dedup entry for prURL so a later
// conflicting observation notifies again. sendOnce otherwise keeps the
// "merge-conflict:<url>" = "conflicting" signature forever: a PR rebased clean
// and then made conflicting again by a base-branch advance stayed silent, and
// because the signature is persisted in pr.last_nudge_signature the suppression
// survived daemon restarts (#4528).
//
// Only this PR's merge-conflict key is touched, so the CI and review-feedback
// entries for the same PR keep their signatures and resolving a conflict cannot
// replay unrelated nudges. The persisted payload is loaded first: after a
// restart the in-memory maps are empty, and persisting from them alone would
// erase every other key the PR row still holds.
func (m *Manager) rearmMergeConflict(ctx context.Context, prURL string) error {
	if m.guard == nil || prURL == "" {
		return nil
	}
	m.react.mu.Lock()
	defer m.react.mu.Unlock()

	if !m.react.loaded[prURL] {
		if err := m.loadPRSignaturesLocked(ctx, prURL); err != nil {
			return err
		}
		m.react.loaded[prURL] = true
	}
	key := mergeConflictKey(prURL)
	_, seen := m.react.seen[key]
	_, attempted := m.react.attempts[key]
	if !seen && !attempted && !m.react.pendingRearm[prURL] {
		// Nothing is armed and no earlier re-arm is still owed a durable write,
		// so skip the store write: a steadily mergeable PR must not re-persist
		// an unchanged payload on every poll.
		return nil
	}
	delete(m.react.seen, key)
	delete(m.react.attempts, key)
	if err := m.persistPRSignaturesLocked(ctx, prURL); err != nil {
		// The in-memory delete deliberately stands: a conflict returning later
		// in this process must still nudge. But disk still holds the stale
		// "conflicting" signature, which a restart would reload and use to
		// suppress that nudge — the exact bug this re-arm exists to fix. Mark
		// the PR so every later non-conflicting observation retries the write
		// until it lands, instead of taking the early return above.
		m.react.pendingRearm[prURL] = true
		return err
	}
	delete(m.react.pendingRearm, prURL)
	return nil
}

// BlockedByOpenParent reports whether the PR at prURL is stacked on top of
// another still-open PR in the same session — i.e. its target branch is the
// source branch of a sibling open PR. Such a PR is not the bottom of its stack
// and is exempt from merge-conflict nudges. Branch facts are read from the
// store, which the observer has already updated for this observation.
func BlockedByOpenParent(prs []domain.PullRequest, prURL string) bool {
	openSources := make(map[string]bool, len(prs))
	for _, pr := range prs {
		if !pr.Merged && !pr.Closed && pr.SourceBranch != "" {
			openSources[pr.SourceBranch] = true
		}
	}
	for _, pr := range prs {
		if pr.URL == prURL {
			return pr.TargetBranch != "" && openSources[pr.TargetBranch]
		}
	}
	return false
}

// ApplySCMObservation is the provider-neutral lifecycle entrypoint used by the
// SCM observer. The existing reaction logic still operates on PRObservation, so
// lifecycle performs the compatibility projection internally instead of leaking
// the old PR DTO back into the observer/provider boundary.
func (m *Manager) ApplySCMObservation(ctx context.Context, id domain.SessionID, o ports.SCMObservation) error {
	if !o.Fetched {
		return nil
	}
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	var reactionErr error
	if found && rec.WorkflowRef != "" {
		if err := m.ReconcileSessionOutputType(ctx, id); err != nil {
			return err
		}
		m.workflowMu.RLock()
		capture := m.captureWorkflow
		m.workflowMu.RUnlock()
		if capture == nil {
			reactionErr = domain.ErrTaskChanged
		} else if rec.TaskParentID == "" {
			reactionErr = capture(ctx, id, o)
		}
	} else {
		reactionErr = m.ApplyPRObservation(ctx, id, scmToPRObservation(o))
	}
	ready, err := m.scmObservationReadyToMerge(ctx, o)
	if err != nil {
		return err
	}
	intent, err := m.notificationIntentForCurrentSCM(ctx, id, o, ready)
	if err != nil {
		return err
	}
	m.emitNotification(ctx, intent)
	m.resolveNotifications(ctx, readyToMergeResolutions(id, o, ready, m.clock())...)
	return reactionErr
}

// readyToMergeResolutions reports the ready-to-merge notification this
// observation made stale. The PR either got merged/closed, or stopped being
// mergeable — either way the "this is ready for you to merge" ping no longer
// describes anything the user can act on.
func readyToMergeResolutions(id domain.SessionID, o ports.SCMObservation, ready bool, now time.Time) []ports.NotificationResolution {
	if ready {
		return nil
	}
	return []ports.NotificationResolution{{
		Type:       domain.NotificationReadyToMerge,
		SessionID:  id,
		PRURL:      firstSCMNonEmpty(o.PR.URL, o.PR.HTMLURL),
		ResolvedAt: timeOr(o.ObservedAt, now),
	}}
}

func (m *Manager) notificationIntentForCurrentSCM(ctx context.Context, id domain.SessionID, o ports.SCMObservation, ready bool) (*ports.NotificationIntent, error) {
	// Serialize the session snapshot with activity transitions so ready-to-merge
	// notifications do not race against a simultaneous waiting_input update.
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok, err := m.store.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return m.notificationIntentForSCM(rec, o, ready), nil
}

func (m *Manager) notificationIntentForSCM(rec domain.SessionRecord, o ports.SCMObservation, ready bool) *ports.NotificationIntent {
	prURL := firstSCMNonEmpty(o.PR.URL, o.PR.HTMLURL)
	base := ports.NotificationIntent{
		SessionID:          rec.ID,
		ProjectID:          rec.ProjectID,
		PRURL:              prURL,
		CreatedAt:          timeOr(o.ObservedAt, m.clock()),
		SessionDisplayName: rec.DisplayName,
		PRNumber:           o.PR.Number,
		PRTitle:            o.PR.Title,
		PRSourceBranch:     o.PR.SourceBranch,
		PRTargetBranch:     o.PR.TargetBranch,
		Provider:           o.Provider,
		Repo:               o.Repo,
	}
	if o.PR.Merged {
		base.Type = domain.NotificationPRMerged
		return &base
	}
	if o.PR.Closed {
		base.Type = domain.NotificationPRClosedUnmerged
		return &base
	}
	if rec.IsTerminated || rec.Activity.State.NeedsInput() || !ready {
		return nil
	}
	base.Type = domain.NotificationReadyToMerge
	return &base
}

// scmObservationIsReadyToMerge projects a live observation into the shared
// readiness rule (domain.MergeReadiness). Startup reconciliation applies the
// same rule to the stored facts, so the two paths cannot disagree about what
// "ready to merge" means.
func (m *Manager) scmObservationReadyToMerge(ctx context.Context, o ports.SCMObservation) (bool, error) {
	ready := domain.MergeReadiness{
		Draft:              o.PR.Draft,
		Merged:             o.PR.Merged,
		Closed:             o.PR.Closed,
		CI:                 domain.CIState(o.CI.Summary),
		Review:             domain.ReviewDecision(o.Review.Decision),
		Mergeability:       domain.Mergeability(o.Mergeability.State),
		UnresolvedComments: hasUnresolvedSCMComments(o.Review.Threads),
	}.ReadyToMerge()
	if !ready {
		return false, nil
	}
	prURL := firstSCMNonEmpty(o.PR.URL, o.PR.HTMLURL)
	comments, err := m.store.ListPRComments(ctx, prURL)
	if err != nil {
		return false, fmt.Errorf("list persisted comments for %s: %w", prURL, err)
	}
	for _, comment := range comments {
		if domain.IsActionableReviewComment(comment.Resolved, comment.IsBot, comment.File, comment.Line) {
			return false, nil
		}
	}
	return true, nil
}

func hasUnresolvedSCMComments(threads []ports.SCMReviewThreadObservation) bool {
	for _, th := range threads {
		for _, c := range th.Comments {
			if domain.IsActionableReviewComment(th.Resolved, c.IsBot, th.Path, th.Line) {
				return true
			}
		}
	}
	return false
}

func scmToPRObservation(o ports.SCMObservation) ports.PRObservation {
	pr := ports.PRObservation{
		Fetched:      o.Fetched,
		URL:          firstSCMNonEmpty(o.PR.URL, o.PR.HTMLURL),
		Number:       o.PR.Number,
		Title:        o.PR.Title,
		SourceBranch: o.PR.SourceBranch,
		TargetBranch: o.PR.TargetBranch,
		Draft:        o.PR.Draft,
		Merged:       o.PR.Merged,
		Closed:       o.PR.Closed,
		CI:           domain.CIState(o.CI.Summary),
		Review:       domain.ReviewDecision(o.Review.Decision),
		Mergeability: domain.Mergeability(o.Mergeability.State),
	}
	if pr.CI == "" {
		pr.CI = domain.CIUnknown
	}
	if pr.Review == "" {
		pr.Review = domain.ReviewNone
	}
	if pr.Mergeability == "" {
		pr.Mergeability = domain.MergeUnknown
	}
	checkCommit := firstSCMNonEmpty(o.CI.HeadSHA, o.PR.HeadSHA)
	for _, ch := range o.CI.FailedChecks {
		status := domain.PRCheckStatus(ch.Status)
		if status == "" {
			status = domain.PRCheckFailed
		}
		logTail := ch.LogTail
		if logTail == "" {
			logTail = o.CI.FailureLogTail
		}
		pr.Checks = append(pr.Checks, ports.PRCheckObservation{
			Name:       ch.Name,
			CommitHash: checkCommit,
			Status:     status,
			Conclusion: ch.Conclusion,
			URL:        ch.URL,
			LogTail:    logTail,
		})
	}
	return pr
}

func prCommentObservations(comments []domain.PullRequestComment) []ports.PRCommentObservation {
	out := make([]ports.PRCommentObservation, 0, len(comments))
	for _, comment := range comments {
		if !domain.IsActionableReviewComment(comment.Resolved, comment.IsBot, comment.File, comment.Line) {
			continue
		}
		out = append(out, ports.PRCommentObservation{
			ID:               comment.ID,
			ThreadID:         comment.ThreadID,
			ReviewID:         comment.ReviewID,
			Author:           comment.Author,
			File:             comment.File,
			Line:             comment.Line,
			Body:             comment.Body,
			URL:              comment.URL,
			Resolved:         comment.Resolved,
			AutoInjectReview: comment.AutoInjectReview,
		})
	}
	return out
}

// ApplyTrackerFacts reacts to a fetched Tracker issue observation. It owns the
// issue-driven side of session lifecycle and the initial bot-mention nudge;
// it does NOT persist tracker rows (the future Tracker observer in #35 owns
// the read-side persistence path).
//
// Reactions today:
//   - Issue terminal (state == done or cancelled) → MarkTerminated. The
//     reducer is idempotent — repeat observations on an already-terminated
//     session are no-ops because MarkTerminated skips when IsTerminated.
//   - Assignee changed → log only. No session-state reaction yet; the policy
//     for "assignee changed away from AO" is reserved for the write-side work
//     tracked by #40.
//   - New bot comment → one-time nudge using the same sendOnce + dedup
//     signature pattern as the SCM lane. Dedup is in-memory only for now;
//     cross-restart persistence lands with the Tracker observer (issue #35)
//     when issue-row signature storage is on the table.
func (m *Manager) ApplyTrackerFacts(ctx context.Context, id domain.SessionID, o ports.TrackerObservation) error {
	if !o.Fetched {
		return nil
	}
	if isTerminalTrackerState(o.Issue.State) {
		rec, found, err := m.store.GetSession(ctx, id)
		if err != nil || !found {
			return err
		}
		// A tracker outcome is delivery evidence, not proof that the task
		// stopped. Worker completion is owned by the workflow executor.
		if rec.TaskLifecycle != "" {
			return nil
		}
		if m.sessionMutationInProgress(id) {
			return nil
		}
		return m.MarkTerminated(ctx, id)
	}
	rec, ok, err := m.store.GetSession(ctx, id)
	if err != nil || !ok {
		return err
	}
	if cannotNudge(rec) {
		return nil
	}
	if o.Changed.Assignee {
		slog.Default().Info("lifecycle: tracker issue assignee changed",
			"session", id, "issue", o.Issue.URL, "assignee", o.Issue.Assignee)
	}
	if o.Changed.Comments {
		bodies, ids := newBotCommentContent(o.Comments)
		if len(ids) > 0 {
			msg := "A bot left a new comment on your tracker issue. Address it and update the session."
			if joined := strings.Join(bodies, "\n\n"); strings.TrimSpace(joined) != "" {
				msg += "\n\n" + joined
			}
			// Empty prURL routes sendOnce through its in-memory-only branch:
			// the PR-row signature load/persist is skipped, so the dedup
			// survives only for the lifetime of this Manager. Cross-restart
			// persistence ships with #35.
			_, err := m.sendOnce(ctx, id, "", "tracker-bot:"+o.Issue.URL, strings.Join(ids, ","), msg, 0, false, nil)
			return err
		}
	}
	return nil
}

// cannotNudge is the lifecycle entry guard for automated pane delivery. The
// just-in-time sessionguard remains authoritative, but refusing exited agents
// here avoids repeated dedup/store work for a pane that now contains a shell.
//
// ApplyPRObservation does NOT call this helper directly: it needs a narrower
// carve-out so the merge-conflict nudge alone can bypass the needs-input
// condition below (see its needsInput comment), so it inlines the
// terminated/exited half of this check and evaluates needs-input separately.
// Every other nudge path in this package (ApplyTrackerFacts)
// still gates on the full condition here, unchanged.
func cannotNudge(rec domain.SessionRecord) bool {
	return rec.IsTerminated || rec.Activity.State.NeedsInput() || rec.Activity.State == domain.ActivityExited
}

func isTerminalTrackerState(state domain.NormalizedIssueState) bool {
	return state == domain.IssueDone || state == domain.IssueCancelled
}

func newBotCommentContent(comments []ports.TrackerCommentObservation) ([]string, []string) {
	bodies := make([]string, 0, len(comments))
	ids := make([]string, 0, len(comments))
	for _, c := range comments {
		if !c.IsBot {
			continue
		}
		// Both an ID and a body are required: ID anchors the dedup
		// signature (an empty ID collapses to "" which collides with
		// the zero value of m.react.seen[key] and silently suppresses
		// the nudge), and a body is what we actually need to surface
		// to the agent.
		if c.ID == "" || strings.TrimSpace(c.Body) == "" {
			continue
		}
		bodies = append(bodies, c.Body)
		ids = append(ids, c.ID)
	}
	return bodies, ids
}

func firstSCMNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// prIdentity renders a short, sanitized PR identity ("PR #123 \"Title\"
// (feat/x → main)") for nudge messages so an agent in a multi-PR session can
// tell which PR — and where in a stack — a nudge refers to. Title and branch
// names are provider-controlled and reach the agent's live pane, so both are
// control-char sanitized. Falls back to "your PR" when the number is unknown.
func prIdentity(o ports.PRObservation) string {
	if o.Number <= 0 {
		return "your PR"
	}
	id := fmt.Sprintf("PR #%d", o.Number)
	if o.Title != "" {
		id += fmt.Sprintf(" %q", domain.SanitizeControlChars(o.Title))
	}
	if o.SourceBranch != "" && o.TargetBranch != "" {
		id += fmt.Sprintf(" (%s → %s)", domain.SanitizeControlChars(o.SourceBranch), domain.SanitizeControlChars(o.TargetBranch))
	}
	return id
}

func failedPRChecks(checks []ports.PRCheckObservation) []ports.PRCheckObservation {
	failed := make([]ports.PRCheckObservation, 0, len(checks))
	for _, ch := range checks {
		if ch.Status == domain.PRCheckFailed {
			failed = append(failed, ch)
		}
	}
	return failed
}

func ciFailureSignature(checks []ports.PRCheckObservation) string {
	parts := make([]string, 0, len(checks))
	hasCancellation := false
	for _, ch := range checks {
		status, tail := string(ch.Status), ch.LogTail
		if ch.Conclusion == "cancelled" {
			// A cancelled job may have no logs. Changes in log availability
			// should not wake the lead again for the same cancellation.
			status, tail = ch.Conclusion, ""
			hasCancellation = true
		}
		parts = append(parts, strings.Join([]string{ch.Name, ch.CommitHash, status, ch.URL, tail}, "\x00"))
	}
	if hasCancellation {
		// Stored checks can replay in a different order from GitHub's response.
		sort.Strings(parts)
	}
	return strings.Join(parts, "\x01")
}

func formatCIFailureMessage(checks []ports.PRCheckObservation) string {
	var msg strings.Builder
	msg.WriteString("CI is failing on your PR.\n")
	cancelled := false
	for _, ch := range checks {
		name := domain.SanitizeControlChars(ch.Name)
		if strings.TrimSpace(name) == "" {
			name = "unnamed check"
		}
		if ch.Conclusion == "cancelled" {
			cancelled = true
			fmt.Fprintf(&msg, "\nCancelled job in a failed workflow: %s", name)
			if ch.URL != "" {
				fmt.Fprintf(&msg, "\nJob URL: %s", domain.SanitizeControlChars(ch.URL))
			}
		} else {
			status := domain.SanitizeControlChars(string(ch.Status))
			if strings.TrimSpace(status) == "" {
				status = "failed"
			}
			fmt.Fprintf(&msg, "\nFailed: %s (%s)", name, status)
			if ch.URL != "" {
				fmt.Fprintf(&msg, "\nFailure URL: %s", domain.SanitizeControlChars(ch.URL))
			}
		}
		if ch.LogTail != "" {
			// LogTail is raw CI job output; sanitize before it reaches the
			// agent's live pane so embedded escape sequences can't drive the
			// terminal (the dedup signature stays on the raw bytes). The fence
			// grows to contain embedded backtick fences without mutating logs.
			tail := domain.SanitizeControlChars(ch.LogTail)
			fence := markdownCodeFence(tail)
			lineCount := len(strings.Split(tail, "\n"))
			lineLabel := "lines"
			if lineCount == 1 {
				lineLabel = "line"
			}
			fmt.Fprintf(&msg, "\n\nLog tail (last %d %s):\n%s\n%s\n%s", lineCount, lineLabel, fence, tail, fence)
		}
		msg.WriteString("\n")
	}
	if cancelled {
		msg.WriteString("\nInspect the workflow and job annotations for the cancellation reason. Check whether a rerun is appropriate before changing code.")
		return msg.String()
	}
	msg.WriteString("\nUse the included log tail and failure URL first; fetch full CI logs only if you need additional context. Fix the issues and push again.")
	return msg.String()
}

func unresolvedReviewComments(comments []ports.PRCommentObservation) []ports.PRCommentObservation {
	unresolved := make([]ports.PRCommentObservation, 0, len(comments))
	for _, c := range comments {
		if c.Resolved {
			continue
		}
		unresolved = append(unresolved, c)
	}
	return unresolved
}

func markdownCodeFence(s string) string {
	maxRun := 0
	run := 0
	for _, r := range s {
		if r == '`' {
			run++
			if run > maxRun {
				maxRun = run
			}
			continue
		}
		run = 0
	}
	if maxRun < 3 {
		return "```"
	}
	return strings.Repeat("`", maxRun+1)
}

// sendOnceOutcome tells a caller whether a nudge is accounted for (actually
// sent, or already covered by dedup state) versus suppressed by the just-in-time
// session guard. It matters for review delivery: a suppressed nudge must NOT be
// stamped delivered, or the feedback is lost when the session later unblocks.
type sendOnceOutcome int

const (
	// sendOnceAccounted: the message was sent, or a prior identical send is
	// already recorded (dedup hit) or the attempt budget is spent. In every
	// case the caller may treat the nudge as delivered — nothing more to do.
	sendOnceAccounted sendOnceOutcome = iota
	// sendOnceSuppressed: the just-in-time guard skipped the paste because the
	// session is terminated or awaiting the user (blocked/waiting_input). The
	// message did NOT reach the worker; the caller must not mark it delivered so
	// it re-fires on the next observation once the session is workable again.
	sendOnceSuppressed
	// A prior overlapping batch was delivered. The current selection
	// still needs receipt reconciliation.
	sendOnceReconciled
)

// ReactionReceipt selects the existing handle before checking signatures.
// Overlapping pending batches must reconcile before a changed selection.
type ReactionReceipt struct {
	Key, Signature     string
	Items              []domain.ReviewFeedbackItem
	Skip, Blocker      string
	ReconcileSelection bool
}

func PriorReaction(n Reaction, feedback domain.ReviewFeedbackDeliveryState, seen map[string]string, attempts map[string]int) ReactionReceipt {
	r := ReactionReceipt{Key: n.Key, Signature: n.Signature, Items: n.FeedbackItems}
	if len(r.Items) > 0 {
		if reason := feedback.Blocker(r.Items); reason != "" {
			r.Skip, r.Blocker = "delivery_blocked", reason
			return r
		}
		// Recover the reserved receipt before permitting a changed selection to
		// create another handle. The exact original payload is loaded below.
		pendingKeys := make([]string, 0, len(feedback.Pending))
		for pendingKey := range feedback.Pending {
			pendingKeys = append(pendingKeys, pendingKey)
		}
		sort.Strings(pendingKeys)
		for _, pendingKey := range pendingKeys {
			batch := feedback.Pending[pendingKey]
			if domain.ReviewFeedbackOverlaps(batch.Items, r.Items) {
				r.ReconcileSelection = pendingKey != r.Key
				r.Key, r.Signature, r.Items = pendingKey, batch.Signature, batch.Items
				break
			}
		}
		covered := true
		for _, item := range r.Items {
			covered = covered && feedback.Accepted[item.Key()]
		}
		if covered {
			r.Skip = "accepted"
			return r
		}
	}
	if seen[r.Key] == r.Signature {
		r.Skip = "duplicate"
	} else if n.MaxAttempts > 0 && attempts[r.Key] >= n.MaxAttempts {
		r.Skip = "attempt_limit"
	}
	return r
}

func (m *Manager) sendOnce(ctx context.Context, id domain.SessionID, prURL, key, sig, msg string, maxAttempts int, urgent bool, feedbackItems []domain.ReviewFeedbackItem) (sendOnceOutcome, error) {
	return m.sendOnceWithReceipt(ctx, id, prURL, key, sig, msg, maxAttempts, urgent, feedbackItems, "")
}

func (m *Manager) sendOnceWithReceipt(ctx context.Context, id domain.SessionID, prURL, key, sig, msg string, maxAttempts int, urgent bool, feedbackItems []domain.ReviewFeedbackItem, workflowReceipt string) (sendOnceOutcome, error) {
	if m.guard == nil {
		return sendOnceAccounted, nil
	}
	m.react.mu.Lock()
	defer m.react.mu.Unlock()

	if prURL != "" && !m.react.loaded[prURL] {
		if err := m.loadPRSignaturesLocked(ctx, prURL); err != nil {
			return sendOnceSuppressed, err
		}
		m.react.loaded[prURL] = true
	}

	feedback := m.react.feedbackStates[prURL]
	receipt := PriorReaction(Reaction{Key: key, Signature: sig, FeedbackItems: feedbackItems, MaxAttempts: maxAttempts}, feedback, m.react.seen, m.react.attempts)
	switch receipt.Skip {
	case "delivery_blocked":
		// Retry a failed durable blocker write, but never redispatch the input.
		if err := m.persistPRSignaturesLocked(ctx, prURL); err != nil {
			return sendOnceSuppressed, err
		}
		return sendOnceSuppressed, fmt.Errorf("%w: %s", domain.ErrReviewFeedbackDeliveryBlocked, receipt.Blocker)
	case "accepted":
		return sendOnceAccounted, m.persistPRSignaturesLocked(ctx, prURL)
	case "":
	default:
		return sendOnceAccounted, nil
	}
	key, sig, feedbackItems = receipt.Key, receipt.Signature, receipt.Items
	attempts := m.react.attempts[key]
	// The guard re-reads the session immediately before pasting: the caller's
	// NeedsInput() entry check ran before this function's dedup/persist I/O, so
	// a permission hook could have stored blocked (or the session could have
	// exited/terminated) in the meantime. A suppressed write returns SUPPRESSED (not
	// accounted), so a review caller won't stamp it delivered and it re-fires
	// once the session is workable again. A store failure inside the guard also
	// suppresses (fail closed, nothing was written); a messenger failure means
	// the write was attempted and stays accounted, matching the pre-guard
	// behavior.
	nudge := m.guard.Nudge
	if strings.HasPrefix(key, "feedback:") {
		if m.feedbackGuard == nil {
			return sendOnceSuppressed, fmt.Errorf("review feedback steering is unavailable")
		}
		nudge = m.feedbackGuard.Nudge
		if saved, ok := m.react.feedbackPayloads[key]; ok {
			msg = saved
		} else {
			// Reserve the exact bytes before any provider input. A line-only
			// update must reuse both the receipt identity and its original payload.
			m.react.feedbackPayloads[key] = msg
			if feedback.Pending == nil {
				feedback.Pending = map[string]domain.ReviewFeedbackBatch{}
			}
			feedback.Pending[key] = domain.ReviewFeedbackBatch{Signature: sig, Items: feedbackItems}
			m.react.feedbackStates[prURL] = feedback
			if err := m.persistPRSignaturesLocked(ctx, prURL); err != nil {
				delete(m.react.feedbackPayloads, key)
				delete(feedback.Pending, key)
				return sendOnceSuppressed, err
			}
		}
	}
	if urgent {
		// Merge-conflict nudges (the only urgent nudge today) must still reach
		// a session idle at a needs-input prompt; NudgeUrgent keeps refusing
		// while a live permission dialog is on screen — including the
		// waiting_input prompts that harnesses without a blocked signal use to
		// represent a masked permission decision (see the urgentNudgeGate
		// predicate). See ApplyPRObservation's needsInput carve-out.
		nudge = func(ctx context.Context, id domain.SessionID, msg string) (sessionguard.Outcome, error) {
			return m.guard.NudgeUrgent(ctx, id, msg, m.urgentNudgeWaitingInputSafe)
		}
	}
	outcome, err := nudge(ctx, id, msg)
	if err != nil {
		if len(feedbackItems) > 0 && errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) {
			if feedback.Blocked == nil {
				feedback.Blocked = map[string]string{}
			}
			for _, item := range feedbackItems {
				feedback.Blocked[item.Identity()] = domain.BoundCoordinationText(err.Error(), 700)
			}
			delete(feedback.Pending, key)
			m.react.feedbackStates[prURL] = feedback
			return sendOnceSuppressed, errors.Join(err, m.persistPRSignaturesLocked(ctx, prURL))
		}

		if outcome != sessionguard.Sent {
			return sendOnceSuppressed, err
		}
		return sendOnceAccounted, err
	}
	if outcome != sessionguard.Sent {
		return sendOnceSuppressed, nil
	}
	// Order: Send → in-memory mutation → durable persist. Sending first means a
	// transient persist failure does NOT swallow a real send (the agent saw the
	// message; subsequent polls in this process suppress re-sends via the
	// in-memory dedup). A persist failure that survives until a daemon restart
	// degrades to one extra nudge — preferred over the inverse (persist before
	// send, then crash mid-call) which would silently lose a real nudge.
	if len(feedbackItems) > 0 {
		if feedback.Accepted == nil {
			feedback.Accepted = map[string]bool{}
		}
		for _, item := range feedbackItems {
			feedback.Accepted[item.Key()] = true
		}
		delete(feedback.Pending, key)
		m.react.feedbackStates[prURL] = feedback
	}
	m.react.seen[key] = sig
	// The live host inspects an outstanding send before it dispatches
	// another. Preserve its original binding across newer SCM observations.
	if workflowReceipt != "" {
		m.react.workflowReceipts[prURL] = workflowReceipt
	}

	m.react.attempts[key] = attempts + 1
	if prURL != "" {
		if err := m.persistPRSignaturesLocked(ctx, prURL); err != nil {
			return sendOnceAccounted, err
		}
	}
	if receipt.ReconcileSelection {
		return sendOnceReconciled, nil
	}
	return sendOnceAccounted, nil
}

// loadPRSignaturesLocked merges any previously persisted reaction-dedup state
// for prURL into the in-memory maps. Caller must hold m.react.mu.
func (m *Manager) loadPRSignaturesLocked(ctx context.Context, prURL string) error {
	raw, err := m.store.GetPRLastNudgeSignature(ctx, prURL)
	if err != nil {
		return err
	}
	if raw == "" {
		return nil
	}
	// Corrupt delivery state cannot safely establish whether an input landed.
	// Fail closed rather than bypassing a saved blocker or receipt identity.
	var p reactionPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return fmt.Errorf("load review feedback delivery state: %w", err)
	}
	m.react.workflowReceipts[prURL] = p.WorkflowReceipt
	m.react.feedbackStates[prURL] = p.Feedback
	for k, v := range p.Seen {
		if _, ok := m.react.seen[k]; !ok {
			m.react.seen[k] = v
		}
	}
	for k, v := range p.Attempts {
		if cur, ok := m.react.attempts[k]; !ok || v > cur {
			m.react.attempts[k] = v
		}
	}
	for k, v := range p.FeedbackPayloads {
		if _, ok := m.react.feedbackPayloads[k]; !ok {
			m.react.feedbackPayloads[k] = v
		}
	}
	return nil
}

// persistPRSignaturesLocked serialises every reaction-dedup entry whose key
// references prURL and writes the JSON payload back via the store. Caller must
// hold m.react.mu. A failed persist surfaces upward so the in-memory mutation
// (which the messenger already acted on) is not silently divergent from disk.
func (m *Manager) persistPRSignaturesLocked(ctx context.Context, prURL string) error {
	payload := reactionPayload{WorkflowReceipt: m.react.workflowReceipts[prURL], Feedback: m.react.feedbackStates[prURL], Seen: map[string]string{}, Attempts: map[string]int{}, FeedbackPayloads: map[string]string{}}
	for k, v := range m.react.feedbackPayloads {
		if reactionKeyTargetsPR(k, prURL) {
			payload.FeedbackPayloads[k] = v
		}
	}
	for k, v := range m.react.seen {
		if reactionKeyTargetsPR(k, prURL) {
			payload.Seen[k] = v
		}
	}
	for k, v := range m.react.attempts {
		if reactionKeyTargetsPR(k, prURL) {
			payload.Attempts[k] = v
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return m.store.UpdatePRLastNudgeSignature(ctx, prURL, string(raw))
}

// reactionKeyTargetsPR matches the "<type>:<url>[:<extra>]" reaction keys used
// by ApplyPRObservation. Anchoring on the second colon-delimited segment keeps
// PR-specific keys grouped with the row that survives a restart.
func reactionKeyTargetsPR(key, prURL string) bool {
	if prURL == "" {
		return false
	}
	parts := strings.SplitN(key, ":", 2)
	if len(parts) != 2 {
		return false
	}
	rest := parts[1]
	return rest == prURL || strings.HasPrefix(rest, prURL+":")
}
