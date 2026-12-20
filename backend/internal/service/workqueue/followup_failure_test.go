package workqueue

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type failingFollowupRuntime struct {
	*fakeRuntime
	owner, operation string
	failure          error
	attempts         int
}

func (r *failingFollowupRuntime) Starting(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	if item.ID == r.owner && r.operation == "delivery" {
		r.attempts++
		return false, r.failure
	}
	return r.fakeRuntime.Starting(ctx, item)
}
func (r *failingFollowupRuntime) Stop(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	if i.ID == r.owner && r.operation == "stop" {
		r.attempts++
		return r.failure
	}
	return r.fakeRuntime.Stop(ctx, i, generation)
}
func (r *failingFollowupRuntime) Resume(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	if i.ID == r.owner && r.operation == "resume" {
		r.attempts++
		return r.failure
	}
	return r.fakeRuntime.Resume(ctx, i, generation)
}
func (r *failingFollowupRuntime) Cancel(ctx context.Context, id string) error {
	if id == r.owner && r.operation == "cancel" {
		r.attempts++
		return r.failure
	}
	return r.fakeRuntime.Cancel(ctx, id)
}

func TestFollowupRuntimeFailureDoesNotBlockOtherItems(t *testing.T) {
	for _, test := range []struct {
		operation string
		failure   error
	}{
		{"stop", errors.New("controller stop failed")},
		{"stop", errRecoveryPending},
		{"resume", errors.New("controller restore failed")},
		{"resume", errRecoveryPending},
		{"delivery", errors.New("delivery lookup failed")},
		{"cancel", errors.New("receipt cancellation failed")},
	} {
		t.Run(test.operation+"/"+test.failure.Error(), func(t *testing.T) {
			s, st, base, owner := followupFixture(t)
			other := add(t, s, "unrelated", view(t, s).Lanes[0].ID)
			sweep(t, s, 3)
			other = read(t, s, other.ID)
			if _, err := s.Launch(t.Context(), other.ID, other.Attempt, "orchestrator"); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 2)
			pending := add(t, s, "next", view(t, s).Lanes[0].ID)
			q := view(t, s).Queue
			pause := domain.WorkQueuePause{Generation: q.Generation, Agents: []domain.SessionID{owner.LeadSessionID}, CapturedAt: time.Now(), Stopped: test.operation == "resume" || test.operation == "cancel"}
			if err := st.SaveWorkQueuePause(t.Context(), owner.ID, q.Generation, pause); err != nil {
				t.Fatal(err)
			}
			if test.operation == "cancel" {
				lead, _, err := st.GetSession(t.Context(), owner.LeadSessionID)
				if err != nil {
					t.Fatal(err)
				}
				lead.Activity.State = domain.ActivityExited
				if err := st.UpdateSession(t.Context(), lead); err != nil {
					t.Fatal(err)
				}
				if err := s.Cancel(t.Context(), "p", owner.ID, owner.Revision); err != nil {
					t.Fatal(err)
				}
			}
			if test.operation != "resume" {
				if _, err := s.SetRunning(t.Context(), "p", q.Revision, false); err != nil {
					t.Fatal(err)
				}
			} else {
				base.ready[other.ID] = true
			}
			runtime := &failingFollowupRuntime{fakeRuntime: base, owner: owner.ID, operation: test.operation, failure: test.failure}
			s.d.Runtime = runtime
			before := read(t, s, owner.ID)
			q = view(t, s).Queue
			for range 6 {
				if _, err := s.Reconcile(t.Context(), "p"); err != nil {
					t.Errorf("owner failure escaped project reconciliation: %v", err)
				}
			}
			if test.operation == "resume" {
				if read(t, s, other.ID).State != "completed" || read(t, s, pending.ID).State != "in_progress" {
					t.Error("failing follow-up blocked unrelated completion or new admission")
				}
			} else if read(t, s, other.ID).Phase != "paused" || base.stops != 1 {
				t.Error("failing follow-up prevented unrelated Stop", read(t, s, other.ID), base.stops)
			}
			got := read(t, s, owner.ID)
			wantRevision := before.Revision
			if !errors.Is(test.failure, errRecoveryPending) {
				wantRevision++
				if !strings.Contains(got.Error, test.failure.Error()) || !strings.Contains(got.Error, "Inspect") {
					t.Error("persistent follow-up failure is not actionable", got.Error)
				}
			} else if got.Error != "" {
				t.Error("transient recovery wait became a failure", got.Error)
			}
			if got.Revision != wantRevision || got.State != "completed" || got.Outcome != owner.Outcome || !got.CompletedAt.Equal(*owner.CompletedAt) {
				t.Error("runtime failure rewrote completed history", got)
			}
			for _, item := range view(t, New(s.d)).Items {
				if item.ID == owner.ID && item.Error != got.Error {
					t.Error("public queue view lost persisted failure", item.Error, got.Error)
				}
			}
			if queue := view(t, s).Queue; queue.Revision != q.Revision || queue.Error != "" {
				t.Error("owner failure poisoned queue intent", queue)
			}
			wantAttempts := 1
			if errors.Is(test.failure, errRecoveryPending) {
				wantAttempts = 6
			}
			if runtime.attempts != wantAttempts {
				t.Error("failed owner was lost or retried in a busy loop", runtime.attempts)
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if changed, err := s.Reconcile(t.Context(), "p"); err != nil || changed {
				t.Error("persistent failure caused a busy reconciliation", changed, err)
			}
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
				t.Error("persistent failure churned CDC", seq, after, err)
			}
			if !errors.Is(test.failure, errRecoveryPending) {
				if changed, err := st.SetWorkQueueFollowupError(t.Context(), before, "stale diagnostic", time.Now()); err != nil || changed {
					t.Error("stale diagnostic replaced current failure", changed, err)
				}
				foreign := got
				foreign.LeadSessionID = "another-lead"
				if changed, err := st.SetWorkQueueFollowupError(t.Context(), foreign, "foreign diagnostic", time.Now()); err != nil || changed {
					t.Error("another lead replaced current failure", changed, err)
				}
				runtime.failure = errors.New("updated provider diagnostic")
				if changed, err := s.Reconcile(t.Context(), "p"); err != nil || changed {
					t.Error("changing error text created an immediate retry loop", changed, err)
				}
				if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
					t.Error("changing error text churned CDC", seq, after, err)
				}
				s.d.Now = func() time.Time { return got.UpdatedAt.Add(time.Minute) }
				sweep(t, s, 1)
				if refreshed := read(t, s, owner.ID); refreshed.Error != got.Error || refreshed.Revision != got.Revision {
					t.Error("manual wait automatically retried or changed its diagnostic", refreshed)
				}
				runtime.failure = nil
				sweep(t, s, 1)
				if recovered := read(t, s, owner.ID); recovered.Error != got.Error || recovered.Revision != got.Revision || recovered.Outcome != owner.Outcome || !recovered.CompletedAt.Equal(*owner.CompletedAt) {
					t.Error("provider recovery alone bypassed the manual fence", recovered)
				}
			}
		})
	}
}

