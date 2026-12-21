package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/gitdefault"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func (m *Service) WorkspaceRepoCandidates(ctx context.Context, id domain.ProjectID) ([]string, error) {
	_, candidates, err := m.workspaceCandidates(ctx, id, "")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		names = append(names, candidate.Name)
	}
	return names, nil
}

// Both discovery and registration use the same host-side scan. A supplied
// name only selects a result, never a path to inspect.
func (m *Service) workspaceCandidates(ctx context.Context, id domain.ProjectID, selected string) (domain.ProjectRecord, []domain.WorkspaceRepoRecord, error) {
	if err := validateProjectID(id); err != nil {
		return domain.ProjectRecord{}, nil, err
	}
	row, ok, err := m.store.GetProject(ctx, string(id))
	if err != nil {
		return domain.ProjectRecord{}, nil, apierr.Internal("PROJECT_LOAD_FAILED", "Failed to load project")
	}
	if !ok || !row.ArchivedAt.IsZero() {
		return domain.ProjectRecord{}, nil, apierr.NotFound("PROJECT_NOT_FOUND", "Unknown project")
	}
	if row.Kind != domain.ProjectKindWorkspace {
		return domain.ProjectRecord{}, nil, apierr.Invalid("WORKSPACE_REQUIRED", "Only workspace projects can add repositories", nil)
	}
	if err := validateWorkspaceParent(ctx, row.Path); err != nil {
		return domain.ProjectRecord{}, nil, err
	}
	if !isGitRepo(row.Path) {
		return domain.ProjectRecord{}, nil, apierr.Invalid("INVALID_PATH", "The workspace root must be a Git repository", nil)
	}
	current, err := m.store.ListWorkspaceRepos(ctx, row.ID)
	if err != nil {
		return domain.ProjectRecord{}, nil, apierr.Internal("PROJECT_LOAD_FAILED", "Failed to load workspace repositories")
	}
	registered := make(map[string]bool, len(current))
	for _, repo := range current {
		registered[repo.Name] = repo.GitStatus.WithDefault() == domain.GitStatusReady
	}
	children, err := detectWorkspaceChildren(ctx, row.Path, id, m.clock().UTC(), func(name string) bool {
		return (selected == "" || selected == name) && !registered[name] &&
			name != domain.RootWorkspaceRepoName && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "\\\r\n")
	})
	if err != nil {
		return domain.ProjectRecord{}, nil, err
	}
	var candidates []domain.WorkspaceRepoRecord
	for _, child := range children {
		if child.GitStatus == domain.GitStatusReady {
			candidates = append(candidates, child)
		}
	}
	return row, candidates, nil
}

func (m *Service) AddWorkspaceRepo(ctx context.Context, id domain.ProjectID, name string) (Project, error) {
	m.addMu.Lock()
	defer m.addMu.Unlock()

	if name == "" {
		return Project{}, apierr.Invalid("WORKSPACE_SELECTION_INVALID", "Choose a repository to add", nil)
	}
	row, candidates, err := m.workspaceCandidates(ctx, id, name)
	if err != nil {
		return Project{}, err
	}
	if len(candidates) != 1 {
		return Project{}, apierr.Invalid("WORKSPACE_SELECTION_INVALID", "Choose an unregistered direct child repository with a commit and an origin remote", nil)
	}
	if err := excludeWorkspaceChild(ctx, row, name); err != nil {
		return Project{}, err
	}
	added, err := m.store.AddWorkspaceRepo(ctx, row.Path, candidates[0])
	if err != nil {
		return Project{}, apierr.Internal("WORKSPACE_REPO_ADD_FAILED", "Failed to register workspace repository")
	}
	if !added {
		return Project{}, apierr.Conflict("WORKSPACE_CHANGED", "The workspace changed. Refresh and try again.", nil)
	}
	result, err := m.Get(ctx, id)
	if err != nil {
		return Project{}, err
	}
	return *result.Project, nil
}

