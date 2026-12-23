package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	"github.com/stretchr/testify/require"
)

type pilotSink struct {
	feedbackSink
	targets []domain.SessionID
}

func (s *pilotSink) SteerFeedback(ctx context.Context, id domain.SessionID, message, key string) error {
	s.targets = append(s.targets, id)
	return s.feedbackSink.SteerFeedback(ctx, id, message, key)
}

func TestImplementationPilotReview(t *testing.T) {
	t.Run("manual", func(t *testing.T) { pilotReview(t, false) })
	t.Run("auto", func(t *testing.T) { pilotReview(t, true) })
}

func pilotReview(t *testing.T, auto bool) {
	q := launchQueueWithReviewer(t, auto, uninterrupted, implementation, domain.TaskImplementation, domain.ReviewerClaudeCode)
	h, root := q.h, q.item.LeadSessionID
	original := h.id
	must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(q.item.ID), "completed", "", "", h.now))
	runLiveTaskCommand(t, h, domain.TaskHold, "")
	h.restart()
	q.lead.Store = h.Store
	sink, launcher := &pilotSink{}, &nativeLauncher{}
	host := liveHost(h, q.sessions, sink, launcher, reviews.WithPublicationVerifier(func(_ context.Context, r domain.ReviewRun, id string) error {
		require.Equal(t, map[string]string{"A": "101", "B": "102"}[r.TargetSHA], id)
		return nil
	}))
	host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: q.lead, Messenger: q.lead, InputGate: q.lead})
	provider := &providerGuard{t: t, head: "B"}
	host.Merge.Runtime.Merger = provider
	var calls int
	host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	advanceLive(h, host)
	owner, err := h.Store.WorkflowOwner(h.ctx, root)
	must(t, err)
	require.Equal(t, original, h.id)
	require.Equal(t, implementation, owner.WorkflowRef)
	require.Equal(t, q.item.Settings.WorkflowSnapshot, owner.Snapshot)
	runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
	idle := func() {
		_, err := h.Store.MutateSessionRecord(h.ctx, root, func(r *domain.SessionRecord) (bool, error) {
			r.Activity = domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}
			r.AutoInjectReview = true
			return true, nil
		})
		must(t, err)
	}
	idle()
	pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: root, HeadSHA: "A", CI: domain.CIPassing, Review: domain.ReviewNone}
	q.sessions.current.StatusReadiness = "ready"
	q.sessions.current.KanbanColumn = domain.KanbanReady
	var reports []domain.PullRequestReview
	var comments []domain.PullRequestComment
	observe := func() {
		t.Helper()
		pr.UpdatedAt, pr.ReviewObservedAt = h.now, h.now
		q.sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: pr.HeadSHA, CI: pr.CI, Merged: pr.Merged, Closed: pr.Closed}}
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, reports, nil, comments, ports.ReviewWriteReplace))
		advanceLive(h, host)
	}
	delivery := func(want int) {
		t.Helper()
		saved, ok, err := h.Store.GetWorkQueueItem(h.ctx, q.item.ID)
		must(t, err)
		require.True(t, ok)
		require.Equal(t, want == 1, saved.Outcome == "completed", saved.Phase)
		count := 0
		for _, s := range h.view().Signals {
			if s.Receipt != "" {
				require.Equal(t, map[bool]string{true: "merged", false: "ready"}[auto], s.Name)
				count++
			}
		}
		require.Equal(t, want, count)
		require.Equal(t, original, h.id)
		require.Equal(t, 1, q.lead.sends)
		if auto && want == 1 {
			require.Equal(t, "success", h.view().State.Outcome)
		} else {
			require.Empty(t, h.view().State.Outcome)
		}
	}
	review := func(pass int, verdict domain.ReviewVerdict, id string) {
		t.Helper()
		h.now = h.now.Add(59 * time.Second)
		observe()
		delivery(0)
		require.Equal(t, pass-1, launcher.launches)
		h.now = h.now.Add(time.Second)
		observe()
		require.Equal(t, pass, launcher.launches)
		// A running review spans the next host tick without a new target.
		launcher.alive = true
		h.now = h.now.Add(2 * time.Second)
		advanceLive(h, host)
		inspection, err := h.InspectRun(h.ctx, root, nil)
		must(t, err)
		require.NotEmpty(t, inspection.Steps)
		last := inspection.Steps[len(inspection.Steps)-1]
		require.Equal(t, "ao.requestNativeReview", last.Name)
		require.Equal(t, "settled", last.Status)
		require.Empty(t, last.Target)
		runs, err := h.Store.ListReviewRunsBySession(h.ctx, root)
		must(t, err)
		require.Len(t, runs, pass)
		require.Equal(t, pass, launcher.launches)
		for _, r := range runs {
			if r.TargetSHA == pr.HeadSHA {
				require.Equal(t, domain.ReviewTriggerAuto, r.TriggerSource)
				_, err = host.Review.Submit(h.ctx, root, r.ID, verdict, "boundary check", id)
				must(t, err)
				launcher.alive = false
				return
			}
		}
		t.Fatal("no review on current head")
	}
	review(1, domain.VerdictChangesRequested, "101")
	reports = []domain.PullRequestReview{{ID: "101", TargetSHA: "A", State: domain.ReviewChangesRequest, SubmittedAt: h.now}}
	comments = []domain.PullRequestComment{{ID: "one", Body: "check the upper bound", AutoInjectReview: true}}
	pr.ReviewPartial = true
	observe()
	require.Empty(t, sink.targets)
	pr.ReviewPartial = false
	// Record publication before allowing a subsequent complete snapshot.
	pr.ReviewObservedAt = time.Time{}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, reports, nil, comments, ports.ReviewWriteReplace))
	advanceLive(h, host)
	require.Empty(t, sink.targets)
	h.now = h.now.Add(time.Second)
	comments = append(comments, domain.PullRequestComment{ID: "two", Body: "add a boundary test", AutoInjectReview: true})
	observe()
	observe()
	require.Equal(t, []domain.SessionID{root}, sink.targets)
	require.Contains(t, sink.inputs[0], "upper bound")
	require.Contains(t, sink.inputs[0], "boundary test")
	delivery(0)
	idle()
	stale := scm.RecordedObservation(pr, nil)
	pr.HeadSHA = "B"
	comments = nil
	review(2, domain.VerdictApproved, "102")
	require.Zero(t, provider.calls)
	// Delayed feedback from A cannot replace B, deliver another turn or
	// satisfy readiness while the new head's checks are outstanding.
	require.ErrorIs(t, host.capture(h.ctx, root, stale), domain.ErrTaskChanged)
	pr.CI = domain.CIPending
	q.sessions.current.KanbanColumn = domain.KanbanBuilding
	observe()
	delivery(0)
	require.Zero(t, provider.calls)
	pr.CI = domain.CIPassing
	q.sessions.current.KanbanColumn = domain.KanbanReady
	reports = append(reports, domain.PullRequestReview{ID: "102", TargetSHA: "B", State: domain.ReviewApproved, SubmittedAt: h.now})
	observe()
	observe()
	if auto {
		require.Equal(t, 1, provider.calls)
		delivery(0)
		pr.Merged, pr.Closed = true, true
		observe()
		for range 3 {
			advanceLive(h, host)
		}
		require.Equal(t, 1, calls)
		require.Equal(t, 1, provider.calls)
	} else {
		require.Zero(t, provider.calls)
	}
	delivery(1)
	require.Len(t, sink.inputs, 1)
	inspection, err := h.InspectRun(h.ctx, root, nil)
	must(t, err)
	require.Equal(t, 2, launcher.launches)
	if auto {
		verifyPilotSteps(t, inspection, pr.URL, "A", "B", "auto")
		return
	}
	verifyPilotSteps(t, inspection, pr.URL, "A", "B", "manual")
	comments = []domain.PullRequestComment{{ID: "three", Body: "late finding", AutoInjectReview: true}}
	observe()
	observe()
	delivery(1)
	require.Equal(t, []domain.SessionID{root, root}, sink.targets)
	require.Contains(t, sink.inputs[1], "late finding")
	require.Equal(t, 2, launcher.launches)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestImplementationPilotNoPR(t *testing.T) {
	h, s := previewRoot(t, true)
	lead, launcher := &leadReceiver{onInput: func() {}}, &nativeLauncher{}
	host := liveHost(h, s, &reactionSink{}, launcher)
	host.Sessions = lead
	advanceLive(h, host)
	first := h.id
	h.now = h.now.Add(2 * time.Minute)
	advanceLive(h, host)
	require.Empty(t, h.view().State.Outcome)
	runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
	advanceLive(h, host)
	require.Equal(t, first, h.id)
	require.Equal(t, "success", h.view().State.Outcome)
	require.Empty(t, h.view().Signals)
	require.Equal(t, 1, lead.calls)
	require.Zero(t, launcher.launches)
}

