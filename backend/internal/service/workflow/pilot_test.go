package workflow

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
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

const (
	pilotCopy     = "team.same@1"
	pilotGate     = "team.check@1"
	mergeQuestion = "Allow merge of this head?"
)

// Go through the project catalogue, including draft revision checks. The
// second copy inserts one decision in the merge handler alone.
func publishPilotCopy(h *harness, ref string) {
	h.Helper()
	edit := func(op string, d flow.Definition) flow.Definition {
		v, err := h.Store.EditWorkflow(h.ctx, "project", op, implementation, d)
		must(h.T, err)
		require.Empty(h.T, v.Issues)
		return v.Definition
	}
	d := edit("copy", flow.Definition{Ref: ref})
	if ref == pilotGate {
		doc, err := flow.Import(d.Source)
		must(h.T, err)
		for _, raw := range doc.Fields["watch"].([]any) {
			handler := raw.(flow.Record)
			if handler["event"] == "ao.mergeEligible" {
				gate := flow.Record{"id": "permission", "human": mergeQuestion, "choices": []any{"approve"}, "with": flow.Record{"target": "$event"}}
				handler["steps"] = append([]any{gate}, handler["steps"].([]any)...)
			}
		}
		d.Source = doc.Canonical()
		d = edit("draft", d)
	}
	edit("preview", d)
	edit("publish", d)
}

func TestImplementationPilotReview(t *testing.T) {
	for _, auto := range []bool{false, true} {
		mode := map[bool]string{false: "manual", true: "auto"}[auto]
		t.Run(mode, func(t *testing.T) {
			baseline := pilotReview(t, auto, implementation)
			for _, ref := range []string{pilotCopy, pilotGate} {
				t.Run(ref, func(t *testing.T) {
					trace := pilotReview(t, auto, ref)
					require.Equal(t, baseline, trace)
				})
			}
		})
	}
}

