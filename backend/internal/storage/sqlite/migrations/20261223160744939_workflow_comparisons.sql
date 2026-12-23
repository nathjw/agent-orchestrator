-- +goose Up
-- Fence only snapshots which used the retired ports. A registry also
-- contains unused contracts, including in compatible Planning snapshots.
INSERT OR IGNORE INTO obsolete_workflow_graphs
 SELECT digest FROM workflow_snapshots
 WHERE EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(graph) THEN graph END,'$.Sources') d
  WHERE json_extract(ao_workflow_references(d.value),'$.obsolete'));
INSERT OR IGNORE INTO obsolete_workflow_roots
 SELECT root FROM workflow_owners WHERE executor='engine'
 AND snapshot IN (SELECT digest FROM obsolete_workflow_graphs);

-- A task can switch back to ordinary Implementation. Its old engine
-- history has no authority over the current session or its children.
DELETE FROM workflow_runs WHERE executor='engine'
 AND snapshot IN (SELECT digest FROM obsolete_workflow_graphs)
 AND root NOT IN (SELECT root FROM obsolete_workflow_roots);

-- Classify actual YAML fields (including JSON publications). Ignore
-- unparseable drafts and follow exact calls within each project.
CREATE TEMP TABLE obsolete_definitions AS
 WITH RECURSIVE docs AS (
   SELECT project_id,ref,ao_workflow_references(source) AS refs
   FROM workflow_catalogue
 ), affected(project_id,ref) AS (
   SELECT project_id,ref FROM docs WHERE refs IS NOT NULL
     AND (json_extract(refs,'$.obsolete') OR EXISTS (SELECT 1 FROM json_each(refs,'$.calls') WHERE value='ao.implementation@1'))
   UNION
   SELECT d.project_id,d.ref FROM docs d JOIN affected a ON d.project_id=a.project_id
   WHERE EXISTS (SELECT 1 FROM json_each(d.refs,'$.calls') WHERE value=a.ref)
 ) SELECT * FROM affected;
DELETE FROM workflow_catalogue WHERE (project_id,ref) IN (SELECT * FROM obsolete_definitions);

CREATE TEMP TABLE obsolete_items AS
 SELECT id FROM work_queue_items WHERE lead_session_id IN (SELECT root FROM obsolete_workflow_roots)
 OR json_extract(settings_json,'$.workflowSnapshot') IN (SELECT digest FROM obsolete_workflow_graphs)
 OR (COALESCE(json_extract(settings_json,'$.workflowSnapshot'),'')='' AND
 (json_extract(settings_json,'$.workflowRef')='ao.implementation@1' OR (project_id,json_extract(settings_json,'$.workflowRef')) IN (SELECT * FROM obsolete_definitions)));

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
 OR (phase<>'finished' AND CASE WHEN json_valid(payload_json) THEN (
     json_extract(payload_json,'$.spawn.workflowSnapshot') IN (SELECT digest FROM obsolete_workflow_graphs)
     OR (coalesce(json_extract(payload_json,'$.spawn.workflowSnapshot'),'')='' AND
        (json_extract(payload_json,'$.spawn.workflowRef')='ao.implementation@1'
         OR (coalesce(json_extract(payload_json,'$.spawn.projectId'),(SELECT project_id FROM sessions WHERE id=caller_session_id)),
             json_extract(payload_json,'$.spawn.workflowRef')) IN (SELECT * FROM obsolete_definitions)))) END)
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

-- Native reviews retain head-only semantics. Workflow reservations pin both commits.
ALTER TABLE review_run ADD COLUMN workflow_base_sha TEXT NOT NULL DEFAULT '';

-- +goose Down
-- Retired work cannot be restored.
ALTER TABLE review_run DROP COLUMN workflow_base_sha;
