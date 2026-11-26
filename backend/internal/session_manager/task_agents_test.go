package sessionmanager

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type taskAgentTestStore struct{ *fakeStore }

func (s *taskAgentTestStore) SetTaskAgentState(_ context.Context, id domain.SessionID, locked, archived bool, _ time.Time) error {
	r := s.sessions[id]
	r.TaskAgentLocked, r.TaskAgentArchived = locked, archived
	s.sessions[id] = r
	return nil
}
func (s *taskAgentTestStore) SetTaskAgentStopPending(_ context.Context, id domain.SessionID, pending bool) error {
	r := s.sessions[id]
	r.TaskAgentStopPending = pending
	s.sessions[id] = r
	return nil
}

func (s *taskAgentTestStore) SetTaskAgentTerminalOutput(_ context.Context, id domain.SessionID, out, generation string) error {
	r := s.sessions[id]
	r.TaskAgentTerminalOutput, r.TaskAgentTerminalGeneration = out, generation
	s.sessions[id] = r
	return nil
}
func (s *taskAgentTestStore) TaskAgentInputBlocked(_ context.Context, id domain.SessionID) (bool, error) {
	r := s.sessions[id]
	return r.TaskParentID != "" && (r.ExecutionBlocked() || s.sessions[r.TaskParentID].IsTerminated), nil
}

func TestTaskAgentSpawnUsesExistingCheckoutAndIndependentPrompt(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(mode), func(t *testing.T) {
			launcher := &recordingLauncher{}
			m, st, _ := newChatManager(launcher)
			m.dataDir = t.TempDir()
			ws := m.workspace.(*fakeWorkspace)
			parent := domain.SessionRecord{ID: "mer-main", ProjectID: "mer", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir(), Branch: "ao/mer-main/root", Prompt: "private main task brief"}}
			st.sessions[parent.ID] = parent
			rec, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: parent.ID, DisplayName: "Second review", Harness: domain.HarnessClaudeCode, RequestedMode: mode, Prompt: "Review concurrency only"})
			if err != nil {
				t.Fatal(err)
			}
			if rec.TaskParentID != parent.ID || rec.Kind != domain.KindTaskAgent || rec.Metadata.WorkspacePath != parent.Metadata.WorkspacePath || rec.Metadata.Branch != parent.Metadata.Branch || ws.createCount != 0 {
				t.Fatalf("shared spawn = %+v; workspaces created %d", rec, ws.createCount)
			}
			if rec.AutoReviewEnabled || rec.AutoInjectReview || rec.AutoInjectCI || !rec.DisplayNameExplicit {
				t.Fatalf("inherited workflow or lost name: %+v", rec)
			}
			prompt, err := m.buildSystemPrompt(t.Context(), rec.Kind, rec.ProjectID, rec.ID, "", mode == domain.SessionModeChat)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(prompt, "independent additional agent") || strings.Contains(prompt, "private main task brief") || strings.Contains(prompt, "## PR Workflow") {
				t.Fatalf("wrong auxiliary instructions: %s", prompt)
			}
		})
	}
}

func TestStandaloneSessionAgentsShareWorkspaceAndArchiveWithParent(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(mode), func(t *testing.T) {
			m, st, _ := newChatManager(&recordingLauncher{})
			m.dataDir = t.TempDir()
			m.store = &taskAgentTestStore{st}
			ws := m.workspace.(*fakeWorkspace)
			parent := domain.SessionRecord{ID: "standalone-main", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}}
			st.sessions[parent.ID] = parent
			var ids []domain.SessionID
			for _, name := range []string{"Research", "Cross check"} {
				rec, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: parent.ID, DisplayName: name, Harness: domain.HarnessClaudeCode, RequestedMode: mode})
				if err != nil {
					t.Fatal(err)
				}
				if rec.ProjectID != "" || rec.TaskParentID != parent.ID || rec.Kind != domain.KindTaskAgent || rec.Metadata.WorkspacePath != parent.Metadata.WorkspacePath || ws.createCount != 0 {
					t.Fatalf("standalone agent did not borrow parent workspace: %+v", rec)
				}
				ids = append(ids, rec.ID)
			}
			if _, err := m.Kill(t.Context(), parent.ID); err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				rec := st.sessions[id]
				if !rec.TaskAgentArchived || rec.Activity.State != domain.ActivityExited || rec.TaskAgentStopPending {
					t.Fatalf("parent archive left a running tab: %+v", rec)
				}
			}
		})
	}
}

