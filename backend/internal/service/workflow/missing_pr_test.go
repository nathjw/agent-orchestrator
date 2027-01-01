package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/stretchr/testify/require"
)

// Record distinct automated turns for Retry and the publishing reminder.
type reminderChat struct {
	*queueLead
	h *harness
}

func (m reminderChat) Submit(ctx context.Context, id domain.SessionID, brief, key string, sender domain.SessionID, meta *domain.MessageMetadata) error {
	if err := m.queueLead.Submit(ctx, id, brief, key, sender, meta); err != nil {
		return err
	}
	turn := "recovery"
	if meta != nil && !strings.HasPrefix(meta.RequestID, domain.WorkQueueMissingPRPrefix) {
		turn = "retry"
	}
	_, err := m.h.Store.AppendUserMessage(ctx, "chat", id, "gen", domain.ConversationMessage{
		ID: "msg-" + turn, Origin: domain.MessageOriginAutomation, ClientMessageID: key, Text: brief, SenderSessionID: string(sender),
	}, turn, m.h.now)
	return err
}

type claimAtBlock struct {
	*sqlite.Store
	beforeBlock func(string)
}

func (s claimAtBlock) BlockWorkflowQueueItem(ctx context.Context, item domain.WorkQueueItem, key, reason string, requireNoPR bool) error {
	s.beforeBlock(key)
	return s.Store.BlockWorkflowQueueItem(ctx, item, key, reason, requireNoPR)
}

func TestImplementationMissingPRRecovery(t *testing.T) {
	for _, scenario := range []string{"still missing", "PR claimed", "PR before dispatch", "PR before block", "interrupted", "restart", "stop"} {
		t.Run(scenario, func(t *testing.T) {
			merge := scenario != "still missing"
			var reviewer domain.ReviewerHarness
			if merge {
				reviewer = domain.ReviewerCodex
			}
			f := launchQueueWithReviewer(t, merge, uninterrupted, "", "", reviewer)
			h, item := f.h, f.item
			settleLeadForAttention(t, f, domain.TurnStateCompleted)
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
			var blockKey string
			if scenario == "PR before block" {
				f.host.Merge.Runtime.Store = claimAtBlock{h.Store, func(key string) {
					blockKey = key
					pr := domain.PullRequest{SessionID: h.id.Root, URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "A", UpdatedAt: h.now}
					_, err := h.Store.ClaimPR(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve, false)
					must(t, err)
					claim()
				}}
			}
			for range 3 {
				advanceLive(h, f.host)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			if scenario == "PR before block" {
				require.NotEmpty(t, blockKey)
				blocked, err := h.Store.WorkflowQueueBlocked(h.ctx, blockKey, item.ID, item.Revision)
				must(t, err)
				require.False(t, blocked)
				require.Empty(t, h.view().Commands)
			}
			if scenario == "PR claimed" || scenario == "PR before block" || scenario == "interrupted" {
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

type retrySessions struct {
	*observedSessions
	orchestrator domain.SessionID
}

func (s retrySessions) SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error) {
	return domain.Session{SessionRecord: domain.SessionRecord{ID: s.orchestrator}}, nil
}

func (retrySessions) StopAgents(context.Context, session.StopAgentsRequest) (session.StopAgentsResult, error) {
	return session.StopAgentsResult{}, nil
}

func TestMissingPRAfterQueueRetry(t *testing.T) {
	f := newLiveQueue(t, true, uninterrupted)
	h, runtime := f.h, f.host.Merge.Runtime
	settleLeadForAttention(t, f, domain.TurnStateInterrupted)
	runtime.Sessions = retrySessions{f.sessions, f.item.OrchestratorID}
	runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store})
	queue := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: runtime, Now: func() time.Time { return h.now }})
	reconcile := func() domain.WorkQueueItem {
		t.Helper()
		_, err := queue.Reconcile(h.ctx, f.item.ProjectID)
		must(t, err)
		item, _, err := h.Store.GetWorkQueueItem(h.ctx, f.item.ID)
		must(t, err)
		return item
	}
	blocked := reconcile()
	require.Equal(t, "blocked", blocked.Phase)
	advanceLive(h, f.host)
	h.now = h.now.Add(time.Second)
	must(t, queue.Retry(h.ctx, blocked.ProjectID, blocked.ID, blocked.Revision))
	item := reconcile()
	require.Equal(t, "running", item.Phase, item.Error)
	require.NotEqual(t, blocked.Attempt, item.Attempt)
	requests := func(n int) []domain.CoordinationWork {
		t.Helper()
		owned, err := h.Store.ListWorkQueueOwnedRequests(h.ctx, item.ID)
		must(t, err)
		require.Equal(t, n, len(owned))
		require.Equal(t, "interrupted", owned[0].Outcome)
		return owned
	}
	svc := coordination.New(coordination.Deps{Store: h.Store, Messenger: reminderChat{f.lead, h}, InputGate: f.lead,
		HoldWork: queue.HoldWork, QueueNoticeGate: queue.QueueNoticeGate})
	retry := requests(2)[1]
	require.False(t, domain.WorkQueueMissingPRReminder(retry))
	must(t, svc.Process(h.ctx, retry.ID))
	must(t, h.Store.BindTurnToProvider(h.ctx, "retry", "retry", h.now))
	advanceLive(h, f.host)
	requests(2)
	must(t, h.Store.SettleTurn(h.ctx, "chat", "retry", domain.TurnStateCompleted, "", h.now))
	must(t, svc.Process(h.ctx, retry.ID))
	retry = requests(2)[1]
	require.Equal(t, "completed", retry.Outcome)
	require.Equal(t, "retry", retry.TargetTurnID)
	other := item
	other.Attempt = blocked.Attempt
	progress, err := runtime.Progress(h.ctx, other)
	must(t, err)
	require.Equal(t, "unknown", progress.State)
	advanceLive(h, f.host)
	reminder := requests(3)[2]
	require.True(t, domain.WorkQueueMissingPRReminder(reminder))
	// Restarting the queue must preserve proof of the Retry at dispatch
	// and at escalation, even though the queue generation changes.
	q, _, err := h.Store.GetWorkQueue(h.ctx, item.ProjectID)
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, item.ProjectID, q.Revision, false, "ready", h.now)
	must(t, err)
	require.Equal(t, "paused", reconcile().Phase)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, item.ProjectID, q.Revision, true, "ready", h.now)
	must(t, err)
	require.NotEqual(t, item.ResumeGeneration, q.Generation)
	require.Equal(t, "running", reconcile().Phase)
	must(t, svc.Process(h.ctx, reminder.ID))
	must(t, h.Store.BindTurnToProvider(h.ctx, "recovery", "recovery", h.now))
	must(t, h.Store.SettleTurn(h.ctx, "chat", "recovery", domain.TurnStateCompleted, "", h.now))
	must(t, svc.Process(h.ctx, reminder.ID))
	advanceLive(h, f.host)
	escalated := reconcile()
	require.Equal(t, "blocked", escalated.Phase)
	require.Contains(t, escalated.Error, "without a tracked pull request")
	requests(3)
	require.Equal(t, 3, f.lead.sends)
}

