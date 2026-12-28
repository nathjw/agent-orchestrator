package workqueue

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func completedBudgetFixture(t *testing.T, reason string) (*Service, *sqlite.Store, *fakeRuntime, domain.WorkQueueItem) {
	t.Helper()
	s, st, runtime, item := followupFixture(t, func(settings *domain.WorkQueueSettings) { settings.Mode = domain.SessionModeTUI })
	pr := followupPR(t, st, item, 2)
	if admitted, err := st.ReopenWorkQueueItemForPR(t.Context(), item, view(t, s).Queue.Generation, time.Now()); err != nil || !admitted {
		t.Fatal("fixture cycle not admitted", admitted, err)
	}
	if err := st.MarkPRMerged(t.Context(), pr.URL, pr.HeadSHA, "budget-cycle-merge", time.Now()); err != nil {
		t.Fatal(err)
	}
	item = read(t, s, item.ID)
	now := time.Now()
	item.State, item.Phase, item.Outcome, item.CompletedAt = "completed", "completed", "completed", &now
	item.RuntimeFailures = 2
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	item = read(t, s, item.ID)
	if reason != "" {
		if changed, err := st.SetWorkQueueFollowupError(t.Context(), item, reason, now); err != nil || !changed {
			t.Fatal("manual diagnostic not saved", changed, err)
		}
		item = read(t, s, item.ID)
	}
	return s, st, runtime, item
}

func TestCompletedManualFenceStaysQuietAndAllowsExplicitCancel(t *testing.T) {
	reason := manualInterventionPrefix + "owned request remains delivery_unknown"
	s, st, runtime, owner := completedBudgetFixture(t, reason)
	lead, _, err := st.GetSession(t.Context(), owner.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	lead.Activity.State = domain.ActivityExited
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	generation := view(t, s).Queue.Generation
	if err := st.SaveWorkQueuePause(t.Context(), owner.ID, generation, domain.WorkQueuePause{Generation: generation, Stopped: true, Agents: []domain.SessionID{lead.ID}}); err != nil {
		t.Fatal(err)
	}
	unknown, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "manual-followup-input", RequestHash: "manual-hash", CallerSessionID: owner.OrchestratorID, TargetSessionID: lead.ID, Operation: "send", PayloadJSON: "{}", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), unknown.ID, "delivery_unknown", "", "cannot prove delivery", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCoordinationWakeState(t.Context(), unknown.ID, "unavailable", "Failure escalated for manual intervention", time.Now()); err != nil {
		t.Fatal(err)
	}
	// A stale caller must not invalidate shutdown or restore a fenced owner.
	stale := owner
	stale.Error = ""
	actual := SessionRuntime{Store: st, Sessions: &followupSessions{store: st, caller: owner.OrchestratorID, lead: lead.ID}, Coordination: coordination.New(coordination.Deps{Store: st})}
	if err := actual.Resume(t.Context(), stale, generation); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Error("runtime ignored the current manual fence", err)
	}
	if pause, _, err := st.GetWorkQueuePause(t.Context(), owner.ID); err != nil || !pause.Stopped {
		t.Error("manual restoration invalidated shutdown", pause, err)
	}
	other := add(t, s, "unrelated-manual-fence", view(t, s).Lanes[0].ID)
	sweep(t, s, 6)
	if runtime.resumes != 0 || runtime.stops != 0 || read(t, s, other.ID).State != "in_progress" {
		t.Error("completed manual owner restarted or blocked another lane", runtime.resumes, runtime.stops, read(t, s, other.ID))
	}
	if _, err := s.Message(t.Context(), owner.ID, owner.OrchestratorID, "blocked-followup", "Continue the assigned task", "queue"); err == nil || !strings.Contains(err.Error(), "human intervention") {
		t.Error("manual fence allowed corrective agent input", err)
	}
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s = New(s.d)
	for range 3 {
		if changed, err := s.Reconcile(t.Context(), "p"); err != nil || changed {
			t.Error("manual owner caused a busy reconciliation", changed, err)
		}
	}
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
		t.Error("manual wait emitted CDC", seq, after, err)
	}
	current := read(t, s, owner.ID)
	if current.Error != reason || current.RuntimeFailures != 2 || current.Outcome != owner.Outcome || !current.CompletedAt.Equal(*owner.CompletedAt) {
		t.Error("manual wait changed completed history or failure budget", current)
	}
	if err := s.Cancel(t.Context(), "p", owner.ID, current.Revision); err != nil {
		t.Fatal("explicit completed-follow-up cancel was denied", err)
	}
	sweep(t, s, 2)
	current = read(t, s, owner.ID)
	if pause, found, err := st.GetWorkQueuePause(t.Context(), owner.ID); err != nil || !found || !pause.Cancelled || !current.CancelRequested {
		t.Fatal("explicit cancel did not confirm cleanup", pause, current, err)
	}
	if current.Error != reason || current.RuntimeFailures != 0 || current.Outcome != owner.Outcome || !current.CompletedAt.Equal(*owner.CompletedAt) {
		t.Error("cleanup cleared uncertainty or rewrote successful history", current)
	}
	if saved, _, err := st.GetCoordinationWork(t.Context(), unknown.ID); err != nil || saved.Outcome != "delivery_unknown" {
		t.Error("cleanup falsified uncertain receipt", saved, err)
	}
}

