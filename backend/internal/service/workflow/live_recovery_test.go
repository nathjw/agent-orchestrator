package workflow

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func previewRoot(t *testing.T, assign bool) (*harness, *observedSessions) {
	t.Helper()
	h := fixture(t, implementation, false)
	ref, l, err := h.Store.ResolveRootWorkflow(h.ctx, "project", domain.KindWorker, "", flow.Selection{Harness: "codex", Model: "test", Effort: "default", Permissions: "auto"})
	must(t, err)
	l.Files = []domain.WorkflowInput{{Path: "proposal", Content: []byte("pinned")}}
	rec, fresh, err := h.Store.CreateClientRequestSession(h.ctx, domain.SessionRecord{
		ClientRequestID: "test-preview", ClientRequestHash: "hash", WorkflowRef: ref, WorkflowLaunch: l,
		Kind: domain.KindWorker, ProjectID: "project", Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now,
	})
	must(t, err)
	if !fresh {
		t.Fatal("expected new session")
	}
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", assign))
	return h, &observedSessions{current: domain.Session{SessionRecord: rec}}
}

func TestLiveImplementationLaunchCommit(t *testing.T) {
	h, s := previewRoot(t, true)
	h.restart()
	rec, found, err := h.Store.GetSessionByClientRequestID(h.ctx, "test-preview")
	must(t, err)
	if !found || !rec.ClientRequestCommitted || rec.ID != h.id.Root {
		t.Fatal("provisioning and launch did not commit together")
	}
	lead := &leadReceiver{onInput: func() {}}
	for range 2 {
		host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
		host.Sessions = lead
		advanceLive(h, host)
		h.restart()
	}
	if lead.calls != 1 || h.view().State.Inputs["prompt"] != "test" {
		t.Fatal("lost or duplicated first turn", lead.calls)
	}
}

func runLiveTaskCommand(t *testing.T, h *harness, cmd domain.TaskCommand, reason string) {
	t.Helper()
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	_, err = taskworkflow.New(h.Store, stopEffects{h: h}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, RequestID: string(cmd), ExpectedRevision: task.Revision, Command: cmd, Reason: reason})
	must(t, err)
}

func TestLiveImplementationDelete(t *testing.T) {
	h, s := previewRoot(t, true)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	host.Sessions = &leadReceiver{onInput: func() {}}
	advanceLive(h, host)
	advanceLive(h, host)
	runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
	advanceLive(h, host)
	runLiveTaskCommand(t, h, domain.TaskArchive, "")
	deleted, err := h.Store.DeleteTerminatedSession(h.ctx, h.id.Root)
	must(t, err)
	if !deleted {
		t.Fatal("archive not deleted")
	}
	if _, err = h.Store.WorkflowRun(h.ctx, h.id.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("retained run", err)
	}
}

func TestLiveImplementationDirectStatus(t *testing.T) {
	h, s := previewRoot(t, false)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	merger := &providerGuard{t: t}
	host.Merge.Runtime.Merger = merger
	policy, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	s.current.PRs = []domain.PRFacts{{URL: "https://github.com/a/b/pull/1", Number: 1, HeadSHA: "A", Merged: true, Closed: true}}
	for _, want := range []string{"merged", "pending"} {
		must(t, host.Merge.Reconcile(h.ctx))
		saved, err := h.Store.TaskAutoMerge(h.ctx, h.id.Root)
		must(t, err)
		if saved.State != want || saved.Revision != policy.Revision || merger.calls != 0 {
			t.Fatal("wrong merge status or legacy dispatch", saved, merger.calls)
		}
		s.current.PRs = append(s.current.PRs, domain.PRFacts{URL: "https://github.com/a/b/pull/2", Number: 2, HeadSHA: "B"})
	}
}

type archiveReceiver struct {
	h     *harness
	calls int
}

