package sqlite

import "testing"

func TestFollowupOwnershipMigrationRetiresOnlyCompletedDeliveryPauses(t *testing.T) {
	db := openMigratedDatabaseCopy(t, 20261127113651794)
	for _, statement := range []string{
		`INSERT INTO projects(id,path,registered_at) VALUES('p','/queue-followup-project',CURRENT_TIMESTAMP)`,
		`INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Main',1024,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,outcome,lead_session_id,completed_at,created_at,updated_at) VALUES('done','p','lane',1024,'Successful history','{"autoMerge":true}','done-hash','completed','completed','completed','done-lead','2026-11-27T12:00:00Z',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,outcome,lead_session_id,completed_at,created_at,updated_at) VALUES('cancelled','p','lane',2048,'Cancelled history','{}','cancel-hash','completed','completed','cancelled','cancel-lead','2026-11-27T12:00:00Z',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,created_at,updated_at) VALUES('active','p','lane',3072,'Paused assignment','{}','active-hash','in_progress','paused',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES('done',1,'{"generation":1,"agents":["old-lead"],"stopped":false}')`,
		`INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES('done',2,'{"generation":2,"agents":["old-child"],"stopped":true}')`,
		`INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES('cancelled',2,'{"generation":2,"agents":["cancel-lead"]}')`,
		`INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES('active',2,'{"generation":2,"agents":["active-owner"],"stopped":true}')`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work_queue_pauses WHERE item_id<>'active'`).Scan(&count); err != nil || count != 0 {
		t.Error("upgrade adopted old completed-delivery captures", count, err)
	}
	var capture string
	if err := db.QueryRowContext(t.Context(), `SELECT snapshot_json FROM work_queue_pauses WHERE item_id='active'`).Scan(&capture); err != nil || capture != `{"generation":2,"agents":["active-owner"],"stopped":true}` {
		t.Error("upgrade discarded active delivery ownership", capture, err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work_queue_items WHERE state='completed' AND phase='completed' AND completed_at='2026-11-27T12:00:00Z' AND ((id='done' AND outcome='completed' AND prompt='Successful history') OR (id='cancelled' AND outcome='cancelled' AND prompt='Cancelled history'))`).Scan(&count); err != nil || count != 2 {
		t.Error("upgrade changed completed history", count, err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work_queue_followup_owners`).Scan(&count); err != nil || count != 0 {
		t.Error("legacy delivery became follow-up ownership", count, err)
	}
	// Cleanup belongs only to the upgrade boundary. Later follow-up captures
	// must survive an ordinary repeated migration/startup check.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES('done',9,'{"generation":9,"agents":["later-followup"]}')`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work_queue_followup_owners WHERE item_id='done'`).Scan(&count); err != nil || count != 1 {
		t.Error("repeat upgrade consumed post-completion ownership", count, err)
	}
}