func TestImplementationPilotAllMerged(t *testing.T) {
	q := newLiveQueue(t, true, uninterrupted)
	h := q.h
	var calls int
	q.host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	prs := []domain.PRFacts{
		{URL: "https://github.com/a/b/pull/1", Number: 1, HeadSHA: "A", Closed: true, Merged: true},
		{URL: "https://github.com/a/b/pull/2", Number: 2, HeadSHA: "B", Closed: true},
	}
	check := func(want int) {
		t.Helper()
		q.sessions.current.PRs = prs
		for _, p := range prs {
			pr := domain.PullRequest{URL: p.URL, Number: p.Number, SessionID: h.id.Root, HeadSHA: p.HeadSHA, Closed: p.Closed, Merged: p.Merged, UpdatedAt: h.now}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
		}
		for range 3 {
			advanceLive(h, q.host)
		}
		count := 0
		for _, signal := range h.view().Signals {
			if signal.Receipt != "" {
				require.Equal(t, "merged", signal.Name)
				count++
			}
		}
		require.Equal(t, want, count)
		require.Equal(t, want, calls)
		if !prs[1].Merged {
			d, err := q.host.Merge.Runtime.Delivery(h.ctx, q.item)
			must(t, err)
			require.Equal(t, "closed_unmerged", d.Assignment.Reason)
		}
	}
	check(0)
	prs[1].Merged = true
	check(0)
	must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(q.item.ID), "completed", "", "", h.now))
	check(1)
	require.Equal(t, 1, q.lead.sends)
}

