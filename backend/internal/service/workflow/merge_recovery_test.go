package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

type mergeProvider struct {
	calls  []string
	fail   error
	cancel context.CancelFunc
}

func (p *mergeProvider) Merge(ctx context.Context, req prsvc.MergeRequest) (prsvc.MergeResult, error) {
	if !req.RequireStackCheck || req.ExpectedHeadSHA == "" || req.BeforeMerge == nil {
		panic("missing guard")
	}
	if err := req.BeforeMerge(ctx); err != nil {
		return prsvc.MergeResult{}, err
	}
	p.calls = append(p.calls, req.ExpectedHeadSHA)
	if p.cancel != nil {
		p.cancel()
	}
	return prsvc.MergeResult{}, p.fail
}

func readyPR(h *harness, s *observedSessions, number int, head string) domain.PullRequest {
	pr := domain.PullRequest{SessionID: h.id.Root, Number: number, URL: fmt.Sprintf("https://github.com/a/b/pull/%d", number), HeadSHA: head, BaseSHA: "base", TargetBranch: "main", UpdatedAt: h.now, ObservedAt: h.now, CI: domain.CIPassing, Mergeability: domain.MergeMergeable}
	s.current.KanbanColumn = domain.KanbanReady
	s.current.StatusReadiness = "ready"
	s.current.PRs = []domain.PRFacts{{Number: number, URL: pr.URL, HeadSHA: head, TargetBranch: "main", CI: pr.CI, Mergeability: pr.Mergeability}}
	saveMergePR(h, pr)
	return pr
}

func saveMergePR(h *harness, pr domain.PullRequest) {
	must(h.T, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
}

func confirmMerge(h *harness, host *Host, s *observedSessions, pr domain.PullRequest) {
	pr.Merged, pr.Closed = true, true
	s.current.PRs[0].Merged, s.current.PRs[0].Closed = true, true
	saveMergePR(h, pr)
	must(h.T, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(pr, nil)))
}

