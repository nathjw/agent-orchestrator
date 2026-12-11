package sessionmanager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type memoryDefaults string

func (d memoryDefaults) DefaultSessionMode(context.Context) domain.SessionMode {
	return domain.SessionModeTUI
}
func (d memoryDefaults) MemoryDirectory(context.Context) (string, error) { return string(d), nil }
func writeMemoryIndex(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryPromptOptInAndProjectOverride(t *testing.T) {
	m, st, _, _ := newManager()
	m.dataDir = t.TempDir()
	host, project := t.TempDir(), t.TempDir()
	writeMemoryIndex(t, host, "HOST INDEX")
	writeMemoryIndex(t, project, "PROJECT INDEX")
	m.defaults = memoryDefaults(host)
	for _, tc := range []struct {
		name            string
		enabled         bool
		harness         domain.AgentHarness
		directory, want string
	}{
		{"off", false, domain.HarnessCodex, project, ""},
		{"Claude native", true, domain.HarnessClaudeCode, project, ""},
		{"host", true, domain.HarnessCodex, "", "HOST INDEX"},
		{"project override", true, domain.HarnessCodex, project, "PROJECT INDEX"},
		{"other harness", true, domain.HarnessDeepSeek, "", "HOST INDEX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt, err := m.sessionMemoryPrompt(t.Context(), domain.ProjectConfig{MemoryDirectory: tc.directory}, "", &promptTaskPolicy{UseMemories: tc.enabled, Harness: tc.harness})
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if prompt != "" {
					t.Fatal("unexpected injection")
				}
			} else if !strings.Contains(prompt, tc.want) {
				t.Fatalf("missing %q", tc.want)
			}
		})
	}
	st.sessions["saved"] = domain.SessionRecord{ID: "saved", Harness: domain.HarnessCodex, UseMemories: true}
	writeMemoryIndex(t, host, "UPDATED INDEX")
	prompt, err := m.sessionMemoryPrompt(t.Context(), domain.ProjectConfig{}, "saved", nil)
	if err != nil || !strings.Contains(prompt, "UPDATED INDEX") {
		t.Fatalf("restored index: %q %v", prompt, err)
	}
	m.defaults = memoryDefaults("")
	if _, err := m.sessionMemoryPrompt(t.Context(), domain.ProjectConfig{}, "saved", nil); err == nil {
		t.Fatal("missing folder accepted")
	}
}

func TestMemoryChoiceSurvivesSpawnAndRestore(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "prepared"}[prepared], func(t *testing.T) {
			m, st, _, _ := newManager()
			m.dataDir = t.TempDir()
			m.runBackground = func(work func()) { work() }
			dir := t.TempDir()
			writeMemoryIndex(t, dir, "FIRST INDEX")
			m.defaults = memoryDefaults(dir)
			agent := &recordingAgent{}
			m.agents = singleAgent{agent: agent}
			cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, UseMemories: true}
			if prepared {
				token, err := m.PrepareTaskWorkspace(t.Context(), st.projects["mer"])
				if err != nil {
					t.Fatal(err)
				}
				cfg.TaskPreparation = token
			}
			rec, _, _, err := m.Spawn(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !st.sessions[rec.ID].UseMemories || !strings.Contains(agent.lastLaunch.SystemPrompt, "FIRST INDEX") {
				t.Fatal("spawn lost memory choice or prompt")
			}
			writeMemoryIndex(t, dir, "RESTORED INDEX")
			rec = st.sessions[rec.ID]
			rec.IsTerminated = true
			rec.Metadata.AgentSessionID = "memory-native"
			st.sessions[rec.ID] = rec
			if _, err := m.RestoreWithMode(t.Context(), rec.ID); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(agent.lastRestore.SystemPrompt, "RESTORED INDEX") {
				t.Fatal("restore did not refresh memory index")
			}
		})
	}
}

func TestMemorySpawnRefusesMissingDirectoryBeforeCreation(t *testing.T) {
	m, st, _, _ := newManager()
	_, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, UseMemories: true})
	if err == nil {
		t.Fatal("missing directory accepted")
	}
	if len(st.sessions) != 0 {
		t.Fatal("invalid memory configuration created a session", st.sessions)
	}
}