func TestNewCycleBudgetResetCannotBypassCompletedManualFence(t *testing.T) {
	for _, manual := range []bool{false, true} {
		name, reason := "new successful cycle", ""
		if manual {
			name, reason = "manual fence", manualInterventionPrefix+"review needs human recovery"
		}
		t.Run(name, func(t *testing.T) {
			s, st, _, owner := completedBudgetFixture(t, reason)
			followupPR(t, st, owner, 3)
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			admitted, err := st.ReopenWorkQueueItemForPR(t.Context(), owner, view(t, s).Queue.Generation, time.Now())
			if err != nil || admitted == manual {
				t.Fatal("new-cycle admission ignored manual recovery", admitted, err)
			}
			got := read(t, s, owner.ID)
			if manual {
				if got.Revision != owner.Revision || got.Error != reason || got.RuntimeFailures != 2 || got.State != "completed" {
					t.Error("PR admission erased a manual reason/budget", got)
				}
				if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
					t.Error("rejected manual admission emitted CDC", seq, after, err)
				}
			} else if got.RuntimeFailures != 0 || got.PRCycle != owner.PRCycle+1 || got.State != "in_progress" {
				t.Error("successful new cycle inherited an old runtime budget", got)
			}
			if !manual {
				// Once the new cycle is active, Stop/Start and daemon recovery
				// must retain that cycle's own failures and retry clock.
				got.RuntimeFailures = 2
				got.Error = "Retrying workflow operation (2/3): existing failure"
				got.UpdatedAt = time.Now()
				if err := st.UpdateWorkQueueItem(t.Context(), got); err != nil {
					t.Fatal(err)
				}
				budget := read(t, s, owner.ID)
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
				start(t, s)
				if err := New(s.d).Recover(t.Context()); err != nil {
					t.Fatal(err)
				}
				if active := read(t, s, owner.ID); active.RuntimeFailures != budget.RuntimeFailures || active.Error != budget.Error || !active.UpdatedAt.Equal(budget.UpdatedAt) {
					t.Error("active-cycle recovery reset its retry budget", active)
				}
			}
		})
	}
}

func TestCompletedManualFenceHoldsCallbacksAndInterruptedInput(t *testing.T) {
	s, st, runtime, owner := completedBudgetFixture(t, manualInterventionPrefix+"review needs human recovery")
	if owners, err := st.ListWorkQueueFollowupOwners(t.Context(), "p"); err != nil || len(owners) != 1 {
		t.Fatal("manual ownership without a pause was lost", owners, err)
	}
	root, _, err := st.GetCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(owner.ID))
	if err != nil {
		t.Fatal(err)
	}
	if held, err := s.HoldWork(t.Context(), root); err != nil || !held {
		t.Error("finished callback could wake a fenced lead", held, err)
	}
	input, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "held-completed-input", RequestHash: "held-hash", CallerSessionID: owner.OrchestratorID, TargetSessionID: owner.LeadSessionID, Operation: "send", PayloadJSON: "{}", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), input.ID, "interrupted", "", "controller stopped", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _, err := st.GetCoordinationWork(t.Context(), input.ID); err != nil || got.Phase == "finished" {
		t.Error("manual input hold was treated as a completed interruption", got, err)
	}
	sweep(t, s, 3)
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || runtime.resumes != 0 || runtime.stops != 0 {
		t.Error("fenced input caused calls or CDC", seq, after, runtime.resumes, runtime.stops, err)
	}
}

