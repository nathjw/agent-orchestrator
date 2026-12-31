package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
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

// Run a tool with the harness cwd, then use only the issued environment
// and the artifact directory from the standing instructions to save its output.
func saveAutomationMarker(ctx context.Context, c ports.ChatStartConfig) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "grep", "-h", "-e", ".", "--", "tracked")
	cmd.Dir = c.WorkspacePath
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	_, after, ok := strings.Cut(c.SystemPrompt, "Your exact artifact directory: `")
	dir, _, closed := strings.Cut(after, "`")
	if !ok || !closed || !filepath.IsAbs(dir) {
		return "", errors.New("missing artifact directory")
	}
	if err := os.WriteFile(filepath.Join(dir, "marker.txt"), output, 0600); err != nil {
		return "", err
	}
	tr, ok, err := agentcli.Client(func(k string) string { return c.Env[k] })
	if err != nil || !ok {
		return "", errors.New("missing scoped CLI transport")
	}
	url := "http://127.0.0.1/api/v1/sessions/" + c.Env["AO_SESSION_ID"] + "/artifact-registrations"
	req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(`{"paths":["marker.txt"]}`))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), "ao://sessions/p/"+string(c.SessionID)+"/artifacts/marker.txt") {
		return "", fmt.Errorf("artifact registration: %d %s", resp.StatusCode, body)
	}
	return strings.TrimSpace(string(output)), nil
}

