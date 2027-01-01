package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func liveHost(h *harness, session *observedSessions, sink ports.AgentMessenger, launcher *nativeLauncher, opts ...reviews.Option) *Host {
	clock := func() time.Time { return h.now }
	engine := core.New(core.Deps{Store: h.Store, Sessions: h.Store, Projects: h.Store, PRs: h.Store, Clock: clock, Launcher: launcher, FeedbackCheck: func(context.Context, domain.PullRequest) error { return nil }})
	review := reviews.New(engine, h.Store, opts...)
	l := lifecycle.New(h.Store, sink, lifecycle.WithNotificationSink(notify.New(notify.Deps{Store: h.Store})))
	host := &Host{Coordinator: h.Coordinator, Lifecycle: l, Auto: autoreview.New(h.Store, clock), Review: review, Merge: &workqueue.TaskMergeService{Store: h.Store, Runtime: workqueue.SessionRuntime{Store: h.Store, Sessions: session, FeedbackReady: l.ReviewFeedbackReady, Reviews: review}}}
	l.SetWorkflowObserver(host.capture)
	return host
}
func advanceLive(h *harness, host *Host) {
	h.Helper()
	o, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(h.T, err)
	must(h.T, host.advance(h.ctx, o))
	o, err = h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(h.T, err)
	h.id.ID = o.RunID
	if o.Executor != "engine" || o.RunID == "" {
		h.Fatal(o.Executor, o.RunID)
	}
}

func TestLiveImplementationDirect(t *testing.T) {
	h := fixture(t, implementation, false)
	legacy := h.id.Root
	launch, err := flow.ResolveImplementation(implementation, "codex", "test", "default", "auto", false, false)
	must(t, err)
	launch.Files = []domain.WorkflowInput{{Path: ".ao/attachments/attachment-1.md", Content: []byte("original")}}
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: implementation, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, AutoInjectCI: true, Metadata: domain.SessionMetadata{WorkspacePath: h.dir}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
	sink := &feedbackSink{}
	launcher := &nativeLauncher{}
	host := liveHost(h, sessions, sink, launcher)
	rows, err := h.Store.LiveWorkflows(h.ctx)
	must(t, err)
	if len(rows) != 0 {
		t.Fatal("unprovisioned lead eligible")
	}
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", true))
	lead := &leadReceiver{onInput: func() {
		o, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
		must(t, err)
		v, err := h.View(h.ctx, Run{rec.ID, o.RunID})
		must(t, err)
		if len(v.State.Watches) == 0 || len(v.Commands) != 1 || o.Assign {
			t.Fatal("input before durable subscription")
		}
	}}
	host.Sessions = lead
	advanceLive(h, host)
	if lead.calls != 1 {
		t.Fatal("missing lead", h.view().State.Failures)
	}
	h.restart()
	host = liveHost(h, sessions, sink, launcher)
	host.Sessions = lead
	for range 2 {
		advanceLive(h, host)
	}
	files := h.view().State.Inputs["files"].([]any)
	if len(files) != 1 {
		t.Fatal(files)
	}
	data, err := h.Artifact(h.ctx, h.id, files[0].(flow.Ref).ID)
	must(t, err)
	if string(data) != "original" {
		t.Fatal("lost pinned input")
	}
	before := h.view().Revision
	advanceLive(h, host)
	if h.view().Revision != before || lead.calls != 1 {
		t.Fatal("replayed assignment or unchanged observation")
	}
	old, err := h.Store.WorkflowOwner(h.ctx, legacy)
	must(t, err)
	if old.Executor != "legacy" {
		t.Fatal(old.Executor)
	}
	pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: rec.ID, HeadSHA: "A", AutoInjectCI: true, CI: domain.CIFailing, Review: domain.ReviewNone, UpdatedAt: h.now}
	checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
	sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: "A", CI: domain.CIFailing}}
	for range 2 {
		must(t, host.Lifecycle.ApplySCMObservation(h.ctx, rec.ID, scm.RecordedObservation(pr, checks)))
	}
	if sink.messages != 0 {
		t.Fatal("legacy delivery")
	}
	for range 2 {
		advanceLive(h, host)
	}
	if sink.messages != 1 {
		t.Fatal("engine correction count", sink.messages, h.view().State.Failures)
	}
	pr.ReviewObservedAt = h.now
	comments := []domain.PullRequestComment{{ID: "one", Body: "first finding", AutoInjectReview: true}, {ID: "two", Body: "second finding", AutoInjectReview: true}}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, comments, ports.ReviewWriteReplace))
	for range 2 {
		must(t, host.Lifecycle.ApplySCMObservation(h.ctx, rec.ID, scm.RecordedObservation(pr, checks)))
		advanceLive(h, host)
	}
	if len(sink.inputs) != 1 || !strings.Contains(sink.inputs[0], "first finding") || !strings.Contains(sink.inputs[0], "second finding") {
		t.Fatal("feedback batch", sink.inputs, h.view().State.Failures)
	}
	if launcher.launches != 0 {
		t.Fatal("Auto Review off launched a reviewer")
	}
	h.now = h.now.Add(2 * time.Minute)
	_, err = h.Store.MutateSessionRecord(h.ctx, rec.ID, func(r *domain.SessionRecord) (bool, error) {
		r.AutoReviewEnabled = true
		r.ReviewerHarness = domain.ReviewerClaudeCode
		r.Metadata.WorkspacePath = h.dir
		return true, nil
	})
	must(t, err)
	pr.HeadSHA, pr.CI, pr.UpdatedAt = "B", domain.CIPassing, h.now
	sessions.current.PRs[0].HeadSHA = "B"
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	if launcher.launches != 0 {
		t.Fatal("legacy review")
	}
	advanceLive(h, host)
	if launcher.launches != 1 || sink.messages != 1 {
		t.Fatal("review or duplicate correction", launcher.launches, sink.messages, h.view().State.Failures)
	}
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

