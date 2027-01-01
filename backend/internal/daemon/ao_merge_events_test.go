package daemon

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

func TestAOMergeJournalAcrossRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, st.Close()) }()
	boot := func() *automation.Service {
		sessions := standaloneSessions(st, dir, scheduledDriver{generate: func(context.Context, ports.ChatStartConfig, string) (string, error) { return "done", nil }})
		require.NoError(t, sessions.manager.ReconcileBackground(ctx))
		c, cancel := context.WithCancel(ctx)
		svc, done := startAutomations(c, "test", st, sessions.Service, automations.Config{Logger: slog.Default()}, nil, sessions.manager)
		cancel()
		<-done
		return svc
	}
	now := time.Now().UTC()
	const scope = "github.com/acme/widgets"
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: now, RepoOriginURL: "git@github.com:Acme/Widgets.git"}))
	svc := boot()
	catalog, err := svc.EventCatalog(ctx)
	require.NoError(t, err)
	var spec domain.EventSource
	for _, entry := range catalog {
		if entry.Source.ID == domain.AOMergeSource {
			spec = entry.Source
		}
	}
	require.Equal(t, scope, spec.Scope)
	input := standaloneInput()
	input.RRule, input.Timezone = "", ""
	input.Trigger = &domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: scope, Permission: spec.Permission, Match: "all", Filters: []domain.EventPredicate{{Field: "targetBranch", Operator: "equals", Value: domain.EventValue{Text: new("main")}}}}
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	decisions, err := svc.PreviewEvents(*a.Trigger, a.ID, spec.Examples)
	require.NoError(t, err)
	require.Equal(t, []domain.EventDecision{{Matched: true, Reason: "matched"}, {Reason: "required"}, {Reason: "filter"}, {Reason: "uncertain"}}, decisions)
	seed := domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now}
	task, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	seed.AutomationLaunchCompleted = true
	origin, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	head, sha := strings.Repeat("a", 40), strings.Repeat("b", 40)
	start := func(key string, n int64, owner domain.SessionID) {
		require.NoError(t, st.StartAOMerge(ctx, key, owner, []domain.AOMergeLayer{{Number: n, URL: domain.MergePRLink(scope, n), Repository: scope, Head: head, Branch: "main", Action: "direct"}}, now))
	}
	poll := func(n int64) {
		pr := domain.PullRequest{URL: domain.MergePRLink(scope, n), SessionID: task.ID, Number: int(n), Provider: "github", Host: "github.com", Repo: "acme/widgets", HeadSHA: head, TargetBranch: "main", Merged: true, MergeCommitSHA: sha, UpdatedAt: now, ObservedAt: now}
		require.NoError(t, st.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
	}
	poll(10) // externally merged
	start("lost", 11, task.ID)
	poll(11)
	start("failed", 12, task.ID)
	require.NoError(t, st.FinishAOMerge(ctx, "failed", "failed", ""))
	poll(12)
	start("descendant", 13, origin.ID)
	require.NoError(t, st.FinishAOMerge(ctx, "descendant", "merged", sha))
	start("confirmed", 14, task.ID)
	// The SCM write beat the response. Restart before recording its commit.
	poll(14)
	require.NoError(t, st.FinishAOMerge(ctx, "confirmed", "merged", ""))
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	for range 2 {
		_, err = st.ReconcileAOMerges(ctx)
		require.NoError(t, err)
		poll(10)
		poll(11)
		poll(12)
		poll(14)
	}
	start("duplicate", 14, task.ID)
	require.NoError(t, st.FinishAOMerge(ctx, "duplicate", "merged", sha))
	svc = boot()
	input.RequestID = "later"
	input.DisplayName = "Later"
	late, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, time.Now()))
	checks, _, err := svc.Checks(ctx, a.ID, 0, 20)
	require.NoError(t, err)
	require.Len(t, checks, 3)
	history, _, err := svc.Checks(ctx, late.ID, 0, 20)
	require.NoError(t, err)
	require.Empty(t, history)
	reasons := map[int64]string{}
	for _, c := range checks {
		require.NotNil(t, c.Event)
		n := *c.Event.Fields["prNumber"].Integer
		reasons[n] = c.Reason
		if n == 14 {
			require.NotEmpty(t, c.RunID)
			require.Equal(t, sha, *c.Event.Fields["mergeCommit"].Text)
			require.Equal(t, domain.MergePRLink(scope, n), *c.Event.Fields["prLink"].Text)
			run, ok, err := st.GetAutomationRun(ctx, c.RunID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, c.Event.ID, run.Event.ID)
			require.Eventually(t, func() bool {
				if err := svc.Tick(ctx, time.Now()); err != nil {
					return false
				}
				r, ok, err := st.GetAutomationRun(ctx, c.RunID)
				return err == nil && ok && r.Status == domain.AutomationRunCompleted
			}, 3*time.Second, 10*time.Millisecond)
		} else {
			require.Empty(t, c.RunID)
		}
	}
	require.Equal(t, map[int64]string{11: "uncertain", 13: "origin", 14: "matched"}, reasons)
}
