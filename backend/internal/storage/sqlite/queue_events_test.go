package sqlite

import (
	"slices"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestCoordinationWakesAffectedProjects(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20261220071751656); err != nil {
		t.Fatal(err)
	}
	idleProjects(t, db)
	idleSession(t, db, "caller", "p", "")
	idleSession(t, db, "local", "p", "")
	idleSession(t, db, "remote", "other", "")
	check := func(want ...string) {
		t.Helper()
		got := idleIDs(t, db, "SELECT project_id FROM change_log WHERE json_extract(payload,'$.workQueueChanged')=TRUE")
		if !slices.Equal(got, want) {
			t.Fatalf("woke %v, want %v", got, want)
		}
		idleExec(t, db, "DELETE FROM change_log")
	}
	idleExec(t, db, "DELETE FROM change_log")
	idleRequest(t, db, "before", "caller", "remote", "pending", "", "pending", "")
	check("p")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	idleRequest(t, db, "same", "caller", "local", "pending", "", "pending", "")
	check("p")
	idleRequest(t, db, "cross", "caller", "remote", "pending", "", "pending", "")
	check("other", "p")
	idleExec(t, db, "UPDATE coordination_work_requests SET updated_at=datetime('now','+1 second')")
	check()
	idleExec(t, db, "UPDATE coordination_work_requests SET phase='dispatching' WHERE id='cross'")
	check("other", "p")
	idleExec(t, db, "UPDATE coordination_work_requests SET wake_state='unavailable' WHERE id='cross'")
	check("other", "p")
	idleRequest(t, db, "spawn", "caller", "", "pending", "", "pending", "")
	check("p")
	idleExec(t, db, "UPDATE coordination_work_requests SET target_session_id='remote' WHERE id='spawn'")
	check("other", "p")
}
