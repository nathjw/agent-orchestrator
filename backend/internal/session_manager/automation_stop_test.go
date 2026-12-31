package sessionmanager

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type blockedAutomationRuntime struct {
	*fakeRuntime
	entered, release chan struct{}
}

func (r *blockedAutomationRuntime) Create(ctx context.Context, cfg ports.RuntimeConfig) (ports.RuntimeHandle, error) {
	close(r.entered)
	<-r.release // Even cancellation may race a runtime which already accepted creation.
	return r.fakeRuntime.Create(ctx, cfg)
}

type automationManager struct{ *Manager }

func (m automationManager) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	rec, n, system, err := m.Manager.Spawn(ctx, cfg)
	return domain.Session{SessionRecord: rec}, n, system, err
}

func TestAutomationStopDrainsTerminalCreation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	st := sqlitetest.MustOpen(t)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "mer", Path: t.TempDir(), Config: testRoleAgents(), RegisteredAt: now}))
	rt := &blockedAutomationRuntime{fakeRuntime: &fakeRuntime{}, entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(rt.release) })
	m := New(Deps{Store: st, Lifecycle: lifecycle.New(st, nil), Runtime: rt, Workspace: &fakeWorkspace{path: t.TempDir()}, DataDir: t.TempDir(), Agents: fakeAgents{}, Messenger: &fakeMessenger{}, LookPath: func(string) (string, error) { return "/bin/true", nil }})
	svc := automation.New(automation.Deps{Store: st, Spawner: automationManager{m}})
	a, err := svc.Create(ctx, automation.CreateInput{ProjectID: "mer", DisplayName: "Project", Kind: domain.KindOrchestrator, Prompt: "review", RRule: "FREQ=DAILY", Timezone: "UTC"})
	require.NoError(t, err)
	tick := make(chan error, 1)
	go func() { defer close(tick); tick <- svc.Tick(ctx, a.NextRunAt) }()
	defer func() { release(); <-tick }()
	select {
	case <-rt.entered:
	case err := <-tick:
		t.Fatalf("runtime not created: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	active, err := st.ListActiveAutomationRuns(ctx)
	require.NoError(t, err)
	require.Len(t, active, 1)
	run := active[0]
	stop := make(chan error, 1)
	go func() {
		_, err := svc.Control(ctx, "stop", domain.AutomationControl{Action: domain.AutomationStop, AutomationID: a.ID, ExpectedRevision: a.Revision, RunID: run.ID, ExpectedAttempt: &run.AttemptCount})
		stop <- err
	}()
	require.Eventually(t, func() bool {
		current, _, err := st.GetAutomationRun(ctx, run.ID)
		return err == nil && current.StopRequested
	}, 3*time.Second, time.Millisecond)
	select {
	case err := <-stop:
		t.Fatalf("stop returned during runtime.Create: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	require.NoError(t, <-tick)
	require.NoError(t, <-stop)
	final, _, err := st.GetAutomationRun(ctx, run.ID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCancelled, final.Status)
	owner, ok, err := st.GetSessionByAutomationRunID(ctx, run.ID)
	require.NoError(t, err)
	require.True(t, ok && owner.IsTerminated)
	require.Equal(t, []string{"h1"}, rt.destroyedIDs)
}
