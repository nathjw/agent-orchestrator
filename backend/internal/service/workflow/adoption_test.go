package workflow

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func inventory(h *harness, item string) store.ImplementationCandidate {
	h.Helper()
	before, err := h.Store.LatestSeq(h.ctx)
	must(h.T, err)
	all, err := h.Store.ImplementationInventory(h.ctx)
	must(h.T, err)
	after, err := h.Store.LatestSeq(h.ctx)
	must(h.T, err)
	require.Equal(h.T, before, after)
	for _, c := range all {
		if item != "" && c.Item == item || item == "" && c.Root == h.id.Root {
			return c
		}
	}
	h.Fatal("missing from inventory", all)
	return store.ImplementationCandidate{}
}

func TestImplementationRootResolution(t *testing.T) {
	h := fixture(t, implementation, false)
	const ref = "team.copy@3"
	_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: strings.Replace(flow.Implementation, implementation, ref, 1)})
	must(t, err)
	for _, tc := range []struct {
		kind         domain.SessionKind
		parent       domain.SessionID
		task         domain.TaskType
		choice, want string
		invalid      bool
	}{
		{domain.KindWorker, "", "", "", implementation, false},
		{domain.KindWorker, "", domain.TaskImplementation, ref, ref, false},
		{domain.KindWorker, "", domain.TaskImplementation, implementation, implementation, false},
		{domain.KindWorker, "", domain.TaskImplementation, "team.missing@1", "", true},
		{domain.KindWorker, "", domain.TaskImplementation, "bad", "", true},
		{domain.KindWorker, "", domain.TaskImplementation, domain.PlanningWorkflow, "", true},
		{domain.KindWorker, "", domain.TaskPlanning, "", "", false},
		{domain.KindWorker, "", domain.TaskPRReview, "", "", false},
		{domain.KindWorker, "root", "", "", "", false},
		{domain.KindTaskAgent, "root", "", "", "", false},
		{domain.KindOrchestrator, "", "", "", "", false},
		{domain.KindWorker, "root", "", implementation, "", true},
	} {
		sel := flow.Selection{Task: tc.task, Ref: tc.choice, Harness: "codex", Model: "saved", Effort: "high", Queued: true, Merge: true, Assign: true, Prompt: "original"}
		got, launch, err := h.Store.ResolveRootWorkflow(h.ctx, "project", tc.kind, tc.parent, sel)
		require.Equal(t, tc.invalid, err != nil, tc)
		require.Equal(t, tc.want, got)
		if got != "" {
			sel.Ref = tc.want
			explicit, err := h.Store.ResolveWorkflow(h.ctx, "project", sel)
			must(t, err)
			require.Equal(t, explicit, launch)
			_, err = flow.PinnedImplementation(launch.Graph, launch.Snapshot, got, true, true)
			must(t, err)
		}
	}
}

func TestImplementationAdoption(t *testing.T) {
	for _, mode := range []string{"idle", "held", "completed", "archived", "busy", "locked", "stale"} {
		t.Run(mode, func(t *testing.T) {
			h := fixture(t, implementation, false)
			ctx, id := h.ctx, h.id.Root
			original, _, err := h.Store.GetSession(ctx, id)
			must(t, err)
			require.Empty(t, original.WorkflowRef)
			require.ErrorIs(t, h.Store.SwitchWorkflow(ctx, id, 1, implementation), domain.ErrTaskTypeIneligible)
			switch mode {
			case "held":
				runLiveTaskCommand(t, h, domain.TaskHold, "")
			case "completed", "archived":
				runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
				if mode == "archived" {
					runLiveTaskCommand(t, h, domain.TaskArchive, "")
				}
			case "locked":
				child, err := h.Store.CreateSession(ctx, domain.SessionRecord{ProjectID: "project", TaskParentID: id, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now, Activity: domain.Activity{State: domain.ActivityIdle}})
				must(t, err)
				must(t, h.Store.SetTaskAgentState(ctx, child.ID, true, false, h.now))
			case "busy":
				_, err = h.Store.MutateSessionRecord(ctx, id, func(rec *domain.SessionRecord) (bool, error) {
					rec.Activity.State = domain.ActivityActive
					return true, nil
				})
				must(t, err)
			}
			c := inventory(h, "")
			switch mode {
			case "busy", "locked":
				require.Equal(t, store.AdoptionBlocked, c.State, c)
				require.NotEmpty(t, c.Reason)
				require.Error(t, h.Store.AdoptImplementation(ctx, c))
				return
			case "completed", "archived":
				require.Equal(t, store.AdoptionHistory, c.State, c)
				require.Error(t, h.Store.AdoptImplementation(ctx, c))
				if mode == "archived" {
					return
				}
				runLiveTaskCommand(t, h, domain.TaskReopen, "")
				require.Equal(t, store.AdoptionBlocked, inventory(h, "").State)
				resumeAdoption(t, h)
				c = inventory(h, "")
				require.Equal(t, int64(2), c.Epoch)
			case "stale":
				_, err = h.Store.SetTaskAutoMerge(ctx, id, true, 0)
				must(t, err)
				require.ErrorIs(t, h.Store.AdoptImplementation(ctx, c), domain.ErrTaskChanged)
				c = inventory(h, "")
			}
			require.Equal(t, store.AdoptionReady, c.State, c)
			h.restart()
			must(t, h.Store.AdoptImplementation(ctx, c))
			h.restart()
			must(t, h.Store.AdoptImplementation(ctx, c))
			owner, err := h.Store.WorkflowOwner(ctx, id)
			must(t, err)
			require.False(t, owner.Assign)
			require.True(t, owner.Provisioned)
			require.Empty(t, owner.RunID)
			rec, _, err := h.Store.GetSession(ctx, id)
			must(t, err)
			require.Equal(t, implementation, rec.WorkflowRef)
			require.Equal(t, original.Metadata.WorkspacePath, rec.Metadata.WorkspacePath)
			require.Equal(t, original.Harness, rec.Harness)
			lead := &leadReceiver{onInput: func() { t.Fatal("synthetic assignment") }}
			sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
			host := liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
			host.Sessions = lead
			if mode == "held" {
				require.True(t, c.Held)
				must(t, host.advance(ctx, owner))
				require.Empty(t, inventory(h, "").Run)
				runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
				sessions.current.SessionRecord = resumeAdoption(t, h)
			}
			advanceLive(h, host)
			run := h.id.ID
			h.restart()
			host = liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
			host.Sessions = lead
			advanceLive(h, host)
			require.Equal(t, run, h.id.ID)
			require.Equal(t, store.AdoptionPreserve, inventory(h, "").State)
			require.Zero(t, lead.calls)
			require.Empty(t, h.view().Commands)
		})
	}
}

