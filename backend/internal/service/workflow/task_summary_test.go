package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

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
	require.Equal(t, "Waiting for the agent to finish", taskSummary(h).WaitReason)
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
