package automation

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

func revisionFixture(t *testing.T, now *time.Time) (*Service, *sqlite.Store, *recordingSpawner) {
	t.Helper()
	st := sqlitetest.MustOpen(t)
	require.NoError(t, st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "scheduled", Path: t.TempDir(), RegisteredAt: *now}))
	spawner := &recordingSpawner{store: newSchedulerStore(), provision: domain.SessionProvisionProvisioning}
	svc := New(Deps{Store: st, Spawner: spawner, Clock: func() time.Time { return *now }})
	return svc, st, spawner
}

// Place a tick or another save exactly between the PATCH read and its SQL write.
type interleavedStore struct {
	Store
	beforeSave func()
}

func (s interleavedStore) UpdateAutomation(ctx context.Context, rec domain.Automation, next *time.Time) (domain.Automation, bool, error) {
	s.beforeSave()
	return s.Store.UpdateAutomation(ctx, rec, next)
}

func TestAutomationConcurrentSavesAndTicks(t *testing.T) {
	for _, scenario := range []string{"save", "tick", "tick during reschedule"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
			svc, st, _ := revisionFixture(t, &now)
			a, err := svc.Create(ctx, intentInput())
			require.NoError(t, err)
			now = a.NextRunAt
			edit := New(Deps{Clock: svc.clock, Store: interleavedStore{Store: st, beforeSave: func() {
				if scenario == "save" {
					winner := "winner"
					_, err := svc.Update(ctx, a.ID, UpdateInput{Prompt: &winner, ExpectedRevision: &a.Revision})
					require.NoError(t, err)
					// The cursor still matches, but the due scan read an obsolete version.
					require.NoError(t, svc.materializeDefinition(ctx, st, a, now))
					return
				}
				require.NoError(t, svc.Reconcile(ctx))
				ticked, err := svc.Get(ctx, a.ID)
				require.NoError(t, err)
				require.Equal(t, a.Revision, ticked.Revision)
				require.Equal(t, a.UpdatedAt, ticked.UpdatedAt)
			}}})
			prompt := "second"
			patch := UpdateInput{ExpectedRevision: &a.Revision, Prompt: &prompt}
			if scenario == "tick during reschedule" {
				rule := "FREQ=HOURLY"
				patch.RRule = &rule
			}
			saved, saveErr := edit.Update(ctx, a.ID, patch)
			got, err := svc.Get(ctx, a.ID)
			require.NoError(t, err)
			switch scenario {
			case "save":
				require.True(t, isAPIError(saveErr, apierr.KindConflict))
				require.Equal(t, "winner", got.Prompt)
				require.Nil(t, got.LatestRun)
				require.Equal(t, a.NextRunAt, got.NextRunAt)
			case "tick", "tick during reschedule":
				if scenario == "tick" {
					require.NoError(t, saveErr)
					require.Equal(t, got, saved)
					require.Equal(t, prompt, got.Prompt)
				} else {
					require.True(t, isAPIError(saveErr, apierr.KindConflict))
					require.Equal(t, a.Prompt, got.Prompt)
				}
				require.Equal(t, now, *got.LastRunAt)
				require.Equal(t, now.AddDate(0, 0, 1), got.NextRunAt)
				require.Equal(t, a.Revision, *got.LatestRun.Revision)
			}
			versions, err := svc.Versions(ctx, a.ID, 0, 10)
			require.NoError(t, err)
			require.Len(t, versions.Items, int(got.Revision))
		})
	}
}

func TestAutomationDispatchUsesSnapshotAndCurrentGates(t *testing.T) {
	for _, scenario := range []string{"edit", "disable", "archive", "delete"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
			svc, st, spawner := revisionFixture(t, &now)
			input := intentInput()
			input.Harness, input.Model, input.Mode, input.Effort = domain.HarnessCodex, "model", "agent", "high"
			a, err := svc.Create(ctx, input)
			require.NoError(t, err)
			now = a.NextRunAt
			require.NoError(t, svc.Reconcile(ctx))
			if scenario == "edit" {
				// Even a save before the claim must not retarget the pending occurrence.
				prompt := "new pending prompt"
				_, err = svc.Update(ctx, a.ID, UpdateInput{Prompt: &prompt})
				require.NoError(t, err)
			}
			run, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, a.Revision, *run.Revision)
			switch scenario {
			case "edit":
				name, prompt, kind, harness := "edited", "changed", domain.KindOrchestrator, domain.HarnessClaudeCode
				_, err = svc.Update(ctx, a.ID, UpdateInput{DisplayName: &name, Prompt: &prompt, Kind: &kind, Harness: &harness})
			case "disable":
				enabled := false
				_, err = svc.Update(ctx, a.ID, UpdateInput{Enabled: &enabled})
			case "archive":
				_, err = st.ArchiveProject(ctx, "scheduled", now)
			case "delete":
				err = svc.Delete(ctx, a.ID)
			}
			require.NoError(t, err)
			if scenario != "edit" {
				_, _, err = st.CreateAutomationSession(ctx, domain.SessionRecord{ProjectID: a.ProjectID, AutomationRunID: &run.ID})
				require.ErrorIs(t, err, domain.ErrSessionChanged)
			}
			require.NoError(t, svc.dispatch(ctx, st, run, now))
			if scenario != "edit" {
				require.Empty(t, spawner.calls)
				return
			}
			require.Len(t, spawner.calls, 1)
			cfg := spawner.calls[0]
			require.Equal(t, a.Prompt, cfg.Prompt)
			require.Equal(t, a.DisplayName, cfg.DisplayName)
			require.Equal(t, a.Kind, cfg.Kind)
			require.Equal(t, a.Harness, cfg.Harness)
			require.Equal(t, a.Model, cfg.AgentConfig.Model)
			require.Equal(t, a.Mode, cfg.AgentConfig.Mode)
			require.Equal(t, a.Effort, cfg.AgentConfig.Effort)
		})
	}
}