// Seed the persisted settings of a host which never selected a workflow.
func unbindQueueFixture(h *harness, id string) {
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(h.T, err)
	_, err = db.ExecContext(h.ctx, `UPDATE work_queue_items SET settings_json=json_remove(settings_json,'$.workflowRef','$.workflowSnapshot') WHERE id=?`, id)
	must(h.T, err)
	must(h.T, db.Close())
}

func TestImplementationApprovalInventory(t *testing.T) {
	h := fixture(t, implementation, false)
	ctx := h.ctx
	must(t, h.Store.EnsureWorkQueue(ctx, "project", "lane", h.now))
	queue, _, err := h.Store.GetWorkQueue(ctx, "project")
	must(t, err)
	_, err = h.Store.SetWorkQueueRunning(ctx, "project", queue.Revision, true, "ready", h.now)
	must(t, err)
	for _, id := range []string{"legacy", "approved", "draft"} {
		ref := ""
		if id == "approved" {
			ref = implementation
		}
		item, err := h.Store.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ProjectID: "project", ID: id, LaneID: "lane", Draft: id == "draft", CreationHash: id, Prompt: "brief", CreatedAt: h.now, Settings: domain.WorkQueueSettings{WorkflowRef: ref, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}})
		must(t, err)
		if id == "legacy" {
			unbindQueueFixture(h, id)
		}
		c := inventory(h, id)
		if id == "legacy" {
			require.Equal(t, store.AdoptionReview, c.State)
			for range 2 {
				must(t, h.Store.AdoptImplementation(ctx, c))
			}
			after, _, err := h.Store.GetWorkQueueItem(ctx, id)
			must(t, err)
			require.Contains(t, after.Error, "Review")
			require.Equal(t, item.Position, after.Position)
			require.Equal(t, item.CreationHash, after.CreationHash)
		} else {
			require.Equal(t, store.AdoptionPreserve, c.State, c)
			require.Equal(t, ref, c.Ref)
		}
	}
	_, ok, err := h.Store.ClaimWorkQueueItem(ctx, "project", "attempt", "dispatch", h.now.Add(time.Minute))
	must(t, err)
	require.False(t, ok)
	old, _, err := h.Store.GetWorkQueueItem(ctx, "legacy")
	must(t, err)
	old.Draft = true
	require.ErrorIs(t, h.Store.TransitionWorkQueueDraft(ctx, &old, h.id.Root), domain.ErrWorkQueueWorkflow)
	must(t, h.Store.EditWorkQueueItem(ctx, old))
	old, _, err = h.Store.GetWorkQueueItem(ctx, "legacy")
	must(t, err)
	require.Contains(t, old.Error, "Review")
	old.Draft = false
	require.ErrorIs(t, h.Store.TransitionWorkQueueDraft(ctx, &old, h.id.Root), domain.ErrWorkQueueWorkflow)
	old.Settings.WorkflowRef = implementation
	old.UpdatedAt = h.now
	must(t, h.Store.EditWorkQueueItem(ctx, old))
	admitted, ok, err := h.Store.ClaimWorkQueueItem(ctx, "project", "attempt", "dispatch", h.now)
	must(t, err)
	require.True(t, ok)
	require.Equal(t, old.ID, admitted.ID)
	require.NotEmpty(t, admitted.Settings.WorkflowSnapshot)
}

