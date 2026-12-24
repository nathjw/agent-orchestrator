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

var testPublisher = domain.WorkflowPublisher{ID: 1, Login: "owner"}

type comparisonFixture struct {
	provider               *github.Provider
	changed                atomic.Bool
	missing                atomic.Bool
	posts, queries         atomic.Int32
	nextHead, parentBase   string
	advanced, wrongReceipt atomic.Bool
	wrongAccount           atomic.Bool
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
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: dir, RepoOriginURL: "git@github.com:org/repo.git", RegisteredAt: h.now}))
	commitFile := func(text string) string {
		must(t, os.WriteFile(filepath.Join(dir, "file"), []byte(text+"\n2\n3\n4\n5\n6\n7\n8\n"), 0600))
		git("add", "file")
		git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", text)
		return git("rev-parse", "HEAD")
	}
	original := commitFile("original")
	other := commitFile("other")
	pr.BaseSHA = original
	pr.HeadSHA = commitFile("head")
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.WorkspacePath = dir
		return true, nil
	})
	must(t, err)
	f := &comparisonFixture{parentBase: other}
	originalHead, url := pr.HeadSHA, pr.URL
	if strings.HasPrefix(scenario, "lost response ") || scenario == "accepted before crash" {
		f.nextHead = commitFile("replacement")
	}
	var report, comments atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			if f.wrongAccount.Load() {
				fmt.Fprint(w, `{"id":2,"login":"other"}`)
				return
			}
			fmt.Fprint(w, `{"id":1,"login":"owner"}`)
		case "/repos/org/repo/pulls/1":
			base := original
			if f.missing.Load() {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			} else if f.changed.Load() {
				base = other
			}
			head := originalHead
			if f.advanced.Load() {
				head = f.nextHead
			}
			fmt.Fprintf(w, `{"state":"open","html_url":%q,"head":{"sha":%q},"base":{"sha":%q,"repo":{"full_name":"org/repo"}}}`, url, head, base)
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
			comments.Store(posted.Comments)
			switch scenario {
			case "publication denied":
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			case "publication anchors", "publication invalid":
				c := posted.Comments
				if len(c) != 2 ||
					c[0].Path != "file" || c[0].Line != 1 || c[0].Side != "RIGHT" || c[0].Subject != "" ||
					c[1].Path != "file" || c[1].Line != 0 || c[1].Side != "" || c[1].Subject != "file" || !strings.Contains(c[1].Body, "file:8") {
					t.Errorf("invalid review anchors: %+v", c)
				}
				if scenario == "publication invalid" {
					http.Error(w, "validation failed", http.StatusUnprocessableEntity)
					return
				}
			}
			if scenario == "publication older" || scenario == "retarget during recovery" || strings.HasPrefix(scenario, "lost response") {
				http.Error(w, "lost acknowledgement", http.StatusBadGateway)
				return
			}
			if scenario == "retarget during post" {
				f.changed.Store(true)
			}
			fmt.Fprint(w, `{"id":42}`)
		case "/graphql":
			f.queries.Add(1)
			if scenario == "publication denied" || scenario == "publication invalid" {
				fmt.Fprint(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"nodes":[]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[]}}}}}`)
				return
			}
			if scenario == "publication older" {
				var request struct{ Query string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if !strings.Contains(request.Query, `before:"earlier"`) {
					newer := make([]string, 20)
					for i := range newer {
						newer[i] = fmt.Sprintf(`{"id":"PRR_%d","url":"%s#pullrequestreview-%d","body":%q,"author":{"login":"other"},"commit":{"oid":%q}}`, i, url, 43+i, report.Load(), originalHead)
					}
					fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"pageInfo":{"hasPreviousPage":true,"startCursor":"earlier"},"nodes":[%s]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[]}}}}}`, strings.Join(newer, ","))
					return
				}
			}
			var threads []string
			for i, c := range comments.Load().([]github.WorkflowComment) {
				threads = append(threads, fmt.Sprintf(`{"id":"PRRT_%d","path":%q,"line":%d,"isResolved":%t,"comments":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"PRRC_%d","pullRequestReview":{"databaseId":42},"author":{"login":"owner"},"body":%q}]}}`, i, c.Path, c.Line, scenario == "lost response resolved", i, c.Body))
			}
			receiptHead := originalHead
			if f.wrongReceipt.Load() {
				receiptHead = f.nextHead
			}
			fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"pageInfo":{"hasPreviousPage":false},"nodes":[{"id":"PRR_node","state":"COMMENTED","url":"%s#pullrequestreview-42","body":%q,"author":{"login":"owner"},"commit":{"oid":%q}}]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[%s]}}}}}`, url, report.Load(), receiptHead, strings.Join(threads, ","))
		default:
			t.Error(r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	f.provider, err = github.NewProvider(github.ProviderOptions{Token: github.StaticTokenSource("fixture"), RESTBase: srv.URL, GraphQLURL: srv.URL + "/graphql"})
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
	if scenario == "publication older" {
		h.dispatch(a)
		h.now = h.now.Add(lease + time.Second)
		h.dispatch(a)
		target.assertApproval(h, pr.HeadSHA, 1)
		if target.queries.Load() != 2 || len(h.view().Commands) != 0 {
			t.Fatal("expected recovery from second review page")
		}
		return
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
	if scenario == "publication denied" || scenario == "publication invalid" {
		h.now = h.now.Add(lease + time.Second)
		inspected, err := (&Host{Coordinator: h.Coordinator}).inspectReceipt(h.ctx, a, h.view())
		must(t, err)
		failures := h.view().State.Failures
		if inspected || target.queries.Load() != 0 || len(failures) != 1 {
			t.Fatalf("refusal still under inspection: inspected=%v queries=%d failures=%v", inspected, target.queries.Load(), failures)
		}
		for _, msg := range failures {
			if scenario == "publication denied" && !strings.Contains(msg, "403") ||
				scenario == "publication invalid" && (!strings.Contains(msg, "422") || !strings.Contains(msg, "file-level")) {
				t.Fatal("missing provider refusal details", msg)
			}
		}
	}
	if !ok || len(runs) != 1 || target.posts.Load() != wantPosts || len(h.view().Commands) != 0 {
		t.Fatalf("dispatched %v, passes %d, posts %d, commands %d", ok, len(runs), target.posts.Load(), len(h.view().Commands))
	}
	if scenario == "publication anchors" {
		if runs[0].Status != domain.ReviewRunComplete || runs[0].Verdict != domain.VerdictChangesRequested || runs[0].GithubReviewID != "42" {
			t.Fatal("missing changes-requested publication", runs[0])
		}
	} else if scenario == "unchanged comparison" || scenario == "preflight" {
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
	if target.changed.Load() {
		pr.BaseSHA = target.parentBase
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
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
		pub := publicationTarget{target.provider, testPublisher, a}
		a.Panel.Comparison, a.Panel.Publish, a.Panel.Lookup = pub.comparison, pub.Publish, pub.Lookup
	}
	host := &Host{Coordinator: h.Coordinator}
	disabled := scenario == "lost response disabled"
	if disabled {
		_, err := h.Store.SetSessionAutoReview(h.ctx, h.id.Root, false, h.now)
		must(t, err)
		h.restart()
		a = bindPanel(h, nil)
		host = &Host{Coordinator: h.Coordinator, Review: a.Review, Auto: a.Auto, GitHub: target.provider}
		owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
		must(t, err)
		owner.Executor, owner.Provisioned = "engine", true
		owner.WorkflowRef, owner.Snapshot = "team.implementation@1", h.launch.Plan.Digest()
		a, err = host.receiver(h.ctx, owner)
		must(t, err)
		if a.Panel == nil || a.Panel.Publish != nil || a.Panel.valid(a.Plan) {
			t.Fatal("disabled panel lost route ownership or can dispatch")
		}
	}
	must(t, a.retireObsolete(h.ctx))
	inspect := func() {
		ok, err := host.inspectReceipt(h.ctx, a, h.view())
		must(t, err)
		if !ok {
			t.Fatal("missing publication inspection")
		}
	}
	if disabled {
		target.wrongAccount.Store(true)
		queries := target.queries.Load()
		inspect()
		if target.queries.Load() != queries || len(h.view().Commands) != 1 {
			t.Fatal("looked up or settled a receipt under a different account")
		}
		target.wrongAccount.Store(false)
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
	if disabled {
		runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
		must(t, err)
		if len(runs) != 1 || runs[0].Status != domain.ReviewRunFailed || len(h.view().Commands) != 0 || target.posts.Load() != 1 || target.queries.Load() <= queries {
			t.Fatal("receipt lookup failed or disabled panel restarted")
		}
		return
	}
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