func TestImplementationMergeSameBranchRecovery(t *testing.T) {
	h, direct := previewRoot(t, false)
	_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	first := readyPR(h, direct, 1, "A")
	directID := h.id
	caller, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{Kind: domain.KindWorker, ProjectID: "project", Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = caller.ID
	q := launchQueueOn(h, true, uninterrupted, implementation, domain.TaskImplementation, domain.ReviewerClaudeCode)
	must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(q.item.ID), "completed", "", "", h.now))
	h.now = h.now.Add(2 * time.Minute)
	second := readyPR(h, q.sessions, 2, "B")
	launcher := &nativeLauncher{}
	q.host = liveHost(h, q.sessions, &reactionSink{}, launcher, reviews.WithPublicationVerifier(func(context.Context, domain.ReviewRun, string, ports.SCMReviewPublicationVerifier) error { return nil }))
	advanceLive(h, q.host)
	reviewsOnHead, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if len(reviewsOnHead) != 1 || reviewsOnHead[0].TargetSHA != "B" {
		t.Fatal("missing initial review", reviewsOnHead)
	}
	_, err = q.host.Review.Submit(h.ctx, h.id.Root, reviewsOnHead[0].ID, domain.VerdictApproved, "approved", "102")
	must(t, err)
	second.ReviewObservedAt = h.now
	must(t, h.Store.WriteSCMObservation(h.ctx, second, nil, []domain.PullRequestReview{{ID: "102", TargetSHA: "B", State: domain.ReviewApproved, SubmittedAt: h.now}}, nil, nil, ports.ReviewWriteReplace))
	queueID := h.id
	p := &mergeProvider{}
	host := liveHost(h, direct, &reactionSink{}, &nativeLauncher{})
	host.Merge.Runtime.Merger = p
	q.host.Merge.Runtime.Merger = p
	h.id = directID
	advanceLive(h, host)
	directID = h.id
	h.id = queueID
	p.fail = fmt.Errorf("%w: private provider detail", prsvc.ErrPRNotMergeable)
	advanceLive(h, q.host)
	if !reflect.DeepEqual(p.calls, []string{"A", "B"}) {
		t.Fatal(p.calls)
	}
	if len(h.view().Commands) != 0 {
		t.Fatal("definite refusal still in flight", h.view().Commands[0].Status)
	}
	h.id = directID
	confirmMerge(h, host, direct, first)
	var completed int
	host.Sessions = completionReceiver{calls: &completed, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	for range 3 {
		advanceLive(h, host)
	}
	if completed != 1 || h.view().State.Outcome != "success" {
		t.Fatal("direct settlement", completed)
	}
	h.id = queueID
	p.fail = nil
	h.now = h.now.Add(time.Minute)
	advanceLive(h, q.host) // unchanged cached green
	second.Mergeability = domain.MergeUnknown
	second.ObservedAt = h.now
	saveMergePR(h, second)
	advanceLive(h, q.host)
	if len(p.calls) != 2 {
		t.Fatal("stale retry", p.calls)
	}
	h.now = h.now.Add(time.Minute)
	second.Mergeability = domain.MergeMergeable
	second.BaseSHA = "advanced"
	second.ObservedAt = h.now
	saveMergePR(h, second)
	advanceLive(h, q.host)
	if !reflect.DeepEqual(p.calls, []string{"A", "B", "B"}) {
		t.Fatal("no recovery", p.calls, h.view().State.Failures)
	}
	confirmMerge(h, q.host, q.sessions, second)
	q.host.Sessions = completionReceiver{calls: &completed, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	for range 4 {
		advanceLive(h, q.host)
	}
	receipts := 0
	for _, s := range h.view().Signals {
		if s.Receipt != "" {
			receipts++
		}
	}
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	if len(p.calls) != 3 || completed != 2 || receipts != 1 || len(runs) != 1 || launcher.launches != 1 || q.lead.sends != 1 || h.view().State.Outcome != "success" {
		t.Fatal(p.calls, completed, receipts, len(runs), q.lead.sends, h.view().State.Outcome)
	}
}

func TestImplementationMergeIntervention(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail error
		want int
	}{
		{"head", ports.ErrSCMHeadChanged, 3},
		{"policy", prsvc.ErrPRNotMergeable, 3},
		{"access", ports.ErrSCMForbidden, 1},
		{"archive", ports.ErrSCMForbidden, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, s := previewRoot(t, false)
			_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
			must(t, err)
			pr := readyPR(h, s, 1, "A")
			p := &mergeProvider{fail: fmt.Errorf("%w: sensitive", tc.fail)}
			host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
			host.Merge.Runtime.Merger = p
			advanceLive(h, host)
			for range 5 {
				before := len(p.calls)
				h.now = h.now.Add(time.Second)
				pr.ObservedAt = h.now
				saveMergePR(h, pr)
				advanceLive(h, host)
				if len(p.calls) != before {
					t.Fatal("ignored backoff")
				}
				h.now = h.now.Add(time.Minute)
				advanceLive(h, host)
			}
			v, err := h.InspectRun(h.ctx, h.id.Root, nil)
			must(t, err)
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			if len(p.calls) != tc.want || task.WaitReason != flow.MergeIntervention || !strings.Contains(task.NextAction, "access") || len(v.Blockers) == 0 || strings.Contains(fmt.Sprint(v), "sensitive") {
				t.Fatal(p.calls, v.Blockers, task.WaitReason, task.NextAction)
			}
			if len(h.view().Commands) != 0 {
				t.Fatal("provider still reserved")
			}
			if tc.name == "archive" {
				// The last wait still records refusal until the next host tick.
				runLiveTaskCommand(t, h, domain.TaskStopAndArchive, "")
				archived := taskSummary(h)
				require.Equal(t, task.Epoch, archived.Epoch)
				require.Equal(t, domain.TaskArchived, archived.Lifecycle)
				require.Equal(t, "Task archived", archived.WaitReason)
				require.Empty(t, archived.NextAction)
				return
			}
			want := flow.MergeRefused
			if tc.name == "access" {
				want = flow.MergeDenied
			}
			if step := mergeStep(t, h); step.Merge.Response != want || step.Merge.Confirmed || step.Merge.Attribution != "" {
				t.Fatal("incorrect refusal evidence", step.Merge)
			}
			// Independent confirmation still settles a manually resolved refusal.
			confirmMerge(h, host, s, pr)
			var completed int
			host.Sessions = completionReceiver{calls: &completed, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			for range 3 {
				advanceLive(h, host)
			}
			if completed != 1 || h.view().State.Outcome != "success" || len(p.calls) != tc.want {
				t.Fatal("manual resolution failed", completed, p.calls)
			}
			if step := mergeStep(t, h); step.Merge.Response != want || !step.Merge.Confirmed || step.Merge.Attribution != "external" {
				t.Fatal("incorrect manual merge attribution", step.Merge)
			}
		})
	}
}