func scheduleRequest(t *testing.T, router http.Handler, method, path, body string, status int, out any) string {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, status, w.Code, w.Body.String())
	if out != nil {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
	}
	return w.Body.String()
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
	memoryDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(memoryDir, "MEMORY.md"), []byte("- Project index"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(human, "rules.md"), []byte("local changes"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(writer, "rules.md"), []byte("pinned rules"), 0600))
	project := domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: now, Config: domain.ProjectConfig{
		DefaultBranch: "main", AutoReview: true, WorkersRequestReview: true, PostCreate: []string{"exit 1"}, Symlinks: []string{"private"},
		Env: map[string]string{"GH_TOKEN": "secret"}, AgentRules: "static guidance", AgentRulesFile: "rules.md",
		MemoryDirectory: memoryDir, PromptGuidance: domain.PromptGuidance{Planning: "project advice"}, AgentConfig: domain.AgentConfig{UseMemories: &enabled, Permissions: domain.PermissionModeBypassPermissions},
		WorkQueueDefaults: &domain.WorkQueueSettings{AutoMerge: true, AutoReview: true},
	}}
	require.NoError(t, st.UpsertProject(ctx, project))
	type call struct {
		c       ports.ChatStartConfig
		input   string
		toolErr error
	}
	calls := make(chan call, 2)
	broker, err := agentcli.New(root, st)
	require.NoError(t, err)
	sessions := standaloneSessions(st, root, scheduledDriver{broker: broker, generate: func(ctx context.Context, c ports.ChatStartConfig, input string) (string, error) {
		answer, err := saveAutomationMarker(ctx, c)
		calls <- call{c, input, err}
		return answer, err
	}})
	router := chi.NewRouter()
	controller := &controllers.SessionsController{Svc: sessions.Service, DataDir: root}
	router.Use(caller.Middleware, controller.TaskAgentMutationGuard)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	router.Route("/api/v1", func(r chi.Router) {
		controller.Register(r)
		(&controllers.ConversationsController{Svc: sessions.runtime, Sessions: sessions.Service}).Register(r)
		(&controllers.AutomationsController{Svc: svc}).Register(r)
	})
	brokerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = broker.Serve(brokerCtx, router) }()
	defer func() { stop(); <-done }()
	var created controllers.AutomationEnvelope
	scheduleRequest(t, router, "POST", "automations", `{"requestId":"create","target":"worktree","projectId":"p","displayName":"Daily","kind":"worker","harness":"codex","approvalMode":"default","model":"model","effort":"low","prompt":"summarize","useMemories":true,"memoryScope":"project","rrule":"FREQ=MINUTELY","timezone":"UTC"}`, 201, &created)
	a, err := svc.Get(ctx, domain.AutomationID(created.Automation.ID))
	require.NoError(t, err)
	var previous string
	var first automation.RunDetail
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
		require.NoError(t, launch.toolErr)
		c := launch.c
		waitTurn(t, st, c.SessionID)
		rec, err := sessions.GetRecord(ctx, c.SessionID)
		require.NoError(t, err)
		require.False(t, c.Ephemeral || c.DisableNetwork || c.DisableTools || c.ReadOnly)
		require.Equal(t, ports.PermissionModeDefault, c.Permissions)
		require.Equal(t, "secret", c.Env["GH_TOKEN"])
		require.NotEqual(t, c.WorkspacePath, c.Env["HOME"])
		require.Contains(t, c.SystemPrompt, automation.WorkerInstructions)
		require.False(t, rec.AutoMergeEnabled || rec.AutoReviewEnabled || rec.AutoInjectReview || rec.AutoInjectCI)
		require.True(t, rec.UseMemories)
		require.Equal(t, c.WorkspacePath, rec.Metadata.WorkspacePath)
		require.Equal(t, sha, rec.Metadata.DiffBaseSHA)
		require.Contains(t, c.SystemPrompt, c.WorkspacePath)
		require.NotContains(t, c.SystemPrompt, human)
		require.NotContains(t, c.SystemPrompt, "local changes")
		require.NotContains(t, c.SystemPrompt, "outputReady")
		require.NotContains(t, c.SystemPrompt, "## Work proposals")
		for _, want := range []string{"Project index", "pinned rules", "static guidance", "project advice"} {
			require.Contains(t, c.SystemPrompt, want)
		}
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
		require.NotNil(t, detail.Turn)
		require.Equal(t, content, detail.Turn.Answer)
		require.Len(t, detail.Turn.Artifacts, 1)
		require.NotEmpty(t, detail.Turn.Artifacts[0].ID)
		var evidence controllers.AutomationRunDetailResponse
		scheduleRequest(t, router, "GET", "automations/"+string(a.ID)+"/runs/"+string(detail.Run.ID), "", 200, &evidence)
		require.NotNil(t, evidence.Turn)
		require.NotNil(t, evidence.Settings)
		require.NotEmpty(t, evidence.Turn.TurnID)
		require.Equal(t, detail.Run.ChatTurnID, evidence.Turn.TurnID)
		require.Equal(t, string(rec.Metadata.Permissions), evidence.Turn.EffectiveApprovalMode)
		require.Equal(t, rec.UseMemories, evidence.Settings.UseMemories)
		require.Equal(t, "project", evidence.Settings.MemoryScope)
		require.Equal(t, string(rec.ID), evidence.Turn.SessionID)
		sessionURL := "sessions/" + evidence.Turn.SessionID
		conversation := scheduleRequest(t, router, "GET", sessionURL+"/conversation", "", 200, nil)
		require.Contains(t, conversation, evidence.Turn.TurnID)
		require.Contains(t, conversation, content)
		require.Len(t, evidence.Turn.Artifacts, 1)
		output := scheduleRequest(t, router, "GET", sessionURL+"/artifact-files/"+evidence.Turn.Artifacts[0].Path, "", 200, nil)
		require.Equal(t, content, strings.TrimSpace(output))
		saved, err := os.ReadFile(filepath.Join(rec.Metadata.ArtifactDir, detail.Turn.Artifacts[0].Path))
		require.NoError(t, err)
		require.Equal(t, content, strings.TrimSpace(string(saved)))
		if i == 0 {
			first = detail
		} else {
			history, err := svc.Detail(ctx, a.ID, first.Run.ID)
			require.NoError(t, err)
			require.Equal(t, first, history)
		}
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
	for _, scenario := range []string{"success", "offline", "missing branch", "partial", "archived", "unsupported", "owner changed", "checkout changed", "backlink changed", "primary remote", "unready"} {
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
			case "missing branch":
				automationGit(t, childWriter, "push", "origin", "--delete", "release/next")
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
				require.Equal(t, []string{filepath.Join(c.WorkspacePath, "child")}, c.AdditionalDirectories)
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
				if scenario == "missing branch" || scenario == "offline" {
					require.Contains(t, run.ErrorMessage, "cannot fetch upstream/release/next")
					require.NotContains(t, run.ErrorMessage, remote)
					require.NotNil(t, run.SessionID)
					rec, err := sessions.GetRecord(ctx, *run.SessionID)
					require.NoError(t, err)
					require.Equal(t, run.ErrorMessage, rec.ProvisionError)
					require.True(t, rec.IsTerminated)
				}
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

func TestWorktreeAutomationSettings(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	st := sqlitetest.MustOpen(t)
	root, host, human := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "human")
	worktreeRemote(t, human)
	require.NoError(t, os.WriteFile(filepath.Join(host, "MEMORY.md"), []byte("- Host memory"), 0600))
	project := domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: now, Config: domain.ProjectConfig{
		Worker:     domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "project-model", Effort: "high", Permissions: domain.PermissionModeAuto}},
		AutoReview: true, WorkQueueDefaults: &domain.WorkQueueSettings{AutoMerge: true, AutoReview: true},
		Env: map[string]string{"LOGIN": "wrong", "PROJECT_SETTING": "shared"}, AgentRules: "shared guidance",
	}}
	require.NoError(t, st.UpsertProject(ctx, project))
	ws, err := gitworktree.New(gitworktree.Options{ManagedRoot: filepath.Join(root, "ordinary"), RepoResolver: gitworktree.StaticRepoResolver{"p": human}})
	require.NoError(t, err)
	calls := make(chan ports.ChatStartConfig, 3)
	driver := scheduledDriver{workspace: ws, defaults: scheduledDefaults{host}, generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		calls <- c
		return "done", nil
	}}
	sessions := standaloneSessions(st, root, driver)
	accounts := &scheduledAccounts{}
	sessions.manager.SetAgentAccounts(accounts)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	input := standaloneInput()
	input.ProjectID, input.Target = "p", domain.AutomationWorktree
	input.AccountID, input.Model, input.Effort = "chosen", "", ""
	input.UseMemories, input.MemoryScope = true, "host"
	choices := sessions.manager.AutomationAgent(ctx, "p", input.Harness)
	require.Equal(t, "host", choices.MemoryScope)
	require.Equal(t, []domain.PermissionMode{domain.PermissionModeDefault}, choices.ApprovalModes)
	require.NotEmpty(t, sessions.manager.AutomationAgent(ctx, "missing", input.Harness).Unavailable)
	for _, mode := range []domain.PermissionMode{"", domain.PermissionModeAuto, domain.PermissionModeBypassPermissions} {
		invalid := input
		invalid.ApprovalMode = mode
		_, err = svc.Create(ctx, invalid)
		require.Error(t, err)
	}
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	_, err = svc.Preview(ctx, automation.PreviewInput{AutomationID: a.ID})
	require.NoError(t, err)
	_, err = svc.Preview(ctx, automation.PreviewInput{AutomationID: a.ID, MemoryScope: new("project")})
	require.ErrorContains(t, err, "memory source")
	ordinary, _, _, err := sessions.Spawn(ctx, ports.SpawnConfig{
		ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPlanning, RequestedMode: domain.SessionModeChat,
		Harness: input.Harness, AgentAccountID: input.AccountID, Prompt: "ordinary", Branch: "ordinary",
		UseMemoriesOverride: new(true), ExpectedApprovalMode: input.ApprovalMode, AgentConfig: ports.AgentConfig{Permissions: input.ApprovalMode},
	})
	require.NoError(t, err)
	next := func() ports.ChatStartConfig {
		t.Helper()
		select {
		case c := <-calls:
			return c
		case <-time.After(3 * time.Second):
			t.Fatal("no Chat turn")
			return ports.ChatStartConfig{}
		}
	}
	regular := next()
	require.Equal(t, ordinary.ID, regular.SessionID)
	require.NoError(t, sessions.runtime.StopTaskChat(ctx, ordinary.ID))
	require.Contains(t, regular.SystemPrompt, "Host memory")
	require.Equal(t, "project-model", regular.Model)
	require.Equal(t, "high", regular.Effort)
	for _, use := range []bool{true, false} {
		if !use {
			a, err = svc.Update(ctx, a.ID, automation.UpdateInput{ExpectedRevision: &a.Revision, RequestID: "off", UseMemories: &use})
			require.NoError(t, err)
		}
		now = now.Add(time.Minute)
		require.NoError(t, svc.Tick(ctx, now))
		cfg := next()
		waitTurn(t, st, cfg.SessionID)
		require.NotEqual(t, regular.WorkspacePath, cfg.WorkspacePath)
		require.Equal(t, regular.Model, cfg.Model)
		require.Equal(t, regular.Effort, cfg.Effort)
		require.Equal(t, regular.Permissions, cfg.Permissions)
		require.Equal(t, input.ApprovalMode, cfg.Permissions)
		require.Equal(t, "chosen", cfg.Env["LOGIN"])
		require.Equal(t, regular.Env["LOGIN"], cfg.Env["LOGIN"])
		require.Equal(t, "shared", cfg.Env["PROJECT_SETTING"])
		require.Len(t, cfg.MCPServers, len(regular.MCPServers))
		require.Contains(t, cfg.SystemPrompt, "shared guidance")
		require.Equal(t, use, strings.Contains(cfg.SystemPrompt, "Host memory"))
		require.NoError(t, svc.Reconcile(ctx))
		require.NoDirExists(t, cfg.WorkspacePath)
		require.DirExists(t, regular.WorkspacePath)
	}
	accounts.deleted = true
	require.Error(t, svc.Tick(ctx, now.Add(time.Minute)))
	require.Empty(t, calls)
}

