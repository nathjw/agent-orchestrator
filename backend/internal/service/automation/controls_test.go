package automation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func selectedControl(a domain.Automation, run domain.AutomationRun, action string) domain.AutomationControl {
	return domain.AutomationControl{Action: action, AutomationID: a.ID, ExpectedRevision: a.Revision, RunID: run.ID, ExpectedAttempt: &run.AttemptCount}
}

func TestAutomationManualFIFOAndRedelivery(t *testing.T) {
	now := time.Now().UTC()
	svc, st, _ := revisionFixture(t, &now)
	ctx := t.Context()
	a, err := svc.Create(ctx, intentInput())
	require.NoError(t, err)
	now = a.NextRunAt
	cmd := domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: a.Revision}
	type result struct {
		saved domain.AutomationControlResult
		err   error
	}
	results := make(chan result, 6)
	for range cap(results) {
		go func() { res, err := svc.Control(ctx, "one", cmd); results <- result{res, err} }()
	}
	var manual domain.AutomationRun
	for i := range cap(results) {
		r := <-results
		require.NoError(t, r.err)
		if i == 0 {
			manual = *r.saved.Run
		}
		require.Equal(t, manual.ID, r.saved.Run.ID)
	}
	require.Equal(t, "manual", manual.Source)
	require.Equal(t, now, manual.ScheduledFor)
	got, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Nil(t, got.LastRunAt)
	require.Equal(t, now, got.NextRunAt)
	require.NoError(t, svc.Reconcile(ctx))
	timer, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "scheduled", timer.LatestRun.Source)
	require.Equal(t, manual.ScheduledFor, timer.LatestRun.ScheduledFor)
	require.NotEqual(t, manual.ID, timer.LatestRun.ID)
	claim, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, manual.ID, claim.ID)
	_, err = svc.Control(ctx, "stale", selectedControl(a, manual, domain.AutomationStop))
	require.True(t, isAPIError(err, apierr.KindConflict))
	next, err := svc.Control(ctx, "two", cmd)
	require.NoError(t, err)
	require.NotEqual(t, manual.ID, next.Run.ID)
	_, ok, err = st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.False(t, ok)
	// Simulate a crash before reservation. The original request is reclaimed
	// only after its lease, with a new attempt number.
	now = now.Add(spawnLease)
	restarted := New(Deps{Store: st, Clock: func() time.Time { return now }})
	require.NoError(t, restarted.Reconcile(ctx))
	recovered, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, claim.ID, recovered.ID)
	require.EqualValues(t, 2, recovered.AttemptCount)
	_, err = restarted.Control(ctx, "old-attempt", selectedControl(a, claim, domain.AutomationStop))
	require.True(t, isAPIError(err, apierr.KindConflict))
	stopped, err := restarted.Control(ctx, "stop", selectedControl(a, recovered, domain.AutomationStop))
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCancelled, stopped.Run.Status)
	_, _, err = st.CreateAutomationSession(ctx, domain.SessionRecord{ProjectID: a.ProjectID, AutomationRunID: &claim.ID})
	require.ErrorIs(t, err, domain.ErrSessionChanged)
	scheduled, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, timer.LatestRun.ID, scheduled.ID)
	changed := "reviewed again"
	edited, err := svc.Update(ctx, a.ID, UpdateInput{Prompt: &changed})
	require.NoError(t, err)
	retryCmd := selectedControl(edited, *stopped.Run, domain.AutomationRetryRun)
	retry, err := svc.Control(ctx, "retry", retryCmd)
	require.NoError(t, err)
	require.Equal(t, manual.ID, retry.Run.RetryOf)
	require.Equal(t, edited.Revision, *retry.Run.Revision)
	require.Equal(t, a.Revision, retry.Run.RetryContext.OriginalRevision)
	require.Equal(t, []string{"prompt"}, retry.Run.RetryContext.ChangedFields)
	require.Equal(t, "retry", retry.Run.RequestID)
	require.NotEmpty(t, retry.Run.RetryContext.PriorEffects)
	_, err = svc.Control(ctx, "another", retryCmd)
	require.True(t, isAPIError(err, apierr.KindConflict))
	_, err = svc.Control(ctx, "two", retryCmd)
	require.True(t, isAPIError(err, apierr.KindConflict))
	replay, err := restarted.Control(ctx, "one", cmd)
	require.NoError(t, err)
	require.Equal(t, manual.ID, replay.Run.ID)
	final, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, timer.NextRunAt, final.NextRunAt)
	require.Equal(t, timer.LastRunAt, final.LastRunAt)
}