func TestImplementationUncertainMerge(t *testing.T) {
	for _, scenario := range []string{"lost", "timeout", "cancelled", "crash", "legacy", "wrong head", "closed"} {
		t.Run(scenario, func(t *testing.T) {
			q := newLiveQueue(t, true, uninterrupted)
			h := q.h
			must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(q.item.ID), "completed", "", "", h.now))
			pr := readyPR(h, q.sessions, 1, "A")
			p := &mergeProvider{fail: errors.New("sensitive lost response")}
			reason := "Merge response unconfirmed"
			if scenario == "timeout" {
				p.fail = context.DeadlineExceeded
				reason = "Merge response timed out"
			}
			if scenario == "cancelled" {
				p.fail = context.Canceled
				reason = "Merge interrupted"
			}
			q.host.Merge.Runtime.Merger = p
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := q.host.receiver(h.ctx, owner)
			must(t, err)
			o, err := a.Candidates(h.ctx, h.view(), "ready")
			must(t, err)
			o.RefreshQueue = &QueueBinding{Generation: q.generation, ItemRevision: q.item.Revision}
			h.observe(o)
			must(t, h.Sweep(h.ctx, nil))
			claim := h.claim("ao.merge")
			switch scenario {
			case "crash":
				if r := a.Execute(h.ctx, claim); !r.Unknown {
					t.Fatal(r)
				}
				// The process exits after the write, before committing any receipt.
				reason = "Original merge response unavailable"
			case "legacy":
				if r := a.Execute(h.ctx, claim); !r.Unknown {
					t.Fatal(r)
				}
				reason = "Original merge response unavailable"
				cmd := h.view().Commands[0]
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(db *gen.Queries) error {
					return settle(h.ctx, db, cmd, "inspection", "", flow.Response{Key: cmd.EffectKey, Received: h.now.UnixMilli()})
				}))
			default:
				ctx := h.ctx
				if scenario == "cancelled" {
					ctx, p.cancel = context.WithCancel(ctx)
					defer p.cancel()
				}
				must(t, h.perform(ctx, claim, a))
			}
			if len(p.calls) != 1 {
				t.Fatal(p.calls)
			}
			original := h.now
			h.restart()
			host := liveHost(h, q.sessions, &reactionSink{}, &nativeLauncher{})
			host.Merge.Runtime.Merger = p
			h.now = h.now.Add(lease + time.Second)
			if scenario == "crash" {
				if expired := mergeStep(t, h); expired.Merge.Response != flow.MergeUnknown {
					t.Fatal("expired lease still shown in progress", expired.Merge)
				}
			}
			advanceLive(h, host)
			view, err := h.InspectRun(h.ctx, h.id.Root, nil)
			must(t, err)
			step := view.Steps[len(view.Steps)-1]
			if step.Status != "inspection" || step.Control != "recheck" || step.MergeOutcome != "unknown" || step.Key != claim.Effect.Key || step.Target != pr.URL+" A" || !strings.Contains(step.Detail, reason) || strings.Contains(step.Detail, "sensitive") || len(view.Blockers) == 0 {
				t.Fatal(step, view.Blockers)
			}
			host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store})
			svc := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: host.Merge.Runtime})
			inspection, err := svc.Inspect(h.ctx, q.item.ID, h.id.Root)
			must(t, err)
			if !strings.Contains(inspection.Item.Error, "Recheck receipt") {
				t.Fatal("missing queue guidance", inspection.Item.Error)
			}
			cmd := h.view().Commands[0]
			for range 3 {
				h.now = h.now.Add(time.Hour)
				advanceLive(h, host)
			}
			if !reflect.DeepEqual(cmd, h.view().Commands[0]) || bytes.Contains(cmd.Receipt, []byte("sensitive")) {
				t.Fatal("unknown receipt rewritten or unsafe")
			}
			input := GateInput{Operation: "recheck", Run: view.Run, Revision: step.Revision, Key: step.Key, Evidence: step.Evidence, RequestID: "check"}
			for range 2 {
				_, err = h.InspectRun(h.ctx, h.id.Root, &input)
				must(t, err)
				advanceLive(h, host)
			}
			after := h.view().Commands[0]
			var receipt flow.Response
			must(t, decode(after.Receipt, &receipt))
			if after.Status != "inspection" || after.Generation != cmd.Generation+2 || receipt.Merge == nil || !strings.Contains(receipt.Merge.Reason, reason) ||
				scenario != "legacy" && scenario != "crash" && receipt.Merge.At != original.UnixMilli() {
				t.Fatal("lost evidence", after.Status, receipt)
			}
			input.RequestID = "stale"
			if _, err = h.InspectRun(h.ctx, h.id.Root, &input); !errors.Is(err, ErrStale) {
				t.Fatal(err)
			}
			other := pr
			other.URL, other.Number, other.Merged = pr.URL+"0", 10, true
			saveMergePR(h, other)
			if scenario == "wrong head" || scenario == "closed" {
				if scenario == "wrong head" {
					pr.HeadSHA, pr.Merged = "B", true
				} else {
					pr.Closed = true
				}
				saveMergePR(h, pr)
				advanceLive(h, host)
				item, _, err := h.Store.GetWorkQueueItem(h.ctx, q.item.ID)
				must(t, err)
				if len(p.calls) != 1 || item.State != "in_progress" || len(h.view().Commands) != 1 {
					t.Fatal("false settlement", p.calls, item.State)
				}
				return
			}
			advanceLive(h, host)
			if len(h.view().Commands) != 1 {
				t.Fatal("other target accepted")
			}
			confirmMerge(h, host, q.sessions, pr)
			var completed int
			host.Sessions = completionReceiver{calls: &completed, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			for range 5 {
				advanceLive(h, host)
			}
			receipts := 0
			for _, sig := range h.view().Signals {
				if sig.Receipt != "" {
					receipts++
				}
			}
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
			resolved, err := h.InspectRun(h.ctx, h.id.Root, nil)
			must(t, err)
			var detail string
			for _, step := range resolved.Steps {
				if step.Name == "ao.merge" && step.Revision == input.Revision {
					detail = step.Detail
				}
			}
			if step := mergeStep(t, h); !step.Merge.Recovered || !step.Merge.Confirmed || step.Merge.Attribution != "unknown" || step.Merge.Response != flow.MergeUnknown {
				t.Fatal("incorrect recovery attribution", step.Merge)
			}
			if !strings.Contains(detail, reason) || !strings.Contains(detail, "Merge confirmed on the original head") {
				t.Fatal("missing merge recovery detail", detail)
			}
			if len(p.calls) != 1 || receipts != 1 || completed != 1 || h.view().State.Outcome != "success" {
				t.Fatal("unsettled", p.calls, receipts, completed, h.view().State.Failures)
			}
		})
	}
}

