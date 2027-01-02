package sqlite

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func BenchmarkObserverSessions(b *testing.B) {
	db := idleDB(b)
	idleProjects(b, db)
	idleExec(b, db, "BEGIN")
	for n := range 144 {
		idleSession(b, db, fmt.Sprintf("session-%03d", n), "p", "")
	}
	idleExec(b, db, "UPDATE sessions SET prompt=printf('%.*c',1024,'x'), is_terminated=num>16, session_mode=CASE WHEN num<=4 THEN 'tui' ELSE 'chat' END")
	idleExec(b, db, "COMMIT")
	st := store.NewStore(db, db)
	b.Run("all", func(b *testing.B) {
		for b.Loop() {
			if rows, err := st.ListAllSessions(b.Context()); err != nil || len(rows) != 144 {
				b.Fatal(len(rows), err)
			}
		}
	})
	b.Run("nonterminated", func(b *testing.B) {
		for b.Loop() {
			if rows, err := st.ListNonTerminatedSessions(b.Context()); err != nil || len(rows) != 16 {
				b.Fatal(len(rows), err)
			}
		}
	})
	b.Run("runtime", func(b *testing.B) {
		for b.Loop() {
			if rows, err := st.ListRuntimeObserverSessions(b.Context()); err != nil || len(rows) != 4 {
				b.Fatal(len(rows), err)
			}
		}
	})
}

func TestObserverSessionReads(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	for _, id := range []string{"dead", "chat", "terminal", "missing", "released", "handoff"} {
		idleSession(t, db, id, "p", "")
	}
	idleExec(t, db, `UPDATE sessions SET is_terminated=id='dead',
        session_mode=CASE WHEN id IN ('chat','handoff') THEN 'chat' ELSE 'tui' END,
        runtime_handle_id=CASE WHEN id IN ('chat','missing') THEN '' ELSE 'handle' END,
        activity_state=CASE WHEN id='released' THEN 'exited' ELSE 'idle' END,
        revision=55,runtime_launch_id='launch', runtime_released_launch_id=CASE WHEN id='released' THEN 'launch' ELSE '' END`)
	st := store.NewStore(db, db)
	all, err := st.ListAllSessions(t.Context())
	require.NoError(t, err)
	require.Len(t, all, 6)
	live, err := st.ListNonTerminatedSessions(t.Context())
	require.NoError(t, err)
	require.Equal(t, all[1:], live)
	rows, err := st.ListRuntimeObserverSessions(t.Context())
	require.NoError(t, err)
	require.Len(t, rows, 4)
	for i, rec := range rows {
		want := all[i+2]
		require.Equal(t, domain.SessionRecord{
			ID: want.ID, Harness: want.Harness, Mode: want.Mode, Activity: want.Activity, Revision: want.Revision,
			Metadata: domain.SessionMetadata{RuntimeHandleID: want.Metadata.RuntimeHandleID, RuntimeLaunchID: want.Metadata.RuntimeLaunchID, RuntimeReleasedLaunchID: want.Metadata.RuntimeReleasedLaunchID},
		}, rec)
	}
	require.True(t, rows[2].RuntimeReleased())
	idleExec(t, db, "UPDATE sessions SET is_terminated=TRUE WHERE id='terminal'")
	rows, err = st.ListRuntimeObserverSessions(t.Context())
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.Equal(t, domain.SessionID("missing"), rows[0].ID)
}
