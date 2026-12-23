package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
)

type publication struct {
	writes, lookups int
	saved           PanelSubmission
	receipt         PublicationReceipt
}

func (p *publication) Publish(_ context.Context, run domain.ReviewRun, r PanelSubmission, recheck func() error) (PublicationReceipt, error) {
	if err := recheck(); err != nil {
		return PublicationReceipt{}, err
	}
	p.writes++
	p.saved = r
	p.receipt = PublicationReceipt{ID: "42", Summary: domain.PullRequestReview{ID: "graph-id", URL: run.PRURL + "#pullrequestreview-42", Author: "owner", State: domain.ReviewNone, Body: r.Body, AutoInjectReview: true, TargetSHA: run.TargetSHA}}
	for i, c := range r.Required {
		line := c.Line
		if i == 2 {
			line = 0
		} // provider cannot anchor this line, use file scope
		p.receipt.Comments = append(p.receipt.Comments, domain.PullRequestComment{ID: fmt.Sprint(i + 1), ThreadID: fmt.Sprint("thread-", i), ReviewID: "42", Author: "owner", File: c.File, Line: line, Body: c.Body, AutoInjectReview: true})
	}
	return PublicationReceipt{}, errors.New("provider response lost")
}
func (p *publication) Lookup(_ context.Context, _ domain.ReviewRun, r PanelSubmission) (PublicationReceipt, error) {
	p.lookups++
	if !reflect.DeepEqual(p.saved, r) {
		return PublicationReceipt{}, ErrStale
	}
	return p.receipt, nil
}

func bindPanel(h *harness, p *Panel) *Implementation {
	return bindPanelStore(h, p, h.Store, nil)
}

func bindPanelStore(h *harness, p *Panel, runs core.Store, check func(context.Context, domain.PullRequest) error) *Implementation {
	if check == nil {
		check = func(context.Context, domain.PullRequest) error { return nil }
	}
	db := h.Store
	clock := func() time.Time { return h.now }
	engine := core.New(core.Deps{Store: runs, Sessions: db, Projects: db, PRs: db, Clock: clock, FeedbackCheck: check})
	service := reviews.New(engine, db, reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string) error {
		if id != "42" || run.TargetSHA != "A" {
			return ErrStale
		}
		return nil
	}))
	return &Implementation{Coordinator: h.Coordinator, Run: h.id, Plan: h.launch.Plan, Panel: p, Review: service, Auto: autoreview.New(db, service, autoreview.Config{Clock: clock}), Authorize: func(context.Context, Claim) error { return nil }}
}

func (h *harness) dispatch(a *Implementation) {
	h.Helper()
	ok, err := h.DispatchOne(h.ctx, h.id, a)
	must(h.T, err)
	if !ok || len(h.view().State.Failures) > 0 {
		h.Fatalf("dispatched=%v failures=%v", ok, h.view().State.Failures)
	}
}

type concurrentManualReview struct{ *store.Store }

func (concurrentManualReview) ListReviewRunsBySession(_ context.Context, id domain.SessionID) ([]domain.ReviewRun, error) {
	return []domain.ReviewRun{{ID: "manual", SessionID: id, PRURL: "https://github.com/org/repo/pull/2", Status: domain.ReviewRunRunning}}, nil
}

