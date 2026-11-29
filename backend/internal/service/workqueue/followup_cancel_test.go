package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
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
			foreign, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			foreignChild, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: foreign.ID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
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
			confirmed, found, err := st.GetWorkQueuePause(t.Context(), owner.ID)
			if err != nil || !found || !confirmed.Cancelled || !confirmed.Stopped {
				t.Error("confirmed cancellation lost its durable ownership completion", confirmed, found, err)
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
			sweep(t, s, 1) // Publish the independent queue-stop notice.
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
			// A retained capture can name an agent whose ownership subsequently
			// moved elsewhere. Current ownership, not stale capture IDs, wins.
			generation := view(t, s).Queue.Generation
			if err := st.SaveWorkQueuePause(t.Context(), owner.ID, generation, domain.WorkQueuePause{Generation: generation, Stopped: true, Cancelled: true, Agents: []domain.SessionID{foreignChild.ID}, Active: []domain.SessionID{foreignChild.ID}, CapturedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			seq, err = st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sweep(t, New(s.d), 2)
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || sessions.stops != 1 {
				t.Fatal("foreign or stale captured owners reopened cancellation", seq, after, sessions.stops, err)
			}
			liveID := lead.ID
			if childCheckpoint {
				child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: lead.ID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, Metadata: domain.SessionMetadata{RuntimeLaunchID: "later-generation"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				if err != nil {
					t.Fatal(err)
				}
				liveID = child.ID
			} else {
				if err := st.ClaimChatControllerGeneration(t.Context(), lead.ID, "later-generation"); err != nil {
					t.Fatal(err)
				}
				rec, _, err := st.GetSession(t.Context(), lead.ID)
				if err != nil {
					t.Fatal(err)
				}
				rec.Activity.State = domain.ActivityActive
				if err := st.UpdateSession(t.Context(), rec); err != nil {
					t.Fatal(err)
				}
			}
			if owners, err := st.ListWorkQueueFollowupOwners(t.Context(), "p"); err != nil || len(owners) != 1 || owners[0].ID != owner.ID {
				t.Error("completed cancellation hid a later live owner", owners, err)
			}
			current := read(t, s, owner.ID)
			foreignProof := current
			foreignProof.LeadSessionID = foreign.ID
			stale := current
			stale.Revision--
			seq, err = st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, wrong := range []struct {
				item       domain.WorkQueueItem
				generation int64
			}{{current, confirmed.Generation}, {foreignProof, generation}, {stale, generation}} {
				if changed, err := st.InvalidateWorkQueueFollowupCancellation(t.Context(), wrong.item, wrong.generation); err != nil || changed {
					t.Error("stale/foreign proof invalidated current cancellation", changed, err)
				}
			}
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
				t.Error("rejected proof mutation emitted CDC", seq, after, err)
			}
			if changed, err := s.Reconcile(t.Context(), "p"); err != nil || !changed || sessions.stops != 1 {
				t.Fatal("later ownership was not fenced before another shutdown", changed, sessions.stops, err)
			}
			if pause, _, err := st.GetWorkQueuePause(t.Context(), owner.ID); err != nil || pause.Stopped || pause.Cancelled || pause.Generation != generation {
				t.Fatal("old confirmation survived contradictory live ownership", pause, err)
			}
			sweep(t, s, 2)
			if sessions.stops != 2 {
				t.Error("later live ownership did not trigger exactly one new Stop", sessions.stops)
			}
			if rec, _, err := st.GetSession(t.Context(), liveID); err != nil || rec.Activity.State != domain.ActivityExited || !rec.ExecutionBlocked() {
				t.Error("later owned controller remained live", rec, err)
			}
			for _, id := range []domain.SessionID{foreign.ID, foreignChild.ID} {
				if rec, _, err := st.GetSession(t.Context(), id); err != nil || rec.Activity.State != domain.ActivityActive {
					t.Error("cancellation stopped an unrelated/reassigned owner", id, rec, err)
				}
			}
			if pause, found, err := st.GetWorkQueuePause(t.Context(), owner.ID); err != nil || !found || !pause.Cancelled || !pause.Stopped || pause.Generation != generation {
				t.Error("later shutdown did not renew the current generation proof", pause, err)
			}
			seq, err = st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			s = New(s.d)
			if err := s.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || sessions.stops != 2 {
				t.Error("renewed cancellation proof was not durable/idempotent", seq, after, sessions.stops, err)
			}
		})
	}
}

