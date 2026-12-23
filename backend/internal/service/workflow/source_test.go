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
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sourceWorkspace struct {
	root       string
	base, head map[string]string
	provider   *github.Provider
	moved      atomic.Bool
	conflict   atomic.Bool
}

func sourceGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	require.NoError(t, err, string(b))
	return strings.TrimSpace(string(b))
}

func sourceFixture(h *harness) *sourceWorkspace {
	t := h.T
	project := domain.ProjectRecord{ID: "project", Path: t.TempDir(), Kind: domain.ProjectKindWorkspace, RegisteredAt: h.now}
	w := &sourceWorkspace{root: filepath.Join(t.TempDir(), "task"), base: map[string]string{}, head: map[string]string{}}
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
			for i := range 4 {
				write(fmt.Sprint("part", i), strings.Repeat("a", maxSourceFile))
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
		git("commit", "-qam", "head")
		w.head[name] = git("rev-parse", "HEAD")
		git("worktree", "add", "-q", "--detach", wt, "HEAD")
		must(t, h.Store.UpsertSessionWorktree(h.ctx, domain.SessionWorktreeRecord{SessionID: h.id.Root, RepoName: name, WorktreePath: wt, Branch: "task"}))
	}
	must(t, h.Store.UpsertWorkspaceProject(h.ctx, project, children))
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) { rec.Metadata.WorkspacePath = w.root; return true, nil })
	must(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" {
			fmt.Fprint(rw, `{"login":"owner"}`)
			return
		}
		switch r.URL.Path {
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
	w.provider, err = github.NewProvider(github.ProviderOptions{RESTBase: server.URL, GraphQLURL: server.URL + "/graphql"})
	must(t, err)
	return w
}

func scopedPlan(t *testing.T, scope string) flow.Plan {
	const id = "team.implementation@1"
	src := panelSources(t)
	if scope != "" {
		src[id] += "\nsourceScope:\n" + scope + "\n"
	}
	reg := flow.SimulationRegistry()
	for _, name := range panelPlan(t, reg).PanelRoles() {
		r := reg.Roles[name]
		r.Harness = string(domain.ReviewerClaudeCode)
		reg.Roles[name] = r
	}
	p, err := flow.Compile(id, src, reg)
	must(t, err)
	return p
}

func TestScopedWorkspaceReview(t *testing.T) {
	h := fixture(t, implementation, false)
	w := sourceFixture(h)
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
	probe.repositories = github.NewRepoResolver(w.provider)
	_, err = probe.repository(h.ctx, "", "org/alpha")
	require.ErrorContains(t, err, "does not match")
	w.conflict.Store(false)
	var calls atomic.Int32
	testReaders(t, func(prompt string, data assignment) string {
		calls.Add(1)
		raw, _ := json.Marshal(data)
		role, _, _ := strings.Cut(prompt, "\n")
		for marker, allowed := range map[string]string{"private-alpha": "security-reviewer", "original brief": "context-reviewer", "authorised attachment": "context-reviewer", "approved spec": "spec-reviewer"} {
			assert.Equal(t, allowed == role, strings.Contains(string(raw), marker), "%s received wrong evidence for %s", role, marker)
		}
		assert.Contains(t, string(raw), "+new-alpha")
		assert.Contains(t, string(raw), "-old-alpha")
		assert.Contains(t, string(raw), w.head["alpha"])
		assert.Contains(t, string(raw), w.base["alpha"])
		for _, bad := range []string{"beta", "__root__", "not granted", "untracked", "local edit"} {
			assert.NotContains(t, string(raw), bad)
		}
		if role == "security-reviewer" {
			assert.Equal(t, map[string]string{"file": "new-alpha\n", "policy": "private-alpha"}, data.Source)
			assert.Equal(t, "alpha", data.Evidence.Repository)
			assert.Contains(t, data.Evidence.Omitted["huge"], "byte limit")
		} else {
			assert.Nil(t, data.Evidence)
			assert.Nil(t, data.Source)
		}
		return `{"approved":true,"summary":"checked","requiredChanges":[],"suggestions":[]}`
	})
	a, pr := reserveScopedPanel(h, w)
	// A changed provider head must refuse a reader even before the
	// background SCM observation has caught up.
	w.moved.Store(true)
	for _, e := range h.view().State.Pending {
		err := a.Panel.checkReader(h.ctx, domain.ReviewRun{PRURL: pr.URL, TargetSHA: pr.HeadSHA}, e)
		require.ErrorContains(t, err, "target changed")
	}
	w.moved.Store(false)
	dir := filepath.Join(w.root, "alpha")
	must(t, os.WriteFile(filepath.Join(dir, "policy"), []byte("local edit"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "scratch"), []byte("untracked"), 0600))
	h.restart()
	a = bindScopedPanel(h, w)
	// Remove the checkout altogether. Pending readers must need only pins.
	must(t, os.Rename(dir, dir+"-unavailable"))
	for range 4 {
		h.dispatch(a)
	}
	require.Equal(t, int32(4), calls.Load())
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	w.moved.Store(true)
	claim := h.claim("ao.submitReview")
	out := a.Execute(h.ctx, claim)
	require.Contains(t, out.Failure, "target changed")
}

