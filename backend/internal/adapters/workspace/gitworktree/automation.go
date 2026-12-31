package gitworktree

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/gitdefault"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

// AutomationPlan is a fresh read of the complete registry. Transport URLs
// remain local to the adapter and never enter a run, prompt or Git config.
type AutomationPlan struct {
	Repositories []domain.AutomationRepository
	urls         []string
}

type AutomationRegistry interface {
	GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
	ListWorkspaceRepos(context.Context, string) ([]domain.WorkspaceRepoRecord, error)
}

func PlanAutomation(ctx context.Context, store AutomationRegistry, id domain.ProjectID) (AutomationPlan, error) {
	var empty AutomationPlan
	project, found, err := store.GetProject(ctx, string(id))
	if err != nil || !found || id == "" || project.ID != string(id) || !project.ArchivedAt.IsZero() || !filepath.IsAbs(project.Path) {
		return empty, errors.New("active registered Git project required")
	}
	root, err := filepath.EvalSymlinks(project.Path)
	if err != nil {
		return empty, errors.New("registered repository unavailable")
	}
	repos := []domain.AutomationRepository{{Name: domain.RootWorkspaceRepoName, RelativePath: ".", Branch: project.Config.WorktreeBaseBranch()}}
	switch project.Kind.WithDefault() {
	case domain.ProjectKindSingleRepo:
	case domain.ProjectKindWorkspace:
		children, err := store.ListWorkspaceRepos(ctx, project.ID)
		if err != nil || len(children) == 0 {
			return empty, errors.New("workspace has no available child registry")
		}
		paths := map[string]bool{".git": true}
		names := map[string]bool{domain.RootWorkspaceRepoName: true}
		for _, child := range children {
			rel := child.RelativePath
			key := strings.ToLower(rel)
			if child.ProjectID != id || child.GitStatus.WithDefault() != domain.GitStatusReady || child.Name == "" || names[child.Name] ||
				validatePathComponent("name", child.Name) != nil || !filepath.IsLocal(rel) || validatePathComponent("child", rel) != nil || paths[key] {
				return empty, errors.New("workspace contains an unavailable, unsafe or duplicate child")
			}
			paths[key], names[child.Name] = true, true
			branch := child.DefaultBranch
			if branch == domain.DefaultBranchAuto {
				branch = ""
			}
			repos = append(repos, domain.AutomationRepository{Name: child.Name, RelativePath: rel, Branch: branch})
		}
	default:
		return empty, errors.New("worktree automation requires a repository or workspace")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resolver := gitdefault.New("", automationGit)
	plan := AutomationPlan{Repositories: repos}
	for i := range repos {
		r := &repos[i]
		path := filepath.Join(root, r.RelativePath)
		// Git searches parents. A missing child must never resolve to the root.
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return empty, fmt.Errorf("repository %q unavailable", r.Name)
		}
		top, err := automationGit(ctx, "git", "-C", path, "rev-parse", "--show-toplevel")
		if err != nil || filepath.Clean(strings.TrimSpace(string(top))) != path {
			return empty, fmt.Errorf("invalid registered checkout %q", r.Name)
		}
		target, url, err := resolver.LiveBranch(ctx, path, r.Branch, i != 0)
		if err != nil {
			return empty, fmt.Errorf("cannot resolve live default branch for %q", r.Name)
		}
		plan.urls = append(plan.urls, url)
		r.Remote, r.Branch = target.Remote, target.Branch
	}
	return plan, nil
}

// No Git environment overrides, template hooks, recursive submodules or
// project filters. The transport is daemon-only. Never echo URLs/stderr.
func automationGit(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := aoprocess.CommandContext(ctx, binary, append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "submodule.recurse=false"}, args...)...)
	aoprocess.ConfigureTreeCancellation(cmd)
	cmd.WaitDelay = time.Second
	// In particular, ls-remote must not discover Git settings from the
	// daemon's current working directory.
	cmd.Dir = filepath.VolumeName(os.TempDir()) + string(filepath.Separator)
	for _, key := range []string{"PATH", "SystemRoot", "HOME", "USERPROFILE", "TMPDIR", "TEMP", "TMP", "SSH_AUTH_SOCK"} {
		if value := os.Getenv(key); value != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=Never", "GIT_ALLOW_PROTOCOL=file:https:ssh:git:http", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	return cmd.Output()
}

