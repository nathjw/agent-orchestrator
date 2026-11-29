package workqueue

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

type startedNoticeRuntime struct {
	*fakeRuntime
	notices SessionRuntime
	caller  domain.SessionID
}

func (r startedNoticeRuntime) Orchestrator(context.Context, domain.ProjectID) (domain.SessionID, error) {
	return r.caller, nil
}

func (r startedNoticeRuntime) NotifyStarted(ctx context.Context, item domain.WorkQueueItem) error {
	return r.notices.NotifyStarted(ctx, item)
}

func TestStartedNoticeSurvivesStopBeforeAcceptanceSave(t *testing.T) {
	for _, phase := range []string{"running", "finished"} {
		t.Run(phase, func(t *testing.T) {
			s, st, rt := fixture(t)
			s.d.Runtime = startedNoticeRuntime{fakeRuntime: rt, caller: coordinationActor(t, st),
				notices: SessionRuntime{Store: st, Coordination: coordination.New(coordination.Deps{Store: st})}}
			i := add(t, s, "stop-before-acceptance", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 3) // The lead exists, but acceptance has not been saved.
			rootID := domain.WorkQueueLeadRequestID(i.ID)
			root := rt.work[rootID]
			root.Phase = phase
			if phase == "finished" {
				root.Outcome = "completed"
			}
			rt.work[rootID] = root
			if got := read(t, s, i.ID); got.DispatchAccepted || root.TargetSessionID == "" || rt.launches != 1 {
				t.Fatal("test missed the startup acceptance window", got, root)
			}
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			if got := read(t, s, i.ID); got.Phase != "paused" || got.DispatchAccepted || got.LeadSessionID != root.TargetSessionID {
				t.Fatal("Stop lost the unacknowledged lead", got)
			}
			if rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100); err != nil || len(rows) != 0 {
				t.Fatal("unconfirmed startup produced an FYI", rows, err)
			}

			s = New(s.d) // Restart must recover eligibility from durable facts.
			start(t, s)
			sweep(t, s, 4)
			if got := read(t, s, i.ID); got.Phase != "running" || !got.DispatchAccepted || got.LeadSessionID != root.TargetSessionID || rt.launches != 1 || rt.resumes != 1 {
				t.Fatal("resume lost startup notification eligibility", got, rt.launches, rt.resumes)
			}
			rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
			if err != nil || len(rows) != 1 || rows[0].ID != "queue-started-"+i.ID {
				t.Fatal("expected exactly one startup FYI after resume", rows, err)
			}
			original := rows[0]
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			start(t, s)
			sweep(t, New(s.d), 5)
			rows, err = st.ListOutstandingCoordinationWork(t.Context(), 100)
			if err != nil || len(rows) != 1 || rows[0].ID != original.ID || rows[0].PayloadJSON != original.PayloadJSON || !rows[0].CreatedAt.Equal(original.CreatedAt) || rt.launches != 1 {
				t.Fatal("later resume duplicated startup or its FYI", rows, err)
			}
		})
	}
}
