package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/pressly/goose/v3"
)

func TestWorkflowExecutionUpgradeAndTriggers(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "existing", "codex", 1)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkSession(t, db, "new", "codex", 2)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_owners WHERE executor='legacy' AND run_id=''`, 2)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('digest','graph')`)
	if _, err := db.Exec("UPDATE workflow_snapshots SET graph='changed'"); err == nil {
		t.Fatal("snapshot editable")
	}
	const insert = `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
 VALUES(?,'existing',1,'simulation','digest',1,'',0,0,0,'','',X'01')`
	forkExec(t, db, insert, "run")
	if _, err := db.Exec(insert, "second"); err == nil {
		t.Fatal("second owner allowed")
	}
	forkExec(t, db, `UPDATE workflow_runs SET revision=1`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='existing' AND json_extract(payload,'$.workflowRun')='run'`, 1)
	forkExec(t, db, `UPDATE task_workflows SET epoch=epoch+1 WHERE task_id='existing'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_runs WHERE active=1`, 0)
}

func TestLiveWorkflowUpgradeKeepsSimulationReceipts(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "old", "codex", 1)
	if err := goose.UpTo(db, "migrations", 20261222155346722); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('digest','graph')`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='simulation',run_id='run' WHERE root='old'`)
	forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
 VALUES('run','old',1,'simulation','digest',1,'',0,0,0,'','',X'01')`)
	forkExec(t, db, `INSERT INTO workflow_signals VALUES('run','key','ready',1,X'02',0,'receipt')`)
	forkExec(t, db, `INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status)
 VALUES('cmd','run',1,'path',X'01','hash','',0,'claimed')`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_signals s JOIN workflow_owners o USING(run_id) WHERE o.executor='simulation' AND s.receipt='receipt'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_queue_blocks`, 0)
	forkExec(t, db, `INSERT INTO workflow_queue_blocks VALUES('cmd','item',1)`)
	forkExec(t, db, `INSERT INTO workflow_rechecks VALUES('run','request','cmd','digest','daemon-control',1)`)
	forkExec(t, db, `DELETE FROM workflow_commands WHERE effect_key='cmd'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_rechecks`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_queue_blocks`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
}

func TestWorkflowOpeningWithdrawalUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "lead", "codex", 1)
	if err := goose.UpTo(db, "migrations", 20261223011714076); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('current','{"Version":2}')`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',snapshot='current',request_id='bound' WHERE root='lead'`)
	forkExec(t, db, `INSERT INTO workflow_chat_openings VALUES('lead',1,'caller',CURRENT_TIMESTAMP)`)
	for _, id := range []string{"other", "bound"} {
		forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,created_at,updated_at) VALUES(?,'hash','caller','spawn','{}','lead',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `UPDATE coordination_work_requests SET phase='finished',completed_at=CURRENT_TIMESTAMP,outcome='cancelled' WHERE id='other'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings WHERE withdrawn=0 AND sender='caller' AND epoch=1`, 1)
	forkExec(t, db, `UPDATE coordination_work_requests SET phase='finished',completed_at=CURRENT_TIMESTAMP,outcome='interrupted' WHERE id='bound'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings`, 0)
}

func TestWorkflowCatalogueUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	if err := goose.UpTo(db, "migrations", 20261223025829468); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM workflow_catalogue", 0)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES('p','team.first@1',1,1,'source')`)
	if _, err := db.Exec("UPDATE workflow_catalogue SET source='changed'"); err == nil {
		t.Fatal("mutable publication")
	}
}