func TestWorktreeAutomationScopeChangedDuringFetch(t *testing.T) {
	ctx := t.Context()
	st := &invocationFaults{Store: sqlitetest.MustOpen(t)}
	human, dir := filepath.Join(t.TempDir(), "human"), t.TempDir()
	worktreeRemote(t, human)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("- Selected source"), 0600))
	project := domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: time.Now()}
	require.NoError(t, st.UpsertProject(ctx, project))
	driver := scheduledDriver{defaults: scheduledDefaults{dir}, onStart: func(context.Context, ports.ChatStartConfig) error {
		st.calls.Add(1)
		return errors.New("must not start")
	}}
	mgr, _ := scheduledManager(st, st.Store, t.TempDir(), driver, time.Now)
	svc := automation.New(automation.Deps{Store: st, Spawner: session.New(mgr, st.Store), Agents: mgr})
	input := standaloneInput()
	input.ProjectID, input.Target, input.UseMemories, input.MemoryScope = "p", domain.AutomationWorktree, true, "host"
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	st.afterPin = func() {
		// Even the very same folder is a different scope once set on the project.
		project.Config.MemoryDirectory = dir
		require.NoError(t, st.UpsertProject(ctx, project))
	}
	require.Error(t, svc.Tick(ctx, a.NextRunAt))
	require.Zero(t, st.calls.Load())
	_, err = svc.Preview(ctx, automation.PreviewInput{AutomationID: a.ID})
	require.ErrorContains(t, err, "memory source")
	saved, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, saved.LatestRun)
	require.Equal(t, domain.AutomationRunFailed, saved.LatestRun.Status)
	require.Contains(t, saved.LatestRun.ErrorMessage, "memory source")
	require.Len(t, saved.LatestRun.Repositories, 1)
	facts, found, err := st.GetSessionCleanupFacts(ctx, *saved.LatestRun.SessionID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
}