func resumeAdoption(t *testing.T, h *harness) domain.SessionRecord {
	rec, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityIdle
		return true, nil
	})
	must(t, err)
	return rec
}

func TestImplementationAdoptionQueue(t *testing.T) {
	for _, mode := range []string{"running", "released", "followup", "delayed", "shutdown", "stop", "stop start", "active pause", "lead turn", "linked turn", "pending wake", "deferred merge", "paused lane"} {
		t.Run(mode, func(t *testing.T) {
			h := fixture(t, implementation, false)
			caller := h.id.Root
			ctx := h.ctx
			must(t, h.Store.EnsureWorkQueue(ctx, "project", "lane", h.now))
			queue, _, err := h.Store.GetWorkQueue(ctx, "project")
			must(t, err)
			queue, err = h.Store.SetWorkQueueRunning(ctx, "project", queue.Revision, true, "ready", h.now)
			must(t, err)
			_, err = h.Store.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ProjectID: "project", ID: "item", LaneID: "lane", CreationHash: "legacy", Prompt: "brief", CreatedAt: h.now, Settings: domain.WorkQueueSettings{AutoMerge: mode == "followup" || mode == "deferred merge", Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}})
			must(t, err)
			i, ok, err := h.Store.ClaimWorkQueueItem(ctx, "project", "attempt", "dispatch", h.now)
			must(t, err)
			require.True(t, ok)
			linked := mode == "linked turn"
			pendingLead := linked || mode == "lead turn"
			pendingWake := pendingLead || mode == "pending wake"
			if !linked {
				unbindQueueFixture(h, i.ID)
				require.Equal(t, store.AdoptionBlocked, inventory(h, i.ID).State)
			}
			key := domain.WorkQueueLeadRequestID(i.ID)
			_, _, err = h.Store.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: key, CallerSessionID: caller, Operation: "spawn", RequestHash: "hash", PayloadJSON: `{"spawn":{"prompt":"brief"}}`, CreatedAt: h.now})
			must(t, err)
			rec, _, err := h.Store.CreateClientRequestSession(ctx, domain.SessionRecord{ClientRequestID: domain.CoordinationWorkDeliveryID(key), ClientRequestHash: "hash", Kind: domain.KindWorker, ProjectID: "project", Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
			must(t, err)
			h.id.Root = rec.ID
			must(t, h.Store.CommitClientRequestSession(ctx, rec.ID))
			_, err = h.Store.SetCoordinationTarget(ctx, key, rec.ID, rec.Mode, h.now)
			must(t, err)
			i.LeadSessionID, i.OrchestratorID, i.Phase = rec.ID, caller, "running"
			must(t, h.Store.UpdateWorkQueueItem(ctx, i))
			require.Equal(t, store.AdoptionBlocked, inventory(h, "").State)
			_, err = h.Store.BeginCoordinationDispatch(ctx, key, rec.Mode, "", h.now)
			must(t, err)
			require.Equal(t, store.AdoptionBlocked, inventory(h, "").State)
			conv, err := h.Store.CreateConversation(ctx, "chat", domain.ConversationScopeSession, rec.ProjectID, rec.ID, h.now)
			must(t, err)
			must(t, h.Store.ClaimChatControllerGeneration(ctx, rec.ID, "gen"))
			_, err = h.Store.AppendUserMessage(ctx, conv.ID, rec.ID, "gen", domain.ConversationMessage{ID: "msg", Origin: domain.MessageOriginAutomation, ClientMessageID: rec.ClientRequestID, Text: "brief", SenderSessionID: string(caller)}, "turn", h.now)
			must(t, err)
			must(t, h.Store.BindTurnToProvider(ctx, "turn", "turn", h.now))
			must(t, h.Store.AcceptCoordinationChatTurn(ctx, key, "turn", h.now))
			if linked {
				// Build the saved link before simulating an upgrade. An unbound
				// item can no longer reserve a new continuation.
				completeLeadReplacement(t, h, i, queue.Generation)
				unbindQueueFixture(h, i.ID)
			} else {
				must(t, h.Store.SettleTurn(ctx, conv.ID, "turn", domain.TurnStateCompleted, "", h.now))
			}
			if !pendingLead {
				must(t, h.Store.FinishCoordinationWork(ctx, key, "completed", "", "", h.now))
			}
			if !pendingWake {
				must(t, coordination.New(coordination.Deps{Store: h.Store}).Process(ctx, key))
			}
			i, _, err = h.Store.GetWorkQueueItem(ctx, i.ID)
			must(t, err)
			i.DispatchAccepted = true
			if mode == "released" || mode == "followup" {
				i.State, i.Phase, i.Outcome, i.CompletedAt = "completed", "completed", "completed", &h.now
			}
			must(t, h.Store.UpdateWorkQueueItem(ctx, i))
			i, _, err = h.Store.GetWorkQueueItem(ctx, i.ID)
			must(t, err)
			if mode == "paused lane" {
				must(t, h.Store.SetWorkQueueLaneConcurrency(ctx, i.ProjectID, i.LaneID, 2))
				_, err := h.Store.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ProjectID: i.ProjectID, ID: "waiting", LaneID: i.LaneID, CreationHash: "second", Prompt: "second", Parallelisable: true, CreatedAt: h.now, Settings: i.Settings})
				must(t, err)
				must(t, h.Store.SetWorkQueueLanePaused(ctx, i.ProjectID, i.LaneID, true))
			}
			switch mode {
			case "shutdown", "stop", "stop start", "active pause", "lead turn", "linked turn", "pending wake", "deferred merge", "paused lane":
				// The previous daemon advanced the intent generation and paused even idle leads.
				queue, err = h.Store.AdvanceWorkQueueEpoch(ctx, i.ProjectID, h.now)
				must(t, err)
				i.Phase = "paused"
				must(t, h.Store.UpdateWorkQueueItem(ctx, i))
				i, _, err = h.Store.GetWorkQueueItem(ctx, i.ID)
				must(t, err)
				if mode == "active pause" {
					must(t, h.Store.SaveWorkQueuePause(ctx, i.ID, queue.Generation, domain.WorkQueuePause{Generation: queue.Generation, CapturedAt: h.now, Agents: []domain.SessionID{rec.ID}, Active: []domain.SessionID{rec.ID}}))
				} else {
					must(t, (workqueue.SessionRuntime{Store: h.Store}).Capture(ctx, i, queue.Generation))
				}
				if mode == "stop" || mode == "stop start" {
					stale := inventory(h, "")
					require.Equal(t, store.AdoptionReady, stale.State)
					queue, err = h.Store.SetWorkQueueRunning(ctx, i.ProjectID, queue.Revision, false, "ready", h.now)
					must(t, err)
					require.ErrorIs(t, h.Store.AdoptImplementation(ctx, stale), domain.ErrTaskChanged)
				}
				if mode == "stop start" {
					_, err = h.Store.SetWorkQueueRunning(ctx, i.ProjectID, queue.Revision, true, "ready", h.now)
					must(t, err)
					must(t, workqueue.New(workqueue.Deps{Store: h.Store}).PrepareShutdown(ctx))
				}
				if pendingWake {
					reconcilePausedLead(t, h, key, pendingLead)
				}
				if mode == "deferred merge" {
					pr := readyPR(h, &observedSessions{}, 1, "A")
					require.Contains(t, inventory(h, "").Reason, "merge")
					must(t, workqueue.New(workqueue.Deps{Store: h.Store}).PrepareShutdown(ctx))
					h.restart()
					must(t, workqueue.New(workqueue.Deps{Store: h.Store}).Recover(ctx))
					require.Contains(t, inventory(h, "").Reason, "merge")
					pr.Merged, pr.Closed = true, true
					saveMergePR(h, pr)
				}
				if mode == "stop" || mode == "stop start" || mode == "active pause" {
					h.restart()
					must(t, h.Store.ReconcileImplementationOwners(ctx, true))
					after, _, err := h.Store.GetWorkQueueItem(ctx, i.ID)
					must(t, err)
					_, paused, err := h.Store.GetWorkQueuePause(ctx, i.ID)
					must(t, err)
					require.True(t, paused)
					require.Equal(t, "paused", after.Phase)
					require.Empty(t, after.Settings.WorkflowRef)
					return
				}
			}
			if mode == "delayed" {
				w, _, err := h.Store.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: "follow-up", CallerSessionID: caller, TargetSessionID: rec.ID, Operation: "send", RequestHash: "hash", PayloadJSON: "{}", CreatedAt: h.now})
				must(t, err)
				must(t, h.Store.FinishCoordinationWork(ctx, w.ID, "completed", "", "", h.now))
				runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
				h.restart()
				c := inventory(h, i.ID)
				require.Equal(t, store.AdoptionBlocked, c.State, c)
				require.Contains(t, c.Reason, "delivery")
				require.ErrorIs(t, h.Store.AdoptImplementation(ctx, c), domain.ErrTaskUnsettled)
				must(t, h.Store.SetCoordinationWakeState(ctx, w.ID, "accepted", "", h.now))
				require.Equal(t, store.AdoptionBlocked, inventory(h, i.ID).State)
				i, _, err = h.Store.GetWorkQueueItem(ctx, i.ID)
				must(t, err)
				i.State, i.Phase, i.Outcome, i.CompletedAt = "completed", "completed", "completed", &h.now
				must(t, h.Store.UpdateWorkQueueItem(ctx, i))
				c = inventory(h, i.ID)
				require.Equal(t, store.AdoptionHistory, c.State, c)
				require.Empty(t, c.Run)
				return
			}
			c := inventory(h, "")
			require.Equal(t, store.AdoptionReady, c.State, c)
			if mode == "running" || mode == "shutdown" {
				// Abort the last write, after saving the queue binding and graph.
				db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
				must(t, err)
				_, err = db.ExecContext(ctx, `CREATE TRIGGER interrupt_adoption BEFORE UPDATE ON workflow_owners BEGIN SELECT RAISE(ABORT,'interrupted'); END;`)
				must(t, err)
				require.ErrorContains(t, h.Store.AdoptImplementation(ctx, c), "interrupted")
				require.Equal(t, c, inventory(h, ""))
				_, err = db.ExecContext(ctx, "DROP TRIGGER interrupt_adoption")
				must(t, err)
				must(t, db.Close())
				h.restart()
			}
			if i.Phase == "paused" {
				// Adoption consumes the capture only when ownership commits.
				_, paused, err := h.Store.GetWorkQueuePause(ctx, i.ID)
				must(t, err)
				require.True(t, paused)
				for range 2 {
					must(t, h.Store.ReconcileImplementationOwners(ctx, true))
					h.restart()
				}
				_, paused, err = h.Store.GetWorkQueuePause(ctx, i.ID)
				must(t, err)
				require.False(t, paused)
				works, err := h.Store.ListWorkQueueOwnedRequests(ctx, i.ID)
				must(t, err)
				if linked {
					require.Len(t, works, 2)
					require.True(t, strings.HasPrefix(works[1].ID, "queue-resume-"))
					require.Equal(t, "replacement", works[1].TargetTurnID)
					require.Equal(t, works[1].TargetTurnID, works[0].TargetTurnID)
					require.Equal(t, "continued result", works[0].ResultExcerpt)
				} else {
					require.Len(t, works, 1)
					require.Equal(t, "turn", works[0].TargetTurnID)
				}
				require.Equal(t, key, works[0].ID)
				require.Equal(t, "completed", works[0].Outcome)
			} else {
				must(t, h.Store.AdoptImplementation(ctx, c))
				h.restart()
				must(t, h.Store.AdoptImplementation(ctx, c))
			}
			after, _, err := h.Store.GetWorkQueueItem(ctx, i.ID)
			must(t, err)
			require.Equal(t, i.Revision+1, after.Revision)
			if mode == "paused lane" {
				lanes, err := h.Store.ListWorkQueueLanes(ctx, i.ProjectID)
				must(t, err)
				require.Len(t, lanes, 1)
				require.True(t, lanes[0].Paused)
				_, claimed, err := h.Store.ClaimWorkQueueItem(ctx, i.ProjectID, "other", "other", h.now)
				must(t, err)
				require.False(t, claimed)
				waiting, _, err := h.Store.GetWorkQueueItem(ctx, "waiting")
				must(t, err)
				require.Equal(t, "pending", waiting.State)
			}
			if i.Phase == "paused" {
				require.Equal(t, rec.ID, after.LeadSessionID)
				require.Equal(t, "running", after.Phase)
				require.Equal(t, implementation, after.Settings.WorkflowRef)
			}
			require.Equal(t, i.PRCycle, after.PRCycle)
			require.Equal(t, i.LaneID, after.LaneID)
			require.Equal(t, i.State, after.State)
			require.Equal(t, i.DispatchID, after.DispatchID)
			require.Equal(t, i.CreationHash, after.CreationHash)
			require.True(t, after.DispatchAccepted)
			owner, err := h.Store.WorkflowOwner(ctx, rec.ID)
			must(t, err)
			require.False(t, owner.Assign)
			require.Equal(t, key, owner.RequestID)
			require.Equal(t, owner.Snapshot, after.Settings.WorkflowSnapshot)
			rec, _, err = h.Store.GetSession(ctx, rec.ID)
			must(t, err)
			sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
			host := liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
			host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store})
			if mode == "followup" {
				must(t, host.advance(ctx, owner))
				require.Empty(t, inventory(h, "").Run)
				pr := readyPR(h, sessions, 2, "B")
				pr.CI = domain.CIPending
				saveMergePR(h, pr)
				sessions.current.PRs[0].CI = pr.CI
				ok, err := h.Store.ReopenWorkQueueItemForPR(ctx, after, queue.Generation, h.now)
				must(t, err)
				require.True(t, ok)
			}
			advanceLive(h, host)
			run, err := h.Store.WorkflowRun(ctx, h.id.ID)
			must(t, err)
			if mode == "released" {
				require.Empty(t, run.Contract)
			}
			if mode == "followup" {
				require.Equal(t, int64(1), run.Cycle)
			}
			for _, step := range inspectStable(h).Steps {
				require.NotEqual(t, "task.lead", step.Name)
			}
		})
	}
}

