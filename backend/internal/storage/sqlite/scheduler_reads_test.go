package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

// Exercise the real reader and writer paths on a queue with no remaining
// work. Keep the dense auto-merge case as well as ordinary completed history.
func BenchmarkSettledQueue(b *testing.B) {
	for _, history := range []string{"ordinary", "mixed", "auto-merge"} {
		b.Run(history, func(b *testing.B) {
			db := idleDB(b)
			idleHistory(b, db, 1000)
			idleExec(b, db, "UPDATE project_work_queues SET running=TRUE WHERE project_id='p'")
			switch history {
			case "ordinary":
				idleExec(b, db, "UPDATE work_queue_items SET settings_json='{}'")
			case "mixed":
				idleExec(b, db, "UPDATE work_queue_items SET settings_json='{}' WHERE id>'item-009'")
			}
			st := store.NewStore(db, db)
			b.Cleanup(func() { _ = st.Close() })
			for _, op := range []string{"owners", "active", "admit"} {
				b.Run(op, func(b *testing.B) {
					ctx := b.Context()
					for b.Loop() {
						switch op {
						case "owners":
							if rows, err := st.ListWorkQueueFollowupOwners(ctx, "p"); err != nil || len(rows) != 0 {
								b.Fatal(rows, err)
							}
						case "active":
							if rows, err := st.ListActiveAndFailedWorkQueueItems(ctx, "p"); err != nil || len(rows) != 0 {
								b.Fatal(rows, err)
							}
						case "admit":
							if _, claimed, err := st.ClaimWorkQueueItem(ctx, "p", "attempt", "dispatch", time.Now()); err != nil || claimed {
								b.Fatal(claimed, err)
							}
						}
					}
				})
			}
		})
	}
}

func TestSchedulerReadIndexesUpgrade(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20261220132323744); err != nil {
		t.Fatal(err)
	}
	idleProjects(t, db)
	idleItem(t, db, "item", "p")
	idleExec(t, db, `INSERT INTO pr(url,session_id,updated_at) VALUES('pr','item-lead',CURRENT_TIMESTAMP)`)
	for _, index := range []string{"queue_completed_auto_merge", "queue_active_or_failed", "queue_pending_starts"} {
		forkCount(t, db, "SELECT COUNT(*) FROM sqlite_master WHERE name='"+index+"'", 0)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	for name, indexes := range map[string][]string{
		"ListActiveAndFailedWorkQueueItems": {"queue_active_or_failed", "queue_completed_auto_merge"},
		"ListWorkQueueStartCandidate":       {"queue_pending_starts"},
	} {
		args := []any{sql.Named("project_id", "p")}
		if name == "ListWorkQueueStartCandidate" {
			args = append(args, sql.Named("pr_review_enabled", false))
		}
		plan := idlePlan(t, db, idleQuery(t, "work_queue.sql", name), args...)
		for _, index := range indexes {
			if !strings.Contains(plan, index) {
				t.Errorf("%s missing %s:\n%s", name, index, plan)
			}
		}
	}
	st := store.NewStore(db, db)
	t.Cleanup(func() { _ = st.Close() })
	for _, want := range []int{1, 0, 1} {
		for _, read := range []func(context.Context, domain.ProjectID) ([]domain.WorkQueueItem, error){st.ListWorkQueueFollowupOwners, st.ListActiveAndFailedWorkQueueItems} {
			rows, err := read(t.Context(), "p")
			if err != nil || len(rows) != want || want == 1 && rows[0].ID != "item" {
				t.Fatalf("owners=%v, want %d: %v", rows, want, err)
			}
			if other, err := read(t.Context(), "other"); err != nil || len(other) != 0 {
				t.Fatal(other, err)
			}
		}
		idleExec(t, db, "UPDATE work_queue_items SET cancel_requested=NOT cancel_requested WHERE id='item'")
	}
}

func TestIdleAdmissionSkipsWriter(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	idleExec(t, db, "UPDATE project_work_queues SET running=TRUE WHERE project_id='p'")
	// A closed writer makes even an empty UPDATE observable.
	writer, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	st := store.NewStore(writer, db)
	t.Cleanup(func() { _ = st.Close() })
	check := func(wantWriter bool) {
		t.Helper()
		_, claimed, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", time.Now())
		if claimed || (err != nil) != wantWriter {
			t.Fatalf("writer expected=%v, claimed=%v err=%v", wantWriter, claimed, err)
		}
	}
	check(false)
	idleExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','lane',1,CURRENT_TIMESTAMP),('other','p','other',2,CURRENT_TIMESTAMP)`)
	idleExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,draft,created_at,updated_at)
	VALUES('candidate','p','lane',1,'work','{}','hash',TRUE,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	check(false)
	idleExec(t, db, "UPDATE work_queue_lanes SET paused=TRUE WHERE id='lane'")
	idleExec(t, db, "UPDATE work_queue_items SET draft=FALSE")
	check(false)
	idleExec(t, db, "UPDATE work_queue_lanes SET paused=FALSE WHERE id='lane'")
	check(true)
	idleExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,created_at,updated_at)
	VALUES('busy','p','other',2,'work','{}','hash2','in_progress','starting',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	check(false)
	idleExec(t, db, "UPDATE work_queue_items SET phase='running',lane_id='lane' WHERE id='busy'")
	check(false)
	idleExec(t, db, "UPDATE work_queue_items SET lane_id='other' WHERE id='busy'")
	check(true)
	idleExec(t, db, "UPDATE project_work_queues SET running=FALSE WHERE project_id='p'")
	check(false)
	idleExec(t, db, "UPDATE project_work_queues SET running=TRUE WHERE project_id='p'")
	idleExec(t, db, "INSERT INTO work_queue_dependencies(item_id,dependency_id) VALUES('candidate','busy')")
	check(false)
	idleExec(t, db, "DELETE FROM work_queue_dependencies")
	check(true)
	idleExec(t, db, "INSERT INTO task_groups(id,project_id,name,name_key,request_id,original_name,cost_held) VALUES('g','p','g','g','g','g',TRUE)")
	idleExec(t, db, "UPDATE work_queue_items SET task_group_id='g' WHERE id='candidate'")
	check(false)
	idleExec(t, db, "UPDATE task_groups SET cost_held=FALSE,resume_required=TRUE")
	check(false)
	idleExec(t, db, "UPDATE task_groups SET resume_required=FALSE")
	check(true)
	idleExec(t, db, "UPDATE work_queue_items SET state='pending',phase='pending',lane_id='lane',position=0,error='blocked' WHERE id='busy'")
	check(false)
	idleExec(t, db, "UPDATE work_queue_items SET error='' WHERE id='busy'")
	check(true)
	idleExec(t, db, `UPDATE work_queue_items SET settings_json='{"taskType":"pr_review"}' WHERE id='busy'`)
	for enabled, want := range map[int]string{0: "candidate", 1: "busy"} {
		got := idleIDs(t, db, "SELECT id FROM work_queue_start_candidates WHERE project_id='p' AND pr_review_enabled=?", enabled)
		if len(got) != 1 || got[0] != want {
			t.Fatalf("PR reviews %d: got %v want %s", enabled, got, want)
		}
	}
}
