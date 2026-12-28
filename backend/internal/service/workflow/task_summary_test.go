package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func taskSummary(h *harness) domain.TaskWorkflow {
	h.Helper()
	task, found, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	require.NoError(h.T, err)
	require.True(h.T, found)
	require.Equal(h.T, h.id.Root, task.TaskID)
	require.Equal(h.T, h.id.ID, task.WorkflowRun)
	return task
}

// Control just the latest journal entry to exercise order independently of
// the compiler's handler traversal. No workflow execution follows this entry.
func recordSummaryWaits(h *harness, revision int64, reasons ...string) {
	h.Helper()
	waits := make([]flow.Transition, len(reasons))
	for i, reason := range reasons {
		waits[i] = flow.Transition{Reason: reason, Path: "$/private/node"}
	}
	raw, err := json.Marshal(waits)
	must(h.T, err)
	must(h.T, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		return q.RecordWorkflowStep(h.ctx, gen.RecordWorkflowStepParams{RunID: h.id.ID, Revision: revision, Source: fmt.Sprint(revision), Waits: string(raw), Transitions: "[]", Evidence: []byte{}})
	}))
}

func TestQueuedTaskSummary(t *testing.T) {
	f := newLiveQueue(t, true, uninterrupted)
	h := f.h
	require.Empty(t, h.view().Commands)
	require.Equal(t, h.id.Root, f.item.LeadSessionID)
	rev := h.view().Revision
	mixed := []string{"already_approved", "not_idle", "disabled", "awaiting ao.taskCompleted", "unknown_rule", "private host error"}
	for range 2 {
		rev++
		recordSummaryWaits(h, rev, mixed...)
		task := taskSummary(h)
		require.Equal(t, "Task open", task.WaitReason)
		require.Equal(t, "No pull request has been recorded.", task.NextAction)
		slices.Reverse(mixed)
	}
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityActive
		return true, nil
	})
	must(t, err)
	_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	require.Equal(t, "Task open", taskSummary(h).WaitReason, "a busy lead alone does not prove a review is waiting")
	readyPR(h, f.sessions, 1, "revision")
	require.Equal(t, "Task open", taskSummary(h).WaitReason, "an open PR alone does not prove a review is waiting")
	require.Empty(t, taskSummary(h).NextAction)
	rev++
	recordSummaryWaits(h, rev, "member_active", "already_approved", "disabled")
	for _, state := range []domain.ActivityState{domain.ActivityBlocked, domain.ActivityActive, domain.ActivityIdle} {
		_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) { r.Activity.State = state; return true, nil })
		must(t, err)
		task := taskSummary(h)
		require.Equal(t, domain.TaskOpen, task.Lifecycle)
		require.Empty(t, task.NextAction)
		if state == domain.ActivityActive {
			require.Equal(t, "Waiting for the agent to finish", task.WaitReason)
		} else {
			require.Equal(t, "Task open", task.WaitReason)
		}
	}
	for _, waits := range [][]string{{"disabled", flow.MergeIntervention}, {flow.MergeIntervention, "already_approved"}, {"stale_input", "disabled"}, {"unexpected $/path"}, nil} {
		rev++
		recordSummaryWaits(h, rev, waits...)
		task := taskSummary(h)
		switch {
		case slices.Contains(waits, flow.MergeIntervention):
			require.Equal(t, flow.MergeIntervention, task.WaitReason)
			require.Equal(t, flow.MergeInterventionAction, task.NextAction)
		case slices.Contains(waits, "stale_input"):
			require.Equal(t, "Waiting for updated evidence", task.WaitReason)
		default:
			require.Equal(t, "Task open", task.WaitReason)
			require.Empty(t, task.NextAction)
		}
	}
}

func TestTaskSummaryDecisionAndSafety(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprint(reverse), func(t *testing.T) {
			h, host, pr := livePRGate(t, "opened")
			saveMergePR(h, pr)
			advanceLive(h, host)
			choice := gateChoice(h, pr.URL+" A")
			rev := h.view().Revision
			recordSummaryWaits(h, rev+1, "disabled", "awaiting_response")
			add := func(name, status string, delta int64) {
				req, err := encode(flow.Effect{Key: name, Name: name, Path: "$/private"})
				must(t, err)
				if reverse {
					delta = -delta
				}
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
					return q.ReserveWorkflowCommand(h.ctx, gen.ReserveWorkflowCommandParams{RunID: h.id.ID, Revision: rev + delta, Path: "$/private", EffectKey: name, Request: req, RequestHash: hash(req), Status: status})
				}))
			}
			add("other", "pending", 1)
			require.NotEmpty(t, choice.Evidence)
			require.Equal(t, "A decision is pending", taskSummary(h).WaitReason)
			pr.HeadSHA = "B"
			saveMergePR(h, pr)
			require.Equal(t, "Decision evidence changed", taskSummary(h).WaitReason)
			add("delivery", "inspection", 1)
			require.Equal(t, "Unconfirmed workflow receipt", taskSummary(h).WaitReason)
			add("ao.merge", "checking", 2)
			require.Equal(t, flow.MergeUnconfirmed, taskSummary(h).WaitReason)
			runLiveTaskCommand(t, h, domain.TaskHold, "")
			held := taskSummary(h)
			require.Equal(t, domain.TaskOnHold, held.Lifecycle)
			require.Equal(t, flow.MergeUnconfirmed, held.WaitReason)
			require.Contains(t, held.NextAction, "on hold")
			require.NotContains(t, held.NextAction, "Recheck")
		})
	}
}

