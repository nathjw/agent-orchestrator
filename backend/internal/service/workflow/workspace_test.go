package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type reviewWorkspace struct {
	root                       string
	base, head                 map[string]string
	provider                   *github.Provider
	moved                      atomic.Bool
	conflict                   atomic.Bool
	wrongAccount, lostResponse atomic.Bool
	posts, verifications       atomic.Int32
	body                       atomic.Value
}

func sourceGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	require.NoError(t, err, string(b))
	return strings.TrimSpace(string(b))
}

func workspaceFixture(h *harness) *reviewWorkspace {
	t := h.T
	project := domain.ProjectRecord{ID: "project", Path: t.TempDir(), Kind: domain.ProjectKindWorkspace, RegisteredAt: h.now}
	w := &reviewWorkspace{root: filepath.Join(t.TempDir(), "task"), base: map[string]string{}, head: map[string]string{}}
	var children []domain.WorkspaceRepoRecord
	for _, name := range []string{domain.RootWorkspaceRepoName, "alpha", "beta"} {
		dir, wt := project.Path, w.root
		if name != domain.RootWorkspaceRepoName {
			children = append(children, domain.WorkspaceRepoRecord{Name: name, RelativePath: name, RepoOriginURL: "git@github.com:org/" + name + ".git", RegisteredAt: h.now})
			dir, wt = filepath.Join(dir, name), filepath.Join(wt, name)
			must(t, os.Mkdir(dir, 0700))
		}
		git := func(args ...string) string { return sourceGit(t, dir, args...) }
		write := func(path, text string) { must(t, os.WriteFile(filepath.Join(dir, path), []byte(text), 0600)) }
		git("init", "-q")
		write("file", "old-"+name+"\n")
		if name != "__root__" {
			write("policy", "private-"+name)
			write("secret", "not granted")
		}
		if name == "alpha" {
			write("huge", strings.Repeat("x", maxContext+1))
			write("binary", "a\x00b")
			must(t, os.Symlink("secret", filepath.Join(dir, "link")))
			for i := range 100 {
				write(fmt.Sprint("part", i), "tracked")
			}
		}
		git("add", ".")
		git("commit", "-qm", "base")
		w.base[name] = git("rev-parse", "HEAD")
		if name == "alpha" {
			git("update-index", "--add", "--cacheinfo", "160000,"+w.base[name]+",module")
			git("commit", "-qm", "gitlink")
			w.base[name] = git("rev-parse", "HEAD")
		}
		write("file", "new-"+name+"\n")
		if name == "alpha" {
			write("huge", strings.Repeat("b", maxContext+10))
			git("rm", "binary")
		}
		git("commit", "-qam", "head")
		w.head[name] = git("rev-parse", "HEAD")
		git("worktree", "add", "-q", "-b", "task", wt, "HEAD")
		must(t, h.Store.UpsertSessionWorktree(h.ctx, domain.SessionWorktreeRecord{SessionID: h.id.Root, RepoName: name, WorktreePath: wt, Branch: "task"}))
	}
	must(t, h.Store.UpsertWorkspaceProject(h.ctx, project, children))
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) { rec.Metadata.WorkspacePath = w.root; return true, nil })
	must(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" {
			if w.wrongAccount.Load() {
				fmt.Fprint(rw, `{"id":2,"login":"other"}`)
				return
			}
			fmt.Fprint(rw, `{"id":1,"login":"owner"}`)
			return
		}
		switch r.URL.Path {
		case "/repos/org/alpha/pulls/1/reviews/42":
			if w.verifications.Add(1) == 1 {
				http.Error(rw, "private verifier marker", http.StatusUnauthorized)
				return
			}
			fmt.Fprintf(rw, `{"id":42,"state":"COMMENTED","submitted_at":"now","commit_id":%q}`, w.head["alpha"])
			return
		case "/repos/org/alpha/pulls/1/reviews":
			var posted map[string]any
			assert.Equal(t, http.MethodPost, r.Method)
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&posted))
			assert.Equal(t, w.head["alpha"], posted["commit_id"])
			assert.Equal(t, "COMMENT", posted["event"])
			w.body.Store(posted["body"])
			w.posts.Add(1)
			if w.lostResponse.Load() {
				http.Error(rw, "lost acknowledgement", http.StatusBadGateway)
				return
			}
			fmt.Fprint(rw, `{"id":42}`)
			return
		case "/graphql":
			fmt.Fprintf(rw, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"pageInfo":{"hasPreviousPage":false},"nodes":[{"id":"PRR_node","state":"COMMENTED","url":"https://github.com/org/alpha/pull/1#pullrequestreview-42","body":%q,"author":{"login":"owner"},"commit":{"oid":%q}}]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[]}}}}}`, w.body.Load(), w.head["alpha"])
			return
		case "/repos/org/alpha", "/repos/former/alpha":
			id := 42
			if r.URL.Path == "/repos/former/alpha" && w.conflict.Load() {
				id = 43
			}
			fmt.Fprintf(rw, `{"id":%d,"full_name":"org/alpha"}`, id)
			return
		case "/repos/org/beta":
			fmt.Fprint(rw, `{"id":44,"full_name":"org/beta"}`)
			return
		}
		for _, name := range []string{"alpha", "beta"} {
			if r.URL.Path == "/repos/org/"+name+"/pulls/1" && r.Method == "GET" {
				head := w.head[name]
				if w.moved.Load() {
					head = w.base[name]
				}
				fmt.Fprintf(rw, `{"state":"open","html_url":"https://github.com/org/%s/pull/1","head":{"sha":%q},"base":{"sha":%q,"repo":{"full_name":"org/%s"}}}`, name, head, w.base[name], name)
				return
			}
		}
		t.Errorf("unexpected provider call %s", r.URL.Path)
	}))
	t.Cleanup(server.Close)
	w.provider, err = github.NewProvider(github.ProviderOptions{Token: github.StaticTokenSource("fixture"), RESTBase: server.URL, GraphQLURL: server.URL + "/graphql"})
	must(t, err)
	return w
}

func workspacePlan(t *testing.T) flow.Plan {
	const id = "team.implementation@1"
	src := panelSources(t)
	reg := flow.SimulationRegistry()
	inlinePanel(t, src)
	p, err := flow.Compile(id, src, reg)
	must(t, err)
	return p
}

func TestSharedWorkspaceReview(t *testing.T) {
	h := fixture(t, implementation, false)
	w := workspaceFixture(h)
	// The workspace keeps its pre-transfer URL, but the claimed PR has
	// already been canonicalised by GitHub.
	project, _, err := h.Store.GetProject(h.ctx, "project")
	must(t, err)
	children, err := h.Store.ListWorkspaceRepos(h.ctx, "project")
	must(t, err)
	for i := range children {
		if children[i].Name == "alpha" {
			children[i].RepoOriginURL = "https://github.com/former/alpha.git"
		}
	}
	must(t, h.Store.UpsertWorkspaceProject(h.ctx, project, children))
	w.conflict.Store(true)
	probe := bindPanel(h, nil)
	_, err = probe.repository(h.ctx, "org/alpha", github.NewRepoResolver(w.provider))
	require.ErrorContains(t, err, "does not match")
	w.conflict.Store(false)
	var calls atomic.Int32
	testReaders(t, func(prompt string, data assignment) string {
		calls.Add(1)
		raw, _ := json.Marshal(data)
		role, _, _ := strings.Cut(prompt, "\n")
		assert.Equal(t, role == "intent", strings.Contains(string(raw), "original brief"))
		assert.NotContains(t, string(raw), "authorised attachment")
		assert.NotContains(t, string(raw), "approved spec")
		if role == "intent" || role == "compliance" {
			assert.Len(t, data.Files, 1)
			for _, file := range data.Files {
				assert.Equal(t, "plan.md", file.Name)
				assert.Equal(t, map[string]int64{"compliance": 1, "intent": 2}[role], file.Version)
			}
		} else {
			assert.Empty(t, data.Files)
		}
		assert.NotContains(t, string(raw), "+new-alpha")
		assert.NotContains(t, string(raw), "-old-alpha")
		assert.Contains(t, string(raw), w.head["alpha"])
		assert.Contains(t, string(raw), w.base["alpha"])
		for _, bad := range []string{"beta", "__root__", "not granted", "untracked", "local edit"} {
			assert.NotContains(t, string(raw), bad)
		}
		assert.Contains(t, prompt, "shared checkout")
		if role == "security" {
			assert.Contains(t, prompt, "related source")
		}
		assert.Equal(t, flow.Record{
			"url": "https://github.com/org/alpha/pull/1", "repository": "org/alpha",
			"head": w.head["alpha"], "base": w.base["alpha"],
		}, data.Inputs["pr"])
		assert.Len(t, data.Inputs, map[string]int{"general": 1, "intent": 3, "compliance": 2, "security": 1}[role])
		return `{"approved":true,"summary":"checked","requiredChanges":[],"suggestions":[]}`
	})
	a, pr := reserveWorkspacePanel(h, w)
	// A changed provider head must refuse a reader even before the
	// background SCM observation has caught up.
	w.moved.Store(true)
	for _, e := range h.view().State.Pending {
		err := a.Panel.checkAgent(h.ctx, domain.ReviewRun{PRURL: pr.URL, TargetSHA: pr.HeadSHA}, e)
		require.ErrorContains(t, err, "target changed")
	}
	w.moved.Store(false)
	dir := filepath.Join(w.root, "alpha")
	must(t, os.WriteFile(filepath.Join(dir, "policy"), []byte("local edit"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "scratch"), []byte("untracked"), 0600))
	h.restart()
	a = bindWorkspacePanel(h, w)
	h.Reviewers = a.Review.TaskReviewerSettings
	h.ReviewProvider = w.provider
	h.Store.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{}, nil
	})
	for range 4 {
		h.dispatch(a)
	}
	require.Equal(t, int32(4), calls.Load())
	sessions, turns := map[string]bool{}, map[string]bool{}
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		cmds, err := q.WorkflowTimeline(h.ctx, h.id.ID)
		if err != nil {
			return err
		}
		for _, cmd := range cmds {
			if cmd.AgentRequest == "" {
				continue
			}
			work, err := q.GetCoordinationWork(h.ctx, cmd.AgentRequest)
			if err != nil {
				return err
			}
			child, err := q.GetSession(h.ctx, domain.SessionID(work.TargetSessionID))
			if err != nil {
				return err
			}
			assert.Equal(t, w.root, child.WorkspacePath)
			assert.True(t, work.WakeSuppressed)
			// Use ordinary Git against the assigned child checkout.
			repo := filepath.Join(child.WorkspacePath, "alpha")
			assert.Equal(t, "private-alpha", sourceGit(t, repo, "show", w.head["alpha"]+":policy"))
			assert.Equal(t, "D\tbinary", sourceGit(t, repo, "diff", "--name-status", w.base["alpha"], w.head["alpha"], "--", "binary"))
			assert.NotEmpty(t, cmd.ResultTurn)
			sessions[work.TargetSessionID], turns[cmd.ResultTurn] = true, true
		}
		return nil
	}))
	require.Len(t, sessions, 4)
	require.Len(t, turns, 4)
	require.Equal(t, "task", sourceGit(t, dir, "branch", "--show-current"))
	contents, err := os.ReadFile(filepath.Join(dir, "policy"))
	must(t, err)
	require.Equal(t, "local edit", string(contents))
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	w.moved.Store(true)
	claim := h.claim("ao.submitReview")
	b, err := a.check(h.ctx, claim)
	must(t, err)
	pass, rows, err := a.reports(h.ctx, claim, b)
	must(t, err)
	require.Len(t, rows, 4)
	impostor := claim
	impostor.Effect.Occurrence = "another pass at identical commits"
	_, _, err = a.reports(h.ctx, impostor, b)
	require.ErrorIs(t, err, ErrStale)
	impostor = claim
	impostor.Effect.Inputs = flow.Record{"pr": flow.Record{"url": pr.URL, "head": pr.HeadSHA, "base": pr.BaseSHA, "repository": "org/beta"}}
	_, _, err = a.reports(h.ctx, impostor, b)
	require.ErrorIs(t, err, ErrStale)
	delete(b.state.Replies, strings.TrimPrefix(pass.ID, "workflow-"))
	_, _, err = a.reports(h.ctx, claim, b)
	require.ErrorIs(t, err, ErrStale)
	out := a.Execute(h.ctx, claim)
	require.Contains(t, out.Failure, "target changed")
}

func bindWorkspacePanel(h *harness, w *reviewWorkspace) *Implementation {
	h.Helper()
	a := bindPanel(h, nil)
	must(h.T, (&Host{GitHub: w.provider, Review: a.Review}).bindReview(h.ctx, a))
	return a
}

func reserveWorkspacePanel(h *harness, w *reviewWorkspace) (*Implementation, domain.PullRequest) {
	h.Helper()
	t := h.T
	p, err := bindTestAgents(workspacePlan(t))
	must(t, err)
	h.launch.Plan = p
	spec, file := h.pin("approved spec"), h.pin("authorised attachment")
	h.launch.Inputs = flow.Record{"prompt": "original brief", "files": []any{file.Ref()}, "plan": spec.Ref()}
	h.launch.Pins = []Pin{spec, file}
	h.now = h.now.Add(2 * time.Minute)
	_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/alpha/pull/1", HeadSHA: w.head["alpha"], BaseSHA: w.base["alpha"], ReviewObservedAt: h.now, UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	a := bindPanel(h, nil)
	roster, err := a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	for _, id := range []string{"intent", "spec", "security"} {
		roster.Reviewers = append(roster.Reviewers, domain.TaskReviewer{ID: id, Harness: domain.ReviewerClaudeCode})
	}
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, roster)
	must(t, err)
	a = bindWorkspacePanel(h, w)
	snap, err := a.Auto.Collect(h.ctx, h.id.Root)
	must(t, err)
	facts := snap.ReviewEvidence(nil, true)
	require.Len(t, facts, 1)
	h.launch.Baseline = Observation{Subjects: facts[0].Subjects, Facts: facts}
	h.start()
	h.dispatch(a)
	require.Len(t, h.view().Commands, 4)
	return a, pr
}

func TestWorkflowReservationRefusedAfterPrimaryEditDuringFeedback(t *testing.T) {
	h := fixture(t, implementation, false)
	h.now = h.now.Add(2 * time.Minute)
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	id := h.id.Root
	_, err := h.Store.SetSessionAutoReview(ctx, id, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: id, Number: 1, URL: "https://github.com/org/repo/pull/1", HeadSHA: "A", BaseSHA: "base", ReviewObservedAt: h.now, UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))

	sessions := session.NewWithDeps(session.Deps{Store: h.Store})
	a := bindPanelStore(h, nil, h.Store, func(context.Context, domain.PullRequest) error {
		// Pause the provider response until a separate request edits the primary.
		edited := make(chan error, 1)
		go func() {
			_, err := sessions.SetReviewerHarness(ctx, id, domain.ReviewerClaudeCode, domain.AgentConfig{Model: "changed"})
			edited <- err
		}()
		select {
		case err := <-edited:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	approved, err := a.Review.TaskReviewerSettings(ctx, id)
	must(t, err)
	approved.Reviewers[0].Harness = domain.ReviewerCodex
	approved.Reviewers = append(approved.Reviewers, domain.TaskReviewer{ID: "intent", Harness: domain.ReviewerClaudeCode})
	_, err = a.Review.SaveTaskReviewerSettings(ctx, id, approved)
	must(t, err)

	result, err := a.Review.ReserveWorkflowPass(ctx, id, "pass", "batch", pr.URL, pr.HeadSHA, pr.BaseSHA, approved)
	require.ErrorIs(t, err, reviews.ErrInvalid)
	require.True(t, result.NotAccepted)
	runs, err := h.Store.ListReviewRunsBySession(ctx, id)
	must(t, err)
	require.Empty(t, runs)
	current, err := a.Review.TaskReviewerSettings(ctx, id)
	must(t, err)
	require.Equal(t, domain.ReviewerClaudeCode, current.Reviewers[0].Harness)
	require.Equal(t, "changed", current.Reviewers[0].AgentConfig.Model)
	require.Equal(t, approved.Reviewers[1:], current.Reviewers[1:])

	// No orphaned reservation should prevent restoring the approved roster.
	_, err = a.Review.SaveTaskReviewerSettings(ctx, id, approved)
	must(t, err)
}

func TestWorkflowReservationProtectsReviewerSettings(t *testing.T) {
	h := fixture(t, implementation, false)
	a, _ := reserveWorkspacePanel(h, workspaceFixture(h))
	roster, err := a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, domain.ReviewRunRunning, runs[0].Status)
	// A policy-only change still changes reservation.batch. Withdrawing
	// Auto Review does not release an outstanding publication receipt.
	_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, false, h.now)
	must(t, err)
	mode, err := a.Review.TaskReviewerMode(h.ctx, h.id.Root)
	must(t, err)
	require.Equal(t, "reserved", mode)
	roster.Reviewers[1].AgentConfig.UseMemories = new(false)
	require.NoError(t, a.Plan.CheckReviewers(roster.Reviewers))
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, roster)
	require.ErrorIs(t, err, reviews.ErrReviewAlreadyRunning)
	// Older clients can still set the primary without sending a full roster.
	_, err = a.Review.SwitchReviewer(h.ctx, h.id.Root, domain.ReviewerCodex, domain.AgentConfig{Model: "other"})
	require.ErrorIs(t, err, reviews.ErrReviewAlreadyRunning)
	sessions := session.NewWithDeps(session.Deps{Store: h.Store})
	_, err = sessions.SetReviewerHarness(h.ctx, h.id.Root, "", domain.AgentConfig{})
	var conflict *apierr.Error
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, apierr.KindConflict, conflict.Kind)
	require.Equal(t, "REVIEW_ALREADY_RUNNING", conflict.Code)
	got, err := a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	require.Equal(t, a.Panel.Roster.Reviewers, got.Reviewers)
}

func TestWorkflowPublisherChangesBeforePost(t *testing.T) {
	h := fixture(t, implementation, false)
	w := workspaceFixture(h)
	a, _ := reserveWorkspacePanel(h, w)
	testReaders(t, func(string, assignment) string {
		return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
	})
	for range 4 {
		h.dispatch(a)
	}
	claim := h.claim("ao.submitReview")
	cached, err := w.provider.AuthenticatedIdentity(h.ctx)
	must(t, err)
	require.Equal(t, testPublisher.Login, cached.Login)
	// Switch during the last local guard, after comparison and report validation.
	checks := 0
	a.Authorize = func(context.Context, Claim) error {
		checks++
		if checks == 3 {
			w.wrongAccount.Store(true)
		}
		return nil
	}
	out := a.Execute(h.ctx, claim)
	require.True(t, out.retryUnsent)
	require.Contains(t, out.Failure, domain.ErrPublisherChanged.Error())
	require.Zero(t, w.posts.Load())
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	require.Len(t, runs, 1)
	require.Empty(t, runs[0].GithubReviewID)
	require.NotEqual(t, domain.VerdictApproved, runs[0].Verdict)
}

func TestWorkflowPublisherFinalVerificationRedacted(t *testing.T) {
	h := fixture(t, implementation, false)
	w := workspaceFixture(h)
	a, _ := reserveWorkspacePanel(h, w)
	testReaders(t, func(string, assignment) string {
		return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
	})
	for range 4 {
		h.dispatch(a)
	}
	reviews.WithPublicationVerifier(func(ctx context.Context, run domain.ReviewRun, id string, scoped ports.SCMReviewPublicationVerifier) error {
		require.NotNil(t, scoped)
		published, err := scoped.HasPublishedReview(ctx, ports.SCMPRRef{URL: run.PRURL, Repo: ports.SCMRepo{Repo: "org/alpha", Owner: "org", Name: "alpha"}, Number: 1, ReviewTargetSHA: run.TargetSHA}, id)
		if w.verifications.Load() == 1 {
			assert.ErrorContains(t, err, "private verifier marker")
		} else {
			require.NoError(t, err)
			require.True(t, published)
		}
		return err
	})(a.Review)
	claim := h.claim("ao.submitReview")
	out := a.Execute(h.ctx, claim)
	require.True(t, out.Unknown)
	must(t, h.finish(h.ctx, claim, out))
	pending := h.view().Commands
	require.Len(t, pending, 1)
	require.NotContains(t, string(pending[0].Receipt), "private verifier marker")
	require.Contains(t, string(pending[0].Receipt), "verification")
	require.NotContains(t, out.Failure, "private verifier marker")
	require.Contains(t, out.Failure, "verification")
	h.now = h.now.Add(lease + time.Second)
	h.dispatch(a)
	require.Empty(t, h.view().Commands)
	require.Equal(t, int32(2), w.verifications.Load())
	require.Equal(t, int32(1), w.posts.Load())
}

func TestSharedWorkspacePublication(t *testing.T) {
	h := fixture(t, implementation, false)
	w := workspaceFixture(h)
	a, pr := reserveWorkspacePanel(h, w)
	testReaders(t, func(string, assignment) string {
		return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
	})
	for range 4 {
		h.dispatch(a)
	}
	reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
		if run.PRURL != pr.URL || run.TargetSHA != pr.HeadSHA || run.WorkflowBaseSHA != pr.BaseSHA || id != "42" {
			return ErrStale
		}
		return nil
	})(a.Review)
	claim := h.claim("ao.submitReview")
	result := a.Execute(h.ctx, claim)
	require.Empty(t, result.Failure)
	require.False(t, result.Unknown)
	// Stop after provider acceptance and before the command receipt.
	h.restart()
	h.now = h.now.Add(lease + time.Second)
	a = bindWorkspacePanel(h, w)
	h.dispatch(a)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, domain.VerdictApproved, runs[0].Verdict)
	require.Equal(t, "42", runs[0].GithubReviewID)
	require.Equal(t, int32(1), w.posts.Load())
	require.Empty(t, h.view().Commands)
}

func TestWorkflowPanelAgentRecovery(t *testing.T) {
	for _, scenario := range []string{"closed", "new-head", "new-base", "resolver retry", "roster", "review-off", "ended-pass", "accepted"} {
		t.Run(scenario, func(t *testing.T) {
			h := fixture(t, implementation, false)
			w := workspaceFixture(h)
			a, pr := reserveWorkspacePanel(h, w)
			c, ok, err := h.claimOne()
			must(t, err)
			require.True(t, ok)
			agents := h.Agents.(*controlledAgents)
			ctx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			if scenario == "accepted" {
				agents.beforeAcceptance = cancel
			} else {
				agents.pauseBeforeSpawn = true
			}
			out := a.Execute(ctx, c)
			require.True(t, out.Unknown, out.Failure)
			var id, pass string
			for _, cmd := range h.view().Commands {
				if cmd.EffectKey == c.Effect.Key {
					id, pass = cmd.AgentRequest, cmd.ReviewPass
				}
			}
			require.NotEmpty(t, pass)
			work := func() domain.CoordinationWork {
				w, found, err := h.Store.GetCoordinationWork(h.ctx, id)
				must(t, err)
				require.True(t, found)
				return w
			}
			before := work()
			if scenario == "accepted" {
				require.Equal(t, "running", before.Phase)
			} else {
				require.Equal(t, "pending", before.Phase)
			}
			h.restart()
			switch scenario {
			case "resolver retry":
				h.ReviewProvider = w.provider
				h.Reviewers = bindPanel(h, nil).Review.TaskReviewerSettings
				failed := false
				h.Store.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
					if !failed {
						failed = true
						return flow.TaskAgentSettings{}, fmt.Errorf("temporary account lookup failure")
					}
					return flow.TaskAgentSettings{}, nil
				})
			case "roster":
				h.ReviewProvider = w.provider
				h.Reviewers = func(context.Context, domain.SessionID) (domain.TaskReviewerSettings, error) {
					roster := a.Panel.Roster
					roster.Reviewers = roster.Reviewers[:1]
					return roster, nil
				}
			case "review-off":
				_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, false, h.now)
				must(t, err)
			case "ended-pass":
				changed, err := h.Store.UpdateReviewRunResult(h.ctx, pass, domain.ReviewRunFailed, domain.VerdictNone, "ended", "", false)
				must(t, err)
				require.True(t, changed)
			default:
				if scenario == "new-head" {
					pr.HeadSHA = strings.Repeat("b", 40)
				} else if scenario == "new-base" {
					pr.BaseSHA = strings.Repeat("a", 40)
				} else {
					pr.Closed = true
				}
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			}
			agents = h.Agents.(*controlledAgents)
			agents.pauseAfterDelivery = true
			svc := coordination.New(coordination.Deps{Store: h.Store, AdmitWorkflowAgent: h.AdmitAgent, Spawner: agents, Messenger: agents})
			must(t, svc.Process(h.ctx, id))
			got := work()
			if scenario == "resolver retry" {
				require.Equal(t, "pending", got.Phase)
				require.Empty(t, got.TargetSessionID)
				must(t, svc.Process(h.ctx, id))
				got = work()
				require.Equal(t, "running", got.Phase)
				require.NotEmpty(t, got.TargetSessionID)
				require.Equal(t, "turn-"+domain.CoordinationWorkDeliveryID(id), got.TargetTurnID)
			} else if scenario == "accepted" {
				require.Equal(t, "running", got.Phase)
				require.Equal(t, before.TargetSessionID, got.TargetSessionID)
				require.Equal(t, "turn-"+domain.CoordinationWorkDeliveryID(id), got.TargetTurnID)
				must(t, h.Store.SettleTurn(h.ctx, domain.CoordinationWorkDeliveryID(id), got.TargetTurnID, domain.TurnStateCompleted, "", h.now))
				must(t, svc.Process(h.ctx, id))
				require.Equal(t, "completed", work().Outcome)
			} else {
				require.Equal(t, "cancelled", got.Outcome)
				require.Empty(t, got.TargetSessionID)
			}
		})
	}
}

func TestConcurrentWorkspaceComparisons(t *testing.T) {
	h := fixture(t, implementation, false)
	w := workspaceFixture(h)
	pub := publicationTarget{w.provider, testPublisher, bindPanel(h, nil)}
	type result struct {
		m    flow.Record
		name string
		err  error
	}
	results := make(chan result, 2)
	for _, name := range []string{"alpha", "beta"} {
		go func() {
			m, err := pub.comparison(h.ctx, flow.Check{PRURL: "https://github.com/org/" + name + "/pull/1", HeadSHA: w.head[name]})
			results <- result{m, name, err}
		}()
	}
	for range 2 {
		r := <-results
		must(t, r.err)
		require.Equal(t, "org/"+r.name, r.m["repository"])
		require.Equal(t, w.head[r.name], r.m["head"])
		require.Equal(t, w.base[r.name], r.m["base"])
	}
}

// Exercise the published caller, including the transition from unreserved
// analysis agents to four agents bound to the private comparison.
func TestWorkflowDesignPanel(t *testing.T) {
	t.Run("linked agents", func(t *testing.T) { exerciseDesignPanel(t, false, false, true) })
	t.Run("normal", func(t *testing.T) { exerciseDesignPanel(t, false, false, false) })
	t.Run("one correction", func(t *testing.T) { exerciseDesignPanel(t, false, true, false) })
	t.Run("lost acknowledgement with Auto Review off", func(t *testing.T) { exerciseDesignPanel(t, true, false, false) })
}

func setupDesignPanel(t *testing.T, five, linked bool) (*harness, domain.ProjectConfig, flow.Definition, []string, []domain.ReviewerHarness) {
	h := fixture(t, implementation, false)
	source := domain.ProjectConfig{AutoReview: true, Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}, AdditionalReviewers: []domain.ReviewerConfig{
		{Harness: domain.ReviewerClaudeCode}, {Harness: domain.ReviewerDeepSeek}, {Harness: domain.ReviewerClaudeCode},
	}}
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RepoOriginURL: "https://github.com/org/alpha.git", RegisteredAt: h.now, Config: source}))
	const custom = "team.implementation@1"
	const caller = "team.design-first@2"
	roles := []string{"general", "intent", "compliance", "security"}
	harnesses := []domain.ReviewerHarness{domain.ReviewerClaudeCode, domain.ReviewerCodex, domain.ReviewerDeepSeek, domain.ReviewerOpenCodeV2}

	sources := panelSources(t)
	if five {
		sources = performancePanel(t)
	}
	var definition flow.Definition
	publish := func(d flow.Definition) {
		t.Helper()
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
	}
	for _, d := range flow.ExampleDefinitions() {
		switch d.Ref {
		case "team.review-panel@1":
			d.Source = sources[d.Ref]
			for i, name := range roles {
				d.Source = inlineAgent(t, d.Source, name, string(harnesses[i]), "default", "default")
			}
			if linked {
				d.Source = linkedPanel(h, d)
			}
			publish(d)
			parent := flow.Definition{Ref: custom, Source: strings.Replace(flow.Implementation, implementation, custom, 1)}
			proposed, err := h.Store.EditWorkflow(h.ctx, "project", "replaceReview", d.Ref, parent)
			must(t, err)
			require.Empty(t, proposed.Definition.TaskType)
			require.Empty(t, proposed.Issues)
			publish(proposed.Definition)
		case design:
			d.Ref = caller
			d.Source = strings.NewReplacer(design, caller, implementation, custom).Replace(d.Source)
			definition = d
			publish(d)
		case "team.specification@1":
			publish(d)
		}
	}
	h.Store.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { return testPublisher, nil })
	if five {
		roles = append(roles, "performance-reviewer")
		harnesses = append(harnesses, domain.ReviewerClaudeCode)
	}
	docs, err := h.Store.WorkflowDefinitions(h.ctx, "project")
	must(t, err)
	for _, d := range docs {
		if d.Ref == definition.Ref {
			definition, _, err = flow.CatalogueEntry(d, docs)
			must(t, err)
		}
	}
	return h, source, definition, roles, harnesses
}

func exerciseDesignPanel(t *testing.T, lose, correction, linked bool) {
	five := !lose && !correction && !linked
	h, source, definition, roles, harnesses := setupDesignPanel(t, five, linked)
	const custom = "team.implementation@1"
	caller := definition.Ref
	review := &flow.ReviewerSelection{Worker: "codex"}
	preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", definition, review)
	must(t, err)
	require.NotNil(t, preview.Panel)
	require.NotEmpty(t, preview.Panel.Key)
	require.Equal(t, roles, preview.PanelRoles)
	if five {
		var actions []string
		for _, row := range preview.Panel.Rows {
			actions = append(actions, row.Action)
		}
		require.Equal(t, []string{"Keep", "Change", "Keep", "Change", "Add"}, actions)
		recordInspection(t, "panel-setup", preview)
	}
	choice := flow.Selection{PanelKey: preview.Panel.Key, Ref: caller, Harness: "codex", Review: review}
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", choice)
	require.ErrorIs(t, err, domain.ErrPublisherMissing)
	choice.Publisher = preview.WorkflowPublisher
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", choice)
	must(t, err)
	require.NotNil(t, launch.Reviewers)
	pinned, err := flow.Recompile(launch.Graph, launch.Snapshot)
	must(t, err)
	require.Equal(t, roles, pinned.PanelRoles())
	if linked {
		require.Equal(t, "team.review-panel@1", preview.PanelWorkflow)
		require.Equal(t, "team.audit@1", pinned.PanelRole("security").Template)
		require.True(t, pinned.PanelRole("security").IsReview())
	}
	must(t, h.Store.CheckPanel(h.ctx, "project", pinned, launch.Reviewers.Reviewers))
	launch.Files = []domain.WorkflowInput{{Path: ".ao/attachments/request.md", Content: []byte("attachment")}}
	seed := domain.SessionRecord{WorkflowRef: caller, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, AutoReviewEnabled: true, ReviewerHarness: harnesses[0], Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now}
	seed.ClientRequestID, seed.ClientRequestHash = "direct-panel", "original"
	failed := seed
	failed.WorkflowLaunch.Files = []domain.WorkflowInput{{Path: ".."}}
	_, _, err = h.Store.CreateClientRequestSession(h.ctx, failed)
	require.Error(t, err)
	_, exists, err := h.Store.GetSessionByClientRequestID(h.ctx, seed.ClientRequestID)
	must(t, err)
	require.False(t, exists)
	rec, fresh, err := h.Store.CreateClientRequestSession(h.ctx, seed)
	must(t, err)
	require.True(t, fresh)
	must(t, h.Store.CommitClientRequestSession(h.ctx, rec.ID))
	duplicate, fresh, err := h.Store.CreateClientRequestSession(h.ctx, seed)
	must(t, err)
	require.False(t, fresh)
	require.Equal(t, rec.ID, duplicate.ID)
	h.id.Root = rec.ID
	project, ok, err := h.Store.GetProject(h.ctx, "project")
	must(t, err)
	require.True(t, ok)
	require.Equal(t, source, project.Config)
	w := workspaceFixture(h)
	rec.Metadata.WorkspacePath = w.root
	sessions := &observedSessions{current: domain.Session{SessionRecord: rec}}
	launcher, sink, lead := &nativeLauncher{}, &feedbackSink{}, &designLead{}
	host := liveHost(h, sessions, sink, launcher, reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
		if run.TargetSHA != w.head["alpha"] || run.WorkflowBaseSHA != w.base["alpha"] || id != "42" {
			return ErrStale
		}
		return nil
	}))
	host.GitHub, host.Sessions = w.provider, lead
	h.Reviewers, h.ReviewProvider = host.Review.TaskReviewerSettings, w.provider
	roster, err := host.Review.TaskReviewerSettings(h.ctx, rec.ID)
	must(t, err)
	require.Equal(t, *launch.Reviewers, roster)
	const footer = "Attached files (read these files in the workspace for context):\n- .ao/attachments/request.md"
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "original brief\n\n"+footer, true))
	pr := domain.PullRequest{SessionID: rec.ID, Number: 1, URL: "https://github.com/org/alpha/pull/1", HeadSHA: w.head["alpha"], BaseSHA: w.base["alpha"]}
	testReaders(t, func(prompt string, data assignment) string {
		raw, _ := json.Marshal(data)
		assert.NotContains(t, string(raw), ".ao/attachments")
		assert.NotContains(t, string(raw), "Attached files")
		if data.Inputs["pr"] == nil {
			if strings.Contains(prompt, "specification") {
				return `{"content":"approved spec"}`
			}
			return `{"content":"analysis"}`
		}
		assert.Equal(t, flow.Record{"url": pr.URL, "repository": "org/alpha", "head": pr.HeadSHA, "base": pr.BaseSHA}, data.Inputs["pr"])
		assert.NotContains(t, string(raw), "approved spec")
		assert.NotContains(t, string(raw), "attachment")
		assert.Equal(t, strings.HasPrefix(prompt, roles[1]), strings.Contains(string(raw), "original brief"))
		assert.Equal(t, strings.HasPrefix(prompt, roles[1]), data.Inputs["files"] != nil)
		assert.Equal(t, strings.HasPrefix(prompt, roles[2]), data.Inputs["spec"] != nil)
		if correction && strings.HasPrefix(prompt, roles[3]) {
			return `{"approved":false,"summary":"validate input","requiredChanges":[{"file":"file","line":1,"severity":"high","description":"missing validation","recommendation":"reject invalid input"}],"suggestions":[]}`
		}
		return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
	})
	for range 3 {
		advanceLive(h, host)
	}
	require.Empty(t, lead.inputs)
	// Only the specification reviewer gets the approved previous output.
	// Only the context reviewer gets the original attachment.
	v := h.view()
	require.Equal(t, "original brief", v.State.Inputs["prompt"])
	spec, ok := v.State.Pending[v.Commands[0].Path].Inputs["candidate"].(flow.Ref)
	require.True(t, ok)
	inputs, _, err := h.Store.WorkflowInputs(h.ctx, rec.ID)
	must(t, err)
	attachment, ok := inputs[0].(flow.Ref)
	require.True(t, ok)
	var readChecks atomic.Int32
	h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
		for _, ref := range []string{attachment.ID, spec.ID} {
			got, err := h.AgentArtifact(ctx, id, request, ref, 0)
			assigned := ref == attachment.ID && data.Inputs["files"] != nil || ref == spec.ID && data.Inputs["spec"] != nil
			_, listed := data.Files[ref]
			assert.Equal(t, assigned, listed)
			if assigned {
				assert.NoError(t, err)
				assert.Equal(t, map[string]string{attachment.ID: "attachment", spec.ID: "approved spec"}[ref], string(got))
			} else {
				assert.ErrorContains(t, err, "not assigned")
				assert.Nil(t, got)
			}
			readChecks.Add(1)
		}
	}
	must(t, h.Decide(h.ctx, h.id, h.gate("approve")))
	advanceLive(h, host)
	require.Len(t, lead.inputs, 1)
	require.Contains(t, lead.inputs[0], "approved spec")
	require.Contains(t, lead.inputs[0], footer)
	h.now = h.now.Add(2 * time.Minute)
	pr.UpdatedAt, pr.ReviewObservedAt = h.now, h.now
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: pr.HeadSHA}}
	w.lostResponse.Store(lose)
	if !lose {
		var readers []func() error
		host.scheduleReader = func(work func() error) { readers = append(readers, work) }
		for range 3 {
			advanceLive(h, host)
			if len(readers) > 0 {
				break
			}
		}
		require.Len(t, readers, len(roles))
		if five {
			must(t, readers[4]())
		}
		for _, index := range []int{2, 0, 1} {
			must(t, readers[index]())
		}
		partial := inspectStable(h)
		if correction {
			recordInspection(t, "reviewing", partial)
			// A setting changes future reservations, not the receipts already
			// recorded for the current pass. Inspection must not wake the run.
			_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, false, h.now)
			must(t, err)
			disabled := inspectStable(h)
			require.NotNil(t, disabled.AutoReview)
			require.False(t, *disabled.AutoReview)
			require.Equal(t, partial.Steps, disabled.Steps)
			require.Equal(t, partial.Events, disabled.Events)
			recordInspection(t, "review-disabled", disabled)
			_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
			must(t, err)
			// A work-in-progress revision must not change the active panel or its caller.
			_, err = h.Store.EditWorkflow(h.ctx, "project", "draft", "", flow.Definition{
				Ref: "team.design-first@3", Source: "id: team.design-first@3\nsteps: [",
			})
			must(t, err)
			require.Equal(t, launch.Snapshot, partial.Snapshot)
			require.Equal(t, partial, inspectStable(h))
		}
		require.Greater(t, len(partial.Steps), 4)
		leadStep := partial.Steps[4]
		require.Equal(t, "task.lead", leadStep.Name)
		require.NotNil(t, leadStep.Plan)
		require.True(t, leadStep.PlanApproved)
		require.Equal(t, "approved spec", leadStep.Plan.Content)
		require.Len(t, partial.Groups, 2)
		group := partial.Groups[1]
		completed := []string{"general", "intent", "compliance"}
		if five {
			completed = append(completed, "performance")
		}
		require.Equal(t, completed, group.Completed)
		require.Equal(t, []string{"security"}, group.Outstanding)
		require.False(t, group.Joined)
		require.Equal(t, "ao.reviewTarget", group.Location.Event)
		require.NotEmpty(t, group.Location.Occurrence)
		require.Equal(t, []string{"build · " + custom, "panel · team.review-panel@1"}, group.Location.Calls)
		require.Len(t, partial.Reviews, 1)
		for _, step := range partial.Steps {
			if step.Location.Group != group.ID {
				continue
			}
			require.Equal(t, partial.Reviews[0].ID, step.ReviewPass)
			require.NotEmpty(t, step.Location.Node)
			if step.Location.Branch == "security" {
				require.Nil(t, step.Report)
				continue
			}
			require.NotEmpty(t, step.AgentTurn)
			require.NotEmpty(t, step.AgentSession)
			require.True(t, step.Report.Approved)
		}
		must(t, readers[3]())
		if correction {
			joined := inspectStable(h)
			recordInspection(t, "joined", joined)
			require.True(t, joined.Groups[1].Joined)
			security := joined.Steps[len(joined.Steps)-2]
			require.Equal(t, "security", security.Location.Branch)
			require.NotNil(t, security.Report)
			require.False(t, security.Report.Approved)
			require.Equal(t, 1, security.Report.RequiredChanges)
			publication := joined.Steps[len(joined.Steps)-1]
			require.Equal(t, "ao.submitReview", publication.Name)
			require.Equal(t, security.ReviewPass, publication.ReviewPass)
			require.NotNil(t, publication.Report)
			require.Equal(t, 1, publication.Report.RequiredChanges)
			require.False(t, publication.Received)
			require.Empty(t, sink.inputs)

			require.Equal(t, "matching", joined.Reviews[0].Comparison)
			require.NotEmpty(t, joined.Reviews[0].Base)
			for _, tc := range []struct{ head, base, want string }{
				{pr.HeadSHA, "", "unknown"},
				{"B", "", "superseded"},
				{"", "different-base", "superseded"},
			} {
				pr.HeadSHA, pr.BaseSHA = tc.head, tc.base
				pr.UpdatedAt = pr.UpdatedAt.Add(time.Second)
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
				moved := inspectStable(h)
				require.Equal(t, tc.head, moved.PullRequests[0].Head)
				require.Equal(t, tc.base, moved.PullRequests[0].Base)
				require.Equal(t, tc.want, moved.Reviews[0].Comparison)
			}
			return
		}
		host.scheduleReader = nil
	}
	for range 6 {
		advanceLive(h, host)
		if lose && w.posts.Load() != 0 {
			break
		}
	}
	if lose {
		require.Len(t, h.view().Commands, 1)
		require.Equal(t, int32(1), w.posts.Load())
		_, err = h.Store.SetSessionAutoReview(h.ctx, rec.ID, false, h.now)
		must(t, err)
		h.restart()
		h.now = h.now.Add(lease + time.Second)
		host = liveHost(h, sessions, sink, launcher, reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
			if run.TargetSHA != pr.HeadSHA || id != "42" {
				return ErrStale
			}
			return nil
		}))
		host.GitHub, host.Sessions = w.provider, lead
		h.Reviewers, h.ReviewProvider = host.Review.TaskReviewerSettings, w.provider
		w.wrongAccount.Store(true)
		advanceLive(h, host)
		require.Len(t, h.view().Commands, 1)
		blocked, err := h.InspectRun(h.ctx, rec.ID, nil)
		must(t, err)
		require.Contains(t, blocked.Blockers, domain.ErrPublisherChanged.Error())
		w.wrongAccount.Store(false)
		advanceLive(h, host)
		advanceLive(h, host)
	}
	view, err := h.InspectRun(h.ctx, rec.ID, nil)
	must(t, err)
	require.Empty(t, view.Blockers)
	require.Contains(t, view.Selection, "Approved GitHub publisher · @owner")
	require.Equal(t, int32(1), w.posts.Load(), "%+v", view.Steps)
	require.Zero(t, launcher.launches)
	require.Empty(t, sink.inputs)
	require.Len(t, lead.inputs, 1)
	// A POST can succeed while verification leaves the command claimed.
	submissions := 0
	seen := map[string]domain.AgentHarness{}
	for _, step := range view.Steps {
		if step.Name == "ao.submitReview" {
			submissions++
			require.Equal(t, "settled", step.Status)
			require.True(t, step.Received)
			require.False(t, step.Failed)
		}
		if step.AgentSession == "" {
			continue
		}
		child, ok, err := h.Store.GetSession(h.ctx, domain.SessionID(step.AgentSession))
		must(t, err)
		require.True(t, ok)
		require.Equal(t, w.root, child.Metadata.WorkspacePath)
		require.Equal(t, rec.ID, child.TaskParentID)
		seen[step.Name] = child.Harness
	}
	require.Equal(t, 1, submissions)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, rec.ID)
	must(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, domain.VerdictApproved, runs[0].Verdict)
	require.Equal(t, "42", runs[0].GithubReviewID)
	require.Equal(t, pr.HeadSHA, runs[0].TargetSHA)
	require.Equal(t, pr.BaseSHA, runs[0].WorkflowBaseSHA)
	require.Equal(t, int32(len(roles)*2), readChecks.Load())
	require.Len(t, seen, len(roles)+3)
	for i, role := range roles {
		require.Equal(t, domain.AgentHarness(harnesses[i]), seen[role])
	}
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	if five {
		h.restart()
		host = liveHost(h, sessions, sink, launcher)
		later, err := host.Review.TaskReviewerSettings(h.ctx, rec.ID)
		must(t, err)
		require.Equal(t, roster, later)
		must(t, h.Store.CheckPanel(h.ctx, "project", pinned, later.Reviewers))
		pr.HeadSHA = "later"
		pr.UpdatedAt = h.now.Add(time.Minute)
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
		sessions.current.PRs = []domain.PRFacts{{URL: pr.URL, Number: 1, HeadSHA: pr.HeadSHA}}
		pass, err := host.Review.ReserveWorkflowPass(h.ctx, rec.ID, "next", "second", pr.URL, pr.HeadSHA, pr.BaseSHA, later)
		must(t, err)
		require.True(t, pass.Created)
		require.Equal(t, harnesses[0], pass.Run.Harness)
	}

}

func TestWorkflowQueuePanelSetup(t *testing.T) {
	h, source, definition, roles, _ := setupDesignPanel(t, true, false)
	enabled := true
	input := &flow.ReviewerSelection{AutoReview: &enabled, Worker: "codex", Reviewers: append(source.Reviewers, source.AdditionalReviewers...)}
	preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", definition, input)
	must(t, err)
	require.Len(t, preview.Panel.Reviewers, 5)
	require.False(t, preview.Panel.Matches)
	recordInspection(t, "queue-setup", preview)
	input.Reviewers = preview.Panel.Reviewers
	check, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", definition, input)
	must(t, err)
	require.True(t, check.Panel.Matches)
	require.Equal(t, preview.Panel.Key, check.Panel.Key)
	recordInspection(t, "queue-matched", check)
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	service := workqueue.New(workqueue.Deps{Store: h.Store, Now: func() time.Time { return h.now }})
	settings := domain.WorkQueueSettings{WorkflowRef: definition.Ref, WorkflowPanelKey: check.Panel.Key, AutoReview: true, AutoMerge: true, Reviewer: input.Reviewers[0], AdditionalReviewers: input.Reviewers[1:], Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}
	draft := true
	edit := workqueue.ItemInput{Draft: &draft, Settings: &settings, LaneID: "lane", ClientRequestID: "panel", Title: "Review", Prompt: "saved test"}
	item, err := service.Create(h.ctx, "project", edit)
	must(t, err)
	item, err = service.Item(h.ctx, "project", item.ID)
	must(t, err)
	require.Nil(t, item.Settings.WorkflowPublisher)
	require.Empty(t, item.Settings.WorkflowPanelKey)
	require.Equal(t, settings.AdditionalReviewers, item.Settings.AdditionalReviewers)
	draft = false
	edit.Revision = item.Revision
	_, err = service.Edit(h.ctx, "project", item.ID, edit)
	require.ErrorContains(t, err, "publisher")
	settings.WorkflowPublisher = check.WorkflowPublisher
	current := testPublisher
	h.Store.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { return current, nil })
	current.ID++
	_, err = service.Edit(h.ctx, "project", item.ID, edit)
	require.ErrorContains(t, err, "publisher changed")
	current = testPublisher
	changedAccount := func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		a, e := testAgentSettings(ctx, id, r)
		a.AccountID = "changed"
		return a, e
	}
	h.Store.SetWorkflowAgentResolver(changedAccount)
	_, err = service.Edit(h.ctx, "project", item.ID, edit)
	require.ErrorContains(t, err, "Review panel changed")
	h.Store.SetWorkflowAgentResolver(testAgentSettings)
	approved, err := service.Edit(h.ctx, "project", item.ID, edit)
	must(t, err)
	require.False(t, approved.Draft)
	require.Equal(t, &testPublisher, approved.Settings.WorkflowPublisher)
	require.NotEqual(t, item.Settings.WorkflowSnapshot, approved.Settings.WorkflowSnapshot)
	_, err = service.Edit(h.ctx, "project", item.ID, edit)
	require.Error(t, err)

	// A saved pending item keeps publisher approval but no transient key.
	pending, err := service.Item(h.ctx, "project", approved.ID)
	must(t, err)
	require.Empty(t, pending.Settings.WorkflowPanelKey)
	reopened, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", definition, input)
	must(t, err)
	pending.Settings.WorkflowPanelKey = reopened.Panel.Key
	briefEdit := edit
	briefEdit.Prompt, briefEdit.Settings, briefEdit.Revision = "Updated brief", &pending.Settings, pending.Revision
	h.Store.SetWorkflowAgentResolver(changedAccount)
	_, err = service.Edit(h.ctx, "project", pending.ID, briefEdit)
	require.ErrorContains(t, err, "Review panel changed")
	h.Store.SetWorkflowAgentResolver(testAgentSettings)
	unchanged, err := service.Item(h.ctx, "project", pending.ID)
	must(t, err)
	require.Equal(t, approved.Settings.WorkflowSnapshot, unchanged.Settings.WorkflowSnapshot)
	require.Equal(t, approved.Prompt, unchanged.Prompt)

	_, err = h.Store.UpdateProjectSettings(h.ctx, "project", "Project", domain.ProjectConfig{})
	must(t, err)
	_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: "team.design-first@3", Source: strings.ReplaceAll(definition.Source, definition.Ref, "team.design-first@3")})
	must(t, err)
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	current.ID++
	_, claimed, err := h.Store.ClaimWorkQueueItem(h.ctx, "project", "stale", "stale", h.now)
	must(t, err)
	require.False(t, claimed)
	blocked, err := service.Item(h.ctx, "project", item.ID)
	must(t, err)
	require.Contains(t, blocked.Error, "Restore the approved account")
	require.Equal(t, approved.Settings.WorkflowSnapshot, blocked.Settings.WorkflowSnapshot)
	current = testPublisher
	edit.Revision = blocked.Revision
	renewed, err := service.Edit(h.ctx, "project", item.ID, edit)
	must(t, err)
	require.Equal(t, approved.Settings.WorkflowSnapshot, renewed.Settings.WorkflowSnapshot)
	live := admitTestQueue(h, q, true, beforeTick, workspaceFixture(h))
	require.Equal(t, approved.Settings.WorkflowSnapshot, live.item.Settings.WorkflowSnapshot)
	raw, err := h.Store.WorkflowGraph(h.ctx, approved.Settings.WorkflowSnapshot)
	must(t, err)
	plan, err := flow.PinnedImplementation(raw, approved.Settings.WorkflowSnapshot, definition.Ref, true, true)
	must(t, err)
	require.Equal(t, roles, plan.PanelRoles())
	roster, err := live.host.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	must(t, h.Store.CheckPanel(h.ctx, "project", plan, roster.Reviewers))
	testReaders(t, func(string, assignment) string { return `{"content":"analysis"}` })
	advanceLive(h, live.host)
	require.Equal(t, approved.Settings.WorkflowSnapshot, h.view().State.Plan)
}

func TestWorkflowPanelSelectionChecks(t *testing.T) {
	h, _, def, _, _ := setupDesignPanel(t, true, false)
	preview := func(review *flow.ReviewerSelection) *flow.PanelSetup {
		t.Helper()
		v, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", def, review)
		must(t, err)
		require.NotNil(t, v.Panel)
		return v.Panel
	}
	input := &flow.ReviewerSelection{Worker: "codex"}
	proposal := preview(input)
	valid := flow.Selection{Ref: def.Ref, Harness: "codex", PanelKey: proposal.Key, Publisher: &testPublisher}
	for _, modify := range []func(*flow.Selection){
		func(s *flow.Selection) { s.PanelKey = "forged" },
		func(s *flow.Selection) { s.Harness = "claude-code" },
		func(s *flow.Selection) { s.Fork = true },
		func(s *flow.Selection) { s.Ref = implementation },
	} {
		stale := valid
		modify(&stale)
		_, err := h.Store.ResolveWorkflow(h.ctx, "project", stale)
		require.ErrorIs(t, err, domain.ErrPanelChanged)
	}
	h.Store.SetWorkflowAgentResolver(func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		a, e := testAgentSettings(ctx, id, r)
		a.AccountID = "changed"
		return a, e
	})
	_, err := h.Store.ResolveWorkflow(h.ctx, "project", valid)
	require.ErrorIs(t, err, domain.ErrPanelChanged)
	h.Store.SetWorkflowAgentResolver(testAgentSettings)
	members := proposal.Reviewers
	members[1].AgentConfig = domain.AgentConfig{Model: "selected", Effort: "high"}
	input.Reviewers = members
	match := preview(input)
	require.True(t, match.Matches)
	require.Equal(t, members, match.Reviewers)
	members[0], members[1] = members[1], members[0]
	input.Reviewers = append(members, domain.ReviewerConfig{Harness: domain.ReviewerCodex})
	swap := preview(input)
	require.Equal(t, 2, swap.Rows[0].From)
	require.Equal(t, 1, swap.Rows[1].From)
	require.Equal(t, "Remove", swap.Rows[5].Action)
	require.Equal(t, match.Reviewers, swap.Reviewers)
	input.Reviewers[4], input.Reviewers[5] = input.Reviewers[5], input.Reviewers[4]
	moved := preview(input)
	require.Equal(t, "Move", moved.Rows[4].Action)
	require.Equal(t, 6, moved.Rows[4].From)
	require.Equal(t, "Remove", moved.Rows[5].Action)
	require.Equal(t, 5, moved.Rows[5].From)
	require.Equal(t, match.Reviewers, moved.Reviewers)
	input.Reviewers[4], input.Reviewers[5] = input.Reviewers[5], input.Reviewers[4]
	h.Store.SetWorkflowAgentResolver(func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		if r.Model == "performance-model" {
			return flow.TaskAgentSettings{}, fmt.Errorf("%w: private credential error", flow.ErrReviewerAccount)
		}
		if r.Harness == string(domain.ReviewerOpenCodeV2) {
			return flow.TaskAgentSettings{}, flow.ErrReviewerModel
		}
		return testAgentSettings(ctx, id, r)
	})
	unavailable := preview(input)
	require.Empty(t, unavailable.Key)
	require.Equal(t, flow.ErrReviewerModel.Error(), unavailable.Rows[3].Blocker)
	require.Equal(t, flow.ErrReviewerAccount.Error(), unavailable.Rows[4].Blocker)
	require.NotContains(t, unavailable.Rows[4].Blocker, "private")
	input.AutoReview = new(bool)
	inactive := preview(input)
	require.False(t, inactive.Active)
	require.Empty(t, inactive.Reviewers)
	h.Store.SetWorkflowAgentResolver(testAgentSettings)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RegisteredAt: h.now, Config: domain.ProjectConfig{AutoReview: true}}))
	missing := preview(nil)
	require.Empty(t, missing.Key)
	require.Contains(t, missing.Blocker, "GitHub")
}

func TestWorkflowPanelReplacementInheritsCompatibleEffort(t *testing.T) {
	h, source, def, _, _ := setupDesignPanel(t, true, false)
	source.AdditionalReviewers = append(source.AdditionalReviewers, domain.ReviewerConfig{
		Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "old-model", Effort: "high", Permissions: domain.PermissionModeAuto},
	})
	_, err := h.Store.UpdateProjectSettings(h.ctx, "project", "Project", source)
	must(t, err)
	resolver := func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		if r.Model == "performance-model" {
			if r.Effort == "high" {
				return flow.TaskAgentSettings{}, flow.ErrReviewerModel
			}
			if r.Effort == "default" {
				r.Effort = "low"
			}
		}
		return testAgentSettings(ctx, id, r)
	}
	h.Store.SetWorkflowAgentResolver(resolver)
	preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", def, &flow.ReviewerSelection{Worker: "codex"})
	must(t, err)
	row := preview.Panel.Rows[4]
	require.Empty(t, row.Blocker)
	require.Equal(t, "Change", row.Action)
	require.Equal(t, "performance-model", row.Required.Model)
	require.Equal(t, "low", row.Required.Effort)
	require.NotEmpty(t, preview.Panel.Key)
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{PanelKey: preview.Panel.Key, Ref: def.Ref, Harness: "codex", Publisher: preview.WorkflowPublisher})
	must(t, err)
	require.Equal(t, domain.AgentConfig{Model: "performance-model", Permissions: domain.PermissionModeAuto}, launch.Reviewers.Reviewers[4].AgentConfig)
	pinned, err := flow.Recompile(launch.Graph, launch.Snapshot)
	must(t, err)
	require.Equal(t, "low", pinned.PanelRole(row.Role).Agent.Effort)
	h.Store.SetWorkflowAgentResolver(testAgentSettings)
	compatible, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", def, &flow.ReviewerSelection{Worker: "codex"})
	must(t, err)
	require.Equal(t, "high", compatible.Panel.Rows[4].Required.Effort)
}

func TestWorkflowPinnedReviewerEdits(t *testing.T) {
	h, _, def, _, _ := setupDesignPanel(t, false, false)
	review := &flow.ReviewerSelection{Worker: "codex"}
	v, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", def, review)
	must(t, err)
	require.True(t, v.Definition.ReviewPanel)
	l, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{
		PanelKey: v.Panel.Key, Ref: def.Ref, Harness: "codex", Review: review, Publisher: v.WorkflowPublisher,
	})
	must(t, err)
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: def.Ref, WorkflowLaunch: l,
		ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, AutoReviewEnabled: true,
		CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	service := bindPanel(h, nil).Review
	mode, err := service.TaskReviewerMode(h.ctx, rec.ID)
	must(t, err)
	require.Equal(t, "panel", mode)
	for _, change := range []func(*domain.TaskReviewerSettings){
		func(r *domain.TaskReviewerSettings) { r.Reviewers[1].Disabled = true },
		func(r *domain.TaskReviewerSettings) { r.Reviewers[2].AgentConfig.Model = "other" },
		func(r *domain.TaskReviewerSettings) { r.Reviewers[0].Harness = domain.ReviewerDeepSeek },
	} {
		r, err := service.TaskReviewerSettings(h.ctx, rec.ID)
		must(t, err)
		require.Len(t, r.Reviewers, 4)
		change(&r)
		_, err = service.SaveTaskReviewerSettings(h.ctx, rec.ID, r)
		require.ErrorIs(t, err, domain.ErrPanelChanged)
	}
	got, err := service.TaskReviewerSettings(h.ctx, rec.ID)
	must(t, err)
	require.Equal(t, l.Reviewers.Reviewers, got.Reviewers)
	// An unchanged set of pinned roles still passes the host's binding checks.
	_, err = service.SaveTaskReviewerSettings(h.ctx, rec.ID, got)
	must(t, err)
}

func TestWorkflowDirectAutomationPanel(t *testing.T) {
	h, project, def, _, _ := setupDesignPanel(t, false, false)
	publisher := testPublisher
	calls := 0
	h.Store.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { calls++; return publisher, nil })
	preview := func(enabled bool) (flow.Preview, flow.Selection) {
		t.Helper()
		project.AutoReview = !enabled
		must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RegisteredAt: h.now, RepoOriginURL: "https://github.com/org/alpha.git", Config: project}))
		review := &flow.ReviewerSelection{Worker: "codex", AutoReview: &enabled, Launch: &flow.LaunchCheck{Task: domain.TaskImplementation, Merge: true, PromptProvided: true}}
		v, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", def, review)
		must(t, err)
		require.NotNil(t, v.Panel)
		require.Equal(t, enabled, v.Panel.Active)
		require.NotEmpty(t, v.ReaderKey)
		return v, flow.Selection{ReviewedAutomation: true, Ref: def.Ref, Harness: "codex", Merge: true, ReaderKey: v.ReaderKey, PanelKey: v.Panel.Key, Publisher: v.WorkflowPublisher, Review: &flow.ReviewerSelection{Worker: "codex", AutoReview: &enabled}}
	}
	active, choice := preview(true)
	require.NotEmpty(t, choice.PanelKey)
	require.Equal(t, "Project reviewers", active.Panel.Source)
	require.Equal(t, &publisher, choice.Publisher)
	t.Run("explicit reviewers must match the approved panel", func(t *testing.T) {
		review := *choice.Review
		review.Reviewers = active.Panel.Reviewers
		review.Launch = &flow.LaunchCheck{Task: domain.TaskImplementation, Merge: true, PromptProvided: true}
		v, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", def, &review)
		must(t, err)
		require.Equal(t, "Task reviewers", v.Panel.Source)
		require.True(t, v.Panel.Matches)
		require.NotEqual(t, choice.ReaderKey, v.ReaderKey)
		explicit := choice
		review.Launch = nil
		explicit.Review, explicit.ReaderKey, explicit.PanelKey = &review, v.ReaderKey, v.Panel.Key
		launch, err := h.Store.ResolveWorkflow(h.ctx, "project", explicit)
		must(t, err)
		require.Len(t, launch.Reviewers.Reviewers, len(review.Reviewers))
		require.Equal(t, publisher, launch.Publisher)
		explicit.Publisher = nil
		_, err = h.Store.ResolveWorkflow(h.ctx, "project", explicit)
		require.ErrorIs(t, err, domain.ErrPublisherMissing)
		explicit.Publisher = &publisher
		review.Reviewers = project.Reviewers
		_, err = h.Store.ResolveWorkflow(h.ctx, "project", explicit)
		require.ErrorIs(t, err, domain.ErrPanelChanged)
	})
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", choice)
	must(t, err)
	require.NotNil(t, launch.Reviewers)
	require.Equal(t, publisher, launch.Publisher)
	for _, change := range []func(*flow.Selection){
		func(s *flow.Selection) { s.PanelKey = "" },
		func(s *flow.Selection) { s.PanelKey = "stale" },
		func(s *flow.Selection) { s.ReviewedAutomation = false },
		func(s *flow.Selection) { s.Review.Reviewers = active.Panel.Reviewers },
		func(s *flow.Selection) { s.Review.Override = &domain.ReviewerConfig{Harness: domain.ReviewerCodex} },
	} {
		bad := choice
		review := *choice.Review
		bad.Review = &review
		change(&bad)
		_, err = h.Store.ResolveWorkflow(h.ctx, "project", bad)
		require.ErrorIs(t, err, domain.ErrPanelChanged)
	}
	missing := choice
	missing.Publisher = nil
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", missing)
	require.ErrorIs(t, err, domain.ErrPublisherMissing)
	publisher.ID++
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", choice)
	require.ErrorIs(t, err, domain.ErrPublisherChanged)
	publisher = testPublisher
	h.Store.SetWorkflowAgentResolver(func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		a, e := testAgentSettings(ctx, id, r)
		a.AccountID = "different"
		return a, e
	})
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", choice)
	require.ErrorIs(t, err, domain.ErrTaskChanged)
	h.Store.SetWorkflowAgentResolver(testAgentSettings)

	before := calls
	inactive, manual := preview(false)
	require.Empty(t, manual.PanelKey)
	require.Nil(t, manual.Publisher)
	require.NotEmpty(t, inactive.Readers, "keep non-panel readers")
	require.NotEqual(t, choice.ReaderKey, manual.ReaderKey)
	launch, err = h.Store.ResolveWorkflow(h.ctx, "project", manual)
	must(t, err)
	require.Nil(t, launch.Reviewers)
	require.False(t, launch.Publisher.Approved())
	stale := manual
	stale.ReaderKey = choice.ReaderKey
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", stale)
	require.ErrorIs(t, err, domain.ErrTaskChanged)
	manual.Publisher = choice.Publisher
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", manual)
	require.ErrorIs(t, err, domain.ErrPanelChanged)
	require.Equal(t, before, calls, "inactive panel queried the publisher")
}