func taskAgentLifecycleFixture(t *testing.T) (*Manager, *taskAgentTestStore, *fakeRuntime, *fakeWorkspace) {
	t.Helper()
	m, st, rt, ws := newManager()
	store := &taskAgentTestStore{st}
	m.store = store
	st.sessions["mer-main"] = domain.SessionRecord{ID: "mer-main", ProjectID: "mer", Kind: domain.KindWorker}
	st.sessions["mer-extra"] = domain.SessionRecord{ID: "mer-extra", ProjectID: "mer", TaskParentID: "mer-main", Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, Metadata: domain.SessionMetadata{WorkspacePath: "/shared/task", Branch: "ao/main", RuntimeHandleID: "tmux-extra", RuntimeLaunchID: "launch-extra"}}
	rt.outputs = []string{"durable terminal transcript"}
	rt.aliveByHandle = map[string]bool{"tmux-extra": true}
	return m, store, rt, ws
}

func TestTaskAgentLockFencesInputAndUnlockLeavesStoppedHistory(t *testing.T) {
	m, st, rt, ws := taskAgentLifecycleFixture(t)
	locked, err := m.ManageTaskAgent(t.Context(), "mer-extra", "lock", "")
	if err != nil {
		t.Fatal(err)
	}
	if !locked.TaskAgentLocked || locked.Activity.State != domain.ActivityExited || locked.IsTerminated || ws.destroyed != 0 || !strings.Contains(locked.TaskAgentTerminalOutput, "durable terminal transcript") {
		t.Fatalf("lock lost history/checkout: %+v, deletes %d", locked, ws.destroyed)
	}
	if release, ok := m.AcquireSessionInput(locked.ID); ok {
		release()
		t.Fatal("locked pane admitted input")
	}
	if _, err := m.ResumeAgentWithMode(t.Context(), locked.ID); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("locked resume: %v", err)
	}
	if _, err := m.RestoreWithMode(t.Context(), locked.ID); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("locked restore: %v", err)
	}
	rt.outputErr = errors.New("runtime already stopped")
	unlocked, err := m.ManageTaskAgent(t.Context(), locked.ID, "unlock", "")
	if err != nil {
		t.Fatal(err)
	}
	if unlocked.TaskAgentLocked || unlocked.Activity.State != domain.ActivityExited || rt.created != 0 || unlocked.TaskAgentTerminalOutput != locked.TaskAgentTerminalOutput {
		t.Fatalf("unlock restarted or lost history: %+v", unlocked)
	}
	if err := m.reconcileLive(t.Context(), st.sessions[locked.ID]); err != nil {
		t.Fatal(err)
	}
	if rt.created != 0 {
		t.Fatal("startup auto-resumed explicitly stopped agent")
	}
	archived, err := m.ManageTaskAgent(t.Context(), locked.ID, "archive", "")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := m.ManageTaskAgent(t.Context(), locked.ID, "restore", "")
	if err != nil {
		t.Fatal(err)
	}
	if !archived.TaskAgentArchived || restored.TaskAgentArchived || restored.Activity.State != domain.ActivityExited || rt.created != 0 || ws.destroyed != 0 {
		t.Fatalf("archive/restore changed checkout or execution: %+v", restored)
	}
}

func TestTaskAgentFailedStopKeepsDurableDenialAndCanRetry(t *testing.T) {
	m, st, rt, _ := taskAgentLifecycleFixture(t)
	rt.destroyErr = errors.New("stop unconfirmed")
	rt.fencedResult = ports.FencedProbeResult{Liveness: ports.FencedUnknown}
	if _, err := m.ManageTaskAgent(t.Context(), "mer-extra", "lock", ""); err == nil {
		t.Fatal("unconfirmed shutdown acknowledged")
	}
	if !st.sessions["mer-extra"].TaskAgentLocked {
		t.Fatal("failed stop reopened input")
	}
	if _, err := m.ManageTaskAgent(t.Context(), "mer-extra", "unlock", ""); err == nil {
		t.Fatal("unlock acknowledged unresolved shutdown")
	}
	rt.destroyErr = nil
	got, err := m.ManageTaskAgent(t.Context(), "mer-extra", "unlock", "")
	if err != nil || got.TaskAgentLocked || got.Activity.State != domain.ActivityExited {
		t.Fatalf("retry unlock=%+v %v", got, err)
	}
}

