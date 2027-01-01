package workflow

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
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
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func (h *harness) candidates(a *Implementation, source string) {
	h.Helper()
	o, err := a.Candidates(h.ctx, h.view(), source)
	must(h.T, err)
	h.observe(o)
	must(h.T, h.Sweep(h.ctx, nil))
}

type interruptedCompletion struct {
	Sessions
	h                 *harness
	admitted, resumed string
}

func (s *interruptedCompletion) ApplyTaskCommand(ctx context.Context, req taskworkflow.Request) (domain.TaskWorkflow, error) {
	op, _, err := s.h.Store.BeginTaskOperation(ctx, req.TaskID, req.RequestID, req.Command, req.Reason, req.ExpectedRevision, s.h.now)
	must(s.h.T, err)
	s.admitted = op.ID
	return domain.TaskWorkflow{}, domain.ErrTaskUnsettled
}
func (s *interruptedCompletion) ResumeTaskOperation(ctx context.Context, id string) (domain.TaskWorkflow, error) {
	s.resumed = id
	return taskworkflow.New(s.h.Store, stopEffects{h: s.h}).Resume(ctx, id)
}

func TestImplementationCompletionAdmission(t *testing.T) {
	for _, scenario := range []string{"unsettled", "admitted"} {
		t.Run(scenario, func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.start()
			a := bindPanel(h, nil)
			pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", Merged: true, Closed: true, UpdatedAt: h.now}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			if scenario == "admitted" {
				s := &interruptedCompletion{h: h}
				a.Sessions = s
				h.candidates(a, "merged")
				h.dispatch(a)
				if s.admitted == "" || len(h.view().Commands) != 1 {
					t.Fatal("lost admitted operation")
				}
				h.now = h.now.Add(lease + time.Second)
				h.dispatch(a)
				if s.resumed != s.admitted {
					t.Fatal("wrong resumed operation", s.resumed, s.admitted)
				}
			} else {
				calls := 0
				a.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
				h.candidates(a, "merged")
				c := h.claim("ao.requestCompletion")
				// Work arriving after selection must still veto lifecycle admission.
				svc := coordination.New(coordination.Deps{Store: h.Store})
				w, err := svc.TrackQueueInput(h.ctx, "outstanding", h.id.Root, "pending")
				must(t, err)
				res := a.Execute(h.ctx, c)
				must(t, h.finish(h.ctx, c, res))
				if !res.NotAccepted || len(h.view().Commands) != 0 {
					t.Fatal("unsettled work retained command", res)
				}
				if _, found, err := h.Store.GetTaskOperationByRequest(h.ctx, c.Effect.Key); err != nil || found {
					t.Fatal("unexpected operation", err)
				}
				must(t, h.Store.FinishCoordinationWork(h.ctx, w.ID, "completed", "", "", h.now))
				must(t, h.Sweep(h.ctx, a))
				if calls != 1 {
					t.Fatal("retried without observation")
				}
				h.candidates(a, "settled")
				h.dispatch(a)
				if calls != 2 {
					t.Fatal("wrong number of admissions", calls)
				}
			}
			h.candidates(a, "completed")
			if h.view().State.Outcome != "success" || len(h.view().Commands) != 0 {
				t.Fatal("completion did not settle")
			}
		})
	}
}

// The fixture's terminal starts after the manager's startup snapshot.
type beforeTerminalStart struct{ *store.Store }

func (beforeTerminalStart) ListAllSessions(context.Context) ([]domain.SessionRecord, error) {
	return nil, nil
}

type completionTerminal struct {
	ports.Runtime
	input time.Time
	stops int
}

func (r *completionTerminal) BeginInputDrain(string) (time.Time, func()) {
	return r.input, func() {}
}
func (r *completionTerminal) ProbeFencedRuntime(context.Context, ports.FencedRuntimeRef) ports.FencedProbeResult {
	panic("unexpected runtime probe")
}
func (r *completionTerminal) Destroy(context.Context, ports.RuntimeHandle) error {
	r.stops++
	return nil
}
func (r *completionTerminal) GetOutput(context.Context, ports.RuntimeHandle, int) (string, error) {
	return "terminal", nil
}

