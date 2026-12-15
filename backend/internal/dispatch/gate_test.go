package dispatch

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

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

func TestTakeoverDrainsOrTimesOutWithoutLosingAdmissions(t *testing.T) {
	for _, stuck := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var g Gate
			require.True(t, g.Enter())
			drain, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			done := make(chan bool, 1)
			go func() { done <- g.Takeover(drain) }()
			synctest.Wait()
			require.False(t, g.Enter())
			require.False(t, g.Takeover(drain))
			if !stuck {
				g.Leave()
			}
			require.True(t, <-done)
			require.Equal(t, stuck, drain.Err() != nil)
			require.False(t, g.Enter())
			g.Resume()
			if stuck {
				require.False(t, g.Pause())
				g.Leave()
			}
			require.True(t, g.Pause())
			g.Resume()
		})
	}
}