func TestMissingPRAfterHumanContinuation(t *testing.T) {
	f := newLiveQueue(t, true, uninterrupted)
	h, runtime := f.h, f.host.Merge.Runtime
	settleLeadForAttention(t, f, domain.TurnStateInterrupted)
	queue := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: runtime, Now: func() time.Time { return h.now }})
	reconcile := func() domain.WorkQueueItem {
		t.Helper()
		_, err := queue.Reconcile(h.ctx, f.item.ProjectID)
		must(t, err)
		item, _, err := h.Store.GetWorkQueueItem(h.ctx, f.item.ID)
		must(t, err)
		return item
	}
	require.Equal(t, "blocked", reconcile().Phase)
	advanceLive(h, f.host)
	h.now = h.now.Add(time.Second)
	_, err := h.Store.AppendUserMessage(h.ctx, "chat", h.id.Root, "gen", domain.ConversationMessage{
		ID: "human", Origin: domain.MessageOriginHuman, Text: "Continue and publish the PR",
	}, "continue", h.now)
	must(t, err)
	must(t, h.Store.BindTurnToProvider(h.ctx, "continue", "continued", h.now))
	require.Equal(t, "blocked", reconcile().Phase)
	must(t, h.Store.RecordConversationInputReceipt(h.ctx, "continue", "continued", h.now))
	item := reconcile()
	require.Equal(t, "running", item.Phase)
	require.NotZero(t, item.ResumeGeneration)
	advanceLive(h, f.host)
	requests, err := h.Store.ListWorkQueueOwnedRequests(h.ctx, item.ID)
	must(t, err)
	require.Len(t, requests, 1)
	require.Equal(t, "interrupted", requests[0].Outcome)
	must(t, h.Store.SettleTurn(h.ctx, "chat", "continued", domain.TurnStateCompleted, "", h.now))
	advanceLive(h, f.host)
	requests, err = h.Store.ListWorkQueueOwnedRequests(h.ctx, item.ID)
	must(t, err)
	require.Len(t, requests, 2)
	require.Equal(t, h.id.Root, requests[1].TargetSessionID)
	require.Equal(t, domain.MessageIntentWorkflowFollowup, requests[1].MessageMetadata.Intent)
	svc := coordination.New(coordination.Deps{Store: h.Store, Messenger: reminderChat{f.lead, h}, InputGate: f.lead,
		HoldWork: queue.HoldWork, QueueNoticeGate: queue.QueueNoticeGate})
	must(t, svc.Process(h.ctx, requests[1].ID))
	require.Equal(t, 2, f.lead.sends)
	must(t, h.Store.BindTurnToProvider(h.ctx, "recovery", "recovery", h.now))
	must(t, h.Store.SettleTurn(h.ctx, "chat", "recovery", domain.TurnStateCompleted, "", h.now))
	must(t, svc.Process(h.ctx, requests[1].ID))
	advanceLive(h, f.host)
	require.Contains(t, reconcile().Error, "without a tracked pull request")
}

