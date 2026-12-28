package sessionmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionguard"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func workflowReviewFixture(t *testing.T) (*Manager, *sqlite.Store, *lifecycle.Manager, *fakeRuntime, domain.SessionRecord) {
	t.Helper()
	s := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: "mer", Path: t.TempDir(), Config: testRoleAgents(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, TerminateOnPRMerge: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	life := lifecycle.New(s, nil)
	rt := &fakeRuntime{}
	m := New(Deps{Store: s, Lifecycle: life, Runtime: rt, Workspace: &fakeWorkspace{path: t.TempDir()}, DataDir: t.TempDir(), Agents: fakeAgents{}, Messenger: &fakeMessenger{}, LookPath: func(string) (string, error) { return "/bin/true", nil }})
	life.SetCompletionTerminator(m)
	m.statusRecoveries[r.ID] = statusRecovery{}
	return m, s, life, rt, r
}

func completeFromDelivery(t *testing.T, m *Manager, id domain.SessionID) error {
	task, err := m.taskState(t.Context(), id)
	if err != nil {
		return err
	}
	_, err = m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: id, Command: domain.TaskComplete, Reason: "prs_settled", RequestID: uuid.NewString(), ExpectedRevision: task.Revision})
	return err
}

func TestMergeObservationRequiresCurrentAggregateAcceptance(t *testing.T) {
	m, s, life, _, r := workflowReviewFixture(t)
	pr := domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: r.ID, Number: 1, Provider: "github", Host: "github.com", Repo: "o/r", Merged: true, MergedAtProvider: time.Now().UTC().Add(-time.Hour), UpdatedAt: time.Now().UTC()}
	observe := func() error {
		t.Helper()
		if err := s.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
			t.Fatal(err)
		}
		if err := life.ApplyPRObservation(t.Context(), r.ID, ports.PRObservation{Fetched: true, Merged: true, URL: pr.URL}); err != nil {
			return err
		}
		task, _, err := s.GetTaskWorkflow(t.Context(), r.ID)
		if err != nil || task.Lifecycle != domain.TaskOpen {
			t.Fatal("observation independently completed task")
		}
		if err := completeFromDelivery(t, m, r.ID); err != nil {
			return err
		}
		_, err = m.ArchiveCompletedDelivery(t.Context(), r.ID)
		return err
	}
	state := func(want domain.TaskLifecycle) {
		t.Helper()
		if want == domain.TaskArchived {
			if err := m.WaitBackgroundWorkers(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		task, _, err := s.GetTaskWorkflow(t.Context(), r.ID)
		if err != nil || task.Lifecycle != want || task.Operation != nil {
			t.Fatalf("task=%+v err=%v", task, err)
		}
	}
	if err := observe(); err != nil {
		t.Fatal(err)
	}
	state(domain.TaskArchived)
	if _, err := m.RestoreWithMode(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.ReopenTaskForResume(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	if err := observe(); !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
		t.Fatalf("old delivery: %v", err)
	}
	state(domain.TaskOpen)
	// Explicit resume has recreated the parent's shared checkout.
	workspace := t.TempDir()
	if _, err := s.MutateSessionRecord(t.Context(), r.ID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.WorkspacePath = workspace
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "mer", TaskParentID: r.ID, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive, LastActivityAt: time.Now().UTC()}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	m.statusRecoveries[child.ID] = statusRecovery{}
	pr.URL, pr.Number, pr.MergedAtProvider = "https://github.com/o/r/pull/2", 2, time.Now().UTC().Add(time.Second)
	if err := observe(); !errors.Is(err, ErrTaskNotSafelyCompleted) {
		t.Fatalf("active child: %v", err)
	}
	state(domain.TaskOpen)
	if _, err := s.MutateSessionRecord(t.Context(), child.ID, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityExited
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := observe(); err != nil {
		t.Fatal(err)
	}
	state(domain.TaskArchived)
}

func TestWorkflowStopsAlreadyReapedTerminalChild(t *testing.T) {
	for _, sweep := range []bool{false, true} {
		t.Run(map[bool]string{false: "archive", true: "completion sweep"}[sweep], func(t *testing.T) {
			m, s, _, rt, r := workflowReviewFixture(t)
			rt.outputErr = errors.New("terminal no longer exists")
			child, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "mer", TaskParentID: r.ID, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, IsTerminated: true, TaskAgentLocked: true, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: time.Now().UTC()}, Metadata: domain.SessionMetadata{RuntimeHandleID: "reaped-child", RuntimeLaunchID: "reaped-launch"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			m.statusRecoveries[child.ID] = statusRecovery{}
			want := domain.TaskArchived
			if sweep {
				pr := domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: r.ID, Number: 1, Provider: "github", Host: "github.com", Repo: "o/r", Merged: true, MergedAtProvider: time.Now(), UpdatedAt: time.Now()}
				if err := s.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
					t.Fatal(err)
				}
				err = completeFromDelivery(t, m, r.ID)
				want = domain.TaskCompleted
			} else {
				_, err = m.Kill(t.Context(), r.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			task, _, err := s.GetTaskWorkflow(t.Context(), r.ID)
			if err != nil || task.Lifecycle != want || task.Operation != nil {
				t.Fatalf("task=%+v err=%v", task, err)
			}
			if rt.outputCalls != 0 || rt.destroyed != 1 {
				t.Fatalf("history reads=%d destroy confirmations=%d", rt.outputCalls, rt.destroyed)
			}
		})
	}
}

func TestPromptFailureRollbackPreservesConclusiveStop(t *testing.T) {
	for _, stopFails := range []bool{false, true} {
		t.Run(map[bool]string{false: "confirmed", true: "uncertain"}[stopFails], func(t *testing.T) {
			m, s, _, rt, _ := workflowReviewFixture(t)
			m.agents = singleAgent{agent: afterStartAgent{recordingAgent: &recordingAgent{}}}
			m.messenger = sessionguard.New(s, &fakeMessenger{err: errors.New("prompt send failed")}, m.logger)
			m.messenger.SetInputLease(m)
			if stopFails {
				rt.destroyErr = errors.New("runtime stop unknown")
			}
			_, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{TaskType: domain.TaskPlanning, ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeTUI, Prompt: "work"})
			if !errors.Is(err, ErrSpawnDeliverPrompt) {
				t.Fatalf("spawn: %v", err)
			}
			rows, err := s.ListSessions(t.Context(), "mer")
			if err != nil || len(rows) != 2 {
				t.Fatalf("rows=%+v err=%v", rows, err)
			}
			r := rows[0]
			for _, row := range rows {
				if row.Metadata.Prompt == "work" {
					r = row
				}
			}
			if stopFails {
				if r.Metadata.RuntimeHandleID == "" || r.Metadata.RuntimeLaunchID == "" {
					t.Fatalf("uncertain stop lost runtime evidence: %+v", r.Metadata)
				}
				_, err = m.Kill(t.Context(), r.ID)
				task, _, readErr := s.GetTaskWorkflow(t.Context(), r.ID)
				if err == nil || readErr != nil || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
					t.Fatalf("unknown stop task=%+v err=%v read=%v", task, err, readErr)
				}
				rt.destroyErr = nil
				if _, err = m.ResumeTaskOperation(t.Context(), task.Operation.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				if r.Metadata.RuntimeHandleID != "" || r.Metadata.RuntimeLaunchID != "" {
					t.Fatalf("confirmed rollback retained obsolete generation: %+v", r.Metadata)
				}
				if _, err = m.Kill(t.Context(), r.ID); err != nil {
					t.Fatal(err)
				}
			}
			task, _, err := s.GetTaskWorkflow(t.Context(), r.ID)
			if err != nil || task.Lifecycle != domain.TaskArchived || task.Operation != nil {
				t.Fatalf("task=%+v err=%v", task, err)
			}
		})
	}
}

type pausedTaskWorkspace struct {
	*fakeWorkspace
	entered chan context.Context
	release chan struct{}
}

func (w *pausedTaskWorkspace) Create(ctx context.Context, cfg ports.WorkspaceConfig) (ports.WorkspaceInfo, error) {
	info, err := w.fakeWorkspace.Create(ctx, cfg)
	w.entered <- ctx
	<-w.release
	return info, err
}

func TestTaskArchiveDrainsAsyncProvisioningBeforeOwnership(t *testing.T) {
	m, s, _, _, _ := archiveChatFixture(t)
	close(s.proceed)
	ws := &pausedTaskWorkspace{fakeWorkspace: &fakeWorkspace{path: t.TempDir()}, entered: make(chan context.Context, 1), release: make(chan struct{})}
	m.workspace = ws
	deferred := deferredBackground(m)
	r, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat, Prompt: "queued opening work", Async: true})
	if err != nil {
		t.Fatal(err)
	}
	m.asyncChatSpawnsMu.Lock()
	run := m.asyncChatSpawns[r.ID]
	m.asyncChatSpawnsMu.Unlock()
	go (*deferred)[0]()
	workerCtx := <-ws.entered
	killCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { _, err := m.Kill(killCtx, r.ID); finished <- err }()
	select {
	case <-workerCtx.Done():
	case err := <-finished:
		t.Fatalf("archive returned before cancelling setup: %v", err)
	case <-killCtx.Done():
		t.Fatal("archive failed to cancel setup")
	}
	select {
	case err := <-finished:
		t.Fatalf("archive did not drain setup: %v", err)
	default:
	}
	task, _, err := s.GetTaskWorkflow(t.Context(), r.ID)
	if err != nil || task.Operation != nil {
		t.Fatalf("ownership claimed before rollback drained: %+v %v", task, err)
	}
	close(ws.release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	select {
	case <-run.done:
	default:
		t.Fatal("archive returned before provisioning ended")
	}
	rec, _, err := s.GetSession(t.Context(), r.ID)
	if err != nil || !rec.IsTerminated || rec.Metadata.WorkspacePath != "" || rec.ProvisionState.IsProvisioning() {
		t.Fatalf("archive=%+v err=%v", rec, err)
	}
	if ws.destroyed != 1 {
		t.Fatalf("workspace rollback count=%d", ws.destroyed)
	}
	task, _, err = s.GetTaskWorkflow(t.Context(), r.ID)
	if err != nil || task.Lifecycle != domain.TaskArchived || task.Operation != nil {
		t.Fatalf("task=%+v err=%v", task, err)
	}
}

func TestPRCompletionSweepOnlyIncludesImplementation(t *testing.T) {
	for _, typ := range []domain.TaskType{domain.TaskPlanning, domain.TaskImplementation, domain.TaskPRReview} {
		t.Run(string(typ), func(t *testing.T) {
			m, s, _, _, _ := workflowReviewFixture(t)
			now := time.Now()
			rec, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "mer", Kind: domain.KindWorker, TaskType: typ, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			m.statusRecoveries[rec.ID] = statusRecovery{}
			pr := domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: rec.ID, Number: 1, Provider: "github", Host: "github.com", Repo: "o/r", Merged: true, MergedAtProvider: now, UpdatedAt: now}
			if err = s.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
				t.Fatal(err)
			}
			candidates, err := s.ListTaskCompletionCandidates(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantCandidate := typ == domain.TaskImplementation
			if (len(candidates) == 1 && candidates[0] == rec.ID) != wantCandidate || len(candidates) > 1 {
				t.Fatalf("candidates=%v for %s", candidates, typ)
			}
			before, _, err := s.GetTaskWorkflow(t.Context(), rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = m.CompleteSettledTasks(t.Context()); err != nil {
				t.Fatal(err)
			}
			after, _, err := s.GetTaskWorkflow(t.Context(), rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if typ != domain.TaskImplementation {
				if after.Lifecycle != domain.TaskOpen || after.Revision != before.Revision || after.Operation != nil {
					t.Fatalf("specialized task completion attempted: before=%+v after=%+v", before, after)
				}
			} else if after.Lifecycle != domain.TaskCompleted {
				t.Fatalf("PR completion regressed: %+v", after)
			}
		})
	}
}

func TestTaskHoldRejectsAsyncProvisioningWithoutCancellingStartup(t *testing.T) {
	m, st, _, _, _ := archiveChatFixture(t)
	close(st.proceed)
	ws := &pausedTaskWorkspace{fakeWorkspace: &fakeWorkspace{path: t.TempDir()}, entered: make(chan context.Context, 1), release: make(chan struct{})}
	m.workspace = ws
	deferred := deferredBackground(m)
	rec, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat, Prompt: "start work", Async: true})
	if err != nil {
		t.Fatal(err)
	}
	m.asyncChatSpawnsMu.Lock()
	run := m.asyncChatSpawns[rec.ID]
	m.asyncChatSpawnsMu.Unlock()
	go (*deferred)[0]()
	workerCtx := <-ws.entered
	defer func() { run.cancel(); close(ws.release); <-run.done }()
	task, _, err := st.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, stale := range []bool{true, false} {
		revision := task.Revision
		want := domain.ErrTaskUnsettled
		if stale {
			revision--
			want = domain.ErrTaskChanged
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: rec.ID, RequestID: "hold-startup", Command: domain.TaskHold, ExpectedRevision: revision})
		cancel()
		if !errors.Is(err, want) {
			t.Fatalf("stale=%v hold error=%v want=%v", stale, err, want)
		}
		if workerCtx.Err() != nil {
			t.Fatal("refused hold cancelled startup")
		}
		current, _, err := st.GetTaskWorkflow(t.Context(), rec.ID)
		if err != nil || current.Revision != task.Revision || current.Operation != nil || current.Lifecycle != domain.TaskOpen {
			t.Fatalf("refused hold mutated task: %+v %v", current, err)
		}
	}
}

