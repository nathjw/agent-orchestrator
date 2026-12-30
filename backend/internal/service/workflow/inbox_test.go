package workflow

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/stretchr/testify/require"
)

func inboxPRFixture(t *testing.T, now time.Time) (*store.Store, *domain.PullRequest, func(...domain.PullRequestComment), func(...string)) {
	t.Helper()
	ctx := t.Context()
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
	check := func(expected ...string) {
		t.Helper()
		rows, more, _, err := c.Inbox(ctx, false, "", 1)
		require.NoError(t, err)
		require.False(t, more)
		var kinds []string
		for _, row := range rows {
			require.Equal(t, pr.URL, row.PRURL)
			kinds = append(kinds, row.Kind)
		}
		require.Equal(t, expected, kinds)
	}
	return st, &pr, write, check
}

func TestInboxPRs(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	t.Run("external COMMENT and author replies", func(t *testing.T) {
		st, pr, write, check := inboxPRFixture(t, now)
		ctx := t.Context()
		pr.Author = "Lead"
		comment := domain.PullRequestComment{ID: "outside", ThreadID: "thread", ReviewID: "external", Author: "Ada",
			File: "route.go", Line: 12, CreatedAt: now, Body: "Please check", AutoInjectReview: false}
		write(comment)
		check("review")
		pr.Review, pr.Mergeability = domain.ReviewApproved, domain.MergeBlocked
		write(comment)
		check("review")
		pr.Draft, pr.Mergeability = true, domain.MergeMergeable
		write(comment)
		check("review")
		require.NoError(t, st.MarkPRReviewThreadResolved(ctx, pr.URL, comment.ThreadID))
		check()
		pr.Draft = false
		write()
		check("merge")
		// Retain the original thread order even when its first comment is resolved.
		reply := comment
		reply.ID, reply.Author, reply.CreatedAt = "reply", "@LEAD", now.Add(time.Second)
		comment.Resolved = true
		write(comment, reply)
		check()
		require.NoError(t, st.MarkPRReviewThreadResolved(ctx, pr.URL, comment.ThreadID))
	})
	t.Run("manual verdict survives another reviewer's automatic feedback", func(t *testing.T) {
		st, pr, _, check := inboxPRFixture(t, now)
		ctx := t.Context()
		pr.Review = domain.ReviewChangesRequest
		a := domain.PullRequestReview{ID: "a", Author: "Ada", State: domain.ReviewChangesRequest, SubmittedAt: now, TargetSHA: pr.HeadSHA}
		b := domain.PullRequestReview{ID: "b", Author: "Bea", State: domain.ReviewChangesRequest, SubmittedAt: now.Add(time.Second), TargetSHA: pr.HeadSHA, AutoInjectReview: true}
		observe := func(reviews ...domain.PullRequestReview) {
			t.Helper()
			require.NoError(t, st.WriteSCMObservation(ctx, *pr, nil, reviews, nil, nil, ports.ReviewWriteMerge))
		}
		observe(a)
		check("review")
		ok, err := st.SetSessionAutoInjectReview(ctx, pr.SessionID, true, now.Add(time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		a.AutoInjectReview = true
		observe(a, b)
		check("review")
		pr.Draft = true
		observe(a, b)
		check("review")
		a.ID, a.State, a.SubmittedAt = "c", domain.ReviewApproved, now.Add(2*time.Second)
		observe(a)
		check()
	})
	t.Run("manual merge returns while the first notification stays unread", func(t *testing.T) {
		st, pr, write, check := inboxPRFixture(t, now)
		ctx := t.Context()
		write()
		notice := domain.NotificationRecord{ID: "first", SessionID: pr.SessionID, ProjectID: "lab", PRURL: pr.URL, Type: domain.NotificationReadyToMerge,
			Title: "Ready", Status: domain.NotificationUnread, CreatedAt: now}
		_, created, err := st.CreateNotification(ctx, notice)
		require.NoError(t, err)
		require.True(t, created)
		check("merge")
		pr.CI = domain.CIFailing
		write()
		_, err = st.ResolvePRNotifications(ctx, pr.URL, notice.Type, pr.UpdatedAt)
		require.NoError(t, err)
		check()
		pr.CI = domain.CIPassing
		write()
		notice.ID = "second"
		existing, created, err := st.CreateNotification(ctx, notice)
		require.NoError(t, err)
		require.False(t, created)
		require.Equal(t, "first", existing.ID)
		require.NotNil(t, existing.ResolvedAt)
		check("merge")
		comment := domain.PullRequestComment{ID: "one", Body: "check", CreatedAt: now, IsBot: true, AutoInjectReview: true}
		write(comment)
		check("merge")
		comment.File, comment.Line = "route.go", 12
		write(comment)
		check()
		comment.Resolved = true
		write(comment)
		check("merge")
		_, err = st.SetTaskAutoMerge(ctx, pr.SessionID, true, 0)
		require.NoError(t, err)
		check()
		unread, err := st.CountUnreadNotifications(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 1, unread)
	})
	t.Run("COMMENT review keeps its saved manual policy", func(t *testing.T) {
		st, pr, write, check := inboxPRFixture(t, now)
		ctx := t.Context()
		pr.Mergeability = domain.MergeBlocked
		write()
		require.NoError(t, st.UpsertReview(ctx, domain.Review{ID: "review", SessionID: pr.SessionID, ProjectID: "lab", Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}))
		run := domain.ReviewRun{ID: "manual", ReviewID: "review", SessionID: pr.SessionID, Harness: domain.ReviewerCodex, PRURL: pr.URL, TargetSHA: pr.HeadSHA,
			Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested, GithubReviewID: "comment", AutoInjectReview: false, CreatedAt: now}
		require.NoError(t, st.InsertReviewRun(ctx, run))
		ok, err := st.SetSessionAutoInjectReview(ctx, pr.SessionID, true, now.Add(time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		check("review")
		pr.Draft = true
		write()
		check("review")
		// A matching provider decision must not double-count the same PR.
		ok, err = st.SetSessionAutoInjectReview(ctx, pr.SessionID, false, now.Add(2*time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		pr.Review = domain.ReviewChangesRequest
		write()
		check("review")
		pr.Review, pr.HeadSHA = domain.ReviewNone, "next"
		write()
		check()
		ok, err = st.SetSessionAutoInjectReview(ctx, pr.SessionID, true, now.Add(3*time.Second))
		require.NoError(t, err)
		require.True(t, ok)
		run.ID, run.TargetSHA, run.AutoInjectReview, run.GithubReviewID = "automatic", "next", true, "another"
		require.NoError(t, st.InsertReviewRun(ctx, run))
		check()
		write(domain.PullRequestComment{ID: "manual", ReviewID: run.GithubReviewID, CreatedAt: now, Body: "feedback", AutoInjectReview: false})
		check("review")
	})
}