// Exercise the real action service when polling returns unchanged data.
// A probe cannot submit a write, and a positive probe cannot skip preflight.
type mergeSCM struct {
	ports.SCMStacker
	pr            domain.PullRequest
	reads, writes int
	onMerge       func()
}

func (s *mergeSCM) PullRequestStack(context.Context, ports.SCMPRRef) (ports.SCMStack, bool, error) {
	return ports.SCMStack{}, false, nil
}
func (s *mergeSCM) FetchReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	return ports.SCMReviewObservation{}, nil
}
func (s *mergeSCM) FetchPullRequests(context.Context, []ports.SCMPRRef) ([]ports.SCMObservation, error) {
	s.reads++
	p := s.pr
	return []ports.SCMObservation{{Fetched: true, PR: ports.SCMPRObservation{URL: p.URL, Number: p.Number, HeadSHA: p.HeadSHA, TargetBranch: p.TargetBranch}, CI: ports.SCMCIObservation{HeadSHA: p.HeadSHA, Summary: string(p.CI)}, Mergeability: ports.SCMMergeabilityObservation{State: string(p.Mergeability)}}}, nil
}
func (s *mergeSCM) MergePullRequest(_ context.Context, r ports.SCMMergeRequest) (ports.SCMMergeResult, error) {
	s.writes++
	if r.ExpectedHeadSHA != s.pr.HeadSHA || r.PR.URL != s.pr.URL {
		panic("unfenced merge")
	}
	if s.onMerge != nil {
		s.onMerge()
	} else if s.writes == 1 {
		return ports.SCMMergeResult{}, ports.ErrSCMNotMergeable
	}
	return ports.SCMMergeResult{MergeCommitSHA: "merged"}, nil
}