func (a *archiveReceiver) ArchiveCompletedDelivery(ctx context.Context, id domain.SessionID) (bool, error) {
	task, _, err := a.h.Store.GetTaskWorkflow(ctx, id)
	if err != nil || task.Lifecycle != domain.TaskCompleted || task.CompletionReason != "prs_settled" {
		a.h.Fatal("premature archive", task, err)
	}
	a.calls++
	runLiveTaskCommand(a.h.T, a.h, domain.TaskArchive, "")
	return true, nil
}

func TestLiveImplementationArchiveAfterBusyMerge(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{true: "archive", false: "retain"}[enabled], func(t *testing.T) {
			h, s := previewRoot(t, false)
			host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
			var calls int
			host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			archive := &archiveReceiver{h: h}
			host.Lifecycle.SetCompletionTerminator(archive)
			activity := func(state domain.ActivityState) {
				_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = state
					r.TerminateOnPRMerge = enabled
					return true, nil
				})
				must(t, err)
			}
			activity(domain.ActivityActive)
			advanceLive(h, host)
			pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", Merged: true, Closed: true, UpdatedAt: h.now}
			s.current.PRs = []domain.PRFacts{{URL: pr.URL, HeadSHA: "A", Number: 1, Merged: true, Closed: true}}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			must(t, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(pr, nil)))
			advanceLive(h, host)
			if archive.calls != 0 || calls != 0 {
				t.Fatal("closed busy lead")
			}
			activity(domain.ActivityIdle)
			h.now = h.now.Add(time.Minute)
			for range 5 {
				owners, err := h.Store.LiveWorkflows(h.ctx)
				must(t, err)
				for _, o := range owners {
					must(t, host.advance(h.ctx, o))
				}
			}
			archived := inspectStable(h)
			if enabled {
				recordInspection(t, "archive", archived)
			}
			if !archived.GraphAvailable || archived.Outcome != "success" || archived.Active || (archived.Lifecycle == "archived") != enabled {
				t.Fatal(archived.Lifecycle, archived.Outcome)
			}
			if calls != 1 || archive.calls != map[bool]int{true: 1, false: 0}[enabled] {
				t.Fatal("completion and archive counts", calls, archive.calls)
			}
		})
	}
}

func TestLiveImplementationDelayedLaneRelease(t *testing.T) {
	for _, archive := range []bool{false, true} {
		t.Run(map[bool]string{true: "archive", false: "retain"}[archive], func(t *testing.T) {
			f := newLiveQueue(t, true, uninterrupted)
			h, host, item := f.h, f.host, f.item
			var calls int
			host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			receiver := &archiveReceiver{h: h}
			host.Lifecycle.SetCompletionTerminator(receiver)
			_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) { r.TerminateOnPRMerge = archive; return true, nil })
			must(t, err)
			must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(item.ID), "completed", "", "", h.now))
			w, _, err := h.Store.ReserveCoordinationWork(h.ctx, domain.CoordinationWork{ID: "follow-up", CallerSessionID: item.OrchestratorID, TargetSessionID: h.id.Root, Operation: "send", RequestHash: "hash", PayloadJSON: "{}", CreatedAt: h.now})
			must(t, err)
			must(t, h.Store.FinishCoordinationWork(h.ctx, w.ID, "completed", "", "", h.now))
			pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", Merged: true, Closed: true, UpdatedAt: h.now}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			f.sessions.current.StatusReadiness = "ready"
			f.sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: "A", Merged: true, Closed: true}}
			for range 2 {
				advanceLive(h, host)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			if task.Lifecycle != domain.TaskCompleted || saved.Phase != "running" || receiver.calls != 0 {
				t.Fatal("premature release or no completion", task.Lifecycle, saved.Phase, receiver.calls, calls)
			}
			must(t, h.Store.SetCoordinationWakeState(h.ctx, w.ID, "accepted", "", h.now))
			if archive {
				// Rebinding after a queue restart also needs completed-task admission.
				must(t, h.Store.UpdateWorkQueueItem(h.ctx, saved))
			}
			for range 5 {
				advanceLive(h, host)
			}
			saved, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			receipts := 0
			for _, sig := range h.view().Signals {
				if sig.Receipt != "" {
					receipts++
				}
			}
			if saved.Outcome != "completed" || receipts != 1 || calls != 1 || receiver.calls != map[bool]int{true: 1, false: 0}[archive] || h.view().State.Outcome != "success" {
				t.Fatal("lane release", saved.Phase, receipts, calls, receiver.calls, h.view().State.Outcome)
			}
		})
	}
}

