package sqlite

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func idleExec(t testing.TB, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func idleDB(t testing.TB) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "ao.db")+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func idleProjects(t testing.TB, db *sql.DB) {
	t.Helper()
	for _, p := range []string{"p", "other"} {
		idleExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES(?,?,CURRENT_TIMESTAMP)`, p, "/scratch/"+p)
		idleExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES(?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, p)
	}
}

func idleSession(t testing.TB, db *sql.DB, id, project, parent string) {
	t.Helper()
	idleExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,task_parent_id,workspace_path,is_terminated,activity_state,activity_last_at,created_at,updated_at)
 SELECT ?,?,COALESCE(MAX(num),0)+1,'worker','codex','chat',NULLIF(?,''),'/scratch',TRUE,'exited',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM sessions`, id, project, parent)
}

func idleItem(t testing.TB, db *sql.DB, id, project string) {
	t.Helper()
	idleSession(t, db, id+"-lead", project, "")
	idleExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,outcome,lead_session_id,created_at,updated_at,completed_at)
 SELECT ?,?,id,1024,'synthetic task','{"autoMerge":true}','hash','completed','completed','completed',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP
 FROM work_queue_lanes WHERE project_id=? AND completed=TRUE`, id, project, id+"-lead", project)
}

func idleRequest(t testing.TB, db *sql.DB, id, caller, target, phase, outcome, wake, diagnostic string) {
	t.Helper()
	idleExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,target_session_id,operation,payload_json,phase,outcome,wake_state,wake_error,created_at,updated_at,completed_at)
 VALUES(?,'hash',?,?,'send','{}',?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CASE WHEN ?='finished' THEN CURRENT_TIMESTAMP END)`, id, caller, target, phase, outcome, wake, diagnostic, phase)
}

func idleLegacyView(t testing.TB, db *sql.DB) {
	t.Helper()
	baseline, err := migrationsFS.ReadFile("migrations/20261128105510560_fork_baseline.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"work_queue_followup_live_owners", "work_queue_followup_owners"} {
		_, definition, ok := strings.Cut(string(baseline), "CREATE VIEW "+name+" AS")
		if !ok {
			t.Fatal("baseline ownership view missing", name)
		}
		definition, _, _ = strings.Cut(definition, ";")
		definition = strings.ReplaceAll(definition, "work_queue_followup_live_owners", "legacy_followup_live_owners")
		idleExec(t, db, "CREATE TEMP VIEW "+strings.Replace(name, "work_queue_", "legacy_", 1)+" AS"+definition)
	}
}

func idleIDs(t testing.TB, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(ids)
	return ids
}

