package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

// When another worktree holds the orchestrator branch, the spawn moves to
// <branch>-N. Replacement must accept that branch instead of failing a
// running orchestrator with a 500.
func TestVerifyOrchestratorReplacementBranch(t *testing.T) {
	s := &Service{dataDir: t.TempDir()}
	project := domain.ProjectRecord{ID: "repro"}
	session := func(branch string) domain.Session {
		var sess domain.Session
		sess.ID = "repro-4"
		sess.Kind = domain.KindOrchestrator
		sess.Metadata.Branch = branch
		return sess
	}

	for _, branch := range []string{"", "ao/repro-orchestrator", "ao/repro-orchestrator-2", "ao/repro-orchestrator-13"} {
		if err := s.verifyOrchestratorReplacement(project, session(branch)); err != nil {
			t.Errorf("branch %q: unexpected error: %v", branch, err)
		}
	}

	for _, branch := range []string{"ao/repro-orchestrator-", "ao/repro-orchestrator-x", "ao/repro-orchestrator2", "ao/other-orchestrator", "main"} {
		err := s.verifyOrchestratorReplacement(project, session(branch))
		var apiErr *apierr.Error
		if !errors.As(err, &apiErr) || apiErr.Code != "ORCHESTRATOR_REPLACEMENT_UNVERIFIED" {
			t.Errorf("branch %q: got %v, want ORCHESTRATOR_REPLACEMENT_UNVERIFIED", branch, err)
		}
	}
}

func TestVerifyOrchestratorReplacementCustomPrefix(t *testing.T) {
	s := &Service{dataDir: t.TempDir()}
	for _, kind := range []domain.ProjectKind{domain.ProjectKindSingleRepo, domain.ProjectKindWorkspace} {
		project := domain.ProjectRecord{ID: "repro", Kind: kind, Config: domain.ProjectConfig{SessionPrefix: "work"}}
		base := "work/work-orchestrator"
		if kind == domain.ProjectKindWorkspace {
			base = "work/repro-4"
		}
		fallback := "ao/" + strings.TrimPrefix(base, "work/")
		for _, branch := range []string{base, base + "-2", fallback, fallback + "-2"} {
			sess := domain.Session{SessionRecord: domain.SessionRecord{ID: "repro-4", Kind: domain.KindOrchestrator, Metadata: domain.SessionMetadata{Branch: branch, WorkspacePath: t.TempDir()}}}
			if err := s.verifyOrchestratorReplacement(project, sess); err != nil {
				t.Errorf("%s: %v", branch, err)
			}
		}
	}
}

func TestSpawnOrchestratorVerifiesPreservedLegacyWorktree(t *testing.T) {
	for _, tc := range []struct{ namespace, suffix string }{{"", ""}, {"", "-2"}, {"dev/", "-2"}} {
		t.Run(tc.namespace+tc.suffix, func(t *testing.T) {
			ctx := context.Background()
			repo := newWorkspaceRepo(t)
			runGit(t, repo, "branch", "-M", "main")
			ws, err := gitworktree.New(gitworktree.Options{ManagedRoot: t.TempDir(), RepoResolver: gitworktree.StaticRepoResolver{"mer": repo}})
			if err != nil {
				t.Fatal(err)
			}
			old, err := ws.Create(ctx, ports.WorkspaceConfig{ProjectID: "mer", SessionID: "mer-old", Kind: domain.KindOrchestrator, SessionPrefix: "work", Branch: "ao/" + tc.namespace + "work-orchestrator" + tc.suffix, BaseBranch: "main"})
			if err != nil {
				t.Fatal(err)
			}
			dirty := filepath.Join(old.Path, "keep.txt")
			if err := os.WriteFile(dirty, []byte("unfinished work"), 0600); err != nil {
				t.Fatal(err)
			}
			st := newFakeStore()
			project := domain.ProjectRecord{ID: "mer", Path: repo, Config: domain.ProjectConfig{SessionPrefix: "work"}}
			st.projects["mer"] = project
			st.sessions["mer-old"] = domain.SessionRecord{ID: "mer-old", ProjectID: "mer", Kind: domain.KindOrchestrator, IsTerminated: true, Metadata: domain.SessionMetadata{WorkspacePath: old.Path, Branch: old.Branch}}
			dataDir := t.TempDir()
			if tc.namespace != "" {
				t.Setenv("HOME", dataDir)
				dataDir = filepath.Join(dataDir, ".ao", "dev", "data")
			}
			commander := &fakeCommander{spawnFunc: func(cfg ports.SpawnConfig) domain.SessionRecord {
				if cfg.RequestedMode != domain.SessionModeTUI {
					t.Fatalf("mode = %s", cfg.RequestedMode)
				}
				branch := sessionmanager.DefaultSpawnBranch("mer-new", cfg.Kind, project, domain.ProjectKindSingleRepo, dataDir)
				current, err := ws.Create(ctx, ports.WorkspaceConfig{ProjectID: "mer", SessionID: "mer-new", Kind: cfg.Kind, SessionPrefix: "work", Branch: branch, BaseBranch: "main"})
				if err != nil {
					t.Fatal(err)
				}
				return domain.SessionRecord{ID: "mer-new", ProjectID: "mer", Kind: cfg.Kind, Mode: cfg.RequestedMode, Metadata: domain.SessionMetadata{Branch: current.Branch, WorkspacePath: current.Path}}
			}}
			svc := &Service{manager: commander, store: st, dataDir: dataDir}
			rec, err := svc.SpawnOrchestrator(ctx, "mer", false, domain.SessionModeTUI, "")
			if err != nil {
				t.Fatal(err)
			}
			if rec.Metadata.Branch != old.Branch || rec.Metadata.WorkspacePath != old.Path {
				t.Fatalf("replacement = %+v", rec.Metadata)
			}
			if data, err := os.ReadFile(dirty); err != nil || string(data) != "unfinished work" {
				t.Fatalf("dirty work changed: %q, %v", data, err)
			}
			if got := strings.TrimSpace(runGit(t, old.Path, "branch", "--show-current")); got != old.Branch {
				t.Fatalf("existing branch changed to %q", got)
			}
		})
	}
}