func TestLiveImplementationReactionRecovery(t *testing.T) {
	for _, scenario := range []string{"passing checks", "new head", "restored epoch"} {
		t.Run(scenario, func(t *testing.T) {
			h, s := previewRoot(t, false)
			sink := &reactionSink{}
			host := liveHost(h, s, sink, &nativeLauncher{})
			_, err := h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
			must(t, err)
			advanceLive(h, host)
			pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", AutoInjectCI: true, CI: domain.CIFailing, UpdatedAt: h.now}
			checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
			capture := func() {
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
				must(t, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(pr, checks)))
				_, err = host.settledView(h.ctx, h.id)
				must(t, err)
			}
			capture()
			o, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := host.receiver(h.ctx, o)
			must(t, err)
			c := h.claim("ao.sendCI")
			if r := a.Execute(h.ctx, c); r.Unknown || r.Failure != "" || sink.messages != 1 {
				t.Fatal(r, sink.messages)
			}
			old := h.id
			h.restart()
			host = liveHost(h, s, sink, &nativeLauncher{})
			if scenario != "restored epoch" {
				if scenario == "new head" {
					pr.HeadSHA = "B"
				}
				pr.CI, checks = domain.CIPassing, nil
				capture()
				if _, ok := h.view().State.Facts[c.Effect.Occurrence]; ok {
					t.Fatal("stale fact retained")
				}
			} else {
				runLiveTaskCommand(t, h, domain.TaskStopAndArchive, "")
				runLiveTaskCommand(t, h, domain.TaskRestore, "")
				task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
				must(t, err)
				if task.WorkflowRun != "" || task.WaitReason != "Unconfirmed workflow receipt from a previous run" {
					t.Fatal("missing prior receipt diagnostic", task.WorkflowRun, task.WaitReason)
				}

			}
			if !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, "accept"), domain.ErrTaskUnsettled) {
				t.Fatal("lost claim before expiry")
			}
			h.now = h.now.Add(lease + time.Second)
			for range 4 {
				rows, err := h.Store.LiveWorkflows(h.ctx)
				must(t, err)
				for _, o := range rows {
					must(t, host.advance(h.ctx, o))
				}
			}
			v, err := h.View(h.ctx, old)
			must(t, err)
			if len(v.Commands) != 0 || sink.messages != 1 {
				t.Fatal("original claim unresolved or repeated", len(v.Commands), sink.messages)
			}
			must(t, h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, "accept"))
			if scenario == "restored epoch" {
				runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
			}
		})
	}
}

func TestLiveImplementationManualBlockReceipt(t *testing.T) {
	f := newLiveQueue(t, false, uninterrupted)
	h, host, item := f.h, f.host, f.item
	must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(item.ID), "completed", "", "", h.now))
	f.sessions.current.Activity.State = domain.ActivityActive
	advanceLive(h, host) // refresh the launch binding before the lead becomes idle
	f.sessions.current.Activity.State = domain.ActivityIdle
	f.sessions.current.Mode = domain.SessionModeTUI
	f.sessions.current.PRs = []domain.PRFacts{{URL: "https://github.com/a/b/pull/1", Number: 1, HeadSHA: "A", ReviewComments: true}}
	o, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, o)
	must(t, err)
	h.candidates(a, "blocked")
	c := h.claim("ao.notifySupervisor")
	if r := a.Execute(h.ctx, c); r.Unknown || r.Failure != "" {
		t.Fatal(r)
	}
	h.restart()
	host = liveHost(h, f.sessions, &reactionSink{}, &nativeLauncher{})
	queue := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: host.Merge.Runtime, Now: func() time.Time { return h.now }})
	item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
	must(t, err)
	if item.Phase != "blocked" || item.Error == "" {
		t.Fatal("missing manual block", item.Phase)
	}
	f.sessions.current.Mode = domain.SessionModeChat
	must(t, queue.Retry(h.ctx, item.ProjectID, item.ID, item.Revision))
	item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
	must(t, err)
	if item.Error != "" || item.Phase != "paused" {
		t.Fatal("retry did not clear diagnostic")
	}
	item.Phase = "running"
	must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
	h.now = h.now.Add(lease + time.Second)
	advanceLive(h, host)
	if len(h.view().Commands) != 0 {
		t.Fatal("unresolved manual block")
	}
	works, err := h.Store.ListCoordinationWorkByCaller(h.ctx, item.OrchestratorID, 10)
	must(t, err)
	for _, w := range works {
		if _, ok := domain.WorkQueueAttentionItem(w); ok {
			t.Fatal("sent supervisor notice")
		}
	}
}

