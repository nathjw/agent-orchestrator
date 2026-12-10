package gitworktree

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestCreateSkipsDescendantBranchCollision(t *testing.T) {
	for _, tc := range []struct {
		name      string
		workspace bool
		child     bool
		remote    bool
		fresh     bool
	}{
		{name: "single local", fresh: true},
		{name: "single remote", fresh: true, remote: true},
		{name: "workspace root", workspace: true},
		{name: "workspace child", workspace: true, child: true},
		{name: "fresh workspace root", workspace: true, fresh: true},
		{name: "fresh workspace remote child", workspace: true, child: true, remote: true, fresh: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git := requireGit(t)
			root := t.TempDir()
			repo := setupOriginClone(t, git, filepath.Join(root, "repo"))
			conflictRepo := repo
			var children []ports.WorkspaceProjectRepoConfig
			if tc.child {
				conflictRepo = setupOriginClone(t, git, filepath.Join(root, "child"))
				children = []ports.WorkspaceProjectRepoConfig{{Name: "child", RelativePath: "child", RepoPath: conflictRepo, BaseBranch: "main"}}
			}
			const branch = "ao/code-3"
			prefix := "refs/heads/"
			if tc.remote {
				prefix = "refs/remotes/origin/"
			}
			sha := gitOutput(t, git, conflictRepo, "rev-parse", "HEAD")
			// Both the initial name and its first suffix are blocked by children.
			for _, name := range []string{branch + "/import", branch + "-2/import"} {
				runGit(t, git, conflictRepo, "update-ref", prefix+name, sha)
			}
			// Packed refs must be checked too; filesystem directory checks miss them.
			runGit(t, git, conflictRepo, "pack-refs", "--all", "--prune")
			ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
			if err != nil {
				t.Fatal(err)
			}
			var paths []string
			var got string
			if tc.workspace {
				info, err := ws.CreateWorkspaceProject(context.Background(), ports.WorkspaceProjectConfig{
					ProjectID: "proj", SessionID: "code-3", Kind: domain.KindWorker, RootRepoPath: repo,
					Branch: branch, BaseBranch: "main", FreshBranch: tc.fresh, Repos: children,
				})
				if err != nil {
					t.Fatal(err)
				}
				got = info.Root.Branch
				for _, wt := range info.Worktrees {
					paths = append(paths, wt.Path)
				}
			} else {
				info, err := ws.Create(context.Background(), ports.WorkspaceConfig{
					ProjectID: "proj", SessionID: "code-3", Branch: branch, BaseBranch: "main", FreshBranch: tc.fresh,
				})
				if err != nil {
					t.Fatal(err)
				}
				got, paths = info.Branch, []string{info.Path}
			}
			if got != branch+"-3" {
				t.Fatalf("branch = %q, want %q", got, branch+"-3")
			}
			for _, path := range paths {
				if checkedOut := gitOutput(t, git, path, "branch", "--show-current"); checkedOut != got {
					t.Fatalf("%s branch = %q, want %q", path, checkedOut, got)
				}
			}
			for _, name := range []string{branch + "/import", branch + "-2/import"} {
				if preserved := gitOutput(t, git, conflictRepo, "rev-parse", prefix+name); preserved != sha {
					t.Fatalf("existing branch %s changed: %s", name, preserved)
				}
			}
		})
	}
}

func TestExplicitNewBranchRejectsDescendantCollision(t *testing.T) {
	git := requireGit(t)
	root := t.TempDir()
	repo := setupOriginClone(t, git, filepath.Join(root, "repo"))
	runGit(t, git, repo, "branch", "ao/code-3/import")
	ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ws.Create(context.Background(), ports.WorkspaceConfig{
		ProjectID: "proj", SessionID: "code-3", Branch: "ao/code-3", FreshBranch: true, RequireNewBranch: true,
	})
	if !errors.Is(err, ports.ErrWorkspaceBranchAlreadyExists) {
		t.Fatalf("error = %v, want explicit branch conflict", err)
	}
}

func TestBranchNameTakenMatchesWholeNames(t *testing.T) {
	git := requireGit(t)
	root := t.TempDir()
	repo := setupOriginClone(t, git, filepath.Join(root, "repo"))
	runGit(t, git, repo, "branch", "ao/code-30/import")
	runGit(t, git, repo, "update-ref", "refs/remotes/origin/release/ao/code-3", "HEAD")
	runGit(t, git, repo, "update-ref", "refs/remotes/origin/ao/code-4/import", "HEAD")
	runGit(t, git, repo, "update-ref", "refs/remotes/origin/ao/code-5", "HEAD")
	ws, err := New(Options{Binary: git, ManagedRoot: filepath.Join(root, "managed"), RepoResolver: StaticRepoResolver{"proj": repo}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		branch  string
		remotes bool
		want    bool
	}{
		{"ao/code-3", true, false},
		{"HEAD", true, false},
		{"ao/code-30", false, true},
		{"ao/code-4", false, false},
		{"ao/code-4", true, true},
		{"ao/code-5", true, true},
	} {
		got, err := ws.branchNameTaken(context.Background(), repo, tc.branch, tc.remotes)
		if err != nil || got != tc.want {
			t.Errorf("branchNameTaken(%q, remotes=%v) = %v, %v; want %v", tc.branch, tc.remotes, got, err, tc.want)
		}
	}
}