func completeLeadReplacement(t *testing.T, h *harness, i domain.WorkQueueItem, generation int64) {
	t.Helper()
	ctx := h.ctx
	must(t, h.Store.SettleTurn(ctx, "chat", "turn", domain.TurnStateInterrupted, "", h.now))
	h.now = h.now.Add(time.Second)
	co := coordination.New(coordination.Deps{Store: h.Store, Now: func() time.Time { return h.now }})
	lead, err := co.Get(ctx, domain.WorkQueueLeadRequestID(i.ID))
	must(t, err)
	created, err := co.ContinueQueueWork(ctx, i.ID, generation, lead)
	must(t, err)
	require.True(t, created)
	key, found, err := h.Store.WorkQueueContinuation(ctx, lead.ID)
	must(t, err)
	require.True(t, found)
	_, err = h.Store.BeginCoordinationDispatch(ctx, key, domain.SessionModeChat, "", h.now)
	must(t, err)
	_, err = h.Store.AppendUserMessage(ctx, "chat", i.LeadSessionID, "gen", domain.ConversationMessage{
		ID: "resume", Origin: domain.MessageOriginAutomation, ClientMessageID: domain.CoordinationWorkDeliveryID(key),
		Text: "Continue", SenderSessionID: string(i.OrchestratorID),
	}, "replacement", h.now)
	must(t, err)
	must(t, h.Store.BindTurnToProvider(ctx, "replacement", "replacement", h.now))
	must(t, h.Store.AcceptCoordinationChatTurn(ctx, key, "replacement", h.now))
	must(t, h.Store.SettleTurn(ctx, "chat", "replacement", domain.TurnStateCompleted, "", h.now))
	must(t, h.Store.FinishCoordinationWork(ctx, key, "completed", "continued result", "", h.now))
}