func TestImplementationMergeDelayedPollDuringWrite(t *testing.T) {
	h, sessions := previewRoot(t, false)
	_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	host := liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
	advanceLive(h, host)
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	stale := readyPR(h, sessions, 1, strings.Repeat("a", 40))
	stale.Repo = "a/b"
	saveMergePR(h, stale)
	provider := &mergeSCM{pr: stale}
	host.Merge.Runtime.Merger = prsvc.NewActionService(prsvc.ActionDeps{
		Store: h.Store, MergeWriter: h.Store, Lifecycle: host.Lifecycle,
		Reader: provider, Stacker: provider, Merger: provider,
	})
	h.candidates(a, "eligible-A")
	require.Len(t, h.view().Commands, 1)

	current := readyPR(h, sessions, 1, strings.Repeat("b", 40))
	current.Repo = stale.Repo
	saveMergePR(h, current)
	provider.pr = current
	must(t, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(current, nil)))
	provider.onMerge = func() {
		// The final guard already checked B. An earlier open poll for A
		// commits before the provider returns its successful merge of B.
		saveMergePR(h, stale)
		row, found, err := h.Store.GetPR(h.ctx, current.URL)
		must(t, err)
		require.True(t, found)
		require.False(t, row.Merged)
		require.Equal(t, stale.HeadSHA, row.HeadSHA)
	}
	advanceLive(h, host)
	require.Equal(t, 1, provider.writes)
	row, found, err := h.Store.GetPR(h.ctx, current.URL)
	must(t, err)
	require.True(t, found)
	require.True(t, row.Merged)
	require.Equal(t, current.HeadSHA, row.HeadSHA)
	require.Equal(t, "merged", row.MergeCommitSHA)
	require.Equal(t, "closed/"+current.HeadSHA, h.view().State.Subjects["pr/"+current.URL].Identity)

	full, scoped := mergeInspections(t, h)
	var evidence []*MergeEvidence
	var targets []string
	for _, step := range full.Steps {
		if step.Name == "ao.merge" {
			require.NotNil(t, step.Merge)
			targets = append(targets, step.Target)
			evidence = append(evidence, step.Merge)
		}
	}
	require.Equal(t, []string{stale.URL + " " + stale.HeadSHA, current.URL + " " + current.HeadSHA}, targets)
	require.Equal(t, flow.MergeUnsent, evidence[0].Response)
	require.False(t, evidence[0].Confirmed)
	require.Equal(t, flow.MergeAccepted, evidence[1].Response)
	require.True(t, evidence[1].Confirmed)
	require.Equal(t, "workflow", evidence[1].Attribution)
	var safe []*MergeEvidence
	for _, step := range scoped.Steps {
		if step.Merge != nil {
			safe = append(safe, step.Merge)
		}
	}
	require.Equal(t, evidence, safe)

	// Refresh the session view from the persisted result, without a repair poll.
	sessions.current.PRs[0].HeadSHA, sessions.current.PRs[0].Merged = row.HeadSHA, row.Merged
	var completed int
	host.Sessions = completionReceiver{calls: &completed, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	for range 3 {
		advanceLive(h, host)
	}
	require.Equal(t, "success", h.view().State.Outcome)
	require.Equal(t, 1, completed)
	require.Equal(t, 1, provider.writes)
}

func TestImplementationMergeFreshProbe(t *testing.T) {
	h, s := previewRoot(t, false)
	_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	pr := readyPR(h, s, 1, strings.Repeat("a", 40))
	pr.Repo = "a/b"
	saveMergePR(h, pr)
	scm := &mergeSCM{pr: pr}
	run := func() *Host {
		host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
		host.Merge.Runtime.Merger = prsvc.NewActionService(prsvc.ActionDeps{Store: h.Store, Reader: scm, Stacker: scm, Merger: scm})
		return host
	}
	host := run()
	advanceLive(h, host)
	if scm.writes != 1 {
		t.Fatal("first admission", scm.reads, scm.writes)
	}
	h.now = h.now.Add(time.Minute)
	scm.pr.CI = domain.CIPending
	advanceLive(h, host)
	h.restart()
	host = run()
	for range 3 {
		advanceLive(h, host)
	}
	if scm.reads != 2 || scm.writes != 1 {
		t.Fatal("unbounded preflight", scm.reads, scm.writes)
	}
	scm.pr.CI = domain.CIPassing
	h.now = h.now.Add(time.Minute)
	// Hold dispatch while continuing to collect eligibility, as when
	// another obligation prevents claiming a guarded command.
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	for tick := range 4 {
		h.candidates(a, fmt.Sprintf("deferred-%d", tick))
		h.now = h.now.Add(2 * time.Second)
	}
	if scm.reads != 3 || scm.writes != 1 {
		t.Fatal("repeated successful probe", scm.reads, scm.writes)
	}
	h.restart()
	host = run()
	// Count preflight at submission so a later verification read cannot
	// mask a skipped guard on the retry.
	var readsAtRetry int
	scm.onMerge = func() { readsAtRetry = scm.reads }
	for range 3 {
		advanceLive(h, host)
	}
	require.Equal(t, 2, scm.writes)
	require.Equal(t, 4, readsAtRetry, "retry must repeat preflight after the successful probe")
	require.Equal(t, readsAtRetry+1, scm.reads, "the merge journal verifies the provider result once")
	require.Empty(t, h.view().State.Outcome, "submission alone cannot settle the workflow")
	events, err := h.Store.AOMergeEvents(h.ctx, "github.com/a/b", 0, 1)
	must(t, err)
	require.Empty(t, events, "the provider still reports the PR open")
}

