package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestGeneratedBranchFallbackKeepsDevelopmentNamespace(t *testing.T) {
	git := requireGit(t)
	root := t.TempDir()
	repo := setupOriginClone(t, git, filepath.Join(root, "repo"))
	ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, git, repo, "branch", "work/dev")
	got, err := ws.resolveGeneratedBranch(context.Background(), []string{repo}, "work/dev/task/root", "ao/dev/task/root")
	if err != nil || got != "ao/dev/task/root" {
		t.Fatalf("branch = %q, err = %v", got, err)
	}
	// An existing child ref does not block a sibling in the requested namespace.
	got, err = ws.resolveGeneratedBranch(context.Background(), []string{repo}, "work/production/task/root", "ao/production/task/root")
	if err != nil || got != "work/production/task/root" {
		t.Fatalf("branch = %q, err = %v", got, err)
	}
}

func TestGeneratedBranchRemoteAncestorRemainsPushable(t *testing.T) {
	for _, childOnly := range []bool{false, true} {
		t.Run(fmt.Sprint(childOnly), func(t *testing.T) {
			git := requireGit(t)
			root := t.TempDir()
			repo := setupOriginClone(t, git, filepath.Join(root, "root"))
			conflict := repo
			if childOnly {
				conflict = setupOriginClone(t, git, filepath.Join(root, "child"))
			}
			// Publish dev without creating a local dev branch, then fetch the evidence.
			runGit(t, git, conflict, "push", "origin", "main:refs/heads/dev")
			runGit(t, git, conflict, "fetch", "origin")
			ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
			if err != nil {
				t.Fatal(err)
			}
			if exists, err := ws.refExists(context.Background(), conflict, "refs/heads/dev"); err != nil || exists {
				t.Fatalf("local dev = %v, %v", exists, err)
			}
			var paths []string
			if childOnly {
				info, err := ws.CreateWorkspaceProject(context.Background(), ports.WorkspaceProjectConfig{ProjectID: "proj", SessionID: "task", Kind: domain.KindWorker, RootRepoPath: repo, BaseBranch: "main", Branch: "dev/task/root", BranchFallback: "ao/task/root", Repos: []ports.WorkspaceProjectRepoConfig{{Name: "child", RepoPath: conflict, RelativePath: "child", BaseBranch: "main"}}})
				if err != nil {
					t.Fatal(err)
				}
				for _, wt := range info.Worktrees {
					paths = append(paths, wt.Path)
				}
			} else {
				info, err := ws.Create(context.Background(), ports.WorkspaceConfig{ProjectID: "proj", SessionID: "task", Branch: "dev/task/root", BranchFallback: "ao/task/root", BaseBranch: "main"})
				if err != nil {
					t.Fatal(err)
				}
				paths = []string{info.Path}
			}
			for _, path := range paths {
				// Both the task root and sibling PR branches must actually push to origin.
				branch := gitOutput(t, git, path, "branch", "--show-current")
				runGit(t, git, path, "push", "origin", branch)
				if branch != "ao/task/root" {
					t.Fatalf("branch = %q", branch)
				}
				runGit(t, git, path, "branch", "ao/task/fix")
				runGit(t, git, path, "push", "origin", "ao/task/fix")
			}
		})
	}
}

func TestGeneratedBranchRemoteFallbackConflict(t *testing.T) {
	git := requireGit(t)
	root := t.TempDir()
	repo := setupOriginClone(t, git, filepath.Join(root, "repo"))
	runGit(t, git, repo, "push", "origin", "main:refs/heads/dev", "main:refs/heads/ao")
	runGit(t, git, repo, "fetch", "origin")
	ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ws.Create(context.Background(), ports.WorkspaceConfig{ProjectID: "proj", SessionID: "task", Branch: "dev/task/root", BranchFallback: "ao/task/root", BaseBranch: "main"})
	if !errors.Is(err, ports.ErrWorkspaceBranchInvalid) {
		t.Fatalf("expected actionable prefix conflict, got %v", err)
	}
}

func TestGeneratedBranchRemoteAncestorMatchesWholeBranch(t *testing.T) {
	git := requireGit(t)
	root := t.TempDir()
	repo := setupOriginClone(t, git, filepath.Join(root, "repo"))
	runGit(t, git, repo, "push", "origin", "main:refs/heads/release/dev")
	runGit(t, git, repo, "fetch", "origin")
	ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
	if err != nil {
		t.Fatal(err)
	}
	for _, branch := range []string{"dev/task/root", "HEAD/task/root"} {
		got, err := ws.resolveGeneratedBranch(context.Background(), []string{repo}, branch, "ao/task/root")
		if err != nil || got != branch {
			t.Fatalf("%s resolved to %q, %v", branch, got, err)
		}
	}
}