func bindScopedPanel(h *harness, w *sourceWorkspace) *Implementation {
	h.Helper()
	a := bindPanel(h, nil)
	must(h.T, (&Host{GitHub: w.provider, Review: a.Review}).bindReview(h.ctx, a))
	return a
}

func reserveScopedPanel(h *harness, w *sourceWorkspace) (*Implementation, domain.PullRequest) {
	h.Helper()
	t := h.T
	t.Setenv("AO_WORKFLOW_GITHUB_PRIMARY", "owner")
	p, err := bindTestAgents(scopedPlan(t, "  review: {required: [file, policy], optional: [huge]}"))
	must(t, err)
	h.launch.Plan = p
	spec, file := h.pin("approved spec"), h.pin("authorised attachment")
	h.launch.Inputs = flow.Record{"prompt": "original brief", "files": []any{file.Ref()}, "plan": spec.Ref()}
	h.launch.Pins = []Pin{spec, file}
	h.now = h.now.Add(2 * time.Minute)
	_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/alpha/pull/1", HeadSHA: w.head["alpha"], ReviewObservedAt: h.now, UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	a := bindPanel(h, nil)
	roster, err := a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	for _, id := range []string{"intent", "spec", "security"} {
		roster.Reviewers = append(roster.Reviewers, domain.TaskReviewer{ID: id, Harness: domain.ReviewerClaudeCode})
	}
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, roster)
	must(t, err)
	a = bindScopedPanel(h, w)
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