func reconcilePausedLead(t *testing.T, h *harness, key string, pendingLead bool) {
	t.Helper()
	h.restart()
	ctx := h.ctx
	queue := workqueue.New(workqueue.Deps{Store: h.Store})
	must(t, queue.Recover(ctx))
	driver := &queueLead{}
	co := coordination.New(coordination.Deps{Store: h.Store, HoldWork: queue.HoldWork, Messenger: driver, Spawner: driver})
	lead, err := co.Get(ctx, key)
	must(t, err)
	held, err := queue.HoldWork(ctx, lead)
	must(t, err)
	require.True(t, held)
	require.Equal(t, "pending", lead.WakeState)
	if pendingLead {
		require.Equal(t, "running", lead.Phase)
	} else {
		require.Equal(t, "finished", lead.Phase)
	}
	require.Equal(t, store.AdoptionBlocked, inventory(h, "").State)
	for range 2 {
		must(t, co.Process(ctx, key))
	}
	lead, err = co.Get(ctx, key)
	must(t, err)
	require.Zero(t, driver.sends)
	require.Zero(t, driver.spawns)
	require.Equal(t, "completed", lead.Outcome)
	require.Equal(t, "unavailable", lead.WakeState)
}

func TestImplementationAdoptionPR(t *testing.T) {
	h := fixture(t, implementation, false)
	id, ctx := h.id.Root, h.ctx
	rec, err := h.Store.MutateSessionRecord(ctx, id, func(rec *domain.SessionRecord) (bool, error) {
		rec.AutoReviewEnabled = true
		rec.ReviewerHarness = domain.ReviewerClaudeCode
		return true, nil
	})
	must(t, err)
	sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
	sink, launcher := &feedbackSink{}, &nativeLauncher{}
	host := liveHost(h, sessions, sink, launcher)
	pr := readyPR(h, sessions, 1, "A")
	pr.ReviewObservedAt = h.now
	comments := []domain.PullRequestComment{{ID: "one", Body: "original finding", AutoInjectReview: true}}
	must(t, h.Store.WriteSCMObservation(ctx, pr, nil, nil, nil, comments, ports.ReviewWriteReplace))
	must(t, host.Lifecycle.ApplySCMObservation(ctx, id, scm.RecordedObservation(pr, nil)))
	require.Empty(t, sink.inputs)
	sample := scm.RecordedObservation(pr, nil)
	_, facts, err := host.Lifecycle.SCMFacts(ctx, id, sample, nil)
	must(t, err)
	for _, fact := range facts {
		if fact.Name == "ao.feedbackReady" {
			must(t, host.Lifecycle.SendReaction(ctx, id, sample, fact))
		}
	}
	require.Len(t, sink.inputs, 1)
	h.now = h.now.Add(2 * time.Minute)
	_, err = host.Review.TriggerBatch(ctx, id, domain.ReviewerClaudeCode, reviewcore.AutoBatch{EffectKey: "fixture", Heads: map[string]string{pr.URL: pr.HeadSHA}})
	must(t, err)
	runs, err := h.Store.ListReviewRunsBySession(ctx, id)
	must(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, store.AdoptionBlocked, inventory(h, "").State)
	_, err = h.Store.UpdateReviewRunResult(ctx, runs[0].ID, domain.ReviewRunComplete, domain.VerdictApproved, "approved", "101", false)
	must(t, err)
	c := inventory(h, "")
	require.Equal(t, store.AdoptionReady, c.State, c)
	must(t, h.Store.AdoptImplementation(ctx, c))
	h.restart()
	sessions.current.SessionRecord, _, err = h.Store.GetSession(ctx, id)
	must(t, err)
	host = liveHost(h, sessions, sink, launcher)
	for range 3 {
		advanceLive(h, host)
	}
	require.Len(t, sink.inputs, 1)
	require.Equal(t, 1, launcher.launches)
	pr.HeadSHA = "B"
	sessions.current.PRs[0].HeadSHA = "B"
	saveMergePR(h, pr)
	advanceLive(h, host)
	require.Equal(t, 2, launcher.launches)
	require.Len(t, sink.inputs, 1)
}