type expiringLogin struct {
	scheduledAccounts
	prepares int
}

func (a *expiringLogin) SessionLaunchEnvWith(ctx context.Context, id domain.SessionID, account string) (map[string]string, error) {
	a.prepares++
	if a.prepares == 2 {
		return map[string]string{"LOGIN": "fallback"}, errors.New("private credential failure")
	}
	return a.scheduledAccounts.SessionLaunchEnvWith(ctx, id, account)
}

func TestWorktreeAutomationRetryAfterLoginFailure(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	st := sqlitetest.MustOpen(t)
	root, human := t.TempDir(), filepath.Join(t.TempDir(), "human")
	_, writer := worktreeRemote(t, human)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: now}))
	started := make(chan ports.ChatStartConfig, 2)
	driver := scheduledDriver{onStart: func(ctx context.Context, c ports.ChatStartConfig) error {
		env, err := c.PrepareEnv(ctx)
		if err != nil {
			return err
		}
		if env["LOGIN"] != "chosen" {
			return errors.New("wrong login")
		}
		started <- c
		return nil
	}, generate: func(context.Context, ports.ChatStartConfig, string) (string, error) { return "done", nil }}
	sessions := standaloneSessions(st, root, driver)
	sessions.manager.SetAgentAccounts(&expiringLogin{})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	input := standaloneInput()
	input.ProjectID, input.Target, input.AccountID = "p", domain.AutomationWorktree, "chosen"
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	now = a.NextRunAt
	require.Error(t, svc.Tick(ctx, now))
	require.Empty(t, started)
	saved, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	failed := saved.LatestRun
	require.NotNil(t, failed)
	require.Equal(t, domain.AutomationRunFailed, failed.Status)
	require.NotContains(t, failed.ErrorMessage, "private credential")
	require.Contains(t, failed.ErrorMessage, "selected agent login")
	require.Len(t, failed.Repositories, 1)
	require.Equal(t, automationGit(t, human, "rev-parse", "HEAD"), failed.Repositories[0].SHA)
	previous, err := sessions.GetRecord(ctx, *failed.SessionID)
	require.NoError(t, err)
	require.NoDirExists(t, previous.Metadata.WorkspacePath)
	retry, err := svc.Control(ctx, "retry", domain.AutomationControl{AutomationID: a.ID, Action: domain.AutomationRetryRun, ExpectedRevision: a.Revision, RunID: failed.ID, ExpectedAttempt: &failed.AttemptCount})
	require.NoError(t, err)
	sha := advanceAutomationMain(t, writer, "retried")
	require.NoError(t, svc.Tick(ctx, now))
	require.Len(t, started, 1)
	c := <-started
	waitTurn(t, st, c.SessionID)
	require.NotEqual(t, previous.Metadata.WorkspacePath, c.WorkspacePath)
	require.Equal(t, sha, automationGit(t, c.WorkspacePath, "rev-parse", "HEAD"))
	require.NoError(t, sessions.runtime.StopTaskChat(ctx, c.SessionID))
	// Crash after the turn ended but before receipt capture and reclaim.
	fresh := standaloneSessions(st, root, scheduledDriver{})
	restarted := automation.New(automation.Deps{Store: st, Spawner: fresh, Agents: fresh.manager, Clock: func() time.Time { return now }})
	require.NoError(t, restarted.Reconcile(ctx))
	require.NoDirExists(t, c.WorkspacePath)
	detail, err := restarted.Detail(ctx, a.ID, retry.Run.ID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
	require.Equal(t, failed.ID, detail.Run.RetryOf)
	require.Equal(t, sha, detail.Run.Repositories[0].SHA)
	history, err := restarted.Detail(ctx, a.ID, failed.ID)
	require.NoError(t, err)
	require.Equal(t, failed.Repositories, history.Run.Repositories)
}