type mergeTransport struct {
	puts int
	fail error
}

func (m *mergeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPut {
		panic("unexpected merge request")
	}
	m.puts++
	if m.fail != nil {
		return nil, m.fail
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"merged":true,"sha":"merged"}`))}, nil
}

func TestImplementationMergeTokenFailure(t *testing.T) {
	for _, transportFailure := range []bool{false, true} {
		t.Run(fmt.Sprintf("transport=%t", transportFailure), func(t *testing.T) {
			h, s := previewRoot(t, false)
			_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
			must(t, err)
			pr := readyPR(h, s, 1, strings.Repeat("a", 40))
			pr.Repo = "a/b"
			saveMergePR(h, pr)
			reader := &mergeSCM{pr: pr}
			transport := &mergeTransport{}
			host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
			bind := func(token string) {
				provider, err := github.NewProvider(github.ProviderOptions{HTTPClient: &http.Client{Transport: transport}, Token: github.StaticTokenSource(token), SkipTokenPreflight: true})
				must(t, err)
				host.Merge.Runtime.Merger = prsvc.NewActionService(prsvc.ActionDeps{Store: h.Store, Reader: reader, Stacker: reader, Merger: provider})
			}
			if transportFailure {
				// The same error after handing off to HTTP cannot establish non-submission.
				transport.fail = github.ErrAuthFailed
				bind("test")
			} else {
				bind("")
			}
			advanceLive(h, host)
			v := h.view()
			if transportFailure {
				if transport.puts != 1 || len(v.Commands) != 1 || v.Commands[0].Status != "inspection" {
					t.Fatal("lost response", transport.puts, len(v.Commands))
				}
			} else {
				if transport.puts != 0 || reader.reads != 1 || len(v.Commands) != 0 || len(v.State.Replies) != 1 {
					t.Fatal("unsent merge still in flight", transport.puts, reader.reads, len(v.Commands))
				}
				for _, reply := range v.State.Replies {
					if reply.Merge == nil || reply.Merge.Outcome != flow.MergeUnsent {
						t.Fatal(reply)
					}
				}
			}
			transport.fail = nil
			bind("test")
			h.now = h.now.Add(time.Minute)
			for range 3 {
				advanceLive(h, host)
			}
			if transport.puts != 1 {
				t.Fatal("unexpected PUT count", transport.puts)
			}
		})
	}
}

func TestImplementationMergeCancellationDuringReceipt(t *testing.T) {
	h, s := previewRoot(t, false)
	_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	advanceLive(h, host)
	readyPR(h, s, 1, "A")
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	h.candidates(a, "ready")
	claim := h.claim("ao.merge")
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	writing := make(chan struct{})
	go func() {
		select {
		case <-writing:
			cancel()
		case <-ctx.Done():
		}
	}()
	adapter := fake{execute: func(c Claim) Result {
		r := mergeResult(c, ports.ErrSCMNotMergeable)
		// The confirmation hook runs inside the acquired SQLite transaction,
		// after the provider returned and before the receipt is written.
		r.confirm = func(writer context.Context, _ *gen.Queries) (bool, error) {
			close(writing)
			<-ctx.Done()
			if _, bounded := writer.Deadline(); !bounded {
				return false, errors.New("unbounded receipt commit")
			}
			return true, writer.Err()
		}
		return r
	}}
	must(t, h.perform(ctx, claim, adapter))
	h.restart()
	v := h.view()
	reply := v.State.Replies[claim.Effect.Key]
	if len(v.Commands) != 0 || reply.Merge == nil || reply.Merge.Outcome != flow.MergeRefused || !reply.Retryable {
		t.Fatal("refusal lost at shutdown", reply)
	}
}