// One PR and a single primary. Check the command receipts separately from
// the review verdicts. A declined preflight may have a retired attempt.
func verifyPilotSteps(t *testing.T, run Inspection, url, a, b, mode string) {
	t.Helper()
	var sequence []string
	for _, step := range run.Steps {
		if step.Status == "retired" || step.Status == "superseded" {
			continue
		}
		if step.Status == "delivered" {
			sequence = append(sequence, "delivery/"+step.Name)
			continue
		}
		require.Equal(t, "settled", step.Status)
		require.Zero(t, len(step.Detail))
		// With a review in flight the host can reconcile its worker
		// without launching a pass. Only pinned launches count below.
		if step.Name == "ao.requestNativeReview" && step.Target == "" {
			continue
		}
		switch step.Name {
		case "ao.requestNativeReview", "ao.merge", "ao.sendFeedback":
			switch step.Target {
			case url + " " + a:
				sequence = append(sequence, step.Name+"/A")
			case url + " " + b:
				sequence = append(sequence, step.Name+"/B")
			default:
				t.Fatal("missing or mismatched PR target")
			}
		default:
			sequence = append(sequence, step.Name)
		}
	}
	expected := []string{"task.lead", "ao.requestNativeReview/A", "ao.sendFeedback/A", "ao.requestNativeReview/B"}
	if mode == "manual" {
		require.Equal(t, append(expected, "delivery/ready"), sequence)
	} else {
		require.Len(t, sequence, 7)
		require.Equal(t, append(expected, "ao.merge/B"), sequence[:5])
		require.ElementsMatch(t, append(expected, "ao.merge/B", "ao.requestCompletion", "delivery/merged"), sequence)
	}
}