func pilotReview(t *testing.T, auto bool, ref string) []string {
	h := fixture(t, implementation, false)
	if ref != implementation {
		publishPilotCopy(h, ref)
	}
	selected := ref
	if ref == implementation {
		selected = ""
	}
	q := launchQueueOn(h, auto, uninterrupted, selected, "", domain.ReviewerClaudeCode)
	root := q.item.LeadSessionID
	original := h.id
	must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(q.item.ID), "completed", "", "", h.now))
	runLiveTaskCommand(t, h, domain.TaskHold, "")
	h.restart()
	q.lead.Store = h.Store
	sink, launcher := &pilotSink{}, &nativeLauncher{}
	host := liveHost(h, q.sessions, sink, launcher, reviews.WithPublicationVerifier(func(_ context.Context, r domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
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
	require.Equal(t, "engine", owner.Executor)
	require.Equal(t, ref, owner.WorkflowRef)
	h.Reviewers = host.Review.TaskReviewerSettings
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
		if auto && ref == implementation && pass == 2 {
			recordInspection(t, "recheck", inspection)
		}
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
	if auto && ref == implementation {
		recordInspection(t, "published", inspectStable(h))
	}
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
	if auto && ref == implementation {
		recordInspection(t, "correcting", inspectStable(h))
	}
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
	if auto && ref == implementation {
		recordInspection(t, "native-checks", inspectStable(h))
	}
	if auto && ref == pilotGate {
		recordInspection(t, "checks", inspectStable(h))
	}
	pr.CI = domain.CIPassing
	if !auto {
		// With green CI but readiness still pending, the manual queue
		// trace looks exactly like a direct run. Ownership distinguishes it.
		observe()
		delivery(0)
		policy, err := h.Store.TaskAutoMerge(h.ctx, root)
		must(t, err)
		require.Equal(t, "queue", policy.Owner)
		view, err := h.InspectRun(h.ctx, root, nil)
		must(t, err)
		verifyPilotSteps(t, view, pr.URL, "A", "B", "direct")
		require.False(t, pilotDirectOwner(root, policy))
	}
	q.sessions.current.KanbanColumn = domain.KanbanReady
	reports = append(reports, domain.PullRequestReview{ID: "102", TargetSHA: "B", State: domain.ReviewApproved, SubmittedAt: h.now})
	observe()
	observe()
	if auto && ref == pilotGate {
		delivery(0)
		require.Zero(t, provider.calls)
		require.Zero(t, calls)
		recordInspection(t, "decision", inspectStable(h))
		choice := gateChoice(h, pr.URL+" B")
		bad := choice
		bad.Evidence = "different"
		_, err = h.InspectRun(h.ctx, root, &bad)
		require.ErrorIs(t, err, ErrStale)
		for range 2 {
			_, err = h.InspectRun(h.ctx, root, &choice)
			must(t, err)
			observe()
		}
	}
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
	require.Len(t, inspection.Reviews, 2)
	require.Len(t, inspection.PullRequests, 1)
	require.Equal(t, "B", inspection.PullRequests[0].Head)
	require.Empty(t, inspection.PullRequests[0].Checks)
	require.NotEqual(t, inspection.Reviews[0].Batch, inspection.Reviews[1].Batch)
	for _, r := range inspection.Reviews {
		require.Equal(t, "boundary check", r.Body)
		if r.Head == "A" {
			require.Equal(t, "superseded", r.Comparison)
			require.Equal(t, string(domain.VerdictChangesRequested), r.Verdict)
		} else {
			require.Equal(t, "B", r.Head)
			require.Equal(t, "matching", r.Comparison)
			require.Equal(t, string(domain.VerdictApproved), r.Verdict)
		}
	}
	consumed := 0
	for _, signal := range inspection.Signals {
		if signal.Consumed {
			consumed++
			require.False(t, signal.Offered)
			require.Equal(t, inspection.Contract, signal.Name)
			require.NotEmpty(t, signal.Location.Node)
		}
	}
	require.Equal(t, 1, consumed)
	require.Equal(t, !auto, inspection.Active)
	if auto && ref == pilotGate {
		recordInspection(t, "settled", inspection)
	} else if !auto && ref == implementation {
		recordInspection(t, "manual", inspection)
	}
	require.Equal(t, map[bool]string{true: "merged", false: "ready"}[auto], inspection.Contract)
	require.Equal(t, ref, inspection.WorkflowRef)
	require.Contains(t, inspection.Selection, "Native review")
	require.Contains(t, inspection.Selection, "Auto Review on · Auto Merge "+map[bool]string{true: "on", false: "off"}[auto])
	require.Contains(t, strings.Join(inspection.Selection, " "), "Primary reviewer · claude-code")
	require.Empty(t, inspection.Blockers)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	if auto {
		return verifyPilotSteps(t, inspection, pr.URL, "A", "B", "auto")
	}
	trace := verifyPilotSteps(t, inspection, pr.URL, "A", "B", "manual")
	comments = []domain.PullRequestComment{{ID: "three", Body: "late finding", AutoInjectReview: true}}
	observe()
	observe()
	delivery(1)
	require.Equal(t, []domain.SessionID{root, root}, sink.targets)
	require.Contains(t, sink.inputs[1], "late finding")
	if ref == implementation {
		recordInspection(t, "manual-followup", inspectStable(h))
	}
	require.Equal(t, 2, launcher.launches)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	return trace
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

func pilotDirectOwner(id domain.SessionID, policy domain.TaskAutoMerge) bool {
	return policy.TaskID == id && policy.Owner == "task"
}

// One PR and a single primary. Check the command receipts separately from
// the review verdicts. A declined preflight may have a retired attempt.
func verifyPilotSteps(t *testing.T, run Inspection, url, a, b, mode string) []string {
	t.Helper()
	var sequence []string
	for _, step := range run.Steps {
		accepted := step.Merge != nil && step.Merge.Response == "accepted"
		if !accepted && (step.Status == "retired" || step.Status == "superseded") {
			continue
		}
		if step.Status == "delivered" {
			sequence = append(sequence, "delivery/"+step.Name)
			continue
		}
		if step.Name == "ao.merge" {
			require.Contains(t, []string{"settled", "superseded"}, step.Status)
			require.True(t, accepted)
			require.True(t, step.Merge.Confirmed)
			require.Equal(t, "workflow", step.Merge.Attribution)
			require.Equal(t, "Merged automatically by this workflow.", step.Detail)
		} else {
			require.Equal(t, "settled", step.Status)
		}
		if step.Name != mergeQuestion && step.Name != "ao.merge" {
			require.Zero(t, len(step.Detail))
		}
		// With a review in flight the host can reconcile its worker
		// without launching a pass. Only pinned launches count below.
		if step.Name == "ao.requestNativeReview" && step.Target == "" {
			continue
		}
		switch step.Name {
		case mergeQuestion:
			require.True(t, step.Target == url+" "+b, "gate must target B")
			require.NotNil(t, step.Decision)
			require.Equal(t, "approve", step.Decision.Choice)
			sequence = append(sequence, "gate/B")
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
	if mode == "direct" {
		require.Equal(t, expected, sequence)
	} else if mode == "manual" {
		require.Equal(t, append(expected, "delivery/ready"), sequence)
	} else {
		if run.WorkflowRef == pilotGate {
			require.Len(t, sequence, 8)
			require.Equal(t, "gate/B", sequence[4])
			sequence = append(sequence[:4], sequence[5:]...)
		}
		require.Len(t, sequence, 7)
		require.Equal(t, append(expected, "ao.merge/B"), sequence[:5])
		require.ElementsMatch(t, append(expected, "ao.merge/B", "ao.requestCompletion", "delivery/merged"), sequence)
		// The completion request and lane consumption may race.
		slices.Sort(sequence[5:])
	}
	return sequence
}

// The same idle worker and claimed PR must reach the same native launcher
// through exactly one selector. Exercise project inheritance and a task
// override independently from the queue's saved primary.
func TestImplementationPilotDirectOwnership(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		for _, ref := range []string{"", implementation, pilotCopy} {
			t.Run(string(mode)+"/"+ref, func(t *testing.T) {
				h := fixture(t, implementation, false)
				cfg := domain.ProjectConfig{
					Reviewers:           []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}},
					AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}},
				}
				must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RegisteredAt: h.now, Config: cfg}))
				worker := domain.SessionRecord{
					ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: mode,
					AutoReviewEnabled: true, WorkflowRef: ref, Metadata: domain.SessionMetadata{WorkspacePath: h.dir},
					Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now,
				}
				primary := domain.ReviewerClaudeCode
				if mode == domain.SessionModeTUI {
					primary = domain.ReviewerCodex
					worker.ReviewerHarness = primary
				}
				if ref == pilotCopy {
					publishPilotCopy(h, ref)
				}
				var err error
				worker.WorkflowRef, worker.WorkflowLaunch, err = h.Store.ResolveRootWorkflow(h.ctx, "project", worker.Kind, "", flow.Selection{Ref: ref, Harness: "codex"})
				must(t, err)
				if ref == "" {
					require.Equal(t, domain.ImplementationWorkflow, worker.WorkflowRef)
				}
				rec, err := h.Store.CreateSession(h.ctx, worker)
				must(t, err)
				h.id.Root = rec.ID
				pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: rec.ID, HeadSHA: "A", UpdatedAt: h.now}
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
				must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "", false))
				launcher := &nativeLauncher{alive: true}
				sessions := &observedSessions{current: domain.Session{SessionRecord: rec, PRs: []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: "A"}}}}
				for i, elapsed := range []time.Duration{59 * time.Second, time.Second, 2 * time.Second} {
					h.now = h.now.Add(elapsed)
					if i == 2 {
						h.restart()
					}
					host := liveHost(h, sessions, &feedbackSink{}, launcher)
					h.Reviewers = host.Review.TaskReviewerSettings
					decision, err := host.Auto.EvaluateSession(h.ctx, rec.ID)
					must(t, err)
					require.Equal(t, "workflow_owned", decision.Reason)
					advanceLive(h, host)
					run, err := h.InspectRun(h.ctx, rec.ID, nil)
					must(t, err)
					require.Equal(t, worker.WorkflowRef, run.WorkflowRef)
					require.Contains(t, run.Selection, "Native review")
					require.Contains(t, run.Selection, "Primary reviewer · "+string(primary))
					require.Contains(t, run.Selection, "Additional reviewer · codex")
					for _, step := range run.Steps {
						require.NotEqual(t, "task.lead", step.Name)
					}
					if i == 0 {
						require.Zero(t, launcher.launches)
						continue
					}
					require.Equal(t, 2, launcher.launches)
					runs, err := h.Store.ListReviewRunsBySession(h.ctx, rec.ID)
					must(t, err)
					// The primary draft and supporting report share one synthesis parent.
					require.Len(t, runs, 3)
					var reports []domain.ReviewerHarness
					var parent string
					for _, run := range runs {
						require.Equal(t, "A", run.TargetSHA)
						require.Equal(t, domain.ReviewTriggerAuto, run.TriggerSource)
						if run.ParentRunID == "" {
							require.Equal(t, primary, run.Harness)
							parent = run.ID
						} else {
							reports = append(reports, run.Harness)
						}
					}
					require.NotEmpty(t, parent)
					require.ElementsMatch(t, []domain.ReviewerHarness{primary, domain.ReviewerCodex}, reports)
					for _, run := range runs {
						if run.ID != parent {
							require.Equal(t, parent, run.ParentRunID)
						}
					}
				}
			})
		}
	}
}

