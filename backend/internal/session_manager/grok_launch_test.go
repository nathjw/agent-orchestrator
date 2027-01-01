package sessionmanager

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/grok"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Effort configured for a project or role may suit another agent's model, so
// only effort chosen for this launch reaches Grok.
func TestGrokSpawnUsesOnlyExplicitEffort(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		for name, want := range map[string]string{"inherited": "", "explicit": "high"} {
			t.Run(string(mode)+"/"+name, func(t *testing.T) {
				launcher := &recordingLauncher{}
				manager, store, _ := newChatManager(launcher)
				manager.dataDir = t.TempDir()
				agent := &recordingAgent{}
				manager.agents = singleAgent{agent: agent}
				project := store.projects[string(chatTestProject)]
				project.Config.AgentConfig.Effort = "max"
				project.Config.Worker = domain.RoleOverride{Harness: domain.HarnessGrok, AgentConfig: domain.AgentConfig{Model: "grok-4.7", Effort: "max"}}
				store.projects[string(chatTestProject)] = project
				cfg := ports.SpawnConfig{ProjectID: chatTestProject, Kind: domain.KindWorker, Harness: domain.HarnessGrok, RequestedMode: mode}
				if want != "" {
					cfg.AgentConfig.Effort, cfg.EffortOverride = want, true
				}
				rec, _, _, err := manager.Spawn(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				launched := agent.lastConfig.Effort
				if mode == domain.SessionModeChat {
					launched = launcher.started[0].Effort
				}
				if launched != want || rec.Metadata.Effort != want || rec.Metadata.Model != "grok-4.7" {
					t.Fatalf("launched effort %q, stored %q with model %q; want effort %q", launched, rec.Metadata.Effort, rec.Metadata.Model, want)
				}
			})
		}
	}
}

func TestMissingGrokBinaryIsCaughtBehindThePromptFileLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the POSIX launcher is not used on Windows")
	}
	dir := t.TempDir()
	binary, file := filepath.Join(dir, "grok"), filepath.Join(dir, "system.md")
	for path, mode := range map[string]os.FileMode{binary: 0o700, file: 0o600} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	argv, err := grok.New().GetLaunchCommand(t.Context(), ports.LaunchConfig{SystemPromptFile: file})
	if err != nil {
		t.Fatal(err)
	}
	manager := New(Deps{})
	if err := manager.validateAgentBinary(argv); err != nil {
		t.Fatalf("installed binary refused: %v", err)
	}
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if err := manager.validateAgentBinary(argv); !errors.Is(err, ports.ErrAgentBinaryNotFound) {
		t.Fatalf("removed binary error = %v, want ErrAgentBinaryNotFound", err)
	}
}
