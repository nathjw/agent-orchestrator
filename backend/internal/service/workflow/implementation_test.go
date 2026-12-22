package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
)

type publication struct {
	writes, lookups int
	saved           reviews.SubmittedReview
}

func (p *publication) Publish(_ context.Context, _ domain.ReviewRun, r reviews.SubmittedReview) (string, error) {
	p.writes++
	p.saved = r
	return "", errors.New("provider response lost")
}
func (p *publication) Lookup(_ context.Context, _ domain.ReviewRun, r reviews.SubmittedReview) (string, error) {
	p.lookups++
	if r != p.saved {
		return "", ErrStale
	}
	return "42", nil
}

func bindPanel(h *harness, p *Panel) *Implementation {
	db := h.Store
	clock := func() time.Time { return h.now }
	engine := core.New(core.Deps{Store: db, Sessions: db, Projects: db, PRs: db, Clock: clock, FeedbackCheck: func(context.Context, domain.PullRequest) error { return nil }})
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

func TestImplementationPanel(t *testing.T) {
	for _, scenario := range []string{"clean", "objections", "replaced", "wrong attempt", "roster changed"} {
		t.Run(scenario, func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.now = h.now.Add(2 * time.Minute)
			_, err := h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
			must(t, err)
			pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/repo/pull/1", HeadSHA: "A", UpdatedAt: h.now}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			pub := &publication{}
			diff := h.pin("diff bytes")
			panel := &Panel{Publisher: pub, Roles: []string{"general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer"},
				Materials: func(context.Context, string, flow.Check) (Materials, error) {
					return Materials{URL: pr.URL, SHA: "A", Diff: diff, Source: "source-A"}, nil
				},
				Read: func(_ context.Context, pass string, e flow.Effect) (ReaderReceipt, error) {
					var changes, suggestions = []any{}, []any{}
					finding := func(line int) flow.Record {
						return flow.Record{"line": line, "severity": "high", "file": "main.go", "description": e.Name, "recommendation": "fix"}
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
					if scenario == "wrong attempt" {
						e.Attempt++
					}
					return ReaderReceipt{e.Key, pass, e.Name, e.Attempt, flow.Record{"approved": len(changes) == 0, "requiredChanges": changes, "suggestions": suggestions, "summary": e.Name}}, nil
				}}
			reg := flow.SimulationRegistry()
			for _, role := range panel.Roles {
				v := reg.Roles[role]
				v.Harness = string(domain.ReviewerClaudeCode)
				reg.Roles[role] = v
			}
			h.launch.Plan = panelPlan(t, reg)
			spec := h.pin("specification")
			h.launch.Pins = []Pin{spec}
			h.launch.Inputs["plan"] = spec.Ref()
			a := bindPanel(h, panel)
			panel.Roster, err = a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
			must(t, err)
			for _, id := range []string{"intent", "spec", "security"} {
				panel.Roster.Reviewers = append(panel.Roster.Reviewers, domain.TaskReviewer{ID: id, Harness: domain.ReviewerClaudeCode})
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
			h.start()
			h.dispatch(a)
			var pending []Claim
			for _, role := range panel.Roles {
				pending = append(pending, h.claim(role))
			}
			for i, k := range []int{3, 1, 0, 2} {
				if pub.writes != 0 {
					t.Fatal("partial publication")
				}
				if i == 3 && scenario == "replaced" {
					pr.HeadSHA = "B"
					must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
					h.observe(Observation{Source: "replace", Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, pr.URL, "B")}})
				}
				must(t, h.perform(h.ctx, pending[k], a))
			}
			if scenario == "replaced" {
				runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
				must(t, err)
				must(t, a.Review.RetireWorkflowPass(h.ctx, h.id.Root, runs[0].ID))
				next, err := a.Auto.Collect(h.ctx, h.id.Root)
				must(t, err)
				if len(next.Decision.Targets) != 1 || next.Decision.Targets[0].SHA != "B" {
					t.Fatal(next.Decision)
				}
			}
			if scenario == "replaced" || scenario == "wrong attempt" {
				if pub.writes != 0 || len(h.view().State.Pending) != 0 {
					t.Fatal("stale report advanced")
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
			if (scenario == "clean") != (run.Verdict == domain.VerdictApproved) {
				t.Fatal(run.Verdict)
			}
			if scenario == "objections" {
				var report struct{ RequiredChanges, Suggestions []struct{ Line int } }
				must(t, json.Unmarshal([]byte(run.Body), &report))
				if len(report.RequiredChanges) != 3 || len(report.Suggestions) != 1 || report.RequiredChanges[0].Line != 2 || report.RequiredChanges[1].Line != 3 || report.RequiredChanges[2].Line != 4 {
					t.Fatal(report)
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

func (l *leadReceiver) SendSemantic(_ context.Context, _ domain.SessionID, brief, key string) error {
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
	engine *taskworkflow.Engine
}

func (r completionReceiver) ApplyTaskCommand(ctx context.Context, req taskworkflow.Request) (domain.TaskWorkflow, error) {
	return r.engine.Run(ctx, req)
}

func TestImplementationSettlement(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	a.Sessions = completionReceiver{engine: taskworkflow.New(h.Store, stopEffects{h: h})}
	for i, url := range []string{"https://github.com/o/a/pull/1", "https://github.com/o/b/pull/1"} {
		pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: url, HeadSHA: "A", Merged: i == 0, Closed: true, UpdatedAt: h.now}
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
	o, err := a.Candidates(h.ctx, h.view(), "terminal")
	must(t, err)
	h.observe(o)
	h.dispatch(a)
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
}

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
	engine := core.New(core.Deps{Store: h.Store, Sessions: h.Store, Projects: h.Store, PRs: h.Store, Clock: clock, Launcher: launcher, FeedbackCheck: func(context.Context, domain.PullRequest) error { return nil }})
	a.Review = reviews.New(engine, h.Store)
	a.Auto = autoreview.New(h.Store, a.Review, autoreview.Config{Clock: clock})
	o, err := a.Candidates(h.ctx, h.view(), "due")
	must(t, err)
	h.observe(o)
	h.dispatch(a)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if launcher.launches != 1 || len(runs) != 2 || len(h.view().Commands) != 0 {
		t.Fatal(launcher.launches, len(runs), o.Facts, h.view().Commands)
	}
	for _, r := range runs {
		if targets[r.PRURL] != r.TargetSHA || r.TriggerSource != domain.ReviewTriggerAuto || r.BatchID != runs[0].BatchID {
			t.Fatal(r)
		}
		delete(targets, r.PRURL)
	}
}