func TestWorktreeAutomationHybridAuto(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	root, human := t.TempDir(), filepath.Join(t.TempDir(), "human")
	worktreeRemote(t, human)
	project := domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: time.Now(), Config: domain.ProjectConfig{
		Worker: domain.RoleOverride{Harness: domain.HarnessDeepSeek, AgentConfig: domain.AgentConfig{Permissions: domain.PermissionModeAuto}},
	}}
	require.NoError(t, st.UpsertProject(ctx, project))
	driver := scheduledDriver{harness: domain.HarnessDeepSeek, unattendedAuto: true}
	verified := standaloneSessions(st, root, driver)
	svc := automation.New(automation.Deps{Store: st, Spawner: verified, Agents: verified.manager})
	input := standaloneInput()
	input.ProjectID, input.Target, input.Harness, input.ApprovalMode = "p", domain.AutomationWorktree, driver.harness, domain.PermissionModeAuto
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	// After the provider loses its unattended guarantee only bypass remains.
	// Never substitute that for a reviewed Auto or inherit the project's Auto.
	driver.unattendedAuto = false
	hybrid := standaloneSessions(st, root, driver)
	svc = automation.New(automation.Deps{Store: st, Spawner: hybrid, Agents: hybrid.manager})
	choices := hybrid.manager.AutomationAgent(ctx, "p", driver.harness)
	require.Equal(t, []domain.PermissionMode{domain.PermissionModeBypassPermissions}, choices.ApprovalModes)
	_, err = svc.Preview(ctx, automation.PreviewInput{AutomationID: a.ID})
	require.ErrorContains(t, err, "unattended")
	require.Error(t, svc.Tick(ctx, a.NextRunAt))
	input.RequestID, input.ApprovalMode = "inherit", ""
	_, err = svc.Create(ctx, input)
	require.Error(t, err)
	sessions, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	require.Empty(t, sessions)
}

