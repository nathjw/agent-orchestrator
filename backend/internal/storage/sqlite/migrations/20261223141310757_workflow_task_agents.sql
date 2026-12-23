-- +goose Up
-- The old command journal did not bind an AO session and turn. Fence v1
-- ownership before any recovery. Shutdown must finish outside the migration.
CREATE TABLE obsolete_workflow_roots(root TEXT PRIMARY KEY);
CREATE TABLE obsolete_workflow_graphs(digest TEXT PRIMARY KEY);
INSERT INTO obsolete_workflow_graphs SELECT digest FROM workflow_snapshots
 WHERE CASE WHEN json_valid(graph) THEN coalesce(json_extract(graph,'$.Version'),1)=1 ELSE 1 END;
INSERT INTO obsolete_workflow_roots
 SELECT root FROM workflow_owners WHERE executor='engine'
 AND (snapshot IN (SELECT digest FROM obsolete_workflow_graphs)
      OR snapshot NOT IN (SELECT digest FROM workflow_snapshots));

-- Keep only the reported USD readings and their harness eligibility.
-- A surviving task owns its charges. During confirmed deletion a group's
-- charges take over from the departing task in the same transaction.
CREATE TABLE IF NOT EXISTS budget_charges (
 id INTEGER PRIMARY KEY,
 task_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
 group_id TEXT REFERENCES task_groups(id) ON DELETE CASCADE,
 harness TEXT NOT NULL,
 amount REAL NOT NULL CHECK(amount>=0),
 CHECK((task_id IS NULL) <> (group_id IS NULL))
);
CREATE INDEX IF NOT EXISTS budget_charges_task ON budget_charges(task_id);
CREATE INDEX IF NOT EXISTS budget_charges_group ON budget_charges(group_id);
-- Reapplying after a schema downgrade has no source journal. Provide
-- an empty input for this statement only, then drop it in this transaction.
CREATE TABLE IF NOT EXISTS workflow_reader_receipts(effect_key TEXT,harness TEXT,cost_usd REAL);
INSERT INTO budget_charges(task_id,harness,amount)
 SELECT r.root,a.harness,a.cost_usd
 FROM workflow_reader_receipts a JOIN workflow_commands c ON c.effect_key=a.effect_key
 JOIN workflow_runs r ON r.id=c.run_id WHERE a.cost_usd IS NOT NULL;
DROP TABLE workflow_reader_receipts;

-- A task can switch back to ordinary Implementation. Its old engine
-- history has no authority over the current session or its children.
DELETE FROM workflow_runs WHERE executor='engine'
 AND snapshot IN (SELECT digest FROM obsolete_workflow_graphs)
 AND root NOT IN (SELECT root FROM obsolete_workflow_roots);

-- Classify actual YAML fields (including JSON publications). Ignore
-- unparseable drafts and follow exact calls within each project.
CREATE TEMP TABLE obsolete_definitions AS
 WITH RECURSIVE docs AS (
   SELECT project_id,ref,presets,ao_workflow_references(source) AS refs
   FROM workflow_catalogue
 ), affected(project_id,ref) AS (
   SELECT project_id,ref FROM docs WHERE refs IS NOT NULL
     AND (json_array_length(presets)>0 OR json_extract(refs,'$.fresh'))
   UNION
   SELECT d.project_id,d.ref FROM docs d JOIN affected a ON d.project_id=a.project_id
   WHERE EXISTS (SELECT 1 FROM json_each(d.refs,'$.calls') WHERE value=a.ref)
 ) SELECT * FROM affected;
DELETE FROM workflow_catalogue WHERE (project_id,ref) IN (SELECT * FROM obsolete_definitions);

CREATE TEMP TABLE obsolete_items AS
 SELECT id FROM work_queue_items WHERE lead_session_id IN (SELECT root FROM obsolete_workflow_roots)
 OR json_extract(settings_json,'$.workflowSnapshot') IN (SELECT digest FROM obsolete_workflow_graphs)
 OR (COALESCE(json_extract(settings_json,'$.workflowSnapshot'),'')='' AND
 (project_id,json_extract(settings_json,'$.workflowRef')) IN (SELECT * FROM obsolete_definitions));

-- A checkpoint cannot be released after either participant disappears.
-- Capture its protocol deliveries before clearing the payloads. A ready
-- notice is addressed from the requester to itself.
CREATE TEMP TABLE obsolete_sessions AS
 SELECT id FROM sessions WHERE coalesce(task_parent_id,id) IN (SELECT root FROM obsolete_workflow_roots);