func TestTaskAgentBorrowedWorkspaceRollbackNeverDeletesParent(t *testing.T) {
	m, _, _, ws := taskAgentLifecycleFixture(t)
	if !m.destroySpawnWorkspace(t.Context(), ports.WorkspaceInfo{Borrowed: true, Path: "/shared/task"}, nil) || ws.destroyed != 0 {
		t.Fatal("spawn rollback deleted borrowed checkout")
	}
	if _, refusal := m.cleanupOne(t.Context(), domain.SessionRecord{TaskParentID: "mer-main"}, ports.WorkspaceInfo{Path: "/shared/task"}); refusal.refused() || ws.destroyed != 0 {
		t.Fatal("cleanup deleted borrowed checkout")
	}
}

func TestTaskAgentFailedArchiveStillPinsSharedCheckout(t *testing.T) {
	m, st, rt, _ := taskAgentLifecycleFixture(t)
	rt.onDestroy = func(_ int, _ ports.RuntimeHandle) {
		r := st.sessions["mer-extra"]
		r.Activity.State = domain.ActivityExited
		st.sessions[r.ID] = r
	}
	rt.destroyErr = errors.New("stop unconfirmed")
	rt.fencedResult = ports.FencedProbeResult{Liveness: ports.FencedUnknown}
	if _, err := m.ManageTaskAgent(t.Context(), "mer-extra", "archive", ""); err == nil {
		t.Fatal("unconfirmed archive succeeded")
	}
	if inUse, err := m.isWorkspaceInUse(t.Context(), "mer", "/shared/task", "mer-main"); err != nil || !inUse {
		t.Fatalf("failed archive released checkout: %v %v", inUse, err)
	}
	rt.destroyErr = nil
	if _, err := m.ManageTaskAgent(t.Context(), "mer-extra", "archive", ""); err != nil {
		t.Fatal(err)
	}
	if inUse, err := m.isWorkspaceInUse(t.Context(), "mer", "/shared/task", "mer-main"); err != nil || inUse {
		t.Fatalf("confirmed archived child still pins checkout: %v %v (%+v)", inUse, err, st.sessions["mer-extra"])
	}
}

func TestTaskAgentStartupFinishesInterruptedStopWithoutResuming(t *testing.T) {
	m, st, rt, ws := taskAgentLifecycleFixture(t)
	child := st.sessions["mer-extra"]
	child.TaskAgentLocked = true
	st.sessions[child.ID] = child
	m.reconcileTaskAgentStops(t.Context(), []domain.SessionRecord{st.sessions["mer-main"], child})
	if st.sessions[child.ID].Activity.State != domain.ActivityExited || rt.created != 0 || rt.destroyed != 1 || ws.destroyed != 0 {
		t.Fatalf("restart did not finish a read-only stop safely: %+v", st.sessions[child.ID])
	}
}

func TestTaskAgentCanExplicitlyClearInheritedEffort(t *testing.T) {
	const model = `["litellm","deepseek-v4.1-flash"]`
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(mode), func(t *testing.T) {
			launcher := &recordingLauncher{}
			m, st, _ := newChatManager(launcher)
			m.dataDir = t.TempDir()
			m.agents = singleAgent{agent: &recordingAgent{}}
			m.SetModelCatalog(tuningCatalog{catalog: ports.AgentModelCatalog{Models: []ports.AgentModelInfo{{ID: model, IsDefault: true, Efforts: []string{"low", "max"}}}}})
			project := st.projects["mer"]
			project.Config.Worker = domain.RoleOverride{Harness: domain.HarnessDeepSeek, AgentConfig: domain.AgentConfig{Model: model, Effort: "max"}}
			st.projects["mer"] = project
			parent := domain.SessionRecord{ID: "mer-main", ProjectID: "mer", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir(), Branch: "ao/main"}}
			st.sessions[parent.ID] = parent
			rec, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: parent.ID, Harness: domain.HarnessDeepSeek, RequestedMode: mode, DisplayName: "Fresh default", EffortOverride: true})
			if err != nil {
				t.Fatal(err)
			}
			if rec.Metadata.Effort != "" {
				t.Fatalf("explicit provider default retained project effort %q", rec.Metadata.Effort)
			}
		})
	}
}