func TestIdleFollowupOwnershipPreservesEligibility(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	idleLegacyView(t, db)
	idleItem(t, db, "foreign", "other")
	idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,activity_state='active' WHERE id='foreign-lead'`)
	idleItem(t, db, "item", "p")
	idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE WHERE id='item-lead'`)
	idleSession(t, db, "child", "p", "item-lead")
	idleExec(t, db, `UPDATE sessions SET is_terminated=TRUE WHERE id='item-lead'`)
	idleSession(t, db, "restored", "p", "")
	idleExec(t, db, `UPDATE sessions SET client_request_id='work:queue-lead-item' WHERE id='restored'`)
	type ownershipCase struct {
		name   string
		want   bool
		change func(*testing.T)
	}
	cases := []ownershipCase{
		{"settled", false, nil},
		{"active lead", true, func(t *testing.T) {
			idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,activity_state='active' WHERE id='item-lead'`)
		}},
		{"waiting child", true, func(t *testing.T) {
			idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,activity_state='waiting_input' WHERE id='child'`)
		}},
		{"locked child", false, func(t *testing.T) {
			idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,activity_state='active',task_agent_locked=TRUE WHERE id='child'`)
		}},
		{"archived child", false, func(t *testing.T) {
			idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,activity_state='active',task_agent_archived=TRUE WHERE id='child'`)
		}},
		{"checkpoint", true, func(t *testing.T) {
			idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,conversation_checkpoint_unsettled=TRUE WHERE id='item-lead'`)
		}},
		{"paused", true, func(t *testing.T) { idleExec(t, db, `INSERT INTO work_queue_pauses VALUES('item',1,'{}')`) }},
		{"cancelled", false, func(t *testing.T) {
			idleExec(t, db, `INSERT INTO work_queue_pauses VALUES('item',1,'{"cancelled":true}')`)
		}},
		{"latest pause wins", true, func(t *testing.T) {
			idleExec(t, db, `INSERT INTO work_queue_pauses VALUES('item',1,'{"cancelled":true}'),('item',2,'{}')`)
		}},
		{"cancelled live owner", true, func(t *testing.T) {
			idleExec(t, db, `INSERT INTO work_queue_pauses VALUES('item',1,'{"cancelled":true}')`)
			idleExec(t, db, `UPDATE sessions SET is_terminated=FALSE,activity_state='active' WHERE id='child'`)
		}},
		{"manual intervention", true, func(t *testing.T) {
			idleExec(t, db, `UPDATE work_queue_items SET error='Manual intervention required: fixture' WHERE id='item'`)
		}},
		{"open PR", true, func(t *testing.T) {
			idleExec(t, db, `INSERT INTO pr(url,session_id,updated_at) VALUES('fixture','item-lead',CURRENT_TIMESTAMP)`)
		}},
		{"cancelled PR", false, func(t *testing.T) {
			idleExec(t, db, `INSERT INTO pr(url,session_id,updated_at) VALUES('fixture','item-lead',CURRENT_TIMESTAMP)`)
			idleExec(t, db, `UPDATE work_queue_items SET cancel_requested=TRUE WHERE id='item'`)
		}},
	}
	for _, endpoint := range []string{"caller", "target"} {
		for _, phase := range []string{"pending", "dispatching", "running", "finished"} {
			cases = append(cases, ownershipCase{endpoint + " " + phase, phase != "finished", func(t *testing.T) {
				caller, target := "unrelated", "unrelated"
				if endpoint == "caller" {
					caller = "child"
				} else {
					target = "child"
				}
				outcome := ""
				if phase == "finished" {
					outcome = "completed"
				}
				idleRequest(t, db, "request", caller, target, phase, outcome, "accepted", "")
			}})
		}
	}
	cases = append(cases, ownershipCase{"foreign unfinished session", false, func(t *testing.T) { idleRequest(t, db, "request", "foreign-lead", "", "pending", "", "pending", "") }})
	for _, identity := range []string{"lead-id", "attention-id", "caller", "target", "child", "restored"} {
		cases = append(cases, ownershipCase{"unretired failure " + identity, true, func(t *testing.T) {
			id, caller, target := "request", "unrelated", "unrelated"
			switch identity {
			case "lead-id":
				id = "queue-lead-item"
			case "attention-id":
				id = "queue-attention-item-" + strings.Repeat("a", 24)
			case "caller":
				caller = "item-lead"
			case "target":
				target = "item-lead"
			case "child":
				caller = "child"
			case "restored":
				caller = "restored"
			}
			idleRequest(t, db, id, caller, target, "finished", "failed", "unavailable", "Managed by project work queue")
		}})
	}
	cases = append(cases,
		ownershipCase{"unknown delivery", true, func(t *testing.T) {
			idleRequest(t, db, "queue-lead-item", "missing", "", "finished", "delivery_unknown", "unavailable", "")
		}},
		ownershipCase{"retired failure", false, func(t *testing.T) {
			idleRequest(t, db, "queue-lead-item", "missing", "", "finished", "failed", "unavailable", "retired")
		}},
		ownershipCase{"short attention suffix", false, func(t *testing.T) {
			idleRequest(t, db, "queue-attention-item-short", "missing", "", "finished", "failed", "unavailable", "")
		}},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idleExec(t, db, "SAVEPOINT eligibility")
			defer idleExec(t, db, "ROLLBACK TO eligibility; RELEASE eligibility")
			if tc.change != nil {
				tc.change(t)
			}
			old := idleIDs(t, db, `SELECT item_id FROM legacy_followup_owners`)
			current := idleIDs(t, db, `SELECT item_id FROM work_queue_followup_owners`)
			if !slices.Equal(old, current) {
				t.Fatalf("ownership changed: old=%v new=%v", old, current)
			}
			got, err := gen.New(db).ListWorkQueueFollowupOwners(t.Context(), "p")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 && (len(got) != 1 || got[0].ID != "item") {
				t.Fatalf("foreign/duplicate owner: %+v", got)
			}
			if (len(got) == 1) != tc.want {
				t.Fatalf("owners=%v want presence=%v", current, tc.want)
			}
		})
	}
}

func idleQuery(t testing.TB, file, name string) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("queries", file))
	if err != nil {
		t.Fatal(err)
	}
	_, q, ok := strings.Cut(string(source), "-- name: "+name+" :")
	if !ok {
		t.Fatal("missing query", name)
	}
	_, q, _ = strings.Cut(q, "\n")
	q, _, _ = strings.Cut(q, "-- name:")
	return regexp.MustCompile(`sqlc.arg\((\w+)\)`).ReplaceAllString(q, ":$1")
}

func idlePlan(t testing.TB, db *sql.DB, q string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func TestIdleReconciliationIndexesUpgradeAndRollback(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	idleItem(t, db, "item", "p")
	idleRequest(t, db, "request", "item-lead", "", "pending", "", "pending", "")
	check := func() {
		t.Helper()
		forkCount(t, db, `SELECT COUNT(*) FROM work_queue_followup_owners WHERE item_id='item'`, 1)
	}
	check()
	// Roll back the index migration even when newer migrations have been added.
	if err := goose.DownTo(db, "migrations", 20261209062016261); err != nil {
		t.Fatal(err)
	}
	check()
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='coordination_work_queue_failures'`, 0)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	check()
	plan := idlePlan(t, db, idleQuery(t, "work_queue.sql", "ListWorkQueueFollowupOwners"), "p")
	for _, index := range []string{"queue_completed_auto_merge", "coordination_work_queue_failures", "coordination_work_unfinished_caller", "coordination_work_unfinished_target"} {
		if !strings.Contains(plan, index) {
			t.Errorf("index %s unused:\n%s", index, plan)
		}
	}
	for _, line := range strings.Split(plan, "\n") {
		if strings.Contains(line, "SCAN w") && !strings.Contains(line, "COVERING INDEX coordination_work_queue_failures") {
			t.Errorf("historical request scan: %s", line)
		}
		// Even a covering index such as inbox_activity can scan the whole
		// project for every completed item. All three family lookups know
		// the exact rowids of the lead and its children.
		if strings.HasPrefix(line, "SCAN s ") || (strings.HasPrefix(line, "SEARCH s ") && !strings.Contains(line, "rowid=?")) {
			t.Errorf("project-wide session scan: %s", line)
		}
		if strings.HasPrefix(line, "SCAN i ") {
			t.Errorf("global queue-item scan: %s", line)
		}
	}
	plan = idlePlan(t, db, idleQuery(t, "coordination.sql", "CoordinationChatTurn"), sql.Named("client_message_id", "delivery"), sql.Named("turn_id", ""), sql.Named("session_id", "owner"))
	if !strings.Contains(plan, "conversation_messages_coordination_delivery") {
		t.Fatal("missing delivery index", plan)
	}
	for _, line := range strings.Split(plan, "\n") {
		if strings.HasPrefix(line, "SCAN t") || strings.HasPrefix(line, "SCAN m") {
			t.Error("historical turn/message scan", line)
		}
	}
}