func TestImplementationCompletionAfterInput(t *testing.T) {
	h := fixture(t, implementation, false)
	rt := &completionTerminal{input: h.now.Add(time.Second)}
	manager := sessionmanager.New(sessionmanager.Deps{Store: beforeTerminalStart{h.Store}, Runtime: rt, DataDir: h.dir})
	manager.SetTerminalInputGate(rt)
	must(t, manager.ReconcileBackground(h.ctx))
	idle := func(at time.Time) {
		_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
			r.Mode, r.Metadata.RuntimeHandleID = domain.SessionModeTUI, "terminal"
			r.FirstSignalAt, r.Activity.LastActivityAt = h.now, at
			return true, nil
		})
		must(t, err)
	}
	idle(h.now)
	h.start()
	a := bindPanel(h, nil)
	a.Sessions = manager
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", Merged: true, Closed: true, UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	h.candidates(a, "merged")
	c := h.claim("ao.requestCompletion")
	res := a.Execute(h.ctx, c)
	must(t, h.finish(h.ctx, c, res))
	if !res.NotAccepted || res.Failure != sessionmanager.ErrTaskNotSafelyCompleted.Error() || len(h.view().Commands) != 0 {
		t.Fatal("unsafe shutdown retained command", res)
	}
	idle(rt.input.Add(time.Second))
	c.Reconcile = true
	if !a.Inspect(h.ctx, c).Unknown || rt.stops != 0 {
		t.Fatal("inspection started a completion")
	}
	if _, found, err := h.Store.GetTaskOperationByRequest(h.ctx, c.Effect.Key); err != nil || found {
		t.Fatal("unexpected operation", err)
	}
	h.candidates(a, "fresh idle")
	h.dispatch(a)
	h.candidates(a, "completed")
	if rt.stops != 1 || h.view().State.Outcome != "success" || len(h.view().Commands) != 0 {
		t.Fatal("completion did not settle once", rt.stops, h.view().Commands)
	}
}

func TestImplementationCIAfterDialog(t *testing.T) {
	for _, state := range []domain.ActivityState{domain.ActivityBlocked, domain.ActivityWaitingInput} {
		t.Run(string(state), func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.start()
			a := bindPanel(h, nil)
			sink := &reactionSink{}
			a.Lifecycle = lifecycle.New(h.Store, sink)
			_, err := h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
			must(t, err)
			pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", CI: domain.CIFailing, UpdatedAt: h.now}
			checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
			activity := func(state domain.ActivityState) {
				_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) { r.Activity.State = state; return true, nil })
				must(t, err)
			}
			capture := func(source string) {
				must(t, a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, checks)))
				must(t, h.Sweep(h.ctx, nil))
			}
			capture("failed")
			activity(state)
			h.dispatch(a)
			if sink.messages != 0 || len(h.view().Commands) != 0 {
				t.Fatal("dialog held lead")
			}
			activity(domain.ActivityIdle)
			capture("idle")
			h.dispatch(a)
			capture("repeat")
			if sink.messages != 1 || len(h.view().Commands) != 0 {
				t.Fatal("expected one CI delivery", sink.messages)
			}
		})
	}
}

// The engine sees a new head in its locked read after Auto.Collect.
type advancingPRs struct{ h *harness }

func (p advancingPRs) ListPRsBySession(ctx context.Context, id domain.SessionID) ([]domain.PullRequest, error) {
	prs, err := p.h.Store.ListPRsBySession(ctx, id)
	if err == nil && len(prs) == 1 && prs[0].HeadSHA == "A" {
		prs[0].HeadSHA = "B"
		err = p.h.Store.WriteSCMObservation(ctx, prs[0], nil, nil, nil, nil, ports.ReviewWritePreserve)
	}
	return prs, err
}

type failedReviewRead struct{ autoreview.Store }

func (failedReviewRead) ListPRsBySession(context.Context, domain.SessionID) ([]domain.PullRequest, error) {
	return nil, errors.New("temporary PR read failure")
}

type noReviewTargets struct{}

func (noReviewTargets) ListPRsBySession(context.Context, domain.SessionID) ([]domain.PullRequest, error) {
	return nil, nil
}

// Simulate a lost acknowledgement from the run store. The caller must
// inspect this attempt, even if the returned error resembles a refusal.
type uncertainReviewInsert struct {
	*store.Store
	err error
}

func (s uncertainReviewInsert) InsertReviewRun(ctx context.Context, run domain.ReviewRun) error {
	if err := s.Store.InsertReviewRun(ctx, run); err != nil {
		return err
	}
	return s.err
}

