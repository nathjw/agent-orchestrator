package sqlite

import (
	"fmt"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/stretchr/testify/require"
)

func TestInboxIndexesUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "task", "codex", 1)
	forkExec(t, db, `UPDATE sessions SET session_mode='chat',activity_state='waiting_input'`)
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,current_session_id,created_at,updated_at)
 VALUES('c','session','task','task',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,request_id,created_at,updated_at)
 VALUES('input','c',1,'user_input','pending','one',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('approval','c',2,'approval','pending','two',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.NoError(t, migrate(db))
	q := gen.New(db)
	read := func() []gen.InboxAttentionRow {
		rows, err := q.InboxAttention(t.Context(), gen.InboxAttentionParams{PageLimit: 61})
		require.NoError(t, err)
		return rows
	}
	require.Len(t, read(), 2)
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='on_hold'`)
	require.Empty(t, read())
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='open'`)
	forkExec(t, db, `UPDATE conversation_activities SET status='resolved' WHERE id='approval'`)
	rows := read()
	require.Len(t, rows, 1)
	require.Equal(t, "input", rows[0].Reference)
	forkExec(t, db, `INSERT INTO notifications(id,project_id,type,source_key,title,created_at) VALUES('notice','p','work_queue_failed','work-queue-manual:item:1','Failed',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_messages(id,conversation_id,role,origin,sequence,created_at,updated_at)
 VALUES('auto','c','user','automation',3,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	activity, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", PageLimit: 60, WindowSize: 60})
	require.NoError(t, err)
	require.Len(t, activity, 3)
	require.Equal(t, "automation", activity[0].Category)
}

func TestInboxBlockersAndActivity(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "task", "codex", 1)
	require.NoError(t, migrate(db))
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at,error)
 VALUES('failed','p','lane',1,'brief','{}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'failure'),
 ('retrying','p','lane',2,'brief','{}','hash2',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'transient')`)
	forkExec(t, db, `UPDATE work_queue_items SET state='in_progress',phase='stopping',runtime_failures=1 WHERE id='retrying'`)
	q := gen.New(db)
	blockers, err := q.InboxBlockers(t.Context(), gen.InboxBlockersParams{PageLimit: 61})
	require.NoError(t, err)
	require.Len(t, blockers, 1)
	require.Equal(t, "failed", blockers[0].ID)
	forkExec(t, db, `INSERT INTO pr(url,session_id,number,ci_state,updated_at,review_decision) VALUES('pr','task',3,'failing',CURRENT_TIMESTAMP,'changes_requested')`)
	forkExec(t, db, `UPDATE sessions SET auto_inject_review=1 WHERE id='task'`)
	activity, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", PageLimit: 60, WindowSize: 60})
	require.NoError(t, err)
	require.Len(t, activity, 2)
	require.Equal(t, "ci_failing", activity[0].Category)
	require.Equal(t, int64(3), activity[0].Number)
	read := func() []gen.InboxAttentionRow {
		rows, err := q.InboxAttention(t.Context(), gen.InboxAttentionParams{PageLimit: 61})
		require.NoError(t, err)
		return rows
	}
	require.Empty(t, read())
	forkExec(t, db, `UPDATE sessions SET auto_inject_review=0 WHERE id='task'`)
	for _, state := range []string{"open", "draft"} {
		forkExec(t, db, "UPDATE pr SET pr_state=?", state)
		rows := read()
		require.Len(t, rows, 1)
		require.Equal(t, "review", rows[0].Category)
	}
	forkExec(t, db, "UPDATE pr SET pr_state='closed'")
	require.Empty(t, read())
	forkExec(t, db, `INSERT OR REPLACE INTO task_cost_limits(task_id,reached) VALUES('task',1)`)
	held := read()
	require.Len(t, held, 1)
	require.Equal(t, "cost", held[0].Category)
}

