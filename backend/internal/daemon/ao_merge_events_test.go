package daemon

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/multi"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	scmobserve "github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

type mergeResults struct {
	head, sha string
	mergedAt  time.Time
	reads     []int
	err       error
}

func (r *mergeResults) FetchReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	panic("merge recovery must not fetch reviews")
}

func (r *mergeResults) FetchPullRequests(_ context.Context, refs []ports.SCMPRRef) ([]ports.SCMObservation, error) {
	var rows []ports.SCMObservation
	for _, ref := range refs {
		r.reads = append(r.reads, ref.Number)
		branch := "main"
		if ref.Number == 15 || ref.Number == 16 {
			branch = "release"
		}
		var at time.Time
		if ref.Number == 14 {
			at = r.mergedAt
		}
		rows = append(rows, ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{
			URL:    domain.MergePRLink(ref.Repo.Host+"/"+ref.Repo.Repo, int64(ref.Number)),
			Number: ref.Number, HeadSHA: r.head, Merged: true, MergeCommitSHA: r.sha,
			MergedAtProvider: at, TargetBranch: branch,
		}})
	}
	return rows, r.err
}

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
	now := time.Now().UTC().Add(-72 * time.Hour)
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
	input.RequestID, input.DisplayName = "paused", "Paused"
	paused, err := svc.Create(ctx, input)
	require.NoError(t, err)
	paused, err = svc.Update(ctx, paused.ID, automation.UpdateInput{RequestID: "pause", Enabled: new(false), ExpectedRevision: &paused.Revision})
	require.NoError(t, err)
	seed := domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now}
	task, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	seed.AutomationLaunchCompleted = true
	origin, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	receiptAt := now.Add(4 * time.Second)
	mergedAt := receiptAt.Add(-time.Second)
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
	require.NoError(t, st.FinishAOMerge(ctx, "failed", 12, "failed", "", receiptAt))
	poll(12)
	start("descendant", 13, origin.ID)
	require.NoError(t, st.FinishAOMerge(ctx, "descendant", 13, "merged", sha, receiptAt))
	start("confirmed", 14, task.ID)
	// A terminal PR and an untracked target both need a fresh provider read.
	poll(14)
	require.NoError(t, st.FinishAOMerge(ctx, "confirmed", 14, "merged", "", receiptAt))
	require.NoError(t, st.StartAOMerge(ctx, "untracked", task.ID, []domain.AOMergeLayer{{
		Number: 15, URL: domain.MergePRLink(scope, 15), Repository: scope, Head: head, Branch: "main", Action: "stack", Layer: 2,
	}}, now))
	require.NoError(t, st.FinishAOMerge(ctx, "untracked", 15, "merged", "", receiptAt))
	start("retargeted", 16, task.ID)
	require.NoError(t, st.FinishAOMerge(ctx, "retargeted", 16, "merged", sha, receiptAt))
	poll(16) // the lifecycle row still has the pre-merge branch
	now = receiptAt
	reader := &mergeResults{mergedAt: mergedAt, head: head, sha: sha, err: context.DeadlineExceeded}
	clock := func() time.Time { return now }
	prsvc.NewActionService(prsvc.ActionDeps{Store: st, Reader: reader, Clock: clock}).RecoverAOMerges(ctx)
	require.ElementsMatch(t, []int{13, 14, 15, 16}, reader.reads)
	reader.reads, reader.err = nil, nil
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, st.ReconcileAOMerges(ctx))
		poll(10)
		poll(11)
		poll(12)
		poll(14)
	}
	terminal, ok, err := st.GetPR(ctx, domain.MergePRLink(scope, 14))
	require.NoError(t, err)
	require.True(t, ok && terminal.Merged)
	_, ok, err = st.GetPR(ctx, domain.MergePRLink(scope, 15))
	require.NoError(t, err)
	require.False(t, ok)
	entries, err := st.AOMergeEvents(ctx, scope, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.EqualValues(t, 11, entries[0].Number)
	svc = boot()
	// Subscribe after success but before the missing details arrive.
	input.RequestID = "later"
	input.DisplayName = "Later"
	late, err := svc.Create(ctx, input)
	require.NoError(t, err)
	_, err = svc.Update(ctx, paused.ID, automation.UpdateInput{RequestID: "resume", Enabled: new(true), ExpectedRevision: &paused.Revision})
	require.NoError(t, err)
	actions := prsvc.NewActionService(prsvc.ActionDeps{Store: st, Reader: reader, Clock: clock})
	actions.RecoverAOMerges(ctx)
	require.Empty(t, reader.reads, "restart must respect the prior retry delay")
	now = now.Add(72 * time.Hour)
	actions.RecoverAOMerges(ctx)
	require.ElementsMatch(t, []int{13, 14, 15, 16}, reader.reads)
	start("duplicate", 14, task.ID)
	require.NoError(t, st.FinishAOMerge(ctx, "duplicate", 14, "merged", sha, now))
	actions.RecoverAOMerges(ctx)
	require.ElementsMatch(t, []int{13, 14, 15, 16, 14}, reader.reads)
	require.NoError(t, svc.Tick(ctx, time.Now()))
	checks, _, err := svc.Checks(ctx, a.ID, 0, 20)
	require.NoError(t, err)
	require.Len(t, checks, 5)
	history, _, err := svc.Checks(ctx, late.ID, 0, 20)
	require.NoError(t, err)
	require.Empty(t, history)
	history, _, err = svc.Checks(ctx, paused.ID, 0, 20)
	require.NoError(t, err)
	require.Empty(t, history)
	reasons := map[int64]string{}
	for _, c := range checks {
		require.NotNil(t, c.Event)
		n := *c.Event.Fields["prNumber"].Integer
		reasons[n] = c.Reason
		if n == 15 || n == 16 {
			require.Equal(t, "release", *c.Event.Fields["targetBranch"].Text)
		}
		if n == 15 {
			require.Equal(t, receiptAt, c.Event.OccurredAt)
			require.EqualValues(t, 2, *c.Event.Fields["stackLayer"].Integer)
		}
		if n == 14 {
			require.Equal(t, mergedAt, c.Event.OccurredAt)
			require.NotEmpty(t, c.RunID)
			require.Equal(t, sha, *c.Event.Fields["mergeCommit"].Text)
			require.Equal(t, domain.MergePRLink(scope, n), *c.Event.Fields["prLink"].Text)
			run, ok, err := st.GetAutomationRun(ctx, c.RunID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, c.Event.ID, run.Event.ID)
			require.Equal(t, mergedAt, run.Event.OccurredAt)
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
	require.Equal(t, map[int64]string{11: "uncertain", 13: "origin", 14: "matched", 15: "filter", 16: "filter"}, reasons)
}

// A repository error invalidates the entire GitHub GraphQL response.
// The multi-provider adapter turns this into unfetched rows with no top-level error.
type inaccessibleMergeRepo struct {
	scmobserve.Provider
	batches [][]string
}

func (p *inaccessibleMergeRepo) FetchPullRequests(_ context.Context, refs []ports.SCMPRRef) ([]ports.SCMObservation, error) {
	var names []string
	var rows []ports.SCMObservation
	failed := false
	for _, ref := range refs {
		names = append(names, ref.Repo.Name)
		failed = failed || ref.Repo.Name == "private"
		rows = append(rows, ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{
			URL: ref.URL, Number: ref.Number, HeadSHA: strings.Repeat("a", 40), Merged: true, TargetBranch: "main", MergeCommitSHA: strings.Repeat("b", 40),
		}})
	}
	p.batches = append(p.batches, names)
	if failed {
		return nil, ports.ErrSCMForbidden
	}
	return rows, nil
}

func TestAOMergeRecoveryIsolatesFailedRepository(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	now := time.Now().UTC()
	const bad, good = "github.com/acme/private", "github.com/acme/widgets"
	for _, repo := range []string{bad, good} {
		require.NoError(t, st.StartAOMerge(ctx, repo, "owner", []domain.AOMergeLayer{{
			Repository: repo, URL: domain.MergePRLink(repo, 42), Number: 42, Head: strings.Repeat("a", 40), Branch: "main", Action: "direct",
		}}, now))
		require.NoError(t, st.FinishAOMerge(ctx, repo, 42, "merged", "", now))
	}
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	defer st.Close()
	provider := &inaccessibleMergeRepo{}
	reader := multi.New(multi.NamedProvider{Key: "github", Provider: provider})
	actions := prsvc.NewActionService(prsvc.ActionDeps{Store: st, Reader: reader, Clock: func() time.Time { return now }})
	actions.RecoverAOMerges(ctx)
	require.Len(t, provider.batches, 1)
	require.ElementsMatch(t, []string{"private", "widgets"}, provider.batches[0])
	now = now.Add(10 * time.Second)
	actions.RecoverAOMerges(ctx)
	stream := automations.AOMerges{Scope: good, Store: st}
	page, err := stream.Poll(ctx, "0", 10)
	require.NoError(t, err)
	require.Len(t, page.Events, 1)
	require.Equal(t, strings.Repeat("b", 40), *page.Events[0].Fields["mergeCommit"].Text)
	now = now.Add(20 * time.Second)
	actions.RecoverAOMerges(ctx)
	page, err = stream.Poll(ctx, page.NextCursor, 10)
	require.NoError(t, err)
	require.Empty(t, page.Events)
	rows, err := st.AOMergeEvents(ctx, bad, 0, 10)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.ElementsMatch(t, [][]string{{"private"}, {"widgets"}, {"private"}}, provider.batches[1:])
}
