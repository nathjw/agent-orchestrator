package workqueue

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type readySessions struct {
	queueSessions
	task domain.Session
}

func (s readySessions) Get(context.Context, domain.SessionID) (domain.Session, error) {
	return s.task, nil
}

type readyStore struct {
	runtimeStore
	requests         []domain.CoordinationWork
	agents           []domain.SessionRecord
	reviews          []domain.CurrentHeadReviewRun
	settled          bool
	hasTurns         bool
	paused           bool
	planningAccepted bool
	reviewDelivered  bool
}

func (s readyStore) GetTaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, bool, error) {
	now := time.Now()
	if s.reviewDelivered {
		return domain.TaskWorkflow{Lifecycle: domain.TaskOpen, ReviewRequests: []domain.ReviewRequest{{Status: "completed", Result: &domain.ReviewRun{Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested}}}}, true, nil
	}
	if s.planningAccepted {
		return domain.TaskWorkflow{Lifecycle: domain.TaskCompleted, CompletionReason: "accepted", CompletedAt: &now}, true, nil
	}
	return domain.TaskWorkflow{Lifecycle: domain.TaskOpen}, true, nil
}
func (s readyStore) ListWorkQueueOwnedRequests(context.Context, string) ([]domain.CoordinationWork, error) {
	return s.requests, nil
}
func (s readyStore) ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error) {
	return s.agents, nil
}
func (s readyStore) ListWorkSettlementSessions(context.Context, domain.ProjectID, domain.SessionID, []domain.SessionID) ([]workflow.SettlementSession, error) {
	var rows []workflow.SettlementSession
	for _, r := range s.agents {
		rows = append(rows, workflow.SettlementSession{
			ID: r.ID, ProjectID: r.ProjectID, Kind: r.Kind, TaskParentID: r.TaskParentID, IsTerminated: r.IsTerminated,
			TaskAgentLocked: r.TaskAgentLocked, TaskAgentArchived: r.TaskAgentArchived, Mode: r.Mode,
			Activity: r.Activity.State, Checkpoint: r.Metadata.ConversationCheckpointUnsettled,
		})
	}
	return rows, nil
}
func (s readyStore) ListCurrentHeadReviewRunsForSession(context.Context, domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	return s.reviews, nil
}
func (s readyStore) ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error) {
	return domain.ConversationRecord{ID: "conv"}, nil
}
func (s readyStore) LatestVisibleUserTurnSettled(context.Context, string, domain.SessionID) (bool, error) {
	return s.settled, nil
}
func (s readyStore) HasConversationTurns(context.Context, string) (bool, error) {
	return s.hasTurns, nil
}

