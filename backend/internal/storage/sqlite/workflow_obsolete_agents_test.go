package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

func TestWorkflowObsoleteAgentFamilies(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261225072507514))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP),('q','/two',CURRENT_TIMESTAMP)`)
	source := func(ref string) string {
		return strings.Replace(flow.Implementation, domain.ImplementationWorkflow, ref, 1)
	}
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES
 ('p','team.old@1',1,1,'roles: {}','[]'),
 ('p','team.old@2',3,0,?,'[]'),
 ('p','team.build@1',1,1,?,'[]'),
 ('p','team.build@2',1,1,'roles: {}','[]'),
 ('p','team.multi@1',1,1,?,'[]'),
 ('p','team.multi@2',1,1,'roles: {}','[]')`, source("team.old@2"), source("team.build@1"), source("team.multi@1"))
	forkExec(t, db, `INSERT INTO workflow_families(project_id,family,archived) VALUES('p','team.old',1),('p','team.build',0),('p','team.multi',1)`)
	require.NoError(t, goose.Up(db, "migrations"))
	s := store.NewStore(db, db)
	refs, err := s.ReservedWorkflowVersions(t.Context(), "p")
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"team.build@2", "team.multi@2", "team.old@1"}, refs)
	refs, err = s.ReservedWorkflowVersions(t.Context(), "q")
	require.NoError(t, err)
	require.Empty(t, refs)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_families WHERE archived AND family='team.multi'`, 1)
	_, err = s.EditWorkflow(t.Context(), "p", "publish", "", flow.Definition{Ref: "team.old@2", Revision: 3, Source: source("team.old@2")})
	require.NoError(t, err)
	_, err = s.EditWorkflow(t.Context(), "p", "draft", "", flow.Definition{Ref: "team.build@3", Source: source("team.build@3")})
	require.NoError(t, err)
}

func TestWorkflowObsoleteSnapshotDependencies(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261225072507514))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "history", "codex", 1)
	read := func(name string) string {
		b, err := os.ReadFile("../../workflow/testdata/" + name + ".yaml")
		require.NoError(t, err)
		return string(b)
	}
	r := flow.SimulationRegistry()
	r.Templates = map[string]string{"team.impact@2": read("guide-1")}
	root := `apiVersion: ao/v1