func TestFailedCompletedInputBecomesLocalHumanFence(t *testing.T) {
	for _, outcome := range []string{"failed", "delivery_unknown"} {
		t.Run(outcome, func(t *testing.T) {
			s, st, runtime, owner := followupFixture(t)
			input, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "failed-completed-input", RequestHash: "failed-hash", CallerSessionID: owner.OrchestratorID, TargetSessionID: owner.LeadSessionID, Operation: "send", PayloadJSON: "{}", CreatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.FinishCoordinationWork(t.Context(), input.ID, outcome, "", "provider rejected input", time.Now()); err != nil {
				t.Fatal(err)
			}
			input, _, err = st.GetCoordinationWork(t.Context(), input.ID)
			if err != nil {
				t.Fatal(err)
			}
			if held, err := s.HoldWork(t.Context(), input); err != nil || !held {
				t.Fatal("failed completed input could wake an agent", held, err)
			}
			got := read(t, s, owner.ID)
			if !strings.HasPrefix(got.Error, manualInterventionPrefix) || !strings.Contains(got.Error, outcome) || got.Outcome != owner.Outcome || !got.CompletedAt.Equal(*owner.CompletedAt) {
				t.Fatal("owned failure lost its human fence or prior history", got)
			}
			if receipt, _, err := st.GetCoordinationWork(t.Context(), input.ID); err != nil || receipt.Outcome != outcome || receipt.WakeState != "unavailable" {
				t.Fatal("failed callback was not safely retired", receipt, err)
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sweep(t, New(s.d), 3)
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || runtime.resumes != 0 || runtime.stops != 0 {
				t.Error("completed failure created a repair loop", seq, after, runtime.resumes, runtime.stops, err)
			}
		})
	}
}

func TestManualPartialFollowupRestoreStillHonorsStop(t *testing.T) {
	s, st, base, owner := followupFixture(t, func(settings *domain.WorkQueueSettings) { settings.Mode = domain.SessionModeTUI })
	lead, _, err := st.GetSession(t.Context(), owner.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	lead.Activity.State = domain.ActivityExited
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: lead.ID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	generation := view(t, s).Queue.Generation
	if err := st.SaveWorkQueuePause(t.Context(), owner.ID, generation, domain.WorkQueuePause{Generation: generation, Stopped: true, Agents: []domain.SessionID{lead.ID, child.ID}}); err != nil {
		t.Fatal(err)
	}
	sessions := &partialFollowupSessions{followupSessions: &followupSessions{store: st, caller: owner.OrchestratorID, lead: lead.ID}, failure: errors.New("second controller failed"), blocked: true, item: owner.ID}
	actual := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st})}
	s.d.Runtime = &followupRuntime{fakeRuntime: base, real: actual}
	sweep(t, s, 1)
	manual := read(t, s, owner.ID)
	if !strings.HasPrefix(manual.Error, manualInterventionPrefix) || len(sessions.resumed) != 1 || sessions.stoppedAtResume {
		t.Fatal("partial restoration did not acquire a safe manual fence", manual, sessions.resumed)
	}
	sweep(t, New(s.d), 3)
	if len(sessions.resumed) != 1 {
		t.Fatal("manual restoration was automatically retried", sessions.resumed)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if sessions.stops != 1 || read(t, s, owner.ID).Error != manual.Error {
		t.Fatal("Stop was skipped or cleared the earlier manual reason", sessions.stops, read(t, s, owner.ID))
	}
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		if rec, _, err := st.GetSession(t.Context(), id); err != nil || rec.Activity.State != domain.ActivityExited {
			t.Error("partial restoration survived Stop", id, rec.Activity.State, err)
		}
	}
	sessions.blocked = false
	start(t, s)
	sweep(t, s, 2)
	if len(sessions.resumed) != 1 || read(t, s, owner.ID).Error != manual.Error {
		t.Fatal("Start or provider repair erased the manual fence", sessions.resumed)
	}
	if err := s.Retry(t.Context(), "p", owner.ID, read(t, s, owner.ID).Revision); err == nil {
		t.Fatal("integration introduced a completed-item Retry workflow")
	}
	if err := s.Cancel(t.Context(), "p", owner.ID, read(t, s, owner.ID).Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if got := read(t, s, owner.ID); !got.CancelRequested || got.Error != manual.Error || got.Outcome != owner.Outcome {
		t.Error("explicit cancellation lost the manual reason or original outcome", got)
	}
}
