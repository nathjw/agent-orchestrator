package dispatch

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPauseCannotRaceAdmittedDispatch(t *testing.T) {
	var g Gate
	require.True(t, g.Enter())
	require.False(t, g.Pause())
	g.Leave()
	require.True(t, g.Pause())
	require.False(t, g.Enter())
	require.False(t, g.Pause())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, g.Wait(ctx), context.Canceled)
	g.Resume()
	require.NoError(t, g.Wait(t.Context()))
	require.True(t, g.Enter())
	g.Leave()
}