func TestTaskHoldRejectsBusyChildWithoutStoppingParent(t *testing.T) {
	m, st, chat, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	if err := m.beginAgentOperation(t.Context(), ids[1], agentOperationTaskAgent); err != nil {
		t.Fatal(err)
	}
	defer m.endAgentOperation(ids[1], agentOperationTaskAgent)
	task, _, err := st.GetTaskWorkflow(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: ids[0], RequestID: "hold-busy-child", Command: domain.TaskHold, ExpectedRevision: task.Revision})
	if !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatalf("hold busy child: %v", err)
	}
	current, _, err := st.GetTaskWorkflow(t.Context(), ids[0])
	if err != nil || current.Operation != nil || current.Lifecycle != domain.TaskOpen || current.Revision != task.Revision {
		t.Fatalf("refused hold mutated task: %+v %v", current, err)
	}
	for _, id := range ids {
		if !chat.HasLiveChatController(id) {
			t.Fatalf("refused hold stopped %s", id)
		}
	}
	// Preparation must release the parent's lease when child admission fails.
	if err := m.beginAgentOperation(t.Context(), ids[0], agentOperationTaskAgent); err != nil {
		t.Fatal(err)
	}
	m.endAgentOperation(ids[0], agentOperationTaskAgent)
}

type unavailableContainerProbe struct {
	lifecycleRecorder
	err error
}