type liveSpawner struct {
	h    *harness
	lead *queueLead
}

func (s liveSpawner) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	h := s.h
	document := cfg.TaskType == domain.TaskPlanning && cfg.WorkflowRef != domain.PlanningWorkflow
	if document {
		cfg.WorkflowLaunch.ReserveChatOpening = true
		item, _, err := h.Store.GetWorkQueueItem(ctx, cfg.WorkflowLaunch.Item)
		must(h.T, err)
		for i, a := range item.Attachments {
			file, _, err := attachmentstore.New(h.dir).ForWorkQueue().Open(ctx, domain.SessionID(item.ID), a.Path)
			must(h.T, err)
			data, err := io.ReadAll(file)
			must(h.T, err)
			must(h.T, file.Close())
			cfg.WorkflowLaunch.Files = append(cfg.WorkflowLaunch.Files, domain.WorkflowInput{Path: fmt.Sprintf(".ao/attachments/attachment-%d%s", i+1, filepath.Ext(a.Path)), Content: data})
		}
	}
	rec, _, err := h.Store.CreateClientRequestSession(ctx, domain.SessionRecord{
		Mode: cfg.RequestedMode, Metadata: domain.SessionMetadata{ArtifactDir: h.TempDir(), WorkspacePath: h.dir},
		AutoReviewEnabled: *cfg.AutoReviewOverride, ReviewerHarness: cfg.ReviewerOverride.Harness,
		TaskType: cfg.TaskType, WorkflowRef: cfg.WorkflowRef, WorkflowLaunch: cfg.WorkflowLaunch,
		ClientRequestID: cfg.ClientRequestID, ClientRequestHash: cfg.ClientRequestHash, ProjectID: cfg.ProjectID, Kind: cfg.Kind, Harness: cfg.Harness,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now,
	})
	must(h.T, err)
	if document {
		_, err = h.Store.CreateConversation(ctx, "empty-chat", domain.ConversationScopeSession, rec.ProjectID, rec.ID, h.now)
		must(h.T, err)
	}
	s.lead.target = rec.ID
	must(h.T, h.Store.ProvisionWorkflow(ctx, rec.ID, cfg.WorkflowLaunch.Brief, true))
	return domain.Session{SessionRecord: rec}, 0, 0, nil
}

type providerGuard struct {
	t     *testing.T
	calls int
	head  string
}

func (p *providerGuard) Merge(ctx context.Context, req prsvc.MergeRequest) (prsvc.MergeResult, error) {
	head := p.head
	if head == "" {
		head = "A"
	}
	if !req.RequireStackCheck || req.ExpectedHeadSHA != head || req.BeforeMerge == nil {
		p.t.Fatal("missing provider fence")
	}
	must(p.t, req.BeforeMerge(ctx))
	p.calls++
	return prsvc.MergeResult{}, nil
}

type liveQueue struct {
	h          *harness
	host       *Host
	sessions   *observedSessions
	lead       *queueLead
	item       domain.WorkQueueItem
	generation int64
}

type launchInterruption int

const (
	uninterrupted launchInterruption = iota
	beforeTick
	beforeDispatch
	afterAcceptance
)

func newLiveQueue(t *testing.T, merge bool, interrupt launchInterruption) liveQueue {
	t.Helper()
	return launchQueueDefinition(t, merge, interrupt, "", "")
}
func launchQueueDefinition(t *testing.T, merge bool, interrupt launchInterruption, ref string, task domain.TaskType) liveQueue {
	t.Helper()
	return launchQueueWithReviewer(t, merge, interrupt, ref, task, "")
}

func launchQueueWithReviewer(t *testing.T, merge bool, interrupt launchInterruption, ref string, task domain.TaskType, reviewer domain.ReviewerHarness, definitions ...flow.Definition) liveQueue {
	t.Helper()
	return launchQueueOn(fixture(t, implementation, false), merge, interrupt, ref, task, reviewer, definitions...)
}

func launchQueueOn(h *harness, merge bool, interrupt launchInterruption, ref string, task domain.TaskType, reviewer domain.ReviewerHarness, definitions ...flow.Definition) liveQueue {
	t := h.T
	t.Helper()
	for _, d := range definitions {
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
	}
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == ref {
			_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
			must(t, err)
		}
	}
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	_, err = h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{
		ProjectID: "project", ID: "item", LaneID: "lane", CreationHash: "hash", Prompt: "saved test", CreatedAt: h.now,
		Settings: domain.WorkQueueSettings{
			TaskType: task, WorkflowRef: ref, WorkflowSnapshot: "forged",
			AutoMerge: merge, AutoReview: reviewer != "", Reviewer: domain.ReviewerConfig{Harness: reviewer},
			Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}},
			Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{},
		},
	})
	must(t, err)
	return admitTestQueue(h, q, merge, interrupt, nil)
}