// Private bare repositories keep even Git metadata, refs, hooks and the
// worktree registry separate from the human checkout. No branch is created.
func (p AutomationPlan) Materialize(ctx context.Context, root string, pin func([]domain.AutomationRepository) error) error {
	if len(p.Repositories) == 0 || len(p.urls) != len(p.Repositories) {
		return ErrUnsafePath
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	bare := func(i int) string { return filepath.Join(root, fmt.Sprintf("git-%d", i)) }
	for i := range p.Repositories {
		r := &p.Repositories[i]
		if _, err := automationGit(ctx, "git", "init", "--bare", "--template=", "--", bare(i)); err != nil {
			return fmt.Errorf("cannot initialize private repository %q", r.Name)
		}
		if _, err := automationGit(ctx, "git", "-C", bare(i), "fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--", p.urls[i], "refs/heads/"+r.Branch+":refs/ao/base"); err != nil {
			return fmt.Errorf("cannot fetch %s/%s for %q", r.Remote, r.Branch, r.Name)
		}
		sha, err := automationGit(ctx, "git", "-C", bare(i), "rev-parse", "--verify", "refs/ao/base^{commit}")
		if err != nil {
			return fmt.Errorf("cannot pin %q", r.Name)
		}
		r.SHA = strings.TrimSpace(string(sha))
	}
	if err := pin(p.Repositories); err != nil {
		return err
	}
	for i, r := range p.Repositories {
		path := filepath.Join(root, "checkout", r.RelativePath)
		// Never overlay a tracked directory or traverse a root-tree symlink.
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("occupied checkout path for %q", r.Name)
		}
		if _, err := automationGit(ctx, "git", "-C", bare(i), "worktree", "add", "--detach", "--", path, r.SHA); err != nil {
			return fmt.Errorf("cannot create private worktree for %q", r.Name)
		}
		// Git chooses the registration basename, which can differ from
		// the checkout's basename. Keep it outside the published checkout.
		entries, err := os.ReadDir(filepath.Join(bare(i), "worktrees"))
		if err != nil || len(entries) != 1 || !entries[0].IsDir() {
			return ErrUnsafePath
		}
		if err := os.WriteFile(filepath.Join(bare(i), "ao-registration"), []byte(entries[0].Name()), 0600); err != nil {
			return fmt.Errorf("cannot record private worktree for %q", r.Name)
		}
	}
	return nil
}

// The reservation is derived from durable identity, never a project path or
// worker input. A marker outside the checkout guards against replacement.
func invocationIdentity(rec domain.SessionRecord) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d", rec.ProjectID, rec.ID, *rec.AutomationRunID, rec.CreatedAt.UnixNano()))))
}

// EvalSymlinks also expands Windows short names and restores on-disk case.
// Accept a spelling change only if no component redirects the managed path.
func automationBase(base string) (string, error) {
	if !filepath.IsAbs(base) || filepath.Clean(base) != base {
		return "", ErrUnsafePath
	}
	physical, err := filepath.EvalSymlinks(base)
	if err != nil || physical == base {
		return physical, err
	}
	for dir := base; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", ErrUnsafePath
		}
	}
	return physical, nil
}

func ReserveAutomation(base string, rec domain.SessionRecord) (string, error) {
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	physical, err := automationBase(base)
	if err != nil {
		return "", err
	}
	owner := invocationIdentity(rec)
	root := filepath.Join(physical, owner)
	for _, suffix := range []string{".removing", ".removing.owner"} {
		if _, err := os.Lstat(root + suffix); !errors.Is(err, os.ErrNotExist) {
			return "", ErrUnsafePath
		}
	}
	if err := os.Mkdir(root, 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(root, "owner"), []byte(owner), 0600); err != nil {
		return "", err
	}
	return root, nil
}

