package sessionmanager

import (
	"context"
	"testing"
	"time"

	agentregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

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