func admitTestQueue(h *harness, q domain.ProjectWorkQueue, merge bool, interrupt launchInterruption, workspace *reviewWorkspace) liveQueue {
	t := h.T
	caller := h.id.Root
	item, ok, err := h.Store.ClaimWorkQueueItem(h.ctx, "project", "attempt", "dispatch", h.now)
	must(t, err)
	if !ok || item.Settings.WorkflowSnapshot == "forged" || item.Settings.WorkflowSnapshot == "" {
		t.Fatal(item.Settings)
	}
	key := domain.WorkQueueLeadRequestID(item.ID)
	item.OrchestratorID = caller
	must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
	lead := &queueLead{Store: h.Store}
	svc := coordination.New(coordination.Deps{Store: lead, Spawner: liveSpawner{h, lead}, Messenger: lead, InputGate: lead})
	sessions := &observedSessions{}
	host := liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
	if workspace != nil {
		host.GitHub = workspace.provider
	}
	host.Merge.Runtime.Coordination = svc
	item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
	must(t, err)
	wrong := item
	wrong.Settings.AutoMerge = !merge
	if _, err = host.Merge.Runtime.Launch(h.ctx, wrong); err == nil || lead.target != "" {
		t.Fatal("changed lane contract provisioned a lead")
	}
	stale := item
	stale.Prompt += " changed"
	if _, err = host.Merge.Runtime.Launch(h.ctx, stale); err == nil || lead.target != "" {
		t.Fatal("unapproved assignment provisioned a lead")
	}
	_, err = host.Merge.Runtime.Launch(h.ctx, item)
	must(t, err)
	rec, _, err := h.Store.GetSession(h.ctx, lead.target)
	must(t, err)
	sessions.current.SessionRecord = rec
	queue := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: host.Merge.Runtime, Now: func() time.Time { return h.now }})
	for range 2 {
		_, err = queue.Reconcile(h.ctx, item.ProjectID)
		must(t, err)
	}
	item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
	must(t, err)
	if item.LeadSessionID != rec.ID || item.Phase != "running" || item.DispatchAccepted {
		t.Fatalf("wrong provisioning receipt %s / %s / %v", item.LeadSessionID, item.Phase, item.DispatchAccepted)
	}
	h.id.Root = rec.ID
	must(t, svc.Process(h.ctx, key))
	if lead.sends != 0 {
		t.Fatal("legacy assignment")
	}

	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, false, "ready", h.now)
	must(t, err)
	o, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
	must(t, err)
	must(t, host.advance(h.ctx, o))
	if lead.sends != 0 {
		t.Fatal("assigned during stop")
	}
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	if interrupt == beforeTick {
		return liveQueue{h, host, sessions, lead, item, q.Generation}
	}
	if interrupt != uninterrupted {
		a, err := host.receiver(h.ctx, o)
		must(t, err)
		task, _, err := h.Store.GetTaskWorkflow(h.ctx, rec.ID)
		must(t, err)
		must(t, h.Start(h.ctx, Launch{Live: true, Run: h.id, Epoch: task.Epoch, Policy: 1, Plan: a.Plan, Item: item.ID, Generation: q.Generation, ItemRevision: item.Revision, Inputs: flow.Record{"prompt": o.Brief, "files": []any{}}, Context: flow.Record{"assign": true}}))
		a.Run = h.id
		c := h.claim("task.lead")
		if interrupt == afterAcceptance {
			if result := a.Execute(h.ctx, c); result.Failure != "" || result.Unknown || lead.sends != 1 {
				t.Fatal(result, lead.sends)
			}
		}
		h.restart()
		lead.Store = h.Store
		svc = coordination.New(coordination.Deps{Store: lead, Messenger: lead, InputGate: lead})
		host = liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
		host.Merge.Runtime.Coordination = svc
		if interrupt == beforeDispatch {
			return liveQueue{h, host, sessions, lead, item, q.Generation}
		}
		queue = workqueue.New(workqueue.Deps{Store: h.Store, Runtime: host.Merge.Runtime, Now: func() time.Time { return h.now }})
		for _, phase := range []string{"paused", "running"} {
			item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			item.Phase = phase
			must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
		}
	} else {
		advanceLive(h, host)
	}
	if lead.sends != 1 || !strings.Contains(lead.brief, "saved test") || !strings.Contains(lead.brief, "Project work queue workflow") {
		t.Fatal(lead.sends, h.view().State.Failures)
	}
	_, err = queue.Reconcile(h.ctx, item.ProjectID)
	must(t, err)
	item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
	must(t, err)
	if !item.DispatchAccepted || lead.sends != 1 {
		t.Fatal("missing or repeated assignment")
	}
	return liveQueue{h, host, sessions, lead, item, q.Generation}
}

func TestLiveImplementationQueueReceiptRecovery(t *testing.T) {
	fixture := newLiveQueue(t, false, afterAcceptance)
	h, host, lead := fixture.h, fixture.host, fixture.lead
	h.now = h.now.Add(lease + time.Second)
	for range 3 {
		advanceLive(h, host)
	}
	if len(h.view().Commands) != 0 || lead.sends != 1 {
		t.Fatal("accepted lead still waiting or resent", len(h.view().Commands), lead.sends)
	}
}