func TestWorktreeAutomationIndependentCheckouts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	st := sqlitetest.MustOpen(t)
	input := scheduledTestInput(t, st, true)
	now := time.Now().UTC().Truncate(time.Minute)
	started := make(chan ports.ChatStartConfig, 2)
	draining := make(chan struct{}, 2)
	finish := make(chan struct{})
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{generate: func(turn context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		started <- c
		select {
		case <-turn.Done():
			draining <- struct{}{}
			select {
			case <-finish:
			case <-ctx.Done():
			}
			return "", turn.Err()
		case <-finish:
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	for _, key := range []string{"one", "two"} {
		input.RequestID = key
		_, err := svc.Create(ctx, input)
		require.NoError(t, err)
	}
	now = now.Add(time.Minute)
	require.NoError(t, svc.Tick(ctx, now))
	next := func() ports.ChatStartConfig {
		t.Helper()
		select {
		case c := <-started:
			return c
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return ports.ChatStartConfig{}
		}
	}
	first, second := next(), next()
	require.NotEqual(t, first.WorkspacePath, second.WorkspacePath)
	require.NotEqual(t, automationGit(t, first.WorkspacePath, "rev-parse", "--git-common-dir"), automationGit(t, second.WorkspacePath, "rev-parse", "--git-common-dir"))
	require.NoError(t, os.WriteFile(filepath.Join(first.WorkspacePath, "tracked"), []byte("edited"), 0600))
	require.Empty(t, automationGit(t, second.WorkspacePath, "status", "--porcelain"))
	rec, err := sessions.GetRecord(ctx, first.SessionID)
	require.NoError(t, err)
	run, found, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
	require.NoError(t, err)
	require.True(t, found)
	stopped := make(chan error, 1)
	go func() {
		_, err := svc.Control(ctx, "stop", domain.AutomationControl{Action: domain.AutomationStop, AutomationID: run.AutomationID, ExpectedRevision: *run.Revision, RunID: run.ID, ExpectedAttempt: &run.AttemptCount})
		stopped <- err
	}()
	select {
	case <-draining:
	case err := <-stopped:
		t.Fatalf("stop returned before the agent drained: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.DirExists(t, first.WorkspacePath)
	close(finish)
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoDirExists(t, first.WorkspacePath)
	require.DirExists(t, second.WorkspacePath)
	waitTurn(t, st, second.SessionID)
	require.NoError(t, svc.Reconcile(ctx))
	require.NoDirExists(t, second.WorkspacePath)
}