func TestTaskAgentManagementOfEndedSessionDoesNotWedgeItsParent(t *testing.T) {
	m, st, rt, _ := taskAgentLifecycleFixture(t)
	child := st.sessions["mer-extra"]
	child.IsTerminated = true
	child.Metadata.RuntimeHandleID = ""
	child.Metadata.RuntimeLaunchID = ""
	st.sessions[child.ID] = child
	if err := m.archiveTaskAgents(t.Context(), st.sessions["mer-main"]); err != nil {
		t.Fatal(err)
	}
	if !st.sessions[child.ID].TaskAgentArchived || rt.destroyed != 0 || rt.created != 0 {
		t.Fatal("failed launch history blocked archival or touched another runtime")
	}
	rec, err := m.ManageTaskAgent(t.Context(), child.ID, "restore", "")
	if err != nil || rec.TaskAgentArchived || !rec.IsTerminated || rt.created != 0 {
		t.Fatalf("history restore started ended session: %+v %v", rec, err)
	}
}

func TestTaskAgentLockWaitsForAdmittedTerminalInputBeforeAcknowledging(t *testing.T) {
	m, _, _, _ := taskAgentLifecycleFixture(t)
	release, ok := m.AcquireSessionInput("mer-extra")
	if !ok {
		t.Fatal("initial input refused")
	}
	done := make(chan error, 1)
	go func() { _, err := m.ManageTaskAgent(t.Context(), "mer-extra", "lock", ""); done <- err }()
	deadline := time.After(2 * time.Second)
	for !m.SessionMutationInProgress("mer-extra") {
		select {
		case <-deadline:
			release()
			t.Fatal("lock did not close admission")
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case err := <-done:
		release()
		t.Fatalf("lock acknowledged before in-flight input drained: %v", err)
	default:
	}
	if again, ok := m.AcquireSessionInput("mer-extra"); ok {
		again()
		release()
		t.Fatal("new input crossed lock fence")
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lock did not finish after input drained")
	}
}

func TestTaskAgentForkCopiesConversationIntoSiblingWithoutTouchingCheckout(t *testing.T) {
	launcher := &recordingLauncher{}
	m, st, _ := newChatManager(launcher)
	m.dataDir = t.TempDir()
	parent := domain.SessionRecord{ID: "mer-main", ProjectID: "mer", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir(), Branch: "ao/shared"}}
	st.sessions[parent.ID] = parent
	st.sessions["mer-original"] = domain.SessionRecord{ID: "mer-original", Kind: domain.KindTaskAgent, TaskParentID: parent.ID, ProjectID: parent.ProjectID}
	called := false
	rec, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: parent.ID, Harness: domain.HarnessClaudeCode, RequestedMode: domain.SessionModeChat, DisplayName: "Fork of review", Fork: &ports.SpawnFork{SourceSessionID: "mer-original", PrepareChat: func(_ context.Context, target ports.ForkTarget) (string, error) {
		called = true
		if target.WorkspacePath != parent.Metadata.WorkspacePath {
			t.Errorf("native fork changed checkout: %s", target.WorkspacePath)
		}
		return "fork-native", nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if !called || rec.TaskParentID != parent.ID || len(launcher.started) != 1 || launcher.started[0].ProviderConversationID != "fork-native" || m.workspace.(*fakeWorkspace).createCount != 0 {
		t.Fatalf("shared fork lost native context: %+v called=%v", rec, called)
	}
	_, systemPrompt, err := m.buildSpawnTexts(t.Context(), ports.SpawnConfig{Kind: domain.KindTaskAgent, ProjectID: parent.ProjectID, Fork: &ports.SpawnFork{SourceSessionID: "mer-original"}}, rec.ID)
	if err != nil || !strings.Contains(systemPrompt, "shares the task's current checkout") || strings.Contains(systemPrompt, "own worktree, branch") {
		t.Fatalf("wrong shared fork instructions: %s, %v", systemPrompt, err)
	}
}

func TestTaskAgentCoordinationIsDiscoverableToLeadAndOrchestrator(t *testing.T) {
	for _, kind := range []domain.SessionKind{domain.KindWorker, domain.KindOrchestrator} {
		prompt := taskAgentCoordinationPrompt(kind, "mer-lead")
		for _, command := range []string{"ao task-agent list", "ao task-agent create", "ao session get AGENT_ID --transcript", "ao send --session AGENT_ID", "do not unlock"} {
			if !strings.Contains(prompt, command) {
				t.Fatalf("%s instructions omit %q", kind, command)
			}
		}
	}
}
