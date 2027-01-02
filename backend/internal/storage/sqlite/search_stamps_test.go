package sqlite

import (
	"maps"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

// This view gives the stamp reader the original on-demand aggregates when
// exercising schemas from before search_conversation_totals.
const directSearchTotals = `SELECT c.id AS conversation_id,
    (SELECT COUNT(*) FROM conversation_messages WHERE conversation_id=c.id) AS message_count,
    (SELECT COALESCE(SUM(revision),0) FROM conversation_messages WHERE conversation_id=c.id) AS message_revisions,
    (SELECT COUNT(*) FROM conversation_activities WHERE conversation_id=c.id) AS activity_count,
    (SELECT COALESCE(SUM(revision),0) FROM conversation_activities WHERE conversation_id=c.id) AS activity_revisions
FROM conversations c`

func TestSearchStampIndexesUpgrade(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20270101142533443); err != nil {
		t.Fatal(err)
	}
	idleConversation(t, db)
	idleExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,created_at,updated_at)
        VALUES('activity','conversation',1,'command','completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	idleExec(t, db, "UPDATE conversation_messages SET revision=7 WHERE id='answer'")
	idleExec(t, db, "UPDATE conversation_activities SET revision=3")
	st := store.NewStore(db, db)
	read := func() map[string]domain.SessionSearchConversationStamp {
		t.Helper()
		stamps, err := st.SessionSearchConversationStamps(t.Context())
		if err != nil || len(stamps) != 1 {
			t.Fatal(stamps, err)
		}
		return stamps
	}
	readLegacy := func() map[string]domain.SessionSearchConversationStamp {
		t.Helper()
		idleExec(t, db, "CREATE TEMP VIEW search_conversation_totals AS "+directSearchTotals)
		defer idleExec(t, db, "DROP VIEW temp.search_conversation_totals")
		return read()
	}
	before := readLegacy()
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	after := read()
	if !maps.Equal(before, after) {
		t.Fatalf("stamps changed on upgrade: %v -> %v", before, after)
	}
	turnPlan := idlePlan(t, db, `SELECT COUNT(*), MAX(rolled_back_at), MAX(completed_at)
        FROM conversation_turns WHERE conversation_id=? AND (rolled_back_at IS NOT NULL OR state='cancelled')`, "conversation")
	if !strings.Contains(turnPlan, "search_changed_turns") {
		t.Errorf("stamp reads every turn: %s", turnPlan)
	}
	for table, index := range map[string]string{
		"conversation_activities": "search_activity_stamps",
		"conversation_messages":   "search_message_stamps",
	} {
		plan := idlePlan(t, db, "SELECT MAX(updated_at) FROM "+table+" WHERE conversation_id=?", "conversation")
		if !strings.Contains(plan, "COVERING INDEX "+index) {
			t.Errorf("%s stamp reads payload rows: %s", table, plan)
		}
		idleExec(t, db, "UPDATE "+table+" SET revision=revision+1 WHERE conversation_id='conversation'")
		revised := read()
		if revised["conversation"].Witness == after["conversation"].Witness {
			t.Errorf("%s same-timestamp revision was missed", table)
		}
		after = revised
	}
	if err := goose.DownTo(db, "migrations", 20270101142533443); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name IN (
        'search_message_stamps','search_activity_stamps','search_changed_turns','search_conversation_totals'
    ) OR name GLOB 'search_totals_*'`, 0)
	if !maps.Equal(after, readLegacy()) {
		t.Fatal("stamps changed on rollback")
	}
}

func TestSearchConversationTotals(t *testing.T) {
	db := idleDB(t)
	idleConversation(t, db)
	idleExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,created_at,updated_at)
        VALUES('activity','conversation',1,'command','completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	check := func() {
		t.Helper()
		forkCount(t, db, "SELECT COUNT(*) FROM ("+directSearchTotals+" EXCEPT SELECT * FROM search_conversation_totals)", 0)
		forkCount(t, db, "SELECT COUNT(*) FROM (SELECT * FROM search_conversation_totals EXCEPT "+directSearchTotals+")", 0)
	}
	check()
	idleExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at)
        VALUES('second','session','p','outsider','outsider',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	check()
	for _, table := range []string{"conversation_messages", "conversation_activities"} {
		idleExec(t, db, "UPDATE "+table+" SET revision=revision+7")
		check()
		idleExec(t, db, "UPDATE "+table+" SET conversation_id='second',revision=revision+3 WHERE id IN ('detached','activity')")
		check()
		idleExec(t, db, "BEGIN")
		idleExec(t, db, "DELETE FROM "+table+" WHERE conversation_id='second'")
		check()
		idleExec(t, db, "ROLLBACK")
		check()
	}
	idleExec(t, db, "DELETE FROM conversations WHERE id='second'")
	check()
}

func BenchmarkConversationStamps(b *testing.B) {
	db := idleDB(b)
	idleConversation(b, db)
	idleExec(b, db, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<5000)
    INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,detail_json,created_at,updated_at)
    SELECT 'a'||n,'conversation',n,'command','completed',printf('%.*c',1500,'x'),CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM seq`)
	idleExec(b, db, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<2500)
    INSERT INTO conversation_messages(id,conversation_id,sequence,role,origin,text,created_at,updated_at)
    SELECT 'm'||n,'conversation',n+100,'assistant','provider',printf('%.*c',680,'x'),CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM seq`)
	st := store.NewStore(db, db)
	for b.Loop() {
		if stamps, err := st.SessionSearchConversationStamps(b.Context()); err != nil || len(stamps) != 1 {
			b.Fatal(stamps, err)
		}
	}
}

// Include the cost of maintaining the search totals on streaming writes.
func BenchmarkSearchRevisionWrite(b *testing.B) {
	db := idleDB(b)
	idleConversation(b, db)
	idleExec(b, db, "BEGIN")
	defer idleExec(b, db, "ROLLBACK")
	stmt, err := db.Prepare("UPDATE conversation_messages SET revision=revision+1 WHERE id='answer'")
	if err != nil {
		b.Fatal(err)
	}
	defer stmt.Close()
	for b.Loop() {
		if _, err := stmt.Exec(); err != nil {
			b.Fatal(err)
		}
	}
}
