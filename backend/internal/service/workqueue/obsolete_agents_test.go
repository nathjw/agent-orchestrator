package workqueue

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// Put the saved item and its existing requests through the real upgrade.
func upgradeObsoleteQueue(t *testing.T, dir, item string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectSQLite3, db, os.DirFS("../../storage/sqlite/migrations"))
	require.NoError(t, err)
	_, err = p.DownTo(t.Context(), 20261225072507514)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO workflow_snapshots VALUES('old','{"Root":"team.old@1","Sources":{"team.old@1":"roles: {}"}}')`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE work_queue_items SET settings_json=json_set(settings_json,'$.workflowRef','team.old@1','$.workflowSnapshot','old') WHERE id=?`, item)
	require.NoError(t, err)
	_, err = p.Up(t.Context())
	require.NoError(t, err)
}

func TestWorkflowObsoleteQueueRecovery(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(map[bool]string{false: "interrupted", true: "saved continuation"}[saved], func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			s, st, rt, co, d, item, root := ownedInputFixtureAt(t, dir, settingsFixture())
			rt.Sessions = &followupSessions{store: st, caller: item.OrchestratorID, lead: root.TargetSessionID}
			sweep(t, s, 2)
			item = read(t, s, item.ID)
			require.Equal(t, "running", item.Phase)
			turn := d.turns[domain.CoordinationWorkDeliveryID(root.ID)]
			require.NoError(t, st.SettleTurn(ctx, turn.conversation, turn.provider, domain.TurnStateInterrupted, "", time.Now()))
			generation := view(t, s).Queue.Generation
			if saved {
				ok, err := co.ContinueQueueWork(ctx, item.ID, generation, root)
				require.NoError(t, err)
				require.True(t, ok)
				_, err = co.TrackQueueInput(ctx, "saved-input", item.LeadSessionID, "continue", queueFollowupMetadata(item, "saved-input", "continue"))
				require.NoError(t, err)
			}
			before := queueLeadPrompts(t, st, item)
			sent := d.submits
			upgradeObsoleteQueue(t, dir, item.ID)
			s = New(s.d)
			require.NoError(t, s.Recover(ctx))
			sweep(t, s, 2)
			require.NoError(t, co.RunOnce(ctx))
			if saved {
				id, found, err := st.WorkQueueContinuation(ctx, root.ID)
				require.NoError(t, err)
				require.True(t, found)
				for _, request := range []string{id, "saved-input"} {
					w, err := co.Get(ctx, request)
					require.NoError(t, err)
					require.Contains(t, w.BlockedReason, "Obsolete")
					require.Equal(t, "pending", w.Phase)
					require.NoError(t, co.Process(ctx, request))
				}
			}
			_, err := co.TrackQueueInput(ctx, "late-input", item.LeadSessionID, "continue", queueFollowupMetadata(item, "late-input", "continue"))
			require.ErrorIs(t, err, domain.ErrWorkQueueConflict)
			require.Equal(t, sent, d.submits)
			require.Equal(t, before, queueLeadPrompts(t, st, item))
			current := read(t, s, item.ID)
			require.Contains(t, current.Error, "Obsolete workflow agents")
			require.Equal(t, item.LeadSessionID, current.LeadSessionID)
			require.Zero(t, current.ResumeGeneration)
			require.ErrorIs(t, rt.Resume(ctx, current, generation), domain.ErrWorkQueueConflict)
			if !saved {
				ok, err := co.ContinueQueueWork(ctx, item.ID, generation, root)
				require.ErrorIs(t, err, domain.ErrWorkQueueConflict)
				require.False(t, ok)
			}
			stopQueue(t, s)
			sweep(t, s, 2)
			pause, found, err := st.GetWorkQueuePause(ctx, item.ID)
			require.NoError(t, err)
			require.True(t, found && pause.Stopped)
			start(t, s)
			sweep(t, s, 2)
			current = read(t, s, item.ID)
			require.Contains(t, current.Error, "Obsolete workflow agents")
			require.Equal(t, before, queueLeadPrompts(t, st, item))
			require.NoError(t, s.Cancel(ctx, "p", current.ID, current.Revision))
			sweep(t, s, 2)
			require.Equal(t, "cancelled", read(t, s, current.ID).Outcome)
		})
	}
}

