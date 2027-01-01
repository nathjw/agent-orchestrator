package sqlite

import (
	"maps"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestSearchStampIndexesUpgrade(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20270101142533443); err != nil {
		t.Fatal(err)
	}
	idleConversation(t, db)
	idleExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,created_at,updated_at)
        VALUES('activity','conversation',1,'command','completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	st := store.NewStore(db, db)
	read := func() map[string]domain.SessionSearchConversationStamp {
		t.Helper()
		stamps, err := st.SessionSearchConversationStamps(t.Context())
		if err != nil || len(stamps) != 1 {
			t.Fatal(stamps, err)
		}
		return stamps
	}
	before := read()
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	after := read()
	if !maps.Equal(before, after) {
		t.Fatalf("stamps changed on upgrade: %v -> %v", before, after)
	}
	for table, index := range map[string]string{
		"conversation_activities": "search_activity_stamps",
		"conversation_messages":   "search_message_stamps",
	} {
		plan := idlePlan(t, db, "SELECT SUM(revision), MAX(updated_at) FROM "+table+" WHERE conversation_id=?", "conversation")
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
	forkCount(t, db, "SELECT COUNT(*) FROM sqlite_master WHERE name IN ('search_message_stamps','search_activity_stamps')", 0)
	if !maps.Equal(after, read()) {
		t.Fatal("stamps changed on rollback")
	}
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
