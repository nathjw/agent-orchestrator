package sqlite

import "testing"

func TestModelCatalogDeviceKeysUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at,archived_at) VALUES('active','/active',CURRENT_TIMESTAMP,NULL),('archived','/archived',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO agent_model_catalog(agent_id,project_id,binary_version,catalog_json,source,fetched_at,metadata_json,input_fingerprint,last_success_at,refresh_state,refresh_error,retry_count,retry_at,generation) VALUES
 ('codex','','fp','{"models":[{"id":"kept"}],"metadata":{"scope":"project","binary":"codex"}}','cli',CURRENT_TIMESTAMP,'{"scope":"project","binary":"codex"}','fp',CURRENT_TIMESTAMP,'error','offline',2,CURRENT_TIMESTAMP,77),
 ('codex','project-old','','{}','old',CURRENT_TIMESTAMP,'{}','',NULL,'idle','',0,NULL,999),
 ('opencode-v2','','','invalid-json','old',CURRENT_TIMESTAMP,'{}','',NULL,'idle','',0,NULL,1),
 ('claude-code','@browse:all','','{}','old',CURRENT_TIMESTAMP,'{}','',NULL,'idle','',0,NULL,1)`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('agent_model_catalog') WHERE name='project_id'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM agent_model_catalog`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM agent_model_catalog WHERE agent_id='codex' AND generation=77 AND retry_count=2 AND refresh_error='offline' AND input_fingerprint='fp' AND binary_version='fp' AND last_success_at IS NOT NULL AND retry_at IS NOT NULL AND json_extract(catalog_json,'$.models[0].id')='kept' AND json_extract(metadata_json,'$.binary')='codex' AND json_extract(metadata_json,'$.scope') IS NULL AND json_extract(catalog_json,'$.metadata.scope') IS NULL`, 1)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE agent_model_catalog SET generation=78 WHERE agent_id='codex'`)
	forkExec(t, db, `INSERT INTO agent_model_catalog(agent_id,catalog_json,source,fetched_at) VALUES('claude-code','{}','cli',CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='active' AND json_extract(payload,'$.kind')='model_catalog'`, 2)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='archived'`, 0)
	if _, err := db.Exec(`INSERT INTO agent_model_catalog(agent_id,catalog_json,source,fetched_at) VALUES('codex','{}','cli',CURRENT_TIMESTAMP)`); err == nil {
		t.Fatal("duplicate agent catalog admitted")
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM agent_model_catalog`, 2)
}
