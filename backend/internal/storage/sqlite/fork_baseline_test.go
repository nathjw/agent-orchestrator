package sqlite

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func forkExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}
func forkCount(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(query).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s = %d, want %d", query, got, want)
	}
}
func forkSession(t *testing.T, db *sql.DB, id, harness string, num int) {
	t.Helper()
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at) VALUES (?,'p',?,'worker',?,'chat','/repo',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, num, harness)
}
func forkSource(t *testing.T) *sql.DB {
	t.Helper()
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `UPDATE goose_db_version SET version_id=? WHERE version_id=?`, int64(20261127230539287), forkBaselineVersion)
	forkExec(t, db, `ALTER TABLE app_settings ADD COLUMN retired_setting INTEGER NOT NULL DEFAULT 1`)
	forkExec(t, db, `CREATE TABLE retired_events(id TEXT PRIMARY KEY,payload TEXT); INSERT INTO retired_events VALUES('old','private historical data')`)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at,config) VALUES('p','/repo',CURRENT_TIMESTAMP,'{}')`)
	return db
}

func TestForkBaselineFreshHarnessesAndDefaults(t *testing.T) {
	db := openMigratedTestDBIn(t, t.TempDir())
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	for i, h := range domain.AllHarnesses {
		forkSession(t, db, string(h), string(h), i+1)
	}
	if _, err := db.Exec(`INSERT INTO sessions(id,project_id,num,harness,activity_last_at,created_at,updated_at) VALUES('bad','p',100,'retired-harness',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`); err == nil {
		t.Fatal("unsupported harness admitted")
	}
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE default_session_mode='chat'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM awake_state WHERE document='{}'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM goose_db_version WHERE version_id=20261128105510560`, 1)
}