type followupSafetyStore struct {
	runtimeStore
	overflow bool
}

func (s followupSafetyStore) ListWorkQueueOwnedRequests(ctx context.Context, id string) ([]domain.CoordinationWork, error) {
	if s.overflow {
		return make([]domain.CoordinationWork, 1001), nil
	}
	return s.runtimeStore.ListWorkQueueOwnedRequests(ctx, id)
}

type guardedFollowupRuntime struct {
	*fakeRuntime
	guarded SessionRuntime
}

func (r guardedFollowupRuntime) Resume(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	return r.guarded.Resume(ctx, i, generation)
}
func (r guardedFollowupRuntime) Stop(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	return r.guarded.Stop(ctx, i, generation)
}
func (r guardedFollowupRuntime) Cancel(ctx context.Context, id string) error {
	return r.guarded.Cancel(ctx, id)
}

func TestPersistentFollowupSafetyFailureIsVisibleAndCanBeCancelled(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		name, reason := "uncertain delivery", "uncertain delivery"
		if overflow {
			name, reason = "request safety limit", "too many requests"
		}
		t.Run(name, func(t *testing.T) {
			s, st, base, owner := followupFixture(t)
			if _, err := st.CreateConversation(t.Context(), "safety-cancel", domain.ConversationScopeSession, "p", owner.LeadSessionID, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := st.ClaimChatControllerGeneration(t.Context(), owner.LeadSessionID, "followup-generation"); err != nil {
				t.Fatal(err)
			}
			if !overflow {
				if _, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "uncertain-followup", RequestHash: "uncertain-hash", CallerSessionID: owner.LeadSessionID, TargetSessionID: owner.LeadSessionID, Operation: "send", PayloadJSON: "{}", CreatedAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
				if err := st.FinishCoordinationWork(t.Context(), "uncertain-followup", "delivery_unknown", "", "receipt remains uncertain", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			generation := view(t, s).Queue.Generation
			if err := st.SaveWorkQueuePause(t.Context(), owner.ID, generation, domain.WorkQueuePause{Generation: generation, Stopped: true, Agents: []domain.SessionID{owner.LeadSessionID}, CapturedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			s.d.Runtime = guardedFollowupRuntime{fakeRuntime: base, guarded: SessionRuntime{Store: followupSafetyStore{runtimeStore: st, overflow: overflow}, Sessions: &followupSessions{store: st, caller: owner.OrchestratorID, lead: owner.LeadSessionID}}}
			sweep(t, s, 1)
			s = New(s.d)
			public := view(t, s)
			if public.Queue.Error != "" || len(public.Items) != 1 || !strings.Contains(public.Items[0].Error, reason) || !strings.Contains(public.Items[0].Error, "Inspect") {
				t.Fatal("public queue hides persistent follow-up failure", public)
			}
			got := read(t, s, owner.ID)
			if got.Error != public.Items[0].Error || got.State != "completed" || got.Outcome != owner.Outcome || !got.CompletedAt.Equal(*owner.CompletedAt) {
				t.Fatal("diagnostic lost completion history", got)
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
				t.Fatal("persistent diagnostic churned CDC", seq, after, err)
			}
			if err := s.Cancel(t.Context(), "p", owner.ID, got.Revision); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 2)
			got = read(t, s, owner.ID)
			if !strings.HasPrefix(got.Error, manualInterventionPrefix) || !got.CancelRequested || got.Outcome != owner.Outcome || !got.CompletedAt.Equal(*owner.CompletedAt) {
				t.Fatal("cancel cleared a manual reason or changed successful history", got)
			}
			if !overflow {
				w, found, err := st.GetCoordinationWork(t.Context(), "uncertain-followup")
				if err != nil || !found || w.Outcome != "delivery_unknown" || w.ErrorMessage != "receipt remains uncertain" {
					t.Fatal("cancel rewrote historical uncertainty", w, err)
				}
			}
		})
	}
}

type partialFollowupSessions struct {
	*followupSessions
	failure         error
	blocked         bool
	item            string
	stoppedAtResume bool
}

func (s *partialFollowupSessions) ResumeAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	pause, found, err := s.store.GetWorkQueuePause(ctx, s.item)
	if err != nil {
		return sessionsvc.ResumeAgentOutcome{}, err
	}
	s.stoppedAtResume = s.stoppedAtResume || !found || pause.Stopped
	return s.followupSessions.ResumeAgent(ctx, id)
}

func (s *partialFollowupSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	if s.blocked && len(s.resumed) > 0 {
		if errors.Is(s.failure, errRecoveryPending) {
			return domain.Session{StatusReadiness: "checking"}, nil
		}
		return domain.Session{}, s.failure
	}
	return s.followupSessions.Get(ctx, id)
}

func TestPartialFollowupResumeCanBeStoppedAgain(t *testing.T) {
	for _, failure := range []error{errors.New("second controller failed"), errRecoveryPending} {
		for _, restart := range []bool{false, true} {
			name := failure.Error()
			if restart {
				name += "/restart"
			}
			t.Run(name, func(t *testing.T) {
				s, st, base, owner := followupFixture(t)
				conv, err := st.CreateConversation(t.Context(), "partial-resume", domain.ConversationScopeSession, "p", owner.LeadSessionID, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if err := st.ClaimChatControllerGeneration(t.Context(), owner.LeadSessionID, "followup-generation"); err != nil {
					t.Fatal(err)
				}
				delivery := &followupDelivery{store: st, conversation: conv.ID, human: true}
				if err := delivery.Submit(t.Context(), owner.LeadSessionID, "Follow-up", "partial-resume-input", "", nil); err != nil {
					t.Fatal(err)
				}
				if _, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: owner.LeadSessionID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
				sessions := &partialFollowupSessions{followupSessions: &followupSessions{store: st, caller: owner.OrchestratorID, lead: owner.LeadSessionID}, failure: failure, blocked: true, item: owner.ID}
				runtime := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st, Messenger: delivery, HoldWork: s.HoldWork})}
				s.d.Runtime = &followupRuntime{fakeRuntime: base, real: runtime}
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 1)
				captured, found, err := st.GetWorkQueuePause(t.Context(), owner.ID)
				if err != nil || !found || !captured.Stopped || len(captured.Active) != 2 {
					t.Fatal("initial Stop did not capture both owners", captured, err)
				}
				start(t, s)
				generation := view(t, s).Queue.Generation
				if generation == captured.Generation {
					t.Fatal("fixture lacks a changed intent generation")
				}
				if err := runtime.Resume(t.Context(), owner, generation); !errors.Is(err, failure) || len(sessions.resumed) != 1 {
					t.Fatal("fixture did not partially restore", sessions.resumed, err)
				}
				if sessions.stoppedAtResume {
					t.Error("controller restarted before shutdown confirmation was invalidated")
				}
				partial, found, err := st.GetWorkQueuePause(t.Context(), owner.ID)
				if err != nil || !found || partial.Stopped || !reflect.DeepEqual(partial.Agents, captured.Agents) || !reflect.DeepEqual(partial.Active, captured.Active) || partial.Generation != captured.Generation {
					t.Error("partial restoration retained shutdown confirmation or lost owners", partial, err)
				}
				assertNoResumeCDC(t, st, runtime, owner, generation, failure)
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
				if restart {
					s = New(s.d)
					if err := s.Recover(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				sweep(t, s, 2)
				if sessions.stops != 2 {
					t.Error("partial restoration escaped subsequent Stop", sessions.stops)
				}
				for _, id := range captured.Agents {
					rec, _, err := st.GetSession(t.Context(), id)
					if err != nil || rec.Activity.State != domain.ActivityExited || !rec.ExecutionBlocked() {
						t.Error("captured controller kept running after Stop", id, rec.Activity.State, err)
					}
				}
				pause, found, err := st.GetWorkQueuePause(t.Context(), owner.ID)
				if err != nil || !found || !pause.Stopped || !reflect.DeepEqual(pause.Active, captured.Active) {
					t.Error("confirmed second Stop lost captured ownership", pause, err)
				}
				sessions.blocked = false
				start(t, s)
				sweep(t, s, 1)
				if len(sessions.resumed) != 3 {
					t.Error("subsequent Start did not restore both captured controllers", sessions.resumed)
				}
			})
		}
	}
}

func assertNoResumeCDC(t *testing.T, st *sqlite.Store, runtime SessionRuntime, owner domain.WorkQueueItem, generation int64, failure error) {
	t.Helper()
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Resume(t.Context(), owner, generation); !errors.Is(err, failure) {
		t.Fatal("persistent restore failure changed", err)
	}
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
		t.Error("repeated failed restoration churned CDC", seq, after, err)
	}
}