func TestWorkflowDocumentReadiness(t *testing.T) {
	item := domain.WorkQueueItem{ID: "item", LeadSessionID: "lead", OrchestratorID: "supervisor", Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning, WorkflowRef: "team.specification@1"}}
	lead := domain.SessionRecord{ID: "lead", TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat}
	sessions := readySessions{task: domain.Session{SessionRecord: lead}}
	now := time.Now()
	for _, tc := range []struct {
		name   string
		change func(*readyStore)
		want   bool
	}{
		{"untouched", func(*readyStore) {}, true},
		{"unsettled or hidden turn", func(st *readyStore) { st.hasTurns = true }, false},
		{"uncertain dispatch", func(st *readyStore) { st.requests[0].DispatchStartedAt = &now }, false},
		{"pending child work", func(st *readyStore) { st.requests = append(st.requests, domain.CoordinationWork{Phase: "pending"}) }, false},
		{"unsettled child", func(st *readyStore) {
			st.agents = append(st.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", Mode: domain.SessionModeChat})
		}, false},
		{"missing acceptance", func(st *readyStore) { st.planningAccepted = false }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := readyStore{planningAccepted: true, agents: []domain.SessionRecord{lead}, requests: []domain.CoordinationWork{{ID: domain.WorkQueueLeadRequestID(item.ID), Operation: "spawn", CallerSessionID: item.OrchestratorID, TargetSessionID: lead.ID, Phase: "finished", Outcome: "completed"}}}
			tc.change(&st)
			runtime := SessionRuntime{Store: st, Sessions: sessions}
			got, err := runtime.Ready(t.Context(), item)
			if err != nil || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}

func (s readyStore) CooperativePauseActive(context.Context, domain.SessionID) (bool, error) {
	return s.paused, nil
}
func TestReadyRequiresTaskPRReviewAndSettledOwnedWork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*readySessions, *readyStore)
		want   bool
	}{
		{"explicit checkpoint pause", func(_ *readySessions, s *readyStore) { s.paused = true }, false},
		{"task on hold", func(s *readySessions, _ *readyStore) { s.task.TaskLifecycle = domain.TaskOnHold }, false},
		{"cost limit reached", func(s *readySessions, _ *readyStore) { s.task.TaskCostLimitReached = true }, false},
		{"approved current head", func(*readySessions, *readyStore) {}, true},
		{"no PR is not ready", func(s *readySessions, _ *readyStore) { s.task.PRs = nil }, false},
		{"building", func(s *readySessions, _ *readyStore) { s.task.KanbanColumn = domain.KanbanBuilding }, false},
		{"review not yet reported", func(_ *readySessions, s *readyStore) { s.reviews = nil }, false},
		{"different reviewer", func(_ *readySessions, s *readyStore) { s.reviews[0].Harness = domain.ReviewerCodex }, false},
		{"changes requested", func(_ *readySessions, s *readyStore) { s.reviews[0].Verdict = domain.VerdictChangesRequested }, false},
		{"child request active", func(_ *readySessions, s *readyStore) { s.requests[0].Phase = "running" }, false},
		{"callback not accepted", func(_ *readySessions, s *readyStore) { s.requests[0].WakeState = "pending" }, false},
		{"native checkpoint unresolved", func(s *readySessions, _ *readyStore) { s.task.Metadata.ConversationCheckpointUnsettled = true }, false},
		{"extra agent still working", func(_ *readySessions, s *readyStore) {
			s.agents = append(s.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", Activity: domain.Activity{State: domain.ActivityActive}})
		}, false},
		{"queued chat input", func(_ *readySessions, s *readyStore) { s.agents[0].Mode = domain.SessionModeChat; s.settled = false }, false},
		{"planning completes without PR", func(s *readySessions, st *readyStore) {
			s.task.TaskType = domain.TaskPlanning
			s.task.TaskLifecycle = domain.TaskCompleted
			st.planningAccepted = true
			s.task.PRs = nil
		}, true},
		{"planning stays open until accepted", func(s *readySessions, st *readyStore) { s.task.TaskType = domain.TaskPlanning; s.task.PRs = nil }, false},
		{"review-only releases lane after result", func(s *readySessions, st *readyStore) {
			s.task.TaskType = domain.TaskPRReview
			s.task.TaskLifecycle = domain.TaskOpen
			st.reviewDelivered = true
		}, true},
		{"review-only stays open after approval", func(s *readySessions, st *readyStore) { s.task.TaskType = domain.TaskPRReview }, false},
		{"auto review disabled", func(s *readySessions, st *readyStore) { s.task.AutoReviewEnabled = false; st.reviews = nil }, true},
		{"already merged still waits for children", func(s *readySessions, st *readyStore) {
			s.task.Status = domain.StatusMerged
			st.requests[0].Phase = "running"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerClaudeCode}, StatusReadiness: "ready", KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "https://github.com/example/repo/pull/1"}}}}
			st := readyStore{requests: []domain.CoordinationWork{{ID: "request", Phase: "finished", Outcome: "completed", WakeState: "accepted"}}, agents: []domain.SessionRecord{{ID: "lead", Mode: domain.SessionModeTUI}}, reviews: []domain.CurrentHeadReviewRun{{PRURL: sessions.task.PRs[0].URL, Harness: domain.ReviewerClaudeCode, Status: domain.ReviewRunDelivered, Verdict: domain.VerdictApproved}}, settled: true}
			tc.change(&sessions, &st)
			runtime := SessionRuntime{Sessions: sessions, Store: st}
			got, err := runtime.Ready(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead"})
			if err != nil || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}

type resumeSessions struct {
	queueSessions
	resumed int
	started int
	caller  domain.SessionID
}

