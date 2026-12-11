package memories

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

type boundedOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("git output exceeds memory sync limit")
	}
	return b.Buffer.Write(p)
}

func (b *boundedOutput) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{b}, r)
}

// Git commands cannot prompt in the daemon and are bounded by the sync context.
func git(ctx context.Context, directory string, args ...string) (string, error) {
	cmd := process.CommandContext(ctx, "git", append([]string{"--literal-pathspecs", "-C", directory}, args...)...)
	process.ConfigureTreeCancellation(cmd)
	// Inherited worktree/index overrides must never redirect this operation.
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE":
			continue
		}
		cmd.Env = append(cmd.Env, value)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	cmd.WaitDelay = time.Second
	stdout := boundedOutput{limit: 4 << 20}
	stderr := boundedOutput{limit: 64 << 10}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// Git diagnostics can include credential-bearing remote URLs. Keep them out
		// of the API and logs; users can inspect the repository on its host.
		return "", fmt.Errorf("git %s failed; check repository access, Git identity and upstream on this host", args[0])
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}
func repository(ctx context.Context, directory string) bool {
	top, err := git(ctx, directory, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(top)
	return err == nil && resolved == directory
}

// Sync commits Markdown changes and fast-forwards/pushes the configured upstream.
func (s *Service) Sync(ctx context.Context, projectID, directory string) error {
	if directory == "" {
		return apierr.Invalid("MEMORY_ROOT_REQUIRED", "The opened memory folder is required", nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	root, _, state, err := s.open(ctx, projectID, directory, true)
	if err != nil {
		return err
	}
	defer closeRoot(root, state)
	err = syncRepository(ctx, root, directory)
	if err != nil {
		state.syncError = err.Error()
		return apierr.Conflict("MEMORY_SYNC_FAILED", err.Error(), nil)
	}
	state.syncError = ""
	state.lastSync = time.Now().UTC().Format(time.RFC3339)
	return nil
}
func syncRepository(ctx context.Context, root *os.Root, directory string) error {
	if !repository(ctx, directory) {
		return errors.New("the memory folder must itself be a Git repository root. Use a private repository for personal memories")
	}
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		location, err := git(ctx, directory, "rev-parse", "--git-path", marker)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(location) {
			location = filepath.Join(directory, location)
		}
		if _, err := os.Stat(location); err == nil {
			return errors.New("finish the existing Git merge, rebase or cherry-pick on this host before syncing memories")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	branch, err := git(ctx, directory, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return errors.New("check out a branch with an upstream before syncing memories")
	}
	upstream, err := git(ctx, directory, "for-each-ref", "--format=%(upstream:remotename)%00%(upstream:remoteref)", branch)
	if err != nil {
		return err
	}
	parts := strings.Split(upstream, "\x00")
	if len(parts) != 2 || parts[0] == "" || parts[0] == "." || !strings.HasPrefix(parts[1], "refs/heads/") {
		return errors.New("set a remote upstream branch on this host before syncing memories")
	}
	// Never include unrelated staged files. Only Markdown paths are eligible.
	// Enumerate renames as deletion/addition pairs so both paths are validated
	// and included in the commit, regardless of the repository's rename settings.
	staged, err := git(ctx, directory, "diff", "--no-renames", "--cached", "--name-only", "-z")
	if err != nil {
		return err
	}
	// Track all commit paths separately from those needing staging. A staged
	// deletion is absent from the index and worktree, so git add cannot match it.
	changed := map[string]bool{}
	for _, name := range strings.Split(staged, "\x00") {
		if name != "" && validPath(name) != nil {
			return errors.New("unrelated files are staged. Commit or unstage them on this host before syncing memories")
		}
		if name != "" {
			changed[name] = false
		}
	}
	for _, args := range [][]string{{"diff", "--no-renames", "--name-only", "-z"}, {"ls-files", "--others", "--exclude-standard", "-z"}} {
		output, err := git(ctx, directory, args...)
		if err != nil {
			return err
		}
		for _, name := range strings.Split(output, "\x00") {
			if name != "" && validPath(name) == nil {
				changed[name] = true
			}
		}
	}
	names := []string{}
	toStage := []string{}
	for name, needsStaging := range changed {
		if err := checkPath(root, name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		names = append(names, name)
		if needsStaging {
			toStage = append(toStage, name)
		}
	}
	if len(names) > 0 {
		if len(toStage) > 0 {
			args := append([]string{"add", "-A", "--"}, toStage...)
			if _, err := git(ctx, directory, args...); err != nil {
				return err
			}
		}
		staged, err = git(ctx, directory, "diff", "--no-renames", "--cached", "--name-only", "-z")
		if err != nil {
			return err
		}
		if staged != "" {
			for _, name := range strings.Split(staged, "\x00") {
				if name != "" && validPath(name) != nil {
					return errors.New("unrelated staged files appeared; sync stopped before committing")
				}
			}
			commitArgs := append([]string{"commit", "--only", "-m", "docs: sync agent memories", "--"}, names...)
			if _, err := git(ctx, directory, commitArgs...); err != nil {
				return err
			}
		}
	}
	// Avoid pulling through edits to other files, including user work in flight.
	dirty, err := git(ctx, directory, "status", "--porcelain")
	if err != nil {
		return err
	}
	if dirty != "" {
		return errors.New("other files have uncommitted changes. Commit or move them before syncing memories")
	}
	if _, err := git(ctx, directory, "fetch", "--", parts[0]); err != nil {
		return err
	}
	target, err := git(ctx, directory, "rev-parse", "--verify", "@{upstream}")
	if err != nil {
		return err
	}
	if _, err := git(ctx, directory, "merge", "--ff-only", "--", target); err != nil {
		return errors.New("memory histories diverged or files changed during sync. Resolve the repository on this host, then retry; local commits and remote history are preserved")
	}
	_, err = git(ctx, directory, "push", "--", parts[0], "HEAD:"+parts[1])
	return err
}

// RunOnce re-resolves configuration each pass and syncs each physical root once.
func (s *Service) RunOnce(ctx context.Context) error {
	projects, err := s.projects.ListProjects(ctx)
	if err != nil {
		return err
	}
	scopes := []string{""}
	for _, project := range projects {
		if project.ArchivedAt.IsZero() {
			scopes = append(scopes, project.ID)
		}
	}
	seen := map[string]bool{}
	for _, projectID := range scopes {
		if err := ctx.Err(); err != nil {
			return err
		}
		directory, scope, err := s.resolve(ctx, projectID)
		if err != nil || directory == "" || seen[directory] {
			continue
		}
		seen[directory] = true
		if projectID != "" && scope == "host" {
			projectID = ""
		}
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		repo := repository(probe, directory)
		cancel()
		if repo {
			_ = s.Sync(ctx, projectID, directory)
		}
	}
	return nil
}

// Start runs periodic sync until the daemon context is cancelled.
func (s *Service) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.RunOnce(ctx)
		ticker := time.NewTicker(SyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.RunOnce(ctx)
			}
		}
	}()
	return done
}
