package workqueue

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

func TestCompletedFollowupCancellationRemainsCompleteWithExitedUnsettledOwners(t *testing.T) {
	for _, childCheckpoint := range []bool{false, true} {
		name := "lead checkpoint"
		if childCheckpoint {
			name = "task-agent checkpoint"
		}
		t.Run(name, func(t *testing.T) {
			s, st, base, owner := followupFixture(t)
			if _, err := st.CreateConversation(t.Context(), "cancel-checkpoint", domain.ConversationScopeSession, "p", owner.LeadSessionID, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := st.ClaimChatControllerGeneration(t.Context(), owner.LeadSessionID, "followup-generation"); err != nil {
				t.Fatal(err)
			}
			lead, _, err := st.GetSession(t.Context(), owner.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			lead.Activity.State = domain.ActivityExited
			lead.Metadata.ConversationCheckpointUnsettled = !childCheckpoint
			if err := st.UpdateSession(t.Context(), lead); err != nil {
				t.Fatal(err)
			}
			unsettled := lead.ID
			if childCheckpoint {
				child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: lead.ID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited}, Metadata: domain.SessionMetadata{ConversationCheckpointUnsettled: true}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				if err != nil {
					t.Fatal(err)
				}
				unsettled = child.ID
			}
			sessions := &followupSessions{store: st, caller: owner.OrchestratorID, lead: owner.LeadSessionID}
			runtime := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st})}
			s.d.Runtime = &followupRuntime{fakeRuntime: base, real: runtime}
			if err := s.Cancel(t.Context(), "p", owner.ID, owner.Revision); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 1)
			if sessions.stops != 1 {
				t.Fatal("cancellation did not confirm task shutdown", sessions.stops)
			}
			if pause, found, err := st.GetWorkQueuePause(t.Context(), owner.ID); err != nil || !found || !pause.Cancelled || !pause.Stopped {
				t.Error("confirmed cancellation lost its durable ownership completion", pause, found, err)
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			s = New(s.d)
			if err := s.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			if sessions.stops != 1 {
				t.Error("unsettled checkpoint retriggered completed cancellation", sessions.stops)
			}
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
				t.Error("completed cancellation churned CDC after replacement", seq, after, err)
			}
			if items, err := st.ListWorkQueueFollowupOwners(t.Context(), "p"); err != nil || len(items) != 0 {
				t.Error("cancelled follow-up still owns runtime reconciliation", items, err)
			}
			rec, _, err := st.GetSession(t.Context(), unsettled)
			if err != nil || !rec.Metadata.ConversationCheckpointUnsettled || !rec.ExecutionBlocked() {
				t.Error("cancellation falsified checkpoint truth or released input fence", rec, err)
			}
			got := read(t, s, owner.ID)
			if got.Outcome != owner.Outcome || !got.CompletedAt.Equal(*owner.CompletedAt) || !got.CancelRequested {
				t.Error("cancellation rewrote completed delivery", got)
			}
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			if scheduled, err := st.ListScheduledWorkQueues(t.Context()); err != nil || len(scheduled) != 0 {
				t.Error("confirmed cancellation kept a stopped queue scheduled", scheduled, err)
			}
			start(t, s)
			sweep(t, s, 2)
			if sessions.stops != 1 || len(sessions.resumed) != 0 {
				t.Error("Start revived or re-cancelled a completed follow-up", sessions.stops, sessions.resumed)
			}
			if err := runtime.Resume(t.Context(), owner, view(t, s).Queue.Generation); !errors.Is(err, domain.ErrWorkQueueConflict) || len(sessions.resumed) != 0 {
				t.Error("late restoration bypassed confirmed cancellation", sessions.resumed, err)
			}
		})
	}
}