func TestWorkflowObsoleteQueueFollowup(t *testing.T) {
	dir := t.TempDir()
	s, st, _, item := followupFixtureAt(t, dir, "completed", false)
	upgradeObsoleteQueue(t, dir, item.ID)
	followupPR(t, st, item, 2)
	current := read(t, s, item.ID)
	admitted, err := st.ReopenWorkQueueItemForPR(t.Context(), current, view(t, s).Queue.Generation, time.Now())
	require.NoError(t, err)
	require.False(t, admitted)
	next := add(t, s, "next", view(t, s).Lanes[0].ID)
	sweep(t, s, 1)
	require.Equal(t, "completed", read(t, s, item.ID).State)
	require.Equal(t, "in_progress", read(t, s, next.ID).State)
}

func TestWorkflowObsoleteQueueClaim(t *testing.T) {
	checkFencedQueueClaim(t, upgradeObsoleteQueue, "Obsolete workflow agents")
}

func unbindLegacyItem(t *testing.T, dir, id string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("UPDATE work_queue_items SET settings_json=json_remove(settings_json,'$.workflowRef','$.workflowSnapshot') WHERE id=?", id)
	require.NoError(t, err)
}

func TestUnboundImplementationClaim(t *testing.T) {
	checkFencedQueueClaim(t, unbindLegacyItem, "Cancel")
}

func checkFencedQueueClaim(t *testing.T, upgrade func(*testing.T, string, string), diagnostic string) {
	t.Helper()
	ctx := t.Context()
	dir := t.TempDir()
	s, st, rt := fixtureAt(t, dir)
	s.d.Defaults = func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		return settingsFixture(), nil
	}
	first := add(t, s, "first", view(t, s).Lanes[0].ID)
	start(t, s)
	claimed, ok, err := st.ClaimWorkQueueItem(ctx, "p", "attempt", "dispatch", time.Now())
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, first.ID, claimed.ID)
	require.Equal(t, "starting", claimed.Phase)
	same := add(t, s, "same", first.LaneID)
	other, err := s.AddLane(ctx, "p", "Independent")
	require.NoError(t, err)
	ready := add(t, s, "ready", other.ID)
	require.Equal(t, domain.ImplementationWorkflow, ready.Settings.WorkflowRef)
	require.NotEmpty(t, ready.Settings.WorkflowSnapshot)

	// Simulate exit after the atomic claim, before starting the lead.
	upgrade(t, dir, first.ID)
	s = New(s.d)
	require.NoError(t, s.Recover(ctx))
	sweep(t, s, 5)
	require.Equal(t, "running", read(t, s, ready.ID).Phase)
	require.Equal(t, "pending", read(t, s, same.ID).State)
	current := read(t, s, first.ID)
	require.Equal(t, "in_progress", current.State)
	require.Equal(t, "blocked", current.Phase)
	require.Equal(t, claimed.LaneID, current.LaneID)
	require.Equal(t, claimed.Attempt, current.Attempt)
	require.Equal(t, claimed.DispatchID, current.DispatchID)
	require.Empty(t, current.LeadSessionID)
	require.Contains(t, current.Error, diagnostic)
	require.NotContains(t, rt.work, domain.WorkQueueLeadRequestID(first.ID))
	require.Equal(t, 1, rt.launches)
	require.NoError(t, s.Cancel(ctx, "p", current.ID, current.Revision))
	sweep(t, s, 5)
	require.Equal(t, "cancelled", read(t, s, first.ID).Outcome)
	require.Equal(t, "running", read(t, s, same.ID).Phase)
}

