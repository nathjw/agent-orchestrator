package sessionmanager

import (
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestOrchestratorInstructionsUsesCurrentSpawnInstructions(t *testing.T) {
	st := newFakeStore()
	st.projects["mer"] = domain.ProjectRecord{ID: "mer", Config: testRoleAgents()}
	st.sessions["mer-orch"] = domain.SessionRecord{ID: "mer-orch", ProjectID: "mer", Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat}
	m := New(Deps{Store: st})
	project := st.projects["mer"]
	project.Config.OrchestratorRules = "Coordinate the current release."
	st.projects["mer"] = project
	got, err := m.OrchestratorInstructions(ctx, "mer-orch")
	if err != nil {
		t.Fatal(err)
	}
	want, err := m.buildSystemPrompt(ctx, domain.KindOrchestrator, "mer", "mer-orch", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if got != want || !strings.Contains(got, project.Config.OrchestratorRules) || !strings.Contains(got, "human-facing orchestrator") {
		t.Fatalf("reminder did not reproduce current orchestrator instructions: %s", got)
	}
}

func TestOrchestratorInstructionsRejectsInvalidTargets(t *testing.T) {
	for _, tc := range []struct {
		name string
		rec  domain.SessionRecord
		want error
	}{
		{"missing", domain.SessionRecord{}, ErrNotFound},
		{"worker", domain.SessionRecord{ID: "mer-1", Kind: domain.KindWorker, ProjectID: "mer"}, ErrNotOrchestrator},
		{"terminated", domain.SessionRecord{ID: "mer-1", Kind: domain.KindOrchestrator, ProjectID: "mer", IsTerminated: true}, ErrTerminated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFakeStore()
			if tc.rec.ID != "" {
				st.sessions[tc.rec.ID] = tc.rec
			}
			_, err := New(Deps{Store: st}).OrchestratorInstructions(ctx, "mer-1")
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
