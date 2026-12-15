package store_test

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestDaemonUpdateBoundsEachKindIndependently(t *testing.T) {
	ctx := t.Context()
	st := newTestStore(t)
	seedProject(t, st, "legacy")
	for range 135 {
		rec := sampleRecord("legacy")
		rec.Mode = domain.SessionModeChat
		_, err := st.CreateSession(ctx, rec)
		require.NoError(t, err)
	}
	_, review := legacyReviewer(t, st, domain.ReviewerInterfaceChat)
	rows, err := st.DaemonUpdateBlockers(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 101)
	require.Equal(t, int64(36), rows[99].Omitted)
	require.Equal(t, review.ID, rows[100].ReviewID)
	again, err := st.DaemonUpdateBlockers(ctx)
	require.NoError(t, err)
	require.Equal(t, rows, again)
}