func TestUnboundImplementationRecoveryCannotContinue(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, st, rt, co, d, item, root := ownedInputFixtureAt(t, dir, settingsFixture())
	rt.Sessions = &followupSessions{store: st, caller: item.OrchestratorID, lead: root.TargetSessionID}
	sweep(t, s, 2)
	item = read(t, s, item.ID)
	require.Equal(t, "running", item.Phase)
	turn := d.turns[domain.CoordinationWorkDeliveryID(root.ID)]
	require.NoError(t, st.SettleTurn(ctx, turn.conversation, turn.provider, domain.TurnStateInterrupted, "", time.Now()))
	unbindLegacyItem(t, dir, item.ID)
	sent := d.submits
	s = New(s.d)
	require.NoError(t, s.Recover(ctx))
	sweep(t, s, 3)
	require.NoError(t, co.RunOnce(ctx))
	_, linked, err := st.WorkQueueContinuation(ctx, root.ID)
	require.NoError(t, err)
	require.False(t, linked)
	require.Equal(t, sent, d.submits)
	receipt, err := co.Get(ctx, root.ID)
	require.NoError(t, err)
	require.Equal(t, "interrupted", receipt.Outcome)
	current := read(t, s, item.ID)
	generation := view(t, s).Queue.Generation
	require.ErrorIs(t, rt.Resume(ctx, current, generation), errRecoveryPending)
	_, err = co.TrackQueueInput(ctx, "queue-retry-unbound", current.LeadSessionID, "continue", queueFollowupMetadata(current, "queue-retry-unbound", "continue"))
	require.ErrorIs(t, err, domain.ErrWorkQueueConflict)
	require.Zero(t, current.ResumeGeneration)
	require.Equal(t, root.TargetSessionID, current.LeadSessionID)
}

func TestUnboundImplementationChatReceipt(t *testing.T) {
	for _, id := range []string{"queue-retry-test", "queue-resume-test", "queue-resume-missing"} {
		t.Run(id, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			s, st, _, co, d, item, root := ownedInputFixtureAt(t, dir, settingsFixture())
			sweep(t, s, 2)
			item = read(t, s, item.ID)
			finishOwnedInput(t, co, d, root, domain.TurnStateCompleted)
			w, err := co.TrackQueueInput(ctx, id, item.LeadSessionID, "continue", queueFollowupMetadata(item, id, "continue"))
			require.NoError(t, err)
			_, err = st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", time.Now())
			require.NoError(t, err)
			// The old sender may have committed a Chat turn before recording acceptance.
			key := domain.CoordinationWorkDeliveryID(id)
			if id != "queue-resume-missing" {
				require.NoError(t, d.Submit(ctx, item.LeadSessionID, "continue", key, w.CallerSessionID, w.MessageMetadata))
				turn := d.turns[key]
				require.NoError(t, st.SettleTurn(ctx, turn.conversation, turn.provider, domain.TurnStateCompleted, "", time.Now()))
			}
			unbindLegacyItem(t, dir, item.ID)
			sent := d.submits
			for range 2 {
				require.NoError(t, co.Process(ctx, id))
			}
			receipt, err := co.Get(ctx, id)
			require.NoError(t, err)
			require.Equal(t, sent, d.submits)
			turn, found := d.turns[key]
			if id == "queue-resume-missing" {
				require.False(t, found)
				require.Equal(t, "dispatching", receipt.Phase)
				require.Nil(t, receipt.AcceptedAt)
				return
			}
			require.True(t, found)
			require.NotNil(t, receipt.AcceptedAt)
			require.Equal(t, "finished", receipt.Phase)
			require.Equal(t, "completed", receipt.Outcome)
			require.Equal(t, turn.provider, receipt.TargetTurnID)
			require.Equal(t, "unavailable", receipt.WakeState)
		})
	}
}