func TestImplementationPanel(t *testing.T) {
	for _, scenario := range []string{
		"clean", "objections", "performance", "performance altered", "performance stale", "performance overflow",
		"performance end rejected", "performance end insufficient", "performance end exhausted",
		"replaced", "retired before reservation", "retired after reservation", "unchanged comparison",
		"policy before reservation", "policy after reservation",
		"publication denied", "publication anchors", "publication invalid", "publication older",
		"preflight", "preflight denied", "preflight exhausted", "reader exhausted", "mixed reader failures",
		"lost response", "lost response replaced", "lost response before observation", "lost response resolved", "accepted before crash",
		"retarget", "retarget during post", "retarget during recovery",
		"wrong attempt", "roster changed", "slow reader", "unrelated signal", "reader restart", "durable reader restart",
		"feedback blocked", "read error", "paused gate", "manual review", "uncertain insert",
		"draft", "partial", "partial before dispatch", "partial at dispatch",
	} {
		t.Run(scenario, func(t *testing.T) {
			performance := strings.HasPrefix(scenario, "performance")
			outcome, terminal := strings.CutPrefix(scenario, "performance end ")
			replaced := scenario == "performance stale" || scenario == "replaced"
			queued := scenario == "retarget" || !terminal && strings.HasSuffix(scenario, " exhausted")
			h := fixture(t, implementation, queued)
			h.now = h.now.Add(2 * time.Minute)
			_, err := h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
			must(t, err)
			pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/repo/pull/1", HeadSHA: "A", ReviewObservedAt: h.now, UpdatedAt: h.now}
			var target *comparisonFixture
			if queued || scenario == "accepted before crash" || scenario == "unchanged comparison" ||
				strings.HasPrefix(scenario, "publication ") || strings.HasPrefix(scenario, "retarget") ||
				strings.HasPrefix(scenario, "lost response") || strings.HasPrefix(scenario, "preflight") {
				target = newComparisonFixture(h, &pr, scenario)
			}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			pub := &publication{}
			diff := h.pin("diff bytes")
			var rejected int
			var a *Implementation
			panel := &Panel{Publisher: pub, Roles: []string{"general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer"},
				Materials: func(context.Context, string, flow.Check) (Materials, error) {
					content, err := json.Marshal(sourceBundle{sourceEvidence: sourceEvidence{Repository: "repo", Commit: "A", Diff: diff.Ref().ID}, Files: map[string]string{"file": "source-A"}})
					return Materials{URL: pr.URL, SHA: "A", Diff: diff, Source: Pin{internal: true, Session: h.id.Root, Artifact: "source", Version: 1, Content: content}}, err
				},
				Read: func(_ context.Context, pass string, c Claim) (ReaderReceipt, error) {
					e := c.Effect
					if scenario == "reader exhausted" && e.Name == "security-reviewer" && rejected < 2 {
						rejected++
						return ReaderReceipt{}, &readerFailure{submission(h.id, e, a.Plan.Role(e.Name), `{"approved":true}`)}
					}
					var changes, suggestions = []any{}, []any{}
					finding := func(line int) flow.Record {
						return flow.Record{"line": line, "severity": "high", "file": "main.go", "description": e.Name, "recommendation": "fix"}
					}
					if e.Name == "spec-reviewer" {
						inline, outside := finding(1), finding(8)
						inline["file"], outside["file"] = "file", "file"
						switch scenario {
						case "lost response resolved":
							changes = append(changes, inline)
						case "publication anchors", "publication invalid":
							changes = append(changes, inline, outside)
						}
					}
					if scenario == "objections" {
						switch e.Name {
						case "general-reviewer":
							suggestions = append(suggestions, finding(1))
						case "spec-reviewer":
							changes = append(changes, finding(2), finding(3))
						case "security-reviewer":
							changes = append(changes, finding(4))
						}
					}
					if scenario == "slow reader" && e.Name == "spec-reviewer" {
						h.now = h.now.Add(45 * time.Second)
						must(t, h.Sweep(h.ctx, a))
					}
					if scenario == "wrong attempt" {
						e.Attempt++
					}
					summary := e.Name
					if scenario == "performance overflow" && e.Name == "performance-reviewer" {
						summary = strings.Repeat("x", 140<<10)
					}
					return ReaderReceipt{e.Key, pass, e.Name, e.Attempt, flow.Record{"approved": len(changes) == 0, "requiredChanges": changes, "suggestions": suggestions, "summary": summary}}, nil
				}}
			var recovered ReaderReceipt
			panel.LookupReader = func(_ context.Context, pass string, e flow.Effect) (ReaderReceipt, error) {
				if pass != recovered.Pass || e.Key != recovered.Key {
					t.Fatal("unrelated lookup")
				}
				return recovered, nil
			}
			started, release := make(chan struct{}), make(chan struct{})
			if scenario == "unrelated signal" {
				testReaders(t, func(string, assignment) string {
					close(started)
					<-release
					return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
				})
				t.Setenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE", "")
				t.Setenv("AO_WORKFLOW_CLAUDE_CODE_PORT", os.Getenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT"))
			}
			reg := flow.SimulationRegistry()
			if queued {
				reg.RequiredSignal, reg.RequiredType = "ready", "ReadyProof"
			}
			for _, role := range panel.Roles {
				v := reg.Roles[role]
				v.Harness = string(domain.ReviewerClaudeCode)
				if scenario == "unrelated signal" {
					v.Profile = flow.Identity(v.Harness, os.Getenv("AO_WORKFLOW_CLAUDE_CODE_PORT"))
				}
				if scenario == "durable reader restart" {
					v.Profile = "test-profile"
				}
				reg.Roles[role] = v
			}
			h.launch.Plan = panelPlan(t, reg)
			if performance {
				src := performancePanel(t)
				if terminal {
					const id = "team.review-panel@1"
					src[id] = strings.Replace(src[id], "end: {report: $combined}", "end: "+outcome, 1)
				}
				if scenario == "performance overflow" {
					const caller = "team.implementation@1"
					src[caller] = strings.Replace(src[caller], "      - action: ao.submitReview", `      - id: oversized
        transform: {a: $panel.report, b: $panel.report}
      - action: ao.submitReview`, 1)
				}
				if scenario == "performance altered" {
					const id = "team.review-panel@1"
					src[id] = strings.Replace(src[id], `{all: "$reviews[].approved"}`, "false", 1)
				}
				h.launch.Plan, err = flow.Compile("team.implementation@1", src, reg)
				must(t, err)
				panel.Roles = h.launch.Plan.PanelRoles()
			}
			spec := h.pin("specification")
			h.launch.Pins = []Pin{spec}
			h.launch.Inputs["plan"] = spec.Ref()
			blocked := scenario == "feedback blocked"
			a = bindPanelStore(h, panel, h.Store, func(context.Context, domain.PullRequest) error {
				if blocked {
					return fmt.Errorf("open thread: %w", core.ErrFeedbackOutstanding)
				}
				return nil
			})
			if target != nil {
				reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string) error {
					if run.TargetSHA != pr.HeadSHA || id != "42" {
						return ErrStale
					}
					return nil
				})(a.Review)
				provider := publicationTarget{target.provider, "owner", a}
				panel.Materials, panel.Publisher = provider.materials, provider
			}
			panel.Roster, err = a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
			must(t, err)
			for _, id := range []string{"intent", "spec", "security"} {
				panel.Roster.Reviewers = append(panel.Roster.Reviewers, domain.TaskReviewer{ID: id, Harness: domain.ReviewerClaudeCode})
			}
			if performance {
				if panel.valid(a.Plan) {
					t.Fatal("accepted missing reviewer")
				}
				panel.Roster.Reviewers = append(panel.Roster.Reviewers, domain.TaskReviewer{ID: "performance", Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "wrong"}})
				if panel.valid(a.Plan) {
					t.Fatal("unapproved reviewer")
				}
				panel.Roster.Reviewers[4].AgentConfig.Model = "performance-model"
			}
			_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, panel.Roster)
			must(t, err)
			snap, err := a.Auto.Collect(h.ctx, h.id.Root)
			must(t, err)
			facts := snap.ReviewEvidence(nil, true)
			if len(facts) != 1 {
				t.Fatalf("selection %+v", snap.Decision)
			}
			h.launch.Baseline = Observation{Subjects: facts[0].Subjects, Facts: facts}
			if scenario == "partial" || scenario == "draft" {
				pr.Draft = scenario == "draft"
				pr.ReviewPartial = scenario == "partial"
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
				h.launch.Baseline = Observation{}
			}
			h.start()
			if scenario == "partial before dispatch" {
				pr.ReviewPartial = true
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteMerge))
			}
			if scenario == "partial at dispatch" {
				calls := 0
				a.Authorize = func(context.Context, Claim) error {
					calls++
					if calls == 2 {
						pr.ReviewPartial = true
						must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
					}
					return nil
				}
				h.dispatch(a)
			}
			if pr.Draft || pr.ReviewPartial {
				o, err := a.Candidates(h.ctx, h.view(), "ineligible")
				must(t, err)
				h.observe(o)
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				if len(h.view().Commands) != 0 || len(runs) != 0 {
					t.Fatal("ineligible callable held review")
				}
				pr.Draft, pr.ReviewPartial = false, false
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
				o, err = a.Candidates(h.ctx, h.view(), "eligible")
				must(t, err)
				h.observe(o)
			}
			switch scenario {
			case "paused gate":
				a.Review.DispatchGate = &dispatch.Gate{}
				if !a.Review.DispatchGate.Pause() {
					t.Fatal("gate unavailable")
				}
			case "manual review":
				a = bindPanelStore(h, panel, concurrentManualReview{h.Store}, nil)
			case "uncertain insert":
				a = bindPanelStore(h, panel, uncertainReviewInsert{h.Store, core.ErrFeedbackOutstanding}, nil)
				h.dispatch(a)
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				if len(runs) != 1 || len(h.view().Commands) != 1 || h.view().Commands[0].Status != "claimed" {
					t.Fatal("lost reservation acknowledgement allowed retry", len(runs), h.view().Commands, h.view().State.Replies)
				}
				h.now = h.now.Add(lease + time.Second)
			case "read error":
				a.Auto = autoreview.New(failedReviewRead{h.Store}, a.Review, autoreview.Config{Clock: func() time.Time { return h.now }})
			}
			retry := blocked || scenario == "read error" || scenario == "paused gate" || scenario == "manual review"
			if retry {
				h.dispatch(a)
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				if len(runs) != 0 || len(h.view().Commands) != 0 {
					t.Fatal("refused reservation retained a command or pass")
				}
				if scenario == "paused gate" {
					a.Review.DispatchGate.Resume()
				} else {
					a = bindPanel(h, panel)
				}
				must(t, h.Sweep(h.ctx, a))
				if len(h.view().Commands) != 0 {
					t.Fatal("retried before fresh evidence")
				}
				current, err := a.Candidates(h.ctx, h.view(), "reservation available")
				must(t, err)
				h.observe(current)
			}
			h.dispatch(a)
			if retry || scenario == "uncertain insert" || scenario == "draft" || strings.HasPrefix(scenario, "partial") {
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				if len(runs) != 1 || runs[0].TargetSHA != "A" {
					t.Fatal(runs)
				}
			}
			var pending []Claim
			for _, role := range panel.Roles {
				pending = append(pending, h.claim(role))
			}
			if scenario == "unrelated signal" {
				ctx, cancel := context.WithTimeout(h.ctx, 8*time.Second)
				defer cancel()
				defer close(release)
				panel.Read = func(ctx context.Context, pass string, c Claim) (ReaderReceipt, error) {
					out := a.read(ctx, c, pass)
					if out.Failure != "" {
						return ReaderReceipt{}, &readerFailure{out}
					}
					e := c.Effect
					return ReaderReceipt{e.Key, pass, e.Name, e.Attempt, out.Value.(flow.Record)}, nil
				}
				done := make(chan Result, 1)
				go func() { done <- a.Execute(ctx, pending[0]) }()
				select {
				case <-started:
				case out := <-done:
					t.Fatal(out)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				o := Observation{Source: "second-pr"}
				o.add(flow.Opened(flow.Revision(h.view().State.Subjects, "cycle", h.id.ID), "https://github.com/org/repo/pull/2", "B"))
				h.observe(o)
				row, err := h.Store.WorkflowRun(h.ctx, h.id.ID)
				must(t, err)
				if !row.Continuation {
					t.Fatal("expected opened signal continuation")
				}
				select {
				case out := <-done:
					t.Fatal("unrelated signal cancelled reader", out)
				case <-time.After(1500 * time.Millisecond):
				}
				must(t, h.tick(h.ctx, h.id))
				release <- struct{}{}
				out := <-done
				if out.Unknown || out.Failure != "" {
					t.Fatal(out)
				}
				must(t, h.finish(h.ctx, pending[0], out))
				return
			}
			if scenario == "mixed reader failures" {
				checkMixedReaderFailures(h, a, pending)
				return
			}
			reviewPass := func() string {
				t.Helper()
				for _, reply := range h.view().State.Replies {
					if ref, ok := reply.Result.(flow.Ref); ok && ref.Kind == "ReviewPass" {
						return ref.ID
					}
				}
				t.Fatal("missing review pass")
				return ""
			}
			retireAtReservation := scenario == "retired before reservation" || scenario == "retired after reservation"
			refreshPolicy := scenario == "policy before reservation" || scenario == "policy after reservation"
			reserved := scenario == "retired after reservation" || scenario == "policy after reservation"
			order := []int{3, 1, 0, 2}
			if performance {
				order = []int{3, 1, 0, 2, 4}
			}
			for i, k := range order {
				if pub.writes != 0 {
					t.Fatal("partial publication")
				}
				if i == len(order)-1 && (replaced || retireAtReservation || refreshPolicy) {
					claim := pending[k]
					var pass string
					if retireAtReservation || refreshPolicy {
						pass = reviewPass()
						_, err := a.check(h.ctx, claim)
						must(t, err)
						if reserved {
							must(t, a.reserveCheckedReader(h.ctx, claim, pass))
						}
					}
					if refreshPolicy {
						h.observe(Observation{Source: "policy", NextPolicy: claim.Policy + 1})
					} else {
						pr.HeadSHA = "B"
						must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
						h.observe(Observation{Source: "replace", Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, pr.URL, "B")}})
					}
					if retireAtReservation || refreshPolicy {
						err := a.reserveCheckedReader(h.ctx, claim, pass)
						if err == nil {
							t.Fatal("reserved stale reader")
						}
						out := readerReservationFailure(err)
						must(t, h.finish(h.ctx, claim, out))
						if retireAtReservation && !reserved {
							if out.Unknown || len(h.view().Commands) != 0 {
								t.Fatal("unsent reader left unresolved", out)
							}
							continue
						}
						next, ok, err := h.Coordinator.claim(h.ctx, h.id, a)
						must(t, err)
						if !ok || next.Effect.Key != claim.Effect.Key || next.Generation != claim.Generation+1 {
							t.Fatal("expected the same reader on the next claim")
						}
						if refreshPolicy && next.Policy != claim.Policy+1 {
							t.Fatal("reader did not pick up the updated policy")
						}
						if reserved {
							if !out.Unknown || !next.Reconcile {
								t.Fatal("reserved exchange must remain lookup-only", out)
							}
							return
						}
						if out.Unknown || next.Reconcile {
							t.Fatal("unsent reader not readmitted under new policy", out)
						}
						must(t, a.reserveReader(h.ctx, next, pass))
						return
					}
				}
				if (scenario == "reader restart" || scenario == "durable reader restart") && i == 3 {
					claim := pending[k]
					r := a.Execute(h.ctx, claim)
					pass := reviewPass()
					recovered = ReaderReceipt{Key: claim.Effect.Key, Pass: pass, Role: claim.Effect.Name, Attempt: claim.Effect.Attempt, Report: r.Value.(flow.Record)}
					if scenario == "durable reader restart" {
						must(t, a.reserveReader(h.ctx, claim, pass))
						payload, err := json.Marshal(r.Value)
						must(t, err)
						if out := a.acceptReader(h.ctx, claim.Effect, pass, readerReply{Payload: string(payload)}, readerUsage{}); out.Failure != "" {
							t.Fatal(out)
						}
						if !a.lookupReader(h.ctx, claim.Effect, pass+"other").Unknown {
							t.Fatal("accepted wrong pass")
						}
						panel.LookupReader = func(context.Context, string, flow.Effect) (ReaderReceipt, error) {
							t.Fatal("lost durable result")
							return ReaderReceipt{}, nil
						}
					}
					h.restart()
					h.now = h.now.Add(lease + time.Second)
					a = bindPanel(h, panel)
					panel.Read = func(context.Context, string, Claim) (ReaderReceipt, error) {
						t.Fatal("reader replayed")
						return ReaderReceipt{}, nil
					}
					h.dispatch(a)
					continue
				}
				must(t, h.perform(h.ctx, pending[k], a))
			}
			if terminal || scenario == "performance overflow" {
				h.restart()
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				state := h.view().State
				for _, reason := range state.Failures {
					if terminal && reason != outcome {
						t.Fatalf("expected %s, got %s", outcome, reason)
					}
				}
				if len(state.Failures) != 1 || len(runs) != 1 || runs[0].Status != domain.ReviewRunFailed || pub.writes != 0 || len(state.Pending) != 0 {
					t.Fatalf("failures %v, passes %+v, writes %d", state.Failures, runs, pub.writes)
				}
				_, err = h.Replay(h.ctx, h.id)
				must(t, err)
				return
			}
			if replaced || retireAtReservation {
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				must(t, a.Review.RetireWorkflowPass(h.ctx, h.id.Root, runs[0].ID))
				next, err := a.Auto.Collect(h.ctx, h.id.Root)
				must(t, err)
				if len(next.Decision.Targets) != 1 || next.Decision.Targets[0].SHA != "B" {
					t.Fatal(next.Decision)
				}
			}
			if replaced || retireAtReservation || scenario == "wrong attempt" {
				if pub.writes != 0 || len(h.view().State.Pending) != 0 {
					t.Fatal("stale report advanced")
				}
				return
			}
			if target != nil {
				if target.nextHead != "" {
					target.checkSupersededReceipt(h, a, &pr, scenario)
					return
				}
				target.checkSubmission(h, a, pr, scenario)
				if scenario == "reader exhausted" && rejected != 2 {
					t.Fatal("expected exactly two rejected submissions", rejected)
				}
				if queued {
					target.checkReplacement(h, a, pr)
				}
				return
			}
			if scenario == "performance altered" {
				ok, err := h.DispatchOne(h.ctx, h.id, a)
				must(t, err)
				if !ok || pub.writes != 0 || len(h.view().State.Failures) == 0 {
					t.Fatal("accepted altered verdict")
				}
				return
			}
			if scenario == "roster changed" {
				panel.Roster.Reviewers[1].AgentConfig.Model = "other"
				ok, err := h.DispatchOne(h.ctx, h.id, a)
				must(t, err)
				if !ok || pub.writes != 0 {
					t.Fatal("unapproved role")
				}
				return
			}
			h.dispatch(a)
			if pub.writes != 1 {
				t.Fatalf("writes %d, pending %v", pub.writes, h.view().State.Pending)
			}
			h.restart()
			h.now = h.now.Add(lease + time.Second)
			a = bindPanel(h, panel)
			h.dispatch(a)
			if pub.writes != 1 || pub.lookups != 1 || len(h.view().Commands) != 0 {
				t.Fatal("uncertain publication replayed or stuck", h.view().State.Failures)
			}
			run, ok, err := h.Store.GetReviewRun(h.ctx, pub.saved.RunID)
			must(t, err)
			if !ok || run.GithubReviewID != "42" || run.Status != domain.ReviewRunComplete {
				t.Fatalf("missing receipt %+v", run)
			}
			if performance {
				var aggregate struct{ Reports []struct{ Summary string } }
				must(t, json.Unmarshal([]byte(run.Body), &aggregate))
				if len(aggregate.Reports) != 5 {
					t.Fatal(aggregate)
				}
				for i, report := range aggregate.Reports {
					if report.Summary != panel.Roles[i] {
						t.Fatal("review order changed", aggregate)
					}
				}
			}
			if (scenario != "objections") != (run.Verdict == domain.VerdictApproved) {
				t.Fatal(run.Verdict)
			}
			if scenario == "objections" {
				var report struct{ RequiredChanges, Suggestions []struct{ Line int } }
				must(t, json.Unmarshal([]byte(run.Body), &report))
				if len(report.RequiredChanges) != 3 || len(report.Suggestions) != 1 || report.RequiredChanges[0].Line != 2 || report.RequiredChanges[1].Line != 3 || report.RequiredChanges[2].Line != 4 {
					t.Fatal(report)
				}
				sink := &feedbackSink{}
				a.Lifecycle = lifecycle.New(h.Store, sink)
				pr.Author = "owner"
				pr.Review = domain.ReviewNone
				if len(pub.receipt.Comments) != 3 || pub.receipt.Comments[2].Line != 0 {
					t.Fatal("missing file-level finding")
				}
				summary := pub.receipt.Summary
				var threads []domain.PullRequestReviewThread
				for _, c := range pub.receipt.Comments {
					threads = append(threads, domain.PullRequestReviewThread{ThreadID: c.ThreadID, Path: c.File, Line: c.Line})
				}
				write := func() {
					pr.ReviewObservedAt = h.now
					must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, []domain.PullRequestReview{summary}, threads, pub.receipt.Comments, ports.ReviewWriteReplace))
				}
				write()
				ready, err := a.Lifecycle.ReviewFeedbackReady(h.ctx, h.id.Root, pr.URL)
				must(t, err)
				if ready {
					t.Fatal("first sighting released feedback")
				}
				h.now = h.now.Add(time.Second)
				write()
				for _, source := range []string{"complete", "repeat"} {
					must(t, a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, nil)))
					must(t, h.Sweep(h.ctx, nil))
					if source == "complete" {
						h.dispatch(a)
					}
				}
				if len(sink.inputs) != 1 || strings.Count(sink.inputs[0], "spec-reviewer") != 2 || !strings.Contains(sink.inputs[0], "security-reviewer") || len(h.view().Commands) != 0 {
					t.Fatal(sink.inputs)
				}
			}
			if run.Body != pub.saved.Body {
				t.Fatal("changed submission")
			}
			if _, err := a.Review.Submit(h.ctx, h.id.Root, run.ID, domain.VerdictApproved, "", "42"); err == nil {
				t.Fatal("bypassed workflow")
			}
		})
	}
}

