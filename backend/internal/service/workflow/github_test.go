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
)

type comparisonFixture struct {
	provider *github.Provider
	changed  atomic.Bool
	missing  atomic.Bool
	posts    atomic.Int32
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
	var report atomic.Value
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
			fmt.Fprintf(w, `{"state":"open","html_url":%q,"head":{"sha":%q},"base":{"sha":%q}}`, pr.URL, pr.HeadSHA, base)
		case "/repos/org/repo/pulls/1/reviews":
			f.posts.Add(1)
			var posted struct{ Body string }
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
			report.Store(posted.Body)
			if scenario == "retarget during recovery" || scenario == "lost response" {
				http.Error(w, "lost acknowledgement", http.StatusBadGateway)
				return
			}
			if scenario == "retarget during post" {
				f.changed.Store(true)
			}
			fmt.Fprint(w, `{"id":42}`)
		case "/graphql":
			fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"nodes":[{"id":"PRR_node","state":"COMMENTED","url":"%s#pullrequestreview-42","body":%q,"author":{"login":"owner"},"commit":{"oid":%q}}]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[]}}}}}`, pr.URL, report.Load(), pr.HeadSHA)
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
		target.missing.Store(false)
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
		t.Fatal("retargeted pass was not invalidated", runs[0])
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