func TestTaskSummarySetupProblem(t *testing.T) {
	h, _ := previewRoot(t, false)
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		return q.WorkflowProblem(h.ctx, gen.WorkflowProblemParams{Root: string(h.id.Root), Problem: "private host error $/node"})
	}))
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	require.Empty(t, task.WorkflowRun)
	require.Equal(t, "Workflow setup needs attention", task.WaitReason)
	require.NotContains(t, task.NextAction, "private")
}

func TestTaskSummaryLateReceipt(t *testing.T) {
	for _, status := range []string{"claimed", "checking"} {
		t.Run(status, func(t *testing.T) {
			h, s := previewRoot(t, false)
			advanceLive(h, liveHost(h, s, &reactionSink{}, &nativeLauncher{}))
			h.observe(fact("ciFailure", "CIFailure", 1))
			claim := h.claim("ao.sendCI")
			if status == "checking" {
				h.now = h.now.Add(lease + time.Second)
				claim = h.claim("ao.sendCI")
				require.True(t, claim.Reconcile)
			}
			h.observe(Observation{Source: "cancel", Stop: "cancelled"})
			cmd := h.view().Commands[0]
			require.True(t, cmd.Superseded)
			require.Equal(t, status, cmd.Status)
			require.ErrorIs(t, h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, ""), domain.ErrTaskUnsettled)
			require.Equal(t, "Unconfirmed workflow receipt", taskSummary(h).WaitReason)
			must(t, h.finish(h.ctx, claim, Result{Value: ref("Receipt", "late")}))
			require.Empty(t, h.view().Commands)
			require.Equal(t, "Run stopped", taskSummary(h).WaitReason)
		})
	}
}

func TestTaskSummaryGroupBudget(t *testing.T) {
	for _, started := range []bool{false, true} {
		t.Run(fmt.Sprint("started=", started), func(t *testing.T) {
			h, s := previewRoot(t, false)
			if started {
				advanceLive(h, liveHost(h, s, &reactionSink{}, &nativeLauncher{}))
			} else {
				h.id.ID = ""
			}
			group, err := h.Store.CreateTaskGroup(h.ctx, "project", "group", "Group")
			must(t, err)
			current := func() domain.TaskGroupRef {
				costs, err := h.Store.TaskGroupCosts(h.ctx, "project", group.ID)
				must(t, err)
				return domain.TaskGroupRef{ID: group.ID, Revision: costs[0].Revision}
			}
			must(t, h.Store.SetTaskGroup(h.ctx, "project", h.id.Root, 0, current()))
			zero := int64(0)
			must(t, h.Store.SetTaskGroupLimit(h.ctx, "project", current(), &zero))
			budget, err := h.Store.ShutdownBudget(h.ctx, h.id.Root)
			must(t, err)
			require.True(t, budget.GroupReached)
			require.Nil(t, budget.MaxCostUSD)
			require.Equal(t, "Budget hold", taskSummary(h).WaitReason)
			require.Empty(t, taskSummary(h).NextAction)
			must(t, h.Store.ConfirmTaskCostStop(h.ctx, budget))
			must(t, h.Store.SetTaskGroupLimit(h.ctx, "project", current(), nil))
			budget, err = h.Store.ShutdownBudget(h.ctx, h.id.Root)
			must(t, err)
			require.True(t, budget.GroupResumeRequired)
			require.False(t, budget.GroupReached)
			require.False(t, budget.Reached)
			task := taskSummary(h)
			require.Equal(t, "Budget hold", task.WaitReason)
			require.Contains(t, task.NextAction, "task group")
			must(t, h.Store.ResumeTaskGroup(h.ctx, "project", current()))
			require.NotEqual(t, task.WaitReason, taskSummary(h).WaitReason)
		})
	}
}

func TestTaskSummaryApprovedHead(t *testing.T) {
	h, s := previewRoot(t, false)
	pr := readyPR(h, s, 1, "A")
	_, err := h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	must(t, h.Store.UpsertReview(h.ctx, domain.Review{
		ID: "review", SessionID: pr.SessionID, ProjectID: "project", Harness: domain.ReviewerCodex,
		CreatedAt: h.now, UpdatedAt: h.now,
	}))
	must(t, h.Store.InsertReviewRun(h.ctx, domain.ReviewRun{
		ID: "pass", ReviewID: "review", SessionID: pr.SessionID, Harness: domain.ReviewerCodex,
		PRURL: pr.URL, TargetSHA: pr.HeadSHA, WorkflowBaseSHA: pr.BaseSHA,
		Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved, GithubReviewID: "42", CreatedAt: h.now,
	}))
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	require.Equal(t, "already_approved", autoreview.PlanReview([]domain.PullRequest{pr}, runs, domain.ReviewerCodex).Reason)
	_, err = h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityActive
		return true, nil
	})
	must(t, err)
	advanceLive(h, liveHost(h, s, &reactionSink{}, &nativeLauncher{}))
	require.Contains(t, inspectStable(h).Waits, "not_idle")
	task := taskSummary(h)
	require.Equal(t, "Task open", task.WaitReason)
	require.Empty(t, task.NextAction)
}