// This mirrors the workqueue cancellation test with a real workflow owner.
func TestCancelledQueueTaskRequiresExplicitReopen(t *testing.T) {
	for _, scenario := range []string{"settled", "in-flight", "correction", "before dispatch", "uncertain dispatch"} {
		t.Run(scenario, func(t *testing.T) {
			interrupt := map[string]launchInterruption{"in-flight": afterAcceptance, "before dispatch": beforeDispatch, "uncertain dispatch": beforeDispatch}[scenario]
			fixture := newLiveQueue(t, false, interrupt)
			h, host, lead, item := fixture.h, fixture.host, fixture.lead, fixture.item
			var err error
			if scenario == "correction" {
				_, err = h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
				must(t, err)
				pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", AutoInjectCI: true, CI: domain.CIFailing, UpdatedAt: h.now}
				checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
				advanceLive(h, host) // refresh queue binding
				checks[0].URL = "run/2"
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
				must(t, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(pr, checks)))
				_, err = host.settledView(h.ctx, h.id)
				must(t, err)
				owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
				must(t, err)
				a, err := host.receiver(h.ctx, owner)
				must(t, err)
				c := h.claim("ao.sendCI")
				if result := a.Execute(h.ctx, c); result.Failure != "" || result.Unknown {
					t.Fatal(result)
				}
			}
			if scenario == "uncertain dispatch" {
				ok, err := h.Store.BeginCoordinationDispatch(h.ctx, domain.WorkQueueLeadRequestID(item.ID), domain.SessionModeChat, "", h.now)
				must(t, err)
				if !ok {
					t.Fatal("dispatch did not start")
				}
			}
			item.CancelRequested = true
			item.Phase = "stopping"
			must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
			advanceLive(h, host)
			if !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, "accept"), domain.ErrTaskUnsettled) {
				t.Fatal("allowed acceptance before shutdown")
			}
			must(t, h.Store.CancelWorkQueueRequests(h.ctx, item.ID, h.now))
			item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			item.State, item.Phase, item.Outcome, item.CompletedAt = "completed", "completed", "cancelled", &h.now
			must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
			if scenario != "settled" {
				if h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, "accept") == nil {
					t.Fatal("lost uncertain receipt")
				}
				h.now = h.now.Add(lease + time.Second)
			}
			for range 2 {
				rows, err := h.Store.LiveWorkflows(h.ctx)
				must(t, err)
				for _, o := range rows {
					must(t, host.advance(h.ctx, o))
				}
			}
			if scenario == "uncertain dispatch" {
				if !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, "accept"), domain.ErrTaskUnsettled) || lead.sends != 0 {
					t.Fatal("uncertain cancellation was released or replayed")
				}
				return
			}
			runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
			manager := sessionmanager.New(sessionmanager.Deps{Store: h.Store, DataDir: t.TempDir()})
			if err := manager.ReopenTaskForResume(h.ctx, h.id.Root); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
				t.Fatal("background reopen", err)
			}
			must(t, manager.ReopenTaskForResume(taskworkflow.WithCancelledLeadReopen(h.ctx, h.id.Root), h.id.Root))
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			if task.Lifecycle != domain.TaskOpen || task.WorkflowRun != "" {
				t.Fatal("explicit reopen", task.Lifecycle, task.WorkflowRun)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			want := 1
			if interrupt == beforeDispatch {
				want = 0
			}
			if saved.Outcome != "cancelled" || lead.sends != want {
				t.Fatal("replayed cancelled work")
			}
		})
	}
}

type liveQueueCI struct {
	liveQueue
	supervisor domain.SessionID
	sink       *reactionSink
	turn       func(string)
	pr         domain.PullRequest
	checks     []domain.PullRequestCheck
}

func newLiveQueueCI(t *testing.T) *liveQueueCI {
	t.Helper()
	q := newLiveQueue(t, false, uninterrupted)
	h, lead := q.h, q.h.id.Root
	sink := &reactionSink{}
	host := liveHost(h, q.sessions, sink, &nativeLauncher{})
	host.Merge.Runtime.Coordination = q.host.Merge.Runtime.Coordination
	supervisor, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: q.item.ProjectID, Kind: domain.KindOrchestrator, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	_, err = h.Store.CreateConversation(h.ctx, "lead-chat", domain.ConversationScopeSession, q.item.ProjectID, lead, h.now)
	must(t, err)
	must(t, h.Store.ClaimChatControllerGeneration(h.ctx, lead, "gen"))
	turn := func(id string) {
		t.Helper()
		h.now = h.now.Add(time.Second)
		_, err := h.Store.AppendUserMessage(h.ctx, "lead-chat", lead, "gen", domain.ConversationMessage{ID: "msg-" + id, Text: "work", Origin: domain.MessageOriginAutomation, ClientMessageID: id}, id, h.now)
		must(t, err)
		must(t, h.Store.BindTurnToProvider(h.ctx, id, id, h.now))
		must(t, h.Store.SettleTurn(h.ctx, "lead-chat", id, domain.TurnStateCompleted, "", h.now))
	}
	turn("turn")
	key := domain.WorkQueueLeadRequestID(q.item.ID)
	must(t, h.Store.FinishCoordinationWork(h.ctx, key, "completed", "", "", h.now))
	must(t, host.Merge.Runtime.Coordination.Process(h.ctx, key))
	if q.lead.sends != 1 {
		t.Fatal("the assignment result started another turn")
	}
	_, err = h.Store.SetSessionAutoInjectCI(h.ctx, lead, true, h.now)
	must(t, err)
	pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: lead, HeadSHA: "A", CI: domain.CIFailing, AutoInjectCI: true, Review: domain.ReviewNone}
	checks := []domain.PullRequestCheck{
		{Name: "build", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1", Details: "job-1"},
		{Name: "test", Status: domain.PRCheckInProgress, CommitHash: "A"},
	}
	q.sessions.current.StatusReadiness = "ready"
	q.host = host
	return &liveQueueCI{q, supervisor.ID, sink, turn, pr, checks}
}