func ReclaimAutomation(ctx context.Context, base string, rec domain.SessionRecord, pins []domain.AutomationRepository) error {
	if !rec.IsTerminated || !rec.AutomationInvocation || rec.AutomationRunID == nil ||
		rec.Metadata.RuntimeHandleID != "" || rec.Metadata.RuntimeLaunchID != "" {
		return ErrUnsafePath
	}
	physical, err := automationBase(base)
	if errors.Is(err, os.ErrNotExist) && rec.Metadata.WorkspacePath == "" {
		return nil
	}
	if err != nil {
		return err
	}
	owner := invocationIdentity(rec)
	if path := rec.Metadata.WorkspacePath; path != "" && path != filepath.Join(physical, owner, "checkout") {
		return ErrUnsafePath
	}
	managed, err := os.OpenRoot(physical)
	if err != nil {
		return err
	}
	defer managed.Close()
	pending := owner + ".removing"
	if info, err := managed.Lstat(owner); err == nil {
		if !info.IsDir() || !automationFileMatches(managed, filepath.Join(owner, "owner"), owner) {
			return ErrUnsafePath
		}
		for _, name := range []string{pending, pending + ".owner"} {
			if _, err := managed.Lstat(name); !errors.Is(err, os.ErrNotExist) {
				return ErrUnsafePath
			}
		}
		if rec.Metadata.WorkspacePath != "" {
			if len(pins) == 0 || pins[0].RelativePath != "." {
				return ErrUnsafePath
			}
			for i, pin := range pins {
				if !verifiedAutomationCheckout(managed, owner, i, pin.RelativePath) {
					return ErrUnsafePath
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Only a validated run is moved into the removal namespace. A
		// replacement at the old path must never be swept up on retry.
		if err := managed.Rename(owner, pending); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return drainAutomation(ctx, managed, owner, pending)
}

// Inspect each component before reading either end of a Git link. Do not
// run Git in, or follow a gitdir supplied by, a stopped worker's checkout.
func verifiedAutomationCheckout(managed *os.Root, owner string, i int, rel string) bool {
	if i != 0 && (!filepath.IsLocal(rel) || validatePathComponent("child", rel) != nil) {
		return false
	}
	checkout := filepath.Join(owner, "checkout", rel)
	repo := filepath.Join(owner, fmt.Sprintf("git-%d", i))
	registrations := filepath.Join(repo, "worktrees")
	for _, dir := range []string{checkout, repo, registrations} {
		if info, err := managed.Lstat(dir); err != nil || !info.IsDir() {
			return false
		}
	}
	entries, err := fs.ReadDir(managed.FS(), filepath.ToSlash(registrations))
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return false
	}
	name := entries[0].Name()
	registration := filepath.Join(registrations, name)
	gitfile := filepath.Join(checkout, ".git")
	return automationFileMatches(managed, filepath.Join(repo, "ao-registration"), name) &&
		automationFileMatches(managed, gitfile, "gitdir: "+filepath.ToSlash(filepath.Join(managed.Name(), registration))+"\n") &&
		automationFileMatches(managed, filepath.Join(registration, "gitdir"), filepath.ToSlash(filepath.Join(managed.Name(), gitfile))+"\n")
}

func automationFileMatches(managed *os.Root, name, want string) bool {
	info, err := managed.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(want)) {
		return false
	}
	data, err := managed.ReadFile(name)
	return err == nil && string(data) == want
}

// Keep the owner marker outside every recursive removal. The final rename
// leaves proof even if interrupted between unlinking the empty directory
// and retiring the marker. No recursive removal is allowed in that state.
func drainAutomation(ctx context.Context, managed *os.Root, owner, pending string) error {
	receipt := pending + ".owner"
	_, err := managed.Lstat(receipt)
	finalizing := err == nil
	if finalizing && !automationFileMatches(managed, receipt, owner) {
		return ErrUnsafePath
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	info, err := managed.Lstat(pending)
	if errors.Is(err, os.ErrNotExist) {
		if finalizing {
			return managed.Remove(receipt)
		}
		return nil
	}
	if err != nil || !info.IsDir() {
		return ErrUnsafePath
	}
	if !finalizing {
		marker := filepath.Join(pending, "owner")
		if !automationFileMatches(managed, marker, owner) {
			return ErrUnsafePath
		}
		entries, err := fs.ReadDir(managed.FS(), pending)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() == "owner" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := managed.RemoveAll(filepath.Join(pending, entry.Name())); err != nil {
				return err
			}
		}
		if err := managed.Rename(marker, receipt); err != nil {
			return err
		}
	}
	if err := managed.Remove(pending); err != nil {
		return err
	}
	return managed.Remove(receipt)
}