func TestWorkflowAgentCutover(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261223121937141); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('obsolete','{"Version":1}'),('current','{"Version":2}')`)
	for i, id := range []string{"ordinary", "before", "after", "current", "switched"} {
		forkSession(t, db, id, "codex", i+1)
		if id == "ordinary" {
			continue
		}
		snap := "obsolete"
		if id == "current" {
			snap = id
		}
		forkExec(t, db, `UPDATE workflow_owners SET executor='engine',workflow_ref='team.doc@1',snapshot=?,run_id=? WHERE root=?`, snap, id, id)
		forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint,active)
 VALUES(?,?,1,'engine',?,1,'',0,0,0,'','',X'01',?)`, id, id, snap, id != "after" && id != "switched")
		forkExec(t, db, `INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status) VALUES(?,?,1,'step',X'01','hash','',0,'claimed')`, id, id)
	}
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at,task_parent_id) VALUES('child','p',6,'worker','codex','chat','/repo',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'before')`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='legacy',workflow_ref='',snapshot='',run_id='' WHERE root='switched'`)
	forkExec(t, db, `UPDATE task_workflows SET epoch=epoch+1 WHERE task_id='switched'`)
	forkExec(t, db, `INSERT INTO task_cost_limits(task_id,max_cost_usd,reported_cost_usd) VALUES('switched',10,7.25)`)
	forkExec(t, db, `INSERT INTO task_groups(id,project_id,name,name_key,request_id,original_name,max_cost_usd) VALUES('shared','p','Shared','shared','create','Shared',10)`)
	forkExec(t, db, `INSERT INTO task_group_memberships(task_id,group_id) VALUES('ordinary','shared'),('before','shared')`)
	forkExec(t, db, `INSERT INTO workflow_reader_receipts(effect_key,binding,pass,harness,model,cost_usd) VALUES
        ('switched','','','codex','model',7.25),('before','','','codex','model',1.5),('after','','','codex','model',NULL)`)
	// Cumulative samples share a native counter. Only the final $6 and
	// the independent child's $0.50 contribute alongside the $1.50 receipt.
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,created_at,updated_at)
        VALUES('lead-chat','session','before',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),('child-chat','session','child',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_usage_samples(id,conversation_id,owner_kind,owner_id,controller_generation,harness,sampled_at,context_reported,cost_reported,context_used,context_window,input_tokens,output_tokens,cached_tokens,total_tokens,cost,currency) VALUES
        ('a','lead-chat','session','before','gen','codex',CURRENT_TIMESTAMP,0,1,0,0,0,0,0,0,4,'USD'),
        ('b','lead-chat','session','before','gen','codex',CURRENT_TIMESTAMP,0,1,0,0,0,0,0,0,6,'USD'),
        ('c','child-chat','session','child','gen','claude-code',CURRENT_TIMESTAMP,0,1,0,0,0,0,0,0,0.5,'USD')`)
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at,task_parent_id) VALUES('manual','p',7,'worker','codex','chat','/repo',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'switched')`)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,created_at,updated_at) VALUES('manual-work','hash','switched','send','{}','manual',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES('p','team.doc@1',1,1,'session: fresh','[]'),('p','team.caller@1',1,0,'call: team.doc@1','[]'),('p','team.keep@1',1,1,'{"session":"lead"}','[]')`)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES
	('p','team.doc@10',1,1,'session: lead','[]'),
	('p','team.data@1',1,0,'agents: {}
steps: [{transform: {call: team.doc@1, session: fresh}}]','[]'),
	('p','team.other@1',1,0,'steps: [{call: team.doc@10}]','[]'),
	('p','team.prompt@1',1,0,'prompt: "session: fresh" # call: team.doc@1','[]'),
	('p','team.partial@1',1,0,'session: fresh
steps: [','[]'),
	('p','team.deep@1',1,0,'{"steps":[{"call":"team.caller@1"}]}','[]')`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	for i, id := range []string{"unrelated", "dependent", "obsolete"} {
		settings := "{}"
		if id == "obsolete" {
			settings = `{"workflowRef":"team.doc@1","workflowSnapshot":"obsolete"}`
		}
		forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES(?,'p','lane',?,'brief',?,'hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, i, settings)
	}
	forkExec(t, db, `INSERT INTO work_queue_dependencies VALUES('dependent','obsolete')`)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,created_at,updated_at) VALUES('launch','hash','ordinary','spawn','{"spawn":{"workflowRef":"team.caller@1"}}',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	s := store.NewStore(db, db)
	checkSpend := func(members int, taskUSD, groupUSD float64) {
		t.Helper()
		b, err := s.TaskCostLimit(t.Context(), "switched")
		if err != nil || b.MaxCostUSD == nil || *b.MaxCostUSD != 10 || b.ReportedCostUSD != taskUSD {
			t.Errorf("switched task budget: %+v, %v, want %v spent", b, err, taskUSD)
		}
		groups, err := s.TaskGroupCosts(t.Context(), "p", "shared")
		if err != nil || len(groups) != 1 {
			t.Fatalf("group: %+v, %v", groups, err)
		}
		g := groups[0]
		if g.MaxCostUSD == nil || *g.MaxCostUSD != 10 || g.TaskCount != members || g.ReportedCostUSD == nil || *g.ReportedCostUSD != groupUSD {
			t.Errorf("shared budget: %+v, want %v spent across %d tasks", g, groupUSD, members)
		}
	}
	interrupted := errors.New("unconfirmed shutdown")
	if err := s.DeleteObsoleteWorkflows(t.Context(), func(ctx context.Context, id domain.SessionID) error {
		if id == "before" {
			return interrupted
		}
		return nil
	}); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	checkSpend(2, 7.25, 8)
	// Interrupt inside the removal transaction after the charges have
	// been transferred. Both the transfer and deletion must roll back.
	forkExec(t, db, `CREATE TRIGGER interrupt_cutover BEFORE DELETE ON sessions WHEN OLD.id='before' BEGIN SELECT RAISE(ABORT,'interrupted'); END`)
	if err := s.DeleteObsoleteWorkflows(t.Context(), func(context.Context, domain.SessionID) error { return nil }); err == nil {
		t.Fatal("cutover committed despite interruption")
	}
	forkExec(t, db, `DROP TRIGGER interrupt_cutover`)
	checkSpend(2, 7.25, 8)
	if err := s.SetHarnessCostSetting(t.Context(), domain.HarnessCodex, false); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT count(*) FROM obsolete_workflow_roots`, 2)
	forkCount(t, db, `SELECT count(*) FROM workflow_catalogue WHERE ref IN ('team.doc@1','team.caller@1','team.deep@1')`, 0)
	forkCount(t, db, `SELECT count(*) FROM workflow_catalogue`, 6)
	forkCount(t, db, `SELECT count(*) FROM coordination_work_requests WHERE wake_suppressed AND outcome='cancelled'`, 1)
	forkCount(t, db, `SELECT count(*) FROM work_queue_dependencies d JOIN work_queue_items i ON i.id=d.dependency_id WHERE i.outcome='cancelled' AND i.settings_json='{}'`, 1)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
		s = store.NewStore(db, db)
		if err := s.DeleteObsoleteWorkflows(t.Context(), func(ctx context.Context, id domain.SessionID) error {
			if id != "before" && id != "after" && id != "child" {
				t.Fatalf("unrelated stop %s", id)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishCoordinationWork(t.Context(), "launch", "completed", "late callback", "", time.Now()); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, `SELECT count(*) FROM coordination_work_requests WHERE id='launch' AND outcome='cancelled' AND result_excerpt=''`, 1)
		checkSpend(1, 0, 0.5)
		if err := s.SetHarnessCostSetting(t.Context(), domain.HarnessCodex, true); err != nil {
			t.Fatal(err)
		}
		checkSpend(1, 7.25, 8)
		if err := s.SetHarnessCostSetting(t.Context(), domain.HarnessCodex, false); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, `SELECT count(*) FROM sessions`, 4)
		forkCount(t, db, `SELECT count(*) FROM coordination_work_requests WHERE id='manual-work' AND phase='pending'`, 1)
		forkCount(t, db, `SELECT count(*) FROM workflow_runs WHERE root='switched'`, 0)
		forkCount(t, db, `SELECT count(*) FROM workflow_owners`, 3)
		forkCount(t, db, `SELECT count(*) FROM workflow_commands WHERE run_id<>'current'`, 0)
		forkCount(t, db, `SELECT count(*) FROM workflow_snapshots`, 1)
		forkCount(t, db, `SELECT count(*) FROM work_queue_items WHERE state='pending'`, 2)
	}
	if err := s.SetHarnessCostSetting(t.Context(), domain.HarnessCodex, true); err != nil {
		t.Fatal(err)
	}
	// The surviving ordinary member can spend only the remaining $2.
	conv, err := s.CreateConversation(t.Context(), "ordinary-chat", domain.ConversationScopeSession, "p", "ordinary", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cost := 2.0
	if err := s.RecordConversationUsageSample(t.Context(), domain.ConversationUsageSample{ID: "ordinary-charge", ConversationID: conv.ID, Owner: domain.SessionConversationOwner("ordinary"), Harness: domain.HarnessCodex, ControllerGeneration: "gen", SampledAt: time.Now(), CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}); err != nil {
		t.Fatal(err)
	}
	checkSpend(1, 7.25, 10)
	forkCount(t, db, `SELECT COUNT(*) FROM task_groups WHERE id='shared' AND cost_held`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_group_stops WHERE task_id='ordinary' AND pending`, 1)
	if err := goose.Down(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	checkSpend(1, 7.25, 10)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='workflow_reader_receipts'`, 0)
}

func TestWorkflowAgentCutoverPauses(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261223121937141); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	for i, id := range []string{"obsolete", "ordinary", "requester", "unrelated"} {
		forkSession(t, db, id, "codex", i+1)
	}
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at,task_parent_id) VALUES('child','p',5,'worker','codex','chat','/repo',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'obsolete')`)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('old','{"Version":1}')`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',snapshot='old' WHERE root='obsolete'`)
	for _, p := range []struct{ id, caller, target, state, published string }{
		{"orphan", "child", "ordinary", "paused", "paused"},
		{"unpublished", "obsolete", "ordinary", "cancelled", "requested"},
		{"removed-target", "requester", "obsolete", "paused", "paused"},
		{"keep", "requester", "unrelated", "paused", "paused"},
	} {
		forkExec(t, db, `INSERT INTO cooperative_pauses(id,caller_session_id,target_session_id,checkpoint,reason,state,published_state,resume_delivery_id,created_at,updated_at) VALUES(?,?,?,'before launch','wait',?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, p.id, p.caller, p.target, p.state, p.published, domain.CoordinationWorkDeliveryID(domain.PauseDeliveryID(p.id, "resume")))
		if p.state == "cancelled" {
			forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,target_session_id,operation,payload_json,created_at,updated_at)
            VALUES(?,'hash',?,?,'steer',json_object('pauseId',?,'pauseStage','cancel'),CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, domain.PauseDeliveryID(p.id, "cancel"), p.caller, p.target, p.id)
			continue
		}
		// Ready notices are sent from the requester to itself, even when
		// the lead being reported on belongs to the removed task.
		forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,target_session_id,operation,payload_json,created_at,updated_at)
        VALUES(?,'hash',?,?,'send',json_object('pauseId',?,'pauseStage','ready'),CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, domain.PauseDeliveryID(p.id, "ready"), p.caller, p.caller, p.id)
	}
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,current_session_id,created_at,updated_at) VALUES('chat','session','requester','requester',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	for i, id := range []string{"removed-target", "keep"} {
		forkExec(t, db, `INSERT INTO conversation_turns(id,conversation_id,handled_by_session_id,state,requested_at) VALUES(?,'chat','requester','queued',CURRENT_TIMESTAMP)`, id)
		forkExec(t, db, `INSERT INTO conversation_messages(id,conversation_id,turn_id,sequence,role,origin,client_message_id,created_at,updated_at) VALUES(?,'chat',?,?,'user','automation',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, id, i+1, domain.CoordinationWorkDeliveryID(domain.PauseDeliveryID(id, "ready")))
	}
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
		s := store.NewStore(db, db)
		if err := s.DeleteObsoleteWorkflows(t.Context(), func(context.Context, domain.SessionID) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if active, err := s.CooperativePauseActive(t.Context(), "ordinary"); err != nil || active {
			t.Errorf("surviving target still paused: %v, %v", active, err)
		}
		if held, err := s.CooperativePauseInputHeld(t.Context(), "ordinary", "automation"); err != nil || held {
			t.Errorf("input still held: %v, %v", held, err)
		}
		pauses, err := s.ListCooperativePauses(t.Context())
		if err != nil || len(pauses) != 1 || pauses[0].ID != "keep" || pauses[0].State != "paused" {
			t.Errorf("unexpected checkpoint work: %+v, %v", pauses, err)
		}
		forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE phase='finished' AND outcome='cancelled' AND wake_suppressed`, 3)
		forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE phase='pending' AND json_extract(payload_json,'$.pauseId')='keep'`, 1)
		forkCount(t, db, `SELECT COUNT(*) FROM conversation_turns WHERE id='removed-target' AND state='cancelled'`, 1)
		forkCount(t, db, `SELECT COUNT(*) FROM conversation_turns WHERE id='keep' AND state='queued'`, 1)
	}
}