func (q *liveQueueCI) capture(partial bool) {
	h := q.h
	h.Helper()
	h.now = h.now.Add(time.Second)
	q.pr.UpdatedAt = h.now
	q.sessions.current.PRs = []domain.PRFacts{{URL: q.pr.URL, Number: 1, HeadSHA: q.pr.HeadSHA, CI: q.pr.CI, CIChangedAt: h.now}}
	sample := scm.RecordedObservation(q.pr, q.checks)
	// This sample contains the provider's entire input slice before upsert.
	sample.CI.Recorded = false
	sample.CI.Partial = partial
	pr := q.pr
	if partial {
		pr.CICheckEvidence = domain.PartialCIChecks
	}
	must(h.T, h.Store.WriteSCMObservation(h.ctx, pr, sample.CI.CheckRows(h.now), nil, nil, nil, ports.ReviewWritePreserve))
	must(h.T, q.host.Lifecycle.ApplySCMObservation(h.ctx, q.pr.SessionID, sample))
}

func (q *liveQueueCI) advance(messages, decisions int) {
	h := q.h
	h.Helper()
	for range 2 {
		advanceLive(h, q.host)
	}
	requests, err := h.Store.ListCoordinationWorkByCaller(h.ctx, q.supervisor, 50)
	must(h.T, err)
	if len(requests) != decisions || q.sink.messages != messages {
		h.Fatalf("got %d lead messages, %d supervisor requests, want %d and %d, failures %v", q.sink.messages, len(requests), messages, decisions, h.view().State.Failures)
	}
	for _, w := range requests {
		if id, ok := domain.WorkQueueAttentionItem(w); !ok || id != q.item.ID || !strings.Contains(w.PayloadJSON, "retry") {
			h.Fatal("unexpected supervisor request", w)
		}
	}
}

func TestLiveImplementationQueueCISupervision(t *testing.T) {
	q := newLiveQueueCI(t)
	observe := func(messages, decisions int) {
		t.Helper()
		q.capture(false)
		q.advance(messages, decisions)
	}
	observe(1, 0)
	q.turn("lead-received-failure")
	observe(1, 0)
	q.checks[1].Status = domain.PRCheckPassed
	observe(1, 1)
	q.turn("follow-up")
	observe(1, 1)
	q.checks[0].Details = "job-2"
	observe(2, 1) // An already settled rerun belongs to the lead alone.
	q.checks[0].Details, q.checks[1].Status = "job-3", domain.PRCheckQueued
	observe(3, 1)
	q.checks[1].Status = domain.PRCheckPassed
	observe(3, 2)
}

func TestLiveQueueCISettlesBeforeLeadDelivery(t *testing.T) {
	for _, scenario := range []string{"before dispatch", "before checkpoint"} {
		t.Run(scenario, func(t *testing.T) {
			q := newLiveQueueCI(t)
			q.capture(false)
			q.checks[1].Status = domain.PRCheckPassed
			if scenario == "before dispatch" {
				q.capture(false)
			} else {
				// The host can also dispatch between the observer's write
				// of the settled checks and its workflow capture.
				h := q.h
				must(t, h.Store.WriteSCMObservation(h.ctx, q.pr, q.checks, nil, nil, nil, ports.ReviewWritePreserve))
			}
			q.advance(1, 0)
			q.pr.Title = "Updated title"
			q.capture(false)
			q.advance(1, 0)
			// A later sibling rerun cannot turn a late delivery into an
			// early one for the same failure.
			q.checks[1].Status = domain.PRCheckQueued
			q.capture(false)
			q.advance(1, 0)
			q.checks[1].Status = domain.PRCheckPassed
			q.capture(false)
			q.advance(1, 0)
		})
	}
}

func TestLiveQueueCISettlesDuringInputPrompt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state domain.ActivityState
		rerun bool
	}{
		{"blocked", domain.ActivityBlocked, false},
		{"waiting_input", domain.ActivityWaitingInput, false},
		{"replaced failure", domain.ActivityBlocked, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := newLiveQueueCI(t)
			h := q.h
			activity := func(next domain.ActivityState) {
				t.Helper()
				_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = next
					return true, nil
				})
				must(t, err)
				q.sessions.current.Activity.State = next
			}
			q.capture(false)
			q.advance(1, 0)
			activity(tc.state)
			if tc.rerun {
				q.checks[0].Details = "job-2"
			}
			q.checks[1].Status = domain.PRCheckPassed
			q.capture(false)
			q.advance(1, 0)
			decision, _ := lifecycle.CIRetryDecision(h.view().State.Subjects, q.sessions.current.PRs[0])
			if got, want := decision != "", !tc.rerun; got != want {
				t.Fatalf("retry ready during prompt = %v, want %v", got, want)
			}
			// The observer has acknowledged the listing. No new SCM event
			// accompanies the transition back to idle.
			activity(domain.ActivityIdle)
			if tc.rerun {
				q.advance(2, 0)
			} else {
				q.advance(1, 1)
			}
		})
	}
}