type leadReceiver struct {
	Sessions
	calls   int
	onInput func()
}

func (l *leadReceiver) SendWorkflowBrief(_ context.Context, _ domain.SessionID, brief, key string) error {
	if brief != "test" || key == "" {
		return ErrStale
	}
	l.calls++
	l.onInput()
	return nil
}

func TestImplementationObserveDuringAssignment(t *testing.T) {
	h := fixture(t, implementation, false)
	h.launch.Context["assign"] = true
	h.start()
	a := bindPanel(h, nil)
	lead := &leadReceiver{}
	a.Sessions = lead
	lead.onInput = func() {
		for _, url := range []string{"https://github.com/a/b/pull/1", "https://github.com/a/c/pull/1"} {
			pr := domain.PullRequest{URL: url, Number: 1, SessionID: h.id.Root, HeadSHA: "A", UpdatedAt: h.now}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
		}
		o, err := a.Claims(h.ctx, h.view().State, "claims")
		must(t, err)
		h.observe(o)
		must(t, h.Sweep(h.ctx, nil))
		if len(h.view().Signals) != 2 || len(h.view().Commands) != 1 {
			t.Fatal("missing in-flight signals")
		}
	}
	h.dispatch(a)
	o, err := a.Claims(h.ctx, h.view().State, "repeat")
	must(t, err)
	h.observe(o)
	if lead.calls != 1 || len(h.view().Signals) != 2 || len(h.view().Commands) != 0 {
		t.Fatal("replayed input")
	}
}