func TestImplementationAdoptionMissingReceipt(t *testing.T) {
	h := fixture(t, implementation, false)
	rec, _, err := h.Store.CreateClientRequestSession(h.ctx, domain.SessionRecord{
		ClientRequestID: domain.CoordinationWorkDeliveryID("missing"), ClientRequestHash: "hash",
		Kind: domain.KindWorker, ProjectID: "project", Mode: domain.SessionModeChat, Harness: domain.HarnessCodex,
		Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: h.now, UpdatedAt: h.now,
	})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.CommitClientRequestSession(h.ctx, rec.ID))
	c := inventory(h, "")
	require.Equal(t, store.AdoptionBlocked, c.State)
	require.Contains(t, c.Reason, "lead receipt")
}

func TestImplementationAdoptionObligations(t *testing.T) {
	for _, mode := range []string{"shutdown", "callback", "ambiguous", "merge", "queued", "pending feedback"} {
		t.Run(mode, func(t *testing.T) {
			h := fixture(t, implementation, false)
			id, ctx := h.id.Root, h.ctx
			if mode == "queued" {
				rec, err := h.Store.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindWorker, ProjectID: "project", Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now, Activity: domain.Activity{State: domain.ActivityIdle}})
				must(t, err)
				h.id.Root, id = rec.ID, rec.ID
			}
			before := inventory(h, "")
			switch mode {
			case "shutdown":
				_, _, err := h.Store.BeginTaskOperation(ctx, id, "close", domain.TaskComplete, "accepted", before.Revision, h.now)
				must(t, err)
			case "callback", "ambiguous":
				_, _, err := h.Store.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: "send", CallerSessionID: id, TargetSessionID: id, Operation: "send", RequestHash: "hash", PayloadJSON: "{}", CreatedAt: h.now})
				must(t, err)
				outcome := "completed"
				if mode == "ambiguous" {
					outcome = "delivery_unknown"
				}
				must(t, h.Store.FinishCoordinationWork(ctx, "send", outcome, "", "", h.now))
			case "queued":
				_, err := h.Store.CreateConversation(ctx, "chat", domain.ConversationScopeSession, "project", id, h.now)
				must(t, err)
				must(t, h.Store.ClaimChatControllerGeneration(ctx, id, "gen"))
				_, err = h.Store.AppendUserMessage(ctx, "chat", id, "gen", domain.ConversationMessage{ID: "queued", Origin: domain.MessageOriginHuman, Text: "work"}, "turn", h.now)
				must(t, err)
			case "merge":
				_, err := h.Store.SetTaskAutoMerge(ctx, id, true, 0)
				must(t, err)
				readyPR(h, &observedSessions{}, 1, "A")
			case "pending feedback":
				pr := readyPR(h, &observedSessions{}, 1, "A")
				must(t, h.Store.UpdatePRLastNudgeSignature(ctx, pr.URL, `{"feedback":{"pending":{"one":{}}}}`))
			}
			c := inventory(h, "")
			require.Equal(t, store.AdoptionBlocked, c.State, c)
			require.NotEmpty(t, c.Reason)
			require.ErrorIs(t, h.Store.AdoptImplementation(ctx, before), domain.ErrTaskChanged)
			o, err := h.Store.WorkflowOwner(ctx, id)
			must(t, err)
			require.Equal(t, "legacy", o.Executor)
		})
	}
}