func TestAutomationArchiveFencesReservationAndTimer(t *testing.T) {
	now := time.Now().UTC()
	svc, st, spawner := revisionFixture(t, &now)
	ctx := t.Context()
	a, err := svc.Create(ctx, intentInput())
	require.NoError(t, err)
	now = a.NextRunAt
	require.NoError(t, svc.Reconcile(ctx))
	claim, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	cmd := domain.AutomationControl{AutomationID: a.ID, ExpectedRevision: a.Revision, Action: domain.AutomationArchive}
	archived, err := svc.Control(ctx, "archive", cmd)
	require.NoError(t, err)
	require.NotNil(t, archived.Automation.ArchivedAt)
	require.False(t, archived.Automation.Enabled)
	require.NoError(t, svc.dispatch(ctx, st, claim, now))
	require.Empty(t, spawner.calls)
	_, _, err = st.CreateAutomationSession(ctx, domain.SessionRecord{ProjectID: a.ProjectID, AutomationRunID: &claim.ID})
	require.ErrorIs(t, err, domain.ErrSessionChanged)
	now = now.AddDate(0, 0, 10)
	require.NoError(t, svc.Reconcile(ctx))
	cmd.Action = domain.AutomationRunNow
	cmd.ExpectedRevision = archived.Automation.Revision
	_, err = svc.Control(ctx, "now", cmd)
	require.True(t, isAPIError(err, apierr.KindConflict))
	cmd.Action = domain.AutomationRestore
	restored, err := svc.Control(ctx, "restore", cmd)
	require.NoError(t, err)
	require.Nil(t, restored.Automation.ArchivedAt)
	require.False(t, restored.Automation.Enabled)
	require.Equal(t, archived.Automation.NextRunAt, restored.Automation.NextRunAt)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.True(t, runs.Items[0].Held)
	enabled := true
	_, err = svc.Update(ctx, a.ID, UpdateInput{Enabled: &enabled})
	require.True(t, isAPIError(err, apierr.KindConflict))
	prompt := "use current policy"
	edited, err := svc.Update(ctx, a.ID, UpdateInput{Prompt: &prompt})
	require.NoError(t, err)
	release := selectedControl(edited, claim, domain.AutomationRelease)
	_, err = svc.Control(ctx, "release", release)
	require.NoError(t, err)
	_, err = svc.Control(ctx, "duplicate", release)
	require.True(t, isAPIError(err, apierr.KindConflict))
	resumed, err := svc.Update(ctx, a.ID, UpdateInput{Enabled: &enabled})
	require.NoError(t, err)
	require.True(t, resumed.NextRunAt.After(now))
	require.NoError(t, svc.Tick(ctx, now))
	require.Len(t, spawner.calls, 1)
	require.Equal(t, prompt, spawner.calls[0].Prompt)
	require.Equal(t, claim.ID, *spawner.calls[0].AutomationRunID)
}

// A positive Kill return without durable termination is still uncertain.
type uncertainSpawner struct{ *recordingSpawner }

func (s uncertainSpawner) Kill(_ context.Context, id domain.SessionID) (bool, error) {
	s.kills = append(s.kills, id)
	return true, s.killErr
}

