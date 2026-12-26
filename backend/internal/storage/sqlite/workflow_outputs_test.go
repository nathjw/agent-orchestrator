package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

func outputUpgradeDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db := openForkBaselineTestDBIn(t, dir)
	require.NoError(t, goose.UpTo(db, "migrations", 20261226022644520))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	return db, dir
}

func TestWorkflowNamedOutputsCutover(t *testing.T) {
	db, _ := outputUpgradeDB(t)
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

func TestWorkflowNamedOutputsReachability(t *testing.T) {
	const child = "team.child@2"
	for _, tc := range []struct {
		source   string
		obsolete bool
	}{
		{`{"outputs":{"a":"Artifact","b":"Artifact"},"steps":[{"end":{"action":"ao.present"}}]}`, false},
		{`{"steps":[{"wait":"ao.taskCompleted"}]}`, true},
		{`{"watch":[{"event":"ao.planAccepted","steps":[]}]}`, true},
		{`{"steps":[{"action":"ao.merge"}]}`, true},
		{`{"signals":{"planAccepted":"Acceptance"}}`, true},
	} {
		graph, err := json.Marshal(map[string]any{
			"Registry": map[string]string{"OutputOwner": "team.report@1"},
			"Sources": map[string]string{
				"ao.output@1":  `{"outputs":{"result":"Artifact"},"steps":[{"then":[{"call":"team.child@2"}]}]}`,
				child:          tc.source,
				"team.child@3": `{"steps":[{"action":"ao.present"}]}`,
			},
		})
		require.NoError(t, err)
		require.Equal(t, tc.obsolete, obsoletePresentation(string(graph)), tc.source)
	}
}

// Start with a real pinned single-file task and reproduce the old wrappers
// without loading a different compiler or using the current catalogue.
func TestWorkflowNamedOutputsApprovals(t *testing.T) {
	db, _ := outputUpgradeDB(t)
	const ref = "team.report@1"
	const source = `apiVersion: ao/v1
id: team.report@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {report: Artifact}
agents: {writer: {template: ao.impact-reader@1}}
steps:
  - {id: file, agent: writer, session: fresh, prompt: Describe ao.present, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - end: {report: $file}`
	launch, err := (flow.Selection{Ref: ref, Task: domain.TaskPlanning, Harness: "codex", Queued: true}).Resolve([]flow.Definition{{Ref: ref, Source: source, Published: true}})
	require.NoError(t, err)
	for i, tc := range []struct{ name, failure string }{
		{"valid", ""}, {"lead", "Choose the file"}, {"direct", "only the Planning task wrapper"},
	} {
		var snap flow.Snapshot
		require.NoError(t, json.Unmarshal([]byte(launch.Graph), &snap))
		const child = "ao.output@1"
		switch tc.name {
		case "lead":
			if snap.Registry.Roles == nil {
				snap.Registry.Roles = map[string]flow.Role{}
			}
			snap.Registry.BindLead(flow.Role{Harness: "codex", Model: "saved", Bindings: map[string]string{"brief": "in.prompt", "files": "in.files"}})
			doc, err := flow.Import(snap.Sources[child])
			require.NoError(t, err)
			lead := flow.Record{"id": "lead", "agent": "task.lead", "session": "lead", "prompt": "Prepare", "returns": "Receipt", "with": flow.Record{"brief": "$in.prompt", "files": "$in.files"}}
			doc.Fields["steps"] = append([]any{lead}, doc.Fields["steps"].([]any)...)
			snap.Sources[child] = doc.Canonical()
		case "direct":
			snap.Registry.OutputOwner = ""
			snap.Sources[ref] = strings.ReplaceAll(snap.Sources[ref], child, "team.child@1")
			snap.Sources["team.child@1"] = strings.ReplaceAll(snap.Sources[child], child, "team.child@1")
			delete(snap.Sources, child)
		}
		raw, err := json.Marshal(snap)
		require.NoError(t, err)
		key := fmt.Sprintf("%x", sha256.Sum256(raw))
		_, err = flow.Recompile(string(raw), key)
		if tc.failure != "" {
			require.ErrorContains(t, err, tc.failure)
		} else {
			require.NoError(t, err)
			require.Equal(t, launch.Snapshot, key)
		}
		forkExec(t, db, `INSERT INTO workflow_snapshots VALUES(?,?)`, key, string(raw))
		forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at)
 VALUES(?,'p','lane',?,'saved brief',json_object('workflowRef',?,'workflowSnapshot',?),'hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, tc.name, i+1, ref, key)
	}
	require.NoError(t, goose.Up(db, "migrations"))
	forkCount(t, db, `SELECT count(*) FROM work_queue_items WHERE id='valid' AND NOT draft AND json_extract(settings_json,'$.workflowSnapshot') IN (SELECT digest FROM workflow_snapshots)`, 1)
	forkCount(t, db, `SELECT count(*) FROM work_queue_items WHERE id IN ('lead','direct') AND draft AND json_extract(settings_json,'$.workflowSnapshot') IS NULL`, 2)
}

func TestWorkflowNamedOutputsFollowups(t *testing.T) {
	db, dir := outputUpgradeDB(t)
	forkSession(t, db, "lead", "codex", 1)
	forkSession(t, db, "caller", "codex", 2)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('old',json_object('Registry',json_object('OutputOwner','team.report@1'),'Sources',json_object('ao.output@1','{"outputs":{"a":"Artifact","b":"Artifact"}}')))`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at,state,phase,lead_session_id)
 VALUES('item','p','lane',1,'saved brief','{"workflowSnapshot":"old"}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'in_progress','blocked','lead')`)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,target_session_id,target_mode,message_metadata_json,target_provider_turn_id,accepted_at,created_at,updated_at) VALUES
 ('original','a','caller','send','{}','running','lead','tui','{}','received',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('replacement','b','caller','send','{}','pending','lead','chat','{}','',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('queue-followup-one','c','caller','send','{}','pending','lead','chat','{"sourceKind":"queue_notice","intent":"workflow_followup","workItemId":"item"}','',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_continuations VALUES('original','replacement','item',1,CURRENT_TIMESTAMP)`)
	require.NoError(t, goose.Up(db, "migrations"))
	require.NoError(t, db.Close())
	for range 2 {
		db = openMigratedTestDBIn(t, dir)
		svc := coordination.New(coordination.Deps{Store: store.NewStore(db, db)})
		for _, id := range []string{"original", "replacement", "queue-followup-one"} {
			w, err := svc.Get(t.Context(), id)
			require.NoError(t, err)
			require.NotEmpty(t, w.BlockedReason, id)
			if id == "original" {
				require.Equal(t, "running", w.Phase)
				require.Equal(t, "received", w.TargetProviderTurnID)
				require.NotNil(t, w.AcceptedAt)
			} else {
				require.Equal(t, "pending", w.Phase)
			}
			require.NoError(t, svc.Process(t.Context(), id))
		}
		require.NoError(t, svc.RunOnce(t.Context()))
		require.NoError(t, db.Close())
	}
}

type outputArchiveEffects struct{}

func (outputArchiveEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (outputArchiveEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

func TestWorkflowNamedOutputsArchive(t *testing.T) {
	db, _ := outputUpgradeDB(t)
	forkSession(t, db, "done", "codex", 1)
	forkExec(t, db, `UPDATE sessions SET task_type='planning' WHERE id='done'`)
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='completed',completion_reason='accepted',completed_at=CURRENT_TIMESTAMP WHERE task_id='done'`)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('old',json_object('Registry',json_object('OutputOwner','team.report@1'),'Sources',json_object('ao.output@1','{"outputs":{"a":"Artifact","b":"Artifact"}}')))`)
	forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint,active,blocked)
 VALUES('completed','done',1,'engine','old',1,'',0,0,0,'','',X'01',0,0)`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',snapshot='old',run_id='completed',workflow_ref='team.report@1' WHERE root='done'`)
	require.NoError(t, goose.Up(db, "migrations"))
	st := store.NewStore(db, db)
	task, found, err := st.GetTaskWorkflow(t.Context(), "done")
	require.NoError(t, err)
	require.True(t, found)
	archived, err := taskworkflow.New(st, outputArchiveEffects{}).Run(t.Context(), taskworkflow.Request{TaskID: "done", RequestID: "archive", Command: domain.TaskArchive, ExpectedRevision: task.Revision})
	require.NoError(t, err)
	require.Equal(t, domain.TaskArchived, archived.Lifecycle)
	require.Equal(t, task.CompletedAt, archived.CompletedAt)
}