type reminderReservation struct {
	coordination.Store
	h         *harness
	loseReply bool
}

func (s reminderReservation) ReserveCoordinationWork(ctx context.Context, w domain.CoordinationWork) (domain.CoordinationWork, bool, error) {
	if !s.loseReply {
		limit := int64(0)
		_, err := s.h.Store.SetTaskCostLimit(ctx, s.h.id.Root, &limit)
		must(s.h.T, err)
	}
	saved, fresh, err := s.Store.ReserveCoordinationWork(ctx, w)
	if s.loseReply {
		must(s.h.T, err)
		return domain.CoordinationWork{}, false, context.DeadlineExceeded
	}
	require.ErrorIs(s.h.T, err, domain.ErrTaskCostLimitReached)
	return saved, fresh, err
}

func TestMissingPRReservation(t *testing.T) {
	for _, scenario := range []string{"cost hold", "lost reply"} {
		t.Run(scenario, func(t *testing.T) {
			f := newLiveQueue(t, true, uninterrupted)
			h := f.h
			settleLeadForAttention(t, f, domain.TurnStateCompleted)
			o, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := f.host.receiver(h.ctx, o)
			must(t, err)
			h.candidates(a, "idle")
			c := h.claim("ao.notifySupervisor")
			svc := a.Merge.Runtime.Coordination
			a.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: reminderReservation{h.Store, h, scenario == "lost reply"}})
			result := a.Execute(h.ctx, c)
			a.Merge.Runtime.Coordination = svc
			must(t, h.finish(h.ctx, c, result))
			_, found, err := h.Store.GetCoordinationWork(h.ctx, c.Effect.SourceEvidence)
			must(t, err)
			if scenario == "lost reply" {
				require.True(t, found)
				require.True(t, result.Unknown)
				require.False(t, result.NotAccepted)
				h.now = h.now.Add(lease + time.Second)
				h.dispatch(a)
			} else {
				require.False(t, found)
				require.True(t, result.NotAccepted, "%+v", result)
				require.False(t, result.Unknown)
				require.Empty(t, h.view().Commands)
				budget, err := h.Store.ShutdownBudget(h.ctx, h.id.Root)
				must(t, err)
				must(t, h.Store.ConfirmTaskCostStop(h.ctx, budget))
				_, err = h.Store.SetTaskCostLimit(h.ctx, h.id.Root, nil)
				must(t, err)
				advanceLive(h, f.host)
			}
			require.Empty(t, h.view().Commands)
			requests, err := h.Store.ListWorkQueueOwnedRequests(h.ctx, f.item.ID)
			must(t, err)
			require.Len(t, requests, 2)
		})
	}
}

func TestMissingPRClaimDuringDispatch(t *testing.T) {
	for _, scenario := range []string{"pending", "unaccepted", "accepted"} {
		t.Run(scenario, func(t *testing.T) {
			f := newLiveQueue(t, true, uninterrupted)
			h, runtime := f.h, f.host.Merge.Runtime
			settleLeadForAttention(t, f, domain.TurnStateCompleted)
			p, err := runtime.Progress(h.ctx, f.item)
			must(t, err)
			advanceLive(h, f.host)
			id := p.Boundary
			if scenario != "pending" {
				started, err := h.Store.BeginCoordinationDispatch(h.ctx, id, domain.SessionModeChat, "", h.now)
				must(t, err)
				require.True(t, started)
			}
			queue := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: runtime})
			claimed := false
			hold := func(ctx context.Context, w domain.CoordinationWork) (bool, error) {
				if !claimed {
					claimed = true
					if scenario == "accepted" {
						_, err := h.Store.AppendUserMessage(ctx, "chat", h.id.Root, "gen", domain.ConversationMessage{
							ID: "accepted", Origin: domain.MessageOriginAutomation, ClientMessageID: domain.CoordinationWorkDeliveryID(id), Text: "reminder",
						}, "accepted", h.now)
						must(t, err)
					}
					pr := domain.PullRequest{SessionID: h.id.Root, URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "A", UpdatedAt: h.now}
					_, err := h.Store.ClaimPR(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve, false)
					must(t, err)
					f.sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: pr.Number, HeadSHA: pr.HeadSHA}}
				}
				return queue.HoldWork(ctx, w)
			}
			svc := coordination.New(coordination.Deps{Store: h.Store, Messenger: reminderChat{f.lead, h}, InputGate: f.lead, HoldWork: hold, QueueNoticeGate: queue.QueueNoticeGate})
			must(t, svc.Process(h.ctx, id))
			require.True(t, claimed)
			require.Equal(t, 1, f.lead.sends)
			must(t, svc.Process(h.ctx, id))
			saved, _, err := h.Store.GetCoordinationWork(h.ctx, id)
			must(t, err)
			if scenario == "accepted" {
				require.Equal(t, "accepted", saved.TargetTurnID)
				require.Equal(t, "running", saved.Phase)
			} else {
				require.Equal(t, "cancelled", saved.Outcome)
			}
			require.Equal(t, 1, f.lead.sends)
		})
	}
}