func TestImplementationShadowNoEffects(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	before := h.view()
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	active := flow.Check{State: flow.Ready, Reason: "ready"}
	head := flow.HeadSubject(nil, "pr", "A")
	for range 2 {
		for event, operation := range map[string]string{"ao.ciFailure": "ao.sendCI", "ao.stackConflict": "ao.sendConflict", "ao.feedbackReady": "ao.sendFeedback", "ao.reviewBatch": "ao.requestNativeReview", "ao.mergeEligible": "ao.merge", "ao.queueAttention": "ao.notifySupervisor", "ao.completionCandidate": "ao.requestCompletion", "ao.prOpened": "opened", "ao.readyForHuman": "ready", "ao.allMerged": "merged", "ao.taskCompleted": "settled"} {
			f := flow.Evidence(event, active, "same input", head)
			if !shadow.Compare(f, operation, active) {
				t.Fatal(event, shadow.Evaluate(f, false))
			}
		}
	}
	if !shadow.Compare(flow.Fact{}, "task.lead", flow.Check{State: flow.Ready}) {
		t.Fatal("assignment")
	}
	after := h.view()
	current, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(current, task) {
		t.Fatal("shadow changed journal, command or lifecycle")
	}
}

func TestImplementationVerifiedOffer(t *testing.T) {
	h := fixture(t, implementation, true)
	h.start()
	item, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
	must(t, err)
	sessions := &observedSessions{current: domain.Session{SessionRecord: domain.SessionRecord{ID: h.id.Root, ProjectID: "project"}, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "pr", Number: 1, HeadSHA: "A"}}}}
	a := bindPanel(h, nil)
	a.Merge = &workqueue.TaskMergeService{Runtime: workqueue.SessionRuntime{Store: h.Store, Sessions: sessions}}
	v := h.view()
	o, err := a.Candidates(h.ctx, v, "delivery")
	must(t, err)
	h.observe(o)
	must(t, h.Sweep(h.ctx, nil))
	signals := h.view().Signals
	if len(signals) != 1 || !signals[0].Offered {
		t.Fatal(signals, o.Facts)
	}
	key := signals[0].SignalKey
	sessions.current.PRs[0].HeadSHA = "B"
	if !errors.Is(a.Deliver(h.ctx, item.ID, key), ErrStale) {
		t.Fatal("accepted changed head")
	}
	sessions.current.PRs[0].HeadSHA = "A"
	must(t, a.Deliver(h.ctx, item.ID, key))
	if a.Deliver(h.ctx, item.ID, key) == nil || h.view().State.Outcome != "" {
		t.Fatal("offer repeated or closed task")
	}
}

type observedSessions struct {
	*session.Service
	current domain.Session
}

func (s *observedSessions) Get(context.Context, domain.SessionID) (domain.Session, error) {
	return s.current, nil
}

type completionReceiver struct {
	Sessions
	calls  *int
	engine *taskworkflow.Engine
}

func (r completionReceiver) ApplyTaskCommand(ctx context.Context, req taskworkflow.Request) (domain.TaskWorkflow, error) {
	*r.calls++
	return r.engine.Run(ctx, req)
}

func TestImplementationSettlement(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	var calls int
	a.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	for i, url := range []string{"https://github.com/o/a/pull/1", "https://github.com/o/b/pull/1"} {
		pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: url, HeadSHA: "A", Merged: i == 0, Closed: true, UpdatedAt: h.now}
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
	o, err := a.Candidates(h.ctx, h.view(), "terminal")
	must(t, err)
	h.observe(o)
	o, err = a.Candidates(h.ctx, h.view(), "again")
	must(t, err)
	h.observe(o)
	h.dispatch(a)
	if calls != 1 || len(h.view().Commands) != 0 {
		t.Fatal(calls, h.view().Commands)
	}
	if h.view().State.Outcome != "" {
		t.Fatal("completion request was treated as shutdown")
	}
	o, err = a.Candidates(h.ctx, h.view(), "shutdown")
	must(t, err)
	h.observe(o)
	if h.view().State.Outcome != "success" {
		t.Fatal(o, h.view().State.Failures)
	}
}