func TestForkBaselinePreservesWorkflowAndPurgesRetiredData(t *testing.T) {
	db := forkSource(t)
	forkExec(t, db, `PRAGMA ignore_check_constraints=ON`)
	forkSession(t, db, "retired", "retired-harness", 1)
	forkExec(t, db, `PRAGMA ignore_check_constraints=OFF`)
	forkSession(t, db, "kept", "codex", 2)
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,harness,task_parent_id,task_agent_locked,activity_last_at,created_at,updated_at) VALUES('child','p',3,'claude-code','retired',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `UPDATE sessions SET reviewer_harness='retired-reviewer',reviewer_agent_config='{"model":"retired"}' WHERE id='kept'`)
	forkExec(t, db, `INSERT INTO session_search_owner VALUES(1,'old-owner'); INSERT INTO session_search_deleted VALUES('retired')`)
	forkExec(t, db, `UPDATE app_settings SET session_retention_days=17,harness_defaults='{"codex":{"model":"kept"},"retired-harness":{"model":"old"}}',general_agents='[{"name":"keep","harness":"codex","agentConfig":{"model":"kept"}},{"name":"remove","harness":"retired-harness"}]'`)
	forkExec(t, db, `UPDATE projects SET config='{"worker":{"agent":"retired-harness"},"orchestrator":{"agent":"codex"},"reviewers":[{"harness":"codex"},{"harness":"retired-reviewer"}],"agentRules":"Mention retired-harness in user prose"}' WHERE id='p'`)
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('chat','session','p','kept','kept',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_turns(id,conversation_id,handled_by_session_id,state,requested_at,retry_of_turn_id) VALUES('retired-turn','chat','retired','completed',CURRENT_TIMESTAMP,NULL),('retained-retry','chat','kept','completed',CURRENT_TIMESTAMP,'retired-turn')`)
	forkExec(t, db, `INSERT INTO conversation_messages(rowid,id,conversation_id,sequence,role,origin,text,sender_session_id,created_at,updated_at) VALUES(27,'message','chat',1,'user','human','preserved searchable prompt','retired',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO cooperative_pauses(id,caller_session_id,target_session_id,checkpoint,reason,state,resume_delivery_id,created_at,updated_at) VALUES('pause','kept','child','checkpoint-1','test','paused','resume-1',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),('obsolete-pause','kept','retired','old','old','paused','resume-old',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO agent_model_catalog(agent_id,project_id,catalog_json,source,fetched_at) VALUES('retired-harness','','{}','old',CURRENT_TIMESTAMP),('codex','','{}','local',CURRENT_TIMESTAMP),('codex','retired-scope','{}','old',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO pr(url,session_id,source_branch,target_branch,head_sha,updated_at) VALUES('https://example.test/pr/1','kept','feature/child','feature/parent','head-1',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO review(id,session_id,project_id,harness,slot,created_at,updated_at) VALUES('review','kept','p','codex','panel-1',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),('retired-review','kept','p','retired-reviewer','old',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO review_run(id,review_id,session_id,harness,target_sha,body,created_at,panel_snapshot) VALUES('run','review','kept','codex','head-1','retained review',CURRENT_TIMESTAMP,'[{"harness":"codex"},{"harness":"retired-reviewer"}]')`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
 INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Main',1,CURRENT_TIMESTAMP);
 INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,lead_session_id,created_at,updated_at) VALUES('queue-item','p','lane',1,'Retained work','{"lead":{"agent":"codex"}}','hash','in_progress','paused','kept',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
 INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES('queue-item',1,'{"generation":1,"agents":["kept","retired"],"active":["retired"],"stopped":true}');`)
	forkExec(t, db, `UPDATE sqlite_sequence SET seq=100000 WHERE name='change_log'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions`, 2)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='child' AND task_parent_id IS NULL AND task_agent_locked=1`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='kept' AND reviewer_harness='' AND reviewer_agent_config=''`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM cooperative_pauses WHERE id='pause' AND state='paused' AND checkpoint='checkpoint-1' AND resume_delivery_id='resume-1'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM cooperative_pauses`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE id='queue-item' AND phase='paused' AND lead_session_id='kept'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_pauses WHERE generation=1 AND json_extract(snapshot_json,'$.stopped')=1 AND json_array_length(snapshot_json,'$.agents')=1 AND json_extract(snapshot_json,'$.agents[0]')='kept' AND json_array_length(snapshot_json,'$.active')=0`, 1)

	forkCount(t, db, `SELECT COUNT(*) FROM conversation_turns WHERE id='retained-retry' AND retry_of_turn_id IS NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_turns WHERE id='retired-turn'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE rowid=27 AND text='preserved searchable prompt' AND sender_session_id=''`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_messages_fts WHERE conversation_messages_fts MATCH 'searchable'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM agent_model_catalog`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM session_search_owner`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM session_search_deleted`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pr WHERE source_branch='feature/child' AND target_branch='feature/parent' AND head_sha='head-1'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM review WHERE id='review' AND slot='panel-1'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM review`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM review_run WHERE body='retained review' AND target_sha='head-1' AND json_array_length(panel_snapshot)=1`, 1)

	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE session_retention_days=17 AND json_array_length(general_agents)=1 AND json_extract(harness_defaults,'$.codex.model')='kept' AND json_extract(harness_defaults,'$."retired-harness"') IS NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM projects WHERE json_extract(config,'$.worker') IS NULL AND json_extract(config,'$.orchestrator.agent')='codex' AND json_array_length(config,'$.reviewers')=1 AND json_extract(config,'$.agentRules')='Mention retired-harness in user prose'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE name='retired_events'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('app_settings') WHERE name='retired_setting'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM goose_db_version WHERE version_id>0 AND version_id<20261128105510560`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
	if err := migrate(db); err != nil {
		t.Fatalf("repeat startup: %v", err)
	}
	var before int
	if err := db.QueryRow(`SELECT COUNT(*) FROM change_log WHERE session_id='kept'`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `UPDATE sessions SET display_name='new name' WHERE id='kept'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='kept'`, before+1)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE seq>100000 AND session_id='kept'`, 1)
}

func TestForkBaselineFailureRollsBackAndRestoresForeignKeys(t *testing.T) {
	db := forkSource(t)
	forkSession(t, db, "kept", "codex", 1)
	forkExec(t, db, `UPDATE projects SET config='invalid json' WHERE id='p'`)
	err := migrate(db)
	if err == nil || !strings.Contains(err.Error(), "invalid projects.config") {
		t.Fatalf("upgrade = %v", err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM retired_events`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='kept'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM goose_db_version WHERE version_id=20261127230539287`, 1)
	forkCount(t, db, `PRAGMA foreign_keys`, 1)
	forkExec(t, db, `UPDATE projects SET config='{}' WHERE id='p'`)
	if err := migrate(db); err != nil {
		t.Fatalf("retry after repair: %v", err)
	}
}

func TestForkBaselineRejectsUnsupportedVersions(t *testing.T) {
	for _, version := range []int64{forkMinimumSourceVersion - 1, int64(99999999999999999)} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			db := openMigratedTestDBIn(t, t.TempDir())
			// Model a database whose effective schema is unsupported. Leaving
			// earlier applied rows makes MAX(version_id) a supported version.
			forkExec(t, db, `DELETE FROM goose_db_version WHERE id<>(SELECT MAX(id) FROM goose_db_version)`)
			forkExec(t, db, `UPDATE goose_db_version SET version_id=? WHERE id=(SELECT MAX(id) FROM goose_db_version)`, version)
			if err := migrate(db); err == nil {
				t.Fatalf("accepted schema %d", version)
			}
		})
	}
}

func TestForkBaselineUpgradeMatchesFreshSchema(t *testing.T) {
	fresh := openMigratedTestDBIn(t, t.TempDir())
	upgraded := forkSource(t)
	if err := migrate(upgraded); err != nil {
		t.Fatal(err)
	}
	schema := func(db *sql.DB) string {
		rows, err := db.Query(`SELECT type,name,sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' AND name<>'goose_db_version' ORDER BY type,name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var result strings.Builder
		for rows.Next() {
			var kind, name, ddl string
			if err := rows.Scan(&kind, &name, &ddl); err != nil {
				t.Fatal(err)
			}
			result.WriteString(kind + "|" + name + "|" + ddl + "\n")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return result.String()
	}
	if schema(fresh) != schema(upgraded) {
		t.Fatal("upgraded schema differs from fresh baseline")
	}
}

func TestForkBaselineUpgradeBeforeCooperativePauses(t *testing.T) {
	db := forkSource(t)
	// The sole migration between the deployed version and the latest pre-fork
	// version added this table, its indexes and its two CDC triggers.
	forkExec(t, db, `DROP TABLE cooperative_pauses`)
	forkExec(t, db, `UPDATE goose_db_version SET version_id=20261127181715449 WHERE version_id=20261127230539287`)
	forkSession(t, db, "kept", "codex", 1)
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,harness,task_parent_id,task_agent_locked,activity_last_at,created_at,updated_at) VALUES('child','p',2,'claude-code','kept',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='kept' AND harness='codex'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='child' AND task_parent_id='kept' AND task_agent_locked=1`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM cooperative_pauses`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM goose_db_version WHERE version_id=20261128105510560`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `INSERT INTO cooperative_pauses(id,caller_session_id,target_session_id,checkpoint,reason,state,resume_delivery_id,created_at,updated_at) VALUES('pause','kept','child','checkpoint','test','requested','resume',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='child' AND event_type='session_updated'`, 1)
	if err := migrate(db); err != nil {
		t.Fatalf("repeat startup: %v", err)
	}
}

// Construct the committed baseline shape explicitly so future migrations do not
// silently change the source schema exercised by upgrade tests.
func openForkBaselineTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "ao.db")+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	goose.SetBaseFS(migrationsFS)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(db, "migrations", forkBaselineVersion); err != nil {
		t.Fatal(err)
	}
	return db
}
