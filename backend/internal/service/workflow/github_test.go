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
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type comparisonFixture struct {
	provider               *github.Provider
	changed                atomic.Bool
	missing                atomic.Bool
	posts, queries         atomic.Int32
	nextHead               string
	advanced, wrongReceipt atomic.Bool
}

func newComparisonFixture(h *harness, pr *domain.PullRequest, scenario string) *comparisonFixture {
	t := h.T
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		must(t, err)
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	commitFile := func(text string) string {
		must(t, os.WriteFile(filepath.Join(dir, "file"), []byte(text), 0600))
		git("add", "file")
		git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", text)
		return git("rev-parse", "HEAD")
	}
	original, other := commitFile("original"), commitFile("other")
	pr.HeadSHA = commitFile("head")
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.WorkspacePath = dir
		return true, nil
	})
	must(t, err)
	f := &comparisonFixture{}
	originalHead, url := pr.HeadSHA, pr.URL
	if strings.HasPrefix(scenario, "lost response ") || scenario == "accepted before crash" {
		f.nextHead = commitFile("replacement")
	}
	var report, comment atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			fmt.Fprint(w, `{"login":"owner"}`)
		case "/repos/org/repo/pulls/1":
			base := original
			if f.missing.Load() {
				base = strings.Repeat("f", 40)
			} else if f.changed.Load() {
				base = other
			}
			head := originalHead
			if f.advanced.Load() {
				head = f.nextHead
			}
			fmt.Fprintf(w, `{"state":"open","html_url":%q,"head":{"sha":%q},"base":{"sha":%q}}`, url, head, base)
		case "/repos/org/repo/pulls/1/reviews":
			f.posts.Add(1)
			var posted struct {
				Body     string
				Comments []github.WorkflowComment
			}
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
			report.Store(posted.Body)
			if scenario == "lost response resolved" {
				if len(posted.Comments) != 1 {
					t.Error("missing required comment")
					return
				}
				comment.Store(posted.Comments[0].Body)
			}
			if scenario == "retarget during recovery" || strings.HasPrefix(scenario, "lost response") {
				http.Error(w, "lost acknowledgement", http.StatusBadGateway)
				return
			}
			if scenario == "retarget during post" {
				f.changed.Store(true)
			}
			fmt.Fprint(w, `{"id":42}`)
		case "/graphql":
			f.queries.Add(1)
			threads := "[]"
			if scenario == "lost response resolved" {
				threads = fmt.Sprintf(`[{"id":"PRRT_a","path":"main.go","line":7,"isResolved":true,"comments":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"PRRC_a","pullRequestReview":{"databaseId":42},"author":{"login":"owner"},"body":%q}]}}]`, comment.Load())
			}
			receiptHead := originalHead
			if f.wrongReceipt.Load() {
				receiptHead = f.nextHead
			}
			fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"nodes":[{"id":"PRR_node","state":"COMMENTED","url":"%s#pullrequestreview-42","body":%q,"author":{"login":"owner"},"commit":{"oid":%q}}]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":%s}}}}}`, url, report.Load(), receiptHead, threads)
		default:
			t.Error(r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	f.provider, err = github.NewProvider(github.ProviderOptions{RESTBase: srv.URL, GraphQLURL: srv.URL + "/graphql"})
	must(t, err)
	return f
}

func (target *comparisonFixture) checkSubmission(h *harness, a *Implementation, pr domain.PullRequest, scenario string) {
	t := h.T
	wantPosts := int32(1)
	if strings.HasPrefix(scenario, "preflight") {
		target.missing.Store(true)
		h.dispatch(a)
		if target.posts.Load() != 0 {
			t.Fatal("posted without local comparison")
		}
		before := h.view().Commands
		if len(before) != 1 || before[0].Status != "pending" {
			t.Fatal("preflight did not release claim")
		}
		if scenario == "preflight exhausted" {
			wantPosts = 0
		} else {
			target.missing.Store(false)
		}
		if scenario == "preflight denied" {
			a.Authorize = func(_ context.Context, c Claim) error {
				if c.Effect.Key != before[0].EffectKey {
					t.Fatal("replaced the unsent submission")
				}
				return ErrStale
			}
			ok, err := h.DispatchOne(h.ctx, h.id, a)
			must(t, err)
			if !ok || len(h.view().Commands) != 0 || len(h.view().State.Failures) != 1 || target.posts.Load() != 0 {
				t.Fatal("retried past refusal or skipped authorization")
			}
			return
		}
		h.now = h.now.Add(lease + time.Second)
	}
	if scenario == "reader exhausted" {
		wantPosts = 0
	}
	if scenario == "retarget" {
		target.changed.Store(true)
		wantPosts = 0
	}
	if scenario == "lost response" {
		h.dispatch(a)
		h.now = h.now.Add(lease + time.Second)
		target.missing.Store(true)
		h.dispatch(a)
		target.missing.Store(false)
		cmds := h.view().Commands
		if len(cmds) != 1 || cmds[0].Status != "inspection" {
			t.Fatal("ambiguous write became eligible for replay")
		}
		must(t, h.Reconcile(h.ctx, h.id, cmds[0].EffectKey, a))
		target.assertApproval(h, pr.HeadSHA, 1)
		return
	}
	if scenario == "retarget during recovery" {
		h.dispatch(a)
		h.now = h.now.Add(lease + time.Second)
		target.changed.Store(true)
	}
	ok, err := h.DispatchOne(h.ctx, h.id, a)
	must(t, err)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if !ok || len(runs) != 1 || target.posts.Load() != wantPosts || len(h.view().Commands) != 0 {
		t.Fatalf("dispatched %v, passes %d, posts %d, commands %d", ok, len(runs), target.posts.Load(), len(h.view().Commands))
	}
	if scenario == "unchanged comparison" || scenario == "preflight" {
		if runs[0].Status != domain.ReviewRunComplete || runs[0].Verdict != domain.VerdictApproved || runs[0].GithubReviewID != "42" {
			t.Fatal("unchanged comparison did not complete", runs[0])
		}
	} else if runs[0].Status != domain.ReviewRunFailed || runs[0].Verdict != domain.VerdictNone || runs[0].GithubReviewID != "" {
		t.Fatal("failed panel left a reservation", runs[0].Status)
	}
}