type refusingLead struct {
	Sessions
	refusal         error
	attempts, sends int
}

func (l *refusingLead) SendWorkflowBrief(context.Context, domain.SessionID, string, string) error {
	l.attempts++
	if l.attempts == 1 {
		return l.refusal
	}
	l.sends++
	return nil
}

func TestLiveImplementationCallerExitBeforeAssignment(t *testing.T) {
	for _, scenario := range []string{"undispatched", "dispatch started", "hold", "missing protocol"} {
		t.Run(scenario, func(t *testing.T) {
			uncertain := scenario == "dispatch started"
			mode := domain.SessionModeChat
			if scenario == "missing protocol" {
				mode = domain.SessionModeTUI
			}
			h := fixture(t, implementation, false)
			caller := h.id.Root
			launch, err := flow.ResolveImplementation(implementation, "codex", "test", "default", "auto", false, false)
			must(t, err)
			launch.RequestID = "direct-spawn"
			launch.ReserveChatOpening = mode == domain.SessionModeChat
			launch.Sender = caller
			_, _, err = h.Store.ReserveCoordinationWork(h.ctx, domain.CoordinationWork{ID: launch.RequestID, CallerSessionID: caller, Operation: "spawn", RequestHash: "hash", PayloadJSON: `{"workflowAssignment":true,"spawn":{"workflowRef":"ao.implementation@1","prompt":"brief"}}`, WakeState: "unavailable", CreatedAt: h.now})
			must(t, err)
			rec, _, err := h.Store.CreateClientRequestSession(h.ctx, domain.SessionRecord{ClientRequestID: domain.CoordinationWorkDeliveryID(launch.RequestID), ClientRequestHash: "hash", WorkflowRef: implementation, WorkflowLaunch: launch, Kind: domain.KindWorker, ProjectID: "project", Mode: mode, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{RuntimeLaunchID: "initial"}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
			must(t, err)
			must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "brief", true))
			_, err = h.Store.SetCoordinationTarget(h.ctx, launch.RequestID, rec.ID, rec.Mode, h.now)
			must(t, err)
			h.id.Root = rec.ID
			switch scenario {
			case "hold":
				runLiveTaskCommand(t, h, domain.TaskHold, "")
				runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
			case "missing protocol":
				h.now = h.now.Add(31 * time.Second)
			default:
				_, err = h.Store.MutateSessionRecord(h.ctx, caller, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = domain.ActivityExited
					return true, nil
				})
				must(t, err)
			}
			if uncertain {
				started, err := h.Store.BeginCoordinationDispatch(h.ctx, launch.RequestID, rec.Mode, "", h.now)
				must(t, err)
				if !started {
					t.Fatal("dispatch not reserved")
				}
				must(t, h.Store.FinishCoordinationWork(h.ctx, launch.RequestID, "cancelled", "", "caller exited", h.now))
			}
			lead := &queueLead{Store: h.Store, target: rec.ID}
			host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
			host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store, Messenger: lead, InputGate: lead, Now: func() time.Time { return h.now }, NativeSupported: func(domain.AgentHarness) bool { return true }})
			advanceLive(h, host)
			h.now = h.now.Add(lease + time.Second)
			for range 3 {
				advanceLive(h, host)
			}
			w, _, err := h.Store.GetCoordinationWork(h.ctx, launch.RequestID)
			must(t, err)
			if uncertain {
				if w.Outcome != "cancelled" || w.DispatchStartedAt == nil || lead.sends != 0 || len(h.view().Commands) != 1 || !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, rec.ID, "accepted"), domain.ErrTaskUnsettled) {
					t.Fatal("uncertain dispatch escaped inspection")
				}
				return
			}
			want := "cancelled"
			if scenario == "hold" {
				want = "interrupted"
			}
			if scenario == "missing protocol" {
				want = "failed"
				task, _, err := h.Store.GetTaskWorkflow(h.ctx, rec.ID)
				must(t, err)
				if !strings.Contains(task.WaitReason, "failed before dispatch") || !strings.Contains(task.NextAction, "Relaunch") {
					t.Error("missing recovery guidance", task.WaitReason, task.NextAction, w.ErrorMessage)
				}
				_, err = h.Store.MutateSessionRecord(h.ctx, rec.ID, func(r *domain.SessionRecord) (bool, error) {
					r.Metadata.RuntimeLaunchID = "replacement"
					return true, nil
				})
				must(t, err)
				advanceLive(h, host)
			}
			if w.Outcome != want || w.DispatchStartedAt != nil || w.AcceptedAt != nil || lead.sends != 0 || len(h.view().Commands) != 0 {
				t.Fatal("tracked dispatch", w.Outcome, lead.sends, len(h.view().Commands))
			}
			if _, pending, err := h.Store.WorkflowChatOpening(h.ctx, rec.ID); pending || err != nil {
				t.Fatal("orphaned reservation", err)
			}
			runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
		})
	}
}