func TestImplementationAdoptionPinned(t *testing.T) {
	h := fixture(t, implementation, false)
	ctx := h.ctx
	const ref = "team.copy@3"
	copied, err := h.Store.EditWorkflow(ctx, "project", "copy", implementation, flow.Definition{Ref: ref})
	must(t, err)
	published, err := h.Store.EditWorkflow(ctx, "project", "publish", "", copied.Definition)
	must(t, err)
	sel := flow.Selection{Ref: ref, Harness: "codex"}
	_, launch, err := h.Store.ResolveRootWorkflow(ctx, "project", domain.KindWorker, "", sel)
	must(t, err)
	rec, err := h.Store.CreateSession(ctx, domain.SessionRecord{WorkflowRef: ref, WorkflowLaunch: launch, Kind: domain.KindWorker, ProjectID: "project", Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now, Activity: domain.Activity{State: domain.ActivityIdle}})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(ctx, rec.ID, "", false))
	sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
	advanceLive(h, liveHost(h, sessions, &reactionSink{}, &nativeLauncher{}))
	runLiveTaskCommand(t, h, domain.TaskHold, "")
	d := published.Definition
	_, err = h.Store.ManageWorkflow(ctx, "project", flow.LibraryRequest{Action: "archive", Ref: ref, Generation: d.Family.Generation, Revision: d.Revision})
	must(t, err)
	_, _, err = h.Store.ResolveRootWorkflow(ctx, "project", domain.KindWorker, "", sel)
	require.ErrorContains(t, err, "archived")
	before := h.view()
	h.restart()
	c := inventory(h, "")
	require.Equal(t, store.AdoptionPreserve, c.State, c)
	require.True(t, c.Held)
	require.Equal(t, ref, c.Ref)
	require.Equal(t, h.id.ID, c.Run)
	require.Error(t, h.Store.AdoptImplementation(ctx, c))
	require.Equal(t, before, h.view())
}