// Synthetic history intentionally has substantial payloads. No production data
// is read, and both paths below operate on the same fixture.
func idleHistory(t testing.TB, db *sql.DB, count int) {
	t.Helper()
	idleProjects(t, db)
	idleExec(t, db, "BEGIN")
	for i := 0; i < 140; i++ {
		idleItem(t, db, fmt.Sprintf("item-%03d", i), "p")
	}
	for i := 0; i < count; i++ {
		idleRequest(t, db, fmt.Sprintf("history-%05d", i), "item-000-lead", "", "finished", "completed", "accepted", "")
	}
	idleExec(t, db, `UPDATE coordination_work_requests SET payload_json=json_object('message',printf('%.*c',8192,'x'))`)
	idleExec(t, db, "COMMIT")
}

func BenchmarkIdleFollowupOwners(b *testing.B) {
	for _, optimized := range []bool{false, true} {
		name := "before"
		if optimized {
			name = "after"
		}
		b.Run(name, func(b *testing.B) {
			db := idleDB(b)
			idleHistory(b, db, 1000)
			q := idleQuery(b, "work_queue.sql", "ListWorkQueueFollowupOwners")
			if !optimized {
				if err := goose.Down(db, "migrations"); err != nil {
					b.Fatal(err)
				}
				q = `SELECT * FROM work_queue_items WHERE project_id=? AND id IN (SELECT item_id FROM work_queue_followup_owners) ORDER BY created_at,id`
			}
			b.ResetTimer()
			for b.Loop() {
				func() {
					rows, err := db.Query(q, "p")
					if err != nil {
						b.Fatal(err)
					}
					defer rows.Close()
					if rows.Next() {
						b.Fatal("settled synthetic task owns follow-up")
					}
					if err := rows.Err(); err != nil {
						b.Fatal(err)
					}
				}()
			}
		})
	}
}

func TestAttentionRecoveryUsesOutstandingAndPointLookups(t *testing.T) {
	db := idleDB(t)
	idleHistory(t, db, 200)
	id := "queue-attention-item-000-" + strings.Repeat("a", 24)
	idleRequest(t, db, id, "orch", "orch", "running", "", "unavailable", "")
	plan := idlePlan(t, db, idleQuery(t, "coordination.sql", "ListOutstandingCoordinationWork"), 100)
	if !strings.Contains(plan, "coordination_work_pending") {
		t.Fatal("sweep scanned settled history", plan)
	}
	for _, lookup := range []struct {
		file, name, key string
	}{
		{"coordination.sql", "GetCoordinationWork", id},
		{"work_queue.sql", "GetWorkQueueItem", "item-000"},
	} {
		plan = idlePlan(t, db, idleQuery(t, lookup.file, lookup.name), lookup.key)
		if !strings.Contains(plan, "SEARCH") || strings.Contains(plan, "SCAN") {
			t.Fatal(lookup.name, plan)
		}
	}
	plan = idlePlan(t, db, idleQuery(t, "work_queue.sql", "ListUnfinishedQueueAttention"),
		sql.Named("item_id", "item-000"))
	if !strings.Contains(plan, "SEARCH coordination_work_requests") {
		t.Fatal("cancellation did not use ID range", plan)
	}
}
