package pr

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

type journalMerger struct{ err error }

func (m journalMerger) MergePullRequest(context.Context, ports.SCMMergeRequest) (ports.SCMMergeResult, error) {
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
			reader.observation.PR.TargetBranch = "release"
			reader.observation.PR.Title = "token=secret"
			svc := NewActionService(ActionDeps{Store: &fakeActionStore{pr: pr, ok: true}, Reader: reader, Merger: journalMerger{tc.err}, MergeWriter: &fakeActionWriter{writeErr: errors.New("interrupted")}})
			svc.journal = st
			req := MergeRequest{PRURL: pr.URL, PRID: "42", ExpectedHeadSHA: pr.HeadSHA}
			if tc.name == "automatic" {
				req.BeforeMerge = func(context.Context) error { return nil }
			}
			_, err = svc.Merge(ctx, req)
			require.ErrorIs(t, err, tc.err)
			// Even after a lost response a later observation cannot supply attribution.
			require.NoError(t, st.CompleteAOMerge(ctx, pr.URL, pr.HeadSHA, 42, headC))
			rows, err := st.AOMergeEvents(ctx, "github.com/acme/widgets", 0, 10)
			require.NoError(t, err)
			require.Len(t, rows, tc.want)
			if tc.want == 0 {
				return
			}
			require.NotContains(t, rows[0].Title, "secret")
			require.Equal(t, "release", rows[0].Branch)
			if tc.err != nil {
				require.Empty(t, rows[0].Commit)
			} else {
				require.Equal(t, headC, rows[0].Commit)
				require.Equal(t, tc.name, rows[0].Action)
			}
		})
	}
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
			if n == 2 {
				obs.PR.HeadSHA = headA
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
	require.Equal(t, "main", rows[0].Branch)
	require.Equal(t, "stack", rows[0].Action)
	for range 2 {
		require.NoError(t, st.CompleteAOMerge(ctx, "https://github.com/acme/widgets/pull/2", headB, 2, headC))
	}
	rows, err = st.AOMergeEvents(ctx, "github.com/acme/widgets", 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.EqualValues(t, 2, rows[1].Layer)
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
			_, err = st.ReconcileAOMerges(t.Context())
			require.NoError(t, err)
			rows, err := st.AOMergeEvents(t.Context(), "github.com/acme/widgets", 0, 10)
			require.NoError(t, err)
			require.Empty(t, rows)
			require.NoError(t, st.Close())
		}
	}
}