func TestLiveImplementationReleasedTerminalWaitsForResume(t *testing.T) {
	h, s := previewRoot(t, true)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	lead := &leadReceiver{onInput: func() {}}
	host.Sessions = lead
	checkReleasedOpening(t, h, host)
	if lead.calls != 0 {
		t.Fatal("sent before explicit resume")
	}
	resumeOpening(t, h)
	for range 3 {
		advanceLive(h, host)
	}
	if lead.calls != 1 || len(h.view().Commands) != 0 {
		t.Fatal("resumed lead", lead.calls, len(h.view().Commands))
	}
}

func checkReleasedOpening(t *testing.T, h *harness, host *Host) {
	t.Helper()
	runLiveTaskCommand(t, h, domain.TaskHold, "")
	runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
	advanceLive(h, host)
	parked := h.view()
	for range 8 {
		h.now = h.now.Add(2 * time.Second)
		advanceLive(h, host)
	}
	if v := h.view(); v.Revision != parked.Revision || len(v.Commands) != 1 || v.Commands[0].Generation != 0 || v.Commands[0].Status != "pending" {
		t.Fatalf("expected one unclaimed opening, revisions %d -> %d, open commands %d", parked.Revision, v.Revision, len(v.Commands))
	}
}

func resumeOpening(t *testing.T, h *harness) {
	t.Helper()
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityIdle
		r.Metadata.RuntimeLaunchID = "resumed"
		return true, nil
	})
	must(t, err)
}

func TestLiveImplementationReleasedChatWaitsForResume(t *testing.T) {
	h, rec := openingRoot(t, false)
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	host.Sessions = &openingChat{chat: chatsvc.New(chatsvc.Options{Store: h.Store, Sessions: h.Store})}
	checkReleasedOpening(t, h, host)
	resumeOpening(t, h)
	host, p := openingController(t, h, rec)
	for range 3 {
		advanceLive(h, host)
	}
	if len(p.sends) != 1 || <-p.sends != "brief" || len(h.view().Commands) != 0 {
		t.Fatal("expected a single opening after Chat resumed")
	}
}