// The common exclude file applies to linked root worktrees on every branch.
// Unlike committing .gitignore, this leaves the user's index and edits alone.
func excludeWorkspaceChild(ctx context.Context, row domain.ProjectRecord, name string) error {
	parent := row.Path
	tracked, err := gitOutput(ctx, parent, "--literal-pathspecs", "ls-files", "--", name)
	if err != nil || tracked != "" {
		return apierr.Invalid("WORKSPACE_PARENT_INDEX_FAILED", "The workspace root must not track files or a submodule at the repository path", nil)
	}
	if err := checkWorkspaceBase(ctx, row, name); err != nil {
		return err
	}
	failed := apierr.Invalid("WORKSPACE_EXCLUDE_FAILED", "The workspace root could not ignore this repository. Add it to the root .gitignore and retry.", nil)
	common, err := gitOutput(ctx, parent, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return failed
	}
	root, err := os.OpenRoot(strings.TrimSpace(common))
	if err != nil {
		return failed
	}
	defer root.Close()
	if err := root.Mkdir("info", 0o750); err != nil && !errors.Is(err, os.ErrExist) {
		return failed
	}
	// A match in the current checkout could come from a local .gitignore
	// edit that future checkouts won't see. Persist the exact rule once.
	existing, err := root.ReadFile("info/exclude")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failed
	}
	literal := strings.NewReplacer("*", "\\*", "?", "\\?", "[", "\\[").Replace(name)
	rule := "/" + literal + "/"
	if !strings.Contains("\n"+string(existing)+"\n", "\n"+rule+"\n") {
		if err := checkLinkedWorkspaceFiles(ctx, parent, name); err != nil {
			return err
		}
		f, err := root.OpenFile("info/exclude", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return failed
		}
		_, err = f.WriteString("\n" + rule + "\n")
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return failed
		}
	}
	if _, err := gitOutput(ctx, parent, "check-ignore", "-q", "--", name); err != nil {
		return failed
	}
	return nil
}

// A staged deletion can leave an empty index path while new tasks still
// check out a tracked tree there. Mirror resolveWorkspaceRootRefs without
// modifying the repository when a legacy root has no recorded default.
func checkWorkspaceBase(ctx context.Context, row domain.ProjectRecord, name string) error {
	branch := strings.TrimSpace(row.Config.WorktreeBaseBranch())
	if branch == "" {
		out, err := gitOutput(ctx, row.Path, "config", "--local", "--get", gitdefault.ManagedDefaultConfigKey)
		if err == nil {
			branch = strings.TrimSpace(out)
		}
	}
	refs := gitdefault.ConfiguredBaseRefCandidates(branch)
	if branch == "" {
		refs = []string{"HEAD"}
	}
	for _, ref := range refs {
		sha, err := gitOutput(ctx, row.Path, "rev-parse", "--verify", "--quiet", "--end-of-options", ref)
		if err != nil {
			continue
		}
		tracked, err := gitOutput(ctx, row.Path, "--literal-pathspecs", "ls-tree", strings.TrimSpace(sha), "--", name)
		if err != nil {
			break
		}
		if tracked != "" {
			return apierr.Invalid("WORKSPACE_BASE_CONFLICT", "The workspace base branch already tracks this path. Choose a different folder.", nil)
		}
		return nil
	}
	return apierr.Invalid("WORKSPACE_BASE_UNAVAILABLE", "Could not inspect the workspace base branch. Check the default branch in project settings.", nil)
}

// StashUncommitted builds a fresh index, so the shared exclude can hide
// staged files as well as untracked ones. Check each linked index before
// appending the rule, even if the folder is absent from the working tree.
func checkLinkedWorkspaceFiles(ctx context.Context, parent, name string) error {
	failed := apierr.Invalid("WORKSPACE_WORKTREE_CHECK_FAILED", "Could not check linked worktrees for existing files", nil)
	main, err := os.Stat(parent)
	if err != nil {
		return failed
	}
	out, err := gitOutput(ctx, parent, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return failed
	}
	for field := range strings.SplitSeq(out, "\x00") {
		path, ok := strings.CutPrefix(field, "worktree ")
		if !ok {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return failed
		}
		if os.SameFile(main, info) {
			continue
		}
		files, err := gitOutput(ctx, path, "--literal-pathspecs", "ls-files", "--cached", "--others", "--exclude-standard", "--", name)
		if err != nil {
			return failed
		}
		if files != "" {
			return apierr.Conflict("WORKSPACE_LINKED_FILES", "Another checkout has files at "+filepath.Join(path, name)+". Move those files or choose a different repository folder.", nil)
		}
	}
	return nil
}
