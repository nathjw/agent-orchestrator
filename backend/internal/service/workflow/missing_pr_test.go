package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/stretchr/testify/require"
)

// Record a real second Chat turn so the coordination sweep must correlate
// the corrective receipt independently of the opening assignment.
type reminderChat struct {
	*queueLead
	h *harness
}

func (m reminderChat) Submit(ctx context.Context, id domain.SessionID, brief, key string, sender domain.SessionID, meta *domain.MessageMetadata) error {
	if err := m.queueLead.Submit(ctx, id, brief, key, sender, meta); err != nil {
		return err
	}
	_, err := m.h.Store.AppendUserMessage(ctx, "chat", id, "gen", domain.ConversationMessage{
		ID: "followup", Origin: domain.MessageOriginAutomation, ClientMessageID: key, Text: brief, SenderSessionID: string(sender),
	}, "recovery", m.h.now)
	return err
}

func TestImplementationMissingPRRecovery(t *testing.T) {
	for _, scenario := range []string{"still missing", "PR claimed", "PR before dispatch", "interrupted", "restart", "stop"} {
		t.Run(scenario, func(t *testing.T) {
			merge := scenario != "still missing"
			var reviewer domain.ReviewerHarness
			if merge {
				reviewer = domain.ReviewerCodex
			}
			f := launchQueueWithReviewer(t, merge, uninterrupted, "", "", reviewer)
			h, item := f.h, f.item
			settleLeadForAttention(t, f)
			runtime := f.host.Merge.Runtime
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := f.host.receiver(h.ctx, owner)
			must(t, err)
			h.candidates(a, "idle")
			if scenario == "restart" {
				c := h.claim("ao.notifySupervisor")
				require.False(t, runtime.AttentionScheduled(h.ctx, item, c.Effect.SourceEvidence))
				r := a.Execute(h.ctx, c)
				require.Empty(t, r.Failure)
				require.False(t, r.Unknown)
				h.restart()
				h.now = h.now.Add(lease + time.Second)
				f.host = liveHost(h, f.sessions, &reactionSink{}, &nativeLauncher{})
				runtime = f.host.Merge.Runtime
				a, err = f.host.receiver(h.ctx, owner)
				must(t, err)
				a.Authorize = func(context.Context, Claim) error { return errors.New("no new dispatch") }
			}
			h.dispatch(a)
			require.Empty(t, h.view().Commands)
			for range 2 {
				advanceLive(h, f.host)
			}
			requests, err := h.Store.ListWorkQueueOwnedRequests(h.ctx, item.ID)
			must(t, err)
			require.Len(t, requests, 2)
			var reminder domain.CoordinationWork
			for _, w := range requests {
				if w.Operation == "send" {
					reminder = w
				}
			}
			require.Equal(t, h.id.Root, reminder.TargetSessionID)
			require.Equal(t, h.id.Root, reminder.CallerSessionID)
			require.Equal(t, "unavailable", reminder.WakeState)
			require.Equal(t, domain.MessageIntentWorkflowFollowup, reminder.MessageMetadata.Intent)
			require.Contains(t, reminder.MessageMetadata.Workflow.Reason, "without a tracked pull request")
			require.Equal(t, h.id.Root, runtime.AttentionRecipient(h.ctx, item, reminder.ID))
			wrong := item
			wrong.PRCycle++
			require.Empty(t, runtime.AttentionRecipient(h.ctx, wrong, reminder.ID))
			queue := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: runtime, Now: func() time.Time { return h.now }})
			svc := coordination.New(coordination.Deps{Store: h.Store, Messenger: reminderChat{f.lead, h}, InputGate: f.lead,
				HoldWork: queue.HoldWork, QueueNoticeGate: queue.QueueNoticeGate})
			claim := func() {
				f.sessions.current.PRs = []domain.PRFacts{{URL: "https://github.com/o/r/pull/1", HeadSHA: "A", Number: 1}}
			}
			if scenario == "restart" {
				f.sessions.current.StatusReadiness = "checking"
				must(t, svc.Process(h.ctx, reminder.ID))
				require.Equal(t, 1, f.lead.sends)
				f.sessions.current.StatusReadiness = "ready"
			}
			if scenario == "stop" {
				q, _, err := h.Store.GetWorkQueue(h.ctx, item.ProjectID)
				must(t, err)
				_, err = h.Store.SetWorkQueueRunning(h.ctx, item.ProjectID, q.Revision, false, "ready", h.now)
				must(t, err)
				must(t, svc.Process(h.ctx, reminder.ID))
				require.Equal(t, 1, f.lead.sends)
				return
			}
			if scenario == "PR before dispatch" {
				claim()
			}
			must(t, svc.Process(h.ctx, reminder.ID))
			if scenario == "PR before dispatch" {
				require.Equal(t, 1, f.lead.sends)
				saved, _, err := h.Store.GetCoordinationWork(h.ctx, reminder.ID)
				must(t, err)
				require.Equal(t, "cancelled", saved.Outcome)
				return
			}
			require.Equal(t, 2, f.lead.sends)
			require.Contains(t, f.lead.brief, "claim-pr")
			require.Contains(t, f.lead.brief, "human restriction")
			must(t, h.Store.BindTurnToProvider(h.ctx, "recovery", "recovery", h.now))
			state := domain.TurnStateCompleted
			if scenario == "interrupted" {
				state = domain.TurnStateInterrupted
			}
			if scenario == "PR claimed" {
				claim()
			}
			must(t, h.Store.SettleTurn(h.ctx, "chat", "recovery", state, "", h.now))
			must(t, svc.Process(h.ctx, reminder.ID))
			for range 3 {
				advanceLive(h, f.host)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			if scenario == "PR claimed" || scenario == "interrupted" {
				require.Equal(t, "running", saved.Phase)
				require.Empty(t, saved.Error)
			} else {
				require.Equal(t, "blocked", saved.Phase)
				require.True(t, strings.HasPrefix(saved.Error, "Manual intervention required:"))
				require.Contains(t, saved.Error, "without a tracked pull request")
			}
			require.Equal(t, "in_progress", saved.State)
			requests, err = h.Store.ListWorkQueueOwnedRequests(h.ctx, item.ID)
			must(t, err)
			require.Len(t, requests, 2)
			works, err := h.Store.ListCoordinationWorkByCaller(h.ctx, item.OrchestratorID, 10)
			must(t, err)
			for _, w := range works {
				_, notice := domain.WorkQueueAttentionItem(w)
				require.False(t, notice)
			}
		})
	}
}