type reactionSink struct{ messages int }

func (r *reactionSink) Send(context.Context, domain.SessionID, string) error {
	r.messages++
	return nil
}

func TestImplementationDurableSCM(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	sink := &reactionSink{}
	a.Lifecycle = lifecycle.New(h.Store, sink)
	_, err := h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", AutoInjectCI: true, CI: domain.CIFailing, Review: domain.ReviewNone, Mergeability: domain.MergeConflicting, UpdatedAt: h.now}
	checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
	capture := func(source string) {
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
		must(t, a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, checks)))
		must(t, h.Sweep(h.ctx, nil))
	}
	capture("first")
	if sink.messages != 0 {
		t.Fatal("capturing facts dispatched a message")
	}
	h.dispatch(a)
	h.dispatch(a)
	capture("repeat")
	if len(h.view().Commands) != 0 || sink.messages != 2 {
		t.Fatal("duplicate delivery")
	}
	checks[0].URL = "run/2"
	capture("rerun")
	if len(h.view().Commands) != 1 {
		t.Fatal("rerun missing")
	}
	pr.Closed = true
	capture("terminal")
	if len(h.view().Commands) != 0 || sink.messages != 2 {
		t.Fatal("terminal did not retire old head")
	}
}

type nativeLauncher struct {
	core.Launcher
	launches int
	alive    bool
}

func (l *nativeLauncher) Alive(context.Context, string, string) (bool, error) { return l.alive, nil }

func (*nativeLauncher) InterfaceMode(domain.ReviewerHarness) domain.ReviewerInterfaceMode {
	return domain.ReviewerInterfaceTUI
}
func (*nativeLauncher) Preflight(context.Context, domain.ReviewerHarness, string, ...domain.ReviewerInterfaceMode) error {
	return nil
}
func (l *nativeLauncher) Spawn(context.Context, core.LaunchSpec) (core.LaunchResult, error) {
	l.launches++
	return core.LaunchResult{HandleID: "controlled", LaunchID: "test"}, nil
}

func TestImplementationNativeBatch(t *testing.T) {
	h := fixture(t, implementation, false)
	h.now = h.now.Add(time.Minute)
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.WorkspacePath = h.dir
		rec.AutoReviewEnabled = true
		rec.ReviewerHarness = domain.ReviewerClaudeCode
		return true, nil
	})
	must(t, err)
	targets := map[string]string{"https://github.com/o/a/pull/1": "A", "https://github.com/o/b/pull/1": "B"}
	for url, sha := range targets {
		pr := domain.PullRequest{SessionID: h.id.Root, URL: url, Number: 1, HeadSHA: sha, UpdatedAt: h.now}
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
	h.start()
	a := bindPanel(h, nil)
	launcher := &nativeLauncher{}
	clock := func() time.Time { return h.now }
	var blocker error = core.ErrFeedbackOutstanding
	engine := core.New(core.Deps{Store: h.Store, Sessions: h.Store, Projects: h.Store, PRs: h.Store, Clock: clock, Launcher: launcher, FeedbackCheck: func(context.Context, domain.PullRequest) error { return blocker }})
	a.Review = reviews.New(engine, h.Store)
	a.Auto = autoreview.New(h.Store, a.Review, autoreview.Config{Clock: clock})
	o, err := a.Candidates(h.ctx, h.view(), "due")
	must(t, err)
	h.observe(o)
	h.dispatch(a)
	if _, err := h.Replay(h.ctx, h.id); err != nil {
		t.Fatal(err)
	}
	if len(h.view().Commands) != 0 || launcher.launches != 0 {
		t.Fatal("preflight refusal left a reservation")
	}
	blocker = nil
	must(t, h.Sweep(h.ctx, a))
	if launcher.launches != 0 {
		t.Fatal("retried without fresh evidence")
	}
	o, err = a.Candidates(h.ctx, h.view(), "feedback-cleared")
	must(t, err)
	h.observe(o)
	launch := h.claim("ao.requestNativeReview")
	if res := a.Execute(h.ctx, launch); res.Unknown || res.Failure != "" {
		t.Fatal(res)
	}
	// Crash after launch, before the workflow can commit its receipt.
	h.restart()
	a = bindPanel(h, nil)
	o, err = a.Candidates(h.ctx, h.view(), "running")
	must(t, err)
	h.observe(o)
	retired := false
	for _, cmd := range h.view().Commands {
		if cmd.EffectKey == launch.Effect.Key {
			retired = cmd.Superseded
		}
	}
	if !retired {
		t.Fatal("running batch did not supersede the launch subject")
	}
	h.now = h.now.Add(lease + time.Second)
	a.Authorize = func(context.Context, Claim) error { return ErrStale }
	h.dispatch(a)
	for _, cmd := range h.view().Commands {
		if cmd.EffectKey == launch.Effect.Key {
			t.Fatal("native launch still holds the review resource", cmd.Status)
		}
	}
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if launcher.launches != 1 || len(runs) != 2 {
		t.Fatal(launcher.launches, len(runs), o.Facts, h.view().Commands)
	}
	batch := core.WorkflowBatchID(launch.Effect.Key)
	if !nativeBatchAccepted(runs, h.id.Root, batch, targets) || nativeBatchAccepted(runs[:1], h.id.Root, batch, targets) || nativeBatchAccepted(runs, h.id.Root, "other", targets) {
		t.Fatal("expected only the complete original batch", runs)
	}
	runs[0].TargetSHA = "replacement"
	if nativeBatchAccepted(runs, h.id.Root, batch, targets) {
		t.Fatal("accepted replacement head")
	}
}

type feedbackSink struct {
	reactionSink
	inputs []string
}

func (s *feedbackSink) SteerFeedback(_ context.Context, _ domain.SessionID, message, key string) error {
	s.inputs = append(s.inputs, message)
	return nil
}

func TestImplementationMergeObservedBeforeInspection(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	a.Lifecycle = lifecycle.New(h.Store, &reactionSink{})
	first := domain.PullRequest{SessionID: h.id.Root, Number: 1, HeadSHA: "A", URL: "https://github.com/o/a/pull/1", UpdatedAt: h.now}
	next := domain.PullRequest{SessionID: h.id.Root, Number: 1, HeadSHA: "B", URL: "https://github.com/o/b/pull/1", UpdatedAt: h.now}
	observe := func(pr domain.PullRequest) {
		head := flow.HeadSubject(h.view().State.Subjects, pr.URL, pr.HeadSHA)
		check := flow.Check{State: flow.Ready, Reason: "ready", PRURL: pr.URL, HeadSHA: pr.HeadSHA}
		h.observe(Observation{Source: pr.URL, Subjects: []flow.Subject{head}, Facts: []flow.Fact{flow.Evidence("ao.mergeEligible", check, flow.Identity(pr.URL, pr.HeadSHA, h.launch.Policy), head)}})
	}
	observe(first)
	c := h.claim("ao.merge")
	must(t, h.finish(h.ctx, c, Result{Unknown: true}))
	first.Merged = true
	must(t, h.Store.WriteSCMObservation(h.ctx, first, nil, nil, nil, nil, ports.ReviewWritePreserve))
	must(t, a.CaptureSCM(h.ctx, "terminal", scm.RecordedObservation(first, nil)))
	h.now = h.now.Add(lease + time.Second)
	a.Authorize = func(context.Context, Claim) error { return ErrStale }
	h.dispatch(a)
	if len(h.view().Commands) != 0 {
		t.Fatal("merged command still open")
	}
	observe(next)
	a.Authorize = func(context.Context, Claim) error { return nil }
	target, ok, err := h.Coordinator.claim(h.ctx, h.id, a)
	must(t, err)
	if !ok || target.Effect.Name != "ao.merge" {
		t.Fatal("next target did not acquire provider")
	}

	if target.Reconcile || target.Effect.Key == c.Effect.Key || target.Effect.Subjects[0].Identity != "B" {
		t.Fatal(target)
	}
}

