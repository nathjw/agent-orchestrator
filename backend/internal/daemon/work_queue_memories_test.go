package daemon

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
)

type memoryDefaultsStore struct {
	settingssvc.Store
	directory string
}

func (s memoryDefaultsStore) GetAppSettings(context.Context) (settingssvc.Snapshot, error) {
	return settingssvc.Snapshot{MemoryDirectory: s.directory}, nil
}

func TestWorkQueueMemoryDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, hostDirectory, projectDirectory string
		harness                               domain.AgentHarness
		want                                  bool
	}{
		{name: "unconfigured", harness: domain.HarnessCodex},
		{name: "host folder", hostDirectory: "/host/memories", harness: domain.HarnessCodex, want: true},
		{name: "project folder", projectDirectory: "/project/memories", harness: domain.HarnessCodex, want: true},
		{name: "fallback harness", hostDirectory: "/host/memories", want: true},
		{name: "Claude native memories", hostDirectory: "/host/memories", projectDirectory: "/project/memories", harness: domain.HarnessClaudeCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := settingssvc.New(memoryDefaultsStore{directory: tc.hostDirectory}, nil, settingssvc.Offering{}, nil)
			project := domain.ProjectRecord{Config: domain.ProjectConfig{MemoryDirectory: tc.projectDirectory, Worker: domain.RoleOverride{Harness: tc.harness}}}
			got, err := workQueueDefaults(settings, domain.HarnessCodex)(t.Context(), project)
			if err != nil {
				t.Fatal(err)
			}
			if got.UseMemories != tc.want {
				t.Fatalf("UseMemories = %v, want %v", got.UseMemories, tc.want)
			}
		})
	}
}