func (s *resumeSessions) SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error) {
	s.started++
	return domain.Session{SessionRecord: domain.SessionRecord{ID: s.caller}, StatusReadiness: "ready"}, nil
}
func (s *resumeSessions) Get(_ context.Context, id domain.SessionID) (domain.Session, error) {
	return domain.Session{SessionRecord: domain.SessionRecord{ID: id}, StatusReadiness: "ready"}, nil
}
func (s *resumeSessions) ResumeAgent(_ context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	s.resumed++
	return sessionsvc.ResumeAgentOutcome{Session: domain.Session{SessionRecord: domain.SessionRecord{ID: id}}}, nil
}

type resumeStore struct {
	runtimeStore
	snapshot domain.WorkQueuePause
	rows     []domain.SessionRecord
	requests []domain.CoordinationWork
	cleared  bool
}

func (s *resumeStore) GetTaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, bool, error) {
	return domain.TaskWorkflow{Lifecycle: domain.TaskOpen}, true, nil
}
func (s *resumeStore) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	return domain.WorkQueueItem{}, false, nil
}
func (s *resumeStore) GetWorkQueuePause(context.Context, string) (domain.WorkQueuePause, bool, error) {
	return s.snapshot, true, nil
}
func (s *resumeStore) ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error) {
	return s.rows, nil
}
func (s *resumeStore) ListWorkQueueOwnedRequests(context.Context, string) ([]domain.CoordinationWork, error) {
	return s.requests, nil
}
func (s *resumeStore) ListInterruptedSessions(context.Context, []domain.SessionID) (map[domain.SessionID]bool, error) {
	return map[domain.SessionID]bool{}, nil
}
func (s *resumeStore) GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error) {
	return domain.CoordinationWork{}, false, nil
}
func (s *resumeStore) ClearWorkQueuePause(context.Context, string) error {
	s.cleared = true
	return nil
}
func TestResumeDoesNotReplayLiveOrCompletedTerminalWork(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		exited, completedAfter bool
		wantInputs             int
	}{{"adopt a live native turn", false, false, 0}, {"completed while daemon detached", true, true, 0}, {"explicit stop interrupted untracked native work", true, false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			sessions := &resumeSessions{caller: coordinationActor(t, st)}
			lead := coordinationActor(t, st)
			now := time.Now().UTC()
			activity := domain.ActivityActive
			if tc.exited {
				activity = domain.ActivityExited
			}
			store := &resumeStore{snapshot: domain.WorkQueuePause{CapturedAt: now, Agents: []domain.SessionID{lead}, Active: []domain.SessionID{lead}}, rows: []domain.SessionRecord{{ID: lead, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: activity}}}}
			if tc.completedAfter {
				done := now.Add(time.Second)
				store.requests = []domain.CoordinationWork{{ID: "completed", TargetSessionID: lead, Phase: "finished", Outcome: "completed", CompletedAt: &done}}
			}
			runtime := SessionRuntime{Sessions: sessions, Store: store, Coordination: coordination.New(coordination.Deps{Store: st})}
			if err := runtime.Resume(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: lead, Settings: domain.WorkQueueSettings{WorkflowRef: domain.ImplementationWorkflow, WorkflowSnapshot: "approved"}}, 2); err != nil {
				t.Fatal(err)
			}
			requests, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
			if err != nil || len(requests) != tc.wantInputs || !store.cleared {
				t.Fatal("native work was replayed or its continuation lost", len(requests), err, store.cleared)
			}
		})
	}
}