func TestLiveQueueCIClaimBeforeFirstPoll(t *testing.T) {
	for _, scenario := range []string{"running", "queued", "shadowed", "settled"} {
		t.Run(scenario, func(t *testing.T) {
			q := newLiveQueueCI(t)
			h := q.h
			switch scenario {
			case "queued":
				q.checks[1].Status = domain.PRCheckQueued
			case "shadowed":
				q.checks[1].Details = "test-1"
				q.checks = append(q.checks, domain.PullRequestCheck{Name: "test", Status: domain.PRCheckPassed, CommitHash: "A", Details: "test-2"})
			case "settled":
				// A check omitted from the claim can linger in the display
				// rows. It cannot establish that the claim had a pending job.
				stale := []domain.PullRequestCheck{{Name: "obsolete", CommitHash: "A", Status: domain.PRCheckQueued}}
				must(t, h.Store.WriteSCMObservation(h.ctx, q.pr, stale, nil, nil, nil, ports.ReviewWritePreserve))
				q.checks[1].Status = domain.PRCheckPassed
			}
			q.sessions.current.PRs = []domain.PRFacts{{URL: q.pr.URL, Number: q.pr.Number, HeadSHA: q.pr.HeadSHA, CI: q.pr.CI}}
			q.pr.ReviewObservedAt = h.now
			_, err := h.Store.ClaimPR(h.ctx, q.pr, q.checks, nil, nil, nil, ports.ReviewWriteReplace, false)
			must(t, err)
			// The host can deliver from the claim before any live capture.
			q.advance(1, 0)
			q.checks[1].Status = domain.PRCheckPassed
			q.capture(false)
			if scenario == "settled" {
				q.advance(1, 0)
			} else {
				q.advance(1, 1)
			}
		})
	}
}

func TestLiveQueueCIReplayRequiresCompleteSettlement(t *testing.T) {
	for _, scenario := range []string{"duplicate job names", "partial"} {
		t.Run(scenario, func(t *testing.T) {
			q := newLiveQueueCI(t)
			if scenario == "duplicate job names" {
				q.checks[1].Details = "test-1"
				q.checks = append(q.checks, domain.PullRequestCheck{Name: "test", Status: domain.PRCheckPassed, CommitHash: "A", Details: "test-2"})
			}
			q.capture(false)
			q.advance(1, 0)
			q.checks[1].Status = domain.PRCheckPassed
			if scenario == "partial" {
				// Even when the stored rows all look terminal, a newer
				// truncated provider listing suspends the ready decision.
				q.capture(false)
				q.capture(true)
				q.advance(1, 0)
			}
			q.capture(false)
			// A review-only write must retain the settled provider listing.
			must(t, q.h.Store.WriteSCMObservation(q.h.ctx, q.pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			q.advance(1, 1)
		})
	}
}

func TestLiveQueueCIRechecksClaimedNotice(t *testing.T) {
	for _, rerun := range []string{"pending sibling", "new failure", "new sibling attempt", "shadowed sibling", "partial", "same checks reordered"} {
		t.Run(rerun, func(t *testing.T) {
			q := newLiveQueueCI(t)
			h := q.h
			q.capture(false)
			q.advance(1, 0)
			q.checks[1].Status = domain.PRCheckPassed
			q.capture(false)
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := q.host.receiver(h.ctx, owner)
			must(t, err)
			o, err := a.Candidates(h.ctx, h.view(), "retry")
			must(t, err)
			h.observe(o)
			must(t, h.Sweep(h.ctx, nil))
			claim := h.claim("ao.notifySupervisor")
			// The observer commits the new checks before capturing workflow facts.
			switch rerun {
			case "pending sibling":
				q.checks[1].Status = domain.PRCheckQueued
			case "new failure":
				q.checks[0].Details = "job-2"
			case "new sibling attempt":
				q.checks[1].Details = "test-2"
			case "shadowed sibling":
				q.checks = append([]domain.PullRequestCheck{{Name: "test", CommitHash: "A", Status: domain.PRCheckInProgress, Details: "other"}}, q.checks...)
			case "partial":
				q.pr.CICheckEvidence = domain.PartialCIChecks
				q.checks = nil
			case "same checks reordered":
				q.checks[0], q.checks[1] = q.checks[1], q.checks[0]
			}
			must(t, h.Store.WriteSCMObservation(h.ctx, q.pr, q.checks, nil, nil, nil, ports.ReviewWritePreserve))
			r := a.Execute(h.ctx, claim)
			requests, err := h.Store.ListCoordinationWorkByCaller(h.ctx, q.supervisor, 50)
			must(t, err)
			if rerun == "same checks reordered" {
				if r.NotAccepted || len(requests) != 1 {
					t.Fatal("reordering invalidated settlement", r, requests)
				}
			} else if !r.NotAccepted || len(requests) != 0 {
				t.Fatal("stale retry notice accepted", r, requests)
			}
		})
	}
}

func TestLiveQueueCITransferRequiresCurrentLeadReceipt(t *testing.T) {
	q := newLiveQueueCI(t)
	h := q.h
	old, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: q.item.ProjectID, Kind: domain.KindWorker, Harness: domain.HarnessCodex, AutoInjectCI: true, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	pr := q.pr
	pr.SessionID = old.ID
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, q.checks, nil, nil, nil, ports.ReviewWritePreserve))
	pr, _, err = h.Store.GetPR(h.ctx, pr.URL)
	must(t, err)
	sample := scm.RecordedObservation(pr, q.checks)
	_, facts, err := q.host.Lifecycle.SCMFacts(h.ctx, old.ID, sample, nil)
	must(t, err)
	if len(facts) != 1 || facts[0].Name != "ao.ciFailure" {
		t.Fatal("expected original CI failure", facts)
	}
	must(t, q.host.Lifecycle.SendReaction(h.ctx, old.ID, sample, facts[0]))
	outcome, err := h.Store.ClaimPR(h.ctx, q.pr, q.checks, nil, nil, nil, ports.ReviewWritePreserve, true)
	must(t, err)
	if outcome.PreviousOwner != old.ID {
		t.Fatal("expected transfer", outcome)
	}
	q.capture(false)
	q.advance(1, 0)
	q.checks[1].Status = domain.PRCheckPassed
	q.capture(false)
	q.advance(1, 0)
	// The new lead's own delivery can still arm a later decision.
	q.checks[0].Details, q.checks[1].Status = "job-2", domain.PRCheckQueued
	q.capture(false)
	q.advance(2, 0)
	q.checks[1].Status = domain.PRCheckPassed
	q.capture(false)
	q.advance(2, 1)
}