func TestImplementationDirectDefaultPolicy(t *testing.T) {
	for _, review := range []bool{false, true} {
		for _, merge := range []bool{false, true} {
			t.Run(fmt.Sprintf("review=%t/merge=%t", review, merge), func(t *testing.T) {
				h, sessions := previewRoot(t, false)
				id := h.id.Root
				rec, err := h.Store.MutateSessionRecord(h.ctx, id, func(rec *domain.SessionRecord) (bool, error) {
					rec.AutoReviewEnabled = review
					rec.ReviewerHarness = domain.ReviewerClaudeCode
					rec.Metadata.WorkspacePath = h.dir
					return true, nil
				})
				must(t, err)
				sessions.current.SessionRecord = rec
				if merge {
					_, err = h.Store.SetTaskAutoMerge(h.ctx, id, true, 0)
					must(t, err)
				}
				h.now = h.now.Add(2 * time.Minute)
				pr := readyPR(h, sessions, 1, "A")
				launcher, provider := &nativeLauncher{}, &mergeProvider{}
				host := liveHost(h, sessions, &reactionSink{}, launcher, reviews.WithPublicationVerifier(func(context.Context, domain.ReviewRun, string, ports.SCMReviewPublicationVerifier) error { return nil }))
				host.Merge.Runtime.Merger = provider
				must(t, host.Auto.Sweep(h.ctx))
				must(t, host.Merge.Reconcile(h.ctx))
				require.Zero(t, launcher.launches)
				require.Empty(t, provider.calls)
				advanceLive(h, host)
				owner, err := h.Store.WorkflowOwner(h.ctx, id)
				must(t, err)
				require.Equal(t, "engine", owner.Executor)
				require.Equal(t, implementation, owner.WorkflowRef)
				require.NotEmpty(t, owner.RunID)
				if review {
					require.Empty(t, provider.calls)
					runs, err := h.Store.ListReviewRunsBySession(h.ctx, id)
					must(t, err)
					require.Len(t, runs, 1)
					require.True(t, strings.HasPrefix(runs[0].BatchID, "native-"))
					_, err = host.Review.Submit(h.ctx, id, runs[0].ID, domain.VerdictApproved, "approved", "102")
					must(t, err)
					pr.ReviewObservedAt = h.now
					must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, []domain.PullRequestReview{{ID: "102", TargetSHA: "A", State: domain.ReviewApproved, SubmittedAt: h.now}}, nil, nil, ports.ReviewWriteReplace))
				}
				for range 2 {
					advanceLive(h, host)
				}
				require.Equal(t, map[bool]int{true: 1}[review], launcher.launches)
				require.Equal(t, map[bool]int{true: 1}[merge], len(provider.calls))
				if merge {
					require.Equal(t, []string{"A"}, provider.calls)
				}
			})
		}
	}
}