func TestImplementationReviewHeadAdvanced(t *testing.T) { testReviewAdmission(t, "advanced") }
func TestImplementationReviewRefusal(t *testing.T) {
	for _, scenario := range []string{"last PR removed", "paused gate", "read error", "uncertain insert"} {
		t.Run(scenario, func(t *testing.T) { testReviewAdmission(t, scenario) })
	}
}
func testReviewAdmission(t *testing.T, scenario string) {
	h := fixture(t, implementation, false)
	h.now = h.now.Add(time.Minute)
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
		r.Metadata.WorkspacePath = h.dir
		r.AutoReviewEnabled = true
		r.ReviewerHarness = domain.ReviewerClaudeCode
		return true, nil
	})
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	h.start()
	a := bindPanel(h, nil)
	launcher := &nativeLauncher{}
	clock := func() time.Time { return h.now }
	bind := func(prs core.PRs, store core.Store) {
		engine := core.New(core.Deps{Store: store, Sessions: h.Store, PRs: prs, Projects: h.Store, Clock: clock, Launcher: launcher, FeedbackCheck: func(context.Context, domain.PullRequest) error { return nil }})
		a.Review = reviews.New(engine, h.Store)
		a.Auto = autoreview.New(h.Store, clock)
	}
	bind(h.Store, h.Store)
	h.candidates(a, "A")
	want := "A"
	switch scenario {
	case "advanced":
		want = "B"
		bind(advancingPRs{h}, h.Store)
	case "last PR removed":
		bind(noReviewTargets{}, h.Store)
	case "paused gate":
		a.Review.DispatchGate = &dispatch.Gate{}
		if !a.Review.DispatchGate.Pause() {
			t.Fatal("gate unavailable")
		}
	case "read error":
		a.Auto = autoreview.New(failedReviewRead{h.Store}, clock)
	case "uncertain insert":
		bind(h.Store, uncertainReviewInsert{h.Store, dispatch.ErrPaused})
	}
	h.dispatch(a)
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if scenario == "uncertain insert" {
		if len(runs) != 1 || len(h.view().Commands) != 1 || h.view().Commands[0].Status != "claimed" {
			t.Fatal("uncertain insert released for retry")
		}
		h.now = h.now.Add(lease + time.Second)
		h.dispatch(a)
		if len(h.view().Commands) != 0 || launcher.launches != 0 {
			t.Fatal("inspection replayed initial launch")
		}
		return
	}
	if len(runs) != 0 || len(h.view().Commands) != 0 || launcher.launches != 0 {
		t.Fatal("stale review retained reservation")
	}
	if scenario == "paused gate" {
		a.Review.DispatchGate.Resume()
	} else {
		bind(h.Store, h.Store)
	}
	must(t, h.Sweep(h.ctx, a))
	if launcher.launches != 0 {
		t.Fatal("retried without fresh evidence")
	}
	h.candidates(a, "refresh")
	h.dispatch(a)
	runs, err = h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	if len(runs) != 1 || runs[0].TargetSHA != want || launcher.launches != 1 {
		t.Fatal("replacement head not launched once")
	}
}

func TestImplementationSupervisorReceipt(t *testing.T) {
	t.Run("launcher", func(t *testing.T) { testSupervisorReceipt(t, false) })
	t.Run("replacement", func(t *testing.T) { testSupervisorReceipt(t, true) })
}