func TestResumeRejectsUncertainDeliveryBeforeStartingAnyController(t *testing.T) {
	sessions := &resumeSessions{}
	store := &resumeStore{requests: []domain.CoordinationWork{{ID: "uncertain", Phase: "finished", Outcome: "delivery_unknown"}}}
	runtime := SessionRuntime{Sessions: sessions, Store: store}
	err := runtime.Resume(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead", Settings: domain.WorkQueueSettings{WorkflowRef: domain.ImplementationWorkflow, WorkflowSnapshot: "approved"}}, 2)
	if err == nil || !strings.Contains(err.Error(), "uncertain delivery") || sessions.started != 0 || sessions.resumed != 0 {
		t.Fatal("uncertain work was replayed", err, sessions.started, sessions.resumed)
	}
}

func TestStartedNoticeIsInformationalAndDurable(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	coord := coordination.New(coordination.Deps{Store: st})
	rt := SessionRuntime{Store: st, Coordination: coord}
	item := domain.WorkQueueItem{ID: "item", ProjectID: "project with spaces", Title: "Saved work", LeadSessionID: "lead", OrchestratorID: coordinationActor(t, st)}
	if err := rt.NotifyStarted(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	w, found, err := st.GetCoordinationWork(t.Context(), "queue-started-item")
	if err != nil || !found {
		t.Fatal("missing FYI", w, err)
	}
	var input coordination.Input
	if err := json.Unmarshal([]byte(w.PayloadJSON), &input); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(input.Message, "Started queue item") || !strings.Contains(input.Message, "ao://sessions/project%20with%20spaces/lead") || strings.Contains(input.Message, "work-queue launch") || input.Spawn != nil || w.WakeState != "unavailable" || w.MessageMetadata.Intent != domain.MessageIntentProgress {
		t.Fatal("startup FYI requested work or lost its context", w, input)
	}
	if m := w.MessageMetadata; m.Workflow == nil || m.Workflow.State != "started" || m.Workflow.Title != item.Title || m.Workflow.Reason == "" || m.Subject == nil || m.Subject.SessionID != item.LeadSessionID || m.Subject.ProjectID != item.ProjectID {
		t.Fatalf("started notice lost display facts: %+v", m)
	}
	// Restarts retain the original bytes and receipt, even if the FYI failed.
	if err := st.FinishCoordinationWork(t.Context(), w.ID, "failed", "", "notice failed", time.Now()); err != nil {
		t.Fatal(err)
	}
	item.Title = "changed title"
	rt = SessionRuntime{Store: st, Coordination: coordination.New(coordination.Deps{Store: st})}
	if err := rt.NotifyStarted(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	again, _, err := st.GetCoordinationWork(t.Context(), w.ID)
	if err != nil || again.PayloadJSON != w.PayloadJSON || again.RequestHash != w.RequestHash || again.Outcome != "failed" {
		t.Fatal("notice retry changed its receipt", again, err)
	}
}

func TestLaunchUsesSavedTitleAndKeepsUntitledFallback(t *testing.T) {
	for _, tc := range []struct {
		name, title, want string
		harness           domain.AgentHarness
		memories          bool
	}{
		{"Claude Code", "Claude", "Claude", domain.HarnessClaudeCode, false},
		{"titled", "Cancel safely", "Cancel safely", domain.HarnessOpenCodeV2, true},
		{"full title", strings.Repeat("界", 120), strings.Repeat("界", 120), domain.HarnessOpenCodeV2, true},
		{"untitled", "", "Original prompt heading", domain.HarnessOpenCodeV2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			caller, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			// Retain the actual durable launch without starting a provider process.
			coord := coordination.New(coordination.Deps{Store: st, HoldWork: func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }})
			rt := SessionRuntime{Store: st, Coordination: coord}
			item := domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: caller.ID, Attachments: []domain.WorkQueueAttachment{{Path: "attachment-content.txt", Name: "spec.txt", Bytes: 4}}, Title: tc.title, Prompt: "Original prompt heading\nFull instructions", Settings: settingsFixture()}
			limit := int64(50)
			item.TaskGroupID = "feature"
			item.Settings.MaxCostUSD = &limit
			item.Settings.TaskType = domain.TaskPlanning
			item.Settings.RequestedOutput = "work_proposals"
			item.Settings.UseMemories = true
			item.Settings.Lead.Harness = tc.harness
			item.Settings.AutoReview = false
			item.Settings.AutoMerge = false
			work, err := rt.Launch(t.Context(), item)
			if err != nil {
				t.Fatal(err)
			}
			var input coordination.Input
			if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
				t.Fatal(err)
			}
			if input.Spawn == nil || input.Spawn.UseMemories == nil || *input.Spawn.UseMemories != tc.memories {
				t.Fatalf("wrong saved memory choice for %s", tc.harness)
			}
			if input.Spawn.TaskType != domain.TaskPlanning || input.Spawn.RequestedOutput != "work_proposals" || input.Spawn.DisplayName != tc.want || !input.Spawn.DisplayNameExplicit || !strings.HasPrefix(input.Spawn.Prompt, item.Prompt+"\n\n") {
				t.Fatal("launch lost title or brief", input.Spawn)
			}
			if !strings.Contains(input.Spawn.Prompt, domain.PlanningWorkflowInstructions) {
				t.Fatal("queue task message lost its saved planning workflow")
			}
			if input.Spawn.QueueGroupID != item.TaskGroupID {
				t.Fatal("lost group")
			}
			if input.Spawn.MaxCostUSD == nil || *input.Spawn.MaxCostUSD != limit {
				t.Fatalf("launch lost cost limit: %+v", input.Spawn)
			}
			if !strings.Contains(input.Spawn.Prompt, ".ao/attachments/attachment-1.txt") {
				t.Fatal("deferred prompt lost attachments", input.Spawn.Prompt)
			}
			item.Title = "Changed after acceptance"
			again, err := rt.Launch(t.Context(), item)
			if err != nil || again.PayloadJSON != work.PayloadJSON {
				t.Fatal("retry rewrote accepted launch", again, err)
			}
		})
	}
}