func (p unavailableContainerProbe) CheckTaskContainers(context.Context, domain.SessionID) error {
	return p.err
}

func TestTaskHoldRejectsUnavailableDockerBeforeStoppingAgents(t *testing.T) {
	m, st, chat, ids, providers := archiveChatFixture(t)
	close(st.proceed)
	offline := errors.New("Docker unavailable")
	m.lcm = unavailableContainerProbe{lifecycleRecorder: m.lcm, err: offline}
	task, err := m.taskState(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.ApplyTaskCommand(t.Context(), taskworkflow.Request{
		TaskID: ids[0], RequestID: "hold-offline", Command: domain.TaskHold, ExpectedRevision: task.Revision,
	})
	if !errors.Is(err, offline) {
		t.Fatalf("hold: %v", err)
	}
	current, err := m.taskState(t.Context(), ids[0])
	if err != nil || current.Operation != nil || current.Lifecycle != domain.TaskOpen || current.Revision != task.Revision {
		t.Fatalf("refused hold mutated task: %+v %v", current, err)
	}
	if providers[0].hostStops.Load() != 0 {
		t.Fatal("failed probe stopped a provider host")
	}
	for _, id := range ids {
		if !chat.HasLiveChatController(id) {
			t.Fatalf("failed probe stopped %s", id)
		}
	}
}