func TestImplementationSameHeadReplacement(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	sink := &feedbackSink{}
	a.Lifecycle = lifecycle.New(h.Store, sink)
	_, err := h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", CI: domain.CIFailing, Review: domain.ReviewNone, Mergeability: domain.MergeMergeable, UpdatedAt: h.now}
	checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
	var comments []domain.PullRequestComment
	capture := func(source string) error {
		pr.ReviewObservedAt = h.now
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, comments, ports.ReviewWriteReplace))
		err := a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, checks))
		must(t, h.Sweep(h.ctx, nil))
		return err
	}
	must(t, capture("failing"))
	if len(h.view().Commands) != 1 {
		t.Fatal("no ci command")
	}
	firstKey := h.view().Commands[0].EffectKey
	partial := scm.RecordedObservation(pr, checks)
	partial.CI.Partial = true
	must(t, a.CaptureSCM(h.ctx, "partial-ci", partial))
	if h.view().Commands[0].EffectKey != firstKey {
		t.Fatal("partial CI changed the pending command")
	}
	if ok, err := h.DispatchOne(h.ctx, h.id, a); err != nil || ok {
		t.Fatal("partial CI dispatched", err)
	}
	checks[0].URL = "run/2"
	must(t, capture("replacement-ci"))
	if len(h.view().Commands) != 1 || h.view().Commands[0].EffectKey == firstKey {
		t.Fatal("new CI failure did not supersede prior command")
	}
	pr.CI = domain.CIPassing
	checks = nil
	comments = []domain.PullRequestComment{{ID: "one", Body: "old", AutoInjectReview: true}}
	must(t, capture("passing"))
	for _, e := range h.view().State.Pending {
		if e.Name != "ao.sendFeedback" {
			t.Fatal("stale CI")
		}
	}
	pr.ReviewPartial = true
	comments[0].Body = "replacement"
	if err := capture("partial"); !errors.Is(err, domain.ErrReviewFeedbackSnapshotPending) || len(h.view().Commands) != 1 {
		t.Fatal("lost pending feedback", err, len(h.view().Commands))
	}
	if ok, err := h.DispatchOne(h.ctx, h.id, a); err != nil || ok {
		t.Fatal("dispatched incomplete feedback", err)
	}
	pr.ReviewPartial = false
	must(t, capture("complete"))
	h.dispatch(a)
	if sink.messages != 0 || len(sink.inputs) != 1 || !strings.Contains(sink.inputs[0], "replacement") || strings.Contains(sink.inputs[0], "old") || len(h.view().Commands) != 0 {
		t.Fatal(sink)
	}
}

func TestImplementationStoredPublication(t *testing.T) {
	request := PanelSubmission{SubmittedReview: reviews.SubmittedReview{RunID: "pass", Body: "report", Verdict: domain.VerdictApproved}}
	run := domain.ReviewRun{ID: "pass", Body: "report", Verdict: domain.VerdictApproved, GithubReviewID: "42"}
	for _, status := range []domain.ReviewRunStatus{domain.ReviewRunComplete, domain.ReviewRunDelivered} {
		run.Status = status
		if !request.matchesStored(run) {
			t.Fatal("missing stored receipt", status)
		}
		for _, change := range []string{"id", "body", "verdict", "status", "missing receipt", "invalid receipt"} {
			other := run
			switch change {
			case "id":
				other.ID = "other"
			case "body":
				other.Body = "other"
			case "verdict":
				other.Verdict = domain.VerdictChangesRequested
			case "status":
				other.Status = domain.ReviewRunFailed
			case "missing receipt":
				other.GithubReviewID = ""
			case "invalid receipt":
				other.GithubReviewID = "0"
			}
			if request.matchesStored(other) {
				t.Fatal("accepted mismatched receipt", status, change)
			}
		}
	}
}

func TestImplementationPublicationRequiresThreads(t *testing.T) {
	p := &publication{}
	run := domain.ReviewRun{ID: "pass", TargetSHA: "A", PRURL: "https://github.com/o/a/pull/1"}
	req := PanelSubmission{SubmittedReview: reviews.SubmittedReview{RunID: run.ID, Verdict: domain.VerdictChangesRequested, Body: "report"}, Required: []RequiredComment{{File: "main.go", Body: "fix"}}}
	_, _ = p.Publish(t.Context(), run, req, func() error { return nil })
	if !p.receipt.matches(run, req) {
		t.Fatal("numeric parent of opaque GraphQL summary refused")
	}
	p.receipt.Comments[0].ReviewID = p.receipt.Summary.ID
	if !p.receipt.matches(run, req) {
		t.Fatal("opaque parent refused")
	}
	for _, change := range []string{"body only", "unactionable", "resolved", "different author", "missing comment ID", "missing thread ID", "different review", "wrong head", "different file", "invented position", "changed text"} {
		proof := p.receipt
		proof.Comments = append([]domain.PullRequestComment(nil), proof.Comments...)
		switch change {
		case "body only":
			proof.Comments = nil
		case "unactionable":
			proof.Comments[0].IsBot = true
		case "resolved":
			proof.Comments[0].Resolved = true
		case "different author":
			proof.Comments[0].Author = "other"
		case "missing comment ID":
			proof.Comments[0].ID = ""
		case "missing thread ID":
			proof.Comments[0].ThreadID = ""
		case "different review":
			proof.Comments[0].ReviewID = "43"
		case "wrong head":
			proof.Summary.TargetSHA = "B"
		case "different file":
			proof.Comments[0].File = "other"
		case "invented position":
			proof.Comments[0].Line = 7
		case "changed text":
			proof.Comments[0].Body = "different"
		}
		if proof.matches(run, req) {
			t.Fatal(change)
		}
		retired := run
		retired.Status = domain.ReviewRunFailed
		if proof.matches(retired, req) != (change == "resolved" || change == "unactionable") {
			t.Error("retired receipt", change)
		}
	}
}

func TestImplementationConflictAfterDialog(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	sink := &reactionSink{}
	a.Lifecycle = lifecycle.New(h.Store, sink)
	_, err := h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", CI: domain.CIPassing, Review: domain.ReviewNone, Mergeability: domain.MergeConflicting, UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	setActivity := func(state domain.ActivityState) {
		_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
			rec.Activity.State = state
			return true, nil
		})
		must(t, err)
	}
	capture := func(source string) {
		must(t, a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, nil)))
		must(t, h.Sweep(h.ctx, nil))
	}
	capture("conflict")
	setActivity(domain.ActivityBlocked)
	h.dispatch(a)
	if sink.messages != 0 || len(h.view().Commands) != 0 {
		t.Fatal("suppressed conflict holds a command", sink.messages)
	}
	setActivity(domain.ActivityIdle)
	must(t, h.Sweep(h.ctx, a))
	if sink.messages != 0 {
		t.Fatal("retried without new evidence")
	}
	capture("dialog closed")
	h.dispatch(a)
	capture("same conflict")
	if sink.messages != 1 || len(h.view().Commands) != 0 {
		t.Fatal("expected a single delivery", sink.messages)
	}
}

type queueLead struct {
	coordination.Store
	coordination.Messenger
	target          domain.SessionID
	busy, uncertain bool
	spawns, sends   int
	key, brief      string
}