func TestWorkflowPanelAgentRecovery(t *testing.T) {
	for _, scenario := range []string{"closed", "new-head", "review-off", "ended-pass", "accepted"} {
		t.Run(scenario, func(t *testing.T) {
			h := fixture(t, implementation, false)
			a, pr := reserveScopedPanel(h, sourceFixture(h))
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
				require.Equal(t, "dispatching", before.Phase)
			} else {
				require.Equal(t, "pending", before.Phase)
			}
			h.restart()
			switch scenario {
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
			if scenario == "accepted" {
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

func TestWorkspaceSourceBoundaries(t *testing.T) {
	h := fixture(t, implementation, false)
	w := sourceFixture(h)
	a := bindPanel(h, nil)
	_, err := a.designSource(h.ctx)
	require.ErrorContains(t, err, "sourceScope.design.repository")
	_, err = a.repository(h.ctx, "alpha", "org/beta")
	require.ErrorContains(t, err, "does not match")
	_, err = a.repository(h.ctx, "", "org/missing")
	require.ErrorContains(t, err, "does not match")
	dir := filepath.Join(w.root, "alpha")
	must(t, os.WriteFile(filepath.Join(dir, "file"), []byte("local edit"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "untracked"), []byte("private"), 0600))
	a.Plan = scopedPlan(t, "  design: {repository: alpha, required: [file], optional: [part0, part1, part2, part3, untracked]}")
	pin, err := a.designSource(h.ctx)
	must(t, err)
	var data sourceBundle
	must(t, json.Unmarshal(pin.Content, &data))
	require.Equal(t, w.head["alpha"], data.Commit)
	require.Equal(t, "new-alpha\n", data.Files["file"])
	require.Len(t, data.Files, 4)
	require.Contains(t, data.Omitted["part3"], "budget")
	require.Contains(t, data.Omitted["untracked"], "missing")
	repo, err := a.repository(h.ctx, "alpha", "org/alpha")
	must(t, err)
	for _, name := range []string{"../beta/file", "/etc/passwd", ".git/config", ":(glob)*", "link", "link/secret", "module", "module/file", "untracked", "binary", "huge"} {
		_, err = a.selectSource(h.ctx, repo, flow.SourceSelection{Required: []string{name}}, "key", w.head["alpha"], "", Pin{})
		require.ErrorContains(t, err, "required source", name)
	}
	root, err := a.repository(h.ctx, "__root__", "")
	must(t, err)
	_, err = root.file(h.ctx, w.head["__root__"], "alpha/file")
	require.ErrorContains(t, err, "boundary")
	pub := publicationTarget{w.provider, "owner", a}
	_, _, _, err = pub.comparison(h.ctx, "missing", ports.SCMPRRef{Repo: ports.SCMRepo{Repo: "org/alpha"}, ReviewTargetSHA: w.head["beta"]}, w.base["alpha"])
	require.ErrorContains(t, err, "requires local commits")
	a.Plan = scopedPlan(t, "  review: {required: [untracked]}")
	_, err = pub.materials(h.ctx, "missing", flow.Check{PRURL: "https://github.com/org/alpha/pull/1", HeadSHA: w.head["alpha"]})
	require.ErrorContains(t, err, "required source")
	must(t, h.Store.UpsertSessionWorktree(h.ctx, domain.SessionWorktreeRecord{SessionID: h.id.Root, RepoName: "alpha", WorktreePath: filepath.Join(w.root, "beta")}))
	_, err = a.repository(h.ctx, "", "org/alpha")
	require.ErrorContains(t, err, "mismatched")
	must(t, h.Store.DeleteSessionWorktrees(h.ctx, h.id.Root))
	_, err = a.repository(h.ctx, "", "org/alpha")
	require.ErrorContains(t, err, "missing session worktree")
	project, _, err := h.Store.GetProject(h.ctx, "project")
	must(t, err)
	_, err = h.Store.AddWorkspaceRepo(h.ctx, project.Path, domain.WorkspaceRepoRecord{ProjectID: "project", Name: "duplicate", RelativePath: "duplicate", RepoOriginURL: "https://github.com/ORG/alpha", RegisteredAt: h.now})
	must(t, err)
	_, err = a.repository(h.ctx, "", "org/alpha")
	require.ErrorContains(t, err, "ambiguous")
}

func TestConcurrentWorkspaceComparisons(t *testing.T) {
	h := fixture(t, implementation, false)
	w := sourceFixture(h)
	pub := publicationTarget{w.provider, "owner", bindPanel(h, nil)}
	type result struct {
		m    Materials
		name string
		err  error
	}
	results := make(chan result, 2)
	for _, name := range []string{"alpha", "beta"} {
		go func() {
			m, err := pub.materials(h.ctx, name, flow.Check{PRURL: "https://github.com/org/" + name + "/pull/1", HeadSHA: w.head[name]})
			results <- result{m, name, err}
		}()
	}
	for range 2 {
		r := <-results
		must(t, r.err)
		require.Contains(t, string(r.m.Diff.Content), "+new-"+r.name)
		var data sourceBundle
		must(t, json.Unmarshal(r.m.Source.Content, &data))
		require.Equal(t, map[string]string{"file": "new-" + r.name + "\n"}, data.Files)
		require.Equal(t, r.m.Diff.Ref().ID, data.Diff)
		require.Equal(t, w.head[r.name], data.Commit)
	}
}

func TestWorkspaceDesignPinsAcrossRestart(t *testing.T) {
	h := fixture(t, design, false)
	w := sourceFixture(h)
	sources := map[string]string{implementation: flow.Implementation}
	for _, d := range flow.ExampleDefinitions() {
		sources[d.Ref] = d.Source
	}
	sources[design] += "\nsourceScope:\n  design: {repository: alpha, required: [file, policy]}\n"
	p, err := flow.Compile(design, sources, flow.SimulationRegistry())
	must(t, err)
	h.launch.Plan = p
	h.launch.Context = flow.Record{"assign": true}
	a := bindPanel(h, nil)
	must(t, a.bindDesignSource(h.ctx, &h.launch))
	h.start()
	impact := h.claim("impact-reader")
	before, err := a.render(h.ctx, impact.Effect, "")
	must(t, err)
	require.Equal(t, w.head["alpha"], before.Evidence.Commit)
	require.Equal(t, map[string]string{"file": "new-alpha\n", "policy": "private-alpha"}, before.Source)
	h.write(impact, "impact")
	dir := filepath.Join(w.root, "alpha")
	sourceGit(t, dir, "checkout", "-q", w.base["alpha"])
	must(t, os.WriteFile(filepath.Join(dir, "policy"), []byte("local edit"), 0600))
	h.restart()
	a = bindPanel(h, nil)
	tests := h.claim("test-reader")
	after, err := a.render(h.ctx, tests.Effect, "")
	must(t, err)
	require.Equal(t, before, after)
	h.write(tests, "tests")
	writer := h.claim("specification-writer")
	data, err := a.render(h.ctx, writer.Effect, "")
	must(t, err)
	require.Nil(t, data.Source)
	require.Nil(t, data.Evidence)
	next := Launch{Run: h.id, Plan: p, Epoch: 2, Context: flow.Record{"assign": false}}
	must(t, a.bindDesignSource(h.ctx, &next))
	require.Equal(t, h.launch.Context["source"], next.Context["source"])
	require.Empty(t, next.Pins)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}