func coordinationActor(t *testing.T, st *sqlite.Store) domain.SessionID {
	t.Helper()
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeTUI, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return rec.ID
}

func TestFinishedLaunchNoticeToTerminatedCallerDoesNotHoldSettlement(t *testing.T) {
	s, st, _ := fixture(t)
	i := add(t, s, "held-launch-notice", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 2)
	i = read(t, s, i.ID)
	i.OrchestratorID, i.LeadSessionID = coordinationActor(t, st), coordinationActor(t, st)
	i.Phase, i.DispatchAccepted, i.ResumeGeneration = "running", true, view(t, s).Queue.Generation
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	caller, _, err := st.GetSession(t.Context(), i.OrchestratorID)
	if err != nil {
		t.Fatal(err)
	}
	caller.IsTerminated = true
	caller.Activity.State = domain.ActivityExited
	if err := st.UpdateSession(t.Context(), caller); err != nil {
		t.Fatal(err)
	}
	root := domain.WorkQueueLeadRequestID(i.ID)
	if _, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{
		ID: root, RequestHash: "launch", PayloadJSON: "{}", Operation: "spawn",
		CallerSessionID: i.OrchestratorID, TargetSessionID: i.LeadSessionID, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), root, "cancelled", "", "Caller stopped or became read-only before dispatch", time.Now()); err != nil {
		t.Fatal(err)
	}
	rt := SessionRuntime{Store: st}
	if settled, err := rt.settledOwnedWork(t.Context(), i); err != nil || !settled {
		t.Fatalf("finished launch notice held recovered work: settled=%v err=%v", settled, err)
	}
	saved, _, err := st.GetCoordinationWork(t.Context(), root)
	if err != nil || saved.Phase != "finished" || saved.Outcome != "cancelled" || saved.WakeState != "pending" || saved.CallerSessionID != caller.ID {
		t.Fatal("readiness changed the held completion notice", saved, err)
	}
	if saved, _, err := st.GetSession(t.Context(), caller.ID); err != nil || !saved.IsTerminated || saved.Activity.State != domain.ActivityExited {
		t.Fatal("readiness changed the stopped caller", saved, err)
	}
	// An ordinary result callback still belongs to the worker's execution.
	if _, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{
		ID: "worker-result", RequestHash: "result", PayloadJSON: "{}", Operation: "send",
		CallerSessionID: i.LeadSessionID, TargetSessionID: caller.ID, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), "worker-result", "completed", "result", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if settled, err := rt.settledOwnedWork(t.Context(), i); err != nil || settled {
		t.Fatalf("worker callback was treated as informational: settled=%v err=%v", settled, err)
	}
}

