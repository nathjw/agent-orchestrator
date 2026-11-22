package sessionmanager

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDeepSeekSpawnPreservesExplicitAndInheritedMax(t *testing.T) {
	const model = `["litellm","deepseek-v4.1-flash"]`
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		for _, explicit := range []bool{false, true} {
			name := string(mode) + "/inherited"
			if explicit {
				name = string(mode) + "/explicit"
			}
			t.Run(name, func(t *testing.T) {
				launcher := &recordingLauncher{}
				manager, store, runtime := newChatManager(launcher)
				manager.dataDir = t.TempDir()
				agent := &recordingAgent{}
				manager.agents = singleAgent{agent: agent}
				manager.SetModelCatalog(tuningCatalog{catalog: ports.AgentModelCatalog{Models: []ports.AgentModelInfo{
					{ID: model, IsDefault: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
				}}})
				project := store.projects[string(chatTestProject)]
				project.Config.Worker = domain.RoleOverride{Harness: domain.HarnessDeepSeek, AgentConfig: domain.AgentConfig{Model: model, Effort: "max"}}
				store.projects[string(chatTestProject)] = project
				cfg := ports.SpawnConfig{ProjectID: chatTestProject, Kind: domain.KindWorker, Harness: domain.HarnessDeepSeek, RequestedMode: mode}
				if explicit {
					cfg.AgentConfig = ports.AgentConfig{Model: model, Effort: "max"}
					cfg.EffortOverride = true
				}
				rec, _, _, err := manager.Spawn(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				if rec.Metadata.Model != model || rec.Metadata.Effort != "max" {
					t.Fatalf("stored tuning = %#v", rec.Metadata)
				}
				if mode == domain.SessionModeChat {
					if len(launcher.started) != 1 || launcher.started[0].Model != model || launcher.started[0].Effort != "max" || runtime.created != 0 {
						t.Fatalf("Chat did not receive selected tuning: starts=%#v runtime=%d", launcher.started, runtime.created)
					}
				} else if agent.launchCalls != 1 || agent.lastConfig.Model != model || agent.lastConfig.Effort != "max" || runtime.created != 1 || len(launcher.started) != 0 {
					t.Fatalf("Terminal did not receive selected tuning: config=%#v calls=%d runtime=%d", agent.lastConfig, agent.launchCalls, runtime.created)
				}
			})
		}
	}
}

func TestDeepSeekSpawnRejectsUnpublishedEffortBeforeAllocation(t *testing.T) {
	const model = `["litellm","deepseek-v4.1-flash"]`
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(mode), func(t *testing.T) {
			launcher := &recordingLauncher{}
			manager, store, runtime := newChatManager(launcher)
			manager.SetModelCatalog(tuningCatalog{catalog: ports.AgentModelCatalog{Models: []ports.AgentModelInfo{{ID: model, Efforts: []string{"low", "max"}}}}})
			_, _, _, err := manager.Spawn(t.Context(), ports.SpawnConfig{
				ProjectID: chatTestProject, Kind: domain.KindWorker, Harness: domain.HarnessDeepSeek, RequestedMode: mode,
				AgentConfig: ports.AgentConfig{Model: model, Effort: "unpublished"}, EffortOverride: true,
			})
			if !errors.Is(err, ports.ErrUnsupportedEffort) {
				t.Fatalf("unpublished effort: %v", err)
			}
			if len(store.sessions) != 0 || runtime.created != 0 || len(launcher.started) != 0 {
				t.Fatal("unsupported effort allocated a session/controller/runtime")
			}
		})
	}
}

func TestDeepSeekEffortResolvesDefaultModelAndExplicitClear(t *testing.T) {
	const model = `["litellm","deepseek-v4.1-flash"]`
	manager := &Manager{modelCatalog: tuningCatalog{catalog: ports.AgentModelCatalog{Models: []ports.AgentModelInfo{{ID: model, IsDefault: true, Efforts: []string{"max", "80"}}}}}}
	for _, effort := range []string{"max", "80"} {
		resolved, err := manager.resolveAgentConfig(t.Context(), ports.SpawnConfig{
			Harness: domain.HarnessDeepSeek, Kind: domain.KindWorker, AgentConfig: ports.AgentConfig{Effort: effort}, EffortOverride: true,
		}, domain.ProjectConfig{})
		if err != nil || resolved.Model != model || resolved.Effort != effort {
			t.Fatalf("effort-only launch = %#v, %v", resolved, err)
		}
	}
	resolved, err := manager.resolveAgentConfig(t.Context(), ports.SpawnConfig{
		Harness: domain.HarnessDeepSeek, Kind: domain.KindWorker, EffortOverride: true,
	}, domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessDeepSeek, AgentConfig: domain.AgentConfig{Model: model, Effort: "max"}}})
	if err != nil || resolved.Effort != "" {
		t.Fatalf("explicit provider default = %#v, %v", resolved, err)
	}
}