func (q *queueLead) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	r, ok, err := q.Store.GetSession(ctx, id)
	r.Mode = domain.SessionModeChat
	return r, ok, err
}
func (q *queueLead) Spawn(ctx context.Context, _ ports.SpawnConfig) (domain.Session, int, int, error) {
	q.spawns++
	rec, _, err := q.GetSession(ctx, q.target)
	return domain.Session{SessionRecord: rec}, 0, 0, err
}
func (q *queueLead) AcquireSessionInput(domain.SessionID) (func(), bool) {
	return func() {}, !q.busy
}
func (q *queueLead) Submit(_ context.Context, _ domain.SessionID, brief, key string, _ domain.SessionID, _ *domain.MessageMetadata) error {
	q.sends++
	q.key, q.brief = key, brief
	if q.uncertain {
		return coordination.ErrDeliveryUncertain
	}
	return nil
}
func (q *queueLead) CoordinationChatTurn(_ context.Context, id domain.SessionID, key string) (domain.ConversationTurn, string, bool, error) {
	return domain.ConversationTurn{ID: "turn", State: domain.TurnStateRunning}, "", id == q.target && key == q.key && !q.uncertain, nil
}

func TestImplementationDeferredLead(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		t.Run(fmt.Sprintf("uncertain=%v", uncertain), func(t *testing.T) {
			h := fixture(t, implementation, true)
			caller, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
			must(t, err)
			item, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
			must(t, err)
			item.OrchestratorID = caller.ID
			must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
			item, _, err = h.Store.GetWorkQueueItem(h.ctx, item.ID)
			must(t, err)
			h.launch.ItemRevision = item.Revision
			h.launch.Context["assign"] = true
			q := &queueLead{Store: h.Store, target: h.id.Root, uncertain: uncertain}
			svc := coordination.New(coordination.Deps{Store: q, Spawner: q, Messenger: q, InputGate: q})
			id := domain.WorkQueueLeadRequestID(item.ID)
			_, err = svc.Provision(h.ctx, coordination.Input{RequestID: id, CallerSessionID: caller.ID, NotificationPolicy: "on-completion", Operation: "spawn", Spawn: &coordination.SpawnSpec{Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "saved brief", DeferInitialPrompt: true, QueueGroupID: "group"}})
			must(t, err)
			h.start()
			a := bindPanel(h, nil)
			a.Merge = &workqueue.TaskMergeService{Runtime: workqueue.SessionRuntime{Coordination: svc}}
			q.busy = true
			h.dispatch(a)
			w, err := svc.Get(h.ctx, id)
			must(t, err)
			if w.Phase != "pending" || q.sends != 0 || len(h.view().Commands) != 0 {
				t.Fatal("busy gate", w.Phase, q.sends, len(h.view().Commands))
			}
			q.busy = false
			must(t, h.Sweep(h.ctx, a))
			if q.sends != 0 {
				t.Fatal("retried without re-selection")
			}
			h.observe(Observation{Source: "available"})
			h.dispatch(a)
			if uncertain {
				h.now = h.now.Add(lease + time.Second)
				h.dispatch(a)
				if q.sends != 1 || len(h.view().Commands) != 1 || h.view().Commands[0].Status != "inspection" {
					t.Fatal("uncertain send replayed or lost")
				}
				q.uncertain = false
				must(t, h.Reconcile(h.ctx, h.id, h.view().Commands[0].EffectKey, a))
			}
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
			w, err = svc.Get(h.ctx, id)
			must(t, err)
			if w.AcceptedAt == nil || q.spawns != 1 || q.sends != 1 || q.key != domain.CoordinationWorkDeliveryID(id) || q.brief != "saved brief" || len(h.view().Commands) != 0 {
				t.Fatal("delivery", w.Phase, q.spawns, q.sends, q.key, q.brief)
			}
		})
	}
}

func TestImplementationMergeConsent(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued=%v", queued), func(t *testing.T) {
			h := fixture(t, implementation, queued)
			h.start()
			policy := flow.DeliveryPolicy{Owner: flow.Direct, Revision: h.launch.Policy, AutoMerge: true}
			if queued {
				policy.Owner = flow.Queue
				policy.ItemID = h.launch.Item
				policy.Revision = h.launch.ItemRevision
			}
			observe := func(o Observation) string {
				d := flow.Delivery{Policy: policy, Targets: []flow.Target{{URL: "pr", HeadSHA: "A", Eligibility: flow.Check{State: flow.Ready, Reason: "approved"}}}}
				f := flow.DeliveryEvidence(h.view().State.Subjects, d)[0]
				o.add(f)
				h.observe(o)
				return f.Key()
			}
			observe(Observation{Source: "first"})
			old := h.view().Commands[0].EffectKey
			refresh := Observation{Source: "revision"}
			if queued {
				item, _, err := h.Store.GetWorkQueueItem(h.ctx, h.launch.Item)
				must(t, err)
				item.UpdatedAt = h.now.Add(time.Second)
				must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
				item, _, err = h.Store.GetWorkQueueItem(h.ctx, h.launch.Item)
				must(t, err)
				policy.Revision = item.Revision
				refresh.RefreshQueue = &QueueBinding{Generation: h.launch.Generation, ItemRevision: item.Revision}
			} else {
				policy.Revision++
				refresh.NextPolicy = policy.Revision
			}
			fresh := observe(refresh)
			must(t, h.Sweep(h.ctx, nil))
			v := h.view()
			if len(v.Commands) != 1 || v.Commands[0].EffectKey == old {
				t.Fatal("stale reservation kept provider")
			}
			c := h.claim("ao.merge")
			if c.Effect.Occurrence != fresh {
				t.Fatal("wrong consent")
			}
		})
	}
}

func TestImplementationOverlappingFeedback(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	sink := &feedbackSink{}
	a.Lifecycle = lifecycle.New(h.Store, sink)
	pr := domain.PullRequest{SessionID: h.id.Root, URL: "https://github.com/o/a/pull/1", Number: 1, HeadSHA: "A", Review: domain.ReviewNone, CI: domain.CIPassing, UpdatedAt: h.now}
	comments := []domain.PullRequestComment{{ID: "A", Body: "first finding", AutoInjectReview: true}}
	capture := func(source string) {
		pr.ReviewObservedAt = h.now
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, comments, ports.ReviewWriteReplace))
		must(t, a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, nil)))
		must(t, h.Sweep(h.ctx, nil))
	}
	activity := func(state domain.ActivityState) {
		_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) { r.Activity.State = state; return true, nil })
		must(t, err)
	}
	capture("A")
	activity(domain.ActivityBlocked)
	h.dispatch(a)
	if len(sink.inputs) != 0 || len(h.view().Commands) != 0 {
		t.Fatal("first reservation not deferred")
	}
	activity(domain.ActivityIdle)
	comments = append(comments, domain.PullRequestComment{ID: "B", Body: "second finding", AutoInjectReview: true})
	capture("AB")
	h.dispatch(a)
	if len(sink.inputs) != 1 || !strings.Contains(sink.inputs[0], "first finding") || strings.Contains(sink.inputs[0], "second finding") || len(h.view().Commands) != 0 {
		t.Fatal("prior receipt did not settle", sink.inputs, len(h.view().Commands))
	}
	a.Lifecycle = lifecycle.New(h.Store, sink)
	capture("fresh AB")
	h.dispatch(a)
	if len(sink.inputs) != 2 || !strings.Contains(sink.inputs[1], "second finding") || !strings.Contains(sink.inputs[1], "first finding") {
		t.Fatal("missing complete selection", sink.inputs)
	}
	capture("repeat")
	comments = comments[1:]
	capture("covered subset")
	if len(h.view().Commands) != 0 || len(sink.inputs) != 2 {
		t.Fatal("replayed feedback")
	}
}