func TestStartedNoticeIsNotOwnedExecution(t *testing.T) {
	s, st, _ := fixture(t)
	i := add(t, s, "notice-ownership", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 2)
	i = read(t, s, i.ID)
	i.OrchestratorID, i.LeadSessionID = coordinationActor(t, st), coordinationActor(t, st)
	i.Phase, i.DispatchAccepted = "running", true
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	rt := SessionRuntime{Store: st, Coordination: coordination.New(coordination.Deps{Store: st})}
	if err := rt.NotifyStarted(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	id := "queue-started-" + i.ID
	if err := st.FinishCoordinationWork(t.Context(), id, "delivery_unknown", "", "FYI acceptance uncertain", time.Now()); err != nil {
		t.Fatal(err)
	}
	if failed, err := st.ListFailedWorkQueueInputs(t.Context(), i.ID); err != nil || len(failed) != 0 {
		t.Fatal("FYI failure became a task failure", failed, err)
	}
	if owned, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID); err != nil || len(owned) != 0 {
		t.Fatal("FYI receipt gates task readiness", owned, err)
	}
	if uncertain, err := st.UncertainWorkQueueInput(t.Context(), i.ID); err != nil || uncertain != "" {
		t.Fatal("FYI uncertainty gates task recovery", uncertain, err)
	}
}

func TestQueueNoticeDisplayContext(t *testing.T) {
	item := domain.WorkQueueItem{ID: "saved", Title: "Saved task", ProjectID: "project", LeadSessionID: "lead"}
	start := queueMessageMetadata(item, domain.MessageIntentTaskStartRequest, "start")
	if start.Workflow.State != "start_requested" {
		t.Fatal("request claims started")
	}
	followup := queueFollowupMetadata(item, "followup", "Review feedback still needs addressing")
	if followup.Workflow.State != "followup" || followup.Workflow.Reason != "Review feedback still needs addressing" || followup.Subject.SessionID != "lead" {
		t.Fatalf("followup=%+v", followup)
	}
}

type countingLeadSessions struct {
	readySessions
	reads int
}

func (s *countingLeadSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	s.reads++
	return s.readySessions.Get(ctx, id)
}

type countingLeadStore struct {
	readyStore
	reads int
}

func (s *countingLeadStore) ListCurrentHeadReviewRunsForSession(ctx context.Context, id domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	s.reads++
	return s.readyStore.ListCurrentHeadReviewRunsForSession(ctx, id)
}

func TestItemChecksReuseLeadOnlyWithinReadPass(t *testing.T) {
	sessions := &countingLeadSessions{}
	sessions.task = domain.Session{
		SessionRecord: domain.SessionRecord{ID: "lead", Activity: domain.Activity{State: domain.ActivityIdle}, AutoReviewEnabled: true},
		PRs:           []domain.PRFacts{{URL: "pr"}}, KanbanColumn: domain.KanbanReady,
	}
	store := &countingLeadStore{}
	store.reviews = []domain.CurrentHeadReviewRun{{PRURL: "pr", Status: domain.ReviewRunRunning}}
	runtime := SessionRuntime{Sessions: sessions, Store: store}
	item := domain.WorkQueueItem{ID: "item", LeadSessionID: "lead", Settings: domain.WorkQueueSettings{AutoMerge: true}}
	checks := &leadChecks{SessionRuntime: runtime}
	if ready, err := checks.MergeReady(t.Context(), item); err != nil || ready {
		t.Fatal(ready, err)
	}
	if ready, err := checks.Ready(t.Context(), item); err != nil || ready {
		t.Fatal(ready, err)
	}
	if p, err := checks.Progress(t.Context(), item); err != nil || p.State != "active" {
		t.Fatal(p, err)
	}
	if sessions.reads != 1 || store.reads != 1 {
		t.Fatalf("lead reads=%d review reads=%d", sessions.reads, store.reads)
	}
	// A new pass and the real provider guard must both see changed facts.
	store.reviews = nil
	sessions.task.AutoReviewEnabled = false
	for range 2 {
		fresh := &leadChecks{SessionRuntime: runtime}
		if ready, err := fresh.MergeReady(t.Context(), item); err != nil || !ready {
			t.Fatal(ready, err)
		}
	}
	if sessions.reads != 3 || store.reads != 3 {
		t.Fatalf("lead reads=%d review reads=%d", sessions.reads, store.reads)
	}
}
