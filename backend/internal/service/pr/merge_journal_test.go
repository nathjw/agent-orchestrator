package pr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

type journalMerger struct {
	err   error
	after func()
}

func (m journalMerger) MergePullRequest(context.Context, ports.SCMMergeRequest) (ports.SCMMergeResult, error) {
	if m.after != nil {
		m.after()
	}
	return ports.SCMMergeResult{MergeCommitSHA: headC}, m.err
}

func TestAOMergeRecordsActionsBeforeLocalPRWrite(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"direct", nil, 1}, {"automatic", nil, 1}, {"lost", context.DeadlineExceeded, 1}, {"refused", ports.ErrSCMHeadChanged, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := sqlitetest.Open(t.TempDir())
			require.NoError(t, err)
			defer st.Close()
			pr, reader := mergeableActionFixture()
			reader.observation.PR.TargetBranch = "main"
			reader.observation.PR.Title = "token=secret"
			svc := NewActionService(ActionDeps{Store: &fakeActionStore{pr: pr, ok: true}, Reader: reader, Merger: journalMerger{err: tc.err, after: func() {
				reader.observation.PR.Merged = true
				reader.observation.PR.MergeCommitSHA = headC
				reader.observation.PR.TargetBranch = "release"
			}}, MergeWriter: &fakeActionWriter{writeErr: errors.New("interrupted")}})
			svc.journal = st
			req := MergeRequest{PRURL: pr.URL, PRID: "42", ExpectedHeadSHA: pr.HeadSHA}
			if tc.name == "automatic" {
				req.BeforeMerge = func(context.Context) error { return nil }
			}
			_, err = svc.Merge(ctx, req)
			require.ErrorIs(t, err, tc.err)
			// Even after a lost response a later observation cannot supply attribution.
			svc.RecoverAOMerges(ctx)
			rows, err := st.AOMergeEvents(ctx, "github.com/acme/widgets", 0, 10)
			require.NoError(t, err)
			require.Len(t, rows, tc.want)
			if tc.want == 0 {
				return
			}
			require.NotContains(t, rows[0].Title, "secret")
			if tc.err != nil {
				require.Empty(t, rows[0].Commit)
			} else {
				require.Equal(t, "release", rows[0].Branch)
				require.Equal(t, domain.WorkflowBranchDigest("release"), rows[0].BranchDigest)
				require.Equal(t, headC, rows[0].Commit)
				require.Equal(t, tc.name, rows[0].Action)
			}
		})
	}
}

func TestAOMergeReceiptRequiresMatchingProviderEvidence(t *testing.T) {
	ctx := t.Context()
	st, err := sqlitetest.Open(t.TempDir())
	require.NoError(t, err)
	defer st.Close()
	pr, reader := mergeableActionFixture()
	reader.observation.PR.TargetBranch = "main"
	now := time.Unix(100, 0)
	svc := NewActionService(ActionDeps{
		Store: &fakeActionStore{pr: pr, ok: true}, Reader: reader, Clock: func() time.Time { return now },
		Merger: journalMerger{after: func() {
			reader.observation.PR.Merged = true
			reader.observation.PR.MergeCommitSHA = headB // the receipt says headC
		}},
	})
	svc.journal = st
	_, err = svc.Merge(ctx, MergeRequest{PRURL: pr.URL, PRID: "42", ExpectedHeadSHA: pr.HeadSHA})
	require.NoError(t, err)
	const scope = "github.com/acme/widgets"
	assertPending := func() {
		t.Helper()
		rows, err := st.AOMergeEvents(ctx, scope, 0, 10)
		require.NoError(t, err)
		require.Empty(t, rows)
	}
	assertPending()
	reader.observation.PR.MergeCommitSHA = headC
	valid := reader.observation
	for i, delay := range []int{10, 20, 40, 80, 160, 300, 300} {
		now = now.Add(time.Duration(delay-1) * time.Second)
		reader.observation = valid
		svc.RecoverAOMerges(ctx)
		assertPending()
		now = now.Add(time.Second)
		switch i {
		case 0:
			reader.observation.PR.Number++
		case 1:
			reader.observation.PR.URL = "https://github.com/other/widgets/pull/42"
		case 2:
			reader.observation.PR.HeadSHA = headB
		case 3:
			reader.observation.PR.TargetBranch = ""
		case 4:
			reader.observation.PR.Merged = false
		case 5:
			reader.observation.Fetched = false
		}
		svc.RecoverAOMerges(ctx)
	}
	rows, err := st.AOMergeEvents(ctx, scope, 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, headC, rows[0].Commit)
}

