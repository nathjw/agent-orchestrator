package sqlite

import "testing"

func TestWorkQueueAgentOriginMigrationPreservesHumanItems(t *testing.T) {
	db := openMigratedDatabaseCopy(t, 20261127064558340)
	for _, statement := range []string{
		`INSERT INTO projects(id,path,registered_at) VALUES('p','/agent-origin-project',CURRENT_TIMESTAMP)`,
		`INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Main',1024,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES('human','p','lane',1024,'Brief','{}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var session, name string
	if err := db.QueryRow(`SELECT raised_by_session_id,raised_by_name FROM work_queue_items WHERE id='human'`).Scan(&session, &name); err != nil {
		t.Fatal(err)
	}
	if session != "" || name != "" {
		t.Fatal("human work attributed to agent", session, name)
	}
}