func TestLiveImplementationHibernatedChatCanWake(t *testing.T) {
	h, rec := openingRoot(t, false)
	_, err := h.Store.MutateSessionRecord(h.ctx, rec.ID, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityExited
		return true, nil
	})
	must(t, err)
	rec, _, err = h.Store.GetSession(h.ctx, rec.ID)
	must(t, err)
	ok, err := h.Store.SetSessionHibernated(h.ctx, rec.ID, rec.Revision, &h.now)
	must(t, err)
	if !ok {
		t.Fatal("missing hibernation marker")
	}
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	p := openingService(t, h)
	p.chat.SetWakeCallback(func(ctx context.Context, id domain.SessionID) error {
		_, err := p.chat.Start(ctx, chatsvc.StartConfig{SessionID: id, ProjectID: rec.ProjectID, Kind: rec.Kind, Harness: rec.Harness, WorkspacePath: h.dir})
		return err
	})
	host.Sessions = p
	advanceLive(h, host)
	select {
	case brief := <-p.sends:
		if brief != "brief" || len(h.view().Commands) != 0 {
			t.Fatal("unexpected wake delivery", brief)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("hibernated Chat did not wake")
	}
}

func TestLiveImplementationOpeningRefusal(t *testing.T) {
	for _, refusal := range []error{errors.Join(chatsvc.ErrNoController, ports.ErrWorkflowOpeningDeferred), sessionmanager.ErrComposerBusy, sessionmanager.ErrAwaitingDecision,
		errors.Join(ports.ErrWorkflowOpeningDeferred, sessionmanager.ErrTerminated), sessionmanager.ErrTerminated, context.DeadlineExceeded} {
		t.Run(refusal.Error(), func(t *testing.T) {
			h, s := previewRoot(t, true)
			h.restart()
			host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
			lead := &refusingLead{refusal: refusal}
			host.Sessions = lead
			advanceLive(h, host)
			h.now = h.now.Add(lease + time.Second)
			for range 3 {
				advanceLive(h, host)
			}
			if refusal == context.DeadlineExceeded || refusal == sessionmanager.ErrTerminated {
				if lead.attempts != 1 || len(h.view().Commands) != 1 {
					t.Fatal("uncertain send retried or lost")
				}
			} else if lead.attempts != 2 || lead.sends != 1 || len(h.view().Commands) != 0 {
				t.Fatal("refused opening", lead.attempts, lead.sends, len(h.view().Commands))
			}
		})
	}
}

func TestLiveImplementationInitialQueueHold(t *testing.T) {
	for name, when := range map[string]launchInterruption{"before tick": beforeTick, "before dispatch": beforeDispatch} {
		t.Run(name, func(t *testing.T) {
			f := newLiveQueue(t, false, when)
			h, host, item := f.h, f.host, f.item
			runLiveTaskCommand(t, h, domain.TaskHold, "")
			runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
			item, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			if item.RootHoldOperationID == "" {
				t.Fatal("missing hold evidence")
			}
			if item.Phase != "running" {
				t.Fatal("unexpected phase after hold", item.Phase)
			}
			h.now = h.now.Add(lease + time.Second)
			_, err = h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) { r.Activity.State = domain.ActivityIdle; return true, nil })
			must(t, err)
			f.sessions.current.StatusReadiness = "ready"
			f.sessions.current.KanbanColumn = domain.KanbanReady
			f.sessions.current.PRs = []domain.PRFacts{{URL: "https://github.com/a/b/pull/1", Number: 1, HeadSHA: "A", CI: domain.CIPassing}}
			for range 3 {
				advanceLive(h, host)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			root, _, err := h.Store.GetCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(item.ID))
			must(t, err)
			if root.Outcome != "interrupted" || root.DispatchStartedAt != nil || saved.Outcome != "completed" || f.lead.sends != 0 || len(h.view().Commands) != 0 || when == beforeTick && h.view().State.Context["assign"] != false {
				t.Fatal("held brief", root.Outcome, saved.Phase, f.lead.sends, len(h.view().Commands))
			}
		})
	}
}