id: team.history@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {}
steps:
  - id: check
    call: team.check-change@1
    with: {prompt: $in.prompt, files: $in.files}
  - end: {}`
	plan, err := flow.Compile("team.history@1", map[string]string{"team.history@1": root, "team.check-change@1": read("guide-2")}, r)
	require.NoError(t, err)
	var snap flow.Snapshot
	require.NoError(t, json.Unmarshal([]byte(plan.Snapshot()), &snap))
	doc, err := flow.Import(root)
	require.NoError(t, err)
	doc.Fields["roles"] = flow.Record{}
	snap.Sources[snap.Root] = doc.Canonical()
	raw, err := json.Marshal(snap)
	require.NoError(t, err)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	_, err = flow.Recompile(string(raw), digest)
	require.Error(t, err)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES(?,?),('corrupt',?)`, digest, string(raw), string(raw))
	addRun := func(id, key string, epoch int) {
		forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint,active)
 VALUES(?,'history',?,'engine',?,1,'',0,0,0,'','',X'01',0)`, id, epoch, key)
	}
	addRun("historical", digest, 1)
	for _, ref := range []string{"team.check-change@1", "team.unrelated@1", "team.other@1", "template:team.impact@2", "template:team.unused@2"} {
		src := strings.Replace(flow.Implementation, domain.ImplementationWorkflow, ref, 1)
		if name, ok := strings.CutPrefix(ref, "template:"); ok {
			src = strings.Replace(read("guide-1"), "team.impact@2", name, 1)
		}
		forkExec(t, db, `INSERT INTO workflow_catalogue VALUES('p',?,1,1,?,'[]')`, ref, src)
		forkExec(t, db, `INSERT INTO workflow_families(project_id,family,archived) VALUES('p',?,1)`, flow.FamilyID(ref))
	}
	require.NoError(t, goose.Up(db, "migrations"))
	s := store.NewStore(db, db)
	remove := func(ref string) (flow.Usage, error) {
		return s.ManageWorkflow(t.Context(), "p", flow.LibraryRequest{Action: "deletePermanently", Ref: ref, Generation: 1, Revision: 1})
	}
	removeTemplate := func(ref string) error {
		_, err := s.AgentTemplates(t.Context(), "p", flow.TemplateRequest{Operation: "deletePermanently", Ref: ref, Generation: 1, Revision: 1})
		return err
	}
	usage, err := remove("team.check-change@1")
	require.Error(t, err)
	require.Empty(t, usage.Uncertain)
	require.Contains(t, usage.Uses, "Run · historical")
	require.ErrorContains(t, removeTemplate("team.impact@2"), "saved uses")
	require.NoError(t, removeTemplate("team.unused@2"))
	_, err = remove("team.unrelated@1")
	require.NoError(t, err)
	addRun("damaged", "corrupt", 2)
	usage, err = remove("team.other@1")
	require.Error(t, err)
	require.Contains(t, usage.Uncertain, "Cannot verify Run · damaged")
}

func TestWorkflowObsoleteWorkInspection(t *testing.T) {
	ctx := t.Context()
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261225072507514))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "lead", "codex", 1)
	forkSession(t, db, "target", "codex", 2)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('old','{"Root":"team.old@1","Sources":{"team.old@1":"roles: {}"}}')`)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,target_session_id,target_mode,dispatch_started_at,created_at,updated_at) VALUES
 ('pending','p','lead','spawn','{"spawn":{"workflowSnapshot":"old"}}','pending','','',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('terminal','t','lead','spawn','{"spawn":{"workflowSnapshot":"old"}}','dispatching','target',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('join','j','lead','send','{"afterRequests":["pending","terminal"]}','pending','lead','chat',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, domain.SessionModeTUI)
	forkExec(t, db, `INSERT INTO coordination_join_members(request_id,join_request_id,lead_session_id) VALUES('pending','join','lead'),('terminal','join','lead')`)
	require.NoError(t, goose.Up(db, "migrations"))
	st := store.NewStore(db, db)
	svc := coordination.New(coordination.Deps{Store: st})
	for range 2 {
		pending, err := svc.Get(ctx, "pending")
		require.NoError(t, err)
		require.Contains(t, pending.BlockedReason, "Obsolete")
		require.Equal(t, "pending", pending.Phase)
		require.Equal(t, "join", pending.JoinedBy)
		terminal, err := svc.Get(ctx, "terminal")
		require.NoError(t, err)
		require.Equal(t, "dispatching", terminal.Phase)
		require.Equal(t, domain.SessionID("target"), terminal.TargetSessionID)
		require.NotNil(t, terminal.DispatchStartedAt)
		join, err := svc.Get(ctx, "join")
		require.NoError(t, err)
		require.Len(t, join.Dependencies, 2)
		require.Contains(t, terminal.BlockedReason, "Obsolete")
		require.Equal(t, terminal.BlockedReason, join.Dependencies[1].BlockedReason)
		require.Equal(t, pending.BlockedReason, join.Dependencies[0].BlockedReason)
		require.Equal(t, "dispatching", join.Dependencies[1].Phase)
		require.NoError(t, svc.RunOnce(ctx))
		require.NoError(t, svc.Process(ctx, "pending"))
		require.NoError(t, svc.Process(ctx, "terminal"))
	}
}

func TestWorkflowObsoleteTerminalContinuation(t *testing.T) {
	ctx := t.Context()
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261225072507514))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "lead", "codex", 1)
	forkSession(t, db, "target", "codex", 2)
	forkExec(t, db, `UPDATE sessions SET session_mode='tui' WHERE id='target'`)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('old','{"Root":"team.old@1","Sources":{"team.old@1":"roles: {}"}}')`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at,state,phase,lead_session_id)
 VALUES('item','p','lane',1,'saved brief','{"workflowSnapshot":"old"}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'in_progress','paused','lead')`)
	// The replacement finished before shutdown. Its original still owns the
	// join binding. A second unsubmitted member keeps the join waiting.
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,target_session_id,target_mode,target_launch_id,target_provider_turn_id,outcome,result_excerpt,wake_state,created_at,updated_at,accepted_at,completed_at) VALUES
 ('original','a','lead','send','{}','running','target','tui','first','interrupted','','','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,NULL),
 ('replacement','b','lead','send','{}','finished','target','tui','second','done','completed','saved result','unavailable',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('join','c','lead','send','{"afterRequests":["original","other"]}','pending','lead','chat','','','','','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,NULL,NULL)`)
	forkExec(t, db, `INSERT INTO coordination_join_members(request_id,join_request_id,lead_session_id) VALUES('original','join','lead'),('other','join','lead')`)
	forkExec(t, db, `INSERT INTO work_queue_continuations VALUES('original','replacement','item',1,CURRENT_TIMESTAMP)`)
	require.NoError(t, goose.Up(db, "migrations"))
	st := store.NewStore(db, db)
	for range 2 {
		svc := coordination.New(coordination.Deps{Store: st})
		require.NoError(t, svc.RunOnce(ctx))
		w, err := svc.Get(ctx, "original")
		require.NoError(t, err)
		require.Contains(t, w.BlockedReason, "Obsolete")
		require.Equal(t, "join", w.JoinedBy)
		require.Equal(t, "finished", w.Phase)
		require.Equal(t, "completed", w.Outcome)
		require.Equal(t, "saved result", w.ResultExcerpt)
		require.Equal(t, "second", w.TargetLaunchID)
		require.Equal(t, "done", w.TargetProviderTurnID)
		require.NotNil(t, w.CompletedAt)
		require.Equal(t, "unavailable", w.WakeState)
		require.Nil(t, w.WakeAcceptedAt)
		join, err := svc.Get(ctx, "join")
		require.NoError(t, err)
		require.Equal(t, "pending", join.Phase)
		require.Len(t, join.Dependencies, 2)
		require.Equal(t, "completed", join.Dependencies[0].Outcome)
		require.Equal(t, "unsubmitted", join.Dependencies[1].Phase)
		rows, err := st.ListOutstandingCoordinationWork(ctx, 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, "join", rows[0].ID)
	}
}