func TestWorkflowComparisonCutover(t *testing.T) {
	dir := t.TempDir()
	db := openForkBaselineTestDBIn(t, dir)
	if err := goose.UpTo(db, "migrations", 20261223141310757); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES
	('p','old@1',1,1,'sourceScope: {}','[]'),
	('p','parent@1',1,1,'steps: [{call: old@1}]','[]'),
	('p','outer@1',1,0,'steps: [{call: parent@1}]','[]'),
	('p','panel@1',1,1,'inputs: {head: Head}','[]'),
	('p','compatible@1',1,1,'prompt: "sourceScope: {}"','[]')`)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES
	('old','{"Version":2,"Sources":{"old@1":"steps: [{with: {source: $ctx.source}}]"}}'),
	('compatible','{"Version":2,"Sources":{"compatible@1":"prompt: Head"}}')`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	for i, id := range []string{"ordinary", "old", "compatible"} {
		forkSession(t, db, id, "codex", i+1)
		if i == 0 {
			continue
		}
		forkExec(t, db, `UPDATE workflow_owners SET executor='engine',workflow_ref=?||'@1',snapshot=?,run_id=? WHERE root=?`, id, id, id, id)
		forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint,active)
 VALUES(?,?,1,'engine',?,1,'',0,0,0,'','',X'01',1)`, id, id, id)
		forkExec(t, db, `INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status) VALUES(?,?,1,'step',X'01','hash','',0,'claimed')`, id, id)
		forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES(?,'p','lane',?,'brief',json_object('workflowSnapshot',?),'hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, i, id)
		forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,created_at,updated_at) VALUES(?,'hash','ordinary','spawn',json_object('spawn',json_object('workflowRef',?||'@1')),CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, id)
	}
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at,task_parent_id) VALUES('child','p',4,'worker','codex','chat','/repo',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'old')`)
	// The approved selection has a snapshot. A pending draft can
	// reference only an obsolete caller, and must never fall back.
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,draft,prompt,settings_json,creation_hash,created_at,updated_at)
    VALUES('draft','p','lane',3,1,'brief','{"workflowRef":"parent@1"}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	for i, id := range []string{"paused", "settled"} {
		forkSession(t, db, id, "codex", i+5)
		forkExec(t, db, `UPDATE task_workflows SET lifecycle=? WHERE task_id=?`, []string{"on_hold", "completed"}[i], id)
		forkExec(t, db, `UPDATE workflow_owners SET executor='engine',workflow_ref='old@1',snapshot='old',run_id=? WHERE root=?`, id, id)
		forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint,active)
        VALUES(?,?,1,'engine','old',1,'',0,0,0,'','',X'01',?)`, id, id, id == "paused")
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	s := store.NewStore(db, db)
	interrupted := errors.New("stop interrupted")
	if err := s.DeleteObsoleteWorkflows(t.Context(), func(context.Context, domain.SessionID) error { return interrupted }); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT count(*) FROM obsolete_workflow_roots", 3)
	stopped := map[domain.SessionID]int{}
	for range 2 {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db = openMigratedTestDBIn(t, dir)
		s = store.NewStore(db, db)
		if err := s.DeleteObsoleteWorkflows(t.Context(), func(_ context.Context, id domain.SessionID) error { stopped[id]++; return nil }); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishCoordinationWork(t.Context(), "old", "completed", "late result", "", time.Now()); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, `SELECT count(*) FROM coordination_work_requests WHERE id='old' AND outcome='cancelled' AND wake_suppressed AND result_excerpt=''`, 1)
		forkCount(t, db, `SELECT count(*) FROM work_queue_items WHERE id='compatible' AND state='pending'`, 1)
		forkCount(t, db, `SELECT count(*) FROM obsolete_workflow_roots`, 0)
		forkCount(t, db, `SELECT count(*) FROM workflow_runs WHERE root='compatible' AND active`, 1)
		forkCount(t, db, `SELECT count(*) FROM workflow_owners WHERE root='ordinary' AND executor='legacy'`, 1)
	}
	if len(stopped) != 4 || stopped["paused"] != 1 || stopped["settled"] != 1 || stopped["old"] != 1 || stopped["child"] != 1 {
		t.Fatal(stopped)
	}
	for _, table := range []string{"workflow_runs", "workflow_commands", "work_queue_items", "workflow_snapshots", "workflow_catalogue"} {
		forkCount(t, db, "SELECT count(*) FROM "+table, 1)
	}
	forkCount(t, db, "SELECT count(*) FROM sessions WHERE id IN ('ordinary','compatible')", 2)
	forkCount(t, db, "SELECT count(*) FROM workflow_commands WHERE run_id='compatible' AND status='claimed'", 1)
	forkCount(t, db, "SELECT count(*) FROM coordination_work_requests WHERE id='old' AND outcome='cancelled' AND wake_suppressed", 1)
	forkCount(t, db, "SELECT count(*) FROM coordination_work_requests WHERE id='compatible' AND phase='pending'", 1)
}

func TestWorkflowUnusedOpenedContractAfterUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(goose.UpTo(db, "migrations", 20261223141310757))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "lead", "codex", 1)
	// A native 05A copy can completely omit the opened milestone while
	// retaining the unused registered contract in its immutable snapshot.
	const ref = "team.native@1"
	src := strings.Replace(flow.Implementation, "ao.implementation@1", ref, 1)
	src = src[:strings.Index(src, "types:")] + src[strings.Index(src, "inputs:"):]
	src = strings.Replace(src, "opened: PullRequest, ", "", 1)
	src = src[:strings.Index(src, "  - id: observed")] + src[strings.Index(src, "  - id: readyForHuman"):]
	reg := flow.SimulationRegistry()
	delete(reg.Types, "PullRequest")
	reg.Opaque["Head"] = nil
	opened := reg.Facts["ao.prOpened"]
	opened.Result = "Head"
	reg.Facts["ao.prOpened"] = opened
	p, err := flow.Compile(ref, map[string]string{ref: src}, reg)
	check(err)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES(?,?)`, p.Digest(), p.Snapshot())
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',workflow_ref=?,snapshot=?,provisioned=1 WHERE root='lead'`, ref, p.Digest())
	check(goose.Up(db, "migrations"))
	ctx := t.Context()
	s := store.NewStore(db, db)
	check(s.DeleteObsoleteWorkflows(ctx, func(context.Context, domain.SessionID) error { return errors.New("stopped compatible task") }))
	raw, err := s.WorkflowGraph(ctx, p.Digest())
	check(err)
	p, err = flow.PinnedImplementation(raw, p.Digest(), ref, false, false)
	check(err)
	c := &svc.Coordinator{Store: s}
	run := svc.Run{Root: "lead", ID: "native"}
	pr := domain.PullRequest{URL: "https://github.com/org/repo/pull/1", SessionID: run.Root, Number: 1, HeadSHA: "head", BaseSHA: "base", UpdatedAt: time.Now(), AutoInjectCI: true, CI: domain.CIFailing}
	_, err = s.SetSessionAutoInjectCI(ctx, run.Root, true, time.Now())
	check(err)
	checks := []domain.PullRequestCheck{{Name: "test", Status: domain.PRCheckFailed, CommitHash: pr.HeadSHA, URL: "run/1"}}
	check(s.WriteSCMObservation(ctx, pr, checks, nil, nil, nil, ports.ReviewWriteReplace))
	a := &svc.Implementation{Coordinator: c, Run: run, Plan: p, Lifecycle: lifecycle.New(s, nil)}
	o, err := a.Claims(ctx, flow.RunState{}, "baseline")
	check(err)
	check(c.Start(ctx, svc.Launch{Live: true, Run: run, Epoch: 1, Policy: 1, Plan: p, Inputs: flow.Record{"prompt": "brief", "files": []any{}}, Context: flow.Record{"assign": false}, Baseline: o}))
	check(a.CaptureSCM(ctx, "sample", scm.RecordedObservation(pr, checks)))
	v, err := c.View(ctx, run)
	check(err)
	if len(v.State.Pending) != 1 {
		t.Fatalf("lost CI reaction: %+v", v.State.Facts)
	}
	for _, e := range v.State.Pending {
		if e.Name != "ao.sendCI" {
			t.Fatal(e.Name)
		}
	}
}

func TestWorkflowLibraryUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261223160744939); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES('p','team.first@1',3,1,'original','[]'),('p','team.first@2',7,0,'steps: [','[]')`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_families WHERE family='team.first' AND generation=1 AND NOT archived`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_catalogue WHERE revision=3 AND source='original' AND published`, 1)
	if _, err := db.Exec("UPDATE workflow_catalogue SET source='changed'"); err == nil {
		t.Fatal("mutable publication")
	}
}

func TestWorkflowLocalAgentCutover(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261225072507514); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/one',CURRENT_TIMESTAMP),('q','/two',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "lead", "codex", 1)
	forkSession(t, db, "native", "codex", 2)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES
 ('p','team.old@1',5,1,'steps: [{agent: unknown, session: fresh}]','[]'),
 ('p','team.old@2',3,0,'agents: {unknown: {template: ao.test-reader@1}}
steps: [{agent: unknown, session: fresh}]','null'),
 ('p','team.middle@1',2,1,'steps: [{parallel: [{call: team.old@1}]}]','[]'),
 ('p','team.outer@1',4,0,'watch: [{steps: [{then: [{call: team.middle@1}]}]}]','[]'),
 ('p','team.custom@1',1,0,'roles: {}','[]'),
 ('p','team.overrides@1',1,0,'steps: [','[{"role":"old"}]'),
 ('p','team.notes@1',1,0,'steps: [{transform: {agent: unknown, call: team.old@1}}] # roles:','[]'),
 ('p','template:team.old@3',1,1,'inputs: {roles: Text}','[]'),
 ('q','team.old@1',1,0,'steps: [','[]'),
 ('q','team.outer@1',1,1,'steps: [{call: team.old@1}]','[]')`)
	forkExec(t, db, `INSERT INTO workflow_families(project_id,family) SELECT DISTINCT project_id,substr(ref,1,instr(ref,'@')-1) FROM workflow_catalogue`)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES
 ('obsolete','{"Root":"team.outer@1","Sources":{"team.outer@1":"steps: [{call: team.old@1}]","team.old@1":"steps: [{agent: writer, session: fresh}]"}}'),
 ('compatible','{"Root":"team.outer@1","Sources":{"team.outer@1":"steps: [{agent: task.lead, session: lead}]","team.old@1":"roles: {}"},"Registry":{"Roles":{"writer":{}}}}')`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',run_id=root,workflow_ref='team.outer@1',snapshot=CASE root WHEN 'lead' THEN 'obsolete' ELSE 'compatible' END`)
	forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
 SELECT root,root,1,'engine',snapshot,1,'',0,0,0,'','',X'01' FROM workflow_owners`)
	forkExec(t, db, `INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status,agent_request) VALUES
 ('effect','lead',1,'a',X'01','hash','shared',0,'claimed','delivery'),
 ('pending','lead',1,'b',X'01','hash','',0,'pending',''),
 ('done','lead',1,'c',X'01','hash','',0,'settled',''),
 ('safe','native',1,'a',X'01','hash','',0,'pending','')`)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,created_at,updated_at) VALUES
 ('delivery','hash','lead','spawn','{}','dispatching',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('queue','hash','lead','spawn','{"spawn":{"workflowSnapshot":"obsolete"}}','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('unrelated','hash','lead','spawn','{"spawn":{"workflowSnapshot":"compatible"}}','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	for i, digest := range []string{"obsolete", "compatible"} {
		forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES(?,'p','lane',?,'saved brief',json_object('workflowRef','team.outer@1','workflowSnapshot',?),'hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, digest, i, digest)
	}
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, "SELECT count(*) FROM workflow_catalogue", 5)
		forkCount(t, db, "SELECT count(*) FROM removed_workflow_versions WHERE project_id='p'", 5)
		forkCount(t, db, "SELECT count(*) FROM workflow_families WHERE project_id='p' AND family='team.outer' AND generation=2 AND draft_floor=4", 1)
		forkCount(t, db, "SELECT count(*) FROM workflow_runs WHERE id='lead' AND NOT active AND blocked AND revision=1", 1)
		forkCount(t, db, "SELECT count(*) FROM workflow_runs WHERE id='native' AND active AND revision=0", 1)
		forkCount(t, db, "SELECT count(*) FROM workflow_commands WHERE status='inspection' AND superseded AND generation=1 AND agent_request='delivery'", 1)
		forkCount(t, db, "SELECT count(*) FROM workflow_commands WHERE status='retired' OR status='settled' OR (run_id='native' AND status='pending')", 3)
		forkCount(t, db, "SELECT count(*) FROM coordination_work_requests WHERE blocked_reason<>''", 2)
		if _, err := db.Exec("UPDATE coordination_work_requests SET phase='dispatching' WHERE id='queue'"); err == nil || !strings.Contains(err.Error(), "Inspect") {
			t.Fatal("queued dispatch not fenced", err)
		}
		forkCount(t, db, "SELECT count(*) FROM work_queue_items WHERE prompt='saved brief' AND json_extract(settings_json,'$.workflowSnapshot')=id AND (error='' AND id='compatible' OR error LIKE 'Obsolete%' AND id='obsolete')", 2)
		s := store.NewStore(db, db)
		if work, found, err := s.GetCoordinationWork(t.Context(), "delivery"); err != nil || !found || !strings.Contains(work.BlockedReason, "Inspect") {
			t.Fatal(err)
		}
		outstanding, err := s.ListOutstandingCoordinationWork(t.Context(), 10)
		if err != nil || len(outstanding) != 1 || outstanding[0].ID != "unrelated" {
			t.Fatal(outstanding, err)
		}
		if _, err = db.Exec("INSERT INTO workflow_catalogue VALUES('p','team.old@1',6,1,'new')"); err == nil {
			t.Fatal("reused obsolete version")
		}
	}
}

func TestWorkflowInputDraftUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261225101641829); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','test',1,CURRENT_TIMESTAMP)`)
	const insert = `INSERT INTO work_queue_items(id,project_id,lane_id,position,draft,prompt,settings_json,creation_hash,created_at,updated_at) VALUES(?,'p','lane',?,?,?,?,'hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`
	forkExec(t, db, insert, "existing", 1, false, "original question", "{}")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT count(*) FROM work_queue_items WHERE id='existing' AND prompt='original question' AND revision=1`, 1)
	forkCount(t, db, `SELECT count(*) FROM change_log WHERE json_extract(payload,'$.itemId')='existing'`, 1)
	forkExec(t, db, insert, "draft", 2, true, "", `{"workflowRef":"team.study@1"}`)
	if _, err := db.Exec("UPDATE work_queue_items SET draft=FALSE WHERE id='draft'"); err == nil {
		t.Fatal("empty approval")
	}
	forkExec(t, db, `UPDATE work_queue_items SET prompt='ready',draft=FALSE WHERE id='draft'`)
	forkCount(t, db, `SELECT count(*) FROM change_log WHERE json_extract(payload,'$.itemId')='draft'`, 2)
}

func TestWorkflowAgentTurnsUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "task", "codex", 1)
	if err := goose.UpTo(db, "migrations", 20261226042159209); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('digest','graph')`)
	forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
 VALUES('run','task',1,'simulation','digest',1,'',0,0,0,'','',X'01')`)
	for _, phase := range []string{"pending", "dispatching", "running"} {
		forkExec(t, db, `INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status,agent_request,generation)
 VALUES(?,'run',1,'path',X'01','hash','',0,'claimed',?,1)`, phase, "wf-agent-"+phase)
		forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,wake_suppressed,created_at,updated_at)
 VALUES(?, 'hash','task','spawn','{"message":"old"}',?,1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, "wf-agent-"+phase, phase)
	}
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,created_at,updated_at)
 VALUES('ordinary','hash','task','spawn','{"message":"old"}','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT count(*) FROM coordination_work_requests WHERE id='wf-agent-pending' AND phase='finished' AND outcome='cancelled' AND payload_json='{}'`, 1)
	forkCount(t, db, `SELECT count(*) FROM coordination_work_requests WHERE phase<>'finished' AND outcome='' AND payload_json='{"message":"old"}'`, 3)
	forkCount(t, db, `SELECT count(*) FROM workflow_commands WHERE agent_generation=0 AND agent_previous=''`, 3)
	forkCount(t, db, `SELECT count(*) FROM pragma_foreign_key_check`, 0)
}