func TestAutomationPreviewMatchesTicksAcrossDST(t *testing.T) {
	for _, tc := range []struct {
		name, now, cron string
		want            []string
	}{
		{"spring gap", "2026-03-07T06:00:00Z", "30 2 * * *", []string{"2026-03-07T07:30:00Z", "2026-03-09T06:30:00Z", "2026-03-10T06:30:00Z"}},
		{"autumn fold", "2026-10-31T04:00:00Z", "30 1 * * *", []string{"2026-10-31T05:30:00Z", "2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			now, err := time.Parse(time.RFC3339, tc.now)
			require.NoError(t, err)
			svc, st, spawner := revisionFixture(t, &now)
			zone, count := "America/New_York", len(tc.want)
			preview, err := svc.Preview(ctx, PreviewInput{Cron: &tc.cron, Timezone: &zone, Count: &count})
			require.NoError(t, err)
			require.Equal(t, now.Add(time.Minute), preview.Anchor)
			require.Len(t, preview.NextRuns, count)
			require.Empty(t, spawner.calls)
			page, err := svc.List(ctx, domain.AutomationFilter{})
			require.NoError(t, err)
			require.Empty(t, page.Items)
			input := intentInput()
			input.RRule, input.Timezone = preview.RRuleText, preview.Timezone
			a, err := svc.Create(ctx, input)
			require.NoError(t, err)
			require.Equal(t, preview.NextRuns[0], a.NextRunAt)
			for i, instant := range preview.NextRuns {
				require.Equal(t, tc.want[i], instant.Format(time.RFC3339))
				now = instant
				require.NoError(t, svc.Tick(ctx, now))
				got, err := svc.Get(ctx, a.ID)
				require.NoError(t, err)
				require.Equal(t, instant, *got.LastRunAt)
				require.Equal(t, instant, got.LatestRun.ScheduledFor)
				require.Equal(t, a.Revision, *got.LatestRun.Revision)
			}
			runs, err := st.ListAutomationRuns(ctx, domain.AutomationRunFilter{AutomationID: a.ID, Limit: 10})
			require.NoError(t, err)
			require.Len(t, runs.Items, count)
		})
	}
}

func TestAutomationPreviewPartialEditsAndResume(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
	svc, _, spawner := revisionFixture(t, &now)
	a, err := svc.Create(ctx, intentInput())
	require.NoError(t, err)
	disabled := false
	rule := "FREQ=DAILY;INTERVAL=2;BYHOUR=9;BYMINUTE=0;BYSECOND=0"
	preview, err := svc.Preview(ctx, PreviewInput{AutomationID: a.ID, RRule: &rule})
	require.NoError(t, err)
	saved, err := svc.Update(ctx, a.ID, UpdateInput{RRule: &rule, Enabled: &disabled})
	require.NoError(t, err)
	require.Equal(t, preview.RRuleText, saved.RRuleText)
	require.Equal(t, preview.NextRunAt, saved.NextRunAt)
	now = now.AddDate(0, 0, 5)
	zone := "America/New_York"
	preview, err = svc.Preview(ctx, PreviewInput{AutomationID: a.ID, Timezone: &zone})
	require.NoError(t, err)
	require.Equal(t, "2026-03-12T13:00:00Z", preview.NextRuns[0].Format(time.RFC3339))
	require.Equal(t, "2026-03-06T13:01:00Z", preview.Anchor.Format(time.RFC3339))
	rebase, err := svc.Update(ctx, a.ID, UpdateInput{Timezone: &zone})
	require.NoError(t, err)
	require.Equal(t, preview.RRuleText, rebase.RRuleText)
	require.Equal(t, preview.NextRuns[0], rebase.NextRunAt)
	now = now.AddDate(0, 0, 7)
	preview, err = svc.Preview(ctx, PreviewInput{AutomationID: a.ID})
	require.NoError(t, err)
	enabled := true
	resumed, err := svc.Update(ctx, a.ID, UpdateInput{Enabled: &enabled})
	require.NoError(t, err)
	require.Equal(t, rebase.RRuleText, resumed.RRuleText)
	require.Equal(t, preview.NextRuns[0], resumed.NextRunAt)
	require.Equal(t, "2026-03-18T13:00:00Z", resumed.NextRunAt.Format(time.RFC3339))
	require.NoError(t, svc.Tick(ctx, now))
	require.Empty(t, spawner.calls)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Empty(t, runs.Items)
}