func TestImplementationInventoryScope(t *testing.T) {
	h := fixture(t, implementation, false)
	ctx := h.ctx
	for _, kind := range []domain.SessionKind{domain.KindTaskAgent, domain.KindOrchestrator, domain.KindWorker} {
		r := domain.SessionRecord{ProjectID: "project", Kind: kind, Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now, Activity: domain.Activity{State: domain.ActivityIdle}}
		if kind == domain.KindWorker {
			r.TaskType = domain.TaskPlanning
		}
		if kind == domain.KindTaskAgent {
			r.TaskParentID = h.id.Root
		}
		_, err := h.Store.CreateSession(ctx, r)
		must(t, err)
	}
	standalone, err := h.Store.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now, Activity: domain.Activity{State: domain.ActivityIdle}})
	must(t, err)
	all, err := h.Store.ImplementationInventory(ctx)
	must(t, err)
	require.Len(t, all, 2)
	for _, c := range all {
		require.Contains(t, []domain.SessionID{standalone.ID, h.id.Root}, c.Root)
		must(t, h.Store.AdoptImplementation(ctx, c))
	}
	members, err := h.Store.ListTaskAgentSessions(ctx, h.id.Root)
	must(t, err)
	require.Len(t, members, 1)
	require.Equal(t, h.id.Root, members[0].TaskParentID)
	owner, err := h.Store.WorkflowOwner(ctx, members[0].ID)
	must(t, err)
	require.Equal(t, string(h.id.Root), owner.Root)
	require.Equal(t, implementation, owner.WorkflowRef)
}

func TestImplementationAdoptionAfterPlanning(t *testing.T) {
	h := fixture(t, implementation, false)
	ctx := h.ctx
	launch, err := h.Store.ResolveWorkflow(ctx, "project", flow.Selection{Ref: domain.PlanningWorkflow, Task: domain.TaskPlanning, Harness: "codex"})
	must(t, err)
	rec, err := h.Store.CreateSession(ctx, domain.SessionRecord{
		Kind: domain.KindWorker, ProjectID: "project", Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex,
		TaskType: domain.TaskPlanning, WorkflowRef: domain.PlanningWorkflow, WorkflowLaunch: launch,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now,
	})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(ctx, rec.ID, "original brief", true))
	sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
	host := liveHost(h, sessions, &feedbackSink{}, &nativeLauncher{})
	lead := &designLead{Sessions: host.Sessions}
	host.Sessions = lead
	advanceLive(h, host)
	require.Len(t, lead.inputs, 1)
	previous := h.id
	journal, err := h.Replay(ctx, previous)
	must(t, err)
	require.NotEmpty(t, journal)
	task, _, err := h.Store.GetTaskWorkflow(ctx, rec.ID)
	must(t, err)
	must(t, h.Store.SwitchWorkflow(ctx, rec.ID, task.Revision, ""))
	h.restart()
	c := inventory(h, "")
	require.Equal(t, task.Epoch+1, c.Epoch)
	require.Equal(t, store.AdoptionPreserve, c.State, c)
	require.Equal(t, implementation, c.Ref)

	// Model a receipt from the previous epoch still awaiting inspection.
	// Even an already inventoried candidate must be rechecked at handover.
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(t, err)
	_, err = db.ExecContext(ctx, "UPDATE workflow_commands SET status='inspection' WHERE run_id=? AND status='settled'", previous.ID)
	must(t, err)
	pending, _, err := h.Store.GetTaskWorkflow(ctx, rec.ID)
	must(t, err)
	require.Contains(t, pending.WaitReason, "Unconfirmed")
	_, err = db.ExecContext(ctx, "UPDATE workflow_commands SET status='settled' WHERE run_id=? AND status='inspection'", previous.ID)
	must(t, err)
	must(t, db.Close())
	must(t, h.Store.ReconcileImplementationOwners(ctx, true))
	sessions.current.SessionRecord, _, err = h.Store.GetSession(ctx, rec.ID)
	must(t, err)
	host = liveHost(h, sessions, &feedbackSink{}, &nativeLauncher{})
	lead.Sessions = host.Sessions
	host.Sessions = lead
	advanceLive(h, host)
	require.NotEqual(t, previous.ID, h.id.ID)
	require.Len(t, lead.inputs, 1)
	replayed, err := h.Replay(ctx, previous)
	must(t, err)
	require.Equal(t, journal, replayed)
}