CREATE TEMP TABLE obsolete_pauses AS
 SELECT id,caller_session_id,target_session_id FROM cooperative_pauses
 WHERE caller_session_id IN (SELECT id FROM obsolete_sessions)
 OR target_session_id IN (SELECT id FROM obsolete_sessions);
CREATE TEMP TABLE obsolete_pause_notices AS
 SELECT w.id,w.target_session_id FROM coordination_work_requests w
 JOIN obsolete_pauses p ON p.id=CASE WHEN json_valid(w.payload_json) THEN json_extract(w.payload_json,'$.pauseId') END
 WHERE w.caller_session_id=p.caller_session_id AND w.target_session_id IN (p.caller_session_id,p.target_session_id);

-- A notice may have reached the surviving Chat queue before the crash.
-- Withdraw only its undispatched automation, leaving human input intact.
UPDATE conversation_turns SET state='cancelled',completed_at=CURRENT_TIMESTAMP
 WHERE state='queued' AND promotion_started_at IS NULL AND id IN (
 SELECT m.turn_id FROM obsolete_pause_notices n
 JOIN conversation_messages m ON m.client_message_id='work:'||n.id
 JOIN conversations c ON c.id=m.conversation_id
 WHERE coalesce(c.current_session_id,c.session_id)=n.target_session_id
 AND m.role='user' AND m.origin='automation' AND NOT m.authored_by_user);
DELETE FROM cooperative_pauses WHERE id IN (SELECT id FROM obsolete_pauses);

UPDATE coordination_work_requests SET phase='finished',outcome='cancelled',completed_at=CURRENT_TIMESTAMP,
 wake_suppressed=1,wake_state='unavailable',payload_json='{}',result_excerpt=''
 WHERE id IN (SELECT request_id FROM workflow_owners WHERE root IN (SELECT root FROM obsolete_workflow_roots))
 OR id IN (SELECT 'queue-lead-'||id FROM obsolete_items)
 OR (phase<>'finished' AND CASE WHEN json_valid(payload_json) THEN COALESCE(json_extract(payload_json,'$.spawn.workflowRef'),'')<>''
     AND coalesce(json_extract(payload_json,'$.spawn.workflowSnapshot'),'') NOT IN
        (SELECT digest FROM workflow_snapshots WHERE digest NOT IN (SELECT digest FROM obsolete_workflow_graphs)) END)
 OR caller_session_id IN (SELECT id FROM obsolete_sessions)
 OR target_session_id IN (SELECT id FROM obsolete_sessions)
 OR (phase<>'finished' AND id IN (SELECT id FROM obsolete_pause_notices));
DROP TABLE obsolete_pause_notices;
DROP TABLE obsolete_pauses;
DROP TABLE obsolete_sessions;

-- Keep a cancelled prerequisite only where a surviving dependency needs it.
DELETE FROM work_queue_dependencies WHERE item_id IN (SELECT id FROM obsolete_items);
DELETE FROM work_queue_items WHERE id IN (SELECT id FROM obsolete_items)
 AND NOT EXISTS (SELECT 1 FROM work_queue_dependencies WHERE dependency_id=work_queue_items.id);
UPDATE work_queue_items SET original_lane_id=CASE WHEN state='completed' THEN original_lane_id ELSE lane_id END,
 lane_id=(SELECT id FROM work_queue_lanes WHERE project_id=work_queue_items.project_id AND completed),
 state='completed',phase='completed',outcome='cancelled',draft=0,
 completed_at=CURRENT_TIMESTAMP,settings_json='{}',prompt='Removed experimental workflow',attachments_json='[]',
 lead_session_id='',cancel_requested=0,dispatch_id='',attempt='',revision=revision+1
 WHERE id IN (SELECT id FROM obsolete_items);
DROP TABLE obsolete_items;
DROP TABLE obsolete_definitions;

ALTER TABLE workflow_commands ADD COLUMN agent_request TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_commands ADD COLUMN review_pass TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_commands ADD COLUMN result_turn TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_commands ADD COLUMN result_json TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX workflow_agent_request ON workflow_commands(agent_request) WHERE agent_request<>'';

-- +goose Down
-- Never restore the previous executor or discard retained spend.
DROP INDEX workflow_agent_request;
ALTER TABLE workflow_commands DROP COLUMN result_json;
ALTER TABLE workflow_commands DROP COLUMN result_turn;
ALTER TABLE workflow_commands DROP COLUMN review_pass;
ALTER TABLE workflow_commands DROP COLUMN agent_request;
DROP TABLE obsolete_workflow_graphs;
DROP TABLE obsolete_workflow_roots;