func (target *comparisonFixture) assertApproval(h *harness, head string, count int) {
	h.Helper()
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(h.T, err)
	if len(runs) != count || target.posts.Load() != 1 || !slices.ContainsFunc(runs, func(r domain.ReviewRun) bool {
		return r.TargetSHA == head && r.Status == domain.ReviewRunComplete && r.Verdict == domain.VerdictApproved && r.GithubReviewID == "42"
	}) {
		h.Fatal("expected one publication approving the same head", runs)
	}
}

func (target *comparisonFixture) checkReplacement(h *harness, a *Implementation, pr domain.PullRequest) {
	t := h.T
	target.missing.Store(false)
	next, err := a.Candidates(h.ctx, h.view(), "replacement")
	must(t, err)
	h.observe(next)
	for range len(a.Panel.Roles) + 2 {
		ok, err := h.DispatchOne(h.ctx, h.id, a)
		must(t, err)
		if !ok {
			t.Fatal("missing replacement command", h.view().State.Failures)
		}
	}
	target.assertApproval(h, pr.HeadSHA, 2)
	h.observe(fact("readyForHuman", "ReadyProof", 1))
	must(t, h.Sweep(h.ctx, nil))
	v := h.view()
	if len(v.Signals) != 1 || !v.Signals[0].Offered || len(v.State.Failures) != 0 {
		t.Fatal("replacement did not release lane", v.State.Failures)
	}
	h.deliver(v.Signals[0].SignalKey)
}

func (target *comparisonFixture) checkSupersededReceipt(h *harness, a *Implementation, pr *domain.PullRequest, scenario string) {
	t := h.T
	observed := scenario != "lost response before observation"
	committed := scenario == "accepted before crash"
	if committed {
		claim := h.claim("ao.submitReview")
		res := a.Execute(h.ctx, claim)
		if res.Unknown || res.Failure != "" || res.Value.(flow.Ref).ID != "42" {
			t.Fatal("review acceptance failed", res)
		}
		// Simulate shutdown before Coordinator.finish records the receipt.
	} else {
		h.dispatch(a)
	}
	if target.posts.Load() != 1 {
		t.Fatal("missing first publication")
	}
	h.now = h.now.Add(lease + time.Second)
	pr.HeadSHA = target.nextHead
	target.advanced.Store(true)
	must(t, h.Store.WriteSCMObservation(h.ctx, *pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	// The PR observation may have reached the interpreter already, or
	// the host may see the new head while inspecting the old command first.
	if observed {
		h.observe(Observation{Source: "replace", Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, pr.URL, pr.HeadSHA)}})
	}
	if committed {
		h.restart()
		a = bindPanel(h, a.Panel)
		pub := publicationTarget{target.provider, "owner", a}
		a.Panel.Materials, a.Panel.Publisher = pub.materials, pub
	}
	host := &Host{Coordinator: h.Coordinator}
	must(t, a.retireObsolete(h.ctx))
	inspect := func() {
		ok, err := host.inspectReceipt(h.ctx, a, h.view())
		must(t, err)
		if !ok {
			t.Fatal("missing publication inspection")
		}
	}
	if !committed {
		target.wrongReceipt.Store(true)
		inspect()
		if cmds := h.view().Commands; len(cmds) != 1 || cmds[0].Status != "inspection" || cmds[0].Superseded != observed {
			t.Fatal("wrong-head receipt settled old publication")
		}
		target.wrongReceipt.Store(false)
	}
	queries := target.queries.Load()
	inspect()
	if committed && target.queries.Load() != queries {
		t.Fatal("durable receipt triggered provider lookup")
	}
	if len(h.view().Commands) != 0 || len(h.view().State.Failures) != 0 || target.posts.Load() != 1 {
		t.Fatal("original receipt stuck or reposted", target.posts.Load())
	}
	next, err := a.Candidates(h.ctx, h.view(), "replacement")
	must(t, err)
	h.observe(next)
	h.dispatch(a)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if len(runs) != 2 || len(h.view().Commands) != len(a.Panel.Roles) || target.posts.Load() != 1 {
		t.Fatal("new head failed to start")
	}
	for range a.Panel.Roles {
		h.dispatch(a)
	}
	if cmds := h.view().Commands; len(cmds) != 1 || target.posts.Load() != 1 {
		t.Fatal("expected the new readers to finish without replaying publication")
	}
	for _, r := range runs {
		if committed && r.TargetSHA != pr.HeadSHA {
			if r.Status != domain.ReviewRunComplete || r.Verdict != domain.VerdictApproved || r.GithubReviewID != "42" {
				t.Fatal("lost committed verdict", r)
			}
			continue
		}
		want := domain.ReviewRunFailed
		if r.TargetSHA == pr.HeadSHA {
			want = domain.ReviewRunRunning
		}
		if r.Status != want || r.Verdict != domain.VerdictNone || r.GithubReviewID != "" {
			t.Fatal("receipt affected review approval", r)
		}
	}
}