func testSupervisorReceipt(t *testing.T, replace bool) {
	h := fixture(t, implementation, false)
	newSupervisor := func() domain.SessionRecord {
		rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", Kind: domain.KindOrchestrator, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: h.now, UpdatedAt: h.now})
		must(t, err)
		return rec
	}
	supervisor := newSupervisor()
	// Exercise the durable queue binding. Simulation fixtures strip the
	// snapshot and cannot authorize a new supervisor input.
	h.id.Root = supervisor.ID
	f := launchQueueOn(h, false, uninterrupted, "", "", "")
	item, runtime := f.item, f.host.Merge.Runtime
	settleLeadForAttention(t, f, domain.TurnStateCompleted)
	// Draft PRs still use the regular supervisor, including replacement.
	f.sessions.current.PRs = []domain.PRFacts{{URL: "https://github.com/o/r/pull/1", Draft: true}}
	receiver := func(host *Host) *Implementation {
		o, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
		must(t, err)
		a, err := host.receiver(h.ctx, o)
		must(t, err)
		return a
	}
	a := receiver(f.host)
	if replace {
		h.candidates(a, "before replacement")
		h.dispatch(a)
		supervisor.IsTerminated = true
		must(t, h.Store.UpdateSession(h.ctx, supervisor))
		supervisor = newSupervisor()
	}
	h.candidates(a, "idle")
	c := h.claim("ao.notifySupervisor")
	if runtime.AttentionScheduled(h.ctx, item, c.Effect.SourceEvidence) {
		t.Fatal("accepted an absent receipt")
	}
	if r := a.Execute(h.ctx, c); r.Unknown || r.Failure != "" {
		t.Fatal(r)
	}
	if runtime.AttentionRecipient(h.ctx, item, c.Effect.SourceEvidence) != supervisor.ID {
		t.Fatal("missing receipt for the original item and supervisor")
	}
	foreign := item
	foreign.OrchestratorID = h.id.Root
	if runtime.AttentionScheduled(h.ctx, foreign, c.Effect.SourceEvidence) {
		t.Fatal("accepted a different orchestrator")
	}
	foreign = item
	foreign.ID = "different-item"
	if runtime.AttentionScheduled(h.ctx, foreign, c.Effect.SourceEvidence) {
		t.Fatal("accepted a different queue item")
	}
	if replace {
		// Recovery must match the issued command even if the recipient
		// has itself been replaced before the daemon saves the result.
		supervisor.IsTerminated = true
		must(t, h.Store.UpdateSession(h.ctx, supervisor))
		newSupervisor()
	}
	h.restart()
	a = receiver(liveHost(h, f.sessions, &reactionSink{}, &nativeLauncher{}))
	h.now = h.now.Add(lease + time.Second)
	a.Authorize = func(context.Context, Claim) error { return errors.New("no new dispatch") }
	h.dispatch(a)
	works, err := h.Store.ListCoordinationWorkByCaller(h.ctx, supervisor.ID, 10)
	must(t, err)
	notices := 0
	for _, w := range works {
		if id, ok := domain.WorkQueueAttentionItem(w); ok && id == item.ID {
			notices++
		}
	}
	if notices != 1 || len(h.view().Commands) != 0 {
		t.Fatal("scheduled notice not recovered", notices, len(h.view().Commands))
	}
}

func TestImplementationDirectProjectMember(t *testing.T) {
	h := fixture(t, implementation, false)
	_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	_, err = h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.WorkspacePath = h.dir
		return true, nil
	})
	must(t, err)
	child, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", Kind: domain.KindTaskAgent, TaskParentID: h.id.Root, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityActive, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.start()
	a := bindPanel(h, nil)
	sessions := &observedSessions{current: domain.Session{SessionRecord: domain.SessionRecord{ID: h.id.Root, ProjectID: "project"}, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "pr", Number: 1, HeadSHA: "A"}}}}
	a.Merge = &workqueue.TaskMergeService{Runtime: workqueue.SessionRuntime{Store: h.Store, Sessions: sessions}}
	h.candidates(a, "active")
	var reason string
	for _, f := range h.view().State.Facts {
		if f.Name == "ao.mergeEligible" {
			reason = f.Check.Reason
		}
	}
	if reason != "member_active" || len(h.view().Commands) != 0 {
		t.Fatal("ignored active project child", reason)
	}
	_, err = h.Store.MutateSessionRecord(h.ctx, child.ID, func(r *domain.SessionRecord) (bool, error) { r.Activity.State = domain.ActivityIdle; return true, nil })
	must(t, err)
	h.candidates(a, "idle")
	h.claim("ao.merge")
}

type failedCommentRead struct{ *store.Store }

func (failedCommentRead) ListPRComments(context.Context, string) ([]domain.PullRequestComment, error) {
	return nil, errors.New("temporary comment read failure")
}

type failedSignatureRead struct {
	*store.Store
	reads int
}

func (s *failedSignatureRead) GetPRLastNudgeSignature(ctx context.Context, url string) (string, error) {
	s.reads++
	if s.reads == 2 {
		// Revalidation succeeded but sendOnce must load its dedup state too.
		return "", errors.New("temporary signature read failure")
	}
	return s.Store.GetPRLastNudgeSignature(ctx, url)
}