func TestInboxActivityVersions(t *testing.T) {
	db := openMigratedTestDBIn(t, t.TempDir())
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	for i := 1; i <= 62; i++ {
		forkSession(t, db, fmt.Sprintf("task%02d", i), "codex", i)
	}
	forkExec(t, db, "UPDATE sessions SET updated_at='2026-01-02 00:00:00', activity_state=CASE WHEN id='task62' THEN 'active' ELSE 'idle' END")
	q := gen.New(db)
	page := func(offset int64) []gen.InboxActivityRow {
		rows, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", WindowSize: offset + 61, PageOffset: offset, PageLimit: 61})
		require.NoError(t, err)
		return rows[:min(len(rows), 60)]
	}
	t.Run("tied rows cross page boundaries once", func(t *testing.T) {
		seen := map[string]bool{}
		for _, row := range append(page(0), page(60)...) {
			require.False(t, seen[row.Reference], row.Reference)
			seen[row.Reference] = true
		}
		require.Len(t, seen, 62)
		require.True(t, seen["task62"])
	})
	t.Run("review refresh preserves CI order", func(t *testing.T) {
		forkExec(t, db, "INSERT INTO pr(url,session_id,number,ci_state,updated_at,ci_observed_at) VALUES('link','task01',2,'passing','2026-01-01 00:00:00','2026-01-01 00:00:00')")
		require.Equal(t, "ci_passing", page(60)[2].Category)
		require.Equal(t, "2026-01-01", page(60)[2].Stamp.Format("2006-01-02"))
		forkExec(t, db, "UPDATE pr SET updated_at='2026-01-03 00:00:00', review_decision='approved'")
		require.Equal(t, "idle", page(0)[0].Category)
		require.Equal(t, "ci_passing", page(60)[2].Category)
		require.Equal(t, "2026-01-01", page(60)[2].Stamp.Format("2006-01-02"))
		forkExec(t, db, "UPDATE pr SET ci_observed_at=NULL")
		require.Equal(t, "ci_passing", page(0)[0].Category)
		require.Equal(t, "2026-01-03", page(0)[0].Stamp.Format("2006-01-02"))
	})
}

func TestInboxCancelledAssignments(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "task", "codex", 1)
	forkExec(t, db, "UPDATE sessions SET activity_state='blocked',client_request_id='work:queue-lead-closed'")
	require.NoError(t, migrate(db))
	forkExec(t, db, "INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)")
	forkExec(t, db, "INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)")
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at)
 VALUES('closed','p','lane',1,'brief','{}','hash','2020-01-01',CURRENT_TIMESTAMP),
 ('other','p','lane',2,'brief','{}','hash','2020-01-01',CURRENT_TIMESTAMP),
 ('live','p','lane',3,'brief','{}','hash','2020-01-01',CURRENT_TIMESTAMP),
 ('stop','p','lane',4,'brief','{}','hash','2020-01-01',CURRENT_TIMESTAMP),
 ('follow','p','lane',5,'brief','{}','hash','2020-01-01',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `UPDATE work_queue_items SET state='completed',phase='completed',completed_at=CURRENT_TIMESTAMP,
 outcome='cancelled',cancel_requested=1,error='Manual intervention required: task request interrupted.' WHERE id IN ('closed','other')`)
	forkExec(t, db, "UPDATE work_queue_items SET lead_session_id='task' WHERE id='closed'")
	forkExec(t, db, "INSERT INTO work_queue_dependencies VALUES('live','closed'),('live','other')")
	forkExec(t, db, `UPDATE work_queue_items SET state='in_progress',phase='stopping',cancel_requested=1,runtime_failures=1,error='Retrying shutdown operation (1/3)' WHERE id='stop'`)
	forkExec(t, db, `UPDATE work_queue_items SET state='completed',phase='completed',completed_at=CURRENT_TIMESTAMP,outcome='completed',
 followup_failure_revision=2,revision=2,error='Manual intervention required: Follow-up delivery failed: timeout' WHERE id='follow'`)
	forkExec(t, db, `INSERT INTO notifications(id,project_id,type,source_key,title,created_at) VALUES('notice','p','work_queue_failed','work-queue-manual:closed:1','Failed',CURRENT_TIMESTAMP)`)
	q := gen.New(db)
	blockers := func() []string {
		rows, err := q.InboxBlockers(t.Context(), gen.InboxBlockersParams{PageLimit: 61})
		require.NoError(t, err)
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		return ids
	}
	require.Equal(t, []string{"follow", "live"}, blockers())
	forkExec(t, db, `UPDATE work_queue_items SET runtime_failures=3,error='Manual intervention required: shutdown failed' WHERE id='stop'`)
	require.Equal(t, []string{"follow", "live", "stop"}, blockers())
	read := func() []gen.InboxAttentionRow {
		rows, err := q.InboxAttention(t.Context(), gen.InboxAttentionParams{PageLimit: 61})
		require.NoError(t, err)
		return rows
	}
	require.Empty(t, read())
	facts := func() gen.ListTaskOrderFactsRow {
		project := domain.ProjectID("p")
		rows, err := q.ListTaskOrderFacts(t.Context(), &project)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		return rows[0]
	}
	require.Equal(t, int64(1), facts().CancelledRequest)
	events, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", PageLimit: 60, WindowSize: 60})
	require.NoError(t, err)
	require.Len(t, events, 2)
	forkExec(t, db, "UPDATE sessions SET session_mode='chat'")
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,current_session_id,created_at,updated_at)
 VALUES('c','session','task','task',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,request_id,created_at,updated_at)
 VALUES('approval','c',1,'approval','pending','ask',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.Len(t, read(), 1)
	require.Equal(t, "approval", read()[0].Reference)
	require.Equal(t, int64(1), facts().AwaitingReview)
	forkExec(t, db, "UPDATE conversation_activities SET status='resolved'")
	require.Empty(t, read())
	forkExec(t, db, "UPDATE sessions SET activity_last_at='2099-01-01'")
	require.Len(t, read(), 1)
	forkExec(t, db, "UPDATE sessions SET activity_last_at=created_at,client_request_id='work:queue-lead-replacement'")
	require.Len(t, read(), 1)
	require.Zero(t, facts().CancelledRequest)
	forkExec(t, db, "UPDATE work_queue_items SET lead_session_id='' WHERE id='closed'")
	forkExec(t, db, "UPDATE work_queue_items SET phase='blocked',lead_session_id='task' WHERE id='stop'")
	require.Empty(t, facts().QueueBlockerID)
	require.Len(t, read(), 1)
	forkExec(t, db, "UPDATE sessions SET client_request_id='work:queue-lead-stop'")
	require.Equal(t, "stop", facts().QueueBlockerID)
	require.Empty(t, read())
}

func TestInboxSnapshotUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "task", "codex", 1)
	forkExec(t, db, "UPDATE sessions SET session_mode='chat',updated_at='2026-01-02',activity_state='idle'")
	const insert = "INSERT INTO notifications(id,project_id,type,source_key,title,created_at) VALUES(?,?,'work_queue_failed',?,'Failed','2026-01-02')"
	forkExec(t, db, insert, "z", "p", "z")
	require.NoError(t, migrate(db))
	q := gen.New(db)
	snapshot := func(project string) gen.InboxSnapshotRow {
		t.Helper()
		point, err := q.InboxSnapshot(t.Context(), project)
		require.NoError(t, err)
		return point
	}
	start := snapshot("p")
	require.Len(t, start.Epoch, 32)
	require.Zero(t, start.Version)
	forkExec(t, db, "INSERT INTO pr(url,session_id,number,ci_state,updated_at,ci_observed_at) VALUES('link','task',2,'passing','2026-01-02','2026-01-02')")
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,current_session_id,created_at,updated_at)
 VALUES('c','session','task','task',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	for i := range 181 {
		id := fmt.Sprintf("b%03d", i)
		forkExec(t, db, insert, id, "p", id)
	}
	point := snapshot("p")
	require.Equal(t, start.Epoch, point.Epoch)
	forkExec(t, db, `INSERT INTO sessions(id,num,harness,session_mode,activity_last_at,created_at,updated_at)
 VALUES('general',1,'codex','chat',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.Greater(t, snapshot("").Version, point.Version)
	forkExec(t, db, "UPDATE pr SET updated_at='2026-01-03',review_decision='approved'")
	require.Equal(t, point, snapshot("p"))
	// New, revised and projected entries can tie old rows or predate them.
	forkExec(t, db, insert, "a", "p", "a")
	forkExec(t, db, "UPDATE sessions SET activity_state='active' WHERE id='task'")
	forkExec(t, db, "UPDATE pr SET ci_state='failing'")
	forkExec(t, db, "UPDATE notifications SET title='New title' WHERE id='b180'")
	forkExec(t, db, `INSERT INTO conversation_messages(id,conversation_id,role,origin,sequence,created_at,updated_at)
 VALUES('auto','c','user','automation',3,'2026-01-01','2026-01-01')`)
	last := snapshot("p")
	var changed []string
	var total int
	for offset := int64(0); ; offset += 60 {
		rows, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", PageLimit: 60, PageOffset: offset, WindowSize: offset + 60})
		require.NoError(t, err)
		total += len(rows)
		for _, row := range rows {
			require.LessOrEqual(t, row.ActivityVersion, last.Version)
			if row.ActivityVersion > point.Version {
				changed = append(changed, row.Reference)
			}
			if row.Seen != "" {
				require.Equal(t, "unread", row.Seen)
			}
		}
		if len(rows) < 60 {
			break
		}
	}
	require.Equal(t, 186, total)
	require.ElementsMatch(t, []string{"a", "task", "link", "b180", "auto"}, changed)
	require.Equal(t, last, snapshot("p"))
	// Different failing checks, same observed time and aggregate state.
	forkExec(t, db, "UPDATE pr SET ci_hash='other-check'")
	checks, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", PageLimit: 200, WindowSize: 200})
	require.NoError(t, err)
	var revised []string
	for _, row := range checks {
		if row.ActivityVersion > last.Version {
			revised = append(revised, row.Reference)
		}
	}
	require.Equal(t, []string{"link"}, revised)
	last = snapshot("p")
	forkExec(t, db, "DELETE FROM notifications WHERE id='a'")
	forkExec(t, db, insert, "a", "p", "a")
	require.Greater(t, snapshot("p").Version, last.Version)
	for _, remove := range []string{
		"DELETE FROM conversation_messages WHERE id='auto'",
		"UPDATE pr SET ci_state='unknown'",
		"UPDATE notifications SET dismissed_at=CURRENT_TIMESTAMP WHERE id='z'", // pre-upgrade
	} {
		before := snapshot("p")
		forkExec(t, db, remove)
		require.Greater(t, snapshot("p").Version, before.Version, remove)
	}
	project, general := snapshot("p"), snapshot("")
	forkExec(t, db, "DELETE FROM change_log WHERE session_id='general'")
	forkExec(t, db, "DELETE FROM sessions WHERE id='general'")
	require.Greater(t, snapshot("").Version, general.Version)
	require.Equal(t, project, snapshot("p"))
}

func TestInboxSnapshotPageRemoval(t *testing.T) {
	for _, remove := range []string{
		"UPDATE notifications SET dismissed_at=CURRENT_TIMESTAMP WHERE id='n001'",
		"DELETE FROM notifications WHERE id='n001'",
	} {
		t.Run(remove, func(t *testing.T) {
			db := openForkBaselineTestDB(t)
			forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
			require.NoError(t, migrate(db))
			for i := range 61 {
				id := fmt.Sprintf("n%03d", i)
				status := "read"
				if i == 60 {
					status = "unread"
				}
				forkExec(t, db, `INSERT INTO notifications(id,project_id,type,source_key,title,created_at,status)
 VALUES(?,'p','work_queue_failed',?,'Failed','2026-01-02',?)`, id, id, status)
			}
			q := gen.New(db)
			page := func(offset int64) []gen.InboxActivityRow {
				t.Helper()
				rows, err := q.InboxActivity(t.Context(), gen.InboxActivityParams{Project: "p", PageLimit: 60, PageOffset: offset, WindowSize: offset + 60})
				require.NoError(t, err)
				return rows
			}
			first, err := q.InboxSnapshot(t.Context(), "p")
			require.NoError(t, err)
			require.Len(t, page(0), 60)
			unread := page(60)
			require.Len(t, unread, 1)
			require.Equal(t, "unread", unread[0].Seen)
			forkExec(t, db, remove)
			require.Empty(t, page(60))
			require.Equal(t, unread[0], page(0)[59])
			second, err := q.InboxSnapshot(t.Context(), "p")
			require.NoError(t, err)
			require.Greater(t, second.Version, first.Version)
			general, err := q.InboxSnapshot(t.Context(), "")
			require.NoError(t, err)
			require.Zero(t, general.Version)
		})
	}
}