func TestAutomationStopProvisioningAndRecover(t *testing.T) {
	for _, killErr := range []error{nil, errors.New("unknown probe")} {
		ctx, now := t.Context(), time.Now().UTC()
		svc, st, spawner := revisionFixture(t, &now)
		spawner.killErr = killErr
		svc.spawner = uncertainSpawner{spawner}
		input := intentInput()
		input.Kind = domain.KindOrchestrator
		a, err := svc.Create(ctx, input)
		require.NoError(t, err)
		now = a.NextRunAt
		require.NoError(t, svc.Reconcile(ctx))
		claim, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
		require.NoError(t, err)
		require.True(t, ok)
		rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{
			ProjectID: a.ProjectID, Kind: a.Kind, Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, AutomationRunID: &claim.ID,
			ProvisionState: domain.SessionProvisionProvisioning, CreatedAt: now, UpdatedAt: now,
		})
		require.NoError(t, err)
		queued, err := svc.Control(ctx, "queue", domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: a.Revision})
		require.NoError(t, err)
		cmd := selectedControl(a, claim, domain.AutomationStop)
		for range 2 {
			stop, err := svc.Control(ctx, "stop", cmd)
			require.NoError(t, err)
			require.Equal(t, "stop_uncertain", stop.Run.Stage)
			require.Nil(t, stop.Run.FinishedAt)
			require.Equal(t, rec.ID, *stop.Run.SessionID)
		}
		require.Equal(t, []domain.SessionID{rec.ID}, spawner.kills)
		now = now.Add(2 * spawnLease)
		_, ok, err = st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
		require.NoError(t, err)
		require.False(t, ok)
		_, err = st.MutateSessionRecord(ctx, rec.ID, func(r *domain.SessionRecord) (bool, error) {
			r.IsTerminated = true
			r.Activity.State = domain.ActivityExited
			return true, nil
		})
		require.NoError(t, err)
		restarted := New(Deps{Store: st, Spawner: spawner, Clock: func() time.Time { return now }})
		spawner.launching = func(domain.SessionID) bool { return true }
		require.NoError(t, restarted.Reconcile(ctx))
		run, _, err := st.GetAutomationRun(ctx, claim.ID)
		require.NoError(t, err)
		require.Nil(t, run.FinishedAt)
		spawner.launching = nil
		require.NoError(t, restarted.Reconcile(ctx))
		run, _, err = st.GetAutomationRun(ctx, claim.ID)
		require.NoError(t, err)
		require.Equal(t, domain.AutomationRunCancelled, run.Status)
		next, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, queued.Run.ID, next.ID)
		require.Len(t, spawner.kills, 1)
	}
}

func runningProjectAttempt(t *testing.T) (*Service, *sqlite.Store, domain.Automation, domain.AutomationRun, domain.SessionRecord, domain.AutomationRunID) {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	svc, st, _ := revisionFixture(t, &now)
	input := intentInput()
	input.Kind = domain.KindOrchestrator
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	cmd := domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: a.Revision}
	_, err = svc.Control(ctx, "first", cmd)
	require.NoError(t, err)
	queued, err := svc.Control(ctx, "next", cmd)
	require.NoError(t, err)
	claim, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	owner, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{
		ProjectID: a.ProjectID, Kind: a.Kind, Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, AutomationRunID: &claim.ID,
		CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	ok, err = st.MarkAutomationRunRunning(ctx, claim.ID, owner.ID, now)
	require.NoError(t, err)
	require.True(t, ok)
	return svc, st, a, claim, owner, queued.Run.ID
}

func terminateOwner(t *testing.T, st *sqlite.Store, owner domain.SessionRecord) {
	t.Helper()
	ctx := t.Context()
	_, err := st.MutateSessionRecord(ctx, owner.ID, func(r *domain.SessionRecord) (bool, error) {
		r.IsTerminated = true
		r.Activity.State = domain.ActivityExited
		return true, nil
	})
	require.NoError(t, err)
}