type uncertainMessenger struct{ *reactionSink }

func (r uncertainMessenger) Send(context.Context, domain.SessionID, string) error {
	r.messages++
	return errors.New("lost acknowledgement")
}

func TestImplementationCheckRead(t *testing.T) {
	for _, scenario := range []string{"checks", "comments", "signatures", "uncertain send"} {
		t.Run(scenario, func(t *testing.T) { testReactionAdmission(t, scenario) })
	}
}
func testReactionAdmission(t *testing.T, scenario string) {
	h := fixture(t, implementation, false)
	h.start()
	a := bindPanel(h, nil)
	sink := &reactionSink{}
	a.Lifecycle = lifecycle.New(h.Store, sink)
	_, err := h.Store.SetSessionAutoInjectCI(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", CI: domain.CIFailing, UpdatedAt: h.now}
	checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: "A", URL: "run/1"}}
	capture := func(source string) {
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
		must(t, a.CaptureSCM(h.ctx, source, scm.RecordedObservation(pr, checks)))
		must(t, h.Sweep(h.ctx, nil))
	}
	capture("failed")
	repair := func() {}
	switch scenario {
	case "comments":
		a.Lifecycle = lifecycle.New(failedCommentRead{h.Store}, sink)
	case "signatures":
		a.Lifecycle = lifecycle.New(&failedSignatureRead{Store: h.Store}, sink)
	case "uncertain send":
		a.Lifecycle = lifecycle.New(h.Store, uncertainMessenger{sink})
		h.dispatch(a)
		h.now = h.now.Add(lease + time.Second)
		h.dispatch(a)
		if sink.messages != 1 || len(h.view().Commands) != 1 {
			t.Fatal("uncertain send was released or replayed")
		}
		return
	case "checks":
		// Make only ListChecks fail in the isolated fixture. Upserting the
		// same check preserves created_at, so repair it before the next poll.
		db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
		must(t, err)
		defer db.Close()
		_, err = db.ExecContext(h.ctx, "UPDATE pr_checks SET created_at='invalid' WHERE pr_url=?", pr.URL)
		must(t, err)
		if _, err := h.Store.ListChecks(h.ctx, pr.URL); err == nil {
			t.Fatal("check read unexpectedly succeeded")
		}
		repair = func() {
			_, err = db.ExecContext(h.ctx, "UPDATE pr_checks SET created_at=? WHERE pr_url=?", h.now, pr.URL)
			must(t, err)
		}
	}
	h.dispatch(a)
	repair()
	a.Lifecycle = lifecycle.New(h.Store, sink)
	if sink.messages != 0 || len(h.view().Commands) != 0 {
		t.Fatal("read failure held the lead")
	}
	must(t, h.Sweep(h.ctx, a))
	if sink.messages != 0 {
		t.Fatal("retried before fresh evidence")
	}
	capture("refresh")
	h.dispatch(a)
	if sink.messages != 1 || len(h.view().Commands) != 0 {
		t.Fatal("expected one delivery")
	}
}

func settleLeadForAttention(t *testing.T, f liveQueue, state domain.TurnState) {
	t.Helper()
	h, item := f.h, f.item
	f.sessions.current.StatusReadiness = "ready"
	// Record the controlled lead's accepted Chat turn before the queue goes idle.
	conv, err := h.Store.CreateConversation(h.ctx, "chat", domain.ConversationScopeSession, item.ProjectID, h.id.Root, h.now)
	must(t, err)
	must(t, h.Store.ClaimChatControllerGeneration(h.ctx, h.id.Root, "gen"))
	_, err = h.Store.AppendUserMessage(h.ctx, conv.ID, h.id.Root, "gen", domain.ConversationMessage{
		ID: "msg", Origin: domain.MessageOriginAutomation, ClientMessageID: f.lead.key, Text: f.lead.brief, SenderSessionID: string(item.OrchestratorID),
	}, "turn", h.now)
	must(t, err)
	must(t, h.Store.BindTurnToProvider(h.ctx, "turn", "turn", h.now))
	advanceLive(h, f.host)
	must(t, h.Store.SettleTurn(h.ctx, conv.ID, "turn", state, "", h.now))
	must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(item.ID), string(state), "", "", h.now))
}
