package cli

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestPlanningCLIChildArtifactOwnershipRoundTrip(t *testing.T) {
	cfg := setConfigEnv(t)
	st := sqlitetest.MustOpen(t)
	root, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindTaskAgent, TaskParentID: root.ID, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{root.ID, child.ID} {
		_, _, err = st.AddSessionArtifacts(t.Context(), id, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, err = st.AddSessionArtifacts(t.Context(), child.ID, []domain.SessionArtifactRegistration{{Path: "child=only.md"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st})
	server := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{}))
	defer server.Close()
	writeRunFileFor(t, cfg, server)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "session", "workflow", string(root.ID), "deliver", "--summary", "Combined results", "--artifact", "plan.md", "--artifact-from", string(child.ID)+"=plan.md", "--artifact-from", string(child.ID)+"=child=only.md")
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Task domain.TaskWorkflow `json:"task"`
	}
	if err = json.Unmarshal([]byte(out), &response); err != nil {
		t.Fatal(err)
	}
	if !response.Task.OutputReady || len(response.Task.PlanningResults) != 1 {
		t.Fatal(response)
	}
	refs := response.Task.PlanningResults[0].References
	if len(refs) != 3 || refs[0].SessionID != root.ID || refs[1].SessionID != child.ID || refs[2].SessionID != child.ID || refs[2].Reference != "child=only.md" || refs[0].ArtifactID == refs[1].ArtifactID {
		t.Fatalf("artifact owners lost: %+v", refs)
	}
	saved, _, err := st.GetTaskWorkflow(t.Context(), root.ID)
	if err != nil || saved.PlanningResults[0].References[1].ArtifactID != refs[1].ArtifactID {
		t.Fatal("saved attribution mismatch", saved, err)
	}
}