func TestLiveImplementationQueue(t *testing.T) {
	for _, merge := range []bool{false, true} {
		t.Run(map[bool]string{true: "auto", false: "manual"}[merge], func(t *testing.T) {
			fixture := newLiveQueue(t, merge, uninterrupted)
			h, host, lead, item, sessions := fixture.h, fixture.host, fixture.lead, fixture.item, fixture.sessions
			key := domain.WorkQueueLeadRequestID(item.ID)
			waiting, err := h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{ID: "waiting", LaneID: item.LaneID, ProjectID: item.ProjectID, CreationHash: "second", Prompt: "Wait for delivery", Settings: domain.WorkQueueSettings{Lead: item.Settings.Lead, Mode: item.Settings.Mode, TaskAgents: []domain.AgentPreset{}}, CreatedAt: h.now})
			must(t, err)
			checkLane := func(released bool) {
				t.Helper()
				next, claimed, err := h.Store.ClaimWorkQueueItem(h.ctx, item.ProjectID, "second-attempt", "second-dispatch", h.now)
				must(t, err)
				if claimed != released || claimed && next.ID != waiting.ID {
					t.Fatal("second admission", claimed, next.ID)
				}
			}
			checkLane(false)
			must(t, h.Store.FinishCoordinationWork(h.ctx, key, "completed", "", "", h.now))
			pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", UpdatedAt: h.now, CI: domain.CIPassing}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			sessions.current.KanbanColumn = domain.KanbanReady
			sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: "A", CI: domain.CIPassing}}
			sessions.current.StatusReadiness = "ready"
			provider := &providerGuard{t: t}
			host.Merge.Runtime.Merger = provider
			if merge {
				advanceLive(h, host)
				if provider.calls != 1 {
					t.Fatal("guarded provider mutation missing", h.view().State.Failures)
				}
				waiting, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
				must(t, err)
				if waiting.State != "in_progress" {
					t.Fatal("provider result released lane")
				}
				checkLane(false)
				pr.Merged, pr.Closed = true, true
				sessions.current.PRs[0].Merged, sessions.current.PRs[0].Closed = true, true
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
				for range 2 {
					must(t, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(pr, nil)))
				}
				notes, err := h.Store.ListNotifications(h.ctx, domain.NotificationListAll, time.Now().AddDate(1, 0, 0), "", 10)
				must(t, err)
				if len(notes) != 1 || notes[0].Type != domain.NotificationPRMerged {
					t.Fatal("expected one merge notification", notes)
				}
			}
			var calls int
			host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			for range 3 {
				advanceLive(h, host)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			receipts := 0
			for _, s := range h.view().Signals {
				if s.Receipt != "" {
					receipts++
				}
			}
			if saved.Outcome != "completed" || receipts != 1 || lead.sends != 1 {
				t.Fatal("delivery", saved.Outcome, receipts, lead.sends, h.view().State.Failures)
			}
			if merge && (calls != 1 || h.view().State.Outcome != "success") || !merge && (calls != 0 || h.view().State.Outcome != "") {
				t.Fatal("settlement", calls, h.view().State.Outcome)
			}
			checkLane(true)
			// Return the lane before testing the original task's later PR cycle.
			next, _, err := h.Store.GetWorkQueueItem(h.ctx, waiting.ID)
			must(t, err)
			next.State, next.Phase, next.Outcome, next.CompletedAt = "completed", "completed", "cancelled", &h.now
			must(t, h.Store.UpdateWorkQueueItem(h.ctx, next))
			if !merge {
				runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
				advanceLive(h, host)
			}
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			_, err = taskworkflow.New(h.Store, inert{}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, ExpectedRevision: task.Revision, RequestID: "reopen", Command: domain.TaskReopen})
			must(t, err)
			old := h.id
			pr.Number, pr.HeadSHA, pr.URL, pr.Merged, pr.Closed = 2, "B", "https://github.com/a/b/pull/2", false, false
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			sessions.current.PRs = append(sessions.current.PRs, domain.PRFacts{URL: pr.URL, Number: 2, HeadSHA: "B"})
			sessions.current.KanbanColumn = domain.KanbanBuilding
			if !merge {
				advanceLive(h, host)
				current := h.view()
				after, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
				must(t, err)
				if h.id == old || current.State.Context["assign"] != false || lead.sends != 1 || after.Revision != saved.Revision || after.State != "completed" || current.State.Subjects["pr/"+pr.URL].Identity != "B" {
					t.Fatal("manual monitoring lost or lane changed", current.State.Subjects)
				}
				for _, sig := range current.Signals {
					if sig.Offered || sig.Receipt != "" {
						t.Fatal("duplicate delivery")
					}
				}
				return
			}
			ok, err := h.Store.ReopenWorkQueueItemForPR(h.ctx, saved, fixture.generation, h.now)
			must(t, err)
			if !ok {
				t.Fatal("lane was not reacquired")
			}
			advanceLive(h, host)
			view := h.view()
			if h.id.ID == old.ID || view.State.Context["assign"] != false || lead.sends != 1 || !strings.Contains(view.State.Inputs["prompt"].(string), "saved test") {
				t.Fatal("follow-up lost pinned inputs or repeated assignment")
			}

		})
	}
}

