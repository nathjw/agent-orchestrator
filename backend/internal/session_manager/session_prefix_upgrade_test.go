package sessionmanager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestPersistedLegacySessionPrefixBranches(t *testing.T) {
	for _, kind := range []domain.ProjectKind{domain.ProjectKindSingleRepo, domain.ProjectKindWorkspace} {
		for _, operation := range []string{"spawn", "prepare", "orchestrator", "import", "name"} {
			t.Run(string(kind)+"/"+operation, func(t *testing.T) {
				ctx := context.Background()
				m, fake, _, _ := newGitTaskPreparationManager(t)
				m.dataDir = t.TempDir()
				project := fake.projects["mer"]
				project.Kind, project.Config.SessionPrefix = kind, "team.lock"
				// Seed a value accepted by the previous version, then load the actual
				// persisted JSON. Do not pass it through the new config-write validator.
				db := sqlitetest.MustOpen(t)
				if err := db.UpsertProject(ctx, project); err != nil {
					t.Fatal(err)
				}
				loaded, found, err := db.GetProject(ctx, "mer")
				if err != nil || !found || loaded.Config.SessionPrefix != "team.lock" {
					t.Fatalf("load = %+v, %v, %v", loaded, found, err)
				}
				if loaded.Config.Validate() == nil {
					t.Fatal("fixture should be rejected by new config writes")
				}
				fake.projects["mer"] = loaded
				var rec domain.SessionRecord
				switch operation {
				case "prepare":
					token, err := m.PrepareTaskWorkspace(ctx, loaded)
					if err != nil {
						t.Fatal(err)
					}
					rec = fake.sessions[domain.SessionID(token)]
					if rec.Metadata.WorkspacePath == "" {
						t.Fatalf("preparation failed: %+v", rec)
					}
				case "import":
					rec = domain.SessionRecord{ID: "mer-1", ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeChat}
					rec.Metadata.ImportSource = &domain.SessionImportSource{NativeID: "thread", CWD: filepath.Join(t.TempDir(), "gone")}
					fake.sessions[rec.ID] = rec
					rec, err = m.prepareImportedWorkspace(ctx, rec, loaded)
					if err != nil {
						t.Fatal(err)
					}
				default:
					cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, RequestedMode: domain.SessionModeTUI}
					if operation == "orchestrator" {
						cfg.Kind = domain.KindOrchestrator
					}
					if operation == "name" {
						cfg.Prompt, cfg.NameFromPrompt = "Login fix", true
					}
					rec, _, _, err = m.Spawn(ctx, cfg)
					if err != nil {
						t.Fatal(err)
					}
					rec = fake.sessions[rec.ID]
				}
				if !strings.HasPrefix(rec.Metadata.Branch, "ao/") {
					t.Fatalf("branch = %q", rec.Metadata.Branch)
				}
				if operation == "orchestrator" && kind == domain.ProjectKindSingleRepo && rec.Metadata.Branch != "ao/team.lock-orchestrator" {
					t.Fatalf("orchestrator naming changed: %q", rec.Metadata.Branch)
				}
				if got := strings.TrimSpace(runManagerGit(t, rec.Metadata.WorkspacePath, "branch", "--show-current")); got != rec.Metadata.Branch {
					t.Fatalf("Git branch %q != stored branch %q", got, rec.Metadata.Branch)
				}
				saved, _, err := db.GetProject(ctx, "mer")
				if err != nil || saved.Config.SessionPrefix != "team.lock" {
					t.Fatalf("saved setting changed: %+v, %v", saved, err)
				}
			})
		}
	}
}

func TestSpawnOrchestratorReusesPreservedLegacyBranch(t *testing.T) {
	m, st, ws, _ := newGitTaskPreparationManager(t)
	m.dataDir = t.TempDir()
	project := st.projects["mer"]
	project.Config.SessionPrefix = "work"
	st.projects["mer"] = project
	old, err := ws.Create(context.Background(), ports.WorkspaceConfig{ProjectID: "mer", SessionID: "mer-old", Kind: domain.KindOrchestrator, SessionPrefix: "work", Branch: "ao/work-orchestrator", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	dirty := filepath.Join(old.Path, "keep.txt")
	if err := os.WriteFile(dirty, []byte("unfinished work"), 0600); err != nil {
		t.Fatal(err)
	}
	st.sessions["mer-old"] = domain.SessionRecord{ID: "mer-old", ProjectID: "mer", Kind: domain.KindOrchestrator, IsTerminated: true, Metadata: domain.SessionMetadata{WorkspacePath: old.Path, Branch: old.Branch}}
	rec, _, _, err := m.Spawn(context.Background(), ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindOrchestrator, RequestedMode: domain.SessionModeTUI})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Metadata.Branch != old.Branch || rec.Metadata.WorkspacePath != old.Path || rec.Metadata.RuntimeHandleID == "" {
		t.Fatalf("replacement = %+v", rec.Metadata)
	}
	if data, err := os.ReadFile(dirty); err != nil || string(data) != "unfinished work" {
		t.Fatalf("dirty work changed: %q, %v", data, err)
	}
}
