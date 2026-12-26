package sqlite

import (
	"encoding/json"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

func TestWorkflowNamedOutputsCutover(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261226022644520))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "history", "codex", 1)
	const two = `{"outputs":{"a":"Artifact","b":"Artifact"}}`
	for id, doc := range map[string]string{"guess": two, "held": two, "nested": two,
		"single":   `{"outputs":{"a":"Artifact","b":"Artifact?"}}`,
		"explicit": `{"outputs":{"a":"Artifact","b":"Artifact"},"deliverable":"b"}`} {
		owner := "team.report@1"
		if id == "nested" {
			owner = ""
		}
		raw, err := json.Marshal(map[string]any{"Registry": map[string]string{"OutputOwner": owner}, "Sources": map[string]string{"ao.output@1": doc}})
		require.NoError(t, err)
		forkExec(t, db, `INSERT INTO workflow_snapshots VALUES(?,?)`, id, string(raw))
	}
	forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint,active)
 VALUES('old','history',1,'engine','guess',1,'',0,0,0,'','',X'01',0),
 ('owned','history',2,'engine','held',1,'',0,0,0,'','',X'01',1)`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',snapshot='held',run_id='owned',workflow_ref='team.report@1' WHERE root='history'`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at)
 VALUES('item','p','lane',1,'saved brief','{"workflowRef":"team.report@1","workflowSnapshot":"guess","other":true}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.NoError(t, goose.Up(db, "migrations"))
	forkCount(t, db, `SELECT count(*) FROM workflow_snapshots WHERE digest='guess'`, 0)
	forkCount(t, db, `SELECT count(*) FROM workflow_snapshots`, 4)
	forkCount(t, db, `SELECT count(*) FROM workflow_runs WHERE id='old' OR active`, 0)
	forkCount(t, db, `SELECT count(*) FROM workflow_owners WHERE obsolete_agents AND run_id='owned' AND executor='engine'`, 1)
	forkCount(t, db, `SELECT count(*) FROM removed_workflow_graphs WHERE digest='held'`, 1)
	forkCount(t, db, `SELECT count(*) FROM work_queue_items WHERE id='item' AND draft AND state='pending' AND prompt='saved brief' AND json_extract(settings_json,'$.other') AND json_extract(settings_json,'$.workflowSnapshot') IS NULL`, 1)
}