func TestAutomationUnchangedScheduleKeepsAnchor(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
	svc, _, _ := revisionFixture(t, &now)
	for _, input := range []CreateInput{
		{ProjectID: "scheduled", DisplayName: "Interval", Kind: domain.KindWorker, Prompt: "Review", Timezone: "UTC", RRule: "FREQ=MINUTELY;INTERVAL=13"},
		{ProjectID: "scheduled", DisplayName: "Weekdays", Kind: domain.KindWorker, Prompt: "Review", Timezone: "UTC", Cron: "0 9 * * 1-5"},
	} {
		a, err := svc.Create(ctx, input)
		require.NoError(t, err)
		now = now.Add(18 * time.Minute)
		name := "Edited"
		patch := UpdateInput{DisplayName: &name, Timezone: &input.Timezone}
		if input.Cron != "" {
			patch.Cron = &input.Cron
		} else {
			patch.RRule = &input.RRule
		}
		got, err := svc.Update(ctx, a.ID, patch)
		require.NoError(t, err)
		require.Equal(t, a.RRuleText, got.RRuleText)
		require.Equal(t, a.NextRunAt, got.NextRunAt)
		again, err := svc.Update(ctx, a.ID, patch)
		require.NoError(t, err)
		require.Equal(t, got.Revision, again.Revision)
	}
}

func TestAutomationArchivedTicksBoundCatchupOnRestore(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	svc, st, spawner := revisionFixture(t, &now)
	input := intentInput()
	input.RRule = "FREQ=MINUTELY"
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	now = a.NextRunAt
	due, err := st.ListDueAutomations(ctx, now, 1)
	require.NoError(t, err)
	require.Len(t, due, 1)
	archived, err := st.ArchiveProject(ctx, "scheduled", now)
	require.NoError(t, err)
	require.True(t, archived)
	// The project was archived between the due scan and the write transaction.
	require.NoError(t, svc.materializeDefinition(ctx, st, due[0], now))
	for range 10 {
		now = now.Add(time.Minute)
		require.NoError(t, svc.Tick(ctx, now))
	}
	require.Empty(t, spawner.calls)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Zero(t, runs.Total)
	due, err = st.ListDueAutomations(ctx, now, 1)
	require.NoError(t, err)
	require.Empty(t, due)
	paused, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, a, paused)

	restored, err := st.RestoreProject(ctx, "scheduled")
	require.NoError(t, err)
	require.True(t, restored)
	require.NoError(t, svc.Tick(ctx, now))
	runs, err = svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.EqualValues(t, catchupLimit, runs.Total)
	require.Len(t, spawner.calls, 1)
	resumed, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, now.Add(time.Minute), resumed.NextRunAt)
}

func TestStandaloneRequestRaces(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	svc := New(Deps{Store: st, Agents: testScheduledAgents{}})
	input := CreateInput{Target: domain.AutomationStandalone, ApprovalMode: domain.PermissionModeBypassPermissions, RequestID: "once", DisplayName: "Daily", Prompt: "hello", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, AccountID: "test", Model: "one", Effort: "low", RRule: "FREQ=MINUTELY", Timezone: "UTC"}
	type result struct {
		a   domain.Automation
		err error
	}
	results := make(chan result, 8)
	for range 8 {
		go func() { a, err := svc.Create(ctx, input); results <- result{a, err} }()
	}
	first := <-results
	require.NoError(t, first.err)
	for range 7 {
		r := <-results
		require.NoError(t, r.err)
		require.Equal(t, first.a, r.a)
	}
	for _, key := range []string{"left", "right"} {
		for range 4 {
			go func() {
				a, err := svc.Update(ctx, first.a.ID, UpdateInput{RequestID: key, ExpectedRevision: &first.a.Revision, Prompt: &key})
				results <- result{a, err}
			}()
		}
	}
	wins := 0
	var winner string
	for range 8 {
		r := <-results
		if r.err != nil {
			require.True(t, isAPIError(r.err, apierr.KindConflict))
			continue
		}
		wins++
		if winner == "" {
			winner = r.a.Prompt
		}
		require.Equal(t, winner, r.a.Prompt)
		require.EqualValues(t, 2, r.a.Revision)
	}
	require.Equal(t, 4, wins)
	page, err := svc.Versions(ctx, first.a.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
}

type testScheduledAgents struct{ available *bool }

func (a testScheduledAgents) AutomationAgent(_ context.Context, _ domain.ProjectID, h domain.AgentHarness) domain.AutomationAgent {
	return domain.AutomationAgent{Harness: h, ApprovalModes: []domain.PermissionMode{domain.PermissionModeDefault}}
}
func (a testScheduledAgents) ValidateAutomationAgent(_ context.Context, r domain.Automation) error {
	return nil
}