func TestAutomationReleasePreservesRetryEvidenceAfterDeletion(t *testing.T) {
	ctx := t.Context()
	svc, st, a, claim, owner, _ := runningProjectAttempt(t)
	_, err := svc.Control(ctx, "stop", selectedControl(a, claim, domain.AutomationStop))
	require.NoError(t, err)
	terminateOwner(t, st, owner)
	require.NoError(t, svc.Reconcile(ctx))
	retry, err := svc.Control(ctx, "retry", selectedControl(a, claim, domain.AutomationRetryRun))
	require.NoError(t, err)
	require.Equal(t, owner.ID, retry.Run.RetryContext.PriorSessionID)
	archived, err := svc.Control(ctx, "archive", domain.AutomationControl{Action: domain.AutomationArchive, AutomationID: a.ID, ExpectedRevision: a.Revision})
	require.NoError(t, err)
	deleted, err := st.DeleteTerminatedSession(ctx, owner.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	restored, err := svc.Control(ctx, "restore", domain.AutomationControl{Action: domain.AutomationRestore, AutomationID: a.ID, ExpectedRevision: archived.Automation.Revision})
	require.NoError(t, err)
	released, err := svc.Control(ctx, "release", selectedControl(*restored.Automation, *retry.Run, domain.AutomationRelease))
	require.NoError(t, err)
	want := *retry.Run.RetryContext
	want.ChangedFields = []string{"enabled"}
	require.Equal(t, want, *released.Run.RetryContext)
}

func TestAutomationStopAfterOwnerDeletion(t *testing.T) {
	ctx, now := t.Context(), time.Now().UTC()
	svc, st, a, claim, owner, queued := runningProjectAttempt(t)
	terminateOwner(t, st, owner)
	deleted, err := st.DeleteTerminatedSession(ctx, owner.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	_, err = svc.Control(ctx, "late-stop", selectedControl(a, claim, domain.AutomationStop))
	require.True(t, isAPIError(err, apierr.KindConflict), "stop after deletion: %v", err)
	require.NoError(t, svc.Reconcile(ctx))
	run, _, err := st.GetAutomationRun(ctx, claim.ID)
	require.NoError(t, err)
	require.False(t, run.StopRequested)
	require.Equal(t, domain.AutomationRunFailed, run.Status)
	next, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, queued, next.ID)
}

func TestAutomationArchiveHoldsRolledBackReservation(t *testing.T) {
	for _, scenario := range []string{"transient failure", "expired lease after restore"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, now := t.Context(), time.Now().UTC()
			svc, st, _ := revisionFixture(t, &now)
			input := intentInput()
			input.Kind = domain.KindOrchestrator
			a, err := svc.Create(ctx, input)
			require.NoError(t, err)
			manual, err := svc.Control(ctx, "manual", domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: a.Revision})
			require.NoError(t, err)
			claim, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, manual.Run.ID, claim.ID)
			seed, fresh, err := st.CreateAutomationSession(ctx, domain.SessionRecord{
				ProjectID: a.ProjectID, Kind: a.Kind, Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex, AutomationRunID: &claim.ID,
				CreatedAt: now, UpdatedAt: now,
			})
			require.NoError(t, err)
			require.True(t, fresh)
			archived, err := svc.Control(ctx, "archive", domain.AutomationControl{Action: domain.AutomationArchive, AutomationID: a.ID, ExpectedRevision: a.Revision})
			require.NoError(t, err)
			applied, err := st.ReleaseAutomationRun(ctx, claim.ID, "still reserved", now)
			require.NoError(t, err)
			require.False(t, applied)
			deleted, err := st.DeleteSession(ctx, seed.ID)
			require.NoError(t, err)
			require.True(t, deleted)
			if scenario == "transient failure" {
				applied, err := st.ReleaseAutomationRun(ctx, claim.ID, "workspace unavailable", now)
				require.NoError(t, err)
				require.True(t, applied)
			}
			restored, err := svc.Control(ctx, "restore", domain.AutomationControl{Action: domain.AutomationRestore, AutomationID: a.ID, ExpectedRevision: archived.Automation.Revision})
			require.NoError(t, err)
			require.False(t, restored.Automation.Enabled)
			now = now.Add(spawnLease)
			restarted := New(Deps{Store: st, Clock: func() time.Time { return now }})
			require.NoError(t, restarted.Reconcile(ctx))
			_, ok, err = st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
			require.NoError(t, err)
			require.False(t, ok, "restoring a definition must not reauthorize an old request")
			held, _, err := st.GetAutomationRun(ctx, claim.ID)
			require.NoError(t, err)
			require.True(t, held.Held)
			require.Equal(t, domain.AutomationRunPending, held.Status)
			_, err = restarted.Control(ctx, "release", selectedControl(*restored.Automation, held, domain.AutomationRelease))
			require.NoError(t, err)
			next, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, claim.ID, next.ID)
			require.Equal(t, restored.Automation.Revision, *next.Revision)
			applied, err = st.ReleaseAutomationRun(ctx, next.ID, "temporary failure", now)
			require.NoError(t, err)
			require.True(t, applied)
			requeued, _, err := st.GetAutomationRun(ctx, next.ID)
			require.NoError(t, err)
			require.False(t, requeued.Held, "explicit release consumes the archive hold")
		})
	}
}
