package gitworktree

import (
	"context"
	"path/filepath"
	"testing"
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
