package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func automationGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=test@example.org")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s: %s", args, output)
	return strings.TrimSpace(string(output))
}

func worktreeRemote(t *testing.T, checkout string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo.git")
	writer := filepath.Join(dir, "writer")
	automationGit(t, dir, "init", "--bare", "-b", "main", repo)
	automationGit(t, dir, "clone", repo, writer)
	advanceAutomationMain(t, writer, "first")
	automationGit(t, dir, "clone", repo, checkout)
	return repo, writer
}

func advanceAutomationMain(t *testing.T, writer, content string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(writer, "tracked"), []byte(content), 0600))
	automationGit(t, writer, "add", ".")
	automationGit(t, writer, "commit", "-m", content)
	automationGit(t, writer, "push", "origin", "main")
	return automationGit(t, writer, "rev-parse", "HEAD")
}

func TestWorktreeAutomationFreshMain(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	st := sqlitetest.MustOpen(t)
	root := t.TempDir()
	// Windows EvalSymlinks normalizes drive letters even without a redirect.
	if drive := filepath.VolumeName(root); len(drive) == 2 {
		root = strings.ToLower(drive) + root[len(drive):]
	}
	human := filepath.Join(t.TempDir(), "human")
	_, writer := worktreeRemote(t, human)
	automationGit(t, human, "switch", "-c", "old")
	require.NoError(t, os.WriteFile(filepath.Join(human, "tracked"), []byte("human"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(human, "private"), []byte("untracked"), 0600))
	original := automationGit(t, human, "show-ref")
	enabled := true
	project := domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: now, Config: domain.ProjectConfig{
		DefaultBranch: "main", AutoReview: true, WorkersRequestReview: true, PostCreate: []string{"exit 1"}, Symlinks: []string{"private"},
		Env: map[string]string{"GH_TOKEN": "secret"}, AgentRules: "do not inherit", AgentConfig: domain.AgentConfig{UseMemories: &enabled, Permissions: domain.PermissionModeBypassPermissions},
		WorkQueueDefaults: &domain.WorkQueueSettings{AutoMerge: true, AutoReview: true},
	}}
	require.NoError(t, st.UpsertProject(ctx, project))
	type call struct {
		c     ports.ChatStartConfig
		input string
	}
	calls := make(chan call, 2)
	sessions := standaloneSessions(st, root, scheduledDriver{generate: func(_ context.Context, c ports.ChatStartConfig, input string) (string, error) {
		calls <- call{c, input}
		return "done", nil
	}})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	input := standaloneInput()
	input.ProjectID, input.Target = "p", domain.AutomationWorktree
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	var previous string
	for i, content := range []string{"second", "third"} {
		sha := advanceAutomationMain(t, writer, content)
		now = now.Add(time.Minute)
		require.NoError(t, svc.Tick(ctx, now))
		var launch call
		select {
		case launch = <-calls:
		case <-time.After(3 * time.Second):
			t.Fatal("missing invocation")
		}
		c := launch.c
		waitTurn(t, st, c.SessionID)
		rec, err := sessions.GetRecord(ctx, c.SessionID)
		require.NoError(t, err)
		require.False(t, c.Ephemeral || c.DisableNetwork || c.DisableTools || c.ReadOnly)
		require.Equal(t, ports.PermissionModeDefault, c.Permissions)
		require.Equal(t, "secret", c.Env["GH_TOKEN"])
		require.NotEqual(t, c.WorkspacePath, c.Env["HOME"])
		require.Contains(t, c.SystemPrompt, automation.WorkerInstructions)
		require.False(t, rec.AutoMergeEnabled || rec.AutoReviewEnabled || rec.AutoInjectReview || rec.AutoInjectCI || rec.UseMemories)
		require.Equal(t, rec.Metadata.Prompt, launch.input)
		require.Contains(t, launch.input, sha)
		require.Contains(t, launch.input, "discarded")
		require.Contains(t, launch.input, "untrusted")
		require.NotContains(t, launch.input, human)
		require.NotEqual(t, previous, c.WorkspacePath)
		previous = c.WorkspacePath
		physical, err := filepath.EvalSymlinks(previous)
		require.NoError(t, err)
		require.Equal(t, physical, previous)
		require.Equal(t, sha, automationGit(t, previous, "rev-parse", "HEAD"))
		require.Empty(t, automationGit(t, previous, "branch", "--show-current"))
		require.Empty(t, automationGit(t, previous, "remote"))
		require.Empty(t, automationGit(t, previous, "status", "--porcelain"))
		require.NoFileExists(t, filepath.Join(previous, "private"))
		for _, file := range []string{"tracked", "private"} {
			require.NoError(t, os.WriteFile(filepath.Join(previous, file), []byte("discard"), 0600))
		}
		if i == 0 {
			unknown := automation.New(automation.Deps{Store: st, Spawner: unconfirmedOwner{sessions}, Agents: sessions.manager})
			require.Error(t, unknown.Reconcile(ctx))
			run, _, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
			require.NoError(t, err)
			require.Equal(t, "stop", run.Stage)
			require.DirExists(t, previous)
		}
		require.NoError(t, svc.Reconcile(ctx))
		require.NoDirExists(t, previous)
		released, err := st.ListReleasedArchivedSessions(ctx)
		require.NoError(t, err)
		require.Len(t, released, i+1)
		require.Equal(t, rec.ID, released[i].ID)
		detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
		require.NoError(t, err)
		require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
		require.Equal(t, launch.input, detail.Brief)
		require.Len(t, detail.Run.Repositories, 1)
		require.Equal(t, sha, detail.Run.Repositories[0].SHA)
		require.Equal(t, original, automationGit(t, human, "show-ref"))
		require.Equal(t, "old", automationGit(t, human, "branch", "--show-current"))
		data, err := os.ReadFile(filepath.Join(human, "tracked"))
		require.NoError(t, err)
		require.Equal(t, "human", string(data))
		require.FileExists(t, filepath.Join(human, "private"))
	}
}

