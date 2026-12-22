package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestInterruptedQueueLeadHumanContinuation(t *testing.T) {
	for _, timing := range []string{"after block", "before block", "before startup recorded", "after startup block"} {
		t.Run(timing, func(t *testing.T) {
			settings := settingsFixture()
			settings.AutoMerge = true
			s, st, _, co, d, i, root := ownedInputFixtureWithSettings(t, settings)
			ctx := t.Context()
			if timing != "before startup recorded" && timing != "after startup block" {
				sweep(t, s, 2)
				require.Equal(t, "running", read(t, s, i.ID).Phase)
			}
			finishOwnedInput(t, co, d, root, domain.TurnStateInterrupted)
			if timing == "after block" || timing == "after startup block" {
				sweep(t, s, 2)
				require.Equal(t, "blocked", read(t, s, i.ID).Phase)
			}
			conv := d.turns[domain.CoordinationWorkDeliveryID(root.ID)].conversation
			now := time.Now().UTC()
			_, err := st.AppendUserMessage(ctx, conv, root.TargetSessionID, "owned-input-generation", domain.ConversationMessage{
				ID: "human", Text: "Skip the race tests and open the PR", Origin: domain.MessageOriginHuman,
			}, "continue", now)
			require.NoError(t, err)
			require.NoError(t, st.BindTurnToProvider(ctx, "continue", "provider", now))
			if timing == "after block" {
				sweep(t, s, 1)
				require.Equal(t, "blocked", read(t, s, i.ID).Phase, "provider binding alone is not acceptance")
			}
			require.NoError(t, st.RecordConversationInputReceipt(ctx, "continue", "provider", now))
			if timing != "after block" {
				require.NoError(t, st.SettleTurn(ctx, conv, "provider", domain.TurnStateCompleted, "", now))
			}
			if timing == "before startup recorded" {
				sweep(t, s, 1)
			}
			sweep(t, s, 1)
			current := read(t, s, i.ID)
			require.Equal(t, "running", current.Phase, current.Error)
			require.Empty(t, current.Error)
			require.True(t, current.DispatchAccepted)
			require.Equal(t, root.TargetSessionID, current.LeadSessionID)
			require.Equal(t, view(t, s).Queue.Generation, current.ResumeGeneration)
			require.Equal(t, 1, d.spawns)
			require.Equal(t, 1, d.submits)
			work, found, err := st.GetCoordinationWork(ctx, root.ID)
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, "interrupted", work.Outcome)
			if timing == "after block" {
				require.NoError(t, st.SettleTurn(ctx, conv, "provider", domain.TurnStateCompleted, "", time.Now().UTC()))
			}
			if timing == "after block" {
				require.NoError(t, s.Recover(ctx))
				sweep(t, s, 1)
				require.Equal(t, "running", read(t, s, i.ID).Phase)
				outstanding, err := st.ListOutstandingCoordinationWork(ctx, 100)
				require.NoError(t, err)
				for _, request := range outstanding {
					require.False(t, strings.HasPrefix(request.ID, "queue-retry-"), "recovery sent a duplicate prompt")
				}
			}
			// After recovery the next pass must use normal merge readiness,
			// even though the original coordination outcome never changed.
			rt := &fakeRuntime{
				work:  map[string]domain.CoordinationWork{root.ID: work},
				leads: map[string]domain.SessionRecord{i.ID: {ID: root.TargetSessionID}},
				ready: map[string]bool{},
			}
			s.d.Runtime = rt
			sweep(t, s, 1)
			require.Zero(t, rt.merges)
			rt.ready[i.ID] = true
			sweep(t, s, 1)
			require.Equal(t, 1, rt.merges)
			require.Zero(t, rt.resumes)
		})
	}
}

func TestInterruptedQueueLeadKeepsBlockWithoutHumanContinuation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin domain.MessageOrigin
		state  domain.TurnState
	}{
		{"automated review", domain.MessageOriginAutomation, domain.TurnStateCompleted},
		{"already queued", domain.MessageOriginHuman, domain.TurnStateCompleted},
		{"rolled back", domain.MessageOriginHuman, domain.TurnStateCompleted},
		{"interrupted again", domain.MessageOriginHuman, domain.TurnStateInterrupted},
		{"failed", domain.MessageOriginHuman, domain.TurnStateFailed},
		{"unrelated manual block", domain.MessageOriginHuman, domain.TurnStateCompleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, _, co, d, i, root := ownedInputFixture(t)
			ctx := t.Context()
			sweep(t, s, 2)
			before := time.Now().UTC().Add(-time.Second)
			finishOwnedInput(t, co, d, root, domain.TurnStateInterrupted)
			sweep(t, s, 1)
			blocked := read(t, s, i.ID)
			require.Equal(t, "blocked", blocked.Phase)
			if tc.name == "unrelated manual block" {
				blocked.Error = manualInterventionPrefix + "review failed"
				require.NoError(t, st.UpdateWorkQueueItem(ctx, blocked))
			}
			conv := d.turns[domain.CoordinationWorkDeliveryID(root.ID)].conversation
			now := time.Now().UTC()
			created := now
			if tc.name == "already queued" {
				created = before
			}
			_, err := st.AppendUserMessage(ctx, conv, root.TargetSessionID, "owned-input-generation", domain.ConversationMessage{
				ID: "followup", Text: "continue", Origin: tc.origin,
			}, "followup", created)
			require.NoError(t, err)
			require.NoError(t, st.BindTurnToProvider(ctx, "followup", "provider", now))
			require.NoError(t, st.RecordConversationInputReceipt(ctx, "followup", "provider", now))
			require.NoError(t, st.SettleTurn(ctx, conv, "provider", tc.state, "", now))
			if tc.name == "rolled back" {
				_, err = st.RollbackTurns(ctx, conv, "followup", now)
				require.NoError(t, err)
			}
			sweep(t, s, 2)
			current := read(t, s, i.ID)
			require.Equal(t, "blocked", current.Phase)
			require.Equal(t, blocked.Error, current.Error)
			require.Zero(t, current.ResumeGeneration)
		})
	}
}