func TestImplementationSupervisorResumed(t *testing.T) {
	h := fixture(t, implementation, true)
	h.start()
	a := bindPanel(h, nil)
	item, _, err := h.Store.GetWorkQueueItem(h.ctx, h.launch.Item)
	must(t, err)
	sessions := &observedSessions{current: domain.Session{SessionRecord: domain.SessionRecord{ID: h.id.Root, ProjectID: "project", Activity: domain.Activity{State: domain.ActivityActive}}}}
	a.Merge = &workqueue.TaskMergeService{Runtime: workqueue.SessionRuntime{Store: h.Store, Sessions: sessions}}
	progress := workqueue.Progress{State: "needs_attention", Boundary: "idle", Reason: "missing PR"}
	o := Observation{Source: "idle"}
	o.add(workqueue.AttentionEvidence(item, progress))
	h.observe(o)
	h.dispatch(a)
	if len(h.view().Commands) != 0 {
		t.Fatal("obsolete attention held the queue")
	}
	fresh, err := a.Candidates(h.ctx, h.view(), "active")
	must(t, err)
	h.observe(fresh)
	must(t, h.Sweep(h.ctx, nil))
	_, found, err := h.Store.GetCoordinationWork(h.ctx, "queue-attention-"+item.ID+"-"+progress.Boundary)
	must(t, err)
	if found || len(h.view().Commands) != 0 {
		t.Fatal("scheduled for an active lead")
	}
}

type synthesisLauncher struct {
	core.Launcher
	syntheses []string
}

func (*synthesisLauncher) InterfaceMode(domain.ReviewerHarness) domain.ReviewerInterfaceMode {
	return domain.ReviewerInterfaceTUI
}
func (*synthesisLauncher) Preflight(context.Context, domain.ReviewerHarness, string, ...domain.ReviewerInterfaceMode) error {
	return nil
}
func (*synthesisLauncher) Spawn(_ context.Context, s core.LaunchSpec) (core.LaunchResult, error) {
	return core.LaunchResult{HandleID: s.LaunchID, LaunchID: s.LaunchID}, nil
}
func (*synthesisLauncher) Alive(context.Context, string, string) (bool, error) { return true, nil }
func (*synthesisLauncher) Reusable(domain.ReviewerHarness) bool                { return true }
func (l *synthesisLauncher) Notify(_ context.Context, _ string, s core.LaunchSpec) error {
	l.syntheses = append(l.syntheses, s.RunID)
	return nil
}

func TestImplementationNativePanelRecovery(t *testing.T) {
	h := fixture(t, implementation, false)
	h.now = h.now.Add(time.Minute)
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
		r.Metadata.WorkspacePath = h.dir
		r.AutoReviewEnabled = true
		r.ReviewerHarness = domain.ReviewerClaudeCode
		return true, nil
	})
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, URL: "https://github.com/o/a/pull/1", Number: 1, HeadSHA: "A", UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	h.start()
	a := bindPanel(h, nil)
	launcher := &synthesisLauncher{}
	clock := func() time.Time { return h.now }
	engine := core.New(core.Deps{Store: h.Store, Sessions: h.Store, Projects: h.Store, PRs: h.Store, Clock: clock, Launcher: launcher, FeedbackCheck: func(context.Context, domain.PullRequest) error { return nil }})
	a.Review = reviews.New(engine, h.Store)
	a.Auto = autoreview.New(h.Store, a.Review, autoreview.Config{Clock: clock})
	roster, err := a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	roster.Reviewers = append(roster.Reviewers, domain.TaskReviewer{ID: "support", Harness: domain.ReviewerClaudeCode})
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, roster)
	must(t, err)
	observe := func(source string) {
		o, err := a.Candidates(h.ctx, h.view(), source)
		must(t, err)
		h.observe(o)
	}
	observe("due")
	h.dispatch(a)
	observe("waiting for reports")
	h.dispatch(a)
	if len(launcher.syntheses) != 0 {
		t.Fatal("synthesized before reports")
	}
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	var primary string
	for _, run := range runs {
		if run.ParentRunID == "" {
			primary = run.ID
			run.PanelDispatched = true
			if core.PanelSynthesisRecorded(run) {
				t.Fatal("dispatch intent counted as a synthesis receipt")
			}
			continue
		}
		_, err = h.Store.UpdateReviewRunResult(h.ctx, run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "clean", "", false)
		must(t, err)
	}
	observe("reports complete")
	c := h.claim("ao.requestNativeReview")
	if r := a.Execute(h.ctx, c); r.Unknown || r.Failure != "" {
		t.Fatal(r)
	}
	if len(launcher.syntheses) != 1 || launcher.syntheses[0] != primary {
		t.Fatal("missing synthesis", launcher.syntheses)
	}
	h.restart()
	a = bindPanel(h, nil)
	observe("synthesis dispatched")
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	h.now = h.now.Add(lease + time.Second)
	a.Authorize = func(context.Context, Claim) error { return ErrStale }
	h.dispatch(a)
	for _, cmd := range h.view().Commands {
		if cmd.EffectKey == c.Effect.Key {
			t.Fatal("panel receipt still open", cmd.Status)
		}
	}
	if len(launcher.syntheses) != 1 {
		t.Fatal("synthesis repeated")
	}
}

func checkMixedReaderFailures(h *harness, a *Implementation, pending []Claim) {
	t := h.T
	// Two outstanding claims on the same pass have independent outcomes.
	for _, c := range pending[2:] {
		must(t, h.perform(h.ctx, c, a))
	}
	lost, failed := pending[0], pending[1]
	read := a.Panel.Read
	var recovered ReaderReceipt
	reads, lookups := 0, 0
	a.Panel.Read = func(ctx context.Context, pass string, c Claim) (ReaderReceipt, error) {
		e := c.Effect
		reads++
		if e.Key == lost.Effect.Key {
			var err error
			recovered, err = read(ctx, pass, c)
			must(t, err)
			return ReaderReceipt{}, &readerFailure{Result{Unknown: true, Failure: "response interrupted"}}
		}
		return ReaderReceipt{}, &readerFailure{Result{Failure: "request rejected"}}
	}
	a.Panel.LookupReader = func(_ context.Context, pass string, e flow.Effect) (ReaderReceipt, error) {
		if e.Key != lost.Effect.Key || pass != recovered.Pass {
			t.Fatal("unrelated reader lookup")
		}
		lookups++
		switch lookups {
		case 1:
			return ReaderReceipt{}, ErrStale
		case 2:
			wrong := recovered
			wrong.Attempt++
			return wrong, nil
		}
		return recovered, nil
	}
	must(t, h.perform(h.ctx, lost, a))
	must(t, h.perform(h.ctx, failed, a))
	h.now = h.now.Add(lease + time.Second)
	host := &Host{Coordinator: h.Coordinator}
	for i := 1; i <= 3; i++ {
		inspecting, err := host.inspectReceipt(h.ctx, a, h.view())
		must(t, err)
		if !inspecting || lookups != i || reads != 2 {
			t.Fatalf("inspection %d: reads %d, lookups %d", i, reads, lookups)
		}
		v := h.view()
		if i < 3 {
			if len(v.Commands) != 1 || v.Commands[0].EffectKey != lost.Effect.Key || v.Commands[0].Status != "inspection" {
				t.Fatal("lost reader settled without its own receipt")
			}
			if _, ok := v.State.Replies[lost.Effect.Key]; ok {
				t.Fatal("inferred reader failure")
			}
			dispatched, err := h.DispatchOne(h.ctx, h.id, a)
			must(t, err)
			if dispatched || reads != 2 {
				t.Fatal("started replacement before resolving the original claim")
			}
		} else if len(v.Commands) != 0 || !reflect.DeepEqual(v.State.Replies[lost.Effect.Key].Result, recovered.Report) {
			t.Fatal("reader receipt did not settle")
		}
	}
}