type unconfirmedFollowupSessions struct {
	*followupSessions
	refuse bool
}

func (s *unconfirmedFollowupSessions) StopAgents(ctx context.Context, in sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error) {
	if s.refuse {
		return sessionsvc.StopAgentsResult{Agents: []sessionsvc.StoppedAgent{{SessionID: s.lead, State: "failed", Error: "shutdown not confirmed"}}}, nil
	}
	return s.followupSessions.StopAgents(ctx, in)
}

func TestFollowupCancellationRequiresCurrentConfirmedShutdown(t *testing.T) {
	s, st, base, owner := followupFixture(t)
	if _, err := st.CreateConversation(t.Context(), "unconfirmed-cancel", domain.ConversationScopeSession, "p", owner.LeadSessionID, time.Now()); err != nil {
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
	lead.Metadata.ConversationCheckpointUnsettled = true
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	sessions := &unconfirmedFollowupSessions{followupSessions: &followupSessions{store: st, caller: owner.OrchestratorID, lead: owner.LeadSessionID}, refuse: true}
	runtime := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st})}
	s.d.Runtime = &followupRuntime{fakeRuntime: base, real: runtime}
	if err := s.Cancel(t.Context(), "p", owner.ID, owner.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	current := read(t, s, owner.ID)
	pause, found, err := st.GetWorkQueuePause(t.Context(), owner.ID)
	if err != nil || !found || pause.Stopped || pause.Cancelled || !strings.Contains(current.Error, "shutdown not confirmed") {
		t.Fatal("unconfirmed Stop was treated as completed cancellation", pause, current, err)
	}
	if err := st.CompleteWorkQueueFollowupCancellation(t.Context(), current, pause.Generation, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("unconfirmed shutdown authorized cancellation proof", err)
	}
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sweep(t, New(s.d), 3)
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
		t.Fatal("unchanged unconfirmed shutdown churned CDC", seq, after, err)
	}
	sessions.refuse = false
	if err := runtime.Stop(t.Context(), current, pause.Generation); err != nil {
		t.Fatal(err)
	}
	foreign := current
	foreign.LeadSessionID = "foreign-lead"
	stale := current
	stale.Revision--
	for _, wrong := range []struct {
		item       domain.WorkQueueItem
		generation int64
	}{{current, pause.Generation + 1}, {foreign, pause.Generation}, {stale, pause.Generation}} {
		if err := st.CompleteWorkQueueFollowupCancellation(t.Context(), wrong.item, wrong.generation, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
			t.Error("stale/foreign ownership completed cancellation", err)
		}
	}
	lead, _, err = st.GetSession(t.Context(), owner.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	lead.Activity.State = domain.ActivityActive
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteWorkQueueFollowupCancellation(t.Context(), current, pause.Generation, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Error("old Stop proof hid contradictory live ownership", err)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	start(t, s)
	// A failed completed-follow-up cleanup requires explicit cancellation
	// recovery; Stop/Start alone cannot erase the manual failure fence.
	if err := s.Cancel(t.Context(), "p", owner.ID, read(t, s, owner.ID).Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if pause, found, err := st.GetWorkQueuePause(t.Context(), owner.ID); err != nil || !found || !pause.Cancelled || !pause.Stopped || sessions.stops != 2 {
		t.Error("current live owner was not stopped before proof completion", pause, sessions.stops, err)
	}
}
