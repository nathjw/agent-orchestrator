package sessionmanager

import (
	"context"
	"testing"
	"time"

	agentregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type styledScreenRuntime struct {
	*fakeRuntime
	screen string
}

func (r *styledScreenRuntime) GetStyledOutput(context.Context, ports.RuntimeHandle, int) (string, error) {
	return r.screen, nil
}

// A viewer leaving sends a focus change into the terminal after the idle
// report, and no new idle report follows. The rendered screen decides then.
func TestTerminalRestartAfterInputThatChangedNothing(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	mgr, _, rt := newChatManager(&recordingLauncher{})
	mgr.clock = func() time.Time { return now }
	mgr.agents = singleAgent{agent: transitionSurfaceAgent{}}
	screen := &styledScreenRuntime{fakeRuntime: rt}
	mgr.runtime = screen
	rec := domain.SessionRecord{
		ID: "mer-1", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now.Add(-time.Hour)},
		Metadata: domain.SessionMetadata{RuntimeHandleID: "mer-1", RuntimeLaunchID: "launch-1"},
	}
	ctx := context.Background()

	if !mgr.terminalIdleForRestart(ctx, rec, now.Add(-2*time.Hour)) {
		t.Fatal("an idle report newer than the last input was not enough")
	}
	focusChange := now.Add(-30 * time.Minute)
	for _, test := range []struct {
		screen string
		want   bool
	}{
		{screen: idleTerminalOutput, want: true},
		{screen: draftTerminalOutput},
		{screen: activeTerminalOutput},
		{screen: ambiguousTerminalOutput},
	} {
		screen.screen = test.screen
		if got := mgr.terminalIdleForRestart(ctx, rec, focusChange); got != test.want {
			t.Errorf("screen %q: restart = %v, want %v", test.screen, got, test.want)
		}
	}
	screen.screen = idleTerminalOutput
	if mgr.terminalIdleForRestart(ctx, rec, now.Add(-100*time.Millisecond)) {
		t.Fatal("restarted before the latest input settled")
	}
}

func TestVersionRefreshDoesNotCommitFailedStartup(t *testing.T) {
	rt := &fakeRestartRuntime{fakeRuntime: &fakeRuntime{aliveByHandle: map[string]bool{"tmux-mer-1": true}, fencedResult: ports.FencedProbeResult{Liveness: ports.FencedDead}}}
	agent := supervisedLaunchAgent{launchArgvAgent{argv: []string{"codex", "resume", "agent-x"}}}
	mgr, store, _ := newExitedResumeManager(t, rt, agent)
	mgr.launchStartWait = time.Millisecond
	rec := store.sessions["mer-1"]
	rec.StaleBinary = &domain.SessionStaleBinary{Version: "new", Since: time.Now()}
	store.sessions[rec.ID] = rec
	_, err := mgr.resumeAgentRecordWithPolicy(context.Background(), "version refresh", rec, true)
	if err == nil {
		t.Fatal("failed startup reported as migrated")
	}
	got := store.sessions[rec.ID]
	if got.Metadata.RuntimeLaunchID != "launch-old" || got.Metadata.AgentSessionID != "agent-x" || got.StaleBinary == nil || got.IsTerminated {
		t.Fatalf("failed migration lost recoverable state: %+v", got)
	}
}

func TestFailedVersionMoveRetryNeverStartsFreshConversation(t *testing.T) {
	rt := &fakeRestartRuntime{fakeRuntime: &fakeRuntime{aliveByHandle: map[string]bool{"tmux-mer-1": true}}}
	mgr, st, _ := newExitedResumeManager(t, rt, fakeAgent{})
	rec := st.sessions["mer-1"]
	failed := time.Now()
	rec.StaleBinary = &domain.SessionStaleBinary{Version: "new", SwitchFailedAt: &failed}
	rec.Metadata.AgentSessionID = ""
	st.sessions[rec.ID] = rec
	mgr.versionRetries.note(rec.ID)
	if err := mgr.RetryVersionMoves(context.Background()); err == nil {
		t.Fatal("retry silently started a fresh conversation")
	}
	if rt.restarted != 0 || rt.created != 0 {
		t.Fatal("fresh process started")
	}
	if st.sessions[rec.ID].StaleBinary == nil {
		t.Fatal("failed migration notice lost")
	}
}

func TestRefreshCapableHarnessLaunchesAreSupervised(t *testing.T) {
	for _, harness := range agentregistry.Harnessed() {
		agent := harness.Agent
		capability, ok := agent.(ports.AgentTerminalVersionRefresher)
		if !ok || !capability.SupportsTerminalVersionRefresh() {
			continue
		}
		name := string(harness.Harness)
		t.Run(name, func(t *testing.T) {
			mgr, _, _ := newExitedResumeManager(t, &fakeRuntime{}, agent)
			env := map[string]string{}
			argv, launchID, err := mgr.superviseAgentProcess(agent, "mer-1", env, []string{name, "--native-resume"})
			if err != nil {
				t.Fatal(err)
			}
			if len(argv) < 3 || argv[1] != "agent-process" || env[EnvSupervisedProcess] != "1" || launchID == "" {
				t.Fatalf("refresh-capable launch has no exact workload/liveness proof: argv=%q env=%v", argv, env)
			}
		})
	}
}

func TestTerminalRefreshSupportMatrix(t *testing.T) {
	supported := map[string]bool{}
	for _, harness := range domain.AllHarnesses {
		supported[string(harness)] = true
	}
	for _, name := range []string{"deepseek-harness", "docker-agent"} {
		supported[name] = false
	}
	for _, adapter := range agentregistry.Constructors() {
		name := adapter.Manifest().ID
		capability, ok := adapter.(ports.AgentTerminalVersionRefresher)
		got := ok && capability.SupportsTerminalVersionRefresh()
		if got != supported[name] {
			t.Errorf("%s refresh capability = %t, want %t", name, got, supported[name])
		}
		delete(supported, name)
	}
	if len(supported) != 0 {
		t.Fatalf("supported harnesses missing from registry: %v", supported)
	}
}