func TestQueuedImplementationNativeReview(t *testing.T) {
	for _, autoMerge := range []bool{false, true} {
		merge := map[bool]string{true: "on", false: "off"}[autoMerge]
		for _, reviewer := range []domain.ReviewerHarness{"", domain.ReviewerClaudeCode} {
			t.Run("merge-"+merge+"/review-"+string(reviewer), func(t *testing.T) {
				f := launchQueueWithReviewer(t, autoMerge, uninterrupted, "", "", reviewer)
				h := f.h
				must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(f.item.ID), "completed", "", "", h.now))
				h.now = h.now.Add(2 * time.Minute)
				pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", UpdatedAt: h.now, CI: domain.CIPassing}
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
				f.sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: "A", CI: domain.CIPassing}}
				sink, launcher := &feedbackSink{}, &nativeLauncher{}
				var host *Host
				for range 2 {
					h.restart()
					host = liveHost(h, f.sessions, sink, launcher)
					h.Reviewers = host.Review.TaskReviewerSettings
					advanceLive(h, host)
					view, err := h.InspectRun(h.ctx, h.id.Root, nil)
					must(t, err)
					settings := strings.Join(view.Selection, " ")
					if view.WorkflowRef != implementation || !strings.Contains(settings, "Auto Merge "+merge) || strings.Contains(settings, "Auto Review on") != (reviewer != "") || reviewer != "" && !strings.Contains(settings, "Primary reviewer · claude-code") {
						t.Fatal(view.WorkflowRef, settings)
					}
				}
				expected := 0
				if reviewer != "" {
					expected = 1
				}
				if launcher.launches != expected || f.lead.sends != 1 || sink.messages != 0 || len(sink.inputs) != 0 {
					t.Fatalf("reviews=%d lead=%d corrections=%v failures=%v", launcher.launches, f.lead.sends, sink.inputs, h.view().State.Failures)
				}

				if reviewer == "" {
					_, err := host.Review.TriggerRequested(h.ctx, h.id.Root, reviews.TriggerRequest{Harness: domain.ReviewerClaudeCode})
					must(t, err)
					advanceLive(h, host)
					runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
					must(t, err)
					if len(runs) != 1 || runs[0].TriggerSource != domain.ReviewTriggerManual || launcher.launches != 1 {
						t.Fatal("expected exactly one manual review", launcher.launches)
					}
				}
			})
		}
	}
}

func TestLiveImplementationWithoutCompletionHandler(t *testing.T) {
	h := fixture(t, implementation, false)
	const ref = "team.no-completion@1"
	doc, err := flow.Import(flow.Implementation)
	must(t, err)
	doc.Fields["id"] = ref
	doc.Fields["watch"] = slices.DeleteFunc(doc.Fields["watch"].([]any), func(raw any) bool {
		return raw.(flow.Record)["event"] == "ao.completionCandidate"
	})
	_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: doc.Canonical()})
	must(t, err)
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Harness: "codex"})
	must(t, err)
	p, err := flow.Recompile(launch.Graph, launch.Snapshot)
	must(t, err)
	if p.Observes("ao.completionCandidate") {
		t.Fatal("unexpected completion handler")
	}
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	lead := &leadReceiver{onInput: func() {}}
	host.Sessions = lead
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", true))
	for range 2 {
		advanceLive(h, host)
	}
	if lead.calls != 1 || len(h.view().State.Failures) > 0 {
		t.Fatal(lead.calls, h.view().State.Failures)
	}
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

// Exercise the original approved bytes through queue preflight, dispatch,
// a crash after acceptance, and receipt recovery. No library reconstruction.
func TestWorkflowPreAgentsQueueRecovery(t *testing.T) {
	h := fixture(t, implementation, false)
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	_, err = h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{
		ProjectID: "project", ID: "item", LaneID: "lane", CreationHash: "hash", Prompt: "saved test", CreatedAt: h.now,
		Settings: domain.WorkQueueSettings{TaskType: domain.TaskImplementation, WorkflowRef: implementation,
			Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}},
			Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}})
	must(t, err)
	const digest = "09faa175386da785985b7c8bc23c0438737fa44f111805800593fc29b6e96790"
	raw, err := os.ReadFile("../../workflow/testdata/pre-agents.json")
	must(t, err)
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(t, err)
	_, err = db.Exec("INSERT INTO workflow_snapshots VALUES(?,?)", digest, string(raw))
	must(t, err)
	_, err = db.Exec("UPDATE work_queue_items SET settings_json=json_set(settings_json,'$.workflowSnapshot',?) WHERE id='item'", digest)
	must(t, err)
	must(t, db.Close())
	h.restart()
	live := admitTestQueue(h, q, false, afterAcceptance, nil)
	h.now = h.now.Add(lease + time.Second)
	for range 3 {
		advanceLive(h, live.host)
	}
	if len(h.view().Commands) != 0 || live.lead.sends != 1 || live.item.Settings.WorkflowSnapshot != digest {
		t.Fatal("lost or replayed pinned assignment")
	}
}