// Start with a real interrupted coordination request, then accept a human
// prompt without giving the queue a chance to notice it yet.
func acceptedQueueFollowup(t *testing.T, startup, complete bool) (*Service, *sqlite.Store, domain.WorkQueueItem, *followupSessions) {
	t.Helper()
	s, st, rt, co, d, i, root := ownedInputFixture(t)
	ctx := t.Context()
	sessions := &followupSessions{store: st, caller: i.OrchestratorID, lead: root.TargetSessionID}
	rt.Sessions = sessions
	if !startup {
		sweep(t, s, 2)
	}
	finishOwnedInput(t, co, d, root, domain.TurnStateInterrupted)
	sweep(t, s, 2)
	i = read(t, s, i.ID)
	require.Equal(t, "blocked", i.Phase)
	require.Equal(t, startup, startupFailure(i))
	conv := d.turns[domain.CoordinationWorkDeliveryID(root.ID)].conversation
	now := time.Now().UTC()
	_, err := st.AppendUserMessage(ctx, conv, root.TargetSessionID, "owned-input-generation", domain.ConversationMessage{
		ID: "human", Text: "Continue the task", Origin: domain.MessageOriginHuman,
	}, "continue", now)
	require.NoError(t, err)
	require.NoError(t, st.BindTurnToProvider(ctx, "continue", "provider", now))
	require.NoError(t, st.RecordConversationInputReceipt(ctx, "continue", "provider", now))
	if complete {
		require.NoError(t, st.SettleTurn(ctx, conv, "provider", domain.TurnStateCompleted, "", now))
	}
	return s, st, i, sessions
}

func TestQueueStopStartAfterHumanContinuation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		complete    bool
		wantPrompts int
	}{
		{"active follow-up", false, 1},
		{"completed before sweep", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, st, i, sessions := acceptedQueueFollowup(t, false, tc.complete)
			if !tc.complete {
				sweep(t, s, 1)
				require.Equal(t, "running", read(t, s, i.ID).Phase)
			}
			stopQueue(t, s)
			sweep(t, s, 1)
			pause, found, err := st.GetWorkQueuePause(ctx, i.ID)
			require.NoError(t, err)
			require.True(t, found && pause.Stopped)
			if !tc.complete {
				require.Contains(t, pause.Active, i.LeadSessionID)
				turn, err := st.TurnByID(ctx, "continue")
				require.NoError(t, err)
				require.Equal(t, domain.TurnStateInterrupted, turn.State)
			}
			start(t, s)
			sweep(t, s, 3)
			current := read(t, s, i.ID)
			require.Equal(t, "running", current.Phase, current.Error)
			_, found, err = st.GetWorkQueuePause(ctx, i.ID)
			require.NoError(t, err)
			require.False(t, found, "saved pause still fences input")
			lead, found, err := st.GetSession(ctx, i.LeadSessionID)
			require.NoError(t, err)
			require.True(t, found)
			require.False(t, lead.WorkQueueHeld)
			require.Equal(t, []domain.SessionID{i.LeadSessionID}, sessions.resumed)
			requests, err := st.ListWorkQueueOwnedRequests(ctx, i.ID)
			require.NoError(t, err)
			var prompts []string
			for _, w := range requests {
				if strings.HasPrefix(w.ID, "queue-resume-") || strings.HasPrefix(w.ID, "queue-retry-") {
					require.Equal(t, i.LeadSessionID, w.TargetSessionID)
					prompts = append(prompts, w.ID)
				}
			}
			require.Len(t, prompts, tc.wantPrompts)
		})
	}
}

type transientContinuationStore struct {
	*sqlite.Store
	fail string
}

func (s *transientContinuationStore) HasWorkQueueHumanContinuation(ctx context.Context, lead domain.SessionID, turn string) (bool, error) {
	if s.fail == "receipt" {
		s.fail = ""
		return false, errors.New("temporary receipt lookup failure")
	}
	return s.Store.HasWorkQueueHumanContinuation(ctx, lead, turn)
}
func (s *transientContinuationStore) UncertainWorkQueueInput(ctx context.Context, id string) (string, error) {
	if s.fail == "uncertainty" {
		s.fail = ""
		return "", errors.New("temporary uncertainty lookup failure")
	}
	return s.Store.UncertainWorkQueueInput(ctx, id)
}

func TestQueueHumanContinuationTransientRead(t *testing.T) {
	for _, tc := range []struct {
		name, fail string
		startup    bool
	}{
		{"interruption", "receipt", false},
		{"startup", "receipt", true},
		{"uncertainty", "uncertainty", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, i, _ := acceptedQueueFollowup(t, tc.startup, true)
			now := time.Now().UTC()
			s.d.Now = func() time.Time { return now }
			s.d.Store = &transientContinuationStore{Store: st, fail: tc.fail}
			sweep(t, s, 2)
			retry := read(t, s, i.ID)
			require.Equal(t, int64(1), retry.RuntimeFailures)
			require.Equal(t, "blocked", retry.Phase)
			now = now.Add(30 * time.Second)
			sweep(t, s, 1)
			current := read(t, s, i.ID)
			require.Equal(t, "running", current.Phase, current.Error)
			require.Empty(t, current.Error)
			require.Zero(t, current.RuntimeFailures)
		})
	}
}
