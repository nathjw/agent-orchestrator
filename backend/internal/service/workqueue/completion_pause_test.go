package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

type completionPauseSessions struct {
	*followupSessions
	restoreFails bool
}

func (s *completionPauseSessions) SpawnOrchestrator(ctx context.Context, project domain.ProjectID, reuse bool, mode domain.SessionMode, permissions domain.PermissionMode) (domain.Session, error) {
	if s.restoreFails {
		return domain.Session{}, errors.New("project orchestrator restoration failed")
	}
	return s.followupSessions.SpawnOrchestrator(ctx, project, reuse, mode, permissions)
}

func (s *completionPauseSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	live, err := s.followupSessions.Get(ctx, id)
	if err != nil {
		return live, err
	}
	live.PRs, err = s.store.ListPRFactsForSession(ctx, id)
	return live, err
}

type completionPauseRuntime struct{ *followupRuntime }

func (r *completionPauseRuntime) Ready(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	return r.real.Ready(ctx, item)
}

func TestReadyCompletionRetiresFailedDeliveryResumePause(t *testing.T) {
	for _, restorationRecovers := range []bool{false, true} {
		name := "restoration still fails"
		if restorationRecovers {
			name = "restoration recovers"
		}
		t.Run(name, func(t *testing.T) {
			s, st, base, item := followupFixture(t, func(settings *domain.WorkQueueSettings) { settings.Mode = domain.SessionModeTUI })
			base.ready[item.ID], base.merged[item.ID] = false, false
			pr := followupPR(t, st, item, 2)
			sweep(t, s, 1)
			if read(t, s, item.ID).State != "in_progress" {
				t.Fatal("new delivery not admitted")
			}
			child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: item.LeadSessionID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.SetCoordinationWakeState(t.Context(), domain.WorkQueueLeadRequestID(item.ID), "accepted", "", time.Now()); err != nil {
				t.Fatal(err)
			}
			sessions := &completionPauseSessions{followupSessions: &followupSessions{store: st, caller: item.OrchestratorID, lead: item.LeadSessionID}}
			runtime := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st})}
			s.d.Runtime = &completionPauseRuntime{followupRuntime: &followupRuntime{fakeRuntime: base, real: runtime}}
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 1)
			if read(t, s, item.ID).Phase != "paused" || sessions.stops != 1 {
				t.Fatal("delivery did not pause", sessions.stops)
			}
			sessions.restoreFails = true
			start(t, s)
			legacy := read(t, s, item.ID)
			if err := runtime.Resume(t.Context(), legacy, view(t, s).Queue.Generation); err == nil || err.Error() != "project orchestrator restoration failed" {
				t.Fatal("Resume did not fail before restoring captured owners", err)
			}
			// This is the persisted blocked record from before bounded manual
			// recovery. Current failures must retain the newer retry policy.
			legacy.Phase, legacy.Error = "blocked", "project orchestrator restoration failed"
			if err := st.UpdateWorkQueueItem(t.Context(), legacy); err != nil {
				t.Fatal(err)
			}
			if pause, found, err := st.GetWorkQueuePause(t.Context(), item.ID); err != nil || !found || len(pause.Agents) != 2 || pause.Stopped {
				t.Fatal("failed Resume did not retain its owners", pause, found, err)
			}
			if err := st.MarkPRMerged(t.Context(), pr.URL, pr.HeadSHA, "settled-merge", time.Now()); err != nil {
				t.Fatal(err)
			}
			if ready, err := runtime.Ready(t.Context(), read(t, s, item.ID)); err != nil || !ready {
				t.Fatal("merged delivery is not settled and Ready", ready, err)
			}
			sweep(t, s, 1)
			if read(t, s, item.ID).State == "completed" {
				t.Fatal("scheduler delivered without a workflow receipt")
			}
			seedCycle(t, st, read(t, s, item.ID))
			completed := read(t, s, item.ID)
			if completed.State != "completed" || completed.Outcome != "completed" || completed.Error != "" {
				t.Fatal("blocked Ready delivery did not complete", completed)
			}
			if _, found, err := st.GetWorkQueuePause(t.Context(), item.ID); err != nil || found {
				t.Error("completed delivery retained pre-completion capture", found, err)
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sessions.restoreFails = !restorationRecovers
			s = New(s.d)
			if err := s.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			if owners, err := st.ListWorkQueueFollowupOwners(t.Context(), "p"); err != nil || len(owners) != 0 {
				t.Error("old delivery capture became follow-up ownership", owners, err)
			}
			if sessions.stops != 1 || len(sessions.resumed) != 0 {
				t.Error("completed assignment's captured controllers resurrected", sessions.stops, sessions.resumed)
			}
			for _, id := range []domain.SessionID{item.LeadSessionID, child.ID} {
				rec, _, err := st.GetSession(t.Context(), id)
				if err != nil || rec.Activity.State != domain.ActivityExited {
					t.Error("completed owner was restarted", id, rec.Activity.State, err)
				}
			}
			if got := read(t, s, item.ID); got.Revision != completed.Revision || got.Error != "" || !got.CompletedAt.Equal(*completed.CompletedAt) {
				t.Error("old capture changed completed delivery or surfaced bogus follow-up error", got)
			}
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
				t.Error("completed delivery caused repeated writes/CDC", seq, after, err)
			}
		})
	}
}