func TestAOMergeStackPartialConfirmation(t *testing.T) {
	ctx := t.Context()
	st, err := sqlitetest.Open(t.TempDir())
	require.NoError(t, err)
	defer st.Close()
	f := newStackFixture(2)
	f.svc.journal = st
	f.stacker.onMerge = func() {
		for n, obs := range f.reader.byNumber {
			obs.PR.Merged = true
			obs.PR.MergeCommitSHA = headC
			obs.PR.TargetBranch = "main"
			obs.PR.MergedAtProvider = time.Unix(99, 0)
			if n == 2 {
				obs.PR.HeadSHA = headA
				obs.PR.MergedAtProvider = time.Unix(101, 0)
			}
			f.reader.byNumber[n] = obs
		}
	}
	_, err = f.svc.MergeStack(ctx, StackMergeRequest{PRID: "2", PRURL: "https://github.com/acme/widgets/pull/2", ExpectedHeads: headsThrough(1, 2)})
	require.NoError(t, err)
	rows, err := st.AOMergeEvents(ctx, "github.com/acme/widgets", 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, rows[0].Layer)
	require.Empty(t, rows[0].Commit, "lower layer merged externally while AO was checking the target")
	require.Equal(t, "main", rows[0].Branch)
	require.Equal(t, "stack", rows[0].Action)
	target := f.reader.byNumber[2]
	target.PR.HeadSHA = headB
	f.reader.byNumber[2] = target
	f.svc.clock = func() time.Time { return time.Unix(110, 0) }
	for range 2 {
		f.svc.RecoverAOMerges(ctx)
	}
	rows, err = st.AOMergeEvents(ctx, "github.com/acme/widgets", 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.EqualValues(t, 2, rows[1].Layer)
	require.Equal(t, headC, rows[1].Commit)
}

func TestAOMergeDoesNotSubmitWithoutJournalOrConsent(t *testing.T) {
	for _, denied := range []bool{false, true} {
		st, err := sqlitetest.Open(t.TempDir())
		require.NoError(t, err)
		pr, reader := mergeableActionFixture()
		reader.observation.PR.TargetBranch = "main"
		svc := NewActionService(ActionDeps{Store: &fakeActionStore{pr: pr, ok: true}, Reader: reader, Merger: reader})
		svc.journal = st
		req := MergeRequest{PRURL: pr.URL, PRID: "42", ExpectedHeadSHA: pr.HeadSHA}
		if denied {
			req.BeforeMerge = func(context.Context) error { return ErrPRPreconditions }
		} else {
			require.NoError(t, st.Close())
		}
		_, err = svc.Merge(t.Context(), req)
		require.Error(t, err)
		require.Zero(t, reader.mergeCalls)
		if denied {
			err = st.ReconcileAOMerges(t.Context())
			require.NoError(t, err)
			rows, err := st.AOMergeEvents(t.Context(), "github.com/acme/widgets", 0, 10)
			require.NoError(t, err)
			require.Empty(t, rows)
			require.NoError(t, st.Close())
		}
	}
}

func TestAOMergeLongGitLabPath(t *testing.T) {
	ctx := t.Context()
	st, err := sqlitetest.Open(t.TempDir())
	require.NoError(t, err)
	defer st.Close()
	pr, reader := mergeableActionFixture()
	pr.Provider, pr.Host, pr.Repo = "gitlab", "gitlab.com", strings.Repeat("nested-group/", 11)+"widgets"
	pr.URL = "https://" + pr.Host + "/" + pr.Repo + "/-/merge_requests/42"
	reader.observation.PR.URL = pr.URL
	reader.observation.PR.TargetBranch = "main"
	svc := NewActionService(ActionDeps{Store: &fakeActionStore{pr: pr, ok: true}, Reader: reader, Merger: journalMerger{after: func() {
		reader.observation.PR.Merged = true
		reader.observation.PR.MergeCommitSHA = headC
	}}})
	svc.journal = st
	_, err = svc.Merge(ctx, MergeRequest{PRURL: pr.URL, PRID: "42", ExpectedHeadSHA: pr.HeadSHA})
	require.NoError(t, err)
	rows, err := st.AOMergeEvents(ctx, pr.Host+"/"+pr.Repo, 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, headC, rows[0].Commit)
}
