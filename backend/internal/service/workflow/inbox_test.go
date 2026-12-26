package workflow

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

func TestInboxPRs(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	st := sqlitetest.MustOpen(t)
	c := &Coordinator{Store: st}
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: now}))
	task, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "lab", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	pr := domain.PullRequest{URL: "https://github.com/example/lab/pull/1", Number: 1, SessionID: task.ID, HeadSHA: "head", UpdatedAt: now,
		CI: domain.CIPassing, Review: domain.ReviewNone, Mergeability: domain.MergeMergeable}
	write := func(comments ...domain.PullRequestComment) {
		t.Helper()
		pr.UpdatedAt = pr.UpdatedAt.Add(time.Second)
		require.NoError(t, st.WriteSCMObservation(ctx, pr, nil, nil, nil, comments, ports.ReviewWriteMerge))
	}
	check := func(t *testing.T, expected ...string) {
		t.Helper()
		rows, more, err := c.Inbox(ctx, false, "", 1)
		require.NoError(t, err)
		require.False(t, more)
		var kinds []string
		for _, row := range rows {
			require.Equal(t, pr.URL, row.PRURL)
			kinds = append(kinds, row.Kind)
		}
		require.Equal(t, expected, kinds)
	}
	t.Run("manual merge returns while the first notification stays unread", func(t *testing.T) {
		write()
		notice := domain.NotificationRecord{ID: "first", SessionID: task.ID, ProjectID: "lab", PRURL: pr.URL, Type: domain.NotificationReadyToMerge,
			Title: "Ready", Status: domain.NotificationUnread, CreatedAt: now}
		_, created, err := st.CreateNotification(ctx, notice)
		require.NoError(t, err)
		require.True(t, created)
		check(t, "merge")
		pr.CI = domain.CIFailing
		write()
		_, err = st.ResolvePRNotifications(ctx, pr.URL, notice.Type, pr.UpdatedAt)
		require.NoError(t, err)
		check(t)
		pr.CI = domain.CIPassing
		write()
		notice.ID = "second"
		existing, created, err := st.CreateNotification(ctx, notice)
		require.NoError(t, err)
		require.False(t, created)
		require.Equal(t, "first", existing.ID)
		require.NotNil(t, existing.ResolvedAt)
		check(t, "merge")
		comment := domain.PullRequestComment{ID: "one", Body: "check", CreatedAt: now, IsBot: true}
		write(comment)
		check(t, "merge")
		comment.File, comment.Line = "route.go", 12
		write(comment)
		check(t)
		comment.Resolved = true
		write(comment)
		check(t, "merge")
		_, err = st.SetTaskAutoMerge(ctx, task.ID, true, 0)
		require.NoError(t, err)
		check(t)
		unread, err := st.CountUnreadNotifications(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 1, unread)
	})
	t.Run("COMMENT review keeps its saved manual policy", func(t *testing.T) {
		pr.Mergeability = domain.MergeBlocked
		write()
		require.NoError(t, st.UpsertReview(ctx, domain.Review{ID: "review", SessionID: task.ID, ProjectID: "lab", Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}))
		run := domain.ReviewRun{ID: "manual", ReviewID: "review", SessionID: task.ID, Harness: domain.ReviewerCodex, PRURL: pr.URL, TargetSHA: pr.HeadSHA,
			Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, GithubReviewID: "comment", AutoInjectReview: false, CreatedAt: now}
		require.NoError(t, st.InsertReviewRun(ctx, run))
		ok, err := st.SetSessionAutoInjectReview(ctx, task.ID, true, now.Add(time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		check(t, "review")
		// A matching provider decision must not double-count the same PR.
		ok, err = st.SetSessionAutoInjectReview(ctx, task.ID, false, now.Add(2*time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		pr.Review = domain.ReviewChangesRequest
		write()
		check(t, "review")
		pr.Review, pr.HeadSHA = domain.ReviewNone, "next"
		write()
		check(t)
		ok, err = st.SetSessionAutoInjectReview(ctx, task.ID, true, now.Add(3*time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		run.ID, run.TargetSHA, run.AutoInjectReview, run.GithubReviewID = "automatic", "next", true, "another"
		require.NoError(t, st.InsertReviewRun(ctx, run))
		check(t)
		write(domain.PullRequestComment{ID: "manual", ReviewID: run.GithubReviewID, CreatedAt: now, Body: "feedback", AutoInjectReview: false})
		check(t, "review")
	})
}