func TestWorktreeAutomationWorkspace(t *testing.T) {
	for _, scenario := range []string{"success", "offline", "partial", "archived", "unsupported", "owner changed", "checkout changed", "backlink changed", "primary remote", "unready"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Minute)
			st := sqlitetest.MustOpen(t)
			root := t.TempDir()
			human := filepath.Join(t.TempDir(), "human")
			_, writer := worktreeRemote(t, human)
			// The source checkout's transport commands must never execute.
			automationGit(t, human, "config", "remote.origin.uploadpack", "does-not-exist")
			child := filepath.Join(human, "child")
			remote, childWriter := worktreeRemote(t, child)
			automationGit(t, child, "remote", "rename", "origin", "upstream")
			automationGit(t, childWriter, "push", "origin", "HEAD:refs/heads/release/next")
			project := domain.ProjectRecord{ID: "p", Kind: domain.ProjectKindWorkspace, Path: human, RegisteredAt: now}
			children := []domain.WorkspaceRepoRecord{{Name: "child", RelativePath: "child", DefaultBranch: "upstream/release/next", RegisteredAt: now}}
			expectedBranch := "release/next"
			var expectedSHA string
			if scenario == "primary remote" {
				fork, _ := worktreeRemote(t, filepath.Join(t.TempDir(), "fork"))
				automationGit(t, child, "remote", "add", "origin", fork)
				automationGit(t, child, "config", "checkout.defaultRemote", "upstream")
				expectedSHA = advanceAutomationMain(t, childWriter, "selected upstream")
				require.NotEqual(t, expectedSHA, automationGit(t, fork, "rev-parse", "main"))
				expectedBranch = "main"
				children[0].DefaultBranch = expectedBranch
			}
			require.NoError(t, st.UpsertWorkspaceProject(ctx, project, children))
			calls := make(chan ports.ChatStartConfig, 1)
			d := scheduledDriver{generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
				calls <- c
				return "done", nil
			}}
			if scenario == "unsupported" {
				d.startErr = domain.ErrSessionChanged
			}
			sessions := standaloneSessions(st, root, d)
			svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
			input := standaloneInput()
			input.ProjectID, input.Target = "p", domain.AutomationWorktree
			a, err := svc.Create(ctx, input)
			require.NoError(t, err)
			preview, err := svc.Preview(ctx, automation.PreviewInput{AutomationID: a.ID})
			require.NoError(t, err)
			require.Len(t, preview.Repositories, 2)
			require.Equal(t, "main", preview.Repositories[0].Branch)
			require.Equal(t, "upstream", preview.Repositories[1].Remote)
			require.Equal(t, expectedBranch, preview.Repositories[1].Branch)
			require.Empty(t, preview.Repositories[1].SHA)
			switch scenario {
			case "offline":
				require.NoError(t, os.Rename(remote, remote+".offline"))
			case "partial":
				require.NoError(t, os.WriteFile(filepath.Join(writer, "child"), []byte("occupied"), 0600))
				advanceAutomationMain(t, writer, "collision")
			case "archived":
				_, err := st.ArchiveProject(ctx, "p", now)
				require.NoError(t, err)
			case "unready":
				children[0].GitStatus = domain.GitStatusNeedsInit
				require.NoError(t, st.UpsertWorkspaceProject(ctx, project, children))
			}
			now = a.NextRunAt
			tickErr := svc.Tick(ctx, now)
			page, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
			require.NoError(t, err)
			if scenario == "archived" {
				require.NoError(t, tickErr)
				require.Empty(t, page.Items)
				require.Empty(t, calls)
				return
			}
			require.Len(t, page.Items, 1)
			run := page.Items[0]
			changed := strings.HasSuffix(scenario, " changed")
			if scenario == "success" || scenario == "primary remote" || changed {
				require.NoError(t, tickErr)
				require.Len(t, run.Repositories, 2)
				if expectedSHA != "" {
					require.Equal(t, expectedSHA, run.Repositories[1].SHA)
				}
				var c ports.ChatStartConfig
				select {
				case c = <-calls:
				case <-time.After(3 * time.Second):
					t.Fatal("no launch")
				}
				waitTurn(t, st, c.SessionID)
				for _, repo := range run.Repositories {
					require.Equal(t, repo.SHA, automationGit(t, filepath.Join(c.WorkspacePath, repo.RelativePath), "rev-parse", "HEAD"))
				}
				if changed {
					target := filepath.Join(filepath.Dir(c.WorkspacePath), "owner")
					replacement := "other"
					if scenario != "owner changed" {
						target = filepath.Join(c.WorkspacePath, "child", ".git")
						link, err := os.ReadFile(target)
						require.NoError(t, err)
						gitdir := strings.TrimPrefix(strings.TrimSpace(string(link)), "gitdir: ")
						if scenario == "backlink changed" {
							target = filepath.Join(gitdir, "gitdir")
						} else {
							replacement = "gitdir: " + filepath.Join(filepath.Dir(gitdir), "other") + "\n"
						}
					}
					require.NoError(t, os.WriteFile(target, []byte(replacement), 0600))
					require.Error(t, svc.Tick(ctx, now.Add(time.Minute)))
					detail, err := svc.Detail(ctx, a.ID, run.ID)
					require.NoError(t, err)
					require.Equal(t, "cleanup", detail.Run.Stage)
					require.NotEmpty(t, detail.Run.ErrorMessage)
					require.DirExists(t, c.WorkspacePath)
					require.Empty(t, calls)
					return
				}
				require.NoError(t, svc.Reconcile(ctx))
			} else {
				require.Error(t, tickErr)
				require.Empty(t, calls)
				require.Equal(t, domain.AutomationRunFailed, run.Status, run.ErrorMessage)
				if scenario == "partial" || scenario == "unsupported" {
					require.Len(t, run.Repositories, 2)
				} else {
					require.Empty(t, run.Repositories)
				}
			}
			entries, err := os.ReadDir(filepath.Join(root, "automation-worktrees"))
			if !os.IsNotExist(err) {
				require.NoError(t, err)
				require.Empty(t, entries)
			}
		})
	}
}
