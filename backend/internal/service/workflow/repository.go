package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type repository struct {
	name, dir, common string
	children          []string
}

// Only the project registry authorises a provider identity. A remote in
// the task checkout can never add a repository to this set.
func githubRepository(origin string) string {
	id, err := domain.ParseRepositoryIdentity(origin)
	if err != nil || id.Host != "github.com" {
		return ""
	}
	return id.Namespace + "/" + id.Name
}

func (a *Implementation) repository(ctx context.Context, name, providerRepo string) (repository, error) {
	db := a.Coordinator.Store
	rec, ok, err := db.GetSession(ctx, a.Run.Root)
	if err != nil || !ok || !filepath.IsAbs(rec.Metadata.WorkspacePath) {
		return repository{}, errors.Join(errors.New("missing session checkout"), err)
	}
	project, ok, err := db.GetProject(ctx, string(rec.ProjectID))
	if err != nil || !ok || project.Kind == domain.ProjectKindScratch {
		return repository{}, errors.Join(errors.New("source requires a registered Git project"), err)
	}
	rows, err := db.ListSessionWorktrees(ctx, rec.ID)
	if err != nil {
		return repository{}, err
	}
	workspace := project.Kind == domain.ProjectKindWorkspace
	repos := []domain.WorkspaceRepoRecord{{Name: domain.RootWorkspaceRepoName, RepoOriginURL: project.RepoOriginURL}}
	if workspace {
		children, err := db.ListWorkspaceRepos(ctx, project.ID)
		if err != nil {
			return repository{}, err
		}
		repos = append(repos, children...)
	} else if name == "" && providerRepo == "" {
		name = domain.RootWorkspaceRepoName
	}
	if providerRepo != "" {
		match := ""
		for _, r := range repos {
			if strings.EqualFold(githubRepository(r.RepoOriginURL), providerRepo) ||
				r.Name == domain.RootWorkspaceRepoName && strings.EqualFold(githubRepository(project.Config.CanonicalRepoURL), providerRepo) {
				if match != "" {
					return repository{}, fmt.Errorf("ambiguous registered repositories for %s", providerRepo)
				}
				match = r.Name
			}
		}
		if match == "" && a.repositories != nil {
			// Claims can canonicalise a registered origin after a GitHub
			// transfer. Never infer that relationship from a basename.
			match, err = a.renamedRepository(ctx, repos, providerRepo)
			if err != nil {
				return repository{}, err
			}
		}
		if match != "" && name != "" && name != match {
			return repository{}, selectionError(fmt.Sprintf("PR repository %s does not match sourceScope.review.repository %q", providerRepo, name))
		}
		if match == "" {
			return repository{}, fmt.Errorf("PR repository %s does not match the authorised session repository", providerRepo)
		}
		name = match
	}
	if name == "" {
		return repository{}, errors.New("workspace design source is ambiguous: set sourceScope.design.repository")
	}
	var selected *domain.WorkspaceRepoRecord
	for i := range repos {
		if repos[i].Name == name {
			selected = &repos[i]
		}
	}
	if selected == nil {
		return repository{}, fmt.Errorf("unknown session repository %q", name)
	}
	rel := filepath.FromSlash(selected.RelativePath)
	if name != domain.RootWorkspaceRepoName && (!filepath.IsLocal(rel) || filepath.Clean(rel) != rel || rel == ".") {
		return repository{}, fmt.Errorf("invalid repository path for %q", name)
	}
	root := rec.Metadata.WorkspacePath
	dir := filepath.Join(root, rel)
	if workspace || len(rows) > 0 {
		found := false
		for _, row := range rows {
			if row.RepoName == name {
				if row.SessionID != rec.ID || row.WorktreePath != dir || found {
					return repository{}, fmt.Errorf("mismatched session worktree for %q", name)
				}
				found = true
			}
		}
		if !found {
			return repository{}, fmt.Errorf("missing session worktree for %q", name)
		}
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return repository{}, fmt.Errorf("session checkout unavailable: %w", err)
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil || actual != filepath.Join(realRoot, rel) {
		return repository{}, fmt.Errorf("missing or symlinked session repository %q", name)
	}
	common, err := gitCommon(ctx, dir)
	if err != nil {
		return repository{}, fmt.Errorf("session repository %q: %w", name, err)
	}
	registered, err := gitCommon(ctx, filepath.Join(project.Path, rel))
	if err != nil || registered != common {
		return repository{}, fmt.Errorf("session repository %q does not belong to the registered Git checkout", name)
	}
	out := repository{name: name, dir: dir, common: common}
	for _, r := range repos {
		child, err := filepath.Rel(dir, filepath.Join(root, filepath.FromSlash(r.RelativePath)))
		if err == nil && child != "." && filepath.IsLocal(child) {
			out.children = append(out.children, filepath.ToSlash(child))
		}
	}
	return out, nil
}

func (a *Implementation) renamedRepository(ctx context.Context, repos []domain.WorkspaceRepoRecord, providerRepo string) (string, error) {
	owner, name, _ := strings.Cut(providerRepo, "/")
	target, err := a.repositories.ResolveGitHubRepository(ctx, owner, name)
	if err != nil || target.ID <= 0 || !strings.EqualFold(target.FullName, providerRepo) {
		return "", fmt.Errorf("cannot verify current GitHub repository %s", providerRepo)
	}
	match := ""
	for _, repo := range repos {
		owner, name, ok := strings.Cut(githubRepository(repo.RepoOriginURL), "/")
		if !ok {
			continue
		}
		registered, err := a.repositories.ResolveGitHubRepository(ctx, owner, name)
		if err != nil || registered.ID != target.ID || !strings.EqualFold(registered.FullName, target.FullName) {
			continue
		}
		if match != "" {
			return "", fmt.Errorf("ambiguous registered repositories for %s", providerRepo)
		}
		match = repo.Name
	}
	return match, nil
}

func gitCommon(ctx context.Context, dir string) (string, error) {
	b, err := gitOutput(ctx, dir, 16384, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	top, common, ok := strings.Cut(strings.TrimSuffix(string(b), "\n"), "\n")
	actual, err := filepath.EvalSymlinks(dir)
	if !ok || err != nil || filepath.Clean(top) != actual {
		return "", errors.New("expected exact Git worktree root")
	}
	return filepath.EvalSymlinks(common)
}

// Object reads use the verified repository's object database without a
// working tree, inherited Git overrides, replacement refs or lazy fetches.
func (r repository) objects(ctx context.Context, limit int, args ...string) ([]byte, error) {
	return gitOutput(ctx, r.common, limit, append([]string{"--bare", "--git-dir=."}, args...)...)
}

func gitOutput(ctx context.Context, dir string, limit int, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "--literal-pathspecs"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0"}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(pipe, int64(limit)+1))
	if len(b) > limit || err != nil {
		_ = cmd.Process.Kill()
	}
	wait := cmd.Wait()
	if len(b) > limit {
		return nil, fmt.Errorf("%w: exceeds %d byte limit", errSelection, limit)
	}
	if err != nil || wait != nil {
		return nil, fmt.Errorf("Git evidence unavailable: %w", errors.Join(err, wait))
	}
	return b, nil
}
